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
  arm64) TARGET="arm64-apple-macos13.0" ;;
  x86_64) TARGET="x86_64-apple-macos13.0" ;;
  *) echo "unsupported arch: $ARCH" >&2; exit 1 ;;
esac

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
  -o "$BIN" \
  Sources/*.swift

cp Resources/Info.plist "$APP/Contents/Info.plist"
cp Resources/AppIcon.icns "$APP/Contents/Resources/AppIcon.icns"
printf 'APPL????' > "$APP/Contents/PkgInfo"

# Ad-hoc 签名：本地自用够了；要分发给别人得用开发者证书，否则 Gatekeeper 会拦。
codesign --force --sign - --timestamp=none "$APP" >/dev/null 2>&1 || true

# 让 LaunchServices 重新读取这个 bundle。
# 不做这一步的话，直接跑二进制或首次构建后，Dock / 强制退出列表里
# 会一直显示通用图标（图标资源在，但系统没把它和 App 关联起来）。
LSREGISTER="/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
if [ -x "$LSREGISTER" ]; then
  "$LSREGISTER" -f "$APP" >/dev/null 2>&1 || true
fi

echo "built: $APP"
echo
echo "安装：拖进 /Applications，然后第一次运行时授予「辅助功能」权限"
echo "（系统设置 → 隐私与安全性 → 辅助功能），否则只能复制、不能自动 ⌘V。"
