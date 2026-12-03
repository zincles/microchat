#!/bin/sh
# 构建宿主机使用的单文件 Runner，并连接指定的 MicroChat 实例。
set -eu
cd "$(dirname "$0")/.."
mkdir -p bin
CGO_ENABLED=0 go -C src/runner build -trimpath -ldflags='-s -w' -o ../../bin/agent-runner .
exec ./bin/agent-runner "$@"
