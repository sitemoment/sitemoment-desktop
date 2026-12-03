import { useEffect, useState } from "react";
import { api, errText } from "../api";
import type { Site } from "../types";

/** 站点设置 → 外联: the site's own project (named after its host, where its product users become
 *  contacts) and the workspace's other projects it takes, e.g. a campaign run for the site. */
export function OutreachSettings({ site }: { site: Site }) {
  const [projects, setProjects] = useState<string[] | null>(null);
  const [byHost, setByHost] = useState<Record<string, string[]>>({});
  const [hosts, setHosts] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    let live = true;
    Promise.resolve()
      .then(() => Promise.all([api.outreachWorkspaceProjects(), api.outreachProjects(), api.sites()]))
      .then(
      ([p, m, sites]) => {
        if (!live) return;
        setProjects(p);
        setByHost(m);
        setHosts((sites ?? []).map((x) => x.host.toLowerCase()));
      },
      (e) => live && setError(errText(e)),
    );
    return () => {
      live = false;
    };
  }, [site.host]);
  const mine = byHost[site.host] ?? [];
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
  return (
    <section className="panel">
      <h2>外联</h2>
      <p className="src-note">
        {site.host} 的外联只显示这个站点的人：站点自己的项目「{site.host}」（绑定产品数据后，产品用户自动成为这个项目的联系人），以及下面勾选的项目。
      </p>
      {error && (
        <p className="error kw-msg" role="alert">
          {error}
        </p>
      )}
      {projects === null && !error ? (
        <p className="src-note">正在读取外联项目…</p>
      ) : others.length === 0 ? (
        <p className="src-note">外联工作区里还没有其他项目。</p>
      ) : (
        others.map((project) => {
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
        })
      )}
    </section>
  );
}
