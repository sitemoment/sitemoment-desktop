import { t, locale } from "./i18n";
// Contact pipeline helpers. Stage names, roles and analysis playbooks come from the workspace's
// outreachdex.toml and playbooks/ (see docs/outreach/data-model.md).
export type V = Record<string, any>;
export type Row = { id: number; values: V };
/** The app's one-at-a-time operation runner: true when `fn` ran and finished, false when it
 *  failed (the error banner shows why) or another operation was already running. */
export type Work = (label: string, fn: () => Promise<unknown>) => Promise<boolean>;
export type Role = "open" | "waiting" | "active" | "closed" | "suppressed";
export type Stage = { label: string; role: Role };
export type Playbook = {
  id: string;
  label: string;
  kind: "purpose" | "context";
  creates_drafts: boolean;
  requires_prompt: boolean;
  path: string;
};
export type WorkspaceInfo = {
  config: { template: string; stages: Stage[]; contacts: { campaigns: string[] }; fields: { title: string }[] };
  playbooks: Playbook[];
};

let workspace: WorkspaceInfo | null = null;
/** Called by the app whenever the workspace configuration is (re)loaded. */
export function setWorkspace(info: WorkspaceInfo | null) {
  workspace = info;
}

export const stageList = (): Stage[] => workspace?.config.stages || [];
export const stages = () => stageList().map((s) => s.label);
export const roleOf = (label: string): Role | undefined => stageList().find((s) => s.label === label)?.role;
const roleTones: Record<Role, string> = { open: "gray", waiting: "amber", active: "green", closed: "gray", suppressed: "red" };
export function stageTone(label: string) {
  const role = roleOf(label);
  if (!role) return "gray";
  // Later active stages ("in progress") read differently from the first ("replied").
  if (role === "active" && stageList().find((s) => s.role === "active")?.label !== label) return "violet";
  return roleTones[role];
}
const inactive = (label: string) => ["closed", "suppressed"].includes(roleOf(label) || "");
export const purposes = () => (workspace?.playbooks || []).filter((p) => p.kind === "purpose");
export const contexts = () => (workspace?.playbooks || []).filter((p) => p.kind === "context");
const time = (value: unknown) => Date.parse(String(value || "")) || 0;

/** Our last message is older than the follow-up window and has no reply. */
export function isStale(row: Row, followupDays = 7) {
  const sent = time(row.values["Last contacted"]);
  const reply = time(row.values["Last reply"]);
  return (
    !inactive(row.values.Stage) &&
    sent > 0 &&
    sent > reply &&
    Date.now() - sent > followupDays * 86400000
  );
}

/** A date as YYYY-MM-DD in this computer's time zone (default: today). Follow-up dates are local
 *  days, so "today" must not be the UTC date, which is still yesterday on an Asian morning. */
export function localDate(at: Date = new Date()) {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${at.getFullYear()}-${pad(at.getMonth() + 1)}-${pad(at.getDate())}`;
}

/** A follow-up date was scheduled and has come. */
export function isDue(row: Row) {
  const due = String(row.values["Follow up"] || "").slice(0, 10);
  return !!due && !inactive(row.values.Stage) && due <= localDate();
}

/** A keep-in-touch cadence is set, nothing is scheduled, and the last touch is older than it. */
export function cadenceDue(row: Row) {
  const days = Number(row.values["Keep in touch"]) || 0;
  if (!days || row.values["Follow up"] || inactive(row.values.Stage)) return false;
  const last = lastTouch(row);
  return !last || Date.now() - last > days * 86400000;
}

/** Needs a nudge: a scheduled follow-up or keep-in-touch cadence has come, or our message went
 *  unanswered too long. */
export function needsFollowUp(row: Row, followupDays = 7) {
  return isDue(row) || cadenceDue(row) || isStale(row, followupDays);
}

/** How long a follow-up is overdue, in ms: the most overdue of a scheduled date that has come, a
 *  keep-in-touch cadence that has run out, and an unanswered message past the follow-up window. */
export function followUpOverdue(row: Row, followupDays = 7) {
  const now = Date.now();
  const late: number[] = [];
  if (isDue(row)) late.push(now - new Date(String(row.values["Follow up"]).slice(0, 10) + "T00:00:00").getTime());
  if (cadenceDue(row)) late.push(now - lastTouch(row) - (Number(row.values["Keep in touch"]) || 0) * 86400000);
  if (isStale(row, followupDays)) late.push(now - time(row.values["Last contacted"]) - followupDays * 86400000);
  return late.length ? Math.max(...late) : 0;
}

/** They wrote after our last message. */
export function awaitsReply(row: Row) {
  const sent = time(row.values["Last contacted"]);
  const reply = time(row.values["Last reply"]);
  return !inactive(row.values.Stage) && reply > 0 && reply > sent;
}

/** The person wrote after this draft was created, so it may no longer fit. */
export function draftStale(draft: V, lastReply: unknown) {
  const created = time(draft?.metadata?.created_at);
  return !!created && time(lastReply) > created && !["sent", "discarded"].includes(draft?.metadata?.status);
}

export function lastTouch(row: Row) {
  return Math.max(time(row.values["Last contacted"]), time(row.values["Last reply"]));
}

export function relative(at: number | string | undefined) {
  const value = typeof at === "number" ? at : time(at);
  if (!value) return "";
  const diff = Date.now() - value;
  const minute = 60000,
    hour = 60 * minute,
    day = 24 * hour;
  if (diff < minute) return t("just now");
  if (diff < hour) return t("{n} min ago", { n: Math.floor(diff / minute) });
  if (diff < day) return t("{n} h ago", { n: Math.floor(diff / hour) });
  if (diff < 7 * day) return t("{n} d ago", { n: Math.floor(diff / day) });
  return new Date(value).toLocaleDateString(locale, { month: "numeric", day: "numeric" });
}

// Rows are replaced on every reload, so each row's search text is built once per load.
const searchTexts = new WeakMap<Row, string>();
const searchText = (row: Row) => {
  let text = searchTexts.get(row);
  if (text === undefined) searchTexts.set(row, (text = Object.values(row.values).join(" ").toLowerCase()));
  return text;
};
export const matches = (row: Row, query: string) => {
  const q = query.trim().toLowerCase();
  return !q || searchText(row).includes(q);
};

// Projects. A contact's Campaign is its project (docs/outreach/data-model.md). The page shows one project,
// every project, or the people without one: the project scope, a page preference per workspace.
/** The scope of the people without a project. Not a name a project can have. */
export const NO_PROJECT = "\u0000none";
/** "" is every project. */
export type ProjectScope = string;
export const projectOf = (row: Row | undefined) => String(row?.values.Campaign || "");
/** The person is in the scope. */
export const inScope = (row: Row | undefined, scope: ProjectScope) =>
  !scope || (scope === NO_PROJECT ? !projectOf(row) : projectOf(row) === scope);
/** The workspace's projects: the configuration's campaigns, then other Campaign values contacts have. */
export function projectNames(rows: Row[]) {
  const names = [...(workspace?.config.contacts.campaigns || [])];
  for (const r of rows) {
    const p = projectOf(r);
    if (p && !names.includes(p)) names.push(p);
  }
  return names;
}
/** The scope as context.set and terminal.start take it. */
export function scopeArgs(scope: ProjectScope) {
  if (!scope) return { project_scope: "all" };
  if (scope === NO_PROJECT) return { project_scope: "none" };
  return { project_scope: "project", project: scope };
}
// Clearly different hues, readable as a dot on light and dark backgrounds.
const projectTones = ["#2b7bb9", "#d1495b", "#3d9970", "#7b61ff", "#e09f1f", "#0f9fa8", "#c2459b", "#6b7a8f"];
/** A project's colour, derived from its name: the same wherever and whenever it is shown. Two
 *  projects can share one; their tags still carry their names. */
export function projectColor(name: string) {
  let hash = 2166136261;
  for (const ch of name) hash = Math.imul(hash ^ ch.codePointAt(0)!, 16777619) >>> 0;
  return projectTones[hash % projectTones.length];
}

export type PeopleView = "all" | "reply" | "followup";
/** The people list as the People page shows it, and as J / K step through it on the person page:
 *  filtered by project scope, search, stage and view; the reply and follow-up views most recent first. */
export function peopleInView(rows: Row[], f: { query: string; stage: string; view: PeopleView; stale: (r: Row) => boolean; project?: ProjectScope }) {
  const shown = rows.filter(
    (r) =>
      inScope(r, f.project || "") &&
      matches(r, f.query) &&
      (!f.stage || r.values.Stage === f.stage) &&
      (f.view === "all" || (f.view === "reply" ? awaitsReply(r) : f.stale(r))),
  );
  return f.view === "all" ? shown : shown.sort((a, b) => lastTouch(b) - lastTouch(a));
}
