# Architecture

## Goals and boundaries

OutreachDex does **one-to-one, high-quality outreach**, not mass mailing:

- Each contact has several channels (email, X, Instagram, homepage, WeChat, WhatsApp, TikTok, Facebook / Messenger, LinkedIn…), and the history of every channel is gathered on that person's timeline.
- Mail is synced automatically. Channels without a usable API, such as X or Instagram, are handled by **recording** content (a link or text); the Agent can add more from public web pages.
- People and events from your own backends arrive through the read-only [GCSP/1](gcsp.md) data source protocol.
- Analysis and drafting are done by the user's own Claude Code or Codex in the Agent terminal, through the OutreachDex MCP tools. They update the person's dossier, summary and Agent memory, and save drafts for review.
- **Sending is always confirmed by a person.** The Agent can only write drafts; it has no sending tool.

Out of scope: mass-mail sequences, mailbox warm-up, automated scraping of X or Instagram, tracking pixels.

## Processes

```
┌──────────────────────── Desktop process (Go, Wails v3) ─────────────────────────┐
│  main.go          Wails app, window, CSP; the `outreachdex` CLI (cli.go)        │
│  services/        bindings the page calls: AppService.Call, files, documents    │
│  internal/app     App: open workspaces, the page's actions, the mail and source │
│                   scheduler, Agent terminals (PTY) and the MCP bridge           │
│  internal/service business layer: contacts, timeline, drafts, mail, lists,      │
│                   sources, memory, merge, imports; the Agent's tools            │
│  internal/kitpool one long-lived headless kit per workspace and kind            │
│  internal/khp     Kit Host Protocol v2 client and the host's files.* service    │
│  internal/kitserve the kit packages on a local origin of their own (CSP)        │
│  internal/mail    IMAP sync, parsing, SMTP, proxies                             │
│  internal/gcsp    GCSP/1 client and conformance checker                         │
│  internal/secrets passwords and tokens in the login keychain                    │
│  internal/store   the app's own SQLite (connections, sync state, terminals, …)  │
│  internal/core    workspace, configuration, templates, channels, atomic writes  │
└─────────────────────────────────────────────────────────────────────────────────┘
        │ Kit Host Protocol v2 (local socket)          │ PTY (creack/pty)
        ▼                                              ▼
  kition-table / kition-note (headless)          codex / claude (the user's interactive CLI)
                                                       │ MCP (stdio)
                                                       ▼
                                                 outreachdex mcp --workspace <dir>
                                                       │ 127.0.0.1, per-terminal token
                                                       ▼
                                                 desktop process (the owner of the workspace)
                                                 executes the tool

┌──────────────── WebView (WKWebView): React + Vite ──────────────┐
│  Native UI: Today, People, person page, Lists, Mail, Sources,   │
│  Settings, help center, the right-hand Agent pane (xterm.js)    │
│  iframe kit.table: the contacts workbook (@kition/embed)        │
│  iframe kit.note:  dossier / draft / document Markdown          │
└─────────────────────────────────────────────────────────────────┘
```

- **The page and the Go host.** The page calls Go through Wails bindings (`services.AppService.Call(root, action, args)` for the business actions) and gets events back (`workspace-changed`, `document-request`, `agent-activity`, …). The same binary runs in Wails server mode (`go build -tags server`) for the browser tests.
- **Agent terminals.** `internal/app` runs the local Codex / Claude interactive CLI in a PTY; xterm.js in the WebView shows input and output. The CLI starts `outreachdex mcp`, which forwards every request to the desktop process that owns the workspace; there is no separate business or document client. Output is stored in local SQLite as ordered byte chunks, and hiding the pane does not affect the process. See [Agent bridge](agent-bridge.md).
- **One document, one owner.** The contacts workbook and the Markdown documents are used through two surfaces:

  | Surface | Used by | How it is connected |
  |---|---|---|
  | Headless `kition-table` / `kition-note` | Host features (mail sync, timeline, import, merge, dossiers, drafts) and the Agent's tools | `internal/kitpool` starts one kit per workspace and kind on first use, keeps it running, and stops it after 10 idle minutes; `internal/khp` speaks the Kit Host Protocol v2 to it and serves its `files.*` requests with version checks |
  | iframe `kit.table` / `kit.note` editors | People | Mounted with `@kition/embed`; the page answers the editor's storage requests through `FileService`, with the same content version as the headless kits |

  Routing (`internal/service/docs.go`): while a document is open in an editor, host and Agent writes are sent to that editor (a `document-request` event the page runs with `editor.commands.run` and answers through `DocumentService`), so the person sees them at once and there is only one copy of the document; otherwise they go to the headless kit, which saves the file atomically. Requests and results are the kits' own commands; the host doesn't wrap them in another API.
- Host writes carry the origin `system` with the feature as `originLabel` (such as `emailsync`, or `agent` for the Agent's business tools) and never enter the person's undo history. The Agent's kit tools (`table_run`, `note_run`) write with the origin `agent`.
- **No model calls in this app.** Analysis and drafting run in the user's own interactive CLI (their own Claude or Codex account). The app bundles neither assistant. The table editor's own "generate" for AI fields isn't available yet: the page can't answer `host/generate` through `@kition/embed` ([kition-sdk#9](https://github.com/KitionAI/kition-sdk/issues/9)); the Agent fills `AI summary` instead.

## Kition kits

Everything from Kition comes from its public, Apache-2.0 SDK releases (`KitionAI/kition-sdk`), downloaded into `third_party/kition` and verified by `scripts/fetch-kition-sdk.sh` from one SHA-256 pinned in the script (the release's `SHA256SUMS`): the kit packages the editors are served from (`kits/*.tgz`, unpacked by `internal/kitserve`), the kit manifests (`kits/<kit>/kit.json`), the headless executables (`bin/<platform>/kition-<kit>`), `kition-kits-mcp`, and the MCP tool schemas (`schemas/mcp-tools.schema.json`). `@kition/embed` is the npm package, pinned in `web/package.json` and its lockfile, at the version the SDK release lists.

Following the host contract (H11), the app runs only the kit executables it was released with: a packaged app pins each one's SHA-256 in `kits.lock.json` after signing it (a development checkout uses the bundle's `SHA256SUMS`), refuses an executable that doesn't match, and refuses a kit whose `kit.initialize` answers another version than its package manifest.

## Repository layout

```
OutreachDex/
├─ main.go, cli.go            the Wails app and the `outreachdex` CLI (`mcp`, `source check`)
├─ services/                  Wails bindings for the page
├─ internal/
│  ├─ app/                    open workspaces, actions, scheduler, terminals, MCP bridge
│  ├─ service/                business layer and the Agent's tools
│  ├─ kitpool/                long-lived headless kits, executable pins
│  ├─ khp/                    Kit Host Protocol v2 client and files host
│  ├─ kitserve/               serves the kit packages to the editors
│  ├─ mail/                   IMAP, parsing, SMTP, proxies (mailtest: local fixtures)
│  ├─ gcsp/                   GCSP/1 client and checker (gcsptest: mock)
│  ├─ secrets/                keychain, file (sandbox) and memory (tests) stores
│  ├─ store/                  SQLite and its schema
│  └─ core/                   workspace, configuration, templates, channels, lists
├─ web/                       React + Vite, hand-written CSS (src/styles)
│  ├─ src/
│  │  ├─ app/                 shell, sidebar, i18n, the Wails client (native.ts)
│  │  ├─ pages/               Today, People, person page, Lists, Mail, Sources, Settings, Help
│  │  ├─ components/          Agent pane, draft review, dialogs, command palette
│  │  ├─ kits/                mounts kit.table / kit.note (@kition/embed)
│  │  └─ locales/             UI translations
│  └─ tests/                  browser suites against the app in server mode
├─ build/                     Wails build files, Info.plist, icons, Taskfiles
├─ spec/gcsp/v1/              GCSP/1 JSON Schemas
├─ scripts/                   SDK fetch, packaging and signing, GCSP mock backend, checks
├─ third_party/kition/        the Kition SDK bundle (fetched, not committed)
└─ docs/                      protocol, architecture, data model, help center
```

## External dependencies

| Dependency | Purpose | How it is obtained |
|---|---|---|
| Kition SDK bundle | Table and note kits: headless executables, editor packages, manifests and schemas | Assembled from Kition's public repositories by `scripts/fetch-kition-sdk.sh` (packages checksum-verified, executables built from pinned commits); copied into the app's resources when packaging |
| `@kition/embed` | Mounts the kit editors in the page | npm, pinned in `web/package.json` |
| Claude Code / Codex CLI | Interactive Agent terminals | Installed and signed in by the user; not bundled. The app shows the install command when one is missing |

## Main Go dependencies

`wails/v3`, `modernc.org/sqlite`, `emersion/go-imap/v2`, `emersion/go-message`, `golang.org/x/net` (HTML, proxies), `html-to-markdown/v2`, `creack/pty`, `zalando/go-keyring`, `pelletier/go-toml/v2`, `google/uuid`.

## Security

- Mail passwords, SMTP passwords and source tokens are kept in the macOS login keychain (service `OutreachDex`), never in the app database or the workspace. A sandbox run keeps them in its own data folder.
- The workspace only contains material that may be shown to the Agent. The Agent's working directory is the workspace; it gets no access to the app data folder.
- Permission prompts of the Agent CLI are shown in its terminal and confirmed by the user; the app never confirms on the user's behalf.
- Approval and sending are page actions only; MCP has no route to them.
- The kit packages are served from their own local origin with a Content Security Policy, and the page's own policy only frames that origin.

## Component boundary

The kits are consumed as independent products, through their published interfaces only: the Kit Host Protocol, `@kition/embed`, the manifests and schemas. Their internal structure and implementation do not enter business code, and the Go and web code have no path or link dependencies on Kition sources (only `scripts/fetch-kition-sdk.sh` builds the executables from them). Problems found in a kit or the SDK are reported in the Kition repositories (`kition-sdk`, `kition-table`, `kition-note`) and fixed there; OutreachDex moves to the release with the fix (see [kition-integration-findings.md](kition-integration-findings.md)) rather than copying internals or working around them here.
