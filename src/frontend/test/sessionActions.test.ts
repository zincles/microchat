import assert from "node:assert/strict";
import { test } from "node:test";
import { shallowRef } from "vue";
import type { Session, UpdateSessionRequest } from "../src/api/types.ts";
import { useSessionActions } from "../src/composables/useSessionActions.ts";

function draftActions(patchSession: (id: string, body: UpdateSessionRequest) => Promise<Session>) {
  const scope = { id: "a", generation: 1 };
  const notices: string[] = [];
  const fail = () => { throw new Error("测试只执行保存覆盖"); };
  const actions = useSessionActions({
    api: { copySession: fail, exportSession: fail, deleteSession: fail },
    toast: (msg) => { notices.push(msg); },
    getSessionID: () => scope.id,
    getEpoch: () => scope.generation,
    patchSession,
    overlaysRef: shallowRef(null),
    refreshSessionsBar: fail,
    getSessionsCache: fail,
    enterSession: fail,
    startDraft: fail,
    backToChat: fail,
    forgetCachedWindow: fail,
  });
  return { scope, notices, ...actions };
}

const session = (request_overrides: Record<string, unknown>): Session => ({
  id: "a", title: "会话", provider: "dummy", model: "dummy", agent_id: "default", favorite: false,
  system_prompt: "", thinking_level: "", native_tools_disabled: [], request_overrides,
  created_at: 0, updated_at: 0,
});

test("同一世代的保存返回服务端规范化结果，保存完成后恢复操作", async () => {
  const view = draftActions(async (id, body) => {
    assert.equal(id, "a");
    assert.deepEqual(body, { request_overrides: { temperature: 0.45 } });
    return session({ temperature: 0.5 });
  });
  const save = view.saveRequestOverrides({ temperature: 0.45 });
  assert.equal(view.savingRequestOverrides.has("a"), true);
  assert.deepEqual(await save, { temperature: 0.5 });
  assert.equal(view.savingRequestOverrides.has("a"), false);
});

test("切走后又回到同一会话也不能把旧保存当成当前草稿回执", async () => {
  let finish!: (value: Session) => void;
  const view = draftActions(() => new Promise(resolve => { finish = resolve; }));
  const first = view.saveRequestOverrides({ temperature: 0.45 });
  view.scope.generation += 2;
  finish(session({ temperature: 0.45 }));
  assert.equal(await first, null);
  assert.deepEqual(view.notices, []);
  assert.equal(view.savingRequestOverrides.has("a"), false);
});
