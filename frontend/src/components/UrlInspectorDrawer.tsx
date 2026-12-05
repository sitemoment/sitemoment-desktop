import { useEffect, useState } from "react";
import { askAgent } from "../agent/ask";
import { api, copyText, errText, openURL } from "../api";
import { fmtDuration, fmtInt, fmtMs, fmtPct } from "../format";
import type { URLInspection } from "../types";

/** Unified cross-source slide-over drawer for one URL (GSC + GA4 + PageSpeed/CrUX + Crawl). */
export function UrlInspectorDrawer({
  siteId,
  url,
  days,
  onClose,
}: {
  siteId: number;
  url: string | null;
  days: number;
  onClose: () => void;
}) {
  const [data, setData] = useState<URLInspection | null>(null);
  const [loading, setLoading] = useState(false);
  const [runningPsi, setRunningPsi] = useState(false);
  const [copied, setCopied] = useState(false);
  const [err, setErr] = useState("");

  useEffect(() => {
    if (!url) {
      setData(null);
      return;
    }
    let live = true;
    setLoading(true);
    setErr("");
    api.inspectURL?.(siteId, url, days)
      .then((d) => { if (live) setData(d); })
      .catch((e) => { if (live) setErr(errText(e)); })
      .finally(() => { if (live) setLoading(false); });
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") onClose(); };
    window.addEventListener("keydown", onKey);
    return () => { live = false; window.removeEventListener("keydown", onKey); };
  }, [siteId, url, days, onClose]);

  if (!url) return null;

  const runSinglePSI = async () => {
    if (!data) return;
    setRunningPsi(true);
    setErr("");
    try {
      await api.runPSI(siteId, "mobile", [data.url]);
      const fresh = await api.inspectURL(siteId, data.url, days);
      setData(fresh);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setRunningPsi(false);
    }
  };

  const buildClaudePrompt = (d: URLInspection) => {
    const lcp = d.psi ? (d.psi.cruxLcpMs > 0 ? d.psi.cruxLcpMs : d.psi.lcpMs) : 0;
    return [
      `请使用本地 \`sitemoment\` CLI 优化页面：${d.url}`,
      d.repoPath ? `本地代码仓库：${d.repoPath}` : `（请在 ${d.host} 仓库根目录执行）`,
      `跨数据源全景依据（近 ${d.days} 天）：`,
      `- 搜索 (GSC)：点击 ${fmtInt(d.gscClicks)}，展示 ${fmtInt(d.gscImpressions)}，CTR ${fmtPct(d.gscCtr)}，平均排名 ${d.gscPosition ? d.gscPosition.toFixed(1) : "—"}`,
      `- 留存 (GA4)：会话 ${fmtInt(d.gaSessions)}，平均停留 ${d.gaDwellSec > 0 ? fmtDuration(d.gaDwellSec) : "—"}，跳出率 ${d.gaSessions ? fmtPct(d.gaBounceRate) : "—"}，关键事件 ${fmtInt(d.gaKeyEvents)}`,
      d.psi ? `- 性能 (PSI 移动)：性能分 ${d.psi.perfScore}，LCP ${(lcp / 1000).toFixed(2)}s，TTFB ${fmtMs(d.psi.ttfbMs)}` : `- 性能 (PSI)：尚未测速`,
      d.crawl ? `- 页面体检：HTTP ${d.crawl.status}，标题「${d.crawl.title || "空"}」，内链 ${d.crawl.internalLinks ?? 0}${d.crawl.noindex ? "，含 noindex" : ""}` : `- 页面体检：尚未抓取`,
      ...(d.issues.length > 0 ? [`- 已知体检问题：${d.issues.join("；")}`] : []),
      ``,
      `执行步骤：`,
      `1. 运行 \`sitemoment page "${d.url}" --site ${d.host} --days ${d.days}\` 与 \`sitemoment search --site ${d.host}\` 核对最新查询词和抓取细节；`,
      `2. 定位仓库对应路由/模板代码，针对上述短板（标题CTR / 内容深度 / 首屏留存 / LCP 速度）做最小必要优化；`,
      `3. 本地启动开发服并用 \`sitemoment check <local-url>\` 回归验证。`,
    ].join("\n");
  };

  const copyClaude = () => {
    if (!data) return;
    const key = `${data.siteId}:url:${data.path}`;
    const prompt = buildClaudePrompt(data);
    askAgent({ siteId: data.siteId, prompt, autoSend: true, preferCli: true });
    void copyText(prompt).catch(() => {});
    setCopied(true);
    setTimeout(() => setCopied(false), 2000);
    api.recordDispatch?.(data.siteId, key, "url", `优化页面 ${data.path}`, data.gscClicks).catch(() => {});
  };

  const psi = data?.psi;
  const lcp = psi ? (psi.cruxLcpMs > 0 ? psi.cruxLcpMs : psi.lcpMs) : 0;

  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <aside className="url-drawer" onClick={(e) => e.stopPropagation()} aria-label="URL 全景诊断">
        <header className="url-drawer-head">
          <div style={{ minWidth: 0 }}>
            <div className="url-drawer-kicker">URL 全景诊断 · {days} 天</div>
            <div className="url-drawer-url mono" title={data?.url || url}>{data?.path || url}</div>
          </div>
          <button className="btn btn-xs" onClick={() => openURL(data?.url || url)}>打开网页 ↗</button>
          <button className="btn btn-xs" onClick={onClose}>关闭</button>
        </header>

        <div className="url-drawer-body">
          {err && <p className="error">{err}</p>}
          {loading && !data && <p className="src-note">正在聚合 GSC / GA4 / PageSpeed / 体检数据…</p>}

          {data && (
            <>
              <div className="url-drawer-actions">
                <button className="btn primary" onClick={copyClaude}>
                  {copied ? "已派给本地 AI ✓" : "✦ 派给本地 AI 改此页"}
                </button>
                <button
                  className="btn"
                  onClick={() => {
                    askAgent({
                      siteId: data.siteId,
                      prompt: `请基于本机 GSC、GA4、PageSpeed 和体检数据深度分析页面 ${data.url}（点击 ${fmtInt(data.gscClicks)}、展示 ${fmtInt(data.gscImpressions)}、CTR ${fmtPct(data.gscCtr)}、平均停留 ${data.gaDwellSec > 0 ? fmtDuration(data.gaDwellSec) : "未知"}），给出提升排名、点击率与停留时长的具体方案。`,
                      autoSend: true,
                    });
                    onClose();
                  }}
                >
                  站内 Agent 分析 ◨
                </button>
              </div>

              <section className="drawer-card">
                <h3>① 搜索获客（GSC）</h3>
                <div className="drawer-grid">
                  <div><small>点击</small><b>{fmtInt(data.gscClicks)}</b></div>
                  <div><small>展示</small><b>{fmtInt(data.gscImpressions)}</b></div>
                  <div><small>CTR</small><b>{data.gscImpressions ? fmtPct(data.gscCtr) : "—"}</b></div>
                  <div><small>平均排名</small><b>{data.gscPosition ? data.gscPosition.toFixed(1) : "—"}</b></div>
                </div>
              </section>

              <section className="drawer-card">
                <h3>② 站内留存（GA4）</h3>
                <div className="drawer-grid">
                  <div><small>着陆会话</small><b>{fmtInt(data.gaSessions)}</b></div>
                  <div><small>平均停留</small><b className={data.gaDwellSec > 0 && data.gaDwellSec < 20 ? "st-warn" : ""}>{data.gaDwellSec > 0 ? fmtDuration(data.gaDwellSec) : "—"}</b></div>
                  <div><small>跳出率</small><b className={data.gaSessions >= 5 && data.gaBounceRate >= 0.65 ? "st-warn" : ""}>{data.gaSessions ? fmtPct(data.gaBounceRate) : "—"}</b></div>
                  <div><small>关键事件</small><b>{fmtInt(data.gaKeyEvents)}</b></div>
                </div>
              </section>

              <section className="drawer-card">
                <div className="row" style={{ justifyContent: "space-between", marginBottom: 6 }}>
                  <h3 style={{ margin: 0 }}>③ 移动端性能（PageSpeed / CrUX）</h3>
                  <button className="btn btn-xs" disabled={runningPsi} onClick={runSinglePSI}>
                    {runningPsi ? "测速中…" : psi ? "重新测速" : "立即单页测速"}
                  </button>
                </div>
                {psi ? (
                  <>
                    <div className="drawer-grid">
                      <div><small>性能分</small><b>{psi.perfScore}</b></div>
                      <div><small>LCP</small><b className={lcp > 2500 ? "st-warn" : "st-good"}>{lcp > 0 ? `${(lcp / 1000).toFixed(2)}s` : "—"}</b></div>
                      <div><small>CLS</small><b>{psi.cls.toFixed(3)}</b></div>
                      <div><small>TTFB</small><b>{psi.ttfbMs > 0 ? fmtMs(psi.ttfbMs) : "—"}</b></div>
                    </div>
                    {(psi.opportunities ?? []).length > 0 && (
                      <ul className="drawer-list">
                        {psi.opportunities.slice(0, 3).map((o) => (
                          <li key={o.id}>{o.title} <span className="mono">省 {fmtMs(o.savingsMs)}</span></li>
                        ))}
                      </ul>
                    )}
                  </>
                ) : (
                  <p className="src-note" style={{ margin: 0 }}>本机还没有这个页面的测速记录，点右上角「立即单页测速」即可。</p>
                )}
              </section>

              <section className="drawer-card">
                <h3>④ 页面体检（本机爬虫）</h3>
                {data.crawl ? (
                  <div className="drawer-meta">
                    <div><b>HTTP {data.crawl.status}</b> · {data.crawl.internalLinks ?? 0} 个内链{data.crawl.noindex ? " · noindex" : ""}{data.crawl.inSitemap ? " · 在 sitemap" : ""}</div>
                    <div><small>Title：</small>{data.crawl.title || "（空）"}</div>
                    {data.crawl.description && <div><small>Description：</small>{data.crawl.description}</div>}
                  </div>
                ) : (
                  <p className="src-note" style={{ margin: 0 }}>最近一次体检未覆盖该 URL。</p>
                )}
                {data.issues.length > 0 && (
                  <ul className="drawer-list">
                    {data.issues.map((is, i) => <li key={i} className="st-warn">{is}</li>)}
                  </ul>
                )}
              </section>
            </>
          )}
        </div>
      </aside>
    </div>
  );
}
