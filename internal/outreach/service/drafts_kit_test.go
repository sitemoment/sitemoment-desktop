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
	"time"
)

// The Rust drafts test: the Agent's original wording stays, a draft made stale by a newer reply
// needs acknowledging, paused sending and placeholders refuse, and sending schedules a
// follow-up. Uses "mark sent" on WeChat drafts: nothing is sent.
func TestDrafts(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	slug := call(t, s, "contact.create", Args{"Name": "Stale Person"}).(map[string]any)["slug"].(string)

	draft, err := s.SaveDraft(ctx, Args{"contact_id": slug, "channel": "wechat", "body": "First version written by AI"}, true)
	if err != nil {
		t.Fatal(err)
	}
	path := draft.Path
	if !strings.HasPrefix(path, "drafts/"+slug+"/") || !strings.Contains(path, "-wechat-") {
		t.Errorf("path %s", path)
	}
	edited := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "wechat", "body": "My edited version", "path": path}).(Draft)
	if edited.Metadata["ai_original"] != "First version written by AI" || edited.Body != "My edited version" {
		t.Errorf("edited %+v", edited)
	}
	manual := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "wechat", "body": "Written by hand"}).(Draft)
	if _, ok := manual.Metadata["ai_original"]; ok {
		t.Error("a person's draft has an AI original")
	}
	callErr(t, s, "draft.save", Args{"contact_id": slug, "channel": "fax", "body": "x"})
	callErr(t, s, "draft.save", Args{"contact_id": slug, "body": "x", "path": "drafts/someone-else/a.md"})
	callErr(t, s, "draft.mark_sent", Args{"path": path})

	// Approved, then the person replies: marking it sent needs acknowledging.
	call(t, s, "draft.status", Args{"path": path, "status": "approved"})
	if _, err := s.SaveDraft(ctx, Args{"contact_id": slug, "channel": "wechat", "body": "x", "path": path}, true); err == nil {
		t.Error("the Agent rewrote an approved draft")
	}
	call(t, s, "contact.update", Args{"slug": slug, "values": map[string]any{"Last reply": time.Now().Add(5 * time.Minute).UTC().Format(time.RFC3339)}})
	if e := callErr(t, s, "draft.mark_sent", Args{"path": path}); !strings.Contains(e, "wrote again") {
		t.Errorf("stale: %s", e)
	}
	s.Settings()["sendingPaused"] = true
	if e := callErr(t, s, "draft.mark_sent", Args{"path": path, "acknowledge_stale": true}); !strings.Contains(e, "paused") {
		t.Errorf("paused: %s", e)
	}
	s.Settings()["sendingPaused"] = false
	call(t, s, "draft.mark_sent", Args{"path": path, "acknowledge_stale": true})
	contact, _ := s.Contact(ctx, slug)
	if contact.Text("Follow up") != time.Now().AddDate(0, 0, 7).Format("2006-01-02") || contact.Text("Last contacted") == "" {
		t.Errorf("after sending: %+v", contact.Values)
	}
	callErr(t, s, "draft.save", Args{"contact_id": slug, "channel": "wechat", "body": "x", "path": path})
	callErr(t, s, "draft.status", Args{"path": path, "status": "draft"})

	// Editing after approval needs a new approval.
	again := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "wechat", "body": "Routine check-in"}).(Draft).Path
	call(t, s, "draft.status", Args{"path": again, "status": "approved"})
	call(t, s, "draft.save", Args{"contact_id": slug, "channel": "wechat", "body": "Routine check-in, edited", "path": again})
	call(t, s, "draft.status", Args{"path": again, "status": "approved"})
	b, _ := os.ReadFile(filepath.Join(s.Workspace.Root, again))
	os.WriteFile(filepath.Join(s.Workspace.Root, again), append(b, " changed outside"...), 0o644)
	if e := callErr(t, s, "draft.mark_sent", Args{"path": again, "acknowledge_stale": true}); !strings.Contains(e, "approve the current version") {
		t.Errorf("changed after approval: %s", e)
	}

	// A keep-in-touch cadence decides when the next follow-up falls.
	call(t, s, "contact.update", Args{"slug": slug, "values": map[string]any{"Keep in touch": 30.0}})
	cadence := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "wechat", "body": "Check-in"}).(Draft).Path
	call(t, s, "draft.status", Args{"path": cadence, "status": "approved"})
	call(t, s, "draft.mark_sent", Args{"path": cadence, "acknowledge_stale": true})
	if contact, _ = s.Contact(ctx, slug); contact.Text("Follow up") != time.Now().AddDate(0, 0, 30).Format("2006-01-02") {
		t.Errorf("follow up %v", contact.Values["Follow up"])
	}

	// Placeholders, Do not contact, the suppression list and email all refuse.
	templated := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "wechat", "body": "Hi {{name}}, may I ask you something?"}).(Draft).Path
	call(t, s, "draft.status", Args{"path": templated, "status": "approved"})
	if e := callErr(t, s, "draft.mark_sent", Args{"path": templated, "acknowledge_stale": true}); !strings.Contains(e, "placeholder") {
		t.Errorf("placeholder: %s", e)
	}
	if PlaceholderGuard("Dear [姓名]") == nil || PlaceholderGuard("See [docs] and {x}") != nil {
		t.Error("PlaceholderGuard")
	}
	config, _ := s.config()
	var dnc string
	for _, st := range config.Stages {
		if st.Role == "suppressed" {
			dnc = st.Label
		}
	}
	plain := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "wechat", "to": "stale@example.com", "body": "Plain"}).(Draft).Path
	call(t, s, "draft.status", Args{"path": plain, "status": "approved"})
	os.WriteFile(filepath.Join(s.Workspace.Root, SuppressionFile), []byte("# list\nSTALE@example.com # asked\n"), 0o644)
	if e := callErr(t, s, "draft.mark_sent", Args{"path": plain, "acknowledge_stale": true}); !strings.Contains(e, "do-not-contact") {
		t.Errorf("suppressed address: %s", e)
	}
	os.Remove(filepath.Join(s.Workspace.Root, SuppressionFile))
	if dnc != "" {
		call(t, s, "contact.update", Args{"slug": slug, "values": map[string]any{"Stage": dnc}})
		if e := callErr(t, s, "draft.mark_sent", Args{"path": plain, "acknowledge_stale": true}); !strings.Contains(e, "Do not contact") {
			t.Errorf("Do not contact: %s", e)
		}
	}
	mail := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "email", "body": "Mail"}).(Draft).Path
	call(t, s, "draft.status", Args{"path": mail, "status": "approved"})
	if e := callErr(t, s, "draft.mark_sent", Args{"path": mail}); !strings.Contains(e, "send action") {
		t.Errorf("email: %s", e)
	}

	drafts := call(t, s, "draft.list", Args{"slug": slug}).([]Draft)
	if !slices.ContainsFunc(drafts, func(d Draft) bool { return d.Path == path && d.Metadata["status"] == "sent" }) {
		t.Errorf("drafts %+v", drafts)
	}
	if timeline := call(t, s, "contact.get", Args{"slug": slug}).(map[string]any)["timeline"].([]Row); len(timeline) != 2 {
		t.Errorf("timeline has %d entries, want the two sent drafts", len(timeline))
	}
}
