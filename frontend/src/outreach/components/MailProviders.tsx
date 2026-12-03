import { useState } from "react";
import { t } from "../app/i18n";
import type { V, Work } from "../app/domain";
import { Icon } from "./ui";
import { providerMarks } from "./mailMarks";

type Server = { host: string; port: number; tls: "tls" | "starttls" };
export type MailProvider = {
  id: string;
  name: string;
  /** Address domains that identify the provider; empty for hosted mail on your own domain. */
  domains: string[];
  imap?: Server;
  smtp?: Server;
  /** Where the app password is created, when the provider has a stable page for it. */
  passwordUrl?: string;
  hint: string;
  color: string;
  /** A Simple Icons mark, or short text for providers without one. */
  mark?: string;
  /** Wide marks (Zoho, AOL) are drawn larger to stay legible. */
  markScale?: number;
  text?: string;
  unsupported?: boolean;
};

const tls = (host: string, port: number): Server => ({ host, port, tls: "tls" });

// Same settings as the table in docs/outreach/help/06-mail.md; keep them in sync.
export const mailProviders: MailProvider[] = [
  {
    id: "gmail",
    name: "Gmail",
    domains: ["gmail.com", "googlemail.com"],
    imap: tls("imap.gmail.com", 993),
    smtp: tls("smtp.gmail.com", 465),
    passwordUrl: "https://myaccount.google.com/apppasswords",
    hint: t("Create an app password in your Google Account (needs 2-Step Verification). Google Workspace addresses work too."),
    color: "#EA4335",
    mark: "gmail",
  },
  {
    id: "icloud",
    name: "iCloud",
    domains: ["icloud.com", "me.com", "mac.com"],
    imap: tls("imap.mail.me.com", 993),
    smtp: { host: "smtp.mail.me.com", port: 587, tls: "starttls" },
    passwordUrl: "https://account.apple.com",
    hint: t("Create an app-specific password at account.apple.com → Sign-In and Security."),
    color: "#3693F3",
    mark: "icloud",
  },
  {
    id: "yahoo",
    name: "Yahoo",
    domains: ["yahoo.com", "ymail.com", "rocketmail.com"],
    imap: tls("imap.mail.yahoo.com", 993),
    smtp: tls("smtp.mail.yahoo.com", 465),
    passwordUrl: "https://login.yahoo.com/account/security",
    hint: t("Create an app password under Account security."),
    color: "#6001D2",
    mark: "yahoo",
  },
  {
    id: "aol",
    name: "AOL",
    domains: ["aol.com"],
    imap: tls("imap.aol.com", 993),
    smtp: tls("smtp.aol.com", 465),
    hint: t("Create an app password in AOL Account Security."),
    color: "#1A1A1A",
    mark: "aol",
    markScale: 0.9,
  },
  {
    id: "zoho",
    name: "Zoho Mail",
    domains: ["zoho.com", "zohomail.com"],
    imap: tls("imap.zoho.com", 993),
    smtp: tls("smtp.zoho.com", 465),
    hint: t("Turn on IMAP access in Zoho Mail settings; use an app-specific password if two-factor sign-in is on. Accounts outside the US: use Other mailbox with your region's server, such as imap.zoho.eu."),
    color: "#E42527",
    mark: "zoho",
    markScale: 0.9,
  },
  {
    id: "fastmail",
    name: "Fastmail",
    domains: ["fastmail.com", "fastmail.fm"],
    imap: tls("imap.fastmail.com", 993),
    smtp: tls("smtp.fastmail.com", 465),
    hint: t("Create an app password in Settings → Privacy & Security."),
    color: "#0067B9",
    text: "F",
  },
  {
    id: "outlook",
    name: "Outlook",
    domains: ["outlook.com", "hotmail.com", "live.com", "msn.com"],
    hint: t("Outlook.com, Hotmail and Microsoft 365 only allow OAuth sign-in, which OutreachDex doesn't support yet. Use another mailbox for now."),
    color: "#8a8f98",
    unsupported: true,
  },
];

const domainOf = (email: string) => email.trim().toLowerCase().split("@")[1] || "";
export const providerForEmail = (email: string) => {
  const domain = domainOf(email);
  return domain ? mailProviders.find((p) => p.domains.includes(domain) || (p.id === "yahoo" && domain.startsWith("yahoo."))) : undefined;
};
/** The preset an existing connection was made with, matched by server host. */
export const providerForHost = (host: string) => mailProviders.find((p) => p.imap?.host === host || p.smtp?.host === host);

export function ProviderMark({ provider, size = 28 }: { provider?: MailProvider; size?: number }) {
  if (!provider) {
    return (
      <span className="provider-mark generic" style={{ width: size, height: size }}>
        <Icon name="mail" size={size * 0.55} />
      </span>
    );
  }
  const mark = provider.mark && providerMarks[provider.mark];
  return (
    <span
      className={`provider-mark ${provider.unsupported ? "muted" : ""}`}
      style={{ width: size, height: size, color: provider.color, borderColor: `${provider.color}33` }}
      aria-hidden
    >
      {mark ? (
        <svg viewBox="0 0 24 24" width={size * (provider.markScale || 0.6)} height={size * (provider.markScale || 0.6)} fill="currentColor">
          <path d={mark} />
        </svg>
      ) : provider.text ? (
        <b style={{ fontSize: size * (provider.text.length > 2 ? 0.32 : 0.42) }}>{provider.text}</b>
      ) : (
        <Icon name="mail" size={size * 0.55} />
      )}
    </span>
  );
}

/**
 * Connects a common mailbox from its address and app password: both the incoming (IMAP) and the
 * outgoing (SMTP) connection, with the provider's standard server settings.
 */
export function QuickMailSetup({
  call,
  work,
  refresh,
  openUrl,
  guide,
  manual,
}: {
  call: <T>(action: string, args?: V) => Promise<T>;
  work: Work;
  refresh: () => void;
  openUrl: (url: string) => void;
  guide: () => void;
  /** Shows the full form for any other mailbox. */
  manual: () => void;
}) {
  const [chosen, setChosen] = useState(""),
    [email, setEmail] = useState(""),
    [password, setPassword] = useState(""),
    [senderName, setSenderName] = useState(""),
    [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const detected = providerForEmail(email);
  const provider = mailProviders.find((p) => p.id === chosen);
  const pick = (id: string) => {
    setChosen(id);
    setResult(null);
  };
  const changeEmail = (value: string) => {
    setEmail(value);
    // Typing a known address switches to its provider.
    const found = providerForEmail(value);
    if (found && found.id !== chosen) setChosen(found.id);
  };
  const connect = () =>
    work(t("Saving and verifying mailbox…"), async () => {
      if (!provider || provider.unsupported) return;
      const address = email.trim();
      const imap = provider.imap!,
        smtp = provider.smtp!;
      const name = `${provider.name} · ${address}`;
      try {
        await call("mail.save", {
          kind: "imap",
          input: {
            name,
            connection: { host: imap.host, port: imap.port, tls_mode: imap.tls, username: address, mailbox: "INBOX", proxy: "" },
            password,
            schedule: { enabled: true, interval_minutes: 15 },
            include_attachments: false,
          },
        });
      } catch (e) {
        setResult({ ok: false, text: t("Couldn't sign in to receive mail: {error}", { error: String(e) }) });
        return;
      }
      try {
        await call("mail.save", {
          kind: "smtp",
          input: {
            name,
            password,
            settings: { host: smtp.host, port: smtp.port, username: address, tlsMode: smtp.tls, from: address, fromName: senderName.trim(), proxy: "" },
          },
        });
      } catch (e) {
        setResult({ ok: false, text: t("Incoming mail is connected, but sending failed: {error}. Fix it with Other mailbox → SMTP.", { error: String(e) }) });
        refresh();
        return;
      }
      setPassword("");
      setResult({ ok: true, text: t("{name} is connected for receiving and sending. Mail syncs every 15 minutes.", { name: address }) });
      refresh();
    });
  const ready = !!provider && !provider.unsupported && /^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(email.trim()) && !!password;
  return (
    <div className="quick-mail">
      <div className="provider-grid" role="radiogroup" aria-label={t("Mailbox provider")}>
        {mailProviders.map((p) => (
          <button
            key={p.id}
            role="radio"
            aria-checked={chosen === p.id}
            className={`provider ${chosen === p.id ? "on" : ""} ${p.unsupported ? "unsupported" : ""}`}
            onClick={() => pick(p.id)}
          >
            <ProviderMark provider={p} />
            <span>{p.name}</span>
            {p.unsupported && <small>{t("Not supported yet")}</small>}
          </button>
        ))}
        <button className="provider" onClick={manual}>
          <ProviderMark />
          <span>{t("Other mailbox")}</span>
          <small>{t("Enter servers by hand")}</small>
        </button>
      </div>
      {provider?.unsupported && <p className="caution">{provider.hint}</p>}
      {provider && !provider.unsupported && (
        <div className="quick-mail-form">
          <p className="muted">
            {provider.hint}{" "}
            {provider.passwordUrl && (
              <button className="link" onClick={() => openUrl(provider.passwordUrl!)}>
                {t("Open that page")}
              </button>
            )}
          </p>
          <div className="form-grid">
            <label>
              {t("Email address")}
              <input
                type="email"
                autoComplete="email"
                value={email}
                placeholder={`you@${provider.domains[0]}`}
                onChange={(e) => changeEmail(e.target.value)}
              />
            </label>
            <label>
              {t("App password")}
              <input type="password" autoComplete="off" value={password} onChange={(e) => setPassword(e.target.value)} />
            </label>
            <label>
              {t("Sender name (optional)")}
              <input value={senderName} placeholder={t("Your name")} onChange={(e) => setSenderName(e.target.value)} />
            </label>
          </div>
          {detected && detected.id !== provider.id && (
            <p className="faint small">{t("This looks like a {name} address.", { name: detected.name })}</p>
          )}
          <div className="setting-actions">
            <button className="btn primary" disabled={!ready} onClick={() => void connect()}>
              {t("Connect {name}", { name: provider.name })}
            </button>
            <span className="faint small">
              {t("Sets up receiving and sending with the standard settings.")}{" "}
              <button className="link" onClick={guide}>
                {t("Setup guide")}
              </button>
            </span>
          </div>
          {result && <p className={result.ok ? "ok-text" : "caution"}>{result.text}</p>}
        </div>
      )}
    </div>
  );
}
