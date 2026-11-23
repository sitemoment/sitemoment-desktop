/** Which sessions the agent panel shows: the selected site's, or those
 * without a site (全部站点: cross-site analysis, site id 0 on the Go side). */
export type AgentScope = "site" | "all";

const key = "agentScope";

export const loadScope = (get: (k: string) => string | null = (k) => localStorage.getItem(k)): AgentScope => (get(key) === "all" ? "all" : "site");
export const saveScope = (s: AgentScope, set: (k: string, v: string) => void = (k, v) => localStorage.setItem(k, v)) => set(key, s);

/** The site id the sessions are listed and created for: 0 for 全部站点,
 * null while there is no site at all (nothing to analyse yet). */
export function scopeSiteId(site: { id: number } | null, scope: AgentScope): number | null {
  if (!site) return null;
  return scope === "all" ? 0 : site.id;
}
