// The outreach module (外联, formerly the OutreachDex app): a page of each site in SiteMoment's
// window. It loads on first use (App.tsx imports it lazily) and then stays mounted, hidden while
// another page shows, so editors and Agent terminals keep running.
import { useEffect, useState } from "react";
import "./app/prefs";
import { App, type OutreachPage, type OutreachSite, type OutreachState } from "./app/App";

export type { OutreachPage, OutreachState };
import { outreachStatus } from "./app/native";
import { locale } from "./app/i18n";
import "./styles/theme.css";
import "./styles/app.css";

type Status = { available: boolean; reason: string };

/** `site` opens that domain's isolated outreach workspace (<DataDir>/sites/<host>/outreach); null opens the global workspace (全部站点). */
export default function OutreachRoot({
  active,
  site,
  onProjectCreated,
  onRootChange,
  request,
  onState,
}: {
  active: boolean;
  site: OutreachSite | null;
  onProjectCreated: (host: string, project: string) => Promise<void>;
  onRootChange?: (root: string) => void;
  request?: { page: OutreachPage; id: number };
  onState?: (state: OutreachState) => void;
}) {
  const [status, setStatus] = useState<Status | null>(null);
  useEffect(() => {
    Promise.resolve(outreachStatus()).then(
      (s) => setStatus(s as Status),
      (e) => setStatus({ available: false, reason: String(e) }),
    );
  }, []);
  if (!status)
    return (
      <div className="toolbar" role="status">
        正在加载外联…
      </div>
    );
  if (!status.available)
    return (
      <main className="outreach-unavailable">
        <h2>外联不可用</h2>
        <p>{status.reason}</p>
      </main>
    );
  return (
    <div className="odx" lang={locale}>
      <App active={active} site={site} onProjectCreated={onProjectCreated} onRootChange={onRootChange} request={request} onState={onState} />
    </div>
  );
}
