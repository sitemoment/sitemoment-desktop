// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
)

// contactBatch plans contact creates and edits and channel additions with the checks of
// CreateContact, UpdateContact and AddChannel, against one read of each table, and flush writes
// them with one run per table. Imports use it: a row at a time, those calls each read and save
// the whole workbook. The caller holds s.mu.
type contactBatch struct {
	s      *Service
	ctx    context.Context
	config *core.Config
	// rows are the contacts as they will be: those read, then the new ones (ID 0). An edit
	// replaces a row's Values with a new map, so a shallow copy of rows keeps its state.
	rows     []Row
	edited   map[int]map[string]any // rows index → the values to write to a read row
	channels []Row                  // read on first use
	read     bool
	added    []Row
	dossiers []Row // the new contacts' values when created, for their dossiers
	// campaign is the project new contacts are put in when their values name none.
	campaign string
}

func (s *Service) newContactBatch(ctx context.Context) (*contactBatch, error) {
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	rows, err := s.Rows(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	return &contactBatch{s: s, ctx: ctx, config: config, rows: rows, edited: map[int]map[string]any{}}, nil
}

// contacts are the contacts as they stand now in the plan; later changes don't show in them.
func (b *contactBatch) contacts() []Row { return slices.Clone(b.rows) }

// find is the index of slug's contact, as Contact finds it, or -1.
func (b *contactBatch) find(slug string) int {
	return slices.IndexFunc(b.rows, func(r Row) bool { return r.Text("Slug") == slug })
}

// create is CreateContact. A new contact without a Campaign gets the batch's project, if any.
func (b *contactBatch) create(values map[string]any) (string, error) {
	name, _ := values["Name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("Enter a name.")
	}
	slug := uniqueSlug(name, func(slug string) bool { return b.find(slug) >= 0 })
	v := maps.Clone(values)
	v["Name"], v["Slug"] = name, slug
	if campaign, _ := v["Campaign"].(string); campaign == "" && b.campaign != "" {
		v["Campaign"] = b.campaign
	}
	if stage, _ := v["Stage"].(string); stage == "" {
		v["Stage"] = b.config.InitialStage()
	} else if _, ok := b.config.RoleOf(stage); !ok {
		return "", fmt.Errorf("Stage must be one of: %s", strings.Join(b.config.Labels(), ", "))
	}
	language, _ := v["Language"].(string)
	if l := Language(language); l != "" {
		v["Language"] = l
	} else if language == "" {
		v["Language"] = "English"
	}
	b.rows = append(b.rows, Row{Values: v})
	b.dossiers = append(b.dossiers, Row{Values: v})
	return slug, nil
}

// update is UpdateContact by a person.
func (b *contactBatch) update(slug string, values map[string]any) error {
	if err := b.s.checkUpdate(values, false); err != nil {
		return err
	}
	i := b.find(slug)
	if i < 0 {
		return fmt.Errorf("Contact not found: %s", slug)
	}
	merged := maps.Clone(b.rows[i].Values)
	maps.Copy(merged, values)
	b.rows[i].Values = merged
	if b.rows[i].ID != 0 {
		pending := b.edited[i]
		if pending == nil {
			pending = map[string]any{}
			b.edited[i] = pending
		}
		maps.Copy(pending, values)
	}
	if email, _ := values["Email"].(string); strings.TrimSpace(email) != "" {
		_, err := b.addChannel(slug, "email", email, "Edited by user", false)
		return err
	}
	return nil
}

// addChannel is AddChannel.
func (b *contactBatch) addChannel(slug, kind, value, source string, verified bool) (bool, error) {
	if b.find(slug) < 0 {
		return false, fmt.Errorf("Contact not found: %s", slug)
	}
	value = strings.TrimSpace(value)
	if value == "" || strings.TrimSpace(source) == "" {
		return false, errors.New("Channel value and source can't be empty.")
	}
	if !slices.Contains(ChannelKinds, kind) {
		return false, errors.New("Invalid channel.")
	}
	if !b.read {
		channels, err := b.s.Rows(b.ctx, "channels")
		if err != nil {
			return false, err
		}
		b.channels, b.read = channels, true
	}
	same := func(r Row) bool {
		return r.Text("Contact") == slug && r.Text("Kind") == kind && strings.EqualFold(r.Text("Value"), value)
	}
	if slices.ContainsFunc(b.channels, same) || slices.ContainsFunc(b.added, same) {
		return false, nil
	}
	b.added = append(b.added, Row{Values: map[string]any{"Contact": slug, "Kind": kind, "Value": value, "Source": source, "Verified": verified}})
	return true, nil
}

// flush writes the plan: the contacts in one run, the channels in another, then the new
// contacts' dossiers.
func (b *contactBatch) flush() error {
	ctx := b.ctx
	var writes []Row
	for i, r := range b.rows {
		if values, ok := b.edited[i]; ok {
			writes = append(writes, Row{ID: r.ID, Values: values})
		} else if r.ID == 0 {
			writes = append(writes, Row{Values: r.Values})
		}
	}
	values := make([]map[string]any, len(writes))
	for i, w := range writes {
		values[i] = w.Values
	}
	if err := b.s.ensureCampaigns(ctx, values...); err != nil {
		return err
	}
	if err := b.s.WriteRows(ctx, "contacts", writes, "system:contacts"); err != nil {
		return err
	}
	if err := b.s.WriteRows(ctx, "channels", b.added, "system:contacts"); err != nil {
		return err
	}
	for _, d := range b.dossiers {
		if err := b.s.EnsureDossier(d.Text("Slug"), d.Text("Name"), d.Text("Affiliation"), d.Text("Hook"), d.Text("Campaign")); err != nil {
			return err
		}
	}
	return nil
}
