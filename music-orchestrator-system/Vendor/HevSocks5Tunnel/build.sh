#!/bin/bash
# Builds HevSocks5Tunnel.xcframework (the tun2socks engine of MusicBridgeTunnel)
# from heiher/hev-socks5-tunnel, pinned to one release.
#
#   ./build.sh               clone the pinned release into a temp dir and build
#   ./build.sh <source dir>  build from an existing checkout of that release
#
# Output: HevSocks5Tunnel.xcframework next to this script (iOS device arm64,
# simulator arm64 + x86_64). Static library: linked into the extension, not
# embedded.
set -euo pipefail

TAG=2.20.0
COMMIT=75dbc1e9ace6c70d3d1b94df7c283efe1de7effc
MIN_IOS=16.0
REPO=https://github.com/heiher/hev-socks5-tunnel

HERE="$(cd "$(dirname "$0")" && pwd)"
OUT="$HERE/HevSocks5Tunnel.xcframework"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

if [ $# -ge 1 ]; then
  SRC="$(cd "$1" && pwd)"
else
  SRC="$WORK/src"
  git clone --quiet --branch "$TAG" --recursive "$REPO" "$SRC"
fi
HEAD="$(git -C "$SRC" rev-parse HEAD)"
if [ "$HEAD" != "$COMMIT" ]; then
  echo "error: $SRC is at $HEAD, expected $TAG ($COMMIT)" >&2
  exit 1
fi
git -C "$SRC" submodule update --init --recursive --quiet

# build <sdk> <arch>: one static library with the engine and its third parts.
build() {
  local sdk=$1 arch=$2 min
  case $sdk in
    iphoneos) min="-miphoneos-version-min=$MIN_IOS" ;;
    iphonesimulator) min="-mios-simulator-version-min=$MIN_IOS" ;;
  esac
  echo "== $sdk $arch"
  make -C "$SRC" clean >/dev/null
  make -C "$SRC" -j"$(sysctl -n hw.ncpu)" \
    PP="xcrun --sdk $sdk clang" CC="xcrun --sdk $sdk clang" \
    CFLAGS="-arch $arch $min" LFLAGS="-arch $arch $min" static >/dev/null
  mkdir -p "$WORK/$sdk-$arch"
  libtool -static -o "$WORK/$sdk-$arch/libhev-socks5-tunnel.a" \
    "$SRC/bin/libhev-socks5-tunnel.a" \
    "$SRC/third-part/lwip/bin/liblwip.a" \
    "$SRC/third-part/yaml/bin/libyaml.a" \
    "$SRC/third-part/hev-task-system/bin/libhev-task-system.a"
}

build iphoneos arm64
build iphonesimulator arm64
build iphonesimulator x86_64
make -C "$SRC" clean >/dev/null

mkdir -p "$WORK/iphonesimulator"
lipo -create \
  "$WORK/iphonesimulator-arm64/libhev-socks5-tunnel.a" \
  "$WORK/iphonesimulator-x86_64/libhev-socks5-tunnel.a" \
  -output "$WORK/iphonesimulator/libhev-socks5-tunnel.a"

mkdir -p "$WORK/include/HevSocks5Tunnel"
cp "$SRC/src/hev-main.h" "$SRC/module.modulemap" "$WORK/include/HevSocks5Tunnel/"

rm -rf "$OUT"
xcodebuild -create-xcframework \
  -library "$WORK/iphoneos-arm64/libhev-socks5-tunnel.a" -headers "$WORK/include" \
  -library "$WORK/iphonesimulator/libhev-socks5-tunnel.a" -headers "$WORK/include" \
  -output "$OUT" >/dev/null
cp "$SRC/LICENSE" "$HERE/LICENSE"
echo "$TAG $COMMIT" > "$HERE/VERSION"
echo "Built $OUT ($TAG)"
