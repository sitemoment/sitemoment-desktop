import { useQueryState } from "../query-state";
import { useEffect, useState } from "react";
import { api, errText, onEvent } from "../api";
import { BindGSC } from "../components/BindGSC";
import { BindSources } from "../components/BindSources";
import { ClicksChart } from "../components/ClicksChart";
import { HealthPanel } from "../components/HealthPanel";
import { KpiRow, TilesRow } from "../components/KpiRow";
import { QueriesTable } from "../components/QueriesTable";
import { fmtInt, syncStatusLabel } from "../format";
import { overviewKpis } from "../portfolio";
import type { Overview, Site, SyncProgress, SyncStatus, SearchSource } from "../types";

// While a backfill is running, refetching only on status changes leaves the
// page blank for minutes (status stays "running" the whole time). Refetch on
// progress events too, but throttled: a backfill can emit one per request.
const PROGRESS_REFRESH_INTERVAL_MS = 5000;

export function OverviewPage({ site, status, paused, onChanged, onOpenHealth, onOpenTraffic, onOpenSearch, onOpenProgress }: {
  site: Site; status?: SyncStatus; paused?: boolean; onChanged: () => void; onOpenHealth: () => void; onOpenTraffic: (days: number) => void; onOpenSearch: (source: SearchSource, days: number) => void; onOpenProgress: () => void;
}) {
  const [days, setDays] = useQueryState("overview.days", 28, true);
  const [ov, setOv] = useState<Overview | null>(null);
  const [err, setErr] = useState("");

  const [loading, setLoading] = useState(true);
  const [revision, setRevision] = useState(0);
  const running = status?.state === "running";
  useEffect(() => {
    let live = true;
    let request = 0;
    let lastFetch = 0;
    const load = () => {
      lastFetch = Date.now();
      const seq = ++request;
      setLoading(true);
      api.overview(site.id, days).then((o) => {
        if (live && seq === request) { setOv(o); setErr(""); }
      }, (e) => { if (live && seq === request) setErr(errText(e)); })
        .finally(() => { if (live && seq === request) setLoading(false); });
    };
    load();
    const off = running ? onEvent<SyncProgress>("sync:progress", (p) => {
      if (p.siteId === site.id && Date.now() - lastFetch >= PROGRESS_REFRESH_INTERVAL_MS) load();
    }) : () => {};
    return () => { live = false; off(); };
  }, [site.id, site.gscProperty, site.gaProperty, site.bingSite, site.mxdpBase, days, status?.at, running, revision]);
  const stale = ov && ov.days !== days;
  const openTraffic = () => onOpenTraffic(ov?.days ?? days);
  const openSearch = (source: SearchSource) => onOpenSearch(source, ov?.days ?? days);
  const feedback = <>
    {err && <p className="error kw-msg">{err} <button className="btn" onClick={() => setRevision((n) => n + 1)}>重试</button></p>}
    {stale && <p className="src-note kw-msg" role="status">{loading ? `正在读取 ${days} 天` : `${days} 天读取失败`}，暂显示 {ov.days} 天的数据。</p>}
    {loading && !ov && <p className="src-note kw-msg" role="status">正在读取概览…</p>}
  </>;

  const kpis = overviewKpis(site, ov);
  const tilesOnly = kpis === "tiles" && ov ? <TilesRow tiles={ov.tiles} onOpenTraffic={openTraffic} onOpenSearch={openSearch} /> : null;
  if (!site.gscProperty) {
    return (
      <BindGSC site={site} onBound={onChanged} lead={<>{feedback}<div className={stale ? "stale" : ""}>{tilesOnly}</div></>}>
        <BindSources site={site} paused={paused} onChanged={onChanged} />
      </BindGSC>
    );
  }
  return (
    <>
      <div className="toolbar">
        <span>Search Console <span className="mono">{site.gscProperty}</span></span>
        {status?.state === "done" && <span className="mono">{syncStatusLabel(status, !!paused, null)}</span>}
        {!!status?.remaining && <button className="btn" onClick={onOpenProgress}>查看进度</button>}
        {status?.state === "failed" && <span className="error">{status.error}</span>}
        <span className="grow" />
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
            <div className={"kw-msg" + (stale ? " stale" : "")}><KpiRow ov={ov} onOpenTraffic={openTraffic} onOpenSearch={openSearch} /></div>
            <section className={"panel p-chart" + (stale ? " stale" : "")}>
              <div className="chart-head">
                <div>
                  <div className="chart-title">每日点击 · 本期与上期</div>
                  <div className="chart-sub">GSC · 网页搜索 · {ov.from} 至 {ov.to}，对比 {ov.prevFrom} 至 {ov.prevTo}</div>
                </div>
                <div className="legend">
                  <span><i className="lg" />本期 {fmtInt(ov.current.clicks)}</span>
                  <span><i className="lg lg-2" />上期 {fmtInt(ov.previous.clicks)}</span>
                </div>
              </div>
              <ClicksChart cur={ov.daily} prev={ov.prevDaily} />
            </section>
            <HealthPanel site={site} onOpen={onOpenHealth} />
            <section className={"panel" + (stale ? " stale" : "")}>
              <h2>查询词 <span className="mono">前 {ov.queries.length} 个，按点击</span></h2>
              <QueriesTable rows={ov.queries} to={ov.to} />
            </section>
          </>
        )}
        <BindSources site={site} paused={paused} onChanged={onChanged} />
      </div>
    </>
  );
}
