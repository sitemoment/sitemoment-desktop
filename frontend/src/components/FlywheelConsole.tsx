import { useEffect, useState } from "react";
import { api, copyText, errText } from "../api";
import { buildClaudeMatrixPrompt } from "../claude-flywheel";
import { askAgent } from "../agent/ask";
import { installCommands, toggleBridgeSite, type BridgeView } from "../devbridge";
import { fmtDateTime } from "../format";

/** Matrix-level local Claude Code MCP flywheel console (embedded directly in Portfolio). */
export function FlywheelConsole({
  days,
  onOpenSite,
}: {
  days: number;
  onOpenSite: (siteId: number, days: number) => void;
}) {
  const [view, setView] = useState<BridgeView | null>(null);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [err, setErr] = useState("");
  const [testOut, setTestOut] = useState("");

  const reload = async () => {
    try {
      const v = await api.devbridge();
      setView(v);
      setErr("");
    } catch (e) {
      setErr(errText(e));
    }
  };

  useEffect(() => {
    void reload();
  }, []);

  const act = async (fn: () => Promise<unknown>, okMsg?: string) => {
    setBusy(true);
    setErr("");
    setMsg("");
    try {
      await fn();
      if (okMsg) setMsg(okMsg);
      await reload();
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(false);
    }
  };

  if (!view) {
    return (
      <section className="panel">
        <h2>本地 AI 矩阵飞轮</h2>
        {err ? <p className="error">{err}</p> : <p className="src-note">正在读取 MCP 飞轮配置…</p>}
      </section>
    );
  }

  const cmds = installCommands(view.executable, view.platform);
  const enabled = view.settings.enabled;
  const authSet = new Set(view.settings.sites);
  const repoCount = view.sites.filter((s) => s.repoPath).length;
  const authCount = view.sites.filter((s) => authSet.has(s.id)).length;

  return (
    <>
      <section className="panel">
        <h2>
          <span>飞轮连接状态（SiteMoment ↔ 本地 AI 编程助手）</span>
          <span className="row" style={{ gap: 6 }}>
            <button
              className="btn btn-xs primary"
              disabled={busy}
              onClick={() => {
                const prompt = buildClaudeMatrixPrompt(days);
                askAgent({ prompt, autoSend: true, preferCli: true });
                void act(() => copyText(prompt), "已直接派给右侧 CLI Agent（同时已复制到剪贴板）");
              }}
            >
              ⚡ 一键启动矩阵飞轮
            </button>
            <button
              className="btn btn-xs"
              disabled={busy}
              onClick={() => act(() => api.enableAllDevbridgeSites(), "已开启 MCP 并授权全部矩阵站点")}
            >
              一键开启并授权全部站点
            </button>
          </span>
        </h2>
        {err && <p className="error">{err}</p>}
        {msg && <p className="src-note" role="status">{msg}</p>}

        <div className="flywheel-steps">
          <div className={"fw-step" + (enabled && authCount > 0 ? " done" : "")}>
            <div className="fw-step-num">1</div>
            <div className="fw-step-body">
              <b>开启只读 MCP 服务</b>
              <span>{enabled ? `已开启 · 已授权 ${authCount}/${view.sites.length} 个站点` : "尚未开启（点右上角一键开启）"}</span>
            </div>
          </div>
          <div className={"fw-step" + (repoCount > 0 ? " done" : "")}>
            <div className="fw-step-num">2</div>
            <div className="fw-step-body">
              <b>关联矩阵站点代码仓库</b>
              <span>已关联 {repoCount}/{view.sites.length} 个仓库（本地 AI 自动识别目录并直接改代码）</span>
            </div>
          </div>
          <div className="fw-step">
            <div className="fw-step-num">3</div>
            <div className="fw-step-body">
              <b>按需注册 MCP 到本地 AI（可选）</b>
              <span>日常推荐直接用极速 <code className="mono">sitemoment</code> CLI；如需 MCP 工具，可复制下方命令注册</span>
            </div>
          </div>
        </div>

        <div className="fw-cmd-box">
          <div className="row">
            <strong style={{ fontSize: 12 }}>一次性注册命令（Claude Code 终端运行）</strong>
            <span className="grow" />
            <button className="btn btn-xs" disabled={busy} onClick={() => act(() => copyText(cmds.claude), "已复制 Claude Code 注册命令")}>
              复制命令
            </button>
            <button className="btn btn-xs" disabled={busy} onClick={() => act(() => copyText(view.agents), "已复制 AGENTS.md / CLAUDE.md 飞轮规范")}>
              复制 CLAUDE.md 规范
            </button>
            <button className="btn btn-xs" disabled={busy} onClick={() => act(async () => setTestOut(await api.testDevbridge()))}>
              自检 MCP
            </button>
          </div>
          <pre className="devbridge-code" style={{ marginTop: 6 }}>{cmds.claude}</pre>
          {testOut && <pre className="devbridge-code" style={{ marginTop: 6 }}>{testOut}</pre>}
        </div>
      </section>

      <section className="panel">
        <h2>
          <span>矩阵站点仓库与授权管理 <span className="mono">{view.sites.length} 个站点</span></span>
        </h2>
        <div className="table-wrap">
          <table className="qtable ptable">
            <thead>
              <tr>
                <th>站点</th>
                <th>MCP 授权</th>
                <th>本地代码仓库</th>
                <th className="num">飞轮操作</th>
              </tr>
            </thead>
            <tbody>
              {view.sites.map((s) => {
                const allowed = authSet.has(s.id);
                return (
                  <tr key={s.id}>
                    <td>
                      <button className="link" onClick={() => onOpenSite(s.id, days)}><b>{s.host}</b></button>
                    </td>
                    <td>
                      <label style={{ display: "inline-flex", alignItems: "center", gap: 6, cursor: "pointer" }}>
                        <input
                          type="checkbox"
                          disabled={busy}
                          checked={allowed}
                          onChange={(e) =>
                            act(() =>
                              api.saveDevbridge({
                                ...view.settings,
                                enabled: true,
                                sites: toggleBridgeSite(view.settings.sites, s.id, e.target.checked),
                              }),
                            )
                          }
                        />
                        <span className={allowed ? "st-good" : "src-note"}>{allowed ? "允许读取" : "未授权"}</span>
                      </label>
                    </td>
                    <td className="mono url-cell" title={s.repoPath || "尚未关联"}>
                      {s.repoPath || <span className="src-note">未关联本地仓库</span>}
                    </td>
                    <td className="num row-ops">
                      <button
                        className="btn btn-xs"
                        disabled={busy}
                        onClick={() => act(() => api.associateDevbridgeRepo(s.id), `已关联 ${s.host} 本地仓库`)}
                      >
                        {s.repoPath ? "换目录" : "关联仓库"}
                      </button>
                      {s.repoPath && (
                        <>
                          <button
                            className="btn btn-xs"
                            disabled={busy}
                            title="在仓库根目录写入 .sitemoment 标记文件，Claude 自动识别站点"
                            onClick={() => act(async () => setMsg(`已写入 ${await api.writeDevbridgeSite(s.id)}`))}
                          >
                            写 .sitemoment
                          </button>
                          <button
                            className="btn btn-xs"
                            disabled={busy}
                            title="导出 .claude/skills/sitemoment-seo/SKILL.md 到仓库"
                            onClick={() => act(async () => setMsg(`已导出 ${await api.exportDevbridgeSkill(s.id)}`))}
                          >
                            导出 Skill
                          </button>
                        </>
                      )}
                    </td>
                  </tr>
                );
              })}
              {view.sites.length === 0 && (
                <tr><td colSpan={4} className="src-note">还没有添加站点。</td></tr>
              )}
            </tbody>
          </table>
        </div>
      </section>

      {view.calls.length > 0 && (
        <section className="panel">
          <h2>最近本地 Claude / MCP 调用记录 <span className="mono">最近 {view.calls.length} 次</span></h2>
          <div className="table-wrap">
            <table className="qtable ptable">
              <thead>
                <tr><th>时间</th><th>客户端</th><th>工具</th><th className="num">返回条数</th><th>状态</th></tr>
              </thead>
              <tbody>
                {view.calls.slice(0, 15).map((c) => (
                  <tr key={c.id}>
                    <td className="mono">{fmtDateTime(c.createdAt)}</td>
                    <td>{c.client || "—"}</td>
                    <td className="mono">{c.tool}</td>
                    <td className="num">{c.resultCount}</td>
                    <td>{c.error ? <span className="error">{c.error}</span> : <span className="st-good">正常</span>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}
    </>
  );
}
