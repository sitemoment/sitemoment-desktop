// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// syncedSource writes what a source sync (M4) leaves behind: identities rows and evidence files
// under sources/<key>/. People u1–u3 are on the free plan with no credits left and ran out
// recently; u3 also bought; u4 is on a paid plan.
func syncedSource(t *testing.T, s *Service, key string) {
	t.Helper()
	people := []struct {
		id, name, plan string
		balance        float64
		events         []string
	}{
		{"u1", "Free One", "free", 0, []string{"credits_exhausted"}},
		{"u2", "Free Two", "free", 0, []string{"credits_exhausted"}},
		{"u3", "Bought", "free", 0, []string{"credits_exhausted", "purchase"}},
		{"u4", "Creator", "creator", 0, []string{"credits_exhausted"}},
		{"u5", "Free Five", "free", 0, []string{"credits_exhausted"}},
	}
	var rows []Row
	for _, p := range people {
		attrs := fmt.Sprintf(`{"plan":%q,"credits_balance":%v,"_emails":[[%q,true]],"_locale":"zh-CN"}`, p.plan, p.balance, p.id+"@example.com")
		rows = append(rows, Row{Values: map[string]any{"Name": p.name, "Source": key, "External ID": p.id, "Match": "pending", "Attributes": attrs}})
		for i, kind := range p.events {
			at := time.Now().Add(-time.Duration(i+1) * 24 * time.Hour).UTC().Format(time.RFC3339)
			text := fmt.Sprintf("---\nsource: %q\nsource_name: \"Mock\"\nexternal_id: \"%s-%d\"\nperson_external_id: %q\ntype: %q\noccurred_at: %q\n---\n\n# %s\n", key, p.id, i, p.id, kind, at, kind)
			path := filepath.Join(s.Workspace.Root, "sources", key, "2026", "11", fmt.Sprintf("%s-%d.md", p.id, i))
			os.MkdirAll(filepath.Dir(path), 0o755)
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.WriteRows(context.Background(), "identities", rows, "system:test"); err != nil {
		t.Fatal(err)
	}
}

// The Rust lists test, with the source synced by syncedSource and the Agent's MCP calls made as
// service calls (M5 adds the tools).
func TestLists(t *testing.T) {
	s := newService(t, "user-relationships")
	ctx := context.Background()
	syncedSource(t, s, "ts")

	id := call(t, s, "list.save", Args{"list": map[string]any{
		"name": "Free credits used up, not paid", "description": "Find out where they got stuck", "source": "ts", "channel": "email",
		"filters": []any{
			map[string]any{"field": "attr.plan", "op": "eq", "value": "free"},
			map[string]any{"field": "attr.credits_balance", "op": "lte", "value": 0.0},
			map[string]any{"field": "event.credits_exhausted", "op": "within_days", "value": 3650.0},
			map[string]any{"field": "no_event.purchase", "op": "is"},
			map[string]any{"field": "last_contacted", "op": "never"},
		}}}).(map[string]any)["id"].(string)
	if id != "free-credits-used-up-not-paid" {
		t.Errorf("id %s", id)
	}
	if _, err := os.Stat(filepath.Join(s.Workspace.Root, "lists", id+".toml")); err != nil {
		t.Fatal(err)
	}
	callErr(t, s, "list.save", Args{"list": map[string]any{"name": "Bad", "filters": []any{map[string]any{"field": "password", "op": "eq"}}}})
	members := call(t, s, "list.get", Args{"id": id}).(map[string]any)["members"].([]map[string]any)
	var keys []string
	for _, m := range members {
		keys = append(keys, m["key"].(string))
		if m["status"] != "new" || len(m["evidence"].([]string)) != 5 || m["attributes"].(map[string]any)["plan"] != "free" {
			t.Errorf("member %+v", m)
		}
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"source:ts:u1", "source:ts:u2", "source:ts:u5"}) {
		t.Fatalf("members %v", keys)
	}
	all := call(t, s, "list.all", nil).([]map[string]any)
	if len(all) != 1 || all[0]["counts"].(map[string]int)["matched"] != 3 {
		t.Errorf("list.all %+v", all)
	}
	preview := call(t, s, "list.preview", Args{"list": map[string]any{"name": "", "source": "ts", "filters": []any{map[string]any{"field": "attr.plan", "op": "eq", "value": "creator"}}}}).(map[string]any)
	if preview["count"] != 1 {
		t.Errorf("preview %+v", preview)
	}

	// Two people are queued; the Agent drafts for them, making contacts of source people.
	if n := call(t, s, "list.prepare", Args{"id": id, "members": []any{"source:ts:u1", "source:ts:u2"}}).(map[string]any)["queued"]; n != 2 {
		t.Errorf("queued %v", n)
	}
	if n := call(t, s, "list.prepare", Args{"id": id, "members": []any{"source:ts:u1"}}).(map[string]any)["queued"]; n != 0 {
		t.Errorf("a queued member was queued again: %v", n)
	}
	for _, key := range []string{"source:ts:u1", "source:ts:u2"} {
		saved, err := s.SaveListDraft(ctx, Args{"list": id, "member": key, "subject": "Out of credits?", "body": "Where did you get stuck?"})
		if err != nil {
			t.Fatal(err)
		}
		note, _ := s.ReadNote(ctx, saved["path"].(string))
		if Metadata(note)["list"] != id {
			t.Errorf("draft not tagged: %s", note)
		}
	}
	list := call(t, s, "list.get", Args{"id": id}).(map[string]any)
	prepared := map[string]map[string]any{}
	for _, m := range list["members"].([]map[string]any) {
		prepared[m["key"].(string)] = m
	}
	u1 := prepared["source:ts:u1"]
	if u1["status"] != "ready" || u1["draft_status"] != "draft" || u1["contact"] != "free-one" {
		t.Fatalf("u1 %+v", u1)
	}
	contact, _ := s.Contact(ctx, "free-one")
	if contact.Text("Email") != "u1@example.com" || contact.Text("Language") != "Chinese" {
		t.Errorf("contact from the source %+v", contact.Values)
	}
	detail := call(t, s, "contact.get", Args{"slug": "free-one"}).(map[string]any)
	if timeline := detail["timeline"].([]Row); len(timeline) != 1 || !strings.Contains(timeline[0].Text("Title"), "Mock · credits_exhausted") {
		t.Errorf("backfilled timeline %+v", timeline)
	}
	if channels := detail["channels"].([]Row); len(channels) != 1 || channels[0].Text("Source") != "Source: ts" || channels[0].Values["Verified"] != true {
		t.Errorf("adopted channels %+v", channels)
	}

	if err := s.DeclineListMember(id, "source:ts:u5", "Just signed up"); err != nil {
		t.Fatal(err)
	}
	list = call(t, s, "list.get", Args{"id": id}).(map[string]any)
	for _, m := range list["members"].([]map[string]any) {
		if m["key"] == "source:ts:u5" && (m["status"] != "no_draft" || m["error"] != "Just signed up") {
			t.Errorf("declined %+v", m)
		}
	}
	if n := call(t, s, "list.prepare", Args{"id": id, "members": []any{"source:ts:u5"}}).(map[string]any)["queued"]; n != 1 {
		t.Errorf("a declined member can't be queued again: %v", n)
	}
	if n := call(t, s, "list.cancel", Args{"id": id}).(map[string]any)["cancelled"]; n != int64(1) {
		t.Errorf("cancelled %v", n)
	}

	// A person's draft tagged with the list keeps the tag through edits.
	draft := call(t, s, "draft.save", Args{"contact_id": "free-one", "channel": "email", "subject": "Hello", "body": "Hi"}).(Draft).Path
	s.Docs.Execute(ctx, draft, "property.set", map[string]any{"key": "list", "value": id}, "system:lists")
	if edited := call(t, s, "draft.save", Args{"contact_id": "free-one", "channel": "email", "subject": "Hello", "body": "Hi, edited", "path": draft}).(Draft); edited.Metadata["list"] != id {
		t.Errorf("edit dropped the list: %+v", edited.Metadata)
	}

	// Do not contact: the address joins suppression.txt, the contact's stage changes, the list
	// draft is discarded, and the person never matches again.
	if out := call(t, s, "list.suppress", Args{"id": id, "member": "source:ts:u1"}).(map[string]any); out["addresses"] != 1 {
		t.Errorf("suppress %+v", out)
	}
	b, _ := os.ReadFile(filepath.Join(s.Workspace.Root, SuppressionFile))
	if !strings.Contains(string(b), "u1@example.com  # list Free credits used up, not paid") {
		t.Errorf("suppression.txt %q", b)
	}
	note, _ := s.ReadNote(ctx, u1["draft"].(string))
	if Metadata(note)["status"] != "discarded" {
		t.Errorf("the list draft is %v", Metadata(note)["status"])
	}
	list = call(t, s, "list.get", Args{"id": id}).(map[string]any)
	for _, m := range list["members"].([]map[string]any) {
		if m["key"] == "source:ts:u1" && (m["status"] != "suppressed" || m["left"] != true) {
			t.Errorf("suppressed member %+v", m)
		}
	}

	// Daily limit 0: a list message can't be marked sent.
	config, _ := os.ReadFile(filepath.Join(s.Workspace.Root, "outreachdex.toml"))
	os.WriteFile(filepath.Join(s.Workspace.Root, "outreachdex.toml"), []byte(strings.Replace(string(config), "daily_limit = 20", "daily_limit = 0", 1)), 0o644)
	wechat := call(t, s, "draft.save", Args{"contact_id": "free-two", "channel": "wechat", "body": "Hi"}).(Draft).Path
	s.Docs.Execute(ctx, wechat, "property.set", map[string]any{"key": "list", "value": id}, "system:lists")
	call(t, s, "draft.status", Args{"path": wechat, "status": "approved"})
	if e := callErr(t, s, "draft.mark_sent", Args{"path": wechat}); !strings.Contains(e, "daily limit") {
		t.Errorf("daily limit: %s", e)
	}

	call(t, s, "list.skip", Args{"id": id, "member": "source:ts:u5"})
	call(t, s, "list.delete", Args{"id": id})
	if all := call(t, s, "list.all", nil).([]map[string]any); len(all) != 0 {
		t.Errorf("after delete %+v", all)
	}
}

// A list of contacts: contact fields, roles and linked identities' attributes.
func TestContactLists(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	for _, name := range []string{"Ada", "Grace", "Linus"} {
		call(t, s, "contact.create", Args{"Name": name, "Campaign": "Launch"})
	}
	config, _ := s.config()
	call(t, s, "contact.update", Args{"slug": "grace", "values": map[string]any{"Stage": config.First("waiting")}})
	syncedSource(t, s, "ts")
	if _, err := s.DecideIdentity(ctx, Args{"source": "ts", "external_id": "u4", "action": "link", "slug": "linus"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideIdentity(ctx, Args{"source": "ts", "external_id": "u2", "action": "reject"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideIdentity(ctx, Args{"source": "ts", "external_id": "u2", "action": "confirm"}); err == nil {
		t.Error("an identity with no candidate was confirmed")
	}
	id := call(t, s, "list.save", Args{"list": map[string]any{"name": "Launch, not contacted", "channel": "wechat", "filters": []any{
		map[string]any{"field": "contact.Campaign", "op": "eq", "value": "launch"},
		map[string]any{"field": "role", "op": "in", "value": []any{"open"}},
	}}}).(map[string]any)["id"]
	var names []string
	for _, m := range call(t, s, "list.get", Args{"id": id}).(map[string]any)["members"].([]map[string]any) {
		names = append(names, m["name"].(string))
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"Ada", "Linus"}) {
		t.Errorf("members %v", names)
	}
	creators := call(t, s, "list.preview", Args{"list": map[string]any{"name": "Creators", "filters": []any{map[string]any{"field": "attr.plan", "op": "eq", "value": "creator"}}}}).(map[string]any)
	if creators["count"] != 1 || creators["sample"].([]map[string]any)[0]["name"] != "Linus" {
		t.Errorf("creators %+v", creators)
	}
	if id2 := call(t, s, "list.save", Args{"list": map[string]any{"name": "Launch, not contacted"}}).(map[string]any)["id"]; id2 != "launch-not-contacted-2" {
		t.Errorf("second id %v", id2)
	}
}
