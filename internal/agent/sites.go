// SPDX-License-Identifier: AGPL-3.0-or-later
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// Cross-site analysis (plan 12, M5): every local data tool takes an
// optional site (a host); the session's site is only the default, and a
// session without a site reads whichever site the model names.

const siteParamSchema = `{"type":"string","description":"要查的站点域名（本机已添加的站点，如 example.com）；不给就查本会话的站点"}`

// withSiteParam adds the optional site parameter to every tool and puts
// the site in front of the label's subject when it is given.
func withSiteParam(tools []*Tool) []*Tool {
	for _, t := range tools {
		var p map[string]any
		if err := json.Unmarshal(t.Params, &p); err != nil {
			panic("agent: bad params of " + t.Name)
		}
		props, _ := p["properties"].(map[string]any)
		if props == nil {
			props = map[string]any{}
		}
		props["site"] = json.RawMessage(siteParamSchema)
		p["properties"] = props
		raw, err := json.Marshal(p)
		if err != nil {
			panic("agent: params of " + t.Name)
		}
		t.Params = raw
		inner := t.Subject
		t.Subject = func(a map[string]any) string {
			s := ""
			if inner != nil {
				s = strings.TrimSpace(inner(a))
			}
			if site := argString(a, "site"); site != "" {
				return strings.TrimSpace(site + " " + s)
			}
			return s
		}
	}
	return tools
}

// targetSite is the site a local data tool reads: the site argument (one
// of the local sites, by host) when given, otherwise the session's site.
func targetSite(ctx context.Context, env *Env, args map[string]any) (store.Site, error) {
	want := argString(args, "site")
	if want == "" {
		if env.Site.ID != 0 {
			return env.Site, nil
		}
		sites, err := env.Store.Sites(ctx)
		if err != nil {
			return store.Site{}, err
		}
		if len(sites) == 0 {
			return store.Site{}, errors.New("这个会话没有选站点，本机也还没有添加站点")
		}
		return store.Site{}, fmt.Errorf("这个会话没有选站点：用参数 site 指定要查的站点（本机的站点：%s）", hostList(sites))
	}
	sites, err := env.Store.Sites(ctx)
	if err != nil {
		return store.Site{}, err
	}
	exact := strings.ToLower(want)
	if h, err := store.NormalizeHost(want); err == nil {
		exact = h
	}
	var loose []store.Site
	for _, s := range sites {
		if s.Host == exact {
			return s, nil
		}
		if hostOf(s.Host) == hostOf(want) {
			loose = append(loose, s)
		}
	}
	switch {
	case len(loose) == 1:
		return loose[0], nil
	case len(loose) > 1:
		return store.Site{}, fmt.Errorf("有多个站点对应「%s」：%s，用完整的域名", want, hostList(loose))
	case len(sites) == 0:
		return store.Site{}, fmt.Errorf("本机没有站点「%s」，本机也还没有添加站点", want)
	default:
		return store.Site{}, fmt.Errorf("本机没有站点「%s」。本机的站点：%s", want, hostList(sites))
	}
}

// forSite is env reading the target site (see targetSite).
func forSite(ctx context.Context, env *Env, args map[string]any) (*Env, error) {
	site, err := targetSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	if site.ID == env.Site.ID {
		return env, nil
	}
	e := *env
	e.Site = site
	return &e, nil
}

func hostList(sites []store.Site) string {
	hosts := make([]string, len(sites))
	for i, s := range sites {
		hosts[i] = s.Host
	}
	return strings.Join(hosts, "、")
}

// Portfolio is the 全部站点 table (app.PortfolioService, adapted by
// app.AgentPortfolio in main.go).
type Portfolio interface {
	Portfolio(ctx context.Context, days int) (PortfolioTable, error)
}

// PortfolioTable is every site's numbers for the last Days days, each
// source ending at its day in Ends for every site that is not behind (see
// PortfolioSource.Behind). Nil numbers: the source is not bound or has no
// data.
type PortfolioTable struct {
	Days int
	Ends []PortfolioEnd
	Rows []PortfolioRow
}

// PortfolioEnd is the common end day of a source's numbers.
type PortfolioEnd struct {
	Source, Label, Day string
}

// PortfolioRow is one site of the table.
type PortfolioRow struct {
	Host                                   string
	Clicks, PrevClicks                     *float64
	Impressions, PrevImpressions           *float64
	Sessions, AvgEngagementSeconds         *float64
	EngagementRate, BingClicks             *float64
	Health                                 *int
	NewUsers, ActiveUsers, Errors, Rate5xx *float64
	Sources                                []PortfolioSource
}

// PortfolioSource is a bound source: its sync state and newest day ("" none).
// Behind: the site's newest day is more than 3 days before the latest
// site's, so its numbers end at its own newest day, not the common one.
type PortfolioSource struct {
	Source, Label, State, NewestDay string
	Behind                          bool
}

func sitesTools() []*Tool {
	return []*Tool{{
		Name: "sites_overview", Label: "全部站点", Kind: KindLocal,
		Description: "免费，本机数据。本机所有站点并排的数字：GSC 点击和展示（带上期）、GA4 会话、Bing 点击、健康分、产品数据的新增用户、活跃用户、当前版本错误数、5xx 比例，" +
			"以及每个数据源的同步状态和数据最新到哪天。每个数据源所有站点截止到同一天（ends）往前算 days 天；比别的站点落后超过 3 天的站点标 behind，按它自己最新的一天算；null 表示没有绑定或还没有数据（不是 0）。跨站点比较、找出要先看哪个站点时先用它，再用其他本机数据工具的 site 参数深入单个站点。",
		Params:  schema(`{"type":"object","properties":{"days":{"type":"integer","enum":[7,28,90],"description":"最近多少天，默认 28"}}}`),
		Subject: func(a map[string]any) string { return fmt.Sprintf("%d 天", portfolioDays(a)) },
		Run:     runSitesOverview,
	}}
}

func portfolioDays(args map[string]any) int {
	switch d := argInt(args, "days", 28, 1, 400); d {
	case 7, 90:
		return d
	default:
		return 28
	}
}

func runSitesOverview(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	if env.Portfolio == nil {
		return nil, errors.New("全部站点的总览不可用")
	}
	days := portfolioDays(args)
	tab, err := env.Portfolio.Portfolio(ctx, days)
	if err != nil {
		return nil, err
	}
	type source struct {
		Source    string `json:"source"`
		State     string `json:"state,omitempty"`
		NewestDay string `json:"newestDay"`
		Behind    bool   `json:"behind,omitempty"`
	}
	type end struct {
		Source string `json:"source"`
		Day    string `json:"day"`
	}
	type row struct {
		Site                 string   `json:"site"`
		Clicks               *float64 `json:"clicks"`
		PrevClicks           *float64 `json:"prevClicks"`
		Impressions          *float64 `json:"impressions"`
		PrevImpressions      *float64 `json:"prevImpressions"`
		Sessions             *float64 `json:"ga4Sessions"`
		AvgEngagementSeconds *float64 `json:"ga4AvgEngagementSeconds,omitempty"`
		EngagementRate       *float64 `json:"ga4EngagementRate,omitempty"`
		BingClicks           *float64 `json:"bingClicks"`
		Health               *int     `json:"healthScore"`
		NewUsers             *float64 `json:"newUsers"`
		ActiveUsers          *float64 `json:"activeUsers"`
		Errors               *float64 `json:"errorsCurrentRelease"`
		Rate5xx              *float64 `json:"rate5xx"`
		Sources              []source `json:"sources"`
	}
	rows := []row{}
	card := &Card{Type: "table", Title: fmt.Sprintf("全部站点 · %d 天", tab.Days),
		Columns: []any{"站点", "GSC 点击", "GSC 展示", "GA4 会话", "Bing 点击", "健康分", "新增用户", "错误"}}
	cell := func(v *float64) any {
		if v == nil {
			return "—"
		}
		return round(*v, 0)
	}
	ends, endText := []end{}, []string{}
	for _, e := range tab.Ends {
		ends = append(ends, end{Source: e.Source, Day: e.Day})
		endText = append(endText, e.Label+" "+e.Day)
	}
	behind := 0
	for _, r := range tab.Rows {
		o := row{Site: r.Host, Clicks: r.Clicks, PrevClicks: r.PrevClicks, Impressions: r.Impressions, PrevImpressions: r.PrevImpressions,
			Sessions: r.Sessions, AvgEngagementSeconds: r.AvgEngagementSeconds, EngagementRate: r.EngagementRate, BingClicks: r.BingClicks, Health: r.Health, NewUsers: r.NewUsers, ActiveUsers: r.ActiveUsers, Errors: r.Errors, Sources: []source{}}
		if r.Rate5xx != nil {
			v := round(*r.Rate5xx, 4)
			o.Rate5xx = &v
		}
		for _, s := range r.Sources {
			o.Sources = append(o.Sources, source{Source: s.Source, State: s.State, NewestDay: s.NewestDay, Behind: s.Behind})
			if s.Behind {
				behind++
			}
		}
		rows = append(rows, o)
		if len(card.Rows) < 20 {
			health := any("—")
			if r.Health != nil {
				health = *r.Health
			}
			card.Rows = append(card.Rows, []any{r.Host, cell(r.Clicks), cell(r.Impressions), cell(r.Sessions), cell(r.BingClicks), health, cell(r.NewUsers), cell(r.Errors)})
		}
	}
	card.Note = fmt.Sprintf("本机数据 · %d 个站点 · %d 天", len(rows), tab.Days)
	if len(endText) > 0 {
		card.Note += " · 截至 " + strings.Join(endText, "、")
	}
	if behind > 0 {
		card.Note += " · 数据落后的站点按自己最新的一天算"
	}
	card.Note += "；— 表示没有绑定或没有数据"
	res := map[string]any{"source": "全部站点（本机数据）", "days": tab.Days, "ends": ends,
		"note": "每个数据源所有站点都截止到 ends 里的那一天往前算 days 天，prev* 是之前同样长度的时段；sources 里 behind=true 的站点这个数据源比别的站点落后超过 3 天，它这个来源的数字按它自己的 newestDay 往前算，和别的站点不是同一段日子，不要直接比较或相加。" +
			"null = 没有绑定或还没有数据，不是 0。activeUsers 是去重人数，rate5xx 是 0–1 的比例，都不能跨站点相加。" +
			"errorsCurrentRelease 是这段时间里、当前版本仍在发生的错误的次数，没有上期数可比。",
		"rows": rows}
	return &Result{Text: fitRows(res, &rows), Card: card}, nil
}
