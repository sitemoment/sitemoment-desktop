import { useEffect, useState } from "react";
import { askAgent } from "../agent/ask";
import { api, errText } from "../api";
import { ClicksChart, type ChartUnit } from "./ClicksChart";
import { Kpi } from "./KpiRow";
import { change, fmtBytes, fmtCompact, fmtInt, fmtMs, fmtPct } from "../format";
import type { CFDailyRow, CFSummary, DayPoint, PSISummary, Site } from "../types";

function scorePill(score: number) {
  if (!score) return "—";
  const cls = score >= 90 ? "good" : score >= 50 ? "warn" : "bad";
  return <span className={`health-pill ${cls}`}>{score}</span>;
}

function lcpClass(ms: number) {
  if (ms <= 0) return "";
  if (ms <= 2500) return "st-good";
  if (ms <= 4000) return "st-warn";
  return "st-bad";
}

function cruxBadge(cat: string) {
  if (!cat) return <span className="src-note">—</span>;
  if (cat === "FAST") return <span className="badge badge-good">FAST</span>;
  if (cat === "AVERAGE") return <span className="badge badge-warn">AVERAGE</span>;
  return <span className="badge badge-bad">SLOW</span>;
}

/** PageSpeed Insights / CrUX panel for a site (mobile & desktop). */
export function PageSpeedPanel({ site }: { site: Site }) {
  const [strategy, setStrategy] = useState<"mobile" | "desktop">("mobile");
  const [summary, setSummary] = useState<PSISummary | null>(null);
  const [running, setRunning] = useState(false);
  const [err, setErr] = useState("");

  useEffect(() => {
    let live = true;
    api.psiSummary?.(site.id, strategy)
      .then((s) => { if (live) { setSummary(s); setErr(""); } })
      .catch((e) => { if (live) setErr(errText(e)); });
    return () => { live = false; };
  }, [site.id, strategy]);

  const run = async () => {
    setRunning(true);
    setErr("");
    try {
      const s = await api.runPSI(site.id, strategy, []);
      setSummary(s);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setRunning(false);
    }
  };

  const reports = summary?.reports ?? [];
  return (
    <section className="panel">
      <h2>
        <span>Google PageSpeed Insights / CrUX 性能诊断</span>
        <span className="row" style={{ gap: 6 }}>
          <span className="seg">
            <button className={strategy === "mobile" ? "on" : ""} onClick={() => setStrategy("mobile")}>移动端</button>
            <button className={strategy === "desktop" ? "on" : ""} onClick={() => setStrategy("desktop")}>桌面端</button>
          </span>
          <button className="btn btn-xs primary" disabled={running} onClick={run}>
            {running ? "测速中（每页最长约 90 秒）…" : "立即测速（首页 + Top 页）"}
          </button>
        </span>
      </h2>
      {err && <p className="error">{err}</p>}
      <p className="src-note">登录 SiteMoment 后可用：通过 SiteMoment 账号中转检测 PageSpeed，免费且不扣积分；未登录时使用 Google 的少量匿名配额。</p>
      {reports.length === 0 ? (
        <p className="src-note">
          还没有 {strategy === "mobile" ? "移动端" : "桌面端"} PageSpeed / CrUX 测速记录。点右上角「立即测速」，自动检测首页和流量最高的着陆页（同时返回 CrUX 真实用户 LCP/INP/CLS 与 Lighthouse 具体优化项）。
        </p>
      ) : (
        <div className="table-wrap">
          <table className="qtable ptable">
            <thead>
              <tr>
                <th>页面</th>
                <th className="num">性能分</th>
                <th className="num">SEO 分</th>
                <th className="num" title="Largest Contentful Paint：优先展示 CrUX 真实用户 p75，无 CrUX 时显示实验室值">LCP</th>
                <th className="num" title="INP（或 TBT）交互响应延迟">INP</th>
                <th className="num" title="Cumulative Layout Shift 布局偏移">CLS</th>
                <th className="num">TTFB</th>
                <th>CrUX 评级</th>
                <th>最大优化项</th>
                <th className="num">操作</th>
              </tr>
            </thead>
            <tbody>
              {reports.map((r) => {
                const lcp = r.cruxLcpMs > 0 ? r.cruxLcpMs : r.lcpMs;
                const inp = r.cruxInpMs > 0 ? r.cruxInpMs : r.inpMs;
                const cls = r.cruxCls > 0 ? r.cruxCls : r.cls;
                const topOpp = (r.opportunities ?? [])[0];
                return (
                  <tr key={r.id}>
                    <td className="mono url-cell" title={r.url}>{r.url.replace(/^https?:\/\/[^/]+/, "") || "/"}</td>
                    {r.error ? (
                      <td colSpan={8} className="error">{r.error}</td>
                    ) : (
                      <>
                        <td className="num">{scorePill(r.perfScore)}</td>
                        <td className="num">{r.seoScore || "—"}</td>
                        <td className={"num " + lcpClass(lcp)} title={r.cruxLcpMs > 0 ? "CrUX 真实用户 p75" : "Lighthouse 实验室值"}>
                          {lcp > 0 ? `${(lcp / 1000).toFixed(2)}s` : "—"}
                        </td>
                        <td className="num">{inp > 0 ? fmtMs(inp) : "—"}</td>
                        <td className="num">{cls > 0 ? cls.toFixed(3) : "0"}</td>
                        <td className="num">{r.ttfbMs > 0 ? fmtMs(r.ttfbMs) : "—"}</td>
                        <td>{cruxBadge(r.cruxCategory)}</td>
                        <td className="src-note">
                          {topOpp ? `${topOpp.title}${topOpp.savingsMs > 0 ? `（省 ${fmtMs(topOpp.savingsMs)}）` : ""}` : "—"}
                        </td>
                      </>
                    )}
                    <td className="num row-ops">
                      <button className="btn btn-xs" onClick={() => askAgent({
                        siteId: site.id,
                        prompt: `页面 ${r.url} 在 Google PageSpeed（${strategy}）性能分 ${r.perfScore}，LCP ${(lcp / 1000).toFixed(2)}s，TTFB ${fmtMs(r.ttfbMs)}。请调用 pagespeed_summary 并结合 GA4 停留时长和 Cloudflare 缓存命中率，给出最直接提速的前 3 项代码/资源改造方案。`,
                        autoSend: true,
                      })}>提速方案</button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

type CFMetric = "requests" | "cacheHit" | "uniques" | "s4xx" | "s5xx" | "threats";

function cfMetricVal(r: CFDailyRow, m: CFMetric): number {
  switch (m) {
    case "cacheHit": return r.requests > 0 ? r.cachedRequests / r.requests : 0;
    case "uniques": return r.uniques;
    case "s4xx": return r.status4xx;
    case "s5xx": return r.status5xx;
    case "threats": return r.threats;
    default: return r.requests;
  }
}

function cfDelta(cur: number, prev: number, lowerBetter = false) {
  const d = change(cur, prev);
  if (!d) return null;
  return lowerBetter ? { ...d, good: !d.up } : d;
}

function cfPoints(rows: CFDailyRow[], m: CFMetric): DayPoint[] {
  return rows.map((r) => ({ day: r.day, clicks: cfMetricVal(r, m), impressions: 0 }));
}

/** Cloudflare Free analytics panel for a site. */
export function CloudflarePanel({ site, days }: { site: Site; days: number }) {
  const [summary, setSummary] = useState<CFSummary | null>(null);
  const [metric, setMetric] = useState<CFMetric>("requests");
  const [syncing, setSyncing] = useState(false);
  const [err, setErr] = useState("");

  useEffect(() => {
    if (!site.cfZoneId) {
      setSummary(null);
      return;
    }
    let live = true;
    api.cfSummary?.(site.id, days)
      .then((s) => { if (live) { setSummary(s); setErr(""); } })
      .catch((e) => { if (live) setErr(errText(e)); });
    return () => { live = false; };
  }, [site.id, site.cfZoneId, days]);

  const sync = async () => {
    setSyncing(true);
    setErr("");
    try {
      const s = await api.syncCloudflare(site.id, days);
      setSummary(s);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setSyncing(false);
    }
  };

  if (!site.cfZoneId) {
    return (
      <section className="panel">
        <h2>Cloudflare 边缘流量（Free）</h2>
        <p className="src-note">
          尚未绑定 Cloudflare Zone。先到右上角「⚙ 设置 → 数据源账号」添加只读 Cloudflare Token，再到「站点设置」绑定域名，即可查看边缘缓存命中率、真实请求、4xx/5xx 错误与威胁拦截。
        </p>
      </section>
    );
  }

  const cur = summary?.current;
  const prev = summary?.previous;
  const daily = summary?.daily ?? [];
  const prevDaily = summary?.prevDaily ?? [];
  const countries = summary?.countries ?? [];
  const rate4xx = cur?.rate4xx ?? (cur?.requests ? cur.status4xx / cur.requests : 0);
  const bytesSavedRate = cur?.cachedBytesRate ?? (cur?.bytes ? cur.cachedBytes / cur.bytes : 0);
  const totalStatus = (cur?.status2xx ?? 0) + (cur?.status3xx ?? 0) + (cur?.status4xx ?? 0) + (cur?.status5xx ?? 0);
  const pct = (n: number) => (totalStatus > 0 ? (n / totalStatus) * 100 : 0);

  const metricMeta: Record<CFMetric, { label: string; unit: ChartUnit; curText: string; prevText: string }> = {
    requests: { label: "每日边缘请求", unit: "count", curText: fmtInt(cur?.requests ?? 0), prevText: fmtInt(prev?.requests ?? 0) },
    cacheHit: { label: "每日缓存命中率", unit: "pct", curText: fmtPct(cur?.cacheHitRate ?? 0), prevText: fmtPct(prev?.cacheHitRate ?? 0) },
    uniques: { label: "每日独立访客", unit: "count", curText: fmtInt(cur?.uniques ?? 0), prevText: fmtInt(prev?.uniques ?? 0) },
    s4xx: { label: "每日 4xx 错误", unit: "count", curText: fmtInt(cur?.status4xx ?? 0), prevText: fmtInt(prev?.status4xx ?? 0) },
    s5xx: { label: "每日 5xx 错误", unit: "count", curText: fmtInt(cur?.status5xx ?? 0), prevText: fmtInt(prev?.status5xx ?? 0) },
    threats: { label: "每日威胁拦截", unit: "count", curText: fmtInt(cur?.threats ?? 0), prevText: fmtInt(prev?.threats ?? 0) },
  };
  const mm = metricMeta[metric];

  return (
    <section className="panel">
      <h2>
        <span>Cloudflare 边缘流量（Free · {site.cfZoneName || site.cfZoneId}）</span>
        <span className="row" style={{ gap: 6 }}>
          {summary?.from && summary?.to && <span className="mono">{summary.from} 至 {summary.to}</span>}
          <button className="btn btn-xs" disabled={syncing} onClick={sync}>
            {syncing ? "同步中…" : "同步 Cloudflare"}
          </button>
          <button className="btn btn-xs" onClick={() => askAgent({
            siteId: site.id,
            prompt: `调用 cloudflare_summary、health_report 和 pagespeed_summary 分析 ${site.host} 最近 ${days} 天的 Cloudflare 缓存命中率（${fmtPct(cur?.cacheHitRate ?? 0)}）、4xx（${fmtInt(cur?.status4xx ?? 0)} 次，占比 ${fmtPct(rate4xx)}）、5xx（${fmtInt(cur?.status5xx ?? 0)} 次）与威胁拦截，找出高发 4xx 与低缓存命中率的原因并给出可执行修复清单。`,
            autoSend: true,
          })}>边缘诊断</button>
        </span>
      </h2>
      {err && <p className="error">{err}</p>}
      {!cur || !summary?.to ? (
        <p className="src-note">还没有同步到 Cloudflare 数据，点右上角「同步 Cloudflare」立即拉取。</p>
      ) : (
        <>
          <div className="kpis" style={{ marginBottom: 12 }}>
            <Kpi label="边缘总请求" src="CF" value={fmtCompact(cur.requests)}
              delta={prev ? change(cur.requests, prev.requests) : null}
              spark={daily.map((d) => d.requests)} active={metric === "requests"}
              onOpen={() => setMetric("requests")}
              title={`总流量 ${fmtBytes(cur.bytes)}，已缓存 ${fmtBytes(cur.cachedBytes)} · 点击查看每日请求趋势`} />
            <Kpi label="缓存命中率" src="CF" value={fmtPct(cur.cacheHitRate)}
              sub={`带宽节省 ${fmtPct(bytesSavedRate)} (${fmtBytes(cur.cachedBytes)})`}
              delta={null}
              spark={daily.map((d) => cfMetricVal(d, "cacheHit"))} active={metric === "cacheHit"}
              onOpen={() => setMetric("cacheHit")}
              title={`已缓存请求 ${fmtInt(cur.cachedRequests)} / ${fmtInt(cur.requests)} · 点击查看每日命中率趋势`} />
            <Kpi label="独立访客(按日)" src="CF" value={fmtCompact(cur.uniques)}
              delta={prev ? change(cur.uniques, prev.uniques) : null}
              spark={daily.map((d) => d.uniques)} active={metric === "uniques"}
              onOpen={() => setMetric("uniques")}
              title="Cloudflare Free 边缘去重访客（不受广告拦截器影响）· 点击查看趋势" />
            <Kpi label="边缘 4xx" src="CF" value={fmtCompact(cur.status4xx)}
              sub={`占比 ${fmtPct(rate4xx)}${rate4xx >= 0.05 ? " · 偏高需排查" : ""}`}
              delta={prev ? cfDelta(cur.status4xx, prev.status4xx, true) : null}
              spark={daily.map((d) => d.status4xx)} active={metric === "s4xx"}
              onOpen={() => setMetric("s4xx")}
              title="404 / 403 / 401 等客户端错误请求 · 点击查看每日 4xx 趋势" />
            <Kpi label="边缘 5xx" src="CF" value={fmtInt(cur.status5xx)}
              sub={`占比 ${fmtPct(cur.rate5xx)}`}
              delta={prev ? cfDelta(cur.status5xx, prev.status5xx, true) : null}
              spark={daily.map((d) => d.status5xx)} active={metric === "s5xx"}
              onOpen={() => setMetric("s5xx")}
              title="源站或边缘 5xx 故障 · 点击查看每日 5xx 趋势" />
            <Kpi label="威胁拦截" src="CF" value={fmtInt(cur.threats)}
              delta={prev ? cfDelta(cur.threats, prev.threats, true) : null}
              spark={daily.map((d) => d.threats)} active={metric === "threats"}
              onOpen={() => setMetric("threats")}
              title="WAF / 安全规则拦截请求 · 点击查看每日威胁趋势" />
          </div>

          {rate4xx >= 0.05 && cur.status4xx >= 200 && (
            <div className="dwell-guide" style={{ marginBottom: 12 }}>
              <b>4xx 占比偏高</b>
              <span className="badge badge-warn">{fmtPct(rate4xx)}</span>
              <span>
                本期共 {fmtInt(cur.status4xx)} 次 4xx（正常站点一般 &lt; 3%）。可点上方「边缘 4xx」看哪天开始飙升，再点「边缘诊断」结合体检死链与产品日志定位具体 404 路径。
              </span>
            </div>
          )}

          {totalStatus > 0 && (
            <div className="cf-status-wrap">
              <div className="cf-status-bar" aria-label="状态码分布">
                <i className="cf-s2" style={{ width: `${pct(cur.status2xx)}%` }} title={`2xx: ${fmtInt(cur.status2xx)}`} />
                <i className="cf-s3" style={{ width: `${pct(cur.status3xx)}%` }} title={`3xx: ${fmtInt(cur.status3xx)}`} />
                <i className="cf-s4" style={{ width: `${pct(cur.status4xx)}%` }} title={`4xx: ${fmtInt(cur.status4xx)}`} />
                <i className="cf-s5" style={{ width: `${pct(cur.status5xx)}%` }} title={`5xx: ${fmtInt(cur.status5xx)}`} />
              </div>
              <div className="cf-status-legend">
                <span><i className="cf-dot cf-s2" />2xx {pct(cur.status2xx).toFixed(1)}% ({fmtCompact(cur.status2xx)})</span>
                <span><i className="cf-dot cf-s3" />3xx {pct(cur.status3xx).toFixed(1)}% ({fmtCompact(cur.status3xx)})</span>
                <span className={rate4xx >= 0.05 ? "st-warn" : ""}><i className="cf-dot cf-s4" />4xx {pct(cur.status4xx).toFixed(1)}% ({fmtCompact(cur.status4xx)})</span>
                <span className={cur.rate5xx >= 0.01 ? "st-bad" : ""}><i className="cf-dot cf-s5" />5xx {pct(cur.status5xx).toFixed(2)}% ({fmtInt(cur.status5xx)})</span>
              </div>
            </div>
          )}

          {daily.length > 0 && (
            <div style={{ marginTop: 12 }}>
              <div className="chart-head traffic-chart-head">
                <div>
                  <div className="chart-title">{mm.label} · 本期与上期</div>
                  <div className="chart-sub">Cloudflare Free · {summary.from} 至 {summary.to}</div>
                </div>
                <div className="seg" role="group" aria-label="Cloudflare 图表指标">
                  {([
                    ["requests", "总请求"],
                    ["cacheHit", "缓存命中率"],
                    ["uniques", "独立访客"],
                    ["s4xx", "4xx"],
                    ["s5xx", "5xx"],
                    ["threats", "威胁"],
                  ] as const).map(([m, lbl]) => (
                    <button key={m} aria-pressed={metric === m} className={metric === m ? "on" : ""} onClick={() => setMetric(m)}>{lbl}</button>
                  ))}
                </div>
                <div className="legend">
                  <span><i className="lg" />本期 {mm.curText}</span>
                  <span><i className="lg lg-2" />上期 {mm.prevText}</span>
                </div>
              </div>
              <ClicksChart key={`cf-${metric}-${days}`} cur={cfPoints(daily, metric)} prev={cfPoints(prevDaily, metric)} label={mm.label} unit={mm.unit} />
            </div>
          )}

          {countries.length > 0 && (
            <p className="src-note" style={{ marginTop: 10 }}>
              主要访客地区（按请求）：
              {countries.slice(0, 8).map((c) => `${c.country} ${fmtCompact(c.requests)}${cur.requests ? ` (${((c.requests / cur.requests) * 100).toFixed(1)}%)` : ""}`).join(" · ")}
            </p>
          )}
        </>
      )}
    </section>
  );
}
