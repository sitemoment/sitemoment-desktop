// SPDX-License-Identifier: AGPL-3.0-or-later
package main

import (
	"context"
	"errors"
	"fmt"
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
	outreachstore "github.com/sitemoment/sitemoment-desktop/internal/outreach/store"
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
	// One database for everything: outreach's tables are outreach_* in sitemoment.db.
	db, err := outreachstore.Shared(st.SQL())
	if err != nil {
		if kits != nil {
			kits.Close()
		}
		return nil, fmt.Errorf("outreach: %w", err)
	}
	importOutreachDB(context.Background(), db, dir, os.Getenv("SITEMOMENT_DATA_DIR") == "")
	core, err := outreachapp.NewWith(dir, sdk, db, func(name string, data any) { emit(outreachEvent+name, data) })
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
		// Global/legacy workspace (also serves 全部站点 and holds shared SMTP user_id),
		// while each site gets its own physically isolated outreach workspace under
		// <data>/sites/<host>/outreach.
		core.Managed = filepath.Join(dir, "workspace")
		core.SitesRoot = filepath.Join(data, "sites")
		core.MailRoot = core.Managed
		go core.Scheduler(ctx)
		if err := core.StartMCP(ctx); err != nil {
			log.Printf("outreach: the Agent's MCP bridge: %v", err)
		}
		// Sync each site's product users into that site's own domain workspace once opened.
		core.Opened = func(openedRoot string) {
			sites, err := st.Sites(ctx)
			if err != nil {
				return
			}
			for _, site := range sites {
				dir := core.SiteWorkspaceDir(site.Host)
				if resolved, rerr := filepath.EvalSymlinks(dir); rerr == nil {
					dir = resolved
				}
				if filepath.Clean(openedRoot) == filepath.Clean(dir) {
					o.syncSite(site)
				}
			}
		}
		// The OutreachDex app's workspace is copied in the first time (its old folder stays as a
		// backup).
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
	if err := o.core.SyncSiteWorkspace(o.ctx, site.Host, nil, src); err != nil && o.ctx.Err() == nil {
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

// importOutreachDB brings the OutreachDex app's database into SiteMoment's, once: the copy an
// earlier SiteMoment made in dir (outreachdex.sqlite, renamed *.imported afterwards), else the
// OutreachDex app's own file, which stays as it is. The person's settings, mailboxes, sources
// and Agent sessions carry over.
func importOutreachDB(ctx context.Context, db *outreachstore.DB, dir string, real bool) {
	var done string
	if db.Setting("imported_from", &done); done != "" {
		return
	}
	own := filepath.Join(dir, "outreachdex.sqlite")
	from := ""
	if _, err := os.Stat(own); err == nil {
		from = own
	} else if config, err := os.UserConfigDir(); err == nil && real {
		if old := filepath.Join(config, "OutreachDex", "outreachdex.sqlite"); fileExists(old) {
			from = old
		}
	}
	if from == "" {
		db.SetSetting("imported_from", "-")
		return
	}
	if err := db.Import(ctx, from); err != nil {
		log.Printf("outreach: import %s: %v", from, err)
		return
	}
	db.SetSetting("imported_from", from)
	if from == own {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			os.Rename(own+suffix, own+suffix+".imported")
		}
	}
	log.Printf("outreach: imported %s into SiteMoment's database", from)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
