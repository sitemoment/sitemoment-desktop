// SPDX-License-Identifier: AGPL-3.0-or-later

package mail

import (
	"slices"
	"testing"
	"time"
)

func TestBounces(t *testing.T) {
	dsn := "This is the mail system.\nFinal-Recipient: rfc822; gone@example.com\nAction: failed\nStatus: 5.1.1"
	if s, failed := Classify("Undelivered Mail Returned to Sender", "MAILER-DAEMON@mx.example.com", dsn); s != Bounce || !slices.Equal(failed, []string{"gone@example.com"}) {
		t.Errorf("dsn: %v %v", s, failed)
	}
	if got := FailedRecipients("X-Failed-Recipients: a@x.io, b@y.io"); !slices.Equal(got, []string{"a@x.io", "b@y.io"}) {
		t.Errorf("failed %v", got)
	}
	// A person writing about a "returned mail" problem isn't a bounce without a report.
	if s, _ := Classify("Returned mail question", "lin@example.com", "我的邮件被退回了怎么办"); s != Normal {
		t.Errorf("question: %v", s)
	}
}

func TestReturnDates(t *testing.T) {
	today := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	for text, want := range map[string]string{"Back on 2026-11-10": "2026-11-10", "我 11月10日 回来": "2026-11-10", "Out until November 12.": "2026-11-12", "back 5 Jan": "2027-01-05"} {
		if d, ok := ReturnDate(text, today); !ok || d.Format("2006-01-02") != want {
			t.Errorf("%q: %v %v", text, d, ok)
		}
	}
	if _, ok := ReturnDate("I am away this week", today); ok {
		t.Error("a date in a sentence without one")
	}
}

func TestOptOutsAndAutoReplies(t *testing.T) {
	for _, c := range []struct {
		subject, body string
		want          Signal
	}{
		{"Re: 问候", "请不要再联系我，谢谢", Unsubscribe},
		{"Re: hello", "STOP", Unsubscribe},
		{"Re: hello", "Please unsubscribe me.", Unsubscribe},
		{"Automatic reply: hello", "I am out until Monday", AutoReply},
		{"自动回复：问候", "休假中", AutoReply},
		// Words inside sentences, or quoted, don't opt out.
		{"Re: hello", "Thanks! The bus stopped near the office.\n> unsubscribe", Normal},
		{"Re: 合作", "很感兴趣，下周聊聊？", Normal},
	} {
		if s, _ := Classify(c.subject, "lin@example.com", c.body); s != c.want {
			t.Errorf("%q / %q: %v, want %v", c.subject, c.body, s, c.want)
		}
	}
}
