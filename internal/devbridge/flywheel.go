// SPDX-License-Identifier: AGPL-3.0-or-later
package devbridge

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

type matrixItem struct {
	Host     string `json:"host"`
	RepoPath string `json:"repoPath"`
	Item
}

func (b *Bridge) matrixQueue(ctx context.Context, cfg Settings, a map[string]any) (any, error) {
	sites, e := b.Store.Sites(ctx)
	if e != nil {
		return nil, e
	}
	kinds := map[string]bool{}
	if ks, ok := a["kinds"].([]any); ok {
		for _, k := range ks {
			if v, ok := k.(string); ok {
				kinds[v] = true
			}
		}
	}
	if ks, ok := a["kinds"].([]string); ok {
		for _, k := range ks {
			kinds[k] = true
		}
	}
	all := []matrixItem{}
	authorized := 0
	for _, s := range sites {
		if !cfg.allows(s.ID) {
			continue
		}
		authorized++
		rows, _, err := b.queue(ctx, s)
		if err != nil {
			continue
		}
		added := 0
		for _, r := range rows {
			if len(kinds) > 0 && !kinds[r.Kind] {
				continue
			}
			all = append(all, matrixItem{Host: s.Host, RepoPath: s.RepoPath, Item: r})
			added++
			if added >= 8 {
				break
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, c := all[i], all[j]
		if a.Priority != c.Priority {
			return a.Priority < c.Priority
		}
		if a.Kind != c.Kind {
			return kindOrder(a.Kind) < kindOrder(c.Kind)
		}
		if a.score != c.score {
			return a.score > c.score
		}
		if a.Host != c.Host {
			return a.Host < c.Host
		}
		return a.ID < c.ID
	})
	total := len(all)
	all = all[:min(total, limit(a))]
	return map[string]any{
		"generatedAt":     time.Now().UTC().Format(time.RFC3339),
		"authorizedSites": authorized,
		"total":           total,
		"items":           all,
		"note":            "跨矩阵优先优化队列：优先选 P0/P1 且已关联 repoPath 的站点，进入仓库后调用 sm_full_brief 和 sm_item 执行修复。",
	}, nil
}

func (b *Bridge) fullBrief(ctx context.Context, s store.Site, a map[string]any) (any, error) {
	days := 28
	if v, ok := a["days"].(float64); ok && (v == 7 || v == 28 || v == 90) {
		days = int(v)
	}
	out := map[string]any{
		"site":     s.Host,
		"repoPath": s.RepoPath,
		"days":     days,
	}

	// 1. GSC acquisition
	if latest, err := b.Store.LatestDay(ctx, s.ID, "gsc", "date"); err == nil && latest != "" {
		if t, pe := time.Parse(store.DayLayout, latest); pe == nil {
			from := t.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
			pt := t.AddDate(0, 0, -days)
			pf := pt.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
			curDaily, _ := b.Store.GSCDaily(ctx, s.ID, from, latest)
			prevDaily, _ := b.Store.GSCDaily(ctx, s.ID, pf, pt.Format(store.DayLayout))
			sumG := func(pts []store.DayPoint) (clicks, imps, ctr float64) {
				for _, p := range pts {
					clicks += p.Clicks
					imps += p.Impressions
				}
				if imps > 0 {
					ctr = clicks / imps
				}
				return
			}
			cClicks, cImps, cCTR := sumG(curDaily)
			pClicks, pImps, _ := sumG(prevDaily)
			out["acquisition"] = map[string]any{
				"from": from, "to": latest,
				"clicks": cClicks, "prevClicks": pClicks,
				"impressions": cImps, "prevImpressions": pImps,
				"ctrPct": math.Round(cCTR*10000) / 100,
			}
		}
	}

	// 2. GA4 retention & low-dwell landings
	if latest, err := b.Store.LatestDay(ctx, s.ID, "ga", "date"); err == nil && latest != "" {
		if t, pe := time.Parse(store.DayLayout, latest); pe == nil {
			from := t.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
			pt := t.AddDate(0, 0, -days)
			pf := pt.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
			cur, _ := b.Store.GATotals(ctx, s.ID, from, latest)
			avgDwell, engRate, bounceRate := 0.0, 0.0, 0.0
			if cur.Sessions > 0 {
				avgDwell = cur.EngagementSeconds / cur.Sessions
				engRate = cur.EngagedSessions / cur.Sessions
				bounceRate = math.Max(0, math.Min(1, 1-engRate))
			}
			lowDwell, _ := b.Store.LowDwellLandings(ctx, s.ID, from, latest, pf, pt.Format(store.DayLayout), 5)
			out["retention"] = map[string]any{
				"from": from, "to": latest,
				"sessions": cur.Sessions, "avgEngagementSeconds": math.Round(avgDwell*10) / 10,
				"engagementRatePct": math.Round(engRate*1000) / 10, "bounceRatePct": math.Round(bounceRate*1000) / 10,
				"lowDwellLandings": lowDwell,
			}
		}
	}

	// 3. PageSpeed Insights / CrUX (mobile)
	if reps, err := b.Store.LatestPSIReports(ctx, s.ID, "mobile"); err == nil && len(reps) > 0 {
		out["performance"] = reps
	}

	// 4. Cloudflare Free edge analytics
	if s.CFZoneID != "" {
		if latest, err := b.Store.LatestCFDay(ctx, s.ID); err == nil && latest != "" {
			if t, pe := time.Parse(store.DayLayout, latest); pe == nil {
				from := t.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
				if rows, re := b.Store.CFDailyRange(ctx, s.ID, from, latest); re == nil && len(rows) > 0 {
					var reqs, cached, uniques, threats, s4xx, s5xx int64
					for _, r := range rows {
						reqs += r.Requests
						cached += r.CachedRequests
						uniques += r.Uniques
						threats += r.Threats
						s4xx += r.Status4xx
						s5xx += r.Status5xx
					}
					hitPct, r4xx, r5xx := 0.0, 0.0, 0.0
					if reqs > 0 {
						hitPct = math.Round(float64(cached)/float64(reqs)*1000) / 10
						r4xx = math.Round(float64(s4xx)/float64(reqs)*10000) / 100
						r5xx = math.Round(float64(s5xx)/float64(reqs)*100000) / 1000
					}
					out["edge"] = map[string]any{
						"zone": s.CFZoneName, "from": from, "to": latest,
						"requests": reqs, "cacheHitPct": hitPct, "uniques": uniques,
						"status4xx": s4xx, "rate4xxPct": r4xx,
						"status5xx": s5xx, "rate5xxPct": r5xx, "threats": threats,
					}
				}
			}
		}
	}

	// 5. Health score
	if crawl, err := b.Store.LatestCrawl(ctx, s.ID); err == nil && crawl.ID > 0 {
		out["health"] = map[string]any{"score": crawl.Score, "p0": crawl.P0, "p1": crawl.P1, "p2": crawl.P2, "pages": crawl.Pages}
	}

	return out, nil
}
