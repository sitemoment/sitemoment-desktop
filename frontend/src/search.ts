import type { DayPoint, GoogleSearchSummary, SearchSource, Site } from "./types";

/** Default to Google when both are bound; a removed binding falls back. */
export function selectSearchSource(site: Pick<Site, "gscProperty" | "bingSite">, preferred: SearchSource = "google"): SearchSource | null {
  const google = Boolean(site.gscProperty), bing = Boolean(site.bingSite);
  if (preferred === "google" && google || preferred === "bing" && bing) return preferred;
  return google ? "google" : bing ? "bing" : null;
}

/** A failed refresh may retain only the same site, resource and period. */
export function keepGoogleSearch(data: GoogleSearchSummary | null, site: Pick<Site, "id" | "gscProperty">, days: number): GoogleSearchSummary | null {
  return data?.siteId === site.id && data.property === site.gscProperty && data.window.days === days ? data : null;
}

/** Reuse the comparison chart for impressions, retaining zeroes and dates. */
export function searchPoints(values: DayPoint[], metric: "clicks" | "impressions"): DayPoint[] {
  return values.map((v) => ({ ...v, clicks: v[metric] }));
}
