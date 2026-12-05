import type { Overview, PortfolioEnd, PortfolioRow, PortfolioSource, Site } from "./types";

/** The 全部站点 table's sortable columns. */
export type PortfolioKey =
  | "host" | "clicks" | "impressions" | "sessions" | "avgEngagementSeconds" | "engagementRate"
  | "bingClicks" | "health" | "newUsers" | "activeUsers" | "errors" | "rate5xx";
export interface PortfolioSort { key: PortfolioKey; desc: boolean }

/** Columns whose numbers add up across sites. Rates, scores and distinct
 * active people do not (the same person can use two products). */
export const additiveKeys = ["clicks", "impressions", "sessions", "bingClicks", "newUsers", "errors"] as const;
export type AdditiveKey = (typeof additiveKeys)[number];

/** Clicking a column: the same column flips direction; a new column starts
 * A→Z for the host and largest first for numbers. */
export function nextSort(cur: PortfolioSort, key: PortfolioKey): PortfolioSort {
  if (cur.key === key) return { key, desc: !cur.desc };
  return { key, desc: key !== "host" };
}

/** Rows sorted by a column; sites without that number (null) always go
 * last, whichever the direction, and ties keep host order. */
export function sortRows(rows: PortfolioRow[], sort: PortfolioSort): PortfolioRow[] {
  const byHost = (a: PortfolioRow, b: PortfolioRow) => a.host.localeCompare(b.host);
  return [...rows].sort((a, b) => {
    if (sort.key === "host") return sort.desc ? byHost(b, a) : byHost(a, b);
    const x = a[sort.key] ?? null, y = b[sort.key] ?? null;
    if (x === null && y === null) return byHost(a, b);
    if (x === null) return 1;
    if (y === null) return -1;
    if (x === y) return byHost(a, b);
    return sort.desc ? y - x : x - y;
  });
}

const shortSource: Record<PortfolioSource["source"], string> = { gsc: "GSC", ga: "GA4", bing: "Bing", mxdp: "产品" };

/** The source each number column comes from. */
export const columnSource: Record<Exclude<PortfolioKey, "host" | "health">, PortfolioSource["source"]> = {
  clicks: "gsc", impressions: "gsc", sessions: "ga", avgEngagementSeconds: "ga", engagementRate: "ga",
  bingClicks: "bing", newUsers: "mxdp", activeUsers: "mxdp", errors: "mxdp", rate5xx: "mxdp",
};
type TotalKey = AdditiveKey | "prevClicks" | "prevImpressions";
const totalSource: Record<TotalKey, PortfolioSource["source"]> = { ...columnSource, prevClicks: "gsc", prevImpressions: "gsc" };

/** The row's source behind a column when that source is behind the other
 * sites (its numbers end earlier), otherwise null. */
export function behindSource(row: PortfolioRow, key: PortfolioKey): PortfolioSource | null {
  if (key === "host" || key === "health") return null;
  return row.sources.find((s) => s.source === columnSource[key] && s.behind) ?? null;
}

/** The totals row: each additive column summed over the sites that have
 * it (null when none does), plus the Search Console previous period so the
 * change of the totals can be shown. A site whose source is behind is left
 * out of that source's columns: its numbers cover other days. */
export type PortfolioTotals = Record<TotalKey, number | null>;
export function totals(rows: PortfolioRow[]): PortfolioTotals {
  return sum(rows).totals;
}

/** How many sites totals() left out of at least one column. */
export function skippedSites(rows: PortfolioRow[]): number {
  return sum(rows).skipped;
}

function sum(rows: PortfolioRow[]): { totals: PortfolioTotals; skipped: number } {
  const out = {} as PortfolioTotals;
  const skipped = new Set<number>();
  for (const k of [...additiveKeys, "prevClicks", "prevImpressions"] as const) {
    let total: number | null = null;
    for (const r of rows) {
      const v = r[k];
      if (v === null) continue;
      if (r.sources.some((s) => s.source === totalSource[k] && s.behind)) skipped.add(r.siteId);
      else total = (total ?? 0) + v;
    }
    out[k] = total;
  }
  return { totals: out, skipped: skipped.size };
}

/** The line saying where the numbers end: "数据截至：GSC 11-19 · GA4 11-21". */
export function endsText(ends: PortfolioEnd[]): string {
  return ends.length === 0 ? "" : "数据截至：" + ends.map((e) => `${shortSource[e.source]} ${e.day.slice(5)}`).join(" · ");
}

/** A behind number's tooltip. */
export function behindText(s: PortfolioSource, key: PortfolioKey): string {
  return `数据只到 ${s.newestDay.slice(5)}` + ((additiveKeys as readonly string[]).includes(key) ? "，未计入合计" : "");
}

/** A source in the table's data column: "GSC 11-08", "Bing 无数据", with the
 * sync state when it is not done and "落后" when it ends before the other sites. */
export function sourceText(s: PortfolioSource): string {
  const day = s.newestDay ? s.newestDay.slice(5) : "无数据";
  const state = s.state && s.state !== "已完成" ? ` · ${s.state}` : "";
  return `${shortSource[s.source]} ${day}${state}${s.behind ? " · 落后" : ""}`;
}

/** The colour class of a source: failed, still syncing or behind the other sites. */
export const sourceClass = (s: PortfolioSource) =>
  s.state === "失败" ? "st-bad" : s.state === "回填中" || s.state === "同步中" || s.behind ? "st-warn" : "";

/** Which KPIs the overview shows: the Search Console row plus tiles once it
 * has data, otherwise just the tiles of the other bound sources that have data. */
export function overviewKpis(site: Site, ov: Overview | null): "full" | "tiles" | "none" {
  if (!ov || ov.site.id !== site.id) return "none";
  if (site.gscProperty && ov.synced) return "full";
  return ov.tiles.length > 0 ? "tiles" : "none";
}
