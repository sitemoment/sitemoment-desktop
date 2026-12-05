import { useMemo, useState } from "react";
import { askAgent } from "../agent/ask";
import { expectedCtr, fmtInt, fmtPct, posChange } from "../format";
import type { QueryStat } from "../types";

type SortKey = "clicks" | "impressions" | "ctr" | "position";

export function QueriesTable({ rows, to, siteId, host, onAddKeyword }: {
  rows: QueryStat[]; to: string; siteId?: number; host?: string; onAddKeyword?: (query: string) => void;
}) {
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: "clicks", desc: true });
  const [q, setQ] = useState("");
  const [view, setView] = useState<"all" | "striking" | "low_ctr" | "drop">("all");

  const filtered = useMemo(() => {
    const needle = q.trim().toLowerCase();
    return rows.filter((r) => {
      if (needle && !r.query.toLowerCase().includes(needle)) return false;
      const ctr = r.impressions ? r.clicks / r.impressions : 0;
      if (view === "striking") return r.position >= 7.8 && r.position <= 20.5 && r.impressions >= 10;
      if (view === "low_ctr") return r.position > 0 && r.position <= 10 && r.impressions >= 20 && ctr < expectedCtr(r.position) * 0.55;
      if (view === "drop") return r.prevPosition != null && r.position - r.prevPosition >= 1.5;
      return true;
    }).sort((a, b) => {
      const val = (r: QueryStat) => sort.key === "ctr" ? (r.impressions ? r.clicks / r.impressions : 0) : r[sort.key];
      const diff = val(a) - val(b);
      if (diff === 0) return a.query.localeCompare(b.query);
      return sort.desc ? -diff : diff;
    });
  }, [rows, q, view, sort]);

  if (rows.length === 0) return <p className="src-note">这段时间没有查询词数据。</p>;

  const flip = (key: SortKey) => setSort((s) => s.key === key ? { key, desc: !s.desc } : { key, desc: key !== "position" });
  const mark = (key: SortKey) => sort.key === key ? <span className="sort-mark">{sort.desc ? "↓" : "↑"}</span> : null;

  return (
    <>
      <div className="panel-bar">
        <div className="seg" role="group" aria-label="查询词筛选">
          {([
            ["all", `全部 (${rows.length})`],
            ["striking", "冲首页 8–20"],
            ["low_ctr", "高曝光低 CTR"],
            ["drop", "排名下滑"],
          ] as const).map(([k, label]) => (
            <button key={k} className={view === k ? "on" : ""} onClick={() => setView(k)}>{label}</button>
          ))}
        </div>
        <input className="input search-in" placeholder="筛选查询词…" value={q} onChange={(e) => setQ(e.target.value)} />
      </div>
      <div className="table-wrap">
        <table className="qtable ptable">
          <thead>
            <tr>
              <th>查询词</th>
              <th className={"num sortable" + (sort.key === "position" ? " on" : "")} onClick={() => flip("position")}>排名{mark("position")}</th>
              <th className={"num sortable" + (sort.key === "clicks" ? " on" : "")} onClick={() => flip("clicks")}>点击{mark("clicks")}</th>
              <th className={"num sortable" + (sort.key === "impressions" ? " on" : "")} onClick={() => flip("impressions")}>展示{mark("impressions")}</th>
              <th className={"num sortable" + (sort.key === "ctr" ? " on" : "")} onClick={() => flip("ctr")}>CTR{mark("ctr")}</th>
              {(siteId || onAddKeyword) && <th className="num">操作</th>}
            </tr>
          </thead>
          <tbody>
            {filtered.map((r) => {
              const d = posChange(r.position, r.prevPosition);
              const ctr = r.impressions ? r.clicks / r.impressions : 0;
              const exp = expectedCtr(r.position);
              const isStriking = r.position >= 7.8 && r.position <= 20.5 && r.impressions >= 15;
              const isLowCtr = r.position > 0 && r.position <= 10 && r.impressions >= 30 && ctr < exp * 0.55;
              return (
                <tr key={r.query}>
                  <td>
                    <span className="query-text">{r.query}</span>
                    {isStriking && <span className="badge badge-cyan" title="距离前 5 仅一步之遥，补内容和内链收益极高">冲刺</span>}
                    {isLowCtr && <span className="badge badge-warn" title={`同排位基准约 ${fmtPct(exp)}，建议优化标题`}>低CTR</span>}
                  </td>
                  <td className="num">{r.position.toFixed(1)}{d ? <span className={"chg " + (d.up ? "up" : "down")}>{d.text}</span> : <span className="chg new">新</span>}</td>
                  <td className="num">{fmtInt(r.clicks)}</td>
                  <td className="num">{fmtInt(r.impressions)}</td>
                  <td className={"num" + (isLowCtr ? " st-warn" : "")}>{fmtPct(ctr)}</td>
                  {(siteId || onAddKeyword) && (
                    <td className="num row-ops">
                      {onAddKeyword && <button className="btn btn-xs" title="加入目标关键词跟进" onClick={() => onAddKeyword(r.query)}>＋词库</button>}
                      {siteId && (
                        <button className="btn btn-xs" onClick={() => askAgent({
                          siteId,
                          prompt: `查询词「${r.query}」在 ${host || "本站"} 当前平均排名 ${r.position.toFixed(1)}，展示 ${fmtInt(r.impressions)}，点击 ${fmtInt(r.clicks)}（CTR ${fmtPct(ctr)}）。请定位承接页面，抓取内容评估搜索意图、标题吸引力、内容深度与内链，给出进前 3 / 提 CTR 的可执行方案。`,
                        })}>诊断</button>
                      )}
                    </td>
                  )}
                </tr>
              );
            })}
            {filtered.length === 0 && <tr><td colSpan={6} className="src-note">当前筛选条件下没有匹配的查询词。</td></tr>}
          </tbody>
        </table>
      </div>
      <p className="src-note">来自 Google Search Console（网页搜索，截至 {to}），保存在本机。排名变化和上一个同样长度的时段比较。</p>
    </>
  );
}
