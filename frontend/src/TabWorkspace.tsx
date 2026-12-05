import { useCallback, useEffect, useRef, useState } from "react";
import { AgentPanel } from "./agent/AgentPanel";
import { QueryContext, TabQueryStore, useQueryScroll } from "./query-state";
import { NavigationContext, type BindingSource } from "./navigation";
import { OverviewPage } from "./pages/Overview";
import { SearchPage } from "./pages/Search";
import { TrafficPage } from "./pages/Traffic";
import { ProductPage } from "./pages/Product";
import { KeywordsPage } from "./pages/Keywords";
import { BacklinksPage } from "./pages/Backlinks";
import { HealthPage } from "./pages/Health";
import { SkillsPage } from "./pages/Skills";
import { TasksPage } from "./pages/Tasks";
import { ReportsPage } from "./pages/Reports";
import { PortfolioPage } from "./pages/Portfolio";
import { SiteSettingsPage } from "./pages/SiteSettings";
import type { Page, Tab } from "./tabs";
import type { Account, Site, SyncStatus } from "./types";

function PageTree({
  store,
  page,
  hidden,
  active,
  children,
}: {
  store: TabQueryStore;
  page: Page;
  hidden: boolean;
  active: boolean;
  children: React.ReactNode;
}) {
  const root = useRef<HTMLDivElement>(null);
  useQueryScroll(root, store, page, active);
  return (
    <QueryContext.Provider value={{ store, scope: page }}>
      <div className="page-tree" ref={root} hidden={hidden}>
        {children}
      </div>
    </QueryContext.Provider>
  );
}

export function TabWorkspace({
  tab,
  site,
  active,
  status,
  paused,
  account,
  modelRev,
  agentOpen,
  portfolioRev,
  notice,
  bindingJump,
  onUpdate,
  onChanged,
  onCreditsUsed,
  onOpenSite,
  onGlobalSettings,
}: {
  tab: Tab;
  site: Site | null;
  active: boolean;
  status?: SyncStatus;
  paused: boolean;
  account: Account | null;
  modelRev: number;
  agentOpen: boolean;
  portfolioRev: string;
  bindingJump?: { source: BindingSource; revision: number };
  notice?: { page: Page; id: number; revision: number };
  onUpdate: (id: string, patch: Partial<Tab>) => void;
  onChanged: () => void | Promise<void>;
  onCreditsUsed: () => void;
  onOpenSite: (id: number, days?: number) => void;
  onGlobalSettings: (category: "同步" | "AI 模型" | "CLI Agent") => void;
}) {
  const update = useRef(onUpdate);
  update.current = onUpdate;
  const notifyTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const storeRef = useRef<TabQueryStore>(undefined);
  if (!storeRef.current)
    storeRef.current = new TabQueryStore(tab.view, () => {
      clearTimeout(notifyTimer.current);
      notifyTimer.current = setTimeout(
        () => update.current(tab.id, { view: Object.fromEntries(storeRef.current!) }),
        0,
      );
    });
  const store = storeRef.current;
  useEffect(() => () => clearTimeout(notifyTimer.current), []);
  // An explicit open (Portfolio/notice) can set the date range of an existing tab.
  const previousView = useRef(tab.view);
  useEffect(() => {
    for (const page of ["overview", "search", "traffic"] as const) {
      const key = `${page}.days`;
      if (
        tab.view[key] !== undefined &&
        tab.view[key] !== previousView.current[key] &&
        tab.view[key] !== store.get(key)
      )
        store.set(key, tab.view[key]);
    }
    previousView.current = tab.view;
  }, [tab.view, store]);
  const [visited, setVisited] = useState<Page[]>([tab.page]);
  useEffect(() => {
    setVisited((old) => (old.includes(tab.page) ? old : [...old, tab.page]));
  }, [tab.page]);
  const [agentVisited, setAgentVisited] = useState(agentOpen);
  useEffect(() => {
    if (agentOpen) setAgentVisited(true);
  }, [agentOpen]);
  const [binding, setBinding] = useState<{ source?: BindingSource; jump: number }>({ jump: 0 });
  useEffect(() => {
    if (bindingJump) setBinding({ source: bindingJump.source, jump: bindingJump.revision });
  }, [bindingJump?.revision]);
  const navigate = (page: Page) => onUpdate(tab.id, { page });
  const openBinding = (source: BindingSource) => {
    setBinding((v) => ({ source, jump: v.jump + 1 }));
    navigate("site-settings");
  };
  const openPeriod = (page: Page, days: number) => {
    store.set(`${page}.days`, days);
    navigate(page);
  };
  const onSessionChange = useCallback((sessionId: number | null) => update.current(tab.id, { sessionId }), [tab.id]);
  const pages = visited.includes(tab.page) ? visited : [...visited, tab.page];
  return (
    <div
      className="tab-workspace"
      id={`workspace-${tab.id}`}
      role="tabpanel"
      aria-labelledby={`tab-${tab.id}`}
      hidden={!active}
    >
      <main>
        {/* 外联 is one page for every tab, kept by App.tsx (outreach-area): not part of a tab's tree. */}
        {pages.filter((page) => page !== "outreach").map((page) => (
          <NavigationContext.Provider key={page} value={{ active: active && page === tab.page, openBinding }}>
            <PageTree page={page} store={store} hidden={page !== tab.page} active={active && page === tab.page}>
              {tab.kind === "all" ? (
                <PortfolioPage rev={portfolioRev} onOpen={onOpenSite} />
              ) : !site ? null : page === "search" ? (
                <SearchPage site={site} status={status} paused={paused} onSourceChange={() => {}} />
              ) : page === "traffic" ? (
                <TrafficPage site={site} status={status} paused={paused} />
              ) : page === "product" ? (
                <ProductPage site={site} status={status} paused={paused} onOpenOutreach={() => navigate("outreach")} />
              ) : page === "keywords" ? (
                <KeywordsPage site={site} account={account} onCreditsUsed={onCreditsUsed} />
              ) : page === "backlinks" ? (
                <BacklinksPage site={site} />
              ) : page === "health" ? (
                <HealthPage
                  openRevision={notice?.page === "health" ? notice.revision : undefined}
                  site={site}
                  openId={notice?.page === "health" ? notice.id : undefined}
                />
              ) : page === "skills" ? (
                <SkillsPage site={site} />
              ) : page === "tasks" ? (
                <TasksPage
                  openRevision={notice?.page === "tasks" ? notice.revision : undefined}
                  site={site}
                  openId={notice?.page === "tasks" ? notice.id : undefined}
                />
              ) : page === "reports" ? (
                <ReportsPage
                  openRevision={notice?.page === "reports" ? notice.revision : undefined}
                  site={site}
                  openId={notice?.page === "reports" ? notice.id : undefined}
                />
              ) : page === "site-settings" ? (
                <SiteSettingsPage
                  onChanged={onChanged}
                  site={site}
                  paused={paused}
                  source={binding.source}
                  jump={binding.jump}
                />
              ) : (
                <OverviewPage
                  site={site}
                  status={status}
                  paused={paused}
                  onOpenHealth={() => navigate("health")}
                  onOpenTraffic={(days, metric, subTab) => {
                    if (metric) store.set("traffic:traffic.metric", metric);
                    if (subTab) store.set("traffic:traffic.tab", subTab);
                    openPeriod("traffic", days);
                  }}
                  onOpenSearch={(source, days, metric) => {
                    store.set("search.source", source);
                    if (metric) store.set("search:Search.metric", metric);
                    openPeriod("search", days);
                  }}
                  onOpenProduct={(days, metric) => {
                    if (metric === "newUsers") store.set("product:users.metric", "new");
                    else if (metric === "activeUsers") store.set("product:users.metric", "active");
                    const section = metric === "errors" ? "errors" : metric === "rate5xx" ? "requests" : "users";
                    store.set("product.focus", { section, rev: Date.now() });
                    openPeriod("product", days);
                  }}
                  onOpenProgress={() => onGlobalSettings("同步")}
                />
              )}
            </PageTree>
          </NavigationContext.Provider>
        ))}
      </main>
      {(agentVisited || agentOpen) && (
        <div className="tab-agent" hidden={!agentOpen}>
          <AgentPanel
            site={site}
            tabScope={tab.kind}
            active={active}
            initialSessionId={tab.sessionId}
            onSessionChange={onSessionChange}
            account={account}
            modelRev={modelRev}
            onOpenSettings={() => onGlobalSettings("AI 模型")}
            onOpenCliSettings={() => onGlobalSettings("CLI Agent")}
            onSiteChanged={onChanged}
          />
        </div>
      )}
    </div>
  );
}
