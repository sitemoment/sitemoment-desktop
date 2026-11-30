import { describe, expect, it } from "vitest";
import { initialTabs, MAX_TABS, restoreTabs, tabsReducer, type Tab, type TabsState } from "./tabs";
import type { Site } from "./types";
const sites = Array.from({ length: 15 }, (_, i) => ({ id: i + 1, host: `site${i + 1}.com` } as Site));
const open = (state: TabsState, siteId: number) => tabsReducer(state, { type: "open", target: { kind: "site", siteId } });

describe("site tabs", () => {
  it("opens uniquely, selects without resetting state, replaces and reorders", () => {
    let state = open(initialTabs(), 1);
    const a = state.activeTab;
    state = tabsReducer(state, { type: "update", id: a, patch: { page: "search", view: { "search.days": 90 }, sessionId: 7 } });
    state = open(state, 2);
    const b = state.activeTab;
    state = open(state, 1);
    expect(state.activeTab).toBe(a); expect(state.tabs).toHaveLength(3);
    expect(state.tabs.find((t) => t.id === a)).toMatchObject({ page: "search", view: { "search.days": 90 }, sessionId: 7 });
    state = tabsReducer(state, { type: "replace", target: { kind: "site", siteId: 2 } });
    expect(state.activeTab).toBe(b); expect(state.tabs).toHaveLength(3);
    state = tabsReducer(state, { type: "replace", target: { kind: "site", siteId: 3 } });
    expect(state.tabs.some((t) => t.siteId === 2)).toBe(false); expect(state.tabs).toHaveLength(3);
    state = tabsReducer(state, { type: "move", id: a, to: state.tabs[0].id });
    expect(state.tabs[0].id).toBe(a);
  });
  it("limits new tabs to 12 but permits selection and replacement at the limit", () => {
    let state = initialTabs();
    for (let i = 1; i < MAX_TABS; i++) state = open(state, i);
    expect(state.tabs).toHaveLength(12);
    const full = open(state, 12);
    expect(full.error).toContain("先关闭"); expect(full.tabs).toHaveLength(12);
    state = open(full, 1); expect(state.error).toBeUndefined();
    state = tabsReducer(state, { type: "replace", target: { kind: "site", siteId: 13 } });
    expect(state.tabs).toHaveLength(12); expect(state.tabs.some((t) => t.siteId === 13)).toBe(true);
  });
  it("closes next to the active tab, preserves inactive selection and keeps a final all-sites tab", () => {
    let state = open(open(initialTabs(), 1), 2);
    const active = state.activeTab;
    state = tabsReducer(state, { type: "close", id: state.tabs[0].id });
    expect(state.activeTab).toBe(active);
    state = tabsReducer(state, { type: "close", id: active });
    expect(state.tabs).toHaveLength(1); expect(state.tabs[0].siteId).toBe(1);
    state = tabsReducer(state, { type: "close", id: state.activeTab });
    expect(state.tabs).toHaveLength(1); expect(state.tabs[0].kind).toBe("all");
  });
  it("restores order, active tab, page, query state and session; filters deleted, duplicate and invalid entries", () => {
    const a: Tab = { id: "a", kind: "site", siteId: 1, page: "traffic", view: { "traffic.days": 90, "traffic:scroll": 400 }, sessionId: 2 };
    const all: Tab = { id: "all", kind: "all", page: "overview", view: {} };
    const saved = { "ui.tabs": JSON.stringify([a, { ...a, id: "dup" }, { ...a, id: "deleted", siteId: 99 }, null, {}, all]), "ui.activeTab": '"a"' };
    const restored = restoreTabs(saved, sites);
    expect(restored.tabs).toEqual([a, { ...all, sessionId: null }]); expect(restored.activeTab).toBe("a");
    expect(restoreTabs({ ...saved, "ui.activeTab": '"deleted"' }, sites).activeTab).toBe("a");
    const removed = tabsReducer(restored, { type: "sites", sites: [] });
    expect(removed.tabs.map((t) => t.kind)).toEqual(["all"]);
    expect(restoreTabs({ "ui.tabs": "broken" }, sites).tabs[0].kind).toBe("all");
    expect(restoreTabs({}, sites).tabs[0].siteId).toBe(1);
    expect(restoreTabs({ "ui.tabs": "[]" }, sites).tabs[0].kind).toBe("all");
  });
});

it("restores site list order and appends newly added sites", async () => {
  const { orderSites, restoreSiteOrder } = await import("./tabs");
  expect(orderSites(sites.slice(0, 3), [2, 1]).map((s) => s.id)).toEqual([2, 1, 3]);
  expect(restoreSiteOrder('[2,1,2,"3",null]')).toEqual([2, 1]);
  expect(restoreSiteOrder("bad")).toEqual([]);
});
