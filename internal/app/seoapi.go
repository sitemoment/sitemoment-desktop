// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/cloud"
	"github.com/sitemoment/sitemoment-desktop/internal/seoapi"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
	"github.com/sitemoment/sitemoment-desktop/internal/webdata"
)

const (
	ttlKeywordDays = 30
	ttlSearchDays  = 14
	ttlSERPDays    = 7
	ttlTrendsDays  = 7
	ttlSuggestDays = 7
)

var ErrSEOLogin = errors.New("请先登录 SiteMoment 账号（设置 → SiteMoment 账号）后使用 SEO 数据")

// SEOAPIStatus is the signed-in account's monthly credits and enabled relay tools.
type SEOAPIStatus struct {
	SignedIn     bool         `json:"signedIn"`
	Plan         string       `json:"plan"`
	CreditsUsed  float64      `json:"creditsUsed"`
	CreditsLimit float64      `json:"creditsLimit"`
	CreditsMonth string       `json:"creditsMonth"`
	Tools        []cloud.Tool `json:"tools"`
}

type SEOAPIBalance struct{ SEOAPIStatus }

// KeywordLookupItem is one keyword's metrics from the cache or SiteMoment relay.
type KeywordLookupItem struct {
	Keyword   string   `json:"keyword"`
	FetchedAt int64    `json:"fetchedAt"`
	Volume    *float64 `json:"volume"`
	KD        *float64 `json:"kd"`
	CPC       *float64 `json:"cpc"`
	Cached    bool     `json:"cached"`
	Source    string   `json:"source"`
	Found     bool     `json:"found"`
}

// KeywordLookupResult summarizes a batch keyword lookup.
type KeywordLookupResult struct {
	Country string              `json:"country"`
	Items   []KeywordLookupItem `json:"items"`
	Credits float64             `json:"credits"`
	Cached  bool                `json:"cached"`
	Source  string              `json:"source"`
}

// RawSEOResult wraps a cached or freshly fetched relay JSON response.
type RawSEOResult struct {
	Endpoint string          `json:"endpoint"`
	Source   string          `json:"source"`
	Cached   bool            `json:"cached"`
	Credits  float64         `json:"credits"`
	Data     json.RawMessage `json:"data"`
}

// SERPQueryResult returns either a normalized SERPResult or raw provider JSON.
type SERPQueryResult struct {
	Query   string             `json:"query"`
	Country string             `json:"country"`
	Source  string             `json:"source"`
	Review  bool               `json:"review"`
	Cached  bool               `json:"cached"`
	Credits float64            `json:"credits"`
	SERP    *seoapi.SERPResult `json:"serp,omitempty"`
	Raw     json.RawMessage    `json:"raw,omitempty"`
}

// SEOAPIService uses the SiteMoment relay and a local SQLite cache.
// Google Suggest stays local and free.
type SEOAPIService struct {
	Store *store.Store
	Cloud interface {
		Data(context.Context, string, map[string]any) (cloud.DataResult, error)
	}
	Now           func() time.Time
	SuggestClient *webdata.Suggest
}

func (s *SEOAPIService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Status refreshes the signed-in account and enabled tools without buying data.
func (s *SEOAPIService) Status(ctx context.Context) (SEOAPIStatus, error) {
	st := SEOAPIStatus{Tools: []cloud.Tool{}}
	account, ok := s.Cloud.(interface {
		Me(context.Context) (cloud.Me, error)
		Catalog(context.Context) ([]cloud.Tool, error)
	})
	if !ok {
		return st, nil
	}
	me, err := account.Me(ctx)
	if errors.Is(err, cloud.ErrSignedOut) {
		return st, nil
	}
	if err != nil {
		return st, formatSEOErr(err)
	}
	st.SignedIn, st.Plan = true, me.Plan.Name
	if me.Credits != nil {
		st.CreditsUsed, st.CreditsLimit, st.CreditsMonth = me.Credits.Used, me.Credits.Limit, me.Credits.Month
	}
	tools, err := account.Catalog(ctx)
	if err != nil {
		return st, formatSEOErr(err)
	}
	for _, t := range tools {
		if t.Enabled {
			st.Tools = append(st.Tools, t)
		}
	}
	return st, nil
}

func (s *SEOAPIService) CheckBalance(ctx context.Context) (SEOAPIBalance, error) {
	st, err := s.Status(ctx)
	return SEOAPIBalance{SEOAPIStatus: st}, err
}

func formatSEOErr(err error) error {
	var ce *cloud.CreditsError
	switch {
	case errors.Is(err, cloud.ErrSignedOut):
		return ErrSEOLogin
	case errors.As(err, &ce):
		return fmt.Errorf("本月 SiteMoment 积分不足（已用 %g / %g）", ce.Used, ce.Limit)
	case errors.Is(err, cloud.ErrDataUnsupported):
		return cloud.ErrDataUnsupported
	case errors.Is(err, cloud.ErrDataUnavailable):
		return fmt.Errorf("SiteMoment 数据暂时不可用，请稍后再试：%w", err)
	}
	return err
}

func (s *SEOAPIService) data(ctx context.Context, tool string, params map[string]any) (cloud.DataResult, error) {
	if s.Cloud == nil {
		return cloud.DataResult{}, ErrSEOLogin
	}
	r, err := s.Cloud.Data(ctx, tool, params)
	return r, formatSEOErr(err)
}

func normalizeGL(gl string) string {
	gl = strings.ToLower(strings.TrimSpace(gl))
	if gl == "" {
		return "us"
	}
	return gl
}

type cachedKWMetric struct {
	FetchedAt int64    `json:"fetchedAt"`
	Volume    *float64 `json:"volume"`
	KD        *float64 `json:"kd"`
	CPC       *float64 `json:"cpc"`
	Found     bool     `json:"found"`
}

func kwCacheKey(gl, word string) string {
	return "seoapi:v1:kw:" + gl + ":" + word
}

// LookupKeywords batches cache misses to the relay (at most 100 words per call).
func (s *SEOAPIService) LookupKeywords(ctx context.Context, words []string, gl string, siteID int64, force bool) (KeywordLookupResult, error) {
	gl = normalizeGL(gl)
	seen := map[string]bool{}
	clean := make([]string, 0, len(words))
	for _, w := range words {
		nw := store.NormalizeKeyword(w)
		if nw == "" || seen[nw] {
			continue
		}
		seen[nw] = true
		clean = append(clean, nw)
	}
	if len(clean) == 0 {
		return KeywordLookupResult{}, errors.New("请提供至少一个关键词")
	}

	now := s.now().Unix()
	resultMap := map[string]KeywordLookupItem{}
	var misses []string

	for _, w := range clean {
		if !force && s.Store != nil {
			if raw, _, ok, err := s.Store.WebCache(ctx, kwCacheKey(gl, w), now); err == nil && ok {
				var cm cachedKWMetric
				if json.Unmarshal([]byte(raw), &cm) == nil {
					resultMap[w] = KeywordLookupItem{
						Keyword:   w,
						FetchedAt: cm.FetchedAt,
						Volume:    cm.Volume,
						KD:        cm.KD,
						CPC:       cm.CPC,
						Cached:    true,
						Source:    "sitemoment",
						Found:     cm.Found,
					}
					continue
				}
			}
		}
		misses = append(misses, w)
	}

	totalCredits := 0.0
	allCached := true

	if len(misses) > 0 {
		expiresAt := s.now().Add(ttlKeywordDays * 24 * time.Hour).Unix()

		for i := 0; i < len(misses); i += cloudBatchSize {
			batch := misses[i:min(i+cloudBatchSize, len(misses))]
			resp, err := s.data(ctx, "lookup_keywords", map[string]any{
				"keywords": batch,
				"gl":       gl,
			})
			if err != nil {
				return KeywordLookupResult{}, formatSEOErr(err)
			}
			totalCredits += resp.Credits
			allCached = allCached && resp.Cached

			parsed := cloud.ParseKeywordMetrics(resp.Data)
			for _, w := range batch {
				m, ok := parsed[w]
				item := KeywordLookupItem{
					Keyword:   w,
					FetchedAt: resp.FetchedAt,
					Volume:    m.Volume,
					KD:        m.KD,
					CPC:       m.CPC,
					Cached:    resp.Cached,
					Source:    "sitemoment",
					Found:     ok && (m.Volume != nil || m.KD != nil || m.CPC != nil),
				}
				resultMap[w] = item
				if s.Store != nil {
					cm := cachedKWMetric{FetchedAt: resp.FetchedAt, Volume: m.Volume, KD: m.KD, CPC: m.CPC, Found: item.Found}
					if b, err := json.Marshal(cm); err == nil {
						// Cache not-found briefly (24h) and found metrics for 30 days.
						exp := expiresAt
						if !item.Found {
							exp = s.now().Add(24 * time.Hour).Unix()
						}
						_ = s.Store.SetWebCache(ctx, kwCacheKey(gl, w), string(b), now, exp)
					}
				}
			}
		}
	}

	items := make([]KeywordLookupItem, 0, len(clean))
	for _, w := range clean {
		it := resultMap[w]
		items = append(items, it)
		if siteID > 0 && s.Store != nil && it.Found {
			if kwRow, err := s.Store.AddKeyword(ctx, siteID, w, store.KindTarget, now); err == nil {
				for _, f := range []struct {
					name string
					val  *float64
				}{{"volume", it.Volume}, {"kd", it.KD}, {"cpc", it.CPC}} {
					if f.val != nil {
						_, _ = s.Store.SetKeywordMetric(ctx, kwRow.ID, f.name, *f.val, "sitemoment", now)
					}
				}
			}
		}
	}

	return KeywordLookupResult{
		Country: gl,
		Items:   items,
		Credits: totalCredits,
		Cached:  allCached,
		Source:  "sitemoment",
	}, nil
}

// FetchSiteKeywords is the compatibility entry point for the single quoted keyword flow.
func (s *SEOAPIService) FetchSiteKeywords(ctx context.Context, siteID int64, ids []int64) (FetchResult, error) {
	return (&KeywordService{Store: s.Store, SEO: s, Now: s.Now}).FetchCloud(ctx, siteID, ids)
}

func (s *SEOAPIService) cachedRelay(ctx context.Context, cacheKey, endpoint string, body map[string]any, ttlDays int, force bool) (RawSEOResult, error) {
	now := s.now().Unix()
	if !force && s.Store != nil {
		if raw, _, ok, err := s.Store.WebCache(ctx, cacheKey, now); err == nil && ok {
			return RawSEOResult{
				Endpoint: endpoint,
				Source:   "sitemoment",
				Cached:   true,
				Data:     json.RawMessage(raw),
			}, nil
		}
	}
	resp, err := s.data(ctx, endpoint, body)
	if err != nil {
		return RawSEOResult{}, err
	}
	if s.Store != nil && ttlDays > 0 {
		exp := s.now().Add(time.Duration(ttlDays) * 24 * time.Hour).Unix()
		_ = s.Store.SetWebCache(ctx, cacheKey, string(resp.Data), now, exp)
	}
	return RawSEOResult{
		Endpoint: endpoint,
		Source:   "sitemoment",
		Cached:   resp.Cached,
		Credits:  resp.Credits,
		Data:     resp.Data,
	}, nil
}

// SearchKnownKeywords queries the relay keyword index (cached 14d).
func (s *SEOAPIService) SearchKnownKeywords(ctx context.Context, query, gl string, limit int, force bool) (RawSEOResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return RawSEOResult{}, errors.New("请提供检索词")
	}
	gl = normalizeGL(gl)
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	key := fmt.Sprintf("seoapi:v1:search:%s:%d:%s", gl, limit, strings.ToLower(query))
	return s.cachedRelay(ctx, key, "search_known_keywords", map[string]any{
		"query": query,
		"gl":    gl,
		"limit": limit,
	}, ttlSearchDays, force)
}

// KeywordDifficulty runs the relay KD analysis for one keyword (cached 30d).
func (s *SEOAPIService) KeywordDifficulty(ctx context.Context, keyword, gl string, force bool) (RawSEOResult, error) {
	keyword = store.NormalizeKeyword(keyword)
	if keyword == "" {
		return RawSEOResult{}, errors.New("请提供关键词")
	}
	gl = normalizeGL(gl)
	key := fmt.Sprintf("seoapi:v1:kd:%s:%s", gl, keyword)
	return s.cachedRelay(ctx, key, "keyword_difficulty", map[string]any{
		"keyword": keyword,
		"gl":      gl,
	}, ttlKeywordDays, force)
}

// KeywordIdeas expands a seed keyword via the relay `keyword_ideas` (cached 14d).
func (s *SEOAPIService) KeywordIdeas(ctx context.Context, seed, gl string, limit int, force bool) (RawSEOResult, error) {
	seed = strings.TrimSpace(seed)
	if seed == "" {
		return RawSEOResult{}, errors.New("请提供词根")
	}
	gl = normalizeGL(gl)
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	key := fmt.Sprintf("seoapi:v1:ideas:%s:%d:%s", gl, limit, strings.ToLower(seed))
	return s.cachedRelay(ctx, key, "keyword_ideas", map[string]any{
		"seeds": []string{seed},
		"gl":    gl,
		"limit": limit,
	}, ttlSearchDays, force)
}

// CompetitorKeywords pulls a competitor domain's ranking keywords via the relay `site_keywords` (cached 14d).
func (s *SEOAPIService) CompetitorKeywords(ctx context.Context, domain, gl string, limit int, force bool) (RawSEOResult, error) {
	domain = strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), "https://"), "http://")
	domain = strings.TrimPrefix(strings.Split(domain, "/")[0], "www.")
	if domain == "" {
		return RawSEOResult{}, errors.New("请提供竞品域名")
	}
	gl = normalizeGL(gl)
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	key := fmt.Sprintf("seoapi:v1:sitekw:%s:%d:%s", gl, limit, domain)
	return s.cachedRelay(ctx, key, "site_keywords", map[string]any{
		"target": domain,
		"gl":     gl,
		"limit":  limit,
	}, ttlSearchDays, force)
}

// Trends fetches 12-month Google Trends curve and verdict through SiteMoment (cached 7d).
func (s *SEOAPIService) Trends(ctx context.Context, keyword, rng string, force bool) (RawSEOResult, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return RawSEOResult{}, errors.New("请提供关键词")
	}
	rng = strings.TrimSpace(rng)
	if rng == "" {
		rng = "12m"
	}
	key := fmt.Sprintf("seoapi:v1:trends:%s:%s", rng, strings.ToLower(keyword))
	return s.cachedRelay(ctx, key, "google_trends", map[string]any{
		"keyword": keyword,
		"range":   rng,
	}, ttlTrendsDays, force)
}

// SERP uses the normalized Google relay, with the provider JSON fallback only
// when google_serp is unavailable. Review always uses serp_review.
func (s *SEOAPIService) SERP(ctx context.Context, query, gl string, review, force bool) (SERPQueryResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return SERPQueryResult{}, errors.New("请提供搜索词")
	}
	gl = normalizeGL(gl)
	tool := "google_serp"
	params := map[string]any{"q": query, "gl": gl}
	if review {
		tool = "serp_review"
		params = map[string]any{"keyword": query, "gl": gl}
	}
	key := fmt.Sprintf("seoapi:v2:%s:%s:%s", tool, gl, strings.ToLower(query))
	if !force && s.Store != nil {
		if raw, _, hit, err := s.Store.WebCache(ctx, key+":result", s.now().Unix()); err == nil && hit {
			var out SERPQueryResult
			if json.Unmarshal([]byte(raw), &out) == nil {
				out.Cached = true
				out.Credits = 0
				return out, nil
			}
		}
	}
	r, err := s.cachedRelay(ctx, key, tool, params, ttlSERPDays, force)
	if !review && errors.Is(err, cloud.ErrDataUnavailable) {
		tool = "serp"
		r, err = s.cachedRelay(ctx, key+":fallback", tool, map[string]any{"q": query, "gl": gl, "hl": "en"}, ttlSERPDays, force)
	}
	if err != nil {
		return SERPQueryResult{}, err
	}
	out := SERPQueryResult{Query: query, Country: gl, Source: r.Source, Review: review, Cached: r.Cached, Credits: r.Credits}
	if tool == "google_serp" {
		var sr seoapi.SERPResult
		if err := json.Unmarshal(r.Data, &sr); err != nil {
			return SERPQueryResult{}, fmt.Errorf("解析 SiteMoment SERP 失败：%w", err)
		}
		sr.Query, sr.Country = query, gl
		out.SERP = &sr
	} else {
		out.Raw = r.Data
	}
	if s.Store != nil {
		if raw, err := json.Marshal(out); err == nil {
			_ = s.Store.SetWebCache(ctx, key+":result", string(raw), s.now().Unix(), s.now().Add(ttlSERPDays*24*time.Hour).Unix())
		}
	}
	return out, nil
}

// Suggest fetches free Google Autocomplete long-tail suggestions and caches them for 7 days.
func (s *SEOAPIService) Suggest(ctx context.Context, seed, gl string, alphabet, force bool) ([]string, bool, error) {
	seed = strings.TrimSpace(seed)
	if seed == "" {
		return nil, false, errors.New("请提供词根")
	}
	gl = normalizeGL(gl)
	now := s.now().Unix()
	key := fmt.Sprintf("seoapi:v1:suggest:%s:%v:%s", gl, alphabet, strings.ToLower(seed))
	if !force && s.Store != nil {
		if raw, _, ok, err := s.Store.WebCache(ctx, key, now); err == nil && ok {
			var list []string
			if json.Unmarshal([]byte(raw), &list) == nil {
				return list, true, nil
			}
		}
	}
	sug := s.SuggestClient
	if sug == nil {
		sug = webdata.NewSuggest(webdata.DefaultSuggestURL)
	}
	list, err := sug.Expand(ctx, seed, "en", gl, alphabet)
	if err != nil && len(list) == 0 {
		return nil, false, err
	}
	if s.Store != nil && len(list) > 0 {
		if b, merr := json.Marshal(list); merr == nil {
			exp := s.now().Add(ttlSuggestDays * 24 * time.Hour).Unix()
			_ = s.Store.SetWebCache(ctx, key, string(b), now, exp)
		}
	}
	return list, false, nil
}
