// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mxdptest is a fake MXDP/1 server on httptest for tests: bearer
// tokens with scopes, a manifest listing only what the token may read,
// cursor pagination by (updated_at, id) that skips records changed in the
// last 30 seconds, invalid_cursor when the filters change, tombstones, 404
// everywhere while no token is configured, and forced 429s and 5xx.
package mxdptest

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/mxdp"
)

// Settle is how recent a change has to be for lists to leave it out.
const Settle = 30 * time.Second

// Server is the fake. Its methods are safe to call while it serves.
type Server struct {
	*httptest.Server

	mu         sync.Mutex
	now        func() time.Time
	product    mxdp.Product
	tokens     map[string][]string
	off        map[string]bool
	attributes []mxdp.Attribute
	eventTypes []mxdp.EventType
	people     map[string]mxdp.Person
	events     map[string]mxdp.Event
	errs       map[string]mxdp.Error
	requests   map[string]mxdp.Request
	ai         map[string]mxdp.AI
	limited    int
	retryAfter time.Duration
	failing    int
	failStatus int
	delay      int
	hits       []string
}

// New starts a server with a default product ("demo", UTC) and no tokens;
// it is closed when the test ends.
func New(tb testing.TB) *Server {
	s := &Server{
		now:     time.Now,
		product: mxdp.Product{ID: "demo", Name: "Demo", URL: "https://demo.example", Release: "r1", Timezone: "UTC", RetentionDays: 90},
		tokens:  map[string][]string{}, off: map[string]bool{},
		people: map[string]mxdp.Person{}, events: map[string]mxdp.Event{}, errs: map[string]mxdp.Error{},
		requests: map[string]mxdp.Request{}, ai: map[string]mxdp.AI{},
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	tb.Cleanup(s.Close)
	return s
}

// APIBase is the API base address (URL + "/mxdp/v1").
func (s *Server) APIBase() string { return s.URL + "/mxdp/v1" }

// SetNow replaces the clock used for the 30-second settle window.
func (s *Server) SetNow(now func() time.Time) { s.mu.Lock(); s.now = now; s.mu.Unlock() }

// SetProduct replaces the manifest's product block.
func (s *Server) SetProduct(p mxdp.Product) { s.mu.Lock(); s.product = p; s.mu.Unlock() }

// AddToken accepts token with the given scopes (mxdp.ScopePeople, mxdp.ScopeOps).
func (s *Server) AddToken(token string, scopes ...string) {
	s.mu.Lock()
	s.tokens[token] = append([]string{}, scopes...)
	s.mu.Unlock()
}

// Disable makes the product not serve resource (left out of the manifest, 404).
func (s *Server) Disable(resource string) { s.mu.Lock(); s.off[resource] = true; s.mu.Unlock() }

// SetAttributes declares the people attributes listed in the manifest.
func (s *Server) SetAttributes(a ...mxdp.Attribute) { s.mu.Lock(); s.attributes = a; s.mu.Unlock() }

// SetEventTypes declares event types (types of stored events are added automatically).
func (s *Server) SetEventTypes(t ...mxdp.EventType) { s.mu.Lock(); s.eventTypes = t; s.mu.Unlock() }

// PutPeople adds or replaces people (and tombstones) by id.
func (s *Server) PutPeople(ps ...mxdp.Person) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range ps {
		s.people[p.ID] = p
	}
}

// PutEvents adds or replaces events by id.
func (s *Server) PutEvents(es ...mxdp.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range es {
		s.events[e.ID] = e
	}
}

// PutErrors adds or replaces error groups by id (Samples are only served by GET /errors/{id}).
func (s *Server) PutErrors(es ...mxdp.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range es {
		s.errs[e.ID] = e
	}
}

// PutRequests adds or replaces request stats by id.
func (s *Server) PutRequests(rs ...mxdp.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rs {
		s.requests[r.ID] = r
	}
}

// PutAI adds or replaces AI stats by id.
func (s *Server) PutAI(rs ...mxdp.AI) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rs {
		s.ai[r.ID] = r
	}
}

// RateLimit answers the next n authenticated requests with 429 and Retry-After.
func (s *Server) RateLimit(n int, retryAfter time.Duration) {
	s.mu.Lock()
	s.limited, s.retryAfter = n, retryAfter
	s.mu.Unlock()
}

// Fail answers the next n authenticated requests with status (e.g. 500).
func (s *Server) Fail(n, status int) {
	s.mu.Lock()
	s.failing, s.failStatus = n, status
	s.mu.Unlock()
}

// FailAfter lets the next k authenticated requests through before the
// forced 429s (RateLimit) and failures (Fail) start.
func (s *Server) FailAfter(k int) { s.mu.Lock(); s.delay = k; s.mu.Unlock() }

// Hits lists every request so far as "/path?query" (path below /mxdp/v1).
func (s *Server) Hits() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.hits...)
}

// Count is how many requests went to path ("/people"), any query.
func (s *Server) Count(path string) int {
	n := 0
	for _, h := range s.Hits() {
		if p, _, _ := strings.Cut(h, "?"); p == path {
			n++
		}
	}
	return n
}

// ResetHits forgets the recorded requests.
func (s *Server) ResetHits() { s.mu.Lock(); s.hits = nil; s.mu.Unlock() }

func fail(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

var scopeOf = map[string]string{
	mxdp.ResourcePeople: mxdp.ScopePeople, mxdp.ResourceEvents: mxdp.ScopePeople,
	mxdp.ResourceErrors: mxdp.ScopeOps, mxdp.ResourceRequests: mxdp.ScopeOps, mxdp.ResourceAI: mxdp.ScopeOps,
}

func has(scopes []string, scope string) bool {
	for _, s := range scopes {
		if s == scope {
			return true
		}
	}
	return false
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/mxdp/v1")
	hit := path
	if r.URL.RawQuery != "" {
		hit += "?" + r.URL.RawQuery
	}
	s.hits = append(s.hits, hit)
	w.Header().Set("Cache-Control", "no-store")
	if !strings.HasPrefix(r.URL.Path, "/mxdp/v1/") || len(s.tokens) == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	scheme, raw, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	scopes, known := s.tokens[strings.TrimSpace(raw)]
	if !ok || !strings.EqualFold(scheme, "Bearer") || !known {
		fail(w, http.StatusUnauthorized, "unauthorized", "Missing or invalid token")
		return
	}
	if s.delay > 0 {
		s.delay--
	} else if s.limited > 0 {
		s.limited--
		w.Header().Set("Retry-After", strconv.Itoa(int(s.retryAfter/time.Second)))
		fail(w, http.StatusTooManyRequests, "rate_limited", "Too many requests")
		return
	} else if s.failing > 0 {
		s.failing--
		fail(w, s.failStatus, "internal", "Internal error")
		return
	}
	if path == "/manifest" {
		s.manifest(w, scopes)
		return
	}
	name, id, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	scope, isResource := scopeOf[name]
	if !isResource || s.off[name] || (id != "" && name != mxdp.ResourcePeople && name != mxdp.ResourceErrors) {
		fail(w, http.StatusNotFound, "not_found", "This product does not serve this resource")
		return
	}
	if !has(scopes, scope) {
		fail(w, http.StatusForbidden, "forbidden", "The token lacks the "+scope+" scope")
		return
	}
	q := r.URL.Query()
	switch {
	case name == mxdp.ResourcePeople && id != "":
		p, ok := s.people[id]
		if !ok {
			fail(w, http.StatusNotFound, "not_found", "Unknown person")
			return
		}
		reply(w, served(p))
	case name == mxdp.ResourceErrors && id != "":
		e, ok := s.errs[id]
		if !ok {
			fail(w, http.StatusNotFound, "not_found", "Unknown error")
			return
		}
		if e.Daily == nil {
			e.Daily = []mxdp.DayCount{}
		}
		reply(w, e)
	case name == mxdp.ResourcePeople:
		list(s, w, q, name, "", values(s.people), nil, served)
	case name == mxdp.ResourceEvents:
		filter, types, ok := s.typeFilter(q.Get("type"))
		if !ok {
			fail(w, http.StatusBadRequest, "bad_request", "Unknown event type; see the manifest")
			return
		}
		all := where(values(s.events), func(e mxdp.Event) bool { return types == nil || types[e.Type] })
		list(s, w, q, name, filter, all, func(e mxdp.Event) bool {
			p, ok := s.people[e.PersonID]
			return !ok || !p.Deleted // events of people who may not be contacted are not served
		}, func(e mxdp.Event) mxdp.Event { return e })
	case name == mxdp.ResourceErrors:
		src := q.Get("source")
		filter := ""
		if src != "" {
			filter = "source=" + src
		}
		all := where(values(s.errs), func(e mxdp.Error) bool { return src == "" || e.Source == src })
		list(s, w, q, name, filter, all, nil,
			func(e mxdp.Error) mxdp.Error {
				e.Samples = nil
				if e.Daily == nil {
					e.Daily = []mxdp.DayCount{}
				}
				return e
			})
	case name == mxdp.ResourceRequests:
		from, to, filter, ok := dayRange(q)
		if !ok {
			fail(w, http.StatusBadRequest, "bad_request", "from and to are days like 20261120")
			return
		}
		all := where(values(s.requests), func(r mxdp.Request) bool { return inRange(r.Day, from, to) })
		list(s, w, q, name, filter, all, nil, func(r mxdp.Request) mxdp.Request { return r })
	case name == mxdp.ResourceAI:
		from, to, filter, ok := dayRange(q)
		if !ok {
			fail(w, http.StatusBadRequest, "bad_request", "from and to are days like 20261120")
			return
		}
		all := where(values(s.ai), func(r mxdp.AI) bool { return inRange(r.Day, from, to) })
		list(s, w, q, name, filter, all, nil, func(r mxdp.AI) mxdp.AI { return r })
	}
}

func (s *Server) manifest(w http.ResponseWriter, scopes []string) {
	var res []mxdp.Resource
	for _, name := range mxdp.Resources {
		if !s.off[name] && has(scopes, scopeOf[name]) {
			res = append(res, mxdp.Resource{Name: name, Path: "/" + name, Scope: scopeOf[name], Description: name,
				Fields: []mxdp.Field{{Name: "id", Type: "string", Description: "id"}}})
		}
	}
	out := map[string]any{
		"protocol":     mxdp.Protocol,
		"generated_at": s.now().Unix(),
		"product":      s.product,
		"scopes":       scopes,
		"resources":    res,
	}
	if has(scopes, mxdp.ScopePeople) {
		if !s.off[mxdp.ResourcePeople] {
			attrs := s.attributes
			if attrs == nil {
				attrs = []mxdp.Attribute{}
			}
			out["attributes"] = attrs
		}
		if !s.off[mxdp.ResourceEvents] {
			out["event_types"] = s.types()
		}
	}
	reply(w, out)
}

// types are the declared event types plus those of stored events.
func (s *Server) types() []mxdp.EventType {
	out := append([]mxdp.EventType{}, s.eventTypes...)
	seen := map[string]bool{}
	for _, t := range out {
		seen[t.Type] = true
	}
	var extra []string
	for _, e := range s.events {
		if !seen[e.Type] {
			seen[e.Type] = true
			extra = append(extra, e.Type)
		}
	}
	sort.Strings(extra)
	for _, t := range extra {
		out = append(out, mxdp.EventType{Type: t, Description: t})
	}
	return out
}

func (s *Server) typeFilter(raw string) (string, map[string]bool, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil, true
	}
	known := map[string]bool{}
	for _, t := range s.types() {
		known[t.Type] = true
	}
	want := map[string]bool{}
	for _, t := range strings.Split(raw, ",") {
		t = strings.TrimSpace(t)
		if !known[t] {
			return "", nil, false
		}
		want[t] = true
	}
	types := make([]string, 0, len(want))
	for t := range want {
		types = append(types, t)
	}
	sort.Strings(types)
	return "type=" + strings.Join(types, ","), want, true
}

func dayRange(q map[string][]string) (from, to int, filter string, ok bool) {
	parse := func(name string) (int, bool) {
		v := ""
		if len(q[name]) > 0 {
			v = q[name][0]
		}
		if v == "" {
			return 0, true
		}
		if _, err := time.Parse("20060102", v); err != nil {
			return 0, false
		}
		n, _ := strconv.Atoi(v)
		return n, true
	}
	if from, ok = parse("from"); !ok {
		return
	}
	if to, ok = parse("to"); !ok {
		return
	}
	if from > 0 || to > 0 {
		filter = "from=" + strconv.Itoa(from) + "&to=" + strconv.Itoa(to)
	}
	return from, to, filter, true
}

func inRange(day, from, to int) bool { return (from == 0 || day >= from) && (to == 0 || day <= to) }

// served is a person as sent: tombstones carry only id, updated_at, deleted and reason.
func served(p mxdp.Person) mxdp.Person {
	if p.Deleted {
		reason := p.Reason
		if reason != "opted_out" {
			reason = "deleted"
		}
		return mxdp.Person{ID: p.ID, UpdatedAt: p.UpdatedAt, Deleted: true, Reason: reason}
	}
	p.Reason = ""
	return p
}

func values[T any](m map[string]T) []T {
	out := make([]T, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func where[T any](xs []T, f func(T) bool) []T {
	var out []T
	for _, x := range xs {
		if f(x) {
			out = append(out, x)
		}
	}
	return out
}

type cursor struct {
	R string `json:"r"`
	U int64  `json:"u"`
	I string `json:"i"`
	F string `json:"f,omitempty"`
}

func (c cursor) encode() string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(raw, resource, filter string) (cursor, bool) {
	if raw == "" {
		return cursor{R: resource, F: filter}, true
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return cursor{}, false
	}
	var c cursor
	if json.Unmarshal(b, &c) != nil || c.R != resource || c.F != filter {
		return cursor{}, false
	}
	return c, true
}

type keyed interface {
	mxdp.Person | mxdp.Event | mxdp.Error | mxdp.Request | mxdp.AI
}

func key[T keyed](v T) (int64, string) {
	switch x := any(v).(type) {
	case mxdp.Person:
		return x.UpdatedAt, x.ID
	case mxdp.Event:
		return x.UpdatedAt, x.ID
	case mxdp.Error:
		return x.UpdatedAt, x.ID
	case mxdp.Request:
		return x.UpdatedAt, x.ID
	case mxdp.AI:
		return x.UpdatedAt, x.ID
	}
	return 0, ""
}

// list serves one page: items strictly after the cursor with updated_at at
// most now-Settle, in (updated_at, id) order; the cursor advances over the
// page before keep (nil: keep all) filters it, like the reference server.
func list[T keyed](s *Server, w http.ResponseWriter, q map[string][]string, resource, filter string, all []T, keep func(T) bool, show func(T) T) {
	limit := 100
	if v := first(q, "limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "bad_request", "limit must be a positive integer")
			return
		}
		limit = min(n, mxdp.MaxLimit)
	}
	cur, ok := decodeCursor(first(q, "cursor"), resource, filter)
	if !ok {
		fail(w, http.StatusBadRequest, "invalid_cursor", "Unknown cursor, or made with other filters; sync from the beginning")
		return
	}
	until := s.now().Add(-Settle).Unix()
	var in []T
	for _, it := range all {
		u, id := key(it)
		if (u > cur.U || u == cur.U && id > cur.I) && u <= until {
			in = append(in, it)
		}
	}
	sort.Slice(in, func(i, j int) bool {
		ui, ii := key(in[i])
		uj, ij := key(in[j])
		return ui < uj || ui == uj && ii < ij
	})
	more := len(in) > limit
	if more {
		in = in[:limit]
	}
	if len(in) > 0 {
		cur.U, cur.I = key(in[len(in)-1])
	}
	items := []T{}
	for _, it := range in {
		if keep == nil || keep(it) {
			items = append(items, show(it))
		}
	}
	reply(w, map[string]any{"items": items, "next_cursor": cur.encode(), "has_more": more})
}

func first(q map[string][]string, name string) string {
	if v := q[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}
