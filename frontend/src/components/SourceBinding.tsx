import { CancelError } from "@wailsio/runtime";
import { useEffect, useRef, useState } from "react";
import { api, errText, openURL, type Cancellable } from "../api";
import { guessBingSite, guessGAProperty, guessProperty } from "../format";
import { PAUSED_BINDING_NOTE } from "../site-sources";
import type { Connection, Site } from "../types";
import { useConfirmation } from "./ConfirmDialog";
import { useTabActive } from "../navigation";
import { GoogleAuthLink } from "./GoogleAuthLink";

type Source = "gsc" | "ga" | "bing";
const labels = { gsc: "Search Console", ga: "GA4", bing: "Bing" };
const data = { gsc: "Search Console 每日、查询词、页面数据和同步记录", ga: "GA4 流量数据和同步记录", bing: "Bing 每日、查询词、页面数据和同步记录" };
type Resource = { value: string; label: string };

/** Shared account/resource selection, scoped to the account that actually finished loading. */
export function SourceBinding({ source, site, onChanged, paused, initialEditing = false }: {
  source: Source; site: Site; onChanged: () => void; paused?: boolean; initialEditing?: boolean;
}) {
  const active = useTabActive();
  const label = labels[source];
  const bound = source === "gsc" ? site.gscProperty : source === "ga" ? site.gaProperty : site.bingSite;
  const owner = source === "gsc" ? site.googleAccount : source === "ga" ? site.gaAccount : site.bingAccount;
  const [editing, setEditing] = useState(initialEditing);
  const [accounts, setAccounts] = useState<Connection[] | null>(null);
  const [account, setAccount] = useState("");
  const [resources, setResources] = useState<{ account: string; items: Resource[] } | null>(null);
  const [target, setTarget] = useState("");
  const [version, setVersion] = useState(0);
  const [accountVersion, setAccountVersion] = useState(0);
  const [resourceError, setResourceError] = useState("");
  const [accountError, setAccountError] = useState("");
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  const locked = useRef(false);
  const connectRef = useRef<Cancellable<Connection> | null>(null);
  const [connecting, setConnecting] = useState(false);
  const [configured, setConfigured] = useState(true);
  const [key, setKey] = useState("");
  const [confirm, dialog] = useConfirmation();

  useEffect(() => {
    let live = true;
    setAccountError("");
    (source === "bing" ? api.bingKeys() : api.connections()).then((items) => {
      if (!live) return;
      setAccounts(items);
      setAccount((a) => items.some((c) => c.account === a) ? a : items.some((c) => c.account === owner) ? owner : items[0]?.account || "");
    }, (e) => { if (live) setAccountError(errText(e)); });
    return () => { live = false; };
  }, [source, owner, accountVersion, active]);
  useEffect(() => {
    if (!editing || source === "bing") return;
    let live = true;
    api.googleConfigured().then((v) => { if (live) setConfigured(v); }, (e) => { if (live) setError(errText(e)); });
    return () => { live = false; };
  }, [editing, source]);
  useEffect(() => {
    if (!editing || !account) return;
    let live = true;
    setResources(null);
    setTarget("");
    setResourceError("");
    const load = async () => {
      if (source === "gsc") {
        const p = await api.properties(account);
        return { items: p.map((r) => ({ value: r.siteUrl, label: r.siteUrl })), guess: guessProperty(p, site.host) };
      }
      if (source === "ga") {
        const p = await api.gaProperties(account);
        return { items: p.map((r) => ({ value: r.property, label: `${r.accountName} / ${r.displayName}（${r.property}）` })), guess: guessGAProperty(p, site.host) };
      }
      const p = await api.bingSites(account);
      return { items: p.map((r) => ({ value: r.url, label: r.url + (r.verified ? "" : "（未验证）") })), guess: guessBingSite(p, site.host) };
    };
    load().then(({ items, guess }) => {
      if (!live) return;
      setResources({ account, items });
      setTarget(account === owner && items.some((r) => r.value === bound) ? bound : guess);
    }, (e) => { if (live) setResourceError(errText(e)); });
    return () => { live = false; };
  }, [editing, account, source, site.host, bound, owner, version]);
  const changeAccount = (value: string) => { setTarget(""); setResources(null); setResourceError(""); setAccount(value); };
  const refresh = () => { setTarget(""); setResources(null); setResourceError(""); setVersion((v) => v + 1); };
  const run = async (action: () => Promise<unknown>) => {
    if (locked.current) return;
    locked.current = true;
    setBusy(true); setError(""); setMessage("");
    try { await action(); } catch (e) { setError(errText(e)); throw e; }
    finally { locked.current = false; setBusy(false); }
  };
  const save = (acc: string, value: string) => run(async () => {
    await (source === "gsc" ? api.bindGSC : source === "ga" ? api.bindGA : api.bindBing)(site.id, acc, value);
    setEditing(false);
    setMessage(value ? paused ? "已绑定；同步已暂停，请在设置中恢复同步。" : "已绑定，开始同步。" : "已解绑，已删除此数据源的本地数据。");
    onChanged();
  });
  const requestSave = (acc: string, value: string) => {
    if (bound && (bound !== value || owner !== acc)) {
      confirm({ title: `${value ? "更换" : "解绑"} ${label} · ${site.host}`, confirmLabel: value ? bound === value ? "更换授权并保留本地数据" : "删除本地数据并更换" : "删除本地数据并解绑",
        description: <><p>当前：{owner} · {bound}</p>{value && <p>更换为：{acc} · {value}</p>}<p>{bound === value ? "资源未变，仅更换授权账号，保留已有本地数据。" : <>将删除此站点在本机的{data[source]}。{value ? "需要重新同步。" : "将停止此数据源的同步。"}</>}其他数据源、关键词、会话、任务和报告保留。</p></>, action: () => save(acc, value) });
    } else { void save(acc, value).catch(() => {}); }
  };
  const connectGoogle = () => {
    if (connectRef.current) { void connectRef.current.cancel(); return; }
    setError(""); setConnecting(true);
    const p = api.connectGoogle(); connectRef.current = p;
    Promise.resolve(p).then((c) => {
      setAccounts((items) => [...(items ?? []).filter((a) => a.account !== c.account), c]);
      changeAccount(c.account); setVersion((v) => v + 1);
    }, (e) => { if (!(e instanceof CancelError)) setError(errText(e)); }).finally(() => { connectRef.current = null; setConnecting(false); });
  };
  const ready = !busy && !connecting && !!account && resources?.account === account && resources.items.some((r) => r.value === target);
  const missing = !!bound && accounts !== null && !accounts.some((a) => a.account === owner);
  const items = resources?.account === account ? resources.items : null;
  return <>
    <div className="src-row">
      <span className="src-name">{label}</span>
      {!editing ? <>
        <span className="src-main mono">{bound ? `${bound} · ${owner}` : "未绑定"}</span>
        <span className="grow" />
        <button className="btn" disabled={busy} onClick={() => { setMessage(""); setEditing(true); }}>{bound ? "更换" : "绑定"}</button>
        {bound && <button className="btn" disabled={busy} onClick={(e) => { e.currentTarget.focus(); requestSave("", ""); }}>{busy ? "正在解绑…" : "解绑"}</button>}
      </> : <>
        <div className="source-editor">
          {accounts === null && !accountError && <p role="status">读取账号列表…</p>}
          {accounts?.length === 0 && <p>先{source === "bing" ? "添加 Bing key" : "连接 Google 账号"}，然后继续为 {site.host} 绑定资源。</p>}
          {!!accounts?.length && <select aria-label={`${label} 账号`} value={account} disabled={busy || connecting} onChange={(e) => changeAccount(e.target.value)}>
            {accounts.map((a) => <option key={a.account} value={a.account}>{a.account}</option>)}
          </select>}
          {account && <>
            <select aria-label={`${label} 资源`} value={target} disabled={!items?.length || busy || connecting} onChange={(e) => setTarget(e.target.value)}>
              <option value="">{resourceError ? "资源读取失败" : !items ? "读取资源列表…" : !items.length ? "此账号没有可读资源" : "请选择资源"}</option>
              {items?.map((r) => <option key={r.value} value={r.value}>{r.label}</option>)}
            </select>
            {!items && !resourceError && <p role="status">正在读取资源列表…</p>}
            {items?.length === 0 && <p>此账号没有可读资源。可以换账号或重新读取。</p>}
            {!!items?.length && !target && <p>未找到与 {site.host} 匹配的资源，请手动确认。</p>}
            {resourceError && <p className="error" role="alert">读取资源失败：{resourceError}</p>}
            <button className="btn" disabled={busy || connecting} onClick={refresh}>重新读取资源</button>
          </>}
          {source === "bing" ? <div className="source-controls">
            <input className="input" aria-label="Bing Webmaster API key" type="password" placeholder="Bing Webmaster API key" value={key} onChange={(e) => setKey(e.target.value)} />
            <button className="btn" disabled={busy || !key.trim()} onClick={() => { void run(async () => {
              const c = await api.addBingKey(key.trim()); setKey(""); setAccountVersion((v) => v + 1); changeAccount(c.account); refresh();
              setMessage(`key 已保存，请继续为 ${site.host} 选择 Bing 站点。`);
            }).catch(() => {}); }}>添加 Bing key</button>
          </div> : <>
            {!configured && <p className="error">尚未配置 Google 登录。请联系站长配置桌面客户端。<button className="btn" onClick={() => { api.refreshGoogleConfig().then(setConfigured, (e) => setError(errText(e))); }}>重新获取配置</button></p>}
            <button className="btn" disabled={!configured || busy} onClick={connectGoogle}>{connecting ? "等待浏览器授权…（取消）" : "连接 Google 账号"}</button>
            <GoogleAuthLink active={connecting} />
            {source === "gsc" && <button className="btn" onClick={() => openURL("https://search.google.com/search-console")}>打开 Search Console</button>}
          </>}
          <div className="source-controls">
            <button className="btn" disabled={busy} onClick={() => setEditing(false)}>取消</button>
            <button className="btn primary" disabled={!ready} onClick={(e) => { e.currentTarget.focus(); if (ready) requestSave(account, target); }}>{busy ? "正在绑定…" : "绑定并开始同步"}</button>
          </div>
        </div>
      </>}
      {bound && paused && <small className="binding-note" role="status">{PAUSED_BINDING_NOTE}</small>}
      {missing && <small className="binding-note st-warn" role="status">需要重新授权：{owner} 已断开，本地数据保留，后续同步已停止。请点「更换」重新连接。</small>}
      {accountError && <p className="error">账号读取失败：{accountError} <button className="btn" onClick={() => setAccountVersion((v) => v + 1)}>重试</button></p>}
      {error && <p className="error" role="alert">{error}</p>}
      {message && <p className="binding-note" role="status">{message}</p>}
    </div>
    {dialog}
  </>;
}
