// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package service

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
)

func rowsOf(t *testing.T, s *Service, table string) []Row {
	t.Helper()
	rows, err := s.Rows(context.Background(), table)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func me(v any) string {
	if p, ok := v.(*string); ok && p != nil {
		return *p
	}
	return "<nil>"
}

func TestChatsWhatsApp(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	maya := call(t, s, "contact.create", Args{"Name": "Maya Chen"}).(map[string]any)["slug"].(string)
	config, _ := s.config()

	file := filepath.Join(t.TempDir(), "WhatsApp Chat with Maya Chen.txt")
	first := "\u200e[06/03/2024, 21:45:12] Maya Chen: \u200eMessages and calls are end-to-end encrypted.\n" +
		"[06/03/2024, 21:45:12] Maya Chen: Hi! Saw your talk\n" +
		"[06/03/2024, 21:50:00] Alex Rivera: Thanks Maya,\nhappy to chat next week\n" +
		"[13/03/2024, 09:01:02] Alex Rivera: Does Tuesday work?\n"
	os.WriteFile(file, []byte(first), 0o644)

	preview := call(t, s, "chat.preview", Args{"kind": "whatsapp", "path": file}).(map[string]any)
	if me(preview["me"]) != "Alex Rivera" || preview["dateOrder"] != DateOrder("dmy") {
		t.Fatalf("preview %+v", preview)
	}
	c := preview["conversations"].([]map[string]any)[0]
	match := c["match"].(map[string]any)
	if match["slug"] != maya || match["by"] != "name" || c["messages"] != 3 || c["incoming"] != 1 {
		t.Fatalf("conversation %+v", c)
	}
	key := c["key"].(string)
	run := func(assign map[string]any) map[string]any {
		return call(t, s, "chat.import", Args{"kind": "whatsapp", "path": file, "assign": assign}).(map[string]any)
	}
	result := run(map[string]any{key: maya})
	if result["added"] != 3 || result["files"] != 2 || result["timeline"] != 3 {
		t.Fatalf("import %+v", result)
	}
	var timeline []Row
	for _, r := range rowsOf(t, s, "interactions") {
		if r.Text("Channel") == "whatsapp" {
			timeline = append(timeline, r)
		}
	}
	if len(timeline) != 3 {
		t.Fatalf("timeline %+v", timeline)
	}
	var in Row
	for _, r := range timeline {
		if r.Text("Contact") != maya || r.Text("Kind") != "message" {
			t.Errorf("row %+v", r.Values)
		}
		if r.Text("Direction") == "in" {
			in = r
		}
	}
	if !strings.HasPrefix(in.Text("Title"), "WhatsApp: Hi! Saw your talk") {
		t.Errorf("title %q", in.Text("Title"))
	}
	b, _ := os.ReadFile(filepath.Join(s.Workspace.Root, in.Text("File")))
	transcript := string(b)
	if !strings.Contains(transcript, `contact_id: "maya-chen"`) || !strings.Contains(transcript, "**21:50 · Me**") || !strings.Contains(transcript, "happy to chat next week") {
		t.Errorf("transcript %s", transcript)
	}
	contact, _ := s.Contact(ctx, maya)
	if role, _ := config.RoleOf(contact.Text("Stage")); !strings.HasPrefix(contact.Text("Last contacted"), "2024-03-1") || !strings.HasPrefix(contact.Text("Last reply"), "2024-03-0") || role != core.RoleWaiting {
		t.Errorf("contact %+v", contact.Values)
	}

	// The same export again changes nothing.
	if again := run(map[string]any{key: maya}); again["added"] != 0 || again["files"] != 0 || again["timeline"] != 0 || again["contactsUpdated"] != 0 {
		t.Errorf("again %+v", again)
	}
	// A longer export adds only the new reply, and the stage follows it.
	os.WriteFile(file, []byte(first+"[13/03/2024, 10:15:00] Maya Chen: Tuesday is perfect\n"), 0o644)
	if longer := run(map[string]any{key: maya}); longer["added"] != 1 || longer["files"] != 1 || longer["timeline"] != 1 {
		t.Errorf("longer %+v", longer)
	}
	contact, _ = s.Contact(ctx, maya)
	if role, _ := config.RoleOf(contact.Text("Stage")); role != core.RoleActive {
		t.Errorf("stage %s", contact.Text("Stage"))
	}
	latest := ""
	for _, r := range rowsOf(t, s, "interactions") {
		if r.Text("Channel") == "whatsapp" && r.Text("File") > latest {
			latest = r.Text("File")
		}
	}
	b, _ = os.ReadFile(filepath.Join(s.Workspace.Root, latest))
	if n := strings.Count(string(b), "<!-- m:"); n != 2 {
		t.Errorf("13 March has %d blocks: %s", n, b)
	}
	if skipped := run(map[string]any{}); skipped["conversations"] != 0 || skipped["skipped"] != 1 {
		t.Errorf("skipped %+v", skipped)
	}
}

func TestChatsWhatsAppOwner(t *testing.T) {
	s := newService(t, "expert-outreach")
	file := filepath.Join(t.TempDir(), "_chat.txt")
	os.WriteFile(file, []byte("3/14/23, 9:05 PM - +44 7700 900123: hello\n3/14/23, 9:07 PM - Alex: hi there\n"), 0o644)
	preview := call(t, s, "chat.preview", Args{"kind": "whatsapp", "path": file}).(map[string]any)
	if me(preview["me"]) != "<nil>" || len(preview["conversations"].([]map[string]any)) != 0 || len(preview["meChoices"].([]map[string]any)) != 2 {
		t.Fatalf("preview %+v", preview)
	}
	if e := callErr(t, s, "chat.import", Args{"kind": "whatsapp", "path": file, "assign": map[string]any{}}); !strings.Contains(e, "you") {
		t.Errorf("import without owner: %s", e)
	}
	sam := call(t, s, "contact.create", Args{"Name": "Sam Ortiz"}).(map[string]any)["slug"]
	other := call(t, s, "contact.create", Args{"Name": "Someone Else"}).(map[string]any)["slug"]
	call(t, s, "channel.add", Args{"slug": other, "kind": "whatsapp", "value": "+44 7700 900999", "source": "test"})
	// Saved in national format: the last digits still match.
	call(t, s, "channel.add", Args{"slug": sam, "kind": "whatsapp", "value": "07700 900123", "source": "test"})
	preview = call(t, s, "chat.preview", Args{"kind": "whatsapp", "path": file, "me": "Alex"}).(map[string]any)
	match := preview["conversations"].([]map[string]any)[0]["match"].(map[string]any)
	if match["slug"] != sam || match["by"] != "whatsapp" || preview["dateOrder"] != DateOrder("mdy") {
		t.Errorf("preview %+v", preview)
	}
	callErr(t, s, "chat.preview", Args{"kind": "whatsapp", "path": file, "me": "Nobody"})
	callErr(t, s, "chat.preview", Args{"kind": "telegram", "path": file})
	os.WriteFile(file, []byte("3/14/23, 9:05 PM - A: one\n3/14/23, 9:06 PM - B: two\n3/14/23, 9:07 PM - C: three\n"), 0o644)
	if preview = call(t, s, "chat.preview", Args{"kind": "whatsapp", "path": file}).(map[string]any); preview["groups"] != 1 {
		t.Errorf("group %+v", preview)
	}
}

func linkedInZip(t *testing.T, path string) {
	f, _ := os.Create(path)
	z := zip.NewWriter(f)
	for _, file := range [][2]string{
		{"Basic_LinkedInDataExport/messages.csv", "CONVERSATION ID,CONVERSATION TITLE,FROM,SENDER PROFILE URL,TO,RECIPIENT PROFILE URLS,DATE,SUBJECT,CONTENT,FOLDER\n" +
			"c1,,Alex Rivera,https://www.linkedin.com/in/alex-rivera,Maya Chen,https://www.linkedin.com/in/maya-chen,2024-03-05 18:22:10 UTC,,Loved the paper,INBOX\n" +
			"c1,,Maya Chen,https://www.linkedin.com/in/maya-chen,Alex Rivera,https://www.linkedin.com/in/alex-rivera,2024-03-06 08:00:00 UTC,,Thanks!,INBOX\n" +
			"c2,,Alex Rivera,https://www.linkedin.com/in/alex-rivera,Sam Ortiz,https://www.linkedin.com/in/sam-ortiz,2024-04-01 10:00:00 UTC,Intro,Hello Sam,INBOX\n" +
			"c3,Team,Alex Rivera,https://www.linkedin.com/in/alex-rivera,\"Maya Chen,Sam Ortiz\",\"https://www.linkedin.com/in/maya-chen,https://www.linkedin.com/in/sam-ortiz\",2024-04-02 10:00:00 UTC,,All hands,INBOX\n"},
		{"Basic_LinkedInDataExport/Connections.csv", "Notes:\n\"Some emails are hidden.\"\n\nFirst Name,Last Name,URL,Email Address,Company,Position,Connected On\n" +
			"Maya,Chen,https://www.linkedin.com/in/maya-chen,maya@example.org,Example Lab,Researcher,05 Mar 2024\n" +
			"Sam,Ortiz,https://www.linkedin.com/in/sam-ortiz,,Ortiz & Co,Founder,01 Apr 2024\n"},
		{"Basic_LinkedInDataExport/Profile.csv", "First Name,Last Name,Headline\nAlex,Rivera,Builder\n"},
	} {
		w, _ := z.Create(file[0])
		w.Write([]byte(file[1]))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestChatsLinkedIn(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	config, _ := s.config()
	maya := call(t, s, "contact.create", Args{"Name": "Dr. M. Chen"}).(map[string]any)["slug"].(string)
	call(t, s, "channel.add", Args{"slug": maya, "kind": "email", "value": "MAYA@example.org", "source": "test"})
	// A Do not contact person keeps that stage whatever the import finds.
	call(t, s, "contact.update", Args{"slug": maya, "values": map[string]any{"Stage": "Do not contact"}})
	archive := filepath.Join(t.TempDir(), "Basic_LinkedInDataExport_11-06-2026.zip")
	linkedInZip(t, archive)

	preview := call(t, s, "chat.preview", Args{"kind": "linkedin", "path": archive}).(map[string]any)
	if me(preview["me"]) != "linkedin.com/in/alex-rivera" || preview["groups"] != 1 {
		t.Fatalf("preview %+v", preview)
	}
	conversations := preview["conversations"].([]map[string]any)
	if len(conversations) != 2 {
		t.Fatalf("conversations %+v", conversations)
	}
	c1, c2 := conversations[0], conversations[1]
	if m := c1["match"].(map[string]any); c1["key"] != "c1" || m["slug"] != maya || m["by"] != "email" {
		t.Errorf("c1 %+v", c1)
	}
	if c2["match"] != nil || c2["partner"].(map[string]any)["affiliation"] != "Founder, Ortiz & Co" {
		t.Errorf("c2 %+v", c2)
	}
	result := call(t, s, "chat.import", Args{"kind": "linkedin", "path": archive, "assign": map[string]any{"c1": maya, "c2": "new"}}).(map[string]any)
	if result["conversations"] != 2 || result["created"] != 1 || result["added"] != 3 {
		t.Fatalf("import %+v", result)
	}
	sam, err := s.Contact(ctx, "sam-ortiz")
	if role, _ := config.RoleOf(sam.Text("Stage")); err != nil || sam.Text("Affiliation") != "Founder, Ortiz & Co" || role != core.RoleWaiting {
		t.Errorf("sam %+v %v", sam.Values, err)
	}
	if m, _ := s.Contact(ctx, maya); !strings.HasPrefix(m.Text("Last reply"), "2024-03-06") || m.Text("Stage") != "Do not contact" {
		t.Errorf("maya %+v", m.Values)
	}
	linkedin := 0
	for _, r := range rowsOf(t, s, "channels") {
		if r.Text("Kind") == "linkedin" && (r.Text("Contact") == maya && r.Text("Value") == "https://www.linkedin.com/in/maya-chen" || r.Text("Contact") == "sam-ortiz") {
			linkedin++
		}
	}
	if linkedin != 2 {
		t.Errorf("linkedin channels %d", linkedin)
	}
	preview = call(t, s, "chat.preview", Args{"kind": "linkedin", "path": archive}).(map[string]any)
	if m := preview["conversations"].([]map[string]any)[1]["match"].(map[string]any); m["by"] != "linkedin" {
		t.Errorf("Sam matched by %v", m["by"])
	}
	again := call(t, s, "chat.import", Args{"kind": "linkedin", "path": archive, "assign": map[string]any{"c1": maya, "c2": "sam-ortiz"}}).(map[string]any)
	if again["added"] != 0 || again["timeline"] != 0 || again["created"] != 0 {
		t.Errorf("again %+v", again)
	}
	callErr(t, s, "chat.import", Args{"kind": "linkedin", "path": archive, "assign": map[string]any{"c1": "nobody"}})
}
