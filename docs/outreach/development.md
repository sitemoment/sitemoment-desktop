# Development

Notes for building, testing and releasing OutreachDex. For what the app does, see the [README](../README.md).

OutreachDex is a Go desktop app on [Wails v3](https://v3.wails.io/). Its contact table and document editor are Kition kits, taken from Kition's public SDK releases (see [architecture.md](architecture.md#kition-kits)).

## Building from source

Requires Go 1.26, Node 22, pnpm 10 and `wails3` v3.1.0 (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`). Nothing needs a sign-in: the Kition SDK releases are public. The app is built and tested on Apple Silicon Macs.

```sh
make install   # fetch the pinned Kition SDK into third_party/kition, install the page's dependencies
make           # run the desktop app in development mode (wails3 dev; Ctrl+C to stop)
make package   # build bin/OutreachDex.app, ad-hoc signed
make help      # list available targets
```

`scripts/fetch-kition-sdk.sh` downloads the [Kition SDK release](https://github.com/KitionAI/kition-sdk/releases) pinned at its top with curl and checks it with shasum: the release's `SHA256SUMS` against the SHA-256 pinned in the script, the release manifest and this Mac's bundle (kit packages, kit manifests, headless executables, MCP tool schemas) against `SHA256SUMS`, then every file of the bundle against the bundle's own `SHA256SUMS`. `scripts/fetch-kition-sdk.sh darwin-arm64 darwin-x64` also adds the Intel executables, for `scripts/bundle-kits.sh <dest> darwin-x64`. To move to a newer SDK, change the version and the pinned SHA-256 of its `SHA256SUMS`, and `@kition/embed` in `web/package.json` to the version the release manifest gives. `make package` copies only what the app runs on into `OutreachDex.app/Contents/Resources/kition` (`scripts/bundle-kits.sh`: manifests, kit packages, MCP tool schemas, the table and note headless executables) and signs it with `scripts/sign-macos.sh`.

The page's Wails bindings (`web/bindings`) are generated: `make bindings` writes them, and `wails3 dev` and `make package` do so themselves. Only builds tagged `production` or `server` embed the built page (`web/dist`); a plain `go build` embeds a placeholder page instead, so `go build ./...` and `make test` work before the page has been built.

To try a build without touching your own workspaces or settings, start it with `OUTREACHDEX_SANDBOX=<absolute path of a folder that doesn't exist yet>`: the app makes a new workspace there (template `OUTREACHDEX_SANDBOX_TEMPLATE`, default `expert-outreach`) and keeps its data, mail passwords included, beside it instead of in the login keychain. `OUTREACHDEX_SELFTEST=<such a folder>` does the same and runs the self-test (a host write to the open contacts editor, read back, then the person's undo), logging `selftest: PASS` or `FAIL`.

## Tests

```sh
make test       # go vet and go test -race
make test-kit   # go test -race -tags kit: the unit tests plus those that run the bundle's real kits
make test-web   # the browser suites in Chromium and WebKit
```

The `kit` tests cover the Kit Host Protocol client, the kit pool, the business layer, mail (go-imap's in-memory server and a local SMTP server), data sources (`scripts/gcsp-mock.mjs`), and the Agent end to end: the test binary stands in for Claude Code and calls the tools through the real `outreachdex mcp` and the app's bridge. `internal/khp/issues_test.go` checks each Kition issue found during the migration.

The browser suites (`web/tests/*.mjs`) build the app in Wails server mode (`go build -tags server`), run it in a sandbox and drive the page with Playwright. Only the native dialogs are intercepted; the Go backend, files, kits and both editors are real. The Agent suite runs a stand-in CLI (`web/tests/fixtures/terminal-agent.mjs`) that never calls a model. Mail tests never send externally. To try data sources by hand, run the mock backend with `node scripts/gcsp-mock.mjs`, then connect `http://127.0.0.1:8787` with token `dev-token` on the Sources page.

## Release builds

Releases are built on a Mac with the Developer ID certificate, not in CI: `make release` (`scripts/release-macos.sh`) checks that the tree is committed and pushed, builds and signs the app, notarizes and staples it, runs the packaged app's self-test in a new sandbox folder, makes the DMG and the zipped app for updates with `latest.json`, tags the source `vX.Y.Z` (from `CFBundleShortVersionString` in `build/darwin/Info.plist`), and uploads them as a draft release to the public repository [OutreachDex/outreachdex-release](https://github.com/OutreachDex/outreachdex-release) (the source repository is private). `NOTES=<file>` sets the release notes. Publishing the draft after a check ships the update. There is only an Apple Silicon build. The one-time setup (importing the certificate into the login keychain and storing a `notarytool` profile, `outreachdex` by default) is at the top of the script.

`scripts/sign-macos.sh` signs the kit executables with the Developer ID (hardened runtime, secure timestamp), pins them in `kits.lock.json`, signs the app, which seals the pins, then notarizes and staples it; `scripts/dmg-macos.sh` makes, signs, notarizes and staples the DMG. `make package` without `MACOS_SIGNING_IDENTITY` uses the same scripts ad hoc, without notarization (for testing only).

`.github/workflows/ci.yml` runs the three test targets, packages the app and runs its self-test, but only when started by hand from the Actions tab: the repository is private and macOS runners are billed. It needs no secrets: the Kition SDK releases are public.

Installed apps (0.2.2 and later) update themselves (`internal/update`): shortly after launch and every 6 hours they read `latest.json` of the latest published release in `outreachdex-release`, download a newer build, check its SHA-256, that it is signed with the OutreachDex Developer ID (team `X3FLP9863V`) and notarized by Apple, and put it in place of the app, which runs it from the next start. An app running from the disk image or another read-only place asks to be moved into Applications instead. 0.1.x and 0.2.0–0.2.1 can't update themselves to 0.2.2: install it once from the DMG.

## Technical documents

| Document | Contents |
|---|---|
| [gcsp.md](gcsp.md) | GCSP/1, the read-only data source protocol, with [JSON Schema](../spec/gcsp/v1/) and [Go](gcsp-examples/go/main.go) / [Node](../scripts/gcsp-mock.mjs) reference implementations. The name comes from the project's working name, GlobalContact, and stays |
| [architecture.md](architecture.md) | Packages, processes and how the kits are embedded |
| [data-model.md](data-model.md) | Workspace layout and tables |
| [agent-bridge.md](agent-bridge.md) | MCP tools available to the Agent |
| [kition-integration-findings.md](kition-integration-findings.md) | Kition integration issues found while moving to Go |
| [outreach-console](https://github.com/OutreachDex/outreach-console) | Source of outreachdex.com (Astro on Cloudflare) |
