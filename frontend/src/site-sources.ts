import type { Site } from "./types";

type Sources = Pick<Site, "gscProperty" | "gaProperty" | "bingSite" | "mxdpBase">;

export const hasSources = (site: Sources): boolean => Boolean(site.gscProperty || site.gaProperty || site.bingSite || site.mxdpBase);

/** Keep the familiar Search Console property, then list every other binding. */
export const sourceNote = (site: Sources): string => [site.gscProperty, site.gaProperty && "GA4", site.bingSite && "Bing", site.mxdpBase && "产品数据"].filter(Boolean).join(" · ") || "未连接数据源";

export const PAUSED_BINDING_NOTE = "已绑定。同步已暂停，到 设置 → 同步 取消暂停后开始同步";
