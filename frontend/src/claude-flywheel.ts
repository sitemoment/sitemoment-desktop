import type { GrowthAction, Site } from "./types";

/** Builds a token-minimal flywheel prompt using the fast `sitemoment` local CLI (works in Claude / Agy / Codex / Gemini / Grok without MCP overhead). */
export function buildClaudeActionPrompt(action: GrowthAction, repoPath?: string): string {
  const lines = [
    `优化站点 ${action.host}（直接用本地 \`sitemoment\` 命令实时读取 SiteMoment 主库数据，无需 MCP）：`,
    repoPath ? `本地代码仓库：${repoPath}` : `（提示：未绑定代码仓库，当前在 SiteMoment 专属工作区运行）`,
    `目标事项：${action.title}`,
    `数据依据：${action.detail}`,
    ``,
    `请按极速飞轮流程执行：`,
    `1. 运行 \`sitemoment brief --site ${action.host}\` 与 \`sitemoment queue --site ${action.host}\` 拉齐最新上下文；`,
    action.target && action.target.startsWith("http")
      ? `2. 运行 \`sitemoment page "${action.target}" --site ${action.host}\` 查看该页跨源明细（GSC + GA4 + PSI + 体检）；`
      : `2. 如涉及具体页面，运行 \`sitemoment search --site ${action.host}\` 或 \`sitemoment traffic --site ${action.host}\` 查看明细；`,
    `3. 定位仓库对应代码、标题/内容、缓存头或路由配置，做最小必要修改；`,
    `4. 本地启动开发服并用 \`sitemoment check http://127.0.0.1:<port>/...\` 验收改动，最后汇报修改文件清单与上线后的复查指标。`,
  ];
  return lines.join("\n");
}

/** Builds a token-minimal prompt to optimize one site holistically via `sitemoment` CLI. */
export function buildClaudeSitePrompt(site: Site, days: number, actions: GrowthAction[]): string {
  const topLines = actions.slice(0, 3).map((a, i) => `  ${i + 1}. [${a.priority === "high" ? "高优" : "中优"}] ${a.title}（${a.detail}）`);
  const lines = [
    `对站点 ${site.host} 执行一轮增长优化（近 ${days} 天，直接用 \`sitemoment\` 命令查实时数据）：`,
    site.repoPath ? `本地代码仓库：${site.repoPath}` : `（当前未绑定仓库路径，先在 SiteMoment 工作区诊断）`,
    ...(topLines.length > 0 ? [`当前最高优待办：`, ...topLines] : []),
    ``,
    `执行流程：`,
    `1. 运行 \`sitemoment brief --site ${site.host} --days ${days}\` 与 \`sitemoment queue --site ${site.host}\` 拉齐全链路数据；`,
    `2. 先向我确认本轮最值得先改的 1–2 个具体改造点（止血 > 留存提速 > 搜索增量）；`,
    `3. 改完后用本地开发服 + \`sitemoment check <local-url>\` 回归验收，并列出上线后 7/28 天需要观察的指标。`,
  ];
  return lines.join("\n");
}

/** Builds a matrix-wide prompt to pick the highest-ROI site across all repos via `sitemoment` CLI. */
export function buildClaudeMatrixPrompt(days: number): string {
  return [
    `启动 SiteMoment 多站矩阵增长飞轮（近 ${days} 天，直接用 \`sitemoment\` 命令读取实时数据）：`,
    `1. 运行 \`sitemoment sites --days ${days}\` 与 \`sitemoment queue --all --days ${days}\` 查看全部矩阵站点的全局优先队列（含 repoPath）；`,
    `2. 按「止血(P0/5xx/4xx) → 留存提速(低停留/慢LCP/低缓存) → 搜索增量(衰退/低CTR/8-20冲刺)」排出当前最值得立即动手的 Top 3 站点与事项；`,
    `3. 先带我确认第 1 优先级站点，确认后切到对应 repoPath，用 \`sitemoment brief\` / \`sitemoment page\` 定位代码修复并用 \`sitemoment check\` 验收。`,
  ].join("\n");
}
