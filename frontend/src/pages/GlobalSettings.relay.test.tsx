// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { GlobalSettings } from "./GlobalSettings";
import type { Account, SEOAPIStatus } from "../types";

const { api } = vi.hoisted(() => ({ api: {
  connections: vi.fn(async () => []),
  googleConfigured: vi.fn(async () => true),
  bingKeys: vi.fn(async () => []),
  cfKeys: vi.fn(async () => []),
  seoAPIStatus: vi.fn(),
} }));
vi.mock("../api", () => ({ api, errText: String, onEvent: () => () => {}, signedOut: { signedIn: false } }));

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  vi.clearAllMocks();
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });

async function render(signedIn: boolean, onLogin = vi.fn()) {
  const account = { signedIn, plan: "pro", creditsUsed: 3, creditsLimit: 100, creditsMonth: "2026-12" } as Account;
  const status: SEOAPIStatus = { signedIn: true, plan: "pro", creditsUsed: 10, creditsLimit: 100, creditsMonth: "2026-12", tools: [{ name: "lookup_keywords", label: "关键词查量", maxCredits: 1.5, enabled: true }] };
  api.seoAPIStatus.mockResolvedValue(status);
  await act(async () => root.render(<GlobalSettings account={account} info={null} sites={[]} onAccount={vi.fn()} onLogin={onLogin} onSitesChanged={vi.fn()} onModelChanged={vi.fn()} onOpenSiteSettings={vi.fn()} initialCategory="数据源账号" onDone={vi.fn()} onAdd={vi.fn()} />));
}

it("shows one relay panel with monthly credits, catalog pricing and free PageSpeed", async () => {
  await render(true);
  const panel = Array.from(host.querySelectorAll("section")).find((p) => p.querySelector("h2")?.textContent === "SEO 数据（SiteMoment 中转）");
  expect(panel?.textContent).toContain("本月已用 10 / 100 积分");
  expect(panel?.textContent).toContain("关键词查量");
  expect(panel?.textContent).toContain("最多 1.5 积分");
  expect(panel?.textContent).toContain("命中缓存免费");
  expect(panel?.textContent).toContain("免费 · 0 积分");
  const fields = Array.from(host.querySelectorAll("input")).map((input) => input.placeholder).join(" ");
  expect(fields).toContain("Bing Webmaster API key");
  expect(fields).toContain("Cloudflare API Token");
  expect(fields).not.toMatch(/PageSpeed|web.cafe|Bright Data/);
});

it("offers SiteMoment login when signed out", async () => {
  const login = vi.fn();
  await render(false, login);
  expect(host.textContent).toContain("登录 SiteMoment 后可用");
  expect(api.seoAPIStatus).not.toHaveBeenCalled();
  const button = Array.from(host.querySelectorAll("button")).find((b) => b.textContent === "登录 SiteMoment");
  await act(async () => button?.click());
  expect(login).toHaveBeenCalledOnce();
});
