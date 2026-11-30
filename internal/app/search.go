// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// SearchService reads locally kept Search Console search analytics.
type SearchService struct{ Store *store.Store }

// GoogleSearchSummary uses the overview's date-slice window and totals.
type GoogleSearchSummary struct {
	SiteID    int64             `json:"siteId"`
	Property  string            `json:"property"`
	Window    ProductWindow     `json:"window"`
	NewestDay string            `json:"newestDay"`
	Current   store.Totals      `json:"current"`
	Previous  store.Totals      `json:"previous"`
	Daily     []store.DayPoint  `json:"daily"`
	PrevDaily []store.DayPoint  `json:"prevDaily"`
	Queries   []store.QueryStat `json:"queries"`
	Pages     []store.PageStat  `json:"pages"`
}

// Google returns 7/28/90 days (default 28), ending at the newest fetched
// date-slice day, compared with the preceding equally long period.
func (s *SearchService) Google(ctx context.Context, siteID int64, days int) (GoogleSearchSummary, error) {
	site, err := s.Store.Site(ctx, siteID)
	if err != nil {
		return GoogleSearchSummary{}, err
	}
	out := GoogleSearchSummary{SiteID: siteID, Property: site.GSCProperty,
		Window: ProductWindow{Days: normDays(days)}, Daily: []store.DayPoint{},
		PrevDaily: []store.DayPoint{}, Queries: []store.QueryStat{}, Pages: []store.PageStat{}}
	if site.GSCProperty == "" {
		return out, nil
	}
	if out.Window, err = gscWindow(ctx, s.Store, siteID, days); err != nil || !out.Window.HasData() {
		return out, err
	}
	w := out.Window
	out.NewestDay = w.To
	if out.Current, out.Previous, err = gscTotals(ctx, s.Store, siteID, w); err != nil {
		return out, err
	}
	daily, err := s.Store.GSCDaily(ctx, siteID, w.From, w.To)
	if err != nil {
		return out, err
	}
	prevDaily, err := s.Store.GSCDaily(ctx, siteID, w.PrevFrom, w.PrevTo)
	if err != nil {
		return out, err
	}
	from, to, prevFrom, prevTo := w.bounds()
	out.Daily, out.PrevDaily = fillDays(from, to, daily), fillDays(prevFrom, prevTo, prevDaily)
	if out.Queries, err = s.Store.TopQueries(ctx, siteID, w.From, w.To, w.PrevFrom, w.PrevTo, 50); err != nil {
		return out, err
	}
	out.Pages, err = s.Store.TopPages(ctx, siteID, w.From, w.To, w.PrevFrom, w.PrevTo, 50)
	return out, err
}
