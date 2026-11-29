/** Session scope always follows the current tab; cross-site sessions use id 0. */
export type AgentScope = "site" | "all";
export function scopeSiteId(site: { id: number } | null, scope: AgentScope): number | null {
  return scope === "all" ? 0 : site?.id ?? null;
}
