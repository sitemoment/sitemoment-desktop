// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { SettingsPage } from "./Settings";
import { TasksPage } from "./Tasks";
import { ReportsPage } from "./Reports";
import type { Report, Site, TaskView } from "../types";

const api = vi.hoisted(() => ({ connections: vi.fn(), googleConfigured: vi.fn(), bingKeys: vi.fn(), disconnectGoogle: vi.fn(), removeBingKey: vi.fn(), removeSite: vi.fn(), tasks: vi.fn(), autoAcceptTasks: vi.fn(), dismissTask: vi.fn(), confirmTask: vi.fn(), deleteTask: vi.fn(), reports: vi.fn(), report: vi.fn(), deleteReport: vi.fn() }));
vi.mock("../api", () => ({ api, errText: String, signedOut: {}, onEvent: () => () => {} }));
vi.mock("../components/ModelSettings", () => ({ ModelSettingsPanel: () => null }));
vi.mock("../components/SyncPanel", () => ({ SyncPanel: () => null }));
vi.mock("../components/NetworkPanel", () => ({ NetworkPanel: () => null }));
vi.mock("../components/UpdatePanel", () => ({ UpdatePanel: () => null }));
vi.mock("../components/NotifyPanel", () => ({ NotifyPanel: () => null }));
vi.mock("../components/PrivacyPanel", () => ({ PrivacyPanel: () => null }));
vi.mock("../components/GoogleAuthLink", () => ({ GoogleAuthLink: () => null }));
const site: Site = { id: 1, host: "example.com", name: "", googleAccount: "shared", gscProperty: "sc-domain:example.com", gaAccount: "", gaProperty: "", bingAccount: "shared-bing", bingSite: "https://example.com/", mxdpBase: "", createdAt: 0 };
const task: TaskView = { id: 11, siteId: 1, sessionId: 0, title: "修复首页", detail: "", status: "open", days: 7, createdAt: 1, startedAt: 1, dueAt: 2, checkedAt: 0, doneAt: 0, labels: [], outcomes: [] };
const report: Report = { id: 22, siteId: 1, title: "测试周报", origin: "weekly", from: "2026-11-01", to: "2026-11-07", markdown: "", html: "", createdAt: 1 };
let container: HTMLDivElement, root: Root;
const render = async (node: React.ReactNode) => { await act(async () => root.render(node)); };
const click = async (text: string, scope: ParentNode = document) => { await act(async () => { Array.from(scope.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent === text)!.click(); }); };
const dialog = () => document.querySelector("dialog")!;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true); vi.resetAllMocks();
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute("open", ""); };
  HTMLDialogElement.prototype.close = function () { this.removeAttribute("open"); };
  api.connections.mockResolvedValue([{ kind: "google", account: "shared", createdAt: 1 }]); api.bingKeys.mockResolvedValue([{ kind: "bing", account: "shared-bing", createdAt: 1 }]); api.googleConfigured.mockResolvedValue(true);
  api.tasks.mockResolvedValue([task]); api.autoAcceptTasks.mockResolvedValue(false);
  api.reports.mockResolvedValue([report]); api.report.mockResolvedValue(report);
  container = document.createElement("div"); document.body.append(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); vi.unstubAllGlobals(); });
it("lists all affected Google/Bing sites and explains site cascade deletion", async () => {
  const sites = [site, { ...site, id: 2, host: "ga-only.com", gscProperty: "", gaProperty: "properties/2", gaAccount: "shared", bingSite: "" }, { ...site, id: 3, host: "unaffected.com", googleAccount: "another", bingAccount: "another" }];
  await render(<SettingsPage account={null} info={null} sites={sites} onAccount={() => {}} onLogin={() => {}} onSitesChanged={() => {}} onModelChanged={() => {}} onOpenOverview={() => {}} />);
  await click("断开");
  expect(api.disconnectGoogle).not.toHaveBeenCalled();
  expect(dialog().textContent).toContain("example.com"); expect(dialog().textContent).toContain("ga-only.com"); expect(dialog().textContent).not.toContain("unaffected.com");
  expect(dialog().textContent).toContain("本地数据和绑定保留");
  await click("取消", dialog());
  const panels = container.querySelectorAll("section");
  const bingPanel = Array.from(panels).find((p) => p.querySelector("h2")?.textContent === "Bing Webmaster")!;
  await click("删除", bingPanel);
  expect(dialog().textContent).toContain("example.com"); expect(dialog().textContent).not.toContain("ga-only.com");
  expect(api.removeBingKey).not.toHaveBeenCalled(); await click("取消", dialog());
  const sitePanel = Array.from(panels).find((p) => p.querySelector("h2")?.textContent === "站点")!;
  await click("删除", sitePanel);
  for (const text of ["关键词", "会话", "任务", "报告", "系统钥匙串", "已导出的文件不受影响"]) expect(dialog().textContent).toContain(text);
  expect(api.removeSite).not.toHaveBeenCalled(); await click("删除站点及本地数据", dialog()); expect(api.removeSite).toHaveBeenCalledWith(1);
});
it("confirms abandoning a named task, retains it and allows restarting", async () => {
  api.dismissTask.mockImplementation(async () => { api.tasks.mockResolvedValue([{ ...task, status: "dismissed" }]); });
  await render(<TasksPage site={site} />); await click("放弃");
  expect(dialog().textContent).toContain("修复首页"); expect(api.dismissTask).not.toHaveBeenCalled();
  await click("放弃任务", dialog()); expect(api.dismissTask).toHaveBeenCalledWith(11);
  expect(container.textContent).toContain("已放弃 / 已忽略");
  await click("重新开始计时（7 天）"); expect(api.confirmTask).toHaveBeenCalledWith(11);
  await click("删除"); expect(api.deleteTask).not.toHaveBeenCalled();
  await click("永久删除任务", dialog()); expect(api.deleteTask).toHaveBeenCalledWith(11);
});
it("confirms deleting the named report and preserves exported files", async () => {
  await render(<ReportsPage site={site} />); await click("删除");
  expect(dialog().textContent).toContain("测试周报"); expect(dialog().textContent).toContain("已导出的 HTML / Markdown 文件不受影响");
  expect(api.deleteReport).not.toHaveBeenCalled(); await click("取消", dialog()); expect(api.deleteReport).not.toHaveBeenCalled();
  await click("删除"); await click("永久删除报告", dialog()); expect(api.deleteReport).toHaveBeenCalledWith(22);
});
