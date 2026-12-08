import { strict as assert } from "node:assert";
import { test } from "node:test";
import { parseCommand, filterCommands, COMMAND_META } from "../src/utils/commands.ts";
import { readSource, readGlobalCss } from "./helpers/contractSource.ts";

test("命令解析：/compact 10 → 名+参数；普通文本 → null", () => {
  assert.deepEqual(parseCommand("/compact 10"), { name: "compact", args: ["10"] });
  assert.deepEqual(parseCommand("/resume"), { name: "resume", args: [] });
  assert.equal(parseCommand("你好"), null);
  const cs = filterCommands("c");
  assert.deepEqual(cs.map((x) => x.name), ["compact", "cut"]);
  assert.ok(cs.some((x) => x.name === "compact" && x.desc));
  assert.deepEqual(filterCommands("").map((x) => x.name), Object.keys(COMMAND_META));
});

test("输入框：Vuetify MD3 输入栏 + 发送键", () => {
  const composer = readSource("components/Composer.vue");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(composer, /import \{ VBtn, VSheet, VTextarea \} from "vuetify\/components"/, "输入栏没用 Vuetify 组件");
  assert.match(composer, /<VSheet[^>]*class="composer-shell"/, "输入栏没有 Vuetify 浮卡外壳");
  assert.match(composer, /<VTextarea[\s\S]*variant="plain"/, "输入框仍然用 Vuetify 的高亮 filled 形态");
  assert.ok(!/solo-filled/.test(composer), "输入框还在用 solo-filled");
  assert.match(composer, /color="surface-container-low"/, "输入栏没用低对比容器色");
  assert.match(composer, /<style scoped src="[^"\n]+composer-shell\.css">/, "输入栏没有使用共享的局部表面样式");
  assert.match(composer, /class="composer-top-actions"/, "发送键没有放进输入面板控件行");
  assert.ok(!composer.includes('id="expand-btn"'), "全屏键还留着");
  assert.ok(!composer.includes("composer-fs"), "全屏输入层还留着");
  assert.ok(!composer.includes("Teleport"), "全屏 Teleport 还留着");
  assert.ok(!/\.composer-box/.test(css), "旧手写输入面板样式还留着");
  assert.ok(!/composer-fs|expand-btn/.test(css), "样式里还留着全屏输入");
  const pane = readSource("components/AppearancePane.vue");
  assert.match(pane, /<span>标准字体<\/span>/, "外观设置没有标准字体");
  assert.match(pane, /<span>等宽字体（代码块）<\/span>/, "外观设置没有等宽字体");
  assert.match(pane, /@change="saveFonts"/, "字体输入没接保存");
  assert.match(pane, /fontBody as fontBodyPref/, "字体值没从服务器偏好读回");
});

test("输入区：Vuetify 4 MD3 接管 input/send/think", () => {
  const composer = readSource("components/Composer.vue");
  const thinking = readSource("components/ThinkingMenu.vue");
  const plugin = readSource("plugins/vuetify.ts");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");

  // 组件：Vuetify 自己的输入/按钮/菜单，不再手写 .composer-box / #send-btn 外形
  assert.match(composer, /<VTextarea[\s\S]*variant="plain"/, "输入框不是 Vuetify plain 输入");
  assert.match(composer, /class="composer-shell"/, "输入框没有低对比浮卡外壳");
  const action = readSource("components/ComposerAction.vue");
  assert.match(action, /<VBtn\b/, "输入卡按钮没有使用 Vuetify VBtn");
  const menu = readSource("components/ToolbarMenu.vue");
  assert.match(menu, /<VList/, "思考选项不是 Vuetify VList");
  assert.match(menu, /<VBtn/, "思考入口不是 Vuetify VBtn");

  // 主题：MD3 blueprint + 三套应用色（不是 Vuetify 默认 Material 蓝）
  assert.match(plugin, /blueprint: md3/, "没启用 Vuetify MD3 blueprint");

  // 旧未分层 CSS 不能改写 Vuetify 组件
  assert.match(css, /#app \.v-btn, \.v-overlay-container \.v-btn, #app \.v-tab \{ all: revert-layer; \}/, "Vuetify 按钮/标签仍被旧基线压住");
  assert.ok(!/#app \.v-field__input/.test(css), "旧输入基线仍靠 all: revert-layer 逃逸");
  assert.match(css, /textarea:not\(\.v-field__input\)/, "旧 textarea 基线没有排除 Vuetify 字段");
  assert.ok(!/#composer button \{/.test(css), "旧的 #composer button 样式还留着");
  assert.ok(!/#input \{/.test(css), "旧的 #input 样式还留着");
});

// 思考档位（2026-11-08）：Session 字段 + 输入栏正上方按钮区的 Vuetify 菜单。
test("思考档位：Session 字段 + 输入栏上方 Vuetify 菜单", () => {
  const app = readSource("App.vue");
  assert.match(app, /:thinking="currentThinking"/, "Composer 没接思考档位");
  assert.match(app, /@select-thinking="setThinking"/, "Composer 没把档位变化接回来");

  const top = readSource("components/ChatControls.vue");
  assert.ok(!/ThinkingMenu|thinking-options|select-thinking/.test(top), "顶栏里还留着思考菜单");

  const composer = readSource("components/Composer.vue");
  assert.match(composer, /class="composer-toolbar"/, "输入栏上方没有按钮区");
  assert.match(composer, /<ThinkingMenu/, "按钮区里没有思考档位");
  const toolbarAt = composer.indexOf('class="composer-toolbar"');
  const textareaAt = composer.indexOf("<VTextarea", 0);
  assert.ok(toolbarAt > 0 && textareaAt > 0 && textareaAt < toolbarAt, "输入框不在控件行上方");

  const thinking = readSource("components/ThinkingMenu.vue");
  assert.match(thinking, /<VListItem/, "菜单项不是 Vuetify 的 MD3 list item");
  assert.match(thinking, /const currentTitle = computed\(\(\) => `推理等级：\$\{current\.value\}`\)/, "按钮没有把「推理等级：…」留在悬停/无障碍标签里");
  assert.match(thinking, /:label="current"/, "按钮可见文字没有只显示当前档位");
  assert.match(thinking, /thinkingLabel/, "按钮没用中文档位名");
  assert.match(thinking, /option\.label/, "菜单项没有中文名");
  assert.match(thinking, /thinking-raw/, "菜单项没有附上原始 ASCII 档位");

  assert.match(readSource("api/chat.ts"), /thinking_level: string/, "Session 类型没带 thinking_level");
  assert.match(readSource("api/models.ts"), /thinking_levels: string\[\]/, "模型清单没带思考能力");
});
