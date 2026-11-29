import { change, fmtCompact, fmtInt, fmtPct, posChange, tileDelta, tileSource, tileValue, type Delta } from "../format";
import type { DayPoint, Overview, SearchSource, Tile, Totals } from "../types";

export function Spark({ values }: { values: number[] }) {
  if (values.length < 2) return null;
  const min = Math.min(...values), max = Math.max(...values);
  const pts = values.map((v, i) => `${((i / (values.length - 1)) * 60 + 2).toFixed(1)},${(25 - ((v - min) / (max - min || 1)) * 22).toFixed(1)}`);
  return <svg width="64" height="28" aria-hidden="true"><polyline points={pts.join(" ")} fill="none" stroke="#2c7f8f" strokeWidth="1.5" /></svg>;
}

export function Kpi({ label, src, value, delta, spark, title, onOpen }: {
  label: string; src: string; value: string; delta: Delta; spark?: number[]; title?: string; onOpen?: () => void;
}) {
  const content = <>
      <div className="kpi-label">{label}<span className="mono">{src}</span></div>
      <div className="kpi-value">{value}</div>
      <div className="kpi-foot">
        {delta ? <span className={"delta " + ((delta.good ?? delta.up) ? "up" : "down")}>{delta.up ? "↑" : "↓"} {delta.text}</span> : <span className="delta">—</span>}
        {spark && <Spark values={spark} />}
      </div>
  </>;
  return onOpen ? <button className="kpi kpi-button" title={title} onClick={onOpen}>{content}</button> : <div className="kpi" title={title}>{content}</div>;
}

const ctr = (d: DayPoint) => (d.impressions ? d.clicks / d.impressions : 0);

type Navigation = { onOpenTraffic?: () => void; onOpenSearch?: (source: SearchSource) => void };

export function GscKpis({ current: c, previous: p, daily, onOpen }: {
  current: Totals; previous: Totals; daily: DayPoint[]; onOpen?: () => void;
}) {
  const pos = posChange(c.position, p.impressions ? p.position : null);
  return <>
    <Kpi label="点击" src="GSC" value={fmtCompact(c.clicks)} delta={change(c.clicks, p.clicks)} spark={daily.map((d) => d.clicks)} onOpen={onOpen} title={`上期 ${fmtInt(p.clicks)} 点击`} />
    <Kpi label="展示" src="GSC" value={fmtCompact(c.impressions)} delta={change(c.impressions, p.impressions)} spark={daily.map((d) => d.impressions)} onOpen={onOpen} title={`上期 ${fmtInt(p.impressions)} 展示`} />
    <Kpi label="CTR" src="GSC" value={fmtPct(c.ctr)} delta={p.ctr ? { text: `${Math.abs((c.ctr - p.ctr) * 100).toFixed(2)} pt`, up: c.ctr >= p.ctr } : null} spark={daily.map(ctr)} onOpen={onOpen} title={`上期 CTR ${fmtPct(p.ctr)}`} />
    <Kpi label="平均排名" src="GSC" value={c.position ? c.position.toFixed(1) : "—"} delta={pos && { text: pos.text.slice(1), up: pos.up }} onOpen={onOpen} title={`上期平均排名 ${p.impressions ? p.position.toFixed(1) : "—"}`} />
  </>;
}

export function KpiRow({ ov, onOpenTraffic, onOpenSearch }: { ov: Overview } & Navigation) {
  return (
    <div className="kpis">
      <GscKpis {...ov} onOpen={onOpenSearch && (() => onOpenSearch("google"))} />
      {ov.tiles.map((t) => <TileKpi key={t.source + t.label} t={t} onOpen={t.source === "ga" ? onOpenTraffic : t.source === "bing" && onOpenSearch ? () => onOpenSearch("bing") : undefined} />)}
    </div>
  );
}

/** A GA4, Bing or product data tile (the overview and the product page). */
export function TileKpi({ t, onOpen }: { t: Tile; onOpen?: () => void }) {
  return (
    <Kpi label={t.label} src={tileSource(t)} value={tileValue(t)} delta={tileDelta(t)} spark={t.daily} onOpen={onOpen}
      title={`${t.from} 至 ${t.to}，对比上一个同样长度的时段`} />
  );
}

/** The tiles alone: the overview of a site without Search Console data. */
export function TilesRow({ tiles, onOpenTraffic, onOpenSearch }: { tiles: Tile[] } & Navigation) {
  return <div className="kpis">{tiles.map((t) => <TileKpi key={t.source + t.label} t={t} onOpen={t.source === "ga" ? onOpenTraffic : t.source === "bing" && onOpenSearch ? () => onOpenSearch("bing") : undefined} />)}</div>;
}
