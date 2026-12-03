// SPDX-License-Identifier: AGPL-3.0-or-later

// Package core is the workspace: its folder, its files, its configuration and its templates.
package core

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// ConfigFile and PlaybookDir are the workspace's configuration and analysis playbooks. Business
// specifics live there, not in code: stage names, extra contact fields, campaign choices, the AI
// summary prompt, analysis purposes and business contexts. Code relies only on stage roles.
const (
	ConfigFile  = "outreachdex.toml"
	PlaybookDir = "playbooks"
)

// Role is what a stage means to the app.
type Role string

const (
	RoleOpen       Role = "open"       // not contacted yet
	RoleWaiting    Role = "waiting"    // we wrote; waiting for their reply
	RoleActive     Role = "active"     // they replied, or work is in progress
	RoleClosed     Role = "closed"     // paused or resolved
	RoleSuppressed Role = "suppressed" // do not contact
)

type Stage struct {
	Label string `toml:"label" json:"label"`
	Role  Role   `toml:"role" json:"role"`
}

type ContactSettings struct {
	Campaigns     []string `toml:"campaigns" json:"campaigns"`
	SummaryPrompt string   `toml:"summary_prompt" json:"summary_prompt"`
}

type OutreachSettings struct {
	// Most list messages sent per day (email sends and manual "mark sent" together).
	DailyLimit int `toml:"daily_limit" json:"daily_limit"`
}

type FieldSpec struct {
	Title   string   `toml:"title" json:"title"`
	Kind    string   `toml:"type" json:"type"`
	Options []string `toml:"options" json:"options"`
}

type Config struct {
	Version  int              `toml:"version" json:"version"`
	Template string           `toml:"template" json:"template"`
	Stages   []Stage          `toml:"stages" json:"stages"`
	Contacts ContactSettings  `toml:"contacts" json:"contacts"`
	Fields   []FieldSpec      `toml:"fields" json:"fields"`
	Outreach OutreachSettings `toml:"outreach" json:"outreach"`
}

//go:embed templates
var templates embed.FS

type Template struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

var Templates = []Template{
	{"blank", "Blank", "General stages and analysis purposes for any one-to-one relationship."},
	{"expert-outreach", "Expert outreach", "Research, first contact and follow-up with academics or industry experts."},
	{"user-relationships", "Product user relationships", "Understand product users' goals and feedback, and follow up on issues and check-ins."},
}

func template(id string) (Template, error) {
	for _, t := range Templates {
		if t.ID == id {
			return t, nil
		}
	}
	return Template{}, fmt.Errorf("Unknown workspace template: %s", id)
}

// TemplateConfig is a bundled template's configuration.
func TemplateConfig(id string) (*Config, error) {
	if _, err := template(id); err != nil {
		return nil, err
	}
	text, err := templates.ReadFile("templates/" + id + "/" + ConfigFile)
	if err != nil {
		return nil, err
	}
	return ParseConfig(text)
}

func ParseConfig(text []byte) (*Config, error) {
	c := Config{Outreach: OutreachSettings{DailyLimit: 20}}
	if err := toml.Unmarshal(text, &c); err != nil {
		return nil, fmt.Errorf("%s is invalid: %w", ConfigFile, err)
	}
	if len(c.Stages) == 0 {
		return nil, fmt.Errorf("%s needs at least one stage.", ConfigFile)
	}
	for _, role := range []Role{RoleOpen, RoleWaiting, RoleActive} {
		if c.first(role) == nil {
			return nil, fmt.Errorf("%s needs at least one stage with role = %q.", ConfigFile, role)
		}
	}
	seen := map[string]bool{}
	for _, s := range c.Stages {
		if strings.TrimSpace(s.Label) == "" || seen[s.Label] {
			return nil, fmt.Errorf("Stage names in %s can't be empty or repeated.", ConfigFile)
		}
		seen[s.Label] = true
	}
	return &c, nil
}

func (c *Config) first(role Role) *Stage {
	for i := range c.Stages {
		if c.Stages[i].Role == role {
			return &c.Stages[i]
		}
	}
	return nil
}

// First is the first stage with role; validation guarantees open, waiting and active exist.
func (c *Config) First(role Role) string {
	if s := c.first(role); s != nil {
		return s.Label
	}
	return c.Stages[0].Label
}

// RoleOf is the role of the stage labelled label, and whether there is one.
func (c *Config) RoleOf(label string) (Role, bool) {
	for _, s := range c.Stages {
		if s.Label == label {
			return s.Role, true
		}
	}
	return "", false
}

// InitialStage is the stage new contacts start in.
func (c *Config) InitialStage() string { return c.First(RoleOpen) }

func (c *Config) Labels() []string {
	labels := make([]string, len(c.Stages))
	for i, s := range c.Stages {
		labels[i] = s.Label
	}
	return labels
}

// LoadConfig reads the workspace's configuration.
func (w *Workspace) LoadConfig() (*Config, error) {
	p, err := w.File(ConfigFile)
	if err != nil {
		return nil, err
	}
	text, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	return ParseConfig(text)
}

// installTemplate writes the template's configuration and playbooks into a new workspace.
func (w *Workspace) installTemplate(id string) error {
	if _, err := template(id); err != nil {
		return err
	}
	config, err := templates.ReadFile("templates/" + id + "/" + ConfigFile)
	if err != nil {
		return err
	}
	if err := w.writeNew(ConfigFile, config); err != nil {
		return err
	}
	for _, dir := range []string{"templates/common/playbooks", "templates/" + id + "/playbooks"} {
		entries, err := fs.ReadDir(templates, dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			text, err := templates.ReadFile(dir + "/" + e.Name())
			if err != nil {
				return err
			}
			if err := w.writeNew(PlaybookDir+"/"+e.Name(), text); err != nil {
				return err
			}
		}
	}
	return nil
}

// Playbook is an analysis purpose or a business context (playbooks/*.md).
type Playbook struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Kind           string `json:"kind"` // purpose (what to do) or context (business background)
	Order          int    `json:"order"`
	CreatesDrafts  bool   `json:"creates_drafts"`
	RequiresPrompt bool   `json:"requires_prompt"`
	// Campaign limits a business context to the people of one project (their Campaign); empty,
	// it applies to everyone.
	Campaign     string `json:"campaign,omitempty"`
	Path         string `json:"path"`
	Instructions string `json:"-"`
}

// Playbooks lists the workspace's playbooks, ordered for display. Purposes fall back to the
// bundled ones when the workspace defines none, so analysis always has a purpose.
func (w *Workspace) Playbooks() ([]Playbook, error) {
	var items []Playbook
	has := func(id string) bool {
		for _, p := range items {
			if p.ID == id {
				return true
			}
		}
		return false
	}
	dir, err := w.File(PlaybookDir)
	if err != nil {
		return nil, err
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".md") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		rel := PlaybookDir + "/" + e.Name()
		p, err := w.File(rel)
		if err != nil {
			continue
		}
		text, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if pb, ok := ParsePlaybook(rel, string(text)); ok && !has(pb.ID) {
			items = append(items, pb)
		}
	}
	purpose := false
	for _, p := range items {
		purpose = purpose || p.Kind == "purpose"
	}
	if !purpose {
		entries, _ := fs.ReadDir(templates, "templates/common/playbooks")
		for _, e := range entries {
			text, _ := templates.ReadFile("templates/common/playbooks/" + e.Name())
			if pb, ok := ParsePlaybook(PlaybookDir+"/"+e.Name(), string(text)); ok && pb.Kind == "purpose" {
				items = append(items, pb)
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Kind != b.Kind {
			return a.Kind > b.Kind
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.Label < b.Label
	})
	return items, nil
}

// ParsePlaybook reads `---` front matter (flat `key: value` pairs) and the instructions.
func ParsePlaybook(rel, text string) (Playbook, bool) {
	rest, ok := strings.CutPrefix(text, "---")
	if !ok {
		return Playbook{}, false
	}
	head, body, ok := strings.Cut(rest, "\n---")
	if !ok {
		return Playbook{}, false
	}
	meta := map[string]string{}
	for _, line := range strings.Split(head, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			meta[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	id := meta["id"]
	if id == "" {
		id = strings.TrimSuffix(path.Base(rel), ".md")
	}
	for _, c := range id {
		if !(c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return Playbook{}, false
		}
	}
	if id == "contact" {
		return Playbook{}, false
	}
	kind := meta["kind"]
	if kind == "" {
		kind = "purpose"
	}
	if kind != "purpose" && kind != "context" {
		return Playbook{}, false
	}
	instructions := strings.TrimSpace(body)
	if instructions == "" {
		return Playbook{}, false
	}
	label := meta["label"]
	if label == "" {
		label = id
	}
	order, err := strconv.Atoi(meta["order"])
	if err != nil {
		order = 100
	}
	// Only a business context can be limited to a project.
	campaign := ""
	if kind == "context" {
		campaign = strings.TrimSpace(meta["campaign"])
	}
	return Playbook{ID: id, Label: label, Kind: kind, Order: order, CreatesDrafts: meta["creates_drafts"] == "true",
		RequiresPrompt: meta["requires_prompt"] == "true", Campaign: campaign, Path: rel, Instructions: instructions}, true
}
