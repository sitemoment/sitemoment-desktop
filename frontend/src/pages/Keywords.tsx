import { useQueryState } from "../query-state";
import { useCallback, useEffect, useRef, useState } from "react";
import { api, errText } from "../api";
import { fmtCredits, fmtInt, kdClass, kindLabel, metricNote } from "../format";
import type { Account, CloudQuote, FetchResult, Keyword, KeywordKind, KeywordList, Site } from "../types";

const FILTERS: { kind: "" | KeywordKind; label: string }[] = [
  { kind: "", label: "全部" },
  { kind: "target", label: "目标词" },
  { kind: "found", label: "意外流量" },
  { kind: "scene", label: "场景词" },
];
const KINDS: KeywordKind[] = ["target", "found", "scene"];

export function KeywordsPage({ site, account, onCreditsUsed }: { site: Site; account: Account | null; onCreditsUsed: () => void }) {
  const [kind, setKind] = useQueryState<"" | KeywordKind>("kind", "");
  const [list, setList] = useState<KeywordList | null>(null);
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [text, setText] = useState("");
  const [addKind, setAddKind] = useState<KeywordKind>("target");
  const [busy, setBusy] = useState("");
  const [note, setNote] = useState("");
  const [err, setErr] = useState("");
  const [deleting, setDeleting] = useState<Keyword | null>(null);
  // The ids are captured together with the quote: the live selection can
  // change (or be cleared) while the confirm dialog is open, but the fetch
  // must charge for exactly the keywords that were quoted.
  const [quote, setQuote] = useState<{ quote: CloudQuote; ids: number[] } | null>(null);
  // run() can be called twice from two synchronous click events (e.g. a fast
  // double-click) before the `busy` state update has re-rendered the button
  // as disabled; a ref is checked and set synchronously so the second call
  // bails out immediately instead of starting a second paid fetch.
  const busyRef = useRef(false);
  // Guards a reload() whose site/kind changed (or whose component unmounted)
  // before the request came back, so a stale response can't clobber newer
  // state (e.g. rapidly switching the kind filter).
  const reloadEpoch = useRef(0);

  const reload = useCallback(async () => {
    const epoch = ++reloadEpoch.current;
    try {
      const l = await api.keywords(site.id, kind);
      if (reloadEpoch.current === epoch) setList(l);
    } catch (e) {
      if (reloadEpoch.current === epoch) setErr(errText(e));
    }
  }, [site.id, kind]);
  useEffect(() => {
    setSelected(new Set());
    reload();
  }, [reload]);

  const rows = list?.keywords ?? [];
  const allOn = rows.length > 0 && rows.every((r) => selected.has(r.id));
  const toggle = (id: number) => setSelected((s) => {
    const n = new Set(s);
    if (n.has(id)) n.delete(id); else n.add(id);
    return n;
  });
  const toggleAll = () => setSelected(allOn ? new Set() : new Set(rows.map((r) => r.id)));
  const ids = () => [...selected];

  const run = async (what: string, fn: () => Promise<void>) => {
    if (busyRef.current) return;
    busyRef.current = true;
    setBusy(what);
    setErr("");
    setNote("");
    try {
      await fn();
    } catch (e) {
      setErr(errText(e));
    } finally {
      busyRef.current = false;
      setBusy("");
    }
  };
  const add = () => run("add", async () => {
    const n = await api.addKeywords(site.id, text, addKind);
    setText("");
    setNote(`已添加 ${n} 个词`);
    await reload();
  });
  const showResult = (r: FetchResult) => {
    const failed = r.failed ?? [];
    setSelected(new Set(failed.map((f) => f.id)));
    setNote(`${r.source === "bing" ? "Bing" : "SiteMoment"}：已完成 ${r.updated + r.skipped} 个（更新 ${r.updated} 个，无新数据 ${r.skipped} 个），扣 ${fmtCredits(r.credits)} 积分${r.cached ? "（缓存命中）" : ""}${failed.length ? `；${failed.length} 个失败，已仅选中失败项，可重新取数` : ""}`);
    setErr(failed.map((f) => `${f.keyword}：${errText(f.error)}`).join("；"));
  };
  const fetchBing = () => run("bing", async () => {
    const r = await api.fetchBing(site.id, ids());
    showResult(r);
    await reload();
  });
  const askCloud = () => run("quote", async () => {
    const chosen = ids();
    setQuote({ quote: await api.quoteCloud(site.id, chosen), ids: chosen });
  });
  const fetchCloud = () => run("cloud", async () => {
    if (!quote) return;
    const chosen = quote.ids;
    setQuote(null);
    const r = await api.fetchCloud(site.id, chosen);
    showResult(r);
    onCreditsUsed();
    await reload();
  });
  const setKindOf = (k: Keyword, v: KeywordKind) => run("edit", async () => {
    await api.setKeywordKind(k.id, v);
    await reload();
  });
  const remove = (k: Keyword) => run("edit", async () => {
    if (k.kind === "found") await api.hideKeyword(k.id);
    else await api.removeKeyword(k.id);
    setDeleting(null);
    setSelected((s) => { const n = new Set(s); n.delete(k.id); return n; });
    await reload();
  });

  return (
    <>
      <div className="toolbar">
        <div className="seg">
          {FILTERS.map((f) => <button key={f.label} className={f.kind === kind ? "on" : ""} onClick={() => setKind(f.kind)}>{f.label}</button>)}
        </div>
        <span className="mono">{list?.to ? `GSC ${list.from} 至 ${list.to}` : "还没有 Search Console 数据"}</span>
        <span className="grow" />
        <span className="mono">已选 {selected.size}</span>
        <button className="btn" disabled={!selected.size || !!busy} onClick={fetchBing}>{busy === "bing" ? "Bing 取数中…" : "取数 · Bing（免费）"}</button>
        <button className="btn primary" disabled={!selected.size || !!busy} onClick={askCloud}>
          {busy === "quote" || busy === "cloud" ? "SiteMoment 取数中…" : "取数 · SiteMoment"}
        </button>
      </div>
      <div className="content">
        <section className="panel">
          <h2>添加关键词 <span className="mono">每行一个，也可以用逗号分隔</span></h2>
          <div className="row kw-add">
            <textarea className="input" rows={2} value={text} onChange={(e) => setText(e.target.value)} placeholder="ai character chat" />
            <select value={addKind} onChange={(e) => setAddKind(e.target.value as KeywordKind)}>
              <option value="target">目标词</option>
              <option value="scene">场景词</option>
            </select>
            <button className="btn" disabled={!text.trim() || !!busy} onClick={add}>添加</button>
          </div>
        </section>
        {note && <p className="src-note kw-msg">{note}</p>}
        {err && <p className="error kw-msg">{err}</p>}
        <section className="panel">
          <h2>关键词 <span className="mono">{rows.length}</span></h2>
          {rows.length === 0 ? (
            <p className="src-note">
              {list?.to ? "还没有关键词。在上面添加目标词或场景词；Search Console 里展示量靠前的查询会自动列为「意外流量」。" : "绑定 Search Console 并同步后，展示量靠前的查询会自动出现在这里；也可以先手动添加目标词。"}
            </p>
          ) : (
            <table className="qtable kwtable">
              <thead>
                <tr>
                  <th><input type="checkbox" checked={allOn} onChange={toggleAll} disabled={!!busy} aria-label="全选" /></th>
                  <th>关键词</th><th>类型</th>
                  <th className="num">GSC 排名</th><th className="num">展示</th>
                  <th className="num">搜索量</th><th className="num">KD</th><th className="num">CPC</th>
                  <th>备注</th><th />
                </tr>
              </thead>
              <tbody>
                {rows.map((k) => (
                  <tr key={k.id}>
                    <td><input type="checkbox" checked={selected.has(k.id)} onChange={() => toggle(k.id)} disabled={!!busy} aria-label={`选择 ${k.keyword}`} /></td>
                    <td>{k.keyword}</td>
                    <td>
                      <select className={`tag tag-${k.kind}`} value={k.kind} disabled={!!busy} onChange={(e) => setKindOf(k, e.target.value as KeywordKind)}>
                        {KINDS.map((v) => <option key={v} value={v}>{kindLabel[v]}</option>)}
                      </select>
                    </td>
                    <td className="num">{k.position != null ? k.position.toFixed(1) : "—"}</td>
                    <td className="num">{k.impressions ? fmtInt(k.impressions) : "—"}</td>
                    <td className="num" title={metricNote(k.volume)}>
                      {k.volume.value != null ? fmtInt(k.volume.value) : "—"}
                      {k.volume.source === "bing" && <span className="chg new">Bing</span>}
                    </td>
                    <td className={`num ${kdClass(k.kd.value)}`} title={metricNote(k.kd)}>{k.kd.value != null ? Math.round(k.kd.value) : "—"}</td>
                    <td className="num" title={metricNote(k.cpc)}>{k.cpc.value != null ? `$${k.cpc.value.toFixed(2)}` : "—"}</td>
                    <td><KeywordNotes keyword={k} /></td>
                    <td>{deleting?.id === k.id ? <>
                      <p className="src-note">永久删除「{k.keyword}」会移除备注和已购指标，需要重新取数。若仍在 GSC 热门查询中，可能再次被发现。</p>
                      <button className="btn" disabled={!!busy} onClick={() => remove(k)}>永久删除</button>
                      <button className="btn" onClick={() => setDeleting(null)}>取消</button>
                    </> : <button className="btn" disabled={!!busy} onClick={() => k.kind === "found" ? remove(k) : setDeleting(k)}>{k.kind === "found" ? "隐藏" : "删除"}</button>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <p className="src-note">
            「隐藏」会保留备注和已购指标，并阻止自动发现；重新手动添加同一个词可恢复。排名和展示来自 Search Console（最近 28 天，平均排名按展示加权），保存在本机。搜索量标「Bing」的是 Bing 近 4 周的精确匹配搜索次数（免费）；
            其余搜索量、KD（哥飞版）和 CPC 来自 SiteMoment 数据（扣积分，结果缓存 30 天）。鼠标停在数字上可以看来源和日期。市场：美国 / 英语。
          </p>
        </section>
      </div>
      {quote && (
        <div className="modal" onClick={() => setQuote(null)}>
          <div className="modal-box" onClick={(e) => e.stopPropagation()}>
            <h3>用 SiteMoment 数据取数</h3>
            <p>{quote.quote.label}：{quote.quote.keywords} 个词的搜索量、KD、CPC（美国市场）。只发送关键词，不发送你的 Search Console 数据。</p>
            <p>{quote.quote.cached ? "这些词都有缓存，这次不扣积分。" : `最多扣 ${fmtCredits(quote.quote.maxCredits)} 积分，按实际扣费；缓存命中的部分不扣。`}</p>
            {account?.signedIn && account.creditsLimit > 0 && (
              <p className="mono">本月已用 {fmtCredits(account.creditsUsed)} / {fmtCredits(account.creditsLimit)}</p>
            )}
            <div className="row">
              <span className="grow" />
              <button className="btn" disabled={!!busy} onClick={() => setQuote(null)}>取消</button>
              <button className="btn primary" disabled={!!busy} onClick={fetchCloud}>确认取数</button>
            </div>
          </div>
        </div>
      )}
    </>
  );
}

/** Each row serializes its own saves; editing another row never drops a draft. */
function KeywordNotes({ keyword }: { keyword: Keyword }) {
  const [draft, setDraft] = useQueryState(`notes:${keyword.id}`, keyword.notes);
  const [state, setState] = useState<"" | "saving" | "saved" | "error">("");
  const [error, setError] = useState("");
  const saved = useRef(keyword.notes);
  const pending = useRef<string | null>(null);
  const saving = useRef(false);
  const save = async (notes: string) => {
    pending.current = notes;
    if (saving.current) return;
    saving.current = true;
    try {
      while (pending.current !== null) {
        const next = pending.current;
        pending.current = null;
        if (next === saved.current) continue;
        setState("saving");
        await api.saveKeywordNotes(keyword.id, next);
        saved.current = next;
      }
      setState("saved");
      setError("");
    } catch (e) {
      setState("error");
      setError(errText(e));
    } finally { saving.current = false; }
  };
  return <>
    <input className="input kw-notes" aria-label={`${keyword.keyword} 的备注`} value={draft}
      onChange={(e) => setDraft(e.target.value)} onBlur={() => save(draft)} />
    <small role="status" className={state === "error" ? "error" : "src-note"}>
      {state === "saving" ? "保存中…" : state === "error" ? `保存失败：${error}` : draft !== saved.current ? "未保存" : state === "saved" ? "已保存" : ""}
      {state === "error" && <button className="link" onClick={() => save(draft)}>重试</button>}
    </small>
  </>;
}
