import { expect, test } from "@playwright/test";
import type { Claw, ClawPromptView, Message } from "../../src/api/types.ts";

test("Claw 可创建工作区、编辑提示词模板、控制唤醒并接收 webhook", async ({ page, request }, testInfo) => {
  const renamed = `小爪-${testInfo.project.name}`;
  const providerId = `clawstub${testInfo.project.name}`;
  const providerResp = await request.post("/api/v1/providers", {
    data: { id: providerId, vendor: "custom", base_url: "http://127.0.0.1:1/v1", identity: "bare" },
  });
  expect(providerResp.ok()).toBeTruthy();
  await page.route("**/api/v1/models", route => route.fulfill({ json: [
    { provider: "dummy", provider_name: "本地示例", upstream_id: "dummy", name: "测试用空模型", thinking_levels: [] },
    { provider: providerId, provider_name: "备用渠道", upstream_id: "backup-model", name: "备用模型", thinking_levels: [] },
  ] }));
  await page.goto("/");
  const sidebar = page.locator("#sessions-bar");
  if (await sidebar.evaluate((element) => element.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
  }
  await page.getByRole("group", { name: "左栏模式" }).getByRole("button", { name: "Claw", exact: true }).click();
  await page.getByRole("button", { name: /新建 Claw/ }).click();
  await expect(page.locator(".claw-title h1")).toHaveText(/^Claw \d+$/);

  await page.getByPlaceholder("给 Claw 发消息…").fill("你好 Claw");
  await page.locator(".claw-composer").getByRole("button", { name: "发送", exact: true }).click();
  await expect(page.locator(".claw-messages")).toContainText("测试用空模型", { timeout: 8000 });

  await page.locator(".claw-tabs").getByRole("button", { name: "工作区", exact: true }).click();
  const agentsFile = page.getByRole("button", { name: /^AGENTS\.md/ });
  await expect(agentsFile).toBeVisible();
  await agentsFile.click();
  await page.getByLabel("文件内容").fill("# 更新后的说明");
  await page.getByRole("button", { name: /^MEMORY\.md/ }).click();
  await expect(page.locator(".claw-file-pane-head")).toContainText("MEMORY.md");
  await agentsFile.click();
  await expect(page.getByLabel("文件内容")).toHaveValue("# 更新后的说明");
  await expect(page.locator(".claw-file-pane-head")).toContainText("未保存");
  await page.getByRole("button", { name: "保存", exact: true }).click();
  await expect(page.locator(".claw-file-pane-head")).not.toContainText("未保存");

  await page.getByRole("button", { name: "新建文件", exact: true }).click();
  await page.getByLabel("新文件路径").fill("AGENTS.md");
  await page.getByRole("button", { name: "创建", exact: true }).click();
  await expect(page.locator(".claw-file-list")).toContainText("已存在");
  await expect(page.getByLabel("文件内容")).toHaveValue("# 更新后的说明");
  await page.locator(".claw-new-entry").getByRole("button", { name: "取消", exact: true }).click();

  await page.getByRole("button", { name: "新建文件夹", exact: true }).click();
  await page.getByLabel("新文件夹路径").fill("notes");
  await page.getByRole("button", { name: "创建", exact: true }).click();
  await expect(page.getByRole("button", { name: "notes", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "新建文件", exact: true }).click();
  await page.getByLabel("新文件路径").fill("notes/todo.md");
  await page.getByRole("button", { name: "创建", exact: true }).click();
  await expect(page.locator(".claw-editor-path")).toHaveText("notes/todo.md");
  await page.getByLabel("文件内容").fill("待办 1");
  await page.getByLabel("文件内容").press("Control+s");
  await expect(page.locator(".claw-file-pane-head")).toContainText("已保存");
  await page.getByRole("button", { name: "重命名 notes/todo.md", exact: true }).click();
  await page.getByLabel("重命名 notes/todo.md").fill("notes/done.md");
  await page.locator(".claw-tree-row.editing").getByRole("button", { name: "保存", exact: true }).click();
  await expect(page.getByRole("button", { name: "notes/done.md", exact: true })).toBeVisible();
  await expect(page.locator(".claw-editor-path")).toHaveText("notes/done.md");
  await expect(page.getByLabel("文件内容")).toHaveValue("待办 1");
  await page.getByLabel("搜索工作区文件").fill("done");
  await expect(page.getByRole("button", { name: "notes/done.md", exact: true })).toBeVisible();
  await page.getByLabel("搜索工作区文件").fill("");
  await page.getByRole("button", { name: "删除 notes/done.md", exact: true }).click();
  await page.locator(".claw-tree-row.deleting").getByRole("button", { name: "确认删除", exact: true }).click();
  await expect(page.getByRole("button", { name: "notes/done.md", exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "notes", exact: true }).hover();
  await page.getByRole("button", { name: "删除 notes", exact: true }).click();
  await page.locator(".claw-tree-row.deleting").getByRole("button", { name: "确认删除", exact: true }).click();
  await expect(page.getByRole("button", { name: "notes", exact: true })).toHaveCount(0);

  await page.locator(".claw-tabs").getByRole("button", { name: "设置", exact: true }).click();
  await page.getByLabel("名称").fill(renamed);
  await page.getByRole("button", { name: "保存基本设置", exact: true }).click();
  await expect(page.locator(".claw-title h1")).toHaveText(renamed);
  const list = await (await request.get("/api/v1/claws")).json() as Claw[];
  const claw = list.find((item) => item.name === renamed);
  expect(claw).toBeTruthy();
  const settings = page.locator(".claw-settings");
  await expect(settings).not.toContainText("智能体：");
  const targetFields = page.locator(".claw-target-fields");
  await targetFields.getByRole("combobox", { name: "渠道", exact: true }).press("ArrowDown");
  await page.getByRole("option", { name: /备用渠道/ }).click();
  await targetFields.getByRole("combobox", { name: "模型", exact: true }).press("ArrowDown");
  await page.getByRole("option", { name: /备用模型/ }).click();
  await page.getByRole("button", { name: "保存模型与渠道", exact: true }).click();
  await expect(settings).toContainText("模型与渠道已保存");
  const targeted = (await (await request.get("/api/v1/claws")).json() as Claw[]).find((item) => item.id === claw!.id);
  expect(targeted?.provider).toBe(providerId);
  expect(targeted?.model).toBe("backup-model");
  await expect(page.locator(".claw-title")).not.toContainText("智能体");
  const restored = await request.patch(`/api/v1/claws/${claw!.id}`, { data: { provider: "dummy", model: "dummy" } });
  expect(restored.ok()).toBeTruthy();

  await page.locator(".claw-tabs").getByRole("button", { name: "提示词", exact: true }).click();
  await expect(page.getByLabel("系统提示词模板")).toHaveValue(/\{\{base_prompt\}\}/);
  await expect(page.locator(".claw-prompt-preview")).toContainText("# 更新后的说明");
  await page.getByLabel("系统提示词模板").fill("自定义模板\n{{claw_name}}\n{{base_prompt}}\n{{AGENTS.md}}");
  await expect(page.locator(".claw-prompt-preview")).toContainText("自定义模板");
  await expect(page.locator(".claw-prompt-preview")).toContainText("# 更新后的说明");
  await page.getByRole("button", { name: "保存模板", exact: true }).click();
  await expect(page.locator(".claw-prompt")).toContainText("提示词模板已保存");
  const promptView = await (await request.get(`/api/v1/claws/${claw!.id}/prompt`)).json() as ClawPromptView;
  expect(promptView.template).toContain("{{claw_name}}");

  await page.locator(".claw-tabs").getByRole("button", { name: "工具", exact: true }).click();
  await expect(page.locator(".claw-tools")).toContainText("工具页已预留，尚未接入");

  await page.locator(".claw-tabs").getByRole("button", { name: "唤醒", exact: true }).click();
  await expect(page.locator(".claw-wake-summary")).toContainText("未启用");
  await page.locator(".claw-field").click();
  await expect(page.getByRole("checkbox", { name: "启用定时唤醒" })).toBeChecked();
  await page.getByLabel("唤醒间隔（分钟，1–10080）").fill("1");
  await page.getByLabel("唤醒指令").fill("检查工作区");
  await page.getByRole("button", { name: "保存唤醒设置", exact: true }).click();
  await expect(page.locator(".claw-wake")).toContainText("唤醒设置已保存");
  await expect(page.locator(".claw-wake-summary")).toContainText("已启用");

  await page.getByLabel("本次指令（可选）").fill("手动检查");
  await page.getByRole("button", { name: "立即唤醒", exact: true }).click();
  await expect(page.locator(".claw-wake")).toContainText("已按自定义指令受理唤醒");
  await expect.poll(async () => {
    const messages = await (await request.get(`/api/v1/claws/${claw!.id}/messages`)).json() as Message[];
    return messages.length;
  }, { timeout: 8000 }).toBeGreaterThanOrEqual(4);
  await expect.poll(async () => {
    const status = await (await request.get(`/api/v1/sessions/${claw!.session_id}/status`)).json() as { phase: string };
    return status.phase;
  }, { timeout: 8000 }).toBe("idle");

  const updated = await (await request.get("/api/v1/claws")).json() as Claw[];
  const saved = updated.find((item) => item.id === claw!.id);
  expect(saved?.schedule_enabled).toBe(true);
  expect(saved?.schedule_minutes).toBe(1);
  const hook = await request.post(`/api/v1/claws/${claw!.id}/webhook`, {
    headers: { "X-Claw-Token": saved!.webhook_token },
    data: { message: "来自 webhook" },
  });
  expect(hook.status()).toBe(202);
  await expect.poll(async () => {
    const messages = await (await request.get(`/api/v1/claws/${claw!.id}/messages`)).json() as Message[];
    return messages.length;
  }, { timeout: 8000 }).toBeGreaterThanOrEqual(6);

  await page.locator(".claw-tabs").getByRole("button", { name: "唤醒", exact: true }).click();
  await expect(page.locator(".claw-runs")).toContainText("手动检查");
  await page.locator(".claw-runs").getByRole("button", { name: "刷新", exact: true }).click();
  await expect(page.locator(".claw-runs")).toContainText("Webhook");
  await page.locator(".claw-tabs").getByRole("button", { name: "对话", exact: true }).click();
  await expect(page.locator(".claw-messages")).toContainText("来自 webhook", { timeout: 8000 });
  await expect(page.locator(".claw-messages")).toContainText("测试用空模型", { timeout: 8000 });

  await page.locator(".claw-tabs").getByRole("button", { name: "设置", exact: true }).click();
  await page.getByRole("button", { name: "删除 Claw", exact: true }).click();
  await page.getByRole("button", { name: "确认删除 Claw 及其工作区", exact: true }).click();
  await expect.poll(async () => {
    const titles = page.locator(".claw-title h1");
    return (await titles.count()) ? await titles.first().innerText() : "";
  }).not.toBe(renamed);
  await expect.poll(async () => {
    const remaining = await (await request.get("/api/v1/claws")).json() as Claw[];
    return remaining.some((item) => item.id === claw!.id);
  }).toBe(false);
});
