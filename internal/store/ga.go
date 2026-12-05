// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"database/sql"
	"fmt"
)

// GARow is one GA4 row of a slice: "date" (Dim ""), "landing" (Dim is the
// landing page path) or "channel" (Dim is the default channel group).
type GARow struct {
	Day, Dim                                    string
	Sessions, Users, EngagedSessions, KeyEvents float64
	EngagementSeconds, PageViews                float64
}

// GATotals sums the "date" slice. Users are added up per day, so they are
// not unique users over the period.
type GATotals struct {
	Sessions          float64 `json:"sessions"`
	Users             float64 `json:"users"`
	EngagedSessions   float64 `json:"engagedSessions"`
	KeyEvents         float64 `json:"keyEvents"`
	EngagementSeconds float64 `json:"engagementSeconds"`
	PageViews         float64 `json:"pageViews"`
}

// DayValue is one day's value of one metric.
type DayValue struct {
	Day   string  `json:"day"`
	Value float64 `json:"value"`
}

// ReplaceGA replaces a slice's rows for days [from, through] and records
// every one of those days as fetched (source "ga"), even days without rows.
func (s *Store) ReplaceGA(ctx context.Context, siteID int64, slice, from, through string, rows []GARow, fetchedAt int64) error {
	perDay := map[string]int{}
	for _, r := range rows {
		perDay[r.Day]++
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM ga_facts WHERE site_id = ? AND slice = ? AND day BETWEEN ? AND ?", siteID, slice, from, through); err != nil {
			return err
		}
		ins, err := tx.PrepareContext(ctx, "INSERT INTO ga_facts (site_id, slice, day, dim, sessions, users, engaged_sessions, key_events, engagement_seconds, page_views) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) "+
			"ON CONFLICT(site_id, slice, day, dim) DO UPDATE SET sessions = excluded.sessions, users = excluded.users, "+
			"engaged_sessions = excluded.engaged_sessions, key_events = excluded.key_events, "+
			"engagement_seconds = excluded.engagement_seconds, page_views = excluded.page_views")
		if err != nil {
			return err
		}
		defer ins.Close()
		for _, r := range rows {
			if _, err := ins.ExecContext(ctx, siteID, slice, r.Day, r.Dim, r.Sessions, r.Users, r.EngagedSessions, r.KeyEvents, r.EngagementSeconds, r.PageViews); err != nil {
				return err
			}
		}
		return recordDays(ctx, tx, siteID, "ga", slice, from, through, perDay, fetchedAt)
	})
}

// GATotals sums the "date" slice over [from, to].
func (s *Store) GATotals(ctx context.Context, siteID int64, from, to string) (GATotals, error) {
	var t GATotals
	err := s.db.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(sessions), 0), COALESCE(SUM(users), 0), COALESCE(SUM(engaged_sessions), 0), COALESCE(SUM(key_events), 0), COALESCE(SUM(engagement_seconds), 0), COALESCE(SUM(page_views), 0) "+
			"FROM ga_facts WHERE site_id = ? AND slice = 'date' AND day BETWEEN ? AND ?", siteID, from, to).
		Scan(&t.Sessions, &t.Users, &t.EngagedSessions, &t.KeyEvents, &t.EngagementSeconds, &t.PageViews)
	return t, err
}

// GADaily is sessions per day of the "date" slice over [from, to] (days
// without a row are left out).
func (s *Store) GADaily(ctx context.Context, siteID int64, from, to string) ([]DayValue, error) {
	return s.dayValues(ctx, "SELECT day, sessions FROM ga_facts WHERE site_id = ? AND slice = 'date' AND day BETWEEN ? AND ? ORDER BY day", siteID, from, to)
}

// GADailyMetric returns a daily series for metric ("sessions", "avgEngagementSeconds", "engagementRate", "pageViews") over [from, to].
func (s *Store) GADailyMetric(ctx context.Context, siteID int64, metric, from, to string) ([]DayValue, error) {
	var expr string
	switch metric {
	case "sessions":
		expr = "sessions"
	case "avgEngagementSeconds":
		expr = "COALESCE(engagement_seconds / NULLIF(sessions, 0), 0)"
	case "engagementRate":
		expr = "COALESCE(engaged_sessions / NULLIF(sessions, 0), 0)"
	case "pageViews":
		expr = "page_views"
	default:
		return nil, fmt.Errorf("%w: %s", ErrBadQuery, metric)
	}
	return s.dayValues(ctx, "SELECT day, "+expr+" FROM ga_facts WHERE site_id = ? AND slice = 'date' AND day BETWEEN ? AND ? ORDER BY day", siteID, from, to)
}

// GATrafficRow compares one landing page or channel across two periods.
// Users are sums of daily counts, not distinct users over the period.
type GATrafficRow struct {
	Key                  string  `json:"key"`
	Sessions             float64 `json:"sessions"`
	Users                float64 `json:"users"`
	EngagedSessions      float64 `json:"engagedSessions"`
	KeyEvents            float64 `json:"keyEvents"`
	EngagementSeconds    float64 `json:"engagementSeconds"`
	AvgEngagementSeconds float64 `json:"avgEngagementSeconds"`
	PageViews            float64 `json:"pageViews"`
	ViewsPerSession      float64 `json:"viewsPerSession"`
	PrevSessions         float64 `json:"prevSessions"`
	EngagementRate       float64 `json:"engagementRate"`
	BounceRate           float64 `json:"bounceRate"`
	Share                float64 `json:"share"`
}

// GATraffic compares dimensions before limiting the result, so a previous
// value is never lost because it fell outside the previous period's top N.
// Landing pages are limited to 50; channels are all returned. Dimensions
// present only in the previous period remain visible with zero sessions.
func (s *Store) GATraffic(ctx context.Context, siteID int64, slice, from, to, prevFrom, prevTo string) ([]GATrafficRow, error) {
	if slice != "landing" && slice != "channel" {
		return nil, fmt.Errorf("%w: %s", ErrBadQuery, slice)
	}
	query := `SELECT dim,
		SUM(CASE WHEN day BETWEEN ? AND ? THEN sessions ELSE 0 END) AS se,
		SUM(CASE WHEN day BETWEEN ? AND ? THEN users ELSE 0 END),
		SUM(CASE WHEN day BETWEEN ? AND ? THEN engaged_sessions ELSE 0 END),
		SUM(CASE WHEN day BETWEEN ? AND ? THEN key_events ELSE 0 END),
		SUM(CASE WHEN day BETWEEN ? AND ? THEN engagement_seconds ELSE 0 END),
		SUM(CASE WHEN day BETWEEN ? AND ? THEN page_views ELSE 0 END),
		SUM(CASE WHEN day BETWEEN ? AND ? THEN sessions ELSE 0 END)
		FROM ga_facts WHERE site_id = ? AND slice = ? AND
		(day BETWEEN ? AND ? OR day BETWEEN ? AND ?)
		GROUP BY dim ORDER BY se DESC, dim ASC`
	if slice == "landing" {
		query += " LIMIT 50"
	}
	rows, err := s.db.QueryContext(ctx, query, from, to, from, to, from, to, from, to, from, to, from, to,
		prevFrom, prevTo, siteID, slice, from, to, prevFrom, prevTo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GATrafficRow{}
	for rows.Next() {
		var r GATrafficRow
		if err := rows.Scan(&r.Key, &r.Sessions, &r.Users, &r.EngagedSessions, &r.KeyEvents, &r.EngagementSeconds, &r.PageViews, &r.PrevSessions); err != nil {
			return nil, err
		}
		if r.Sessions > 0 {
			r.EngagementRate = r.EngagedSessions / r.Sessions
			r.BounceRate = max(0, min(1, 1-r.EngagementRate))
			r.AvgEngagementSeconds = r.EngagementSeconds / r.Sessions
			r.ViewsPerSession = r.PageViews / r.Sessions
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) dayValues(ctx context.Context, query string, args ...any) ([]DayValue, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DayValue{}
	for rows.Next() {
		var v DayValue
		if err := rows.Scan(&v.Day, &v.Value); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
