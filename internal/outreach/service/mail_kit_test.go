// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail/mailtest"
)

func addMailbox(t *testing.T, s *Service, box *mailtest.Mailbox, attachments bool) string {
	t.Helper()
	m := call(t, s, "mail.save", Args{"kind": "imap", "input": map[string]any{"name": "Fixture", "password": "secret",
		"connection": map[string]any{"host": "127.0.0.1", "port": float64(box.Port), "tls_mode": "plain", "username": "me@example.test", "mailbox": "INBOX", "proxy": ""},
		"schedule":   map[string]any{"enabled": false, "interval_minutes": 15.0}, "include_attachments": attachments}}).(Mailbox)
	return m.ID
}

// The Rust mail sync test, against go-imap's in-memory server instead of a fixture fetcher.
func TestMailSync(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	slug := call(t, s, "contact.create", Args{"Name": "Test Expert", "Email": "expert@example.test"}).(map[string]any)["slug"].(string)
	s.AddChannel(ctx, slug, "email", "expert@example.test", "fixture", true)
	box := mailtest.IMAP(t, "me@example.test", "secret")
	box.Deliver("From: Expert <expert@example.test>\nTo: me@example.test\nSubject: Paper reply\nMessage-ID: <reply@example.test>\nDate: Mon, 02 Nov 2026 10:00:00 +0000\n" +
		"MIME-Version: 1.0\nContent-Type: multipart/mixed; boundary=x\n\n--x\nContent-Type: text/plain; charset=UTF-8\n\nUseful findings.\n" +
		"--x\nContent-Type: text/plain\nContent-Disposition: attachment; filename=review.txt\n\nReview attachment\n--x--\n")
	box.Deliver("From: Someone <someone@else.test>\nTo: me@example.test\nSubject: Unrelated\nMessage-ID: <other@example.test>\n\nHi\n")
	if e := callErr(t, s, "mail.save", Args{"kind": "imap", "input": map[string]any{"name": "Bad", "password": "wrong",
		"connection": map[string]any{"host": "127.0.0.1", "port": float64(box.Port), "tls_mode": "plain", "username": "me@example.test"},
		"schedule":   map[string]any{"enabled": false}, "include_attachments": false}}); !strings.Contains(e, "authenticate") {
		t.Errorf("wrong password: %s", e)
	}
	id := addMailbox(t, s, box, true)
	accounts := call(t, s, "mail.accounts", nil).(map[string]any)
	if imap := accounts["imap"].([]Mailbox); len(imap) != 1 || imap[0].ID != id || imap[0].Connection.Mailbox != "INBOX" {
		t.Errorf("accounts %+v", accounts)
	}
	if test := call(t, s, "mail.test", Args{"kind": "imap", "id": id}).(map[string]any); test["ok"] != true {
		t.Errorf("test %+v", test)
	}

	result := call(t, s, "mail.sync", Args{"id": id}).(SyncResult)
	if result.Imported != 2 || result.Failed != 0 {
		t.Fatalf("sync %+v", result)
	}
	detail := call(t, s, "contact.get", Args{"slug": slug}).(map[string]any)
	timeline := detail["timeline"].([]Row)
	config, _ := s.config()
	if len(timeline) != 1 || detail["contact"].(Row).Text("Stage") != config.First(core.RoleActive) || timeline[0].Text("Direction") != "in" {
		t.Fatalf("timeline %+v, stage %v", timeline, detail["contact"].(Row).Text("Stage"))
	}
	document := timeline[0].Text("File")
	if document != "mail/messages/2026/11/Paper reply.md" {
		t.Errorf("document %s", document)
	}
	text, _ := s.ReadNote(ctx, document)
	if !strings.Contains(text, "Useful findings.") || !strings.Contains(text, "[review.txt](<../../../attachments/") || !strings.Contains(text, "| **Message ID** | reply@example.test |") {
		t.Errorf("document %s", text)
	}
	files, _ := filepath.Glob(filepath.Join(s.Workspace.Root, "mail/attachments/*/01-review.txt"))
	if len(files) != 1 {
		t.Errorf("attachments %v", files)
	}
	rows := call(t, s, "mail.messages", nil).([]map[string]any)
	if len(rows) != 2 || !slices.ContainsFunc(rows, func(r map[string]any) bool {
		return r["subject"] == "Paper reply" && r["document"] == document && r["has_attachments"] == true
	}) {
		t.Errorf("rows %+v", rows)
	}

	// A person's edit stays; a later sync files only new mail, and nothing twice.
	if _, err := s.Docs.Execute(ctx, document, "text.replace", map[string]any{"from": 0, "to": 0, "text": "Human annotation\n"}, "system:test"); err != nil {
		t.Fatal(err)
	}
	if again := call(t, s, "mail.sync", Args{"id": id}).(SyncResult); again.Imported != 0 || again.Skipped != 0 {
		t.Errorf("again %+v", again)
	}
	box.Deliver("From: Expert <expert@example.test>\nTo: me@example.test\nSubject: Paper reply\nMessage-ID: <reply2@example.test>\n\nOne more thing.\n")
	if later := call(t, s, "mail.sync", Args{"id": id}).(SyncResult); later.Imported != 1 {
		t.Errorf("later %+v", later)
	}
	if text, _ := s.ReadNote(ctx, document); !strings.HasPrefix(text, "Human annotation") {
		t.Errorf("the edit was lost: %s", text)
	}
	timeline = call(t, s, "contact.get", Args{"slug": slug}).(map[string]any)["timeline"].([]Row)
	if len(timeline) != 2 || !strings.Contains(timeline[0].Text("File"), "Paper reply (") {
		t.Errorf("timeline after the second reply %+v", timeline)
	}
	m, _ := s.mailbox(id)
	if m.cursor.UID != 3 || m.SyncedMessages != 3 || m.LastSyncAt == nil {
		t.Errorf("mailbox %+v cursor %+v", m, m.cursor)
	}

	// Another workspace doesn't see the mailbox.
	other := newService(t, "blank")
	other.DB = s.DB
	if imap := call(t, other, "mail.accounts", nil).(map[string]any)["imap"].([]Mailbox); len(imap) != 0 {
		t.Errorf("another workspace sees %+v", imap)
	}
	callErr(t, other, "mail.sync", Args{"id": id})

	// Mail from an address no contact has yet is filed to one by hand.
	call(t, s, "mail.assign", Args{"slug": slug, "email": "someone@else.test"})
	if timeline = call(t, s, "contact.get", Args{"slug": slug}).(map[string]any)["timeline"].([]Row); len(timeline) != 3 {
		t.Errorf("after assigning: %d entries", len(timeline))
	}
	call(t, s, "mail.delete", Args{"kind": "imap", "id": id})
	if _, err := s.Mail.Secrets.Get("imap/" + id); err == nil {
		t.Error("the password outlived its mailbox")
	}
}

// The Rust signals test: an automatic reply isn't a reply, an opt-out suppresses the person,
// and a bounce suppresses the failed address.
func TestMailSignals(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	var slugs []string
	for _, p := range [][2]string{{"Away", "away@example.test"}, {"Done", "done@example.test"}, {"Gone", "gone@example.test"}} {
		slug := call(t, s, "contact.create", Args{"Name": p[0], "Email": p[1]}).(map[string]any)["slug"].(string)
		s.AddChannel(ctx, slug, "email", p[1], "fixture", true)
		slugs = append(slugs, slug)
	}
	pendingDone := call(t, s, "draft.save", Args{"contact_id": slugs[1], "channel": "email", "subject": "Follow-up", "body": "..."}).(Draft).Path
	pendingGone := call(t, s, "draft.save", Args{"contact_id": slugs[2], "channel": "email", "subject": "Follow-up", "body": "..."}).(Draft).Path
	box := mailtest.IMAP(t, "me@example.test", "secret")
	box.Deliver("From: Away <away@example.test>\nTo: me@example.test\nSubject: Automatic reply: Hello\nMessage-ID: <auto@example.test>\nContent-Type: text/plain; charset=UTF-8\n\nI am out of office until Monday.\n")
	box.Deliver("From: Done <done@example.test>\nTo: me@example.test\nSubject: Re: Hello\nMessage-ID: <stop@example.test>\nContent-Type: text/plain; charset=UTF-8\n\nPlease unsubscribe me, thanks.\n")
	box.Deliver("From: Mail Delivery System <MAILER-DAEMON@mx.example.test>\nTo: me@example.test\nSubject: Undelivered Mail Returned to Sender\nMessage-ID: <dsn@example.test>\nContent-Type: text/plain; charset=UTF-8\n\nThis is the mail system.\n\nFinal-Recipient: rfc822; gone@example.test\nAction: failed\nStatus: 5.1.1\n")
	call(t, s, "mail.sync", Args{"id": addMailbox(t, s, box, false)})

	away := call(t, s, "contact.get", Args{"slug": slugs[0]}).(map[string]any)
	values := away["contact"].(Row)
	if values.Text("Last reply") != "" || values.Text("Stage") == "Replied" || !slices.ContainsFunc(away["timeline"].([]Row), func(r Row) bool { return strings.HasPrefix(r.Text("Title"), "Auto-reply") }) {
		t.Errorf("auto-reply %+v %+v", values.Values, away["timeline"])
	}
	// "until Monday" names no date: follow up in a week.
	if week := time.Now().UTC().AddDate(0, 0, 7).Format("2006-01-02"); values.Text("Follow up") != week {
		t.Errorf("follow up %q, want %s", values.Text("Follow up"), week)
	}
	done := call(t, s, "contact.get", Args{"slug": slugs[1]}).(map[string]any)
	if done["contact"].(Row).Text("Stage") != "Do not contact" || !slices.ContainsFunc(done["drafts"].([]Draft), func(d Draft) bool { return d.Path == pendingDone && d.Metadata["status"] == "discarded" }) {
		t.Errorf("opt-out %+v", done)
	}
	b, _ := os.ReadFile(filepath.Join(s.Workspace.Root, SuppressionFile))
	if !strings.Contains(string(b), "done@example.test") || !strings.Contains(string(b), "gone@example.test") {
		t.Errorf("suppression %s", b)
	}
	gone := call(t, s, "contact.get", Args{"slug": slugs[2]}).(map[string]any)
	if !slices.ContainsFunc(gone["drafts"].([]Draft), func(d Draft) bool { return d.Path == pendingGone && d.Metadata["status"] == "discarded" }) ||
		!slices.ContainsFunc(gone["timeline"].([]Row), func(r Row) bool { return strings.HasPrefix(r.Text("Title"), "Bounced") }) {
		t.Errorf("bounce %+v", gone)
	}
	before, _ := s.Rows(ctx, "interactions")
	if err := s.MatchMail(ctx); err != nil {
		t.Fatal(err)
	}
	if after, _ := s.Rows(ctx, "interactions"); len(after) != len(before) {
		t.Errorf("matching again added %d rows", len(after)-len(before))
	}
}

// The Rust send test: approval is of the saved bytes, delivery happens once.
func TestSendDraft(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	slug := call(t, s, "contact.create", Args{"Name": "Test Expert", "Email": "expert@example.test"}).(map[string]any)["slug"].(string)
	port, sessions := mailtest.SMTP(t)
	smtp := call(t, s, "mail.save", Args{"kind": "smtp", "input": map[string]any{"name": "Fixture", "password": "test",
		"settings": map[string]any{"host": "127.0.0.1", "port": float64(port), "username": "test", "from": "me@example.test", "fromName": "Me", "tlsMode": "plain"}}}).(SMTPAccount)
	if accounts := call(t, s, "mail.accounts", nil).(map[string]any); len(accounts["smtp"].([]SMTPAccount)) != 1 {
		t.Errorf("accounts %+v", accounts)
	}
	callErr(t, s, "mail.save", Args{"kind": "smtp", "input": map[string]any{"name": "No password", "settings": map[string]any{"host": "h", "username": "u", "from": "a@b.c"}}})

	path := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "email", "to": "expert@example.test", "subject": "Review", "body": "Thanks for the reply.", "in_reply_to": "<incoming@example.test>"}).(Draft).Path
	if e := callErr(t, s, "draft.send", Args{"path": path, "connection": smtp.ID}); !strings.Contains(e, "approve") {
		t.Errorf("unapproved: %s", e)
	}
	call(t, s, "draft.status", Args{"path": path, "status": "approved"})
	s.Docs.Execute(ctx, path, "property.set", map[string]any{"key": "subject", "value": "Changed"}, "system:test")
	if e := callErr(t, s, "draft.send", Args{"path": path, "connection": smtp.ID}); !strings.Contains(e, "approve") {
		t.Errorf("changed after approval: %s", e)
	}
	call(t, s, "draft.status", Args{"path": path, "status": "approved"})
	sent := call(t, s, "draft.send", Args{"path": path, "connection": smtp.ID}).(map[string]any)
	if sent["status"] != "sent" {
		t.Fatalf("sent %+v", sent)
	}
	payload := <-sessions
	for _, want := range []string{"In-Reply-To: <incoming@example.test>", "Subject: Changed", "Thanks for the reply.", `From: "Me" <me@example.test>`, "RCPT TO:<expert@example.test>"} {
		if !strings.Contains(payload, want) {
			t.Errorf("%q not in %q", want, payload)
		}
	}
	callErr(t, s, "draft.send", Args{"path": path, "connection": smtp.ID})
	contact, _ := s.Contact(ctx, slug)
	if contact.Text("Stage") != "Sent" || contact.Text("Follow up") == "" {
		t.Errorf("contact %+v", contact.Values)
	}
	if rows, _ := s.Rows(ctx, "interactions"); len(rows) != 1 || rows[0].Text("Message-ID") != sent["message_id"] {
		t.Errorf("interactions %+v", rows)
	}

	// An address not known for the contact needs confirming.
	typo := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "email", "to": "expert@exampel.test", "subject": "Hi", "body": "Hello"}).(Draft).Path
	call(t, s, "draft.status", Args{"path": typo, "status": "approved"})
	if e := callErr(t, s, "draft.send", Args{"path": typo, "connection": smtp.ID}); !strings.Contains(e, "not a known email") {
		t.Errorf("unknown recipient: %s", e)
	}
	call(t, s, "draft.send", Args{"path": typo, "connection": smtp.ID, "acknowledge_recipient": true})
	<-sessions

	// A failure before the message goes to the server leaves no send record: here the draft's
	// editor refuses the "sending" status. Once approved again, it sends.
	held := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "email", "to": "expert@example.test", "subject": "Held", "body": "Hello"}).(Draft).Path
	call(t, s, "draft.status", Args{"path": held, "status": "approved"})
	emit := s.Docs.Emit
	s.Docs.Emit = func(event string, data any) {
		r := data.(map[string]any)
		steps, id, session := r["steps"].([]kitpool.Step), r["id"].(string), r["session"].(string)
		go func() {
			if steps[0].Command != "text.read" {
				s.Docs.Reply(id, session, nil, "The editor refused")
				return
			}
			b, _ := os.ReadFile(filepath.Join(s.Workspace.Root, held))
			out, _ := json.Marshal([]map[string]any{{"text": string(b)}})
			s.Docs.Reply(id, session, out, "")
		}()
	}
	if err := s.Docs.Register(held, "editor"); err != nil {
		t.Fatal(err)
	}
	if e := callErr(t, s, "draft.send", Args{"path": held, "connection": smtp.ID}); !strings.Contains(e, "The editor refused") {
		t.Errorf("refused: %s", e)
	}
	s.Docs.Unregister(held, "editor")
	s.Docs.Emit = emit
	var receipts int
	s.DB.QueryRow(`SELECT COUNT(*) FROM outreach_sent_receipts WHERE workspace = ? AND path = ?`, s.Workspace.Root, held).Scan(&receipts)
	if receipts != 0 {
		t.Errorf("%d send records for a draft that wasn't sent", receipts)
	}
	call(t, s, "draft.status", Args{"path": held, "status": "approved"})
	if sent := call(t, s, "draft.send", Args{"path": held, "connection": smtp.ID}).(map[string]any); sent["status"] != "sent" {
		t.Errorf("held draft %+v", sent)
	}
	<-sessions

	// A send the server doesn't confirm is locked as uncertain, never retried.
	if test := call(t, s, "mail.test", Args{"kind": "smtp", "id": smtp.ID}).(map[string]any); test["ok"] != true {
		t.Errorf("test %+v", test)
	}
	<-sessions
	dead := call(t, s, "mail.save", Args{"kind": "smtp", "input": map[string]any{"name": "Down", "password": "p",
		"settings": map[string]any{"host": "127.0.0.1", "port": 1.0, "username": "u", "from": "me@example.test", "tlsMode": "plain"}}}).(SMTPAccount)
	again := call(t, s, "draft.save", Args{"contact_id": slug, "channel": "email", "subject": "Again", "body": "Hello"}).(Draft).Path
	call(t, s, "draft.status", Args{"path": again, "status": "approved"})
	if e := callErr(t, s, "draft.send", Args{"path": again, "connection": dead.ID}); !strings.Contains(e, "Sending wasn't confirmed") {
		t.Errorf("down: %s", e)
	}
	note, _ := s.ReadNote(ctx, again)
	if Metadata(note)["status"] != "uncertain" {
		t.Errorf("status %v", Metadata(note)["status"])
	}
	callErr(t, s, "draft.status", Args{"path": again, "status": "approved"})
	call(t, s, "mail.delete", Args{"kind": "smtp", "id": dead.ID})
	if accounts := call(t, s, "mail.accounts", nil).(map[string]any); len(accounts["smtp"].([]SMTPAccount)) != 1 {
		t.Errorf("after delete %+v", accounts)
	}
}

// The first sync starts with the last mail.FirstSyncDays, not the mailbox's history, and one
// sync catches up with more than a batch of new mail.
func TestFirstSyncIsRecentAndCatchesUp(t *testing.T) {
	s := newService(t, "expert-outreach")
	box := mailtest.IMAP(t, "me@example.test", "secret")
	message := func(n int) string {
		return fmt.Sprintf("From: Sender %d <s%d@example.test>\nTo: me@example.test\nSubject: Message %d\nMessage-ID: <m%d@example.test>\n\nBody %d\n", n, n, n, n, n)
	}
	box.DeliverAt(message(1), time.Now().AddDate(0, 0, -(mail.FirstSyncDays+10)))
	box.DeliverAt(message(2), time.Now().AddDate(0, 0, -(mail.FirstSyncDays+1)))
	for n := 3; n < 3+mail.FetchLimit+20; n++ {
		box.DeliverAt(message(n), time.Now().AddDate(0, 0, -2))
	}
	id := addMailbox(t, s, box, false)
	result := call(t, s, "mail.sync", Args{"id": id}).(SyncResult)
	if result.Imported != mail.FetchLimit+20 || result.Failed != 0 {
		t.Fatalf("first sync %+v", result)
	}
	subjects := map[string]bool{}
	for _, r := range call(t, s, "mail.messages", nil).([]map[string]any) {
		subjects[r["subject"].(string)] = true
	}
	if subjects["Message 1"] || subjects["Message 2"] || !subjects["Message 3"] || !subjects[fmt.Sprintf("Message %d", 2+mail.FetchLimit+20)] {
		t.Errorf("first sync filed %d messages: %v", len(subjects), subjects)
	}

	// Later mail comes in whatever its date; the old mail stays out.
	box.DeliverAt(message(500), time.Now().AddDate(-1, 0, 0))
	if again := call(t, s, "mail.sync", Args{"id": id}).(SyncResult); again.Imported != 1 {
		t.Errorf("second sync %+v", again)
	}
}

// A message over the import limit is recorded as failed and the cursor moves past it: the
// mailbox doesn't stall on it.
func TestSyncMovesPastTooLargeMessages(t *testing.T) {
	s := newService(t, "expert-outreach")
	box := mailtest.IMAP(t, "me@example.test", "secret")
	box.Deliver("From: a@example.test\nSubject: Before\nMessage-ID: <before@example.test>\n\nOne\n")
	box.Deliver("From: a@example.test\nSubject: Huge\n\n" + strings.Repeat(strings.Repeat("a", 76)+"\n", mail.MaxRawMessage/77+1))
	box.Deliver("From: a@example.test\nSubject: After\nMessage-ID: <after@example.test>\n\nThree\n")
	id := addMailbox(t, s, box, false)
	result := call(t, s, "mail.sync", Args{"id": id}).(SyncResult)
	if result.Imported != 2 || result.Failed != 1 {
		t.Fatalf("sync %+v", result)
	}
	m, _ := s.mailbox(id)
	if m.cursor.UID != 3 || m.Status != "paused" || m.LastError != "" {
		t.Errorf("mailbox %+v cursor %+v", m, m.cursor)
	}
	var problem string
	s.DB.QueryRow(`SELECT last_error FROM outreach_sync_items WHERE workflow_id = ? AND uid = 2 AND status = 'failed'`, id).Scan(&problem)
	if !strings.Contains(problem, "too large") {
		t.Errorf("recorded %q", problem)
	}
	if again := call(t, s, "mail.sync", Args{"id": id}).(SyncResult); again.Imported != 0 || again.Failed != 0 {
		t.Errorf("again %+v", again)
	}
}
