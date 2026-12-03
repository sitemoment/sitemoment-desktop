// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/app"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
)

// The Agent end to end: a terminal session runs a stand-in Claude Code (this test binary), which
// reads its --mcp-config and calls OutreachDex's tools through `outreachdex mcp` (this binary
// again) and the app's local bridge, like the real CLI does.

const fakeAgentEnv = "OUTREACHDEX_FAKE_AGENT"

func TestMain(m *testing.M) {
	if os.Getenv(fakeAgentEnv) == "1" && len(os.Args) > 1 {
		if os.Args[1] == "outreach" {
			_, code := Run(os.Args[2:], os.Stdout, os.Stderr)
			os.Exit(code)
		}
		os.Exit(fakeAgent(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// fakeAgent is a Claude Code stand-in: it answers lines typed into its terminal with tool calls.
func fakeAgent(args []string) int {
	var server struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	var prompt string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--mcp-config":
			i++
			json.Unmarshal([]byte(args[i]), &server)
		case "--append-system-prompt":
			i++
		default:
			prompt = args[i]
		}
	}
	outreachdex, ok := server.MCPServers["outreachdex"]
	if !ok {
		fmt.Println("NO MCP SERVER")
		return 1
	}
	tool := func(name string, arguments map[string]any) map[string]any {
		fmt.Printf("$ MCP %s\n", name)
		cmd := exec.Command(outreachdex.Command, outreachdex.Args...)
		var in bytes.Buffer
		for _, frame := range []map[string]any{
			{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}},
			{"jsonrpc": "2.0", "method": "notifications/initialized"},
			{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": name, "arguments": arguments}},
		} {
			b, _ := json.Marshal(frame)
			in.Write(append(b, '\n'))
		}
		cmd.Stdin = &in
		out, err := cmd.Output()
		if err != nil {
			panic(fmt.Sprintf("mcp: %v", err))
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		var answer struct {
			Result struct {
				IsError    bool              `json:"isError"`
				Content    []json.RawMessage `json:"content"`
				Structured map[string]any    `json:"structuredContent"`
			} `json:"result"`
		}
		json.Unmarshal([]byte(lines[len(lines)-1]), &answer)
		if len(lines) != 2 || answer.Result.IsError {
			panic(lines[len(lines)-1])
		}
		fmt.Printf("MCP OK %s\n", name)
		return answer.Result.Structured
	}
	slug := ""
	if m := regexp.MustCompile(`pinned to contact slug=("[^"\n]+")`).FindStringSubmatch(prompt); m != nil {
		json.Unmarshal([]byte(m[1]), &slug)
		task := "overview"
		if strings.Contains(prompt, "draft.save") {
			task = "reply"
		}
		fmt.Printf("TASK READY %s %s\n", slug, task)
	}
	if strings.Contains(prompt, "Synchronize all connected") {
		fmt.Println("SYNC READY")
	}
	fmt.Println("\033[32mOutreachDex terminal fixture READY\033[0m")
	lines := bufio.NewScanner(os.Stdin)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		func() {
			defer func() {
				if r := recover(); r != nil {
					fmt.Printf("TOOL ERROR: %v\n", r)
				}
			}()
			switch {
			case line == "context":
				b, _ := json.Marshal(tool("context.get", nil))
				fmt.Printf("CONTEXT %s\n", b)
			case line == "task" && slug != "":
				tool("memory.read", map[string]any{"slug": slug})
				tool("contact.get", map[string]any{"slug": slug})
				tool("timeline.get", map[string]any{"slug": slug})
				if strings.Contains(prompt, "draft.save") {
					saved := tool("draft.save", map[string]any{"contact_id": slug, "channel": "email", "to": "fixture@example.test", "subject": "Fixture reply", "body": "Synthetic task draft. No sending."})
					tool("ui.open", map[string]any{"kind": "draft", "target": saved["path"]})
					tool("task.report", map[string]any{"status": "needs_input", "summary": "Draft opened for review"})
				} else {
					tool("dossier.write_section", map[string]any{"slug": slug, "section": "analysis", "content": "## Conclusion\nCares about the spreadsheet import format.\n\n## Evidence\n- Feedback record [source](people/" + slug + ".md)\n\n## Open questions\n- Which spreadsheet formats are supported"})
					tool("memory.append", map[string]any{"slug": slug, "kind": "fact", "note": "Terminal test: cares about the spreadsheet import format (source: timeline)"})
					tool("task.report", map[string]any{"status": "done", "summary": "Understood: cares about the spreadsheet import format"})
				}
				fmt.Printf("TASK DONE %s\n", slug)
			case line == "sync":
				tool("mail.accounts", nil)
				tool("source.list", nil)
				fmt.Println("SYNC DONE")
			case line == "report":
				tool("document.create", map[string]any{"path": "notes/feedback.md", "text": "# User feedback report\n\nTo be confirmed."})
			case line == "revise":
				tool("document.replace", map[string]any{"path": "notes/feedback.md", "expected": "To be confirmed.", "text": "Confirm the file format, then schedule a follow-up call."})
				fmt.Println("REVISED")
			case line == "send":
				tool("draft.send", map[string]any{"path": "drafts/x.md"})
			case line == "exit":
				fmt.Println("SESSION FINISHED")
				os.Exit(0)
			default:
				fmt.Printf("ECHO: %s\n", line)
			}
		}()
	}
	return 0
}

type agentHarness struct {
	t      *testing.T
	a      *app.App
	root   string
	mu     sync.Mutex
	events []map[string]any
}

func (h *agentHarness) call(action string, in map[string]any) any {
	h.t.Helper()
	b, _ := json.Marshal(in)
	out, err := h.a.Call(context.Background(), h.root, action, b)
	if err != nil {
		h.t.Fatalf("%s: %v", action, err)
	}
	b, _ = json.Marshal(out)
	var v any
	json.Unmarshal(b, &v)
	return v
}

func (h *agentHarness) start(in map[string]any) string {
	h.t.Helper()
	return h.call("terminal.start", in).(map[string]any)["id"].(string)
}

func (h *agentHarness) write(id, text string) {
	h.call("terminal.write", map[string]any{"id": id, "text": text})
}

// wait answers the session's output once it contains needle.
func (h *agentHarness) wait(id, needle string) string {
	h.t.Helper()
	var text string
	for range 600 {
		var b []byte
		for _, c := range h.call("terminal.read", map[string]any{"id": id}).(map[string]any)["chunks"].([]any) {
			for _, n := range c.(map[string]any)["bytes"].([]any) {
				b = append(b, byte(n.(float64)))
			}
		}
		// read answers 32 chunks at most; a fixture session stays below that.
		if text = string(b); strings.Contains(text, needle) {
			return text
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.t.Fatalf("no %q in the session's output:\n%s", needle, text)
	return ""
}

func TestAgentSessionsUseTheMCPBridge(t *testing.T) {
	dir := t.TempDir()
	bundle, err := filepath.Abs(filepath.Join("..", "..", "..", "third_party", "kition"))
	if err != nil {
		t.Fatal(err)
	}
	if b := os.Getenv("KITION_SDK_BUNDLE"); b != "" {
		bundle = b
	}
	h := &agentHarness{t: t}
	h.a, err = app.New(filepath.Join(dir, "data"), bundle, func(name string, data any) {
		b, _ := json.Marshal(data)
		var v map[string]any
		json.Unmarshal(b, &v)
		v["event"] = name
		h.mu.Lock()
		h.events = append(h.events, v)
		h.mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.a.Close()
	h.a.Secrets = secret.NewMemory()
	h.a.Executable, _ = os.Executable()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if err := h.a.StartMCP(ctx); err != nil {
		t.Fatal(err)
	}
	info, err := h.a.Open(ctx, filepath.Join(dir, "work"), true, "expert-outreach")
	if err != nil {
		t.Fatal(err)
	}
	h.root = info["root"].(string)
	t.Setenv(fakeAgentEnv, "1")
	config := h.call("settings.get", nil).(map[string]any)["config"].(map[string]any)
	config["terminal"] = map[string]any{"claude": h.a.Executable}
	h.call("settings.save", config)
	slug := h.call("contact.create", map[string]any{"Name": "Terminal Person", "Email": "terminal@example.test"}).(map[string]any)["slug"].(string)

	// An overview task: the session is pinned to the person and its results are saved.
	id := h.start(map[string]any{"agent": "claude", "task": "overview", "contact": slug, "cols": 80, "rows": 24})
	h.wait(id, "TASK READY "+slug+" overview")
	h.write(id, "task\n")
	h.wait(id, "TASK DONE "+slug)
	analysis := h.call("agent.analysis", map[string]any{"slug": slug}).(map[string]any)
	if !strings.HasPrefix(analysis["text"].(string), "## Conclusion") || analysis["session"] != id {
		t.Errorf("analysis %v", analysis)
	}
	if memory := h.call("memory.get", map[string]any{"slug": slug}).(map[string]any)["text"].(string); !strings.Contains(memory, "spreadsheet import format") {
		t.Errorf("memory %q", memory)
	}
	if recent := h.call("agent.recent", nil).([]any); len(recent) != 1 || recent[0].(map[string]any)["session"] != id || recent[0].(map[string]any)["contact"] != slug {
		t.Errorf("recent %v", recent)
	}
	if activity := h.call("agent.activity", map[string]any{"session": id}).([]any); len(activity) != 6 {
		t.Errorf("activity %v", activity)
	}

	// The same session: what's on screen, notes revised through the live editor, terminal size,
	// and refusals arriving as tool errors.
	h.call("context.set", map[string]any{"contact": slug, "document": "people/" + slug + ".md"})
	h.write(id, "context\n")
	if out := h.wait(id, "CONTEXT "); !strings.Contains(out, `"contact":"`+slug+`"`) {
		t.Errorf("context:\n%s", out)
	}
	h.write(id, "report\nrevise\n")
	h.wait(id, "REVISED")
	text := h.call("note.read", map[string]any{"path": "notes/feedback.md"})
	if s, _ := text.(string); !strings.Contains(fmt.Sprint(text), "Confirm the file format") {
		t.Errorf("report %q", s)
	}
	h.write(id, "send\n")
	if out := h.wait(id, "TOOL ERROR"); !strings.Contains(out, "sending and approval are not exposed") {
		t.Errorf("draft.send:\n%s", out)
	}
	h.write(id, "exit\n")
	h.wait(id, "SESSION FINISHED")
	for i := 0; i < 100; i++ {
		if h.call("terminal.list", nil).([]any)[0].(map[string]any)["status"] == "completed" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if s := h.call("terminal.list", nil).([]any)[0].(map[string]any)["status"]; s != "completed" {
		t.Errorf("status after exit: %v", s)
	}

	// A reply task saves a draft, opens it for review and waits for the person.
	reply := h.start(map[string]any{"agent": "claude", "task": "reply", "contact": slug})
	h.wait(reply, "TASK READY "+slug+" reply")
	h.write(reply, "task\n")
	h.wait(reply, "TASK DONE "+slug)
	h.mu.Lock()
	var opened map[string]any
	for _, e := range h.events {
		if e["event"] == "agent-open" {
			opened = e
		}
	}
	h.mu.Unlock()
	if opened["session"] != reply || opened["kind"] != "draft" || !strings.HasPrefix(fmt.Sprint(opened["target"]), "drafts/") {
		t.Errorf("opened %v", opened)
	}
	drafts := h.call("draft.list", map[string]any{"slug": slug})
	if !strings.Contains(fmt.Sprint(drafts), "Fixture reply") {
		t.Errorf("drafts %v", drafts)
	}
	for _, s := range h.call("terminal.list", nil).([]any) {
		if s := s.(map[string]any); s["id"] == reply && s["task"].(map[string]any)["status"] != "needs_input" {
			t.Errorf("reply session %v", s)
		}
	}

	// A sync task reads the connected accounts and sources (none here).
	sync := h.start(map[string]any{"agent": "claude", "task": "sync"})
	h.wait(sync, "SYNC READY")
	h.write(sync, "sync\n")
	h.wait(sync, "SYNC DONE")
}

// `outreachdex mcp` outside an app's terminal, or with another app's token.
func TestMCPCommandNeedsTheApp(t *testing.T) {
	var out, errs bytes.Buffer
	t.Setenv("OUTREACHDEX_MCP_ENDPOINT", "")
	t.Setenv("SITEMOMENT_DATA_DIR", t.TempDir()) // no running app's connect file
	if code := mcpServe([]string{"--workspace", "/tmp/x"}, strings.NewReader(""), &out, &errs); code != 2 || !strings.Contains(errs.String(), "SiteMoment isn't running") {
		t.Errorf("no endpoint: %d %s", code, errs.String())
	}
	dir := t.TempDir()
	a, err := app.New(dir, "", func(string, any) {})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if err := a.StartMCP(ctx); err != nil {
		t.Fatal(err)
	}
	// A token stands for one session of one workspace, here a folder the app doesn't have open.
	endpoint, token, revoke := a.MCPGrant(dir, "outside")
	frames := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"ping"}
{"jsonrpc":"2.0","id":3,"method":"tools/list"}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"context.get","arguments":{}}}
{"jsonrpc":"2.0","id":5,"method":"resources/list"}
`
	answers := func(token string) []map[string]any {
		t.Setenv("OUTREACHDEX_MCP_ENDPOINT", endpoint)
		t.Setenv("OUTREACHDEX_MCP_TOKEN", token)
		out.Reset()
		if code := mcpServe([]string{"--workspace", dir}, strings.NewReader(frames), &out, &errs); code != 0 {
			t.Fatalf("exit %d", code)
		}
		var list []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
			var v map[string]any
			json.Unmarshal([]byte(line), &v)
			list = append(list, v)
		}
		return list
	}
	wrong := answers("wrong")
	if len(wrong) != 5 {
		t.Fatalf("answers %v", wrong)
	}
	if info := wrong[0]["result"].(map[string]any); info["protocolVersion"] != "2025-06-18" || info["serverInfo"].(map[string]any)["name"] != "sitemoment-outreach" {
		t.Errorf("initialize %v", info)
	}
	if !strings.Contains(fmt.Sprint(wrong[2]["error"]), "token doesn't match") {
		t.Errorf("tools/list with another token %v", wrong[2])
	}
	if call := wrong[3]["result"].(map[string]any); call["isError"] != true || !strings.Contains(fmt.Sprint(call["content"]), "token doesn't match") {
		t.Errorf("tools/call with another token %v", call)
	}
	if wrong[4]["error"] == nil {
		t.Errorf("resources/list %v", wrong[4])
	}
	// The right token reaches the app, which doesn't have this folder open.
	if call := answers(token)[3]["result"].(map[string]any); !strings.Contains(fmt.Sprint(call["content"]), "工作区还没有打开") {
		t.Errorf("tools/call for a closed workspace %v", call)
	}
	// An ended session's token no longer reaches the app.
	revoke()
	if call := answers(token)[3]["result"].(map[string]any); !strings.Contains(fmt.Sprint(call["content"]), "token doesn't match") {
		t.Errorf("tools/call with a revoked token %v", call)
	}
}
