import { invoke, confirm } from "../app/native";
import { useCallback, useEffect, useRef, useState } from "react";
import { ProviderMark, QuickMailSetup, providerForHost } from "../components/MailProviders";
import { Icon, Tag, type Assistants } from "../components/ui";
import { appVersion } from "../app/updates";
import { copyText } from "../app/clipboard";
import { SystemService } from "../../../bindings/github.com/sitemoment/sitemoment-desktop/internal/outreach/services";
import { setPrefs, usePrefs } from "../app/prefs";
import type { V, Work } from "../app/domain";
import { t, lang, languages, setLang, type Lang } from "../app/i18n";
import { saveEditors } from "../kits/TableEditor";

type Call = <T>(action: string, args?: V) => Promise<T>;

export function SettingsPage({
  root,
  visible,
  version,
  config: savedConfig,
  agents,
  accounts,
  mailGuide,
  call,
  work,
  refresh,
  save,
  fail,
  notify,
}: {
  root: string;
  /** Settings stay mounted while hidden; this says whether they are on screen. */
  visible: boolean;
  version: number;
  /** The saved settings; edits stay here until `save` succeeds. */
  config: V;
  agents: Assistants;
  accounts: V;
  /** Opens the mailbox setup guide in Help. */
  mailGuide: () => void;
  call: Call;
  work: Work;
  refresh: () => void;
  /** Saves these settings; resolves true once they are saved. */
  save: (config: V) => Promise<boolean>;
  fail: (message: string) => void;
  notify: (message: string) => void;
}) {
  const prefs = usePrefs();
  // Unsaved edits (null: none); the rest of the app keeps using the saved settings until Save.
  const [edited, setEdited] = useState<V | null>(null);
  const config = edited ?? savedConfig;
  const setConfig = setEdited;
  return (
    <div className="settings">
      <section className="settings-section">
        <header>
          <h2>{t("Appearance")}</h2>
          <p>{t("Light follows Attio, dark follows Linear. Mix any density with any theme.")}</p>
        </header>
        <div className="setting-row">
          <span className="lab">{t("Theme")}</span>
          <div className="seg">
            {(
              [
                ["system", t("System")],
                ["light", t("Light")],
                ["dark", t("Dark")],
              ] as const
            ).map(([key, label]) => (
              <button key={key} className={prefs.theme === key ? "on" : ""} aria-pressed={prefs.theme === key} onClick={() => setPrefs({ theme: key })}>
                <Icon name={key === "dark" ? "moon" : key === "light" ? "sun" : "settings"} size={14} />
                {label}
              </button>
            ))}
          </div>
        </div>
        <div className="setting-row">
          <span className="lab">{t("Density")}</span>
          <div className="seg">
            {(
              [
                ["comfortable", t("Comfortable")],
                ["compact", t("Compact")],
              ] as const
            ).map(([key, label]) => (
              <button key={key} className={prefs.density === key ? "on" : ""} aria-pressed={prefs.density === key} onClick={() => setPrefs({ density: key })}>
                {label}
              </button>
            ))}
          </div>
        </div>
        <div className="setting-row">
          <span className="lab">{t("Language")}</span>
          <select
            aria-label={t("Interface language")}
            value={lang}
            onChange={(e) => {
              const next = e.target.value as Lang;
              void saveEditors()
                .catch(() => {})
                .then(() => setLang(next));
            }}
          >
            {languages.map(([code, name]) => (
              <option key={code} value={code}>
                {name}
              </option>
            ))}
          </select>
          <span className="muted">{t("The window reloads after switching; open documents are saved first.")}</span>
        </div>
      </section>

      <section className="settings-section">
        <header>
          <h2>{t("Outreach")}</h2>
        </header>
        <div className="setting-row">
          <span className="lab">{t("Follow-up reminder")}</span>
          <input
            className="num"
            type="number"
            min="1"
            value={config.followupDays || 7}
            onChange={(e) => setConfig({ ...config, followupDays: Math.max(1, Number(e.target.value)) })}
          />
          <span className="muted">{t("days without a reply → mark for follow-up")}</span>
        </div>
        <label className="setting-row check">
          <input type="checkbox" aria-label={t("Pause all sending")} checked={!!config.sendingPaused} onChange={(e) => setConfig({ ...config, sendingPaused: e.target.checked })} />
          {t("Pause all sending (email sends and “Mark as sent” are refused; drafts can still be edited and approved)")}
        </label>
        <div className="setting-actions">
          <button className="btn primary" disabled={!edited} onClick={() => void save(config).then((ok) => ok && setEdited(null))}>
            {t("Save settings")}
          </button>
          {edited && <span className="faint small">{t("Unsaved changes")}</span>}
          <span className="faint small">{t("Table AI fields use your Claude Code in a one-off session without tools.")}</span>
        </div>
      </section>

      <ClaudeCode />

      {root && <MailSettings key={root} root={root} accounts={accounts} call={call} work={work} refresh={refresh} guide={mailGuide} fail={fail} />}

      <Version />

      {root && <Preferences key={`p-${root}`} call={call} work={work} version={version} visible={visible} />}
    </div>
  );
}

/** preferences.md: how the owner wants messages written; every analysis and draft reads it. */
function Preferences({ call, work, version, visible }: { call: Call; work: Work; version: number; visible: boolean }) {
  // `text` is what the textarea shows, `saved` the file as last loaded or saved (null until loaded).
  const [text, setText] = useState<string | null>(null);
  const [saved, setSaved] = useState<string | null>(null);
  const [error, setError] = useState("");
  const dirty = text !== null && text !== saved;
  const dirtyRef = useRef(dirty);
  dirtyRef.current = dirty;
  // Preferences also change elsewhere (“Remember” in a draft, the Agent): reload them when the
  // workspace changes or Settings are shown again, unless there are edits here.
  const load = useCallback(() => {
    setError("");
    return call<V>("preferences.get")
      .then((r) => {
        if (dirtyRef.current) return;
        setText(r.text || "");
        setSaved(r.text || "");
      })
      .catch((e) => setError(String(e)));
  }, [call]);
  useEffect(() => {
    if (!dirtyRef.current) void load();
  }, [load, version, visible]);
  return (
    <section className="settings-section">
      <header>
        <h2>{t("Writing preferences")}</h2>
        <p>{t("Your tone, length, forms of address, things to avoid, and so on. The assistant follows them when analyzing and drafting. Saved in the workspace's preferences.md; you can also “Remember a writing preference” while reviewing a draft.")}</p>
      </header>
      <textarea
        aria-label={t("Writing preferences content")}
        rows={8}
        value={text ?? ""}
        disabled={saved === null}
        placeholder={t("- Skip the small talk; state the purpose up front\n- Keep messages under 100 words\n- No exclamation marks or buzzwords like “synergy”")}
        onChange={(e) => setText(e.target.value)}
      />
      {error && (
        <p className="inline-error">
          {t(error)}{" "}
          <button className="link" onClick={() => void load()}>
            {t("Try again")}
          </button>
        </p>
      )}
      <div className="setting-actions">
        <button
          className="btn primary"
          disabled={!dirty}
          onClick={() =>
            void work(t("Saving writing preferences…"), async () => {
              // Don't silently replace a preference remembered since these were loaded.
              const current = (await call<V>("preferences.get")).text || "";
              if (
                current !== saved &&
                !(await confirm(t("Writing preferences changed since you opened them, for example a preference remembered from a draft. Replace them with your version?"), {
                  title: t("Writing preferences"),
                  kind: "warning",
                }))
              )
                return;
              await call("preferences.save", { text });
              setSaved(text || "");
            })
          }
        >
          {t("Save preferences")}
        </button>
        {dirty && <span className="faint small">{t("Unsaved changes")}</span>}
      </div>
    </section>
  );
}

const blank = (kind: string) => ({
  port: kind === "imap" ? 993 : 587,
  tls: kind === "imap" ? "tls" : "starttls",
  interval: 15,
  mailbox: "INBOX",
});

function MailSettings({
  root,
  accounts,
  call,
  work,
  refresh,
  guide,
  fail,
}: {
  root: string;
  accounts: V;
  call: Call;
  work: Work;
  refresh: () => void;
  guide: () => void;
  fail: (message: string) => void;
}) {
  // Common mailboxes are set up from a preset; the full form is for other servers and edits.
  const [manual, setManual] = useState(false);
  const [kind, setKind] = useState("imap"),
    [editing, setEditing] = useState(""),
    [values, setValues] = useState<V>(blank("imap")),
    [result, setResult] = useState("");
  const field = (key: string, label: string, type = "text") => (
    <label key={key}>
      {label}
      <input type={type} value={values[key] || ""} onChange={(e) => setValues({ ...values, [key]: e.target.value })} />
    </label>
  );
  return (
    <section className="settings-section" id="mail-settings">
      <header>
        <h2>{t("Mail accounts")}</h2>
        <p>
          {t("Passwords are kept in the macOS Keychain; each workspace is configured separately.")}{" "}
          <button className="link" onClick={guide}>
            {t("Setup guide: server settings and app passwords")}
          </button>
        </p>
      </header>
      <div className="accounts">
        {["imap", "smtp"].flatMap((k) =>
          accounts[k].map((a: V) => (
            <div className="account" key={a.id}>
              <ProviderMark provider={providerForHost((k === "imap" ? a.connection : a.settings)?.host || "")} size={22} />
              <Tag tone={k === "imap" ? "blue" : "violet"}>{k === "imap" ? t("Incoming") : t("Outgoing")}</Tag>
              <b className="grow">{a.name}</b>
              <button
                className="btn ghost"
                onClick={() => {
                  setManual(true);
                  setKind(k);
                  setEditing(a.id);
                  const v = k === "imap" ? a.connection : a.settings;
                  setValues({
                    ...v,
                    tls: v.tls_mode || v.tlsMode,
                    interval: a.schedule?.interval_minutes || 15,
                    enabled: a.schedule?.enabled,
                    attachments: a.include_attachments,
                    name: a.name,
                  });
                }}
              >
                {t("Edit")}
              </button>
              <button
                className="btn ghost"
                onClick={() =>
                  void work(t("Testing connection…"), async () => {
                    const r = await call<V | null>("mail.test", { kind: k, id: a.id });
                    setResult(
                      r?.ok
                        ? `${a.name}${t(": ")}${t("connected")}${r.latencyMs ? ` (${r.latencyMs} ms)` : ""}`
                        : `${a.name}${t(": ")}${r?.message || t("connection failed; check the settings and try again")}`,
                    );
                  })
                }
              >
                {t("Test")}
              </button>
              <button
                className="btn ghost danger"
                onClick={() =>
                  void work(t("Deleting connection…"), async () => {
                    if (await confirm(t("Delete the connection settings for {name}?", { name: a.name }))) {
                      await call("mail.delete", { kind: k, id: a.id });
                      refresh();
                    }
                  })
                }
              >
                {t("Delete")}
              </button>
            </div>
          )),
        )}
        {!accounts.imap.length && !accounts.smtp.length && <p className="faint">{t("No mailbox connected yet.")}</p>}
        {result && <p className="muted prewrap">{result}</p>}
      </div>
      <div className="setting-row">
        <span className="lab">{t("Add a mailbox")}</span>
      </div>
      {!manual ? (
        <QuickMailSetup
          call={call}
          work={work}
          refresh={refresh}
          guide={guide}
          openUrl={(url) => void invoke("open_external", { root, url }).catch((e) => fail(String(e)))}
          manual={() => setManual(true)}
        />
      ) : (
      <>
      <div className="setting-row">
        <span className="lab">{editing ? t("Edit connection") : t("New connection")}</span>
        <div className="seg">
          {[
            ["imap", t("IMAP · incoming")],
            ["smtp", t("SMTP · outgoing")],
          ].map(([k, label]) => (
            <button
              key={k}
              className={kind === k ? "on" : ""}
              onClick={() => {
                setKind(k);
                setEditing("");
                setValues(blank(k));
              }}
            >
              {label}
            </button>
          ))}
        </div>
        {editing && (
          <button
            className="link"
            onClick={() => {
              setEditing("");
              setValues(blank(kind));
            }}
          >
            {t("Create new instead")}
          </button>
        )}
      </div>
      <div className="form-grid">
        {field("name", t("Connection name"))}
        {field("host", t("Server"))}
        {field("port", t("Port"), "number")}
        {field("username", t("Username"))}
        {field("password", editing ? t("Password (leave blank to keep)") : t("Password / app password"), "password")}
        <label>
          {t("Encryption")}
          <select value={values.tls || "tls"} onChange={(e) => setValues({ ...values, tls: e.target.value })}>
            <option value="tls">TLS</option>
            <option value="starttls">STARTTLS</option>
            <option value="plain">{t("Plain (local testing)")}</option>
          </select>
        </label>
        {field("proxy", t("Proxy URL (optional)"))}
        {kind === "imap" ? (
          <>
            {field("mailbox", t("Folder"))}
            {field("interval", t("Sync interval (minutes)"), "number")}
            <label className="check">
              <input type="checkbox" checked={!!values.enabled} onChange={(e) => setValues({ ...values, enabled: e.target.checked })} />
              {t("Sync automatically")}
            </label>
            <label className="check">
              <input type="checkbox" checked={!!values.attachments} onChange={(e) => setValues({ ...values, attachments: e.target.checked })} />
              {t("Download attachments")}
            </label>
          </>
        ) : (
          <>
            {field("from", t("From address"))}
            {field("fromName", t("Sender name"))}
          </>
        )}
      </div>
      <div className="setting-actions">
        <button
          className="btn primary"
          onClick={() =>
            void work(t("Saving and verifying mailbox…"), async () => {
              const input =
                kind === "imap"
                  ? {
                      name: values.name,
                      connection: {
                        host: values.host,
                        port: Number(values.port),
                        tls_mode: values.tls,
                        username: values.username,
                        mailbox: values.mailbox || "INBOX",
                        proxy: values.proxy || "",
                      },
                      ...(values.password ? { password: values.password } : {}),
                      schedule: { enabled: !!values.enabled, interval_minutes: Number(values.interval || 15) },
                      include_attachments: !!values.attachments,
                    }
                  : {
                      name: values.name,
                      password: values.password,
                      settings: {
                        host: values.host,
                        port: Number(values.port),
                        username: values.username,
                        tlsMode: values.tls,
                        from: values.from,
                        fromName: values.fromName || "",
                        proxy: values.proxy || "",
                      },
                    };
              await call("mail.save", { kind, ...(editing ? { id: editing } : {}), input });
              setValues({ ...values, password: "" });
              setResult(t("Connection saved"));
              refresh();
            })
          }
        >
          {editing ? t("Update connection") : t("Save connection")}
        </button>
        <button
          className="btn ghost"
          onClick={() => {
            setManual(false);
            setEditing("");
            setValues(blank(kind));
          }}
        >
          {t("Back to common mailboxes")}
        </button>
      </div>
      </>
      )}
    </section>
  );
}

/** The Agent is the person's own Claude Code, connected to 外联's MCP tools with one command. */
function ClaudeCode() {
  const [command, setCommand] = useState("");
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    void Promise.resolve(SystemService.MCPCommand()).then(setCommand, () => undefined);
  }, []);
  return (
    <section className="settings-section">
      <header>
        <h2>Claude Code</h2>
        <p>{t("The Agent is your own Claude Code: run this once in a terminal, and Claude Code can read and write 外联's contacts, notes and drafts (it can't send) while SiteMoment is open. The buttons that ask the Agent copy the task for you to paste into Claude Code.")}</p>
      </header>
      <div className="setting-row">
        <code className="grow" style={{ userSelect: "all", wordBreak: "break-all" }}>{command || "…"}</code>
        <button
          className="btn"
          disabled={!command}
          onClick={() =>
            void copyText(command).then(() => {
              setCopied(true);
              setTimeout(() => setCopied(false), 2000);
            })
          }
        >
          {copied ? t("Copied") : t("Copy")}
        </button>
      </div>
    </section>
  );
}

/** The running version; SiteMoment updates itself (设置 → 软件更新). */
function Version() {
  const [version, setVersion] = useState("");
  useEffect(() => {
    void appVersion().then(setVersion, () => undefined);
  }, []);
  return (
    <section className="settings-section">
      <header>
        <h2>{t("Version")}</h2>
        <p>{t("Outreach is part of SiteMoment and updates with it (Settings → Updates).")}</p>
      </header>
      <div className="setting-row">
        <span className="lab">{t("Version")}</span>
        <span>{version || "—"}</span>
      </div>
    </section>
  );
}
