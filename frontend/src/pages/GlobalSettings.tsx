import { CancelError } from "@wailsio/runtime";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { api, errText, signedOut, type Cancellable } from "../api";
import { useConfirmation } from "../components/ConfirmDialog";
import { ModelSettingsPanel } from "../components/ModelSettings";
import { fmtBytes } from "../format";
import { UpdatePanel } from "../components/UpdatePanel";
import { NotifyPanel } from "../components/NotifyPanel";
import { PrivacyPanel } from "../components/PrivacyPanel";
import { DevbridgePanel } from "../components/DevbridgePanel";
import { CLIAgentsSettings } from "../components/CLIAgentsSettings";
import { NetworkPanel } from "../components/NetworkPanel";
import { SyncPanel } from "../components/SyncPanel";
import { GoogleAuthLink } from "../components/GoogleAuthLink";
import { useSiteDeletion } from "../components/SiteDeletion";
import { sourceNote } from "../site-sources";
import type { Account, Connection, Info, SEOAPIStatus, Site } from "../types";

export const settingCategories = [
  "账号",
  "数据源账号",
  "外联",
  "邮箱",
  "站点",
  "CLI Agent",
  "AI 模型",
  "AI 编程助手",
  "同步",
  "通知",
  "网络",
  "软件更新",
  "隐私与数据",
] as const;
export type SettingsCategory = (typeof settingCategories)[number];

// 外联's mailboxes: SiteMoment-wide, loaded with the outreach module's code and styles.
const MailSettingsRoot = lazy(() => import("../outreach/MailSettingsRoot"));
const OutreachSettingsRoot = lazy(() => import("../outreach/OutreachSettingsRoot"));

export function GlobalSettings(props: {
  account: Account | null;
  accountState?: "checking" | "ready" | "error";
  onRetryAccount?: () => void;
  info: Info | null;
  sites: Site[];
  onAccount: (a: Account) => void;
  onLogin: () => void;
  onSitesChanged: () => void;
  onModelChanged: () => void;
  onOpenSiteSettings: (siteId: number, source?: "gsc" | "bing") => void;
  onReorder?: (sites: Site[]) => void;
  initialCategory?: SettingsCategory;
  onDone: () => void;
  onAdd: () => void;
}) {
  const { account, info, sites } = props;
  const [category, setCategory] = useState<SettingsCategory>(props.initialCategory ?? "账号");
  useEffect(() => {
    setCategory(props.initialCategory ?? "账号");
  }, [props.initialCategory]);
  const done = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    done.current?.focus();
    return () => {
      if (previous?.isConnected) previous.focus();
    };
  }, []);
  const [remove, siteDialog] = useSiteDeletion(props.onSitesChanged);
  const usage = (items: Site[]) => `被 ${items.length} 个站点使用：${items.map((s) => s.host).join("、") || "—"}`;
  const [conns, setConns] = useState<Connection[] | null>(null);
  const [configured, setConfigured] = useState(true);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [connecting, setConnecting] = useState(false);
  const [confirm, dialog] = useConfirmation();
  const locked = useRef(false);
  const [bingKeys, setBingKeys] = useState<Connection[] | null>(null);
  const [bingKey, setBingKey] = useState("");
  const [cfKeys, setCfKeys] = useState<Connection[] | null>(null);
  const [cfToken, setCfToken] = useState("");
  const [seoCfg, setSeoCfg] = useState<SEOAPIStatus | null>(null);
  // Connect can block up to 5 minutes if the user abandons the browser; keep
  // the cancellable promise around so the button can cancel it (see
  // App.tsx's login and SourceBinding for the same pattern).
  const connectRef = useRef<Cancellable<Connection> | null>(null);

  useEffect(() => {
    api.connections().then(setConns, (e) => setErr(errText(e)));
    api.googleConfigured().then(setConfigured, (e) => setErr(errText(e)));
    api.bingKeys().then(setBingKeys, (e) => setErr(errText(e)));
    api.cfKeys?.().then(setCfKeys).catch(() => {});

  }, []);

  useEffect(() => {
    let live = true;
    if (!account?.signedIn) { setSeoCfg(null); return; }
    api.seoAPIStatus?.().then((st) => { if (live) setSeoCfg(st); }, (e) => { if (live) setErr(errText(e)); });
    return () => { live = false; };
  }, [account?.signedIn, account?.creditsUsed]);

  const guard = (fn: () => Promise<void>) => async () => {
    if (locked.current) return;
    locked.current = true;
    setBusy(true);
    setErr("");
    try {
      await fn();
    } catch (e) {
      setErr(errText(e));
    } finally {
      locked.current = false;
      setBusy(false);
    }
  };
  const logout = guard(async () => {
    await api.logout();
    props.onAccount(signedOut);
  });
  const connect = () => {
    if (connectRef.current) {
      connectRef.current.cancel();
      return;
    }
    setErr("");
    setConnecting(true);
    const p = api.connectGoogle();
    connectRef.current = p;
    Promise.resolve(p)
      .then(
        async () => setConns(await api.connections()),
        (e) => {
          if (!(e instanceof CancelError)) setErr(errText(e));
        },
      )
      .finally(() => {
        connectRef.current = null;
        setConnecting(false);
      });
  };
  const affectedSites = (items: Site[]) =>
    items.length ? (
      <ul>
        {items.map((s) => (
          <li key={s.id}>{s.host}</li>
        ))}
      </ul>
    ) : (
      <p>没有绑定此凭据的站点。</p>
    );
  const disconnect = (a: string) =>
    confirm({
      title: `断开 Google 账号 ${a}`,
      confirmLabel: "断开账号并停止后续同步",
      description: (
        <>
          <p>
            此账号在所有站点共享。以下站点的 Search Console / GA4 后续同步将停止，本地数据和绑定保留，重新授权后可恢复：
          </p>
          {affectedSites(
            sites.filter((s) => (s.gscProperty && s.googleAccount === a) || (s.gaProperty && s.gaAccount === a)),
          )}
        </>
      ),
      action: async () => {
        await api.disconnectGoogle(a);
        setConns(await api.connections());
        props.onSitesChanged();
      },
    });
  const refreshGoogleConfig = guard(async () => {
    setConfigured(await api.refreshGoogleConfig());
  });
  const addBing = guard(async () => {
    await api.addBingKey(bingKey);
    setBingKey("");
    setBingKeys(await api.bingKeys());
  });
  const removeBing = (a: string) =>
    confirm({
      title: `删除 Bing key ${a}`,
      confirmLabel: "删除 key 并停止后续同步",
      description: (
        <>
          <p>
            此 key 在所有站点共享。以下站点的 Bing 后续同步将停止，本地数据和绑定保留，重新添加 key
            后可恢复；关键词工作台也将无法使用此 key 获取免费搜索量。
          </p>
          {affectedSites(sites.filter((s) => s.bingSite && s.bingAccount === a))}
        </>
      ),
      action: async () => {
        await api.removeBingKey(a);
        setBingKeys(await api.bingKeys());
        props.onSitesChanged();
      },
    });

  const seoSignedIn = seoCfg?.signedIn ?? account?.signedIn ?? false;
  return (
    <div
      className="global-settings"
      role="dialog"
      aria-modal="true"
      aria-label="全局设置"
      onKeyDown={(e) => {
        if (e.key === "Tab") {
          const nodes = Array.from(
            e.currentTarget.querySelectorAll<HTMLElement>(
              "button:not(:disabled),input:not(:disabled),select:not(:disabled),textarea:not(:disabled),a[href]",
            ),
          );
          if (e.shiftKey && document.activeElement === nodes[0]) {
            e.preventDefault();
            nodes[nodes.length - 1]?.focus();
          }
          if (!e.shiftKey && document.activeElement === nodes[nodes.length - 1]) {
            e.preventDefault();
            nodes[0]?.focus();
          }
        }
        if (e.key === "Escape" && !document.querySelector("dialog[open]")) {
          e.stopPropagation();
          props.onDone();
        }
      }}
    >
      <div className="settings-head">
        <button className="btn settings-back" onClick={props.onDone}>
          ← 返回
        </button>
        <b>设置</b>
        <span>对所有站点生效</span>
        <span className="grow" />
        <button className="btn primary" ref={done} onClick={props.onDone}>
          完成
        </button>
      </div>
      <div className="settings-body">
        <nav className="settings-nav" aria-label="设置分类">
          {settingCategories.map((c) => (
            <button key={c} aria-current={c === category ? "page" : undefined} onClick={() => setCategory(c)}>
              {c}
            </button>
          ))}
        </nav>
        <div className="content settings">
          {err && <p className="error">{err}</p>}
          {category === "账号" && (
            <section className="panel">
              <h2>SiteMoment 账号</h2>
              {account?.signedIn ? (
                <div className="row">
                  <span>
                    {account.email} · {account.plan || "free"}
                  </span>
                  <button className="btn" disabled={busy} onClick={logout}>
                    退出登录
                  </button>
                </div>
              ) : props.accountState === "checking" ? (
                <p role="status">检查登录中…</p>
              ) : props.accountState === "error" ? (
                <p role="status">
                  账号暂时读取失败{" "}
                  <button className="btn" onClick={props.onRetryAccount}>
                    重试
                  </button>
                </p>
              ) : (
                <>
                  <p>
                    登录后可以使用托管模型和 SiteMoment 的付费 SEO 数据。站点数据和 Google 授权始终只保存在这台电脑上。
                  </p>
                  <button className="btn primary" onClick={props.onLogin}>
                    登录 SiteMoment
                  </button>
                </>
              )}
            </section>
          )}
          {category === "CLI Agent" && <CLIAgentsSettings onChanged={props.onModelChanged} />}
          {category === "AI 模型" && <ModelSettingsPanel account={account} onChanged={props.onModelChanged} />}
          {category === "数据源账号" && (
            <>
              <section className="panel">
                <h2>Google 账号</h2>
                {conns?.map((c) => (
                  <div className="row" key={c.account}>
                    <span className="mono">{c.account}</span>
                    <span>
                      {usage(
                        sites.filter(
                          (s) =>
                            (s.gscProperty && s.googleAccount === c.account) ||
                            (s.gaProperty && s.gaAccount === c.account),
                        ),
                      )}
                    </span>
                    <button
                      className="btn"
                      disabled={busy}
                      onClick={(e) => {
                        e.currentTarget.focus();
                        disconnect(c.account);
                      }}
                    >
                      断开
                    </button>
                  </div>
                ))}
                {!configured && (
                  <p className="error">
                    SiteMoment 还没有配置 Google 登录。请联系站长在后台（sitemoment.com/admx → 桌面客户端）设置。{" "}
                    <button className="btn" disabled={busy} onClick={refreshGoogleConfig}>
                      重新获取
                    </button>
                  </p>
                )}
                <div className="row">
                  <button className="btn" disabled={!configured} onClick={connect}>
                    {connecting ? "等待浏览器里完成授权…（取消）" : "连接 Google 账号"}
                  </button>
                </div>
                <GoogleAuthLink active={connecting} />
                {conns !== null &&
                  sites
                    .filter(
                      (s) =>
                        (s.gscProperty && !conns.some((c) => c.account === s.googleAccount)) ||
                        (s.gaProperty && !conns.some((c) => c.account === s.gaAccount)),
                    )
                    .map((s) => (
                      <p className="st-warn" key={s.id}>
                        {s.host}：需要重新授权 Google，本地数据保留，后续同步已停止。
                      </p>
                    ))}
                {!!conns?.length &&
                  sites
                    .filter((s) => !s.gscProperty)
                    .map((s) => (
                      <div className="row" key={s.id}>
                        <span>还差一步：到 站点设置 为 {s.host} 选择 Search Console 资源</span>
                        <button className="btn" onClick={() => props.onOpenSiteSettings(s.id)}>
                          前往站点设置
                        </button>
                      </div>
                    ))}
              </section>
              <section className="panel">
                <h2>Bing Webmaster</h2>
                <p>
                  在 Bing Webmaster Tools 的「设置 → API 访问」里生成 API key，粘贴到这里。key
                  只保存在系统钥匙串里，一个 key 可以读这个 Bing 账号下的全部站点。关键词工作台的免费搜索量也用它。
                </p>
                {bingKeys?.map((k) => (
                  <div className="row" key={k.account}>
                    <span className="mono">{k.account}</span>
                    <span>{usage(sites.filter((s) => s.bingSite && s.bingAccount === k.account))}</span>
                    <button
                      className="btn"
                      disabled={busy}
                      onClick={(e) => {
                        e.currentTarget.focus();
                        removeBing(k.account);
                      }}
                    >
                      删除
                    </button>
                  </div>
                ))}
                <div className="row">
                  <input
                    className="input"
                    type="password"
                    placeholder="Bing Webmaster API key"
                    value={bingKey}
                    onChange={(e) => setBingKey(e.target.value)}
                  />
                  <button className="btn" disabled={busy || !bingKey.trim()} onClick={addBing}>
                    {busy ? "检查中…" : "添加"}
                  </button>
                </div>
                {!!bingKeys?.length &&
                  sites
                    .filter((s) => !s.bingSite)
                    .map((s) => (
                      <div className="row" key={s.id}>
                        <span>key 已就绪，继续为 {s.host} 绑定 Bing 站点</span>
                        <button className="btn" onClick={() => props.onOpenSiteSettings(s.id, "bing")}>
                          前往站点设置
                        </button>
                      </div>
                    ))}
                {bingKeys !== null &&
                  sites
                    .filter((s) => s.bingSite && !bingKeys.some((k) => k.account === s.bingAccount))
                    .map((s) => (
                      <p className="st-warn" key={s.id}>
                        {s.host}：需要重新添加 Bing key，本地数据保留，后续同步已停止。
                      </p>
                    ))}
              </section>
              <section className="panel">
                <h2>Cloudflare（Free 兼容）</h2>
                <p>
                  在 Cloudflare 控制台创建一个只读 API Token（权限：<b>Zone → Zone: Read</b> 与 <b>Zone → Analytics: Read</b>），粘贴到这里。Token 只保存在系统钥匙串，添加后到各站点的「站点设置」里绑定对应域名。
                </p>
                {cfKeys?.map((k) => (
                  <div className="row" key={k.account}>
                    <span className="mono">{k.account}</span>
                    <span>{usage(sites.filter((s) => s.cfZoneId && s.cfAccount === k.account))}</span>
                    <button
                      className="btn"
                      disabled={busy}
                      onClick={guard(async () => {
                        await api.removeCFKey(k.account);
                        setCfKeys(await api.cfKeys());
                      })}
                    >
                      删除
                    </button>
                  </div>
                ))}
                <div className="row">
                  <input
                    className="input"
                    type="password"
                    placeholder="Cloudflare API Token（只读）"
                    value={cfToken}
                    onChange={(e) => setCfToken(e.target.value)}
                  />
                  <button
                    className="btn"
                    disabled={busy || !cfToken.trim()}
                    onClick={guard(async () => {
                      await api.addCFKey(cfToken.trim());
                      setCfToken("");
                      setCfKeys(await api.cfKeys());
                    })}
                  >
                    {busy ? "验证中…" : "添加"}
                  </button>
                </div>
              </section>
              <section className="panel">
                <h2>SEO 数据（SiteMoment 中转）</h2>
                <div className="row">
                  <span className={`badge ${seoSignedIn ? "badge-good" : "badge-warn"}`}>{seoSignedIn ? "已登录 SiteMoment" : "登录 SiteMoment 后可用"}</span>
                  <button className="btn" onClick={() => setCategory("账号")}>SiteMoment 账号</button>
                  {!seoSignedIn && <button className="btn primary" onClick={props.onLogin}>登录 SiteMoment</button>}
                  {seoSignedIn && <button className="btn" disabled={busy} onClick={guard(async () => setSeoCfg(await api.seoAPIBalance()))}>刷新额度</button>}
                </div>
                {seoSignedIn && <p className="mono">
                  {seoCfg?.plan || account?.plan} · {seoCfg?.creditsMonth || account?.creditsMonth} 本月已用 {seoCfg?.creditsUsed ?? account?.creditsUsed} / {seoCfg?.creditsLimit ?? account?.creditsLimit} 积分
                </p>}
                <p>查词、难度、竞品、趋势和搜索结果通过 SiteMoment 账号中转，按实际使用扣积分，命中缓存免费。</p>
                {seoCfg?.tools.map((tool) => <div className="row" key={tool.name}>
                  <span>{tool.label || tool.name}</span><span className="badge">最多 {tool.maxCredits} 积分 / 次</span>
                </div>)}
                <div className="row"><span>PageSpeed Insights / CrUX</span><span className="badge badge-good">免费 · 0 积分</span></div>
                <p className="src-note">Google / Bing / Cloudflare 仍在上方通过本机授权连接。Google 搜索联想也免费，无需登录。</p>
              </section>
            </>
          )}
          {category === "站点" && (
            <section className="panel">
              <h2>
                站点{" "}
                <button className="btn" onClick={props.onAdd}>
                  ＋ 添加站点
                </button>
              </h2>
              {sites.map((s, index) => (
                <div className="row" key={s.id}>
                  <span className="mono" style={{ minWidth: 220 }}>
                    {s.host}
                  </span>
                  <span>{sourceNote(s)}</span>
                  <span style={{ flex: 1 }} />
                  {props.onReorder && (
                    <>
                      <button
                        className="btn"
                        aria-label={`上移 ${s.host}`}
                        disabled={index === 0}
                        onClick={() => {
                          const next = [...sites];
                          [next[index - 1], next[index]] = [next[index], next[index - 1]];
                          props.onReorder?.(next);
                        }}
                      >
                        ↑
                      </button>
                      <button
                        className="btn"
                        aria-label={`下移 ${s.host}`}
                        disabled={index === sites.length - 1}
                        onClick={() => {
                          const next = [...sites];
                          [next[index + 1], next[index]] = [next[index], next[index + 1]];
                          props.onReorder?.(next);
                        }}
                      >
                        ↓
                      </button>
                    </>
                  )}
                  <button
                    className="btn"
                    disabled={busy}
                    onClick={(e) => {
                      e.currentTarget.focus();
                      remove(s);
                    }}
                  >
                    删除
                  </button>
                </div>
              ))}
            </section>
          )}
          {dialog}
          {siteDialog}
          {category === "外联" && (
            <Suspense fallback={<p className="src-note">正在读取外联设置…</p>}>
              <OutreachSettingsRoot />
            </Suspense>
          )}
          {category === "邮箱" && (
            <Suspense fallback={<p className="src-note">正在读取邮箱…</p>}>
              <MailSettingsRoot />
            </Suspense>
          )}
          {category === "同步" && <SyncPanel />}
          {category === "网络" && <NetworkPanel />}
          {category === "AI 编程助手" && <DevbridgePanel />}
          {category === "软件更新" && <UpdatePanel />}
          {category === "通知" && <NotifyPanel />}
          {category === "隐私与数据" && (
            <>
              <PrivacyPanel />
              <section className="panel">
                <h2>本机数据</h2>
                <dl>
                  <dt>数据目录</dt>
                  <dd>{info?.dataDir}</dd>
                  <dt>数据库大小</dt>
                  <dd>{info ? fmtBytes(info.dbBytes) : ""}</dd>
                  <dt>版本</dt>
                  <dd>{info?.version}</dd>
                </dl>
              </section>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
