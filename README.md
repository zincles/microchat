# MicroChat

轻量 SillyTavern 替代，面向角色扮演与长对话。采用 Go 后端、Vue 3 / TypeScript / Vuetify Web 前端与 SQLite 存档；模型生成使用官方 OpenAI Go SDK，支持 Chat Completions 和 Responses 兼容渠道。

> 本项目由 AI 辅助开发，未逐行人工审阅。重要数据请先备份。

## 当前能做什么

- 流式阅读对话，编辑正文或思考，续写已有历史，重摇回复或摘要。支持工具进度、来源和用量明细。
- 在上下文工作区查看请求、世界状态和历史压缩；压缩保留原文。智能体可用提示词片段、SillyTavern 预设或 Flow 图。智能体或片段有更改时，各标签收到失效通知并重新校验；消息或摘要提交后，其他标签按历史版本对账，不打断活动流，也不覆盖仍打开的智能体/片段编辑草稿。
- 复制、导入与导出会话；导入 SillyTavern 聊天记录。导出会话不是完整数据备份。
- 安装为 PWA，换设备继续使用同一服务器。页面和会话均从服务器读取。
- 在左栏「生图」用 OpenAI GPT Image 或 xAI Grok Image 生成单张图片，也可配置兼容渠道。左上选模型，在「工作」输入提示词并选尺寸或画幅、画质。全局「图库」可下载、复用参数或删除历史图片。
- 左栏「项目」可展开查看在线 Runner 的设备名称、操作系统和架构。

## 部署

> **安全入口目前用于调试。** 知道入口地址的人可以直接领取 Cookie。远程访问仍应保留回环绑定，并用反向代理提供 HTTPS 与鉴权（如 Basic Auth、OAuth 或 Cloudflare Access）。

在 Linux 上安装 Docker Compose，或使用 Podman Compose：

```bash
git clone https://github.com/zincles/microchat.git
cd microchat
docker compose up -d
```

打开 <http://127.0.0.1:8788> 进入应用。安全入口默认关闭。`8788` 同源提供页面和 API，`8787` 是本机 API 端口。需要安装 PWA 时使用 HTTPS（`localhost` 例外）。

「设置 → 安全」可启用安全入口，并修改入口路径和未授权响应。启用后，默认在 `/login` 点击「获取合法Cookie」进入应用。开关与配置随 `data/config/security.json` 保存，修改立即生效。黑洞会由 Go 中止连接或请求流，反代可能将上游中断转成 `502`。旧版 PWA 若仍在显示离线壳，清除该站点的 Service Worker 和缓存后重新打开应用。

会话库、配置、背景和生图原图都在 `data/`。生图文件在 `data/images/`，可在「生图 → 图库」预览、下载或删除。请备份或迁移整个数据目录，另行指定的配置目录也要备份。只改源码用 `docker compose restart`，改镜像或依赖构建层用 `docker compose up -d --build`，改端口映射要重建容器。

## 连接 Runner

源码在独立 Go 模块 `runner/`。从仓库根目录构建后，把生成的单个 `agent-runner` 二进制放到工作机上直接运行。

```bash
CGO_ENABLED=0 go -C runner build -trimpath -ldflags='-s -w' -o ../agent-runner .
./agent-runner http://127.0.0.1:8788
```

工作机与 MicroChat 不在同一台机器时，传入工作机能访问的部署地址。可在构建时用 `GOOS` 和 `GOARCH` 指定目标平台。Runner 优先尝试 WebSocket。NGINX 等反向代理没有配置 WebSocket 转发时，Runner 自动改用普通 HTTP 心跳，每 15 秒上报一次。

启用 MicroChat 安全入口时，通过环境变量 `MICROCHAT_RUNNER_COOKIE` 提供已签发的 `mc_access=…` Cookie；远程连接使用 HTTPS。设备连上后出现在「项目」左栏。通过 HTTP 心跳连接的 Runner 正常退出时会通知服务器下线，异常断开时在最后一次心跳后约 45 秒下线。Runner 当前只上报设备名称、操作系统和架构。

## 内置更新

点左栏品牌「MicroChat」，或进入「设置 → 更新」。版本区显示本地提交与远端分支关系；前端缓存区单独显示当前页面、服务器构建及 Service Worker 状态。

- **拉取并重启**走 `git pull --ff-only`，不自动合并或 stash。分叉时只在明确选择「变基并重启」后变基；失败不重启。Compose 的 `MICROCHAT_RESTART_FILE` 让入口脚本在容器内重新构建前后端；没有此配置的宿主二进制不能代为重启。
- 自动更新可在面板关闭。服务器成功构建不等于浏览器已经用新壳；若顶部出现前端更新提示，点「刷新」。

## 开发

从仓库根运行 `./run.sh` 启动 Go 服务。若容器已在使用同一 `data/`，不要再起第二个后端；开发前端可直接代理本机容器的 `8787`。

```bash
go -C core test ./...
# 另一个终端，只启动前端开发服务（127.0.0.1:5173）
./start-web-ui.sh
```

前端命令与交互约束见 [frontend/web/README.md](frontend/web/README.md)。维护入口：[工程约定](AGENTS.md) · [领域词表](DEFINE.md) · [近期待办](TODO.md)。

## 许可

AGPL-3.0，见 [LICENSE](LICENSE)。


