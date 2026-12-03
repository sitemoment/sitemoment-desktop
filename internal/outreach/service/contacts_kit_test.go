// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package service

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/store"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
)

// newService makes a workspace from template with its contacts workbook, served by kits from the
// SDK bundle.
func newService(t *testing.T, template string) *Service {
	t.Helper()
	ws, err := core.CreateWorkspace(filepath.Join(t.TempDir(), "ws"), template)
	if err != nil {
		t.Fatal(err)
	}
	pool := kitpool.New(ws.Root, bundle(t), core.Version)
	t.Cleanup(pool.Close)
	config, _ := ws.LoadConfig()
	if err := CreateContacts(context.Background(), pool, config); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "app.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	settings := map[string]any{"followupDays": 7}
	return &Service{Workspace: ws, Docs: NewDocs(pool, func(string, any) {}), DB: db, Settings: func() map[string]any { return settings },
		Mail: &MailState{Fetcher: mail.IMAP{}, Secrets: secret.NewMemory()}}
}

func call(t *testing.T, s *Service, action string, in Args) any {
	t.Helper()
	out, err := s.Call(context.Background(), action, in)
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	return out
}

func callErr(t *testing.T, s *Service, action string, in Args) string {
	t.Helper()
	_, err := s.Call(context.Background(), action, in)
	if err == nil {
		t.Fatalf("%s %v: no error", action, in)
	}
	return err.Error()
}

// The Rust version's profile and channels tests, without sources (M4) and without upgrading old
// workspaces (the Go version doesn't open them).
func TestContacts(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	slug := call(t, s, "contact.create", Args{"Name": "Nora Field", "Email": "nora.field@university.example"}).(map[string]any)["slug"].(string)
	if slug != "nora-field" {
		t.Fatalf("slug %q", slug)
	}
	if second := call(t, s, "contact.create", Args{"Name": "Nora Field"}).(map[string]any)["slug"]; second != "nora-field-2" {
		t.Errorf("second Nora: %v", second)
	}
	if !strings.Contains(callErr(t, s, "contact.create", Args{"Name": "  "}), "Enter a name") {
		t.Error("an empty name was accepted")
	}
	nora, _ := s.Contact(ctx, slug)
	if nora.Text("Language") != "English" || nora.Text("Stage") == "" {
		t.Errorf("defaults: %+v", nora.Values)
	}

	// Custom profile fields: add, fill, extend a select with a new choice.
	call(t, s, "contact.field_add", Args{"title": "Phone", "type": "text"})
	call(t, s, "contact.field_add", Args{"title": "Relationship", "type": "single_select", "choices": []any{"Friend"}})
	call(t, s, "contact.field_add", Args{"title": "电话", "type": "text"})
	if !strings.Contains(callErr(t, s, "contact.field_add", Args{"title": "phone", "type": "text"}), "already exists") {
		t.Error("a field with the same title was added")
	}
	callErr(t, s, "contact.field_add", Args{"title": "x", "type": "formula"})
	call(t, s, "contact.field_choice", Args{"title": "Relationship", "choice": "Client"})
	call(t, s, "contact.field_choice", Args{"title": "Relationship", "choice": "Client"})
	call(t, s, "contact.update", Args{"slug": slug, "values": map[string]any{"Phone": "+86 138 0000 0000", "Relationship": "Client", "电话": "010"}})
	fields := call(t, s, "contact.fields", nil).([]map[string]any)
	i := slices.IndexFunc(fields, func(f map[string]any) bool { return f["title"] == "Relationship" })
	if i < 0 || !slices.Equal(fields[i]["choices"].([]string), []string{"Friend", "Client"}) {
		t.Errorf("Relationship: %+v", fields[i])
	}
	if !slices.ContainsFunc(fields, func(f map[string]any) bool { return f["title"] == "Slug" && f["system"] == true }) {
		t.Error("Slug isn't a system field")
	}
	table, _ := s.Table(ctx, "contacts")
	for _, f := range table.Fields {
		if f.Title == "Phone" && f.Name != "phone" || f.Title == "Primary channel" && f.Name != "primary_channel" {
			t.Errorf("field %s is named %s", f.Title, f.Name)
		}
	}
	detail := call(t, s, "contact.get", Args{"slug": slug}).(map[string]any)
	values := detail["contact"].(Row).Values
	if values["Phone"] != "+86 138 0000 0000" || values["Relationship"] != "Client" || values["电话"] != "010" {
		t.Errorf("contact %+v", values)
	}
	if !strings.Contains(detail["dossier"].(string), "# Nora Field") || detail["dossierPath"] != "people/nora-field.md" {
		t.Errorf("dossier %q", detail["dossier"])
	}

	// Updates: the slug is the app's, the stage a configured one, the Agent limited.
	if !strings.Contains(callErr(t, s, "contact.update", Args{"slug": slug, "values": map[string]any{"Slug": "x"}}), "Slug") {
		t.Error("the slug changed")
	}
	callErr(t, s, "contact.update", Args{"slug": slug, "values": map[string]any{"Stage": "No such stage"}})
	callErr(t, s, "contact.update", Args{"slug": slug, "values": map[string]any{"Name": ""}})
	callErr(t, s, "contact.update", Args{"slug": slug, "values": map[string]any{"No such field": "x"}})
	if err := s.UpdateContact(ctx, slug, map[string]any{"Hook": "x"}, true); err == nil {
		t.Error("the Agent changed the Hook")
	}
	if err := s.UpdateContact(ctx, slug, map[string]any{"Next action": "Write"}, true); err != nil {
		t.Error(err)
	}

	// Channels: the profile's Email is one; duplicates and unknown kinds are refused.
	call(t, s, "contact.update", Args{"slug": slug, "values": map[string]any{"Email": "Nora@Example.com"}})
	if created := call(t, s, "channel.add", Args{"slug": slug, "kind": "whatsapp", "value": "+1 555 0100", "source": "test"}).(map[string]any)["created"]; created != true {
		t.Error("whatsapp not added")
	}
	if created := call(t, s, "channel.add", Args{"slug": slug, "kind": "email", "value": "nora@example.COM", "source": "test"}).(map[string]any)["created"]; created != false {
		t.Error("a duplicate email channel was added")
	}
	callErr(t, s, "channel.add", Args{"slug": slug, "kind": "myspace", "value": "a", "source": "test"})
	callErr(t, s, "channel.add", Args{"slug": "nobody", "kind": "x", "value": "a", "source": "test"})
	detail = call(t, s, "contact.get", Args{"slug": slug}).(map[string]any)
	var kinds []string
	for _, c := range detail["channels"].([]Row) {
		kinds = append(kinds, c.Text("Kind"))
	}
	if !slices.Equal(kinds, []string{"email", "whatsapp"}) {
		t.Errorf("channels %v", kinds)
	}
	addresses := call(t, s, "contact.addresses", Args{"slug": slug}).([]string)
	if !slices.Equal(addresses, []string{"nora@example.com"}) {
		t.Errorf("addresses %v", addresses)
	}
	if err := s.RecipientGuard(ctx, slug, "Nora <NORA@example.com>"); err != nil {
		t.Error(err)
	}
	if err := s.RecipientGuard(ctx, slug, "nora@exampel.com"); err == nil {
		t.Error("an unknown recipient passed")
	}

	// Timeline: a reply moves Last reply and the stage forward, once per Message-ID.
	config, _ := s.config()
	for range 2 {
		if err := s.AddInteraction(ctx, Interaction{Slug: slug, Channel: "email", Kind: "message", Direction: "in", Title: "Re: hello", MessageID: "<1@x>", At: "2026-11-01T10:00:00.000Z"}); err != nil {
			t.Fatal(err)
		}
	}
	nora, _ = s.Contact(ctx, slug)
	timeline := call(t, s, "contact.get", Args{"slug": slug}).(map[string]any)["timeline"].([]Row)
	if len(timeline) != 1 || nora.Text("Last reply") != "2026-11-01T10:00:00.000Z" || nora.Text("Stage") != config.First(core.RoleActive) {
		t.Errorf("timeline %d, contact %+v", len(timeline), nora.Values)
	}

	// Bulk edits, follow-ups, CSV export and field history.
	other := call(t, s, "contact.create", Args{"Name": "Second"}).(map[string]any)["slug"]
	stage := config.Labels()[1]
	call(t, s, "contact.bulk_update", Args{"slugs": []any{slug, other}, "values": map[string]any{"Stage": stage}})
	callErr(t, s, "contact.bulk_update", Args{"slugs": []any{slug}, "values": map[string]any{"Stage": "No such stage"}})
	call(t, s, "contact.bulk_follow_up", Args{"slugs": []any{slug, other}, "days": 3.0})
	second, _ := s.Contact(ctx, other.(string))
	if second.Text("Stage") != stage || second.Text("Follow up") == "" {
		t.Errorf("second %+v", second.Values)
	}
	// A contact that isn't there changes nothing; a bulk Email is each one's channel, once.
	callErr(t, s, "contact.bulk_follow_up", Args{"slugs": []any{other, "nobody"}, "date": "2030-01-01"})
	if second, _ = s.Contact(ctx, other.(string)); second.Text("Follow up") == "2030-01-01" {
		t.Errorf("follow up changed by a failed bulk edit")
	}
	call(t, s, "contact.bulk_update", Args{"slugs": []any{other, other}, "values": map[string]any{"Email": "shared@example.test"}})
	if channels := call(t, s, "contact.get", Args{"slug": other}).(map[string]any)["channels"].([]Row); len(slices.DeleteFunc(channels, func(r Row) bool { return r.Text("Value") != "shared@example.test" })) != 1 {
		t.Errorf("channels %+v", channels)
	}
	call(t, s, "contact.follow_up", Args{"slug": other, "date": "2027-01-02"})
	callErr(t, s, "contact.follow_up", Args{"slug": other, "date": "tomorrow"})
	if second, _ = s.Contact(ctx, other.(string)); second.Text("Follow up") != "2027-01-02" {
		t.Errorf("follow up %v", second.Values["Follow up"])
	}
	call(t, s, "contact.follow_up", Args{"slug": other})
	if second, _ = s.Contact(ctx, other.(string)); second.Values["Follow up"] != nil {
		t.Errorf("follow up not cleared: %v", second.Values["Follow up"])
	}
	path := filepath.Join(t.TempDir(), "export.csv")
	if n := call(t, s, "contacts.export", Args{"path": path, "slugs": []any{slug}}).(map[string]any)["exported"]; n != 1 {
		t.Errorf("exported %v", n)
	}
	b, _ := os.ReadFile(path)
	csv := string(b)
	if !strings.HasPrefix(csv, "\ufeffName,") || !strings.Contains(csv, "Phone") || !strings.Contains(csv, "+86 138 0000 0000") || strings.Contains(csv, "Second") {
		t.Errorf("csv %q", csv)
	}
	items := call(t, s, "contact.history", Args{"slug": slug}).(map[string]any)["items"].([]map[string]any)
	if !slices.ContainsFunc(items, func(h map[string]any) bool { return h["field_title"] == "Stage" && h["after"] == stage }) {
		t.Errorf("history %v", items)
	}

	// Contacts made in the table editor get a slug and a stage when listed.
	if err := s.WriteRows(ctx, "contacts", []Row{{Values: map[string]any{"Name": "Typed In"}}, {Values: map[string]any{}}}, "system:test"); err != nil {
		t.Fatal(err)
	}
	rows := call(t, s, "contacts.list", nil).([]Row)
	var slugs []string
	for _, r := range rows {
		slugs = append(slugs, r.Text("Slug"))
	}
	if !slices.Contains(slugs, "typed-in") || !slices.Contains(slugs, "contact") {
		t.Errorf("slugs %v", slugs)
	}

	docs := call(t, s, "documents.list", nil).([]string)
	if !slices.Contains(docs, "people/nora-field.md") {
		t.Errorf("documents %v", docs)
	}
	callErr(t, s, "note.read", Args{"path": "../outside.md"})
}
