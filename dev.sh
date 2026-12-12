#!/usr/bin/env bash
# 本地开发：Vite (5173) + Go 后端 (8080)。
# 后端使用 tmp/dev/config.toml，所有协议端口均为非特权端口，无需 root。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEV_DIR="$ROOT/tmp/dev"
mkdir -p "$DEV_DIR/attachments"

cat > "$DEV_DIR/config.toml" <<EOF
[database]
driver = "sqlite"
dsn = "$DEV_DIR/mail.db"

[storage]
base_dir = "$DEV_DIR"
attach_dir = "$DEV_DIR/attachments"

[web]
addr = "127.0.0.1:8080"
cookie_secure = false
protocol_log_keep_days = 30
timezone = "Asia/Shanghai"

[smtp]
addr = "127.0.0.1:2525"
tls_addr = "127.0.0.1:2465"
submission_addr = "127.0.0.1:2587"
domain = "example.com"
tls_cert = ""
tls_key = ""
max_message_bytes = 67108864
inbound_auth = "off"

[imap]
addr = "127.0.0.1:1143"
tls_addr = "127.0.0.1:2993"
tls_cert = ""
tls_key = ""

[pop3]
addr = "127.0.0.1:1110"
tls_addr = "127.0.0.1:2995"
tls_cert = ""
tls_key = ""

[ban]
max_fail_attempts = 5
ban_duration_min = 30

[outbound]
poll_interval = 15
# 0 = 关闭外部投递（仅本地投递，开发环境不访问外网）
max_per_day = 0
EOF

FRONTEND_PID=""
BACKEND_PID=""

cleanup() {
  if [[ -n "$BACKEND_PID" ]] && kill -0 "$BACKEND_PID" 2>/dev/null; then
    kill "$BACKEND_PID" 2>/dev/null || true
    wait "$BACKEND_PID" 2>/dev/null || true
  fi
  if [[ -n "$FRONTEND_PID" ]] && kill -0 "$FRONTEND_PID" 2>/dev/null; then
    kill "$FRONTEND_PID" 2>/dev/null || true
    wait "$FRONTEND_PID" 2>/dev/null || true
  fi
}
trap cleanup EXIT INT TERM

cd "$ROOT/frontend"
if [[ ! -d node_modules ]]; then
  echo "==> 安装前端依赖"
  npm install --no-audit --no-fund
fi
echo "==> 启动 Vite 开发服务器: http://127.0.0.1:5173"
npm run dev &
FRONTEND_PID=$!

cd "$ROOT"
echo "==> 启动 Go 后端: http://127.0.0.1:8080"
go run . -c "$DEV_DIR/config.toml" &
BACKEND_PID=$!

echo "==> 首次启动的初始管理员密码会打印在上方后端日志中"
wait "$BACKEND_PID"
