// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import "context"

// PageStat compares a page's current search metrics with its previous clicks.
// Position is weighted by impressions; CTR is total clicks / impressions.
type PageStat struct {
	Page        string  `json:"page"`
	Clicks      float64 `json:"clicks"`
	Impressions float64 `json:"impressions"`
	CTR         float64 `json:"ctr"`
	Position    float64 `json:"position"`
	PrevClicks  float64 `json:"prevClicks"`
}

// TopPages ranks current pages by clicks, then impressions, then URL,
// matching TopQueries. A page absent from the previous period has 0 clicks.
func (s *Store) TopPages(ctx context.Context, siteID int64, from, to, prevFrom, prevTo string, limit int) ([]PageStat, error) {
	rows, err := s.db.QueryContext(ctx, `
WITH cur AS (
  SELECT page, SUM(clicks) AS c, SUM(impressions) AS i,
    SUM(position * impressions) / NULLIF(SUM(impressions), 0) AS p
  FROM gsc_facts WHERE site_id = ? AND slice = 'page' AND day BETWEEN ? AND ? GROUP BY page),
prev AS (
  SELECT page, SUM(clicks) AS c
  FROM gsc_facts WHERE site_id = ? AND slice = 'page' AND day BETWEEN ? AND ? GROUP BY page)
SELECT cur.page, cur.c, cur.i, COALESCE(cur.c / NULLIF(cur.i, 0), 0), COALESCE(cur.p, 0), COALESCE(prev.c, 0)
FROM cur LEFT JOIN prev ON prev.page = cur.page
ORDER BY cur.c DESC, cur.i DESC, cur.page
LIMIT ?`, siteID, from, to, siteID, prevFrom, prevTo, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PageStat{}
	for rows.Next() {
		var p PageStat
		if err := rows.Scan(&p.Page, &p.Clicks, &p.Impressions, &p.CTR, &p.Position, &p.PrevClicks); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
