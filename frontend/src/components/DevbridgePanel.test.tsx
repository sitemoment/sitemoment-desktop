// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { DevbridgePanel } from "./DevbridgePanel";
const api = vi.hoisted(() => ({ devbridge: vi.fn(), saveDevbridge: vi.fn() }));
vi.mock("../api", () => ({ api, errText: String, copyText: vi.fn() }));
const view = { settings: { enabled: false, sites: [2], write: false }, sites: [{ id: 1, host: "heartie.net", repoPath: "/code/heartie" }, { id: 2, host: "kition.ai", repoPath: "/code/kition" }], calls: [], executable: "/app", platform: "darwin", agents: "" };
let host: HTMLDivElement, root: Root;
beforeEach(() => { vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true); vi.resetAllMocks(); api.devbridge.mockResolvedValue(view); api.saveDevbridge.mockResolvedValue(undefined); host = document.createElement("div"); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
it("separates global controls from the selected site's authorization and repository", async () => {
  await act(async () => root.render(<DevbridgePanel />));
  expect(host.textContent).toContain("启用 AI 编程助手"); expect(host.textContent).toContain("安装命令");
  expect(host.querySelector('[aria-label="允许读取 heartie.net"]')).toBeNull();
  await act(async () => root.render(<DevbridgePanel siteId={1} />));
  expect(host.textContent).toContain("/code/heartie"); expect(host.textContent).not.toContain("/code/kition");
  expect(host.textContent).not.toContain("启用 AI 编程助手"); expect(host.textContent).not.toContain("安装命令");
});
it("preserves newer global settings and other site grants when authorizing this site", async () => {
  await act(async () => root.render(<DevbridgePanel siteId={1} />));
  api.devbridge.mockResolvedValue({ ...view, settings: { enabled: true, sites: [2, 3], write: false } });
  await act(async () => host.querySelector<HTMLInputElement>('[aria-label="允许读取 heartie.net"]')!.click());
  expect(api.saveDevbridge).toHaveBeenCalledWith({ enabled: true, sites: [1, 2, 3], write: false });
});
