// SPDX-License-Identifier: AGPL-3.0-or-later
package pagespeed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/netproxy"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

const defaultEndpoint = "https://www.googleapis.com/pagespeedonline/v5/runPagespeed"

// ErrQuota means Google rejected an anonymous request due to its shared quota.
var ErrQuota = errors.New("pagespeed: quota exceeded")

// Client calls the Google PageSpeed Insights v5 API (which bundles CrUX + Lighthouse).
type Client struct {
	HTTP     *http.Client
	Endpoint string // override in tests
}

// Run fetches PageSpeed Insights + CrUX metrics for targetURL and strategy ("mobile" or "desktop").
func (c *Client) Run(ctx context.Context, targetURL, strategy string) (store.PSIReport, error) {
	if strategy != "desktop" {
		strategy = "mobile"
	}
	ep := c.Endpoint
	if ep == "" {
		ep = defaultEndpoint
	}
	u, err := url.Parse(ep)
	if err != nil {
		return store.PSIReport{}, err
	}
	q := u.Query()
	q.Set("url", targetURL)
	q.Set("strategy", strategy)
	q.Add("category", "performance")
	q.Add("category", "seo")

	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return store.PSIReport{}, err
	}
	hc := c.HTTP
	if hc == nil {
		hc = netproxy.New().Client(120 * time.Second)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return store.PSIReport{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return store.PSIReport{}, err
	}
	if resp.StatusCode >= 400 {
		var apiErr struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &apiErr)
		msg := strings.ToLower(apiErr.Error.Message)
		if resp.StatusCode == http.StatusTooManyRequests || strings.Contains(msg, "quota") || strings.Contains(msg, "rate limit") || strings.Contains(msg, "resource_exhausted") {
			return store.PSIReport{}, ErrQuota
		}
		if apiErr.Error.Message != "" {
			return store.PSIReport{}, fmt.Errorf("PageSpeed API 错误 (%d): %s", resp.StatusCode, apiErr.Error.Message)
		}
	}
	if resp.StatusCode != http.StatusOK {
		return store.PSIReport{}, fmt.Errorf("PageSpeed API 返回 HTTP %d", resp.StatusCode)
	}

	return Parse(body, targetURL, strategy)
}

// Parse converts raw Google PSI v5 JSON from either the relay or anonymous Google.
func Parse(body json.RawMessage, targetURL, strategy string) (store.PSIReport, error) {
	if strategy != "desktop" {
		strategy = "mobile"
	}
	var raw psiResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return store.PSIReport{}, fmt.Errorf("解析 PageSpeed 响应失败: %w", err)
	}

	out := store.PSIReport{
		URL:           targetURL,
		Strategy:      strategy,
		PerfScore:     int(raw.LighthouseResult.Categories.Performance.Score*100 + 0.5),
		SEOScore:      int(raw.LighthouseResult.Categories.SEO.Score*100 + 0.5),
		LCPMs:         raw.LighthouseResult.Audits["largest-contentful-paint"].NumericValue,
		INPMs:         raw.LighthouseResult.Audits["interaction-to-next-paint"].NumericValue,
		CLS:           raw.LighthouseResult.Audits["cumulative-layout-shift"].NumericValue,
		FCPMs:         raw.LighthouseResult.Audits["first-contentful-paint"].NumericValue,
		TTFBMs:        raw.LighthouseResult.Audits["server-response-time"].NumericValue,
		Opportunities: []store.PSIOpportunity{},
	}
	if out.INPMs == 0 {
		out.INPMs = raw.LighthouseResult.Audits["total-blocking-time"].NumericValue
	}

	// Prefer page-level CrUX; fall back to origin-level CrUX for smaller pages.
	exp := raw.LoadingExperience
	if exp.OverallCategory == "" && len(exp.Metrics) == 0 {
		exp = raw.OriginLoadingExperience
	}
	out.CrUXCategory = exp.OverallCategory
	if m, ok := exp.Metrics["LARGEST_CONTENTFUL_PAINT_MS"]; ok {
		out.CrUXLCPMs = m.Percentile
	}
	if m, ok := exp.Metrics["INTERACTION_TO_NEXT_PAINT"]; ok {
		out.CrUXINPMs = m.Percentile
	}
	if m, ok := exp.Metrics["CUMULATIVE_LAYOUT_SHIFT_SCORE"]; ok {
		// CrUX reports CLS percentile multiplied by 100 (e.g. 12 => 0.12).
		out.CrUXCLS = m.Percentile / 100.0
	}

	var opps []store.PSIOpportunity
	for id, a := range raw.LighthouseResult.Audits {
		if a.Details.Type != "opportunity" || a.Details.OverallSavingsMs < 80 {
			continue
		}
		opps = append(opps, store.PSIOpportunity{
			ID:         id,
			Title:      a.Title,
			SavingsMs:  a.Details.OverallSavingsMs,
			DisplayVal: a.DisplayValue,
		})
	}
	sort.Slice(opps, func(i, j int) bool { return opps[i].SavingsMs > opps[j].SavingsMs })
	if len(opps) > 5 {
		opps = opps[:5]
	}
	if opps != nil {
		out.Opportunities = opps
	}
	return out, nil
}

type psiResponse struct {
	LoadingExperience       cruxExperience `json:"loadingExperience"`
	OriginLoadingExperience cruxExperience `json:"originLoadingExperience"`
	LighthouseResult        struct {
		Categories struct {
			Performance struct {
				Score float64 `json:"score"`
			} `json:"performance"`
			SEO struct {
				Score float64 `json:"score"`
			} `json:"seo"`
		} `json:"categories"`
		Audits map[string]struct {
			Title        string  `json:"title"`
			DisplayValue string  `json:"displayValue"`
			NumericValue float64 `json:"numericValue"`
			Details      struct {
				Type             string  `json:"type"`
				OverallSavingsMs float64 `json:"overallSavingsMs"`
			} `json:"details"`
		} `json:"audits"`
	} `json:"lighthouseResult"`
}

type cruxExperience struct {
	OverallCategory string `json:"overall_category"`
	Metrics         map[string]struct {
		Percentile float64 `json:"percentile"`
	} `json:"metrics"`
}
