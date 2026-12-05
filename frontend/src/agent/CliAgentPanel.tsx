import { useCallback, useEffect, useRef, useState } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import "@xterm/xterm/css/xterm.css";
import { api, copyText, errText, onEvent } from "../api";
import { askAgentEvent, type AskAgentDetail } from "./ask";
import { buildClaudeMatrixPrompt, buildClaudeSitePrompt } from "../claude-flywheel";
import { cliAgentIcons } from "../components/CLIAgentsSettings";
import type { CLIAgentState, CLIDataEvent, CLISessionInfo, Site } from "../types";

const cliTermTheme = {
  background: "#0b0e14",
  foreground: "#d7dde8",
  cursor: "#13b5cc",
  cursorAccent: "#0b0e14",
  selectionBackground: "#22364d",
  black: "#151a24",
  brightBlack: "#5f6b7d",
  red: "#f27a7a",
  brightRed: "#ff9b9b",
  green: "#5fd38d",
  brightGreen: "#86e5ab",
  yellow: "#f0b450",
  brightYellow: "#ffd07b",
  blue: "#6fa8ff",
  brightBlue: "#9ec4ff",
  magenta: "#b89bff",
  brightMagenta: "#d2bfff",
  cyan: "#3ec8dc",
  brightCyan: "#7be3f2",
  white: "#d7dde8",
  brightWhite: "#ffffff",
};

function decodeBase64(b64: string): Uint8Array {
  if (!b64) return new Uint8Array(0);
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

const statusLabel: Record<string, string> = {
  working: "工作中",
  waiting: "等待输入",
  exited: "已结束",
};

export function CliAgentPanel({
  site,
  all,
  active,
  settingsRev = 0,
  cwdOverride,
  onOpenCliSettings,
  onSiteChanged,
}: {
  site: Site | null;
  all: boolean;
  active: boolean;
  settingsRev?: number;
  cwdOverride?: string;
  onOpenCliSettings: () => void;
  onSiteChanged?: () => void;
}) {
  const siteId = all ? 0 : (site?.id ?? 0);
  const [state, setState] = useState<CLIAgentState | null>(null);
  const [sessions, setSessions] = useState<CLISessionInfo[]>([]);
  const [selectedId, setSelectedId] = useState("");
  const [pickedAgent, setPickedAgent] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [copied, setCopied] = useState(false);
  const [showSearch, setShowSearch] = useState(false);
  const [query, setQuery] = useState("");
  const [found, setFound] = useState(false);

  const termEl = useRef<HTMLDivElement>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const searchRef = useRef<SearchAddon | null>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const lastSeqRef = useRef(0);
  const selectedIdRef = useRef(selectedId);
  selectedIdRef.current = selectedId;
  const sessionsRef = useRef(sessions);
  sessionsRef.current = sessions;
  const pickedAgentRef = useRef(pickedAgent);
  pickedAgentRef.current = pickedAgent;
  const activeRef = useRef(active);
  activeRef.current = active;

  const refreshState = useCallback(async () => {
    try {
      const next = await api.cliAgentState();
      setState(next);
      setSessions(next.sessions ?? []);
      setPickedAgent((cur) => cur || next.defaultResolved || "shell");
    } catch (e) {
      setErr(errText(e));
    }
  }, []);

  useEffect(() => {
    void refreshState();
  }, [refreshState, settingsRev]);

  // Listen for live session status updates across all scopes.
  useEffect(
    () =>
      onEvent<CLISessionInfo>("cliagent:status", (info) => {
        setSessions((prev) => {
          const idx = prev.findIndex((s) => s.id === info.id);
          if (idx === -1) return [info, ...prev];
          const next = [...prev];
          next[idx] = info;
          return next;
        });
      }),
    [],
  );

  // Sessions belonging to the current site (or all-sites scope when siteId === 0).
  const scopeSessions = sessions.filter((s) => s.siteId === siteId);
  const current = scopeSessions.find((s) => s.id === selectedId) ?? scopeSessions.find((s) => s.status !== "exited") ?? scopeSessions[0] ?? null;

  useEffect(() => {
    if (current && current.id !== selectedId) {
      setSelectedId(current.id);
    } else if (!current && selectedId) {
      setSelectedId("");
    }
  }, [current?.id, selectedId]);

  const startSession = useCallback(
    async (opts?: { agent?: string; prompt?: string; title?: string }) => {
      setBusy(true);
      setErr("");
      try {
        const agent = opts?.agent || pickedAgentRef.current || state?.defaultResolved || "shell";
        const cols = termRef.current?.cols || 96;
        const rows = termRef.current?.rows || 28;
        const created = await api.startCLIAgent({
          siteId,
          agent,
          cwd: cwdOverride || site?.repoPath || "",
          title: opts?.title || "",
          initialPrompt: opts?.prompt || "",
          cols,
          rows,
        });
        setSessions((prev) => [created, ...prev.filter((s) => s.id !== created.id)]);
        setSelectedId(created.id);
      } catch (e) {
        setErr(errText(e));
      } finally {
        setBusy(false);
      }
    },
    [siteId, cwdOverride, site?.repoPath, state?.defaultResolved],
  );

  const startSessionRef = useRef(startSession);
  startSessionRef.current = startSession;

  // Receive direct flywheel dispatches (from Overview / Portfolio / URL Drawer / Product / Starter buttons).
  useEffect(() => {
    const onAsk = (e: Event) => {
      const detail = (e as CustomEvent<AskAgentDetail>).detail;
      if (!detail?.prompt) return;
      const matchesTarget = detail.siteId ? site?.id === detail.siteId && !all : activeRef.current;
      if (!matchesTarget) return;
      const running = sessionsRef.current.find((s) => s.siteId === siteId && s.status !== "exited");
      if (running) {
        setSelectedId(running.id);
        void api.sendCLIAgentPrompt(running.id, detail.prompt).catch((err2) => setErr(errText(err2)));
        setTimeout(() => termRef.current?.focus(), 60);
      } else {
        void startSessionRef.current({ prompt: detail.prompt });
      }
    };
    window.addEventListener(askAgentEvent, onAsk);
    return () => window.removeEventListener(askAgentEvent, onAsk);
  }, [site?.id, siteId, all]);

  // Mount & stream xterm.js whenever the selected session changes.
  const currentId = current?.id ?? "";
  const currentRunning = !!current && current.status !== "exited";
  const currentRunningRef = useRef(currentRunning);
  currentRunningRef.current = currentRunning;

  useEffect(() => {
    if (!currentId || !termEl.current) return;
    const term = new Terminal({
      cols: current?.cols || 96,
      rows: current?.rows || 28,
      scrollback: 20000,
      fontFamily: "'JetBrains Mono', 'SF Mono', Menlo, Monaco, monospace",
      fontSize: 12,
      lineHeight: 1.32,
      cursorBlink: currentRunningRef.current,
      disableStdin: !currentRunningRef.current,
      convertEol: false,
      theme: cliTermTheme,
    });
    const fit = new FitAddon();
    const search = new SearchAddon();
    term.loadAddon(fit);
    term.loadAddon(search);
    term.open(termEl.current);
    termRef.current = term;
    fitRef.current = fit;
    searchRef.current = search;
    lastSeqRef.current = 0;

    // Ignore OSC 52 clipboard writes from untrusted child processes.
    const osc52 = term.parser.registerOscHandler(52, () => true);

    let disposed = false;
    let writeQueue = Promise.resolve();
    let lastDim = "";
    const pendingEvents: CLIDataEvent[] = [];
    let hydrated = false;

    const fitNow = () => {
      if (disposed || !termEl.current?.clientWidth || !termEl.current?.clientHeight) return;
      try {
        fit.fit();
      } catch {
        return;
      }
      const dim = `${term.cols}x${term.rows}`;
      if (currentRunningRef.current && dim !== lastDim) {
        lastDim = dim;
        void api.resizeCLIAgent(currentId, term.cols, term.rows).catch(() => {});
      }
    };

    const offData = onEvent<CLIDataEvent>("cliagent:data", (ev) => {
      if (disposed || ev.sessionId !== currentId) return;
      if (!hydrated) {
        pendingEvents.push(ev);
        return;
      }
      if (ev.seq <= lastSeqRef.current) return;
      lastSeqRef.current = ev.seq;
      term.write(decodeBase64(ev.dataB64));
    });

    const onInput = term.onData((text) => {
      if (!currentRunningRef.current) return;
      writeQueue = writeQueue
        .then(() => api.writeCLIAgent(currentId, text))
        .catch((e) => {
          if (!disposed) setErr(errText(e));
        });
    });

    term.attachCustomKeyEventHandler((e) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "f") {
        if (e.type === "keydown") {
          e.preventDefault();
          setShowSearch(true);
        }
        return false;
      }
      return true;
    });

    // Hydrate existing scrollback buffer so tab/site switches are seamless.
    void api
      .cliAgentBuffer(currentId)
      .then((snap) => {
        if (disposed) return;
        if (snap.dataB64) {
          term.write(decodeBase64(snap.dataB64));
        }
        lastSeqRef.current = snap.seq;
        hydrated = true;
        for (const ev of pendingEvents) {
          if (ev.seq > lastSeqRef.current) {
            lastSeqRef.current = ev.seq;
            term.write(decodeBase64(ev.dataB64));
          }
        }
        pendingEvents.length = 0;
        fitNow();
        if (activeRef.current && currentRunningRef.current) term.focus();
      })
      .catch((e) => {
        hydrated = true;
        if (!disposed) setErr(errText(e));
      });

    const observer = new ResizeObserver(fitNow);
    observer.observe(termEl.current);
    requestAnimationFrame(fitNow);

    return () => {
      disposed = true;
      offData();
      observer.disconnect();
      onInput.dispose();
      osc52.dispose();
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
      searchRef.current = null;
    };
  }, [currentId]);

  useEffect(() => {
    const term = termRef.current;
    if (!term) return;
    term.options.disableStdin = !currentRunning;
    term.options.cursorBlink = currentRunning;
  }, [currentRunning]);

  useEffect(() => {
    if (!active) return;
    requestAnimationFrame(() => {
      try {
        fitRef.current?.fit();
      } catch {
        /* ignore hidden layout */
      }
      if (currentRunningRef.current) termRef.current?.focus();
    });
  }, [active]);

  const runSearch = (backward = false) => {
    if (!query) {
      searchRef.current?.clearDecorations();
      setFound(false);
      return;
    }
    setFound(!!(backward ? searchRef.current?.findPrevious(query) : searchRef.current?.findNext(query)));
  };

  useEffect(() => {
    if (showSearch) searchInputRef.current?.focus();
    else searchRef.current?.clearDecorations();
  }, [showSearch]);

  useEffect(() => {
    if (showSearch) runSearch(false);
  }, [query, showSearch]);

  const copyScreen = async () => {
    const term = termRef.current;
    if (!term) return;
    const lines = Array.from(
      { length: term.buffer.active.length },
      (_, i) => term.buffer.active.getLine(i)?.translateToString(true) || "",
    );
    await copyText(lines.join("\n").trimEnd());
    setCopied(true);
    setTimeout(() => setCopied(false), 1800);
  };

  const bindRepo = async () => {
    if (!site) return;
    setBusy(true);
    try {
      const p = await api.associateDevbridgeRepo(site.id);
      if (p) onSiteChanged?.();
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const enabledAgents = (state?.agents ?? []).filter((a) => a.installed && a.enabled);
  const activeAgentObj = enabledAgents.find((a) => a.id === pickedAgent);
  const permBadge = state?.settings.permissionMode === "yolo" ? "Yolo" : state?.settings.permissionMode === "auto" ? "Auto" : "Manual";

  return (
    <div className="cli-pane">
      <div className="cli-toolbar">
        <select
          className="cli-agent-select"
          aria-label="选择本地 CLI Agent"
          value={pickedAgent}
          disabled={busy}
          onChange={(e) => setPickedAgent(e.target.value)}
        >
          {enabledAgents.map((a) => (
            <option key={a.id} value={a.id}>
              {cliAgentIcons[a.id] ?? "◆"} {a.name}
            </option>
          ))}
          <option value="shell">&gt;_ 空白终端</option>
        </select>
        {scopeSessions.length > 1 && (
          <select
            className="cli-session-select"
            aria-label="CLI 终端会话"
            value={current?.id ?? ""}
            onChange={(e) => setSelectedId(e.target.value)}
          >
            {scopeSessions.map((s) => (
              <option key={s.id} value={s.id}>
                {s.status === "exited" ? "○" : "●"} {s.title}
              </option>
            ))}
          </select>
        )}
        <button className="btn" disabled={busy} title="启动新终端会话" onClick={() => void startSession()}>
          ＋
        </button>
        {currentRunning && (
          <button
            className="btn"
            disabled={busy}
            title="停止当前会话"
            onClick={() => void api.stopCLIAgent(current.id).catch((e) => setErr(errText(e)))}
          >
            ■
          </button>
        )}
        {current && current.status === "exited" && (
          <button
            className="btn"
            disabled={busy}
            title="移除已结束会话"
            onClick={() =>
              void api
                .removeCLIAgent(current.id)
                .then(() => setSessions((prev) => prev.filter((s) => s.id !== current.id)))
                .catch((e) => setErr(errText(e)))
            }
          >
            ✕
          </button>
        )}
        <button className="btn" title="配置默认 Agent、Yolo/Manual 权限与命令覆盖" onClick={onOpenCliSettings}>
          ⚙
        </button>
      </div>

      <div className="cli-context-bar">
        <span
          className="cli-cwd"
          title={current?.cwd || cwdOverride || site?.repoPath || (site ? `SiteMoment 工作区 (${site.host})` : "SiteMoment 全局工作区")}
        >
          📁{" "}
          {current?.cwd
            ? current.cwd.split(/[\\/]/).filter(Boolean).slice(-2).join("/")
            : cwdOverride
              ? cwdOverride.split(/[\\/]/).filter(Boolean).slice(-2).join("/")
              : site?.repoPath
                ? site.repoPath.split(/[\\/]/).filter(Boolean).pop()
                : site
                  ? `sites/${site.host}`
                  : "sites/all"}
        </span>
        {site && !site.repoPath && !cwdOverride && (
          <button className="link cli-bind-btn" disabled={busy} title="当前使用 SiteMoment 专属工作区，可绑定站点代码仓库让 Agent 直接改代码" onClick={bindRepo}>
            绑定代码仓库
          </button>
        )}
        <span className="grow" />
        <span className="cli-perm-pill" title="在 设置 → CLI Agent 修改权限模式">
          {permBadge}
        </span>
        {current && (
          <span className={`cli-status-pill st-${current.status}`}>
            <i className="cli-dot" />
            {statusLabel[current.status] ?? current.status}
          </span>
        )}
      </div>

      {err && (
        <div className="error agent-err" role="alert">
          {err}
          <div className="msg-actions">
            <button onClick={() => setErr("")}>关闭</button>
            <button onClick={onOpenCliSettings}>打开 CLI Agent 设置</button>
          </div>
        </div>
      )}

      {current ? (
        <div className="cli-term-wrap">
          <div className="cli-term-bar">
            <code className="cli-cmd-mini" title={current.command}>
              {current.command}
            </code>
            <span className="grow" />
            {currentRunning && (
              <button
                className="cli-mini-btn"
                title="发送回车确认"
                onClick={() => {
                  void api.writeCLIAgent(current.id, "\r");
                  termRef.current?.focus();
                }}
              >
                Enter ↵
              </button>
            )}
            <button
              className="cli-mini-btn"
              title="搜索终端日志 (⌘F)"
              onClick={() => setShowSearch((v) => !v)}
            >
              查找
            </button>
            <button className="cli-mini-btn" onClick={() => void copyScreen()}>
              {copied ? "已复制" : "复制"}
            </button>
            {!currentRunning && (
              <button
                className="cli-mini-btn primary"
                disabled={busy}
                onClick={() => void startSession({ agent: current.agent })}
              >
                ↻ 重启
              </button>
            )}
          </div>
          {showSearch && (
            <div className="cli-search-bar">
              <input
                ref={searchInputRef}
                className="input"
                placeholder="搜索终端输出…"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    runSearch(e.shiftKey);
                  } else if (e.key === "Escape") {
                    e.preventDefault();
                    setShowSearch(false);
                    termRef.current?.focus();
                  }
                }}
              />
              <small>{query ? (found ? "已找到" : "无匹配") : ""}</small>
              <button className="btn" onClick={() => runSearch(true)}>↑</button>
              <button className="btn" onClick={() => runSearch(false)}>↓</button>
              <button className="btn" onClick={() => setShowSearch(false)}>✕</button>
            </div>
          )}
          <div ref={termEl} className="cli-xterm" aria-label="本地 CLI Agent 终端" />
        </div>
      ) : (
        <div className="cli-welcome">
          <div className="cli-welcome-head">
            <span className="cli-welcome-icon">{cliAgentIcons[pickedAgent] ?? "✳"}</span>
            <div>
              <b>{activeAgentObj ? `${activeAgentObj.name} 本地终端` : "本地 CLI 终端"}</b>
              <p className="src-note">
                {activeAgentObj
                  ? `将运行 ${activeAgentObj.previewCommand}`
                  : "使用本机已登录的 Claude / Antigravity / Codex / Gemini 命令行直接改代码与跑飞轮。"}
              </p>
            </div>
          </div>

          <div className="cli-welcome-cta">
            <button className="btn primary" disabled={busy} onClick={() => void startSession()}>
              {busy ? "启动中…" : `▶ 启动 ${activeAgentObj?.name ?? "终端"}`}
            </button>
            <button className="btn" onClick={onOpenCliSettings}>
              ⚙ 配置 Agent
            </button>
          </div>

          <div className="agent-starters">
            {all ? (
              <>
                <button
                  className="starter-btn"
                  disabled={busy}
                  onClick={() => void startSession({ prompt: buildClaudeMatrixPrompt(28) })}
                >
                  <b>✦ 启动多站矩阵增长飞轮</b>
                  <small>通过 `sitemoment queue --all` 排出全局 Top 3 优化站点，切仓库定位修复并验收</small>
                </button>
                <button
                  className="starter-btn"
                  disabled={busy}
                  onClick={() =>
                    void startSession({
                      prompt:
                        "运行 `sitemoment sites` 和 `sitemoment queue --all`，帮我找出最近 28 天流量下滑、4xx/5xx 偏高或移动端 LCP 偏慢的站点，给出本周止血优先清单。",
                    })
                  }
                >
                  <b>✦ 跨站止血与速度排查</b>
                  <small>通过 `sitemoment` 直读主库，毫秒级汇总全站边缘错误、速度与搜索衰退</small>
                </button>
              </>
            ) : site ? (
              <>
                <button
                  className="starter-btn"
                  disabled={busy}
                  onClick={() => void startSession({ prompt: buildClaudeSitePrompt(site, 28, []) })}
                >
                  <b>✦ 一键全链路诊断并开改（{site.host}）</b>
                  <small>拉齐 Cloudflare + PageSpeed + GSC + GA4 + 体检数据，直接定位仓库代码修复</small>
                </button>
                <button
                  className="starter-btn"
                  disabled={busy}
                  onClick={() =>
                    void startSession({
                      prompt: `运行 \`sitemoment brief --site ${site.host}\` 和 \`sitemoment search --site ${site.host}\`，优先找出排名 8–20 名高展示冲刺词和高曝光低 CTR 页面，检查对应页面代码并给出直接修改方案。`,
                    })
                  }
                >
                  <b>✦ 冲刺 8–20 名机会词 & 低 CTR 改写</b>
                  <small>通过 `sitemoment search` 极速读取真实搜索词，直接改标题、Meta 与内容</small>
                </button>
                <button
                  className="starter-btn"
                  disabled={busy}
                  onClick={() =>
                    void startSession({
                      prompt: `运行 \`sitemoment brief --site ${site.host}\` 和 \`sitemoment traffic --site ${site.host}\`，重点排查 PageSpeed 移动端慢页面、GA4 停留时长偏短着陆页和 Cloudflare 缓存命中率偏低的资源，直接在代码里做性能与首屏优化。`,
                    })
                  }
                >
                  <b>✦ 提速 LCP 与提升停留时长</b>
                  <small>通过 `sitemoment traffic` 打通速度/缓存/留存，一键改代码并用 `sitemoment check` 验收</small>
                </button>
              </>
            ) : (
              <p className="agent-empty">先在左侧选择或添加一个站点。</p>
            )}
          </div>
          {enabledAgents.length === 0 && (
            <p className="src-note" style={{ marginTop: 10 }}>
              暂未检测到已启用的 CLI Agent（仍可启动空白终端）。点击上方「⚙ 配置 Agent」刷新检测或设置路径。
            </p>
          )}
        </div>
      )}
    </div>
  );
}
