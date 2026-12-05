// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"database/sql"
	"math"
	"net/url"
	"strings"
)

// ExpectedCTR returns a conservative Google web-search benchmark CTR for an
// average ranking position (1-indexed).
func ExpectedCTR(position float64) float64 {
	switch {
	case position <= 0:
		return 0
	case position <= 1.5:
		return 0.20
	case position <= 2.5:
		return 0.12
	case position <= 3.5:
		return 0.08
	case position <= 5.5:
		return 0.05
	case position <= 8.5:
		return 0.03
	case position <= 12.5:
		return 0.018
	default:
		return 0.01
	}
}

// GrowthQueryItem is a query opportunity (striking distance, low CTR, or decaying).
type GrowthQueryItem struct {
	Query         string   `json:"query"`
	Clicks        float64  `json:"clicks"`
	PrevClicks    float64  `json:"prevClicks"`
	Impressions   float64  `json:"impressions"`
	CTR           float64  `json:"ctr"`
	ExpectedCTR   float64  `json:"expectedCtr"`
	Position      float64  `json:"position"`
	PrevPosition  *float64 `json:"prevPosition"`
	EstGainClicks float64  `json:"estGainClicks"`
}

// GrowthPageItem is a page opportunity (low CTR or content decay) joined with local page title.
type GrowthPageItem struct {
	Page          string  `json:"page"`
	Title         string  `json:"title"`
	Clicks        float64 `json:"clicks"`
	PrevClicks    float64 `json:"prevClicks"`
	Impressions   float64 `json:"impressions"`
	CTR           float64 `json:"ctr"`
	ExpectedCTR   float64 `json:"expectedCtr"`
	Position      float64 `json:"position"`
	EstGainClicks float64 `json:"estGainClicks"`
}

// LowDwellItem is a landing page with strong session volume but low dwell time or high bounce rate.
type LowDwellItem struct {
	Path                 string  `json:"path"`
	Title                string  `json:"title"`
	Sessions             float64 `json:"sessions"`
	PrevSessions         float64 `json:"prevSessions"`
	AvgEngagementSeconds float64 `json:"avgEngagementSeconds"`
	EngagementRate       float64 `json:"engagementRate"`
	BounceRate           float64 `json:"bounceRate"`
	ViewsPerSession      float64 `json:"viewsPerSession"`
	KeyEvents            float64 `json:"keyEvents"`
}

func (s *Store) pageTitlesByURLAndPath(ctx context.Context, siteID int64) (byURL, byPath map[string]string) {
	byURL, byPath = map[string]string{}, map[string]string{}
	rows, err := s.db.QueryContext(ctx, "SELECT url, title FROM pages WHERE site_id = ? AND title <> ''", siteID)
	if err != nil {
		return byURL, byPath
	}
	defer rows.Close()
	for rows.Next() {
		var u, t string
		if rows.Scan(&u, &t) == nil {
			byURL[u] = t
			if parsed, err := url.Parse(u); err == nil {
				p := parsed.Path
				if p == "" {
					p = "/"
				}
				if _, exists := byPath[p]; !exists {
					byPath[p] = t
				}
			}
		}
	}
	return byURL, byPath
}

// StrikingQueries returns queries ranking 8.0–20.5 with meaningful impressions, ordered by estimated Top-5 click gain.
func (s *Store) StrikingQueries(ctx context.Context, siteID int64, from, to, prevFrom, prevTo string, limit int) ([]GrowthQueryItem, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.db.QueryContext(ctx, `
WITH cur AS (
  SELECT query, SUM(clicks) AS c, SUM(impressions) AS i,
    SUM(position * impressions) / NULLIF(SUM(impressions), 0) AS p
  FROM gsc_facts WHERE site_id = ? AND slice = 'query' AND day BETWEEN ? AND ? GROUP BY query),
prev AS (
  SELECT query, SUM(clicks) AS c,
    SUM(position * impressions) / NULLIF(SUM(impressions), 0) AS p
  FROM gsc_facts WHERE site_id = ? AND slice = 'query' AND day BETWEEN ? AND ? GROUP BY query)
SELECT cur.query, cur.c, COALESCE(prev.c, 0), cur.i, COALESCE(cur.c / NULLIF(cur.i, 0), 0), COALESCE(cur.p, 0), prev.p
FROM cur LEFT JOIN prev ON prev.query = cur.query
WHERE cur.i >= 15 AND cur.p >= 7.8 AND cur.p <= 20.5
ORDER BY cur.i DESC, cur.c DESC
LIMIT 200`, siteID, from, to, siteID, prevFrom, prevTo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GrowthQueryItem{}
	for rows.Next() {
		var it GrowthQueryItem
		var prevPos sql.NullFloat64
		if err := rows.Scan(&it.Query, &it.Clicks, &it.PrevClicks, &it.Impressions, &it.CTR, &it.Position, &prevPos); err != nil {
			return nil, err
		}
		if prevPos.Valid {
			v := prevPos.Float64
			it.PrevPosition = &v
		}
		targetCTR := math.Max(0.06, it.CTR*1.8)
		it.ExpectedCTR = targetCTR
		it.EstGainClicks = math.Max(1, math.Round(it.Impressions*math.Max(0, targetCTR-it.CTR)))
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Sort by estimated click gain descending, then impressions.
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].EstGainClicks > out[i].EstGainClicks || (out[j].EstGainClicks == out[i].EstGainClicks && out[j].Impressions > out[i].Impressions) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// LowCTRQueries finds queries ranking on page 1 (pos <= 10) whose CTR is under half the position benchmark.
func (s *Store) LowCTRQueries(ctx context.Context, siteID int64, from, to, prevFrom, prevTo string, limit int) ([]GrowthQueryItem, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.db.QueryContext(ctx, `
WITH cur AS (
  SELECT query, SUM(clicks) AS c, SUM(impressions) AS i,
    SUM(position * impressions) / NULLIF(SUM(impressions), 0) AS p
  FROM gsc_facts WHERE site_id = ? AND slice = 'query' AND day BETWEEN ? AND ? GROUP BY query),
prev AS (
  SELECT query, SUM(clicks) AS c,
    SUM(position * impressions) / NULLIF(SUM(impressions), 0) AS p
  FROM gsc_facts WHERE site_id = ? AND slice = 'query' AND day BETWEEN ? AND ? GROUP BY query)
SELECT cur.query, cur.c, COALESCE(prev.c, 0), cur.i, COALESCE(cur.c / NULLIF(cur.i, 0), 0), COALESCE(cur.p, 0), prev.p
FROM cur LEFT JOIN prev ON prev.query = cur.query
WHERE cur.i >= 30 AND cur.p > 0 AND cur.p <= 10.0
ORDER BY cur.i DESC
LIMIT 300`, siteID, from, to, siteID, prevFrom, prevTo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GrowthQueryItem{}
	for rows.Next() {
		var it GrowthQueryItem
		var prevPos sql.NullFloat64
		if err := rows.Scan(&it.Query, &it.Clicks, &it.PrevClicks, &it.Impressions, &it.CTR, &it.Position, &prevPos); err != nil {
			return nil, err
		}
		exp := ExpectedCTR(it.Position)
		if exp <= 0 || it.CTR >= exp*0.55 {
			continue
		}
		if prevPos.Valid {
			v := prevPos.Float64
			it.PrevPosition = &v
		}
		it.ExpectedCTR = exp
		gain := math.Round(it.Impressions * (exp*0.8 - it.CTR))
		if gain < 2 {
			continue
		}
		it.EstGainClicks = gain
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].EstGainClicks > out[i].EstGainClicks || (out[j].EstGainClicks == out[i].EstGainClicks && out[j].Impressions > out[i].Impressions) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// LowCTRPages finds top-10 ranking URLs whose CTR severely lags the position benchmark, enriched with crawled page title.
func (s *Store) LowCTRPages(ctx context.Context, siteID int64, from, to, prevFrom, prevTo string, limit int) ([]GrowthPageItem, error) {
	if limit <= 0 {
		limit = 20
	}
	byURL, byPath := s.pageTitlesByURLAndPath(ctx, siteID)
	rows, err := s.db.QueryContext(ctx, `
WITH cur AS (
  SELECT page, SUM(clicks) AS c, SUM(impressions) AS i,
    SUM(position * impressions) / NULLIF(SUM(impressions), 0) AS p
  FROM gsc_facts WHERE site_id = ? AND slice = 'page' AND day BETWEEN ? AND ? GROUP BY page),
prev AS (
  SELECT page, SUM(clicks) AS c
  FROM gsc_facts WHERE site_id = ? AND slice = 'page' AND day BETWEEN ? AND ? GROUP BY page)
SELECT cur.page, cur.c, COALESCE(prev.c, 0), cur.i, COALESCE(cur.c / NULLIF(cur.i, 0), 0), COALESCE(cur.p, 0)
FROM cur LEFT JOIN prev ON prev.page = cur.page
WHERE cur.i >= 40 AND cur.p > 0 AND cur.p <= 10.0
ORDER BY cur.i DESC
LIMIT 300`, siteID, from, to, siteID, prevFrom, prevTo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GrowthPageItem{}
	for rows.Next() {
		var it GrowthPageItem
		if err := rows.Scan(&it.Page, &it.Clicks, &it.PrevClicks, &it.Impressions, &it.CTR, &it.Position); err != nil {
			return nil, err
		}
		exp := ExpectedCTR(it.Position)
		if exp <= 0 || it.CTR >= exp*0.55 {
			continue
		}
		gain := math.Round(it.Impressions * (exp*0.8 - it.CTR))
		if gain < 2 {
			continue
		}
		it.ExpectedCTR = exp
		it.EstGainClicks = gain
		it.Title = byURL[it.Page]
		if it.Title == "" {
			if u, err := url.Parse(it.Page); err == nil {
				it.Title = byPath[u.Path]
			}
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].EstGainClicks > out[i].EstGainClicks {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// DecliningPages finds pages losing clicks vs the previous period (including pages that fell to 0 clicks).
func (s *Store) DecliningPages(ctx context.Context, siteID int64, from, to, prevFrom, prevTo string, limit int) ([]GrowthPageItem, error) {
	if limit <= 0 {
		limit = 20
	}
	byURL, byPath := s.pageTitlesByURLAndPath(ctx, siteID)
	rows, err := s.db.QueryContext(ctx, `
SELECT page,
  SUM(CASE WHEN day BETWEEN ? AND ? THEN clicks ELSE 0 END) AS cur_c,
  SUM(CASE WHEN day BETWEEN ? AND ? THEN clicks ELSE 0 END) AS prev_c,
  SUM(CASE WHEN day BETWEEN ? AND ? THEN impressions ELSE 0 END) AS cur_i,
  COALESCE(SUM(CASE WHEN day BETWEEN ? AND ? THEN position * impressions ELSE 0 END) /
    NULLIF(SUM(CASE WHEN day BETWEEN ? AND ? THEN impressions ELSE 0 END), 0), 0) AS cur_p
FROM gsc_facts
WHERE site_id = ? AND slice = 'page' AND (day BETWEEN ? AND ? OR day BETWEEN ? AND ?)
GROUP BY page
HAVING prev_c >= 5 AND cur_c <= prev_c * 0.75 AND (prev_c - cur_c) >= 3
ORDER BY (prev_c - cur_c) DESC, prev_c DESC
LIMIT ?`, from, to, prevFrom, prevTo, from, to, from, to, from, to, siteID, from, to, prevFrom, prevTo, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GrowthPageItem{}
	for rows.Next() {
		var it GrowthPageItem
		if err := rows.Scan(&it.Page, &it.Clicks, &it.PrevClicks, &it.Impressions, &it.Position); err != nil {
			return nil, err
		}
		if it.Impressions > 0 {
			it.CTR = it.Clicks / it.Impressions
		}
		it.EstGainClicks = math.Max(1, math.Round(it.PrevClicks-it.Clicks))
		it.Title = byURL[it.Page]
		if it.Title == "" {
			if u, err := url.Parse(it.Page); err == nil {
				it.Title = byPath[u.Path]
			}
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// DecliningQueries finds search queries losing clicks vs the previous period.
func (s *Store) DecliningQueries(ctx context.Context, siteID int64, from, to, prevFrom, prevTo string, limit int) ([]GrowthQueryItem, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT query,
  SUM(CASE WHEN day BETWEEN ? AND ? THEN clicks ELSE 0 END) AS cur_c,
  SUM(CASE WHEN day BETWEEN ? AND ? THEN clicks ELSE 0 END) AS prev_c,
  SUM(CASE WHEN day BETWEEN ? AND ? THEN impressions ELSE 0 END) AS cur_i,
  COALESCE(SUM(CASE WHEN day BETWEEN ? AND ? THEN position * impressions ELSE 0 END) /
    NULLIF(SUM(CASE WHEN day BETWEEN ? AND ? THEN impressions ELSE 0 END), 0), 0) AS cur_p,
  SUM(CASE WHEN day BETWEEN ? AND ? THEN position * impressions ELSE 0 END) /
    NULLIF(SUM(CASE WHEN day BETWEEN ? AND ? THEN impressions ELSE 0 END), 0) AS prev_p
FROM gsc_facts
WHERE site_id = ? AND slice = 'query' AND (day BETWEEN ? AND ? OR day BETWEEN ? AND ?)
GROUP BY query
HAVING prev_c >= 5 AND cur_c <= prev_c * 0.75 AND (prev_c - cur_c) >= 3
ORDER BY (prev_c - cur_c) DESC, prev_c DESC
LIMIT ?`, from, to, prevFrom, prevTo, from, to, from, to, from, to, prevFrom, prevTo, prevFrom, prevTo, siteID, from, to, prevFrom, prevTo, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GrowthQueryItem{}
	for rows.Next() {
		var it GrowthQueryItem
		var prevPos sql.NullFloat64
		if err := rows.Scan(&it.Query, &it.Clicks, &it.PrevClicks, &it.Impressions, &it.Position, &prevPos); err != nil {
			return nil, err
		}
		if it.Impressions > 0 {
			it.CTR = it.Clicks / it.Impressions
		}
		if prevPos.Valid {
			v := prevPos.Float64
			it.PrevPosition = &v
		}
		it.EstGainClicks = math.Max(1, math.Round(it.PrevClicks-it.Clicks))
		out = append(out, it)
	}
	return out, rows.Err()
}

// LowDwellLandings returns high-traffic GA4 landing pages with low dwell time (<25s when dwell > 0) or high bounce rate (>60%).
func (s *Store) LowDwellLandings(ctx context.Context, siteID int64, from, to, prevFrom, prevTo string, limit int) ([]LowDwellItem, error) {
	if limit <= 0 {
		limit = 20
	}
	_, byPath := s.pageTitlesByURLAndPath(ctx, siteID)
	landings, err := s.GATraffic(ctx, siteID, "landing", from, to, prevFrom, prevTo)
	if err != nil {
		return nil, err
	}
	out := []LowDwellItem{}
	for _, r := range landings {
		if r.Sessions < 10 {
			continue
		}
		lowDwell := r.EngagementSeconds > 0 && r.AvgEngagementSeconds < 25
		highBounce := r.BounceRate >= 0.60
		if !lowDwell && !highBounce {
			continue
		}
		p := r.Key
		if i := strings.IndexByte(p, '?'); i >= 0 {
			p = p[:i]
		}
		if p == "" {
			p = "/"
		}
		out = append(out, LowDwellItem{
			Path:                 r.Key,
			Title:                byPath[p],
			Sessions:             r.Sessions,
			PrevSessions:         r.PrevSessions,
			AvgEngagementSeconds: r.AvgEngagementSeconds,
			EngagementRate:       r.EngagementRate,
			BounceRate:           r.BounceRate,
			ViewsPerSession:      r.ViewsPerSession,
			KeyEvents:            r.KeyEvents,
		})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}
