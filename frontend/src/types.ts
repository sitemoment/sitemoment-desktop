// JSON shapes returned by the Go services (internal/app, internal/store, internal/google, internal/bing).
export interface Account {
  signedIn: boolean; email: string; name: string; avatarUrl: string; plan: string;
  creditsMonth: string; creditsUsed: number; creditsLimit: number;
}
export interface Site {
  id: number; host: string; name: string; googleAccount: string; gscProperty: string;
  gaAccount: string; gaProperty: string; bingAccount: string; bingSite: string;
  /** MXDP API base (".../mxdp/v1"), "" when the site has no product data source. */
  mxdpBase: string;
  cfAccount?: string; cfZoneId?: string; cfZoneName?: string;
  repoPath?: string;
  createdAt: number;
}
export interface Connection { kind: string; account: string; createdAt: number }
export interface Property { siteUrl: string; permissionLevel: string }
export interface GAProperty { property: string; displayName: string; account: string; accountName: string }
export interface BingSite { url: string; verified: boolean }
export interface Totals { clicks: number; impressions: number; ctr: number; position: number }
export interface DayPoint { day: string; clicks: number; impressions: number }
export interface QueryStat { query: string; clicks: number; impressions: number; position: number; prevPosition: number | null }
/** A GA4, Bing or product data KPI. unit "pct" is a 0–1 ratio, "sec" is seconds; lowerBetter
 * marks errors and 5xx (a drop is good); noPrevious: nothing to compare with. */
export type TileMetric = "sessions" | "avgEngagementSeconds" | "bingClicks" | "newUsers" | "activeUsers" | "errors" | "rate5xx";
export interface Tile {
  source: "ga" | "bing" | "mxdp"; metric: TileMetric; label: string; from: string; to: string; current: number; previous: number; daily: number[];
  unit?: "pct" | "sec"; lowerBetter?: boolean; noPrevious?: boolean;
}
export interface Overview {
  site: Site; synced: boolean; days: number; from: string; to: string; prevFrom: string; prevTo: string;
  current: Totals; previous: Totals; daily: DayPoint[]; prevDaily: DayPoint[]; queries: QueryStat[]; tiles: Tile[];
}
/** One bound source of a site on the 全部站点 page. */
/** behind: this site's newestDay is more than 3 days before the latest site's,
 * so its numbers of the source end at newestDay and are left out of the totals. */
export interface PortfolioSource {
  source: SourceProgress["source"]; label: string; state: SliceProgress["state"] | ""; error?: string; newestDay: string; behind: boolean;
}
/** The day every site's numbers of a source end at (except behind sites). */
export interface PortfolioEnd { source: SourceProgress["source"]; label: string; day: string }
/** One site on the 全部站点 page; null: the source is not bound or has no data. */
export interface PortfolioRow {
  siteId: number; host: string;
  clicks: number | null; prevClicks: number | null; impressions: number | null; prevImpressions: number | null;
  sessions: number | null; avgEngagementSeconds?: number | null; engagementRate?: number | null; bingClicks: number | null; health: number | null;
  newUsers: number | null; activeUsers: number | null; errors: number | null; rate5xx: number | null;
  sources: PortfolioSource[];
}
export interface Portfolio { days: number; ends: PortfolioEnd[]; rows: PortfolioRow[] }
export interface SyncStatus { remaining?: number; nextBackfillAt?: number; siteId: number; state: "running" | "done" | "failed" | "stopped"; error?: string; requests: number; at: number }
export interface SyncProgress { siteId: number; slice: string; day: string; done: number; total: number }

/** One source's (gsc/ga/bing) one locally kept slice's coverage, from SyncService.Progress. */
export interface SliceProgress {
  slice: string; label: string; daysCovered: number; daysInRange: number; newestDay?: string; lastFetched?: number;
  state: "同步中" | "回填中" | "已完成" | "已暂停" | "失败";
}
/** One site's one data source's progress, from SyncService.Progress. */
export interface SourceProgress {
  source: "gsc" | "ga" | "bing" | "mxdp"; label: string; state: SliceProgress["state"]; error?: string; nextBackfillAt?: number;
  slices?: SliceProgress[] | null;
}
/** One site's whole sync progress table row, from SyncService.Progress. */
export interface SiteProgress { siteId: number; host: string; sources: SourceProgress[] | null }
export interface Info { version: string; dataDir: string; dbBytes: number }
export type KeywordKind = "target" | "found" | "scene";
export interface Metric { value: number | null; source: "" | "bing" | "sitemoment" | "webcafe"; at: number }
export interface Keyword {
  id: number; siteId: number; keyword: string; kind: KeywordKind; volume: Metric; kd: Metric; cpc: Metric;
  notes: string; createdAt: number; clicks: number; impressions: number; position: number | null;
}
export interface KeywordList { from: string; to: string; keywords: Keyword[] }
export interface FetchResult { failed?: { id: number; keyword: string; error: string }[]; updated: number; skipped: number; credits: number; cached: boolean; source: string }
export interface CloudQuote { tool: string; label: string; keywords: number; maxCredits: number; cached: boolean }

// Agent (internal/agent, app.AgentService).
export type SpendMode = "free_only" | "confirm" | "auto";
export type SessionStatus = "idle" | "running" | "awaiting_confirm";
export interface SessionView {
  id: number; siteId: number; title: string; spendMode: SpendMode; status: SessionStatus; credits: number; updatedAt: number;
}
export interface CardLine { s: "ok" | "warn" | "fail"; t: string }
export interface Card {
  type: "table" | "lines"; title?: string; columns?: unknown[]; rows?: unknown[][]; items?: CardLine[]; note?: string;
}
export type ToolKind = "local" | "web" | "collector" | "cloud";
export interface ToolView {
  callId: string; tool: string; label: string; kind: ToolKind; status: "running" | "ok" | "error" | "declined";
  cached: boolean; credits: number; card?: Card | null; error?: string; ms: number;
}
export interface Item {
  kind: "user" | "answer" | "note" | "tool" | "error" | "stopped"; turn: number; text?: string; tool?: ToolView | null; at: number;
}
export interface PendingCall { callId: string; tool: string; label: string; maxCredits: number }
export interface Pending { calls: PendingCall[]; totalMax: number }
export interface Transcript { session: SessionView; items: Item[]; pending: Pending | null }
/** Payload of the "agent:event" event. */
export type AgentEvent = { sessionId: number; turn: number } & (
  | { type: "turn_started" }
  | { type: "text"; delta: string }
  | { type: "note"; content: string }
  | { type: "tool_started"; tool: ToolView }
  | { type: "tool_finished"; tool: ToolView }
  | { type: "confirm_needed"; pending: Pending }
  | { type: "message"; content: string }
  | { type: "error"; message: string }
  | { type: "stopped"; content: string }
  | { type: "turn_finished"; status: SessionStatus; credits: number }
);

// AI model settings (app.ModelService).
export type Provider = "hosted" | "openai" | "anthropic";
export interface ModelSettings {
  provider: Provider; hostedModel: string; openaiBaseUrl: string; openaiModel: string; anthropicModel: string;
  openaiKeySet: boolean; anthropicKeySet: boolean; label: string;
}

// Collectors (internal/collect, app.CollectorService).
export interface CollectorView {
  id: string; name: string; tool: string; version: string; hosts: string[];
  // sha is the collector package's sha256 (Collector.SHA); Approve must be
  // called with exactly this version, hosts and sha, since that is what
  // the Collectors page showed the user before they approved it.
  sha: string; builtin: boolean;
  status: "enabled" | "needs_approval" | "invalid"; error: string; dailyLimit: number; cacheHours: number; minGapSeconds: number;
}
export interface RunView {
  humanDeadline?: number;
  id: number; collector: string; input: string; status: "running" | "need_human" | "ok" | "error" | "cancelled";
  error: string; createdAt: number; finishedAt: number;
}
export interface DayCount { collector: string; name: string; count: number; limit: number }
export interface CollectorStats { running: number; queued: number; today: DayCount[] }

// Health checks, tasks, reports and notices (internal/health, internal/tasks, internal/report; app.HealthService…).
export type Severity = "p0" | "p1" | "p2";
export interface Crawl {
  id: number; siteId: number; origin: "schedule" | "manual"; status: "running" | "done" | "failed"; startedAt: number; finishedAt: number;
  pages: number; okPages: number; score: number; p0: number; p1: number; p2: number; summary: string; error: string;
}
export interface Issue { crawlId: number; code: string; severity: Severity; title: string; detail: string; count: number; urls: string[]; new: boolean }
export interface GSCWindow { from: string; to: string; prevFrom: string; prevTo: string; clicks: number; impressions: number; prevClicks: number; prevImpressions: number }
export interface HealthSummary {
  host: string; pages: number; ok: number; sitemapUrls: number; truncated: boolean; disallowed: number; rechecked: number;
  gsc?: GSCWindow | null; inspected: number; inspectNote?: string;
}
export interface HealthView {
  latest: Crawl | null; summary: HealthSummary; issues: Issue[]; last: Crawl | null; history: Crawl[]; running: boolean;
}
export interface SiteHealth { siteId: number; crawlId: number; score: number; p0: number; p1: number; p2: number; checkedAt: number }
/** Payload of the "health:status" event. */
export interface HealthStatus { siteId: number; state: "running" | "done" | "failed"; crawlId?: number; score?: number; error?: string }
export type PageFilter = "all" | "error" | "noindex" | "redirect" | "not_indexed";
export interface PageRow {
  url: string; finalUrl: string; status: number; ok: boolean; title: string; canonical: string; noindex: boolean; inSitemap: boolean; error: string;
  firstSeen: number; lastSeen: number; lastOk: number; indexVerdict: string; indexCoverage: string; indexCheckedAt: number;
}
export interface PageList { pages: PageRow[]; total: number }
export type TaskStatus = "proposed" | "open" | "passed" | "failed" | "dismissed";
export interface Outcome { state: "pass" | "unmet" | "pending"; current?: number | null; baseline?: number | null; note: string; at: number }
export interface TaskView {
  id: number; siteId: number; sessionId: number; title: string; detail: string; status: TaskStatus; days: number;
  createdAt: number; startedAt: number; dueAt: number; checkedAt: number; doneAt: number;
  labels: string[]; outcomes: Outcome[];
}
export interface Report { id: number; siteId: number; origin: "weekly" | "manual"; from: string; to: string; title: string; markdown: string; html: string; createdAt: number }
export interface Notice { id: number; siteId: number; kind: string; title: string; body: string; ref: string; read: boolean; createdAt: number }
export interface NoticeList { items: Notice[]; unread: number }

// Software updates (internal/updates.Status).
export type UpdateState = "off" | "idle" | "checking" | "uptodate" | "available" | "downloading" | "verifying" | "installing" | "ready" | "error";
export interface UpdateVersion { version: string; notes: string; url: string; publishedAt: number; size: number }
export interface UpdateStatus {
  current: string; state: UpdateState; reason?: string; latest?: UpdateVersion | null;
  written: number; total: number; stage?: string; error?: string; checkedAt: number; auto: boolean;
}

// Notifications (internal/app.Note, NotifySettings). The Go type's Kind also
// covers "human" and "notice" (a collector needing a CAPTCHA, an M4 notice),
// but those only ever go through Notifier.OS (the OS notification, not the
// "notify" event): the frontend only ever receives "update" and "info" notes
// here, so Toasts' kind union is the narrower one actually seen.
export interface Note { title: string; body: string; kind: "update" | "info" }
export interface NotifySettings { native: boolean; available: boolean; reason?: string }

// Network proxy (internal/netproxy.Status, app.Probe). The app follows the
// system proxy; Settings → 网络代理 only shows it and tests the connection.
export type ProxySource = "system" | "env" | "pac-unsupported" | "direct";
export interface ProxyStatus {
  source: ProxySource; httpProxy: string; httpsProxy: string; socks: string;
  exceptions: string[] | null; pac: string; error: string;
}
export interface Probe { url: string; ok: boolean; status: number; ms: number; via: string; error: string }

// Product data (MXDP; app.ProductService, internal/store/mxdp*.go).
export interface MXDPProduct {
  siteId: number; productId: string; name: string; url: string; description: string; currentRelease: string;
  repository: string; sourceRoot: string; timezone: string; retentionDays: number; scopes: string[]; fetchedAt: number;
}
export interface MXDPCounts { people: number; events: number; errors: number; errorDays: number; requests: number; ai: number }
export interface ProductInfo {
  bound: boolean; base: string; product?: MXDPProduct | null; resources: string[]; counts: MXDPCounts; syncedAt: number;
}
/** The product page's period; empty days mean no product data yet. */
export interface ProductWindow { days: number; from: string; to: string; prevFrom: string; prevTo: string }
export interface DayValue { day: string; value: number }
/** GA4 users are sums of daily counts throughout the traffic page. */
export interface TrafficTotals {
  sessions: number; users: number; engagedSessions: number; engagementRate: number; keyEvents: number;
  bounceRate?: number; engagementSeconds?: number; avgEngagementSeconds?: number; pageViews?: number; viewsPerSession?: number;
}
export interface TrafficRow extends TrafficTotals { key: string; prevSessions: number; share: number }
export interface TrafficSummary {
  siteId: number; property: string; window: ProductWindow; newestDay: string;
  current: TrafficTotals; previous: TrafficTotals; daily: DayValue[]; prevDaily: DayValue[];
  engagementDaily?: DayValue[]; prevEngagementDaily?: DayValue[];
  rateDaily?: DayValue[]; prevRateDaily?: DayValue[];
  viewsDaily?: DayValue[]; prevViewsDaily?: DayValue[];
  landing: TrafficRow[]; channels: TrafficRow[];
}

export interface GrowthQueryItem {
  query: string; clicks: number; prevClicks: number; impressions: number; ctr: number;
  expectedCtr: number; position: number; prevPosition: number | null; estGainClicks: number;
}
export interface GrowthPageItem {
  page: string; title: string; clicks: number; prevClicks: number; impressions: number;
  ctr: number; expectedCtr: number; position: number; estGainClicks: number;
}
export interface LowDwellItem {
  path: string; title: string; sessions: number; prevSessions: number;
  avgEngagementSeconds: number; engagementRate: number; bounceRate: number;
  viewsPerSession: number; keyEvents: number;
}
export interface GrowthAction {
  siteId: number; host: string;
  kind: "decay" | "low_ctr" | "striking" | "low_dwell" | "health";
  priority: "high" | "medium";
  title: string; detail: string; target: string;
  impactScore: number; estGain: number;
  page: "search" | "traffic" | "keywords" | "health";
  agentPrompt: string;
}
export interface SiteGrowth {
  siteId: number; host: string; days: number;
  gscWindow: ProductWindow; gaWindow: ProductWindow;
  striking: GrowthQueryItem[]; lowCtrQueries: GrowthQueryItem[]; lowCtrPages: GrowthPageItem[];
  decliningQueries: GrowthQueryItem[]; decliningPages: GrowthPageItem[];
  lowDwellLandings: LowDwellItem[]; actions: GrowthAction[];
}
export interface TaskConditionInput {
  kind: "keyword_position" | "url_status" | "page_indexed" | "metric";
  keyword?: string; url?: string;
  metric?: "clicks" | "impressions" | "ctr" | "position";
  scope?: "site" | "page" | "query";
  op?: "lt" | "lte" | "gt" | "gte";
  value?: number; window?: number; status?: number;
}
export type SearchSource = "google" | "bing";
export interface PageStat { page: string; clicks: number; impressions: number; ctr: number; position: number; prevClicks: number }
export interface GoogleSearchSummary {
  siteId: number; property: string; window: ProductWindow; newestDay: string;
  current: Totals; previous: Totals; daily: DayPoint[]; prevDaily: DayPoint[]; queries: QueryStat[]; pages: PageStat[];
}
export interface BingTrafficTotals { clicks: number; impressions: number; ctr: number }
export interface BingTrafficRow extends BingTrafficTotals { key: string; position: number; prevImpressions: number }
export interface BingTrafficSummary {
  siteId: number; bingSite: string; window: ProductWindow; newestDay: string; earliestDay: string;
  current: BingTrafficTotals; previous: BingTrafficTotals; daily: DayPoint[]; prevDaily: DayPoint[];
  queries: BingTrafficRow[]; pages: BingTrafficRow[];
}
export interface EventTypeRow { type: string; description: string; events: number; people: number; prevEvents: number; daily: number[] }
export interface ProductSummary {
  info: ProductInfo; window: ProductWindow; tiles: Tile[];
  newDaily: DayValue[]; prevNewDaily: DayValue[]; activeDaily: DayValue[]; prevActiveDaily: DayValue[]; eventTypes: EventTypeRow[];
}
export interface ProductEventRow { id: string; personId: string; type: string; occurredAt: number; day: string; title: string }
export interface ProductEvents { events: ProductEventRow[] }
export interface ProductErrorStat {
  id: string; source: string; level: string; type: string; message: string; file: string; line: number; function: string; route: string;
  firstSeen: number; lastSeen: number; firstRelease: string; lastRelease: string; total: number; recent: number;
}
export interface ProductErrors { window: ProductWindow; release: string; allReleases: boolean; errors: ProductErrorStat[] }
export interface ErrorSample {
  occurredAt: number; release: string; message: string; stack: string; route: string; path: string; status: number;
  platform: string; browser: string; os: string;
}
export interface ProductErrorDetail { error: ProductErrorStat; repository: string; sourceRoot: string; samples: ErrorSample[] }
export interface RequestTotals { total: number; status4xx: number; status5xx: number; routes: number }
export interface RouteStat {
  route: string; total: number; status4xx: number; status5xx: number; rate5xx: number; avgMs: number; p95Ms: number; worstP95Ms: number; maxMs: number;
}
export interface ProductRequests { window: ProductWindow; orderBy: "5xx" | "p95"; totals: RequestTotals; prevTotals: RequestTotals | null; routes: RouteStat[] }
export interface AIStat {
  kind: string; model: string; credential: string; upstreamModel: string; calls: number; failures: number; retried: number; failureRate: number;
  avgMs: number; p95Ms: number; maxMs: number; promptTokens: number; completionTokens: number; images: number;
}
export interface ProductAI { window: ProductWindow; routes: AIStat[] }

export interface PSIOpportunity { id: string; title: string; savingsMs: number; displayValue: string }
export interface PSIReport {
  id: number; siteId: number; url: string; strategy: string; checkedAt: number;
  perfScore: number; seoScore: number;
  lcpMs: number; inpMs: number; cls: number; fcpMs: number; ttfbMs: number;
  cruxLcpMs: number; cruxInpMs: number; cruxCls: number; cruxCategory: string;
  opportunities: PSIOpportunity[]; error: string;
}
export interface PSISummary { siteId: number; strategy: string; reports: PSIReport[] }
export interface CFZone { id: string; name: string; status: string }
export interface CFCountryStat { country: string; requests: number; threats: number }
export interface CFDailyRow {
  siteId: number; day: string; requests: number; cachedRequests: number;
  bytes: number; cachedBytes: number; pageViews: number; uniques: number; threats: number;
  status2xx: number; status3xx: number; status4xx: number; status5xx: number;
  countries: CFCountryStat[];
}
export interface CFTotals {
  requests: number; cachedRequests: number; cacheHitRate: number;
  bytes: number; cachedBytes: number; cachedBytesRate?: number;
  pageViews: number; uniques: number; threats: number;
  status2xx: number; status3xx: number; status4xx: number; status5xx: number;
  rate4xx?: number; rate5xx: number;
}
export interface CFSummary {
  siteId: number; zoneId: string; zoneName: string; days: number; from: string; to: string;
  current: CFTotals; previous: CFTotals; daily: CFDailyRow[]; prevDaily?: CFDailyRow[]; countries: CFCountryStat[];
}
export interface URLInspection {
  siteId: number; host: string; repoPath: string; url: string; path: string; days: number;
  gscClicks: number; gscImpressions: number; gscCtr: number; gscPosition: number;
  gaSessions: number; gaDwellSec: number; gaEngRate: number; gaBounceRate: number; gaKeyEvents: number;
  psi: PSIReport | null;
  crawl: (PageRow & { description?: string; internalLinks?: number }) | null;
  issues: string[];
}
export interface FlywheelDispatch {
  actionKey: string; siteId: number; kind: string; title: string;
  dispatchedAt: number; baselineMetric: number; status: "dispatched" | "verified";
}
export type CLIPermissionMode = "yolo" | "auto" | "manual";
export interface CLIAgentUserConfig {
  enabled?: boolean;
  commandOverride: string;
  extraArgs: string;
}
export interface CLIAgentSettings {
  defaultAgent: string;
  permissionMode: CLIPermissionMode;
  injectContext?: boolean;
  autoInjectMcp: boolean;
  statusDetection: boolean;
  agents: Record<string, CLIAgentUserConfig>;
}
export interface DetectedCLIAgent {
  id: string;
  name: string;
  detectCmd: string;
  description: string;
  installed: boolean;
  binaryPath: string;
  enabled: boolean;
  isDefault: boolean;
  commandOverride: string;
  extraArgs: string;
  previewCommand: string;
  yoloArgs: string;
  autoArgs: string;
  supportsAutoMcp: boolean;
  promptMode: string;
}
export type CLISessionStatus = "working" | "waiting" | "exited";
export interface CLISessionInfo {
  id: string;
  siteId: number;
  agent: string;
  agentName: string;
  title: string;
  cwd: string;
  command: string;
  status: CLISessionStatus;
  exitCode: number;
  error?: string;
  createdAt: number;
  updatedAt: number;
  cols: number;
  rows: number;
}
export interface CLIAgentState {
  settings: CLIAgentSettings;
  agents: DetectedCLIAgent[];
  defaultResolved: string;
  sessions: CLISessionInfo[];
  smCliPath?: string;
}
export interface CLIDataEvent {
  sessionId: string;
  dataB64: string;
  seq: number;
}
export interface CLIBufferSnapshot {
  session: CLISessionInfo;
  dataB64: string;
  seq: number;
}
export interface StartCLIAgentRequest {
  siteId: number;
  agent: string;
  cwd?: string;
  title?: string;
  initialPrompt?: string;
  cols?: number;
  rows?: number;
}
export interface SEOAPIStatus {
  signedIn: boolean;
  plan: string;
  creditsUsed: number;
  creditsLimit: number;
  creditsMonth: string;
  tools: { name: string; label: string; maxCredits: number; enabled: boolean }[];
}
export type SEOAPIBalance = SEOAPIStatus;
export type BacklinkStatus = "todo" | "submitted" | "live" | "skipped";
export interface BacklinkEntry {
  id: string;
  rank: number;
  name: string;
  domain: string;
  dr: number;
  tier: number;
  linkType: string;
  cost: string;
  category: string;
  submitUrl: string;
  tip: string;
  custom: boolean;
  status: BacklinkStatus;
  listingUrl: string;
  submittedAt: number;
  updatedAt: number;
  notes: string;
  checkHttp: number;
  checkFound: boolean;
  checkRel: string;
  checkAnchor: string;
  checkError: string;
  checkedAt: number;
}
export interface SubmissionKit {
  productName: string;
  siteUrl: string;
  tagline: string;
  shortDescription: string;
  longDescription: string;
  categories: string;
  contactEmail: string;
  pricing: string;
  logoUrl: string;
}
export interface BacklinkSummary {
  total: number;
  builtinTotal: number;
  todo: number;
  submitted: number;
  live: number;
  skipped: number;
  verifiedLive: number;
  verifiedFollow: number;
}
export interface SiteBacklinks {
  siteId: number;
  host: string;
  kit: SubmissionKit;
  items: BacklinkEntry[];
  summary: BacklinkSummary;
}
export interface SkillView {
  id: string;
  name: string;
  category: string;
  summary: string;
  tags: string[];
  enabled: boolean;
  hasAuditor: boolean;
  skillMd: string;
  specMd: string;
  installedClaude: boolean;
  installedCodex: boolean;
  installedAntigravity: boolean;
  installedRepo: boolean;
  repoPath: string;
  scriptPath: string;
}
export interface SEOAuditFinding {
  severity: "FAIL" | "WARN" | "PASS";
  category: string;
  scope: string;
  code: string;
  message: string;
}
export interface SEOAuditPageSummary {
  path: string;
  status: number;
  title: string;
  h1Count: number;
  internalLinks: number;
  jsScripts: number;
  jsonLdTypes: string[];
}
export interface SEOAuditReport {
  target: string;
  baseUrl: string;
  mode: string;
  pagesAudited: number;
  counts: { fail: number; warn: number; pass: number };
  pages: SEOAuditPageSummary[];
  findings: SEOAuditFinding[];
}
