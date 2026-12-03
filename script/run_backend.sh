#!/bin/sh
# 构建并从仓库根目录启动后端，默认从 data/ 读取数据。
set -eu
cd "$(dirname "$0")/.."
go -C src/backend build -o ../../microchat .
exec ./microchat "$@"
