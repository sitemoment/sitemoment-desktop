# OutreachDex 改写为 Go / Wails v3：验证 Kition kit 的跨语言接入

2026-11-09 · 依据：`crates/*`、`src-tauri/src/main.rs`、`web/src` 的代码；`../../KitionAI/kition-sdk` 的 `docs/sdk/headless.md`、`docs/platform/{getting-the-sdk,conformance}.md`、`docs/platform/kits/{host,engine}.md`、`schemas/{kit-protocol,kit,mcp-tools}.schema.json`；本机环境（Go 1.26.4）；Wails v3.1.0。

## 目的

**核心是验证：一个非 Rust、非 Node 的宿主，只靠 Kition SDK 的公开交付物，能不能完整接入 kit.table 和 kit.note。** OutreachDex 只是载体。它对 kit 的用法够全：后台写入、Agent 命令、编辑器嵌入、MCP 工具、来源标记。

Kition 目前只有两种宿主实现：Rust 的 `kition-kit-host` crate 和 Node 的 `@kition/sdk/node`（`openHeadless`）。OutreachDex 现在走的正是 Rust 这条，还用到了只有 Rust 才有的进程内 `table-sdk` / `note-sdk`。改成 Go 之后，这些路都走不通，只能按协议和文档接入，这就是要验证的东西。

没有用户，所以**不考虑任何兼容性**：数据目录、SQLite 结构、密钥存储、二进制名、CLI、自动更新都可以重新设计；Tauri 相关的东西全部删掉。

## 验证规则

这几条比功能本身更重要，决定了验证有没有意义。

1. **Go 代码只按公开材料写**：kition-sdk 的文档和 schema、每个 kit 的 `kit.json` 和 `agent/commands.json`、SDK bundle 里的文件。不读 `kition-*` 的 Rust / TS 源码去猜行为，`kition-kit-host` 也不当参考。
2. **每个问题都提 issue**：被迫看源码、靠试错才弄明白，或者行为和文档不一致，确认之后就到对应的 Kition 仓库提 issue（规则见下面的“问题怎么提”）。`docs/kition-integration-findings.md` 是总表，每条写类别（文档缺失 / 协议缺口 / 行为与文档不符 / 交付物缺失）、issue 链接和状态。
3. **不绕过**：缺什么就在 Kition 里修（加规范、加接口、加测试），修完 OutreachDex 再接。不复制 Kition 的实现，不打 patch，不在宿主里做兼容层。
4. **交付物只从 SDK bundle 拿**：用 `bin/<platform>/kition-table`、`kition-note`、`kits/*.tgz`、`npm/*.tgz`，不用 `target/debug`，不用 Cargo path 依赖，不用 pnpm `link:`。这样本仓库和它的 CI 完全不需要 Rust，同时也验证了 bundle 能用。

## 问题怎么提

**提到哪个仓库**：问题属于哪个项目，就提到那个项目的仓库，没有默认的收集仓库。Kition 的仓库（都在 `KitionAI` 组织下，均为私有）：

| 问题所在 | 仓库 |
|---|---|
| KHP 协议本身：消息、启动握手、帧格式、协议合规 | `KitionAI/kit-standard` |
| Kition 的 host / engine contract 文档、`schemas/*.json`、SDK bundle 和分发、`kition-kits-mcp`、JS 嵌入包 | `KitionAI/kition-sdk` |
| kit.table 的行为、`commands.json`、`asOrigin`、`.ktable` | `KitionAI/kition-table` |
| kit.note 的行为、来源标记、Markdown 文档 | `KitionAI/kition-note` |

Kition 以外的项目也一样，比如 Wails 的问题提到 `wailsapp/wails`，Go 依赖库的问题提到那个库的仓库，OutreachDex 自己的问题提到 `OutreachDex/OutreachDex`。

- 拿不准归哪里时，先确认问题出在谁的规范或代码里（查谁定义了这个行为），再提。一个问题涉及好几个项目，就分别提到各自的仓库，互相附上链接。
- 公开仓库（第三方项目、OutreachDex）的 issue 是公开的：只写最小复现，不贴 Kition 私有仓库的内容、内部文档和链接。同时按该项目的 issue 模板和贡献指南来写。

**提之前**：先用一个 Go 测试（`internal/khp` 或 `internal/kitpool` 下，build tag `kit`）稳定复现；用 `gh issue list -R <repo> --search` 查有没有重复。H1–H7 这类假设没确认前不提。

**怎么写**：用英文写，和 Kition 仓库保持一致。

- 标题：`[go-host] <一句话问题>`。
- 正文依次写：背景（OutreachDex 的 Go 宿主只按公开规范接入）、对应的规范章节、复现步骤（bundle 版本、kit 版本、命令和测试名）、期望、实际、对非 Rust 宿主的影响、建议怎么修（补文档、加接口还是改行为）。
- 标签：`documentation`、`bug` 或 `enhancement`，再加一个 `cross-language`（第一次提时在该仓库里建）。

**之后**：issue 链接写回总表。Kition 修好之后，用同一个 Go 测试验证通过，再关 issue、更新总表。阻塞的 issue 没关之前，对应的阶段不往下走。

## 接入面（验收清单）

| # | 接入面 | 规范 | OutreachDex 用来做什么 | Go 端怎么接 |
|---|---|---|---|---|
| 1 | Headless Kit Host Protocol | host contract、engine contract 2、`KitAgent` A1–A4、`kit-protocol.schema.json` | 邮件同步、导入、时间线、联系人表建字段建视图；Agent 改没在编辑器里打开的文件 | 自写 `internal/khp` 客户端，加常驻进程池 |
| 2 | 编辑器嵌入（Kit UI protocol） | `KitEmbed`、`KitFiles 1.1` | People 表格、档案 / 草稿编辑 | 前端仍用 JS 包；Go 提供宿主侧的文件读写、stamp、`host/generate` |
| 3 | 编辑器在线时的写入路由 | `ai/run`、`replica/*` | 文件在编辑器里打开时，宿主写入发给编辑器 | Go 发事件给前端，前端调 `ai/run`，再把结果回传 Go |
| 4 | Agent 工具 | `KitAgent 1.4`、`mcp-tools.schema.json`、`commands.json` | Agent 用的 `table.*` 工具 | Go 读 `commands.json` 生成 MCP 工具，并按 schema 校验 |
| 5 | 清单 | `kit.schema.json` | 支持的格式、能力、`headless.capabilities` | Go 读 `kit.json` 判断能力，不写死 |
| 6 | 来源标记 | host contract 的 origin 规则 | 宿主写入不进入用户的撤销历史 | `origin` 加上 `asOrigin: "system:<feature>"` |
| 7 | 新建文档 | getting-the-sdk §4：“没有新建文档的工具，由存储创建空文件” | 建 `contacts.ktable`、列表表格、笔记 | 写一个空文件，然后 `document.open` |
| 8 | 合规检查 | `docs/platform/conformance.md` | — | 把适用于宿主的 Kition 检查对 Go 宿主跑一遍 |

### 已知要验证的点（先当假设，M0 逐条确认）

调研时已经看到这些地方，非 Rust 宿主可能会卡住：

- **H1 启动握手**：环境变量名（endpoint / token / protocol / surface）、启动参数、stdout 的 ready 行 `{"type":"ready","protocolVersion":N}`、每行一个 JSON 的帧格式、Unix socket / 命名管道、`kit.initialize` 里的 token。这些在规范里有没有写全？`kit-protocol.schema.json` 只描述消息，不描述启动流程。
- **H2 来源标记**：`Origin` 只有 `user | agent`，`system:*` 靠表格命令自己声明的 `asOrigin` 参数。kit.note 对应的机制是什么？Rust 宿主用的 `table_sdk::AS_ORIGIN_PARAM` 和 `agent::input_json_schema` 只有 Rust 有，非 Rust 宿主能不能只从 `commands.json` 推出同样的信息？
- **H3 新建文档**：kition-table 能不能打开 0 字节的 `.ktable`？现在的代码用的是 `TableDocument::create`，这是进程内 API。
- **H4 保存**：`document.save` 由 kit 直接写盘。是原子写吗？宿主想做“文件版本没变才写”的乐观并发，规范给了什么手段（`document.export` 拿字节由宿主写？`document.didChangeOnDisk`？）。
- **H5 常驻进程**：一个 kit 进程长期打开多个文档时，外部改了文件怎么处理（重开还是通知），空闲多久退出，出错时 `reason` 怎么用，`$/cancelRequest` 之后进程还能不能继续用。
- **H6 交付**：getting-the-sdk 说 bundle 的分发渠道还没定。本地能不能用 `kition-sdk/tools/sdk-bundle.mjs` 打出 bundle，并且里面有 macOS arm64 / x64 的 kition-table / kition-note？
- **H7 进程内引擎**：非 Rust 宿主现在没有进程内引擎可用（编辑器里的 wasm 是给浏览器用的 wasm-bindgen 产物）。这一条先只记录，不阻塞：要不要提供 WASI 或 C ABI 的引擎，看 M0 的性能数据再定。

## 关键决策

### 1. Wails v3.1.0

- 安装 CLI：`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`。用 `wails3 init -t react-ts` 生成骨架，再把 `frontend` 指到现有的 `web/`；构建用 Taskfile。
- 后端拆成几个 Service 注册到 `application.New`，用 `wails3 generate bindings` 生成 TS 绑定：`WorkspaceService`、`FileService`（KitFiles 宿主侧）、`DocumentService`（注册、回复、generate）、`AppService`（`Call(root, action, args)`，承接 66 个业务 action）、`TerminalService`、`SystemService`（剪贴板、打开外部链接、在 Finder 显示）。
- 事件用 `app.Event.Emit`，前端用 `Events.On`；对话框用 v3 的 `application.Dialog`（消息、打开、保存）；关窗确认用窗口的 `RegisterHook(events.Common.WindowClosing)`。
- CSP 加在 AssetServer middleware 上，保留 `wasm-unsafe-eval`、`worker-src blob:`、`frame-src 'self'`。
- 第一版不做自动更新。

### 2. 引擎：全部走 headless KHP

- `internal/khp`：启动、握手、请求和响应配对、超时取消、通知、关闭，只按规范实现。它要能单独发布：结构上按将来放进 kition-sdk 做一个 Go 模块来写，不依赖 OutreachDex 的任何代码。
- `internal/kitpool`：每个工作区最多一个 kition-table、一个 kition-note，按需启动，空闲退出；文档保持打开，用文件 stamp 判断要不要重开（H5）。
- 路由和现在一样：文件在编辑器里打开时，通过事件交给 iframe（接入面 3）；否则交给常驻 kit。
- 每个文件一把锁，保证同一文档的写入串行。

### 3. 不考虑兼容，借机简化

- 二进制改名为 `outreachdex`，CLI 是 `outreachdex mcp | import | source check`；配置文件 `globalcontact.toml` 改名为 `outreachdex.toml`。
- 数据目录用 `os.UserConfigDir()/OutreachDex`，SQLite 重新建库，不做迁移。表结构以现在的 `schema.sql` 为起点整理。
- 密钥改存 macOS 钥匙串（`github.com/zalando/go-keyring`），不再有 `connection-secret.key` 文件。
- 先打 tag `rust-final`，然后**一开始就删掉** `Cargo.*`、`rust-toolchain.toml`、`crates/`、`src-tauri/`、`target/`。要看旧行为就去 git 里查。

### 4. 前端

- React 业务代码不动。新建 `web/src/app/native.ts` 封装 Wails 生成的绑定、事件和对话框，替换 9 个文件里对 `@tauri-apps/*` 的 import，然后删掉 `@tauri-apps/*` 依赖。
- 二进制用 base64 传，不再用 `number[]`。之后视情况把 `file_read` 改成走 AssetServer 直接传字节。
- 编辑器用的 JS 包（现在是 `kit-host` / `kit-protocol` 的 `link:`）改为从 SDK bundle 的 `npm/*.tgz` 安装，包名以 bundle 为准（规则 4）。

### 5. Go 依赖

| 用途 | 包 |
|---|---|
| 桌面壳 | `github.com/wailsapp/wails/v3` |
| SQLite | `modernc.org/sqlite`（表变更通知改成 store 层写完后显式通知，不用 update hook） |
| 配置 | `github.com/pelletier/go-toml/v2` |
| IMAP | `github.com/emersion/go-imap/v2` |
| 邮件解析 | `github.com/emersion/go-message`、`golang.org/x/text/encoding` |
| HTML 处理 / 转 Markdown | `golang.org/x/net/html`、`github.com/JohannesKaufmann/html-to-markdown/v2` |
| SMTP | `github.com/emersion/go-smtp` |
| 代理 | `golang.org/x/net/proxy`（HTTP CONNECT 自己写） |
| PTY | `github.com/creack/pty` |
| 钥匙串 | `github.com/zalando/go-keyring` |
| 其他 | 标准库：`net/http`、`crypto/tls`、`encoding/csv`、`archive/zip`、`regexp`；`github.com/google/uuid` |

## 目标目录结构

```
OutreachDex/
├─ go.mod
├─ main.go               CLI 子命令（mcp / import / source check），否则启动 Wails
├─ Taskfile.yml          wails3 dev / build / package
├─ build/                Info.plist、图标、entitlements
├─ services/             Wails Service：workspace、file、document、app、terminal、system
├─ internal/
│  ├─ khp/               Kit Host Protocol 客户端（可以单独发布）
│  ├─ kitpool/           常驻 kit 进程池、按文档加锁、stamp 判断
│  ├─ kits/              找到 bundle 里的 kit，读 kit.json、commands.json
│  ├─ core/              工作区、配置、联系人表 schema、模板（embed）
│  ├─ store/             SQLite、建表
│  ├─ docs/              注册与路由（编辑器 / kitpool）
│  ├─ mail/              IMAP 同步、解析
│  ├─ connect/           SMTP、代理、钥匙串
│  ├─ source/            GCSP/1 客户端与 check
│  ├─ mcp/               stdio MCP、桌面进程侧的 TCP 桥
│  └─ service/           业务 action、terminal、MCP 工具目录
├─ third_party/kition/   解开的 SDK bundle（gitignore）：bin/、kits/、npm/
├─ web/                  React（多一个 app/native.ts）
└─ docs/kition-integration-findings.md
```

## 分阶段

### M0 接入验证（4–5 天，最重要）

1. 打出 SDK bundle 并解开到 `third_party/kition/`（H6）。
2. 只看规范写 `internal/khp`，对真实的 `kition-table` / `kition-note` 跑集成测试：启动和握手（H1）；`document.open`、`commands.list`、`commands.execute`（带 `asOrigin`）、`document.save`、`document.close`；打开 0 字节文件（H3）；外部改文件（H4、H5）；超时取消；出错时的 `reason`；进程退出后的恢复。
3. 联系人表建字段建视图：把 `gc-core/schema.rs` 里那批命令改成 KHP 调用，执行成功。
4. 量化：1 万行 `contacts.ktable` 上 `records.list` 和 `records.create` 的延迟，以及常驻 kit 的内存（H7 的依据）。
5. 每确认一个问题就提一个 issue，写进总表；阻塞的问题先在 Kition 修好。

**退出条件**：H1–H6 都有结论，阻塞的 issue 都已在 Kition 修完、有回归测试，并已关闭。

### M1 壳和编辑器（1 周）

Wails v3 骨架、Service 和绑定、`native.ts`；工作区打开和新建；`FileService` 实现 KitFiles 宿主侧；kit.table / kit.note iframe 在 v3 的 WKWebView 里能加载（wasm、worker、CSP）；文件在编辑器里打开时的写入路由（接入面 3）；People 表格能编辑。

### M2 业务层（1.5 周）

contacts、channel、lists、notes、drafts、import / export、merge、memory、signals、activity、preferences、identity。参照 Rust 版的 `gc-service/tests/*.rs` 写 Go 测试（只当需求说明，不追求和旧输出逐字一致）。

### M3 邮件（1 周）

IMAP 同步、解析和 HTML 转 Markdown、SMTP 发送、代理；用本地测试服务器和固定邮件测试。

### M4 数据源（3 天）

GCSP/1 客户端、调度、`outreachdex source check`；用 `scripts/gcsp-mock.mjs` 测试。

### M5 Agent（1 周）

PTY 终端、MCP 桥、`outreachdex mcp`；从 `commands.json` 生成工具并按 `mcp-tools.schema.json` 校验（接入面 4）；`host/generate`。另外评估能不能直接用 bundle 里的 `kition-kits-mcp`：OutreachDex 需要把写入路由到打开着的编辑器，`kition-kits-mcp` 做不到的话就记一条 finding。

### M6 打包和总结（3 天）

- `wails3 package` 打包，kits 一起放进 bundle 资源，签名；CI 只装 Go 和 Node，kit 从 SDK bundle 拿。
- 跑适用于宿主的 Kition 合规检查（接入面 8）。
- 写验证结论，见下文“产出”。

**合计约 5–6 周。** M2、M3、M4 互不依赖，可以并行。

## 测试

- `internal/khp`、`internal/kitpool`：用 build tag `kit` 跑，对真实 bundle 二进制做集成测试，作为 Kition 跨语言接入的回归测试。
- 业务层：`go test -race`，加上 `go vet`、`staticcheck`。
- 浏览器流程测试（`web/tests/*.mjs`）：把 `__TAURI_INTERNALS__` mock 换成 Wails v3 runtime 的 mock。也可以改成在 `wails3 dev` 下连真后端跑，文件、服务和编辑器全是真的。

## 产出

1. 用 Go / Wails v3 跑起来的 OutreachDex，本仓库不含 Rust。
2. `docs/kition-integration-findings.md`：所有 issue 的总表，包括类别、仓库、链接、修复情况。
3. 接入成本：`internal/khp` 和 `internal/kitpool` 的代码行数、花的时间、issue 按类别和仓库统计的数量。
4. `internal/khp` 能否作为第一个 Go 宿主 SDK 放进 kition-sdk（或者作为独立模块发布），以及 headless.md 里要补的“非 Node 宿主”章节。

## 风险

| 风险 | 应对 |
|---|---|
| 启动握手没写进规范，Go 端只能看源码 | 本身就是要找的问题：记 finding，补规范，补完再写 |
| 常驻 kit 进程延迟或内存不可接受 | M0 量化；结论作为 H7（要不要做 WASI / C ABI 引擎）的依据 |
| v3 WKWebView 里 iframe / wasm / worker / CSP 行为不同 | M1 第一件事就验证；如果是嵌入规范的问题，按 `KitEmbed` 记 finding |
| `kition-kits-mcp` 不支持写入路由到编辑器 | 先用 OutreachDex 自己的 MCP，同时记 finding |
| 只验证了 macOS | 第一版只做 macOS；Windows 命名管道和 ConPTY 另排计划 |
