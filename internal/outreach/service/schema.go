// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
)

// DefaultSummaryPrompt is the AI summary prompt for workspaces whose configuration gives none.
const DefaultSummaryPrompt = "Based on this contact's profile, summarize their recent situation, possible hooks and anything to keep in mind. Output a single paragraph only."

// Languages are the choices of contacts.Language.
var Languages = []string{"Chinese", "English"}

// Channel kinds. Email is the only channel the app sends (SMTP); every other messaging channel
// is "copy, then mark sent" by a person.
var (
	MessageChannels = core.MessageChannels
	ChannelKinds    = []string{"email", "x", "instagram", "homepage", "scholar", "github", "wechat", "whatsapp", "tiktok", "facebook", "linkedin", "other"}
	PrimaryChannels = []string{"Email", "X", "Instagram", "WeChat", "WhatsApp", "TikTok", "Facebook", "LinkedIn", "Other"}
)

// Field type identifiers of kit.table, from the `type` enum of table.fields.create. There is no
// email or phone type: those are text. The kit refuses an unknown one, so a wrong id fails
// workspace creation instead of making a wrong table.
const (
	typeText     = "text"
	typeLongText = "long_text"
	typeNumber   = "number"
	typeURL      = "url"
	typeCheckbox = "checkbox"
	typeDate     = "date"
	typeDateTime = "datetime"
	typeSelect   = "single_select"
)

// FieldName is the name a field titled title is created with: lower-case ASCII letters, digits
// and underscores, starting with a letter ("Primary channel" is primary_channel), or "" for a
// title with no ASCII letter, whose name the kit then makes. Record values are keyed by name;
// the app shows and maps titles, which a person may rename.
func FieldName(title string) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9' && b.Len() > 0:
			if gap && b.Len() > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
			gap = false
		default:
			gap = true
		}
	}
	return b.String()
}

func field(title, kind string) map[string]any {
	f := map[string]any{"title": title, "type": kind}
	if name := FieldName(title); name != "" {
		f["name"] = name
	}
	return f
}

func choice(title string, choices []string) map[string]any {
	f := field(title, typeSelect)
	f["options"] = map[string]any{"choices": choices}
	return f
}

// contactTables are the workbook's tables: core fields the app relies on, plus the workspace's
// stages, campaign choices, summary prompt and extra fields.
func contactTables(c *core.Config) ([][2]any, error) {
	prompt := strings.TrimSpace(c.Contacts.SummaryPrompt)
	if prompt == "" {
		prompt = DefaultSummaryPrompt
	}
	contacts := []map[string]any{
		field("Name", typeText), field("Native name", typeText), field("Slug", typeText), field("Affiliation", typeText),
		choice("Campaign", c.Contacts.Campaigns), choice("Stage", c.Labels()), choice("Language", Languages),
		choice("Primary channel", PrimaryChannels),
		field("Email", typeText), field("Homepage", typeURL), field("X", typeText), field("Instagram", typeText),
		field("Verified", typeCheckbox), field("Hook", typeLongText),
		{"title": "AI summary", "type": typeLongText, "options": map[string]any{"ai_config": map[string]any{"type": "text_generation", "prompt": prompt}}},
		field("Next action", typeLongText), field("Follow up", typeDate), field("Keep in touch", typeNumber),
		field("Last contacted", typeDateTime), field("Last reply", typeDateTime), field("Notes", typeLongText),
	}
	for _, extra := range c.Fields {
		f := field(extra.Title, extra.Kind)
		if slices.ContainsFunc(contacts, func(g map[string]any) bool {
			return strings.EqualFold(g["title"].(string), extra.Title) || f["name"] != nil && g["name"] == f["name"]
		}) {
			return nil, fmt.Errorf("Field %s in %s has the same name as another field", extra.Title, core.ConfigFile)
		}
		if extra.Kind == "single_select" || extra.Kind == "multi_select" {
			f["options"] = map[string]any{"choices": extra.Options}
		}
		contacts = append(contacts, f)
	}
	return [][2]any{
		{"contacts", contacts},
		{"channels", []map[string]any{field("Contact", typeText), choice("Kind", ChannelKinds), field("Value", typeText), field("Source", typeText), field("Verified", typeCheckbox)}},
		{"identities", []map[string]any{
			field("Name", typeText), field("Source", typeText), field("External ID", typeText), field("Contact", typeText),
			choice("Match", []string{"auto", "confirmed", "pending", "rejected", "unlinked"}),
			field("Emails", typeText), field("Attributes", typeLongText), field("URL", typeURL),
			field("Updated at", typeDateTime), field("Synced at", typeDateTime), field("Deleted", typeCheckbox),
		}},
		{"interactions", []map[string]any{
			field("Contact", typeText), field("At", typeDateTime), choice("Direction", []string{"in", "out", "note"}),
			choice("Channel", MessageChannels), choice("Kind", []string{"message", "post", "intake", "draft", "analysis"}),
			field("Title", typeText), field("File", typeText), field("Message-ID", typeText),
		}},
	}, nil
}

type tableInfo struct {
	ID     int64       `json:"id"`
	Name   string      `json:"name"`
	Title  string      `json:"title"`
	Fields []fieldInfo `json:"fields"`
}

type fieldInfo struct {
	ID      int64           `json:"id"`
	Name    string          `json:"name"`
	Title   string          `json:"title"`
	Type    string          `json:"type"`
	Options json.RawMessage `json:"options"`
}

// The table answers its own result in `result`, beside `change` (each command's output schema).
type wrapped[T any] struct {
	Result T `json:"result"`
}

// CreateContacts makes the workspace's contacts.ktable through the table kit.
func CreateContacts(ctx context.Context, pool *kitpool.Pool, c *core.Config) error {
	const origin = "system:workspace"
	tables, err := contactTables(c)
	if err != nil {
		return err
	}
	// A new table document holds a starter table; it is removed below, as a host write.
	out, err := pool.Create(ctx, core.ContactsFile, "ktable", []kitpool.Step{{Command: "table.tables.list"}}, origin)
	if err != nil {
		return err
	}
	var starter wrapped[struct {
		Items []tableInfo `json:"items"`
	}]
	if err := json.Unmarshal(out[0], &starter); err != nil {
		return fmt.Errorf("table.tables.list: %w", err)
	}
	var steps []kitpool.Step
	for _, t := range tables {
		fields := t[1].([]map[string]any)
		primary := map[string]any{}
		for k, v := range fields[0] {
			primary[k] = v
		}
		primary["primary"] = true
		steps = append(steps, kitpool.Step{Command: "table.tables.create", Params: map[string]any{
			"name": t[0], "title": t[0], "fields": append([]map[string]any{primary}, fields[1:]...),
			"views": []map[string]any{{"title": "All", "type": "grid"}},
		}})
	}
	out, err = pool.Run(ctx, core.ContactsFile, steps, origin)
	if err != nil {
		return err
	}
	var contacts wrapped[tableInfo]
	if err := json.Unmarshal(out[0], &contacts); err != nil {
		return fmt.Errorf("table.tables.create: %w", err)
	}
	fieldID := func(title string) (int64, error) {
		for _, f := range contacts.Result.Fields {
			if f.Title == title {
				return f.ID, nil
			}
		}
		return 0, fmt.Errorf("the contacts table has no %s field", title)
	}
	stage, err := fieldID("Stage")
	if err != nil {
		return err
	}
	reply, err := fieldID("Last reply")
	if err != nil {
		return err
	}
	tableID := contacts.Result.ID
	out, err = pool.Run(ctx, core.ContactsFile, []kitpool.Step{{Command: "table.views.create", Params: map[string]any{"tableId": tableID, "title": "Awaiting reply", "type": "grid"}}}, origin)
	if err != nil {
		return err
	}
	var view wrapped[struct {
		ID int64 `json:"id"`
	}]
	if err := json.Unmarshal(out[0], &view); err != nil {
		return fmt.Errorf("table.views.create: %w", err)
	}
	var pendingStages []map[string]any
	for _, s := range c.Stages {
		if s.Role == core.RoleWaiting || s.Role == core.RoleActive {
			pendingStages = append(pendingStages, map[string]any{"condition": map[string]any{"field_id": stage, "operator": "is", "value": s.Label}})
		}
	}
	steps = []kitpool.Step{
		{Command: "table.views.putGroups", Params: map[string]any{"tableId": tableID, "viewId": view.Result.ID, "items": []map[string]any{{"field_id": stage, "direction": "asc"}}}},
		{Command: "table.views.putSorts", Params: map[string]any{"tableId": tableID, "viewId": view.Result.ID, "items": []map[string]any{{"field_id": reply, "direction": "desc"}}}},
		{Command: "table.views.putFilterTree", Params: map[string]any{"tableId": tableID, "viewId": view.Result.ID, "tree": map[string]any{"conjunction": "or", "children": pendingStages}}},
	}
	for _, t := range starter.Result.Items {
		steps = append(steps, kitpool.Step{Command: "table.tables.delete", Params: map[string]any{"tableId": t.ID}})
	}
	_, err = pool.Run(ctx, core.ContactsFile, steps, origin)
	return err
}
