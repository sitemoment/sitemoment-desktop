// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package service

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp"
)

// fakeSite is a SiteMoment site's product data, as sitesource reads it.
type fakeSite struct {
	people, events []any
}

func (f *fakeSite) Manifest(context.Context) (gcsp.Manifest, error) {
	return gcsp.Manifest{Protocol: gcsp.Protocol, Source: gcsp.SourceInfo{ID: "shop-example", Name: "Shop"}, Capabilities: []string{"people", "events"},
		Attributes: []gcsp.AttributeSpec{{Key: "plan"}}, EventTypes: []gcsp.EventType{{Type: "signup", Label: "Signed up"}}}, nil
}

func (f *fakeSite) Page(_ context.Context, stream, cursor string, _ int) (gcsp.Page, error) {
	items := f.people
	if stream == "events" {
		items = f.events
	}
	var page gcsp.Page
	if cursor == "" {
		for _, it := range items {
			b, _ := json.Marshal(it)
			page.Items = append(page.Items, b)
		}
	}
	end := "end"
	page.NextCursor = &end
	return page, nil
}

// 站点=项目: every person of a site source becomes a contact of the site's project; a contact
// matched by a verified email joins the project when it has none; events reach the timeline.
func TestSiteSourceMakesContacts(t *testing.T) {
	s := newService(t, "blank")
	ctx := context.Background()
	known := call(t, s, "contact.create", Args{"Name": "Ada Known", "Email": "ada@shop.example"}).(map[string]any)["slug"].(string)
	site := &fakeSite{
		people: []any{
			gcsp.Person{ExternalID: "p1", UpdatedAt: "2026-12-01T00:00:00Z", DisplayName: "Ada", Identities: []gcsp.Identity{{Kind: "email", Value: "ada@shop.example", Verified: true}}},
			gcsp.Person{ExternalID: "p2", UpdatedAt: "2026-12-01T00:00:00Z", DisplayName: "Bo New", Identities: []gcsp.Identity{{Kind: "email", Value: "bo@new.example", Verified: true}}, Attributes: map[string]any{"plan": "pro"}},
		},
		events: []any{gcsp.Event{ExternalID: "e1", PersonExternalID: "p2", OccurredAt: "2026-12-01T01:00:00Z", Type: "signup"}},
	}
	s.Sites = func(base string) (gcsp.Reader, error) { return site, nil }

	id, err := s.EnsureSiteSource(ctx, SiteSource{Base: SiteBase(7), Host: "shop.example"})
	if err != nil {
		t.Fatal(err)
	}
	if again, err := s.EnsureSiteSource(ctx, SiteSource{Base: SiteBase(7), Host: "shop.example"}); err != nil || again != id {
		t.Fatalf("second connect %s, %v", again, err)
	}
	counts, err := s.SyncSource(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if counts.People != 2 || counts.Created != 1 || counts.Linked != 2 {
		t.Fatalf("counts %+v", counts)
	}
	contacts, err := s.Rows(ctx, "contacts")
	if err != nil {
		t.Fatal(err)
	}
	if len(contacts) != 2 {
		t.Fatalf("%d contacts", len(contacts))
	}
	for _, c := range contacts {
		if c.Text("Campaign") != "shop.example" {
			t.Errorf("%s is in project %q", c.Text("Slug"), c.Text("Campaign"))
		}
	}
	i := slices.IndexFunc(contacts, func(r Row) bool { return r.Text("Slug") != known })
	created := contacts[i].Text("Slug")
	if contacts[i].Text("Name") != "Bo New" || contacts[i].Text("Email") != "bo@new.example" {
		t.Errorf("created %+v", contacts[i].Values)
	}
	timeline := call(t, s, "contact.get", Args{"slug": created}).(map[string]any)["timeline"].([]Row)
	if !slices.ContainsFunc(timeline, func(r Row) bool { return strings.Contains(r.Text("Title"), "Signed up") }) {
		t.Errorf("timeline %+v", timeline)
	}
	config, _ := s.Workspace.LoadConfig()
	if !slices.Contains(config.Contacts.Campaigns, "shop.example") {
		t.Errorf("projects %v", config.Contacts.Campaigns)
	}
	// A second sync changes nothing.
	if counts, err := s.SyncSource(ctx, id); err != nil || counts.Created != 0 {
		t.Fatalf("second sync %+v, %v", counts, err)
	}
	if rows, _ := s.Rows(ctx, "contacts"); len(rows) != 2 {
		t.Fatalf("%d contacts after the second sync", len(rows))
	}
}
