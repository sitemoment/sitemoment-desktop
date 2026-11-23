import { describe, expect, it } from "vitest";
import { nextSort, overviewKpis, sortRows, sourceClass, sourceText, totals } from "./portfolio";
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

describe("portfolio sources", () => {
  it("shows the newest day and a state that is not done", () => {
    expect(sourceText({ source: "gsc", label: "Search Console", state: "已完成", newestDay: "2026-11-08" })).toBe("GSC 11-08");
    expect(sourceText({ source: "mxdp", label: "产品数据", state: "回填中", newestDay: "" })).toBe("产品 无数据 · 回填中");
    expect(sourceClass({ source: "bing", label: "Bing", state: "失败", newestDay: "" })).toBe("st-bad");
    expect(sourceClass({ source: "ga", label: "GA4", state: "", newestDay: "2026-11-07" })).toBe("");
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
