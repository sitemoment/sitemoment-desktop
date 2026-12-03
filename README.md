# SiteMoment Desktop

开源的本地 SEO 运营客户端：多个站点的 Search Console、GA4、Bing 数据保存在你自己的电脑上，SEO Agent 在本机分析。

- 许可证：AGPL-3.0-or-later
- 设计文档：sitemoment 仓库 `docs/superpowers/specs/2026-11-10-sitemoment-desktop-design.md`

## 外联（原 OutreachDex，2026-12-02 合并）

外联是网站运营的一个环节：每个站点的菜单里有「✉ 外联」（产品和关键词之间），下面是「今日 / 人 / 名单」三页；「全部站点」标签里也有，显示所有站点的人。外联没有自己的侧栏，它的设置（外观、跟进、暂停发送、Claude Code 连接、写作偏好、工作区位置）在 ⚙ 设置 → 外联。邮箱账号是全局的（可以有多个，所有站点共用），在 ⚙ 设置 → 邮箱 里管理。Agent 是你自己的 Claude Code：运行一次外联「设置 → Claude Code」里的命令（`claude mcp add --scope user sitemoment-outreach -- <SiteMoment 程序> outreach mcp`），之后只要 SiteMoment 开着，Claude Code 就能通过 MCP 读写联系人、笔记和草稿（没有发送工具），`context.get` 能看到你在界面上选中的人和站点。连接信息由运行中的 SiteMoment 写在数据目录的 `outreach/mcp.json`（仅本人可读，每次启动更换，退出时删除）。页面上「让 Agent…」的按钮会把任务复制下来，粘贴到 Claude Code 里。

- **站点=项目**：外联工作区只有一个，每个站点对应一个以域名命名的项目（如 `kition.ai`，简介在工作区的 `campaigns/kition.ai.md`）。站点标签里的外联只显示这个站点的人（不再有项目列表，站点就是范围；「全部站点」标签里可以按项目切换），在「站点设置 → 外联」里还可以勾选其他项目归这个站点（比如 KitionPaper 归 kition.ai）；在站点标签的外联里新建的项目自动归这个站点。
- **产品用户自动成为联系人**：站点绑定了产品数据（MXDP）后，SiteMoment 同步下来的用户和事件直接进入外联，不会再去产品后台拉一遍。每次产品数据同步完、工作区打开时都会同步：新用户自动建成站点项目的联系人；已有联系人按验证过的邮箱关联，没有项目的归到站点项目；注册、购买、订阅等事件进入时间线（每天的 `active_day` 不进时间线，活跃情况看 `last_active_at` 属性）。来源 id 是域名换成短横线（`kition-ai`），证据文件在工作区的 `sources/kition-ai/`。邮箱匹配不确定的用户留在「来源」里等你确认。
- 只支持 macOS（Kition 的表格和笔记组件只有 macOS 版本，发布只带 Apple 芯片的组件）。在 Windows / Linux 上，外联会显示「不可用」。开发前先运行 `make kition`（下载并校验 `third_party/kition`），`make test-kit` 用来跑依赖这些组件的测试。
- 数据全部在 SiteMoment 的数据目录里：外联只有一个工作区 `outreach/workspace`（联系人表、人物笔记、草稿、邮件，仍是普通文件，「显示在 Finder 中」可以打开），其余数据（设置、邮箱账号、来源、Agent 会话、名单）和网站数据在同一个 `sitemoment.db` 里，表名以 `outreach_` 开头。第一次启动时，OutreachDex 的数据库（`~/Library/Application Support/OutreachDex/outreachdex.sqlite`，或旧版 SiteMoment 复制到 `outreach/` 的那份，导入后改名为 `.imported`）导入 `sitemoment.db`，它的工作区（默认 `~/Documents/OutreachDex`）复制进 `outreach/workspace`，邮箱、来源等设置跟着过来，旧文件夹原样保留作备份并留一个说明文件；旧的 OutreachDex 还开着时不搬，退出后重启 SiteMoment 再搬。邮箱密码第一次用到时，从钥匙串的 `OutreachDex` 项搬到 `SiteMoment` 项。
- 文档：`docs/outreach/`（架构、数据模型、GCSP、Agent 桥接、帮助中心原文）。

## 当前状态（2026-11-10）

**导航与范围 P1（2026-11-29）**：标题栏使用独立站点标签（最多 12 个）；打开 A 后再开 B，各自保留页面、Google / Bing 子视图、时间范围、筛选、展开项、滚动和 Agent 会话。标签可拖动排序，重启从 `ui.tabs` / `ui.activeTab` 恢复；删除站点自动关闭相应标签，关闭最后一个会留下「全部站点」。

- `⌘T`（Windows / Linux 为 `Ctrl+T`）打开站点，`⌘W` 关闭，`⌘1…⌘9`、`Ctrl+Tab` / `Ctrl+Shift+Tab` 切换。＋ 打开新标签，站点卡片 ▾ 替换当前标签；已打开的站点直接切过去。「全部站点」显示并排表，点行打开站点。
- 绑定统一移到「站点设置」：Search Console、GA4、Bing、MXDP，以及本站 AI 编程助手授权和仓库、体检、删除。数据页未绑定时点「去站点设置绑定」直接定位对应行；未绑 GSC 不影响其他已绑定数据源的概览 tiles。
- 标题栏 🔔 为通知，⚙ 打开按分类组织的全局设置，完成 / Esc 回到原标签。Google / Bing 账号显示被哪些站点使用；站点分类可添加、删除和排序（`ui.siteOrder`）。AI 模型、同步、网络、更新、通知、隐私沿用现有组件。
- 标签页面使用 `hidden` 保持挂载，后台请求与事件继续；隐藏产品页暂停 5 秒轮询，回到页面立即刷新。Agent 会话跟随标签，「全部站点」使用跨站点会话。

**AI 编程助手 P1（2026-11-29）**：同一个应用二进制支持 `mcp` 子命令（stdio，不开窗口、不启动同步），开发时用 `go run ./cmd/sitemoment-mcp`。在「全局设置 → AI 编程助手」打开总开关，在各站点「站点设置」授权，再复制 Claude Code / Codex / Cursor 的安装配置。提供待修清单、问题详情、页面和搜索数据、SEO 手册、单页体检（支持 localhost）与免费 PageSpeed；不提供产品用户、事件、密钥、付费或写操作工具。本地验证后仍须上线复查。

- 站点依次按显式 `site`、关联仓库、仓库根 `.sitemoment`、本地 git origin 与 MXDP repository 匹配、唯一站点确定；不匹配时返回已授权站点和说明。
- 站点设置可关联仓库、写 `.sitemoment`；全局设置可导出项目技能、复制 AGENTS.md 片段、测试连接和查看最近 200 条调用（保留 30 天）。写操作与修复闭环留待 P2；Windows 客户端 stdio 仍需实机验收。

**M0 结论**（详见 [`docs/spikes/2026-11-m0-collector.md`](docs/spikes/2026-11-m0-collector.md)）：引导页 → `wails:runtime:ready` → `SetURL` → 导航完成 → `ExecJS` → `RawMessageHandler` → `collect.Verify` 这条传输链路在 macOS 上走通，包括连续多次导航后 `ExecJS` 仍然生效。Windows 未测（没有 Windows 机器）。Google 搜索结果页的 DOM 已变化，相关搜索修好了，但 organic 结果的落地页 URL 大多提取不出来（`/url?q=` 变成了不透明 token，也没有 `<cite>` 元素），M3 真正做采集器时需要重新解决。

**M1 已完成的功能**（分支 `m0-m1`，后端改动在仓库 `sitemoment` 的分支 `desktop-auth`）：
- SiteMoment 账号登录：浏览器打开站内确认页，「继续」后换取 access/refresh token；refresh token 存在系统钥匙串（服务名 `SiteMoment`），退出重进保持登录。隐私提醒：macOS 上 go-keyring 通过 `/usr/bin/security` 存取钥匙串项，同一用户下的其它本地进程不需要弹窗确认也能读到。
- 多站点：添加、列表、删除。
- 连接 Google 账号（OAuth，PKCE + 回环端口），资源列表拉取和匹配。
- 绑定 Search Console 资源并同步 16 个月数据，同步状态（`同步中 query n/m` / `已完成` / `失败`）。
- 概览页：4 个 KPI、按天点击图（自写 SVG 组件，悬停显示数值）、查询词表，7d / 28d / 90d 切换。
- 深色控制台风格界面（CSS 变量主题，`frontend/src/theme.css`）。
- 本地 SQLite 存储（`modernc.org/sqlite`），业务逻辑都在不依赖 Wails 的包里，单测覆盖。

**M2 已完成的功能**（分支 `m2`，后端改动在仓库 `sitemoment` 的分支 `desktop-m2`）：
- GA4：用同一个 Google 授权列出媒体资源（Admin API `accountSummaries`），每个站点绑定一个媒体资源，按天同步会话、用户、互动会话、关键事件，以及着陆页和默认渠道组，回填 16 个月，最近 3 天每 6 小时重拉。
- Bing Webmaster：在设置里粘贴 API key（存系统钥匙串，名字 `bing-<后4位>`），每个站点绑定一个 Bing 站点；每 12 小时整体刷新每天的流量和按周的查询、页面数据（Bing 只提供最近几个月）。
- 概览页多出 GA4「会话」和 Bing「点击」KPI；「站点设置 → 数据源」绑定 / 更换 / 解绑 GA4 和 Bing。
- 关键词工作台：目标词、场景词手动添加，「意外流量」自动取 Search Console 最近 28 天展示量前 200 的查询；每个词显示 GSC 平均排名和展示；「取数 · Bing」用 Bing 关键词数据填搜索量（免费，近 4 周精确匹配）；「取数 · SiteMoment」先报价再确认，用 SiteMoment 数据（web.cafe `lookup_keywords`）填搜索量、KD、CPC，扣本月积分。每个数字都记录来源和日期，付费数据不会被 Bing 数据覆盖。服务端认为某次请求无论如何都会超过单次调用预算时，会在报价和目录里标 `tooLarge`；客户端据此直接拒绝，不会弹出「确认扣积分」的对话框。
- 状态栏显示本月 SiteMoment 额度（已用 / 总额）。

**M2 已知问题 / 待办**：
- web.cafe 没有公开 `lookup_keywords` 的响应结构，客户端按常见字段名宽松解析（`internal/cloud/keywords.go`）。第一次真实取数后如果搜索量或 KD 仍显示「—」，在后端数据库看原始响应：`SELECT data FROM seo_cache WHERE endpoint = 'lookup_keywords' ORDER BY fetched_at DESC LIMIT 1`，把实际字段名加进 `volumeKeys` / `kdKeys` / `cpcKeys`。
- 关键词市场固定为美国 / 英语（`internal/app/keywords.go` 的常量），以后做成站点设置。
- Bing 的历史保留时长、限流阈值 Microsoft 没有公开，以实际返回为准。
- [desktop] 相关的积分额度（免费版 / 付费版每月多少积分）是临时数值，还没有和负责人最终确认。

**M3 已完成的功能**（分支 `m3`，后端改动在仓库 `sitemoment` 的分支 `desktop-m3`）：
- 右侧 SEO Agent 面板（标题栏「Agent」按钮收起 / 展开）：每个站点多个会话，回答流式显示（Markdown，不渲染原始 HTML，链接在系统浏览器打开），工具调用显示成卡片（本地数据 / 免费网页 / 采集器 / SiteMoment 数据），停止按钮，花钱模式（只用免费 / 付费前确认 / 自动，自动模式每轮最多 20 积分）。付费数据在「先确认」模式下弹出确认条，写明最多扣多少积分和本月剩余。
- 模型（设置 → AI 模型）：SiteMoment 托管（登录后可用，按 token 扣本月积分：每 1,000 token 1 积分，精确到 0.01）、OpenAI 兼容接口（base URL + key + 模型名）、Anthropic（官方 Go SDK，默认 `claude-opus-5`）。key 只存系统钥匙串。模型不支持工具调用时自动改用 JSON 协议。
- Agent 工具：本地 GSC / GA4 / Bing / 关键词查询；站点体检、抓取网页、网址状态、旧网址检查、页面速度、谷歌联想、方法手册；采集器（谷歌搜索结果、谷歌趋势、People Also Ask）；SiteMoment 数据（web.cafe 的 13 个接口 + 付费谷歌搜索结果）。
- 采集器：隐藏的 WebView 窗口（最多 2 个）打开网页、注入 `collectors/<id>/collector.js`，结果经原生消息通道回传并核对来源和 nonce；谷歌搜索每次间隔 ≥10 秒、每天最多 200 次、缓存 7 天；遇到验证码时弹出窗口并在主窗口顶部提示，2 分钟内没人处理就失败（Agent 会建议改用付费结果）。谷歌结果页的不透明跳转链接由 Go 逐条 GET 解析成真实网址，解析不出来时退回到面包屑里的站点。
- 采集器页：内置和用户自己的采集器（放进数据目录的 `collectors/` 后「重新扫描」，第一次使用前要确认它访问的域名）、最近运行记录、需要人工处理的队列；状态栏显示采集队列和今天的次数。
- 安全：采集窗口里的网页不能访问应用的资源和 `/wails/runtime`（`internal/webview.Middleware` 按窗口名返回 403）；应用事件只发给主窗口。

**M3 已知问题 / 待办**：
- Windows 上没有测过（采集窗口、导航事件、WebView2 的消息通道）。
- 谷歌趋势采集器用的是 trends.google.com 网页自己调用的接口（`/trends/api/explore`、`widgetdata/multiline`、`widgetdata/relatedsearches`），形状只用桩数据测过；People Also Ask 在实测的结果页上没有出现，规则只用合成页面测过。第一次真实使用时核对，不对就改 `collectors/google-trends/collector.js`、`collectors/google-serp/collector.js` 并更新测试样本。
- 谷歌对刚搜完就连续解析跳转链接会限流（200 + 几秒后的 `/goto` 跳转），解析器一条一条、限流时等 10 秒重试一次；第二轮重试的效果没有在真实页面上验证过。
- 系统通知（macOS 通知中心）没做：需要签名的 app 包，放到 M5。
- Anthropic 的 server-side fallbacks（beta）没有开，模型拒答时直接报错。
- 托管模型需要后端 `desktop-m3` 部署后才能用（走 DevOpsPad，需要负责人同意）。

**M4 已完成的功能**（分支 `m4`，没有后端改动）：
- 每日体检：每个站点每天本地 08:00 自动体检一次（应用没开时，下次打开就补跑；也可以在体检页或概览的体检面板「立即体检」）。爬最多 300 页，遵守 robots.txt（按 `SiteMomentBot` 选组；robots.txt 返回 5xx 时不抓，并报 P0），用 SEO 审计规则查问题，再和上次体检对比：以前正常的页面现在报错（P0，附 301 建议）、新出现的 noindex（P0）、canonical 变了（P1）、GSC 最近 28 天点击或展示比前 28 天跌 30% 以上（P1，本机数据），以及谷歌没有收录的页面（P1，Search Console 网址检查：只查可疑页面，每次最多 50 个、每站每天最多 200 个）。问题分 P0/P1/P2，健康分 = 100 − 25×P0 − 8×P1 − 2×P2（按问题种类）。体检页有问题列表、记住的页面（筛选报错 / noindex / 跳转 / 未收录）和体检记录；站点列表显示健康分。
- 任务：Agent 用「创建任务」把建议变成任务，验收条件可以是关键词的 GSC 平均排名、网址返回的状态码、页面是否被谷歌收录、全站 / 页面 / 关键词的 GSC 指标。任务页确认后开始计时（或者打开「Agent 建议的任务直接开始」），每次同步和体检后自动复查，GSC 条件只统计开始之后的数据并显示开始前的基线；全部达标就通过，到期没达标就是未通过。
- 周报：每个站点每 7 天自动生成一份（数据全部来自本机：GSC、GA4、Bing、体检、任务），也可以「现在生成」；报告页里预览，导出 HTML（单文件，图表是内联 SVG）或 Markdown。
- 应用内通知（状态栏「通知」）：体检发现新的 P0、体检失败、Agent 建议了任务、任务通过 / 到期未通过、周报生成；点击跳到对应页面。
- Agent 新工具：体检报告、站点页面、创建任务、任务列表。

**M4 已知问题 / 待办**：
- 系统通知（macOS 通知中心）要签名的 app 包，放到 M5；现在只有应用内通知。
- 任务只能由 Agent 建，没有手工新建的表单。
- 网址检查只在体检时做，任务等收录要等下一次体检（任务盯着的网址每天最多查一次）。
- 体检只看站点首页能链到、或 sitemap 里列出的前 300 页；更大的站会显示「达到 300 页上限」。
- Windows 上没有测过保存对话框。

**已知问题 / 待办**：
- 手工端到端验收（Task 24 Step 2：真实登录、连接负责人自己的 Google 账号、5 个站点同步、和 Search Console 网页对比数字、7d/28d/90d 切换、1440×900 截图和 `design/mockups/2-console.html` 对比）需要负责人的 Google OAuth「桌面应用」客户端和已部署的后端，尚未执行，列为待办。
- 后端改动（`desktop-auth` 分支）尚未部署，需要走 DevOpsPad 发布流程并经负责人同意。
- 后端 MySQL 相关测试本机未跑（Docker 容器起不来，本机无 MySQL）；已完成的只有 `go build` / `go vet` / 编译期测试检查（`go test -run XXX`）。
- Windows 上的传输机制、以及连续触发验证码的流程，都还没有测试环境可以验证。
- Google OAuth 应用的审核（面向更多用户发布前，Google 可能要求验证）还没做。

**M5 已完成的功能**（分支 `m5`，后端改动在仓库 `sitemoment` 的分支 `desktop-m5`）：
- 打包：macOS 通用版（arm64 + amd64）`SiteMoment.app` + `.dmg`（`wails3 task darwin:release`），Windows 当前用户安装的 NSIS 安装包（带 WebView2 引导安装）；SiteMoment 图标；版本号来自 git tag（`cmd/stamp-version` + `-ldflags`）。
- 签名和公证已接好、按需打开：有 Apple 证书和 App Store Connect API 密钥时 `build/darwin/sign.sh` 用 hardened runtime 签名、公证、staple；有 Windows 证书时 `build/windows/sign.ps1` 用 signtool 签名。现在没有证书，发布的是不签名的版本。
- 自动更新：Wails 的 updater + GitHub Releases，更新包必须在 `SHA256SUMS` 里；更新签名（Ed25519，`cmd/updsign`）配好密钥对后强制要求——公钥编进客户端后，没有对上 `.sig` 的发布会被拒绝（fail closed），私钥只作为 GitHub Actions `release` 环境（要求审核者）的 secret，不会出现在别处。启动 30 秒后和之后每天检查，设置 → 软件更新可以手动检查、关掉自动检查；右上角的更新条下载、校验、重启。开发版（`dev`）不检查。
- 通知：新版本提示在应用里；窗口在后台时，采集需要人工验证、体检发现新的 P0 或失败、任务通过或到期未通过会发系统通知（设置 → 通知，可以关、可以发测试通知）。
- 隐私说明（设置 → 隐私说明），网页版隐私政策 `https://sitemoment.com/seo/privacy`（Google OAuth 审核要用）。
- GitHub Actions：`ci.yml`（推送和 PR：macOS 上 gofmt、vet、`go test -race`、`GOOS=windows` 交叉 vet、前端测试和构建；Windows 上编译和测试），`release.yml`（`v*` tag：测试 → 两个平台构建、按需签名 → 必须签名更新包 → `SHA256SUMS`、发布说明 → GitHub Release；不带 tag 手动运行只试构建两个平台、不发布、不要求更新签名密钥）。第三方 Action 按完整 commit SHA 锁定；工作流用 actionlint 检查过。
- 后端：`[seo] retired` 开关（默认关）：打开后 `/seo/` 变成下载和账户页、网页版 Agent 的对话接口返回 410、`/admx` 的 SEO Agent 标签页隐藏、「我的站」只给站长、巡检定时任务停止；`/seo/download`、`/seo/privacy`、`/v1/desktop/account` 一直可用。

**M5 已知问题 / 待办**：
- 没有签名：macOS 第一次打开要在「隐私与安全性」里放行，Windows SmartScreen 会提示；买了证书后按 RELEASING.md 加 secret 即可。
- macOS 没签名（ad-hoc）的 app 包里，系统通知服务能启动，但是否能拿到通知授权、通知能否显示没有实测（要人点授权），见端到端清单第 6 条；不行时只有应用内提示。
- Windows 上没有实测：安装包、WebView2 引导安装、系统通知、自动更新替换 exe，都只在 CI 里构建过。更新后「应用和功能」里显示的版本号还是安装时的（安装包写的注册表），卸载程序不签名。
- 自动更新要求应用所在的文件夹可写：macOS 装在「应用程序」里（管理员账户），Windows 用当前用户安装（安装包默认如此）。
- 更新签名密钥（`UPDATE_PUBLIC_KEY` / `UPDATE_SIGNING_KEY`）和 `release` GitHub Environment 还没有在仓库里设置（Task 18 由负责人决定时设置）；设置好之前，`release.yml` 的发布会在 `version` 任务就失败（缺 `UPDATE_PUBLIC_KEY`）。
- Google OAuth 应用审核还没提交（材料见 RELEASING.md）。

**产品数据（MXDP）**（分支 `matrix-projects`，进行中，没有后端改动）：
- 站点可以再绑定一个产品数据源：产品自己按 MXDP/1 提供用户、事件、错误、接口统计和 AI 调用统计。在概览或「产品」页底部的「数据源」里填产品地址（产品首页地址或 `…/mxdp/v1` 都行，必须是 https，本地开发可以用 `http://localhost`）和产品给的只读 token：先读一次产品的说明（manifest）核对，通过后才保存，token 只放系统钥匙串，界面不再显示。绑定后显示产品名、当前版本和 token 的权限，可以更换或解绑；换成另一个地址或解绑会删掉这个站点在本机的产品数据。
- 同步：增量拉取 token 能读的资源（只给运维权限时不拉用户和事件），每页数据和翻页位置一起写入，中断后接着拉；设置 → 同步 的进度表里有「产品数据」一行。被删除或退订的用户只留编号，资料和事件都删掉。
- 概览页多出「新增用户」「活跃用户」「错误（当前版本）」「5xx 比例」，只在绑了产品数据且有数据时出现。5xx 比例下降算好消息（绿色）；「错误（当前版本）」是这段时间里当前版本仍在发生的错误的次数，不和上期比（产品每天的错误次数不分版本，上期大多是旧版本的错误）。没有 Search Console 数据（或没绑 Search Console）的站点，概览页也显示已绑定、有数据的 GA4、Bing 和产品数据的 KPI。
- 新的「产品」页（左侧 ◈）：7 / 28 / 90 天；每日活跃 / 新增用户（本期对比上期）、事件类型表和最近的事件；错误默认只列当前版本里仍在发生的，按这段时间的次数排序，点开从产品实时读取最近的样本和调用栈，标出代码位置 `文件:行号`（带上产品声明的仓库目录）；接口按 5xx 或 p95 排序；AI 调用按线路汇总失败、重试、耗时和 token。没绑时显示绑定引导。
- Agent 可以用产品数据了（只有绑了产品数据的站点才提供）：「产品概览」「产品事件」「产品错误」（给 id 时从产品实时读取样本和调用栈）「产品接口」「产品 AI 调用」，提示词里带上产品名、当前版本、代码仓库和源码目录、数据最新日期，手册里多了一篇「产品数据怎么看」（先看当前版本的错误，再看 5xx 和变慢的接口、AI 失败，再和流量连起来看转化）。
- 「全部站点」页（左侧第一项 ▦）：所有站点一行一个并排看——GSC 点击和展示（带环比）、GA4 会话、Bing 点击、健康分、新增用户、活跃用户、当前版本的错误数、5xx 比例，以及每个数据源的同步状态和数据最新到哪天。7 / 28 / 90 天切换，每个数据源所有站点截止到同一天往前算（表格下面写明截至哪天；概览页仍按站点自己最新的一天）；没绑或还没有数据的显示「—」，不算 0。点表头按这一列排序（没有数的站点总在最后），点一行进入这个站点的概览。底部合计只加能相加的数（点击、展示、会话、新增用户、错误），健康分、活跃用户（去重人数）和 5xx 比例不合计。
- 跨站点分析：Agent 面板底部的范围选「全部站点」，会话不属于任何站点。提示词里列出所有站点、各自绑了哪些数据源和数据最新日期；Agent 先用「全部站点」工具看并排的数字，再给本机数据工具（GSC / GA4 / Bing 数据、关键词、体检报告、站点页面、任务、产品数据）带上 `site`（域名）深入单个站点。普通的站点会话里也能用 `site` 查别的站点；域名不对时工具会列出本机有哪些站点。「创建任务」带 `site` 时任务建在那个站点上（验收的网址也必须是那个站点的）。产品数据工具在有任何一个站点绑了产品数据时提供，下面的隐私规则对 `site` 查到的数据同样适用。
- 隐私：产品数据（含用户资料）只存本机；Agent 分析产品数据时，发给模型的只有汇总数字、事件标题、错误信息和调用栈、错误样本的接口模板（没有模板时是去掉查询参数的路径）、产品内部的用户编号；文字里的邮箱、像电话号码的长数字（7 位以上）和该用户的显示名、联系方式会被隐去（调用栈里只隐去邮箱，留着行号、列号）；反馈正文只有明确要求时才带，每条最多 500 字（设置 → 隐私说明）。隐去不了的：文字里提到的**别人**的名字，以及 token 没有用户（people）权限时用户自己的名字（本机没有用户资料可对照），仍可能发给模型。

**产品数据已知问题 / 待办**：
- 还没有对真实产品核对过：先用 `MXDP_TOKEN=<token> go run ./cmd/mxdp-check -base <产品地址>` 只读地看一下 manifest 和每种资源的第一页。
- 产品只按天报接口和 AI 的耗时，多天合在一起的 p95 是按请求数加权的平均值，不是真正的分位数。
- 「全部站点」每个数据源所有站点截止到同一天（页面上写明截至哪天），比其他站点落后超过 3 天的站点照常显示（灰色、按它自己最新的一天算），但不计入合计。

**搜索 / 流量页面**（分支 `matrix-projects`，2026-11-29 实测后调整，没有后端改动）：
- 导航挪进左侧站点面板（全部站点、概览、搜索、流量、产品、关键词、体检、任务、报告、采集器、设置），去掉了图标栏和顶部标签。
- 「搜索」页：Google（Search Console）和 Bing 并列切换。Google 有点击、展示、CTR、平均排名（各对比上期）、每日走势、查询词和页面前 50（页面数据第一次在界面上展示）；Bing 有点击、展示、CTR、每日走势、查询词和页面前 50。Bing 的查询词和页面按周汇总：本期取周起始日在本期起始日前 6 天到结束日的整周，更早的周算上期，每周只算一次，所以周表合计可能和每日 KPI 不同。
- 「流量」页只看 GA4：会话、用户（按天累加，不是去重人数）、互动会话、互动率、关键事件，每日会话走势，着陆页前 50 和渠道分布。
- 概览的 GSC 指标卡跳「搜索 › Google」，Bing 卡跳「搜索 › Bing」，GA4 会话卡跳「流量」。
- 站点列表和设置里的站点状态列出全部已绑定的数据源（GSC、GA4、Bing、产品数据）；设置里连上 Google 但有站点没绑 Search Console 时提示「还差一步」并能跳到概览；同步暂停时绑定数据源会说明「取消暂停后开始同步」，勾选框改叫「暂停同步（含手动同步和新绑定的数据源）」。

**如何运行**：

```bash
cd frontend && npm run bindings   # 生成 Wails TS 绑定
SITEMOMENT_DATA_DIR=/tmp/smd-dev \
wails3 dev
```

Google 登录（Search Console、GA4）的 OAuth client 默认来自 SiteMoment 后端的集中配置（`GET /v1/desktop/config`，负责人在后台 sitemoment.com/admx → 桌面客户端 设置，owner decision 2026-11-11：因为用户可能连接多个 Google 账号，不再要求每个人各自申请一个 Google Cloud 的「桌面应用」客户端）；应用启动时在后台拉取一次，并缓存在本地设置表，离线也能用上次拉到的配置。本地开发想用自己的 Google OAuth 客户端（不走后端那份）时，设置 `SITEMOMENT_GOOGLE_CLIENT_ID` / `SITEMOMENT_GOOGLE_CLIENT_SECRET`（env/ldflags 覆盖优先于后端配置，`internal/app/googleconfig.go`），例如：

```bash
SITEMOMENT_DATA_DIR=/tmp/smd-dev \
SITEMOMENT_GOOGLE_CLIENT_ID=<自己的 client id> SITEMOMENT_GOOGLE_CLIENT_SECRET=<自己的 secret> \
wails3 dev
```

注意：后端必须经过 `/api` 前缀访问（生产环境 `https://sitemoment.com/api`），因为确认页登录会 POST 到 `/api/auth/desktop/approve`；一个没有 nginx 之类反向代理剥离 `/api` 的裸本地后端无法完成登录。

**Bing Webmaster API key**：Bing Webmaster Tools → 右上角设置 → API 访问 → 生成 API key，复制到 SiteMoment 的「设置 → Bing Webmaster」。

**采集器手工检查**（会打开一个隐藏窗口查一次谷歌；遇到验证码会弹出窗口，需要人来处理，程序不会自动处理）：

    SITEMOMENT_DATA_DIR=/tmp/smd-check go run ./cmd/collect-check -c google-serp -q "thumbnail maker"

**自己的模型 key**：设置 → AI 模型，选「OpenAI 兼容接口」（填 base URL，如 `https://api.openai.com/v1`、模型名和 key）或「Anthropic」（填 key，模型默认 `claude-opus-5`），点「测试连接」。不登录 SiteMoment 也能用。

**体检和周报手工检查**（用临时数据目录；example.com 只有一页，几秒就体检完）：

    SITEMOMENT_DATA_DIR=/tmp/smd-m4 go run .
    # 添加站点 example.com → 几秒后站点列表出现健康分 92；报告页有第一份周报；状态栏「通知 1」

## 下载和安装

- 下载页：<https://sitemoment.com/seo/download>，或 [GitHub Releases](https://github.com/sitemoment/sitemoment-desktop/releases)。
- **macOS**（12 以上，Apple 芯片和 Intel 通用）：打开 `SiteMoment-macos-universal.dmg`，把 SiteMoment 拖进「应用程序」，从「应用程序」打开。直接在 .dmg 里打开的不能自动更新。还没有 Apple 签名的版本第一次打开会被拦：到「系统设置 → 隐私与安全性」点「仍要打开」（或者 `xattr -dr com.apple.quarantine /Applications/SiteMoment.app`）。
- **Windows**（10/11，64 位）：运行 `SiteMoment-windows-amd64-setup.exe`，装到当前用户（`%LOCALAPPDATA%\Programs\SiteMoment`，不需要管理员权限），没有 WebView2 的电脑会自动安装。还没有代码签名的版本 SmartScreen 会提示，点「更多信息 → 仍要运行」。
- **更新**：应用打开后和之后每天检查一次 GitHub Releases（设置 → 软件更新可以关掉或手动检查）。有新版本时右上角提示，「下载并安装」后核对 SHA-256（配了更新签名时还核对 Ed25519 签名），「重启并更新」替换应用本身，本机数据不动。
- **卸载**：macOS 删掉 `/Applications/SiteMoment.app`；Windows 在「应用」里卸载。数据目录（macOS `~/Library/Application Support/SiteMoment/`，Windows `%APPDATA%\SiteMoment\`）和钥匙串里的 `SiteMoment` 条目不会自动删除，需要的话手动删。
- **隐私**：设置 → 隐私说明；完整版 <https://sitemoment.com/seo/privacy>。

发布流程（打 tag、签名和公证的密钥、本机打包）见 [RELEASING.md](RELEASING.md)；负责人的端到端验收清单见 [docs/e2e-checklist.md](docs/e2e-checklist.md)。

## 开发

    go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
    wails3 dev

需要的环境变量（开发时）：

| 变量 | 作用 |
|---|---|
| `SITEMOMENT_API` | SiteMoment 后端地址，默认 `https://sitemoment.com/api` |
| `SITEMOMENT_GOOGLE_CLIENT_ID` / `SITEMOMENT_GOOGLE_CLIENT_SECRET` | 可选：覆盖 Google OAuth「桌面应用」客户端，不设置时用后端的集中配置（见上） |
| `SITEMOMENT_DATA_DIR` | 数据目录，默认系统应用数据目录下的 `SiteMoment` |

测试：`go test ./...`
