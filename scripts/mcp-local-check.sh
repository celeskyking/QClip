#!/usr/bin/env bash
# App 内嵌 MCP + 本地缓存的端到端自检。
#
# 不启动 App、不连接服务端：构造几条缓存记录，拉起 LocalMCPServer，
# 用真实的 HTTP 请求走一遍 initialize / tools / materialize / healthz。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

ARCH="$(uname -m)"
case "$ARCH" in
  arm64) TARGET="arm64-apple-macos13.0" ;;
  x86_64) TARGET="x86_64-apple-macos13.0" ;;
  *) echo "unsupported arch: $ARCH" >&2; exit 1 ;;
esac

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

MODULE_CACHE="$ROOT/.cache/swift-modules"
mkdir -p "$MODULE_CACHE" "$ROOT/.cache"

echo "==> compile local MCP check ($TARGET)"
swiftc -O \
  -module-cache-path "$MODULE_CACHE" \
  -swift-version 5 \
  -target "$TARGET" \
  -framework Network \
  -framework Security \
  -o "$TMP/mcpcheck" \
  macapp/Sources/LocalCache.swift \
  macapp/Sources/LocalMCPServer.swift \
  macapp/Sources/CtxClient.swift \
  macapp/Sources/ItemDisplay.swift \
  macapp/Sources/FileLog.swift \
  macapp/Sources/Keychain.swift \
  macapp/tests/LocalMCPCheck.swift

echo "==> verify"
"$TMP/mcpcheck"

echo "local MCP self-check passed"
