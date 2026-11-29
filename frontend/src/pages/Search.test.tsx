// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { KpiRow, TilesRow } from "../components/KpiRow";
import type { BingTrafficSummary, GoogleSearchSummary, Overview, Site } from "../types";
import { SearchPage } from "./Search";
import { TrafficPage } from "./Traffic";

const api = vi.hoisted(() => ({ googleSearch: vi.fn(), bingTraffic: vi.fn(), syncNow: vi.fn(), googleConfigured: vi.fn(), connections: vi.fn(), bingKeys: vi.fn() }));
vi.mock("../api", () => ({ api, errText: String, onEvent: () => () => {} }));
const site: Site = {
  id: 1, host: "example.com", name: "", googleAccount: "a", gscProperty: "sc-domain:example.com",
  gaAccount: "", gaProperty: "", bingAccount: "b", bingSite: "https://example.com/", mxdpBase: "", createdAt: 0,
};
const window = { days: 28, from: "", to: "", prevFrom: "", prevTo: "" };
const google: GoogleSearchSummary = {
  siteId: 1, property: site.gscProperty, window, newestDay: "",
  current: { clicks: 1, impressions: 10, ctr: .1, position: 2 }, previous: { clicks: 2, impressions: 20, ctr: .1, position: 4 },
  daily: [], prevDaily: [], queries: [], pages: [],
};
const bing: BingTrafficSummary = {
  siteId: 1, bingSite: site.bingSite, window, newestDay: "", earliestDay: "",
  current: { clicks: 0, impressions: 0, ctr: 0 }, previous: { clicks: 0, impressions: 0, ctr: 0 },
  daily: [], prevDaily: [], queries: [], pages: [],
};
let container: HTMLDivElement;
let root: Root;
const render = async (view: React.ReactNode) => { await act(async () => { root.render(view); }); };
const click = async (button: HTMLButtonElement) => { await act(async () => { button.click(); }); };
const sourceButton = (source: string) => Array.from(container.querySelectorAll<HTMLButtonElement>('[aria-label="搜索数据源"] button')).find((b) => b.textContent?.startsWith(source))!;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.clearAllMocks();
  api.googleSearch.mockResolvedValue(google);
  api.bingTraffic.mockResolvedValue(bing);
  api.googleConfigured.mockResolvedValue(true);
  api.connections.mockResolvedValue([]);
  api.bingKeys.mockResolvedValue([]);
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => { root.unmount(); });
  container.remove();
  vi.unstubAllGlobals();
});

it("defaults to Google and switches to Bing", async () => {
  const onSourceChange = vi.fn();
  await render(<SearchPage site={site} onChanged={() => {}} onSourceChange={onSourceChange} />);
  expect(sourceButton("Google").getAttribute("aria-pressed")).toBe("true");
  expect(api.googleSearch).toHaveBeenCalledWith(1, 28);
  await click(sourceButton("Bing"));
  expect(sourceButton("Bing").getAttribute("aria-pressed")).toBe("true");
  expect(api.bingTraffic).toHaveBeenCalledWith(1, 28);
  expect(onSourceChange).toHaveBeenCalledWith("bing");
});
it("opens the requested Bing subview directly", async () => {
  await render(<SearchPage site={site} initialSource="bing" onChanged={() => {}} onSourceChange={() => {}} />);
  expect(sourceButton("Bing").getAttribute("aria-pressed")).toBe("true");
  expect(api.googleSearch).not.toHaveBeenCalled();
});
it("shows the only bound source and offers GSC binding from its unbound button", async () => {
  await render(<SearchPage site={{ ...site, gscProperty: "" }} onChanged={() => {}} onSourceChange={() => {}} />);
  expect(sourceButton("Bing").getAttribute("aria-pressed")).toBe("true");
  expect(sourceButton("Google").textContent).toContain("未绑定");
  await click(sourceButton("Google"));
  expect(container.textContent).toContain("连接 Search Console");
  expect(api.googleSearch).not.toHaveBeenCalled();
});
it("offers both bindings when neither source is bound", async () => {
  await render(<SearchPage site={{ ...site, gscProperty: "", bingSite: "" }} onChanged={() => {}} onSourceChange={() => {}} />);
  expect(container.textContent).toContain("连接 Search Console");
  expect(Array.from(container.querySelectorAll(".src-name")).map((el) => el.textContent)).toContain("Bing");
  expect(api.googleSearch).not.toHaveBeenCalled();
  expect(api.bingTraffic).not.toHaveBeenCalled();
});
it("disables sync while paused and forwards period changes", async () => {
  await render(<SearchPage site={site} paused onChanged={() => {}} onSourceChange={() => {}} />);
  expect(container.querySelector<HTMLButtonElement>(".toolbar > .btn")?.disabled).toBe(true);
  await click(container.querySelector<HTMLButtonElement>('[aria-label="搜索时间范围"] button')!);
  expect(api.googleSearch).toHaveBeenLastCalledWith(1, 7);
  expect(api.syncNow).not.toHaveBeenCalled();
});
it("offers only GA4 binding on traffic even when Bing is bound", async () => {
  await render(<TrafficPage site={site} onChanged={() => {}} />);
  expect(container.textContent).toContain("绑定 GA4");
  expect(container.textContent).not.toContain("Bing");
  expect(api.bingTraffic).not.toHaveBeenCalled();
});
it("routes four GSC KPIs and Bing to search, and GA4 to traffic, including tiles without GSC", async () => {
  const ov: Overview = {
    site, synced: true, days: 28, from: "", to: "", prevFrom: "", prevTo: "", ...google,
    tiles: [
      { source: "ga", metric: "sessions", label: "会话", from: "", to: "", current: 1, previous: 1, daily: [] },
      { source: "bing", metric: "bingClicks", label: "Bing 点击", from: "", to: "", current: 1, previous: 1, daily: [] },
    ],
  };
  const onOpenSearch = vi.fn(), onOpenTraffic = vi.fn();
  await render(<KpiRow ov={ov} onOpenSearch={onOpenSearch} onOpenTraffic={onOpenTraffic} />);
  const buttons = container.querySelectorAll<HTMLButtonElement>(".kpi-button");
  expect(buttons).toHaveLength(6);
  for (let i = 0; i < 4; i++) await click(buttons[i]);
  expect(onOpenSearch.mock.calls).toEqual([["google"], ["google"], ["google"], ["google"]]);
  expect(buttons[3].querySelector(".delta.up")).not.toBeNull();
  await click(buttons[4]);
  expect(onOpenTraffic).toHaveBeenCalledOnce();
  await click(buttons[5]);
  expect(onOpenSearch).toHaveBeenLastCalledWith("bing");
  await render(<TilesRow tiles={ov.tiles} onOpenSearch={onOpenSearch} onOpenTraffic={onOpenTraffic} />);
  await click(container.querySelectorAll<HTMLButtonElement>(".kpi-button")[1]);
  expect(onOpenSearch).toHaveBeenLastCalledWith("bing");
});
