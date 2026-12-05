// SPDX-License-Identifier: AGPL-3.0-or-later
package agent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// windowParams are the date params every local data tool takes.
const windowParams = `"days":{"type":"integer","description":"最近多少天（以本机最新一天为准），7–480，默认 28"},` +
	`"from":{"type":"string","description":"开始日期 YYYY-MM-DD（和 to 一起给时忽略 days）"},"to":{"type":"string","description":"结束日期 YYYY-MM-DD"},` +
	`"contains":{"type":"string","description":"只看包含这段文字的值（查询词、网址、渠道）"},"exclude":{"type":"string","description":"去掉包含这段文字的值"},` +
	`"asc":{"type":"boolean","description":"升序（默认降序；date 维度默认按日期升序）"},"limit":{"type":"integer","description":"最多返回多少行，默认 25，最多 200"},` +
	`"compare":{"type":"boolean","description":"附上前一个同样长度周期里同一个值的数，用来看变化"}`

func localTools() []*Tool {
	return withSiteParam([]*Tool{
		{
			Name: "gsc_query", Label: "GSC 数据", Kind: KindLocal,
			Description: "免费，本机数据。站长自己 Google Search Console 的真实点击、展示、CTR、平均排名（网页搜索），按查询词 / 页面 / 日期分组，可筛选、排序、和上一个周期对比。数据比实际晚 2–3 天。查词的表现、掉量原因、机会词（排名 8–20、展示高点击少）时先用它。",
			Params: schema(`{"type":"object","properties":{"dimension":{"type":"string","enum":["query","page","date"],"description":"按什么分组，默认 query"},` +
				`"orderBy":{"type":"string","enum":["clicks","impressions","ctr","position"]},` + windowParams + `}}`),
			Subject: func(a map[string]any) string {
				return orDefault(argString(a, "dimension"), "query") + " " + argString(a, "contains")
			},
			Run: runGSCQuery,
		},
		{
			Name: "ga_query", Label: "GA4 数据", Kind: KindLocal,
			Description: "免费，本机数据。站长自己 GA4 的会话、用户（按天相加）、互动会话、互动率、跳出率、平均互动停留时长（秒）、浏览页数、人均页数、关键事件，按日期 / 着陆页 / 默认渠道组分组。看自然搜索流量占比、着陆页停留时长与跳出率、哪些着陆页带来转化时用。",
			Params: schema(`{"type":"object","properties":{"dimension":{"type":"string","enum":["landing","channel","date"],"description":"按什么分组，默认 landing"},` +
				`"orderBy":{"type":"string","enum":["sessions","users","engagedSessions","keyEvents","engagementSeconds","avgEngagementSeconds","engagementRate","bounceRate","pageViews"]},` + windowParams + `}}`),
			Subject: func(a map[string]any) string {
				return orDefault(argString(a, "dimension"), "landing") + " " + argString(a, "contains")
			},
			Run: runGAQuery,
		},
		{
			Name: "bing_query", Label: "Bing 数据", Kind: KindLocal,
			Description: "免费，本机数据。站长自己 Bing Webmaster 的点击、展示：按日期（每天）或按查询词 / 页面（Bing 按周汇总，只列头部，加起来不等于全站）。",
			Params: schema(`{"type":"object","properties":{"dimension":{"type":"string","enum":["query","page","date"],"description":"按什么分组，默认 query"},` +
				`"orderBy":{"type":"string","enum":["clicks","impressions","position"]},` + windowParams + `}}`),
			Subject: func(a map[string]any) string {
				return orDefault(argString(a, "dimension"), "query") + " " + argString(a, "contains")
			},
			Run: runBingQuery,
		},
		{
			Name: "keywords", Label: "关键词", Kind: KindLocal,
			Description: "免费，本机数据。关键词工作台里这个站的词：类型（target 目标词 / found 意外流量词 / scene 场景词）、已经取到的搜索量 / KD / CPC（带来源和日期）、Search Console 近 28 天的点击、展示和平均排名。",
			Params: schema(`{"type":"object","properties":{"kind":{"type":"string","enum":["target","found","scene"],"description":"只看一类，默认全部"},` +
				`"contains":{"type":"string"},"limit":{"type":"integer","description":"默认 50，最多 200"}}}`),
			Subject: subject("kind"),
			Run:     runKeywords,
		},
		{
			Name: "site_full_brief", Label: "全链路站点快照", Kind: KindLocal,
			Description: "免费，本机数据。一次性拉齐一个站点的全链路增长上下文，避免割裂：1) 边缘可用性与缓存（Cloudflare 请求/缓存命中率/4xx/5xx/威胁）2) 性能与首屏体验（PageSpeed/CrUX 移动端性能分/LCP/INP/CLS/最大提速项）3) 搜索获客（GSC 点击/展示/CTR/排名变化）4) 站内留存（GA4 会话/平均停留时长/互动率/跳出率与低停留着陆页）5) 体检健康分与 P0/P1 故障。做全站诊断、复盘或排查问题时优先第一个调用它。",
			Params: schema(`{"type":"object","properties":{"days":{"type":"integer","enum":[7,28,90],"description":"最近多少天，默认 28"}}}`),
			Subject: func(a map[string]any) string { return fmt.Sprintf("%d 天", portfolioDays(a)) },
			Run:     runSiteFullBrief,
		},
		{
			Name: "growth_opportunities", Label: "增长机会诊断", Kind: KindLocal,
			Description: "免费，本机数据。一次性查出站点最高价值的 SEO 与留存增长机会：排名 8–20 冲首页词（带预估净增点击）、高曝光低 CTR 查询词与页面（按排位基准曲线对比，附当前标题）、流量衰退词与衰退页、以及 GA4 高会话但低停留时长 / 高跳出率的着陆页。给站点做增长规划时优先调用它。",
			Params: schema(`{"type":"object","properties":{"days":{"type":"integer","enum":[7,28,90],"description":"最近多少天，默认 28"},"limit":{"type":"integer","description":"每类最多返回多少条，默认 15，最多 50"}}}`),
			Subject: func(a map[string]any) string { return fmt.Sprintf("%d 天", portfolioDays(a)) },
			Run:     runGrowthOpportunities,
		},
		{
			Name: "pagespeed_summary", Label: "PageSpeed / CrUX 性能", Kind: KindLocal,
			Description: "免费，本机数据。查看这个站最近测过的 Google PageSpeed Insights + CrUX 真实用户体验指标（性能分、SEO 分、LCP/INP/CLS/TTFB 以及最耗时的具体优化项），适合排查低停留时长、高跳出率和移动端排名偏慢原因。",
			Params: schema(`{"type":"object","properties":{"strategy":{"type":"string","enum":["mobile","desktop"],"description":"默认 mobile"}}}`),
			Subject: subject("strategy"),
			Run:     runPageSpeedSummary,
		},
		{
			Name: "cloudflare_summary", Label: "Cloudflare 边缘流量", Kind: KindLocal,
			Description: "免费，本机数据。查看这个站绑定的 Cloudflare Free 每日边缘统计：总请求、缓存命中率、独立访客、2xx/3xx/4xx/5xx 状态码、安全威胁拦截数和主要访客国家分布。",
			Params: schema(`{"type":"object","properties":{"days":{"type":"integer","enum":[7,28,90],"description":"最近多少天，默认 28"}}}`),
			Subject: func(a map[string]any) string { return fmt.Sprintf("%d 天", portfolioDays(a)) },
			Run:     runCloudflareSummary,
		},
	})
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// window resolves the date params against the newest synced day of a
// source: [from, to] and the same-length period before it.
func window(ctx context.Context, env *Env, source, slice, name string, args map[string]any) (from, to, prevFrom, prevTo string, err error) {
	from, to = argString(args, "from"), argString(args, "to")
	parse := func(s string) (time.Time, error) { return time.Parse(store.DayLayout, s) }
	var f, t time.Time
	switch {
	case from != "" && to != "":
		if f, err = parse(from); err == nil {
			t, err = parse(to)
		}
		if err != nil || t.Before(f) {
			return "", "", "", "", errors.New("from / to 要是 YYYY-MM-DD，且 from 不晚于 to")
		}
		if today := env.now().Format(store.DayLayout); to > today {
			return "", "", "", "", errors.New("to 不能晚于今天")
		}
		if days := int(t.Sub(f).Hours()/24) + 1; days > 480 {
			return "", "", "", "", errors.New("from 到 to 最多 480 天")
		}
	case from != "" || to != "":
		return "", "", "", "", errors.New("from 和 to 要一起给")
	default:
		latest, lerr := env.Store.LatestDay(ctx, env.Site.ID, source, slice)
		if lerr != nil {
			return "", "", "", "", lerr
		}
		if latest == "" {
			return "", "", "", "", fmt.Errorf("这个站点在本机还没有 %s 数据（没有绑定或还没同步完）", name)
		}
		t, _ = parse(latest)
		f = t.AddDate(0, 0, -(argInt(args, "days", 28, 7, 480) - 1))
	}
	n := int(t.Sub(f).Hours()/24) + 1
	pt := f.AddDate(0, 0, -1)
	pf := pt.AddDate(0, 0, -(n - 1))
	return f.Format(store.DayLayout), t.Format(store.DayLayout), pf.Format(store.DayLayout), pt.Format(store.DayLayout), nil
}

func factQuery(env *Env, args map[string]any, dim, from, to string) store.FactQuery {
	return store.FactQuery{SiteID: env.Site.ID, Dim: dim, From: from, To: to, Contains: argString(args, "contains"), Exclude: argString(args, "exclude"),
		OrderBy: argString(args, "orderBy"), Asc: argBool(args, "asc"), Limit: argInt(args, "limit", 25, 1, 200)}
}

func runGSCQuery(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	env, err := forSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	dim := orDefault(argString(args, "dimension"), "query")
	from, to, pf, pt, err := window(ctx, env, "gsc", "date", "Search Console", args)
	if err != nil {
		return nil, err
	}
	rows, err := env.Store.GSCQuery(ctx, factQuery(env, args, dim, from, to))
	if err != nil {
		return nil, err
	}
	compare := argBool(args, "compare")
	prev := map[string]store.GSCStat{}
	if compare {
		q := factQuery(env, args, dim, pf, pt)
		q.Limit = 500
		old, err := env.Store.GSCQuery(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, r := range old {
			prev[r.Key] = r
		}
	}
	type row struct {
		Key          string   `json:"key"`
		Clicks       float64  `json:"clicks"`
		Impressions  float64  `json:"impressions"`
		CTR          float64  `json:"ctr"`
		Position     float64  `json:"position"`
		PrevClicks   *float64 `json:"prevClicks,omitempty"`
		PrevImpr     *float64 `json:"prevImpressions,omitempty"`
		PrevPosition *float64 `json:"prevPosition,omitempty"`
	}
	cols := []any{dim, "点击", "展示", "CTR", "排名"}
	if compare {
		cols = append(cols, "上期排名")
	}
	card := &Card{Type: "table", Columns: cols}
	out := make([]row, 0, len(rows))
	for _, r := range rows {
		o := row{Key: r.Key, Clicks: r.Clicks, Impressions: r.Impressions, CTR: round(r.CTR, 4), Position: round(r.Position, 1)}
		cr := []any{r.Key, r.Clicks, r.Impressions, fmt.Sprintf("%.1f%%", r.CTR*100), round(r.Position, 1)}
		if compare {
			if p, ok := prev[r.Key]; ok {
				c, i, pos := p.Clicks, p.Impressions, round(p.Position, 1)
				o.PrevClicks, o.PrevImpr, o.PrevPosition = &c, &i, &pos
				cr = append(cr, pos)
			} else {
				cr = append(cr, "—")
			}
		}
		out = append(out, o)
		if len(card.Rows) < 20 {
			card.Rows = append(card.Rows, cr)
		}
	}
	card.Note = fmt.Sprintf("Google Search Console · 本机数据 · %s 至 %s", from, to)
	res := map[string]any{"source": "Google Search Console（本机同步，网页搜索）", "from": from, "to": to, "dimension": dim, "rows": out}
	if compare {
		res["prevFrom"], res["prevTo"] = pf, pt
	}
	return &Result{Text: fitRows(res, &out), Card: card}, nil
}

// fitRows marshals res, halving *rows (which res["rows"] holds) until it fits.
func fitRows[T any](res map[string]any, rows *[]T) string {
	return fitJSON(res, func() bool {
		if len(*rows) <= 1 {
			return false
		}
		*rows = (*rows)[:len(*rows)/2]
		res["rows"] = *rows
		res["truncated"] = true
		return true
	})
}

func runGAQuery(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	env, err := forSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	dim := orDefault(argString(args, "dimension"), "landing")
	from, to, pf, pt, err := window(ctx, env, "ga", "date", "GA4", args)
	if err != nil {
		return nil, err
	}
	rows, err := env.Store.GAQuery(ctx, factQuery(env, args, dim, from, to))
	if err != nil {
		return nil, err
	}
	res := map[string]any{"source": "GA4（本机同步，媒体资源时区）", "from": from, "to": to, "dimension": dim, "rows": rows}
	if argBool(args, "compare") {
		q := factQuery(env, args, dim, pf, pt)
		q.Limit = 500
		old, err := env.Store.GAQuery(ctx, q)
		if err != nil {
			return nil, err
		}
		prev := map[string]float64{}
		for _, r := range old {
			prev[r.Key] = r.Sessions
		}
		res["prevFrom"], res["prevTo"], res["prevSessions"] = pf, pt, prev
	}
	card := &Card{Type: "table", Columns: []any{dim, "会话", "平均停留(秒)", "互动率", "关键事件"}, Note: fmt.Sprintf("GA4 · 本机数据 · %s 至 %s", from, to)}
	for i, r := range rows {
		if i == 20 {
			break
		}
		dwell := any("—")
		if r.EngagementSeconds > 0 {
			dwell = round(r.AvgEngagementSeconds, 0)
		}
		card.Rows = append(card.Rows, []any{r.Key, r.Sessions, dwell, fmt.Sprintf("%.1f%%", r.EngagementRate*100), r.KeyEvents})
	}
	return &Result{Text: fitRows(res, &rows), Card: card}, nil
}

func runGrowthOpportunities(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	env, err := forSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	days := portfolioDays(args)
	limit := argInt(args, "limit", 15, 1, 50)
	res := map[string]any{"site": env.Site.Host, "days": days}
	card := &Card{Type: "table", Title: fmt.Sprintf("%s · 增长机会速览（%d 天）", env.Site.Host, days),
		Columns: []any{"类别", "目标", "当前表现", "预估收益 / 诊断"}}

	if from, to, pf, pt, err := window(ctx, env, "gsc", "date", "Search Console", map[string]any{"days": float64(days)}); err == nil {
		res["gscFrom"], res["gscTo"] = from, to
		if striking, err := env.Store.StrikingQueries(ctx, env.Site.ID, from, to, pf, pt, limit); err == nil {
			res["strikingQueries"] = striking
			for i := 0; i < len(striking) && i < 4; i++ {
				q := striking[i]
				card.Rows = append(card.Rows, []any{"冲首页(8-20)", q.Query, fmt.Sprintf("排名 %.1f · 展示 %.0f", q.Position, q.Impressions), fmt.Sprintf("+%.0f 点击", q.EstGainClicks)})
			}
		}
		if lowCTRPages, err := env.Store.LowCTRPages(ctx, env.Site.ID, from, to, pf, pt, limit); err == nil {
			res["lowCtrPages"] = lowCTRPages
			for i := 0; i < len(lowCTRPages) && i < 4; i++ {
				p := lowCTRPages[i]
				card.Rows = append(card.Rows, []any{"低CTR页面", p.Page, fmt.Sprintf("排名 %.1f · CTR %.1f%%", p.Position, p.CTR*100), fmt.Sprintf("+%.0f 点击（基准 %.0f%%）", p.EstGainClicks, p.ExpectedCTR*100)})
			}
		}
		if lowCTRQueries, err := env.Store.LowCTRQueries(ctx, env.Site.ID, from, to, pf, pt, limit); err == nil {
			res["lowCtrQueries"] = lowCTRQueries
		}
		if decayPages, err := env.Store.DecliningPages(ctx, env.Site.ID, from, to, pf, pt, limit); err == nil {
			res["decliningPages"] = decayPages
			for i := 0; i < len(decayPages) && i < 3; i++ {
				p := decayPages[i]
				card.Rows = append(card.Rows, []any{"流量衰退页", p.Page, fmt.Sprintf("%.0f → %.0f 点击", p.PrevClicks, p.Clicks), fmt.Sprintf("流失 %.0f 点击", p.PrevClicks-p.Clicks)})
			}
		}
		if decayQueries, err := env.Store.DecliningQueries(ctx, env.Site.ID, from, to, pf, pt, limit); err == nil {
			res["decliningQueries"] = decayQueries
		}
	}

	if from, to, pf, pt, err := window(ctx, env, "ga", "date", "GA4", map[string]any{"days": float64(days)}); err == nil {
		res["gaFrom"], res["gaTo"] = from, to
		if lowDwell, err := env.Store.LowDwellLandings(ctx, env.Site.ID, from, to, pf, pt, limit); err == nil {
			res["lowDwellLandings"] = lowDwell
			for i := 0; i < len(lowDwell) && i < 4; i++ {
				l := lowDwell[i]
				card.Rows = append(card.Rows, []any{"低停留着陆页", l.Path, fmt.Sprintf("%.0f 会话", l.Sessions), fmt.Sprintf("停留 %.0fs · 跳出 %.0f%%", l.AvgEngagementSeconds, l.BounceRate*100)})
			}
		}
	}
	if len(card.Rows) == 0 {
		card.Note = "当前时间窗口内暂无满足阈值的本地 GSC / GA4 增长异常项（或尚未同步数据）"
	} else {
		card.Note = "免费本机交叉诊断 · 结合 fetch_page 与 create_task 可直接闭环落地"
	}
	return &Result{Text: fitJSON(res, func() bool { return false }), Card: card}, nil
}

func runBingQuery(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	env, err := forSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	dim := orDefault(argString(args, "dimension"), "query")
	from, to, pf, pt, err := window(ctx, env, "bing", "traffic", "Bing", args)
	if err != nil {
		return nil, err
	}
	q := factQuery(env, args, dim, from, to)
	if dim != "date" {
		// Weekly rows are keyed by the week's first day: include the week the window starts in.
		f, _ := time.Parse(store.DayLayout, from)
		q.From = f.AddDate(0, 0, -6).Format(store.DayLayout)
	}
	rows, err := env.Store.BingQuery(ctx, q)
	if err != nil {
		return nil, err
	}
	res := map[string]any{"source": "Bing Webmaster（本机同步）", "from": from, "to": to, "dimension": dim, "rows": rows}
	if dim != "date" {
		res["note"] = "Bing 的查询和页面数据按周汇总、只列头部，加起来不等于全站"
	}
	if argBool(args, "compare") {
		pq := factQuery(env, args, dim, pf, pt)
		pq.Limit = 500
		if dim != "date" {
			// Same widening as the current window: include the week the
			// comparison period starts in.
			f, _ := time.Parse(store.DayLayout, pf)
			pq.From = f.AddDate(0, 0, -6).Format(store.DayLayout)
		}
		old, err := env.Store.BingQuery(ctx, pq)
		if err != nil {
			return nil, err
		}
		prev := map[string]float64{}
		for _, r := range old {
			prev[r.Key] = r.Clicks
		}
		res["prevFrom"], res["prevTo"], res["prevClicks"] = pf, pt, prev
	}
	card := &Card{Type: "table", Columns: []any{dim, "点击", "展示", "排名"}, Note: fmt.Sprintf("Bing · 本机数据 · %s 至 %s", from, to)}
	for i, r := range rows {
		if i == 20 {
			break
		}
		pos := any("—")
		if r.Position > 0 {
			pos = round(r.Position, 1)
		}
		card.Rows = append(card.Rows, []any{r.Key, r.Clicks, r.Impressions, pos})
	}
	return &Result{Text: fitRows(res, &rows), Card: card}, nil
}

func runKeywords(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	env, err := forSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	from, to := "", ""
	if latest, err := env.Store.LatestDay(ctx, env.Site.ID, "gsc", "query"); err == nil && latest != "" {
		t, _ := time.Parse(store.DayLayout, latest)
		from, to = t.AddDate(0, 0, -27).Format(store.DayLayout), latest
	}
	kws, err := env.Store.Keywords(ctx, env.Site.ID, argString(args, "kind"), from, to)
	if err != nil {
		return nil, err
	}
	contains := argString(args, "contains")
	limit := argInt(args, "limit", 50, 1, 200)
	type metric struct {
		Value  *float64 `json:"value"`
		Source string   `json:"source,omitempty"`
		Date   string   `json:"date,omitempty"`
	}
	m := func(x store.Metric) metric {
		out := metric{Value: x.Value, Source: x.Source}
		if x.At > 0 {
			out.Date = unixDate(x.At)
		}
		return out
	}
	type row struct {
		Keyword     string   `json:"keyword"`
		Kind        string   `json:"kind"`
		Volume      metric   `json:"volume"`
		KD          metric   `json:"kd"`
		CPC         metric   `json:"cpc"`
		Clicks      float64  `json:"clicks"`
		Impressions float64  `json:"impressions"`
		Position    *float64 `json:"position"`
		Notes       string   `json:"notes,omitempty"`
	}
	rows := []row{}
	card := &Card{Type: "table", Columns: []any{"关键词", "类型", "搜索量", "KD", "排名"}}
	val := func(p *float64) any {
		if p == nil {
			return "—"
		}
		return round(*p, 1)
	}
	for _, k := range kws {
		if contains != "" && !containsFold(k.Keyword, contains) {
			continue
		}
		if len(rows) == limit {
			break
		}
		rows = append(rows, row{k.Keyword, k.Kind, m(k.Volume), m(k.KD), m(k.CPC), k.Clicks, k.Impressions, k.Position, k.Notes})
		if len(card.Rows) < 20 {
			card.Rows = append(card.Rows, []any{k.Keyword, k.Kind, val(k.Volume.Value), val(k.KD.Value), val(k.Position)})
		}
	}
	card.Note = "关键词工作台（本机）；搜索量来源 bing = Bing 近 4 周精确匹配，sitemoment = SiteMoment 数据"
	res := map[string]any{"source": "关键词工作台（本机）", "gscFrom": from, "gscTo": to, "total": len(kws), "rows": rows}
	return &Result{Text: fitRows(res, &rows), Card: card}, nil
}

func runPageSpeedSummary(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	env, err := forSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	strategy := orDefault(argString(args, "strategy"), "mobile")
	if strategy != "desktop" {
		strategy = "mobile"
	}
	reports, err := env.Store.LatestPSIReports(ctx, env.Site.ID, strategy)
	if err != nil {
		return nil, err
	}
	if len(reports) == 0 {
		return nil, fmt.Errorf("这个站点本机还没有 %s PageSpeed / CrUX 测速记录，请先在流量页点「测速」。", strategy)
	}
	card := &Card{Type: "table", Columns: []any{"页面", "性能分", "LCP", "CLS", "TTFB", "CrUX"}}
	for _, r := range reports {
		if len(card.Rows) >= 10 {
			break
		}
		lcp := r.CrUXLCPMs
		if lcp <= 0 {
			lcp = r.LCPMs
		}
		card.Rows = append(card.Rows, []any{
			r.URL,
			r.PerfScore,
			fmt.Sprintf("%.2fs", lcp/1000),
			round(r.CLS, 3),
			fmt.Sprintf("%.0fms", r.TTFBMs),
			orDefault(r.CrUXCategory, "—"),
		})
	}
	card.Note = fmt.Sprintf("Google PageSpeed Insights / CrUX（%s，本机缓存）", strategy)
	res := map[string]any{"source": "Google PageSpeed Insights / CrUX（本机）", "strategy": strategy, "reports": reports}
	return &Result{Text: fitJSON(res, func() bool { return false }), Card: card}, nil
}

func runCloudflareSummary(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	env, err := forSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	if env.Site.CFZoneID == "" {
		return nil, errors.New("这个站点还没有绑定 Cloudflare Zone（请在站点设置里绑定）。")
	}
	days := portfolioDays(args)
	latest, err := env.Store.LatestCFDay(ctx, env.Site.ID)
	if err != nil {
		return nil, err
	}
	if latest == "" {
		return nil, errors.New("本机还没有同步 Cloudflare 数据，请在流量页点「同步 Cloudflare」。")
	}
	t, _ := time.Parse(store.DayLayout, latest)
	from := t.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
	rows, err := env.Store.CFDailyRange(ctx, env.Site.ID, from, latest)
	if err != nil {
		return nil, err
	}
	var reqs, cached, uniques, threats, s4xx, s5xx int64
	for _, r := range rows {
		reqs += r.Requests
		cached += r.CachedRequests
		uniques += r.Uniques
		threats += r.Threats
		s4xx += r.Status4xx
		s5xx += r.Status5xx
	}
	hitRate := 0.0
	rate5xx := 0.0
	if reqs > 0 {
		hitRate = round(float64(cached)/float64(reqs)*100, 1)
		rate5xx = round(float64(s5xx)/float64(reqs)*100, 3)
	}
	card := &Card{
		Type:    "table",
		Columns: []any{"指标", "数值"},
		Rows: [][]any{
			{"总请求", reqs},
			{"缓存命中率", fmt.Sprintf("%.1f%%", hitRate)},
			{"独立访客(按日合计)", uniques},
			{"4xx / 5xx", fmt.Sprintf("%d / %d (%.3f%%)", s4xx, s5xx, rate5xx)},
			{"威胁拦截", threats},
		},
		Note: fmt.Sprintf("Cloudflare Free（%s · %s 至 %s，本机缓存）", env.Site.CFZoneName, from, latest),
	}
	res := map[string]any{
		"source":       "Cloudflare Free（本机）",
		"zone":         env.Site.CFZoneName,
		"from":         from,
		"to":           latest,
		"requests":     reqs,
		"cacheHitPct":  hitRate,
		"uniques":      uniques,
		"status4xx":    s4xx,
		"status5xx":    s5xx,
		"rate5xxPct":   rate5xx,
		"threats":      threats,
		"dailySamples": rows,
	}
	return &Result{Text: fitJSON(res, func() bool { return false }), Card: card}, nil
}

func runSiteFullBrief(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	env, err := forSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	days := portfolioDays(args)
	brief := map[string]any{
		"site": env.Site.Host,
		"days": days,
	}
	card := &Card{
		Type:    "table",
		Title:   fmt.Sprintf("%s · 全链路站点快照（%d 天）", env.Site.Host, days),
		Columns: []any{"环节", "关键指标"},
	}

	// 1. Search Acquisition (GSC)
	if latest, err := env.Store.LatestDay(ctx, env.Site.ID, "gsc", "date"); err == nil && latest != "" {
		t, _ := time.Parse(store.DayLayout, latest)
		from := t.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
		pt := t.AddDate(0, 0, -days)
		pf := pt.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
		curDaily, _ := env.Store.GSCDaily(ctx, env.Site.ID, from, latest)
		prevDaily, _ := env.Store.GSCDaily(ctx, env.Site.ID, pf, pt.Format(store.DayLayout))
		sumGSC := func(pts []store.DayPoint) (clicks, imps, ctr float64) {
			for _, p := range pts {
				clicks += p.Clicks
				imps += p.Impressions
			}
			if imps > 0 {
				ctr = clicks / imps
			}
			return
		}
		curClicks, curImps, curCTR := sumGSC(curDaily)
		prevClicks, prevImps, _ := sumGSC(prevDaily)
		brief["acquisition"] = map[string]any{
			"from": from, "to": latest,
			"clicks": curClicks, "prevClicks": prevClicks,
			"impressions": curImps, "prevImpressions": prevImps,
			"ctrPct": round(curCTR*100, 2),
		}
		card.Rows = append(card.Rows, []any{"搜索获客 (GSC)", fmt.Sprintf("点击 %.0f（上期 %.0f）· 展示 %.0f · CTR %.2f%%", curClicks, prevClicks, curImps, curCTR*100)})
	}

	// 2. Retention & Dwell Time (GA4)
	if latest, err := env.Store.LatestDay(ctx, env.Site.ID, "ga", "date"); err == nil && latest != "" {
		t, _ := time.Parse(store.DayLayout, latest)
		from := t.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
		pt := t.AddDate(0, 0, -days)
		pf := pt.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
		cur, _ := env.Store.GATotals(ctx, env.Site.ID, from, latest)
		avgDwell, engRate, bounceRate := 0.0, 0.0, 0.0
		if cur.Sessions > 0 {
			avgDwell = cur.EngagementSeconds / cur.Sessions
			engRate = cur.EngagedSessions / cur.Sessions
			bounceRate = math.Max(0, math.Min(1, 1-engRate))
		}
		lowDwell, _ := env.Store.LowDwellLandings(ctx, env.Site.ID, from, latest, pf, pt.Format(store.DayLayout), 5)
		brief["retention"] = map[string]any{
			"from": from, "to": latest,
			"sessions": cur.Sessions, "avgEngagementSec": round(avgDwell, 1),
			"engagementRatePct": round(engRate*100, 1), "bounceRatePct": round(bounceRate*100, 1),
			"lowDwellLandings": lowDwell,
		}
		card.Rows = append(card.Rows, []any{"站内留存 (GA4)", fmt.Sprintf("会话 %.0f · 平均停留 %.0f 秒 · 互动率 %.1f%% · 跳出率 %.1f%%", cur.Sessions, avgDwell, engRate*100, bounceRate*100)})
	}

	// 3. Performance (PageSpeed / CrUX mobile)
	if reps, err := env.Store.LatestPSIReports(ctx, env.Site.ID, "mobile"); err == nil && len(reps) > 0 {
		brief["performance"] = reps
		top := reps[0]
		lcp := top.CrUXLCPMs
		if lcp <= 0 {
			lcp = top.LCPMs
		}
		card.Rows = append(card.Rows, []any{"首屏性能 (PSI 移动)", fmt.Sprintf("性能分 %d · LCP %.2fs · TTFB %.0fms（已测 %d 页）", top.PerfScore, lcp/1000, top.TTFBMs, len(reps))})
	}

	// 4. Edge Network (Cloudflare Free)
	if env.Site.CFZoneID != "" {
		if latest, err := env.Store.LatestCFDay(ctx, env.Site.ID); err == nil && latest != "" {
			t, _ := time.Parse(store.DayLayout, latest)
			from := t.AddDate(0, 0, -(days - 1)).Format(store.DayLayout)
			if rows, err := env.Store.CFDailyRange(ctx, env.Site.ID, from, latest); err == nil && len(rows) > 0 {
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
					hitPct = round(float64(cached)/float64(reqs)*100, 1)
					r4xx = round(float64(s4xx)/float64(reqs)*100, 2)
					r5xx = round(float64(s5xx)/float64(reqs)*100, 3)
				}
				brief["edge"] = map[string]any{
					"zone": env.Site.CFZoneName, "from": from, "to": latest,
					"requests": reqs, "cacheHitPct": hitPct, "uniques": uniques,
					"status4xx": s4xx, "rate4xxPct": r4xx,
					"status5xx": s5xx, "rate5xxPct": r5xx, "threats": threats,
				}
				card.Rows = append(card.Rows, []any{"边缘网络 (Cloudflare)", fmt.Sprintf("请求 %d · 缓存命中 %.1f%% · 4xx %d (%.1f%%) · 5xx %d", reqs, hitPct, s4xx, r4xx, s5xx)})
			}
		}
	}

	// 5. Technical Health
	if crawl, err := env.Store.LatestCrawl(ctx, env.Site.ID); err == nil && crawl.ID > 0 {
		brief["health"] = map[string]any{"score": crawl.Score, "p0": crawl.P0, "p1": crawl.P1, "p2": crawl.P2, "pages": crawl.Pages}
		card.Rows = append(card.Rows, []any{"技术体检", fmt.Sprintf("健康分 %d · P0 %d / P1 %d / P2 %d（%d 页）", crawl.Score, crawl.P0, crawl.P1, crawl.P2, crawl.Pages)})
	}

	card.Note = "全链路本机快照（Cloudflare → PageSpeed → GSC → GA4 → 体检）"
	return &Result{Text: fitJSON(brief, func() bool { return false }), Card: card}, nil
}
