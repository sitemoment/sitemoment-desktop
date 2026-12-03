// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
)

// Contact import from CSV or TSV with a column → field mapping.

const maxImportBytes = 20 << 20

// importCoreFields are the fields an import may set; the slug, the AI summary and the contact
// dates stay the app's.
var importCoreFields = []string{"Name", "Native name", "Affiliation", "Campaign", "Stage", "Language", "Email", "Homepage", "X", "Instagram", "Hook", "Next action", "Notes"}

// importChannels are fields that are also contact channels.
var importChannels = [][2]string{{"Email", "email"}, {"Homepage", "homepage"}, {"X", "x"}, {"Instagram", "instagram"}, {"WhatsApp", "whatsapp"}, {"TikTok", "tiktok"}, {"Facebook", "facebook"}, {"LinkedIn", "linkedin"}}

// channelOnly are import targets that only become channels: the contacts table has no column
// for them.
var channelOnly = []string{"WhatsApp", "TikTok", "Facebook", "LinkedIn"}

// headerSynonyms are the column headers recognized for each field, compared case-insensitively;
// Chinese ones too, since many spreadsheets people import are in Chinese.
var headerSynonyms = map[string][]string{
	"Name":        {"name", "full name", "contact", "contact name", "姓名", "名字", "联系人"},
	"Native name": {"native name", "local name", "original name", "chinese name", "中文名", "本名"},
	"Affiliation": {"affiliation", "company", "organization", "organisation", "institution", "employer", "单位", "公司", "机构", "身份"},
	"Campaign":    {"campaign", "project", "项目", "活动"},
	"Stage":       {"stage", "status", "阶段", "状态"},
	"Language":    {"language", "lang", "语言"},
	"Email":       {"email", "e-mail", "email address", "mail", "邮箱", "电子邮件", "邮件"},
	"Homepage":    {"homepage", "website", "url", "site", "web", "主页", "网站", "个人主页"},
	"X":           {"x", "twitter", "x / twitter"},
	"Instagram":   {"instagram", "ig"},
	"WhatsApp":    {"whatsapp", "whats app"},
	"TikTok":      {"tiktok", "tik tok"},
	"Facebook":    {"facebook", "fb", "messenger", "facebook messenger", "facebook / messenger"},
	"LinkedIn":    {"linkedin", "linked in", "领英"},
	"Hook":        {"hook", "why", "reason", "why contact", "切入点", "为什么找他", "为什么联系"},
	"Next action": {"next action", "next step", "下一步"},
	"Notes":       {"notes", "note", "remark", "remarks", "comments", "备注", "说明"},
}

type importTable struct {
	headers []string
	rows    [][]string
}

// readTable reads a UTF-8 CSV or TSV whose first row names the columns; the delimiter is the
// tab, comma or semicolon the first row has most of.
func readTable(path string) (importTable, error) {
	info, err := os.Stat(path)
	if err != nil {
		return importTable{}, fmt.Errorf("Couldn't read the file: %w", err)
	}
	if info.Size() > maxImportBytes {
		return importTable{}, errors.New("The file is over 20 MB. Split it before importing.")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return importTable{}, fmt.Errorf("Couldn't read the file: %w", err)
	}
	b = bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))
	if !utf8.Valid(b) {
		return importTable{}, errors.New(`The file must be a UTF-8 CSV or TSV (in Excel, save as "CSV UTF-8").`)
	}
	first, _, _ := strings.Cut(string(b), "\n")
	delimiter, most := ',', -1
	for _, d := range []rune{'\t', ',', ';'} {
		if n := strings.Count(first, string(d)); n > most {
			delimiter, most = d, n
		}
	}
	r := csv.NewReader(bytes.NewReader(b))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = delimiter, -1, true
	headers, err := r.Read()
	if err != nil {
		return importTable{}, fmt.Errorf("Couldn't read the header row: %w", err)
	}
	t := importTable{}
	for _, h := range headers {
		t.headers = append(t.headers, strings.TrimSpace(h))
	}
	if !slices.ContainsFunc(t.headers, func(h string) bool { return h != "" }) {
		return importTable{}, errors.New("The first row of the file must contain column names.")
	}
	for {
		record, err := r.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return importTable{}, fmt.Errorf("Row %d is malformed: %w", len(t.rows)+2, err)
		}
		row := make([]string, len(record))
		for i, c := range record {
			row[i] = strings.TrimSpace(c)
		}
		if slices.ContainsFunc(row, func(c string) bool { return c != "" }) {
			t.rows = append(t.rows, row)
		}
	}
	return t, nil
}

// importFields are the fields an import can fill: the core ones, the workspace's own, and the
// channel-only ones unless a field of the workspace has that name.
func (s *Service) importFields() ([]string, error) {
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	fields := slices.Clone(importCoreFields)
	for _, f := range config.Fields {
		fields = append(fields, f.Title)
	}
	for _, c := range channelOnly {
		if !slices.ContainsFunc(fields, func(f string) bool { return strings.EqualFold(f, c) }) {
			fields = append(fields, c)
		}
	}
	return fields, nil
}

// PreviewImport reads a file's headers, a sample of its rows, and a suggested mapping (one field
// or nil per column).
func (s *Service) PreviewImport(path string) (map[string]any, error) {
	t, err := readTable(path)
	if err != nil {
		return nil, err
	}
	fields, err := s.importFields()
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	mapping := make([]any, len(t.headers))
	for i, h := range t.headers {
		key := strings.ToLower(h)
		for _, f := range fields {
			if !used[f] && (strings.ToLower(f) == key || slices.Contains(headerSynonyms[f], key)) {
				used[f], mapping[i] = true, f
				break
			}
		}
	}
	sample := t.rows[:min(len(t.rows), 5)]
	if sample == nil {
		sample = [][]string{}
	}
	return map[string]any{"file": filepath.Base(path), "headers": t.headers, "sample": sample, "total": len(t.rows), "fields": fields, "mapping": mapping}, nil
}

// ImportContacts imports a file's rows. A row matches an existing contact by email, then by
// exact name, and gives it its non-empty values; other rows are new contacts. Email, Homepage,
// X, Instagram, WhatsApp, TikTok, Facebook and LinkedIn also become channels. New contacts whose
// row names no project get campaign, when given.
func (s *Service) ImportContacts(ctx context.Context, path string, mapping []string, campaign string) (map[string]any, error) {
	if campaign != "" {
		var err error
		if campaign, err = core.ProjectName(campaign); err != nil {
			return nil, err
		}
	}
	t, err := readTable(path)
	if err != nil {
		return nil, err
	}
	fields, err := s.importFields()
	if err != nil {
		return nil, err
	}
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	if len(mapping) != len(t.headers) {
		return nil, errors.New("The column mapping doesn't match the file's columns. Preview again.")
	}
	names := 0
	for _, f := range mapping {
		if f != "" && !slices.Contains(fields, f) {
			return nil, fmt.Errorf("Can't import into field %s.", f)
		}
		if f == "Name" {
			names++
		}
	}
	if names != 1 {
		return nil, errors.New("Map one column to “Name”.")
	}
	custom := func(f string) bool {
		return slices.ContainsFunc(config.Fields, func(c core.FieldSpec) bool { return strings.EqualFold(c.Title, f) })
	}
	source := "Import: " + filepath.Base(path)
	created, updated, ignored := 0, 0, []string{}
	// Planned against one read of the contacts and channels and written in one run each. Rows
	// match the contacts as they stood after the last contact this import created.
	s.mu.Lock()
	defer s.mu.Unlock()
	batch, err := s.newContactBatch(ctx)
	if err != nil {
		return nil, err
	}
	batch.campaign = campaign
	existing := batch.contacts()
	for index, row := range t.rows {
		values, channels := map[string]any{}, map[string]string{}
		for column, field := range mapping {
			if field == "" || column >= len(row) || row[column] == "" {
				continue
			}
			cell := row[column]
			if field == "Stage" {
				if _, ok := config.RoleOf(cell); !ok {
					ignored = append(ignored, fmt.Sprintf("Row %d: stage “%s” isn't in the workspace configuration and was ignored", index+2, cell))
					continue
				}
			}
			if field == "Language" {
				if l := Language(cell); l != "" {
					cell = l
				}
			}
			// Channel-only columns aren't contact fields: they become channels only.
			if slices.Contains(channelOnly, field) && !custom(field) {
				channels[field] = cell
				continue
			}
			values[field] = cell
		}
		name, _ := values["Name"].(string)
		if name == "" {
			ignored = append(ignored, fmt.Sprintf("Row %d has no name and was skipped", index+2))
			continue
		}
		email, _ := values["Email"].(string)
		email = strings.ToLower(email)
		match := slices.IndexFunc(existing, func(r Row) bool { return email != "" && strings.ToLower(r.Text("Email")) == email })
		if match < 0 {
			match = slices.IndexFunc(existing, func(r Row) bool { return r.Text("Name") == name })
		}
		var slug string
		if match >= 0 {
			slug = existing[match].Text("Slug")
			if err := batch.update(slug, values); err != nil {
				return nil, err
			}
			updated++
		} else {
			if slug, err = batch.create(values); err != nil {
				return nil, err
			}
			created++
			existing = batch.contacts()
		}
		for _, c := range importChannels {
			value, _ := values[c[0]].(string)
			if value == "" {
				value = channels[c[0]]
			}
			if value != "" {
				if _, err := batch.addChannel(slug, c[1], value, source, false); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := batch.flush(); err != nil {
		return nil, err
	}
	return map[string]any{"created": created, "updated": updated, "ignored": ignored, "total": len(t.rows)}, nil
}
