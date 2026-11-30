// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { SitePicker } from "./SitePicker";
import type { Site } from "../types";
import type { Tab } from "../tabs";
let root: Root, host: HTMLDivElement, trigger: HTMLButtonElement;
const sites = [{ id: 1, host: "heartie.net" }, { id: 2, host: "kition.ai" }] as Site[];
const tabs: Tab[] = [{ id: "a", kind: "site", siteId: 1, page: "search", view: {} }];
const pick = vi.fn(), close = vi.fn(), add = vi.fn(), manage = vi.fn();
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true); vi.clearAllMocks();
  trigger = document.createElement("button"); document.body.append(trigger); trigger.focus();
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); trigger.remove(); vi.unstubAllGlobals(); });
const render = async (mode: "open" | "replace") => act(async () => root.render(<SitePicker mode={mode} sites={sites} tabs={tabs} scores={{}} statuses={{}} onPick={pick} onClose={close} onAdd={add} onManage={manage} />));
const key = async (name: string, shiftKey = false) => act(async () => { document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: name, shiftKey, bubbles: true })); });
it("searches and selects with arrows/Enter in open mode and restores focus on dismissal", async () => {
  await render("open");
  const input = host.querySelector<HTMLInputElement>('[role="combobox"]')!;
  expect(document.activeElement).toBe(input); expect(input.getAttribute("aria-expanded")).toBe("true");
  expect(host.querySelector('[role="listbox"]')?.textContent).toContain("已打开");
  await key("ArrowDown"); await key("Enter"); expect(pick).toHaveBeenLastCalledWith({ kind: "site", siteId: 1 });
  await key("ArrowUp"); await key("Enter"); expect(pick).toHaveBeenLastCalledWith({ kind: "all" });
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "kition");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(host.querySelectorAll('[role="option"]')).toHaveLength(1);
  await key("Enter"); expect(pick).toHaveBeenLastCalledWith({ kind: "site", siteId: 2 });
  await key("Escape"); expect(close).toHaveBeenCalledOnce();
  await act(async () => root.render(null)); expect(document.activeElement).toBe(trigger);
});
it("exposes replacement semantics, traps focus, and offers add/manage actions", async () => {
  await render("replace");
  expect(host.querySelector('[role="dialog"]')?.getAttribute("aria-label")).toBe("更换当前标签站点");
  await key("Tab", true); expect(document.activeElement?.textContent).toBe("⚙ 管理站点");
  await act(async () => (document.activeElement as HTMLButtonElement).click()); expect(manage).toHaveBeenCalledOnce();
  await key("Tab"); expect(document.activeElement?.getAttribute("role")).toBe("combobox");
  await act(async () => host.querySelector<HTMLButtonElement>(".picker-footer button")!.click()); expect(add).toHaveBeenCalledOnce();
  await act(async () => (host.querySelectorAll('[role="option"]')[2] as HTMLElement).click()); expect(pick).toHaveBeenCalledWith({ kind: "site", siteId: 2 });
});
