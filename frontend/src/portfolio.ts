import type { Overview, PortfolioRow, PortfolioSource, Site } from "./types";

/** The 全部站点 table's sortable columns. */
export type PortfolioKey =
  | "host" | "clicks" | "impressions" | "sessions" | "bingClicks" | "health" | "newUsers" | "activeUsers" | "errors" | "rate5xx";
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
    const x = a[sort.key], y = b[sort.key];
    if (x === null && y === null) return byHost(a, b);
    if (x === null) return 1;
    if (y === null) return -1;
    if (x === y) return byHost(a, b);
    return sort.desc ? y - x : x - y;
  });
}

/** The totals row: each additive column summed over the sites that have
 * it (null when none does), plus the Search Console previous period so the
 * change of the totals can be shown. */
export type PortfolioTotals = Record<AdditiveKey | "prevClicks" | "prevImpressions", number | null>;
export function totals(rows: PortfolioRow[]): PortfolioTotals {
  const out = {} as PortfolioTotals;
  for (const k of [...additiveKeys, "prevClicks", "prevImpressions"] as const) {
    let sum: number | null = null;
    for (const r of rows) {
      const v = r[k];
      if (v !== null) sum = (sum ?? 0) + v;
    }
    out[k] = sum;
  }
  return out;
}

const shortSource: Record<PortfolioSource["source"], string> = { gsc: "GSC", ga: "GA4", bing: "Bing", mxdp: "产品" };

/** A source in the table's data column: "GSC 11-08", "Bing 无数据", with the sync state when it is not done. */
export function sourceText(s: PortfolioSource): string {
  const day = s.newestDay ? s.newestDay.slice(5) : "无数据";
  const state = s.state && s.state !== "已完成" ? ` · ${s.state}` : "";
  return `${shortSource[s.source]} ${day}${state}`;
}

/** The colour class of a source's sync state. */
export const sourceClass = (s: PortfolioSource) => (s.state === "失败" ? "st-bad" : s.state === "回填中" || s.state === "同步中" ? "st-warn" : "");

/** Which KPIs the overview shows: the Search Console row plus tiles once it
 * has data, otherwise just the tiles of the other bound sources that have data. */
export function overviewKpis(site: Site, ov: Overview | null): "full" | "tiles" | "none" {
  if (!ov || ov.site.id !== site.id) return "none";
  if (site.gscProperty && ov.synced) return "full";
  return ov.tiles.length > 0 ? "tiles" : "none";
}
