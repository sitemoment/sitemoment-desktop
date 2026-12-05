import { useEffect, useState } from "react";
import { api, errText } from "../api";
import type { BridgeView } from "../devbridge";
import type { CLIAgentSettings, CLIAgentState, CLIPermissionMode, DetectedCLIAgent } from "../types";

export const cliAgentIcons: Record<string, string> = {
  auto: "✦",
  shell: ">_",
  claude: "✳",
  antigravity: "▲",
  codex: "◎",
  gemini: "◆",
  grok: "𝕏",
  cursor: "◈",
};

const permDescriptions: Record<CLIPermissionMode, string> = {
  yolo: "自动跳过工具权限审批（如 claude --dangerously-skip-permissions / agy --dangerously-skip-permissions / codex --dangerously-bypass-approvals-and-sandbox / gemini --yolo）",
  auto: "安全操作自动放行，高风险操作再询问（如 claude --permission-mode auto / agy --mode auto / codex --approve-for-me）",
  manual: "不附带自动放行参数，每次工具执行按 CLI 默认策略手动确认",
};

/**
 * Orca-style local CLI Agents settings panel:
 * - Default agent chip selector (Auto / Shell / Claude / Antigravity / Codex / Gemini / Grok / Cursor)
 * - Behavior toggles (Status detection, Auto-inject SiteMoment MCP)
 * - Agent Permissions (Yolo / Auto / Manual)
 * - Installed (N detected) list with Enable/Disable, Set Default, live command preview, and expandable override/args editor
 */
export function CLIAgentsSettings({ onChanged }: { onChanged?: () => void }) {
  const [state, setState] = useState<CLIAgentState | null>(null);
  const [bridge, setBridge] = useState<BridgeView | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [drafts, setDrafts] = useState<Record<string, { commandOverride: string; extraArgs: string }>>({});
  const [showMissing, setShowMissing] = useState(false);

  const load = async (refresh = false) => {
    setBusy(true);
    setErr("");
    try {
      const [next, bv] = await Promise.all([
        refresh ? api.refreshCLIAgents() : api.cliAgentState(),
        api.devbridge().catch(() => null),
      ]);
      setState(next);
      setBridge(bv);
      const nextDrafts: Record<string, { commandOverride: string; extraArgs: string }> = {};
      for (const a of next.agents) {
        nextDrafts[a.id] = { commandOverride: a.commandOverride || "", extraArgs: a.extraArgs || "" };
      }
      setDrafts(nextDrafts);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    void load(false);
  }, []);

  const save = async (updater: (cur: CLIAgentSettings) => CLIAgentSettings) => {
    if (!state) return;
    setBusy(true);
    setErr("");
    try {
      const nextSettings = updater(structuredClone(state.settings));
      const updated = await api.saveCLIAgentSettings(nextSettings);
      setState(updated);
      onChanged?.();
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const setDefault = (id: string) =>
    void save((cur) => ({ ...cur, defaultAgent: id }));

  const setPermissionMode = (mode: CLIPermissionMode) =>
    void save((cur) => ({ ...cur, permissionMode: mode }));

  const setAgentEnabled = (id: string, enabled: boolean) =>
    void save((cur) => ({
      ...cur,
      agents: {
        ...cur.agents,
        [id]: {
          commandOverride: cur.agents[id]?.commandOverride ?? "",
          extraArgs: cur.agents[id]?.extraArgs ?? "",
          enabled,
        },
      },
    }));

  const saveAgentOverride = (id: string) => {
    const d = drafts[id] ?? { commandOverride: "", extraArgs: "" };
    void save((cur) => ({
      ...cur,
      agents: {
        ...cur.agents,
        [id]: {
          enabled: cur.agents[id]?.enabled,
          commandOverride: d.commandOverride.trim(),
          extraArgs: d.extraArgs.trim(),
        },
      },
    }));
  };

  const enableAllMCP = async () => {
    setBusy(true);
    setErr("");
    try {
      await api.enableAllDevbridgeSites();
      setBridge(await api.devbridge());
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(false);
    }
  };

  if (!state) {
    return (
      <section className="panel">
        <h2>本地 CLI Agent</h2>
        {err ? <p className="error">{err}</p> : <p className="src-note">正在扫描本机已安装的 CLI Agent…</p>}
      </section>
    );
  }

  const installed = state.agents.filter((a) => a.installed);
  const missing = state.agents.filter((a) => !a.installed);
  const { settings } = state;

  const renderAgentRow = (a: DetectedCLIAgent) => {
    const isOpen = !!expanded[a.id];
    const draft = drafts[a.id] ?? { commandOverride: a.commandOverride || "", extraArgs: a.extraArgs || "" };
    const dirty = draft.commandOverride.trim() !== (a.commandOverride || "") || draft.extraArgs.trim() !== (a.extraArgs || "");
    const selectedDefault = settings.defaultAgent === a.id || (settings.defaultAgent === "auto" && a.isDefault);
    return (
      <div key={a.id} className="cli-agent-card">
        <div className="cli-agent-row">
          <span className="cli-agent-icon" aria-hidden="true">{cliAgentIcons[a.id] ?? "◆"}</span>
          <div className="cli-agent-meta">
            <div className="cli-agent-name-line">
              <b>{a.name}</b>
              {a.supportsAutoMcp && settings.autoInjectMcp && (
                <span className="cli-badge mcp" title="启动时自动注入 sitemoment MCP 工具">MCP</span>
              )}
              {!a.installed && <span className="cli-badge miss">未检测到</span>}
            </div>
            <code className="cli-agent-preview" title={a.binaryPath || a.detectCmd}>
              {a.previewCommand}
            </code>
          </div>
          <div className="cli-agent-actions">
            {a.installed && (
              <>
                <div className="seg-group" role="group" aria-label={`${a.name} 启用状态`}>
                  <button
                    className={"seg-btn" + (a.enabled ? " on" : "")}
                    aria-pressed={a.enabled}
                    disabled={busy}
                    onClick={() => setAgentEnabled(a.id, true)}
                  >
                    启用
                  </button>
                  <button
                    className={"seg-btn" + (!a.enabled ? " on" : "")}
                    aria-pressed={!a.enabled}
                    disabled={busy}
                    onClick={() => setAgentEnabled(a.id, false)}
                  >
                    禁用
                  </button>
                </div>
                <button
                  className={"btn cli-default-btn" + (selectedDefault ? " on" : "")}
                  disabled={busy || !a.enabled}
                  onClick={() => setDefault(a.id)}
                >
                  {selectedDefault ? "✓ 默认" : "设为默认"}
                </button>
              </>
            )}
            <button
              className="btn cli-expand-btn"
              aria-expanded={isOpen}
              title="展开自定义命令与参数"
              onClick={() => setExpanded((m) => ({ ...m, [a.id]: !m[a.id] }))}
            >
              {isOpen ? "▴" : "▾"}
            </button>
          </div>
        </div>
        {isOpen && (
          <div className="cli-agent-detail">
            <p className="src-note">
              {a.description}
              {a.binaryPath ? <> · 路径：<span className="mono">{a.binaryPath}</span></> : <> · 默认查找命令：<span className="mono">{a.detectCmd}</span></>}
            </p>
            <div className="cli-detail-grid">
              <label>
                <span>命令覆盖（可选，支持绝对路径或 wrapper 如 claude2）</span>
                <input
                  className="input mono"
                  placeholder={a.detectCmd}
                  value={draft.commandOverride}
                  onChange={(e) => setDrafts((m) => ({ ...m, [a.id]: { ...draft, commandOverride: e.target.value } }))}
                />
              </label>
              <label>
                <span>附加 CLI 参数（可选）</span>
                <input
                  className="input mono"
                  placeholder="例如 --model sonnet"
                  value={draft.extraArgs}
                  onChange={(e) => setDrafts((m) => ({ ...m, [a.id]: { ...draft, extraArgs: e.target.value } }))}
                />
              </label>
            </div>
            <div className="row" style={{ marginTop: 8 }}>
              <button className="btn primary" disabled={busy || !dirty} onClick={() => saveAgentOverride(a.id)}>
                保存覆盖配置
              </button>
              {(a.commandOverride || a.extraArgs) && (
                <button
                  className="btn"
                  disabled={busy}
                  onClick={() => {
                    setDrafts((m) => ({ ...m, [a.id]: { commandOverride: "", extraArgs: "" } }));
                    void save((cur) => ({
                      ...cur,
                      agents: {
                        ...cur.agents,
                        [a.id]: { enabled: cur.agents[a.id]?.enabled, commandOverride: "", extraArgs: "" },
                      },
                    }));
                  }}
                >
                  恢复默认
                </button>
              )}
            </div>
          </div>
        )}
      </div>
    );
  };

  return (
    <>
      <section className="panel">
        <h2>本地 CLI Agent（原生登录 Shell 终端）</h2>
        <p className="src-note">
          与 Orca / macOS 终端完全一致：每次在真实 PTY 中启动你本机的交互式登录 Shell（自动加载 <code className="mono">.zprofile</code> / <code className="mono">.zshrc</code>、代理、nvm 与原生登录态），直接运行你安装的 <code className="mono">claude</code> / <code className="mono">agy</code> / <code className="mono">codex</code> / <code className="mono">gemini</code>，<strong>不读取/不代理任何 OAuth Token、不注入隐藏参数</strong>。
        </p>
        {err && <p className="error">{err}</p>}

        <div className="cli-setting-block">
          <div className="cli-setting-head">
            <b>默认 Agent</b>
            <small>
              {settings.defaultAgent === "auto"
                ? `Auto 当前解析为：${state.agents.find((a) => a.id === state.defaultResolved)?.name ?? "空白终端"}`
                : "新建右侧终端会话或一键派单时默认使用"}
            </small>
          </div>
          <div className="cli-default-chips" role="group" aria-label="默认 Agent">
            <button
              className={"cli-chip" + (settings.defaultAgent === "auto" ? " on" : "")}
              aria-pressed={settings.defaultAgent === "auto"}
              disabled={busy}
              onClick={() => setDefault("auto")}
            >
              <span>{cliAgentIcons.auto}</span> Auto {settings.defaultAgent === "auto" && "✓"}
            </button>
            <button
              className={"cli-chip" + (settings.defaultAgent === "shell" ? " on" : "")}
              aria-pressed={settings.defaultAgent === "shell"}
              disabled={busy}
              onClick={() => setDefault("shell")}
            >
              <span>{cliAgentIcons.shell}</span> 空白终端 {settings.defaultAgent === "shell" && "✓"}
            </button>
            {state.agents.map((a) => (
              <button
                key={a.id}
                className={"cli-chip" + (settings.defaultAgent === a.id ? " on" : "") + (!a.installed ? " dim" : "")}
                aria-pressed={settings.defaultAgent === a.id}
                disabled={busy || !a.installed || !a.enabled}
                title={a.installed ? a.previewCommand : `未检测到 ${a.detectCmd}`}
                onClick={() => setDefault(a.id)}
              >
                <span>{cliAgentIcons[a.id] ?? "◆"}</span> {a.name} {settings.defaultAgent === a.id && "✓"}
              </button>
            ))}
          </div>
        </div>

        <div className="cli-setting-row">
          <div>
            <b>权限模式（Agent Permissions）</b>
            <p className="src-note">{permDescriptions[settings.permissionMode]}</p>
          </div>
          <div className="seg-group" role="group" aria-label="权限模式">
            {(["yolo", "auto", "manual"] as const).map((m) => (
              <button
                key={m}
                className={"seg-btn" + (settings.permissionMode === m ? " on" : "")}
                aria-pressed={settings.permissionMode === m}
                disabled={busy}
                onClick={() => setPermissionMode(m)}
              >
                {m === "yolo" ? "Yolo" : m === "auto" ? "Auto" : "Manual"}
              </button>
            ))}
          </div>
        </div>

        <div className="cli-setting-row">
          <div>
            <b>
              <code>sitemoment</code> 极速直查命令行（推荐 · 省 Token）
            </b>
            <p className="src-note">
              无需常驻加载 MCP Schema，所有 CLI（Claude / Agy / Codex / Gemini / Grok）均可直接运行{" "}
              <code className="mono">sitemoment brief</code>、<code className="mono">sitemoment queue</code>、<code className="mono">sitemoment search</code>、<code className="mono">sitemoment traffic</code>、<code className="mono">sitemoment page &lt;url&gt;</code>、<code className="mono">sitemoment check &lt;url&gt;</code>、<code className="mono">sitemoment mxdp spec|connect</code>，毫秒级直读 <code className="mono">sitemoment.db</code>（零副本、绝不数据不一致）。
              {state.smCliPath ? (
                <>
                  {" "}
                  当前已安装：<code className="mono">{state.smCliPath}</code>
                </>
              ) : (
                <> 当前尚未安装到 <code className="mono">~/.local/bin/sitemoment</code>。</>
              )}
            </p>
          </div>
          <button
            className={"btn" + (state.smCliPath ? "" : " primary")}
            disabled={busy}
            onClick={() =>
              void (async () => {
                setBusy(true);
                setErr("");
                try {
                  const next = await api.installSMCLI();
                  setState(next);
                } catch (e) {
                  setErr(errText(e));
                } finally {
                  setBusy(false);
                }
              })()
            }
          >
            {state.smCliPath ? "重新安装 sitemoment" : "一键安装 sitemoment"}
          </button>
        </div>

        <div className="cli-setting-row">
          <div>
            <b>自动注入 SiteMoment 极简上下文提示（推荐 · ~45 Token）</b>
            <p className="src-note">
              在 SiteMoment 内启动 <code className="mono">claude</code>（<code className="mono">--append-system-prompt</code>）或 <code className="mono">codex</code>（<code className="mono">-c developer_instructions</code>）时，自动告知当前站点、独立外联目录以及 <code className="mono">sitemoment</code> CLI 命令，避免 AI 盲扫 <code className="mono">~/code</code> 拖慢响应。
            </p>
          </div>
          <label className="switch-inline">
            <input
              type="checkbox"
              checked={settings.injectContext !== false}
              disabled={busy}
              onChange={(e) => void save((cur) => ({ ...cur, injectContext: e.target.checked }))}
            />
            <span>{settings.injectContext !== false ? "已开启" : "已关闭"}</span>
          </label>
        </div>

        <div className="cli-setting-row">
          <div>
            <b>临时附加 SiteMoment MCP（可选，默认关闭）</b>
            <p className="src-note">
              默认直接使用你 CLI 自身的原生配置（推荐在「AI 编程助手」里通过原生命令注册 <code className="mono">sitemoment</code> MCP，避免额外注入造成多余上下文 Token 消耗）。开启此项后，启动 Claude / Codex 时会附加临时 <code className="mono">--mcp-config</code> 参数。
              {bridge && !bridge.settings.enabled && (
                <>
                  {" "}
                  <strong className="st-warn">当前 MCP 总开关未开启</strong>{" "}
                  <button className="btn" disabled={busy} onClick={enableAllMCP}>
                    一键启用并授权全部站点
                  </button>
                </>
              )}
            </p>
          </div>
          <label className="switch-inline">
            <input
              type="checkbox"
              checked={settings.autoInjectMcp}
              disabled={busy}
              onChange={(e) => void save((cur) => ({ ...cur, autoInjectMcp: e.target.checked }))}
            />
            <span>{settings.autoInjectMcp ? "已开启" : "已关闭"}</span>
          </label>
        </div>

        <div className="cli-setting-row">
          <div>
            <b>Agent 状态感知</b>
            <p className="src-note">根据终端输出实时显示「工作中 / 等待输入 / 已结束」状态圆点。</p>
          </div>
          <label className="switch-inline">
            <input
              type="checkbox"
              checked={settings.statusDetection}
              disabled={busy}
              onChange={(e) => void save((cur) => ({ ...cur, statusDetection: e.target.checked }))}
            />
            <span>{settings.statusDetection ? "已开启" : "已关闭"}</span>
          </label>
        </div>
      </section>

      <section className="panel">
        <div className="cli-installed-head">
          <h2>
            已安装 <span className="cli-count-pill">{installed.length} 个已检测</span>
          </h2>
          <button className="btn" disabled={busy} onClick={() => void load(true)}>
            ↻ 刷新检测
          </button>
        </div>
        {installed.length === 0 ? (
          <p className="src-note">
            未在 PATH、Homebrew、nvm 或 ~/.local/bin 中检测到已知 CLI Agent。你可以安装 <code className="mono">claude</code> / <code className="mono">agy</code> / <code className="mono">codex</code>，或在下方展开自定义路径。
          </p>
        ) : (
          <div className="cli-agent-list">{installed.map(renderAgentRow)}</div>
        )}

        {missing.length > 0 && (
          <div style={{ marginTop: 14 }}>
            <button className="btn" onClick={() => setShowMissing((v) => !v)}>
              {showMissing ? "▾" : "▸"} 未检测到（{missing.length} 个）
            </button>
            {showMissing && <div className="cli-agent-list" style={{ marginTop: 8 }}>{missing.map(renderAgentRow)}</div>}
          </div>
        )}
      </section>
    </>
  );
}
