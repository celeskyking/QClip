#!/usr/bin/env bash
# 打一个首次安装用的 DMG：挂载后把 QClip 拖进 Applications。
#
# 自动更新走的是 scripts/release.sh 产出的 zip；DMG 只负责"第一次怎么装"。
# 默认会重新构建，保证版本号、更新源和公钥与当前源码一致。
# 想复用已经构建/签名好的 dist/QClip.app（例如手动公证过的版本），用 SKIP_BUILD=1。
#
# 用法：
#   ./scripts/make-dmg.sh
#   SKIP_BUILD=1 ./scripts/make-dmg.sh
#   CTX_CODESIGN_IDENTITY="Developer ID Application: Name (TEAMID)" \
#   CTX_NOTARY_PROFILE=qclip-notary ./scripts/make-dmg.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

VERSION="${CTX_VERSION:-$(sed -n 's/^var Version = "\(.*\)"/\1/p' internal/version/version.go)}"
if [ -z "$VERSION" ]; then
  echo "cannot read version from internal/version/version.go" >&2
  exit 1
fi

ARCH="$(uname -m)"
case "$ARCH" in
  arm64 | x86_64) ;;
  *) echo "unsupported arch: $ARCH" >&2; exit 1 ;;
esac

OUT="$ROOT/dist"
APP="$OUT/QClip.app"
DMG="$OUT/QClip-$VERSION-$ARCH.dmg"

# 公钥：优先环境变量，其次 keys/ 下的默认文件。有公钥时顺手把 feed 也指到
# 官方 release，这样 DMG 装出来的 App 一开始就能自动更新。
PUB_FILE="${CTX_UPDATE_PUBKEY_FILE:-keys/update-ed25519.pub}"
PUBKEY="${CTX_UPDATE_PUBKEY:-}"
if [ -z "$PUBKEY" ] && [ -f "$PUB_FILE" ]; then
  PUBKEY="$(tr -d '[:space:]' < "$PUB_FILE")"
fi
REPO="${CTX_UPDATE_REPO:-celeskyking/QClip}"
FEED="${CTX_UPDATE_FEED:-}"
if [ -z "$FEED" ] && [ -n "$PUBKEY" ]; then
  FEED="https://github.com/$REPO/releases/latest/download/latest.json"
fi

if [ "${SKIP_BUILD:-0}" != "1" ]; then
  echo "==> build QClip $VERSION ($ARCH)"
  export CTX_VERSION="$VERSION"
  if [ -n "$PUBKEY" ]; then export CTX_UPDATE_PUBKEY="$PUBKEY"; fi
  if [ -n "$FEED" ]; then export CTX_UPDATE_FEED="$FEED"; fi
  ./macapp/build.sh
else
  echo "==> reuse existing $APP (SKIP_BUILD=1)"
fi
if [ ! -d "$APP" ]; then
  echo "missing $APP; run without SKIP_BUILD=1 first" >&2
  exit 1
fi
APP_VERSION="$(/usr/libexec/PlistBuddy -c "Print :CFBundleShortVersionString" "$APP/Contents/Info.plist" 2>/dev/null || echo unknown)"
if [ "$APP_VERSION" != "$VERSION" ]; then
  echo "dist/QClip.app is $APP_VERSION but VERSION=$VERSION" >&2
  echo "rebuild without SKIP_BUILD=1, or set CTX_VERSION=$APP_VERSION" >&2
  exit 1
fi

STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT

# ditto 保留代码签名、扩展属性和符号链接；cp -R 会破坏签名。
ditto "$APP" "$STAGE/QClip.app"
ln -s /Applications "$STAGE/Applications"

rm -f "$DMG"
echo "==> create $DMG"
hdiutil create -volname "QClip" -srcfolder "$STAGE" -ov -format UDZO "$DMG" >/dev/null
hdiutil verify "$DMG" >/dev/null

IDENTITY="${CTX_CODESIGN_IDENTITY:--}"
if [ "$IDENTITY" != "-" ] && [ -n "$IDENTITY" ]; then
  echo "==> sign dmg"
  codesign --force --sign "$IDENTITY" --timestamp "$DMG"
fi

if [ -n "${CTX_NOTARY_PROFILE:-}" ]; then
  if [ "$IDENTITY" = "-" ]; then
    echo "CTX_NOTARY_PROFILE is set but CTX_CODESIGN_IDENTITY is not;" >&2
    echo "notarization needs a Developer ID signature." >&2
    exit 1
  fi
  echo "==> notarize dmg (profile: $CTX_NOTARY_PROFILE)"
  xcrun notarytool submit "$DMG" --keychain-profile "$CTX_NOTARY_PROFILE" --wait
  xcrun stapler staple "$DMG"
  spctl -a -vvv -t open --context context:primary-signature "$DMG"
fi

if [ "$IDENTITY" = "-" ]; then
  echo
  echo "注意：这是 ad-hoc 签名的 DMG，只适合自己用。发给别人需要 Developer ID + 公证，"
  echo "否则对方打开会看到「无法验证开发者」或「已损坏」。"
fi

echo
echo "built: $DMG"
echo "安装：双击 → 把 QClip 拖进 Applications → 第一次打开时授予辅助功能权限"
