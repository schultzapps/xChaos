#!/usr/bin/env bash
# Builds xChaos release files into dist/.
#
#   scripts/build.sh            # version taken from internal/proto (AppVersion)
#
# Environment:
#   GO         Go toolchain for current builds (default: go)
#   GO_LEGACY  a Go 1.20.x toolchain for the Windows 7/8 builds
#              (e.g. ~/go/bin/go1.20.14). Skipped when unset.
#
# The Mac app bundle is only made when building on a Mac (it needs codesign,
# ditto and a C compiler for the menu-bar icon).
#
# Icons: scripts/icons/ and rsrc_windows_*.syso are made by
#   go run ./scripts/mkicons
set -euo pipefail
cd "$(dirname "$0")/.."

GO="${GO:-go}"
OUT=dist
VERSION="$(grep -o 'AppVersion = "[^"]*"' internal/proto/messages.go | cut -d'"' -f2)"
FLAGS=(-trimpath -ldflags "-s -w")
WINFLAGS=(-trimpath -ldflags "-s -w -H=windowsgui")
export CGO_ENABLED=0

rm -rf "$OUT"
mkdir -p "$OUT"
echo "Building xChaos $VERSION"

# --- Windows 10/11 ---
GOOS=windows GOARCH=amd64 "$GO" build "${WINFLAGS[@]}" -o "$OUT/xChaos-windows-x64.exe" .
GOOS=windows GOARCH=arm64 "$GO" build "${WINFLAGS[@]}" -o "$OUT/xChaos-windows-arm64.exe" .

# --- Windows 7/8/8.1 (Go 1.20 is the last toolchain that supports them) ---
if [ -n "${GO_LEGACY:-}" ]; then
  GOOS=windows GOARCH=amd64 "$GO_LEGACY" build "${WINFLAGS[@]}" -o "$OUT/xChaos-windows7-x64.exe" .
  GOOS=windows GOARCH=386 "$GO_LEGACY" build "${WINFLAGS[@]}" -o "$OUT/xChaos-windows7-x86.exe" .
else
  echo "GO_LEGACY not set: skipping the Windows 7/8 builds"
fi

# --- Standalone server for a Linux VPS / Raspberry Pi ---
GOOS=linux GOARCH=amd64 "$GO" build "${FLAGS[@]}" -o "$OUT/xchaos-server-linux-x64" .
GOOS=linux GOARCH=arm64 "$GO" build "${FLAGS[@]}" -o "$OUT/xchaos-server-linux-arm64" .

# --- macOS (Apple Silicon) app bundle ---
if [ "$(uname)" = "Darwin" ]; then
  APP="$OUT/xChaos.app"
  mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
  # cgo is needed for the menu-bar icon (it talks to AppKit).
  CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=12.0 GOOS=darwin GOARCH=arm64 \
    "$GO" build "${FLAGS[@]}" -o "$APP/Contents/MacOS/xchaos" .
  cp scripts/icons/app.icns "$APP/Contents/Resources/AppIcon.icns"
  cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>xChaos</string>
  <key>CFBundleDisplayName</key><string>xChaos</string>
  <key>CFBundleIdentifier</key><string>app.xchaos.client</string>
  <key>CFBundleExecutable</key><string>xchaos</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$VERSION</string>
  <key>CFBundleVersion</key><string>$VERSION</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>LSArchitecturePriority</key><array><string>arm64</string></array>
  <key>NSHighResolutionCapable</key><true/>
  <!-- No Dock icon: xChaos lives in the menu bar and its window is the browser console. -->
  <key>LSUIElement</key><true/>
  <!-- Never App Nap: a napping app forwards game traffic in clumps (players stutter). -->
  <key>NSAppSleepDisabled</key><true/>
  <key>NSLocalNetworkUsageDescription</key>
  <string>xChaos connects your Xbox to your friends' consoles, and talks to your router to open the hosting port.</string>
</dict>
</plist>
PLIST
  xattr -cr "$APP"                   # no stray metadata in the bundle
  codesign --force --sign - "$APP"   # ad-hoc signature (no Apple developer account)
  ditto -c -k --keepParent --norsrc --noextattr --noacl "$APP" "$OUT/xChaos-mac-arm64.zip"
  rm -rf "$APP"
fi

# --- checksums ---
(
  cd "$OUT"
  if command -v sha256sum >/dev/null; then sha256sum -- * > SHA256SUMS; else shasum -a 256 -- * > SHA256SUMS; fi
)
ls -l "$OUT"
