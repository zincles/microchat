#!/bin/sh
# 构建并从仓库根目录启动后端，默认从 data/ 读取数据。
set -eu
cd "$(dirname "$0")/.."
mkdir -p bin
go -C src/backend build -o ../../bin/microchat .
exec ./bin/microchat "$@"
