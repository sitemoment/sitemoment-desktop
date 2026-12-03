// SPDX-License-Identifier: AGPL-3.0-or-later

package mail

import (
	"strings"
	"testing"
	"time"
)

func TestParseMultipart(t *testing.T) {
	raw := "From: \"Ada L\" <ada@example.com>\r\nTo: bob@example.com, \"C\" <c@example.com>\r\n" +
		"Subject: =?utf-8?B?R3LDvMOfZQ==?=\r\nMessage-ID: <abc@example.com>\r\nDate: Fri, 09 Oct 2026 03:57:06 +0000\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=XX\r\n\r\n" +
		"--XX\r\nContent-Type: multipart/alternative; boundary=YY\r\n\r\n" +
		"--YY\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello\r\n=====\r\nBody text\r\n" +
		"--YY\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<h1>Hello</h1><p>Body <b>text</b></p><script>x()</script><div style=\"display:none\">secret</div><a href=\"javascript:x()\">link</a>\r\n" +
		"--YY--\r\n--XX\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"re:port.pdf\"\r\n\r\n%PDF\r\n--XX--\r\n"
	m, err := Parse([]byte(raw), time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "Grüße" || m.From != `"Ada L" <ada@example.com>` || m.To != `<bob@example.com>, "C" <c@example.com>` || m.MessageID != "abc@example.com" {
		t.Errorf("headers %+v", m)
	}
	if m.ReceivedAt.UnixMilli() != 1_791_518_226_000 {
		t.Errorf("date %v", m.ReceivedAt)
	}
	if !strings.HasPrefix(m.Markdown, "# Hello") || !strings.Contains(m.Markdown, "Body **text**") || strings.Contains(m.Markdown, "secret") || strings.Contains(m.Markdown, "javascript") {
		t.Errorf("markdown %q", m.Markdown)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].Filename != "re-port.pdf" || m.Attachments[0].ContentType != "application/pdf" || string(m.Attachments[0].Data) != "%PDF" {
		t.Errorf("attachments %+v", m.Attachments)
	}
}

func TestParsePlainAndCharsets(t *testing.T) {
	raw := "From: =?gb2312?B?1cXI/Q==?= <z@example.com>\r\nSubject: =?gb2312?B?xOO6ww==?=\r\nContent-Type: text/plain; charset=gb2312\r\nContent-Transfer-Encoding: base64\r\n\r\nxOO6ww==\r\n"
	m, err := Parse([]byte(raw), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "你好" || m.From != `"张三" <z@example.com>` || m.Markdown != "你好" || m.Preview != "你好" {
		t.Errorf("%+v", m)
	}
	if time.Since(m.ReceivedAt) > time.Minute {
		t.Errorf("a message without dates is received now: %v", m.ReceivedAt)
	}
}

func TestPlainTextHeadingsAndRules(t *testing.T) {
	for in, want := range map[string]string{"Title\n=====\n\n----\nText  \r\n": "## Title\n\nText", "    Sub\n---": "## Sub", "x\n    Sub\n---": "x\n#### Sub"} {
		if got := ConvertPlainText(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestPreviewsNamesAndEmptyBodies(t *testing.T) {
	if PreviewText("a  b\n c", 240) != "a b c" || PreviewText("abcdef", 4) != "abc..." {
		t.Error("PreviewText")
	}
	if SanitizeAttachmentName(" ../x/..evil:name. ") != "evil-name" || SanitizeAttachmentName(" ") != "attachment" {
		t.Errorf("SanitizeAttachmentName %q", SanitizeAttachmentName(" ../x/..evil:name. "))
	}
	m, err := Parse([]byte("Subject: \r\n\r\n"), time.Time{})
	if err != nil || m.Subject != "Untitled email" || m.Markdown != "_This message has no readable text body._" {
		t.Errorf("%+v %v", m, err)
	}
	if _, err := Parse(nil, time.Time{}); err == nil {
		t.Error("an empty message parsed")
	}
}
