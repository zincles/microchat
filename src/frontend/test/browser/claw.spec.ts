import { expect, test } from "@playwright/test";
import type { Claw } from "../../src/api/types.ts";

test("Claw 可创建、对话、编辑工作区、保存设置并接收 webhook", async ({ page, request }) => {
  await page.goto("/");
  const sidebar = page.locator("#sessions-bar");
  if (await sidebar.evaluate((element) => element.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
  }
  await page.getByRole("group", { name: "左栏模式" }).getByRole("button", { name: "Claw", exact: true }).click();
  await page.getByRole("button", { name: /新建 Claw/ }).click();
  await expect(page.locator(".claw-title h1")).toHaveText("Claw 1");

  await page.getByPlaceholder("给 Claw 发消息…").fill("你好 Claw");
  await page.locator(".claw-composer").getByRole("button", { name: "发送", exact: true }).click();
  await expect(page.locator(".claw-messages")).toContainText("测试用空模型", { timeout: 8000 });

  await page.locator(".claw-tabs").getByRole("button", { name: "工作区", exact: true }).click();
  const agentsFile = page.getByRole("button", { name: /^AGENTS\.md/ });
  await expect(agentsFile).toBeVisible();
  await agentsFile.click();
  await page.getByLabel("文件内容").fill("# 更新后的说明");
  await page.getByRole("button", { name: "保存", exact: true }).click();
  await expect(page.locator(".claw-file-pane-head")).not.toContainText("未保存");

  await page.locator(".claw-tabs").getByRole("button", { name: "设置", exact: true }).click();
  await page.getByLabel("名称").fill("小爪");
  await page.getByLabel("唤醒指令").fill("检查工作区");
  await page.getByRole("checkbox", { name: "定时唤醒" }).click();
  await page.getByLabel("唤醒间隔（分钟）").fill("1");
  await page.getByRole("button", { name: "保存设置", exact: true }).click();
  await expect(page.locator(".claw-title h1")).toHaveText("小爪");
  await expect(page.locator(".claw-channel")).toContainText("X-Claw-Token");

  const list = await (await request.get("/api/v1/claws")).json() as Claw[];
  const claw = list.find((item) => item.name === "小爪");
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
  await expect(page.locator(".claw-empty-state")).toBeVisible();
});
