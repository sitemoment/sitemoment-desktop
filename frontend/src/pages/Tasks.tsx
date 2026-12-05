import { useCallback, useEffect, useRef, useState } from "react";
import { useConfirmation } from "../components/ConfirmDialog";
import { api, errText, onEvent } from "../api";
import { fmtDate, fmtDateTime, outcomeText, taskStatusLabel } from "../format";
import type { Site, TaskConditionInput, TaskStatus, TaskView } from "../types";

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
  const [creating, setCreating] = useState(false);
  const [title, setTitle] = useState("");
  const [detail, setDetail] = useState("");
  const [dueDays, setDueDays] = useState(28);
  const [condKind, setCondKind] = useState<TaskConditionInput["kind"]>("keyword_position");
  const [condTarget, setCondTarget] = useState("");
  const [condValue, setCondValue] = useState("10");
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

  const submitTask = async () => {
    const cond: TaskConditionInput = { kind: condKind };
    if (condKind === "keyword_position") {
      cond.keyword = condTarget.trim();
      cond.value = Number(condValue) || 10;
    } else if (condKind === "page_indexed") {
      cond.url = condTarget.trim() || `https://${site.host}/`;
    } else if (condKind === "url_status") {
      cond.url = condTarget.trim() || `https://${site.host}/`;
      cond.status = Number(condValue) || 200;
    } else {
      cond.scope = condTarget.trim() ? "page" : "site";
      if (condTarget.trim()) cond.url = condTarget.trim();
      cond.metric = "clicks";
      cond.op = "gte";
      cond.value = Number(condValue) || 50;
    }
    await act(async () => {
      await api.createTask?.(site.id, title.trim(), detail.trim(), dueDays, [cond]);
      setTitle("");
      setDetail("");
      setCondTarget("");
      setCreating(false);
    }).catch(() => {});
  };

  return (
    <>
      <div className="toolbar">
        <span>任务带自动判断的验收条件；每次同步和体检后自动复查。</span>
        <span className="grow" />
        <label className="check"><input type="checkbox" checked={auto} onChange={toggleAuto} /> Agent 建议的任务直接开始</label>
        <button className="btn primary" onClick={() => setCreating((v) => !v)}>{creating ? "收起表单" : "＋ 新建任务"}</button>
      </div>
      <div className="content">
        {err && <p className="error kw-msg">{err}</p>}
        {creating && (
          <section className="panel">
            <h2>新建增长跟踪任务</h2>
            <div className="task-form">
              <div className="task-form-grid">
                <label>任务标题
                  <input className="input" placeholder="如：将 podcast cover maker 推入前 10" value={title} onChange={(e) => setTitle(e.target.value)} />
                </label>
                <label>验收周期（天）
                  <select value={dueDays} onChange={(e) => setDueDays(Number(e.target.value))}>
                    {[14, 28, 60, 90].map((d) => <option key={d} value={d}>{d} 天</option>)}
                  </select>
                </label>
              </div>
              <div className="task-form-grid">
                <label>验收类型
                  <select value={condKind} onChange={(e) => setCondKind(e.target.value as TaskConditionInput["kind"])}>
                    <option value="keyword_position">关键词 GSC 平均排名低于目标</option>
                    <option value="metric">GSC 点击量达到目标（全站或页面）</option>
                    <option value="page_indexed">指定页面被 Google 收录</option>
                    <option value="url_status">指定网址返回状态码（200 / 301）</option>
                  </select>
                </label>
                <label>{condKind === "keyword_position" ? "目标关键词" : condKind === "metric" ? "页面完整网址（留空代表全站）" : "完整网址"}
                  <input className="input" placeholder={condKind === "keyword_position" ? "podcast cover maker" : `https://${site.host}/...`} value={condTarget} onChange={(e) => setCondTarget(e.target.value)} />
                </label>
                {condKind !== "page_indexed" && (
                  <label>{condKind === "keyword_position" ? "目标排名上限（如 10）" : condKind === "url_status" ? "期望 HTTP 状态码" : "目标点击数"}
                    <input className="input" type="number" value={condValue} onChange={(e) => setCondValue(e.target.value)} />
                  </label>
                )}
              </div>
              <label>改动说明（可选）
                <input className="input" placeholder="记录改了哪几个标题、扩充了哪段内容或加了哪些内链" value={detail} onChange={(e) => setDetail(e.target.value)} />
              </label>
              <div className="row">
                <span className="grow" />
                <button className="btn" onClick={() => setCreating(false)}>取消</button>
                <button className="btn primary" disabled={busy || !title.trim()} onClick={submitTask}>创建并开始计时</button>
              </div>
            </div>
          </section>
        )}
        {openId && loaded && !list.some((t) => t.id === openId) && <p className="error kw-msg" role="alert">通知中的任务已删除或不属于当前站点。</p>}
        {list.length === 0 && !creating && (
          <div className="empty">还没有任务。点击右上角「＋ 新建任务」，或在右侧问 Agent（如「这个词怎么进前 10？」）自动生成带验收条件的任务。</div>
        )}
        {sections.map(([secTitle, statuses]) => {
          const items = list.filter((t) => statuses.includes(t.status));
          if (items.length === 0) return null;
          return (
            <section className="panel" key={secTitle}>
              <h2>{secTitle} <span className="mono">{items.length}</span></h2>
              <ul className="task-list">{items.map((t) => <TaskCard key={t.id} highlighted={t.id === openId} t={t} busy={busy} act={act} />)}</ul>
            </section>
          );
        })}
      </div>
    </>
  );
}
