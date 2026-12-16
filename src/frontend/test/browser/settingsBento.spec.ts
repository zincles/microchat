import { expect, test, type Page } from "@playwright/test";
import type { AgentsConfig, Prefs, PrefsView, ProviderView } from "../../src/api/types.ts";

async function openSidebar(page: Page): Promise<void> {
  if (await page.locator("#sessions-bar").evaluate(el => el.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
    await expect(page.locator("#sessions-bar")).not.toHaveAttribute("inert");
  }
}

test("设置概览收起渠道入口，全部设置保留完整目录、搜索与返回焦点", async ({ page, request }) => {
  const [providerResponse, agentsResponse, prefsResponse] = await Promise.all([
    request.get("/api/v1/providers"), request.get("/api/v1/agents"), request.get("/api/v1/config/prefs"),
  ]);
  expect(providerResponse.ok() && agentsResponse.ok() && prefsResponse.ok()).toBe(true);
  const providers = await providerResponse.json() as ProviderView[];
  const agents = await agentsResponse.json() as AgentsConfig;
  let prefsView = await prefsResponse.json() as PrefsView;
  await page.route("**/api/v1/config/prefs", async route => {
    if (route.request().method() === "PUT") {
      prefsView = { ...prefsView, prefs: route.request().postDataJSON() as Prefs };
    }
    await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(prefsView) });
  });
  const expectedModels = providers.reduce((sum, provider) => sum + provider.models.length, 0);
  const expectedAgents = agents.agents.filter(agent => !agent.hidden).length;
  const expectedSegments = agents.segments?.length ?? 0;
  // 同一临时服务上的其他用例会新增渠道/智能体；概览计数按本用例开始时的快照核对。
  await page.route("**/api/v1/providers", route => route.fulfill({ json: providers }));
  await page.route("**/api/v1/agents", route => route.fulfill({ json: agents }));
  const statusRequests: string[] = [];
  page.on("request", request => {
    if (request.url().endsWith("/api/v1/system/status")) statusRequests.push(request.url());
  });
  const totalMemory = 16 * 1024 ** 3;
  await page.route("**/api/v1/system/status", route => route.fulfill({ json: {
    cpu_cores: 8,
    cpu_percent: 18.4,
    memory: { total_bytes: totalMemory, available_bytes: 9 * 1024 ** 3 },
    process_rss_bytes: 256 * 1024 ** 2,
  } }));
  await page.goto("/");
  await openSidebar(page);
  await page.getByRole("button", { name: "设置", exact: true }).click();
  const home = page.locator("#settings-home");
  await expect(home).toBeVisible();
  const overview = home.getByRole("region", { name: "模型与用量概览" });
  await expect(overview.getByRole("button", { name: "查看渠道列表" })).toBeVisible();
  await expect(home.getByRole("button", { name: `智能体：${expectedAgents.toLocaleString("zh-CN")} 个` })).toBeVisible();
  await expect(home.getByRole("button", { name: `提示词片段：${expectedSegments.toLocaleString("zh-CN")} 个` })).toBeVisible();
  const themeModes = ["light", "dark", "auto"] as const;
  let currentTheme = themeModes.find(mode => mode === prefsView.prefs.theme) ?? "auto";
  const themeControl = home.getByRole("button", { name: /^主题：/ });
  const styleControl = home.getByRole("button", { name: /^风格：/ });
  await expect(themeControl).toHaveAccessibleName(`主题：${currentTheme === "auto" ? "自动" : currentTheme === "dark" ? "暗色" : "亮色"}，点击在亮色、暗色、自动之间循环切换`);
  for (let step = 0; step < themeModes.length; step++) {
    currentTheme = themeModes[(themeModes.indexOf(currentTheme) + 1) % themeModes.length];
    await themeControl.click();
    await expect.poll(() => prefsView.prefs.theme).toBe(currentTheme);
    await expect(themeControl).toHaveAccessibleName(`主题：${currentTheme === "auto" ? "自动" : currentTheme === "dark" ? "暗色" : "亮色"}，点击在亮色、暗色、自动之间循环切换`);
  }
  let currentStyle = prefsView.prefs.theme_style === "md3" ? "md3" : "miuix";
  for (const style of [currentStyle === "miuix" ? "md3" : "miuix", currentStyle] as const) {
    currentStyle = style;
    await styleControl.click();
    await expect.poll(() => prefsView.prefs.theme_style).toBe(currentStyle);
    await expect(styleControl).toHaveAccessibleName(`风格：${currentStyle === "miuix" ? "Miuix" : "MD3"}，点击在 Miuix 和 MD3 之间切换`);
  }
  await expect(home.getByRole("button", { name: /^性能：RAM .+，CPU .+$/ })).toBeVisible();
  const performanceCard = home.getByRole("button", { name: /^性能：RAM .+，CPU .+$/ });
  await expect(performanceCard).toBeVisible();
  await expect(performanceCard).toHaveAttribute("aria-busy", "false");
  await expect(performanceCard).toContainText("7.0 GiB / 16.0 GiB");
  await expect(performanceCard).toContainText("18.4%");
  const meterWidths = await performanceCard.locator(".overview-meter > span").evaluateAll(elements =>
    elements.map(element => Number.parseFloat((element as HTMLElement).style.width)));
  expect(meterWidths[0]).toBeCloseTo(43.75, 1);
  expect(meterWidths[1]).toBeCloseTo(18.4, 1);
  expect(statusRequests).toHaveLength(1);
  await expect(overview.getByRole("group", { name: "今日 Token，暂未统计" })).not.toContainText(/—|\bM\b/);
  await expect(overview.getByRole("group", { name: "今日成本，暂未统计" })).not.toContainText(/—|\$/);
  await expect(home.getByRole("button", { name: /^(智能体|提示词片段|外观与输入|性能)$/ })).toHaveCount(0);
  const modelCard = overview.getByRole("button", { name: "查看渠道列表" });
  await expect(overview.getByText("模型数", { exact: true })).toBeVisible();
  await expect(modelCard.getByText(expectedModels.toLocaleString("zh-CN"), { exact: true })).toBeVisible();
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
    const tallCards = [...el.querySelectorAll<HTMLElement>(":scope > .overview-double-card")].map(child => child.getBoundingClientRect());
    const cards = [...el.querySelectorAll<HTMLElement>(":scope > .overview-models, :scope > .overview-stat")].map(child => child.getBoundingClientRect());
    const wideCards = [...el.querySelectorAll<HTMLElement>(":scope > .overview-wide-card")].map(child => child.getBoundingClientRect());
    if (cards.length !== 3 || tallCards.length !== 2 || wideCards.length !== 1) return false;
    const [large, upper, lower] = cards;
    const gap = Number.parseFloat(getComputedStyle(el).rowGap);
    const doubleRowHeight = 2 * 5.3 * Number.parseFloat(getComputedStyle(el).fontSize) + gap;
    return large.left >= 0 && large.right <= innerWidth && upper.right <= innerWidth && lower.right <= innerWidth
      && Math.abs(large.height - upper.height - lower.height - gap) < 1
      && tallCards.every(card => card.height >= doubleRowHeight - 1 && card.left >= 0 && card.right <= innerWidth)
      && Math.abs(tallCards[0].top - tallCards[1].top) < 1
      && wideCards.every(card => Math.abs(card.width - el.getBoundingClientRect().width) < 1 && card.left >= 0 && card.right <= innerWidth);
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
  await home.getByRole("button", { name: new RegExp(`^智能体：${expectedAgents.toLocaleString("zh-CN")} 个$`) }).click();
  await expect(page.locator("#panel-agent")).toBeVisible();
  await page.getByRole("button", { name: "返回设置目录" }).click();
  await home.getByRole("button", { name: new RegExp(`^提示词片段：${expectedSegments.toLocaleString("zh-CN")} 个$`) }).click();
  await expect(page.locator("#panel-prompt")).toBeVisible();
  await page.getByRole("button", { name: "返回设置目录" }).click();
  await expect(home.getByRole("button", { name: /^主题：/ })).toBeVisible();
  await home.getByRole("button", { name: /^性能：RAM .+，CPU .+$/ }).click();
  await expect(page.locator("#panel-server-status .resource-row").first()).toBeVisible();
  await page.getByRole("button", { name: "返回设置目录" }).click();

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

  await search.fill("自动压缩");
  await expect(overview).toBeHidden();
  const result = home.getByRole("button", { name: "自动压缩", exact: true });
  await expect(result).toBeVisible();
  await result.click();
  await expect(page.locator("#panel-chat")).toBeVisible();
  await page.getByRole("button", { name: "返回设置目录" }).click();
  await expect(search).toHaveValue("自动压缩");
  await expect(result).toBeFocused();
});
