// SPDX-License-Identifier: AGPL-3.0-or-later

// Package app is the desktop process: open workspaces, the app's settings, and the actions the
// page calls.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/service"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/store"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
)

// App owns the open workspaces of one desktop process.
type App struct {
	Data   string // the app's data folder
	Bundle string // the Kition SDK bundle
	DB     *store.DB
	// Emit sends an event to the page.
	Emit   func(event string, data any)
	Stderr io.Writer
	// Secrets keeps mail passwords: the Keychain in the app, a file in the data folder otherwise.
	Secrets secret.Store
	// Fetcher reads mailboxes; tests replace it.
	Fetcher mail.Fetcher
	// Executable is this program, which the Agent's CLI runs as its MCP server.
	Executable string
	// Sites reads SiteMoment's sites as sources (service.Service.Sites); nil without them.
	Sites func(base string) (gcsp.Reader, error)
	// Managed is 外联's global/legacy workspace, in SiteMoment's data folder; OpenDefault opens it.
	// SitesRoot, when set, holds per-domain isolated outreach workspaces at <SitesRoot>/<host>/outreach.
	// MailRoot, when set, shares global SMTP accounts across all per-domain outreach workspaces.
	// ManagedBlocked, when set, says why it can't open yet (a workspace still to move in).
	Managed        string
	SitesRoot      string
	MailRoot       string
	ManagedBlocked error
	// Opened runs (in the background) when a workspace has opened: SiteMoment syncs its sites'
	// users into it.
	Opened func(root string)

	terminals Terminals
	bridge    *mcpBridge

	mu         sync.Mutex
	workspaces map[string]*Workspace
	context    map[string]map[string]any

	// The app's life: Close cancels ctx, then waits for the work begin admitted (scheduled syncs,
	// bridge requests, the page's calls) before it closes the kits and the database.
	ctx     context.Context
	cancel  context.CancelFunc
	life    sync.Mutex
	closing bool
	work    sync.WaitGroup
}

// closeWait bounds how long Close waits for work in flight once it was cancelled.
const closeWait = 15 * time.Second

// begin admits work Close must wait for, with a context that also ends when the app closes. It
// answers false once the app is closing; done must be called when the work ends.
func (a *App) begin(ctx context.Context) (context.Context, func(), bool) {
	a.life.Lock()
	defer a.life.Unlock()
	if a.closing {
		return nil, nil, false
	}
	a.work.Add(1)
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(a.ctx, cancel)
	return ctx, func() { stop(); cancel(); a.work.Done() }, true
}

// errClosing answers what arrives while the app closes.
var errClosing = errors.New("SiteMoment is closing.")

// Workspace is one open workspace.
type Workspace struct {
	*service.Service
	Pool *kitpool.Pool
	lock *os.File
}

// New is an app with a database file of its own in data (tests and tools).
func New(data, bundle string, emit func(string, any)) (*App, error) {
	if err := os.MkdirAll(data, 0o700); err != nil {
		return nil, err
	}
	db, err := store.Open(filepath.Join(data, "outreachdex.sqlite"))
	if err != nil {
		return nil, err
	}
	return NewWith(data, bundle, db, emit)
}

// NewWith is an app on db: SiteMoment's database (store.Shared), whose outreach_* tables it
// uses. data keeps the kit packages and the managed workspace.
func NewWith(data, bundle string, db *store.DB, emit func(string, any)) (*App, error) {
	if err := os.MkdirAll(data, 0o700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &App{Data: data, Bundle: bundle, DB: db, Emit: emit, Secrets: secret.NewMemory(), Fetcher: mail.IMAP{},
		workspaces: map[string]*Workspace{}, context: map[string]map[string]any{}, ctx: ctx, cancel: cancel}, nil
}

// Open opens the workspace at dir, or creates it from template.
func (a *App) Open(ctx context.Context, dir string, create bool, template string) (map[string]any, error) {
	ctx, done, ok := a.begin(ctx)
	if !ok {
		return nil, errClosing
	}
	defer done()
	if a.Bundle == "" {
		return nil, errors.New("Outreach needs the Kition kits, which this build of the app doesn't have.")
	}
	if create {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	_, open := a.workspaces[root]
	a.mu.Unlock()
	if open && !create {
		return a.opened(root)
	}
	// One desktop process owns a workspace: its kits, its editors and its writes.
	lock, err := os.OpenFile(filepath.Join(root, ".outreachdex.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(lock); err != nil {
		lock.Close()
		return nil, errors.New("This workspace is already open in another window (OutreachDex or SiteMoment). Close it there to continue.")
	}
	ws, err := a.load(ctx, root, create, template)
	if err == nil {
		err = a.recover(ws)
	}
	if err != nil {
		if ws != nil {
			ws.Pool.Close()
		}
		lock.Close()
		return nil, err
	}
	ws.lock = lock
	a.mu.Lock()
	a.workspaces[ws.Workspace.Root] = ws
	a.mu.Unlock()
	if a.Opened != nil {
		go a.Opened(ws.Workspace.Root)
	}
	return a.opened(ws.Workspace.Root)
}

// terminalOutputDays is how long the output of an ended terminal is kept.
const terminalOutputDays = 30

// recover settles what a process that owned the workspace before and ended without finishing
// left behind: syncs and terminals still marked running, and old terminals' output.
func (a *App) recover(ws *Workspace) error {
	if err := ws.RecoverInterrupted(); err != nil {
		return err
	}
	root := ws.Workspace.Root
	if _, err := a.DB.Exec(`UPDATE outreach_terminals SET status = 'stopped' WHERE workspace = ? AND status = 'running'`, root); err != nil {
		return err
	}
	before := time.Now().AddDate(0, 0, -terminalOutputDays).UnixMilli()
	_, err := a.DB.Exec(`DELETE FROM outreach_terminal_output WHERE session IN (SELECT id FROM outreach_terminals WHERE workspace = ? AND status != 'running' AND created_at < ?)`, root, before)
	return err
}

func (a *App) load(ctx context.Context, root string, create bool, template string) (*Workspace, error) {
	var (
		ws  *core.Workspace
		err error
	)
	if create {
		if template == "" {
			template = "blank"
		}
		ws, err = core.CreateWorkspace(root, template)
	} else {
		ws, err = core.OpenWorkspace(root)
	}
	if err != nil {
		return nil, err
	}
	pool := kitpool.New(ws.Root, a.Bundle, core.Version)
	pool.Stderr = a.Stderr
	pool.Changed = func(rel string) { a.Emit("workspace-changed", map[string]any{"root": ws.Root, "path": rel}) }
	if create {
		config, err := ws.LoadConfig()
		if err == nil {
			err = service.CreateContacts(ctx, pool, config)
		}
		if err != nil {
			pool.Close()
			return nil, err
		}
	} else if _, err := os.Stat(filepath.Join(ws.Root, core.ContactsFile)); err != nil {
		pool.Close()
		return nil, fmt.Errorf("%s isn't an OutreachDex workspace: it has no %s.", root, core.ContactsFile)
	}
	docs := service.NewDocs(pool, a.Emit)
	return &Workspace{Service: &service.Service{Workspace: ws, Docs: docs, DB: a.DB, Settings: a.Config, Sites: a.Sites,
		MailRoot: a.MailRoot, Mail: &service.MailState{Fetcher: a.Fetcher, Secrets: a.Secrets}}, Pool: pool}, nil
}

func (a *App) opened(root string) (map[string]any, error) {
	if err := a.DB.SetSetting("last_workspace", root); err != nil {
		return nil, err
	}
	return map[string]any{"root": root}, nil
}

// OpenDefault opens, or on first launch creates, <home>/Documents/OutreachDex. A folder of that
// name that isn't a workspace is left alone; OutreachDex 2, 3, … are tried instead.
func (a *App) OpenDefault(ctx context.Context, home string) (map[string]any, error) {
	if a.Managed != "" {
		return a.OpenManaged(ctx)
	}
	for n := 1; n <= 20; n++ {
		name := "OutreachDex"
		if n > 1 {
			name = fmt.Sprintf("OutreachDex %d", n)
		}
		dir := filepath.Join(home, "Documents", name)
		if info, err := os.Stat(filepath.Join(dir, core.ContactsFile)); err == nil && info.Mode().IsRegular() {
			return a.Open(ctx, dir, false, "")
		}
		entries, err := os.ReadDir(dir)
		unused := errors.Is(err, os.ErrNotExist)
		if err == nil {
			unused = true
			for _, e := range entries {
				unused = unused && strings.HasPrefix(e.Name(), ".")
			}
		}
		if unused {
			return a.Open(ctx, dir, true, "")
		}
	}
	return nil, errors.New("Couldn't find a free folder for the default workspace in Documents.")
}

func (a *App) stderr() io.Writer {
	if a.Stderr != nil {
		return a.Stderr
	}
	return os.Stderr
}

// Workspace answers an open workspace.
func (a *App) Workspace(root string) (*Workspace, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ws := a.workspaces[root]; ws != nil {
		return ws, nil
	}
	return nil, errors.New("Open a workspace first.")
}

// Config is the app's own settings, with defaults.
func (a *App) Config() map[string]any {
	config := map[string]any{}
	a.DB.Setting("config", &config)
	if config["defaultAgent"] == nil {
		config["defaultAgent"] = "codex"
	}
	if config["followupDays"] == nil {
		config["followupDays"] = 7
	}
	return config
}

// Call runs one of the page's actions on the workspace at root.
func (a *App) Call(ctx context.Context, root, action string, args json.RawMessage) (any, error) {
	ctx, done, ok := a.begin(ctx)
	if !ok {
		return nil, errClosing
	}
	defer done()
	var in map[string]any
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, fmt.Errorf("%s: arguments must be an object", action)
		}
	}
	switch action {
	case "bootstrap":
		// The page (re)loaded: the editors of a page before it are gone.
		a.mu.Lock()
		for _, ws := range a.workspaces {
			ws.Docs.CloseAll()
		}
		a.mu.Unlock()
		var last any
		if a.Managed == "" {
			a.DB.Setting("last_workspace", &last)
		} // else the page opens the default, which is the managed workspace
		return map[string]any{"lastWorkspace": last, "config": a.Config(), "agents": a.agents(), "templates": core.Templates}, nil
	case "settings.get":
		return map[string]any{"config": a.Config(), "agents": a.agents()}, nil
	case "settings.save":
		if err := a.DB.SetSetting("config", in); err != nil {
			return nil, err
		}
		return a.Config(), nil
	case "terminal.running":
		return a.terminals.running(), nil
	}
	ws, err := a.Workspace(root)
	if err != nil {
		return nil, err
	}
	switch action {
	case "context.set":
		// What is on screen, for the Agent's context.get; the Agent can read it, never change it.
		context, err := ws.SetUIContext(service.Args(in))
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		a.context[root] = context
		a.mu.Unlock()
		return context, nil
	case "workspace.config":
		config, err := ws.Workspace.LoadConfig()
		if err != nil {
			return nil, err
		}
		playbooks, err := ws.Workspace.Playbooks()
		if err != nil {
			return nil, err
		}
		return map[string]any{"config": config, "playbooks": playbooks}, nil
	}
	if strings.HasPrefix(action, "terminal.") {
		return a.terminalCall(ctx, ws, action, service.Args(in))
	}
	if out, err := ws.Service.Call(ctx, action, service.Args(in)); !errors.Is(err, service.ErrUnknownAction) {
		// The page refreshes on workspace-changed: after any action that may have changed it.
		if !readOnly[action] {
			a.Emit("workspace-changed", map[string]any{"root": root})
		}
		return out, err
	}
	return nil, fmt.Errorf("Unknown action: %s", action)
}

// readOnly are the actions that change nothing.
var readOnly = map[string]bool{"contacts.list": true, "contact.get": true, "workspace.config": true, "import.preview": true, "chat.preview": true,
	"contact.fields": true, "contact.history": true, "contact.merge_preview": true, "preferences.get": true, "memory.get": true, "contact.addresses": true,
	"agent.analysis": true, "agent.activity": true, "agent.recent": true, "terminal.list": true, "terminal.read": true, "terminal.detect": true, "terminal.prompt": true, "list.all": true, "list.get": true, "list.preview": true, "draft.list": true, "note.read": true, "documents.list": true,
	"mail.accounts": true, "mail.messages": true, "mail.test": true,
	"source.check": true, "source.list": true, "source.people": true, "source.person": true, "source.identity": true}

// Scheduler syncs mailboxes whose scheduled time has come, every minute until ctx ends. A
// failure is reported to the page as background-error.
func (a *App) Scheduler(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.ctx.Done():
			return
		case <-tick.C:
		}
		if !a.syncOpen(ctx) {
			return
		}
	}
}

// syncOpen runs the due syncs of every open workspace, as work Close waits for; false once the
// app is closing.
func (a *App) syncOpen(ctx context.Context) bool {
	ctx, done, ok := a.begin(ctx)
	if !ok {
		return false
	}
	defer done()
	a.mu.Lock()
	open := make([]*Workspace, 0, len(a.workspaces))
	for _, ws := range a.workspaces {
		open = append(open, ws)
	}
	a.mu.Unlock()
	for _, ws := range open {
		a.syncDue(ctx, ws)
	}
	return true
}

func (a *App) syncDue(ctx context.Context, ws *Workspace) {
	if sources, err := ws.DueSources(); err == nil {
		for _, id := range sources {
			if _, err := ws.SyncSource(ctx, id); err != nil {
				a.Emit("background-error", map[string]any{"message": "Source sync failed: " + err.Error()})
			}
			a.Emit("workspace-changed", map[string]any{"root": ws.Workspace.Root})
		}
	}
	due, err := ws.DueMailboxes()
	if err != nil {
		return
	}
	for _, id := range due {
		result, err := ws.SyncMailbox(ctx, id)
		if err != nil {
			a.Emit("background-error", map[string]any{"message": err.Error()})
		}
		// Matching reads every synced message: only when this sync filed some.
		if result.Imported+result.Updated > 0 {
			if err := ws.MatchMail(ctx); err != nil {
				a.Emit("background-error", map[string]any{"message": err.Error()})
			}
		}
		a.Emit("workspace-changed", map[string]any{"root": ws.Workspace.Root})
	}
}

// SelfTest checks host writes to a document open in the page's editor: once the editor has
// registered contacts.ktable, it writes a contact through Docs as a host feature (routed to the
// editor, which runs it with origin system and saves), reads the contacts back through the same
// route, then takes the person's undo step and reads them again: the host's contact must stay.
// It logs each step and a last PASS or FAIL line; OUTREACHDEX_SELFTEST runs it (see main.go).
func (a *App) SelfTest(ctx context.Context, logf func(string, ...any)) {
	for ctx.Err() == nil {
		a.mu.Lock()
		var ws *Workspace
		for _, w := range a.workspaces {
			ws = w
		}
		a.mu.Unlock()
		if ws != nil && ws.Docs.InEditor(core.ContactsFile) {
			read := func() []string {
				rows, err := ws.ReconcileContacts(ctx)
				names := []string{}
				for _, r := range rows {
					names = append(names, r.Text("Name")+" ("+r.Text("Slug")+", "+r.Text("Stage")+")")
				}
				logf("selftest: contacts read through the editor: %v, err %v", names, err)
				return names
			}
			err := ws.WriteRows(ctx, "contacts", []service.Row{{Values: map[string]any{"Name": "Ada Lovelace", "Email": "ada@example.com"}}}, "system:selftest")
			logf("selftest: host write to the open editor: err %v", err)
			written := read()
			undo, undoErr := ws.Docs.Execute(ctx, core.ContactsFile, "edit.undo", map[string]any{"scope": "person"}, "agent")
			logf("selftest: the person's undo: %s, err %v", undo, undoErr)
			after := read()
			ok := err == nil && undoErr == nil && len(written) == 1 && strings.HasPrefix(written[0], "Ada Lovelace (ada-lovelace") && slices.Equal(after, written)
			logf("selftest: %s", map[bool]string{true: "PASS", false: "FAIL"}[ok])
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	logf("selftest: FAIL: the contacts editor never opened")
}

// Close ends the app's work in flight (it is cancelled, then waited for, at most closeWait), its
// terminals, every workspace's kits, and the database. Later calls do nothing.
func (a *App) Close() {
	a.life.Lock()
	if a.closing {
		a.life.Unlock()
		return
	}
	a.closing = true
	a.life.Unlock()
	a.closeExternal()
	a.cancel()
	a.terminals.shutdown()
	finished := make(chan struct{})
	go func() { a.work.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(closeWait):
		fmt.Fprintln(a.stderr(), "outreachdex: closing without waiting longer for work in flight")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for root, ws := range a.workspaces {
		ws.Pool.Close()
		ws.lock.Close()
		delete(a.workspaces, root)
	}
	a.DB.Close()
}
