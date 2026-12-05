import { useEffect, useState } from "react";
import { api, errText } from "../api";
import type { CFZone, Connection, Site } from "../types";

export function BindCloudflare({
  site,
  onChanged,
  onError,
}: {
  site: Site;
  onChanged: () => void | Promise<void>;
  onError: (msg: string) => void;
}) {
  const [keys, setKeys] = useState<Connection[]>([]);
  const [picking, setPicking] = useState(false);
  const [account, setAccount] = useState(site.cfAccount || "");
  const [zones, setZones] = useState<CFZone[]>([]);
  const [zoneId, setZoneId] = useState(site.cfZoneId || "");
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    api.cfKeys?.().then((list) => {
      const ks = list ?? [];
      setKeys(ks);
      if (!account && ks.length > 0) setAccount(ks[0].account);
    }).catch(() => {});
  }, [picking]);

  useEffect(() => {
    if (!picking || !account) return;
    let live = true;
    setLoading(true);
    api.cfZones?.(account)
      .then((zs) => {
        if (!live) return;
        const list = zs ?? [];
        setZones(list);
        const match = list.find((z) => site.host === z.name || site.host.endsWith("." + z.name));
        if (match) setZoneId(match.id);
        else if (!zoneId && list.length > 0) setZoneId(list[0].id);
      })
      .catch((e) => { if (live) onError(errText(e)); })
      .finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [picking, account, site.host]);

  const save = async () => {
    const z = zones.find((x) => x.id === zoneId);
    if (!account || !z) return;
    setSaving(true);
    onError("");
    try {
      await api.bindCloudflare(site.id, account, z.id, z.name);
      setPicking(false);
      await onChanged();
    } catch (e) {
      onError(errText(e));
    } finally {
      setSaving(false);
    }
  };

  const unbind = async () => {
    setSaving(true);
    onError("");
    try {
      await api.bindCloudflare(site.id, "", "", "");
      await onChanged();
    } catch (e) {
      onError(errText(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="src-row" style={{ flexWrap: "wrap" }}>
      <span className="src-name">Cloudflare（Free）</span>
      {site.cfZoneId ? (
        <>
          <span className="mono grow">
            {site.cfZoneName || site.cfZoneId} <span className="src-note">({site.cfAccount})</span>
          </span>
          <button className="btn" disabled={saving} onClick={() => setPicking((v) => !v)}>
            {picking ? "取消" : "更换 Zone"}
          </button>
          <button className="btn" disabled={saving} onClick={unbind}>
            解绑
          </button>
        </>
      ) : (
        <>
          <span className="src-note grow">未绑定 · 绑定后可查看边缘缓存命中率、5xx 与真实流量</span>
          <button className="btn" disabled={saving} onClick={() => setPicking((v) => !v)}>
            {picking ? "取消" : "绑定 Cloudflare"}
          </button>
        </>
      )}
      {picking && (
        <div className="row" style={{ width: "100%", marginTop: 8 }}>
          {keys.length === 0 ? (
            <span className="src-note">
              还没有 Cloudflare Token，请先到右上角「⚙ 设置 → 数据源账号」添加只读 API Token（权限勾选 Zone:Read + Analytics:Read）。
            </span>
          ) : (
            <>
              <select className="input" value={account} onChange={(e) => setAccount(e.target.value)}>
                {keys.map((k) => (
                  <option key={k.account} value={k.account}>{k.account}</option>
                ))}
              </select>
              <select className="input grow" value={zoneId} disabled={loading} onChange={(e) => setZoneId(e.target.value)}>
                {loading ? <option>正在读取 Zones…</option> : zones.map((z) => (
                  <option key={z.id} value={z.id}>{z.name} ({z.status})</option>
                ))}
              </select>
              <button className="btn primary" disabled={saving || loading || !zoneId} onClick={save}>
                {saving ? "保存并同步中…" : "保存绑定"}
              </button>
            </>
          )}
        </div>
      )}
    </div>
  );
}
