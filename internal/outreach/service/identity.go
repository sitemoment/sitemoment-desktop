// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Source identities: the people of a connected data source (M4 syncs them), each matched to a
// contact automatically, by a person, or not at all.

// IdentityJSON is a source identity as the page and the Agent see it.
func IdentityJSON(r Row) map[string]any {
	attrs := map[string]any{}
	json.Unmarshal([]byte(r.Text("Attributes")), &attrs)
	if attrs == nil {
		attrs = map[string]any{}
	}
	emails, ok := attrs["_emails"]
	if !ok {
		emails = []any{}
	}
	delete(attrs, "_emails")
	return map[string]any{"row": r.ID, "name": r.Text("Name"), "source": r.Text("Source"), "external_id": r.Text("External ID"), "contact": r.Text("Contact"),
		"match": r.Text("Match"), "emails": emails, "attributes": attrs, "url": r.Text("URL"), "updated_at": r.Text("Updated at"), "synced_at": r.Text("Synced at")}
}

// identityEmails are an identity's addresses with whether the source verified each.
func identityEmails(r Row) [][2]any {
	var attrs struct {
		Emails [][2]any `json:"_emails"`
	}
	json.Unmarshal([]byte(r.Text("Attributes")), &attrs)
	return attrs.Emails
}

// languageOf is the contacts.Language of a locale: Chinese for zh*, else English.
func languageOf(locale string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "zh") {
		return "Chinese"
	}
	return "English"
}

// sourceLanguage is the language new contacts from a source get: the person's setting for the
// source, else the locale its manifest declares; "" when neither.
func (s *Service) sourceLanguage(key string) string {
	var setting string
	s.DB.Setting("source-language:"+s.Workspace.Root+":"+key, &setting)
	if l := Language(setting); l != "" {
		return l
	}
	var manifest string
	if s.DB.QueryRow(`SELECT manifest FROM outreach_sources WHERE workspace = ? AND source_key = ?`, s.Workspace.Root, key).Scan(&manifest) != nil {
		return ""
	}
	var m struct {
		Source struct {
			DefaultLocale string `json:"default_locale"`
		} `json:"source"`
	}
	if json.Unmarshal([]byte(manifest), &m) != nil || strings.TrimSpace(m.Source.DefaultLocale) == "" {
		return ""
	}
	return languageOf(m.Source.DefaultLocale)
}

// DecideIdentity settles a source identity: `reject` it, `confirm` its candidate contact,
// `link` it to the contact `slug`, or `create` a contact from it. A linked identity's emails
// become the contact's channels, and its source events join the contact's timeline.
func (s *Service) DecideIdentity(ctx context.Context, in Args) (map[string]any, error) {
	key, err := in.Str("source")
	if err != nil {
		return nil, err
	}
	external, err := in.Str("external_id")
	if err != nil {
		return nil, err
	}
	identities, err := s.Rows(ctx, "identities")
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(identities, func(r Row) bool { return r.Text("Source") == key && r.Text("External ID") == external })
	if i < 0 {
		return nil, errors.New("This source identity wasn't found. Sync again.")
	}
	row := identities[i]
	emails := identityEmails(row)
	sourceName := key
	s.DB.QueryRow(`SELECT name FROM outreach_sources WHERE workspace = ? AND source_key = ?`, s.Workspace.Root, key).Scan(&sourceName)
	var slug string
	switch in.Opt("action") {
	case "reject":
		return map[string]any{"match": "rejected"}, s.WriteRows(ctx, "identities", []Row{{ID: row.ID, Values: map[string]any{"Match": "rejected"}}}, "system:sources")
	case "confirm":
		slug = row.Text("Contact")
	case "link":
		if slug, err = in.Str("slug"); err != nil {
			return nil, errors.New("Choose a contact")
		}
		if _, err := s.Contact(ctx, slug); err != nil {
			return nil, err
		}
	case "create":
		name := row.Text("Name")
		if strings.TrimSpace(name) == "" {
			name = external
		}
		values := map[string]any{"Name": name}
		if project := strings.TrimSpace(in.Opt("project")); project != "" {
			values["Campaign"] = project
		}
		// Drafts follow the contact's language: the person's own locale, else the source's
		// language setting, else what the source declares for its people.
		var attrs struct {
			Locale string `json:"_locale"`
		}
		json.Unmarshal([]byte(row.Text("Attributes")), &attrs)
		if attrs.Locale != "" {
			values["Language"] = languageOf(attrs.Locale)
		} else if l := s.sourceLanguage(key); l != "" {
			values["Language"] = l
		}
		for _, e := range emails {
			if verified, _ := e[1].(bool); verified {
				values["Email"] = e[0]
				break
			}
		}
		if values["Email"] == nil && len(emails) > 0 {
			values["Email"] = emails[0][0]
		}
		if slug, err = s.CreateContact(ctx, values); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("Unknown action.")
	}
	if slug == "" {
		return nil, errors.New("This identity has no candidate contact yet. Choose who to link it to.")
	}
	if err := s.WriteRows(ctx, "identities", []Row{{ID: row.ID, Values: map[string]any{"Match": "confirmed", "Contact": slug}}}, "system:sources"); err != nil {
		return nil, err
	}
	for _, e := range emails {
		email, _ := e[0].(string)
		verified, _ := e[1].(bool)
		if email != "" {
			if _, err := s.AddChannel(ctx, slug, "email", email, "Source: "+sourceName, verified); err != nil {
				return nil, err
			}
		}
	}
	added, err := s.backfill(ctx, key, external, slug)
	return map[string]any{"match": "confirmed", "contact": slug, "events": added}, err
}

// backfill puts a source person's events (the evidence files sync wrote) on a contact's
// timeline, once each.
func (s *Service) backfill(ctx context.Context, key, external, slug string) (int, error) {
	dir, err := s.Workspace.File("sources/" + key)
	if err != nil {
		return 0, err
	}
	added := 0
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		text := string(b)
		fields, title := map[string]string{}, "Source event"
		for _, line := range strings.Split(text, "\n") {
			if t, ok := strings.CutPrefix(line, "# "); ok {
				title = t
				break
			}
			if k, v, ok := strings.Cut(line, ": "); ok {
				var value string
				if json.Unmarshal([]byte(v), &value) == nil {
					fields[k] = value
				}
			}
		}
		if fields["person_external_id"] != external || strings.Contains(text, "\ndeleted: true\n") {
			return nil
		}
		rel, err := filepath.Rel(s.Workspace.Root, path)
		if err != nil {
			return err
		}
		name := fields["source_name"]
		if name == "" {
			name = key
		}
		at := fields["occurred_at"]
		if at == "" {
			at = Now()
		}
		if err := s.AddInteraction(ctx, Interaction{Slug: slug, Channel: "other", Kind: "intake", Direction: "note", Title: name + " · " + title,
			File: filepath.ToSlash(rel), MessageID: "gcsp:" + key + ":" + fields["external_id"], At: at}); err != nil {
			return err
		}
		added++
		return nil
	})
	return added, err
}
