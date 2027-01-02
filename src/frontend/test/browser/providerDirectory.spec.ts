import { once } from "node:events";
import { createServer } from "node:http";
import { expect, test, type Page } from "@playwright/test";
import type { ProviderGroup, ProviderView } from "../../src/api/types.ts";

async function openProviderList(page: Page) {
  await page.goto("/");
  if (await page.locator("#sessions-bar").evaluate(el => el.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
  }
  await page.getByRole("button", { name: "设置", exact: true }).click();
  await page.getByRole("button", { name: "查看渠道列表", exact: true }).click();
  return page.locator("#setting-provider-list");
}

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

    const directory = await openProviderList(page);
    const search = directory.getByRole("textbox", { name: "搜索渠道、服务商、分组或模型" });
    const scope = directory.getByRole("group", { name: "显示范围" });
    async function selectScope(value: string) {
      const filter = scope.getByRole("button", { name: value, exact: true });
      await filter.press("Enter");
      await expect(filter).toHaveAttribute("aria-pressed", "true");
      await expect(scope.getByRole("button", { pressed: true })).toHaveCount(1);
    }
    const folderToggle = directory.getByRole("button", { name: new RegExp(`^${folder} (显示 |[0-9]+ 个渠道)`) });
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
    await expect(directory.getByRole("button", { name: paused, exact: true })).toHaveAccessibleDescription(/已停用/);
    await directory.getByRole("button", { name: `${paused} 的更多操作` }).click();
    const pausedMenu = page.getByRole("menu", { name: `${paused} 的操作` });
    await expect(pausedMenu.getByRole("menuitem", { name: "删除渠道" })).toBeVisible();
    await expect(pausedMenu.getByRole("menuitem", { name: "测试连接" })).toHaveCount(0);
    await page.keyboard.press("Escape");
    const pausedModels = directory.getByRole("button", { name: `查看 ${paused} 的全部模型（0 个）`, exact: true });
    await pausedModels.click();
    await expect(page.getByRole("tab", { name: "模型配置" })).toHaveAttribute("aria-selected", "true");
    await expect(page.getByText("渠道已停用，启用并保存后会重新导入模型。")).toBeVisible();
    await back.click();
    await expect(pausedModels).toBeFocused();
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
    const allModels = directory.getByRole("button", { name: `查看 ${alias}（${single}） 的全部模型（3 个）`, exact: true });
    await allModels.press("Enter");
    await expect(page.getByRole("heading", { name: alias, exact: true })).toBeVisible();
    await expect(modelSearch).toHaveValue("");
    await expect(table).toContainText("unrelated-model");
    await back.click();
    await expect(allModels).toBeFocused();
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

test("在列表测试已存连接，失败可重试，迟到结果不会覆盖改过的渠道", async ({ page, request }, { project }) => {
  const id = `directory-probe-${project.name}`;
  const alias = `连接测试 ${project.name}`;
  const nextAlias = `${alias} 已修改`;
  const key = "local-directory-probe";
  let ids = ["archived-model"];
  let unavailable = false;
  let delayNext = false;
  const started = Promise.withResolvers<void>();
  const release = Promise.withResolvers<void>();
  const upstream = createServer(async (req, res) => {
    res.setHeader("Content-Type", "application/json");
    if (req.headers.authorization !== `Bearer ${key}`) { res.writeHead(401).end("{}"); return; }
    if (unavailable) { res.writeHead(503).end("{}"); return; }
    if (delayNext) {
      delayNext = false;
      started.resolve();
      await release.promise;
    }
    res.end(JSON.stringify({ data: ids.map(id => ({ id, object: "model" })) }));
  }).listen(0, "127.0.0.1");
  let created = false;
  try {
    await once(upstream, "listening");
    const address = upstream.address();
    if (!address || typeof address === "string") throw new Error("无法读取测试上游端口");
    const response = await request.post("/api/v1/providers", { data: {
      id, alias, vendor: "custom", base_url: `http://127.0.0.1:${address.port}/v1`, api_key: key,
    } });
    created = response.status() === 201;
    expect(created).toBe(true);
    expect((await request.post(`/api/v1/providers/${id}/refresh`)).ok()).toBe(true);

    const directory = await openProviderList(page);
    const primary = page.getByRole("button", { name: `${alias} ${id}`, exact: true });
    const row = directory.getByRole("listitem").filter({ has: primary });
    const more = row.getByRole("button", { name: /的更多操作$/ });
    const testConnection = page.getByRole("menuitem", { name: "测试连接", exact: true });
    const status = row.getByRole("status");
    const secretReads: string[] = [];
    page.on("request", req => {
      if (req.url().endsWith("/api-key")) secretReads.push(req.url());
    });
    unavailable = true;
    await more.click();
    await testConnection.click();
    await expect(status).toContainText(/连接失败.*503/);

    unavailable = false;
    ids = ["fresh-model", "second-model"];
    await row.getByRole("button", { name: "重试连接测试" }).click();
    await expect(status).toHaveText("连接成功：2 个模型");
    await expect(row.getByRole("button", { name: /的全部模型（1 个）$/ })).toBeVisible();
    const providers = await (await request.get("/api/v1/providers")).json() as ProviderView[];
    expect(providers.find(provider => provider.id === id)?.models.map(model => model.upstream_id)).toEqual(["archived-model"]);
    expect(secretReads).toHaveLength(0);
    await row.getByRole("button", { name: "收起测试结果" }).click();
    await expect(more).toBeFocused();

    delayNext = true;
    await more.click();
    await testConnection.click();
    await started.promise;
    await expect(status).toHaveText("正在测试连接…");
    await row.getByRole("button", { name: /的全部模型（1 个）$/ }).click();
    await expect(page.locator(".provider-models table")).toContainText("archived-model");
    await page.getByRole("button", { name: "返回列表", exact: true }).click();
    await expect(status).toHaveText("正在测试连接…");
    await more.click();
    await expect(testConnection).toBeDisabled();
    await page.keyboard.press("Escape");
    await primary.click();
    await page.getByLabel("显示别名", { exact: true }).fill(nextAlias);
    await expect(page.getByRole("heading", { name: alias, exact: true })).toBeVisible();
    await page.getByRole("button", { name: "保存并刷新", exact: true }).click();
    await expect(page.getByRole("heading", { name: nextAlias, exact: true })).toBeVisible();
    await page.getByRole("button", { name: "返回列表", exact: true }).click();
    await expect(directory.getByRole("button", { name: `${nextAlias} ${id}`, exact: true })).toBeVisible();
    const completed = page.waitForResponse(resp => resp.url().endsWith(`/providers/${id}/test`));
    release.resolve();
    await (await completed).finished();
    await expect(directory.getByText("连接成功：2 个模型")).toHaveCount(0);
  } finally {
    release.resolve();
    upstream.closeAllConnections();
    await upstream[Symbol.asyncDispose]();
    if (created) await request.delete(`/api/v1/providers/${id}`);
  }
});
