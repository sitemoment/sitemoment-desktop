import { useEffect, useState } from "react";
import { api, errText } from "../api";
import { openSettingsEvent } from "../outreach-projects";
import type { Site } from "../types";

type SMTPItem = { id: string; name: string; settings?: Record<string, unknown>; status?: string };

/** 站点设置 → 外联: physical per-domain outreach directory (<DataDir>/sites/<host>/outreach),
 *  per-domain default SMTP sender account, and optional extra legacy projects assigned to this site. */
export function OutreachSettings({ site }: { site: Site }) {
  const [projects, setProjects] = useState<string[] | null>(null);
  const [byHost, setByHost] = useState<Record<string, string[]>>({});
  const [smtpByHost, setSmtpByHost] = useState<Record<string, string>>({});
  const [smtpAccounts, setSmtpAccounts] = useState<SMTPItem[]>([]);
  const [workspacePath, setWorkspacePath] = useState("");
  const [hosts, setHosts] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let live = true;
    Promise.resolve()
      .then(() =>
        Promise.all([
          api.outreachWorkspaceProjects().catch(() => []),
          api.outreachProjects().catch(() => ({})),
          api.sites().catch(() => []),
          api.outreachSiteSmtp?.().catch(() => ({})) ?? Promise.resolve({}),
          api.outreachSMTPAccounts?.().catch(() => []) ?? Promise.resolve([]),
          api.outreachSiteWorkspacePath?.(site.host).catch(() => "") ?? Promise.resolve(""),
        ]),
      )
      .then(
        ([p, m, sites, smtpMap, smtps, wsPath]) => {
          if (!live) return;
          setProjects(p);
          setByHost(m);
          setHosts((sites ?? []).map((x) => x.host.toLowerCase()));
          setSmtpByHost(smtpMap);
          setSmtpAccounts(smtps);
          setWorkspacePath(wsPath);
        },
        (e) => live && setError(errText(e)),
      );
    return () => {
      live = false;
    };
  }, [site.host]);

  const mine = byHost[site.host] ?? [];
  const defaultSmtp = smtpByHost[site.host] ?? "";
  // A project belongs to one site: another site's own project, or one it took, isn't offered.
  const taken = new Map<string, string>();
  for (const [host, list] of Object.entries(byHost)) if (host !== site.host) for (const p of list) taken.set(p, host);
  // Every site's own project (its host) is that site's alone.
  const others = (projects ?? []).filter((p) => p.toLowerCase() !== site.host.toLowerCase() && !hosts.includes(p.toLowerCase()));

  const toggle = async (project: string, on: boolean) => {
    const next = { ...byHost, [site.host]: on ? [...mine, project] : mine.filter((p) => p !== project) };
    setSaving(true);
    setError("");
    try {
      await api.saveOutreachProjects(next);
      setByHost(next);
    } catch (e) {
      setError(errText(e));
    } finally {
      setSaving(false);
    }
  };

  const changeDefaultSmtp = async (smtpId: string) => {
    const next = { ...smtpByHost };
    if (smtpId) next[site.host] = smtpId;
    else delete next[site.host];
    setSaving(true);
    setError("");
    try {
      await api.saveOutreachSiteSmtp(next);
      setSmtpByHost(next);
    } catch (e) {
      setError(errText(e));
    } finally {
      setSaving(false);
    }
  };

  const revealDir = async () => {
    setSaving(true);
    setError("");
    try {
      await api.revealOutreachSiteWorkspace(site.host, [site.host, ...mine]);
    } catch (e) {
      setError(errText(e));
    } finally {
      setSaving(false);
    }
  };

  const smtpLabel = (a: SMTPItem) => {
    const from = String(a.settings?.from || a.settings?.from_address || a.settings?.username || "");
    return from && from !== a.name ? `${a.name} (${from})` : a.name || from || a.id;
  };

  return (
    <section className="panel">
      <h2>外联（域名独立工作区）</h2>
      <p className="src-note">
        {site.host} 拥有独立的外联物理目录，联系人、档案、草稿、记忆与项目简报完全按域名隔离存放；打开外联页时右侧 CLI Agent 也会直接在此目录启动。
      </p>
      {error && (
        <p className="error kw-msg" role="alert">
          {error}
        </p>
      )}
      {workspacePath && (
        <div className="src-row" style={{ marginTop: 8 }}>
          <div className="src-main grow">
            <span className="src-name">独立外联目录</span>
            <small className="mono">{workspacePath}</small>
          </div>
          <button className="btn" disabled={saving} onClick={() => void revealDir()}>
            在 Finder 中打开
          </button>
        </div>
      )}
      <div className="src-row" style={{ marginTop: 8 }}>
        <div className="src-main grow">
          <span className="src-name">默认发信邮箱（SMTP）</span>
          <small>
            为 {site.host} 单独指定发送外联邮件的邮箱账号，发草稿时自动选中，避免多域名串发。
          </small>
        </div>
        <select
          aria-label={`${site.host} 默认发信邮箱`}
          value={defaultSmtp}
          disabled={saving}
          onChange={(e) => void changeDefaultSmtp(e.target.value)}
        >
          <option value="">自动匹配（优先同域名邮箱）</option>
          {smtpAccounts.map((a) => (
            <option key={a.id} value={a.id}>
              {smtpLabel(a)}
            </option>
          ))}
        </select>
        <button className="btn" onClick={() => window.dispatchEvent(new CustomEvent(openSettingsEvent, { detail: "邮箱" }))}>
          管理邮箱 →
        </button>
      </div>
      {projects === null && !error ? (
        <p className="src-note" style={{ marginTop: 10 }}>正在读取历史外联项目…</p>
      ) : others.length > 0 ? (
        <div style={{ marginTop: 12 }}>
          <p className="src-note">可选关联历史项目（首次进入本域名外联目录时一并迁入）：</p>
          {others.map((project) => {
            const owner = taken.get(project);
            return (
              <label key={project} className="src-row">
                <input
                  type="checkbox"
                  checked={mine.includes(project)}
                  disabled={saving || (!!owner && !mine.includes(project))}
                  onChange={(e) => void toggle(project, e.target.checked)}
                />
                <span className="src-name grow">{project}</span>
                {owner && !mine.includes(project) && <span className="src-note">已属于 {owner}</span>}
              </label>
            );
          })}
        </div>
      ) : null}
    </section>
  );
}
