// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/mxdp"
	"github.com/sitemoment/sitemoment-desktop/internal/mxdp/mxdptest"
	"github.com/sitemoment/sitemoment-desktop/internal/mxdpsync"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func unixDay(day string, hour int) int64 {
	t, _ := time.Parse(store.DayLayout, day)
	return t.Add(time.Duration(hour) * time.Hour).Unix()
}

// seededProduct connects a site to a fake product with people, events,
// errors, requests and AI calls in 2026-11, and syncs it.
func seededProduct(t *testing.T) (*ProductService, *mxdptest.Server, store.Site) {
	t.Helper()
	st := openStore(t)
	srv := mxdptest.New(t)
	srv.AddToken(mxdpTok, mxdp.ScopePeople, mxdp.ScopeOps)
	srv.SetProduct(mxdp.Product{ID: "snap", Name: "Snap", Release: "r2", Timezone: "UTC", Repository: "github.com/acme/snap", SourceRoot: "server"})
	srv.SetEventTypes(mxdp.EventType{Type: "feedback", Description: "用户反馈"})
	srv.PutPeople(
		mxdp.Person{ID: "p1", UpdatedAt: 1, CreatedAt: unixDay("2026-11-02", 3), DisplayName: "Lin Secret", Identities: []mxdp.Identity{{Kind: "email", Value: "lin@example.com"}}},
		mxdp.Person{ID: "p2", UpdatedAt: 2, CreatedAt: unixDay("2026-11-08", 3)},
		mxdp.Person{ID: "p3", UpdatedAt: 3, CreatedAt: unixDay("2026-10-30", 3)},
	)
	var evs []mxdp.Event
	for _, a := range []struct{ p, day string }{{"p1", "2026-11-02"}, {"p1", "2026-11-08"}, {"p2", "2026-11-08"}, {"p3", "2026-10-31"}} {
		at := unixDay(a.day, 5)
		evs = append(evs, mxdp.Event{ID: "active_" + a.p + "_" + a.day, PersonID: a.p, Type: "active_day", OccurredAt: at, UpdatedAt: at, Title: "active"})
	}
	evs = append(evs, mxdp.Event{ID: "f1", PersonID: "p1", Type: "feedback", OccurredAt: unixDay("2026-11-07", 9), UpdatedAt: 9, Title: "<b>导出</b>太慢"})
	srv.PutEvents(evs...)
	srv.PutErrors(
		mxdp.Error{ID: "e_cur", UpdatedAt: 10, Source: "server", Level: "error", Type: "*errors.errorString", Message: "usage failed",
			Location: mxdp.Location{File: "internal/api/usage.go", Line: 203, Function: "api.usage"}, Route: "GET /api/usage",
			FirstSeen: unixDay("2026-11-01", 1), LastSeen: unixDay("2026-11-08", 1), FirstRelease: "r1", LastRelease: "r2", Count: 9,
			Daily:   []mxdp.DayCount{{Day: 20261101, Count: 2}, {Day: 20261108, Count: 7}},
			Samples: []mxdp.Sample{{OccurredAt: unixDay("2026-11-08", 1), Release: "r2", Message: "usage failed", Stack: "api.usage\n\tinternal/api/usage.go:203", Status: 500}}},
		mxdp.Error{ID: "e_old", UpdatedAt: 11, Source: "web", LastRelease: "r1", LastSeen: unixDay("2026-11-03", 1), Count: 4,
			Daily: []mxdp.DayCount{{Day: 20261103, Count: 4}}},
	)
	srv.PutRequests(
		mxdp.Request{ID: "20261108 GET /a", UpdatedAt: 1, Day: 20261108, Route: "GET /a", Count: 1000, Status5xx: 10, Latency: mxdp.Latency{P95Ms: 100}},
		mxdp.Request{ID: "20261108 POST /b", UpdatedAt: 1, Day: 20261108, Route: "POST /b", Count: 10, Status5xx: 0, Latency: mxdp.Latency{P95Ms: 5000}},
		mxdp.Request{ID: "20261026 GET /a", UpdatedAt: 1, Day: 20261026, Route: "GET /a", Count: 500, Status5xx: 0},
	)
	srv.PutAI(mxdp.AI{ID: "20261108 llm default gpt-main m", UpdatedAt: 1, Day: 20261108, Kind: "llm", Model: "default", Credential: "gpt-main", UpstreamModel: "m", Calls: 40, Failures: 2})

	site, _ := st.AddSite(ctx, "example.com", 1)
	sec := secret.NewMemory()
	p := &ProductService{Store: st, Secrets: sec, HTTP: srv.Client()}
	if _, err := p.Connect(ctx, site.ID, srv.URL, mxdpTok); err != nil {
		t.Fatal(err)
	}
	site, _ = st.Site(ctx, site.ID)
	sy := &mxdpsync.Syncer{Store: st, Tokens: &MXDPTokens{Secrets: sec}, HTTP: srv.Client()}
	if _, err := sy.SyncSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	return p, srv, site
}

func TestProductSummaryAndTiles(t *testing.T) {
	p, _, site := seededProduct(t)
	s, err := p.Summary(ctx, site.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	w := s.Window
	if !s.Info.Bound || w.From != "2026-11-02" || w.To != "2026-11-08" || w.PrevFrom != "2026-10-26" || w.PrevTo != "2026-11-01" {
		t.Fatalf("window = %+v", w)
	}
	if len(s.NewDaily) != 7 || s.NewDaily[0].Value != 1 || s.NewDaily[6].Value != 1 || len(s.PrevNewDaily) != 7 || s.PrevNewDaily[4] != (store.DayValue{Day: "2026-10-30", Value: 1}) {
		t.Fatalf("new daily = %+v / %+v", s.NewDaily, s.PrevNewDaily)
	}
	if s.ActiveDaily[6].Value != 2 || s.ActiveDaily[0].Value != 1 || s.PrevActiveDaily[5].Value != 1 {
		t.Fatalf("active daily = %+v / %+v", s.ActiveDaily, s.PrevActiveDaily)
	}
	if len(s.EventTypes) != 2 || s.EventTypes[0].Type != "active_day" || s.EventTypes[0].Events != 3 || s.EventTypes[0].People != 2 || s.EventTypes[0].PrevEvents != 1 ||
		s.EventTypes[1].Description != "用户反馈" || len(s.EventTypes[1].Daily) != 7 || s.EventTypes[1].Daily[5] != 1 {
		t.Fatalf("event types = %+v", s.EventTypes)
	}

	byLabel := map[string]Tile{}
	for _, tl := range s.Tiles {
		byLabel[tl.Label] = tl
	}
	if tl := byLabel["新增用户"]; tl.Source != "mxdp" || tl.Current != 2 || tl.Previous != 1 || len(tl.Daily) != 7 {
		t.Fatalf("new users tile = %+v", tl)
	}
	if tl := byLabel["活跃用户"]; tl.Current != 2 || tl.Previous != 1 {
		t.Fatalf("active tile = %+v", tl)
	}
	// Current release r2: e_cur's 7 on 11-08 this week; e_old (r1) is left out. No
	// comparison: per-day counts are not per release.
	if tl := byLabel["错误（当前版本）"]; tl.Current != 7 || tl.Previous != 0 || !tl.NoPrevious || !tl.LowerBetter || tl.Daily[6] != 7 {
		t.Fatalf("errors tile = %+v", tl)
	}
	if tl := byLabel["5xx 比例"]; tl.Unit != "pct" || tl.Current != 10.0/1010 || tl.Previous != 0 || tl.NoPrevious || !tl.LowerBetter {
		t.Fatalf("5xx tile = %+v", tl)
	}
	if len(s.Tiles) != 4 {
		t.Fatalf("tiles = %+v", s.Tiles)
	}

	// The overview shows the same tiles after GA4 and Bing ones.
	ov, err := (&OverviewService{Store: p.Store}).Get(ctx, site.ID, 7)
	if err != nil || len(ov.Tiles) != 4 || ov.Tiles[0].Source != "mxdp" {
		t.Fatalf("overview tiles = %+v, %v", ov.Tiles, err)
	}

	// Nothing personal in what the page gets.
	raw, _ := json.Marshal(s)
	ev, _ := p.Events(ctx, site.ID, "", 0)
	evRaw, _ := json.Marshal(ev)
	for _, leak := range []string{"Lin Secret", "lin@example.com"} {
		if strings.Contains(string(raw)+string(evRaw), leak) {
			t.Fatalf("summary or events carry %q", leak)
		}
	}
	if len(ev.Events) != 1 || ev.Events[0].Title != "<b>导出</b>太慢" || ev.Events[0].PersonID != "p1" {
		t.Fatalf("events = %+v", ev)
	}
}

func TestProductTilesNeedBindingAndData(t *testing.T) {
	st := openStore(t)
	site, _ := st.AddSite(ctx, "example.com", 1)
	if tiles, err := mxdpTiles(ctx, st, site, 28, ""); err != nil || len(tiles) != 0 {
		t.Fatalf("unbound tiles = %+v, %v", tiles, err)
	}
	st.BindMXDP(ctx, site.ID, "https://example.com/mxdp/v1")
	site, _ = st.Site(ctx, site.ID)
	if tiles, err := mxdpTiles(ctx, st, site, 28, ""); err != nil || len(tiles) != 0 {
		t.Fatalf("no data tiles = %+v, %v", tiles, err)
	}
	p := &ProductService{Store: st, Secrets: secret.NewMemory()}
	s, err := p.Summary(ctx, site.ID, 28)
	if err != nil || !s.Info.Bound || s.Window.HasData() || s.Window.Days != 28 || len(s.Tiles) != 0 {
		t.Fatalf("summary without data = %+v, %v", s, err)
	}
	// Only ops data: no user tiles.
	st.PutMXDPRequests(ctx, site.ID, "https://example.com/mxdp/v1", []store.MXDPRequest{{ID: "x", Day: "2026-11-08", Route: "GET /", Total: 4, Status5xx: 1}}, "", 1)
	tiles, err := mxdpTiles(ctx, st, site, 7, "")
	if err != nil || len(tiles) != 1 || tiles[0].Label != "5xx 比例" || tiles[0].Current != 0.25 || !tiles[0].NoPrevious {
		t.Fatalf("ops-only tiles = %+v, %v", tiles, err)
	}
}

func TestProductErrorsRequestsAI(t *testing.T) {
	p, srv, site := seededProduct(t)
	cur, err := p.Errors(ctx, site.ID, 28, false)
	if err != nil || cur.Release != "r2" || cur.AllReleases || len(cur.Errors) != 1 || cur.Errors[0].ID != "e_cur" || cur.Errors[0].Recent != 9 ||
		cur.Errors[0].File != "internal/api/usage.go" || cur.Errors[0].Line != 203 {
		t.Fatalf("current errors = %+v, %v", cur, err)
	}
	all, err := p.Errors(ctx, site.ID, 28, true)
	if err != nil || len(all.Errors) != 2 || all.Errors[0].ID != "e_cur" || all.Errors[1].ID != "e_old" {
		t.Fatalf("all errors = %+v, %v", all, err)
	}

	d, err := p.ErrorDetail(ctx, site.ID, "e_cur")
	if err != nil || d.Error.File != "internal/api/usage.go" || d.Error.Line != 203 || d.Repository != "github.com/acme/snap" || d.SourceRoot != "server" ||
		len(d.Samples) != 1 || !strings.Contains(d.Samples[0].Stack, "usage.go:203") || d.Samples[0].Status != 500 || d.Error.Total != 9 {
		t.Fatalf("detail = %+v, %v", d, err)
	}
	if n := srv.Count("/errors/e_cur"); n != 1 {
		t.Fatalf("detail requests = %d (it is read live)", n)
	}
	if _, err := p.ErrorDetail(ctx, site.ID, "e_nope"); err == nil || err.Error() != "产品里已经没有这个错误了（可能超过了保留期）" {
		t.Fatalf("unknown error: %v", err)
	}
	srv.Fail(1, 401)
	if _, err := p.ErrorDetail(ctx, site.ID, "e_cur"); err == nil || strings.Contains(err.Error(), mxdpTok) || !strings.Contains(err.Error(), "token 无效") {
		t.Fatalf("401: %v", err)
	}
	srv.Fail(3, 502)
	if _, err := p.ErrorDetail(ctx, site.ID, "e_cur"); err == nil || err.Error() != "产品数据接口出错（服务器 5xx），稍后再试" {
		t.Fatalf("5xx: %v", err)
	}
	p.Secrets.Delete(mxdpTokenKey(site.ID))
	if _, err := p.ErrorDetail(ctx, site.ID, "e_cur"); err == nil || !strings.Contains(err.Error(), "钥匙串") {
		t.Fatalf("no token: %v", err)
	}

	r, err := p.Requests(ctx, site.ID, 7, "p95")
	if err != nil || r.OrderBy != "p95" || len(r.Routes) != 2 || r.Routes[0].Route != "POST /b" || r.Totals.Total != 1010 || r.PrevTotals.Total != 500 {
		t.Fatalf("requests by p95 = %+v, %v", r, err)
	}
	// 28 days back the stored requests (from 2026-10-26) do not reach the
	// period before (from 2026-09-14): no previous totals, not zeros.
	r, err = p.Requests(ctx, site.ID, 28, "")
	if err != nil || r.OrderBy != "5xx" || r.Routes[0].Route != "GET /a" || r.Totals.Total != 1510 || r.PrevTotals != nil {
		t.Fatalf("requests by 5xx = %+v, %v", r, err)
	}
	if raw, _ := json.Marshal(r); !strings.Contains(string(raw), `"prevTotals":null`) {
		t.Fatalf("requests JSON = %s", raw)
	}
	s28, err := p.Summary(ctx, site.ID, 28)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tl := range s28.Tiles {
		if tl.Metric == "rate5xx" {
			found = true
			if !tl.NoPrevious || tl.Previous != 0 {
				t.Fatalf("5xx tile over 28 days = %+v", tl)
			}
		}
	}
	if !found {
		t.Fatalf("no 5xx tile over 28 days: %+v", s28.Tiles)
	}
	ai, err := p.AI(ctx, site.ID, 7)
	if err != nil || len(ai.Routes) != 1 || ai.Routes[0].Credential != "gpt-main" || ai.Routes[0].FailureRate != 0.05 {
		t.Fatalf("ai = %+v, %v", ai, err)
	}

	// An unbound site answers with empty lists, not errors.
	other, _ := p.Store.AddSite(ctx, "other.com", 1)
	if e, err := p.Errors(ctx, other.ID, 28, false); err != nil || e.Errors == nil || len(e.Errors) != 0 {
		t.Fatalf("unbound errors = %+v, %v", e, err)
	}
	if _, err := p.ErrorDetail(ctx, other.ID, "e_cur"); err == nil || err.Error() != "还没有绑定产品数据" {
		t.Fatalf("unbound detail: %v", err)
	}
}
