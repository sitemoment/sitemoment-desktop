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
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
)

// Outreach lists: select people from contacts and data sources, let the Agent prepare one
// reviewed draft per person, and guard sending (do-not-contact list, daily limit). Nothing here
// sends: drafts wait for a person's approval and explicit send, as everywhere else.

// linkedMatches are the identity matches that tie a source person to a contact.
var linkedMatches = []string{"auto", "confirmed"}

// identityAttributes are a source identity's attributes and, apart, its email addresses.
func identityAttributes(r Row) (map[string]any, []string) {
	attrs := map[string]any{}
	json.Unmarshal([]byte(r.Text("Attributes")), &attrs)
	if attrs == nil {
		attrs = map[string]any{}
	}
	var emails []string
	if pairs, ok := attrs["_emails"].([]any); ok {
		for _, p := range pairs {
			if pair, ok := p.([]any); ok && len(pair) > 0 {
				if e, ok := pair[0].(string); ok {
					emails = append(emails, e)
				}
			}
		}
	}
	delete(attrs, "_emails")
	return attrs, emails
}

// sourceEvents indexes the events of a source's people by external id, read from the evidence
// files source sync writes under sources/<key>/.
func (s *Service) sourceEvents(source string) map[string][]core.Event {
	index := map[string][]core.Event{}
	dir, err := s.Workspace.File("sources/" + source)
	if err != nil {
		return index
	}
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		fields := map[string]string{}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "# ") {
				break
			}
			if line == "deleted: true" {
				return nil
			}
			if k, v, ok := strings.Cut(line, ": "); ok {
				var text string
				if json.Unmarshal([]byte(v), &text) == nil {
					fields[k] = text
				}
			}
		}
		if person := fields["person_external_id"]; person != "" {
			index[person] = append(index[person], core.Event{Type: fields["type"], At: fields["occurred_at"]})
		}
		return nil
	})
	return index
}

// listInputs are what lists select from, read once for every list evaluated with them: the
// configuration, the do-not-contact list, the contacts and identities, the source labels, and
// the sources' events as they are first needed.
type listInputs struct {
	s           *Service
	config      *core.Config
	suppression []string
	rows        []Row
	contacts    map[string]Row
	identities  []Row
	labels      map[string]string
	events      map[string]map[string][]core.Event
}

func (s *Service) listInputs(ctx context.Context) (*listInputs, error) {
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	suppression, err := s.Suppression()
	if err != nil {
		return nil, err
	}
	rows, err := s.Rows(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	contacts := map[string]Row{}
	for _, r := range rows {
		contacts[r.Text("Slug")] = r
	}
	identities, err := s.Rows(ctx, "identities")
	if err != nil {
		return nil, err
	}
	identities = slices.DeleteFunc(identities, func(r Row) bool { return r.Values["Deleted"] == true })
	return &listInputs{s: s, config: config, suppression: suppression, rows: rows, contacts: contacts, identities: identities,
		labels: s.sourceLabels(), events: map[string]map[string][]core.Event{}}, nil
}

// candidates are a list's people before its filters: the contacts, with what their linked
// identities add, or the people of the list's source.
func (in *listInputs) candidates(spec core.ListSpec) []core.Member {
	config := in.config
	suppressed := func(email string) bool { return email != "" && slices.Contains(in.suppression, strings.ToLower(email)) }
	contactMember := func(r Row) core.Member {
		email := strings.ToLower(strings.TrimSpace(r.Text("Email")))
		role, _ := config.RoleOf(r.Text("Stage"))
		return core.Member{Key: "contact:" + r.Text("Slug"), Name: r.Text("Name"), Email: email, Contact: r.Text("Slug"), Values: r.Values,
			Role: role, Stage: r.Text("Stage"), Attributes: map[string]any{}, Suppressed: suppressed(email)}
	}
	var members []core.Member
	eventsOf := func(source, external string) []core.Event {
		if in.events[source] == nil {
			in.events[source] = in.s.sourceEvents(source)
		}
		return in.events[source][external]
	}
	if spec.Source == "" {
		linked := map[string][]Row{}
		for _, r := range in.identities {
			if slices.Contains(linkedMatches, r.Text("Match")) {
				linked[r.Text("Contact")] = append(linked[r.Text("Contact")], r)
			}
		}
		for _, r := range in.rows {
			m := contactMember(r)
			for _, identity := range linked[r.Text("Slug")] {
				attrs, emails := identityAttributes(identity)
				for k, v := range attrs {
					m.Attributes[k] = v
				}
				m.Suppressed = m.Suppressed || slices.ContainsFunc(emails, suppressed)
				m.Events = append(m.Events, eventsOf(identity.Text("Source"), identity.Text("External ID"))...)
			}
			members = append(members, m)
		}
		return members
	}
	for _, r := range in.identities {
		if r.Text("Source") != spec.Source {
			continue
		}
		attrs, emails := identityAttributes(r)
		var m core.Member
		if contact, ok := in.contacts[r.Text("Contact")]; ok && slices.Contains(linkedMatches, r.Text("Match")) {
			m = contactMember(contact)
		} else if len(emails) > 0 {
			m.Email = strings.ToLower(emails[0])
		}
		// A source list is keyed by the source identity, which stays the same when the person
		// is linked to (or becomes) a contact while the list is prepared.
		m.Key = "source:" + spec.Source + ":" + r.Text("External ID")
		m.Identity = [2]string{spec.Source, r.Text("External ID")}
		if m.Name == "" {
			m.Name = r.Text("Name")
		}
		m.Attributes = attrs
		m.Suppressed = m.Suppressed || slices.ContainsFunc(emails, suppressed)
		m.Events = eventsOf(spec.Source, r.Text("External ID"))
		members = append(members, m)
	}
	return members
}

// selected are the people a list selects, with their evidence.
func (in *listInputs) selected(spec core.ListSpec) []core.Member {
	label := func(k string) string {
		if l, ok := in.labels[k]; ok {
			return l
		}
		return k
	}
	return spec.Select(in.candidates(spec), in.config.RoleOf, label)
}

func (s *Service) candidates(ctx context.Context, spec core.ListSpec) ([]core.Member, error) {
	in, err := s.listInputs(ctx)
	if err != nil {
		return nil, err
	}
	return in.candidates(spec), nil
}

func (s *Service) selected(ctx context.Context, spec core.ListSpec) ([]core.Member, error) {
	in, err := s.listInputs(ctx)
	if err != nil {
		return nil, err
	}
	return in.selected(spec), nil
}

func (s *Service) list(id string) (core.ListSpec, error) {
	lists, err := s.Workspace.Lists()
	if err != nil {
		return core.ListSpec{}, err
	}
	for _, l := range lists {
		if l.ID == id {
			return l, nil
		}
	}
	return core.ListSpec{}, errors.New("List not found.")
}

// listItem is a member's preparation state.
type listItem struct {
	Name     string   `json:"name"`
	Contact  string   `json:"contact"`
	Status   string   `json:"status"` // queued, preparing, ready, no_draft, failed, skipped, suppressed
	Draft    string   `json:"draft"`
	Evidence []string `json:"evidence"`
	Error    string   `json:"error"`
	Updated  int64    `json:"updated_at"`
}

func (s *Service) items(list string) (map[string]listItem, error) {
	rows, err := s.DB.Query(`SELECT member, name, contact, status, draft, evidence, error, updated_at FROM outreach_list_items WHERE workspace = ? AND list = ?`, s.Workspace.Root, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := map[string]listItem{}
	for rows.Next() {
		var member, evidence string
		var i listItem
		if err := rows.Scan(&member, &i.Name, &i.Contact, &i.Status, &i.Draft, &evidence, &i.Error, &i.Updated); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(evidence), &i.Evidence)
		items[member] = i
	}
	return items, rows.Err()
}

// itemUpdate sets a member's status and, where not nil, its other columns.
type itemUpdate struct {
	Status                      string
	Name, Contact, Draft, Error *string
	Evidence                    []string
}

func ptr(s string) *string { return &s }

func (s *Service) setItem(list, member string, u itemUpdate) error {
	return s.setItemIn(s.DB, list, member, u)
}

// setItemIn is setItem in a transaction (or the database).
func (s *Service) setItemIn(db interface {
	Exec(string, ...any) (sql.Result, error)
}, list, member string, u itemUpdate) error {
	var evidence *string
	if u.Evidence != nil {
		b, _ := json.Marshal(u.Evidence)
		evidence = ptr(string(b))
	}
	_, err := db.Exec(`INSERT INTO outreach_list_items(workspace, list, member, name, contact, status, draft, evidence, error, updated_at)
		VALUES(?1, ?2, ?3, COALESCE(?4, ''), COALESCE(?5, ''), ?6, COALESCE(?7, ''), COALESCE(?8, '[]'), COALESCE(?9, ''), ?10)
		ON CONFLICT(workspace, list, member) DO UPDATE SET name = COALESCE(?4, name), contact = COALESCE(?5, contact), status = ?6,
		draft = COALESCE(?7, draft), evidence = COALESCE(?8, evidence), error = COALESCE(?9, error), updated_at = ?10`,
		s.Workspace.Root, list, member, u.Name, u.Contact, u.Status, u.Draft, evidence, u.Error, time.Now().UnixMilli())
	return err
}

// Lists are the workspace's lists, each with how many people match and where preparation is.
func (s *Service) Lists(ctx context.Context) ([]map[string]any, error) {
	specs, err := s.Workspace.Lists()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	// Read once for every list; a failed read counts no matches, as one list's would.
	in, inputsErr := s.listInputs(ctx)
	for _, spec := range specs {
		matched := 0
		if inputsErr == nil {
			matched = len(in.selected(spec))
		}
		items, err := s.items(spec.ID)
		if err != nil {
			return nil, err
		}
		count := map[string]int{}
		for _, i := range items {
			count[i.Status]++
		}
		out = append(out, map[string]any{"id": spec.ID, "name": spec.Name, "description": spec.Description, "source": spec.Source, "playbook": spec.Playbook,
			"context": spec.Context, "channel": spec.Channel, "filters": spec.Filters,
			"counts": map[string]int{"matched": matched, "queued": count["queued"] + count["preparing"], "ready": count["ready"], "skipped": count["skipped"]}})
	}
	return out, nil
}

// List is a list with its members, their preparation status and their drafts' state. People
// handled earlier who no longer match stay, marked `left`.
func (s *Service) List(ctx context.Context, id string) (map[string]any, error) {
	spec, err := s.list(id)
	if err != nil {
		return nil, err
	}
	members, err := s.selected(ctx, spec)
	if err != nil {
		return nil, err
	}
	items, err := s.items(id)
	if err != nil {
		return nil, err
	}
	drafts, err := s.Drafts(ctx, "")
	if err != nil {
		return nil, err
	}
	status := map[string]any{}
	// A draft tagged with this list counts for its contact even when preparation didn't write
	// it (written by hand, or in the Agent's terminal); the newest open one wins.
	tagged := map[string]string{}
	for _, d := range drafts {
		status[d.Path] = d.Metadata["status"]
		if d.Metadata["list"] == id && d.Metadata["status"] != "discarded" {
			contact, _ := d.Metadata["contact_id"].(string)
			if d.Path > tagged[contact] {
				tagged[contact] = d.Path
			}
		}
	}
	mxdp := s.mxdpMetaByExternal()
	out := []map[string]any{}
	current := map[string]bool{}
	for _, m := range members {
		current[m.Key] = true
		item, ok := items[m.Key]
		if !ok {
			item.Status = "new"
		}
		contact := item.Contact
		if contact == "" {
			contact = m.Contact
		}
		if path := tagged[contact]; path != "" && (item.Status == "new" || item.Status == "no_draft" || item.Status == "failed") {
			item.Status, item.Draft = "ready", path
		}
		var c any
		if contact != "" {
			c = contact
		}
		signedUp := firstNonEmptyAttr(m.Attributes, "signed_up_at", "created_at", "registered_at", "signed_up_day")
		lastActive := firstNonEmptyAttr(m.Attributes, "last_active_at", "last_seen_at", "last_login_at")
		plan := firstNonEmptyAttr(m.Attributes, "plan", "tier", "subscription", "billing_plan")
		if ext := m.Identity[1]; ext != "" {
			if pm, ok := mxdp[ext]; ok {
				if signedUp == "" {
					signedUp = pm.signedUpAt
				}
				if lastActive == "" {
					lastActive = pm.lastActiveAt
				}
				if plan == "" {
					plan = pm.plan
				}
			}
		}
		out = append(out, map[string]any{"key": m.Key, "name": m.Name, "email": m.Email, "contact": c, "stage": m.Stage, "attributes": m.Attributes,
			"signed_up_at": signedUp, "last_active_at": lastActive, "plan": plan,
			"evidence": m.Evidence, "status": item.Status, "draft": item.Draft, "draft_status": status[item.Draft], "error": item.Error})
	}
	for key, item := range items {
		if !current[key] && item.Status != "queued" {
			out = append(out, map[string]any{"key": key, "name": item.Name, "contact": item.Contact, "evidence": item.Evidence, "status": item.Status,
				"draft": item.Draft, "draft_status": status[item.Draft], "error": item.Error, "left": true})
		}
	}
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	sent, err := s.SentToday()
	if err != nil {
		return nil, err
	}
	return map[string]any{"list": spec, "members": out, "daily_limit": config.Outreach.DailyLimit, "sent_today": sent}, nil
}

// decodeList reads a list definition the page sent.
func decodeList(v any) (core.ListSpec, error) {
	var spec core.ListSpec
	b, _ := json.Marshal(v)
	if err := json.Unmarshal(b, &spec); err != nil {
		return spec, fmt.Errorf("Invalid list: %w", err)
	}
	return spec, nil
}

// SaveList saves a list under its id, or a new id made from its name.
func (s *Service) SaveList(in Args) (map[string]any, error) {
	spec, err := decodeList(in["list"])
	if err != nil {
		return nil, err
	}
	spec.ID = in.Opt("id")
	if spec.ID == "" {
		existing, err := s.Workspace.Lists()
		if err != nil {
			return nil, err
		}
		base := strings.Trim(strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
				return r
			}
			return -1
		}, Slugify(spec.Name)), "-")
		if base == "" {
			base = "list"
		}
		spec.ID = base
		for n := 2; slices.ContainsFunc(existing, func(l core.ListSpec) bool { return l.ID == spec.ID }); n++ {
			spec.ID = fmt.Sprintf("%s-%d", base, n)
		}
	}
	return map[string]any{"id": spec.ID}, s.Workspace.SaveList(spec)
}

// PreviewList evaluates an unsaved list: how many match, and the first few.
func (s *Service) PreviewList(ctx context.Context, in Args) (map[string]any, error) {
	spec, err := decodeList(in["list"])
	if err != nil {
		return nil, err
	}
	spec.ID = "preview"
	if strings.TrimSpace(spec.Name) == "" {
		spec.Name = "preview"
	}
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	members, err := s.selected(ctx, spec)
	if err != nil {
		return nil, err
	}
	sample := []map[string]any{}
	for _, m := range members[:min(len(members), 8)] {
		sample = append(sample, map[string]any{"name": m.Name, "email": m.Email, "evidence": m.Evidence})
	}
	return map[string]any{"count": len(members), "sample": sample}, nil
}

// DeleteList removes a list and its preparation state.
func (s *Service) DeleteList(id string) error {
	if err := s.Workspace.DeleteList(id); err != nil {
		return err
	}
	_, err := s.DB.Exec(`DELETE FROM outreach_list_items WHERE workspace = ? AND list = ?`, s.Workspace.Root, id)
	return err
}

// PrepareList queues members (all, or those in `members`) for the Agent to draft for. Members
// already prepared are left alone unless `again` is set.
func (s *Service) PrepareList(ctx context.Context, id string, in Args) (int, error) {
	spec, err := s.list(id)
	if err != nil {
		return 0, err
	}
	members, err := s.selected(ctx, spec)
	if err != nil {
		return 0, err
	}
	_, some := in["members"].([]any)
	wanted := in.Strs("members")
	items, err := s.items(id)
	if err != nil {
		return 0, err
	}
	// One transaction for every member queued: all or none.
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	queued := 0
	for _, m := range members {
		if some && !slices.Contains(wanted, m.Key) {
			continue
		}
		status := "new"
		if i, ok := items[m.Key]; ok {
			status = i.Status
		}
		if in["again"] != true && status != "new" && status != "failed" && status != "no_draft" {
			continue
		}
		if err := s.setItemIn(tx, id, m.Key, itemUpdate{Status: "queued", Name: &m.Name, Contact: &m.Contact, Evidence: m.Evidence, Error: ptr(""), Draft: ptr("")}); err != nil {
			return 0, err
		}
		queued++
	}
	return queued, tx.Commit()
}

// CancelList takes the queued members off the queue.
func (s *Service) CancelList(id string) (int64, error) {
	res, err := s.DB.Exec(`DELETE FROM outreach_list_items WHERE workspace = ? AND list = ? AND status = 'queued'`, s.Workspace.Root, id)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Suppress adds an address to the do-not-contact list, with why and when.
func (s *Service) Suppress(address, reason string) error {
	address = strings.ToLower(strings.TrimSpace(address))
	if address == "" || strings.ContainsAny(address, " \t\r\n") {
		return errors.New("Invalid address.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	known, err := s.Suppression()
	if err != nil || slices.Contains(known, address) {
		return err
	}
	p, err := s.Workspace.File(SuppressionFile)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(p)
	text := string(b)
	if errors.Is(err, os.ErrNotExist) {
		text = "# Addresses never to contact, one per line. Lists and sending both skip them.\n"
	} else if err != nil {
		return err
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	reason = strings.NewReplacer("\n", " ", "#", " ").Replace(reason)
	return core.WriteFileAtomic(p, []byte(text+fmt.Sprintf("%s  # %s %s\n", address, reason, Now())))
}

// SuppressMember never contacts a list member again: their addresses join suppression.txt, a
// linked contact moves to the Do not contact stage, and an unsent list draft is discarded.
func (s *Service) SuppressMember(ctx context.Context, id, member string) (map[string]any, error) {
	spec, err := s.list(id)
	if err != nil {
		return nil, err
	}
	candidates, err := s.candidates(ctx, spec)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(candidates, func(m core.Member) bool { return m.Key == member })
	if i < 0 {
		return nil, errors.New("This person is no longer a list candidate.")
	}
	found := candidates[i]
	var addresses []string
	if found.Email != "" {
		addresses = append(addresses, found.Email)
	}
	if found.Identity[0] != "" {
		identities, err := s.Rows(ctx, "identities")
		if err != nil {
			return nil, err
		}
		for _, r := range identities {
			if r.Text("Source") == found.Identity[0] && r.Text("External ID") == found.Identity[1] {
				_, emails := identityAttributes(r)
				for _, e := range emails {
					if e = strings.ToLower(e); !slices.Contains(addresses, e) {
						addresses = append(addresses, e)
					}
				}
			}
		}
	}
	if len(addresses) == 0 {
		return nil, errors.New("This person has no address to record. Change their stage to Do not contact in the contact instead.")
	}
	for _, a := range addresses {
		if err := s.Suppress(a, "list "+spec.Name); err != nil {
			return nil, err
		}
	}
	items, err := s.items(id)
	if err != nil {
		return nil, err
	}
	item := items[member]
	contact := item.Contact
	if contact == "" {
		contact = found.Contact
	}
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	if contact != "" {
		for _, st := range config.Stages {
			if st.Role == core.RoleSuppressed {
				if err := s.UpdateContact(ctx, contact, map[string]any{"Stage": st.Label}, false); err != nil {
					return nil, err
				}
				break
			}
		}
	}
	if item.Draft != "" {
		note, err := s.ReadNote(ctx, item.Draft)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(sentStatuses, Metadata(note)["status"]) {
			if _, err := s.Docs.Execute(ctx, item.Draft, "property.set", map[string]any{"key": "status", "value": "discarded"}, "system:lists"); err != nil {
				return nil, err
			}
		}
	}
	return map[string]any{"status": "suppressed", "addresses": len(addresses)}, s.setItem(id, member, itemUpdate{Status: "suppressed"})
}

// memberContact is a list member's contact, made from its source identity the first time; the
// member is then being prepared.
func (s *Service) memberContact(ctx context.Context, id, key string) (core.ListSpec, string, error) {
	spec, err := s.list(id)
	if err != nil {
		return spec, "", err
	}
	members, err := s.selected(ctx, spec)
	if err != nil {
		return spec, "", err
	}
	i := slices.IndexFunc(members, func(m core.Member) bool { return m.Key == key })
	if i < 0 {
		// No longer matches: contacted meanwhile, suppressed, or the data changed.
		if err := s.setItem(id, key, itemUpdate{Status: "skipped", Error: ptr("No longer matches the list")}); err != nil {
			return spec, "", err
		}
		return spec, "", errors.New("This person no longer matches the list and was skipped.")
	}
	m := members[i]
	slug := m.Contact
	if slug == "" {
		if m.Identity[0] == "" {
			return spec, "", errors.New("List member has no contact")
		}
		out, err := s.DecideIdentity(ctx, Args{"source": m.Identity[0], "external_id": m.Identity[1], "action": "create"})
		if err != nil {
			return spec, "", err
		}
		if slug, _ = out["contact"].(string); slug == "" {
			return spec, "", errors.New("Couldn't create the contact")
		}
	}
	return spec, slug, s.setItem(id, key, itemUpdate{Status: "preparing", Name: &m.Name, Contact: &slug, Evidence: m.Evidence})
}

// SaveListDraft saves the Agent's draft for one list member, tagged with the list so its daily
// limit and review queue apply. It never sends.
func (s *Service) SaveListDraft(ctx context.Context, in Args) (map[string]any, error) {
	id, err := in.Str("list")
	if err != nil {
		return nil, err
	}
	key, err := in.Str("member")
	if err != nil {
		return nil, err
	}
	spec, slug, err := s.memberContact(ctx, id, key)
	if err != nil {
		return nil, err
	}
	draft := Args{"contact_id": slug, "channel": spec.Channel, "body": in["body"], "created_by": "agent"}
	for _, k := range []string{"channel", "created_by", "to", "subject"} {
		if v, ok := in[k].(string); ok {
			draft[k] = v
		}
	}
	saved, err := s.SaveDraft(ctx, draft, true)
	if err != nil {
		return nil, err
	}
	if _, err := s.Docs.Execute(ctx, saved.Path, "property.set", map[string]any{"key": "list", "value": id}, "system:lists"); err != nil {
		return nil, err
	}
	return map[string]any{"path": saved.Path, "contact": slug}, s.setItem(id, key, itemUpdate{Status: "ready", Draft: &saved.Path, Error: ptr("")})
}

// DeclineListMember records that the Agent judged a member not worth contacting now, and why.
func (s *Service) DeclineListMember(id, key, reason string) error {
	if _, err := s.list(id); err != nil {
		return err
	}
	return s.setItem(id, key, itemUpdate{Status: "no_draft", Error: &reason})
}
