#!/usr/bin/env bash
# 生产构建：先构建前端（输出到 internal/web/dist 并由 go:embed 打包），
# 再编译 Go 二进制。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

cd "$ROOT/frontend"
if [[ ! -d node_modules ]]; then
  echo "==> 安装前端依赖"
  npm ci --no-audit --no-fund || npm install --no-audit --no-fund
fi

echo "==> 构建前端"
npm run build

cd "$ROOT"
echo "==> 编译 Go 二进制"
go build -o mailgo .

echo "==> 构建完成: $ROOT/mailgo"
