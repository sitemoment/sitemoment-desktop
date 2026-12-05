// SPDX-License-Identifier: AGPL-3.0-or-later
package devbridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/health"
	"github.com/sitemoment/sitemoment-desktop/internal/redact"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

type Item struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	Priority   string         `json:"priority"`
	Title      string         `json:"title"`
	Where      map[string]any `json:"where"`
	Evidence   any            `json:"evidence"`
	Suggestion string         `json:"suggestion"`
	Verify     map[string]any `json:"verify"`
	Status     string         `json:"status"`
	score      float64
}

func stableID(prefix, key string) string {
	h := sha256.Sum256([]byte(key))
	return prefix + ":" + hex.EncodeToString(h[:12])
}
func verifyURL(s store.Site, raw string) map[string]any {
	return map[string]any{"tool": "sm_check_url", "args": map[string]any{"site": s.Host, "url": raw}}
}
func (b *Bridge) healthItems(ctx context.Context, s store.Site) ([]Item, error) {
	out := []Item{}
	cr, e := b.Store.LatestCrawl(ctx, s.ID)
	if e == store.ErrNotFound {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	issues, e := b.Store.CrawlIssues(ctx, cr.ID)
	if e != nil {
		return nil, e
	}
	for _, is := range issues {
		title, advice := health.Text(is.Code, is.Title, is.Detail)
		urls := is.URLs
		if len(urls) == 0 {
			urls = []string{"https://" + s.Host + "/"}
		}
		for _, raw := range urls {
			identity, target := issueTarget(s, is.Code, raw)
			kind := "seo"
			if is.Code == "cannibalization" || is.Code == health.CodeNotIndexed {
				kind = "search"
			}
			out = append(out, Item{ID: stableID("health:"+is.Code, s.Host+"\x00"+identity), Kind: kind, Priority: strings.ToUpper(is.Severity), Title: title, Where: map[string]any{"url": target}, Evidence: map[string]any{"detail": is.Detail, "urlEvidence": raw, "crawlId": cr.ID, "checkedAt": cr.FinishedAt}, Suggestion: advice, Verify: verifyURL(s, target), Status: "open"})
		}
	}
	return out, nil
}
func (b *Bridge) queue(ctx context.Context, s store.Site) ([]Item, []string, error) {
	out, e := b.healthItems(ctx, s)
	if e != nil {
		return nil, nil, e
	}
	notes := []string{}
	p, e := b.Store.MXDPProduct(ctx, s.ID)
	if e != nil && e != store.ErrNotFound {
		return nil, nil, e
	}
	latest, e := b.Store.MXDPLatestDay(ctx, s.ID)
	if e != nil {
		return nil, nil, e
	}
	if latest != "" {
		to, e := time.Parse(store.DayLayout, latest)
		if e != nil {
			return nil, nil, e
		}
		from := to.AddDate(0, 0, -27).Format(store.DayLayout)
		if p.CurrentRelease != "" {
			loc := time.UTC
			if l, e := time.LoadLocation(p.Timezone); e == nil {
				loc = l
			}
			since, _ := time.ParseInLocation(store.DayLayout, from, loc)
			errors, e := b.Store.MXDPErrors(ctx, store.MXDPErrorQuery{SiteID: s.ID, Release: p.CurrentRelease, From: from, To: latest, Since: since.Unix(), Limit: 500})
			if e != nil {
				return nil, nil, e
			}
			for _, er := range errors {
				file := repoFile(p.SourceRoot, er.File)
				location := file
				if er.Line > 0 && file != "" {
					location += fmt.Sprintf(":%d", er.Line)
				}
				out = append(out, Item{ID: "error:" + er.ID, Kind: "error", Priority: "P1", Title: fmt.Sprintf("%s（当前版本 %s，28 天 %d 次）", redact.Text(er.Message, 300), p.CurrentRelease, er.Recent), Where: map[string]any{"file": file, "line": er.Line, "location": location, "route": redact.Text(er.Route, 200)}, Evidence: map[string]any{"recent": er.Recent, "lastSeen": er.LastSeen, "release": p.CurrentRelease, "from": from, "to": latest}, Suggestion: "按文件位置和调用栈复现错误，增加回归测试后修复。", Verify: map[string]any{"how": "补能复现的测试；上线后用 sm_fix_queue 查看新版本是否仍发生"}, Status: "open", score: float64(er.Recent)})
			}
		}
		routes, e := b.Store.MXDPRoutes(ctx, s.ID, from, latest, store.RouteBy5xx, 500)
		if e != nil {
			return nil, nil, e
		}
		for _, r := range routes {
			if r.Status5xx == 0 && r.P95Ms < 1500 {
				continue
			}
			out = append(out, Item{ID: stableID("performance", s.Host+"\x00"+r.Route), Kind: "performance", Priority: "P1", Title: fmt.Sprintf("%s：5xx %.2f%%，p95 %d ms", redact.Text(r.Route, 200), r.Rate5xx*100, r.P95Ms), Where: map[string]any{"route": redact.Text(r.Route, 200)}, Evidence: map[string]any{"requests": r.Total, "status5xx": r.Status5xx, "rate5xx": r.Rate5xx, "p95Ms": r.P95Ms, "from": from, "to": latest}, Suggestion: "检查接口错误和慢查询，补回归测试。", Verify: map[string]any{"how": "上线后比较接口 5xx 比例和 p95；多天 p95 是按请求数加权的日 p95"}, Status: "open", score: r.Rate5xx*1e6 + float64(r.P95Ms)})
		}
		ai, e := b.Store.MXDPAIRoutes(ctx, s.ID, from, latest)
		if e != nil {
			return nil, nil, e
		}
		for _, r := range ai {
			if r.Failures == 0 {
				continue
			}
			out = append(out, Item{ID: stableID("ai", s.Host+"\x00"+r.Kind+"\x00"+r.Model+"\x00"+r.Credential+"\x00"+r.UpstreamModel), Kind: "ai", Priority: "P1", Title: fmt.Sprintf("%s / %s：失败 %.2f%%", redact.Text(r.Kind, 100), redact.Text(r.Model, 100), r.FailureRate*100), Where: map[string]any{"model": r.Model, "kind": r.Kind}, Evidence: map[string]any{"calls": r.Calls, "failures": r.Failures, "failureRate": r.FailureRate, "p95Ms": r.P95Ms, "from": from, "to": latest}, Suggestion: "检查上游错误处理、超时和重试策略，不暴露模型凭据。", Verify: map[string]any{"how": "补失败路径测试；上线后比较 AI 调用失败率"}, Status: "open", score: r.FailureRate * 1e6})
		}
	}
	pairs, note, e := b.pairs(ctx, s)
	if e != nil {
		return nil, nil, e
	}
	if note != "" {
		notes = append(notes, note)
	}
	opportunities, e := b.striking(ctx, s, pairs)
	if e != nil {
		return nil, nil, e
	}
	out = append(out, opportunities...)

	extra, e := b.searchFindings(ctx, s, out)
	if e != nil {
		return nil, nil, e
	}
	out = append(out, extra...)

	// PageSpeed / CrUX mobile bottlenecks
	if psiReps, pe := b.Store.LatestPSIReports(ctx, s.ID, "mobile"); pe == nil {
		for _, r := range psiReps {
			if r.Error != "" {
				continue
			}
			lcp := r.CrUXLCPMs
			if lcp <= 0 {
				lcp = r.LCPMs
			}
			if lcp <= 2500 && (r.PerfScore == 0 || r.PerfScore >= 65) {
				continue
			}
			prio := "P2"
			if lcp > 4000 || (r.PerfScore > 0 && r.PerfScore < 45) {
				prio = "P1"
			}
			topOpp := ""
			if len(r.Opportunities) > 0 {
				topOpp = fmt.Sprintf("最大优化项：%s（约省 %.0fms）", r.Opportunities[0].Title, r.Opportunities[0].SavingsMs)
			}
			out = append(out, Item{
				ID:         stableID("psi", s.Host+"\x00"+r.URL),
				Kind:       "performance",
				Priority:   prio,
				Title:      fmt.Sprintf("移动端首屏偏慢：LCP %.2fs（性能分 %d）", lcp/1000, r.PerfScore),
				Where:      map[string]any{"url": r.URL},
				Evidence:   map[string]any{"perfScore": r.PerfScore, "seoScore": r.SEOScore, "lcpMs": lcp, "inpMs": r.INPMs, "cls": r.CLS, "ttfbMs": r.TTFBMs, "cruxCategory": r.CrUXCategory, "opportunities": r.Opportunities},
				Suggestion: strings.TrimSpace("优化首屏关键渲染路径、预加载 LCP 图片、拆分阻塞 JS 并检查服务端 TTFB。" + topOpp),
				Verify:     map[string]any{"tool": "sm_page_speed", "args": map[string]any{"site": s.Host, "url": r.URL, "strategy": "mobile"}},
				Status:     "open",
				score:      lcp + float64(100-r.PerfScore)*30,
			})
		}
	}

	// Cloudflare Free edge 5xx / 4xx / low cache hit rate
	if s.CFZoneID != "" {
		if cfLatest, ce := b.Store.LatestCFDay(ctx, s.ID); ce == nil && cfLatest != "" {
			if t, pe := time.Parse(store.DayLayout, cfLatest); pe == nil {
				cfFrom := t.AddDate(0, 0, -6).Format(store.DayLayout)
				if rows, re := b.Store.CFDailyRange(ctx, s.ID, cfFrom, cfLatest); re == nil && len(rows) > 0 {
					var reqs, cached, s4xx, s5xx, threats int64
					for _, r := range rows {
						reqs += r.Requests
						cached += r.CachedRequests
						s4xx += r.Status4xx
						s5xx += r.Status5xx
						threats += r.Threats
					}
					if reqs > 0 {
						r5 := float64(s5xx) / float64(reqs)
						r4 := float64(s4xx) / float64(reqs)
						hit := float64(cached) / float64(reqs)
						if s5xx >= 20 && r5 >= 0.01 {
							out = append(out, Item{
								ID:         stableID("cf:5xx", s.Host),
								Kind:       "edge",
								Priority:   "P0",
								Title:      fmt.Sprintf("Cloudflare 近 7 天 5xx 偏高：%d 次（%.2f%%）", s5xx, r5*100),
								Where:      map[string]any{"zone": s.CFZoneName, "host": s.Host},
								Evidence:   map[string]any{"from": cfFrom, "to": cfLatest, "requests": reqs, "status5xx": s5xx, "rate5xx": r5},
								Suggestion: "排查源站 5xx 故障、超时或上游网关错误，结合产品错误日志定位根因。",
								Verify:     map[string]any{"how": "修复上线后重新同步 Cloudflare，确认 5xx 占比降到 0.5% 以下"},
								Status:     "open",
								score:      r5*1e7 + float64(s5xx),
							})
						}
						if s4xx >= 500 && r4 >= 0.05 {
							out = append(out, Item{
								ID:         stableID("cf:4xx", s.Host),
								Kind:       "edge",
								Priority:   "P1",
								Title:      fmt.Sprintf("Cloudflare 近 7 天 4xx 异常偏高：%d 次（%.1f%%）", s4xx, r4*100),
								Where:      map[string]any{"zone": s.CFZoneName, "host": s.Host},
								Evidence:   map[string]any{"from": cfFrom, "to": cfLatest, "requests": reqs, "status4xx": s4xx, "rate4xx": r4, "threats": threats},
								Suggestion: "检查站内死链、旧静态资源路径或缺失的 favicon/manifest/API 路由，为有效旧路径补 301 重定向。",
								Verify:     map[string]any{"how": "上线后重新同步 Cloudflare，观察 4xx 占比回落到 3% 以下"},
								Status:     "open",
								score:      r4*1e5 + float64(s4xx)/10,
							})
						}
						if reqs >= 500 && hit < 0.35 {
							out = append(out, Item{
								ID:         stableID("cf:cache", s.Host),
								Kind:       "edge",
								Priority:   "P2",
								Title:      fmt.Sprintf("Cloudflare 缓存命中率偏低：%.1f%%（近 7 天）", hit*100),
								Where:      map[string]any{"zone": s.CFZoneName, "host": s.Host},
								Evidence:   map[string]any{"from": cfFrom, "to": cfLatest, "requests": reqs, "cachedRequests": cached, "cacheHitRate": hit},
								Suggestion: "为公开页面与静态资源补齐 Cache-Control / CDN-Cache-Control 响应头或配置 Cloudflare Cache Rules。",
								Verify:     map[string]any{"how": "上线后对比 Cloudflare 缓存命中率与 PageSpeed TTFB"},
								Status:     "open",
								score:      (1 - hit) * 5000,
							})
						}
					}
				}
			}
		}
	}

	// GA4 low-dwell / high-bounce landing pages
	if gaLatest, ge := b.Store.LatestDay(ctx, s.ID, "ga", "date"); ge == nil && gaLatest != "" {
		if t, pe := time.Parse(store.DayLayout, gaLatest); pe == nil {
			gaFrom := t.AddDate(0, 0, -27).Format(store.DayLayout)
			gaPrevTo := t.AddDate(0, 0, -28)
			gaPrevFrom := gaPrevTo.AddDate(0, 0, -27).Format(store.DayLayout)
			if lowDwell, le := b.Store.LowDwellLandings(ctx, s.ID, gaFrom, gaLatest, gaPrevFrom, gaPrevTo.Format(store.DayLayout), 5); le == nil {
				for _, l := range lowDwell {
					u := "https://" + s.Host + l.Path
					if !strings.HasPrefix(l.Path, "/") {
						u = "https://" + s.Host + "/" + l.Path
					}
					prio := "P2"
					if l.Sessions >= 50 && (l.BounceRate >= 0.70 || (l.AvgEngagementSeconds > 0 && l.AvgEngagementSeconds < 15)) {
						prio = "P1"
					}
					out = append(out, Item{
						ID:         stableID("retention:dwell", s.Host+"\x00"+l.Path),
						Kind:       "retention",
						Priority:   prio,
						Title:      fmt.Sprintf("着陆页留存偏弱：%s（%.0f 会话，停留 %.0fs，跳出 %.1f%%）", l.Path, l.Sessions, l.AvgEngagementSeconds, l.BounceRate*100),
						Where:      map[string]any{"url": u, "path": l.Path},
						Evidence:   map[string]any{"from": gaFrom, "to": gaLatest, "sessions": l.Sessions, "avgEngagementSeconds": l.AvgEngagementSeconds, "engagementRate": l.EngagementRate, "bounceRate": l.BounceRate},
						Suggestion: "检查该页首屏价值传达、互动钩子、H2 分段可读性与搜索意图匹配度，避免文字墙和慢加载劝退。",
						Verify:     verifyURL(s, u),
						Status:     "open",
						score:      l.Sessions * l.BounceRate * 20,
					})
				}
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		a, c := out[i], out[j]
		if a.Priority != c.Priority {
			return a.Priority < c.Priority
		}
		if a.Kind != c.Kind {
			return kindOrder(a.Kind) < kindOrder(c.Kind)
		}
		if a.score != c.score {
			return a.score > c.score
		}
		return a.ID < c.ID
	})
	return out, notes, nil
}
func kindOrder(k string) int {
	switch k {
	case "seo":
		return 0
	case "error":
		return 1
	case "edge":
		return 2
	case "performance":
		return 3
	case "retention":
		return 4
	case "ai":
		return 5
	}
	return 6
}
func repoFile(root, file string) string {
	if file == "" {
		return ""
	}
	file = path.Clean(strings.ReplaceAll(file, "\\", "/"))
	root = path.Clean(strings.ReplaceAll(root, "\\", "/"))
	unsafe := func(v string) bool {
		return strings.HasPrefix(v, "/") || strings.Contains(v, ":") || v == ".." || strings.HasPrefix(v, "../")
	}
	if unsafe(file) || unsafe(root) {
		return ""
	}
	if root == "." {
		return file
	}
	if strings.HasPrefix(file, root+"/") {
		return file
	}
	return path.Join(root, file)
}

var issueURL = regexp.MustCompile(`https?://[^\s、：（）]+`)

// Evidence may include a changing status, coverage or redirect suggestion.
// Identity uses the original URL (or the competing phrase), not that evidence.
func issueTarget(s store.Site, code, raw string) (identity, target string) {
	target = issueURL.FindString(raw)
	if target == "" {
		target = "https://" + s.Host + "/"
	}
	identity = target
	if code == "cannibalization" || code == "duplicate_title" || code == "duplicate_h1" || code == "overlapping_posts" {
		if phrase, _, ok := strings.Cut(raw, "："); ok && !strings.HasPrefix(raw, "http") {
			identity = phrase
		}
	}
	return identity, target
}
