// SPDX-License-Identifier: AGPL-3.0-or-later
package main

import (
	"context"
	"embed"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"
	_ "time/tzdata" // Windows may lack a zoneinfo database; gscsync needs America/Los_Angeles

	"github.com/sitemoment/sitemoment-desktop/collectors"
	"github.com/sitemoment/sitemoment-desktop/internal/agent"
	"github.com/sitemoment/sitemoment-desktop/internal/app"
	"github.com/sitemoment/sitemoment-desktop/internal/bing"
	"github.com/sitemoment/sitemoment-desktop/internal/bingsync"
	"github.com/sitemoment/sitemoment-desktop/internal/cliagent"
	"github.com/sitemoment/sitemoment-desktop/internal/cloud"
	"github.com/sitemoment/sitemoment-desktop/internal/cloudflare"
	"github.com/sitemoment/sitemoment-desktop/internal/collect"
	"github.com/sitemoment/sitemoment-desktop/internal/devbridge"
	"github.com/sitemoment/sitemoment-desktop/internal/gasync"
	"github.com/sitemoment/sitemoment-desktop/internal/google"
	"github.com/sitemoment/sitemoment-desktop/internal/gscsync"
	"github.com/sitemoment/sitemoment-desktop/internal/health"
	"github.com/sitemoment/sitemoment-desktop/internal/mxdpsync"
	"github.com/sitemoment/sitemoment-desktop/internal/netproxy"
	outreachcli "github.com/sitemoment/sitemoment-desktop/internal/outreach/cli"
	outreachversion "github.com/sitemoment/sitemoment-desktop/internal/outreach/version"
	"github.com/sitemoment/sitemoment-desktop/internal/pagespeed"
	"github.com/sitemoment/sitemoment-desktop/internal/paths"
	"github.com/sitemoment/sitemoment-desktop/internal/rank"
	"github.com/sitemoment/sitemoment-desktop/internal/ratelimit"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
	"github.com/sitemoment/sitemoment-desktop/internal/smcli"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
	"github.com/sitemoment/sitemoment-desktop/internal/tasks"
	"github.com/sitemoment/sitemoment-desktop/internal/updates"
	"github.com/sitemoment/sitemoment-desktop/internal/webdata"
	"github.com/sitemoment/sitemoment-desktop/internal/webview"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

// Set at release build time with -ldflags "-X main.version=... -X main.googleClientID=..."
// (the RELEASE_LDFLAGS of Taskfile.yml, filled by the release workflow).
var (
	version            = "dev"
	cloudBase          = "https://sitemoment.com/api"
	googleClientID     = ""
	googleClientSecret = "" // a desktop client's secret is not confidential (Google's own guidance)
	// updatePublicKey is the base64 Ed25519 key update assets must be signed
	// with; empty accepts releases checked by SHA-256 alone (internal/updates).
	updatePublicKey = ""
)

// runCachePrune is how far back finished collector runs are kept: the
// table also serves as the collectors' cache (longest TTL today is
// google-serp's 7 days), so anything older than that is safe to drop.
const runCacheRetention = 30 * 24 * time.Hour

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// googleSerpCacheHours shortens the cache for an empty google-serp result
// to 1 hour instead of the manifest's normal 7 days: an empty page is far
// more likely to be a transient blip (throttling, a check deferred) than a
// search that truly has zero organic results.
func googleSerpCacheHours(data json.RawMessage) int {
	var v struct {
		Organic []json.RawMessage `json:"organic"`
	}
	if json.Unmarshal(data, &v) == nil && len(v.Organic) == 0 {
		return 1
	}
	return 0
}

func main() {
	// `outreach mcp` is the 外联 Agent's MCP server (the app runs it in the Agent's terminal);
	// `outreach source check` checks a GCSP source.
	if len(os.Args) > 1 && os.Args[1] == "outreach" {
		outreachversion.App = version
		if ran, code := outreachcli.Run(os.Args[2:], os.Stdout, os.Stderr); ran {
			os.Exit(code)
		}
		log.Fatal("usage: sitemoment-desktop outreach mcp --workspace <folder> | outreach source check <url> --token <token>")
	}
	if len(os.Args) > 1 && os.Args[1] == "cli" {
		os.Exit(smcli.Run(context.Background(), os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		log.SetOutput(os.Stderr)
		if err := devbridge.Run(context.Background(), devbridge.Options{GoogleClientID: googleClientID, GoogleClientSecret: googleClientSecret}); err != nil {
			log.Fatal(err)
		}
		return
	}
	dir, err := paths.DataDir()
	if err != nil {
		log.Fatal(err)
	}
	dbPath := filepath.Join(dir, "sitemoment.db")
	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := st.Migrate(ctx); err != nil {
		log.Fatal(err)
	}
	// A turn or a collector run cannot outlive the process that ran it.
	if _, err := st.ResetRunningAgentSessions(ctx); err != nil {
		log.Fatal(err)
	}
	now := time.Now()
	if err := st.CancelUnfinishedCollectorRuns(ctx, now.Unix()); err != nil {
		log.Fatal(err)
	}
	if err := st.AbortRunningCrawls(ctx, "应用退出，体检中断", time.Now().Unix()); err != nil {
		log.Fatal(err)
	}
	if err := st.PruneCollectorRuns(ctx, now.Add(-runCacheRetention).Unix()); err != nil {
		log.Fatal(err)
	}
	if _, err := st.PruneWebCache(ctx, now.Unix()); err != nil {
		log.Fatal(err)
	}

	secrets := secret.Keyring{Service: "SiteMoment"}
	// Every outbound request follows the OS system proxy (Clash/V2Ray's
	// "set system proxy"), then HTTP(S)_PROXY, then goes direct: an app
	// started from Finder has no proxy variables, and the webview already
	// follows the system proxy on its own.
	proxy := netproxy.New()
	httpc := proxy.Client(60 * time.Second)
	streamHTTP := proxy.Client(0) // model answers stream for minutes; each call has its own context deadline
	apiBase := env("SITEMOMENT_API", cloudBase)
	cl := &cloud.Client{Base: apiBase, HTTP: httpc, Secrets: secrets}
	oauth := &google.OAuth{
		// Set only from env/ldflags; empty means "ask the backend" (owner
		// decision 2026-11-11: central configuration in the admin console,
		// since other people use the app and may connect multiple Google
		// Search Console accounts). See app.GoogleConfig.
		ClientID:     env("SITEMOMENT_GOOGLE_CLIENT_ID", googleClientID),
		ClientSecret: env("SITEMOMENT_GOOGLE_CLIENT_SECRET", googleClientSecret),
		HTTP:         httpc,
	}
	googleConfig := &app.GoogleConfig{OAuth: oauth, Cloud: cl, Store: st}
	googleConfig.Load(ctx) // last cached remote config, if any; no network
	gsc := &google.GSC{HTTP: httpc}
	ga := &google.GA{HTTP: httpc}
	bingc := &bing.Client{HTTP: httpc}
	psic := &pagespeed.Client{HTTP: proxy.Client(120 * time.Second)}
	cfc := &cloudflare.Client{HTTP: httpc}
	edgeSvc := &app.EdgeService{Store: st, Secrets: secrets, PSI: psic, Cloud: cl, Cloudflare: cfc}
	seoAPISvc := &app.SEOAPIService{
		Store:         st,
		Cloud:         cl,
		SuggestClient: webdata.NewSuggest(webdata.DefaultSuggestURL, webdata.WithProxy(proxy.Proxy)),
	}
	app.CleanupLegacySEOKeys(ctx, st, secrets)
	backlinkSvc := &app.BacklinkService{Store: st, HTTP: httpc}
	skillSvc := &app.SkillService{Store: st, DataDir: dir}
	tokens := &app.GoogleTokens{OAuth: oauth, Secrets: secrets, Config: googleConfig}
	bingKeys := &app.BingKeys{Secrets: secrets}
	mxdpTokens := &app.MXDPTokens{Secrets: secrets}

	var wapp *application.App
	open := func(u string) error { return wapp.Browser.OpenURL(u) }
	// quit closes the app for good: the page agreed (CloseService) or nothing needs asking.
	var quitting atomic.Bool
	quit := func() {
		if quitting.CompareAndSwap(false, true) {
			wapp.Quit()
		}
	}
	// Events go to the main window only: Event.Emit runs JS in every window,
	// and a collector window shows a third-party page that could read them.
	var mainWin atomic.Pointer[application.WebviewWindow]
	dispatch := func(name string, data any) {
		if w := mainWin.Load(); w != nil {
			w.DispatchWailsEvent(&application.CustomEvent{Name: name, Data: data})
		}
	}
	// OS notifications while the main window is in the background, for the
	// events app.NoteFor picks (they have their own place in the app), and
	// in-app toasts plus OS notifications for new versions.
	native := newNativeNotes()
	notifier := &app.Notifier{Settings: st, Emit: dispatch, Native: native,
		Focused: func() bool { w := mainWin.Load(); return w != nil && w.IsFocused() }}
	emit := func(name string, data any) {
		dispatch(name, data)
		if note, ok := app.NoteFor(name, data); ok {
			notifier.OS(ctx, note)
		}
	}
	updateSvc := updates.New(ctx, updates.Options{
		Version: version, PublicKey: updatePublicKey, Settings: st, Emit: dispatch,
		OnFound: func(v string) {
			notifier.Notify(ctx, app.Note{Title: "SiteMoment 有新版本", Body: "v" + v + " 已发布，在设置 → 软件更新里安装。", Kind: "update"})
		},
		Quit:     func() { quit() },
		Provider: updates.ProviderConfig{Repo: env("SITEMOMENT_UPDATE_REPO", updates.Repo), HTTP: proxy.Client(10 * time.Minute)},
	})
	// The outreach module (外联) sends its events to the main window too.
	out, err := newOutreach(dir, version, st, secrets, dispatch, func() { quit() })
	if err != nil {
		log.Fatal(err)
	}
	defer out.Close()

	cliAgentSvc := &app.CLIAgentService{
		Store:   st,
		Manager: cliagent.NewManager(dispatch),
		DataDir: dir,
	}
	defer cliAgentSvc.Shutdown()

	progress := func(p gscsync.Progress) { emit("sync:progress", p) }
	// googleLimiter conservatively paces GSC and GA4 requests per Google
	// account (they share the account's API quota), across every site and
	// slice; bingLimiter does the same per Bing API key. Both sit in front
	// of each client's own 429 backoff, to make a 429 unlikely in the
	// first place when several sites share an account or key.
	googleLimiter := &ratelimit.Limiter{Max: 4, Rate: 120, Period: time.Minute}
	bingLimiter := &ratelimit.Limiter{Rate: 30, Period: time.Minute}
	// mxdpLimiter paces product data (MXDP) requests per API host.
	mxdpLimiter := &ratelimit.Limiter{Rate: 60, Period: time.Minute}
	syncSvc := &app.SyncService{
		Sources: []app.Source{
			app.GSCSource{Syncer: &gscsync.Syncer{Store: st, Tokens: tokens, GSC: gsc, Progress: progress, Limiter: googleLimiter}},
			app.GASource{Syncer: &gasync.Syncer{Store: st, Tokens: tokens, GA: ga, Progress: progress, Limiter: googleLimiter}},
			app.BingSource{Syncer: &bingsync.Syncer{Store: st, Keys: bingKeys, Bing: bingc, Limiter: bingLimiter}},
			app.MXDPSource{Syncer: &mxdpsync.Syncer{Store: st, Tokens: mxdpTokens, HTTP: httpc, Limiter: mxdpLimiter}},
		},
		Store: st, Emit: emit, Ctx: ctx,
	}

	fetcherConfig := rank.DefaultFetcherConfig()
	fetcherConfig.Proxy = proxy.Proxy // destinations are still checked first (see rank.Fetcher)
	fetcher := rank.NewFetcher(fetcherConfig)
	ops := &app.Ops{
		Store: st, Emit: emit, Ctx: ctx,
		Checker: &health.Checker{Store: st, Fetcher: fetcher, Inspector: app.GSCInspector{GSC: gsc, Tokens: tokens}},
		Tasks:   &tasks.Service{Store: st, Fetcher: fetcher},
	}
	syncSvc.After = func(siteID int64) {
		ops.EvaluateTasks(ctx, siteID)
		out.SiteSynced(siteID) // the site's product users into 外联
		go func() { _, _ = edgeSvc.SyncCloudflare(ctx, siteID, 28) }()
	}
	// save asks where to export a report (the system save dialog, over the main window).
	save := func(name string) (string, error) {
		d := wapp.Dialog.SaveFile().SetFilename(name).CanCreateDirectories(true)
		if w := mainWin.Load(); w != nil {
			d.AttachToWindow(w)
		}
		return d.PromptForSingleSelection()
	}

	models := &app.Models{Store: st, Secrets: secrets, Cloud: cl, HTTP: streamHTTP}
	browser := &collect.Browser{}
	catalog := &collect.Catalog{Builtin: collectors.FS, Dir: filepath.Join(dir, "collectors"), Store: st, Reserved: agent.ReservedToolNames()}
	if err := catalog.Reload(ctx); err != nil {
		log.Fatal(err)
	}
	runner := &collect.Runner{Store: st, Catalog: catalog, Browser: browser, Emit: emit,
		Post:       map[string]collect.PostFunc{"google-serp": (&collect.GoogleResolver{HTTP: &http.Client{Transport: proxy.Transport()}}).Post},
		CacheHours: map[string]func(data json.RawMessage) int{"google-serp": googleSerpCacheHours},
	}
	windows := &webview.Windows{Browser: browser}
	browser.New = windows.New
	portfolio := &app.PortfolioService{Store: st, Sync: syncSvc}
	productSvc := &app.ProductService{Store: st, Secrets: secrets, HTTP: httpc, Limiter: mxdpLimiter, Sync: syncSvc.SyncNow}
	ag := agent.New(st, models.Current, &agent.Deps{
		Fetcher:    fetcher,
		PSI:        webdata.NewPSI(webdata.DefaultPSIURL, "", webdata.WithProxy(proxy.Proxy)),
		Wayback:    webdata.NewWayback(webdata.DefaultWaybackURL, webdata.WithProxy(proxy.Proxy)),
		Suggest:    webdata.NewSuggest(webdata.DefaultSuggestURL, webdata.WithProxy(proxy.Proxy)),
		Collectors: &app.CollectorTools{Catalog: catalog, Runner: runner},
		Cloud:      cl,
		Tasks:      ops,
		Product:    app.AgentProduct{Service: productSvc},
		Portfolio:  app.AgentPortfolio{Service: portfolio},
	}, emit)

	closeAck := make(chan struct{}, 1)
	closeService := &app.CloseService{
		OnAck: func() {
			select {
			case closeAck <- struct{}{}:
			default:
			}
		},
		OnQuit: quit,
	}
	var closeAsked atomic.Bool
	// requestClose asks the page whether the app may close (the outreach module may have unsaved
	// editors or running Agent terminals); without an answer it quits after a few seconds.
	requestClose := func() {
		if !closeAsked.CompareAndSwap(false, true) {
			return
		}
		select {
		case <-closeAck:
		default:
		}
		dispatch("app:close-requested", nil)
		go func() {
			select {
			case <-closeAck:
			case <-time.After(3 * time.Second):
				log.Print("the page didn't answer the close request; quitting")
				quit()
			}
			closeAsked.Store(false)
		}()
	}

	wapp = application.New(application.Options{
		Name: "SiteMoment",
		// Cmd+Q asks the page first, like closing the window.
		ShouldQuit: func() bool {
			if quitting.Load() {
				return true
			}
			requestClose()
			return false
		},
		OnShutdown: func() {
			cliAgentSvc.Shutdown()
			out.Close()
		},
		Services: append([]application.Service{
			application.NewService(closeService),
			application.NewService(cliAgentSvc),
			application.NewService(&devbridge.Service{Store: st, ChooseDir: func() (string, error) {
				d := wapp.Dialog.OpenFile().CanChooseFiles(false).CanChooseDirectories(true)
				if w := mainWin.Load(); w != nil {
					d.AttachToWindow(w)
				}
				return d.PromptForSingleSelection()
			}}),
			application.NewService(&app.AccountService{Cloud: cl, Open: open}),
			application.NewService(&app.GoogleService{OAuth: oauth, GSC: gsc, GA: ga, Tokens: tokens, Store: st, Secrets: secrets, Open: open, Emit: dispatch, Config: googleConfig}),
			application.NewService(&app.BingService{Bing: bingc, Store: st, Secrets: secrets}),
			application.NewService(&app.SiteService{Store: st, Secrets: secrets, Sync: syncSvc.SyncNow}),
			application.NewService(productSvc),
			application.NewService(syncSvc),
			application.NewService(&app.OverviewService{Store: st}),
			application.NewService(&app.TrafficService{Store: st}),
			application.NewService(&app.SearchService{Store: st}),
			application.NewService(&app.GrowthService{Store: st}),
			application.NewService(edgeSvc),
			application.NewService(seoAPISvc),
			application.NewService(backlinkSvc),
			application.NewService(skillSvc),
			application.NewService(portfolio),
			application.NewService(&app.KeywordService{Store: st, Cloud: cl, SEO: seoAPISvc, Bing: bingc, BingKeys: bingKeys}),
			application.NewService(&app.UIService{Store: st}),
			application.NewService(&app.InfoService{Version: version, DataDir: dir, DBPath: dbPath}),
			application.NewService(&app.ModelService{Models: models}),
			application.NewService(&app.AgentService{Agent: ag, Store: st}),
			application.NewService(&app.CollectorService{Catalog: catalog, Runner: runner, Browser: browser}),
			application.NewService(updateSvc),
			application.NewService(&app.NotifyService{Notifier: notifier}),
			application.NewService(native),
			application.NewService(&app.HealthService{Ops: ops}),
			application.NewService(&app.TaskService{Ops: ops}),
			application.NewService(&app.ReportService{Ops: ops, Save: save}),
			application.NewService(&app.NoticeService{Store: st}),
			application.NewService(&app.NetworkService{Proxy: proxy, Probes: []string{"https://www.google.com/generate_204", apiBase + "/healthz"}}),
		}, out.services...),
		// The middleware serves collector windows their boot page and keeps
		// them away from everything else the asset server offers.
		Assets:            application.AssetOptions{Handler: application.AssetFileServerFS(assets), Middleware: webview.Middleware},
		RawMessageHandler: windows.RawMessage,
		Mac:               application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	windows.App = wapp
	win := wapp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:  "main", // must not start with "collector-" (see webview.Middleware)
		Title: "SiteMoment", Width: 1440, Height: 900, URL: "/",
		BackgroundColour: application.NewRGB(11, 14, 20),
		Mac:              application.MacWindow{TitleBar: application.MacTitleBarHiddenInset, InvisibleTitleBarHeight: 34},
	})
	mainWin.Store(win)
	// The macOS default File menu closes the window on Cmd+W. Route that
	// native accelerator to the main tab; collector windows keep native Close.
	if runtime.GOOS == "darwin" {
		menu := application.NewMenu()
		menu.AddRole(application.AppMenu)
		file := menu.AddSubmenu("文件")
		file.Add("打开站点").SetAccelerator("CmdOrCtrl+t").OnClick(func(*application.Context) {
			if current := wapp.Window.Current(); current != nil && current.ID() == win.ID() {
				dispatch("ui:shortcut", "open")
			}
		})
		file.Add("关闭标签").SetAccelerator("CmdOrCtrl+w").OnClick(func(*application.Context) {
			if current := wapp.Window.Current(); current != nil {
				if current.ID() == win.ID() {
					dispatch("ui:shortcut", "close")
				} else {
					current.Close()
				}
			}
		})
		for _, role := range []application.Role{application.EditMenu, application.ViewMenu, application.WindowMenu, application.HelpMenu} {
			menu.AddRole(role)
		}
		wapp.Menu.Set(menu)
	}

	// Closing the main window quits the app (hidden collector windows would keep it running),
	// once the page agreed: see requestClose.
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if quitting.Load() {
			return
		}
		e.Cancel()
		requestClose()
	})
	// Resolve the Google OAuth client from the backend without blocking
	// startup; Configured/Connect/Properties/token refresh also try this on
	// demand (with a short timeout) if it hasn't resolved yet.
	go googleConfig.Refresh(ctx)
	go app.RunSyncLoop(ctx, syncSvc, 6*time.Hour)
	go app.RunBackfillLoop(ctx, syncSvc)
	go updates.Run(ctx, updateSvc, 30*time.Second, time.Hour)
	// Daily health checks at 08:00 (missed ones as soon as the app is open),
	// task checks after them and a weekly report per site; old product
	// data is pruned once a day.
	go app.RunOpsLoop(ctx, ops, 10*time.Minute)

	stopSEORelay, err := smcli.StartRelay(ctx, dir, cl, func(ctx context.Context) error {
		_, err := (&app.AccountService{Cloud: cl, Open: open}).Login(ctx)
		if err == nil {
			dispatch("account:changed", nil)
		}
		return err
	})
	if err != nil {
		log.Printf("SEO CLI bridge unavailable: %v", err)
	} else {
		defer stopSEORelay()
	}

	if err := wapp.Run(); err != nil {
		log.Fatal(err)
	}
}
