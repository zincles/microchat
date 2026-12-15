import { strict as assert } from "node:assert";
import { test } from "node:test";
import { installBrowser } from "./helpers/browser.ts";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { rippleSpec, RIPPLE_SELECTOR } from "../src/utils/ripple.ts";
import { appThemes } from "../src/plugins/themePalettes.ts";
import { readSource, readGlobalCss, SOURCE_ROOT } from "./helpers/contractSource.ts";

test("列表分隔：表格行线与模型选择器组头都有发丝线", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(css, /#settings-view \.v-table\.plist tbody td\s*\{[^}]*border-bottom:\s*1px solid/);
  // 模型选择器：非首组的组头画线。
  assert.match(css, /\.model-group-head:not\(:first-child\)\s*\{[^}]*border-top/);
});

test("Miuix 配色：两套强调色与正文在各自底面保持文本对比度", () => {
  const luminance = (hex: string) => [0.2126, 0.7152, 0.0722].reduce((sum, weight, index) => {
    const channel = Number.parseInt(hex.slice(1 + 2 * index, 3 + 2 * index), 16) / 255;
    return sum + weight * (channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4);
  }, 0);
  for (const id of ["miuix-light", "miuix-dark"] as const) {
    const colors = appThemes[id].colors;
    for (const [ink, surface] of [
      ["on-surface", "background"], ["on-surface", "miuix-field-surface"],
      ["on-surface", "surface-container"],
      ["on-surface", "surface-bright"],
      ["on-surface-variant", "surface-container-highest"], ["primary", "surface-container-high"],
      ["on-primary", "primary"], ["on-primary-container", "primary-container"],
      ["on-secondary-container", "secondary-container"],
    ] as const) {
      const a = luminance(colors[ink]);
      const b = luminance(colors[surface]);
      const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
      assert.ok(ratio >= 4.5, `${id} ${ink}/${surface} 的对比度 ${ratio.toFixed(2)} 低于 4.5:1`);
    }
  }
});

test("Miuix：输入控件填充、字段 focus ring 与选择列表使用原生柔和圆角", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(css, /\.v-theme--miuix-light \.v-field:not\(\.v-field--variant-plain\)[\s\S]{0,400}var\(--v-theme-miuix-field-surface\)/,
    "outlined 表单字段未进入 Miuix 填充面");
  assert.match(css, /\.v-field--focused[^\{]*\{[\s\S]{0,180}var\(--v-miuix-focus-width\)[\s\S]{0,80}var\(--v-theme-primary\)/,
    "Miuix 输入字段缺少主色内描边");
  assert.match(css, /\.v-overlay\.v-menu:is\([^)]*miuix[^)]*\) > \.v-overlay__content\s*\{[^}]*background:\s*transparent[^}]*border:\s*0[^}]*overflow:\s*visible/s,
    "菜单定位盒应透明且不裁切表面");
  assert.match(css, /\.v-menu > \.v-overlay__content \.v-list\s*\{[^}]*border:\s*1px solid var\(--md-outline-variant\)[^}]*border-radius:\s*var\(--v-miuix-popup-radius\)[^}]*background:\s*rgb\(var\(--v-theme-surface-container\)\)[^}]*box-shadow:\s*var\(--md-elev-2\)/s,
    "菜单表面的边框、底色与圆角应落在同一层");
  assert.match(css, /\.v-list-item--active[\s\S]{0,160}primary-container/, "菜单选中项未使用 Miuix 主色容器");
  assert.match(css, /\.v-list:is\([^)]*miuix[^)]*\) \.v-list-item\s*\{[^}]*var\(--v-miuix-option-radius\)/,
    "Miuix 菜单项未采用独立圆角");
  assert.match(css, /\.model-anchor \.model-search[\s\S]{0,400}var\(--v-theme-miuix-field-surface\)/,
    "模型搜索框未切换为 Miuix 填充输入样式");
  assert.match(css, /#app \.session-search-dialog:is\([^)]*miuix[^)]*\) \.session-search-field input[\s\S]{0,180}var\(--v-theme-miuix-field-surface\)/,
    "会话搜索框未应用 Miuix 填充输入样式");
});

test("Roboto Flex 是 MD3 默认字体，且是子集（别把全量塞回首屏）", () => {
  const font = readFileSync(join(SOURCE_ROOT, "..", "public", "fonts", "RobotoFlex-Latin.woff2"));
  assert.ok(font.length < 150 * 1024, `RobotoFlex-Latin.woff2 是 ${font.length} 字节，子集应小于 150KB`);
  assert.equal(font.toString("ascii", 0, 4), "wOF2", "不是 WOFF2");
  const css = readGlobalCss();
  assert.match(css, /font-family:\s*"Roboto Flex"/, "没有 @font-face Roboto Flex");
  assert.match(css, /font-family:\s*var\(--app-font-body,\s*"Roboto Flex"/, "body 没把 Roboto Flex 排第一");
  const prefs = readSource("utils/prefs.ts");
  assert.match(prefs, /DEFAULT_FONT_BODY = '"?Roboto Flex|DEFAULT_FONT_BODY = '"Roboto Flex/, "默认字体栈不是 Roboto Flex");
});

// ── CSS 复用（2026-11-02）────────────────────────────────────────────────────
//
// 幽灵按钮的 `background/border/cursor` 与几种文字色蒙层以前到处抄；现在各只有一处。
// 这条防的是"下次加按钮时又顺手抄一遍"—— 抄了不会报错，只会让下一次调色改不动。
test("CSS 复用：蒙层浓度 token 只在主题声明", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const theme = readSource("assets/theme.css").replace(/\/\*[\s\S]*?\*\//g, "");

  for (const id of ["--mix-6", "--mix-8", "--mix-10", "--mix-13", "--mix-18"]) {
    assert.match(theme, new RegExp(`${id}:\\s*color-mix`), `theme.css 缺少 ${id}`);
  }
  assert.ok(!/color-mix\(in srgb, var\(--tg-text\) 6%/.test(css), "main.css 又出现了写死的 6% 蒙层");
});

test("设计系统：上下文页签、圆角收口", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const theme = readSource("assets/theme.css");
  assert.ok(!/\.settings-nav/.test(css), "旧 TabBar 的 .settings-nav 样式还留着");
  const bar = readSource("components/PayloadBar.vue");
  assert.match(bar, /<VTabs[\s\S]*?class="context-tabs"/, "上下文 tab 不是 VTabs");
  // 圆角/输入框收口
  assert.match(theme, /--r-card:\s*12px/, "卡片圆角没有统一到 12");
  assert.ok(!/#input \{/.test(css), "旧 #input 样式还留着");
});

// MD3 改版（2026-11-05 用户定：「目标是完美的 MD3 风格 + 动画 + 加载效果」）。
// 先落左侧会话栏：token 层先立起来，后面的页面才有一致语言可复用。
test("MD3 令牌：颜色、形状、动效与字体共同生效", () => {
  const theme = readSource("assets/theme.css");
  for (const token of ["--md-primary", "--md-on-primary-container", "--md-secondary-container",
    "--md-surface-container-low", "--md-on-surface-variant", "--md-outline-variant", "--md-error"]) {
    assert.ok(theme.includes(`${token}:`), `缺 MD3 颜色角色 ${token}`);
  }
  for (const token of ["--md-shape-full", "--md-shape-lg", "--md-ease-emphasized", "--md-dur-300",
    "--md-state-hover", "--md-type-label-large", "--md-elev-2"]) {
    assert.ok(theme.includes(`${token}:`), `缺 MD3 工艺 token ${token}`);
  }
  // 字体角色必须是 em（跟随 --app-text-scale），不能写 px
  assert.ok(!/--md-type-[a-z-]+:\s*\d+px/.test(theme), "MD3 字体角色写成了 px（界面缩放会对它失效）");
});

test("浮层 MD3：dialog / menu / snackbar / banner，全局按钮与字段", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(css, /button \{[^}]*background:\s*var\(--md-secondary-container\)/, "默认按钮不是 MD3 tonal");
  assert.match(css, /button \{[^}]*border-radius:\s*var\(--md-shape-full\)/, "按钮不是 full 圆角");
  assert.match(css, /button\.primary \{[^}]*background:\s*var\(--md-primary\)/, "主按钮不是 filled primary");
  assert.match(css, /button\.danger \{[^}]*color:\s*var\(--md-error\)/, "危险按钮不是 error 色");
  assert.match(css, /input:not\(\[type="checkbox"\]\)[^{]*\{[^}]*border:\s*1px solid var\(--md-outline\)/, "输入框不是 MD3 outlined 字段");
  assert.match(css, /input:not\(\[type="checkbox"\]\)[^{]*:focus[^{]*\{[^}]*var\(--md-primary\)/, "输入框 focus 不是 primary");
  const appearance = readSource("components/AppearancePane.vue");
  assert.match(appearance, /<VSwitch[\s\S]*?color="primary"/, "开关开态不是 primary");
  const modalShell = readSource("components/ModalShell.vue");
  assert.match(modalShell, /<VDialog/, "模态壳没有用 Vuetify 对话框");
  assert.match(modalShell, /<VCard[^>]*elevation="3"/, "模态壳没有 MD3 elevation 3");
  assert.match(modalShell, /<VCardActions/, "模态壳没有复用卡片操作区");
  assert.match(css, /\.palette, \.picker \{[^}]*background:\s*var\(--md-surface-container\)/, "命令面板不是 MD3 菜单面");
  assert.match(css, /\.palette-item, \.picker-item \{[^}]*min-height:\s*3em/, "命令项不是 48dp");
  assert.match(css, /\.palette-item\.sel, \.picker-item\.sel \{[^}]*secondary-container/, "选中项不是 secondary-container");
  assert.match(css, /\.toast \{[^}]*background:\s*var\(--md-inverse-surface\)/, "toast 不是 MD3 snackbar");
  assert.match(css, /\.toast::before/, "toast 没有语义点");
  const updateBar = readSource("components/UpdateBar.vue");
  assert.match(updateBar, /<VAlert/, "更新条没有复用 Vuetify VAlert");
  assert.match(updateBar, /id="update-bar"/, "更新条没有独立占位 id");
  assert.match(updateBar, /width:\s*100%/, "更新条没有占满顶部左右宽度");
  assert.match(updateBar, /color="primary"/, "更新条不够显眼");
  assert.match(css, /@keyframes md-dialog-in/, "对话框没有进场动画");
});

test("液态玻璃：只作用于按钮且有无障碍回退", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(css, /:root\[data-liquid-glass="true"\]\s*\{/, "缺少根节点开关");
  assert.match(css, /\.v-btn:is\(\s*\.v-btn--variant-flat,\s*\.v-btn--variant-tonal,\s*\.v-btn--variant-outlined,\s*\.v-btn--variant-elevated/, "按钮变体未进入玻璃层");
  assert.match(css, /button:where\(:not\(/, "原生按钮未进入玻璃层");
  assert.match(css, /backdrop-filter:\s*var\(--lg-filter\)/, "没有 CSS backdrop-filter 模糊");
  assert.match(css, /prefers-reduced-transparency:\s*reduce/, "缺少减少透明回退");
  assert.match(css, /forced-colors:\s*active/, "缺少强制配色回退");
  assert.ok(!/\.composer-shell[^{]*\{[^}]*backdrop-filter/.test(css), "输入卡不应套液态玻璃");
  const pane = readSource("components/AppearancePane.vue");
  assert.match(pane, /function setLiquidGlass\(v[^)]*\)/, "外观页开关处理函数不存在");
  assert.match(pane, /saveLiquidGlass\(v\)/, "外观页未保存液态玻璃开关");
});

// MD3 快修（2026-11-06）：草稿欢迎页 / 空态 / 滚动条 / 展开淡入。
test("MD3 快修：草稿欢迎 / 空态 / 滚动条 / 展开动画", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(css, /\.draft-welcome h2 \{[^}]*font-size:\s*var\(--md-type-title-large\)/, "草稿标题不是 MD3 title-large");
  assert.match(css, /\.empty \{[^}]*var\(--md-on-surface-variant\)/, "空态不是 on-surface-variant");
  assert.match(css, /\*::-webkit-scrollbar-thumb \{[^}]*var\(--md-outline-variant\)/, "滚动条不是 outline-variant");
  assert.match(css, /@keyframes md-fade-in/, "展开没有淡入动画");
  assert.match(css, /prefers-reduced-motion[\s\S]{0,200}md-fade-in|md-fade-in[\s\S]{0,400}prefers-reduced-motion/, "淡入没有 reduced-motion 兜底");
});

// MD3 波纹（2026-11-06 用户定）与密度（用户：「padding 太浪费」）。
test("波纹：触点 → 圆（纯函数），委托安装一次，reduce 下不做", (t) => {
  const { window } = installBrowser(t);
  const spec = rippleSpec(new window.DOMRect(0, 0, 100, 40), 10, 20);
  assert.equal(Math.round(spec.size), 220);  // 长边 100 * 2.2
  assert.equal(Math.round(spec.left), -100); // 10 - 110
  assert.equal(Math.round(spec.top), -90);   // 20 - 110
  const row = new window.DOMRect(320, 140, 480, 48);
  for (const [x, y] of [[240, 24], [5, 40], [472, 3]]) {
    const fitted = rippleSpec(row, row.left + x, row.top + y, true);
    const radius = fitted.size / 2;
    assert.equal(fitted.left + radius, x);
    assert.equal(fitted.top + radius, y);
    assert.equal(radius, Math.max(...[0, 480].flatMap(cx => [0, 48].map(cy => Math.hypot(cx - x, cy - y)))));
  }
  assert.ok(RIPPLE_SELECTOR.includes(".session-item"), "会话行没接波纹");
  assert.ok(RIPPLE_SELECTOR.includes("button"), "按钮没接波纹");

  const main = readSource("main.ts");
  const ripple = readSource("utils/ripple.ts");
  const css = readGlobalCss();
  assert.match(main, /installRipple\(\)/, "main.js 没装波纹");
  assert.match(ripple, /pointerdown/, "没有指针按下入口");
  assert.match(ripple, /prefers-reduced-motion/, "reduce 下没禁用");
  assert.match(css, /@keyframes md-ripple/, "没有波纹动画");
  assert.match(css, /\[data-md-ripple-host\] \{[^}]*overflow:\s*hidden/, "波纹宿主没裁剪");
  assert.match(ripple, /md-ripple-layer/, "没有独立裁剪层");
  assert.match(css, /\.md-ripple-layer \{[^}]*border-radius:\s*inherit[^}]*overflow:\s*hidden/, "裁剪层没继承宿主圆角或未独立裁剪");
  assert.match(css, /prefers-reduced-motion[\s\S]{0,160}\.md-ripple/, "reduce 下没兜底");
});
