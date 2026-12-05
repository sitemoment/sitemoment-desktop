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
	eq(srcs(a), []PortfolioSource{{"gsc", "Search Console", stateBackfilling, "", "2026-11-08", false}, {"ga", "GA4", stateBackfilling, "", "2026-11-07", false}})
	eq(srcs(b), []PortfolioSource{{"gsc", "Search Console", stateBackfilling, "", "", false}, {"bing", "Bing", stateDone, "", "2026-11-05", false}})
	eq(srcs(e), []PortfolioSource{{"mxdp", "产品数据", stateDone, "", "2026-11-08", false}})

	// One site per source: every source ends at that site's newest day, and
	// the numbers are the site's overview's.
	wantEnds := []PortfolioEnd{{"gsc", "Search Console", "2026-11-08"}, {"ga", "GA4", "2026-11-07"}, {"bing", "Bing", "2026-11-05"}, {"mxdp", "产品数据", "2026-11-08"}}
	if len(pf.Ends) != len(wantEnds) {
		t.Fatalf("ends = %+v", pf.Ends)
	}
	for i := range wantEnds {
		if pf.Ends[i] != wantEnds[i] {
			t.Errorf("end %d = %+v, want %+v", i, pf.Ends[i], wantEnds[i])
		}
	}
	ov := &OverviewService{Store: st}
	for _, row := range []PortfolioRow{a, b, e} {
		o, err := ov.Get(ctx, row.SiteID, 7)
		if err != nil {
			t.Fatal(err)
		}
		if o.Synced && (*row.Clicks != o.Current.Clicks || *row.PrevClicks != o.Previous.Clicks || *row.Impressions != o.Current.Impressions || *row.PrevImpressions != o.Previous.Impressions) {
			t.Errorf("%s gsc = %v/%v, overview %+v/%+v", row.Host, *row.Clicks, *row.Impressions, o.Current, o.Previous)
		}
		for _, tl := range o.Tiles {
			got := map[string]*float64{"sessions": row.Sessions, "avgEngagementSeconds": row.AvgEngagementSeconds, "bingClicks": row.BingClicks, "newUsers": row.NewUsers, "activeUsers": row.ActiveUsers, "errors": row.Errors, "rate5xx": row.Rate5xx}[tl.Metric]
			if got == nil || *got != tl.Current {
				t.Errorf("%s %s = %v, overview tile %v", row.Host, tl.Metric, got, tl.Current)
			}
		}
	}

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

// laggingSite adds a site with Search Console and GA4 data from 2026-09-01
// through last: 1 click / 10 impressions / 5 sessions a day, except last,
// which has 100 clicks / 1000 impressions / 50 sessions (so a window that
// ends at last differs from one that ends a day earlier).
func laggingSite(t *testing.T, st *store.Store, host, last string) store.Site {
	t.Helper()
	site, err := st.AddSite(ctx, host, 1)
	if err != nil {
		t.Fatal(err)
	}
	st.BindGSC(ctx, site.ID, "me@example.com", "sc-domain:"+host)
	st.BindGA(ctx, site.ID, "me@example.com", "properties/"+host)
	end, _ := time.Parse(store.DayLayout, last)
	var gsc []store.GSCRow
	var ga []store.GARow
	for d := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC); !d.After(end); d = d.AddDate(0, 0, 1) {
		day := d.Format(store.DayLayout)
		r, g := store.GSCRow{Day: day, Clicks: 1, Impressions: 10, Position: 5}, store.GARow{Day: day, Sessions: 5}
		if day == last {
			r.Clicks, r.Impressions, g.Sessions = 100, 1000, 50
		}
		gsc, ga = append(gsc, r), append(ga, g)
	}
	if err := st.ReplaceGSC(ctx, site.ID, "date", "2026-09-01", last, gsc, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceGA(ctx, site.ID, "date", "2026-09-01", last, ga, 1); err != nil {
		t.Fatal(err)
	}
	return site
}

func TestPortfolioCommonEndDay(t *testing.T) {
	st := openStore(t)
	laggingSite(t, st, "a.com", "2026-11-08")
	laggingSite(t, st, "b.com", "2026-11-07")
	pf, err := (&PortfolioService{Store: st}).Get(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(pf.Ends) != 2 || pf.Ends[0] != (PortfolioEnd{"gsc", "Search Console", "2026-11-07"}) || pf.Ends[1] != (PortfolioEnd{"ga", "GA4", "2026-11-07"}) {
		t.Fatalf("ends = %+v", pf.Ends)
	}
	// Both rows are 11-01..11-07 against 10-25..10-31: a.com's 11-08 is left
	// out, b.com's 11-07 is in.
	for _, c := range []struct {
		row                    PortfolioRow
		newest                 string
		clicks, imp, prev, ses float64
	}{{pf.Rows[0], "2026-11-08", 7, 70, 7, 35}, {pf.Rows[1], "2026-11-07", 106, 1060, 7, 80}} {
		r := c.row
		cur, err := st.GSCTotals(ctx, r.SiteID, "2026-11-01", "2026-11-07")
		if err != nil {
			t.Fatal(err)
		}
		ga, err := st.GATotals(ctx, r.SiteID, "2026-11-01", "2026-11-07")
		if err != nil {
			t.Fatal(err)
		}
		if *r.Clicks != c.clicks || *r.Clicks != cur.Clicks || *r.Impressions != c.imp || *r.Impressions != cur.Impressions || *r.PrevClicks != c.prev ||
			*r.Sessions != c.ses || *r.Sessions != ga.Sessions {
			t.Errorf("%s = clicks %v impressions %v prev %v sessions %v", r.Host, *r.Clicks, *r.Impressions, *r.PrevClicks, *r.Sessions)
		}
		for _, s := range r.Sources {
			if s.NewestDay != c.newest || s.Behind {
				t.Errorf("%s source = %+v", r.Host, s)
			}
		}
	}
	// The site's own overview still ends at its own newest day.
	ov, err := (&OverviewService{Store: st}).Get(ctx, pf.Rows[0].SiteID, 7)
	if err != nil || ov.To != "2026-11-08" || ov.Current.Clicks != 106 || len(ov.Tiles) != 1 || ov.Tiles[0].To != "2026-11-08" || ov.Tiles[0].Current != 80 {
		t.Fatalf("overview = %+v, %v", ov, err)
	}
}

func TestPortfolioBehindSite(t *testing.T) {
	st := openStore(t)
	laggingSite(t, st, "a.com", "2026-11-08")
	laggingSite(t, st, "b.com", "2026-11-07")
	laggingSite(t, st, "c.com", "2026-10-29")
	pf, err := (&PortfolioService{Store: st}).Get(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(pf.Ends) != 2 || pf.Ends[0].Day != "2026-11-07" || pf.Ends[1].Day != "2026-11-07" {
		t.Fatalf("ends = %+v", pf.Ends)
	}
	a, b, c := pf.Rows[0], pf.Rows[1], pf.Rows[2]
	if *a.Clicks != 7 || *a.Sessions != 35 || *b.Clicks != 106 || *b.Sessions != 80 {
		t.Errorf("a = %v/%v, b = %v/%v", *a.Clicks, *a.Sessions, *b.Clicks, *b.Sessions)
	}
	// c.com is 10 days behind: its own window, 10-23..10-29, flagged.
	if *c.Clicks != 106 || *c.PrevClicks != 7 || *c.Impressions != 1060 || *c.Sessions != 80 {
		t.Errorf("c = clicks %v prev %v impressions %v sessions %v", *c.Clicks, *c.PrevClicks, *c.Impressions, *c.Sessions)
	}
	for _, r := range []PortfolioRow{a, b, c} {
		for _, s := range r.Sources {
			if s.Behind != (r.Host == "c.com") {
				t.Errorf("%s %s behind = %v", r.Host, s.Source, s.Behind)
			}
		}
	}
	if c.Sources[0].NewestDay != "2026-10-29" {
		t.Errorf("c sources = %+v", c.Sources)
	}
}

func TestCommonEnds(t *testing.T) {
	common, behind := commonEnds([]map[string]string{
		{"gsc": "2026-11-08", "ga": "", "bing": "2026-11-01"},
		{"gsc": "2026-11-05", "mxdp": "2026-11-02"},
		{"gsc": "2026-11-04"},
	})
	// 11-05 is 3 days before 11-08 (still in), 11-04 is 4 (behind); ga has no data.
	if len(common) != 3 || common["gsc"] != "2026-11-05" || common["bing"] != "2026-11-01" || common["mxdp"] != "2026-11-02" {
		t.Errorf("common = %v", common)
	}
	if behind[0]["gsc"] || behind[1]["gsc"] || !behind[2]["gsc"] || len(behind[0])+len(behind[1])+len(behind[2]) != 1 {
		t.Errorf("behind = %v", behind)
	}
}

func TestPortfolioNoSites(t *testing.T) {
	pf, err := (&PortfolioService{Store: openStore(t)}).Get(ctx, 90)
	if err != nil || pf.Days != 90 || pf.Rows == nil || len(pf.Rows) != 0 || pf.Ends == nil || len(pf.Ends) != 0 {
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
	if got.Days != 7 || len(got.Rows) != len(want.Rows) || len(got.Ends) != len(want.Ends) || len(got.Ends) == 0 {
		t.Fatalf("agent portfolio = %+v", got)
	}
	for i, e := range got.Ends {
		if e.Source != want.Ends[i].Source || e.Label != want.Ends[i].Label || e.Day != want.Ends[i].Day {
			t.Fatalf("end %d = %+v", i, e)
		}
	}
	for i, r := range got.Rows {
		w := want.Rows[i]
		g, _ := json.Marshal([]any{r.Clicks, r.PrevClicks, r.Impressions, r.PrevImpressions, r.Sessions, r.BingClicks, r.Health, r.NewUsers, r.ActiveUsers, r.Errors, r.Rate5xx})
		x, _ := json.Marshal([]any{w.Clicks, w.PrevClicks, w.Impressions, w.PrevImpressions, w.Sessions, w.BingClicks, w.Health, w.NewUsers, w.ActiveUsers, w.Errors, w.Rate5xx})
		if r.Host != w.Host || string(g) != string(x) || len(r.Sources) != len(w.Sources) {
			t.Fatalf("row %d = %+v, want %+v", i, r, w)
		}
		for j, s := range r.Sources {
			if s.Source != w.Sources[j].Source || s.State != w.Sources[j].State || s.NewestDay != w.Sources[j].NewestDay || s.Behind != w.Sources[j].Behind {
				t.Fatalf("row %d source %d = %+v", i, j, s)
			}
		}
	}
}
