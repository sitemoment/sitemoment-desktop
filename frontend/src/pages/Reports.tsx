import { useCallback, useEffect, useRef, useState } from "react";
import { useConfirmation } from "../components/ConfirmDialog";
import { useQueryState } from "../query-state";
import { api, errText, onEvent } from "../api";
import { fmtDateTime } from "../format";
import type { Report, Site } from "../types";

/** 报告: weekly reports (every 7 days, after the daily check), reports on demand, export. */
export function ReportsPage({ site, openId, openRevision }: { site: Site; openId?: number | null; openRevision?: number }) {
  const [confirm, dialog] = useConfirmation();
  const [list, setList] = useState<Report[]>([]);
  const [cur, setCur] = useState<Report | null>(null);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [err, setErr] = useState("");

  const [loading, setLoading] = useState(false);
  const [newId, setNewId] = useState<number | null>(null);
  const [selectedId, setSelectedId] = useQueryState<number | null>("report", openId ?? null);
  const selected = useRef<number | null>(selectedId);
  const opened = useRef<number | null>(null);
  const detailRequest = useRef(0);
  const listRequest = useRef(0);
  const known = useRef<Set<number> | null>(null);
  const open = useCallback((id: number) => {
    selected.current = id;
    opened.current = id;
    setSelectedId(id);
    const seq = ++detailRequest.current;
    setLoading(true);
    setCur(null);
    setErr("");
    setNewId((cur) => cur === id ? null : cur);
    api.report(id).then((r) => {
      if (seq === detailRequest.current && selected.current === id) setCur(r);
    }, (e) => { if (seq === detailRequest.current) setErr(errText(e)); })
      .finally(() => { if (seq === detailRequest.current) setLoading(false); });
  }, [setSelectedId]);
  const load = useCallback((select?: number, changed = false) => {
    const seq = ++listRequest.current;
    api.reports(site.id).then((l) => {
      if (seq !== listRequest.current) return;
      const items = l ?? [];
      if (changed && known.current) {
        const fresh = items.find((r) => r.origin === "weekly" && !known.current!.has(r.id));
        if (fresh && fresh.id !== selected.current) setNewId(fresh.id);
      }
      known.current = new Set(items.map((r) => r.id));
      setList(items);
      const id = select ?? selected.current ?? items[0]?.id;
      if (id && !items.some((r) => r.id === id)) {
        ++detailRequest.current;
        selected.current = id;
        setCur(null);
        setLoading(false);
        setErr("这份报告已删除或不属于当前站点。");
      } else if (id && (select !== undefined || selected.current === null || opened.current !== id)) open(id);
      else if (!id) setCur(null);
    }, (e) => { if (seq === listRequest.current) setErr(errText(e)); });
  }, [site.id, open]);
  useEffect(() => {
    load(openId ?? undefined);
    const off = onEvent<{ siteId: number }>("reports:changed", (e) => { if (e.siteId === site.id) load(undefined, true); });
    return () => { off(); ++detailRequest.current; ++listRequest.current; };
  }, [site.id, openId, openRevision, load]);

  const run = (fn: () => Promise<void>) => {
    setBusy(true);
    setErr("");
    setMsg("");
    fn().catch((e) => setErr(errText(e))).finally(() => setBusy(false));
  };
  const generate = () => run(async () => { const r = await api.generateReport(site.id); load(r.id); });
  const exportAs = (format: "html" | "md") => run(async () => {
    const path = await api.exportReport(cur!.id, format);
    if (path) setMsg("已保存到 " + path);
  });
  const remove = () => {
    if (!cur) return;
    const report = cur;
    confirm({ title: `删除报告「${report.title}」`, confirmLabel: "永久删除报告", description: <p>将从本机永久删除 {report.from} 至 {report.to} 的这份报告，无法撤销。已导出的 HTML / Markdown 文件不受影响，站点源数据保留。</p>, action: async () => { await api.deleteReport(report.id); selected.current = null; setSelectedId(null); load(); } });
  };

  return (
    <>
      {dialog}
      <div className="toolbar">
        <span>每周自动生成一份（数据全部来自本机），也可以现在生成。</span>
        <span className="grow" />
        <button className="btn primary" disabled={busy} onClick={generate}>{busy ? "处理中…" : "现在生成"}</button>
      </div>
      <div className="content reports">
        {err && <p className="error kw-msg">{err}</p>}
        {newId && <p className="kw-msg src-note" role="status">有新周报 <button className="btn" onClick={() => open(newId)}>查看新周报</button></p>}
        {msg && <p className="kw-msg st-good">{msg}</p>}
        {list.length === 0 ? (
          <div className="empty">还没有报告。每天 08:00 体检后，每 7 天自动生成一份周报；也可以点「现在生成」。</div>
        ) : (
          <>
            <section className="panel report-list">
              <h2>报告 <span className="mono">{list.length}</span></h2>
              {list.map((r) => (
                <button key={r.id} className={"report-item" + (selected.current === r.id ? " on" : "")} onClick={() => open(r.id)}>
                  <b>{r.from} 至 {r.to}</b>
                  <small>{r.origin === "weekly" ? "周报" : "手动"} · {fmtDateTime(r.createdAt)}</small>
                </button>
              ))}
            </section>
            <section className="panel report-view" aria-busy={loading}>
              {loading && <p role="status">正在读取报告…</p>}
              {cur && (
                <>
                  <div className="row report-actions">
                    <b className="grow">{cur.title}</b>
                    <button className="btn" disabled={busy} onClick={() => exportAs("html")}>导出 HTML</button>
                    <button className="btn" disabled={busy} onClick={() => exportAs("md")}>导出 Markdown</button>
                    <button className="btn" disabled={busy} onClick={(e) => { e.currentTarget.focus(); remove(); }}>删除</button>
                  </div>
                  {/* sandbox="" : no scripts, no navigation, no same-origin access; the report has none of these anyway. */}
                  <iframe className="report-frame" title={cur.title} sandbox="" srcDoc={cur.html} />
                </>
              )}
            </section>
          </>
        )}
      </div>
    </>
  );
}
