// SPDX-License-Identifier: AGPL-3.0-or-later
package devbridge

const Workflow = `1. 跨矩阵找活干：调用 sm_matrix_queue 查看全部已授权站点的全局优先队列（含 repoPath），优先做 P0（阻断收录/5xx）→ P1（产品报错/4xx 飙升/低停留/慢 LCP/流量衰退）→ P2（冲刺词/低 CTR/缓存优化）。
2. 进入单站仓库后：先调用 sm_full_brief（全链路快照：Cloudflare+PageSpeed+GSC+GA4+体检）和 sm_fix_queue（不传 site 自动识别当前仓库），锁定目标项。无法确定站点时请用户指定，不猜。
3. 每条先用 sm_item 看证据。网址/留存/速度问题用 sm_page 看抓取、搜索词和 GA4 数据；产品错误看 where.file、where.line 和已隐去的调用栈。
4. 在仓库定位生成页面或接口的代码：Next.js 的 app/、pages/；Hugo/Astro 的 content/ 和模板；Go 的 router/handler。只改必要范围，同步优化缓存头/静态资源/首屏结构。
5. 启动本地开发服务器，用 sm_check_url 检查 localhost 网址。确认目标问题消失且没有新问题；产品错误补能复现的测试。上线后用线上网址再查 sm_check_url / sm_page_speed 验证。
6. 完成后向用户汇报：改了哪几个文件、解决的 SiteMoment 指标/ID、本地验证结果与上线后复查指标（标题/内容/留存改动上线后用 sm_search_data / sm_full_brief 跟踪 7–28 天）。
7. 不要为了让检查通过删内容、加 noindex 或改 robots.txt。遇到高风险改动先问用户。永远不请求产品用户、事件、密钥或付费工具。`

const Skill = `---
name: sitemoment-seo
description: Continuous SEO, retention, speed, edge-health and bug-fix flywheel using SiteMoment local MCP data across matrix sites. Use when asked to optimize a site, inspect SiteMoment fix/matrix queue, fix 4xx/5xx/errors, improve LCP/dwell-time, or boost CTR and rankings.
---

` + Workflow + "\n"

const AgentsSnippet = "## SiteMoment 矩阵增长飞轮（本地 Claude Code）\n\n使用已配置的 sitemoment MCP 服务。\n\n" + Workflow + "\n"
