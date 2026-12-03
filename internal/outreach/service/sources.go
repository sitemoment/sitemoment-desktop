// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp"
)

// Data sources (GCSP/1, docs/outreach/gcsp.md): connections, incremental sync into the workspace, and
// identity matching. A source's people become rows of the identities table: a verified email
// equal to a contact's links automatically, an unverified match waits for a person, everyone else
// stays unlinked until a person links them or makes a contact. Events become evidence files
// under sources/<key>/ and, for linked people, timeline entries. Tokens live in the secrets
// store.

const (
	sourcePage     = 200
	sourceMaxPages = 50 // per run, so one sync never holds the workspace long; the cursor resumes
	historyHeading = "## History"
)

// source is a connected source.
type source struct {
	id, key, name, base, header string
	manifest                    gcsp.Manifest
	interval, nextSync, created int64
}

const sourceColumns = `id, source_key, name, base_url, header, manifest, interval_minutes, next_sync_at, created_at`

func scanSource(row interface{ Scan(...any) error }) (source, error) {
	var src source
	var manifest string
	if err := row.Scan(&src.id, &src.key, &src.name, &src.base, &src.header, &manifest, &src.interval, &src.nextSync, &src.created); err != nil {
		return src, err
	}
	return src, json.Unmarshal([]byte(manifest), &src.manifest)
}

func (s *Service) source(id string) (source, error) {
	src, err := scanSource(s.DB.QueryRow(`SELECT `+sourceColumns+` FROM outreach_sources WHERE id = ? AND workspace = ?`, id, s.Workspace.Root))
	if errors.Is(err, sql.ErrNoRows) {
		return src, errors.New("Source not found. It may have been deleted.")
	}
	return src, err
}

func (s *Service) sources() ([]source, error) {
	rows, err := s.DB.Query(`SELECT `+sourceColumns+` FROM outreach_sources WHERE workspace = ? ORDER BY created_at`, s.Workspace.Root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source{}
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

func (s *Service) sourceClient(src source) (gcsp.Reader, error) {
	if IsSiteSource(src.base) {
		if s.Sites == nil {
			return nil, errors.New("This source is a SiteMoment site, which this app can't read.")
		}
		return s.Sites(src.base)
	}
	token, err := s.secret("source/" + src.id)
	if err != nil {
		return nil, err
	}
	return gcsp.NewClient(src.base, src.header, token)
}

// sourceLabels are the display names of the connected sources' attributes and event types.
func (s *Service) sourceLabels() map[string]string {
	labels := map[string]string{}
	all, _ := s.sources()
	for _, src := range all {
		for _, a := range src.manifest.Attributes {
			labels[a.Key] = src.manifest.AttributeLabel(a.Key)
		}
		for _, t := range src.manifest.EventTypes {
			labels[t.Type] = src.manifest.EventLabel(t.Type)
		}
	}
	return labels
}

// CheckSource runs the conformance checks against a source before it is connected.
func (s *Service) CheckSource(ctx context.Context, in Args) (map[string]any, error) {
	client, err := gcsp.NewClient(in.Opt("url"), in.Opt("header"), in.Opt("token"))
	if err != nil {
		return nil, err
	}
	report := gcsp.Check(ctx, client)
	return map[string]any{"passed": report.Passed(), "findings": report.Findings, "manifest": report.Manifest, "sample": report.Sample}, nil
}

// AddSource connects a source after reading its manifest and a page of people with the token.
// The connect flow runs the first sync; the schedule takes over after one interval.
func (s *Service) AddSource(ctx context.Context, in Args) (map[string]any, error) {
	header := strings.TrimSpace(in.Opt("header"))
	if header == "" {
		header = "Authorization"
	}
	client, err := gcsp.NewClient(in.Opt("url"), header, in.Opt("token"))
	if err != nil {
		return nil, err
	}
	manifest, err := client.Manifest(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := client.Page(ctx, "people", "", 1); err != nil {
		return nil, err
	}
	var existing string
	if s.DB.QueryRow(`SELECT id FROM outreach_sources WHERE workspace = ? AND source_key = ?`, s.Workspace.Root, manifest.Source.ID).Scan(&existing) == nil {
		return nil, fmt.Errorf("This workspace is already connected to source %s (%s).", manifest.Source.Name, manifest.Source.ID)
	}
	interval := int64(60)
	if v, ok := in.Int("interval"); ok {
		interval = min(max(v, 15), 24*60)
	}
	base, _ := gcsp.NormalizeBase(in.Opt("url"))
	id := uuid.NewString()
	if err := s.Mail.Secrets.Set("source/"+id, in.Opt("token")); err != nil {
		return nil, fmt.Errorf("Couldn't store the token: %w", err)
	}
	b, _ := json.Marshal(manifest)
	now := nowMillis()
	if _, err := s.DB.Exec(`INSERT INTO outreach_sources(id, workspace, source_key, name, base_url, header, secret, manifest, interval_minutes, next_sync_at, created_at)
		VALUES(?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?)`, id, s.Workspace.Root, manifest.Source.ID, manifest.Source.Name, base, header, string(b), interval, now+interval*60_000, now); err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "key": manifest.Source.ID, "name": manifest.Source.Name}, nil
}

// DeleteSource disconnects a source; what it synced stays in the workspace.
func (s *Service) DeleteSource(id string) (bool, error) {
	res, err := s.DB.Exec(`DELETE FROM outreach_sources WHERE id = ? AND workspace = ?`, id, s.Workspace.Root)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.DB.Exec(`DELETE FROM outreach_source_cursors WHERE source = ?`, id)
		s.Mail.Secrets.Delete("source/" + id)
	}
	return n > 0, nil
}

// ResetSource forgets a source's sync position: the next sync reads everything again (and
// keeps the decisions made about its people).
func (s *Service) ResetSource(id string) error {
	if _, err := s.source(id); err != nil {
		return err
	}
	_, err := s.DB.Exec(`DELETE FROM outreach_source_cursors WHERE source = ?`, id)
	return err
}

// Sources are the connected sources with their people's match counts, last run and language.
func (s *Service) Sources(ctx context.Context) ([]map[string]any, error) {
	all, err := s.sources()
	if err != nil {
		return nil, err
	}
	identities, err := s.Rows(ctx, "identities")
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, src := range all {
		count := map[string]int{}
		for _, r := range identities {
			if r.Text("Source") == src.key && r.Values["Deleted"] != true {
				count[r.Text("Match")]++
			}
		}
		item := map[string]any{"id": src.id, "key": src.key, "name": src.name, "url": src.base, "header": src.header, "manifest": src.manifest, "interval": src.interval,
			"next_sync_at": src.nextSync, "created_at": src.created, "language": nil, "language_setting": nil, "last_run": nil,
			"counts": map[string]int{"linked": count["auto"] + count["confirmed"], "pending": count["pending"], "unlinked": count["unlinked"]}}
		if l := s.sourceLanguage(src.key); l != "" {
			item["language"] = l
		}
		var setting string
		s.DB.Setting(s.languageSetting(src.key), &setting)
		if l := Language(setting); l != "" {
			item["language_setting"] = l
		}
		var run struct {
			status, error                         string
			people, events, linked, pending, skip int64
			started                               int64
			finished                              sql.NullInt64
		}
		if s.DB.QueryRow(`SELECT status, people, events, linked, pending, skipped, error, started_at, finished_at FROM outreach_source_runs WHERE source = ? ORDER BY started_at DESC LIMIT 1`, src.id).
			Scan(&run.status, &run.people, &run.events, &run.linked, &run.pending, &run.skip, &run.error, &run.started, &run.finished) == nil {
			last := map[string]any{"status": run.status, "people": run.people, "events": run.events, "linked": run.linked, "pending": run.pending, "skipped": run.skip,
				"error": run.error, "started_at": run.started, "finished_at": nil}
			if run.finished.Valid {
				last["finished_at"] = run.finished.Int64
			}
			item["last_run"] = last
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *Service) languageSetting(key string) string {
	return "source-language:" + s.Workspace.Root + ":" + key
}

// SetSourceLanguage sets the language new contacts from a source get (Chinese or English);
// anything else goes back to the source's own default.
func (s *Service) SetSourceLanguage(key, language string) (map[string]any, error) {
	var value any
	if l := Language(language); l != "" {
		value = l
	}
	if err := s.DB.SetSetting(s.languageSetting(key), value); err != nil {
		return nil, err
	}
	var out any
	if l := s.sourceLanguage(key); l != "" {
		out = l
	}
	return map[string]any{"language": out}, nil
}

func (s *Service) cursor(id, stream string) string {
	var c string
	s.DB.QueryRow(`SELECT cursor FROM outreach_source_cursors WHERE source = ? AND stream = ?`, id, stream).Scan(&c)
	return c
}

func (s *Service) saveCursor(id, stream string, cursor *string) error {
	if cursor == nil {
		_, err := s.DB.Exec(`DELETE FROM outreach_source_cursors WHERE source = ? AND stream = ?`, id, stream)
		return err
	}
	_, err := s.DB.Exec(`INSERT INTO outreach_source_cursors(source, stream, cursor) VALUES(?, ?, ?) ON CONFLICT(source, stream) DO UPDATE SET cursor = excluded.cursor`, id, stream, *cursor)
	return err
}

// sourceCounts is what a sync did.
type sourceCounts struct {
	People  int64 `json:"people"`
	Events  int64 `json:"events"`
	Linked  int64 `json:"linked"`
	Pending int64 `json:"pending"`
	Skipped int64 `json:"skipped"`
	Created int64 `json:"created"` // contacts made of a site source's people
}

func (s *Service) lock(key string) bool {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	if s.busy[key] {
		return false
	}
	s.busy[key] = true
	return true
}

func (s *Service) unlock(key string) {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	delete(s.busy, key)
}

// SyncSource pulls a source's new people and events since its saved cursors. Progress is kept
// page by page, so an interrupted run resumes where it stopped.
func (s *Service) SyncSource(ctx context.Context, id string) (sourceCounts, error) {
	var counts sourceCounts
	if !s.lock("source:" + id) {
		return counts, errors.New("This source is syncing.")
	}
	defer s.unlock("source:" + id)
	run := uuid.NewString()
	s.DB.Exec(`INSERT INTO outreach_source_runs(id, source, status, started_at) VALUES(?, ?, 'running', ?)`, run, id, nowMillis())
	err := s.syncSource(ctx, id, &counts)
	status, message := "completed", ""
	if err != nil {
		status, message = "failed", err.Error()
	}
	s.DB.Exec(`UPDATE outreach_source_runs SET status = ?, people = ?, events = ?, linked = ?, pending = ?, skipped = ?, error = ?, finished_at = ? WHERE id = ?`,
		status, counts.People, counts.Events, counts.Linked, counts.Pending, counts.Skipped, message, nowMillis(), run)
	s.DB.Exec(`UPDATE outreach_sources SET next_sync_at = ? + interval_minutes * 60000 WHERE id = ?`, nowMillis(), id)
	return counts, err
}

// identityPlan is one person's identities row, decided before the page's rows are written.
type identityPlan struct {
	externalID string
	row        int64
	values     map[string]any
	// changes are the declared attributes that changed: key, before, after.
	changes    [][3]any
	attributes map[string]any
	name       string
	fresh      bool
	// linked, when this sync links the person automatically: the contact and their emails.
	linked       string
	linkedEmails [][2]any
	purge        *purge
}

// purge is what to remove of a person the source deleted.
type purge struct {
	emails   []string
	optedOut bool
	contact  string
}

func (s *Service) syncSource(ctx context.Context, id string, counts *sourceCounts) error {
	src, err := s.source(id)
	if err != nil {
		return err
	}
	client, err := s.sourceClient(src)
	if err != nil {
		return err
	}
	// The manifest again: the attribute allow-list and labels may have changed.
	manifest, err := client.Manifest(ctx)
	if err != nil {
		return err
	}
	if manifest.Source.ID != src.key {
		return fmt.Errorf("The source ID changed from %s to %s. Remove the source and connect it again.", src.key, manifest.Source.ID)
	}
	b, _ := json.Marshal(manifest)
	if _, err := s.DB.Exec(`UPDATE outreach_sources SET manifest = ?, name = ? WHERE id = ?`, string(b), manifest.Source.Name, id); err != nil {
		return err
	}
	src.manifest, src.name = manifest, manifest.Source.Name

	all, err := s.Rows(ctx, "identities")
	if err != nil {
		return err
	}
	identities := map[string]Row{}
	for _, r := range all {
		if r.Text("Source") == src.key {
			identities[r.Text("External ID")] = r
		}
	}
	emails, err := s.emailIndex(ctx)
	if err != nil {
		return err
	}
	cursor := s.cursor(id, "people")
	for range sourceMaxPages {
		page, err := s.fetchPage(ctx, client, id, "people", cursor)
		if err != nil {
			return err
		}
		// Decide every person of the page, then write the page's identity rows in one kit run.
		var plans []identityPlan
		for _, item := range page.Items {
			person, err := gcsp.ParsePerson(item)
			if err != nil {
				counts.Skipped++
				continue
			}
			counts.People++
			if plan, ok := planPerson(src, identities, emails, person); ok {
				plans = append(plans, plan)
			}
		}
		rows := make([]Row, len(plans))
		for i, p := range plans {
			rows[i] = Row{ID: p.row, Values: p.values}
		}
		ids, err := s.writeRows(ctx, "identities", rows, "system:sources")
		if err != nil {
			return err
		}
		for i, p := range plans {
			if p.purge != nil {
				if err := s.purgeSourcePerson(ctx, src.key, p.externalID, *p.purge); err != nil {
					return err
				}
			} else if err := s.writePersonFile(src, p); err != nil {
				return err
			}
			values := map[string]any{}
			if old, ok := identities[p.externalID]; ok {
				values = old.Values
			}
			for k, v := range p.values {
				values[k] = v
			}
			identities[p.externalID] = Row{ID: ids[i], Values: values}
			if p.linked != "" {
				for _, e := range p.linkedEmails {
					email, _ := e[0].(string)
					verified, _ := e[1].(bool)
					if _, err := s.AddChannel(ctx, p.linked, "email", email, "Source: "+src.name, verified); err != nil {
						return err
					}
				}
				if _, err := s.backfill(ctx, src.key, p.externalID, p.linked); err != nil {
					return err
				}
			}
		}
		more, err := s.advance(id, "people", page, &cursor)
		if err != nil || !more {
			if err != nil {
				return err
			}
			break
		}
	}
	if IsSiteSource(src.base) {
		if err := s.autoContacts(ctx, src, identities, counts); err != nil {
			return err
		}
	}
	linked := map[string]string{}
	for ext, r := range identities {
		if r.Values["Deleted"] == true {
			continue
		}
		switch r.Text("Match") {
		case "auto", "confirmed":
			counts.Linked++
			linked[ext] = r.Text("Contact")
		case "pending":
			counts.Pending++
		}
	}
	if !manifest.Can("events") {
		return nil
	}
	// Timeline entries already there, so an updated event adds no second one.
	interactions, err := s.Rows(ctx, "interactions")
	if err != nil {
		return err
	}
	seen := map[[2]string]bool{}
	for _, r := range interactions {
		if strings.HasPrefix(r.Text("Message-ID"), "gcsp:") {
			seen[[2]string{r.Text("Contact"), r.Text("Message-ID")}] = true
		}
	}
	cursor = s.cursor(id, "events")
	for range sourceMaxPages {
		page, err := s.fetchPage(ctx, client, id, "events", cursor)
		if err != nil {
			return err
		}
		// Evidence files first, then the page's new timeline rows in one kit run.
		var timeline []Row
		for _, item := range page.Items {
			event, err := gcsp.ParseEvent(item)
			if err != nil {
				counts.Skipped++
				continue
			}
			label := manifest.EventLabel(event.Type)
			path := evidencePath(src.key, event)
			if err := s.writeEvidence(path, src, event, label); err != nil {
				return err
			}
			counts.Events++
			slug := linked[event.PersonExternalID]
			messageID := "gcsp:" + src.key + ":" + event.ExternalID
			if slug != "" && !event.Deleted && !seen[[2]string{slug, messageID}] {
				seen[[2]string{slug, messageID}] = true
				title := strings.TrimSpace(event.Title)
				if title == "" {
					title = label
				}
				timeline = append(timeline, Row{Values: map[string]any{"Contact": slug, "Channel": "other", "Kind": "intake", "Direction": "note",
					"Title": src.name + " · " + title, "File": path, "Message-ID": messageID, "At": event.OccurredAt}})
			}
		}
		if err := s.WriteRows(ctx, "interactions", timeline, "system:sources"); err != nil {
			return err
		}
		more, err := s.advance(id, "events", page, &cursor)
		if err != nil || !more {
			return err
		}
	}
	return nil
}

func (s *Service) fetchPage(ctx context.Context, client gcsp.Reader, id, stream, cursor string) (gcsp.Page, error) {
	page, err := client.Page(ctx, stream, cursor, sourcePage)
	if errors.Is(err, gcsp.ErrInvalidCursor) {
		s.saveCursor(id, stream, nil)
	}
	return page, err
}

// advance saves a page's cursor once its items are stored, and reports whether another page
// follows.
func (s *Service) advance(id, stream string, page gcsp.Page, cursor *string) (bool, error) {
	if page.NextCursor != nil {
		if err := s.saveCursor(id, stream, page.NextCursor); err != nil {
			return false, err
		}
	}
	next := ""
	if page.NextCursor != nil {
		next = *page.NextCursor
	}
	more := page.HasMore && next != *cursor
	*cursor = next
	return more, nil
}

// emailIndex maps lower-cased emails to the contacts that have them, as Email or as a channel.
func (s *Service) emailIndex(ctx context.Context) (map[string][]string, error) {
	index := map[string][]string{}
	add := func(email, slug string) {
		email = strings.ToLower(strings.TrimSpace(email))
		if email != "" && slug != "" && !slices.Contains(index[email], slug) {
			index[email] = append(index[email], slug)
		}
	}
	contacts, err := s.Rows(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	for _, r := range contacts {
		add(r.Text("Email"), r.Text("Slug"))
	}
	channels, err := s.Rows(ctx, "channels")
	if err != nil {
		return nil, err
	}
	for _, r := range channels {
		if r.Text("Kind") == "email" {
			add(r.Text("Value"), r.Text("Contact"))
		}
	}
	return index, nil
}

// planPerson decides one person's identities row and match, without writing. A person's own
// decision (confirmed, rejected) and an earlier automatic link stand.
func planPerson(src source, identities map[string]Row, emails map[string][]string, p gcsp.Person) (identityPlan, bool) {
	existing, known := identities[p.ExternalID]
	if p.Deleted {
		if !known {
			return identityPlan{}, false
		}
		var gone []string
		for _, e := range identityEmails(existing) {
			if email, ok := e[0].(string); ok {
				gone = append(gone, email)
			}
		}
		contact := ""
		if slices.Contains(linkedMatches, existing.Text("Match")) {
			contact = existing.Text("Contact")
		}
		// The source removed this person: keep only the fact that they existed here.
		return identityPlan{externalID: p.ExternalID, row: existing.ID, values: map[string]any{"Deleted": true, "Name": "", "Attributes": "{}", "Updated at": p.UpdatedAt, "Synced at": Now()},
			purge: &purge{emails: gone, optedOut: p.Reason == "opted_out", contact: contact}}, true
	}
	var personEmails [][2]any
	for _, e := range p.Emails() {
		personEmails = append(personEmails, [2]any{strings.ToLower(strings.TrimSpace(e.Value)), e.Verified})
	}
	declared := p.DeclaredAttributes(src.manifest)
	plan := identityPlan{externalID: p.ExternalID, row: existing.ID, attributes: declared, name: p.DisplayName, fresh: !known}
	if known {
		before := map[string]any{}
		json.Unmarshal([]byte(existing.Text("Attributes")), &before)
		keys := map[string]bool{}
		for k := range declared {
			keys[k] = true
		}
		for k := range before {
			if !strings.HasPrefix(k, "_") {
				keys[k] = true
			}
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			if old, now := before[k], declared[k]; fmt.Sprint(old) != fmt.Sprint(now) {
				plan.changes = append(plan.changes, [3]any{k, old, now})
			}
		}
	}
	attributes := map[string]any{}
	for k, v := range declared {
		attributes[k] = v
	}
	attributes["_emails"] = personEmails
	if locale := strings.TrimSpace(p.Locale); locale != "" {
		attributes["_locale"] = locale
	}
	previous, contact := existing.Text("Match"), existing.Text("Contact")
	state := previous
	if previous != "confirmed" && previous != "rejected" && previous != "auto" {
		var verified, matched []string
		for _, e := range personEmails {
			for _, slug := range emails[e[0].(string)] {
				if e[1] == true && !slices.Contains(verified, slug) {
					verified = append(verified, slug)
				}
				if !slices.Contains(matched, slug) {
					matched = append(matched, slug)
				}
			}
		}
		switch {
		case len(verified) == 1:
			state, contact = "auto", verified[0]
		case len(matched) > 0:
			state, contact = "pending", matched[0]
		default:
			state, contact = "unlinked", ""
		}
	}
	if state == "auto" && previous != "auto" {
		for _, e := range personEmails {
			email := e[0].(string)
			if !slices.Contains(emails[email], contact) {
				emails[email] = append(emails[email], contact)
			}
		}
		plan.linked, plan.linkedEmails = contact, personEmails
	}
	var shownEmails []string
	for _, e := range personEmails {
		if e[1] == true {
			shownEmails = append(shownEmails, e[0].(string)+" ✓")
		} else {
			shownEmails = append(shownEmails, e[0].(string))
		}
	}
	attrs, _ := json.Marshal(attributes)
	plan.values = map[string]any{"Name": p.DisplayName, "Source": src.key, "External ID": p.ExternalID, "Contact": contact, "Match": state,
		"Emails": strings.Join(shownEmails, ", "), "Attributes": string(attrs), "URL": p.URL, "Updated at": p.UpdatedAt, "Synced at": Now(), "Deleted": false}
	return plan, true
}

func shownValue(v any) string {
	switch v := v.(type) {
	case nil:
		return "(empty)"
	case string:
		return strings.ReplaceAll(v, "\n", " ")
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func jsonString(v string) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// safeName is an id usable as a file name.
func safeName(id string) string {
	r := []rune(strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			return c
		}
		return '-'
	}, id))
	cleaned := string(r[:min(len(r), 80)])
	if strings.Trim(cleaned, "-") == "" {
		return "event"
	}
	return cleaned
}

func personPath(key, externalID string) string {
	return "sources/" + key + "/people/" + safeName(externalID) + ".md"
}

func evidencePath(key string, e gcsp.Event) string {
	folder := "undated"
	if t, err := time.Parse(time.RFC3339, e.OccurredAt); err == nil {
		folder = t.Format("2006/01")
	}
	return "sources/" + key + "/" + folder + "/" + safeName(e.ExternalID) + ".md"
}

// writeFile replaces (or creates) a workspace document.
func (s *Service) writeFile(rel, text string) error {
	stamp, err := s.Workspace.Stamp(rel)
	if err != nil {
		return err
	}
	_, err = s.Workspace.Write(rel, []byte(text), stamp)
	return err
}

// writePersonFile keeps one file per source person: their declared attributes now, and an
// append-only log of attribute changes, so the workspace remembers how their situation evolved.
func (s *Service) writePersonFile(src source, p identityPlan) error {
	if !p.fresh && len(p.changes) == 0 {
		return nil
	}
	path := personPath(src.key, p.externalID)
	previous, _, _ := s.Workspace.Read(path)
	var history []string
	if _, after, ok := strings.Cut(string(previous), historyHeading); ok {
		for _, l := range strings.Split(after, "\n") {
			if strings.HasPrefix(l, "- ") {
				history = append(history, l)
			}
		}
	}
	at := Now()
	if p.fresh && len(history) == 0 {
		history = append(history, "- "+at+" · First sync")
	}
	for _, c := range p.changes {
		history = append(history, fmt.Sprintf("- %s · %s: %s → %s", at, c[0], shownValue(c[1]), shownValue(c[2])))
	}
	title := p.name
	if title == "" {
		title = p.externalID
	}
	var b strings.Builder
	fmt.Fprintf(&b, "---\nsource: %s\nsource_name: %s\nexternal_id: %s\n---\n\n# %s\n\n## Current attributes\n\n", jsonString(src.key), jsonString(src.name), jsonString(p.externalID), title)
	keys := make([]string, 0, len(p.attributes))
	for k := range p.attributes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "- %s: %s\n", k, shownValue(p.attributes[k]))
	}
	b.WriteString("\n" + historyHeading + "\n\n" + strings.Join(history, "\n") + "\n")
	return s.writeFile(path, b.String())
}

// writeEvidence writes an event's evidence file.
func (s *Service) writeEvidence(path string, src source, e gcsp.Event, label string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "---\nsource: %s\nsource_name: %s\nexternal_id: %s\nperson_external_id: %s\ntype: %s\noccurred_at: %s\n",
		jsonString(src.key), jsonString(src.name), jsonString(e.ExternalID), jsonString(e.PersonExternalID), jsonString(e.Type), jsonString(e.OccurredAt))
	if e.URL != "" {
		fmt.Fprintf(&b, "url: %s\n", jsonString(e.URL))
	}
	if e.Deleted {
		b.WriteString("deleted: true\n")
	}
	title := strings.TrimSpace(e.Title)
	if title == "" {
		title = label
	}
	fmt.Fprintf(&b, "---\n\n# %s\n\nSource: %s · %s · %s\n\n", strings.ReplaceAll(title, "\n", " "), src.name, label, e.OccurredAt)
	if e.Deleted {
		b.WriteString("(The source deleted this event.)\n")
	} else {
		if len(e.Attributes) > 0 {
			keys := make([]string, 0, len(e.Attributes))
			for k := range e.Attributes {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				v, ok := e.Attributes[k].(string)
				if !ok {
					v = shownValue(e.Attributes[k])
				}
				fmt.Fprintf(&b, "- %s: %s\n", k, v)
			}
			b.WriteString("\n")
		}
		if body := strings.TrimSpace(e.BodyMarkdown); body != "" {
			b.WriteString(body + "\n")
		}
	}
	return s.writeFile(path, b.String())
}

// evidenceFiles are a source's evidence files with their front matter fields, skipping people
// files.
func (s *Service) evidenceFiles(key string) []struct {
	path   string
	fields map[string]string
	title  string
	text   string
} {
	var out []struct {
		path   string
		fields map[string]string
		title  string
		text   string
	}
	dir, err := s.Workspace.File("sources/" + key)
	if err != nil {
		return nil
	}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 || !strings.HasSuffix(p, ".md") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(s.Workspace.Root, p)
		f := struct {
			path   string
			fields map[string]string
			title  string
			text   string
		}{path: filepath.ToSlash(rel), fields: map[string]string{}, text: string(b)}
		for _, line := range strings.Split(f.text, "\n") {
			if t, ok := strings.CutPrefix(line, "# "); ok {
				f.title = t
				break
			}
			if line == "deleted: true" {
				f.fields["deleted"] = "true"
			}
			if k, v, ok := strings.Cut(line, ": "); ok {
				var value string
				if json.Unmarshal([]byte(v), &value) == nil {
					f.fields[k] = value
				}
			}
		}
		out = append(out, f)
		return nil
	})
	return out
}

// purgeSourcePerson removes what was stored of a person the source deleted: their history file,
// and their event evidence (cut to a stub). Someone who opted out also has their addresses added
// to suppression.txt, and their linked contact moves to the Do not contact stage.
func (s *Service) purgeSourcePerson(ctx context.Context, key, externalID string, p purge) error {
	if path, err := s.Workspace.File(personPath(key, externalID)); err == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for _, f := range s.evidenceFiles(key) {
		if f.fields["person_external_id"] != externalID || f.fields["deleted"] == "true" {
			continue
		}
		stub := fmt.Sprintf("---\nsource: %s\nexternal_id: %s\nperson_external_id: %s\ndeleted: true\n---\n\n# Deleted\n\nThe source deleted this person's data.\n",
			jsonString(key), jsonString(f.fields["external_id"]), jsonString(externalID))
		if err := s.writeFile(f.path, stub); err != nil {
			return err
		}
	}
	if !p.optedOut {
		return nil
	}
	for _, email := range p.emails {
		if err := s.Suppress(email, "source: they chose not to be contacted"); err != nil {
			return err
		}
	}
	if p.contact == "" {
		return nil
	}
	if _, err := s.Contact(ctx, p.contact); err != nil {
		return nil
	}
	config, err := s.config()
	if err != nil {
		return err
	}
	for _, st := range config.Stages {
		if st.Role == core.RoleSuppressed {
			return s.UpdateContact(ctx, p.contact, map[string]any{"Stage": st.Label}, false)
		}
	}
	return nil
}

// personEvents are a source person's events from their evidence, newest first (at most 100).
func (s *Service) personEvents(key, externalID string) []map[string]any {
	events := []map[string]any{}
	for _, f := range s.evidenceFiles(key) {
		if f.fields["person_external_id"] != externalID || f.fields["deleted"] == "true" {
			continue
		}
		events = append(events, map[string]any{"external_id": f.fields["external_id"], "type": f.fields["type"], "occurred_at": f.fields["occurred_at"], "title": f.title, "path": f.path})
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i]["occurred_at"].(string) > events[j]["occurred_at"].(string) })
	return events[:min(len(events), 100)]
}

// personHistory are the attribute changes recorded for a source person, oldest first.
func (s *Service) personHistory(key, externalID string) []map[string]any {
	out := []map[string]any{}
	b, _, err := s.Workspace.Read(personPath(key, externalID))
	if err != nil {
		return out
	}
	_, after, ok := strings.Cut(string(b), historyHeading)
	if !ok {
		return out
	}
	for _, l := range strings.Split(after, "\n") {
		entry, ok := strings.CutPrefix(l, "- ")
		if !ok {
			continue
		}
		at, rest, ok := strings.Cut(entry, " · ")
		if !ok {
			continue
		}
		if k, v, ok := strings.Cut(rest, ": "); ok {
			if from, to, ok := strings.Cut(v, " → "); ok {
				out = append(out, map[string]any{"at": at, "key": k, "from": from, "to": to})
				continue
			}
		}
		out = append(out, map[string]any{"at": at, "note": rest})
	}
	return out
}

// describeIdentity is a source person as people and the Agent see them: labelled facts and
// attribute history.
func (s *Service) describeIdentity(r Row, sources map[string]source) map[string]any {
	item := IdentityJSON(r)
	key, _ := item["source"].(string)
	external, _ := item["external_id"].(string)
	history := s.personHistory(key, external)
	src, ok := sources[key]
	if ok {
		item["source_name"] = src.name
		for _, h := range history {
			if k, ok := h["key"].(string); ok {
				h["label"] = src.manifest.AttributeLabel(k)
			}
		}
		attributes, _ := item["attributes"].(map[string]any)
		facts := []map[string]any{}
		for _, a := range src.manifest.Attributes {
			if v, ok := attributes[a.Key]; ok && v != nil {
				facts = append(facts, map[string]any{"key": a.Key, "label": src.manifest.AttributeLabel(a.Key), "type": a.Type, "pii": a.PII, "value": v})
			}
		}
		item["facts"] = facts
	}
	item["history"] = history
	return item
}

func (s *Service) sourcesByKey() map[string]source {
	all, _ := s.sources()
	out := map[string]source{}
	for _, src := range all {
		out[src.key] = src
	}
	return out
}

// SourcePeople are one source's people (all sources' with source ""), in a match state when given.
func (s *Service) SourcePeople(ctx context.Context, key, match string) ([]map[string]any, error) {
	rows, err := s.Rows(ctx, "identities")
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, r := range rows {
		if r.Values["Deleted"] != true && (key == "" || r.Text("Source") == key) && (match == "" || r.Text("Match") == match) {
			out = append(out, IdentityJSON(r))
		}
	}
	return out, nil
}

// SourcePerson are a contact's source facts: the identities linked to it, or suggested for it.
func (s *Service) SourcePerson(ctx context.Context, slug string) ([]map[string]any, error) {
	rows, err := s.Rows(ctx, "identities")
	if err != nil {
		return nil, err
	}
	sources := s.sourcesByKey()
	out := []map[string]any{}
	for _, r := range rows {
		if r.Text("Contact") == slug && r.Values["Deleted"] != true && (slices.Contains(linkedMatches, r.Text("Match")) || r.Text("Match") == "pending") {
			out = append(out, s.describeIdentity(r, sources))
		}
	}
	return out, nil
}

// SourceIdentity is any source person, linked or not: facts, attribute history, and their
// events, newest first.
func (s *Service) SourceIdentity(ctx context.Context, key, externalID string) (map[string]any, error) {
	rows, err := s.Rows(ctx, "identities")
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(rows, func(r Row) bool {
		return r.Text("Source") == key && r.Text("External ID") == externalID && r.Values["Deleted"] != true
	})
	if i < 0 {
		return nil, errors.New("This person isn't in the source, or was deleted.")
	}
	sources := s.sourcesByKey()
	item := s.describeIdentity(rows[i], sources)
	events := s.personEvents(key, externalID)
	if src, ok := sources[key]; ok {
		for _, e := range events {
			e["label"] = src.manifest.EventLabel(e["type"].(string))
		}
	}
	item["events"] = events
	return item, nil
}

// SearchSourcePeople finds source people, linked or not, by name, email or attribute value (for
// the Agent).
func (s *Service) SearchSourcePeople(ctx context.Context, in Args) (map[string]any, error) {
	rows, err := s.Rows(ctx, "identities")
	if err != nil {
		return nil, err
	}
	key, match, query := in.Opt("source"), in.Opt("match"), strings.ToLower(strings.TrimSpace(in.Opt("query")))
	limit := int64(50)
	if v, ok := in.Int("limit"); ok {
		limit = min(max(v, 1), 200)
	}
	items := []map[string]any{}
	total := 0
	for _, r := range rows {
		state := r.Text("Match")
		if r.Values["Deleted"] == true || key != "" && r.Text("Source") != key || match != "" && state != match && !(match == "linked" && slices.Contains(linkedMatches, state)) {
			continue
		}
		item := IdentityJSON(r)
		if b, _ := json.Marshal(item); query != "" && !strings.Contains(strings.ToLower(string(b)), query) {
			continue
		}
		total++
		if int64(len(items)) < limit {
			items = append(items, item)
		}
	}
	return map[string]any{"total": total, "items": items}, nil
}

// DueSources are the sources whose scheduled sync is due.
func (s *Service) DueSources() ([]string, error) {
	rows, err := s.DB.Query(`SELECT id FROM outreach_sources WHERE workspace = ? AND next_sync_at <= ?`, s.Workspace.Root, nowMillis())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
