import { strict as assert } from "node:assert";
import { test } from "node:test";
import { existsSync } from "node:fs";
import { join } from "node:path";
import { DEFAULT_API_URL } from "../src/api/client.ts";
import { searchSettings } from "../src/utils/settingsCatalog.ts";
import {
  wantsSend,
  themePref,
  normalizeTheme,
  apiBase,
  defaultApiBase,
  apiBaseCandidates,
  THEME_IDS,
  DEFAULT_THEME,
  DEFAULT_SEND,
  SEND_OPTIONS,
  normalizeTextScale,
  TEXT_SCALE_MIN,
  TEXT_SCALE_MAX,
  DEFAULT_TEXT_SCALE,
} from "../src/utils/prefs.ts";
import { appThemes, resolveThemeName } from "../src/plugins/themePalettes.ts";
import { describeBackground, backgroundCssUrl } from "../src/utils/background.ts";
import { componentTag, readSource, readBackend, readGlobalCss, SOURCE_ROOT } from "./helpers/contractSource.ts";
import { installBrowser } from "./helpers/browser.ts";

// 输入栏形态（2026-10-20 加、2026-11-04 用户要求**整体删除**）：
// 不再有「浮动 / 贴底」二选一，也不再往根节点挂 `data-composer`。
test("输入栏只有一种布局：composer_style / data-composer 已删", () => {
  const prefs = readSource("utils/prefs.ts");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const app = readSource("App.vue");
  const pane = readSource("components/AppearancePane.vue");
  const backend = readBackend("internal/config/prefs.go");
  for (const [name, text] of [["prefs.js", prefs], ["main.css", css], ["App.vue", app], ["AppearancePane", pane], ["prefs.go", backend]]) {
    assert.ok(!/composer_style|composerStyle|data-composer|DEFAULT_COMPOSER/.test(text), `${name} 还留着输入栏形态`);
  }
  assert.ok(!pane.includes("输入框样式"), "设置里还有「输入框样式」");
});

// 背景图的地址怎么拼（2026-11-01 改口径后**唯一**值得钉的地方）：
//   - `url` 型 = 用户填的外部地址，原样用；
//   - `file` 型 = 服务器上那张，拼到我们自己的端点，并带 `v=` 破缓存
//     —— 图换了但路径不变，只有版本号能让浏览器重取（后端 `getBackground` 的 ETag 配套）。
// 从前这里测的是"localStorage 里的坏 JSON 当没设"，那条存储层没了，测试跟着换。
test("背景图地址：url 原样、file 拼端点且带版本号破缓存", (t) => {
  installBrowser(t);
  assert.equal(backgroundCssUrl(null), "");
  assert.equal(backgroundCssUrl({ kind: "url", value: "https://example.com/a.png" }),
    "https://example.com/a.png");
  const fileUrl = backgroundCssUrl({ kind: "file", version: "abc123" });
  assert.ok(fileUrl.endsWith("/config/prefs/background?v=abc123"), fileUrl);
  // 坏 kind（既不 url 也不 file）当没设 —— 别拼出一个指向不知道哪儿的地址。
  // @ts-expect-error 验证服务器返回合同外 kind 时的回退。
  assert.equal(backgroundCssUrl({ kind: "nope", value: "x" }), "");
});

test("背景图标注：未设 / URL 截断 / 上传带尺寸", () => {
  assert.equal(describeBackground(null), "未设置（纯色背景）");
  const long = "https://example.com/" + "x".repeat(80);
  assert.ok(describeBackground({ kind: "url", value: long }).includes("…"));
  const txt = describeBackground({ kind: "file", width: 1920, height: 1080 });
  assert.ok(txt.includes("1920×1080"), txt);
});

test("偏好读取使用缓存及默认值，旧散键只参与迁移", async (t) => {
  const { window } = installBrowser(t);
  const storage = window.localStorage;
  storage.setItem("mc_theme", "light");
  storage.setItem("mc_api", "http://elsewhere/api/v1");
  const prefsUrl = new URL("../src/utils/prefs.ts?contract-defaults", import.meta.url);
  const prefs: typeof import("../src/utils/prefs.ts") = await import(prefsUrl.href);
  assert.equal(prefs.themePref(), DEFAULT_THEME);
  assert.equal(prefs.sendMode(), DEFAULT_SEND);
  assert.equal(prefs.apiBase(), "http://elsewhere/api/v1");
  storage.setItem("mc_theme", "");
  assert.equal(prefs.themePref(), DEFAULT_THEME);
});

test("发送键判定：裸回车、Shift/Ctrl/Alt 回车与按钮模式互斥", (t) => {
	const { window } = installBrowser(t);
	const e = (modifiers: KeyboardEventInit = {}) => new window.KeyboardEvent("keydown", { key: "Enter", ...modifiers });
	assert.equal(wantsSend(e()), true);
	assert.equal(wantsSend(e({ shiftKey: true })), false);
	assert.equal(wantsSend(e({ shiftKey: true }), "shift-enter"), true);
	assert.equal(wantsSend(e({ ctrlKey: true }), "ctrl-enter"), true);
	assert.equal(wantsSend(e({ altKey: true }), "alt-enter"), true);
	for (const [mode, chosen, other] of [
		["shift-enter", { shiftKey: true }, { shiftKey: true, altKey: true }],
		["ctrl-enter", { ctrlKey: true }, { ctrlKey: true, shiftKey: true }],
		["alt-enter", { altKey: true }, { altKey: true, ctrlKey: true }],
	] as const) {
		assert.equal(wantsSend(e(chosen), mode), true);
		assert.equal(wantsSend(e(other), mode), false);
		assert.equal(wantsSend(e({ ...chosen, metaKey: true }), mode), false);
	}
	assert.equal(wantsSend(e(), "shift-enter"), false);
	assert.equal(wantsSend(e(), "button"), false);
});

test("默认后端地址跟着页面走：hostname:8787；IPv6 套方括号；存过的最优先；候选同源在前", (t) => {
  const page = { hostname: "", origin: "null" };
  const { window } = installBrowser(t, { globals: { location: page } });
  assert.equal(defaultApiBase(), DEFAULT_API_URL);
  Object.assign(page, { hostname: "192.168.0.110", origin: "http://192.168.0.110:8788" });
  assert.equal(defaultApiBase(), "http://192.168.0.110:8787/api/v1");
  assert.equal(apiBase(), "http://192.168.0.110:8787/api/v1"); // 没存过 ⇒ 用推导值
  // 候选：**同源第一**（vite 代理把 /api 转给后端 ⇒ 单容器部署零配置直进），推导值兜底。
  assert.deepEqual(apiBaseCandidates(), ["http://192.168.0.110:8788/api/v1", "http://192.168.0.110:8787/api/v1"]);
  Object.assign(page, { hostname: "::1", origin: "http://[::1]:8788" });
  assert.equal(defaultApiBase(), "http://[::1]:8787/api/v1");
  assert.deepEqual(apiBaseCandidates(), ["http://[::1]:8788/api/v1", "http://[::1]:8787/api/v1"]);
  window.localStorage.setItem("mc_api", "http://box:9999/api/v1");
  assert.equal(apiBase(), "http://box:9999/api/v1"); // 存过 ⇒ 只认存的
  assert.deepEqual(apiBaseCandidates(), ["http://box:9999/api/v1"]);
});

test("主题：风格和亮暗独立，只有自动模式跟随系统", () => {
  for (const [style, light, dark] of [["md3", "light", "dark"], ["miuix", "miuix-light", "miuix-dark"]] as const) {
    assert.equal(resolveThemeName(style, "light", true), light);
    assert.equal(resolveThemeName(style, "dark", false), dark);
    assert.equal(resolveThemeName(style, "auto", false), light);
    assert.equal(resolveThemeName(style, "auto", true), dark);
    assert.equal(appThemes[light].dark, false);
    assert.equal(appThemes[dark].dark, true);
  }
});

test("新安装默认使用 Miuix，前后端首帧保持一致", () => {
  const frontend = readSource("utils/prefs.ts");
  const backend = readBackend("internal/config/prefs.go");
  assert.match(frontend, /const DEFAULT_THEME_STYLE: ThemeStyle = "miuix"/);
  assert.match(backend, /const defaultThemeStyle = "miuix"/);
});

test("外观缩放：拖动只改草稿，点保存缩放才应用", () => {
  const pane = readSource("components/AppearancePane.vue");
  assert.match(pane, /scaleDirty/, "没有未保存状态");
  assert.match(pane, /function onScaleInput[\s\S]{0,220}scaleDirty\.value = true/, "拖动没有只改草稿");
  assert.match(pane, /function saveScale[\s\S]{0,220}saveTextScale\(textScale\.value\)/, "没有保存缩放动作");
  assert.match(pane, /:disabled="!scaleDirty"[\s\S]*保存缩放/, "保存缩放按钮没接未保存状态");
  assert.match(pane, /@click="saveScale"/, "保存缩放按钮没动作");
  assert.ok(!/function onScaleInput[\s\S]{0,220}saveTextScale/.test(pane), "拖动仍然立即保存/应用");
  assert.ok(!/flushPrefs/.test(pane), "缩放还保留松手立即落盘");
});

test("设置搜索：俗称定位到具体字段，Markdown 分项沿用服务器清单", () => {
  const markdown = [{ id: "mermaid", name: "流程图" }];
  for (const [query, page, anchor] of [
    ["回车", "appearance", "send-mode"], ["字号", "appearance", "scale"],
    ["Miuix", "appearance", "theme-style"], ["跟随系统", "appearance", "theme"],
    ["消息格式", "appearance", "markdown-enabled"], ["聊天背景", "appearance", "background"],
    ["侧栏功能", "features", "features"], ["输入时预览", "appearance", "input-preview"],
    ["液态玻璃", "appearance", "liquid-glass"],
    ["新建渠道", "provider", "provider-create"], ["管理渠道", "provider", "provider-list"],
    ["用量与性能", "server", undefined],
    ["默认智能体", "chat", "default-agent"], ["自动压缩", "chat", "auto-compact"],
    ["标题模型", "chat", "title-model"], ["ＭＥＲＭＡＩＤ", "appearance", "markdown-mermaid"], ["Alt", "appearance", "send-mode"],
    ["历史思考", "provider", "global-model-rules"], ["品牌图标", "update", "brand-icon"], ["自动变基", "update", "auto-rebase"],
  ] as const) {
    const hit = searchSettings(query, markdown)[0];
    assert.equal(hit?.page, page, query);
    assert.equal(hit?.anchor, anchor, query);
  }
  assert.deepEqual(searchSettings("mermaid", []), []);
});

test("外观页：发送键 / 预演 / 命令菜单三格都在（搬用户视图时丢过）", () => {
  const vue = readSource("components/AppearancePane.vue");
  // 发送方式的选项值必须与 `prefs.ts` 的 `wantsSend` 判定完全一致。
  assert.match(vue, /<VSelect[^>]*:model-value="send"[^>]*:items="sendOptions"/, "没找到发送方式 VSelect —— 入口又丢了");
  assert.deepEqual(SEND_OPTIONS.map(option => option.value), ["enter", "shift-enter", "ctrl-enter", "alt-enter", "button"], "发送方式选项与 wantsSend 对不上");

  assert.match(vue, /:model-value="preview"/, "「输入时预演载荷」开关没了");
  assert.match(vue, /:model-value="cmdMenu"/, "「命令菜单」开关没了");

  // 开关必须"先赋值、再存"：`v-model + @update:model-value="persist"` 两个监听同挂 update 时，
  // 显式那个可能先跑 ⇒ 存的是旧值（实测：界面 on、服务端 off）。
  for (const fn of ["setPreview", "setCmdMenu", "setChromeHide", "setMdEnabled"]) {
    assert.match(vue, new RegExp(`function ${fn}\\(v[^)]*\\)`), `${fn} 不存在（又会存成旧值）`);
  }
  assert.ok(!/v-model="(preview|cmdMenu|chromeHide|mdEnabled)"[^>]*@update:model-value="persist/.test(vue),
    "开关又用回了 v-model + @update:model-value=\"persist\"（会存旧值）");

  // 三格都必须落盘（`persist` 是唯一出口）。
  for (const fn of ["saveSendMode", "savePreview", "saveCommandMenu"]) {
    assert.match(vue, new RegExp(`${fn}\\(`), `${fn} 没有接到设置项`);
  }
});

test("主题：删掉的老 id 都能搬到现存的一档（不许让人主题凭空变样）", () => {
  // 这些 id 曾经写进过别人的 localStorage。删主题时如果只删 CSS 规则，他们匹配不到任何规则
  // ⇒ 页面退回默认配色，用户看到的是"我的主题自己变了"。
  const LEGACY = ["graphite", "deepseek", "midnight", "wine", "forest", "paper", "breeze", "breeze-dark"];
  for (const id of LEGACY) {
    const moved = normalizeTheme(id);
    assert.ok(THEME_IDS.includes(moved), `老主题「${id}」被搬到了「${moved}」，那不是一个现存的主题`);
    assert.notEqual(moved, undefined);
  }
  // 深夜蓝/酒红/森绿都是深色 ⇒ 归暗色；日间白 ⇒ 亮色；Breeze Dark ⇒ Breeze。钉住这几条映射。
  assert.equal(normalizeTheme("midnight"), "dark");
  assert.equal(normalizeTheme("paper"), "light");
  assert.equal(normalizeTheme("breeze"), "light");
  assert.equal(normalizeTheme("breeze-dark"), "dark");
  // 认不出的（含老版本的"跟随系统"空串）⇒ 默认，不再摘掉 data-theme。
  for (const junk of ["", null, undefined, "随便填的", "Dark"]) {
    assert.equal(normalizeTheme(junk), DEFAULT_THEME);
  }
});

// —— 界面缩放（2026-10-28，照 OpenWebUI 的 UI Scale）——
// 证伪点：① 认不出的值把字号弄成 0 / NaN（整页缩没了）；② 超出范围的滑杆值原样落盘
// （下次开机字号离谱，用户不知道怎么退回去）；③ 浮点尾数让同一档存成两个值；
// ④ 滑杆范围与 CSS 兜底对不上（拖到 85% 却按 100% 画）。
test("界面缩放：夹到范围内、对齐 5%、坏值回落 100%", () => {
  assert.equal(DEFAULT_TEXT_SCALE, 1);
  // 没设过 / 认不出的 ⇒ 100%（不是 0，也不能是 NaN —— 那会把 body 字号算成 0px）
  for (const junk of [null, undefined, "", "abc", 0, -1, NaN, Infinity]) {
    assert.equal(normalizeTextScale(junk), 1, `坏值 ${String(junk)} 该回落 100%`);
  }
  // 超范围往回收：滑杆给不出 5 倍，但 localStorage 什么都能塞
  assert.equal(normalizeTextScale(9), TEXT_SCALE_MAX);
  assert.equal(normalizeTextScale(0.1), TEXT_SCALE_MIN);
  // 对齐到 5%：0.87 不是滑杆上的格 ⇒ 落到最近的 0.85
  assert.equal(normalizeTextScale(0.87), 0.85);
  assert.equal(normalizeTextScale(1.02), 1);
  // 二进制尾数（17 * 0.05 = 0.8500000000000001）不许漏到 localStorage 里
  const s = String(normalizeTextScale(TEXT_SCALE_MIN));
  assert.ok(s.length <= 4, `存下来的值太长：${s}`);
});

// 设置界面清理（2026-10-28 用户：「有没有无用选项？ 比如说 那个后端地址？」）。
//
// 「连接」页那一整页被删掉了：单容器部署里浏览器**永远同源**（vite 把 /api 代理给后端）、
// 地址由启动自检自动探出来（`apiBaseCandidates()`），连不上时门板会自己弹出来让人填。
// 更要紧的是它那个「保存」按钮绑的 `saveNet` 在重构时丢了 —— 点下去直接抛错。
// 这条钉的是"它不再回来"：留着只会让人以为"我得自己配点什么"。
test("设置：没有「连接」页，也没有绑不存在的 saveNet", () => {
  const settings = readSource("components/SettingsModal.vue");
  assert.ok(!settings.includes('id="panel-net"'), "「连接」页又回来了 —— 单容器部署里它没有用处");
  assert.ok(!/\btab === "net"/.test(settings), "还有指向 net 那一页的分区");
  // 绑一个不存在的函数 = 点下去必抛错（浏览器里是 ReferenceError，控制台才看得见）
  assert.ok(!/saveNet\b/.test(settings), "还在绑 saveNet（那个函数已经不存在了）");
  assert.ok(!/直接改地址|API 地址/.test(settings), "设置里又开始让人手填后端地址了");
});

// 设置 → 外观改完，聊天壳上的活开关要立刻跟上。
//
// 2026-11-01：外观区从用户视图搬进设置时，`onPrefsSaved` 搬过来了、模板上的
// `@prefs-saved` 却漏了 —— 函数定义了没人调，命令菜单那颗 ☰ 要刷新页面才变。
// 这类"定义了但没人用"的错 SSR 冒烟抓不到（它不报错），只能正面钉住。
test("设置 → 外观改完，聊天壳上的活开关跟手（@prefs-saved 接上）", () => {
  const app = readSource("App.vue");
  const modal = readSource("components/SettingsModal.vue");
  const pane = readSource("components/AppearancePane.vue");

  assert.match(pane, /emit\("prefs-saved"\)/, "AppearancePane 改完没发 prefs-saved");
  assert.match(modal, /<AppearancePane[^>]*@prefs-saved=/, "SettingsModal 没把 AppearancePane 的 prefs-saved 转发出来");
  assert.match(componentTag(app, "SettingsModal"), /@prefs-saved="[^"]+"/,
    "App 没接 SettingsModal 的 prefs-saved（改外观后聊天壳不跟手）");
  assert.match(componentTag(app, "Composer"), /:menu-on="[^"]+"/, "聊天壳没有把命令菜单偏好传给输入栏");
});

test("设置页 MD3：字段、表格与开关沿用主题", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(css, /\.settings-cols \.panel \.field, \.settings-cols \.panel \.row \{[^}]*var\(--md-outline-variant\)/, "设置行分隔线不是 outline-variant");
  assert.match(css, /#settings-view \.field > span \{[^}]*var\(--md-on-surface-variant\)/, "字段标签不是 on-surface-variant");
  assert.match(css, /#settings-view \.plist th[^{]*\{[^}]*var\(--md-on-surface-variant\)/, "表头不是 on-surface-variant");
  assert.match(css, /\.settings-cols \.panel table\.plist \{[^}]*var\(--md-surface-container-low\)/, "表格不是 MD3 容器");
  const vuetify = readSource("plugins/vuetify.ts");
  assert.match(vuetify, /VSwitch:\s*\{\s*inset:\s*"material"\s*\}/, "全站开关必须走 Vuetify MD3 Material treatment");
});

test("设置移动端：表格行变卡片，字段标签来自 data-label", () => {
  const settings = readSource("components/SettingsModal.vue");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  for (const label of ["文件", "导入时间"]) {
    assert.ok(settings.includes(`data-label="${label}"`), `设置表格缺移动端字段标签：${label}`);
  }
  assert.match(css, /@media \(max-width: 700px\) \{[\s\S]*#settings-view \.v-table\.plist thead \{ display: none !important; \}/,
    "手机上没有隐藏表头");
  assert.match(css, /#settings-view \.v-table\.plist td::before \{ content: attr\(data-label\)/,
    "手机上的卡片字段没有用 data-label 生成标签");
  assert.match(css, /#settings-view \.v-table\.plist tr \{[^}]*border-radius:\s*var\(--md-shape-md\)/,
    "手机上的表格行不是卡片");
});

// 设置界面控件（2026-11-06 用户定）：可见按钮/下拉/多行输入全部 Vuetify；
// 只允许保留隐藏的 file input（原生文件框的触发器是 VBtn）。
test("设置界面：可见控件全部 Vuetify，旧 ToggleSwitch/TabBar 已删", () => {
  const files = ["SettingsModal", "BuiltinAgentsPanel", "AgentEditor", "ProviderEditor", "SegmentEditor", "SegmentList", "AppearancePane", "SessionSettings", "SessionManagementPane"];
  for (const f of files) {
    const code = readSource(`components/${f}.vue`)
      .replace(/<!--[\s\S]*?-->/g, "")
      .replace(/<input\b[^>]*type="file"[^>]*>/g, "");
    assert.ok(!/<button\b/.test(code), `${f}.vue 还有原生 button`);
    assert.ok(!/<select\b/.test(code), `${f}.vue 还有原生 select`);
    assert.ok(!/<textarea\b/.test(code), `${f}.vue 还有原生 textarea`);
    assert.ok(!/<input\b/.test(code), `${f}.vue 还有可见的原生 input`);
  }
  assert.ok(!existsSync(join(SOURCE_ROOT, "components", "ToggleSwitch.vue")), "旧 ToggleSwitch.vue 还在");
  assert.ok(!existsSync(join(SOURCE_ROOT, "components", "TabBar.vue")), "旧 TabBar.vue 还在");
});

// 酒馆（2026-11-06 用户定）：设置目录里的独立页，专门放 ST 预设/角色卡/聊天记录的导入与转换。
test("酒馆：设置目录里的独立页，ST 聊天记录导入搬到这里", () => {
  const settings = readSource("components/SettingsModal.vue");
  const start = settings.indexOf('id="panel-tavern"');
  assert.ok(start >= 0, "没有酒馆设置页");
  const tavern = settings.slice(start, settings.indexOf('id="setting-runner"', start));
  assert.match(tavern, /SillyTavern 聊天记录/, "酒馆里没有 ST 聊天记录导入");
  assert.match(tavern, /@change="importSTFile"/, "酒馆没接 ST 导入");
  assert.match(tavern, /预设|角色卡/, "酒馆没说明预设/角色卡转换职责");
  assert.match(componentTag(settings, "SessionManagementPane"), /v-show="tab === 'session'"/, "会话管理子页没有接到会话管理页签");
  const session = readSource("components/SessionManagementPane.vue");
  assert.match(session, /id="panel-session"/, "会话管理子页没有提供独立分区");
  assert.doesNotMatch(session, /SillyTavern|importSTFile/, "ST 导入还留在会话管理页");
});

// 2026-11-11 用户定：ST 预设的「查看」与「提取」合并成一个弹窗两个 tab；
// 每个有效条目可导入为提示词片段，并记下来源预设。删预设时问是否一并删关联片段。
test("ST 预设内容：解析预览/有效内容/原始 JSON 合并成一个面板", () => {
  const settings = readSource("components/SettingsModal.vue");
  const inspector = readSource("components/TavernInspector.vue");
  const client = readSource("api/client.ts");
  assert.ok(!/\bviewingPreset\b|\beffectivePreset\b|extractTavernPreset|\bviewTavernPreset\b/.test(settings),
    "旧的查看/提取两个弹窗还留着");
  assert.match(settings, /<TavernInspector/, "没有接合并后的内容面板");
  assert.match(inspector, /role="tab"[\s\S]*有效内容[\s\S]*role="tab"[\s\S]*解析预览[\s\S]*role="tab"[\s\S]*原始 JSON/, "三个 tab 没接全");
  assert.ok(!/previewingPreset|previewTavernPreset/.test(settings), "旧的解析预览弹窗还留着");
  assert.match(inspector, /preset_id:\s*props\.preset\.id/, "导入片段没记来源预设");
  assert.match(inspector, /dynamicMacro/, "没有拦动态宏（静态段会留下不替换的占位符）");
  assert.match(inspector, /openEntries/, "有效条目没有折叠状态");
  assert.match(inspector, /v-if="entryOpen\(entry, index\)"/, "正文不是展开时才挂进 DOM");
  const entry = inspector.slice(inspector.indexOf('class="tavern-effective-entry"'), inspector.indexOf("</article>", inspector.indexOf('class="tavern-effective-entry"')));
  assert.ok(entry.indexOf("导入为片段") >= 0 && entry.indexOf("导入为片段") < entry.indexOf("tavern-effective-content"),
    "导入按钮还在正文下面，不在标题右侧");
  assert.match(inspector, /createSegment\(/, "没有导入为片段的动作");
  assert.match(client, /deleteTavernPreset:\s*\(id: string, segments\?: "delete" \| "keep"\)/, "删预设没有 segments 参数");
  assert.match(settings, /deleteTavernPreset\(p\.id, mode\)/, "界面没有把 keep/delete 传给后端");
  assert.match(settings, /一并删除它们吗/, "删预设没有提醒关联片段");
  assert.match(settings, /segmentSource/, "段列表没有显示导入来源");
});

test("设置列表：VTable 有外框、表头底色和列分隔线", () => {
  const css = readGlobalCss();
  assert.match(css, /#settings-view \.v-table\.plist \{[^}]*border:\s*1px solid var\(--md-outline-variant\)/, "列表没有外框");
  assert.match(css, /#settings-view \.v-table\.plist thead th \{[^}]*background:\s*var\(--md-surface-container\)/, "表头没有底色");
  assert.match(css, /#settings-view \.v-table\.plist th \+ th,[\s\S]*border-left:\s*1px solid var\(--md-outline-variant\)/, "列之间没有分隔线");
});
