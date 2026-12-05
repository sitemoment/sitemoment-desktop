// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import App from "./App";
import type { Site, SyncStatus } from "./types";

const { api, listeners } = vi.hoisted(() => ({ api: {
  account: vi.fn(), sites: vi.fn(), info: vi.fn(), syncStatuses: vi.fn(), syncPaused: vi.fn(), collectorStats: vi.fn(), needsHuman: vi.fn(), healthScores: vi.fn(), uiSettings: vi.fn(), saveUISettings: vi.fn(),
  overview: vi.fn(), googleSearch: vi.fn(), bingTraffic: vi.fn(), trafficSummary: vi.fn(), tasks: vi.fn(), connections: vi.fn(), googleConfigured: vi.fn(), bingKeys: vi.fn(), devbridge: vi.fn(), productSummary: vi.fn(), removeSite: vi.fn(), portfolio: vi.fn(),
}, listeners: new Map<string, Set<(data: any) => void>>() }));
vi.mock("./api", () => ({ api, errText: String, signedOut: { signedIn: false }, onEvent: (name: string, cb: (data: any) => void) => {
  if (!listeners.has(name)) listeners.set(name, new Set()); listeners.get(name)!.add(cb); return () => listeners.get(name)!.delete(cb);
} }));
vi.mock("./components/UpdateBar", () => ({ UpdateBar: () => null }));
vi.mock("./components/Toasts", () => ({ Toasts: () => null }));
vi.mock("./components/Notices", () => ({ Notices: () => null }));
vi.mock("./components/HealthPanel", () => ({ HealthPanel: () => null }));
vi.mock("./components/ClicksChart", () => ({ ClicksChart: () => null }));
vi.mock("./components/GoogleAuthLink", () => ({ GoogleAuthLink: () => null }));
vi.mock("./agent/AgentPanel", () => ({ AgentPanel: ({ site, tabScope, initialSessionId, onSessionChange }: any) => {
  const [session, setSession] = useState(initialSessionId ?? 1);
  return <button data-agent={tabScope === "all" ? "all" : site.id} onClick={() => { setSession(22); onSessionChange(22); }}>会话 {session}</button>;
} }));
const sites: Site[] = [1, 2].map((id) => ({ id, host: id === 1 ? "heartie.net" : "kition.ai", name: "", googleAccount: "google", gscProperty: `sc-domain:${id}`, gaAccount: "google", gaProperty: id === 2 ? "properties/2" : "", bingAccount: "bing", bingSite: `https://site${id}/`, mxdpBase: "", createdAt: 0 }));
const window = { days: 28, from: "", to: "", prevFrom: "", prevTo: "" };
let root: Root, host: HTMLDivElement;
let saved: Record<string, string>;
const flush = () => act(async () => { await new Promise((r) => setTimeout(r, 15)); });
const render = () => act(async () => root.render(<App />));
const click = async (text: string, parent: ParentNode = host) => act(async () => {
  const button = [...parent.querySelectorAll<HTMLButtonElement>("button")].find((b) => (b.textContent === text || (b.closest(".side-nav") && b.textContent?.endsWith(text))) && !b.closest("[hidden]"));
  expect(button, text).toBeTruthy(); button!.click();
});
const key = (key: string, options: KeyboardEventInit = {}) => act(async () => { document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, ...options })); });
const active = () => host.querySelector<HTMLElement>('.tab-workspace:not([hidden])')!;
const tab = (label: string) => [...host.querySelectorAll<HTMLButtonElement>('[role="tab"]')].find((el) => el.title === label)!;
const chooseSite = async (label: string, replace = false) => {
  await act(async () => host.querySelector<HTMLButtonElement>(replace ? '[aria-label="更换当前标签站点"]' : '[aria-label="打开站点"]')!.click());
  await act(async () => [...host.querySelectorAll<HTMLElement>('[role="option"]')].find((el) => el.textContent?.includes(label))!.click());
};
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true); vi.resetAllMocks(); listeners.clear(); localStorage.clear();
  localStorage.setItem("agentOpen", "1"); saved = {};
  api.account.mockResolvedValue({ signedIn: false }); api.sites.mockResolvedValue(sites); api.info.mockResolvedValue(null); api.syncStatuses.mockResolvedValue([]); api.syncPaused.mockResolvedValue(false); api.collectorStats.mockResolvedValue({ running: 0, queued: 0, today: [] }); api.needsHuman.mockResolvedValue([]); api.healthScores.mockResolvedValue([]); api.tasks.mockResolvedValue([]);
  api.uiSettings.mockImplementation(async () => saved); api.saveUISettings.mockImplementation(async (values) => { saved = values; });
  api.overview.mockImplementation(async (id, days) => ({ site: sites[id - 1], days, synced: false, tiles: [] }));
  api.googleSearch.mockImplementation(async (id, days) => ({ siteId: id, property: `sc-domain:${id}`, window: { ...window, days }, current: {}, previous: {} }));
  api.bingTraffic.mockImplementation(async (id, days) => ({ siteId: id, bingSite: sites[id - 1].bingSite, window: { ...window, days }, newestDay: "", earliestDay: "" }));
  api.trafficSummary.mockImplementation(async (id, days) => ({ siteId: id, property: "properties/2", window: { ...window, days }, newestDay: "" }));
  api.connections.mockResolvedValue([{ account: "google" }]); api.googleConfigured.mockResolvedValue(true); api.bingKeys.mockResolvedValue([{ account: "bing" }]); api.devbridge.mockResolvedValue({ settings: { enabled: false, sites: [], write: false }, sites, calls: [], executable: "/app", platform: "darwin", agents: "" });
  api.portfolio.mockResolvedValue({ rows: [], days: 28 });
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute("open", ""); }; HTMLDialogElement.prototype.close = function () { this.removeAttribute("open"); };
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.useRealTimers(); vi.unstubAllGlobals(); });

it("keeps two live tabs, their pages, periods, subviews, scroll and sessions; restores after restart", async () => {
  await render(); await click("搜索");
  await click("90d", active()); await click("Bing", active());
  await click("会话 1", active());
  const first = active(); const content = first.querySelector<HTMLElement>('.page-tree:not([hidden]) .content')!;
  content.scrollTop = 320; await act(async () => content.dispatchEvent(new Event("scroll", { bubbles: false })));
  await chooseSite("kition.ai"); await click("流量"); await click("7d", active());
  expect(first.isConnected).toBe(true); expect(first.hidden).toBe(true);
  await act(async () => tab("heartie.net").click());
  expect(active()).toBe(first); expect(content.scrollTop).toBe(320);
  expect(first.querySelector('[aria-label="搜索时间范围"] .on')?.textContent).toBe("90d");
  expect(first.querySelector('[aria-label="搜索数据源"] .on')?.textContent).toBe("Bing");
  expect(first.querySelector('[data-agent="1"]')?.textContent).toBe("会话 22");
  expect(api.bingTraffic).toHaveBeenCalledTimes(1);
  await flush();
  await act(async () => root.unmount());
  root = createRoot(host); await render();
  expect(tab("heartie.net").getAttribute("aria-selected")).toBe("true");
  expect(active().querySelector('[aria-label="搜索时间范围"] .on')?.textContent).toBe("90d");
  expect(active().querySelector('[aria-label="搜索数据源"] .on')?.textContent).toBe("Bing");
  expect(active().querySelector('[data-agent="1"]')?.textContent).toBe("会话 22");
  expect(api.bingTraffic).toHaveBeenLastCalledWith(1, 90);
  await act(async () => tab("kition.ai").click());
  expect(active().querySelector('[aria-label="流量时间范围"] .on')?.textContent).toBe("7d");
});

it("replaces a tab, selects existing tabs, supports keyboard switching and keeps the final all-sites tab", async () => {
  await render(); await chooseSite("kition.ai", true);
  expect(host.querySelectorAll('[role="tab"]')).toHaveLength(1); expect(tab("kition.ai")).toBeTruthy();
  await key("t", { metaKey: true }); expect(document.activeElement?.getAttribute("role")).toBe("combobox");
  await key("ArrowDown"); await key("Enter");
  expect(host.querySelectorAll('[role="tab"]')).toHaveLength(2);
  await key("1", { metaKey: true }); expect(tab("kition.ai").getAttribute("aria-selected")).toBe("true");
  await key("Tab", { ctrlKey: true }); expect(tab("heartie.net").getAttribute("aria-selected")).toBe("true");
  await key("Tab", { ctrlKey: true, shiftKey: true }); expect(tab("kition.ai").getAttribute("aria-selected")).toBe("true");
  await chooseSite("heartie.net"); expect(host.querySelectorAll('[role="tab"]')).toHaveLength(2);
  await key("w", { metaKey: true }); await key("w", { metaKey: true });
  expect(host.querySelectorAll('[role="tab"]')).toHaveLength(1); expect(tab("全部站点")).toBeTruthy();
  expect(host.querySelector('[aria-label="主导航"]')?.textContent).toBe("◧概览✉外联今日人名单");
  expect(active().querySelector('[data-agent="all"]')).toBeTruthy();
});

it("routes an unbound source to its settings row, restores the underlying page after global settings, and closes deleted site tabs", async () => {
  await render(); await click("流量"); await click("去站点设置绑定", active());
  expect(active().querySelectorAll('[data-source]')).toHaveLength(5);
  expect(document.activeElement?.getAttribute("data-source")).toBe("ga");
  await click("搜索"); const first = active();
  await click("⚙ 设置"); expect(first.hidden).toBe(true);
  expect(host.querySelector('[aria-label="全局设置"]')?.textContent).toContain("对所有站点生效");
  expect(document.activeElement?.textContent).toBe("完成");
  await key("Escape"); expect(active()).toBe(first);
  expect(first.querySelector('[aria-label="搜索数据源"]')).toBeTruthy();
  await click("⚙ 设置"); await click("完成"); expect(active()).toBe(first);
  await click("⚙ 设置"); await click("⚙ 设置"); expect(active()).toBe(first);
  await click("⚙ 设置"); await click("← 返回"); expect(active()).toBe(first);
  await click("⚙ 设置"); (document.activeElement as HTMLElement).blur();
  await act(async () => { globalThis.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })); });
  expect(host.querySelector('[aria-label="全局设置"]')).toBeNull();
  await click("⚙ 设置"); await key("w", { metaKey: true });
  expect(host.querySelector('[aria-label="全局设置"]')).toBeNull(); expect(host.querySelectorAll('[role="tab"]')).toHaveLength(1);
  await click("⚙ 设置"); await act(async () => tab("heartie.net").click());
  expect(host.querySelector('[aria-label="全局设置"]')).toBeNull(); expect(active()).toBe(first);
  await chooseSite("kition.ai"); await click("站点设置");
  await click("删除站点…", active()); expect(api.removeSite).not.toHaveBeenCalled();
  api.sites.mockResolvedValue([sites[0]]); api.removeSite.mockResolvedValue(undefined);
  await click("删除站点及本地数据", document.querySelector("dialog")!);
  expect(api.removeSite).toHaveBeenCalledWith(2); expect(host.querySelectorAll('[role="tab"]')).toHaveLength(1);
  expect(tab("heartie.net").getAttribute("aria-selected")).toBe("true");
});

it("pauses product polling in hidden tabs and refreshes once on return", async () => {
  vi.useFakeTimers();
  api.sites.mockResolvedValue([{ ...sites[0], mxdpBase: "https://heartie.net/mxdp/v1" }, sites[1]]);
  api.syncStatuses.mockResolvedValue([{ siteId: 1, state: "running", at: 1 } as SyncStatus]);
  api.productSummary.mockResolvedValue({ info: { product: null, resources: [] }, window: { ...window }, tiles: [] });
  await render(); await click("产品"); expect(api.productSummary).toHaveBeenCalledTimes(1);
  await act(async () => { vi.advanceTimersByTime(5000); }); expect(api.productSummary).toHaveBeenCalledTimes(2);
  await chooseSite("kition.ai");
  await act(async () => { vi.advanceTimersByTime(15000); }); expect(api.productSummary).toHaveBeenCalledTimes(2);
  await act(async () => tab("heartie.net").click()); expect(api.productSummary).toHaveBeenCalledTimes(3);
});

it("does not overwrite saved tabs when startup restoration fails", async () => {
  api.uiSettings.mockRejectedValue(new Error("database unavailable")); await render();
  expect(host.textContent).toContain("标签恢复失败");
  await act(async () => { await new Promise((r) => setTimeout(r, 220)); });
  expect(api.saveUISettings).not.toHaveBeenCalled();
  api.uiSettings.mockResolvedValue({}); await click("重试"); expect(tab("heartie.net")).toBeTruthy();
});

it("routes the native macOS menu to one main-window tab operation", async () => {
  await render();
  await act(async () => { listeners.get("ui:shortcut")?.forEach((cb) => cb("open")); });
  expect(document.activeElement?.getAttribute("role")).toBe("combobox");
  await key("Escape");
  await chooseSite("kition.ai");
  await act(async () => { listeners.get("ui:shortcut")?.forEach((cb) => cb("close")); });
  expect(host.querySelectorAll('[role="tab"]')).toHaveLength(1);
});

it("opens a Portfolio row in a new tab, and selects an existing site's page without resetting it", async () => {
  const row = { siteId: 1, host: "heartie.net", clicks: 10, prevClicks: 5, impressions: 100, prevImpressions: 50, sessions: null, bingClicks: null, health: null, newUsers: null, activeUsers: null, errors: null, rate5xx: null, sources: [] };
  api.portfolio.mockResolvedValue({ days: 28, rows: [row], ends: [] });
  await render(); await click("搜索"); await chooseSite("全部站点");
  await act(async () => active().querySelector<HTMLTableRowElement>("tr.click")!.click());
  expect(active().querySelector('[aria-label="搜索数据源"]')).toBeTruthy();
  await chooseSite("全部站点"); await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="关闭 heartie.net"]')!.click());
  await act(async () => active().querySelector<HTMLTableRowElement>("tr.click")!.click());
  expect(tab("heartie.net").getAttribute("aria-selected")).toBe("true");
  expect(host.querySelectorAll('[role="tab"]')).toHaveLength(2);
});

it("keeps an in-flight search request alive while another tab is active", async () => {
  let complete!: (data: unknown) => void;
  api.googleSearch.mockReturnValue(new Promise((resolve) => { complete = resolve; }));
  await render(); await click("搜索"); const first = active();
  await chooseSite("kition.ai");
  await act(async () => complete({ siteId: 1, property: sites[0].gscProperty, window: { ...window, to: "2026-11-28" }, current: { clicks: 222, impressions: 100, ctr: .1, position: 5 }, previous: { clicks: 1, impressions: 10, ctr: .1, position: 8 }, daily: [], prevDaily: [], queries: [], pages: [] }));
  expect(first.textContent).toContain("222");
  await act(async () => tab("heartie.net").click());
  expect(active()).toBe(first); expect(api.googleSearch).toHaveBeenCalledTimes(1);
});

it("routes the Google account's remaining binding step directly to site settings", async () => {
  api.sites.mockResolvedValue([{ ...sites[0], gscProperty: "" }, sites[1]]);
  await render(); await click("⚙ 设置"); await click("数据源账号");
  const panel = host.querySelector('[aria-label="全局设置"]')!;
  expect(panel.textContent).toContain("还差一步：到 站点设置");
  const hint = [...panel.querySelectorAll(".row")].find((row) => row.textContent?.includes("还差一步"))!;
  await click("前往站点设置", hint);
  expect(host.querySelector('[aria-label="全局设置"]')).toBeNull();
  expect(document.activeElement?.getAttribute("data-source")).toBe("gsc");
});

it("refreshes the live Portfolio and aggregate status after deleting a site", async () => {
  api.syncStatuses.mockResolvedValue([{ siteId: 1, state: "failed", at: 1 }, { siteId: 2, state: "done", at: 1 }]);
  await render(); await chooseSite("全部站点");
  const reads = api.portfolio.mock.calls.length;
  await chooseSite("heartie.net"); await click("站点设置");
  await click("删除站点…", active());
  api.removeSite.mockResolvedValue(undefined); api.sites.mockResolvedValue([sites[1]]);
  await click("删除站点及本地数据", document.querySelector("dialog")!);
  expect(tab("全部站点").getAttribute("aria-selected")).toBe("true");
  expect(api.portfolio.mock.calls.length).toBeGreaterThan(reads);
  expect(host.querySelector(".statusbar")?.textContent).toContain("0 个失败");
});
