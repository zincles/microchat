import { once } from "node:events";
import { createServer } from "node:http";
import { expect, test } from "@playwright/test";

test("策略组可配置候选并在首个渠道失败时回退", async ({ page, request }, info) => {
  const suffix = info.project.name;
  const badID = `strategy-bad-${suffix}`;
  const goodID = `strategy-good-${suffix}`;
  const poolID = `strategy-pool-${suffix}`;
  const virtualModel = `mixed-${suffix}`;
  const good = createServer((request, response) => {
    if (request.method === "GET") {
      response.writeHead(200, { "Content-Type": "application/json" });
      response.end(JSON.stringify({ data: [{ id: "backup" }] }));
      return;
    }
    response.writeHead(200, { "Content-Type": "text/event-stream" });
    response.end("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"回退成功\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n");
  }).listen(0, "127.0.0.1");
  try {
    await once(good, "listening");
    const address = good.address();
    if (!address || typeof address === "string") throw new Error("无法读取测试上游端口");
    const bad = await request.post("/api/v1/providers", {
      data: { id: badID, vendor: "custom", base_url: "http://127.0.0.1:1/v1" },
    });
    expect(bad.status()).toBe(201);
    const goodProvider = await request.post("/api/v1/providers", {
      data: { id: goodID, vendor: "custom", base_url: `http://127.0.0.1:${address.port}/v1` },
    });
    expect(goodProvider.status()).toBe(201);
    const refreshed = await request.post(`/api/v1/providers/${goodID}/refresh`);
    expect(refreshed.status()).toBe(200);
    const goodView = await refreshed.json() as { models?: Array<{ upstream_id: string }> };
    expect(goodView.models?.some((model) => model.upstream_id === "backup")).toBeTruthy();
    const created = await request.post("/api/v1/providers", {
      data: {
        id: poolID, name: `策略组 ${suffix}`, vendor: "strategy", hidden_in_picker: true,
        strategy: { model: virtualModel, candidates: [
          { provider: badID, model: "unreachable" },
          { provider: goodID, model: "backup" },
        ] },
      },
    });
    expect(created.status()).toBe(201);
    const title = `策略组会话 ${suffix}`;
    const imported = await request.post("/api/v1/sessions/import-json", {
      data: { version: 4, title, provider: poolID, model: virtualModel, messages: [{ role: "user", content: title }] },
    });
    expect(imported.status()).toBe(201);

    await page.goto("/");
    const sidebar = page.locator("#sessions-bar");
    if (await sidebar.evaluate((element) => element.hasAttribute("inert"))) {
      await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
    }
    await page.getByRole("button", { name: title, exact: true }).click();
    await page.locator("#composer-input").fill("请回答");
    await page.keyboard.press("Enter");
    await expect(page.locator(".messages-inner")).toContainText("回退成功", { timeout: 8000 });

    if (await sidebar.evaluate((element) => element.hasAttribute("inert"))) {
      await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
    }
    await page.getByRole("button", { name: "设置", exact: true }).click();
    await page.getByRole("button", { name: "查看渠道列表", exact: true }).click();
    await page.getByRole("button", { name: new RegExp(`^策略组 ${suffix} ${poolID}(?: |$)`) }).click();
    await expect(page.getByLabel("虚拟模型 ID")).toHaveValue(virtualModel);
    const advanced = page.getByRole("button", { name: /高级设置$/ });
    await expect(advanced).toHaveAttribute("aria-expanded", "false");
    await expect(page.locator(".strategy-candidates")).toBeVisible();
    await advanced.click();
    await expect(page.locator(".provider-switch-field").filter({ hasText: "在模型选择器中隐藏" }).locator("input")).toBeChecked();
    await expect(page.locator(".strategy-candidates")).toContainText("候选渠道（从上到下尝试）");
    await advanced.click();
    await expect(page.locator(".strategy-candidate")).toHaveCount(2);
    const backupRow = page.locator(".strategy-candidate").nth(1);
    await backupRow.getByRole("combobox", { name: "模型", exact: true }).press("ArrowDown");
    await page.getByRole("option", { name: /backup/i }).click();
    await page.getByRole("button", { name: "保存策略组", exact: true }).click();
    await expect(page.getByText(/已保存并刷新/)).toBeVisible({ timeout: 8000 });
  } finally {
    good.closeAllConnections();
    await new Promise<void>(resolve => good.close(() => resolve()));
  }
});
