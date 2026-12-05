import { useCallback, useEffect, useMemo, useState } from "react";
import { askAgent } from "../agent/ask";
import { api, copyText, errText, openURL } from "../api";
import type { BacklinkEntry, BacklinkStatus, Site, SiteBacklinks, SubmissionKit } from "../types";

const STATUS_OPTIONS: { value: BacklinkStatus; label: string }[] = [
  { value: "todo", label: "待提交" },
  { value: "submitted", label: "已提交待审" },
  { value: "live", label: "已上线" },
  { value: "skipped", label: "跳过" },
];

const TIER_LABELS: Record<number, string> = {
  1: "第 1 批 · 权威底座",
  2: "第 2 批 · SaaS/AI 主力",
  3: "第 3 批 · 高通过率独立目录",
};

function drBadgeClass(dr: number): string {
  if (dr >= 80) return "st-good";
  if (dr >= 60) return "badge-cyan";
  return "";
}

function linkTypeLabel(t: string): string {
  if (t === "dofollow") return "Dofollow";
  if (t === "nofollow") return "Nofollow";
  return "混合";
}

function CopyMini({ value, label = "复制" }: { value: string; label?: string }) {
  const [ok, setOk] = useState(false);
  return (
    <button
      className="btn btn-xs"
      disabled={!value.trim()}
      onClick={() => {
        void copyText(value).then(() => {
          setOk(true);
          setTimeout(() => setOk(false), 1400);
        });
      }}
    >
      {ok ? "已复制 ✓" : label}
    </button>
  );
}

export function BacklinksPage({ site }: { site: Site }) {
  const [data, setData] = useState<SiteBacklinks | null>(null);
  const [kit, setKit] = useState<SubmissionKit | null>(null);
  const [kitOpen, setKitOpen] = useState(false);
  const [statusFilter, setStatusFilter] = useState<"all" | BacklinkStatus>("all");
  const [tierFilter, setTierFilter] = useState<0 | 1 | 2 | 3>(0);
  const [search, setSearch] = useState("");
  const [busy, setBusy] = useState("");
  const [note, setNote] = useState("");
  const [err, setErr] = useState("");
  const [rowDrafts, setRowDrafts] = useState<Record<string, { listingUrl: string; notes: string }>>({});
  const [newName, setNewName] = useState("");
  const [newUrl, setNewUrl] = useState("");
  const [newDr, setNewDr] = useState("50");
  const [newLinkType, setNewLinkType] = useState("dofollow");
  const [newNotes, setNewNotes] = useState("");

  const syncFromData = useCallback((next: SiteBacklinks, initKitOpen = false) => {
    setData(next);
    setKit(next.kit);
    const drafts: Record<string, { listingUrl: string; notes: string }> = {};
    for (const it of next.items) {
      drafts[it.id] = { listingUrl: it.listingUrl || "", notes: it.notes || "" };
    }
    setRowDrafts(drafts);
    if (initKitOpen && !next.kit.tagline && !next.kit.shortDescription) {
      setKitOpen(true);
    }
  }, []);

  const load = useCallback(async (init = false) => {
    setErr("");
    try {
      const next = await api.backlinks(site.id);
      syncFromData(next, init);
    } catch (e) {
      setErr(errText(e));
    }
  }, [site.id, syncFromData]);

  useEffect(() => {
    void load(true);
  }, [load]);

  const rows = useMemo(() => {
    const items = data?.items ?? [];
    const q = search.trim().toLowerCase();
    return items.filter((it) => {
      if (statusFilter !== "all" && it.status !== statusFilter) return false;
      if (tierFilter !== 0 && it.tier !== tierFilter) return false;
      if (q && !it.name.toLowerCase().includes(q) && !it.domain.toLowerCase().includes(q) && !it.category.toLowerCase().includes(q) && !it.tip.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  }, [data, statusFilter, tierFilter, search]);

  const saveKit = async () => {
    if (!kit) return;
    setBusy("kit");
    setErr("");
    setNote("");
    try {
      const next = await api.saveBacklinkKit(site.id, kit);
      syncFromData(next);
      setNote("已保存提交资料包，可直接一键复制到各高权重目录表单。");
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy("");
    }
  };

  const updateRow = async (item: BacklinkEntry, nextStatus?: BacklinkStatus) => {
    const draft = rowDrafts[item.id] ?? { listingUrl: item.listingUrl, notes: item.notes };
    const st = nextStatus ?? item.status;
    setBusy(`row:${item.id}`);
    setErr("");
    setNote("");
    try {
      const next = await api.updateBacklink(site.id, item.id, st, draft.listingUrl.trim(), draft.notes.trim());
      syncFromData(next);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy("");
    }
  };

  const verifyOne = async (item: BacklinkEntry) => {
    const draft = rowDrafts[item.id] ?? { listingUrl: item.listingUrl, notes: item.notes };
    if (!draft.listingUrl.trim()) {
      setErr(`请先为「${item.name}」填写已上线的目录页面链接，再点击检测。`);
      return;
    }
    setBusy(`verify:${item.id}`);
    setErr("");
    setNote("");
    try {
      // Save unsaved listing URL first if edited.
      if (draft.listingUrl.trim() !== item.listingUrl || draft.notes.trim() !== item.notes) {
        await api.updateBacklink(site.id, item.id, item.status, draft.listingUrl.trim(), draft.notes.trim());
      }
      const next = await api.verifyBacklink(site.id, item.id);
      syncFromData(next);
      const updated = next.items.find((x) => x.id === item.id);
      if (updated?.checkFound) {
        setNote(`${item.name} 核验通过：已检出 ${updated.checkRel.toUpperCase()} 外链（HTTP ${updated.checkHttp}），已自动标记为「已上线」。`);
      } else if (updated?.checkError) {
        setNote(`${item.name} 检测完成：${updated.checkError}`);
      }
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy("");
    }
  };

  const verifyAll = async () => {
    setBusy("verify-all");
    setErr("");
    setNote("");
    try {
      const next = await api.verifyAllBacklinks(site.id);
      syncFromData(next);
      setNote(`批量检测完成：实测存活 ${next.summary.verifiedLive} 条（其中 Dofollow ${next.summary.verifiedFollow} 条）。`);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy("");
    }
  };

  const addCustom = async () => {
    if (!newName.trim() || !newUrl.trim()) return;
    setBusy("add-custom");
    setErr("");
    setNote("");
    try {
      const next = await api.addCustomBacklink(
        site.id,
        newName.trim(),
        newUrl.trim(),
        newLinkType,
        Math.max(0, Math.min(100, Number(newDr) || 0)),
        newNotes.trim(),
      );
      syncFromData(next);
      setNewName("");
      setNewUrl("");
      setNewNotes("");
      setNote("已添加到外链目录清单。");
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy("");
    }
  };

  const removeCustom = async (id: string) => {
    setBusy(`del:${id}`);
    setErr("");
    try {
      const next = await api.removeCustomBacklink(site.id, id);
      syncFromData(next);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy("");
    }
  };

  const askAIForKit = () => {
    askAgent({
      siteId: site.id,
      preferCli: true,
      autoSend: true,
      prompt: [
        `请帮我为新站 ${site.host} 准备「前 20 个高权重目录（Trustpilot / SourceForge / Crunchbase / G2 / Indie Hackers / SaaSHub / StackShare / FutureTools 等）」的英文提交资料包：`,
        `1. 先读当前仓库（或用 \`sitemoment brief --site ${site.host}\` 与 \`sitemoment backlinks list --site ${site.host}\`）了解产品核心卖点；`,
        `2. 产出可直接粘贴的英文提交物料：Product Name、Tagline（≤60 字符）、Short Description（≤160 字符）、Long Description（约 400–500 字符，突出核心功能与使用场景）、Categories/Tags（5 个）、竞品替代列表（供 SaaSHub / G2 填写）；`,
        `3. 按第 1 批（权威底座）→ 第 2 批（SaaS/AI）→ 第 3 批（高通过率独立目录）给出本周每天刷 4–5 个目录的执行顺序。`,
      ].join("\n"),
    });
  };

  const summary = data?.summary;
  const doneCount = (summary?.live ?? 0) + (summary?.submitted ?? 0);
  const progressPct = summary && summary.total > 0 ? Math.round((doneCount / summary.total) * 100) : 0;

  return (
    <>
      <div className="toolbar">
        <div className="seg" role="group" aria-label="外链状态筛选">
          {([
            ["all", `全部 (${summary?.total ?? 20})`],
            ["todo", `待提交 (${summary?.todo ?? 0})`],
            ["submitted", `已提交 (${summary?.submitted ?? 0})`],
            ["live", `已上线 (${summary?.live ?? 0})`],
            ["skipped", `跳过 (${summary?.skipped ?? 0})`],
          ] as const).map(([v, lbl]) => (
            <button key={v} className={statusFilter === v ? "on" : ""} onClick={() => setStatusFilter(v)}>
              {lbl}
            </button>
          ))}
        </div>
        <span className="grow" />
        <button className="btn" disabled={!!busy} onClick={() => setKitOpen((o) => !o)}>
          {kitOpen ? "▾ 收起提交资料包" : "▸ 一键提交资料包"}
        </button>
        <button className="btn" disabled={!!busy} onClick={verifyAll}>
          {busy === "verify-all" ? "检测中…" : "🔍 批量检测存活"}
        </button>
        <button className="btn primary" onClick={askAIForKit}>
          ✨ AI 生成英文提交文案
        </button>
      </div>

      <div className="content">
        <section className="panel">
          <div className="row" style={{ alignItems: "center", justifyContent: "space-between", flexWrap: "wrap", gap: 10 }}>
            <div>
              <h2 style={{ marginBottom: 4 }}>
                新站冷启动外链 · Top 20 高权重目录 <span className="mono">{site.host}</span>
              </h2>
              <p className="src-note" style={{ margin: 0 }}>
                新站上线一个月零流量、DR = 0 时，别一上来就烧钱买高价外链——先用免费/低门槛的 20 个高权重目录打好品牌信任信号与初始 Dofollow 底座。
              </p>
            </div>
            <div className="bl-kpis">
              <div className="bl-kpi">
                <small>冷启动进度</small>
                <b>
                  {doneCount} / {summary?.total ?? 20} <span className="mono">({progressPct}%)</span>
                </b>
              </div>
              <div className="bl-kpi">
                <small>已上线收录</small>
                <b className="st-good">{summary?.live ?? 0}</b>
              </div>
              <div className="bl-kpi">
                <small>实测存活 / Dofollow</small>
                <b>
                  {summary?.verifiedLive ?? 0} / <span className="st-good">{summary?.verifiedFollow ?? 0}</span>
                </b>
              </div>
              <div className="bl-kpi">
                <small>待提交</small>
                <b>{summary?.todo ?? 0}</b>
              </div>
            </div>
          </div>
          <div className="bl-progress-bar" aria-label={`外链冷启动进度 ${progressPct}%`}>
            <div className="bl-progress-fill" style={{ width: `${progressPct}%` }} />
          </div>
        </section>

        {note && <p className="src-note kw-msg">{note}</p>}
        {err && <p className="error kw-msg">{err}</p>}

        {kitOpen && kit && (
          <section className="panel">
            <div className="row" style={{ justifyContent: "space-between", alignItems: "center", marginBottom: 8 }}>
              <h2 style={{ margin: 0 }}>一键提交资料包（20 个目录复用，点右侧即复制）</h2>
              <div className="row" style={{ gap: 6 }}>
                <CopyMini
                  label="复制全部资料"
                  value={[
                    `Name: ${kit.productName}`,
                    `URL: ${kit.siteUrl}`,
                    `Tagline: ${kit.tagline}`,
                    `Short: ${kit.shortDescription}`,
                    `Categories: ${kit.categories}`,
                    `Pricing: ${kit.pricing}`,
                    `Email: ${kit.contactEmail}`,
                    `Logo: ${kit.logoUrl}`,
                    `\nDescription:\n${kit.longDescription}`,
                  ].join("\n")}
                />
                <button className="btn primary" disabled={busy === "kit"} onClick={saveKit}>
                  {busy === "kit" ? "保存中…" : "保存资料包"}
                </button>
              </div>
            </div>
            <div className="bl-kit-grid">
              <label className="bl-field">
                <span>产品名称 <CopyMini value={kit.productName} /></span>
                <input className="input" value={kit.productName} onChange={(e) => setKit({ ...kit, productName: e.target.value })} placeholder="例如 ThumbnailSnap" />
              </label>
              <label className="bl-field">
                <span>官网 URL <CopyMini value={kit.siteUrl} /></span>
                <input className="input mono" value={kit.siteUrl} onChange={(e) => setKit({ ...kit, siteUrl: e.target.value })} placeholder={`https://${site.host}`} />
              </label>
              <label className="bl-field">
                <span>一句话标语 Tagline（≤60 字符） <CopyMini value={kit.tagline} /></span>
                <input className="input" value={kit.tagline} onChange={(e) => setKit({ ...kit, tagline: e.target.value })} placeholder="Download HD YouTube thumbnails in one click" />
              </label>
              <label className="bl-field">
                <span>分类 / 标签 Categories <CopyMini value={kit.categories} /></span>
                <input className="input" value={kit.categories} onChange={(e) => setKit({ ...kit, categories: e.target.value })} placeholder="SaaS, AI Tools, Developer Tools, Productivity" />
              </label>
              <label className="bl-field">
                <span>联系邮箱 <CopyMini value={kit.contactEmail} /></span>
                <input className="input mono" value={kit.contactEmail} onChange={(e) => setKit({ ...kit, contactEmail: e.target.value })} placeholder={`hello@${site.host}`} />
              </label>
              <label className="bl-field">
                <span>定价模式 Pricing <CopyMini value={kit.pricing} /></span>
                <input className="input" value={kit.pricing} onChange={(e) => setKit({ ...kit, pricing: e.target.value })} placeholder="Free / Freemium / Paid" />
              </label>
              <label className="bl-field bl-span-2">
                <span>简短介绍 Short Bio（≤160 字符，适合 FutureTools / Peerlist / SaaSHub） <CopyMini value={kit.shortDescription} /></span>
                <input className="input" value={kit.shortDescription} onChange={(e) => setKit({ ...kit, shortDescription: e.target.value })} placeholder="一句话说明目标人群、核心痛点和产品价值…" />
              </label>
              <label className="bl-field bl-span-2">
                <span>详细介绍 Long Description（400–600 字符，适合 G2 / SourceForge / Crunchbase） <CopyMini value={kit.longDescription} /></span>
                <textarea className="input" rows={3} value={kit.longDescription} onChange={(e) => setKit({ ...kit, longDescription: e.target.value })} placeholder="详细说明产品功能、差异化优势、适用场景与核心关键词…" />
              </label>
            </div>
          </section>
        )}

        <section className="panel">
          <div className="panel-bar" style={{ marginBottom: 10 }}>
            <div className="seg" role="group" aria-label="按批次筛选">
              {([
                [0, "全部批次"],
                [1, "第 1 批 · 权威底座 (5)"],
                [2, "第 2 批 · SaaS/AI (6)"],
                [3, "第 3 批 · 独立目录 (9)"],
              ] as const).map(([t, lbl]) => (
                <button key={t} className={tierFilter === t ? "on" : ""} onClick={() => setTierFilter(t)}>
                  {lbl}
                </button>
              ))}
            </div>
            <input
              className="input search-in"
              placeholder="搜索目录名、域名或分类…"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>

          <div className="table-wrap">
            <table className="qtable ptable bl-table">
              <thead>
                <tr>
                  <th style={{ width: 42 }}>#</th>
                  <th>高权重目录 & 实操贴士</th>
                  <th className="num" style={{ width: 68 }}>参考 DR</th>
                  <th style={{ width: 92 }}>外链属性</th>
                  <th style={{ width: 118 }}>提交状态</th>
                  <th>已上线页面链接 & 存活核验</th>
                  <th style={{ width: 150 }}>操作</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((it) => {
                  const draft = rowDrafts[it.id] ?? { listingUrl: it.listingUrl || "", notes: it.notes || "" };
                  const dirty = draft.listingUrl.trim() !== (it.listingUrl || "") || draft.notes.trim() !== (it.notes || "");
                  const rowBusy = busy === `row:${it.id}` || busy === `verify:${it.id}` || busy === `del:${it.id}`;
                  return (
                    <tr key={it.id} className={it.status === "live" ? "bl-row-live" : it.status === "skipped" ? "bl-row-dim" : ""}>
                      <td className="mono">{it.rank}</td>
                      <td>
                        <div className="bl-dir-head">
                          <b>{it.name}</b>
                          <span className="mono bl-domain">{it.domain}</span>
                          <span className="badge">{it.category}</span>
                          <span className="bl-tier-tag" title={TIER_LABELS[it.tier]}>{`P${it.tier}`}</span>
                          {it.custom && <span className="badge">自定义</span>}
                        </div>
                        {it.tip && <div className="bl-tip">{it.tip}</div>}
                      </td>
                      <td className="num">
                        <span className={`mono ${drBadgeClass(it.dr)}`}>{it.dr > 0 ? it.dr : "—"}</span>
                      </td>
                      <td>
                        <span className={`badge ${it.linkType === "dofollow" ? "st-good" : ""}`}>
                          {linkTypeLabel(it.linkType)}
                        </span>
                        <div className="bl-cost">{it.cost === "free" ? "免费" : "免费/加急"}</div>
                      </td>
                      <td>
                        <select
                          className={`tag bl-status-${it.status}`}
                          value={it.status}
                          disabled={rowBusy}
                          aria-label={`${it.name} 提交状态`}
                          onChange={(e) => void updateRow(it, e.target.value as BacklinkStatus)}
                        >
                          {STATUS_OPTIONS.map((o) => (
                            <option key={o.value} value={o.value}>{o.label}</option>
                          ))}
                        </select>
                      </td>
                      <td>
                        <div className="bl-listing-box">
                          <input
                            className="input mono bl-url-input"
                            placeholder={`粘贴在 ${it.name} 的上线页面链接…`}
                            value={draft.listingUrl}
                            onChange={(e) =>
                              setRowDrafts((m) => ({ ...m, [it.id]: { ...draft, listingUrl: e.target.value } }))
                            }
                            onBlur={() => {
                              if (dirty) void updateRow(it);
                            }}
                          />
                          {it.checkedAt > 0 && (
                            <div
                              className={`bl-check-note ${it.checkFound ? "st-good" : "st-warn"}`}
                              title={it.checkError || (it.checkAnchor ? `锚文本：${it.checkAnchor}` : "")}
                            >
                              {it.checkFound
                                ? `✓ 已检出 ${it.checkRel.toUpperCase()}（HTTP ${it.checkHttp}${it.checkAnchor ? ` · "${it.checkAnchor}"` : ""}）`
                                : `▲ ${it.checkError || `HTTP ${it.checkHttp}`}`}
                            </div>
                          )}
                        </div>
                      </td>
                      <td className="row-ops">
                        <button className="btn btn-xs primary" onClick={() => openURL(it.submitUrl)}>
                          去提交 ↗
                        </button>
                        {draft.listingUrl.trim() && (
                          <button
                            className="btn btn-xs"
                            disabled={rowBusy}
                            onClick={() => void verifyOne(it)}
                            title="实时抓取页面并检测是否包含本站外链及 Dofollow/Nofollow"
                          >
                            {busy === `verify:${it.id}` ? "检测中…" : "检测"}
                          </button>
                        )}
                        {it.custom && (
                          <button className="btn btn-xs" disabled={rowBusy} onClick={() => void removeCustom(it.id)}>
                            删除
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
                {rows.length === 0 && (
                  <tr>
                    <td colSpan={7} className="src-note">当前筛选条件下没有匹配的目录。</td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </section>

        <section className="panel">
          <h2>＋ 添加自定义目录 / 外链资源</h2>
          <div className="row" style={{ flexWrap: "wrap", gap: 8 }}>
            <input className="input" style={{ minWidth: 160, flex: 1 }} placeholder="目录/网站名（如 Product Hunt）" value={newName} onChange={(e) => setNewName(e.target.value)} />
            <input className="input mono" style={{ minWidth: 240, flex: 2 }} placeholder="提交页或外链页 URL（https://...）" value={newUrl} onChange={(e) => setNewUrl(e.target.value)} />
            <input className="input mono" style={{ width: 76 }} type="number" min={0} max={100} placeholder="DR" value={newDr} onChange={(e) => setNewDr(e.target.value)} />
            <select value={newLinkType} onChange={(e) => setNewLinkType(e.target.value)}>
              <option value="dofollow">Dofollow</option>
              <option value="nofollow">Nofollow</option>
              <option value="mixed">混合</option>
            </select>
            <input className="input" style={{ minWidth: 150, flex: 1 }} placeholder="备注（可选）" value={newNotes} onChange={(e) => setNewNotes(e.target.value)} />
            <button className="btn primary" disabled={!!busy || !newName.trim() || !newUrl.trim()} onClick={addCustom}>
              添加
            </button>
          </div>
        </section>
      </div>
    </>
  );
}
