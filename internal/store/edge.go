// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// PSIOpportunity is one actionable speed optimization returned by PageSpeed Insights Lighthouse.
type PSIOpportunity struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	SavingsMs  float64 `json:"savingsMs"`
	DisplayVal string  `json:"displayValue"`
}

// PSIReport stores one PageSpeed Insights + CrUX check for a URL and strategy ("mobile" | "desktop").
type PSIReport struct {
	ID            int64            `json:"id"`
	SiteID        int64            `json:"siteId"`
	URL           string           `json:"url"`
	Strategy      string           `json:"strategy"`
	CheckedAt     int64            `json:"checkedAt"`
	PerfScore     int              `json:"perfScore"`
	SEOScore      int              `json:"seoScore"`
	LCPMs         float64          `json:"lcpMs"`
	INPMs         float64          `json:"inpMs"`
	CLS           float64          `json:"cls"`
	FCPMs         float64          `json:"fcpMs"`
	TTFBMs        float64          `json:"ttfbMs"`
	CrUXLCPMs     float64          `json:"cruxLcpMs"`
	CrUXINPMs     float64          `json:"cruxInpMs"`
	CrUXCLS       float64          `json:"cruxCls"`
	CrUXCategory  string           `json:"cruxCategory"` // "FAST" | "AVERAGE" | "SLOW" | ""
	Opportunities []PSIOpportunity `json:"opportunities"`
	Error         string           `json:"error"`
}

// CFCountryStat is one country bucket from Cloudflare httpRequests1dGroups.
type CFCountryStat struct {
	Country  string `json:"country"`
	Requests int64  `json:"requests"`
	Threats  int64  `json:"threats"`
}

// CFDailyRow is one day of Cloudflare Free zone analytics (httpRequests1dGroups).
type CFDailyRow struct {
	SiteID         int64           `json:"siteId"`
	Day            string          `json:"day"`
	Requests       int64           `json:"requests"`
	CachedRequests int64           `json:"cachedRequests"`
	Bytes          int64           `json:"bytes"`
	CachedBytes    int64           `json:"cachedBytes"`
	PageViews      int64           `json:"pageViews"`
	Uniques        int64           `json:"uniques"`
	Threats        int64           `json:"threats"`
	Status2xx      int64           `json:"status2xx"`
	Status3xx      int64           `json:"status3xx"`
	Status4xx      int64           `json:"status4xx"`
	Status5xx      int64           `json:"status5xx"`
	Countries      []CFCountryStat `json:"countries"`
}

// BindCloudflare attaches (or clears when zoneID == "") a Cloudflare zone to a site.
// Changing the zone purges previously synced cf_daily rows for that site.
func (s *Store) BindCloudflare(ctx context.Context, id int64, account, zoneID, zoneName string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var old string
		err := tx.QueryRowContext(ctx, "SELECT cf_zone_id FROM sites WHERE id = ?", id).Scan(&old)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE sites SET cf_account = ?, cf_zone_id = ?, cf_zone_name = ? WHERE id = ?",
			account, zoneID, zoneName, id); err != nil {
			return err
		}
		if old != zoneID {
			if _, err := tx.ExecContext(ctx, "DELETE FROM cf_daily WHERE site_id = ?", id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM sync_days WHERE site_id = ? AND source = 'cf'", id); err != nil {
				return err
			}
		}
		return nil
	})
}

// InsertPSIReport saves one PageSpeed Insights + CrUX measurement and returns its row ID.
func (s *Store) InsertPSIReport(ctx context.Context, r PSIReport) (int64, error) {
	if r.Strategy == "" {
		r.Strategy = "mobile"
	}
	opps := r.Opportunities
	if opps == nil {
		opps = []PSIOpportunity{}
	}
	oppsJSON, err := json.Marshal(opps)
	if err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO psi_reports (
			site_id, url, strategy, checked_at, perf_score, seo_score,
			lcp_ms, inp_ms, cls, fcp_ms, ttfb_ms,
			crux_lcp_ms, crux_inp_ms, crux_cls, crux_category,
			opportunities_json, error
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.SiteID, r.URL, r.Strategy, r.CheckedAt, r.PerfScore, r.SEOScore,
		r.LCPMs, r.INPMs, r.CLS, r.FCPMs, r.TTFBMs,
		r.CrUXLCPMs, r.CrUXINPMs, r.CrUXCLS, r.CrUXCategory,
		string(oppsJSON), r.Error,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// LatestPSIReports returns the most recent PSI report per distinct URL for a site and strategy.
func (s *Store) LatestPSIReports(ctx context.Context, siteID int64, strategy string) ([]PSIReport, error) {
	if strategy == "" {
		strategy = "mobile"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.site_id, p.url, p.strategy, p.checked_at, p.perf_score, p.seo_score,
			p.lcp_ms, p.inp_ms, p.cls, p.fcp_ms, p.ttfb_ms,
			p.crux_lcp_ms, p.crux_inp_ms, p.crux_cls, p.crux_category,
			p.opportunities_json, p.error
		FROM psi_reports p
		JOIN (
			SELECT url, MAX(id) AS max_id
			FROM psi_reports
			WHERE site_id = ? AND strategy = ?
			GROUP BY url
		) latest ON p.id = latest.max_id
		ORDER BY p.checked_at DESC, p.id DESC`, siteID, strategy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PSIReport{}
	for rows.Next() {
		var r PSIReport
		var oppsRaw string
		if err := rows.Scan(
			&r.ID, &r.SiteID, &r.URL, &r.Strategy, &r.CheckedAt, &r.PerfScore, &r.SEOScore,
			&r.LCPMs, &r.INPMs, &r.CLS, &r.FCPMs, &r.TTFBMs,
			&r.CrUXLCPMs, &r.CrUXINPMs, &r.CrUXCLS, &r.CrUXCategory,
			&oppsRaw, &r.Error,
		); err != nil {
			return nil, err
		}
		r.Opportunities = []PSIOpportunity{}
		if oppsRaw != "" {
			_ = json.Unmarshal([]byte(oppsRaw), &r.Opportunities)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpsertCFDaily inserts or replaces daily Cloudflare analytics rows for a site.
func (s *Store) UpsertCFDaily(ctx context.Context, siteID int64, rows []CFDailyRow) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO cf_daily (
				site_id, day, requests, cached_requests, bytes, cached_bytes,
				page_views, uniques, threats,
				status_2xx, status_3xx, status_4xx, status_5xx, countries_json
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(site_id, day) DO UPDATE SET
				requests=excluded.requests,
				cached_requests=excluded.cached_requests,
				bytes=excluded.bytes,
				cached_bytes=excluded.cached_bytes,
				page_views=excluded.page_views,
				uniques=excluded.uniques,
				threats=excluded.threats,
				status_2xx=excluded.status_2xx,
				status_3xx=excluded.status_3xx,
				status_4xx=excluded.status_4xx,
				status_5xx=excluded.status_5xx,
				countries_json=excluded.countries_json`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, r := range rows {
			countries := r.Countries
			if countries == nil {
				countries = []CFCountryStat{}
			}
			cj, err := json.Marshal(countries)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx,
				siteID, r.Day, r.Requests, r.CachedRequests, r.Bytes, r.CachedBytes,
				r.PageViews, r.Uniques, r.Threats,
				r.Status2xx, r.Status3xx, r.Status4xx, r.Status5xx, string(cj),
			); err != nil {
				return err
			}
		}
		return nil
	})
}

// CFDailyRange returns daily Cloudflare analytics rows for a site in [from, to], ordered by day asc.
func (s *Store) CFDailyRange(ctx context.Context, siteID int64, from, to string) ([]CFDailyRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT site_id, day, requests, cached_requests, bytes, cached_bytes,
			page_views, uniques, threats,
			status_2xx, status_3xx, status_4xx, status_5xx, countries_json
		FROM cf_daily
		WHERE site_id = ? AND day >= ? AND day <= ?
		ORDER BY day ASC`, siteID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CFDailyRow{}
	for rows.Next() {
		var r CFDailyRow
		var cj string
		if err := rows.Scan(
			&r.SiteID, &r.Day, &r.Requests, &r.CachedRequests, &r.Bytes, &r.CachedBytes,
			&r.PageViews, &r.Uniques, &r.Threats,
			&r.Status2xx, &r.Status3xx, &r.Status4xx, &r.Status5xx, &cj,
		); err != nil {
			return nil, err
		}
		r.Countries = []CFCountryStat{}
		if cj != "" {
			_ = json.Unmarshal([]byte(cj), &r.Countries)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LatestCFDay returns the newest day stored in cf_daily for siteID, or "" if none.
func (s *Store) LatestCFDay(ctx context.Context, siteID int64) (string, error) {
	var day sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT MAX(day) FROM cf_daily WHERE site_id = ?", siteID).Scan(&day); err != nil {
		return "", err
	}
	return day.String, nil
}

// FlywheelDispatch records when a growth action was dispatched to local Claude Code.
type FlywheelDispatch struct {
	ActionKey      string  `json:"actionKey"`
	SiteID         int64   `json:"siteId"`
	Kind           string  `json:"kind"`
	Title          string  `json:"title"`
	DispatchedAt   int64   `json:"dispatchedAt"`
	BaselineMetric float64 `json:"baselineMetric"`
	Status         string  `json:"status"` // "dispatched" | "verified"
}

// UpsertDispatch records or refreshes a dispatched growth action.
func (s *Store) UpsertDispatch(ctx context.Context, d FlywheelDispatch) error {
	if d.Status == "" {
		d.Status = "dispatched"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO flywheel_dispatches (action_key, site_id, kind, title, dispatched_at, baseline_metric, status)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(action_key) DO UPDATE SET
			title=excluded.title,
			dispatched_at=excluded.dispatched_at,
			baseline_metric=excluded.baseline_metric,
			status=excluded.status`,
		d.ActionKey, d.SiteID, d.Kind, d.Title, d.DispatchedAt, d.BaselineMetric, d.Status)
	return err
}

// SetDispatchStatus updates the status ("dispatched" | "verified") of a recorded dispatch.
func (s *Store) SetDispatchStatus(ctx context.Context, actionKey, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE flywheel_dispatches SET status = ? WHERE action_key = ?`, status, actionKey)
	return err
}

// Dispatches returns recorded dispatches (all sites when siteID <= 0, or one site).
func (s *Store) Dispatches(ctx context.Context, siteID int64) ([]FlywheelDispatch, error) {
	q := `SELECT action_key, site_id, kind, title, dispatched_at, baseline_metric, status FROM flywheel_dispatches`
	var args []any
	if siteID > 0 {
		q += ` WHERE site_id = ?`
		args = append(args, siteID)
	}
	q += ` ORDER BY dispatched_at DESC LIMIT 200`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FlywheelDispatch{}
	for rows.Next() {
		var d FlywheelDispatch
		if err := rows.Scan(&d.ActionKey, &d.SiteID, &d.Kind, &d.Title, &d.DispatchedAt, &d.BaselineMetric, &d.Status); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
