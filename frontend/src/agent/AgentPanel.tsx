import { useCallback, useEffect, useLayoutEffect, useReducer, useRef, useState } from "react";
import { askAgentEvent, type AskAgentDetail } from "./ask";
import { api, errText, onEvent } from "../api";
import { fmtCredits } from "../format";
import type { Account, AgentEvent, Item, SessionView, Site, SpendMode } from "../types";
import { ConfirmBar } from "./ConfirmBar";
import { MarkdownView } from "./markdown";
import { agentReducer, emptyAgent } from "./reducer";
import { scopeSiteId, type AgentScope } from "./scope";
import { ToolCard } from "./ToolCard";
import { CliAgentPanel } from "./CliAgentPanel";

const modeLabel: Record<SpendMode, string> = { free_only: "只用免费数据", confirm: "付费数据：先确认", auto: "付费数据：自动" };

/** Groups consecutive tool items so they render in one box, as in the mockup. */
function groups(items: Item[]): (Item | Item[])[] {
  const out: (Item | Item[])[] = [];
  for (const it of items) {
    const last = out[out.length - 1];
    if (it.kind === "tool" && Array.isArray(last)) last.push(it);
    else out.push(it.kind === "tool" ? [it] : it);
  }
  return out;
}

function ItemView({ item, onRetry, onOpenSettings }: { item: Item; onRetry?: () => void; onOpenSettings: () => void }) {
  switch (item.kind) {
    case "user": return <div className="msg msg-user">{item.text}</div>;
    case "note": return <div className="msg msg-note"><MarkdownView text={item.text ?? ""} /></div>;
    case "answer": return (
      <div className="msg msg-ai">
        <MarkdownView text={item.text ?? ""} />
        <div className="msg-actions"><button onClick={() => navigator.clipboard?.writeText(item.text ?? "")}>复制</button></div>
      </div>
    );
    case "error":
    case "stopped": return <div className={item.kind === "error" ? "msg msg-err" : "msg msg-stop"}>
      {item.text}
      <div className="msg-actions">
        {onRetry && <button onClick={onRetry}>重试</button>}
        {item.kind === "error" && <button onClick={onOpenSettings}>配置模型</button>}
      </div>
    </div>;
    default: return null;
  }
}

/** The right-hand Agent panel: supports Orca-style local CLI Agents (Claude/Agy/Codex/Gemini/Grok/Cursor) and built-in API SEO Agent. */
export function AgentPanel({ site, account, modelRev, onOpenSettings, onOpenCliSettings, onSiteChanged, cwdOverride, tabScope, initialSessionId, onSessionChange, active = true }: {
  site: Site | null; account: Account | null; modelRev: number; onOpenSettings: () => void;
  onOpenCliSettings?: () => void; onSiteChanged?: () => void; cwdOverride?: string;
  tabScope?: AgentScope; initialSessionId?: number | null; onSessionChange?: (id: number | null) => void; active?: boolean;
}) {
  const cliSupported = typeof api.cliAgentState === "function";
  const [agentMode, setAgentMode] = useState<"cli" | "api">(() => {
    if (!cliSupported) return "api";
    return localStorage.getItem("agentMode") === "api" ? "api" : "cli";
  });
  const switchMode = (next: "cli" | "api") => {
    setAgentMode(next);
    try { localStorage.setItem("agentMode", next); } catch { /* ignore */ }
  };
  const [panelWidth, setPanelWidth] = useState<number>(() => {
    const saved = Number(localStorage.getItem("agentPanelWidth"));
    if (Number.isFinite(saved) && saved >= 340 && saved <= 960) return saved;
    return cliSupported ? 480 : 380;
  });
  const startResize = (e: React.MouseEvent) => {
    e.preventDefault();
    const startX = e.clientX;
    const startW = panelWidth;
    const onMove = (ev: MouseEvent) => {
      const next = Math.min(960, Math.max(340, startW + (startX - ev.clientX)));
      setPanelWidth(next);
    };
    const onUp = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      setPanelWidth((w) => {
        try { localStorage.setItem("agentPanelWidth", String(w)); } catch { /* ignore */ }
        return w;
      });
    };
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  };
  const agentModeRef = useRef(agentMode);
  agentModeRef.current = agentMode;
  const selectedCallback = useRef(onSessionChange); selectedCallback.current = onSessionChange;
  const [sessions, setSessions] = useState<SessionView[]>([]);
  const [sessionId, setSessionId] = useState<number | null>(null);
  const [state, dispatch] = useReducer(agentReducer, emptyAgent);
  const [text, setText] = useState("");
  const [model, setModel] = useState("");
  const [modelErr, setModelErr] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [confirmDeleteId, setConfirmDeleteId] = useState<number | null>(null);
  const [draftMode, setDraftMode] = useState<SpendMode>("confirm");
  const logRef = useRef<HTMLDivElement>(null);
  const busyRef = useRef(false);
  const sessionRef = useRef<number | null>(null);
  const transcriptRequest = useRef(0);
  const sessionsRequest = useRef(0);
  const scopeRevision = useRef(0);
  const seededSession = useRef<number | null>(null);
  const siteId = scopeSiteId(site, tabScope ?? "site");
  const all = siteId === 0;
  // The scope (site or 全部站点) the panel shows now: a session list that
  // comes back after the scope or the site changed is for the other scope.
  const siteRef = useRef(siteId);
  const selectSession = useCallback((id: number | null, seed?: SessionView) => {
    if (sessionRef.current === id) return;
    sessionRef.current = id;
    transcriptRequest.current++;
    // A list read started before Create cannot contain this new session.
    if (seed) sessionsRequest.current++;
    seededSession.current = seed?.id ?? null;
    setSessionId(id);
    setConfirmDeleteId(null);
    setErr("");
    dispatch(seed ? { type: "load", transcript: { session: seed, items: [], pending: null } } : { type: "clear" });
  }, []);
  useLayoutEffect(() => {
    siteRef.current = siteId;
    setSessions([]);
    selectSession(null);
    setConfirmDeleteId(null);
    setErr("");
    return () => {
      siteRef.current = null;
      scopeRevision.current++;
      transcriptRequest.current++;
      sessionsRequest.current++;
    };
  }, [siteId, selectSession]);
  // 全部站点 keeps the same session scope when the selected site changes.
  useLayoutEffect(() => { setConfirmDeleteId(null); }, [site?.id]);

  const loadModel = useCallback(() => {
    api.modelLabel().then((l) => { setModel(l); setModelErr(""); }, (e) => { setModel(""); setModelErr(errText(e)); });
  }, []);
  const loadSessions = useCallback(async (keep?: number | null) => {
    if (siteId === null) return;
    const request = ++sessionsRequest.current;
    let list: SessionView[];
    try { list = await api.sessions(siteId); } catch (e) {
      if (siteRef.current === siteId && request === sessionsRequest.current) setErr(errText(e));
      return;
    }
    if (siteRef.current !== siteId || request !== sessionsRequest.current) return;
    setSessions(list);
    const want = keep !== undefined ? keep : sessionRef.current;
    const selected = want !== null && list.some((s) => s.id === want) ? want : list[0]?.id ?? null;
    selectSession(selected);
    selectedCallback.current?.(selected);
  }, [siteId, selectSession]);
  const loadTranscript = useCallback(async (id: number) => {
    if (sessionRef.current !== id) return;
    const request = ++transcriptRequest.current;
    const scopeId = siteRef.current;
    const current = () => sessionRef.current === id && siteRef.current === scopeId && request === transcriptRequest.current;
    try {
      const transcript = await api.transcript(id);
      if (current()) dispatch({ type: "load", transcript });
    } catch (e) { if (current()) setErr(errText(e)); }
  }, []);

  // Reload the model label when the settings or the sign-in change.
  useEffect(loadModel, [loadModel, modelRev, account?.signedIn]);
  useEffect(() => {
    loadSessions(initialSessionId ?? null);
  }, [loadSessions]);
  useEffect(() => {
    if (sessionId === null) return;
    // Create already returned this empty session; avoid an initial read racing Send.
    if (seededSession.current === sessionId) { seededSession.current = null; return; }
    loadTranscript(sessionId);
  }, [sessionId, loadTranscript]);
  useEffect(() => onEvent<AgentEvent>("agent:event", (ev) => {
    if (ev.sessionId === sessionRef.current) dispatch({ type: "event", event: ev });
    if (ev.type === "turn_finished") {
      // The stored transcript is the source of truth once a turn ends.
      if (ev.sessionId === sessionRef.current) loadTranscript(ev.sessionId);
      loadSessions().catch(() => {});
    }
  }), [loadTranscript, loadSessions]);
  useEffect(() => {
    const el = logRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [state.items, state.streaming, state.pending]);

  useEffect(() => { if (sessionId !== null) onSessionChange?.(sessionId); }, [sessionId, onSessionChange]);

  const session = state.session && state.session.id === sessionId ? state.session : null;
  const running = session?.status === "running";

  const newSession = async () => {
    if (siteId === null || busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    const request = scopeRevision.current;
    setErr("");
    try {
      const s = await api.createSession(siteId, session?.spendMode ?? draftMode);
      if (siteRef.current !== siteId || request !== scopeRevision.current) return;
      selectSession(s.id, s);
      await loadSessions(s.id);
    } catch (e) { if (siteRef.current === siteId) setErr(errText(e)); }
    finally { busyRef.current = false; setBusy(false); }
  };
  const send = async (question = text) => {
    const q = question.trim();
    if (!q || siteId === null || running || busyRef.current || (sessionId !== null && !session)) return;
    busyRef.current = true;
    setErr("");
    setBusy(true);
    let id = sessionId;
    const scopeRequest = scopeRevision.current;
    try {
      if (id === null) {
        const s = await api.createSession(siteId, draftMode);
        if (siteRef.current !== siteId || scopeRequest !== scopeRevision.current) return;
        selectSession(s.id, s);
        setSessions((list) => [s, ...list]);
        id = s.id;
      }
      dispatch({ type: "sent", text: q, at: Date.now() / 1000 });
      // Invalidate reads begun before Send, which may still contain an idle session.
      transcriptRequest.current++;
      await api.send(id, q);
      if (siteRef.current === siteId && sessionRef.current === id) {
        setText((draft) => draft === question ? "" : draft);
      }
    } catch (e) {
      if (siteRef.current === siteId && sessionRef.current === id) {
        setErr(errText(e));
        setText((draft) => draft || question);
        if (id !== null) loadTranscript(id);
      }
    } finally { busyRef.current = false; setBusy(false); }
  };
  const stop = () => { if (sessionId !== null) api.stop(sessionId).catch((e) => setErr(errText(e))); };
  const sendRef = useRef(send);
  sendRef.current = send;
  useEffect(() => {
    const onAsk = (e: Event) => {
      const detail = (e as CustomEvent<AskAgentDetail>).detail;
      if (!detail?.prompt) return;
      const matchesTarget = detail.siteId ? site?.id === detail.siteId && !all : active;
      if (!matchesTarget) return;
      if (cliSupported && (detail.preferCli || agentModeRef.current === "cli")) {
        if (agentModeRef.current !== "cli") {
          switchMode("cli");
          // Re-dispatch once CliAgentPanel has mounted so it receives the prompt cleanly.
          setTimeout(() => window.dispatchEvent(new CustomEvent<AskAgentDetail>(askAgentEvent, { detail })), 40);
        }
        return;
      }
      setText(detail.prompt);
      if (detail.autoSend) {
        setTimeout(() => { void sendRef.current(detail.prompt); }, 30);
      }
    };
    window.addEventListener(askAgentEvent, onAsk);
    return () => window.removeEventListener(askAgentEvent, onAsk);
  }, [site?.id, all, active, cliSupported]);
  const answer = async (approve: boolean) => {
    if (sessionId === null || busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    dispatch({ type: "confirmed" });
    transcriptRequest.current++;
    try { await api.confirm(sessionId, approve); } catch (e) {
      if (sessionRef.current === sessionId) { setErr(errText(e)); loadTranscript(sessionId); }
    } finally { busyRef.current = false; setBusy(false); }
  };
  const setMode = async (mode: SpendMode) => {
    if (busyRef.current) return;
    setDraftMode(mode);
    if (sessionId === null) return;
    busyRef.current = true;
    setBusy(true);
    try {
      await api.setMode(sessionId, mode);
      await loadTranscript(sessionId);
      await loadSessions();
    } catch (e) { if (sessionRef.current === sessionId) setErr(errText(e)); }
    finally { busyRef.current = false; setBusy(false); }
  };
  const remove = async () => {
    if (sessionId === null || busyRef.current || sessionRef.current !== sessionId) return;
    if (confirmDeleteId !== sessionId) {
      setConfirmDeleteId(sessionId);
      return;
    }
    setConfirmDeleteId(null);
    busyRef.current = true;
    setBusy(true);
    try {
      await api.deleteSession(sessionId);
      if (sessionRef.current === sessionId) await loadSessions(null);
    } catch (e) { if (sessionRef.current === sessionId) setErr(errText(e)); }
    finally { busyRef.current = false; setBusy(false); }
  };

  return (
    <aside className="agent" style={cliSupported ? { width: panelWidth } : undefined}>
      {cliSupported && <div className="agent-resizer-bar" onMouseDown={startResize} title="拖拽调整右侧 Agent 宽度" />}
      <div className="agent-head">
        <b>{agentMode === "cli" ? "CLI Agent" : "SEO Agent"}</b>
        {cliSupported && (
          <div className="seg-group agent-mode-switch" role="group" aria-label="Agent 运行模式">
            <button
              className={"seg-btn" + (agentMode === "cli" ? " on" : "")}
              aria-pressed={agentMode === "cli"}
              onClick={() => switchMode("cli")}
              title="直接运行本机 Claude / Antigravity / Codex / Gemini 终端"
            >
              本地 CLI
            </button>
            <button
              className={"seg-btn" + (agentMode === "api" ? " on" : "")}
              aria-pressed={agentMode === "api"}
              onClick={() => switchMode("api")}
              title="使用内置 API 对话模式"
            >
              API
            </button>
          </div>
        )}
        {agentMode === "api" ? (
          <button className="model" title={modelErr || "更换模型：设置 → AI 模型"} onClick={onOpenSettings}>
            {model || <span className="st-warn">未配置模型</span>}
          </button>
        ) : (
          <button className="model" title="配置默认 CLI Agent、Yolo/Manual 权限与命令覆盖" onClick={onOpenCliSettings ?? onOpenSettings}>
            ⚙ Agent 设置
          </button>
        )}
      </div>
      {agentMode === "cli" && cliSupported ? (
        <CliAgentPanel
          settingsRev={modelRev}
          cwdOverride={cwdOverride}
          site={site}
          all={all}
          active={active}
          onOpenCliSettings={onOpenCliSettings ?? onOpenSettings}
          onSiteChanged={onSiteChanged}
        />
      ) : (
      <>
      {siteId !== null && (
        <div className="agent-sessions">
          <select aria-label="会话" value={sessionId ?? ""} disabled={busy} onChange={(e) => selectSession(e.target.value ? Number(e.target.value) : null)}>
            {sessions.length === 0 && <option value="">新会话</option>}
            {sessions.map((s) => <option key={s.id} value={s.id}>{s.title || `会话 #${s.id}`}</option>)}
          </select>
          <button className="btn" disabled={busy} onClick={newSession} title="新会话">＋</button>
          {sessionId !== null && <button className="btn" disabled={running || busy || !session} onClick={remove}>删除</button>}
        </div>
      )}
      {confirmDeleteId !== null && confirmDeleteId === sessionId && (
        <div className="agent-err" role="group" aria-label="删除会话确认">
          <p>删除「{session?.title || `会话 #${confirmDeleteId}`}」及其对话记录？此操作无法撤销。</p>
          <button className="btn" onClick={() => setConfirmDeleteId(null)}>取消</button>{" "}
          <button className="btn" disabled={busy || running} onClick={remove}>确认删除</button>
        </div>
      )}
      <div className="agent-log" ref={logRef}>
        {siteId === null && <p className="agent-empty">先在左侧选择或添加一个站点。</p>}
        {siteId !== null && state.items.length === 0 && !state.streaming && (all ? (
          <div>
            <p className="agent-empty">跨站点问 Agent，它会先看全部站点并排的搜索、停留时长和产品数据，再深入单个站点给出结论、依据、建议和验收。</p>
            <div className="agent-starters">
              {([
                ["跨站增长优先级盘点", "对比全部站点最近 28 天的 GSC 点击变化、GA4 停留时长/互动率、产品转化与体检状态，按预期增长收益排出本周最值得投入的 5 件事。"],
                ["排查流量下滑站点", "检查全部站点最近 28 天哪些站点的谷歌点击或停留时长出现明显下滑，深入查出掉得最多的页面与查询词并给出止血方案。"],
                ["挖掘跨站低垂果实", "找出各站点里排名 8–20 名高展示冲刺词和高曝光低 CTR 页面，汇总最容易快速拿增量的前 5 个机会。"],
              ] as const).map(([title, prompt]) => (
                <button key={title} className="starter-btn" disabled={busy || running} onClick={() => send(prompt)}>
                  <b>✦ {title}</b>
                  <small>{prompt}</small>
                </button>
              ))}
            </div>
          </div>
        ) : (
          <div>
            <p className="agent-empty">问 Agent 关于 {site?.host} 的问题，或点下面的增长剧本一键诊断：</p>
            <div className="agent-starters">
              {([
                ["全链路 AI 深度诊断", `先调用 site_full_brief（28 天）和 growth_opportunities，把 ${site?.host} 的 Cloudflare 边缘缓存/4xx、PageSpeed 移动端速度、GSC 搜索获客、GA4 停留时长与产品体检串联分析，排出本周 ROI 最高的 3 项优化动作并创建跟踪任务。`],
                ["冲刺 8–20 名机会词上首页", `找出 ${site?.host} 排名在 8–20 名且展示量最高的查询词，定位对应页面并抓取内容，给出段落扩充、标题微调和站内内链方案。`],
                ["提升停留时长与降低跳出率", `查阅 retention 手册并结合 GA4 着陆页、PageSpeed 测速与 Cloudflare 缓存数据，找出 ${site?.host} 会话高但停留时长短或跳出率高的页面，给出改造清单。`],
                ["改写高曝光低 CTR 标题", `找出 ${site?.host} 排名前 10 但 CTR 明显偏低的页面与查询词，抓取现有 title / description，给出 3 组高点击率改写方案。`],
              ] as const).map(([title, prompt]) => (
                <button key={title} className="starter-btn" disabled={busy || running} onClick={() => send(prompt)}>
                  <b>✦ {title}</b>
                  <small>{prompt}</small>
                </button>
              ))}
            </div>
          </div>
        ))}
        {groups(state.items).map((g, i) => Array.isArray(g) ? (
          <div className="tools" key={i}>{g.map((it) => <ToolCard key={it.tool!.callId + it.turn} tool={it.tool!} />)}</div>
        ) : <ItemView key={i} item={g} onOpenSettings={onOpenSettings} onRetry={
          !running && !busy && state.items.some((it) => it.kind === "user" && it.turn === g.turn)
            ? () => { const q = state.items.find((it) => it.kind === "user" && it.turn === g.turn)?.text; if (q) send(q); }
            : undefined
        } />)}
        {state.streaming && <div className="msg msg-ai streaming"><MarkdownView text={state.streaming} /></div>}
        {running && !state.streaming && <div className="agent-wait"><i className="spin" /> 思考中…</div>}
      </div>
      {state.pending && session?.status === "awaiting_confirm" && (
        <ConfirmBar pending={state.pending} account={account} busy={busy} onAnswer={answer} />
      )}
      {err && <div className="error agent-err" role="alert">{err}<div className="msg-actions">
        <button disabled={busy || running || !text.trim()} onClick={() => send()}>重新发送</button>
        <button onClick={onOpenSettings}>配置模型</button>
      </div></div>}
      <div className="composer">
        <div className="composer-box">
          <textarea rows={2} value={text} disabled={siteId === null} placeholder="问 Agent：比如「这周哪些页面掉得最厉害？」"
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); send(); }
            }} />
          <div className="composer-bar">
            <span className="chip">会话：{all ? "全部站点" : site?.host}</span>
            <select className="chip" aria-label="付费数据模式" value={session?.spendMode ?? draftMode} disabled={siteId === null || running || busy || (sessionId !== null && !session)} onChange={(e) => setMode(e.target.value as SpendMode)}>
              {(Object.keys(modeLabel) as SpendMode[]).map((m) => <option key={m} value={m}>{modeLabel[m]}</option>)}
            </select>
            <span className="grow" />
            {running ? (
              <button className="send stop" aria-label="停止" title="停止" onClick={stop}>■</button>
            ) : (
              <button className="send" aria-label="发送" title="发送（Enter）" disabled={busy || !text.trim() || siteId === null || (sessionId !== null && !session)} onClick={() => send()}>↑</button>
            )}
          </div>
        </div>
        {(session?.spendMode ?? draftMode) === "auto" && <p className="src-note">付费数据每轮最多 {fmtCredits(20)} 积分；托管模型另按 token 扣费。</p>}
      </div>
      </>
      )}
    </aside>
  );
}
