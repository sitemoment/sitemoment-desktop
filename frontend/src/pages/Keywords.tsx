import { useQueryState } from "../query-state";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { askAgent } from "../agent/ask";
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
type KwSortKey = "keyword" | "position" | "impressions" | "volume" | "kd" | "cpc";

export function KeywordsPage({ site, account, onCreditsUsed }: { site: Site; account: Account | null; onCreditsUsed: () => void }) {
  const [kind, setKind] = useQueryState<"" | KeywordKind>("kind", "");
  const [quickFilter, setQuickFilter] = useQueryState<"all" | "striking" | "top10" | "missing_vol">("kw.quick", "all");
  const [search, setSearch] = useQueryState("kw.q", "");
  const [sort, setSort] = useQueryState<{ key: KwSortKey; desc: boolean }>("kw.sort", { key: "impressions", desc: true });
  const [list, setList] = useState<KeywordList | null>(null);
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [text, setText] = useState("");
  const [addKind, setAddKind] = useState<KeywordKind>("target");
  const [busy, setBusy] = useState("");
  const [note, setNote] = useState("");
  const [err, setErr] = useState("");
  const [deleting, setDeleting] = useState<Keyword | null>(null);
  const [quote, setQuote] = useState<{ quote: CloudQuote; ids: number[] } | null>(null);
  const busyRef = useRef(false);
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

  const rawRows = list?.keywords ?? [];
  const rows = useMemo(() => {
    const q = search.trim().toLowerCase();
    return rawRows.filter((k) => {
      if (q && !k.keyword.toLowerCase().includes(q) && !k.notes.toLowerCase().includes(q)) return false;
      if (quickFilter === "striking") return k.position != null && k.position >= 7.8 && k.position <= 20.5;
      if (quickFilter === "top10") return k.position != null && k.position > 0 && k.position <= 10;
      if (quickFilter === "missing_vol") return k.volume.value == null;
      return true;
    }).sort((a, b) => {
      if (sort.key === "keyword") {
        const c = a.keyword.localeCompare(b.keyword);
        return sort.desc ? -c : c;
      }
      const val = (k: Keyword): number | null => {
        switch (sort.key) {
          case "position": return k.position;
          case "impressions": return k.impressions || null;
          case "volume": return k.volume.value;
          case "kd": return k.kd.value;
          case "cpc": return k.cpc.value;
          default: return null;
        }
      };
      const va = val(a), vb = val(b);
      if (va == null && vb == null) return a.keyword.localeCompare(b.keyword);
      if (va == null) return 1;
      if (vb == null) return -1;
      if (va === vb) return a.keyword.localeCompare(b.keyword);
      return sort.desc ? vb - va : va - vb;
    });
  }, [rawRows, search, quickFilter, sort]);

  const flip = (key: KwSortKey) => setSort((s) => s.key === key ? { key, desc: !s.desc } : { key, desc: key !== "position" && key !== "keyword" });
  const mark = (key: KwSortKey) => sort.key === key ? <span className="sort-mark">{sort.desc ? "↓" : "↑"}</span> : null;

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
    const label = r.source === "bing" ? "Bing" : "SiteMoment";
    setNote(`${label}：已完成 ${r.updated + r.skipped} 个（更新 ${r.updated} 个，无新数据 ${r.skipped} 个），扣 ${fmtCredits(r.credits)} 积分${r.cached ? "（缓存命中）" : ""}${failed.length ? `；${failed.length} 个失败，已仅选中失败项，可重新取数` : ""}`);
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
        <button className="btn primary" disabled={!selected.size || !!busy} onClick={askCloud} title={account?.signedIn ? "报价后确认取数；命中缓存免费" : "登录 SiteMoment 后可用"}>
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
          <h2>关键词 <span className="mono">{rows.length} / {rawRows.length}</span></h2>
          {rawRows.length > 0 && (
            <div className="panel-bar">
              <div className="seg" role="group" aria-label="机会筛选">
                {([
                  ["all", "全部"],
                  ["striking", "冲首页 (8–20)"],
                  ["top10", "首页前 10"],
                  ["missing_vol", "待取搜索量"],
                ] as const).map(([f, lbl]) => (
                  <button key={f} className={quickFilter === f ? "on" : ""} onClick={() => setQuickFilter(f)}>{lbl}</button>
                ))}
              </div>
              <input className="input search-in" placeholder="筛选关键词或备注…" value={search} onChange={(e) => setSearch(e.target.value)} />
            </div>
          )}
          {rawRows.length === 0 ? (
            <p className="src-note">
              {list?.to ? "还没有关键词。在上面添加目标词或场景词；Search Console 里展示量靠前的查询会自动列为「意外流量」。" : "绑定 Search Console 并同步后，展示量靠前的查询会自动出现在这里；也可以先手动添加目标词。"}
            </p>
          ) : (
            <div className="table-wrap">
              <table className="qtable kwtable ptable">
                <thead>
                  <tr>
                    <th><input type="checkbox" checked={allOn} onChange={toggleAll} disabled={!!busy} aria-label="全选" /></th>
                    <th className={"sortable" + (sort.key === "keyword" ? " on" : "")} onClick={() => flip("keyword")}>关键词{mark("keyword")}</th>
                    <th>类型</th>
                    <th className={"num sortable" + (sort.key === "position" ? " on" : "")} onClick={() => flip("position")}>GSC 排名{mark("position")}</th>
                    <th className={"num sortable" + (sort.key === "impressions" ? " on" : "")} onClick={() => flip("impressions")}>展示{mark("impressions")}</th>
                    <th className={"num sortable" + (sort.key === "volume" ? " on" : "")} onClick={() => flip("volume")}>搜索量{mark("volume")}</th>
                    <th className={"num sortable" + (sort.key === "kd" ? " on" : "")} onClick={() => flip("kd")}>KD{mark("kd")}</th>
                    <th className={"num sortable" + (sort.key === "cpc" ? " on" : "")} onClick={() => flip("cpc")}>CPC{mark("cpc")}</th>
                    <th>备注</th><th />
                  </tr>
                </thead>
                <tbody>
                  {rows.map((k) => {
                    const isStriking = k.position != null && k.position >= 7.8 && k.position <= 20.5 && k.impressions >= 15;
                    return (
                      <tr key={k.id}>
                        <td><input type="checkbox" checked={selected.has(k.id)} onChange={() => toggle(k.id)} disabled={!!busy} aria-label={`选择 ${k.keyword}`} /></td>
                        <td>
                          <span className="query-text">{k.keyword}</span>
                          {isStriking && <span className="badge badge-cyan">冲刺</span>}
                        </td>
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
                        <td className="row-ops">{deleting?.id === k.id ? <>
                          <p className="src-note">永久删除「{k.keyword}」会移除备注和已购指标，需要重新取数。若仍在 GSC 热门查询中，可能再次被发现。</p>
                          <button className="btn" disabled={!!busy} onClick={() => remove(k)}>永久删除</button>
                          <button className="btn" onClick={() => setDeleting(null)}>取消</button>
                        </> : <>
                          <button className="btn btn-xs" onClick={() => askAgent({
                            siteId: site.id,
                            prompt: `关键词「${k.keyword}」在 ${site.host} 当前排名 ${k.position != null ? k.position.toFixed(1) : "未进榜"}（展示 ${fmtInt(k.impressions)}，搜索量 ${k.volume.value != null ? fmtInt(k.volume.value) : "未取数"}，KD ${k.kd.value != null ? Math.round(k.kd.value) : "未知"}）。请结合 SERP 竞争对手与本站已有页面，判断该新建专题页还是加强现有页，并给出具体落地大纲与跟踪任务。`,
                          })}>规划</button>
                          <button className="btn btn-xs" disabled={!!busy} onClick={() => k.kind === "found" ? remove(k) : setDeleting(k)}>{k.kind === "found" ? "隐藏" : "删除"}</button>
                        </>}</td>
                      </tr>
                    );
                  })}
                  {rows.length === 0 && <tr><td colSpan={10} className="src-note">当前筛选条件下没有匹配的关键词。</td></tr>}
                </tbody>
              </table>
            </div>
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
