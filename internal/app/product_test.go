// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/mxdp"
	"github.com/sitemoment/sitemoment-desktop/internal/mxdp/mxdptest"
	"github.com/sitemoment/sitemoment-desktop/internal/mxdpsync"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

const mxdpTok = "tok-0123456789abcdef0123456789abcdef-secret"

func productFixture(t *testing.T) (*ProductService, *mxdptest.Server, store.Site, *atomic.Int64) {
	t.Helper()
	st := openStore(t)
	srv := mxdptest.New(t)
	srv.AddToken(mxdpTok, mxdp.ScopeOps)
	srv.SetProduct(mxdp.Product{ID: "snap", Name: "Snap", Release: "r9", Timezone: "UTC"})
	site, _ := st.AddSite(ctx, "example.com", 1)
	var synced atomic.Int64
	p := &ProductService{Store: st, Secrets: secret.NewMemory(), HTTP: srv.Client(), Sync: func(int64) { synced.Add(1) }}
	return p, srv, site, &synced
}

func TestProductConnectInfoDisconnect(t *testing.T) {
	p, srv, site, synced := productFixture(t)
	if info, err := p.Info(ctx, site.ID); err != nil || info.Bound || info.Product != nil {
		t.Fatalf("unbound info = %+v, %v", info, err)
	}

	// A bad token is rejected before anything is kept.
	_, err := p.Connect(ctx, site.ID, srv.URL, mxdpTok+"x")
	if err == nil || !strings.Contains(err.Error(), "token 无效或权限不足") || strings.Contains(err.Error(), mxdpTok) {
		t.Fatalf("bad token: %v", err)
	}
	if _, err := p.Secrets.Get(mxdpTokenKey(site.ID)); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("token kept after a failed connect: %v", err)
	}
	if got, _ := p.Store.Site(ctx, site.ID); got.MXDPBase != "" || synced.Load() != 0 {
		t.Fatalf("bound after a failed connect: %+v", got)
	}
	for _, bad := range []string{"http://example.com", "ftp://x", ""} {
		if _, err := p.Connect(ctx, site.ID, bad, mxdpTok); err == nil {
			t.Errorf("Connect(%q) accepted", bad)
		}
	}
	if _, err := p.Connect(ctx, site.ID, srv.URL, " "); err == nil {
		t.Error("empty token accepted")
	}

	info, err := p.Connect(ctx, site.ID, srv.URL+"/", " "+mxdpTok+" ")
	if err != nil {
		t.Fatal(err)
	}
	if !info.Bound || info.Base != srv.APIBase() || info.Product == nil || info.Product.ProductID != "snap" || info.Product.CurrentRelease != "r9" ||
		strings.Join(info.Resources, ",") != "errors,requests,ai" || synced.Load() != 1 {
		t.Fatalf("info = %+v (product %+v), syncs %d", info, info.Product, synced.Load())
	}
	if tok, _ := p.Secrets.Get(mxdpTokenKey(site.ID)); tok != srv.APIBase()+"\n"+mxdpTok {
		t.Fatalf("keychain value = %q", tok)
	}

	if err := p.Disconnect(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Secrets.Get(mxdpTokenKey(site.ID)); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("token kept after disconnect: %v", err)
	}
	if info, _ := p.Info(ctx, site.ID); info.Bound {
		t.Fatalf("still bound: %+v", info)
	}
	if _, err := p.Store.MXDPProduct(ctx, site.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("snapshot kept: %v", err)
	}
}

func TestProductConnectWithoutMXDP(t *testing.T) {
	p, _, site, _ := productFixture(t)
	empty := mxdptest.New(t) // no tokens configured: 404 everywhere
	p.HTTP = empty.Client()
	if _, err := p.Connect(ctx, site.ID, empty.URL, mxdpTok); err == nil || err.Error() != "这个地址没有开启 MXDP" {
		t.Fatalf("Connect = %v", err)
	}
}

func TestRemoveSiteDeletesMXDPToken(t *testing.T) {
	st := openStore(t)
	sec := secret.NewMemory()
	s := &SiteService{Store: st, Secrets: sec}
	site, _ := s.Add(ctx, "example.com")
	other, _ := s.Add(ctx, "other.com")
	sec.Set(mxdpTokenKey(site.ID), "a")
	sec.Set(mxdpTokenKey(other.ID), "b")
	if err := s.Remove(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := sec.Get(mxdpTokenKey(site.ID)); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("token kept: %v", err)
	}
	if v, _ := sec.Get(mxdpTokenKey(other.ID)); v != "b" {
		t.Fatal("another site's token was deleted")
	}
}

func TestMXDPTokensAndMessages(t *testing.T) {
	tok := &MXDPTokens{Secrets: secret.NewMemory()}
	const a, b = "https://a.example/mxdp/v1", "https://b.example/mxdp/v1"
	if _, err := tok.MXDPToken(7, a); !errors.Is(err, mxdp.ErrUnauthorized) || syncMessage(err) != "产品数据的 token 不在钥匙串里，请重新连接" {
		t.Fatalf("missing token: %v", err)
	}
	tok.Secrets.Set("mxdp-7", mxdpSecret(a, "t"))
	if v, err := tok.MXDPToken(7, a); err != nil || v != "t" {
		t.Fatalf("token = %q, %v", v, err)
	}
	// The token is only handed out for the address it was saved with.
	for _, base := range []string{b, "", a + "/"} {
		if v, err := tok.MXDPToken(7, base); !errors.Is(err, mxdp.ErrUnauthorized) || v != "" || syncMessage(err) != "产品数据没有连接到这个地址，请重新连接" {
			t.Fatalf("token for %q = %q, %v", base, v, err)
		}
	}
	tok.Secrets.Set("mxdp-7", "t") // a value without an address
	if v, err := tok.MXDPToken(7, a); err == nil || v != "" {
		t.Fatalf("token without an address = %q, %v", v, err)
	}
	for err, want := range map[error]string{
		&mxdp.APIError{Status: 401}:                      "产品数据：token 无效或权限不足",
		fmt.Errorf("x: %w", &mxdp.APIError{Status: 403}): "产品数据：token 无效或权限不足",
		&mxdp.APIError{Status: 404}:                      "这个地址没有开启 MXDP",
		&mxdp.APIError{Status: 429}:                      "产品数据接口限流，稍后自动重试",
		mxdp.ErrProtocol:                                 "这个地址返回的不是 MXDP/1 数据",
		mxdpsync.ErrNotBound:                             "还没有绑定产品数据",
	} {
		if got := syncMessage(err); got != want {
			t.Errorf("syncMessage(%v) = %q, want %q", err, got, want)
		}
	}
	if sourceLabels["mxdp"] != "产品数据" {
		t.Fatal("no label")
	}
}

// TestMXDPRateLimitIsRetried checks that a rate-limited product data
// source schedules an automatic retry, like Google's and Bing's.
func TestMXDPRateLimitIsRetried(t *testing.T) {
	siteID, st := bindSite(t, "mxdp.example.com")
	src := &fakeSource{name: "mxdp", bound: true, err: fmt.Errorf("MXDP people: %w", &mxdp.APIError{Status: 429, RetryAfter: time.Minute})}
	statuses := make(chan SyncStatus, 20)
	s := &SyncService{Sources: []Source{src}, Store: st, RetryAfterRateLimit: 10 * time.Millisecond, Emit: func(name string, data any) {
		if v, ok := data.(SyncStatus); ok {
			statuses <- v
		}
	}}
	s.SyncNow(siteID)
	failed := 0
	for failed < 2 {
		select {
		case got := <-statuses:
			if got.State == "failed" {
				failed++
				if !strings.Contains(got.Error, "产品数据：产品数据接口限流") {
					t.Fatalf("error = %q", got.Error)
				}
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no automatic retry (calls %d)", src.calls.Load())
		}
	}
	s.Stop(siteID)
}

func TestMXDPSourceBound(t *testing.T) {
	if (MXDPSource{}).Bound(store.Site{}) || !(MXDPSource{}).Bound(store.Site{MXDPBase: "https://x/mxdp/v1"}) || (MXDPSource{}).Name() != "mxdp" {
		t.Fatal("MXDPSource binding")
	}
}

func TestPruneDailyRunsOncePerDay(t *testing.T) {
	st := openStore(t)
	site, _ := st.AddSite(ctx, "example.com", 1)
	st.BindMXDP(ctx, site.ID, "https://example.com/mxdp/v1")
	now := time.Date(2027, 12, 1, 9, 0, 0, 0, time.Local)
	o := &Ops{Store: st, Now: func() time.Time { return now }}
	put := func() {
		st.PutMXDPRequests(ctx, site.ID, "https://example.com/mxdp/v1", []store.MXDPRequest{{ID: "old", Day: "2026-01-01"}, {ID: "new", Day: "2027-11-30"}}, "c", 1)
	}
	put()
	o.PruneDaily(ctx)
	if c, _ := st.MXDPCounts(ctx, site.ID); c.Requests != 1 {
		t.Fatalf("after prune = %+v", c)
	}
	put()
	now = now.Add(time.Hour)
	o.PruneDaily(ctx) // same day: nothing
	if c, _ := st.MXDPCounts(ctx, site.ID); c.Requests != 2 {
		t.Fatalf("pruned twice in a day: %+v", c)
	}
	now = now.Add(24 * time.Hour)
	o.PruneDaily(ctx)
	if c, _ := st.MXDPCounts(ctx, site.ID); c.Requests != 1 {
		t.Fatalf("next day = %+v", c)
	}
}

// TestRebindDuringSync rebinds (or unbinds) the site while a sync is
// reading the old address: nothing of the old product is kept, the new
// token never goes to the old address, and the next sync reads the new
// address from the start.
func TestRebindDuringSync(t *testing.T) {
	for _, tc := range []struct {
		name   string
		at     string // the old server's request that triggers the change
		unbind bool
	}{
		{"rebind at manifest", "/mxdp/v1/manifest", false},
		{"rebind at people", "/mxdp/v1/people", false},
		{"rebind at ai", "/mxdp/v1/ai", false},
		{"unbind at events", "/mxdp/v1/events", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const oldTok, newTok = "old-0123456789abcdef0123456789abcdef", "new-0123456789abcdef0123456789abcdef"
			st := openStore(t)
			sec := secret.NewMemory()
			p := &ProductService{Store: st, Secrets: sec, HTTP: http.DefaultClient}
			site, _ := st.AddSite(ctx, "example.com", 1)

			old := mxdptest.New(t)
			old.AddToken(oldTok, mxdp.ScopePeople, mxdp.ScopeOps)
			past := time.Now().Add(-72 * time.Hour).Unix()
			old.PutPeople(mxdp.Person{ID: "u1", UpdatedAt: past, CreatedAt: past})
			old.PutEvents(mxdp.Event{ID: "e1", PersonID: "u1", Type: "signup", OccurredAt: past, UpdatedAt: past})
			old.PutErrors(mxdp.Error{ID: "x", UpdatedAt: past, LastSeen: past, Count: 1, Daily: []mxdp.DayCount{{Day: 20261120, Count: 1}}})
			old.PutRequests(mxdp.Request{ID: "20261120 GET /", Day: 20261120, UpdatedAt: past, Route: "GET /", Count: 3})
			old.PutAI(mxdp.AI{ID: "20261120 llm d", Day: 20261120, UpdatedAt: past, Kind: "llm", Model: "d", Calls: 1})

			fresh := mxdptest.New(t)
			fresh.AddToken(newTok, mxdp.ScopeOps)
			fresh.SetProduct(mxdp.Product{ID: "fresh", Timezone: "UTC"})
			fresh.PutRequests(mxdp.Request{ID: "20261121 GET /n", Day: 20261121, UpdatedAt: past, Route: "GET /n", Count: 1})

			var mu sync.Mutex
			var auths []string
			var once sync.Once
			var armed atomic.Bool // after the first Connect
			serve := old.Config.Handler
			oldSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				auths = append(auths, r.Header.Get("Authorization"))
				mu.Unlock()
				if armed.Load() && r.URL.Path == tc.at {
					once.Do(func() {
						var err error
						if tc.unbind {
							err = p.Disconnect(ctx, site.ID)
						} else {
							_, err = p.Connect(ctx, site.ID, fresh.URL, newTok)
						}
						if err != nil {
							t.Error(err)
						}
					})
				}
				serve.ServeHTTP(w, r)
			}))
			defer oldSrv.Close()

			if _, err := p.Connect(ctx, site.ID, oldSrv.URL, oldTok); err != nil {
				t.Fatal(err)
			}
			armed.Store(true)
			stale, _ := st.Site(ctx, site.ID)
			sy := &mxdpsync.Syncer{Store: st, Tokens: &MXDPTokens{Secrets: sec}, HTTP: http.DefaultClient}
			if res, err := sy.SyncSite(ctx, stale); err != nil {
				t.Fatalf("interrupted run = %+v, %v", res, err)
			}

			mu.Lock()
			for _, a := range auths {
				if strings.Contains(a, newTok) {
					t.Fatal("the new token was sent to the old address")
				}
			}
			mu.Unlock()
			if c, _ := st.MXDPCounts(ctx, site.ID); c != (store.MXDPCounts{}) {
				t.Fatalf("rows after the change = %+v", c)
			}
			for _, r := range mxdp.Resources {
				if c, _ := st.MXDPCursor(ctx, site.ID, r); c != "" {
					t.Fatalf("%s cursor kept: %q", r, c)
				}
			}
			if last, _ := st.LastFetched(ctx, site.ID, "mxdp", "fetch"); last != 0 {
				t.Fatalf("the interrupted run was recorded as complete: %d", last)
			}
			prod, perr := st.MXDPProduct(ctx, site.ID)
			if tc.unbind {
				if !errors.Is(perr, store.ErrNotFound) {
					t.Fatalf("snapshot after unbind = %+v, %v", prod, perr)
				}
				if _, err := sy.SyncSite(ctx, stale); err != nil {
					t.Fatalf("run after unbind: %v", err)
				}
				if c, _ := st.MXDPCounts(ctx, site.ID); c != (store.MXDPCounts{}) {
					t.Fatalf("rows written for an unbound site = %+v", c)
				}
				return
			}
			if perr != nil || prod.ProductID != "fresh" {
				t.Fatalf("snapshot = %+v, %v", prod, perr)
			}
			// The queued run of the new binding is not skipped and starts over.
			res, err := sy.SyncSite(ctx, stale)
			if err != nil || res.Remaining != 0 || res.Requests != 4 {
				t.Fatalf("run on the new address = %+v, %v", res, err)
			}
			for _, h := range fresh.Hits() {
				if strings.Contains(h, "cursor=") {
					t.Fatalf("the new address got a cursor: %s", h)
				}
			}
			if c, _ := st.MXDPCounts(ctx, site.ID); c != (store.MXDPCounts{Requests: 1}) {
				t.Fatalf("rows of the new product = %+v", c)
			}
			if last, _ := st.LastFetched(ctx, site.ID, "mxdp", "fetch"); last == 0 {
				t.Fatal("the new address's run was not recorded")
			}
		})
	}
}

func TestConnectFailureRestoresTheSecret(t *testing.T) {
	for _, prev := range []string{"", mxdpSecret("https://a.example/mxdp/v1", "prev")} {
		p, srv, site, _ := productFixture(t)
		key := mxdpTokenKey(site.ID)
		if prev != "" {
			p.Secrets.Set(key, prev)
		}
		serve := srv.Config.Handler
		// The site goes away while its manifest is read: binding fails
		// after the secret was replaced.
		gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p.Store.DeleteSite(ctx, site.ID)
			serve.ServeHTTP(w, r)
		}))
		p.HTTP = gone.Client()
		if _, err := p.Connect(ctx, site.ID, gone.URL, mxdpTok); err == nil {
			t.Fatal("Connect succeeded for a deleted site")
		}
		gone.Close()
		got, err := p.Secrets.Get(key)
		if prev == "" && !errors.Is(err, secret.ErrNotFound) {
			t.Fatalf("secret left behind: %q, %v", got, err)
		}
		if prev != "" && got != prev {
			t.Fatalf("secret = %q, want the previous %q", got, prev)
		}
	}
}
