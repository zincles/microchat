import assert from "node:assert/strict";
import { setImmediate } from "node:timers/promises";
import test, { type TestContext } from "node:test";
import { effectScope, shallowRef } from "vue";
import type { ContextUsage, LastPayload, MacroReport, StateView } from "../src/api/types.ts";
import { useContextWorkspace, type ContextWorkspaceDeps } from "../src/composables/useContextWorkspace.ts";

function state(value: string): StateView {
  return { session: [], effective: {}, tables: { global: { value } } };
}

function wire(sid: string): LastPayload {
  return { method: "POST", url: `https://example.test/${sid}`, headers: {}, body: {}, at: 0 };
}

function workspace(t: TestContext, overrides: Partial<ContextWorkspaceDeps["api"]> = {}) {
  const session = shallowRef<string | null>("a");
  const visible = shallowRef(false);
  const flow = shallowRef(false);
  const preview = shallowRef(true);
  const calls: string[] = [];
  const api: ContextWorkspaceDeps["api"] = {
    async outgoingPreview(sid, content) {
      assert.equal(content, "");
      calls.push(`history:${sid}`);
      return wire(sid);
    },
    async sessionState(sid) {
      calls.push(`state:${sid}`);
      return state(sid);
    },
    async messageRanges(sid, ranges, capture) {
      assert.deepEqual(ranges, [[1, 0]]);
      calls.push(`messages:${sid}`);
      capture("same");
      return [];
    },
    async listSummaries(sid, capture) {
      calls.push(`summaries:${sid}`);
      capture("same");
      return [];
    },
    async context(sid): Promise<ContextUsage> {
      calls.push(`usage:${sid}`);
      return {
        used_tokens: 12, budget_tokens: 120, trigger_tokens: 100, remaining_tokens: 108,
        ctx_len: 140, max_output: 20, ratio: 0.1, estimated: true, last_prompt_tokens: 11, over_budget: false,
      };
    },
    async sessionMacros(sid) {
      calls.push(`macros:${sid}`);
      return { macros: [], usage: [], total: 0 };
    },
    ...overrides,
  };
  let epoch = 0;
  const scope = effectScope();
  t.after(() => scope.stop());
  const context = scope.run(() => useContextWorkspace({
    api, toast: () => {},
    getSessionID: () => session.value,
    getEpoch: () => epoch,
    isDraft: () => session.value === null,
    isFlow: () => flow.value,
    isVisible: () => visible.value,
    payloadPreviewOn: () => preview.value,
    reloadWindow: async () => { calls.push("window"); return true; },
  }))!;
  function selectSession(sid: string | null) {
    epoch++;
    context.resetContextRequests();
    session.value = sid;
  }
  return { context, calls, session, visible, flow, preview, selectSession };
}

test("只读取当前可见页的元数据，环占用随会话身份读取", async (t) => {
  const { context, calls, session, visible, flow, selectSession } = workspace(t);
  context.onPayloadTab("state");
  await setImmediate();
  assert.deepEqual(calls.splice(0), ["usage:a"]);
  assert.equal(context.contextUsage.value?.used_tokens, 12);
  assert.deepEqual(context.stateTables.value, {});

  visible.value = true;
  await setImmediate();
  assert.deepEqual(calls.splice(0), ["state:a"]);
  assert.deepEqual(context.stateTables.value, state("a").tables);

  context.onPayloadTab("logs");
  await setImmediate();
  assert.deepEqual(calls.splice(0), []);
  context.onPayloadTab("tree");
  await setImmediate();
  assert.deepEqual(calls.splice(0), ["messages:a", "summaries:a"]);
  assert.deepEqual(context.tree.value, []);

  selectSession(null);
  await setImmediate();
  assert.equal(context.contextUsage.value, null);
  assert.equal(context.tree.value, null);
  assert.deepEqual(calls.splice(0), []);
  session.value = "new";
  await setImmediate();
  assert.deepEqual(calls.splice(0), ["usage:new", "messages:new", "summaries:new"]);

  flow.value = true;
  selectSession("flow");
  context.refreshContext();
  context.openMacros();
  await setImmediate();
  assert.deepEqual(calls, []);
  assert.equal(context.contextUsage.value, null);
});

test("在飞世界状态只共享一次读取，写入作废旧响应并合并为一次补读", async (t) => {
  const old = Promise.withResolvers<StateView>();
  const newer = Promise.withResolvers<StateView>();
  const requests: string[] = [];
  const { context, visible } = workspace(t, {
    sessionState(sid) {
      requests.push(sid);
      return requests.length === 1 ? old.promise : newer.promise;
    },
  });
  context.onPayloadTab("state");
  visible.value = true;
  await setImmediate();
  context.onPayloadTab("logs");
  await setImmediate();
  context.onPayloadTab("state");
  await setImmediate();
  assert.deepEqual(requests, ["a"]);
  assert.equal(context.stateLoading.value, true);

  context.refreshContext("a");
  context.refreshContext("a");
  await setImmediate();
  assert.deepEqual(requests, ["a"]);
  old.resolve(state("旧值"));
  await setImmediate();
  assert.deepEqual(requests, ["a", "a"]);
  assert.deepEqual(context.stateTables.value, {});
  assert.equal(context.stateLoading.value, true);

  newer.resolve(state("新值"));
  await setImmediate();
  assert.deepEqual(context.stateTables.value, state("新值").tables);
  assert.equal(context.stateLoading.value, false);

  visible.value = false;
  context.refreshContext("a");
  await setImmediate();
  assert.deepEqual(requests, ["a", "a"]);
  visible.value = true;
  await setImmediate();
  assert.deepEqual(requests, ["a", "a", "a"]);
});

test("切换会话丢弃迟到的历史预览，并保留成功响应的 30 秒缓存", async (t) => {
  const old = Promise.withResolvers<LastPayload>();
  const requests: string[] = [];
  let now = 1_000;
  t.mock.method(Date, "now", () => now);
  const { context, visible, selectSession } = workspace(t, {
    async outgoingPreview(sid) {
      requests.push(sid);
      return requests.length === 1 ? old.promise : wire(sid);
    },
  });
  visible.value = true;
  await setImmediate();
  selectSession("b");
  await setImmediate();
  old.resolve(wire("迟到的 a"));
  await setImmediate();
  assert.deepEqual(context.historyWire.value, wire("b"));

  selectSession("a");
  await setImmediate();
  assert.deepEqual(context.historyWire.value, wire("a"));
  selectSession("b");
  await setImmediate();
  assert.deepEqual(requests, ["a", "b", "a"]);
  assert.deepEqual(context.historyWire.value, wire("b"));

  now += 30_000;
  context.onPayloadTab("logs");
  await setImmediate();
  context.onPayloadTab("payload");
  await setImmediate();
  assert.deepEqual(requests, ["a", "b", "a", "b"]);
});

test("请求预览关闭时拒收在飞结果，重新开启后按需请求", async (t) => {
  const old = Promise.withResolvers<LastPayload>();
  const requests: string[] = [];
  const { context, visible, preview } = workspace(t, {
    async outgoingPreview(sid) {
      requests.push(sid);
      return requests.length === 1 ? old.promise : wire(sid);
    },
  });
  visible.value = true;
  await setImmediate();
  preview.value = false;
  context.onPayloadPreview(false);
  old.resolve(wire("已关闭"));
  await setImmediate();
  assert.equal(context.historyWire.value, null);
  assert.equal(context.historyLoading.value, false);
  assert.deepEqual(requests, ["a"]);

  preview.value = true;
  await setImmediate();
  assert.deepEqual(requests, ["a", "a"]);
  assert.deepEqual(context.historyWire.value, wire("a"));
});

test("宏只在首次打开后才随同一会话更新，换会话重新按需加载", async (t) => {
  const stale = Promise.withResolvers<MacroReport>();
  const requests: string[] = [];
  const { context, selectSession } = workspace(t, {
    async sessionMacros(sid) {
      requests.push(sid);
      return requests.length === 1 ? stale.promise : { macros: [], usage: [], total: requests.length };
    },
  });
  context.refreshContext();
  context.refreshMacros();
  await setImmediate();
  assert.deepEqual(requests, []);
  context.openMacros();
  context.openMacros();
  await setImmediate();
  assert.deepEqual(requests, ["a"]);
  context.refreshMacros();
  stale.resolve({ macros: [], usage: [], total: 99 });
  await setImmediate();
  assert.equal(context.macroReport.value?.total, 2);
  assert.deepEqual(requests, ["a", "a"]);

  selectSession("b");
  context.refreshContext();
  await setImmediate();
  assert.equal(context.macroReport.value, null);
  assert.deepEqual(requests, ["a", "a"]);
  context.openMacros();
  await setImmediate();
  assert.deepEqual(requests, ["a", "a", "b"]);
});

test("压缩树拒绝混合的历史版本，重新打开和分段压缩完成后重读", async (t) => {
  let revision = "old";
  const { context, calls, visible } = workspace(t, {
    async listSummaries(_sid, capture) {
      capture(revision);
      return [];
    },
  });
  visible.value = true;
  context.onPayloadTab("tree");
  await setImmediate();
  assert.equal(context.tree.value, null);
  assert.match(context.treeError.value, /读取期间历史已更新/);

  revision = "same";
  context.onPayloadTab("logs");
  await setImmediate();
  context.onPayloadTab("tree");
  await setImmediate();
  assert.deepEqual(context.tree.value, []);
  assert.equal(context.treeError.value, "");
  calls.length = 0;

  await context.onAdvancedDone();
  await setImmediate();
  assert.deepEqual(calls, ["window", "messages:a", "usage:a"]);
});
