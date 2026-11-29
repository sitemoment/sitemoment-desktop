# 给本地编程 AI 的接口和技能（设计 / 计划）

日期：2026-11-29　状态：负责人已确认（2026-11-29，第 8 节全部按推荐），P1 开工

## 1. 要解决什么

负责人在本机用 Claude Code、Codex（以及 Cursor 之类）改站点和产品的代码。SiteMoment Desktop 里已经有改代码最需要的信息：体检发现的问题（哪个网址、哪条规则、证据）、产品当前版本的错误（调用栈、`文件:行号`）、慢接口和 5xx、AI 调用失败、搜索机会（排名 11–20 的词和落地页、页面互相抢词、没被收录的页面）、任务和验收条件。但现在这些只能在桌面端里看，或者问内置的 SEO Agent，编程 AI 拿不到。

目标：让在站点代码仓库里工作的编程 AI 能够

1. **拿到「该改什么」**：一个按优先级排好的待修清单，每条带证据和验证方法；
2. **查到一个网址或一个错误的全部上下文**：页面抓取结果、GSC/GA4/Bing 数据、收录状态，错误样本和调用栈；
3. **改完以后验证**：先在本地开发服务器上（`http://localhost:3000/...`）跑同样的体检规则，上线后再复查线上网址；
4. **把结果记回 SiteMoment**：标记「代码已修复（commit / PR）」，上线后自动复查；需要看效果的（排名、点击）建成带验收条件的任务。

不做的：编程 AI 不能花 SiteMoment 积分、不能读取产品用户的个人资料、不能改站点绑定和账号设置。

## 2. 方案总览

三层，从下到上：

| 层 | 是什么 | 给谁用 |
|---|---|---|
| **MCP 服务**（核心） | 桌面端二进制的 `mcp` 子命令，stdio 传输，提供一组为改代码挑选的工具 | Claude Code、Codex、Cursor 等所有支持 MCP 的客户端 |
| **技能**（工作流） | `SKILL.md`（Claude Code 技能）和一段 `AGENTS.md` 说明，告诉编程 AI 按什么顺序用这些工具 | 编程 AI |
| **桌面端设置页**「AI 编程助手」 | 开关和权限、一键复制安装命令、导出技能到项目、关联代码仓库、调用记录 | 负责人 |

为什么选 MCP：Claude Code（`claude mcp add`）和 Codex（`codex mcp add`）都原生支持，本机已核实两条命令都有；一个服务同时覆盖所有客户端。不另做 REST API：没有第二个消费者，多一个监听端口就多一个攻击面。

## 3. MCP 服务

### 3.1 进程和传输

- **第一阶段：独立进程，直接读本机数据库。** `SiteMoment.app/Contents/MacOS/sitemoment-desktop mcp`（Windows：`sitemoment-desktop.exe mcp`）。`main.go` 在启动 Wails 之前检查 `os.Args[1] == "mcp"`，转进 `internal/devbridge`，不开窗口。
  - SQLite 是 WAL 模式，和正在运行的桌面端同时读没问题；写（记录修复、建任务）走同一个库，靠 busy timeout 排队，桌面端通过已有的 `tasks:changed` 之类的事件刷新。现在桌面端是进程内发事件，第二阶段的桥接再处理跨进程通知；第一阶段桌面端下次加载页面时就能看到。
  - 桌面端不开也能用（只读本机数据），这对「晚上让 Codex 自己修」很重要。
  - 需要实时读产品错误样本时，用钥匙串里的 MXDP token（同一个系统用户，`internal/secret`），出站 HTTP 照常走 `internal/netproxy`。
- **第二阶段：桌面端内的桥接**（见 §7）。需要桌面端在运行的能力（触发同步和体检、采集器、要人确认的付费数据）通过本机 Unix socket / Windows 命名管道交给正在运行的应用；`mcp` 子命令发现应用在运行就转发，否则这些工具回答「需要打开 SiteMoment」。
- 实现用 MCP 官方 Go SDK（`github.com/modelcontextprotocol/go-sdk`；开工前核对版本和许可证与 AGPL-3.0 兼容）。工具结果同时给 `content`（给模型读的文字，沿用 Agent 工具的写法）和 `structuredContent`（JSON，方便脚本）。

### 3.2 站点怎么确定

编程 AI 一般在某个站点的代码仓库里启动，MCP 进程的工作目录就是仓库目录。每个工具的 `site` 参数可选，按这个顺序确定站点：

1. 参数里给了 `site`（域名）；
2. 工作目录（或它的上级目录）是设置里某个站点「关联的代码仓库」；
3. 仓库根目录有 `.sitemoment` 文件（一行域名，可以提交进仓库，方便多台电脑）；
4. 本机只有一个站点。

都对不上时，工具返回本机的站点列表和「请传 site 或在设置里关联仓库」，不猜。MXDP manifest 里已经有 `repository` 和 `source_root`：关联了 MXDP 的站点，按 git remote 匹配 `repository` 也可以自动认出来。

### 3.3 工具（第一阶段）

命名统一 `sm_` 前缀，避免和其他 MCP 服务重名。只读工具默认开启，写工具要在设置里单独打开。

**只读**

| 工具 | 作用 | 数据来源（现有代码） |
|---|---|---|
| `sm_sites` | 本机站点、各自绑定的数据源、数据最新到哪天、关联的仓库 | `store.Sites`、`app.PortfolioService` |
| `sm_fix_queue` | **核心**：按优先级的待修清单，见 §3.4 | 体检 `issues`、MXDP 错误/接口/AI、GSC 事实、任务 |
| `sm_item` | 清单里一条的详情：网址问题给最近一次抓取的证据；产品错误给最近的样本和调用栈（实时从产品读，标出仓库里的 `文件:行号`）；搜索机会给相关查询词和页面数据 | `agent/tools_product.go`、`internal/health` |
| `sm_page` | 一个网址的全部信息：最近抓取（状态码、title、description、canonical、h1、noindex、跳转、内链数）、近 28 天 GSC 点击/展示/排名和带来流量的前 20 个词、GA4 着陆会话、收录检查结果、相关问题 | `store.Pages`、`GSCQuery`、`GAQuery`、`internal/google` 网址检查结果 |
| `sm_search_data` | GSC / GA4 / Bing 按维度查询（就是 Agent 的 `gsc_query`/`ga_query`/`bing_query`，带行数上限） | `store.FactQuery` |
| `sm_playbook` | SEO 方法手册（复用 `internal/agent/playbooks`，加一篇「改代码时怎么修 SEO 问题」） | 现有 playbooks |

**验证**

| 工具 | 作用 |
|---|---|
| `sm_check_url` | 抓一个网址，跑和每日体检**同一套**审计规则，返回问题列表；给的是线上网址时，再和最近一次体检比较（修好了什么、新冒出什么）。**允许 `localhost` / `127.0.0.1`**，这样改完代码不用上线就能验证——`internal/rank` 的抓取器现在会拦掉回环地址，这里要加一个只放行回环地址、而且只在这个工具里用的选项，私网段（10/8、192.168/16 等）照拦。 |
| `sm_page_speed` | PageSpeed Insights（复用 `webdata.PSI`），只用于线上网址 |

**写（默认关闭）**

| 工具 | 作用 |
|---|---|
| `sm_mark_fixed` | 把清单里的一条标成「代码已修复」，带 commit、PR 链接、一句话说明。桌面端显示「代码已修复（Claude Code · abc1234），待上线验证」；下一次体检或产品同步时，确认问题真的没了就关掉，还在就退回「仍存在」并通知。也可以标 `wont_fix`（带理由，以后不再进清单）。 |
| `sm_create_task` | 建一个带验收条件的任务（复用现有任务：关键词 GSC 排名、网址状态码、是否收录、GSC 指标），来源记为「编程 AI」。用于看效果的改动，比如「改了标题以后 28 天内这个词进前 10」。按现有设置决定是否需要在桌面端确认才开始计时。 |

第一阶段**不提供**：付费的 SiteMoment 数据、采集器（谷歌搜索结果、趋势、PAA）、触发同步或体检、产品用户和事件（`people` 权限的数据）。

### 3.4 待修清单 `sm_fix_queue`

一个统一的格式，让编程 AI 不用分别理解体检、产品数据和搜索数据：

```json
{
  "site": "heartie.net",
  "generatedAt": "2026-11-29T09:00:00Z",
  "items": [
    {
      "id": "health:noindex_new:9f2c…",
      "kind": "seo",              // seo | error | performance | ai | search
      "priority": "P0",
      "title": "新出现的 noindex：/pricing",
      "where": { "url": "https://heartie.net/pricing" },
      "evidence": "上次体检 200 且可收录，这次 <meta name=robots content=noindex>",
      "suggestion": "去掉 noindex，或者确认是故意的再标 wont_fix",
      "verify": { "tool": "sm_check_url", "args": { "url": "https://heartie.net/pricing" } },
      "status": "open"           // open | fixed_pending | wont_fix
    },
    {
      "id": "error:grp_51",
      "kind": "error",
      "priority": "P1",
      "title": "TypeError: cannot read 'id' of undefined（当前版本 82ca1a4，28 天 41 次）",
      "where": { "file": "server/internal/router/role.go", "line": 212, "route": "GET /api/role/:id" },
      "verify": { "how": "上线新版本后看这个错误在新版本里是否还出现" }
    },
    {
      "id": "search:striking:ai%20roleplay%20apps",
      "kind": "search",
      "priority": "P2",
      "title": "「ai roleplay apps」平均排名 16.0，28 天 2 千次展示，落地页 /blog/ai-roleplay-apps",
      "suggestion": "检查标题、H1、首段是否覆盖这个词；补内链",
      "verify": { "tool": "sm_create_task", "args": { "kind": "keyword_rank", "keyword": "ai roleplay apps", "target": 10, "days": 28 } }
    }
  ]
}
```

- 来源和优先级：体检问题沿用现有 P0/P1/P2；产品错误只取**当前版本**仍在发生的，按 28 天次数排；接口按 5xx 比例和 p95；AI 调用按失败率；搜索机会（新规则，`internal/devbridge`）：排名 8–20 且展示量够大的词、CTR 明显低于同排名的页面、互相抢词的页面（复用体检的 cannibalization 规则）、可疑未收录页面。
- 参数：`kinds`（只看某几类）、`limit`（默认 20，最多 100）、`include_fixed_pending`。
- `id` 稳定（同一个问题每次生成都是同一个 id），`sm_mark_fixed` 和桌面端靠它对上。
- 每条都有 `verify`：告诉编程 AI 改完怎么验证，这是这个接口和「把数据丢给 AI」的区别。

### 3.5 安全和隐私

- **默认关闭**。设置 → AI 编程助手 打开总开关后，按站点勾选允许哪些站点；写工具是第二个开关。`mcp` 进程每次调用都从数据库读这些设置，桌面端里关掉立即生效。
- **只走 stdio，不监听端口**（第一阶段）。能启动这个进程的只有当前系统用户，和桌面端本身的信任边界一样。第二阶段的本机 socket 只对当前用户可读写（Unix socket 权限 0600；命名管道设置当前用户的 ACL）。
- **不给密钥**：任何工具都不返回 token、refresh token、API key；产品 token 只在进程内用来读样本。
- **产品数据隐私沿用 Agent 的规则**（README「隐私」一段）：不提供用户和事件；错误信息和调用栈隐去邮箱，接口用模板路径；样本里的请求参数照现有规则处理。把 `agent/tools_product.go` 里的隐去函数（`maskPhones`、`maskable` 等）抽到一个公共包（例如 `internal/redact`），Agent 和 MCP 共用一份，不复制。
- **调用记录**：每次调用记一行（时间、客户端名——取 MCP `initialize` 的 `clientInfo`、工具、站点、结果条数、是否写入），设置页能看最近 200 条，保留 30 天。
- **输出上限**：每次结果最多 10,000 字（和 Agent 一致），列表默认 20 条。
- **不花钱**：第一阶段完全没有付费工具；第三阶段如果开放，也必须在桌面端窗口里由人点确认（§7）。

## 4. 技能

### 4.1 Claude Code 技能 `sitemoment-seo`

桌面端「导出技能到项目」写出 `.claude/skills/sitemoment-seo/SKILL.md`（也可以放到 `~/.claude/skills/` 全局用）。内容要点：

```markdown
---
name: sitemoment-seo
description: Fix SEO problems, product errors and search opportunities for this site using SiteMoment data. Use when asked to improve SEO, fix crawl/health issues, fix production errors, or work through the SiteMoment fix queue.
---

1. sm_fix_queue（不传 site，按当前仓库自动确定）。先做 P0，再做 P1。
2. 每条先 sm_item 看证据。网址问题用 sm_page 看这个页面的抓取结果和搜索数据；
   产品错误直接看 where.file / where.line 和调用栈。
3. 在代码里找到生成这个页面/接口的地方（Next.js：app/ 或 pages/；Hugo/Astro：content/ 和模板；
   Go 服务：router 下的 handler）。改最小的必要范围。
4. 本地验证：启动开发服务器，sm_check_url 传 localhost 网址，确认这条问题消失、没有新问题。
   产品错误补一个能复现的测试。
5. 提交后 sm_mark_fixed（带 commit 和一句说明）。看效果的改动（标题、内容、内链）
   再 sm_create_task 建验收任务，不要声称排名会提升。
6. 不要为了让检查通过而删内容、加 noindex 或改 robots.txt；拿不准的改动先问用户。
```

### 4.2 Codex / 其他客户端

同样的工作流写成一段可以粘进 `AGENTS.md` 的说明（设置页「复制 AGENTS.md 片段」）。MCP 本身还提供两个 **prompt**（`sm_seo_pass`、`sm_fix_errors`），支持 MCP prompts 的客户端直接用斜杠命令调出，不用装技能文件。

## 5. 桌面端改动

设置里新的一块「AI 编程助手」：

- 总开关、按站点授权、写操作开关（含说明：能做什么、不能做什么）；
- **安装命令**，一键复制（路径按实际安装位置生成）：
  - Claude Code：`claude mcp add sitemoment -- "/Applications/SiteMoment.app/Contents/MacOS/sitemoment-desktop" mcp`
  - Codex：`codex mcp add sitemoment -- "/Applications/SiteMoment.app/Contents/MacOS/sitemoment-desktop" mcp`
  - Cursor 等：一段 JSON 配置
  
  只给命令，不替用户改其它工具的配置文件。
- 每个站点「关联代码仓库」（选文件夹），以及「写 `.sitemoment` 文件到仓库」；
- 「导出技能到项目」「复制 AGENTS.md 片段」；
- 调用记录列表；「测试」按钮（自己起一次 `mcp` 进程，跑 `sm_sites`，显示结果）。

其它页面：体检问题、产品错误、任务上显示「代码已修复（客户端 · commit），待上线验证」和后续结果；通知里加「编程 AI 标记的修复已在线上确认」「标记已修复但仍存在」。

## 6. 代码结构

- `internal/devbridge/`：MCP 服务、工具定义、站点确定、待修清单生成、调用记录。不依赖 Wails（AGENTS.md 的规矩）。
- `internal/redact/`：从 `internal/agent` 抽出的隐去函数，Agent 和 devbridge 共用。
- `internal/rank`：抓取器加「允许回环地址」的选项，默认关闭，只有 `sm_check_url` 打开；单测覆盖回环放行、私网仍拦、跳转到私网仍拦。
- `internal/store`：迁移 `0016_devbridge.sql`——`fix_marks`（site_id、item_id、status、commit、pr_url、note、client、created_at、verified_at、result）、`devbridge_calls`（调用记录）；设置项 `devbridge.enabled`、`devbridge.write`、`devbridge.sites`、每个站点的 `repo_path`。
- `main.go`：在 Wails 启动前分派 `mcp` 子命令；`cmd/sitemoment-mcp/` 供开发时 `go run`。
- 复用而不是复制：数据查询走现有 `store` 函数和 `app` 服务；网址审计走 `internal/health` 的规则；任务走 `internal/tasks`。Agent 工具里能直接用的（`gsc_query` 等）抽出共用的查询层，两边各自包一层（Agent 要给模型读的文字，MCP 还要结构化 JSON）。

## 7. 分阶段

| 阶段 | 内容 | 完成标准 |
|---|---|---|
| **P1 只读 + 本地验证**（先做） | `mcp` 子命令；`sm_sites`、`sm_fix_queue`（体检 + 产品错误 + 搜索机会）、`sm_item`、`sm_page`、`sm_search_data`、`sm_playbook`、`sm_check_url`（含 localhost）、`sm_page_speed`；设置页开关、安装命令、调用记录；技能导出 | 在 heartiex 仓库里用 Claude Code 和 Codex 各跑一遍：拿到清单 → 改一个体检问题 → `sm_check_url` 对 localhost 验证通过；`internal/devbridge` 单测（用 t.TempDir 的库）和一个起真实 `mcp` 进程走 JSON-RPC 的集成测试 |
| **P2 写回和闭环** | 站点按仓库自动确定（`.sitemoment`、MXDP repository 匹配）；`sm_mark_fixed`、`sm_create_task`；「待上线验证」状态、体检和同步后自动确认、通知 | 标记修复 → 上线 → 下一次体检自动关闭；标记了但没修好会退回并通知 |
| **P3 桌面端桥接** | 本机 socket；需要应用在运行的工具：触发某个站点同步或体检、采集器（谷歌搜索结果，照常限速，验证码照常弹窗）、付费数据（**桌面端弹确认条，人点了才扣积分**，编程 AI 那边等待或超时） | 应用关着时这些工具明确返回「请打开 SiteMoment」；付费调用没有人确认就不会扣费 |
| **P4 Windows** | Windows 上 GUI 子系统的 exe 作为 stdio 子进程的行为（需要实测；不行就随安装包另发一个控制台子系统的 `sitemoment-mcp.exe`）；命名管道 ACL | Windows 上 Claude Code / Codex 能连上 |

## 8. 决定（负责人 2026-11-29 确认，均按推荐）

1. **二进制形态**：同一个二进制带 `mcp` 子命令（推荐：只有一个文件要签名和更新），还是单独的 `sitemoment-mcp` 命令行工具（Windows 上可能必须，见 P4）。
2. **默认权限**：推荐默认全关，打开后只读；写操作单独开。
3. **产品用户数据**：推荐编程 AI 永远拿不到用户和事件（改代码用不上，风险大）。
4. **积分**：推荐编程 AI 永远不能自己花积分；P3 里也只能通过桌面端的人工确认。
5. **待修清单里搜索机会的阈值**（排名区间、最少展示量）：先用「排名 8–20、28 天展示 ≥ 100」，实测后调。
6. P1 是否同时做 P2 的「站点按仓库自动确定」：工作量小、体验好，推荐一起做。

## 9. 风险

- **编程 AI 为了让检查通过做出有害的改动**（加 noindex、删页面、改 robots.txt）：技能里明确禁止；`sm_check_url` 的结果里，对这几类变化单独标「高风险改动，确认是故意的」。
- **清单太长、AI 乱改**：默认只给 20 条、P0/P1 优先，每条有验证方法；搜索类改动只建任务看效果，不承诺结果。
- **数据库并发**：MCP 进程写入很少（标记、任务），用短事务和 busy timeout；加一个两个进程同时写的测试。
- **本地验证和线上不一致**（开发服务器和生产构建渲染不同）：`sm_check_url` 的结果写明「本地结果，上线后用线上网址再查一次」，P2 的自动确认兜底。
