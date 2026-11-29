// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TabBar } from "./TabBar";
import type { Site } from "../types";
import type { Tab } from "../tabs";
const tabs: Tab[] = [{ id: "a", kind: "site", siteId: 1, page: "search", view: {} }, { id: "all", kind: "all", page: "overview", view: {} }];
const select = vi.fn(), close = vi.fn(), add = vi.fn(), move = vi.fn();
let host: HTMLDivElement, root: Root, resize: () => void;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true); vi.clearAllMocks();
  vi.stubGlobal("ResizeObserver", class { constructor(callback: () => void) { resize = callback; } observe() {} disconnect() {} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
const render = () => act(async () => root.render(<TabBar tabs={tabs} activeTab="a" sites={[{ id: 1, host: "heartie.net" } as Site]} onSelect={select} onClose={close} onAdd={add} onMove={move} />));
it("reorders dragged tabs and exposes tab switching and close/add controls", async () => {
  await render();
  const items = host.querySelectorAll<HTMLElement>(".tab");
  const dataTransfer = { setData: vi.fn() };
  await act(async () => {
    const start = new Event("dragstart", { bubbles: true }); Object.defineProperty(start, "dataTransfer", { value: dataTransfer }); items[0].dispatchEvent(start);
    items[1].dispatchEvent(new Event("drop", { bubbles: true, cancelable: true }));
  });
  expect(move).toHaveBeenCalledWith("a", "all"); expect(dataTransfer.setData).toHaveBeenCalledWith("text/plain", "a");
  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="关闭 heartie.net"]')!.click()); expect(close).toHaveBeenCalledWith("a");
  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="打开站点"]')!.click()); expect(add).toHaveBeenCalledOnce();
  await act(async () => host.querySelector('[role="tab"]')!.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true }))); expect(select).toHaveBeenCalledWith("all");
});
it("compacts when the available width is small and retains full host tooltips", async () => {
  await render(); const list = host.querySelector<HTMLElement>('[role="tablist"]')!;
  Object.defineProperty(list, "clientWidth", { configurable: true, value: 150 });
  await act(async () => resize()); expect(list.classList.contains("compact")).toBe(true);
  expect(host.querySelector<HTMLButtonElement>('[role="tab"]')?.title).toBe("heartie.net");
  Object.defineProperty(list, "clientWidth", { configurable: true, value: 600 });
  await act(async () => resize()); expect(list.classList.contains("compact")).toBe(false);
});
