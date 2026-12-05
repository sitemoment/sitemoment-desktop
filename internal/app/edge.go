// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sitemoment/sitemoment-desktop/internal/cloud"
	"sort"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/cloudflare"
	"github.com/sitemoment/sitemoment-desktop/internal/pagespeed"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

const cfKeyPrefix = "cf:"

// EdgeService manages Google PageSpeed Insights / CrUX and Cloudflare Free analytics.
type PSIRelay interface {
	PSI(context.Context, string, string) (json.RawMessage, bool, int64, error)
}

type EdgeService struct {
	Cloud      PSIRelay
	Store      *store.Store
	Secrets    secret.Store
	PSI        *pagespeed.Client
	Cloudflare *cloudflare.Client
}

// PSISummary bundles the latest PageSpeed Insights + CrUX results for one site.
type PSISummary struct {
	SiteID   int64             `json:"siteId"`
	Strategy string            `json:"strategy"`
	Reports  []store.PSIReport `json:"reports"`
}

// CFTotals summarizes Cloudflare Free analytics over one period.
type CFTotals struct {
	Requests        int64   `json:"requests"`
	CachedRequests  int64   `json:"cachedRequests"`
	CacheHitRate    float64 `json:"cacheHitRate"`
	Bytes           int64   `json:"bytes"`
	CachedBytes     int64   `json:"cachedBytes"`
	CachedBytesRate float64 `json:"cachedBytesRate"`
	PageViews       int64   `json:"pageViews"`
	Uniques         int64   `json:"uniques"`
	Threats         int64   `json:"threats"`
	Status2xx       int64   `json:"status2xx"`
	Status3xx       int64   `json:"status3xx"`
	Status4xx       int64   `json:"status4xx"`
	Status5xx       int64   `json:"status5xx"`
	Rate4xx         float64 `json:"rate4xx"`
	Rate5xx         float64 `json:"rate5xx"`
}

// CFSummary bundles Cloudflare Free analytics for one site over Days.
type CFSummary struct {
	SiteID    int64                 `json:"siteId"`
	ZoneID    string                `json:"zoneId"`
	ZoneName  string                `json:"zoneName"`
	Days      int                   `json:"days"`
	From      string                `json:"from"`
	To        string                `json:"to"`
	Current   CFTotals              `json:"current"`
	Previous  CFTotals              `json:"previous"`
	Daily     []store.CFDailyRow    `json:"daily"`
	PrevDaily []store.CFDailyRow    `json:"prevDaily"`
	Countries []store.CFCountryStat `json:"countries"`
}

func cfKeyName(token string) string {
	sum := sha256.Sum256([]byte(token))
	tail := token
	if len(tail) > 4 {
		tail = tail[len(tail)-4:]
	}
	return "cf-" + tail + "-" + hex.EncodeToString(sum[:])[:6]
}

// AddCFKey validates a Cloudflare API token by listing zones, stores it in keychain, and records the connection.
func (e *EdgeService) AddCFKey(ctx context.Context, token string) (store.Connection, error) {
	token = strings.TrimSpace(token)
	if len(token) < 16 || strings.ContainsAny(token, " \t\r\n") {
		return store.Connection{}, fmt.Errorf("这不像是有效的 Cloudflare API Token")
	}
	if _, err := e.Cloudflare.Zones(ctx, token); err != nil {
		return store.Connection{}, err
	}
	name := cfKeyName(token)
	if err := e.Secrets.Set(cfKeyPrefix+name, token); err != nil {
		return store.Connection{}, err
	}
	now := time.Now().Unix()
	if err := e.Store.UpsertConnection(ctx, "cf", name, now); err != nil {
		return store.Connection{}, err
	}
	return store.Connection{Kind: "cf", Account: name, CreatedAt: now}, nil
}

// CFKeys lists saved Cloudflare API token connections.
func (e *EdgeService) CFKeys(ctx context.Context) ([]store.Connection, error) {
	return e.Store.Connections(ctx, "cf")
}

// RemoveCFKey deletes a saved Cloudflare connection and its keychain token.
func (e *EdgeService) RemoveCFKey(ctx context.Context, account string) error {
	if err := e.Store.DeleteConnection(ctx, "cf", account); err != nil {
		return err
	}
	return e.Secrets.Delete(cfKeyPrefix + account)
}

// CFZones lists Cloudflare zones accessible by a saved connection.
func (e *EdgeService) CFZones(ctx context.Context, account string) ([]cloudflare.Zone, error) {
	tok, err := e.Secrets.Get(cfKeyPrefix + account)
	if err != nil {
		return nil, err
	}
	return e.Cloudflare.Zones(ctx, tok)
}

// BindCloudflare binds (or unbinds when zoneID == "") a Cloudflare zone to a site.
func (e *EdgeService) BindCloudflare(ctx context.Context, siteID int64, account, zoneID, zoneName string) error {
	if err := e.Store.BindCloudflare(ctx, siteID, account, zoneID, zoneName); err != nil {
		return err
	}
	if zoneID != "" {
		_, _ = e.SyncCloudflare(ctx, siteID, 28)
	}
	return nil
}

// PSISummary returns the latest PageSpeed Insights + CrUX reports saved locally for siteID.
func (e *EdgeService) PSISummary(ctx context.Context, siteID int64, strategy string) (PSISummary, error) {
	if strategy != "desktop" {
		strategy = "mobile"
	}
	reports, err := e.Store.LatestPSIReports(ctx, siteID, strategy)
	if err != nil {
		return PSISummary{}, err
	}
	if reports == nil {
		reports = []store.PSIReport{}
	}
	return PSISummary{
		SiteID:   siteID,
		Strategy: strategy,
		Reports:  reports,
	}, nil
}

// RunPSI runs Google PageSpeed Insights + CrUX checks for siteID.
// When urls is empty, it checks the homepage plus up to 4 top GA4/GSC landing pages.
func (e *EdgeService) RunPSI(ctx context.Context, siteID int64, strategy string, urls []string) (PSISummary, error) {
	if strategy != "desktop" {
		strategy = "mobile"
	}
	site, err := e.Store.Site(ctx, siteID)
	if err != nil {
		return PSISummary{}, err
	}
	targets := e.pickPSITargets(ctx, site, urls)
	now := time.Now().Unix()
	for _, target := range targets {
		var rep store.PSIReport
		var runErr error
		fetchedAt := now
		if e.Cloud != nil {
			var raw json.RawMessage
			raw, _, fetchedAt, runErr = e.Cloud.PSI(ctx, target, strategy)
			if runErr == nil {
				rep, runErr = pagespeed.Parse(raw, target, strategy)
			}
		} else {
			runErr = cloud.ErrSignedOut
		}
		if errors.Is(runErr, cloud.ErrSignedOut) {
			rep, runErr = e.PSI.Run(ctx, target, strategy)
			if errors.Is(runErr, pagespeed.ErrQuota) {
				runErr = errors.New("请登录 SiteMoment 账号后通过中转检测 PageSpeed")
			}
		}
		if fetchedAt == 0 {
			fetchedAt = now
		}
		rep.SiteID = siteID
		rep.URL = target
		rep.Strategy = strategy
		rep.CheckedAt = fetchedAt
		if runErr != nil {
			rep.Error = runErr.Error()
		}
		if _, err := e.Store.InsertPSIReport(ctx, rep); err != nil {
			return PSISummary{}, err
		}
	}
	return e.PSISummary(ctx, siteID, strategy)
}

func (e *EdgeService) pickPSITargets(ctx context.Context, site store.Site, explicit []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if strings.HasPrefix(u, "/") {
			u = "https://" + site.Host + u
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return
		}
		if seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	if len(explicit) > 0 {
		for _, u := range explicit {
			add(u)
		}
		if len(out) > 6 {
			out = out[:6]
		}
		return out
	}
	add("https://" + site.Host + "/")
	// Prefer top GA4 landing pages if available.
	if latest, err := e.Store.LatestDay(ctx, site.ID, "ga", "date"); err == nil && latest != "" {
		if w, err := dayWindow(latest, 28); err == nil {
			if landings, err := e.Store.GATraffic(ctx, site.ID, "landing", w.From, w.To, w.PrevFrom, w.PrevTo); err == nil {
				for _, l := range landings {
					if len(out) >= 5 {
						break
					}
					if l.Key != "" && l.Key != "(not set)" {
						add(l.Key)
					}
				}
			}
		}
	}
	// Top GSC pages as fallback / supplement.
	if len(out) < 5 {
		if w, err := gscWindow(ctx, e.Store, site.ID, 28); err == nil && w.HasData() {
			if pages, err := e.Store.TopPages(ctx, site.ID, w.From, w.To, w.PrevFrom, w.PrevTo, 5); err == nil {
				for _, p := range pages {
					if len(out) >= 5 {
						break
					}
					add(p.Page)
				}
			}
		}
	}
	return out
}

// SyncCloudflare fetches recent Cloudflare Free daily analytics (up to 60 days) and stores them locally.
func (e *EdgeService) SyncCloudflare(ctx context.Context, siteID int64, days int) (CFSummary, error) {
	site, err := e.Store.Site(ctx, siteID)
	if err != nil {
		return CFSummary{}, err
	}
	if site.CFZoneID == "" || site.CFAccount == "" {
		return e.CFSummary(ctx, siteID, days)
	}
	tok, err := e.Secrets.Get(cfKeyPrefix + site.CFAccount)
	if err != nil {
		return CFSummary{}, fmt.Errorf("未找到 Cloudflare Token (%s): %w", site.CFAccount, err)
	}
	fetchDays := normDays(days) * 2
	if fetchDays < 60 {
		fetchDays = 60
	}
	if fetchDays > 90 {
		fetchDays = 90
	}
	until := time.Now().UTC().Format("2006-01-02")
	since := time.Now().UTC().AddDate(0, 0, -fetchDays).Format("2006-01-02")
	rows, err := e.Cloudflare.DailyAnalytics(ctx, tok, site.CFZoneID, since, until)
	if err != nil {
		return CFSummary{}, err
	}
	if err := e.Store.UpsertCFDaily(ctx, siteID, rows); err != nil {
		return CFSummary{}, err
	}
	return e.CFSummary(ctx, siteID, days)
}

func sumCF(rows []store.CFDailyRow) CFTotals {
	var t CFTotals
	for _, r := range rows {
		t.Requests += r.Requests
		t.CachedRequests += r.CachedRequests
		t.Bytes += r.Bytes
		t.CachedBytes += r.CachedBytes
		t.PageViews += r.PageViews
		t.Uniques += r.Uniques
		t.Threats += r.Threats
		t.Status2xx += r.Status2xx
		t.Status3xx += r.Status3xx
		t.Status4xx += r.Status4xx
		t.Status5xx += r.Status5xx
	}
	if t.Requests > 0 {
		t.CacheHitRate = float64(t.CachedRequests) / float64(t.Requests)
		t.Rate4xx = float64(t.Status4xx) / float64(t.Requests)
		t.Rate5xx = float64(t.Status5xx) / float64(t.Requests)
	}
	if t.Bytes > 0 {
		t.CachedBytesRate = float64(t.CachedBytes) / float64(t.Bytes)
	}
	return t
}

// CFSummary reads locally stored Cloudflare Free analytics for siteID over Days.
func (e *EdgeService) CFSummary(ctx context.Context, siteID int64, days int) (CFSummary, error) {
	days = normDays(days)
	site, err := e.Store.Site(ctx, siteID)
	if err != nil {
		return CFSummary{}, err
	}
	out := CFSummary{
		SiteID:    siteID,
		ZoneID:    site.CFZoneID,
		ZoneName:  site.CFZoneName,
		Days:      days,
		Daily:     []store.CFDailyRow{},
		PrevDaily: []store.CFDailyRow{},
		Countries: []store.CFCountryStat{},
	}
	if site.CFZoneID == "" {
		return out, nil
	}
	latest, err := e.Store.LatestCFDay(ctx, siteID)
	if err != nil || latest == "" {
		return out, err
	}
	w, err := dayWindow(latest, days)
	if err != nil {
		return out, nil
	}
	out.From, out.To = w.From, w.To
	curRows, err := e.Store.CFDailyRange(ctx, siteID, w.From, w.To)
	if err != nil {
		return CFSummary{}, err
	}
	prevRows, err := e.Store.CFDailyRange(ctx, siteID, w.PrevFrom, w.PrevTo)
	if err != nil {
		return CFSummary{}, err
	}
	out.Daily = curRows
	out.PrevDaily = prevRows
	out.Current = sumCF(curRows)
	out.Previous = sumCF(prevRows)

	byCountry := map[string]*store.CFCountryStat{}
	for _, r := range curRows {
		for _, c := range r.Countries {
			acc := byCountry[c.Country]
			if acc == nil {
				acc = &store.CFCountryStat{Country: c.Country}
				byCountry[c.Country] = acc
			}
			acc.Requests += c.Requests
			acc.Threats += c.Threats
		}
	}
	countries := make([]store.CFCountryStat, 0, len(byCountry))
	for _, c := range byCountry {
		countries = append(countries, *c)
	}
	sort.Slice(countries, func(i, j int) bool { return countries[i].Requests > countries[j].Requests })
	if len(countries) > 10 {
		countries = countries[:10]
	}
	out.Countries = countries
	return out, nil
}
