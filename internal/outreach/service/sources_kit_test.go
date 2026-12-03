// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package service

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp/gcsptest"
)

func countMatch(people []map[string]any, state string) int {
	n := 0
	for _, p := range people {
		if p["match"] == state {
			n++
		}
	}
	return n
}

// The Rust sources test against the reference mock (scripts/gcsp-mock.mjs), the Agent's MCP
// calls made as service calls (M5 adds the tools).
func TestSources(t *testing.T) {
	base := gcsptest.Mock(t, "t0ken", "--page-size", "7")
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	// One contact matches a verified source email, another an unverified one.
	verified := call(t, s, "contact.create", Args{"Name": "Nora Field", "Email": "nora.field@university.example"}).(map[string]any)["slug"].(string)
	unverified := call(t, s, "contact.create", Args{"Name": "Leo Grant", "Email": "leo.grant@mail.example"}).(map[string]any)["slug"].(string)

	if report := call(t, s, "source.check", Args{"url": base, "token": "t0ken"}).(map[string]any); report["passed"] != true {
		t.Fatalf("check %+v", report)
	}
	if e := callErr(t, s, "source.add", Args{"url": base, "token": "wrong"}); !strings.Contains(e, "credentials") {
		t.Errorf("wrong token: %s", e)
	}
	id := call(t, s, "source.add", Args{"url": base, "token": "t0ken"}).(map[string]any)["id"].(string)
	callErr(t, s, "source.add", Args{"url": base, "token": "t0ken"})

	first := call(t, s, "source.sync", Args{"id": id}).(sourceCounts)
	if first.People != 23 || first.Events != 74 {
		t.Fatalf("first sync %+v", first)
	}
	people := call(t, s, "source.people", Args{"source": "thumbnailsnap-mock"}).([]map[string]any)
	if len(people) != 22 || countMatch(people, "auto") != 1 || countMatch(people, "pending") != 1 || countMatch(people, "unlinked") != 20 {
		t.Fatalf("%d people: auto %d, pending %d, unlinked %d", len(people), countMatch(people, "auto"), countMatch(people, "pending"), countMatch(people, "unlinked"))
	}
	auto := people[slices.IndexFunc(people, func(p map[string]any) bool { return p["match"] == "auto" })]
	attrs := auto["attributes"].(map[string]any)
	if auto["contact"] != verified || attrs["plan"] != "creator" || attrs["internal_score"] != nil {
		t.Errorf("auto %+v", auto)
	}

	// The linked contact has source facts and timeline entries; evidence files exist.
	facts := call(t, s, "source.person", Args{"slug": verified}).([]map[string]any)
	if len(facts) != 1 || !slices.ContainsFunc(facts[0]["facts"].([]map[string]any), func(f map[string]any) bool { return f["label"] == "Plan" }) {
		t.Errorf("facts %+v", facts)
	}
	timeline := call(t, s, "contact.get", Args{"slug": verified}).(map[string]any)["timeline"].([]Row)
	if !slices.ContainsFunc(timeline, func(r Row) bool { return strings.Contains(r.Text("Title"), "Signed up") }) {
		t.Errorf("timeline %+v", timeline)
	}
	if info, err := os.Stat(filepath.Join(s.Workspace.Root, "sources/thumbnailsnap-mock")); err != nil || !info.IsDir() {
		t.Error("no evidence folder")
	}
	channels := call(t, s, "contact.get", Args{"slug": verified}).(map[string]any)["channels"].([]Row)
	if !slices.ContainsFunc(channels, func(r Row) bool {
		return r.Text("Source") == "Source: ThumbnailSnap (mock)" && r.Values["Verified"] == true
	}) {
		t.Errorf("adopted channels %+v", channels)
	}

	// Incremental: nothing new, nothing twice.
	if second := call(t, s, "source.sync", Args{"id": id}).(sourceCounts); second.People != 0 {
		t.Errorf("second sync %+v", second)
	}
	if again := call(t, s, "contact.get", Args{"slug": verified}).(map[string]any)["timeline"].([]Row); len(again) != len(timeline) {
		t.Errorf("timeline grew from %d to %d", len(timeline), len(again))
	}

	// Decisions: reject the suggestion, make a contact of an unlinked person.
	pending := people[slices.IndexFunc(people, func(p map[string]any) bool { return p["match"] == "pending" })]
	if pending["contact"] != unverified {
		t.Errorf("pending %+v", pending)
	}
	call(t, s, "identity.decide", Args{"source": "thumbnailsnap-mock", "external_id": pending["external_id"], "action": "reject"})
	unlinked := people[slices.IndexFunc(people, func(p map[string]any) bool { return p["match"] == "unlinked" })]
	created := call(t, s, "identity.decide", Args{"source": "thumbnailsnap-mock", "external_id": unlinked["external_id"], "action": "create"}).(map[string]any)
	if created["events"].(int) < 2 {
		t.Errorf("backfilled %+v", created)
	}
	if ch := call(t, s, "contact.get", Args{"slug": created["contact"]}).(map[string]any)["channels"].([]Row); !slices.ContainsFunc(ch, func(r Row) bool { return r.Text("Kind") == "email" }) {
		t.Errorf("new contact's channels %+v", ch)
	}

	// A full resync keeps the decisions.
	call(t, s, "source.reset", Args{"id": id})
	call(t, s, "source.sync", Args{"id": id})
	after := call(t, s, "source.people", Args{"source": "thumbnailsnap-mock"}).([]map[string]any)
	if countMatch(after, "rejected") != 1 || countMatch(after, "confirmed") != 1 || len(after) != 22 {
		t.Errorf("after resync: rejected %d, confirmed %d, %d people", countMatch(after, "rejected"), countMatch(after, "confirmed"), len(after))
	}
	list := call(t, s, "source.list", nil).([]map[string]any)
	if list[0]["counts"].(map[string]int)["linked"] != 2 || list[0]["last_run"].(map[string]any)["status"] != "completed" {
		t.Errorf("list %+v", list[0])
	}

	// People who aren't contacts yet: search, facts, history, events.
	found, _ := s.SearchSourcePeople(ctx, Args{"match": "unlinked", "query": "free", "limit": 3.0})
	items := found["items"].([]map[string]any)
	if found["total"].(int) <= 3 || len(items) != 3 || !slices.ContainsFunc(items, func(p map[string]any) bool { return p["attributes"].(map[string]any)["plan"] == "free" }) {
		t.Errorf("search %+v", found)
	}
	someone := items[0]["external_id"].(string)
	detail := call(t, s, "source.identity", Args{"source": "thumbnailsnap-mock", "external_id": someone}).(map[string]any)
	events := detail["events"].([]map[string]any)
	if len(events) == 0 || !slices.IsSortedFunc(events, func(a, b map[string]any) int {
		return strings.Compare(b["occurred_at"].(string), a["occurred_at"].(string))
	}) || events[0]["label"] == events[0]["type"] {
		t.Errorf("events %+v", events)
	}
	if text, _ := s.ReadNote(ctx, events[0]["path"].(string)); !strings.Contains(text, someone) {
		t.Errorf("evidence %s", text)
	}
	callErr(t, s, "source.identity", Args{"source": "thumbnailsnap-mock", "external_id": "nobody"})
	history := call(t, s, "source.identity", Args{"source": "thumbnailsnap-mock", "external_id": auto["external_id"]}).(map[string]any)["history"].([]map[string]any)
	if len(history) == 0 || history[0]["note"] != "First sync" {
		t.Errorf("history %+v", history)
	}

	// New contacts from the source get its language: the person's locale, then the setting for
	// the source, then the manifest's default_locale (en).
	unlinkedNow := call(t, s, "source.people", Args{"source": "thumbnailsnap-mock", "match": "unlinked"}).([]map[string]any)
	pick := func(name string) string {
		return unlinkedNow[slices.IndexFunc(unlinkedNow, func(p map[string]any) bool { return p["name"] == name })]["external_id"].(string)
	}
	languageOf := func(external string) string {
		slug := call(t, s, "identity.decide", Args{"source": "thumbnailsnap-mock", "external_id": external, "action": "create"}).(map[string]any)["contact"].(string)
		c, _ := s.Contact(ctx, slug)
		return c.Text("Language")
	}
	if list := call(t, s, "source.list", nil).([]map[string]any); list[0]["language"] != "English" {
		t.Errorf("language %v", list[0]["language"])
	}
	if l := languageOf(pick("Sato Kenji")); l != "English" {
		t.Errorf("Sato Kenji: %s", l)
	}
	if l := languageOf(pick("Zhou Yining")); l != "Chinese" {
		t.Errorf("Zhou Yining (zh-CN): %s", l)
	}
	call(t, s, "source.language", Args{"source": "thumbnailsnap-mock", "language": "Chinese"})
	if l := languageOf(pick("Rita Gomez")); l != "Chinese" {
		t.Errorf("Rita Gomez with the source set to Chinese: %s", l)
	}
	if list := call(t, s, "source.list", nil).([]map[string]any); list[0]["language_setting"] != "Chinese" {
		t.Errorf("setting %v", list[0]["language_setting"])
	}
	call(t, s, "source.language", Args{"source": "thumbnailsnap-mock", "language": "auto"})
	if list := call(t, s, "source.list", nil).([]map[string]any); list[0]["language"] != "English" || list[0]["language_setting"] != nil {
		t.Errorf("after auto: %v %v", list[0]["language"], list[0]["language_setting"])
	}

	// The person opts out at the source: their data is purged, their address suppressed, and
	// the linked contact moves to Do not contact.
	opted := auto["external_id"].(string)
	personFile := filepath.Join(s.Workspace.Root, "sources/thumbnailsnap-mock/people/"+opted+".md")
	if _, err := os.Stat(personFile); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(base+"/_mock/optout?id="+opted, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if third := call(t, s, "source.sync", Args{"id": id}).(sourceCounts); third.People != 1 {
		t.Errorf("third sync %+v", third)
	}
	if _, err := os.Stat(personFile); err == nil {
		t.Error("the person's history file is still there")
	}
	stubs := 0
	for _, f := range s.evidenceFiles("thumbnailsnap-mock") {
		if f.fields["person_external_id"] == opted {
			stubs++
			if f.fields["deleted"] != "true" || !strings.Contains(f.text, "The source deleted this person's data") {
				t.Errorf("evidence not cut to a stub: %s", f.text)
			}
		}
	}
	if stubs == 0 {
		t.Error("no evidence of the opted-out person")
	}
	b, _ := os.ReadFile(filepath.Join(s.Workspace.Root, SuppressionFile))
	if !strings.Contains(string(b), "nora.field@university.example") {
		t.Errorf("suppression %s", b)
	}
	config, _ := s.config()
	contact, _ := s.Contact(ctx, verified)
	if role, _ := config.RoleOf(contact.Text("Stage")); role != core.RoleSuppressed {
		t.Errorf("stage %s", contact.Text("Stage"))
	}
	if facts := call(t, s, "source.person", Args{"slug": verified}).([]map[string]any); len(facts) != 0 {
		t.Errorf("facts remain %+v", facts)
	}

	// Lists use the source's labels.
	listID := call(t, s, "list.save", Args{"list": map[string]any{"name": "Out of credits", "source": "thumbnailsnap-mock", "filters": []any{
		map[string]any{"field": "event.credits_exhausted", "op": "exists"}}}}).(map[string]any)["id"]
	members := call(t, s, "list.get", Args{"id": listID}).(map[string]any)["members"].([]map[string]any)
	if len(members) == 0 || members[0]["evidence"].([]string)[0] != "Has “Credits used up”" {
		t.Errorf("list members %+v", members)
	}

	call(t, s, "source.delete", Args{"id": id})
	if list := call(t, s, "source.list", nil).([]map[string]any); len(list) != 0 {
		t.Errorf("after delete %+v", list)
	}
	if _, err := s.Mail.Secrets.Get("source/" + id); err == nil {
		t.Error("the token outlived its source")
	}
}
