// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/store"
)

// Service is the business layer of one open workspace.
type Service struct {
	Workspace *core.Workspace
	Docs      *Docs
	DB        *store.DB             // the app's database: approvals, sends, lists, keyed by Workspace.Root
	Settings  func() map[string]any // the app's settings (sendingPaused, followupDays, …)
	Mail      *MailState            // mailboxes, SMTP accounts and their secrets
	// MailRoot, when non-empty, shares global SMTP accounts across per-domain workspaces.
	MailRoot  string
	// Sites reads a SiteMoment site's synced product data as a source (base SiteBase(id)); nil
	// where there are no sites (tests, the CLI).
	Sites func(base string) (gcsp.Reader, error)
	// mu serializes the read-then-write sequences of the business actions (a slug check and the
	// create after it, a duplicate check and the channel after it), which the page and the Agent
	// may start at once. Methods that take it don't call each other while holding it.
	mu sync.Mutex
	// busy are the long runs going on (a source's sync), so one doesn't start twice.
	busyMu sync.Mutex
	busy   map[string]bool
}

func (s *Service) config() (*core.Config, error) { return s.Workspace.LoadConfig() }

// Now is a timestamp as the workspace's files and tables store it: RFC 3339 in UTC, milliseconds.
func Now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00") }

// Args are an action's arguments, as the page sends them.
type Args map[string]any

// Str is a required non-empty string argument.
func (a Args) Str(key string) (string, error) {
	if s, ok := a[key].(string); ok && s != "" {
		return s, nil
	}
	return "", fmt.Errorf("Missing %s.", key)
}

// Opt is an optional string argument, "" when absent.
func (a Args) Opt(key string) string {
	s, _ := a[key].(string)
	return s
}

// Strs is a list of strings; other items are skipped.
func (a Args) Strs(key string) []string {
	items, _ := a[key].([]any)
	out := make([]string, 0, len(items))
	for _, v := range items {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// Obj is an object argument, nil when absent.
func (a Args) Obj(key string) map[string]any {
	m, _ := a[key].(map[string]any)
	return m
}

// Int is a whole-number argument and whether it is there.
func (a Args) Int(key string) (int64, bool) {
	f, ok := a[key].(float64)
	return int64(f), ok
}

// ErrUnknownAction is an action the service doesn't handle.
var ErrUnknownAction = errors.New("unknown action")

// Call runs one of the page's business actions.
func (s *Service) Call(ctx context.Context, action string, in Args) (any, error) {
	switch action {
	case "contacts.list":
		return s.ReconcileContacts(ctx)
	case "contact.get":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		return s.Detail(ctx, slug)
	case "contact.create":
		slug, err := s.CreateContact(ctx, in)
		return map[string]any{"slug": slug}, err
	case "contact.update":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		values := in.Obj("values")
		if values == nil {
			return nil, errors.New("Missing values.")
		}
		return map[string]any{}, s.UpdateContact(ctx, slug, values, false)
	case "contact.bulk_update":
		// The same checks as one edit (Stage must be a configured stage).
		values := in.Obj("values")
		if values == nil {
			return nil, errors.New("Missing fields to change")
		}
		slugs := in.Strs("slugs")
		if err := s.BulkUpdate(ctx, slugs, values); err != nil {
			return nil, err
		}
		return map[string]any{"updated": len(slugs)}, nil
	case "channel.add":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		verified, _ := in["verified"].(bool)
		created, err := s.AddChannel(ctx, slug, in.Opt("kind"), in.Opt("value"), in.Opt("source"), verified)
		return map[string]any{"created": created}, err
	case "contact.fields":
		return s.ContactFields(ctx)
	case "contact.field_add":
		title, err := in.Str("title")
		if err != nil {
			return nil, err
		}
		return s.AddContactField(ctx, title, in.Opt("type"), in.Strs("choices"))
	case "contact.field_choice":
		title, err := in.Str("title")
		if err != nil {
			return nil, err
		}
		return s.AddFieldChoice(ctx, title, in.Opt("choice"))
	case "contact.follow_up":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		// days from now, or a YYYY-MM-DD date; neither clears the reminder.
		at, err := followUpDate(in)
		if err != nil {
			return nil, err
		}
		return map[string]any{}, s.SetFollowUp(ctx, slug, at)
	case "contact.bulk_follow_up":
		at, err := followUpDate(in)
		if err != nil {
			return nil, err
		}
		slugs := in.Strs("slugs")
		if err := s.BulkFollowUp(ctx, slugs, at); err != nil {
			return nil, err
		}
		return map[string]any{"updated": len(slugs)}, nil
	case "contacts.export":
		path, err := in.Str("path")
		if err != nil {
			return nil, err
		}
		var wanted []string
		if _, ok := in["slugs"].([]any); ok {
			wanted = in.Strs("slugs")
			if wanted == nil {
				wanted = []string{}
			}
		}
		n, err := s.ExportContacts(ctx, path, wanted)
		return map[string]any{"exported": n, "path": path}, err
	case "contact.history":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		return s.ContactHistory(ctx, slug)
	case "contact.addresses":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		return s.KnownAddresses(ctx, slug)
	case "draft.list":
		return s.Drafts(ctx, in.Opt("slug"))
	case "draft.save":
		draft, err := s.SaveDraft(ctx, in, false)
		if err != nil {
			return nil, err
		}
		return draft, s.clearApproval(draft.Path)
	case "draft.status":
		path, err := in.Str("path")
		if err != nil {
			return nil, err
		}
		return map[string]any{}, s.SetDraftStatus(ctx, path, in.Opt("status"))
	case "draft.mark_sent":
		path, err := in.Str("path")
		if err != nil {
			return nil, err
		}
		return map[string]any{}, s.MarkSent(ctx, path, in["acknowledge_stale"] == true)
	case "list.all":
		return s.Lists(ctx)
	case "list.get":
		id, err := in.Str("id")
		if err != nil {
			return nil, err
		}
		return s.List(ctx, id)
	case "list.save":
		return s.SaveList(in)
	case "list.preview":
		return s.PreviewList(ctx, in)
	case "list.delete":
		id, err := in.Str("id")
		if err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true}, s.DeleteList(id)
	case "list.prepare":
		id, err := in.Str("id")
		if err != nil {
			return nil, err
		}
		n, err := s.PrepareList(ctx, id, in)
		return map[string]any{"queued": n}, err
	case "list.cancel":
		id, err := in.Str("id")
		if err != nil {
			return nil, err
		}
		n, err := s.CancelList(id)
		return map[string]any{"cancelled": n}, err
	case "list.skip":
		id, err := in.Str("id")
		if err != nil {
			return nil, err
		}
		member, err := in.Str("member")
		if err != nil {
			return nil, err
		}
		return map[string]any{"status": "skipped"}, s.setItem(id, member, itemUpdate{Status: "skipped"})
	case "list.suppress":
		id, err := in.Str("id")
		if err != nil {
			return nil, err
		}
		member, err := in.Str("member")
		if err != nil {
			return nil, err
		}
		return s.SuppressMember(ctx, id, member)
	case "identity.decide":
		return s.DecideIdentity(ctx, in)
	case "import.preview":
		path, err := in.Str("path")
		if err != nil {
			return nil, err
		}
		return s.PreviewImport(path)
	case "import.run":
		path, err := in.Str("path")
		if err != nil {
			return nil, err
		}
		columns, ok := in["mapping"].([]any)
		if !ok {
			return nil, errors.New("Invalid column mapping.")
		}
		mapping := make([]string, len(columns))
		for i, c := range columns {
			if c != nil {
				if mapping[i], ok = c.(string); !ok {
					return nil, errors.New("Invalid column mapping.")
				}
			}
		}
		return s.ImportContacts(ctx, path, mapping, in.Opt("campaign"))
	case "chat.preview":
		return s.PreviewChats(ctx, in)
	case "chat.import":
		return s.ImportChats(ctx, in)
	case "contact.merge_preview", "contact.merge":
		winner, err := in.Str("winner")
		if err != nil {
			return nil, err
		}
		loser, err := in.Str("loser")
		if err != nil {
			return nil, err
		}
		if action == "contact.merge" {
			return s.MergeContacts(ctx, winner, loser)
		}
		return s.MergePreview(ctx, winner, loser)
	case "agent.analysis":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		return s.Analysis(ctx, slug)
	case "mail.accounts":
		imap, err := s.Mailboxes()
		if err != nil {
			return nil, err
		}
		smtp, err := s.SMTPAccounts()
		return map[string]any{"imap": imap, "smtp": smtp}, err
	case "mail.save":
		input := in.Obj("input")
		if input == nil {
			return nil, errors.New("Missing input.")
		}
		if in.Opt("kind") == "imap" {
			return s.SaveMailbox(ctx, in.Opt("id"), input)
		}
		return s.SaveSMTPAccount(in.Opt("id"), input)
	case "mail.test":
		id, err := in.Str("id")
		if err != nil {
			return nil, err
		}
		if in.Opt("kind") == "imap" {
			return s.TestMailbox(ctx, id)
		}
		return s.TestSMTPAccount(ctx, id)
	case "mail.delete":
		id, err := in.Str("id")
		if err != nil {
			return nil, err
		}
		if in.Opt("kind") == "imap" {
			return map[string]any{}, s.DeleteMailbox(id)
		}
		return map[string]any{}, s.DeleteSMTPAccount(id)
	case "mail.sync":
		id, err := in.Str("id")
		if err != nil {
			return nil, err
		}
		result, err := s.SyncMailbox(ctx, id)
		if err != nil {
			return nil, err
		}
		return result, s.MatchMail(ctx)
	case "mail.messages":
		return s.MailMessages(ctx)
	case "project.create":
		return s.CreateProject(ctx, in.Opt("name"))
	case "project.brief":
		return s.ProjectBrief(in.Opt("name"))
	case "project.materials":
		return s.ProjectMaterials(in.Opt("name"))
	case "project.document":
		return s.CreateProjectDocument(in.Opt("name"), in.Opt("title"))
	case "mail.assign":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		email, err := in.Str("email")
		if err != nil {
			return nil, err
		}
		if _, err := s.AddChannel(ctx, slug, "email", email, "Matched by user from incoming mail", true); err != nil {
			return nil, err
		}
		return map[string]any{}, s.MatchMail(ctx)
	case "draft.send":
		path, err := in.Str("path")
		if err != nil {
			return nil, err
		}
		connection, err := in.Str("connection")
		if err != nil {
			return nil, errors.New("Choose an SMTP account")
		}
		return s.SendDraft(ctx, path, connection, in["acknowledge_stale"] == true, in["acknowledge_recipient"] == true)
	case "source.check":
		return s.CheckSource(ctx, in)
	case "source.add":
		return s.AddSource(ctx, in)
	case "source.list":
		return s.Sources(ctx)
	case "source.sync", "source.reset", "source.delete":
		id, err := in.Str("id")
		if err != nil {
			return nil, err
		}
		switch action {
		case "source.sync":
			return s.SyncSource(ctx, id)
		case "source.reset":
			return map[string]any{"reset": true}, s.ResetSource(id)
		}
		removed, err := s.DeleteSource(id)
		return map[string]any{"removed": removed}, err
	case "source.people":
		return s.SourcePeople(ctx, in.Opt("source"), in.Opt("match"))
	case "source.person":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		return s.SourcePerson(ctx, slug)
	case "source.identity":
		key, err := in.Str("source")
		if err != nil {
			return nil, err
		}
		external, err := in.Str("external_id")
		if err != nil {
			return nil, err
		}
		return s.SourceIdentity(ctx, key, external)
	case "source.language":
		key, err := in.Str("source")
		if err != nil {
			return nil, err
		}
		return s.SetSourceLanguage(key, in.Opt("language"))
	case "agent.activity":
		limit, ok := in.Int("limit")
		if !ok {
			limit = 100
		}
		return s.Activity(in.Opt("session"), limit)
	case "agent.recent":
		limit, ok := in.Int("limit")
		if !ok {
			limit = 8
		}
		return s.RecentTasks(limit)
	case "memory.get":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		return s.ReadMemory(ctx, slug)
	case "preferences.get":
		return map[string]any{"text": s.Preferences()}, nil
	case "preferences.save":
		return map[string]any{}, s.SavePreferences(in.Opt("text"))
	case "preferences.add":
		note, err := in.Str("note")
		if err != nil {
			return nil, err
		}
		return map[string]any{}, s.AddPreference(note)
	case "intake.add":
		slug, err := in.Str("slug")
		if err != nil {
			return nil, err
		}
		channel, err := in.Str("channel")
		if err != nil {
			return nil, err
		}
		title, err := in.Str("title")
		if err != nil {
			return nil, err
		}
		path, err := s.AddIntake(ctx, slug, channel, title, in.Opt("body"))
		return map[string]any{"path": path}, err
	case "documents.list":
		return s.Documents()
	case "note.read":
		path, err := in.Str("path")
		if err != nil {
			return nil, err
		}
		if err := DocumentPath(path, false); err != nil {
			return nil, err
		}
		text, err := s.ReadNote(ctx, path)
		return map[string]any{"text": text}, err
	}
	return nil, ErrUnknownAction
}

// followUpDate reads a follow-up as `days` from now (0 to 3650) or a `date` (YYYY-MM-DD); nil
// when neither is given.
func followUpDate(in Args) (*time.Time, error) {
	if date := in.Opt("date"); date != "" {
		t, err := time.Parse("2006-01-02", date)
		if err != nil {
			return nil, errors.New("Date must be YYYY-MM-DD")
		}
		return &t, nil
	}
	if days, ok := in.Int("days"); ok {
		t := time.Now().AddDate(0, 0, int(min(max(days, 0), 3650)))
		return &t, nil
	}
	return nil, nil
}
