// SPDX-License-Identifier: AGPL-3.0-or-later

package khp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A fake kit on the other end of a pipe: it answers requests and, like a version 2 kit, calls
// files.* on its host over the same connection.
func pipe(t *testing.T, kit Handler, host Handler) (hostConn, kitConn *Conn) {
	t.Helper()
	a, b := net.Pipe()
	hostConn = NewConn(a, host, nil)
	kitConn = NewConn(b, kit, nil)
	t.Cleanup(func() { hostConn.Close(); kitConn.Close() })
	return
}

func TestCallAndError(t *testing.T) {
	host, _ := pipe(t, func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "kit.ping" {
			return map[string]any{}, nil
		}
		return nil, HostError(-32020, "command_not_found", "no such command")
	}, nil)
	ctx := context.Background()
	if err := host.Call(ctx, "kit.ping", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	err := host.Call(ctx, "commands.execute", map[string]any{}, nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != -32020 || e.Reason() != "command_not_found" {
		t.Fatalf("got %v, want -32020 command_not_found", err)
	}
}

func TestCancelSendsCancelRequest(t *testing.T) {
	cancelled := make(chan json.RawMessage, 1)
	a, b := net.Pipe()
	host := NewConn(a, nil, nil)
	kit := NewConn(b, func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
		time.Sleep(time.Second)
		return nil, nil
	}, func(method string, params json.RawMessage) {
		if method == "$/cancelRequest" {
			cancelled <- params
		}
	})
	defer host.Close()
	defer kit.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := host.Call(ctx, "document.open", map[string]any{}, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want deadline exceeded", err)
	}
	select {
	case p := <-cancelled:
		if string(p) != `{"id":1}` {
			t.Fatalf("$/cancelRequest params %s", p)
		}
	case <-time.After(time.Second):
		t.Fatal("no $/cancelRequest")
	}
}

func TestFileHostReadWriteCommit(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "contacts.ktable"), []byte("old"), 0o644)
	files, _ := NewFileHost(root)
	doc, err := files.Grant("contacts.ktable", RightRead, RightWrite)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Name != "contacts.ktable" || doc.Version == nil {
		t.Fatalf("stat %+v", doc)
	}
	_, kit := pipe(t, nil, files.Serve)
	ctx := context.Background()

	var read struct {
		Data    string `json:"data"`
		Version string `json:"version"`
		Size    int64  `json:"size"`
	}
	if err := kit.Call(ctx, "files.read", map[string]any{"handle": doc.Handle}, &read); err != nil {
		t.Fatal(err)
	}
	if b, _ := base64.StdEncoding.DecodeString(read.Data); string(b) != "old" || read.Size != 3 {
		t.Fatalf("read %+v", read)
	}
	// FA9: staged chunks, then an atomic commit at the expected version.
	chunk := func(s string, offset int, final bool) map[string]any {
		return map[string]any{"handle": doc.Handle, "data": base64.StdEncoding.EncodeToString([]byte(s)), "offset": offset, "final": final, "expected": read.Version}
	}
	if err := kit.Call(ctx, "files.write", chunk("ne", 0, false), nil); err != nil {
		t.Fatal(err)
	}
	if err := kit.Call(ctx, "files.write", chunk("x", 5, false), nil); err == nil {
		t.Fatal("a chunk at the wrong offset was accepted")
	}
	var committed struct{ Version string }
	if err := kit.Call(ctx, "files.write", chunk("w", 2, true), &committed); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "contacts.ktable")); string(b) != "new" || committed.Version == "" {
		t.Fatalf("committed %q at %q", b, committed.Version)
	}
	// A commit at a stale version is a conflict, and the file stays as it was.
	err = kit.Call(ctx, "files.write", chunk("stale", 0, true), nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeFileConflict {
		t.Fatalf("got %v, want file_conflict", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "contacts.ktable")); string(b) != "new" {
		t.Fatalf("a conflicting commit changed the file to %q", b)
	}
}

func TestFileHostCreateAndGrants(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "existing.md"), []byte("x"), 0o644)
	files, _ := NewFileHost(root)
	if _, err := files.Grant("existing.md", RightCreate); err == nil {
		t.Fatal("a create grant on an existing file was minted (H5)")
	}
	for _, rel := range []string{"../outside.md", "/etc/passwd"} {
		if _, err := files.Grant(rel, RightRead); err == nil {
			t.Fatalf("granted %q outside the workspace", rel)
		}
	}
	created, err := files.Grant("lists/new.ktable", RightCreate)
	if err == nil {
		t.Fatal("granted a file in a folder that does not exist")
	}
	os.Mkdir(filepath.Join(root, "lists"), 0o755)
	if created, err = files.Grant("lists/new.ktable", RightCreate); err != nil {
		t.Fatal(err)
	}
	if created.Version != nil {
		t.Fatalf("an uncommitted create handle has version %q", *created.Version)
	}
	_, kit := pipe(t, nil, files.Serve)
	ctx := context.Background()
	write := map[string]any{"handle": created.Handle, "data": base64.StdEncoding.EncodeToString([]byte("t")), "offset": 0, "final": true}
	if err := kit.Call(ctx, "files.write", write, nil); err != nil {
		t.Fatal(err)
	}
	var e *Error
	if err := kit.Call(ctx, "files.write", write, nil); !errors.As(err, &e) || e.Code != CodeAlreadyCommit {
		t.Fatalf("second commit: got %v, want file_already_committed", err)
	}
	if err := kit.Call(ctx, "files.read", map[string]any{"handle": "fh_unknown"}, nil); !errors.As(err, &e) || e.Code != CodeFileNotGranted {
		t.Fatalf("unknown handle: got %v, want file_not_granted", err)
	}
	if err := kit.Call(ctx, "files.read", map[string]any{"handle": created.Handle}, nil); !errors.As(err, &e) || e.Code != CodeFileNotGranted {
		t.Fatalf("read without the read right: got %v, want file_not_granted", err)
	}
}
