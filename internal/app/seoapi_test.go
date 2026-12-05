// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/cloud"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
	"github.com/sitemoment/sitemoment-desktop/internal/webdata"
)

func openTestSEOAPIStore(t *testing.T) (*store.Store, int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "sitemoment.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	site, err := st.AddSite(context.Background(), "thumbnailsnap.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	return st, site.ID
}

type seoCall struct {
	tool   string
	params map[string]any
}
type seoRelay struct {
	calls       []seoCall
	err         error
	unavailable bool
	cached      bool
}

func (f *seoRelay) Data(_ context.Context, tool string, params map[string]any) (cloud.DataResult, error) {
	f.calls = append(f.calls, seoCall{tool, params})
	if f.err != nil {
		return cloud.DataResult{}, f.err
	}
	if f.unavailable && tool == "google_serp" {
		return cloud.DataResult{}, cloud.ErrDataUnavailable
	}
	data := json.RawMessage(`{"items":[{"keyword":"test","volume":100,"kd":20,"cpc":0.5}]}`)
	if tool == "google_serp" {
		data = json.RawMessage(`{"query":"test","country":"us","source":"serpapi","organic":[{"rank":1,"url":"https://example.com/","domain":"example.com","title":"Example","snippet":"Summary"}],"related":["related"],"questions":["Question?"],"aiOverview":true}`)
	}
	return cloud.DataResult{Data: data, Credits: 1.5, Cached: f.cached, Source: "relay", FetchedAt: 1790000000}, nil
}
func (f *seoRelay) Me(context.Context) (cloud.Me, error) {
	me := cloud.Me{Credits: &cloud.Credits{Used: 10, Limit: 200, Month: "2026-12"}}
	me.Plan.Name = "pro"
	return me, f.err
}
func (f *seoRelay) Catalog(context.Context) ([]cloud.Tool, error) {
	return []cloud.Tool{{Name: "lookup_keywords", Label: "查词", MaxCredits: 1.5, Enabled: true}, {Name: "disabled", Enabled: false}}, f.err
}

func TestSEOAPIRelayMappings(t *testing.T) {
	st, siteID := openTestSEOAPIStore(t)
	kw, err := st.AddKeyword(ctx, siteID, "test", store.KindTarget, 1)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, tool string
		params     map[string]any
		run        func(*SEOAPIService) error
	}{
		{"lookup", "lookup_keywords", map[string]any{"keywords": []string{"test"}, "gl": "us"}, func(s *SEOAPIService) error {
			_, e := s.LookupKeywords(ctx, []string{" Test ", "test"}, "", siteID, true)
			return e
		}},
		{"site rows", "lookup_keywords", map[string]any{"keywords": []string{"test"}, "gl": "us"}, func(s *SEOAPIService) error { _, e := s.FetchSiteKeywords(ctx, siteID, []int64{kw.ID}); return e }},
		{"search", "search_known_keywords", map[string]any{"query": "Test", "gl": "gb", "limit": 40}, func(s *SEOAPIService) error { _, e := s.SearchKnownKeywords(ctx, " Test ", "GB", 40, true); return e }},
		{"difficulty", "keyword_difficulty", map[string]any{"keyword": "test", "gl": "us"}, func(s *SEOAPIService) error { _, e := s.KeywordDifficulty(ctx, " Test ", "", true); return e }},
		{"ideas", "keyword_ideas", map[string]any{"seeds": []string{"Test"}, "gl": "us", "limit": 30}, func(s *SEOAPIService) error { _, e := s.KeywordIdeas(ctx, " Test ", "", 0, true); return e }},
		{"competitor", "site_keywords", map[string]any{"target": "example.com", "gl": "us", "limit": 50}, func(s *SEOAPIService) error {
			_, e := s.CompetitorKeywords(ctx, "https://www.EXAMPLE.com/path", "", 0, true)
			return e
		}},
		{"trends", "google_trends", map[string]any{"keyword": "Test", "range": "12m"}, func(s *SEOAPIService) error { _, e := s.Trends(ctx, " Test ", "", true); return e }},
		{"review", "serp_review", map[string]any{"keyword": "Test", "gl": "us"}, func(s *SEOAPIService) error { _, e := s.SERP(ctx, " Test ", "", true, true); return e }},
		{"serp", "google_serp", map[string]any{"q": "Test", "gl": "us"}, func(s *SEOAPIService) error { _, e := s.SERP(ctx, " Test ", "", false, true); return e }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Each service gets a separate cache, so site-row fetching exercises the relay.
			local, _ := openTestSEOAPIStore(t)
			if tc.name == "site rows" {
				local = st
				_, _ = st.SQL().ExecContext(ctx, "DELETE FROM web_cache")
			}
			relay := &seoRelay{}
			svc := &SEOAPIService{Store: local, Cloud: relay}
			if err := tc.run(svc); err != nil {
				t.Fatal(err)
			}
			if len(relay.calls) != 1 || relay.calls[0].tool != tc.tool || !reflect.DeepEqual(relay.calls[0].params, tc.params) {
				t.Fatalf("calls = %+v; want %s %+v", relay.calls, tc.tool, tc.params)
			}
		})
	}
}

func TestSEOAPICacheErrorsAndStatus(t *testing.T) {
	st, siteID := openTestSEOAPIStore(t)
	relay := &seoRelay{}
	svc := &SEOAPIService{Store: st, Cloud: relay}
	first, err := svc.LookupKeywords(ctx, []string{"test"}, "us", siteID, false)
	if err != nil || first.Cached || first.Credits != 1.5 {
		t.Fatalf("first = %+v, %v", first, err)
	}
	second, err := svc.LookupKeywords(ctx, []string{"test"}, "us", siteID, false)
	if err != nil || !second.Cached || second.Credits != 0 || len(relay.calls) != 1 {
		t.Fatalf("cache = %+v, %v; calls=%v", second, err, relay.calls)
	}
	rows, _ := st.Keywords(ctx, siteID, "", "", "")
	if len(rows) != 1 || rows[0].Volume.Source != "sitemoment" || *rows[0].Volume.Value != 100 {
		t.Fatalf("writeback=%+v", rows)
	}
	relay.cached = true
	forced, err := svc.LookupKeywords(ctx, []string{"test"}, "us", 0, true)
	if err != nil || !forced.Cached || len(relay.calls) != 2 {
		t.Fatalf("force must bypass only local cache: %+v %v", forced, err)
	}
	for _, tc := range []struct {
		err     error
		message string
	}{
		{cloud.ErrSignedOut, "请先登录 SiteMoment 账号（设置 → SiteMoment 账号）后使用 SEO 数据"},
		{&cloud.CreditsError{Used: 199, Limit: 200}, "本月 SiteMoment 积分不足（已用 199 / 200）"},
		{cloud.ErrDataUnsupported, "服务器暂不支持该数据，请稍后再试"},
	} {
		relay.err = tc.err
		_, err := svc.KeywordDifficulty(ctx, "test", "us", true)
		if err == nil || err.Error() != tc.message {
			t.Fatalf("error=%v; want %s", err, tc.message)
		}
	}
	relay.err = nil
	status, err := svc.CheckBalance(ctx)
	if err != nil || !status.SignedIn || status.Plan != "pro" || status.CreditsUsed != 10 || status.CreditsLimit != 200 || status.CreditsMonth != "2026-12" || len(status.Tools) != 1 {
		t.Fatalf("status=%+v, %v", status, err)
	}
	relay.err = cloud.ErrSignedOut
	status, err = svc.CheckBalance(ctx)
	if err != nil || status.SignedIn || status.Tools == nil {
		t.Fatalf("signed out status=%+v %v", status, err)
	}
}

func TestSEOAPISERPMappingFallbackAndCache(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(map[bool]string{false: "normalized", true: "fallback"}[fallback], func(t *testing.T) {
			st, _ := openTestSEOAPIStore(t)
			relay := &seoRelay{unavailable: fallback}
			svc := &SEOAPIService{Store: st, Cloud: relay}
			got, err := svc.SERP(ctx, "test", "us", false, false)
			if err != nil {
				t.Fatal(err)
			}
			calls := 1
			if fallback {
				calls = 2
				if got.SERP != nil || len(got.Raw) == 0 || relay.calls[1].tool != "serp" || !reflect.DeepEqual(relay.calls[1].params, map[string]any{"q": "test", "gl": "us", "hl": "en"}) {
					t.Fatalf("fallback=%+v, calls=%+v", got, relay.calls)
				}
			} else {
				sr := got.SERP
				if sr == nil || len(sr.Organic) != 1 || sr.Organic[0].URL != "https://example.com/" || sr.Organic[0].Snippet != "Summary" || sr.Organic[0].Domain != "example.com" || sr.Organic[0].Rank != 1 || sr.Source != "serpapi" || !sr.AIOverview || len(sr.Related) != 1 || len(sr.Questions) != 1 {
					t.Fatalf("mapping=%+v", sr)
				}
			}
			got, err = svc.SERP(ctx, "test", "us", false, false)
			if err != nil || !got.Cached || got.Credits != 0 || len(relay.calls) != calls {
				t.Fatalf("cache=%+v, %v, calls=%+v", got, err, relay.calls)
			}
			relay.err = &cloud.CreditsError{Used: 200, Limit: 200}
			_, err = svc.SERP(ctx, "test", "us", false, true)
			if err == nil || len(relay.calls) != calls+1 {
				t.Fatalf("credits error must not fallback: calls=%+v err=%v", relay.calls, err)
			}
		})
	}
}

func TestSEOAPIFreeSuggestAndCleanup(t *testing.T) {
	st, _ := openTestSEOAPIStore(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`["test",["test one","test two"]]`))
	}))
	defer srv.Close()
	svc := &SEOAPIService{Store: st, SuggestClient: webdata.NewSuggest(srv.URL)}
	for i := 0; i < 2; i++ {
		words, cached, err := svc.Suggest(ctx, "test", "us", false, false)
		if err != nil || len(words) != 2 || cached != (i == 1) {
			t.Fatalf("suggest=%v %v %v", words, cached, err)
		}
	}
	sec := secret.NewMemory()
	for _, k := range []string{"seoapi:webcafe:token", "seoapi:brightdata:key", "psi:apikey", "google:keep"} {
		_ = sec.Set(k, "old")
	}
	CleanupLegacySEOKeys(ctx, st, sec)
	for _, k := range []string{"seoapi:webcafe:token", "seoapi:brightdata:key", "psi:apikey"} {
		if _, err := sec.Get(k); !errors.Is(err, secret.ErrNotFound) {
			t.Fatalf("legacy key retained: %s", k)
		}
	}
	if v, _ := sec.Get("google:keep"); v != "old" {
		t.Fatal("unrelated credential removed")
	}
	_ = sec.Set("psi:apikey", "after migration")
	CleanupLegacySEOKeys(ctx, st, sec)
	if v, _ := sec.Get("psi:apikey"); v != "after migration" {
		t.Fatal("cleanup ran more than once")
	}
}
