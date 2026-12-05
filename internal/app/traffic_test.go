// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"fmt"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestTrafficSummary(t *testing.T) {
	st := openStore(t) // SQLite lives in t.TempDir().
	site, err := st.AddSite(ctx, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindGA(ctx, site.ID, "me@example.com", "properties/1"); err != nil {
		t.Fatal(err)
	}
	put := func(slice, from, to string, rows []store.GARow) {
		t.Helper()
		if err := st.ReplaceGA(ctx, site.ID, slice, from, to, rows, 1); err != nil {
			t.Fatal(err)
		}
	}
	// The newest fetched date has no row. Other slices extend past it and
	// must neither move the date window nor contribute to these totals.
	put("date", "2026-10-25", "2026-11-08", []store.GARow{
		{Day: "2026-10-25", Sessions: 999}, // outside both periods
		{Day: "2026-10-26", Sessions: 10, Users: 4, EngagedSessions: 2, KeyEvents: 1},
		{Day: "2026-11-01", Sessions: 30, Users: 6, EngagedSessions: 18, KeyEvents: 3},
		{Day: "2026-11-02", Sessions: 80, Users: 50, EngagedSessions: 40, KeyEvents: 8},
		{Day: "2026-11-07", Sessions: 20, Users: 10, EngagedSessions: 20, KeyEvents: 2},
	})
	rows := []store.GARow{
		{Day: "2026-11-01", Dim: "/a", Sessions: 200},
		{Day: "2026-11-02", Dim: "/a", Sessions: 40, Users: 8, EngagedSessions: 10, KeyEvents: 2},
		{Day: "2026-11-07", Dim: "/a", Sessions: 20, Users: 4, EngagedSessions: 20, KeyEvents: 1},
		{Day: "2026-11-02", Dim: "/b", Sessions: 40, Users: 9, EngagedSessions: 8},
		{Day: "2026-11-01", Dim: "/gone", Sessions: 7},
		{Day: "2026-11-09", Dim: "/future", Sessions: 999},
	}
	put("landing", "2026-11-01", "2026-11-09", rows)
	put("channel", "2026-11-01", "2026-11-09", []store.GARow{
		{Day: "2026-11-01", Dim: "Organic Search", Sessions: 40},
		{Day: "2026-11-02", Dim: "Organic Search", Sessions: 75, EngagedSessions: 30},
		{Day: "2026-11-07", Dim: "Direct", Sessions: 25, EngagedSessions: 20},
		{Day: "2026-11-09", Dim: "Future", Sessions: 999},
	})
	svc := &TrafficService{Store: st}
	s, err := svc.Summary(ctx, site.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if s.Window.From != "2026-11-02" || s.Window.To != "2026-11-08" || s.Window.PrevFrom != "2026-10-26" || s.Window.PrevTo != "2026-11-01" || s.NewestDay != "2026-11-08" {
		t.Fatalf("window = %+v, newest %s", s.Window, s.NewestDay)
	}
	if s.Current != (TrafficTotals{Sessions: 100, Users: 60, EngagedSessions: 60, EngagementRate: .6, BounceRate: .4, KeyEvents: 10}) || s.Previous != (TrafficTotals{Sessions: 40, Users: 10, EngagedSessions: 20, EngagementRate: .5, BounceRate: .5, KeyEvents: 4}) {
		t.Fatalf("totals = %+v / %+v", s.Current, s.Previous)
	}
	if len(s.Daily) != 7 || len(s.PrevDaily) != 7 || s.Daily[0].Value != 80 || s.Daily[1].Value != 0 || s.Daily[6].Day != "2026-11-08" || s.Daily[6].Value != 0 || s.PrevDaily[0].Value != 10 || s.PrevDaily[6].Value != 30 {
		t.Fatalf("daily = %+v / %+v", s.Daily, s.PrevDaily)
	}
	if len(s.Landing) != 3 || s.Landing[0].Key != "/a" || s.Landing[0].Sessions != 60 || s.Landing[0].Users != 12 || s.Landing[0].KeyEvents != 3 || s.Landing[0].EngagementRate != .5 || s.Landing[0].PrevSessions != 200 || s.Landing[2].PrevSessions != 7 || s.Landing[2].EngagementRate != 0 {
		t.Fatalf("landing = %+v", s.Landing)
	}
	if len(s.Channels) != 2 || s.Channels[0].Key != "Organic Search" || s.Channels[0].Share != .75 || s.Channels[0].EngagementRate != .4 || s.Channels[0].PrevSessions != 40 {
		t.Fatalf("channels = %+v", s.Channels)
	}
	ov, err := (&OverviewService{Store: st}).Get(ctx, site.ID, 7)
	if err != nil || ov.Tiles[0].Current != s.Current.Sessions || ov.Tiles[0].Previous != s.Previous.Sessions || ov.Tiles[0].To != s.Window.To {
		t.Fatalf("overview differs: %+v, %v", ov.Tiles, err)
	}
	for _, days := range []int{28, 90, 0} {
		s, err := svc.Summary(ctx, site.ID, days)
		if err != nil || s.Window.Days != normDays(days) || len(s.Daily) != normDays(days) || len(s.PrevDaily) != normDays(days) {
			t.Fatalf("days %d = %+v, %v", days, s.Window, err)
		}
	}
}

func TestTrafficEmptyAndLimits(t *testing.T) {
	st := openStore(t)
	site, err := st.AddSite(ctx, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	svc := &TrafficService{Store: st}
	checkEmpty := func() {
		t.Helper()
		s, err := svc.Summary(ctx, site.ID, 7)
		if err != nil || s.Window.To != "" || s.Daily == nil || s.PrevDaily == nil || s.Landing == nil || s.Channels == nil || s.Current.EngagementRate != 0 {
			t.Fatalf("empty = %+v, %v", s, err)
		}
	}
	checkEmpty() // unbound
	if err := st.BindGA(ctx, site.ID, "a", "properties/1"); err != nil {
		t.Fatal(err)
	}
	checkEmpty() // bound, not fetched
	if _, err := svc.Summary(ctx, site.ID+1, 7); err == nil {
		t.Fatal("missing site must fail")
	}
	if err := st.ReplaceGA(ctx, site.ID, "date", "2026-11-08", "2026-11-08", nil, 1); err != nil {
		t.Fatal(err)
	}
	s, err := svc.Summary(ctx, site.ID, 7)
	if err != nil || s.Window.To != "2026-11-08" || len(s.Daily) != 7 || s.Current != (TrafficTotals{}) || len(s.Landing) != 0 {
		t.Fatalf("fetched zero traffic = %+v, %v", s, err)
	}
	rows := []store.GARow{}
	for i := 0; i < 510; i++ {
		rows = append(rows, store.GARow{Day: "2026-11-08", Dim: fmt.Sprintf("/%03d", i), Sessions: float64(i)})
	}
	for _, slice := range []string{"landing", "channel"} {
		if err := st.ReplaceGA(ctx, site.ID, slice, "2026-11-08", "2026-11-08", rows, 1); err != nil {
			t.Fatal(err)
		}
	}
	s, err = svc.Summary(ctx, site.ID, 7)
	if err != nil || len(s.Landing) != 50 || len(s.Channels) != 510 || s.Landing[0].Sessions != 509 || s.Landing[49].Sessions != 460 || s.Channels[0].Share != 0 {
		t.Fatalf("limits or zero denominator: landing %d, channels %d, %v", len(s.Landing), len(s.Channels), err)
	}
}
