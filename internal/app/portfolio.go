// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// Portfolio is the 全部站点 page: one row per site for the same number of
// days. For every source all sites end at the same day (Ends), so the rows
// compare the same dates and the totals add them up: the earliest newest
// day among the sites that are not behind. A site whose newest day of a
// source is more than behindDays before the latest site's is behind: it
// keeps its own window for that source, is marked, and is left out of that
// source's totals (on the page).
type Portfolio struct {
	Days int            `json:"days"`
	Ends []PortfolioEnd `json:"ends"`
	Rows []PortfolioRow `json:"rows"`
}

// PortfolioEnd is the day the numbers of a source end at, for every site
// that is not behind; one per source some site has data for.
type PortfolioEnd struct {
	Source string `json:"source"` // "gsc" | "ga" | "bing" | "mxdp"
	Label  string `json:"label"`
	Day    string `json:"day"`
}

// behindDays is how many days a site's newest day of a source may be
// before the latest site's and still share the common end day.
const behindDays = 3

// portfolioSources is the order of the sources in Ends and Sources.
var portfolioSources = []string{"gsc", "ga", "bing", "mxdp"}

// PortfolioRow is one site. A number is null when its source is not bound
// or has no data for it yet; 0 means the source really reported 0.
type PortfolioRow struct {
	SiteID int64  `json:"siteId"`
	Host   string `json:"host"`
	// Search Console (web search) over its window and the period before.
	Clicks          *float64 `json:"clicks"`
	PrevClicks      *float64 `json:"prevClicks"`
	Impressions     *float64 `json:"impressions"`
	PrevImpressions *float64 `json:"prevImpressions"`
	// Sessions is GA4 sessions; AvgEngagementSeconds is GA4 avg foreground dwell seconds; EngagementRate is engagedSessions / sessions; BingClicks Bing's clicks.
	Sessions             *float64 `json:"sessions"`
	AvgEngagementSeconds *float64 `json:"avgEngagementSeconds"`
	EngagementRate       *float64 `json:"engagementRate"`
	BingClicks           *float64 `json:"bingClicks"`
	// Health is the newest finished daily check's score.
	Health *int `json:"health"`
	// Product data (MXDP): new users, distinct active users, errors in the
	// current release and the share of requests answered with a 5xx (0–1).
	NewUsers    *float64 `json:"newUsers"`
	ActiveUsers *float64 `json:"activeUsers"`
	Errors      *float64 `json:"errors"`
	Rate5xx     *float64 `json:"rate5xx"`
	// Sources are the bound sources, in the order gsc, ga, bing, mxdp.
	Sources []PortfolioSource `json:"sources"`
}

// PortfolioSource is one bound source of a site: its sync state (as in the
// sync progress table) and the newest day of its local data.
type PortfolioSource struct {
	Source string `json:"source"` // "gsc" | "ga" | "bing" | "mxdp"
	Label  string `json:"label"`
	// State is 同步中 / 回填中 / 已完成 / 已暂停 / 失败 ("" without a SyncService).
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// NewestDay is the newest day of the site's local data of the source
	// ("" when there is no data yet). The row's numbers end at the source's
	// day in Portfolio.Ends unless Behind.
	NewestDay string `json:"newestDay"`
	// Behind: NewestDay is more than behindDays before the latest site's;
	// the numbers end at NewestDay and the totals leave them out.
	Behind bool `json:"behind"`
}

// PortfolioService serves the 全部站点 page and the agent's sites_overview.
type PortfolioService struct {
	Store *store.Store
	// Sync supplies the sync states (nil: states are left empty).
	Sync *SyncService
}

// Get builds the table for the last days days (7, 28 or 90; anything else
// means 28), sites by host.
func (p *PortfolioService) Get(ctx context.Context, days int) (Portfolio, error) {
	days = normDays(days)
	out := Portfolio{Days: days, Rows: []PortfolioRow{}}
	sites, err := p.Store.Sites(ctx)
	if err != nil {
		return out, err
	}
	healths, err := p.Store.SiteHealths(ctx)
	if err != nil {
		return out, err
	}
	health := map[int64]int{}
	for _, h := range healths {
		health[h.SiteID] = h.Score
	}
	states := map[int64]map[string]SourceProgress{}
	if p.Sync != nil {
		progress, err := p.Sync.Progress(ctx)
		if err != nil {
			return out, err
		}
		for _, sp := range progress {
			states[sp.SiteID] = map[string]SourceProgress{}
			for _, src := range sp.Sources {
				states[sp.SiteID][src.Source] = src
			}
		}
	}
	newest := make([]map[string]string, len(sites))
	for i, site := range sites {
		if newest[i], err = p.newestDays(ctx, site); err != nil {
			return out, err
		}
	}
	common, behind := commonEnds(newest)
	for _, src := range portfolioSources {
		if day, ok := common[src]; ok {
			out.Ends = append(out.Ends, PortfolioEnd{Source: src, Label: sourceLabels[src], Day: day})
		}
	}
	if out.Ends == nil {
		out.Ends = []PortfolioEnd{}
	}
	ov := &OverviewService{Store: p.Store}
	for i, site := range sites {
		ends := map[string]string{}
		for src, day := range newest[i] {
			if day != "" && !behind[i][src] {
				ends[src] = common[src]
			}
		}
		row, err := p.row(ctx, ov, site, days, newest[i], ends, behind[i])
		if err != nil {
			return out, err
		}
		if score, ok := health[site.ID]; ok {
			row.Health = &score
		}
		for j := range row.Sources {
			if st, ok := states[site.ID][row.Sources[j].Source]; ok {
				row.Sources[j].State, row.Sources[j].Error = st.State, st.Error
			}
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

// newestDays is the newest local day of each bound source of the site ("" no
// data), from the same slices as the overview's windows.
func (p *PortfolioService) newestDays(ctx context.Context, site store.Site) (map[string]string, error) {
	out := map[string]string{}
	for _, s := range []struct {
		bound         bool
		source, slice string
	}{{site.GSCProperty != "", "gsc", "date"}, {site.GAProperty != "", "ga", "date"}, {site.BingSite != "", "bing", "traffic"}} {
		if !s.bound {
			continue
		}
		day, err := p.Store.LatestDay(ctx, site.ID, s.source, s.slice)
		if err != nil {
			return nil, err
		}
		out[s.source] = day
	}
	if site.MXDPBase != "" {
		day, err := p.Store.MXDPLatestDay(ctx, site.ID)
		if err != nil {
			return nil, err
		}
		out["mxdp"] = day
	}
	return out, nil
}

// commonEnds is, per source, the common end day (the earliest newest day
// among the sites not behind) and which sites (by index) are behind.
func commonEnds(newest []map[string]string) (map[string]string, []map[string]bool) {
	common := map[string]string{}
	behind := make([]map[string]bool, len(newest))
	for i := range behind {
		behind[i] = map[string]bool{}
	}
	for _, src := range portfolioSources {
		latest := ""
		for _, n := range newest {
			if d := n[src]; d > latest {
				latest = d
			}
		}
		if latest == "" {
			continue
		}
		top, err := time.Parse(store.DayLayout, latest)
		if err != nil {
			continue
		}
		for i, n := range newest {
			d := n[src]
			if d == "" {
				continue
			}
			if t, err := time.Parse(store.DayLayout, d); err == nil && top.Sub(t) > behindDays*24*time.Hour {
				behind[i][src] = true
				continue
			}
			if c, ok := common[src]; !ok || d < c {
				common[src] = d
			}
		}
	}
	return common, behind
}

// row is one site's numbers, from the same windows and tiles as the site's
// overview, but each source's window ending at its day in ends (when
// given) instead of the site's own newest day.
func (p *PortfolioService) row(ctx context.Context, ov *OverviewService, site store.Site, days int, newest, ends map[string]string, behind map[string]bool) (PortfolioRow, error) {
	row := PortfolioRow{SiteID: site.ID, Host: site.Host, Sources: []PortfolioSource{}}
	num := func(v float64) *float64 { return &v }

	if day := newest["gsc"]; day != "" {
		w, err := dayWindow(day, days)
		if err != nil {
			return row, err
		}
		if w, err = atEnd(w, ends["gsc"]); err != nil {
			return row, err
		}
		cur, prev, err := gscTotals(ctx, p.Store, site.ID, w)
		if err != nil {
			return row, err
		}
		row.Clicks, row.PrevClicks = num(cur.Clicks), num(prev.Clicks)
		row.Impressions, row.PrevImpressions = num(cur.Impressions), num(prev.Impressions)
	}

	tiles, err := ov.tilesEnding(ctx, site, days, ends)
	if err != nil {
		return row, err
	}
	for _, t := range tiles {
		v := num(t.Current)
		switch t.Metric {
		case "sessions":
			row.Sessions = v
		case "avgEngagementSeconds":
			row.AvgEngagementSeconds = v
		case "bingClicks":
			row.BingClicks = v
		case "newUsers":
			row.NewUsers = v
		case "activeUsers":
			row.ActiveUsers = v
		case "errors":
			row.Errors = v
		case "rate5xx":
			row.Rate5xx = v
		}
	}
	if day := newest["ga"]; day != "" {
		if w, err := dayWindow(day, days); err == nil {
			if w, err = atEnd(w, ends["ga"]); err == nil {
				if cur, err := p.Store.GATotals(ctx, site.ID, w.From, w.To); err == nil && cur.Sessions > 0 {
					row.EngagementRate = num(cur.EngagedSessions / cur.Sessions)
				}
			}
		}
	}

	for _, src := range portfolioSources {
		if day, ok := newest[src]; ok {
			row.Sources = append(row.Sources, PortfolioSource{Source: src, Label: sourceLabels[src], NewestDay: day, Behind: behind[src]})
		}
	}
	return row, nil
}
