import { useEffect, useRef, useState } from "react";
import { api, errText } from "../api";
import { fmtDateTime, scopesText } from "../format";
import { PAUSED_BINDING_NOTE } from "../site-sources";
import type { ProductInfo, Site } from "../types";

import { SourceBinding } from "./SourceBinding";
import { useConfirmation } from "./ConfirmDialog";

type Props = { site: Site; paused?: boolean; onChanged: () => void; onError: (msg: string) => void };

function BindingPaused({ bound, paused }: { bound: string; paused?: boolean }) {
  return bound && paused ? <small className="binding-note" role="status">{PAUSED_BINDING_NOTE}</small> : null;
}

/** The site's data source bindings and their local data handling. */
export function BindSources({ site, paused, onChanged, only }: { site: Site; paused?: boolean; onChanged: () => void; only?: "ga" | "bing" }) {
  const [err, setErr] = useState("");
  return (
    <section className="panel">
      <h2>数据源</h2>
      {!only && site.gscProperty && <SourceBinding source="gsc" site={site} paused={paused} onChanged={onChanged} />}
      {(!only || only === "ga") && <SourceBinding source="ga" site={site} paused={paused} onChanged={onChanged} />}
      {(!only || only === "bing") && <SourceBinding source="bing" site={site} paused={paused} onChanged={onChanged} />}
      {!only && <BindMXDP site={site} paused={paused} onChanged={onChanged} onError={setErr} />}
      {err && <p className="error">{err}</p>}
      {only ? <p className="src-note">数据只保存在这台电脑上。{paused ? "同步已暂停，到 设置 → 同步 取消暂停。" : "绑定后立即开始同步。"}</p> : <p className="src-note">
        GA4、Bing 和产品数据也只保存在这台电脑上。{paused ? "同步已暂停，绑定后需到 设置 → 同步 取消暂停。" : "绑定后立即开始同步。"}GA4 回填 16 个月，Bing 只提供最近几个月；产品数据（MXDP）填产品地址和只读
        token，token 存在系统钥匙串里。
      </p>}
    </section>
  );
}

/** The product data (MXDP) row: the product's address and a read token.
 * The token is only sent to ProductService.Connect (which keeps it in the
 * keychain); it is never shown again, and the field is cleared afterwards. */
export function BindMXDP({ site, paused, onChanged, onError }: Props) {
  const [editing, setEditing] = useState(false);
  const [info, setInfo] = useState<ProductInfo | null>(null);
  // The info request has answered (or failed): stop saying it is loading.
  const [settled, setSettled] = useState(false);
  const [base, setBase] = useState("");
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const locked = useRef(false);
  const [confirm, dialog] = useConfirmation();

  useEffect(() => {
    if (!site.mxdpBase) {
      setInfo(null);
      return;
    }
    let live = true;
    setInfo(null);
    setSettled(false);
    api.productInfo(site.id)
      .then((i) => live && setInfo(i))
      .catch((e) => live && onError(errText(e)))
      .finally(() => live && setSettled(true));
    return () => { live = false; };
  }, [site.id, site.mxdpBase, onError]);

  const close = () => { setEditing(false); setToken(""); };
  const connect = async () => {
    if (locked.current) return;
    locked.current = true;
    onError("");
    setBusy(true);
    try {
      setInfo(await api.connectProduct(site.id, base, token));
      close();
      onChanged();
    } catch (e) {
      onError(errText(e));
      throw e;
    } finally {
      setToken("");
      setBusy(false);
      locked.current = false;
    }
  };
  const disconnect = async () => {
    if (locked.current) return;
    locked.current = true;
    setBusy(true);
    onError("");
    try {
      await api.disconnectProduct(site.id);
      setInfo(null);
      onChanged();
    } catch (e) {
      onError(errText(e));
      throw e;
    } finally {
      locked.current = false;
      setBusy(false);
    }
  };

  const requestConnect = () => {
    if (site.mxdpBase) {
      confirm({ title: `更新产品数据连接 · ${site.host}`, confirmLabel: "确认连接并同步", description: <p>当前地址：{site.mxdpBase}。更换为 {base} 时，将删除此站点在本机的产品信息、用户、事件、错误、接口、AI 数据及同步记录，需要重新同步。同一地址只更新 token。</p>, action: connect });
    } else { void connect().catch(() => {}); }
  };
  if (!editing) {
    const p = info?.product;
    return (
      <>
      <div className="src-row">
        <span className="src-name">产品数据（MXDP）</span>
        {site.mxdpBase ? (
          <span className="src-main">
            <span>{p ? `${p.name || p.productId} · 版本 ${p.currentRelease || "—"}` : settled ? "还没有读到产品信息" : "读取产品信息…"}</span>
            <small className="mono">{site.mxdpBase}{p ? ` · 权限：${scopesText(p.scopes)}` : ""}{info?.syncedAt ? ` · 同步于 ${fmtDateTime(info.syncedAt)}` : ""}</small>
          </span>
        ) : <span className="mono">未绑定</span>}
        <span className="grow" />
        <button className="btn" disabled={busy} onClick={() => { setBase(site.mxdpBase || ""); setEditing(true); }}>{site.mxdpBase ? "更换" : "绑定"}</button>
        {site.mxdpBase && <button className="btn" disabled={busy} onClick={(e) => { e.currentTarget.focus(); confirm({ title: `解绑产品数据 · ${site.host}`, confirmLabel: "删除本地数据并解绑", description: <p>将删除此站点在本机的产品信息、用户、事件、错误、接口、AI 数据及同步记录，并删除系统钥匙串中的产品 token。其他数据源、关键词、会话、任务和报告保留。</p>, action: disconnect }); }}>{busy ? "正在解绑…" : "解绑"}</button>}
        <BindingPaused bound={site.mxdpBase} paused={paused} />
      </div>
      {dialog}
      </>
    );
  }
  const ready = Boolean(base.trim() && token.trim()) && !busy;
  return (
    <>
    <div className="src-row">
      <span className="src-name">产品数据（MXDP）</span>
      <input className="input" placeholder="产品地址，如 https://app.example.com" value={base} onChange={(e) => setBase(e.target.value)}
        spellCheck={false} autoComplete="off" />
      <input className="input" type="password" placeholder="MXDP token" value={token} onChange={(e) => setToken(e.target.value)}
        onKeyDown={(e) => { if (e.key === "Enter" && ready) requestConnect(); }} spellCheck={false} autoComplete="off" aria-label="MXDP token" />
      <span className="grow" />
      <button className="btn" disabled={busy} onClick={close}>取消</button>
      <button className="btn primary" disabled={!ready} onClick={(e) => { e.currentTarget.focus(); requestConnect(); }}>{busy ? "连接中…" : "连接并同步"}</button>
    </div>
    {dialog}
    {site.mxdpBase && <p className="hint">换成另一个地址会删掉这个站点在本机已有的产品数据；同一个地址只更新 token。</p>}
    </>
  );
}
