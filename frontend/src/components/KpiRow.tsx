import { change, fmtCompact, fmtInt, fmtPct, posChange, tileDelta, tileSource, tileValue, type Delta } from "../format";
import type { DayPoint, Overview, SearchSource, Tile, Totals } from "../types";

export function Spark({ values }: { values: number[] }) {
  if (values.length < 2) return null;
  const min = Math.min(...values), max = Math.max(...values);
  const pts = values.map((v, i) => `${((i / (values.length - 1)) * 60 + 2).toFixed(1)},${(25 - ((v - min) / (max - min || 1)) * 22).toFixed(1)}`);
  const area = `${pts.join(" ")} 62,26 2,26`;
  return (
    <svg width="64" height="28" aria-hidden="true">
      <polygon points={area} fill="rgba(19, 153, 176, 0.14)" />
      <polyline points={pts.join(" ")} fill="none" stroke="var(--series-1)" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

export function Kpi({ label, src, value, delta, spark, title, sub, active, onOpen }: {
  label: string; src: string; value: string; delta: Delta; spark?: number[]; title?: string; sub?: string; active?: boolean; onOpen?: () => void;
}) {
  const content = <>
      <div className="kpi-label">
        <span>{label}</span>
        <span className="kpi-src-wrap">
          <span className="mono">{src}</span>
          {onOpen && <span className="kpi-arrow" aria-hidden="true">↗</span>}
        </span>
      </div>
      <div className="kpi-value">{value}</div>
      {sub && <div className="kpi-sub">{sub}</div>}
      <div className="kpi-foot">
        {delta ? <span className={"delta " + ((delta.good ?? delta.up) ? "up" : "down")}>{delta.up ? "↑" : "↓"} {delta.text}</span> : <span className="delta">—</span>}
        {spark && <Spark values={spark} />}
      </div>
  </>;
  const cls = "kpi" + (onOpen ? " kpi-button" : "") + (active ? " kpi-active" : "");
  return onOpen ? <button className={cls} title={title} onClick={onOpen}>{content}</button> : <div className={cls} title={title}>{content}</div>;
}

const ctr = (d: DayPoint) => (d.impressions ? d.clicks / d.impressions : 0);

type Navigation = {
  onOpenTraffic?: (metric?: "sessions" | "dwell") => void;
  onOpenSearch?: (source: SearchSource, metric?: "clicks" | "impressions") => void;
  onOpenProduct?: (metric?: string) => void;
};

export function GscKpis({ current: c, previous: p, daily, onOpen }: {
  current: Totals; previous: Totals; daily: DayPoint[]; onOpen?: (metric?: "impressions") => void;
}) {
  const pos = posChange(c.position, p.impressions ? p.position : null);
  return <>
    <Kpi label="点击" src="GSC" value={fmtCompact(c.clicks)} delta={change(c.clicks, p.clicks)} spark={daily.map((d) => d.clicks)} onOpen={onOpen && (() => onOpen())} title={`上期 ${fmtInt(p.clicks)} 点击 · 点击查看搜索明细`} />
    <Kpi label="展示" src="GSC" value={fmtCompact(c.impressions)} delta={change(c.impressions, p.impressions)} spark={daily.map((d) => d.impressions)} onOpen={onOpen && (() => onOpen("impressions"))} title={`上期 ${fmtInt(p.impressions)} 展示 · 点击查看展示趋势`} />
    <Kpi label="CTR" src="GSC" value={fmtPct(c.ctr)} delta={p.ctr ? { text: `${Math.abs((c.ctr - p.ctr) * 100).toFixed(2)} pt`, up: c.ctr >= p.ctr } : null} spark={daily.map(ctr)} onOpen={onOpen && (() => onOpen())} title={`上期 CTR ${fmtPct(p.ctr)} · 点击查看查询词与页面 CTR`} />
    <Kpi label="平均排名" src="GSC" value={c.position ? c.position.toFixed(1) : "—"} delta={pos && { text: pos.text.slice(1), up: pos.up }} onOpen={onOpen && (() => onOpen())} title={`上期平均排名 ${p.impressions ? p.position.toFixed(1) : "—"} · 点击查看排名明细`} />
  </>;
}

function tileOpenHandler(t: Tile, { onOpenTraffic, onOpenSearch, onOpenProduct }: Navigation): (() => void) | undefined {
  if (t.source === "ga" && onOpenTraffic) return () => (t.metric === "avgEngagementSeconds" ? onOpenTraffic("dwell") : onOpenTraffic());
  if (t.source === "bing" && onOpenSearch) return () => onOpenSearch("bing");
  if (t.source === "mxdp" && onOpenProduct) return () => onOpenProduct(t.metric);
  return undefined;
}

export function KpiRow({ ov, onOpenTraffic, onOpenSearch, onOpenProduct }: { ov: Overview } & Navigation) {
  const nav = { onOpenTraffic, onOpenSearch, onOpenProduct };
  return (
    <div className="kpis">
      <GscKpis {...ov} onOpen={onOpenSearch && ((m) => (m ? onOpenSearch("google", m) : onOpenSearch("google")))} />
      {ov.tiles.map((t) => <TileKpi key={t.source + t.label} t={t} onOpen={tileOpenHandler(t, nav)} />)}
    </div>
  );
}

/** A GA4, Bing or product data tile (the overview and the product page). */
export function TileKpi({ t, onOpen }: { t: Tile; onOpen?: () => void }) {
  const isDwell = t.metric === "avgEngagementSeconds";
  const sub = isDwell ? "单次访问平均前台停留" : undefined;
  const title = isDwell
    ? `${t.from} 至 ${t.to} · 单次访问平均前台互动时长（切走标签页不计入）· 点击查看趋势与各着陆页明细`
    : `${t.from} 至 ${t.to}，对比上一个同样长度的时段${onOpen ? " · 点击查看明细" : ""}`;
  return (
    <Kpi label={t.label} src={tileSource(t)} value={tileValue(t)} delta={tileDelta(t)} spark={t.daily} sub={sub} onOpen={onOpen} title={title} />
  );
}

/** The tiles alone: the overview of a site without Search Console data. */
export function TilesRow({ tiles, onOpenTraffic, onOpenSearch, onOpenProduct }: { tiles: Tile[] } & Navigation) {
  const nav = { onOpenTraffic, onOpenSearch, onOpenProduct };
  return <div className="kpis">{tiles.map((t) => <TileKpi key={t.source + t.label} t={t} onOpen={tileOpenHandler(t, nav)} />)}</div>;
}
