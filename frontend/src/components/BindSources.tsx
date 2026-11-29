import { useEffect, useState } from "react";
import { api, errText } from "../api";
import { fmtDateTime, guessBingSite, guessGAProperty, scopesText } from "../format";
import { PAUSED_BINDING_NOTE } from "../site-sources";
import type { BingSite, Connection, GAProperty, ProductInfo, Site } from "../types";

type Props = { site: Site; paused?: boolean; onChanged: () => void; onError: (msg: string) => void };

function BindingPaused({ bound, paused }: { bound: string; paused?: boolean }) {
  return bound && paused ? <small className="binding-note" role="status">{PAUSED_BINDING_NOTE}</small> : null;
}

/** The site's data sources: Search Console (bound on its own page), GA4, Bing and product data (MXDP). */
export function BindSources({ site, paused, onChanged, only }: { site: Site; paused?: boolean; onChanged: () => void; only?: "ga" | "bing" }) {
  const [err, setErr] = useState("");
  return (
    <section className="panel">
      <h2>数据源</h2>
      {!only && <div className="src-row">
        <span className="src-name">Search Console</span>
        <span className="mono">{site.gscProperty || "未绑定"}</span>
        <BindingPaused bound={site.gscProperty} paused={paused} />
      </div>}
      {(!only || only === "ga") && <BindGA site={site} paused={paused} onChanged={onChanged} onError={setErr} />}
      {(!only || only === "bing") && <BindBing site={site} paused={paused} onChanged={onChanged} onError={setErr} />}
      {!only && <BindMXDP site={site} paused={paused} onChanged={onChanged} onError={setErr} />}
      {err && <p className="error">{err}</p>}
      {only ? <p className="src-note">数据只保存在这台电脑上。{paused ? "同步已暂停，到 设置 → 同步 取消暂停。" : "绑定后立即开始同步。"}</p> : <p className="src-note">
        GA4、Bing 和产品数据也只保存在这台电脑上。{paused ? "同步已暂停，绑定后需到 设置 → 同步 取消暂停。" : "绑定后立即开始同步。"}GA4 回填 16 个月，Bing 只提供最近几个月；产品数据（MXDP）填产品地址和只读
        token，token 存在系统钥匙串里。
      </p>}
    </section>
  );
}

function BindGA({ site, paused, onChanged, onError }: Props) {
  const [editing, setEditing] = useState(false);
  const [conns, setConns] = useState<Connection[] | null>(null);
  const [account, setAccount] = useState("");
  const [props, setProps] = useState<GAProperty[] | null>(null);
  const [prop, setProp] = useState("");

  useEffect(() => {
    if (!editing) return;
    let live = true;
    api.connections().then((c) => {
      if (!live) return;
      setConns(c);
      setAccount(site.gaAccount || site.googleAccount || c[0]?.account || "");
    }).catch((e) => { if (live) onError(errText(e)); });
    return () => { live = false; };
  }, [editing, site.gaAccount, site.googleAccount, onError]);
  useEffect(() => {
    if (!editing || !account) return;
    let live = true;
    setProps(null);
    api.gaProperties(account)
      .then((p) => { if (live) { setProps(p); setProp(site.gaProperty || guessGAProperty(p, site.host)); } })
      .catch((e) => { if (live) { setProps([]); onError(errText(e)); } });
    return () => { live = false; };
  }, [editing, account, site.host, site.gaProperty, onError]);

  const save = async (acc: string, p: string) => {
    onError("");
    try {
      await api.bindGA(site.id, acc, p);
      setEditing(false);
      onChanged();
    } catch (e) {
      onError(errText(e));
    }
  };

  if (!editing) {
    return (
      <div className="src-row">
        <span className="src-name">GA4</span>
        <span className="mono">{site.gaProperty ? `${site.gaProperty} · ${site.gaAccount}` : "未绑定"}</span>
        <span className="grow" />
        <button className="btn" onClick={() => setEditing(true)}>{site.gaProperty ? "更换" : "绑定"}</button>
        {site.gaProperty && <button className="btn" onClick={() => save("", "")}>解绑</button>}
        <BindingPaused bound={site.gaProperty} paused={paused} />
      </div>
    );
  }
  return (
    <div className="src-row">
      <span className="src-name">GA4</span>
      {conns !== null && conns.length === 0 ? (
        <span>先在「设置」里连接 Google 账号</span>
      ) : (
        <>
          <select value={account} onChange={(e) => setAccount(e.target.value)}>
            {(conns ?? []).map((c) => <option key={c.account} value={c.account}>{c.account}</option>)}
          </select>
          <select value={prop} onChange={(e) => setProp(e.target.value)} disabled={!props || props.length === 0}>
            {props === null && <option value="">读取媒体资源…</option>}
            {props?.length === 0 && <option value="">这个账号下没有可读的 GA4 媒体资源</option>}
            {props?.map((p) => (
              <option key={p.property} value={p.property}>{p.accountName} / {p.displayName}（{p.property.replace("properties/", "")}）</option>
            ))}
          </select>
        </>
      )}
      <span className="grow" />
      <button className="btn" onClick={() => setEditing(false)}>取消</button>
      <button className="btn primary" disabled={!account || !prop} onClick={() => save(account, prop)}>绑定并同步</button>
    </div>
  );
}

function BindBing({ site, paused, onChanged, onError }: Props) {
  const [editing, setEditing] = useState(false);
  const [keys, setKeys] = useState<Connection[] | null>(null);
  const [account, setAccount] = useState("");
  const [sites, setSites] = useState<BingSite[] | null>(null);
  const [url, setUrl] = useState("");

  useEffect(() => {
    if (!editing) return;
    let live = true;
    api.bingKeys().then((k) => {
      if (!live) return;
      setKeys(k);
      setAccount(site.bingAccount || k[0]?.account || "");
    }).catch((e) => { if (live) onError(errText(e)); });
    return () => { live = false; };
  }, [editing, site.bingAccount, onError]);
  useEffect(() => {
    if (!editing || !account) return;
    let live = true;
    setSites(null);
    api.bingSites(account)
      .then((s) => { if (live) { setSites(s); setUrl(site.bingSite || guessBingSite(s, site.host) || s[0]?.url || ""); } })
      .catch((e) => { if (live) { setSites([]); onError(errText(e)); } });
    return () => { live = false; };
  }, [editing, account, site.host, site.bingSite, onError]);

  const save = async (acc: string, u: string) => {
    onError("");
    try {
      await api.bindBing(site.id, acc, u);
      setEditing(false);
      onChanged();
    } catch (e) {
      onError(errText(e));
    }
  };

  if (!editing) {
    return (
      <div className="src-row">
        <span className="src-name">Bing</span>
        <span className="mono">{site.bingSite ? `${site.bingSite} · ${site.bingAccount}` : "未绑定"}</span>
        <span className="grow" />
        <button className="btn" onClick={() => setEditing(true)}>{site.bingSite ? "更换" : "绑定"}</button>
        {site.bingSite && <button className="btn" onClick={() => save("", "")}>解绑</button>}
        <BindingPaused bound={site.bingSite} paused={paused} />
      </div>
    );
  }
  return (
    <div className="src-row">
      <span className="src-name">Bing</span>
      {keys !== null && keys.length === 0 ? (
        <span>先在「设置 → Bing Webmaster」里添加 API key</span>
      ) : (
        <>
          <select value={account} onChange={(e) => setAccount(e.target.value)}>
            {(keys ?? []).map((k) => <option key={k.account} value={k.account}>{k.account}</option>)}
          </select>
          <select value={url} onChange={(e) => setUrl(e.target.value)} disabled={!sites || sites.length === 0}>
            {sites === null && <option value="">读取站点…</option>}
            {sites?.length === 0 && <option value="">这个 key 下没有站点</option>}
            {sites?.map((s) => <option key={s.url} value={s.url}>{s.url}{s.verified ? "" : "（未验证）"}</option>)}
          </select>
        </>
      )}
      <span className="grow" />
      <button className="btn" onClick={() => setEditing(false)}>取消</button>
      <button className="btn primary" disabled={!account || !url} onClick={() => save(account, url)}>绑定并同步</button>
    </div>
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
    onError("");
    setBusy(true);
    try {
      setInfo(await api.connectProduct(site.id, base, token));
      close();
      onChanged();
    } catch (e) {
      onError(errText(e));
    } finally {
      setToken("");
      setBusy(false);
    }
  };
  const disconnect = async () => {
    onError("");
    try {
      await api.disconnectProduct(site.id);
      setInfo(null);
      onChanged();
    } catch (e) {
      onError(errText(e));
    }
  };

  if (!editing) {
    const p = info?.product;
    return (
      <div className="src-row">
        <span className="src-name">产品数据（MXDP）</span>
        {site.mxdpBase ? (
          <span className="src-main">
            <span>{p ? `${p.name || p.productId} · 版本 ${p.currentRelease || "—"}` : settled ? "还没有读到产品信息" : "读取产品信息…"}</span>
            <small className="mono">{site.mxdpBase}{p ? ` · 权限：${scopesText(p.scopes)}` : ""}{info?.syncedAt ? ` · 同步于 ${fmtDateTime(info.syncedAt)}` : ""}</small>
          </span>
        ) : <span className="mono">未绑定</span>}
        <span className="grow" />
        <button className="btn" onClick={() => { setBase(site.mxdpBase || ""); setEditing(true); }}>{site.mxdpBase ? "更换" : "绑定"}</button>
        {site.mxdpBase && <button className="btn" onClick={disconnect}>解绑</button>}
        <BindingPaused bound={site.mxdpBase} paused={paused} />
      </div>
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
        onKeyDown={(e) => { if (e.key === "Enter" && ready) connect(); }} spellCheck={false} autoComplete="off" aria-label="MXDP token" />
      <span className="grow" />
      <button className="btn" onClick={close}>取消</button>
      <button className="btn primary" disabled={!ready} onClick={connect}>{busy ? "连接中…" : "连接并同步"}</button>
    </div>
    {site.mxdpBase && <p className="hint">换成另一个地址会删掉这个站点在本机已有的产品数据；同一个地址只更新 token。</p>}
    </>
  );
}
