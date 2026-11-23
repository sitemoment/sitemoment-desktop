// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// portfolioSites adds two sites next to seededProduct's example.com (product
// data only, health 70):
//   - alpha.com: Search Console and GA4 with data, health 88;
//   - bravo.com: Search Console bound without data, Bing with data, no check.
func portfolioSites(t *testing.T) (*store.Store, map[string]int64) {
	t.Helper()
	p, _, example := seededProduct(t)
	st := p.Store
	ids := map[string]int64{"example.com": example.ID}
	addCheck := func(siteID int64, score int) {
		id, err := st.StartCrawl(ctx, siteID, "manual", 1)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.FinishCrawl(ctx, store.Crawl{ID: id, FinishedAt: 2, Score: score}, nil); err != nil {
			t.Fatal(err)
		}
	}
	addCheck(example.ID, 70)

	alpha, _ := st.AddSite(ctx, "alpha.com", 1)
	ids["alpha.com"] = alpha.ID
	st.BindGSC(ctx, alpha.ID, "me@example.com", "sc-domain:alpha.com")
	st.BindGA(ctx, alpha.ID, "me@example.com", "properties/1")
	var gsc []store.GSCRow
	for d := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC); !d.After(time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC)); d = d.AddDate(0, 0, 1) {
		r := store.GSCRow{Day: d.Format(store.DayLayout), Clicks: 1, Impressions: 10, Position: 5}
		if d.Day() >= 2 && d.Month() == 11 {
			r.Clicks, r.Impressions = 3, 30
		}
		gsc = append(gsc, r)
	}
	if err := st.ReplaceGSC(ctx, alpha.ID, "date", "2026-10-26", "2026-11-08", gsc, 1); err != nil {
		t.Fatal(err)
	}
	var ga []store.GARow
	for d := 1; d <= 7; d++ {
		ga = append(ga, store.GARow{Day: "2026-11-0" + string(rune('0'+d)), Sessions: 5})
	}
	if err := st.ReplaceGA(ctx, alpha.ID, "date", "2026-11-01", "2026-11-07", ga, 1); err != nil {
		t.Fatal(err)
	}
	addCheck(alpha.ID, 88)

	bravo, _ := st.AddSite(ctx, "bravo.com", 1)
	ids["bravo.com"] = bravo.ID
	st.BindGSC(ctx, bravo.ID, "me@example.com", "sc-domain:bravo.com")
	st.BindBing(ctx, bravo.ID, "bing-1234", "https://bravo.com/")
	var bing []store.BingDay
	for d := 1; d <= 5; d++ {
		bing = append(bing, store.BingDay{Day: "2026-11-0" + string(rune('0'+d)), Clicks: 2, Impressions: 9})
	}
	if err := st.ReplaceBingDaily(ctx, bravo.ID, bing, 1); err != nil {
		t.Fatal(err)
	}
	return st, ids
}

func TestPortfolio(t *testing.T) {
	st, ids := portfolioSites(t)
	p := &PortfolioService{Store: st, Sync: &SyncService{Store: st}}
	pf, err := p.Get(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if pf.Days != 7 || len(pf.Rows) != 3 {
		t.Fatalf("portfolio = %+v", pf)
	}
	a, b, e := pf.Rows[0], pf.Rows[1], pf.Rows[2]
	if a.Host != "alpha.com" || b.Host != "bravo.com" || e.Host != "example.com" || a.SiteID != ids["alpha.com"] {
		t.Fatalf("rows = %+v", pf.Rows)
	}

	// Raw JSON: unbound or empty sources are null, never 0.
	type want map[string]any
	check := func(row PortfolioRow, w want) {
		t.Helper()
		raw, _ := json.Marshal(row)
		var got map[string]any
		json.Unmarshal(raw, &got)
		for k, v := range w {
			if got[k] != v {
				t.Errorf("%s %s = %v, want %v", row.Host, k, got[k], v)
			}
		}
	}
	// alpha.com: GSC 11-02..11-08 3 clicks / 30 impressions a day, 10-26..11-01 1 / 10; GA4 ends 11-07 (5 a day).
	check(a, want{"clicks": 21.0, "prevClicks": 7.0, "impressions": 210.0, "prevImpressions": 70.0, "sessions": 35.0, "bingClicks": nil,
		"health": 88.0, "newUsers": nil, "activeUsers": nil, "errors": nil, "rate5xx": nil})
	// bravo.com: Search Console bound but empty, Bing 11-01..11-05 2 a day.
	check(b, want{"clicks": nil, "prevClicks": nil, "impressions": nil, "prevImpressions": nil, "sessions": nil, "bingClicks": 10.0,
		"health": nil, "newUsers": nil, "activeUsers": nil, "errors": nil, "rate5xx": nil})
	// example.com: the product tiles' numbers (see TestProductSummaryAndTiles).
	check(e, want{"clicks": nil, "prevClicks": nil, "impressions": nil, "prevImpressions": nil, "sessions": nil, "bingClicks": nil,
		"health": 70.0, "newUsers": 2.0, "activeUsers": 2.0, "errors": 7.0, "rate5xx": 10.0 / 1010})

	srcs := func(row PortfolioRow) []PortfolioSource { return row.Sources }
	eq := func(got, want []PortfolioSource) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("sources = %+v, want %+v", got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("source %d = %+v, want %+v", i, got[i], want[i])
			}
		}
	}
	eq(srcs(a), []PortfolioSource{{"gsc", "Search Console", stateBackfilling, "", "2026-11-08"}, {"ga", "GA4", stateBackfilling, "", "2026-11-07"}})
	eq(srcs(b), []PortfolioSource{{"gsc", "Search Console", stateBackfilling, "", ""}, {"bing", "Bing", stateDone, "", "2026-11-05"}})
	eq(srcs(e), []PortfolioSource{{"mxdp", "产品数据", stateDone, "", "2026-11-08"}})

	// 28 days: GSC's 28-day window covers all 14 days, the period before none.
	pf, err = p.Get(ctx, 28)
	if err != nil || pf.Days != 28 {
		t.Fatal(pf, err)
	}
	check(pf.Rows[0], want{"clicks": 28.0, "prevClicks": 0.0, "impressions": 280.0, "prevImpressions": 0.0, "sessions": 35.0})
	// Anything but 7, 28, 90 is 28; without a SyncService the states are empty.
	pf, err = (&PortfolioService{Store: st}).Get(ctx, 5)
	if err != nil || pf.Days != 28 || pf.Rows[2].Sources[0].State != "" || pf.Rows[2].Sources[0].NewestDay != "2026-11-08" {
		t.Fatalf("no sync service = %+v, %v", pf, err)
	}
}

func TestPortfolioNoSites(t *testing.T) {
	pf, err := (&PortfolioService{Store: openStore(t)}).Get(ctx, 90)
	if err != nil || pf.Days != 90 || pf.Rows == nil || len(pf.Rows) != 0 {
		t.Fatalf("empty = %+v, %v", pf, err)
	}
}

func TestAgentPortfolio(t *testing.T) {
	st, _ := portfolioSites(t)
	svc := &PortfolioService{Store: st, Sync: &SyncService{Store: st}}
	want, err := svc.Get(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	got, err := AgentPortfolio{Service: svc}.Portfolio(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if got.Days != 7 || len(got.Rows) != len(want.Rows) {
		t.Fatalf("agent portfolio = %+v", got)
	}
	for i, r := range got.Rows {
		w := want.Rows[i]
		g, _ := json.Marshal([]any{r.Clicks, r.PrevClicks, r.Impressions, r.PrevImpressions, r.Sessions, r.BingClicks, r.Health, r.NewUsers, r.ActiveUsers, r.Errors, r.Rate5xx})
		x, _ := json.Marshal([]any{w.Clicks, w.PrevClicks, w.Impressions, w.PrevImpressions, w.Sessions, w.BingClicks, w.Health, w.NewUsers, w.ActiveUsers, w.Errors, w.Rate5xx})
		if r.Host != w.Host || string(g) != string(x) || len(r.Sources) != len(w.Sources) {
			t.Fatalf("row %d = %+v, want %+v", i, r, w)
		}
		for j, s := range r.Sources {
			if s.Source != w.Sources[j].Source || s.State != w.Sources[j].State || s.NewestDay != w.Sources[j].NewestDay {
				t.Fatalf("row %d source %d = %+v", i, j, s)
			}
		}
	}
}
