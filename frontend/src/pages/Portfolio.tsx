import { useQueryState } from "../query-state";
import { useEffect, useMemo, useState } from "react";
import { askAgent } from "../agent/ask";
import { api, copyText, errText } from "../api";
import { buildClaudeActionPrompt, buildClaudeMatrixPrompt } from "../claude-flywheel";
import { FlywheelConsole } from "../components/FlywheelConsole";
import { Kpi } from "../components/KpiRow";
import type { BridgeView } from "../devbridge";
import { change, fmtCompact, fmtDuration, fmtInt, fmtPct, otherPeriod } from "../format";
import {
  behindSource, behindText, endsText, nextSort, skippedSites, sortRows, sourceClass, sourceText, totals, type PortfolioKey, type PortfolioSort,
} from "../portfolio";
import type { FlywheelDispatch, GrowthAction, Portfolio, PortfolioRow } from "../types";

type PortfolioTab = "cockpit" | "queue" | "flywheel";
type QueueFilter = "all" | "bleed" | "retention" | "search";

type Col = { key: PortfolioKey; label: string; src?: string; title?: string; core?: boolean };
const cols: Col[] = [
  { key: "host", label: "站点", core: true },
  { key: "clicks", label: "点击", src: "GSC", core: true },
  { key: "impressions", label: "展示", src: "GSC" },
  { key: "sessions", label: "会话", src: "GA4", core: true },
  { key: "avgEngagementSeconds", label: "停留时长", src: "GA4", title: "平均每次会话的前台互动停留时长", core: true },
  { key: "engagementRate", label: "互动率", src: "GA4", title: "互动会话 ÷ 总会话（1 − 跳出率）", core: true },
  { key: "bingClicks", label: "点击", src: "Bing" },
  { key: "health", label: "健康分", title: "最近一次每日体检", core: true },
  { key: "newUsers", label: "新增用户", src: "产品" },
  { key: "activeUsers", label: "活跃用户", src: "产品", title: "这段时间里活跃过的人数（去重），不能跨站点相加" },
  { key: "errors", label: "错误", src: "产品", title: "当前版本的错误次数" },
  { key: "rate5xx", label: "5xx", src: "产品", title: "返回 5xx 的请求占比" },
];

const kindLabels: Record<GrowthAction["kind"], string> = {
  health: "止血修复",
  decay: "流量衰退",
  low_ctr: "低 CTR 提效",
  striking: "8–20 冲刺",
  low_dwell: "留存与速度",
};

const num = (v: number | null | undefined) => (v == null ? "—" : fmtInt(v));

function Change({ cur, prev }: { cur: number | null; prev: number | null }) {
  if (cur === null || prev === null) return null;
  const d = change(cur, prev);
  return d ? <span className={"chg " + (d.up ? "up" : "down")}>{d.text}</span> : null;
}

function HealthCell({ score }: { score: number | null }) {
  if (score === null) return <>—</>;
  const cls = score >= 85 ? "good" : score >= 60 ? "warn" : "bad";
  return <span className={`health-pill ${cls}`}>{score}</span>;
}

function Cell({ row, k }: { row: PortfolioRow; k: PortfolioKey }) {
  switch (k) {
    case "clicks": return <>{num(row.clicks)}<Change cur={row.clicks} prev={row.prevClicks} /></>;
    case "impressions": return <>{num(row.impressions)}<Change cur={row.impressions} prev={row.prevImpressions} /></>;
    case "avgEngagementSeconds": {
      const v = row.avgEngagementSeconds ?? null;
      return <>{v === null || v <= 0 ? "—" : <span className={v < 20 ? "st-warn" : ""}>{fmtDuration(v)}</span>}</>;
    }
    case "engagementRate": {
      const v = row.engagementRate ?? null;
      return <>{v === null ? "—" : fmtPct(v)}</>;
    }
    case "rate5xx": return <>{row.rate5xx === null ? "—" : fmtPct(row.rate5xx)}</>;
    case "health": return <HealthCell score={row.health} />;
    case "host": return <b>{row.host}</b>;
    default: return <>{num(row[k])}</>;
  }
}

/** 全部站点: Matrix Growth Cockpit — unified overview, Claude Code dispatch queue, and MCP flywheel console. */
export function PortfolioPage({ rev, onOpen }: { rev: number | string; onOpen: (siteId: number, days: number) => void }) {
  const [days, setDays] = useQueryState("portfolio.days", 28, true);
  const [tab, setTab] = useQueryState<PortfolioTab>("portfolio.tab", "cockpit");
  const [queueFilter, setQueueFilter] = useState<QueueFilter>("all");
  const [showAllCols, setShowAllCols] = useState(false);
  const [pf, setPf] = useState<Portfolio | null>(null);
  const [actions, setActions] = useState<GrowthAction[]>([]);
  const [dispatches, setDispatches] = useState<Record<string, FlywheelDispatch>>({});
  const [bridge, setBridge] = useState<BridgeView | null>(null);
  const [filter, setFilter] = useState("");
  const [copiedKey, setCopiedKey] = useState("");
  const [err, setErr] = useState("");
  const [enabling, setEnabling] = useState(false);
  const [sort, setSort] = useQueryState<PortfolioSort>("sort", { key: "clicks", desc: true });

  useEffect(() => {
    let live = true;
    api.portfolio(days).then((p) => { if (live) { setPf(p); setErr(""); } }).catch((e) => {
      if (!live) return;
      setErr(errText(e));
      setPf((cur) => (cur && !otherPeriod(cur.days, days) ? cur : null));
    });
    api.portfolioGrowth?.(days)?.then((a) => { if (live) setActions(Array.isArray(a) ? a : []); }).catch(() => {});
    api.dispatches?.(0)?.then((list) => {
      if (live) setDispatches(Object.fromEntries((list ?? []).map((d) => [d.actionKey, d])));
    }).catch(() => {});
    api.devbridge?.().then((v) => { if (live) setBridge(v); }).catch(() => {});
    return () => { live = false; };
  }, [days, rev]);

  const repoBySite = useMemo(() => {
    const m = new Map<number, string>();
    for (const s of bridge?.sites ?? []) {
      if (s.repoPath) m.set(s.id, s.repoPath);
    }
    return m;
  }, [bridge]);

  const rows = useMemo(() => {
    const sorted = sortRows(pf?.rows ?? [], sort);
    const q = filter.trim().toLowerCase();
    return q ? sorted.filter((r) => r.host.toLowerCase().includes(q)) : sorted;
  }, [pf, sort, filter]);

  const filteredActions = useMemo(() => {
    return actions.filter((a) => {
      if (queueFilter === "bleed") return a.kind === "health" || a.kind === "decay";
      if (queueFilter === "retention") return a.kind === "low_dwell";
      if (queueFilter === "search") return a.kind === "low_ctr" || a.kind === "striking";
      return true;
    });
  }, [actions, queueFilter]);

  const sum = useMemo(() => totals(pf?.rows ?? []), [pf]);
  const skipped = useMemo(() => skippedSites(pf?.rows ?? []), [pf]);
  const healthyCount = useMemo(() => (pf?.rows ?? []).filter((r) => r.health !== null && r.health >= 85).length, [pf]);
  const checkedCount = useMemo(() => (pf?.rows ?? []).filter((r) => r.health !== null).length, [pf]);
  const stale = otherPeriod(pf?.days, days);
  const visibleCols = showAllCols ? cols : cols.filter((c) => c.core);

  const authCount = bridge?.settings.sites.length ?? 0;
  const repoCount = (bridge?.sites ?? []).filter((s) => s.repoPath).length;
  const totalSites = pf?.rows.length ?? bridge?.sites.length ?? 0;
  const mcpReady = Boolean(bridge?.settings.enabled && authCount > 0);

  const copyDispatch = (key: string, text: string, action?: GrowthAction) => {
    askAgent({ siteId: action?.siteId, prompt: text, autoSend: true, preferCli: true });
    copyText(text).catch(() => {});
    setCopiedKey(key);
    setTimeout(() => setCopiedKey((cur) => (cur === key ? "" : cur)), 2000);
    if (action) {
      api.recordDispatch?.(action.siteId, key, action.kind, action.title, action.estGain || action.impactScore)
        .then(() => {
          setDispatches((old) => ({
            ...old,
            [key]: { actionKey: key, siteId: action.siteId, kind: action.kind, title: action.title, dispatchedAt: Math.floor(Date.now() / 1000), baselineMetric: action.estGain || action.impactScore, status: "dispatched" },
          }));
        })
        .catch(() => {});
    }
  };

  const toggleVerify = (key: string, current: "dispatched" | "verified") => {
    const next = current === "verified" ? "dispatched" : "verified";
    api.setDispatchStatus?.(key, next)
      .then(() => setDispatches((old) => (old[key] ? { ...old, [key]: { ...old[key], status: next } } : old)))
      .catch(() => {});
  };

  const quickEnableMCP = async () => {
    setEnabling(true);
    try {
      await api.enableAllDevbridgeSites();
      setBridge(await api.devbridge());
    } catch (e) {
      setErr(errText(e));
    } finally {
      setEnabling(false);
    }
  };

  const renderActionCard = (a: GrowthAction, idx: number) => {
    const key = `${a.siteId}:${a.kind}:${a.target || idx}`;
    const repo = repoBySite.get(a.siteId);
    const disp = dispatches[key];
    return (
      <div key={key} className={`growth-card ${a.priority}`}>
        <div className="growth-top">
          <span className="growth-host">{a.host}</span>
          <span className={`badge ${a.priority === "high" ? "badge-warn" : "badge-cyan"}`}>{kindLabels[a.kind] ?? a.kind}</span>
          {repo ? <span className="badge badge-good" title={repo}>已连仓库</span> : <span className="badge" style={{ color: "var(--text-3)", borderColor: "var(--line)" }}>未连仓库</span>}
          {disp && (
            <span className={`badge ${disp.status === "verified" ? "badge-good" : "badge-cyan"}`}>
              {disp.status === "verified" ? "已验收 ✓" : "已派给 AI"}
            </span>
          )}
          {a.estGain > 0 && <span className="growth-gain">+{fmtInt(a.estGain)} 点击</span>}
        </div>
        <div className="growth-title">{a.title}</div>
        <p className="growth-detail">{a.detail}</p>
        <div className="growth-foot">
          <button
            className="btn btn-xs primary"
            title="直接派给右侧本地 CLI AI（Claude / Codex / Antigravity / Gemini 等）并复制 Prompt"
            onClick={() => copyDispatch(key, buildClaudeActionPrompt(a, repo), a)}
          >
            {copiedKey === key ? "已派给本地 AI ✓" : "✦ 派给本地 AI"}
          </button>
          {disp && (
            <button className="btn btn-xs" onClick={() => toggleVerify(key, disp.status)}>
              {disp.status === "verified" ? "撤销验收" : "标记已验收"}
            </button>
          )}
          <button className="btn btn-xs" onClick={() => onOpen(a.siteId, pf?.days ?? days)}>打开站点</button>
          <button className="btn btn-xs ghost" onClick={() => askAgent({ siteId: a.siteId, prompt: a.agentPrompt, autoSend: true })}>站内 Agent</button>
        </div>
      </div>
    );
  };

  return (
    <>
      <div className="toolbar">
        <div className="seg" role="group" aria-label="矩阵视图">
          <button aria-pressed={tab === "cockpit"} className={tab === "cockpit" ? "on" : ""} onClick={() => setTab("cockpit")}>
            矩阵总览 <span className="mono">{pf ? pf.rows.length : "…"}</span>
          </button>
          <button aria-pressed={tab === "queue"} className={tab === "queue" ? "on" : ""} onClick={() => setTab("queue")}>
            增长派单 <span className="mono">{actions.length}</span>
          </button>
          <button aria-pressed={tab === "flywheel"} className={tab === "flywheel" ? "on" : ""} onClick={() => setTab("flywheel")}>
            AI 飞轮
          </button>
        </div>
        <span className="grow" />
        <button
          className="btn primary"
          onClick={() => copyDispatch("matrix", buildClaudeMatrixPrompt(days))}
        >
          {copiedKey === "matrix" ? "已派给本地 AI ✓" : "✦ 启动本地 AI 飞轮"}
        </button>
        <div className="seg">
          {[7, 28, 90].map((d) => <button key={d} className={d === days ? "on" : ""} onClick={() => setDays(d)}>{d}d</button>)}
        </div>
      </div>

      <div className="content">
        {err && <p className="error kw-msg">{err}</p>}

        {tab === "flywheel" ? (
          <FlywheelConsole days={days} onOpenSite={onOpen} />
        ) : pf && pf.rows.length === 0 ? (
          <div className="empty">还没有站点。在左下角添加域名开始监控。</div>
        ) : tab === "queue" ? (
          <section className="panel">
            <h2>
              <span>跨站点优先派单队列 <span className="mono">{filteredActions.length} 项</span></span>
              <div className="seg" role="group" aria-label="队列筛选">
                {([
                  ["all", `全部 (${actions.length})`],
                  ["bleed", "止血 (P0/4xx/衰退)"],
                  ["retention", "留存与速度"],
                  ["search", "搜索增量 (CTR/冲刺)"],
                ] as const).map(([k, lbl]) => (
                  <button key={k} className={queueFilter === k ? "on" : ""} onClick={() => setQueueFilter(k)}>{lbl}</button>
                ))}
              </div>
            </h2>
            {filteredActions.length === 0 ? (
              <p className="src-note">当前筛选条件下没有待处理的增长机会。</p>
            ) : (
              <div className="growth-grid">{filteredActions.map(renderActionCard)}</div>
            )}
          </section>
        ) : (
          pf && pf.rows.length > 0 && (
            <>
              <div className="flywheel-bar">
                <div className="flywheel-bar-main">
                  <span className={"fw-dot " + (mcpReady ? "ok" : "warn")} />
                  <b>本地 AI 飞轮</b>
                  <span className="src-note">
                    {mcpReady
                      ? `已就绪 · 授权 ${authCount}/${totalSites} 站 · 已连代码仓库 ${repoCount}/${totalSites} 站`
                      : "未开启 MCP 授权（开启后本地 AI 编程助手可直接读取全部矩阵数据并自动修代码）"}
                  </span>
                </div>
                <div className="row" style={{ gap: 6 }}>
                  {!mcpReady && (
                    <button className="btn btn-xs primary" disabled={enabling} onClick={quickEnableMCP}>
                      {enabling ? "开启中…" : "一键开启并授权全站"}
                    </button>
                  )}
                  <button className="btn btn-xs" onClick={() => setTab("flywheel")}>管理仓库与 MCP →</button>
                </div>
              </div>

              <div className={"kpis" + (stale ? " stale" : "")}>
                <Kpi label="矩阵总点击" src="GSC" value={sum.clicks === null ? "—" : fmtCompact(sum.clicks)} delta={sum.clicks !== null && sum.prevClicks !== null ? change(sum.clicks, sum.prevClicks) : null} />
                <Kpi label="矩阵总会话" src="GA4" value={sum.sessions === null ? "—" : fmtCompact(sum.sessions)} delta={null} />
                <Kpi label="健康达标站点" src="体检" value={checkedCount ? `${healthyCount} / ${checkedCount}` : "—"} delta={null} />
                <Kpi label="高优待派单" src="飞轮" value={String(actions.length)} delta={null} onOpen={() => setTab("queue")} title="点击查看全部待派发给本地 AI 的优化任务" />
              </div>

              {actions.length > 0 && (
                <section className={"panel" + (stale ? " stale" : "")}>
                  <h2>
                    <span>今日最优先动作（Top {Math.min(3, actions.length)}）</span>
                    {actions.length > 3 && (
                      <button className="link" onClick={() => setTab("queue")}>
                        查看全部 {actions.length} 项派单 →
                      </button>
                    )}
                  </h2>
                  <div className="growth-grid">
                    {actions.slice(0, 3).map(renderActionCard)}
                  </div>
                </section>
              )}

              <section className={"panel" + (stale ? " stale" : "")}>
                <div className="panel-bar">
                  <b style={{ fontSize: 12, color: "var(--text-2)" }}>矩阵站点对照</b>
                  {pf.rows.length >= 4 && (
                    <input className="input search-in" placeholder="筛选域名…" value={filter} onChange={(e) => setFilter(e.target.value)} />
                  )}
                  <span className="grow" />
                  <button className="btn btn-xs" onClick={() => setShowAllCols((v) => !v)}>
                    {showAllCols ? "精简列视图" : "展开全部列 (+展示/Bing/产品)"}
                  </button>
                </div>
                <div className="table-wrap">
                  <table className="qtable ptable">
                    <thead>
                      <tr>
                        {visibleCols.map((c) => (
                          <th key={c.key} className={(c.key === "host" ? "" : "num ") + "sortable" + (sort.key === c.key ? " on" : "")} title={c.title}
                            aria-sort={sort.key === c.key ? (sort.desc ? "descending" : "ascending") : "none"}
                            onClick={() => setSort((s) => nextSort(s, c.key))}>
                            {c.label}{c.src && <span className="mono th-src">{c.src}</span>}
                            {sort.key === c.key && <span className="sort-mark">{sort.desc ? "↓" : "↑"}</span>}
                          </th>
                        ))}
                        <th>数据与仓库</th>
                      </tr>
                    </thead>
                    <tbody>
                      {rows.map((r) => {
                        const hasRepo = repoBySite.has(r.siteId);
                        return (
                          <tr key={r.siteId} className="click" onClick={() => onOpen(r.siteId, pf?.days ?? days)} title={`打开 ${r.host} 的概览`}>
                            {visibleCols.map((c) => {
                              const behind = behindSource(r, c.key);
                              return (
                                <td key={c.key} className={(c.key === "host" ? "" : "num") + (behind ? " behind" : "")} title={behind ? behindText(behind, c.key) : undefined}>
                                  <Cell row={r} k={c.key} />
                                </td>
                              );
                            })}
                            <td>
                              <div className="p-sources">
                                {hasRepo && <span className="mono st-good" title={repoBySite.get(r.siteId)}>Repo</span>}
                                {(r.sources ?? []).length === 0 ? <span className="st-warn">未绑定</span> : (r.sources ?? []).map((s) => (
                                  <span key={s.source} className={"mono " + sourceClass(s)} title={s.error || `${s.label}${s.state ? " · " + s.state : ""}${s.newestDay ? " · 数据到 " + s.newestDay : ""}`}>
                                    {sourceText(s)}
                                  </span>
                                ))}
                              </div>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                    <tfoot>
                      <tr className="total">
                        <td>{skipped > 0 ? `合计（不含 ${skipped} 个数据落后站）` : "合计"}</td>
                        {visibleCols.slice(1).map((c) => {
                          if (c.key === "clicks") return <td key={c.key} className="num">{num(sum.clicks)}<Change cur={sum.clicks} prev={sum.prevClicks} /></td>;
                          if (c.key === "impressions") return <td key={c.key} className="num">{num(sum.impressions)}<Change cur={sum.impressions} prev={sum.prevImpressions} /></td>;
                          if (c.key === "sessions") return <td key={c.key} className="num">{num(sum.sessions)}</td>;
                          if (c.key === "bingClicks") return <td key={c.key} className="num">{num(sum.bingClicks)}</td>;
                          if (c.key === "newUsers") return <td key={c.key} className="num">{num(sum.newUsers)}</td>;
                          if (c.key === "errors") return <td key={c.key} className="num">{num(sum.errors)}</td>;
                          return <td key={c.key} className="num">—</td>;
                        })}
                        <td />
                      </tr>
                    </tfoot>
                  </table>
                </div>
                {(pf.ends ?? []).length > 0 && <p className="src-note">{endsText(pf.ends)}</p>}
              </section>
            </>
          )
        )}
      </div>
    </>
  );
}
