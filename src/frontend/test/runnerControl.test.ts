import assert from "node:assert/strict";
import test from "node:test";
import { installBrowser } from "./helpers/browser.ts";
import type { RunnerControl } from "../src/composables/useRunnerControl.ts";
import type { RunnerConversationRequest, RunnerConversationView } from "../src/api/types.ts";

test("私网 HTTP 同源访问无需凭据；切换视图及轮询失败不重复提交 Runner 请求", async (t) => {
  const browser = installBrowser(t, { url: "http://192.168.1.20:8787/" });
  const { window } = browser;
  Object.defineProperty(window, "isSecureContext", { value: false });
  window.localStorage.setItem("mc_api", `${window.location.origin}/api/v1`);

  const session: RunnerConversationView = { session_id: "new-session", title: "本机会话" };
  const firstPoll = Promise.withResolvers<Response>();
  const displayed = Promise.withResolvers<void>();
  const continueStream = Promise.withResolvers<Response>();
  let continued = false;
  const bodies: RunnerConversationRequest[] = [];
  const prepared = new Map<string, string>();
  const submissions: string[] = [];
  const recoveries: string[] = [];
  let dropReceipt: "recoverable" | "not-accepted" | "expired" | undefined;
  let recoveryUnavailable = false;
  let polls = 0;
  let accessDenied = false;
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    const endpoint = new URL(url);
    const requestId = endpoint.pathname.match(/\/conversation-requests\/([a-f0-9]{32})$/)?.[1];
    assert.equal(new URL(url).origin, window.location.origin);
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    const headers = new Headers(init.headers);
    assert.equal(headers.get("Authorization"), null);
    assert.equal(headers.get("X-MicroChat-Runner-Control"), null);
    assert.equal(headers.get("X-MicroChat-Runner-Access"), null);
    if (requestId && init.method === "POST") {
      assert.equal(init.body, undefined);
      const ticket = `ticket-${requestId}`;
      assert.ok(!prepared.has(requestId), "新操作需要新请求 ID");
      prepared.set(requestId, ticket);
      return Response.json({ ticket });
    }
    if (requestId && init.method === "PUT") {
      assert.equal(init.body, undefined);
      assert.equal(endpoint.searchParams.get("ticket"), prepared.get(requestId));
      assert.equal(requestId, submissions.at(-1), "恢复必须沿用原请求的 ID");
      recoveries.push(requestId);
      if (recoveryUnavailable) return Response.json({ error: "unavailable" }, { status: 502 });
      if (dropReceipt === "not-accepted") return Response.json({ error: { code: "runner_not_accepted" } }, { status: 409 });
      if (dropReceipt === "expired") return Response.json({ error: { code: "runner_request_gone" } }, { status: 410 });
      return Response.json({ id: "recovered-job" }, { status: 202 });
    }
    if (init.method === "POST") {
      assert.equal(new URL(url).pathname, "/api/v1/runners/device/conversation");
      const id = endpoint.searchParams.get("request_id");
      assert.ok(id);
      assert.equal(endpoint.searchParams.get("ticket"), prepared.get(id));
      assert.ok(!submissions.includes(id), "浏览器只发送一次原生操作请求体");
      submissions.push(id);
      if (accessDenied) return Response.json({ error: "forbidden" }, { status: 403 });
      const body = JSON.parse(String(init.body)) as RunnerConversationRequest;
      bodies.push(body);
      if (dropReceipt) throw new DOMException("receipt timed out", "TimeoutError");
      return Response.json({ id: "prompt" in body ? "stream-job" : "session_id" in body ? "opened-job" : "created-job" }, { status: 202 });
    }
    if (new URL(url).pathname === "/api/v1/runners/device/conversation/opened-job") {
      return Response.json({ state: "done", result: session });
    }
    if (endpoint.pathname.endsWith("/recovered-job")) return Response.json({ state: "done", result: session });
    if (new URL(url).pathname.endsWith("/stream-job")) {
      const from = new URL(url).searchParams.get("from");
      if (from === "0") return Response.json({ state: "pending", stream: { from: 0, next: 7, text: "甲🙂" } });
      if (from === "7" && !continued) { displayed.resolve(); return continueStream.promise; }
      assert.equal(from, "7", "重新等待时必须从已显示的 UTF-8 字节位置继续");
      return Response.json({ state: "done", result: { ...session, messages: [{ id: "a", role: "assistant", text: "甲🙂乙" }] } });
    }
    assert.equal(new URL(url).pathname, "/api/v1/runners/device/conversation/created-job");
    return ++polls === 1 ? firstPoll.promise : Response.json({ state: "done", result: session });
  });

  // DOM 运行时在加载时读取 document，等测试 DOM 就绪后再导入 Vue。
  const { h, nextTick, shallowRef } = await import("vue");
  const { provideRunnerControl, useRunnerControl } = await import("../src/composables/useRunnerControl.ts");
  const selected = shallowRef("first");
  const completed: RunnerConversationView[] = [];
  let control!: RunnerControl;
  const consumer = { setup() { control = useRunnerControl(); return () => h("div"); } };
  await browser.mount({ setup() {
    provideRunnerControl((_runner, _request, result) => { completed.push(result); });
    return () => h(consumer, { key: selected.value });
  } });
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

  const open = { agent_id: "omp", workspace_id: "project", session_id: "new-session" };
  assert.deepEqual(await control.run("device", open), session);
  assert.deepEqual(bodies, [request, open]);

  const send = { ...open, prompt: "测试流式正文" };
  const waiting = assert.rejects(control.run("device", send), /不会重复发送/);
  await displayed.promise;
  assert.equal(control.pending("device")?.stream?.text, "甲🙂");
  continueStream.resolve(Response.json({ error: "network" }, { status: 502 }));
  await waiting;
  continued = true;
  assert.equal((await control.run("device", send)).messages?.[0].text, "甲🙂乙");
  assert.deepEqual(bodies, [request, open, send]);
  assert.equal(control.pending("device"), undefined);

  dropReceipt = "recoverable";
  recoveryUnavailable = true;
  let accepted = 0;
  const beforeRecovery = submissions.length;
  await assert.rejects(control.run("device", send, () => { accepted++; }), /暂未确认受理/);
  const recovering = control.pending("device");
  assert.equal(recovering?.id, undefined);
  assert.equal(recovering?.requestId, submissions.at(-1));
  assert.equal(accepted, 0);
  selected.value = "after-receipt-loss";
  await nextTick();
  recoveryUnavailable = false;
  assert.deepEqual(await control.run("device", { ...send }), session);
  assert.equal(accepted, 1, "恢复时通知原提交者一次");
  assert.equal(submissions.length, beforeRecovery + 1);
  assert.deepEqual(recoveries.slice(-2), [recovering?.requestId, recovering?.requestId]);
  assert.equal(control.pending("device"), undefined);

  dropReceipt = "not-accepted";
  await assert.rejects(control.run("device", request), /未受理该请求/);
  assert.equal(control.pending("device"), undefined);
  assert.equal(submissions.length, beforeRecovery + 2);

  dropReceipt = "expired";
  await assert.rejects(control.run("device", request), /无法确认操作是否完成/);
  assert.equal(control.pending("device"), undefined);
  assert.equal(submissions.length, beforeRecovery + 3);
  assert.equal(prepared.size, submissions.length);

  dropReceipt = undefined;

  accessDenied = true;
  await assert.rejects(control.run("device", request), /当前访问被拒绝/);
  assert.equal(control.pending("device"), undefined);
  window.localStorage.setItem("mc_api", "https://different-origin.test/api/v1");
  await assert.rejects(control.run("device", request), /API 与网页同源/);
});
