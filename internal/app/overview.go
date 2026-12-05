// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// Overview is everything the overview page shows for one site and period.
type Overview struct {
	Site      store.Site        `json:"site"`
	Synced    bool              `json:"synced"`
	Days      int               `json:"days"`
	From      string            `json:"from"`
	To        string            `json:"to"`
	PrevFrom  string            `json:"prevFrom"`
	PrevTo    string            `json:"prevTo"`
	Current   store.Totals      `json:"current"`
	Previous  store.Totals      `json:"previous"`
	Daily     []store.DayPoint  `json:"daily"`
	PrevDaily []store.DayPoint  `json:"prevDaily"`
	Queries   []store.QueryStat `json:"queries"`
	Tiles     []Tile            `json:"tiles"`
}

// OverviewService serves the overview page.
type OverviewService struct{ Store *store.Store }

// Get returns the last `days` days (7, 28 or 90; anything else means 28)
// ending at the newest synced day, against the period before.
func (o *OverviewService) Get(ctx context.Context, siteID int64, days int) (Overview, error) {
	if days != 7 && days != 28 && days != 90 {
		days = 28
	}
	site, err := o.Store.Site(ctx, siteID)
	if err != nil {
		return Overview{}, err
	}
	ov := Overview{Site: site, Days: days, Daily: []store.DayPoint{}, PrevDaily: []store.DayPoint{}, Queries: []store.QueryStat{}, Tiles: []Tile{}}
	if ov.Tiles, err = o.tiles(ctx, site, days); err != nil {
		return ov, err
	}
	w, err := gscWindow(ctx, o.Store, siteID, days)
	if err != nil || !w.HasData() {
		return ov, err
	}
	from, to, prevFrom, prevTo := w.bounds()
	ov.Synced, ov.From, ov.To, ov.PrevFrom, ov.PrevTo = true, w.From, w.To, w.PrevFrom, w.PrevTo

	if ov.Current, ov.Previous, err = gscTotals(ctx, o.Store, siteID, w); err != nil {
		return ov, err
	}
	daily, err := o.Store.GSCDaily(ctx, siteID, ov.From, ov.To)
	if err != nil {
		return ov, err
	}
	ov.Daily = fillDays(from, to, daily)
	prevDaily, err := o.Store.GSCDaily(ctx, siteID, ov.PrevFrom, ov.PrevTo)
	if err != nil {
		return ov, err
	}
	ov.PrevDaily = fillDays(prevFrom, prevTo, prevDaily)
	ov.Queries, err = o.Store.TopQueries(ctx, siteID, ov.From, ov.To, ov.PrevFrom, ov.PrevTo, 20)
	return ov, err
}

// gscWindow is the Search Console window for days (7, 28 or 90): the last
// days days ending at the newest synced day of the date slice, against the
// days before. No days when the site has no Search Console data.
func gscWindow(ctx context.Context, st *store.Store, siteID int64, days int) (ProductWindow, error) {
	latest, err := st.LatestDay(ctx, siteID, "gsc", "date")
	if err != nil || latest == "" {
		return ProductWindow{Days: normDays(days)}, err
	}
	return dayWindow(latest, days)
}

// gscTotals sums Search Console over the window and the period before.
func gscTotals(ctx context.Context, st *store.Store, siteID int64, w ProductWindow) (cur, prev store.Totals, err error) {
	if cur, err = st.GSCTotals(ctx, siteID, w.From, w.To); err != nil {
		return cur, prev, err
	}
	prev, err = st.GSCTotals(ctx, siteID, w.PrevFrom, w.PrevTo)
	return cur, prev, err
}

// fillDays returns exactly one DayPoint per day in [from, to], in ascending
// order, using pts where it has one and a zero DayPoint otherwise. GSC (and
// so the store, which only ever stores what GSC reported) can omit days
// with no clicks or impressions, but the overview chart compares the
// current and previous periods by index, so both series must have the same
// length and day-by-day alignment.
func fillDays(from, to time.Time, pts []store.DayPoint) []store.DayPoint {
	by := make(map[string]store.DayPoint, len(pts))
	for _, p := range pts {
		by[p.Day] = p
	}
	out := make([]store.DayPoint, 0, int(to.Sub(from).Hours()/24)+1)
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		day := d.Format(store.DayLayout)
		if p, ok := by[day]; ok {
			out = append(out, p)
		} else {
			out = append(out, store.DayPoint{Day: day})
		}
	}
	return out
}

// Tile is a GA4, Bing or product data (MXDP) KPI: one metric over the
// source's own newest `days` days, against the period before, with one
// value per day.
type Tile struct {
	Source string `json:"source"` // "ga" | "bing" | "mxdp"
	// Metric names what the tile counts: "sessions", "bingClicks",
	// "newUsers", "activeUsers", "errors" or "rate5xx".
	Metric   string    `json:"metric"`
	Label    string    `json:"label"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	Current  float64   `json:"current"`
	Previous float64   `json:"previous"`
	Daily    []float64 `json:"daily"`
	// Unit is "" for a count, "pct" for a ratio (0–1), and "sec" for seconds.
	Unit string `json:"unit,omitempty"`
	// LowerBetter marks metrics where a drop is good (errors, 5xx).
	LowerBetter bool `json:"lowerBetter,omitempty"`
	// NoPrevious means there is nothing to compare with (Previous is 0):
	// the period before has no data, or the metric has no comparable
	// earlier value (errors of the current release).
	NoPrevious bool `json:"noPrevious,omitempty"`
}

type tileSource struct {
	bound                        bool
	source, slice, metric, label string
	total                        func(from, to string) (float64, error)
	daily                        func(from, to string) ([]store.DayValue, error)
}

// tiles builds a Tile for every bound source that has data, then the
// product data tiles (mxdpTiles), each over its source's own newest days.
func (o *OverviewService) tiles(ctx context.Context, site store.Site, days int) ([]Tile, error) {
	return o.tilesEnding(ctx, site, days, nil)
}

// tilesEnding is tiles with the window of a source in ends (by source:
// "ga", "bing", "mxdp") ending at that day instead of the source's newest
// day; the 全部站点 page uses it to give every site the same end day.
func (o *OverviewService) tilesEnding(ctx context.Context, site store.Site, days int, ends map[string]string) ([]Tile, error) {
	out := []Tile{}
	for _, s := range []tileSource{
		{site.GAProperty != "", "ga", "date", "sessions", "会话",
			func(from, to string) (float64, error) {
				t, err := o.Store.GATotals(ctx, site.ID, from, to)
				return t.Sessions, err
			},
			func(from, to string) ([]store.DayValue, error) { return o.Store.GADaily(ctx, site.ID, from, to) }},
		{site.BingSite != "", "bing", "traffic", "bingClicks", "Bing 点击",
			func(from, to string) (float64, error) {
				t, err := o.Store.BingTotals(ctx, site.ID, from, to)
				return t.Clicks, err
			},
			func(from, to string) ([]store.DayValue, error) { return o.Store.BingDaily(ctx, site.ID, from, to) }},
	} {
		if !s.bound {
			continue
		}
		latest, err := o.Store.LatestDay(ctx, site.ID, s.source, s.slice)
		if err != nil {
			return nil, err
		}
		if latest == "" {
			continue
		}
		w, err := dayWindow(latest, days)
		if err != nil {
			return nil, err
		}
		if w, err = atEnd(w, ends[s.source]); err != nil {
			return nil, err
		}
		from, to, _, _ := w.bounds()
		tile := Tile{Source: s.source, Metric: s.metric, Label: s.label, From: w.From, To: w.To}
		if tile.Current, err = s.total(w.From, w.To); err != nil {
			return nil, err
		}
		if tile.Previous, err = s.total(w.PrevFrom, w.PrevTo); err != nil {
			return nil, err
		}
		pts, err := s.daily(w.From, w.To)
		if err != nil {
			return nil, err
		}
		tile.Daily = fillValues(from, to, pts)
		out = append(out, tile)
		if s.source == "ga" {
			curTot, err := o.Store.GATotals(ctx, site.ID, w.From, w.To)
			if err != nil {
				return nil, err
			}
			prevTot, err := o.Store.GATotals(ctx, site.ID, w.PrevFrom, w.PrevTo)
			if err != nil {
				return nil, err
			}
			if curTot.EngagementSeconds > 0 || prevTot.EngagementSeconds > 0 {
				var curAvg, prevAvg float64
				if curTot.Sessions > 0 {
					curAvg = curTot.EngagementSeconds / curTot.Sessions
				}
				if prevTot.Sessions > 0 {
					prevAvg = prevTot.EngagementSeconds / prevTot.Sessions
				}
				engPts, err := o.Store.GADailyMetric(ctx, site.ID, "avgEngagementSeconds", w.From, w.To)
				if err != nil {
					return nil, err
				}
				out = append(out, Tile{
					Source: "ga", Metric: "avgEngagementSeconds", Label: "停留时长",
					From: w.From, To: w.To, Current: curAvg, Previous: prevAvg,
					Daily: fillValues(from, to, engPts), Unit: "sec",
				})
			}
		}
	}
	product, err := mxdpTiles(ctx, o.Store, site, days, ends["mxdp"])
	if err != nil {
		return nil, err
	}
	return append(out, product...), nil
}

// fillValues is one value per day in [from, to], 0 where pts has none.
func fillValues(from, to time.Time, pts []store.DayValue) []float64 {
	by := make(map[string]float64, len(pts))
	for _, p := range pts {
		by[p.Day] = p.Value
	}
	out := []float64{}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		out = append(out, by[d.Format(store.DayLayout)])
	}
	return out
}
