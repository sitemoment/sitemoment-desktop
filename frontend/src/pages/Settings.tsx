import { CancelError } from "@wailsio/runtime";
import { useEffect, useRef, useState } from "react";
import { api, errText, signedOut, type Cancellable } from "../api";
import { useConfirmation } from "../components/ConfirmDialog";
import { ModelSettingsPanel } from "../components/ModelSettings";
import { fmtBytes } from "../format";
import { UpdatePanel } from "../components/UpdatePanel";
import { NotifyPanel } from "../components/NotifyPanel";
import { PrivacyPanel } from "../components/PrivacyPanel";
import { DevbridgePanel } from "../components/DevbridgePanel";
import { NetworkPanel } from "../components/NetworkPanel";
import { SyncPanel } from "../components/SyncPanel";
import { GoogleAuthLink } from "../components/GoogleAuthLink";
import { sourceNote } from "../site-sources";
import type { Account, Connection, Info, Site } from "../types";

export function SettingsPage(props: {
  account: Account | null; accountState?: "checking" | "ready" | "error"; onRetryAccount?: () => void; info: Info | null; sites: Site[];
  onAccount: (a: Account) => void; onLogin: () => void; onSitesChanged: () => void; onModelChanged: () => void;
  onOpenOverview: (siteId: number) => void;
}) {
  const { account, info, sites } = props;
  const [conns, setConns] = useState<Connection[] | null>(null);
  const [configured, setConfigured] = useState(true);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [connecting, setConnecting] = useState(false);
  const [confirm, dialog] = useConfirmation();
  const locked = useRef(false);
  const [bingKeys, setBingKeys] = useState<Connection[] | null>(null);
  const [bingKey, setBingKey] = useState("");
  // Connect can block up to 5 minutes if the user abandons the browser; keep
  // the cancellable promise around so the button can cancel it (see
  // App.tsx's login and BindGSC for the same pattern).
  const connectRef = useRef<Cancellable<Connection> | null>(null);

  useEffect(() => {
    api.connections().then(setConns, (e) => setErr(errText(e)));
    api.googleConfigured().then(setConfigured, (e) => setErr(errText(e)));
    api.bingKeys().then(setBingKeys, (e) => setErr(errText(e)));
  }, []);

  const guard = (fn: () => Promise<void>) => async () => {
    if (locked.current) return;
    locked.current = true;
    setBusy(true);
    setErr("");
    try { await fn(); } catch (e) { setErr(errText(e)); } finally { locked.current = false; setBusy(false); }
  };
  const logout = guard(async () => { await api.logout(); props.onAccount(signedOut); });
  const connect = () => {
    if (connectRef.current) {
      connectRef.current.cancel();
      return;
    }
    setErr("");
    setConnecting(true);
    const p = api.connectGoogle();
    connectRef.current = p;
    Promise.resolve(p).then(
      async () => setConns(await api.connections()),
      (e) => {
        if (!(e instanceof CancelError)) setErr(errText(e));
      },
    ).finally(() => {
      connectRef.current = null;
      setConnecting(false);
    });
  };
  const affectedSites = (items: Site[]) => items.length ? <ul>{items.map((s) => <li key={s.id}>{s.host}</li>)}</ul> : <p>没有绑定此凭据的站点。</p>;
  const disconnect = (a: string) => confirm({
    title: `断开 Google 账号 ${a}`, confirmLabel: "断开账号并停止后续同步",
    description: <><p>此账号在所有站点共享。以下站点的 Search Console / GA4 后续同步将停止，本地数据和绑定保留，重新授权后可恢复：</p>{affectedSites(sites.filter((s) => (s.gscProperty && s.googleAccount === a) || (s.gaProperty && s.gaAccount === a)))}</>,
    action: async () => { await api.disconnectGoogle(a); setConns(await api.connections()); props.onSitesChanged(); },
  });
  const refreshGoogleConfig = guard(async () => { setConfigured(await api.refreshGoogleConfig()); });
  const addBing = guard(async () => {
    await api.addBingKey(bingKey);
    setBingKey("");
    setBingKeys(await api.bingKeys());
  });
  const removeBing = (a: string) => confirm({
    title: `删除 Bing key ${a}`, confirmLabel: "删除 key 并停止后续同步",
    description: <><p>此 key 在所有站点共享。以下站点的 Bing 后续同步将停止，本地数据和绑定保留，重新添加 key 后可恢复；关键词工作台也将无法使用此 key 获取免费搜索量。</p>{affectedSites(sites.filter((s) => s.bingSite && s.bingAccount === a))}</>,
    action: async () => { await api.removeBingKey(a); setBingKeys(await api.bingKeys()); props.onSitesChanged(); },
  });
  const remove = (s: Site) => confirm({
    title: `删除站点 ${s.host}`, confirmLabel: "删除站点及本地数据",
    description: <><p>将永久删除这台电脑上的以下内容，无法撤销：</p><ul><li>此站点的全部数据源绑定、同步数据及同步记录</li><li>关键词及已获取的指标、备注</li><li>Agent 会话、消息及工具调用记录</li><li>体检记录、问题及页面、任务、报告和站点通知</li><li>系统钥匙串中的产品 token</li></ul><p>Google 账号、Bing key 和其他站点保留；已导出的文件不受影响。</p></>,
    action: async () => { await api.removeSite(s.id); props.onSitesChanged(); },
  });

  return (
    <div className="content settings">
      {err && <p className="error">{err}</p>}
      <section className="panel">
        <h2>SiteMoment 账号</h2>
        {account?.signedIn ? (
          <div className="row"><span>{account.email} · {account.plan || "free"}</span><button className="btn" disabled={busy} onClick={logout}>退出登录</button></div>
        ) : props.accountState === "checking" ? <p role="status">检查登录中…</p>
          : props.accountState === "error" ? <p role="status">账号暂时读取失败 <button className="btn" onClick={props.onRetryAccount}>重试</button></p>
          : (
          <>
            <p>登录后可以使用托管模型和 SiteMoment 的付费 SEO 数据。站点数据和 Google 授权始终只保存在这台电脑上。</p>
            <button className="btn primary" onClick={props.onLogin}>登录 SiteMoment</button>
          </>
        )}
      </section>
      <ModelSettingsPanel account={account} onChanged={props.onModelChanged} />
      <section className="panel">
        <h2>Google 账号</h2>
        {conns?.map((c) => (
          <div className="row" key={c.account}><span className="mono">{c.account}</span><button className="btn" disabled={busy} onClick={(e) => { e.currentTarget.focus(); disconnect(c.account); }}>断开</button></div>
        ))}
        {!configured && (
          <p className="error">
            SiteMoment 还没有配置 Google 登录。请联系站长在后台（sitemoment.com/admx → 桌面客户端）设置。
            {" "}<button className="btn" disabled={busy} onClick={refreshGoogleConfig}>重新获取</button>
          </p>
        )}
        <div className="row"><button className="btn" disabled={!configured} onClick={connect}>{connecting ? "等待浏览器里完成授权…（取消）" : "连接 Google 账号"}</button></div>
        <GoogleAuthLink active={connecting} />
        {conns !== null && sites.filter((s) => (s.gscProperty && !conns.some((c) => c.account === s.googleAccount)) || (s.gaProperty && !conns.some((c) => c.account === s.gaAccount))).map((s) => <p className="st-warn" key={s.id}>{s.host}：需要重新授权 Google，本地数据保留，后续同步已停止。</p>)}
        {!!conns?.length && sites.filter((s) => !s.gscProperty).map((s) => (
          <div className="row" key={s.id}>
            <span>还差一步：到 概览 为 {s.host} 选择 Search Console 资源</span>
            <button className="btn" onClick={() => props.onOpenOverview(s.id)}>前往概览</button>
          </div>
        ))}
      </section>
      <section className="panel">
        <h2>Bing Webmaster</h2>
        <p>在 Bing Webmaster Tools 的「设置 → API 访问」里生成 API key，粘贴到这里。key 只保存在系统钥匙串里，一个 key 可以读这个 Bing 账号下的全部站点。关键词工作台的免费搜索量也用它。</p>
        {bingKeys?.map((k) => (
          <div className="row" key={k.account}><span className="mono">{k.account}</span><button className="btn" disabled={busy} onClick={(e) => { e.currentTarget.focus(); removeBing(k.account); }}>删除</button></div>
        ))}
        <div className="row">
          <input className="input" type="password" placeholder="Bing Webmaster API key" value={bingKey} onChange={(e) => setBingKey(e.target.value)} />
          <button className="btn" disabled={busy || !bingKey.trim()} onClick={addBing}>{busy ? "检查中…" : "添加"}</button>
        </div>
        {!!bingKeys?.length && sites.filter((s) => !s.bingSite).map((s) => <div className="row" key={s.id}><span>key 已就绪，继续为 {s.host} 绑定 Bing 站点</span><button className="btn" onClick={() => props.onOpenOverview(s.id)}>前往绑定</button></div>)}
        {bingKeys !== null && sites.filter((s) => s.bingSite && !bingKeys.some((k) => k.account === s.bingAccount)).map((s) => <p className="st-warn" key={s.id}>{s.host}：需要重新添加 Bing key，本地数据保留，后续同步已停止。</p>)}
      </section>
      <section className="panel">
        <h2>站点</h2>
        {sites.map((s) => (
          <div className="row" key={s.id}>
            <span className="mono" style={{ minWidth: 220 }}>{s.host}</span>
            <span>{sourceNote(s)}</span>
            <span style={{ flex: 1 }} />
            <button className="btn" disabled={busy} onClick={(e) => { e.currentTarget.focus(); remove(s); }}>删除</button>
          </div>
        ))}
      </section>
      {dialog}
      <SyncPanel />
      <NetworkPanel />
 <DevbridgePanel />
      <UpdatePanel />
      <NotifyPanel />
      <PrivacyPanel />
      <section className="panel">
        <h2>本机数据</h2>
        <dl>
          <dt>数据目录</dt><dd>{info?.dataDir}</dd>
          <dt>数据库大小</dt><dd>{info ? fmtBytes(info.dbBytes) : ""}</dd>
          <dt>版本</dt><dd>{info?.version}</dd>
        </dl>
      </section>
    </div>
  );
}
