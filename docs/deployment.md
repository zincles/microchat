# 部署与更新

远程访问时保持回环绑定，由反向代理提供 HTTPS。代理应覆盖客户端提交的转发头，并传递 `X-Forwarded-Proto: https`。可以同时使用代理提供的访问控制。

在 Linux 上安装 Docker Compose，或使用 Podman Compose：

```bash
git clone https://github.com/zincles/microchat.git
cd microchat
docker compose up -d
```

打开 <http://127.0.0.1:8788> 进入应用。新实例自动建立无口令的 `root`，可以直接访问。`8788` 同源提供页面和 API，`8787` 是本机 API 端口。需要安装 PWA 时使用 HTTPS（`localhost` 例外）。

### 登录与账号

只有 `root` 时使用单用户模式。给 root 设置口令后，应用立即要求登录，登录页只需填写口令。Compose 部署在项目目录运行以下命令。直接运行 Go 服务时，用相同的数据目录调用 `./bin/microchat -debug set-owner-password`。

```bash
podman compose exec microchat /tmp/microchat-server -debug set-owner-password
```

终端会隐藏输入并要求确认。口令至少 12 个字符。脚本也可通过标准输入传入单行口令。用同一命令重置 root 口令会立即撤销 root 的登录，无需重启服务。

设密后可在宿主机添加受信账号。用户名由 1–64 个 ASCII 字母、数字、点、下划线或连字符组成，比较时忽略大小写。

```bash
podman compose exec microchat /tmp/microchat-server -debug add-user alice
```

增加第二个账号后自动进入多用户模式，所有登录都需填写用户名和口令。各账号使用自己的登录凭据，并共用同一实例的对话、渠道和工作区。

默认登录入口为 `/login`。root 可在「设置 → 安全」更改入口路径和未授权响应。未授权请求返回 `404`、`403` 或直接中止，反代可能将中止转换为 `502`。登录 Cookie 有效期为 30 天，「退出登录」只撤销当前登录。

升级时保留旧入口路径与响应方式，将单所有者口令迁给 `root`。历史 `enabled` 字段不再控制鉴权。如果旧部署依赖调试入口保护，应先在同一数据目录中设置 root 口令，再开放升级后的实例。

### 数据与容器

会话库、配置、背景和生图原图都在 `data/`。生图文件在 `data/images/`，可在「生图 → 图库」预览、下载或删除。请备份或迁移整个数据目录，另行指定的配置目录也要备份。只改源码用 `docker compose restart`，改镜像或依赖构建层用 `docker compose up -d --build`，改端口映射要重建容器。

本机开发可选启用容器源码监听：`MICROCHAT_WATCH_SOURCE=1 podman compose up -d`。入口检测到 bind 源码稳定变化后，会重建前后端并在原容器内重启；关闭监听用 `MICROCHAT_WATCH_SOURCE=0 podman compose up -d`。改这个环境变量需要重新创建容器，普通 `restart` 不会应用新的环境值。此模式使用容器内的 Go / Node 工具链及现有数据目录。

每个数据目录仅允许一个服务实例。服务运行期间独占 `data/microchat.lock`，另一个实例会报告启动冲突；进程退出自动释放。升级旧版时先停止原服务，旧版的 `microchat.pid` 不再用于接管。数据库迁移在打开库时由 `microchat.db.migrate.lock` 串行化；直操模式仍可并行打开 SQLite。

## 内置更新

点左栏品牌「MicroChat」，或进入「设置 → 更新」。版本区显示本地提交与远端分支关系；前端缓存区单独显示当前页面、服务器构建及 Service Worker 状态。

- **拉取并重启**走 `git pull --ff-only`，不自动合并或 stash。分叉时只在明确选择「变基并重启」后变基；失败不重启。Compose 的 `MICROCHAT_RESTART_FILE` 让入口脚本在容器内重新构建前后端；没有此配置的宿主二进制不能代为重启。
- 服务端更新完成后，已打开的网页会显示「新版本已就绪，5 秒后自动刷新」，倒计时结束后自动载入，无需点按钮。浏览器若暂停了后台标签页，恢复时会补查。关闭面板的「自动更新」只停止自动拉取，不影响网页跟随已部署版本。
