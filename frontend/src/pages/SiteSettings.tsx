import { useEffect, useRef, useState } from "react";
import { api, errText } from "../api";
import { SourceBinding } from "../components/SourceBinding";
import { BindMXDP } from "../components/BindMXDP";
import { BindCloudflare } from "../components/BindCloudflare";
import { DevbridgePanel } from "../components/DevbridgePanel";
import { OutreachSettings } from "../components/OutreachSettings";
import { useSiteDeletion } from "../components/SiteDeletion";
import type { BindingSource } from "../navigation";
import type { Site } from "../types";

export function SiteSettingsPage({
  site,
  paused,
  onChanged,
  source,
  jump,
}: {
  site: Site;
  paused: boolean;
  onChanged: () => void | Promise<void>;
  source?: BindingSource;
  jump: number;
}) {
  const root = useRef<HTMLDivElement>(null);
  const [error, setError] = useState("");
  const [checking, setChecking] = useState(false);
  const [remove, dialog] = useSiteDeletion(onChanged);
  useEffect(() => {
    if (!source) return;
    const row = root.current?.querySelector<HTMLElement>(`[data-source="${source}"]`);
    row?.scrollIntoView?.({ block: "center" });
    row?.focus({ preventScroll: true });
  }, [source, jump]);
  return (
    <div className="content site-settings" ref={root}>
      {error && (
        <p className="error kw-msg" role="alert">
          {error}
        </p>
      )}
      <section className="panel">
        <h2>数据源</h2>
        <p className="src-note">为 {site.host} 绑定数据源，绑定后自动同步到本机。</p>
        {(["gsc", "ga", "bing"] as const).map((s) => (
          <div key={s} data-source={s} tabIndex={-1}>
            <SourceBinding source={s} site={site} paused={paused} onChanged={onChanged} />
          </div>
        ))}
        <div data-source="mxdp" tabIndex={-1}>
          <BindMXDP site={site} paused={paused} onChanged={onChanged} onError={setError} />
        </div>
        <div data-source="cf" tabIndex={-1}>
          <BindCloudflare site={site} onChanged={onChanged} onError={setError} />
        </div>
      </section>
      <OutreachSettings site={site} />
      <DevbridgePanel siteId={site.id} />
      <section className="panel">
        <h2>体检</h2>
        <div className="src-row">
          <span className="src-name">每天体检</span>
          <span className="mono grow">08:00 · 最多 300 页</span>
          <button
            className="btn"
            disabled={checking}
            onClick={async () => {
              setChecking(true);
              setError("");
              try {
                await api.runHealth(site.id);
              } catch (e) {
                setError(errText(e));
              } finally {
                setChecking(false);
              }
            }}
          >
            {checking ? "正在启动…" : "立即体检"}
          </button>
        </div>
      </section>
      <section className="panel danger-panel">
        <h2>危险操作</h2>
        <div className="src-row">
          <span className="src-name">删除这个站点</span>
          <span className="grow src-note">
            删除本机上这个站点的全部同步数据、关键词、会话、体检、任务和报告（标签也会关闭）
          </span>
          <button
            className="btn danger"
            onClick={(e) => {
              e.currentTarget.focus();
              remove(site);
            }}
          >
            删除站点…
          </button>
        </div>
      </section>
      {dialog}
    </div>
  );
}
