import { once } from "node:events";
import { createServer } from "node:http";
import { expect, test } from "@playwright/test";
import type { Session } from "../../src/api/types.ts";

test("渠道组聚合同款模型并保留实际渠道，解散后渠道回到顶层", async ({ page, request }, { project }) => {
  const folder = `网关 ${project.name}`;
  const channels = ["入口甲", "入口乙"].map((alias, index) => ({ alias, id: `folder-${project.name}-${index}` }));
  const upstream = createServer((_, response) => {
    response.setHeader("Content-Type", "application/json");
    response.end(JSON.stringify({ data: [{ id: "shared-model", object: "model" }] }));
  }).listen(0, "127.0.0.1");
  try {
    await once(upstream, "listening");
    const address = upstream.address();
    if (!address || typeof address === "string") throw new Error("无法读取测试上游端口");
    for (const channel of channels) {
      expect((await request.post("/api/v1/providers", { data: {
        ...channel, vendor: "custom", base_url: `http://127.0.0.1:${address.port}/v1`,
      } })).status()).toBe(201);
      expect((await request.post(`/api/v1/providers/${channel.id}/refresh`)).ok()).toBe(true);
    }
    const title = `渠道选择 ${project.name}`;
    const imported = await request.post("/api/v1/sessions/import-json", { data: {
      version: 4, title, provider: "dummy", model: "dummy", messages: [{ role: "user", content: title }],
    } });
    expect(imported.status()).toBe(201);
    const { session } = await imported.json() as { session: Session };

    await page.goto("/");
    const openSidebar = async () => {
      if (await page.locator("#sessions-bar").evaluate(el => el.hasAttribute("inert"))) {
        await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
      }
    };
    const openSettings = async () => {
      await openSidebar();
      await page.getByRole("button", { name: "设置", exact: true }).click();
      await page.getByRole("button", { name: "查看渠道列表", exact: true }).click();
    };
    await openSidebar();
    await page.getByRole("button", { name: title, exact: true }).click();
    await openSettings();
    await page.getByRole("button", { name: "新建渠道组" }).click();
    const dialog = page.getByRole("dialog", { name: "新建渠道组" });
    await dialog.getByRole("textbox", { name: "渠道组名称" }).fill(folder);
    const members = dialog.getByRole("combobox", { name: "渠道组成员" });
    await members.press("ArrowDown");
    for (const channel of channels) await page.getByRole("option", { name: new RegExp(`^${channel.alias}.*${channel.id}`) }).click();
    await members.press("Escape");
    await dialog.getByRole("button", { name: "保存", exact: true }).click();
    const directory = page.getByRole("list", { name: "渠道", exact: true });
    const folderMembers = directory.getByRole("list", { name: `${folder}中的渠道` });
    for (const { alias, id } of channels) await expect(folderMembers.getByRole("button", { name: new RegExp(`^${alias} ${id}`) })).toBeVisible();
    await folderMembers.getByRole("button", { name: new RegExp(`^${channels[0].alias} ${channels[0].id}`) }).click();
    await expect(page.getByRole("heading", { name: channels[0].alias, exact: true })).toBeVisible();
    const channelHeader = page.locator(".provider-heading");
    await expect(channelHeader).toContainText(channels[0].id);
    await expect(channelHeader).toContainText(folder);
    await expect(channelHeader).toContainText("1 个模型");
    await expect(page.getByRole("tab", { name: "连接设置" })).toHaveAttribute("aria-selected", "true");
    const addedModels = page.getByRole("region", { name: "已导入模型" });
    await expect(addedModels).toContainText("shared-model");
    const beforePreview = await request.get("/api/v1/providers").then(response => response.json()) as Array<{ id: string; models?: unknown[] }>;
    await page.getByRole("button", { name: "预览模型列表", exact: true }).click();
    const discovered = page.getByRole("region", { name: "上游发现的模型" });
    await expect(discovered).toContainText("shared-model");
    await expect(discovered).toContainText("只读预览，尚未写入");
    const afterPreview = await request.get("/api/v1/providers").then(response => response.json()) as Array<{ id: string; models?: unknown[] }>;
    expect(afterPreview.find(item => item.id === channels[0].id)?.models?.length)
      .toBe(beforePreview.find(item => item.id === channels[0].id)?.models?.length);
    await page.getByRole("button", { name: "退出设置" }).click();

    await page.locator("#model-btn").click();
    await page.getByRole("button", { name: "按渠道", exact: true }).click();
    await page.getByRole("tab", { name: folder, exact: true }).click();
    const results = page.getByRole("tabpanel", { name: folder, exact: true });
    await expect(results.getByRole("row").filter({ has: page.getByRole("button", { name: /编辑渠道：入口/ }) })).toHaveCount(2);
    await results.getByRole("row").filter({ has: page.getByRole("button", { name: `编辑渠道：${channels[1].alias} (${channels[1].id})`, exact: true }) })
      .getByRole("button", { name: /shared.model/i }).click();
    await expect.poll(async () => {
      const sessions = await (await request.get("/api/v1/sessions")).json() as Session[];
      const selected = sessions.find(item => item.id === session.id);
      return [selected?.provider, selected?.model];
    }).toEqual([channels[1].id, "shared-model"]);

    await openSettings();
    const groupMenu = directory.getByRole("button", { name: `${folder} 的分组操作`, exact: true });
    await groupMenu.press("Enter");
    await page.getByRole("menuitem", { name: "编辑渠道组" }).click();
    const editGroup = page.getByRole("dialog", { name: "编辑渠道组" });
    await expect(editGroup.getByRole("textbox", { name: "渠道组名称" })).toHaveValue(folder);
    await editGroup.getByRole("button", { name: "取消" }).click();
    await expect(groupMenu).toBeFocused();
    await groupMenu.click();
    await page.getByRole("menuitem", { name: "解散渠道组" }).click();
    await page.getByRole("dialog", { name: "解散渠道组" }).getByRole("button", { name: "确认解散" }).click();
    await expect(directory.getByRole("button", { name: new RegExp(`^${folder}`) })).toHaveCount(0);
    for (const { alias, id } of channels) {
      await expect(directory.getByRole("button", { name: `查看 ${alias}（${id}） 的全部模型（1 个）`, exact: true })).toBeVisible();
    }
    await expect(page.getByRole("button", { name: "新建渠道组", exact: true })).toBeFocused();
    expect(await page.locator("#settings-view").evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
  } finally {
    upstream.closeAllConnections();
    await new Promise<void>(resolve => upstream.close(() => resolve()));
  }
});
