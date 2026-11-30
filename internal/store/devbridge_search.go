// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"

	"github.com/sitemoment/sitemoment-desktop/internal/google"
)

// GSCQueryPages reads paired facts when available, never joining independent slices.
func (s *Store) GSCQueryPages(ctx context.Context, id int64, from, to string) ([]google.Row, error) {
	rows, e := s.db.QueryContext(ctx, `SELECT query,page,SUM(clicks),SUM(impressions),COALESCE(SUM(position*impressions)/NULLIF(SUM(impressions),0),0) FROM gsc_facts WHERE site_id=? AND day BETWEEN ? AND ? AND slice='query_page' AND query<>'' AND page<>'' GROUP BY query,page ORDER BY SUM(impressions) DESC,query,page LIMIT 10000`, id, from, to)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []google.Row{}
	for rows.Next() {
		r := google.Row{Keys: make([]string, 2)}
		if e := rows.Scan(&r.Keys[0], &r.Keys[1], &r.Clicks, &r.Impressions, &r.Position); e != nil {
			return nil, e
		}
		if r.Impressions > 0 {
			r.CTR = r.Clicks / r.Impressions
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
