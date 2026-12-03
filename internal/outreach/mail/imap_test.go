// SPDX-License-Identifier: AGPL-3.0-or-later

package mail_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail/mailtest"
)

func TestIMAPFetch(t *testing.T) {
	ctx := context.Background()
	box := mailtest.IMAP(t, "me@example.test", "secret")
	for i := 1; i <= mail.FetchLimit+5; i++ {
		box.Deliver(fmt.Sprintf("From: Ada <ada@example.test>\nTo: me@example.test\nSubject: Message %d\nMessage-ID: <m%d@example.test>\n\nBody %d\n", i, i, i))
	}
	port := box.Port
	config := mail.IMAPConfig{Host: "127.0.0.1", Port: port, TLSMode: "plain", Username: "me@example.test"}
	if err := (mail.IMAP{}).Test(ctx, config, "secret"); err != nil {
		t.Fatal(err)
	}
	if err, ok := (mail.IMAP{}).Test(ctx, config, "wrong").(*mail.SyncError); !ok || err.Code != mail.ErrAuthentication {
		t.Errorf("wrong password: %v", err)
	}
	missing := config
	missing.Mailbox = "Nope"
	if err, ok := (mail.IMAP{}).Test(ctx, missing, "secret").(*mail.SyncError); !ok || err.Code != mail.ErrMailbox {
		t.Errorf("missing mailbox: %v", err)
	}
	if err, ok := (mail.IMAP{}).Test(ctx, mail.IMAPConfig{Port: port}, "secret").(*mail.SyncError); !ok || err.Code != mail.ErrInvalidConfig {
		t.Errorf("no host: %v", err)
	}

	first, err := (mail.IMAP{}).Fetch(ctx, config, "secret", mail.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if first.Total != mail.FetchLimit+5 || len(first.Messages) != mail.FetchLimit || first.Messages[0].UID != 1 || first.UIDValidity == 0 {
		t.Fatalf("first batch: total %d, %d messages, first UID %d", first.Total, len(first.Messages), first.Messages[0].UID)
	}
	m, err := mail.Parse(first.Messages[0].Raw, first.Messages[0].InternalDate)
	if err != nil || m.Subject != "Message 1" || !strings.Contains(m.Markdown, "Body 1") {
		t.Errorf("first message %+v %v", m, err)
	}
	cursor := mail.Cursor{first.UIDValidity, first.Messages[len(first.Messages)-1].UID}
	second, err := (mail.IMAP{}).Fetch(ctx, config, "secret", cursor)
	if err != nil || len(second.Messages) != 5 || second.Messages[0].UID != mail.FetchLimit+1 {
		t.Fatalf("second batch %d messages, %v", len(second.Messages), err)
	}
	box.Deliver("Subject: Later\n\nNew\n")
	third, err := (mail.IMAP{}).Fetch(ctx, config, "secret", mail.Cursor{first.UIDValidity, second.Messages[4].UID})
	if err != nil || len(third.Messages) != 1 || third.Total != 1 {
		t.Fatalf("third batch %+v, %v", third, err)
	}
	// Another UIDVALIDITY (the mailbox was recreated) starts over.
	again, err := (mail.IMAP{}).Fetch(ctx, config, "secret", mail.Cursor{first.UIDValidity + 1, 50})
	if err != nil || again.Total != mail.FetchLimit+6 {
		t.Errorf("new UIDVALIDITY: total %d, %v", again.Total, err)
	}
}

// A message over the import limit isn't downloaded: it comes back with a problem, between the
// others, so the cursor can move past it.
func TestIMAPFetchReportsTooLargeMessages(t *testing.T) {
	ctx := context.Background()
	box := mailtest.IMAP(t, "me@example.test", "secret")
	box.Deliver("Subject: Small 1\n\nOne\n")
	box.Deliver("Subject: Huge\n\n" + strings.Repeat(strings.Repeat("a", 76)+"\n", mail.MaxRawMessage/77+1))
	box.Deliver("Subject: Small 3\n\nThree\n")
	config := mail.IMAPConfig{Host: "127.0.0.1", Port: box.Port, TLSMode: "plain", Username: "me@example.test"}
	batch, err := (mail.IMAP{}).Fetch(ctx, config, "secret", mail.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Messages) != 3 || batch.Total != 3 {
		t.Fatalf("batch: total %d, %d messages", batch.Total, len(batch.Messages))
	}
	if huge := batch.Messages[1]; huge.UID != 2 || huge.Raw != nil || !strings.Contains(huge.Problem, "too large") {
		t.Errorf("huge message %d %q, %d bytes", huge.UID, huge.Problem, len(huge.Raw))
	}
	for _, i := range []int{0, 2} {
		if m := batch.Messages[i]; m.Problem != "" || len(m.Raw) == 0 {
			t.Errorf("message %d: %q, %d bytes", m.UID, m.Problem, len(m.Raw))
		}
	}
	// One new message after the cursor is one message, not a listing of the whole mailbox.
	box.Deliver("Subject: Later\n\nNew\n")
	later, err := (mail.IMAP{}).Fetch(ctx, config, "secret", mail.Cursor{UIDValidity: batch.UIDValidity, UID: 3})
	if err != nil || len(later.Messages) != 1 || later.Messages[0].UID != 4 || later.Total != 1 {
		t.Errorf("later batch %+v, %v", later, err)
	}
}
