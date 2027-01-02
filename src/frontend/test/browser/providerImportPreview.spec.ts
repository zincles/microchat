import { once } from "node:events";
import { createServer } from "node:http";
import { expect, test } from "@playwright/test";
import type { ProviderView } from "../../src/api/types.ts";

test("草稿与已保存渠道预览导入差异，保存按最新上游列表刷新", async ({ page, request }, { project }) => {
  const id = `preview-${project.name}`;
  const draft = `${id}-draft`;
  const renamed = `${id}-renamed`;
  const alias = `预览渠道 ${project.name}`;
  const apiKey = "local-preview-fixture";
  let ids = ["keep", "retired"];
  const upstream = createServer((req, res) => {
    res.setHeader("Content-Type", "application/json");
    if (req.headers.authorization !== `Bearer ${apiKey}`) {
      res.writeHead(401).end("{}");
      return;
    }
    res.end(JSON.stringify({ data: ids.map(id => ({ id, object: "model" })) }));
  }).listen(0, "127.0.0.1");
  const providers = async (): Promise<ProviderView[]> => (await request.get("/api/v1/providers")).json();

  try {
    await once(upstream, "listening");
    const addr = upstream.address();
    if (!addr || typeof addr === "string") throw new Error("无法读取测试上游端口");
    const baseURL = `http://127.0.0.1:${addr.port}/v1`;
    expect((await request.post("/api/v1/providers", { data: { id, alias, vendor: "custom", base_url: baseURL, api_key: apiKey } })).status()).toBe(201);
    expect((await request.post(`/api/v1/providers/${id}/refresh`)).ok()).toBe(true);
    expect((await request.patch("/api/v1/models", { data: { provider: id, upstream_id: "keep", display_name: "我的常用模型" } })).ok()).toBe(true);

    await page.goto("/");
    await page.locator("#model-btn").click();
    await page.getByRole("button", { name: "新增渠道", exact: true }).click();
    await page.getByRole("button", { name: "自定义", exact: true }).click();
    await page.getByLabel("接口地址", { exact: true }).fill(baseURL);
    await page.getByLabel("API Key", { exact: true }).fill(apiKey);
    const advanced = page.getByRole("button", { name: /高级设置$/ });
    await expect(advanced).toHaveAttribute("aria-expanded", "false");
    await expect(page.getByLabel("显示别名", { exact: true })).toBeVisible();
    await expect(page.getByText("启用渠道", { exact: true })).toBeVisible();
    await advanced.click();
    const identifier = page.getByLabel("渠道标识", { exact: true });
    const filter = page.getByLabel("模型筛选", { exact: true });
    const discover = page.getByRole("button", { name: "预览模型列表", exact: true });
    const preview = page.getByRole("region", { name: "上游发现的模型" });

    await identifier.fill(id);
    await advanced.click();
    await expect(identifier).toBeHidden();
    await discover.click();
    await expect(page.getByText("渠道标识已存在，请更换标识")).toBeVisible();
    await identifier.fill(draft);
    await filter.fill("no-match");
    await discover.click();
    await expect(preview.getByText("当前没有待导入或移除的模型")).toBeVisible();
    expect((await providers()).some(provider => provider.id === draft)).toBe(false);

    await page.goto("/");
    if (await page.locator("#sessions-bar").evaluate(el => el.hasAttribute("inert"))) {
      await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
    }
    await page.getByRole("button", { name: "设置", exact: true }).click();
    await page.getByRole("button", { name: "查看渠道列表", exact: true }).click();
    await page.getByRole("button", { name: new RegExp(`^${alias} ${id}`) }).click();
    await expect(page.getByLabel("显示别名", { exact: true })).toHaveValue(alias);
    await expect(page.getByRole("heading", { name: alias, exact: true })).toBeVisible();
    await expect(identifier).toBeHidden();
    await advanced.click();
    await identifier.fill(renamed);
    await expect(page.locator(".provider-heading code")).toHaveText(id);
    ids = ["keep", "upcoming"];
    await discover.click();
    const group = (name: string) => preview.locator("details").filter({ has: page.getByText(name, { exact: true }) });
    await expect(group("预计移除（1）").locator("code")).toHaveText("retired");
    await expect(group("预计新增（1）").locator("code")).toHaveText("upcoming");
    await preview.getByText("保留（1）", { exact: true }).click();
    await expect(group("保留（1）").getByText("我的常用模型")).toBeVisible();

    await filter.fill("no-match");
    await expect(preview).toHaveCount(0);
    await discover.click();
    await expect(group("预计移除（2）").getByText("我的常用模型")).toBeVisible();
    await filter.fill("*");
    await discover.click();
    await expect(page.getByText(/^获取模型失败：/)).toBeVisible();
    await expect(preview).toHaveCount(0);
    const saved = (await providers()).find(provider => provider.id === id);
    expect(saved?.models.map(model => model.upstream_id).sort()).toEqual(["keep", "retired"]);
    expect(saved?.model_filter).toBe("");

    await filter.fill("");
    await discover.click();
    await expect(group("预计新增（1）")).toContainText("upcoming");
    ids = ["keep", "latest"];
    await advanced.click();
    const update = page.waitForRequest(req => req.url().endsWith(`/api/v1/providers/${id}`) && req.postDataJSON()?.new_id === renamed);
    await page.getByRole("button", { name: "保存并刷新", exact: true }).click();
    expect((await update).postDataJSON()).toEqual({ new_id: renamed });
    await expect(page.getByText(/^已保存并刷新：/)).toBeVisible();
    await expect(page.locator(".provider-heading code")).toHaveText(renamed);
    await expect(preview).toHaveCount(0);
    const final = (await providers()).find(provider => provider.id === renamed);
    expect(final?.models.map(model => model.upstream_id).sort()).toEqual(["keep", "latest"]);
    expect(final?.models.find(model => model.upstream_id === "keep")?.display_name).toBe("我的常用模型");
  } finally {
    upstream.closeAllConnections();
    await upstream[Symbol.asyncDispose]();
    await request.delete(`/api/v1/providers/${id}`);
    await request.delete(`/api/v1/providers/${renamed}`);
  }
});
