// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// ActiveDayType is the built-in MXDP event type with one event per person
// per day they were active.
const ActiveDayType = "active_day"

// MXDPLatestDay is the newest day (YYYY-MM-DD) in any of the site's MXDP
// tables (people by sign-up day, events, error days, requests, AI), "" when
// there is none.
func (s *Store) MXDPLatestDay(ctx context.Context, siteID int64) (string, error) {
	var day sql.NullString
	err := s.db.QueryRowContext(ctx, "SELECT MAX(d) FROM ("+
		"SELECT MAX(day) AS d FROM mxdp_people WHERE site_id = ?1 AND day <> '' "+
		"UNION ALL SELECT MAX(day) FROM mxdp_events WHERE site_id = ?1 "+
		"UNION ALL SELECT MAX(day) FROM mxdp_error_days WHERE site_id = ?1 "+
		"UNION ALL SELECT MAX(day) FROM mxdp_requests WHERE site_id = ?1 "+
		"UNION ALL SELECT MAX(day) FROM mxdp_ai WHERE site_id = ?1)", siteID).Scan(&day)
	return day.String, err
}

func dayValues(rows *sql.Rows, err error) ([]DayValue, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DayValue{}
	for rows.Next() {
		var d DayValue
		if err := rows.Scan(&d.Day, &d.Value); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// MXDPNewPeopleDaily counts people who signed up on each day of [from, to]
// (tombstones are left out), by day ascending; days without sign-ups are
// omitted.
func (s *Store) MXDPNewPeopleDaily(ctx context.Context, siteID int64, from, to string) ([]DayValue, error) {
	return dayValues(s.db.QueryContext(ctx, "SELECT day, COUNT(*) FROM mxdp_people WHERE site_id = ? AND deleted = 0 AND day BETWEEN ? AND ? "+
		"GROUP BY day ORDER BY day", siteID, from, to))
}

// MXDPNewPeople counts people who signed up in [from, to] (no tombstones).
func (s *Store) MXDPNewPeople(ctx context.Context, siteID int64, from, to string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mxdp_people WHERE site_id = ? AND deleted = 0 AND day BETWEEN ? AND ?", siteID, from, to).Scan(&n)
	return n, err
}

// MXDPActiveDaily counts the people active on each day of [from, to]
// (events of type active_day), by day ascending; days without any are
// omitted.
func (s *Store) MXDPActiveDaily(ctx context.Context, siteID int64, from, to string) ([]DayValue, error) {
	return dayValues(s.db.QueryContext(ctx, "SELECT day, COUNT(DISTINCT person_id) FROM mxdp_events WHERE site_id = ? AND type = ? AND day BETWEEN ? AND ? "+
		"GROUP BY day ORDER BY day", siteID, ActiveDayType, from, to))
}

// MXDPActivePeople counts the distinct people active at least once in
// [from, to] (events of type active_day).
func (s *Store) MXDPActivePeople(ctx context.Context, siteID int64, from, to string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT person_id) FROM mxdp_events WHERE site_id = ? AND type = ? AND day BETWEEN ? AND ?",
		siteID, ActiveDayType, from, to).Scan(&n)
	return n, err
}

// MXDPHasActiveDays reports whether the site has any active_day event.
func (s *Store) MXDPHasActiveDays(ctx context.Context, siteID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM mxdp_events WHERE site_id = ? AND type = ?)", siteID, ActiveDayType).Scan(&n)
	return n == 1, err
}

// MXDPEventTypeStat is one event type's numbers over a period.
type MXDPEventTypeStat struct {
	Type   string `json:"type"`
	Events int64  `json:"events"`
	People int64  `json:"people"` // distinct people with this event type
}

// MXDPEventTypes sums events per type over [from, to], most events first.
func (s *Store) MXDPEventTypes(ctx context.Context, siteID int64, from, to string) ([]MXDPEventTypeStat, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT type, COUNT(*) AS n, COUNT(DISTINCT person_id) FROM mxdp_events WHERE site_id = ? AND day BETWEEN ? AND ? "+
		"GROUP BY type ORDER BY n DESC, type", siteID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MXDPEventTypeStat{}
	for rows.Next() {
		var r MXDPEventTypeStat
		if err := rows.Scan(&r.Type, &r.Events, &r.People); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MXDPTypeDay is the number of events of one type on one day.
type MXDPTypeDay struct {
	Type   string `json:"type"`
	Day    string `json:"day"`
	Events int64  `json:"events"`
}

// MXDPEventDays counts events per type and day over [from, to], by type
// then day; empty (type, day) pairs are omitted.
func (s *Store) MXDPEventDays(ctx context.Context, siteID int64, from, to string) ([]MXDPTypeDay, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT type, day, COUNT(*) FROM mxdp_events WHERE site_id = ? AND day BETWEEN ? AND ? "+
		"GROUP BY type, day ORDER BY type, day", siteID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MXDPTypeDay{}
	for rows.Next() {
		var r MXDPTypeDay
		if err := rows.Scan(&r.Type, &r.Day, &r.Events); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MXDPEventRow is one stored event without its body or attributes: what the
// product page lists. PersonID is the product's opaque id.
type MXDPEventRow struct {
	ID         string `json:"id"`
	PersonID   string `json:"personId"`
	Type       string `json:"type"`
	OccurredAt int64  `json:"occurredAt"`
	Day        string `json:"day"`
	Title      string `json:"title"`
}

// MXDPRecentEvents lists the newest events, of type typ when it is not ""
// (otherwise of every type except active_day), at most limit (1–500,
// default 50).
func (s *Store) MXDPRecentEvents(ctx context.Context, siteID int64, typ string, limit int) ([]MXDPEventRow, error) {
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	cond, arg := "type <> ?", ActiveDayType
	if typ != "" {
		cond, arg = "type = ?", typ
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, person_id, type, occurred_at, day, title FROM mxdp_events WHERE site_id = ? AND "+cond+
		" ORDER BY occurred_at DESC, id LIMIT ?", siteID, arg, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MXDPEventRow{}
	for rows.Next() {
		var r MXDPEventRow
		if err := rows.Scan(&r.ID, &r.PersonID, &r.Type, &r.OccurredAt, &r.Day, &r.Title); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MXDPErrorQuery selects error groups that occurred in a period.
type MXDPErrorQuery struct {
	SiteID int64
	// Release keeps only groups whose last_release is this one ("" keeps
	// every release). Pass the product's current release for "errors still
	// happening in the current version".
	Release  string
	From, To string // days (YYYY-MM-DD) whose counts are summed into Recent
	// Since also keeps groups last seen at or after this Unix time even when
	// no day in [From, To] has a count (the daily counts can lag behind).
	Since int64
	Limit int // 1–500, default 50
}

// MXDPErrorStat is an error group with its occurrences in the query's period.
type MXDPErrorStat struct {
	ID           string `json:"id"`
	Source       string `json:"source"`
	Level        string `json:"level"`
	Type         string `json:"type"`
	Message      string `json:"message"`
	File         string `json:"file"`
	Line         int    `json:"line"`
	Function     string `json:"function"`
	Route        string `json:"route"`
	FirstSeen    int64  `json:"firstSeen"`
	LastSeen     int64  `json:"lastSeen"`
	FirstRelease string `json:"firstRelease"`
	LastRelease  string `json:"lastRelease"`
	Total        int64  `json:"total"`  // since first seen, as the product counts it
	Recent       int64  `json:"recent"` // sum of the daily counts in [From, To]
}

// MXDPErrors lists error groups that occurred in the period (a daily count
// in [From, To], or last seen at or after Since), most occurrences in the
// period first, then the most recently seen.
func (s *Store) MXDPErrors(ctx context.Context, q MXDPErrorQuery) ([]MXDPErrorStat, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	rel := ""
	args := []any{q.From, q.To, q.SiteID}
	if q.Release != "" {
		rel = " AND e.last_release = ?"
		args = append(args, q.Release)
	}
	args = append(args, q.Since, limit)
	rows, err := s.db.QueryContext(ctx, "SELECT e.id, e.source, e.level, e.type, e.message, e.file, e.line_no, e.func_name, e.route, e.first_seen, e.last_seen, "+
		"e.first_release, e.last_release, e.total, COALESCE(d.n, 0) AS recent FROM mxdp_errors e "+
		"LEFT JOIN (SELECT error_id, SUM(total) AS n FROM mxdp_error_days WHERE site_id = ?3 AND day BETWEEN ?1 AND ?2 GROUP BY error_id) d ON d.error_id = e.id "+
		"WHERE e.site_id = ?3"+rel+" AND (COALESCE(d.n, 0) > 0 OR e.last_seen >= ?) "+
		"ORDER BY recent DESC, e.last_seen DESC, e.id LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MXDPErrorStat{}
	for rows.Next() {
		var r MXDPErrorStat
		if err := rows.Scan(&r.ID, &r.Source, &r.Level, &r.Type, &r.Message, &r.File, &r.Line, &r.Function, &r.Route, &r.FirstSeen, &r.LastSeen,
			&r.FirstRelease, &r.LastRelease, &r.Total, &r.Recent); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MXDPErrorDaily sums, per day of [from, to], the occurrences of error
// groups whose last_release is release ("" for every group); days without
// any are omitted.
func (s *Store) MXDPErrorDaily(ctx context.Context, siteID int64, release, from, to string) ([]DayValue, error) {
	rel, args := "", []any{siteID, from, to}
	if release != "" {
		rel = " AND EXISTS (SELECT 1 FROM mxdp_errors e WHERE e.site_id = d.site_id AND e.id = d.error_id AND e.last_release = ?)"
		args = append(args, release)
	}
	return dayValues(s.db.QueryContext(ctx, "SELECT d.day, SUM(d.total) FROM mxdp_error_days d WHERE d.site_id = ? AND d.day BETWEEN ? AND ?"+rel+
		" GROUP BY d.day ORDER BY d.day", args...))
}

// MXDPFirstDays are the oldest stored days (YYYY-MM-DD, "" when none) of
// the MXDP tables that are kept by day and pruned after mxdpsync.KeepDays.
// A newly bound product has nothing older than what the product still
// serves, so periods before these days have no data, not zeros.
type MXDPFirstDays struct {
	ErrorDays, Requests, AI string
}

// MXDPCovers reports whether a resource whose oldest stored day is first has
// data back to from: a period starting at from can be compared.
func MXDPCovers(first, from string) bool { return first != "" && first <= from }

// MXDPFirstDays reads the oldest stored day of error days, requests and AI.
func (s *Store) MXDPFirstDays(ctx context.Context, siteID int64) (MXDPFirstDays, error) {
	var f MXDPFirstDays
	err := s.db.QueryRowContext(ctx, "SELECT "+
		"COALESCE((SELECT MIN(day) FROM mxdp_error_days WHERE site_id = ?1), ''), "+
		"COALESCE((SELECT MIN(day) FROM mxdp_requests WHERE site_id = ?1), ''), "+
		"COALESCE((SELECT MIN(day) FROM mxdp_ai WHERE site_id = ?1), '')", siteID).Scan(&f.ErrorDays, &f.Requests, &f.AI)
	return f, err
}

// MXDPRequestTotals are request counts summed over a period.
type MXDPRequestTotals struct {
	Total     int64 `json:"total"`
	Status4xx int64 `json:"status4xx"`
	Status5xx int64 `json:"status5xx"`
	Routes    int   `json:"routes"`
}

// MXDPRequestTotals sums every route's requests over [from, to].
func (s *Store) MXDPRequestTotals(ctx context.Context, siteID int64, from, to string) (MXDPRequestTotals, error) {
	var t MXDPRequestTotals
	err := s.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(total), 0), COALESCE(SUM(status_4xx), 0), COALESCE(SUM(status_5xx), 0), COUNT(DISTINCT route) "+
		"FROM mxdp_requests WHERE site_id = ? AND day BETWEEN ? AND ?", siteID, from, to).Scan(&t.Total, &t.Status4xx, &t.Status5xx, &t.Routes)
	return t, err
}

// MXDPRequestDay is every route's requests on one day.
type MXDPRequestDay struct {
	Day       string `json:"day"`
	Total     int64  `json:"total"`
	Status5xx int64  `json:"status5xx"`
}

// MXDPRequestDaily sums every route's requests per day of [from, to], by
// day ascending; days without requests are omitted.
func (s *Store) MXDPRequestDaily(ctx context.Context, siteID int64, from, to string) ([]MXDPRequestDay, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT day, SUM(total), SUM(status_5xx) FROM mxdp_requests WHERE site_id = ? AND day BETWEEN ? AND ? "+
		"GROUP BY day ORDER BY day", siteID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MXDPRequestDay{}
	for rows.Next() {
		var r MXDPRequestDay
		if err := rows.Scan(&r.Day, &r.Total, &r.Status5xx); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MXDPRouteStat is one route's requests over a period. The product only
// reports latency per day, so AvgMs and P95Ms are the daily values
// averaged with each day's request count as the weight, and WorstP95Ms and
// MaxMs the highest daily values.
type MXDPRouteStat struct {
	Route      string  `json:"route"`
	Total      int64   `json:"total"`
	Status4xx  int64   `json:"status4xx"`
	Status5xx  int64   `json:"status5xx"`
	Rate5xx    float64 `json:"rate5xx"` // Status5xx / Total
	AvgMs      int64   `json:"avgMs"`
	P95Ms      int64   `json:"p95Ms"`
	WorstP95Ms int64   `json:"worstP95Ms"`
	MaxMs      int64   `json:"maxMs"`
}

// Orders of MXDPRoutes.
const (
	RouteBy5xx = "5xx" // most 5xx first, then the highest 5xx rate
	RouteByP95 = "p95" // slowest (weighted p95) first
)

// MXDPRoutes ranks routes over [from, to] by orderBy (RouteBy5xx or
// RouteByP95), at most limit (1–500, default 50).
func (s *Store) MXDPRoutes(ctx context.Context, siteID int64, from, to, orderBy string, limit int) ([]MXDPRouteStat, error) {
	var order string
	switch orderBy {
	case RouteBy5xx:
		order = "s5 DESC, s5 * 1.0 / NULLIF(n, 0) DESC, n DESC"
	case RouteByP95:
		order = "p95 DESC, n DESC"
	default:
		return nil, fmt.Errorf("%w: %s", ErrBadQuery, orderBy)
	}
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	rows, err := s.db.QueryContext(ctx, "SELECT route, SUM(total) AS n, SUM(status_4xx), SUM(status_5xx) AS s5, "+
		"CAST(ROUND(COALESCE(SUM(avg_ms * total) * 1.0 / NULLIF(SUM(total), 0), 0)) AS INTEGER), "+
		"CAST(ROUND(COALESCE(SUM(p95_ms * total) * 1.0 / NULLIF(SUM(total), 0), MAX(p95_ms))) AS INTEGER) AS p95, MAX(p95_ms), MAX(max_ms) "+
		"FROM mxdp_requests WHERE site_id = ? AND day BETWEEN ? AND ? GROUP BY route ORDER BY "+order+", route LIMIT ?", siteID, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MXDPRouteStat{}
	for rows.Next() {
		var r MXDPRouteStat
		if err := rows.Scan(&r.Route, &r.Total, &r.Status4xx, &r.Status5xx, &r.AvgMs, &r.P95Ms, &r.WorstP95Ms, &r.MaxMs); err != nil {
			return nil, err
		}
		if r.Total > 0 {
			r.Rate5xx = float64(r.Status5xx) / float64(r.Total)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MXDPAIStat is one AI route (kind, logical model, credential, upstream
// model) over a period; latencies are combined as in MXDPRouteStat, with
// calls as the weight.
type MXDPAIStat struct {
	Kind             string  `json:"kind"`
	Model            string  `json:"model"`
	Credential       string  `json:"credential"` // "" when every route failed
	UpstreamModel    string  `json:"upstreamModel"`
	Calls            int64   `json:"calls"`
	Failures         int64   `json:"failures"`
	Retried          int64   `json:"retried"`
	FailureRate      float64 `json:"failureRate"` // Failures / Calls
	AvgMs            int64   `json:"avgMs"`
	P95Ms            int64   `json:"p95Ms"`
	MaxMs            int64   `json:"maxMs"`
	PromptTokens     int64   `json:"promptTokens"`
	CompletionTokens int64   `json:"completionTokens"`
	Images           int64   `json:"images"`
}

// MXDPAIRoutes sums AI calls per route over [from, to], most calls first.
func (s *Store) MXDPAIRoutes(ctx context.Context, siteID int64, from, to string) ([]MXDPAIStat, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT kind, model, credential, upstream_model, SUM(calls) AS n, SUM(failures), SUM(retried), "+
		"CAST(ROUND(COALESCE(SUM(avg_ms * calls) * 1.0 / NULLIF(SUM(calls), 0), 0)) AS INTEGER), "+
		"CAST(ROUND(COALESCE(SUM(p95_ms * calls) * 1.0 / NULLIF(SUM(calls), 0), MAX(p95_ms))) AS INTEGER), MAX(max_ms), "+
		"SUM(prompt_tokens), SUM(completion_tokens), SUM(images) FROM mxdp_ai WHERE site_id = ? AND day BETWEEN ? AND ? "+
		"GROUP BY kind, model, credential, upstream_model ORDER BY n DESC, kind, model, credential, upstream_model", siteID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MXDPAIStat{}
	for rows.Next() {
		var r MXDPAIStat
		if err := rows.Scan(&r.Kind, &r.Model, &r.Credential, &r.UpstreamModel, &r.Calls, &r.Failures, &r.Retried, &r.AvgMs, &r.P95Ms, &r.MaxMs,
			&r.PromptTokens, &r.CompletionTokens, &r.Images); err != nil {
			return nil, err
		}
		if r.Calls > 0 {
			r.FailureRate = float64(r.Failures) / float64(r.Calls)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MXDPEventBodies reads the bodies (body_markdown) of the site's events
// with the given ids; events without a body are left out. Only the agent's
// product data tools call it, when the user's question needs the text.
func (s *Store) MXDPEventBodies(ctx context.Context, siteID int64, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	args := []any{siteID}
	marks := make([]string, len(ids))
	for i, id := range ids {
		marks[i] = "?"
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, data FROM mxdp_events WHERE site_id = ? AND id IN ("+strings.Join(marks, ", ")+")", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		var d struct {
			Body string `json:"body_markdown"`
		}
		if json.Unmarshal([]byte(data), &d) == nil && d.Body != "" {
			out[id] = d.Body
		}
	}
	return out, rows.Err()
}
