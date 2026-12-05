// SPDX-License-Identifier: AGPL-3.0-or-later

// Package services are the Go methods the page calls (Wails v3 bindings).
package services

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/app"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitserve"
)

// AppService opens workspaces and runs the page's actions.
type AppService struct {
	App       *app.App
	KitServer *kitserve.Server // nil when outreach isn't available
	// Unavailable says why outreach can't run here (no Kition SDK for this platform, …); "" when
	// it can.
	Unavailable string
}

// Status tells the page whether outreach can run in this app.
type Status struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}

// Status answers whether outreach is available, and why not.
func (s *AppService) Status() Status {
	return Status{Available: s.Unavailable == "", Reason: s.Unavailable}
}

// Call runs action on the workspace at root.
func (s *AppService) Call(ctx context.Context, root, action string, args map[string]any) (any, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	return s.App.Call(ctx, root, action, raw)
}

// OpenWorkspace opens the workspace in dir, or creates it from template.
func (s *AppService) OpenWorkspace(ctx context.Context, dir string, create bool, template string) (map[string]any, error) {
	return s.App.Open(ctx, dir, create, template)
}

// OpenDefaultWorkspace opens, or on first launch creates, ~/Documents/OutreachDex.
func (s *AppService) OpenDefaultWorkspace(ctx context.Context) (map[string]any, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, errors.New("The home folder isn't known.")
	}
	return s.App.OpenDefault(ctx, home)
}

// OpenSiteWorkspace opens the dedicated per-domain outreach workspace under
// <DataDir>/sites/<host>/outreach, migrating matching legacy records on first open.
func (s *AppService) OpenSiteWorkspace(ctx context.Context, host string, projects []string) (map[string]any, error) {
	return s.App.OpenSiteWorkspace(ctx, host, projects)
}

// SiteWorkspacePath returns the physical directory path of host's isolated outreach workspace.
func (s *AppService) SiteWorkspacePath(host string) string {
	return s.App.SiteWorkspaceDir(host)
}

// SMTPAccounts lists globally configured SMTP sender accounts for per-domain defaults.
func (s *AppService) SMTPAccounts(ctx context.Context) ([]map[string]any, error) {
	if s.Unavailable != "" {
		return []map[string]any{}, nil
	}
	list, err := s.App.SMTPAccountsList(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		out = append(out, map[string]any{
			"id":       a.ID,
			"name":     a.Name,
			"settings": a.Settings,
			"status":   a.Status,
		})
	}
	return out, nil
}

// Projects are the projects of the last workspace, for a site's 外联 settings.
func (s *AppService) Projects(ctx context.Context) ([]string, error) {
	if s.Unavailable != "" {
		return []string{}, nil
	}
	return s.App.Projects(ctx)
}

// KitPackage is a kit editor the page can mount.
type KitPackage struct {
	ID  string `json:"id"`
	URL string `json:"url"` // the package folder on the kit origin, the embed's kit.url
}

// Kits answers the kit editors, by kit id.
func (s *AppService) Kits() map[string]KitPackage {
	out := map[string]KitPackage{}
	if s.KitServer == nil {
		return out
	}
	for _, p := range s.KitServer.Packages {
		out[p.ID] = KitPackage{ID: p.ID, URL: s.KitServer.URL + "/" + p.Folder + "/"}
	}
	return out
}

// FileService is the editors' storage: workspace documents with versions.
type FileService struct{ App *app.App }

type FileRead struct {
	Bytes   []byte `json:"bytes"` // base64 in JSON
	Version string `json:"version"`
	Size    int    `json:"size"`
}

func (s *FileService) workspace(root string) (*core.Workspace, error) {
	ws, err := s.App.Workspace(root)
	if err != nil {
		return nil, err
	}
	return ws.Workspace, nil
}

func (s *FileService) Read(root, rel string) (FileRead, error) {
	ws, err := s.workspace(root)
	if err != nil {
		return FileRead{}, err
	}
	b, v, err := ws.Read(rel)
	trace("editor read %s: %d bytes, err %v", rel, len(b), err)
	if err != nil {
		return FileRead{}, err
	}
	return FileRead{Bytes: b, Version: v, Size: len(b)}, nil
}

func (s *FileService) Stamp(root, rel string) (*string, error) {
	ws, err := s.workspace(root)
	if err != nil {
		return nil, err
	}
	return ws.Stamp(rel)
}

// Write replaces rel while it is still at expected (nil creates it) and answers the new version.
func (s *FileService) Write(root, rel string, data []byte, expected *string) (string, error) {
	ws, err := s.workspace(root)
	if err != nil {
		return "", err
	}
	v, err := ws.Write(rel, data, expected)
	trace("editor write %s: %d bytes, err %v", rel, len(data), err)
	if err != nil {
		return "", err
	}
	s.App.Emit("workspace-changed", map[string]any{"root": root, "path": rel})
	return v, nil
}

// ResolveLink resolves a document's relative link to a workspace path.
func (s *FileService) ResolveLink(root, source, target string) (string, error) {
	ws, err := s.workspace(root)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(target, "/") || strings.Contains(target, `\`) {
		return "", errors.New("Links must point inside the workspace.")
	}
	rel := path.Clean(path.Join(path.Dir(source), target))
	if rel == "." || strings.HasPrefix(rel, "../") || rel == ".." {
		return "", errors.New("The link points outside the workspace.")
	}
	if path.Ext(rel) == "" {
		rel += ".md"
	}
	p, err := ws.File(rel)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
		return "", errors.New("The linked file doesn't exist.")
	}
	return rel, nil
}

// DocumentService tracks the documents open in editors, for host writes to reach them.
type DocumentService struct{ App *app.App }

func (s *DocumentService) Register(root, rel, session string) error {
	ws, err := s.App.Workspace(root)
	if err != nil {
		return err
	}
	if _, err := ws.Workspace.File(rel); err != nil {
		return err
	}
	trace("editor opened %s (session %s)", rel, session)
	return ws.Docs.Register(rel, session)
}

func (s *DocumentService) Unregister(root, rel, session string) {
	if ws, err := s.App.Workspace(root); err == nil {
		ws.Docs.Unregister(rel, session)
	}
}

// Reply answers a document-request: the results of its steps, or an error message.
func (s *DocumentService) Reply(root, id, session string, results []any, message string) error {
	ws, err := s.App.Workspace(root)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(results)
	if err != nil {
		return err
	}
	return ws.Docs.Reply(id, session, raw, message)
}

// SystemService opens things outside the app.
type SystemService struct {
	App     *app.App
	Quit    func()
	Version string
}

// MCPCommand is the command that connects Claude Code (in the person's own terminal) to 外联's
// MCP tools: this program's `outreach mcp`, which reaches the running app.
func (s *SystemService) MCPCommand() string {
	exe, err := os.Executable()
	if err != nil {
		exe = "sitemoment-desktop"
	}
	return "claude mcp add --scope user sitemoment-outreach -- '" + strings.ReplaceAll(exe, "'", `'\''`) + "' outreach mcp"
}

// AppVersion is the running version ("dev" outside a release build).
func (s *SystemService) AppVersion() string {
	if s.Version == "" {
		return "dev"
	}
	return s.Version
}

// OpenExternal opens a web or mail address, or a viewable attachment of the workspace, with the
// system's default application.
func (s *SystemService) OpenExternal(root, url, rel string) error {
	if url != "" {
		if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "mailto:") {
			return errors.New("This link isn't supported.")
		}
		return openWith(url)
	}
	ws, err := s.App.Workspace(root)
	if err != nil {
		return err
	}
	p, err := ws.Workspace.File(rel)
	if err != nil {
		return err
	}
	switch strings.ToLower(filepath.Ext(p)) {
	case ".pdf", ".png", ".jpg", ".jpeg", ".txt", ".csv", ".webp", ".gif":
		return openWith(p)
	}
	return errors.New("Open this attachment from the workspace folder.")
}

// RevealWorkspace shows an open workspace's folder in Finder.
func (s *SystemService) RevealWorkspace(root string) error {
	if _, err := s.App.Workspace(root); err != nil {
		return err
	}
	return openWith(root)
}

// openWith hands target to the system's opener (open on macOS, explorer on Windows, xdg-open
// elsewhere), which returns once the default application has it.
func openWith(target string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("/usr/bin/open", target).Run()
	case "windows":
		return exec.Command("explorer", target).Run()
	}
	return exec.Command("xdg-open", target).Run()
}

// QuitApp closes the app after the page confirmed it may.
func (s *SystemService) QuitApp() { s.Quit() }

// Log records a message from the page (its errors, and editor events in debug mode) in the
// app's log: the web view's own console isn't visible in the app.
func (s *SystemService) Log(level, message string) { log.Printf("page %s: %s", level, message) }

var debug = os.Getenv("OUTREACHDEX_DEBUG") != ""

func trace(format string, args ...any) {
	if debug {
		log.Printf(format, args...)
	}
}
