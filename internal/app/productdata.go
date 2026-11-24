// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/mxdp"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// ProductWindow is the period the product page shows: the last Days days
// ending at the newest day of the site's product data, against the Days
// days before. Empty days mean the site has no product data yet.
type ProductWindow struct {
	Days     int    `json:"days"`
	From     string `json:"from"`
	To       string `json:"to"`
	PrevFrom string `json:"prevFrom"`
	PrevTo   string `json:"prevTo"`
}

// HasData reports whether the window has days (the site has product data).
func (w ProductWindow) HasData() bool { return w.To != "" }

func (w ProductWindow) bounds() (from, to, prevFrom, prevTo time.Time) {
	p := func(s string) time.Time { t, _ := time.Parse(store.DayLayout, s); return t }
	return p(w.From), p(w.To), p(w.PrevFrom), p(w.PrevTo)
}

// normDays keeps 7, 28 and 90; anything else is 28 (as the overview).
func normDays(days int) int {
	if days != 7 && days != 28 && days != 90 {
		return 28
	}
	return days
}

// productWindow is the site's window for days (7, 28 or 90).
func productWindow(ctx context.Context, st *store.Store, siteID int64, days int) (ProductWindow, error) {
	latest, err := st.MXDPLatestDay(ctx, siteID)
	if err != nil || latest == "" {
		return ProductWindow{Days: normDays(days)}, err
	}
	return dayWindow(latest, days)
}

// dayWindow is the window of days (7, 28 or 90) days ending at latest
// (YYYY-MM-DD), against the same number of days before: every source
// (Search Console, GA4, Bing, product data) uses it with its own newest day.
func dayWindow(latest string, days int) (ProductWindow, error) {
	w := ProductWindow{Days: normDays(days)}
	to, err := time.Parse(store.DayLayout, latest)
	if err != nil {
		return w, err
	}
	from := to.AddDate(0, 0, -(w.Days - 1))
	prevTo := from.AddDate(0, 0, -1)
	prevFrom := prevTo.AddDate(0, 0, -(w.Days - 1))
	f := func(t time.Time) string { return t.Format(store.DayLayout) }
	w.From, w.To, w.PrevFrom, w.PrevTo = f(from), f(to), f(prevFrom), f(prevTo)
	return w, nil
}

// atEnd is w moved to end at end (YYYY-MM-DD), same number of days; w
// itself when end is "" or w has no data.
func atEnd(w ProductWindow, end string) (ProductWindow, error) {
	if end == "" || !w.HasData() {
		return w, nil
	}
	return dayWindow(end, w.Days)
}

// fillDayValues is one DayValue per day in [from, to], 0 where pts has none.
func fillDayValues(from, to time.Time, pts []store.DayValue) []store.DayValue {
	by := make(map[string]float64, len(pts))
	for _, p := range pts {
		by[p.Day] = p.Value
	}
	out := []store.DayValue{}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		day := d.Format(store.DayLayout)
		out = append(out, store.DayValue{Day: day, Value: by[day]})
	}
	return out
}

// mxdpTiles are the overview's product tiles (新增用户, 活跃用户, 错误（当前版本）,
// 5xx 比例) for a site bound to MXDP, each only when its data is there. The
// window ends at end when it is given, otherwise at the newest day.
func mxdpTiles(ctx context.Context, st *store.Store, site store.Site, days int, end string) ([]Tile, error) {
	out := []Tile{}
	if site.MXDPBase == "" {
		return out, nil
	}
	w, err := productWindow(ctx, st, site.ID, days)
	if err != nil || !w.HasData() {
		return out, err
	}
	if w, err = atEnd(w, end); err != nil {
		return nil, err
	}
	from, to, _, _ := w.bounds()
	counts, err := st.MXDPCounts(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	tile := func(metric, label string) Tile {
		return Tile{Source: "mxdp", Metric: metric, Label: label, From: w.From, To: w.To}
	}

	if counts.People > 0 {
		t := tile("newUsers", "新增用户")
		n, err := st.MXDPNewPeople(ctx, site.ID, w.From, w.To)
		if err != nil {
			return nil, err
		}
		p, err := st.MXDPNewPeople(ctx, site.ID, w.PrevFrom, w.PrevTo)
		if err != nil {
			return nil, err
		}
		daily, err := st.MXDPNewPeopleDaily(ctx, site.ID, w.From, w.To)
		if err != nil {
			return nil, err
		}
		t.Current, t.Previous, t.Daily = float64(n), float64(p), fillValues(from, to, daily)
		out = append(out, t)
	}

	if ok, err := st.MXDPHasActiveDays(ctx, site.ID); err != nil {
		return nil, err
	} else if ok {
		t := tile("activeUsers", "活跃用户")
		n, err := st.MXDPActivePeople(ctx, site.ID, w.From, w.To)
		if err != nil {
			return nil, err
		}
		p, err := st.MXDPActivePeople(ctx, site.ID, w.PrevFrom, w.PrevTo)
		if err != nil {
			return nil, err
		}
		daily, err := st.MXDPActiveDaily(ctx, site.ID, w.From, w.To)
		if err != nil {
			return nil, err
		}
		t.Current, t.Previous, t.Daily = float64(n), float64(p), fillValues(from, to, daily)
		out = append(out, t)
	}

	prod, err := st.MXDPProduct(ctx, site.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if err == nil && prod.CurrentRelease != "" && slices.Contains(manifestResources(prod.Manifest), mxdp.ResourceErrors) && (counts.Errors > 0 || counts.Requests > 0) {
		// Occurrences in the window of the groups still happening in the
		// current release. The per-day counts are not per release, so the
		// period before would mostly count older releases: no comparison.
		t := tile("errors", "错误（当前版本）")
		t.LowerBetter, t.NoPrevious = true, true
		cur, err := st.MXDPErrorDaily(ctx, site.ID, prod.CurrentRelease, w.From, w.To)
		if err != nil {
			return nil, err
		}
		t.Daily = fillValues(from, to, cur)
		for _, v := range t.Daily {
			t.Current += v
		}
		out = append(out, t)
	}

	if counts.Requests > 0 {
		cur, err := st.MXDPRequestTotals(ctx, site.ID, w.From, w.To)
		if err != nil {
			return nil, err
		}
		if cur.Total > 0 {
			t := tile("rate5xx", "5xx 比例")
			t.Unit, t.LowerBetter = "pct", true
			prev, err := st.MXDPRequestTotals(ctx, site.ID, w.PrevFrom, w.PrevTo)
			if err != nil {
				return nil, err
			}
			daily, err := st.MXDPRequestDaily(ctx, site.ID, w.From, w.To)
			if err != nil {
				return nil, err
			}
			t.Current = float64(cur.Status5xx) / float64(cur.Total)
			first, err := st.MXDPFirstDays(ctx, site.ID)
			if err != nil {
				return nil, err
			}
			// Older request days are pruned or were never served: no comparison.
			if prev.Total > 0 && store.MXDPCovers(first.Requests, w.PrevFrom) {
				t.Previous = float64(prev.Status5xx) / float64(prev.Total)
			} else {
				t.NoPrevious = true
			}
			rates := make([]store.DayValue, 0, len(daily))
			for _, d := range daily {
				if d.Total > 0 {
					rates = append(rates, store.DayValue{Day: d.Day, Value: float64(d.Status5xx) / float64(d.Total)})
				}
			}
			t.Daily = fillValues(from, to, rates)
			out = append(out, t)
		}
	}
	return out, nil
}

// EventTypeRow is one event type on the product page.
type EventTypeRow struct {
	Type        string    `json:"type"`
	Description string    `json:"description"` // from the manifest, "" when not declared
	Events      int64     `json:"events"`
	People      int64     `json:"people"`
	PrevEvents  int64     `json:"prevEvents"`
	Daily       []float64 `json:"daily"` // one value per day of the window
}

// ProductSummary is the top of the product page: the source, KPI tiles,
// new and active users per day (with the period before) and event types.
type ProductSummary struct {
	Info            ProductInfo      `json:"info"`
	Window          ProductWindow    `json:"window"`
	Tiles           []Tile           `json:"tiles"`
	NewDaily        []store.DayValue `json:"newDaily"`
	PrevNewDaily    []store.DayValue `json:"prevNewDaily"`
	ActiveDaily     []store.DayValue `json:"activeDaily"`
	PrevActiveDaily []store.DayValue `json:"prevActiveDaily"`
	EventTypes      []EventTypeRow   `json:"eventTypes"`
}

// Summary is the product page's users-and-events part for the last days
// days (7, 28 or 90) of the site's product data.
func (p *ProductService) Summary(ctx context.Context, siteID int64, days int) (ProductSummary, error) {
	s := ProductSummary{Tiles: []Tile{}, NewDaily: []store.DayValue{}, PrevNewDaily: []store.DayValue{}, ActiveDaily: []store.DayValue{},
		PrevActiveDaily: []store.DayValue{}, EventTypes: []EventTypeRow{}}
	var err error
	if s.Info, err = p.Info(ctx, siteID); err != nil {
		return s, err
	}
	s.Window = ProductWindow{Days: normDays(days)}
	if !s.Info.Bound {
		return s, nil
	}
	if s.Window, err = productWindow(ctx, p.Store, siteID, days); err != nil || !s.Window.HasData() {
		return s, err
	}
	site, err := p.Store.Site(ctx, siteID)
	if err != nil {
		return s, err
	}
	if s.Tiles, err = mxdpTiles(ctx, p.Store, site, days, ""); err != nil {
		return s, err
	}
	w := s.Window
	from, to, prevFrom, prevTo := w.bounds()
	for _, q := range []struct {
		dst        *[]store.DayValue
		get        func(ctx context.Context, siteID int64, from, to string) ([]store.DayValue, error)
		prev       bool
		start, end time.Time
	}{
		{&s.NewDaily, p.Store.MXDPNewPeopleDaily, false, from, to},
		{&s.PrevNewDaily, p.Store.MXDPNewPeopleDaily, true, prevFrom, prevTo},
		{&s.ActiveDaily, p.Store.MXDPActiveDaily, false, from, to},
		{&s.PrevActiveDaily, p.Store.MXDPActiveDaily, true, prevFrom, prevTo},
	} {
		f, t := w.From, w.To
		if q.prev {
			f, t = w.PrevFrom, w.PrevTo
		}
		pts, err := q.get(ctx, siteID, f, t)
		if err != nil {
			return s, err
		}
		*q.dst = fillDayValues(q.start, q.end, pts)
	}

	types, err := p.Store.MXDPEventTypes(ctx, siteID, w.From, w.To)
	if err != nil {
		return s, err
	}
	prevTypes, err := p.Store.MXDPEventTypes(ctx, siteID, w.PrevFrom, w.PrevTo)
	if err != nil {
		return s, err
	}
	typeDays, err := p.Store.MXDPEventDays(ctx, siteID, w.From, w.To)
	if err != nil {
		return s, err
	}
	desc := eventTypeDescriptions(s.Info.Product)
	prev := map[string]int64{}
	for _, t := range prevTypes {
		prev[t.Type] = t.Events
	}
	perType := map[string][]store.DayValue{}
	for _, d := range typeDays {
		perType[d.Type] = append(perType[d.Type], store.DayValue{Day: d.Day, Value: float64(d.Events)})
	}
	for _, t := range types {
		s.EventTypes = append(s.EventTypes, EventTypeRow{Type: t.Type, Description: desc[t.Type], Events: t.Events, People: t.People,
			PrevEvents: prev[t.Type], Daily: fillValues(from, to, perType[t.Type])})
	}
	return s, nil
}

// eventTypeDescriptions maps the manifest's event types to their descriptions.
func eventTypeDescriptions(prod *store.MXDPProduct) map[string]string {
	out := map[string]string{}
	if prod == nil {
		return out
	}
	var m mxdp.Manifest
	if json.Unmarshal([]byte(prod.Manifest), &m) != nil {
		return out
	}
	for _, t := range m.EventTypes {
		out[t.Type] = t.Description
	}
	return out
}

// ProductEvents lists the newest events (type, time and title; no body,
// attributes or profile).
type ProductEvents struct {
	Events []store.MXDPEventRow `json:"events"`
}

// Events lists the site's newest events of type typ ("" for every type but
// active_day), at most limit (default 50, at most 500).
func (p *ProductService) Events(ctx context.Context, siteID int64, typ string, limit int) (ProductEvents, error) {
	rows, err := p.Store.MXDPRecentEvents(ctx, siteID, typ, limit)
	return ProductEvents{Events: rows}, err
}

// ProductErrors is the error list of the product page.
type ProductErrors struct {
	Window ProductWindow `json:"window"`
	// Release is the product's current release, "" when unknown; when the
	// list is limited to it, AllReleases is false.
	Release     string                `json:"release"`
	AllReleases bool                  `json:"allReleases"`
	Errors      []store.MXDPErrorStat `json:"errors"`
}

// Errors lists the error groups that occurred in the window (the last days
// days of product data), by occurrences in the window. Unless allReleases,
// only groups whose last release is the product's current release: errors
// still happening in the current version.
func (p *ProductService) Errors(ctx context.Context, siteID int64, days int, allReleases bool) (ProductErrors, error) {
	out := ProductErrors{Errors: []store.MXDPErrorStat{}, AllReleases: allReleases}
	w, err := productWindow(ctx, p.Store, siteID, days)
	out.Window = w
	if err != nil || !w.HasData() {
		return out, err
	}
	prod, err := p.Store.MXDPProduct(ctx, siteID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return out, err
	}
	out.Release = prod.CurrentRelease
	q := store.MXDPErrorQuery{SiteID: siteID, From: w.From, To: w.To, Since: dayStart(w.From, prod.Timezone)}
	if !allReleases {
		if out.Release == "" {
			out.AllReleases = true
		} else {
			q.Release = out.Release
		}
	}
	out.Errors, err = p.Store.MXDPErrors(ctx, q)
	return out, err
}

// dayStart is the Unix time a day (YYYY-MM-DD) starts in the timezone tz
// (UTC when empty or unknown).
func dayStart(day, tz string) int64 {
	loc, err := time.LoadLocation(tz)
	if err != nil || tz == "" {
		loc = time.UTC
	}
	t, err := time.ParseInLocation(store.DayLayout, day, loc)
	if err != nil {
		return 0
	}
	return t.Unix()
}

// ErrorSample is one recent occurrence of an error group.
type ErrorSample struct {
	OccurredAt int64  `json:"occurredAt"`
	Release    string `json:"release"`
	Message    string `json:"message"`
	Stack      string `json:"stack"`
	Route      string `json:"route"`
	Path       string `json:"path"`
	Status     int    `json:"status"`
	Platform   string `json:"platform"`
	Browser    string `json:"browser"`
	OS         string `json:"os"`
}

// ErrorDetail is an error group read live from the product, with its
// latest samples and stacks. File is relative to the product's SourceRoot
// in Repository.
type ErrorDetail struct {
	Error      store.MXDPErrorStat `json:"error"`
	Repository string              `json:"repository"`
	SourceRoot string              `json:"sourceRoot"`
	Samples    []ErrorSample       `json:"samples"`
}

// ErrorDetail reads one error group with its samples and stacks from the
// product (live, not stored).
func (p *ProductService) ErrorDetail(ctx context.Context, siteID int64, id string) (ErrorDetail, error) {
	site, err := p.Store.Site(ctx, siteID)
	if err != nil {
		return ErrorDetail{}, err
	}
	if site.MXDPBase == "" {
		return ErrorDetail{}, errors.New("还没有绑定产品数据")
	}
	token, err := (&MXDPTokens{Secrets: p.Secrets}).MXDPToken(siteID, site.MXDPBase)
	if err != nil {
		return ErrorDetail{}, errors.New(syncMessage(err))
	}
	e, err := (&mxdp.Client{HTTP: p.HTTP, Base: site.MXDPBase, Token: token, Limiter: p.Limiter}).ErrorDetail(ctx, id)
	if errors.Is(err, mxdp.ErrNotFound) {
		return ErrorDetail{}, errors.New("产品里已经没有这个错误了（可能超过了保留期）")
	}
	if err != nil {
		return ErrorDetail{}, errors.New(syncMessage(err))
	}
	d := ErrorDetail{Samples: []ErrorSample{}, Error: store.MXDPErrorStat{ID: e.ID, Source: e.Source, Level: e.Level, Type: e.Type, Message: e.Message,
		File: e.Location.File, Line: e.Location.Line, Function: e.Location.Function, Route: e.Route, FirstSeen: e.FirstSeen, LastSeen: e.LastSeen,
		FirstRelease: e.FirstRelease, LastRelease: e.LastRelease, Total: e.Count}}
	for _, c := range e.Daily {
		d.Error.Recent += c.Count
	}
	if prod, err := p.Store.MXDPProduct(ctx, siteID); err == nil {
		d.Repository, d.SourceRoot = prod.Repository, prod.SourceRoot
	}
	for _, s := range e.Samples {
		d.Samples = append(d.Samples, ErrorSample{OccurredAt: s.OccurredAt, Release: s.Release, Message: s.Message, Stack: s.Stack, Route: s.Route,
			Path: s.Path, Status: s.Status, Platform: s.Platform, Browser: s.Browser, OS: s.OS})
	}
	return d, nil
}

// ProductRequests is the request section of the product page.
type ProductRequests struct {
	Window  ProductWindow           `json:"window"`
	OrderBy string                  `json:"orderBy"` // "5xx" | "p95"
	Totals  store.MXDPRequestTotals `json:"totals"`
	// PrevTotals is null when the stored requests do not reach back to the
	// start of the period before (pruned, or a newly bound product).
	PrevTotals *store.MXDPRequestTotals `json:"prevTotals"`
	Routes     []store.MXDPRouteStat    `json:"routes"`
}

// Requests ranks the routes over the window by orderBy ("5xx", the
// default, or "p95"), at most 50.
func (p *ProductService) Requests(ctx context.Context, siteID int64, days int, orderBy string) (ProductRequests, error) {
	if orderBy != store.RouteByP95 {
		orderBy = store.RouteBy5xx
	}
	out := ProductRequests{OrderBy: orderBy, Routes: []store.MXDPRouteStat{}}
	w, err := productWindow(ctx, p.Store, siteID, days)
	out.Window = w
	if err != nil || !w.HasData() {
		return out, err
	}
	if out.Totals, err = p.Store.MXDPRequestTotals(ctx, siteID, w.From, w.To); err != nil {
		return out, err
	}
	first, err := p.Store.MXDPFirstDays(ctx, siteID)
	if err != nil {
		return out, err
	}
	if store.MXDPCovers(first.Requests, w.PrevFrom) {
		prev, err := p.Store.MXDPRequestTotals(ctx, siteID, w.PrevFrom, w.PrevTo)
		if err != nil {
			return out, err
		}
		out.PrevTotals = &prev
	}
	out.Routes, err = p.Store.MXDPRoutes(ctx, siteID, w.From, w.To, orderBy, 50)
	return out, err
}

// ProductAI is the AI section of the product page.
type ProductAI struct {
	Window ProductWindow      `json:"window"`
	Routes []store.MXDPAIStat `json:"routes"`
}

// AI sums AI calls per route (kind, model, credential, upstream model)
// over the window, most calls first.
func (p *ProductService) AI(ctx context.Context, siteID int64, days int) (ProductAI, error) {
	out := ProductAI{Routes: []store.MXDPAIStat{}}
	w, err := productWindow(ctx, p.Store, siteID, days)
	out.Window = w
	if err != nil || !w.HasData() {
		return out, err
	}
	out.Routes, err = p.Store.MXDPAIRoutes(ctx, siteID, w.From, w.To)
	return out, err
}
