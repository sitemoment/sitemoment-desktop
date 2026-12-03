// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
)

// campaignChoices are the Campaign select's choices in the contacts table.
func campaignChoices(t *testing.T, s *Service) []string {
	t.Helper()
	fields := call(t, s, "contact.fields", nil).([]map[string]any)
	i := slices.IndexFunc(fields, func(f map[string]any) bool { return f["title"] == "Campaign" })
	if i < 0 {
		t.Fatal("no Campaign field")
	}
	return fields[i]["choices"].([]string)
}

// openEditor stands in for the page's editor of path: from now on the host's commands on it go to
// a kit of its own (another pool on the same folder), as Docs routes them to an open editor.
// It answers how many requests the editor got, and closes it at the end of the test.
func openEditor(t *testing.T, s *Service, path string) *atomic.Int32 {
	t.Helper()
	editor := kitpool.New(s.Workspace.Root, bundle(t), core.Version)
	requests := &atomic.Int32{}
	emit := s.Docs.Emit
	s.Docs.Emit = func(event string, data any) {
		r := data.(map[string]any)
		if event != "document-request" || r["path"] != path {
			emit(event, data)
			return
		}
		requests.Add(1)
		origin := r["origin"].(string)
		if label, ok := r["originLabel"].(string); ok {
			origin += ":" + label
		}
		go func() {
			results, err := editor.Run(context.Background(), path, r["steps"].([]kitpool.Step), origin)
			if err != nil {
				s.Docs.Reply(r["id"].(string), r["session"].(string), nil, err.Error())
				return
			}
			out, _ := json.Marshal(results)
			s.Docs.Reply(r["id"].(string), r["session"].(string), out, "")
		}()
	}
	if err := s.Docs.Register(path, "editor"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.Docs.Unregister(path, "editor")
		s.Docs.Emit = emit
		editor.Close()
	})
	return requests
}

func TestProjects(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	configPath := filepath.Join(s.Workspace.Root, core.ConfigFile)
	before, _ := os.ReadFile(configPath)
	ada := call(t, s, "contact.create", Args{"Name": "Ada Unassigned"}).(map[string]any)["slug"].(string)

	// A new project: the table's choice, the brief and the configuration line, nothing else.
	created := call(t, s, "project.create", Args{"name": "  KHP paper "}).(map[string]any)
	if created["name"] != "KHP paper" || created["brief"] != "campaigns/KHP paper.md" {
		t.Errorf("created %v", created)
	}
	after, _ := os.ReadFile(configPath)
	if want := strings.Replace(string(before), "campaigns = []", `campaigns = ["KHP paper"]`, 1); string(after) != want {
		t.Errorf("the configuration changed beyond its campaigns line:\n%s", after)
	}
	if !slices.Equal(campaignChoices(t, s), []string{"KHP paper"}) {
		t.Errorf("choices %v", campaignChoices(t, s))
	}
	brief, _ := s.ReadNote(ctx, "campaigns/KHP paper.md")
	if !strings.HasPrefix(brief, "# KHP paper\n") {
		t.Errorf("brief %q", brief)
	}

	// Duplicates (any case), empty names and names that can't be a file name are refused, and
	// change nothing.
	for in, want := range map[string]string{"khp PAPER": "already exists", "  ": "Enter a project name", "a/b": "can't contain", ".hidden": "dot"} {
		if e := callErr(t, s, "project.create", Args{"name": in}); !strings.Contains(e, want) {
			t.Errorf("%q: %s", in, e)
		}
	}
	if now, _ := os.ReadFile(configPath); string(now) != string(after) {
		t.Error("a refused project changed the configuration")
	}

	// With the contacts table open in an editor, the choice is added through it.
	requests := openEditor(t, s, core.ContactsFile)
	call(t, s, "project.create", Args{"name": "Product users"})
	if requests.Load() == 0 {
		t.Error("the new choice didn't go through the open editor")
	}
	if !slices.Equal(campaignChoices(t, s), []string{"KHP paper", "Product users"}) {
		t.Errorf("choices with the editor open %v", campaignChoices(t, s))
	}
	// A contact created in a project, and a bulk move, also through the editor.
	bea := call(t, s, "contact.create", Args{"Name": "Bea Paper", "Campaign": "KHP paper"}).(map[string]any)["slug"].(string)
	call(t, s, "contact.bulk_update", Args{"slugs": []any{ada, bea}, "values": map[string]any{"Campaign": "Product users"}})
	for _, slug := range []string{ada, bea} {
		if c, _ := s.Contact(ctx, slug); c.Text("Campaign") != "Product users" {
			t.Errorf("%s after the move: %v", slug, c.Values["Campaign"])
		}
	}
	s.Docs.Unregister(core.ContactsFile, "editor")
	if c, _ := s.config(); !slices.Equal(c.Contacts.Campaigns, []string{"KHP paper", "Product users"}) {
		t.Errorf("campaigns %v", c.Contacts.Campaigns)
	}
	// The editor saved: the headless kit reads the same choices from the file.
	if !slices.Equal(campaignChoices(t, s), []string{"KHP paper", "Product users"}) {
		t.Errorf("choices after the editor closed %v", campaignChoices(t, s))
	}

	// Moving out of every project, and into one only the configuration names.
	call(t, s, "contact.bulk_update", Args{"slugs": []any{ada}, "values": map[string]any{"Campaign": nil}})
	if c, _ := s.Contact(ctx, ada); c.Text("Campaign") != "" {
		t.Errorf("no project: %v", c.Values["Campaign"])
	}
	if err := s.Workspace.AddCampaign("Config only"); err != nil {
		t.Fatal(err)
	}
	call(t, s, "contact.bulk_update", Args{"slugs": []any{ada}, "values": map[string]any{"Campaign": "Config only"}})
	if c, _ := s.Contact(ctx, ada); c.Text("Campaign") != "Config only" {
		t.Errorf("config-only project: %v", c.Values["Campaign"])
	}
	if projects, _ := s.Projects(ctx); !slices.Equal(projects, []string{"KHP paper", "Product users", "Config only"}) {
		t.Errorf("projects %v", projects)
	}

	// An import in a project's scope puts its new people there, unless a row names its own.
	csv := filepath.Join(t.TempDir(), "people.csv")
	os.WriteFile(csv, []byte("Name,Project\nCai Import,\nDee Import,Product users\nBea Paper,\n"), 0o644)
	mapping := call(t, s, "import.preview", Args{"path": csv}).(map[string]any)["mapping"]
	call(t, s, "import.run", Args{"path": csv, "mapping": mapping, "campaign": "KHP paper"})
	for slug, want := range map[string]string{"cai-import": "KHP paper", "dee-import": "Product users", bea: "Product users"} {
		if c, _ := s.Contact(ctx, slug); c.Text("Campaign") != want {
			t.Errorf("%s imported into %q, want %q", slug, c.Text("Campaign"), want)
		}
	}
	callErr(t, s, "import.run", Args{"path": csv, "mapping": mapping, "campaign": "a/b"})

	// A brief is made on demand for a project without one.
	if b := call(t, s, "project.brief", Args{"name": "Config only"}).(map[string]any); b["brief"] != "campaigns/Config only.md" {
		t.Errorf("brief %v", b)
	}
	os.Remove(filepath.Join(s.Workspace.Root, "campaigns", "Config only.md"))

	// The Agent: briefs by project, search by project, the scope on screen, scoped contexts.
	tool := func(name string, args Args) any {
		t.Helper()
		out, err := s.CallTool(ctx, AgentCall{Session: "s", Name: name, Args: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return out
	}
	if b := tool("campaign.get", Args{"name": "KHP paper"}).(map[string]any); b["exists"] != true || !strings.Contains(b["text"].(string), "# KHP paper") {
		t.Errorf("brief %v", b)
	}
	if b := tool("campaign.get", Args{"name": "Config only"}).(map[string]any); b["exists"] != false {
		t.Errorf("missing brief %v", b)
	}
	if _, err := s.CallTool(ctx, AgentCall{Name: "campaign.get", Args: Args{"name": "../people/x"}}); err == nil {
		t.Error("campaign.get read outside campaigns/")
	}
	found := tool("contact.search", Args{"query": "import", "project": "KHP paper"}).([]map[string]any)
	if len(found) != 1 || found[0]["slug"] != "cai-import" || found[0]["project"] != "KHP paper" {
		t.Errorf("search %v", found)
	}
	if all := tool("contact.search", Args{"query": "import"}).([]map[string]any); len(all) != 2 {
		t.Errorf("search everywhere %v", all)
	}
	ui, err := s.SetUIContext(Args{"contact": "cai-import", "project_scope": "project", "project": "KHP paper"})
	if err != nil {
		t.Fatal(err)
	}
	got := tool("context.get", nil).(map[string]any)
	if got["contact_project"] != nil || got["project_scope"].(map[string]any)["kind"] != "all" {
		t.Errorf("context without a selection %v", got)
	}
	got, _ = s.UIContext(ctx, ui)
	if got["contact_project"] != "KHP paper" || got["project_scope"].(map[string]any)["name"] != "KHP paper" {
		t.Errorf("context %v", got)
	}
	if _, err := s.SetUIContext(Args{"project_scope": "some"}); err == nil {
		t.Error("an unknown scope was accepted")
	}
	os.WriteFile(filepath.Join(s.Workspace.Root, "playbooks", "khp.md"), []byte("---\nkind: context\nlabel: KHP\ncampaign: KHP paper\n---\nThe paper's background.\n"), 0o644)
	guide := tool("workspace.guide", nil).(map[string]any)
	var khp, general map[string]any
	for _, p := range guide["playbooks"].([]map[string]any) {
		switch {
		case p["id"] == "khp":
			khp = p
		case p["kind"] == "context" && general == nil:
			general = p
		}
	}
	if khp == nil || khp["campaign"] != "KHP paper" || general == nil || general["campaign"] != nil {
		t.Errorf("playbooks %v", guide["playbooks"])
	}
	if !slices.Equal(guide["projects"].([]string), []string{"KHP paper", "Product users", "Config only"}) {
		t.Errorf("guide projects %v", guide["projects"])
	}
}

// A project's working material lives in campaigns/<name>/ beside its brief: the page lists and
// starts documents there, and the Agent's document and note tools reach it with the same checks.
func TestProjectMaterials(t *testing.T) {
	s := newService(t, "blank")
	ctx := context.Background()
	call(t, s, "project.create", Args{"name": "KHP paper"})
	materials := call(t, s, "project.materials", Args{"name": "KHP paper"}).(map[string]any)
	if materials["brief"] != "campaigns/KHP paper.md" || materials["brief_exists"] != true || len(materials["documents"].([]string)) != 0 || materials["folder"] != "campaigns/KHP paper" {
		t.Errorf("materials at first %v", materials)
	}

	// The page starts a document; a second one of the same name is refused.
	doc := call(t, s, "project.document", Args{"name": "KHP paper", "title": "Paper draft.md"}).(map[string]any)["path"]
	if doc != "campaigns/KHP paper/Paper draft.md" {
		t.Errorf("document %v", doc)
	}
	if e := callErr(t, s, "project.document", Args{"name": "KHP paper", "title": "Paper draft"}); !strings.Contains(e, "already exists") {
		t.Error(e)
	}
	for _, bad := range []string{"../escape", "a/b", ".hidden", ""} {
		callErr(t, s, "project.document", Args{"name": "KHP paper", "title": bad})
	}

	// The Agent writes and edits material there with the general document and note tools.
	tool := func(name string, args Args) (any, error) {
		return s.CallTool(ctx, AgentCall{Session: "s", Name: name, Args: args})
	}
	if _, err := tool("document.create", Args{"path": "campaigns/KHP paper/research/Reviewers.md", "text": "# Reviewers\n\nNora Field\n"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tool("document.replace", Args{"path": "campaigns/KHP paper/research/Reviewers.md", "expected": "Nora Field", "text": "Nora Field (accepted)"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tool("note_check", Args{"path": "campaigns/KHP paper/Paper draft.md"}); err != nil {
		t.Errorf("note_check in a project folder: %v", err)
	}
	for _, bad := range []string{"campaigns/KHP paper/../../people/x.md", "campaigns/.hidden/x.md", "campaigns/KHP paper/.x.md", "campaigns/KHP paper/x.txt"} {
		if _, err := tool("document.create", Args{"path": bad, "text": "x"}); err == nil {
			t.Errorf("document.create %s was accepted", bad)
		}
		if _, err := tool("note_check", Args{"path": bad}); err == nil {
			t.Errorf("note_check %s was accepted", bad)
		}
	}

	// Files put there by hand are listed by name and left alone; hidden ones aren't listed.
	folder := filepath.Join(s.Workspace.Root, "campaigns", "KHP paper")
	os.WriteFile(filepath.Join(folder, "paper.pdf"), []byte("%PDF"), 0o644)
	os.WriteFile(filepath.Join(folder, ".DS_Store"), []byte("x"), 0o644)
	materials = call(t, s, "project.materials", Args{"name": "KHP paper"}).(map[string]any)
	if !slices.Equal(materials["documents"].([]string), []string{"campaigns/KHP paper/Paper draft.md", "campaigns/KHP paper/research/Reviewers.md"}) ||
		!slices.Equal(materials["files"].([]string), []string{"campaigns/KHP paper/paper.pdf"}) {
		t.Errorf("materials %v", materials)
	}
	brief, err := tool("campaign.get", Args{"name": "KHP paper"})
	if err != nil {
		t.Fatal(err)
	}
	if b := brief.(map[string]any); b["exists"] != true || !slices.Equal(b["documents"].([]string), materials["documents"].([]string)) || !slices.Equal(b["files"].([]string), []string{"campaigns/KHP paper/paper.pdf"}) {
		t.Errorf("campaign.get %v", b)
	}
	if text, _ := s.ReadNote(ctx, "campaigns/KHP paper/research/Reviewers.md"); !strings.Contains(text, "Nora Field (accepted)") {
		t.Errorf("reviewers %q", text)
	}
	// Another project's material isn't in this one's list.
	call(t, s, "project.create", Args{"name": "Product users"})
	call(t, s, "project.document", Args{"name": "Product users", "title": "Interview notes"})
	if b, _ := tool("campaign.get", Args{"name": "KHP paper"}); slices.ContainsFunc(b.(map[string]any)["documents"].([]string), func(p string) bool { return strings.Contains(p, "Product users") }) {
		t.Errorf("another project's material: %v", b)
	}
	if docs := call(t, s, "documents.list", nil).([]string); !slices.Contains(docs, "campaigns/Product users/Interview notes.md") {
		t.Errorf("documents %v", docs)
	}
}
