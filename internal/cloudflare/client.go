// SPDX-License-Identifier: AGPL-3.0-or-later
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

const (
	defaultRESTBase = "https://api.cloudflare.com/client/v4"
	defaultGraphQL  = "https://api.cloudflare.com/client/v4/graphql"
)

// ErrInvalidToken is returned when Cloudflare rejects the API token.
var ErrInvalidToken = errors.New("cloudflare: invalid api token")

// Zone is one Cloudflare zone accessible by a token.
type Zone struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Client talks to Cloudflare REST (/zones) and GraphQL Analytics (Free-tier httpRequests1dGroups).
type Client struct {
	HTTP     *http.Client
	RESTBase string // override in tests
	GraphQL  string // override in tests
}

// Zones lists up to 50 zones visible to token (also validates the token).
func (c *Client) Zones(ctx context.Context, token string) ([]Zone, error) {
	base := c.RESTBase
	if base == "" {
		base = defaultRESTBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/zones?per_page=50", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	req.Header.Set("Content-Type", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w (HTTP %d)", ErrInvalidToken, resp.StatusCode)
	}
	var res struct {
		Success bool   `json:"success"`
		Result  []Zone `json:"result"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("解析 Cloudflare Zones 响应失败: %w", err)
	}
	if !res.Success {
		if len(res.Errors) > 0 {
			return nil, fmt.Errorf("Cloudflare API 错误: %s", res.Errors[0].Message)
		}
		return nil, fmt.Errorf("Cloudflare API 返回失败 (HTTP %d)", resp.StatusCode)
	}
	if res.Result == nil {
		return []Zone{}, nil
	}
	return res.Result, nil
}

const freeDailyQuery = `query($zoneTag: string!, $since: Date!, $until: Date!) {
  viewer {
    zones(filter: {zoneTag: $zoneTag}) {
      httpRequests1dGroups(limit: 120, filter: {date_geq: $since, date_leq: $until}, orderBy: [date_ASC]) {
        dimensions { date }
        sum {
          requests
          cachedRequests
          bytes
          cachedBytes
          pageViews
          threats
          responseStatusMap { edgeResponseStatus requests }
          countryMap { clientCountryName requests threats }
        }
        uniq { uniques }
      }
    }
  }
}`

// DailyAnalytics fetches Free-plan compatible daily zone metrics in [since, until] (YYYY-MM-DD).
func (c *Client) DailyAnalytics(ctx context.Context, token, zoneID, since, until string) ([]store.CFDailyRow, error) {
	ep := c.GraphQL
	if ep == "" {
		ep = defaultGraphQL
	}
	payload, err := json.Marshal(map[string]any{
		"query": freeDailyQuery,
		"variables": map[string]any{
			"zoneTag": zoneID,
			"since":   since,
			"until":   until,
		},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	req.Header.Set("Content-Type", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w (HTTP %d)", ErrInvalidToken, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Cloudflare GraphQL 返回 HTTP %d", resp.StatusCode)
	}
	var gql struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Data struct {
			Viewer struct {
				Zones []struct {
					Groups []struct {
						Dimensions struct {
							Date string `json:"date"`
						} `json:"dimensions"`
						Sum struct {
							Requests       int64 `json:"requests"`
							CachedRequests int64 `json:"cachedRequests"`
							Bytes          int64 `json:"bytes"`
							CachedBytes    int64 `json:"cachedBytes"`
							PageViews      int64 `json:"pageViews"`
							Threats        int64 `json:"threats"`
							StatusMap      []struct {
								Status   int   `json:"edgeResponseStatus"`
								Requests int64 `json:"requests"`
							} `json:"responseStatusMap"`
							CountryMap []struct {
								Country  string `json:"clientCountryName"`
								Requests int64  `json:"requests"`
								Threats  int64  `json:"threats"`
							} `json:"countryMap"`
						} `json:"sum"`
						Uniq struct {
							Uniques int64 `json:"uniques"`
						} `json:"uniq"`
					} `json:"httpRequests1dGroups"`
				} `json:"zones"`
			} `json:"viewer"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &gql); err != nil {
		return nil, fmt.Errorf("解析 Cloudflare GraphQL 响应失败: %w", err)
	}
	if len(gql.Errors) > 0 {
		return nil, fmt.Errorf("Cloudflare GraphQL 错误: %s", gql.Errors[0].Message)
	}
	out := []store.CFDailyRow{}
	if len(gql.Data.Viewer.Zones) == 0 {
		return out, nil
	}
	for _, g := range gql.Data.Viewer.Zones[0].Groups {
		row := store.CFDailyRow{
			Day:            g.Dimensions.Date,
			Requests:       g.Sum.Requests,
			CachedRequests: g.Sum.CachedRequests,
			Bytes:          g.Sum.Bytes,
			CachedBytes:    g.Sum.CachedBytes,
			PageViews:      g.Sum.PageViews,
			Uniques:        g.Uniq.Uniques,
			Threats:        g.Sum.Threats,
			Countries:      []store.CFCountryStat{},
		}
		for _, sm := range g.Sum.StatusMap {
			switch {
			case sm.Status >= 200 && sm.Status < 300:
				row.Status2xx += sm.Requests
			case sm.Status >= 300 && sm.Status < 400:
				row.Status3xx += sm.Requests
			case sm.Status >= 400 && sm.Status < 500:
				row.Status4xx += sm.Requests
			case sm.Status >= 500 && sm.Status < 600:
				row.Status5xx += sm.Requests
			}
		}
		countries := make([]store.CFCountryStat, 0, len(g.Sum.CountryMap))
		for _, cm := range g.Sum.CountryMap {
			if cm.Country == "" {
				continue
			}
			countries = append(countries, store.CFCountryStat{
				Country:  cm.Country,
				Requests: cm.Requests,
				Threats:  cm.Threats,
			})
		}
		sort.Slice(countries, func(i, j int) bool { return countries[i].Requests > countries[j].Requests })
		if len(countries) > 10 {
			countries = countries[:10]
		}
		row.Countries = countries
		out = append(out, row)
	}
	return out, nil
}
