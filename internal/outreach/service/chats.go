// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
)

// Imports one-to-one conversations from WhatsApp chat exports and LinkedIn data archives. The
// person downloads the export; nothing signs in to their accounts.
//
// Messages are written as day transcripts, chats/<channel>/<conversation>/<yyyy>/<mm>/<dd>.md,
// one block per message keyed by a hash, so importing the same or a longer export again only
// adds what is new. The timeline gets one row per person, day and direction (not per message),
// and an import writes the interactions and the contacts tables once each.

type chatKind string

func parseChatKind(v string) (chatKind, error) {
	if v == "whatsapp" || v == "linkedin" {
		return chatKind(v), nil
	}
	return "", errors.New("Choose a WhatsApp chat export or a LinkedIn data archive.")
}

func (k chatKind) label() string {
	if k == "whatsapp" {
		return "WhatsApp"
	}
	return "LinkedIn"
}

// plannedChat is a one-to-one conversation ready to import: its partner and each message with
// whether it went out.
type plannedChat struct {
	key, title string
	partner    ChatPerson
	messages   []ChatMessage
	outgoing   []bool
}

type chatPlan struct {
	conversations []plannedChat
	groups, spam  int // group conversations and spam, which aren't imported
	// meChoices are the candidates for "which one is you" when the owner isn't certain.
	meChoices    []map[string]any
	me           *string
	dateOrder    DateOrder
	orderCertain bool
}

func shortHash(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:4])
}

func sameName(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	return a != "" && strings.EqualFold(a, b)
}

// samePhone compares numbers saved with or without the country code or a national 0: their
// last nine digits (at least eight).
func samePhone(a, b string) bool {
	a, b = PhoneDigits(a), PhoneDigits(b)
	if a == "" || b == "" {
		return false
	}
	n := min(len(a), len(b), 9)
	return n >= 8 && a[len(a)-n:] == b[len(b)-n:]
}

func planChats(path string, kind chatKind, me string, order DateOrder) (chatPlan, error) {
	if kind == "whatsapp" {
		return planWhatsApp(path, me, order)
	}
	return planLinkedIn(path, me)
}

func planWhatsApp(path, me string, order DateOrder) (chatPlan, error) {
	export, err := ReadWhatsApp(path, order)
	if err != nil {
		return chatPlan{}, err
	}
	plan := chatPlan{dateOrder: export.Order, orderCertain: export.OrderCertain}
	var authors []string
	for _, a := range export.Authors {
		authors = append(authors, a.Name)
		plan.meChoices = append(plan.meChoices, map[string]any{"id": a.Name, "name": a.Name, "messages": a.Messages})
	}
	if len(authors) > 2 {
		plan.groups = 1
		return plan, nil
	}
	title := export.Title
	isTitle := func(a string) bool { return title != "" && (sameName(a, title) || samePhone(a, title)) }
	// The owner: chosen, or the author who isn't the partner the file name names.
	var owner *string
	switch {
	case me != "":
		if !slices.Contains(authors, me) {
			return chatPlan{}, errors.New("Choose which of the chat's authors is you.")
		}
		owner = &me
	case len(authors) == 2 && isTitle(authors[0]) && !isTitle(authors[1]):
		owner = &authors[1]
	case len(authors) == 2 && isTitle(authors[1]) && !isTitle(authors[0]):
		owner = &authors[0]
	case len(authors) == 1 && title != "" && !isTitle(authors[0]):
		owner = &authors[0]
	case len(authors) == 1 && isTitle(authors[0]):
		owner = ptr("")
	}
	if owner == nil {
		return plan, nil
	}
	partner := title
	for _, a := range authors {
		if a != *owner {
			partner = a
			break
		}
	}
	if partner == "" {
		return chatPlan{}, errors.New("Only your own messages are in this chat, and the file name doesn't say who it was with. Rename the file to “WhatsApp Chat with <name>.txt”.")
	}
	c := plannedChat{key: WhatsAppKey(partner), title: partner, partner: ChatPerson{Name: partner, Handle: PhoneDigits(partner)}, messages: export.Messages}
	for _, m := range export.Messages {
		c.outgoing = append(c.outgoing, *owner != "" && m.Author == *owner)
	}
	plan.conversations = []plannedChat{c}
	plan.me = owner
	return plan, nil
}

func planLinkedIn(path, me string) (chatPlan, error) {
	export, err := ReadLinkedIn(path)
	if err != nil {
		return chatPlan{}, err
	}
	type count struct {
		n int
		p ChatPerson
	}
	counts := map[string]*count{}
	for _, c := range export.Conversations {
		for _, p := range c.Participants {
			id := p.Handle
			if id == "" {
				id = p.Name
			}
			if counts[id] == nil {
				counts[id] = &count{p: p}
			}
			counts[id].n++
		}
	}
	ids := make([]string, 0, len(counts))
	for id := range counts {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := counts[ids[i]], counts[ids[j]]
		return a.n > b.n || a.n == b.n && a.p.Name < b.p.Name
	})
	plan := chatPlan{spam: export.Spam, orderCertain: true}
	for _, id := range ids[:min(len(ids), 8)] {
		plan.meChoices = append(plan.meChoices, map[string]any{"id": id, "name": counts[id].p.Name, "conversations": counts[id].n})
	}
	owner := export.Me
	if me != "" {
		c, ok := counts[me]
		if !ok {
			return chatPlan{}, errors.New("Choose which participant is you.")
		}
		owner = &c.p
	}
	if owner == nil {
		return plan, nil
	}
	isOwner := func(p ChatPerson) bool {
		if owner.Handle == "" || p.Handle == "" {
			return sameName(p.Name, owner.Name)
		}
		return p.Handle == owner.Handle
	}
	for _, c := range export.Conversations {
		var others []ChatPerson
		for _, p := range c.Participants {
			if !isOwner(p) {
				others = append(others, p)
			}
		}
		if len(others) != 1 {
			if len(others) > 1 {
				plan.groups++
			}
			continue
		}
		partner := others[0]
		if known, ok := export.Connections[partner.Handle]; ok {
			partner.Email, partner.Affiliation = known.Email, known.Affiliation
			if partner.Name == "" {
				partner.Name = known.Name
			}
		}
		p := plannedChat{key: c.Key, title: c.Title, partner: partner, messages: c.Messages}
		if p.title == "" {
			p.title = partner.Name
		}
		for _, m := range c.Messages {
			if m.AuthorURL == "" || owner.Handle == "" {
				p.outgoing = append(p.outgoing, sameName(m.Author, owner.Name))
			} else {
				p.outgoing = append(p.outgoing, m.AuthorURL == owner.Handle)
			}
		}
		plan.conversations = append(plan.conversations, p)
	}
	id := owner.Handle
	if id == "" {
		id = owner.Name
	}
	plan.me = &id
	return plan, nil
}

// findChatContact is the contact a conversation partner belongs to, and what matched: the
// channel, then the email, then the name.
func findChatContact(kind chatKind, partner ChatPerson, contacts, channels []Row) (string, string) {
	for _, r := range channels {
		if kind == "whatsapp" && r.Text("Kind") == "whatsapp" && samePhone(r.Text("Value"), partner.Name) ||
			kind == "linkedin" && r.Text("Kind") == "linkedin" && partner.Handle != "" && NormalizeLinkedIn(r.Text("Value")) == partner.Handle {
			return r.Text("Contact"), string(kind)
		}
	}
	if email := strings.ToLower(strings.TrimSpace(partner.Email)); email != "" {
		for _, r := range contacts {
			if strings.EqualFold(r.Text("Email"), email) {
				return r.Text("Slug"), "email"
			}
		}
		for _, r := range channels {
			if r.Text("Kind") == "email" && strings.EqualFold(r.Text("Value"), email) {
				return r.Text("Contact"), "email"
			}
		}
	}
	for _, r := range contacts {
		if sameName(r.Text("Name"), partner.Name) || sameName(r.Text("Native name"), partner.Name) {
			return r.Text("Slug"), "name"
		}
	}
	return "", ""
}

// chatBlock is one message of a day transcript, as stored.
type chatBlock struct {
	at       string
	outgoing bool
	text     string
	body     string
}

const blockMark = "<!-- m:"

func renderChat(m ChatMessage, outgoing bool) chatBlock {
	author := m.Author
	if outgoing {
		author = "Me"
	}
	// A message must not be able to start another block or close the marker.
	text := strings.NewReplacer("<!--", "&lt;!--", "-->", "--&gt;").Replace(m.Text)
	shown := strings.TrimRight(text, " \t\r\n")
	if strings.TrimSpace(text) == "" {
		shown = "…"
	}
	return chatBlock{at: m.At.UTC().Format("2006-01-02T15:04:05Z"), outgoing: outgoing, text: m.Text,
		body: fmt.Sprintf("**%s · %s**\n\n%s\n", m.At.Local().Format("15:04"), author, shown)}
}

// existingBlocks are the blocks a day transcript has, by key.
func existingBlocks(text string) map[string]chatBlock {
	out := map[string]chatBlock{}
	parts := strings.Split(text, blockMark)
	for _, part := range parts[1:] {
		head, rest, ok := strings.Cut(part, "-->")
		if !ok {
			continue
		}
		fields := strings.Fields(head)
		if len(fields) < 3 {
			continue
		}
		body := strings.TrimRight(strings.TrimLeft(rest, "\n"), " \t\r\n") + "\n"
		_, text, _ := strings.Cut(body, "\n\n")
		out[fields[0]] = chatBlock{at: fields[1], outgoing: fields[2] == "out", text: strings.TrimSpace(text), body: body}
	}
	return out
}

func snippet(text string) string {
	line := "…"
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = l
			break
		}
	}
	if utf8.RuneCountInString(line) > 70 {
		return string([]rune(line)[:70]) + "…"
	}
	return line
}

// PreviewChats says what an export holds and how its conversations would be filed, without
// writing anything.
func (s *Service) PreviewChats(ctx context.Context, in Args) (map[string]any, error) {
	kind, err := parseChatKind(in.Opt("kind"))
	if err != nil {
		return nil, err
	}
	path, err := in.Str("path")
	if err != nil {
		return nil, err
	}
	plan, err := planChats(path, kind, in.Opt("me"), parseDateOrder(in.Opt("date_order")))
	if err != nil {
		return nil, err
	}
	contacts, err := s.Rows(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	channels, err := s.Rows(ctx, "channels")
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, r := range contacts {
		names[r.Text("Slug")] = r.Text("Name")
	}
	conversations := []map[string]any{}
	for _, c := range plan.conversations {
		out := 0
		var first, last time.Time
		for i, m := range c.messages {
			if c.outgoing[i] {
				out++
			}
			if first.IsZero() || m.At.Before(first) {
				first = m.At
			}
			if m.At.After(last) {
				last = m.At
			}
		}
		var match any
		if slug, by := findChatContact(kind, c.partner, contacts, channels); slug != "" {
			match = map[string]any{"slug": slug, "name": names[slug], "by": by}
		}
		conversations = append(conversations, map[string]any{"key": c.key, "title": c.title,
			"partner":  map[string]any{"name": c.partner.Name, "handle": c.partner.Handle, "email": c.partner.Email, "affiliation": c.partner.Affiliation},
			"messages": len(c.messages), "outgoing": out, "incoming": len(c.messages) - out,
			"first": first.Format(time.RFC3339), "last": last.Format(time.RFC3339), "match": match})
	}
	var order any
	if plan.dateOrder != "" {
		order = plan.dateOrder
	}
	meChoices := plan.meChoices
	if meChoices == nil {
		meChoices = []map[string]any{}
	}
	return map[string]any{"kind": kind, "file": filepath.Base(path), "me": plan.me, "meChoices": meChoices, "dateOrder": order,
		"dateOrderCertain": plan.orderCertain, "groups": plan.groups, "spam": plan.spam, "conversations": conversations}, nil
}

// dayRow is a timeline row for one person, day and direction.
type dayRow struct {
	slug, messageID, at, title, file string
	outgoing                         bool
}

// ImportChats imports the conversations `assign` maps to a contact's slug or "new"; the others
// are skipped.
func (s *Service) ImportChats(ctx context.Context, in Args) (map[string]any, error) {
	kind, err := parseChatKind(in.Opt("kind"))
	if err != nil {
		return nil, err
	}
	path, err := in.Str("path")
	if err != nil {
		return nil, err
	}
	plan, err := planChats(path, kind, in.Opt("me"), parseDateOrder(in.Opt("date_order")))
	if err != nil {
		return nil, err
	}
	if plan.me == nil {
		return nil, errors.New("Choose which participant is you.")
	}
	assign := in.Obj("assign")
	// New contacts go in this project, when given.
	campaign := in.Opt("campaign")
	if campaign != "" {
		if campaign, err = core.ProjectName(campaign); err != nil {
			return nil, err
		}
	}
	source := "Import: " + kind.label() + map[chatKind]string{"whatsapp": " chat", "linkedin": " data"}[kind]

	// Contacts and channels first, planned against one read of each table and written in one
	// run each.
	type target struct {
		chat plannedChat
		slug string
	}
	var targets []target
	created := 0
	s.mu.Lock()
	batch, err := s.newContactBatch(ctx)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	batch.campaign = campaign
	rows := batch.contacts()
	for _, c := range plan.conversations {
		slug, _ := assign[c.key].(string)
		switch {
		case slug == "":
			continue
		case slug == "new":
			name := c.partner.Name
			if name == "" {
				name = c.title
			}
			values := map[string]any{"Name": name}
			if c.partner.Affiliation != "" {
				values["Affiliation"] = c.partner.Affiliation
			}
			if slug, err = batch.create(values); err != nil {
				s.mu.Unlock()
				return nil, err
			}
			created++
		case !slices.ContainsFunc(rows, func(r Row) bool { return r.Text("Slug") == slug }):
			s.mu.Unlock()
			return nil, fmt.Errorf("Contact not found: %s", slug)
		}
		if c.partner.Handle != "" {
			value := c.partner.Name
			if kind == "linkedin" {
				value = "https://www." + c.partner.Handle
			}
			if _, err := batch.addChannel(slug, string(kind), value, source, false); err != nil {
				s.mu.Unlock()
				return nil, err
			}
		}
		if kind == "linkedin" && strings.Contains(c.partner.Email, "@") {
			if _, err := batch.addChannel(slug, "email", c.partner.Email, "LinkedIn connections", false); err != nil {
				s.mu.Unlock()
				return nil, err
			}
		}
		targets = append(targets, target{c, slug})
	}
	err = batch.flush()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	// Day transcripts, merged with what earlier imports wrote.
	var days []dayRow
	total, added, files := 0, 0, 0
	for _, t := range targets {
		c := t.chat
		name := strings.TrimRight(string([]rune(Slugify(c.title))[:min(utf8.RuneCountInString(Slugify(c.title)), 40)]), "-")
		folder := fmt.Sprintf("chats/%s/%s-%s", kind, name, shortHash(c.key))
		byDay := map[string][]int{}
		var dates []string
		for i, m := range c.messages {
			date := m.At.Local().Format("2006-01-02")
			if byDay[date] == nil {
				dates = append(dates, date)
			}
			byDay[date] = append(byDay[date], i)
		}
		sort.Strings(dates)
		for _, date := range dates {
			file := folder + "/" + strings.ReplaceAll(date, "-", "/") + ".md"
			stamp, err := s.Workspace.Stamp(file)
			if err != nil {
				return nil, err
			}
			old := ""
			if stamp != nil {
				b, _, err := s.Workspace.Read(file)
				if err != nil {
					return nil, err
				}
				old = string(b)
			}
			blocks := existingBlocks(old)
			for _, i := range byDay[date] {
				total++
				if key := c.messages[i].Key(); blocks[key].body == "" {
					added++
					blocks[key] = renderChat(c.messages[i], c.outgoing[i])
				}
			}
			keys := make([]string, 0, len(blocks))
			for k := range blocks {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool {
				a, b := blocks[keys[i]], blocks[keys[j]]
				return a.at < b.at || a.at == b.at && keys[i] < keys[j]
			})
			var body strings.Builder
			fmt.Fprintf(&body, "# %s · %s · %s\n", kind.label(), c.title, date)
			for _, k := range keys {
				b := blocks[k]
				fmt.Fprintf(&body, "\n%s%s %s %s -->\n%s", blockMark, k, b.at, map[bool]string{true: "out", false: "in"}[b.outgoing], b.body)
			}
			text := Frontmatter(map[string]any{"contact_id": t.slug, "channel": string(kind), "conversation": c.title, "date": date}, body.String())
			if text != old {
				if _, err := s.Workspace.Write(file, []byte(text), stamp); err != nil {
					return nil, fmt.Errorf("Couldn't write %s: %w", file, err)
				}
				files++
			}
			for _, outgoing := range []bool{false, true} {
				var side []chatBlock
				for _, k := range keys {
					if blocks[k].outgoing == outgoing {
						side = append(side, blocks[k])
					}
				}
				if len(side) == 0 {
					continue
				}
				last := side[len(side)-1]
				title := kind.label() + ": " + snippet(last.text)
				if len(side) > 1 {
					title += fmt.Sprintf(" (+%d more)", len(side)-1)
				}
				at := last.at
				if t, err := time.Parse(time.RFC3339, last.at); err == nil {
					at = t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
				}
				days = append(days, dayRow{slug: t.slug, messageID: fmt.Sprintf("chat:%s:%s:%s:%s", kind, shortHash(c.key), date, map[bool]string{true: "out", false: "in"}[outgoing]),
					at: at, outgoing: outgoing, title: title, file: file})
			}
		}
	}

	// One batch for the timeline and one for the contacts.
	s.mu.Lock()
	defer s.mu.Unlock()
	interactions, err := s.Rows(ctx, "interactions")
	if err != nil {
		return nil, err
	}
	existing := map[string]Row{}
	for _, r := range interactions {
		if strings.HasPrefix(r.Text("Message-ID"), "chat:") {
			existing[r.Text("Message-ID")] = r
		}
	}
	var writes []Row
	for _, d := range days {
		values := map[string]any{"Contact": d.slug, "Channel": string(kind), "Kind": "message", "Direction": map[bool]string{true: "out", false: "in"}[d.outgoing],
			"Title": d.title, "File": d.file, "Message-ID": d.messageID, "At": d.at}
		row, ok := existing[d.messageID]
		if ok && row.Text("Contact") == d.slug && row.Text("Title") == d.title && row.Text("File") == d.file && row.Text("At") == d.at {
			continue
		}
		writes = append(writes, Row{ID: row.ID, Values: values})
	}
	if err := s.WriteRows(ctx, "interactions", writes, "system:chatimport"); err != nil {
		return nil, err
	}
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	latest := map[string][2]string{} // slug → last reply, last contacted
	for _, d := range days {
		l := latest[d.slug]
		i := 0
		if d.outgoing {
			i = 1
		}
		if l[i] < d.at {
			l[i] = d.at
		}
		latest[d.slug] = l
	}
	if rows, err = s.Rows(ctx, "contacts"); err != nil {
		return nil, err
	}
	var updates []Row
	for _, r := range rows {
		l, ok := latest[r.Text("Slug")]
		if !ok {
			continue
		}
		values := map[string]any{}
		reply, contacted := r.Text("Last reply"), r.Text("Last contacted")
		if l[0] > reply {
			values["Last reply"], reply = l[0], l[0]
		}
		if l[1] > contacted {
			values["Last contacted"], contacted = l[1], l[1]
		}
		if len(values) == 0 {
			continue
		}
		// The stage follows whoever wrote last, except for closed and do-not-contact people.
		role, _ := config.RoleOf(r.Text("Stage"))
		if role != core.RoleClosed && role != core.RoleSuppressed {
			next := core.RoleWaiting
			if reply > contacted {
				next = core.RoleActive
			}
			if role != next {
				values["Stage"] = config.First(next)
			}
		}
		updates = append(updates, Row{ID: r.ID, Values: values})
	}
	if err := s.WriteRows(ctx, "contacts", updates, "system:chatimport"); err != nil {
		return nil, err
	}
	return map[string]any{"conversations": len(targets), "messages": total, "added": added, "files": files, "timeline": len(writes),
		"created": created, "contactsUpdated": len(updates), "skipped": len(plan.conversations) - len(targets)}, nil
}
