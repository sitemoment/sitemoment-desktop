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
)

func TestMerge(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	winner := call(t, s, "contact.create", Args{"Name": "Lin Wei", "Email": "lin@example.test"}).(map[string]any)["slug"].(string)
	loser := call(t, s, "contact.create", Args{"Name": "林薇", "Affiliation": "Northwind", "Email": "lin.wei@work.test"}).(map[string]any)["slug"].(string)
	s.AddChannel(ctx, winner, "email", "lin@example.test", "a", true)
	s.AddChannel(ctx, loser, "email", "lin.wei@work.test", "b", true)
	s.AddChannel(ctx, loser, "email", "LIN@example.test", "dup", false)
	call(t, s, "intake.add", Args{"slug": loser, "channel": "other", "title": "Interview notes", "body": "Wants to export PDF"})
	draft := call(t, s, "draft.save", Args{"contact_id": loser, "channel": "email", "subject": "Follow-up", "body": "Hello"}).(Draft).Path
	call(t, s, "draft.status", Args{"path": draft, "status": "approved"})
	s.AppendMemory(ctx, winner, "fact", "Stuck exporting to PDF", "Agent")
	s.AppendMemory(ctx, loser, "preference", "Prefers WeChat", "Agent")
	call(t, s, "contact.get", Args{"slug": loser}) // writes the loser's dossier

	preview := call(t, s, "contact.merge_preview", Args{"winner": winner, "loser": loser}).(map[string]any)
	if preview["drafts"] != 1 || preview["intake"] != 1 || preview["channels"] != 2 || !slices.Contains(preview["fill"].([]string), "Affiliation") {
		t.Errorf("preview %+v", preview)
	}
	callErr(t, s, "contact.merge", Args{"winner": winner, "loser": winner})
	call(t, s, "contact.merge", Args{"winner": winner, "loser": loser})

	if _, err := s.Contact(ctx, loser); err == nil {
		t.Error("the duplicate is still there")
	}
	detail := call(t, s, "contact.get", Args{"slug": winner}).(map[string]any)
	values := detail["contact"].(Row).Values
	if values["Affiliation"] != "Northwind" || values["Email"] != "lin@example.test" {
		t.Errorf("fields %+v", values)
	}
	var emails []string
	for _, c := range detail["channels"].([]Row) {
		emails = append(emails, strings.ToLower(c.Text("Value")))
	}
	slices.Sort(emails)
	if !slices.Equal(emails, []string{"lin.wei@work.test", "lin@example.test"}) {
		t.Errorf("channels %v", emails)
	}
	var file string
	for _, r := range detail["timeline"].([]Row) {
		if r.Text("Title") == "Interview notes" {
			file = r.Text("File")
		}
	}
	if !strings.HasPrefix(file, "intake/"+winner+"/") {
		t.Errorf("intake file %q", file)
	}
	if _, err := s.ReadNote(ctx, file); err != nil {
		t.Error(err)
	}
	drafts := detail["drafts"].([]Draft)
	if len(drafts) != 1 || drafts[0].Metadata["contact_id"] != winner || drafts[0].Metadata["status"] != "draft" {
		t.Errorf("drafts %+v", drafts)
	}
	dossier, _ := s.ReadNote(ctx, "people/"+winner+".md")
	if !strings.Contains(dossier, "Merged from 林薇") {
		t.Errorf("dossier %s", dossier)
	}
	memory := call(t, s, "memory.get", Args{"slug": winner}).(map[string]any)["text"].(string)
	if !strings.Contains(memory, "Prefers WeChat") || !strings.Contains(memory, "Stuck exporting") {
		t.Errorf("memory %s", memory)
	}
	// The loser's dossier and log are gone, and its draft and intake folders are empty.
	for _, file := range []string{"people/" + loser + ".md", MemoryPath(loser)} {
		if _, err := os.Stat(filepath.Join(s.Workspace.Root, file)); err == nil {
			t.Errorf("%s is still there", file)
		}
	}
	for _, dir := range []string{"drafts/" + loser, "intake/" + loser} {
		if entries, _ := os.ReadDir(filepath.Join(s.Workspace.Root, dir)); len(entries) > 0 {
			t.Errorf("%s still has %d files", dir, len(entries))
		}
	}
}
