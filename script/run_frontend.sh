#!/bin/sh
# 启动 Vite 开发服务，后端由独立进程或本机容器提供。
set -eu
cd "$(dirname "$0")/../src/frontend"
if [ ! -d node_modules ]; then
  npm ci
fi
exec ./node_modules/.bin/vite --host 127.0.0.1 "$@"
