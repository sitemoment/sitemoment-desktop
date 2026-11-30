import { useEffect, useRef, useState } from "react";
import { api, copyText, errText } from "../api";
import { useTabActive } from "../navigation";
import { installCommands, toggleBridgeSite, type BridgeView, type BridgeSettings } from "../devbridge";

export function DevbridgePanel({ siteId }: { siteId?: number }) {
  const active = useTabActive();
  const [v, setView] = useState<BridgeView | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [test, setTest] = useState("");
  const lock = useRef(false);
  useEffect(() => {
    if (!active) return;
    let live = true;
    api.devbridge().then(
      (v) => {
        if (live) setView(v);
      },
      (e) => {
        if (live) setError(errText(e));
      },
    );
    return () => {
      live = false;
    };
  }, [active, siteId]);
  const act = async (fn: () => Promise<unknown>) => {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setError("");
    setMessage("");
    try {
      await fn();
      setView(await api.devbridge());
    } catch (e) {
      setError(errText(e));
    } finally {
      lock.current = false;
      setBusy(false);
    }
  };
  const save = (patch: Partial<BridgeSettings>) =>
    act(async () => {
      const current = await api.devbridge();
      await api.saveDevbridge({ ...current.settings, ...patch });
    });
  const saveSite = (id: number, enabled: boolean) =>
    act(async () => {
      const current = await api.devbridge();
      await api.saveDevbridge({ ...current.settings, sites: toggleBridgeSite(current.settings.sites, id, enabled) });
    });
  const copy = (text: string) =>
    act(async () => {
      await copyText(text);
      setMessage("已复制");
    });
  const commands = v && installCommands(v.executable, v.platform);
  return (
    <section className="panel devbridge-panel">
      <h2>AI 编程助手</h2>
      {siteId === undefined && (
        <p>
          让 Claude Code、Codex、Cursor
          读取已授权站点的体检、产品错误和搜索机会，并检查本地开发页面。默认关闭；打开后只读。永远不提供产品用户、事件、密钥或付费工具。
        </p>
      )}
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      {message && <p role="status">{message}</p>}
      {!v ? (
        <p>读取设置中…</p>
      ) : (
        <>
          {siteId === undefined && (
            <>
              <label className="row">
                <input
                  type="checkbox"
                  disabled={busy}
                  checked={v.settings.enabled}
                  onChange={(e) => save({ enabled: e.target.checked })}
                />
                启用 AI 编程助手
              </label>
              <label className="row">
                <input type="checkbox" checked={false} disabled />
                允许写操作（P2）
              </label>
              <p className="hint">写操作：P2 提供。当前只有只读和网址验证工具。</p>
            </>
          )}
          {siteId !== undefined && (
            <p className="hint">本地 Claude Code / Codex 能否读取这个站点的数据（总开关在全局设置）。</p>
          )}
          {v.sites
            .filter((s) => s.id === siteId)
            .map((s) => (
              <div key={s.id}>
                <div className="src-row">
                  <span className="src-name">允许读取</span>
                  <input
                    aria-label={`允许读取 ${s.host}`}
                    type="checkbox"
                    disabled={busy}
                    checked={v.settings.sites.includes(s.id)}
                    onChange={(e) => saveSite(s.id, e.target.checked)}
                  />
                </div>
                <div className="src-row">
                  <span className="src-name">关联代码仓库</span>
                  <span className="src-main mono">{s.repoPath || "尚未关联代码仓库"}</span>
                  <span className="grow" />
                  <button className="btn" disabled={busy} onClick={() => act(() => api.associateDevbridgeRepo(s.id))}>
                    选择文件夹
                  </button>
                  {s.repoPath && (
                    <button className="btn" disabled={busy} onClick={() => act(() => api.clearDevbridgeRepo(s.id))}>
                      取消关联
                    </button>
                  )}
                  <button
                    className="btn"
                    disabled={busy || !s.repoPath}
                    onClick={() =>
                      act(async () => {
                        setMessage(`已写入 ${await api.writeDevbridgeSite(s.id)}`);
                      })
                    }
                  >
                    写 .sitemoment 到仓库
                  </button>
                </div>
              </div>
            ))}
          {siteId === undefined && (
            <>
              <h3>安装命令</h3>
              <p className="hint">
                在站点仓库中运行。
                {v.platform === "windows"
                  ? "下列命令用于 PowerShell；Windows stdio 连接仍需实机验收。"
                  : "复制后在终端运行。"}
                导出不会覆盖已有文件。
              </p>
              {commands &&
                (Object.keys(commands) as (keyof typeof commands)[]).map((key) => (
                  <div key={key}>
                    <div className="row">
                      <strong>{{ claude: "Claude Code", codex: "Codex", cursor: "Cursor JSON" }[key]}</strong>
                      <button className="btn" disabled={busy} onClick={() => copy(commands[key])}>
                        复制
                      </button>
                    </div>
                    <pre className="devbridge-code">{commands[key]}</pre>
                  </div>
                ))}
              <div className="row">
                <button className="btn" disabled={busy} onClick={() => copy(v.agents)}>
                  复制 AGENTS.md 片段
                </button>
                <button
                  className="btn"
                  disabled={busy}
                  onClick={() => act(async () => setTest(await api.testDevbridge()))}
                >
                  测试
                </button>
                <button className="btn" disabled={busy} onClick={() => act(async () => {})}>
                  刷新调用记录
                </button>
              </div>
              {test && (
                <pre className="devbridge-code" role="status">
                  {test}
                </pre>
              )}
              <h3>导出到项目</h3>
              {v.sites
                .filter((s) => s.repoPath)
                .map((s) => (
                  <div className="row" key={s.id}>
                    <span>{s.host}</span>
                    <button
                      className="btn"
                      disabled={busy}
                      onClick={() =>
                        act(async () => {
                          setMessage(`已导出 ${await api.exportDevbridgeSkill(s.id)}`);
                        })
                      }
                    >
                      导出技能到项目
                    </button>
                  </div>
                ))}
              <h3>调用记录</h3>
              <p className="hint">最近 200 条，保留 30 天；不记录参数和密钥。</p>
              <div className="devbridge-calls">
                <table>
                  <thead>
                    <tr>
                      <th>时间 / 客户端</th>
                      <th>工具 / 站点</th>
                      <th>结果</th>
                    </tr>
                  </thead>
                  <tbody>
                    {v.calls.map((c) => (
                      <tr key={c.id}>
                        <td>
                          {new Date(c.createdAt * 1000).toLocaleString("zh-CN")}
                          <br />
                          {c.client || "未命名客户端"}
                        </td>
                        <td>
                          {c.tool}
                          <br />
                          {v.sites.find((s) => s.id === c.siteId)?.host || "—"}
                        </td>
                        <td>{c.error || `${c.resultCount} 条 · 只读`}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                {!v.calls.length && <p className="hint">暂无调用记录</p>}
              </div>
            </>
          )}
        </>
      )}
    </section>
  );
}
