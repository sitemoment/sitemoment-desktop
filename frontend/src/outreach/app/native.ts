// The desktop host, over Wails v3: the Go services and the window, dialog, clipboard and event
// runtime, behind a small command table (`invoke`) the pages call. The outreach module (外联)
// runs inside SiteMoment's window: its events carry the "outreach:" prefix (outreach.go), and
// closing the window goes through SiteMoment's close request (closeGuard.ts).
import { Clipboard, Dialogs, Events } from "@wailsio/runtime";
import { AppService, SystemService } from "../../../bindings/github.com/sitemoment/sitemoment-desktop/internal/outreach/services";
import { setCloseGuard } from "../../closeGuard";
import { t } from "./i18n";

// Host errors reach the page as text: the banner shows the sentence.
const text = (error: unknown) => {
  if (error instanceof Error) return error.message;
  return String(error);
};

type Args = Record<string, unknown>;
const str = (v: unknown) => (typeof v === "string" ? v : "");

// An action may wait on an open editor, whose answer (DocumentService.Reply) and file writes are
// calls of their own. Over HTTP/1.1 (server mode, and any host transport with a per-origin
// connection limit) actions holding every connection would leave the editor no way to answer, so
// at most four run at once; editor answers and file calls never queue behind them.
const actionSlots = 4;
let running = 0;
const waiting: (() => void)[] = [];
async function limited<T>(run: () => Promise<T>): Promise<T> {
  // A finished call hands its slot straight to the next waiter (running stays the same), so a
  // new call can't take it in between and push the count past the limit.
  if (running >= actionSlots) await new Promise<void>((resolve) => waiting.push(resolve));
  else running++;
  try {
    return await run();
  } finally {
    const next = waiting.shift();
    if (next) next();
    else running--;
  }
}

const commands: Record<string, (a: Args) => Promise<unknown>> = {
  app_call: (a) => limited(() => AppService.Call(str(a.root), str(a.action), (a.args as Args) ?? {})),
  workspace_open: (a) => AppService.OpenWorkspace(str(a.path), Boolean(a.create), str(a.template)),
  workspace_open_default: () => AppService.OpenDefaultWorkspace(),
  workspace_open_site: (a) => AppService.OpenSiteWorkspace(str(a.host), Array.isArray(a.projects) ? (a.projects as string[]) : []),
  workspace_reveal: (a) => SystemService.RevealWorkspace(str(a.root)),
  open_external: (a) => SystemService.OpenExternal(str(a.root), str(a.url), str(a.path)),
  clipboard_write: (a) => Clipboard.SetText(str(a.text)),
  app_version: () => SystemService.AppVersion(),
};

export async function invoke<T = unknown>(command: string, args: Args = {}): Promise<T> {
  const run = commands[command];
  if (!run) throw `Unknown host command: ${command}`;
  try {
    return (await run(args)) as T;
  } catch (error) {
    throw text(error);
  }
}

const outreachEvent = "outreach:";

/** Subscribes to a host event; resolves to the function that unsubscribes. */
export async function listen<T>(name: string, handler: (event: { payload: T }) => void): Promise<() => void> {
  return Events.On(outreachEvent + name, (event) => handler({ payload: event.data as T }));
}

type ConfirmOptions = { title?: string; kind?: "info" | "warning" | "error"; okLabel?: string; cancelLabel?: string };

export async function confirm(message: string, options: ConfirmOptions = {}): Promise<boolean> {
  const ok = options.okLabel || t("OK");
  const ask = options.kind === "warning" ? Dialogs.Warning : Dialogs.Question;
  const answer = await ask({
    Title: options.title || "SiteMoment",
    Message: message,
    Buttons: [
      { Label: options.cancelLabel || t("Cancel"), IsCancel: true },
      { Label: ok, IsDefault: true },
    ],
  });
  return answer === ok;
}

type Filter = { name: string; extensions: string[] };
const filters = (list?: Filter[]) => list?.map((f) => ({ DisplayName: f.name, Pattern: f.extensions.map((e) => `*.${e}`).join(";") }));

/** Asks for a file or folder; null when the person cancels. */
export async function open(options: { directory?: boolean; multiple?: boolean; title?: string; filters?: Filter[] }): Promise<string | string[] | null> {
  const picked = await Dialogs.OpenFile({
    Title: options.title,
    CanChooseDirectories: Boolean(options.directory),
    CanChooseFiles: !options.directory,
    CanCreateDirectories: true,
    AllowsMultipleSelection: Boolean(options.multiple),
    Filters: filters(options.filters),
  });
  if (Array.isArray(picked)) return picked.length ? picked : null;
  return picked || null;
}

/** Asks where to save; null when the person cancels. */
export async function save(options: { title?: string; defaultPath?: string; filters?: Filter[] }): Promise<string | null> {
  const picked = await Dialogs.SaveFile({ Title: options.title, Filename: options.defaultPath, CanCreateDirectories: true, Filters: filters(options.filters) });
  return picked || null;
}

/** The window: the page decides whether it may close; SiteMoment asks it through closeGuard.ts. */
export function getCurrentWindow() {
  return {
    onCloseRequested: async (handler: (event: { preventDefault: () => void }) => void | Promise<void>) =>
      setCloseGuard(() => handler({ preventDefault: () => {} })),
    destroy: () => SystemService.QuitApp(),
  };
}

/** The kit editors the host serves, by kit id: where each one's package is. */
let kits: Promise<Record<string, { id: string; url: string }>> | undefined;
/** Whether outreach can run in this build (the Kition kits ship for macOS only), and why not. */
export const outreachStatus = () => AppService.Status();

export const kitPackages = () => (kits ??= AppService.Kits() as Promise<Record<string, { id: string; url: string }>>);

// The web view's console isn't visible in the app: errors go to the app's log.
const report = (level: string, message: string) => void SystemService.Log(level, message).catch(() => {});
window.addEventListener("error", (e) => report("error", `${e.message} (${e.filename}:${e.lineno})`));
window.addEventListener("unhandledrejection", (e) => report("error", `unhandled rejection: ${text(e.reason)}`));
