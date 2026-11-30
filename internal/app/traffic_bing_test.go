// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"fmt"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestBingTraffic(t *testing.T) {
	st := openStore(t) // All test data lives in t.TempDir().
	site, err := st.AddSite(ctx, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindBing(ctx, site.ID, "bing-test", "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceBingDaily(ctx, site.ID, []store.BingDay{
		{Day: "2026-10-01", Clicks: 999, Impressions: 999},
		{Day: "2026-10-26", Clicks: 3, Impressions: 100},
		{Day: "2026-11-01", Clicks: 1, Impressions: 100},
		{Day: "2026-11-02", Clicks: 8, Impressions: 100},
		{Day: "2026-11-07", Clicks: 2, Impressions: 100},
		{Day: "2026-11-08"}, // A fetched zero day is still data.
	}, 1); err != nil {
		t.Fatal(err)
	}
	// The periods start on Mondays. Weeks starting Oct 27..Nov 8 count in the
	// current period (from-6..to); the previous one stops at Oct 26 (from-7),
	// so a week that straddles both periods is counted once, in the current
	// one. Real Bing weeks share a weekday; arbitrary starts here exercise
	// both boundaries.
	for _, kind := range []string{"query", "page"} {
		if err := st.ReplaceBingStats(ctx, site.ID, kind, []store.BingStat{
			{Week: "2026-10-19", Key: "outside", Impressions: 999},
			{Week: "2026-10-20", Key: "gone", Impressions: 5},
			{Week: "2026-10-26", Key: "a", Impressions: 200, Position: 20},
			{Week: "2026-10-27", Key: "edge", Impressions: 1},
			{Week: "2026-11-01", Key: "a", Clicks: 1, Impressions: 10, Position: 10},
			{Week: "2026-11-02", Key: "a", Clicks: 9, Impressions: 90, Position: 2},
			{Week: "2026-11-02", Key: "b", Clicks: 20, Impressions: 50, Position: 8},
			{Week: "2026-11-02", Key: "zero", Position: 99},
			{Week: "2026-11-08", Key: "end", Impressions: 1},
			{Week: "2026-11-09", Key: "future", Impressions: 999},
		}, 1); err != nil {
			t.Fatal(err)
		}
	}
	svc := &TrafficService{Store: st}
	s, err := svc.Bing(ctx, site.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if s.Window != (ProductWindow{Days: 7, From: "2026-11-02", To: "2026-11-08", PrevFrom: "2026-10-26", PrevTo: "2026-11-01"}) || s.NewestDay != "2026-11-08" || s.EarliestDay != "2026-10-01" {
		t.Fatalf("window/coverage = %+v", s)
	}
	if s.Current != (BingTrafficTotals{Clicks: 10, Impressions: 200, CTR: .05}) || s.Previous != (BingTrafficTotals{Clicks: 4, Impressions: 200, CTR: .02}) {
		t.Fatalf("totals = %+v / %+v", s.Current, s.Previous)
	}
	if len(s.Daily) != 7 || len(s.PrevDaily) != 7 || s.Daily[0] != (store.DayPoint{Day: "2026-11-02", Clicks: 8, Impressions: 100}) || s.Daily[1] != (store.DayPoint{Day: "2026-11-03"}) || s.Daily[6].Day != s.Window.To || s.PrevDaily[0].Clicks != 3 || s.PrevDaily[6].Clicks != 1 {
		t.Fatalf("daily = %+v / %+v", s.Daily, s.PrevDaily)
	}
	for _, rows := range [][]store.BingTrafficRow{s.Queries, s.Pages} {
		if len(rows) != 6 || rows[0] != (store.BingTrafficRow{Key: "a", Clicks: 10, Impressions: 100, CTR: .1, Position: 2.8, PrevImpressions: 200}) || rows[1].Key != "b" || rows[2].Key != "edge" || rows[3].Key != "end" || rows[4].Key != "gone" || rows[4].PrevImpressions != 5 || rows[5].Key != "zero" || rows[5].Position != 0 {
			t.Fatalf("weekly = %+v", rows)
		}
	}
	ov, err := (&OverviewService{Store: st}).Get(ctx, site.ID, 7)
	if err != nil || len(ov.Tiles) != 1 || ov.Tiles[0].Current != s.Current.Clicks || ov.Tiles[0].Previous != s.Previous.Clicks || ov.Tiles[0].To != s.Window.To {
		t.Fatalf("overview differs = %+v, %v", ov.Tiles, err)
	}
	for _, days := range []int{28, 90, 0, -1, 8} {
		s, err := svc.Bing(ctx, site.ID, days)
		if err != nil || s.Window.Days != normDays(days) || len(s.Daily) != normDays(days) || len(s.PrevDaily) != normDays(days) {
			t.Fatalf("days %d = %+v, %v", days, s.Window, err)
		}
	}
}

func TestBingTrafficEmptyAndLimit(t *testing.T) {
	st := openStore(t)
	site, err := st.AddSite(ctx, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	svc := &TrafficService{Store: st}
	checkEmpty := func() {
		t.Helper()
		s, err := svc.Bing(ctx, site.ID, 7)
		if err != nil || s.Window.To != "" || s.NewestDay != "" || s.EarliestDay != "" || s.Daily == nil || s.PrevDaily == nil || s.Queries == nil || s.Pages == nil || s.Current.CTR != 0 {
			t.Fatalf("empty = %+v, %v", s, err)
		}
	}
	checkEmpty()
	if err := st.BindBing(ctx, site.ID, "bing-test", "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	checkEmpty()
	// A successful empty fetch has no latest traffic day, so no invented
	// window ending at the fetch date.
	if err := st.ReplaceBingDaily(ctx, site.ID, nil, 1); err != nil {
		t.Fatal(err)
	}
	checkEmpty()
	if err := st.ReplaceBingDaily(ctx, site.ID, []store.BingDay{{Day: "2026-11-08"}}, 1); err != nil {
		t.Fatal(err)
	}
	s, err := svc.Bing(ctx, site.ID, 7)
	if err != nil || s.Window.To == "" || s.Current.CTR != 0 || s.Previous.CTR != 0 || len(s.Daily) != 7 || len(s.Queries) != 0 || len(s.Pages) != 0 {
		t.Fatalf("zero traffic = %+v, %v", s, err)
	}
	var rows []store.BingStat
	for i := 0; i < 60; i++ {
		rows = append(rows, store.BingStat{Week: "2026-11-02", Key: fmt.Sprintf("q%02d", i), Impressions: float64(i)})
		rows = append(rows, store.BingStat{Week: "2026-10-26", Key: fmt.Sprintf("q%02d", i), Impressions: float64(1000 - i)})
	}
	for _, kind := range []string{"query", "page"} {
		if err := st.ReplaceBingStats(ctx, site.ID, kind, rows, 1); err != nil {
			t.Fatal(err)
		}
	}
	s, err = svc.Bing(ctx, site.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	for _, rows := range [][]store.BingTrafficRow{s.Queries, s.Pages} {
		if len(rows) != 50 || rows[0].Key != "q59" || rows[49].Key != "q10" || rows[0].PrevImpressions != 941 {
			t.Fatalf("limit/previous before limit = %+v", rows)
		}
	}
	if _, err := svc.Bing(ctx, -1, 7); err == nil {
		t.Fatal("missing site accepted")
	}
	if _, err := st.BingTraffic(ctx, site.ID, "bad", "", "", "", ""); err == nil {
		t.Fatal("invalid kind accepted")
	}
}
