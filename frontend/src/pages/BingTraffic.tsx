import { useQueryState } from "../query-state";
import { useEffect, useState } from "react";
import { api, errText, onEvent } from "../api";
import { BindSources } from "../components/BindSources";
import { ClicksChart } from "../components/ClicksChart";
import { Kpi } from "../components/KpiRow";
import { searchPoints } from "../search";
import { fmtCompact, fmtInt, fmtPct } from "../format";
import { keepBingTraffic, trafficDelta } from "../traffic";
import type { BingTrafficRow, BingTrafficSummary, BingTrafficTotals, ProductWindow, Site, SyncProgress, SyncStatus } from "../types";

const metrics: [keyof BingTrafficTotals, string][] = [["clicks", "点击"], ["impressions", "展示"], ["ctr", "CTR"]];

export function BingTrafficView({ site, status, paused, onChanged, days }: {
  site: Site; status?: SyncStatus; paused?: boolean; onChanged: () => void; days: number;
}) {
  const [summary, setSummary] = useState<BingTrafficSummary | null>(null);
  const [metric, setMetric] = useQueryState<"clicks" | "impressions">("BingTraffic.metric", "clicks");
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
      api.bingTraffic(site.id, days)
        .then((s) => { if (live && seq === request) { setSummary(s); setErr(""); } })
        .catch((e) => {
          if (live && seq === request) { setErr(errText(e)); setSummary((s) => keepBingTraffic(s, site, days)); }
        })
        .finally(() => { if (live && seq === request) setLoading(false); });
    };
    load();
    const off = running ? onEvent<SyncProgress>("sync:progress", (p) => {
      if (p.siteId === site.id && Date.now() - lastFetch >= 5000) load();
    }) : () => {};
    return () => { live = false; off(); };
  }, [site.id, site.bingSite, days, status?.at, running]);

  // A rebind must never display figures from the old Bing site.
  const s = summary?.siteId === site.id && summary.bingSite === site.bingSite ? summary : null;
  const w = s?.window;
  const stale = s && w?.days !== days ? " stale" : "";
  const message = paused ? "同步已暂停，到 设置 → 同步 取消暂停" : running ? "正在同步 Bing Webmaster 数据…" : "";
  const metricLabel = metric === "clicks" ? "点击" : "展示";
  return <div className="content" aria-busy={loading}>
    {err && <p className="error kw-msg">{err}</p>}
    {message && <p className="src-note kw-msg" role="status">{message}</p>}
    {stale && <p className="src-note kw-msg">{loading ? `正在读取最近 ${days} 天，下面暂显示 ${w?.days} 天的数据。` : `下面显示最近 ${w?.days} 天的数据。`}</p>}
    {!w?.to ? <div className="empty">{message || (loading ? "正在读取本机 Bing 数据…" : err ? "未能读取 Bing 数据，请稍后重试。" : "还没有 Bing 每日流量数据，点「立即同步」，或检查 设置 → 同步 里的 Bing 状态。")}</div> : s && <>
      <div className={"kpis" + stale}>
        {metrics.map(([key, label]) => {
          const cur = s.current[key], prev = s.previous[key];
          const rate = key === "ctr";
          return <Kpi key={key} label={label} src="Bing" value={rate ? fmtPct(cur) : fmtCompact(cur)}
            delta={rate ? { text: `${Math.abs((cur - prev) * 100).toFixed(2)} pt`, up: cur >= prev } : trafficDelta(cur, prev)}
            spark={rate ? undefined : s.daily.map((d) => d[key])}
            title={`${w.from} 至 ${w.to}；上期 ${w.prevFrom} 至 ${w.prevTo}：${rate ? fmtPct(prev) : fmtInt(prev)}`} />;
        })}
      </div>
      <section className={"panel" + stale}>
        <div className="chart-head traffic-chart-head">
          <div><div className="chart-title">每日{metricLabel} · 本期与上期</div><div className="chart-sub">Bing · {w.from} 至 {w.to}，对比 {w.prevFrom} 至 {w.prevTo}</div></div>
          <div className="seg" role="group" aria-label="Bing 图表指标">{(["clicks", "impressions"] as const).map((m) => <button key={m} aria-pressed={metric === m} className={metric === m ? "on" : ""} onClick={() => setMetric(m)}>{m === "clicks" ? "点击" : "展示"}</button>)}</div>
          <div className="legend"><span><i className="lg" />本期 {fmtInt(s.current[metric])}</span><span><i className="lg lg-2" />上期 {fmtInt(s.previous[metric])}</span></div>
        </div>
        <ClicksChart key={`${metric}-${w.days}`} cur={searchPoints(s.daily, metric)} prev={searchPoints(s.prevDaily, metric)} label={`Bing 每日${metricLabel}`} />
        <p className="src-note">CTR = 点击 ÷ 展示。两期缺失的日期均补 0；历史覆盖不足时，上期可能不完整。</p>
      </section>
      <BingTrafficTable rows={s.queries} pages={false} window={w} stale={stale} />
      <BingTrafficTable rows={s.pages} pages window={w} stale={stale} />
      <p className="src-note kw-msg">来自 Bing Webmaster，截至 {s.newestDay}，查询词和页面按周汇总，Bing 只提供最近几个月。{s.earliestDay && `本机最早记录：${s.earliestDay}（每日日期或周起始日，不代表完整覆盖）。`}</p>
    </>}
    <BindSources only="bing" site={site} paused={paused} onChanged={onChanged} />
  </div>;
}

function BingTrafficTable({ rows, pages, window: w, stale }: {
  rows: BingTrafficRow[]; pages: boolean; window: ProductWindow; stale: string;
}) {
  return <section className={"panel" + stale}>
    <h2>{pages ? "页面" : "查询词"}<span className="mono">{w.from} 至 {w.to} · 前 50 个，按展示</span></h2>
    <div className="table-wrap"><table className="qtable">
      <thead><tr><th>{pages ? "页面" : "查询词"}</th><th className="num">展示</th><th className="num">点击</th><th className="num">CTR</th><th className="num">平均排名</th><th className="num">展示较上期变化</th></tr></thead>
      <tbody>{rows.map((r) => {
        const d = trafficDelta(r.impressions, r.prevImpressions);
        return <tr key={r.key}>
          <td className={pages ? "mono url-cell" : "url-cell"} title={r.key}>{r.key || "（未设置）"}</td>
          <td className="num">{fmtInt(r.impressions)}</td><td className="num">{fmtInt(r.clicks)}</td><td className="num">{fmtPct(r.ctr)}</td><td className="num">{r.impressions > 0 ? r.position.toFixed(1) : "—"}</td>
          <td className="num" title={`上期 ${w.prevFrom} 至 ${w.prevTo}：${fmtInt(r.prevImpressions)} 展示`}>{d ? <span className={"chg " + (d.up ? "up" : "down")}>{d.text}</span> : "—"}</td>
        </tr>;
      })}{rows.length === 0 && <tr><td colSpan={6} className="src-note">这段时间还没有{pages ? "页面" : "查询词"}周数据，可能仍在同步；每日流量与周数据分别提供。</td></tr>}</tbody>
    </table></div>
    <p className="src-note">Bing 的查询词和页面按周汇总：本期纳入周起始日在 [本期起始日 − 6 天, 本期结束日] 内的整周，更早的周算上期（对应 {w.prevFrom} 至 {w.prevTo}）；每周只算一次，不按天拆分，所以周表合计可能与每日 KPI 不同。平均排名按展示加权；上期有数据、本期为零的项目也保留，合计最多 50 个。</p>
  </section>;
}
