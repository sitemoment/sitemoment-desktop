// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// Outreach lists (lists/<id>.toml) select people worth contacting from the contacts and,
// optionally, one data source's people, including those not linked to a contact yet. Preparing
// a list drafts a message per person for review; sending stays a person's decision.

// ListDir holds the workspace's lists.
const ListDir = "lists"

// MessageChannels are the channels a message can go through: drafts, lists and interactions.
var MessageChannels = []string{"email", "x", "instagram", "wechat", "whatsapp", "tiktok", "facebook", "linkedin", "other"}

// Filter is one condition of a list. Field is `contact.<Field title>`, `role`, `attr.<key>`,
// `event.<type>`, `no_event.<type>`, `event_count.<type>`, `last_contacted` or `last_reply`; Op
// is eq, neq, contains, gt, gte, lt, lte, in, empty, not_empty, within_days and older_than_days
// (events and dates), never (dates), exists (events).
type Filter struct {
	Field string `toml:"field" json:"field"`
	Op    string `toml:"op" json:"op"`
	Value any    `toml:"value,omitempty" json:"value,omitempty"`
	// With event_count: only events of the last Days count (nil: all time).
	Days *int64 `toml:"days,omitempty" json:"days,omitempty"`
}

// ListSpec is a list's definition.
type ListSpec struct {
	ID          string `toml:"-" json:"id,omitempty"`
	Name        string `toml:"name" json:"name"`
	Description string `toml:"description" json:"description"`
	// A source key: its people, linked or not, are the candidates instead of the contacts.
	Source string `toml:"source" json:"source"`
	// The purpose playbook drafts are prepared with (default: outreach).
	Playbook string   `toml:"playbook" json:"playbook"`
	Context  string   `toml:"context" json:"context"`
	Channel  string   `toml:"channel" json:"channel"`
	Filters  []Filter `toml:"filters" json:"filters"`
}

// Event is one source event of a person: its type and when it happened (RFC 3339).
type Event struct{ Type, At string }

// Member is a list candidate: a contact, a source person, or both when linked.
type Member struct {
	// Key is stable: contact:<slug>, or source:<key>:<external id>.
	Key        string         `json:"key"`
	Name       string         `json:"name"`
	Email      string         `json:"email"`
	Contact    string         `json:"contact,omitempty"`
	Identity   [2]string      `json:"-"` // source key and external id, for a source member
	Values     map[string]any `json:"-"` // the contact's fields, by title
	Role       Role           `json:"role,omitempty"`
	Stage      string         `json:"stage"`
	Attributes map[string]any `json:"attributes"`
	Events     []Event        `json:"-"`
	Suppressed bool           `json:"suppressed"`
	// Evidence says why the member matched, one line per filter ("why now").
	Evidence []string `json:"evidence"`
}

func filterText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func filterNumber(v any) (float64, bool) {
	switch v := v.(type) {
	case float64:
		return v, true
	case int64:
		return float64(v), true
	case int:
		return float64(v), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	}
	return 0, false
}

func compare(actual any, op string, expected any) bool {
	empty := actual == nil || strings.TrimSpace(filterText(actual)) == ""
	switch op {
	case "empty":
		return empty
	case "not_empty":
		return !empty
	case "eq":
		return !empty && strings.EqualFold(filterText(actual), filterText(expected))
	case "neq":
		return empty || !strings.EqualFold(filterText(actual), filterText(expected))
	case "contains":
		return strings.Contains(strings.ToLower(filterText(actual)), strings.ToLower(filterText(expected)))
	case "in":
		items, _ := expected.([]any)
		return slices.ContainsFunc(items, func(e any) bool { return strings.EqualFold(filterText(actual), filterText(e)) })
	case "gt", "gte", "lt", "lte":
		a, ok1 := filterNumber(actual)
		b, ok2 := filterNumber(expected)
		if !ok1 || !ok2 {
			return false
		}
		switch op {
		case "gt":
			return a > b
		case "gte":
			return a >= b
		case "lt":
			return a < b
		}
		return a <= b
	}
	return false
}

// filterDays is a filter's day count, 30 when it has none.
func filterDays(v any) int64 {
	f, ok := filterNumber(v)
	if !ok {
		return 30
	}
	return int64(math.Max(f, 0))
}

func parseTime(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

// Check reports whether member satisfies the filter and, when it does, a short reason. roles
// gives a stage's role; label gives an attribute key's or event type's display name.
func (f Filter) Check(m Member, roles func(string) (Role, bool), label func(string) string) (string, bool) {
	now := time.Now()
	if name, ok := strings.CutPrefix(f.Field, "contact."); ok {
		actual := m.Values[name]
		return fmt.Sprintf("%s: %s", name, filterText(actual)), compare(actual, f.Op, f.Value)
	}
	if key, ok := strings.CutPrefix(f.Field, "attr."); ok {
		actual := m.Attributes[key]
		return fmt.Sprintf("%s = %s", label(key), filterText(actual)), compare(actual, f.Op, f.Value)
	}
	if f.Field == "role" {
		var role any
		if r, ok := roles(m.Stage); ok {
			role = string(r)
		}
		op := f.Op
		if op != "eq" && op != "in" {
			op = "in"
		}
		stage := m.Stage
		if stage == "" {
			stage = "Not contacted"
		}
		return "Stage: " + stage, compare(role, op, f.Value)
	}
	if kind, ok := strings.CutPrefix(f.Field, "event."); ok {
		name, days := label(kind), filterDays(f.Value)
		var latest time.Time
		for _, e := range m.Events {
			if t, ok := parseTime(e.At); ok && e.Type == kind && t.After(latest) {
				latest = t
			}
		}
		if latest.IsZero() {
			return "", false
		}
		window := time.Duration(days) * 24 * time.Hour
		switch f.Op {
		case "within_days":
			return fmt.Sprintf("“%s” in the last %d days", name, days), now.Sub(latest) <= window
		case "older_than_days":
			return fmt.Sprintf("“%s” more than %d days ago", name, days), now.Sub(latest) > window
		case "exists", "not_empty":
			return fmt.Sprintf("Has “%s”", name), true
		}
		return "", false
	}
	if kind, ok := strings.CutPrefix(f.Field, "event_count."); ok {
		var since time.Time
		if f.Days != nil && *f.Days > 0 {
			since = now.Add(-time.Duration(*f.Days) * 24 * time.Hour)
		}
		count := 0
		for _, e := range m.Events {
			if e.Type != kind {
				continue
			}
			if t, ok := parseTime(e.At); since.IsZero() || ok && !t.Before(since) {
				count++
			}
		}
		target, ok := filterNumber(f.Value)
		if !ok {
			target = 1
		}
		n := float64(count)
		hit := n >= target
		switch f.Op {
		case "gt":
			hit = n > target
		case "lte":
			hit = n <= target
		case "lt":
			hit = n < target
		case "eq":
			hit = n == target
		}
		times := "times"
		if count == 1 {
			times = "time"
		}
		window := ""
		if f.Days != nil && *f.Days > 0 {
			window = fmt.Sprintf(" in the last %d days", *f.Days)
		}
		return fmt.Sprintf("“%s” %d %s%s", label(kind), count, times, window), hit
	}
	if kind, ok := strings.CutPrefix(f.Field, "no_event."); ok {
		return fmt.Sprintf("No “%s”", label(kind)), !slices.ContainsFunc(m.Events, func(e Event) bool { return e.Type == kind })
	}
	if f.Field == "last_contacted" || f.Field == "last_reply" {
		name := map[string]string{"last_contacted": "Last contacted", "last_reply": "Last reply"}[f.Field]
		value, _ := m.Values[name].(string)
		at, ok := parseTime(value)
		days := filterDays(f.Value)
		window := time.Duration(days) * 24 * time.Hour
		switch {
		case !ok && (f.Op == "never" || f.Op == "older_than_days"):
			return name + ": never", true
		case ok && f.Op == "older_than_days" && now.Sub(at) > window:
			return fmt.Sprintf("%s more than %d days ago", name, days), true
		case ok && f.Op == "within_days" && now.Sub(at) <= window:
			return fmt.Sprintf("%s within %d days", name, days), true
		}
	}
	return "", false
}

// Validate checks a list's name, channel and filter fields.
func (l *ListSpec) Validate() error {
	if strings.TrimSpace(l.Name) == "" {
		return errors.New("The list needs a name.")
	}
	if l.Channel == "" {
		l.Channel = "email"
	}
	if !slices.Contains(MessageChannels, l.Channel) {
		return errors.New("Invalid list channel.")
	}
	for _, f := range l.Filters {
		known := f.Field == "role" || f.Field == "last_contacted" || f.Field == "last_reply"
		for _, prefix := range []string{"contact.", "attr.", "event.", "no_event.", "event_count."} {
			known = known || strings.HasPrefix(f.Field, prefix)
		}
		if !known {
			return fmt.Errorf("Unknown filter field: %s", f.Field)
		}
	}
	return nil
}

// Select keeps the members every filter holds for, each with its evidence. Suppressed people and
// those in a Do not contact stage never match.
func (l *ListSpec) Select(members []Member, roles func(string) (Role, bool), label func(string) string) []Member {
	out := []Member{}
	for _, m := range members {
		if m.Suppressed || m.Role == RoleSuppressed {
			continue
		}
		evidence, ok := make([]string, 0, len(l.Filters)), true
		for _, f := range l.Filters {
			var reason string
			if reason, ok = f.Check(m, roles, label); !ok {
				break
			}
			evidence = append(evidence, reason)
		}
		if ok {
			m.Evidence = evidence
			out = append(out, m)
		}
	}
	return out
}

// ParseList reads lists/<id>.toml.
func ParseList(id string, text []byte) (ListSpec, error) {
	var l ListSpec
	if err := toml.Unmarshal(text, &l); err != nil {
		return l, fmt.Errorf("List %s is invalid: %w", id, err)
	}
	l.ID = id
	return l, l.Validate()
}

// ValidListID is a list id: lower-case letters, digits and -, at most 64.
func ValidListID(id string) bool {
	return id != "" && len(id) <= 64 && strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789-") == ""
}

// Lists are the workspace's lists, by file name.
func (w *Workspace) Lists() ([]ListSpec, error) {
	dir, err := w.File(ListDir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".toml") && ValidListID(strings.TrimSuffix(e.Name(), ".toml")) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	lists := make([]ListSpec, 0, len(names))
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		l, err := ParseList(strings.TrimSuffix(name, ".toml"), b)
		if err != nil {
			return nil, err
		}
		lists = append(lists, l)
	}
	return lists, nil
}

// SaveList writes lists/<id>.toml.
func (w *Workspace) SaveList(l ListSpec) error {
	if !ValidListID(l.ID) {
		return errors.New("A list ID may contain only lowercase letters, digits and -.")
	}
	if err := l.Validate(); err != nil {
		return err
	}
	b, err := toml.Marshal(l)
	if err != nil {
		return err
	}
	p, err := w.File(ListDir + "/" + l.ID + ".toml")
	if err != nil {
		return err
	}
	return WriteFileAtomic(p, b)
}

// DeleteList removes lists/<id>.toml.
func (w *Workspace) DeleteList(id string) error {
	if !ValidListID(id) {
		return errors.New("Invalid list.")
	}
	p, err := w.File(ListDir + "/" + id + ".toml")
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// WriteFileAtomic replaces path with b: written beside it, then renamed over it.
func WriteFileAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
