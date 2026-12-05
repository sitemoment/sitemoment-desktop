// SPDX-License-Identifier: AGPL-3.0-or-later
package devbridge

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/agent"
	"github.com/sitemoment/sitemoment-desktop/internal/google"
	"github.com/sitemoment/sitemoment-desktop/internal/health"
	"github.com/sitemoment/sitemoment-desktop/internal/rank"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

type definition struct {
	name, description string
	schema            map[string]any
}

func definitions() []definition {
	prop := func(t string) map[string]any { return map[string]any{"type": t} }
	defs := []definition{}
	add := func(name, desc string, fields map[string]any, required ...string) {
		fields["site"] = map[string]any{"type": "string", "description": "可选域名，默认按当前仓库确定"}
		fields["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 20}
		defs = append(defs, definition{name, desc, map[string]any{"type": "object", "properties": fields, "required": append([]string{}, required...), "additionalProperties": false}})
	}
	add("sm_sites", "本机已授权站点、数据源（含 GSC/GA4/Bing/产品/Cloudflare）、最新日期和关联仓库。", map[string]any{})
	add("sm_matrix_queue", "跨所有已授权矩阵站点的全局优先优化队列（含站点域名与本地 repoPath），按止血(P0/5xx/4xx)→留存提速(低停留/LCP/缓存)→搜索增量排序，直接告诉 Claude 今天先优化哪个仓库。", map[string]any{"kinds": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"seo", "error", "performance", "ai", "search", "retention", "edge"}}}})
	add("sm_full_brief", "单站全链路快照：一次返回 Cloudflare 边缘(请求/缓存/4xx/5xx) + PageSpeed 移动端(性能分/LCP/TTFB/提速项) + GSC 搜索获客 + GA4 停留时长与低停留页 + 体检分数，避免漏看任何数据源。", map[string]any{"days": map[string]any{"type": "integer", "enum": []any{7, 28, 90}}})
	add("sm_fix_queue", "按 P0/P1/P2 排序的体检、当前版本错误、慢接口/5xx、PageSpeed 慢页、Cloudflare 4xx/低缓存、GA4 低停留页、AI 失败和搜索机会，每条含稳定 id 和验证方法。", map[string]any{"kinds": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"seo", "error", "performance", "ai", "search", "retention", "edge"}}}, "include_fixed_pending": prop("boolean")})
	add("sm_item", "待修项证据；错误实时读取已隐去的样本和调用栈。", map[string]any{"id": prop("string")}, "id")
	add("sm_page", "页面最近抓取、28 天搜索数据、前 20 个查询词、GA4 着陆会话、收录和问题。", map[string]any{"url": prop("string")}, "url")
	add("sm_search_data", "复用 Agent 本机 GSC/GA4/Bing 查询，支持维度、筛选、日期、排序和周期比较。", map[string]any{"source": map[string]any{"type": "string", "enum": []string{"gsc", "ga4", "bing"}}, "dimension": prop("string"), "days": prop("integer"), "from": prop("string"), "to": prop("string"), "contains": prop("string"), "exclude": prop("string"), "orderBy": prop("string"), "asc": prop("boolean"), "compare": prop("boolean")}, "source")
	add("sm_playbook", "SEO 方法手册；topic=coding 是代码修复工作流，不传 topic 列目录。", map[string]any{"topic": prop("string")})
	add("sm_check_url", "同每日体检的规则检查一个页面，和线上最近体检比较；允许回环开发服务器，禁止私网，结果不写体检历史。", map[string]any{"url": prop("string")}, "url")
	add("sm_page_speed", "免费 PageSpeed Insights，仅线上网址，mobile/desktop。", map[string]any{"url": prop("string"), "strategy": map[string]any{"type": "string", "enum": []string{"mobile", "desktop"}}}, "url")
	return defs
}
func (b *Bridge) run(ctx context.Context, s store.Site, name string, a map[string]any) (any, error) {
	switch name {
	case "sm_full_brief":
		return b.fullBrief(ctx, s, a)
	case "sm_fix_queue":
		rows, notes, e := b.queue(ctx, s)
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
		selected := []Item{}
		for _, r := range rows {
			if len(kinds) == 0 || kinds[r.Kind] {
				selected = append(selected, r)
			}
		}
		total := len(selected)
		selected = selected[:min(total, limit(a))]
		return map[string]any{"site": s.Host, "generatedAt": time.Now().UTC().Format(time.RFC3339), "items": selected, "total": total, "notes": notes}, nil
	case "sm_item":
		id := str(a, "id")
		if id == "" {
			return nil, fmt.Errorf("需要 id")
		}
		rows, _, e := b.queue(ctx, s)
		if e != nil {
			return nil, e
		}
		for _, r := range rows {
			if r.ID == id {
				out := map[string]any{"item": r}
				if r.Kind == "error" {
					d, e := b.agentRead(ctx, s, "product_errors", map[string]any{"id": strings.TrimPrefix(id, "error:")})
					if e != nil {
						return nil, e
					}
					out["detail"] = d
				} else if raw, _ := r.Where["url"].(string); raw != "" {
					p, e := b.Store.Page(ctx, s.ID, raw)
					if e == nil {
						out["page"] = p
					} else if e != store.ErrNotFound {
						return nil, e
					}
				}
				return out, nil
			}
		}
		return nil, fmt.Errorf("此项已不在当前清单，请重新调用 sm_fix_queue")
	case "sm_search_data":
		names := map[string]string{"gsc": "gsc_query", "ga4": "ga_query", "bing": "bing_query"}
		n := names[str(a, "source")]
		if n == "" {
			return nil, fmt.Errorf("source 只能是 gsc、ga4、bing")
		}
		return b.agentRead(ctx, s, n, a)
	case "sm_playbook":
		topic := str(a, "topic")
		if topic == "coding" {
			return map[string]any{"topic": "coding", "text": Workflow}, nil
		}
		if topic == "" {
			topics := map[string]string{"coding": "改代码时怎么修 SEO 问题"}
			for k, v := range agent.Playbooks {
				topics[k] = v
			}
			return map[string]any{"topics": topics}, nil
		}
		return b.agentRead(ctx, s, "load_playbook", a)
	case "sm_check_url":
		return b.check(ctx, s, str(a, "url"))
	case "sm_page":
		return b.page(ctx, s, str(a, "url"))
	case "sm_page_speed":
		raw, e := siteURL(s, str(a, "url"), false)
		if e != nil {
			return nil, e
		}
		if err := rank.ValidatePublicURL(ctx, raw); err != nil {
			return nil, fmt.Errorf("PageSpeed 只支持可公开访问的线上网址")
		}
		if b.PSI == nil {
			return nil, fmt.Errorf("PageSpeed 不可用")
		}
		strategy := str(a, "strategy")
		if strategy == "" {
			strategy = "mobile"
		}
		v, e := b.PSI.Run(ctx, raw, strategy)
		if e != nil {
			return nil, fmt.Errorf("PageSpeed 查询失败，请稍后再试")
		}
		return map[string]any{"result": v}, nil
	}
	return nil, fmt.Errorf("不提供此工具；本阶段仅支持只读工具")
}
func siteURL(s store.Site, raw string, local bool) (string, error) {
	u, e := url.Parse(raw)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("需要不含凭据的完整 http(s) 网址")
	}
	if local && rank.IsLoopbackURL(raw) {
		u.Fragment = ""
		u.RawFragment = ""
		if u.Path == "" {
			u.Path = "/"
		}
		return u.String(), nil
	}
	if rank.IsLoopbackURL(raw) || !strings.EqualFold(strings.TrimPrefix(u.Hostname(), "www."), strings.TrimPrefix(s.Host, "www.")) {
		return "", fmt.Errorf("网址必须属于已授权站点 %s%s", s.Host, map[bool]string{true: "，或使用回环开发地址", false: "，仅支持线上网址"}[local])
	}
	if u.Port() != "" && u.Port() != "80" && u.Port() != "443" {
		return "", fmt.Errorf("线上网址只支持 80/443 端口")
	}
	return rank.NormalizeURL(u.String())
}
func (b *Bridge) check(ctx context.Context, s store.Site, raw string) (any, error) {
	raw, e := siteURL(s, raw, true)
	if e != nil {
		return nil, e
	}
	local := rank.IsLoopbackURL(raw)
	fetcher := b.Fetcher
	if local {
		fetcher = b.LocalFetcher
	}
	if fetcher == nil {
		return nil, fmt.Errorf("抓取器不可用")
	}
	mem := map[string]store.Page{}
	if !local {
		mem, e = b.Store.SitePages(ctx, s.ID)
		if e != nil {
			return nil, e
		}
	}
	checked, e := health.CheckURL(ctx, fetcher, raw, mem)
	if e != nil {
		return nil, e
	}
	baseline, err := b.healthItems(ctx, s)
	if err != nil {
		return nil, err
	}
	return compareCheck(s, raw, local, mem, baseline, checked), nil
}
func compareCheck(s store.Site, raw string, local bool, mem map[string]store.Page, baseline []Item, checked health.SingleResult) map[string]any {
	high := []string{}
	old, had := mem[raw]
	if checked.Page != nil {
		p := checked.Page
		if p.Noindex && (!had || !old.Noindex) {
			high = append(high, "高风险改动：新出现的 noindex，确认是故意的")
		}
		if had && old.OK && (p.Status == 404 || p.Status == 410) {
			high = append(high, "高风险改动：页面消失，确认是故意的")
		}
	}
	fixed, newItems := []string{}, []string{}
	before := map[string]bool{}
	if !local {
		for _, r := range baseline {
			if r.Where["url"] == raw || strings.HasPrefix(r.ID, "health:"+health.CodeRobotsBlocked+":") {
				parts := strings.Split(r.ID, ":")
				if len(parts) > 1 {
					before[parts[1]] = true
				}
			}
		}
	}
	now := map[string]bool{}
	for _, is := range checked.Issues {
		now[is.Code] = true
		if !before[is.Code] {
			newItems = append(newItems, is.Code)
		}
	}
	for code := range before {
		if !now[code] {
			fixed = append(fixed, code)
		}
	}
	if checked.RobotsBlocked && !before[health.CodeRobotsBlocked] {
		high = append(high, "高风险改动：新出现的 robots 拦截，确认是故意的")
	}
	// A robots block or failed fetch cannot prove old findings were fixed.
	complete := checked.Page != nil && checked.Page.OK() && !checked.RobotsBlocked
	if !complete {
		fixed = []string{}
	}
	note := "单页检查；重复标题、抢词等跨页规则需要完整体检。未覆盖的规则不视为已修复。"
	if local {
		note = "本地结果，上线后用线上网址再查。" + note
		fixed = []string{}
		newItems = []string{}
	}
	// Only single-page rules whose evidence is observable may be marked fixed.
	supported := map[string]bool{"missing_title": true, "fetch_failed": true, health.CodeNewNoindex: true, health.CodeCanonical: true, health.CodeLost: true, health.CodeRobotsBlocked: true}
	confirmed := []string{}
	for _, c := range fixed {
		if supported[c] {
			confirmed = append(confirmed, c)
		}
	}
	sort.Strings(confirmed)
	sort.Strings(newItems)
	return map[string]any{"site": s.Host, "local": local, "check": checked, "fixed": confirmed, "new": newItems, "highRiskChanges": high, "note": note, "compared": !local && had}
}
func span(day string) (string, string) {
	t, e := time.Parse(store.DayLayout, day)
	if e != nil {
		return "", ""
	}
	return t.AddDate(0, 0, -27).Format(store.DayLayout), day
}
func (b *Bridge) pairs(ctx context.Context, s store.Site) ([]google.Row, string, error) {
	latest, e := b.Store.LatestDay(ctx, s.ID, "gsc", "date")
	if e != nil {
		return nil, "", e
	}
	if latest == "" {
		return nil, "本机没有 GSC 数据", nil
	}
	from, to := span(latest)
	rows, e := b.Store.GSCQueryPages(ctx, s.ID, from, to)
	if e != nil {
		return nil, "", e
	}
	if len(rows) > 0 {
		return rows, "", nil
	}
	if b.QueryPages == nil {
		return nil, "缺少查询词与页面关联数据，未推断落地页", nil
	}
	rows, e = b.QueryPages(ctx, s, from, to)
	if e != nil {
		return nil, "查询词与页面关联查询失败；未推断落地页，可稍后重试", nil
	}
	return rows, "查询词与页面关联来自 Search Console 实时只读查询（缓存一小时）", nil
}
func (b *Bridge) page(ctx context.Context, s store.Site, raw string) (any, error) {
	raw, e := siteURL(s, raw, false)
	if e != nil {
		return nil, e
	}
	p, e := b.Store.Page(ctx, s.ID, raw)
	if e != nil && e != store.ErrNotFound {
		return nil, e
	}
	out := map[string]any{"site": s.Host, "url": raw, "crawl": nil}
	if e == nil {
		out["crawl"] = p
		if p.H1 == nil {
			out["crawlNote"] = "旧体检记录未保存 description、H1、内链和跳转数；下一次体检后补齐"
		}
	} else {
		out["crawlNote"] = "最近体检尚未抓取此页"
	}
	items, e := b.healthItems(ctx, s)
	if e != nil {
		return nil, e
	}
	related := []Item{}
	for _, i := range items {
		if i.Where["url"] == raw || strings.Contains(fmt.Sprint(i.Evidence), raw) {
			related = append(related, i)
		}
	}
	out["issues"] = related[:min(len(related), 100)]
	for _, source := range []string{"gsc", "ga"} {
		latest, e := b.Store.LatestDay(ctx, s.ID, source, "date")
		if e != nil {
			return nil, e
		}
		from, to := span(latest)
		if to == "" {
			out[source] = nil
			continue
		}
		q := store.FactQuery{SiteID: s.ID, From: from, To: to, Limit: 100, Exact: raw}
		if source == "gsc" {
			q.Dim = "page"
			r, e := b.Store.GSCQuery(ctx, q)
			if e != nil {
				return nil, e
			}
			out[source] = map[string]any{"from": from, "to": to, "rows": r}
		} else {
			u, _ := url.Parse(raw)
			q.Dim = "landing"
			q.Exact = u.EscapedPath()
			if q.Exact == "" {
				q.Exact = "/"
			}
			r, e := b.Store.GAQuery(ctx, q)
			if e != nil {
				return nil, e
			}
			out[source] = map[string]any{"from": from, "to": to, "rows": r}
		}
	}
	pairs, note, e := b.pairs(ctx, s)
	if e != nil {
		return nil, e
	}
	queries := []google.Row{}
	for _, r := range pairs {
		if len(r.Keys) >= 2 && r.Keys[1] == raw {
			queries = append(queries, r)
		}
	}
	sortQueryRows(queries)
	out["queries"] = queries[:min(20, len(queries))]
	out["queryNote"] = note
	return out, nil
}

func sortQueryRows(rows []google.Row) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Clicks != rows[j].Clicks {
			return rows[i].Clicks > rows[j].Clicks
		}
		if rows[i].Impressions != rows[j].Impressions {
			return rows[i].Impressions > rows[j].Impressions
		}
		return strings.Join(rows[i].Keys, "\x00") < strings.Join(rows[j].Keys, "\x00")
	})
}
