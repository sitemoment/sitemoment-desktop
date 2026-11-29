// SPDX-License-Identifier: AGPL-3.0-or-later
package devbridge

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/google"
	"github.com/sitemoment/sitemoment-desktop/internal/health"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// searchFindings adds only evidence-backed opportunities; lack of impressions alone
// is not proof of non-indexing. Inspected non-PASS pages remain explicitly suspect.
func (b *Bridge) searchFindings(ctx context.Context, s store.Site, existing []Item) ([]Item, error) {
	out := []Item{}
	already := map[string]bool{}
	for _, r := range existing {
		if strings.HasPrefix(r.ID, "health:"+health.CodeNotIndexed+":") {
			if u, ok := r.Where["url"].(string); ok {
				already[u] = true
			}
		}
	}
	mem, e := b.Store.SitePages(ctx, s.ID)
	if e != nil {
		return nil, e
	}
	for raw, p := range mem {
		if already[raw] || !p.OK || p.Noindex || p.IndexVerdict == "" || p.IndexVerdict == "PASS" {
			continue
		}
		out = append(out, Item{ID: stableID("search:not_indexed", s.Host+"\x00"+raw), Kind: "search", Priority: "P2", Title: "可疑未收录页面", Where: map[string]any{"url": raw}, Evidence: map[string]any{"verdict": p.IndexVerdict, "coverage": p.IndexCoverage, "checkedAt": p.IndexCheckedAt}, Suggestion: "检查页面价值、内链和收录报告；历史检查结果不代表当前收录状态。", Verify: verifyURL(s, raw), Status: "open"})
	}
	latest, e := b.Store.LatestDay(ctx, s.ID, "gsc", "date")
	if e != nil {
		return nil, e
	}
	from, to := span(latest)
	if to == "" {
		return out, nil
	}
	rows, e := b.Store.GSCQuery(ctx, store.FactQuery{SiteID: s.ID, Dim: "page", From: from, To: to, OrderBy: "impressions", Limit: 500})
	if e != nil {
		return nil, e
	}
	for _, r := range rows {
		if r.Impressions < 100 || r.Position < 1 {
			continue
		}
		peers := []float64{}
		for _, other := range rows {
			if other.Key != r.Key && other.Impressions >= 100 && math.Abs(other.Position-r.Position) <= 1 {
				peers = append(peers, other.CTR)
			}
		}
		if len(peers) < 3 {
			continue
		}
		sort.Float64s(peers)
		median := peers[len(peers)/2]
		if len(peers)%2 == 0 {
			median = (median + peers[len(peers)/2-1]) / 2
		}
		if median <= 0 || r.CTR >= median*0.5 {
			continue
		}
		out = append(out, Item{ID: stableID("search:low_ctr", s.Host+"\x00"+r.Key), Kind: "search", Priority: "P2", Title: "页面 CTR 明显低于同排名页面", Where: map[string]any{"url": r.Key}, Evidence: map[string]any{"page": r, "peerMedianCTR": median, "peers": len(peers), "from": from, "to": to, "rule": "排名相差 ≤ 1、每页展示 ≥ 100、至少 3 个对照页；CTR 低于中位数一半"}, Suggestion: "对照搜索意图检查标题和描述；这是相对信号，不承诺排名或点击提升。", Verify: map[string]any{"tool": "sm_search_data", "args": map[string]any{"site": s.Host, "source": "gsc", "dimension": "page", "contains": r.Key}, "how": "上线后 28 天比较展示、CTR 和点击"}, Status: "open", score: r.Impressions})
	}
	return out, nil
}

// striking prefers property-level query facts. Paired data identifies landing pages;
// if unavailable, known opportunities remain visible with an explicit missing-page flag.
func (b *Bridge) striking(ctx context.Context, s store.Site, pairs []google.Row) ([]Item, error) {
	latest, e := b.Store.LatestDay(ctx, s.ID, "gsc", "date")
	if e != nil {
		return nil, e
	}
	from, to := span(latest)
	if to == "" {
		return nil, nil
	}
	queries, e := b.Store.GSCQuery(ctx, store.FactQuery{SiteID: s.ID, Dim: "query", From: from, To: to, OrderBy: "impressions", Limit: 500})
	if e != nil {
		return nil, e
	}
	if len(queries) == 0 {
		aggregated := map[string]store.GSCStat{}
		for _, r := range pairs {
			if len(r.Keys) < 2 {
				continue
			}
			q := aggregated[r.Keys[0]]
			q.Key = r.Keys[0]
			q.Clicks += r.Clicks
			q.Impressions += r.Impressions
			q.Position += r.Position * r.Impressions
			aggregated[q.Key] = q
		}
		for _, q := range aggregated {
			if q.Impressions > 0 {
				q.Position /= q.Impressions
				q.CTR = q.Clicks / q.Impressions
			}
			queries = append(queries, q)
		}
	}
	out := []Item{}
	for _, q := range queries {
		if q.Position < 8 || q.Position > 20 || q.Impressions < 100 {
			continue
		}
		pages := []google.Row{}
		for _, r := range pairs {
			if len(r.Keys) >= 2 && r.Keys[0] == q.Key {
				pages = append(pages, r)
			}
		}
		sortQueryRows(pages)
		where := map[string]any{"query": q.Key}
		if len(pages) > 0 {
			where["url"] = pages[0].Keys[1]
		}
		out = append(out, Item{ID: stableID("search:striking", s.Host+"\x00"+q.Key), Kind: "search", Priority: "P2", Title: fmt.Sprintf("「%s」排名 %.1f，28 天展示 %.0f", q.Key, q.Position, q.Impressions), Where: where, Evidence: map[string]any{"query": q, "pages": pages[:min(20, len(pages))], "landingPageKnown": len(pages) > 0, "from": from, "to": to}, Suggestion: "检查标题、H1、首段是否覆盖查询词，补相关内链；落地页未知时先补查，不猜；不承诺排名提升。", Verify: map[string]any{"tool": "sm_search_data", "args": map[string]any{"site": s.Host, "source": "gsc", "dimension": "query", "contains": q.Key}, "how": "上线后 28 天比较排名和点击；P2 提供验收任务"}, Status: "open", score: q.Impressions})
	}
	return out, nil
}
