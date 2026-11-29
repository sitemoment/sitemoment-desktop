import type { Site } from "../types";
import { SourceBinding } from "./SourceBinding";

export function BindGSC({ site, onBound, lead, children }: { site: Site; onBound: () => void; lead?: React.ReactNode; children?: React.ReactNode }) {
  return <div className="content">
    {lead}
    <section className="panel">
      <h2>连接 Search Console</h2>
      <p>选择能读取 <b>{site.host}</b> 的 Google 账号和资源。数据只保存在这台电脑上，Google 授权放在系统钥匙串里。</p>
      <SourceBinding source="gsc" site={site} onChanged={onBound} initialEditing />
    </section>
    {children}
  </div>;
}
