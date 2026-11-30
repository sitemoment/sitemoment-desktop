// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// BingDay is one day of Bing clicks and impressions.
type BingDay struct {
	Day                 string
	Clicks, Impressions float64
}

// BingStat is one query's (or page's) numbers for the week starting Week.
type BingStat struct {
	Week, Key                     string
	Clicks, Impressions, Position float64
}

// BingTotals sums Bing's daily traffic over a period.
type BingTotals struct {
	Clicks      float64 `json:"clicks"`
	Impressions float64 `json:"impressions"`
}

// bingStatTables maps a stat kind to its table and key column.
var bingStatTables = map[string][2]string{
	"query": {"bing_queries", "query"},
	"page":  {"bing_pages", "page"},
}

// ReplaceBingDaily writes the days Bing returned (older days Bing no longer
// returns are kept), records them in the ledger (slice "traffic") and marks
// a successful fetch (slice "fetch", day = the fetch day in UTC).
func (s *Store) ReplaceBingDaily(ctx context.Context, siteID int64, rows []BingDay, fetchedAt int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, r := range rows {
			if _, err := tx.ExecContext(ctx, "INSERT INTO bing_daily (site_id, day, clicks, impressions) VALUES (?, ?, ?, ?) "+
				"ON CONFLICT(site_id, day) DO UPDATE SET clicks = excluded.clicks, impressions = excluded.impressions",
				siteID, r.Day, r.Clicks, r.Impressions); err != nil {
				return err
			}
			if err := recordDays(ctx, tx, siteID, "bing", "traffic", r.Day, r.Day, map[string]int{r.Day: 1}, fetchedAt); err != nil {
				return err
			}
		}
		today := time.Unix(fetchedAt, 0).UTC().Format(DayLayout)
		return recordDays(ctx, tx, siteID, "bing", "fetch", today, today, map[string]int{today: len(rows)}, fetchedAt)
	})
}

// ReplaceBingStats writes the weeks Bing returned for kind ("query" or
// "page"), replacing those weeks' rows and keeping older weeks.
func (s *Store) ReplaceBingStats(ctx context.Context, siteID int64, kind string, rows []BingStat, fetchedAt int64) error {
	t, ok := bingStatTables[kind]
	if !ok {
		return errors.New("store: unknown Bing stat kind " + kind)
	}
	perWeek := map[string]int{}
	for _, r := range rows {
		perWeek[r.Week]++
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		for week := range perWeek {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+t[0]+" WHERE site_id = ? AND week = ?", siteID, week); err != nil {
				return err
			}
		}
		ins, err := tx.PrepareContext(ctx, "INSERT INTO "+t[0]+" (site_id, week, "+t[1]+", clicks, impressions, position) VALUES (?, ?, ?, ?, ?, ?) "+
			"ON CONFLICT(site_id, week, "+t[1]+") DO UPDATE SET clicks = excluded.clicks, impressions = excluded.impressions, position = excluded.position")
		if err != nil {
			return err
		}
		defer ins.Close()
		for _, r := range rows {
			if _, err := ins.ExecContext(ctx, siteID, r.Week, r.Key, r.Clicks, r.Impressions, r.Position); err != nil {
				return err
			}
		}
		for week, n := range perWeek {
			if err := recordDays(ctx, tx, siteID, "bing", kind, week, week, map[string]int{week: n}, fetchedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// LastFetched is the newest fetched_at of a source's slice, or 0.
func (s *Store) LastFetched(ctx context.Context, siteID int64, source, slice string) (int64, error) {
	var at sql.NullInt64
	err := s.db.QueryRowContext(ctx, "SELECT MAX(fetched_at) FROM sync_days WHERE site_id = ? AND source = ? AND slice = ?", siteID, source, slice).Scan(&at)
	return at.Int64, err
}

// BingTotals sums daily clicks and impressions over [from, to].
func (s *Store) BingTotals(ctx context.Context, siteID int64, from, to string) (BingTotals, error) {
	var t BingTotals
	err := s.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(clicks), 0), COALESCE(SUM(impressions), 0) FROM bing_daily WHERE site_id = ? AND day BETWEEN ? AND ?",
		siteID, from, to).Scan(&t.Clicks, &t.Impressions)
	return t, err
}

// BingDaily is clicks per day over [from, to] (days without a row are left out).
func (s *Store) BingDaily(ctx context.Context, siteID int64, from, to string) ([]DayValue, error) {
	return s.dayValues(ctx, "SELECT day, clicks FROM bing_daily WHERE site_id = ? AND day BETWEEN ? AND ? ORDER BY day", siteID, from, to)
}

// BingTrafficDaily includes both daily metrics, without filling missing days.
func (s *Store) BingTrafficDaily(ctx context.Context, siteID int64, from, to string) ([]DayPoint, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT day, clicks, impressions FROM bing_daily WHERE site_id = ? AND day BETWEEN ? AND ? ORDER BY day", siteID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DayPoint{}
	for rows.Next() {
		var p DayPoint
		if err := rows.Scan(&p.Day, &p.Clicks, &p.Impressions); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// BingEarliestDay is the earliest local daily or weekly record. Weekly dates
// are week starts; this is a coverage hint, not a promise of complete history.
func (s *Store) BingEarliestDay(ctx context.Context, siteID int64) (string, error) {
	var day string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MIN(day), '') FROM (
		SELECT MIN(day) AS day FROM bing_daily WHERE site_id = ?1
		UNION ALL SELECT MIN(week) FROM bing_queries WHERE site_id = ?1
		UNION ALL SELECT MIN(week) FROM bing_pages WHERE site_id = ?1
	)`, siteID).Scan(&day)
	return day, err
}

// BingTrafficRow compares a query or page's whole-week totals.
type BingTrafficRow struct {
	Key             string  `json:"key"`
	Clicks          float64 `json:"clicks"`
	Impressions     float64 `json:"impressions"`
	CTR             float64 `json:"ctr"`
	Position        float64 `json:"position"`
	PrevImpressions float64 `json:"prevImpressions"`
}

// BingTraffic aggregates weeks whose start is in [from, to] or
// [prevFrom, prevTo]. Callers extend each daily window's start by six days
// to include every intersecting week, without prorating it. Comparisons
// happen before the top-50 limit; previous-only keys remain as zero rows.
func (s *Store) BingTraffic(ctx context.Context, siteID int64, kind, from, to, prevFrom, prevTo string) ([]BingTrafficRow, error) {
	t, ok := bingStatTables[kind]
	if !ok {
		return nil, errors.New("store: unknown Bing stat kind " + kind)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+t[1]+`,
		SUM(CASE WHEN week BETWEEN ?1 AND ?2 THEN clicks ELSE 0 END),
		SUM(CASE WHEN week BETWEEN ?1 AND ?2 THEN impressions ELSE 0 END) AS im,
		COALESCE(SUM(CASE WHEN week BETWEEN ?1 AND ?2 THEN position * impressions ELSE 0 END) /
			NULLIF(SUM(CASE WHEN week BETWEEN ?1 AND ?2 THEN impressions ELSE 0 END), 0), 0),
		SUM(CASE WHEN week BETWEEN ?3 AND ?4 THEN impressions ELSE 0 END)
		FROM `+t[0]+` WHERE site_id = ?5 AND
		(week BETWEEN ?1 AND ?2 OR week BETWEEN ?3 AND ?4)
		GROUP BY `+t[1]+` ORDER BY im DESC, `+t[1]+` ASC LIMIT 50`, from, to, prevFrom, prevTo, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BingTrafficRow{}
	for rows.Next() {
		var r BingTrafficRow
		if err := rows.Scan(&r.Key, &r.Clicks, &r.Impressions, &r.Position, &r.PrevImpressions); err != nil {
			return nil, err
		}
		if r.Impressions > 0 {
			r.CTR = r.Clicks / r.Impressions
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
