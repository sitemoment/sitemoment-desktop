import { change, type Delta } from "./format";
import type { BingTrafficSummary, DayPoint, DayValue, Site, TrafficSummary } from "./types";

/** Adapt sessions to the shared daily chart without changing dates. */
export const trafficPoints = (values: DayValue[]): DayPoint[] => values.map((v) => ({ day: v.day, clicks: v.value, impressions: 0 }));

/** A zero baseline has no percentage change; label incoming traffic explicitly. */
export function trafficDelta(current: number, previous: number): Delta {
  if (previous === 0) return current > 0 ? { text: "新增", up: true } : null;
  return change(current, previous);
}

/** Keep failed refreshes only for the same site, binding and period. */
export function keepTraffic(data: TrafficSummary | null, site: Pick<Site, "id" | "gaProperty">, days: number): TrafficSummary | null {
  return data?.siteId === site.id && data.property === site.gaProperty && data.window.days === days ? data : null;
}

export function keepBingTraffic(data: BingTrafficSummary | null, site: Pick<Site, "id" | "bingSite">, days: number): BingTrafficSummary | null {
  return data?.siteId === site.id && data.bingSite === site.bingSite && data.window.days === days ? data : null;
}

