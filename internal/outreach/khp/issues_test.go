// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

// Regression checks for the issues OutreachDex filed against the Kition SDK, one test per issue,
// each written from the published material of the bundle under test. Run with
// `go test -tags kit -run Issue -v ./internal/khp`.
package khp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// executeAs runs a command with an origin label (kit-protocol.md section 6).
func executeAs(t *testing.T, k *Kit, documentID, command, origin, label string, params map[string]any) (json.RawMessage, error) {
	t.Helper()
	req := map[string]any{"documentId": documentID, "command": command, "params": params, "origin": origin}
	if label != "" {
		req["originLabel"] = label
	}
	var out struct {
		Result json.RawMessage `json:"result"`
	}
	err := k.Call(context.Background(), "commands.execute", req, &out)
	return out.Result, err
}

type paramError struct {
	Path     string `json:"path"`
	Message  string `json:"message"`
	Expected string `json:"expected"`
}

func paramErrors(t *testing.T, err error) (detail string, list []paramError) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != -32022 {
		t.Fatalf("got %v, want -32022 invalid_params", err)
	}
	var data struct {
		Reason string       `json:"reason"`
		Detail string       `json:"detail"`
		Errors []paramError `json:"errors"`
	}
	if err := json.Unmarshal(e.Data, &data); err != nil {
		t.Fatalf("error data %s: %v", e.Data, err)
	}
	t.Logf("data %s", e.Data)
	return data.Detail, data.Errors
}

// kition-sdk#3: invalid_params lists the wrong parameters in data.errors, path a JSON Pointer.
func TestIssueSDK3InvalidParamsErrors(t *testing.T) {
	cases := []struct {
		kit, format, file, command string
		params                     map[string]any
		path                       string
	}{
		{"table", "ktable", "t.ktable", "table.tables.create", map[string]any{"title": "Contacts", "fields": []map[string]any{
			{"title": "Name", "type": "text", "primary": true}, {"title": "Email", "type": "no-such-type"}}}, "/fields/1/type"},
		{"note", "markdown", "n.md", "note.write", map[string]any{"markdown": 42}, "/markdown"},
	}
	for _, c := range cases {
		t.Run(c.kit, func(t *testing.T) {
			files, _ := NewFileHost(t.TempDir())
			k := launch(t, c.kit, files)
			doc := newDocument(t, k, files, c.file, c.format)
			_, err := execute(t, k, doc.DocumentID, c.command, "system", c.params)
			detail, list := paramErrors(t, err)
			if len(list) == 0 {
				t.Fatal("no data.errors")
			}
			if list[0].Path != c.path || list[0].Message == "" {
				t.Errorf("data.errors[0] = %+v, want path %s and a message", list[0], c.path)
			}
			if detail != list[0].Message {
				t.Errorf("data.detail %q does not repeat the first message %q", detail, list[0].Message)
			}
		})
	}
}

// kition-sdk#4: kition-kits-mcp finds the bundle's kits with the documented launch lines,
// without bin/ on the PATH.
func TestIssueSDK4KitsMCP(t *testing.T) {
	root := bundle(t)
	arch := map[string]string{"arm64": "arm64", "amd64": "x64"}[runtime.GOARCH]
	bin := filepath.Join("bin", runtime.GOOS+"-"+arch)
	launches := map[string][]string{
		"--kits-dir kits":    {"--kits-dir", "kits"},
		"--kit <executable>": {"--kit", filepath.Join(bin, "kition-table"), "--kit", filepath.Join(bin, "kition-note")},
	}
	for name, args := range launches {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, filepath.Join(root, bin, "kition-kits-mcp"), append([]string{"--workspace", t.TempDir()}, args...)...)
			cmd.Dir = root
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME")}
			cmd.Stderr = testWriter{t}
			stdin, _ := cmd.StdinPipe()
			stdout, _ := cmd.StdoutPipe()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			lines := bufio.NewScanner(stdout)
			lines.Buffer(nil, 64<<20)
			send := func(m map[string]any) {
				m["jsonrpc"] = "2.0"
				b, _ := json.Marshal(m)
				stdin.Write(append(b, '\n'))
			}
			answer := func(id int) json.RawMessage {
				for lines.Scan() {
					var m struct {
						ID     *int            `json:"id"`
						Result json.RawMessage `json:"result"`
						Error  json.RawMessage `json:"error"`
					}
					if json.Unmarshal(lines.Bytes(), &m) == nil && m.ID != nil && *m.ID == id {
						if m.Error != nil {
							t.Fatalf("request %d: %s", id, m.Error)
						}
						return m.Result
					}
				}
				t.Fatalf("no answer to request %d: %v", id, lines.Err())
				return nil
			}
			send(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "outreachdex-khp-test", "version": "0"}}})
			answer(1)
			send(map[string]any{"method": "notifications/initialized"})
			send(map[string]any{"id": 2, "method": "tools/list"})
			var tools struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			}
			json.Unmarshal(answer(2), &tools)
			var names []string
			for _, tool := range tools.Tools {
				names = append(names, tool.Name)
			}
			t.Logf("%d tools: %v", len(names), names)
			for _, prefix := range []string{"table_", "note_"} {
				if !slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, prefix) }) {
					t.Errorf("no %s* tool", prefix)
				}
			}
		})
	}
	out, err := exec.Command(filepath.Join(root, bin, "kition-kits-mcp"), "--list-kits", "--kits-dir", filepath.Join(root, "kits")).CombinedOutput()
	t.Logf("--list-kits: %s", out)
	if err != nil {
		t.Fatal(err)
	}
}

// kition-table#2: field types are an enum in the params schema; a new .ktable's starter table can
// be deleted as a host write the person's undo does not bring back.
func TestIssueTable2SchemaFromPublishedMaterial(t *testing.T) {
	files, _ := NewFileHost(t.TempDir())
	k := launch(t, "table", files)
	doc := newDocument(t, k, files, "contacts.ktable", "ktable")

	var types []string
	for _, c := range commands(t, k, doc.DocumentID) {
		if c.ID != "table.fields.create" {
			continue
		}
		var params struct {
			Properties struct {
				Type struct {
					Enum        []string `json:"enum"`
					Description string   `json:"description"`
				} `json:"type"`
			} `json:"properties"`
		}
		json.Unmarshal(c.Params, &params)
		types = params.Properties.Type.Enum
	}
	// The identifiers internal/service/schema.go uses.
	for _, want := range []string{"text", "long_text", "number", "url", "checkbox", "date", "datetime", "single_select", "multi_select"} {
		if !slices.Contains(types, want) {
			t.Errorf("type enum %v lacks %s", types, want)
		}
	}

	list := func() []string {
		var tables struct {
			Result struct {
				Items []struct {
					ID   int    `json:"id"`
					Name string `json:"name"`
				} `json:"items"`
			} `json:"result"`
		}
		json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.tables.list", "agent", map[string]any{}), &tables)
		var out []string
		for _, tb := range tables.Result.Items {
			out = append(out, fmt.Sprintf("%d:%s", tb.ID, tb.Name))
		}
		return out
	}
	starter := list()
	t.Logf("a new .ktable holds %v", starter)
	if len(starter) != 1 || !strings.HasPrefix(starter[0], "1:") {
		t.Fatalf("starter tables %v, want table 1", starter)
	}
	if _, err := executeAs(t, k, doc.DocumentID, "table.tables.delete", "system", "outreachdex", map[string]any{"tableId": 1}); err != nil {
		t.Fatal(err)
	}
	executeAs(t, k, doc.DocumentID, "edit.undo", "user", "", map[string]any{"scope": "person"})
	if after := list(); len(after) != 0 {
		t.Errorf("after the person's undo the document holds %v, want no table", after)
	}
}

// kition-table#3, kition-note#2: every command has a description and an output schema, and a
// result's members are the ones its schema names.
func TestIssueCommandDescriptionsAndOutput(t *testing.T) {
	cases := []struct {
		kit, format, file, command string
		params                     map[string]any
	}{
		{"table", "ktable", "t.ktable", "table.tables.list", map[string]any{}},
		{"note", "markdown", "n.md", "text.read", map[string]any{}},
	}
	for _, c := range cases {
		t.Run(c.kit, func(t *testing.T) {
			files, _ := NewFileHost(t.TempDir())
			k := launch(t, c.kit, files)
			doc := newDocument(t, k, files, c.file, c.format)
			list := commands(t, k, doc.DocumentID)
			var output json.RawMessage
			for _, cmd := range list {
				if cmd.Description == "" || len(cmd.Output) == 0 {
					t.Errorf("%s: description %q, output %s", cmd.ID, cmd.Description, cmd.Output)
				}
				if cmd.ID == c.command {
					output = cmd.Output
				}
			}
			t.Logf("%d commands", len(list))
			var schema struct {
				Properties map[string]json.RawMessage `json:"properties"`
				Required   []string                   `json:"required"`
			}
			json.Unmarshal(output, &schema)
			var result map[string]json.RawMessage
			json.Unmarshal(mustExecute(t, k, doc.DocumentID, c.command, "agent", c.params), &result)
			for member := range result {
				if _, ok := schema.Properties[member]; !ok {
					t.Errorf("%s answered %s, which its output schema does not name", c.command, member)
				}
			}
			for _, member := range schema.Required {
				if _, ok := result[member]; !ok {
					t.Errorf("%s's answer lacks the required %s", c.command, member)
				}
			}
		})
	}
}

// kition-sdk#5: a write with origin system and an originLabel is a step of no undo history, on
// both kits; the person's own step before it is still theirs to undo.
func TestIssueSDK5SystemOriginUndo(t *testing.T) {
	t.Run("table", func(t *testing.T) {
		files, _ := NewFileHost(t.TempDir())
		k := launch(t, "table", files)
		doc := newDocument(t, k, files, "t.ktable", "ktable")
		var created struct {
			Result struct {
				ID int `json:"id"`
			} `json:"result"`
		}
		json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.tables.create", "system", map[string]any{"title": "Contacts", "fields": []map[string]any{{"name": "name", "title": "Name", "type": "text", "primary": true}}}), &created)
		names := func() []string {
			var page struct {
				Result struct {
					Items []struct {
						Values map[string]any `json:"values"`
					} `json:"items"`
				} `json:"result"`
			}
			json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.records.list", "agent", map[string]any{"tableId": created.Result.ID}), &page)
			var out []string
			for _, r := range page.Result.Items {
				for _, v := range r.Values {
					if s, ok := v.(string); ok {
						out = append(out, s)
					}
				}
			}
			slices.Sort(out)
			return out
		}
		mustExecute(t, k, doc.DocumentID, "table.records.create", "user", map[string]any{"tableId": created.Result.ID, "values": map[string]any{"name": "Typed by the person"}})
		if _, err := executeAs(t, k, doc.DocumentID, "table.records.create", "system", "emailsync", map[string]any{"tableId": created.Result.ID, "values": map[string]any{"name": "From mail sync"}}); err != nil {
			t.Fatal(err)
		}
		mustExecute(t, k, doc.DocumentID, "edit.undo", "user", map[string]any{"scope": "person"})
		got := names()
		t.Logf("after one undo by the person: %v", got)
		if !slices.Equal(got, []string{"From mail sync"}) {
			t.Errorf("records %v, want only the host's", got)
		}
		mustExecute(t, k, doc.DocumentID, "edit.undo", "user", map[string]any{"scope": "person"})
		if got := names(); !slices.Equal(got, []string{"From mail sync"}) {
			t.Errorf("after a second undo: %v, want the host's record still there", got)
		}
	})
	t.Run("note", func(t *testing.T) {
		files, _ := NewFileHost(t.TempDir())
		k := launch(t, "note", files)
		doc := newDocument(t, k, files, "n.md", "markdown")
		text := func() string {
			var read struct {
				Text string `json:"text"`
			}
			json.Unmarshal(mustExecute(t, k, doc.DocumentID, "text.read", "agent", map[string]any{}), &read)
			return read.Text
		}
		if _, err := executeAs(t, k, doc.DocumentID, "note.write", "system", "emailsync", map[string]any{"markdown": "# Ada\n\nFrom mail sync.\n"}); err != nil {
			t.Fatal(err)
		}
		mustExecute(t, k, doc.DocumentID, "edit.undo", "user", map[string]any{"scope": "person"})
		if got := text(); got != "# Ada\n\nFrom mail sync.\n" {
			t.Errorf("after the person's undo the note reads %q, want the host's write", got)
		}
		if st := state(t, k, doc.DocumentID); st.CanUndo {
			t.Errorf("canUndo after only a host write")
		}
	})
	t.Run("bad label", func(t *testing.T) {
		files, _ := NewFileHost(t.TempDir())
		k := launch(t, "note", files)
		doc := newDocument(t, k, files, "n.md", "markdown")
		_, err := executeAs(t, k, doc.DocumentID, "note.write", "system", "not a label!", map[string]any{"markdown": "x"})
		t.Logf("originLabel %q -> %v (data %s)", "not a label!", err, errorData(err))
	})
}

// kition-sdk#6: a file changed under unsaved edits puts the document in conflict, said in
// document.didChangeState; document.reload resolves it.
func TestIssueSDK6Conflict(t *testing.T) {
	type tc struct {
		kit, format, file string
		write             func(t *testing.T, k *Kit, documentID, text string)
		read              func(t *testing.T, k *Kit, documentID string) string
	}
	note := tc{"note", "markdown", "n.md",
		func(t *testing.T, k *Kit, id, text string) {
			mustExecute(t, k, id, "note.write", "user", map[string]any{"markdown": text})
		},
		func(t *testing.T, k *Kit, id string) string {
			var read struct {
				Text string `json:"text"`
			}
			json.Unmarshal(mustExecute(t, k, id, "text.read", "agent", map[string]any{}), &read)
			return read.Text
		}}
	for _, c := range []tc{note} {
		t.Run(c.kit, func(t *testing.T) {
			root := t.TempDir()
			files, _ := NewFileHost(root)
			var mu sync.Mutex
			var states []documentState
			ctx := context.Background()
			k, err := Launch(ctx, Options{
				Executable: executable(t, c.kit), Client: ClientInfo{Name: "outreachdex-khp-test", Version: "0"}, Files: files, Stderr: testWriter{t},
				Notify: func(method string, params json.RawMessage) {
					if method == "document.didChangeState" {
						var st documentState
						json.Unmarshal(params, &st)
						mu.Lock()
						states = append(states, st)
						mu.Unlock()
					}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer k.Shutdown(ctx)
			doc := newDocument(t, k, files, c.file, c.format)
			c.write(t, k, doc.DocumentID, "one\n")
			if err := k.Call(ctx, "document.save", map[string]any{"documentId": doc.DocumentID}, nil); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, c.file)
			sawConflict := func(want bool) bool {
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					mu.Lock()
					n := len(states)
					last := documentState{}
					if n > 0 {
						last = states[n-1]
					}
					mu.Unlock()
					if n > 0 && last.Conflict == want {
						return true
					}
					time.Sleep(20 * time.Millisecond)
				}
				return false
			}

			// Clean: the kit reads the file again, no conflict.
			time.Sleep(10 * time.Millisecond)
			os.WriteFile(path, []byte("two\n"), 0o644)
			k.Notify("document.didChangeOnDisk", map[string]any{"documentId": doc.DocumentID})
			time.Sleep(300 * time.Millisecond)
			if got, st := c.read(t, k, doc.DocumentID), state(t, k, doc.DocumentID); got != "two\n" || st.Conflict {
				t.Errorf("clean document after didChangeOnDisk: %q, conflict %v", got, st.Conflict)
			}

			// Dirty: the kit keeps the edits and reports the conflict.
			c.write(t, k, doc.DocumentID, "mine\n")
			time.Sleep(10 * time.Millisecond)
			os.WriteFile(path, []byte("theirs\n"), 0o644)
			mu.Lock()
			states = nil
			mu.Unlock()
			k.Notify("document.didChangeOnDisk", map[string]any{"documentId": doc.DocumentID})
			if !sawConflict(true) {
				t.Errorf("no document.didChangeState with conflict true; got %+v", states)
			}
			if st := state(t, k, doc.DocumentID); !st.Conflict || !st.Dirty {
				t.Errorf("document.list: %+v, want dirty and in conflict", st)
			}
			if got := c.read(t, k, doc.DocumentID); got != "mine\n" {
				t.Errorf("the kit dropped the unsaved edit: %q", got)
			}

			// document.reload takes the file and clears the conflict.
			var reloaded documentState
			if err := k.Call(ctx, "document.reload", map[string]any{"documentId": doc.DocumentID}, &reloaded); err != nil {
				t.Fatal(err)
			}
			if got := c.read(t, k, doc.DocumentID); got != "theirs\n" || reloaded.Conflict || reloaded.Dirty {
				t.Errorf("after document.reload: %q, %+v", got, reloaded)
			}

			// A save that fails file_conflict puts the document in conflict too.
			c.write(t, k, doc.DocumentID, "mine again\n")
			time.Sleep(10 * time.Millisecond)
			os.WriteFile(path, []byte("theirs again\n"), 0o644)
			mu.Lock()
			states = nil
			mu.Unlock()
			err = k.Call(ctx, "document.save", map[string]any{"documentId": doc.DocumentID}, nil)
			var e *Error
			if !errors.As(err, &e) || e.Code != CodeFileConflict {
				t.Fatalf("save over a changed file: %v", err)
			}
			if st := state(t, k, doc.DocumentID); !st.Conflict {
				t.Errorf("after a file_conflict save: %+v, want conflict", st)
			}
			if b, _ := os.ReadFile(path); string(b) != "theirs again\n" {
				t.Errorf("file overwritten: %q", b)
			}
		})
	}
}

// kition-sdk#6 on kit.table, as first reported: another process saves the table while this kit
// holds an unsaved edit.
func TestIssueSDK6ConflictTable(t *testing.T) {
	root := t.TempDir()
	files, _ := NewFileHost(root)
	ctx := context.Background()
	var mu sync.Mutex
	var conflicts []bool
	k, err := Launch(ctx, Options{
		Executable: executable(t, "table"), Client: ClientInfo{Name: "outreachdex-khp-test", Version: "0"}, Files: files, Stderr: testWriter{t},
		Notify: func(method string, params json.RawMessage) {
			if method == "document.didChangeState" {
				var st documentState
				json.Unmarshal(params, &st)
				mu.Lock()
				conflicts = append(conflicts, st.Conflict)
				mu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer k.Shutdown(ctx)
	doc := newDocument(t, k, files, "contacts.ktable", "ktable")
	var created struct {
		Result struct {
			ID int `json:"id"`
		} `json:"result"`
	}
	json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.tables.create", "system", map[string]any{"title": "Contacts", "fields": []map[string]any{{"name": "name", "title": "Name", "type": "text", "primary": true}}}), &created)
	tableID := created.Result.ID
	add := func(k *Kit, id, name string) {
		mustExecute(t, k, id, "table.records.create", "user", map[string]any{"tableId": tableID, "values": map[string]any{"name": name}})
	}
	total := func() int {
		var page struct {
			Result struct {
				Total int `json:"total"`
			} `json:"result"`
		}
		json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.records.list", "agent", map[string]any{"tableId": tableID, "limit": 1}), &page)
		return page.Result.Total
	}
	add(k, doc.DocumentID, "Ada")
	if err := k.Call(ctx, "document.save", map[string]any{"documentId": doc.DocumentID}, nil); err != nil {
		t.Fatal(err)
	}
	other := launch(t, "table", files)
	h, _ := files.Grant("contacts.ktable", RightRead, RightWrite)
	var od documentState
	if err := other.Call(ctx, "document.open", map[string]any{"file": h.Handle}, &od); err != nil {
		t.Fatal(err)
	}
	elsewhere := func(name string) {
		add(other, od.DocumentID, name)
		if err := other.Call(ctx, "document.save", map[string]any{"documentId": od.DocumentID}, nil); err != nil {
			t.Fatal(err)
		}
	}

	elsewhere("Grace")
	k.Notify("document.didChangeOnDisk", map[string]any{"documentId": doc.DocumentID})
	time.Sleep(300 * time.Millisecond)
	if n, st := total(), state(t, k, doc.DocumentID); n != 2 || st.Conflict {
		t.Errorf("clean document after didChangeOnDisk: %d records (file has 2), conflict %v", n, st.Conflict)
	}

	add(k, doc.DocumentID, "Unsaved here")
	elsewhere("Linus")
	mu.Lock()
	conflicts = nil
	mu.Unlock()
	k.Notify("document.didChangeOnDisk", map[string]any{"documentId": doc.DocumentID})
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	t.Logf("didChangeState conflict values after didChangeOnDisk: %v", conflicts)
	if !slices.Contains(conflicts, true) {
		t.Errorf("no document.didChangeState with conflict true")
	}
	mu.Unlock()
	if st := state(t, k, doc.DocumentID); !st.Conflict || !st.Dirty || total() != 3 {
		t.Errorf("dirty document: %+v with %d records, want dirty, in conflict, and its own 3", st, total())
	}
	var reloaded documentState
	if err := k.Call(ctx, "document.reload", map[string]any{"documentId": doc.DocumentID}, &reloaded); err != nil {
		t.Fatal(err)
	}
	var page struct {
		Result struct {
			Items []struct {
				Values map[string]any `json:"values"`
			} `json:"items"`
		} `json:"result"`
	}
	json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.records.list", "agent", map[string]any{"tableId": tableID}), &page)
	var names []string
	for _, r := range page.Result.Items {
		names = append(names, fmt.Sprint(r.Values["name"]))
	}
	if !slices.Equal(names, []string{"Ada", "Grace", "Linus"}) || reloaded.Conflict || reloaded.Dirty {
		t.Errorf("after document.reload: %v, %+v; want the file's Ada, Grace, Linus", names, reloaded)
	}
}

// kition-table#8: a values key that names no field is refused, with data.errors at /values/<key>;
// a field's title as the key is answered with the field's name.
func TestIssueTable8UnknownValueKey(t *testing.T) {
	files, _ := NewFileHost(t.TempDir())
	k := launch(t, "table", files)
	doc := newDocument(t, k, files, "t.ktable", "ktable")
	var created struct {
		Result struct {
			ID int `json:"id"`
		} `json:"result"`
	}
	json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.tables.create", "system", map[string]any{"title": "Contacts", "fields": []map[string]any{{"title": "Primary channel", "type": "text", "primary": true}}}), &created)
	tableID := created.Result.ID

	_, err := execute(t, k, doc.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"Primary channel": "Email"}})
	_, list := paramErrors(t, err)
	if len(list) != 1 || list[0].Path != "/values/Primary channel" || !strings.Contains(list[0].Message, "primary_channel") {
		t.Errorf("records.create keyed by title: %+v, want one error at /values/Primary channel naming primary_channel", list)
	}

	var record struct {
		Result struct {
			ID     int            `json:"id"`
			Values map[string]any `json:"values"`
		} `json:"result"`
	}
	json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"primary_channel": "Email"}}), &record)
	if record.Result.Values["primary_channel"] != "Email" {
		t.Errorf("records.create keyed by name stored %v", record.Result.Values)
	}
	_, err = execute(t, k, doc.DocumentID, "table.records.update", "system", map[string]any{"tableId": tableID, "recordId": record.Result.ID, "values": map[string]any{"no_such_field": "x"}})
	if _, list := paramErrors(t, err); len(list) != 1 || list[0].Path != "/values/no_such_field" {
		t.Errorf("records.update with an unknown key: %+v", list)
	}
}

// kition-sdk#8: a kit whose host connection closes without kit.shutdown, as when the host
// crashes, exits within 5 seconds (kit-protocol.md section 4).
func TestIssueSDK8KitEndsWithHost(t *testing.T) {
	for _, kit := range []string{"table", "note"} {
		files, _ := NewFileHost(t.TempDir())
		k := launch(t, kit, files)
		pid := k.PID()
		k.Conn.Close()
		alive := true
		for i := 0; i < 50 && alive; i++ {
			time.Sleep(100 * time.Millisecond)
			alive = syscall.Kill(pid, 0) == nil && !exited(pid)
		}
		if alive {
			t.Errorf("kition-%s still runs 5 s after its host connection closed without kit.shutdown", kit)
		}
		syscall.Kill(pid, syscall.SIGKILL)
	}
}

func exited(pid int) bool {
	var ws syscall.WaitStatus
	got, _ := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil)
	return got == pid
}

// kition-table#9: an explicit name is kept or refused, never rewritten; a name the kit derives
// from a title stays as before.
func TestIssueTable9ExplicitNames(t *testing.T) {
	files, _ := NewFileHost(t.TempDir())
	k := launch(t, "table", files)
	doc := newDocument(t, k, files, "t.ktable", "ktable")
	fields := []map[string]any{{"title": "Name", "name": "name", "type": "text", "primary": true}, {"title": "电话"}, {"title": "Ünïcode Field-2"}}
	for _, c := range []struct {
		extra map[string]any
		path  string
	}{
		{map[string]any{"title": "Phone", "name": "电话x"}, "/fields/3/name"},
		{map[string]any{"title": "Dup", "name": "name"}, "/fields/3/name"},
		{map[string]any{"title": "Trailing", "name": "phone_"}, "/fields/3/name"},
	} {
		_, err := execute(t, k, doc.DocumentID, "table.tables.create", "system", map[string]any{"title": "C", "name": "c", "fields": append(slices.Clone(fields), c.extra)})
		if _, list := paramErrors(t, err); len(list) != 1 || list[0].Path != c.path {
			t.Errorf("%v: %+v, want one error at %s", c.extra, list, c.path)
		}
	}
	var created struct {
		Result struct {
			ID     int `json:"id"`
			Fields []struct {
				Name  string `json:"name"`
				Title string `json:"title"`
			} `json:"fields"`
		} `json:"result"`
	}
	json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.tables.create", "system", map[string]any{"title": "C", "name": "c", "fields": append(slices.Clone(fields), map[string]any{"title": "Phone", "name": "phone"})}), &created)
	var names []string
	for _, f := range created.Result.Fields {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"name", "field", "n_code_field_2", "phone"}) {
		t.Errorf("names %v", names)
	}
	_, err := execute(t, k, doc.DocumentID, "table.fields.create", "system", map[string]any{"tableId": created.Result.ID, "title": "Phone 2", "name": "phone"})
	if _, list := paramErrors(t, err); len(list) != 1 || list[0].Path != "/name" {
		t.Errorf("fields.create with a taken name: %+v", list)
	}
	_, err = execute(t, k, doc.DocumentID, "table.tables.create", "system", map[string]any{"title": "D", "name": "Bad Name", "fields": fields[:1]})
	if _, list := paramErrors(t, err); len(list) != 1 || list[0].Path != "/name" {
		t.Errorf("tables.create with a bad table name: %+v", list)
	}
}
