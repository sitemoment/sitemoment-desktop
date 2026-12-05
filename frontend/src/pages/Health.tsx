import { useQueryState } from "../query-state";
import { useEffect, useState } from "react";
import { askAgent } from "../agent/ask";
import { api, errText } from "../api";
import { fmtDate, fmtDateTime, fmtInt, healthIcon, healthState } from "../format";
import { useHealth } from "../health";
import type { HealthView, Issue, PageFilter, PageList, Site } from "../types";

const filters: [PageFilter, string][] = [["all", "全部"], ["error", "报错"], ["noindex", "noindex"], ["redirect", "跳转"], ["not_indexed", "未收录"]];

function IssueRow({ is, siteId, host }: { is: Issue; siteId: number; host: string }) {
  const [open, setOpen] = useQueryState(`issue:${is.crawlId}:${is.code}`, false);
  return (
    <li>
      <span className={"pri pri-" + is.severity}>{is.severity.toUpperCase()}</span>
      <span className="hl-main grow">
        <button className="link" onClick={() => setOpen(!open)}>
          <b>{is.title}（{is.count}）</b>{is.new && <span className="chg new">新</span>} {is.urls.length > 0 && (open ? "▾" : "▸")}
        </button>
        <small>{is.detail}</small>
        {open && <ul className="url-list">{is.urls.map((u) => <li key={u} className="mono">{u}</li>)}</ul>}
      </span>
      <button className="btn btn-xs" onClick={() => askAgent({
        siteId,
        prompt: `站点 ${host} 的体检发现 ${is.severity.toUpperCase()} 问题「${is.title}」（共 ${is.count} 处）：${is.detail}${is.urls.length ? `。示例网址：${is.urls.slice(0, 5).join("、")}` : ""}。请深入排查根因，给出逐条修复方案并创建验收任务。`,
        autoSend: true,
      })}>修复方案</button>
    </li>
  );
}

/** 体检: the latest daily check, its history and the pages it remembers. */
export function HealthPage({ site, openId, openRevision }: { site: Site; openId?: number | null; openRevision?: number }) {
  const { view, err, run } = useHealth(site.id);
  const [filter, setFilter] = useQueryState<PageFilter>("filter", "all");
  const [contains, setContains] = useQueryState("contains", "");
  const [pages, setPages] = useState<PageList | null>(null);
  const [perr, setPerr] = useState("");
  const [chosen, setChosen] = useQueryState<number | null>("crawl", openId ?? null);
  const [historical, setHistorical] = useState<HealthView | null>(null);
  const [historyError, setHistoryError] = useState("");
  const [loading, setLoading] = useState(false);
  useEffect(() => { if (openId != null) setChosen(openId); }, [openId, openRevision, setChosen]);
  useEffect(() => {
    if (chosen === null) { setHistorical(null); setHistoryError(""); return; }
    let live = true;
    setHistorical(null);
    setHistoryError("");
    setLoading(true);
    api.healthCheck(site.id, chosen).then((v) => { if (live) setHistorical(v); }, (e) => { if (live) setHistoryError(errText(e)); })
      .finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [site.id, chosen]);
  const detail = chosen === null ? view : historical?.latest?.id === chosen ? historical : null;
  const latestId = view?.latest?.id;
  useEffect(() => {
    let live = true;
    const t = setTimeout(() => {
      api.pages(site.id, filter, contains).then((p) => live && setPages(p), (e) => live && setPerr(errText(e)));
    }, 200);
    return () => { live = false; clearTimeout(t); };
  }, [site.id, filter, contains, latestId]);

  const latest = detail?.latest ?? null;
  const running = view?.running || view?.last?.status === "running";
  const s = detail?.summary;
  return (
    <>
      <div className="toolbar">
        {latest ? (
          <>
            <span className={"health-inline st-" + healthState(latest)}>{healthIcon[healthState(latest)]} 健康分 <b className="mono">{latest.score}</b></span>
            <span className="mono">P0 {latest.p0} · P1 {latest.p1} · P2 {latest.p2}</span>
            <span className="mono">体检 {fmtDateTime(latest.finishedAt)}</span>
          </>
        ) : <span>还没有体检记录</span>}
        <span className="grow" />
        {chosen !== null && <button className="btn" onClick={() => setChosen(null)}>返回最新体检</button>}
        <span className="mono">每天 08:00 自动体检</span>
        <button className="btn" disabled={running} onClick={run}>{running ? "体检中…" : "立即体检"}</button>
      </div>
      <div className="content">
        {err && <p className="error kw-msg">{err}</p>}
        {loading && <p className="src-note kw-msg" role="status">正在读取指定体检…</p>}
        {historyError && <p className="error kw-msg" role="alert">{historyError}</p>}
        {historical?.latest?.status === "failed" && <p className="error kw-msg">这次体检失败：{historical.latest.error}</p>}
        {chosen !== null && <p className="src-note kw-msg">正在查看指定体检的问题；下方页面表仍显示本机最近的页面状态。</p>}
        {view?.last?.status === "failed" && <p className="error kw-msg">上次体检失败（{fmtDateTime(view.last.startedAt)}）：{view.last.error}</p>}
        {latest && s && (
          <section className="panel">
            <h2>问题 <span className="mono">{detail!.issues.length} 类</span></h2>
            <p className="src-note">
              抓取 {s.pages} 页（{s.ok} 页正常{s.truncated ? "，达到 300 页上限" : ""}），sitemap {fmtInt(s.sitemapUrls)} 个网址
              {s.disallowed > 0 && `，robots.txt 不让抓的 ${s.disallowed} 个`}
              {s.rechecked > 0 && `，复查以前正常的页面 ${s.rechecked} 个`}
              {s.gsc && `；GSC ${s.gsc.from} 至 ${s.gsc.to} 点击 ${fmtInt(s.gsc.clicks)}（前 28 天 ${fmtInt(s.gsc.prevClicks)}）`}
              {s.inspected > 0 && `；网址检查 ${s.inspected} 个`}
              {s.inspectNote && `（${s.inspectNote}）`}
            </p>
            <ul className="health-list">
              {detail!.issues.map((is) => <IssueRow key={is.code} is={is} siteId={site.id} host={site.host} />)}
              {detail!.issues.length === 0 && <li><span className="st-good">● 没有发现问题</span></li>}
            </ul>
          </section>
        )}
        <section className="panel">
          <h2>页面 <span className="mono">{pages ? `${pages.total} 个` : ""}</span></h2>
          <div className="row">
            <div className="seg">{filters.map(([f, label]) => <button key={f} className={f === filter ? "on" : ""} onClick={() => setFilter(f)}>{label}</button>)}</div>
            <input className="input" placeholder="网址包含…" value={contains} onChange={(e) => setContains(e.target.value)} />
          </div>
          {perr && <p className="error">{perr}</p>}
          <table className="qtable">
            <thead><tr><th>网址</th><th className="num">状态</th><th>收录</th><th>标题</th><th className="num">上次正常</th></tr></thead>
            <tbody>
              {pages?.pages.map((p) => (
                <tr key={p.url}>
                  <td className="mono url-cell" title={p.finalUrl !== p.url ? `跳到 ${p.finalUrl}` : p.url}>{p.url}</td>
                  <td className={"num " + (p.status >= 400 || p.error ? "st-bad" : "")}>{p.error || p.status || "—"}{p.noindex && <span className="chg new">noindex</span>}</td>
                  <td title={p.indexCoverage}>{p.indexVerdict === "" ? "—" : p.indexVerdict === "PASS" ? <span className="st-good">已收录</span> : <span className="st-warn">{p.indexCoverage || "未收录"}</span>}</td>
                  <td>{p.title}</td>
                  <td className="num mono">{p.lastOk ? fmtDate(p.lastOk) : "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {pages && pages.total > pages.pages.length && <p className="src-note">只显示前 {pages.pages.length} 个，用上面的筛选缩小范围。</p>}
        </section>
        {view && view.history.length > 0 && (
          <section className="panel">
            <h2>体检记录 <span className="mono">最近 {view.history.length} 次</span></h2>
            <table className="qtable">
              <thead><tr><th>时间</th><th>方式</th><th className="num">健康分</th><th className="num">P0 / P1 / P2</th><th className="num">页数</th><th>结果</th></tr></thead>
              <tbody>
                {view.history.map((c) => (
                  <tr key={c.id} className={chosen === c.id ? "notice-target" : ""}>
                    <td className="mono"><button className="link" onClick={() => setChosen(c.id)}>{fmtDateTime(c.startedAt)}</button></td>
                    <td>{c.origin === "manual" ? "手动" : "每日"}</td>
                    <td className="num">{c.status === "done" ? c.score : "—"}</td>
                    <td className="num">{c.status === "done" ? `${c.p0} / ${c.p1} / ${c.p2}` : "—"}</td>
                    <td className="num">{c.status === "done" ? c.pages : "—"}</td>
                    <td className={c.status === "failed" ? "st-bad" : ""}>{c.status === "running" ? "进行中" : c.status === "failed" ? c.error : "完成"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </section>
        )}
      </div>
    </>
  );
}
