// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestGrowthServiceFindsOpportunitiesAcrossGSCAndGA4(t *testing.T) {
	st := openStore(t)
	site, err := st.AddSite(ctx, "thumbnailsnap.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindGSC(ctx, site.ID, "me@example.com", "sc-domain:thumbnailsnap.com"); err != nil {
		t.Fatal(err)
	}
	if err := st.BindGA(ctx, site.ID, "me@example.com", "properties/99"); err != nil {
		t.Fatal(err)
	}

	// Seed date slice so gscWindow resolves [2026-11-02, 2026-11-08] vs [2026-10-26, 2026-11-01].
	if err := st.ReplaceGSC(ctx, site.ID, "date", "2026-10-26", "2026-11-08", []store.GSCRow{
		{Day: "2026-10-28", Clicks: 50, Impressions: 1000, Position: 6},
		{Day: "2026-11-08", Clicks: 45, Impressions: 1200, Position: 6},
	}, 1); err != nil {
		t.Fatal(err)
	}
	// Seed query slice: one striking-distance query (pos 11.2, 400 impr), one low-CTR top-3 query, one decaying query.
	if err := st.ReplaceGSC(ctx, site.ID, "query", "2026-10-26", "2026-11-08", []store.GSCRow{
		{Day: "2026-11-05", Query: "ai podcast cover maker", Clicks: 6, Impressions: 400, Position: 11.2},
		{Day: "2026-11-05", Query: "youtube thumbnail generator", Clicks: 4, Impressions: 500, Position: 2.2},
		{Day: "2026-10-28", Query: "twitch banner size", Clicks: 30, Impressions: 300, Position: 3.0},
		{Day: "2026-11-05", Query: "twitch banner size", Clicks: 5, Impressions: 200, Position: 9.5},
	}, 1); err != nil {
		t.Fatal(err)
	}
	// Seed page slice: one low-CTR page, one decaying page that fell to 0 clicks.
	if err := st.ReplaceGSC(ctx, site.ID, "page", "2026-10-26", "2026-11-08", []store.GSCRow{
		{Day: "2026-11-05", Page: "https://thumbnailsnap.com/youtube", Clicks: 3, Impressions: 600, Position: 2.0},
		{Day: "2026-10-28", Page: "https://thumbnailsnap.com/twitch-banner", Clicks: 25, Impressions: 250, Position: 3.0},
	}, 1); err != nil {
		t.Fatal(err)
	}

	// Seed GA4 date + low-dwell landing page (80 sessions, only 10s avg dwell, 75% bounce).
	if err := st.ReplaceGA(ctx, site.ID, "date", "2026-11-02", "2026-11-08", []store.GARow{
		{Day: "2026-11-08", Sessions: 80, Users: 70, EngagedSessions: 20, EngagementSeconds: 800, PageViews: 90},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceGA(ctx, site.ID, "landing", "2026-11-02", "2026-11-08", []store.GARow{
		{Day: "2026-11-08", Dim: "/youtube", Sessions: 80, Users: 70, EngagedSessions: 20, EngagementSeconds: 800, PageViews: 90},
	}, 1); err != nil {
		t.Fatal(err)
	}

	svc := &GrowthService{Store: st}
	sg, err := svc.Site(ctx, site.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(sg.Striking) == 0 || sg.Striking[0].Query != "ai podcast cover maker" {
		t.Fatalf("striking = %+v", sg.Striking)
	}
	if len(sg.LowCTRQueries) == 0 || sg.LowCTRQueries[0].Query != "youtube thumbnail generator" {
		t.Fatalf("lowCtrQueries = %+v", sg.LowCTRQueries)
	}
	if len(sg.LowCTRPages) == 0 || sg.LowCTRPages[0].Page != "https://thumbnailsnap.com/youtube" {
		t.Fatalf("lowCtrPages = %+v", sg.LowCTRPages)
	}
	if len(sg.DecliningPages) == 0 || sg.DecliningPages[0].Page != "https://thumbnailsnap.com/twitch-banner" || sg.DecliningPages[0].PrevClicks != 25 {
		t.Fatalf("decliningPages = %+v", sg.DecliningPages)
	}
	if len(sg.LowDwellLandings) != 1 || sg.LowDwellLandings[0].AvgEngagementSeconds != 10 || sg.LowDwellLandings[0].BounceRate != 0.75 {
		t.Fatalf("lowDwellLandings = %+v", sg.LowDwellLandings)
	}
	if len(sg.Actions) < 4 {
		t.Fatalf("actions = %+v, want >= 4", sg.Actions)
	}

	pfActions, err := svc.Portfolio(ctx, 7)
	if err != nil || len(pfActions) != len(sg.Actions) {
		t.Fatalf("portfolio actions = %+v, %v", pfActions, err)
	}
}

func TestGrowthServiceEmptySiteNonNilSlices(t *testing.T) {
	st := openStore(t)
	site, err := st.AddSite(ctx, "empty.example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	svc := &GrowthService{Store: st}
	sg, err := svc.Site(ctx, site.ID, 28)
	if err != nil {
		t.Fatal(err)
	}
	if sg.Actions == nil || sg.Striking == nil || sg.LowCTRQueries == nil || sg.LowCTRPages == nil || sg.DecliningQueries == nil || sg.DecliningPages == nil || sg.LowDwellLandings == nil {
		t.Fatalf("expected non-nil empty slices for JSON serialization, got %+v", sg)
	}
}
