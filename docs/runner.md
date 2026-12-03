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

只想分享特定目录时，可指定以下参数（每种可重复，最多 10 个目录）。使用这些参数后，不再自动分享原生会话中的其他目录；网页仍能在明确批准的浏览根中添加工作区。显式指定的空工作区也会显示。

```bash
./bin/agent-runner \
  -omp-project /path/to/workspace-one \
  -omp-project /path/to/workspace-two \
  -codex-project /path/to/workspace-three \
  https://microchat.example.com
```

Runner 会解析符号链接，并按实际目录精确匹配；以别名路径保存的会话可能不会出现。

每个工作区显示最近最多 50 条已保存会话。未解锁时，服务器提供的目录只含名称、会话 ID、标题与更新时间，不带本机完整路径或正文。能访问该 MicroChat 实例的人可查看这些目录信息，请只连信任的服务器。目录随设备下线清除，不写服务器数据库。单次目录上报上限为 4 MiB。

OMP 用 ACP `session/list`，Codex 用 App Server `thread/list`。列目录不会发提示词或调用模型。服务端和工作机 Runner 要一同更新。

## 管理工作区与原生会话

在工作机用 `-remote-control` 启动 Runner 后，打开受信任入口的「项目」页即可操作，不需要另外输入设备口令。不加这个参数时仍只共享目录索引。

服务器和工作机 Runner 都要更新。旧版 Runner 仍可显示目录，但不会开放网页操作。

```bash
./bin/agent-runner -remote-control -browse-root "$HOME/projects" https://microchat.example.com
```

在「项目」左栏展开设备和 Agent。Linux Runner 配置了 `-browse-root` 后，「添加工作区」可在批准的目录内选择现有文件夹；参数可重复。浏览器只看到文件夹名称，不读取文件或跟随符号链接。未配置浏览根时仍可使用已有工作区。「移除工作区」只取消共享，不删除文件或原生会话。Runner 在工作机配置目录中按服务器保存关联；也可用 `-workspace-state` 指定独立配置。操作成功后 Runner 向服务器同步，断线重连时重新发布目录。

在工作区点「新建会话」，或选择已有会话并改名。模型与思考等级都由本机 OMP 或 Codex 提供，网页不能添加模型或填写未提供的等级。历史默认只读最新一段，每页正文上限 512 KiB；用「加载更早消息」逐段回看，不会为了显示一屏而把整个存档传到服务器。网页不提供删除会话、分支、复制或 Agent 命令入口。

OMP 会话被工作机上的进程占用时仍可分页查看已保存历史；改名、切换设置和续聊需先在工作机关闭该会话。

消息由工作机原生 Agent 执行。MicroChat 不注册工具、不改沙箱或工具配置，也不会自动审批。Agent 要求确认时，在网页上选择它提供的选项。若 Agent 请求本界面无法呈现的交互，请在本机继续；Codex 归档会话可读，需在本机取消归档后才能续聊。不要同时从网页和工作机续写同一个原生会话。若原生 Agent 未确认写入原会话，网页报错，不会自动重发。

网页控制只接受后端直接收到的回环请求，或已经过可信 HTTPS 反代鉴权的请求。不会把 HTTPS 本身或 MicroChat 的调试 Cookie 当成远程身份授权。部署反代时：

1. 在反代上启用已有的网站鉴权，仅允许获准操作 Runner 的用户访问控制接口。
2. 反代鉴权成功后覆盖 `X-MicroChat-Runner-Access: 1` 与 `X-Forwarded-Proto: https`；保留网页的 `Host`，若反代重写 `Host`，则覆盖 `X-Forwarded-Host` 为网页的主机名和端口。未获授权的请求一律移除 Runner 访问标记，不能沿用来访请求头。
3. 用 `MICROCHAT_RUNNER_TRUSTED_PROXIES` 指定后端实际看到的反代 IP 或 CIDR，包括使用回环地址连接的反代；多项用逗号分隔。Compose 修改此变量后需重建容器。只信任真正做鉴权的代理，不要填通配网段，也不要允许客户端绕过反代直连容器后端。

宿主机访问 `http://127.0.0.1:8788` 经容器端口转发时可能不属于后端直连回环；这种情况使用上述 HTTPS 入口。正文和审批数据会经过 MicroChat 服务端，但不写入 SQLite；作业结果仅短时保留。

## 本机 OMP 连通性检查

```bash
./script/run_runner.sh omp-check
```

Runner 从本机 `PATH` 启动 `omp acp`，用 OMP 已配置的模型发送一道固定的纯文本算术题。命令只在本机运行，不连接 MicroChat，不读取项目，也不启用工具、MCP 或扩展。工作目录和 ACP 会话文件放在临时目录，退出时清理。需要本机 OMP 已配置可用模型；这会向该模型发出一次请求。
