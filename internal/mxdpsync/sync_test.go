// SPDX-License-Identifier: AGPL-3.0-or-later
package mxdpsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/mxdp"
	"github.com/sitemoment/sitemoment-desktop/internal/mxdp/mxdptest"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

var ctx = context.Background()

const token = "tok-0123456789abcdef0123456789abcdef-secret"

type tokens map[int64]string

func (t tokens) MXDPToken(id int64, _ string) (string, error) {
	if v, ok := t[id]; ok {
		return v, nil
	}
	return "", fmt.Errorf("no token: %w", mxdp.ErrUnauthorized)
}

// base is a past moment every fake record is stamped around (well outside
// the server's 30-second settle window).
var base = time.Now().Add(-72 * time.Hour).Unix()

type env struct {
	st   *store.Store
	site store.Site
	srv  *mxdptest.Server
	s    *Syncer
	now  time.Time
}

func setup(t *testing.T, scopes ...string) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	srv := mxdptest.New(t)
	if len(scopes) == 0 {
		scopes = []string{mxdp.ScopePeople, mxdp.ScopeOps}
	}
	srv.AddToken(token, scopes...)
	srv.SetProduct(mxdp.Product{ID: "snap", Name: "Snap", Release: "r2", Repository: "github.com/x/snap", SourceRoot: "server", Timezone: "Asia/Shanghai", RetentionDays: 90})
	site, _ := st.AddSite(ctx, "example.com", 1)
	if err := st.BindMXDP(ctx, site.ID, srv.APIBase()); err != nil {
		t.Fatal(err)
	}
	site, _ = st.Site(ctx, site.ID)
	e := &env{st: st, site: site, srv: srv, now: time.Now()}
	e.s = &Syncer{Store: st, Tokens: tokens{site.ID: token}, HTTP: srv.Client(), Now: func() time.Time { return e.now }}
	return e
}

func (e *env) counts(t *testing.T) store.MXDPCounts {
	t.Helper()
	c, err := e.st.MXDPCounts(ctx, e.site.ID)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func fill(srv *mxdptest.Server) {
	srv.PutPeople(mxdp.Person{ID: "u1", UpdatedAt: base, CreatedAt: base - 3600, DisplayName: "Lin", Locale: "en",
		Identities: []mxdp.Identity{{Kind: "email", Value: "lin@example.com", Verified: true}}, Attributes: map[string]any{"plan": "pro"}},
		mxdp.Person{ID: "u2", UpdatedAt: base + 1, CreatedAt: base - 7200, DisplayName: "Ann"})
	srv.PutEvents(mxdp.Event{ID: "signup_u1", PersonID: "u1", Type: "signup", OccurredAt: base - 3600, UpdatedAt: base, Title: "Signed up"},
		mxdp.Event{ID: "feedback_1", PersonID: "u1", Type: "feedback", OccurredAt: base, UpdatedAt: base + 2, Title: "Bug", BodyMarkdown: "it fails"},
		mxdp.Event{ID: "signup_u2", PersonID: "u2", Type: "signup", OccurredAt: base - 7200, UpdatedAt: base + 1, Title: "Signed up"})
	srv.PutErrors(mxdp.Error{ID: "e_1", UpdatedAt: base, Source: "server", Level: "error", Message: "boom", Location: mxdp.Location{File: "a.go", Line: 3, Function: "pkg.F"},
		FirstSeen: base - 100, LastSeen: base, FirstRelease: "r1", LastRelease: "r2", Count: 5,
		Daily: []mxdp.DayCount{{Day: 20261119, Count: 2}, {Day: 20261120, Count: 3}}})
	srv.PutRequests(mxdp.Request{ID: "20261120 GET /api/x", UpdatedAt: base, Day: 20261120, Route: "GET /api/x", Count: 10, Status5xx: 1,
		Latency: mxdp.Latency{AvgMs: 40, P50Ms: 25, P95Ms: 100, P99Ms: 250, MaxMs: 300}})
	srv.PutAI(mxdp.AI{ID: "20261120 llm default main gpt", UpdatedAt: base, Day: 20261120, Kind: "llm", Model: "default", Calls: 4, Failures: 1, PromptTokens: 99})
}

func TestFirstFullThenIncremental(t *testing.T) {
	e := setup(t)
	fill(e.srv)
	res, err := e.s.SyncSite(ctx, e.site)
	if err != nil || res.Requests != 6 || res.Remaining != 0 {
		t.Fatalf("first run = %+v, %v", res, err)
	}
	if c := e.counts(t); c != (store.MXDPCounts{People: 2, Events: 3, Errors: 1, ErrorDays: 2, Requests: 1, AI: 1}) {
		t.Fatalf("counts = %+v", c)
	}
	p, err := e.st.MXDPProduct(ctx, e.site.ID)
	if err != nil || p.ProductID != "snap" || p.CurrentRelease != "r2" || p.Timezone != "Asia/Shanghai" || len(p.Scopes) != 2 || !strings.Contains(p.Manifest, `"resources"`) {
		t.Fatalf("snapshot = %+v, %v", p, err)
	}
	u1, _ := e.st.MXDPPerson(ctx, e.site.ID, "u1")
	if u1.Day != mxdp.DayOf(base-3600, p2loc(t)) || !strings.Contains(u1.Data, "lin@example.com") || !strings.Contains(u1.Data, `"plan":"pro"`) {
		t.Fatalf("u1 = %+v", u1)
	}
	for _, h := range e.srv.Hits() {
		if strings.HasPrefix(h, "/requests") || strings.HasPrefix(h, "/ai") {
			if strings.Contains(h, "from=") || strings.Contains(h, "to=") {
				t.Errorf("requests/ai sent a day range: %s", h)
			}
		}
		if h != "/manifest" && !strings.Contains(h, "limit=500") {
			t.Errorf("hit without limit=500: %s", h)
		}
	}

	// Within 30 minutes: skipped without a request.
	e.srv.ResetHits()
	e.now = e.now.Add(29 * time.Minute)
	if res, err := e.s.SyncSite(ctx, e.site); err != nil || res.Requests != 0 || len(e.srv.Hits()) != 0 {
		t.Fatalf("second run = %+v, %v, hits %v", res, err, e.srv.Hits())
	}

	// Later: only what changed comes back, read from the saved cursors.
	e.now = e.now.Add(2 * time.Minute)
	e.srv.PutPeople(mxdp.Person{ID: "u3", UpdatedAt: base + 10, CreatedAt: base + 10})
	e.srv.PutErrors(mxdp.Error{ID: "e_1", UpdatedAt: base + 10, LastSeen: base + 10, Count: 9, Daily: []mxdp.DayCount{{Day: 20261120, Count: 7}}})
	res, err = e.s.SyncSite(ctx, e.site)
	if err != nil || res.Requests != 6 {
		t.Fatalf("incremental run = %+v, %v", res, err)
	}
	for _, h := range e.srv.Hits() {
		if h != "/manifest" && !strings.Contains(h, "cursor=") {
			t.Errorf("incremental hit without a cursor: %s", h)
		}
	}
	if c := e.counts(t); c.People != 3 || c.ErrorDays != 2 {
		t.Fatalf("counts = %+v", c)
	}
}

func p2loc(t *testing.T) *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestResumesAfterAnError(t *testing.T) {
	e := setup(t)
	e.s.pageSize = 2
	for i := 0; i < 5; i++ {
		e.srv.PutPeople(mxdp.Person{ID: fmt.Sprintf("u%d", i), UpdatedAt: base + int64(i)})
	}
	// manifest and the first people page succeed, the second is rate limited.
	e.srv.FailAfter(2)
	e.srv.RateLimit(1, 90*time.Second)
	res, err := e.s.SyncSite(ctx, e.site)
	if !errors.Is(err, mxdp.ErrRateLimited) || mxdp.RetryAfter(err) != 90*time.Second || res.Requests != 3 {
		t.Fatalf("interrupted run = %+v, %v", res, err)
	}
	if c := e.counts(t); c.People != 2 {
		t.Fatalf("stored before the error = %+v", c)
	}
	if last, _ := e.st.LastFetched(ctx, e.site.ID, "mxdp", "fetch"); last != 0 {
		t.Fatal("an interrupted run was recorded as complete")
	}
	e.srv.ResetHits()
	if _, err := e.s.SyncSite(ctx, e.site); err != nil {
		t.Fatal(err)
	}
	var people []string
	for _, h := range e.srv.Hits() {
		if strings.HasPrefix(h, "/people") {
			people = append(people, h)
		}
	}
	// The first page is not read again: two pages left (u2,u3 and u4).
	if len(people) != 2 || !strings.Contains(people[0], "cursor=") {
		t.Fatalf("people hits = %v", people)
	}
	if c := e.counts(t); c.People != 5 {
		t.Fatalf("counts = %+v", c)
	}
}

func TestInvalidCursorStartsOver(t *testing.T) {
	e := setup(t, mxdp.ScopePeople)
	e.srv.Disable(mxdp.ResourceEvents)
	fill(e.srv)
	if err := e.st.PutMXDPPeople(ctx, e.site.ID, e.site.MXDPBase, nil, "made-up", 1); err != nil {
		t.Fatal(err)
	}
	res, err := e.s.SyncSite(ctx, e.site)
	if err != nil || res.Requests != 3 || e.srv.Count("/people") != 2 {
		t.Fatalf("run = %+v, %v, hits %v", res, err, e.srv.Hits())
	}
	if c := e.counts(t); c.People != 2 {
		t.Fatalf("counts = %+v", c)
	}
	if cur, _ := e.st.MXDPCursor(ctx, e.site.ID, "people"); cur == "" || cur == "made-up" {
		t.Fatalf("cursor = %q", cur)
	}
}

func TestInvalidCursorTwiceFails(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.Migrate(ctx)
	people := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mxdp/v1/manifest" {
			w.Write([]byte(`{"protocol":"mxdp/1","product":{"id":"p"},"scopes":["people"],"resources":[{"name":"people"}]}`))
			return
		}
		people++
		w.WriteHeader(400)
		w.Write([]byte(`{"error":{"code":"invalid_cursor","message":"Unknown cursor"}}`))
	}))
	defer srv.Close()
	site, _ := st.AddSite(ctx, "example.com", 1)
	st.BindMXDP(ctx, site.ID, srv.URL+"/mxdp/v1")
	site, _ = st.Site(ctx, site.ID)
	s := &Syncer{Store: st, Tokens: tokens{site.ID: token}, HTTP: srv.Client()}
	if _, err := s.SyncSite(ctx, site); !errors.Is(err, mxdp.ErrInvalidCursor) || people != 2 {
		t.Fatalf("err %v after %d people requests", err, people)
	}
}

func TestTombstoneClearsProfileAndEvents(t *testing.T) {
	e := setup(t, mxdp.ScopePeople)
	fill(e.srv)
	if _, err := e.s.SyncSite(ctx, e.site); err != nil {
		t.Fatal(err)
	}
	e.srv.PutPeople(mxdp.Person{ID: "u1", UpdatedAt: base + 20, DisplayName: "Lin", Deleted: true, Reason: "opted_out"})
	e.now = e.now.Add(time.Hour)
	if _, err := e.s.SyncSite(ctx, e.site); err != nil {
		t.Fatal(err)
	}
	u1, _ := e.st.MXDPPerson(ctx, e.site.ID, "u1")
	if u1 != (store.MXDPPerson{ID: "u1", UpdatedAt: base + 20, Deleted: true, Reason: "opted_out"}) {
		t.Fatalf("tombstone = %+v", u1)
	}
	if c := e.counts(t); c.People != 2 || c.Events != 1 {
		t.Fatalf("counts = %+v (u1's two events must go)", c)
	}
}

func TestRevivedPersonGetsEventsBack(t *testing.T) {
	e := setup(t, mxdp.ScopePeople)
	fill(e.srv)
	if _, err := e.s.SyncSite(ctx, e.site); err != nil {
		t.Fatal(err)
	}
	e.srv.PutPeople(mxdp.Person{ID: "u1", UpdatedAt: base + 20, Deleted: true, Reason: "deleted"})
	e.now = e.now.Add(time.Hour)
	if _, err := e.s.SyncSite(ctx, e.site); err != nil {
		t.Fatal(err)
	}
	if c := e.counts(t); c.Events != 1 {
		t.Fatalf("counts while u1 is a tombstone = %+v", c)
	}
	// u1 comes back: their events, older than the events cursor, are read again.
	e.srv.PutPeople(mxdp.Person{ID: "u1", UpdatedAt: base + 30, CreatedAt: base - 3600, DisplayName: "Lin"})
	e.now = e.now.Add(time.Hour)
	e.srv.ResetHits()
	if _, err := e.s.SyncSite(ctx, e.site); err != nil {
		t.Fatal(err)
	}
	if c := e.counts(t); c.People != 2 || c.Events != 3 {
		t.Fatalf("counts after u1 came back = %+v", c)
	}
	if cur, _ := e.st.MXDPCursor(ctx, e.site.ID, "events"); cur == "" {
		t.Fatal("no events cursor after the re-read")
	}
}

func TestOnlyListedResources(t *testing.T) {
	e := setup(t, mxdp.ScopeOps)
	e.srv.Disable(mxdp.ResourceAI)
	fill(e.srv)
	res, err := e.s.SyncSite(ctx, e.site)
	if err != nil || res.Requests != 3 {
		t.Fatalf("run = %+v, %v", res, err)
	}
	for _, path := range []string{"/people", "/events", "/ai"} {
		if n := e.srv.Count(path); n != 0 {
			t.Errorf("%s requested %d times", path, n)
		}
	}
	if c := e.counts(t); c != (store.MXDPCounts{Errors: 1, ErrorDays: 2, Requests: 1}) {
		t.Fatalf("counts = %+v", c)
	}
}

func TestRequestCap(t *testing.T) {
	e := setup(t)
	e.s.pageSize = 1
	for i := 0; i < 250; i++ {
		e.srv.PutPeople(mxdp.Person{ID: fmt.Sprintf("u%03d", i), UpdatedAt: base + int64(i)})
	}
	fill(e.srv)
	res, err := e.s.SyncSite(ctx, e.site)
	if err != nil || res.Requests != DefaultMaxRequests || len(e.srv.Hits()) != DefaultMaxRequests || res.Remaining != 5 {
		t.Fatalf("capped run = %+v, %v, hits %d", res, err, len(e.srv.Hits()))
	}
	if last, _ := e.st.LastFetched(ctx, e.site.ID, "mxdp", "fetch"); last != 0 {
		t.Fatal("a capped run was recorded as complete")
	}
	// The next run carries on where this one stopped, and finishes.
	res, err = e.s.SyncSite(ctx, e.site)
	if err != nil || res.Remaining != 0 {
		t.Fatalf("second run = %+v, %v", res, err)
	}
	if c := e.counts(t); c.People != 252 || c.Events != 3 || c.AI != 1 {
		t.Fatalf("counts = %+v", c)
	}
}

func TestRebindStartsFresh(t *testing.T) {
	e := setup(t)
	fill(e.srv)
	if _, err := e.s.SyncSite(ctx, e.site); err != nil {
		t.Fatal(err)
	}
	other := mxdptest.New(t)
	other.AddToken(token, mxdp.ScopeOps)
	other.SetProduct(mxdp.Product{ID: "other"})
	other.PutRequests(mxdp.Request{ID: "20261121 GET /", Day: 20261121, UpdatedAt: base, Route: "GET /"})
	if err := e.st.BindMXDP(ctx, e.site.ID, other.APIBase()); err != nil {
		t.Fatal(err)
	}
	if c := e.counts(t); c != (store.MXDPCounts{}) {
		t.Fatalf("after rebind = %+v", c)
	}
	site, _ := e.st.Site(ctx, e.site.ID)
	e.s.HTTP = other.Client()
	res, err := e.s.SyncSite(ctx, site)
	if err != nil || res.Requests != 4 {
		t.Fatalf("run on the new base = %+v, %v", res, err)
	}
	if c := e.counts(t); c != (store.MXDPCounts{Requests: 1}) {
		t.Fatalf("counts = %+v", c)
	}
	if p, _ := e.st.MXDPProduct(ctx, e.site.ID); p.ProductID != "other" {
		t.Fatalf("snapshot = %+v", p)
	}
	for _, h := range other.Hits() {
		if strings.Contains(h, "cursor=") {
			t.Fatalf("old cursor sent to the new base: %s", h)
		}
	}
}

func TestErrorsNeverCarryTheToken(t *testing.T) {
	e := setup(t)
	fill(e.srv)
	check := func(name string, err error, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
		if err != nil && strings.Contains(err.Error(), token) {
			t.Errorf("%s: token in %q", name, err)
		}
	}
	_, err := (&Syncer{Store: e.st, Tokens: tokens{e.site.ID: token + "x"}, HTTP: e.srv.Client()}).SyncSite(ctx, e.site)
	check("wrong token", err, mxdp.ErrUnauthorized)
	_, err = (&Syncer{Store: e.st, Tokens: tokens{}, HTTP: e.srv.Client()}).SyncSite(ctx, e.site)
	check("no token", err, mxdp.ErrUnauthorized)
	e.srv.FailAfter(1)
	e.srv.Fail(1, 403)
	_, err = e.s.SyncSite(ctx, e.site)
	check("403", err, mxdp.ErrForbidden)
	e.st.BindMXDP(ctx, e.site.ID, "")
	_, err = e.s.SyncSite(ctx, store.Site{ID: e.site.ID})
	check("unbound", err, ErrNotBound)
	empty := mxdptest.New(t)
	e.st.BindMXDP(ctx, e.site.ID, empty.APIBase())
	site, _ := e.st.Site(ctx, e.site.ID)
	_, err = (&Syncer{Store: e.st, Tokens: tokens{e.site.ID: token}, HTTP: empty.Client()}).SyncSite(ctx, site)
	check("no MXDP", err, mxdp.ErrNotFound)
}

func TestActiveDayUsesTheServedDay(t *testing.T) {
	sh := p2loc(t)
	// occurred_at falls on 2026-11-20 in the manifest's time zone, but the
	// product says which day it counted (attributes.day); that one wins when valid.
	at := time.Date(2026, 11, 20, 23, 30, 0, 0, sh).Unix()
	got := events([]mxdp.Event{
		{ID: "a", Type: store.ActiveDayType, OccurredAt: at, Attributes: map[string]any{"day": float64(20261119)}},
		{ID: "b", Type: store.ActiveDayType, OccurredAt: at, Attributes: map[string]any{"day": json.Number("20261118")}},
		{ID: "c", Type: store.ActiveDayType, OccurredAt: at},
		{ID: "d", Type: store.ActiveDayType, OccurredAt: at, Attributes: map[string]any{"day": float64(20261340)}},
		{ID: "e", Type: store.ActiveDayType, OccurredAt: at, Attributes: map[string]any{"day": "20261119"}},
		{ID: "f", Type: store.ActiveDayType, OccurredAt: at, Attributes: map[string]any{"day": 2026111.9}},
		{ID: "g", Type: "feedback", OccurredAt: at, Attributes: map[string]any{"day": float64(20261119)}},
	}, sh)
	want := map[string]string{"a": "2026-11-19", "b": "2026-11-18", "c": "2026-11-20", "d": "2026-11-20", "e": "2026-11-20", "f": "2026-11-20", "g": "2026-11-20"}
	for _, e := range got {
		if e.Day != want[e.ID] {
			t.Errorf("%s: day %s, want %s", e.ID, e.Day, want[e.ID])
		}
	}
}
