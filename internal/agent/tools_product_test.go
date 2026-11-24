// SPDX-License-Identifier: AGPL-3.0-or-later
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// Recognisable personal data seeded into the people table: none of it may
// reach a tool result.
var personalData = []string{"Zelda", "Quartermaine", "zelda.q@secret-mail.test", "secret-mail.test", "Yorick", "Pemberton", "yorick@hidden.test",
	"hidden.test", "555-0199", "zq_handle"}

// fakeProduct serves live error details.
type fakeProduct struct {
	calls []string
	err   error
}

func (f *fakeProduct) ErrorDetail(_ context.Context, siteID int64, id string) (ProductErrorDetail, error) {
	f.calls = append(f.calls, id)
	if f.err != nil {
		return ProductErrorDetail{}, f.err
	}
	return ProductErrorDetail{
		Error: store.MXDPErrorStat{ID: id, Source: "server", Level: "error", Type: "*errors.errorString", Message: "quota failed for zelda.q@secret-mail.test",
			File: "internal/api/usage.go", Line: 203, Function: "api.usage", Route: "GET /api/usage", LastRelease: "r2", Total: 9, Recent: 9},
		Samples: []ProductErrorSample{{OccurredAt: unixAt("2026-11-08", 1), Release: "r2", Message: "quota failed for zelda.q@secret-mail.test",
			Stack: "api.usage\n\tinternal/api/usage.go:203", Route: "GET /api/usage", Path: "/api/usage?user=yorick@hidden.test", Status: 500, Platform: "web", Browser: "Chrome"}},
	}, nil
}

func unixAt(day string, hour int) int64 {
	t, _ := time.Parse(store.DayLayout, day)
	return t.Add(time.Duration(hour) * time.Hour).Unix()
}

// productEnv is a site bound to a seeded product: release r2, product data
// up to 2026-11-08.
func productEnv(t *testing.T) *Env {
	t.Helper()
	env := siteEnv(t, &Deps{})
	st, id := env.Store, env.Site.ID
	ok(t, st.BindMXDP(ctx, id, "https://demo.example/mxdp/v1"))
	site, err := st.Site(ctx, id)
	ok(t, err)
	env.Site = site
	ok(t, st.SaveMXDPProduct(ctx, site.MXDPBase, store.MXDPProduct{SiteID: id, ProductID: "demo", Name: "Demo", URL: "https://demo.example", CurrentRelease: "r2",
		Repository: "github.com/acme/snap", SourceRoot: "server", Timezone: "UTC", Scopes: []string{"people", "ops"},
		Manifest: `{"event_types":[{"type":"feedback","description":"用户反馈"},{"type":"signup","description":"注册"}]}`, FetchedAt: unixAt("2026-11-09", 0)}))
	ok(t, st.PutMXDPPeople(ctx, id, site.MXDPBase, []store.MXDPPerson{
		{ID: "p1", UpdatedAt: 1, Day: "2026-11-02", DisplayName: "Zelda Quartermaine", Locale: "en",
			Data: `{"identities":[{"kind":"email","value":"zelda.q@secret-mail.test"},{"kind":"handle","value":"zq_handle"}],"attributes":{"phone":"+1-555-0199"}}`},
		{ID: "p2", UpdatedAt: 1, Day: "2026-11-08", DisplayName: "Yorick Pemberton", Data: `{"identities":[{"kind":"email","value":"yorick@hidden.test"}]}`},
		{ID: "p3", UpdatedAt: 1, Day: "2026-10-30"},
	}, "", 1))
	evs := []store.MXDPEvent{}
	for _, a := range []struct{ p, day string }{{"p1", "2026-11-02"}, {"p1", "2026-11-08"}, {"p2", "2026-11-08"}, {"p3", "2026-10-31"}} {
		evs = append(evs, store.MXDPEvent{ID: "active_" + a.p + "_" + a.day, PersonID: a.p, Type: store.ActiveDayType, OccurredAt: unixAt(a.day, 5), Day: a.day, Title: "active"})
	}
	evs = append(evs,
		store.MXDPEvent{ID: "f1", PersonID: "p1", Type: "feedback", OccurredAt: unixAt("2026-11-07", 9), Day: "2026-11-07",
			Title: "Export slow — Zelda Quartermaine, mail zelda.q@secret-mail.test", Data: `{"body_markdown":"Hi, zq_handle here (zelda.q@secret-mail.test). ` + strings.Repeat("慢", 600) + `"}`},
		store.MXDPEvent{ID: "s2", PersonID: "p2", Type: "signup", OccurredAt: unixAt("2026-11-08", 2), Day: "2026-11-08", Title: "Signed up", Data: `{"body_markdown":"welcome"}`},
	)
	ok(t, st.PutMXDPEvents(ctx, id, site.MXDPBase, evs, "", 1))
	ok(t, st.PutMXDPErrors(ctx, id, site.MXDPBase, []store.MXDPError{
		{ID: "e_cur", UpdatedAt: 1, Source: "server", Level: "error", Message: "quota failed for zelda.q@secret-mail.test", File: "internal/api/usage.go", Line: 203,
			Route: "GET /api/usage", FirstSeen: unixAt("2026-11-01", 1), LastSeen: unixAt("2026-11-08", 1), FirstRelease: "r1", LastRelease: "r2", Total: 9,
			Days: []store.MXDPErrorDay{{Day: "2026-11-01", Total: 2}, {Day: "2026-11-08", Total: 7}}},
		{ID: "e_big", UpdatedAt: 1, Source: "web", Level: "error", Message: "TypeError", File: "web/app.ts", Line: 9, FirstSeen: unixAt("2026-11-05", 1),
			LastSeen: unixAt("2026-11-05", 2), FirstRelease: "r2", LastRelease: "r2", Total: 20, Days: []store.MXDPErrorDay{{Day: "2026-11-05", Total: 20}}},
		{ID: "e_old", UpdatedAt: 1, Source: "web", Message: "old", LastSeen: unixAt("2026-11-03", 1), FirstRelease: "r1", LastRelease: "r1", Total: 4,
			Days: []store.MXDPErrorDay{{Day: "2026-11-03", Total: 4}}},
	}, "", 1))
	ok(t, st.PutMXDPRequests(ctx, id, site.MXDPBase, []store.MXDPRequest{
		{ID: "1", Day: "2026-11-08", Route: "GET /a", Total: 1000, Status5xx: 10, P95Ms: 100},
		{ID: "2", Day: "2026-11-08", Route: "POST /b", Total: 10, P95Ms: 5000},
		{ID: "3", Day: "2026-10-26", Route: "GET /a", Total: 500, P95Ms: 50}, // the first day of the 7-day comparison
	}, "", 1))
	ok(t, st.PutMXDPAI(ctx, id, site.MXDPBase, []store.MXDPAI{
		{ID: "1", Day: "2026-11-08", Kind: "llm", Model: "default", Credential: "gpt-main", UpstreamModel: "m", Calls: 40, Failures: 2, Retried: 3, P95Ms: 900},
		{ID: "2", Day: "2026-10-26", Kind: "llm", Model: "default", Credential: "gpt-main", UpstreamModel: "m", Calls: 20},
		{ID: "3", Day: "2026-11-08", Kind: "llm", Model: "default", Calls: 5, Failures: 5},
	}, "", 1))
	return env
}

// output is everything a tool result shows: the text for the model and the card.
func output(t *testing.T, res *Result) string {
	t.Helper()
	card, err := json.Marshal(res.Card)
	ok(t, err)
	return res.Text + "\n" + string(card)
}

func TestProductOverview(t *testing.T) {
	env := productEnv(t)
	res, err := runProductOverview(ctx, env, map[string]any{"days": 7.0})
	ok(t, err)
	var out struct {
		Product                               struct{ Name, CurrentRelease, Repository, SourceRoot string }
		LatestDay, From, To, PrevFrom, PrevTo string
		Metrics                               []struct {
			Key      string
			Current  float64
			Previous *float64
		}
		EventTypes []struct {
			Type, Description          string
			Events, People, PrevEvents int64
		}
	}
	ok(t, json.Unmarshal([]byte(res.Text), &out))
	if out.Product.Name != "Demo" || out.Product.CurrentRelease != "r2" || out.Product.Repository != "github.com/acme/snap" || out.Product.SourceRoot != "server" ||
		out.LatestDay != "2026-11-08" || out.From != "2026-11-02" || out.PrevFrom != "2026-10-26" || out.PrevTo != "2026-11-01" {
		t.Fatalf("overview head = %s", res.Text)
	}
	const none = -1.0 // no previous value
	m := map[string][2]float64{}
	for _, x := range out.Metrics {
		prev := none
		if x.Previous != nil {
			prev = *x.Previous
		}
		m[x.Key] = [2]float64{x.Current, prev}
	}
	want := map[string][2]float64{
		"newPeople": {2, 1}, "activePeople": {2, 1},
		// e_cur 7 + e_big 20 this week; no comparison for the current release.
		"errorsCurrentRelease": {27, none}, "errorGroupsCurrentRelease": {2, none},
		"requests": {1010, 500}, "status5xx": {10, 0}, "rate5xx": {0.0099, 0},
		"aiCalls": {45, 20}, "aiFailures": {7, 0}, "aiRetried": {3, 0}, "aiFailureRate": {0.1556, 0},
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %v, want %v", k, m[k], v)
		}
	}
	if !strings.Contains(res.Text, "本期内当前版本仍在发生的错误的次数") {
		t.Errorf("errors metric name: %s", res.Text)
	}
	for _, row := range res.Card.Rows {
		if row[0] == "本期内当前版本仍在发生的错误的次数" && row[2] != "—" {
			t.Errorf("errors row = %v", row)
		}
	}
	if len(out.EventTypes) != 3 || out.EventTypes[0].Type != store.ActiveDayType || out.EventTypes[0].Events != 3 || out.EventTypes[0].PrevEvents != 1 {
		t.Fatalf("event types = %+v", out.EventTypes)
	}
	if res.Card == nil || res.Card.Rows[0][0] != "新增用户" || !strings.Contains(res.Card.Note, "当前版本 r2") {
		t.Fatalf("card = %+v", res.Card)
	}
}

func TestProductEvents(t *testing.T) {
	env := productEnv(t)
	res, err := runProductEvents(ctx, env, map[string]any{"days": 7.0})
	ok(t, err)
	var types struct {
		Rows []struct {
			Type, Description          string
			Events, People, PrevEvents int64
		}
	}
	ok(t, json.Unmarshal([]byte(res.Text), &types))
	// Most events first, then by type.
	if len(types.Rows) != 3 || types.Rows[0].Type != store.ActiveDayType || types.Rows[0].People != 2 || types.Rows[1].Type != "feedback" ||
		types.Rows[1].Description != "用户反馈" || types.Rows[2].Type != "signup" {
		t.Fatalf("types = %s", res.Text)
	}

	res, err = runProductEvents(ctx, env, map[string]any{"view": "daily", "days": 7.0})
	ok(t, err)
	var daily struct {
		Rows           []store.MXDPTypeDay
		NewPeopleDaily []store.DayValue
	}
	ok(t, json.Unmarshal([]byte(res.Text), &daily))
	if len(daily.Rows) != 4 || daily.Rows[0] != (store.MXDPTypeDay{Type: store.ActiveDayType, Day: "2026-11-02", Events: 1}) ||
		len(daily.NewPeopleDaily) != 2 || daily.NewPeopleDaily[1] != (store.DayValue{Day: "2026-11-08", Value: 1}) {
		t.Fatalf("daily = %s", res.Text)
	}
	res, err = runProductEvents(ctx, env, map[string]any{"view": "daily", "type": "signup"})
	ok(t, err)
	if !strings.Contains(res.Text, `"rows":[{"type":"signup","day":"2026-11-08","events":1}]`) || strings.Contains(res.Text, "newPeopleDaily") {
		t.Fatalf("daily signup = %s", res.Text)
	}

	res, err = runProductEvents(ctx, env, map[string]any{"view": "recent"})
	ok(t, err)
	var recent struct {
		Rows []struct{ ID, PersonID, Type, Title, Body string }
	}
	ok(t, json.Unmarshal([]byte(res.Text), &recent))
	// Newest first, active_day left out, no bodies unless asked.
	if len(recent.Rows) != 2 || recent.Rows[0].ID != "s2" || recent.Rows[0].PersonID != "p2" || recent.Rows[1].ID != "f1" || recent.Rows[1].Body != "" ||
		strings.Contains(res.Text, "body") || strings.Contains(res.Text, "welcome") {
		t.Fatalf("recent = %s", res.Text)
	}
	if !strings.Contains(recent.Rows[1].Title, "Export slow") || !strings.Contains(recent.Rows[1].Title, "[用户信息已隐去]") {
		t.Fatalf("title = %q", recent.Rows[1].Title)
	}

	res, err = runProductEvents(ctx, env, map[string]any{"view": "recent", "withBody": true, "limit": 1.0, "type": "feedback"})
	ok(t, err)
	ok(t, json.Unmarshal([]byte(res.Text), &recent))
	if len(recent.Rows) != 1 || recent.Rows[0].ID != "f1" {
		t.Fatalf("recent feedback = %s", res.Text)
	}
	body := recent.Rows[0].Body
	if n := utf8.RuneCountInString(body); n != bodyCap || !strings.HasPrefix(body, "Hi, [用户信息已隐去] here ([用户信息已隐去]).") {
		t.Fatalf("body (%d runes) = %q", n, body)
	}
	if _, err := runProductEvents(ctx, env, map[string]any{"view": "people"}); err == nil {
		t.Fatal("unknown view accepted")
	}
}

func TestProductErrors(t *testing.T) {
	env := productEnv(t)
	res, err := runProductErrors(ctx, env, map[string]any{"days": 7.0})
	ok(t, err)
	var list struct {
		Release     string
		AllReleases bool
		Rows        []struct {
			ID, Location, Message, LastRelease string
			Recent                             int64
		}
	}
	ok(t, json.Unmarshal([]byte(res.Text), &list))
	// Current release only, most occurrences in the window first.
	if list.Release != "r2" || list.AllReleases || len(list.Rows) != 2 || list.Rows[0].ID != "e_big" || list.Rows[0].Recent != 20 ||
		list.Rows[1].ID != "e_cur" || list.Rows[1].Recent != 7 || list.Rows[1].Location != "internal/api/usage.go:203" {
		t.Fatalf("errors = %s", res.Text)
	}
	if !strings.Contains(list.Rows[1].Message, "[邮箱已隐去]") {
		t.Fatalf("message = %q", list.Rows[1].Message)
	}
	res, err = runProductErrors(ctx, env, map[string]any{"allReleases": true, "days": 28.0, "limit": 2.0})
	ok(t, err)
	ok(t, json.Unmarshal([]byte(res.Text), &list))
	if !list.AllReleases || len(list.Rows) != 2 || list.Rows[0].ID != "e_big" || list.Rows[1].ID != "e_cur" {
		t.Fatalf("all releases = %s", res.Text)
	}
	res, err = runProductErrors(ctx, env, map[string]any{"allReleases": true, "days": 28.0})
	ok(t, err)
	if !strings.Contains(res.Text, `"id":"e_old"`) {
		t.Fatalf("all releases lack e_old: %s", res.Text)
	}

	// Detail: off without a Product backend, live through it otherwise.
	if _, err := runProductErrors(ctx, env, map[string]any{"id": "e_cur"}); err == nil || !strings.Contains(err.Error(), "不能实时读取") {
		t.Fatalf("detail without backend: %v", err)
	}
	fp := &fakeProduct{}
	env.Product = fp
	res, err = runProductErrors(ctx, env, map[string]any{"id": "e_cur"})
	ok(t, err)
	var d struct {
		Repository, SourceRoot string
		Error                  struct{ ID, Location string }
		Samples                []struct {
			Stack, Path string
			Status      int
		}
	}
	ok(t, json.Unmarshal([]byte(res.Text), &d))
	if len(fp.calls) != 1 || d.Repository != "github.com/acme/snap" || d.SourceRoot != "server" || d.Error.Location != "internal/api/usage.go:203" ||
		len(d.Samples) != 1 || d.Samples[0].Status != 500 || !strings.Contains(d.Samples[0].Stack, "usage.go:203") || d.Samples[0].Path != "" ||
		strings.Contains(res.Text, "/api/usage?") || strings.Contains(res.Text, "user=") {
		t.Fatalf("detail = %s (the route template stands in for the path)", res.Text)
	}
	if res.Card == nil || len(res.Card.Rows) != 1 || !strings.Contains(res.Card.Note, "internal/api/usage.go:203") {
		t.Fatalf("detail card = %+v", res.Card)
	}
	fp.err = errors.New("产品里已经没有这个错误了（可能超过了保留期）")
	if _, err := runProductErrors(ctx, env, map[string]any{"id": "gone"}); err == nil || !strings.Contains(err.Error(), "保留期") {
		t.Fatalf("detail error: %v", err)
	}
}

func TestProductRequestsAndAI(t *testing.T) {
	env := productEnv(t)
	res, err := runProductRequests(ctx, env, map[string]any{"days": 7.0})
	ok(t, err)
	var r struct {
		OrderBy    string
		Totals     struct{ Total, Status5xx int64 }
		PrevTotals struct{ Total int64 }
		Rows       []struct {
			Route     string
			P95Ms     int64
			PrevP95Ms *int64
			PrevTotal *int64
		}
	}
	ok(t, json.Unmarshal([]byte(res.Text), &r))
	if r.OrderBy != "5xx" || r.Totals.Total != 1010 || r.Totals.Status5xx != 10 || r.PrevTotals.Total != 500 || len(r.Rows) != 2 || r.Rows[0].Route != "GET /a" ||
		r.Rows[0].PrevP95Ms == nil || *r.Rows[0].PrevP95Ms != 50 || *r.Rows[0].PrevTotal != 500 || r.Rows[1].PrevP95Ms != nil {
		t.Fatalf("requests by 5xx = %s", res.Text)
	}
	res, err = runProductRequests(ctx, env, map[string]any{"days": 7.0, "orderBy": "p95", "limit": 1.0})
	ok(t, err)
	ok(t, json.Unmarshal([]byte(res.Text), &r))
	if r.OrderBy != "p95" || len(r.Rows) != 1 || r.Rows[0].Route != "POST /b" || r.Rows[0].P95Ms != 5000 {
		t.Fatalf("requests by p95 = %s", res.Text)
	}

	res, err = runProductAI(ctx, env, map[string]any{"days": 7.0})
	ok(t, err)
	var ai struct {
		Totals     struct{ Calls, Failures, Retried int64 }
		PrevTotals struct{ Calls int64 }
		Rows       []struct {
			Credential string
			Calls      int64
			PrevCalls  *int64
		}
	}
	ok(t, json.Unmarshal([]byte(res.Text), &ai))
	// Most calls first; the all-failed route has no credential and no earlier calls.
	if ai.Totals.Calls != 45 || ai.Totals.Failures != 7 || ai.Totals.Retried != 3 || ai.PrevTotals.Calls != 20 || len(ai.Rows) != 2 ||
		ai.Rows[0].Credential != "gpt-main" || ai.Rows[0].PrevCalls == nil || *ai.Rows[0].PrevCalls != 20 || ai.Rows[1].Credential != "" || ai.Rows[1].PrevCalls != nil {
		t.Fatalf("ai = %s", res.Text)
	}
	if res.Card.Rows[1][2] != "（全部失败）" {
		t.Fatalf("ai card = %+v", res.Card.Rows)
	}
}

// Before the oldest stored request / AI day there is no data, not zeros:
// no previous values at all.
func TestProductPreviousBeforeStoredData(t *testing.T) {
	env := productEnv(t)
	for name, run := range map[string]func(context.Context, *Env, map[string]any) (*Result, error){"requests": runProductRequests, "ai": runProductAI} {
		res, err := run(ctx, env, map[string]any{"days": 28.0})
		ok(t, err)
		var out struct {
			PrevTotals any
			Rows       []map[string]any
		}
		ok(t, json.Unmarshal([]byte(res.Text), &out))
		if out.PrevTotals != nil || len(out.Rows) == 0 || !strings.Contains(res.Text, "不是 0") {
			t.Errorf("%s over 28 days = %s", name, res.Text)
		}
		for _, r := range out.Rows {
			for k := range r {
				if strings.HasPrefix(k, "prev") {
					t.Errorf("%s row has %s: %s", name, k, res.Text)
				}
			}
		}
	}
	res, err := runProductOverview(ctx, env, map[string]any{"days": 28.0})
	ok(t, err)
	var out struct {
		Metrics []struct {
			Key      string
			Previous *float64
		}
	}
	ok(t, json.Unmarshal([]byte(res.Text), &out))
	seen := 0
	for _, m := range out.Metrics {
		switch m.Key {
		case "requests", "status5xx", "rate5xx", "aiCalls", "aiFailures", "aiRetried", "aiFailureRate":
			seen++
			if m.Previous != nil {
				t.Errorf("%s has a previous value %v", m.Key, *m.Previous)
			}
		case "newPeople":
			if m.Previous == nil {
				t.Error("new people lost their previous value")
			}
		}
	}
	if seen != 7 {
		t.Fatalf("metrics = %s", res.Text)
	}
}

// Plan 12, decision 5: no e-mail address, display name or other identity
// from the stored people in any product tool's output.
func TestProductToolsKeepPersonalDataOut(t *testing.T) {
	env := productEnv(t)
	env.Product = &fakeProduct{}
	calls := []struct {
		run  func(context.Context, *Env, map[string]any) (*Result, error)
		args map[string]any
	}{
		{runProductOverview, nil},
		{runProductEvents, nil},
		{runProductEvents, map[string]any{"view": "daily"}},
		{runProductEvents, map[string]any{"view": "recent"}},
		{runProductEvents, map[string]any{"view": "recent", "withBody": true}},
		{runProductErrors, nil},
		{runProductErrors, map[string]any{"allReleases": true}},
		{runProductErrors, map[string]any{"id": "e_cur"}},
		{runProductRequests, nil},
		{runProductRequests, map[string]any{"orderBy": "p95"}},
		{runProductAI, nil},
	}
	// The same calls redirected with site: from a session without a site
	// and from one on another site.
	other, err := env.Store.AddSite(ctx, "other.com", 1)
	ok(t, err)
	envs := []*Env{env, {Deps: env.Deps}, {Deps: env.Deps, Site: other}}
	for j, e := range envs {
		for i, c := range calls {
			args := map[string]any{}
			for k, v := range c.args {
				args[k] = v
			}
			if j > 0 {
				args["site"] = "example.com"
			}
			res, err := c.run(ctx, e, args)
			ok(t, err)
			out := output(t, res)
			if j > 0 && i == 0 && !strings.Contains(out, "Demo") {
				t.Errorf("env %d: product_overview with site did not read example.com: %s", j, out)
			}
			for _, pd := range personalData {
				if strings.Contains(strings.ToLower(out), strings.ToLower(pd)) {
					t.Errorf("env %d call %d (%v) shows %q: %s", j, i, args, pd, out)
				}
			}
		}
	}
}

func TestProductToolsNeedABoundSiteWithData(t *testing.T) {
	runs := map[string]func(context.Context, *Env, map[string]any) (*Result, error){}
	for _, tool := range productTools() {
		runs[tool.Name] = tool.Run
		if tool.Kind != KindLocal || tool.Label == "" || !json.Valid(tool.Params) {
			t.Errorf("%s: kind %q label %q params %s", tool.Name, tool.Kind, tool.Label, tool.Params)
		}
	}
	if len(runs) != 5 {
		t.Fatalf("product tools = %v", runs)
	}
	env := siteEnv(t, &Deps{})
	for name, run := range runs {
		if _, err := run(ctx, &Env{Deps: env.Deps}, nil); err == nil || !strings.Contains(err.Error(), "没有选站点") {
			t.Errorf("%s without a site: %v", name, err)
		}
		if _, err := run(ctx, env, nil); err == nil || !strings.Contains(err.Error(), "没有绑定产品数据") {
			t.Errorf("%s on an unbound site: %v", name, err)
		}
	}
	ok(t, env.Store.BindMXDP(ctx, env.Site.ID, "https://demo.example"))
	site, err := env.Store.Site(ctx, env.Site.ID)
	ok(t, err)
	env.Site = site
	for name, run := range runs {
		_, err := run(ctx, env, nil)
		if name == "product_events" {
			// recent needs no window: an empty list.
			res, rerr := run(ctx, env, map[string]any{"view": "recent"})
			ok(t, rerr)
			if !strings.Contains(res.Text, `"rows":[]`) {
				t.Errorf("recent without data = %s", res.Text)
			}
		}
		if err == nil || !strings.Contains(err.Error(), "还没有产品数据") {
			t.Errorf("%s without data: %v", name, err)
		}
	}
}

func TestProductToolsOfferedOnlyWithMXDP(t *testing.T) {
	a := New(openStore(t), nil, &Deps{}, nil)
	names := func(site store.Site) map[string]bool {
		tools, _ := a.toolset(ctx, &Env{Deps: a.Deps, Site: site}, ModeFreeOnly)
		out := map[string]bool{}
		for _, t := range tools {
			out[t.Name] = true
		}
		return out
	}
	product := []string{"product_overview", "product_events", "product_errors", "product_requests", "product_ai"}
	for _, site := range []store.Site{{}, {MXDPBase: "https://demo.example"}, {ID: 1, Host: "example.com"}} {
		n := names(site)
		for _, p := range product {
			if n[p] {
				t.Errorf("%s offered for %+v", p, site)
			}
		}
	}
	n := names(store.Site{ID: 1, Host: "example.com", MXDPBase: "https://demo.example/mxdp/v1"})
	for _, p := range product {
		if !n[p] {
			t.Errorf("%s not offered for a bound site", p)
		}
	}
	if !n["gsc_query"] {
		t.Error("local tools missing")
	}
}

func TestScrubPhones(t *testing.T) {
	for in, want := range map[string]string{
		"call 13800138000 now":                      "call [号码已隐去] now",
		"电话：+86 138 0013 8000。":                     "电话：[号码已隐去]。",
		"tel +1-555-0199":                           "tel [号码已隐去]",
		"GET /users/13800138000/orders":             "GET /users/[号码已隐去]/orders",
		"phone=555-1234567&x=1":                     "phone=[号码已隐去]&x=1",
		"(010) 6234-5678":                           "(010) [号码已隐去]",
		"unix 1795184540":                           "unix [号码已隐去]",
		"usage.go:203 status 500 id 4821":           "usage.go:203 status 500 id 4821",
		"took 1234567ms, 2500000 bytes?":            "took 1234567ms, [号码已隐去] bytes?",
		"2026-11-20 12:30:45 day 20261120":          "2026-11-20 12:30:45 day 20261120",
		"order ord_12345678 hex a1234567 v1.2.3":    "order ord_12345678 hex a1234567 v1.2.3",
		"ratio 0.12345678 total 1,234,567":          "ratio 0.12345678 total 1,234,567",
		"uuid 550e8400-e29b-41d4-a716-446655440000": "uuid 550e8400-e29b-41d4-a716-446655440000",
		"Error 1054 (42S22) at 2026-11-20":          "Error 1054 (42S22) at 2026-11-20",
		"short 123456 ok":                           "short 123456 ok",
	} {
		if got := scrub(in, 200); got != want {
			t.Errorf("scrub(%q) = %q, want %q", in, got, want)
		}
	}
	// Stacks keep their numbers (columns of minified scripts, goroutine ids).
	stack := "goroutine 12345678 [running]:\nmain.f(0xc000123456)\n\t/app/main.go:42 +0x1d4\nat t (https://x.example/app.js:1:1234567) a@b.example"
	if got, want := scrubStack(stack, 4000), strings.Replace(stack, "a@b.example", "[邮箱已隐去]", 1); got != want {
		t.Errorf("scrubStack = %q", got)
	}
}

func TestMaskable(t *testing.T) {
	for v, want := range map[string]bool{"王伟": true, "李": false, "Li": false, "Lin": true, "Zoë": true, "Jo": false, "Zö": true, "12": false} {
		if got := maskable(v); got != want {
			t.Errorf("maskable(%q) = %v", v, got)
		}
	}
}

func TestPersonDataInEventsAndSamples(t *testing.T) {
	env := productEnv(t)
	st, id := env.Store, env.Site.ID
	ok(t, st.PutMXDPPeople(ctx, id, env.Site.MXDPBase, []store.MXDPPerson{{ID: "13800138000", UpdatedAt: 1, Day: "2026-11-08", DisplayName: "王伟"}}, "", 1))
	ok(t, st.PutMXDPEvents(ctx, id, env.Site.MXDPBase, []store.MXDPEvent{{ID: "fx", PersonID: "13800138000", Type: "feedback",
		OccurredAt: unixAt("2026-11-09", 1), Day: "2026-11-09", Title: "王伟说导出慢，回电 139-1234-5678"}}, "", 1))
	res, err := runProductEvents(ctx, env, map[string]any{"view": "recent", "limit": 1.0})
	ok(t, err)
	for _, leak := range []string{"王伟", "13800138000", "139-1234-5678"} {
		if strings.Contains(res.Text, leak) || strings.Contains(fmt.Sprint(res.Card.Rows), leak) {
			t.Errorf("recent events carry %q: %s / %v", leak, res.Text, res.Card.Rows)
		}
	}
	if !strings.Contains(res.Text, "[用户信息已隐去]说导出慢") {
		t.Errorf("name not masked: %s", res.Text)
	}

	// A sample without a route template sends the path without its query, scrubbed.
	if r, p := samplePath("", "", "/u/13800138000/reset?token=abc#x"); r != "" || p != "/u/[号码已隐去]/reset" {
		t.Errorf("samplePath = %q, %q", r, p)
	}
	if r, p := samplePath("", "GET /u/{id}/reset", "/u/13800138000/reset?token=abc"); r != "GET /u/{id}/reset" || p != "" {
		t.Errorf("samplePath with a group route = %q, %q", r, p)
	}
}

func TestScrub(t *testing.T) {
	if got := scrub("mail a.b+c@x-y.example.co.uk now", 100); got != "mail [邮箱已隐去] now" {
		t.Fatalf("scrub = %q", got)
	}
	if got := scrub("github.com/acme/snap@v1.2.3/x.go:10", 100); got != "github.com/acme/snap@v1.2.3/x.go:10" {
		t.Fatalf("module path = %q", got)
	}
}
