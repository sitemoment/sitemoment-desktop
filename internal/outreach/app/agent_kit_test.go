// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail/mailtest"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
)

// The Rust activity and terminal tests: MCP calls attributed to their session, task.report,
// ui.open, context.get, document tools' boundaries, and terminals' I/O.

type harness struct {
	t      *testing.T
	a      *App
	dir    string
	mu     sync.Mutex
	events []event
}

type event struct {
	name string
	data map[string]any
}

func bundle() string {
	if dir := os.Getenv("KITION_SDK_BUNDLE"); dir != "" {
		return dir
	}
	abs, _ := filepath.Abs(filepath.Join("..", "..", "..", "third_party", "kition"))
	return abs
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, dir: t.TempDir()}
	a, err := New(filepath.Join(h.dir, "data"), bundle(), func(name string, data any) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.events = append(h.events, event{name, roundTrip(data).(map[string]any)})
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Secrets = secret.NewMemory()
	h.a = a
	t.Cleanup(a.Close)
	return h
}

func roundTrip(v any) any {
	b, _ := json.Marshal(v)
	var out any
	json.Unmarshal(b, &out)
	return out
}

func (h *harness) open(name string) string {
	h.t.Helper()
	info, err := h.a.Open(context.Background(), filepath.Join(h.dir, name), true, "expert-outreach")
	if err != nil {
		h.t.Fatal(err)
	}
	return info["root"].(string)
}

func (h *harness) try(root, action string, in map[string]any) (any, error) {
	b, _ := json.Marshal(in)
	out, err := h.a.Call(context.Background(), root, action, b)
	return roundTrip(out), err
}

func (h *harness) call(root, action string, in map[string]any) any {
	h.t.Helper()
	out, err := h.try(root, action, in)
	if err != nil {
		h.t.Fatalf("%s: %v", action, err)
	}
	return out
}

func (h *harness) tryTool(root, session, name string, args map[string]any) (map[string]any, error) {
	params, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
	out, err := h.a.MCP(context.Background(), MCPRequest{Method: "tools/call", Params: params, Workspace: root, Session: session})
	if err != nil {
		return nil, err
	}
	return roundTrip(out).(map[string]any)["structuredContent"].(map[string]any), nil
}

func (h *harness) tool(root, session, name string, args map[string]any) map[string]any {
	h.t.Helper()
	out, err := h.tryTool(root, session, name, args)
	if err != nil {
		h.t.Fatalf("%s: %v", name, err)
	}
	return out
}

func (h *harness) sent(name string) []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []map[string]any
	for _, e := range h.events {
		if e.name == name {
			out = append(out, e.data)
		}
	}
	return out
}

func (h *harness) slug(root, name string) string {
	return h.call(root, "contact.create", map[string]any{"Name": name}).(map[string]any)["slug"].(string)
}

// output waits for needle in a terminal's output and answers the chunks read.
func (h *harness) output(root, id, needle string) []any {
	h.t.Helper()
	var text string
	for range 300 {
		out := h.call(root, "terminal.read", map[string]any{"id": id}).(map[string]any)
		var b []byte
		chunks := out["chunks"].([]any)
		for _, c := range chunks {
			for _, n := range c.(map[string]any)["bytes"].([]any) {
				b = append(b, byte(n.(float64)))
			}
		}
		if text = string(b); strings.Contains(text, needle) {
			return chunks
		}
		time.Sleep(30 * time.Millisecond)
	}
	h.t.Fatalf("no %q in the terminal's output: %q", needle, text)
	return nil
}

func TestActivityStatusOpenAndContext(t *testing.T) {
	h := newHarness(t)
	root := h.open("work")
	slug, other := h.slug(root, "Activity Person"), h.slug(root, "Second Person")
	// A real terminal row, so its task status shows in terminal.list.
	cmd := exec.Command("/bin/sh", "-c", "read -r line")
	cmd.Dir = root
	session := "session-one"
	if err := h.a.terminals.spawn(h.a.DB, root, "fixture", session, cmd, &pty.Winsize{Cols: 80, Rows: 24}, nil); err != nil {
		t.Fatal(err)
	}

	// Calls are recorded per session, with the person they concern; refusals too.
	h.tool(root, session, "contact.get", map[string]any{"slug": slug})
	h.tool(root, session, "memory.append", map[string]any{"slug": slug, "kind": "fact", "note": "Testing with Activity"})
	if _, err := h.tryTool(root, session, "memory.append", map[string]any{"slug": slug, "kind": "nope", "note": "x"}); err == nil {
		t.Error("an unknown memory kind is accepted")
	}
	h.tool(root, "other-session", "contact.get", map[string]any{"slug": other})
	mine := h.call(root, "agent.activity", map[string]any{"session": session}).([]any)
	if len(mine) != 3 {
		t.Fatalf("activity %v", mine)
	}
	for _, a := range mine {
		if a.(map[string]any)["contact"] != slug {
			t.Errorf("activity without its contact: %v", a)
		}
	}
	if d := mine[1].(map[string]any)["detail"]; d != "Testing with Activity" {
		t.Errorf("detail %v", d)
	}
	if refusal := mine[2].(map[string]any); refusal["ok"] != false || refusal["detail"] == "" {
		t.Errorf("refusal %v", refusal)
	}
	if all := h.call(root, "agent.activity", nil).([]any); len(all) != 4 {
		t.Errorf("workspace activity %v", all)
	}
	pushed := false
	for _, a := range h.sent("agent-activity") {
		pushed = pushed || a["session"] == "other-session" && a["contact"] == other && a["root"] == root
	}
	if !pushed {
		t.Error("the other session's call wasn't pushed to the page")
	}
	// Each memory change made through MCP is logged in the person's memory.
	if text := h.call(root, "memory.get", map[string]any{"slug": slug}).(map[string]any)["text"].(string); !strings.Contains(text, "Testing with Activity") {
		t.Errorf("memory %q", text)
	}

	// task.report: validated, pushed with progress, and shown on the session.
	for _, bad := range []map[string]any{{"status": "finished", "summary": "x"}, {"status": "done", "summary": "  "}} {
		if _, err := h.tryTool(root, session, "task.report", bad); err == nil {
			t.Errorf("task.report %v is accepted", bad)
		}
	}
	h.tool(root, session, "task.report", map[string]any{"status": "working", "summary": "Preparing the list", "done": 1, "total": 3})
	var progress any
	for _, a := range h.sent("agent-activity") {
		if a["tool"] == "task.report" && a["ok"] == true {
			progress = a["progress"]
		}
	}
	if p, _ := progress.(map[string]any); p["done"] != 1.0 || p["total"] != 3.0 {
		t.Errorf("progress %v", progress)
	}
	h.tool(root, session, "task.report", map[string]any{"status": "needs_input", "summary": "Whom first?"})
	var row map[string]any
	for _, r := range h.call(root, "terminal.list", nil).([]any) {
		if r.(map[string]any)["id"] == session {
			row = r.(map[string]any)
		}
	}
	if task, _ := row["task"].(map[string]any); task["status"] != "needs_input" || task["summary"] != "Whom first?" {
		t.Errorf("terminal %v", row)
	}

	// ui.open: only existing things, then an agent-open event for the page.
	for _, bad := range []map[string]any{{"kind": "draft", "target": "drafts/missing.md"}, {"kind": "document", "target": "../secret.md"}, {"kind": "contact", "target": "nobody"}} {
		if _, err := h.tryTool(root, session, "ui.open", bad); err == nil {
			t.Errorf("ui.open %v is accepted", bad)
		}
	}
	draft := h.tool(root, session, "draft.save", map[string]any{"contact_id": slug, "channel": "email", "subject": "Hi", "body": "Hello"})
	path := draft["path"].(string)
	h.tool(root, session, "ui.open", map[string]any{"kind": "draft", "target": path})
	h.tool(root, session, "ui.open", map[string]any{"kind": "contact", "target": slug})
	opened := h.sent("agent-open")
	if len(opened) != 2 || opened[0]["kind"] != "draft" || opened[0]["target"] != path || opened[0]["session"] != session {
		t.Errorf("opened %v", opened)
	}

	// context.get: page, list and the people picked in bulk, with names.
	h.call(root, "context.set", map[string]any{"contact": nil, "document": nil, "view": "people", "selection": []string{slug, other}})
	context := h.tool(root, session, "context.get", nil)
	if context["view"] != "people" || context["selection_count"] != 2.0 || context["selection"].([]any)[1].(map[string]any)["name"] != "Second Person" {
		t.Errorf("context %v", context)
	}
	if scope := context["project_scope"].(map[string]any); scope["kind"] != "all" {
		t.Errorf("default project scope %v", scope)
	}
	// The project scope picked in the sidebar.
	h.call(root, "context.set", map[string]any{"contact": slug, "view": "people", "project_scope": "project", "project": "KHP paper"})
	if scope := h.tool(root, session, "context.get", nil)["project_scope"].(map[string]any); scope["kind"] != "project" || scope["name"] != "KHP paper" {
		t.Errorf("project scope %v", scope)
	}
	h.call(root, "context.set", map[string]any{"view": "people", "project_scope": "none"})
	if scope := h.tool(root, session, "context.get", nil)["project_scope"].(map[string]any); scope["kind"] != "none" {
		t.Errorf("no-project scope %v", scope)
	}

	// The latest analysis is readable with when and by which session it was written.
	if text := h.call(root, "agent.analysis", map[string]any{"slug": slug}).(map[string]any)["text"]; text != "" {
		t.Errorf("analysis at first %q", text)
	}
	h.tool(root, session, "dossier.write_section", map[string]any{"slug": slug, "section": "analysis", "content": "## Conclusion\nCares about the import format.\n\n## Evidence\n- Interaction history [source](people/x.md)\n\n## Open questions\n- Budget"})
	analysis := h.call(root, "agent.analysis", map[string]any{"slug": slug}).(map[string]any)
	if text := analysis["text"].(string); !strings.HasPrefix(text, "## Conclusion") || strings.Contains(text, "agent:analysis") || analysis["session"] != session || analysis["at"].(float64) <= 0 {
		t.Errorf("analysis %v", analysis)
	}

	// Today lists each session's latest outcome with the person it worked on.
	h.tool(root, session, "task.report", map[string]any{"status": "done", "summary": "Understood Activity Person"})
	h.tool(root, "other-session", "task.report", map[string]any{"status": "working", "summary": "still going"})
	recent := h.call(root, "agent.recent", nil).([]any)
	if len(recent) != 1 || recent[0].(map[string]any)["summary"] != "Understood Activity Person" || recent[0].(map[string]any)["contact"] != slug {
		t.Errorf("working sessions are not outcomes yet: %v", recent)
	}
	h.call(root, "terminal.stop", map[string]any{"id": session})
}

func TestTerminalScopesIOAndReplaysAfterRestart(t *testing.T) {
	h := newHarness(t)
	root, other := h.open("work"), h.open("other")
	cmd := exec.Command("/bin/sh", "-c", `printf 'READY\n'; read -r line; printf 'RESULT:%s\n' "$line"; read -r line`)
	cmd.Dir = root
	id := "fixture-session"
	if err := h.a.terminals.spawn(h.a.DB, root, "fixture", id, cmd, &pty.Winsize{Cols: 80, Rows: 24}, nil); err != nil {
		t.Fatal(err)
	}
	h.output(root, id, "READY")
	h.call(root, "terminal.resize", map[string]any{"id": id, "cols": 95, "rows": 32})
	for _, action := range []string{"terminal.read", "terminal.write", "terminal.stop", "terminal.resize"} {
		if _, err := h.try(other, action, map[string]any{"id": id, "text": "wrong\n"}); err == nil {
			t.Errorf("%s crossed workspaces", action)
		}
	}
	h.call(root, "terminal.write", map[string]any{"id": id, "text": "中文 🐋\n"})
	chunks := h.output(root, id, "RESULT:中文 🐋")
	last := chunks[len(chunks)-1].(map[string]any)["seq"]
	if after := h.call(root, "terminal.read", map[string]any{"id": id, "after": last}).(map[string]any)["chunks"].([]any); len(after) != 0 {
		t.Errorf("chunks after the last: %v", after)
	}
	h.call(root, "terminal.stop", map[string]any{"id": id})
	status := func() any { return h.call(root, "terminal.list", nil).([]any)[0].(map[string]any)["status"] }
	for i := 0; i < 100 && status() == "running"; i++ {
		time.Sleep(30 * time.Millisecond)
	}
	if s := status(); s != "stopped" {
		t.Errorf("status after stop: %v", s)
	}

	// Output is kept: a new app reads it back.
	h.a.Close()
	reopened, err := New(filepath.Join(h.dir, "data"), bundle(), func(string, any) {})
	if err != nil {
		t.Fatal(err)
	}
	h.a = reopened
	if _, err := reopened.Open(context.Background(), root, false, ""); err != nil {
		t.Fatal(err)
	}
	h.output(root, id, "RESULT:中文 🐋")
}

func TestDocumentToolsRejectStaleTextAndKeepBoundaries(t *testing.T) {
	h := newHarness(t)
	root := h.open("work")
	h.tool(root, "", "document.create", map[string]any{"path": "notes/feedback.md", "text": "# User feedback\nImport failed."})
	h.tool(root, "", "document.replace", map[string]any{"path": "notes/feedback.md", "expected": "Import failed.", "text": "Waiting to confirm the import format."})
	if _, err := h.tryTool(root, "", "document.replace", map[string]any{"path": "notes/feedback.md", "expected": "Import failed.", "text": "Old result"}); err == nil {
		t.Error("stale text is replaced")
	}
	for _, path := range []string{"people/a.md", "drafts/a.md", "mail/a.md", "notes/../campaigns/a.md", "notes/.secret.md"} {
		if _, err := h.tryTool(root, "", "document.create", map[string]any{"path": path, "text": "forbidden"}); err == nil {
			t.Errorf("%s is created", path)
		}
	}
	if text := h.tool(root, "", "document.read", map[string]any{"path": "notes/feedback.md"})["text"].(string); !strings.Contains(text, "Waiting to confirm the import format.") {
		t.Errorf("read %q", text)
	}
	if docs := h.call(root, "documents.list", nil).([]any); len(docs) != 1 || docs[0] != "notes/feedback.md" {
		t.Errorf("documents %v", docs)
	}
}

func TestContextIsWorkspaceScopedAndReadOnlyForAgents(t *testing.T) {
	h := newHarness(t)
	root, other := h.open("work"), h.open("other")
	a, b := h.slug(root, "Person A"), h.slug(root, "Person B")
	for _, c := range [][2]string{{a, "Person A"}, {b, "Person B"}, {a, "Person A"}} {
		h.call(root, "context.set", map[string]any{"contact": c[0], "document": "people/" + c[0] + ".md"})
		context := h.tool(root, "", "context.get", nil)
		if context["contact"] != c[0] || context["name"] != c[1] || context["workspace"] != root {
			t.Errorf("context %v", context)
		}
		if elsewhere := h.tool(other, "", "context.get", nil); elsewhere["contact"] != nil {
			t.Errorf("the other workspace's context %v", elsewhere)
		}
	}
	if _, err := h.tryTool(root, "", "context.set", map[string]any{"contact": nil}); err == nil {
		t.Error("an Agent can set the context")
	}
	if _, err := h.try(root, "context.set", map[string]any{"document": "../secret.md"}); err == nil {
		t.Error("a document outside the workspace is accepted")
	}
	h.call(root, "context.set", map[string]any{})
	if context := h.tool(root, "", "context.get", nil); context["contact"] != nil {
		t.Errorf("context after clearing %v", context)
	}
}

// The catalog follows the published kit tool schemas; there is no approving or sending route.
func TestToolsListAndRefusals(t *testing.T) {
	h := newHarness(t)
	root := h.open("work")
	slug := h.slug(root, "Test Expert")
	out, err := h.a.MCP(context.Background(), MCPRequest{Method: "tools/list", Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	tools := map[string]map[string]any{}
	for _, tool := range roundTrip(out).(map[string]any)["tools"].([]any) {
		tools[tool.(map[string]any)["name"].(string)] = tool.(map[string]any)
	}
	for _, name := range []string{"context.get", "draft.save", "task.report", "table_commands", "table_run", "table_check", "note_commands", "note_run", "note_check"} {
		if tools[name] == nil {
			t.Errorf("no %s tool", name)
		}
	}
	if run := tools["table_run"]; run != nil {
		properties := run["inputSchema"].(map[string]any)["properties"].(map[string]any)
		if properties["steps"] == nil || properties["draft"] != nil || properties["target"] != nil {
			t.Errorf("table_run input %v", properties)
		}
	}
	for _, name := range []string{"draft.send", "draft.status", "settings.save", "context.set"} {
		if _, err := h.tryTool(root, "", name, nil); err == nil {
			t.Errorf("%s is a tool", name)
		}
	}
	if _, err := h.tryTool(root, "", "dossier.write_section", map[string]any{"slug": slug, "section": "notes", "content": "Overwrite"}); err == nil {
		t.Error("the person's own section is written")
	}

	// The kit tools: find a command, run it on contacts.ktable, check the document.
	found := h.tool(root, "", "table_commands", map[string]any{"path": "contacts.ktable", "query": "row"})
	if found["total"].(float64) == 0 {
		t.Errorf("no row commands: %v", found)
	}
	tables := h.tool(root, "", "table_run", map[string]any{"path": "contacts.ktable", "steps": []any{map[string]any{"command": "table.tables.list"}}})
	if text, _ := json.Marshal(tables); !strings.Contains(string(text), "contacts") {
		t.Errorf("tables %s", text)
	}
	if check := h.tool(root, "", "table_check", map[string]any{"path": "contacts.ktable"}); len(check) == 0 {
		t.Error("no check result")
	}
	for _, bad := range [][2]string{{"table_run", "people/" + slug + ".md"}, {"note_run", "contacts.ktable"}, {"note_run", "people/" + slug + ".md"}, {"note_run", "drafts/x.md"}} {
		if _, err := h.tryTool(root, "", bad[0], map[string]any{"path": bad[1], "steps": []any{map[string]any{"command": "x"}}}); err == nil {
			t.Errorf("%s works on %s", bad[0], bad[1])
		}
	}
	h.tool(root, "", "document.create", map[string]any{"path": "notes/report.md", "text": "# Report\n\nDraft."})
	h.tool(root, "", "note_run", map[string]any{"path": "notes/report.md", "steps": []any{map[string]any{"command": "text.insert", "params": map[string]any{"at": 0, "text": "Agent line\n"}}}})
	if text := h.tool(root, "", "document.read", map[string]any{"path": "notes/report.md"})["text"].(string); !strings.HasPrefix(text, "Agent line") {
		t.Errorf("note_run didn't write: %q", text)
	}
}

// Claude Code sessions run the chosen command, one per account.
func TestClaudeCommandsPerAccount(t *testing.T) {
	h := newHarness(t)
	root := h.open("work")
	h.a.bridge = &mcpBridge{endpoint: "127.0.0.1:9"}
	script := func(path, body string) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A stand-in Claude Code that reports its account, and a per-account wrapper kept in another
	// folder that runs `claude` by name, like `claude2` scripts do.
	claude := filepath.Join(h.dir, "node/bin/claude")
	script(claude, `printf 'ACCOUNT=%s\n' "${CLAUDE_CONFIG_DIR:-default}"; sleep 5`)
	wrapper := filepath.Join(h.dir, "wrappers/claude-work")
	script(wrapper, `export CLAUDE_CONFIG_DIR=work; exec claude "$@"`)
	config := h.call(root, "settings.get", nil).(map[string]any)["config"].(map[string]any)
	config["terminal"] = map[string]any{"claude": claude, "claude_commands": []any{wrapper, "no-such-claude-command", ""}}
	h.call(root, "settings.save", config)

	commands := h.call(root, "terminal.detect", nil).(map[string]any)["claude"].(map[string]any)["commands"].([]any)
	var work map[string]any
	for _, c := range commands {
		if c.(map[string]any)["id"] == "claude:claude-work" {
			work = c.(map[string]any)
		}
		if c.(map[string]any)["name"] == "no-such-claude-command" {
			t.Error("a missing command is listed")
		}
	}
	if work == nil || work["program"] != wrapper {
		t.Fatalf("commands %v", commands)
	}
	start := func(agent string) (any, error) {
		return h.try(root, "terminal.start", map[string]any{"agent": agent, "cols": 80, "rows": 24})
	}
	started, err := start("claude:claude-work")
	if err != nil {
		t.Fatal(err)
	}
	h.output(root, started.(map[string]any)["id"].(string), "ACCOUNT=work")
	if _, err := start("claude"); err != nil {
		t.Fatal(err)
	}
	recorded := false
	for _, s := range h.call(root, "terminal.list", nil).([]any) {
		recorded = recorded || s.(map[string]any)["agent"] == "claude:claude-work"
	}
	if !recorded {
		t.Error("the session doesn't record its command")
	}
	for _, agent := range []string{"claude:no-such-claude-command", "claude:", "codex:claude-work", "other"} {
		if _, err := start(agent); err == nil {
			t.Errorf("%s is started", agent)
		}
	}
}

// What an app that ended mid-run left behind is settled when the workspace opens again: a
// mailbox marked syncing would never be due, a terminal or source run would show running.
func TestOpenSettlesInterruptedRuns(t *testing.T) {
	h := newHarness(t)
	root := h.open("work")
	ws, err := h.a.Workspace(root)
	if err != nil {
		t.Fatal(err)
	}
	box := mailtest.IMAP(t, "me@example.test", "secret")
	m, err := ws.SaveMailbox(context.Background(), "", map[string]any{"name": "Fixture", "password": "secret", "include_attachments": false,
		"connection": map[string]any{"host": "127.0.0.1", "port": box.Port, "tls_mode": "plain", "username": "me@example.test"},
		"schedule":   map[string]any{"enabled": true, "interval_minutes": 15}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.a.DB.Exec(`UPDATE outreach_workflows SET status = 'syncing' WHERE id = ?`, m.ID); err != nil {
		t.Fatal(err)
	}
	old := time.Now().AddDate(0, 0, -terminalOutputDays-1).UnixMilli()
	for _, q := range []string{
		`INSERT INTO outreach_terminals(id, workspace, agent, status, created_at, cols, rows) VALUES('t-old', ?1, 'codex', 'completed', ` + fmt.Sprint(old) + `, 80, 24)`,
		`INSERT INTO outreach_terminals(id, workspace, agent, status, created_at, cols, rows) VALUES('t-live', ?1, 'codex', 'running', ` + fmt.Sprint(time.Now().UnixMilli()) + `, 80, 24)`,
		`INSERT INTO outreach_terminal_output(session, seq, bytes) VALUES('t-old', 1, x'41')`,
		`INSERT INTO outreach_terminal_output(session, seq, bytes) VALUES('t-live', 1, x'41')`,
		`INSERT INTO outreach_sources(id, workspace, source_key, name, base_url, header, secret, manifest, created_at) VALUES('s1', ?1, 'k', 'Source', 'https://x', 'Authorization', '', '{}', 1)`,
		`INSERT INTO outreach_source_runs(id, source, status, started_at) VALUES('r1', 's1', 'running', 1)`,
	} {
		if _, err := h.a.DB.Exec(q, root); err != nil {
			t.Fatal(err)
		}
	}
	h.a.Close()
	reopened, err := New(filepath.Join(h.dir, "data"), bundle(), func(string, any) {})
	if err != nil {
		t.Fatal(err)
	}
	h.a = reopened
	t.Cleanup(reopened.Close)
	if _, err := reopened.Open(context.Background(), root, false, ""); err != nil {
		t.Fatal(err)
	}
	ws, _ = reopened.Workspace(root)
	if boxes, err := ws.Mailboxes(); err != nil || len(boxes) != 1 || boxes[0].Status != "active" {
		t.Errorf("mailboxes %+v, %v", boxes, err)
	}
	var terminal, run string
	reopened.DB.QueryRow(`SELECT status FROM outreach_terminals WHERE id = 't-live'`).Scan(&terminal)
	reopened.DB.QueryRow(`SELECT status FROM outreach_source_runs WHERE id = 'r1'`).Scan(&run)
	if terminal != "stopped" || run != "failed" {
		t.Errorf("terminal %s, source run %s", terminal, run)
	}
	var kept, pruned int
	reopened.DB.QueryRow(`SELECT COUNT(*) FROM outreach_terminal_output WHERE session = 't-live'`).Scan(&kept)
	reopened.DB.QueryRow(`SELECT COUNT(*) FROM outreach_terminal_output WHERE session = 't-old'`).Scan(&pruned)
	if kept != 1 || pruned != 0 {
		t.Errorf("output kept %d, old %d", kept, pruned)
	}
}

// Projects keep outreach efforts apart for the Agent: each task names the person's own project
// and its brief, the sync summary follows the scope on screen, and a new workspace's files that
// must not be committed are listed in its .gitignore.
func TestAgentProjects(t *testing.T) {
	h := newHarness(t)
	root := h.open("projects")
	if b, err := os.ReadFile(filepath.Join(root, ".gitignore")); err != nil || !strings.Contains(string(b), ".outreachdex.lock") {
		t.Errorf(".gitignore %q, %v", b, err)
	}
	h.call(root, "project.create", map[string]any{"name": "KHP paper"})
	paper := h.call(root, "contact.create", map[string]any{"Name": "Paper Person", "Campaign": "KHP paper"}).(map[string]any)["slug"].(string)
	loose := h.call(root, "contact.create", map[string]any{"Name": "Loose Person"}).(map[string]any)["slug"].(string)
	ws, err := h.a.Workspace(root)
	if err != nil {
		t.Fatal(err)
	}
	prompt := func(in map[string]any) string {
		p, err := h.a.taskPrompt(context.Background(), ws, in)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, task := range []string{"overview", "reply"} {
		if p := prompt(map[string]any{"task": task, "contact": paper}); !strings.Contains(p, `campaign.get(name="KHP paper")`) || !strings.Contains(p, "never use another project's brief") {
			t.Errorf("%s for a project's person: %s", task, p)
		}
		if p := prompt(map[string]any{"task": task, "contact": loose}); !strings.Contains(p, "has no project") {
			t.Errorf("%s for a person without a project: %s", task, p)
		}
	}
	if p := prompt(map[string]any{"task": "sync", "project_scope": "project", "project": "KHP paper"}); !strings.Contains(p, `project="KHP paper"`) {
		t.Errorf("sync in a project: %s", p)
	}
	if p := prompt(map[string]any{"task": "sync"}); !strings.Contains(p, "group the people by project") {
		t.Errorf("sync in every project: %s", p)
	}
	for _, rule := range []string{"a contact's Campaign field is its project", "campaign.get", "project_scope", "applies only to people of that project", "Never approve or send"} {
		if !strings.Contains(agentInstructions, rule) {
			t.Errorf("the instructions don't say %q", rule)
		}
	}
	if c := initialContext(map[string]any{"contact": paper, "project_scope": "project", "project": "KHP paper"}); c["project_scope"].(map[string]any)["name"] != "KHP paper" {
		t.Errorf("initial context %v", c)
	}
}
