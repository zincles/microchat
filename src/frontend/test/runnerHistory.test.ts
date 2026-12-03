import assert from "node:assert/strict";
import test from "node:test";
import type { RunnerMessage } from "../src/api/types.ts";
import { mergeLatestRunnerHistory, prependRunnerHistory } from "../src/utils/runnerHistory.ts";

const message = (id: string, text = id): RunnerMessage => ({ id, role: "assistant", text });

test("旧页按顺序前插，重复边界不替换已渲染的正文", () => {
  const current = { messages: [message("b"), message("c")], before: "cursor-2" };
  const result = prependRunnerHistory(current, { messages: [message("a"), message("b")], before: "cursor-1" });
  assert.deepEqual(result.messages.map(({ id }) => id), ["a", "b", "c"]);
  assert.equal(result.messages[1], current.messages[0]);
  assert.equal(result.messages[2], current.messages[1]);
  assert.equal(result.before, "cursor-1");
});

test("刷新较新消息后保留已加载的旧页与未改变的渲染对象", () => {
  const current = { messages: [message("a"), message("b"), message("c")], before: "original" };
  const latest = { messages: [message("b"), message("c", "edited"), message("d")], before: "new" };
  const result = mergeLatestRunnerHistory(current, latest);
  assert.deepEqual(result.messages.map(({ text }) => text), ["a", "b", "edited", "d"]);
  assert.equal(result.messages[0], current.messages[0]);
  assert.equal(result.messages[1], current.messages[1]);
  assert.equal(result.messages[2], latest.messages[1]);
  assert.equal(result.before, "original");
});

test("无交集的最新页不能拼接到旧页后漏掉中间的消息", () => {
  const current = { messages: [message("a")], before: "original" };
  const latest = { messages: [message("d")], before: "gap" };
  assert.deepEqual(mergeLatestRunnerHistory(current, latest), latest);
});
