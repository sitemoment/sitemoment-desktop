// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
)

// sentStatuses are the statuses of a draft that went out, or may have: it never changes again.
var sentStatuses = []any{"sent", "sending", "uncertain"}

// SaveDraft writes a message draft for a contact: a new one (drafts/<slug>/<time>-<channel>-<id>.md)
// or, with `path`, a rewrite of an unsent one. The Agent's first wording stays in ai_original
// after a person edits it, and a draft keeps the outreach list it was prepared for.
func (s *Service) SaveDraft(ctx context.Context, in Args, agent bool) (Draft, error) {
	slug, err := in.Str("contact_id")
	if err != nil {
		return Draft{}, err
	}
	contact, err := s.Contact(ctx, slug)
	if err != nil {
		return Draft{}, err
	}
	channel := in.Opt("channel")
	if channel == "" {
		channel = "email"
	}
	if !slices.Contains(MessageChannels, channel) {
		return Draft{}, errors.New("Invalid channel.")
	}
	body, ok := in["body"].(string)
	if !ok {
		return Draft{}, errors.New("Missing body.")
	}
	path := in.Opt("path")
	if path == "" {
		path = fmt.Sprintf("drafts/%s/%s-%s-%s.md", slug, time.Now().UTC().Format("20060102-150405"), channel, uuid.NewString()[:8])
	}
	if !strings.HasPrefix(path, "drafts/"+slug+"/") || !strings.HasSuffix(path, ".md") || strings.Count(path, "/") != 2 {
		return Draft{}, errors.New("The draft path doesn't match the contact.")
	}
	to, ok := in["to"].(string)
	if !ok {
		to = contact.Text("Email")
	}
	createdBy := in.Opt("created_by")
	if createdBy == "" {
		createdBy = map[bool]string{true: "agent", false: "me"}[agent]
	}
	meta := map[string]any{"contact_id": slug, "channel": channel, "to": to, "subject": in.Opt("subject"), "status": "draft", "created_by": createdBy, "created_at": Now(), "in_reply_to": in.Opt("in_reply_to")}
	origin := map[bool]string{true: "system:agent", false: "system:drafts"}[agent]
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, err := s.Workspace.Stamp(path); err != nil {
		return Draft{}, err
	} else if v == nil {
		if agent {
			meta["ai_original"] = body
		}
		if _, err := s.Workspace.Write(path, []byte(Frontmatter(meta, body)), nil); err != nil {
			return Draft{}, err
		}
		return Draft{Path: path, Metadata: meta, Body: body}, nil
	}
	old, err := s.ReadNote(ctx, path)
	if err != nil {
		return Draft{}, err
	}
	previous := Metadata(old)
	if slices.Contains(sentStatuses, previous["status"]) {
		return Draft{}, errors.New("Drafts that were sent, or whose send status is uncertain, can't be rewritten.")
	}
	if agent && previous["status"] != "draft" {
		return Draft{}, errors.New("The Agent can't edit an approved draft.")
	}
	meta["created_at"] = previous["created_at"]
	if original, ok := previous["ai_original"].(string); ok {
		meta["ai_original"] = original
	} else if agent {
		meta["ai_original"] = body
	}
	// The outreach list is the host's: an edit keeps it, and with it the list's daily limit.
	if list, _ := previous["list"].(string); list != "" {
		meta["list"] = list
	}
	if _, err := s.Docs.Execute(ctx, path, "text.replace", map[string]any{"from": 0, "to": len([]rune(old)), "expected": old, "text": Frontmatter(meta, body)}, origin); err != nil {
		return Draft{}, err
	}
	return Draft{Path: path, Metadata: meta, Body: body}, nil
}

// draftPath checks a draft's path.
func draftPath(path string) error {
	if !strings.HasPrefix(path, "drafts/") || !strings.HasSuffix(path, ".md") || DocumentPath(path, false) != nil {
		return errors.New("Invalid draft path.")
	}
	return nil
}

// SetDraftStatus approves a draft, discards it, or takes it back to a draft. An approval is of
// the file's current version: an edit after it needs a new one.
func (s *Service) SetDraftStatus(ctx context.Context, path, status string) error {
	if draftPath(path) != nil || !slices.Contains([]string{"approved", "discarded", "draft"}, status) {
		return errors.New("Invalid draft action.")
	}
	text, err := s.ReadNote(ctx, path)
	if err != nil {
		return err
	}
	if slices.Contains(sentStatuses, Metadata(text)["status"]) {
		return errors.New("This draft was sent or its send status is uncertain; it can't be changed.")
	}
	if _, err := s.Docs.Execute(ctx, path, "property.set", map[string]any{"key": "status", "value": status}, "system:drafts"); err != nil {
		return err
	}
	if status != "approved" {
		return s.clearApproval(path)
	}
	version, err := s.Workspace.Stamp(path)
	if err != nil || version == nil {
		return fmt.Errorf("The approved draft can't be read: %v", err)
	}
	_, err = s.DB.Exec(`INSERT INTO outreach_approvals(workspace, path, hash) VALUES(?, ?, ?) ON CONFLICT(workspace, path) DO UPDATE SET hash = excluded.hash`, s.Workspace.Root, path, *version)
	return err
}

func (s *Service) clearApproval(path string) error {
	_, err := s.DB.Exec(`DELETE FROM outreach_approvals WHERE workspace = ? AND path = ?`, s.Workspace.Root, path)
	return err
}

// approved reports whether the draft's current version is the one approved.
func (s *Service) approved(path string) (bool, error) {
	var hash string
	if err := s.DB.QueryRow(`SELECT hash FROM outreach_approvals WHERE workspace = ? AND path = ?`, s.Workspace.Root, path).Scan(&hash); err != nil {
		return false, nil
	}
	version, err := s.Workspace.Stamp(path)
	return err == nil && version != nil && *version == hash, err
}

// MarkSent records that a person sent an approved non-email draft themselves (copy, then send
// in the other app): the draft is sent, the timeline has the message, and a follow-up is due.
func (s *Service) MarkSent(ctx context.Context, path string, acknowledgeStale bool) error {
	if err := draftPath(path); err != nil {
		return err
	}
	note, err := s.ReadNote(ctx, path)
	if err != nil {
		return err
	}
	meta := Metadata(note)
	if meta["channel"] == "email" {
		return errors.New("Mail must be recorded through the send action.")
	}
	if meta["status"] == "sent" {
		return nil
	}
	if ok, err := s.approved(path); err != nil {
		return err
	} else if meta["status"] != "approved" || !ok {
		return errors.New("Save and approve the current version first.")
	}
	if err := s.OutreachGuard(ctx, meta); err != nil {
		return err
	}
	if err := s.StaleGuard(ctx, meta, acknowledgeStale); err != nil {
		return err
	}
	if err := PlaceholderGuard(Body(note)); err != nil {
		return err
	}
	if _, err := s.Docs.Execute(ctx, path, "property.set", map[string]any{"key": "status", "value": "sent"}, "system:drafts"); err != nil {
		return err
	}
	if err := s.recordOutreach(path, meta); err != nil {
		return err
	}
	slug, _ := meta["contact_id"].(string)
	channel, _ := meta["channel"].(string)
	title, _ := meta["subject"].(string)
	if title == "" {
		title = "Sent manually"
	}
	if err := s.AddInteraction(ctx, Interaction{Slug: slug, Channel: channel, Kind: "message", Direction: "out", Title: title, File: path, MessageID: "manual:" + path, At: Now()}); err != nil {
		return err
	}
	if err := s.scheduleFollowUp(ctx, slug); err != nil {
		return err
	}
	return s.clearApproval(path)
}

var placeholder = regexp.MustCompile(`(?i)\{\{[^}]*\}\}|\[(姓名|名字|公司|name|first ?name|last ?name|full ?name|company)\]`)

// PlaceholderGuard refuses a message that still has a template placeholder such as {{name}} or
// [Name], or the Chinese ones Chinese templates use.
func PlaceholderGuard(body string) error {
	if m := placeholder.FindString(body); m != "" {
		return fmt.Errorf("The message still has an unreplaced placeholder “%s”. Edit it and approve again.", m)
	}
	return nil
}

// SuppressionFile lists addresses never to contact, one per line; `#` starts a comment.
const SuppressionFile = "suppression.txt"

// Suppression is the do-not-contact list, lower-cased.
func (s *Service) Suppression() ([]string, error) {
	p, err := s.Workspace.File(SuppressionFile)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.ToLower(strings.TrimSpace(line)); line != "" {
			out = append(out, line)
		}
	}
	return out, nil
}

// OutreachGuard refuses a message while sending is paused, to a do-not-contact address or
// contact, and a list's message over the daily limit.
func (s *Service) OutreachGuard(ctx context.Context, meta map[string]any) error {
	if s.Settings()["sendingPaused"] == true {
		return errors.New("All sending is paused. Resume it in Settings → Assistant.")
	}
	config, err := s.config()
	if err != nil {
		return err
	}
	suppressed, err := s.Suppression()
	if err != nil {
		return err
	}
	if to, _ := meta["to"].(string); slices.ContainsFunc(suppressed, func(a string) bool { return strings.Contains(strings.ToLower(to), a) }) {
		return fmt.Errorf("The recipient is on the do-not-contact list (%s) and can't be sent to.", SuppressionFile)
	}
	if slug, _ := meta["contact_id"].(string); slug != "" {
		if contact, err := s.Contact(ctx, slug); err == nil {
			if role, _ := config.RoleOf(contact.Text("Stage")); role == core.RoleSuppressed {
				return errors.New("This contact's stage is Do not contact; it can't be sent to.")
			}
		}
	}
	if list, _ := meta["list"].(string); list != "" {
		sent, err := s.SentToday()
		if err != nil {
			return err
		}
		if sent >= config.Outreach.DailyLimit {
			return fmt.Errorf("%d list messages were sent today, reaching the daily limit of %d. Adjust it under [outreach] in %s.", sent, config.Outreach.DailyLimit, core.ConfigFile)
		}
	}
	return nil
}

// SentToday counts the list messages sent since local midnight.
func (s *Service) SentToday() (int, error) {
	y, m, d := time.Now().Date()
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM outreach_sends WHERE workspace = ? AND at >= ?`, s.Workspace.Root, time.Date(y, m, d, 0, 0, 0, 0, time.Local).UnixMilli()).Scan(&n)
	return n, err
}

func (s *Service) recordOutreach(path string, meta map[string]any) error {
	if list, _ := meta["list"].(string); list == "" {
		return nil
	}
	_, err := s.DB.Exec(`INSERT OR IGNORE INTO outreach_sends(workspace, path, at) VALUES(?, ?, ?)`, s.Workspace.Root, path, time.Now().UnixMilli())
	return err
}

// StaleGuard refuses a draft made before the person's latest message, unless acknowledged: the
// newer message may change what the draft should say.
func (s *Service) StaleGuard(ctx context.Context, meta map[string]any, acknowledged bool) error {
	slug, _ := meta["contact_id"].(string)
	if acknowledged || slug == "" {
		return nil
	}
	contact, err := s.Contact(ctx, slug)
	if err != nil {
		return nil
	}
	created, _ := meta["created_at"].(string)
	reply, err1 := time.Parse(time.RFC3339, contact.Text("Last reply"))
	made, err2 := time.Parse(time.RFC3339, created)
	if err1 == nil && err2 == nil && reply.After(made) {
		return errors.New("They wrote again after this draft was created. Read the latest message and make sure the draft still fits before sending.")
	}
	return nil
}

// scheduleFollowUp makes a contact due again after a message: in their Keep in touch days, else
// the app's follow-up days.
func (s *Service) scheduleFollowUp(ctx context.Context, slug string) error {
	days := 7
	if v, ok := s.Settings()["followupDays"].(float64); ok {
		days = int(v)
	} else if v, ok := s.Settings()["followupDays"].(int); ok {
		days = v
	}
	if contact, err := s.Contact(ctx, slug); err == nil {
		switch v := contact.Values["Keep in touch"].(type) {
		case float64:
			if v >= 0.5 {
				days = int(v + 0.5)
			}
		}
	}
	at := time.Now().AddDate(0, 0, max(days, 1))
	return s.SetFollowUp(ctx, slug, &at)
}
