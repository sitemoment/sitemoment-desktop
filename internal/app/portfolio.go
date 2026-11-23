// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// Portfolio is the 全部站点 page: one row per site for the same number of
// days. Every source keeps its own window, exactly as on the site's
// overview: the last Days days ending at that source's newest day.
type Portfolio struct {
	Days int            `json:"days"`
	Rows []PortfolioRow `json:"rows"`
}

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
	// Sessions is GA4 sessions; BingClicks Bing's clicks.
	Sessions   *float64 `json:"sessions"`
	BingClicks *float64 `json:"bingClicks"`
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
	// NewestDay is the last day the source's numbers above end at ("" when
	// there is no data yet).
	NewestDay string `json:"newestDay"`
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
	ov := &OverviewService{Store: p.Store}
	for _, site := range sites {
		row, err := p.row(ctx, ov, site, days)
		if err != nil {
			return out, err
		}
		if score, ok := health[site.ID]; ok {
			row.Health = &score
		}
		for i := range row.Sources {
			if st, ok := states[site.ID][row.Sources[i].Source]; ok {
				row.Sources[i].State, row.Sources[i].Error = st.State, st.Error
			}
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

// row is one site's numbers and newest days, from the same windows and
// tiles as the site's overview.
func (p *PortfolioService) row(ctx context.Context, ov *OverviewService, site store.Site, days int) (PortfolioRow, error) {
	row := PortfolioRow{SiteID: site.ID, Host: site.Host, Sources: []PortfolioSource{}}
	num := func(v float64) *float64 { return &v }

	if site.GSCProperty != "" {
		src := PortfolioSource{Source: "gsc", Label: sourceLabels["gsc"]}
		w, err := gscWindow(ctx, p.Store, site.ID, days)
		if err != nil {
			return row, err
		}
		if w.HasData() {
			src.NewestDay = w.To
			cur, prev, err := gscTotals(ctx, p.Store, site.ID, w)
			if err != nil {
				return row, err
			}
			row.Clicks, row.PrevClicks = num(cur.Clicks), num(prev.Clicks)
			row.Impressions, row.PrevImpressions = num(cur.Impressions), num(prev.Impressions)
		}
		row.Sources = append(row.Sources, src)
	}

	tiles, err := ov.tiles(ctx, site, days)
	if err != nil {
		return row, err
	}
	for _, t := range tiles {
		v := num(t.Current)
		switch t.Metric {
		case "sessions":
			row.Sessions = v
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

	for _, s := range []struct {
		bound         bool
		source, slice string
	}{{site.GAProperty != "", "ga", "date"}, {site.BingSite != "", "bing", "traffic"}} {
		if !s.bound {
			continue
		}
		day, err := p.Store.LatestDay(ctx, site.ID, s.source, s.slice)
		if err != nil {
			return row, err
		}
		row.Sources = append(row.Sources, PortfolioSource{Source: s.source, Label: sourceLabels[s.source], NewestDay: day})
	}
	if site.MXDPBase != "" {
		day, err := p.Store.MXDPLatestDay(ctx, site.ID)
		if err != nil {
			return row, err
		}
		row.Sources = append(row.Sources, PortfolioSource{Source: "mxdp", Label: sourceLabels["mxdp"], NewestDay: day})
	}
	return row, nil
}
