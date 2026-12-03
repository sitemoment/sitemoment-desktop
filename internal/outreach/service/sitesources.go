// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// SiteMoment's sites as sources. A site whose product data (MXDP) SiteMoment syncs is a source of
// the workspace whose base is SiteScheme + the site's id and whose id is SiteKey(host): the sync
// reads the people and events SiteMoment already stored (Service.Sites), not the product's
// backend. Its people all become contacts of the site's project, named after its host (站点=项目):
// a verified email that matches a contact links to it, and a linked contact without a project
// joins the site's.

// SiteScheme starts the base of a source that is a SiteMoment site.
const SiteScheme = "sitemoment:site/"

// IsSiteSource reports whether base is a SiteMoment site's.
func IsSiteSource(base string) bool { return strings.HasPrefix(base, SiteScheme) }

// SiteBase is the source base of the SiteMoment site id.
func SiteBase(id int64) string { return fmt.Sprintf("%s%d", SiteScheme, id) }

// SiteSource is a SiteMoment site to connect as a source.
type SiteSource struct {
	Base string // SiteBase(the site's id)
	Host string // the site's host: the project its people join
}

// SiteKey is the source id of a site's host: GCSP ids are lowercase letters, digits and dashes
// ("kition.ai" is kition-ai).
func SiteKey(host string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(host) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	key := strings.Trim(b.String(), "-")
	if len(key) > 63 {
		key = strings.Trim(key[:63], "-")
	}
	return key
}

func siteProjectSetting(id string) string { return "site_project:" + id }

// siteSyncMinutes is how often a site source syncs on its own; SiteMoment also syncs it right
// after each product data sync of the site.
const siteSyncMinutes = 60

// EnsureSiteSource connects site as a source unless it is connected, and answers the source's
// id. A source of another kind with the same key is left alone (an error says so).
func (s *Service) EnsureSiteSource(ctx context.Context, site SiteSource) (string, error) {
	key := SiteKey(site.Host)
	if !IsSiteSource(site.Base) || key == "" {
		return "", errors.New("not a SiteMoment site")
	}
	// The site's project, with its brief (campaigns/<host>.md), for its people to join.
	known, err := s.Projects(ctx)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(known, func(k string) bool { return strings.EqualFold(k, site.Host) }) {
		if _, err := s.CreateProject(ctx, site.Host); err != nil {
			return "", err
		}
	}
	var id, base string
	err = s.DB.QueryRow(`SELECT id, base_url FROM outreach_sources WHERE workspace = ? AND source_key = ?`, s.Workspace.Root, key).Scan(&id, &base)
	if err == nil {
		if base != site.Base {
			if !IsSiteSource(base) {
				return "", fmt.Errorf("source %s is already connected from %s", key, base)
			}
			// The site was removed and added again: same host, new id.
			if _, err := s.DB.Exec(`UPDATE outreach_sources SET base_url = ? WHERE id = ?`, site.Base, id); err != nil {
				return "", err
			}
		}
		return id, s.DB.SetSetting(siteProjectSetting(id), site.Host)
	}
	if s.Sites == nil {
		return "", errors.New("this app can't read SiteMoment sites")
	}
	reader, err := s.Sites(site.Base)
	if err != nil {
		return "", err
	}
	manifest, err := reader.Manifest(ctx)
	if err != nil {
		return "", err
	}
	if manifest.Source.ID != key {
		return "", fmt.Errorf("site %s answers source id %s", site.Host, manifest.Source.ID)
	}
	b, _ := json.Marshal(manifest)
	id = uuid.NewString()
	now := nowMillis()
	if _, err = s.DB.Exec(`INSERT INTO outreach_sources(id, workspace, source_key, name, base_url, header, secret, manifest, interval_minutes, next_sync_at, created_at)
		VALUES(?, ?, ?, ?, ?, '', '', ?, ?, 0, ?)`, id, s.Workspace.Root, key, manifest.Source.Name, site.Base, string(b), siteSyncMinutes, now); err != nil {
		return "", err
	}
	return id, s.DB.SetSetting(siteProjectSetting(id), site.Host)
}

// SiteSourceID answers the id of the source connected from the site base, "" when none is.
func (s *Service) SiteSourceID(base string) string {
	var id string
	s.DB.QueryRow(`SELECT id FROM outreach_sources WHERE workspace = ? AND base_url = ?`, s.Workspace.Root, base).Scan(&id)
	return id
}

// autoContacts makes every person of a site source a contact of the site's project: people
// without a match get a new contact, linked contacts without a project join it. People waiting
// for a person's decision (an unverified email match) and rejected ones stay as they are.
func (s *Service) autoContacts(ctx context.Context, src source, identities map[string]Row, counts *sourceCounts) error {
	var project string
	if err := s.DB.Setting(siteProjectSetting(src.id), &project); err != nil || project == "" {
		return fmt.Errorf("site source %s has no project", src.key)
	}
	contacts, err := s.Rows(ctx, "contacts")
	if err != nil {
		return err
	}
	projectOf := map[string]string{}
	for _, c := range contacts {
		projectOf[c.Text("Slug")] = c.Text("Campaign")
	}
	externals := make([]string, 0, len(identities))
	for ext := range identities {
		externals = append(externals, ext)
	}
	slices.Sort(externals) // a stable order, so reruns do the same
	var adopt []string
	for _, ext := range externals {
		r := identities[ext]
		if r.Values["Deleted"] == true {
			continue
		}
		switch r.Text("Match") {
		case "auto", "confirmed":
			if slug := r.Text("Contact"); slug != "" && projectOf[slug] == "" {
				adopt = append(adopt, slug)
				projectOf[slug] = project
			}
		case "unlinked", "":
			out, err := s.DecideIdentity(ctx, Args{"source": src.key, "external_id": ext, "action": "create", "project": project})
			if err != nil {
				return fmt.Errorf("make a contact of %s: %w", r.Text("Name"), err)
			}
			slug, _ := out["contact"].(string)
			r.Values["Match"], r.Values["Contact"] = "confirmed", slug
			projectOf[slug] = project
			counts.Created++
		}
	}
	if len(adopt) > 0 {
		return s.BulkUpdate(ctx, adopt, map[string]any{"Campaign": project})
	}
	return nil
}
