# 连接 Runner

源码在独立 Go 模块 `src/runner/`。从仓库根目录构建后，把生成的单个 `agent-runner` 二进制放到工作机上直接运行。

```bash
mkdir -p bin
CGO_ENABLED=0 go -C src/runner build -trimpath -ldflags='-s -w' -o ../../bin/agent-runner .
./bin/agent-runner http://127.0.0.1:8788
```

工作机与 MicroChat 不在同一台机器时，传入工作机能访问的部署地址。可在构建时用 `GOOS` 和 `GOARCH` 指定目标平台。Runner 优先尝试 WebSocket。NGINX 等反向代理没有配置 WebSocket 转发时，Runner 自动改用普通 HTTP 心跳，每 15 秒上报一次。

启用 MicroChat 安全入口时，通过环境变量 `MICROCHAT_RUNNER_COOKIE` 提供已签发的 `mc_access=…` Cookie；远程连接使用 HTTPS。设备连上后出现在「项目」左栏。通过 HTTP 心跳连接的 Runner 正常退出时会通知服务器下线，异常断开时在最后一次心跳后约 45 秒下线。Runner 当前只上报设备名称、操作系统和架构。

已有 Go 工具链时，也可从仓库根运行 `./script/run_runner.sh <部署地址>`，构建并启动本机 Runner。

## 本机 OMP 连通性检查

```bash
./script/run_runner.sh omp-check
```

Runner 从本机 `PATH` 启动 `omp acp`，用 OMP 已配置的模型发送一道固定的纯文本算术题。命令只在本机运行，不连接 MicroChat，不读取项目，也不启用工具、MCP 或扩展。工作目录和 ACP 会话文件放在临时目录，退出时清理。需要本机 OMP 已配置可用模型；这会向该模型发出一次请求。
