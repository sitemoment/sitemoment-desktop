import { useQueryState } from "../query-state";
import { useEffect, useMemo, useState } from "react";
import { askAgent } from "../agent/ask";
import { api, errText, onEvent } from "../api";
import { BindingRequired } from "../navigation";
import { ClicksChart, type ChartUnit } from "../components/ClicksChart";
import { CloudflarePanel, PageSpeedPanel } from "../components/EdgePanels";
import { Kpi } from "../components/KpiRow";
import { UrlInspectorDrawer } from "../components/UrlInspectorDrawer";
import { fmtCompact, fmtDuration, fmtInt, fmtPct, type Delta } from "../format";
import { keepTraffic, trafficDelta, trafficPoints } from "../traffic";
import type { DayValue, Site, SyncProgress, SyncStatus, TrafficRow, TrafficSummary } from "../types";

type ChartMetric = "sessions" | "dwell" | "rate" | "views";
type TrafficSubTab = "all" | "ga" | "psi" | "cf";

type TrafficProps = {
  site: Site; status?: SyncStatus; paused?: boolean;
};

export function TrafficPage({ site, status, paused }: TrafficProps) {
  const [days, setDays] = useQueryState("traffic.days", 28, true);
  const [subTab, setSubTab] = useQueryState<TrafficSubTab>("traffic.tab", "all");
  const [syncError, setSyncError] = useState("");
  const running = status?.state === "running";
  if (!site.gaProperty && subTab === "ga") {
    return <div className="content">
      <div className="empty">这个站点还没有绑定 GA4。<br />绑定 GA4 媒体资源，即可查看站内流量、停留时长与跳出率。</div>
      <BindingRequired source="ga" />
    </div>;
  }
  if (!site.gaProperty && !site.cfZoneId && subTab === "all") {
    return <div className="content">
      <div className="empty">这个站点还没有绑定 GA4。<br />绑定 GA4 媒体资源，即可查看站内流量、停留时长与跳出率。</div>
      <BindingRequired source="ga" />
      <PageSpeedPanel site={site} />
      <CloudflarePanel site={site} days={days} />
    </div>;
  }
  return <>
    <div className="toolbar traffic-toolbar">
      <div className="seg" role="group" aria-label="流量与性能视图">
        {([
          ["all", "全部"],
          ["ga", "GA4 留存"],
          ["psi", "性能测速"],
          ["cf", "Cloudflare 边缘"],
        ] as const).map(([k, lbl]) => (
          <button key={k} aria-pressed={subTab === k} className={subTab === k ? "on" : ""} onClick={() => setSubTab(k)}>{lbl}</button>
        ))}
      </div>
      {site.gaProperty && <span className="traffic-binding" title={site.gaProperty}><span className="mono">{site.gaProperty}</span></span>}
      {status?.state === "failed" && <span className="error">{status.error}</span>}
      <span className="grow" />
      <button className="btn" onClick={() => askAgent({
        siteId: site.id,
        prompt: `先调用 site_full_brief（${days} 天），结合 GA4 停留时长/跳出率、PageSpeed 移动端性能与 Cloudflare 边缘缓存/4xx，为 ${site.host} 给出最优先的留存与提速方案。`,
        autoSend: true,
      })}>留存与性能诊断 ◨</button>
      <div className="seg" role="group" aria-label="流量时间范围">{[7, 28, 90].map((d) => <button key={d} aria-pressed={days === d} className={days === d ? "on" : ""} onClick={() => { setDays(d); setSyncError(""); }}>{d}d</button>)}</div>
      {site.gaProperty && (
        <button className="btn" disabled={running || paused} title={paused ? "同步已暂停，到 设置 → 同步 取消暂停" : undefined}
          onClick={() => { setSyncError(""); api.syncNow(site.id).catch((e) => setSyncError(errText(e))); }}>{paused ? "同步已暂停" : running ? "同步中…" : "立即同步"}</button>
      )}
    </div>
    {syncError && <div className="toolbar error" role="alert">{syncError}</div>}
    {subTab === "psi" ? (
      <div className="content"><PageSpeedPanel site={site} /></div>
    ) : subTab === "cf" ? (
      <div className="content"><CloudflarePanel site={site} days={days} /></div>
    ) : (
      <GA4TrafficView site={site} status={status} paused={paused} days={days} showEdge={subTab === "all"} />
    )}
  </>;
}

function ptDelta(cur: number, prev: number, lowerBetter = false): Delta {
  if (!prev && !cur) return null;
  const pt = (cur - prev) * 100;
  const up = pt >= 0;
  return { text: `${Math.abs(pt).toFixed(2)} pt`, up, good: lowerBetter ? !up || cur === prev : up };
}

function dwellLevel(sec: number): { label: string; cls: string; tip: string } {
  if (sec < 20) return { label: "偏短", cls: "badge-bad", tip: "用户大多停留不足 20 秒就离开，建议优先排查首屏加载速度、标题与内容匹配度。" };
  if (sec < 60) return { label: "一般", cls: "badge-warn", tip: "用户有初步浏览但深度不够，可补充首屏交互、目录导航或相关推荐拉长停留。" };
  return { label: "良好", cls: "badge-good", tip: "用户在前台停留较充分，可结合下方着陆页表找出少数低停留短板页继续提效。" };
}

function fmtDurationCN(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return "0 秒";
  const s = Math.round(sec);
  if (s < 60) return `${s} 秒`;
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return rem > 0 ? `${m} 分 ${rem} 秒` : `${m} 分钟`;
}

function GA4TrafficView({ site, status, paused, days, showEdge = true }: TrafficProps & { days: number; showEdge?: boolean }) {
  const [summary, setSummary] = useState<TrafficSummary | null>(null);
  const [chartMetric, setChartMetric] = useQueryState<ChartMetric>("traffic.metric", "sessions");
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
    const off = running ? onEvent<SyncProgress>("sync:progress", (p) => {
      if (p.siteId === site.id && Date.now() - lastFetch >= 5000) load();
    }) : () => {};
    return () => { live = false; off(); };
  }, [site.id, site.gaProperty, days, status?.at, running]);

  const s = summary?.siteId === site.id && summary.property === site.gaProperty ? summary : null;
  const w = s?.window;
  const stale = s && w?.days !== days ? " stale" : "";
  const message = paused ? "同步已暂停，到 设置 → 同步 取消暂停" : running ? "正在回填 GA4，最近 28 天先到" : "";

  const cur = s?.current;
  const prev = s?.previous;
  const curDwell = cur?.avgEngagementSeconds ?? 0;
  const prevDwell = prev?.avgEngagementSeconds ?? 0;
  const curBounce = cur?.bounceRate ?? (cur?.sessions ? 1 - cur.engagementRate : 0);
  const prevBounce = prev?.bounceRate ?? (prev?.sessions ? 1 - prev.engagementRate : 0);
  const curViewsPerSession = cur?.viewsPerSession ?? 0;
  const prevViewsPerSession = prev?.viewsPerSession ?? 0;

  const chartMeta: Record<ChartMetric, { label: string; unit: ChartUnit; curSeries: DayValue[]; prevSeries: DayValue[]; curLegend: string; prevLegend: string }> = {
    sessions: {
      label: "每日会话",
      unit: "count",
      curSeries: s?.daily ?? [],
      prevSeries: s?.prevDaily ?? [],
      curLegend: fmtInt(cur?.sessions ?? 0),
      prevLegend: fmtInt(prev?.sessions ?? 0),
    },
    dwell: {
      label: "每日平均停留时长",
      unit: "sec",
      curSeries: s?.engagementDaily ?? [],
      prevSeries: s?.prevEngagementDaily ?? [],
      curLegend: curDwell > 0 ? fmtDuration(curDwell) : "—",
      prevLegend: prevDwell > 0 ? fmtDuration(prevDwell) : "—",
    },
    rate: {
      label: "每日互动率",
      unit: "pct",
      curSeries: s?.rateDaily ?? [],
      prevSeries: s?.prevRateDaily ?? [],
      curLegend: fmtPct(cur?.engagementRate ?? 0),
      prevLegend: fmtPct(prev?.engagementRate ?? 0),
    },
    views: {
      label: "每日浏览页数",
      unit: "count",
      curSeries: s?.viewsDaily ?? [],
      prevSeries: s?.prevViewsDaily ?? [],
      curLegend: fmtInt(cur?.pageViews ?? 0),
      prevLegend: fmtInt(prev?.pageViews ?? 0),
    },
  };
  const cm = chartMeta[chartMetric] ?? chartMeta.sessions;

  return (
    <div className="content" aria-busy={loading}>
      {err && <p className="error kw-msg">{err}</p>}
      {message && <p className="src-note kw-msg" role="status">{message}</p>}
      {stale && <p className="src-note kw-msg">{loading ? `正在读取最近 ${days} 天，下面暂显示 ${w?.days} 天的数据。` : `下面显示最近 ${w?.days} 天的数据。`}</p>}
      {!w?.to ? <div className="empty">{message || (loading ? "正在读取本机 GA4 数据…" : err ? "未能读取 GA4 数据，请稍后重试。" : "还没有 GA4 数据，点「立即同步」，或检查 设置 → 同步 里的 GA4 状态。")}</div> : s && cur && prev && <>
        <div className={"kpis" + stale}>
          <Kpi label="会话" src="GA4" value={fmtCompact(cur.sessions)} delta={trafficDelta(cur.sessions, prev.sessions)}
            spark={s.daily.map((d) => d.value)} active={chartMetric === "sessions"}
            onOpen={() => setChartMetric("sessions")}
            title={`上期：${fmtInt(prev.sessions)} 会话 · 点击切换为每日会话趋势`} />
          <Kpi label="平均停留时长" src="GA4" value={curDwell > 0 ? fmtDuration(curDwell) : "—"}
            sub={curDwell > 0 ? `约 ${fmtDurationCN(curDwell)} / 次访问` : "单次访问前台停留"}
            delta={curDwell > 0 && prevDwell > 0 ? trafficDelta(curDwell, prevDwell) : null}
            spark={(s.engagementDaily ?? []).map((d) => d.value)} active={chartMetric === "dwell"}
            onOpen={() => setChartMetric("dwell")}
            title={`前台互动总时长 ÷ 会话；上期：${prevDwell > 0 ? fmtDuration(prevDwell) : "—"} · 点击切换为每日停留趋势`} />
          <Kpi label="互动率" src="GA4" value={fmtPct(cur.engagementRate)}
            delta={ptDelta(cur.engagementRate, prev.engagementRate, false)}
            spark={(s.rateDaily ?? []).map((d) => d.value)} active={chartMetric === "rate"}
            onOpen={() => setChartMetric("rate")}
            title={`互动会话 ÷ 会话；上期：${fmtPct(prev.engagementRate)} · 点击切换为每日互动率趋势`} />
          <Kpi label="跳出率" src="GA4" value={cur.sessions ? fmtPct(curBounce) : "—"}
            delta={cur.sessions && prev.sessions ? ptDelta(curBounce, prevBounce, true) : null}
            active={chartMetric === "rate"} onOpen={() => setChartMetric("rate")}
            title={`1 − 互动率（下降为绿色正向）；上期：${prev.sessions ? fmtPct(prevBounce) : "—"} · 点击查看互动率趋势`} />
          <Kpi label="人均浏览页数" src="GA4" value={curViewsPerSession > 0 ? curViewsPerSession.toFixed(2) : "—"}
            delta={curViewsPerSession > 0 && prevViewsPerSession > 0 ? trafficDelta(curViewsPerSession, prevViewsPerSession) : null}
            spark={(s.viewsDaily ?? []).map((d) => d.value)} active={chartMetric === "views"}
            onOpen={() => setChartMetric("views")}
            title={`总页面浏览 ${fmtInt(cur.pageViews ?? 0)}；上期人均：${prevViewsPerSession > 0 ? prevViewsPerSession.toFixed(2) : "—"} · 点击切换为每日浏览页数趋势`} />
          <Kpi label="关键事件" src="GA4" value={fmtCompact(cur.keyEvents)}
            delta={trafficDelta(cur.keyEvents, prev.keyEvents)}
            title={`上期：${fmtInt(prev.keyEvents)} 关键事件`} />
        </div>
        {curDwell > 0 && (() => {
          const lv = dwellLevel(curDwell);
          return (
            <div className="dwell-guide">
              <b>停留时长解读</b>
              <span className={`badge ${lv.cls}`}>{lv.label}</span>
              <span>
                平均每次访问在前台有效停留 <b>{fmtDurationCN(curDwell)}</b>（GA4 仅统计用户在前台浏览与互动的时间，切走标签页不计入；参考：&lt;20秒偏短、20–60秒一般、≥1分钟良好）。{lv.tip}
              </span>
            </div>
          );
        })()}
        <section className={"panel" + stale}>
          <div className="chart-head traffic-chart-head">
            <div><div className="chart-title">{cm.label} · 本期与上期</div><div className="chart-sub">GA4 · {w.from} 至 {w.to}，对比 {w.prevFrom} 至 {w.prevTo}</div></div>
            <div className="seg" role="group" aria-label="GA4 图表指标">
              {([
                ["sessions", "会话"],
                ["dwell", "停留时长"],
                ["rate", "互动率"],
                ["views", "浏览页数"],
              ] as const).map(([m, lbl]) => (
                <button key={m} aria-pressed={chartMetric === m} className={chartMetric === m ? "on" : ""} onClick={() => setChartMetric(m)}>{lbl}</button>
              ))}
            </div>
            <div className="legend"><span><i className="lg" />本期 {cm.curLegend}</span><span><i className="lg lg-2" />上期 {cm.prevLegend}</span></div>
          </div>
          <ClicksChart key={`${chartMetric}-${w.days}`} cur={trafficPoints(cm.curSeries)} prev={trafficPoints(cm.prevSeries)} label={cm.label} unit={cm.unit} />
          <p className="src-note">平均停留时长 = 前台互动总时长 ÷ 会话；互动率 = 互动会话 ÷ 会话；跳出率 = 1 − 互动率。两期缺失的日期均补 0。</p>
        </section>
        <TrafficTable site={site} rows={s.landing} channels={false} newestDay={s.newestDay} stale={stale} from={w.from} to={w.to} days={w.days} />
        <TrafficTable site={site} rows={s.channels} channels newestDay={s.newestDay} stale={stale} from={w.from} to={w.to} days={w.days} />
      </>}
      {showEdge && <PageSpeedPanel site={site} />}
      {showEdge && <CloudflarePanel site={site} days={days} />}
    </div>
  );
}

type RowSortKey = "sessions" | "dwell" | "engagementRate" | "bounceRate" | "viewsPerSession" | "keyEvents";

function TrafficTable({ site, rows, channels, newestDay, stale, from, to, days }: {
  site: Site; rows: TrafficRow[]; channels: boolean; newestDay: string; stale: string; from: string; to: string; days: number;
}) {
  const [view, setView] = useState<"all" | "low_dwell" | "converting">("all");
  const [q, setQ] = useState("");
  const [inspecting, setInspecting] = useState<string | null>(null);
  const [sort, setSort] = useState<{ key: RowSortKey; desc: boolean }>({ key: "sessions", desc: true });

  const filtered = useMemo(() => {
    const needle = q.trim().toLowerCase();
    return rows.filter((r) => {
      if (needle && !(r.key || "").toLowerCase().includes(needle)) return false;
      const bounce = r.bounceRate ?? (r.sessions ? 1 - r.engagementRate : 0);
      const dwell = r.avgEngagementSeconds ?? 0;
      if (!channels && view === "low_dwell") return r.sessions >= 5 && ((dwell > 0 && dwell < 25) || bounce >= 0.60);
      if (view === "converting") return r.keyEvents > 0;
      return true;
    }).sort((a, b) => {
      const val = (r: TrafficRow) => {
        switch (sort.key) {
          case "dwell": return r.avgEngagementSeconds ?? 0;
          case "bounceRate": return r.bounceRate ?? (r.sessions ? 1 - r.engagementRate : 0);
          case "viewsPerSession": return r.viewsPerSession ?? 0;
          default: return r[sort.key];
        }
      };
      const diff = val(a) - val(b);
      if (diff === 0) return a.key.localeCompare(b.key);
      return sort.desc ? -diff : diff;
    });
  }, [rows, channels, view, q, sort]);

  const flip = (key: RowSortKey) => setSort((s) => s.key === key ? { key, desc: !s.desc } : { key, desc: true });
  const mark = (key: RowSortKey) => sort.key === key ? <span className="sort-mark">{sort.desc ? "↓" : "↑"}</span> : null;

  return <section className={"panel" + stale}>
    <h2>{channels ? "渠道" : "着陆页"}<span className="mono">{from} 至 {to} · {channels ? "全部渠道" : `前 ${rows.length} 个`}</span></h2>
    {rows.length > 0 && (
      <div className="panel-bar">
        <div className="seg" role="group" aria-label={channels ? "渠道筛选" : "着陆页筛选"}>
          <button className={view === "all" ? "on" : ""} onClick={() => setView("all")}>全部 ({rows.length})</button>
          {!channels && <button className={view === "low_dwell" ? "on" : ""} onClick={() => setView("low_dwell")}>低停留 / 高跳出</button>}
          <button className={view === "converting" ? "on" : ""} onClick={() => setView("converting")}>有关键事件</button>
        </div>
        <input className="input search-in" placeholder={channels ? "筛选渠道…" : "筛选着陆页路径…"} value={q} onChange={(e) => setQ(e.target.value)} />
      </div>
    )}
    <div className="table-wrap"><table className="qtable ptable">
      <thead><tr>
        <th>{channels ? "默认渠道组" : "着陆页"}</th>
        <th className={"num sortable" + (sort.key === "sessions" ? " on" : "")} onClick={() => flip("sessions")}>会话{mark("sessions")}</th>
        <th className={"num sortable" + (sort.key === "dwell" ? " on" : "")} onClick={() => flip("dwell")}>平均停留{mark("dwell")}</th>
        <th className={"num sortable" + (sort.key === "engagementRate" ? " on" : "")} onClick={() => flip("engagementRate")}>互动率{mark("engagementRate")}</th>
        <th className={"num sortable" + (sort.key === "bounceRate" ? " on" : "")} onClick={() => flip("bounceRate")}>跳出率{mark("bounceRate")}</th>
        <th className={"num sortable" + (sort.key === "viewsPerSession" ? " on" : "")} onClick={() => flip("viewsPerSession")}>人均页数{mark("viewsPerSession")}</th>
        <th className={"num sortable" + (sort.key === "keyEvents" ? " on" : "")} onClick={() => flip("keyEvents")}>关键事件{mark("keyEvents")}</th>
        <th className="num">会话较上期</th>
        {channels ? <th className="num">占比</th> : <th className="num">操作</th>}
      </tr></thead>
      <tbody>{filtered.map((r) => {
        const d = trafficDelta(r.sessions, r.prevSessions);
        const dwell = r.avgEngagementSeconds ?? 0;
        const bounce = r.bounceRate ?? (r.sessions ? 1 - r.engagementRate : 0);
        const vps = r.viewsPerSession ?? 0;
        const lowDwell = !channels && r.sessions >= 10 && ((dwell > 0 && dwell < 20) || bounce >= 0.65);
        return <tr key={r.key}>
          <td className="mono url-cell" title={r.key}>
            {!channels && r.key && r.key !== "(not set)" ? (
              <button className="link" style={{ textAlign: "left" }} onClick={() => setInspecting(r.key)}>{r.key}</button>
            ) : (
              r.key || "（未设置）"
            )}
            {lowDwell && <span className="badge badge-warn">留存偏弱</span>}
          </td>
          <td className="num">{fmtInt(r.sessions)}</td>
          <td className={"num" + (dwell > 0 && dwell < 20 ? " st-warn" : "")}>{dwell > 0 ? fmtDuration(dwell) : "—"}</td>
          <td className="num">{fmtPct(r.engagementRate)}</td>
          <td className={"num" + (r.sessions >= 5 && bounce >= 0.65 ? " st-warn" : "")}>{r.sessions ? fmtPct(bounce) : "—"}</td>
          <td className="num">{vps > 0 ? vps.toFixed(2) : "—"}</td>
          <td className="num">{fmtInt(r.keyEvents)}</td>
          <td className="num" title={`上期 ${fmtInt(r.prevSessions)} 会话`}>{d ? <span className={"chg " + (d.up ? "up" : "down")}>{d.text}</span> : "—"}</td>
          {channels ? (
            <td className="num">{fmtPct(r.share)}</td>
          ) : (
            <td className="num row-ops">
              {r.key && r.key !== "(not set)" && (
                <button className="btn btn-xs" onClick={() => setInspecting(r.key)}>全景</button>
              )}
              <button className="btn btn-xs" onClick={() => askAgent({
                siteId: site.id,
                prompt: `着陆页 https://${site.host}${r.key || "/"} 在最近 ${days} 天有 ${fmtInt(r.sessions)} 会话，平均停留 ${dwell > 0 ? fmtDuration(dwell) : "未知"}，互动率 ${fmtPct(r.engagementRate)}（跳出率 ${fmtPct(bounce)}），关键事件 ${fmtInt(r.keyEvents)}。请抓取该页面并查阅 retention 手册，给出提升停留时长、降低跳出率和促进转化的具体改动清单。`,
              })}>优化留存</button>
            </td>
          )}
        </tr>;
      })}{filtered.length === 0 && <tr><td colSpan={9} className="src-note">{rows.length === 0 ? `这段时间还没有${channels ? "渠道" : "着陆页"}数据。维度数据可能仍在回填，可在 设置 → 同步 查看进度。` : "当前筛选条件下没有匹配的记录。"}</td></tr>}</tbody>
    </table></div>
    <p className="src-note">Google Analytics 4，截至 {newestDay}，保存在本机。{channels ? "占比按本期总会话计算。" : "点击任意着陆页路径可打开跨源「URL 全景诊断」并派给本地 AI。"}上期有数据、本期为零的项目也保留。</p>
    {!channels && <UrlInspectorDrawer siteId={site.id} url={inspecting} days={days} onClose={() => setInspecting(null)} />}
  </section>;
}
