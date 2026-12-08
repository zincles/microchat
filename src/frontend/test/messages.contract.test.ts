import { strict as assert } from "node:assert";
import { test } from "node:test";
import { splitState } from "../src/utils/markdown.ts";
import {
  buildChatRows,
  buildToolTimeline,
  rerollTargetLive,
  bubbleText,
  editRerollTarget,
  latestPromptFor,
  seededMissingRuns,
  toolSources,
} from "../src/utils/chatrows.ts";
import {
  formatThinkLabel,
  formatStatusLine,
  formatCost,
  usageMetrics,
  identityLabel,
  assistantIdentity,
  formatLatency,
  formatSpeed,
  nativeToolLabel,
  nativeToolsLabel,
  nativeToolsTitle,
  toolRunHint,
  sourceLabel,
} from "../src/utils/format.ts";
import {
  rememberWindow,
  recallWindow,
  forgetWindow,
  WINDOW_CACHE_MAX,
  WINDOW_CACHE_ROWS_MAX,
} from "../src/utils/windowcache.ts";
import {
  computeSegments,
  windowStart,
  prevWindowStart,
  alignWindowFrom,
  olderCount,
  runsToFetch,
} from "../src/utils/chatrows.ts";
import { readSource, readGlobalCss } from "./helpers/contractSource.ts";

const sum = (id, b, e, parent = null, dirty = false) => ({
  id, parent_summary_id: parent, begin_idx: b, end_idx: e, text: `S${id}`, dirty,
});

test("思考折叠抬头：reasoning_ms 换算秒；无值回退", () => {
  assert.equal(formatThinkLabel(2100), "思考过程（2.1s）");
  assert.equal(formatThinkLabel(null), "思考过程");
});

// 成本与气泡脚注（2026-10-20）：OpenRouter 在 `usage.cost` 里报实扣金额，直连渠道不报。
// 证伪点：① 把"没数据"显示成 $0.00（说谎，直连渠道全中）；② 便宜模型的单发被两位小数抹成 $0.00
// （deepseek-v4.1-flash 一发就是 0.0004 量级）；③ 把 reasoning 当额外开销加上去（它是 completion 的子集）。
test("formatCost：便宜模型给 4 位小数；没数据回空串（不是 $0.00）", () => {
  assert.equal(formatCost(0), "$0");              // 免费模型：真的 0
  assert.equal(formatCost(0.0004), "$0.0004");    // 便宜模型单发
  assert.equal(formatCost(0.001234), "$0.0012");
  assert.equal(formatCost(0.0123), "$0.01");      // ≥1 分 ⇒ 两位
  assert.equal(formatCost(1.5), "$1.50");
  assert.equal(formatCost(null), "");             // 直连渠道不报 ⇒ 什么都不显示
  assert.equal(formatCost(undefined), "");
  assert.equal(formatCost("0.5"), "");            // 不是数字 ⇒ 当没有
});

test("用量边注：同组显示总数与子集，短数不改变明细里的原值", () => {
  const metrics = usageMetrics({ prompt_tokens: 6585, completion_tokens: 945, cached_tokens: 0, reasoning_tokens: 333, cost_usd: 0.0012 }, { reasoningMs: 1234, durationMs: 10000 });
  assert.deepEqual(metrics.map(m => m.text), ["输入 6.5K（缓存 0）", "输出 945（思考 333）", "费用 $0.0012", "首字 1.2 秒", "平均 94.5 token/秒"]);
  assert.match(metrics[0].detail, /6,585 token.*含缓存 0 token/);
  assert.match(metrics[3].detail, /1\.234 秒.*首段正文/);
  assert.match(metrics[4].detail, /94\.5 token\/秒.*总耗时 10 秒/);
});

test("用量边注：未报告的维度不造零，总数缺失也不吞掉已报告的子项", () => {
  assert.deepEqual(usageMetrics(null), []);
  assert.deepEqual(usageMetrics({}), []);
  assert.deepEqual(usageMetrics({ cached_tokens: 80, reasoning_tokens: 30, cost_usd: 0 }).map(m => m.text), ["缓存 80", "思考 30", "费用 $0"]);
  assert.deepEqual(usageMetrics(null, { reasoningMs: 0 }).map(m => m.text), ["首字 0.0 秒"]);
});

test("署名与编号不混入工具类型；首字和速度只用实际计量", () => {
  assert.equal(identityLabel("你", 3), "你 #3");
  assert.equal(identityLabel("", 3), "#3");
  assert.equal(identityLabel("你", undefined), "你");
  assert.equal(assistantIdentity("助手", 2), "助手 · #2");
  assert.equal(assistantIdentity("主持人", 4), "主持人 · #4");
  assert.equal(assistantIdentity("助手", null), "助手");
  assert.equal(assistantIdentity("", null), "");
  assert.equal(formatLatency(1234), "1.2 秒");
  assert.equal(formatLatency(null), "");
  assert.equal(formatSpeed({ completion_tokens: 50 }, 1000), "50 token/秒");
  assert.equal(formatSpeed({ completion_tokens: 50 }, 0), "");
  assert.equal(formatSpeed({ completion_tokens: 0 }, 1000), "");
  assert.equal(formatSpeed({ completion_tokens: 12, reasoning_tokens: 66 }, 2587), "4.6 token/秒"); // 不从输出里再减思考
});

test("状态行：助手 + phase/耗时；上下文占用不在这行（2026-10-28 挪去右上角的环）", () => {
  const line = formatStatusLine({ phase: "streaming", elapsedMs: 300, agent: "默认助手" });
  assert.ok(line.includes("默认助手"));
  assert.ok(line.includes("生成中"));
  assert.ok(line.includes("0.3 秒"));
  assert.ok(!line.includes("streaming") && !line.includes("300ms"), "状态行还留着机器词");
  assert.ok(!line.includes("dummy/m")); // 模型不再出现在状态行（单处归属：顶栏左上）
  // 上下文占用整块搬走了：这行里不许再出现 used/budget/超预算（两处都显示同一个数字，
  // 只会让两处都可能过期）。
  assert.ok(!line.includes("上下文"));
  assert.ok(!line.includes("超预算"));
  assert.ok(!formatStatusLine({ phase: "idle" }).includes("上下文"));
});

test("分段：顶层摘要吃一段（端点序号来自接口）；孩子不另露；空档按消息段走", () => {
  const segs = computeSegments(6, [sum("c", 2, 3, "s"), sum("s", 2, 4)]);
  assert.deepEqual(segs.map((x) => x.kind), ["msg", "summary", "msg", "msg"]);
  assert.deepEqual(segs.map((x) => x.b ?? x.idx), [1, 2, 5, 6]);
  // 端点缺（悬空）= 不折；span 越界（快照滞后）= 按 total 夹住
  assert.deepEqual(computeSegments(3, [{ id: "x", begin_idx: undefined, end_idx: undefined }]).map((x) => x.idx), [1, 2, 3]);
  const clamped = computeSegments(3, [sum("y", 2, 9)]);
  assert.equal(clamped[1].kind, "summary");
  assert.equal(clamped[1].e, 3);
});

test("窗口：首屏取最后 N 段；往回一页 N 段；结构变了对回段边界", () => {
  const segs = computeSegments(6, [sum("s", 2, 4)]); // [m1, sum2-4, m5, m6]
  assert.equal(windowStart(segs, 2), 5);
  assert.equal(windowStart(segs, 4), 1);
  assert.equal(prevWindowStart(segs, 5, 2), 1);
  assert.equal(prevWindowStart(segs, 1, 2), 1); // 已到最老
  assert.equal(olderCount(segs, 5), 2);
  assert.equal(olderCount(segs, 1), 0);
  // 压缩把它并成 s(1-6)：原窗口起点 5 落在卡里 ⇒ 提到 1
  assert.equal(alignWindowFrom(computeSegments(6, [sum("s", 1, 6)]), 5, 2), 1);
  // 删除砍到 2 条：起点 5 越过末尾 ⇒ 回到最后一页
  assert.equal(alignWindowFrom(computeSegments(2, []), 5, 2), 1);
});

test("要拉的区间：摘要段跳过；尾巴开区间（吸收总数快照滞后）", () => {
  const segs = computeSegments(8, [sum("s", 3, 5)]); // [m1, m2, sum3-5, m6, m7, m8]
  assert.deepEqual(runsToFetch(segs, 1, Infinity), [[1, 2], [6, Infinity]]);
  assert.deepEqual(runsToFetch(segs, 4, 7), [[6, 7]]); // 窗口起点落在摘要里：只取消息段
  const noSum = computeSegments(5, []);
  assert.deepEqual(runsToFetch(noSum, 3, 4), [[3, 4]]);
  // 最后一段是摘要（理论上不该有）：尾巴不开区间，别把被盖的原文顺手拉了
  const tailSum = computeSegments(3, [sum("t", 2, 3)]);
  assert.deepEqual(runsToFetch(tailSum, 1, Infinity), [[1, 1]]);
});

test("渲染行：卡（展开才带原文）+ 编号 + 库外尾巴顺延", () => {
  const segs = computeSegments(4, [sum("s", 2, 3)]);
  const messages = [
    { id: "m1", idx: 1, content: "一" },
    { id: "m4", idx: 4, content: "四" },
    { id: "tmp", content: "刚发的" },
    { id: "stream", content: "", stream: true },
    { id: "err", content: "失败：x", noIdx: true },
  ];
  const rows = buildChatRows({ segments: segs, windowFrom: 1, messages, summaryMsgs: new Map() });
  assert.deepEqual(rows.map((r) => r.kind), ["msg", "summary", "msg", "msg", "msg", "msg"]);
  assert.equal(rows[1].key, "sum-s");
  assert.equal(rows[1].fromIdx, 2);
  assert.equal(rows[1].toIdx, 3);
  assert.equal(rows[1].rows, null); // 没展开 ⇒ 没有原文
  assert.equal(rows[1].loading, false);
  assert.deepEqual(rows.filter((r) => r.kind === "msg").map((r) => r.displayIdx), [1, 4, 5, 6, null]);
  // 展开后（ready）带原文；loading 态也标出来
  const loaded = new Map([["s", { state: "ready", rows: [{ msg: { id: "m2", idx: 2 }, displayIdx: 2 }] }]]);
  const rows2 = buildChatRows({ segments: segs, windowFrom: 1, messages, summaryMsgs: loaded });
  assert.equal(rows2[1].rows.length, 1);
  const loading = new Map([["s", { state: "loading" }]]);
  assert.equal(buildChatRows({ segments: segs, windowFrom: 1, messages, summaryMsgs: loading })[1].loading, true);
  // 窗口起点在卡后面：卡不进渲染行；窗口外的老消息也不许冒出来
  const rows3 = buildChatRows({ segments: segs, windowFrom: 4, messages, summaryMsgs: new Map() });
  assert.deepEqual(rows3.map((r) => r.kind), ["msg", "msg", "msg", "msg"]);
  assert.deepEqual(rows3.map((r) => r.displayIdx), [4, 5, 6, null]);
});

// 重摇期间的显示（2026-10-17 用户定）：点下 ⟳ 就**立刻**切空白 + 「正在输出…」，
// 旧正文一直挂到第一帧才被换掉"有点丑"。证伪点：live 时回落 msg.content（又把旧正文挂回去）、
// startingId 对不上也当 live（清错了别的消息）、摇完了还判 live（该显示库内正文/候选）。
test("重摇：正在摇的那条 = 刚落手（startingId）或后端说 running", () => {
  const msg = { messageId: "m1", content: "旧正文" };
  assert.equal(rerollTargetLive(msg, {}), false);
  assert.equal(rerollTargetLive(msg, { startingId: "m1" }), true);          // 刚点下、状态还没回来
  assert.equal(rerollTargetLive(msg, { startingId: "m2" }), false);        // 别的消息不受影响
  assert.equal(rerollTargetLive(msg, { state: { active: true, running: true, target_message_id: "m1" } }), true);
  assert.equal(rerollTargetLive(msg, { state: { active: true, running: false, target_message_id: "m1" } }), false); // 摇完了
  assert.equal(rerollTargetLive(msg, { state: { active: false, running: true, target_message_id: "m1" } }), false);
  assert.equal(rerollTargetLive({ messageId: null, content: "x" }, { startingId: null }), false); // 库外那条（还没 id）
});

// 最新 AI 回复底部的「编辑最新 Prompt」入口：A-B-C-D-E-F ⇒ 编辑 E，不用翻回去点 E。
test("最新 Prompt：A-B-C-D-E-F 指向 E；只在尾条 AI 上给按钮", () => {
  const list = [
    { id: "a", role: "user" }, { id: "b", role: "assistant" },
    { id: "c", role: "user" }, { id: "d", role: "assistant" },
    { id: "e", role: "user" }, { id: "f", role: "assistant" },
  ];
  assert.equal(latestPromptFor(list), "e");
  assert.equal(latestPromptFor([{ id: "u", role: "user" }]), null);
  assert.equal(latestPromptFor([{ id: "a", role: "assistant" }]), null);
  const app = readSource("App.vue");
  assert.match(app, /const latestPromptId = computed\(\(\) => latestPromptFor\(vueMessages\.value\)\)/,
    "App 没算最新 Prompt");
  assert.match(app, /:prompt-id="row\.msg\.messageId === lastMsgId \? latestPromptId : null"/,
    "没把 Prompt id 交给尾条 AI");
});

// 编辑后「保存并重摇」的合法位置（2026-11-02 用户定）：
// 只有尾条 assistant、或紧挨着它的前一条 user（例如 user2 后面只剩 AI2）可以；
// 编辑 user1 不行 —— 它后面还跟着多条消息，重摇尾条 AI2 跟 user1 没关系。
test("编辑后能否重摇：尾条 assistant 或它前面的那条 user", () => {
  const list = [
    { id: "u1", role: "user" },
    { id: "a1", role: "assistant" },
    { id: "u2", role: "user" },
    { id: "a2", role: "assistant" },
  ];
  assert.equal(editRerollTarget(list, "a2"), "a2");
  assert.equal(editRerollTarget(list, "u2"), "a2"); // 用户2 保存后重摇 AI2
  assert.equal(editRerollTarget(list, "u1"), null);
  assert.equal(editRerollTarget(list, "a1"), null);
  assert.equal(editRerollTarget(list.slice(0, 3), "u2"), null, "后面没有 assistant 时不该给重摇");
  assert.equal(editRerollTarget(list, "missing"), null);
});

test("气泡正文：合成流 > 正在摇的那条（空白起步）> 库内字段", () => {
  const stored = { messageId: "m1", content: "旧正文", reasoning: "旧思考" };
  assert.equal(bubbleText(stored, { live: true, previewText: "" }), "");   // 摇的过程中还没有字 ⇒ 空（不是旧正文）
  assert.equal(bubbleText(stored, { live: true, previewText: null }), "");
  assert.equal(bubbleText(stored, { live: true, previewText: "新的一版" }), "新的一版");
  assert.equal(bubbleText(stored, { live: false }), "旧正文");              // 不摇 ⇒ 库内正文
  assert.equal(bubbleText(stored, { field: "reasoning", live: false }), "旧思考"); // 思考各读各的字段
  const streamRow = { stream: true, content: "", reasoning: "" };
  assert.equal(bubbleText(streamRow, { streamText: "正在吐" }), "正在吐"); // 一轮的合成流优先
  assert.equal(bubbleText(streamRow, { streamText: null }), "");
  const sending = { ...streamRow, phase: "sending" };
  assert.equal(bubbleText(sending, { streamText: "上一轮已删除的正文" }), "");
  assert.equal(bubbleText(sending, { field: "reasoning", streamText: "上一轮已删除的思考" }), "");
});

test("工具状态：无/1/2/3，标题列出工具", () => {
  assert.equal(nativeToolsLabel([]), "工具：无");
  assert.equal(nativeToolsLabel(undefined), "工具：无");
  assert.equal(nativeToolsLabel(["x_search"]), "工具：1");
  assert.equal(nativeToolsLabel(["x_search", "web_search", "code_execution"]), "工具：3");
  assert.equal(nativeToolLabel("x_search"), "X 搜索");
  assert.equal(nativeToolLabel("unknown_tool"), "unknown_tool");
  assert.ok(nativeToolsTitle(["x_search", "web_search"]).includes("X 搜索"));
  assert.ok(nativeToolsTitle([]).includes("没有可用"));

  const tools = readSource("components/ToolsMenu.vue");
  const composer = readSource("components/Composer.vue");
  const app = readSource("App.vue");
  assert.match(tools, /tool-check/, "工具菜单没有勾选框");
  assert.match(tools, /emit\("toggle"/, "工具菜单没有切换事件");
  assert.match(composer, /nativeToolsDisabled/, "Composer 没接已关闭工具");
  assert.match(app, /toggleNativeTool/, "App 没有保存工具选择");
  assert.match(app, /native_tools_disabled/, "App 没读会话的工具开关");
});

// 消息编辑走独立模态（2026-11-02 用户定）：不把旧气泡就地换成 textarea；/edit 也不再弹原生 prompt。
test("消息编辑：应用内模态，不就地改气泡", () => {
  const app = readSource("App.vue");
  const history = readSource("composables/useHistoryActions.ts");
  const bubble = readSource("components/MessageBubble.vue");
  const modal = readSource("components/MessageEditor.vue");
  const css = readGlobalCss();
  assert.ok(!/inline-edit|inline-input/.test(bubble), "气泡里还留着就地编辑的 textarea");
  assert.ok(!/window\.prompt/.test(app), "/edit 还在用原生 prompt");
  assert.match(app, /<MessageEditor/, "App 没挂消息编辑器");
  assert.match(app, /@edit="onBubbleEdit"/, "气泡的 edit 事件没接上");
  assert.match(history, /function onBubbleEdit\([^)]*\)/, "没有 onBubbleEdit");
  assert.match(modal, /<VDialog/, "消息编辑没有用 Vuetify VDialog（会被左侧栏压住）");
  assert.match(modal, /attach="#app"/, "VDialog 没挂到 #app（全屏/移动端包含块会错）");
  assert.match(modal, /<VCard/, "消息编辑没有用 Vuetify 卡片壳");
  assert.match(modal, /<VTextarea/, "正文/思考输入没有用 Vuetify VTextarea");
  assert.match(modal, /class="message-edit-foot"/, "保存/退出没有独立底栏");
  assert.match(modal, /保存并重摇/, "没有「保存并重摇」");
  assert.match(modal, /function toggleExpanded\(\)/, "没有网页全屏切换");
  assert.match(modal, /ICONS\.maximize/, "全屏按钮没有图标");
  assert.ok(!/requestFullscreen|document\.fullscreenElement|fullscreenchange/.test(modal),
    "还在用浏览器 Fullscreen API（会占整块屏幕）");
  assert.match(modal, /@click="save\(true\)"/, "「保存并重摇」没走带 reroll 的保存");
  assert.match(modal, /<VCardActions[^>]*class="message-edit-foot"/, "保存/退出没有 Vuetify 底栏");
  assert.match(history, /editRerollTarget\(vueMessages\.value, mid\)/, "没有判断这条编辑后能不能重摇");
  assert.match(history, /rerollable: !!rerollTargetId/, "没有把可重摇状态带给编辑器");
  assert.match(app, /:rerollable="messageEditTarget\.rerollable"/, "没把 rerollable 传给编辑器");
  assert.match(css, /\.message-edit-dialog\.expanded \.v-overlay__content \{[^}]*width:\s*100%[^}]*height:\s*100%/s,
    "网页全屏没有铺满 #app（不是浏览器全屏）");
  assert.match(css, /\.message-edit-field \{[^}]*flex:\s*1 1 auto[^}]*min-height:\s*0/s,
    "文本框没有撑满剩余高度");
});

test("消息窗口：默认 5 段，设置里可改，首屏与加载更多共用", () => {
  const app = readSource("App.vue");
  const windowSrc = readSource("composables/useSessionWindow.ts");
  const settings = readSource("components/SettingsModal.vue");
  assert.match(windowSrc, /const windowLimit = ref\(5\)/, "消息窗口默认不是 5");
  assert.match(windowSrc, /windowStart\(segments, limit\)/, "首屏没用可配置窗口");
  assert.match(windowSrc, /limit = windowLimit\.value/, "窗口取数没有默认取 history_window");
  assert.match(app, /history_window/, "App 没从 chat 配置读 history_window");
  assert.match(settings, /v-model="chat\.history_window"/, "设置里没有首屏消息数输入");
});

// —— 高延迟（1s+ RTT）下的界面口径（2026-11-05）——
// 目标不是"让网络变快"，而是**别让等待凭空多出一个来回**，也别让旧数据在新语境里挂着。

test("窗口取数：尾部种子已覆盖时不再补发", () => {
  const seeded = [{ idx: 6 }, { idx: 7 }, { idx: 8 }];
  // 窗口正好是最后几条（最常见的形状）⇒ 第二拍是空的
  assert.deepEqual(seededMissingRuns([[6, Infinity]], seeded), []);
  assert.deepEqual(seededMissingRuns([[6, 8]], seeded), []);
  // 窗口比种子更老 ⇒ 只补老的一段，别把种子覆盖的部分再要一遍
  assert.deepEqual(seededMissingRuns([[1, Infinity]], seeded), [[1, 5]]);
  assert.deepEqual(seededMissingRuns([[1, 5], [6, 8]], seeded), [[1, 5]]);
  // 没有种子（加载更多那条路）⇒ 原样要
  assert.deepEqual(seededMissingRuns([[1, 3]], []), [[1, 3]]);
  assert.deepEqual(seededMissingRuns([[4, Infinity]], []), [[4, Infinity]]);
});

// 回看缓存（2026-11-05 用户定：「切换不同对话时，最好也预留缓存吧」）。
//
// 存的是"上一屏"（消息行 + 段 + 窗口起点）；切回时 0 RTT 画出来，再后台对账。
// 三个必须成立的性质：命中不脏缓存（存/取都拷贝）、LRU 有上限、删会话能清掉。
test("回看缓存：拷贝进出、LRU 上限、可遗忘", () => {
  const cache = new Map();
  const rows = [{ id: "m1" }, { id: "m2" }];
  rememberWindow(cache, "a", { rows, segments: [{ kind: "msg", idx: 1 }], windowFrom: 1 });
  // 改动传进去的原数组不该改到缓存（remember 拷贝）
  rows.push({ id: "m3" });
  // recall 返回副本
  const got = recallWindow(cache, "a");
  assert.equal(got.rows.length, 2, "remember 没做拷贝");
  got.rows.push({ id: "x" });
  assert.equal(recallWindow(cache, "a").rows.length, 2, "recall 没做拷贝");
  assert.equal(recallWindow(cache, "nope"), null, "未命中的会话该回 null");

  // LRU：填满上限后最老的被挤掉；命中会触碰（重新排到最新）
  for (let i = 0; i < WINDOW_CACHE_MAX; i++) rememberWindow(cache, `k${i}`, { rows: [], segments: [], windowFrom: 1 });
  recallWindow(cache, "k0"); // 触碰 => k1 变成最老
  rememberWindow(cache, "brand-new", { rows: [], segments: [], windowFrom: 1 });
  assert.equal(recallWindow(cache, "k1"), null, "超上限没有淘汰最老的");
  assert.ok(recallWindow(cache, "k0"), "命中触碰之后仍被误淘汰");

  forgetWindow(cache, "k0");
  assert.equal(recallWindow(cache, "k0"), null, "forgetWindow 没删掉");

  // 翻过上百页的长会话不缓存（几 MB 正文挂内存里不值当，而且只存后半段会让窗口起点对不上）
  const big = new Map();
  rememberWindow(big, "big", {
    rows: Array.from({ length: WINDOW_CACHE_ROWS_MAX + 1 }, (_, i) => ({ id: String(i) })),
    segments: [], windowFrom: 1,
  });
  assert.equal(recallWindow(big, "big"), null, "超长窗口不该缓存");
});

// MD3 第三刀（2026-11-05）：消息区（气泡 / 思考 / 摘要卡 / 操作行 / 代码块）。
test("消息区 MD3：中性灰用户气泡、思考容器、卡片摘要与代码容器", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");

  assert.match(css, /\.msg\.user \{[^}]*background:\s*var\(--md-surface-container-high\)/, "用户气泡不是 Gemini 中性灰容器");
  assert.match(css, /\.msg\.user \{[^}]*color:\s*var\(--md-on-surface\)/, "用户气泡正文色不是 on-surface");
  assert.match(css, /\.msg\.user \{[^}]*border-radius:\s*var\(--md-shape-lg\) var\(--md-shape-lg\) var\(--md-shape-xs\)/, "用户气泡不是 16dp/4dp 尾巴圆角");
  assert.match(css, /\.msg \.think \{[^}]*background:\s*var\(--md-surface-container-low\)/, "思考折叠不是 MD3 容器");
  assert.match(css, /\.sum-block \{[^}]*background:\s*var\(--md-surface-container-low\)/, "摘要卡不是 MD3 卡片");
  assert.match(css, /\.sum-block \{[^}]*box-shadow:\s*var\(--md-elev-1\)/, "摘要卡没有 elevation 1");
  assert.match(css, /\.msg \.text code \{[^}]*background:\s*var\(--md-surface-container-high\)/, "行内代码不是 MD3 容器色");
  assert.match(css, /\.msg \.text pre \{[^}]*border:\s*1px solid var\(--md-outline-variant\)/, "代码块没有 MD3 描边");
  assert.match(css, /\.stream-cursor \{[^}]*background:\s*var\(--md-primary\)/, "流式光标不是 primary");
  const app = readSource("App.vue");
  assert.match(app, /<VBtn[\s\S]*?id="load-more"[\s\S]*?variant="outlined"/, "加载更多不是 VBtn outlined");
});

test("工具状态：上游 kind/state 翻成一句人话", () => {
  assert.equal(toolRunHint({ kind: "web_search", state: "searching" }), "正在搜索网页…");
  assert.equal(toolRunHint({ kind: "web_search", state: "completed" }), "网页搜索完成，正在整理结果…");
  assert.equal(toolRunHint({ kind: "x_search", state: "searching" }), "正在搜索 X…");
  // xAI 的代码执行事件名是 code_interpreter，工具 id 是 code_execution。
  assert.equal(toolRunHint({ kind: "code_interpreter", state: "interpreting" }), "正在执行代码…");
  assert.equal(toolRunHint({ kind: "code_execution", state: "in_progress" }), "正在调用代码执行…");
  assert.equal(toolRunHint(null), "");
});

test("来源标签：引用序号退回域名，正常标题照用", () => {
  assert.equal(sourceLabel("https://www.example.com/a", "1"), "example.com");
  assert.equal(sourceLabel("https://example.com/a", "Example News"), "Example News");
  assert.equal(sourceLabel("not-a-url"), "not-a-url");
});

test("工具来源：多次搜索合并时按 URL 去重", () => {
  const sources = toolSources([
    { sources: [{ url: "https://a.example/1", title: "A" }, { url: "https://b.example/2" }] },
    { sources: [{ url: "https://a.example/1", title: "A2" }, { url: "https://c.example/3" }] },
  ]);
  assert.deepEqual(sources.map((source) => source.url), [
    "https://a.example/1", "https://b.example/2", "https://c.example/3",
  ]);
  assert.equal(sources[0].title, "A");
  assert.deepEqual(toolSources(null), []);
});

test("消息列和主滚动区预留滚动槽", () => {
  const css = readGlobalCss();
  assert.match(css, /#messages-vue \{[^}]*scrollbar-gutter:\s*stable both-edges/, "消息列没有稳定滚动条槽");
  assert.match(css, /#session-list, \.settings-body, \.ctx-pane, #payload-pane, #state-view,[\s\S]*scrollbar-gutter:\s*stable/, "会话/设置/上下文主滚动区没有稳定槽");
});

test("工具摘要：中文名称、来源和状态成段换行，查询词缩略", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(css, /\.msg \.tool-card > summary\s*\{[^}]*flex-wrap:\s*wrap/, "工具标签行没有允许整项换行");
  assert.match(css, /\.msg \.tool-card-name, \.msg \.tool-card-source, \.msg \.tool-issue, \.msg \.tool-pending, \.msg \.tool-card-count\s*\{[^}]*white-space:\s*nowrap/, "工具标签会被逐字挤断");
  assert.match(css, /\.msg \.tool-card-query\s*\{[^}]*min-width:\s*0[^}]*text-overflow:\s*ellipsis/, "长查询没有收缩省略");
});

test("工具时间线：按原始字节位置分隔正文，状态块不挪动工具卡", () => {
  const preface = "  <state>HP=7</state>甲🙂";
  const middle = "乙🚉";
  const first = { body_offset: Buffer.byteLength(preface), tool_name: "web_search" };
  const second = { body_offset: Buffer.byteLength(preface + middle), tool_name: "web_search" };
  const { cleaned, projection } = splitState(preface + middle + "丙。", true);
  assert.deepEqual(buildToolTimeline(cleaned, [second, first], projection), [
    { kind: "text", text: "甲🙂" }, { kind: "tool", tool: first },
    { kind: "text", text: "乙🚉" }, { kind: "tool", tool: second },
    { kind: "text", text: "丙。" },
  ]);
  // SSE 可能先拿到两个工具，打字机还没显示中间段；第二张卡不能提前堆到第一张旁边。
  const live = splitState(preface, true);
  assert.deepEqual(buildToolTimeline(live.cleaned, [first, second], live.projection, true), [
    { kind: "text", text: "甲🙂" }, { kind: "tool", tool: first },
  ]);
});

test("老工具的 rune 位置仍可还原，未记录位置不冒充时间点", () => {
  const tool = { tool_name: "web_search", text_offset: 2 };
  assert.deepEqual(buildToolTimeline("甲😀后。", [tool, { tool_name: "web_search" }]), [
    { kind: "text", text: "甲😀" }, { kind: "tool", tool }, { kind: "text", text: "后。" },
  ]);
});

test("终帧把搜索列到整段正文之后时，仍用流式阶段记录的位置", () => {
  const first = "先查😀。";
  const tail = "再给出结论。";
  const body = `<state>HP=7</state>${first}${tail}`;
  const { cleaned, projection } = splitState(body, true);
  const tool = { tool_name: "web_search", body_offset: Buffer.byteLength(body), text_offset: 4 };
  assert.deepEqual(buildToolTimeline(cleaned, [tool], projection), [
    { kind: "text", text: first }, { kind: "tool", tool }, { kind: "text", text: tail },
  ]);
});
