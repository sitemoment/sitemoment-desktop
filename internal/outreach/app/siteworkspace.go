// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/service"
)

// SanitizeSiteHost converts a site host into a safe single directory segment under <DataDir>/sites/.
func SanitizeSiteHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range host {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" || out == "." || out == ".." {
		return ""
	}
	return out
}

// SiteWorkspaceDir returns the physical outreach workspace folder for host:
// <SitesRoot>/<sanitized-host>/outreach.
func (a *App) SiteWorkspaceDir(host string) string {
	sub := SanitizeSiteHost(host)
	if a.SitesRoot == "" || sub == "" {
		return a.Managed
	}
	return filepath.Join(a.SitesRoot, sub, "outreach")
}

// OpenSiteWorkspace opens the dedicated per-domain outreach workspace under
// <SitesRoot>/<host>/outreach. On first open for a domain, it initializes the workspace
// and losslessly migrates matching contacts, channels, interactions, dossiers (people/),
// memory/, drafts/, campaigns/, playbooks/, and preferences.md from the legacy global
// Managed workspace (leaving the legacy workspace untouched as a permanent backup).
func (a *App) OpenSiteWorkspace(ctx context.Context, host string, projects []string) (map[string]any, error) {
	host = strings.TrimSpace(host)
	if host == "" || a.SitesRoot == "" {
		return a.OpenManaged(ctx)
	}
	if a.ManagedBlocked != nil {
		return nil, a.ManagedBlocked
	}
	siteDir := filepath.Join(a.SitesRoot, SanitizeSiteHost(host))
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		return nil, err
	}
	// Keep a .sitemoment marker at sites/<host>/.sitemoment for MCP auto-detection.
	marker := filepath.Join(siteDir, ".sitemoment")
	if _, err := os.Stat(marker); os.IsNotExist(err) {
		_ = os.WriteFile(marker, []byte(host+"\n"), 0o644)
	}

	target := filepath.Join(siteDir, "outreach")
	if isWorkspace(target) {
		res, err := a.Open(ctx, target, false, "")
		if err == nil {
			a.repairSiteDocuments(ctx, res)
		}
		return res, err
	}

	// First time opening this domain's isolated outreach workspace: create it and migrate
	// matching data losslessly from the legacy global workspace (if present).
	res, err := a.Open(ctx, target, true, "blank")
	if err != nil {
		return nil, err
	}
	root, _ := res["root"].(string)
	ws, err := a.Workspace(root)
	if err != nil {
		return res, nil
	}
	if err := a.migrateSiteFromLegacy(ctx, ws, host, projects); err != nil {
		log.Printf("outreach: migrate %s from legacy workspace: %v", host, err)
	}
	return res, nil
}

// SyncSiteWorkspace syncs a SiteMoment site's MXDP product users strictly into that
// domain's own physical outreach workspace (<SitesRoot>/<host>/outreach).
func (a *App) SyncSiteWorkspace(ctx context.Context, host string, projects []string, site service.SiteSource) error {
	ctx, done, ok := a.begin(ctx)
	if !ok {
		return errClosing
	}
	defer done()
	info, err := a.OpenSiteWorkspace(ctx, host, projects)
	if err != nil {
		return err
	}
	root, _ := info["root"].(string)
	ws, err := a.Workspace(root)
	if err != nil {
		return err
	}
	id, err := ws.EnsureSiteSource(ctx, site)
	if err == nil {
		_, err = ws.SyncSource(ctx, id)
	}
	a.Emit("workspace-changed", map[string]any{"root": ws.Workspace.Root})
	return err
}

// migrateSiteFromLegacy copies all records and documents belonging to host (and its extra projects)
// from a.Managed into target. It is strictly additive on target and never modifies a.Managed.
func (a *App) migrateSiteFromLegacy(ctx context.Context, target *Workspace, host string, extraProjects []string) error {
	if a.Managed == "" || !isWorkspace(a.Managed) {
		return nil
	}
	legacyRoot, err := filepath.EvalSymlinks(a.Managed)
	if err != nil {
		legacyRoot = a.Managed
	}
	if filepath.Clean(legacyRoot) == filepath.Clean(target.Workspace.Root) {
		return nil
	}

	// Copy shared writing preferences and playbooks if present.
	copyFileIfMissing(filepath.Join(legacyRoot, "preferences.md"), filepath.Join(target.Workspace.Root, "preferences.md"))
	copyDirIfMissing(filepath.Join(legacyRoot, "playbooks"), filepath.Join(target.Workspace.Root, "playbooks"))

	// Build normalized set of campaign/project names belonging to this domain.
	wanted := map[string]bool{strings.ToLower(strings.TrimSpace(host)): true}
	projectNames := []string{host}
	for _, p := range extraProjects {
		p = strings.TrimSpace(p)
		if p != "" && !wanted[strings.ToLower(p)] {
			wanted[strings.ToLower(p)] = true
			projectNames = append(projectNames, p)
		}
	}

	// Copy campaign briefs & project working folders.
	for _, p := range projectNames {
		copyFileIfMissing(
			filepath.Join(legacyRoot, "campaigns", p+".md"),
			filepath.Join(target.Workspace.Root, "campaigns", p+".md"),
		)
		copyDirIfMissing(
			filepath.Join(legacyRoot, "campaigns", p),
			filepath.Join(target.Workspace.Root, "campaigns", p),
		)
	}

	// Open legacy workspace read-only via App.Open so we can read contacts/channels/interactions via Kition.
	if _, err := a.Open(ctx, legacyRoot, false, ""); err != nil {
		return fmt.Errorf("open legacy workspace: %w", err)
	}
	legacy, err := a.Workspace(legacyRoot)
	if err != nil {
		return err
	}

	// Ensure all custom contact fields from legacy exist on target before inserting rows.
	legacyFields, err := legacy.ContactFields(ctx)
	if err == nil {
		targetFields, _ := target.ContactFields(ctx)
		existingField := map[string]bool{}
		for _, f := range targetFields {
			if title, _ := f["title"].(string); title != "" {
				existingField[title] = true
			}
		}
		for _, f := range legacyFields {
			title, _ := f["title"].(string)
			kind, _ := f["type"].(string)
			if title == "" || existingField[title] {
				continue
			}
			var choices []string
			if raw, ok := f["choices"].([]string); ok {
				choices = raw
			}
			_, _ = target.AddContactField(ctx, title, kind, choices)
		}
	}

	// Ensure Campaign select choices include all wanted projects.
	for _, p := range projectNames {
		_, _ = target.CreateProject(ctx, p)
	}

	legacyContacts, err := legacy.Rows(ctx, "contacts")
	if err != nil {
		return err
	}
	matchedSlugs := map[string]bool{}
	var contactsToCopy []service.Row
	for _, r := range legacyContacts {
		camp := strings.ToLower(strings.TrimSpace(r.Text("Campaign")))
		if !wanted[camp] {
			continue
		}
		slug := strings.TrimSpace(r.Text("Slug"))
		if slug != "" {
			matchedSlugs[slug] = true
		}
		// Copy row with ID=0 so WriteRows creates new records in target's contacts.ktable.
		vals := map[string]any{}
		for k, v := range r.Values {
			if strings.HasPrefix(k, "_") || v == nil {
				continue
			}
			vals[k] = v
		}
		contactsToCopy = append(contactsToCopy, service.Row{Values: vals})
	}
	if len(contactsToCopy) > 0 {
		// Copy contacts in chunks to keep Kition steps bounded.
		if err := writeRowsChunked(ctx, target, "contacts", contactsToCopy); err != nil {
			return fmt.Errorf("copy contacts: %w", err)
		}
	}

	// Copy matching channels.
	if legacyChannels, err := legacy.Rows(ctx, "channels"); err == nil && len(matchedSlugs) > 0 {
		var channelsToCopy []service.Row
		for _, r := range legacyChannels {
			if !matchedSlugs[strings.TrimSpace(r.Text("Contact"))] {
				continue
			}
			vals := map[string]any{}
			for k, v := range r.Values {
				if strings.HasPrefix(k, "_") || v == nil {
					continue
				}
				vals[k] = v
			}
			channelsToCopy = append(channelsToCopy, service.Row{Values: vals})
		}
		if len(channelsToCopy) > 0 {
			_ = writeRowsChunked(ctx, target, "channels", channelsToCopy)
		}
	}

	// Copy matching interactions.
	if legacyInts, err := legacy.Rows(ctx, "interactions"); err == nil && len(matchedSlugs) > 0 {
		var intsToCopy []service.Row
		for _, r := range legacyInts {
			if !matchedSlugs[strings.TrimSpace(r.Text("Contact"))] {
				continue
			}
			vals := map[string]any{}
			for k, v := range r.Values {
				if strings.HasPrefix(k, "_") || v == nil {
					continue
				}
				vals[k] = v
			}
			intsToCopy = append(intsToCopy, service.Row{Values: vals})
		}
		if len(intsToCopy) > 0 {
			_ = writeRowsChunked(ctx, target, "interactions", intsToCopy)
			// The timeline opens the documents these point at (synced mail stays in the legacy
			// workspace's mail/ folder): bring them along.
			files := make([]string, 0, len(intsToCopy))
			for _, r := range intsToCopy {
				if f, _ := r.Values["File"].(string); f != "" {
					files = append(files, f)
				}
			}
			copyLegacyDocuments(legacyRoot, target.Workspace.Root, files)
		}
	}

	// Copy people dossiers, memory notes, and drafts for every matched contact slug.
	for slug := range matchedSlugs {
		copyFileIfMissing(
			filepath.Join(legacyRoot, "people", slug+".md"),
			filepath.Join(target.Workspace.Root, "people", slug+".md"),
		)
		copyFileIfMissing(
			filepath.Join(legacyRoot, "memory", slug+".md"),
			filepath.Join(target.Workspace.Root, "memory", slug+".md"),
		)
		copyDirIfMissing(
			filepath.Join(legacyRoot, "drafts", slug),
			filepath.Join(target.Workspace.Root, "drafts", slug),
		)
	}
	// Also copy flat draft files under drafts/ whose YAML frontmatter references a matched contact_id.
	if entries, err := os.ReadDir(filepath.Join(legacyRoot, "drafts")); err == nil && len(matchedSlugs) > 0 {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			srcPath := filepath.Join(legacyRoot, "drafts", e.Name())
			raw, rerr := os.ReadFile(srcPath)
			if rerr != nil {
				continue
			}
			for slug := range matchedSlugs {
				if strings.Contains(string(raw), "contact_id: "+slug) || strings.Contains(string(raw), `contact_id: "`+slug+`"`) {
					copyFileIfMissing(srcPath, filepath.Join(target.Workspace.Root, "drafts", e.Name()))
					break
				}
			}
		}
	}

	// Copy matching outreach_list_items in SQLite so queued list members follow their domain.
	if len(matchedSlugs) > 0 {
		for slug := range matchedSlugs {
			_, _ = a.DB.Exec(
				`INSERT OR IGNORE INTO outreach_list_items(workspace, list, member, name, contact, status, session, draft, evidence, error, updated_at)
				 SELECT ?, list, member, name, contact, status, session, draft, evidence, error, updated_at
				 FROM outreach_list_items WHERE workspace = ? AND contact = ?`,
				target.Workspace.Root, legacyRoot, slug,
			)
		}
	}

	// Copy lists/ markdown definitions if any exist.
	copyDirIfMissing(filepath.Join(legacyRoot, "lists"), filepath.Join(target.Workspace.Root, "lists"))

	_ = core.ContactsFile
	return nil
}

// repairedSites are the site workspaces whose interaction documents were checked this run.
var repairedSites sync.Map

// repairSiteDocuments fills in, once per run, the documents a site workspace's interactions point
// at but that it lacks, from the legacy workspace: builds before the migration copied them left
// the synced mail behind, so opening those timeline entries failed.
func (a *App) repairSiteDocuments(ctx context.Context, res map[string]any) {
	root, _ := res["root"].(string)
	if root == "" || a.Managed == "" || !isWorkspace(a.Managed) {
		return
	}
	if _, done := repairedSites.LoadOrStore(root, true); done {
		return
	}
	legacyRoot, err := filepath.EvalSymlinks(a.Managed)
	if err != nil {
		legacyRoot = a.Managed
	}
	if filepath.Clean(legacyRoot) == filepath.Clean(root) {
		return
	}
	ws, err := a.Workspace(root)
	if err != nil {
		return
	}
	rows, err := ws.Rows(ctx, "interactions")
	if err != nil {
		repairedSites.Delete(root)
		return
	}
	files := make([]string, 0, len(rows))
	for _, r := range rows {
		if f := r.Text("File"); f != "" {
			files = append(files, f)
		}
	}
	if n := copyLegacyDocuments(legacyRoot, root, files); n > 0 {
		log.Printf("outreach: restored %d timeline documents into %s from the legacy workspace", n, root)
	}
}

// attachmentLink is a link in a synced message's Attachments list (see service.RenderMessage).
var attachmentLink = regexp.MustCompile(`\]\(<([^>]+)>\)`)

// copyLegacyDocuments copies the workspace documents files names from legacyRoot into targetRoot
// where targetRoot lacks them, with the attachments a copied mail message links. It answers how
// many documents it copied. Paths that aren't readable workspace documents are skipped.
func copyLegacyDocuments(legacyRoot, targetRoot string, files []string) int {
	copied := 0
	for _, rel := range files {
		if service.DocumentPath(rel, false) != nil {
			continue
		}
		dst := filepath.Join(targetRoot, filepath.FromSlash(rel))
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		copyFileIfMissing(filepath.Join(legacyRoot, filepath.FromSlash(rel)), dst)
		data, err := os.ReadFile(dst)
		if err != nil {
			continue
		}
		copied++
		if !strings.HasPrefix(rel, "mail/") {
			continue
		}
		for _, m := range attachmentLink.FindAllStringSubmatch(string(data), -1) {
			att := path.Join(path.Dir(rel), m[1])
			if !strings.HasPrefix(att, "mail/attachments/") || strings.Contains(att, `\`) ||
				slices.ContainsFunc(strings.Split(att, "/"), func(p string) bool { return strings.HasPrefix(p, ".") }) {
				continue
			}
			copyFileIfMissing(filepath.Join(legacyRoot, filepath.FromSlash(att)), filepath.Join(targetRoot, filepath.FromSlash(att)))
		}
	}
	return copied
}

func writeRowsChunked(ctx context.Context, ws *Workspace, table string, rows []service.Row) error {
	const chunk = 50
	for i := 0; i < len(rows); i += chunk {
		end := min(i+chunk, len(rows))
		if err := ws.WriteRows(ctx, table, rows[i:end], "system:site-migrate"); err != nil {
			return err
		}
	}
	return nil
}

func copyFileIfMissing(src, dst string) {
	info, err := os.Stat(src)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if _, err := os.Stat(dst); err == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return
	}
	_ = os.WriteFile(dst, data, info.Mode().Perm())
}

func copyDirIfMissing(src, dst string) {
	info, err := os.Stat(src)
	if err != nil || !info.IsDir() {
		return
	}
	_ = filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if skipOnMove[d.Name()] {
			return nil
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			_ = os.MkdirAll(target, 0o755)
			return nil
		}
		copyFileIfMissing(p, target)
		return nil
	})
}

// SMTPAccountsList returns all configured global SMTP accounts for site settings pickers.
func (a *App) SMTPAccountsList(ctx context.Context) ([]service.SMTPAccount, error) {
	if a.Managed == "" {
		return []service.SMTPAccount{}, nil
	}
	root, err := filepath.EvalSymlinks(a.Managed)
	if err != nil {
		root = a.Managed
	}
	ws, err := a.Workspace(root)
	if err != nil {
		if _, oerr := a.OpenManaged(ctx); oerr != nil {
			return []service.SMTPAccount{}, nil
		}
		ws, err = a.Workspace(root)
		if err != nil {
			return []service.SMTPAccount{}, nil
		}
	}
	return ws.SMTPAccounts()
}

var _ = errors.New
