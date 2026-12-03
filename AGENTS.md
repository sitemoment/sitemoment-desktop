# Agent notes

- 每个 Go 源文件第一行是 `// SPDX-License-Identifier: AGPL-3.0-or-later`。
- 业务逻辑放在 `internal/*`，不要依赖 Wails；只有 `main.go`（含 `notify.go`）、`cmd/*` 和 `internal/webview`（采集器窗口）引入 `github.com/wailsapp/wails/v3`。例外：`internal/updates` 只引入纯 Go 的 `pkg/updater`（不开窗口；更新事件只发主窗口，不用 `app.Updater`，它的事件会广播到所有窗口）。
- 采集器窗口里打开的是第三方网页：应用事件只发给主窗口（不要用会广播到所有窗口的 `Event.Emit`），`webview.Middleware` 必须挂在 `AssetOptions.Middleware` 上，挡住采集器窗口访问应用资源和 `/wails/runtime`。
- `OriginInfo.IsMainFrame` 在 Windows/Linux 上 Wails 一直给 false（不是「不是主框架」，是这个字段没填），所以 `internal/webview` 用 `isMainFrame`（按平台 build tag，darwin 用 `IsMainFrame`，其余平台比较 `Origin`/`TopOrigin`），不要直接读 `o.IsMainFrame`。
- 密钥（Google refresh token、SiteMoment refresh token、模型 key）只放 `internal/secret`，不写数据库、不写日志。Google OAuth client 的 id/secret 不算在内：桌面客户端的 secret 本来就不是机密（Google 自己的说法），默认来自后端 `GET /v1/desktop/config`（后台集中配置），缓存在 `settings` 表的 `google.clientId` / `google.clientSecret`（`internal/app/googleconfig.go`），本地开发可以用 `SITEMOMENT_GOOGLE_CLIENT_ID` / `SITEMOMENT_GOOGLE_CLIENT_SECRET`（或发布时的 ldflags）覆盖。
- 出站 HTTP 一律走 `internal/netproxy`（跟随系统代理 → 环境变量 → 直连）：用 `main.go` 里的 `proxy.Client(...)` / `proxy.Transport()` / `proxy.Proxy`，不要新建 `&http.Client{}` 或用 `http.DefaultClient`（从 Finder 启动的应用没有代理环境变量，国内用户连不上 Google）。`internal/rank` 的抓取器走代理时也先在本地解析并检查目标地址，不要绕开。
- 界面风格以 `design/mockups/2-console.html` 为准；颜色用 `frontend/src/theme.css` 的变量。
- 测试数据不能写进用户的数据目录：测试一律用 `t.TempDir()`；手工运行用 `SITEMOMENT_DATA_DIR=/tmp/...`。
- `main.go` 嵌入 `frontend/dist`，所以 `go build ./...`、`go vet ./...` 之前先 `cd frontend && npm run build`，并 `wails3 generate bindings -ts -i`（和 `build/Taskfile.yml` 一致；也可以 `cd frontend && npm run bindings`）。裸的 `wails3 generate bindings` 只生成带 JSDoc 的 `.js`，没有 `.d.ts`，`api.ts` 对着它类型检查不严。
- 发布见 `RELEASING.md`：版本来自 git tag，`build/` 里的版本号由 `cmd/stamp-version` 在 CI 里写入，不要手改提交；release 的文件名不带版本号（`internal/updates/assets.go`），不要改名。不要自己推 tag，除非负责人要求发布。不要运行 `wails3 task common:update:build-assets`：它用 Wails 的模板覆盖 `build/` 下改过的文件（产品信息、图标、Taskfile、NSIS）。
- 外联（outreach，原 OutreachDex 应用）：Go 在 `internal/outreach/*`（不依赖 Wails），接线在 `outreach.go`，页面在 `frontend/src/outreach`。它的事件经 `outreach.go` 加 `outreach:` 前缀、只发主窗口；邮箱密码走 `internal/secret`（`secret.Prefixed` 前缀 `outreach.`，`secret.Migrating` 首次读取时从旧的 `OutreachDex` 钥匙串项搬过来）。外联的 Agent 用 `sitemoment-desktop outreach mcp` 子命令（不要和 SiteMoment 的 `mcp` 混用）。
- 外联按站点组织（站点=项目）：站点的项目名是域名，产品用户（MXDP）经 `internal/outreach/sitesource` 从 SiteMoment 库读出、当作 GCSP 来源（base `sitemoment:site/<id>`，id `service.SiteKey(host)`）同步，并全部自动成为联系人（`service.autoContacts`）。不要再让外联直接访问产品后台。站点额外的项目存在 UI 设置 `ui.outreach.projects`（按域名）。外联页面只有一个实例，由 `App.tsx` 按当前标签传入 `site`，不在 `TabWorkspace` 里。
- 外联依赖 Kition SDK（`scripts/fetch-kition-sdk.sh` → `third_party/kition`，不提交），只有 macOS 版本：其他平台照样编译、注册服务，`AppService.Status` 说明不可用。打包时 `build/darwin/bundle-kition.sh` 把组件放进 `Contents/Resources/kition`；kit 可执行文件改动（签名）后必须重新 `go run ./cmd/pinkits`，否则应用拒绝启动 kit（`build/darwin/sign.sh` 已按「先签 kit → pin → 再签 app」做）。`@kition/embed` 不在公共 npm 上，用 `frontend/vendor/` 里的 SDK 副本。
- 两套样式靠 `frontend/vite.config.ts` 的 postcss 插件隔离：`src/outreach/styles` 的规则只作用于 `.odx` 内部，`src/theme.css` 的规则加 `:where(:not(.odx *))` 不进入外联。新增全局样式文件时要考虑这一点；外联的主题属性是 `<html data-odx-theme>`。
- 关闭主窗口 / ⌘Q 先发 `app:close-requested` 给页面（`main.go` 的 `requestClose`、`frontend/src/closeGuard.ts`），外联打开时由它决定（未保存的编辑、运行中的 Agent 终端）；页面 3 秒内不确认就直接退出。
