// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestGoogleSearch(t *testing.T) {
	st := openStore(t) // t.TempDir(), never the user's data directory.
	site, err := st.AddSite(ctx, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindGSC(ctx, site.ID, "a", "sc-domain:example.com"); err != nil {
		t.Fatal(err)
	}
	put := func(slice, from, to string, rows []store.GSCRow) {
		t.Helper()
		if err := st.ReplaceGSC(ctx, site.ID, slice, from, to, rows, 1); err != nil {
			t.Fatal(err)
		}
	}
	// An empty latest date still sets the window; dimension slices must not move it.
	put("date", "2026-10-25", "2026-11-08", []store.GSCRow{
		{Day: "2026-10-25", Clicks: 999, Impressions: 999},
		{Day: "2026-10-26", Clicks: 3, Impressions: 100, Position: 20},
		{Day: "2026-11-01", Clicks: 1, Impressions: 100, Position: 10},
		{Day: "2026-11-02", Clicks: 8, Impressions: 100, Position: 2},
		{Day: "2026-11-07", Clicks: 2, Impressions: 100, Position: 4},
	})
	put("page", "2026-10-25", "2026-11-09", []store.GSCRow{
		{Day: "2026-10-25", Page: "/a", Clicks: 999},
		{Day: "2026-11-01", Page: "/a", Clicks: 20},
		{Day: "2026-11-02", Page: "/a", Clicks: 4, Impressions: 10, Position: 10},
		{Day: "2026-11-07", Page: "/a", Clicks: 6, Impressions: 90, Position: 2},
		{Day: "2026-11-02", Page: "/b", Clicks: 10, Impressions: 50, Position: 8},
		{Day: "2026-11-02", Page: "/c", Clicks: 10, Impressions: 50, Position: 8},
		{Day: "2026-11-02", Page: "/zero", Position: 99},
		{Day: "2026-11-09", Page: "/future", Clicks: 999},
	})
	put("query", "2026-11-01", "2026-11-09", []store.GSCRow{
		{Day: "2026-11-01", Query: "a", Impressions: 20, Position: 10},
		{Day: "2026-11-02", Query: "a", Clicks: 8, Impressions: 20, Position: 2},
		{Day: "2026-11-09", Query: "future", Clicks: 999},
	})
	svc := &SearchService{Store: st}
	s, err := svc.Google(ctx, site.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if s.Window != (ProductWindow{Days: 7, From: "2026-11-02", To: "2026-11-08", PrevFrom: "2026-10-26", PrevTo: "2026-11-01"}) || s.NewestDay != "2026-11-08" || s.Property != "sc-domain:example.com" {
		t.Fatalf("window/binding = %+v", s)
	}
	if s.Current != (store.Totals{Clicks: 10, Impressions: 200, CTR: .05, Position: 3}) || s.Previous != (store.Totals{Clicks: 4, Impressions: 200, CTR: .02, Position: 15}) {
		t.Fatalf("totals = %+v / %+v", s.Current, s.Previous)
	}
	if len(s.Daily) != 7 || len(s.PrevDaily) != 7 || s.Daily[0].Clicks != 8 || s.Daily[1].Clicks != 0 || s.Daily[6].Day != "2026-11-08" || s.PrevDaily[0].Clicks != 3 || s.PrevDaily[6].Clicks != 1 {
		t.Fatalf("daily = %+v / %+v", s.Daily, s.PrevDaily)
	}
	if len(s.Pages) != 4 || s.Pages[0] != (store.PageStat{Page: "/a", Clicks: 10, Impressions: 100, CTR: .1, Position: 2.8, PrevClicks: 20}) || s.Pages[1].Page != "/b" || s.Pages[1].PrevClicks != 0 || s.Pages[2].Page != "/c" || s.Pages[3].Position != 0 || s.Pages[3].CTR != 0 {
		t.Fatalf("pages = %+v", s.Pages)
	}
	if len(s.Queries) != 1 || s.Queries[0].Clicks != 8 || s.Queries[0].PrevPosition == nil || *s.Queries[0].PrevPosition != 10 {
		t.Fatalf("queries = %+v", s.Queries)
	}
	for _, days := range []int{7, 28, 90, 0, -1, 8} {
		s, err := svc.Google(ctx, site.ID, days)
		if err != nil {
			t.Fatal(err)
		}
		ov, err := (&OverviewService{Store: st}).Get(ctx, site.ID, days)
		if err != nil || s.Window.Days != normDays(days) || s.Window.From != ov.From || s.Window.To != ov.To || s.Window.PrevFrom != ov.PrevFrom || s.Window.PrevTo != ov.PrevTo || s.Current != ov.Current || s.Previous != ov.Previous || !reflect.DeepEqual(s.Daily, ov.Daily) || !reflect.DeepEqual(s.PrevDaily, ov.PrevDaily) {
			t.Fatalf("days %d differs from overview: %+v, %+v, %v", days, s, ov, err)
		}
	}
}

func TestGoogleSearchEmptyAndLimits(t *testing.T) {
	st := openStore(t)
	site, err := st.AddSite(ctx, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	svc := &SearchService{Store: st}
	checkEmpty := func() {
		t.Helper()
		s, err := svc.Google(ctx, site.ID, 7)
		if err != nil || s.Window.To != "" || s.NewestDay != "" || s.Daily == nil || s.PrevDaily == nil || s.Queries == nil || s.Pages == nil || s.Current != (store.Totals{}) {
			t.Fatalf("empty = %+v, %v", s, err)
		}
	}
	checkEmpty()
	if err := st.BindGSC(ctx, site.ID, "a", "sc-domain:example.com"); err != nil {
		t.Fatal(err)
	}
	checkEmpty()
	if _, err := svc.Google(ctx, site.ID+1, 7); err == nil {
		t.Fatal("missing site must fail")
	}
	if err := st.ReplaceGSC(ctx, site.ID, "date", "2026-11-08", "2026-11-08", nil, 1); err != nil {
		t.Fatal(err)
	}
	s, err := svc.Google(ctx, site.ID, 7)
	if err != nil || s.Window.To != "2026-11-08" || len(s.Daily) != 7 || len(s.PrevDaily) != 7 || s.Current != (store.Totals{}) || len(s.Pages) != 0 || len(s.Queries) != 0 {
		t.Fatalf("fetched zero search = %+v, %v", s, err)
	}
	rows := []store.GSCRow{}
	for i := 0; i < 60; i++ {
		rows = append(rows, store.GSCRow{Day: "2026-11-08", Query: fmt.Sprintf("q%02d", i), Page: fmt.Sprintf("/%02d", i), Clicks: float64(i), Impressions: 100})
	}
	for _, slice := range []string{"query", "page"} {
		if err := st.ReplaceGSC(ctx, site.ID, slice, "2026-11-08", "2026-11-08", rows, 1); err != nil {
			t.Fatal(err)
		}
	}
	s, err = svc.Google(ctx, site.ID, 7)
	if err != nil || len(s.Pages) != 50 || len(s.Queries) != 50 || s.Pages[0].Clicks != 59 || s.Pages[49].Clicks != 10 || s.Queries[0].Clicks != 59 || s.Queries[49].Clicks != 10 {
		t.Fatalf("limits = %+v, %v", s, err)
	}
}
