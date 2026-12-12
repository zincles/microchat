import { expect, test, type Page } from "@playwright/test";
import type { ProviderView } from "../../src/api/types.ts";

async function openSidebar(page: Page): Promise<void> {
  if (await page.locator("#sessions-bar").evaluate(el => el.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
    await expect(page.locator("#sessions-bar")).not.toHaveAttribute("inert");
  }
}

test("设置概览收起渠道入口，全部设置保留完整目录、搜索与返回焦点", async ({ page, request }) => {
  const providerResponse = await request.get("/api/v1/providers");
  expect(providerResponse.ok()).toBe(true);
  const providers = await providerResponse.json() as ProviderView[];
  const expectedModels = providers.reduce((sum, provider) => sum + provider.models.length, 0);

  await page.goto("/");
  await openSidebar(page);
  await page.getByRole("button", { name: "设置", exact: true }).click();
  const home = page.locator("#settings-home");
  await expect(home).toBeVisible();
  const overview = home.getByRole("region", { name: "模型与用量概览" });
  await expect(overview.getByRole("button", { name: "查看渠道列表" })).toBeVisible();
  await expect(overview.getByText("模型数", { exact: true })).toBeVisible();
  await expect(overview.getByText(expectedModels.toLocaleString("zh-CN"), { exact: true })).toBeVisible();
  await expect(overview.getByText(`供应商：${providers.length.toLocaleString("zh-CN")} 个`, { exact: true })).toBeVisible();
  await expect(overview.getByRole("group", { name: "今日 Token，暂未统计" })).toBeVisible();
  await expect(overview.getByRole("group", { name: "今日成本，暂未统计" })).toBeVisible();
  await expect(home.getByRole("button", { name: "渠道与模型规则", exact: true })).toHaveCount(0);
  const allSettings = home.getByRole("button", { name: "全部设置", exact: true });
  await expect(allSettings).toBeVisible();

  const overviewButton = overview.getByRole("button", { name: "查看渠道列表" });
  await overviewButton.focus();
  await expect(overviewButton).toBeFocused();
  await expect.poll(() => overview.evaluate(el => {
    const cards = [...el.children].filter(child => child instanceof HTMLElement).map(child => child.getBoundingClientRect());
    if (cards.length !== 3) return false;
    const [large, upper, lower] = cards;
    const gap = Number.parseFloat(getComputedStyle(el).rowGap);
    return large.left >= 0 && large.right <= innerWidth && upper.right <= innerWidth && lower.right <= innerWidth
      && Math.abs(large.height - upper.height - lower.height - gap) < 1;
  })).toBe(true);
  await overviewButton.press("Enter");
  const directory = page.locator("#setting-provider-list");
  await expect(directory.getByRole("list", { name: "渠道" })).toBeVisible();
  await page.getByRole("button", { name: "返回设置目录" }).click();

  await allSettings.click();
  await expect(page.getByRole("heading", { name: "全部设置" })).toBeVisible();
  await expect(home.getByRole("button", { name: "渠道与模型规则", exact: true })).toBeVisible();
  await page.getByRole("button", { name: /^渠道与模型规则/ }).click();
  await page.getByRole("tab", { name: "全局模型规则" }).click();
  await page.getByRole("button", { name: "返回全部设置" }).click();
  await page.getByRole("button", { name: "返回设置概览" }).click();

  const search = home.getByRole("searchbox", { name: "搜索设置" });
  await search.fill("渠道与模型规则");
  await expect(overview).toBeHidden();
  await expect(home.getByRole("status").filter({ hasText: "没有找到匹配的设置" })).toBeVisible();
  await home.getByRole("button", { name: "全部设置", exact: true }).click();
  const providerSearchResult = home.getByRole("button", { name: "渠道与模型规则", exact: true });
  await expect(providerSearchResult).toBeVisible();
  await providerSearchResult.click();
  await page.getByRole("button", { name: "返回全部设置" }).click();
  await expect(search).toHaveValue("渠道与模型规则");
  await page.getByRole("button", { name: "返回设置概览" }).click();

  await search.fill("字号");
  await expect(overview).toBeHidden();
  const result = home.getByRole("button", { name: "界面缩放", exact: true });
  await expect(result).toBeVisible();
  await result.click();
  await expect(page.locator("#panel-appearance")).toBeVisible();
  await page.getByRole("button", { name: "返回设置目录" }).click();
  await expect(search).toHaveValue("字号");
  await expect(result).toBeFocused();
});
