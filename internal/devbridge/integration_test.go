// SPDX-License-Identifier: AGPL-3.0-or-later
package devbridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestRealStdioProcess(t *testing.T) {
	dir := t.TempDir()
	st, e := store.Open(filepath.Join(dir, "sitemoment.db"))
	must(t, e)
	must(t, st.Migrate(ctx))
	s, e := st.AddSite(ctx, "stdio.example.com", time.Now().Unix())
	must(t, e)
	must(t, (&Service{Store: st}).Save(ctx, Settings{Enabled: true, Sites: []int64{s.ID}}))
	must(t, st.Close())
	exe := filepath.Join(t.TempDir(), "sitemoment-mcp")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	build := exec.Command("go", "build", "-o", exe, "./cmd/sitemoment-mcp")
	build.Dir = filepath.Join("..", "..")
	raw, e := build.CombinedOutput()
	if e != nil {
		t.Fatalf("build: %v\n%s", e, raw)
	}
	runctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runctx, exe)
	cmd.Env = append(os.Environ(), "SITEMOMENT_DATA_DIR="+dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, e := cmd.StdinPipe()
	must(t, e)
	out, e := cmd.StdoutPipe()
	must(t, e)
	must(t, cmd.Start())
	defer func() { in.Close(); cancel(); _ = cmd.Wait() }()
	lines := make(chan []byte, 32)
	done := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 4096), 2<<20)
		for sc.Scan() {
			lines <- bytes.Clone(sc.Bytes())
		}
		done <- sc.Err()
		close(lines)
	}()
	send := func(id int, method string, params any) {
		t.Helper()
		request := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
		if id > 0 {
			request["id"] = id
		}
		must(t, json.NewEncoder(in).Encode(request))
	}
	receive := func(id int) map[string]any {
		t.Helper()
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					t.Fatalf("stdout ended: %s", stderr.String())
				}
				var message map[string]any
				if e := json.Unmarshal(line, &message); e != nil {
					t.Fatalf("stdout is not JSON-RPC: %q", line)
				}
				if message["jsonrpc"] != "2.0" {
					t.Fatalf("not JSON-RPC: %s", line)
				}
				if message["id"] == float64(id) {
					if message["error"] != nil {
						t.Fatalf("RPC error: %s", line)
					}
					return message["result"].(map[string]any)
				}
			case <-runctx.Done():
				t.Fatalf("timeout: %s", stderr.String())
			}
		}
	}
	send(1, "initialize", map[string]any{"protocolVersion": "2026-07-28", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "integration-client", "version": "1"}})
	init := receive(1)
	if init["serverInfo"].(map[string]any)["name"] != "sitemoment" {
		t.Fatal(init)
	}
	send(0, "notifications/initialized", map[string]any{})
	send(2, "tools/list", map[string]any{})
	listed := receive(2)
	if len(listed["tools"].([]any)) != 10 {
		t.Fatal(listed)
	}
	send(3, "tools/call", map[string]any{"name": "sm_sites", "arguments": map[string]any{}})
	result := receive(3)
	if result["isError"] == true || len(result["structuredContent"].(map[string]any)["sites"].([]any)) != 1 {
		t.Fatal(result)
	}
	send(4, "prompts/list", map[string]any{})
	if len(receive(4)["prompts"].([]any)) != 2 {
		t.Fatal("missing prompts")
	}
	send(5, "prompts/get", map[string]any{"name": "sm_seo_pass"})
	if len(receive(5)["messages"].([]any)) != 1 {
		t.Fatal("missing prompt")
	}

	// The desktop and MCP process may write concurrently; WAL/busy timeout must queue them.
	writer, e := store.Open(filepath.Join(dir, "sitemoment.db"))
	must(t, e)
	writes := make(chan error, 1)
	go func() {
		defer writer.Close()
		for i := 0; i < 40; i++ {
			if e := writer.SetSetting(ctx, "devbridge.integration-nonce", fmt.Sprint(i)); e != nil {
				writes <- e
				return
			}
		}
		writes <- nil
	}()
	for id := 10; id < 20; id++ {
		send(id, "tools/call", map[string]any{"name": "sm_sites", "arguments": map[string]any{}})
		if receive(id)["isError"] == true {
			t.Fatal("concurrent MCP write failed")
		}
	}
	must(t, <-writes)
	// A setting changed by another connection takes effect without restarting MCP.
	st, e = store.Open(filepath.Join(dir, "sitemoment.db"))
	must(t, e)
	must(t, st.SetSetting(ctx, "devbridge.enabled", "false"))
	must(t, st.Close())
	send(6, "tools/call", map[string]any{"name": "sm_sites", "arguments": map[string]any{}})
	if receive(6)["isError"] != true {
		t.Fatal("stale permissions")
	}
	must(t, in.Close())
	select {
	case e := <-done:
		must(t, e)
	case <-runctx.Done():
		t.Fatal("process did not close stdout")
	}
	for line := range lines {
		var message map[string]any
		must(t, json.Unmarshal(line, &message))
		if message["jsonrpc"] != "2.0" {
			t.Fatalf("stdout noise %q", line)
		}
	}
	must(t, cmd.Wait())
	if stderr.Len() > 0 {
		t.Logf("stderr: %s", stderr.String())
	}
	st, e = store.Open(filepath.Join(dir, "sitemoment.db"))
	must(t, e)
	defer st.Close()
	calls, e := st.DevbridgeCalls(ctx)
	must(t, e)
	if len(calls) != 12 || calls[0].Client != "integration-client" {
		t.Fatal(calls)
	}
}
