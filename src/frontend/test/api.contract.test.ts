import { strict as assert } from "node:assert";
import { test } from "node:test";
import { existsSync } from "node:fs";
import { join } from "node:path";
import { createApi, DEFAULT_API_URL, normalizeApiBase, probeHealth } from "../src/api/client.ts";
import { formatRoutesOutcome } from "../src/utils/format.ts";
import { readSource, SOURCE_ROOT } from "./helpers/contractSource.ts";

const BASE = "http://x/api/v1";

function captureRequests(respond: (url: string, opts: RequestInit) => Response = () => Response.json({})) {
  const seen: Array<{ url: string; opts: RequestInit }> = [];
  const api = createApi({ base: BASE, fetchFn: async (input, opts = {}) => {
    const url = String(input);
    seen.push({ url, opts });
    return respond(url, opts);
  } });
  return { api, seen };
}

test("API 基址拼接不丢 /api/v1", async () => {
  const seen: string[] = [];
  const api = createApi({ base: DEFAULT_API_URL, fetchFn: async (url) => {
    seen.push(String(url));
    return Response.json([]);
  } });
  await api.listSessions();
  await api.call("GET", "/health");
  assert.deepEqual(seen, [
    "http://127.0.0.1:8787/api/v1/sessions",
    "http://127.0.0.1:8787/api/v1/health",
  ]);
});

test("api.call 保留方法、路径、媒体类型和 204 空响应", async () => {
  const { api, seen } = captureRequests((url) => url.endsWith("/gone")
    ? new Response(null, { status: 204 })
    : Response.json({ ok: true }));
  await api.call("POST", "/sessions/s1/compact", { blocks: 2 });
  assert.equal(seen[0].url, "http://x/api/v1/sessions/s1/compact");
  assert.equal(seen[0].opts.method, "POST");
  assert.equal(new Headers(seen[0].opts.headers).get("Content-Type"), "application/json");
  assert.equal(seen[0].opts.body, JSON.stringify({ blocks: 2 }));
  const r = await api.call("GET", "/gone");
  assert.equal(r, null);
  const p = await api.deletionPreview("s1", "m1");
  assert.deepEqual(p, { ok: true });
});

test("对话导出/导入接口形状：路径 / 方法 / 体", async () => {
  const { api, seen } = captureRequests();
  await api.exportSession("s1");
  await api.importJson({ version: 1, title: "x", messages: [{ role: "user", content: "a" }] });
  assert.deepEqual(seen.map((s) => [s.opts.method, s.url.replace("http://x/api/v1", "")]), [
    ["GET", "/sessions/s1/export"],
    ["POST", "/sessions/import-json"],
  ]);
  assert.deepEqual(JSON.parse(String(seen[1].opts.body)).messages[0], { role: "user", content: "a" });
});

test("提示词段接口形状：路径 / 方法 / 副本 id", async () => {
  const { api, seen } = captureRequests();
  await api.createSegment({ id: "katex", text: "x" });
  await api.copySegment("from-st", "from-st-copy");
  await api.patchSegment("katex", { text: "y" });
  await api.deleteSegment("katex");
  assert.deepEqual(seen.map((s) => [s.opts.method, s.url.replace("http://x/api/v1", "")]), [
    ["POST", "/segments"],
    ["POST", "/segments/from-st/copy"],
    ["PATCH", "/segments/katex"],
    ["DELETE", "/segments/katex"],
  ]);
  assert.deepEqual(JSON.parse(String(seen[1].opts.body)), { id: "from-st-copy" });
});

test("内置智能体复制使用空请求体，隐藏接受 200 空响应", async () => {
  const copy = { id: "copy-id", name: "RolePlayer（副本）", system_prompt: "prompt" };
  const { api, seen } = captureRequests((url) => url.endsWith("/copy")
    ? Response.json(copy, { status: 201 })
    : new Response(null, { status: 200 }));
  assert.deepEqual(await api.copyAgent("roleplayer"), copy);
  await api.setAgentVisibility("roleplayer", true);
  assert.deepEqual(seen.map(({ url, opts }) => [url, opts.method, opts.body]), [
    [`${BASE}/agents/roleplayer/copy`, "POST", undefined],
    [`${BASE}/agents/roleplayer/visibility`, "PUT", JSON.stringify({ hidden: true })],
  ]);
});

test("draftOutgoing 保留草稿的模型、思考和工具开关，也允许省略配置", async () => {
  const { api, seen } = captureRequests();
  const id = "0198ba3c-1234-7abc-8def-0123456789ab";
  const body = { id, provider: "dummy", model: "dummy", agent_id: "default", thinking_level: "high", native_tools_disabled: ["web_search"], content: "hi" };
  await api.draftOutgoing(body);
  await api.draftOutgoing({ content: "hi" });
  assert.equal(seen[0].url, "http://x/api/v1/outgoing");
  assert.equal(seen[0].opts.method, "POST");
  assert.deepEqual(JSON.parse(String(seen[0].opts.body)), body);
  assert.deepEqual(JSON.parse(String(seen[1].opts.body)), { content: "hi" });
});

test("outgoingPreview 空字问历史：空/空白也发包，预览续写所用历史", async () => {
  const { api, seen } = captureRequests(() => Response.json({
    method: "POST", url: "https://x/v1/chat/completions", headers: {}, body: {},
  }));
  await api.outgoingPreview("s1", "");
  await api.outgoingPreview("s1", "   ");
  await api.outgoingPreview("s1");
  // @ts-expect-error 旧调用传 null 时仍以空输入预览续写。
  await api.outgoingPreview("s1", null);
  assert.deepEqual(seen.map(({ opts }) => JSON.parse(String(opts.body))), [
    { content: "" }, { content: "   " }, { content: "" }, { content: "" },
  ]);
});

test("outgoingPreview 请求发往目标会话，并保留方法、地址、请求头和载荷", async () => {
  const wire = {
    method: "POST", url: "https://x/v1/chat/completions",
    headers: { "Content-Type": "application/json" },
    body: { model: "m", stream: true, messages: [{ role: "user", content: "hi" }] },
  };
  const { api, seen } = captureRequests(() => Response.json(wire));
  assert.deepEqual(await api.outgoingPreview("s/1", "hi"), wire);
  assert.deepEqual(seen.map(({ url, opts }) => [url, opts.method, JSON.parse(String(opts.body))]), [
    ["http://x/api/v1/sessions/s%2F1/outgoing", "POST", { content: "hi" }],
  ]);
});

test("refresh-routes 回形：{provider, models} 直拼缓存行，error 走失败文案", async () => {
  const { api, seen } = captureRequests(() => Response.json({ provider: "p1", models: 12 }));
  const out = await api.refreshRoutes("p1");
  assert.deepEqual(seen.map(({ url, opts }) => [url, opts.method]), [
    ["http://x/api/v1/providers/p1/refresh-routes", "POST"],
  ]);
  assert.deepEqual(out, { provider: "p1", models: 12 });
  assert.ok(formatRoutesOutcome(out).includes("12"));
  assert.ok(formatRoutesOutcome({ provider: "p1", models: 0, error: "boom" }).includes("boom"));
});

test("编辑端点形状：PATCH 消息带 content/reasoning，PATCH 摘要带 text", async () => {
  const { api, seen } = captureRequests();
  await api.editMessage("s1", "m1", { reasoning: "想通了" });
  await api.editSummary("s1", "sum1", "新手改");
  assert.deepEqual(seen.map(({ url, opts }) => [url, opts.method, JSON.parse(String(opts.body))]), [
    ["http://x/api/v1/sessions/s1/messages/m1", "PATCH", { reasoning: "想通了" }],
    ["http://x/api/v1/sessions/s1/summaries/sum1", "PATCH", { text: "新手改" }],
  ]);
});

test("会话收藏：PATCH /sessions/{id} 发送 favorite 布尔字段", async () => {
  const { api, seen } = captureRequests(() => Response.json({ favorite: true }));
  await api.patchSession("s1", { favorite: true });
  assert.deepEqual(seen.map(({ url, opts }) => [url, opts.method, JSON.parse(String(opts.body))]), [
    ["http://x/api/v1/sessions/s1", "PATCH", { favorite: true }],
  ]);
});

test("resend 端点形状：POST /resend 无体", async () => {
  const { api, seen } = captureRequests(() => Response.json({ turn: {} }, { status: 202 }));
  await api.resend("s1");
  assert.deepEqual(seen.map(({ url, opts }) => [url, opts.method, opts.body]), [
    ["http://x/api/v1/sessions/s1/resend", "POST", undefined],
  ]);
});

test("importSt 端点形状：POST /sessions/import-st 原文体 + ?title=", async () => {
  const { api, seen } = captureRequests(() => Response.json({ session: {}, messages: 1, skipped: 0 }, { status: 201 }));
  await api.importSt('{"mes":"hi"}\n', "ST");
  assert.deepEqual(seen.map(({ url, opts }) => [url, opts.method, new Headers(opts.headers).get("Content-Type"), opts.body]), [
    ["http://x/api/v1/sessions/import-st?title=ST", "POST", "text/plain", '{"mes":"hi"}\n'],
  ]);
});

test("API 错误：code/status 原样带上（调用方按 code 分支，别猜文案）", async () => {
  const { api } = captureRequests(() => Response.json({ error: { code: "conflict", message: "末尾变了" } }, { status: 409 }));
  await assert.rejects(() => api.stop("s1"), { code: "conflict", status: 409, message: "末尾变了" });
});

test("API 错误：非 JSON 错误体（框架 405 的 text/plain）不炸 SyntaxError，回退 HTTP <status>", async () => {
  const { api } = captureRequests(() => new Response("Method Not Allowed", { status: 405 }));
  await assert.rejects(() => api.stop("s1"), { message: "HTTP 405", code: null, status: 405 });
});

test("摘要重摇家族：三个方法的形状（enter 带消息 idx；switch 带位次）", async () => {
  const { api, seen } = captureRequests();
  await api.rerollSummaryEnter("s1", 3);
  await api.rerollSummaryState("s1");
  await api.rerollSummarySwitch("s1", 2);
  assert.deepEqual(seen.map(({ url, opts }) => [url, opts.method, opts.body]), [
    ["http://x/api/v1/sessions/s1/reroll-summary", "POST", '{"idx":3}'],
    ["http://x/api/v1/sessions/s1/reroll-summary", "GET", undefined],
    ["http://x/api/v1/sessions/s1/reroll-summary/switch", "POST", '{"idx":2}'],
  ]);
});

test("/tasks 端点形状：GET，回 running + tasks（轮询用）", async () => {
  const { api, seen } = captureRequests(() => Response.json({ running: 1, tasks: [] }));
  assert.deepEqual(await api.tasks(), { running: 1, tasks: [] });
  assert.deepEqual(seen.map(({ url, opts }) => [url, opts.method]), [["http://x/api/v1/tasks", "GET"]]);
});

test("normalizeApiBase：补协议、补 /api/v1、去尾斜杠、空串回空", () => {
  assert.equal(normalizeApiBase("192.168.0.110:8787"), "http://192.168.0.110:8787/api/v1");
  assert.equal(normalizeApiBase("http://x:8787"), "http://x:8787/api/v1");
  assert.equal(normalizeApiBase("http://x:8787/api/v1/"), "http://x:8787/api/v1");
  assert.equal(normalizeApiBase("  https://box/api/v1  "), "https://box/api/v1");
  assert.equal(normalizeApiBase(""), "");
});

// 启动自检（2026-11-01 换口）：`/auth/status` 随鉴权一起删了 ⇒ 探 `/health`。
// 两道闸照旧 —— 地址先规范化（裸地址会被 fetch 当相对路径）、回体必须是 microchat 的 JSON。
test("probeHealth：先规范化再探 /health；非 microchat 的 200 拒绝", async () => {
  const ok = await probeHealth("x:8787", { fetchFn: async (url) => {
    assert.equal(url, "http://x:8787/api/v1/health"); // 裸地址 ⇒ 补协议、补 /api/v1
    return Response.json({ status: "ok", version: "1" });
  } });
  assert.equal(ok.version, "1");
  await assert.rejects(
    () => probeHealth("http://x:8787", { fetchFn: async () => Response.json({ hello: "world" }) }),
    { message: /不是 microchat/ },
  );
});

test("浏览器 API 客户端通过同源 Cookie 访问，口令由服务端表单验证", () => {
  const api = readSource("api/client.ts");
  const prefs = readSource("utils/prefs.ts");
  const app = readSource("App.vue");

  // 用户口令从登录表单提交，创建账号和恢复 root 口令通过宿主机命令。
  for (const gone of ["authLogin", "authSetup", "probeAuthStatus", "authPost"]) {
    assert.ok(!api.includes(gone), `api/client.ts 还留着 ${gone}`);
  }
  for (const gone of ["me: () =>", "createUser", "deleteUser", "setUserPassword"]) {
    assert.ok(!api.includes(gone), `api/client.ts 还留着 ${gone}`);
  }

  // ② 没有凭据存槽
  assert.ok(!prefs.includes("apiToken"), "prefs.js 还留着 apiToken");
  assert.ok(!/localStorage\.setItem\("mc_token"/.test(prefs), "prefs.js 还在写 mc_token");

  // ③ 没有门板 / 用户视图（文件都删了）
  for (const gone of ["ConnectGate.vue", "UserView.vue"]) {
    assert.ok(!app.includes(gone), `App.vue 还在 import ${gone}`);
    assert.ok(!existsSync(join(SOURCE_ROOT, "components", gone)), `${gone} 该已经被删掉`);
  }
  for (const gone of ["showGate", "gateError", "currentUser", "isAdmin", "userOpen"]) {
    assert.ok(!app.includes(gone), `App.vue 还留着 ${gone}`);
  }

  // ④ 启动自检走 /health
  assert.match(app, /probeHealth\(cand\)/, "启动自检没走 probeHealth");
});

test("退出登录使用同源 Cookie，要求服务端确认撤销", async () => {
  const { api, seen } = captureRequests(() => new Response(null, { status: 204 }));
  await api.logout();
  assert.equal(seen[0].url, `${BASE}/auth/logout`);
  assert.equal(seen[0].opts.method, "POST");
  assert.equal(seen[0].opts.mode, "same-origin");
  assert.equal(seen[0].opts.credentials, "same-origin");
  assert.equal(seen[0].opts.body, undefined);
  const unauthorized = captureRequests(() => new Response(null, { status: 403 }));
  await assert.rejects(unauthorized.api.logout(), { status: 403 });
});

// 弱网兜底（2026-11-05）：GET 有超时、网络层失败重试一次；POST 不套这个上限
// （刷新模型/导入这类会打上游长活，套 20 秒会把正常的长请求剪断）。
test("弱网：GET 带超时且网络失败重试一次，POST 不套上限", async () => {
  let calls = 0;
  const { api, seen } = captureRequests(() => {
    calls++;
    if (calls === 1) throw new TypeError("fetch failed");
    return new Response(null, { status: 204 });
  });
  await api.listSessions();
  assert.equal(seen.length, 2, "GET 网络失败没有重试一次");
  assert.ok(seen[0].opts.signal, "GET 没有超时信号");
  assert.ok(seen[1].opts.signal, "重试丢了超时信号");
  await api.sendMessage("s1", "hi");
  assert.equal(seen[seen.length - 1].opts.signal, undefined, "POST 不该套 GET 超时");
});

// 酒馆原始存档（2026-11-06）：只存字节；前端上传/下载都不走 JSON 重写。
test("酒馆原始 JSON：上传走原始 body，导出走 Blob（不 JSON 重写）", () => {
  const client = readSource("api/client.ts");
  const settings = readSource("components/SettingsModal.vue");
  const dl = readSource("utils/download.ts");
  assert.match(client, /uploadTavernPreset:\s*\(file: File\)/, "没有原始上传方法");
  assert.match(client, /callBytes<TavernPreset>\("POST", `\/tavern\/presets\?name=/, "上传没走 raw body");
  assert.match(settings, /importTavernPresetFile/, "酒馆没有原始 JSON 导入");
  assert.match(settings, /downloadTavernPreset\(p\)/, "酒馆没有原始导出");
  assert.match(settings, /原始字节/, "界面没说明原样存储");
  assert.match(dl, /export function downloadBlob/, "没有 Blob 下载工具");
});
