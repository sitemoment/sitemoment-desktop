// SPDX-License-Identifier: AGPL-3.0-or-later
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sitemoment/sitemoment-desktop/internal/mxdp"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// Product reads what the product data tools do not keep in the local
// database (app.AgentProduct over app.ProductService, wired in main.go).
type Product interface {
	// ErrorDetail reads one error group with its latest samples and stacks
	// live from the site's product.
	ErrorDetail(ctx context.Context, siteID int64, id string) (ProductErrorDetail, error)
}

// ProductErrorDetail is an error group read live from the product.
type ProductErrorDetail struct {
	Error   store.MXDPErrorStat
	Samples []ProductErrorSample
}

// ProductErrorSample is one recent occurrence of an error group.
type ProductErrorSample struct {
	OccurredAt                     int64
	Release, Message, Stack, Route string
	Path                           string
	Status                         int
	Platform, Browser, OS          string
}

// Personal data rule (plan 12, decision 5): the product data tools return
// sums, event titles and the product's opaque person ids. They never read
// the stored people's names, identities or attributes; event bodies only
// when the model asks for them (bodyCap runes each). Free text that comes
// from the product (titles, bodies, error messages, paths, person ids) has
// e-mail addresses and phone-like numbers masked; stacks only e-mail
// addresses (see scrubStack). Request paths of error samples are replaced
// by their route template when there is one.
const bodyCap = 500

var (
	emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)*\.[A-Za-z]{2,}`)
	// phonePattern is a candidate phone number: digit groups joined by
	// single spaces or dashes, every group after the first at least 3
	// digits long (so dates and times like 2026-11-20 12:30 do not match).
	// maskPhones keeps only candidates of 7+ digits that stand alone.
	phonePattern = regexp.MustCompile(`\+?\d+(?:[ \-]\d{3,})*`)
)

// scrub masks e-mail addresses and phone-like numbers in s and caps it at
// n runes.
func scrub(s string, n int) string {
	return truncateRunes(maskPhones(emailPattern.ReplaceAllString(s, "[邮箱已隐去]")), n)
}

// scrubStack masks e-mail addresses in a stack trace and caps it at n
// runes. The phone rule is left out: in stacks, runs of 7+ digits are
// column numbers of minified scripts (app.js:1:1234567), goroutine ids and
// the like, which the analysis needs, while phone numbers hardly occur.
func scrubStack(s string, n int) string {
	return truncateRunes(emailPattern.ReplaceAllString(s, "[邮箱已隐去]"), n)
}

// maskPhones replaces runs of 7 or more digits (an optional leading "+",
// single spaces or dashes between groups) with [号码已隐去]. A run glued to
// a letter, digit, "_", "." or "-word" on either side is part of something
// else (an id, a hex string, a decimal, a duration like 1500000ms) and is
// kept, and so is an 8-digit run that is a valid date (20261120). Shorter
// numbers (line numbers, status codes, short ids, durations) never match.
func maskPhones(s string) string {
	idx := phonePattern.FindAllStringIndex(s, -1)
	if idx == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range idx {
		start, end := m[0], m[1]
		run := s[start:end]
		digits := 0
		for _, r := range run {
			if r >= '0' && r <= '9' {
				digits++
			}
		}
		if digits < 7 || glued(s, start, end) || isDateDigits(run) {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString("[号码已隐去]")
		last = end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// glued reports whether s[start:end] is attached to a surrounding token.
func glued(s string, start, end int) bool {
	if start > 0 {
		c := s[start-1]
		if wordByte(c) || c == '.' || c == '+' {
			return true
		}
		if c == '-' && start > 1 && wordByte(s[start-2]) {
			return true
		}
	}
	if end < len(s) {
		c := s[end]
		if wordByte(c) {
			return true
		}
		if (c == '.' || c == ',') && end+1 < len(s) && s[end+1] >= '0' && s[end+1] <= '9' {
			return true
		}
	}
	return false
}

// isDateDigits reports whether run is exactly 8 digits forming a valid
// day YYYYMMDD of 1970–2099 (MXDP day numbers, dates in messages).
func isDateDigits(run string) bool {
	if len(run) != 8 || strings.ContainsAny(run, "+ -") {
		return false
	}
	t, err := time.Parse("20060102", run)
	return err == nil && t.Year() >= 1970 && t.Year() <= 2099
}

// samplePath is what the model gets of an error sample's request: the
// route template of the sample or its group when there is one; otherwise
// the concrete path without query string or fragment, scrubbed.
func samplePath(route, groupRoute, path string) (outRoute, outPath string) {
	if r := orDefault(route, groupRoute); r != "" {
		return scrub(r, 200), ""
	}
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	return "", scrub(path, 200)
}

// personMask masks, in event titles and bodies, the display names and
// identity values (e-mail, phone, handles) of the people the events belong
// to: products sometimes put them in the text. They are read here only to
// be masked; nothing from the people table goes into a tool result.
func personMask(ctx context.Context, env *Env, siteID int64, personIDs []string) (func(string) string, error) {
	var olds []string
	seen := map[string]bool{}
	for _, id := range personIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		p, err := env.Store.MXDPPerson(ctx, siteID, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		vals := []string{p.DisplayName}
		var d struct {
			Identities []struct {
				Value string `json:"value"`
			} `json:"identities"`
		}
		if json.Unmarshal([]byte(p.Data), &d) == nil {
			for _, x := range d.Identities {
				vals = append(vals, x.Value)
			}
		}
		for _, v := range vals {
			if v = strings.TrimSpace(v); maskable(v) {
				olds = append(olds, v)
			}
		}
	}
	if len(olds) == 0 {
		return func(s string) string { return s }, nil
	}
	// Longest first, so a name inside an e-mail address does not split it.
	sort.Slice(olds, func(i, j int) bool { return len(olds[i]) > len(olds[j]) })
	quoted := make([]string, len(olds))
	for i, v := range olds {
		quoted[i] = regexp.QuoteMeta(v)
	}
	re, err := regexp.Compile("(?i)" + strings.Join(quoted, "|"))
	if err != nil {
		return nil, err
	}
	return func(s string) string { return re.ReplaceAllString(s, "[用户信息已隐去]") }, nil
}

// maskable reports whether personMask masks v: short ASCII values ("Li",
// "Al") would mangle ordinary words, so ASCII needs 3 runes; a value with
// non-ASCII letters (a two-character Chinese name like 王伟) needs 2.
func maskable(v string) bool {
	n := utf8.RuneCountInString(v)
	for _, r := range v {
		if r >= utf8.RuneSelf && unicode.IsLetter(r) {
			return n >= 2
		}
	}
	return n >= 3
}

const productDays = `"days":{"type":"integer","description":"最近多少天（以本机产品数据最新的一天为准），1–400，默认 28；同时给出前一个同样长度的周期用来对比"}`

// productTools read the product data (MXDP) synced for the session's site
// or the one the site argument names; they are offered only when some site
// has a product data source.
func productTools() []*Tool {
	return withSiteParam([]*Tool{
		{
			Name: "product_overview", Label: "产品概览", Kind: KindLocal,
			Description: "免费，本机数据。站点绑定的产品自己报的数据（MXDP）总览：新增用户、活跃用户、本期内当前版本仍在发生的错误的次数和种类、请求数和 5xx 比例、AI 调用和失败，" +
				"大多带上一个同样长度周期的数（当前版本的错误只有本期的数，不和上期比）；还有产品名、当前版本、代码仓库和源码目录、数据最新到哪天、各类事件的次数。看产品数据先用它。",
			Params: schema(`{"type":"object","properties":{` + productDays + `}}`),
			Run:    runProductOverview,
		},
		{
			Name: "product_events", Label: "产品事件", Kind: KindLocal,
			Description: "免费，本机数据。产品报的用户事件（注册、付费、反馈、active_day 每人每天一条等，类型由产品定义）。view：types 按类型汇总次数和人数（默认），" +
				"daily 按天列每种事件的次数和每天新增用户（可用 type 只看一种），recent 列最近的事件标题（不受 days 限制）。用户只有产品内部编号，没有姓名和联系方式；" +
				"recent 时 withBody=true 才带正文（每条最多 500 字）：只有用户明确要看反馈内容时才设。",
			Params: schema(`{"type":"object","properties":{"view":{"type":"string","enum":["types","daily","recent"],"description":"默认 types"},` +
				`"type":{"type":"string","description":"只看这种事件（daily、recent）"},` + productDays + `,` +
				`"limit":{"type":"integer","description":"recent 最多返回多少条，默认 20，最多 100"},"withBody":{"type":"boolean","description":"recent 时带上事件正文（每条最多 500 字），默认不带"}}}`),
			Subject: func(a map[string]any) string {
				return orDefault(argString(a, "view"), "types") + " " + argString(a, "type")
			},
			Run: runProductEvents,
		},
		{
			Name: "product_errors", Label: "产品错误", Kind: KindLocal,
			Description: "免费。产品报的错误（按错误归组）：默认只列当前版本里仍在发生的，按这段时间的次数排序，带代码位置（文件:行号，相对产品的源码目录）、" +
				"首次和最近出现的版本。给 id 时从产品实时读取这个错误最近的样本和调用栈（要联网）。allReleases=true 列所有版本。",
			Params: schema(`{"type":"object","properties":{"id":{"type":"string","description":"错误 id：给了就只看这一个的样本和调用栈"},` +
				`"allReleases":{"type":"boolean","description":"列所有版本的错误，默认只列当前版本仍在发生的"},` + productDays + `,` +
				`"limit":{"type":"integer","description":"最多返回多少个，默认 20，最多 100"}}}`),
			Subject: subject("id"),
			Run:     runProductErrors,
		},
		{
			Name: "product_requests", Label: "产品接口", Kind: KindLocal,
			Description: "免费，本机数据。产品报的接口统计：全部请求数、4xx、5xx（带上期），以及按接口排序的列表——orderBy=5xx 按 5xx 次数（默认），p95 按耗时；" +
				"每个接口带上期的请求数、5xx 和 p95，用来找变慢或开始报错的接口。产品只按天报耗时，多天的 p95 是按请求数加权的平均。",
			Params: schema(`{"type":"object","properties":{"orderBy":{"type":"string","enum":["5xx","p95"],"description":"默认 5xx"},` + productDays + `,` +
				`"limit":{"type":"integer","description":"最多返回多少个接口，默认 20，最多 100"}}}`),
			Subject: subject("orderBy"),
			Run:     runProductRequests,
		},
		{
			Name: "product_ai", Label: "产品 AI 调用", Kind: KindLocal,
			Description: "免费，本机数据。产品报的 AI 调用，按线路（类型、逻辑模型、凭据、上游模型）汇总：调用、失败、重试、失败率、耗时、token、图片数，带上期的调用和失败。",
			Params:      schema(`{"type":"object","properties":{` + productDays + `}}`),
			Run:         runProductAI,
		},
	})
}

// productSite is the site the product data tools read (targetSite), which
// must have a product data source.
func productSite(ctx context.Context, env *Env, args map[string]any) (store.Site, error) {
	site, err := targetSite(ctx, env, args)
	if err != nil {
		return store.Site{}, err
	}
	if site.MXDPBase == "" {
		var others []store.Site
		if sites, err := env.Store.Sites(ctx); err == nil {
			for _, s := range sites {
				if s.MXDPBase != "" {
					others = append(others, s)
				}
			}
		}
		if len(others) == 0 {
			return store.Site{}, fmt.Errorf("站点 %s 没有绑定产品数据（MXDP）", site.Host)
		}
		return store.Site{}, fmt.Errorf("站点 %s 没有绑定产品数据（MXDP）；绑定了产品数据的站点：%s", site.Host, hostList(others))
	}
	return site, nil
}

// productSpan is a product data window: the last days days ending at the
// newest day of the site's product data, and the same-length period before.
type productSpan struct {
	Latest, From, To, PrevFrom, PrevTo string
}

func productWindow(ctx context.Context, env *Env, site store.Site, args map[string]any) (productSpan, error) {
	latest, err := env.Store.MXDPLatestDay(ctx, site.ID)
	if err != nil {
		return productSpan{}, err
	}
	if latest == "" {
		return productSpan{}, errors.New("这个站点在本机还没有产品数据（刚绑定或还没同步完）")
	}
	t, err := time.Parse(store.DayLayout, latest)
	if err != nil {
		return productSpan{}, err
	}
	days := argInt(args, "days", 28, 1, 400)
	f := t.AddDate(0, 0, -(days - 1))
	pt := f.AddDate(0, 0, -1)
	pf := pt.AddDate(0, 0, -(days - 1))
	d := func(x time.Time) string { return x.Format(store.DayLayout) }
	return productSpan{Latest: latest, From: d(f), To: d(t), PrevFrom: d(pf), PrevTo: d(pt)}, nil
}

// product is the site's manifest snapshot (zero when there is none yet).
func product(ctx context.Context, env *Env, siteID int64) (store.MXDPProduct, error) {
	p, err := env.Store.MXDPProduct(ctx, siteID)
	if errors.Is(err, store.ErrNotFound) {
		return store.MXDPProduct{}, nil
	}
	return p, err
}

// productDayStart is the Unix time a day starts in the product's timezone
// (UTC when unknown).
func productDayStart(day, tz string) int64 {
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

func eventTypeInfo(p store.MXDPProduct) map[string]string {
	out := map[string]string{}
	var m mxdp.Manifest
	if json.Unmarshal([]byte(p.Manifest), &m) != nil {
		return out
	}
	for _, t := range m.EventTypes {
		out[t.Type] = truncateRunes(t.Description, 200)
	}
	return out
}

func productNote(p store.MXDPProduct, w productSpan) string {
	name := orDefault(p.Name, "产品数据")
	return fmt.Sprintf("%s · 产品数据（本机） · %s 至 %s", name, w.From, w.To)
}

func timeText(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).Format("2006-01-02 15:04")
}

func pct(v float64) string { return fmt.Sprintf("%.2f%%", v*100) }

func ratio(a, b int64) float64 {
	if b <= 0 {
		return 0
	}
	return round(float64(a)/float64(b), 4)
}

func runProductOverview(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	site, err := productSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	w, err := productWindow(ctx, env, site, args)
	if err != nil {
		return nil, err
	}
	p, err := product(ctx, env, site.ID)
	if err != nil {
		return nil, err
	}
	counts, err := env.Store.MXDPCounts(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	// Request and AI days older than what is stored (pruned, or never
	// served to a newly bound product) are no data, not zeros.
	first, err := env.Store.MXDPFirstDays(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	type metric struct {
		Key     string  `json:"key"`
		Name    string  `json:"name"`
		Current float64 `json:"current"`
		// Previous is omitted when there is nothing to compare with.
		Previous *float64 `json:"previous,omitempty"`
		Unit     string   `json:"unit,omitempty"`
	}
	metrics := []metric{}
	add := func(key, name string, cur, prev float64, unit string) {
		metrics = append(metrics, metric{key, name, cur, &prev, unit})
	}
	addCurrent := func(key, name string, cur float64, unit string) {
		metrics = append(metrics, metric{Key: key, Name: name, Current: cur, Unit: unit})
	}
	pair := func(get func(ctx context.Context, siteID int64, from, to string) (int64, error)) (int64, int64, error) {
		c, err := get(ctx, site.ID, w.From, w.To)
		if err != nil {
			return 0, 0, err
		}
		pr, err := get(ctx, site.ID, w.PrevFrom, w.PrevTo)
		return c, pr, err
	}

	if counts.People > 0 {
		c, pr, err := pair(env.Store.MXDPNewPeople)
		if err != nil {
			return nil, err
		}
		add("newPeople", "新增用户", float64(c), float64(pr), "")
	}
	if has, err := env.Store.MXDPHasActiveDays(ctx, site.ID); err != nil {
		return nil, err
	} else if has {
		c, pr, err := pair(env.Store.MXDPActivePeople)
		if err != nil {
			return nil, err
		}
		add("activePeople", "活跃用户（去重）", float64(c), float64(pr), "")
	}
	if counts.Errors > 0 && p.CurrentRelease != "" {
		// Occurrences in the window of the error groups still happening in
		// the current release, and how many such groups occurred. Per-day
		// counts are not per release, so the period before would mostly
		// count older releases: these two carry no previous value.
		pts, err := env.Store.MXDPErrorDaily(ctx, site.ID, p.CurrentRelease, w.From, w.To)
		if err != nil {
			return nil, err
		}
		c := 0.0
		for _, x := range pts {
			c += x.Value
		}
		es, err := env.Store.MXDPErrors(ctx, store.MXDPErrorQuery{SiteID: site.ID, Release: p.CurrentRelease, From: w.From, To: w.To,
			Since: productDayStart(w.From, p.Timezone), Limit: 500})
		if err != nil {
			return nil, err
		}
		addCurrent("errorsCurrentRelease", "本期内当前版本仍在发生的错误的次数", c, "")
		addCurrent("errorGroupsCurrentRelease", "当前版本仍在发生的错误种类（本期出现过的）", float64(len(es)), "")
	}
	if counts.Requests > 0 {
		c, err := env.Store.MXDPRequestTotals(ctx, site.ID, w.From, w.To)
		if err != nil {
			return nil, err
		}
		if store.MXDPCovers(first.Requests, w.PrevFrom) {
			pr, err := env.Store.MXDPRequestTotals(ctx, site.ID, w.PrevFrom, w.PrevTo)
			if err != nil {
				return nil, err
			}
			add("requests", "请求数", float64(c.Total), float64(pr.Total), "")
			add("status5xx", "5xx 次数", float64(c.Status5xx), float64(pr.Status5xx), "")
			add("rate5xx", "5xx 比例", ratio(c.Status5xx, c.Total), ratio(pr.Status5xx, pr.Total), "ratio")
		} else {
			addCurrent("requests", "请求数", float64(c.Total), "")
			addCurrent("status5xx", "5xx 次数", float64(c.Status5xx), "")
			addCurrent("rate5xx", "5xx 比例", ratio(c.Status5xx, c.Total), "ratio")
		}
	}
	if counts.AI > 0 {
		sum := func(from, to string) (calls, fails, retried int64, err error) {
			rs, err := env.Store.MXDPAIRoutes(ctx, site.ID, from, to)
			for _, r := range rs {
				calls, fails, retried = calls+r.Calls, fails+r.Failures, retried+r.Retried
			}
			return calls, fails, retried, err
		}
		cc, cf, cr, err := sum(w.From, w.To)
		if err != nil {
			return nil, err
		}
		if store.MXDPCovers(first.AI, w.PrevFrom) {
			pc, pf, prr, err := sum(w.PrevFrom, w.PrevTo)
			if err != nil {
				return nil, err
			}
			add("aiCalls", "AI 调用", float64(cc), float64(pc), "")
			add("aiFailures", "AI 失败", float64(cf), float64(pf), "")
			add("aiRetried", "AI 重试", float64(cr), float64(prr), "")
			add("aiFailureRate", "AI 失败率", ratio(cf, cc), ratio(pf, pc), "ratio")
		} else {
			addCurrent("aiCalls", "AI 调用", float64(cc), "")
			addCurrent("aiFailures", "AI 失败", float64(cf), "")
			addCurrent("aiRetried", "AI 重试", float64(cr), "")
			addCurrent("aiFailureRate", "AI 失败率", ratio(cf, cc), "ratio")
		}
	}

	type eventType struct {
		Type        string `json:"type"`
		Description string `json:"description,omitempty"`
		Events      int64  `json:"events"`
		People      int64  `json:"people"`
		PrevEvents  int64  `json:"prevEvents"`
	}
	events := []eventType{}
	if counts.Events > 0 {
		cur, err := env.Store.MXDPEventTypes(ctx, site.ID, w.From, w.To)
		if err != nil {
			return nil, err
		}
		prev, err := env.Store.MXDPEventTypes(ctx, site.ID, w.PrevFrom, w.PrevTo)
		if err != nil {
			return nil, err
		}
		pm := map[string]int64{}
		for _, t := range prev {
			pm[t.Type] = t.Events
		}
		desc := eventTypeInfo(p)
		for _, t := range cur {
			if len(events) == 30 {
				break
			}
			events = append(events, eventType{t.Type, desc[t.Type], t.Events, t.People, pm[t.Type]})
		}
	}

	card := &Card{Type: "table", Title: "产品概览：" + orDefault(p.Name, site.Host), Columns: []any{"指标", "本期", "上期"}}
	for _, m := range metrics {
		c, pr := any(m.Current), any("—")
		if m.Previous != nil {
			pr = *m.Previous
		}
		if m.Unit == "ratio" {
			c = pct(m.Current)
			if m.Previous != nil {
				pr = pct(*m.Previous)
			}
		}
		card.Rows = append(card.Rows, []any{m.Name, c, pr})
	}
	note := productNote(p, w)
	if p.CurrentRelease != "" {
		note += " · 当前版本 " + p.CurrentRelease
	}
	card.Note = note
	res := map[string]any{
		"source": "产品数据（MXDP，本机同步）",
		"product": map[string]any{"name": p.Name, "url": p.URL, "currentRelease": p.CurrentRelease, "repository": p.Repository,
			"sourceRoot": p.SourceRoot, "timezone": p.Timezone, "scopes": p.Scopes, "fetchedAt": timeText(p.FetchedAt)},
		"latestDay": w.Latest, "from": w.From, "to": w.To, "prevFrom": w.PrevFrom, "prevTo": w.PrevTo,
		"metrics": metrics, "eventTypes": events,
		"note": "日期是产品时区的日期；用户只给汇总数字。没有出现的指标是产品没有提供（token 没有对应权限或产品不报）。" +
			"没有 previous 的指标不和上一周期比：当前版本的错误次数和种类只算本期（每天的次数不分版本，上一周期大多是旧版本的错误）；" +
			"请求和 AI 在本机没有覆盖整个上一周期的数据时（超过 400 天已清理，或刚绑定的产品没有那么早的数据）也没有 previous，这不是 0。",
	}
	return &Result{Text: jsonText(res), Card: card}, nil
}

func runProductEvents(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	site, err := productSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	p, err := product(ctx, env, site.ID)
	if err != nil {
		return nil, err
	}
	typ := argString(args, "type")
	switch view := orDefault(argString(args, "view"), "types"); view {
	case "recent":
		return productRecentEvents(ctx, env, site, p, typ, args)
	case "daily":
		w, err := productWindow(ctx, env, site, args)
		if err != nil {
			return nil, err
		}
		days, err := env.Store.MXDPEventDays(ctx, site.ID, w.From, w.To)
		if err != nil {
			return nil, err
		}
		rows := []store.MXDPTypeDay{}
		for _, d := range days {
			if typ == "" || d.Type == typ {
				rows = append(rows, d)
			}
		}
		res := map[string]any{"source": "产品数据（MXDP，本机同步）", "view": view, "from": w.From, "to": w.To, "rows": rows}
		if typ == "" {
			signups, err := env.Store.MXDPNewPeopleDaily(ctx, site.ID, w.From, w.To)
			if err != nil {
				return nil, err
			}
			res["newPeopleDaily"] = signups
		}
		card := &Card{Type: "table", Columns: []any{"事件", "日期", "次数"}, Note: productNote(p, w)}
		for _, r := range rows {
			if len(card.Rows) == 20 {
				card.Note += fmt.Sprintf(" · 共 %d 行，显示前 20 行", len(rows))
				break
			}
			card.Rows = append(card.Rows, []any{r.Type, r.Day, r.Events})
		}
		return &Result{Text: fitRows(res, &rows), Card: card}, nil
	case "types":
		w, err := productWindow(ctx, env, site, args)
		if err != nil {
			return nil, err
		}
		cur, err := env.Store.MXDPEventTypes(ctx, site.ID, w.From, w.To)
		if err != nil {
			return nil, err
		}
		prev, err := env.Store.MXDPEventTypes(ctx, site.ID, w.PrevFrom, w.PrevTo)
		if err != nil {
			return nil, err
		}
		pm := map[string]store.MXDPEventTypeStat{}
		for _, t := range prev {
			pm[t.Type] = t
		}
		desc := eventTypeInfo(p)
		type row struct {
			Type        string `json:"type"`
			Description string `json:"description,omitempty"`
			Events      int64  `json:"events"`
			People      int64  `json:"people"`
			PrevEvents  int64  `json:"prevEvents"`
			PrevPeople  int64  `json:"prevPeople"`
		}
		rows := []row{}
		card := &Card{Type: "table", Columns: []any{"事件", "次数", "人数", "上期次数"}, Note: productNote(p, w)}
		for _, t := range cur {
			rows = append(rows, row{t.Type, desc[t.Type], t.Events, t.People, pm[t.Type].Events, pm[t.Type].People})
			if len(card.Rows) < 20 {
				card.Rows = append(card.Rows, []any{t.Type, t.Events, t.People, pm[t.Type].Events})
			}
		}
		res := map[string]any{"source": "产品数据（MXDP，本机同步）", "view": view, "from": w.From, "to": w.To, "prevFrom": w.PrevFrom, "prevTo": w.PrevTo,
			"rows": rows, "note": "人数是这段时间里有这种事件的不同用户数"}
		return &Result{Text: fitRows(res, &rows), Card: card}, nil
	default:
		return nil, errors.New("view 只能是 types、daily 或 recent")
	}
}

func productRecentEvents(ctx context.Context, env *Env, site store.Site, p store.MXDPProduct, typ string, args map[string]any) (*Result, error) {
	evs, err := env.Store.MXDPRecentEvents(ctx, site.ID, typ, argInt(args, "limit", 20, 1, 100))
	if err != nil {
		return nil, err
	}
	withBody := argBool(args, "withBody")
	bodies := map[string]string{}
	ids, people := make([]string, len(evs)), make([]string, len(evs))
	for i, e := range evs {
		ids[i], people[i] = e.ID, e.PersonID
	}
	if withBody && len(evs) > 0 {
		if bodies, err = env.Store.MXDPEventBodies(ctx, site.ID, ids); err != nil {
			return nil, err
		}
	}
	mask, err := personMask(ctx, env, site.ID, people)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID       string `json:"id"`
		PersonID string `json:"personId"`
		Type     string `json:"type"`
		Time     string `json:"time"`
		Day      string `json:"day"`
		Title    string `json:"title"`
		Body     string `json:"body,omitempty"`
	}
	rows := []row{}
	card := &Card{Type: "table", Columns: []any{"时间", "事件", "标题", "用户编号"}}
	for _, e := range evs {
		r := row{ID: e.ID, PersonID: scrub(e.PersonID, 100), Type: e.Type, Time: timeText(e.OccurredAt), Day: e.Day, Title: scrub(mask(e.Title), 200)}
		if b, ok := bodies[e.ID]; ok {
			r.Body = scrub(mask(b), bodyCap-1) // the "…" makes it bodyCap
		}
		rows = append(rows, r)
		if len(card.Rows) < 20 {
			card.Rows = append(card.Rows, []any{r.Time, r.Type, truncateRunes(r.Title, 60), r.PersonID})
		}
	}
	card.Note = orDefault(p.Name, "产品数据") + " · 产品数据（本机） · 最近的事件"
	if withBody {
		card.Note += " · 含正文"
	}
	res := map[string]any{"source": "产品数据（MXDP，本机同步）", "view": "recent", "type": typ, "rows": rows,
		"note": "用户只有产品内部编号；时间是本机时区"}
	return &Result{Text: fitRows(res, &rows), Card: card}, nil
}

func location(file string, line int) string {
	if file == "" {
		return ""
	}
	if line > 0 {
		return file + ":" + strconv.Itoa(line)
	}
	return file
}

func runProductErrors(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	site, err := productSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	p, err := product(ctx, env, site.ID)
	if err != nil {
		return nil, err
	}
	if id := argString(args, "id"); id != "" {
		return productErrorDetail(ctx, env, site, p, id)
	}
	w, err := productWindow(ctx, env, site, args)
	if err != nil {
		return nil, err
	}
	all := argBool(args, "allReleases") || p.CurrentRelease == ""
	q := store.MXDPErrorQuery{SiteID: site.ID, From: w.From, To: w.To, Since: productDayStart(w.From, p.Timezone), Limit: argInt(args, "limit", 20, 1, 100)}
	if !all {
		q.Release = p.CurrentRelease
	}
	errs, err := env.Store.MXDPErrors(ctx, q)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID           string `json:"id"`
		Source       string `json:"source"`
		Level        string `json:"level"`
		Type         string `json:"type"`
		Message      string `json:"message"`
		Location     string `json:"location,omitempty"`
		Function     string `json:"function,omitempty"`
		Route        string `json:"route,omitempty"`
		Recent       int64  `json:"recent"`
		Total        int64  `json:"total"`
		FirstSeen    string `json:"firstSeen"`
		LastSeen     string `json:"lastSeen"`
		FirstRelease string `json:"firstRelease"`
		LastRelease  string `json:"lastRelease"`
	}
	rows := []row{}
	card := &Card{Type: "table", Columns: []any{"错误", "位置", "次数", "最近版本", "最后发生"}}
	for _, e := range errs {
		r := row{ID: e.ID, Source: e.Source, Level: e.Level, Type: e.Type, Message: scrub(e.Message, 300), Location: location(e.File, e.Line),
			Function: e.Function, Route: scrub(e.Route, 200), Recent: e.Recent, Total: e.Total, FirstSeen: timeText(e.FirstSeen), LastSeen: timeText(e.LastSeen),
			FirstRelease: e.FirstRelease, LastRelease: e.LastRelease}
		rows = append(rows, r)
		if len(card.Rows) < 20 {
			card.Rows = append(card.Rows, []any{truncateRunes(r.Message, 60), orDefault(r.Location, "—"), r.Recent, r.LastRelease, r.LastSeen})
		}
	}
	scope := "所有版本"
	if !all {
		scope = "当前版本 " + p.CurrentRelease + " 仍在发生的"
	}
	card.Note = productNote(p, w) + " · " + scope
	res := map[string]any{"source": "产品数据（MXDP，本机同步）", "from": w.From, "to": w.To, "release": p.CurrentRelease, "allReleases": all,
		"repository": p.Repository, "sourceRoot": p.SourceRoot, "rows": rows,
		"note": "recent 是这段时间的次数，total 是产品从首次出现起的累计；location 相对产品仓库里的 sourceRoot；要样本和调用栈时带上 id 再调用"}
	return &Result{Text: fitRows(res, &rows), Card: card}, nil
}

func productErrorDetail(ctx context.Context, env *Env, site store.Site, p store.MXDPProduct, id string) (*Result, error) {
	if env.Product == nil {
		return nil, errors.New("这里不能实时读取错误的样本和调用栈；先用不带 id 的错误列表（位置、次数、版本）分析")
	}
	d, err := env.Product.ErrorDetail(ctx, site.ID, id)
	if err != nil {
		return nil, err
	}
	e := d.Error
	type sample struct {
		Time     string `json:"time"`
		Release  string `json:"release,omitempty"`
		Message  string `json:"message,omitempty"`
		Stack    string `json:"stack,omitempty"`
		Route    string `json:"route,omitempty"`
		Path     string `json:"path,omitempty"`
		Status   int    `json:"status,omitempty"`
		Platform string `json:"platform,omitempty"`
		Browser  string `json:"browser,omitempty"`
		OS       string `json:"os,omitempty"`
	}
	samples := []sample{}
	card := &Card{Type: "table", Title: "错误：" + truncateRunes(scrub(e.Message, 300), 80), Columns: []any{"时间", "版本", "状态", "接口"}}
	for _, s := range d.Samples {
		route, path := samplePath(s.Route, e.Route, s.Path)
		samples = append(samples, sample{Time: timeText(s.OccurredAt), Release: s.Release, Message: scrub(s.Message, 500), Stack: scrubStack(s.Stack, 4000),
			Route: route, Path: path, Status: s.Status, Platform: s.Platform, Browser: s.Browser, OS: s.OS})
		if len(card.Rows) < 20 {
			card.Rows = append(card.Rows, []any{timeText(s.OccurredAt), s.Release, s.Status, truncateRunes(orDefault(route, path), 80)})
		}
	}
	loc := location(e.File, e.Line)
	card.Note = orDefault(p.Name, "产品数据") + " · 从产品实时读取"
	if loc != "" {
		card.Note += " · " + loc
	}
	out := map[string]any{"source": "产品数据（MXDP，从产品实时读取）", "repository": p.Repository, "sourceRoot": p.SourceRoot,
		"error": map[string]any{"id": e.ID, "source": e.Source, "level": e.Level, "type": e.Type, "message": scrub(e.Message, 500), "location": loc,
			"function": e.Function, "route": scrub(e.Route, 200), "firstSeen": timeText(e.FirstSeen), "lastSeen": timeText(e.LastSeen),
			"firstRelease": e.FirstRelease, "lastRelease": e.LastRelease, "total": e.Total, "recent": e.Recent},
		"samples": samples}
	text := fitJSON(out, func() bool {
		for i := range samples {
			if len(samples[i].Stack) > 1000 {
				samples[i].Stack = capText(samples[i].Stack, 1000)
				out["samples"] = samples
				return true
			}
		}
		if len(samples) > 1 {
			samples = samples[:len(samples)/2]
			out["samples"], out["truncated"] = samples, true
			return true
		}
		return false
	})
	return &Result{Text: text, Card: card}, nil
}

// noPrevNote explains a null prevTotals to the model.
const noPrevNote = "prevTotals 为 null、各行没有 prev* 时，是本机的数据没有覆盖整个上一周期（超过 400 天已清理，或刚绑定的产品没有那么早的数据），不是 0，不要和上期比"

func runProductRequests(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	site, err := productSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	w, err := productWindow(ctx, env, site, args)
	if err != nil {
		return nil, err
	}
	p, err := product(ctx, env, site.ID)
	if err != nil {
		return nil, err
	}
	orderBy := store.RouteBy5xx
	if argString(args, "orderBy") == store.RouteByP95 {
		orderBy = store.RouteByP95
	}
	cur, err := env.Store.MXDPRequestTotals(ctx, site.ID, w.From, w.To)
	if err != nil {
		return nil, err
	}
	routes, err := env.Store.MXDPRoutes(ctx, site.ID, w.From, w.To, orderBy, argInt(args, "limit", 20, 1, 100))
	if err != nil {
		return nil, err
	}
	first, err := env.Store.MXDPFirstDays(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	// The period before is only compared when the stored requests reach
	// back to its start (older days are pruned, a new product has none).
	var prevTotals any
	pm := map[string]store.MXDPRouteStat{}
	if store.MXDPCovers(first.Requests, w.PrevFrom) {
		prev, err := env.Store.MXDPRequestTotals(ctx, site.ID, w.PrevFrom, w.PrevTo)
		if err != nil {
			return nil, err
		}
		prevTotals = map[string]any{"total": prev.Total, "status4xx": prev.Status4xx, "status5xx": prev.Status5xx, "rate5xx": ratio(prev.Status5xx, prev.Total), "routes": prev.Routes}
		old, err := env.Store.MXDPRoutes(ctx, site.ID, w.PrevFrom, w.PrevTo, store.RouteBy5xx, 500)
		if err != nil {
			return nil, err
		}
		for _, r := range old {
			pm[r.Route] = r
		}
	}
	type row struct {
		Route      string  `json:"route"`
		Total      int64   `json:"total"`
		Status4xx  int64   `json:"status4xx"`
		Status5xx  int64   `json:"status5xx"`
		Rate5xx    float64 `json:"rate5xx"`
		AvgMs      int64   `json:"avgMs"`
		P95Ms      int64   `json:"p95Ms"`
		WorstP95Ms int64   `json:"worstP95Ms"`
		MaxMs      int64   `json:"maxMs"`
		PrevTotal  *int64  `json:"prevTotal,omitempty"`
		Prev5xx    *int64  `json:"prevStatus5xx,omitempty"`
		PrevP95Ms  *int64  `json:"prevP95Ms,omitempty"`
	}
	rows := []row{}
	card := &Card{Type: "table", Columns: []any{"接口", "请求", "5xx", "5xx 比例", "p95 ms", "上期 p95"}}
	for _, r := range routes {
		o := row{Route: scrub(r.Route, 200), Total: r.Total, Status4xx: r.Status4xx, Status5xx: r.Status5xx, Rate5xx: round(r.Rate5xx, 4),
			AvgMs: r.AvgMs, P95Ms: r.P95Ms, WorstP95Ms: r.WorstP95Ms, MaxMs: r.MaxMs}
		prevP95 := any("—")
		if pr, ok := pm[r.Route]; ok {
			t, s, p95 := pr.Total, pr.Status5xx, pr.P95Ms
			o.PrevTotal, o.Prev5xx, o.PrevP95Ms = &t, &s, &p95
			prevP95 = p95
		}
		rows = append(rows, o)
		if len(card.Rows) < 20 {
			card.Rows = append(card.Rows, []any{o.Route, r.Total, r.Status5xx, pct(r.Rate5xx), r.P95Ms, prevP95})
		}
	}
	card.Note = productNote(p, w) + " · 按 " + orderBy + " 排序"
	res := map[string]any{"source": "产品数据（MXDP，本机同步）", "from": w.From, "to": w.To, "prevFrom": w.PrevFrom, "prevTo": w.PrevTo, "orderBy": orderBy,
		"totals":     map[string]any{"total": cur.Total, "status4xx": cur.Status4xx, "status5xx": cur.Status5xx, "rate5xx": ratio(cur.Status5xx, cur.Total), "routes": cur.Routes},
		"prevTotals": prevTotals,
		"rows":       rows, "note": "p95Ms 是每天 p95 按请求数加权的平均，worstP95Ms 是最高的一天；" + noPrevNote}
	return &Result{Text: fitRows(res, &rows), Card: card}, nil
}

func runProductAI(ctx context.Context, env *Env, args map[string]any) (*Result, error) {
	site, err := productSite(ctx, env, args)
	if err != nil {
		return nil, err
	}
	w, err := productWindow(ctx, env, site, args)
	if err != nil {
		return nil, err
	}
	p, err := product(ctx, env, site.ID)
	if err != nil {
		return nil, err
	}
	cur, err := env.Store.MXDPAIRoutes(ctx, site.ID, w.From, w.To)
	if err != nil {
		return nil, err
	}
	first, err := env.Store.MXDPFirstDays(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	var old []store.MXDPAIStat
	hasPrev := store.MXDPCovers(first.AI, w.PrevFrom)
	if hasPrev {
		if old, err = env.Store.MXDPAIRoutes(ctx, site.ID, w.PrevFrom, w.PrevTo); err != nil {
			return nil, err
		}
	}
	key := func(r store.MXDPAIStat) string {
		return r.Kind + "\x00" + r.Model + "\x00" + r.Credential + "\x00" + r.UpstreamModel
	}
	pm := map[string]store.MXDPAIStat{}
	var prevCalls, prevFails int64
	for _, r := range old {
		pm[key(r)] = r
		prevCalls, prevFails = prevCalls+r.Calls, prevFails+r.Failures
	}
	type row struct {
		store.MXDPAIStat
		PrevCalls    *int64 `json:"prevCalls,omitempty"`
		PrevFailures *int64 `json:"prevFailures,omitempty"`
	}
	rows := []row{}
	var calls, fails, retried int64
	card := &Card{Type: "table", Columns: []any{"类型", "模型", "线路", "调用", "失败", "重试", "p95 ms"}}
	for _, r := range cur {
		calls, fails, retried = calls+r.Calls, fails+r.Failures, retried+r.Retried
		r.FailureRate = round(r.FailureRate, 4)
		o := row{MXDPAIStat: r}
		if pr, ok := pm[key(r)]; ok {
			c, f := pr.Calls, pr.Failures
			o.PrevCalls, o.PrevFailures = &c, &f
		}
		rows = append(rows, o)
		if len(card.Rows) < 20 {
			line := orDefault(r.Credential, "（全部失败）")
			if r.UpstreamModel != "" {
				line += " → " + r.UpstreamModel
			}
			card.Rows = append(card.Rows, []any{r.Kind, r.Model, line, r.Calls, r.Failures, r.Retried, r.P95Ms})
		}
	}
	card.Note = productNote(p, w)
	var prevTotals any
	if hasPrev {
		prevTotals = map[string]any{"calls": prevCalls, "failures": prevFails, "failureRate": ratio(prevFails, prevCalls)}
	}
	res := map[string]any{"source": "产品数据（MXDP，本机同步）", "from": w.From, "to": w.To, "prevFrom": w.PrevFrom, "prevTo": w.PrevTo,
		"totals":     map[string]any{"calls": calls, "failures": fails, "retried": retried, "failureRate": ratio(fails, calls)},
		"prevTotals": prevTotals,
		"rows":       rows, "note": "credential 为空的线路是所有凭据都失败的调用；耗时按调用数加权；" + noPrevNote}
	return &Result{Text: fitRows(res, &rows), Card: card}, nil
}
