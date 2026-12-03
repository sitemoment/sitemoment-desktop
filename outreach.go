// SPDX-License-Identifier: AGPL-3.0-or-later
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	outreachapp "github.com/sitemoment/sitemoment-desktop/internal/outreach/app"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitserve"
	outreachservice "github.com/sitemoment/sitemoment-desktop/internal/outreach/service"
	outreachservices "github.com/sitemoment/sitemoment-desktop/internal/outreach/services"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/sitesource"
	outreachversion "github.com/sitemoment/sitemoment-desktop/internal/outreach/version"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// 外联 (outreach, formerly the OutreachDex app): one-to-one outreach on the person's own
// workspace folders, with Kition's table and note kits. Its Go side is internal/outreach, its
// page frontend/src/outreach.

// outreachEvent prefixes the outreach module's events, so they can't collide with the app's.
const outreachEvent = "outreach:"

// The page's origins, which may frame the kit editors: the app's own, and the Vite dev server
// in `wails3 dev`.
var outreachOrigins = []string{"wails://localhost", "wails://localhost:9245", "http://wails.localhost", "http://127.0.0.1:9245", "http://localhost:9245"}

// kitionBundle finds the Kition SDK bundle: SITEMOMENT_KITION_SDK, the app bundle's
// Resources/kition, or third_party/kition at or above the working directory (development). The
// SDK ships for macOS only; elsewhere it answers why outreach isn't available.
func kitionBundle() (string, error) {
	if dir := os.Getenv("SITEMOMENT_KITION_SDK"); dir != "" {
		return dir, nil
	}
	if runtime.GOOS != "darwin" {
		return "", errors.New("外联目前只支持 macOS（Kition 组件没有这个平台的版本）。")
	}
	if exe, err := os.Executable(); err == nil {
		res := filepath.Join(filepath.Dir(exe), "..", "Resources", "kition")
		if _, err := os.Stat(filepath.Join(res, "manifest.json")); err == nil {
			return res, nil
		}
	}
	dir, _ := os.Getwd()
	for {
		candidate := filepath.Join(dir, "third_party", "kition")
		if _, err := os.Stat(filepath.Join(candidate, "manifest.json")); err == nil {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("没有找到 Kition 组件：开发时先运行 scripts/fetch-kition-sdk.sh，或设置 SITEMOMENT_KITION_SDK。")
		}
		dir = parent
	}
}

// outreach is the outreach module of one app process.
type outreach struct {
	core      *outreachapp.App
	kits      *kitserve.Server
	services  []application.Service
	store     *store.Store
	ctx       context.Context
	available bool
	cancel    context.CancelFunc
}

// newOutreach starts the outreach module: its database in <data>/outreach, the kit server, the
// mail scheduler, the Agent's MCP bridge, and the last workspace with every site's product users
// synced into it (站点=项目: each site's users are contacts of the project named after its host). Without the Kition SDK the module still answers the
// page (AppService.Status says why it can't run). emit sends an event to the main window only.
func newOutreach(data, version string, st *store.Store, keychain secret.Store, emit func(string, any), quit func()) (*outreach, error) {
	outreachversion.App = version
	dir := filepath.Join(data, "outreach")
	if os.Getenv("SITEMOMENT_DATA_DIR") == "" {
		migrateOutreachData(dir)
	}
	unavailable := ""
	sdk, err := kitionBundle()
	if err != nil {
		unavailable, sdk = err.Error(), ""
	}
	var kits *kitserve.Server
	if sdk != "" {
		packages, err := kitserve.Install(sdk, filepath.Join(dir, "kits"))
		if err == nil {
			origins := outreachOrigins
			// Server mode (browser tests) on another port: its page frames the kits too.
			if port := os.Getenv("WAILS_SERVER_PORT"); port != "" && port != "9245" {
				origins = append(slices.Clone(origins), "http://127.0.0.1:"+port, "http://localhost:"+port)
			}
			kits, err = kitserve.Serve(packages, origins)
		}
		if err != nil {
			log.Printf("outreach: kits: %v", err)
			unavailable, sdk = "Kition 组件无法加载："+err.Error(), ""
		}
	}
	core, err := outreachapp.New(dir, sdk, func(name string, data any) { emit(outreachEvent+name, data) })
	if err != nil {
		if kits != nil {
			kits.Close()
		}
		return nil, fmt.Errorf("outreach: %w", err)
	}
	core.Stderr = os.Stderr
	// Mail passwords: in SiteMoment's keychain entry under outreach., moved there on first use
	// from the OutreachDex app's entry.
	core.Secrets = secret.Migrating{
		Store:  secret.Prefixed{Store: keychain, Prefix: "outreach."},
		Legacy: secret.Keyring{Service: "OutreachDex"},
	}
	if exe, err := os.Executable(); err == nil {
		core.Executable = exe
	}
	core.Sites = func(base string) (gcsp.Reader, error) { return sitesource.Open(st, base) }
	ctx, cancel := context.WithCancel(context.Background())
	o := &outreach{core: core, kits: kits, cancel: cancel, store: st, ctx: ctx, available: unavailable == ""}
	if o.available {
		go core.Scheduler(ctx)
		if err := core.StartMCP(ctx); err != nil {
			log.Printf("outreach: the Agent's MCP bridge: %v", err)
		}
		// A workspace that opens (the last one now, or one the page opens) gets every site's users.
		core.Opened = func(string) {
			sites, err := st.Sites(ctx)
			if err != nil {
				return
			}
			for _, site := range sites {
				o.syncSite(site)
			}
		}
		// 外联's one workspace lives in SiteMoment's data folder; the OutreachDex app's workspace
		// is copied in the first time (its old folder stays as a backup).
		core.Managed = filepath.Join(dir, "workspace")
		var candidates []string
		if os.Getenv("SITEMOMENT_DATA_DIR") == "" {
			if home, err := os.UserHomeDir(); err == nil {
				candidates = append(candidates, filepath.Join(home, "Documents", "OutreachDex"))
			}
		}
		if from, err := core.MoveIn(ctx, core.Managed, candidates); err != nil {
			log.Printf("outreach: move the workspace in: %v", err)
			core.ManagedBlocked = err
		} else if from != "" {
			log.Printf("outreach: copied the workspace %s into %s", from, core.Managed)
		}
		go func() {
			if core.ManagedBlocked != nil {
				return
			}
			if err := core.OpenLast(ctx); err != nil {
				log.Printf("outreach: open the workspace: %v", err)
			}
		}()
	}
	o.services = []application.Service{
		application.NewService(&outreachservices.AppService{App: core, KitServer: kits, Unavailable: unavailable}),
		application.NewService(&outreachservices.FileService{App: core}),
		application.NewService(&outreachservices.DocumentService{App: core}),
		application.NewService(&outreachservices.SystemService{App: core, Quit: quit, Version: version}),
	}
	return o, nil
}

// SiteSynced brings a site's product users into outreach after SiteMoment synced the site (in
// the background; a site without product data has none).
func (o *outreach) SiteSynced(siteID int64) {
	if !o.available {
		return
	}
	go func() {
		site, err := o.store.Site(o.ctx, siteID)
		if err == nil {
			o.syncSite(site)
		}
	}()
}

func (o *outreach) syncSite(site store.Site) {
	if site.MXDPBase == "" {
		return
	}
	src := outreachservice.SiteSource{Base: outreachservice.SiteBase(site.ID), Host: site.Host}
	if err := o.core.SyncSite(o.ctx, src); err != nil && o.ctx.Err() == nil {
		log.Printf("outreach: sync %s: %v", site.Host, err)
	}
}

// Close ends the module's work, terminals and kits; later calls do nothing.
func (o *outreach) Close() {
	o.cancel()
	o.core.Close()
	if o.kits != nil {
		o.kits.Close()
	}
}

// migrateOutreachData copies the OutreachDex app's database (its settings, the last workspace,
// mail accounts, Agent sessions) into dir the first time, so the person carries on where they
// were. The workspaces themselves are folders the person chose and stay where they are.
func migrateOutreachData(dir string) {
	if _, err := os.Stat(filepath.Join(dir, "outreachdex.sqlite")); err == nil {
		return
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return
	}
	old := filepath.Join(config, "OutreachDex")
	if _, err := os.Stat(filepath.Join(old, "outreachdex.sqlite")); err != nil {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("outreach: migrate: %v", err)
		return
	}
	// The WAL first, so a copy interrupted half way leaves no database without its log.
	for _, name := range []string{"outreachdex.sqlite-wal", "outreachdex.sqlite-shm", "outreachdex.sqlite"} {
		if err := copyFile(filepath.Join(old, name), filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("outreach: migrate %s: %v", name, err)
			for _, n := range []string{"outreachdex.sqlite-wal", "outreachdex.sqlite-shm", "outreachdex.sqlite"} {
				os.Remove(filepath.Join(dir, n))
			}
			return
		}
	}
	log.Printf("outreach: carried over the OutreachDex app's data from %s", old)
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := to + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, to)
}
