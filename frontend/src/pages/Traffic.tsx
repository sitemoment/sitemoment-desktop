import { useQueryState } from "../query-state";
import { useEffect, useState } from "react";
import { api, errText, onEvent } from "../api";
import { BindSources } from "../components/BindSources";
import { ClicksChart } from "../components/ClicksChart";
import { Kpi } from "../components/KpiRow";
import { fmtCompact, fmtInt, fmtPct } from "../format";
import { keepTraffic, trafficDelta, trafficPoints } from "../traffic";
import type { Site, SyncProgress, SyncStatus, TrafficRow, TrafficSummary, TrafficTotals } from "../types";

const metrics: [keyof TrafficTotals, string][] = [
  ["sessions", "会话"], ["users", "用户（按天累加）"], ["engagedSessions", "互动会话"], ["engagementRate", "互动率"], ["keyEvents", "关键事件"],
];

type TrafficProps = {
  site: Site; status?: SyncStatus; paused?: boolean; onChanged: () => void;
};

export function TrafficPage({ site, status, paused, onChanged }: TrafficProps) {
  const [days, setDays] = useQueryState("traffic.days", 28, true);
  const [syncError, setSyncError] = useState("");
  const running = status?.state === "running";
  if (!site.gaProperty) {
    return <div className="content">
      <div className="empty">这个站点还没有绑定 GA4。<br />绑定 GA4 媒体资源，即可查看站内流量。</div>
      <BindSources only="ga" site={site} paused={paused} onChanged={onChanged} />
    </div>;
  }
  return <>
    <div className="toolbar traffic-toolbar">
      <span className="traffic-binding" title={site.gaProperty}>GA4 媒体资源 <span className="mono">{site.gaProperty}</span></span>
      {status?.state === "failed" && <span className="error">{status.error}</span>}
      <span className="grow" />
      <div className="seg" role="group" aria-label="流量时间范围">{[7, 28, 90].map((d) => <button key={d} aria-pressed={days === d} className={days === d ? "on" : ""} onClick={() => { setDays(d); setSyncError(""); }}>{d}d</button>)}</div>
      <button className="btn" disabled={running || paused} title={paused ? "同步已暂停，到 设置 → 同步 取消暂停" : undefined}
        onClick={() => { setSyncError(""); api.syncNow(site.id).catch((e) => setSyncError(errText(e))); }}>{paused ? "同步已暂停" : running ? "同步中…" : "立即同步"}</button>
    </div>
    {syncError && <div className="toolbar error" role="alert">{syncError}</div>}
    <GA4TrafficView site={site} status={status} paused={paused} onChanged={onChanged} days={days} />
  </>;
}

function GA4TrafficView({ site, status, paused, onChanged, days }: TrafficProps & { days: number }) {
  const [summary, setSummary] = useState<TrafficSummary | null>(null);
  const [err, setErr] = useState("");
  const [loading, setLoading] = useState(true);
  const running = status?.state === "running";

  useEffect(() => {
    if (!site.gaProperty) return;
    let live = true;
    let request = 0;
    let lastFetch = 0;
    const load = () => {
      const seq = ++request;
      lastFetch = Date.now();
      setLoading(true);
      api.trafficSummary(site.id, days)
        .then((s) => { if (live && seq === request) { setSummary(s); setErr(""); } })
        .catch((e) => {
          if (live && seq === request) { setErr(errText(e)); setSummary((s) => keepTraffic(s, site, days)); }
        })
        .finally(() => { if (live && seq === request) setLoading(false); });
    };
    load();
    // Backfill can take minutes without a status change. Refresh on progress,
    // throttled just as on the overview, including when the first days arrive.
    const off = running ? onEvent<SyncProgress>("sync:progress", (p) => {
      if (p.siteId === site.id && Date.now() - lastFetch >= 5000) load();
    }) : () => {};
    return () => { live = false; off(); };
  }, [site.id, site.gaProperty, days, status?.at, running]);

  // A new binding must never display the old property's figures.
  const s = summary?.siteId === site.id && summary.property === site.gaProperty ? summary : null;
  const w = s?.window;
  const stale = s && w?.days !== days ? " stale" : "";
  const message = paused ? "同步已暂停，到 设置 → 同步 取消暂停" : running ? "正在回填 GA4，最近 28 天先到" : "";
  return (
    <div className="content" aria-busy={loading}>
      {err && <p className="error kw-msg">{err}</p>}
      {message && <p className="src-note kw-msg" role="status">{message}</p>}
      {stale && <p className="src-note kw-msg">{loading ? `正在读取最近 ${days} 天，下面暂显示 ${w?.days} 天的数据。` : `下面显示最近 ${w?.days} 天的数据。`}</p>}
      {!w?.to ? <div className="empty">{message || (loading ? "正在读取本机 GA4 数据…" : err ? "未能读取 GA4 数据，请稍后重试。" : "还没有 GA4 数据，点「立即同步」，或检查 设置 → 同步 里的 GA4 状态。")}</div> : s && <>
        <div className={"kpis" + stale}>
          {metrics.map(([key, label]) => {
            const cur = s.current[key], prev = s.previous[key];
            const rate = key === "engagementRate";
            const value = rate ? fmtPct(cur) : fmtCompact(cur);
            const delta = rate ? { text: `${Math.abs((cur - prev) * 100).toFixed(2)} pt`, up: cur >= prev } : trafficDelta(cur, prev);
            return <Kpi key={key} label={label} src="GA4" value={value} delta={delta}
              spark={key === "sessions" ? s.daily.map((d) => d.value) : undefined}
              title={`${w.from} 至 ${w.to}；上期 ${w.prevFrom} 至 ${w.prevTo}：${rate ? fmtPct(prev) : fmtInt(prev)}`} />;
          })}
        </div>
        <section className={"panel" + stale}>
          <div className="chart-head">
            <div><div className="chart-title">每日会话 · 本期与上期</div><div className="chart-sub">GA4 · {w.from} 至 {w.to}，对比 {w.prevFrom} 至 {w.prevTo}</div></div>
            <div className="legend"><span><i className="lg" />本期 {fmtInt(s.current.sessions)}</span><span><i className="lg lg-2" />上期 {fmtInt(s.previous.sessions)}</span></div>
          </div>
          <ClicksChart cur={trafficPoints(s.daily)} prev={trafficPoints(s.prevDaily)} label="每日会话" />
          <p className="src-note">用户按天累加，并非期间去重人数；互动率 = 互动会话 ÷ 会话。两期缺失的日期均补 0。</p>
        </section>
        <TrafficTable rows={s.landing} channels={false} newestDay={s.newestDay} stale={stale} from={w.from} to={w.to} />
        <TrafficTable rows={s.channels} channels newestDay={s.newestDay} stale={stale} from={w.from} to={w.to} />
      </>}
      <BindSources only="ga" site={site} paused={paused} onChanged={onChanged} />
    </div>
  );
}

function TrafficTable({ rows, channels, newestDay, stale, from, to }: {
  rows: TrafficRow[]; channels: boolean; newestDay: string; stale: string; from: string; to: string;
}) {
  return <section className={"panel" + stale}>
    <h2>{channels ? "渠道" : "着陆页"}<span className="mono">{from} 至 {to} · {channels ? "全部渠道" : "前 50 个"}，按会话</span></h2>
    <div className="table-wrap"><table className="qtable">
      <thead><tr><th>{channels ? "默认渠道组" : "着陆页"}</th><th className="num">会话</th><th className="num">用户（按天累加）</th><th className="num">互动率</th><th className="num">关键事件</th><th className="num">会话较上期</th>{channels && <th className="num">占比</th>}</tr></thead>
      <tbody>{rows.map((r) => {
        const d = trafficDelta(r.sessions, r.prevSessions);
        return <tr key={r.key}>
          <td className="mono url-cell" title={r.key}>{r.key || "（未设置）"}</td>
          <td className="num">{fmtInt(r.sessions)}</td><td className="num">{fmtInt(r.users)}</td><td className="num">{fmtPct(r.engagementRate)}</td><td className="num">{fmtInt(r.keyEvents)}</td>
          <td className="num" title={`上期 ${fmtInt(r.prevSessions)} 会话`}>{d ? <span className={"chg " + (d.up ? "up" : "down")}>{d.text}</span> : "—"}</td>
          {channels && <td className="num">{fmtPct(r.share)}</td>}
        </tr>;
      })}{rows.length === 0 && <tr><td colSpan={channels ? 7 : 6} className="src-note">这段时间还没有{channels ? "渠道" : "着陆页"}数据。维度数据可能仍在回填，可在 设置 → 同步 查看进度。</td></tr>}</tbody>
    </table></div>
    <p className="src-note">Google Analytics 4，截至 {newestDay}，保存在本机。{channels && "占比按本期总会话计算。"}上期有数据、本期为零的项目也保留。</p>
  </section>;
}
