#!/usr/bin/env bash
# 构建一个可双击运行的 .app。
#
# 不依赖 Xcode：用 CommandLineTools 里的 swiftc 直接编译，
# 再手工组装 bundle（app 的结构就是几个目录 + 一个 plist）。
set -euo pipefail

cd "$(dirname "$0")"
ROOT="$(cd .. && pwd)"
APP="$ROOT/dist/QClip.app"
BIN="$APP/Contents/MacOS/ContextInbox"

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"

# 目标架构跟随本机：Apple Silicon 出 arm64，Intel 出 x86_64。
ARCH="$(uname -m)"
case "$ARCH" in
  arm64) TARGET="arm64-apple-macos13.0"; GOARCH="arm64" ;;
  x86_64) TARGET="x86_64-apple-macos13.0"; GOARCH="amd64" ;;
  *) echo "unsupported arch: $ARCH" >&2; exit 1 ;;
esac

# 把 Go 版 qclip 打进 App：给 CLI 用法保留；App 的 MCP 已改为进程内实现，
# 不再依赖这个二进制。用户不需要另外安装 CLI。
# CGO_ENABLED=0 让二进制保持静态，避免依赖构建机的 libc 版本。
echo "building qclip for darwin/$GOARCH"
(
  cd "$ROOT"
  CGO_ENABLED=0 GOOS=darwin GOARCH="$GOARCH" \
    go build -trimpath -ldflags="-s -w" -o "$APP/Contents/MacOS/qclip" ./cmd/qclip
)

echo "compiling for $TARGET"
# 模块缓存必须显式指定目录：默认落在 /var/folders 下，在受控环境里可能不可写。
MODULE_CACHE="$ROOT/.cache/swift-modules"
mkdir -p "$MODULE_CACHE"

swiftc \
  -O \
  -module-cache-path "$MODULE_CACHE" \
  -swift-version 5 \
  -target "$TARGET" \
  -framework Cocoa \
  -framework Carbon \
  -framework ApplicationServices \
  -framework UniformTypeIdentifiers \
  -framework ServiceManagement \
  -framework Security \
  -framework CoreImage \
  -framework AVKit \
  -framework AVFoundation \
  -o "$BIN" \
  Sources/*.swift

cp Resources/Info.plist "$APP/Contents/Info.plist"
cp Resources/AppIcon.icns "$APP/Contents/Resources/AppIcon.icns"
cp "$ROOT/THIRD_PARTY_NOTICES.md" "$APP/Contents/Resources/THIRD_PARTY_NOTICES.md"
printf 'APPL????' > "$APP/Contents/PkgInfo"

# 版本号的唯一来源是 internal/version/version.go；CFBundleVersion 必须每次发版递增，
# 自动更新靠它判断新旧。CTX_VERSION / BUILD_NUMBER 留出 CI 覆盖的口子。
VERSION="${CTX_VERSION:-$(sed -n 's/^var Version = "\(.*\)"/\1/p' "$ROOT/internal/version/version.go")}"
if [ -z "$VERSION" ]; then
  echo "cannot read version from internal/version/version.go" >&2
  exit 1
fi
BUILD="${BUILD_NUMBER:-$(date +%Y%m%d%H%M%S)}"
plutil -replace CFBundleShortVersionString -string "$VERSION" "$APP/Contents/Info.plist"
plutil -replace CFBundleVersion -string "$BUILD" "$APP/Contents/Info.plist"

# 更新源与公钥：没有配置就留空，App 会自动隐藏"检查更新"入口。
if [ -n "${CTX_UPDATE_FEED:-}" ]; then
  plutil -replace CtxUpdateFeedURL -string "$CTX_UPDATE_FEED" "$APP/Contents/Info.plist"
fi
if [ -n "${CTX_UPDATE_PUBKEY:-}" ]; then
  plutil -replace CtxUpdatePublicKey -string "$CTX_UPDATE_PUBKEY" "$APP/Contents/Info.plist"
fi

# 签名身份：默认 ad-hoc（本地自用）；分发时设 CTX_CODESIGN_IDENTITY 为
# "Developer ID Application: 你的名字 (TEAMID)"，并开启 hardened runtime。
IDENTITY="${CTX_CODESIGN_IDENTITY:--}"
if [ "$IDENTITY" = "-" ]; then
  SIGN_ARGS=(--force --sign - --timestamp=none)
else
  SIGN_ARGS=(--force --sign "$IDENTITY" --options runtime --timestamp)
fi

# 内嵌二进制必须单独签名；只对 .app 做 codesign 不会自动覆盖嵌套的 qclip。
# ad-hoc 失败可以忽略（本地自用），Developer ID 失败必须让构建失败——
# 静默产出未签名/签名不全的包，用户装上去只会看到"已损坏"。
if [ "$IDENTITY" = "-" ]; then
  codesign "${SIGN_ARGS[@]}" "$APP/Contents/MacOS/qclip" >/dev/null 2>&1 || true
  codesign "${SIGN_ARGS[@]}" "$APP" >/dev/null 2>&1 || true
else
  codesign "${SIGN_ARGS[@]}" "$APP/Contents/MacOS/qclip"
  codesign "${SIGN_ARGS[@]}" "$APP"
fi

# 让 LaunchServices 重新读取这个 bundle。
# 不做这一步的话，直接跑二进制或首次构建后，Dock / 强制退出列表里
# 会一直显示通用图标（图标资源在，但系统没把它和 App 关联起来）。
LSREGISTER="/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
if [ -x "$LSREGISTER" ]; then
  "$LSREGISTER" -f "$APP" >/dev/null 2>&1 || true
fi

echo "built: $APP (version $VERSION, build $BUILD)"
echo
echo "安装：拖进 /Applications，然后第一次运行时授予「辅助功能」权限"
echo "内置 qclip：$APP/Contents/MacOS/qclip（CLI 用；App 内嵌 MCP 监听 127.0.0.1:8788）"
echo "（系统设置 → 隐私与安全性 → 辅助功能），否则只能复制、不能自动 ⌘V。"
