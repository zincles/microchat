import { once } from "node:events";
import { createServer } from "node:http";
import { expect, test } from "@playwright/test";
import type { ProviderGroup } from "../../src/api/types.ts";

test("渠道列表按状态和模型查找，返回时保留查找位置", async ({ page, request }, { project }) => {
  const suffix = project.name;
  const term = `delta-${suffix}`;
  const grouped = `directory-grouped-${suffix}`;
  const paused = `directory-paused-${suffix}`;
  const single = `directory-single-${suffix}`;
  const folder = `查找测试组 ${suffix}`;
  const alias = `常用渠道 ${suffix}`;
  const models = [`${term}-fast`, `${term}-pro`, "unrelated-model"];
  const upstream = createServer((_, response) => {
    response.setHeader("Content-Type", "application/json");
    response.end(JSON.stringify({ data: models.map(id => ({ id, object: "model" })) }));
  }).listen(0, "127.0.0.1");

  const created: string[] = [];
  let groupId: string | undefined;
  try {
    await once(upstream, "listening");
    const address = upstream.address();
    if (!address || typeof address === "string") throw new Error("无法读取测试上游端口");
    const group = await request.post("/api/v1/provider-groups", { data: { name: folder } });
    expect(group.status()).toBe(201);
    groupId = ((await group.json()) as ProviderGroup).id;
    for (const channel of [
      { id: grouped, alias, group_id: groupId, hidden_in_picker: true },
      { id: paused, alias: paused, group_id: groupId, disabled: true },
      { id: single, alias },
    ]) {
      const result = await request.post("/api/v1/providers", { data: {
        vendor: "custom", base_url: `http://127.0.0.1:${address.port}/v1`, ...channel,
      } });
      expect(result.status()).toBe(201);
      created.push(channel.id);
      if (channel.disabled) continue;
      expect((await request.post(`/api/v1/providers/${channel.id}/refresh`)).ok()).toBe(true);
      expect((await request.patch("/api/v1/models", { data: {
        provider: channel.id, upstream_id: models[0], display_name: channel.id === grouped ? "组内常用" : "独立常用",
      } })).ok()).toBe(true);
    }

    await page.goto("/");
    if (await page.locator("#sessions-bar").evaluate(el => el.hasAttribute("inert"))) {
      await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
    }
    await page.getByRole("button", { name: "设置", exact: true }).click();
    await page.getByRole("button", { name: "查看渠道列表", exact: true }).click();
    const directory = page.locator("#setting-provider-list");
    const search = directory.getByRole("textbox", { name: "搜索渠道、服务商、分组或模型" });
    const scope = directory.getByRole("combobox", { name: "显示范围" });
    async function selectScope(value: string) {
      await scope.press("ArrowDown");
      await page.getByRole("option", { name: value, exact: true }).click();
    }
    const folderToggle = directory.getByRole("button", { name: new RegExp(`^${folder} `) });
    const groupedMatch = directory.getByRole("button", { name: new RegExp(`^查看 ${alias}（${grouped}） 的 2 个匹配模型`) });
    const singleMatch = directory.getByRole("button", { name: new RegExp(`^查看 ${alias}（${single}） 的 2 个匹配模型`) });
    const back = page.getByRole("button", { name: "返回列表", exact: true });
    const modelSearch = page.getByRole("textbox", { name: "搜索名称、模型 ID 或品牌" });
    const table = page.locator(".provider-models table");

    await expect(folderToggle).toHaveAttribute("aria-expanded", "false");
    const query = `  ${term.toUpperCase()}  `;
    await search.fill(query);
    await expect(directory.getByRole("status")).toHaveText("找到 2 个渠道");
    await expect(folderToggle).toHaveAttribute("aria-expanded", "true");
    await expect(folderToggle).toContainText("显示 1 / 2 个渠道");
    await expect(groupedMatch).toContainText(term);
    await expect(singleMatch).toBeVisible();
    await selectScope("模型选择器中隐藏");
    await expect(singleMatch).toHaveCount(0);
    await expect(directory.getByRole("status")).toHaveText("找到 1 个渠道");
    await groupedMatch.focus();
    await groupedMatch.press("Enter");
    await expect(page.getByRole("tab", { name: "模型配置" })).toHaveAttribute("aria-selected", "true");
    await expect(modelSearch).toHaveValue(query.trim());
    await expect(table.locator("tbody tr")).toHaveCount(2);
    await expect(table).toContainText("组内常用");
    await expect(table).not.toContainText("unrelated-model");
    await back.click();
    await expect(groupedMatch).toBeFocused();
    await expect(search).toHaveValue(query);

    await selectScope("已停用");
    await expect(directory.getByRole("status")).toHaveText("没有匹配的渠道或分组");
    await search.fill("");
    await expect(directory.getByRole("button", { name: new RegExp(`^${paused} 已停用`) })).toBeVisible();
    await directory.getByRole("button", { name: "清除筛选" }).click();
    await expect(folderToggle).toHaveAttribute("aria-expanded", "false");
    await expect(search).toBeFocused();

    await search.fill(term);
    await selectScope("已启用");
    await singleMatch.click();
    await expect(table).toContainText("独立常用");
    await expect(table.locator("tbody tr")).toHaveCount(2);
    await back.click();
    const more = directory.getByRole("button", { name: `${alias}（${single}） 的更多操作`, exact: true });
    await more.click();
    await page.getByRole("menuitem", { name: "查看全部模型" }).click();
    await expect(modelSearch).toHaveValue("");
    await expect(table).toContainText("unrelated-model");
    await back.click();
    await more.click();
    await page.getByRole("menuitem", { name: "删除渠道" }).click();
    const confirm = page.getByRole("dialog");
    await expect(confirm).toContainText(single);
    await confirm.getByRole("button", { name: "取消", exact: true }).click();
    await expect(singleMatch).toBeVisible();
    expect(await directory.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
  } finally {
    upstream.closeAllConnections();
    await upstream[Symbol.asyncDispose]();
    for (const id of created) await request.delete(`/api/v1/providers/${id}`);
    if (groupId) await request.delete(`/api/v1/provider-groups/${groupId}`);
  }
});
