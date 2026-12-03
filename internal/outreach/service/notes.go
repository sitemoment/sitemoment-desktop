// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
)

// Frontmatter is a Markdown document with meta as its front matter, one `key: <JSON>` line per
// key in sorted order, then body.
func Frontmatter(meta map[string]any, body string) string {
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("---\n")
	for _, k := range keys {
		var v bytes.Buffer
		enc := json.NewEncoder(&v)
		enc.SetEscapeHTML(false)
		enc.Encode(meta[k])
		fmt.Fprintf(&b, "%s: %s\n", k, strings.TrimSpace(v.String()))
	}
	b.WriteString("---\n\n")
	b.WriteString(body)
	return b.String()
}

// Metadata reads a document's front matter: each `key: value` line, the value as JSON when it
// parses, else as text.
func Metadata(text string) map[string]any {
	meta := map[string]any{}
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return meta
	}
	head, _, ok := strings.Cut(rest, "\n---")
	if !ok {
		return meta
	}
	for _, line := range strings.Split(head, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		var v any
		if json.Unmarshal([]byte(value), &v) != nil {
			v = value
		}
		meta[strings.TrimSpace(key)] = v
	}
	return meta
}

// Body is a document's text after its front matter.
func Body(text string) string {
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		if _, body, ok := strings.Cut(rest, "\n---"); ok {
			return strings.TrimLeft(strings.TrimPrefix(body, "\n"), "\n")
		}
	}
	return text
}

// DocumentPath checks that path is a Markdown document the page may read, or with writable one
// it may edit as a plain document (notes and campaigns; dossiers and drafts have their own
// actions).
func DocumentPath(path string, writable bool) error {
	folders := []string{"notes", "campaigns", "people", "memory", "intake", "mail", "drafts", "sources"}
	if writable {
		folders = folders[:2]
	}
	parts := strings.Split(path, "/")
	if !strings.HasSuffix(path, ".md") || strings.Contains(path, `\`) || !slices.Contains(folders, parts[0]) ||
		slices.ContainsFunc(parts, func(p string) bool { return p == "" || strings.HasPrefix(p, ".") }) {
		if writable {
			return errors.New("General editing only supports Markdown under notes/ and campaigns/. Use the dedicated tools for contact dossiers and drafts.")
		}
		return errors.New("Choose a Markdown document in the workspace.")
	}
	return nil
}

// markdown lists the Markdown files under folder (workspace-relative, slash-separated), skipping
// symbolic links.
func (s *Service) markdown(folder string) ([]string, error) {
	root, err := s.Workspace.File(folder)
	if err != nil {
		return nil, err
	}
	var out []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".md") {
			rel, err := filepath.Rel(s.Workspace.Root, path)
			if err != nil {
				return err
			}
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out, err
}

// Documents lists the workspace's Markdown documents the page may open.
func (s *Service) Documents() ([]string, error) {
	out := []string{}
	for _, folder := range []string{"notes", "campaigns", "people", "memory", "intake", "mail", "drafts"} {
		files, err := s.markdown(folder)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if DocumentPath(f, false) == nil {
				out = append(out, f)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// ReadNote reads a Markdown document where it is: in its open editor, or through kit.note.
func (s *Service) ReadNote(ctx context.Context, path string) (string, error) {
	out, err := s.Docs.Execute(ctx, path, "text.read", map[string]any{}, "system:notes")
	// A read can race the page closing the editor; reading again goes to the headless kit. Only a
	// read is retried, never a write that may have been applied.
	if err != nil && err.Error() == "The editor was closed. Try again." {
		out, err = s.Docs.Execute(ctx, path, "text.read", map[string]any{}, "system:notes")
	}
	if err != nil {
		return "", err
	}
	var read struct {
		Text *string `json:"text"`
	}
	if json.Unmarshal(out, &read) != nil || read.Text == nil {
		return "", fmt.Errorf("text.read answered %.200s", out)
	}
	return *read.Text, nil
}

// putNew creates path with text unless it exists already.
func (s *Service) putNew(path, text string) error {
	if _, err := s.Workspace.Write(path, []byte(text), nil); err != nil && !errors.Is(err, core.ErrConflict) {
		return err
	}
	return nil
}

// EnsureDossier makes people/<slug>.md for a contact that has none, with the sections the Agent
// writes between its markers.
func (s *Service) EnsureDossier(slug, name, background, hook, campaign string) error {
	path := "people/" + slug + ".md"
	if v, err := s.Workspace.Stamp(path); err != nil || v != nil {
		return err
	}
	return s.putNew(path, Frontmatter(map[string]any{"contact_id": slug, "campaign": campaign},
		"# "+name+"\n\n## Background\n"+background+"\n\n## Hook\n"+hook+
			"\n\n## AI analysis\n<!-- agent:analysis -->\n\n<!-- /agent:analysis -->\n\n## Channel suggestions\n<!-- agent:channels -->\n\n<!-- /agent:channels -->\n\n## My notes\n"))
}

// Draft is a message draft: drafts/<slug>/<file>.md.
type Draft struct {
	Path     string         `json:"path"`
	Metadata map[string]any `json:"metadata"`
	Body     string         `json:"body"`
}

// Drafts lists the drafts, of one contact when slug isn't "", newest first.
func (s *Service) Drafts(ctx context.Context, slug string) ([]Draft, error) {
	// A contact's drafts are drafts/<slug>/…: only that folder is read for one contact.
	folder := "drafts"
	if slug != "" && !strings.HasPrefix(slug, ".") && !strings.ContainsAny(slug, `/\`) {
		folder += "/" + slug
	}
	paths, err := s.markdown(folder)
	if err != nil {
		return nil, err
	}
	out := []Draft{}
	for _, p := range paths {
		text, err := s.ReadNote(ctx, p)
		if err != nil {
			return nil, err
		}
		meta := Metadata(text)
		if slug == "" || meta["contact_id"] == slug {
			out = append(out, Draft{Path: p, Metadata: meta, Body: Body(text)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path > out[j].Path })
	return out, nil
}

// agentSections are the dossier sections the Agent writes, between its markers.
var agentSections = []string{"analysis", "channels"}

// DossierSection is the text between a dossier's markers for section, "" when it has none.
func DossierSection(text, section string) string {
	start, end := "<!-- agent:"+section+" -->", "<!-- /agent:"+section+" -->"
	_, rest, ok := strings.Cut(text, start)
	if !ok {
		return ""
	}
	body, _, ok := strings.Cut(rest, end)
	if !ok {
		return ""
	}
	return strings.TrimSpace(body)
}

// WriteSection replaces what the Agent wrote in a section of a contact's dossier (analysis or
// channels); the rest of the dossier is the person's.
func (s *Service) WriteSection(ctx context.Context, slug, section, content string) error {
	if !slices.Contains(agentSections, section) {
		return errors.New("The Agent can only change the AI analysis and channel suggestions.")
	}
	if strings.Contains(content, "<!-- agent:") || strings.Contains(content, "<!-- /agent:") {
		return errors.New("Section content can't contain Agent boundary markers.")
	}
	contact, err := s.Contact(ctx, slug)
	if err != nil {
		return err
	}
	if err := s.EnsureDossier(slug, contact.Text("Name"), contact.Text("Affiliation"), contact.Text("Hook"), contact.Text("Campaign")); err != nil {
		return err
	}
	path := "people/" + slug + ".md"
	text, err := s.ReadNote(ctx, path)
	if err != nil {
		return err
	}
	startMark, endMark := "<!-- agent:"+section+" -->", "<!-- /agent:"+section+" -->"
	i := strings.Index(text, startMark)
	if i < 0 {
		return errors.New("The dossier is missing the Agent section marker.")
	}
	start := i + len(startMark)
	j := strings.Index(text[start:], endMark)
	if j < 0 {
		return errors.New("The dossier is missing the Agent section end marker.")
	}
	end := start + j
	_, err = s.Docs.Execute(ctx, path, "text.replace", map[string]any{"from": utf8.RuneCountInString(text[:start]), "to": utf8.RuneCountInString(text[:end]), "unit": "scalar",
		"expected": text[start:end], "text": "\n" + strings.TrimSpace(content) + "\n"}, "system:agent")
	return err
}

// Analysis is a contact's latest Agent analysis (its dossier section), and when and in which
// Agent session it was written.
func (s *Service) Analysis(ctx context.Context, slug string) (map[string]any, error) {
	path := "people/" + slug + ".md"
	text := ""
	if v, err := s.Workspace.Stamp(path); err != nil {
		return nil, err
	} else if v != nil {
		note, err := s.ReadNote(ctx, path)
		if err != nil {
			return nil, err
		}
		text = DossierSection(note, "analysis")
	}
	out := map[string]any{"path": path, "text": text, "at": nil, "session": nil}
	var at int64
	var session string
	if s.DB.QueryRow(`SELECT at, session FROM outreach_agent_activity WHERE workspace = ? AND tool = 'dossier.write_section' AND contact = ? AND ok = 1 ORDER BY id DESC LIMIT 1`,
		s.Workspace.Root, slug).Scan(&at, &session) == nil {
		out["at"], out["session"] = at, session
	}
	return out, nil
}
