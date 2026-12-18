#!/bin/zsh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DIST="$ROOT/dist"
BUILD="$ROOT/.build"
APP="$DIST/AppRoute.app"

if [[ -x "$ROOT/.tools/go/bin/go" ]]; then
  GO="${GO:-$ROOT/.tools/go/bin/go}"
else
  GO="${GO:-go}"
fi

export GOPATH="${GOPATH:-$ROOT/.tools/gopath}"
export GOMODCACHE="${GOMODCACHE:-$ROOT/.tools/gomodcache}"
export GOCACHE="${GOCACHE:-$ROOT/.tools/gocache}"
export GOPROXY="${GOPROXY:-https://proxy.golang.org,direct}"
export CGO_ENABLED=1

MACHINE="$(uname -m)"
case "$MACHINE" in
  arm64) GOARCH_VALUE="arm64" ;;
  x86_64) GOARCH_VALUE="amd64" ;;
  *)
    echo "不支持的架构: $MACHINE" >&2
    exit 1
    ;;
esac

mkdir -p "$DIST" "$BUILD"

echo "==> 构建 approuted (darwin/$GOARCH_VALUE)"
GOOS=darwin GOARCH="$GOARCH_VALUE" "$GO" build -trimpath -ldflags="-s -w" -o "$DIST/approuted" "$ROOT/cmd/approuted"

echo "==> 构建 approute CLI (darwin/$GOARCH_VALUE)"
GOOS=darwin GOARCH="$GOARCH_VALUE" "$GO" build -trimpath -ldflags="-s -w" -o "$DIST/approute" "$ROOT/cmd/approute"

echo "==> 构建 SwiftUI AppRoute.app"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"

SDK_PATH="$(/usr/bin/xcrun --show-sdk-path)"
SWIFT_TARGET="${MACHINE}-apple-macos14.0"
SWIFT_SOURCES=("${(@f)$(find "$ROOT/macos/AppRoute" -name '*.swift' -print | sort)}")

/usr/bin/swiftc \
  -O \
  -whole-module-optimization \
  -swift-version 5 \
  -parse-as-library \
  -target "$SWIFT_TARGET" \
  -sdk "$SDK_PATH" \
  -framework AppKit \
  -framework SwiftUI \
  -framework UniformTypeIdentifiers \
  -o "$APP/Contents/MacOS/AppRoute" \
  "${SWIFT_SOURCES[@]}"

/usr/bin/ditto "$ROOT/macos/AppRoute/Info.plist" "$APP/Contents/Info.plist"
/usr/bin/ditto "$DIST/approute" "$APP/Contents/Resources/approute"
/usr/bin/ditto "$DIST/approuted" "$APP/Contents/Resources/approuted"
/bin/chmod +x "$APP/Contents/MacOS/AppRoute" "$APP/Contents/Resources/approute" "$APP/Contents/Resources/approuted"

ICONSET="$BUILD/AppIcon.iconset"
rm -rf "$ICONSET"
echo "==> 生成应用图标"
/usr/bin/swift "$ROOT/scripts/make_icon.swift" "$ICONSET"
/usr/bin/iconutil -c icns "$ICONSET" -o "$APP/Contents/Resources/AppRoute.icns"

echo "==> Ad-hoc 签名"
/usr/bin/xattr -cr "$APP"
/usr/bin/codesign --force --deep --sign - "$APP" >/dev/null
/usr/bin/codesign --force --sign - "$DIST/approute" >/dev/null
/usr/bin/codesign --force --sign - "$DIST/approuted" >/dev/null
/usr/bin/codesign --verify --deep --strict "$APP"

echo
echo "构建完成:"
echo "  $APP"
echo "  $DIST/approute"
echo "  $DIST/approuted"
