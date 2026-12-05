import type { Site } from "./types";

export type Page =
  "overview" | "search" | "traffic" | "product" | "outreach" | "keywords" | "backlinks" | "health" | "skills" | "tasks" | "reports" | "site-settings";
export type Tab = {
  id: string;
  kind: "site" | "all";
  siteId?: number;
  page: Page;
  view: Record<string, unknown>;
  sessionId?: number | null;
};
export type TabsState = { tabs: Tab[]; activeTab: string; error?: string };
export type TabTarget = { kind: "site"; siteId: number } | { kind: "all" };
export const MAX_TABS = 12;
export const sitePages: [Page, string, string][] = [
  ["overview", "◧", "概览"],
  ["search", "⌖", "搜索"],
  ["traffic", "◔", "流量"],
  ["product", "◈", "产品"],
  ["outreach", "✉", "外联"],
  ["keywords", "⌕", "关键词"],
  ["backlinks", "⛓", "外链"],
  ["health", "✚", "体检"],
  ["skills", "✦", "Skills"],
  ["tasks", "☑", "任务"],
  ["reports", "▤", "报告"],
  ["site-settings", "⚙", "站点设置"],
];
/** The 全部站点 tab's pages: the side-by-side overview, and outreach across every site. */
export const allPages = sitePages.filter(([page]) => page === "overview" || page === "outreach");
let tabSequence = 0;
export const newTab = (target: TabTarget): Tab => ({
  ...target,
  id: globalThis.crypto?.randomUUID?.() ?? `tab-${Date.now().toString(36)}-${++tabSequence}`,
  page: "overview",
  view: {},
});
export const initialTabs = (): TabsState => {
  const tab = newTab({ kind: "all" });
  return { tabs: [tab], activeTab: tab.id };
};
export const sameTarget = (tab: Tab, target: TabTarget) =>
  tab.kind === target.kind && (target.kind === "all" || tab.siteId === target.siteId);

export function restoreTabs(values: Record<string, string>, sites: Site[]): TabsState {
  try {
    const parsed: unknown = JSON.parse(values["ui.tabs"] || "null");
    if (!Array.isArray(parsed)) {
      const tab = newTab(sites[0] ? { kind: "site", siteId: sites[0].id } : { kind: "all" });
      return { tabs: [tab], activeTab: tab.id };
    }
    const tabs: Tab[] = [];
    for (const t of parsed) {
      if (!t || typeof t.id !== "string" || !t.id || t.id.length > 100 || tabs.some((v) => v.id === t.id)) continue;
      if (t.kind !== "all" && (t.kind !== "site" || !sites.some((s) => s.id === t.siteId))) continue;
      if (tabs.some((v) => sameTarget(v, t))) continue;
      tabs.push({
        id: t.id,
        kind: t.kind,
        ...(t.kind === "site" ? { siteId: t.siteId } : {}),
        page: (t.kind === "all" ? allPages : sitePages).some(([page]) => page === t.page) ? t.page : "overview",
        view: t.view && typeof t.view === "object" && !Array.isArray(t.view) ? t.view : {},
        sessionId: Number.isSafeInteger(t.sessionId) && t.sessionId > 0 ? t.sessionId : null,
      });
      if (tabs.length === MAX_TABS) break;
    }
    if (!tabs.length) return initialTabs();
    let active: unknown;
    try {
      active = JSON.parse(values["ui.activeTab"] || "null");
    } catch {
      /* select first */
    }
    return { tabs, activeTab: tabs.find((t) => t.id === active)?.id ?? tabs[0].id };
  } catch {
    return initialTabs();
  }
}

export type TabsAction =
  | { type: "restore"; state: TabsState }
  | { type: "open" | "replace"; target: TabTarget; page?: Page; days?: number }
  | { type: "close"; id: string }
  | { type: "select"; id: string }
  | { type: "move"; id: string; to: string }
  | { type: "update"; id: string; patch: Partial<Pick<Tab, "page" | "view" | "sessionId">> }
  | { type: "sites"; sites: Site[] };
export function tabsReducer(state: TabsState, action: TabsAction): TabsState {
  switch (action.type) {
    case "restore":
      return action.state;
    case "select":
      return state.tabs.some((t) => t.id === action.id) ? { ...state, activeTab: action.id, error: undefined } : state;
    case "open":
    case "replace": {
      const existing = state.tabs.find((t) => sameTarget(t, action.target));
      if (!existing && action.type === "open" && state.tabs.length >= MAX_TABS)
        return { ...state, error: "最多打开 12 个标签，请先关闭一些标签。" };
      const tab = existing ?? newTab(action.target);
      const selected = {
        ...tab,
        page: action.page ?? tab.page,
        view: action.days ? { ...tab.view, [`${action.page ?? "overview"}.days`]: action.days } : tab.view,
      };
      return {
        tabs: existing
          ? state.tabs.map((t) => (t.id === tab.id ? selected : t))
          : action.type === "replace"
            ? state.tabs.map((t) => (t.id === state.activeTab ? selected : t))
            : [...state.tabs, selected],
        activeTab: tab.id,
      };
    }
    case "close": {
      const index = state.tabs.findIndex((t) => t.id === action.id);
      if (index < 0) return state;
      const tabs = state.tabs.filter((t) => t.id !== action.id);
      if (!tabs.length) return initialTabs();
      return {
        tabs,
        activeTab: state.activeTab === action.id ? tabs[Math.min(index, tabs.length - 1)].id : state.activeTab,
      };
    }
    case "move": {
      const tabs = [...state.tabs];
      const from = tabs.findIndex((t) => t.id === action.id),
        to = tabs.findIndex((t) => t.id === action.to);
      if (from < 0 || to < 0 || from === to) return state;
      tabs.splice(to, 0, tabs.splice(from, 1)[0]);
      return { ...state, tabs };
    }
    case "update":
      if (
        !state.tabs.some(
          (t) =>
            t.id === action.id && Object.entries(action.patch).some(([key, value]) => t[key as keyof Tab] !== value),
        )
      )
        return state;
      return { ...state, tabs: state.tabs.map((t) => (t.id === action.id ? { ...t, ...action.patch } : t)) };
    case "sites": {
      const tabs = state.tabs.filter((t) => t.kind === "all" || action.sites.some((s) => s.id === t.siteId));
      if (tabs.length === state.tabs.length) return state;
      return tabs.length
        ? { tabs, activeTab: tabs.some((t) => t.id === state.activeTab) ? state.activeTab : tabs[0].id }
        : initialTabs();
    }
  }
}

/** Stable ordering for the global site list and picker; new sites go at the end. */
export function orderSites(sites: Site[], ids: number[]): Site[] {
  const order = new Map(ids.map((id, i) => [id, i]));
  return [...sites].sort((a, b) => (order.get(a.id) ?? ids.length) - (order.get(b.id) ?? ids.length));
}
export function restoreSiteOrder(value: string | undefined): number[] {
  try {
    const ids: unknown = JSON.parse(value || "[]");
    return Array.isArray(ids) ? [...new Set(ids.filter((id) => Number.isSafeInteger(id) && id > 0))] : [];
  } catch {
    return [];
  }
}
