// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package service

import (
	"context"
	"strings"
	"testing"
)

// The Rust memory test without MCP (M5) and merging (step 6); preferences; intake.
func TestMemoryPreferencesIntake(t *testing.T) {
	s := newService(t, "user-relationships")
	ctx := context.Background()
	slug := call(t, s, "contact.create", Args{"Name": "User One", "Email": "one@example.com"}).(map[string]any)["slug"].(string)

	if text := call(t, s, "memory.get", Args{"slug": slug}).(map[string]any)["text"]; text != "" {
		t.Errorf("memory at first: %q", text)
	}
	for _, e := range [][2]string{{"fact", "Stuck exporting to PDF (source mail/2026/a.md)"}, {"commitment", "Promised a fix by Friday\nsecond line"}} {
		if _, err := s.AppendMemory(ctx, slug, e[0], e[1], "Agent"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AppendMemory(ctx, slug, "gossip", "x", "Agent"); err == nil {
		t.Error("an unknown kind was appended")
	}
	if _, err := s.AppendMemory(ctx, slug, "fact", "  ", "Agent"); err == nil {
		t.Error("an empty entry was appended")
	}
	if _, err := s.AppendMemory(ctx, "nobody", "fact", "x", "Agent"); err == nil {
		t.Error("an entry for no contact was appended")
	}
	text := call(t, s, "memory.get", Args{"slug": slug}).(map[string]any)["text"].(string)
	for _, want := range []string{"# Agent log · User One", "Fact · Agent", "Stuck exporting to PDF", "Commitment · Agent", "\n  second line"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q not in %q", want, text)
		}
	}
	if strings.Index(text, "Stuck exporting") > strings.Index(text, "Promised a fix") {
		t.Error("entries out of order")
	}

	if text := call(t, s, "preferences.get", nil).(map[string]any)["text"]; text != "" {
		t.Errorf("preferences at first: %q", text)
	}
	call(t, s, "preferences.add", Args{"note": "Skip the small talk;\nstate the purpose up front"})
	call(t, s, "preferences.add", Args{"note": "Sign as Ada"})
	callErr(t, s, "preferences.add", Args{"note": " "})
	prefs := call(t, s, "preferences.get", nil).(map[string]any)["text"].(string)
	if !strings.HasPrefix(prefs, "# Writing preferences") || !strings.Contains(prefs, "- Skip the small talk; state the purpose up front (") || !strings.Contains(prefs, "- Sign as Ada (") {
		t.Errorf("preferences %q", prefs)
	}
	call(t, s, "preferences.save", Args{"text": "Short."})
	if prefs := call(t, s, "preferences.get", nil).(map[string]any)["text"]; prefs != "Short." {
		t.Errorf("saved preferences %q", prefs)
	}
	callErr(t, s, "preferences.save", Args{"text": strings.Repeat("x", 20001)})

	path := call(t, s, "intake.add", Args{"slug": slug, "channel": "wechat", "title": "Chat about export", "body": "They asked about PDF export."}).(map[string]any)["path"].(string)
	callErr(t, s, "intake.add", Args{"slug": slug, "channel": "wechat", "title": "Empty", "body": " "})
	note, err := s.ReadNote(ctx, path)
	if err != nil || Metadata(note)["contact_id"] != slug || !strings.Contains(Body(note), "# Chat about export\n\nThey asked about PDF export.") {
		t.Errorf("intake %q, %v", note, err)
	}
	timeline := call(t, s, "contact.get", Args{"slug": slug}).(map[string]any)["timeline"].([]Row)
	if len(timeline) != 1 || timeline[0].Text("Kind") != "intake" || timeline[0].Text("File") != path {
		t.Errorf("timeline %+v", timeline)
	}
}

func TestDossierSections(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	slug := call(t, s, "contact.create", Args{"Name": "Elena Park", "Affiliation": "NUS"}).(map[string]any)["slug"].(string)
	if a := call(t, s, "agent.analysis", Args{"slug": slug}).(map[string]any); a["text"] != "" || a["at"] != nil {
		t.Errorf("analysis at first %+v", a)
	}
	if err := s.WriteSection(ctx, slug, "analysis", "  Native host and iframe agree.\n"); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteSection(ctx, slug, "analysis", "Second pass: 中文 too."); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteSection(ctx, slug, "background", "x"); err == nil {
		t.Error("the Agent wrote the person's section")
	}
	if err := s.WriteSection(ctx, slug, "channels", "<!-- /agent:channels -->"); err == nil {
		t.Error("content with a marker was written")
	}
	if a := call(t, s, "agent.analysis", Args{"slug": slug}).(map[string]any); a["text"] != "Second pass: 中文 too." {
		t.Errorf("analysis %+v", a)
	}
	dossier, _ := s.ReadNote(ctx, "people/"+slug+".md")
	if !strings.Contains(dossier, "## Background\nNUS") || strings.Count(dossier, "<!-- agent:analysis -->") != 1 || strings.Contains(dossier, "Native host") {
		t.Errorf("dossier %s", dossier)
	}
}
