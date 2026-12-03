// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
)

// Merging two contacts that are the same person. The winner keeps its identity; the loser's
// channels, timeline, source identities, drafts, intake notes, dossier text, Agent memory and
// list state move to it, its empty fields are filled, and the loser's row is removed.

// mergeManaged are fields the app manages, never copied across.
var mergeManaged = []string{"Slug", "Name", "AI summary"}

func emptyValue(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(v) == ""
	case []any:
		return len(v) == 0
	}
	return false
}

// filesUnder are the Markdown files directly in dir.
func (s *Service) filesUnder(dir string) []string {
	base, err := s.Workspace.File(dir)
	if err != nil {
		return nil
	}
	entries, _ := os.ReadDir(base)
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".md") && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, dir+"/"+e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// MergePreview says what merging loser into winner would move, for the confirmation.
func (s *Service) MergePreview(ctx context.Context, winner, loser string) (map[string]any, error) {
	if winner == loser {
		return nil, errors.New("Can't merge a contact with itself.")
	}
	w, err := s.Contact(ctx, winner)
	if err != nil {
		return nil, err
	}
	l, err := s.Contact(ctx, loser)
	if err != nil {
		return nil, err
	}
	count := func(table string) (int, error) {
		rows, err := s.Rows(ctx, table)
		n := 0
		for _, r := range rows {
			if r.Text("Contact") == loser {
				n++
			}
		}
		return n, err
	}
	out := map[string]any{"winner": w.Text("Name"), "loser": l.Text("Name"),
		"drafts": len(s.filesUnder("drafts/" + loser)), "intake": len(s.filesUnder("intake/" + loser))}
	for _, table := range []string{"channels", "interactions", "identities"} {
		if out[table], err = count(table); err != nil {
			return nil, err
		}
	}
	fill := []string{}
	for k, v := range l.Values {
		if !slices.Contains(mergeManaged, k) && !emptyValue(v) && emptyValue(w.Values[k]) {
			fill = append(fill, k)
		}
	}
	sort.Strings(fill)
	out["fill"] = fill
	return out, nil
}

// moveNote moves a Markdown file to `to` (or to-2.md, … when taken), with contact_id in its
// front matter rewritten to winner.
func (s *Service) moveNote(ctx context.Context, from, to, winner string) (string, error) {
	text, err := s.ReadNote(ctx, from)
	if err != nil {
		return "", err
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "contact_id:") {
			b, _ := json.Marshal(winner)
			lines[i] = "contact_id: " + string(b)
		}
	}
	target := to
	for n := 2; ; n++ {
		v, err := s.Workspace.Stamp(target)
		if err != nil {
			return "", err
		}
		if v == nil {
			break
		}
		target = fmt.Sprintf("%s-%d.md", strings.TrimSuffix(to, ".md"), n)
	}
	if _, err := s.Workspace.Write(target, []byte(strings.Join(lines, "\n")), nil); err != nil {
		return "", err
	}
	p, err := s.Workspace.File(from)
	if err != nil {
		return "", err
	}
	return target, os.Remove(p)
}

// MergeContacts merges loser into winner.
func (s *Service) MergeContacts(ctx context.Context, winner, loser string) (map[string]any, error) {
	preview, err := s.MergePreview(ctx, winner, loser)
	if err != nil {
		return nil, err
	}
	w, _ := s.Contact(ctx, winner)
	l, _ := s.Contact(ctx, loser)
	timeOf := func(v any) time.Time { t, _ := time.Parse(time.RFC3339, filterString(v)); return t }

	// 1. Fields: fill the empty ones, and keep the latest contact dates.
	values := map[string]any{}
	for k, v := range l.Values {
		if slices.Contains(mergeManaged, k) || emptyValue(v) {
			continue
		}
		if k == "Last contacted" || k == "Last reply" {
			if timeOf(v).After(timeOf(w.Values[k])) {
				values[k] = v
			}
		} else if emptyValue(w.Values[k]) {
			values[k] = v
		}
	}
	if len(values) > 0 {
		if err := s.WriteRows(ctx, "contacts", []Row{{ID: w.ID, Values: values}}, "system:merge"); err != nil {
			return nil, err
		}
	}

	// 2. Files: drafts and intake notes move under the winner.
	moved := map[string]string{}
	for _, folder := range []string{"drafts", "intake"} {
		for _, from := range s.filesUnder(folder + "/" + loser) {
			to, err := s.moveNote(ctx, from, folder+"/"+winner+"/"+filepath.Base(from), winner)
			if err != nil {
				return nil, err
			}
			moved[from] = to
		}
	}

	// 3. Rows that point at the loser: channels (without duplicates), timeline, identities.
	channels, err := s.Rows(ctx, "channels")
	if err != nil {
		return nil, err
	}
	var channelUpdates []Row
	var channelDeletes []int64
	for _, c := range channels {
		if c.Text("Contact") != loser {
			continue
		}
		if slices.ContainsFunc(channels, func(o Row) bool {
			return o.Text("Contact") == winner && o.Text("Kind") == c.Text("Kind") && strings.EqualFold(o.Text("Value"), c.Text("Value"))
		}) {
			channelDeletes = append(channelDeletes, c.ID)
		} else {
			channelUpdates = append(channelUpdates, Row{ID: c.ID, Values: map[string]any{"Contact": winner}})
		}
	}
	if err := s.WriteRows(ctx, "channels", channelUpdates, "system:merge"); err != nil {
		return nil, err
	}
	for _, table := range []string{"interactions", "identities"} {
		rows, err := s.Rows(ctx, table)
		if err != nil {
			return nil, err
		}
		var updates []Row
		for _, r := range rows {
			if r.Text("Contact") != loser {
				continue
			}
			v := map[string]any{"Contact": winner}
			if to, ok := moved[r.Text("File")]; ok && table == "interactions" {
				v["File"] = to
			}
			updates = append(updates, Row{ID: r.ID, Values: v})
		}
		if err := s.WriteRows(ctx, table, updates, "system:merge"); err != nil {
			return nil, err
		}
	}

	// 4. Dossier: the loser's text goes under the winner's, with a dated heading.
	wd, ld := "people/"+winner+".md", "people/"+loser+".md"
	if v, err := s.Workspace.Stamp(ld); err != nil {
		return nil, err
	} else if v != nil {
		loserText, err := s.ReadNote(ctx, ld)
		if err != nil {
			return nil, err
		}
		if extra := strings.TrimSpace(Body(loserText)); extra != "" {
			if err := s.EnsureDossier(winner, w.Text("Name"), w.Text("Affiliation"), w.Text("Hook"), w.Text("Campaign")); err != nil {
				return nil, err
			}
			current, err := s.ReadNote(ctx, wd)
			if err != nil {
				return nil, err
			}
			merged := strings.TrimRight(current, " \t\r\n") + "\n\n## Merged from " + l.Text("Name") + " (" + Now()[:10] + ")\n\n" + extra + "\n"
			if _, err := s.Docs.Execute(ctx, wd, "text.replace", map[string]any{"from": 0, "to": len([]rune(current)), "expected": current, "text": merged}, "system:merge"); err != nil {
				return nil, err
			}
		}
		if err := s.removeFile(ld); err != nil {
			return nil, err
		}
	}

	// 4b. Agent memory: the loser's entries join the winner's log.
	lm := MemoryPath(loser)
	if v, err := s.Workspace.Stamp(lm); err != nil {
		return nil, err
	} else if v != nil {
		text, err := s.ReadNote(ctx, lm)
		if err != nil {
			return nil, err
		}
		lines := strings.Split(text, "\n")
		i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "- ") })
		if i >= 0 {
			if entries := strings.Join(lines[i:], "\n"); strings.TrimSpace(entries) != "" {
				if _, err := s.AppendMemory(ctx, winner, "change", "Merged the log of "+l.Text("Name")+":\n"+entries, "System"); err != nil {
					return nil, err
				}
			}
		}
		if err := s.removeFile(lm); err != nil {
			return nil, err
		}
	}

	// 5. The app's own state: list members and Agent sessions follow; moved drafts lose their
	// approval and must be approved again before sending.
	for _, q := range []string{`UPDATE outreach_list_items SET contact = ?3 WHERE workspace = ?1 AND contact = ?2`, `UPDATE outreach_agent_sessions SET contact = ?3 WHERE workspace = ?1 AND contact = ?2`} {
		if _, err := s.DB.Exec(q, s.Workspace.Root, loser, winner); err != nil {
			return nil, err
		}
	}
	for from, to := range moved {
		if err := s.clearApproval(from); err != nil {
			return nil, err
		}
		if strings.HasPrefix(to, "drafts/") {
			note, err := s.ReadNote(ctx, to)
			if err != nil {
				return nil, err
			}
			if Metadata(note)["status"] == "approved" {
				if _, err := s.Docs.Execute(ctx, to, "property.set", map[string]any{"key": "status", "value": "draft"}, "system:merge"); err != nil {
					return nil, err
				}
			}
		}
	}

	// 6. Duplicate channels and the loser's row go.
	channelTable, err := s.Table(ctx, "channels")
	if err != nil {
		return nil, err
	}
	contactsTable, err := s.Table(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	var steps []kitpool.Step
	for _, id := range channelDeletes {
		steps = append(steps, kitpool.Step{Command: "table.records.delete", Params: map[string]any{"tableId": channelTable.ID, "recordId": id}})
	}
	steps = append(steps, kitpool.Step{Command: "table.records.delete", Params: map[string]any{"tableId": contactsTable.ID, "recordId": l.ID}})
	if _, err := s.Docs.Run(ctx, core.ContactsFile, steps, "system:merge"); err != nil {
		return nil, err
	}
	s.Docs.Emit("workspace-changed", map[string]any{"root": s.Workspace.Root})
	return map[string]any{"merged": loser, "into": winner, "moved": preview}, nil
}

func (s *Service) removeFile(rel string) error {
	p, err := s.Workspace.File(rel)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

func filterString(v any) string { s, _ := v.(string); return s }
