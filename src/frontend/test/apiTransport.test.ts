import assert from "node:assert/strict";
import { getEventListeners } from "node:events";
import test from "node:test";
import { createApi, probeHealth } from "../src/api/client.ts";

const base = "http://x/api/v1";
type Api = ReturnType<typeof createApi>;
type Read = (api: Api, signal: AbortSignal) => Promise<unknown>;

function stalledResponse(signal: AbortSignal, status: number, onRead: () => void): Response {
  const body = new ReadableStream({
    start(stream) {
      signal.addEventListener("abort", () => stream.error(new DOMException("body read stopped", "AbortError")), { once: true });
    },
    pull: onRead,
  }, { highWaterMark: 0 });
  return new Response(body, { status });
}

test("各传输保留结构化 HTTP 错误，非 JSON 错误回退到状态且不重试", async () => {
  const endpoints: Read[] = [
    (api) => api.listSessions(),
    (api) => api.importSt("{\"mes\":\"你好\"}\n"),
    (api) => api.uploadBackground(new Blob(["bytes"])),
    (api) => api.downloadTavernPreset("preset"),
    (api) => api.agentsSnapshot('"old"'),
    (api, signal) => api.getServerStatus(signal),
  ];
  const signal = new AbortController().signal;
  for (const run of endpoints) {
    let calls = 0;
    const api = createApi({ base, fetchFn: async () => {
      calls++;
      return calls === 1
        ? Response.json({ error: { code: "conflict", message: "已有更新" } }, { status: 409 })
        : new Response("Method Not Allowed", { status: 405 });
    } });
    await assert.rejects(run(api, signal), { message: "已有更新", code: "conflict", status: 409 });
    assert.equal(calls, 1);
    await assert.rejects(run(api, signal), { message: "HTTP 405", code: null, status: 405 });
    assert.equal(calls, 2);
  }
});

test("请求保留原始上传下载、默认 Cookie 和可选旧 token", async () => {
  const seen: Array<{ url: string; init?: RequestInit }> = [];
  const bytes = new Uint8Array([0, 255, 13, 10]);
  const file = new File([bytes], "原始 #.json", { type: "application/json" });
  const raw = '{"mes":"你好"}\r\n';
  const api = createApi({ base, token: "legacy", fetchFn: async (url, init) => {
    seen.push({ url: String(url), init });
    if (init?.method === "GET") return new Response(bytes, { headers: { "Content-Type": "application/json" } });
    if (String(url).includes("/import-st?")) return Response.json({ session_id: "imported" });
    return new Response(null, { status: 204 });
  } });
  assert.equal(await api.sendMessage("s/1", "你好"), null);
  assert.deepEqual(await api.importSt(raw, "标题 #"), { session_id: "imported" });
  assert.equal(await api.uploadTavernPreset(file), null);
  const downloaded = await api.downloadTavernPreset("a/b");
  assert.ok(downloaded instanceof Blob);
  assert.equal(downloaded.type, "application/json");
  assert.deepEqual(new Uint8Array(await downloaded.arrayBuffer()), bytes);
  assert.deepEqual(seen.map(({ url }) => url.slice(base.length)), [
    "/sessions/s%2F1/messages", "/sessions/import-st?title=%E6%A0%87%E9%A2%98%20%23",
    "/tavern/presets?name=%E5%8E%9F%E5%A7%8B%20%23.json", "/tavern/presets/a%2Fb",
  ]);
  const requests = seen.map(({ url, init }) => new Request(url, init));
  assert.deepEqual(requests.map((req) => req.credentials), Array(4).fill("same-origin"));
  assert.deepEqual(requests.map((req) => req.headers.get("Authorization")), ["Bearer legacy", "Bearer legacy", null, null]);
  assert.equal(seen[1].init?.body, raw);
  assert.equal(requests[1].headers.get("Content-Type"), "text/plain");
  assert.equal(seen[2].init?.body, file);
  assert.equal(requests[2].headers.get("Content-Type"), file.type);
  assert.equal(await requests[0].text(), JSON.stringify({ content: "你好" }));
});

test("JSON、Blob、ETag 和服务器采样的 GET 只在收到响应前重试一次", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const endpoints: Read[] = [
    (api) => api.listSessions(),
    (api) => api.downloadTavernPreset("preset"),
    (api) => api.agentsSnapshot('"old"'),
    (api, signal) => api.getServerStatus(signal),
  ];
  for (const run of endpoints) {
    const attempts: RequestInit[] = [];
    const api = createApi({ base, fetchFn: async (_url, init) => {
      assert.ok(init);
      attempts.push(init);
      if (attempts.length === 1) throw new TypeError("network disconnected");
      return Response.json([]);
    } });
    const pending = run(api, new AbortController().signal);
    await Promise.resolve();
    assert.equal(attempts.length, 1);
    t.mock.timers.tick(300);
    await pending;
    assert.equal(attempts.length, 2);
    assert.ok(attempts[0].signal);
    assert.equal(attempts[1].signal, attempts[0].signal);
  }

  let calls = 0;
  const offline = new TypeError("still disconnected");
  const api = createApi({ base, fetchFn: async () => { calls++; throw offline; } });
  const failed = assert.rejects(api.tasks(), (error) => error === offline);
  await Promise.resolve();
  t.mock.timers.tick(300);
  await failed;
  assert.equal(calls, 2);
});

test("写请求、已响应后的读取失败和独立取消错误均不重试", async () => {
  for (const submit of [
    (api: Api) => api.sendMessage("s", "hi"),
    (api: Api) => api.importSt("{}\n"),
    (api: Api) => api.uploadBackground(new Blob(["bytes"])),
    (api: Api) => api.call("GET", "/custom", undefined, { method: "POST" }),
  ]) {
    const cause = new TypeError("network disconnected");
    let calls = 0;
    const api = createApi({ base, fetchFn: async (_url, init) => {
      calls++;
      assert.equal(init?.signal, undefined);
      throw cause;
    } });
    await assert.rejects(submit(api), (error) => error === cause);
    assert.equal(calls, 1);
  }
  for (const response of [
    new Response("not JSON"),
    new Response(new ReadableStream({ start: (body) => body.error(new TypeError("body interrupted")) })),
    new DOMException("cancelled", "AbortError"),
    new DOMException("timed out", "TimeoutError"),
  ]) {
    let calls = 0;
    const api = createApi({ base, fetchFn: async () => {
      calls++;
      if (response instanceof DOMException) throw response;
      return response;
    } });
    await assert.rejects(api.listSessions());
    assert.equal(calls, 1);
  }
});

test("任务、Flow 和下载可在发送前、重试等待中或读取响应时取消", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const endpoints: Read[] = [
    (api, signal) => api.tasks(signal),
    (api, signal) => api.flowRun("s/id", signal),
    (api, signal) => api.downloadTavernPreset("preset", signal),
  ];
  const cause = new Error("selection changed");
  for (const run of endpoints) {
    const controller = new AbortController();
    let calls = 0;
    const api = createApi({ base, fetchFn: async () => {
      calls++;
      throw new TypeError("network disconnected");
    } });
    const pending = run(api, controller.signal);
    const rejection = assert.rejects(pending, (error) => error === cause);
    await Promise.resolve();
    controller.abort(cause);
    await rejection;
    t.mock.timers.tick(300);
    await assert.rejects(run(api, controller.signal), (error) => error === cause);
    assert.equal(calls, 1);
    assert.deepEqual(getEventListeners(controller.signal, "abort"), []);

    for (const status of [200, 409]) {
      const duringBody = new AbortController();
      const reading = Promise.withResolvers<void>();
      const api = createApi({ base, fetchFn: async (_url, init) => {
        assert.ok(init?.signal);
        return stalledResponse(init.signal, status, reading.resolve);
      } });
      const aborted = assert.rejects(run(api, duringBody.signal), (error) => error === cause);
      await reading.promise;
      duringBody.abort(cause);
      await aborted;
      assert.deepEqual(getEventListeners(duringBody.signal, "abort"), []);
    }
  }
});

test("GET 的 20 秒时限覆盖重试及响应体读取，并释放外部信号监听", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const controller = new AbortController();
  const reading = Promise.withResolvers<void>();
  let calls = 0;
  const api = createApi({ base, fetchFn: async (url, init) => {
    assert.equal(url, `${base}/sessions/s%2Fid/flow/run`);
    assert.ok(init?.signal);
    if (++calls === 1) throw new TypeError("network disconnected");
    return stalledResponse(init.signal, 200, reading.resolve);
  } });
  const rejected = assert.rejects(api.flowRun("s/id", controller.signal), { name: "TimeoutError" });
  await Promise.resolve();
  t.mock.timers.tick(300);
  await reading.promise;
  t.mock.timers.tick(19_700);
  await rejected;
  assert.equal(calls, 2);
  assert.equal(controller.signal.aborted, false);
  assert.deepEqual(getEventListeners(controller.signal, "abort"), []);
});

test("探活保持独立时限和单次尝试，Runner 和采样使用调用方时限", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const networkError = new TypeError("no route");
  let probes = 0;
  await assert.rejects(probeHealth("x", { fetchFn: async () => { probes++; throw networkError; } }), (error) => error === networkError);
  assert.equal(probes, 1);
  const reading = Promise.withResolvers<void>();
  const probe = assert.rejects(probeHealth("x", { timeout: 50, fetchFn: async (url, init) => {
    assert.equal(url, `${base}/health`);
    assert.ok(init?.signal);
    return stalledResponse(init.signal, 200, reading.resolve);
  } }), { name: "TimeoutError" });
  await reading.promise;
  t.mock.timers.tick(50);
  await probe;

  const { signal } = new AbortController();
  const calls: Array<{ url: string; init: RequestInit }> = [];
  const api = createApi({ base, fetchFn: async (url, init) => {
    assert.equal(init?.signal, signal);
    calls.push({ url: String(url), init });
    return new Response(null, { status: 204 });
  } });
  await api.getServerStatus(signal);
  await api.listRunners(signal);
  await api.getRunnerConversation("device/1", "job:2", signal, 4);
  await api.answerRunnerApproval("device/1", "job:2", "approval", "confirm", signal);
  assert.equal(calls[1].init.cache, "no-store");
  assert.equal(calls[2].url, `${base}/runners/device%2F1/conversation/job%3A2?from=4`);
  assert.deepEqual(JSON.parse(String(calls[3].init.body)), { id: "approval", option_id: "confirm" });
  assert.equal(calls[3].init.method, "POST");
  for (const { init } of calls.slice(2)) {
    assert.equal(init.cache, "no-store");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
  }
});
