# Vendored packages

- `kition-embed-0.2.0.tgz`: `@kition/embed` 0.2.0 (Apache-2.0, `kition-LICENSE`), the kit-editor
  embed the 外联 (outreach) page uses. It isn't on the public npm registry; this is the copy in the
  Kition SDK 0.2.0 release (`npm/kition-embed-0.2.0.tgz`, SHA-256
  `ae25cc96e936eafd2789abf9dad77bc99a3dff2e72b21f8418c1f170a7fe458e`, listed in the release's
  SHA256SUMS). When `scripts/fetch-kition-sdk.sh` moves to a newer SDK, replace it with that
  release's copy and update `package.json`.
