// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"errors"
	"reflect"
	"testing"
)

func TestMXDPPeopleAndEventQueries(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	other := boundSite(t, st, "other.com")
	if d, err := st.MXDPLatestDay(ctx, site.ID); err != nil || d != "" {
		t.Fatalf("empty latest = %q, %v", d, err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.PutMXDPPeople(ctx, site.ID, tb, []MXDPPerson{
		{ID: "p1", UpdatedAt: 1, Day: "2026-11-01", DisplayName: "Lin"},
		{ID: "p2", UpdatedAt: 1, Day: "2026-11-01"},
		{ID: "p3", UpdatedAt: 1, Day: "2026-11-03"},
		{ID: "p4", UpdatedAt: 1, Day: "2026-10-20"},
		{ID: "gone", UpdatedAt: 1, Day: "2026-11-02", Deleted: true},
	}, "", 1))
	must(st.PutMXDPPeople(ctx, other.ID, tb, []MXDPPerson{{ID: "x", UpdatedAt: 1, Day: "2026-11-02"}}, "", 1))
	must(st.PutMXDPEvents(ctx, site.ID, tb, []MXDPEvent{
		{ID: "a1", PersonID: "p1", Type: ActiveDayType, OccurredAt: 10, Day: "2026-11-01"},
		{ID: "a2", PersonID: "p2", Type: ActiveDayType, OccurredAt: 11, Day: "2026-11-01"},
		{ID: "a3", PersonID: "p1", Type: ActiveDayType, OccurredAt: 20, Day: "2026-11-02"},
		{ID: "a4", PersonID: "p4", Type: ActiveDayType, OccurredAt: 5, Day: "2026-10-30"},
		{ID: "f1", PersonID: "p1", Type: "feedback", OccurredAt: 30, Day: "2026-11-02", Title: "Export is slow"},
		{ID: "f2", PersonID: "p2", Type: "feedback", OccurredAt: 40, Day: "2026-11-03", Title: "Love it"},
		{ID: "s1", PersonID: "p2", Type: "signup", OccurredAt: 9, Day: "2026-11-01", Title: "Signed up"},
	}, "", 1))
	must(st.PutMXDPEvents(ctx, other.ID, tb, []MXDPEvent{{ID: "o", PersonID: "x", Type: ActiveDayType, OccurredAt: 1, Day: "2026-11-09"}}, "", 1))

	if d, _ := st.MXDPLatestDay(ctx, site.ID); d != "2026-11-03" {
		t.Fatalf("latest = %q", d)
	}
	nd, err := st.MXDPNewPeopleDaily(ctx, site.ID, "2026-11-01", "2026-11-03")
	if want := []DayValue{{"2026-11-01", 2}, {"2026-11-03", 1}}; err != nil || !reflect.DeepEqual(nd, want) {
		t.Fatalf("new daily = %+v, %v (tombstone and other site left out)", nd, err)
	}
	if n, _ := st.MXDPNewPeople(ctx, site.ID, "2026-11-01", "2026-11-03"); n != 3 {
		t.Fatalf("new people = %d", n)
	}
	ad, err := st.MXDPActiveDaily(ctx, site.ID, "2026-11-01", "2026-11-03")
	if want := []DayValue{{"2026-11-01", 2}, {"2026-11-02", 1}}; err != nil || !reflect.DeepEqual(ad, want) {
		t.Fatalf("active daily = %+v, %v", ad, err)
	}
	if n, _ := st.MXDPActivePeople(ctx, site.ID, "2026-11-01", "2026-11-03"); n != 2 {
		t.Fatalf("active people = %d", n)
	}
	if n, _ := st.MXDPActivePeople(ctx, site.ID, "2026-10-01", "2026-11-03"); n != 3 {
		t.Fatalf("active people over a month = %d", n)
	}
	if ok, _ := st.MXDPHasActiveDays(ctx, site.ID); !ok {
		t.Fatal("no active days")
	}
	types, err := st.MXDPEventTypes(ctx, site.ID, "2026-11-01", "2026-11-03")
	want := []MXDPEventTypeStat{{ActiveDayType, 3, 2}, {"feedback", 2, 2}, {"signup", 1, 1}}
	if err != nil || !reflect.DeepEqual(types, want) {
		t.Fatalf("types = %+v, %v", types, err)
	}
	days, err := st.MXDPEventDays(ctx, site.ID, "2026-11-02", "2026-11-03")
	wantDays := []MXDPTypeDay{{ActiveDayType, "2026-11-02", 1}, {"feedback", "2026-11-02", 1}, {"feedback", "2026-11-03", 1}}
	if err != nil || !reflect.DeepEqual(days, wantDays) {
		t.Fatalf("event days = %+v, %v", days, err)
	}
	recent, err := st.MXDPRecentEvents(ctx, site.ID, "", 2)
	if err != nil || len(recent) != 2 || recent[0].ID != "f2" || recent[1].ID != "f1" || recent[1].Title != "Export is slow" || recent[0].PersonID != "p2" {
		t.Fatalf("recent = %+v, %v (active_day left out, newest first)", recent, err)
	}
	if r, _ := st.MXDPRecentEvents(ctx, site.ID, ActiveDayType, 0); len(r) != 4 {
		t.Fatalf("recent active_day = %+v", r)
	}

	empty := boundSite(t, st, "empty.com")
	if ok, _ := st.MXDPHasActiveDays(ctx, empty.ID); ok {
		t.Fatal("active days on an empty site")
	}
	if r, err := st.MXDPEventTypes(ctx, empty.ID, "2026-11-01", "2026-11-03"); err != nil || r == nil || len(r) != 0 {
		t.Fatalf("empty types = %#v, %v", r, err)
	}
}

func TestMXDPErrorQueries(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	err := st.PutMXDPErrors(ctx, site.ID, tb, []MXDPError{
		{ID: "e_old", LastRelease: "r1", LastSeen: 100, Total: 50, Days: []MXDPErrorDay{{"2026-11-01", 40}}},
		{ID: "e_a", LastRelease: "r2", LastSeen: 300, Total: 9, File: "internal/a.go", Line: 12, Message: "boom",
			Days: []MXDPErrorDay{{"2026-10-20", 100}, {"2026-11-02", 2}, {"2026-11-03", 3}}},
		{ID: "e_b", LastRelease: "r2", LastSeen: 400, Total: 20, Days: []MXDPErrorDay{{"2026-11-03", 7}}},
		{ID: "e_c", LastRelease: "r2", LastSeen: 500, Total: 1}, // no daily counts yet
		{ID: "e_d", LastRelease: "r2", LastSeen: 50, Total: 4, Days: []MXDPErrorDay{{"2026-10-01", 4}}},
	}, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := st.MXDPErrors(ctx, MXDPErrorQuery{SiteID: site.ID, Release: "r2", From: "2026-11-01", To: "2026-11-03", Since: 200})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, e := range got {
		ids = append(ids, e.ID)
	}
	if !reflect.DeepEqual(ids, []string{"e_b", "e_a", "e_c"}) || got[1].Recent != 5 || got[1].Total != 9 || got[1].File != "internal/a.go" || got[1].Line != 12 || got[2].Recent != 0 {
		t.Fatalf("current release errors = %v %+v", ids, got)
	}
	all, err := st.MXDPErrors(ctx, MXDPErrorQuery{SiteID: site.ID, From: "2026-11-01", To: "2026-11-03", Since: 200, Limit: 2})
	if err != nil || len(all) != 2 || all[0].ID != "e_old" || all[1].ID != "e_b" {
		t.Fatalf("every release, limit 2 = %+v, %v", all, err)
	}
	daily, err := st.MXDPErrorDaily(ctx, site.ID, "r2", "2026-11-01", "2026-11-03")
	if want := []DayValue{{"2026-11-02", 2}, {"2026-11-03", 10}}; err != nil || !reflect.DeepEqual(daily, want) {
		t.Fatalf("error daily = %+v, %v", daily, err)
	}
	if d, _ := st.MXDPErrorDaily(ctx, site.ID, "", "2026-11-01", "2026-11-01"); len(d) != 1 || d[0].Value != 40 {
		t.Fatalf("error daily, every release = %+v", d)
	}
}

func TestMXDPRequestAndAIQueries(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	err := st.PutMXDPRequests(ctx, site.ID, tb, []MXDPRequest{
		{ID: "1a", Day: "2026-11-01", Route: "GET /a", Total: 100, Status5xx: 1, AvgMs: 10, P95Ms: 50, MaxMs: 90},
		{ID: "2a", Day: "2026-11-02", Route: "GET /a", Total: 300, Status5xx: 1, Status4xx: 3, AvgMs: 30, P95Ms: 100, MaxMs: 400},
		{ID: "1b", Day: "2026-11-01", Route: "POST /b", Total: 10, Status5xx: 2, AvgMs: 900, P95Ms: 2500, MaxMs: 3000},
		{ID: "1c", Day: "2026-11-01", Route: "GET /c", Total: 1000, AvgMs: 5, P95Ms: 10, MaxMs: 20},
		{ID: "0a", Day: "2026-10-01", Route: "GET /a", Total: 5, Status5xx: 5, P95Ms: 99999},
	}, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	tot, err := st.MXDPRequestTotals(ctx, site.ID, "2026-11-01", "2026-11-02")
	if want := (MXDPRequestTotals{Total: 1410, Status4xx: 3, Status5xx: 4, Routes: 3}); err != nil || tot != want {
		t.Fatalf("totals = %+v, %v", tot, err)
	}
	daily, err := st.MXDPRequestDaily(ctx, site.ID, "2026-11-01", "2026-11-02")
	if want := []MXDPRequestDay{{"2026-11-01", 1110, 3}, {"2026-11-02", 300, 1}}; err != nil || !reflect.DeepEqual(daily, want) {
		t.Fatalf("request daily = %+v, %v", daily, err)
	}
	by5, err := st.MXDPRoutes(ctx, site.ID, "2026-11-01", "2026-11-02", RouteBy5xx, 0)
	if err != nil || len(by5) != 3 {
		t.Fatalf("by 5xx = %+v, %v", by5, err)
	}
	// /b and /a both have 2 5xx; /b's rate (20%) is higher.
	if by5[0].Route != "POST /b" || by5[1].Route != "GET /a" || by5[2].Route != "GET /c" || by5[0].Rate5xx != 0.2 {
		t.Fatalf("by 5xx order = %+v", by5)
	}
	a := by5[1]
	// Weighted by requests: avg (10*100+30*300)/400 = 25, p95 (50*100+100*300)/400 = 87.5 → 88.
	if a.Total != 400 || a.Status4xx != 3 || a.AvgMs != 25 || a.P95Ms != 88 || a.WorstP95Ms != 100 || a.MaxMs != 400 {
		t.Fatalf("GET /a = %+v", a)
	}
	byP95, err := st.MXDPRoutes(ctx, site.ID, "2026-11-01", "2026-11-02", RouteByP95, 1)
	if err != nil || len(byP95) != 1 || byP95[0].Route != "POST /b" {
		t.Fatalf("by p95 = %+v, %v", byP95, err)
	}
	if _, err := st.MXDPRoutes(ctx, site.ID, "2026-11-01", "2026-11-02", "nope", 0); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("bad order: %v", err)
	}

	err = st.PutMXDPAI(ctx, site.ID, tb, []MXDPAI{
		{ID: "1", Day: "2026-11-01", Kind: "llm", Model: "default", Credential: "gpt-main", UpstreamModel: "gpt-x", Calls: 100, Failures: 1, Retried: 2,
			AvgMs: 1000, P95Ms: 2000, MaxMs: 5000, PromptTokens: 10, CompletionTokens: 5},
		{ID: "2", Day: "2026-11-02", Kind: "llm", Model: "default", Credential: "gpt-main", UpstreamModel: "gpt-x", Calls: 300, Failures: 3,
			AvgMs: 2000, P95Ms: 4000, MaxMs: 9000, PromptTokens: 30, CompletionTokens: 15},
		{ID: "3", Day: "2026-11-02", Kind: "llm", Model: "default", Calls: 4, Failures: 4},
		{ID: "4", Day: "2026-11-02", Kind: "image", Model: "img", Credential: "img-1", UpstreamModel: "img-up", Calls: 20, Images: 20},
	}, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	ai, err := st.MXDPAIRoutes(ctx, site.ID, "2026-11-01", "2026-11-02")
	if err != nil || len(ai) != 3 {
		t.Fatalf("ai = %+v, %v", ai, err)
	}
	g := ai[0]
	if g.Credential != "gpt-main" || g.Calls != 400 || g.Failures != 4 || g.Retried != 2 || g.FailureRate != 0.01 || g.AvgMs != 1750 || g.P95Ms != 3500 ||
		g.MaxMs != 9000 || g.PromptTokens != 40 || g.CompletionTokens != 20 {
		t.Fatalf("gpt-main = %+v", g)
	}
	if ai[1].Kind != "image" || ai[1].Images != 20 || ai[2].Credential != "" || ai[2].FailureRate != 1 {
		t.Fatalf("other routes = %+v", ai[1:])
	}
}

func TestMXDPEventBodies(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	other := boundSite(t, st, "other.com")
	if err := st.PutMXDPEvents(ctx, site.ID, tb, []MXDPEvent{
		{ID: "f1", PersonID: "p1", Type: "feedback", Day: "2026-11-02", Data: `{"body_markdown":"Export is slow","attributes":{"plan":"pro"}}`},
		{ID: "f2", PersonID: "p2", Type: "feedback", Day: "2026-11-02", Data: `{}`},
	}, "", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMXDPEvents(ctx, other.ID, tb, []MXDPEvent{{ID: "f1", PersonID: "x", Type: "feedback", Day: "2026-11-02", Data: `{"body_markdown":"other site"}`}}, "", 1); err != nil {
		t.Fatal(err)
	}
	got, err := st.MXDPEventBodies(ctx, site.ID, []string{"f1", "f2", "nope"})
	if err != nil || !reflect.DeepEqual(got, map[string]string{"f1": "Export is slow"}) {
		t.Fatalf("bodies = %v, %v", got, err)
	}
	if got, err := st.MXDPEventBodies(ctx, site.ID, nil); err != nil || len(got) != 0 {
		t.Fatalf("no ids = %v, %v", got, err)
	}
}

func TestMXDPFirstDays(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	other := boundSite(t, st, "other.com")
	if f, err := st.MXDPFirstDays(ctx, site.ID); err != nil || f != (MXDPFirstDays{}) {
		t.Fatalf("empty = %+v, %v", f, err)
	}
	if err := st.PutMXDPRequests(ctx, site.ID, tb, []MXDPRequest{{ID: "b", Day: "2026-11-02"}, {ID: "a", Day: "2026-10-20"}}, "", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMXDPAI(ctx, site.ID, tb, []MXDPAI{{ID: "a", Day: "2026-11-01"}}, "", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMXDPErrors(ctx, other.ID, tb, []MXDPError{{ID: "x", Days: []MXDPErrorDay{{Day: "2026-01-01", Total: 1}}}}, "", 1); err != nil {
		t.Fatal(err)
	}
	f, err := st.MXDPFirstDays(ctx, site.ID)
	if err != nil || f != (MXDPFirstDays{Requests: "2026-10-20", AI: "2026-11-01"}) {
		t.Fatalf("first days = %+v, %v", f, err)
	}
	if !MXDPCovers(f.Requests, "2026-10-20") || MXDPCovers(f.Requests, "2026-10-19") || MXDPCovers(f.ErrorDays, "2026-10-20") {
		t.Fatal("MXDPCovers")
	}
}
