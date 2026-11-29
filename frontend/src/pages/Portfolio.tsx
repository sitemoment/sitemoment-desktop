import { useQueryState } from "../query-state";
import { useEffect, useMemo, useState } from "react";
import { api, errText } from "../api";
import { change, fmtInt, fmtPct, otherPeriod } from "../format";
import {
  behindSource, behindText, endsText, nextSort, skippedSites, sortRows, sourceClass, sourceText, totals, type PortfolioKey, type PortfolioSort,
} from "../portfolio";
import type { Portfolio, PortfolioRow } from "../types";

type Col = { key: PortfolioKey; label: string; src?: string; title?: string };
const cols: Col[] = [
  { key: "host", label: "站点" },
  { key: "clicks", label: "点击", src: "GSC" },
  { key: "impressions", label: "展示", src: "GSC" },
  { key: "sessions", label: "会话", src: "GA4" },
  { key: "bingClicks", label: "点击", src: "Bing" },
  { key: "health", label: "健康分", title: "最近一次每日体检" },
  { key: "newUsers", label: "新增用户", src: "产品" },
  { key: "activeUsers", label: "活跃用户", src: "产品", title: "这段时间里活跃过的人数（去重），不能跨站点相加" },
  { key: "errors", label: "错误", src: "产品", title: "当前版本的错误次数" },
  { key: "rate5xx", label: "5xx", src: "产品", title: "返回 5xx 的请求占比" },
];

const num = (v: number | null) => (v === null ? "—" : fmtInt(v));

function Change({ cur, prev }: { cur: number | null; prev: number | null }) {
  if (cur === null || prev === null) return null;
  const d = change(cur, prev);
  return d ? <span className={"chg " + (d.up ? "up" : "down")}>{d.text}</span> : null;
}

function Cell({ row, k }: { row: PortfolioRow; k: PortfolioKey }) {
  switch (k) {
    case "clicks": return <>{num(row.clicks)}<Change cur={row.clicks} prev={row.prevClicks} /></>;
    case "impressions": return <>{num(row.impressions)}<Change cur={row.impressions} prev={row.prevImpressions} /></>;
    case "rate5xx": return <>{row.rate5xx === null ? "—" : fmtPct(row.rate5xx)}</>;
    case "health": return <>{row.health ?? "—"}</>;
    case "host": return <>{row.host}</>;
    default: return <>{num(row[k])}</>;
  }
}

/** 全部站点: every site side by side; a row opens that site's overview. */
export function PortfolioPage({ rev, onOpen }: { rev: number | string; onOpen: (siteId: number, days: number) => void }) {
  const [days, setDays] = useQueryState("portfolio.days", 28, true);
  const [pf, setPf] = useState<Portfolio | null>(null);
  const [err, setErr] = useState("");
  const [sort, setSort] = useQueryState<PortfolioSort>("sort", { key: "clicks", desc: true });

  useEffect(() => {
    let live = true;
    api.portfolio(days).then((p) => { if (live) { setPf(p); setErr(""); } }).catch((e) => {
      if (!live) return;
      setErr(errText(e));
      setPf((cur) => (cur && !otherPeriod(cur.days, days) ? cur : null));
    });
    return () => { live = false; };
  }, [days, rev]);

  const rows = useMemo(() => sortRows(pf?.rows ?? [], sort), [pf, sort]);
  const sum = useMemo(() => totals(pf?.rows ?? []), [pf]);
  const skipped = useMemo(() => skippedSites(pf?.rows ?? []), [pf]);
  const stale = otherPeriod(pf?.days, days);

  return (
    <>
      <div className="toolbar">
        <span>全部站点 <span className="mono">{pf ? pf.rows.length : "…"}</span></span>
        <span className="grow" />
        <div className="seg">
          {[7, 28, 90].map((d) => <button key={d} className={d === days ? "on" : ""} onClick={() => setDays(d)}>{d}d</button>)}
        </div>
      </div>
      <div className="content">
        {err && <p className="error kw-msg">{err}</p>}
        {pf && pf.rows.length === 0 && <div className="empty">还没有站点。</div>}
        {pf && pf.rows.length > 0 && (
          <section className={"panel" + (stale ? " stale" : "")}>
            <div className="table-wrap">
            <table className="qtable ptable">
              <thead>
                <tr>
                  {cols.map((c) => (
                    <th key={c.key} className={(c.key === "host" ? "" : "num ") + "sortable" + (sort.key === c.key ? " on" : "")} title={c.title}
                      aria-sort={sort.key === c.key ? (sort.desc ? "descending" : "ascending") : "none"}
                      onClick={() => setSort((s) => nextSort(s, c.key))}>
                      {c.label}{c.src && <span className="mono th-src">{c.src}</span>}
                      {sort.key === c.key && <span className="sort-mark">{sort.desc ? "↓" : "↑"}</span>}
                    </th>
                  ))}
                  <th>数据</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.siteId} className="click" onClick={() => onOpen(r.siteId, pf?.days ?? days)} title={`打开 ${r.host} 的概览`}>
                    {cols.map((c) => {
                      const behind = behindSource(r, c.key);
                      return (
                        <td key={c.key} className={(c.key === "host" ? "" : "num") + (behind ? " behind" : "")} title={behind ? behindText(behind, c.key) : undefined}>
                          <Cell row={r} k={c.key} />
                        </td>
                      );
                    })}
                    <td><div className="p-sources">
                      {r.sources.length === 0 ? <span className="st-warn">未绑定数据源</span> : r.sources.map((s) => (
                        <span key={s.source} className={"mono " + sourceClass(s)} title={s.error || `${s.label}${s.state ? " · " + s.state : ""}${s.newestDay ? " · 数据到 " + s.newestDay : ""}`}>
                          {sourceText(s)}
                        </span>
                      ))}
                    </div></td>
                  </tr>
                ))}
              </tbody>
              <tfoot>
                <tr className="total">
                  <td>{skipped > 0 ? `合计（不含 ${skipped} 个数据落后的站点）` : "合计"}</td>
                  <td className="num">{num(sum.clicks)}<Change cur={sum.clicks} prev={sum.prevClicks} /></td>
                  <td className="num">{num(sum.impressions)}<Change cur={sum.impressions} prev={sum.prevImpressions} /></td>
                  <td className="num">{num(sum.sessions)}</td>
                  <td className="num">{num(sum.bingClicks)}</td>
                  <td className="num">—</td>
                  <td className="num">{num(sum.newUsers)}</td>
                  <td className="num">—</td>
                  <td className="num">{num(sum.errors)}</td>
                  <td className="num">—</td>
                  <td />
                </tr>
              </tfoot>
            </table>
            </div>
            {pf.ends.length > 0 && <p className="src-note">{endsText(pf.ends)}</p>}
            <p className="src-note">
              每个数据源所有站点都截止到同一天往前算 {pf.days} 天，变化和上一个同样长度的时段比较；「—」表示没有绑定或还没有数据。
              某个站点的数据比其他站点落后超过 3 天时，这一项按它自己最新的一天算，显示为灰色，不计入合计。
              合计只加可以相加的数（点击、展示、会话、新增用户、错误），健康分、活跃用户和 5xx 比例不合计。数据都在本机。
            </p>
          </section>
        )}
      </div>
    </>
  );
}
