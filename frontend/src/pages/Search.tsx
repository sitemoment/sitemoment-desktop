import { useQueryState } from "../query-state";
import { useEffect, useMemo, useState } from "react";
import { askAgent } from "../agent/ask";
import { api, errText, onEvent } from "../api";
import { BindingRequired } from "../navigation";
import { ClicksChart } from "../components/ClicksChart";
import { GscKpis } from "../components/KpiRow";
import { QueriesTable } from "../components/QueriesTable";
import { UrlInspectorDrawer } from "../components/UrlInspectorDrawer";
import { expectedCtr, fmtInt, fmtPct } from "../format";
import { keepGoogleSearch, searchPoints, selectSearchSource } from "../search";
import { trafficDelta } from "../traffic";
import type { GoogleSearchSummary, PageStat, ProductWindow, SearchSource, Site, SyncProgress, SyncStatus } from "../types";
import { BingTrafficView } from "./BingTraffic";

type Props = { site: Site; status?: SyncStatus; paused?: boolean };

export function SearchPage({ site, status, paused, initialSource = "google", onSourceChange }: Props & {
  initialSource?: SearchSource; onSourceChange: (source: SearchSource) => void;
}) {
  const [preferred, setPreferred] = useQueryState("search.source", initialSource, true);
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
    {!bound ? <div className="content"><BindingRequired source={source === "google" ? "gsc" : "bing"} /></div>
      : source === "google" ? <GoogleSearchView site={site} status={status} paused={paused} days={days} />
        : <BingTrafficView site={site} status={status} paused={paused} days={days} />}
  </>;
}

function GoogleSearchView({ site, status, paused, days }: Props & { days: number }) {
  const [summary, setSummary] = useState<GoogleSearchSummary | null>(null);
  const [metric, setMetric] = useQueryState<"clicks" | "impressions">("Search.metric", "clicks");
  const [note, setNote] = useState("");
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

  const addKeyword = (query: string) => {
    api.addKeywords?.(site.id, query, "target")
      .then(() => setNote(`已将「${query}」加入目标关键词`))
      .catch((e) => setErr(errText(e)));
  };

  const s = summary?.siteId === site.id && summary.property === site.gscProperty ? summary : null;
  const w = s?.window;
  const stale = s && w?.days !== days ? " stale" : "";
  const message = paused ? "同步已暂停，到 设置 → 同步 取消暂停。" : running ? "正在同步 Search Console 数据。第一次会回填 16 个月，大约需要几分钟。" : "";
  const label = metric === "clicks" ? "点击" : "展示";
  return <div className="content" aria-busy={loading}>
    {err && <p className="error kw-msg">{err}</p>}
    {note && <p className="src-note kw-msg" role="status">{note}</p>}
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
        <h2>查询词 <span className="mono">前 {s.queries.length} 个</span></h2>
        <QueriesTable rows={s.queries} to={s.newestDay} siteId={site.id} host={site.host} onAddKeyword={addKeyword} />
      </section>
      <GooglePagesTable site={site} rows={s.pages} window={w} stale={stale} />
      <p className="src-note kw-msg">来自 Google Search Console（网页搜索），截至 {s.newestDay}，保存在本机。</p>
    </>}
  </div>;
}

type PageSortKey = "clicks" | "impressions" | "ctr" | "position" | "delta";

function GooglePagesTable({ site, rows, window: w, stale }: { site: Site; rows: PageStat[]; window: ProductWindow; stale: string }) {
  const [view, setView] = useState<"all" | "up" | "decay" | "low_ctr">("all");
  const [q, setQ] = useState("");
  const [inspecting, setInspecting] = useState<string | null>(null);
  const [sort, setSort] = useState<{ key: PageSortKey; desc: boolean }>({ key: "clicks", desc: true });

  const filtered = useMemo(() => {
    const needle = q.trim().toLowerCase();
    return rows.filter((r) => {
      if (needle && !r.page.toLowerCase().includes(needle)) return false;
      if (view === "up") return r.clicks > r.prevClicks;
      if (view === "decay") return r.prevClicks >= 3 && r.clicks < r.prevClicks;
      if (view === "low_ctr") return r.position > 0 && r.position <= 10 && r.impressions >= 30 && r.ctr < expectedCtr(r.position) * 0.55;
      return true;
    }).sort((a, b) => {
      const val = (r: PageStat) => sort.key === "delta" ? r.clicks - r.prevClicks : r[sort.key];
      const diff = val(a) - val(b);
      if (diff === 0) return a.page.localeCompare(b.page);
      return sort.desc ? -diff : diff;
    });
  }, [rows, view, q, sort]);

  const flip = (key: PageSortKey) => setSort((s) => s.key === key ? { key, desc: !s.desc } : { key, desc: key !== "position" });
  const mark = (key: PageSortKey) => sort.key === key ? <span className="sort-mark">{sort.desc ? "↓" : "↑"}</span> : null;

  return <section className={"panel" + stale}>
    <h2>页面 <span className="mono">前 {rows.length} 个</span></h2>
    {rows.length > 0 && (
      <div className="panel-bar">
        <div className="seg" role="group" aria-label="页面筛选">
          {([
            ["all", `全部 (${rows.length})`],
            ["low_ctr", "高曝光低 CTR"],
            ["decay", "点击下滑"],
            ["up", "点击增长"],
          ] as const).map(([k, label]) => (
            <button key={k} className={view === k ? "on" : ""} onClick={() => setView(k)}>{label}</button>
          ))}
        </div>
        <input className="input search-in" placeholder="筛选页面网址…" value={q} onChange={(e) => setQ(e.target.value)} />
      </div>
    )}
    <div className="table-wrap"><table className="qtable ptable">
      <thead><tr>
        <th>页面</th>
        <th className={"num sortable" + (sort.key === "clicks" ? " on" : "")} onClick={() => flip("clicks")}>点击{mark("clicks")}</th>
        <th className={"num sortable" + (sort.key === "impressions" ? " on" : "")} onClick={() => flip("impressions")}>展示{mark("impressions")}</th>
        <th className={"num sortable" + (sort.key === "ctr" ? " on" : "")} onClick={() => flip("ctr")}>CTR{mark("ctr")}</th>
        <th className={"num sortable" + (sort.key === "position" ? " on" : "")} onClick={() => flip("position")}>平均排名{mark("position")}</th>
        <th className={"num sortable" + (sort.key === "delta" ? " on" : "")} onClick={() => flip("delta")}>点击较上期变化{mark("delta")}</th>
        <th className="num">操作</th>
      </tr></thead>
      <tbody>{filtered.map((r) => {
        const d = trafficDelta(r.clicks, r.prevClicks);
        const isLowCtr = r.position > 0 && r.position <= 10 && r.impressions >= 30 && r.ctr < expectedCtr(r.position) * 0.55;
        return <tr key={r.page}>
          <td className="mono url-cell" title={r.page}>
            <button className="link" style={{ textAlign: "left" }} onClick={() => setInspecting(r.page)}>{r.page}</button>
            {isLowCtr && <span className="badge badge-warn">低CTR</span>}
          </td>
          <td className="num">{fmtInt(r.clicks)}</td>
          <td className="num">{fmtInt(r.impressions)}</td>
          <td className={"num" + (isLowCtr ? " st-warn" : "")}>{fmtPct(r.ctr)}</td>
          <td className="num">{r.impressions ? r.position.toFixed(1) : "—"}</td>
          <td className="num" title={`上期 ${w.prevFrom} 至 ${w.prevTo}：${fmtInt(r.prevClicks)} 点击`}>{d ? <span className={"chg " + (d.up ? "up" : "down")}>{d.text}</span> : "—"}</td>
          <td className="num row-ops">
            <button className="btn btn-xs" onClick={() => setInspecting(r.page)}>全景</button>
            <button className="btn btn-xs" onClick={() => askAgent({
              siteId: site.id,
              prompt: `页面 ${r.page} 在最近 ${w.days} 天获得 ${fmtInt(r.clicks)} 点击（上期 ${fmtInt(r.prevClicks)}）、${fmtInt(r.impressions)} 展示、CTR ${fmtPct(r.ctr)}、平均排名 ${r.position.toFixed(1)}。请抓取该页面并结合本机 GSC / GA4 数据，给出提升点击率、排名与停留时长的具体优化方案（含 3 组新 Title/Description）。`,
            })}>诊断</button>
          </td>
        </tr>;
      })}{filtered.length === 0 && <tr><td colSpan={7} className="src-note">{rows.length === 0 ? "这段时间没有页面数据，可能仍在同步。" : "当前筛选条件下没有匹配的页面。"}</td></tr>}</tbody>
    </table></div>
    <p className="src-note">点击任意页面网址可打开跨源「URL 全景诊断」（聚合 GSC + GA4 停留 + PageSpeed + 体检），并一键派给本地 AI。平均排名按展示加权；点击变化与 {w.prevFrom} 至 {w.prevTo} 比较。</p>
    <UrlInspectorDrawer siteId={site.id} url={inspecting} days={w.days} onClose={() => setInspecting(null)} />
  </section>;
}
