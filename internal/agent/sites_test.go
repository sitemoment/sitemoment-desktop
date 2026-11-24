// SPDX-License-Identifier: AGPL-3.0-or-later
package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/llm"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
	"github.com/sitemoment/sitemoment-desktop/internal/tasks"
)

// otherSite adds other.com with Search Console data (one query on
// 2026-11-01, newest day 2026-11-08) and a finished health check.
func otherSite(t *testing.T, st *store.Store) store.Site {
	t.Helper()
	other, err := st.AddSite(ctx, "other.com", 1)
	ok(t, err)
	ok(t, st.BindGSC(ctx, other.ID, "me@example.com", "sc-domain:other.com"))
	ok(t, st.ReplaceGSC(ctx, other.ID, "date", "2026-10-01", "2026-11-08", nil, 1))
	ok(t, st.ReplaceGSC(ctx, other.ID, "query", "2026-11-01", "2026-11-01", []store.GSCRow{{Day: "2026-11-01", Query: "other query", Clicks: 5, Impressions: 50, Position: 3}}, 1))
	id, err := st.StartCrawl(ctx, other.ID, "manual", 1)
	ok(t, err)
	ok(t, st.FinishCrawl(ctx, store.Crawl{ID: id, FinishedAt: 2, Score: 64}, nil))
	other, err = st.Site(ctx, other.ID)
	ok(t, err)
	return other
}

func TestLocalToolsReadTheSiteArgument(t *testing.T) {
	env := siteEnv(t, &Deps{})
	otherSite(t, env.Store)
	// example.com has no data; other.com has.
	if _, err := runGSCQuery(ctx, env, nil); err == nil || !strings.Contains(err.Error(), "还没有 Search Console 数据") {
		t.Fatalf("session site: %v", err)
	}
	noSite := &Env{Deps: env.Deps}
	for _, e := range []*Env{env, noSite} {
		for _, host := range []string{"other.com", "https://www.Other.com/x"} {
			res, err := runGSCQuery(ctx, e, map[string]any{"site": host})
			ok(t, err)
			if !strings.Contains(res.Text, `"key":"other query"`) || !strings.Contains(res.Text, `"to":"2026-11-08"`) {
				t.Fatalf("gsc_query site=%s = %s", host, res.Text)
			}
		}
		res, err := runHealthReport(ctx, e, map[string]any{"site": "other.com"})
		ok(t, err)
		if !strings.Contains(res.Text, `"score":64`) {
			t.Fatalf("health_report site=other.com = %s", res.Text)
		}
	}
	if env.Site.Host != "example.com" {
		t.Fatalf("the session's env changed: %+v", env.Site)
	}

	// The session's own site is the default; without one, the tool asks for a site.
	if _, err := runGSCQuery(ctx, noSite, nil); err == nil || !strings.Contains(err.Error(), "没有选站点：用参数 site 指定") ||
		!strings.Contains(err.Error(), "example.com、other.com") {
		t.Fatalf("no site: %v", err)
	}
	empty := &Env{Deps: &Deps{Store: openStore(t)}}
	if _, err := runGSCQuery(ctx, empty, nil); err == nil || !strings.Contains(err.Error(), "本机也还没有添加站点") {
		t.Fatalf("no sites at all: %v", err)
	}
}

// Every local data tool, product data included, resolves site through
// targetSite: an unknown host lists the known ones.
func TestEveryLocalToolTakesSite(t *testing.T) {
	env := siteEnv(t, &Deps{Tasks: svcTasksStub{}})
	otherSite(t, env.Store)
	tools := append(append(localTools(), opsTools()...), productTools()...)
	if len(tools) != 13 {
		t.Fatalf("%d local tools", len(tools))
	}
	for _, tool := range tools {
		var p struct {
			Properties map[string]struct {
				Type string `json:"type"`
			} `json:"properties"`
		}
		ok(t, json.Unmarshal(tool.Params, &p))
		if p.Properties["site"].Type != "string" {
			t.Errorf("%s has no site parameter: %s", tool.Name, tool.Params)
		}
		args := map[string]any{"site": "nope.com", "title": "t", "conditions": []any{}}
		for _, e := range []*Env{env, {Deps: env.Deps}} {
			_, err := tool.Run(ctx, e, args)
			if err == nil || !strings.Contains(err.Error(), "本机没有站点「nope.com」。本机的站点：example.com、other.com") {
				t.Errorf("%s with an unknown host: %v", tool.Name, err)
			}
		}
		if got := tool.LabelFor(map[string]any{"site": "other.com"}); !strings.HasPrefix(got, tool.Label+"：other.com") {
			t.Errorf("%s label = %q", tool.Name, got)
		}
	}
}

// svcTasksStub satisfies Tasks for tools that never get that far.
type svcTasksStub struct{ Tasks }

func TestProductToolsReadAnotherSite(t *testing.T) {
	env := productEnv(t) // example.com, product data up to 2026-11-08
	other := otherSite(t, env.Store)
	fromOther := &Env{Deps: env.Deps, Site: other}
	if _, err := runProductOverview(ctx, fromOther, nil); err == nil || !strings.Contains(err.Error(), "站点 other.com 没有绑定产品数据（MXDP）；绑定了产品数据的站点：example.com") {
		t.Fatalf("other.com's own product data: %v", err)
	}
	for _, e := range []*Env{fromOther, {Deps: env.Deps}} {
		res, err := runProductOverview(ctx, e, map[string]any{"site": "example.com", "days": 7.0})
		ok(t, err)
		if !strings.Contains(res.Text, "2026-11-08") || !strings.Contains(res.Text, "r2") {
			t.Fatalf("product_overview site=example.com = %s", res.Text)
		}
	}
}

func TestToolsetAcrossSites(t *testing.T) {
	st := openStore(t)
	a := New(st, nil, &Deps{Portfolio: fakePortfolio{}}, nil)
	names := func(site store.Site) map[string]bool {
		tools, _ := a.toolset(ctx, &Env{Deps: a.Deps, Site: site}, ModeFreeOnly)
		out := map[string]bool{}
		for _, t := range tools {
			out[t.Name] = true
		}
		return out
	}
	local := []string{"gsc_query", "ga_query", "bing_query", "keywords", "health_report", "site_pages", "create_task", "list_tasks", "sites_overview"}
	product := []string{"product_overview", "product_events", "product_errors", "product_requests", "product_ai"}
	n := names(store.Site{})
	for _, name := range append(local, product...) {
		if n[name] {
			t.Errorf("%s offered without any site", name)
		}
	}
	plain, err := st.AddSite(ctx, "plain.com", 1)
	ok(t, err)
	n = names(store.Site{})
	for _, name := range local {
		if !n[name] {
			t.Errorf("%s not offered to a session without a site", name)
		}
	}
	for _, name := range product {
		if n[name] {
			t.Errorf("%s offered while no site has product data", name)
		}
	}
	withMXDP, err := st.AddSite(ctx, "product.com", 1)
	ok(t, err)
	ok(t, st.BindMXDP(ctx, withMXDP.ID, "https://product.com/mxdp/v1"))
	for _, site := range []store.Site{{}, plain} {
		n = names(site)
		for _, name := range append(local, product...) {
			if !n[name] {
				t.Errorf("%s not offered (session site %q) once a site has product data", name, site.Host)
			}
		}
	}
	a.Deps.Portfolio = nil
	if names(store.Site{})["sites_overview"] {
		t.Error("sites_overview offered without a Portfolio")
	}
}

// fakePortfolio is four sites with different bindings; alpha.com's GA4 is
// behind delta.com's.
type fakePortfolio struct{}

func (fakePortfolio) Portfolio(_ context.Context, days int) (PortfolioTable, error) {
	f := func(v float64) *float64 { return &v }
	h := 88
	return PortfolioTable{Days: days, Ends: []PortfolioEnd{{"gsc", "Search Console", "2026-11-08"}, {"ga", "GA4", "2026-11-07"}, {"bing", "Bing", "2026-11-05"}, {"mxdp", "产品数据", "2026-11-08"}},
		Rows: []PortfolioRow{
			{Host: "alpha.com", Clicks: f(21), PrevClicks: f(7), Impressions: f(210), PrevImpressions: f(70), Sessions: f(35), Health: &h,
				Sources: []PortfolioSource{{Source: "gsc", Label: "Search Console", State: "已完成", NewestDay: "2026-11-08"}, {Source: "ga", Label: "GA4", State: "回填中", NewestDay: "2026-10-28", Behind: true}}},
			{Host: "bravo.com", BingClicks: f(10), Sources: []PortfolioSource{{Source: "gsc", Label: "Search Console", State: "回填中"}, {Source: "bing", Label: "Bing", State: "已完成", NewestDay: "2026-11-05"}}},
			{Host: "example.com", NewUsers: f(2), ActiveUsers: f(2), Errors: f(7), Rate5xx: f(10.0 / 1010), Sources: []PortfolioSource{{Source: "mxdp", Label: "产品数据", State: "已完成", NewestDay: "2026-11-08"}}},
			{Host: "delta.com", Sessions: f(40), Sources: []PortfolioSource{{Source: "ga", Label: "GA4", State: "已完成", NewestDay: "2026-11-07"}}},
		}}, nil
}

func TestSitesOverview(t *testing.T) {
	env := &Env{Deps: &Deps{Store: openStore(t), Portfolio: fakePortfolio{}}}
	for _, c := range []struct {
		days any
		want int
	}{{nil, 28}, {7.0, 7}, {90.0, 90}, {30.0, 28}} {
		res, err := runSitesOverview(ctx, env, map[string]any{"days": c.days})
		ok(t, err)
		var out struct {
			Days int
			Rows []map[string]any
		}
		ok(t, json.Unmarshal([]byte(res.Text), &out))
		if out.Days != c.want || len(out.Rows) != 4 {
			t.Fatalf("days %v = %s", c.days, res.Text)
		}
		if c.days != 7.0 {
			continue
		}
		a, b, e := out.Rows[0], out.Rows[1], out.Rows[2]
		for k, v := range map[string]any{"site": "alpha.com", "clicks": 21.0, "prevClicks": 7.0, "impressions": 210.0, "ga4Sessions": 35.0, "bingClicks": nil, "healthScore": 88.0, "newUsers": nil, "rate5xx": nil} {
			if a[k] != v {
				t.Errorf("alpha %s = %v, want %v", k, a[k], v)
			}
		}
		for k, v := range map[string]any{"site": "bravo.com", "clicks": nil, "bingClicks": 10.0, "healthScore": nil, "errorsCurrentRelease": nil} {
			if b[k] != v {
				t.Errorf("bravo %s = %v, want %v", k, b[k], v)
			}
		}
		for k, v := range map[string]any{"site": "example.com", "clicks": nil, "newUsers": 2.0, "activeUsers": 2.0, "errorsCurrentRelease": 7.0, "rate5xx": 0.0099} {
			if e[k] != v {
				t.Errorf("example %s = %v, want %v", k, e[k], v)
			}
		}
		if !strings.Contains(res.Text, `"sources":[{"source":"gsc","state":"回填中","newestDay":""},{"source":"bing","state":"已完成","newestDay":"2026-11-05"}]`) {
			t.Errorf("bravo sources = %v", b["sources"])
		}
		if !strings.Contains(res.Text, "null = 没有绑定或还没有数据") {
			t.Errorf("no note on nulls: %s", res.Text)
		}
		// The common end day per source, and alpha.com's GA4 marked behind.
		if !strings.Contains(res.Text, `"ends":[{"source":"gsc","day":"2026-11-08"},{"source":"ga","day":"2026-11-07"},{"source":"bing","day":"2026-11-05"},{"source":"mxdp","day":"2026-11-08"}]`) ||
			!strings.Contains(res.Text, `{"source":"ga","state":"回填中","newestDay":"2026-10-28","behind":true}`) || strings.Count(res.Text, `"behind":true`) != 1 ||
			!strings.Contains(res.Text, "不要直接比较或相加") {
			t.Errorf("ends / behind = %s", res.Text)
		}
		if res.Card == nil || !strings.Contains(res.Card.Note, "截至 Search Console 2026-11-08、GA4 2026-11-07、Bing 2026-11-05、产品数据 2026-11-08") || !strings.Contains(res.Card.Note, "数据落后") {
			t.Errorf("card note = %+v", res.Card)
		}
		if res.Card == nil || res.Card.Title != "全部站点 · 7 天" || len(res.Card.Rows) != 4 || res.Card.Rows[1][1] != "—" || res.Card.Rows[1][4] != 10.0 || res.Card.Rows[0][5] != 88 {
			t.Errorf("card = %+v", res.Card)
		}
	}
	if _, err := runSitesOverview(ctx, &Env{Deps: &Deps{}}, nil); err == nil {
		t.Fatal("ran without a Portfolio")
	}
}

func TestPromptAcrossSites(t *testing.T) {
	now := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	sites := []siteContext{
		{Host: "alpha.com", GSC: true, GSCDay: "2026-11-08", GA: true},
		{Host: "bravo.com"},
		{Host: "example.com", MXDP: true, ProductDay: "2026-11-08"},
	}
	p := systemPrompt(promptInput{Now: now, Mode: ModeFreeOnly, Sites: sites, Portfolio: true})
	for _, want := range []string{"本会话没有选站点，用来跨站点分析。本机的站点（3 个）", "  - alpha.com：GSC 已绑定，本机数据到 2026-11-08；GA4 已绑定，还没有同步完的数据\n",
		"  - bravo.com：没有绑定数据源\n", "  - example.com：产品数据 已绑定，本机数据到 2026-11-08\n", "先用「全部站点」", "带上参数 site", "「产品概览」", "产品内部编号"} {
		if !strings.Contains(p, want) {
			t.Errorf("no-site prompt lacks %q", want)
		}
	}
	if p := systemPrompt(promptInput{Now: now, Mode: ModeFreeOnly, Sites: sites[:2]}); strings.Contains(p, "「全部站点」") || strings.Contains(p, "「产品概览」") {
		t.Errorf("prompt names tools that are not offered: %s", p)
	}
	if p := systemPrompt(promptInput{Now: now, Mode: ModeFreeOnly}); !strings.Contains(p, "本会话没有选站点，本机也还没有添加站点") {
		t.Errorf("no sites: %s", p)
	}

	// A site session: as before, plus one line on the other sites.
	site := siteContext{Host: "alpha.com", GSC: true, GSCDay: "2026-11-08"}
	alone := systemPrompt(promptInput{Now: now, Mode: ModeFreeOnly, Site: site, Portfolio: true})
	with := systemPrompt(promptInput{Now: now, Mode: ModeFreeOnly, Site: site, Others: []string{"bravo.com", "example.com"}, Portfolio: true})
	line := "- 本机还有其他站点（bravo.com、example.com）：本机数据工具带上参数 site（域名）就能查它们的数据；要并排比较所有站点用「全部站点」。\n"
	if strings.Contains(alone, "其他站点") || strings.Replace(with, line, "", 1) != alone {
		t.Errorf("site prompt with others:\n%s", with)
	}
}

// A session without a site, end to end: the prompt lists every site, the
// tools are offered and gsc_query reads the site the model names.
func TestNoSiteSessionAcrossSites(t *testing.T) {
	st := openStore(t)
	_, err := st.AddSite(ctx, "example.com", 1)
	ok(t, err)
	otherSite(t, st)
	sess, err := st.CreateAgentSession(ctx, 0, ModeFreeOnly, 1)
	ok(t, err)
	model := &fakeModel{replies: []func(context.Context, llm.Request) (*llm.Reply, error){
		call("", tc("c1", "sites_overview", `{"days":28}`), tc("c2", "gsc_query", `{"site":"other.com"}`)),
		say("**结论**：other.com 有流量。"),
	}}
	a := New(st, func(context.Context) (llm.Model, error) { return model, nil }, &Deps{Portfolio: fakePortfolio{}}, nil)
	a.Now = func() time.Time { return time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC) }
	ok(t, a.Start(ctx, sess.ID, "哪个站点最值得先看？"))
	a.Wait()

	reqs := model.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d model calls", len(reqs))
	}
	sys := reqs[0].Messages[0].Content
	for _, want := range []string{"本机的站点（2 个）", "  - example.com：没有绑定数据源", "  - other.com：GSC 已绑定，本机数据到 2026-11-08", "先用「全部站点」"} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	if n := toolNames(reqs[0]); !n["sites_overview"] || !n["gsc_query"] || !n["create_task"] || n["product_overview"] {
		t.Errorf("tools = %v", n)
	}
	results := map[string]string{}
	for _, m := range reqs[1].Messages {
		if m.Role == "tool" {
			results[m.ToolCallID] = m.Content
		}
	}
	if !strings.Contains(results["c1"], `"site":"alpha.com"`) || !strings.Contains(results["c2"], `"key":"other query"`) {
		t.Fatalf("tool results = %v", results)
	}
	list, err := st.AgentSessions(ctx, 0)
	ok(t, err)
	if len(list) != 1 || list[0].ID != sess.ID || list[0].SiteID != 0 {
		t.Fatalf("no-site sessions = %+v", list)
	}
}

// create_task with site creates the task on that site, checked against its host.
func TestCreateTaskOnTheNamedSite(t *testing.T) {
	env := siteEnv(t, &Deps{})
	env.Tasks = svcTasks{&tasks.Service{Store: env.Store, Now: env.Now}}
	other := otherSite(t, env.Store)
	sess, err := env.Store.CreateAgentSession(ctx, 0, ModeConfirm, 1)
	ok(t, err)
	noSite := &Env{Deps: env.Deps, SessionID: sess.ID}
	args := map[string]any{"site": "other.com", "title": "修首页", "conditions": []any{map[string]any{"kind": "url_status", "url": "https://other.com/"}}}
	res, err := runCreateTask(ctx, noSite, args)
	ok(t, err)
	if !strings.Contains(res.Text, `"site":"other.com"`) || res.Card.Title != "任务 · other.com" {
		t.Fatalf("create_task = %s / %+v", res.Text, res.Card)
	}
	list, _ := env.Store.Tasks(ctx, other.ID)
	if len(list) != 1 || list[0].SessionID != sess.ID {
		t.Fatalf("other.com tasks = %+v", list)
	}
	if mine, _ := env.Store.Tasks(ctx, env.Site.ID); len(mine) != 0 {
		t.Fatalf("example.com tasks = %+v", mine)
	}
	// The URL must belong to the named site, not the session's.
	args["conditions"] = []any{map[string]any{"kind": "url_status", "url": "https://example.com/"}}
	if _, err := runCreateTask(ctx, noSite, args); err == nil || !strings.Contains(err.Error(), "这个站点") {
		t.Fatalf("another site's URL: %v", err)
	}
	if _, err := runCreateTask(ctx, noSite, map[string]any{"title": "x", "conditions": []any{}}); err == nil || !strings.Contains(err.Error(), "用参数 site 指定") {
		t.Fatalf("no site: %v", err)
	}
}
