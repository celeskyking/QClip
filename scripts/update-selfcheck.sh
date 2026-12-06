#!/usr/bin/env bash
# 交叉验证更新签名：Go 端 qclip-release 签，Swift 端 UpdateCore 验。
#
# 不需要构建 App，也不需要真的发布：在临时目录里造一个假安装包，
# 生成 latest.json 后编译 UpdateCoreCheck 跑一遍，改动字节必须被拒绝。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

ARCH="$(uname -m)"
case "$ARCH" in
  arm64) TARGET="arm64-apple-macos13.0" ;;
  x86_64) TARGET="x86_64-apple-macos13.0" ;;
  *) echo "unsupported arch: $ARCH" >&2; exit 1 ;;
esac

echo "==> keygen"
go run ./cmd/qclip-release keygen -out "$TMP/keys" >/dev/null

echo "==> fixture"
printf 'QClip update payload %s\n' "$(date -u +%FT%TZ)" > "$TMP/QClip.zip"
go run ./cmd/qclip-release manifest \
  -key "$TMP/keys/update-ed25519.key" \
  -version 9.9.9 -build 999999999 \
  -arch "$ARCH" \
  -zip "$TMP/QClip.zip" \
  -url "https://example.com/QClip-9.9.9.zip" \
  -notes "self-check fixture" \
  -out "$TMP/latest.json" >/dev/null

echo "==> compile UpdateCoreCheck ($TARGET)"
MODULE_CACHE="$ROOT/.cache/swift-modules"
mkdir -p "$MODULE_CACHE"
swiftc -O \
  -module-cache-path "$MODULE_CACHE" \
  -swift-version 5 \
  -target "$TARGET" \
  -o "$TMP/UpdateCoreCheck" \
  macapp/Sources/UpdateCore.swift \
  macapp/tests/UpdateCoreCheck.swift

echo "==> verify"
"$TMP/UpdateCoreCheck" "$TMP/latest.json" "$(tr -d '[:space:]' < "$TMP/keys/update-ed25519.pub")" "$TMP/QClip.zip" "$ARCH"

echo "update self-check passed"
