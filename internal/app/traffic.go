// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// TrafficService reads GA4 and Bing data kept locally, without network calls.
type TrafficService struct{ Store *store.Store }

// TrafficTotals adds session-weighted engagement, bounce, dwell time and page-view metrics to GA4 totals.
type TrafficTotals struct {
	Sessions             float64 `json:"sessions"`
	Users                float64 `json:"users"`
	EngagedSessions      float64 `json:"engagedSessions"`
	EngagementRate       float64 `json:"engagementRate"`
	BounceRate           float64 `json:"bounceRate"`
	EngagementSeconds    float64 `json:"engagementSeconds"`
	AvgEngagementSeconds float64 `json:"avgEngagementSeconds"`
	PageViews            float64 `json:"pageViews"`
	ViewsPerSession      float64 `json:"viewsPerSession"`
	KeyEvents            float64 `json:"keyEvents"`
}

// BingTrafficTotals is daily traffic; CTR is clicks divided by impressions.
type BingTrafficTotals struct {
	Clicks      float64 `json:"clicks"`
	Impressions float64 `json:"impressions"`
	CTR         float64 `json:"ctr"`
}

// BingTrafficSummary has daily KPIs and whole-week query/page comparisons.
// EarliestDay is the earliest local Bing record (a day or a week start),
// not a guarantee that every day or dimension has been fetched since then.
type BingTrafficSummary struct {
	SiteID      int64                  `json:"siteId"`
	BingSite    string                 `json:"bingSite"`
	Window      ProductWindow          `json:"window"`
	NewestDay   string                 `json:"newestDay"`
	EarliestDay string                 `json:"earliestDay"`
	Current     BingTrafficTotals      `json:"current"`
	Previous    BingTrafficTotals      `json:"previous"`
	Daily       []store.DayPoint       `json:"daily"`
	PrevDaily   []store.DayPoint       `json:"prevDaily"`
	Queries     []store.BingTrafficRow `json:"queries"`
	Pages       []store.BingTrafficRow `json:"pages"`
}

func bingTrafficTotals(t store.BingTotals) BingTrafficTotals {
	r := BingTrafficTotals{Clicks: t.Clicks, Impressions: t.Impressions}
	if t.Impressions > 0 {
		r.CTR = t.Clicks / t.Impressions
	}
	return r
}

// Bing uses the overview tile's newest traffic day and preceding equal
// period (7/28/90 days, default 28). Weekly tables include whole weeks
// starting in [from-6 days, to]; the previous period stops at from-7
// days so a week straddling the boundary is counted only once.
func (t *TrafficService) Bing(ctx context.Context, siteID int64, days int) (BingTrafficSummary, error) {
	site, err := t.Store.Site(ctx, siteID)
	if err != nil {
		return BingTrafficSummary{}, err
	}
	s := BingTrafficSummary{SiteID: siteID, BingSite: site.BingSite, Window: ProductWindow{Days: normDays(days)},
		Daily: []store.DayPoint{}, PrevDaily: []store.DayPoint{}, Queries: []store.BingTrafficRow{}, Pages: []store.BingTrafficRow{}}
	if site.BingSite == "" {
		return s, nil
	}
	if s.EarliestDay, err = t.Store.BingEarliestDay(ctx, siteID); err != nil {
		return s, err
	}
	latest, err := t.Store.LatestDay(ctx, siteID, "bing", "traffic")
	if err != nil || latest == "" {
		return s, err
	}
	s.NewestDay = latest
	if s.Window, err = dayWindow(latest, days); err != nil {
		return s, err
	}
	w := s.Window
	cur, err := t.Store.BingTotals(ctx, siteID, w.From, w.To)
	if err != nil {
		return s, err
	}
	prev, err := t.Store.BingTotals(ctx, siteID, w.PrevFrom, w.PrevTo)
	if err != nil {
		return s, err
	}
	s.Current, s.Previous = bingTrafficTotals(cur), bingTrafficTotals(prev)
	daily, err := t.Store.BingTrafficDaily(ctx, siteID, w.From, w.To)
	if err != nil {
		return s, err
	}
	prevDaily, err := t.Store.BingTrafficDaily(ctx, siteID, w.PrevFrom, w.PrevTo)
	if err != nil {
		return s, err
	}
	from, to, prevFrom, prevTo := w.bounds()
	s.Daily, s.PrevDaily = fillDays(from, to, daily), fillDays(prevFrom, prevTo, prevDaily)
	// A week belongs to the period its start can still reach: the current
	// period takes weeks starting up to six days before from, so the
	// previous one stops a week before from — no week is counted twice.
	weekFrom := from.AddDate(0, 0, -6).Format(store.DayLayout)
	prevWeekFrom, prevWeekTo := prevFrom.AddDate(0, 0, -6).Format(store.DayLayout), from.AddDate(0, 0, -7).Format(store.DayLayout)
	if s.Queries, err = t.Store.BingTraffic(ctx, siteID, "query", weekFrom, w.To, prevWeekFrom, prevWeekTo); err != nil {
		return s, err
	}
	s.Pages, err = t.Store.BingTraffic(ctx, siteID, "page", weekFrom, w.To, prevWeekFrom, prevWeekTo)
	return s, err
}

// TrafficSummary uses the same newest fetched date and window as the
// overview's GA4 tile. An empty window means nothing has been synced yet;
// a fetched period with no rows is a valid zero-traffic period.
type TrafficSummary struct {
	SiteID              int64                `json:"siteId"`
	Property            string               `json:"property"`
	Window              ProductWindow        `json:"window"`
	NewestDay           string               `json:"newestDay"`
	Current             TrafficTotals        `json:"current"`
	Previous            TrafficTotals        `json:"previous"`
	Daily               []store.DayValue     `json:"daily"`
	PrevDaily           []store.DayValue     `json:"prevDaily"`
	EngagementDaily     []store.DayValue     `json:"engagementDaily"`
	PrevEngagementDaily []store.DayValue     `json:"prevEngagementDaily"`
	RateDaily           []store.DayValue     `json:"rateDaily"`
	PrevRateDaily       []store.DayValue     `json:"prevRateDaily"`
	ViewsDaily          []store.DayValue     `json:"viewsDaily"`
	PrevViewsDaily      []store.DayValue     `json:"prevViewsDaily"`
	Landing             []store.GATrafficRow `json:"landing"`
	Channels            []store.GATrafficRow `json:"channels"`
}

func trafficTotals(t store.GATotals) TrafficTotals {
	r := TrafficTotals{
		Sessions:          t.Sessions,
		Users:             t.Users,
		EngagedSessions:   t.EngagedSessions,
		EngagementSeconds: t.EngagementSeconds,
		PageViews:         t.PageViews,
		KeyEvents:         t.KeyEvents,
	}
	if t.Sessions > 0 {
		r.EngagementRate = t.EngagedSessions / t.Sessions
		r.BounceRate = max(0, min(1, 1-r.EngagementRate))
		r.AvgEngagementSeconds = t.EngagementSeconds / t.Sessions
		r.ViewsPerSession = t.PageViews / t.Sessions
	}
	return r
}

// Summary returns 7, 28 or 90 days (default 28), against the preceding
// equally long period. Each daily series has exactly Days values.
func (t *TrafficService) Summary(ctx context.Context, siteID int64, days int) (TrafficSummary, error) {
	site, err := t.Store.Site(ctx, siteID)
	if err != nil {
		return TrafficSummary{}, err
	}
	s := TrafficSummary{SiteID: siteID, Property: site.GAProperty, Window: ProductWindow{Days: normDays(days)},
		Daily: []store.DayValue{}, PrevDaily: []store.DayValue{},
		EngagementDaily: []store.DayValue{}, PrevEngagementDaily: []store.DayValue{},
		RateDaily: []store.DayValue{}, PrevRateDaily: []store.DayValue{},
		ViewsDaily: []store.DayValue{}, PrevViewsDaily: []store.DayValue{},
		Landing: []store.GATrafficRow{}, Channels: []store.GATrafficRow{}}
	if site.GAProperty == "" {
		return s, nil
	}
	latest, err := t.Store.LatestDay(ctx, siteID, "ga", "date")
	if err != nil || latest == "" {
		return s, err
	}
	s.NewestDay = latest
	if s.Window, err = dayWindow(latest, days); err != nil {
		return s, err
	}
	w := s.Window
	cur, err := t.Store.GATotals(ctx, siteID, w.From, w.To)
	if err != nil {
		return s, err
	}
	prev, err := t.Store.GATotals(ctx, siteID, w.PrevFrom, w.PrevTo)
	if err != nil {
		return s, err
	}
	s.Current, s.Previous = trafficTotals(cur), trafficTotals(prev)
	from, to, prevFrom, prevTo := w.bounds()
	loadSeries := func(metric string) ([]store.DayValue, []store.DayValue, error) {
		curPts, err := t.Store.GADailyMetric(ctx, siteID, metric, w.From, w.To)
		if err != nil {
			return nil, nil, err
		}
		prevPts, err := t.Store.GADailyMetric(ctx, siteID, metric, w.PrevFrom, w.PrevTo)
		if err != nil {
			return nil, nil, err
		}
		return fillDayValues(from, to, curPts), fillDayValues(prevFrom, prevTo, prevPts), nil
	}
	if s.Daily, s.PrevDaily, err = loadSeries("sessions"); err != nil {
		return s, err
	}
	if s.EngagementDaily, s.PrevEngagementDaily, err = loadSeries("avgEngagementSeconds"); err != nil {
		return s, err
	}
	if s.RateDaily, s.PrevRateDaily, err = loadSeries("engagementRate"); err != nil {
		return s, err
	}
	if s.ViewsDaily, s.PrevViewsDaily, err = loadSeries("pageViews"); err != nil {
		return s, err
	}
	if s.Landing, err = t.Store.GATraffic(ctx, siteID, "landing", w.From, w.To, w.PrevFrom, w.PrevTo); err != nil {
		return s, err
	}
	if s.Channels, err = t.Store.GATraffic(ctx, siteID, "channel", w.From, w.To, w.PrevFrom, w.PrevTo); err != nil {
		return s, err
	}
	// Shares use the date slice's total sessions, matching the KPI above.
	for i := range s.Channels {
		if cur.Sessions > 0 {
			s.Channels[i].Share = s.Channels[i].Sessions / cur.Sessions
		}
	}
	return s, nil
}
