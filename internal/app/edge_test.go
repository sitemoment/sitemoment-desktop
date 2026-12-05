// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/sitemoment/sitemoment-desktop/internal/cloud"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/cloudflare"
	"github.com/sitemoment/sitemoment-desktop/internal/pagespeed"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
)

func TestEdgeServicePSIAndCloudflare(t *testing.T) {
	st := openStore(t)
	sec := secret.NewMemory()
	site, err := st.AddSite(ctx, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}

	psiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("key") {
			t.Error("anonymous PSI sent a key")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"loadingExperience": map[string]any{
				"overall_category": "AVERAGE",
				"metrics": map[string]any{
					"LARGEST_CONTENTFUL_PAINT_MS":   map[string]any{"percentile": 2800},
					"INTERACTION_TO_NEXT_PAINT":     map[string]any{"percentile": 180},
					"CUMULATIVE_LAYOUT_SHIFT_SCORE": map[string]any{"percentile": 8},
				},
			},
			"lighthouseResult": map[string]any{
				"categories": map[string]any{
					"performance": map[string]any{"score": 0.62},
					"seo":         map[string]any{"score": 0.95},
				},
				"audits": map[string]any{
					"largest-contentful-paint": map[string]any{"numericValue": 3100},
					"total-blocking-time":      map[string]any{"numericValue": 210},
					"cumulative-layout-shift":  map[string]any{"numericValue": 0.05},
					"first-contentful-paint":   map[string]any{"numericValue": 1400},
					"server-response-time":     map[string]any{"numericValue": 420},
					"unused-javascript": map[string]any{
						"title":        "Reduce unused JavaScript",
						"displayValue": "Potential savings of 450 ms",
						"details":      map[string]any{"type": "opportunity", "overallSavingsMs": 450},
					},
				},
			},
		})
	}))
	defer psiSrv.Close()

	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  []map[string]any{{"id": "z1", "name": "example.com", "status": "active"}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"viewer": map[string]any{
					"zones": []map[string]any{{
						"httpRequests1dGroups": []map[string]any{{
							"dimensions": map[string]any{"date": "2026-04-10"},
							"sum": map[string]any{
								"requests":       1000,
								"cachedRequests": 620,
								"bytes":          5000000,
								"cachedBytes":    3100000,
								"pageViews":      320,
								"threats":        4,
								"responseStatusMap": []map[string]any{
									{"edgeResponseStatus": 200, "requests": 940},
									{"edgeResponseStatus": 404, "requests": 50},
									{"edgeResponseStatus": 502, "requests": 10},
								},
								"countryMap": []map[string]any{
									{"clientCountryName": "US", "requests": 600, "threats": 2},
									{"clientCountryName": "JP", "requests": 200, "threats": 0},
								},
							},
							"uniq": map[string]any{"uniques": 280},
						}},
					}},
				},
			},
		})
	}))
	defer cfSrv.Close()

	svc := &EdgeService{
		Store:      st,
		Secrets:    sec,
		PSI:        &pagespeed.Client{HTTP: psiSrv.Client(), Endpoint: psiSrv.URL},
		Cloudflare: &cloudflare.Client{HTTP: cfSrv.Client(), RESTBase: cfSrv.URL, GraphQL: cfSrv.URL + "/graphql"},
	}

	// Empty site returns non-nil slices.
	emptyPSI, err := svc.PSISummary(ctx, site.ID, "mobile")
	if err != nil || emptyPSI.Reports == nil {
		t.Fatalf("empty PSI summary = %+v, %v", emptyPSI, err)
	}
	emptyCF, err := svc.CFSummary(ctx, site.ID, 28)
	if err != nil || emptyCF.Daily == nil || emptyCF.Countries == nil {
		t.Fatalf("empty CF summary = %+v, %v", emptyCF, err)
	}

	// Anonymous Google detection never sends a key.
	psiSum, err := svc.RunPSI(ctx, site.ID, "mobile", []string{"https://example.com/"})
	if err != nil || len(psiSum.Reports) != 1 {
		t.Fatalf("RunPSI = %+v, %v", psiSum, err)
	}
	r := psiSum.Reports[0]
	if r.PerfScore != 62 || r.CrUXLCPMs != 2800 || r.CrUXCLS != 0.08 || len(r.Opportunities) != 1 {
		t.Fatalf("unexpected PSI report: %+v", r)
	}

	// Add Cloudflare token, bind zone, sync, and verify summary.
	conn, err := svc.AddCFKey(ctx, "cf-token-1234567890abcdef")
	if err != nil {
		t.Fatalf("AddCFKey: %v", err)
	}
	if err := svc.BindCloudflare(ctx, site.ID, conn.Account, "z1", "example.com"); err != nil {
		t.Fatalf("BindCloudflare: %v", err)
	}
	cfSum, err := svc.CFSummary(ctx, site.ID, 28)
	if err != nil {
		t.Fatalf("CFSummary: %v", err)
	}
	if cfSum.Current.Requests != 1000 || cfSum.Current.CachedRequests != 620 || cfSum.Current.Status5xx != 10 || len(cfSum.Countries) != 2 {
		t.Fatalf("unexpected CF summary: %+v", cfSum)
	}
}

type psiTestRelay struct {
	raw           json.RawMessage
	err           error
	calls         int
	url, strategy string
}

func (f *psiTestRelay) PSI(_ context.Context, url, strategy string) (json.RawMessage, bool, int64, error) {
	f.calls++
	f.url, f.strategy = url, strategy
	return f.raw, true, 1790000000, f.err
}

func TestRunPSIRelayParsesAndStoresRawReport(t *testing.T) {
	st := openStore(t)
	site, err := st.AddSite(ctx, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	relay := &psiTestRelay{raw: json.RawMessage(`{"lighthouseResult":{"categories":{"performance":{"score":0.88},"seo":{"score":0.99}},"audits":{"largest-contentful-paint":{"numericValue":1800}}},"originLoadingExperience":{"overall_category":"FAST","metrics":{"INTERACTION_TO_NEXT_PAINT":{"percentile":120}}}}`)}
	svc := &EdgeService{Store: st, Cloud: relay} // no direct client: signed-in path must use relay
	sum, err := svc.RunPSI(ctx, site.ID, "desktop", []string{"https://example.com/"})
	if err != nil || relay.calls != 1 || len(sum.Reports) != 1 {
		t.Fatalf("RunPSI=%+v %v", sum, err)
	}
	report := sum.Reports[0]
	if report.PerfScore != 88 || report.SEOScore != 99 || report.LCPMs != 1800 || report.CrUXINPMs != 120 || report.CheckedAt != 1790000000 || report.SiteID != site.ID || report.Strategy != "desktop" || relay.url != "https://example.com/" || relay.strategy != "desktop" {
		t.Fatalf("report=%+v relay=%+v", report, relay)
	}
}

func TestRunPSIAnonymousQuotaAndRelayFailure(t *testing.T) {
	st := openStore(t)
	site, _ := st.AddSite(ctx, "example.com", 1)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Has("key") {
			t.Error("anonymous key")
		}
		w.WriteHeader(429)
	}))
	defer srv.Close()
	relay := &psiTestRelay{err: cloud.ErrSignedOut}
	svc := &EdgeService{Store: st, Cloud: relay, PSI: &pagespeed.Client{HTTP: srv.Client(), Endpoint: srv.URL}}
	sum, err := svc.RunPSI(ctx, site.ID, "mobile", []string{"https://example.com/"})
	if err != nil || len(sum.Reports) != 1 || sum.Reports[0].Error != "请登录 SiteMoment 账号后通过中转检测 PageSpeed" || calls != 1 {
		t.Fatalf("anonymous=%+v %v calls=%d", sum, err, calls)
	}
	relay.err = errors.New("今日 PageSpeed 检测次数已达上限，请明天再试")
	_, _ = svc.RunPSI(ctx, site.ID, "desktop", []string{"https://example.com/"})
	if calls != 1 {
		t.Fatal("signed-in relay error incorrectly fell back to Google")
	}
}
