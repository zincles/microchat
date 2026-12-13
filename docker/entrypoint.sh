#!/bin/sh
# microchat 容器的启动脚本。构建后由 Go 在同一访问边界下提供页面与 API。
# 源码哈希没变时复用上次的 Go 二进制 / 前端 dist。
set -eu
cd /app

# 旧镜像兼容（2026-11-09）：Dockerfile 已经装 git，但**重启不会重建镜像** ——
# 早于这条改动做出来的 Alpine 镜像里没有 git，更新按钮会直接失败。
# entrypoint 脚本是 bind 进来的，所以先在这里现场补一次；装不上不阻塞启动
#（服务照跑，更新页会报错让它去看日志）。
if ! command -v git >/dev/null 2>&1; then
  echo "[entrypoint] 镜像里没有 git，尝试安装（旧镜像兼容路径）"
  # 不吞输出：装不上时要能看见是网络、apk 源还是只读层的问题。
  apk add --no-cache git || echo "[entrypoint] git 安装失败：更新功能暂时不可用（服务本身照常启动）"
fi

# 数据/配置目录：与后端同一套环境变量（默认 /app/data —— 随 bind 持久化在宿主机仓库里）。
DATA_DIR=${MICROCHAT_DATA_DIR:-/app/data}
CONFIG_DIR=${MICROCHAT_CONFIG_DIR:-$DATA_DIR/config}
# 后端「更新」按钮写这个标记；entrypoint 看见就原地重编译、重启两个进程。
# 不用重启整个容器：端口发布、卷、PID 名字空间都保持不变。
RESTART_FILE=${MICROCHAT_RESTART_FILE:-$DATA_DIR/.restart-request}
rm -f "$RESTART_FILE"

# ── 构建缓存（2026-11-09）──────────────────────────────────────────────────
# 容器重启/更新 re-exec 时，源码经常一点没变；别每次都把 Go 和 Vite 重新跑一遍。
# 两份缓存分开：只改后端就只编后端，只改前端就只 build 前端；test/ 与 dist/ 不进哈希。
# 缓存住 /build（不是 bind）；同一容器 restart / update re-exec 都还在，up -d 重建就自然失效。
mkdir -p /build
GO_HASH_FILE=/build/.microchat-go-hash
WEB_HASH_FILE=/build/.microchat-web-hash
go_source_hash() {
  find src/backend -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum | cut -d' ' -f1
}
web_source_hash() {
  {
    # 构建步骤本身变更时也要使旧 dist 失效。
    sha256sum docker/entrypoint.sh
    find src/frontend \
      \( -type d \( -name node_modules -o -name dist -o -name .vite -o -name test \) -prune \) -o \
      -type f -print0 | sort -z | xargs -0 sha256sum
  } | sha256sum | cut -d' ' -f1
}
GO_HASH=$(go_source_hash)
WEB_HASH=$(web_source_hash)
CACHED_GO_HASH=$(cat "$GO_HASH_FILE" 2>/dev/null || true)
CACHED_WEB_HASH=$(cat "$WEB_HASH_FILE" 2>/dev/null || true)

# 服务持有数据目录中的 microchat.lock 独占文件锁，退出时由内核释放。
# 不删除锁文件：锁定的是文件 inode，容器与宿主共享同一数据目录时也会互斥。

# ── 后端 ────────────────────────────────────────────────────────────────────
# 编译到 /tmp（不往 bind 进来的仓库里丢二进制）。⚠ **编译用子 shell，别 cd 走**：
# 后端的默认数据目录是 CWD/data。编译目录是 /app/src/backend，运行目录是 /app。
# `-buildvcs=false`：容器里没有 git / 仓库属主不对时，Go 默认会尝试做 VCS
# stamping，git 一失败整条 build 就 128（用户 2026-11-09 实踩）；我们不需要把
# commit 焊进二进制（版本由更新面板现读 git），关掉它。
if [ "$GO_HASH" = "$CACHED_GO_HASH" ] && [ -x /tmp/microchat-server ]; then
  echo "[entrypoint] 后端源码未变，复用已有二进制"
else
  echo "[entrypoint] 后端源码有变化，重新编译"
  rm -f "$GO_HASH_FILE"
  (cd /app/src/backend && CGO_ENABLED=0 go build -buildvcs=false -o /tmp/microchat-server .)
  printf '%s\n' "$GO_HASH" > "$GO_HASH_FILE"
fi

# API 端口仍可由 config.json 指定，网页入口单独监听 8788。
PORT=$(grep -o '"port"[[:space:]]*:[[:space:]]*[0-9]\+' "$CONFIG_DIR/config.json" 2>/dev/null | head -1 | grep -o '[0-9]\+$' || true)
PORT=${PORT:-8787}

# ── 前端 ────────────────────────────────────────────────────────────────────
# 源码**拷到 /build** 再装/构建，为什么不就地跑：
#   ① bind 底下挂不住命名卷（podman-compose 把 bind 排在卷之后、整个盖住嵌套卷，实测踩过）；
#   ② 就算挂得住也不该跟宿主共用 node_modules —— 宿主多半是 glibc、容器是 musl，
#      rollup 的原生包不通用（实测：直接 `MODULE_NOT_FOUND` 崩在 vite build）。
# 拷到 bind 之外后：依赖卷（/build/web/node_modules）没人盖得住 ✓ 两边彻底隔离 ✓ 宿主 dev 不受影响 ✓。
# 依赖卷跨容器持久；用 package.json + package-lock.json 的哈希当安装标记，
# lock/依赖变了或安装不完整就自动 npm ci（2026-11-08 VPS 缺 vite-plugin-vuetify 实踩）。
mkdir -p /build/web
# tar 只覆盖，不删除；旧 vite.config.js 会抢在如今的 .ts 前被读到。
# 此处只有源码副本可清，依赖卷和已构建的 dist 必须保留。
find /build/web -mindepth 1 -maxdepth 1 ! -name node_modules ! -name dist -exec rm -rf -- {} +
(cd /app/src/frontend && tar cf - --exclude=node_modules --exclude=dist .) | (cd /build/web && tar xf -)
cd /build/web
# 依赖卷是**跨容器持久**的：只判断 `node_modules/vite` 在不在会漏掉新加的插件
# （2026-11-08 VPS 实踩：vite 在、vite-plugin-vuetify 不在 ⇒ 每次 build 都崩）。
# 用「package.json + package-lock.json 的哈希」当安装标记：lock/依赖变了或安装不完整就重装。
LOCK_HASH=$(sha256sum package.json package-lock.json | sha256sum | cut -d' ' -f1)
if [ ! -d node_modules/vite ] || [ "$(cat node_modules/.microchat-lock 2>/dev/null || true)" != "$LOCK_HASH" ]; then
  echo "[entrypoint] 安装前端依赖（node_modules 与 lock 不一致或未完成）"
  npm ci
  printf '%s\n' "$LOCK_HASH" > node_modules/.microchat-lock
fi
if [ "$WEB_HASH" = "$CACHED_WEB_HASH" ] && [ -f /build/web/dist/index.html ]; then
  echo "[entrypoint] 前端源码未变，复用已有 dist"
else
  echo "[entrypoint] 前端源码有变化，重新构建"
  rm -f "$WEB_HASH_FILE"
  npm run build
  printf '%s\n' "$WEB_HASH" > "$WEB_HASH_FILE"
fi
cd /app
/tmp/microchat-server -addr "0.0.0.0:$PORT" -web-addr "0.0.0.0:8788" -web-dir /build/web/dist &
BACK=$!
trap 'kill "$BACK" 2>/dev/null || true; wait "$BACK" 2>/dev/null || true; exit 0' TERM INT
WATCH_SOURCE=${MICROCHAT_WATCH_SOURCE:-0}
PENDING_SOURCE=
if [ "$WATCH_SOURCE" = 1 ]; then
  echo "[entrypoint] 容器内监听前后端源码"
fi

source_changed() {
  [ "$WATCH_SOURCE" = 1 ] || return 1
  current="$(go_source_hash):$(web_source_hash)"
  if [ "$current" = "$GO_HASH:$WEB_HASH" ]; then
    PENDING_SOURCE=
  elif [ "$current" = "$PENDING_SOURCE" ]; then
    return 0
  else
    # 连续两次看到相同的新版本再重建，合并编辑器连续写入。
    PENDING_SOURCE=$current
  fi
  return 1
}
while kill -0 "$BACK" 2>/dev/null; do
  # 保留端口发布、卷和容器，重新读源码与依赖并启动新版。
  if [ -f "$RESTART_FILE" ] || source_changed; then
    echo "[entrypoint] 收到更新请求或源码已变化，重建前后端"
    rm -f "$RESTART_FILE"
    kill "$BACK" 2>/dev/null || true
    wait "$BACK" 2>/dev/null || true
    exec sh /app/docker/entrypoint.sh
  fi
  sleep 2
done
echo "[entrypoint] 有进程退出了，容器跟着退（restart 策略接管）"
exit 1
