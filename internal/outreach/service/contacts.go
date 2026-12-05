// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
)

// Row is a record keyed by field title.
type Row struct {
	ID     int64          `json:"id"`
	Values map[string]any `json:"values"`
}

func (r Row) Text(key string) string {
	s, _ := r.Values[key].(string)
	return s
}

// Table answers one table of contacts.ktable by name or title.
func (s *Service) Table(ctx context.Context, name string) (tableInfo, error) {
	out, err := s.Docs.Execute(ctx, core.ContactsFile, "table.tables.list", nil, "system:contacts")
	if err != nil {
		return tableInfo{}, err
	}
	var list wrapped[struct {
		Items []tableInfo `json:"items"`
	}]
	if err := json.Unmarshal(out, &list); err != nil {
		return tableInfo{}, fmt.Errorf("table.tables.list: %w", err)
	}
	for _, t := range list.Result.Items {
		if t.Name == name || t.Title == name {
			return t, nil
		}
	}
	return tableInfo{}, fmt.Errorf("Table not found: %s", name)
}

// Rows answers every record of a table, its values keyed by field title.
func (s *Service) Rows(ctx context.Context, name string) ([]Row, error) {
	table, err := s.Table(ctx, name)
	if err != nil {
		return nil, err
	}
	rows := []Row{}
	for offset := 0; ; {
		out, err := s.Docs.Execute(ctx, core.ContactsFile, "table.records.list", map[string]any{"tableId": table.ID, "limit": 500, "offset": offset}, "system:contacts")
		if err != nil {
			return nil, err
		}
		var page wrapped[struct {
			Total int `json:"total"`
			Items []struct {
				ID     int64                      `json:"id"`
				Values map[string]json.RawMessage `json:"values"`
			} `json:"items"`
		}]
		if err := json.Unmarshal(out, &page); err != nil {
			return nil, fmt.Errorf("table.records.list: %w", err)
		}
		for _, item := range page.Result.Items {
			values := map[string]any{}
			for _, f := range table.Fields {
				var v any
				if raw, ok := item.Values[f.Name]; ok {
					json.Unmarshal(raw, &v)
				}
				values[f.Title] = v
			}
			rows = append(rows, Row{ID: item.ID, Values: values})
		}
		offset += len(page.Result.Items)
		if len(page.Result.Items) == 0 || offset >= page.Result.Total {
			return rows, nil
		}
	}
}

// WriteRows creates (id 0) or updates records of a table in one run, values keyed by title.
func (s *Service) WriteRows(ctx context.Context, name string, rows []Row, origin string) error {
	_, err := s.writeRows(ctx, name, rows, origin)
	return err
}

// writeRows is WriteRows answering each row's record id.
func (s *Service) writeRows(ctx context.Context, name string, rows []Row, origin string) ([]int64, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	table, err := s.Table(ctx, name)
	if err != nil {
		return nil, err
	}
	steps := make([]kitpool.Step, 0, len(rows))
	for _, r := range rows {
		values := map[string]any{}
		for title, v := range r.Values {
			key := ""
			for _, f := range table.Fields {
				if f.Title == title {
					key = f.Name
				}
			}
			if key == "" {
				return nil, fmt.Errorf("Unknown field: %s", title)
			}
			values[key] = v
		}
		if r.ID == 0 {
			steps = append(steps, kitpool.Step{Command: "table.records.create", Params: map[string]any{"tableId": table.ID, "values": values}})
		} else {
			steps = append(steps, kitpool.Step{Command: "table.records.update", Params: map[string]any{"tableId": table.ID, "recordId": r.ID, "values": values}})
		}
	}
	results, err := s.Docs.Run(ctx, core.ContactsFile, steps, origin)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(results))
	for i, raw := range results {
		var record wrapped[struct {
			ID int64 `json:"id"`
		}]
		json.Unmarshal(raw, &record)
		if ids[i] = record.Result.ID; ids[i] == 0 {
			ids[i] = rows[i].ID
		}
	}
	return ids, nil
}

// ContactFields describes the contacts table's fields for the page's forms: title, type, select
// choices, and whether the app maintains the field itself.
func (s *Service) ContactFields(ctx context.Context) ([]map[string]any, error) {
	table, err := s.Table(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	system := map[string]bool{"Slug": true, "Last contacted": true, "Last reply": true, "AI summary": true, "Stage": true, "Follow up": true, "Keep in touch": true}
	fields := make([]map[string]any, 0, len(table.Fields))
	for _, f := range table.Fields {
		var options struct {
			Choices []json.RawMessage `json:"choices"`
		}
		json.Unmarshal(f.Options, &options)
		choices := []string{}
		for _, c := range options.Choices {
			var name string
			if json.Unmarshal(c, &name) != nil {
				var named struct {
					Name string `json:"name"`
				}
				json.Unmarshal(c, &named)
				name = named.Name
			}
			choices = append(choices, name)
		}
		fields = append(fields, map[string]any{"title": f.Title, "type": f.Type, "choices": choices, "system": system[f.Title]})
	}
	return fields, nil
}

// ReconcileContacts gives contacts made directly in the table a slug and a stage, and answers
// every contact.
func (s *Service) ReconcileContacts(ctx context.Context) ([]Row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.Rows(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	slugs := map[string]bool{}
	for _, r := range rows {
		if r.Text("Slug") != "" {
			slugs[r.Text("Slug")] = true
		}
	}
	var updates []Row
	for i, r := range rows {
		if r.Text("Slug") != "" {
			continue
		}
		slug := uniqueSlug(r.Text("Name"), func(s string) bool { return slugs[s] })
		slugs[slug] = true
		values := map[string]any{"Slug": slug}
		if r.Text("Stage") == "" {
			values["Stage"] = config.InitialStage()
		}
		updates = append(updates, Row{ID: r.ID, Values: values})
		for k, v := range values {
			rows[i].Values[k] = v
		}
	}
	if err := s.WriteRows(ctx, "contacts", updates, "system:contacts"); err != nil {
		return nil, err
	}
	s.enrichContactsMeta(ctx, rows)
	return rows, nil
}

type productPersonMeta struct {
	signedUpAt   string
	lastActiveAt string
	plan         string
}

func firstNonEmptyAttr(attrs map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := attrs[k]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

// mxdpMetaByExternal reads registration and product attributes from the shared SiteMoment
// mxdp_people table when available (so already-synced contacts show signup time immediately).
func (s *Service) mxdpMetaByExternal() map[string]productPersonMeta {
	out := map[string]productPersonMeta{}
	if s.DB == nil {
		return out
	}
	rows, err := s.DB.Query(`SELECT id, created_at, day, data FROM mxdp_people WHERE deleted = 0`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, day, raw string
		var createdAt int64
		if err := rows.Scan(&id, &createdAt, &day, &raw); err != nil {
			continue
		}
		m := productPersonMeta{}
		if createdAt > 0 {
			m.signedUpAt = time.Unix(createdAt, 0).UTC().Format(time.RFC3339)
		} else if day != "" {
			m.signedUpAt = day
		}
		if raw != "" {
			var d struct {
				Attributes map[string]any `json:"attributes"`
			}
			if json.Unmarshal([]byte(raw), &d) == nil && len(d.Attributes) > 0 {
				if v := firstNonEmptyAttr(d.Attributes, "signed_up_at", "created_at", "registered_at"); v != "" && m.signedUpAt == "" {
					m.signedUpAt = v
				}
				m.lastActiveAt = firstNonEmptyAttr(d.Attributes, "last_active_at", "last_seen_at", "last_login_at")
				m.plan = firstNonEmptyAttr(d.Attributes, "plan", "tier", "subscription", "billing_plan")
			}
		}
		if m.signedUpAt != "" || m.lastActiveAt != "" || m.plan != "" {
			out[id] = m
		}
	}
	return out
}

func (s *Service) enrichContactsMeta(ctx context.Context, rows []Row) {
	if len(rows) == 0 {
		return
	}
	identities, err := s.Rows(ctx, "identities")
	if err != nil {
		return
	}
	mxdp := s.mxdpMetaByExternal()
	bySlug := map[string]productPersonMeta{}
	for _, idRow := range identities {
		if idRow.Values["Deleted"] == true {
			continue
		}
		match := idRow.Text("Match")
		if match != "auto" && match != "confirmed" {
			continue
		}
		slug := idRow.Text("Contact")
		if slug == "" {
			continue
		}
		attrs := map[string]any{}
		if raw := idRow.Text("Attributes"); raw != "" {
			_ = json.Unmarshal([]byte(raw), &attrs)
		}
		cur := bySlug[slug]
		if cur.signedUpAt == "" {
			cur.signedUpAt = firstNonEmptyAttr(attrs, "signed_up_at", "created_at", "registered_at", "signed_up_day")
		}
		if cur.lastActiveAt == "" {
			cur.lastActiveAt = firstNonEmptyAttr(attrs, "last_active_at", "last_seen_at", "last_login_at")
		}
		if cur.plan == "" {
			cur.plan = firstNonEmptyAttr(attrs, "plan", "tier", "subscription", "billing_plan")
		}
		if ext := idRow.Text("External ID"); ext != "" {
			if pm, ok := mxdp[ext]; ok {
				if cur.signedUpAt == "" {
					cur.signedUpAt = pm.signedUpAt
				}
				if cur.lastActiveAt == "" {
					cur.lastActiveAt = pm.lastActiveAt
				}
				if cur.plan == "" {
					cur.plan = pm.plan
				}
			}
		}
		bySlug[slug] = cur
	}
	for i := range rows {
		slug := rows[i].Text("Slug")
		if meta, ok := bySlug[slug]; ok {
			if meta.signedUpAt != "" {
				rows[i].Values["_signedUpAt"] = meta.signedUpAt
			}
			if meta.lastActiveAt != "" {
				rows[i].Values["_lastActiveAt"] = meta.lastActiveAt
			}
			if meta.plan != "" {
				rows[i].Values["_plan"] = meta.plan
			}
		}
	}
}

// uniqueSlug is name's slug, with -2, -3, … until taken says it is free.
func uniqueSlug(name string, taken func(string) bool) string {
	if strings.TrimSpace(name) == "" {
		name = "contact"
	}
	base := Slugify(name)
	slug := base
	for n := 2; taken(slug); n++ {
		slug = fmt.Sprintf("%s-%d", base, n)
	}
	return slug
}

// Contact is the contact with slug.
func (s *Service) Contact(ctx context.Context, slug string) (Row, error) {
	rows, err := s.Rows(ctx, "contacts")
	if err != nil {
		return Row{}, err
	}
	for _, r := range rows {
		if r.Text("Slug") == slug {
			return r, nil
		}
	}
	return Row{}, fmt.Errorf("Contact not found: %s", slug)
}

// Language is the contacts.Language choice for a language name or code ("zh", "zh-CN",
// "chinese" are Chinese), or "" when it is neither choice.
func Language(value string) string {
	v := strings.ToLower(strings.TrimSpace(value))
	switch {
	case v == "chinese" || v == "zh" || strings.HasPrefix(v, "zh-") || value == "中文":
		return "Chinese"
	case v == "english" || v == "en" || strings.HasPrefix(v, "en-"):
		return "English"
	}
	return ""
}

// CreateContact adds a contact from values keyed by field title, with its slug, initial stage,
// language (English unless given) and dossier, and answers the slug.
func (s *Service) CreateContact(ctx context.Context, values map[string]any) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name, _ := values["Name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("Enter a name.")
	}
	rows, err := s.Rows(ctx, "contacts")
	if err != nil {
		return "", err
	}
	config, err := s.config()
	if err != nil {
		return "", err
	}
	slug := uniqueSlug(name, func(slug string) bool {
		return slices.ContainsFunc(rows, func(r Row) bool { return r.Text("Slug") == slug })
	})
	v := maps.Clone(values)
	v["Name"], v["Slug"] = name, slug
	if stage, _ := v["Stage"].(string); stage == "" {
		v["Stage"] = config.InitialStage()
	} else if _, ok := config.RoleOf(stage); !ok {
		return "", fmt.Errorf("Stage must be one of: %s", strings.Join(config.Labels(), ", "))
	}
	language, _ := v["Language"].(string)
	if l := Language(language); l != "" {
		v["Language"] = l
	} else if language == "" {
		v["Language"] = "English"
	}
	if err := s.ensureCampaigns(ctx, v); err != nil {
		return "", err
	}
	if err := s.WriteRows(ctx, "contacts", []Row{{Values: v}}, "system:contacts"); err != nil {
		return "", err
	}
	text := func(k string) string { t, _ := v[k].(string); return t }
	return slug, s.EnsureDossier(slug, name, text("Affiliation"), text("Hook"), text("Campaign"))
}

// agentFields are the contact fields the Agent may change.
var agentFields = []string{"AI summary", "Next action", "Stage"}

// UpdateContact changes a contact's fields (keyed by title). A person's new Email is also
// recorded as an email channel.
func (s *Service) UpdateContact(ctx context.Context, slug string, values map[string]any, agent bool) error {
	if err := s.updateContact(ctx, slug, values, agent); err != nil {
		return err
	}
	if email, _ := values["Email"].(string); !agent && strings.TrimSpace(email) != "" {
		_, err := s.AddChannel(ctx, slug, "email", email, "Edited by user", false)
		return err
	}
	return nil
}

func (s *Service) updateContact(ctx context.Context, slug string, values map[string]any, agent bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkUpdate(values, agent); err != nil {
		return err
	}
	row, err := s.Contact(ctx, slug)
	if err != nil {
		return err
	}
	origin := "system:contacts"
	if agent {
		origin = "system:agent"
	}
	if err := s.ensureCampaigns(ctx, values); err != nil {
		return err
	}
	return s.WriteRows(ctx, "contacts", []Row{{ID: row.ID, Values: values}}, origin)
}

// BulkUpdate changes the same fields of several contacts, with the checks of one edit, in one
// write (and a new Email in one write of channels). Nothing changes when a contact isn't found.
func (s *Service) BulkUpdate(ctx context.Context, slugs []string, values map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkUpdate(values, false); err != nil {
		return err
	}
	rows, err := s.contactsBySlug(ctx, slugs)
	if err != nil {
		return err
	}
	updates := make([]Row, len(rows))
	for i, r := range rows {
		updates[i] = Row{ID: r.ID, Values: values}
	}
	if err := s.ensureCampaigns(ctx, values); err != nil {
		return err
	}
	if err := s.WriteRows(ctx, "contacts", updates, "system:contacts"); err != nil {
		return err
	}
	email, _ := values["Email"].(string)
	if email = strings.TrimSpace(email); email == "" {
		return nil
	}
	channels, err := s.Rows(ctx, "channels")
	if err != nil {
		return err
	}
	var added []Row
	for _, slug := range slugs {
		if slices.ContainsFunc(append(channels, added...), func(r Row) bool {
			return r.Text("Contact") == slug && r.Text("Kind") == "email" && strings.EqualFold(r.Text("Value"), email)
		}) {
			continue
		}
		added = append(added, Row{Values: map[string]any{"Contact": slug, "Kind": "email", "Value": email, "Source": "Edited by user", "Verified": false}})
	}
	return s.WriteRows(ctx, "channels", added, "system:contacts")
}

// BulkFollowUp schedules (or with nil clears) the follow-up of several contacts in one write.
// Nothing changes when a contact isn't found.
func (s *Service) BulkFollowUp(ctx context.Context, slugs []string, at *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.contactsBySlug(ctx, slugs)
	if err != nil {
		return err
	}
	var value any
	if at != nil {
		value = at.Format("2006-01-02")
	}
	updates := make([]Row, len(rows))
	for i, r := range rows {
		updates[i] = Row{ID: r.ID, Values: map[string]any{"Follow up": value}}
	}
	return s.WriteRows(ctx, "contacts", updates, "system:followup")
}

// contactsBySlug answers the contact of each slug, in order, from one read of the table.
func (s *Service) contactsBySlug(ctx context.Context, slugs []string) ([]Row, error) {
	all, err := s.Rows(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	bySlug := map[string]Row{}
	for _, r := range all {
		if slug := r.Text("Slug"); slug != "" {
			if _, seen := bySlug[slug]; !seen {
				bySlug[slug] = r
			}
		}
	}
	out := make([]Row, 0, len(slugs))
	for _, slug := range slugs {
		r, ok := bySlug[slug]
		if !ok {
			return nil, fmt.Errorf("Contact not found: %s", slug)
		}
		out = append(out, r)
	}
	return out, nil
}

// checkUpdate is the checks of a contact edit: the app's Slug, the Agent's fields, a name, a
// configured stage.
func (s *Service) checkUpdate(values map[string]any, agent bool) error {
	if _, ok := values["Slug"]; ok {
		return errors.New("The Slug is managed by the app and doesn't change on rename.")
	}
	for k := range values {
		if agent && !slices.Contains(agentFields, k) {
			return errors.New("The Agent can only change the summary, next action and stage.")
		}
	}
	if name, ok := values["Name"].(string); ok && strings.TrimSpace(name) == "" {
		return errors.New("Name can't be empty.")
	}
	if stage, ok := values["Stage"].(string); ok {
		config, err := s.config()
		if err != nil {
			return err
		}
		if _, ok := config.RoleOf(stage); !ok {
			return fmt.Errorf("Stage must be one of: %s", strings.Join(config.Labels(), ", "))
		}
	}
	return nil
}

// AddChannel records a way to reach a contact, and answers false when the contact has it
// already.
func (s *Service) AddChannel(ctx context.Context, slug, kind, value, source string, verified bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.Contact(ctx, slug); err != nil {
		return false, err
	}
	value = strings.TrimSpace(value)
	if value == "" || strings.TrimSpace(source) == "" {
		return false, errors.New("Channel value and source can't be empty.")
	}
	if !slices.Contains(ChannelKinds, kind) {
		return false, errors.New("Invalid channel.")
	}
	rows, err := s.Rows(ctx, "channels")
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		if r.Text("Contact") == slug && r.Text("Kind") == kind && strings.EqualFold(r.Text("Value"), value) {
			return false, nil
		}
	}
	return true, s.WriteRows(ctx, "channels", []Row{{Values: map[string]any{"Contact": slug, "Kind": kind, "Value": value, "Source": source, "Verified": verified}}}, "system:contacts")
}

// Detail is a contact with its channels, timeline (newest first), dossier and drafts.
func (s *Service) Detail(ctx context.Context, slug string) (map[string]any, error) {
	contact, err := s.Contact(ctx, slug)
	if err != nil {
		return nil, err
	}
	of := func(table string) ([]Row, error) {
		rows, err := s.Rows(ctx, table)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(rows, func(r Row) bool { return r.Text("Contact") != slug }), nil
	}
	channels, err := of("channels")
	if err != nil {
		return nil, err
	}
	timeline, err := of("interactions")
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(timeline, func(a, b Row) int { return strings.Compare(b.Text("At"), a.Text("At")) })
	if err := s.EnsureDossier(slug, contact.Text("Name"), contact.Text("Affiliation"), contact.Text("Hook"), contact.Text("Campaign")); err != nil {
		return nil, err
	}
	path := "people/" + slug + ".md"
	dossier, err := s.ReadNote(ctx, path)
	if err != nil {
		return nil, err
	}
	drafts, err := s.Drafts(ctx, slug)
	if err != nil {
		return nil, err
	}
	return map[string]any{"contact": contact, "channels": channels, "timeline": timeline, "dossier": dossier, "dossierPath": path, "drafts": drafts}, nil
}

// Interaction is one entry of a contact's timeline.
type Interaction struct {
	Slug, Channel, Kind, Direction, Title, File, MessageID, At string
}

// AddInteraction records an entry of a contact's timeline (once per Message-ID). A message in
// or out also moves the contact's Last reply or Last contacted, and its stage, forward.
func (s *Service) AddInteraction(ctx context.Context, i Interaction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i.MessageID != "" {
		rows, err := s.Rows(ctx, "interactions")
		if err != nil {
			return err
		}
		if slices.ContainsFunc(rows, func(r Row) bool { return r.Text("Contact") == i.Slug && r.Text("Message-ID") == i.MessageID }) {
			return nil
		}
	}
	if err := s.WriteRows(ctx, "interactions", []Row{{Values: map[string]any{
		"Contact": i.Slug, "Channel": i.Channel, "Kind": i.Kind, "Direction": i.Direction, "Title": i.Title, "File": i.File, "Message-ID": i.MessageID, "At": i.At,
	}}}, "system:timeline"); err != nil {
		return err
	}
	if i.Direction != "in" && i.Direction != "out" {
		return nil
	}
	row, err := s.Contact(ctx, i.Slug)
	if err != nil {
		return err
	}
	key, role := "Last contacted", core.RoleWaiting
	if i.Direction == "in" {
		key, role = "Last reply", core.RoleActive
	}
	if row.Text(key) != "" && row.Text(key) >= i.At {
		return nil
	}
	config, err := s.config()
	if err != nil {
		return err
	}
	return s.WriteRows(ctx, "contacts", []Row{{ID: row.ID, Values: map[string]any{key: i.At, "Stage": config.First(role)}}}, "system:timeline")
}

// KnownAddresses are the email addresses known for a contact: its Email field, its email
// channels and the emails of its matched source identities, lower-cased, each once.
func (s *Service) KnownAddresses(ctx context.Context, slug string) ([]string, error) {
	contact, err := s.Contact(ctx, slug)
	if err != nil {
		return nil, err
	}
	out := []string{}
	add := func(email string) {
		email = strings.ToLower(strings.TrimSpace(email))
		if strings.Contains(email, "@") && !slices.Contains(out, email) {
			out = append(out, email)
		}
	}
	add(contact.Text("Email"))
	channels, err := s.Rows(ctx, "channels")
	if err != nil {
		return nil, err
	}
	for _, r := range channels {
		if r.Text("Contact") == slug && r.Text("Kind") == "email" {
			add(r.Text("Value"))
		}
	}
	identities, err := s.Rows(ctx, "identities")
	if err != nil {
		return nil, err
	}
	for _, r := range identities {
		if r.Text("Contact") != slug || r.Text("Match") != "auto" && r.Text("Match") != "confirmed" || r.Values["Deleted"] == true {
			continue
		}
		var attrs struct {
			Emails [][]any `json:"_emails"`
		}
		json.Unmarshal([]byte(r.Text("Attributes")), &attrs)
		for _, pair := range attrs.Emails {
			if len(pair) > 0 {
				if email, ok := pair[0].(string); ok {
					add(email)
				}
			}
		}
	}
	return out, nil
}

// RecipientGuard refuses an email to an address not known for the contact, so a typo or an
// invented address (an Agent's draft, say) is caught before sending.
func (s *Service) RecipientGuard(ctx context.Context, slug, to string) error {
	address := to
	if _, rest, ok := strings.Cut(to, "<"); ok {
		if a, _, ok := strings.Cut(rest, ">"); ok {
			address = a
		}
	}
	address = strings.ToLower(strings.TrimSpace(address))
	known, err := s.KnownAddresses(ctx, slug)
	if err != nil {
		return err
	}
	if slices.Contains(known, address) {
		return nil
	}
	if len(known) == 0 {
		return fmt.Errorf("This contact has no known email yet, so %s can't be confirmed as theirs. Add an email to the profile or channels first, or confirm before sending.", address)
	}
	return fmt.Errorf("Recipient %s is not a known email for this contact (%s). Use a known email, or confirm before sending.", address, strings.Join(known, ", "))
}

// fieldTypes are the types a person may give a profile field they add.
var fieldTypes = []string{"text", "long_text", "number", "url", "date", "checkbox", "single_select", "multi_select"}

// AddContactField adds a profile field to every contact (a column of the contacts table).
func (s *Service) AddContactField(ctx context.Context, title, kind string, choices []string) (map[string]any, error) {
	title = strings.TrimSpace(title)
	if title == "" || len([]rune(title)) > 40 {
		return nil, errors.New("Field name can't be empty and must be at most 40 characters.")
	}
	if !slices.Contains(fieldTypes, kind) {
		return nil, errors.New("Unsupported field type.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	table, err := s.Table(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(table.Fields, func(f fieldInfo) bool { return strings.EqualFold(f.Title, title) }) {
		return nil, fmt.Errorf("A field named “%s” already exists.", title)
	}
	params := map[string]any{"tableId": table.ID, "title": title, "type": kind}
	if name := FieldName(title); name != "" {
		unique := name
		for n := 2; slices.ContainsFunc(table.Fields, func(f fieldInfo) bool { return f.Name == unique }); n++ {
			unique = fmt.Sprintf("%s_%d", name, n)
		}
		params["name"] = unique
	}
	if strings.HasSuffix(kind, "select") {
		params["options"] = map[string]any{"choices": choices}
	}
	if _, err := s.Docs.Execute(ctx, core.ContactsFile, "table.fields.create", params, "system:contacts"); err != nil {
		return nil, err
	}
	return map[string]any{"title": title}, nil
}

// AddFieldChoice adds an option to a select field so a new value can be stored.
func (s *Service) AddFieldChoice(ctx context.Context, title, choice string) (map[string]any, error) {
	choice = strings.TrimSpace(choice)
	if choice == "" {
		return nil, errors.New("Options can't be empty.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureChoices(ctx, title, []string{choice}); err != nil {
		return nil, err
	}
	return map[string]any{"choice": choice}, nil
}

// ensureChoices adds the choices a select field of the contacts table doesn't have yet, in one
// write through the open editor when there is one (Docs). The caller holds s.mu.
func (s *Service) ensureChoices(ctx context.Context, title string, choices []string) error {
	table, err := s.Table(ctx, "contacts")
	if err != nil {
		return err
	}
	i := slices.IndexFunc(table.Fields, func(f fieldInfo) bool { return f.Title == title })
	if i < 0 {
		return fmt.Errorf("Unknown field: %s", title)
	}
	field := table.Fields[i]
	if !strings.HasSuffix(field.Type, "select") {
		return errors.New("Only select fields can have options.")
	}
	options := map[string]any{}
	json.Unmarshal(field.Options, &options)
	if options == nil {
		options = map[string]any{}
	}
	existing, _ := options["choices"].([]any)
	has := func(choice string) bool {
		return slices.ContainsFunc(existing, func(c any) bool {
			named, ok := c.(map[string]any)
			return c == choice || ok && named["name"] == choice
		})
	}
	named := false
	if len(existing) > 0 {
		_, named = existing[0].(map[string]any)
	}
	changed := false
	for _, choice := range choices {
		if choice == "" || has(choice) {
			continue
		}
		var added any = choice
		if named {
			added = map[string]any{"name": choice}
		}
		existing, changed = append(existing, added), true
	}
	if !changed {
		return nil
	}
	options["choices"] = existing
	_, err = s.Docs.Execute(ctx, core.ContactsFile, "table.fields.update", map[string]any{"tableId": table.ID, "fieldId": field.ID, "options": options}, "system:contacts")
	return err
}

// ensureCampaigns makes sure the Campaign select has the projects values set, so a contact can
// be put in a project the configuration names but the table doesn't offer yet. The caller holds
// s.mu.
func (s *Service) ensureCampaigns(ctx context.Context, values ...map[string]any) error {
	var names []string
	for _, v := range values {
		if name, _ := v["Campaign"].(string); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return s.ensureChoices(ctx, "Campaign", names)
}

// ContactHistory is the contact record's change history from the table kit, newest first, each
// change with the title of its field.
func (s *Service) ContactHistory(ctx context.Context, slug string) (map[string]any, error) {
	row, err := s.Contact(ctx, slug)
	if err != nil {
		return nil, err
	}
	table, err := s.Table(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	out, err := s.Docs.Execute(ctx, core.ContactsFile, "table.records.history", map[string]any{"tableId": table.ID, "recordId": row.ID, "limit": 100}, "system:contacts")
	if err != nil {
		return nil, err
	}
	var history wrapped[struct {
		Items []map[string]any `json:"items"`
	}]
	if err := json.Unmarshal(out, &history); err != nil {
		return nil, fmt.Errorf("table.records.history: %w", err)
	}
	items := history.Result.Items
	if items == nil {
		items = []map[string]any{}
	}
	for _, item := range items {
		if id, ok := item["field_id"].(float64); ok {
			for _, f := range table.Fields {
				if f.ID == int64(id) {
					item["field_title"] = f.Title
				}
			}
		}
	}
	return map[string]any{"items": items}, nil
}

// SetFollowUp schedules a contact's next follow-up on at's date, or clears it with nil.
func (s *Service) SetFollowUp(ctx context.Context, slug string, at *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, err := s.Contact(ctx, slug)
	if err != nil {
		return err
	}
	var value any
	if at != nil {
		value = at.Format("2006-01-02")
	}
	return s.WriteRows(ctx, "contacts", []Row{{ID: row.ID, Values: map[string]any{"Follow up": value}}}, "system:followup")
}

// ExportContacts writes the contacts (those in slugs, unless slugs is nil) to path as UTF-8 CSV
// with a byte order mark for spreadsheet apps, one column per field, and answers how many.
func (s *Service) ExportContacts(ctx context.Context, path string, slugs []string) (int, error) {
	table, err := s.Table(ctx, "contacts")
	if err != nil {
		return 0, err
	}
	rows, err := s.Rows(ctx, "contacts")
	if err != nil {
		return 0, err
	}
	if slugs != nil {
		rows = slices.DeleteFunc(rows, func(r Row) bool { return !slices.Contains(slugs, r.Text("Slug")) })
	}
	var b bytes.Buffer
	b.WriteString("\ufeff")
	w := csv.NewWriter(&b)
	titles := make([]string, len(table.Fields))
	for i, f := range table.Fields {
		titles[i] = f.Title
	}
	w.Write(titles)
	for _, r := range rows {
		record := make([]string, len(titles))
		for i, t := range titles {
			record[i] = cell(r.Values[t])
		}
		w.Write(record)
	}
	w.Flush()
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		return 0, fmt.Errorf("Couldn't write the file: %w", err)
	}
	return len(rows), nil
}

// cell is a value as one CSV cell: text as it is, a list joined with ", ", others as JSON.
func cell(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case []any:
		parts := make([]string, len(v))
		for i, item := range v {
			parts[i] = cell(item)
		}
		return strings.Join(parts, ", ")
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// Slugify makes a stable, readable id from a name.
func Slugify(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	parts := strings.FieldsFunc(b.String(), func(r rune) bool { return r == '-' })
	slug := strings.Join(parts, "-")
	if slug == "" {
		return "contact-" + uuid.NewString()
	}
	if r := []rune(slug); len(r) > 90 {
		slug = string(r[:90])
	}
	return slug
}
