// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mail is OutreachDex's email: reading messages from an IMAP mailbox and turning them
// into Markdown, sending through SMTP (directly or through a proxy), and recognizing bounces,
// opt-outs and automatic replies. It knows nothing of workspaces; internal/service files the
// messages and matches them to contacts.
package mail

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	md "github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // decoders for non-UTF-8 charsets
	gomail "github.com/emersion/go-message/mail"
	"golang.org/x/net/html"
)

// Import limits.
const (
	MaxRawMessage  = 25 << 20
	maxTextPart    = 10 << 20
	maxAttachment  = 20 << 20
	maxAttachments = 50
)

// Attachment is a file a message carries.
type Attachment struct {
	Filename, ContentType string
	Data                  []byte
}

// Message is a message ready to file: its headers as text, its body as Markdown, a short
// preview and its attachments.
type Message struct {
	Subject, From, To, Cc string
	// ReceivedAt is the message's Date, else the server's receive time, else now.
	ReceivedAt time.Time
	// MessageID is without its angle brackets.
	MessageID, Markdown, Preview string
	Attachments                  []Attachment
}

// formatAddresses renders a header's addresses as `"Name" <address>, <address>`.
func formatAddresses(h *gomail.Header, key string) string {
	list, err := h.AddressList(key)
	if err != nil {
		// A header the parser can't read is kept as written.
		text, _ := h.Text(key)
		return strings.TrimSpace(text)
	}
	parts := make([]string, len(list))
	for i, a := range list {
		if name := strings.TrimSpace(a.Name); name != "" {
			parts[i] = fmt.Sprintf(`"%s" <%s>`, strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name), a.Address)
		} else {
			parts[i] = "<" + a.Address + ">"
		}
	}
	return strings.Join(parts, ", ")
}

// Parse reads a raw RFC 5322 message; internalDate is the server's receive time, zero when
// unknown.
func Parse(raw []byte, internalDate time.Time) (Message, error) {
	if len(raw) == 0 {
		return Message{}, errors.New("email message body is empty")
	}
	if len(raw) > MaxRawMessage {
		return Message{}, fmt.Errorf("email message exceeds the %d MB import limit", MaxRawMessage>>20)
	}
	r, err := gomail.CreateReader(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		return Message{}, fmt.Errorf("parse email message: %w", err)
	}
	h := &r.Header
	m := Message{From: formatAddresses(h, "From"), To: formatAddresses(h, "To"), Cc: formatAddresses(h, "Cc")}
	if subject, err := h.Subject(); err == nil {
		m.Subject = strings.TrimSpace(subject)
	} else {
		m.Subject = strings.TrimSpace(h.Get("Subject"))
	}
	if m.Subject == "" {
		m.Subject = "Untitled email"
	}
	if id, err := h.MessageID(); err == nil && id != "" {
		m.MessageID = id
	} else {
		m.MessageID = strings.Trim(strings.TrimSpace(h.Get("Message-Id")), "<>")
	}
	switch date, err := h.Date(); {
	case err == nil && date.Unix() > 0:
		m.ReceivedAt = date
	case !internalDate.IsZero():
		m.ReceivedAt = internalDate
	default:
		m.ReceivedAt = time.Now()
	}

	var plain, htmlText string
	for {
		p, err := r.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil && !message.IsUnknownCharset(err) {
			return Message{}, fmt.Errorf("parse email message: %w", err)
		}
		if p == nil {
			continue
		}
		switch ph := p.Header.(type) {
		case *gomail.AttachmentHeader:
			if len(m.Attachments) >= maxAttachments {
				return Message{}, fmt.Errorf("email contains more than %d attachments", maxAttachments)
			}
			name, _ := ph.Filename()
			if name == "" {
				name = "attachment"
			}
			data, err := io.ReadAll(io.LimitReader(p.Body, maxAttachment+1))
			if err != nil {
				return Message{}, fmt.Errorf("read attachment %q: %w", name, err)
			}
			if len(data) > maxAttachment {
				return Message{}, fmt.Errorf("read attachment %q: MIME part exceeds the %d MB import limit", name, maxAttachment>>20)
			}
			ct, _, _ := ph.ContentType()
			m.Attachments = append(m.Attachments, Attachment{Filename: SanitizeAttachmentName(name), ContentType: strings.ToLower(ct), Data: data})
		case *gomail.InlineHeader:
			ct, _, _ := ph.ContentType()
			if ct != "text/plain" && ct != "text/html" && ct != "" {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(p.Body, maxTextPart+1))
			if err != nil {
				return Message{}, fmt.Errorf("read message text: %w", err)
			}
			if len(data) > maxTextPart {
				return Message{}, fmt.Errorf("MIME part exceeds the %d MB import limit", maxTextPart>>20)
			}
			if ct == "text/html" {
				if htmlText == "" {
					htmlText = string(data)
				}
			} else if plain == "" {
				plain = ConvertPlainText(string(data))
			}
		}
	}
	if htmlText != "" {
		converted, err := ConvertHTML(htmlText)
		if err != nil && plain == "" {
			return Message{}, fmt.Errorf("convert email HTML to Markdown: %w", err)
		}
		m.Markdown = converted
	}
	if m.Markdown == "" {
		m.Markdown = plain
	}
	if m.Markdown == "" {
		m.Markdown = "_This message has no readable text body._"
	}
	m.Preview = PreviewText(m.Markdown, 240)
	return m, nil
}

// PreviewText collapses whitespace and cuts to limit characters.
func PreviewText(value string, limit int) string {
	joined := strings.Join(strings.Fields(value), " ")
	if utf8.RuneCountInString(joined) <= limit {
		return joined
	}
	return strings.TrimSpace(string([]rune(joined)[:limit-1])) + "..."
}

// NormalizeText has \n line ends, no trailing spaces on a line, and no blank ends.
func NormalizeText(value string) string {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\r", "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// decorativeLine is the character of a line made of three or more of the same -, =, _ or *.
func decorativeLine(value string) rune {
	var marker rune
	count := 0
	for _, c := range value {
		switch {
		case c == ' ' || c == '\t':
			continue
		case c != '-' && c != '=' && c != '_' && c != '*':
			return 0
		case marker == 0:
			marker = c
		case marker != c:
			return 0
		}
		count++
	}
	if count >= 3 {
		return marker
	}
	return 0
}

func indentWidth(value string) int {
	n := 0
	for _, c := range value {
		switch c {
		case ' ':
			n++
		case '\t':
			n += 2
		default:
			return n
		}
	}
	return n
}

// ConvertPlainText turns setext underlines into ATX headings and drops decorative rules.
func ConvertPlainText(value string) string {
	lines := strings.Split(NormalizeText(value), "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) != "" && i+1 < len(lines) {
			if c := decorativeLine(lines[i+1]); c == '-' || c == '=' {
				out = append(out, strings.Repeat("#", 2+min(indentWidth(line)/2, 4))+" "+strings.TrimSpace(line))
				i++
				continue
			}
		}
		if decorativeLine(line) == 0 {
			out = append(out, line)
		}
	}
	return NormalizeText(strings.Join(out, "\n"))
}

// unsafeTags are removed with their content.
var unsafeTags = map[string]bool{"script": true, "style": true, "iframe": true, "object": true, "embed": true, "form": true, "input": true,
	"button": true, "img": true, "source": true, "video": true, "audio": true}

func hidden(n *html.Node) bool {
	for _, a := range n.Attr {
		switch strings.ToLower(a.Key) {
		case "hidden":
			return true
		case "aria-hidden":
			if strings.EqualFold(strings.TrimSpace(a.Val), "true") {
				return true
			}
		case "style":
			compact := strings.ToLower(strings.Join(strings.Fields(a.Val), ""))
			if strings.Contains(compact, "display:none") || strings.Contains(compact, "visibility:hidden") || strings.Contains(compact, "mso-hide:all") {
				return true
			}
		}
	}
	return false
}

// sanitize removes active content, hidden elements, styles, event handlers and dangerous links.
func sanitize(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if c.Type == html.ElementNode && (unsafeTags[strings.ToLower(c.Data)] || hidden(c)) {
			n.RemoveChild(c)
		} else {
			if c.Type == html.ElementNode {
				kept := c.Attr[:0]
				for _, a := range c.Attr {
					key, value := strings.ToLower(a.Key), strings.ToLower(strings.TrimSpace(a.Val))
					dangerous := (key == "href" || key == "action") && (strings.HasPrefix(value, "javascript:") || strings.HasPrefix(value, "data:") || strings.HasPrefix(value, "file:"))
					if key != "style" && !strings.HasPrefix(key, "on") && key != "srcdoc" && !dangerous {
						kept = append(kept, a)
					}
				}
				c.Attr = kept
			}
			sanitize(c)
		}
		c = next
	}
}

var converter = md.NewConverter(md.WithPlugins(base.NewBasePlugin(), commonmark.NewCommonmarkPlugin(
	commonmark.WithHeadingStyle("atx"), commonmark.WithHorizontalRule("---"))))

// ConvertHTML turns an email's HTML into Markdown, without its active or hidden content.
func ConvertHTML(value string) (string, error) {
	doc, err := html.Parse(strings.NewReader(value))
	if err != nil {
		return "", err
	}
	sanitize(doc)
	out, err := converter.ConvertNode(doc)
	if err != nil {
		return "", err
	}
	return NormalizeText(string(out)), nil
}

// SanitizeAttachmentName is a safe file name for an attachment.
func SanitizeAttachmentName(value string) string {
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(value), `\`, "/"))
	if base == "." || base == "/" {
		base = ""
	}
	mapped := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == '/' || r == '\\' || r == ':' {
			return '-'
		}
		return r
	}, base)
	if trimmed := strings.Trim(mapped, " ."); trimmed != "" {
		return trimmed
	}
	return "attachment"
}
