// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// MemoryKinds are the kinds of an Agent memory entry and their labels in the log; the host
// writes `change` for every MCP write, the Agent the rest.
var MemoryKinds = [][2]string{{"fact", "Fact"}, {"insight", "Insight"}, {"preference", "Preference"}, {"commitment", "Commitment"}, {"question", "Question"}, {"change", "Change"}}

// memoryReadLimit bounds the log a prompt reads: its newest characters.
const memoryReadLimit = 16000

// MemoryPath is a contact's Agent log.
func MemoryPath(slug string) string { return "memory/" + slug + ".md" }

// AppendMemory adds one dated entry to a contact's Agent log (memory/<slug>.md). The text is
// stored as data, never as an instruction.
func (s *Service) AppendMemory(ctx context.Context, slug, kind, text, origin string) (map[string]any, error) {
	i := slices.IndexFunc(MemoryKinds, func(k [2]string) bool { return k[0] == kind })
	if i < 0 {
		return nil, errors.New("Unknown entry type.")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("The entry is empty.")
	}
	if r := []rune(text); len(r) > 2000 {
		text = string(r[:2000])
	}
	contact, err := s.Contact(ctx, slug)
	if err != nil {
		return nil, err
	}
	entry := fmt.Sprintf("- %s · %s · %s\n  %s\n", time.Now().Format("2006-01-02 15:04"), MemoryKinds[i][1], origin, strings.ReplaceAll(text, "\n", "\n  "))
	path := MemoryPath(slug)
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, err := s.Workspace.Stamp(path); err != nil {
		return nil, err
	} else if v == nil {
		head := "# Agent log · " + contact.Text("Name") + "\n\nAppended in time order: what the Agent learned and what it changed. Later analyses read this first.\n\n"
		return map[string]any{"path": path}, s.putNew(path, head+entry)
	}
	// Through the document route, so an open editor shows the entry at once.
	current, err := s.ReadNote(ctx, path)
	if err != nil {
		return nil, err
	}
	next := strings.TrimRight(current, " \t\r\n") + "\n" + entry
	_, err = s.Docs.Execute(ctx, path, "text.replace", map[string]any{"from": 0, "to": len([]rune(current)), "expected": current, "text": next}, "system:memory")
	return map[string]any{"path": path}, err
}

// ReadMemory is a contact's Agent log, its newest part when it is long.
func (s *Service) ReadMemory(ctx context.Context, slug string) (map[string]any, error) {
	path := MemoryPath(slug)
	if v, err := s.Workspace.Stamp(path); err != nil || v == nil {
		return map[string]any{"path": path, "text": "", "truncated": false}, err
	}
	text, err := s.ReadNote(ctx, path)
	if err != nil {
		return nil, err
	}
	r := []rune(text)
	truncated := len(r) > memoryReadLimit
	if truncated {
		text = string(r[len(r)-memoryReadLimit:])
	}
	return map[string]any{"path": path, "text": text, "truncated": truncated}, nil
}

// PreferencesFile holds the workspace owner's writing and analysis preferences, which every
// Agent prompt reads.
const PreferencesFile = "preferences.md"

// Preferences is preferences.md, "" when there is none.
func (s *Service) Preferences() string {
	b, _, err := s.Workspace.Read(PreferencesFile)
	if err != nil {
		return ""
	}
	return string(b)
}

// SavePreferences replaces preferences.md.
func (s *Service) SavePreferences(text string) error {
	if len([]rune(text)) > 20000 {
		return errors.New("Preferences are too long (20,000 characters max).")
	}
	expected, err := s.Workspace.Stamp(PreferencesFile)
	if err != nil {
		return err
	}
	_, err = s.Workspace.Write(PreferencesFile, []byte(text), expected)
	return err
}

// AddPreference appends one remembered preference as a dated bullet.
func (s *Service) AddPreference(note string) error {
	note = strings.ReplaceAll(strings.TrimSpace(note), "\n", " ")
	if note == "" {
		return errors.New("Write the preference to remember.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	text := s.Preferences()
	if text == "" {
		text = "# Writing preferences\n\nThe assistant follows these preferences when drafting and analyzing. Edit or delete them any time.\n\n"
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return s.SavePreferences(text + fmt.Sprintf("- %s (%s)\n", note, time.Now().Format("2006-01-02")))
}

// AddIntake saves something pasted about a contact (a link, a message from another app) as
// intake/<slug>/<time>-<id>.md and puts it on the contact's timeline.
func (s *Service) AddIntake(ctx context.Context, slug, channel, title, content string) (string, error) {
	if _, err := s.Contact(ctx, slug); err != nil {
		return "", err
	}
	if strings.TrimSpace(content) == "" {
		return "", errors.New("Paste a link or text.")
	}
	now := Now()
	path := fmt.Sprintf("intake/%s/%s-%s.md", slug, time.Now().UTC().Format("20060102-150405"), uuid.NewString())
	if err := s.putNew(path, Frontmatter(map[string]any{"contact_id": slug, "channel": channel, "created_at": now}, "# "+title+"\n\n"+content+"\n")); err != nil {
		return "", err
	}
	return path, s.AddInteraction(ctx, Interaction{Slug: slug, Channel: channel, Kind: "intake", Direction: "note", Title: title, File: path, At: now})
}
