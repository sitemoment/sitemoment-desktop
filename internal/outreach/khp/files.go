// SPDX-License-Identifier: AGPL-3.0-or-later

package khp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Rights a handle carries (KitFiles 1.1 FA2).
const (
	RightRead   = "read"
	RightCreate = "create"
	RightWrite  = "write"
)

// MaxChunk is the largest base64-decoded chunk of files.read and files.write (section 2).
const MaxChunk = 8 << 20

// FileHost is the host side of KitFiles 1.1 over the Kit Host Protocol (FA12): it mints file
// handles for files under Root and serves files.* to one kit connection. The kit never sees a
// path, only handles and display names.
type FileHost struct {
	Root string
	// VersionOf answers a file's version stamp (FA3), nil when it doesn't exist. Nil uses
	// Version. A host whose editors also write the files passes the same function they use.
	VersionOf func(path string) (*string, error)

	mu      sync.Mutex
	handles map[string]*grant
}

type grant struct {
	path      string // absolute, under Root
	rights    map[string]bool
	committed bool
	staging   *os.File
	staged    int64
}

// Stat is a file stat (FA3).
type Stat struct {
	Handle  string   `json:"handle"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Size    *int64   `json:"size,omitempty"`
	Mime    string   `json:"mime,omitempty"`
	Version *string  `json:"version"`
	Rights  []string `json:"rights"`
}

func NewFileHost(root string) (*FileHost, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return &FileHost{Root: abs, handles: map[string]*grant{}}, nil
}

// Grant mints a handle on rel (a slash-separated path inside Root) with rights. A create
// grant names a file that must not exist yet (H5).
func (h *FileHost) Grant(rel string, rights ...string) (Stat, error) {
	path, err := h.inside(rel)
	if err != nil {
		return Stat{}, err
	}
	g := &grant{path: path, rights: map[string]bool{}}
	for _, r := range rights {
		g.rights[r] = true
	}
	if g.rights[RightCreate] {
		if _, err := os.Lstat(path); err == nil {
			return Stat{}, fmt.Errorf("khp: %s exists; a create grant never replaces a file", rel)
		}
		if info, err := os.Stat(filepath.Dir(path)); err != nil || !info.IsDir() {
			return Stat{}, fmt.Errorf("khp: the folder of %s doesn't exist", rel)
		}
	}
	id, err := newHandle()
	if err != nil {
		return Stat{}, err
	}
	h.mu.Lock()
	h.handles[id] = g
	h.mu.Unlock()
	return h.stat(id, g)
}

func (h *FileHost) version(path string) (*string, error) {
	if h.VersionOf != nil {
		return h.VersionOf(path)
	}
	return Version(path)
}

// Version is a version stamp from a file's modification time and size, or nil when it does
// not exist.
func Version(path string) (*string, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := fmt.Sprintf("%d-%d", info.ModTime().UnixNano(), info.Size())
	return &v, nil
}

func newHandle() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "fh_" + hex.EncodeToString(b), nil
}

func (h *FileHost) inside(rel string) (string, error) {
	if filepath.IsAbs(rel) || strings.Contains(rel, `\`) {
		return "", fmt.Errorf("khp: %q is not a workspace path", rel)
	}
	path := filepath.Join(h.Root, filepath.FromSlash(rel))
	if path != h.Root && !strings.HasPrefix(path, h.Root+string(filepath.Separator)) {
		return "", fmt.Errorf("khp: %q is outside the workspace", rel)
	}
	if real, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		if real != h.Root && !strings.HasPrefix(real, h.Root+string(filepath.Separator)) {
			return "", fmt.Errorf("khp: %q leads outside the workspace", rel)
		}
	}
	return path, nil
}

func (h *FileHost) stat(id string, g *grant) (Stat, error) {
	s := Stat{Handle: id, Name: filepath.Base(g.path), Kind: "file", Mime: mime.TypeByExtension(filepath.Ext(g.path))}
	for _, r := range []string{RightRead, RightCreate, RightWrite} {
		if g.rights[r] {
			s.Rights = append(s.Rights, r)
		}
	}
	if g.rights[RightCreate] && !g.committed {
		return s, nil
	}
	info, err := os.Stat(g.path)
	if err != nil {
		return Stat{}, HostError(CodeIOError, "io_error", "the file can't be read")
	}
	if info.IsDir() {
		s.Kind = "folder"
	} else {
		size := info.Size()
		s.Size = &size
	}
	s.Version, _ = h.version(g.path)
	return s, nil
}

func (h *FileHost) lookup(id string, right string) (*grant, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.handles[id]
	if g == nil || (right != "" && !g.rights[right]) {
		return nil, HostError(CodeFileNotGranted, "file_not_granted", "the handle is unknown, expired, or lacks the right")
	}
	return g, nil
}

// Release drops every handle and its staging file, for a connection that ended (FA4).
func (h *FileHost) Release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, g := range h.handles {
		g.discard()
		delete(h.handles, id)
	}
}

func (g *grant) discard() {
	if g.staging != nil {
		g.staging.Close()
		os.Remove(g.staging.Name())
		g.staging, g.staged = nil, 0
	}
}

// Serve answers the kit's files.* requests (section 5.1).
func (h *FileHost) Serve(_ context.Context, method string, raw json.RawMessage) (any, error) {
	var p struct {
		Handle        string   `json:"handle"`
		Handles       []string `json:"handles"`
		Offset        int64    `json:"offset"`
		Length        *int64   `json:"length"`
		Data          string   `json:"data"`
		Final         bool     `json:"final"`
		Expected      *string  `json:"expected"`
		SuggestedName string   `json:"suggestedName"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &Error{Code: -32602, Message: "invalid params"}
		}
	}
	switch method {
	case "files.stat":
		g, err := h.lookup(p.Handle, "")
		if err != nil {
			return nil, err
		}
		return h.stat(p.Handle, g)
	case "files.read":
		g, err := h.lookup(p.Handle, RightRead)
		if err != nil {
			return nil, err
		}
		return h.read(g, p.Offset, p.Length)
	case "files.write":
		g, err := h.lookup(p.Handle, "")
		if err != nil {
			return nil, err
		}
		return h.write(g, p.Data, p.Offset, p.Final, p.Expected)
	case "files.release":
		h.mu.Lock()
		for _, id := range p.Handles {
			if g := h.handles[id]; g != nil {
				g.discard()
				delete(h.handles, id)
			}
		}
		h.mu.Unlock()
		return map[string]any{}, nil
	}
	return nil, &Error{Code: -32601, Message: "method not found: " + method}
}

func (h *FileHost) read(g *grant, offset int64, length *int64) (any, error) {
	f, err := os.Open(g.path)
	if err != nil {
		return nil, HostError(CodeIOError, "io_error", "the file can't be read")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, HostError(CodeIOError, "io_error", "the file can't be read")
	}
	n := info.Size() - offset
	if length != nil && *length < n {
		n = *length
	}
	n = max(0, min(n, MaxChunk))
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, offset); err != nil && n > 0 {
		return nil, HostError(CodeIOError, "io_error", "the file can't be read")
	}
	version, _ := h.version(g.path)
	return map[string]any{"data": base64.StdEncoding.EncodeToString(buf), "version": version, "size": info.Size()}, nil
}

func (h *FileHost) write(g *grant, data string, offset int64, final bool, expected *string) (any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A handle on a new file commits it once (create); a handle that also has write, as a new
	// document's does (section 5), replaces it at the expected version from then on.
	creating := g.rights[RightCreate] && !g.committed
	if !creating && !g.rights[RightWrite] {
		if g.rights[RightCreate] {
			return nil, HostError(CodeAlreadyCommit, "file_already_committed", "a create handle commits once")
		}
		return nil, HostError(CodeFileNotGranted, "file_not_granted", "the handle has no write right")
	}
	bytes, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(bytes) > MaxChunk {
		return nil, &Error{Code: -32602, Message: "data must be base64 of at most 8 MiB"}
	}
	if offset != g.staged {
		return nil, &Error{Code: -32602, Message: fmt.Sprintf("offset %d, %d bytes staged", offset, g.staged)}
	}
	if g.staging == nil {
		f, err := os.CreateTemp(filepath.Dir(g.path), ".khp-staging-*")
		if err != nil {
			return nil, HostError(CodeIOError, "io_error", "the file can't be written")
		}
		g.staging = f
	}
	if _, err := g.staging.Write(bytes); err != nil {
		g.discard()
		return nil, HostError(CodeIOError, "io_error", "the file can't be written")
	}
	g.staged += int64(len(bytes))
	if !final {
		return map[string]any{}, nil
	}
	// FA9: commit atomically, a write handle only while the file is still at `expected`.
	if !creating {
		current, _ := h.version(g.path)
		if expected == nil || current == nil || *expected != *current {
			g.discard()
			return nil, HostError(CodeFileConflict, "file_conflict", "the file changed since it was read")
		}
	}
	if creating {
		if _, err := os.Lstat(g.path); err == nil {
			g.discard()
			return nil, HostError(CodeFileNotAllowed, "file_not_allowed", "a create handle never replaces a file")
		}
	}
	name := g.staging.Name()
	if err := g.staging.Sync(); err != nil {
		g.discard()
		return nil, HostError(CodeIOError, "io_error", "the file can't be written")
	}
	g.staging.Close()
	g.staging, g.staged = nil, 0
	if err := os.Rename(name, g.path); err != nil {
		os.Remove(name)
		return nil, HostError(CodeIOError, "io_error", "the file can't be written")
	}
	if creating {
		g.committed = true
	}
	version, _ := h.version(g.path)
	return map[string]any{"version": version}, nil
}
