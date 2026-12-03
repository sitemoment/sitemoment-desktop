// SPDX-License-Identifier: AGPL-3.0-or-later

package mail_test

import (
	"context"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail/mailtest"
)

func TestSendThroughFixture(t *testing.T) {
	port, received := mailtest.SMTP(t, "AUTH PLAIN")
	c := mail.SMTPConfig{Host: "127.0.0.1", Port: port, Username: "test", Password: "secret", From: "me@example.test", FromName: "Ada Lovelace", TLSMode: "plain"}
	err := mail.Send(context.Background(), c, mail.OutgoingMessage{MessageID: "<1@x>", InReplyTo: "<in@x>", To: "Grace <grace@example.test>", Subject: "Review", Body: "Line one\n.dot line"})
	if err != nil {
		t.Fatal(err)
	}
	got := <-received
	for _, want := range []string{"AUTH PLAIN", "MAIL FROM:<me@example.test> BODY=8BITMIME", "RCPT TO:<grace@example.test>", `From: "Ada Lovelace" <me@example.test>`,
		"In-Reply-To: <in@x>", "References: <in@x>", "Message-ID: <1@x>", "Line one\r\n..dot line"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q not in %q", want, got)
		}
	}
}

func TestSMTPErrors(t *testing.T) {
	ctx := context.Background()
	port, _ := mailtest.SMTP(t, "AUTH PLAIN")
	err := mail.VerifySMTP(ctx, mail.SMTPConfig{Host: "127.0.0.1", Port: port, Username: "test", Password: "wrong", From: "me@x.test", TLSMode: "plain"})
	if e, ok := err.(*mail.SMTPError); !ok || e.Code != mail.ErrAuthFailed || !strings.HasPrefix(e.Message, "535") {
		t.Errorf("wrong password: %v", err)
	}
	port, _ = mailtest.SMTP(t)
	err = mail.VerifySMTP(ctx, mail.SMTPConfig{Host: "127.0.0.1", Port: port, Username: "u", Password: "p", From: "me@x.test", TLSMode: "starttls"})
	if e, ok := err.(*mail.SMTPError); !ok || e.Code != mail.ErrStartTLSUnsupported {
		t.Errorf("no STARTTLS: %v", err)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := l.Addr().(*net.TCPAddr).Port
	l.Close()
	err = mail.VerifySMTP(ctx, mail.SMTPConfig{Host: "127.0.0.1", Port: closed, TLSMode: "plain"})
	if e, ok := err.(*mail.SMTPError); !ok || e.Code != mail.ErrConnectRefused {
		t.Errorf("refused: %v", err)
	}
	if err := mail.Send(ctx, mail.SMTPConfig{}, mail.OutgoingMessage{To: "nobody", Subject: "x"}); err == nil || err.(*mail.SMTPError).Code != mail.ErrConnectionInvalid {
		t.Errorf("bad recipient: %v", err)
	}
}

func TestBuildMessageAndAddresses(t *testing.T) {
	raw := mail.BuildMessage(mail.SMTPConfig{From: "bot@x.com", FromName: "张三"}, mail.OutgoingMessage{To: "a@b.com", Subject: "Hi\nBcc: evil@x.com", Body: "one\ntwo\r\nthree"})
	if strings.Contains(raw, "\nBcc:") || !strings.Contains(raw, "Subject: HiBcc: evil@x.com") || !strings.Contains(raw, "one\r\ntwo\r\nthree") || !strings.Contains(raw, "From: =?utf-8?q?=E5=BC=A0=E4=B8=89?= <bot@x.com>") {
		t.Errorf("%q", raw)
	}
	for in, want := range map[string]string{"a@b.com": "a@b.com", "Ada <a@b.com>": "a@b.com"} {
		if got, err := mail.ParseAddress(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for in, want := range map[string]string{"": "mail: no address", "nope": "mail: missing '@' or angle-addr", "a@b c": "mail: invalid string"} {
		if _, err := mail.ParseAddress(in); err == nil || err.Error() != want {
			t.Errorf("%q: %v", in, err)
		}
	}
	if mail.ValidateSMTP(map[string]any{"host": "h", "port": 587.0, "username": "u", "from": "me@x.test"}, "") == nil {
		t.Error("an account without a password validated")
	}
}

// Non-ASCII headers are encoded words and the body is quoted-printable: no line of a CJK draft,
// or of one long paragraph, goes past what SMTP allows, and both read back unchanged.
func TestBuildMessageEncodesCJKAndLongLines(t *testing.T) {
	subject := "关于合作的回复：下周可以通话吗"
	body := "您好，\n\n" + strings.Repeat("感谢您的回复，我们很期待与您合作。", 40) + "\n" + strings.Repeat("x", 1500) + "\n结束"
	raw := mail.BuildMessage(mail.SMTPConfig{From: "bot@x.com", FromName: "张三"}, mail.OutgoingMessage{To: "李四 <li@example.test>", Subject: subject, Body: body})
	for _, line := range strings.Split(raw, "\r\n") {
		if len(line) > 998 {
			t.Fatalf("a line of %d bytes", len(line))
		}
		for _, c := range []byte(line) {
			if c >= 128 {
				t.Fatalf("8-bit text in %q", line)
			}
		}
	}
	m, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var words mime.WordDecoder
	if got, err := words.DecodeHeader(m.Header.Get("Subject")); err != nil || got != subject {
		t.Errorf("subject %q %v", got, err)
	}
	if to, err := netmail.ParseAddress(m.Header.Get("To")); err != nil || to.Name != "李四" || to.Address != "li@example.test" {
		t.Errorf("to %+v %v", to, err)
	}
	if m.Header.Get("Content-Transfer-Encoding") != "quoted-printable" {
		t.Errorf("encoding %q", m.Header.Get("Content-Transfer-Encoding"))
	}
	decoded, err := io.ReadAll(quotedprintable.NewReader(m.Body))
	if err != nil || string(decoded) != strings.ReplaceAll(body, "\n", "\r\n") {
		t.Errorf("body %q %v", decoded, err)
	}
}
