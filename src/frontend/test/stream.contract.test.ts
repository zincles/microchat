import { strict as assert } from "node:assert";
import { test } from "node:test";
import { mergeStreamSlice } from "../src/api/client.ts";
import {
  typewriterDuration,
  revealCount,
  TYPEWRITER_DEFAULT_MS,
  TYPEWRITER_MIN_MS,
  TYPEWRITER_MAX_MS,
} from "../src/utils/typewriter.ts";
import { readGlobalCss, readSource } from "./helpers/contractSource.ts";

test("游标读推进：UTF-8 正文和思考使用独立的不回退游标", () => {
  const empty = { text: "", reasoning: "" };
  const cur = { from: 0, thinkFrom: 0 };
  const first = mergeStreamSlice(empty, cur, { text: "你好", thinking: "", next: 6, think_next: 0, done: false });
  const second = mergeStreamSlice(first, first.cur, { text: "，世界", thinking: "想", next: 15, think_next: 3, done: false });
  assert.equal(second.text, "你好，世界");
  assert.equal(second.reasoning, "想");
  assert.deepEqual(second.cur, { from: 15, thinkFrom: 3 });
  const stale = mergeStreamSlice(second, second.cur, { text: "你好", thinking: "", next: 6, think_next: 0, done: false });
  assert.deepEqual(stale, second);
});

test("流式合并：正常追加 + 游标推进", () => {
  const a1 = mergeStreamSlice({ text: "你", reasoning: "想" }, { from: 3, thinkFrom: 3 },
    { text: "好", from: 3, next: 6, thinking: "了", think_from: 3, think_next: 6, done: false });
  assert.deepEqual(a1, { text: "你好", reasoning: "想了", cur: { from: 6, thinkFrom: 6 }, gap: false });
});

test("流式合并：同一个游标重复读不重复追加", () => {
  const same = mergeStreamSlice({ text: "你好", reasoning: "想了" }, { from: 6, thinkFrom: 6 },
    { text: "好", from: 3, next: 6, thinking: "了", think_from: 3, think_next: 6, done: false });
  assert.deepEqual(same, { text: "你好", reasoning: "想了", cur: { from: 6, thinkFrom: 6 }, gap: false });
});

test("流式合并：迟到的旧帧不回退，有缺口时保留已消费的游标", () => {
  const acc = { text: "甲🙂乙", reasoning: "思考" };
  const cur = { from: 10, thinkFrom: 6 };
  const stale = mergeStreamSlice(acc, cur, { text: "甲🙂", from: 0, next: 7, thinking: "思", think_from: 0, think_next: 3, done: false });
  assert.deepEqual(stale, { ...acc, cur, gap: false });
  const gap = mergeStreamSlice(acc, cur, { text: "戊", from: 13, next: 16, thinking: "中", think_from: 6, think_next: 9, done: false });
  assert.deepEqual(gap, { ...acc, cur, gap: true });
});

test("流式合并：重叠从 UTF-8 字节游标裁去，保留模型真的重复的字", () => {
  const replay = mergeStreamSlice({ text: "甲🙂乙", reasoning: "想🧠" }, { from: 10, thinkFrom: 7 },
    { text: "🙂乙乙🍵", from: 3, next: 17, thinking: "🧠后续", think_from: 3, think_next: 13, done: false });
  assert.deepEqual(replay, { text: "甲🙂乙乙🍵", reasoning: "想🧠后续", cur: { from: 17, thinkFrom: 13 }, gap: false });
});

// 流式打字机（2026-11-03 用户定）：后端一块一块到，前端把这一块摊在几帧里露出。
test("打字机：按前后两包的到达间隔决定这一拍的速度；线性露出", () => {
  assert.equal(typewriterDuration(0), TYPEWRITER_DEFAULT_MS); // 第一包没有上一包
  assert.equal(typewriterDuration(20), TYPEWRITER_MIN_MS);
  assert.equal(typewriterDuration(100), 100);
  assert.equal(typewriterDuration(500), 500); // 0s→0.5s 这一拍摊 0.5s
  assert.equal(typewriterDuration(700), 700); // 0.5s→1.2s 这一拍摊 0.7s
  assert.equal(typewriterDuration(5000), TYPEWRITER_MAX_MS);
  assert.equal(revealCount(0, 100, 0, 300), 0);
  assert.equal(revealCount(0, 100, 150, 300), 50);
  assert.equal(revealCount(0, 100, 300, 300), 100);
  assert.equal(revealCount(40, 100, 999, 300), 100);

  const app = readSource("App.vue");
  const turnSrc = readSource("composables/useTurnStream.ts");
  const rerollSrc = readSource("composables/useReroll.ts");
  const tw = readSource("composables/useTypewriter.ts");
  assert.match(tw, /const streamDisplay = ref\(/, "没有打字机显示状态");
  assert.match(turnSrc, /setStreamTarget\(merged\.text, merged\.reasoning\)/, "轮询到字后没进打字机");
  assert.match(rerollSrc, /streamText: streamDisplay\.value\.text/, "气泡还在直接吞整块");
  assert.match(tw, /const gap = twLastAt \? start - twLastAt : 0/, "没有按上一包到这一包的真实间隔计时");
  assert.match(tw, /duration: typewriterDuration\(gap\)/, "打字时长不是按包间隔算的");
  assert.ok(((app.match(/setStreamTarget\(/g) ?? []).length + (turnSrc.match(/setStreamTarget\(/g) ?? []).length + (rerollSrc.match(/setStreamTarget\(/g) ?? []).length) >= 2, "重摇候选流没接打字机");
  assert.match(rerollSrc, /previewText: streamDisplay\.value\.text/, "重摇气泡没读打字机前缀");
  assert.match(tw, /requestAnimationFrame|requestFrame/, "没有逐帧推进");
  assert.ok(!/streamDisplay\.value\.reasoning \|\| m\.reasoning/.test(app),
    "思考还回落到完整 target —— 会整块瞬间冒出");
  const bubble = readSource("components/MessageBubble.vue");
  const css = readGlobalCss();
  assert.match(bubble, /(className = "stream-cursor"|class="stream-cursor")/, "流式正文没有终端光标");
  assert.match(bubble, /createTreeWalker\(textEl\.value, NodeFilter\.SHOW_TEXT/, "光标没贴在最后一个文字节点后");
  assert.match(bubble, /正在向后端发送请求/, "没有发送中状态");
  assert.match(bubble, /等待 Provider 响应/, "没有等待 Provider 状态");
  assert.match(css, /\.stream-cursor \{[^}]*position:\s*absolute[^}]*animation:\s*stream-cursor-blink/, "终端光标不是绝对定位的稳定覆盖层/不闪");
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)[\s\S]{0,160}\.stream-cursor/, "减少动效时没兜底");
});

test("流式合并：服务端从 0 重放整段时替换而不是重复追加", () => {
  const replay = mergeStreamSlice(
    { text: "hello", reasoning: "think" },
    { from: 5, thinkFrom: 5 },
    { text: "hello world", thinking: "think more", next: 11, think_next: 10, done: false },
  );
  assert.deepEqual(replay, {
    text: "hello world", reasoning: "think more",
    cur: { from: 11, thinkFrom: 10 }, gap: false,
  });
  const delta = mergeStreamSlice(
    { text: "he", reasoning: "th" },
    { from: 2, thinkFrom: 2 },
    { text: "llo", thinking: "ink", next: 5, think_next: 5, done: false },
  );
  assert.equal(delta.text, "hello");
  assert.equal(delta.reasoning, "think");
});

test("流式合并：一条游标推进时另一条重复回放也不重复追加", () => {
  const merged = mergeStreamSlice(
    { text: "正文", reasoning: "思考" },
    { from: 6, thinkFrom: 6 },
    { text: "正文", thinking: "继续", next: 6, think_next: 12, done: false },
  );
  assert.deepEqual(merged, {
    text: "正文", reasoning: "思考继续",
    cur: { from: 6, thinkFrom: 12 }, gap: false,
  });
});
