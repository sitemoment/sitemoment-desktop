// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func count(t *testing.T, st *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := st.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// tb is the MXDP base the test sites are bound to.
const tb = "https://t.example/mxdp/v1"

// boundSite adds a site bound to tb.
func boundSite(t *testing.T, st *Store, host string) Site {
	t.Helper()
	site, err := st.AddSite(ctx, host, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindMXDP(ctx, site.ID, tb); err != nil {
		t.Fatal(err)
	}
	return site
}

func TestMXDPProductAndCursor(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	if _, err := st.MXDPProduct(ctx, site.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no snapshot: %v", err)
	}
	p := MXDPProduct{SiteID: site.ID, ProductID: "snap", Name: "Snap", CurrentRelease: "r1", Scopes: []string{"ops"}, Manifest: `{"protocol":"mxdp/1"}`, FetchedAt: 5}
	if err := st.SaveMXDPProduct(ctx, tb, p); err != nil {
		t.Fatal(err)
	}
	p.CurrentRelease = "r2"
	if err := st.SaveMXDPProduct(ctx, tb, p); err != nil {
		t.Fatal(err)
	}
	got, err := st.MXDPProduct(ctx, site.ID)
	p.Timezone = "UTC"
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Fatalf("snapshot = %+v, %v", got, err)
	}
	if c, err := st.MXDPCursor(ctx, site.ID, "people"); err != nil || c != "" {
		t.Fatalf("no cursor = %q, %v", c, err)
	}
	if err := st.PutMXDPPeople(ctx, site.ID, tb, nil, "c1", 7); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.MXDPCursor(ctx, site.ID, "people"); c != "c1" {
		t.Fatalf("cursor = %q", c)
	}
	// An empty cursor keeps the saved one.
	if err := st.PutMXDPPeople(ctx, site.ID, tb, nil, "", 8); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.MXDPCursor(ctx, site.ID, "people"); c != "c1" {
		t.Fatalf("cursor after empty = %q", c)
	}
	if err := st.DeleteMXDPCursor(ctx, site.ID, "people"); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.MXDPCursor(ctx, site.ID, "people"); c != "" {
		t.Fatalf("deleted cursor = %q", c)
	}
}

func TestMXDPTombstoneClearsProfileAndEvents(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	other := boundSite(t, st, "other.com")
	if err := st.PutMXDPPeople(ctx, site.ID, tb, []MXDPPerson{
		{ID: "u1", UpdatedAt: 10, CreatedAt: 9, Day: "2026-11-01", DisplayName: "Lin", Locale: "en", Data: `{"identities":[{"kind":"email","value":"lin@example.com"}]}`},
		{ID: "u2", UpdatedAt: 10, DisplayName: "Ann"},
	}, "c1", 1); err != nil {
		t.Fatal(err)
	}
	ev := []MXDPEvent{{ID: "e1", PersonID: "u1", Type: "signup", OccurredAt: 9, UpdatedAt: 10, Day: "2026-11-01", Title: "Signed up"},
		{ID: "e2", PersonID: "u2", Type: "signup", OccurredAt: 9, UpdatedAt: 10, Day: "2026-11-01"}}
	if err := st.PutMXDPEvents(ctx, site.ID, tb, ev, "c2", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMXDPEvents(ctx, other.ID, tb, ev[:1], "c2", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMXDPPeople(ctx, site.ID, tb, []MXDPPerson{{ID: "u1", UpdatedAt: 20, DisplayName: "ignored", Data: "x", Deleted: true, Reason: "opted_out"}}, "c3", 2); err != nil {
		t.Fatal(err)
	}
	p, err := st.MXDPPerson(ctx, site.ID, "u1")
	if err != nil || p != (MXDPPerson{ID: "u1", UpdatedAt: 20, Deleted: true, Reason: "opted_out"}) {
		t.Fatalf("tombstone = %+v, %v", p, err)
	}
	if n := count(t, st, "SELECT COUNT(*) FROM mxdp_events WHERE site_id = ? AND person_id = 'u1'", site.ID); n != 0 {
		t.Fatalf("events of the tombstone = %d", n)
	}
	if n := count(t, st, "SELECT COUNT(*) FROM mxdp_events WHERE site_id = ?", other.ID); n != 1 {
		t.Fatalf("other site's events = %d", n)
	}
	// A late event of a tombstoned person is not stored.
	if err := st.PutMXDPEvents(ctx, site.ID, tb, ev[:1], "c4", 3); err != nil {
		t.Fatal(err)
	}
	c, _ := st.MXDPCounts(ctx, site.ID)
	if c != (MXDPCounts{People: 2, Events: 1}) {
		t.Fatalf("counts = %+v", c)
	}
}

func TestMXDPRevivedPersonDropsTheEventsCursor(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.PutMXDPPeople(ctx, site.ID, tb, []MXDPPerson{{ID: "u1", UpdatedAt: 1}, {ID: "u2", UpdatedAt: 1, Deleted: true}}, "p1", 1))
	must(st.PutMXDPEvents(ctx, site.ID, tb, nil, "ev1", 1))
	// A live update of a live person keeps it.
	must(st.PutMXDPPeople(ctx, site.ID, tb, []MXDPPerson{{ID: "u1", UpdatedAt: 2}}, "p2", 2))
	if c, _ := st.MXDPCursor(ctx, site.ID, "events"); c != "ev1" {
		t.Fatalf("events cursor = %q", c)
	}
	// u2 comes back live.
	must(st.PutMXDPPeople(ctx, site.ID, tb, []MXDPPerson{{ID: "u2", UpdatedAt: 3, DisplayName: "Ann"}}, "p3", 3))
	if c, _ := st.MXDPCursor(ctx, site.ID, "events"); c != "" {
		t.Fatalf("events cursor after a revival = %q", c)
	}
	if c, _ := st.MXDPCursor(ctx, site.ID, "people"); c != "p3" {
		t.Fatalf("people cursor = %q", c)
	}
}

func TestMXDPOpsOverwriteAndPrune(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	now := time.Date(2027, 12, 1, 0, 0, 0, 0, time.UTC)
	old := now.AddDate(0, 0, -500)
	if err := st.PutMXDPErrors(ctx, site.ID, tb, []MXDPError{
		{ID: "e_new", UpdatedAt: 1, LastSeen: now.Unix(), Total: 3, Days: []MXDPErrorDay{{Day: "2027-11-29", Total: 1}, {Day: "2027-11-30", Total: 2}}},
		{ID: "e_old", UpdatedAt: 1, LastSeen: old.Unix(), Total: 1, Days: []MXDPErrorDay{{Day: "2026-07-19", Total: 1}}},
	}, "c", 1); err != nil {
		t.Fatal(err)
	}
	// The next page overwrites by id and by day, and keeps days no longer served.
	if err := st.PutMXDPErrors(ctx, site.ID, tb, []MXDPError{{ID: "e_new", UpdatedAt: 2, LastSeen: now.Unix(), Total: 7, Message: "m",
		Days: []MXDPErrorDay{{Day: "2027-11-30", Total: 6}}}}, "c2", 2); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, "SELECT total FROM mxdp_error_days WHERE error_id = 'e_new' AND day = '2027-11-30'"); n != 6 {
		t.Fatalf("day total = %d", n)
	}
	if n := count(t, st, "SELECT total FROM mxdp_errors WHERE id = 'e_new'"); n != 7 {
		t.Fatalf("error total = %d", n)
	}
	if err := st.PutMXDPRequests(ctx, site.ID, tb, []MXDPRequest{{ID: "20271130 GET /", Day: "2027-11-30", Route: "GET /", Total: 5},
		{ID: "20260101 GET /", Day: "2026-01-01", Route: "GET /", Total: 5}}, "r", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMXDPRequests(ctx, site.ID, tb, []MXDPRequest{{ID: "20271130 GET /", Day: "2027-11-30", Route: "GET /", Total: 9, Status5xx: 1}}, "r2", 1); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, "SELECT total FROM mxdp_requests WHERE id = '20271130 GET /'"); n != 9 {
		t.Fatalf("request total = %d", n)
	}
	if err := st.PutMXDPAI(ctx, site.ID, tb, []MXDPAI{{ID: "20271130 llm default", Day: "2027-11-30", Calls: 2}, {ID: "20260101 llm default", Day: "2026-01-01", Calls: 2}}, "a", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.PutMXDPPeople(ctx, site.ID, tb, []MXDPPerson{{ID: "u1", UpdatedAt: 1, Day: "2020-01-01"}}, "p", 1); err != nil {
		t.Fatal(err)
	}
	n, err := st.PruneMXDP(ctx, now.AddDate(0, 0, -400))
	if err != nil || n != 4 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	c, _ := st.MXDPCounts(ctx, site.ID)
	if c != (MXDPCounts{People: 1, Errors: 1, ErrorDays: 2, Requests: 1, AI: 1}) {
		t.Fatalf("counts after prune = %+v", c)
	}
}

func TestBindMXDPRebindPurges(t *testing.T) {
	st := open(t)
	site, _ := st.AddSite(ctx, "example.com", 1)
	fill := func() {
		cur, _ := st.Site(ctx, site.ID)
		tb := cur.MXDPBase
		st.SaveMXDPProduct(ctx, tb, MXDPProduct{SiteID: site.ID, ProductID: "p", FetchedAt: 1})
		st.PutMXDPPeople(ctx, site.ID, tb, []MXDPPerson{{ID: "u1", UpdatedAt: 1}}, "c", 1)
		st.PutMXDPEvents(ctx, site.ID, tb, []MXDPEvent{{ID: "e1", PersonID: "u1", Type: "t", Day: "2026-11-01"}}, "c", 1)
		st.PutMXDPErrors(ctx, site.ID, tb, []MXDPError{{ID: "x", Days: []MXDPErrorDay{{Day: "2026-11-01", Total: 1}}}}, "c", 1)
		st.PutMXDPRequests(ctx, site.ID, tb, []MXDPRequest{{ID: "r", Day: "2026-11-01"}}, "c", 1)
		st.PutMXDPAI(ctx, site.ID, tb, []MXDPAI{{ID: "a", Day: "2026-11-01"}}, "c", 1)
		st.MarkMXDPFetched(ctx, site.ID, tb, 100)
	}
	if err := st.BindMXDP(ctx, site.ID, "https://a.example/mxdp/v1"); err != nil {
		t.Fatal(err)
	}
	fill()
	// The same base keeps everything.
	if err := st.BindMXDP(ctx, site.ID, "https://a.example/mxdp/v1"); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.MXDPCounts(ctx, site.ID); c != (MXDPCounts{People: 1, Events: 1, Errors: 1, ErrorDays: 1, Requests: 1, AI: 1}) {
		t.Fatalf("kept = %+v", c)
	}
	if last, _ := st.LastFetched(ctx, site.ID, "mxdp", "fetch"); last != 100 {
		t.Fatalf("LastFetched = %d", last)
	}
	for _, base := range []string{"https://b.example/mxdp/v1", ""} {
		fill()
		if err := st.BindMXDP(ctx, site.ID, base); err != nil {
			t.Fatal(err)
		}
		got, _ := st.Site(ctx, site.ID)
		if got.MXDPBase != base {
			t.Fatalf("base = %q", got.MXDPBase)
		}
		if c, _ := st.MXDPCounts(ctx, site.ID); c != (MXDPCounts{}) {
			t.Fatalf("after rebind to %q: %+v", base, c)
		}
		if _, err := st.MXDPProduct(ctx, site.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("snapshot kept: %v", err)
		}
		if c, _ := st.MXDPCursor(ctx, site.ID, "people"); c != "" {
			t.Fatalf("cursor kept: %q", c)
		}
		if last, _ := st.LastFetched(ctx, site.ID, "mxdp", "fetch"); last != 0 {
			t.Fatalf("ledger kept: %d", last)
		}
	}
	if err := st.BindMXDP(ctx, 999, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown site: %v", err)
	}
	// Deleting the site cascades.
	st.BindMXDP(ctx, site.ID, "https://a.example/mxdp/v1")
	fill()
	if err := st.DeleteSite(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, "SELECT (SELECT COUNT(*) FROM mxdp_people) + (SELECT COUNT(*) FROM mxdp_products) + (SELECT COUNT(*) FROM mxdp_cursors)"); n != 0 {
		t.Fatalf("rows after delete = %d", n)
	}
}

func TestMXDPWritesNeedTheRunsBase(t *testing.T) {
	st := open(t)
	site := boundSite(t, st, "example.com")
	unbound, _ := st.AddSite(ctx, "other.com", 1)
	const otherBase = "https://other.example/mxdp/v1"
	for _, c := range []struct {
		id   int64
		base string
	}{{site.ID, otherBase}, {site.ID, ""}, {unbound.ID, ""}, {unbound.ID, tb}, {999, tb}} {
		writes := map[string]error{
			"product":  st.SaveMXDPProduct(ctx, c.base, MXDPProduct{SiteID: c.id, ProductID: "p"}),
			"people":   st.PutMXDPPeople(ctx, c.id, c.base, []MXDPPerson{{ID: "u1"}}, "c", 1),
			"events":   st.PutMXDPEvents(ctx, c.id, c.base, []MXDPEvent{{ID: "e1", PersonID: "u1"}}, "c", 1),
			"errors":   st.PutMXDPErrors(ctx, c.id, c.base, []MXDPError{{ID: "x", Days: []MXDPErrorDay{{Day: "2026-11-01", Total: 1}}}}, "c", 1),
			"requests": st.PutMXDPRequests(ctx, c.id, c.base, []MXDPRequest{{ID: "r", Day: "2026-11-01"}}, "c", 1),
			"ai":       st.PutMXDPAI(ctx, c.id, c.base, []MXDPAI{{ID: "a", Day: "2026-11-01"}}, "c", 1),
			"fetched":  st.MarkMXDPFetched(ctx, c.id, c.base, 100),
		}
		for name, err := range writes {
			if !errors.Is(err, ErrMXDPRebound) {
				t.Errorf("site %d base %q %s: %v", c.id, c.base, name, err)
			}
		}
		if c.id == 999 {
			continue
		}
		if n := count(t, st, "SELECT (SELECT COUNT(*) FROM mxdp_products) + (SELECT COUNT(*) FROM mxdp_cursors) + (SELECT COUNT(*) FROM mxdp_people) + "+
			"(SELECT COUNT(*) FROM mxdp_events) + (SELECT COUNT(*) FROM mxdp_errors) + (SELECT COUNT(*) FROM mxdp_requests) + (SELECT COUNT(*) FROM mxdp_ai)"); n != 0 {
			t.Fatalf("rows written = %d", n)
		}
		if last, _ := st.LastFetched(ctx, c.id, "mxdp", "fetch"); last != 0 {
			t.Fatalf("fetch recorded: %d", last)
		}
	}
	if err := st.MarkMXDPFetched(ctx, site.ID, tb, 100); err != nil {
		t.Fatal(err)
	}
}
