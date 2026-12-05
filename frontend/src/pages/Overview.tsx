import { useQueryState } from "../query-state";
import { useEffect, useState } from "react";
import { askAgent } from "../agent/ask";
import { api, copyText, errText, onEvent } from "../api";
import { buildClaudeActionPrompt, buildClaudeSitePrompt } from "../claude-flywheel";
import { BindingRequired } from "../navigation";
import { ClicksChart } from "../components/ClicksChart";
import { HealthPanel } from "../components/HealthPanel";
import { KpiRow, TilesRow } from "../components/KpiRow";
import { QueriesTable } from "../components/QueriesTable";
import { fmtCompact, fmtInt, fmtPct, syncStatusLabel } from "../format";
import { overviewKpis } from "../portfolio";
import type { CFSummary, FlywheelDispatch, GrowthAction, Overview, PSISummary, Site, SiteGrowth, SyncProgress, SyncStatus, SearchSource } from "../types";

const PROGRESS_REFRESH_INTERVAL_MS = 5000;

const actionKindLabels: Record<GrowthAction["kind"], string> = {
  health: "止血修复",
  decay: "流量衰退",
  low_ctr: "低 CTR 提效",
  striking: "排名 8–20 冲刺",
  low_dwell: "留存与速度",
};

export function OverviewPage({ site, status, paused, onOpenHealth, onOpenTraffic, onOpenSearch, onOpenProduct, onOpenProgress }: {
  site: Site; status?: SyncStatus; paused?: boolean;
  onOpenHealth: () => void;
  onOpenTraffic: (days: number, metric?: "sessions" | "dwell", subTab?: "all" | "ga" | "psi" | "cf") => void;
  onOpenSearch: (source: SearchSource, days: number, metric?: "clicks" | "impressions") => void;
  onOpenProduct?: (days: number, metric?: string) => void;
  onOpenProgress: () => void;
}) {
  const [days, setDays] = useQueryState("overview.days", 28, true);
  const [detailTab, setDetailTab] = useQueryState<"search" | "health">("overview.detail", "search");
  const [ov, setOv] = useState<Overview | null>(null);
  const [growth, setGrowth] = useState<SiteGrowth | null>(null);
  const [dispatches, setDispatches] = useState<Record<string, FlywheelDispatch>>({});
  const [cf, setCf] = useState<CFSummary | null>(null);
  const [psi, setPsi] = useState<PSISummary | null>(null);
  const [copiedKey, setCopiedKey] = useState("");
  const [kwNote, setKwNote] = useState("");
  const [err, setErr] = useState("");

  const [loading, setLoading] = useState(true);
  const [revision, setRevision] = useState(0);
  const running = status?.state === "running";
  useEffect(() => {
    let live = true;
    let request = 0;
    let lastFetch = 0;
    const load = () => {
      const seq = ++request;
      lastFetch = Date.now();
      setLoading(true);
      api.overview(site.id, days).then((o) => {
        if (live && seq === request) { setOv(o); setErr(""); }
      }, (e) => { if (live && seq === request) setErr(errText(e)); })
        .finally(() => { if (live && seq === request) setLoading(false); });
      api.siteGrowth?.(site.id, days)?.then((g) => {
        if (live && seq === request) setGrowth(g);
      }).catch(() => {});
      api.dispatches?.(site.id)?.then((list) => {
        if (live && seq === request) setDispatches(Object.fromEntries((list ?? []).map((d) => [d.actionKey, d])));
      }).catch(() => {});
      api.cfSummary?.(site.id, days)?.then((c) => {
        if (live && seq === request) setCf(c);
      }).catch(() => {});
      api.psiSummary?.(site.id, "mobile")?.then((p) => {
        if (live && seq === request) setPsi(p);
      }).catch(() => {});
    };
    load();
    const off = running ? onEvent<SyncProgress>("sync:progress", (p) => {
      if (p.siteId === site.id && Date.now() - lastFetch >= PROGRESS_REFRESH_INTERVAL_MS) load();
    }) : () => {};
    return () => { live = false; off(); };
  }, [site.id, site.gscProperty, site.gaProperty, site.bingSite, site.mxdpBase, site.cfZoneId, days, status?.at, running, revision]);

  const stale = ov && ov.days !== days;
  const openTraffic = (metric?: "sessions" | "dwell", subTab?: "all" | "ga" | "psi" | "cf") =>
    metric || subTab ? onOpenTraffic(ov?.days ?? days, metric, subTab) : onOpenTraffic(ov?.days ?? days);
  const openSearch = (source: SearchSource, metric?: "clicks" | "impressions") =>
    metric ? onOpenSearch(source, ov?.days ?? days, metric) : onOpenSearch(source, ov?.days ?? days);
  const openProduct = onOpenProduct ? (metric?: string) => onOpenProduct(ov?.days ?? days, metric) : undefined;

  const copyPrompt = (key: string, text: string, action?: GrowthAction) => {
    askAgent({ siteId: site.id, prompt: text, autoSend: true, preferCli: true });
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

  const addKeyword = (query: string) => {
    api.addKeywords?.(site.id, query, "target")
      .then(() => setKwNote(`已将「${query}」加入本站目标关键词`))
      .catch((e) => setErr(errText(e)));
  };
  const jumpAction = (a: GrowthAction) => {
    if (a.page === "health") onOpenHealth();
    else if (a.page === "traffic") openTraffic();
    else openSearch("google");
  };
  const actions = growth?.siteId === site.id ? (growth.actions ?? []) : [];

  const feedback = <>
    {err && <p className="error kw-msg">{err} <button className="btn" onClick={() => setRevision((n) => n + 1)}>重试</button></p>}
    {kwNote && <p className="src-note kw-msg" role="status">{kwNote}</p>}
    {stale && <p className="src-note kw-msg" role="status">{loading ? `正在读取 ${days} 天` : `${days} 天读取失败`}，暂显示 {ov.days} 天的数据。</p>}
    {loading && !ov && <p className="src-note kw-msg" role="status">正在读取概览…</p>}
  </>;

  const renderActionCards = () => (
    <section className={"panel" + (stale ? " stale" : "")}>
      <h2>
        <span>本站增长派单 <span className="mono">{actions.length} 项</span></span>
        <button
          className="btn btn-xs primary"
          onClick={() => copyPrompt("site-all", buildClaudeSitePrompt(site, days, actions))}
        >
          {copiedKey === "site-all" ? "已派给本地 AI ✓" : "✦ 整站派给本地 AI"}
        </button>
      </h2>
      <div className="growth-grid">
        {actions.map((a, i) => {
          const key = `${a.siteId}:${a.kind}:${a.target || i}`;
          const disp = dispatches[key];
          return (
            <div key={key} className={`growth-card ${a.priority}`}>
              <div className="growth-top">
                <span className={`badge ${a.priority === "high" ? "badge-warn" : "badge-cyan"}`}>{actionKindLabels[a.kind] ?? a.kind}</span>
                {disp && (
                  <span className={`badge ${disp.status === "verified" ? "badge-good" : "badge-cyan"}`}>
                    {disp.status === "verified" ? "已验收 ✓" : "已派给 AI"}
                  </span>
                )}
                {a.estGain > 0 && <span className="growth-gain">+{fmtInt(a.estGain)} 潜在点击</span>}
              </div>
              <div className="growth-title">{a.title}</div>
              <p className="growth-detail">{a.detail}</p>
              <div className="growth-foot">
                <button
                  className="btn btn-xs primary"
                  onClick={() => copyPrompt(key, buildClaudeActionPrompt(a, site.repoPath), a)}
                >
                  {copiedKey === key ? "已派给 AI ✓" : "✦ 派给 AI"}
                </button>
                {disp && (
                  <button className="btn btn-xs" onClick={() => toggleVerify(key, disp.status)}>
                    {disp.status === "verified" ? "撤销验收" : "标记已验收"}
                  </button>
                )}
                <button className="btn btn-xs" onClick={() => jumpAction(a)}>查看明细</button>
                <button className="btn btn-xs ghost" onClick={() => askAgent({ siteId: site.id, prompt: a.agentPrompt, autoSend: true })}>Agent</button>
              </div>
            </div>
          );
        })}
      </div>
    </section>
  );

  const kpis = overviewKpis(site, ov);
  const tilesOnly = kpis === "tiles" && ov ? <TilesRow tiles={ov.tiles} onOpenTraffic={openTraffic} onOpenSearch={openSearch} onOpenProduct={openProduct} /> : null;
  if (!site.gscProperty) {
    return (
      <div className="content">
        {feedback}
        {tilesOnly && <div className={"kw-msg" + (stale ? " stale" : "")}>{tilesOnly}</div>}
        {actions.length > 0 && renderActionCards()}
        <BindingRequired source="gsc" />
        <HealthPanel site={site} wide onOpen={onOpenHealth} />
      </div>
    );
  }
  return (
    <>
      <div className="toolbar">
        <span><b>{site.host}</b></span>
        {status?.state === "done" && <span className="mono">{syncStatusLabel(status, !!paused, null)}</span>}
        {!!status?.remaining && <button className="btn" onClick={onOpenProgress}>查看进度</button>}
        {status?.state === "failed" && <span className="error">{status.error}</span>}
        <span className="grow" />
        <button
          className="btn primary"
          onClick={() => copyPrompt("toolbar-claude", buildClaudeSitePrompt(site, days, actions))}
        >
          {copiedKey === "toolbar-claude" ? "已派给本地 AI ✓" : "✦ 派给本地 AI"}
        </button>
        <button className="btn" onClick={() => askAgent({
          siteId: site.id,
          prompt: `请先调用 site_full_brief（${days} 天）和 growth_opportunities，把 ${site.host} 的 Cloudflare 边缘、PageSpeed 首屏性能、GSC 搜索获客、GA4 停留时长和产品数据串联起来做一次全链路诊断，排出本周最值得投入的前 3 件事并创建验收任务。`,
          autoSend: true,
        })}>站内 AI 诊断 ◨</button>
        <div className="seg">
          {[7, 28, 90].map((d) => <button key={d} className={d === days ? "on" : ""} onClick={() => setDays(d)}>{d}d</button>)}
        </div>
        <button className="btn" disabled={running || paused} title={paused ? "同步已暂停，到 设置 → 同步 取消暂停" : undefined}
          onClick={() => api.syncNow(site.id).catch((e) => setErr(errText(e)))}>
          {paused ? "同步已暂停，先取消暂停" : running ? "同步中…" : "立即同步"}
        </button>
      </div>
      <div className="content" aria-busy={loading}>
        {feedback}
        {kpis !== "full" || !ov ? (
          <>
            {tilesOnly}
            <div className="empty">
              {paused ? "同步已暂停，到 设置 → 同步 取消暂停。" : running ? "正在同步 Search Console 数据。第一次会回填 16 个月，大约需要几分钟。" : tilesOnly ? "还没有 Search Console 数据，点「立即同步」。" : "还没有数据，点「立即同步」。"}
            </div>
            <HealthPanel site={site} wide onOpen={onOpenHealth} />
          </>
        ) : (
          <>
            <div className={"kw-msg" + (stale ? " stale" : "")}>
              <KpiRow ov={ov} onOpenTraffic={openTraffic} onOpenSearch={openSearch} onOpenProduct={openProduct} />
            </div>

            <div className="funnel-strip">
              <span className="funnel-label">全链路飞轮</span>
              {site.repoPath ? (
                <span className="funnel-pill static" title={site.repoPath}>
                  <span className="fw-dot ok" />
                  <b>本地仓库</b>
                  <span className="mono">{site.repoPath.split("/").slice(-2).join("/")}</span>
                </span>
              ) : (
                <span className="funnel-pill static">
                  <span className="fw-dot warn" />
                  <span className="src-note">未关联本地仓库（在站点设置关联后本地 AI 可直改代码）</span>
                </span>
              )}
              {cf?.to && (
                <button className="funnel-pill" onClick={() => openTraffic(undefined, "cf")}>
                  <b>Cloudflare</b>
                  <span className="mono">{fmtCompact(cf.current.requests)} 请求</span>
                  <span className="mono">缓存 {fmtPct(cf.current.cacheHitRate)}</span>
                  {(cf.current.rate4xx ?? 0) >= 0.05 && (
                    <span className="badge badge-warn">4xx {fmtPct(cf.current.rate4xx ?? 0)}</span>
                  )}
                  <span className="kpi-arrow">↗</span>
                </button>
              )}
              {(psi?.reports?.length ?? 0) > 0 && (() => {
                const top = psi!.reports[0];
                const lcp = top.cruxLcpMs > 0 ? top.cruxLcpMs : top.lcpMs;
                return (
                  <button className="funnel-pill" onClick={() => openTraffic(undefined, "psi")}>
                    <b>PageSpeed 移动</b>
                    <span className={`health-pill ${top.perfScore >= 90 ? "good" : top.perfScore >= 50 ? "warn" : "bad"}`}>{top.perfScore}</span>
                    {lcp > 0 && <span className="mono">LCP {(lcp / 1000).toFixed(2)}s</span>}
                    <span className="kpi-arrow">↗</span>
                  </button>
                );
              })()}
            </div>

            {actions.length > 0 && renderActionCards()}

            <div className="panel-bar" style={{ gridColumn: "span 12", marginBottom: 0 }}>
              <div className="seg" role="group" aria-label="概览详情切换">
                <button aria-pressed={detailTab === "search"} className={detailTab === "search" ? "on" : ""} onClick={() => setDetailTab("search")}>
                  搜索趋势与查询词 ({ov.queries.length})
                </button>
                <button aria-pressed={detailTab === "health"} className={detailTab === "health" ? "on" : ""} onClick={() => setDetailTab("health")}>
                  站点体检摘要
                </button>
              </div>
              <span className="grow" />
              <span className="src-note mono">{ov.from} 至 {ov.to}</span>
            </div>

            {detailTab === "health" ? (
              <HealthPanel site={site} wide onOpen={onOpenHealth} />
            ) : (
              <>
                <section className={"panel" + (stale ? " stale" : "")}>
                  <div className="chart-head">
                    <div>
                      <div className="chart-title">每日点击 · 本期与上期</div>
                      <div className="chart-sub">{ov.from} 至 {ov.to}，对比 {ov.prevFrom} 至 {ov.prevTo}</div>
                    </div>
                    <div className="legend">
                      <span><i className="lg" />本期 {fmtInt(ov.current.clicks)}</span>
                      <span><i className="lg lg-2" />上期 {fmtInt(ov.previous.clicks)}</span>
                    </div>
                  </div>
                  <ClicksChart cur={ov.daily} prev={ov.prevDaily} />
                </section>
                <section className={"panel" + (stale ? " stale" : "")}>
                  <h2>高价值查询词 <span className="mono">前 {ov.queries.length} 个</span></h2>
                  <QueriesTable rows={ov.queries} to={ov.to} siteId={site.id} host={site.host} onAddKeyword={addKeyword} />
                </section>
              </>
            )}
          </>
        )}
      </div>
    </>
  );
}
