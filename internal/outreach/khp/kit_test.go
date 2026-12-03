// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

// Integration tests against the headless executables of a Kition SDK bundle. Run with
// `go test -tags kit ./internal/khp`; KITION_SDK_BUNDLE overrides the bundle folder.
package khp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func bundle(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("KITION_SDK_BUNDLE")
	if dir == "" {
		dir = filepath.Join("..", "..", "..", "third_party", "kition")
	}
	abs, _ := filepath.Abs(dir)
	return abs
}

func executable(t *testing.T, kit string) string {
	t.Helper()
	arch := map[string]string{"arm64": "arm64", "amd64": "x64"}[runtime.GOARCH]
	path := filepath.Join(bundle(t), "bin", runtime.GOOS+"-"+arch, "kition-"+kit)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("no kition-%s in the SDK bundle: %v", kit, err)
	}
	return path
}

func launch(t *testing.T, kit string, files *FileHost) *Kit {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	k, err := Launch(ctx, Options{
		Executable: executable(t, kit),
		Client:     ClientInfo{Name: "outreachdex-khp-test", Version: "0"},
		Files:      files,
		Stderr:     testWriter{t},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = k.Shutdown(context.Background()) })
	return k
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) { w.t.Logf("kit stderr: %s", p); return len(p), nil }

// Section 3 and 4: spawn, ready line, connect, kit.initialize as host, kit.initialized.
func TestLaunchAndInitialize(t *testing.T) {
	for _, kit := range []string{"table", "note"} {
		t.Run(kit, func(t *testing.T) {
			files, err := NewFileHost(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			k := launch(t, kit, files)
			if k.Info.Kit.ID != "kit."+kit {
				t.Errorf("kit.initialize answered kit %q, want kit.%s", k.Info.Kit.ID, kit)
			}
			t.Logf("kit %s %s, capabilities %s", k.Info.Kit.ID, k.Info.Kit.Version, k.Info.Capabilities)
		})
	}
}

type documentState struct {
	DocumentID string `json:"documentId"`
	Name       string `json:"name"`
	Format     string `json:"format"`
	ReadOnly   bool   `json:"readOnly"`
	Dirty      bool   `json:"dirty"`
	CanUndo    bool   `json:"canUndo"`
	CanRedo    bool   `json:"canRedo"`
	Conflict   bool   `json:"conflict"`
}

// commandInfo is one entry of commands.list (kit-protocol.md section 6). Keep every member the
// specification names: the probe writes these back out, and a member missing here reads as one
// the kit left out.
type commandInfo struct {
	ID          string          `json:"id"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	Group       string          `json:"group,omitempty"`
	Params      json.RawMessage `json:"params,omitempty"`
	Output      json.RawMessage `json:"output,omitempty"`
	Mutates     bool            `json:"mutates"`
	Enabled     bool            `json:"enabled"`
	Menu        []string        `json:"menu,omitempty"`
	Shortcut    string          `json:"shortcut,omitempty"`
	Keywords    []string        `json:"keywords,omitempty"`
}

// newDocument opens a document on a file that doesn't exist yet (section 5, create).
func newDocument(t *testing.T, k *Kit, files *FileHost, rel, format string) documentState {
	t.Helper()
	h, err := files.Grant(rel, RightRead, RightCreate, RightWrite)
	if err != nil {
		t.Fatal(err)
	}
	var doc documentState
	if err := k.Call(context.Background(), "document.open", map[string]any{"file": h.Handle, "create": map[string]any{"format": format}}, &doc); err != nil {
		t.Fatalf("document.open create %s: %v", format, err)
	}
	return doc
}

func commands(t *testing.T, k *Kit, documentID string) []commandInfo {
	t.Helper()
	var list struct{ Commands []commandInfo }
	if err := k.Call(context.Background(), "commands.list", map[string]any{"documentId": documentID}, &list); err != nil {
		t.Fatal(err)
	}
	return list.Commands
}

func TestProbeCommands(t *testing.T) {
	if os.Getenv("KHP_PROBE") == "" {
		t.Skip("set KHP_PROBE=<folder> to write each kit's commands.list there")
	}
	for kit, format := range map[string]string{"table": "ktable", "note": "markdown"} {
		files, _ := NewFileHost(t.TempDir())
		k := launch(t, kit, files)
		ext := map[string]string{"ktable": "ktable", "markdown": "md"}[format]
		doc := newDocument(t, k, files, "new."+ext, format)
		t.Logf("%s new document %+v", kit, doc)
		out, _ := json.MarshalIndent(commands(t, k, doc.DocumentID), "", "  ")
		if err := os.WriteFile(filepath.Join(os.Getenv("KHP_PROBE"), kit+"-commands.json"), out, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func execute(t *testing.T, k *Kit, documentID, command, origin string, params map[string]any) (json.RawMessage, error) {
	t.Helper()
	var out struct {
		Changed bool            `json:"changed"`
		Result  json.RawMessage `json:"result"`
	}
	err := k.Call(context.Background(), "commands.execute", map[string]any{"documentId": documentID, "command": command, "params": params, "origin": origin}, &out)
	return out.Result, err
}

func mustExecute(t *testing.T, k *Kit, documentID, command, origin string, params map[string]any) json.RawMessage {
	t.Helper()
	result, err := execute(t, k, documentID, command, origin, params)
	if err != nil {
		t.Fatalf("%s: %v", command, err)
	}
	return result
}

type saved struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// The table side of M0: a new document, host writes with origin system, two saves of the new
// file (section 5), reopening it, and a save after another writer changed the file (FA9).
func TestTableLifecycle(t *testing.T) {
	root := t.TempDir()
	files, _ := NewFileHost(root)
	k := launch(t, "table", files)
	ctx := context.Background()
	doc := newDocument(t, k, files, "contacts.ktable", "ktable")

	created := mustExecute(t, k, doc.DocumentID, "table.tables.create", "system", map[string]any{
		"title": "Contacts", "name": "contacts",
		"fields": []map[string]any{{"name": "name", "title": "Name", "type": "text", "primary": true}, {"name": "score", "title": "Score", "type": "number"}},
	})
	t.Logf("table.tables.create -> %s", created)
	listed := mustExecute(t, k, doc.DocumentID, "table.tables.list", "system", map[string]any{})
	t.Logf("table.tables.list -> %.600s", listed)
	var tables struct {
		Result struct {
			Items []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"items"`
		} `json:"result"`
	}
	json.Unmarshal(listed, &tables)
	tableID := 0
	for _, tb := range tables.Result.Items {
		if tb.Name == "contacts" {
			tableID = tb.ID
		}
	}
	if tableID == 0 {
		t.Fatalf("no contacts table in %+v", tables)
	}

	mustExecute(t, k, doc.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"name": "Ada", "score": 3}})
	var first, second saved
	if err := k.Call(ctx, "document.save", map[string]any{"documentId": doc.DocumentID}, &first); err != nil {
		t.Fatalf("first save of a new document: %v", err)
	}
	mustExecute(t, k, doc.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"name": "Grace", "score": 5}})
	if err := k.Call(ctx, "document.save", map[string]any{"documentId": doc.DocumentID}, &second); err != nil {
		t.Fatalf("second save of a new document: %v", err)
	}
	if first.Version == "" || second.Version == "" || first.Version == second.Version {
		t.Fatalf("save versions %q then %q", first.Version, second.Version)
	}
	if err := k.Call(ctx, "document.close", map[string]any{"documentId": doc.DocumentID}, nil); err != nil {
		t.Fatal(err)
	}

	// Reopen the committed file with a read and write handle; both records are there.
	h, _ := files.Grant("contacts.ktable", RightRead, RightWrite)
	var reopened documentState
	if err := k.Call(ctx, "document.open", map[string]any{"file": h.Handle}, &reopened); err != nil {
		t.Fatal(err)
	}
	var records struct {
		Result struct {
			Total int `json:"total"`
		} `json:"result"`
	}
	listedRecords := mustExecute(t, k, reopened.DocumentID, "table.records.list", "agent", map[string]any{"tableId": tableID})
	json.Unmarshal(listedRecords, &records)
	if records.Result.Total != 2 {
		t.Fatalf("reopened table has %d records, want 2: %.400s", records.Result.Total, listedRecords)
	}

	// Another writer changes the file: the kit's next save must not overwrite it (FA9).
	path := filepath.Join(root, "contacts.ktable")
	bytes, _ := os.ReadFile(path)
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(path, bytes, 0o644)
	mustExecute(t, k, reopened.DocumentID, "table.records.create", "agent", map[string]any{"tableId": tableID, "values": map[string]any{"name": "Linus"}})
	err := k.Call(ctx, "document.save", map[string]any{"documentId": reopened.DocumentID}, nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeFileConflict {
		t.Fatalf("save over a changed file: got %v, want -32015 file_conflict", err)
	}

	// What a host learns about a field type it got wrong.
	_, err = execute(t, k, reopened.DocumentID, "table.fields.create", "system", map[string]any{"tableId": tableID, "name": "email", "title": "Email", "type": "no-such-type"})
	t.Logf("table.fields.create with an unknown type -> %v (data %s)", err, errorData(err))
}

func errorData(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return string(e.Data)
	}
	return ""
}

// The note side of M0: the same lifecycle on a Markdown document.
func TestNoteLifecycle(t *testing.T) {
	root := t.TempDir()
	files, _ := NewFileHost(root)
	k := launch(t, "note", files)
	ctx := context.Background()
	doc := newDocument(t, k, files, "dossier.md", "markdown")

	mustExecute(t, k, doc.DocumentID, "note.write", "system", map[string]any{"markdown": "# Ada\n\nFirst line.\n"})
	var first, second saved
	if err := k.Call(ctx, "document.save", map[string]any{"documentId": doc.DocumentID}, &first); err != nil {
		t.Fatalf("first save of a new document: %v", err)
	}
	mustExecute(t, k, doc.DocumentID, "note.write", "system", map[string]any{"markdown": "# Ada\n\nFirst line.\n\nSecond line.\n"})
	if err := k.Call(ctx, "document.save", map[string]any{"documentId": doc.DocumentID}, &second); err != nil {
		t.Fatalf("second save of a new document: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "dossier.md")); string(b) != "# Ada\n\nFirst line.\n\nSecond line.\n" {
		t.Fatalf("saved %q", b)
	}
	if err := k.Call(ctx, "document.close", map[string]any{"documentId": doc.DocumentID}, nil); err != nil {
		t.Fatal(err)
	}

	h, _ := files.Grant("dossier.md", RightRead, RightWrite)
	var reopened documentState
	if err := k.Call(ctx, "document.open", map[string]any{"file": h.Handle}, &reopened); err != nil {
		t.Fatal(err)
	}
	read := mustExecute(t, k, reopened.DocumentID, "text.read", "agent", map[string]any{})
	t.Logf("text.read -> %.300s", read)

	path := filepath.Join(root, "dossier.md")
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(path, []byte("# Ada\n\nChanged elsewhere.\n"), 0o644)
	mustExecute(t, k, reopened.DocumentID, "note.write", "agent", map[string]any{"markdown": "# Ada\n\nMine.\n"})
	err := k.Call(ctx, "document.save", map[string]any{"documentId": reopened.DocumentID}, nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeFileConflict {
		t.Fatalf("save over a changed file: got %v, want -32015 file_conflict", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "# Ada\n\nChanged elsewhere.\n" {
		t.Fatalf("the other writer's change was overwritten: %q", b)
	}

	_, err = execute(t, k, reopened.DocumentID, "note.write", "agent", map[string]any{"markdown": 42})
	t.Logf("note.write with a number -> %v (data %s)", err, errorData(err))
}

func rssMiB(pid int) float64 {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return -1
	}
	kib, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return float64(kib) / 1024
}

func timed(t *testing.T, label string, n int, f func()) time.Duration {
	t.Helper()
	start := time.Now()
	for range n {
		f()
	}
	each := time.Since(start) / time.Duration(n)
	t.Logf("%-40s %8.2f ms", label, float64(each.Microseconds())/1000)
	return each
}

func state(t *testing.T, k *Kit, documentID string) documentState {
	t.Helper()
	var list struct{ Documents []documentState }
	if err := k.Call(context.Background(), "document.list", map[string]any{}, &list); err != nil {
		t.Fatal(err)
	}
	for _, d := range list.Documents {
		if d.DocumentID == documentID {
			return d
		}
	}
	t.Fatalf("document %s is not open", documentID)
	return documentState{}
}

// M0 numbers and H5: one long-lived kit on a 10,000-record contacts table.
func TestLongLivedTable(t *testing.T) {
	const rows = 10000
	root := t.TempDir()
	files, _ := NewFileHost(root)
	k := launch(t, "table", files)
	ctx := context.Background()
	t.Logf("kit idle RSS %.0f MiB", rssMiB(k.PID()))
	doc := newDocument(t, k, files, "contacts.ktable", "ktable")
	var created struct {
		Result struct {
			ID int `json:"id"`
		} `json:"result"`
	}
	json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.tables.create", "system", map[string]any{
		"title": "Contacts", "name": "contacts",
		"fields": []map[string]any{{"name": "name", "title": "Name", "type": "text", "primary": true}, {"name": "email", "title": "Email", "type": "text"}, {"name": "score", "title": "Score", "type": "number"}},
	}), &created)
	tableID := created.Result.ID

	var csv strings.Builder
	csv.WriteString("Name,Email,Score\n")
	for i := range rows {
		fmt.Fprintf(&csv, "Person %d,person%d@example.com,%d\n", i, i, i%100)
	}
	timed(t, fmt.Sprintf("table.csv.import (%d rows)", rows), 1, func() {
		mustExecute(t, k, doc.DocumentID, "table.csv.import", "system", map[string]any{"tableId": tableID, "content": csv.String()})
	})
	timed(t, "document.save (new file)", 1, func() {
		if err := k.Call(ctx, "document.save", map[string]any{"documentId": doc.DocumentID}, nil); err != nil {
			t.Fatal(err)
		}
	})
	info, _ := os.Stat(filepath.Join(root, "contacts.ktable"))
	t.Logf("contacts.ktable %.1f MiB on disk", float64(info.Size())/(1<<20))
	k.Call(ctx, "document.close", map[string]any{"documentId": doc.DocumentID}, nil)

	var reopened documentState
	timed(t, "document.open (10k records)", 1, func() {
		h, _ := files.Grant("contacts.ktable", RightRead, RightWrite)
		if err := k.Call(ctx, "document.open", map[string]any{"file": h.Handle}, &reopened); err != nil {
			t.Fatal(err)
		}
	})
	var page struct {
		Result struct {
			Total int `json:"total"`
		} `json:"result"`
	}
	timed(t, "table.records.list (50 at offset 5000)", 20, func() {
		json.Unmarshal(mustExecute(t, k, reopened.DocumentID, "table.records.list", "agent", map[string]any{"tableId": tableID, "limit": 50, "offset": 5000}), &page)
	})
	if page.Result.Total != rows {
		t.Fatalf("total %d, want %d", page.Result.Total, rows)
	}

	// H2: does a host write with origin system enter the person's undo history?
	before := state(t, k, reopened.DocumentID)
	timed(t, "table.records.create (origin system)", 20, func() {
		mustExecute(t, k, reopened.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"name": "New"}})
	})
	afterSystem := state(t, k, reopened.DocumentID)
	t.Logf("canUndo before %v, after 20 writes with origin system %v", before.CanUndo, afterSystem.CanUndo)
	timed(t, "document.save (10k records)", 1, func() {
		if err := k.Call(ctx, "document.save", map[string]any{"documentId": reopened.DocumentID}, nil); err != nil {
			t.Fatal(err)
		}
	})
	t.Logf("kit RSS with one 10k-record table open %.0f MiB", rssMiB(k.PID()))

	// H5: a cancelled request leaves the kit usable.
	cctx, cancel := context.WithTimeout(ctx, time.Millisecond)
	k.Call(cctx, "table.records.list", map[string]any{}, nil) // fails: cancelled
	cancel()
	_, err := execute(t, k, reopened.DocumentID, "table.records.list", "agent", map[string]any{"tableId": tableID, "limit": rows})
	if err != nil {
		t.Fatalf("after a cancelled request: %v", err)
	}
	cctx, cancel = context.WithTimeout(ctx, time.Millisecond)
	err = k.Call(cctx, "commands.execute", map[string]any{"documentId": reopened.DocumentID, "command": "table.records.list", "params": map[string]any{"tableId": tableID, "limit": rows}, "origin": "agent"}, nil)
	cancel()
	t.Logf("records.list of %d records cancelled after 1 ms -> %v", rows, err)
	if err := k.Call(ctx, "kit.ping", map[string]any{}, nil); err != nil {
		t.Fatalf("kit.ping after a cancelled request: %v", err)
	}

	// H5: another writer replaces the file; document.didChangeOnDisk makes the kit reload.
	path := filepath.Join(root, "contacts.ktable")
	saved, _ := os.ReadFile(path)
	mustExecute(t, k, reopened.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"name": "Unsaved"}})
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(path, saved, 0o644)
	if err := k.Notify("document.didChangeOnDisk", map[string]any{"documentId": reopened.DocumentID}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	json.Unmarshal(mustExecute(t, k, reopened.DocumentID, "table.records.list", "agent", map[string]any{"tableId": tableID, "limit": 1}), &page)
	st := state(t, k, reopened.DocumentID)
	t.Logf("after didChangeOnDisk with an unsaved edit: total %d (file has %d), dirty %v", page.Result.Total, rows+20, st.Dirty)

	// H5: the kit crashes; the connection and the process report it.
	syscall.Kill(k.PID(), syscall.SIGKILL)
	select {
	case <-k.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the connection did not end after the kit was killed")
	}
	if err := k.Call(ctx, "kit.ping", map[string]any{}, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("a request to a dead kit: got %v, want ErrClosed", err)
	}
}

// Follow-ups of TestLongLivedTable: memory of a kit that only opens the file, whether the
// person's undo reaches a host write, and what document.didChangeOnDisk does.
func TestTableUndoDiskAndMemory(t *testing.T) {
	root := t.TempDir()
	files, _ := NewFileHost(root)
	var notes []string
	var notesMu sync.Mutex
	ctx := context.Background()
	k, err := Launch(ctx, Options{
		Executable: executable(t, "table"), Client: ClientInfo{Name: "outreachdex-khp-test", Version: "0"}, Files: files,
		Notify: func(method string, params json.RawMessage) {
			notesMu.Lock()
			notes = append(notes, fmt.Sprintf("%s %.200s", method, params))
			notesMu.Unlock()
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
	json.Unmarshal(mustExecute(t, k, doc.DocumentID, "table.tables.create", "system", map[string]any{"title": "Contacts", "name": "contacts", "fields": []map[string]any{{"name": "name", "title": "Name", "type": "text", "primary": true}}}), &created)
	tableID := created.Result.ID
	var csv strings.Builder
	csv.WriteString("Name\n")
	for i := range 10000 {
		fmt.Fprintf(&csv, "Person %d\n", i)
	}
	mustExecute(t, k, doc.DocumentID, "table.csv.import", "system", map[string]any{"tableId": tableID, "content": csv.String()})
	if err := k.Call(ctx, "document.save", map[string]any{"documentId": doc.DocumentID}, nil); err != nil {
		t.Fatal(err)
	}
	k.Call(ctx, "document.close", map[string]any{"documentId": doc.DocumentID}, nil)

	// A fresh kit that only opens the 10k-record file.
	fresh, err := Launch(ctx, Options{
		Executable: executable(t, "table"), Client: ClientInfo{Name: "outreachdex-khp-test", Version: "0"}, Files: files,
		Notify: func(method string, params json.RawMessage) {
			notesMu.Lock()
			notes = append(notes, fmt.Sprintf("%s %.200s", method, params))
			notesMu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Shutdown(ctx)
	h, _ := files.Grant("contacts.ktable", RightRead, RightWrite)
	var opened documentState
	if err := fresh.Call(ctx, "document.open", map[string]any{"file": h.Handle}, &opened); err != nil {
		t.Fatal(err)
	}
	t.Logf("fresh kit RSS after opening the 10k-record file: %.0f MiB", rssMiB(fresh.PID()))

	total := func() int {
		var page struct {
			Result struct {
				Total int `json:"total"`
			} `json:"result"`
		}
		json.Unmarshal(mustExecute(t, fresh, opened.DocumentID, "table.records.list", "agent", map[string]any{"tableId": tableID, "limit": 1}), &page)
		return page.Result.Total
	}

	// Undo: a host write with origin system, then the person's undo.
	mustExecute(t, fresh, opened.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"name": "From mail sync"}})
	_, err = execute(t, fresh, opened.DocumentID, "edit.undo", "user", map[string]any{"scope": "person"})
	t.Logf("origin system write, then edit.undo by the person: err %v, total %d (10001 = the host write survived)", err, total())
	// The same with the table's own asOrigin.
	mustExecute(t, fresh, opened.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"name": "From mail sync 2"}, "asOrigin": "system:emailsync"})
	before := total()
	_, err = execute(t, fresh, opened.DocumentID, "edit.undo", "user", map[string]any{"scope": "person"})
	t.Logf("asOrigin system:emailsync write, then edit.undo by the person: err %v, total %d -> %d", err, before, total())

	// didChangeOnDisk without unsaved edits: the kit should reload.
	if err := fresh.Call(ctx, "document.save", map[string]any{"documentId": opened.DocumentID}, nil); err != nil {
		t.Logf("save before the disk test: %v", err)
	}
	path := filepath.Join(root, "contacts.ktable")
	onDisk := total()
	other := launch(t, "table", files)
	h2, _ := files.Grant("contacts.ktable", RightRead, RightWrite)
	var od documentState
	other.Call(ctx, "document.open", map[string]any{"file": h2.Handle}, &od)
	mustExecute(t, other, od.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"name": "Written by another process"}})
	if err := other.Call(ctx, "document.save", map[string]any{"documentId": od.DocumentID}, nil); err != nil {
		t.Fatal(err)
	}
	_ = path
	notesMu.Lock()
	notes = nil
	notesMu.Unlock()
	fresh.Notify("document.didChangeOnDisk", map[string]any{"documentId": opened.DocumentID})
	time.Sleep(500 * time.Millisecond)
	t.Logf("didChangeOnDisk, clean document: total %d before, %d after (file has %d)", onDisk, total(), onDisk+1)

	// didChangeOnDisk with an unsaved edit.
	mustExecute(t, other, od.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"name": "Second outside write"}})
	other.Call(ctx, "document.save", map[string]any{"documentId": od.DocumentID}, nil)
	mustExecute(t, fresh, opened.DocumentID, "table.records.create", "system", map[string]any{"tableId": tableID, "values": map[string]any{"name": "Unsaved here"}})
	fresh.Notify("document.didChangeOnDisk", map[string]any{"documentId": opened.DocumentID})
	time.Sleep(500 * time.Millisecond)
	st := state(t, fresh, opened.DocumentID)
	t.Logf("didChangeOnDisk, dirty document: total %d, dirty %v", total(), st.Dirty)
	notesMu.Lock()
	t.Logf("notifications to the host connection during the disk tests: %q", notes)
	notesMu.Unlock()
}
