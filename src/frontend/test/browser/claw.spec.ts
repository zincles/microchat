import { expect, test } from "@playwright/test";
import type { Claw } from "../../src/api/types.ts";

test("Claw 可创建、对话、编辑工作区、保存设置并接收 webhook", async ({ page, request }, testInfo) => {
  const renamed = `小爪-${testInfo.project.name}`;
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
  await page.getByLabel("唤醒指令").fill("检查工作区");
  await page.locator(".claw-field").click();
  await expect(page.getByRole("checkbox", { name: "定时唤醒" })).toBeChecked();
  await page.getByLabel("唤醒间隔（分钟，1–10080）").fill("1");
  await page.getByRole("button", { name: "保存设置", exact: true }).click();
  await expect(page.locator(".claw-title h1")).toHaveText(renamed);
  await expect(page.locator(".claw-channel")).toContainText("X-Claw-Token");

  const list = await (await request.get("/api/v1/claws")).json() as Claw[];
  const claw = list.find((item) => item.name === renamed);
  expect(claw?.schedule_enabled).toBe(true);
  expect(claw?.schedule_minutes).toBe(1);
  const hook = await request.post(`/api/v1/claws/${claw!.id}/webhook`, {
    headers: { "X-Claw-Token": claw!.webhook_token },
    data: { message: "来自 webhook" },
  });
  expect(hook.status()).toBe(202);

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
