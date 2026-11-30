// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { AgentEvent } from "./types";
import App from "./App";

const { api, listeners } = vi.hoisted(() => ({
  api: { account: vi.fn(), sites: vi.fn(), info: vi.fn(), syncStatuses: vi.fn(), syncPaused: vi.fn(), collectorStats: vi.fn(), healthScores: vi.fn(), uiSettings: vi.fn(), saveUISettings: vi.fn(), needsHuman: vi.fn(), portfolio: vi.fn() },
  listeners: new Map<string, Set<(event: unknown) => void>>(),
}));
vi.mock("./api", () => ({ api, errText: String, isNetworkError: () => false, onEvent: (name: string, cb: (event: unknown) => void) => {
  if (!listeners.has(name)) listeners.set(name, new Set());
  listeners.get(name)!.add(cb);
  return () => listeners.get(name)!.delete(cb);
} }));
vi.mock("./agent/AgentPanel", () => ({ AgentPanel: () => <div data-agent /> }));
vi.mock("./components/UpdateBar", () => ({ UpdateBar: () => null }));
vi.mock("./components/Toasts", () => ({ Toasts: () => null }));
vi.mock("./components/Notices", () => ({ Notices: () => null }));
vi.mock("./components/StatusBar", () => ({ StatusBar: ({ account }: { account: { creditsUsed: number } | null }) => <div data-balance>{account?.creditsUsed}</div> }));

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.resetAllMocks();
  listeners.clear();
  localStorage.clear();
  localStorage.setItem("agentOpen", "0");
  api.uiSettings.mockResolvedValue({}); api.saveUISettings.mockResolvedValue(undefined); api.needsHuman.mockResolvedValue([]); api.portfolio.mockRejectedValue(new Error("no data"));
  api.account.mockResolvedValue({ signedIn: true, creditsUsed: 0 });
  api.sites.mockResolvedValue([]);
  api.info.mockResolvedValue(null);
  api.syncStatuses.mockResolvedValue([]);
  api.syncPaused.mockResolvedValue(false);
  api.collectorStats.mockResolvedValue(null);
  api.healthScores.mockResolvedValue([]);
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

it("refreshes model charges on every turn finish while Agent is collapsed", async () => {
  await act(async () => root.render(<App />));
  expect(container.querySelector("[data-agent]")).toBeNull();
  expect(api.account).toHaveBeenCalledTimes(1);
  // Success, stop, failure and a pause for confirmation all release a turn;
  // none needs tool credits to have been charged.
  for (const [index, status] of (["idle", "idle", "idle", "awaiting_confirm"] as const).entries()) {
    api.account.mockResolvedValue({ signedIn: true, creditsUsed: (index + 1) / 100 });
    const event: AgentEvent = { type: "turn_finished", sessionId: index + 1, turn: 1, status, credits: 0 };
    await act(async () => { for (const cb of listeners.get("agent:event") ?? []) cb(event); });
    expect(api.account).toHaveBeenCalledTimes(index + 2);
    expect(container.querySelector("[data-balance]")?.textContent).toBe(String((index + 1) / 100));
  }
});
