// ⚙ 设置 → 外联: the outreach module's own settings (appearance, follow-up, sending, the Claude
// Code connection, writing preferences) and its workspace folder. 外联 has no sidebar of its own,
// so they live in the global settings. Loaded lazily with the outreach styles (scoped to .odx).
import { useCallback, useEffect, useState } from "react";
import "./app/prefs";
import { invoke } from "./app/native";
import { locale, t } from "./app/i18n";
import type { V } from "./app/domain";
import { SettingsPage } from "./pages/SettingsPage";
import "./styles/theme.css";
import "./styles/app.css";

export default function OutreachSettingsRoot() {
  const [root, setRoot] = useState("");
  const [config, setConfig] = useState<V>({});
  const [agents, setAgents] = useState<V>({});
  const [version, setVersion] = useState(0);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  useEffect(() => {
    invoke<V>("workspace_open_default").then(
      (info) => setRoot(info.root),
      (e) => setError(String(e)),
    );
  }, []);
  const call = useCallback(<T,>(action: string, args: V = {}) => invoke<T>("app_call", { root, action, args }), [root]);
  const load = useCallback(() => {
    if (!root) return;
    call<V>("settings.get").then(
      (data) => {
        setConfig(data.config);
        setAgents(data.agents);
      },
      (e) => setError(String(e)),
    );
  }, [root, call]);
  useEffect(load, [load]);
  const work = async (label: string, fn: () => Promise<unknown>) => {
    setError("");
    setNotice(label);
    try {
      await fn();
      return true;
    } catch (e) {
      setError(String(e));
      return false;
    } finally {
      setNotice((n) => (n === label ? "" : n));
    }
  };
  return (
    <div className="odx outreach-settings-root" lang={locale}>
      {error && (
        <p className="banner error" role="alert">
          {error}
        </p>
      )}
      {notice && <p className="muted">{notice}</p>}
      {root && (
        <section className="settings-section">
          <header>
            <h2>{t("Workspace")}</h2>
            <p>{t("Contacts, notes, drafts and mail are plain files in SiteMoment's data folder.")}</p>
          </header>
          <div className="setting-row">
            <code className="grow" style={{ userSelect: "all", wordBreak: "break-all" }}>
              {root}
            </code>
            <button className="btn" onClick={() => void invoke("workspace_reveal", { root }).catch((e) => setError(String(e)))}>
              {t("Show in Finder")}
            </button>
          </div>
        </section>
      )}
      {root && (
        <SettingsPage
          root={root}
          visible
          version={version}
          config={config}
          agents={agents}
          accounts={{}}
          mailGuide={() => {}}
          call={call}
          work={work}
          refresh={() => setVersion((v) => v + 1)}
          fail={setError}
          notify={setNotice}
          save={(next) =>
            work(t("Saving settings…"), async () => {
              await call("settings.save", next);
              load();
              setNotice(t("Settings saved"));
            })
          }
        />
      )}
    </div>
  );
}
