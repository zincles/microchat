# 连接 Runner

源码在独立 Go 模块 `src/runner/`。从仓库根目录构建后，把生成的单个 `agent-runner` 二进制放到工作机上直接运行。

```bash
mkdir -p bin
CGO_ENABLED=0 go -C src/runner build -trimpath -ldflags='-s -w' -o ../../bin/agent-runner .
./bin/agent-runner http://127.0.0.1:8788
```

工作机与 MicroChat 不在同一台机器时，传入工作机能访问的部署地址。可在构建时用 `GOOS` 和 `GOARCH` 指定目标平台。Runner 优先尝试 WebSocket。NGINX 等反向代理没有配置 WebSocket 转发时，Runner 自动改用普通 HTTP 心跳，每 15 秒上报一次。

启用 MicroChat 安全入口时，通过环境变量 `MICROCHAT_RUNNER_COOKIE` 提供已签发的 `mc_access=…` Cookie；远程连接使用 HTTPS。设备连上后出现在「项目」左栏。通过 HTTP 心跳连接的 Runner 正常退出时会通知服务器下线，异常断开时在最后一次心跳后约 45 秒下线。

已有 Go 工具链时，也可从仓库根运行 `./script/run_runner.sh <部署地址>`，构建并启动本机 Runner。

## 浏览工作机会话目录

在「项目」左栏展开设备，再展开智能体，就能查看它已分享的会话目录。目前 Runner 支持发现本机 PATH 中的 OMP。默认只报告智能体，不共享旧会话。如要共享一个项目下的会话，启动时在工作机明确指定目录：

```bash
./bin/agent-runner -omp-project /path/to/project https://microchat.example.com
```

Runner 会解析符号链接，并按实际目录精确匹配；以别名路径保存的会话可能不会出现。

只向该服务器分享此项目的会话 ID、标题和更新时间，最多 1000 条。能访问该 MicroChat 实例的人可以查看这些信息；只连接信任的服务器。目录随设备下线清除，不写入服务器数据库。Runner 通过 ACP `session/list` 读取目录，不调用模型，不上传项目路径、会话正文或凭据。网页还不能打开这些会话的正文或继续聊天。

## 本机 OMP 连通性检查

```bash
./script/run_runner.sh omp-check
```

Runner 从本机 `PATH` 启动 `omp acp`，用 OMP 已配置的模型发送一道固定的纯文本算术题。命令只在本机运行，不连接 MicroChat，不读取项目，也不启用工具、MCP 或扩展。工作目录和 ACP 会话文件放在临时目录，退出时清理。需要本机 OMP 已配置可用模型；这会向该模型发出一次请求。
