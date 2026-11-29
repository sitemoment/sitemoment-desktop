// SPDX-License-Identifier: AGPL-3.0-or-later
package rank

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
)

func TestLoopbackOption(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/private" {
			http.Redirect(w, r, "http://192.168.1.1/", http.StatusFound)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	blocked := NewFetcher(FetcherConfig{})
	if _, e := blocked.Get(context.Background(), srv.URL); e == nil {
		t.Fatal("default allowed loopback")
	}
	f := NewFetcher(FetcherConfig{AllowLoopback: true})
	if _, e := f.Get(context.Background(), srv.URL); e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(srv.URL)
	u.Host = "localhost:" + u.Port()
	if _, e := f.Get(context.Background(), u.String()); e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{"http://10.1.2.3/", "http://192.168.1.1/", "http://172.16.1.1/", "http://169.254.169.254/", "http://[fc00::1]/", srv.URL + "/private"} {
		if _, e := f.Get(context.Background(), raw); e == nil || reasonOf(t, e) != "blocked_address" {
			t.Fatalf("allowed %s: %v", raw, e)
		}
	}
	f.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	if _, e := f.Get(context.Background(), "http://alias.example.com/"); e == nil || reasonOf(t, e) != "blocked_address" {
		t.Fatalf("DNS alias got loopback permission: %v", e)
	}
	f.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	if _, e := f.resolve(context.Background(), "localhost"); e == nil {
		t.Fatal("localhost resolved outside loopback")
	}
	if !loopbackHost("127.23.45.6") || !loopbackHost("::1") || loopbackHost("192.168.1.1") {
		t.Fatal("host classification")
	}
}
func TestLoopbackProxyDoesNotBypassPrivateGuard(t *testing.T) {
	hits := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++; fmt.Fprint(w, "proxy") }))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	f := NewFetcher(FetcherConfig{AllowLoopback: true, Proxy: func(*http.Request) (*url.URL, error) { return pu, nil }})
	f.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.168.1.1")}, nil
	}
	if _, e := f.Get(context.Background(), "http://private.example.com/"); e == nil || reasonOf(t, e) != "blocked_address" {
		t.Fatal(e)
	}
	if hits != 0 {
		t.Fatal("request reached proxy before guard")
	}
	if _, e := f.Get(context.Background(), "http://public.example.com:3000/"); e == nil {
		t.Fatal("nonloopback high port allowed")
	}
	if e := f.checkDestination(context.Background(), &url.URL{Scheme: "http", Host: "[::1]:3000"}); e != nil {
		t.Fatal(e)
	}
}
