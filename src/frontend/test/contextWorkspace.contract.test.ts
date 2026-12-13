import { strict as assert } from "node:assert";
import { test } from "node:test";
import { parseWireMessages, previewBlock } from "../src/utils/payload.ts";
import { buildCompactTree, compactTreeOverview, treeTotals } from "../src/utils/tree.ts";
import { readSource, readGlobalCss } from "./helpers/contractSource.ts";

test("载荷分块：默认全折叠；预览单行截断（换行压空格）", () => {
  const bar = readSource("components/PayloadBar.vue");
  assert.match(bar, /return openMap\.value\.has\(i\) \? openMap\.value\.get\(i\)!? : false/,
    "载荷正文分块默认没有全折叠");
  assert.match(bar, /return cpOpenMap\.value\.has\(i\) \? cpOpenMap\.value\.get\(i\)!? : false/,
    "压缩载荷分块默认没有全折叠");
  assert.equal(previewBlock("你好\n世界"), "你好 世界");
  const long = "字".repeat(120);
  const pv = previewBlock(long, 90);
  assert.equal([...pv].length, 91); // 90 + 省略号
  assert.ok(pv.endsWith("…"));
  assert.equal(previewBlock("短", 90), "短");
});

test("载荷分块：Chat Completions 保留消息、思考、工具与来源", () => {
  const wire = {
    method: "POST",
    url: "https://x/v1/chat/completions",
    headers: {},
    body: {
      model: "m1",
      stream: true,
      tools: [{}, {}],
      messages: [
        { role: "system", content: "规则" },
        { role: "user", content: "你好" },
        { role: "assistant", content: "答", reasoning_content: "想了一下" },
        { role: "assistant", content: null, tool_calls: [{ function: { name: "get_weather" } }] },
        { role: "tool", content: "晴", tool_call_id: "call_1", name: "get_weather" },
      ],
    },
  };
  const p = parseWireMessages(wire);
  assert.equal(p.meta.model, "m1");
  assert.equal(p.meta.stream, true);
  assert.equal(p.meta.tools, 2);
  assert.deepEqual(p.messages.map((m) => m.role), ["system", "user", "assistant", "assistant", "tool"]);
  assert.equal(p.messages[1].content, "你好");
  assert.equal(p.messages[1].chars, 2); // rune 数（CJK 一字算一）
  assert.equal(p.messages[2].reasoning, "想了一下");
  assert.equal(p.messages[3].content, ""); // content 为 null ⇒ 空串（靠 tool_calls 行交代）
  assert.equal(p.messages[3].toolCalls, "get_weather");
  assert.equal(p.messages[4].toolCallId, "call_1");
  assert.equal(p.messages[4].name, "get_weather");
  // annotations：与 messages 同下标；只标记 prompt / injection，不猜历史。
  const annotated = parseWireMessages({
    body: { messages: [{ role: "user", content: "历史" }, { role: "system", content: "注入" }] },
    annotations: [{ index: 1, type: "injection", prompt_id: "style", depth: 2, order: 100 }],
  });
  assert.equal(annotated.messages[0].annotation, null);
  assert.deepEqual(annotated.messages[1].annotation, {
    index: 1, type: "injection", promptId: "style", depth: 2, order: 100,
  });
  // 不是这个形状 ⇒ null（调用方退回裸 JSON）
  assert.equal(parseWireMessages(null), null);
  assert.equal(parseWireMessages({ body: "字符串" }), null);
  assert.equal(parseWireMessages({ body: { messages: "nope" } }), null);
  // content 不是字符串（多模态数组）⇒ JSON 化，不吞
  const mm = parseWireMessages({ body: { messages: [{ role: "user", content: [{ type: "text", text: "hi" }] }] } });
  assert.match(mm.messages[0].content, /"text"/);
});

test("载荷分块：Responses 按输入顺序展示文本、推理、工具和来源", () => {
  const wire = {
    url: "https://x/v1/responses",
    body: {
      instructions: "使用简体中文",
      input: [
        { role: "user", content: [{ type: "input_text", text: "查资料" }, { type: "input_text", text: "附链接" }] },
        { type: "reasoning", summary: [{ type: "summary_text", text: "需要查询" }], encrypted_content: "opaque" },
        { type: "reasoning", summary: [], encrypted_content: "secret-wire-data" },
        { type: "function_call", name: "web_search", call_id: "call_1", arguments: '{"query":"资料"}' },
        { type: "function_call_output", call_id: "call_1", output: "找到资料" },
        { type: "message", role: "system", content: "绝对注入" },
        { type: "web_search_call", action: { query: "资料" } },
        { role: "assistant", content: [{ type: "output_text", text: "查询完成" }] },
        { role: "user", content: [{ type: "input_image", image_url: "https://example.org/photo.png" }] },
      ],
    },
    annotations: [{ index: 5, type: "injection", prompt_id: "style", depth: 0 }],
  };
  const items = parseWireMessages(wire)!.messages;
  assert.deepEqual(items.map(item => item.role), [
    "instructions", "user", "reasoning", "reasoning", "function_call", "function_call_output", "system", "web_search_call", "assistant", "user",
  ]);
  assert.deepEqual(items.slice(0, 7).map(item => item.content), [
    "使用简体中文", "查资料\n附链接", "需要查询", "（加密推理）", '{"query":"资料"}', "找到资料", "绝对注入",
  ]);
  assert.equal(items[4].name, "web_search");
  assert.equal(items[4].callId, items[5].callId);
  assert.equal(items[5].annotation, null);
  assert.equal(items[6].annotation?.promptId, "style");
  assert.equal(items[6].annotation?.depth, 0);
  assert.deepEqual(JSON.parse(items[7].content), wire.body.input[6]);
  assert.equal(items[8].content, "查询完成");
  assert.deepEqual(JSON.parse(items[9].content), wire.body.input[8].content);

  const plain = parseWireMessages({ body: { input: "直接输入" } });
  assert.deepEqual(plain?.messages.map(({ role, content }) => [role, content]), [["user", "直接输入"]]);
  assert.equal(parseWireMessages({ body: { input: 42 } }), null);
});

test("原生请求分块保留系统提示词和输入项来源", () => {
  const annotations = [{ index: 0, type: "prompt", prompt_id: "opening" }];
  const gemini = parseWireMessages({ url: "https://x/v1beta/models/gemini-3-pro:streamGenerateContent?alt=sse", annotations, body: {
    systemInstruction: { parts: [{ text: "系统提示" }] },
    contents: [{ role: "user", parts: [{ text: "示例输入" }] }, { role: "model", parts: [{ text: "示例输出" }] }],
  } });
  assert.equal(gemini?.meta.model, "gemini-3-pro");
  assert.equal(gemini?.meta.stream, true);
  assert.deepEqual(gemini?.messages.map(({ role, content, annotation }) => [role, content, annotation?.promptId]), [
    ["system", "系统提示", undefined], ["user", "示例输入", "opening"], ["assistant", "示例输出", undefined],
  ]);
  const anthropic = parseWireMessages({ url: "https://x/v1/messages", annotations, body: {
    model: "claude-sonnet-4-6", system: [{ type: "text", text: "系统提示" }],
    messages: [{ role: "user", content: [{ type: "text", text: "示例输入" }] }],
  } });
  assert.deepEqual(anthropic?.messages.map(({ role, content, annotation }) => [role, content, annotation?.promptId]), [
    ["system", "系统提示", undefined], ["user", "示例输入", "opening"],
  ]);
});

test("压缩树：区间成目录、嵌套成子目录、used 标出装配真跳的那层", () => {
  // 库内真形状：消息的 summary_id 指**直接**盖它的那个（合并后仍指孩子）；合并回填孩子的 parent。
  const msgs = [
    { id: "m1", idx: 1, role: "user", content: "a".repeat(130), summary_id: "s1" },
    { id: "m2", idx: 2, role: "assistant", content: "b".repeat(130), summary_id: "s1" },
    { id: "m3", idx: 3, role: "user", content: "c".repeat(65), summary_id: "s2" },
    { id: "m4", idx: 4, role: "assistant", content: "d".repeat(65), summary_id: "s2" },
    { id: "m5", idx: 5, role: "user", content: "e".repeat(26) },
  ];
  const s1 = { id: "s1", parent_summary_id: "s3", type: "message", begin_message_id: "m1", end_message_id: "m2", blocks: 1, tokens: 40, dirty: false, level: 1 };
  const s2 = { id: "s2", parent_summary_id: "s3", type: "message", begin_message_id: "m3", end_message_id: "m4", blocks: 1, tokens: 30, dirty: false, level: 1 };
  const s3 = { id: "s3", parent_summary_id: null, type: "summary", begin_message_id: "m1", end_message_id: "m4", blocks: 2, tokens: 50, dirty: false, level: 2 };
  // 只有 s3（最粗同左端）该被标 used；s1/s2 是它孩子
  const tree = buildCompactTree(msgs, [s1, s2, s3]);
  assert.equal(tree.length, 2, "顶层 = s3 + 尾条原文");
  const [top, leaf] = tree;
  assert.equal(top.kind, "summary");
  assert.equal(top.id, "s3");
  assert.equal(top.used, true, "装配跳到最粗同左端祖先 s3");
  assert.deepEqual(top.children.map((c) => c.id), ["s1", "s2"]);
  assert.deepEqual(top.children.map((c) => c.used), [false, false]);
  assert.equal(top.children[0].children.length, 2, "消息级摘要的孩子 = 区间里的消息");
  assert.equal(leaf.kind, "message");
  assert.equal(leaf.idx, 5);
  // 体积：rawChars 是子树和；tokens 各报各的（≈ 归一：130 字 → ceil(130/1.3)=100）
  assert.equal(top.rawChars, 130 + 130 + 65 + 65);
  assert.equal(top.children[0].rawChars, 260);
  assert.equal(top.children[0].children[0].tokens, 100);
  const totals = treeTotals(tree);
  assert.deepEqual(totals, { rawChars: 130 + 130 + 65 + 65 + 26, sent: 50 + 20 });
  assert.deepEqual(compactTreeOverview(tree), {
    compressedBlocks: 2,
    uncompressedMessages: 1,
    summaryLayers: [{ level: 1, count: 2 }, { level: 2, count: 1 }],
  });
});

test("压缩树：左端对不上就不算 used（照原文发那条）", () => {
  const msgs = [
    { id: "m1", idx: 1, role: "user", content: "x" },
    { id: "m2", idx: 2, role: "assistant", content: "y" },
  ];
  // m1 身上挂着 s1，但 s1 的区间不从 m1 起 ⇒ 不跳，m1 照原文
  const s1 = { id: "s1", parent_summary_id: null, type: "message", begin_message_id: "m2", end_message_id: "m2", blocks: 1, tokens: 5, dirty: true };
  const tree = buildCompactTree(msgs.map((m, i) => (i === 0 ? { ...m, summary_id: "s1" } : m)), [s1]);
  assert.equal(tree.length, 2);
  assert.equal(tree[0].kind, "message", "左端对不上 → 原文");
  assert.equal(tree[1].kind, "summary");
  assert.equal(tree[1].used, false);
  assert.equal(tree[1].dirty, true);
});

// —— 压缩载荷预演（右栏「看载荷」）——
// 这条链是"四处各写一遍"的典型：按钮 → emit → App 的 @ 监听 → api 方法 → 渲染。
// 少接一环**不会报错**，只是按钮点了没反应（或点了报 undefined）—— 2026-10-28 之前
// 就踩过同类（`sessions-changed` 挂错了事件，刷的是会话左栏不是模型下拉）。
// 所以这里不测行为、只钉"四处都还在、并且名字逐个对得上"。
test("压缩载荷预演：按钮 / 事件 / App 监听 / 接口四处都接着", () => {
  const bar = readSource("components/PayloadBar.vue");
  assert.match(bar, /"compact-payload"/, "PayloadBar 的 defineEmits 里没有 compact-payload");
  assert.match(bar, /@click="previewCompact"/, "压缩面板上没有「看载荷」按钮");
  assert.match(bar, /emit\("compact-payload"/, "按钮没有 emit 出 compact-payload");

  const app = readSource("App.vue");
  const previewSrc = readSource("composables/usePreview.ts");
  assert.match(app, /@compact-payload="previewCompactPayload"/, "App 没有监听 compact-payload");
  assert.match(previewSrc, /async function previewCompactPayload/, "预览 composable 里没有 previewCompactPayload");
  assert.match(previewSrc, /api\.compactPayload\(/, "预览 composable 没有调 api.compactPayload");

  const client = readSource("api/client.ts");
  assert.match(client, /compactPayload:\s*\(id[^)]*\)/, "api 里没有 compactPayload");
  assert.match(client, /\/compact\/payload/, "api 打错了路径（该是 /compact/payload）");
});

test("上下文工作区切换只替换内容，不保存工作区选择", () => {
  const app = readSource("App.vue").replace(/<!--[\s\S]*?-->/g, "");

  assert.match(app, /<VTabsWindow v-model="workspace" class="workspace-window"/, "工作区没有被 VTabsWindow 接住");
  assert.match(app, /<VTabsWindowItem value="chat">(?:(?!<\/VTabsWindowItem>)[\s\S])*?<main id="messages-vue"(?:\s|>)/, "聊天页不在 window item 里");
  assert.match(app, /<VTabsWindowItem value="context">[\s\S]*?<ContextWorkspace/, "上下文页不在 window item 里");
  assert.ok(!/<main id="messages-vue" v-show/.test(app), "消息列还在用 v-show");
  assert.ok(!/<Composer\s+v-show/.test(app), "输入行还在用 v-show");
  assert.ok(!/<ContextWorkspace\s+v-show/.test(app), "上下文还在用 v-show");

  // ③ 不落盘
  assert.ok(!/mc_workspace/.test(app), "工作区状态进了 localStorage —— 下次打开会落在空白工作区");
});

test("分段压缩 / 补齐空档：第四、第五 tab，预览 → 并发运行 → 整体状态", () => {
  const bar = readSource("components/PayloadBar.vue");
  const ws = readSource("components/ContextWorkspace.vue");
  const adv = readSource("components/AdvancedCompact.vue");
  const app = readSource("App.vue");
  const ctxSrc = readSource("composables/useContextWorkspace.ts");
  const api = readSource("api/client.ts");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");

  // ① 三个子 tab 住在「压缩」这一页里（2026-11-09 合并），不是顶层 tab。
  assert.match(bar, /class="compact-subtabs"/, "压缩页没有子 tab");
  assert.ok(bar.indexOf('class="compact-subtabs"') < bar.indexOf('VTabsWindowItem value="advanced"'), "子 tab 不在压缩页里");
  assert.match(bar, /<AdvancedCompact :session-id="sessionId"/, "分段压缩没拿到会话 id");
  assert.match(bar, /<AdvancedCompact :session-id="sessionId" repair/, "补齐空档没打开 repair");

  // ①b 界面说人话：不要把 chunk/block/空洞/作业/idx 这些内部词摆给用户。
  const advTpl = adv.slice(adv.indexOf("<template>"));
  for (const word of ["空洞", "作业", "begin_idx", "end_idx"]) {
    assert.ok(!advTpl.includes(word), `分段压缩界面还露着内部词：${word}`);
  }
  assert.ok(bar.includes(">分段压缩</VTab>") && bar.includes(">补齐空档</VTab>"), "两个 tab 没改成说人话的名字");

  // ② 参数 / 预览 / 运行 / 取消。
  for (const field of ["begin_idx", "end_idx", "step_blocks", "concurrency", "max_attempts"]) {
    assert.ok(adv.includes(field), `分段压缩缺参数 ${field}`);
  }
  assert.match(adv, /advancedCompactPreview/, "没有预览请求");
  assert.match(adv, /advancedCompact\(/, "没有运行请求");
  assert.match(adv, /advancedCompactStatus/, "没有作业状态轮询");
  assert.match(adv, /advancedCompactCancel/, "没有取消");
  assert.match(adv, /preview\.holes/, "预览没显示未覆盖区间");
  assert.match(adv, /emit\("done"\)/, "完成后没通知外层刷新");

  // ③ API 与 App 接线。
  assert.match(api, /advancedCompactPreview:/, "API 客户端缺 advancedCompactPreview");
  assert.match(api, /advancedCompact:/, "API 客户端缺 advancedCompact");
  assert.match(api, /advancedCompactStatus:/, "API 客户端缺 advancedCompactStatus");
  assert.match(api, /advancedCompactCancel:/, "API 客户端缺 advancedCompactCancel");
  assert.match(ctxSrc, /async function onAdvancedDone\(\)/, "上下文 composable 没有分段压缩完成后的刷新");
  assert.match(app, /@advanced-done="onAdvancedDone"/, "App 没接 advanced-done");
  assert.match(ws, /@advanced-done=/, "工作区没透传 advanced-done");

  // ④ 并发数 / 单块尝试是参数，不是写死；tab 可横向滚，别把 5 个挤断。
  assert.match(css, /\.context-tabs \{/, "5 个 tab 没有 Vuetify 容器");
  assert.match(adv, /concurrency/, "没有并发参数");
  assert.match(adv, /max_attempts/, "没有单块尝试参数");
});

// 右栏那三条 tab（载荷 / 状态 / 压缩）整块搬进上下文工作区，**栏本身删掉**。
//
// 这条钉的是"搬干净了"：搬一半最糟 —— 面板在新地方、栏的开关还在顶栏，点了没反应。
test("上下文工作区：右栏三 tab 搬进来了，栏本身删干净", () => {
  const ws = readSource("components/ContextWorkspace.vue");
  const bar = readSource("components/PayloadBar.vue");
  const top = readSource("components/ChatControls.vue");
  const app = readSource("App.vue");

  // ① 面板挂在工作区里（不是各画一份 —— 两份必然在某天分叉）
  assert.match(ws, /<PayloadBar\b/, "工作区没复用那块面板");
  assert.match(app, /:wire="outgoingWire"/, "App 没传请求预览给工作区");
  assert.match(ws, /:wire="props\.wire"/, "工作区没转发请求预览给面板");
  for (const [attr, prop] of [["state-tables", "stateTables"], ["tree", "tree"], ["compact-info", "compactInfo"]]) {
    assert.match(ws, new RegExp(`:${attr}="props\\.${prop}"`), `面板未收到 ${prop}`);
  }
  // 三件事照旧往上报（压缩树"看着才拉全量"靠它）
  assert.match(ws, /emit\('tab', t\)/, "tab 没往上报 —— 压缩树不会拉全量");
  assert.match(ws, /emit\('compact'/, "压缩没往上报");
  assert.match(ws, /emit\('compact-payload'/, "载荷预演没往上报");

  // ② 三条 tab 一个不少（真 tabpanel，不是 v-show）
  assert.match(bar, /<VTabsWindow :model-value="tab" class="context-window"/, "上下文没有 VTabsWindow");
  for (const t of ["payload", "state", "tree"]) {
    assert.match(bar, new RegExp(`<VTabsWindowItem value="${t}">`), `面板里少了 ${t} 那一页`);
  }

  // ③ 栏真的没了：它那些"栏才有的东西"一处都不许剩。
  //
  // ⚠ **判之前必须剥注释**：注释里写一句"`#scrim-right` 已经不存在了"是对的 ——
  // 那句正是在提醒后人别把它加回来。不剥注释，一句正确的注释就会让守卫假失败（踩过一次）。
  const strip = (text) => text
    .replace(/<!--[\s\S]*?-->/g, "")
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/^\s*\/\/.*$/gm, "");
  const css = readGlobalCss();
  for (const [name, raw] of [["PayloadBar.vue", bar], ["App.vue", app], ["ChatControls.vue", top], ["main.css", css]]) {
    const text = strip(raw);
    assert.ok(!text.includes('id="payload-bar"') && !/^#payload-bar\b/m.test(text),
      `${name} 里还留着 #payload-bar —— 栏已经搬走，留着就是一条点不动的空壳`);
    assert.ok(!text.includes("scrim-right"), `${name} 里还留着右栏遮罩`);
    assert.ok(!text.includes("mc_bar_right_hidden"), `${name} 里还留着右栏的收起偏好`);
  }
  assert.ok(!top.includes("toggle-right"), "顶栏还有载荷栏开关");
  assert.ok(!/function toggleRight/.test(app), "App 里还留着 toggleRight");

  // ④ **删掉的声明，别名再被引用** —— 这一档 SSR 冒烟盖不到（错在 onMounted 里），
  // 却正是 2026-10-29 白屏那次：删了 `mqlRight` 的声明，漏了 onMounted/onUnmounted 里两处引用。
  // 构建不会报（JS 里未声明标识符是运行时的错），字面搜索也搜不到（我要搜的正是"它还在"）。
  // 只能显式列一份"这次删掉的名字"，逐个查引用。
  // ⚠ 下次删声明时把名字加进来 —— 清单漏了就等于没查。
  for (const gone of ["mqlRight", "narrowRight", "rightHidden", "toggleRight", "barSide", "scrimSide"]) {
    assert.ok(!new RegExp(`\\b${gone}\\b`).test(strip(app)),
      `App.vue 里还在引用 ${gone} —— 它已经删了，浏览器会 ReferenceError（整页白）`);
  }
  assert.ok(!top.includes("toggle-right"), "顶栏还有载荷栏开关");
  assert.ok(!/function toggleRight/.test(app), "App 里还留着 toggleRight");
  assert.ok(!/rightHidden/.test(app), "App 里还留着 rightHidden");
});

// 草稿态（还没建会话）时那三条 tab 全是空的 —— 要说一句，别让人以为面板坏了。
test("上下文工作区：草稿态要说明为什么是空的", () => {
  const ws = readSource("components/ContextWorkspace.vue");
  assert.match(ws, /hasSession/, "没区分草稿态");
  assert.match(ws, /草稿/, "草稿态没有一句人话");
});

// 切到上下文工作区时输入行是 display:none ⇒ offsetHeight 量出来是 0。
// 那不是"输入行 0 高"，是"这一下没在量"：照写会让 `--composer-h` 掉到 0，
// 切回聊天时消息列底部留白先塌一帧再补回来（眼睛看得见，代码看不出来）。
test("工作区：量不到输入行高度时不写 --composer-h", () => {
  const app = readSource("composables/useOverlayLayout.ts");
  const fn = app.match(/function liftOverlays\(\)[\s\S]*?\n  \}/)?.[0] ?? "";
  assert.ok(fn, "找不到 liftOverlays");
  assert.match(fn, /if \(h <= 0\) return;/, "量到 0 时没提前返回 —— 隐藏态会把 --composer-h 写成 0");
  // 守卫必须在**真正的写入**之前（别用 indexOf("--composer-h")：注释里先提到它，
  // 那样写出来的断言会在守卫挪到写入之后时依然通过 —— 断言自己把自己骗了）。
  const guardAt = fn.indexOf("if (h <= 0) return;");
  const writeAt = fn.indexOf('setProperty("--composer-h"');
  assert.ok(writeAt > 0, "找不到写 --composer-h 的那句");
  assert.ok(guardAt > 0 && guardAt < writeAt, "守卫该在写 --composer-h 之前");
});

// 上下文工作区：**平铺，不是面板**（2026-10-29 用户定：「不需要面板…我们完全可以平铺，
// 就像聊天界面的模型输出一样，不需要气泡框起来」）。
//
// 参照物是聊天里的 `.msg.assistant` —— 它本来就**没有底**（只有 `.msg.user` 才是气泡）。
// 所以工作区里也不该出现：卡片底、圆角、给每块内容套的边框。
// 这些都不会报错，只会"悄悄长回去"（下次谁想给某块加个 hover/分组，最顺手的就是加个 border +
// background + border-radius —— 三件套一上就又变成面板了）。
test("上下文工作区：平铺，不许再长出卡片和气泡", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const rule = (sel) => {
    const m = css.match(new RegExp(`(^|\\n)${sel.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\s*\\{([^}]*)\\}`));
    return m ? m[2] : "";
  };

  // ① 外壳：没有底色、没有圆角、没有内边距
  const panel = rule(".ws-panel");
  assert.ok(panel, "找不到 .ws-panel 规则");
  assert.match(panel, /background:\s*none/, "工作区外壳又有底色了 —— 那又变成一张卡片");
  assert.match(panel, /border-radius:\s*0/, "工作区外壳又有圆角了");
  assert.match(panel, /padding:\s*0/, "工作区外壳又有内边距了（那是卡片的特征）");
  assert.match(panel, /color:\s*var\(--tg-text\)/, "正文色该是 --tg-text（不是提示色）");

  // ② 载荷的每一块：不许有边框/底色（从前是"小卡片"，用户点名不要）
  const pv = rule(".pv-msg");
  assert.ok(pv, "找不到 .pv-msg 规则");
  assert.match(pv, /border:\s*none/, ".pv-msg 又带边框了 —— 那是给每块内容套的框");
  assert.match(pv, /background:\s*none/, ".pv-msg 又有底色了（那是气泡）");
  // ⚠ 别写 `!/border-radius:\s*(?!0)/` 这种负向前瞻：`\s*` 会**回溯**到匹配空串，
  // 于是"下一个字符是空格"也让断言成立 —— 圆角明明非 0 却抓不到（真实的坑，写过一次）。
  // 正面断言"它必须是 0"更干脆，也更难写错。
  assert.match(pv, /border-radius:\s*0\b/, ".pv-msg 又有圆角了 —— 那是给每块内容套的框");
  // 块间只用一条细线分开（与状态表同一个手法）
  assert.match(pv, /border-bottom:\s*1px solid var\(--line\)/, "块之间该用一条细线分隔");

  // ③ role 标签：纯文字，不是彩色药丸
  const role = rule(".pv-role");
  assert.match(role, /border:\s*none/, "role 又变成带框的药丸了");
  assert.match(role, /background:\s*none|background:\s*transparent|border-radius:\s*0/, "role 又有底色了");

  // ④ 元信息 chip：裸文字（靠 ::before 加分隔点）
  const chip = rule(".pv-chip");
  assert.match(chip, /border:\s*none/, "元信息又变成带框的小标签了");
  assert.match(css, /\.pv-chip \+ \.pv-chip::before/, "元信息之间没有分隔点（裸文字会连成一片）");
});

// 载荷面板的「折叠全部」（2026-10-29 用户定：「我希望有个按钮可以一键折叠全部（但没有一键展开的）」）。
//
// 那个不对称是**刻意的**，所以两头都得钉：
//   ① 折叠全部必须在（别被谁顺手删了/当成"和展开对称"给成对改了）；
//   ② **不许**长出"展开全部" —— 展开那一下会把整发请求（常含几十 KB 的 system prompt）
//      一次铺满面板，而折叠只是"收拾"。收起来永远安全，铺开需要人逐条确认。
test("载荷：有一键折叠全部，且没有一键展开", () => {
  const bar = readSource("components/PayloadBar.vue");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const script = bar.slice(0, bar.indexOf("</script>")).replace(/\/\*[\s\S]*?\*\//g, "").replace(/^\s*\/\/.*$/gm, "");
  // ⚠ tpl 要**先剥 HTML 注释**：我要断言的正是"不许出现展开全部"，而注释里写一句
  // "没有反向的展开全部"是对的（那正是在提醒后人别加）—— 不剥注释，正确的注释会让守卫假失败。
  const tpl = bar.slice(bar.indexOf("<template>")).replace(/<!--[\s\S]*?-->/g, "");

  // ① 有按钮，且它落在载荷那一页的工具栏里
  assert.match(tpl, /class="collapse-all"/, "没有「折叠全部」按钮");
  const toolbar = tpl.slice(tpl.indexOf('class="pv-toolbar"'), tpl.indexOf('id="payload-viz"'));
  assert.ok(toolbar.includes("collapse-all"), "「折叠全部」没放在载荷页的工具栏里");
  assert.match(tpl, /@click="collapseAll"/, "按钮没接 collapseAll");

  // ② 折叠的实现：**每一条都显式记成 false**（旧默认是按块长，短块会弹开；现在默认本就全收）。
  const fn = script.match(/function collapseAll\(\)[\s\S]*?\n\}/)?.[0] ?? "";
  assert.ok(fn, "找不到 collapseAll");
  assert.match(fn, /set\(i, false\)|set\([^,]+,\s*false\)/, "折叠时没把每条显式设成 false —— 短块会自己弹开");

  // ③ **没有展开全部**（用户明确不要）。这条防的是"顺手补个对称按钮"。
  assert.ok(!/展开全部|expandAll|expand-all/i.test(tpl), "多出了「展开全部」—— 用户明确不要（折叠是收拾，展开是倾泻）");
  assert.ok(!/function expandAll/.test(script), "脚本里冒出了 expandAll");

  // ④ 全收起来时禁用（别给一个点了没反应的样子）
  assert.match(tpl, /:disabled="allCollapsed"/, "全折叠后按钮没禁用（会变成点不动的死按钮）");

  assert.match(css, /\.collapse-all:disabled/, "没给禁用态样式 —— 禁用后看起来还能点");
});

// 2026-10-29 顺手修的：压缩页那个「收起」× 从前是 `@click="compactWire = null"`，
// 而 `compactWire` 是 **computed（只读）** ⇒ 赋值只打一条警告、什么都不发生。
// 这类"死按钮"不报错、不误路由，就是点下去没反应 —— 而且**构建和契约测试都看不见**。
test("压缩载荷：「收起」按钮真的能收（不是给 computed 赋值）", () => {
  const bar = readSource("components/PayloadBar.vue");
  // 那个只读赋值必须真的没了
  assert.ok(!/compactWire\s*=\s*null/.test(bar),
    "还在给只读的 compactWire 赋值 —— 按钮点下去毫无反应");
  const tpl = bar.slice(bar.indexOf("<template>")).replace(/<!--[\s\S]*?-->/g, "");
  assert.match(tpl, /@click="closeCompactPayload"/, "「收起」没接到一个真能改状态的函数");
  const script = bar.slice(0, bar.indexOf("</script>")).replace(/^\s*\/\/.*$/gm, "");
  const fn = script.match(/function closeCompactPayload\(\)[\s\S]*?\n\}/)?.[0] ?? "";
  assert.ok(fn, "找不到 closeCompactPayload");
  assert.match(fn, /closedCompactInfo\.value = props\.compactInfo/, "收起没有隐藏当前预演结果");
});

// 压缩树每行要带一段原文预览（2026-10-29 用户定：「条目不是简单的 #3 你，而是
// #3 你 XXXXX…（XXXXX 为你原始输入文本的前 n 个字符）」，为了能一眼定位；摘要块同理）。
test("压缩树：每行带原文预览（剥状态块 / 压平空白 / 截断加省略号）", () => {
  const msgs = [
    // ① 开头就是 <state> 块 —— 不剥的话每行预览都是 "state …"，等于定位不到（RP 消息很常见）
    { id: "m1", idx: 1, role: "user", summary_id: "s1",
      content: "<state 玩家状态>\nHP = 10\n</state>\n你推开门，门轴发出一声长响。" },
    // ② 只有状态块、没有正文 ⇒ 预览为空（不能退化成 "state HP = 10"）
    { id: "m2", idx: 2, role: "assistant", summary_id: "s1",
      content: "<state>\nHP = 10\n</state>" },
    // ③ 换行/连续空格要压平（单行预览），首尾空白要 trim
    { id: "m3", idx: 3, role: "user", content: "  \n\n  我靠近   那盏灯。  \n" },
    // ④ 超长要截断并加 `…`
    { id: "m4", idx: 4, role: "assistant", content: "灯".repeat(100) },
  ];
  const s1 = { id: "s1", parent_summary_id: null, type: "message", begin_message_id: "m1",
    end_message_id: "m2", blocks: 1, tokens: 40, dirty: false,
    text: "玩家推开门进入门厅，走廊尽头有一盏亮着的灯。" };
  const tree = buildCompactTree(msgs, [s1]);
  const [summary, leaf3, leaf4] = tree;

  // 摘要块：预览取**摘要自己**的正文（那一坨被压成的东西），不是原文
  assert.equal(summary.kind, "summary");
  assert.equal(summary.preview, "玩家推开门进入门厅，走廊尽头有一盏亮着的灯。");
  const kids = summary.children;
  assert.equal(kids[0].preview, "你推开门，门轴发出一声长响。", "状态块没剥掉 —— 预览会变成 'state …'");
  assert.equal(kids[1].preview, "", "只有状态块的消息，预览该是空（别把 state 内容当正文）");

  // 空白压平
  assert.equal(leaf3.preview, "我靠近 那盏灯。", "空白没压平（换行/连续空格该并成一个）");

  // 截断：40 字 + `…`
  assert.equal([...leaf4.preview].length, 41, "超长预览该是 40 字 + 省略号");
  assert.ok(leaf4.preview.endsWith("…"), "截断没加省略号");
});

// 预览的**唯一权威**：剥状态块必须复用 markdown.js 的 splitState，
// 不许在 tree.js 里另写一条正则 —— 两份实现一分岔，预览和气泡就对不上，而且没人知道该信谁。
test("压缩树：预览剥状态块复用 splitState（不另写正则）", () => {
  const tree = readSource("utils/tree.ts");
  assert.match(tree, /import\s*\{[^}]*splitState[^}]*\}\s*from\s*"\.\/markdown\.ts"/,
    "没复用 splitState —— 预览和气泡会各剥各的");
  // 不许出现第二条 state 正则（`state` 出现在正则里就说明自己另写了一套）
  const code = tree.replace(/\/\*[\s\S]*?\*\//g, "").replace(/^\s*\/\/.*$/gm, "");
  assert.ok(!/<\/state|state\|current_state/.test(code), "tree.ts 里另写了一条状态块正则 —— 该用 splitState");
});

// 压缩页也要「折叠全部」（2026-10-29 用户：「在"压缩"里，也请准备一键折叠的按钮吧」）。
//
// 这一页有两堆能折的东西：**压缩树**（目录节点）与「看载荷」拉回来的**分块列表**。
// 一个写着"全部"的按钮只该有一个含义 ⇒ 两堆一起收，禁用条件也两堆一起算。
test("压缩：有一键折叠全部，树与分块一起收，且没有一键展开", () => {
  const bar = readSource("components/PayloadBar.vue");
  const tree = readSource("components/CompactTree.vue");
  const tpl = bar.slice(bar.indexOf("<template>")).replace(/<!--[\s\S]*?-->/g, "");
  const script = bar.slice(0, bar.indexOf("</script>")).replace(/\/\*[\s\S]*?\*\//g, "").replace(/^\s*\/\/.*$/gm, "");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");

  // ① 压缩页有这个按钮，且按钮在 tree tab 里
  const treePane = tpl.slice(tpl.indexOf('id="compact-tree"'));
  assert.ok(treePane.includes('class="collapse-all"'), "压缩页没有「折叠全部」按钮");
  assert.match(treePane, /@click="collapseCompact"/, "按钮没接 collapseCompact");

  // ② 折叠状态提到了父组件：树变成**受控**的
  //    留在子组件里的话，父组件要么摸不进去、要么得靠 defineExpose 约定 —— 而且"全收了吗"
  //    这个判断会变成跨组件读取，禁用条件就没法算。
  assert.match(tree, /collapsed\??:\s*(?:Set<string>|\{[^}]*type:\s*Object)/, "CompactTree 的折叠状态没提成 prop");
  assert.match(tree, /emit\("update:collapsed"/, "CompactTree 没发 update:collapsed（父组件改不动它）");
  assert.match(tpl, /v-model:collapsed="treeCollapsed"/, "树没接上 v-model:collapsed");
  // ⚠ 发新 Set、不改传进来的那份（就地改 prop 等于绕过 update 约定）
  assert.match(tree, /new Set\(props\.collapsed\)/, "toggle 没基于 props 生成新 Set");

  // ③ 两堆一起收：树节点 + 压缩载荷分块
  const fn = script.match(/function collapseCompact\(\)[\s\S]*?\n\}/)?.[0] ?? "";
  assert.ok(fn, "找不到 collapseCompact");
  assert.match(fn, /collapsibleSet\(props\.tree\)/, "没把有孩子的树节点加进折叠集合");
  assert.match(fn, /cpNext\.set\(i, false\)|set\(i,\s*false\)/,
    "没把压缩载荷的分块显式设成 false —— 短块会自己弹开（载荷页踩过）");
  // ④ 禁用条件两堆一起算
  const all = script.match(/const compactAllCollapsed = computed\(\(\) => \{[\s\S]*?\n\}\)/)?.[0] ?? "";
  assert.ok(all, "找不到 compactAllCollapsed");
  assert.match(all, /collapsibleIds/, "禁用条件没算树");
  assert.match(all, /compactMessages/, "禁用条件没算压缩载荷那几块");

  // ⑤ 换树要**默认全部收起**（2026-11-03 用户定：压缩后的文本默认折叠，点开才看）
  assert.match(script, /function collapsibleSet\(nodes[^)]*\)/, "没有收集可折叠节点 id 的纯函数");
  assert.match(script, /watch\(\(\) => props\.tree,[\s\S]*?treeCollapsed\.value = collapsibleSet\(nodes\)/, "换树没默认全收起");
  const treeTpl = tree.slice(tree.indexOf("<template>"));
  assert.match(treeTpl, /r\.n\.kind !== 'summary' \|\| !collapsed\.has\(r\.n\.id\)/,
    "折叠的摘要还显示压缩后的预览文本");

  // ⑥ 仍然**不许**有展开全部
  assert.ok(!/展开全部|expandAll/.test(tpl), "压缩页也冒出了「展开全部」—— 用户只说要折叠");

  // ⑦ 两处折叠按钮共用同一个类（各写一套必分岔）
  assert.equal((tpl.match(/class="collapse-all"/g) ?? []).length, 2, "两个折叠按钮没用同一个类");
  assert.ok(!/pv-collapse-all|ctree-collapse-all/.test(bar + css), "还有按钮在用自己的旧类名 —— 样式会分岔");
});

// 三个 tab 的字号（2026-10-29 用户：「载荷/状态/压缩 三个字至少要大一点吧」）。
//
// ⚠ 这里有个**叠乘陷阱**：`.ws-panel` 自己 `font-size: 0.92em`，tab 的 em 是**相对它**的，
// 所以 "tab 是 0.95em" 落到根上只有 0.87em —— 比正文还小。光看声明数字（0.95 接近 1）
// 完全看不出问题，必须乘一遍。所以这条按实际声明**算有效字号**，判据也很朴素：
// **tab 不该比它标注的内容更小**（≥ 面板正文的 1em）。
test("上下文面板：三个 tab 不小于正文", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const rule = (sel) => css.match(new RegExp(`(?:^|\\n)${sel.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\s*\\{([^}]*)\\}`))?.[1] ?? "";
  const em = (text, name) => {
    const m = text.match(new RegExp(`${name}:\\s*([\\d.]+)em`));
    return m ? Number(m[1]) : NaN;
  };

  const panel = em(rule(".ws-panel"), "font-size");
  const tab = em(rule(".context-tabs .v-tab"), "font-size");
  assert.ok(Number.isFinite(panel) && Number.isFinite(tab), "读不出 .ws-panel / .context-tabs .v-tab 的 font-size");

  const effective = panel * tab; // 落到根上的有效字号
  assert.ok(effective >= 0.98,
    `tab 有效字号只有 ${effective.toFixed(2)}em（${tab}em × 面板 ${panel}em）—— 比正文还小，看着像附注`);
  // 也别大得离谱（把 tab 做得比正文大两档就是另一种失衡）
  assert.ok(effective <= 1.35, `tab 有效字号 ${effective.toFixed(2)}em 太大了 —— 这排字是导航，不该压过内容`);
  // 点击区域也要够（纵向 padding 撑高度，别只靠字号）
  const pad = em(rule(".context-tabs .v-tab"), "padding");
  assert.ok(pad >= 0.3, `tab 纵向 padding 只有 ${pad}em —— 触摸目标太小`);
});

// 撤销压缩（2026-11-01 用户定：「增加一个'删除'图标的按钮，悬停会显示为'撤销'」）。
//
// 合法性只有一份（后端 `compact.PlanUndo`：顶层都可撤；更早的会级联同层更晚的），
// 界面**只读不算** —— 这里钉的是"数据搬对了、两处都接上了、不能撤时不是死按钮"。
test("撤销压缩：树与摘要卡共用预览和提交", () => {
  const tree = readSource("components/CompactTree.vue");
  const bar = readSource("components/PayloadBar.vue");
  const ws = readSource("components/ContextWorkspace.vue");
  const app = readSource("App.vue");
  const history = readSource("composables/useHistoryActions.ts");
  const api = readSource("api/client.ts");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const treeTpl = tree.slice(tree.indexOf("<template>")).replace(/<!--[\s\S]*?-->/g, "");

  // ① 接口：DELETE 到 summaries/{id}
  assert.match(api, /undoSummary:\s*\(sid[^)]*\)\s*=>\s*call<[^>]+>\("DELETE", `\/sessions\/\$\{enc\(sid\)\}\/summaries\/\$\{enc\(sumid\)\}`/,
    "API 客户端没有 undoSummary（或方法/路径不对）");

  // ② 树行：垃圾桶图标 + 悬停"撤销" + 禁用系在 undoable 上
  assert.match(treeTpl, /class="ctree-undo"/, "压缩树行没有撤销按钮");
  assert.match(treeTpl, /:disabled="!r\.n\.undoable \|\| undoLoadingId === r\.n\.id"/, "树上的撤销按钮应在不允许撤销或正在请求时禁用");
  assert.match(treeTpl, /撤销这次压缩/, "树上的撤销按钮悬停没写「撤销」");
  assert.ok(treeTpl.includes("ICONS.trash"), "树上的撤销按钮没用垃圾桶图标");
  // 只有摘要行才有 —— 消息行（叶子）不可撤，别长出一颗灰按钮
  assert.match(treeTpl, /v-if="r\.n\.kind === 'summary'"/, "树上的撤销按钮没有限定在摘要行");

  assert.match(treeTpl, /:loading="undoLoadingId === r\.n\.id"/, "树上的撤销按钮没显示当前请求的加载态");
  // ④ 一路往上报：树 → 面板 → 工作区 → App（少一环就是点了没反应）
  assert.match(tree, /defineEmits(?:\(\[[^\]]*"undo"|<\{[^}]*undo:)/, "CompactTree 没声明 undo 事件");
  assert.match(bar, /@undo="\(id\) => emit\('undo', id\)"/, "面板没把树的 undo 往上报");
  assert.match(bar, /defineEmits(?:\(\[[^\]]*"undo"|<\{[^}]*undo:)/, "面板没声明 undo");
  assert.match(ws, /@undo="\(id\) => emit\('undo', id\)"/, "工作区没把 undo 往上报");
  assert.match(ws, /defineEmits(?:\(\[[^\]]*"undo"|<\{[^}]*undo:)/, "工作区没声明 undo");
  // App：两处都接上（摘要卡给自己那条 id；工作区把 id 透传给同一个处理函数）
  assert.match(app, /@undo="undoSummary\(row\.summary\.id\)"/, "App 没接摘要卡的 undo");
  assert.match(app, /@undo="undoSummary"/, "App 没接工作区的 undo");
  assert.match(history, /async function undoSummary\([^)]*\)/, "没有 undoSummary");
  // 撤销会让装配**变长**（那段回到原文）⇒ 三个视图都要重算，少一个就是数字不更新
  const fn = history.match(/async function undoSummary\([^)]*\)[\s\S]*?\n  \}/)?.[0] ?? "";
  assert.match(fn, /reloadWindow\(\)/, "撤销后没重拉消息列（装配变长了）");
  assert.match(fn, /refreshContext\(sid\)/, "撤销后没刷新上下文快照");
  // 失败要把后端那句话原样给人看
  assert.match(fn, /errText\(err\)/, "撤销失败时没显示出后端给的说明");
  // 更早的压缩要先预览、带级联警告，再删
  assert.match(fn, /api\.undoPreview\(/, "撤销前没有拿级联预览");
  assert.match(fn, /askConfirm\(/, "级联撤销没弹警告");
  assert.match(fn, /preview\.count > 1/, "没有按级联数量决定是否警告");
  assert.match(fn, /同时撤销同层更晚/, "警告没解释会连带撤销什么");

  // ⑤ 禁用态必须显式压暗（否则是个"看起来能点"的死按钮）
  assert.match(css, /\.ctree-undo:disabled/, "树上撤销按钮没给禁用样式");
  assert.match(css, /\.ctree-undo:disabled\s*\{[^}]*opacity/, "禁用态没压暗");
});

// 数据层：`buildCompactTree` 要把后端的 undoable/level 搬到树上（界面不自己判）。
test("撤销压缩：树节点原样搬后端的 undoable / level", () => {
  const msgs = [
    { id: "m1", idx: 1, role: "user", content: "a".repeat(10), summary_id: "s1" },
    { id: "m2", idx: 2, role: "assistant", content: "b".repeat(10), summary_id: "s1" },
    { id: "m3", idx: 3, role: "user", content: "c" },
  ];
  // 后端算了：s1 在第 2 层、可撤。
  const s1 = { id: "s1", parent_summary_id: null, type: "summary", begin_message_id: "m1",
    end_message_id: "m2", blocks: 1, tokens: 9, dirty: false, text: "梗概", level: 2, undoable: true };
  const tree = buildCompactTree(msgs, [s1]);
  const top = tree[0];
  assert.equal(top.kind, "summary");
  assert.equal(top.undoable, true, "undoable 没搬到树上");
  assert.equal(top.level, 2, "level 没搬到树上");

  // 后端没给（缺席）⇒ 不能撤。这是唯一口径：`!!s.undoable`。
  s1.undoable = undefined;
  const tree2 = buildCompactTree(msgs, [s1]);
  assert.equal(tree2[0].undoable, false, "undoable 缺席时该按不可撤处理");

  // 消息节点没有撤销这回事。
  const leaf = tree2.find((n) => n.kind === "message");
  assert.ok(leaf, "该有一条消息叶子");
  assert.ok(!leaf.undoable, "消息节点不该带 undoable");
});

test("载荷预览：面板里可开关；关掉不请求，偏好与输入预演分开", () => {
  const bar = readSource("components/PayloadBar.vue");
  const app = readSource("App.vue");
  const prefs = readSource("utils/prefs.ts");
  assert.match(bar, /const preview = ref\(payloadPreviewOn\(\)\)/, "载荷面板没有自己的预览开关");
  assert.match(bar, /emit\("preview"/, "载荷开关没把变化报给 App");
  const ctxSrc = readSource("composables/useContextWorkspace.ts");
  assert.match(ctxSrc, /payloadPreviewOn\(\)/, "载荷请求没检查载荷预览开关");
  assert.match(ctxSrc, /function onPayloadPreview\([^)]*\)/, "上下文 composable 没接载荷预览开关");
  assert.match(prefs, /payload_preview: true/, "前端缺省没有 payload_preview（默认应开）");
});

// 2026-11-11 用户报：上下文工作区里载荷与状态两个 tab 不能上下滚，压缩可以。
// 根因是这两个 pane 只写了 overscroll-behavior、没写 overflow-y；压缩的滚动者是最内层
// `.compact-preview-pane`，所以只有它正常。
test("上下文工作区：载荷/状态面板自己滚，压缩交给最内层 pane", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(css, /#payload-pane,\s*#state-view\s*\{[^}]*overflow-y:\s*auto/, "载荷/状态没有自己的纵向滚动");
  assert.match(css, /#compact-tree\s*\{[^}]*overflow:\s*hidden/, "压缩面板不该自己滚（内层 pane 才是滚动者）");
});

// MD3 第五刀（2026-11-06）：上下文工作区（载荷 / 状态 / 压缩 / 分段 / 修洞）。
test("上下文工作区 MD3：primary tabs / 载荷行 / 状态 / 压缩树 / 高级压缩", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");

  const bar = readSource("components/PayloadBar.vue");
  assert.match(bar, /<VTabs[\s\S]*?class="context-tabs"/, "上下文 tab 不是 VTabs");
  assert.match(css, /\.context-tabs \.v-tab \{/, "找不到上下文 tab 规则");

  assert.match(css, /\.pv-head \{[^}]*min-height:\s*2\.5em/, "载荷行头不是 40dp");
  assert.match(css, /\.pv-head:hover \{[^}]*--md-on-surface[^}]*6%/, "载荷行头没有状态层");
  assert.match(css, /\.pv-role \{[^}]*font-size:\s*var\(--md-type-label-small\)/, "role 标签不是 label-small");
  assert.match(css, /\.pv-content \{[^}]*font-size:\s*var\(--md-type-body-medium\)/, "载荷正文不是 body-medium");

  assert.match(css, /#state-view h3 \{[^}]*color:\s*var\(--md-primary\)/, "状态表名不是 primary");
  assert.match(css, /#state-view \.state-row \{[^}]*var\(--md-outline-variant\)/, "状态行分隔线不是 outline-variant");

  assert.match(css, /\.ctree-row \{[^}]*border-radius:\s*var\(--md-shape-sm\)/, "压缩树行不是 MD3 圆角");
  assert.match(css, /\.ctree-row\.sum \.ctree-bar \{[^}]*var\(--md-primary\)/, "摘要容量条不是 primary 色调");
  assert.match(css, /\.ctree-undo \{[^}]*width:\s*2em[^}]*border-radius:\s*var\(--md-shape-full\)/, "撤销键不是 32dp 圆形");

  assert.match(css, /\.adv-progress \{[^}]*height:\s*4px[^}]*var\(--md-surface-container-highest\)/, "高级压缩进度条不是 MD3");
  assert.match(css, /\.adv-progress i \{[^}]*background:\s*var\(--md-primary\)/, "进度填充不是 primary");
  assert.match(css, /\.adv-holes \{[^}]*background:\s*var\(--md-error-container\)/, "空洞提示不是 error-container");
  assert.match(css, /\.adv-chunk \{[^}]*min-height:\s*2\.5em/, "chunk 行不是 40dp");
  assert.match(css, /\.adv-dot\.running \{[^}]*background:\s*var\(--md-primary\)/, "运行中点不是 primary");
  assert.match(css, /\.ws-draft-note \{[^}]*background:\s*var\(--md-surface-container-low\)/, "草稿提示不是 MD3 容器");
});
