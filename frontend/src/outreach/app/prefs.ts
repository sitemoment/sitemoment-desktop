import { useSyncExternalStore } from "react";

export type ThemeChoice = "system" | "light" | "dark";
export type Density = "comfortable" | "compact";
export type Prefs = { theme: ThemeChoice; density: Density };

// Kept apart from SiteMoment's own settings; the outreach styles read the attributes as
// data-odx-theme / data-odx-density (vite.config.ts scopes them).
const KEY = "gc.ui";
const media = window.matchMedia("(prefers-color-scheme: dark)");
const listeners = new Set<() => void>();

function load(): Prefs {
  try {
    const saved = JSON.parse(localStorage.getItem(KEY) || "{}");
    return {
      // Dark by default, like the rest of SiteMoment.
      theme: ["system", "light", "dark"].includes(saved.theme) ? saved.theme : "dark",
      density: saved.density === "compact" ? "compact" : "comfortable",
    };
  } catch {
    return { theme: "dark", density: "comfortable" };
  }
}

let prefs = load();
let scheme: "light" | "dark" = resolve(prefs.theme);

function resolve(theme: ThemeChoice) {
  return theme === "system" ? (media.matches ? "dark" : "light") : theme;
}

function apply() {
  scheme = resolve(prefs.theme);
  const root = document.documentElement;
  root.dataset.odxTheme = scheme;
  root.dataset.odxDensity = prefs.density;
  listeners.forEach((fn) => fn());
}

export function setPrefs(next: Partial<Prefs>) {
  prefs = { ...prefs, ...next };
  try {
    localStorage.setItem(KEY, JSON.stringify(prefs));
  } catch {
    /* Preferences are optional. */
  }
  apply();
}

function subscribe(fn: () => void) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

media.addEventListener("change", () => {
  if (prefs.theme === "system") apply();
});
apply();

export function usePrefs() {
  return useSyncExternalStore(subscribe, () => prefs);
}

// The project scope ("" every project, NO_PROJECT in domain.ts, or a project's name) is remembered
// per workspace folder, on this computer only; it is not stored in the workspace.
const scopeKey = (root: string) => `gc.project:${root}`;
export function savedProjectScope(root: string) {
  try {
    return root ? localStorage.getItem(scopeKey(root)) || "" : "";
  } catch {
    return "";
  }
}
export function saveProjectScope(root: string, scope: string) {
  try {
    if (scope) localStorage.setItem(scopeKey(root), scope);
    else localStorage.removeItem(scopeKey(root));
  } catch {
    /* Preferences are optional. */
  }
}

/** The resolved color scheme, for kit editors and the terminal. */
export function useScheme() {
  return useSyncExternalStore(subscribe, () => scheme);
}
export const currentScheme = () => scheme;
