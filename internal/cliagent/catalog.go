// SPDX-License-Identifier: AGPL-3.0-or-later
// Package cliagent manages local CLI coding agents (Claude Code, Antigravity,
// Codex, Gemini, Grok, Cursor, or a blank login shell) inside real PTY sessions.
// Agent command presets and bracketed-paste prompt injection are informed by
// stablyai/orca (MIT).
package cliagent

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// PermissionMode controls the approval flags passed when launching CLI agents.
type PermissionMode string

const (
	PermissionYolo   PermissionMode = "yolo"
	PermissionAuto   PermissionMode = "auto"
	PermissionManual PermissionMode = "manual"
)

// PromptMode describes how an initial prompt is delivered to a CLI agent on startup.
type PromptMode string

const (
	PromptArgv            PromptMode = "argv"                    // positional prompt arg
	PromptArgvSep         PromptMode = "argv-sep"                // `-- <prompt>`
	PromptFlagInteractive PromptMode = "flag-prompt-interactive" // `--prompt-interactive <prompt>`
	PromptStdin           PromptMode = "stdin"                   // injected via bracketed paste after start
)

// AgentSpec defines a supported local CLI agent.
type AgentSpec struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	DetectCmd       string     `json:"detectCmd"`
	Aliases         []string   `json:"aliases,omitempty"`
	YoloArgs        string     `json:"yoloArgs"`
	AutoArgs        string     `json:"autoArgs"`
	BaseArgs        []string   `json:"baseArgs,omitempty"`
	PromptMode      PromptMode `json:"promptMode"`
	SupportsAutoMCP bool       `json:"supportsAutoMcp"`
	Description     string     `json:"description"`
}

// AgentUserConfig stores user customizations for a single CLI agent.
type AgentUserConfig struct {
	Enabled         *bool  `json:"enabled,omitempty"`
	CommandOverride string `json:"commandOverride"`
	ExtraArgs       string `json:"extraArgs"`
}

// Settings holds persisted CLI agent preferences (stored under "cliagent.settings").
type Settings struct {
	DefaultAgent    string                     `json:"defaultAgent"`            // "auto", "shell", or an agent ID
	PermissionMode  PermissionMode             `json:"permissionMode"`          // "yolo", "auto", "manual"
	InjectContext   *bool                      `json:"injectContext,omitempty"` // default true: inject tiny ~45-token SiteMoment CLI context for claude/codex
	AutoInjectMCP   bool                       `json:"autoInjectMcp"`           // opt-in: inject sitemoment MCP for claude/codex
	StatusDetection bool                       `json:"statusDetection"`         // infer working/waiting from PTY activity
	Agents          map[string]AgentUserConfig `json:"agents"`
}

// DetectedAgent combines static spec, runtime detection, and effective command preview.
type DetectedAgent struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	DetectCmd       string     `json:"detectCmd"`
	Description     string     `json:"description"`
	Installed       bool       `json:"installed"`
	BinaryPath      string     `json:"binaryPath"`
	Enabled         bool       `json:"enabled"`
	IsDefault       bool       `json:"isDefault"`
	CommandOverride string     `json:"commandOverride"`
	ExtraArgs       string     `json:"extraArgs"`
	PreviewCommand  string     `json:"previewCommand"`
	YoloArgs        string     `json:"yoloArgs"`
	AutoArgs        string     `json:"autoArgs"`
	SupportsAutoMCP bool       `json:"supportsAutoMcp"`
	PromptMode      PromptMode `json:"promptMode"`
}

// Catalog returns the ordered list of supported CLI agents.
func Catalog() []AgentSpec {
	return []AgentSpec{
		{
			ID:              "claude",
			Name:            "Claude",
			DetectCmd:       "claude",
			YoloArgs:        "--dangerously-skip-permissions",
			AutoArgs:        "--permission-mode auto",
			PromptMode:      PromptArgvSep,
			SupportsAutoMCP: true,
			Description:     "Anthropic Claude Code CLI，默认自动注入极简 SiteMoment 上下文提示（sitemoment CLI）",
		},
		{
			ID:          "antigravity",
			Name:        "Antigravity",
			DetectCmd:   "agy",
			YoloArgs:    "--dangerously-skip-permissions",
			AutoArgs:    "--mode auto",
			PromptMode:  PromptFlagInteractive,
			Description: "Google Antigravity CLI (agy)，支持交互式提示注入",
		},
		{
			ID:              "codex",
			Name:            "Codex",
			DetectCmd:       "codex",
			YoloArgs:        "--dangerously-bypass-approvals-and-sandbox",
			AutoArgs:        "--approve-for-me",
			PromptMode:      PromptArgv,
			SupportsAutoMCP: true,
			Description:     "OpenAI Codex CLI，默认自动注入极简 SiteMoment 上下文提示（sitemoment CLI）",
		},
		{
			ID:          "gemini",
			Name:        "Gemini",
			DetectCmd:   "gemini",
			YoloArgs:    "--yolo",
			AutoArgs:    "--approval-mode auto_edit",
			PromptMode:  PromptFlagInteractive,
			Description: "Google Gemini CLI",
		},
		{
			ID:          "grok",
			Name:        "Grok",
			DetectCmd:   "grok",
			YoloArgs:    "--permission-mode bypassPermissions",
			AutoArgs:    "--permission-mode auto",
			PromptMode:  PromptArgvSep,
			Description: "xAI Grok CLI",
		},
		{
			ID:          "cursor",
			Name:        "Cursor",
			DetectCmd:   "cursor-agent",
			YoloArgs:    "--yolo",
			AutoArgs:    "--auto-review",
			PromptMode:  PromptArgv,
			Description: "Cursor Agent CLI (cursor-agent)",
		},
	}
}

// SpecByID returns the catalog specification for id.
func SpecByID(id string) (AgentSpec, bool) {
	for _, s := range Catalog() {
		if s.ID == id {
			return s, true
		}
	}
	return AgentSpec{}, false
}

// DefaultSettings returns conservative, native-CLI-identical defaults:
// manual permissions (no hidden approval flags), automatic tiny ~45-token
// SiteMoment CLI context hint for claude/codex, and no forced --mcp-config injection
// so sessions stay fast without multi-thousand-token MCP schema overhead.
func DefaultSettings() Settings {
	inject := true
	return Settings{
		DefaultAgent:    "auto",
		PermissionMode:  PermissionManual,
		InjectContext:   &inject,
		AutoInjectMCP:   false,
		StatusDetection: true,
		Agents:          map[string]AgentUserConfig{},
	}
}

// ShouldInjectContext reports whether SiteMoment should pass the compact CLI
// context hint to Claude Code / Codex on launch (defaults to true).
func (s Settings) ShouldInjectContext() bool {
	if s.InjectContext == nil {
		return true
	}
	return *s.InjectContext
}

// Normalize fills empty/invalid settings fields with safe defaults.
func (s Settings) Normalize() Settings {
	if s.DefaultAgent == "" {
		s.DefaultAgent = "auto"
	}
	switch s.PermissionMode {
	case PermissionYolo, PermissionAuto, PermissionManual:
	default:
		s.PermissionMode = PermissionManual
	}
	if s.InjectContext == nil {
		inject := true
		s.InjectContext = &inject
	}
	if s.Agents == nil {
		s.Agents = map[string]AgentUserConfig{}
	}
	return s
}

// IsEnabled reports whether an agent is enabled in settings (defaults to true).
func (s Settings) IsEnabled(id string) bool {
	if cfg, ok := s.Agents[id]; ok && cfg.Enabled != nil {
		return *cfg.Enabled
	}
	return true
}

// PermissionArgsFor returns the permission flags for spec under mode.
func PermissionArgsFor(spec AgentSpec, mode PermissionMode) string {
	switch mode {
	case PermissionYolo:
		return spec.YoloArgs
	case PermissionAuto:
		if spec.AutoArgs != "" {
			return spec.AutoArgs
		}
		return ""
	default:
		return ""
	}
}

// PreviewCommand formats the human-readable launch command shown in Settings.
func PreviewCommand(spec AgentSpec, settings Settings) string {
	cfg := settings.Agents[spec.ID]
	cmd := strings.TrimSpace(cfg.CommandOverride)
	if cmd == "" {
		cmd = spec.DetectCmd
	}
	parts := []string{cmd}
	if perm := strings.TrimSpace(PermissionArgsFor(spec, settings.PermissionMode)); perm != "" {
		parts = append(parts, perm)
	}
	if extra := strings.TrimSpace(cfg.ExtraArgs); extra != "" {
		parts = append(parts, extra)
	}
	return strings.Join(parts, " ")
}

// SearchDirs returns candidate executable directories, covering Finder/Dock launches
// where macOS inherits a minimal PATH without nvm, homebrew, or ~/.local/bin.
func SearchDirs() []string {
	seen := map[string]bool{}
	var dirs []string
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" || seen[d] {
			return
		}
		seen[d] = true
		dirs = append(dirs, d)
	}
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		add(d)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".local", "bin"))
		add(filepath.Join(home, ".bun", "bin"))
		add(filepath.Join(home, ".volta", "bin"))
		add(filepath.Join(home, ".fnm", "current", "bin"))
		add(filepath.Join(home, ".asdf", "shims"))
		add(filepath.Join(home, ".mise", "shims"))
		add(filepath.Join(home, ".npm-global", "bin"))
		add(filepath.Join(home, ".cargo", "bin"))
		// Prefer newest nvm Node version first.
		versions, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin"))
		sort.Sort(sort.Reverse(sort.StringSlice(versions)))
		for _, v := range versions {
			add(v)
		}
	}
	if runtime.GOOS != "windows" {
		add("/opt/homebrew/bin")
		add("/usr/local/bin")
		add("/usr/bin")
		add("/bin")
	}
	return dirs
}

// FindBinary resolves a command name or explicit path without executing it.
func FindBinary(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if strings.HasPrefix(name, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			name = filepath.Join(home, name[2:])
		}
	}
	if strings.ContainsRune(name, filepath.Separator) || (runtime.GOOS == "windows" && strings.Contains(name, "/")) {
		if isExecutableFile(name) {
			return name
		}
		return ""
	}
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p
	}
	for _, dir := range SearchDirs() {
		candidate := filepath.Join(dir, name)
		if isExecutableFile(candidate) {
			return candidate
		}
		if runtime.GOOS == "windows" {
			for _, ext := range []string{".exe", ".cmd", ".bat"} {
				if isExecutableFile(candidate + ext) {
					return candidate + ext
				}
			}
		}
	}
	return ""
}

func isExecutableFile(p string) bool {
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0111 != 0
}

// DetectAll scans the local machine for all cataloged CLI agents.
func DetectAll(settings Settings) ([]DetectedAgent, string) {
	settings = settings.Normalize()
	out := make([]DetectedAgent, 0, len(Catalog()))
	for _, spec := range Catalog() {
		cfg := settings.Agents[spec.ID]
		bin := ""
		if strings.TrimSpace(cfg.CommandOverride) != "" {
			toks := SplitArgs(cfg.CommandOverride)
			if len(toks) > 0 {
				bin = FindBinary(toks[0])
			}
		}
		if bin == "" {
			bin = FindBinary(spec.DetectCmd)
			for _, alias := range spec.Aliases {
				if bin != "" {
					break
				}
				bin = FindBinary(alias)
			}
		}
		enabled := settings.IsEnabled(spec.ID)
		out = append(out, DetectedAgent{
			ID:              spec.ID,
			Name:            spec.Name,
			DetectCmd:       spec.DetectCmd,
			Description:     spec.Description,
			Installed:       bin != "",
			BinaryPath:      bin,
			Enabled:         enabled,
			CommandOverride: cfg.CommandOverride,
			ExtraArgs:       cfg.ExtraArgs,
			PreviewCommand:  PreviewCommand(spec, settings),
			YoloArgs:        spec.YoloArgs,
			AutoArgs:        spec.AutoArgs,
			SupportsAutoMCP: spec.SupportsAutoMCP,
			PromptMode:      spec.PromptMode,
		})
	}
	resolved := ResolveDefaultAgent(settings, out)
	for i := range out {
		out[i].IsDefault = (out[i].ID == resolved)
	}
	return out, resolved
}

// ResolveDefaultAgent resolves "auto" to the first enabled installed agent,
// or falls back to "shell" if none is available.
func ResolveDefaultAgent(settings Settings, detected []DetectedAgent) string {
	settings = settings.Normalize()
	if settings.DefaultAgent == "shell" {
		return "shell"
	}
	if settings.DefaultAgent != "" && settings.DefaultAgent != "auto" {
		for _, a := range detected {
			if a.ID == settings.DefaultAgent && a.Installed && a.Enabled {
				return a.ID
			}
		}
	}
	for _, a := range detected {
		if a.Installed && a.Enabled {
			return a.ID
		}
	}
	return "shell"
}

// SplitArgs performs simple shell-like argument tokenization supporting single
// and double quotes and backslash escapes.
func SplitArgs(input string) []string {
	var args []string
	var cur strings.Builder
	inToken := false
	var quote rune
	escaped := false
	for _, r := range input {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			inToken = true
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			inToken = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			inToken = true
		case ' ', '\t', '\n', '\r':
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args
}

// BuildLaunchCommand constructs the executable path and argument vector for
// launching agentID with settings, an optional SiteMoment executable path for
// auto-injecting the `sitemoment` MCP server, an optional compact contextHint
// (passed via official --append-system-prompt / -c developer_instructions flags
// for claude/codex when settings.ShouldInjectContext() is true), and an optional
// initial prompt.
// It returns (program, args, followupPrompt, err). If followupPrompt is non-empty,
// the caller should inject it into the running PTY after startup.
func BuildLaunchCommand(agentID string, settings Settings, sitemomentExe string, contextHint string, initialPrompt string) (string, []string, string, error) {
	settings = settings.Normalize()
	if agentID == "" || agentID == "auto" {
		detected, resolved := DetectAll(settings)
		_ = detected
		agentID = resolved
	}
	if agentID == "shell" {
		sh := defaultShell()
		return sh, []string{"-l"}, strings.TrimSpace(initialPrompt), nil
	}
	spec, ok := SpecByID(agentID)
	if !ok {
		sh := defaultShell()
		return sh, []string{"-l"}, strings.TrimSpace(initialPrompt), nil
	}
	cfg := settings.Agents[spec.ID]
	var prog string
	var args []string
	if override := strings.TrimSpace(cfg.CommandOverride); override != "" {
		toks := SplitArgs(override)
		if len(toks) > 0 {
			prog = FindBinary(toks[0])
			if prog == "" {
				prog = toks[0]
			}
			args = append(args, toks[1:]...)
		}
	}
	if prog == "" {
		prog = FindBinary(spec.DetectCmd)
		for _, alias := range spec.Aliases {
			if prog != "" {
				break
			}
			prog = FindBinary(alias)
		}
	}
	if prog == "" {
		return "", nil, "", os.ErrNotExist
	}

	// Base non-intrusive flags (e.g., Codex update-check suppression & paste burst fix).
	if len(spec.BaseArgs) > 0 {
		args = append(args, spec.BaseArgs...)
	}

	// Permission mode flags (skipped if user override already contains a permission flag).
	if perm := strings.TrimSpace(PermissionArgsFor(spec, settings.PermissionMode)); perm != "" {
		args = append(args, SplitArgs(perm)...)
	}

	// Inject compact SiteMoment context hint via official CLI flags so Claude Code / Codex
	// immediately know the active site, outreach path, and `sitemoment` CLI commands
	// instead of grepping ~/code or ~/Library/Application Support.
	if settings.ShouldInjectContext() {
		if hint := strings.TrimSpace(contextHint); hint != "" {
			switch spec.ID {
			case "claude":
				args = append(args, "--append-system-prompt", hint)
			case "codex":
				hintJSON, _ := json.Marshal(hint)
				args = append(args, "-c", "developer_instructions="+string(hintJSON))
			}
		}
	}

	// Auto-inject SiteMoment MCP server (opt-in) so Claude Code / Codex get sm_* tools.
	if settings.AutoInjectMCP && spec.SupportsAutoMCP && strings.TrimSpace(sitemomentExe) != "" {
		switch spec.ID {
		case "claude":
			mcpPayload, _ := json.Marshal(map[string]any{
				"mcpServers": map[string]any{
					"sitemoment": map[string]any{
						"type":    "stdio",
						"command": sitemomentExe,
						"args":    []string{"mcp"},
					},
				},
			})
			args = append(args, "--mcp-config", string(mcpPayload))
		case "codex":
			exeJSON, _ := json.Marshal(sitemomentExe)
			args = append(args, "-c", `mcp_servers.sitemoment={command=`+string(exeJSON)+`,args=["mcp"]}`)
		}
	}

	// User-configured extra CLI arguments.
	if extra := strings.TrimSpace(cfg.ExtraArgs); extra != "" {
		args = append(args, SplitArgs(extra)...)
	}

	// Initial prompt delivery according to each CLI's contract.
	prompt := strings.TrimSpace(initialPrompt)
	followup := ""
	if prompt != "" {
		switch spec.PromptMode {
		case PromptArgvSep:
			args = append(args, "--", prompt)
		case PromptArgv:
			args = append(args, prompt)
		case PromptFlagInteractive:
			args = append(args, "--prompt-interactive", prompt)
		default:
			followup = prompt
		}
	}

	return prog, args, followup, nil
}

func defaultShell() string {
	if runtime.GOOS == "windows" {
		if ps := FindBinary("pwsh"); ps != "" {
			return ps
		}
		if ps := FindBinary("powershell.exe"); ps != "" {
			return ps
		}
		return "cmd.exe"
	}
	if sh := strings.TrimSpace(os.Getenv("SHELL")); sh != "" && isExecutableFile(sh) {
		return sh
	}
	if isExecutableFile("/bin/zsh") {
		return "/bin/zsh"
	}
	return "/bin/bash"
}

// ShellQuote quotes a single argument safely for POSIX shells (zsh/bash).
func ShellQuote(arg string) string {
	if arg == "" {
		return "''"
	}
	safe := true
	for _, r := range arg {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' || r == '/' || r == ':' || r == '=' || r == '@' || r == '+') {
			safe = false
			break
		}
	}
	if safe {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// BuildShellCommandLine constructs the exact interactive shell command line to run
// inside the user's real login shell (e.g. `claude`, `agy`, `codex`, etc.), matching
// what the user would type directly in Terminal.app or iTerm2.
func BuildShellCommandLine(agentID string, settings Settings, sitemomentExe string, contextHint string, initialPrompt string) (string, string, error) {
	settings = settings.Normalize()
	if agentID == "" || agentID == "auto" {
		_, resolved := DetectAll(settings)
		agentID = resolved
	}
	if agentID == "shell" {
		return "", strings.TrimSpace(initialPrompt), nil
	}
	spec, ok := SpecByID(agentID)
	if !ok {
		return "", strings.TrimSpace(initialPrompt), nil
	}
	prog, args, followup, err := BuildLaunchCommand(agentID, settings, sitemomentExe, contextHint, initialPrompt)
	if err != nil {
		return "", "", err
	}
	// Prefer the clean command name (e.g. "claude" or user's CommandOverride) inside
	// the user's login shell so shell functions, aliases, nvm, and PATH behave identically
	// to typing the command in a normal terminal. Fall back to the resolved path only if
	// the user explicitly provided a path override.
	cfg := settings.Agents[spec.ID]
	cmdHead := spec.DetectCmd
	if override := strings.TrimSpace(cfg.CommandOverride); override != "" {
		toks := SplitArgs(override)
		if len(toks) > 0 {
			cmdHead = toks[0]
		}
	} else if prog != "" && filepath.Base(prog) != spec.DetectCmd {
		cmdHead = prog
	}
	parts := make([]string, 0, 1+len(args))
	parts = append(parts, ShellQuote(cmdHead))
	for _, a := range args {
		parts = append(parts, ShellQuote(a))
	}
	return strings.Join(parts, " "), followup, nil
}

// BracketedPaste wraps prompt in ANSI bracketed-paste markers after neutralizing
// any embedded ESC bytes (matching Orca's sanitizeAgentPromptText).
func BracketedPaste(prompt string) string {
	sanitized := strings.ReplaceAll(prompt, "\x1b", "<ESC>")
	return "\x1b[200~" + sanitized + "\x1b[201~"
}
