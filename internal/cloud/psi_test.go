// SPDX-License-Identifier: AGPL-3.0-or-later
package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPSILargeBodyAndPerCallTimeout(t *testing.T) {
	payload := strings.Repeat("x", 2<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access" {
			t.Error("missing authentication")
		}
		if r.URL.Path == "/v1/desktop/psi" {
			var params map[string]string
			_ = json.NewDecoder(r.Body).Decode(&params)
			if params["url"] != "https://example.com/" || params["strategy"] != "mobile" || r.Method != "POST" {
				t.Errorf("request=%s %+v", r.Method, params)
			}
			time.Sleep(20 * time.Millisecond)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"large": payload}, "cached": true, "fetched_at": 1790000000})
	}))
	defer srv.Close()
	hc := srv.Client()
	hc.Timeout = 5 * time.Millisecond
	c := &Client{Base: srv.URL, HTTP: hc, access: "access", expires: time.Now().Add(time.Hour)}
	raw, cached, at, err := c.PSI(ctx, "https://example.com/", "other")
	if err != nil || !cached || at != 1790000000 || len(raw) < 2<<20 {
		t.Fatalf("PSI size=%d cached=%v at=%d err=%v", len(raw), cached, at, err)
	}
	if hc.Timeout != 5*time.Millisecond {
		t.Fatal("shared client timeout changed")
	}
	hc.Timeout = time.Second
	if _, err := c.Data(ctx, "lookup_keywords", nil); err == nil || !strings.Contains(err.Error(), "body too large") {
		t.Fatalf("normal call cap: %v", err)
	}
	payload = strings.Repeat("x", 8<<20)
	if _, _, _, err := c.PSI(ctx, "https://example.com/", "mobile"); err == nil || !strings.Contains(err.Error(), "body too large") {
		t.Fatalf("PSI cap: %v", err)
	}
}

func TestPSIErrorsAndSignedOut(t *testing.T) {
	for _, tc := range []struct {
		code, message, want string
		status              int
	}{
		{"psi_daily_limit", "limit", "今日 PageSpeed 检测次数已达上限，请明天再试", 429},
		{"psi_failed", "Google cannot load page", "PageSpeed 检测失败：Google cannot load page", 400},
		{"upstream_error", "upstream", "PageSpeed 上游暂时不可用，请稍后再试", 502},
		{"upstream_rate_limited", "upstream", "PageSpeed 上游请求过于频繁，请稍后再试", 502},
	} {
		t.Run(tc.code, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": tc.code, "message": tc.message}})
			}))
			defer srv.Close()
			c := &Client{Base: srv.URL, HTTP: srv.Client(), access: "a", expires: time.Now().Add(time.Hour)}
			_, _, _, err := c.PSI(context.Background(), "https://example.com", "desktop")
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err=%v want %s", err, tc.want)
			}
		})
	}
	c, _, _ := setup(t)
	if _, _, _, err := c.PSI(ctx, "https://example.com", "mobile"); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("signed out=%v", err)
	}
}

func TestUnknownRelayToolOnOldServer(t *testing.T) {
	for _, status := range []int{400, 404} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"code":"unknown_tool"}}`))
		}))
		c := &Client{Base: srv.URL, HTTP: srv.Client(), access: "a", expires: time.Now().Add(time.Hour)}
		if _, err := c.Data(ctx, "google_trends", nil); !errors.Is(err, ErrDataUnsupported) {
			t.Fatalf("status %d: %v", status, err)
		}
		srv.Close()
	}
}
