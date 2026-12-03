// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail"
)

// Projects: a contact's Campaign is its project. A workspace's projects are the configuration's
// campaigns together with the Campaign values its contacts have; each may have a brief at
// campaigns/<name>.md, which the Agent reads before working for one of its people.

// briefStub is a new project's brief, for the owner to fill in.
func briefStub(name string) string {
	return fmt.Sprintf("# %s\n\nWhat this project is, who its people are, what you can offer them and what to avoid. The Agent reads this brief before analysing or drafting for anyone in the project “%s”, and never uses it for people of another project.\n", name, name)
}

// ensureBrief creates a project's brief from the stub unless it exists, and answers its path.
func (s *Service) ensureBrief(name string) (string, error) {
	path := core.BriefPath(name)
	stamp, err := s.Workspace.Stamp(path)
	if err != nil {
		return "", err
	}
	if stamp == nil {
		if _, err := s.Workspace.Write(path, []byte(briefStub(name)), nil); err != nil && !errors.Is(err, core.ErrConflict) {
			return "", err
		}
	}
	return path, nil
}

// Projects are the workspace's project names: the configuration's, then the other Campaign values
// contacts have, in the order first seen.
func (s *Service) Projects(ctx context.Context) ([]string, error) {
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	rows, err := s.Rows(ctx, "contacts")
	if err != nil {
		return nil, err
	}
	names := slices.Clone(config.Contacts.Campaigns)
	for _, r := range rows {
		if c := r.Text("Campaign"); c != "" && !slices.Contains(names, c) {
			names = append(names, c)
		}
	}
	return names, nil
}

// CreateProject makes a new project in one action: a choice of the contacts table's Campaign
// select (through the open editor when there is one), a brief from the stub unless one exists,
// and the name in the configuration's `[contacts] campaigns`, edited line by line. The
// configuration comes last, so a failure before it leaves nothing a retry would call a duplicate.
func (s *Service) CreateProject(ctx context.Context, name string) (map[string]any, error) {
	name, err := core.ProjectName(name)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	known, err := s.Projects(ctx)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(known, func(k string) bool { return strings.EqualFold(k, name) }) {
		return nil, fmt.Errorf("A project named “%s” already exists.", name)
	}
	if err := s.ensureChoices(ctx, "Campaign", []string{name}); err != nil {
		return nil, err
	}
	path, err := s.ensureBrief(name)
	if err != nil {
		return nil, err
	}
	if err := s.Workspace.AddCampaign(name); err != nil {
		return nil, err
	}
	return map[string]any{"name": name, "brief": path}, nil
}

// ProjectBrief answers the path of a project's brief, creating it from the stub when the
// project has none yet.
func (s *Service) ProjectBrief(name string) (map[string]any, error) {
	name, err := core.ProjectName(name)
	if err != nil {
		return nil, err
	}
	path, err := s.ensureBrief(name)
	return map[string]any{"name": name, "brief": path}, err
}

// ProjectMaterials lists a project's brief (and whether it exists yet) and its working material
// in campaigns/<name>/: the Markdown documents, which open like any workspace document, and by
// path the other files a person put there, which the app leaves alone.
func (s *Service) ProjectMaterials(name string) (map[string]any, error) {
	name, err := core.ProjectName(name)
	if err != nil {
		return nil, err
	}
	brief := core.BriefPath(name)
	stamp, err := s.Workspace.Stamp(brief)
	if err != nil {
		return nil, err
	}
	documents, files := []string{}, []string{}
	root, err := s.Workspace.File(core.MaterialsFolder(name))
	if err != nil {
		return nil, err
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		// Hidden files and folders and symbolic links aren't material.
		if path != root && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(s.Workspace.Root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if strings.HasSuffix(rel, ".md") && DocumentPath(rel, true) == nil {
			documents = append(documents, rel)
		} else {
			files = append(files, rel)
		}
		return nil
	})
	sort.Strings(documents)
	sort.Strings(files)
	return map[string]any{"name": name, "brief": brief, "brief_exists": stamp != nil, "folder": core.MaterialsFolder(name), "documents": documents, "files": files}, err
}

// CreateProjectDocument starts a Markdown document titled title in a project's folder; an
// existing one is never replaced.
func (s *Service) CreateProjectDocument(name, title string) (map[string]any, error) {
	name, err := core.ProjectName(name)
	if err != nil {
		return nil, err
	}
	if title, err = core.DocumentTitle(title); err != nil {
		return nil, err
	}
	path := core.MaterialsFolder(name) + "/" + title + ".md"
	if err := DocumentPath(path, true); err != nil {
		return nil, err
	}
	if _, err := s.Workspace.Write(path, []byte("# "+title+"\n"), nil); err != nil {
		if errors.Is(err, core.ErrConflict) {
			return nil, fmt.Errorf("A document named “%s” already exists in this project.", title)
		}
		return nil, err
	}
	return map[string]any{"path": path}, nil
}

// MailMessages are the synced messages, each with the slugs of the contacts whose email channels
// sent or received it (`contacts`), so the page can show a message in its people's projects.
func (s *Service) MailMessages(ctx context.Context) ([]map[string]any, error) {
	rows, err := s.MailRows(ctx)
	if err != nil || len(rows) == 0 {
		return rows, err
	}
	channels, err := s.Rows(ctx, "channels")
	if err != nil {
		return nil, err
	}
	owners := map[string][]string{}
	for _, c := range channels {
		if c.Text("Kind") == "email" && c.Text("Contact") != "" {
			address := strings.ToLower(strings.TrimSpace(c.Text("Value")))
			if !slices.Contains(owners[address], c.Text("Contact")) {
				owners[address] = append(owners[address], c.Text("Contact"))
			}
		}
	}
	for _, row := range rows {
		text := func(k string) string { v, _ := row[k].(string); return v }
		contacts := []string{}
		for _, address := range mail.Addresses(text("from") + " " + text("to")) {
			for _, slug := range owners[address] {
				if !slices.Contains(contacts, slug) {
					contacts = append(contacts, slug)
				}
			}
		}
		row["contacts"] = contacts
	}
	return rows, nil
}
