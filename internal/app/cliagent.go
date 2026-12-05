// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/cliagent"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

const cliAgentSettingsKey = "cliagent.settings"

// CLIAgentState is the full snapshot needed by both Settings → CLI Agent and the right-hand terminal pane.
type CLIAgentState struct {
	Settings        cliagent.Settings        `json:"settings"`
	Agents          []cliagent.DetectedAgent `json:"agents"`
	DefaultResolved string                   `json:"defaultResolved"`
	Sessions        []cliagent.SessionInfo   `json:"sessions"`
	SMCLIPath       string                   `json:"smCliPath"`
}

// StartCLIAgentRequest launches a new interactive CLI agent session.
type StartCLIAgentRequest struct {
	SiteID        int64  `json:"siteId"`
	Agent         string `json:"agent"`
	Cwd           string `json:"cwd"`
	Title         string `json:"title"`
	InitialPrompt string `json:"initialPrompt"`
	Cols          int    `json:"cols"`
	Rows          int    `json:"rows"`
}

// CLIAgentService exposes Orca-style local CLI agent management to the frontend.
type CLIAgentService struct {
	Store   *store.Store
	Manager *cliagent.Manager
	DataDir string
}

// workspaceDir returns a dedicated directory inside SiteMoment's own DataDir
// (e.g. ~/Library/Application Support/SiteMoment/sites/<host> or .../sites/all)
// so unbound sites never open a CLI agent in the user's home folder, and each
// domain's outreach directory (<DataDir>/sites/<host>/outreach) sits right inside it.
func (s *CLIAgentService) workspaceDir(host string) string {
	if strings.TrimSpace(s.DataDir) == "" {
		return ""
	}
	sub := "all"
	if h := sanitizeWorkspaceName(host); h != "" {
		sub = h
	}
	dir := filepath.Join(s.DataDir, "sites", sub)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	// Drop a .sitemoment marker inside per-site workspaces so sitemoment MCP resolves the site automatically.
	if host != "" {
		marker := filepath.Join(dir, ".sitemoment")
		if _, err := os.Stat(marker); os.IsNotExist(err) {
			_ = os.WriteFile(marker, []byte(strings.TrimSpace(host)+"\n"), 0o644)
		}
	}
	return dir
}

func sanitizeWorkspaceName(host string) string {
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

func (s *CLIAgentService) loadSettings(ctx context.Context) cliagent.Settings {
	def := cliagent.DefaultSettings()
	if s.Store == nil {
		return def
	}
	raw, err := s.Store.Setting(ctx, cliAgentSettingsKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return def
	}
	var loaded cliagent.Settings
	if err := json.Unmarshal([]byte(raw), &loaded); err != nil {
		return def
	}
	return loaded.Normalize()
}

// State returns current settings, detected local CLIs, resolved default agent, and active sessions.
func (s *CLIAgentService) State(ctx context.Context) (CLIAgentState, error) {
	cfg := s.loadSettings(ctx)
	agents, resolved := cliagent.DetectAll(cfg)
	sessions := []cliagent.SessionInfo{}
	if s.Manager != nil {
		sessions = s.Manager.List()
	}
	return CLIAgentState{
		Settings:        cfg,
		Agents:          agents,
		DefaultResolved: resolved,
		Sessions:        sessions,
		SMCLIPath:       cliagent.InstalledSMShim(),
	}, nil
}

// InstallSMCLI installs the ~/.local/bin/sitemoment fast local CLI shim pointing to this binary.
func (s *CLIAgentService) InstallSMCLI(ctx context.Context) (CLIAgentState, error) {
	if _, err := cliagent.InstallSMShim(""); err != nil {
		return CLIAgentState{}, err
	}
	return s.State(ctx)
}

// SaveSettings persists CLI agent settings and returns the refreshed state.
func (s *CLIAgentService) SaveSettings(ctx context.Context, cfg cliagent.Settings) (CLIAgentState, error) {
	cfg = cfg.Normalize()
	if s.Store != nil {
		raw, err := json.Marshal(cfg)
		if err != nil {
			return CLIAgentState{}, err
		}
		if err := s.Store.SetSetting(ctx, cliAgentSettingsKey, string(raw)); err != nil {
			return CLIAgentState{}, err
		}
	}
	return s.State(ctx)
}

// RefreshAgents re-scans local PATH and common install locations for CLI agents.
func (s *CLIAgentService) RefreshAgents(ctx context.Context) (CLIAgentState, error) {
	return s.State(ctx)
}

// buildSiteMomentContextHint produces a compact (~55-token) context note injected
// via official CLI flags (--append-system-prompt for Claude Code, -c developer_instructions
// for Codex) so the agent immediately knows the active site, isolated outreach folder,
// enabled SiteMoment skills, and `sitemoment` CLI commands instead of scanning ~/code.
func buildSiteMomentContextHint(host, dataDir string, enabledSkills []string) string {
	host = strings.TrimSpace(host)
	dataDir = strings.TrimSpace(dataDir)
	skillPart := ""
	if len(enabledSkills) > 0 {
		skillPart = " Enabled SiteMoment skills: " + strings.Join(enabledSkills, ", ") + "."
		for _, id := range enabledSkills {
			if id == "seo-static-audit" && dataDir != "" {
				script := filepath.Join(dataDir, "skills", "seo-static-audit", "scripts", "audit_seo.py")
				skillPart += " For static SEO audits run `python3 '" + script + "' <url-or-dist>`."
				break
			}
		}
	}
	if host != "" {
		outreachPart := ""
		if dataDir != "" {
			if sub := sanitizeWorkspaceName(host); sub != "" {
				outreachPart = " Outreach dir: " + filepath.Join(dataDir, "sites", sub, "outreach") + "."
			}
		}
		return "You are running inside SiteMoment Desktop. Active site: " + host + "." + outreachPart + skillPart +
			" Use the local `sitemoment` CLI (~/.local/bin/sitemoment) for all SiteMoment data, SEO research, backlinks, and operations (do not scan ~/code or ~/Library/Application Support): " +
			"sitemoment help | sites | brief | queue | search | traffic | page <url> | health | outreach | backlinks list|kit|set|verify | check <url> | mxdp spec|status|connect | seo balance | kw suggest|lookup|search|kd|ideas|competitor | serp | trends."
	}
	return "You are running inside SiteMoment Desktop (all sites)." + skillPart +
		" Use the local `sitemoment` CLI (~/.local/bin/sitemoment) for all SiteMoment data, SEO research, backlinks, and operations (do not scan ~/code or ~/Library/Application Support): " +
		"sitemoment help | sites | brief --site <host> | queue --all | search | traffic | page <url> | health | outreach | backlinks list|kit|set|verify | check <url> | mxdp spec|status|connect | seo balance | kw suggest|lookup|search|kd|ideas|competitor | serp | trends."
}

// Start launches a new CLI agent PTY session.
// Working directory priority:
//  1. Explicit req.Cwd
//  2. Site's bound code repository (site.RepoPath)
//  3. Dedicated SiteMoment workspace directory (<DataDir>/sites/<host> or .../all)
func (s *CLIAgentService) Start(ctx context.Context, req StartCLIAgentRequest) (cliagent.SessionInfo, error) {
	cfg := s.loadSettings(ctx)
	cwd := strings.TrimSpace(req.Cwd)
	title := strings.TrimSpace(req.Title)
	host := ""
	if req.SiteID > 0 && s.Store != nil {
		if site, err := s.Store.Site(ctx, req.SiteID); err == nil {
			host = site.Host
			if cwd == "" && strings.TrimSpace(site.RepoPath) != "" {
				cwd = site.RepoPath
			}
			if title == "" {
				agentLabel := req.Agent
				if agentLabel == "" || agentLabel == "auto" {
					_, resolved := cliagent.DetectAll(cfg)
					agentLabel = resolved
				}
				if spec, ok := cliagent.SpecByID(agentLabel); ok {
					agentLabel = spec.Name
				} else if agentLabel == "shell" {
					agentLabel = "终端"
				}
				title = agentLabel + " · " + site.Host
			}
		}
	}
	if cwd == "" {
		cwd = s.workspaceDir(host)
	}
	exe, _ := os.Executable()
	if cfg.ShouldInjectContext() && cliagent.InstalledSMShim() == "" && exe != "" && !strings.HasSuffix(exe, ".test") {
		_, _ = cliagent.InstallSMShim(exe)
	}
	enabledSkills := (&SkillService{Store: s.Store, DataDir: s.DataDir}).EnabledIDs(ctx)
	return s.Manager.Start(cliagent.StartOptions{
		SiteID:        req.SiteID,
		Agent:         req.Agent,
		Cwd:           cwd,
		Title:         title,
		ContextHint:   buildSiteMomentContextHint(host, s.DataDir, enabledSkills),
		InitialPrompt: req.InitialPrompt,
		Cols:          req.Cols,
		Rows:          req.Rows,
		Settings:      cfg,
		SiteMomentExe: exe,
	})
}

// Write forwards raw terminal keystrokes to a running PTY session.
func (s *CLIAgentService) Write(_ context.Context, sessionID string, data string) error {
	return s.Manager.Write(sessionID, data)
}

// SendPrompt injects a structured prompt into a running CLI agent via bracketed paste + delayed Enter.
func (s *CLIAgentService) SendPrompt(_ context.Context, sessionID string, prompt string) error {
	return s.Manager.SendPrompt(sessionID, prompt)
}

// Resize updates the PTY dimensions for a running session.
func (s *CLIAgentService) Resize(_ context.Context, sessionID string, cols int, rows int) error {
	return s.Manager.Resize(sessionID, cols, rows)
}

// Stop terminates a running CLI agent session.
func (s *CLIAgentService) Stop(_ context.Context, sessionID string) error {
	return s.Manager.Stop(sessionID)
}

// Remove stops (if needed) and removes a session from the session list.
func (s *CLIAgentService) Remove(_ context.Context, sessionID string) error {
	return s.Manager.Remove(sessionID)
}

// Buffer returns the scrollback snapshot for re-attaching an xterm.js view.
func (s *CLIAgentService) Buffer(_ context.Context, sessionID string) (cliagent.BufferSnapshot, error) {
	return s.Manager.Buffer(sessionID)
}

// Sessions lists all active and recent CLI agent sessions.
func (s *CLIAgentService) Sessions(_ context.Context) []cliagent.SessionInfo {
	if s.Manager == nil {
		return []cliagent.SessionInfo{}
	}
	return s.Manager.List()
}

// Shutdown terminates every live CLI agent PTY session.
func (s *CLIAgentService) Shutdown() {
	if s.Manager != nil {
		s.Manager.Shutdown()
	}
}
