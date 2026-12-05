// SPDX-License-Identifier: AGPL-3.0-or-later
package devbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sitemoment/sitemoment-desktop/internal/agent"
	"github.com/sitemoment/sitemoment-desktop/internal/health"
	"github.com/sitemoment/sitemoment-desktop/internal/rank"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

var ctx = context.Background()

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func fixture(t *testing.T) (*Bridge, store.Site, store.Site) {
	t.Helper()
	st, e := store.Open(filepath.Join(t.TempDir(), "test.db"))
	must(t, e)
	t.Cleanup(func() { st.Close() })
	must(t, st.Migrate(ctx))
	s, e := st.AddSite(ctx, "a.example.com", time.Now().Unix())
	must(t, e)
	other, e := st.AddSite(ctx, "b.example.com", time.Now().Unix())
	must(t, e)
	return &Bridge{Store: st, WorkDir: t.TempDir()}, s, other
}
func authorize(t *testing.T, b *Bridge, sites ...store.Site) {
	t.Helper()
	ids := []int64{}
	for _, s := range sites {
		ids = append(ids, s.ID)
	}
	must(t, (&Service{Store: b.Store}).Save(ctx, Settings{Enabled: true, Sites: ids}))
}
func data(t *testing.T, r *mcp.CallToolResult) map[string]any {
	t.Helper()
	raw, e := json.Marshal(r.StructuredContent)
	must(t, e)
	var out map[string]any
	must(t, json.Unmarshal(raw, &out))
	return out
}
func write(t *testing.T, path, text string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0755))
	must(t, os.WriteFile(path, []byte(text), 0644))
}
func TestSiteResolutionPrecedence(t *testing.T) {
	t.Run("explicit beats repository", func(t *testing.T) {
		b, s, o := fixture(t)
		must(t, b.Store.SetRepoPath(ctx, s.ID, b.WorkDir))
		got, e := b.ResolveSite(ctx, o.Host)
		must(t, e)
		if got.ID != o.ID {
			t.Fatal(got)
		}
		if _, e = b.ResolveSite(ctx, "unknown.example.com"); e == nil {
			t.Fatal("guessed unknown explicit host")
		}
	})
	t.Run("nearest associated ancestor beats marker", func(t *testing.T) {
		b, s, o := fixture(t)
		root := b.WorkDir
		write(t, filepath.Join(root, ".git", "config"), "")
		write(t, filepath.Join(root, ".sitemoment"), o.Host)
		must(t, b.Store.SetRepoPath(ctx, s.ID, root))
		b.WorkDir = filepath.Join(root, "src", "nested")
		must(t, os.MkdirAll(b.WorkDir, 0755))
		got, e := b.ResolveSite(ctx, "")
		must(t, e)
		if got.ID != s.ID {
			t.Fatal(got)
		}
	})
	t.Run("marker at repository root beats remote", func(t *testing.T) {
		b, s, o := fixture(t)
		root := b.WorkDir
		write(t, filepath.Join(root, ".git", "config"), "[remote \"origin\"]\n url = git@github.com:acme/b.git\n")
		write(t, filepath.Join(root, ".sitemoment"), s.Host+"\n")
		must(t, b.Store.BindMXDP(ctx, o.ID, "https://product.example.com/mxdp/v1"))
		must(t, b.Store.SaveMXDPProduct(ctx, "https://product.example.com/mxdp/v1", store.MXDPProduct{SiteID: o.ID, Repository: "https://github.com/acme/b"}))
		b.WorkDir = filepath.Join(root, "src")
		got, e := b.ResolveSite(ctx, "")
		must(t, e)
		if got.ID != s.ID {
			t.Fatal(got)
		}
	})
	t.Run("local origin matches manifest", func(t *testing.T) {
		b, s, _ := fixture(t)
		write(t, filepath.Join(b.WorkDir, ".git", "config"), "[remote \"upstream\"]\n url = https://github.com/wrong/repo\n[remote \"origin\"]\n url = git@github.com:acme/a.git\n")
		must(t, b.Store.BindMXDP(ctx, s.ID, "https://product.example.com/mxdp/v1"))
		must(t, b.Store.SaveMXDPProduct(ctx, "https://product.example.com/mxdp/v1", store.MXDPProduct{SiteID: s.ID, Repository: "https://github.com/acme/a"}))
		got, e := b.ResolveSite(ctx, "")
		must(t, e)
		if got.ID != s.ID {
			t.Fatal(got)
		}
	})
	t.Run("worktree commondir", func(t *testing.T) {
		b, s, _ := fixture(t)
		git := t.TempDir()
		write(t, filepath.Join(b.WorkDir, ".git"), "gitdir: "+filepath.Join(git, "worktrees", "site"))
		write(t, filepath.Join(git, "worktrees", "site", "commondir"), "../..\n")
		write(t, filepath.Join(git, "config"), "[remote \"origin\"]\nurl = ssh://git@github.com/acme/a.git\n")
		must(t, b.Store.BindMXDP(ctx, s.ID, "https://product.example.com/mxdp/v1"))
		must(t, b.Store.SaveMXDPProduct(ctx, "https://product.example.com/mxdp/v1", store.MXDPProduct{SiteID: s.ID, Repository: "github.com/acme/a"}))
		got, e := b.ResolveSite(ctx, "")
		must(t, e)
		if got.ID != s.ID {
			t.Fatal(got)
		}
	})
	t.Run("one local site fallback", func(t *testing.T) {
		b, s, o := fixture(t)
		must(t, b.Store.DeleteSite(ctx, o.ID))
		got, e := b.ResolveSite(ctx, "")
		must(t, e)
		if got.ID != s.ID {
			t.Fatal(got)
		}
	})
	t.Run("ambiguous never guesses", func(t *testing.T) {
		b, s, o := fixture(t)
		if _, e := b.ResolveSite(ctx, ""); e == nil {
			t.Fatal("guessed")
		}
		must(t, b.Store.SetRepoPath(ctx, s.ID, b.WorkDir))
		must(t, b.Store.SetRepoPath(ctx, o.ID, b.WorkDir))
		if _, e := b.ResolveSite(ctx, ""); e == nil {
			t.Fatal("guessed shared repo")
		}
	})
	t.Run("invalid marker stops fallback", func(t *testing.T) {
		b, _, o := fixture(t)
		must(t, b.Store.DeleteSite(ctx, o.ID))
		write(t, filepath.Join(b.WorkDir, ".git", "config"), "")
		write(t, filepath.Join(b.WorkDir, ".sitemoment"), "unknown.example.com\n")
		if _, e := b.ResolveSite(ctx, ""); e == nil {
			t.Fatal("ignored invalid marker")
		}
	})
}
func TestPermissionsAreReadEveryCall(t *testing.T) {
	b, s, o := fixture(t)
	r := b.Call(ctx, "Codex", "sm_sites", nil)
	if !r.IsError || !strings.Contains(fmt.Sprint(data(t, r)), "设置 → AI 编程助手") {
		t.Fatal(r)
	}
	authorize(t, b, s)
	r = b.Call(ctx, "Codex", "sm_sites", nil)
	d := data(t, r)
	if r.IsError || len(d["sites"].([]any)) != 1 {
		t.Fatal(d)
	}
	r = b.Call(ctx, "Codex", "sm_fix_queue", map[string]any{"site": o.Host})
	if !r.IsError || !strings.Contains(fmt.Sprint(data(t, r)), "未授权") {
		t.Fatal(r)
	}
	r = b.Call(ctx, "Codex", "sm_fix_queue", nil)
	if !r.IsError || data(t, r)["sites"] == nil {
		t.Fatal("missing guidance")
	}
	for _, name := range []string{"product_events", "product_overview", "sm_mark_fixed", "sm_create_task", "cloud"} {
		if !b.Call(ctx, "Codex", name, map[string]any{"site": s.Host}).IsError {
			t.Fatal("offered forbidden tool", name)
		}
	}
	must(t, b.Store.SetSetting(ctx, "devbridge.enabled", "false"))
	if !b.Call(ctx, "Codex", "sm_sites", nil).IsError {
		t.Fatal("stale permission")
	}
	calls, e := b.Store.DevbridgeCalls(ctx)
	must(t, e)
	if len(calls) != 10 || calls[0].Client != "Codex" || calls[0].IsWrite {
		t.Fatalf("calls: %+v", calls)
	}
}
func seedQueue(t *testing.T, b *Bridge, s store.Site) {
	t.Helper()
	now := time.Now()
	day := now.Format(store.DayLayout)
	base := "https://product.example.com/mxdp/v1"
	must(t, b.Store.BindMXDP(ctx, s.ID, base))
	must(t, b.Store.SaveMXDPProduct(ctx, base, store.MXDPProduct{SiteID: s.ID, CurrentRelease: "r2", SourceRoot: "server", Timezone: "UTC"}))
	must(t, b.Store.PutMXDPErrors(ctx, s.ID, base, []store.MXDPError{{ID: "e1", Message: "john@example.com +1 415 555 1234 token=supersecret", File: "internal/a.go", Line: 12, LastRelease: "r2", LastSeen: now.Unix(), Days: []store.MXDPErrorDay{{Day: day, Total: 41}}}, {ID: "e2", Message: "smaller", LastRelease: "r2", LastSeen: now.Unix(), Days: []store.MXDPErrorDay{{Day: day, Total: 2}}}, {ID: "old", Message: "old release", LastRelease: "r1", LastSeen: now.Unix(), Days: []store.MXDPErrorDay{{Day: day, Total: 9999}}}}, "", now.Unix()))
	must(t, b.Store.PutMXDPRequests(ctx, s.ID, base, []store.MXDPRequest{{ID: day + " GET /a/:id", Day: day, Route: "GET /a/:id", Total: 100, Status5xx: 30, P95Ms: 2000}}, "", now.Unix()))
	must(t, b.Store.PutMXDPAI(ctx, s.ID, base, []store.MXDPAI{{ID: "ai1", Day: day, Kind: "chat", Model: "model", Credential: "sk-credential-secret", Calls: 10, Failures: 5}}, "", now.Unix()))
	cr, e := b.Store.StartCrawl(ctx, s.ID, "manual", now.Unix())
	must(t, e)
	must(t, b.Store.FinishCrawl(ctx, store.Crawl{ID: cr, FinishedAt: now.Unix()}, []store.Issue{{Code: "new_noindex", Severity: "p0", Title: "noindex", URLs: []string{"https://a.example.com/pricing"}}, {Code: "cannibalization", Severity: "p2", Title: "抢词", URLs: []string{"query：https://a.example.com/a、https://a.example.com/b"}}, {Code: "not_indexed", Severity: "p1", URLs: []string{"https://a.example.com/new"}}}))
	must(t, b.Store.ReplaceGSC(ctx, s.ID, "date", day, day, []store.GSCRow{{Day: day, Clicks: 1, Impressions: 1000}}, now.Unix()))
	must(t, b.Store.ReplaceGSC(ctx, s.ID, "query_page", day, day, []store.GSCRow{{Day: day, Query: "qualifies", Page: "https://a.example.com/a", Position: 8, Impressions: 100}, {Day: day, Query: "upper", Page: "https://a.example.com/b", Position: 20, Impressions: 1000}, {Day: day, Query: "low", Page: "https://a.example.com/c", Position: 9, Impressions: 99}, {Day: day, Query: "too high", Page: "https://a.example.com/d", Position: 20.01, Impressions: 1000}}, now.Unix()))
}
func TestFixQueueStableOrderingAndPrivacy(t *testing.T) {
	b, s, _ := fixture(t)
	seedQueue(t, b, s)
	authorize(t, b, s)
	rows, _, e := b.queue(ctx, s)
	must(t, e)
	again, _, e := b.queue(ctx, s)
	must(t, e)
	if len(rows) != 9 {
		t.Fatalf("%d %+v", len(rows), rows)
	}
	if rows[0].Priority != "P0" {
		t.Fatal(rows)
	}
	errIDs := []string{}
	for i, r := range rows {
		if r.ID != again[i].ID || len(r.Verify) == 0 {
			t.Fatal("unstable or unverifiable", r)
		}
		if r.Kind == "error" {
			errIDs = append(errIDs, r.ID)
			if r.ID == "error:e1" && r.Where["location"] != "server/internal/a.go:12" {
				t.Fatal(r)
			}
		}
	}
	if strings.Join(errIDs, ",") != "error:e1,error:e2" {
		t.Fatal(errIDs)
	}
	r := b.Call(ctx, "client", "sm_fix_queue", map[string]any{"site": s.Host, "limit": 100})
	raw, _ := json.Marshal(r)
	for _, secret := range []string{"john@example.com", "415 555 1234", "supersecret", "sk-credential-secret", "old release"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
	d := data(t, b.Call(ctx, "client", "sm_fix_queue", map[string]any{"site": s.Host, "kinds": []string{"error"}, "limit": 1}))
	if len(d["items"].([]any)) != 1 || d["total"].(float64) != 2 {
		t.Fatal(d)
	}
}

type liveProduct struct{}

func (liveProduct) ErrorDetail(context.Context, int64, string) (agent.ProductErrorDetail, error) {
	return agent.ProductErrorDetail{Error: store.MXDPErrorStat{ID: "e1", Route: "GET /user/:id", Message: "me@example.com token=secret"}, Samples: []agent.ProductErrorSample{{Message: "+1 415 555 1234", Stack: "app.js:1:1234567 me@example.com bearer abcdefg", Path: "/user/private@example.com?password=bad"}}}, nil
}
func TestItemLiveSamplesAndStructuredContent(t *testing.T) {
	b, s, _ := fixture(t)
	seedQueue(t, b, s)
	authorize(t, b, s)
	b.Product = liveProduct{}
	r := b.Call(ctx, "client", "sm_item", map[string]any{"site": s.Host, "id": "error:e1"})
	if r.IsError {
		t.Fatal(data(t, r))
	}
	raw, _ := json.Marshal(r)
	text := string(raw)
	for _, s := range []string{"me@example.com", "private@example.com", "415 555 1234", "abcdefg", "?password"} {
		if strings.Contains(text, s) {
			t.Fatal("leaked", s)
		}
	}
	if !strings.Contains(text, "app.js:1:1234567") || !strings.Contains(text, "GET /user/:id") {
		t.Fatal(text)
	}
}
func TestOutputAndListCaps(t *testing.T) {
	b, s, _ := fixture(t)
	authorize(t, b, s)
	day := time.Now().Format(store.DayLayout)
	facts := []store.GSCRow{}
	for i := 0; i < 125; i++ {
		facts = append(facts, store.GSCRow{Day: day, Query: fmt.Sprintf("query%d", i), Impressions: 100, Position: 10})
	}
	must(t, b.Store.ReplaceGSC(ctx, s.ID, "query", day, day, facts, time.Now().Unix()))
	must(t, b.Store.ReplaceGSC(ctx, s.ID, "date", day, day, nil, time.Now().Unix()))
	for _, tc := range []struct {
		n    any
		want int
	}{{nil, 20}, {1000., 100}} {
		a := map[string]any{"site": s.Host, "source": "gsc"}
		if tc.n != nil {
			a["limit"] = tc.n
		}
		d := data(t, b.Call(ctx, "client", "sm_search_data", a))
		if rows, ok := d["rows"].([]any); !ok || len(rows) != tc.want {
			t.Fatal(d)
		}
	}
	r := result(map[string]any{"text": strings.Repeat("界", 20000), "token": "secret", "access_token": "hidden-access", "refresh_token": "hidden-refresh", "api-key": "hidden-api", "key": "query value"}, false)
	if utf8.RuneCountInString(r.Content[0].(*mcp.TextContent).Text) > 10000 {
		t.Fatal("text over cap")
	}
	d := data(t, r)
	if d["token"] != nil || d["access_token"] != nil || d["refresh_token"] != nil || d["api-key"] != nil || d["key"] != "query value" {
		t.Fatal(d)
	}
}
func TestLocalCheckDoesNotMutateHealth(t *testing.T) {
	b, s, _ := fixture(t)
	authorize(t, b, s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		}
		if r.URL.Path == "/sitemap.xml" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><title>Local</title><meta name="robots" content="noindex"></head><body><h1>Test</h1></body></html>`)
	}))
	defer srv.Close()
	b.LocalFetcher = rank.NewFetcher(rank.FetcherConfig{AllowLoopback: true})
	b.Fetcher = rank.NewFetcher(rank.FetcherConfig{})
	r := b.Call(ctx, "client", "sm_check_url", map[string]any{"site": s.Host, "url": srv.URL + "/"})
	d := data(t, r)
	if r.IsError || !strings.Contains(fmt.Sprint(d), "本地结果，上线后用线上网址再查") || !strings.Contains(fmt.Sprint(d), "高风险改动") {
		t.Fatal(d)
	}
	if _, e := b.Store.LatestCrawl(ctx, s.ID); e != store.ErrNotFound {
		t.Fatal("wrote crawl", e)
	}
	if !b.Call(ctx, "client", "sm_page_speed", map[string]any{"site": s.Host, "url": srv.URL}).IsError {
		t.Fatal("PSI allowed local")
	}
}
func TestDesktopExportsAndCallsRetention(t *testing.T) {
	b, s, _ := fixture(t)
	svc := &Service{Store: b.Store, ChooseDir: func() (string, error) { return b.WorkDir, nil }}
	_, e := svc.AssociateRepo(ctx, s.ID)
	must(t, e)
	p, e := svc.WriteSiteFile(ctx, s.ID)
	must(t, e)
	raw, e := os.ReadFile(p)
	must(t, e)
	if string(raw) != s.Host+"\n" {
		t.Fatal(string(raw))
	}
	_, e = svc.WriteSiteFile(ctx, s.ID)
	must(t, e)
	write(t, p, "other.example.com\n")
	if _, e = svc.WriteSiteFile(ctx, s.ID); e == nil {
		t.Fatal("overwrote file")
	}
	skill, e := svc.ExportSkill(ctx, s.ID)
	must(t, e)
	raw, e = os.ReadFile(skill)
	must(t, e)
	if !strings.Contains(string(raw), "sm_check_url") {
		t.Fatal("missing workflow")
	}
	old := time.Now().AddDate(0, 0, -31).Unix()
	must(t, b.Store.RecordDevbridgeCall(ctx, store.DevbridgeCall{CreatedAt: old, Client: "old", Tool: "sm_sites"}))
	must(t, b.Store.PruneDevbridgeCalls(ctx, time.Now().Unix()))
	calls, e := b.Store.DevbridgeCalls(ctx)
	must(t, e)
	if len(calls) != 0 {
		t.Fatal(calls)
	}
	for i := 0; i < 205; i++ {
		must(t, b.Store.RecordDevbridgeCall(ctx, store.DevbridgeCall{CreatedAt: time.Now().Unix(), Tool: "sm_sites"}))
	}
	calls, e = b.Store.DevbridgeCalls(ctx)
	must(t, e)
	if len(calls) != 200 {
		t.Fatal(len(calls))
	}
}

func TestCheckComparisonHighRiskAndScope(t *testing.T) {
	s := store.Site{Host: "a.example.com"}
	raw := "https://a.example.com/page"
	old := store.Page{URL: raw, OK: true, Status: 200, LastOK: time.Now().Unix()}
	before := []Item{{ID: "health:missing_title:abc", Where: map[string]any{"url": raw}}, {ID: "health:duplicate_title:abc", Where: map[string]any{"url": raw}}}
	for _, tc := range []struct {
		name    string
		checked health.SingleResult
		high    bool
		fixed   bool
	}{{"noindex", health.SingleResult{Page: &rank.CrawledPage{URL: raw, Status: 200, HTML: true, Noindex: true}}, true, true}, {"disappeared", health.SingleResult{Page: &rank.CrawledPage{URL: raw, Status: 404}}, true, false}, {"robots", health.SingleResult{RobotsBlocked: true}, true, false}, {"timeout", health.SingleResult{Page: &rank.CrawledPage{URL: raw, Error: "timeout"}}, false, false}, {"fixed", health.SingleResult{Page: &rank.CrawledPage{URL: raw, Status: 200, HTML: true}}, false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			d := compareCheck(s, raw, false, map[string]store.Page{raw: old}, before, tc.checked)
			risks := d["highRiskChanges"].([]string)
			if (len(risks) > 0) != tc.high {
				t.Fatal(d)
			}
			fixed := d["fixed"].([]string)
			if (len(fixed) > 0) != tc.fixed {
				t.Fatal(d)
			}
			for _, code := range fixed {
				if code == "duplicate_title" {
					t.Fatal("single-page check claimed cross-page fix")
				}
			}
		})
	}
	unchangedBlock := append(before, Item{ID: "health:robots_blocks_site:abc", Where: map[string]any{"url": "https://a.example.com/"}})
	d := compareCheck(s, raw, false, map[string]store.Page{raw: old}, unchangedBlock, health.SingleResult{RobotsBlocked: true})
	if len(d["highRiskChanges"].([]string)) != 0 {
		t.Fatal("old robots block called new", d)
	}
}
func TestSearchCTRAndSuspectIndexing(t *testing.T) {
	b, s, _ := fixture(t)
	day := time.Now().Format(store.DayLayout)
	must(t, b.Store.ReplaceGSC(ctx, s.ID, "date", day, day, nil, time.Now().Unix()))
	facts := []store.GSCRow{}
	for i := 0; i < 4; i++ {
		clicks := 10.
		if i == 0 {
			clicks = 1
		}
		facts = append(facts, store.GSCRow{Day: day, Page: fmt.Sprintf("https://a.example.com/p%d", i), Position: 10, Impressions: 100, Clicks: clicks})
	}
	must(t, b.Store.ReplaceGSC(ctx, s.ID, "page", day, day, facts, time.Now().Unix()))
	must(t, b.Store.SavePages(ctx, s.ID, []store.Page{{URL: "https://a.example.com/suspect", Status: 200, OK: true, LastSeen: time.Now().Unix()}, {URL: "https://a.example.com/unknown", Status: 200, OK: true, LastSeen: time.Now().Unix()}}))
	must(t, b.Store.SetInspection(ctx, s.ID, "https://a.example.com/suspect", "NEUTRAL", "Discovered - currently not indexed", time.Now().Unix()))
	items, e := b.searchFindings(ctx, s, nil)
	must(t, e)
	if len(items) != 2 {
		t.Fatal(items)
	}
}
func TestHealthIDIgnoresChangingEvidence(t *testing.T) {
	s := store.Site{Host: "a.example.com"}
	a, u := issueTarget(s, "lost_pages", "https://a.example.com/old → 404")
	b, v := issueTarget(s, "lost_pages", "https://a.example.com/old → 410")
	if a != b || u != v || u != "https://a.example.com/old" {
		t.Fatal(a, b, u, v)
	}
	a, _ = issueTarget(s, "cannibalization", "topic：https://a.example.com/a、https://a.example.com/b")
	b, _ = issueTarget(s, "cannibalization", "topic：https://a.example.com/b、https://a.example.com/c")
	if a != b {
		t.Fatal("group id depended on member ordering")
	}
}
func TestExportRejectsSymlink(t *testing.T) {
	b, s, _ := fixture(t)
	outside := t.TempDir()
	must(t, b.Store.SetRepoPath(ctx, s.ID, b.WorkDir))
	if e := os.Symlink(outside, filepath.Join(b.WorkDir, ".claude")); e != nil {
		t.Skip(e)
	}
	if _, e := (&Service{Store: b.Store}).ExportSkill(ctx, s.ID); e == nil {
		t.Fatal("followed symlink")
	}
	if _, e := os.Stat(filepath.Join(outside, "skills")); !os.IsNotExist(e) {
		t.Fatal("wrote outside repo", e)
	}
}
func TestRepositoryLocationsRejectTraversal(t *testing.T) {
	for _, tc := range []struct{ root, file, want string }{{"server", "internal/a.go", "server/internal/a.go"}, {"server", "server/internal/a.go", "server/internal/a.go"}, {"", "x/../../secret", ""}, {"../server", "a.go", ""}, {"server", "", ""}, {"server", `internal\a.go`, "server/internal/a.go"}} {
		if got := repoFile(tc.root, tc.file); got != tc.want {
			t.Fatalf("%+v: %q", tc, got)
		}
	}
}

func TestPageJoinsOnlyExactURLFacts(t *testing.T) {
	b, s, _ := fixture(t)
	authorize(t, b, s)
	raw := "https://a.example.com/a"
	day := time.Now().Format(store.DayLayout)
	now := time.Now().Unix()
	must(t, b.Store.SavePages(ctx, s.ID, []store.Page{{URL: raw, FinalURL: raw, Status: 200, OK: true, Title: "A", Description: "Description", H1: []string{"Heading"}, InternalLinks: 4, LastSeen: now}}))
	must(t, b.Store.SetInspection(ctx, s.ID, raw, "PASS", "Submitted and indexed", now))
	must(t, b.Store.ReplaceGSC(ctx, s.ID, "date", day, day, nil, now))
	must(t, b.Store.ReplaceGSC(ctx, s.ID, "page", day, day, []store.GSCRow{{Day: day, Page: raw, Clicks: 3, Impressions: 100, Position: 9}, {Day: day, Page: raw + "-different", Clicks: 1000, Impressions: 10000, Position: 1}}, now))
	must(t, b.Store.ReplaceGSC(ctx, s.ID, "query_page", day, day, []store.GSCRow{{Day: day, Query: "brings traffic", Page: raw, Clicks: 3, Impressions: 100, Position: 9}, {Day: day, Query: "other page", Page: raw + "-different", Clicks: 1000, Impressions: 10000, Position: 1}}, now))
	must(t, b.Store.ReplaceGA(ctx, s.ID, "date", day, day, nil, now))
	must(t, b.Store.ReplaceGA(ctx, s.ID, "landing", day, day, []store.GARow{{Day: day, Dim: "/a", Sessions: 9}, {Day: day, Dim: "/a-different", Sessions: 1000}}, now))
	r := b.Call(ctx, "client", "sm_page", map[string]any{"site": s.Host, "url": raw})
	d := data(t, r)
	if r.IsError {
		t.Fatal(d)
	}
	crawl := d["crawl"].(map[string]any)
	if crawl["description"] != "Description" || crawl["internalLinks"] != float64(4) || crawl["indexVerdict"] != "PASS" {
		t.Fatal(d)
	}
	gsc := d["gsc"].(map[string]any)["rows"].([]any)
	ga := d["ga"].(map[string]any)["rows"].([]any)
	queries := d["queries"].([]any)
	if len(gsc) != 1 || gsc[0].(map[string]any)["clicks"] != float64(3) || len(ga) != 1 || ga[0].(map[string]any)["sessions"] != float64(9) || len(queries) != 1 {
		t.Fatal(d)
	}
}

func TestDeletedSiteGrantDoesNotFollowReusedID(t *testing.T) {
	b, _, old := fixture(t)
	authorize(t, b, old)
	must(t, b.Store.DeleteSite(ctx, old.ID))
	replacement, e := b.Store.AddSite(ctx, "replacement.example.com", time.Now().Unix())
	must(t, e)
	if replacement.ID != old.ID {
		t.Fatal("fixture did not exercise SQLite ID reuse")
	}
	r := b.Call(ctx, "client", "sm_fix_queue", map[string]any{"site": replacement.Host})
	if !r.IsError || !strings.Contains(fmt.Sprint(data(t, r)), "未授权") {
		t.Fatal("deleted grant followed reused ID", data(t, r))
	}
}

func TestMatrixQueueAndFullBriefIncludeEdgeAndPSI(t *testing.T) {
	b, s, _ := fixture(t)
	authorize(t, b, s)
	day := time.Now().Format(store.DayLayout)
	must(t, b.Store.BindCloudflare(ctx, s.ID, "cf-1", "z1", s.Host))
	must(t, b.Store.UpsertCFDaily(ctx, s.ID, []store.CFDailyRow{{
		SiteID: s.ID, Day: day, Requests: 5000, CachedRequests: 1000, Status4xx: 600, Status5xx: 5,
	}}))
	_, e := b.Store.InsertPSIReport(ctx, store.PSIReport{
		SiteID: s.ID, URL: "https://" + s.Host + "/", Strategy: "mobile", CheckedAt: time.Now().Unix(),
		PerfScore: 48, LCPMs: 3600, TTFBMs: 500,
	})
	must(t, e)

	mq := b.Call(ctx, "claude", "sm_matrix_queue", map[string]any{})
	if mq.IsError {
		t.Fatal(data(t, mq))
	}
	items := data(t, mq)["items"].([]any)
	if len(items) < 2 {
		t.Fatalf("expected edge + psi items in sm_matrix_queue, got %v", items)
	}

	fb := b.Call(ctx, "claude", "sm_full_brief", map[string]any{"site": s.Host, "days": 28})
	if fb.IsError {
		t.Fatal(data(t, fb))
	}
	fd := data(t, fb)
	if fd["edge"] == nil || fd["performance"] == nil {
		t.Fatalf("expected edge and performance in sm_full_brief, got %v", fd)
	}
}
