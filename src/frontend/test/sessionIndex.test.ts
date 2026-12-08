import assert from "node:assert/strict";
import test from "node:test";
import type { SessionView, UpdateSessionRequest } from "../src/api/types.ts";
import { useSessionIndex } from "../src/composables/useSessionIndex.ts";

function session(id: string, model: string, agent = "a"): SessionView {
  return {
    id, model, provider: "dummy", agent_id: agent, title: id, favorite: false,
    thinking_level: "", native_tools_disabled: [], request_overrides: {}, system_prompt: "",
    created_at: 1, updated_at: 1, messages: 2,
    turn: { phase: "idle", elapsed_ms: 0, chars: 0, thinking_chars: 0 },
  };
}

test("会话变更通知作废在途列表，迟到的旧结果不会回退当前配置", async () => {
  const replies = [Promise.withResolvers<SessionView[]>(), Promise.withResolvers<SessionView[]>()];
  let calls = 0;
  const index = useSessionIndex({ listSessions: () => replies[calls++].promise, patchSession: async () => assert.fail("不应写入") });
  index.seed([session("active", "old")]);
  const old = index.refresh();
  const shared = index.refresh();
  index.invalidate();
  const latest = index.refresh();
  replies[1].resolve([session("active", "new", "b")]);
  await latest;
  replies[0].resolve([session("active", "old")]);
  assert.deepEqual(await Promise.all([old, shared]), [null, null]);
  assert.equal(calls, 2);
  assert.equal(index.sessions.value[0].model, "new");
  assert.equal(index.sessions.value[0].agent_id, "b");
});

test("同一会话的配置按操作顺序保存，失败只撤回该会话的乐观字段", async () => {
  const first = Promise.withResolvers<SessionView>();
  const second = Promise.withResolvers<SessionView>();
  const secondStarted = Promise.withResolvers<void>();
  const writes: UpdateSessionRequest[] = [];
  const original = session("active", "old");
  const other = session("other", "other-model");
  const index = useSessionIndex({
    listSessions: async () => [original, other],
    patchSession(id, body) {
      assert.equal(id, "active");
      writes.push(body);
      if (writes.length === 1) return first.promise;
      secondStarted.resolve();
      return second.promise;
    },
  });
  index.seed([original, other]);
  const changeModel = index.patch("active", { model: "new" });
  const favorite = index.patch("active", { favorite: true }, { favorite: true });
  assert.deepEqual(writes, [{ model: "new" }]);
  first.resolve({ ...original, model: "new" });
  await changeModel;
  await secondStarted.promise;
  assert.deepEqual(index.sessions.value.map((item) => [item.id, item.model, item.favorite]), [["active", "new", true], ["other", "other-model", false]]);
  second.reject(new Error("离线"));
  await assert.rejects(favorite, /离线/);
  assert.equal(index.sessions.value[0].model, "new");
  assert.equal(index.sessions.value[0].favorite, false);
});

test("删除完成后，在途列表不会把旧会话带回来", async () => {
  const first = Promise.withResolvers<SessionView[]>();
  const index = useSessionIndex({ listSessions: () => first.promise, patchSession: async () => assert.fail("不应写入") });
  const archived = session("deleted", "old");
  index.seed([archived]);
  const pending = index.refresh();
  index.forget("deleted");
  first.resolve([archived]);
  assert.equal(await pending, null);
  assert.deepEqual(index.sessions.value, []);
});
