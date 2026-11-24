// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mxdpsync copies a site's MXDP/1 product data (people, events,
// errors, request and AI stats) into the local database. Every resource
// is read incrementally with its saved cursor; each page is written
// together with its next cursor in one transaction, so a run that stops
// halfway resumes after the last page it stored.
package mxdpsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/gscsync"
	"github.com/sitemoment/sitemoment-desktop/internal/mxdp"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// Defaults of the Syncer's knobs.
const (
	DefaultRefreshAfter = 30 * time.Minute
	DefaultMaxRequests  = 200
	PageSize            = mxdp.MaxLimit
	// KeepDays is how long error days, request and AI stats (and errors by
	// last_seen) are kept locally; people and events are kept.
	KeepDays = 400
)

// ErrNotBound means the site has no MXDP address.
var ErrNotBound = errors.New("mxdpsync: site has no product data source")

// Tokens looks up a site's MXDP token for base: it returns the token only
// when it was saved for that address, and an error otherwise.
type Tokens interface {
	MXDPToken(siteID int64, base string) (string, error)
}

// Syncer copies one site's MXDP data into the store.
type Syncer struct {
	Store  *store.Store
	Tokens Tokens
	// HTTP sends the requests (from internal/netproxy).
	HTTP *http.Client
	// Limiter paces requests per API host; nil means no extra pacing.
	Limiter mxdp.Limiter
	Now     func() time.Time // default time.Now
	// RefreshAfter skips a site whose last complete sync is more recent;
	// default DefaultRefreshAfter.
	RefreshAfter time.Duration
	// MaxRequests caps the requests of one SyncSite call (the manifest
	// included); default DefaultMaxRequests.
	MaxRequests int

	pageSize int // tests only; 0 is PageSize
}

func (s *Syncer) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// SyncSite reads the manifest, saves its snapshot and pulls every listed
// resource from its saved cursor until has_more is false or MaxRequests is
// spent. Result.Remaining is the number of resources not caught up yet; a
// complete run is recorded so the next run within RefreshAfter is skipped.
func (s *Syncer) SyncSite(ctx context.Context, site store.Site) (gscsync.Result, error) {
	var res gscsync.Result
	// The caller's Site may have been read long ago: sync the address the
	// site is bound to now. Every write below is refused (ErrMXDPRebound)
	// once the site is bound elsewhere; the run then just stops, and the
	// sync queued by the rebinding reads the new address.
	cur, err := s.Store.Site(ctx, site.ID)
	if err != nil {
		return res, err
	}
	base := cur.MXDPBase
	if base == "" {
		if site.MXDPBase != "" {
			return res, nil // unbound since the caller looked
		}
		return res, ErrNotBound
	}
	res, err = s.sync(ctx, site.ID, base)
	if errors.Is(err, store.ErrMXDPRebound) {
		return res, nil
	}
	return res, err
}

func (s *Syncer) sync(ctx context.Context, siteID int64, base string) (gscsync.Result, error) {
	var res gscsync.Result
	every := s.RefreshAfter
	if every <= 0 {
		every = DefaultRefreshAfter
	}
	budget := s.MaxRequests
	if budget <= 0 {
		budget = DefaultMaxRequests
	}
	now := s.now()
	last, err := s.Store.LastFetched(ctx, siteID, "mxdp", "fetch")
	if err != nil {
		return res, err
	}
	if last > now.Add(-every).Unix() {
		return res, nil
	}
	token, err := s.Tokens.MXDPToken(siteID, base)
	if err != nil {
		// The token may already belong to a new address the site is
		// being bound to: then this run is moot rather than failed.
		if cur, serr := s.Store.Site(ctx, siteID); serr == nil && cur.MXDPBase != base {
			return res, store.ErrMXDPRebound
		}
		return res, err
	}
	c := &mxdp.Client{HTTP: s.HTTP, Base: base, Token: token, Limiter: s.Limiter}

	m, err := c.Manifest(ctx)
	res.Requests++
	if err != nil {
		return res, fmt.Errorf("MXDP manifest: %w", err)
	}
	if err := s.Store.SaveMXDPProduct(ctx, base, Snapshot(siteID, m, now.Unix())); err != nil {
		return res, err
	}
	size := PageSize
	if s.pageSize > 0 {
		size = s.pageSize
	}
	r := &run{s: s, c: c, siteID: siteID, base: base, loc: m.Location(), at: now.Unix(), budget: budget - 1, size: size}
	for _, name := range mxdp.Resources {
		if !m.Has(name) {
			continue
		}
		done, n, err := r.pull(ctx, name)
		res.Requests += n
		if err != nil {
			return res, fmt.Errorf("MXDP %s: %w", name, err)
		}
		if !done {
			res.Remaining++
		}
	}
	if res.Remaining == 0 {
		if err := s.Store.MarkMXDPFetched(ctx, siteID, base, now.Unix()); err != nil {
			return res, err
		}
	}
	return res, nil
}

// Snapshot is the store row of a manifest.
func Snapshot(siteID int64, m mxdp.Manifest, fetchedAt int64) store.MXDPProduct {
	raw := string(m.Raw)
	if raw == "" {
		b, _ := json.Marshal(m)
		raw = string(b)
	}
	return store.MXDPProduct{
		SiteID: siteID, ProductID: m.Product.ID, Name: m.Product.Name, URL: m.Product.URL, Description: m.Product.Description,
		CurrentRelease: m.Product.Release, Repository: m.Product.Repository, SourceRoot: m.Product.SourceRoot,
		Timezone: m.Product.Timezone, RetentionDays: m.Product.RetentionDays, Scopes: m.Scopes, Manifest: raw, FetchedAt: fetchedAt,
	}
}

// run is one SyncSite call's state.
type run struct {
	s      *Syncer
	c      *mxdp.Client
	siteID int64
	base   string // the address read; every write checks it is still bound
	loc    *time.Location
	at     int64
	budget int
	size   int
}

// pull pages through one resource from its saved cursor. It reports
// whether the resource is caught up and how many requests it made. An
// invalid cursor is dropped once and the resource read from the start.
func (r *run) pull(ctx context.Context, name string) (done bool, requests int, err error) {
	cursor, err := r.s.Store.MXDPCursor(ctx, r.siteID, name)
	if err != nil {
		return false, 0, err
	}
	restarted := false
	for {
		if r.budget <= 0 {
			return false, requests, nil
		}
		if err := ctx.Err(); err != nil {
			return false, requests, err
		}
		r.budget--
		requests++
		more, next, err := r.page(ctx, name, cursor)
		if errors.Is(err, mxdp.ErrInvalidCursor) && !restarted {
			restarted = true
			if err := r.s.Store.DeleteMXDPCursor(ctx, r.siteID, name); err != nil {
				return false, requests, err
			}
			cursor = ""
			continue
		}
		if err != nil {
			return false, requests, err
		}
		if !more {
			return true, requests, nil
		}
		cursor = next
	}
}

// page fetches and stores one page (with its next cursor).
func (r *run) page(ctx context.Context, name, cursor string) (more bool, next string, err error) {
	p := mxdp.Params{Limit: r.size, Cursor: cursor}
	st, id, base := r.s.Store, r.siteID, r.base
	switch name {
	case mxdp.ResourcePeople:
		pg, err := r.c.People(ctx, p)
		if err != nil {
			return false, "", err
		}
		return pg.HasMore, pg.NextCursor, st.PutMXDPPeople(ctx, id, base, people(pg.Items, r.loc), pg.NextCursor, r.at)
	case mxdp.ResourceEvents:
		pg, err := r.c.Events(ctx, p)
		if err != nil {
			return false, "", err
		}
		return pg.HasMore, pg.NextCursor, st.PutMXDPEvents(ctx, id, base, events(pg.Items, r.loc), pg.NextCursor, r.at)
	case mxdp.ResourceErrors:
		pg, err := r.c.Errors(ctx, p)
		if err != nil {
			return false, "", err
		}
		rows, err := errorRows(pg.Items)
		if err != nil {
			return false, "", err
		}
		return pg.HasMore, pg.NextCursor, st.PutMXDPErrors(ctx, id, base, rows, pg.NextCursor, r.at)
	case mxdp.ResourceRequests:
		pg, err := r.c.Requests(ctx, p)
		if err != nil {
			return false, "", err
		}
		rows, err := requestRows(pg.Items)
		if err != nil {
			return false, "", err
		}
		return pg.HasMore, pg.NextCursor, st.PutMXDPRequests(ctx, id, base, rows, pg.NextCursor, r.at)
	case mxdp.ResourceAI:
		pg, err := r.c.AI(ctx, p)
		if err != nil {
			return false, "", err
		}
		rows, err := aiRows(pg.Items)
		if err != nil {
			return false, "", err
		}
		return pg.HasMore, pg.NextCursor, st.PutMXDPAI(ctx, id, base, rows, pg.NextCursor, r.at)
	}
	return false, "", fmt.Errorf("unknown resource %q", name)
}

func jsonOf(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func people(items []mxdp.Person, loc *time.Location) []store.MXDPPerson {
	out := make([]store.MXDPPerson, 0, len(items))
	for _, p := range items {
		if p.Deleted {
			out = append(out, store.MXDPPerson{ID: p.ID, UpdatedAt: p.UpdatedAt, Deleted: true, Reason: p.Reason})
			continue
		}
		data := map[string]any{}
		if len(p.Identities) > 0 {
			data["identities"] = p.Identities
		}
		if len(p.Attributes) > 0 {
			data["attributes"] = p.Attributes
		}
		if p.URL != "" {
			data["url"] = p.URL
		}
		out = append(out, store.MXDPPerson{ID: p.ID, UpdatedAt: p.UpdatedAt, CreatedAt: p.CreatedAt, Day: mxdp.DayOf(p.CreatedAt, loc),
			DisplayName: p.DisplayName, Locale: p.Locale, Data: jsonOf(data)})
	}
	return out
}

func events(items []mxdp.Event, loc *time.Location) []store.MXDPEvent {
	out := make([]store.MXDPEvent, 0, len(items))
	for _, e := range items {
		data := map[string]any{}
		if e.BodyMarkdown != "" {
			data["body_markdown"] = e.BodyMarkdown
		}
		if len(e.Attributes) > 0 {
			data["attributes"] = e.Attributes
		}
		day := mxdp.DayOf(e.OccurredAt, loc)
		if e.Type == store.ActiveDayType {
			if d, ok := attrDay(e.Attributes["day"]); ok {
				day = d
			}
		}
		out = append(out, store.MXDPEvent{ID: e.ID, PersonID: e.PersonID, Type: e.Type, OccurredAt: e.OccurredAt, UpdatedAt: e.UpdatedAt,
			Day: day, Title: e.Title, Data: jsonOf(data)})
	}
	return out
}

// attrDay reads an active_day's attributes.day (an int YYYYMMDD, the day
// the product counted the person active) as YYYY-MM-DD.
func attrDay(v any) (string, bool) {
	var n float64
	switch x := v.(type) {
	case float64:
		n = x
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return "", false
		}
		n = f
	case int:
		n = float64(x)
	case int64:
		n = float64(x)
	default:
		return "", false
	}
	if n != math.Trunc(n) || n < 10000101 || n > 99991231 {
		return "", false
	}
	day, err := mxdp.FormatDay(int(n))
	return day, err == nil
}

func errorRows(items []mxdp.Error) ([]store.MXDPError, error) {
	out := make([]store.MXDPError, 0, len(items))
	for _, e := range items {
		row := store.MXDPError{ID: e.ID, UpdatedAt: e.UpdatedAt, Source: e.Source, Level: e.Level, Type: e.Type, Message: e.Message,
			File: e.Location.File, Line: e.Location.Line, Function: e.Location.Function, Route: e.Route, FirstSeen: e.FirstSeen, LastSeen: e.LastSeen,
			FirstRelease: e.FirstRelease, LastRelease: e.LastRelease, Total: e.Count}
		for _, d := range e.Daily {
			day, err := mxdp.FormatDay(d.Day)
			if err != nil {
				return nil, err
			}
			row.Days = append(row.Days, store.MXDPErrorDay{Day: day, Total: d.Count})
		}
		out = append(out, row)
	}
	return out, nil
}

func requestRows(items []mxdp.Request) ([]store.MXDPRequest, error) {
	out := make([]store.MXDPRequest, 0, len(items))
	for _, r := range items {
		day, err := mxdp.FormatDay(r.Day)
		if err != nil {
			return nil, err
		}
		out = append(out, store.MXDPRequest{ID: r.ID, Day: day, Route: r.Route, Total: r.Count, Status4xx: r.Status4xx, Status5xx: r.Status5xx,
			AvgMs: r.AvgMs, P50Ms: r.P50Ms, P95Ms: r.P95Ms, P99Ms: r.P99Ms, MaxMs: r.MaxMs, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

func aiRows(items []mxdp.AI) ([]store.MXDPAI, error) {
	out := make([]store.MXDPAI, 0, len(items))
	for _, r := range items {
		day, err := mxdp.FormatDay(r.Day)
		if err != nil {
			return nil, err
		}
		out = append(out, store.MXDPAI{ID: r.ID, Day: day, Kind: r.Kind, Model: r.Model, Credential: r.Credential, UpstreamModel: r.UpstreamModel,
			Calls: r.Calls, Failures: r.Failures, Retried: r.Retried, AvgMs: r.AvgMs, P50Ms: r.P50Ms, P95Ms: r.P95Ms, MaxMs: r.MaxMs,
			PromptTokens: r.PromptTokens, CompletionTokens: r.CompletionTokens, Images: r.Images, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}
