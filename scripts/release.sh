#!/usr/bin/env bash
# 发一个版本：App（DMG + 自动更新 zip + 签名清单）和服务端（Linux 二进制 + 校验和）
# 用同一个 VERSION 一起构建、一起上传。
#
# 产物（dist/releases/）：
#   QClip-<version>-<arch>.dmg               首次安装用的安装包
#   QClip-<version>-<arch>.zip               自动更新下载的载荷
#   latest.json                              Ed25519 签名的更新清单
#   qclip-<version>-linux-amd64.tar.gz       服务端（x86_64）
#   qclip-<version>-linux-arm64.tar.gz       服务端（arm64）
#   SHA256SUMS                               以上文件的校验和
#
# 用法：
#   ./scripts/release.sh --publish local --base-url https://qclip.example.com/releases
#   ./scripts/release.sh --publish github
#   ./scripts/release.sh --publish s3://my-bucket/qclip/releases --base-url https://cdn.example.com/qclip/releases
#
# 前置条件：先跑 `make keys` 生成 keys/update-ed25519.{key,pub}。
# 私钥只留在发布机器 / CI secret 里，永远不要提交。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

VERSION="${VERSION:-$(sed -n 's/^var Version = "\(.*\)"/\1/p' internal/version/version.go)}"
BUILD="${BUILD_NUMBER:-$(date +%Y%m%d%H%M%S)}"
PUBLISH="local"
BASE_URL="${CTX_UPDATE_BASE_URL:-}"
FEED_URL="${CTX_UPDATE_FEED:-}"
NOTES=""
NOTES_FILE=""
MERGE=""
PRERELEASE="${CTX_PRERELEASE:-}"
REPO="${CTX_UPDATE_REPO:-celeskyking/QClip}"
KEY_FILE="${CTX_UPDATE_KEY_FILE:-keys/update-ed25519.key}"
PUB_FILE="${CTX_UPDATE_PUBKEY_FILE:-keys/update-ed25519.pub}"

usage() {
  cat <<'EOF'
usage: scripts/release.sh [options]

  --publish local|github|s3://bucket/prefix   where the artifacts go
  --base-url URL        public HTTPS base URL that serves the artifacts
  --feed URL            override the feed URL baked into the app
  --version V           override version (default: internal/version/version.go)
  --build N             override CFBundleVersion (default: timestamp)
  --notes TEXT          release notes
  --notes-file FILE     read release notes from a file
  --merge FILE          inherit the other architecture from an existing latest.json
  --prerelease          mark the GitHub release as a prerelease (not "latest")
  --no-prerelease       force a stable release (overrides version-suffix detection)
  --repo OWNER/REPO     GitHub repository (default: celeskyking/QClip)
  -h, --help

env:
  CTX_UPDATE_KEY_FILE, CTX_UPDATE_PUBKEY_FILE   signing key pair
  CTX_CODESIGN_IDENTITY   Developer ID identity for distribution builds
  CTX_NOTARY_PROFILE      notarytool keychain profile (enables notarization)
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION="$2"; shift 2 ;;
    --build) BUILD="$2"; shift 2 ;;
    --publish) PUBLISH="$2"; shift 2 ;;
    --base-url) BASE_URL="$2"; shift 2 ;;
    --feed) FEED_URL="$2"; shift 2 ;;
    --notes) NOTES="$2"; shift 2 ;;
    --notes-file) NOTES_FILE="$2"; shift 2 ;;
    --merge) MERGE="$2"; shift 2 ;;
    --prerelease) PRERELEASE=1; shift ;;
    --no-prerelease) PRERELEASE=0; shift ;;
    --repo) REPO="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown argument: $1 (try --help)" >&2; exit 2 ;;
  esac
done

if [ ! -f "$KEY_FILE" ] || [ ! -f "$PUB_FILE" ]; then
  echo "missing update signing key: $KEY_FILE / $PUB_FILE" >&2
  echo "run 'make keys' first; keep keys/ out of git" >&2
  exit 1
fi
if [ -z "$VERSION" ]; then
  echo "cannot read version from internal/version/version.go" >&2
  exit 1
fi
if [ -z "$PRERELEASE" ]; then
  case "$VERSION" in
    *-*) PRERELEASE=1 ;;
    *) PRERELEASE=0 ;;
  esac
fi

ARCH="$(uname -m)"
case "$ARCH" in
  arm64) ;;
  x86_64) ;;
  *) echo "unsupported arch: $ARCH" >&2; exit 1 ;;
esac

case "$PUBLISH" in
  local)
    if [ -z "$BASE_URL" ]; then
      echo "--publish local needs --base-url (where dist/releases will be served)" >&2
      echo "example: --base-url https://qclip.example.com/releases" >&2
      exit 1
    fi
    FEED_URL="${FEED_URL:-${BASE_URL%/}/latest.json}"
    ;;
  github)
    command -v gh >/dev/null 2>&1 || { echo "--publish github needs the gh CLI" >&2; exit 1; }
    BASE_URL="${BASE_URL:-https://github.com/$REPO/releases/download/v$VERSION}"
    FEED_URL="${FEED_URL:-https://github.com/$REPO/releases/latest/download/latest.json}"
    ;;
  s3://*)
    command -v aws >/dev/null 2>&1 || { echo "--publish s3://... needs the aws CLI" >&2; exit 1; }
    if [ -z "$BASE_URL" ]; then
      echo "--publish s3://... needs --base-url (the public HTTPS URL of that prefix)" >&2
      exit 1
    fi
    FEED_URL="${FEED_URL:-${BASE_URL%/}/latest.json}"
    ;;
  *)
    echo "unsupported --publish target: $PUBLISH (use local, github or s3://bucket/prefix)" >&2
    exit 2
    ;;
esac

OUT="$ROOT/dist/releases"
APP="$ROOT/dist/QClip.app"
ZIP="$OUT/QClip-$VERSION-$ARCH.zip"
DMG="$OUT/QClip-$VERSION-$ARCH.dmg"
PUBKEY="$(tr -d '[:space:]' < "$PUB_FILE")"
SERVER_ARCHES="amd64 arm64"
SERVER_TARBALLS=()
for goarch in $SERVER_ARCHES; do
  SERVER_TARBALLS+=("$OUT/qclip-$VERSION-linux-$goarch.tar.gz")
done
ASSETS=("$DMG" "$ZIP" "${SERVER_TARBALLS[@]}" "$OUT/latest.json" "$OUT/SHA256SUMS")

mkdir -p "$OUT"

echo "==> build QClip $VERSION (build $BUILD, $ARCH)"
CTX_VERSION="$VERSION" \
BUILD_NUMBER="$BUILD" \
CTX_UPDATE_PUBKEY="$PUBKEY" \
CTX_UPDATE_FEED="$FEED_URL" \
  ./macapp/build.sh

# 分发版本先公证再打包：票据 staple 进 .app 之后，DMG/zip 里才是完整的。
if [ -n "${CTX_NOTARY_PROFILE:-}" ]; then
  if [ -z "${CTX_CODESIGN_IDENTITY:-}" ] || [ "${CTX_CODESIGN_IDENTITY}" = "-" ]; then
    echo "CTX_NOTARY_PROFILE is set but CTX_CODESIGN_IDENTITY is not;" >&2
    echo "Apple notarization needs a Developer ID signature." >&2
    exit 1
  fi
  echo "==> notarize app (profile: $CTX_NOTARY_PROFILE)"
  NOTARIZE_ZIP="$OUT/QClip-$VERSION-notarize.zip"
  ditto -c -k --sequesterRsrc --keepParent "$APP" "$NOTARIZE_ZIP"
  xcrun notarytool submit "$NOTARIZE_ZIP" --keychain-profile "$CTX_NOTARY_PROFILE" --wait
  xcrun stapler staple "$APP"
  spctl -a -vvv -t exec "$APP"
  rm -f "$NOTARIZE_ZIP"
fi

# DMG 由 make-dmg.sh 生成：它复用刚构建好的 App（SKIP_BUILD=1），
# 因而 DMG 里的版本号、公钥、公证票据和 zip 完全一致。
echo "==> build dmg"
rm -f "$DMG"
SKIP_BUILD=1 CTX_VERSION="$VERSION" ./scripts/make-dmg.sh
mv "$ROOT/dist/QClip-$VERSION-$ARCH.dmg" "$DMG"

echo "==> package update payload $ZIP"
rm -f "$ZIP"
# ditto 保留符号链接、扩展属性和签名；zip -r 会把这些搞坏。
ditto -c -k --sequesterRsrc --keepParent "$APP" "$ZIP"

echo "==> build server binaries ($SERVER_ARCHES)"
MODULE="$(go list -m)"
LD_FLAGS="-s -w -X ${MODULE}/internal/version.Version=${VERSION}"
for goarch in $SERVER_ARCHES; do
  stage="$OUT/qclip-$VERSION-linux-$goarch"
  tarball="$OUT/qclip-$VERSION-linux-$goarch.tar.gz"
  rm -rf "$stage" "$tarball"
  mkdir -p "$stage"
  CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" \
    go build -trimpath -ldflags "$LD_FLAGS" -o "$stage/qclip" ./cmd/qclip
  cp LICENSE "$stage/LICENSE"
  tar -C "$OUT" -czf "$tarball" "qclip-$VERSION-linux-$goarch"
  rm -rf "$stage"
  echo "    $(basename "$tarball")"
done

ARTIFACT_URL="${BASE_URL%/}/$(basename "$ZIP")"

echo "==> sign manifest"
ARGS=(manifest
  -key "$KEY_FILE"
  -version "$VERSION"
  -build "$BUILD"
  -arch "$ARCH"
  -zip "$ZIP"
  -url "$ARTIFACT_URL"
  -out "$OUT/latest.json"
  -published-at "$(date -u +%Y-%m-%dT%H:%M:%SZ)")
if [ -n "$MERGE" ]; then
  ARGS+=(-merge "$MERGE")
fi
if [ -n "$NOTES_FILE" ]; then
  ARGS+=(-notes-file "$NOTES_FILE")
else
  ARGS+=(-notes "${NOTES:-QClip $VERSION}")
fi
go run ./cmd/qclip-release "${ARGS[@]}"

echo "==> verify manifest"
go run ./cmd/qclip-release verify -pub "$PUB_FILE" -manifest "$OUT/latest.json" -zip "$ZIP" -arch "$ARCH"

echo "==> checksums"
shasum -a 256 "$DMG" "$ZIP" "${SERVER_TARBALLS[@]}" "$OUT/latest.json" \
  | sed "s|$OUT/||" > "$OUT/SHA256SUMS"
cat "$OUT/SHA256SUMS"

case "$PUBLISH" in
  local)
    echo
    echo "==> files are ready in $OUT"
    echo "serve this directory over HTTPS, e.g. in a Caddyfile:"
    echo "    handle /releases/* {"
    echo "        root * $OUT"
    echo "        file_server"
    echo "    }"
    ;;
  s3://*)
    DEST="${PUBLISH#s3://}"
    echo "==> upload to s3://${DEST%/}"
    for src in "${ASSETS[@]}"; do
      name="$(basename "$src")"
      case "$name" in
        latest.json) content_type="application/json" ;;
        SHA256SUMS) content_type="text/plain" ;;
        *.dmg) content_type="application/x-apple-diskimage" ;;
        *.zip) content_type="application/zip" ;;
        *.tar.gz) content_type="application/gzip" ;;
        *) content_type="application/octet-stream" ;;
      esac
      if [ "$name" = "latest.json" ]; then
        aws s3 cp "$src" "s3://${DEST%/}/$name" \
          --content-type "$content_type" --cache-control "no-cache"
      else
        aws s3 cp "$src" "s3://${DEST%/}/$name" --content-type "$content_type"
      fi
    done
    ;;
  github)
    echo "==> publish GitHub release v$VERSION on $REPO (prerelease=$PRERELEASE)"
    NOTES_TMP="$OUT/notes-$VERSION.md"
    if [ -n "$NOTES_FILE" ]; then
      cp "$NOTES_FILE" "$NOTES_TMP"
    else
      printf '%s\n' "${NOTES:-QClip $VERSION}" > "$NOTES_TMP"
    fi
    GH_FLAGS=(--latest)
    if [ "$PRERELEASE" = "1" ]; then
      GH_FLAGS=(--prerelease --latest=false)
    fi
    if gh release view "v$VERSION" --repo "$REPO" >/dev/null 2>&1; then
      gh release upload "v$VERSION" "${ASSETS[@]}" --repo "$REPO" --clobber
      gh release edit "v$VERSION" --repo "$REPO" --notes-file "$NOTES_TMP" "${GH_FLAGS[@]}"
    else
      gh release create "v$VERSION" "${ASSETS[@]}" \
        --repo "$REPO" --title "QClip $VERSION" --notes-file "$NOTES_TMP" "${GH_FLAGS[@]}"
    fi
    ;;
esac

echo
echo "version  : $VERSION (build $BUILD, prerelease=$PRERELEASE)"
echo "feed URL : $FEED_URL"
echo "artifact : $ARTIFACT_URL"
echo "public key (already embedded in this build): $PUBKEY"
echo
echo "本次发布包含："
echo "  - macOS DMG（首次安装）"
echo "  - macOS 自动更新 zip + latest.json"
echo "  - 服务端 Linux amd64 / arm64 二进制"
echo "  - SHA256SUMS"
echo
echo "注意：只有用同一把公钥构建的旧版本才会自动更新；"
echo "已有的自用构建需要手动装一次这个版本。"
