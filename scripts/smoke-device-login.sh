#!/usr/bin/env bash
# 自动验证设备码登录全流程（SQLite，无需 GUI / Docker / Postgres）。
#
#   ./scripts/smoke-device-login.sh
#   PORT=18788 ./scripts/smoke-device-login.sh
#
# 覆盖：
#   - 建管理员、登录拿会话
#   - /v1/device/start → 未批准轮询 → /v1/device/approve → 换 token
#   - token 的 /v1/me scope
#   - 用完整 token 再签一枚只读桥令牌
#   - /device 确认页可访问
set -euo pipefail

cd "$(dirname "$0")/.."

PORT="${PORT:-18787}"
ADDR="127.0.0.1:${PORT}"
TMP="$(mktemp -d)"
PID=""

cleanup() {
  if [ -n "${PID}" ] && kill -0 "${PID}" 2>/dev/null; then
    kill "${PID}" 2>/dev/null || true
    wait "${PID}" 2>/dev/null || true
  fi
  rm -rf "${TMP}"
}
trap cleanup EXIT INT TERM

for cmd in go curl python3 openssl; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "缺少命令：$cmd" >&2; exit 1; }
done

if curl -sf --max-time 1 "http://${ADDR}/healthz" >/dev/null 2>&1; then
  echo "http://${ADDR} 已被占用；换一个端口：PORT=18788 $0" >&2
  exit 1
fi

echo "编译 qclip…"
go build -trimpath -o "${TMP}/qclip" ./cmd/qclip

KEK="$(openssl rand -hex 32)"
CTX_DATABASE_URL= \
CTX_SQLITE_PATH="${TMP}/qclip.db" \
CTX_KEK="${KEK}" \
CTX_ADDR="${ADDR}" \
CTX_PUBLIC_URL="http://${ADDR}" \
CTX_BLOB_DIR="${TMP}/blobs" \
CTX_BOOTSTRAP_HANDLE=admin \
CTX_BOOTSTRAP_PASSWORD=smoke-test-password \
  "${TMP}/qclip" serve >"${TMP}/server.log" 2>&1 &
PID=$!

ready=0
for _ in $(seq 1 80); do
  if curl -sf --max-time 1 "http://${ADDR}/healthz" >/dev/null 2>&1; then
    ready=1
    break
  fi
  if ! kill -0 "${PID}" 2>/dev/null; then
    break
  fi
  sleep 0.25
done
if [ "${ready}" != "1" ]; then
  echo "服务没有起来：" >&2
  tail -30 "${TMP}/server.log" >&2 || true
  exit 1
fi

json_get() {
  python3 -c 'import json,sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1"
}

echo "1/6 登录管理员…"
code="$(curl -sS -o "${TMP}/login.json" -w '%{http_code}' -c "${TMP}/cookies" \
  -X POST "http://${ADDR}/v1/auth/login" \
  -H 'Content-Type: application/json' \
  -d '{"handle":"admin","password":"smoke-test-password"}')"
[ "${code}" = "200" ] || { echo "登录失败：HTTP ${code}"; cat "${TMP}/login.json"; exit 1; }

echo "2/6 申请设备码…"
curl -sS -o "${TMP}/start.json" -X POST "http://${ADDR}/v1/device/start" \
  -H 'Content-Type: application/json' \
  -d '{"name":"QClip.app · smoke","platform":"mac"}'
DEVICE_CODE="$(json_get device_code <"${TMP}/start.json")"
USER_CODE="$(json_get user_code <"${TMP}/start.json")"
[ -n "${DEVICE_CODE}" ] && [ -n "${USER_CODE}" ] || { echo "没有拿到设备码"; cat "${TMP}/start.json"; exit 1; }

echo "3/6 未批准时轮询…"
code="$(curl -sS -o "${TMP}/pending.json" -w '%{http_code}' -X POST "http://${ADDR}/v1/device/token" \
  -H 'Content-Type: application/json' \
  -d "{\"device_code\":\"${DEVICE_CODE}\"}")"
[ "${code}" = "400" ] || { echo "pending 阶段应返回 400，实际 ${code}"; cat "${TMP}/pending.json"; exit 1; }
grep -q 'authorization_pending' "${TMP}/pending.json" || { echo "pending 响应不对"; cat "${TMP}/pending.json"; exit 1; }

echo "4/6 网页批准…"
code="$(curl -sS -o "${TMP}/approve.json" -w '%{http_code}' -b "${TMP}/cookies" \
  -X POST "http://${ADDR}/v1/device/approve" \
  -H 'Content-Type: application/json' -H 'X-Ctx-Csrf: 1' \
  -d "{\"user_code\":\"${USER_CODE}\"}")"
[ "${code}" = "200" ] || { echo "批准失败：HTTP ${code}"; cat "${TMP}/approve.json"; exit 1; }

echo "5/6 换取 token 并验证 scope…"
code="$(curl -sS -o "${TMP}/token.json" -w '%{http_code}' -X POST "http://${ADDR}/v1/device/token" \
  -H 'Content-Type: application/json' \
  -d "{\"device_code\":\"${DEVICE_CODE}\"}")"
[ "${code}" = "200" ] || { echo "换 token 失败：HTTP ${code}"; cat "${TMP}/token.json"; exit 1; }
TOKEN="$(json_get token <"${TMP}/token.json")"
[ -n "${TOKEN}" ] || { echo "响应里没有 token"; cat "${TMP}/token.json"; exit 1; }

curl -sS -o "${TMP}/me.json" "http://${ADDR}/v1/me" -H "Authorization: Bearer ${TOKEN}"
python3 - "${TMP}/me.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
scopes = d.get("scopes") or []
assert "read:self" in scopes and "write:self" in scopes, d
assert d.get("handle") == "admin", d
PY

echo "6/6 只读桥 token 与设备页…"
curl -sS -o "${TMP}/bridge.json" -X POST "http://${ADDR}/v1/devices" \
  -H "Authorization: Bearer ${TOKEN}" -H 'Content-Type: application/json' \
  -d '{"name":"smoke-bridge","platform":"mcp:bridge","read_only":true}'
python3 - "${TMP}/bridge.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
scopes = (d.get("device") or {}).get("scopes") or []
assert "read:self" in scopes and "write:self" not in scopes, d
assert d.get("token"), d
PY

curl -sS "http://${ADDR}/device?code=${USER_CODE}" | grep -q 'deviceApproveBtn' \
  || { echo "/device 页面没有返回确认页"; exit 1; }

echo
echo "PASS: 设备码登录、token scope、只读桥令牌、/device 页面全部正常。"
