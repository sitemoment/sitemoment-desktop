// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { SourceBinding } from "./SourceBinding";
import { ModelSettingsPanel } from "./ModelSettings";
import { useConfirmation } from "./ConfirmDialog";
import type { Connection, ModelSettings, Site } from "../types";

const api = vi.hoisted(() => ({
  connections: vi.fn(), bingKeys: vi.fn(), properties: vi.fn(), gaProperties: vi.fn(), bingSites: vi.fn(),
  googleConfigured: vi.fn(), connectGoogle: vi.fn(), bindGSC: vi.fn(), bindGA: vi.fn(), bindBing: vi.fn(), addBingKey: vi.fn(),
  modelSettings: vi.fn(), setModelKey: vi.fn(), saveModelSettings: vi.fn(), testModel: vi.fn(),
}));
vi.mock("../api", () => ({ api, errText: String, openURL: vi.fn() }));
vi.mock("./GoogleAuthLink", () => ({ GoogleAuthLink: () => null }));
const site: Site = { id: 1, host: "example.com", name: "", googleAccount: "", gscProperty: "", gaAccount: "", gaProperty: "", bingAccount: "", bingSite: "", mxdpBase: "", createdAt: 0 };
const connection = (account: string): Connection => ({ kind: "google", account, createdAt: 1 });
const deferred = <T,>() => { let resolve!: (value: T) => void; const promise = new Promise<T>((r) => { resolve = r; }); return { promise, resolve }; };
let container: HTMLDivElement;
let root: Root;
const render = async (node: React.ReactNode) => { await act(async () => root.render(node)); };
const button = (text: string) => Array.from((document.querySelector("dialog") ?? document).querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent === text)!;
const click = async (text: string) => { await act(async () => button(text).click()); };
const select = (label: string) => container.querySelector<HTMLSelectElement>(`select[aria-label="${label}"]`)!;
// React 19 has no Simulate: set the value the way the browser does and send the event React
// listens to (input for text fields, change for selects).
const change = async (el: HTMLInputElement | HTMLSelectElement, value: string) => {
  await act(async () => {
    const proto = el instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
  });
};
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.resetAllMocks();
  api.connections.mockResolvedValue([connection("a"), connection("b")]);
  api.bingKeys.mockResolvedValue([connection("a"), connection("b")]);
  api.googleConfigured.mockResolvedValue(true);
  api.properties.mockResolvedValue([]); api.gaProperties.mockResolvedValue([]); api.bingSites.mockResolvedValue([]);
  api.bindGSC.mockResolvedValue(undefined); api.bindGA.mockResolvedValue(undefined); api.bindBing.mockResolvedValue(undefined);
  // jsdom has no modal implementation; actual focus isolation is provided by showModal in WebViews.
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute("open", ""); };
  HTMLDialogElement.prototype.close = function () { this.removeAttribute("open"); };
  container = document.createElement("div"); document.body.append(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); vi.unstubAllGlobals(); });

for (const source of ["gsc", "ga", "bing"] as const) {
  const label = { gsc: "Search Console", ga: "GA4", bing: "Bing" }[source];
  const items = source === "gsc" ? [{ siteUrl: "sc-domain:example.com" }] : source === "ga" ? [{ property: "properties/1", displayName: "example.com", accountName: "A" }] : [{ url: "https://example.com/", verified: true }];
  const load = () => source === "gsc" ? api.properties : source === "ga" ? api.gaProperties : api.bingSites;
  const save = () => source === "gsc" ? api.bindGSC : source === "ga" ? api.bindGA : api.bindBing;
  it(`${source}: clears previous selection during account changes and ignores old responses`, async () => {
    const a = deferred<unknown[]>(), b = deferred<unknown[]>();
    load().mockReturnValueOnce(a.promise).mockReturnValueOnce(b.promise).mockResolvedValue(items);
    await render(<SourceBinding source={source} site={site} onChanged={() => {}} initialEditing />);
    await change(select(`${label} 账号`), "b");
    expect(select(`${label} 资源`).value).toBe("");
    expect(button("绑定并开始同步").disabled).toBe(true);
    await act(async () => a.resolve(items));
    expect(select(`${label} 资源`).value).toBe("");
    await act(async () => b.resolve([]));
    expect(container.textContent).toContain("此账号没有可读资源");
    expect(button("绑定并开始同步").disabled).toBe(true);
    await click("重新读取资源");
    expect(button("绑定并开始同步").disabled).toBe(false);
    await click("绑定并开始同步");
    expect(save().mock.calls[0][1]).toBe("b");
  });
  it(`${source}: does not select unrelated resources and guards duplicate submissions`, async () => {
    const unrelated = source === "gsc" ? [{ siteUrl: "sc-domain:other.com" }] : source === "ga" ? [{ property: "properties/1", displayName: "other.com", accountName: "A" }] : [{ url: "https://other.com/", verified: true }];
    load().mockResolvedValue(unrelated);
    const pending = deferred<void>(); save().mockReturnValue(pending.promise);
    await render(<SourceBinding source={source} site={site} onChanged={() => {}} initialEditing />);
    expect(select(`${label} 资源`).value).toBe("");
    expect(container.textContent).toContain("未找到与 example.com 匹配的资源");
    await change(select(`${label} 资源`), select(`${label} 资源`).options[1].value);
    await act(async () => { const b = button("绑定并开始同步"); b.click(); b.click(); });
    expect(save()).toHaveBeenCalledTimes(1);
    expect(button("正在绑定…").disabled).toBe(true);
    await act(async () => pending.resolve());
    expect(container.textContent).toContain("已绑定，开始同步");
  });
}
it("distinguishes GSC failure, empty and loading; refreshes same-account authorization", async () => {
  api.connections.mockResolvedValue([connection("a")]);
  api.properties.mockRejectedValueOnce(new Error("no permission")).mockResolvedValue([]);
  api.connectGoogle.mockReturnValue(Promise.resolve(connection("a")));
  await render(<SourceBinding source="gsc" site={site} onChanged={() => {}} initialEditing />);
  expect(container.textContent).toContain("读取资源失败：Error: no permission");
  await click("连接 Google 账号");
  expect(api.properties).toHaveBeenCalledTimes(2);
  expect(container.textContent).toContain("此账号没有可读资源");
  expect(container.textContent).not.toContain("no permission");
});
it("confirms source removal and replacement, and marks missing credentials", async () => {
  api.connections.mockResolvedValue([]);
  await render(<SourceBinding source="gsc" site={{ ...site, googleAccount: "gone", gscProperty: "sc-domain:example.com" }} onChanged={() => {}} />);
  expect(container.textContent).toContain("需要重新授权");
  await click("解绑");
  expect(api.bindGSC).not.toHaveBeenCalled();
  expect(document.querySelector("dialog")?.textContent).toContain("每日、查询词、页面数据和同步记录");
  await click("取消");
  expect(api.bindGSC).not.toHaveBeenCalled();
  await click("解绑"); await click("删除本地数据并解绑");
  expect(api.bindGSC).toHaveBeenCalledWith(1, "", "");
});
it("offers inline Bing key setup and keeps the source editor open", async () => {
  api.bingKeys.mockResolvedValue([]);
  api.addBingKey.mockImplementation(async () => { api.bingKeys.mockResolvedValue([connection("new")]); return connection("new"); });
  api.bingSites.mockResolvedValue([{ url: "https://example.com/", verified: true }]);
  await render(<SourceBinding source="bing" site={site} onChanged={() => {}} initialEditing />);
  await change(container.querySelector("input")!, "some-key"); await click("添加 Bing key");
  expect(select("Bing 账号").value).toBe("new");
  expect(button("绑定并开始同步").disabled).toBe(false);
  expect(container.querySelector("input")!.value).toBe("");
});
it("focuses cancel, labels the dialog, handles Escape and restores trigger focus", async () => {
  function Example() { const [confirm, dialog] = useConfirmation(); return <><button onClick={() => confirm({ title: "删除对象", description: "范围", confirmLabel: "删除", action: async () => {} })}>触发</button>{dialog}</>; }
  await render(<Example />);
  button("触发").focus(); await click("触发");
  const dialog = document.querySelector("dialog")!;
  expect(dialog.getAttribute("role")).toBe("dialog");
  expect(document.getElementById(dialog.getAttribute("aria-labelledby")!)?.textContent).toBe("删除对象");
  expect(document.activeElement).toBe(button("取消"));
  await act(async () => { dialog.dispatchEvent(new Event("cancel", { cancelable: true })); });
  expect(document.querySelector("dialog")).toBeNull();
  expect(document.activeElement).toBe(button("触发"));
});
it("retains model drafts when saving a key, and saves current settings before testing", async () => {
  const saved: ModelSettings = { provider: "openai", label: "OpenAI", openaiBaseUrl: "old", openaiModel: "old-model", openaiKeySet: false, anthropicKeySet: false, anthropicModel: "", hostedModel: "" };
  api.modelSettings.mockResolvedValue(saved);
  api.setModelKey.mockResolvedValue({ ...saved, openaiKeySet: true });
  api.saveModelSettings.mockImplementation(async (s) => s);
  api.testModel.mockResolvedValue("ok");
  await render(<ModelSettingsPanel account={null} onChanged={() => {}} />);
  const inputs = container.querySelectorAll<HTMLInputElement>("input:not([type=radio])");
  await change(inputs[0], "https://draft.example/v1"); await change(inputs[1], "draft-model"); await change(inputs[2], "key");
  await click("保存 key");
  expect(inputs[0].value).toBe("https://draft.example/v1"); expect(inputs[1].value).toBe("draft-model");
  await click("保存并测试");
  expect(api.saveModelSettings).toHaveBeenCalledWith(expect.objectContaining({ openaiBaseUrl: "https://draft.example/v1", openaiModel: "draft-model", openaiKeySet: true }));
  expect(api.saveModelSettings.mock.invocationCallOrder[0]).toBeLessThan(api.testModel.mock.invocationCallOrder[0]);
});
it("confirms replacing a resource, and explains preservation when only its account changes", async () => {
  api.properties.mockResolvedValue([{ siteUrl: "https://example.com/" }, { siteUrl: "sc-domain:example.com" }]);
  const bound = { ...site, googleAccount: "a", gscProperty: "sc-domain:example.com" };
  await render(<SourceBinding source="gsc" site={bound} onChanged={() => {}} initialEditing />);
  await change(select("Search Console 资源"), "https://example.com/");
  await click("绑定并开始同步");
  expect(api.bindGSC).not.toHaveBeenCalled();
  expect(document.querySelector("dialog")?.textContent).toContain("需要重新同步");
  await click("取消");
  await change(select("Search Console 账号"), "b");
  await change(select("Search Console 资源"), "sc-domain:example.com");
  await click("绑定并开始同步");
  expect(document.querySelector("dialog")?.textContent).toContain("资源未变，仅更换授权账号，保留已有本地数据");
  await click("更换授权并保留本地数据");
  expect(api.bindGSC).toHaveBeenCalledWith(1, "b", "sc-domain:example.com");
});
it("keeps failed destructive operations open with a retry and prevents duplicate confirmation", async () => {
  const pending = deferred<void>();
  api.bindGSC.mockRejectedValueOnce(new Error("failed")).mockReturnValueOnce(pending.promise);
  await render(<SourceBinding source="gsc" site={{ ...site, googleAccount: "a", gscProperty: "sc-domain:example.com" }} onChanged={() => {}} />);
  await click("解绑"); await click("删除本地数据并解绑");
  expect(document.querySelector("dialog")?.textContent).toContain("Error: failed");
  await act(async () => { const b = button("删除本地数据并解绑"); b.click(); b.click(); });
  expect(api.bindGSC).toHaveBeenCalledTimes(2);
  await act(async () => pending.resolve());
  expect(document.querySelector("dialog")).toBeNull();
});
