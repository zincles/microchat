# 部署与更新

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

每个数据目录仅允许一个服务实例。服务运行期间独占 `data/microchat.lock`，另一个实例会报告启动冲突；进程退出自动释放。升级旧版时先停止原服务，旧版的 `microchat.pid` 不再用于接管。数据库迁移在打开库时由 `microchat.db.migrate.lock` 串行化；直操模式仍可并行打开 SQLite。

## 内置更新

点左栏品牌「MicroChat」，或进入「设置 → 更新」。版本区显示本地提交与远端分支关系；前端缓存区单独显示当前页面、服务器构建及 Service Worker 状态。

- **拉取并重启**走 `git pull --ff-only`，不自动合并或 stash。分叉时只在明确选择「变基并重启」后变基；失败不重启。Compose 的 `MICROCHAT_RESTART_FILE` 让入口脚本在容器内重新构建前后端；没有此配置的宿主二进制不能代为重启。
- 服务端更新完成后，已打开的网页会显示「新版本已就绪，5 秒后自动刷新」，倒计时结束后自动载入，无需点按钮。浏览器若暂停了后台标签页，恢复时会补查。关闭面板的「自动更新」只停止自动拉取，不影响网页跟随已部署版本。
