// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Parsers for the conversation exports people can download themselves: a WhatsApp "Export
// chat" file (iOS .zip with _chat.txt, Android .txt) and LinkedIn's "Get a copy of your data"
// archive (messages.csv, Connections.csv, Profile.csv). Nothing here touches the network or an
// account; the importer in chats.go decides what is written.

// maxExportBytes refuses larger exports before reading them into memory.
const maxExportBytes = 200 << 20

// ChatMessage is one message of an export.
type ChatMessage struct {
	At time.Time
	// Author is the display name in the export (WhatsApp: saved name or phone number; LinkedIn:
	// FROM); AuthorURL the sender's normalized LinkedIn profile, "" for WhatsApp.
	Author, AuthorURL, Text string
}

// Key identifies a message across imports of the same or a longer export.
func (m ChatMessage) Key() string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d\x1f%s\x1f%s", m.At.Unix(), m.Author, m.Text))
	return hex.EncodeToString(sum[:6])
}

// ChatPerson is a conversation participant.
type ChatPerson struct {
	Name string
	// Handle is the phone number when a WhatsApp export shows one, or a normalized LinkedIn
	// profile URL.
	Handle, Email, Affiliation string
}

// ChatConversation is one conversation of a LinkedIn archive.
type ChatConversation struct {
	// Key is LinkedIn's conversation ID, or its participants when it has none.
	Key, Title   string
	Messages     []ChatMessage
	Participants []ChatPerson
}

// DateOrder is the day/month order of WhatsApp dates: exports carry no marker, so it is
// inferred or chosen. "dmy", "mdy" or "ymd".
type DateOrder string

func parseDateOrder(v string) DateOrder {
	switch v {
	case "dmy", "mdy", "ymd":
		return DateOrder(v)
	}
	return ""
}

// NormalizeLinkedIn is a lower-cased linkedin.com/in/<id>, without scheme, www., query or
// trailing slash.
func NormalizeLinkedIn(url string) string {
	url = strings.ToLower(strings.TrimSpace(url))
	url, _, _ = strings.Cut(url, "?")
	url, _, _ = strings.Cut(url, "#")
	url = strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")
	url = strings.TrimPrefix(strings.TrimPrefix(url, "www."), "m.")
	return strings.TrimRight(url, "/")
}

// PhoneDigits are a phone number's digits (a leading + dropped), or "" when value isn't one.
func PhoneDigits(value string) string {
	value = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(value), "\u202a"), "\u202c")
	var digits strings.Builder
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case strings.ContainsRune(" +-().\u00a0", r):
		default:
			return ""
		}
	}
	if digits.Len() < 6 {
		return ""
	}
	return digits.String()
}

func readExport(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("Couldn't read the file: %w", err)
	}
	if info.Size() > maxExportBytes {
		return nil, errors.New("The export is over 200 MB. Export the chat without media.")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("Couldn't read the file: %w", err)
	}
	return b, nil
}

// zipTexts are the text files of a .zip that wanted accepts, by lower-cased file name (the last
// path segment).
func zipTexts(b []byte, wanted func(string) bool) (map[string]string, error) {
	archive, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, errors.New("The file isn't a readable .zip archive.")
	}
	out := map[string]string{}
	for _, f := range archive.File {
		name := strings.ToLower(f.Name[strings.LastIndex(f.Name, "/")+1:])
		if f.FileInfo().IsDir() || !wanted(name) {
			continue
		}
		if f.UncompressedSize64 > maxExportBytes {
			return nil, errors.New("A file in the archive is too large.")
		}
		r, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("Couldn't read the archive: %w", err)
		}
		text, err := io.ReadAll(io.LimitReader(r, maxExportBytes))
		r.Close()
		if err != nil {
			return nil, fmt.Errorf("Couldn't read the archive: %w", err)
		}
		if !utf8.Valid(text) {
			return nil, fmt.Errorf("%s in the archive isn't UTF-8 text.", name)
		}
		out[name] = string(text)
	}
	return out, nil
}

func utf8Text(b []byte) (string, error) {
	b = bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))
	if !utf8.Valid(b) {
		return "", errors.New("The file isn't UTF-8 text.")
	}
	return string(b), nil
}

// waLine matches a line that starts a message or system notice: iOS `[06/03/2017, 00:45:12]
// Name: text`, Android `06/03/2017, 00:45 - Name: text`, with 12-hour times (`9:05 PM`,
// `下午9:05`) and /, . or - between the date's parts.
var waLine = regexp.MustCompile(`^[\x{200e}\x{200f}\x{202a}\x{202c}\x{feff}]*\[?(\d{1,4})[./-] ?(\d{1,2})[./-] ?(\d{1,4})\.?,? *(上午|下午|午前|午後|오전|오후)? ?(\d{1,2})[:.](\d{2})(?:[:.](\d{2}))? ?([AaPp]\.? ?[Mm]\.?)?\]? ?(?:- )?(.*)$`)

type waHead struct {
	date                 [3]int
	hour, minute, second int
	pm                   *bool
	rest                 string
}

func parseWALine(line string) (waHead, bool) {
	c := waLine.FindStringSubmatch(line)
	if c == nil {
		return waHead{}, false
	}
	num := func(i int) int { n, _ := strconv.Atoi(c[i]); return n }
	h := waHead{date: [3]int{num(1), num(2), num(3)}, hour: num(5), minute: num(6), second: num(7), rest: c[9]}
	if marker := c[4] + c[8]; marker != "" {
		pm := strings.HasPrefix(strings.ToLower(marker), "p") || marker == "下午" || marker == "午後" || marker == "오후"
		h.pm = &pm
	}
	return h, true
}

// inferOrder infers the date order from every date in an export: a first part over 31 means
// year-first, over 12 day-first, a second part over 12 month-first; else day-first, which most
// locales use. certain says whether the dates decided it.
func inferOrder(dates [][3]int) (DateOrder, bool) {
	for _, d := range dates {
		if d[0] > 31 {
			return "ymd", true
		}
	}
	for _, d := range dates {
		if d[0] > 12 {
			return "dmy", true
		}
	}
	for _, d := range dates {
		if d[1] > 12 {
			return "mdy", true
		}
	}
	return "dmy", len(dates) == 0
}

func waDate(d [3]int, order DateOrder) (y, m, day int, ok bool) {
	switch order {
	case "mdy":
		y, m, day = d[2], d[0], d[1]
	case "ymd":
		y, m, day = d[0], d[1], d[2]
	default:
		y, m, day = d[2], d[1], d[0]
	}
	if y < 100 {
		y += 2000
	}
	t := time.Date(y, time.Month(m), day, 0, 0, 0, 0, time.UTC)
	return y, m, day, t.Year() == y && int(t.Month()) == m && t.Day() == day
}

// waNotice matches system notices iOS attributes to the chat partner (marked with a leading
// U+200E); they aren't messages, and would otherwise count as a reply.
var waNotice = regexp.MustCompile(`(?i)end-to-end|端到端|エンドツーエンド|종단간|ende-zu-ende|extremo a extremo|ponta a ponta|security code|安全码|安全代码|disappearing messages|限时消息|消失消息`)

// waAuthor splits `Name: text`; a line without an author is a system notice (encryption, group
// changes), not a message.
func waAuthor(rest string) (string, string, bool) {
	author, text, ok := strings.Cut(rest, ": ")
	if !ok {
		return "", "", false
	}
	author = strings.TrimFunc(author, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("\u200e\u200f\u202a\u202c", r) })
	if author == "" || utf8.RuneCountInString(author) > 80 {
		return "", "", false
	}
	if strings.HasPrefix(text, "\u200e") && waNotice.MatchString(text) {
		return "", "", false
	}
	return author, strings.TrimLeft(text, "\u200e"), true
}

// WhatsAppTitle is the chat partner's name in an export's file name, when it follows WhatsApp's
// pattern (`WhatsApp Chat with Maya Chen.txt`, `WhatsApp Chat - Maya Chen.zip`).
func WhatsAppTitle(fileName string) string {
	stem := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(fileName, ".zip"), ".txt"))
	for _, prefix := range []string{"WhatsApp Chat with ", "WhatsApp Chat - ", "WhatsApp-Chat mit ", "Chat de WhatsApp con ", "Conversa do WhatsApp com "} {
		if name, ok := strings.CutPrefix(stem, prefix); ok && strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
	}
	return ""
}

// WhatsAppExport is a parsed WhatsApp chat.
type WhatsAppExport struct {
	Title string
	Order DateOrder
	// OrderCertain says whether the dates (or a choice) decided the order, not the default.
	OrderCertain bool
	Messages     []ChatMessage
	// Authors with their message counts, most active first.
	Authors []AuthorCount
}

type AuthorCount struct {
	Name     string
	Messages int
}

// ReadWhatsApp reads a WhatsApp export (.zip or .txt); order, when set, overrides the inferred
// date order. Its times have no time zone: they are read as this computer's local time.
func ReadWhatsApp(path string, order DateOrder) (WhatsAppExport, error) {
	b, err := readExport(path)
	if err != nil {
		return WhatsAppExport{}, err
	}
	var text string
	if bytes.HasPrefix(b, []byte("PK")) {
		texts, err := zipTexts(b, func(n string) bool { return strings.HasSuffix(n, ".txt") })
		if err != nil {
			return WhatsAppExport{}, err
		}
		var ok bool
		if text, ok = texts["_chat.txt"]; !ok {
			names := make([]string, 0, len(texts))
			for n := range texts {
				names = append(names, n)
			}
			if len(names) == 0 {
				return WhatsAppExport{}, errors.New("The archive has no chat text file. Export the chat again from WhatsApp.")
			}
			sort.Strings(names)
			text = texts[names[0]]
		}
	} else if text, err = utf8Text(b); err != nil {
		return WhatsAppExport{}, err
	}
	return ParseWhatsApp(text, WhatsAppTitle(filepath.Base(path)), order)
}

// ParseWhatsApp parses a WhatsApp chat's text.
func ParseWhatsApp(text, title string, order DateOrder) (WhatsAppExport, error) {
	type entry struct {
		head waHead
		body string
	}
	var entries []entry
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if head, ok := parseWALine(line); ok {
			entries = append(entries, entry{head, head.rest})
		} else if len(entries) > 0 {
			entries[len(entries)-1].body += "\n" + line
		}
	}
	if len(entries) == 0 {
		return WhatsAppExport{}, errors.New("This doesn't look like a WhatsApp chat export. In WhatsApp, open the chat → More → Export chat.")
	}
	dates := make([][3]int, len(entries))
	for i, e := range entries {
		dates[i] = e.head.date
	}
	inferred, certain := inferOrder(dates)
	if order == "" {
		order = inferred
	}
	export := WhatsAppExport{Title: title, Order: order, OrderCertain: certain || order != inferred}
	counts := map[string]int{}
	for _, e := range entries {
		author, body, ok := waAuthor(e.body)
		if !ok {
			continue
		}
		y, m, d, ok := waDate(e.head.date, order)
		if !ok {
			return WhatsAppExport{}, fmt.Errorf("The date %d/%d/%d doesn't fit the chosen date order.", e.head.date[0], e.head.date[1], e.head.date[2])
		}
		hour := e.head.hour
		if e.head.pm != nil {
			if *e.head.pm && hour < 12 {
				hour += 12
			} else if !*e.head.pm && hour == 12 {
				hour = 0
			}
		}
		if hour > 23 || e.head.minute > 59 || e.head.second > 59 {
			continue
		}
		at := time.Date(y, time.Month(m), d, hour, e.head.minute, e.head.second, 0, time.Local).UTC()
		counts[author]++
		export.Messages = append(export.Messages, ChatMessage{At: at, Author: author, Text: strings.TrimRight(body, " \t\r\n")})
	}
	if len(export.Messages) == 0 {
		return WhatsAppExport{}, errors.New("The export has no messages.")
	}
	for name, n := range counts {
		export.Authors = append(export.Authors, AuthorCount{name, n})
	}
	sort.Slice(export.Authors, func(i, j int) bool {
		a, b := export.Authors[i], export.Authors[j]
		return a.Messages > b.Messages || a.Messages == b.Messages && a.Name < b.Name
	})
	return export, nil
}

// WhatsAppKey is a one-to-one WhatsApp chat's stable key: its partner's identity.
func WhatsAppKey(partner string) string {
	id := PhoneDigits(partner)
	if id == "" {
		id = strings.ToLower(strings.TrimSpace(partner))
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:6])
}

// LinkedInExport is a parsed LinkedIn data archive.
type LinkedInExport struct {
	Conversations []ChatConversation
	// Me is the archive's owner, from Profile.csv or as the participant of most conversations.
	Me *ChatPerson
	// Connections are Connections.csv's people by profile URL.
	Connections map[string]ChatPerson
	Spam        int
}

// csvRows parses CSV whose header row may follow a few note lines (Connections.csv starts with
// "Notes:"); header recognizes the header row, whose cells are upper-cased.
func csvRows(text string, header func([]string) bool) ([]string, [][]string, error) {
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	var head []string
	var rows [][]string
	for {
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("The CSV is malformed: %w", err)
		}
		cells := make([]string, len(record))
		for i, c := range record {
			cells[i] = strings.TrimSpace(c)
		}
		if head == nil {
			upper := make([]string, len(cells))
			for i, c := range cells {
				upper[i] = strings.ToUpper(c)
			}
			if header(upper) {
				head = upper
			}
			continue
		}
		for _, c := range cells {
			if c != "" {
				rows = append(rows, cells)
				break
			}
		}
	}
	return head, rows, nil
}

func has(head []string, names ...string) bool {
	for _, n := range names {
		if column(head, n) < 0 {
			return false
		}
	}
	return true
}

func column(head []string, name string) int {
	for i, h := range head {
		if h == name {
			return i
		}
	}
	return -1
}

func cellOf(head, row []string, name string) string {
	if i := column(head, name); i >= 0 && i < len(row) {
		return row[i]
	}
	return ""
}

func linkedInDate(value string) (time.Time, bool) {
	value = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(value), " UTC"), "Z")
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "01/02/2006 15:04"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t, true
		}
	}
	t, err := time.Parse(time.RFC3339, value)
	return t.UTC(), err == nil
}

// ReadLinkedIn reads LinkedIn's data archive (.zip), or a messages.csv on its own.
func ReadLinkedIn(path string) (LinkedInExport, error) {
	b, err := readExport(path)
	if err != nil {
		return LinkedInExport{}, err
	}
	texts := map[string]string{}
	if bytes.HasPrefix(b, []byte("PK")) {
		if texts, err = zipTexts(b, func(n string) bool { return n == "messages.csv" || n == "connections.csv" || n == "profile.csv" }); err != nil {
			return LinkedInExport{}, err
		}
	} else if texts["messages.csv"], err = utf8Text(b); err != nil {
		return LinkedInExport{}, err
	}
	messages, ok := texts["messages.csv"]
	if !ok {
		return LinkedInExport{}, errors.New("The archive has no messages.csv. On LinkedIn, request your data with “Messages” selected.")
	}
	return ParseLinkedIn(messages, texts["connections.csv"], texts["profile.csv"])
}

// ParseLinkedIn parses messages.csv, with Connections.csv and Profile.csv when there ("" when
// not).
func ParseLinkedIn(messages, connections, profile string) (LinkedInExport, error) {
	head, rows, err := csvRows(messages, func(h []string) bool { return has(h, "FROM", "DATE") })
	if err != nil {
		return LinkedInExport{}, err
	}
	if !has(head, "FROM", "DATE") {
		return LinkedInExport{}, errors.New("messages.csv has no FROM and DATE columns.")
	}
	export := LinkedInExport{Connections: map[string]ChatPerson{}}
	if connections != "" {
		chead, crows, err := csvRows(connections, func(h []string) bool { return has(h, "FIRST NAME", "URL") })
		if err != nil {
			return LinkedInExport{}, err
		}
		for _, row := range crows {
			url := NormalizeLinkedIn(cellOf(chead, row, "URL"))
			if url == "" {
				continue
			}
			var affiliation []string
			for _, part := range []string{cellOf(chead, row, "POSITION"), cellOf(chead, row, "COMPANY")} {
				if part != "" {
					affiliation = append(affiliation, part)
				}
			}
			export.Connections[url] = ChatPerson{Name: strings.TrimSpace(cellOf(chead, row, "FIRST NAME") + " " + cellOf(chead, row, "LAST NAME")),
				Handle: url, Email: cellOf(chead, row, "EMAIL ADDRESS"), Affiliation: strings.Join(affiliation, ", ")}
		}
	}
	profileName := ""
	if profile != "" {
		if phead, prows, err := csvRows(profile, func(h []string) bool { return has(h, "FIRST NAME") }); err == nil && len(prows) > 0 {
			profileName = strings.TrimSpace(cellOf(phead, prows[0], "FIRST NAME") + " " + cellOf(phead, prows[0], "LAST NAME"))
		}
	}

	grouped := map[string]*ChatConversation{}
	var order []string
	for _, row := range rows {
		if strings.Contains(strings.ToLower(cellOf(head, row, "FOLDER")), "spam") {
			export.Spam++
			continue
		}
		at, ok := linkedInDate(cellOf(head, row, "DATE"))
		if !ok {
			continue
		}
		author := cellOf(head, row, "FROM")
		authorURL := NormalizeLinkedIn(cellOf(head, row, "SENDER PROFILE URL"))
		var toNames, toURLs []string
		for _, n := range strings.Split(cellOf(head, row, "TO"), ",") {
			if n = strings.TrimSpace(n); n != "" {
				toNames = append(toNames, n)
			}
		}
		for _, u := range strings.Split(cellOf(head, row, "RECIPIENT PROFILE URLS"), ",") {
			if u = NormalizeLinkedIn(u); u != "" {
				toURLs = append(toURLs, u)
			}
		}
		subject, content := cellOf(head, row, "SUBJECT"), cellOf(head, row, "CONTENT")
		text := content
		if subject != "" && content != "" {
			text = subject + "\n\n" + content
		} else if subject != "" {
			text = subject
		}
		// Without a conversation ID, its participants identify a conversation.
		key := cellOf(head, row, "CONVERSATION ID")
		if key == "" {
			ids := append(append([]string{}, toURLs...), authorURL)
			sort.Strings(ids)
			key = strings.Join(ids, "|")
		}
		c, ok := grouped[key]
		if !ok {
			c = &ChatConversation{Key: key, Title: cellOf(head, row, "CONVERSATION TITLE")}
			grouped[key] = c
			order = append(order, key)
		}
		add := func(name, url string) {
			for _, p := range c.Participants {
				if url == "" && p.Handle == "" && p.Name == name || url != "" && p.Handle == url {
					return
				}
			}
			if name != "" || url != "" {
				c.Participants = append(c.Participants, ChatPerson{Name: name, Handle: url})
			}
		}
		add(author, authorURL)
		for i, url := range toURLs {
			name := ""
			if i < len(toNames) {
				name = toNames[i]
			}
			add(name, url)
		}
		if len(toURLs) == 0 {
			for _, name := range toNames {
				add(name, "")
			}
		}
		c.Messages = append(c.Messages, ChatMessage{At: at, Author: author, AuthorURL: authorURL, Text: text})
	}
	sort.Strings(order)
	for _, key := range order {
		c := grouped[key]
		sort.SliceStable(c.Messages, func(i, j int) bool { return c.Messages[i].At.Before(c.Messages[j].At) })
		deduped := c.Messages[:0]
		for i, m := range c.Messages {
			if i > 0 {
				p := c.Messages[i-1]
				if p.At.Equal(m.At) && p.Author == m.Author && p.Text == m.Text {
					continue
				}
			}
			deduped = append(deduped, m)
		}
		c.Messages = deduped
		export.Conversations = append(export.Conversations, *c)
	}

	// The owner takes part in every conversation; the name in Profile.csv decides when given.
	type seen struct {
		n int
		p ChatPerson
	}
	counts := map[string]*seen{}
	var ids []string
	for _, c := range export.Conversations {
		for _, p := range c.Participants {
			id := p.Handle
			if id == "" {
				id = p.Name
			}
			if counts[id] == nil {
				counts[id] = &seen{p: p}
				ids = append(ids, id)
			}
			counts[id].n++
		}
	}
	sort.Strings(ids)
	var best *seen
	if profileName != "" {
		for _, id := range ids {
			if s := counts[id]; s.p.Name == profileName && (best == nil || s.n > best.n) {
				best = s
			}
		}
	}
	if best == nil {
		var most *seen
		ties := 0
		for _, id := range ids {
			switch s := counts[id]; {
			case most == nil || s.n > most.n:
				most, ties = s, 1
			case s.n == most.n:
				ties++
			}
		}
		// Only certain when the owner is in more conversations than anyone else.
		if most != nil && ties == 1 && most.n > 1 {
			best = most
		}
	}
	if best != nil {
		me := best.p
		export.Me = &me
	}
	return export, nil
}
