import { CancelError } from "@wailsio/runtime";
import { lazy, Suspense, useCallback, useEffect, useReducer, useRef, useState } from "react";
import { api, errText, onEvent } from "./api";
import { askAgentEvent, type AskAgentDetail } from "./agent/ask";
import { openSettingsEvent, outreachProjectsChanged } from "./outreach-projects";
import { TabWorkspace } from "./TabWorkspace";
import { AgentPanel } from "./agent/AgentPanel";
import { TabBar } from "./components/TabBar";
import { SitePicker } from "./components/SitePicker";
import { SiteHeader } from "./components/SiteHeader";
import {
  initialTabs,
  orderSites,
  restoreSiteOrder,
  restoreTabs,
  allPages,
  sitePages,
  tabsReducer,
  type Page,
  type Tab,
  type TabTarget,
} from "./tabs";
import { AddSite } from "./components/AddSite";
import { Notices } from "./components/Notices";
import { StatusBar } from "./components/StatusBar";
import { UpdateBar } from "./components/UpdateBar";
import { Toasts } from "./components/Toasts";
import { CollectorsPage } from "./pages/Collectors";
import { GlobalSettings, type SettingsCategory } from "./pages/GlobalSettings";
import { fmtCredits, humanQueue, noticeTarget } from "./format";
import type {
  Account,
  AgentEvent,
  CollectorStats,
  HealthStatus,
  Info,
  Notice,
  RunView,
  Site,
  SiteHealth,
  SyncProgress,
  SyncStatus,
} from "./types";

// 外联 (outreach) is a page of every site (站点=项目) and of 全部站点. One outreach page serves
// every tab (it holds the kit editors and the Agent's terminals): it loads on first use, then
// stays mounted, hidden while another page shows, and shows the active tab's site.
const OutreachRoot = lazy(() => import("./outreach/OutreachRoot"));
/** The pages under 外联 in the menu (the outreach module has no sidebar of its own). */
const outreachPages = [
  ["today", "今日"],
  ["people", "人"],
  ["lists", "名单"],
] as const;
type OutreachPage = (typeof outreachPages)[number][0];

export default function App() {
  const [account, setAccount] = useState<Account | null>(null);
  const [sites, setSites] = useState<Site[]>([]);
  const [navigation, dispatchTabs] = useReducer(tabsReducer, undefined, initialTabs);
  const { tabs, activeTab } = navigation;
  const latestNavigation = useRef(navigation);
  latestNavigation.current = navigation;
  const sitesRequest = useRef(0);
  const tab = tabs.find((t) => t.id === activeTab)!;
  const [uiState, setUIState] = useState<"loading" | "ready" | "error">("loading");
  const restored = useRef(false);
  const siteOrder = useRef<number[]>([]);
  const [picker, setPicker] = useState<"open" | "replace" | null>(null);
  const [settings, setSettings] = useState<SettingsCategory | null>(null);
  const [collectorsOpen, setCollectorsOpen] = useState(false);
  const outreach = tab.page === "outreach" && !collectorsOpen;
  const [outreachMounted, setOutreachMounted] = useState(false);
  const [outreachRequest, setOutreachRequest] = useState<{ page: OutreachPage; id: number }>();
  const [outreachState, setOutreachState] = useState<{ view: string; today: number; people: number }>();
  // A person's page belongs under 人.
  const outreachCurrent = outreachState?.view === "person" || outreachState?.view === "table" ? "people" : outreachState?.view;
  useEffect(() => {
    if (outreach) setOutreachMounted(true);
  }, [outreach]);
  // Each site's other projects in 外联 (站点设置 → 外联), and per-domain default SMTP sender account, by host.
  const [outreachProjects, setOutreachProjects] = useState<Record<string, string[]>>({});
  const [outreachSiteSmtp, setOutreachSiteSmtp] = useState<Record<string, string>>({});
  const [outreachRoot, setOutreachRoot] = useState("");
  useEffect(() => {
    const reload = () => {
      void Promise.resolve()
        .then(() => api.outreachProjects())
        .then((byHost) => setOutreachProjects(byHost ?? {}))
        .catch(() => {});
      void Promise.resolve()
        .then(() => api.outreachSiteSmtp?.())
        .then((byHost) => setOutreachSiteSmtp(byHost ?? {}))
        .catch(() => {});
    };
    reload();
    window.addEventListener(outreachProjectsChanged, reload);
    // 外联's 「连接邮箱」 and the like open a category of the global settings.
    const open = (e: Event) => setSettings(((e as CustomEvent).detail as SettingsCategory) || "账号");
    window.addEventListener(openSettingsEvent, open);
    return () => {
      window.removeEventListener(outreachProjectsChanged, reload);
      window.removeEventListener(openSettingsEvent, open);
    };
  }, []);
  const [bindingJump, setBindingJump] = useState<{ siteId: number; source: "gsc" | "bing"; revision: number }>();
  const [notices, setNotices] = useState<Record<string, { page: Page; id: number; revision: number }>>({});
  const updateTab = useCallback((id: string, patch: Partial<Tab>) => dispatchTabs({ type: "update", id, patch }), []);
  const openTarget = (target: TabTarget, page?: Page, days?: number) => {
    setCollectorsOpen(false);
    dispatchTabs({ type: "open", target, page, days });
  };
  const openProgress = () => setSettings("同步");
  const [statuses, setStatuses] = useState<Record<number, SyncStatus>>({});
  const [progress, setProgress] = useState<Record<number, SyncProgress>>({});
  const [syncPaused, setSyncPaused] = useState(false);
  const [info, setInfo] = useState<Info | null>(null);
  const [collect, setCollect] = useState<CollectorStats | null>(null);
  const [humans, setHumans] = useState<RunView[]>([]);
  const [humanError, setHumanError] = useState("");
  const [now, setNow] = useState(Date.now());
  const human = humans[0];
  const humanRevision = useRef(0);
  const humanRequest = useRef(0);
  const humanChanges = useRef(new Map<number, { revision: number; run: RunView }>());
  const reloadHumans = useCallback(async () => {
    const seq = ++humanRequest.current;
    const revision = humanRevision.current;
    let queue = (await api.needsHuman()) ?? [];
    for (const change of humanChanges.current.values()) {
      if (change.revision > revision) queue = humanQueue(queue, change.run);
    }
    if (seq === humanRequest.current) setHumans(queue);
  }, []);
  const [accountState, setAccountState] = useState<"checking" | "ready" | "error">("checking");
  const accountRequest = useRef(0);
  const accountPending = useRef(false);
  const accountFailed = useRef(false);
  const acceptAccount = useCallback((a: Account) => {
    ++accountRequest.current;
    accountPending.current = false;
    accountFailed.current = false;
    setAccount(a);
    setAccountState("ready");
  }, []);
  const refreshAccount = useCallback(() => {
    if (accountPending.current) return;
    accountPending.current = true;
    const seq = ++accountRequest.current;
    setAccountState("checking");
    api
      .account()
      .then(
        (a) => {
          if (seq === accountRequest.current) acceptAccount(a);
        },
        () => {
          if (seq === accountRequest.current) {
            accountFailed.current = true;
            setAccountState("error");
          }
        },
      )
      .finally(() => {
        if (seq === accountRequest.current) accountPending.current = false;
      });
  }, [acceptAccount]);
  useEffect(() => onEvent("account:changed", refreshAccount), [refreshAccount]);
  useEffect(() => {
    const retry = () => {
      if (accountFailed.current) refreshAccount();
    };
    window.addEventListener("online", retry);
    const timer = setInterval(retry, 30000);
    return () => {
      window.removeEventListener("online", retry);
      clearInterval(timer);
    };
  }, [refreshAccount]);
  useEffect(() => {
    if (!humans.length) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [humans.length]);
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState("");
  const [loggingIn, setLoggingIn] = useState(false);
  const [modelRev, setModelRev] = useState(0);
  const [scores, setScores] = useState<Record<number, SiteHealth>>({});
  const [agentOpen, setAgentOpen] = useState(() => localStorage.getItem("agentOpen") !== "0");
  // Login can block up to 5 minutes if the user abandons the browser; keep the
  // cancellable promise around so the sidebar button can cancel it.
  const loginRef = useRef<ReturnType<typeof api.login> | null>(null);

  const reloadSites = useCallback(async (removedId?: number) => {
    const request = ++sitesRequest.current;
    if (removedId !== undefined) {
      setSites((current) => current.filter((s) => s.id !== removedId));
      const removed = latestNavigation.current.tabs.find((t) => t.siteId === removedId);
      if (removed) dispatchTabs({ type: "close", id: removed.id });
    }
    try {
      const list = await api.sites();
      if (request !== sitesRequest.current) return;
      setSites(orderSites(list, siteOrder.current));
      if (restored.current) dispatchTabs({ type: "sites", sites: list });
    } catch (e) {
      setError(errText(e));
      throw e;
    }
  }, []);
  const restore = useCallback(async () => {
    setUIState("loading");
    try {
      const [list, saved] = await Promise.all([api.sites(), api.uiSettings()]);
      siteOrder.current = restoreSiteOrder(saved["ui.siteOrder"]);
      setSites(orderSites(list, siteOrder.current));
      dispatchTabs({ type: "restore", state: restoreTabs(saved, list) });
      restored.current = true;
      setUIState("ready");
    } catch (e) {
      setError(errText(e));
      setUIState("error");
    }
  }, []);
  const pendingSave = useRef(Promise.resolve());
  const save = useCallback((state: typeof navigation) => {
    // Serialize writes so a slow older snapshot cannot overwrite a newer one.
    pendingSave.current = pendingSave.current
      .catch(() => {})
      .then(() =>
        api.saveUISettings({
          "ui.tabs": JSON.stringify(state.tabs),
          "ui.activeTab": JSON.stringify(state.activeTab),
          "ui.siteOrder": JSON.stringify(siteOrder.current),
        }),
      )
      .catch((e) => setError(`标签保存失败：${errText(e)}`));
  }, []);
  useEffect(() => {
    if (uiState !== "ready") return;
    const timer = setTimeout(() => save(navigation), 200);
    return () => clearTimeout(timer);
  }, [navigation, uiState, save]);
  useEffect(
    () => () => {
      if (restored.current) save(latestNavigation.current);
    },
    [save],
  );
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing || adding || document.querySelector("dialog[open]")) return;
      const command = e.metaKey || e.ctrlKey;
      if (settings) {
        // Global settings covers the tabs like a sheet: Esc / ⌘W leave it wherever focus is.
        if (e.key === "Escape" || (command && e.key.toLowerCase() === "w")) {
          e.preventDefault();
          setSettings(null);
        }
        return;
      }
      if (command && e.key.toLowerCase() === "t") {
        e.preventDefault();
        setPicker("open");
        return;
      }
      if (picker) return;
      if (command && e.key.toLowerCase() === "w") {
        e.preventDefault();
        dispatchTabs({ type: "close", id: activeTab });
      } else if (command && /^[1-9]$/.test(e.key)) {
        e.preventDefault();
        const next = tabs[Number(e.key) - 1];
        if (next) {
          setCollectorsOpen(false);
          dispatchTabs({ type: "select", id: next.id });
        }
      } else if (e.ctrlKey && e.key === "Tab") {
        e.preventDefault();
        const i = tabs.findIndex((t) => t.id === activeTab);
        setCollectorsOpen(false);
        dispatchTabs({ type: "select", id: tabs[(i + (e.shiftKey ? -1 : 1) + tabs.length) % tabs.length].id });
      }
    };
    window.addEventListener("keydown", key);
    const off = onEvent<string>("ui:shortcut", (command) => {
      if (command === "open" || command === "close")
        key(new KeyboardEvent("keydown", { key: command === "open" ? "t" : "w", metaKey: true }));
    });
    return () => {
      window.removeEventListener("keydown", key);
      off();
    };
  }, [tabs, activeTab, picker, settings, adding]);

  useEffect(() => {
    refreshAccount();
    void restore();
    api.info().then(setInfo);
    api.syncStatuses().then((list) => setStatuses(Object.fromEntries(list.map((s) => [s.siteId, s]))));
    api
      .syncPaused()
      .then(setSyncPaused)
      .catch(() => {});
    const offSyncPaused = onEvent<boolean>("sync:paused", setSyncPaused);
    const offStatus = onEvent<SyncStatus>("sync:status", (s) => {
      setStatuses((m) => ({ ...m, [s.siteId]: s }));
      if (s.state !== "running") {
        setProgress((m) => {
          if (!(s.siteId in m)) return m;
          const { [s.siteId]: _removed, ...rest } = m;
          return rest;
        });
        api.info().then(setInfo);
      }
    });
    const offProgress = onEvent<SyncProgress>("sync:progress", (p) => {
      setProgress((m) => ({ ...m, [p.siteId]: p }));
    });
    api
      .collectorStats()
      .then(setCollect)
      .catch(() => {});
    const offCollect = onEvent<CollectorStats>("collect:stats", setCollect);
    const offRun = onEvent<RunView>("collect:run", (r) => {
      humanChanges.current.set(r.id, { revision: ++humanRevision.current, run: r });
      setHumans((cur) => humanQueue(cur, r));
    });
    reloadHumans().catch((e) => setHumanError(errText(e)));
    const loadScores = () =>
      api
        .healthScores()
        .then((l) => setScores(Object.fromEntries((l ?? []).map((h) => [h.siteId, h]))))
        .catch(() => {});
    loadScores();
    const offHealth = onEvent<HealthStatus>("health:status", (s) => {
      if (s.state !== "running") loadScores();
    });
    return () => {
      offSyncPaused();
      offStatus();
      offProgress();
      offCollect();
      offRun();
      offHealth();
    };
  }, [restore, refreshAccount, reloadHumans]);

  const login = () => {
    if (loginRef.current) {
      loginRef.current.cancel();
      return;
    }
    setError("");
    setLoggingIn(true);
    const p = api.login();
    loginRef.current = p;
    Promise.resolve(p)
      .then(
        (a) => acceptAccount(a),
        (e) => {
          if (!(e instanceof CancelError)) setError(errText(e));
        },
      )
      .finally(() => {
        loginRef.current = null;
        setLoggingIn(false);
      });
  };

  const toggleAgent = () =>
    setAgentOpen((o) => {
      localStorage.setItem("agentOpen", o ? "0" : "1");
      return !o;
    });
  useEffect(() => {
    const onAsk = (e: Event) => {
      const detail = (e as CustomEvent<AskAgentDetail>).detail;
      if (!detail?.prompt) return;
      setSettings(null);
      setCollectorsOpen(false);
      setAgentOpen(true);
      localStorage.setItem("agentOpen", "1");
      if (detail.siteId && detail.siteId > 0) {
        const cur = latestNavigation.current.tabs.find((t) => t.id === latestNavigation.current.activeTab);
        if (!cur || cur.kind !== "site" || cur.siteId !== detail.siteId) {
          dispatchTabs({ type: "open", target: { kind: "site", siteId: detail.siteId } });
        }
      }
    };
    window.addEventListener(askAgentEvent, onAsk);
    return () => window.removeEventListener(askAgentEvent, onAsk);
  }, []);
  // Model token charges are separate from tool credits. Listen here so a
  // completed, stopped or failed turn refreshes the balance even with Agent closed.
  useEffect(
    () =>
      onEvent<AgentEvent>("agent:event", (ev) => {
        if (ev.type === "turn_finished") refreshAccount();
      }),
    [refreshAccount],
  );
  // A notice opens the page it is about, on its site.
  const openNotice = (n: Notice) => {
    const target = noticeTarget(n.ref);
    if (!target) return;
    if (!n.siteId || !sites.some((s) => s.id === n.siteId)) {
      setError("通知对应的站点已删除。");
      return;
    }
    const targetTab = tabs.find((t) => t.kind === "site" && t.siteId === n.siteId);
    if (!targetTab && tabs.length >= 12) {
      setError("最多打开 12 个标签，请先关闭一些标签。");
      return;
    }
    // Assign an id before dispatch so notice routing also works for a new tab.
    const state = tabsReducer(navigation, { type: "open", target: { kind: "site", siteId: n.siteId }, page: target });
    dispatchTabs({ type: "restore", state });
    setNotices((old) => ({
      ...old,
      [state.activeTab]: {
        page: target,
        id: Number(n.ref.split(":")[1]),
        revision: (old[state.activeTab]?.revision ?? 0) + 1,
      },
    }));
    setSettings(null);
    setCollectorsOpen(false);
  };
  const site = tab.kind === "site" ? (sites.find((s) => s.id === tab.siteId) ?? null) : null;
  // Kept-alive Portfolio also refreshes when sites are added, rebound or removed.
  const portfolioRev = JSON.stringify({
    sites: sites.map((s) => [s.id, s.host, s.gscProperty, s.gaProperty, s.bingSite, s.mxdpBase]),
    sync: Object.values(statuses).map((s) => [s.siteId, s.state, s.at]),
    health: Object.values(scores).map((h) => [h.siteId, h.checkedAt]),
  });
  return (
    <div className="window">
      <UpdateBar />
      <Toasts />
      <div className="titlebar">
        <TabBar
          tabs={tabs}
          activeTab={activeTab}
          sites={sites}
          onSelect={(id) => {
            setSettings(null);
            setCollectorsOpen(false);
            dispatchTabs({ type: "select", id });
          }}
          onClose={(id) => dispatchTabs({ type: "close", id })}
          onMove={(id, to) => dispatchTabs({ type: "move", id, to })}
          onAdd={() => {
            setSettings(null);
            setPicker("open");
          }}
        />
        <div className="title-actions">
          <Notices onOpen={openNotice} />
          <button className={"btn" + (settings ? " on" : "")} onClick={() => setSettings((open) => (open ? null : "账号"))}>
            ⚙ 设置
          </button>
          <button
            className={"agent-toggle" + (agentOpen ? " on" : "")}
            title={agentOpen ? "收起 Agent" : "打开 Agent"}
            onClick={toggleAgent}
          >
            Agent ◨
          </button>
        </div>
      </div>
      <div className="workspace-area">
        <div className="body" hidden={settings !== null}>
          <aside className="side">
            <SiteHeader
              site={site}
              count={sites.length}
              status={site ? statuses[site.id] : undefined}
              health={site ? scores[site.id] : undefined}
              paused={syncPaused}
              onPick={() => setPicker("replace")}
            />
            <nav className="side-nav" aria-label="主导航">
              {(tab.kind === "all" ? allPages : sitePages).flatMap(([page, icon, label]) => {
                const groupLabel =
                  tab.kind === "site"
                    ? page === "search"
                      ? "数据洞察"
                      : page === "outreach"
                        ? "增长执行"
                        : page === "tasks"
                          ? "复盘与设置"
                          : null
                    : null;
                const button = (
                  <button
                    key={page}
                    aria-current={!collectorsOpen && tab.page === page ? "page" : undefined}
                    onClick={() => {
                      setCollectorsOpen(false);
                      updateTab(tab.id, { page });
                    }}
                  >
                    <span aria-hidden="true">{icon}</span>
                    {label}
                    {page === "health" && site && scores[site.id] && (
                      <small>
                        {scores[site.id].p0 > 0 && <span className="st-bad">P0 {scores[site.id].p0}</span>}{" "}
                        {scores[site.id].p1 > 0 && <span className="st-warn">P1 {scores[site.id].p1}</span>}
                      </small>
                    )}
                    {page === "tasks" && <TaskBadge siteId={site?.id} />}
                  </button>
                );
                const head = groupLabel ? <div key={`grp-${page}`} className="nav-group">{groupLabel}</div> : null;
                if (page !== "outreach") return head ? [head, button] : [button];
                return [
                  ...(head ? [head] : []),
                  button,
                  ...outreachPages.map(([sub, subLabel]) => (
                    <button
                      key={`outreach-${sub}`}
                      className="sub"
                      aria-current={outreach && outreachCurrent === sub ? "page" : undefined}
                      onClick={() => {
                        setCollectorsOpen(false);
                        updateTab(tab.id, { page: "outreach" });
                        setOutreachRequest((r) => ({ page: sub, id: (r?.id ?? 0) + 1 }));
                      }}
                    >
                      {subLabel}
                      {sub === "today" && !!outreachState?.today && <small>{outreachState.today}</small>}
                      {sub === "people" && outreachState && <small>{outreachState.people}</small>}
                    </button>
                  )),
                ];
              })}
            </nav>
            <div className="side-global">
              <button
                className="collector-link"
                aria-current={collectorsOpen ? "page" : undefined}
                onClick={() => setCollectorsOpen((v) => !v)}
              >
                ⧉ 采集器 <small>{collect?.today.reduce((n, item) => n + item.count, 0) ?? 0} 次 / 今天</small>
              </button>
              <button
                className="collector-link"
                aria-current={settings !== null ? "page" : undefined}
                onClick={() => {
                  setCollectorsOpen(false);
                  setSettings((open) => (open ? null : "数据源账号"));
                }}
              >
                ⚙ 全局设置 <small>数据源 · AI</small>
              </button>
              <div className="acct">
                {account?.signedIn ? (
                  <button className="account-button" onClick={() => setSettings("账号")}>
                    <span className="acct-avatar">
                      {(account.name || account.email || "SiteMoment")[0]?.toUpperCase()}
                    </span>
                    <span className="acct-text">
                      <b>{account.name || account.email}</b>
                      <small>
                        {account.plan || "free"} · 额度 {fmtCredits(account.creditsUsed ?? 0)} /{" "}
                        {fmtCredits(account.creditsLimit ?? 0)}
                      </small>
                    </span>
                  </button>
                ) : accountState === "checking" ? (
                  <span role="status">检查登录中…</span>
                ) : accountState === "error" ? (
                  <div role="status">
                    账号暂时读取失败{" "}
                    <button className="btn" onClick={refreshAccount}>
                      重试
                    </button>
                  </div>
                ) : (
                  <button className="btn" onClick={login}>
                    {loggingIn ? "等待浏览器…（取消）" : "登录 SiteMoment"}
                  </button>
                )}
              </div>
            </div>
          </aside>
          <div className="workspaces">
            {uiState === "loading" && (
              <div className="toolbar" role="status">
                正在恢复标签…
              </div>
            )}
            {(error || navigation.error) && (
              <div className="toolbar error" role="alert">
                {navigation.error || error}
              </div>
            )}
            {uiState === "error" && (
              <div className="toolbar">
                <span>标签恢复失败</span>
                <button className="btn" onClick={restore}>
                  重试
                </button>
              </div>
            )}
            {human && (
              <div className="toolbar notice">
                <span className="grow">
                  本机浏览器在查「{human.collector}」时遇到人工验证。还有 {humans.length - 1} 项待处理。
                  {human.humanDeadline
                    ? `剩余 ${Math.max(0, Math.ceil(human.humanDeadline - now / 1000))} 秒`
                    : "请尽快处理"}
                  。
                </span>
                <button
                  className="btn"
                  onClick={() =>
                    api.revealRun(human.id).then(
                      () => setHumanError(""),
                      async (e) => {
                        setHumanError(errText(e));
                        try {
                          await reloadHumans();
                        } catch (refreshError) {
                          setHumanError(`${errText(e)}；重新读取队列失败：${errText(refreshError)}`);
                        }
                      },
                    )
                  }
                >
                  显示窗口
                </button>
              </div>
            )}
            {humanError && (
              <div className="toolbar error" role="alert">
                {humanError}
              </div>
            )}
            {uiState === "ready" &&
              tabs.map((t) => (
                <TabWorkspace
                  key={t.id}
                  tab={t}
                  site={t.kind === "site" ? (sites.find((s) => s.id === t.siteId) ?? null) : null}
                  active={t.id === activeTab && !collectorsOpen && !settings && !outreach}
                  status={t.siteId ? statuses[t.siteId] : undefined}
                  paused={syncPaused}
                  account={account}
                  modelRev={modelRev}
                  agentOpen={agentOpen}
                  portfolioRev={portfolioRev}
                  notice={notices[t.id]}
                  bindingJump={bindingJump?.siteId === t.siteId ? bindingJump : undefined}
                  onUpdate={updateTab}
                  onChanged={reloadSites}
                  onCreditsUsed={refreshAccount}
                  onOpenSite={(id, days) => {
                    const existing = tabs.some((t) => t.siteId === id);
                    openTarget(
                      { kind: "site", siteId: id },
                      existing ? undefined : "overview",
                      existing ? undefined : days,
                    );
                  }}
                  onGlobalSettings={setSettings}
                />
              ))}
            {collectorsOpen && (
              <main>
                <CollectorsPage />
              </main>
            )}
            {outreachMounted && (
              <div className="outreach-area" hidden={!outreach || settings !== null}>
                <div className="outreach-main">
                  <Suspense
                    fallback={
                      <div className="toolbar" role="status">
                        正在加载外联…
                      </div>
                    }
                  >
                    <OutreachRoot
                      active={outreach && !settings}
                      request={outreachRequest}
                      onState={setOutreachState}
                      onRootChange={setOutreachRoot}
                      onProjectCreated={async (host, project) => {
                        const byHost = await api.outreachProjects();
                        const list = byHost[host] ?? [];
                        if (!list.includes(project)) await api.saveOutreachProjects({ ...byHost, [host]: [...list, project] });
                      }}
                      site={
                        site
                          ? {
                              host: site.host,
                              projects: [site.host, ...(outreachProjects[site.host] ?? []).filter((p) => p !== site.host)],
                              defaultSmtp: outreachSiteSmtp[site.host] || "",
                            }
                          : null
                      }
                    />
                  </Suspense>
                </div>
                {agentOpen && (
                  <div className="tab-agent">
                    <AgentPanel
                      site={site}
                      tabScope={tab.kind}
                      active={outreach && !settings}
                      cwdOverride={outreachRoot}
                      account={account}
                      modelRev={modelRev}
                      onOpenSettings={() => setSettings("AI 模型")}
                      onOpenCliSettings={() => setSettings("CLI Agent")}
                      onSiteChanged={reloadSites}
                    />
                  </div>
                )}
              </div>
            )}
          </div>
        </div>
        {settings && (
          <GlobalSettings
            initialCategory={settings}
            account={account}
            accountState={accountState}
            onRetryAccount={refreshAccount}
            info={info}
            sites={sites}
            onAccount={acceptAccount}
            onLogin={login}
            onSitesChanged={reloadSites}
            onModelChanged={() => setModelRev((n) => n + 1)}
            onDone={() => setSettings(null)}
            onAdd={() => setAdding(true)}
            onReorder={(ordered) => {
              siteOrder.current = ordered.map((s) => s.id);
              setSites(ordered);
              save(navigation);
            }}
            onOpenSiteSettings={(id, source = "gsc") => {
              openTarget({ kind: "site", siteId: id }, "site-settings");
              setBindingJump((previous) => ({ siteId: id, source, revision: (previous?.revision ?? 0) + 1 }));
              setSettings(null);
            }}
          />
        )}
      </div>
      <StatusBar
        status={site ? statuses[site.id] : undefined}
        progress={site ? (progress[site.id] ?? null) : null}
        info={info}
        siteId={site?.id}
        siteHost={site?.host}
        statuses={
          site ? undefined : Object.values(statuses).filter((status) => sites.some((s) => s.id === status.siteId))
        }
        account={account}
        collect={collect}
        paused={syncPaused}
        onOpenProgress={openProgress}
        onStop={site ? () => api.stopSync(site.id).catch((e) => setError(errText(e))) : undefined}
      />
      {picker && (
        <SitePicker
          mode={picker}
          sites={sites}
          tabs={tabs}
          scores={scores}
          statuses={statuses}
          onClose={() => setPicker(null)}
          onPick={(target) => {
            dispatchTabs({ type: picker, target });
            setCollectorsOpen(false);
            setPicker(null);
          }}
          onAdd={() => {
            setPicker(null);
            setAdding(true);
          }}
          onManage={() => {
            setPicker(null);
            setSettings("站点");
          }}
        />
      )}
      {adding && (
        <AddSite
          onCancel={() => setAdding(false)}
          onDone={async (s) => {
            setAdding(false);
            await reloadSites();
            setSettings(null);
            openTarget({ kind: "site", siteId: s.id });
          }}
        />
      )}
    </div>
  );
}

function TaskBadge({ siteId }: { siteId?: number }) {
  const [count, setCount] = useState(0);
  useEffect(() => {
    if (!siteId) return;
    let live = true;
    const load = () =>
      api
        .tasks(siteId)
        .then((items) => {
          if (live) setCount((items ?? []).filter((t) => t.status === "proposed").length);
        })
        .catch(() => {});
    void load();
    const off = onEvent<{ siteId: number }>("tasks:changed", (event) => {
      if (event.siteId === siteId) void load();
    });
    return () => {
      live = false;
      off();
    };
  }, [siteId]);
  return count ? <small>{count}</small> : null;
}
