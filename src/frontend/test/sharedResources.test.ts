import assert from "node:assert/strict";
import test from "node:test";
import { setImmediate } from "node:timers/promises";
import type { FlowRunTrace, ModelListItem, TaskBoard } from "../src/api/types.ts";
import { installBrowser } from "./helpers/browser.ts";

function trace(sid: string): FlowRunTrace {
  return { session_id: sid, status: "running", active_llm_calls: 1, active_node_id: "model", started_at: 1, duration_ms: 0, steps: [] };
}

test("工作流轮询合并并发读取，切会话取消请求并只展示新会话快照", async (t) => {
  const browser = installBrowser(t);
  const { shallowRef } = await import("vue");
  const { useFlowTrace } = await import("../src/composables/useFlowTrace.ts");
  const sid = shallowRef<string | null>("a");
  const calls: Array<{ id: string; signal: AbortSignal; resolve: (trace: FlowRunTrace) => void }> = [];
  let resource!: { state: Readonly<{ value: { trace: FlowRunTrace | null; loading: boolean; error: string } }>; refresh(): Promise<void> };
  await browser.mount({
    setup() {
      resource = useFlowTrace(() => sid.value, (id, signal) => new Promise(resolve => calls.push({ id, signal, resolve })));
      return () => null;
    },
  });
  await resource.refresh();
  assert.deepEqual(calls.map(call => call.id), ["a"]);
  sid.value = "b";
  assert.equal(calls[0].signal.aborted, true);
  assert.equal(resource.state.value.loading, true);
  assert.deepEqual(calls.map(call => call.id), ["a", "b"]);
  calls[1].resolve(trace("b"));
  calls[0].resolve(trace("a"));
  await setImmediate();
  assert.equal(resource.state.value.trace?.session_id, "b");
  sid.value = null;
  await resource.refresh();
  assert.equal(resource.state.value.trace, null);
  assert.equal(calls.length, 2);
});

function model(id: string): ModelListItem {
  return { provider: "p", provider_name: null, upstream_id: id, name: id, display_name: null, thinking_levels: [], replay_reasoning: false };
}

test("模型目录共享缓存，渠道变更期间的旧响应不会进入任一选择器", async () => {
  const { modelsLibrary } = await import("../src/composables/modelsLibrary.ts");
  const replies = [Promise.withResolvers<ModelListItem[]>(), Promise.withResolvers<ModelListItem[]>()];
  let reads = 0;
  const api = { models: () => replies[reads++].promise };
  const chat = modelsLibrary(api);
  const settings = modelsLibrary(api);
  const chatRead = chat.refresh();
  const settingsRead = settings.refresh();
  await setImmediate();
  assert.equal(reads, 1);
  const refresh = chat.refresh(true);
  replies[0].resolve([model("old")]);
  await setImmediate();
  assert.equal(chat.snapshot.value, null);
  assert.equal(reads, 2);
  const fresh = [model("new")];
  replies[1].resolve(fresh);
  assert.deepEqual(await Promise.all([chatRead, settingsRead, refresh, settings.refresh()]), [fresh, fresh, fresh, fresh]);
  assert.deepEqual(await chat.refresh(), fresh);
  assert.equal(reads, 2);
});

function board(sid: string): TaskBoard {
  return {
    running: 1, now: 1, queues: [],
    tasks: [{ id: sid, session: sid, kind: "turn", group: "llm", title: "生成", started_at: 0, outcome: "进行中" }],
  };
}

test("任务轮询跳过重叠节拍，连续写入只补读一次，失败清空两处忙碌状态", async (t) => {
  const { useTasks } = await import("../src/composables/useTasks.ts");
  t.mock.timers.enable({ apis: ["setInterval"] });
  const calls: Array<{ signal?: AbortSignal; read: PromiseWithResolvers<TaskBoard> }> = [];
  const tasks = useTasks({
    api: {
      tasks(signal) {
        const read = Promise.withResolvers<TaskBoard>();
        calls.push({ signal, read });
        return read.promise;
      },
      async cancelTask() { return { canceled: true }; },
      async cancelQueue() { throw new Error("意外取消队列"); },
    },
    toast: () => {},
  });
  t.after(tasks.stopPolling);
  tasks.startPolling();
  t.mock.timers.tick(6000);
  assert.equal(calls.length, 1);
  await tasks.cancelTask("a");
  await tasks.refreshTasks();
  calls[0].read.resolve(board("a"));
  await setImmediate();
  assert.equal(calls.length, 2);
  assert.deepEqual(tasks.busyIds.value, []);
  calls[1].read.resolve(board("b"));
  await setImmediate();
  assert.equal(tasks.taskBoard.value?.running, 1);
  assert.deepEqual(tasks.busyIds.value, ["b"]);
  t.mock.timers.tick(2000);
  calls[2].read.reject(new Error("服务不可用"));
  await setImmediate();
  assert.equal(tasks.taskBoard.value, null);
  assert.deepEqual(tasks.busyIds.value, []);
  t.mock.timers.tick(2000);
  tasks.stopPolling();
  assert.equal(calls[3].signal?.aborted, true);
  calls[3].read.resolve(board("late"));
  await setImmediate();
  assert.deepEqual(tasks.busyIds.value, []);
});
