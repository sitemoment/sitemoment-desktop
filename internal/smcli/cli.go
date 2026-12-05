// SPDX-License-Identifier: AGPL-3.0-or-later
// Package smcli implements the fast, read-only, token-minimal `sm` CLI
// (`sitemoment-desktop cli <cmd>`) that reads sitemoment.db directly as the
// single source of truth without requiring persistent MCP schemas.
package smcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/app"
	"github.com/sitemoment/sitemoment-desktop/internal/cloud"
	"github.com/sitemoment/sitemoment-desktop/internal/health"
	"github.com/sitemoment/sitemoment-desktop/internal/netproxy"
	"github.com/sitemoment/sitemoment-desktop/internal/paths"
	"github.com/sitemoment/sitemoment-desktop/internal/rank"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
	"github.com/sitemoment/sitemoment-desktop/internal/webdata"
)

type options struct {
	site     string
	days     int
	limit    int
	asJSON   bool
	allSites bool
	url      string
	token    string
	gl       string
	review   bool
	alphabet bool
	fresh    bool
	rng      string
	status   string
	note     string
	rest     []string
}

// Run executes `sitemoment-desktop cli <args...>` against the local SiteMoment database.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printHelp(stdout)
		return 0
	}
	cmd, opts, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "sitemoment: %v\n", err)
		return 2
	}
	if cmd == "" || cmd == "help" || cmd == "-h" || cmd == "--help" {
		printHelp(stdout)
		return 0
	}

	dir, err := paths.DataDir()
	if err != nil {
		fmt.Fprintf(stderr, "sitemoment: data dir: %v\n", err)
		return 1
	}
	dbPath := filepath.Join(dir, "sitemoment.db")
	st, err := store.Open(dbPath)
	if err != nil {
		fmt.Fprintf(stderr, "sitemoment: open db: %v\n", err)
		return 1
	}
	defer st.Close()

	cwd, _ := os.Getwd()
	if err := dispatch(ctx, st, dir, cwd, cmd, opts, stdout); err != nil {
		fmt.Fprintf(stderr, "sitemoment: %v\n", err)
		return 1
	}
	return 0
}

// RunWithStore executes a CLI command directly against an already-open store (used by unit tests).
func RunWithStore(ctx context.Context, st *store.Store, dataDir, cwd string, args []string, stdout io.Writer) error {
	cmd, opts, err := parseArgs(args)
	if err != nil {
		return err
	}
	if cmd == "" || cmd == "help" || cmd == "-h" || cmd == "--help" {
		printHelp(stdout)
		return nil
	}
	return dispatch(ctx, st, dataDir, cwd, cmd, opts, stdout)
}

func parseArgs(args []string) (string, options, error) {
	opts := options{days: 28, limit: 15}
	cmd := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json" || a == "-j":
			opts.asJSON = true
		case a == "--all" || a == "-a":
			opts.allSites = true
		case a == "--site" || a == "-s":
			if i+1 >= len(args) {
				return "", opts, errors.New("--site requires a hostname")
			}
			i++
			opts.site = strings.TrimSpace(args[i])
		case strings.HasPrefix(a, "--site="):
			opts.site = strings.TrimSpace(strings.TrimPrefix(a, "--site="))
		case a == "--days" || a == "-d":
			if i+1 >= len(args) {
				return "", opts, errors.New("--days requires a number (7|28|90)")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 {
				return "", opts, fmt.Errorf("invalid --days %q", args[i])
			}
			opts.days = n
		case strings.HasPrefix(a, "--days="):
			n, err := strconv.Atoi(strings.TrimPrefix(a, "--days="))
			if err != nil || n <= 0 {
				return "", opts, fmt.Errorf("invalid %s", a)
			}
			opts.days = n
		case a == "--limit" || a == "-n":
			if i+1 >= len(args) {
				return "", opts, errors.New("--limit requires a positive integer")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 {
				return "", opts, fmt.Errorf("invalid --limit %q", args[i])
			}
			opts.limit = min(n, 100)
		case strings.HasPrefix(a, "--limit="):
			n, err := strconv.Atoi(strings.TrimPrefix(a, "--limit="))
			if err != nil || n <= 0 {
				return "", opts, fmt.Errorf("invalid %s", a)
			}
			opts.limit = min(n, 100)
		case a == "--url" || a == "-u":
			if i+1 >= len(args) {
				return "", opts, errors.New("--url requires a URL")
			}
			i++
			opts.url = strings.TrimSpace(args[i])
		case strings.HasPrefix(a, "--url="):
			opts.url = strings.TrimSpace(strings.TrimPrefix(a, "--url="))
		case a == "--token" || a == "-t":
			if i+1 >= len(args) {
				return "", opts, errors.New("--token requires a bearer token")
			}
			i++
			opts.token = strings.TrimSpace(args[i])
		case strings.HasPrefix(a, "--token="):
			opts.token = strings.TrimSpace(strings.TrimPrefix(a, "--token="))
		case a == "--gl" || a == "--country":
			if i+1 >= len(args) {
				return "", opts, errors.New("--gl requires a 2-letter country code (e.g. us)")
			}
			i++
			opts.gl = strings.TrimSpace(args[i])
		case strings.HasPrefix(a, "--gl="):
			opts.gl = strings.TrimSpace(strings.TrimPrefix(a, "--gl="))
		case strings.HasPrefix(a, "--country="):
			opts.gl = strings.TrimSpace(strings.TrimPrefix(a, "--country="))
		case a == "--range":
			if i+1 >= len(args) {
				return "", opts, errors.New("--range requires a timeframe (e.g. 12m, 3m, 5y)")
			}
			i++
			opts.rng = strings.TrimSpace(args[i])
		case strings.HasPrefix(a, "--range="):
			opts.rng = strings.TrimSpace(strings.TrimPrefix(a, "--range="))
		case a == "--review":
			opts.review = true
		case a == "--az" || a == "--alphabet":
			opts.alphabet = true
		case a == "--fresh" || a == "--no-cache":
			opts.fresh = true
		case a == "--status":
			if i+1 >= len(args) {
				return "", opts, errors.New("--status requires todo|submitted|live|skipped")
			}
			i++
			opts.status = strings.TrimSpace(args[i])
		case strings.HasPrefix(a, "--status="):
			opts.status = strings.TrimSpace(strings.TrimPrefix(a, "--status="))
		case a == "--note":
			if i+1 >= len(args) {
				return "", opts, errors.New("--note requires text")
			}
			i++
			opts.note = strings.TrimSpace(args[i])
		case strings.HasPrefix(a, "--note="):
			opts.note = strings.TrimSpace(strings.TrimPrefix(a, "--note="))
		case a == "-h" || a == "--help":
			return "help", opts, nil
		case strings.HasPrefix(a, "-"):
			return "", opts, fmt.Errorf("unknown flag %q", a)
		default:
			if cmd == "" {
				cmd = a
			} else {
				opts.rest = append(opts.rest, a)
			}
		}
	}
	return cmd, opts, nil
}

func printHelp(w io.Writer) {
	fmt.Fprint(w, `sitemoment — SiteMoment local fast CLI (direct sitemoment.db, low-token)

Usage:
  sitemoment sites                                        List all sites with key KPIs and repo paths
  sitemoment brief    [--site H] [--days 28]              Compact full-funnel brief (GSC+GA4+CF+PSI+Health+Top actions)
  sitemoment queue    [--site H | --all]                  Prioritized optimization queue (single site or full matrix)
  sitemoment search   [--site H] [--days 28]              Top queries, 8–20 striking queries, low-CTR pages
  sitemoment traffic  [--site H] [--days 28]              GA4 landings/dwell, Cloudflare edge stats, PageSpeed mobile
  sitemoment page <url> [--site H]                        Cross-source single-URL inspection (GSC+GA4+PSI+Crawl)
  sitemoment health   [--site H]                          Latest crawl score and open SEO issues
  sitemoment outreach [--site H]                          Domain outreach workspace path & file counts
  sitemoment check <url>                                  Live HTTP/HTML check (supports http://127.0.0.1:... local dev)
  sitemoment mxdp spec                                    Print MXDP/1 protocol spec expected by SiteMoment
  sitemoment mxdp status  [--site H]                      Show current MXDP binding & synced counts
  sitemoment mxdp connect --url <base> --token <tok> [-s H] Verify manifest, save token in Keychain & bind site
  sitemoment seo connect                                  Sign in to SiteMoment through the desktop app
  sitemoment seo balance                                  SiteMoment sign-in, plan & monthly credits (through running app)
  sitemoment kw suggest <seed> [--az] [--gl us]           FREE Google Autocomplete long-tail expansion (7d cache)
  sitemoment kw lookup <w1> [w2 ...] [--site H] [--gl us] Bulk Volume/KD/CPC via SiteMoment relay (30d cache, writes back to site)
  sitemoment kw search <query> [--gl us] [--limit 30]     Search known keyword index via SiteMoment relay (14d cache)
  sitemoment kw kd <keyword> [--gl us]                    Full 哥飞 KD analysis (2 credits, 30d cache)
  sitemoment kw ideas <seed> [--gl us] [--limit 30]       Keyword ideas expansion via SiteMoment relay (14d cache)
  sitemoment kw competitor <domain> [--gl us] [--limit 50] Competitor ranking keywords via SiteMoment relay (14d cache)
  sitemoment serp <query> [--gl us] [--review]            Google SERP via SiteMoment relay (--review for 首页点评)
  sitemoment trends <keyword> [--range 12m]               Google Trends curve & verdict via SiteMoment relay (7d cache)
  sitemoment backlinks list [--site H]                    Show Top 20 cold-start directory progress for site
  sitemoment backlinks kit [--site H]                     Show reusable submission kit (tagline/bio/categories)
  sitemoment backlinks set <name> --status S [--url U] [--note N] [--site H]  Update directory status
  sitemoment backlinks verify [--site H]                  Verify all submitted listing URLs (live + dofollow/nofollow)

Flags:
  -s, --site <host>   Target site (auto-detected from .sitemoment, repoPath, or sites/<host>/)
  -d, --days <n>      Date window: 7, 28 (default), or 90
  -n, --limit <n>     Max rows per table (default 15, max 100)
  -a, --all           All sites (for queue)
  -j, --json          Output compact JSON instead of Markdown tables
  --gl <cc>           Country code for keyword/SERP lookups (default: us)
  --review            Run SiteMoment serp_review (首页逐位点评) instead of raw SERP
  --az                Expand Google Suggest with a..z suffixes (free)
  --fresh             Bypass local SQLite cache and fetch fresh upstream data
`)
}

func dispatch(ctx context.Context, st *store.Store, dataDir, cwd, cmd string, opts options, w io.Writer) error {
	switch cmd {
	case "sites":
		return cmdSites(ctx, st, opts, w)
	case "brief":
		site, err := resolveSite(ctx, st, dataDir, cwd, opts.site)
		if err != nil {
			return err
		}
		return cmdBrief(ctx, st, site, opts, w)
	case "queue":
		if opts.allSites {
			return cmdMatrixQueue(ctx, st, opts, w)
		}
		site, err := resolveSite(ctx, st, dataDir, cwd, opts.site)
		if err != nil {
			// If no site could be inferred from cwd and --site wasn't given, fall back to matrix queue.
			if opts.site == "" {
				return cmdMatrixQueue(ctx, st, opts, w)
			}
			return err
		}
		return cmdSiteQueue(ctx, st, site, opts, w)
	case "search":
		site, err := resolveSite(ctx, st, dataDir, cwd, opts.site)
		if err != nil {
			return err
		}
		return cmdSearch(ctx, st, site, opts, w)
	case "traffic":
		site, err := resolveSite(ctx, st, dataDir, cwd, opts.site)
		if err != nil {
			return err
		}
		return cmdTraffic(ctx, st, site, opts, w)
	case "page":
		if len(opts.rest) == 0 {
			return errors.New("usage: sitemoment page <url-or-path> [--site <host>]")
		}
		rawTarget := opts.rest[0]
		hint := opts.site
		if hint == "" && strings.HasPrefix(rawTarget, "http") {
			if u, perr := url.Parse(rawTarget); perr == nil && u.Hostname() != "" {
				hint = u.Hostname()
			}
		}
		site, err := resolveSite(ctx, st, dataDir, cwd, hint)
		if err != nil {
			return err
		}
		return cmdPage(ctx, st, site, rawTarget, opts, w)
	case "health":
		site, err := resolveSite(ctx, st, dataDir, cwd, opts.site)
		if err != nil {
			return err
		}
		return cmdHealth(ctx, st, site, opts, w)
	case "outreach":
		site, err := resolveSite(ctx, st, dataDir, cwd, opts.site)
		if err != nil {
			return err
		}
		return cmdOutreach(dataDir, site, opts, w)
	case "check":
		if len(opts.rest) == 0 {
			return errors.New("usage: sitemoment check <url>")
		}
		return cmdCheck(ctx, opts.rest[0], opts, w)
	case "mxdp":
		return cmdMXDP(ctx, st, dataDir, cwd, opts, w)
	case "seo":
		return cmdSEO(ctx, st, dataDir, opts, w)
	case "kw", "keywords":
		return cmdKW(ctx, st, dataDir, cwd, opts, w)
	case "serp":
		return cmdSERP(ctx, st, dataDir, opts, w)
	case "trends":
		return cmdTrends(ctx, st, dataDir, opts, w)
	case "backlinks", "bl":
		return cmdBacklinks(ctx, st, dataDir, cwd, opts, w)
	default:
		return fmt.Errorf("unknown command %q (run `sitemoment help`)", cmd)
	}
}

func resolveSite(ctx context.Context, st *store.Store, dataDir, cwd, explicit string) (store.Site, error) {
	sites, err := st.Sites(ctx)
	if err != nil {
		return store.Site{}, err
	}
	if len(sites) == 0 {
		return store.Site{}, errors.New("SiteMoment 中还没有添加站点")
	}
	matchHost := func(h string) (store.Site, bool) {
		h = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(h), "www."))
		if h == "" {
			return store.Site{}, false
		}
		for _, s := range sites {
			sh := strings.ToLower(strings.TrimPrefix(s.Host, "www."))
			if sh == h {
				return s, true
			}
		}
		for _, s := range sites {
			if strings.Contains(strings.ToLower(s.Host), h) {
				return s, true
			}
		}
		return store.Site{}, false
	}

	if explicit != "" {
		if s, ok := matchHost(explicit); ok {
			return s, nil
		}
		return store.Site{}, fmt.Errorf("未找到站点 %q（可用 `sitemoment sites` 查看全部站点）", explicit)
	}

	// 1. Walk upward from cwd for .sitemoment marker file.
	if cwd != "" {
		cur := cwd
		for {
			marker := filepath.Join(cur, ".sitemoment")
			if raw, rerr := os.ReadFile(marker); rerr == nil {
				if host := strings.TrimSpace(string(raw)); host != "" {
					if s, ok := matchHost(host); ok {
						return s, nil
					}
				}
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}

	// 2. Match cwd against bound repoPath (deepest prefix wins).
	if cwd != "" {
		cleanCwd := evalClean(cwd)
		var best store.Site
		bestLen := 0
		for _, s := range sites {
			if s.RepoPath == "" {
				continue
			}
			rp := evalClean(s.RepoPath)
			if cleanCwd == rp || strings.HasPrefix(cleanCwd, rp+string(filepath.Separator)) {
				if len(rp) > bestLen {
					best = s
					bestLen = len(rp)
				}
			}
		}
		if bestLen > 0 {
			return best, nil
		}
	}

	// 3. Match cwd under <dataDir>/sites/<host>/...
	if cwd != "" && dataDir != "" {
		sitesRoot := evalClean(filepath.Join(dataDir, "sites"))
		cleanCwd := evalClean(cwd)
		if rel, rerr := filepath.Rel(sitesRoot, cleanCwd); rerr == nil && !strings.HasPrefix(rel, "..") {
			seg := strings.Split(rel, string(filepath.Separator))[0]
			if s, ok := matchHost(seg); ok {
				return s, nil
			}
		}
	}

	if len(sites) == 1 {
		return sites[0], nil
	}
	hosts := make([]string, 0, len(sites))
	for _, s := range sites {
		hosts = append(hosts, s.Host)
	}
	return store.Site{}, fmt.Errorf("无法从当前目录识别站点，请加 --site <域名>（可选：%s）", strings.Join(hosts, ", "))
}

func evalClean(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(r)
	}
	return filepath.Clean(p)
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func periodWindow(latest string, days int) (from, to, prevFrom, prevTo string) {
	t, err := time.Parse(store.DayLayout, latest)
	if err != nil {
		return "", "", "", ""
	}
	to = latest
	from = t.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
	pt := t.AddDate(0, 0, -days)
	prevTo = pt.Format(store.DayLayout)
	prevFrom = pt.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
	return
}

func cmdSites(ctx context.Context, st *store.Store, opts options, w io.Writer) error {
	sites, err := st.Sites(ctx)
	if err != nil {
		return err
	}
	healths, _ := st.SiteHealths(ctx)
	hMap := map[int64]store.SiteHealth{}
	for _, h := range healths {
		hMap[h.SiteID] = h
	}
	type row struct {
		Host       string  `json:"host"`
		Clicks     float64 `json:"clicks"`
		Sessions   float64 `json:"sessions"`
		DwellSec   float64 `json:"dwellSec"`
		Health     int     `json:"health"`
		P0         int     `json:"p0"`
		CFCachePct float64 `json:"cfCachePct"`
		RepoPath   string  `json:"repoPath"`
	}
	rows := make([]row, 0, len(sites))
	for _, s := range sites {
		r := row{Host: s.Host, RepoPath: s.RepoPath, Health: -1}
		if h, ok := hMap[s.ID]; ok {
			r.Health = h.Score
			r.P0 = h.P0
		}
		if latest, lerr := st.LatestDay(ctx, s.ID, "gsc", "date"); lerr == nil && latest != "" {
			from, to, _, _ := periodWindow(latest, opts.days)
			pts, _ := st.GSCDaily(ctx, s.ID, from, to)
			for _, p := range pts {
				r.Clicks += p.Clicks
			}
		}
		if latest, lerr := st.LatestDay(ctx, s.ID, "ga", "date"); lerr == nil && latest != "" {
			from, to, _, _ := periodWindow(latest, opts.days)
			ga, _ := st.GATotals(ctx, s.ID, from, to)
			r.Sessions = ga.Sessions
			if ga.Sessions > 0 {
				r.DwellSec = math.Round((ga.EngagementSeconds/ga.Sessions)*10) / 10
			}
		}
		if s.CFZoneID != "" {
			if latest, lerr := st.LatestCFDay(ctx, s.ID); lerr == nil && latest != "" {
				from, to, _, _ := periodWindow(latest, opts.days)
				cfRows, _ := st.CFDailyRange(ctx, s.ID, from, to)
				var reqs, cached int64
				for _, cr := range cfRows {
					reqs += cr.Requests
					cached += cr.CachedRequests
				}
				if reqs > 0 {
					r.CFCachePct = math.Round(float64(cached)/float64(reqs)*1000) / 10
				}
			}
		}
		rows = append(rows, r)
	}
	if opts.asJSON {
		return writeJSON(w, map[string]any{"days": opts.days, "sites": rows})
	}
	fmt.Fprintf(w, "# Sites (%dd)\n", opts.days)
	fmt.Fprintln(w, "host | gsc_clicks | ga_sessions | dwell_s | health | cf_cache | repo")
	for _, r := range rows {
		hStr := "-"
		if r.Health >= 0 {
			hStr = fmt.Sprintf("%d(P0:%d)", r.Health, r.P0)
		}
		cfStr := "-"
		if r.CFCachePct > 0 {
			cfStr = fmt.Sprintf("%.1f%%", r.CFCachePct)
		}
		repo := r.RepoPath
		if repo == "" {
			repo = "-"
		}
		fmt.Fprintf(w, "%s | %.0f | %.0f | %.1fs | %s | %s | %s\n",
			r.Host, r.Clicks, r.Sessions, r.DwellSec, hStr, cfStr, repo)
	}
	return nil
}

func cmdBrief(ctx context.Context, st *store.Store, site store.Site, opts options, w io.Writer) error {
	gs := &app.GrowthService{Store: st}
	sg, _ := gs.Site(ctx, site.ID, opts.days)

	var gscClicks, gscPrevClicks, gscImps float64
	var gscRange string
	if latest, err := st.LatestDay(ctx, site.ID, "gsc", "date"); err == nil && latest != "" {
		from, to, pf, pt := periodWindow(latest, opts.days)
		gscRange = from + ".." + to
		cur, _ := st.GSCDaily(ctx, site.ID, from, to)
		prev, _ := st.GSCDaily(ctx, site.ID, pf, pt)
		for _, p := range cur {
			gscClicks += p.Clicks
			gscImps += p.Impressions
		}
		for _, p := range prev {
			gscPrevClicks += p.Clicks
		}
	}

	var gaSessions, gaDwell, gaBounce float64
	if latest, err := st.LatestDay(ctx, site.ID, "ga", "date"); err == nil && latest != "" {
		from, to, _, _ := periodWindow(latest, opts.days)
		ga, _ := st.GATotals(ctx, site.ID, from, to)
		gaSessions = ga.Sessions
		if ga.Sessions > 0 {
			gaDwell = ga.EngagementSeconds / ga.Sessions
			gaBounce = math.Max(0, 1-ga.EngagedSessions/ga.Sessions)
		}
	}

	var cfReqs, cfCached, cf4xx, cf5xx int64
	if site.CFZoneID != "" {
		if latest, err := st.LatestCFDay(ctx, site.ID); err == nil && latest != "" {
			from, to, _, _ := periodWindow(latest, opts.days)
			cfRows, _ := st.CFDailyRange(ctx, site.ID, from, to)
			for _, cr := range cfRows {
				cfReqs += cr.Requests
				cfCached += cr.CachedRequests
				cf4xx += cr.Status4xx
				cf5xx += cr.Status5xx
			}
		}
	}

	psiReps, _ := st.LatestPSIReports(ctx, site.ID, "mobile")
	crawl, crawlErr := st.LatestCrawl(ctx, site.ID)

	if opts.asJSON {
		return writeJSON(w, map[string]any{
			"site": site.Host, "repoPath": site.RepoPath, "days": opts.days,
			"gsc":        map[string]any{"range": gscRange, "clicks": gscClicks, "prevClicks": gscPrevClicks, "impressions": gscImps},
			"ga4":        map[string]any{"sessions": gaSessions, "dwellSec": math.Round(gaDwell*10) / 10, "bouncePct": math.Round(gaBounce*1000) / 10},
			"cloudflare": map[string]any{"requests": cfReqs, "cached": cfCached, "status4xx": cf4xx, "status5xx": cf5xx},
			"psiMobile":  psiReps,
			"health":     crawl,
			"topActions": sg.Actions[:min(len(sg.Actions), 8)],
		})
	}

	fmt.Fprintf(w, "# %s (%dd)\n", site.Host, opts.days)
	if site.RepoPath != "" {
		fmt.Fprintf(w, "repo: %s\n", site.RepoPath)
	}
	if gscRange != "" {
		ctr := 0.0
		if gscImps > 0 {
			ctr = gscClicks / gscImps * 100
		}
		fmt.Fprintf(w, "GSC (%s): clicks %.0f (prev %.0f) | imps %.0f | CTR %.2f%%\n",
			gscRange, gscClicks, gscPrevClicks, gscImps, ctr)
	}
	if gaSessions > 0 {
		fmt.Fprintf(w, "GA4: sessions %.0f | avg_dwell %.1fs | bounce %.1f%%\n",
			gaSessions, gaDwell, gaBounce*100)
	}
	if cfReqs > 0 {
		fmt.Fprintf(w, "Cloudflare: reqs %d | cache %.1f%% | 4xx %.1f%% (%d) | 5xx %d\n",
			cfReqs, float64(cfCached)/float64(cfReqs)*100, float64(cf4xx)/float64(cfReqs)*100, cf4xx, cf5xx)
	}
	if len(psiReps) > 0 {
		p := psiReps[0]
		lcp := p.LCPMs
		if p.CrUXLCPMs > 0 {
			lcp = p.CrUXLCPMs
		}
		fmt.Fprintf(w, "PSI(mobile %s): perf %d | LCP %.2fs | TTFB %dms | CLS %.3f\n",
			p.URL, p.PerfScore, lcp/1000, int(p.TTFBMs), p.CLS)
	}
	if crawlErr == nil {
		fmt.Fprintf(w, "Health: score %d | P0:%d P1:%d P2:%d | pages %d\n",
			crawl.Score, crawl.P0, crawl.P1, crawl.P2, crawl.Pages)
	}
	if len(sg.Actions) > 0 {
		fmt.Fprintln(w, "\nTop actions:")
		for i, a := range sg.Actions[:min(len(sg.Actions), 6)] {
			fmt.Fprintf(w, "%d. [%s/%s] %s — %s\n", i+1, a.Priority, a.Kind, a.Title, a.Detail)
		}
	}
	return nil
}

func cmdSiteQueue(ctx context.Context, st *store.Store, site store.Site, opts options, w io.Writer) error {
	gs := &app.GrowthService{Store: st}
	sg, err := gs.Site(ctx, site.ID, opts.days)
	if err != nil {
		return err
	}
	items := sg.Actions
	if len(items) > opts.limit {
		items = items[:opts.limit]
	}
	if opts.asJSON {
		return writeJSON(w, map[string]any{"site": site.Host, "repoPath": site.RepoPath, "items": items})
	}
	fmt.Fprintf(w, "# Queue: %s (%dd, %d items)\n", site.Host, opts.days, len(items))
	for i, a := range items {
		fmt.Fprintf(w, "%d. [%s/%s] %s | %s", i+1, a.Priority, a.Kind, a.Title, a.Detail)
		if a.Target != "" {
			fmt.Fprintf(w, " | target=%s", a.Target)
		}
		fmt.Fprintln(w)
	}
	return nil
}

func cmdMatrixQueue(ctx context.Context, st *store.Store, opts options, w io.Writer) error {
	gs := &app.GrowthService{Store: st}
	items, err := gs.Portfolio(ctx, opts.days)
	if err != nil {
		return err
	}
	if len(items) > opts.limit {
		items = items[:opts.limit]
	}
	sites, _ := st.Sites(ctx)
	repoBySite := map[int64]string{}
	for _, s := range sites {
		repoBySite[s.ID] = s.RepoPath
	}
	if opts.asJSON {
		return writeJSON(w, map[string]any{"days": opts.days, "items": items})
	}
	fmt.Fprintf(w, "# Matrix Queue (%dd, top %d)\n", opts.days, len(items))
	for i, a := range items {
		repo := repoBySite[a.SiteID]
		if repo == "" {
			repo = "-"
		}
		fmt.Fprintf(w, "%d. [%s/%s] %s: %s — %s (repo: %s)\n",
			i+1, a.Priority, a.Kind, a.Host, a.Title, a.Detail, repo)
	}
	return nil
}

func cmdSearch(ctx context.Context, st *store.Store, site store.Site, opts options, w io.Writer) error {
	latest, err := st.LatestDay(ctx, site.ID, "gsc", "date")
	if err != nil || latest == "" {
		return fmt.Errorf("%s 暂无 GSC 搜索数据", site.Host)
	}
	from, to, pf, pt := periodWindow(latest, opts.days)
	topQ, _ := st.GSCQuery(ctx, store.FactQuery{SiteID: site.ID, Dim: "query", From: from, To: to, Limit: opts.limit})
	striking, _ := st.StrikingQueries(ctx, site.ID, from, to, pf, pt, min(opts.limit, 10))
	lowCTR, _ := st.LowCTRPages(ctx, site.ID, from, to, pf, pt, min(opts.limit, 10))
	if opts.asJSON {
		return writeJSON(w, map[string]any{"site": site.Host, "from": from, "to": to, "topQueries": topQ, "striking": striking, "lowCtrPages": lowCTR})
	}
	fmt.Fprintf(w, "# Search: %s (%s..%s)\n", site.Host, from, to)
	fmt.Fprintln(w, "## Top queries (query | clicks | imps | ctr | pos)")
	for _, q := range topQ {
		fmt.Fprintf(w, "%s | %.0f | %.0f | %.1f%% | %.1f\n", q.Key, q.Clicks, q.Impressions, q.CTR*100, q.Position)
	}
	if len(striking) > 0 {
		fmt.Fprintln(w, "\n## Striking 8-20 (query | imps | pos | clicks)")
		for _, s := range striking {
			fmt.Fprintf(w, "%s | %.0f | %.1f | %.0f\n", s.Query, s.Impressions, s.Position, s.Clicks)
		}
	}
	if len(lowCTR) > 0 {
		fmt.Fprintln(w, "\n## Low-CTR pages (url | imps | ctr | pos)")
		for _, p := range lowCTR {
			fmt.Fprintf(w, "%s | %.0f | %.1f%% | %.1f\n", p.Page, p.Impressions, p.CTR*100, p.Position)
		}
	}
	return nil
}

func cmdTraffic(ctx context.Context, st *store.Store, site store.Site, opts options, w io.Writer) error {
	var landings []store.GATrafficRow
	var lowDwell []store.LowDwellItem
	if latest, err := st.LatestDay(ctx, site.ID, "ga", "date"); err == nil && latest != "" {
		from, to, pf, pt := periodWindow(latest, opts.days)
		landings, _ = st.GATraffic(ctx, site.ID, "landing", from, to, pf, pt)
		if len(landings) > opts.limit {
			landings = landings[:opts.limit]
		}
		lowDwell, _ = st.LowDwellLandings(ctx, site.ID, from, to, pf, pt, min(opts.limit, 10))
	}
	psiReps, _ := st.LatestPSIReports(ctx, site.ID, "mobile")
	var cfRows []store.CFDailyRow
	if site.CFZoneID != "" {
		if latest, err := st.LatestCFDay(ctx, site.ID); err == nil && latest != "" {
			from, to, _, _ := periodWindow(latest, opts.days)
			cfRows, _ = st.CFDailyRange(ctx, site.ID, from, to)
		}
	}
	if opts.asJSON {
		return writeJSON(w, map[string]any{"site": site.Host, "days": opts.days, "landings": landings, "lowDwell": lowDwell, "psiMobile": psiReps, "cloudflareDays": len(cfRows)})
	}
	fmt.Fprintf(w, "# Traffic & Perf: %s (%dd)\n", site.Host, opts.days)
	if len(landings) > 0 {
		fmt.Fprintln(w, "## GA4 Top Landings (path | sessions | dwell_s | bounce | key_events)")
		for _, r := range landings {
			fmt.Fprintf(w, "%s | %.0f | %.1fs | %.1f%% | %.0f\n", r.Key, r.Sessions, r.AvgEngagementSeconds, r.BounceRate*100, r.KeyEvents)
		}
	}
	if len(lowDwell) > 0 {
		fmt.Fprintln(w, "\n## Low-Dwell Landings (path | sessions | dwell_s | bounce)")
		for _, r := range lowDwell {
			fmt.Fprintf(w, "%s | %.0f | %.1fs | %.1f%%\n", r.Path, r.Sessions, r.AvgEngagementSeconds, r.BounceRate*100)
		}
	}
	if len(psiReps) > 0 {
		fmt.Fprintln(w, "\n## PageSpeed Mobile (url | perf | LCP_s | TTFB_ms | CLS)")
		for _, p := range psiReps[:min(len(psiReps), opts.limit)] {
			lcp := p.LCPMs
			if p.CrUXLCPMs > 0 {
				lcp = p.CrUXLCPMs
			}
			fmt.Fprintf(w, "%s | %d | %.2fs | %dms | %.3f\n", p.URL, p.PerfScore, lcp/1000, int(p.TTFBMs), p.CLS)
		}
	}
	return nil
}

func cmdPage(ctx context.Context, st *store.Store, site store.Site, target string, opts options, w io.Writer) error {
	gs := &app.GrowthService{Store: st}
	info, err := gs.InspectURL(ctx, site.ID, target, opts.days)
	if err != nil {
		return err
	}
	if opts.asJSON {
		return writeJSON(w, info)
	}
	fmt.Fprintf(w, "# Page: %s (%dd)\n", info.URL, info.Days)
	if info.RepoPath != "" {
		fmt.Fprintf(w, "repo: %s\n", info.RepoPath)
	}
	fmt.Fprintf(w, "GSC: clicks %.0f | imps %.0f | CTR %.2f%% | pos %.1f\n",
		info.GSCClicks, info.GSCImps, info.GSCCTR*100, info.GSCPos)
	fmt.Fprintf(w, "GA4: sessions %.0f | dwell %.1fs | eng %.1f%% | bounce %.1f%% | key_events %.0f\n",
		info.GASessions, info.GADwellSec, info.GAEngRate*100, info.GABounce*100, info.GAKeyEv)
	if info.PSI != nil {
		lcp := info.PSI.LCPMs
		if info.PSI.CrUXLCPMs > 0 {
			lcp = info.PSI.CrUXLCPMs
		}
		fmt.Fprintf(w, "PSI(mobile): perf %d | LCP %.2fs | TTFB %dms | CLS %.3f\n",
			info.PSI.PerfScore, lcp/1000, int(info.PSI.TTFBMs), info.PSI.CLS)
	}
	if info.Crawl != nil {
		fmt.Fprintf(w, "Crawl: HTTP %d | title=%q | internal_links=%d | noindex=%v\n",
			info.Crawl.Status, info.Crawl.Title, info.Crawl.InternalLinks, info.Crawl.Noindex)
	}
	if len(info.Issues) > 0 {
		fmt.Fprintf(w, "Issues: %s\n", strings.Join(info.Issues, " ; "))
	}
	return nil
}

func cmdHealth(ctx context.Context, st *store.Store, site store.Site, opts options, w io.Writer) error {
	cr, err := st.LatestCrawl(ctx, site.ID)
	if err != nil {
		return fmt.Errorf("%s 还没有体检记录", site.Host)
	}
	issues, err := st.CrawlIssues(ctx, cr.ID)
	if err != nil {
		return err
	}
	if opts.asJSON {
		return writeJSON(w, map[string]any{"site": site.Host, "crawl": cr, "issues": issues[:min(len(issues), opts.limit)]})
	}
	fmt.Fprintf(w, "# Health: %s (score %d | P0:%d P1:%d P2:%d | pages %d)\n",
		site.Host, cr.Score, cr.P0, cr.P1, cr.P2, cr.Pages)
	for i, is := range issues[:min(len(issues), opts.limit)] {
		title, _ := health.Text(is.Code, is.Title, is.Detail)
		sample := ""
		if len(is.URLs) > 0 {
			sample = " | e.g. " + is.URLs[0]
		}
		fmt.Fprintf(w, "%d. [%s] %s (%d urls)%s\n", i+1, strings.ToUpper(is.Severity), title, len(is.URLs), sample)
	}
	return nil
}

func cmdOutreach(dataDir string, site store.Site, opts options, w io.Writer) error {
	dir := filepath.Join(dataDir, "sites", sanitizeHost(site.Host), "outreach")
	countMD := func(sub string) int {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if err != nil {
			return 0
		}
		n := 0
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), ".") {
				n++
			}
		}
		return n
	}
	info := map[string]any{
		"site":      site.Host,
		"dir":       dir,
		"exists":    fileExists(filepath.Join(dir, "contacts.ktable")),
		"people":    countMD("people"),
		"drafts":    countMD("drafts"),
		"memory":    countMD("memory"),
		"campaigns": countMD("campaigns"),
	}
	if opts.asJSON {
		return writeJSON(w, info)
	}
	fmt.Fprintf(w, "# Outreach: %s\ndir: %s\npeople: %d | drafts: %d | memory: %d | campaigns: %d\n",
		site.Host, dir, info["people"], info["drafts"], info["memory"], info["campaigns"])
	return nil
}

func cmdCheck(ctx context.Context, rawURL string, opts options, w io.Writer) error {
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		rawURL = "https://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid URL: %s", rawURL)
	}
	cfg := rank.DefaultFetcherConfig()
	cfg.Proxy = netproxy.New().Proxy
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		cfg.AllowLoopback = true
	}
	fetcher := rank.NewFetcher(cfg)
	start := time.Now()
	checked, err := health.CheckURL(ctx, fetcher, rawURL, nil)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return err
	}
	if opts.asJSON {
		return writeJSON(w, map[string]any{"url": rawURL, "latencyMs": elapsed, "result": checked})
	}
	if checked.Page == nil {
		fmt.Fprintf(w, "CHECK (%dms) %s: no HTML page returned (issues=%d)\n", elapsed, rawURL, len(checked.Issues))
		for i, is := range checked.Issues {
			title, _ := health.Text(is.Code, is.Title, is.Detail)
			fmt.Fprintf(w, "  issue %d. [%s] %s\n", i+1, strings.ToUpper(is.Severity), title)
		}
		return nil
	}
	p := checked.Page
	fmt.Fprintf(w, "HTTP %d (%dms) %s\ntitle(%d): %s\ncanonical: %s | noindex: %v | links: %d\n",
		p.Status, elapsed, p.URL, len([]rune(p.Title)), p.Title, p.Canonical, p.Noindex, p.InternalLinks)
	for i, is := range checked.Issues {
		title, _ := health.Text(is.Code, is.Title, is.Detail)
		fmt.Fprintf(w, "  issue %d. [%s] %s\n", i+1, strings.ToUpper(is.Severity), title)
	}
	return nil
}

func cmdMXDP(ctx context.Context, st *store.Store, dataDir, cwd string, opts options, w io.Writer) error {
	sub := "spec"
	if len(opts.rest) > 0 {
		sub = strings.ToLower(strings.TrimSpace(opts.rest[0]))
	}
	switch sub {
	case "spec":
		fmt.Fprint(w, `# SiteMoment MXDP/1 Spec
Protocol: mxdp/1 (read-only product telemetry pulled by SiteMoment Desktop)
Base URL: https://<your-domain>/mxdp/v1  (local dev: http://localhost:<port>/mxdp/v1)
Auth:     Authorization: Bearer <token>

Scopes (token permissions):
  - people : unlocks /people (registered users) and /events (user events) -> feeds Product + Outreach
  - ops    : unlocks /errors (app errors), /requests (route 5xx/p95), /ai (AI route usage)

Required endpoint:
  GET /mxdp/v1/manifest
  -> {
       "protocol": "mxdp/1",
       "generated_at": 1700000000,
       "product": { "id": "<slug>", "name": "<Name>", "url": "https://<host>", "release": "<git-sha>", "repository": "<repo>", "source_root": "", "timezone": "UTC", "retention_days": 90 },
       "scopes": ["people", "ops"],
       "resources": [ { "name": "people" }, { "name": "events" }, { "name": "errors" }, { "name": "requests" }, { "name": "ai" } ]
     }

Connect into SiteMoment Desktop (saves token to Keychain & binds site):
  sitemoment mxdp connect --site <host> --url https://<host>/mxdp/v1 --token <token>
`)
		return nil

	case "status":
		site, err := resolveSite(ctx, st, dataDir, cwd, opts.site)
		if err != nil {
			return err
		}
		ps := &app.ProductService{Store: st}
		info, err := ps.Info(ctx, site.ID)
		if err != nil {
			return err
		}
		if opts.asJSON {
			return writeJSON(w, map[string]any{
				"site":      site.Host,
				"bound":     info.Bound,
				"base":      info.Base,
				"resources": info.Resources,
				"syncedAt":  info.SyncedAt,
				"counts":    info.Counts,
			})
		}
		if !info.Bound {
			fmt.Fprintf(w, "# MXDP: %s — NOT BOUND\nConnect with: sitemoment mxdp connect --site %s --url https://%s/mxdp/v1 --token <token>\n", site.Host, site.Host, site.Host)
			return nil
		}
		fmt.Fprintf(w, "# MXDP: %s — BOUND\nbase: %s\nresources: %s\ncounts: people=%d events=%d errors=%d requests=%d ai=%d\n",
			site.Host, info.Base, strings.Join(info.Resources, ","),
			info.Counts.People, info.Counts.Events, info.Counts.Errors, info.Counts.Requests, info.Counts.AI)
		return nil

	case "connect":
		if opts.url == "" || opts.token == "" {
			return errors.New("usage: sitemoment mxdp connect --url <https://host/mxdp/v1> --token <token> [--site <host>]")
		}
		hint := opts.site
		if hint == "" {
			if u, perr := url.Parse(opts.url); perr == nil && u.Hostname() != "" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
				hint = u.Hostname()
			}
		}
		site, err := resolveSite(ctx, st, dataDir, cwd, hint)
		if err != nil {
			return err
		}
		ps := &app.ProductService{
			Store:   st,
			Secrets: secret.Keyring{Service: "SiteMoment"},
			HTTP:    netproxy.New().Client(30 * time.Second),
		}
		info, err := ps.Connect(ctx, site.ID, opts.url, opts.token)
		if err != nil {
			return err
		}
		if opts.asJSON {
			return writeJSON(w, map[string]any{"ok": true, "site": site.Host, "info": info})
		}
		fmt.Fprintf(w, "OK: connected %s to %s (resources: %s). Token saved in macOS Keychain.\n",
			site.Host, info.Base, strings.Join(info.Resources, ", "))
		return nil

	default:
		return fmt.Errorf("unknown mxdp subcommand %q (use: spec | status | connect)", sub)
	}
}

func newSEOService(st *store.Store, dataDir string) *app.SEOAPIService {
	proxy := netproxy.New()
	return &app.SEOAPIService{
		Store:         st,
		Cloud:         &relayClient{dir: dataDir},
		SuggestClient: webdata.NewSuggest(webdata.DefaultSuggestURL, webdata.WithProxy(proxy.Proxy)),
	}
}

func cmdSEO(ctx context.Context, st *store.Store, dataDir string, opts options, w io.Writer) error {
	sub := "balance"
	if len(opts.rest) > 0 {
		sub = strings.ToLower(strings.TrimSpace(opts.rest[0]))
	}
	svc := newSEOService(st, dataDir)
	switch sub {
	case "connect", "balance", "status":
		if sub == "connect" {
			var me cloud.Me
			if err := (&relayClient{dir: dataDir}).call(ctx, "connect", "", nil, &me); err != nil {
				return err
			}
		}
		stInfo, err := svc.CheckBalance(ctx)
		if err != nil {
			return err
		}
		if opts.asJSON {
			return writeJSON(w, stInfo)
		}
		fmt.Fprintf(w, "# SiteMoment SEO 数据中转\nsigned in: %v | plan: %s\n本月积分 (%s): 已用 %g / %g\n", stInfo.SignedIn, stInfo.Plan, stInfo.CreditsMonth, stInfo.CreditsUsed, stInfo.CreditsLimit)
		if !stInfo.SignedIn {
			fmt.Fprintln(w, "登录 SiteMoment 后可用：设置 → SiteMoment 账号，或 sitemoment seo connect")
		}
		for _, tool := range stInfo.Tools {
			fmt.Fprintf(w, "%s: 最多 %g 积分（缓存免费）\n", tool.Label, tool.MaxCredits)
		}
		fmt.Fprintln(w, "PageSpeed: 免费；Google Suggest: 本机免费，无需登录")
		return nil
	default:
		return fmt.Errorf("unknown seo subcommand %q (use: connect | balance | status)", sub)
	}
}

func cmdKW(ctx context.Context, st *store.Store, dataDir, cwd string, opts options, w io.Writer) error {
	if len(opts.rest) == 0 {
		return errors.New("usage: sitemoment kw <suggest|lookup|search|kd|ideas|competitor> <args...>")
	}
	sub := strings.ToLower(strings.TrimSpace(opts.rest[0]))
	args := opts.rest[1:]
	svc := newSEOService(st, dataDir)
	gl := opts.gl
	if gl == "" {
		gl = "us"
	}

	switch sub {
	case "suggest":
		if len(args) == 0 {
			return errors.New("usage: sitemoment kw suggest <seed> [--az] [--gl us]")
		}
		seed := strings.Join(args, " ")
		list, cached, err := svc.Suggest(ctx, seed, gl, opts.alphabet, opts.fresh)
		if err != nil {
			return err
		}
		if opts.asJSON {
			return writeJSON(w, map[string]any{"seed": seed, "gl": gl, "cached": cached, "suggestions": list})
		}
		tag := "live"
		if cached {
			tag = "cached"
		}
		fmt.Fprintf(w, "# Google Suggest: %q (%s, %s, free, %d items)\n", seed, gl, tag, len(list))
		for _, item := range list {
			fmt.Fprintf(w, "- %s\n", item)
		}
		return nil

	case "lookup":
		if len(args) == 0 {
			return errors.New("usage: sitemoment kw lookup <word1> [word2 ...] [--site H] [--gl us]")
		}
		var siteID int64
		siteHost := ""
		if site, err := resolveSite(ctx, st, dataDir, cwd, opts.site); err == nil {
			siteID = site.ID
			siteHost = site.Host
		} else if opts.site != "" {
			return err
		}
		res, err := svc.LookupKeywords(ctx, args, gl, siteID, opts.fresh)
		if err != nil {
			return err
		}
		if opts.asJSON {
			return writeJSON(w, res)
		}
		fmt.Fprintf(w, "# Keyword Lookup (%s, source=%s, credits=%.2f, cached=%v", res.Country, res.Source, res.Credits, res.Cached)
		if siteHost != "" {
			fmt.Fprintf(w, ", saved->%s", siteHost)
		}
		fmt.Fprintln(w, ")")
		fmt.Fprintln(w, "keyword | volume | kd | cpc | cached")
		for _, it := range res.Items {
			vol, kd, cpc := "-", "-", "-"
			if it.Volume != nil {
				vol = fmt.Sprintf("%.0f", *it.Volume)
			}
			if it.KD != nil {
				kd = fmt.Sprintf("%.0f", *it.KD)
			}
			if it.CPC != nil {
				cpc = fmt.Sprintf("$%.2f", *it.CPC)
			}
			fmt.Fprintf(w, "%s | %s | %s | %s | %v\n", it.Keyword, vol, kd, cpc, it.Cached)
		}
		return nil

	case "search":
		if len(args) == 0 {
			return errors.New("usage: sitemoment kw search <query> [--gl us] [--limit 30]")
		}
		q := strings.Join(args, " ")
		limit := opts.limit
		if limit == 15 {
			limit = 30
		}
		res, err := svc.SearchKnownKeywords(ctx, q, gl, limit, opts.fresh)
		if err != nil {
			return err
		}
		return printRawSEOResult(w, "Known Keywords: "+q, res, opts.asJSON)

	case "kd":
		if len(args) == 0 {
			return errors.New("usage: sitemoment kw kd <keyword> [--gl us]")
		}
		kw := strings.Join(args, " ")
		res, err := svc.KeywordDifficulty(ctx, kw, gl, opts.fresh)
		if err != nil {
			return err
		}
		return printRawSEOResult(w, "Keyword Difficulty: "+kw, res, opts.asJSON)

	case "ideas":
		if len(args) == 0 {
			return errors.New("usage: sitemoment kw ideas <seed> [--gl us] [--limit 30]")
		}
		seed := strings.Join(args, " ")
		limit := opts.limit
		if limit == 15 {
			limit = 30
		}
		res, err := svc.KeywordIdeas(ctx, seed, gl, limit, opts.fresh)
		if err != nil {
			return err
		}
		return printRawSEOResult(w, "Keyword Ideas: "+seed, res, opts.asJSON)

	case "competitor", "site":
		if len(args) == 0 {
			return errors.New("usage: sitemoment kw competitor <domain> [--gl us] [--limit 50]")
		}
		domain := args[0]
		limit := opts.limit
		if limit == 15 {
			limit = 50
		}
		res, err := svc.CompetitorKeywords(ctx, domain, gl, limit, opts.fresh)
		if err != nil {
			return err
		}
		return printRawSEOResult(w, "Competitor Keywords: "+domain, res, opts.asJSON)

	default:
		return fmt.Errorf("unknown kw subcommand %q (use: suggest | lookup | search | kd | ideas | competitor)", sub)
	}
}

func cmdSERP(ctx context.Context, st *store.Store, dataDir string, opts options, w io.Writer) error {
	if len(opts.rest) == 0 {
		return errors.New("usage: sitemoment serp <query> [--gl us] [--review]")
	}
	q := strings.Join(opts.rest, " ")
	gl := opts.gl
	if gl == "" {
		gl = "us"
	}
	svc := newSEOService(st, dataDir)
	res, err := svc.SERP(ctx, q, gl, opts.review, opts.fresh)
	if err != nil {
		return err
	}
	if opts.asJSON {
		return writeJSON(w, res)
	}
	if res.SERP != nil {
		fmt.Fprintf(w, "# Google SERP: %q (%s, source=%s, cached=%v, ai_overview=%v)\n",
			res.Query, res.Country, res.Source, res.Cached, res.SERP.AIOverview)
		for _, o := range res.SERP.Organic {
			fmt.Fprintf(w, "%d. [%s] %s\n   %s\n", o.Rank, o.Domain, o.Title, o.URL)
		}
		if len(res.SERP.Questions) > 0 {
			fmt.Fprintln(w, "\nPeople Also Ask:")
			for _, pq := range res.SERP.Questions {
				fmt.Fprintf(w, "- %s\n", pq)
			}
		}
		if len(res.SERP.Related) > 0 {
			fmt.Fprintln(w, "\nRelated:")
			for _, rq := range res.SERP.Related {
				fmt.Fprintf(w, "- %s\n", rq)
			}
		}
		return nil
	}
	fmt.Fprintf(w, "# SERP (%s, source=%s, review=%v, credits=%.2f, cached=%v)\n",
		res.Query, res.Source, res.Review, res.Credits, res.Cached)
	_, err = fmt.Fprintln(w, string(res.Raw))
	return err
}

func cmdTrends(ctx context.Context, st *store.Store, dataDir string, opts options, w io.Writer) error {
	if len(opts.rest) == 0 {
		return errors.New("usage: sitemoment trends <keyword> [--range 12m]")
	}
	kw := strings.Join(opts.rest, " ")
	svc := newSEOService(st, dataDir)
	res, err := svc.Trends(ctx, kw, opts.rng, opts.fresh)
	if err != nil {
		return err
	}
	return printRawSEOResult(w, "Google Trends: "+kw, res, opts.asJSON)
}

func printRawSEOResult(w io.Writer, title string, res app.RawSEOResult, asJSON bool) error {
	if asJSON {
		return writeJSON(w, res)
	}
	fmt.Fprintf(w, "# %s (source=%s, credits=%.2f, cached=%v)\n", title, res.Source, res.Credits, res.Cached)
	_, err := fmt.Fprintln(w, string(res.Data))
	return err
}

func cmdBacklinks(ctx context.Context, st *store.Store, dataDir, cwd string, opts options, w io.Writer) error {
	sub := "list"
	var args []string
	if len(opts.rest) > 0 {
		sub = strings.ToLower(strings.TrimSpace(opts.rest[0]))
		args = opts.rest[1:]
	}
	site, err := resolveSite(ctx, st, dataDir, cwd, opts.site)
	if err != nil {
		return err
	}
	svc := &app.BacklinkService{Store: st, HTTP: netproxy.New().Client(25 * time.Second)}

	switch sub {
	case "list":
		view, err := svc.Get(ctx, site.ID)
		if err != nil {
			return err
		}
		if opts.asJSON {
			return writeJSON(w, view)
		}
		fmt.Fprintf(w, "# Backlinks: %s (live %d | submitted %d | todo %d | verified_dofollow %d / total %d)\n",
			view.Host, view.Summary.Live, view.Summary.Submitted, view.Summary.Todo, view.Summary.VerifiedFollow, view.Summary.Total)
		fmt.Fprintln(w, "rank | id | name | dr | type | status | submit_url | listing_url")
		for _, it := range view.Items {
			fmt.Fprintf(w, "%d | %s | %s | %d | %s | %s | %s | %s\n",
				it.Rank, it.ID, it.Name, it.DR, it.LinkType, it.Status, it.SubmitURL, it.ListingURL)
		}
		return nil

	case "kit":
		view, err := svc.Get(ctx, site.ID)
		if err != nil {
			return err
		}
		if opts.asJSON {
			return writeJSON(w, view.Kit)
		}
		fmt.Fprintf(w, "# Submission Kit: %s\nproduct: %s\nurl: %s\ntagline: %s\nshort: %s\ncategories: %s\npricing: %s\nemail: %s\nlong:\n%s\n",
			view.Host, view.Kit.ProductName, view.Kit.SiteURL, view.Kit.Tagline, view.Kit.ShortDescription,
			view.Kit.Categories, view.Kit.Pricing, view.Kit.ContactEmail, view.Kit.LongDescription)
		return nil

	case "set":
		if len(args) == 0 {
			return errors.New("usage: sitemoment backlinks set <id-or-name> --status todo|submitted|live|skipped [--url <listing-url>] [--note <text>] [--site H]")
		}
		target := strings.Join(args, " ")
		view, err := svc.UpdateEntry(ctx, site.ID, target, opts.status, opts.url, opts.note)
		if err != nil {
			return err
		}
		if opts.asJSON {
			return writeJSON(w, view.Summary)
		}
		fmt.Fprintf(w, "OK: updated %q on %s (live %d | submitted %d | todo %d)\n",
			target, view.Host, view.Summary.Live, view.Summary.Submitted, view.Summary.Todo)
		return nil

	case "verify":
		view, err := svc.VerifyAll(ctx, site.ID)
		if err != nil {
			return err
		}
		if opts.asJSON {
			return writeJSON(w, view)
		}
		fmt.Fprintf(w, "# Verified Backlinks: %s (verified_live=%d, dofollow=%d)\n",
			view.Host, view.Summary.VerifiedLive, view.Summary.VerifiedFollow)
		for _, it := range view.Items {
			if it.ListingURL == "" {
				continue
			}
			fmt.Fprintf(w, "- %s (%s): http=%d found=%v rel=%s anchor=%q %s\n",
				it.Name, it.ListingURL, it.CheckHTTP, it.CheckFound, it.CheckRel, it.CheckAnchor, it.CheckError)
		}
		return nil

	default:
		return fmt.Errorf("unknown backlinks subcommand %q (use: list | kit | set | verify)", sub)
	}
}

func sanitizeHost(host string) string {
	host = strings.TrimSpace(host)
	var b strings.Builder
	for _, r := range host {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), ".")
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

var _ = sort.Strings
