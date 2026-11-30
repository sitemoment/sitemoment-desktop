import { useCallback, useEffect, useRef, useState } from "react";
import { useConfirmation } from "../components/ConfirmDialog";
import { api, errText, onEvent } from "../api";
import { fmtDate, fmtDateTime, outcomeText, taskStatusLabel } from "../format";
import type { Site, TaskStatus, TaskView } from "../types";

const sections: [string, TaskStatus[]][] = [["待确认（Agent 建议）", ["proposed"]], ["进行中", ["open"]], ["已结束", ["passed", "failed"]], ["已放弃 / 已忽略", ["dismissed"]]];
const stateClass = { pass: "st-good", unmet: "st-warn", pending: "" } as const;

function TaskCard({ t, busy, act, highlighted }: { highlighted?: boolean; t: TaskView; busy: boolean; act: (fn: () => Promise<unknown>) => Promise<void> }) {
  const [confirm, dialog] = useConfirmation();
  const dismiss = () => confirm({ title: `${t.status === "open" ? "放弃" : "忽略"}任务「${t.title}」`, confirmLabel: t.status === "open" ? "放弃任务" : "忽略任务", description: <p>任务将停止自动复查，保留在「已放弃 / 已忽略」列表中。需要继续时可重新开始计时。</p>, action: () => act(() => api.dismissTask(t.id)) });
  const remove = () => confirm({ title: `删除任务「${t.title}」`, confirmLabel: "永久删除任务", description: <p>此任务的详情、验收条件和检查结果将从本机永久删除，无法撤销。已导出的文件不受影响。</p>, action: () => act(() => api.deleteTask(t.id)) });
  return (
    <li id={`task-${t.id}`} tabIndex={-1} className={"task" + (highlighted ? " notice-target" : "")}>
      <div className="task-head">
        <span className={"task-state ts-" + t.status}>{taskStatusLabel[t.status]}</span>
        <b className="grow">{t.title}</b>
        {t.status === "open" && <span className="mono task-due">到期 {fmtDate(t.dueAt)}</span>}
        {t.doneAt > 0 && t.status !== "dismissed" && <span className="mono task-due">{fmtDate(t.doneAt)}</span>}
      </div>
      {t.detail && <p className="task-detail">{t.detail}</p>}
      <ul className="task-conds">
        {t.labels.map((l, i) => {
          const o = t.outcomes[i];
          return (
            <li key={i}>
              <span>验收：{l}</span>
              {t.status !== "proposed" && <span className={o ? stateClass[o.state] ?? "" : ""}>{outcomeText(o)}</span>}
              {o?.note && <small>{o.note}</small>}
            </li>
          );
        })}
      </ul>
      <div className="row">
        {t.status === "proposed" && (
          <>
            <button className="btn primary" disabled={busy} onClick={() => { void act(() => api.confirmTask(t.id)).catch(() => {}); }}>确认，开始计时（{t.days} 天）</button>
            <button className="btn" disabled={busy} onClick={(e) => { e.currentTarget.focus(); dismiss(); }}>忽略</button>
          </>
        )}
        {t.status === "open" && (
          <>
            <button className="btn" disabled={busy} onClick={() => { void act(() => api.checkTask(t.id)).catch(() => {}); }}>立即复查</button>
            <button className="btn" disabled={busy} onClick={(e) => { e.currentTarget.focus(); dismiss(); }}>放弃</button>
            {t.checkedAt > 0 && <span className="mono task-due">上次复查 {fmtDateTime(t.checkedAt)}</span>}
          </>
        )}
        {(t.status === "passed" || t.status === "failed" || t.status === "dismissed") && (
          <button className="btn" disabled={busy} onClick={(e) => { e.currentTarget.focus(); remove(); }}>删除</button>
        )}
        {t.status === "dismissed" && <button className="btn" disabled={busy} onClick={() => { void act(() => api.confirmTask(t.id)).catch(() => {}); }}>重新开始计时（{t.days} 天）</button>}
      </div>
      {dialog}
    </li>
  );
}

/** 任务: tasks with acceptance conditions, checked after every sync and health check. */
export function TasksPage({ site, openId, openRevision }: { site: Site; openId?: number | null; openRevision?: number }) {
  const [list, setList] = useState<TaskView[]>([]);
  const [auto, setAuto] = useState(false);
  const [busy, setBusy] = useState(false);
  const locked = useRef(false);
  const [err, setErr] = useState("");
  const [loaded, setLoaded] = useState(false);
  const highlighted = useRef<number | null>(null);
  useEffect(() => { highlighted.current = null; }, [openRevision]);
  useEffect(() => {
    if (!openId || !loaded || !list.some((t) => t.id === openId) || highlighted.current === openId) return;
    const el = document.getElementById(`task-${openId}`);
    el?.scrollIntoView({ block: "center" });
    el?.focus({ preventScroll: true });
    highlighted.current = openId;
  }, [openId, openRevision, list, loaded]);
  const load = useCallback(() => {
    api.tasks(site.id).then((l) => { setList(l ?? []); setLoaded(true); }, (e) => setErr(errText(e)));
  }, [site.id]);
  useEffect(() => {
    load();
    api.autoAcceptTasks().then(setAuto).catch(() => {});
    return onEvent<{ siteId: number }>("tasks:changed", (e) => { if (e.siteId === site.id) load(); });
  }, [site.id, load]);
  const act = async (fn: () => Promise<unknown>) => {
    if (locked.current) return;
    locked.current = true;
    setBusy(true);
    setErr("");
    try { await fn(); load(); }
    catch (e) { setErr(errText(e)); throw e; }
    finally { locked.current = false; setBusy(false); }
  };
  const toggleAuto = () => api.setAutoAcceptTasks(!auto).then(() => setAuto(!auto), (e) => setErr(errText(e)));

  return (
    <>
      <div className="toolbar">
        <span>任务由 Agent 建议，带可以自动判断的验收条件；每次同步和体检后自动复查。</span>
        <span className="grow" />
        <label className="check"><input type="checkbox" checked={auto} onChange={toggleAuto} /> Agent 建议的任务直接开始</label>
      </div>
      <div className="content">
        {err && <p className="error kw-msg">{err}</p>}
        {openId && loaded && !list.some((t) => t.id === openId) && <p className="error kw-msg" role="alert">通知中的任务已删除或不属于当前站点。</p>}
        {list.length === 0 && (
          <div className="empty">还没有任务。在右侧问 Agent，比如「这个词怎么进前 10？」，它会把建议变成带验收条件的任务。</div>
        )}
        {sections.map(([title, statuses]) => {
          const items = list.filter((t) => statuses.includes(t.status));
          if (items.length === 0) return null;
          return (
            <section className="panel" key={title}>
              <h2>{title} <span className="mono">{items.length}</span></h2>
              <ul className="task-list">{items.map((t) => <TaskCard key={t.id} highlighted={t.id === openId} t={t} busy={busy} act={act} />)}</ul>
            </section>
          );
        })}
      </div>
    </>
  );
}
