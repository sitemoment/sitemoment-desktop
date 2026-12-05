// SPDX-License-Identifier: AGPL-3.0-or-later
package cliagent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPermissionPreviewsAndOverrides(t *testing.T) {
	settings := DefaultSettings()
	claude, ok := SpecByID("claude")
	if !ok {
		t.Fatal("missing claude spec")
	}
	// Default must be native bare CLI command (manual mode, no hidden flags).
	if got := PreviewCommand(claude, settings); got != "claude" {
		t.Fatalf("default preview = %q, want bare claude", got)
	}
	settings.PermissionMode = PermissionYolo
	if got := PreviewCommand(claude, settings); got != "claude --dangerously-skip-permissions" {
		t.Fatalf("yolo preview = %q", got)
	}
	settings.PermissionMode = PermissionAuto
	if got := PreviewCommand(claude, settings); got != "claude --permission-mode auto" {
		t.Fatalf("auto preview = %q", got)
	}
	settings.PermissionMode = PermissionYolo
	settings.Agents["claude"] = AgentUserConfig{
		CommandOverride: "claude2",
		ExtraArgs:       "--model sonnet",
	}
	if got := PreviewCommand(claude, settings); got != "claude2 --dangerously-skip-permissions --model sonnet" {
		t.Fatalf("override preview = %q", got)
	}
}

func TestSplitArgs(t *testing.T) {
	got := SplitArgs(`--model "claude sonnet" --foo 'bar baz' plain`)
	want := []string{"--model", "claude sonnet", "--foo", "bar baz", "plain"}
	if len(got) != len(want) {
		t.Fatalf("SplitArgs len = %d (%v), want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("arg[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBracketedPasteNeutralizesEscape(t *testing.T) {
	got := BracketedPaste("hello \x1b[31mworld")
	if !strings.HasPrefix(got, "\x1b[200~") || !strings.HasSuffix(got, "\x1b[201~") {
		t.Fatalf("missing paste markers: %q", got)
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(got, "\x1b[200~"), "\x1b[201~")
	if strings.Contains(inner, "\x1b") {
		t.Fatalf("escape sequence leaked into paste body: %q", inner)
	}
	if !strings.Contains(inner, "<ESC>[31mworld") {
		t.Fatalf("expected sanitized ESC token: %q", inner)
	}
}

func TestBuildLaunchCommandMCPAndPrompt(t *testing.T) {
	dir := t.TempDir()
	fakeClaude := filepath.Join(dir, "claude")
	if err := os.WriteFile(fakeClaude, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	// Default settings without contextHint: pure bare CLI, no hidden MCP injection, no yolo flag.
	settings := DefaultSettings()
	settings.Agents["claude"] = AgentUserConfig{CommandOverride: fakeClaude}
	prog, args, followup, err := BuildLaunchCommand("claude", settings, "/Applications/SiteMoment.app/Contents/MacOS/SiteMoment", "", "")
	if err != nil {
		t.Fatalf("BuildLaunchCommand default failed: %v", err)
	}
	if prog != fakeClaude || len(args) != 0 || followup != "" {
		t.Fatalf("default launch should be pure bare binary, got prog=%q args=%v followup=%q", prog, args, followup)
	}

	// Default settings WITH contextHint: injects --append-system-prompt for claude and -c developer_instructions for codex.
	hint := "Active site: thumbnailsnap.com. Use sitemoment CLI."
	_, claudeArgs, _, err := BuildLaunchCommand("claude", settings, "", hint, "")
	if err != nil {
		t.Fatalf("BuildLaunchCommand claude hint failed: %v", err)
	}
	if len(claudeArgs) != 2 || claudeArgs[0] != "--append-system-prompt" || claudeArgs[1] != hint {
		t.Fatalf("unexpected claude context hint args: %v", claudeArgs)
	}

	fakeCodex := filepath.Join(dir, "codex")
	if err := os.WriteFile(fakeCodex, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	settings.Agents["codex"] = AgentUserConfig{CommandOverride: fakeCodex}
	_, codexArgs, _, err := BuildLaunchCommand("codex", settings, "", hint, "")
	if err != nil {
		t.Fatalf("BuildLaunchCommand codex hint failed: %v", err)
	}
	if len(codexArgs) != 2 || codexArgs[0] != "-c" || !strings.HasPrefix(codexArgs[1], "developer_instructions=") || !strings.Contains(codexArgs[1], "thumbnailsnap.com") {
		t.Fatalf("unexpected codex context hint args: %v", codexArgs)
	}

	// Explicitly disabling InjectContext omits context flags for both claude and codex.
	noInject := false
	settings.InjectContext = &noInject
	_, claudeNoHint, _, err := BuildLaunchCommand("claude", settings, "", hint, "")
	if err != nil || len(claudeNoHint) != 0 {
		t.Fatalf("expected no args when InjectContext=false, got %v (err=%v)", claudeNoHint, err)
	}
	_, codexNoHint, _, err := BuildLaunchCommand("codex", settings, "", hint, "")
	if err != nil || len(codexNoHint) != 0 {
		t.Fatalf("expected no args for codex when InjectContext=false, got %v (err=%v)", codexNoHint, err)
	}

	// Explicit opt-in to Yolo + AutoInjectMCP + initial prompt.
	settings.PermissionMode = PermissionYolo
	settings.AutoInjectMCP = true
	prog, args, followup, err = BuildLaunchCommand("claude", settings, "/Applications/SiteMoment.app/Contents/MacOS/SiteMoment", "", "优化首页 LCP")
	if err != nil {
		t.Fatalf("BuildLaunchCommand opt-in failed: %v", err)
	}
	if prog != fakeClaude {
		t.Fatalf("prog = %q, want %q", prog, fakeClaude)
	}
	if followup != "" {
		t.Fatalf("expected argv prompt, got followup %q", followup)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--dangerously-skip-permissions") {
		t.Fatalf("missing yolo flag: %v", args)
	}
	if !strings.Contains(joined, "--mcp-config") || !strings.Contains(joined, "sitemoment") {
		t.Fatalf("missing opt-in MCP config: %v", args)
	}
	if len(args) < 2 || args[len(args)-2] != "--" || args[len(args)-1] != "优化首页 LCP" {
		t.Fatalf("expected trailing -- <prompt>, got %v", args)
	}

	// Shell command line preserves clean command name & POSIX quoting.
	line, _, err := BuildShellCommandLine("claude", DefaultSettings(), "", "", "")
	if err == nil && line != "claude" {
		// When claude is installed on this host, bare default must be literally "claude".
		if !strings.HasSuffix(line, "claude") {
			t.Fatalf("unexpected bare shell line: %q", line)
		}
	}
}

func TestManagerShellSessionLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PTY test runs on unix")
	}
	mgr := NewManager(nil)
	defer mgr.Shutdown()

	info, err := mgr.Start(StartOptions{
		SiteID:   1,
		Agent:    "shell",
		Cwd:      t.TempDir(),
		Cols:     80,
		Rows:     24,
		Settings: DefaultSettings(),
	})
	if err != nil {
		t.Fatalf("Start shell failed: %v", err)
	}
	if info.ID == "" || info.Agent != "shell" {
		t.Fatalf("unexpected info: %+v", info)
	}
	if err := mgr.Write(info.ID, "echo SITEMOMENT_PTY_OK\r"); err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap, err := mgr.Buffer(info.ID)
		if err != nil {
			t.Fatalf("Buffer failed: %v", err)
		}
		if snap.Seq > 0 && snap.DataB64 != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := mgr.Resize(info.ID, 100, 32); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}
	if err := mgr.Stop(info.ID); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
}
