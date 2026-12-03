#!/bin/sh
# Downloads the pinned Kition SDK release (KitionAI/kition-sdk, public, no sign-in) into
# third_party/kition and verifies it with curl and shasum only: the release's SHA256SUMS against
# the SHA-256 pinned here, the release manifest and each platform's bundle against SHA256SUMS,
# then every file of each bundle against the bundle's own SHA256SUMS.
#   scripts/fetch-kition-sdk.sh [platform ...]   darwin-arm64 or darwin-x64; default: this Mac's
# The first platform's bundle becomes third_party/kition; each other one adds its bin/<platform>
# (for scripts/bundle-kits.sh <dest> <platform>).
set -eu
# To move to a newer SDK: its version and the SHA-256 of its release's SHA256SUMS, then
# frontend/vendor/kition-embed-<version>.tgz to that release's npm/ copy (frontend/vendor/README.md).
version=0.2.0
sums_sha256=51f0cba3207589b68a7b832be25e327b76332b6d59bb42c1434c79dae6c0ca91

root=$(cd "$(dirname "$0")/.." && pwd)
base=https://github.com/KitionAI/kition-sdk/releases/download/sdk-v$version
case $(uname -m) in arm64 | aarch64) arch=arm64 ;; *) arch=x64 ;; esac
[ $# -gt 0 ] || set -- "darwin-$arch"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# download <asset>: into $tmp, resuming a broken or stalled transfer (curl's --retry starts over).
download() {
  tries=0
  until curl -fsSL --speed-limit 1000 --speed-time 60 -C - -o "$tmp/$1" "$base/$1"; do
    tries=$((tries + 1))
    [ "$tries" -lt 20 ] || return 1
    sleep 2
  done
}
# fetch <asset>: downloads a release asset and checks it against the release's SHA256SUMS.
fetch() {
  download "$1"
  (cd "$tmp" && grep "^[0-9a-f]\{64\}  $1\$" SHA256SUMS | shasum -a 256 -c - >/dev/null)
}
download SHA256SUMS
echo "$sums_sha256  $tmp/SHA256SUMS" | shasum -a 256 -c - >/dev/null
fetch "kition-sdk-$version.json"
for platform; do
  fetch "kition-sdk-$version-$platform.tar.gz"
  tar -xzf "$tmp/kition-sdk-$version-$platform.tar.gz" -C "$tmp"
  (cd "$tmp/kition-sdk-$version-$platform" && shasum -a 256 -c SHA256SUMS >/dev/null)
done

# Assemble: the first bundle, the release manifest beside it and the other platforms'
# executables; SHA256SUMS keeps covering every file.
out=$tmp/kition-sdk-$version-$1
cp "$tmp/kition-sdk-$version.json" "$out/"
(cd "$out" && shasum -a 256 "kition-sdk-$version.json" >>SHA256SUMS)
shift
for platform; do
  cp -R "$tmp/kition-sdk-$version-$platform/bin/$platform" "$out/bin/"
  grep "  bin/$platform/" "$tmp/kition-sdk-$version-$platform/SHA256SUMS" >>"$out/SHA256SUMS"
done
rm -rf "$root/third_party/kition"
mkdir -p "$root/third_party"
mv "$out" "$root/third_party/kition"
echo "Kition SDK $version ($(ls "$root/third_party/kition/bin" | tr '\n' ' ' | sed 's/ $//')) in third_party/kition"
