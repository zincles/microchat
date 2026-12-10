import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import type { Message } from "../../src/api/types.ts";

async function openSidebar(page: Page): Promise<void> {
  if (await page.locator("#sessions-bar").evaluate(el => el.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
    await expect(page.locator("#sessions-bar")).not.toHaveAttribute("inert");
  }
}

async function importSession(request: APIRequestContext, title: string, agent_id = "default", content = `${title}的历史正文`): Promise<string> {
  const response = await request.post("/api/v1/sessions/import-json", { data: {
    version: 4, title, agent_id, provider: "dummy", model: "dummy",
    messages: [{ role: "user", content }],
  } });
  expect(response.ok()).toBe(true);
  return (await response.json()).session.id;
}

async function selectSession(page: Page, title: string): Promise<void> {
  await openSidebar(page);
  await page.getByRole("button", { name: title, exact: true }).click();
  await expect(page.getByText(`${title}的历史正文`, { exact: true })).toBeVisible();
}

function gate() {
  let open!: () => void;
  const waiting = new Promise<void>(resolve => { open = resolve; });
  return { waiting, open };
}

test("聊天按需加载设置、生图和项目，设置会话管理能回到原会话", async ({ page, request }, info) => {
  const title = `导航验收 ${info.project.name}`;
  await importSession(request, title);
  const assets: string[] = [];
  page.on("request", req => { if (req.resourceType() === "script") assets.push(new URL(req.url()).pathname); });
  const settingsChunk = /\/assets\/SettingsModal-[^/]+\.js$/;
  const imageChunk = /\/assets\/ImageWorkspace-[^/]+\.js$/;
  const flowChunk = /\/assets\/FlowEditor-[^/]+\.js$/;
  const runnerChunk = /\/assets\/RunnerConversation-[^/]+\.js$/;
  const release = gate();
  await page.route(settingsChunk, async route => {
    await release.waiting;
    await route.continue();
  });
  await page.goto("/");
  await selectSession(page, title);
  expect(assets.filter(p => [settingsChunk, imageChunk, runnerChunk, flowChunk].some(chunk => chunk.test(p)))).toEqual([]);
  await openSidebar(page);
  try {
    await page.getByRole("button", { name: "设置", exact: true }).click();
    await expect(page.getByRole("status").filter({ hasText: "正在加载设置" })).toBeVisible();
  } finally {
    release.open();
  }
  const directory = page.locator("#settings-home");
  await directory.getByRole("button", { name: "会话", exact: true }).click();
  const managed = page.getByRole("list", { name: "已有会话" });
  await expect(managed.getByRole("button", { name: `导出 ${title}` })).toBeVisible();
  await page.getByRole("button", { name: "返回设置目录" }).click();
  await directory.getByRole("button", { name: "会话", exact: true }).click();
  await managed.getByRole("button", { name: new RegExp(`^${title}`) }).click();
  await expect(page.getByText(`${title}的历史正文`, { exact: true })).toBeVisible();
  expect(assets.some(p => settingsChunk.test(p))).toBe(true);
  expect(assets.some(p => flowChunk.test(p))).toBe(false);

  await openSidebar(page);
  const modes = page.getByRole("group", { name: "左栏模式" });
  await modes.getByRole("button", { name: "生图", exact: true }).click();
  await expect(page.locator("#image-task-list")).toBeVisible();
  await expect(page.locator("#session-list")).toBeHidden();
  await expect(page.getByRole("button", { name: "新绘图任务", exact: true })).toBeVisible();
  await expect(page.locator("#image-workspace")).toBeVisible();
  expect(assets.some(p => imageChunk.test(p))).toBe(true);
  await openSidebar(page);
  await modes.getByRole("button", { name: "对话", exact: true }).click();
  await expect(page.locator("#session-list")).toBeVisible();
  await expect(page.locator("#image-task-list")).toBeHidden();
  await expect(page.getByText(`${title}的历史正文`, { exact: true })).toBeVisible();

  await openSidebar(page);
  await modes.getByRole("button", { name: "项目", exact: true }).click();
  await expect(page.getByRole("region", { name: "Runner 设备" })).toBeVisible();
  await expect(page.locator("#session-list")).toBeHidden();
  await expect(page.getByRole("region", { name: "项目会话" })).toBeVisible();
  expect(assets.some(p => runnerChunk.test(p))).toBe(true);
});

test("切换会话时冷载入和缓存回访都有过渡，回访恢复原草稿和读位", async ({ page, request }, info) => {
  const first = `原对话 ${info.project.name}`;
  const second = `目标对话 ${info.project.name}`;
  await importSession(request, first, "default", `${first}的历史正文\n\n${"用于验证读位的段落。\n\n".repeat(64)}`);
  const secondId = await importSession(request, second);
  const release = gate();
  await page.route(url => url.pathname === `/api/v1/sessions/${secondId}/messages`, async route => {
    await release.waiting;
    await route.continue();
  });

  const revealed: string[] = [];
  await page.exposeFunction("recordConversationReveal", (text: string) => { revealed.push(text); });
  await page.addInitScript(() => {
    document.addEventListener("transitionrun", event => {
      if (event.propertyName !== "translate" || !(event.target instanceof HTMLElement) || !event.target.matches(".session-transcript")) return;
      const report = (window as Window & { recordConversationReveal?: (text: string) => void }).recordConversationReveal;
      report?.(event.target.textContent ?? "");
    });
  });

  await page.goto("/");
  await selectSession(page, first);
  const messages = page.getByRole("main", { name: "消息记录" });
  const input = page.getByRole("textbox", { name: "消息", exact: true });
  await input.fill("还没发送的草稿");
  const top = await messages.evaluate(el => { el.scrollTop = 280; return el.scrollTop; });
  expect(top).toBeGreaterThan(0);
  await expect.poll(() => revealed.filter(text => text.includes(first)).length).toBe(1);

  await openSidebar(page);
  try {
    await page.getByRole("button", { name: second, exact: true }).click();
    await expect(messages).toHaveAttribute("aria-busy", "true");
    await expect(messages.getByText(`${first}的历史正文`, { exact: true })).toHaveCount(0);
  } finally {
    release.open();
  }
  await expect(messages.getByText(`${second}的历史正文`, { exact: true })).toBeVisible();
  await expect(input).toHaveValue("");
  await expect.poll(() => revealed.filter(text => text.includes(second)).length).toBe(1);

  await selectSession(page, first);
  await expect.poll(() => revealed.filter(text => text.includes(first)).length).toBe(2);
  await expect(input).toHaveValue("还没发送的草稿");
  await expect.poll(() => messages.evaluate((el, saved) => Math.abs(el.scrollTop - saved), top)).toBeLessThanOrEqual(1);
  await expect(messages.getByText(`${second}的历史正文`, { exact: true })).toHaveCount(0);

  await page.emulateMedia({ reducedMotion: "reduce" });
  await selectSession(page, second);
  const transcript = messages.locator(".session-transcript");
  await expect(transcript).toHaveCSS("transition-duration", "0s");
  await expect(transcript).toHaveCSS("translate", "none");
});

test("Flow 画布在进入工作流时加载，执行视图可直达编辑设置", async ({ page, request }, info) => {
  const title = `流程验收 ${info.project.name}`;
  const response = await request.post("/api/v1/agents", { data: { name: title, kind: "flow", flow: {
    version: 1,
    nodes: [
      { id: "in", type: "input", position: { x: 0, y: 0 }, data: {} },
      { id: "out", type: "output", position: { x: 300, y: 0 }, data: {} },
    ],
    edges: [{ id: "e", source: "in", sourceHandle: "out", target: "out", targetHandle: "text" }],
  } } });
  expect(response.ok()).toBe(true);
  await importSession(request, title, (await response.json()).id);
  const flowRequests: string[] = [];
  page.on("request", req => {
    if (/\/assets\/FlowEditor-[^/]+\.js$/.test(new URL(req.url()).pathname)) flowRequests.push(req.url());
  });
  await page.goto("/");
  await selectSession(page, title);
  expect(flowRequests).toEqual([]);
  await page.getByRole("tab", { name: "工作流", exact: true }).click();
  await expect(page.locator("#flow-workspace .vue-flow__node")).toHaveCount(2);
  expect(flowRequests).toHaveLength(1);
  await page.getByRole("button", { name: "编辑助手流程" }).click();
  await expect(page.locator(".agent-editor .vue-flow__node")).toHaveCount(2);
  await expect(page.getByRole("button", { name: "添加节点" })).toBeVisible();
});

test("请求体覆盖的迟到回执保留另一会话的未保存输入", async ({ page, request }, info) => {
  const first = `覆盖来源 ${info.project.name}`;
  const next = `覆盖目标 ${info.project.name}`;
  const firstId = await importSession(request, first);
  const nextId = await importSession(request, next);
  await page.goto("/");
  await selectSession(page, first);
  const panel = page.getByRole("dialog", { name: "上下文与任务" });
  const openPanel = () => page.getByRole("button", { name: "上下文占用与后台任务" }).click();
  await openPanel();
  await expect(panel.getByText(/已连接/)).toBeVisible();
  await panel.getByRole("tab", { name: "请求体覆盖" }).click();
  const editor = panel.getByRole("textbox");
  await editor.fill('"temperature": 0.42');
  const release = gate();
  const patchURL = `**/api/v1/sessions/${firstId}`;
  await page.route(patchURL, async route => {
    if (route.request().method() !== "PATCH") { await route.continue(); return; }
    const response = await route.fetch();
    await release.waiting;
    await route.fulfill({ response });
  });
  const receipt = page.waitForResponse(res => res.url().endsWith(`/sessions/${firstId}`) && res.request().method() === "PATCH");
  try {
    await panel.getByRole("button", { name: "保存", exact: true }).click();
    await expect(editor).toBeDisabled();
    await panel.getByRole("button", { name: "关闭上下文与任务" }).click();
    await selectSession(page, next);
    await openPanel();
    await panel.getByRole("tab", { name: "请求体覆盖" }).click();
    await editor.fill('"temperature": 0.73');
  } finally {
    release.open();
  }
  expect((await receipt).ok()).toBe(true);
  await expect(editor).toHaveValue('"temperature": 0.73');
  await panel.getByRole("button", { name: "保存", exact: true }).click();
  await expect(panel.getByText("已保存", { exact: true })).toBeVisible();
  const sessions = await (await request.get("/api/v1/sessions")).json();
  expect(sessions.find((s: { id: string }) => s.id === firstId).request_overrides).toEqual({ temperature: 0.42 });
  expect(sessions.find((s: { id: string }) => s.id === nextId).request_overrides).toEqual({ temperature: 0.73 });
  await panel.getByRole("button", { name: "关闭上下文与任务" }).click();
  await expect(page.getByRole("button", { name: "上下文占用与后台任务" })).toBeFocused();
});

test("编辑尾条用户输入可以保存并发送，已有回复时可以保存并重摇", async ({ page, request }, info) => {
  const title = `编辑输入 ${info.project.name}`;
  const id = await importSession(request, title);
  const session = `/api/v1/sessions/${id}`;
  async function messages(): Promise<Message[]> {
    const response = await request.get(`${session}/messages`);
    expect(response.ok()).toBe(true);
    return response.json();
  }
  const [original] = await messages();
  await page.goto("/");
  await selectSession(page, title);
  const user = page.locator(".msg-wrap.user", { has: page.getByRole("button", { name: "编辑消息", exact: true }) });
  const dialog = page.getByRole("dialog", { name: "编辑 Prompt" });
  const input = dialog.getByRole("textbox", { name: "Prompt" });
  const save = dialog.getByRole("button", { name: "保存", exact: true });
  const send = dialog.getByRole("button", { name: "保存并发送", exact: true });
  const reroll = dialog.getByRole("button", { name: "保存并重摇", exact: true });

  await user.getByRole("button", { name: "编辑消息", exact: true }).click();
  await expect(send).toBeEnabled();
  await expect(reroll).toHaveCount(0);
  await input.fill("只改正文");
  await save.click();
  await expect(dialog).toBeHidden();
  expect(await messages()).toMatchObject([{ id: original.id, role: "user", content: "只改正文" }]);

  await user.getByRole("button", { name: "编辑消息", exact: true }).click();
  await input.fill("用新正文发送");
  const accepted = page.waitForResponse(response => response.url().endsWith(`${session}/resend`) && response.request().method() === "POST");
  await send.click();
  expect((await accepted).status()).toBe(202);
  await expect(page.locator(".msg.assistant .text")).toHaveText("（测试用空模型）");
  await expect.poll(async () => (await messages()).map(({ role }) => role)).toEqual(["user", "assistant"]);
  const [sent, reply] = await messages();
  expect(sent).toMatchObject({ id: original.id, content: "用新正文发送" });

  await user.getByRole("button", { name: "编辑消息", exact: true }).click();
  await expect(save).toBeEnabled();
  await expect(send).toHaveCount(0);
  await input.fill("用新正文重摇");
  const switched = page.waitForResponse(response => response.url().endsWith(`${session}/reroll-message/switch`) && response.request().method() === "POST");
  await reroll.click();
  expect((await switched).ok()).toBe(true);
  expect(await messages()).toMatchObject([
    { id: original.id, role: "user", content: "用新正文重摇" },
    { id: reply.id, role: "assistant" },
  ]);
});
