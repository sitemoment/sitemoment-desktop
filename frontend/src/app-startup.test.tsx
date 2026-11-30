// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import App from "./App";
import { api } from "./api";
import type { Account, RunView } from "./types";

const events = vi.hoisted(() => new Map<string, (data: any) => void>());
vi.mock("@wailsio/runtime", () => ({ CancelError: class extends Error {} }));
vi.mock("./api", () => ({
  api: { account: vi.fn(), sites: vi.fn(), info: vi.fn(), syncStatuses: vi.fn(), syncPaused: vi.fn(), collectorStats: vi.fn(), needsHuman: vi.fn(), healthScores: vi.fn(), revealRun: vi.fn(), uiSettings: vi.fn(), saveUISettings: vi.fn(), portfolio: vi.fn() },
  errText: (e: unknown) => e instanceof Error ? e.message : String(e),
  onEvent: (name: string, cb: (data: any) => void) => { events.set(name, cb); return () => events.delete(name); },
}));
vi.mock("./agent/AgentPanel", () => ({ AgentPanel: () => null }));
vi.mock("./components/UpdateBar", () => ({ UpdateBar: () => null }));
vi.mock("./components/Toasts", () => ({ Toasts: () => null }));
vi.mock("./components/Notices", () => ({ Notices: () => null }));
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement; let root: Root;
beforeEach(() => {
  vi.resetAllMocks(); events.clear();
  vi.mocked(api.uiSettings).mockResolvedValue({}); vi.mocked(api.saveUISettings).mockResolvedValue(undefined); vi.mocked(api.portfolio).mockRejectedValue(new Error("no data"));
  vi.mocked(api.sites).mockResolvedValue([]); vi.mocked(api.info).mockResolvedValue({ version: "test", dataDir: "", dbBytes: 0 });
  vi.mocked(api.syncStatuses).mockResolvedValue([]); vi.mocked(api.syncPaused).mockResolvedValue(false);
  vi.mocked(api.collectorStats).mockResolvedValue({ running: 0, queued: 0, today: [] }); vi.mocked(api.needsHuman).mockResolvedValue([]); vi.mocked(api.healthScores).mockResolvedValue([]);
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });
function deferred<T>() { let resolve!: (v: T) => void; let reject!: (e: Error) => void; const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; }); return { promise, resolve, reject }; }
const run = (id: number): RunView => ({ id, collector: `collector ${id}`, status: "need_human", humanDeadline: Math.floor(Date.now() / 1000) + 120, input: "", error: "", createdAt: 1, finishedAt: 0 });

it("distinguishes checking and unavailable accounts, then retries when connectivity returns", async () => {
  const first = deferred<Account>();
  vi.mocked(api.account).mockReturnValueOnce(first.promise).mockResolvedValue({ signedIn: true, name: "Existing account", email: "user@example.com" } as Account);
  await act(async () => root.render(<App />));
  expect(host.textContent).toContain("检查登录中");
  expect(host.textContent).not.toContain("登录 SiteMoment");
  await act(async () => first.reject(new Error("offline")));
  expect(host.textContent).toContain("账号暂时读取失败");
  expect(host.textContent).not.toContain("登录 SiteMoment");
  await act(async () => window.dispatchEvent(new Event("online")));
  expect(host.textContent).toContain("Existing account");
  expect(api.account).toHaveBeenCalledTimes(2);
});

it("shows login only after the account is confirmed signed out", async () => {
  vi.mocked(api.account).mockResolvedValue({ signedIn: false } as Account);
  await act(async () => root.render(<App />));
  expect(host.textContent).toContain("登录 SiteMoment");
});

it("merges a startup queue snapshot with live changes and retains the other human check", async () => {
  vi.mocked(api.account).mockResolvedValue({ signedIn: false } as Account);
  const initial = deferred<RunView[]>();
  vi.mocked(api.needsHuman).mockReturnValueOnce(initial.promise);
  await act(async () => root.render(<App />));
  await act(async () => events.get("collect:run")!(run(2)));
  await act(async () => initial.resolve([run(1)]));
  expect(host.textContent).toContain("还有 1 项待处理");
  await act(async () => events.get("collect:run")!({ ...run(2), status: "ok" }));
  expect(host.textContent).toContain("collector 1");
  expect(host.textContent).toContain("还有 0 项待处理");
  vi.mocked(api.revealRun).mockRejectedValue(new Error("window unavailable"));
  vi.mocked(api.needsHuman).mockResolvedValue([run(1)]);
  await act(async () => [...host.querySelectorAll("button")].find((b) => b.textContent === "显示窗口")!.click());
  expect(host.textContent).toContain("window unavailable");
  expect(host.textContent).toContain("collector 1");
});
