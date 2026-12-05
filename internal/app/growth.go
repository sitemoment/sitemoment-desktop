// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// GrowthAction is a prioritized, ready-to-execute growth recommendation for one site.
type GrowthAction struct {
	SiteID      int64   `json:"siteId"`
	Host        string  `json:"host"`
	Kind        string  `json:"kind"`     // "decay" | "low_ctr" | "striking" | "low_dwell" | "health"
	Priority    string  `json:"priority"` // "high" | "medium"
	Title       string  `json:"title"`
	Detail      string  `json:"detail"`
	Target      string  `json:"target"`
	ImpactScore float64 `json:"impactScore"`
	EstGain     float64 `json:"estGain"`
	Page        string  `json:"page"` // target UI page: "search" | "traffic" | "keywords" | "health"
	AgentPrompt string  `json:"agentPrompt"`
}

// SiteGrowth bundles all local growth diagnostics for one site over Days.
type SiteGrowth struct {
	SiteID           int64                   `json:"siteId"`
	Host             string                  `json:"host"`
	Days             int                     `json:"days"`
	GSCWindow        ProductWindow           `json:"gscWindow"`
	GAWindow         ProductWindow           `json:"gaWindow"`
	Striking         []store.GrowthQueryItem `json:"striking"`
	LowCTRQueries    []store.GrowthQueryItem `json:"lowCtrQueries"`
	LowCTRPages      []store.GrowthPageItem  `json:"lowCtrPages"`
	DecliningQueries []store.GrowthQueryItem `json:"decliningQueries"`
	DecliningPages   []store.GrowthPageItem  `json:"decliningPages"`
	LowDwellLandings []store.LowDwellItem    `json:"lowDwellLandings"`
	Actions          []GrowthAction          `json:"actions"`
}

// GrowthService computes local SEO and dwell-time growth opportunities without paid API calls.
type GrowthService struct{ Store *store.Store }

// Site computes growth diagnostics and prioritized actions for one site.
func (g *GrowthService) Site(ctx context.Context, siteID int64, days int) (SiteGrowth, error) {
	days = normDays(days)
	site, err := g.Store.Site(ctx, siteID)
	if err != nil {
		return SiteGrowth{}, err
	}
	out := SiteGrowth{
		SiteID:           site.ID,
		Host:             site.Host,
		Days:             days,
		GSCWindow:        ProductWindow{Days: days},
		GAWindow:         ProductWindow{Days: days},
		Striking:         []store.GrowthQueryItem{},
		LowCTRQueries:    []store.GrowthQueryItem{},
		LowCTRPages:      []store.GrowthPageItem{},
		DecliningQueries: []store.GrowthQueryItem{},
		DecliningPages:   []store.GrowthPageItem{},
		LowDwellLandings: []store.LowDwellItem{},
		Actions:          []GrowthAction{},
	}

	if site.GSCProperty != "" {
		if w, err := gscWindow(ctx, g.Store, site.ID, days); err == nil && w.HasData() {
			out.GSCWindow = w
			if v, err := g.Store.StrikingQueries(ctx, site.ID, w.From, w.To, w.PrevFrom, w.PrevTo, 25); err == nil && v != nil {
				out.Striking = v
			}
			if v, err := g.Store.LowCTRQueries(ctx, site.ID, w.From, w.To, w.PrevFrom, w.PrevTo, 25); err == nil && v != nil {
				out.LowCTRQueries = v
			}
			if v, err := g.Store.LowCTRPages(ctx, site.ID, w.From, w.To, w.PrevFrom, w.PrevTo, 20); err == nil && v != nil {
				out.LowCTRPages = v
			}
			if v, err := g.Store.DecliningQueries(ctx, site.ID, w.From, w.To, w.PrevFrom, w.PrevTo, 20); err == nil && v != nil {
				out.DecliningQueries = v
			}
			if v, err := g.Store.DecliningPages(ctx, site.ID, w.From, w.To, w.PrevFrom, w.PrevTo, 20); err == nil && v != nil {
				out.DecliningPages = v
			}
		}
	}

	if site.GAProperty != "" {
		if latest, err := g.Store.LatestDay(ctx, site.ID, "ga", "date"); err == nil && latest != "" {
			if w, err := dayWindow(latest, days); err == nil {
				out.GAWindow = w
				if v, err := g.Store.LowDwellLandings(ctx, site.ID, w.From, w.To, w.PrevFrom, w.PrevTo, 20); err == nil && v != nil {
					out.LowDwellLandings = v
				}
			}
		}
	}

	out.Actions = g.buildSiteActions(ctx, site, out)
	return out, nil
}

func (g *GrowthService) buildSiteActions(ctx context.Context, site store.Site, sg SiteGrowth) []GrowthAction {
	actions := []GrowthAction{}

	// 1. P0 Technical Health blockers
	if crawl, err := g.Store.LatestCrawl(ctx, site.ID); err == nil && crawl.ID > 0 && crawl.P0 > 0 {
		actions = append(actions, GrowthAction{
			SiteID:      site.ID,
			Host:        site.Host,
			Kind:        "health",
			Priority:    "high",
			Title:       fmt.Sprintf("修复 %d 类 P0 严重体检故障（健康分 %d）", crawl.P0, crawl.Score),
			Detail:      "存在阻断收录或以前正常现在 404/noindex 的紧急问题，优先止血。",
			Target:      site.Host,
			ImpactScore: float64(120 + crawl.P0*40),
			Page:        "health",
			AgentPrompt: fmt.Sprintf("读取 %s 的最新体检报告，列出所有 P0 级问题，按影响从大到小给出具体修复步骤（含 301 目标或配置改动），并为关键修复创建跟踪任务。", site.Host),
		})
	}

	// 2. Content Decay (pages losing clicks)
	if len(sg.DecliningPages) > 0 {
		top := sg.DecliningPages[0]
		lost := top.PrevClicks - top.Clicks
		prio := "medium"
		if lost >= 15 {
			prio = "high"
		}
		actions = append(actions, GrowthAction{
			SiteID:      site.ID,
			Host:        site.Host,
			Kind:        "decay",
			Priority:    prio,
			Title:       fmt.Sprintf("止血衰退页面：流失 %.0f 次点击", lost),
			Detail:      fmt.Sprintf("%s 本期点击 %.0f（上期 %.0f，当前平均排名 %.1f），共发现 %d 个流量下滑页。", top.Page, top.Clicks, top.PrevClicks, top.Position, len(sg.DecliningPages)),
			Target:      top.Page,
			ImpactScore: lost * 2.2,
			EstGain:     lost,
			Page:        "search",
			AgentPrompt: fmt.Sprintf("页面 %s 在最近 %d 天点击从 %.0f 跌到 %.0f。请结合本机 GSC 查询词变化和抓取该页面内容，诊断排名/点击下滑原因，给出内容更新与标题优化方案，并创建验收任务。", top.Page, sg.Days, top.PrevClicks, top.Clicks),
		})
	}

	// 3. High-Impression Low-CTR Quick Wins (Title/Meta rewrite)
	if len(sg.LowCTRPages) > 0 {
		top := sg.LowCTRPages[0]
		prio := "medium"
		if top.EstGainClicks >= 20 {
			prio = "high"
		}
		curTitle := top.Title
		if curTitle == "" {
			curTitle = "（未抓取标题）"
		}
		actions = append(actions, GrowthAction{
			SiteID:      site.ID,
			Host:        site.Host,
			Kind:        "low_ctr",
			Priority:    prio,
			Title:       fmt.Sprintf("改写低 CTR 页面标题：预计可增 +%.0f 点击", top.EstGainClicks),
			Detail:      fmt.Sprintf("排名 %.1f、曝光 %.0f，但 CTR 仅 %.1f%%（同排位基准 %.1f%%）。当前标题：%s", top.Position, top.Impressions, top.CTR*100, top.ExpectedCTR*100, curTitle),
			Target:      top.Page,
			ImpactScore: top.EstGainClicks * 1.8,
			EstGain:     top.EstGainClicks,
			Page:        "search",
			AgentPrompt: fmt.Sprintf("页面 %s 平均排名 %.1f、展示 %.0f，但 CTR 只有 %.2f%%（低于排位基准 %.1f%%）。请查出该页面的主要 GSC 搜索词并抓取页面现有 title/description，给出 3 组高点击率的 Title + Meta Description 改写方案，并创建 CTR 提升验收任务。", top.Page, top.Position, top.Impressions, top.CTR*100, top.ExpectedCTR*100),
		})
	} else if len(sg.LowCTRQueries) > 0 {
		top := sg.LowCTRQueries[0]
		actions = append(actions, GrowthAction{
			SiteID:      site.ID,
			Host:        site.Host,
			Kind:        "low_ctr",
			Priority:    "medium",
			Title:       fmt.Sprintf("优化高曝光低 CTR 词「%s」（+%.0f 潜在点击）", top.Query, top.EstGainClicks),
			Detail:      fmt.Sprintf("排名 %.1f、曝光 %.0f，CTR 仅 %.1f%%（基准 %.1f%%），共 %d 个低 CTR 查询词。", top.Position, top.Impressions, top.CTR*100, top.ExpectedCTR*100, len(sg.LowCTRQueries)),
			Target:      top.Query,
			ImpactScore: top.EstGainClicks * 1.6,
			EstGain:     top.EstGainClicks,
			Page:        "search",
			AgentPrompt: fmt.Sprintf("查询词「%s」在 %s 上平均排名 %.1f、展示 %.0f，但 CTR 仅 %.2f%%。请定位承接该词的着陆页，分析搜索意图并给出 3 套更能吸引点击的 Title 和 Description。", top.Query, site.Host, top.Position, top.Impressions, top.CTR*100),
		})
	}

	// 4. Striking Distance (Position 8–20 -> Push to Top 5)
	if len(sg.Striking) > 0 {
		var totalGain float64
		for _, q := range sg.Striking {
			totalGain += q.EstGainClicks
		}
		top := sg.Striking[0]
		prio := "medium"
		if top.EstGainClicks >= 25 || len(sg.Striking) >= 8 {
			prio = "high"
		}
		actions = append(actions, GrowthAction{
			SiteID:      site.ID,
			Host:        site.Host,
			Kind:        "striking",
			Priority:    prio,
			Title:       fmt.Sprintf("冲刺 %d 个排名 8–20 机会词（榜首「%s」）", len(sg.Striking), top.Query),
			Detail:      fmt.Sprintf("「%s」当前排名 %.1f、曝光 %.0f；全站 8–20 名词推入前 5 预计可净增 +%.0f 点击。", top.Query, top.Position, top.Impressions, totalGain),
			Target:      top.Query,
			ImpactScore: top.EstGainClicks*1.5 + float64(min(len(sg.Striking), 15))*2,
			EstGain:     totalGain,
			Page:        "search",
			AgentPrompt: fmt.Sprintf("分析 %s 排名在 8–20 名的冲刺机会词（重点从「%s」排名 %.1f、曝光 %.0f 开始）。请找出对应的目标页面，抓取内容评估字数/H2结构/内链缺口，给出具体的段落扩充与站内内链方案，推进首页前 5。", site.Host, top.Query, top.Position, top.Impressions),
		})
	}

	// 5. High-Traffic Low-Dwell / High-Bounce Landing Pages
	if len(sg.LowDwellLandings) > 0 {
		top := sg.LowDwellLandings[0]
		prio := "medium"
		if top.Sessions >= 50 && (top.BounceRate >= 0.70 || (top.AvgEngagementSeconds > 0 && top.AvgEngagementSeconds < 15)) {
			prio = "high"
		}
		dwellText := fmt.Sprintf("互动率 %.1f%%（跳出率 %.1f%%）", top.EngagementRate*100, top.BounceRate*100)
		if top.AvgEngagementSeconds > 0 {
			dwellText = fmt.Sprintf("平均停留仅 %.0f 秒，跳出率 %.1f%%", top.AvgEngagementSeconds, top.BounceRate*100)
		}
		actions = append(actions, GrowthAction{
			SiteID:      site.ID,
			Host:        site.Host,
			Kind:        "low_dwell",
			Priority:    prio,
			Title:       fmt.Sprintf("提升着陆页留存：%s（%.0f 会话）", top.Path, top.Sessions),
			Detail:      fmt.Sprintf("%s，共 %d 个高流量着陆页留存偏弱，容易拖累搜索排名与转化。", dwellText, len(sg.LowDwellLandings)),
			Target:      top.Path,
			ImpactScore: top.Sessions * top.BounceRate * 1.4,
			Page:        "traffic",
			AgentPrompt: fmt.Sprintf("着陆页 https://%s%s 在最近 %d 天有 %.0f 次会话，但 %s。请抓取该页面并检查首屏交互钩子、加载速度、内容可读性（H2/FAQ/工具入口）与主流搜索词的意图匹配度，给出提升停留时长和降低跳出率的具体改造清单。", site.Host, top.Path, sg.Days, top.Sessions, dwellText),
		})
	}

	// 6. Core Web Vitals / Mobile PageSpeed bottleneck
	if psiReps, err := g.Store.LatestPSIReports(ctx, site.ID, "mobile"); err == nil && len(psiReps) > 0 {
		var worst *store.PSIReport
		for i := range psiReps {
			r := &psiReps[i]
			if r.Error != "" {
				continue
			}
			lcp := r.CrUXLCPMs
			if lcp <= 0 {
				lcp = r.LCPMs
			}
			if lcp > 2500 || (r.PerfScore > 0 && r.PerfScore < 60) {
				if worst == nil || lcp > max(worst.CrUXLCPMs, worst.LCPMs) {
					worst = r
				}
			}
		}
		if worst != nil {
			lcp := worst.CrUXLCPMs
			if lcp <= 0 {
				lcp = worst.LCPMs
			}
			prio := "medium"
			if lcp > 4000 || (worst.PerfScore > 0 && worst.PerfScore < 45) {
				prio = "high"
			}
			topOpp := ""
			if len(worst.Opportunities) > 0 {
				topOpp = fmt.Sprintf("；最大优化项：%s（可省约 %.0fms）", worst.Opportunities[0].Title, worst.Opportunities[0].SavingsMs)
			}
			actions = append(actions, GrowthAction{
				SiteID:      site.ID,
				Host:        site.Host,
				Kind:        "low_dwell",
				Priority:    prio,
				Title:       fmt.Sprintf("移动端首屏偏慢：LCP %.1fs（性能分 %d）", lcp/1000, worst.PerfScore),
				Detail:      fmt.Sprintf("%s 移动端加载较慢，容易直接拉高跳出率、拉低停留时长与排名%s。", worst.URL, topOpp),
				Target:      worst.URL,
				ImpactScore: 85 + (lcp-2500)/100,
				Page:        "traffic",
				AgentPrompt: fmt.Sprintf("调用 pagespeed_summary 查看 %s 的移动端 PageSpeed / CrUX 测速结果（当前 %s LCP %.1fs、性能分 %d），并结合 GA4 停留时长和 Cloudflare 缓存命中率，给出具体的首屏加速改造方案。", site.Host, worst.URL, lcp/1000, worst.PerfScore),
			})
		}
	}

	// 7. Cloudflare Free edge cache hit / 5xx check
	if site.CFZoneID != "" {
		if latest, err := g.Store.LatestCFDay(ctx, site.ID); err == nil && latest != "" {
			if w, err := dayWindow(latest, 7); err == nil {
				if rows, err := g.Store.CFDailyRange(ctx, site.ID, w.From, w.To); err == nil && len(rows) > 0 {
					tot := sumCF(rows)
					if tot.Status5xx >= 20 && tot.Rate5xx >= 0.01 {
						actions = append(actions, GrowthAction{
							SiteID:      site.ID,
							Host:        site.Host,
							Kind:        "health",
							Priority:    "high",
							Title:       fmt.Sprintf("Cloudflare 边缘 5xx 偏高：近 7 天 %d 次（%.2f%%）", tot.Status5xx, tot.Rate5xx*100),
							Detail:      "源站或边缘返回 5xx 会直接导致用户流失和 Googlebot 降频抓取，需优先排查源站稳定性。",
							Target:      site.CFZoneName,
							ImpactScore: 135,
							Page:        "traffic",
							AgentPrompt: fmt.Sprintf("调用 cloudflare_summary 检查 %s 最近 7 天的边缘状态码（5xx %d 次，占比 %.2f%%）和威胁拦截情况，结合产品错误日志排查源站故障原因。", site.Host, tot.Status5xx, tot.Rate5xx*100),
						})
					} else if tot.Status4xx >= 500 && tot.Rate4xx >= 0.05 {
						actions = append(actions, GrowthAction{
							SiteID:      site.ID,
							Host:        site.Host,
							Kind:        "health",
							Priority:    "high",
							Title:       fmt.Sprintf("Cloudflare 边缘 4xx 异常偏高：近 7 天 %d 次（%.1f%%）", tot.Status4xx, tot.Rate4xx*100),
							Detail:      "大量 404/403/401 请求正在消耗源站与爬虫抓取预算，建议结合体检死链与产品接口日志定位高发路径。",
							Target:      site.CFZoneName,
							ImpactScore: 115,
							Page:        "traffic",
							AgentPrompt: fmt.Sprintf("调用 cloudflare_summary、health_report 和 product_requests 检查 %s 最近 7 天高达 %d 次（%.1f%%）的 4xx 请求来源，区分死链/旧资源路径与恶意扫描，给出 301 重定向或 WAF 规则修复清单。", site.Host, tot.Status4xx, tot.Rate4xx*100),
						})
					} else if tot.Requests >= 500 && tot.CacheHitRate < 0.30 {
						actions = append(actions, GrowthAction{
							SiteID:      site.ID,
							Host:        site.Host,
							Kind:        "low_dwell",
							Priority:    "medium",
							Title:       fmt.Sprintf("Cloudflare 缓存命中率偏低：%.1f%%", tot.CacheHitRate*100),
							Detail:      fmt.Sprintf("近 7 天共 %d 次请求，仅 %.1f%% 命中边缘缓存，大量回源会拖慢 TTFB 与移动端首屏加载。", tot.Requests, tot.CacheHitRate*100),
							Target:      site.CFZoneName,
							ImpactScore: 68,
							Page:        "traffic",
							AgentPrompt: fmt.Sprintf("调用 cloudflare_summary 和 pagespeed_summary 检查 %s 缓存命中率（%.1f%%）与 TTFB，给出静态资源缓存头（Cache-Control）与 Cloudflare 缓存规则优化方案。", site.Host, tot.CacheHitRate*100),
						})
					}
				}
			}
		}
	}

	sort.SliceStable(actions, func(i, j int) bool {
		if actions[i].Priority != actions[j].Priority {
			return actions[i].Priority == "high"
		}
		return actions[i].ImpactScore > actions[j].ImpactScore
	})
	return actions
}

// Portfolio computes and ranks the top growth actions across all sites in the local database.
func (g *GrowthService) Portfolio(ctx context.Context, days int) ([]GrowthAction, error) {
	days = normDays(days)
	sites, err := g.Store.Sites(ctx)
	if err != nil {
		return nil, err
	}
	all := []GrowthAction{}
	for _, site := range sites {
		sg, err := g.Site(ctx, site.ID, days)
		if err != nil {
			continue
		}
		all = append(all, sg.Actions...)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Priority != all[j].Priority {
			return all[i].Priority == "high"
		}
		if all[i].ImpactScore != all[j].ImpactScore {
			return all[i].ImpactScore > all[j].ImpactScore
		}
		return all[i].Host < all[j].Host
	})
	if len(all) > 20 {
		all = all[:20]
	}
	return all, nil
}

// URLInspection aggregates GSC, GA4, PageSpeed, and local Crawl data for one URL.
type URLInspection struct {
	SiteID     int64            `json:"siteId"`
	Host       string           `json:"host"`
	RepoPath   string           `json:"repoPath"`
	URL        string           `json:"url"`
	Path       string           `json:"path"`
	Days       int              `json:"days"`
	GSCClicks  float64          `json:"gscClicks"`
	GSCImps    float64          `json:"gscImpressions"`
	GSCCTR     float64          `json:"gscCtr"`
	GSCPos     float64          `json:"gscPosition"`
	GASessions float64          `json:"gaSessions"`
	GADwellSec float64          `json:"gaDwellSec"`
	GAEngRate  float64          `json:"gaEngRate"`
	GABounce   float64          `json:"gaBounceRate"`
	GAKeyEv    float64          `json:"gaKeyEvents"`
	PSI        *store.PSIReport `json:"psi"`
	Crawl      *store.Page      `json:"crawl"`
	Issues     []string         `json:"issues"`
}

// InspectURL returns a unified cross-source snapshot for one URL or landing path.
func (g *GrowthService) InspectURL(ctx context.Context, siteID int64, raw string, days int) (URLInspection, error) {
	days = normDays(days)
	site, err := g.Store.Site(ctx, siteID)
	if err != nil {
		return URLInspection{}, err
	}
	fullURL := strings.TrimSpace(raw)
	pathOnly := fullURL
	if strings.HasPrefix(fullURL, "/") {
		fullURL = "https://" + site.Host + fullURL
	} else if !strings.HasPrefix(fullURL, "http://") && !strings.HasPrefix(fullURL, "https://") {
		fullURL = "https://" + site.Host + "/" + strings.TrimPrefix(fullURL, "/")
	}
	if u, err := url.Parse(fullURL); err == nil {
		pathOnly = u.EscapedPath()
		if pathOnly == "" {
			pathOnly = "/"
		}
	}

	out := URLInspection{
		SiteID:   site.ID,
		Host:     site.Host,
		RepoPath: site.RepoPath,
		URL:      fullURL,
		Path:     pathOnly,
		Days:     days,
		Issues:   []string{},
	}

	if w, err := gscWindow(ctx, g.Store, site.ID, days); err == nil && w.HasData() {
		if rows, err := g.Store.GSCQuery(ctx, store.FactQuery{SiteID: site.ID, Dim: "page", From: w.From, To: w.To, Exact: fullURL, Limit: 5}); err == nil && len(rows) > 0 {
			out.GSCClicks = rows[0].Clicks
			out.GSCImps = rows[0].Impressions
			out.GSCCTR = rows[0].CTR
			out.GSCPos = rows[0].Position
		}
	}

	if latest, err := g.Store.LatestDay(ctx, site.ID, "ga", "date"); err == nil && latest != "" {
		if w, err := dayWindow(latest, days); err == nil {
			if rows, err := g.Store.GAQuery(ctx, store.FactQuery{SiteID: site.ID, Dim: "landing", From: w.From, To: w.To, Exact: pathOnly, Limit: 5}); err == nil && len(rows) > 0 {
				r := rows[0]
				out.GASessions = r.Sessions
				out.GADwellSec = r.AvgEngagementSeconds
				out.GAEngRate = r.EngagementRate
				out.GABounce = r.BounceRate
				out.GAKeyEv = r.KeyEvents
			}
		}
	}

	if reps, err := g.Store.LatestPSIReports(ctx, site.ID, "mobile"); err == nil {
		for i := range reps {
			if strings.TrimSuffix(reps[i].URL, "/") == strings.TrimSuffix(fullURL, "/") {
				cp := reps[i]
				out.PSI = &cp
				break
			}
		}
	}

	if p, err := g.Store.Page(ctx, site.ID, fullURL); err == nil {
		out.Crawl = &p
	}

	if cr, err := g.Store.LatestCrawl(ctx, site.ID); err == nil && cr.ID > 0 {
		if issues, err := g.Store.CrawlIssues(ctx, cr.ID); err == nil {
			for _, is := range issues {
				for _, u := range is.URLs {
					if strings.Contains(u, fullURL) || (pathOnly != "/" && strings.Contains(u, pathOnly)) {
						out.Issues = append(out.Issues, fmt.Sprintf("[%s] %s", strings.ToUpper(is.Severity), is.Title))
						break
					}
				}
			}
		}
	}

	return out, nil
}

// RecordDispatch records that a growth action was dispatched to local Claude Code.
func (g *GrowthService) RecordDispatch(ctx context.Context, siteID int64, actionKey, kind, title string, baseline float64) error {
	return g.Store.UpsertDispatch(ctx, store.FlywheelDispatch{
		ActionKey:      actionKey,
		SiteID:         siteID,
		Kind:           kind,
		Title:          title,
		DispatchedAt:   time.Now().Unix(),
		BaselineMetric: baseline,
		Status:         "dispatched",
	})
}

// SetDispatchStatus updates a dispatch status ("dispatched" | "verified").
func (g *GrowthService) SetDispatchStatus(ctx context.Context, actionKey, status string) error {
	return g.Store.SetDispatchStatus(ctx, actionKey, status)
}

// Dispatches lists recorded Claude dispatches (all sites when siteID == 0).
func (g *GrowthService) Dispatches(ctx context.Context, siteID int64) ([]store.FlywheelDispatch, error) {
	return g.Store.Dispatches(ctx, siteID)
}
