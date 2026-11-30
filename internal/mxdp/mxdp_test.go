// SPDX-License-Identifier: AGPL-3.0-or-later
package mxdp_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/mxdp"
	"github.com/sitemoment/sitemoment-desktop/internal/mxdp/mxdptest"
)

var ctx = context.Background()

const (
	tokAll    = "tok-all-0123456789abcdef0123456789abcdef"
	tokOps    = "tok-ops-0123456789abcdef0123456789abcdef"
	tokPeople = "tok-ppl-0123456789abcdef0123456789abcdef"
)

func fake(t *testing.T) (*mxdptest.Server, *mxdp.Client) {
	t.Helper()
	s := mxdptest.New(t)
	s.AddToken(tokAll, mxdp.ScopePeople, mxdp.ScopeOps)
	s.AddToken(tokOps, mxdp.ScopeOps)
	s.AddToken(tokPeople, mxdp.ScopePeople)
	return s, &mxdp.Client{HTTP: s.Client(), Base: s.APIBase(), Token: tokAll}
}

func TestNormalizeBase(t *testing.T) {
	for in, want := range map[string]string{
		"https://Example.com":                  "https://example.com/mxdp/v1",
		"https://example.com/":                 "https://example.com/mxdp/v1",
		" https://example.com/mxdp/v1 ":        "https://example.com/mxdp/v1",
		"https://example.com/mxdp/v1/":         "https://example.com/mxdp/v1",
		"https://example.com/mxdp/v1/manifest": "https://example.com/mxdp/v1",
		"https://example.com/app":              "https://example.com/app/mxdp/v1",
		"https://example.com:8443/mxdp/v1":     "https://example.com:8443/mxdp/v1",
		"http://localhost:8080":                "http://localhost:8080/mxdp/v1",
		"http://127.0.0.1:9/mxdp/v1":           "http://127.0.0.1:9/mxdp/v1",
	} {
		if got, err := mxdp.NormalizeBase(in); err != nil || got != want {
			t.Errorf("NormalizeBase(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "example.com", "http://example.com", "ftp://example.com", "https://",
		"https://user:pw@example.com", "https://example.com/?x=1", "https://example.com/#a", "http://10.0.0.1", "https://exa mple.com"} {
		if got, err := mxdp.NormalizeBase(in); !errors.Is(err, mxdp.ErrBadBase) {
			t.Errorf("NormalizeBase(%q) = %q, %v; want ErrBadBase", in, got, err)
		}
	}
}

func TestManifestListsPermittedResources(t *testing.T) {
	s, c := fake(t)
	s.SetProduct(mxdp.Product{ID: "snap", Name: "Snap", Release: "655eebb", Repository: "github.com/x/snap", SourceRoot: "server", Timezone: "Asia/Shanghai", RetentionDays: 90})
	m, err := c.Manifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if m.Product.ID != "snap" || m.Product.Release != "655eebb" || len(m.Raw) == 0 || m.Location().String() != "Asia/Shanghai" {
		t.Fatalf("manifest = %+v", m)
	}
	for _, r := range mxdp.Resources {
		if !m.Has(r) {
			t.Errorf("all-scope manifest lacks %s", r)
		}
	}
	c.Token = tokOps
	m, err = c.Manifest(ctx)
	if err != nil || m.Has("people") || m.Has("events") || !m.Has("errors") || !m.Has("ai") || len(m.Scopes) != 1 {
		t.Fatalf("ops manifest = %+v, %v", m, err)
	}
	s.Disable("ai")
	if m, _ = c.Manifest(ctx); m.Has("ai") {
		t.Fatal("disabled resource listed")
	}
}

func TestManifestRejectsOtherProtocols(t *testing.T) {
	for _, body := range []string{`{"protocol":"gcsp/1","product":{"id":"x"}}`, `{"protocol":"mxdp/1","product":{"id":""}}`, `not json`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		c := &mxdp.Client{HTTP: srv.Client(), Base: srv.URL, Token: tokAll}
		if _, err := c.Manifest(ctx); !errors.Is(err, mxdp.ErrProtocol) {
			t.Errorf("%s: %v", body, err)
		}
		srv.Close()
	}
}

func TestPaginationAndIncrement(t *testing.T) {
	s, c := fake(t)
	for i, id := range []string{"u_1", "u_2", "u_3", "u_4", "u_5"} {
		s.PutPeople(mxdp.Person{ID: id, UpdatedAt: int64(1000 + i/2), CreatedAt: 900, DisplayName: "P" + id})
	}
	// Changed a moment ago: not served until it has settled.
	s.PutPeople(mxdp.Person{ID: "u_6", UpdatedAt: time.Now().Unix()})

	var got []string
	cur := ""
	pages := 0
	for {
		p, err := c.People(ctx, mxdp.Params{Limit: 2, Cursor: cur})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, it := range p.Items {
			got = append(got, it.ID)
		}
		if p.NextCursor == "" {
			t.Fatal("no next_cursor")
		}
		cur = p.NextCursor
		if !p.HasMore {
			break
		}
	}
	if strings.Join(got, ",") != "u_1,u_2,u_3,u_4,u_5" || pages != 3 {
		t.Fatalf("got %v in %d pages", got, pages)
	}
	// Nothing new: an empty page that still carries a cursor.
	p, err := c.People(ctx, mxdp.Params{Limit: 2, Cursor: cur})
	if err != nil || len(p.Items) != 0 || p.HasMore || p.NextCursor == "" {
		t.Fatalf("idle page = %+v, %v", p, err)
	}
	// A change comes back after the cursor.
	s.PutPeople(mxdp.Person{ID: "u_2", UpdatedAt: 2000, DisplayName: "changed"})
	p, err = c.People(ctx, mxdp.Params{Limit: 500, Cursor: cur})
	if err != nil || len(p.Items) != 1 || p.Items[0].DisplayName != "changed" {
		t.Fatalf("changed page = %+v, %v", p, err)
	}
}

func TestTombstonesAndFilters(t *testing.T) {
	s, c := fake(t)
	s.PutPeople(mxdp.Person{ID: "u_1", UpdatedAt: 10, DisplayName: "Lin", Identities: []mxdp.Identity{{Kind: "email", Value: "lin@example.com"}}},
		mxdp.Person{ID: "u_2", UpdatedAt: 11, DisplayName: "Gone", Deleted: true, Reason: "banned"})
	s.PutEvents(mxdp.Event{ID: "e1", PersonID: "u_1", Type: "signup", OccurredAt: 5, UpdatedAt: 10, Title: "Signed up"},
		mxdp.Event{ID: "e2", PersonID: "u_2", Type: "signup", OccurredAt: 5, UpdatedAt: 10, Title: "hidden"},
		mxdp.Event{ID: "e3", PersonID: "u_1", Type: "feedback", OccurredAt: 6, UpdatedAt: 12, Title: "Bug"})
	p, err := c.People(ctx, mxdp.Params{})
	if err != nil || len(p.Items) != 2 {
		t.Fatal(p, err)
	}
	if ts := p.Items[1]; !ts.Deleted || ts.Reason != "deleted" || ts.DisplayName != "" || ts.Identities != nil {
		t.Fatalf("tombstone = %+v", ts)
	}
	ev, err := c.Events(ctx, mxdp.Params{Types: []string{"signup"}})
	if err != nil || len(ev.Items) != 1 || ev.Items[0].ID != "e1" {
		t.Fatalf("signup events = %+v, %v", ev, err)
	}
	// The cursor remembers the filter.
	if _, err := c.Events(ctx, mxdp.Params{Types: []string{"feedback"}, Cursor: ev.NextCursor}); !errors.Is(err, mxdp.ErrInvalidCursor) {
		t.Fatalf("changed filter: %v", err)
	}
	if _, err := c.Events(ctx, mxdp.Params{Cursor: "garbage"}); !errors.Is(err, mxdp.ErrInvalidCursor) || errors.Is(err, mxdp.ErrBadRequest) {
		t.Fatalf("garbage cursor: %v", err)
	}
	if _, err := c.Events(ctx, mxdp.Params{Types: []string{"nope"}}); !errors.Is(err, mxdp.ErrBadRequest) || errors.Is(err, mxdp.ErrInvalidCursor) {
		t.Fatalf("unknown type: %v", err)
	}
	s.PutRequests(mxdp.Request{ID: "20261119 GET /a", Day: 20261119, UpdatedAt: 10, Route: "GET /a", Count: 3},
		mxdp.Request{ID: "20261120 GET /a", Day: 20261120, UpdatedAt: 11, Route: "GET /a", Count: 4, Status5xx: 1, Latency: mxdp.Latency{P95Ms: 250}})
	r, err := c.Requests(ctx, mxdp.Params{From: 20261120})
	if err != nil || len(r.Items) != 1 || r.Items[0].Status5xx != 1 || r.Items[0].P95Ms != 250 {
		t.Fatalf("requests = %+v, %v", r, err)
	}
}

func TestErrorDetail(t *testing.T) {
	s, c := fake(t)
	s.PutErrors(mxdp.Error{ID: "e_1", UpdatedAt: 10, Source: "server", Location: mxdp.Location{File: "a.go", Line: 3, Function: "pkg.F"},
		Daily: []mxdp.DayCount{{Day: 20261120, Count: 2}}, Samples: []mxdp.Sample{{Stack: "pkg.F\n\ta.go:3", Status: 500}}})
	l, err := c.Errors(ctx, mxdp.Params{})
	if err != nil || len(l.Items) != 1 || l.Items[0].Samples != nil || l.Items[0].Daily[0].Count != 2 || l.Items[0].Location.Line != 3 {
		t.Fatalf("errors = %+v, %v", l, err)
	}
	d, err := c.ErrorDetail(ctx, "e_1")
	if err != nil || len(d.Samples) != 1 || d.Samples[0].Status != 500 {
		t.Fatalf("detail = %+v, %v", d, err)
	}
	if _, err := c.ErrorDetail(ctx, "e_missing"); !errors.Is(err, mxdp.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestErrorCodes(t *testing.T) {
	s, c := fake(t)
	bad := *c
	bad.Token = "wrong-0123456789abcdef0123456789abcdef"
	if _, err := bad.Manifest(ctx); !errors.Is(err, mxdp.ErrUnauthorized) {
		t.Errorf("bad token: %v", err)
	}
	ops := *c
	ops.Token = tokOps
	if _, err := ops.People(ctx, mxdp.Params{}); !errors.Is(err, mxdp.ErrForbidden) {
		t.Errorf("ops token on people: %v", err)
	}
	ppl := *c
	ppl.Token = tokPeople
	if _, err := ppl.AI(ctx, mxdp.Params{}); !errors.Is(err, mxdp.ErrForbidden) {
		t.Errorf("people token on ai: %v", err)
	}
	s.Disable("requests")
	if _, err := c.Requests(ctx, mxdp.Params{}); !errors.Is(err, mxdp.ErrNotFound) {
		t.Errorf("disabled resource: %v", err)
	}
	s.RateLimit(1, 42*time.Second)
	_, err := c.Errors(ctx, mxdp.Params{})
	if !errors.Is(err, mxdp.ErrRateLimited) || mxdp.RetryAfter(err) != 42*time.Second {
		t.Errorf("429: %v (retry after %s)", err, mxdp.RetryAfter(err))
	}
	var apiErr *mxdp.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 429 || apiErr.Code != "rate_limited" || apiErr.Path != "/errors" {
		t.Errorf("APIError = %+v", apiErr)
	}
	for _, e := range []error{mxdp.ErrUnauthorized, mxdp.ErrForbidden, mxdp.ErrNotFound, mxdp.ErrInvalidCursor, mxdp.ErrServer} {
		if errors.Is(err, e) {
			t.Errorf("429 also matches %v", e)
		}
	}

	// No token configured: every path is a bare 404.
	empty := mxdptest.New(t)
	ec := &mxdp.Client{HTTP: empty.Client(), Base: empty.URL, Token: tokAll}
	if _, err := ec.Manifest(ctx); !errors.Is(err, mxdp.ErrNotFound) {
		t.Errorf("no tokens: %v", err)
	}
}

func TestRetriesServerErrors(t *testing.T) {
	s, c := fake(t)
	var slept []time.Duration
	mxdp.SetSleep(c, func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil })
	s.Fail(2, 503)
	if _, err := c.Manifest(ctx); err != nil || s.Count("/manifest") != 3 || len(slept) != 2 {
		t.Fatalf("two 503s then OK: %v, hits %d, slept %v", err, s.Count("/manifest"), slept)
	}
	s.ResetHits()
	s.Fail(5, 500)
	if _, err := c.Manifest(ctx); !errors.Is(err, mxdp.ErrServer) || s.Count("/manifest") != 3 {
		t.Fatalf("persistent 500: %v, hits %d", err, s.Count("/manifest"))
	}
	// 4xx and 429 are not retried by the client.
	s.ResetHits()
	s.RateLimit(1, time.Second)
	if _, err := c.Manifest(ctx); !errors.Is(err, mxdp.ErrRateLimited) || s.Count("/manifest") != 1 {
		t.Fatalf("429: %v, hits %d", err, s.Count("/manifest"))
	}
}

func TestIgnoresUnknownFieldsAndCapsBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"items":[{"id":"20261120 GET /","day":20261120,"count":3,"future_field":{"x":1},"p95_ms":10}],"next_cursor":"c1","has_more":false,"extra":true}`))
	}))
	defer srv.Close()
	c := &mxdp.Client{HTTP: srv.Client(), Base: srv.URL, Token: tokAll}
	p, err := c.Requests(ctx, mxdp.Params{})
	if err != nil || len(p.Items) != 1 || p.Items[0].Count != 3 || p.Items[0].P95Ms != 10 || p.NextCursor != "c1" {
		t.Fatalf("page = %+v, %v", p, err)
	}
	restore := mxdp.SetMaxBody(16)
	defer restore()
	if _, err := c.Requests(ctx, mxdp.Params{}); !errors.Is(err, mxdp.ErrTooLarge) {
		t.Fatalf("over the cap: %v", err)
	}
}

func TestTokenNeverInErrors(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/mxdp/v1/redirect/manifest":
			http.Redirect(w, r, "https://elsewhere.example/steal", http.StatusFound)
		default:
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"bad token ` + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") + `"}}`))
		}
	}))
	defer srv.Close()
	c := &mxdp.Client{HTTP: srv.Client(), Base: srv.URL, Token: tokAll}
	_, err := c.Manifest(ctx)
	if auth != "Bearer "+tokAll || err == nil || strings.Contains(err.Error(), tokAll) {
		t.Fatalf("auth %q, err %v", auth, err)
	}
	// A redirect is not followed (the token would go along).
	c.Base = srv.URL + "/redirect"
	if _, err := c.Manifest(ctx); err == nil || strings.Contains(err.Error(), tokAll) {
		t.Fatalf("redirect: %v", err)
	}
	// Transport errors carry neither the URL nor the token.
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	dc := &mxdp.Client{HTTP: dead.Client(), Base: dead.URL, Token: tokAll}
	mxdp.SetSleep(dc, func(context.Context, time.Duration) error { return nil })
	if _, err := dc.People(ctx, mxdp.Params{Cursor: "cur"}); err == nil || strings.Contains(err.Error(), tokAll) || strings.Contains(err.Error(), "cursor=") {
		t.Fatalf("transport: %v", err)
	}
}

func TestFormatDay(t *testing.T) {
	if d, err := mxdp.FormatDay(20261120); err != nil || d != "2026-11-20" {
		t.Fatalf("FormatDay = %q, %v", d, err)
	}
	for _, bad := range []int{0, 2026112, 20261340, -20261120} {
		if _, err := mxdp.FormatDay(bad); err == nil {
			t.Errorf("FormatDay(%d) accepted", bad)
		}
	}
	loc, _ := time.LoadLocation("Asia/Shanghai")
	if d := mxdp.DayOf(time.Date(2026, 11, 20, 20, 0, 0, 0, time.UTC).Unix(), loc); d != "2026-11-21" {
		t.Fatalf("DayOf = %q", d)
	}
}
