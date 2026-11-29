// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { AgentEvent, SessionView, Site, Transcript } from "../types";
import { AgentPanel } from "./AgentPanel";

const { api, listeners } = vi.hoisted(() => ({
  api: { sessions: vi.fn(), transcript: vi.fn(), createSession: vi.fn(), send: vi.fn(), stop: vi.fn(), confirm: vi.fn(), setMode: vi.fn(), deleteSession: vi.fn(), modelLabel: vi.fn() },
  listeners: new Set<(event: AgentEvent) => void>(),
}));
vi.mock("../api", () => ({ api, errText: String, onEvent: (_: string, cb: (event: AgentEvent) => void) => {
  listeners.add(cb);
  return () => listeners.delete(cb);
} }));

const site: Site = { id: 1, host: "a.example", name: "", googleAccount: "", gscProperty: "", gaAccount: "", gaProperty: "", bingAccount: "", bingSite: "", mxdpBase: "", createdAt: 0 };
const a: SessionView = { id: 1, siteId: 1, title: "会话 A", spendMode: "confirm", status: "idle", credits: 0, updatedAt: 0 };
const b: SessionView = { ...a, id: 2, title: "会话 B" };
const transcript = (session: SessionView, text = session.title): Transcript => ({ session, items: [{ kind: "answer", text, turn: 1, at: 1 }], pending: null });
function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}
let root: Root;
let container: HTMLDivElement;
const settings = vi.fn();
const render = async (s = site, tabScope: "site" | "all" = "site") => { await act(async () => root.render(<AgentPanel site={s} tabScope={tabScope} account={null} modelRev={0} onOpenSettings={settings} />)); };
const button = (text: string) => Array.from(container.querySelectorAll<HTMLButtonElement>("button")).find((el) => el.textContent === text)!;
const click = async (el: HTMLElement) => { await act(async () => el.click()); };
const choose = async (label: string, value: string) => {
  await act(async () => {
    const el = container.querySelector<HTMLSelectElement>(`select[aria-label="${label}"]`)!;
    el.value = value;
    el.dispatchEvent(new Event("change", { bubbles: true }));
  });
};
const draft = () => container.querySelector("textarea")!;
const type = async (text: string) => {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(draft(), text);
    draft().dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const finish = (id: number) => { for (const listener of listeners) listener({ type: "turn_finished", sessionId: id, turn: 1, status: "idle", credits: 0 }); };
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.resetAllMocks();
  listeners.clear();
  localStorage.clear();
  api.sessions.mockResolvedValue([a, b]);
  api.transcript.mockImplementation(async (id: number) => transcript(id === 1 ? a : b));
  api.modelLabel.mockResolvedValue("测试模型");
  api.send.mockResolvedValue(undefined);
  api.deleteSession.mockResolvedValue(undefined);
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

it("only refreshes the list when a background session finishes", async () => {
  await render();
  await choose("会话", "2");
  const count = api.transcript.mock.calls.length;
  await act(async () => finish(1));
  expect(api.transcript).toHaveBeenCalledTimes(count);
  expect(container.querySelector(".agent-log")?.textContent).toContain("会话 B");
  expect(container.querySelector<HTMLSelectElement>('[aria-label="会话"]')?.value).toBe("2");
});

it("ignores a transcript that returns after switching sessions", async () => {
  const old = deferred<Transcript>();
  api.transcript.mockImplementation((id: number) => id === 1 ? old.promise : Promise.resolve(transcript(b)));
  await render();
  await choose("会话", "2");
  await act(async () => old.resolve(transcript(a, "旧内容")));
  expect(container.querySelector(".agent-log")?.textContent).toContain("会话 B");
  expect(container.textContent).not.toContain("旧内容");
});

it("uses the newest transcript request even for the same session", async () => {
  await render();
  const old = deferred<Transcript>(), latest = deferred<Transcript>();
  api.transcript.mockReturnValueOnce(old.promise).mockReturnValueOnce(latest.promise);
  await act(async () => finish(1));
  await act(async () => finish(1));
  await act(async () => latest.resolve(transcript(a, "最新内容")));
  await act(async () => old.resolve(transcript(a, "旧内容")));
  expect(container.textContent).toContain("最新内容");
  expect(container.textContent).not.toContain("旧内容");
});

it("ignores old transcript errors after switching sites", async () => {
  const old = deferred<Transcript>();
  api.transcript.mockReturnValueOnce(old.promise);
  await render();
  api.sessions.mockResolvedValue([b]);
  await render({ ...site, id: 2, host: "b.example" });
  await act(async () => old.reject(new Error("旧站点错误")));
  expect(container.textContent).not.toContain("旧站点错误");
  expect(container.querySelector(".agent-log")?.textContent).toContain("会话 B");
});

it("binds deletion confirmation to its title and clears it on session and site changes", async () => {
  await render();
  await click(button("删除"));
  expect(container.querySelector('[aria-label="删除会话确认"]')?.textContent).toContain("会话 A");
  await choose("会话", "2");
  expect(button("确认删除")).toBeUndefined();
  await click(button("删除"));
  expect(api.deleteSession).not.toHaveBeenCalled();
  expect(container.querySelector('[aria-label="删除会话确认"]')?.textContent).toContain("会话 B");
  api.sessions.mockResolvedValue([a]);
  await render({ ...site, id: 2 });
  expect(button("确认删除")).toBeUndefined();
  await click(button("删除"));
  await click(button("确认删除"));
  expect(api.deleteSession).toHaveBeenCalledExactlyOnceWith(1);
});

it("clears deletion confirmation on site changes even in the all-sites scope", async () => {
  await render(site, "all");
  await click(button("删除"));
  expect(button("确认删除")).toBeDefined();
  await render({ ...site, id: 2 }, "all");
  expect(button("确认删除")).toBeUndefined();
  expect(api.deleteSession).not.toHaveBeenCalled();
});

it("lets the first question explicitly select its spend mode and retains a rejected draft", async () => {
  api.sessions.mockResolvedValue([]);
  api.createSession.mockResolvedValue({ ...a, spendMode: "auto" });
  api.transcript.mockResolvedValue({ session: { ...a, spendMode: "auto" }, items: [], pending: null });
  api.send.mockRejectedValueOnce(new Error("模型未配置"));
  await render();
  await choose("付费数据模式", "auto");
  expect(container.textContent).toContain("付费数据每轮最多 20 积分");
  await type("很长的问题草稿");
  await click(container.querySelector('[aria-label="发送"]')!);
  expect(api.createSession).toHaveBeenCalledExactlyOnceWith(1, "auto");
  expect(draft().value).toBe("很长的问题草稿");
  expect(container.textContent).toContain("模型未配置");
  await click(button("重新发送"));
  expect(api.createSession).toHaveBeenCalledTimes(1);
  expect(api.send).toHaveBeenCalledTimes(2);
  expect(draft().value).toBe("");
});

it("does not let a list read from before Create erase the first question", async () => {
  api.sessions.mockResolvedValue([]);
  const creation = deferred<SessionView>(), oldList = deferred<SessionView[]>();
  api.createSession.mockReturnValue(creation.promise);
  await render();
  await type("第一问");
  await click(container.querySelector('[aria-label="发送"]')!);
  api.sessions.mockReturnValueOnce(oldList.promise);
  await act(async () => finish(999));
  await act(async () => creation.resolve(a));
  await act(async () => oldList.resolve([]));
  expect(container.querySelector<HTMLSelectElement>('[aria-label="会话"]')?.value).toBe("1");
  expect(container.querySelector(".msg-user")?.textContent).toBe("第一问");
  expect(api.send).toHaveBeenCalledExactlyOnceWith(1, "第一问");
});

it("guards duplicate Enter submits and preserves edits made while Send is pending", async () => {
  const pending = deferred<void>();
  api.send.mockReturnValue(pending.promise);
  await render();
  await type("提交的问题");
  await act(async () => {
    draft().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    draft().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
  });
  expect(api.send).toHaveBeenCalledExactlyOnceWith(1, "提交的问题");
  expect(draft().value).toBe("提交的问题");
  await type("下一条草稿");
  await act(async () => pending.resolve());
  expect(draft().value).toBe("下一条草稿");
});

it("keeps a rejected question in an existing session after reloading accepted messages", async () => {
  await render();
  api.send.mockRejectedValue(new Error("服务调用失败"));
  await type("尚未被接受的问题");
  await click(container.querySelector('[aria-label="发送"]')!);
  expect(api.createSession).not.toHaveBeenCalled();
  expect(draft().value).toBe("尚未被接受的问题");
  expect(container.querySelector(".agent-log")?.textContent).not.toContain("尚未被接受的问题");
  expect(button("重新发送").disabled).toBe(false);
});

it("shows persisted errors after reload with retry and model configuration actions", async () => {
  api.transcript.mockResolvedValue({ session: a, pending: null, items: [
    { kind: "user", text: "原问题", turn: 1, at: 1 },
    { kind: "error", text: "本月额度已用完", turn: 1, at: 2 },
  ] } satisfies Transcript);
  await render();
  expect(container.querySelector(".msg-err")?.textContent).toContain("本月额度已用完");
  await click(button("配置模型"));
  expect(settings).toHaveBeenCalledOnce();
  await click(button("重试"));
  expect(api.send).toHaveBeenCalledExactlyOnceWith(1, "原问题");
});

it("passes the visible mode when creating a session with the plus button", async () => {
  api.sessions.mockResolvedValue([]);
  api.createSession.mockResolvedValue({ ...a, spendMode: "free_only" });
  await render();
  await choose("付费数据模式", "free_only");
  api.sessions.mockResolvedValue([{ ...a, spendMode: "free_only" }]);
  await click(container.querySelector('[title="新会话"]')!);
  expect(api.createSession).toHaveBeenCalledExactlyOnceWith(1, "free_only");
  expect(container.querySelector<HTMLSelectElement>('[aria-label="付费数据模式"]')?.value).toBe("free_only");
});

it("restores the tab's chosen session and reports selection and deletion", async () => {
  const changed = vi.fn();
  await act(async () => root.render(<AgentPanel site={site} tabScope="site" initialSessionId={2} onSessionChange={changed} account={null} modelRev={0} onOpenSettings={settings} />));
  expect(container.querySelector<HTMLSelectElement>('[aria-label="会话"]')?.value).toBe("2");
  expect(api.sessions).toHaveBeenCalledWith(1);
  await choose("会话", "1"); expect(changed).toHaveBeenLastCalledWith(1);
  await click(button("删除")); api.sessions.mockResolvedValue([]); await click(button("确认删除"));
  expect(changed).toHaveBeenLastCalledWith(null);
});

it("uses cross-site sessions for the all-sites tab without a site prop", async () => {
  api.sessions.mockResolvedValue([]);
  await act(async () => root.render(<AgentPanel site={null} tabScope="all" account={null} modelRev={0} onOpenSettings={settings} />));
  expect(api.sessions).toHaveBeenCalledWith(0);
  expect(container.querySelector<HTMLTextAreaElement>("textarea")?.disabled).toBe(false);
  expect(container.textContent).toContain("跨站点问 Agent");
});
