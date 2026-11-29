import { useQueryState } from "../query-state";
import { useEffect, useState } from "react";
import { api, errText, onEvent } from "../api";
import { BindGSC } from "../components/BindGSC";
import { BindSources } from "../components/BindSources";
import { ClicksChart } from "../components/ClicksChart";
import { GscKpis } from "../components/KpiRow";
import { QueriesTable } from "../components/QueriesTable";
import { fmtInt, fmtPct } from "../format";
import { keepGoogleSearch, searchPoints, selectSearchSource } from "../search";
import { trafficDelta } from "../traffic";
import type { GoogleSearchSummary, PageStat, ProductWindow, SearchSource, Site, SyncProgress, SyncStatus } from "../types";
import { BingTrafficView } from "./BingTraffic";

type Props = { site: Site; status?: SyncStatus; paused?: boolean; onChanged: () => void };

export function SearchPage({ site, status, paused, onChanged, initialSource = "google", onSourceChange }: Props & {
  initialSource?: SearchSource; onSourceChange: (source: SearchSource) => void;
}) {
  const [preferred, setPreferred] = useState(initialSource);
  const [binding, setBinding] = useState<SearchSource | null>(null);
  const [days, setDays] = useQueryState("search.days", 28, true);
  const [err, setErr] = useState("");
  const source = binding ?? selectSearchSource(site, preferred);
  const bound = source === "google" ? Boolean(site.gscProperty) : source === "bing" && Boolean(site.bingSite);
  const running = status?.state === "running";
  return <>
    <div className="toolbar traffic-toolbar">
      <div className="seg" role="group" aria-label="搜索数据源">
        {(["google", "bing"] as const).map((src) => {
          const hasSource = src === "google" ? Boolean(site.gscProperty) : Boolean(site.bingSite);
          return <button key={src} aria-pressed={source === src} className={source === src ? "on" : ""} onClick={() => {
            setErr(""); setPreferred(src); setBinding(hasSource ? null : src); onSourceChange(src);
          }}>{src === "google" ? "Google" : "Bing"}{!hasSource && " · 未绑定"}</button>;
        })}
      </div>
      {bound && <span className="traffic-binding" title={source === "google" ? site.gscProperty : site.bingSite}>{source === "google" ? "GSC 资源" : "Bing 站点"} <span className="mono">{source === "google" ? site.gscProperty : site.bingSite}</span></span>}
      {status?.state === "failed" && <span className="error">{status.error}</span>}
      <span className="grow" />
      <div className="seg" role="group" aria-label="搜索时间范围">{[7, 28, 90].map((d) => <button key={d} aria-pressed={days === d} className={days === d ? "on" : ""} onClick={() => setDays(d)}>{d}d</button>)}</div>
      <button className="btn" disabled={!bound || running || paused} title={paused ? "同步已暂停，到 设置 → 同步 取消暂停" : undefined}
        onClick={() => { setErr(""); api.syncNow(site.id).catch((e) => setErr(errText(e))); }}>{paused ? "同步已暂停" : running ? "同步中…" : "立即同步"}</button>
    </div>
    {err && <div className="toolbar error" role="alert">{err}</div>}
    {!site.gscProperty && !site.bingSite ? <BindGSC site={site} onBound={onChanged}>
      <BindSources only="bing" site={site} paused={paused} onChanged={onChanged} />
    </BindGSC> : !bound ? source === "google" ? <BindGSC site={site} onBound={onChanged} />
      : <div className="content"><BindSources only="bing" site={site} paused={paused} onChanged={onChanged} /></div>
      : source === "google" ? <GoogleSearchView site={site} status={status} paused={paused} days={days} />
        : <BingTrafficView site={site} status={status} paused={paused} onChanged={onChanged} days={days} />}
  </>;
}

function GoogleSearchView({ site, status, paused, days }: Omit<Props, "onChanged"> & { days: number }) {
  const [summary, setSummary] = useState<GoogleSearchSummary | null>(null);
  const [metric, setMetric] = useQueryState<"clicks" | "impressions">("Search.metric", "clicks");
  const [err, setErr] = useState("");
  const [loading, setLoading] = useState(true);
  const running = status?.state === "running";
  useEffect(() => {
    let live = true;
    let request = 0;
    let lastFetch = 0;
    const load = () => {
      const seq = ++request;
      lastFetch = Date.now();
      setLoading(true);
      api.googleSearch(site.id, days)
        .then((s) => { if (live && seq === request) { setSummary(s); setErr(""); } })
        .catch((e) => { if (live && seq === request) { setErr(errText(e)); setSummary((s) => keepGoogleSearch(s, site, days)); } })
        .finally(() => { if (live && seq === request) setLoading(false); });
    };
    load();
    const off = running ? onEvent<SyncProgress>("sync:progress", (p) => {
      if (p.siteId === site.id && Date.now() - lastFetch >= 5000) load();
    }) : () => {};
    return () => { live = false; off(); };
  }, [site.id, site.gscProperty, days, status?.at, running]);

  const s = summary?.siteId === site.id && summary.property === site.gscProperty ? summary : null;
  const w = s?.window;
  const stale = s && w?.days !== days ? " stale" : "";
  const message = paused ? "同步已暂停，到 设置 → 同步 取消暂停。" : running ? "正在同步 Search Console 数据。第一次会回填 16 个月，大约需要几分钟。" : "";
  const label = metric === "clicks" ? "点击" : "展示";
  return <div className="content" aria-busy={loading}>
    {err && <p className="error kw-msg">{err}</p>}
    {message && <p className="src-note kw-msg" role="status">{message}</p>}
    {stale && <p className="src-note kw-msg">正在读取最近 {days} 天，下面暂显示 {w?.days} 天的数据。</p>}
    {!w?.to ? <div className="empty">{message || (loading ? "正在读取本机 Search Console 数据…" : err ? "未能读取 Search Console 数据，请稍后重试。" : "还没有 Search Console 数据，点「立即同步」。")}</div> : s && <>
      <div className={"kpis" + stale}><GscKpis {...s} /></div>
      <section className={"panel" + stale}>
        <div className="chart-head traffic-chart-head">
          <div><div className="chart-title">每日{label} · 本期与上期</div><div className="chart-sub">GSC · 网页搜索 · {w.from} 至 {w.to}，对比 {w.prevFrom} 至 {w.prevTo}</div></div>
          <div className="seg" role="group" aria-label="Google 图表指标">{(["clicks", "impressions"] as const).map((m) => <button key={m} aria-pressed={metric === m} className={metric === m ? "on" : ""} onClick={() => setMetric(m)}>{m === "clicks" ? "点击" : "展示"}</button>)}</div>
          <div className="legend"><span><i className="lg" />本期 {fmtInt(s.current[metric])}</span><span><i className="lg lg-2" />上期 {fmtInt(s.previous[metric])}</span></div>
        </div>
        <ClicksChart key={`${metric}-${w.days}`} cur={searchPoints(s.daily, metric)} prev={searchPoints(s.prevDaily, metric)} label={`Google 每日${label}`} />
      </section>
      <section className={"panel" + stale}>
        <h2>查询词 <span className="mono">前 50 个，按点击</span></h2>
        <div className="table-wrap"><QueriesTable rows={s.queries} to={s.newestDay} /></div>
      </section>
      <GooglePagesTable rows={s.pages} window={w} stale={stale} />
      <p className="src-note kw-msg">来自 Google Search Console（网页搜索），截至 {s.newestDay}，保存在本机。</p>
    </>}
  </div>;
}

function GooglePagesTable({ rows, window: w, stale }: { rows: PageStat[]; window: ProductWindow; stale: string }) {
  return <section className={"panel" + stale}>
    <h2>页面 <span className="mono">前 50 个，按点击</span></h2>
    <div className="table-wrap"><table className="qtable">
      <thead><tr><th>页面</th><th className="num">点击</th><th className="num">展示</th><th className="num">CTR</th><th className="num">平均排名</th><th className="num">点击较上期变化</th></tr></thead>
      <tbody>{rows.map((r) => {
        const d = trafficDelta(r.clicks, r.prevClicks);
        return <tr key={r.page}>
          <td className="mono url-cell" title={r.page}>{r.page}</td><td className="num">{fmtInt(r.clicks)}</td><td className="num">{fmtInt(r.impressions)}</td><td className="num">{fmtPct(r.ctr)}</td><td className="num">{r.impressions ? r.position.toFixed(1) : "—"}</td>
          <td className="num" title={`上期 ${w.prevFrom} 至 ${w.prevTo}：${fmtInt(r.prevClicks)} 点击`}>{d ? <span className={"chg " + (d.up ? "up" : "down")}>{d.text}</span> : "—"}</td>
        </tr>;
      })}{rows.length === 0 && <tr><td colSpan={6} className="src-note">这段时间没有页面数据，可能仍在同步。</td></tr>}</tbody>
    </table></div>
    <p className="src-note">平均排名按展示加权；点击变化与 {w.prevFrom} 至 {w.prevTo} 比较。查询词、页面与每日汇总分别提供，合计可能不同。</p>
  </section>;
}
