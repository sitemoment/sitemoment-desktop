// SPDX-License-Identifier: AGPL-3.0-or-later

// Package service is OutreachDex's business layer over one workspace.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
)

// Docs routes host commands on a document: to the person's editor when the document is open
// in one (the change shows at once and there is one copy of the document), else to the
// workspace's headless kit.
type Docs struct {
	Pool *kitpool.Pool
	// Emit sends an event to the page.
	Emit func(event string, data any)

	mu      sync.Mutex
	open    map[string]string // path -> editor session
	pending map[string]pending
}

type pending struct {
	session string
	reply   chan reply
}

type reply struct {
	result json.RawMessage
	err    error
}

// EditorTimeout bounds a request to an open editor.
const EditorTimeout = 60 * time.Second

func NewDocs(pool *kitpool.Pool, emit func(string, any)) *Docs {
	return &Docs{Pool: pool, Emit: emit, open: map[string]string{}, pending: map[string]pending{}}
}

// Register records that session's editor opened path. The headless kit forgets the file, so the
// editor's copy is the only one.
func (d *Docs) Register(path, session string) error {
	d.mu.Lock()
	if _, taken := d.open[path]; taken {
		d.mu.Unlock()
		return errors.New("The document is already open in an editor.")
	}
	d.open[path] = session
	d.mu.Unlock()
	d.Pool.Forget(path)
	return nil
}

// Unregister records that session's editor closed path, and fails its unanswered requests.
func (d *Docs) Unregister(path, session string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.open[path] == session {
		delete(d.open, path)
	}
	for id, p := range d.pending {
		if p.session == session {
			p.reply <- reply{err: errors.New("The editor was closed. Try again.")}
			delete(d.pending, id)
		}
	}
}

// CloseAll forgets every editor and fails their unanswered requests. The page calls it when it
// loads: a reload ends its editors without their cleanup, and none is open in a new page yet.
func (d *Docs) CloseAll() {
	d.mu.Lock()
	defer d.mu.Unlock()
	clear(d.open)
	for id, p := range d.pending {
		p.reply <- reply{err: errors.New("The editor was closed. Try again.")}
		delete(d.pending, id)
	}
}

// InEditor reports whether path is open in an editor.
func (d *Docs) InEditor(path string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.open[path]
	return ok
}

// Reply is an editor's answer to a document-request.
func (d *Docs) Reply(id, session string, result json.RawMessage, message string) error {
	d.mu.Lock()
	p, ok := d.pending[id]
	if ok && p.session == session {
		delete(d.pending, id)
	}
	d.mu.Unlock()
	if !ok || p.session != session {
		return errors.New("No such request.")
	}
	if message != "" {
		p.reply <- reply{err: errors.New(message)}
	} else {
		p.reply <- reply{result: result}
	}
	return nil
}

// Run executes steps on path where the document is (see Docs). origin is "agent" or
// "system:<feature>".
func (d *Docs) Run(ctx context.Context, path string, steps []kitpool.Step, origin string) ([]json.RawMessage, error) {
	d.mu.Lock()
	session, inEditor := d.open[path]
	d.mu.Unlock()
	if !inEditor {
		return d.Pool.Run(ctx, path, steps, origin)
	}
	// The editor runs a host feature's write as the page's own change (commands.run with origin
	// system and the feature as originLabel), as the headless kit does: no undo step, and the
	// editor says the app made it.
	request := map[string]any{"session": session, "path": path, "steps": steps, "origin": origin}
	if f, ok := strings.CutPrefix(origin, "system:"); ok {
		request["origin"], request["originLabel"] = "system", f
	}
	id := uuid.NewString()
	ch := make(chan reply, 1)
	d.mu.Lock()
	d.pending[id] = pending{session: session, reply: ch}
	d.mu.Unlock()
	request["id"] = id
	d.Emit("document-request", request)
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		var results []json.RawMessage
		if err := json.Unmarshal(r.result, &results); err != nil || len(results) != len(steps) {
			return nil, fmt.Errorf("the editor answered %d results for %d commands", len(results), len(steps))
		}
		return results, nil
	case <-time.After(EditorTimeout):
		d.forget(id)
		return nil, errors.New("The editor isn't responding. The file was kept; reopen the document and try again.")
	case <-ctx.Done():
		d.forget(id)
		return nil, ctx.Err()
	}
}

// forget drops a request nobody waits for any more.
func (d *Docs) forget(id string) {
	d.mu.Lock()
	delete(d.pending, id)
	d.mu.Unlock()
}

// Execute runs one command and answers its result.
func (d *Docs) Execute(ctx context.Context, path, command string, params map[string]any, origin string) (json.RawMessage, error) {
	results, err := d.Run(ctx, path, []kitpool.Step{{Command: command, Params: params}}, origin)
	if err != nil {
		return nil, err
	}
	return results[0], nil
}
