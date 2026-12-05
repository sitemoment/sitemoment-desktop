import { useCallback, useEffect, useState } from "react";
import { askAgent } from "../agent/ask";
import { api, copyText, errText } from "../api";
import type { SEOAuditReport, Site, SkillView } from "../types";

export function SkillsPage({ site }: { site: Site }) {
  const [skills, setSkills] = useState<SkillView[]>([]);
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState("");
  const [note, setNote] = useState("");
  const [docTab, setDocTab] = useState<Record<string, "closed" | "skill" | "spec">>({});
  const [auditTarget, setAuditTarget] = useState(`https://${site.host}`);
  const [maxPages, setMaxPages] = useState(8);
  const [report, setReport] = useState<SEOAuditReport | null>(null);
  const [copiedId, setCopiedId] = useState("");

  useEffect(() => {
    setAuditTarget(`https://${site.host}`);
    setReport(null);
  }, [site.id, site.host]);

  const load = useCallback(async () => {
    setErr("");
    try {
      setSkills(await api.skills(site.id));
    } catch (e) {
      setErr(errText(e));
    }
  }, [site.id]);

  useEffect(() => {
    void load();
  }, [load]);

  const toggleEnable = async (sk: SkillView) => {
    setBusy(`enable:${sk.id}`);
    setErr("");
    setNote("");
    try {
      const next = await api.setSkillEnabled(sk.id, !sk.enabled, site.id);
      setSkills(next);
      setNote(
        !sk.enabled
          ? `已启用「${sk.name}」，并自动同步到 Claude Code、Codex 与 Antigravity；新开右侧 AI 会话将自动携带此 Skill。`
          : `已停用「${sk.name}」（已写入外部目录的文件如需删除可点下方对应移除按钮）。`,
      );
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy("");
    }
  };

  const syncAgent = async (sk: SkillView, target: "claude" | "codex" | "antigravity" | "all" | "repo", install: boolean) => {
    setBusy(`sync:${sk.id}:${target}`);
    setErr("");
    setNote("");
    try {
      const next = await api.syncSkillToAgent(sk.id, target, install, site.id);
      setSkills(next);
      const label = target === "repo" ? "站点代码仓库 (.agents/skills)" : target === "all" ? "全部本地 AI 工具" : target;
      setNote(install ? `已同步 ${sk.id} 到 ${label}。` : `已从 ${label} 移除 ${sk.id}。`);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy("");
    }
  };

  const runAudit = async () => {
    setBusy("audit");
    setErr("");
    setNote("");
    try {
      const rep = await api.runSEOAudit(site.id, auditTarget.trim() || `https://${site.host}`, maxPages);
      setReport(rep);
      setNote(`静态页 SEO 审计完成（${rep.pagesAudited} 页）：FAIL ${rep.counts.fail} · WARN ${rep.counts.warn} · PASS ${rep.counts.pass}`);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy("");
    }
  };

  const dispatchFixToAI = (sk: SkillView) => {
    const issues = (report?.findings ?? [])
      .filter((f) => f.severity === "FAIL" || f.severity === "WARN")
      .slice(0, 12)
      .map((f) => `- [${f.severity}] (${f.scope}) ${f.code}: ${f.message}`);

    askAgent({
      siteId: site.id,
      preferCli: true,
      autoSend: true,
      prompt: [
        `请使用 \`${sk.id}\` skill 检测并优化站点 ${site.host} 的静态页 SEO：`,
        sk.repoPath ? `本地代码仓库：${sk.repoPath}` : `（提示：如需直接改代码，可先在站点设置绑定本地代码仓库）`,
        ...(issues.length > 0
          ? [`\n刚跑完的检测问题（目标：${report?.target}，FAIL ${report?.counts.fail} / WARN ${report?.counts.warn}）：`, ...issues]
          : [`\n请先运行检测脚本审计当前站点或本地 ./dist 目录：`]),
        ``,
        `执行步骤：`,
        `1. 遵循 \`seo-static-audit\` 规范逐项排查并修复所有 FAIL（P0 阻断项）与关键 WARN（脚本数量、图片尺寸、OG/JSON-LD、robots/sitemap/llms.txt、Blog 分页与 Help 源码侧栏）；`,
        `2. 修改后重新构建静态产物，再次运行 \`python3 "${sk.scriptPath || "~/.codex/skills/seo-static-audit/scripts/audit_seo.py"}" <url-or-dist>\` 复测到 FAIL=0；`,
        `3. 汇报改了哪些文件以及前后对比结果。`,
      ].join("\n"),
    });
  };

  return (
    <>
      <div className="toolbar">
        <b>SiteMoment 内置 Skills</b>
        <span className="mono">一键启用并同步给 Claude Code / Codex / Antigravity</span>
        <span className="grow" />
        <button className="btn" disabled={!!busy} onClick={() => void load()}>
          ↻ 刷新状态
        </button>
      </div>

      <div className="content">
        {note && <p className="src-note kw-msg">{note}</p>}
        {err && <p className="error kw-msg">{err}</p>}

        {skills.map((sk) => {
          const tab = docTab[sk.id] ?? "closed";
          return (
            <section className="panel sk-card" key={sk.id}>
              <div className="sk-head">
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div className="sk-title-row">
                    <span className="sk-icon" aria-hidden="true">✦</span>
                    <h2 style={{ margin: 0 }}>{sk.name}</h2>
                    <code className="mono sk-id">{sk.id}</code>
                    <span className="badge">{sk.category}</span>
                    {sk.enabled && <span className="badge st-good">已启用</span>}
                  </div>
                  <p className="src-note" style={{ marginTop: 6 }}>{sk.summary}</p>
                  <div className="sk-tags">
                    {sk.tags.map((t) => (
                      <span className="bl-tier-tag" key={t}>{t}</span>
                    ))}
                  </div>
                </div>
                <label className="switch-inline sk-toggle">
                  <input
                    type="checkbox"
                    checked={sk.enabled}
                    disabled={!!busy}
                    onChange={() => void toggleEnable(sk)}
                  />
                  <span>{sk.enabled ? "已启用" : "未启用"}</span>
                </label>
              </div>

              <div className="sk-sync-bar">
                <span className="sk-sync-label">分发到 AI 编程助手：</span>
                <button
                  className={"btn btn-xs" + (sk.installedClaude ? " on" : "")}
                  disabled={!!busy}
                  onClick={() => void syncAgent(sk, "claude", !sk.installedClaude)}
                  title="~/.claude/skills/seo-static-audit"
                >
                  {sk.installedClaude ? "✓ Claude Code" : "+ 安装到 Claude"}
                </button>
                <button
                  className={"btn btn-xs" + (sk.installedCodex ? " on" : "")}
                  disabled={!!busy}
                  onClick={() => void syncAgent(sk, "codex", !sk.installedCodex)}
                  title="~/.codex/skills/seo-static-audit"
                >
                  {sk.installedCodex ? "✓ Codex" : "+ 安装到 Codex"}
                </button>
                <button
                  className={"btn btn-xs" + (sk.installedAntigravity ? " on" : "")}
                  disabled={!!busy}
                  onClick={() => void syncAgent(sk, "antigravity", !sk.installedAntigravity)}
                  title="~/.gemini/config/skills/seo-static-audit"
                >
                  {sk.installedAntigravity ? "✓ Antigravity" : "+ 安装到 agy"}
                </button>
                <button
                  className={"btn btn-xs" + (sk.installedRepo ? " on" : "")}
                  disabled={!!busy || !sk.repoPath}
                  onClick={() => void syncAgent(sk, "repo", !sk.installedRepo)}
                  title={sk.repoPath ? `${sk.repoPath}/.agents/skills/${sk.id}` : "请先在站点设置绑定本地代码仓库"}
                >
                  {sk.installedRepo ? "✓ 已写入当前站点仓库" : "+ 写入当前站点仓库"}
                </button>
                <span className="grow" />
                <button
                  className={"btn btn-xs" + (tab === "skill" ? " primary" : "")}
                  onClick={() => setDocTab((m) => ({ ...m, [sk.id]: tab === "skill" ? "closed" : "skill" }))}
                >
                  {tab === "skill" ? "▾ 收起 SKILL.md" : "📖 查看 SKILL.md"}
                </button>
                <button
                  className={"btn btn-xs" + (tab === "spec" ? " primary" : "")}
                  onClick={() => setDocTab((m) => ({ ...m, [sk.id]: tab === "spec" ? "closed" : "spec" }))}
                >
                  {tab === "spec" ? "▾ 收起完整规范" : "📋 查看 15 节规范"}
                </button>
              </div>

              {tab !== "closed" && (
                <div className="sk-doc-box">
                  <div className="row" style={{ justifyContent: "space-between", alignItems: "center", marginBottom: 6 }}>
                    <span className="mono" style={{ fontSize: 11.5 }}>
                      {tab === "skill" ? `${sk.id}/SKILL.md` : `${sk.id}/references/spec.md`}
                    </span>
                    <button
                      className="btn btn-xs"
                      onClick={() => {
                        const txt = tab === "skill" ? sk.skillMd : sk.specMd;
                        void copyText(txt).then(() => {
                          setCopiedId(`${sk.id}:${tab}`);
                          setTimeout(() => setCopiedId(""), 1400);
                        });
                      }}
                    >
                      {copiedId === `${sk.id}:${tab}` ? "已复制 ✓" : "复制全文"}
                    </button>
                  </div>
                  <pre className="sk-pre">{tab === "skill" ? sk.skillMd : sk.specMd}</pre>
                </div>
              )}

              {sk.hasAuditor && (
                <div className="sk-auditor">
                  <div className="sk-auditor-head">
                    <b>🔍 静态页 SEO 现场检测（原始 HTML · 不跑 JS）</b>
                    <span className="src-note" style={{ margin: 0 }}>
                      支持线上 URL、本地开发服（如 <code className="mono">http://127.0.0.1:4321</code>）或本地静态构建目录（如 <code className="mono">/path/to/dist</code>）。
                    </span>
                  </div>
                  <div className="row" style={{ gap: 8, marginTop: 8, flexWrap: "wrap" }}>
                    <input
                      className="input mono"
                      style={{ flex: 1, minWidth: 260 }}
                      value={auditTarget}
                      onChange={(e) => setAuditTarget(e.target.value)}
                      placeholder={`https://${site.host} 或本地 ./dist 路径`}
                    />
                    <select
                      value={maxPages}
                      onChange={(e) => setMaxPages(Number(e.target.value))}
                      aria-label="最大检测页数"
                    >
                      <option value={5}>抽检 5 页</option>
                      <option value={8}>抽检 8 页</option>
                      <option value={15}>抽检 15 页</option>
                    </select>
                    <button className="btn primary" disabled={!!busy} onClick={() => void runAudit()}>
                      {busy === "audit" ? "检测中…" : "▶ 立即按规范检测"}
                    </button>
                    <button className="btn" onClick={() => dispatchFixToAI(sk)}>
                      ✨ 派给右侧 AI 修复
                    </button>
                  </div>

                  {report && (
                    <div className="sk-report">
                      <div className="bl-kpis" style={{ marginBottom: 10 }}>
                        <div className="bl-kpi">
                          <small>检测页面</small>
                          <b>{report.pagesAudited} 页</b>
                        </div>
                        <div className="bl-kpi">
                          <small>阻断项 FAIL</small>
                          <b className={report.counts.fail > 0 ? "st-bad" : "st-good"}>{report.counts.fail}</b>
                        </div>
                        <div className="bl-kpi">
                          <small>优化建议 WARN</small>
                          <b className={report.counts.warn > 0 ? "st-warn" : "st-good"}>{report.counts.warn}</b>
                        </div>
                        <div className="bl-kpi">
                          <small>通过 PASS</small>
                          <b className="st-good">{report.counts.pass}</b>
                        </div>
                      </div>

                      {report.pages.length > 0 && (
                        <div className="table-wrap" style={{ marginBottom: 10 }}>
                          <table className="qtable ptable">
                            <thead>
                              <tr>
                                <th>页面路径</th>
                                <th className="num">HTTP</th>
                                <th className="num">H1</th>
                                <th className="num">站内链接</th>
                                <th className="num">JS 脚本</th>
                                <th>JSON-LD 类型</th>
                                <th>Title</th>
                              </tr>
                            </thead>
                            <tbody>
                              {report.pages.map((p) => (
                                <tr key={p.path}>
                                  <td className="mono">{p.path}</td>
                                  <td className="num mono">{p.status}</td>
                                  <td className={`num mono ${p.h1Count === 1 ? "st-good" : "st-warn"}`}>{p.h1Count}</td>
                                  <td className="num mono">{p.internalLinks}</td>
                                  <td className={`num mono ${p.jsScripts > 6 ? "st-warn" : "st-good"}`}>{p.jsScripts}</td>
                                  <td className="mono" style={{ fontSize: 11 }}>{p.jsonLdTypes?.join(", ") || "—"}</td>
                                  <td style={{ maxWidth: 240, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }} title={p.title}>{p.title || "—"}</td>
                                </tr>
                              ))}
                            </tbody>
                          </table>
                        </div>
                      )}

                      <div className="sk-findings">
                        {(["FAIL", "WARN", "PASS"] as const).map((sev) => {
                          const items = report.findings.filter((f) => f.severity === sev);
                          if (!items.length) return null;
                          return (
                            <div key={sev} className="sk-finding-group">
                              <b className={sev === "FAIL" ? "st-bad" : sev === "WARN" ? "st-warn" : "st-good"}>
                                {sev}（{items.length}）
                              </b>
                              <ul>
                                {items.map((f, idx) => (
                                  <li key={`${f.code}-${idx}`}>
                                    <span className="bl-tier-tag">{f.category}</span>{" "}
                                    <code className="mono">{f.scope}</code>{" "}
                                    <span>{f.message}</span>
                                  </li>
                                ))}
                              </ul>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  )}
                </div>
              )}
            </section>
          );
        })}
      </div>
    </>
  );
}
