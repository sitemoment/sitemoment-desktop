import { fmtDateTime, healthState, syncStatusLabel } from "../format";
import { hasSources } from "../site-sources";
import type { Site, SiteHealth, SyncStatus } from "../types";
export function SiteHeader({
  site,
  count,
  health,
  status,
  paused,
  onPick,
}: {
  site: Site | null;
  count: number;
  health?: SiteHealth;
  status?: SyncStatus;
  paused: boolean;
  onPick: () => void;
}) {
  return (
    <button className="site-header" onClick={onPick} aria-label="更换当前标签站点" aria-haspopup="dialog">
      <span className="site-fav">{site ? site.host[0].toUpperCase() : "▦"}</span>
      <span className="site-main">
        <b>{site?.host ?? `全部站点 · ${count}`}</b>
        <small>
          {site ? (
            <>
              {health && <span className={`st-${healthState(health)}`}>●{health.score} · </span>}
              {status
                ? status.state === "done"
                  ? `已同步 ${fmtDateTime(status.at)}`
                  : syncStatusLabel(status, paused, null)
                : hasSources(site)
                  ? "等待同步"
                  : "未绑定数据源"}
            </>
          ) : (
            "并排看所有站点"
          )}
        </small>
      </span>
      <span>▾</span>
    </button>
  );
}
