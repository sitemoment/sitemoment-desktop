#!/bin/sh
# Puts the Kition SDK bundle the 外联 (outreach) module runs on into a SiteMoment.app: the
# manifests, the kit packages the editors are served from, the MCP tool schemas, and the headless
# kit executables of every platform scripts/fetch-kition-sdk.sh fetched (SiteMoment ships
# darwin-arm64 only). The executables are signed ad hoc and pinned (kits.lock.json,
# cmd/pinkits); build/darwin/sign.sh signs and pins them again with the release identity.
# Without third_party/kition the app is left without it (outreach then says it isn't available),
# unless REQUIRE_KITION=1.
#   build/darwin/bundle-kition.sh bin/SiteMoment.app
set -eu
root=$(cd "$(dirname "$0")/../.." && pwd)
src="$root/third_party/kition"
app=$1
dest="$app/Contents/Resources/kition"
if [ ! -f "$src/manifest.json" ]; then
  if [ "${REQUIRE_KITION:-}" = 1 ]; then
    echo "bundle-kition.sh: no Kition SDK in third_party/kition; run scripts/fetch-kition-sdk.sh darwin-arm64" >&2
    exit 1
  fi
  echo "bundle-kition.sh: no Kition SDK in third_party/kition; $app ships without 外联 (run scripts/fetch-kition-sdk.sh)"
  exit 0
fi
rm -rf "$dest"
mkdir -p "$dest/kits" "$dest/schemas"
cp "$src/manifest.json" "$src/LICENSE" "$dest/"
cp "$src/schemas/mcp-tools.schema.json" "$dest/schemas/"
for kit in table note; do
  cp "$src"/kits/kition-$kit-*.tgz "$dest/kits/"
  cp -R "$src/kits/$kit" "$dest/kits/$kit"
done
for dir in "$src"/bin/*/; do
  platform=$(basename "$dir")
  mkdir -p "$dest/bin/$platform"
  for kit in table note; do
    test -f "$dir/kition-$kit" || { echo "bundle-kition.sh: the SDK bundle has no kition-$kit for $platform" >&2; exit 1; }
    cp "$dir/kition-$kit" "$dest/bin/$platform/"
  done
done
if [ "$(uname)" = Darwin ]; then
  xattr -cr "$dest"
  for exe in "$dest"/bin/*/kition-*; do
    codesign --force --sign - "$exe"
  done
fi
(cd "$root" && go run ./cmd/pinkits "$dest")
