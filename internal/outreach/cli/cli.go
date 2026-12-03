// SPDX-License-Identifier: AGPL-3.0-or-later

// Package cli is the outreach commands of the app binary: `sitemoment-desktop outreach mcp` (the
// stdio MCP server the Agent's CLI starts) and `sitemoment-desktop outreach source check`.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/app"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/service"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/version"
	"github.com/sitemoment/sitemoment-desktop/internal/paths"
)

// Run runs the outreach command args name (the words after `outreach`), and reports whether
// they named one.
func Run(args []string, stdout, stderr io.Writer) (bool, int) {
	switch {
	case len(args) >= 2 && args[0] == "source" && args[1] == "check":
		return true, sourceCheck(args[2:], stdout, stderr)
	case len(args) >= 1 && args[0] == "mcp":
		return true, mcpServe(args[1:], os.Stdin, stdout, stderr)
	}
	return false, 0
}

// mcpServe is `sitemoment-desktop outreach mcp --workspace <root>`: the stdio MCP server the Agent's CLI starts.
// It forwards tools/list and tools/call to the running OutreachDex (OUTREACHDEX_MCP_ENDPOINT,
// OUTREACHDEX_MCP_TOKEN), which owns the workspace and its open editors.
func mcpServe(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	workspace := flags.String("workspace", "", "the workspace folder (the app's terminals; an external client gets SiteMoment's own)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	endpoint, token := os.Getenv("OUTREACHDEX_MCP_ENDPOINT"), os.Getenv("OUTREACHDEX_MCP_TOKEN")
	if endpoint == "" || token == "" {
		// An MCP client of the person's own (Claude Code): the running app's connect file.
		c, err := readConnect()
		if err != nil {
			fmt.Fprintln(stderr, "SiteMoment isn't running (or 外联 isn't available): open SiteMoment, then start this MCP server again.")
			return 2
		}
		endpoint, token = c.Endpoint, c.Token
	}
	// Set for the app's terminals, so the app shows which session did what.
	session := os.Getenv("OUTREACHDEX_TERMINAL_SESSION")
	in := bufio.NewScanner(stdin)
	in.Buffer(nil, 8<<20)
	out := json.NewEncoder(stdout)
	for in.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &msg) != nil || len(msg.ID) == 0 {
			continue // notifications and malformed lines need no answer
		}
		var result any
		var err error
		switch msg.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "sitemoment-outreach", "version": version.App},
				"instructions": "These are the tools of SiteMoment 外联 (one-to-one outreach): its workspace is SiteMoment's, not your working directory, so read and change it only through these tools. Manage contacts and drafts. For a new request about the current person, call context.get once and pin the returned contact for the task. Explicitly named contacts take precedence. mail.accounts and mail.sync synchronize connected incoming mailboxes, never send. No sending tool exists. Report progress and completion with task.report; show results to the user with ui.open. Use dossier.write_section only for the agent-owned sections. The table_* tools act on contacts.ktable."}
		case "ping":
			result = map[string]any{}
		case "tools/list":
			// The tools are the same for every workspace: answered here, so a client lists them
			// at once, whatever the app is busy with (or whether it runs).
			if tools, ok := localTools(); ok {
				result = map[string]any{"tools": tools}
				break
			}
			result, err = forward(endpoint, token, map[string]any{"method": msg.Method, "params": msg.Params, "workspace": *workspace, "session": session})
		case "tools/call":
			result, err = forward(endpoint, token, map[string]any{"method": msg.Method, "params": msg.Params, "workspace": *workspace, "session": session})
		default:
			err = fmt.Errorf("Unsupported MCP method: %s", msg.Method)
		}
		answer := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
		switch {
		case err == nil:
			answer["result"] = result
		case msg.Method == "tools/call":
			answer["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": err.Error()}}, "isError": true}
		default:
			answer["error"] = map[string]any{"code": -32601, "message": err.Error()}
		}
		out.Encode(answer)
	}
	return 0
}

// localTools are the workspace's and the kits' tools, from the Kition bundle this program ships
// with (SITEMOMENT_KITION_SDK, else the app bundle's Resources/kition).
func localTools() ([]service.Tool, bool) {
	bundle := os.Getenv("SITEMOMENT_KITION_SDK")
	if bundle == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, false
		}
		bundle = filepath.Join(filepath.Dir(exe), "..", "Resources", "kition")
	}
	kit, err := service.KitTools(bundle)
	if err != nil {
		return nil, false
	}
	return append(service.WorkspaceTools(), kit...), true
}

// readConnect reads the connect file the running app leaves in its data folder.
func readConnect() (app.Connect, error) {
	var c app.Connect
	dir, err := paths.DataDir()
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "outreach", app.ConnectFile))
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil || c.Endpoint == "" || c.Token == "" {
		return c, errors.New("invalid connect file")
	}
	return c, nil
}

// forward sends one request to the app's MCP bridge and waits (3 minutes at most) for its answer.
func forward(endpoint, token string, request map[string]any) (any, error) {
	conn, err := net.DialTimeout("tcp", endpoint, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("SiteMoment isn't reachable (%v). Keep the app open while the Agent works.", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Minute))
	b, _ := json.Marshal(map[string]any{"token": token, "request": request})
	if _, err := conn.Write(append(b, '\n')); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return nil, errors.New("SiteMoment didn't answer.")
	}
	var answer struct {
		Result any    `json:"result"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(line, &answer); err != nil {
		return nil, err
	}
	if answer.Error != "" {
		return nil, errors.New(answer.Error)
	}
	return answer.Result, nil
}

// sourceCheck is `sitemoment-desktop outreach source check <base-url> --token <token> [--header <name>] [--json]`:
// the conformance checks a source must pass before it is connected (docs/outreach/gcsp.md §9).
func sourceCheck(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("source check", flag.ContinueOnError)
	flags.SetOutput(stderr)
	token := flags.String("token", "", "the source's read-only token")
	header := flags.String("header", "Authorization", "the header that carries the token")
	asJSON := flags.Bool("json", false, "print the report as JSON")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: sitemoment-desktop outreach source check <base-url> --token <token> [--header <name>] [--json]")
		flags.PrintDefaults()
	}
	// The URL may come before or after the flags.
	var url string
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		url, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if url == "" && flags.NArg() > 0 {
		url = flags.Arg(0)
	}
	if url == "" {
		flags.Usage()
		return 2
	}
	client, err := gcsp.NewClient(url, *header, *token)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	report := gcsp.Check(ctx, client)
	if *asJSON {
		out := json.NewEncoder(stdout)
		out.SetIndent("", "  ")
		out.Encode(map[string]any{"passed": report.Passed(), "findings": report.Findings, "manifest": report.Manifest})
	} else {
		for _, f := range report.Findings {
			fmt.Fprintf(stdout, "%-4s  %s: %s\n", map[gcsp.Level]string{gcsp.OK: "ok", gcsp.Warn: "warn", gcsp.Fail: "FAIL"}[f.Level], f.Name, f.Detail)
		}
		if report.Passed() {
			fmt.Fprintln(stdout, "\nThe source passes. Connect it in SiteMoment → 外联 → Sources.")
		} else {
			fmt.Fprintln(stdout, "\nThe source doesn't pass yet. Fix the failures above and check again.")
		}
	}
	if !report.Passed() {
		return 1
	}
	return 0
}
