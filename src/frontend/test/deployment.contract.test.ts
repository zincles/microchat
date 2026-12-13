import { strict as assert } from "node:assert";
import { test } from "node:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { readSource, readFrontend, SOURCE_ROOT } from "./helpers/contractSource.ts";

// ── 域名部署：Host 闸门（2026-11-02）────────────────────────────
//
// 用户把服务放到 `tavern.zincles.cc` 后面（Cloudflare + 反代 + 密码），被 vite 直接挡了：
//
//   Blocked request. This host ("tavern.zincles.cc") is not allowed.
//
// vite 默认只放行 localhost 与各种 IP（防 DNS rebinding）。先前的修法是让域名走环境变量 ——
// 于是**每次换部署形态都要先撞一次 403、回来配一遍**。用户同日定案：「前端就不能不设域名限制吗」
// ⇒ **默认放行任何 Host**，想收窄才设名单。
//
// 三件事钉住：默认必须是放行的、名单仍然能收窄、两个 server 都要挂上。
test("vite：Host 默认不限制，设了名单才收窄", () => {
  const config = readFrontend("vite.config.ts");
  const body = config.replace(/\/\/[^\n]*/g, ""); // 先剥注释 —— 注释里全是这些词

  // ① 默认**放行**：名单为空时必须落到 `true`。
  //    这条正是用户要的：不设任何东西，域名部署就能用。
  assert.match(body, /allowedHosts:\s*allowedHosts\.length\s*\?\s*allowedHosts\s*:\s*true/,
    "默认不是'不限制任何 Host' —— 没设名单时域名部署还会 403");

  // ② 名单来自环境变量（不是写死域名，也不是塞进 config.json —— 那个文件后端会整体重写，
  //    塞进去的自定义键会在下一次改设置时悄悄消失）。
  assert.match(body, /process\.env\.MICROCHAT_ALLOWED_HOSTS/, "没读 MICROCHAT_ALLOWED_HOSTS");
  // podman-compose 未设置 `${VAR:-}` 时会把字面量塞进容器 —— 必须当空，否则 Host 闸门收窄成
  // 一个不存在的域名，域名部署全 403（2026-11-08 重建容器时实踩）。
  assert.match(body, /isEnvPlaceholder/, "没识别 podman-compose 留下的 ${...} 占位符");
  assert.ok(!/config\.json[\s\S]{0,200}allowed_hosts/.test(body),
    "把允许的 Host 塞进了 config.json —— 后端整体重写会把它抹掉");
  assert.ok(!/allowedHosts:\s*\[\s*"/.test(body), "值写死成了字面量数组");

  // ③ Vite 的 dev 与本地 preview 共用 Host 配置。
  for (const key of ["server:", "preview:"]) {
    const rule = body.slice(body.indexOf(key), body.indexOf("}", body.indexOf(key)));
    assert.match(rule, /\.\.\.hostGate/, `${key} 没挂上 Host 闸门`);
  }

  // ④ 生效值要打在日志里 —— 部署时"到底生效没有"不该靠猜（`podman logs` 能看见）。
  assert.match(body, /console\.log\(\s*`\[vite\] allowedHosts/, "没有把生效值打进日志");
});

// ── 容器里的后端必须绑 0.0.0.0（2026-11-02 实测修的）──────────────
//
// 后端默认绑 `127.0.0.1`（宿主机上那是唯一闸门）。但在**容器**里绑回环 ⇒ 宿主的端口发布
// 转发到容器 eth0，而那里没人听 ⇒ `127.0.0.1:8787:8787` 能连上却**永远没有应答**。
// 表现是"连得上、没响应"，比连不上更难查。
test("容器 entrypoint：后端绑 0.0.0.0，且端口在启动前就解析好", () => {
  const script = readFileSync(
    join(SOURCE_ROOT, "..", "..", "..", "docker", "entrypoint.sh"), "utf8");
  const body = script.replace(/^\s*#.*$/gm, ""); // 先剥注释

  // ① 必须是 `-addr "0.0.0.0:$PORT"` —— 绑回环的话发布出来也是死的。
  assert.match(body, /microchat-server\s+-addr\s+"0\.0\.0\.0:\$PORT"/,
    "后端没有以 -addr 0.0.0.0:$PORT 启动（容器里绑回环 ⇒ 宿主发布没应答）");

  // ② `$PORT` 必须在**起后端之前**算出来 —— 顺序反了就是 `-addr "0.0.0.0:"`（退化成默认地址）。
  const portAt = body.indexOf("PORT=${PORT:-8787}");
  const startAt = body.indexOf("-addr");
  assert.ok(portAt > 0, "没有 `PORT=${PORT:-8787}` 这个兜底");
  assert.ok(portAt < startAt, "端口在起后端之后才解析 —— 那时 $PORT 还是空的");
  // 依赖卷跨容器持久：只判断 vite 在不在会漏掉新插件（VPS 实踩 vite-plugin-vuetify）。
  // 旧镜像兼容：Dockerfile 已装 git，但早于这次改动的镜像不会因 restart 重建。
  assert.match(body, /apk add --no-cache git/, "没有旧镜像缺 git 的兜底安装");
  assert.match(body, /go build -buildvcs=false/, "go build 没关 VCS stamping（镜像缺 git 时会 128 起不来）");
  // 源码未变时跳过 Go / Vite 构建（2026-11-09）：两份哈希分开，只改一侧只重建一侧。
  assert.match(body, /GO_HASH_FILE|go_source_hash/, "没有后端源码哈希缓存");
  assert.match(body, /WEB_HASH_FILE|web_source_hash/, "没有前端源码哈希缓存");
  assert.match(body, /复用已有二进制/, "后端没有跳过构建的分支");
  assert.match(body, /复用已有 dist/, "前端没有跳过构建的分支");
  assert.match(body, /npm ci/, "entrypoint 没有安装前端依赖");
  assert.match(body, /\.microchat-lock/, "没有用 lock 哈希标记 installed 状态");
  assert.ok(!/\[ -d node_modules\/vite \] \|\| npm ci/.test(body),
    "还在用「vite 在就算装好了」的旧判据");
});

// ── 生产交付（2026-11-02：远端部署"响应慢"的静态侧）────────────────────────
test("静态产物缓存：哈希 assets immutable，入口/SW 仍 no-cache", () => {
  const vite = readFrontend("vite.config.ts");
  assert.match(vite, /assetCacheHeaders\(\)/, "vite 没挂缓存头插件");
  assert.match(vite, /max-age=31536000, immutable/, "哈希资源没有 immutable");
  assert.match(vite, /max-age=604800/, "字体没给一周缓存");
  assert.match(vite, /path\.startsWith\("\/fonts\/"\)/, "字体与哈希资源没分开");
});

test("PWA 安装事件与可见入口保持连接，不能无提示地移除安装能力", () => {
	const pwa = readSource("utils/pwa.ts");
	const pane = readSource("components/UpdatePane.vue");
	const bar = readSource("components/SessionBar.vue");
	assert.match(pwa, /beforeinstallprompt/, "没有捕获浏览器安装事件");
	assert.match(pwa, /appinstalled/, "安装完成后没有更新状态");
	assert.match(pwa, /promptPwaInstall/, "没有消费一次性安装提示");
	assert.match(pane, /安装到此设备/, "PWA 更新页没有一键安装入口");
	assert.match(pane, /Chrome 菜单[\s\S]*安装应用/, "没有告知 Chrome 内置安装路径");
	assert.match(pane, /HTTPS[\s\S]*局域网 IP/, "没有解释不安全来源为什么无法安装");
	assert.ok(!bar.includes("install-app"), "不应把安装入口塞回侧栏底部");
});

test("PWA 自动更新取得 registration，定期和回前台补查", () => {
  const pwa = readSource("utils/pwa.ts");
  const vite = readFrontend("vite.config.ts");
  assert.match(pwa, /onRegisteredSW/, "PWA 没有拿到 registration");
  assert.match(pwa, /onNeedReload/, "PWA 自动更新没有用 onNeedReload 抑制 reload");
  assert.match(vite, /registerType:\s*"autoUpdate"/, "PWA 没有自动更新 SW");
  assert.match(pwa, /UPDATE_CHECK_INTERVAL_MS/, "PWA 没有周期性更新检查");
  assert.match(pwa, /visibilitychange/, "PWA 回前台没有补查更新");
});

// 更新面板（2026-11-09）：显示当前提交；容器里一键 git pull --ff-only + 重启。
test("更新面板：显示提交 + 拉取并重启（由 entrypoint 接手）", () => {
  const bar = readSource("components/SessionBar.vue");
  const app = readSource("App.vue");
  const updateSrc = readSource("composables/useAppUpdate.ts");
  const pane = readSource("components/UpdatePane.vue");
  const upd = readSource("utils/update.ts");
  const client = readSource("api/client.ts");

  assert.match(bar, /class="brand"[\s\S]*?@click="\$emit\('open-update'\)"/, "品牌头没发出更新导航事件");
  const openUpdate = app.match(/@open-update="([^"]+)"/)?.[1] ?? "";
  assert.ok(openUpdate, "App 没有处理品牌更新事件");
  assert.match(openUpdate, /openManage\('update'\)/, "品牌更新事件没有导航到更新面板");
  assert.match(pane, /class="update-grid"/, "更新页没有压缩成版本/PWA 双卡");
  assert.match(pane, /class="update-version-grid"/, "本地/远端没有并排的版本网格");
  assert.match(pane, /当前本地版本/, "没有本地版本区块");
  assert.match(pane, /GitHub 最新版本/, "没有 GitHub 最新版本区块");
  assert.match(pane, /status\.remote_short/, "更新面板没显示 GitHub 最新提交");
  assert.match(pane, /status\.remote_subject/, "更新面板没显示 GitHub 最新提交说明");
  assert.match(pane, /status\.remote_commit === status\.commit/, "没有把当前提交和远端最新匹配");
  assert.match(pane, /remote_relation === 'ahead'/, "没有区分本地领先远端");
  assert.match(pane, /remote_relation === 'behind'/, "没有区分本地落后远端");
  assert.match(pane, /pullUpdate/, "更新面板没有拉取动作");
  assert.match(upd, /started_at !== baseline/, "重启后没有等新进程（会被旧进程骗过去）");
  assert.match(pane, /saveUpdateAutoCheck/, "更新面板没有自动检查开关");
  assert.match(pane, /update_auto_check|updateAutoCheckOn/, "自动检查开关没接偏好");
  assert.match(pane, /<VSwitch/, "自动检查不是 Vuetify 开关");
  const updateBar = readSource("components/UpdateBar.vue");
  assert.match(updateBar, /backend/, "顶部更新条不认识后端更新");
  assert.match(updateBar, /update-backend/, "顶部更新条没有更新前后端的动作");
  assert.match(updateSrc, /autoBackendUpdate/, "更新 composable 没有自动更新 GitHub");
  assert.match(updateSrc, /5 \* 60 \* 1000/, "自动更新不是每 5 分钟");
  assert.match(updateSrc, /status\.remote_relation !== "behind" && status\.remote_relation !== "diverged"/, "自动更新只接受已确认落后或启用自动变基的分叉");
  assert.match(updateSrc, /status\.remote_relation === "diverged" && !updateAutoRebaseOn\(\)/, "自动变基未默认受独立偏好限制");
  assert.match(app, /useAppUpdate\(\{ api, taskBoard, toast, askConfirm \}\)/, "App 没有把同一任务快照传给更新生命周期");
  assert.match(updateSrc, /hasActiveTasks\(taskBoard\.value\)/, "更新前没有等待任务看板空闲");
  assert.match(updateSrc, /board = await api\.tasks\(\)/, "更新前没有刷新任务看板");
  assert.match(updateSrc, /watch\(taskBoard/, "任务结束后没有唤醒等待中的自动更新");
  assert.match(updateSrc, /rebase \? await api\.rebaseUpdate\(\) : await api\.pullUpdate\(\)/, "自动变基没有调用变基 API");
  assert.match(pane, /update_auto_rebase|updateAutoRebaseOn/, "自动变基开关没有接持久化偏好");
  assert.match(pane, /自动变基（已确认分叉）/, "更新面板没有独立自动变基选项");
  assert.match(pane, /setting-auto-rebase/, "自动变基设置没有搜索锚点");
  assert.match(updateSrc, /if \(status\.dirty\)/, "自动更新未阻止有未提交修改时拉取");
  assert.match(updateSrc, /if \(!status\.restart_supported\)/, "自动更新未要求部署支持重启");
  assert.match(readSource("components/UpdatePane.vue"), /自动更新（每 5 分钟）/, "更新面板没有自动更新开关");
  assert.match(updateSrc, /addEventListener\("mc-update-auto-check", onAutoCheckChanged\)/, "更新 composable 没有接收自动检查开关事件");
  const autoCheckHandler = updateSrc.match(/function onAutoCheckChanged\(\)[\s\S]*?\n  \}/)?.[0] ?? "";
  assert.ok(autoCheckHandler, "更新 composable 没有自动检查开关处理器");
  assert.match(autoCheckHandler, /stopUpdatePolling\(\)/, "关闭自动检查时没有停止轮询");
  assert.match(autoCheckHandler, /startUpdatePolling\(\)/, "开启自动检查时没有启动轮询");
  assert.match(updateSrc, /removeEventListener\("mc-update-auto-check", onAutoCheckChanged\)/, "更新 composable 卸载时没有移除自动检查事件");
  assert.match(pane, /restart_supported/, "没区分容器部署与宿主二进制");
  assert.match(pane, /needsRebase/, "没识别分叉需要变基");
  assert.match(pane, /rebaseUpdate/, "没有变基动作");
  assert.match(pane, /pullAndRestart\(needsRebase\)/, "分叉时主按钮没切到变基");
  assert.match(pane, /变基并重启/, "界面没有「变基并重启」");
  assert.match(client, /getUpdateStatus: \(\) => call<UpdateStatus>\("GET", "\/update"\)/, "API 客户端没有 GET /update");
  assert.match(client, /pullUpdate: \(\) => call<UpdatePullResult>\("POST", "\/update\/pull"\)/, "API 客户端没有 POST /update/pull");
  assert.match(client, /rebaseUpdate: \(\) => call<UpdatePullResult>\("POST", "\/update\/rebase"\)/, "API 客户端没有 POST /update/rebase");
});

// 更新面板保留手动检查和故障恢复，正常部署由应用统一刷新。
test("更新面板：PWA 前端壳核对与恢复", () => {
  const pane = readSource("components/UpdatePane.vue");
  const pwa = readSource("utils/pwa.ts");
  const vite = readFrontend("vite.config.ts");

  assert.match(pane, /前端缓存（PWA）/, "更新面板里没有 PWA 区块");
  assert.match(pane, /__BUILD_ID__/, "没有读当前页面的构建身份");
  assert.match(pane, /fetchLatestBuild/, "没有读服务器上的 build.json");
  assert.match(pane, /checkPwaUpdate/, "没有手动检查 Service Worker 更新");
  assert.match(pane, /forceReloadPwa/, "没有强制重新加载的兜底");
  assert.match(pane, /Service Worker/, "没有显示 Service Worker 状态");
  assert.match(pwa, /getRegistration/, "没有读当前 Service Worker 注册");
  assert.match(pwa, /\.update\(\)/, "检查更新没有调用 registration.update()");
  assert.match(pwa, /waiting/, "没有识别等待切换的新版本");
  assert.match(pwa, /caches\.delete/, "强制重新加载没有清 Cache Storage");
  assert.match(vite, /buildInfoPlugin/, "Vite 没生成前端构建身份");
  assert.match(vite, /fileName:\s*"build\.json"/, "没有写出 dist/build.json");
  assert.match(vite, /__BUILD_ID__/, "构建身份没注入到 JS");
  assert.ok(!/globPatterns:\s*\[[^\]]*json/.test(vite), "build.json 不该进 Service Worker 预缓存");
});

test("PWA 安装图标的位图尺寸与 manifest 一致", () => {
  const dir = join(SOURCE_ROOT, "assets", "app-icons");
	const vite = readFrontend("vite.config.ts");
  const sizeOf = (name: string) => {
    const b = readFileSync(join(dir, name));
    assert.equal(b.toString("ascii", 1, 4), "PNG", `${name} 不是 PNG`);
    return { w: b.readUInt32BE(16), h: b.readUInt32BE(20) };
  };
  assert.deepEqual(sizeOf("pwa-192.png"), { w: 192, h: 192 });
  assert.deepEqual(sizeOf("pwa-512.png"), { w: 512, h: 512 });
  assert.deepEqual(sizeOf("pwa-maskable-512.png"), { w: 512, h: 512 });
  assert.deepEqual(sizeOf("apple-touch-icon.png"), { w: 180, h: 180 });
	assert.match(vite, /start_url:\s*"\."/, "manifest 缺少根启动地址");
	assert.match(vite, /display:\s*"standalone"/, "manifest 不是独立应用显示模式");
	assert.match(vite, /icons:\s*installIcons\.map/, "manifest 没登记生成的安装图标");
});
