// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ReportsPage } from "./pages/Reports";
import { KeywordsPage } from "./pages/Keywords";
import { OverviewPage } from "./pages/Overview";
import { ProductPage } from "./pages/Product";
import { QueryContext, useQueryState, type QueryStore } from "./query-state";
import { api } from "./api";
import type { Keyword, Overview, ProductSummary, Report, Site } from "./types";

const events = vi.hoisted(() => new Map<string, (data: any) => void>());
vi.mock("./api", () => ({
  api: { reports: vi.fn(), report: vi.fn(), keywords: vi.fn(), saveKeywordNotes: vi.fn(), productSummary: vi.fn(), overview: vi.fn() },
  errText: (e: unknown) => e instanceof Error ? e.message : String(e),
  onEvent: (name: string, cb: (data: any) => void) => { events.set(name, cb); return () => events.delete(name); },
}));
vi.mock("./components/HealthPanel", () => ({ HealthPanel: () => null }));
vi.mock("./components/ClicksChart", () => ({ ClicksChart: () => null }));
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const site = { id: 1, host: "example.com", mxdpBase: "https://example.com/mxdp/v1" } as Site;
const report = (id: number): Report => ({ id, siteId: 1, title: `Report ${id}`, from: "2026-11-01", to: "2026-11-07", origin: "weekly", createdAt: id, html: `<p>Report ${id}</p>`, markdown: "" });
function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: Error) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}
let host: HTMLDivElement;
let root: Root;
beforeEach(() => { vi.resetAllMocks(); events.clear(); host = document.createElement("div"); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.useRealTimers(); });
const click = async (text: string) => {
  const button = [...host.querySelectorAll("button")].find((b) => b.textContent === text)!;
  expect(button, text).toBeTruthy();
  await act(async () => button.click());
};

it("keeps the last selected report when detail responses arrive out of order", async () => {
  vi.mocked(api.reports).mockResolvedValue([report(1), report(2)]);
  const a = deferred<Report>(); const b = deferred<Report>();
  vi.mocked(api.report).mockImplementation((id) => id === 1 ? a.promise : b.promise);
  await act(async () => root.render(<ReportsPage site={site} />));
  await act(async () => host.querySelectorAll<HTMLButtonElement>(".report-item")[1].click());
  expect(host.querySelector("iframe")).toBeNull();
  await act(async () => b.resolve(report(2)));
  await act(async () => a.resolve(report(1)));
  expect(host.querySelector("iframe")?.title).toBe("Report 2");
});

it("announces a new weekly report while preserving the report being read", async () => {
  vi.mocked(api.reports).mockResolvedValue([report(1)]);
  vi.mocked(api.report).mockImplementation(async (id) => report(id));
  await act(async () => root.render(<ReportsPage site={site} />));
  vi.mocked(api.reports).mockResolvedValue([report(2), report(1)]);
  await act(async () => events.get("reports:changed")!({ siteId: 1 }));
  expect(host.querySelector("iframe")?.title).toBe("Report 1");
  expect(host.textContent).toContain("有新周报");
  await click("查看新周报");
  expect(host.querySelector("iframe")?.title).toBe("Report 2");
});

const keyword = (id: number): Keyword => ({ id, siteId: 1, keyword: `word ${id}`, kind: "target", notes: "", createdAt: 1, clicks: 0, impressions: 0, position: null, volume: { value: null, source: "", at: 0 }, kd: { value: null, source: "", at: 0 }, cpc: { value: null, source: "", at: 0 } });
async function editNotes(index: number, value: string) {
  const input = host.querySelectorAll<HTMLInputElement>(".kw-notes")[index];
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => input.dispatchEvent(new FocusEvent("focusout", { bubbles: true })));
}
it("saves notes on two rows independently and queues the next edit on a busy row", async () => {
  vi.mocked(api.keywords).mockResolvedValue({ from: "", to: "", keywords: [keyword(1), keyword(2)] });
  const first = deferred<void>();
  vi.mocked(api.saveKeywordNotes).mockImplementation((id, notes) => id === 1 && notes === "first" ? first.promise : Promise.resolve());
  await act(async () => root.render(<KeywordsPage site={site} account={null} onCreditsUsed={() => {}} />));
  await editNotes(0, "first");
  await editNotes(1, "other row");
  await editNotes(0, "latest");
  expect(api.saveKeywordNotes).toHaveBeenCalledWith(2, "other row");
  expect(api.saveKeywordNotes).not.toHaveBeenCalledWith(1, "latest");
  await act(async () => first.resolve());
  expect(api.saveKeywordNotes).toHaveBeenCalledWith(1, "latest");
  expect(host.textContent).toContain("已保存");
});

it("keeps a failed note draft and retries it explicitly", async () => {
  vi.mocked(api.keywords).mockResolvedValue({ from: "", to: "", keywords: [keyword(1)] });
  vi.mocked(api.saveKeywordNotes).mockRejectedValueOnce(new Error("offline")).mockResolvedValue(undefined);
  await act(async () => root.render(<KeywordsPage site={site} account={null} onCreditsUsed={() => {}} />));
  await editNotes(0, "do not lose this");
  expect(host.textContent).toContain("保存失败");
  expect(host.querySelector<HTMLInputElement>(".kw-notes")?.value).toBe("do not lose this");
  await click("重试");
  expect(api.saveKeywordNotes).toHaveBeenLastCalledWith(1, "do not lose this");
  expect(host.textContent).toContain("已保存");
});

it("preserves a shared date range and restores each site's own subview", async () => {
  const store: QueryStore = new Map();
  function Probe() {
    const [days, setDays] = useQueryState("product.days", 28, true);
    const [filter, setFilter] = useQueryState("filter", "current");
    return <><button onClick={() => setDays(90)}>{days}</button><button onClick={() => setFilter("all")}>{filter}</button></>;
  }
  const show = async (scope: string) => act(async () => root.render(<QueryContext.Provider value={{ store, scope }}><Probe key={scope} /></QueryContext.Provider>));
  await show("product:1"); await click("28"); await click("current");
  await show("product:2");
  expect(host.textContent).toBe("90current");
  await show("product:1");
  expect(host.textContent).toBe("90all");
});

it("shows product loading and throttles refreshes during a sync", async () => {
  vi.useFakeTimers();
  const initial = deferred<ProductSummary>();
  vi.mocked(api.productSummary).mockReturnValue(initial.promise);
  const status = { siteId: 1, state: "running" as const, at: 1, requests: 0 };
  await act(async () => root.render(<ProductPage site={site} status={status} />));
  expect(host.textContent).toContain("正在读取产品数据");
  expect(host.textContent).toContain("已读取的内容会先展示");
  await act(async () => {
    for (let i = 0; i < 20; i++) events.get("sync:progress")!({ siteId: 1 });
  });
  expect(api.productSummary).toHaveBeenCalledTimes(1);
  await act(async () => { vi.advanceTimersByTime(5000); events.get("sync:progress")!({ siteId: 1 }); });
  expect(api.productSummary).toHaveBeenCalledTimes(2);
});

it("marks an old overview range after a failed switch and navigates with its displayed period", async () => {
  const boundSite = { ...site, gscProperty: "sc-domain:example.com" };
  const totals = { clicks: 10, impressions: 100, position: 5, ctr: 0.1 };
  const overview: Overview = { site: boundSite, synced: true, days: 28, from: "2026-11-01", to: "2026-11-28", prevFrom: "", prevTo: "", current: totals, previous: totals, daily: [], prevDaily: [], queries: [], tiles: [] };
  const next = deferred<Overview>();
  vi.mocked(api.overview).mockResolvedValueOnce(overview).mockReturnValueOnce(next.promise).mockResolvedValue(overview);
  const open = vi.fn();
  await act(async () => root.render(<OverviewPage site={boundSite} onOpenHealth={() => {}} onOpenTraffic={() => {}} onOpenSearch={open} onOpenProgress={() => {}} />));
  await click("90d");
  expect(host.textContent).toContain("暂显示 28 天");
  expect(host.querySelector(".stale")).toBeTruthy();
  await act(async () => next.reject(new Error("offline")));
  expect(host.textContent).toContain("90 天读取失败");
  await act(async () => host.querySelector<HTMLButtonElement>(".kpi-button")!.click());
  expect(open).toHaveBeenCalledWith("google", 28);
  await click("重试");
  expect(api.overview).toHaveBeenLastCalledWith(1, 90);
});

it("loads the saved report selection after restoring a tab", async () => {
  vi.mocked(api.reports).mockResolvedValue([report(2), report(1)]);
  vi.mocked(api.report).mockImplementation(async (id) => report(id));
  const store: QueryStore = new Map([["reports:report", 1]]);
  await act(async () => root.render(<QueryContext.Provider value={{ store, scope: "reports" }}><ReportsPage site={site} /></QueryContext.Provider>));
  expect(host.querySelector("iframe")?.title).toBe("Report 1");
  expect(api.report).toHaveBeenCalledWith(1);
});

it("keeps other source tiles visible on an overview without GSC, with binding only in site settings", async () => {
  const unboundSite = { ...site, gscProperty: "", gaProperty: "properties/1", bingSite: "https://example.com/" };
  vi.mocked(api.overview).mockResolvedValue({ site: unboundSite, days: 28, synced: false, tiles: [
    { source: "ga", metric: "sessions", label: "会话", from: "", to: "", current: 12, previous: 10, daily: [] },
    { source: "bing", metric: "bingClicks", label: "Bing 点击", from: "", to: "", current: 8, previous: 5, daily: [] },
  ] } as unknown as Overview);
  await act(async () => root.render(<OverviewPage site={unboundSite} onOpenHealth={() => {}} onOpenTraffic={() => {}} onOpenSearch={() => {}} onOpenProgress={() => {}} />));
  expect(host.querySelectorAll(".kpi")).toHaveLength(2);
  expect(host.textContent).toContain("去站点设置绑定");
  expect(host.querySelector(".source-editor")).toBeNull();
});
