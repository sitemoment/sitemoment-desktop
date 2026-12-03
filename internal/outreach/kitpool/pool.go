// SPDX-License-Identifier: AGPL-3.0-or-later

// Package kitpool keeps one long-lived headless kit per kind for a workspace, with its
// documents open, and runs host commands on them (Kit Host Protocol 2 through internal/khp).
package kitpool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/khp"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/version"
)

// IdleTimeout is how long a kit without requests keeps running.
const IdleTimeout = 10 * time.Minute

// MaxOpen is how many documents a kit keeps open; the least recently used is closed for another.
const MaxOpen = 64

// Generous bounds on one request to a kit, well above khp.RequestTimeout: a kit that doesn't
// answer within them is stopped, and the next request starts a new one. Saving writes the whole
// file through files.write, so it gets longer.
var (
	CallTimeout = 4 * khp.RequestTimeout
	SaveTimeout = 10 * khp.RequestTimeout
)

// Step is one kit command.
type Step struct {
	Command string         `json:"command"`
	Params  map[string]any `json:"params"`
}

// Pool owns the kits of one workspace.
type Pool struct {
	Root    string
	Bundle  string // a Kition SDK bundle folder: bin/<platform>/kition-<kit>
	Version func(path string) (*string, error)
	Stderr  io.Writer
	// Changed is told about every document a run saved.
	Changed func(rel string)

	mu    sync.Mutex
	kits  map[string]*kit
	locks map[string]*sync.Mutex
	stop  chan struct{}
}

type kit struct {
	*khp.Kit
	name  string
	files *khp.FileHost
	docs  map[string]*document
	used  time.Time
	uses  int64 // a counter for the documents' last use
}

type document struct {
	id      string
	version string // the file version the kit last read or saved
	used    int64
}

func New(root, bundle string, version func(string) (*string, error)) *Pool {
	p := &Pool{Root: root, Bundle: bundle, Version: version, kits: map[string]*kit{}, locks: map[string]*sync.Mutex{}, stop: make(chan struct{})}
	go p.reap()
	return p
}

// Kind is the kit that opens rel, by extension.
func Kind(rel string) (string, error) {
	switch filepath.Ext(rel) {
	case ".ktable":
		return "table", nil
	case ".md":
		return "note", nil
	}
	return "", fmt.Errorf("no kit opens %s", rel)
}

// Executable is the bundle's headless executable of a kit.
func Executable(bundle, name string) string {
	arch := map[string]string{"arm64": "arm64", "amd64": "x64"}[runtime.GOARCH]
	return filepath.Join(bundle, "bin", runtime.GOOS+"-"+arch, "kition-"+name)
}

func (p *Pool) lock(name string) *sync.Mutex {
	p.mu.Lock()
	defer p.mu.Unlock()
	l := p.locks[name]
	if l == nil {
		l = &sync.Mutex{}
		p.locks[name] = l
	}
	return l
}

// kit answers the running kit of a kind, starting it when needed. The caller holds the kind's
// lock, which serializes the launch; p.mu is held only around the map, so a launch never blocks
// the other kind, reap or Forget.
func (p *Pool) kit(ctx context.Context, name string) (*kit, error) {
	p.mu.Lock()
	if k := p.kits[name]; k != nil {
		select {
		case <-k.Done():
			delete(p.kits, name) // crashed or closed: start a new one
			p.mu.Unlock()
			release(k)
		default:
			k.used = time.Now()
			p.mu.Unlock()
			return k, nil
		}
	} else {
		p.mu.Unlock()
	}
	// Only the executable shipped with the kit's package, at its version (H11).
	if err := Verify(p.Bundle, name); err != nil {
		return nil, err
	}
	manifest, err := ReadManifest(p.Bundle, name)
	if err != nil {
		return nil, err
	}
	files, err := khp.NewFileHost(p.Root)
	if err != nil {
		return nil, err
	}
	files.VersionOf = p.Version
	launched, err := khp.Launch(ctx, khp.Options{
		Executable: Executable(p.Bundle, name),
		KitVersion: manifest.Version,
		Client:     khp.ClientInfo{Name: "OutreachDex", Version: version.App},
		Files:      files,
		Stderr:     p.Stderr,
	})
	if err != nil {
		files.Release()
		return nil, err
	}
	k := &kit{Kit: launched, name: name, files: files, docs: map[string]*document{}, used: time.Now()}
	p.mu.Lock()
	select {
	case <-p.stop:
		// Closed while the kit started.
		p.mu.Unlock()
		release(k)
		return nil, fmt.Errorf("the workspace's %s kit is closed", name)
	default:
	}
	p.kits[name] = k
	p.mu.Unlock()
	return k, nil
}

// release stops a kit that is no longer in the pool and frees its files' handles and staging
// files.
func release(k *kit) {
	k.Shutdown(context.Background())
	k.files.Release()
}

// call is one request to k, bounded by timeout. A kit that doesn't answer in time is stopped and
// dropped, so the next request starts a new one instead of waiting behind it.
func (p *Pool) call(ctx context.Context, k *kit, timeout time.Duration, method string, params, out any) error {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := k.Call(cctx, method, params, out)
	if err != nil && ctx.Err() == nil && errors.Is(cctx.Err(), context.DeadlineExceeded) {
		p.drop(k)
		return fmt.Errorf("the %s kit didn't answer %s within %s and was restarted", k.name, method, timeout)
	}
	return err
}

// drop takes k out of the pool and stops it.
func (p *Pool) drop(k *kit) {
	p.mu.Lock()
	if p.kits[k.name] == k {
		delete(p.kits, k.name)
	}
	p.mu.Unlock()
	release(k)
}

func (p *Pool) version(rel string) (string, error) {
	v, err := p.Version(filepath.Join(p.Root, filepath.FromSlash(rel)))
	if err != nil {
		return "", err
	}
	if v == nil {
		return "", nil
	}
	return *v, nil
}

// open answers rel's document, opening it (or reopening it after another writer changed the
// file) as needed. create opens a new document on a file that doesn't exist yet.
func (p *Pool) open(ctx context.Context, k *kit, rel, create string) (*document, error) {
	current, err := p.version(rel)
	if err != nil {
		return nil, err
	}
	k.uses++
	if d := k.docs[rel]; d != nil {
		if d.version == current {
			d.used = k.uses
			return d, nil
		}
		// Changed on disk since the kit read it. The pool saves after every run, so the open
		// document holds nothing the file lacks: drop it and read the new file.
		p.discard(k, rel, d)
	}
	params := map[string]any{}
	if create != "" {
		if current != "" {
			return nil, fmt.Errorf("%s already exists", rel)
		}
		h, err := k.files.Grant(rel, khp.RightRead, khp.RightCreate, khp.RightWrite)
		if err != nil {
			return nil, err
		}
		params["file"], params["create"] = h.Handle, map[string]any{"format": create}
	} else {
		h, err := k.files.Grant(rel, khp.RightRead, khp.RightWrite)
		if err != nil {
			return nil, err
		}
		params["file"] = h.Handle
	}
	// Room for one more: the least recently used document closes (each is saved after its run).
	for len(k.docs) >= MaxOpen {
		var oldest string
		for path, d := range k.docs {
			if oldest == "" || d.used < k.docs[oldest].used {
				oldest = path
			}
		}
		p.discard(k, oldest, k.docs[oldest])
	}
	var state struct {
		DocumentID string `json:"documentId"`
	}
	if err := p.call(ctx, k, CallTimeout, "document.open", params, &state); err != nil {
		return nil, err
	}
	d := &document{id: state.DocumentID, version: current, used: k.uses}
	k.docs[rel] = d
	return d, nil
}

// Run executes steps on rel and saves it when they changed it. origin is "agent", "user", or
// "system:<feature>": host features write with origin system and the feature as originLabel,
// which keeps them out of every undo history (kit-protocol.md section 6).
// When a step fails, the document's unsaved changes are dropped.
func (p *Pool) Run(ctx context.Context, rel string, steps []Step, origin string) ([]json.RawMessage, error) {
	return p.run(ctx, rel, "", steps, origin)
}

// Create makes rel a new document of format, runs steps on it, and saves it.
func (p *Pool) Create(ctx context.Context, rel, format string, steps []Step, origin string) ([]json.RawMessage, error) {
	return p.run(ctx, rel, format, steps, origin)
}

func (p *Pool) run(ctx context.Context, rel, create string, steps []Step, origin string) ([]json.RawMessage, error) {
	name, err := Kind(rel)
	if err != nil {
		return nil, err
	}
	// One kit serves its documents one request at a time: runs on one kit are serialized.
	l := p.lock(name)
	l.Lock()
	defer l.Unlock()
	k, err := p.kit(ctx, name)
	if err != nil {
		return nil, err
	}
	d, err := p.open(ctx, k, rel, create)
	if err != nil {
		return nil, err
	}
	request := map[string]any{"documentId": d.id, "origin": origin}
	if f, ok := strings.CutPrefix(origin, "system:"); ok {
		request["origin"], request["originLabel"] = "system", f
	}
	results := make([]json.RawMessage, 0, len(steps))
	changed := create != ""
	for _, s := range steps {
		params := s.Params
		if params == nil {
			params = map[string]any{}
		}
		request["command"], request["params"] = s.Command, params
		var out struct {
			Changed bool            `json:"changed"`
			Result  json.RawMessage `json:"result"`
		}
		if err := p.call(ctx, k, CallTimeout, "commands.execute", request, &out); err != nil {
			p.discard(k, rel, d)
			return nil, fmt.Errorf("%s: %w", s.Command, err)
		}
		changed = changed || out.Changed
		results = append(results, out.Result)
	}
	if changed {
		var saved struct {
			Version string `json:"version"`
		}
		if err := p.call(ctx, k, SaveTimeout, "document.save", map[string]any{"documentId": d.id}, &saved); err != nil {
			p.discard(k, rel, d)
			return nil, err
		}
		d.version = saved.Version
		if p.Changed != nil {
			p.Changed(rel)
		}
	}
	return results, nil
}

// discard closes rel's document without saving. A kit that was stopped has nothing to close.
func (p *Pool) discard(k *kit, rel string, d *document) {
	delete(k.docs, rel)
	select {
	case <-k.Done():
		return
	default:
	}
	ctx, cancel := context.WithTimeout(context.Background(), khp.RequestTimeout)
	defer cancel()
	k.Call(ctx, "document.close", map[string]any{"documentId": d.id, "discardChanges": true}, nil)
}

// Forget closes rel in its kit, if open, without saving: an editor now owns the file.
func (p *Pool) Forget(rel string) {
	name, err := Kind(rel)
	if err != nil {
		return
	}
	l := p.lock(name)
	l.Lock()
	defer l.Unlock()
	p.mu.Lock()
	k := p.kits[name]
	p.mu.Unlock()
	if k != nil && k.docs[rel] != nil {
		p.discard(k, rel, k.docs[rel])
	}
}

func (p *Pool) reap() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-t.C:
		}
		p.mu.Lock()
		var names []string
		for name, k := range p.kits {
			if time.Since(k.used) > IdleTimeout {
				names = append(names, name)
			}
		}
		p.mu.Unlock()
		for _, name := range names {
			// A kit busy with a request isn't idle; it is looked at again next minute.
			l := p.lock(name)
			if !l.TryLock() {
				continue
			}
			p.mu.Lock()
			k := p.kits[name]
			idle := k != nil && time.Since(k.used) > IdleTimeout
			if idle {
				delete(p.kits, name)
			}
			p.mu.Unlock()
			if idle {
				release(k)
			}
			l.Unlock()
		}
	}
}

// Close shuts every kit down.
func (p *Pool) Close() {
	p.mu.Lock()
	select {
	case <-p.stop:
		p.mu.Unlock()
		return
	default:
		close(p.stop)
	}
	kits := p.kits
	p.kits = map[string]*kit{}
	p.mu.Unlock()
	for _, k := range kits {
		release(k)
	}
}

// Commands are the commands rel's kit offers for it (commands.list), with their descriptions and
// schemas.
func (p *Pool) Commands(ctx context.Context, rel string) ([]map[string]any, error) {
	var list struct {
		Commands []map[string]any `json:"commands"`
	}
	err := p.method(ctx, rel, "commands.list", &list)
	return list.Commands, err
}

// Method calls a document method of rel's kit (document.check, model.describe, …) on the saved
// file and answers its result.
func (p *Pool) Method(ctx context.Context, rel, method string) (any, error) {
	var out any
	err := p.method(ctx, rel, method, &out)
	return out, err
}

func (p *Pool) method(ctx context.Context, rel, method string, out any) error {
	name, err := Kind(rel)
	if err != nil {
		return err
	}
	l := p.lock(name)
	l.Lock()
	defer l.Unlock()
	k, err := p.kit(ctx, name)
	if err != nil {
		return err
	}
	d, err := p.open(ctx, k, rel, "")
	if err != nil {
		return err
	}
	return p.call(ctx, k, CallTimeout, method, map[string]any{"documentId": d.id}, out)
}
