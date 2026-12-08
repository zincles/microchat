import { strict as assert } from "node:assert";
import { test } from "node:test";
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
import ts from "typescript";
import { parse } from "vue/compiler-sfc";
import { uuidv7 } from "../src/utils/ids.ts";
import { resetChrome, stepChrome } from "../src/utils/chrome.ts";
import { computeViewportFit } from "../src/utils/viewport.ts";
import { classifyAxis, pickDrag, dragProgress, resolveRelease } from "../src/utils/swipe.ts";
import { readSource, readBackend, readGlobalCss, SOURCE_ROOT } from "./helpers/contractSource.ts";

test("uuidv7：与后端同形（version 7 / variant / 毫秒序）", () => {
  const shape = /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
  const a = uuidv7(1000);
  const b = uuidv7(2000);
  assert.match(a, shape);
  assert.match(b, shape);
  assert.ok(a < b, "毫秒不同 ⇒ 字符串序仍按时间（v7 的全部意义）");
  assert.notEqual(uuidv7(7), uuidv7(7), "同毫秒靠随机位分开");
});

test("键盘拟合：高度取整、平移跟走；拿不到高或捏合缩放 ⇒ 不拟合（null）", () => {
  assert.deepEqual(computeViewportFit({ height: 512.7, offsetTop: 0, scale: 1 }), { h: 513, y: 0 });
  assert.deepEqual(computeViewportFit({ height: 512, offsetTop: 118.4, scale: 1 }), { h: 512, y: 118 });
  assert.deepEqual(computeViewportFit({ height: 512, offsetTop: -3, scale: 1 }), { h: 512, y: 0 });
  assert.equal(computeViewportFit({ height: 0 }), null);
  assert.equal(computeViewportFit({ height: 512, scale: 2 }), null);
  assert.equal(computeViewportFit({}), null);
});

test("跟手拖拽：轴向锁、拖哪扇、开度换算、松手吸附", () => {
  // 轴向锁：先到先得；纵向的手势整个放给浏览器
  assert.equal(classifyAxis(3, 2), null);
  assert.equal(classifyAxis(20, 5), "h");
  assert.equal(classifyAxis(5, 30), "v");
  // 拖哪扇：都没开朝哪拖哪扇；左开着只认往左（关回去）、右开着只认往右
  assert.deepEqual(pickDrag({ dx: 40, leftDrawer: true, rightDrawer: true, leftOpen: false, rightOpen: false }), { bar: "left", base: 0 });
  assert.deepEqual(pickDrag({ dx: -40, leftDrawer: true, rightDrawer: true, leftOpen: false, rightOpen: false }), { bar: "right", base: 0 });
  assert.deepEqual(pickDrag({ dx: -40, leftDrawer: true, rightDrawer: true, leftOpen: true, rightOpen: false }), { bar: "left", base: 1 });
  assert.equal(pickDrag({ dx: 40, leftDrawer: true, rightDrawer: true, leftOpen: true, rightOpen: false }), null);
  assert.deepEqual(pickDrag({ dx: 40, leftDrawer: true, rightDrawer: true, leftOpen: false, rightOpen: true }), { bar: "right", base: 1 });
  assert.equal(pickDrag({ dx: -40, leftDrawer: true, rightDrawer: true, leftOpen: false, rightOpen: true }), null);
  assert.equal(pickDrag({ dx: -40, leftDrawer: false, rightDrawer: false, leftOpen: false, rightOpen: false }), null); // 平板：不是抽屉就不接管
  // 开度：换算 + 夹在 0..1（跟手关时用 base=1 反向算）
  assert.equal(Math.round(dragProgress(0, 150, 300, "left") * 100), 50);
  assert.equal(Math.round(dragProgress(0, -150, 300, "right") * 100), 50);
  assert.equal(dragProgress(0, -50, 300, "left"), 0);
  assert.equal(dragProgress(0, 400, 300, "left"), 1);
  assert.equal(Math.round(dragProgress(1, -150, 300, "left") * 100), 50);
  assert.equal(dragProgress(1, 150, 300, "left"), 1);
  // 松手吸附：中点 + 两个方向的快甩（v 单位 = 开度/ms，真实手速量级 ~0.002-0.01）
  assert.equal(resolveRelease(0.55, 0), "open");      // 慢拖过中点
  assert.equal(resolveRelease(0.45, 0), "close");     // 慢拖不过中点
  assert.equal(resolveRelease(0.2, 0.004), "open");   // 快甩朝开（60px/30ms 量级）
  assert.equal(resolveRelease(0.8, -0.004), "close"); // 快甩朝关（对称规则；此前缺了它 ⇒ 关手势发涩）
  assert.equal(resolveRelease(0.2, 0.0005), "close"); // 慢慢挪到 20%：还不算开
  assert.equal(resolveRelease(0.97, -0.006), "open"); // 几乎没拖就恨恨一甩：按兵不动（p>1-flickAt，位置也没过中点）
  assert.equal(resolveRelease(0.05, 0.006), "close"); // 没动几步的光速点击式滑动不算
  assert.equal(classifyAxis(5, 2), null);             // 轴向锁现在 6px
  assert.equal(classifyAxis(7, 2), "h");
});

// 滚动隐藏上下栏（2026-10-17 用户定，触屏默认开）：进度与位移**成正比**、一次只藏一边、
// 反向要攒够 slop 才算换向（真手指的滚动是一串正负小步，不滤就抖出重影）。
// 证伪点：变成阈值开关（dy 小就不动）、两边一起藏、不夹上限（收成负数/超过整栏高）、到顶不展开。
test("滚动隐藏：往下看收顶栏、往回看收底栏，比例 1:1 且夹在 0..栏高", () => {
  const H = { headerH: 40, composerH: 64 };
  let s = resetChrome(500);
  // 往下看 12px ⇒ 顶栏收 12、底栏不动（本来就没收）
  s = stepChrome(s, { dy: 12, scrollTop: 512, ...H });
  assert.equal(s.top, 12);
  assert.equal(s.bottom, 0);
  // 再往下 100 ⇒ 顶栏到顶（40）、底栏仍是 0
  s = stepChrome(s, { dy: 100, scrollTop: 612, ...H });
  assert.equal(s.top, 40);
  assert.equal(s.bottom, 0);
  // 往回看 30 ⇒ 底栏收 30、顶栏退 30
  s = stepChrome(s, { dy: -30, scrollTop: 582, ...H });
  assert.equal(s.bottom, 30);
  assert.equal(s.top, 10);
  // 再往回 200 ⇒ 底栏封顶在栏高、顶栏退到 0
  s = stepChrome(s, { dy: -200, scrollTop: 382, ...H });
  assert.equal(s.bottom, 64);
  assert.equal(s.top, 0);
});

test("滚动隐藏：反向不足 slop 当抖动；上滑到顶全放回顶栏", () => {
  const H = { headerH: 40, composerH: 64 };
  let s = stepChrome(resetChrome(1000), { dy: 20, scrollTop: 1020, ...H }); // 往下看，收 20
  assert.equal(s.top, 20);
  // 反向 3px（< slop=6）⇒ 什么都不变（方向没换、量也没动）
  const jitter = stepChrome(s, { dy: -3, scrollTop: 1017, ...H });
  assert.equal(jitter.top, 20);
  assert.equal(jitter.bottom, 0);
  // 反向再来 5px（累计 8 ≥ slop）⇒ 真换向：底栏收、顶栏退
  const turned = stepChrome(jitter, { dy: -5, scrollTop: 1012, ...H });
  assert.equal(turned.dir, -1);
  assert.equal(turned.bottom, 5);
  assert.equal(turned.top, 15);
  // 滚回顶部 ⇒ 顶栏立刻展开（底栏按位移逐步退，不"啪"）
  const atTop = stepChrome(turned, { dy: -1012, scrollTop: 0, ...H });
  assert.equal(atTop.top, 0);
  assert.equal(atTop.bottom, 0);
});

test("滚动隐藏：直接跟随滚动帧且局部更新控件", () => {
  const css = readGlobalCss();
  const chrome = readSource("composables/useChrome.ts");
  assert.match(css, /#chat-controls, #composer, \.latest-jump \{ transition: none; \}/, "滚动位移又被 CSS transition 延迟");
  assert.ok(!/#chat-controls > #sidebar-open\s*\{[^}]*translateY\(var\(--chrome-top/.test(css), "侧栏按钮仍在反向补偿，滚动时不会跟模型选择器一起移动");
  assert.match(chrome, /getElementById\("chat-controls"\)\?\.style\.setProperty\("--chrome-top"/, "顶栏位移变量没有局部更新");
  assert.ok(!/document\.documentElement\.style/.test(chrome), "滚动变量仍写到根节点，导致整页样式失效");
});

// 2026-11-01 的两个删除：死接口与死字段不许长回来。
test("过时的东西不回来：outgoing 墓碑、debug/last-payload、config.version、telegram", () => {
  const server = readBackend("internal/server/server.go");
  const cfg = readBackend("internal/config/config.go");

  // ① `GET /sessions/{id}/outgoing` 是 410 墓碑（真请求问 POST 那条），删了
  assert.ok(!server.includes('GET /api/v1/sessions/{session_id}/outgoing'), "outgoing 的 410 墓碑接口还在");
  // ② `GET /debug/last-payload` 前端与 TUI 都没有入口，删了
  assert.ok(!server.includes("/debug/last-payload"), "debug/last-payload 还在（没有调用方）");
  // ③ `telegram` 那一段（TG bot 随 TUI 一起砍）
  assert.ok(!server.includes("/config/telegram"), "TG 配置接口还在");
  assert.ok(!cfg.includes("TelegramConfig"), "config.go 里还有 TelegramConfig");
  // ④ `version` 从没人读过
  assert.ok(!/\bVersion\s+int\s+`json:"version"`/.test(cfg), "config.go 里还有那个没人读的 version 字段");
});

// ── 回到前台要自己对齐（2026-11-01 用户定）──────────────────────────
//
// 用户原话：「假设，我发送了消息，llm要一分钟才能返回结果。此时我切换到其他网页。然后2min后
// 回来。此时，我必须打开别的对话再回到当前会话才能刷新结果。这尤其常见于安卓浏览器里。」
//
// 为什么非做不可：**后台标签页的计时器会被节流甚至冻住**（安卓内存紧时直接丢页面）——
// 本地那个轮询循环要么卡在很久以前那一拍、要么已经因为一次网络错退出。
// 唯一可信的是后端，所以回来就问一句"现在什么相位"。
test("回到前台会跟后端对齐（三条事件都接）", () => {
  const app = readSource("App.vue");

  const liveSync = readSource("composables/useLiveSync.ts");
  const lifecycleEvents = [
    { target: "document", event: "visibilitychange", handler: "onVisibilityChange" },
    { target: "window", event: "focus", handler: "foreground" },
    { target: "window", event: "pageshow", handler: "foreground" },
  ];
  for (const { target, event, handler } of lifecycleEvents) {
    assert.match(liveSync, new RegExp(`${target}\\.addEventListener\\("${event}", ${handler}\\)`), `useLiveSync 没接 ${event}`);
    assert.match(liveSync, new RegExp(`${target}\\.removeEventListener\\("${event}", ${handler}\\)`), `useLiveSync 没卸 ${event}`);
  }
  assert.match(app, /useLiveSync\(\{/, "App 没有安装 live sync");
  assert.match(app, /onForeground:[^\n]*\(hadHiddenChanges: boolean\)\s*=>\s*\{[\s\S]*?resyncOnForeground/, "App 没把前台恢复接到会话同步");

  const resync = app.match(/async function resyncOnForeground\([^)]*\)\s*\{[\s\S]*?\n\}/);
  assert.ok(resync, "找不到 resyncOnForeground");
  const body = resync[0];

  // ② **还在跑就只接轮询、不许重拉消息列** —— 重拉会把正在流的那个气泡换成库里的，
  //    等于把活人从屏幕上抹掉。
  assert.match(body, /st\.phase === "pending" \|\| st\.phase === "streaming"/,
    "resync 没区分'还在跑'");
  const running = body.slice(body.indexOf('st.phase === "pending"'), body.indexOf('const wasStreaming'));
  assert.ok(!/reloadWindow/.test(running), "还在跑的时候重拉了消息列 —— 会把正在流的回复抹掉");

  // ③ 已经落地 ⇒ 对齐（消息列 + 状态 + 占用 + 重摇）。
  assert.match(body, /refreshContext\(mySession\)/, "落地之后没更新当前会话的上下文");
  assert.ok(!/outgoingPreview\(sessionID/.test(body), "聊天界面的前台对齐还在无条件拉 /outgoing");
  assert.match(body, /refreshStatusline\(/, "落地之后没刷状态行（上下文占用就在那儿）");


  // ⑤ 连发事件要合并（切回来时三条常常一串来）。
  assert.match(body, /resyncing \|\| now - lastResyncAt < 300/, "连发的三条事件没有合并");
});

// 左栏面板与主题循环键（2026-11-09 用户定）。
test("左栏：对话与生图分面板；主题三态按钮在品牌与收起键之间", () => {
  const bar = readSource("components/SessionBar.vue");
  assert.match(bar, /id="theme-toggle"/, "左栏没有主题按钮");
  assert.match(bar, /THEME_IDS/, "主题按钮没读唯一权威的主题清单");
  assert.match(bar, /ICONS\.sun[\s\S]*ICONS\.moon[\s\S]*ICONS\.themeAuto/, "主题按钮缺三态图标");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(css, /#sessions-bar \.theme-toggle \{[^}]*background:\s*none/, "主题按钮不该有背景");
  const brandAt = bar.indexOf('class="brand"');
  const themeAt = bar.indexOf('id="theme-toggle"');
  const toggleAt = bar.indexOf('id="toggle-left"');
  assert.ok(brandAt < themeAt && themeAt < toggleAt, "主题按钮不在品牌右侧、收起键左侧");
  assert.match(bar, /v-if="mode === 'chat'"[\s\S]*id="session-list"/, "对话列表没有只在对话面板显示");
  assert.match(bar, /v-else-if="mode === 'image'"[\s\S]*生图/, "没有生图面板");
  assert.match(bar, /mode\.value === "image" \? "新绘图任务"/, "生图模式的新建按钮文案没变");
});

// 2026-11-11 用户定：左上角品牌标志可点击，跳到更新面板；更新页底部介绍项目与作者。
test("品牌标志可点击跳更新；更新页底部有项目介绍与 GitHub 链接", () => {
  const bar = readSource("components/SessionBar.vue");
  const app = readSource("App.vue");
  const updateSrc = readSource("composables/useAppUpdate.ts");
  const pane = readSource("components/UpdatePane.vue");
  assert.match(bar, /<button[\s\S]*class="brand"[\s\S]*@click="\$emit\('open-update'\)"/, "品牌标志没有触发更新导航事件");
  const openUpdate = app.match(/@open-update="([^"]+)"/)?.[1] ?? "";
  assert.ok(openUpdate, "App 没有处理品牌更新事件");
  assert.match(openUpdate, /openManage\('update'\)/, "品牌更新事件没有导航到更新面板");
  assert.match(pane, /关于 MicroChat/, "更新页没有项目介绍");
  assert.match(pane, /Zincles/, "没有作者 Zincles");
  assert.match(pane, /DeepSeekV4\.1Flash/, "没有作者 DeepSeekV4.1Flash");
  assert.ok(!/DeepSeekV4\.1Flash（你）/.test(pane), "作者后面不该再带（你）");
  assert.match(pane, /https:\/\/github\.com\/zincles\/microchat/, "没有 GitHub 链接");
});

// 2026-11-07 用户定：左栏用 Vuetify 原生 VNavigationDrawer；VApp 只作 layout provider。
test("左栏：VApp + VNavigationDrawer（桌面是布局列，手机打开时推开聊天）", () => {
  const app = readSource("App.vue");
  const bar = readSource("components/SessionBar.vue");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(app, /<VApp>/, "App 根不是 VApp");
  assert.match(bar, /<VNavigationDrawer[^>]*id="sessions-bar"/, "左栏不是 VNavigationDrawer");
  assert.match(app, /<SessionBar[\s\S]*?:collapsed="leftHidden"/, "左栏 collapsed 没跟响应式 leftHidden 绑定");
  assert.match(bar, /:class="\{ collapsed: props\.collapsed \}"/, "VNavigationDrawer 自己没绑 collapsed（外部 classList 会被重渲染抹掉）");
  assert.match(bar, /:model-value="true"[^>]*permanent/, "左栏没有 permanent");
  assert.match(bar, /:scrim="false"/, "Vuetify 遮罩会接管点击");
  assert.match(css, /#sessions-bar\.v-navigation-drawer \{[^}]*position:\s*relative !important/, "桌面抽屉没变成布局列");
  assert.match(css, /#sessions-bar > \.v-navigation-drawer__content \{[^}]*display:\s*flex[^}]*flex-direction:\s*column/, "抽屉内容没接上旧 flex 布局");
  assert.match(css, /#sessions-bar\.collapsed \{[^}]*translateX\(-102%\) !important/, "移动端收起没有滑出（被 inline transform 压住）");
  assert.match(app, /leftHidden \|\| leftDrawerMode/, "移动端打开时主聊天按钮随面板状态消失");
});

// 组件可达性 / 类型洁癖：这两条都是“不会报错、只会慢慢长回来”的腐烂。
// 被废弃的整棵子树仍然互相 import 时，引用计数看着都活着；只有从入口做可达性才算得出来。
test("组件树从 main.ts 可达：没有孤立的 .vue 子树；components/ 只放 .vue", () => {
  const root = SOURCE_ROOT;
  const entry = join(root, "main.ts");
  const reachable = new Set<string>();
  const pending = [entry];
  while (pending.length) {
    const file = pending.pop();
    if (!file || reachable.has(file)) continue;
    reachable.add(file);
    const text = readFileSync(file, "utf8");
    const descriptor = file.endsWith(".vue") ? parse(text, { filename: file }).descriptor : null;
    const code = descriptor ? [descriptor.script?.content, descriptor.scriptSetup?.content].join("\n") : text;
    for (const item of ts.preProcessFile(code).importedFiles) {
      if (!item.fileName.startsWith(".")) continue;
      const base = join(file, "..", item.fileName);
      const dependency = [base, base + ".ts", base + ".vue", base + ".js", join(base, "index.ts")]
        .find((candidate) => statSync(candidate, { throwIfNoEntry: false })?.isFile());
      if (dependency && !reachable.has(dependency)) pending.push(dependency);
    }
  }
  const components = readdirSync(join(root, "components"), { recursive: true })
    .map(String)
    .filter((name) => name.endsWith(".vue"));
  assert.ok(components.length > 0, "没有扫描到任何组件");
  for (const name of components) {
    assert.ok(reachable.has(join(root, "components", name)), `孤立组件（从 main.ts 不可达）：components/${name}`);
  }
  const nonVue = readdirSync(join(root, "components"), { recursive: true })
    .map(String)
    .filter((name) => !name.endsWith(".vue"));
  assert.deepEqual(nonVue, [], "components/ 里混入了非 .vue 文件");
});

test("源码里没有显式 any（类型严格约束不能靠人记得）", () => {
  const files = readdirSync(SOURCE_ROOT, { recursive: true })
    .map(String)
    .filter((name) => name.endsWith(".ts") || name.endsWith(".vue"));
  for (const name of files) {
    const text = readFileSync(join(SOURCE_ROOT, name), "utf8");
    // 只看 TS 的 any 类型；端口类型的字符串值 "any" 不是类型逃逸。
    assert.ok(!/(:\s*any\b|<\s*any\s*>|as\s+any\b|=\s*any\b|\bany\s*\[\])/.test(text), `还有显式 any：${name}`);
  }
});
