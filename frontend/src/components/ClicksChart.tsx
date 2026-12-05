import { useEffect, useId, useRef, useState } from "react";
import { fmtDuration, fmtInt, fmtPct, niceScale } from "../format";
import type { DayPoint } from "../types";

const H = 200;
const M = { l: 48, r: 52, t: 10, b: 24 };

export type ChartUnit = "count" | "pct" | "sec";

function fmtUnit(v: number, unit: ChartUnit, axis = false): string {
  if (unit === "pct") return axis ? `${Math.round(v * 100)}%` : fmtPct(v);
  if (unit === "sec") return fmtDuration(v);
  return fmtInt(v);
}

function scaleFor(values: number[], unit: ChartUnit): { lo: number; hi: number; ticks: number[] } {
  const min = Math.min(...values), max = Math.max(...values);
  if (unit === "pct") {
    const s = niceScale(min * 100, Math.max(max * 100, 10));
    return { lo: s.lo / 100, hi: s.hi / 100, ticks: s.ticks.map((t) => t / 100) };
  }
  return niceScale(min, max);
}

/** Daily values of this period against the one before; the value is
 * DayPoint.clicks (other metrics map into it), label names it for screen readers. */
export function ClicksChart({ cur, prev, label = "每日点击", unit = "count" }: {
  cur: DayPoint[]; prev: DayPoint[]; label?: string; unit?: ChartUnit;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const gradId = useId();
  const [w, setW] = useState(600);
  const [hover, setHover] = useState<number | null>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setW(Math.max(280, el.clientWidth)));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const n = cur.length;
  if (n === 0) return <div className="chart-plot" ref={ref} />;
  const values = [...cur, ...prev].map((d) => d.clicks);
  const { lo, hi, ticks } = scaleFor(values, unit);
  const x = (i: number) => M.l + (n === 1 ? 0 : i / (n - 1)) * (w - M.l - M.r);
  const y = (v: number) => M.t + (1 - (v - lo) / (hi - lo || 1)) * (H - M.t - M.b);
  const path = (a: DayPoint[]) => a.map((d, i) => `${i ? "L" : "M"}${x(i).toFixed(1)},${y(d.clicks).toFixed(1)}`).join("");
  const areaPath = n > 1
    ? `${path(cur)}L${x(n - 1).toFixed(1)},${(H - M.b).toFixed(1)}L${x(0).toFixed(1)},${(H - M.b).toFixed(1)}Z`
    : "";
  const labels = Array.from(new Set([0, Math.round((n - 1) / 4), Math.round((n - 1) / 2), Math.round((3 * (n - 1)) / 4), n - 1]));
  const move = (e: React.MouseEvent<SVGRectElement>) => {
    const r = e.currentTarget.ownerSVGElement!.getBoundingClientRect();
    const i = Math.round(((e.clientX - r.left - M.l) / (w - M.l - M.r)) * (n - 1));
    setHover(Math.max(0, Math.min(n - 1, i)));
  };
  const h = hover;
  const yEndCur = y(cur[n - 1].clicks);
  const yEndPrev = prev[n - 1] ? y(prev[n - 1].clicks) : null;
  let labelCurY = yEndCur;
  let labelPrevY = yEndPrev;
  if (labelPrevY !== null && Math.abs(yEndCur - labelPrevY) < 12) {
    const mid = (yEndCur + labelPrevY) / 2;
    labelCurY = mid - 6;
    labelPrevY = mid + 6;
  }
  const dotIndex = h !== null ? h : n === 1 ? 0 : null;
  return (
    <>
      <div className="chart-plot" ref={ref}>
        <svg width={w} height={H} role="img" aria-label={`${label}：本期与上期`}>
          <defs>
            <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--series-1)" stopOpacity="0.22" />
              <stop offset="100%" stopColor="var(--series-1)" stopOpacity="0.0" />
            </linearGradient>
          </defs>
          {ticks.map((v) => (
            <g key={v}>
              <line className="grid" x1={M.l} x2={w - M.r} y1={y(v)} y2={y(v)} />
              <text className="axis" x={M.l - 8} y={y(v) + 4} textAnchor="end">{fmtUnit(v, unit, true)}</text>
            </g>
          ))}
          {labels.map((i) => <text key={i} className="axis" x={x(i)} y={H - 6} textAnchor="middle">{cur[i].day.slice(5)}</text>)}
          {areaPath && <path d={areaPath} fill={`url(#${gradId})`} />}
          {prev.length > 0 && <path className="ln ln-2" d={path(prev.slice(0, n))} />}
          <path className="ln ln-1" d={path(cur)} />
          <text className="dl" x={x(n - 1) + 8} y={labelCurY + 4}>本期</text>
          {prev[n - 1] && <text className="dl" x={x(n - 1) + 8} y={labelPrevY! + 4}>上期</text>}
          {dotIndex !== null && (
            <>
              {h !== null && <line className="xh" x1={x(h)} x2={x(h)} y1={M.t} y2={H - M.b} />}
              {prev[dotIndex] && <circle className="dot" r={4} cx={x(dotIndex)} cy={y(prev[dotIndex].clicks)} fill="var(--series-2)" />}
              <circle className="dot" r={4} cx={x(dotIndex)} cy={y(cur[dotIndex].clicks)} fill="var(--series-1)" />
            </>
          )}
          <rect x={M.l} y={0} width={Math.max(0, w - M.l - M.r)} height={H} fill="transparent" onMouseMove={move} onMouseLeave={() => setHover(null)} />
        </svg>
        {h !== null && (
          <div className="tip" style={{ left: Math.max(0, Math.min(x(h) + 12, w - 190)) }}>
            <b>{cur[h].day}</b>
            <span><i className="lg" />本期 {fmtUnit(cur[h].clicks, unit)}</span>
            {prev[h] && <span><i className="lg lg-2" />上期 {fmtUnit(prev[h].clicks, unit)}（{prev[h].day}）</span>}
          </div>
        )}
      </div>
      <details className="chart-table">
        <summary>查看数据表</summary>
        <table>
          <tbody>
            {cur.map((d, i) => <tr key={d.day}><td>{d.day}</td><td>{fmtUnit(d.clicks, unit)}</td><td>{prev[i]?.day ?? ""}</td><td>{prev[i] ? fmtUnit(prev[i].clicks, unit) : ""}</td></tr>)}
          </tbody>
        </table>
      </details>
    </>
  );
}
