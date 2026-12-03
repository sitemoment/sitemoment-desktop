# Kition 跨语言接入问题总表

OutreachDex 的 Go 宿主只按 Kition SDK bundle 的公开材料接入 kit，接入中发现的问题都记在这里。规则见 [plans/go-wails-migration.md](plans/go-wails-migration.md)。

当前环境：Kition SDK bundle 0.14.1（版本固定在 `scripts/kition-sdk-version.txt`，用 `scripts/fetch-kition-sdk.sh` 下载），kition-table 0.2.19，kition-note 0.2.76，`@kition/embed` 0.5.0，均为 `kition-kit/2`，darwin-arm64；Go 1.26.4。M5、M6 在这个版本上完成。

| # | 类别 | 问题 | Issue | 阻塞 | 状态 |
|---|---|---|---|---|---|
| 1 | 交付物缺失 | bundle 里没有 Kit Host Protocol 规范；`docs/sdk` 有 20 处断链 | [kition-sdk#1](https://github.com/KitionAI/kition-sdk/issues/1) | — | 已修（0.12.0），已验证并关闭 |
| 2 | 行为与文档不符 | 规范只定义 v2，bundle 里的 kit 只认 v1 | [kition-sdk#2](https://github.com/KitionAI/kition-sdk/issues/2)、[kition-table#1](https://github.com/KitionAI/kition-table/issues/1)、[kition-note#1](https://github.com/KitionAI/kition-note/issues/1) | — | 已修（0.12.0），已验证并关闭 |
| 3 | 行为与文档不符 | `invalid_params` 从不带规范 §10 要求的 `data.errors`；`RpcError::invalid_params` 只能传一段文字 | [kition-sdk#3](https://github.com/KitionAI/kition-sdk/issues/3) | 否 | 已修（0.13.0），`TestIssue*` 验证后关闭 |
| 4 | 文档缺失 | 字段 `type` 没有 enum，宿主不知道有哪些字段类型；类型写错只报 “Failed to create field”；新建的 `.ktable` 自带一张示例表，文档没写 | [kition-table#2](https://github.com/KitionAI/kition-table/issues/2) | M2 建联系人表结构时阻塞（需要 email、url、单选、日期等类型） | 已修（0.13.0），`TestIssue*` 验证后关闭 |
| 5 | 行为与文档不符 | headless `commands.list` 里所有命令都没有 `description` 和 `output`（这个统计是 probe 的 bug，实际缺的少一些，见 0.13.0 验证）（KitAgent A1 要求有 `output.schema`）；table 的结果多包一层 `result` | [kition-table#3](https://github.com/KitionAI/kition-table/issues/3)、[kition-note#2](https://github.com/KitionAI/kition-note/issues/2) | M5 生成 MCP 工具时阻塞 | 已修（0.13.0），`TestIssue*` 验证后关闭 |
| 6 | 行为与文档不符 | `kition-kits-mcp` 按文档里的任何一种方式启动都是 0 个工具，只有把 `bin/` 加进 `PATH` 才行；文档和 `--help` 的参数写法也不一致 | [kition-sdk#4](https://github.com/KitionAI/kition-sdk/issues/4) | 否：OutreachDex 直接说 KHP | 已修（0.13.0），`TestIssue*` 验证后关闭 |
| 7 | 协议缺口 | `origin: "system"` 没有定义撤销语义：table 的 system 写入会被用户的撤销撤掉，要用表格自己的 `asOrigin` 才行；note 没有任何办法 | [kition-sdk#5](https://github.com/KitionAI/kition-sdk/issues/5) | M2 写档案时阻塞（宿主写入不能被用户撤销）；表格可以先用 `asOrigin` | 已修（0.13.0），`TestIssue*` 验证后关闭 |
| 8 | 协议缺口 | `document.didChangeOnDisk` 规定 kit “重新加载或报告冲突”，但没定义怎么报告；文档有未保存改动时，kit.table 什么都不说 | [kition-sdk#6](https://github.com/KitionAI/kition-sdk/issues/6) | 否：宿主的 FA9 版本检查保证不会覆盖 | 已修（0.13.0），`TestIssue*` 验证后关闭 |
| 9 | 协议缺口 | `@kition/embed` 的 `editor.commands.run` 不能指定来源：宿主通过打开着的编辑器写入时，状态栏显示 “Edited by the agent”，带上 `asOrigin` 也一样；`DocumentChange.by` 只有 person 和 agent 两种 | [kition-sdk#7](https://github.com/KitionAI/kition-sdk/issues/7)（与 #5 互链） | 否：写入能完成，但归属显示错误 | 已修（0.14.0，embed 0.5.0），打包版自测验证后关闭 |
| 10 | 协议缺口 | 宿主连接没发 `kit.shutdown` 就断开时（宿主崩溃、被强杀），kit 不退出，一直留在后台；§4 只规定了 `kit.shutdown` | [kition-sdk#8](https://github.com/KitionAI/kition-sdk/issues/8) | 否：宿主正常退出时会关掉 kit（`OnShutdown`），崩溃时会留下进程 | 已修（0.14.0），`TestIssueSDK8KitEndsWithHost` 和打包版 SIGKILL 验证后关闭 |
| 11 | 行为与文档不符 | `table.records.create` / `update` 的 `values` 里有对不上任何字段的键（比如用了标题而不是 `name`）时，直接丢掉，不报错，调用照样成功 | [kition-table#8](https://github.com/KitionAI/kition-table/issues/8) | M2 写联系人时有风险：键写错会悄悄丢数据，需要自己读回检查 | 已修（0.14.0），`TestIssueTable8UnknownValueKey` 验证后关闭 |
| 12 | 文档缺失 | 字段 `name` 没有说明格式和唯一性；显式给的 name 不合规（非 ASCII）或重名时，kit 不报错，直接改成别的名字（`电话x` 变成 `x`，重复的 `name` 变成 `name_2`） | [kition-table#9](https://github.com/KitionAI/kition-table/issues/9) | 否：OutreachDex 的名字都合规 | 已修（0.14.1，table 0.2.19），`TestIssueTable9ExplicitNames` 验证后关闭 |
| 13 | 协议缺口 | `@kition/embed` 没有办法让页面回答 `host/generate`（还有 `host/action`）：里面的 kit-host 支持 `generate`，embed 没传过去，所以嵌入的表格不能生成 AI 字段 | [kition-sdk#9](https://github.com/KitionAI/kition-sdk/issues/9) | 否：AI summary 由 Agent 的概览任务写；编辑器里的“生成”按钮暂时不可用 | 待修 |
| 14 | 交付物缺失 | bundle 里没有 `kition-kit-conformance`（也没有 Agent-ready 套件的 `khp-agent-conformance`）：宿主没法对自己打包的 kit 跑合规检查第 2 阶段，所以也做不了第 11 阶段（宿主发布） | [kition-sdk#10](https://github.com/KitionAI/kition-sdk/issues/10) | 否：OutreachDex 用自己的 `internal/khp` 测试代替 | 待修 |
| 15 | 文档缺失 | H11 要求按 SHA-256 锁定 kit 可执行文件，又要求用宿主的发布签名（macOS 要公证）。bundle 里的可执行文件只有 ad-hoc 签名，重新签名会改变文件，`SHA256SUMS` 的值就对不上了；文档没说这时宿主该锁定什么 | [kition-sdk#11](https://github.com/KitionAI/kition-sdk/issues/11) | 否：OutreachDex 签名后自己写 `kits.lock.json` | 待修 |

## 验证结论

### 接入成本

- **时间**：M0 到 M6 在 2026-11-09 一天里完成（05:04 第一次提交，到 22:00 左右），由一个编码 Agent 完成；计划估的是 5–6 周人力。等 Kition 修复和发布的时间不算在里面：0.12.0 到 0.14.1 一共 4 个版本，每次都是当天发布。
- **代码量**（Go，不含测试）：`internal/khp` 895 行（KHP v2 客户端：启动握手、帧、请求和取消、`files.*` 宿主端），`internal/kitpool` 510 行（常驻 kit、文档状态、写入路由、锁定），`internal/kitserve` 159 行（在本地源上提供 kit 包）。嵌入一侧：页面的 `TableEditor.tsx` 122 行、`native.ts` 116 行，Go 的 `DocumentService` 在 `services/services.go` 里。和 Kition 打交道的代码一共约 1,800 行，整个 Go 宿主约 14,800 行（测试 4,800 行）。`internal/khp` 的测试有 1,434 行，其中 `issues_test.go` 为每个 issue 留了回归测试。
- **issue**：一共 15 条，提在 3 个仓库，issue 编号 18 个（#2、#5 同时提在几个仓库）：

| 类别 | 数量 | 编号 |
|---|---|---|
| 交付物缺失 | 2 | #1、#14 |
| 行为与文档不符 | 5 | #2、#3、#5、#6、#11 |
| 协议缺口 | 5 | #7、#8、#9、#10、#13 |
| 文档缺失 | 3 | #4、#12、#15 |

| 仓库 | issue |
|---|---|
| kition-sdk | 11 条（#1–#11） |
| kition-table | 5 条（#1、#2、#3、#8、#9） |
| kition-note | 2 条（#1、#2） |

  12 条已修复并验证关闭（0.12.0–0.14.1）；还开着的是 #13（sdk#9）、#14（sdk#10）、#15（sdk#11），都不阻塞。真正阻塞过进度的是 #4（字段类型）、#5（命令没有输出 schema）、#7（system 写入能被用户撤销），都在一天内修好。

### `internal/khp` 能不能作为 Go 宿主 SDK

可以，作为独立模块最合适（比如 `github.com/KitionAI/kition-sdk/go/khp`），bundle 里只放源码包，不需要二进制。理由和要改的地方：

- 它只照公开的 v2 规范写，没有依赖 OutreachDex：`Launch`（启动、`ready` 行、`kit.initialize`、版本检查）、`Conn`（JSON-RPC 帧、取消、通知）、`FileHost`（句柄、分段写入、原子提交、版本冲突）都是通用的。依赖只有标准库。
- 发布前要做的：`ClientInfo` 里的版本、错误文字等 OutreachDex 自己的东西拿出去；`FileHost` 现在只认一个工作区根目录，要改成接口（`Read`、`Stamp`、`Write`、`Create`），让宿主自己决定文件放在哪；加上 `hostServices` 的扩展点（现在只发 `files`）；把 `kitpool` 里通用的部分（一个 kit 一个进程、崩溃后重启、`document.open` 缓存、`didChangeOnDisk`、冲突时 `document.reload`）也放进去，写入路由到编辑器那部分留给宿主。
- 有了它，`issues_test.go` 这样对真实可执行文件的测试可以变成 Go 版的 KHP 合规检查（第 14 节的 1、4、5、8 已经有了），在 `kition-kit-conformance` 进 bundle 之前顶上。

### headless.md 要补的“非 Node 宿主”一节

建议写这几点（都是这次实际碰到的）：

1. **最小接法**：照 `reference/kit-protocol.md` 实现 v2 客户端就够了，不需要 `kition-kits serve`；列出非 Node 宿主必须自己做的：`ready` 行、token、`kit.initialize` 的版本检查（协议版本和 `kit.version`，H11）、`files.*` 宿主端（句柄、`expected` 版本、分段写入后原子提交）、退出时发 `kit.shutdown`。
2. **宿主写入**：一律用 `origin: "system"` 加 `originLabel`，不进用户的撤销历史；文档在嵌入的编辑器里打开着时，要通过页面用 `commands.run(id, params, { origin: "system", originLabel })` 写，不要同时让 headless kit 写同一个文件；`didChangeState` 带 `conflict: true` 时用 `document.reload`。
3. **字段名**：建表时显式给 ASCII snake_case 的字段 `name`，写入用 name 不用标题（table#8、table#9 之前会悄悄丢数据或改名）。
4. **Agent 工具**：有嵌入编辑器的宿主不要直接用 `kition-kits-mcp`（它的写入到不了打开着的编辑器），按 `schemas/mcp-tools.schema.json` 和 kit manifest 自己提供 `<prefix>_commands/_run/_check`，写入走宿主的路由。
5. **嵌入的传输**：页面和宿主之间走 HTTP/1.1 时，宿主把请求交给编辑器、编辑器再回复，会占两个连接；同时进行的动作要少于浏览器的连接上限（每个源 6 个），否则会互相等到超时。页面重载后，要清掉旧编辑器的注册。
6. **打包**：只带用到的 kit 和平台的可执行文件；签名后自己锁定（`kits.lock.json`），因为重新签名会改变 `SHA256SUMS` 里的值（#15）。
7. **测试**：Wails v3 的 server 模式这类“把桌面应用当网页跑”的办法，能让 Playwright 在 Chromium 和 WebKit 里驱动真实的宿主和 kit 编辑器，只拦截原生对话框。

## 假设结论（计划里的 H1–H7）

| 假设 | 结论 |
|---|---|
| H1 启动握手 | ✅ v2 规范写全了，0.12.0 的 bundle 里也有；Go 客户端照规范实现，能跑通 |
| H2 `system` 来源标记 | ✅ 0.13.0 起 `origin: "system"` 加 `originLabel` 不进任何撤销历史，table 和 note 都一样（#7 已修）。通过打开着的编辑器写入时，0.14.0 起用 `commands.run` 的 `origin: "system"` 和 `originLabel`（#9 已修），`asOrigin` 不再使用 |
| H3 新建文档 | ✅ `document.open { create }` 配一个有 read + create + write 权限的句柄；新表格自带示例表（#4） |
| H4 保存的原子性和版本检查 | ✅ 由宿主的 `files.write` 分段写入、原子提交；别人改过文件后再保存，会得到 `-32015 file_conflict` |
| H5 常驻进程 | ✅ 取消请求后进程照常可用；文档没有未保存改动时，`didChangeOnDisk` 会重新加载；kit 崩溃后连接和请求会报错。文档有未保存改动时，0.13.0 起 `document.didChangeState` 带 `conflict: true`，用 `document.reload` 解决（#8 已修）。宿主连接没发 `kit.shutdown` 就断开时，0.14.0 起 kit 会在 5 秒内退出（#10 已修） |
| H6 bundle | ✅ 0.12.0 有正式发布，带 sha256；`scripts/fetch-kition-sdk.sh` |
| H7 进程内引擎 | ✅ 不需要，见下面的数据 |

## M0 性能（10,000 条记录的联系人表，常驻 kition-table 0.2.16，Apple Silicon）

| 操作 | 耗时 |
|---|---|
| `table.csv.import`（10,000 行） | 544 ms |
| `document.open` | 181 ms |
| `document.save` | 179 ms |
| `table.records.list`（第 5000 条起取 50 条） | 18 ms |
| `table.records.create` | 23 ms |

内存：kit 空闲时 3 MiB；新启动的 kit 打开这个 10,000 条记录的文件（9.8 MiB）后是 70 MiB；如果先导入了 10,000 行，会涨到 355 MiB，导入留下的内存没有释放。

## M1 结果（Wails v3 + `@kition/embed`）

- **嵌入可行**：kit 包按 embed reference §3 放在独立源上，由 Go 在 `127.0.0.1` 起的本地服务器提供（`internal/kitserve`），带 UI-H3 要求的 CSP 和 `frame-ancestors`。Wails v3 的 WKWebView 从 `wails://localhost` 页面嵌入它，iframe、引擎 worker 和 wasm 都正常加载，没有 CSP 或混合内容报错。
- **存储由 Go 提供**：`StorageProvider` 的 read / stamp / write 走 Go 的 `FileService`。编辑器和 headless kit 用同一种版本戳（内容的 SHA-256），所以两边互相能检测到冲突。
- **写入路由**：文档在编辑器里打开时，宿主写入通过 `document-request` 事件交给编辑器，用 `editor.commands.run` 执行并保存，结果和 headless kit 的格式一样。`OUTREACHDEX_SELFTEST=<一个还不存在的绝对路径>` 会在那里新建一个工作区，应用数据也放在那里，打开联系人表后自动跑一遍：写入、读回、给联系人补 slug、用户撤销。dev 构建和打包后的 `.app` 都通过。（M1 时它用的是 `=1` 加上次打开的工作区；那样没有工作区时会去开 `~/Documents/OutreachDex`，测试数据可能写进真实工作区，所以改成了这种方式。）
- **用了不公开的信息**：联系人表的字段类型 id（`long_text`、`single_select`、`datetime`、`checkbox`、`url` 等）和 `ai_config` 选项不在公开材料里（#4），来自迁移前用进程内 SDK 的代码。kit 都接受了这些 id，3 个模板都能建出工作簿。一个只看公开材料的第三方宿主做不到这一步。0.13.0 起这些 id 都在 `type` 的 enum 里，每种都有说明，这一条不再成立。
- **观察，未提 issue**：两个 kit 包的 `kit-ui.json` 写的是 `"protocol":"kition-kit-ui/1"`，而 KitFiles 1.1 说页面侧的文件接口在 Kit UI protocol 2.1（`kition-kit-ui/2`）。`@kition/embed` 0.4.0 封装了这一层，宿主看不到，目前不影响接入，所以只记录。

## M6 结果（打包和合规）

- **打包**：`make package` 出 `bin/OutreachDex.app`（81 MB）。bundle 里只带应用用得到的部分（`scripts/bundle-kits.sh`）：manifest、LICENSE、`schemas/mcp-tools.schema.json`、两个 kit 包和它们的 `kit.json`、当前平台的 `kition-table` 和 `kition-note`。文档、示例、npm 包、`kition-kits`、`kition-kits-mcp` 不带。
- **签名**（`scripts/sign-macos.sh`）：先签 kit 可执行文件，再把签好的文件锁定到 `kits.lock.json`（kit id、版本、SHA-256），最后签整个应用，锁定文件也一起封进签名。有 `MACOS_SIGNING_IDENTITY` 时用 Developer ID、hardened runtime 和时间戳；再有 App Store Connect API key 时会公证并 staple。`scripts/dmg-macos.sh` 做 DMG，签名、公证、staple。本机钥匙串里还没有 Developer ID 证书（没有替用户导入），所以只跑过 ad-hoc 流程；Developer ID 签名和公证**还没有跑过**。
- **CI 和发布**：`.github/workflows/ci.yml` 只装 Go 和 Node，kit 从 SDK bundle 拿，依次跑 `make test`、`make test-kit`、`make test-web`（Chromium 和 WebKit），然后打包并跑打包版自测。仓库是私有的，GitHub 的 macOS runner 要收费，所以只能手动触发；平时测试在本机跑。kition-sdk 也是私有仓库，CI 下载 bundle 要一个能读它 release 的 token（`KITION_SDK_TOKEN`）。发布在本机做：`make release`（`scripts/release-macos.sh`）用钥匙串里的 Developer ID 签名、公证、跑打包版自测、做 DMG，传到 GitHub 的草稿 release。
- **只有 Apple Silicon**：bundle 只有 darwin-arm64，所以只能出 arm64 版；Rust 版还出过 Intel 版。`host.md` 说 Kition 发布 macOS arm64 和 x64，但目前只有 arm64 的 bundle。交付渠道文档里写着“还没定”，所以只记录，没提 issue。

### 合规检查（接入面 8）

`conformance.md` 里适用于宿主、现在能对照的是宿主规则 H10–H14（`kits/host.md`，Agent-ready 阶段）。KitFiles、KitLinks、KitEmbed 的宿主测试，文档自己写着“还没有实现”，没有可跑的工具；KitEmbed 由 `@kition/embed` 负责，OutreachDex 不用 KitLinks。

| 规则 | 结果 |
|---|---|
| H10 带上 headless 可执行文件 | ✅ 两个 kit 都带了（bundle 只有 darwin-arm64） |
| H11 锁定版本和 SHA-256，不对就拒绝 | ✅ M6 补上：启动 kit 前核对 `kits.lock.json`（开发时用 bundle 的 `SHA256SUMS`），`kit.initialize` 回的 `kit.version` 和 `kits/<kit>/kit.json` 不一致也拒绝。打包版里改一个字节，应用就会报 “The Table kit doesn't match the one this OutreachDex was released with”。Kition 自己的锁定值在重新签名后用不上（#15） |
| H12 一个服务器提供所有 kit 的工具 | ✅ M6 改成从带的 kit manifest（`agent.prefix`、`name`）和 `mcp-tools.schema.json` 生成，不再写死；服务器说明里写了 kit 的名字。SHOULD 那条（告诉用户怎么在别的 Agent 里注册这个服务器）没做：OutreachDex 的 MCP 服务器要靠运行中的应用和只给它自己终端的 token，不能单独注册 |
| H13 不需要任何设置 | ✅ 打包版不需要环境变量；`OUTREACHDEX_KITION_SDK` 只用于开发；找不到 kit 时报 kit 的名字，不报变量名 |
| H14 沙盒 | ❌ 没做（SHOULD，最高一级才要求） |
| 第 11 阶段（宿主发布） | ⚠️ 锁定和签名做到了；要求的第 2 阶段（KHP 第 14 节的检查 1–10）没法跑，bundle 里没有 `kition-kit-conformance`（#14）。OutreachDex 自己的 `internal/khp` 测试（`-tags kit`，对 bundle 里的可执行文件跑）覆盖了检查 1、4、5、8；2、3、6、7、10 没有覆盖 |

## M5 结果（Agent）

- **范围**：Agent 面板的终端（creack/pty，最多 6 个；输出按字节顺序存进 SQLite，重启后能回放）、找 Claude Code 和 Codex（设置里的路径、PATH、常见安装位置，还有 `claude1`、`claude2` 这类一个账户一个的命令）、任务的第一句话（概览、回复、名单、数据源用户、同步）、31 个工作区工具（从 Rust 版移植，包括活动记录、`task.report`、`ui.open`、`context.get`，Agent 改了什么都记进这个人的记忆）。
- **MCP 怎么接**：`outreachdex mcp --workspace` 是 Agent 的 CLI 启动的 stdio 服务器，它把 `tools/list` 和 `tools/call` 通过 `127.0.0.1` 上带 token 的连接交给正在运行的应用。所以 Agent 的工具调用和页面走同一个 kitpool：文档在编辑器里打开着，写入就交给编辑器，不会和用户没保存的改动冲突。token 只给应用自己开的终端。
- **kit 工具**：按 bundle 里 `schemas/mcp-tools.schema.json` 的通用工具生成 `table_commands`、`table_run`、`table_check` 和对应的 `note_*`，去掉 OutreachDex 不提供的 `draft`、`preview`、`target`。`commands` 读 headless kit 的 `commands.list`，`run` 和页面的写入走同一条路（`origin: "agent"`），`check` 调 `document.check`。table 工具只能动 `contacts.ktable`，note 工具只能动 `notes/` 和 `campaigns/`，档案、草稿、记忆有自己的工具。Rust 版是一个命令一个工具（目录来自进程内 SDK）；现在只看公开材料，做的是通用工具：模型先查命令再执行，多一轮调用，工具数从几十个变成 6 个。公开的 schema 够用，没有遇到问题。
- **为什么不用 `kition-kits-mcp`**：它自己起 kit、自己读写文件，打开着的编辑器收不到它的写入（用户有没保存的改动时只能报冲突），也没法把调用记到 OutreachDex 的会话、活动和记忆里。它适合没有嵌入编辑器的宿主；有编辑器的宿主要自己转发，像上面这样。写嵌入宿主的文档时值得提一句。
- **测试**：Rust 版的 `activity.rs`、`terminal.rs` 改成了 Go 测试（`internal/app/agent_kit_test.go`）。端到端测试（`agent_kit_test.go`）让测试程序自己扮演 Claude Code：它读拿到的 `--mcp-config`，再通过真的 `outreachdex mcp` 和应用的连接调工具。浏览器测试 `agent.mjs` 用 Node 写的假 CLI（`web/tests/fixtures/terminal-agent.mjs`，替代 Rust 版的 Python 脚本，走 Codex 的参数格式），在 Chromium 和 WebKit 里走一遍 Agent 面板：记一条反馈并交给 Agent → 概览任务写出分析和记忆 → 回复任务存草稿并在终端旁边打开、键盘留在终端 → 进度、会话列表、今天页。测试都不调用真实模型。
- **AI 字段生成**：表格编辑器里的“生成”要宿主回答 `host/generate`，`@kition/embed` 0.5.0 做不到（#13）。现在 Agent 的概览任务会用 `contact.update` 写 AI summary；`table.ai.prepare` / `table.ai.apply` 也能由宿主自己填，等 sdk#9 的结果再决定。
- **没有验证**：真实的 Claude Code 和 Codex 会话没有在测试里跑（要登录账户，会调用模型）；Rust 版用真实 Codex 跑的那段测试已经改到 `web/tests/agent-pane.mjs --real-terminal`，默认不跑，也还没跑过。

## M4 结果（数据源）

- **范围**：GCSP/1 客户端和规范自检（`internal/gcsp`）、`outreachdex source check` 命令、增量同步（按页保存游标，每页的身份行一次 kit 调用写完）、身份匹配（已验证邮箱自动关联，未验证的等人确认，重新同步保留人的决定）、属性变化记录、事件证据文件和时间线、删除和退订的清理、10 个 `source.*` 动作、定时同步。名单的筛选说明现在用数据源 manifest 里的名称。
- **token**：和邮箱密码一样放进钥匙串；文档和帮助（4 种语言）里的“加密保存在本机”都改了，命令名也从 `globalcontact` 改成了 `outreachdex`。
- **测试**：用参考 mock（`scripts/gcsp-mock.mjs`）跑 Rust 版的数据源测试，数字和 Rust 版一致（23 人、74 个事件）；浏览器测试 `sources.mjs` 走连接向导、确认匹配、查看未关联的人。打包后的 `.app` 里的 `source check` 命令也试过。
- **Kition**：这一阶段没有遇到新的 Kition 问题。

## M3 结果（邮件）

- **范围**：收信（IMAP，go-imap v2）、解析成 Markdown（go-message、x/net/html、html-to-markdown）、发信（标准库 `net/smtp`）、HTTP(S) / SOCKS5 代理、退信 / 退订 / 自动回复识别、把邮件按联系人的邮箱渠道挂到时间线、`draft.send` 和所有发送前检查、每分钟一次的定时同步。邮件写进 `mail/messages/` 和 `mail/email.ktable`，表格通过 kit 写，打开着的编辑器照样走编辑器。
- **密码**：放进 macOS 钥匙串（go-keyring）；沙盒运行时放在沙盒自己的数据目录里，单元测试放内存，所以测试不会碰到真实的钥匙串。数据库里不再有密码。
- **测试**：IMAP 用 go-imap 自带的内存服务器、SMTP 用本地假服务器，都是真的网络连接。Rust 版的同步、退信退订、发送测试都改成了 Go 测试；浏览器测试 `mail.mjs` 在设置里配账户、在邮件页同步、手动归档、发出回复。
- **简化**：一批最多 100 封，一批的表格行一次 kit 调用写完，不再每封邮件都把整张表读一遍。Rust 版为旧 HTTP 接口做的后台任务（sync_runs、重试、恢复）没有移植。
- **Kition**：这一阶段没有遇到新的 Kition 问题。
- **没有验证**：真实邮件服务商（Gmail、Outlook 等）的 TLS 连接和真实钥匙串写入没有测，需要真实账户；本地测试只覆盖明文连接。

## M2 结果（业务层）

- **移植范围**：页面的 45 个业务动作都由 Go 实现（`internal/service`）：联系人、渠道、自定义字段、跟进、导出、修改历史、文档、Agent 记忆、写作偏好、手动记录、草稿和审批、手动标记已发送和发送前的检查、名单（筛选、准备、跳过、不再联系）、数据源身份的处理、CSV 导入、WhatsApp 和 LinkedIn 对话导入、合并联系人。邮件（M3）、数据源同步（M4）、终端和 MCP（M5）当时还没做（后来都补上了，见上面）。
- **测试**：Rust 版 `gc-service/tests` 里适用的部分都改成了 Go 测试（`go test -tags kit ./internal/service`，全部走真实的 kit）。名单和身份的测试自己写出同步后会有的身份行和证据文件，所以不用等 M4。
- **字段名**：联系人表的字段都显式给了 `name`（`Primary channel` 对应 `primary_channel`），建表后逐个核对（#12）。页面仍然按标题读写，标题到名字的转换在 Go 这一层。
- **浏览器测试**：Wails v3 的 server 模式（`go build -tags server`）能把整个应用当网页提供，Playwright 在 Chromium 和 WebKit 里直接驱动真实的 Go 后端和 kit 编辑器，只拦截原生对话框（`web/tests/harness.mjs`，`make test-web`）。
- **观察，不是 Kition 的问题，已在 OutreachDex 里修好**：
  - 页面重载时，编辑器来不及注销，宿主还把请求发给已经不在的编辑器，等 60 秒超时。现在页面启动时会先清掉所有编辑器注册。
  - 宿主请求交给打开着的编辑器以后，编辑器的回复本身也是一次页面→宿主的调用。HTTP/1.1 每个源只有 6 个连接，等编辑器回复的动作把连接占满时，回复就发不出去，只能等超时。现在页面最多同时跑 4 个动作。用 HTTP 传输、并且把宿主写入路由到嵌入编辑器的宿主都会碰到这个问题，以后写嵌入宿主的指南时值得提一句。
  - kit.note 0.2.76 的正文画在 canvas 上，嵌入的 iframe 标题是文件名，不是路径。

## 0.13.0 验证（kition-sdk 0.13.0，table 0.2.17，note 0.2.75）

`internal/khp/issues_test.go` 每个 issue 一个测试，只按 bundle 里的公开材料写：`go test -tags kit -run Issue -v ./internal/khp`，全部通过。

- **#3 `data.errors`**：table 的 `fields[1].type` 写错，返回 `path: "/fields/1/type"`，`expected` 列出全部类型；note 的 `markdown: 42` 返回 `path: "/markdown"`；`data.detail` 和第一条 `message` 相同。
- **#4 字段类型和示例表**：`type` 有 24 个值的 enum，每个都有一行说明，并写明没有 email / phone 类型；`internal/service/schema.go` 用到的 id 都在里面。新建的 `.ktable` 里是 1 号示例表，用 `origin: "system"` 删掉后，用户撤销不会把它找回来。
- **#5 description 和 output**：table 55 个命令、note 119 个命令都有 `title`、`description`、`output`；`table.tables.list` 和 `text.read` 的返回字段都在 output schema 里，必需字段也都有。table 的结果放在 `result.result` 里，旁边是 `change`，这是设计如此，output schema 写的就是这个形状。
- **#6 `kition-kits-mcp`**：从 bundle 根目录、`PATH` 里只有 `/usr/bin:/bin` 时，`--kits-dir kits` 和 `--kit bin/<platform>/kition-<kit>` 都能列出 17 个工具（table 8 个，note 9 个）。
- **#7 撤销**：table 先由用户写一行，再用 `origin: "system"`、`originLabel: "emailsync"` 写一行，用户撤销两次，只撤掉了用户那一行；note 只有宿主写入时 `canUndo` 是 false，撤销后内容不变。`originLabel` 不合格式时返回 `-32602`。
- **#8 冲突**：table 和 note 都测了。文档没有未保存改动时，`didChangeOnDisk` 会重新读文件，`conflict` 是 false；有未保存改动时保留改动，发 `document.didChangeState { conflict: true }`；`document.reload` 读回文件内容，`conflict` 和 `dirty` 都清掉；保存时遇到 `file_conflict` 也会进入冲突状态，文件不会被覆盖。
- **宿主的改动**：`kitpool` 的宿主写入改成 `origin: "system"` 加 `originLabel`，不再给命令加 `asOrigin`。只有经过编辑器的写入（`service/docs.go`）还用 `asOrigin`，因为 #9 还没修。
- **我的 probe 有 bug**：table#3 和 note#2 里说的 “0 个 description、0 个 output” 是统计错了：`kit_test.go` 的 `commandInfo` 只解码了 `id`、`mutates`、`enabled`、`params`，写出来的 JSON 里自然没有那两个字段。现在 `commandInfo` 解码规范里的全部字段。0.12.0 里实际缺的是：table 有 18 个命令的返回没有类型，note 有 88 个命令没有 output schema，还有一些说明写错了。这些由 kit 那边在这一版补上了。
- **未修**：kit 包里仍然没有 embed reference §3 说的 `agent/commands.json`（table#3、note#2 下的补充评论），只有 `checks.json` 和 `guide.md`。宿主可以从 `commands.list` 拿到同样的内容，所以不影响接入。

## 0.14.0 验证（kition-sdk 0.14.0，table 0.2.18，note 0.2.76，embed 0.5.0）

- **#9 编辑器写入的来源**：`service/docs.go` 把 `origin: "system"` 和 `originLabel` 交给页面，页面调用 `commands.run(id, params, { save, origin: 'system', originLabel })`，不再给命令加 `asOrigin`，`kitpool` 里检测 `asOrigin` 的代码也删了。打包版自测（`.app`，独立工作区）：宿主写入后读回正确；随后用户撤销返回 `done: false`，联系人还在；编辑器状态栏显示 “Edited by the app”，撤销按钮不可用（看的是只截 OutreachDex 窗口的截图）。
- **#10 宿主退出**：`TestIssueSDK8KitEndsWithHost`：宿主关掉连接后，table 和 note 都在 1 秒内退出。打包版：SIGTERM 时应用和 kit 一起退出；SIGKILL 应用后，kit 6 秒内自己退出。
- **#11 未知字段键**：`TestIssueTable8UnknownValueKey`：用标题 “Primary channel” 作键时，返回 `invalid_params`，`data.errors` 在 `/values/Primary channel`，消息里给出字段名 `primary_channel`；`records.update` 用不存在的键也被拒绝；用正确的 `name` 能写进去。M2 仍然要给联系人表的字段显式写 `name`。

## 说明

- 规划阶段（2026-11-09）为了盘点现有代码，读过 `kition-kit-host` 和 `kition-kit-protocol` 的 Rust 源码。`internal/khp` 是照 v2 规范写的；v1 是从源码里看来的，Go 端不用。
- 为了把 issue 提到对的仓库，查过几次源码，只是看问题出在哪一层，宿主代码不依赖这些信息：
  - #2：报错信息出自哪里；
  - #3：`RpcError::invalid_params` 能带哪些参数；
  - #5：`kition-kit-server` 会不会转发 `description` 和 `output`。当时以为 kit 没给这两个字段，其实是 probe 自己丢掉了，见上面 0.13.0 验证。
- `kition-kits serve`（`docs/sdk/hosts.md`）是官方推荐的最简单接法：它替宿主提供文件读写。OutreachDex 按 hosts.md 里 “Hosts that serve files themselves” 那一节，直接说 KHP，自己提供 `files.*`，因为这次要验证的正是这一层。
