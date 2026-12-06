#!/usr/bin/env bash
# 一键启动本地测试环境（SQLite，不需要 Docker / Postgres）。
#
#   ./scripts/quickstart.sh
#   APP=1 ./scripts/quickstart.sh   # 同时构建并打开 QClip.app
#   PORT=8788 ./scripts/quickstart.sh
#
# 脚本会：
#   1. 没有 .env 就生成一把随机 CTX_KEK
#   2. 编译 bin/qclip
#   3. 用 ./data/qclip.db 启动服务，前台运行
#   4. 打印网页地址与 App 接入步骤
#
# Ctrl-C 停止服务；日志在 data/qclip-dev.log。
set -euo pipefail

cd "$(dirname "$0")/.."

PORT="${PORT:-8787}"
ADDR="127.0.0.1:${PORT}"
PUBLIC_URL="${PUBLIC_URL:-http://${ADDR}}"
SQLITE_PATH="${CTX_SQLITE_PATH:-./data/qclip.db}"
LOG="${QCLIP_LOG:-./data/qclip-dev.log}"

for cmd in go openssl curl; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "缺少命令：$cmd" >&2; exit 1; }
done

# 端口已经有人响应时不要误以为是自己的服务。
if curl -sf --max-time 1 "${PUBLIC_URL}/healthz" >/dev/null 2>&1; then
  echo "${PUBLIC_URL} 已经有服务在运行；换一个端口：PORT=8788 $0" >&2
  exit 1
fi

make init >/dev/null
KEK="$(grep -E '^CTX_KEK=' .env | cut -d= -f2- || true)"
if [ -z "${KEK}" ]; then
  echo "生成新的 CTX_KEK…"
  KEK="$(openssl rand -hex 32)"
  sed -i.bak "s|^CTX_KEK=.*|CTX_KEK=${KEK}|" .env && rm -f .env.bak
fi

mkdir -p "$(dirname "${SQLITE_PATH}")" "$(dirname "${LOG}")"
make build >/dev/null

CTX_DATABASE_URL= \
CTX_SQLITE_PATH="${SQLITE_PATH}" \
CTX_KEK="${KEK}" \
CTX_ADDR="${ADDR}" \
CTX_PUBLIC_URL="${PUBLIC_URL}" \
CTX_BLOB_DIR="${CTX_BLOB_DIR:-./data/blobs}" \
  ./bin/qclip serve >"${LOG}" 2>&1 &
PID=$!

cleanup() {
  if kill -0 "${PID}" 2>/dev/null; then
    kill "${PID}" 2>/dev/null || true
    wait "${PID}" 2>/dev/null || true
  fi
}
trap cleanup EXIT INT TERM

ready=0
for _ in $(seq 1 80); do
  if curl -sf --max-time 1 "${PUBLIC_URL}/healthz" >/dev/null 2>&1; then
    ready=1
    break
  fi
  if ! kill -0 "${PID}" 2>/dev/null; then
    break
  fi
  sleep 0.25
done

if [ "${ready}" != "1" ]; then
  echo "服务没有起来，日志：" >&2
  tail -30 "${LOG}" >&2 || true
  exit 1
fi

if [ "${APP:-0}" = "1" ]; then
  if command -v open >/dev/null 2>&1; then
    echo "构建并打开 QClip.app…"
    make app >/dev/null
    open dist/QClip.app
  else
    echo "当前系统没有 open 命令，请手动运行 make app" >&2
  fi
fi

cat <<EOF

QClip 已启动（SQLite）
  网页：      ${PUBLIC_URL}
  数据库：    ${SQLITE_PATH}
  日志：      ${LOG}
  PID：       ${PID}

第一次打开网页会引导创建管理员账号。之后的 App 浏览器登录也用这个账号。

测试 macOS App：
  APP=1 make quickstart   # 或另开终端 make app && open dist/QClip.app
  # App 设置里填服务器地址：${PUBLIC_URL}
  # 点「浏览器登录…」→ 浏览器确认设备码
  # 设置页显示 127.0.0.1:8788 · 运行中 后，点「复制 Agent 配置」

只测服务端 / 设备码流程：
  make smoke-device-login

Ctrl-C 停止服务。
EOF

wait "${PID}"
