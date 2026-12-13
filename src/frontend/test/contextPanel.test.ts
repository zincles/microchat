import assert from "node:assert/strict";
import { test } from "node:test";
import type { ContextUsage, TaskBoard, TaskRecord } from "../src/api/types.ts";
import { contextUsageRows } from "../src/utils/format.ts";
import { activeTaskGroups, hasActiveTasks } from "../src/utils/tasks.ts";

const usage: ContextUsage = {
  used_tokens: 9857, budget_tokens: 995904, remaining_tokens: 986047,
  trigger_tokens: 796723, ctx_len: 1000000, max_output: 4096,
  estimated: true, last_prompt_tokens: 0, ratio: 1.3, over_budget: false,
};

test("上下文面板分别显示精确估算额度和上游实报，未取得实报时不显示零", () => {
  assert.deepEqual(Object.fromEntries(contextUsageRows(usage)), {
    "剩余可用": "986,047 tokens", "自动压缩阈值": "796,723 tokens", "上次实际用量": "暂无实报",
  });
  const over = { ...usage, used_tokens: 1000000, remaining_tokens: -4096, over_budget: true, last_prompt_tokens: 9942 };
  assert.deepEqual(Object.fromEntries(contextUsageRows(over)), {
    "剩余可用": "0 tokens", "自动压缩阈值": "796,723 tokens", "上次实际用量": "9,942 tokens",
  });
  assert.deepEqual(contextUsageRows(null), []);
});

function task(id: string, fields: Partial<TaskRecord> = {}): TaskRecord {
  return { id, title: id, kind: "turn", group: "llm", outcome: "进行中", started_at: 1000, cancelable: true, ...fields };
}

test("任务面板保留全部活跃记录、父子层级与无父记录，完成的任务立即消失", () => {
  const children = Array.from({ length: 14 }, (_, i) => task(`chunk-${i}`, { kind: "compact", parent_id: "job" }));
  const parent = task("job", { kind: "compact_job" });
  const detached = task("detached", { kind: "compact", parent_id: "finished" });
  const plain = task("model-refresh", { kind: "refresh_models", group: "plain", cancelable: false });
  const finished = task("finished", { kind: "compact_job", finished_at: 1200, outcome: "成功" });
  const board: TaskBoard = { now: 2000, running: children.length + 3, tasks: [plain, ...children, finished, parent, detached], queues: [] };
  const groups = activeTaskGroups(board);
  assert.deepEqual(groups.map(g => g.label), ["模型调用", "其他任务"]);
  assert.deepEqual(groups[0].items.map(t => [t.id, t.depth]), [
    [parent.id, 0], ...children.map(t => [t.id, 1]), [detached.id, 0],
  ]);
  assert.deepEqual(groups[1].items, [{ ...plain, depth: 0 }]);
  assert.ok(groups[0].items.every(t => t.cancelable));
  const after = activeTaskGroups({ ...board, running: 0, tasks: board.tasks.map(t => ({ ...t, finished_at: 2200 })) });
  assert.deepEqual(after, []);
});

test("自动更新等待所有活跃 Task 和队列结束，未知任务状态也不放行", () => {
  assert.equal(hasActiveTasks(null), true);
  const activeTask: TaskBoard = {
    now: 2000, running: 1, tasks: [task("turn")], queues: [],
  };
  assert.equal(hasActiveTasks(activeTask), true);
  const activeQueue: TaskBoard = {
    now: 2000, running: 0, tasks: [],
    queues: [{ id: "q", kind: "compact", group: "plain", title: "压缩", index: 1, total: 1, state: "进行中", started_at: 1000 }],
  };
  assert.equal(hasActiveTasks(activeQueue), true);
  const idle: TaskBoard = {
    now: 2000, running: 0, tasks: [task("done", { finished_at: 1500, outcome: "成功" })],
    queues: [{ id: "q", kind: "compact", group: "plain", title: "压缩", index: 1, total: 1, state: "成功", started_at: 1000, finished_at: 1500 }],
  };
  assert.equal(hasActiveTasks(idle), false);
});
