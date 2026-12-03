// ⚙ 设置 → 邮箱: the mailboxes 外联 receives from (IMAP) and sends with (SMTP). They are
// SiteMoment-wide, several accounts for every site, so they live in the global settings, not in a
// site's 外联 page. Loaded lazily with the outreach styles (scoped to .odx).
import { useCallback, useEffect, useState } from "react";
import "./app/prefs";
import { invoke } from "./app/native";
import { locale, t } from "./app/i18n";
import type { V } from "./app/domain";
import { MailSettings } from "./pages/SettingsPage";
import { HelpPage, helpArticles } from "./pages/HelpPage";
import "./styles/theme.css";
import "./styles/app.css";

export default function MailSettingsRoot() {
  const [root, setRoot] = useState("");
  const [accounts, setAccounts] = useState<V>({ imap: [], smtp: [] });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [guide, setGuide] = useState(false);
  useEffect(() => {
    invoke<V>("workspace_open_default").then(
      (info) => setRoot(info.root),
      (e) => setError(String(e)),
    );
  }, []);
  const call = useCallback(<T,>(action: string, args: V = {}) => invoke<T>("app_call", { root, action, args }), [root]);
  const refresh = useCallback(() => {
    if (root) void call<V>("mail.accounts").then(setAccounts, (e) => setError(String(e)));
  }, [root, call]);
  useEffect(refresh, [refresh]);
  const work = async (label: string, fn: () => Promise<unknown>) => {
    setBusy(label);
    setError("");
    try {
      await fn();
      return true;
    } catch (e) {
      setError(String(e));
      return false;
    } finally {
      setBusy("");
    }
  };
  return (
    <div className="odx mail-settings-root" lang={locale}>
      {error && (
        <p className="banner error" role="alert">
          {error}
        </p>
      )}
      {busy && <p className="muted">{busy}</p>}
      {root ? (
        <MailSettings root={root} accounts={accounts} call={call} work={work} refresh={refresh} guide={() => setGuide((g) => !g)} fail={setError} />
      ) : (
        !error && <p className="muted">{t("Opening workspace…")}</p>
      )}
      {guide && (
        <article className="settings-section">
          <HelpPage initial={helpArticles.mail} openUrl={(url) => void invoke("open_external", { root, url, path: "" }).catch(() => {})} />
        </article>
      )}
    </div>
  );
}
