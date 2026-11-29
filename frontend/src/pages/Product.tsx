import { useQueryState } from "../query-state";
import { useEffect, useRef, useState } from "react";
import { api, errText, onEvent } from "../api";
import { BindingRequired, useTabActive } from "../navigation";
import { ClicksChart } from "../components/ClicksChart";
import { Spark, TileKpi } from "../components/KpiRow";
import { cappedCount, change, codeLocation, fmtCompact, fmtDateTime, fmtInt, fmtMs, fmtPct, otherPeriod, repoLocation } from "../format";
import type {
  DayPoint, DayValue, ProductAI, ProductErrorDetail, ProductErrorStat, ProductErrors, ProductEvents, ProductRequests, ProductSummary, Site, SyncStatus, SyncProgress,
} from "../types";

// Everything upstream (product names, routes, messages, stacks, event
// titles) is rendered as React text children, never as HTML.

const points = (vs: DayValue[]): DayPoint[] => vs.map((v) => ({ day: v.day, clicks: v.value, impressions: 0 }));

/** The most error groups the backend lists (store.MXDPErrors' default limit). */
const ERROR_LIST_LIMIT = 50;

type Windowed = { window: { days: number } };
/** What to keep when a request for days failed: the data shown so far only
 * if it is for the same period, never old numbers under a new period. */
const keepSamePeriod = <T extends Windowed>(days: number) => (cur: T | null) => (cur && !otherPeriod(cur.window.days, days) ? cur : null);
/** " stale" while the shown data is for another period than days. */
const staleClass = (d: Windowed | null, days: number) => (otherPeriod(d?.window.days, days) ? " stale" : "");

/** 产品: the site's product data (MXDP) — users and events, errors, requests, AI calls. */
export function ProductPage({ site, status, paused }: { site: Site; status?: SyncStatus; paused?: boolean }) {
  const active = useTabActive();
  const [days, setDays] = useQueryState("product.days", 28, true);
  const [sum, setSum] = useState<ProductSummary | null>(null);
  const [err, setErr] = useState("");
  const running = status?.state === "running";

  const [loading, setLoading] = useState(true);
  const [rev, setRev] = useState(0);
  useEffect(() => {
    if (!running || !active) return;
    let lastRefresh = Date.now();
    const refresh = () => {
      if (Date.now() - lastRefresh < 5000) return;
      lastRefresh = Date.now();
      setRev((v) => v + 1);
    };
    // MXDP does not emit per-request progress. Poll while running as well,
    // sharing the throttle with progress from other bound sources.
    const timer = setInterval(refresh, 5000);
    const off = onEvent<SyncProgress>("sync:progress", (p) => { if (p.siteId === site.id) refresh(); });
    return () => { clearInterval(timer); off(); };
  }, [site.id, running, active]);
  const previousActive = useRef(active);
  useEffect(() => { if (active && !previousActive.current) setRev((v) => v + 1); previousActive.current = active; }, [active]);
  useEffect(() => {
    if (!site.mxdpBase) return;
    let live = true;
    setLoading(true);
    api.productSummary(site.id, days)
      .then((s) => { if (live) { setSum(s); setErr(""); } })
      .catch((e) => { if (live) { setErr(errText(e)); setSum(keepSamePeriod<ProductSummary>(days)); } })
      .finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [site.id, site.mxdpBase, days, status?.at, rev]);

  if (!site.mxdpBase) {
    return (
      <div className="content">
        <div className="empty">
          这个站点还没有绑定产品数据。<br />
          在站点设置连接 MXDP/1，即可查看用户、事件、错误、接口和 AI 调用数据。
        </div>
        <BindingRequired source="mxdp" />
      </div>
    );
  }
  const p = sum?.info.product;
  const w = sum?.window;
  const hasData = Boolean(w?.to);
  const resources = sum?.info.resources ?? [];
  const stale = staleClass(sum, days);
  return (
    <>
      <div className="toolbar">
        <span>{p ? <><b>{p.name || p.productId}</b> · 版本 <span className="mono">{p.currentRelease || "—"}</span></> : "产品数据"}</span>
        {sum?.info.syncedAt ? <span className="mono">已同步 {fmtDateTime(sum.info.syncedAt)}</span> : null}
        {status?.state === "failed" && <span className="error">{status.error}</span>}
        <span className="grow" />
        <div className="seg">
          {[7, 28, 90].map((d) => <button key={d} className={d === days ? "on" : ""} onClick={() => setDays(d)}>{d}d</button>)}
        </div>
        <button className="btn" disabled={running || paused} onClick={() => api.syncNow(site.id).catch((e) => setErr(errText(e)))}>
          {paused ? "同步已暂停" : running ? "同步中…" : "立即同步"}
        </button>
      </div>
      <div className="content" aria-busy={loading}>
        {loading && !sum && <p className="src-note kw-msg" role="status">正在读取产品数据…</p>}
        {running && <p className="src-note kw-msg" role="status">正在同步产品数据，已读取的内容会先展示。</p>}
        {err && <p className="error kw-msg">{err}</p>}
        {sum && !hasData && (
          <div className="empty">{running ? "正在同步产品数据…" : "还没有产品数据。点「立即同步」，或检查 设置 → 同步 里的「产品数据」一行。"}</div>
        )}
        {sum && hasData && (
          <>
            {sum.tiles.length > 0 && <div className={"kpis" + stale}>{sum.tiles.map((t) => <TileKpi key={t.label} t={t} />)}</div>}
            {(resources.includes("people") || resources.includes("events")) && <UsersSection sum={sum} siteId={site.id} stale={stale} />}
            {resources.includes("errors") && <ErrorsSection siteId={site.id} days={days} rev={rev + (status?.at ?? 0)} />}
            {resources.includes("requests") && <RequestsSection siteId={site.id} days={days} rev={rev + (status?.at ?? 0)} />}
            {resources.includes("ai") && <AISection siteId={site.id} days={days} rev={rev + (status?.at ?? 0)} />}
            {!resources.includes("people") && (
              <p className="src-note kw-msg">这个 token 没有「用户和事件」权限，所以没有新增用户、活跃用户和事件。</p>
            )}
          </>
        )}
      </div>
    </>
  );
}

function UsersSection({ sum, siteId, stale }: { sum: ProductSummary; siteId: number; stale: string }) {
  const [metric, setMetric] = useQueryState<"active" | "new">("users.metric", sum.activeDaily.some((d) => d.value > 0) ? "active" : "new");
  const [type, setType] = useQueryState("events.type", "");
  const [events, setEvents] = useState<ProductEvents | null>(null);
  const [err, setErr] = useState("");
  const w = sum.window;
  useEffect(() => {
    let live = true;
    api.productEvents(siteId, type, 30).then((e) => { if (live) { setEvents(e); setErr(""); } }).catch((e) => live && setErr(errText(e)));
    return () => { live = false; };
  }, [siteId, type, sum]);

  const cur = metric === "active" ? sum.activeDaily : sum.newDaily;
  const prev = metric === "active" ? sum.prevActiveDaily : sum.prevNewDaily;
  const total = (vs: DayValue[]) => vs.reduce((a, v) => a + v.value, 0);
  const label = metric === "active" ? "每日活跃用户" : "每日新增用户";
  return (
    <>
      <section className={"panel" + stale}>
        <div className="chart-head">
          <div>
            <div className="chart-title">{label} · 本期与上期</div>
            <div className="chart-sub">产品数据 · {w.from} 至 {w.to}，对比 {w.prevFrom} 至 {w.prevTo}</div>
          </div>
          <div className="legend">
            <div className="seg">
              <button className={metric === "active" ? "on" : ""} onClick={() => setMetric("active")}>活跃</button>
              <button className={metric === "new" ? "on" : ""} onClick={() => setMetric("new")}>新增</button>
            </div>
            <span><i className="lg" />本期 {fmtInt(total(cur))}</span>
            <span><i className="lg lg-2" />上期 {fmtInt(total(prev))}</span>
          </div>
        </div>
        <ClicksChart cur={points(cur)} prev={points(prev)} label={label} />
        {metric === "active" && <p className="src-note">每天按 active_day 事件计人数；本期、上期的合计是每天人数相加，不是去重人数（去重人数见上面的「活跃用户」）。</p>}
      </section>
      <section className={"panel" + stale}>
        <h2>事件类型 <span className="mono">{w.from} 至 {w.to}</span></h2>
        <table className="qtable">
          <thead><tr><th>类型</th><th>说明</th><th className="num">事件</th><th className="num">人数</th><th className="num">对比上期</th><th>每天</th></tr></thead>
          <tbody>
            {sum.eventTypes.map((t) => {
              const d = change(t.events, t.prevEvents);
              return (
                <tr key={t.type} className={"click" + (type === t.type ? " on" : "")} onClick={() => setType(type === t.type ? "" : t.type)}
                  title="点一下只看这种事件">
                  <td className="mono">{t.type}</td>
                  <td>{t.description}</td>
                  <td className="num">{fmtInt(t.events)}</td>
                  <td className="num">{fmtInt(t.people)}</td>
                  <td className="num">{d ? <span className={"chg " + (d.up ? "up" : "down")}>{d.text}</span> : "—"}</td>
                  <td><Spark values={t.daily} /></td>
                </tr>
              );
            })}
            {sum.eventTypes.length === 0 && <tr><td colSpan={6} className="src-note">这段时间没有事件。</td></tr>}
          </tbody>
        </table>
        <h2 className="sub-h">最近的事件 <span className="mono">{type ? type : "除 active_day 外"}{type && <button className="link" onClick={() => setType("")}> · 看全部</button>}</span></h2>
        {err && <p className="error">{err}</p>}
        <ul className="event-list">
          {events?.events.map((e) => (
            <li key={e.id}>
              <span className="mono ev-time">{fmtDateTime(e.occurredAt)}</span>
              <span className="tag">{e.type}</span>
              <span className="ev-title">{e.title || "（无标题）"}</span>
              <span className="mono ev-person" title="产品里的用户编号">{e.personId}</span>
            </li>
          ))}
          {events && events.events.length === 0 && <li className="src-note">没有事件。</li>}
        </ul>
      </section>
    </>
  );
}

function ErrorsSection({ siteId, days, rev }: { siteId: number; days: number; rev?: number }) {
  const [all, setAll] = useQueryState("errors.allReleases", false);
  const [data, setData] = useState<ProductErrors | null>(null);
  const [open, setOpen] = useQueryState<string | null>("errors.open", null);
  const [err, setErr] = useState("");
  useEffect(() => {
    let live = true;
    api.productErrors(siteId, days, all)
      .then((d) => { if (live) { setData(d); setErr(""); } })
      .catch((e) => { if (live) { setErr(errText(e)); setData(keepSamePeriod<ProductErrors>(days)); } });
    return () => { live = false; };
  }, [siteId, days, all, rev]);
  // The toggle shows what the list holds: without a current release the
  // backend lists every release whatever was asked, and 当前版本 is not offered.
  const shownAll = data ? data.allReleases : all;
  const n = data?.errors.length ?? 0;
  return (
    <section className={"panel" + staleClass(data, days)}>
      <h2>
        错误
        <span className="mono">
          {data && (data.allReleases ? (data.release ? "全部版本" : "全部版本（产品没有报当前版本）") : `当前版本 ${data.release} 里仍在发生的`)} · {cappedCount(n, ERROR_LIST_LIMIT)} 类，按这段时间的次数排序{n >= ERROR_LIST_LIMIT ? `，只列出前 ${ERROR_LIST_LIMIT} 类` : ""}
        </span>
      </h2>
      {(!data || data.release) && (
        <div className="row row-top">
          <div className="seg">
            <button className={!shownAll ? "on" : ""} onClick={() => setAll(false)}>当前版本</button>
            <button className={shownAll ? "on" : ""} onClick={() => setAll(true)}>全部版本</button>
          </div>
        </div>
      )}
      {err && <p className="error">{err}</p>}
      <table className="qtable">
        <thead><tr><th>级别</th><th>错误</th><th>代码位置</th><th className="num">这段时间</th><th className="num">累计</th><th className="num">最近发生</th><th>最近版本</th></tr></thead>
        <tbody>
          {data?.errors.map((e) => (
            <ErrorRow key={e.id} e={e} siteId={siteId} open={open === e.id} onToggle={() => setOpen(open === e.id ? null : e.id)} />
          ))}
          {data && data.errors.length === 0 && (
            <tr><td colSpan={7} className="src-note">{data.allReleases ? "这段时间没有错误。" : "当前版本这段时间没有错误。"}</td></tr>
          )}
        </tbody>
      </table>
    </section>
  );
}

function ErrorRow({ e, siteId, open, onToggle }: { e: ProductErrorStat; siteId: number; open: boolean; onToggle: () => void }) {
  return (
    <>
      <tr className={"click" + (open ? " on" : "")} onClick={onToggle}>
        <td><span className={"pri " + (e.level === "panic" ? "pri-p0" : "pri-p1")}>{e.level || "error"}</span></td>
        <td className="err-cell">
          <span className="err-msg">{open ? "▾ " : "▸ "}{e.message || e.type}</span>
          <small>{e.source}{e.type ? ` · ${e.type}` : ""}{e.route ? ` · ${e.route}` : ""}</small>
        </td>
        <td className="mono err-loc" title={e.function}>{codeLocation(e.file, e.line)}</td>
        <td className="num">{fmtInt(e.recent)}</td>
        <td className="num">{fmtInt(e.total)}</td>
        <td className="num mono">{e.lastSeen ? fmtDateTime(e.lastSeen) : "—"}</td>
        <td className="mono">{e.lastRelease || "—"}</td>
      </tr>
      {open && <tr className="detail-row"><td colSpan={7}><ErrorDetailView siteId={siteId} id={e.id} /></td></tr>}
    </>
  );
}

/** Samples and stacks, read live from the product when opened. */
function ErrorDetailView({ siteId, id }: { siteId: number; id: string }) {
  const [d, setD] = useState<ProductErrorDetail | null>(null);
  const [err, setErr] = useState("");
  useEffect(() => {
    let live = true;
    api.productErrorDetail(siteId, id).then((v) => { if (live) { setD(v); setErr(""); } }).catch((e) => live && setErr(errText(e)));
    return () => { live = false; };
  }, [siteId, id]);
  if (err) return <p className="error">{err}</p>;
  if (!d) return <p className="src-note">正在从产品读取样本和调用栈…</p>;
  const e = d.error;
  return (
    <div className="err-detail">
      <dl>
        <dt>代码位置</dt>
        <dd className="mono">{repoLocation(d.sourceRoot, e.file, e.line)}{e.function ? `（${e.function}）` : ""}</dd>
        {d.repository && <><dt>仓库</dt><dd className="mono">{d.repository}</dd></>}
        <dt>消息</dt><dd>{e.message}</dd>
        <dt>首次 / 最近</dt>
        <dd className="mono">{e.firstSeen ? fmtDateTime(e.firstSeen) : "—"}（{e.firstRelease || "—"}） / {e.lastSeen ? fmtDateTime(e.lastSeen) : "—"}（{e.lastRelease || "—"}）</dd>
      </dl>
      <h3>最近的样本 <span className="mono">{d.samples.length} 个</span></h3>
      {d.samples.length === 0 && <p className="src-note">产品没有返回样本。</p>}
      {d.samples.map((s, i) => (
        <details key={i} open={i === 0} className="sample">
          <summary className="mono">
            {fmtDateTime(s.occurredAt)} · {s.release || "—"}{s.status ? ` · ${s.status}` : ""}{s.route ? ` · ${s.route}` : ""}{s.path && s.path !== s.route ? ` · ${s.path}` : ""}
            {[s.platform, s.browser, s.os].filter(Boolean).length > 0 && ` · ${[s.platform, s.browser, s.os].filter(Boolean).join(" / ")}`}
          </summary>
          {s.message && s.message !== e.message && <p>{s.message}</p>}
          <pre className="stack">{s.stack || "（没有调用栈）"}</pre>
        </details>
      ))}
    </div>
  );
}

function RequestsSection({ siteId, days, rev }: { siteId: number; days: number; rev?: number }) {
  const [order, setOrder] = useQueryState<"5xx" | "p95">("requests.order", "5xx");
  const [data, setData] = useState<ProductRequests | null>(null);
  const [err, setErr] = useState("");
  useEffect(() => {
    let live = true;
    api.productRequests(siteId, days, order)
      .then((d) => { if (live) { setData(d); setErr(""); } })
      .catch((e) => { if (live) { setErr(errText(e)); setData(keepSamePeriod<ProductRequests>(days)); } });
    return () => { live = false; };
  }, [siteId, days, order, rev]);
  const t = data?.totals;
  return (
    <section className={"panel" + staleClass(data, days)}>
      <h2>接口 <span className="mono">{t ? `${fmtCompact(t.total)} 次请求 · ${t.routes} 个路由 · 5xx ${t.total ? fmtPct(t.status5xx / t.total) : "—"}` : ""}</span></h2>
      <div className="row row-top">
        <div className="seg">
          <button className={order === "5xx" ? "on" : ""} onClick={() => setOrder("5xx")}>按 5xx</button>
          <button className={order === "p95" ? "on" : ""} onClick={() => setOrder("p95")}>按 p95</button>
        </div>
      </div>
      {err && <p className="error">{err}</p>}
      <div className="table-wrap">
      <table className="qtable">
        <thead>
          <tr><th>路由</th><th className="num">请求</th><th className="num">4xx</th><th className="num">5xx</th><th className="num">5xx 比例</th>
            <th className="num">平均</th><th className="num">p95</th><th className="num">最慢一天 p95</th><th className="num">最大</th></tr>
        </thead>
        <tbody>
          {data?.routes.map((r) => (
            <tr key={r.route}>
              <td className="mono url-cell" title={r.route}>{r.route}</td>
              <td className="num">{fmtInt(r.total)}</td>
              <td className="num">{fmtInt(r.status4xx)}</td>
              <td className={"num" + (r.status5xx > 0 ? " st-bad" : "")}>{fmtInt(r.status5xx)}</td>
              <td className="num">{fmtPct(r.rate5xx)}</td>
              <td className="num">{fmtMs(r.avgMs)}</td>
              <td className="num">{fmtMs(r.p95Ms)}</td>
              <td className="num">{fmtMs(r.worstP95Ms)}</td>
              <td className="num">{fmtMs(r.maxMs)}</td>
            </tr>
          ))}
          {data && data.routes.length === 0 && <tr><td colSpan={9} className="src-note">这段时间没有请求数据。</td></tr>}
        </tbody>
      </table>
      </div>
      <p className="src-note">产品只按天报耗时：平均和 p95 是每天的数值按请求数加权平均，「最慢一天 p95」和「最大」取这段时间里最大的一天。</p>
    </section>
  );
}

function AISection({ siteId, days, rev }: { siteId: number; days: number; rev?: number }) {
  const [data, setData] = useState<ProductAI | null>(null);
  const [err, setErr] = useState("");
  useEffect(() => {
    let live = true;
    api.productAI(siteId, days)
      .then((d) => { if (live) { setData(d); setErr(""); } })
      .catch((e) => { if (live) { setErr(errText(e)); setData(keepSamePeriod<ProductAI>(days)); } });
    return () => { live = false; };
  }, [siteId, days, rev]);
  return (
    <section className={"panel" + staleClass(data, days)}>
      <h2>AI 调用 <span className="mono">按线路</span></h2>
      {err && <p className="error">{err}</p>}
      <div className="table-wrap">
      <table className="qtable">
        <thead>
          <tr><th>类型</th><th>模型</th><th>线路</th><th>上游模型</th><th className="num">调用</th><th className="num">失败</th><th className="num">失败率</th>
            <th className="num">重试</th><th className="num">p95</th><th className="num">token（输入 / 输出）</th><th className="num">图片</th></tr>
        </thead>
        <tbody>
          {data?.routes.map((r) => (
            <tr key={`${r.kind} ${r.model} ${r.credential} ${r.upstreamModel}`}>
              <td className="mono">{r.kind}</td>
              <td className="mono">{r.model}</td>
              <td className="mono">{r.credential || <span className="st-bad">全部线路失败</span>}</td>
              <td className="mono">{r.upstreamModel || "—"}</td>
              <td className="num">{fmtInt(r.calls)}</td>
              <td className={"num" + (r.failures > 0 ? " st-bad" : "")}>{fmtInt(r.failures)}</td>
              <td className="num">{fmtPct(r.failureRate)}</td>
              <td className="num">{fmtInt(r.retried)}</td>
              <td className="num">{fmtMs(r.p95Ms)}</td>
              <td className="num">{fmtCompact(r.promptTokens)} / {fmtCompact(r.completionTokens)}</td>
              <td className="num">{fmtInt(r.images)}</td>
            </tr>
          ))}
          {data && data.routes.length === 0 && <tr><td colSpan={11} className="src-note">这段时间没有 AI 调用。</td></tr>}
        </tbody>
      </table>
      </div>
    </section>
  );
}
