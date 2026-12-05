// SPDX-License-Identifier: AGPL-3.0-or-later

package sitesource

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/service"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestReader(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	site, err := st.AddSite(ctx, "shop.example", 1)
	if err != nil {
		t.Fatal(err)
	}
	const base = "https://shop.example/mxdp/v1"
	if err := st.BindMXDP(ctx, site.ID, base); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMXDPProduct(ctx, base, store.MXDPProduct{SiteID: site.ID, ProductID: "shop", Name: "Shop", FetchedAt: 1,
		Manifest: `{"attributes":[{"key":"plan","type":"string"}],"event_types":[{"type":"signup"},{"type":"active_day"}]}`}); err != nil {
		t.Fatal(err)
	}
	people := []store.MXDPPerson{
		{ID: "p1", UpdatedAt: 100, DisplayName: "Ada", Locale: "zh-CN",
			Data: `{"identities":[{"kind":"email","value":"ada@x.example","verified":true},{"kind":"google","value":"g-1"},{"kind":"x","value":""}],"attributes":{"plan":"pro","tags":["a","b"]},"url":"https://shop.example/admin/p1"}`},
		{ID: "p2", UpdatedAt: 200, Deleted: true, Reason: "opted_out", Data: "{}"},
	}
	if err := st.PutMXDPPeople(ctx, site.ID, base, people, "c", 1); err != nil {
		t.Fatal(err)
	}
	events := []store.MXDPEvent{
		{ID: "e1", PersonID: "p1", Type: "active_day", OccurredAt: 50, UpdatedAt: 50, Day: "2026-12-01", Data: "{}"},
		{ID: "e2", PersonID: "p1", Type: "signup", OccurredAt: 60, UpdatedAt: 60, Day: "2026-12-01", Title: "Joined", Data: `{"body_markdown":"hi","attributes":{"method":"google"}}`},
	}
	if err := st.PutMXDPEvents(ctx, site.ID, base, events, "c", 1); err != nil {
		t.Fatal(err)
	}

	r, err := Open(st, service.SiteBase(site.ID))
	if err != nil {
		t.Fatal(err)
	}
	m, err := r.Manifest(ctx)
	if err != nil || m.Source.ID != "shop-example" || m.Source.Name != "Shop" || !m.Can("events") || len(m.Attributes) != 3 || len(m.EventTypes) != 2 {
		t.Fatalf("manifest %+v, %v", m, err)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("manifest isn't valid GCSP: %v", err)
	}

	page, err := r.Page(ctx, "people", "", 1)
	if err != nil || len(page.Items) != 1 || !page.HasMore || page.NextCursor == nil {
		t.Fatalf("first people page %+v, %v", page, err)
	}
	p, err := gcsp.ParsePerson(page.Items[0])
	if err != nil {
		t.Fatalf("person isn't valid GCSP: %v", err)
	}
	if p.ExternalID != "p1" || p.Locale != "zh-CN" || len(p.Identities) != 2 || p.Identities[1].Kind != "other" || p.Attributes["tags"] != `["a","b"]` {
		t.Fatalf("person %+v", p)
	}
	page, err = r.Page(ctx, "people", *page.NextCursor, 1)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("second people page %+v, %v", page, err)
	}
	if p, err := gcsp.ParsePerson(page.Items[0]); err != nil || !p.Deleted || p.Reason != "opted_out" {
		t.Fatalf("tombstone %+v, %v", p, err)
	}
	end, err := r.Page(ctx, "people", *page.NextCursor, 1)
	if err != nil || len(end.Items) != 0 || end.NextCursor == nil || *end.NextCursor != *page.NextCursor {
		t.Fatalf("past the end %+v, %v", end, err)
	}

	// Events: active_day is left out, the position still moves past it.
	page, err = r.Page(ctx, "events", "", 10)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("events %+v, %v", page, err)
	}
	e, err := gcsp.ParseEvent(page.Items[0])
	if err != nil || e.Type != "signup" || e.BodyMarkdown != "hi" || e.Attributes["method"] != "google" {
		t.Fatalf("event %+v, %v", e, err)
	}
	if _, err := r.Page(ctx, "people", "nonsense", 1); err != gcsp.ErrInvalidCursor {
		t.Fatalf("bad cursor: %v", err)
	}
	if _, err := Open(st, "https://example.com"); err == nil {
		t.Fatal("opened a URL")
	}
}
