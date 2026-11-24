// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// MXDPProduct is the snapshot of a site's MXDP manifest.
type MXDPProduct struct {
	SiteID         int64    `json:"siteId"`
	ProductID      string   `json:"productId"`
	Name           string   `json:"name"`
	URL            string   `json:"url"`
	Description    string   `json:"description"`
	CurrentRelease string   `json:"currentRelease"`
	Repository     string   `json:"repository"`
	SourceRoot     string   `json:"sourceRoot"`
	Timezone       string   `json:"timezone"`
	RetentionDays  int      `json:"retentionDays"`
	Scopes         []string `json:"scopes"`
	// Manifest is the raw manifest JSON (resources, attributes, event_types).
	Manifest  string `json:"-"`
	FetchedAt int64  `json:"fetchedAt"`
}

// MXDPPerson is a product user; a tombstone keeps only ID, UpdatedAt,
// Deleted and Reason. Day is created_at's day in the product's timezone;
// Data is JSON with identities, attributes and url.
type MXDPPerson struct {
	ID          string
	UpdatedAt   int64
	CreatedAt   int64
	Day         string
	DisplayName string
	Locale      string
	Deleted     bool
	Reason      string
	Data        string
}

// MXDPEvent is one event; Day is occurred_at's day in the product's
// timezone; Data is JSON with body_markdown and attributes.
type MXDPEvent struct {
	ID         string
	PersonID   string
	Type       string
	OccurredAt int64
	UpdatedAt  int64
	Day        string
	Title      string
	Data       string
}

// MXDPError is an error group; Days are its per-day counts as last served
// (each day overwrites the stored one, older days are kept).
type MXDPError struct {
	ID           string
	UpdatedAt    int64
	Source       string
	Level        string
	Type         string
	Message      string
	File         string
	Line         int
	Function     string
	Route        string
	FirstSeen    int64
	LastSeen     int64
	FirstRelease string
	LastRelease  string
	Total        int64
	Days         []MXDPErrorDay
}

// MXDPErrorDay is an error group's count on a day (YYYY-MM-DD).
type MXDPErrorDay struct {
	Day   string
	Total int64
}

// MXDPRequest is one route's numbers for a day.
type MXDPRequest struct {
	ID        string // "{day} {route}" as served
	Day       string
	Route     string
	Total     int64
	Status4xx int64
	Status5xx int64
	AvgMs     int64
	P50Ms     int64
	P95Ms     int64
	P99Ms     int64
	MaxMs     int64
	UpdatedAt int64
}

// MXDPAI is one AI route's numbers for a day.
type MXDPAI struct {
	ID               string
	Day              string
	Kind             string
	Model            string
	Credential       string
	UpstreamModel    string
	Calls            int64
	Failures         int64
	Retried          int64
	AvgMs            int64
	P50Ms            int64
	P95Ms            int64
	MaxMs            int64
	PromptTokens     int64
	CompletionTokens int64
	Images           int64
	UpdatedAt        int64
}

// MXDPCounts is how many rows a site has per table.
type MXDPCounts struct {
	People    int `json:"people"`
	Events    int `json:"events"`
	Errors    int `json:"errors"`
	ErrorDays int `json:"errorDays"`
	Requests  int `json:"requests"`
	AI        int `json:"ai"`
}

// mxdpPurge deletes every MXDP row of a site (each statement takes the site id).
var mxdpPurge = []string{
	"DELETE FROM mxdp_products WHERE site_id = ?",
	"DELETE FROM mxdp_cursors WHERE site_id = ?",
	"DELETE FROM mxdp_people WHERE site_id = ?",
	"DELETE FROM mxdp_events WHERE site_id = ?",
	"DELETE FROM mxdp_errors WHERE site_id = ?",
	"DELETE FROM mxdp_error_days WHERE site_id = ?",
	"DELETE FROM mxdp_requests WHERE site_id = ?",
	"DELETE FROM mxdp_ai WHERE site_id = ?",
}

// ErrMXDPRebound means a sync run's write was refused because the site is
// no longer bound to the MXDP base the run reads from (it was rebound to
// another address or unbound meanwhile). Nothing was written.
var ErrMXDPRebound = errors.New("store: the site's product data source changed")

// checkMXDPBase fails with ErrMXDPRebound unless the site is bound to base
// (a non-empty base), inside tx.
func checkMXDPBase(ctx context.Context, tx *sql.Tx, siteID int64, base string) error {
	var cur string
	err := tx.QueryRowContext(ctx, "SELECT mxdp_base FROM sites WHERE id = ?", siteID).Scan(&cur)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMXDPRebound
	}
	if err != nil {
		return err
	}
	if base == "" || cur != base {
		return ErrMXDPRebound
	}
	return nil
}

// BindMXDP sets the site's MXDP API base ("" unbinds). A different base
// deletes all the site's MXDP data, cursors and sync ledger.
func (s *Store) BindMXDP(ctx context.Context, id int64, base string) error {
	return s.rebind(ctx, id, "", "mxdp_base", "", base, "mxdp", mxdpPurge...)
}

// SaveMXDPProduct writes the manifest snapshot of p.SiteID, read from base;
// it writes nothing and returns ErrMXDPRebound when the site is no longer
// bound to base.
func (s *Store) SaveMXDPProduct(ctx context.Context, base string, p MXDPProduct) error {
	scopes := p.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	sj, err := json.Marshal(scopes)
	if err != nil {
		return err
	}
	manifest := p.Manifest
	if manifest == "" {
		manifest = "{}"
	}
	tz := p.Timezone
	if tz == "" {
		tz = "UTC"
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkMXDPBase(ctx, tx, p.SiteID, base); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO mxdp_products (site_id, product_id, name, url, description, current_release, repository, source_root, timezone, retention_days, scopes, manifest, fetched_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(site_id) DO UPDATE SET product_id = excluded.product_id, name = excluded.name, url = excluded.url, "+
			"description = excluded.description, current_release = excluded.current_release, repository = excluded.repository, source_root = excluded.source_root, "+
			"timezone = excluded.timezone, retention_days = excluded.retention_days, scopes = excluded.scopes, manifest = excluded.manifest, fetched_at = excluded.fetched_at",
			p.SiteID, p.ProductID, p.Name, p.URL, p.Description, p.CurrentRelease, p.Repository, p.SourceRoot, tz, p.RetentionDays, string(sj), manifest, p.FetchedAt)
		return err
	})
}

// MXDPProduct returns the site's manifest snapshot or ErrNotFound.
func (s *Store) MXDPProduct(ctx context.Context, siteID int64) (MXDPProduct, error) {
	var p MXDPProduct
	var scopes string
	err := s.db.QueryRowContext(ctx, "SELECT site_id, product_id, name, url, description, current_release, repository, source_root, timezone, retention_days, scopes, manifest, fetched_at "+
		"FROM mxdp_products WHERE site_id = ?", siteID).
		Scan(&p.SiteID, &p.ProductID, &p.Name, &p.URL, &p.Description, &p.CurrentRelease, &p.Repository, &p.SourceRoot, &p.Timezone, &p.RetentionDays, &scopes, &p.Manifest, &p.FetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal([]byte(scopes), &p.Scopes); err != nil || p.Scopes == nil {
		p.Scopes = []string{}
	}
	return p, nil
}

// MXDPCursor is the saved cursor of a resource, "" when there is none.
func (s *Store) MXDPCursor(ctx context.Context, siteID int64, resource string) (string, error) {
	var c string
	err := s.db.QueryRowContext(ctx, "SELECT cursor FROM mxdp_cursors WHERE site_id = ? AND resource = ?", siteID, resource).Scan(&c)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return c, err
}

// DeleteMXDPCursor forgets a resource's cursor (the next read starts over).
func (s *Store) DeleteMXDPCursor(ctx context.Context, siteID int64, resource string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM mxdp_cursors WHERE site_id = ? AND resource = ?", siteID, resource)
	return err
}

func saveCursor(ctx context.Context, tx *sql.Tx, siteID int64, resource, cursor string, at int64) error {
	if cursor == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO mxdp_cursors (site_id, resource, cursor, updated_at) VALUES (?, ?, ?, ?) "+
		"ON CONFLICT(site_id, resource) DO UPDATE SET cursor = excluded.cursor, updated_at = excluded.updated_at", siteID, resource, cursor, at)
	return err
}

// putPage writes rows with put and, in the same transaction, saves the
// page's next cursor ("" leaves the saved one alone). The page was read
// from base: when the site is no longer bound to it, nothing is written and
// the error is ErrMXDPRebound.
func (s *Store) putPage(ctx context.Context, siteID int64, base, resource, cursor string, at int64, put func(tx *sql.Tx) error) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkMXDPBase(ctx, tx, siteID, base); err != nil {
			return err
		}
		if err := put(tx); err != nil {
			return err
		}
		return saveCursor(ctx, tx, siteID, resource, cursor, at)
	})
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// PutMXDPPeople overwrites people by id and saves the cursor. A tombstone
// clears the person's profile and deletes all their events. A live person
// over a stored tombstone drops the events cursor, so the events left out
// while the person was a tombstone are read again (people come before
// events in a sync, and the event upserts make the re-read harmless).
func (s *Store) PutMXDPPeople(ctx context.Context, siteID int64, base string, rows []MXDPPerson, cursor string, at int64) error {
	return s.putPage(ctx, siteID, base, "people", cursor, at, func(tx *sql.Tx) error {
		ins, err := tx.PrepareContext(ctx, "INSERT INTO mxdp_people (site_id, id, updated_at, created_at, day, display_name, locale, deleted, reason, data) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) "+
			"ON CONFLICT(site_id, id) DO UPDATE SET updated_at = excluded.updated_at, created_at = excluded.created_at, day = excluded.day, display_name = excluded.display_name, "+
			"locale = excluded.locale, deleted = excluded.deleted, reason = excluded.reason, data = excluded.data")
		if err != nil {
			return err
		}
		defer ins.Close()
		revived := false
		for _, p := range rows {
			if p.Deleted {
				// Only the tombstone itself is kept: no profile, no events.
				p = MXDPPerson{ID: p.ID, UpdatedAt: p.UpdatedAt, Deleted: true, Reason: p.Reason}
				if _, err := tx.ExecContext(ctx, "DELETE FROM mxdp_events WHERE site_id = ? AND person_id = ?", siteID, p.ID); err != nil {
					return err
				}
			} else if !revived {
				var n int
				if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM mxdp_people WHERE site_id = ? AND id = ? AND deleted = 1", siteID, p.ID).Scan(&n); err != nil {
					return err
				}
				revived = n > 0
			}
			if _, err := ins.ExecContext(ctx, siteID, p.ID, p.UpdatedAt, p.CreatedAt, p.Day, p.DisplayName, p.Locale, b2i(p.Deleted), p.Reason, p.Data); err != nil {
				return err
			}
		}
		if revived {
			if _, err := tx.ExecContext(ctx, "DELETE FROM mxdp_cursors WHERE site_id = ? AND resource = 'events'", siteID); err != nil {
				return err
			}
		}
		return nil
	})
}

// PutMXDPEvents overwrites events by id and saves the cursor. Events of a
// person stored as a tombstone are dropped.
func (s *Store) PutMXDPEvents(ctx context.Context, siteID int64, base string, rows []MXDPEvent, cursor string, at int64) error {
	return s.putPage(ctx, siteID, base, "events", cursor, at, func(tx *sql.Tx) error {
		ins, err := tx.PrepareContext(ctx, "INSERT INTO mxdp_events (site_id, id, person_id, type, occurred_at, updated_at, day, title, data) "+
			"SELECT ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM mxdp_people WHERE site_id = ? AND id = ? AND deleted = 1) "+
			"ON CONFLICT(site_id, id) DO UPDATE SET person_id = excluded.person_id, type = excluded.type, occurred_at = excluded.occurred_at, "+
			"updated_at = excluded.updated_at, day = excluded.day, title = excluded.title, data = excluded.data")
		if err != nil {
			return err
		}
		defer ins.Close()
		for _, e := range rows {
			if _, err := ins.ExecContext(ctx, siteID, e.ID, e.PersonID, e.Type, e.OccurredAt, e.UpdatedAt, e.Day, e.Title, e.Data, siteID, e.PersonID); err != nil {
				return err
			}
		}
		return nil
	})
}

// PutMXDPErrors overwrites error groups by id, overwrites their served
// days and saves the cursor.
func (s *Store) PutMXDPErrors(ctx context.Context, siteID int64, base string, rows []MXDPError, cursor string, at int64) error {
	return s.putPage(ctx, siteID, base, "errors", cursor, at, func(tx *sql.Tx) error {
		ins, err := tx.PrepareContext(ctx, "INSERT INTO mxdp_errors (site_id, id, updated_at, source, level, type, message, file, line_no, func_name, route, first_seen, last_seen, first_release, last_release, total) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(site_id, id) DO UPDATE SET updated_at = excluded.updated_at, source = excluded.source, "+
			"level = excluded.level, type = excluded.type, message = excluded.message, file = excluded.file, line_no = excluded.line_no, func_name = excluded.func_name, "+
			"route = excluded.route, first_seen = excluded.first_seen, last_seen = excluded.last_seen, first_release = excluded.first_release, "+
			"last_release = excluded.last_release, total = excluded.total")
		if err != nil {
			return err
		}
		defer ins.Close()
		day, err := tx.PrepareContext(ctx, "INSERT INTO mxdp_error_days (site_id, error_id, day, total) VALUES (?, ?, ?, ?) "+
			"ON CONFLICT(site_id, error_id, day) DO UPDATE SET total = excluded.total")
		if err != nil {
			return err
		}
		defer day.Close()
		for _, e := range rows {
			if _, err := ins.ExecContext(ctx, siteID, e.ID, e.UpdatedAt, e.Source, e.Level, e.Type, e.Message, e.File, e.Line, e.Function, e.Route,
				e.FirstSeen, e.LastSeen, e.FirstRelease, e.LastRelease, e.Total); err != nil {
				return err
			}
			for _, d := range e.Days {
				if _, err := day.ExecContext(ctx, siteID, e.ID, d.Day, d.Total); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// PutMXDPRequests overwrites request stats by id and saves the cursor.
func (s *Store) PutMXDPRequests(ctx context.Context, siteID int64, base string, rows []MXDPRequest, cursor string, at int64) error {
	return s.putPage(ctx, siteID, base, "requests", cursor, at, func(tx *sql.Tx) error {
		ins, err := tx.PrepareContext(ctx, "INSERT INTO mxdp_requests (site_id, id, day, route, total, status_4xx, status_5xx, avg_ms, p50_ms, p95_ms, p99_ms, max_ms, updated_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(site_id, id) DO UPDATE SET day = excluded.day, route = excluded.route, total = excluded.total, "+
			"status_4xx = excluded.status_4xx, status_5xx = excluded.status_5xx, avg_ms = excluded.avg_ms, p50_ms = excluded.p50_ms, p95_ms = excluded.p95_ms, "+
			"p99_ms = excluded.p99_ms, max_ms = excluded.max_ms, updated_at = excluded.updated_at")
		if err != nil {
			return err
		}
		defer ins.Close()
		for _, r := range rows {
			if _, err := ins.ExecContext(ctx, siteID, r.ID, r.Day, r.Route, r.Total, r.Status4xx, r.Status5xx, r.AvgMs, r.P50Ms, r.P95Ms, r.P99Ms, r.MaxMs, r.UpdatedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// PutMXDPAI overwrites AI stats by id and saves the cursor.
func (s *Store) PutMXDPAI(ctx context.Context, siteID int64, base string, rows []MXDPAI, cursor string, at int64) error {
	return s.putPage(ctx, siteID, base, "ai", cursor, at, func(tx *sql.Tx) error {
		ins, err := tx.PrepareContext(ctx, "INSERT INTO mxdp_ai (site_id, id, day, kind, model, credential, upstream_model, calls, failures, retried, avg_ms, p50_ms, p95_ms, max_ms, "+
			"prompt_tokens, completion_tokens, images, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(site_id, id) DO UPDATE SET "+
			"day = excluded.day, kind = excluded.kind, model = excluded.model, credential = excluded.credential, upstream_model = excluded.upstream_model, "+
			"calls = excluded.calls, failures = excluded.failures, retried = excluded.retried, avg_ms = excluded.avg_ms, p50_ms = excluded.p50_ms, "+
			"p95_ms = excluded.p95_ms, max_ms = excluded.max_ms, prompt_tokens = excluded.prompt_tokens, completion_tokens = excluded.completion_tokens, "+
			"images = excluded.images, updated_at = excluded.updated_at")
		if err != nil {
			return err
		}
		defer ins.Close()
		for _, r := range rows {
			if _, err := ins.ExecContext(ctx, siteID, r.ID, r.Day, r.Kind, r.Model, r.Credential, r.UpstreamModel, r.Calls, r.Failures, r.Retried,
				r.AvgMs, r.P50Ms, r.P95Ms, r.MaxMs, r.PromptTokens, r.CompletionTokens, r.Images, r.UpdatedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// MarkMXDPFetched records a completed sync of base (sync_days source
// "mxdp", slice "fetch", day = the UTC day of at); LastFetched reads it
// back. It returns ErrMXDPRebound, recording nothing, when the site is no
// longer bound to base.
func (s *Store) MarkMXDPFetched(ctx context.Context, siteID int64, base string, at int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkMXDPBase(ctx, tx, siteID, base); err != nil {
			return err
		}
		today := time.Unix(at, 0).UTC().Format(DayLayout)
		return recordDays(ctx, tx, siteID, "mxdp", "fetch", today, today, map[string]int{today: 1}, at)
	})
}

// MXDPPerson returns one stored person or ErrNotFound.
func (s *Store) MXDPPerson(ctx context.Context, siteID int64, id string) (MXDPPerson, error) {
	var p MXDPPerson
	var deleted int
	err := s.db.QueryRowContext(ctx, "SELECT id, updated_at, created_at, day, display_name, locale, deleted, reason, data FROM mxdp_people WHERE site_id = ? AND id = ?", siteID, id).
		Scan(&p.ID, &p.UpdatedAt, &p.CreatedAt, &p.Day, &p.DisplayName, &p.Locale, &deleted, &p.Reason, &p.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	p.Deleted = deleted == 1
	return p, err
}

// MXDPCounts counts the site's stored MXDP rows.
func (s *Store) MXDPCounts(ctx context.Context, siteID int64) (MXDPCounts, error) {
	var c MXDPCounts
	err := s.db.QueryRowContext(ctx, "SELECT "+
		"(SELECT COUNT(*) FROM mxdp_people WHERE site_id = ?1), (SELECT COUNT(*) FROM mxdp_events WHERE site_id = ?1), "+
		"(SELECT COUNT(*) FROM mxdp_errors WHERE site_id = ?1), (SELECT COUNT(*) FROM mxdp_error_days WHERE site_id = ?1), "+
		"(SELECT COUNT(*) FROM mxdp_requests WHERE site_id = ?1), (SELECT COUNT(*) FROM mxdp_ai WHERE site_id = ?1)", siteID).
		Scan(&c.People, &c.Events, &c.Errors, &c.ErrorDays, &c.Requests, &c.AI)
	return c, err
}

// PruneMXDP deletes, for every site, error days, request and AI stats of
// days before cutoff's (UTC) day, and error groups last seen before cutoff
// (with their days). People and events are kept. It returns the rows deleted.
func (s *Store) PruneMXDP(ctx context.Context, cutoff time.Time) (int, error) {
	day := cutoff.UTC().Format(DayLayout)
	unix := cutoff.Unix()
	total := 0
	err := s.tx(ctx, func(tx *sql.Tx) error {
		for _, q := range []struct {
			sql string
			arg any
		}{
			{"DELETE FROM mxdp_error_days WHERE day < ?", day},
			{"DELETE FROM mxdp_requests WHERE day < ?", day},
			{"DELETE FROM mxdp_ai WHERE day < ?", day},
			{"DELETE FROM mxdp_error_days WHERE EXISTS (SELECT 1 FROM mxdp_errors e WHERE e.site_id = mxdp_error_days.site_id AND e.id = mxdp_error_days.error_id AND e.last_seen < ?)", unix},
			{"DELETE FROM mxdp_errors WHERE last_seen < ?", unix},
		} {
			res, err := tx.ExecContext(ctx, q.sql, q.arg)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			total += int(n)
		}
		return nil
	})
	return total, err
}
