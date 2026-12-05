import { describe, expect, it } from "vitest";
import { behindSource, behindText, endsText, nextSort, overviewKpis, skippedSites, sortRows, sourceClass, sourceText, totals } from "./portfolio";
import type { Overview, PortfolioRow, Site, Tile } from "./types";

const row = (host: string, r: Partial<PortfolioRow>): PortfolioRow => ({
  siteId: host.length, host, clicks: null, prevClicks: null, impressions: null, prevImpressions: null, sessions: null, bingClicks: null,
  health: null, newUsers: null, activeUsers: null, errors: null, rate5xx: null, sources: [], ...r,
});
const alpha = row("alpha.com", { clicks: 21, prevClicks: 7, impressions: 210, prevImpressions: 70, sessions: 35, health: 88 });
const bravo = row("bravo.com", { bingClicks: 10 });
const example = row("example.com", { health: 70, newUsers: 2, activeUsers: 2, errors: 7, rate5xx: 0.0099 });
const zulu = row("zulu.com", { clicks: 0, prevClicks: 3, impressions: 40, prevImpressions: 50, sessions: 5, health: 88, newUsers: 1, activeUsers: 1, errors: 0, rate5xx: 0.2 });
const rows = [example, zulu, bravo, alpha];
const hosts = (rs: PortfolioRow[]) => rs.map((r) => r.host);

describe("portfolio sorting", () => {
  it("sorts by host", () => {
    expect(hosts(sortRows(rows, { key: "host", desc: false }))).toEqual(["alpha.com", "bravo.com", "example.com", "zulu.com"]);
    expect(hosts(sortRows(rows, { key: "host", desc: true }))).toEqual(["zulu.com", "example.com", "bravo.com", "alpha.com"]);
  });
  it("sorts numbers and keeps sites without the number last in both directions", () => {
    expect(hosts(sortRows(rows, { key: "clicks", desc: true }))).toEqual(["alpha.com", "zulu.com", "bravo.com", "example.com"]);
    expect(hosts(sortRows(rows, { key: "clicks", desc: false }))).toEqual(["zulu.com", "alpha.com", "bravo.com", "example.com"]);
    expect(hosts(sortRows(rows, { key: "rate5xx", desc: true }))).toEqual(["zulu.com", "example.com", "alpha.com", "bravo.com"]);
    expect(hosts(sortRows(rows, { key: "bingClicks", desc: false }))).toEqual(["bravo.com", "alpha.com", "example.com", "zulu.com"]);
  });
  it("sorts GA4 dwell time and engagement rate while keeping missing values last", () => {
    const d1 = row("one.com", { avgEngagementSeconds: 18, engagementRate: 0.35 });
    const d2 = row("two.com", { avgEngagementSeconds: 95, engagementRate: 0.72 });
    const d3 = row("three.com", {});
    expect(hosts(sortRows([d1, d3, d2], { key: "avgEngagementSeconds", desc: true }))).toEqual(["two.com", "one.com", "three.com"]);
    expect(hosts(sortRows([d1, d3, d2], { key: "engagementRate", desc: false }))).toEqual(["one.com", "two.com", "three.com"]);
  });
  it("breaks ties by host", () => {
    expect(hosts(sortRows(rows, { key: "health", desc: true }))).toEqual(["alpha.com", "zulu.com", "example.com", "bravo.com"]);
    expect(hosts(sortRows(rows, { key: "health", desc: false }))).toEqual(["example.com", "alpha.com", "zulu.com", "bravo.com"]);
  });
  it("does not change the input", () => {
    sortRows(rows, { key: "clicks", desc: true });
    expect(hosts(rows)).toEqual(["example.com", "zulu.com", "bravo.com", "alpha.com"]);
  });
  it("flips the same column and starts a new one largest first", () => {
    expect(nextSort({ key: "clicks", desc: true }, "clicks")).toEqual({ key: "clicks", desc: false });
    expect(nextSort({ key: "clicks", desc: true }, "errors")).toEqual({ key: "errors", desc: true });
    expect(nextSort({ key: "clicks", desc: true }, "host")).toEqual({ key: "host", desc: false });
  });
});

describe("portfolio totals", () => {
  it("sums only additive numbers, over the sites that have them", () => {
    expect(totals(rows)).toEqual({ clicks: 21, impressions: 250, sessions: 40, bingClicks: 10, newUsers: 3, errors: 7, prevClicks: 10, prevImpressions: 120 });
    const t = totals(rows) as Record<string, unknown>;
    for (const k of ["health", "activeUsers", "rate5xx"]) expect(k in t).toBe(false);
  });
  it("is null where no site has the number, and 0 when they really have 0", () => {
    expect(totals([bravo])).toEqual({ clicks: null, impressions: null, sessions: null, bingClicks: 10, newUsers: null, errors: null, prevClicks: null, prevImpressions: null });
    expect(totals([zulu]).clicks).toBe(0);
    expect(totals([]).clicks).toBeNull();
  });
});

describe("portfolio totals with a site behind", () => {
  const src = (source: "gsc" | "ga" | "bing" | "mxdp", newestDay: string, behind = false) => ({ source, label: source, state: "已完成" as const, newestDay, behind });
  const a = row("a.com", { siteId: 101, clicks: 10, prevClicks: 5, impressions: 100, prevImpressions: 50, sessions: 20, newUsers: 3, errors: 1,
    sources: [src("gsc", "2026-11-19"), src("ga", "2026-11-21"), src("mxdp", "2026-11-22")] });
  const b = row("b.com", { siteId: 102, clicks: 4, prevClicks: 2, impressions: 40, prevImpressions: 20, sessions: 6, newUsers: 2, errors: 5,
    sources: [src("gsc", "2026-11-02", true), src("ga", "2026-11-20"), src("mxdp", "2026-11-01", true)] });
  const c = row("c.com", { siteId: 103, sessions: 1, sources: [src("ga", "2026-11-10", true)] });
  it("leaves a behind site out of that source's columns only", () => {
    expect(totals([a, b])).toEqual({ clicks: 10, impressions: 100, sessions: 26, bingClicks: null, newUsers: 3, errors: 1, prevClicks: 5, prevImpressions: 50 });
    expect(totals([a, b, c]).sessions).toBe(26);
    expect(totals([c]).sessions).toBeNull();
  });
  it("counts the sites left out", () => {
    expect(skippedSites([a])).toBe(0);
    expect(skippedSites([a, b])).toBe(1);
    expect(skippedSites([a, b, c])).toBe(2);
    // Behind but without a number: nothing was left out.
    expect(skippedSites([row("d.com", { sources: [src("bing", "2026-10-01", true)] })])).toBe(0);
  });
  it("finds the behind source of a column", () => {
    expect(behindSource(b, "clicks")?.newestDay).toBe("2026-11-02");
    expect(behindSource(b, "sessions")).toBeNull();
    expect(behindSource(b, "rate5xx")?.source).toBe("mxdp");
    expect(behindSource(b, "health")).toBeNull();
    expect(behindSource(a, "clicks")).toBeNull();
    expect(behindText(src("gsc", "2026-11-02", true), "clicks")).toBe("数据只到 11-02，未计入合计");
    expect(behindText(src("mxdp", "2026-11-01", true), "rate5xx")).toBe("数据只到 11-01");
  });
  it("says where the numbers end", () => {
    expect(endsText([{ source: "gsc", label: "Search Console", day: "2026-11-19" }, { source: "ga", label: "GA4", day: "2026-11-21" },
      { source: "bing", label: "Bing", day: "2026-11-20" }, { source: "mxdp", label: "产品数据", day: "2026-11-22" }])).toBe("数据截至：GSC 11-19 · GA4 11-21 · Bing 11-20 · 产品 11-22");
    expect(endsText([])).toBe("");
  });
});

describe("portfolio sources", () => {
  it("shows the newest day and a state that is not done", () => {
    expect(sourceText({ source: "gsc", label: "Search Console", state: "已完成", newestDay: "2026-11-08", behind: false })).toBe("GSC 11-08");
    expect(sourceText({ source: "mxdp", label: "产品数据", state: "回填中", newestDay: "", behind: false })).toBe("产品 无数据 · 回填中");
    expect(sourceClass({ source: "bing", label: "Bing", state: "失败", newestDay: "", behind: false })).toBe("st-bad");
    expect(sourceClass({ source: "ga", label: "GA4", state: "", newestDay: "2026-11-07", behind: false })).toBe("");
  });
  it("marks a source that is behind the other sites", () => {
    const behind = { source: "gsc", label: "Search Console", state: "已完成", newestDay: "2026-11-08", behind: true } as const;
    expect(sourceText(behind)).toBe("GSC 11-08 · 落后");
    expect(sourceClass(behind)).toBe("st-warn");
    expect(sourceText({ ...behind, state: "失败" })).toBe("GSC 11-08 · 失败 · 落后");
    expect(sourceClass({ ...behind, state: "失败" })).toBe("st-bad");
  });
});

describe("overview KPIs", () => {
  const site = (s: Partial<Site>): Site => ({
    id: 1, host: "a.com", name: "", googleAccount: "", gscProperty: "", gaAccount: "", gaProperty: "", bingAccount: "", bingSite: "", mxdpBase: "", createdAt: 0, ...s,
  });
  const tile: Tile = { source: "mxdp", metric: "newUsers", label: "新增用户", from: "", to: "", current: 1, previous: 0, daily: [] };
  const ov = (o: Partial<Overview>): Overview => ({
    site: site({}), synced: false, days: 28, from: "", to: "", prevFrom: "", prevTo: "", current: { clicks: 0, impressions: 0, ctr: 0, position: 0 },
    previous: { clicks: 0, impressions: 0, ctr: 0, position: 0 }, daily: [], prevDaily: [], queries: [], tiles: [], ...o,
  });
  it("keeps the full row for a site with Search Console data", () => {
    expect(overviewKpis(site({ gscProperty: "sc-domain:a.com" }), ov({ synced: true }))).toBe("full");
    expect(overviewKpis(site({ gscProperty: "sc-domain:a.com" }), ov({ synced: true, tiles: [tile] }))).toBe("full");
  });
  it("shows the other sources' tiles without Search Console data", () => {
    expect(overviewKpis(site({ mxdpBase: "https://a.com/mxdp/v1" }), ov({ tiles: [tile] }))).toBe("tiles");
    expect(overviewKpis(site({ gscProperty: "sc-domain:a.com" }), ov({ tiles: [tile] }))).toBe("tiles");
    expect(overviewKpis(site({}), ov({}))).toBe("none");
  });
  it("ignores an overview of another site or none yet", () => {
    expect(overviewKpis(site({}), null)).toBe("none");
    expect(overviewKpis(site({ id: 2 }), ov({ tiles: [tile] }))).toBe("none");
  });
});
