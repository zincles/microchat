import assert from "node:assert/strict";
import test from "node:test";
import { JSDOM } from "jsdom";
import type { RunnerControl } from "../src/composables/useRunnerControl.ts";
import type { RunnerConversationRequest, RunnerConversationView } from "../src/api/types.ts";

test("切换 Runner 视图及轮询失败后，已受理的会话创建只提交一次", async (t) => {
  const { window } = new JSDOM('<div id="app"></div>', { url: "https://runner-control.test/" });
  Object.defineProperty(window, "isSecureContext", { value: true });
  window.localStorage.setItem("mc_api", `${window.location.origin}/api/v1`);
  for (const [name, value] of Object.entries({ window, document: window.document, localStorage: window.localStorage,
    location: window.location, Element: window.Element, SVGElement: window.SVGElement })) {
    const old = Object.getOwnPropertyDescriptor(globalThis, name);
    Object.defineProperty(globalThis, name, { configurable: true, value });
    t.after(() => { if (old) Object.defineProperty(globalThis, name, old); else Reflect.deleteProperty(globalThis, name); });
  }

  const session: RunnerConversationView = { session_id: "new-session", title: "本机会话" };
  const firstPoll = Promise.withResolvers<Response>();
  const bodies: RunnerConversationRequest[] = [];
  let polls = 0;
  let accessDenied = false;
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-MicroChat-Runner-Control"), null);
    assert.equal(headers.get("X-MicroChat-Runner-Access"), null);
    if (init.method === "POST") {
      assert.equal(new URL(url).pathname, "/api/v1/runners/device/conversation");
      if (accessDenied) return Response.json({ error: "forbidden" }, { status: 403 });
      bodies.push(JSON.parse(String(init.body)));
      return Response.json({ id: "created-job" }, { status: 202 });
    }
    assert.equal(new URL(url).pathname, "/api/v1/runners/device/conversation/created-job");
    return ++polls === 1 ? firstPoll.promise : Response.json({ state: "done", result: session });
  });

  // DOM 运行时在加载时读取 document，等测试 DOM 就绪后再导入 Vue。
  const { createApp, h, nextTick, shallowRef } = await import("vue");
  const { provideRunnerControl, useRunnerControl } = await import("../src/composables/useRunnerControl.ts");
  const selected = shallowRef("first");
  const completed: RunnerConversationView[] = [];
  let control!: RunnerControl;
  const consumer = { setup() { control = useRunnerControl(); return () => h("div"); } };
  const app = createApp({ setup() {
    provideRunnerControl((_runner, _request, result) => { completed.push(result); });
    return () => h(consumer, { key: selected.value });
  } });
  app.mount(window.document.querySelector("#app")!);
  t.after(() => app.unmount());
  const request: RunnerConversationRequest = { action: "create", agent_id: "omp", workspace_id: "project" };
  const first = control.run("device", request);
  selected.value = "reopened";
  await nextTick();
  const shared = control.run("device", { ...request });
  await assert.rejects(control.run("device", { ...request, workspace_id: "other" }), /仍有 Runner 请求/);
  const dropped = [assert.rejects(first, /不会重复发送/), assert.rejects(shared, /不会重复发送/)];
  firstPoll.resolve(Response.json({ error: "temporarily unavailable" }, { status: 502 }));
  await Promise.all(dropped);

  assert.equal(control.pending("device")?.id, "created-job");
  assert.deepEqual(await control.run("device", request), session);
  assert.deepEqual(bodies, [request]);
  assert.deepEqual(completed, [session]);
  assert.equal(control.pending("device"), undefined);
  assert.deepEqual(Object.keys(window.localStorage), ["mc_api"]);

  accessDenied = true;
  await assert.rejects(control.run("device", request), /当前无法控制此设备.*可信的 HTTPS 反向代理/);
  assert.equal(control.pending("device"), undefined);
  window.localStorage.setItem("mc_api", "https://different-origin.test/api/v1");
  await assert.rejects(control.run("device", request), /API 与网页同源/);
});
