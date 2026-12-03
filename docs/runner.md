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

「项目」侧栏按 **主机 → Agent → 工作区 → 会话** 展开。不加参数时，Runner 会分享本机 OMP 和 Codex 会话列表里记录的所有工作区，不扫描磁盘上的其他目录。Codex 的归档会话也参与发现。工作区对应会话的实际工作目录。

只想分享特定目录时，可指定以下参数（每种可重复，最多 10 个目录）。一旦指定任意一个参数，就只分享明确列出的工作区；未指定目录的 Agent 不分享会话。显式指定的空工作区也会显示。

```bash
./bin/agent-runner \
  -omp-project /path/to/workspace-one \
  -omp-project /path/to/workspace-two \
  -codex-project /path/to/workspace-three \
  https://microchat.example.com
```

Runner 会解析符号链接，并按实际目录精确匹配；以别名路径保存的会话可能不会出现。

每个工作区显示最多 50 条已保存会话。服务器只收到目录名称、会话 ID、标题与更新时间，不收到本机完整路径、正文或凭据。能访问该 MicroChat 实例的人可查看这些信息，请只连信任的服务器。目录随设备下线清除，不写服务器数据库。单次目录上报仍受 4 MiB 请求体上限约束。

OMP 用 ACP `session/list`，Codex 用 App Server `thread/list`。列目录不会发提示词或调用模型。服务端和工作机 Runner 要一同更新。

## 打开已有会话并续聊

在工作机给 Runner 配置一个随机控制口令，再用该口令在网页解锁对应设备。控制口令与目录共享、调试 Cookie 分开。可用 `openssl rand -hex 24` 生成口令；保存在工作机，不要发到聊天里或分发给不可信的人。示例：

```bash
MICROCHAT_RUNNER_CONTROL_KEY="$(cat ~/.config/microchat-runner/control-key)" \
  ./bin/agent-runner https://microchat.example.com
```

在「项目」左栏选一个已有会话，输入控制口令即可读取原生历史。模型选择只使用工作机上的 OMP 或 Codex 返回的选项，选择在下一条消息发送时生效。网页不提供删除、分支、复制或新建会话，也不提供 Agent 的命令入口。

消息由工作机原生 Agent 执行。MicroChat 不注册工具、不改沙箱或工具配置，也不会自动审批。Agent 要求确认时，在网页上选择它提供的选项。若 Agent 请求本界面无法呈现的交互，请在本机继续；Codex 归档会话可读，需在本机取消归档后才能续聊。不要同时从网页和工作机续写同一个原生会话。若原生 Agent 未确认写入原会话，网页报错，不会自动重发。

远程控制使用 HTTPS；仅当请求直接到达后端的回环地址时才允许 HTTP。宿主机打开 `http://127.0.0.1:8788` 不代表请求从容器内的回环接口到达；如果经容器端口转发后被拒绝，请使用 HTTPS 入口。反代须覆盖 `X-Forwarded-Proto` 为真实外部协议，不得透传访客提供的同名头。反代在后端看来不是回环地址时，用 `MICROCHAT_RUNNER_TRUSTED_PROXIES` 明确列出后端所见代理 IP 或 CIDR，多项用逗号分隔；Compose 部署改此变量需重建容器。只信任实际 TLS 终结代理，不要信任整个互联网。正文和审批数据会经过 MicroChat 服务端，但不写入 SQLite；口令仅保存在当前网页内存中，任务结果在服务端仅短时保留。

## 本机 OMP 连通性检查

```bash
./script/run_runner.sh omp-check
```

Runner 从本机 `PATH` 启动 `omp acp`，用 OMP 已配置的模型发送一道固定的纯文本算术题。命令只在本机运行，不连接 MicroChat，不读取项目，也不启用工具、MCP 或扩展。工作目录和 ACP 会话文件放在临时目录，退出时清理。需要本机 OMP 已配置可用模型；这会向该模型发出一次请求。
