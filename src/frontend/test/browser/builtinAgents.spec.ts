import { expect, test, type Page } from "@playwright/test";
import type { AgentsConfig } from "../../src/api/config.ts";

async function openSidebar(page: Page): Promise<void> {
  const sidebar = page.locator("#sessions-bar");
  if (await sidebar.evaluate(el => el.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
    await expect(sidebar).not.toHaveAttribute("inert");
  }
}

test("内置助手的隐藏与复制保留已有会话和未发送文字", async ({ page, context, request }, info) => {
  // 两个浏览器项目使用同一个临时服务，只有触屏项目修改内置目录。
  test.skip(info.project.name !== "touch", "内置目录的写入由触屏用例覆盖");
  const catalog = async (): Promise<AgentsConfig> => {
    const response = await request.get("/api/v1/agents");
    expect(response.ok()).toBe(true);
    return response.json();
  };
  const initial = await catalog();
  const rolePlayer = initial.agents.find(agent => agent.id === "roleplayer");
  expect(rolePlayer?.builtin).toBe(true);
  expect(rolePlayer?.hidden).toBeFalsy();
  const title = "RolePlayer 历史会话";
  const imported = await request.post("/api/v1/sessions/import-json", { data: {
    version: 4, title, agent_id: "roleplayer", provider: "dummy", model: "dummy",
    messages: [{ role: "user", content: "已有的角色扮演记录" }],
  } });
  expect(imported.ok()).toBe(true);

  await page.goto("/");
  await page.locator("#agent-btn").click();
  await page.getByRole("option", { name: "RolePlayer", exact: true }).click();
  await expect(page.locator("#agent-btn")).toHaveAttribute("aria-description", "当前助手：RolePlayer");
  await page.locator("#composer-input").fill("保留未发送的文字");

  const settings = await context.newPage();
  await settings.goto("/");
  await openSidebar(settings);
  await settings.getByRole("button", { name: "设置", exact: true }).click();
  await settings.getByRole("button", { name: "智能体", exact: true }).click();
  await settings.getByRole("button", { name: "内置助手", exact: true }).click();
  const panel = settings.getByRole("dialog", { name: "内置助手" });
  const toggle = panel.getByRole("switch", { name: "启用 RolePlayer" });
  await expect(toggle).toBeChecked();

  try {
    await toggle.click();
    await expect(toggle).not.toBeChecked();
    await expect.poll(async () => (await catalog()).agents.find(agent => agent.id === "roleplayer")?.hidden).toBe(true);
    await page.bringToFront();
    await expect(page.locator("#agent-btn")).toHaveAttribute("aria-description", "当前助手：默认助手");
    await expect(page.locator("#composer-input")).toHaveValue("保留未发送的文字");
    await openSidebar(page);
    await page.getByRole("button", { name: title, exact: true }).click();
    await expect(page.getByText("已有的角色扮演记录", { exact: true })).toBeVisible();
    await expect(page.locator("#agent-btn")).toHaveAttribute("aria-description", "当前助手：RolePlayer（已隐藏）");
    await page.locator("#agent-btn").click();
    await expect(page.getByRole("option", { name: "默认助手", exact: true })).toBeVisible();
    await expect(page.getByRole("option", { name: "RolePlayer", exact: true })).toHaveCount(0);

    await settings.bringToFront();
    await toggle.click();
    await expect(toggle).toBeChecked();
    await expect.poll(async () => !!(await catalog()).agents.find(agent => agent.id === "roleplayer")?.hidden).toBe(false);
    await panel.getByRole("button", { name: "复制 RolePlayer", exact: true }).click();
    await expect(settings.getByText(/编辑.*RolePlayer.*副本/)).toBeVisible();
    const copy = (await catalog()).agents.find(agent => agent.id !== "roleplayer" && agent.name.includes("RolePlayer") && !agent.builtin);
    expect(copy?.system_prompt).toBe(rolePlayer?.system_prompt);
    expect(copy?.abilities).toEqual(rolePlayer?.abilities);
  } finally {
    await request.put("/api/v1/agents/roleplayer/visibility", { data: { hidden: false } });
  }
});
