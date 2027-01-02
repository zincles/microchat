import { expect, test, type Page } from "@playwright/test";
import type { AgentsConfig, Prefs, PrefsView, ProviderView } from "../../src/api/types.ts";
import { FEATURE_IDS } from "../../src/utils/features.ts";

async function openSidebar(page: Page): Promise<void> {
  if (await page.locator("#sessions-bar").evaluate(el => el.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
    await expect(page.locator("#sessions-bar")).not.toHaveAttribute("inert");
  }
}

test("设置概览可直接调整常用项，完整目录和搜索保留返回焦点", async ({ page, request }) => {
  const [providerResponse, agentsResponse, prefsResponse] = await Promise.all([
    request.get("/api/v1/providers"), request.get("/api/v1/agents"), request.get("/api/v1/config/prefs"),
  ]);
  expect(providerResponse.ok() && agentsResponse.ok() && prefsResponse.ok()).toBe(true);
  const providers = await providerResponse.json() as ProviderView[];
  const agents = await agentsResponse.json() as AgentsConfig;
  let prefsView = await prefsResponse.json() as PrefsView;
  prefsView.prefs.send = "enter";
  prefsView.prefs.text_scale = "1.1";
  prefsView.prefs.preview = false;
  prefsView.prefs.markdown.enabled = false;
  prefsView.prefs.background = {};
  prefsView.prefs.features = { disabled: FEATURE_IDS.filter(id => id !== "chat") };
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
  const ruleRequests: string[] = [];
  page.on("request", request => {
    if (request.url().endsWith("/api/v1/system/status")) statusRequests.push(request.url());
    if (request.url().endsWith("/api/v1/config/model-rules")) ruleRequests.push(request.url());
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
  const overview = home.getByRole("region", { name: "常用设置" });
  await expect(overview.getByRole("button", { name: "查看渠道列表" })).toBeVisible();
  await expect(home.getByRole("button", { name: `智能体：${expectedAgents.toLocaleString("zh-CN")} 个` })).toBeVisible();
  await expect(home.getByRole("button", { name: `提示词片段：${expectedSegments.toLocaleString("zh-CN")} 个` })).toBeVisible();
  const themeModes = ["light", "dark", "auto"] as const;
  let currentTheme = themeModes.find(mode => mode === prefsView.prefs.theme) ?? "auto";
  const themeControl = home.getByRole("button", { name: /^颜色模式：/ });
  const styleControl = home.getByRole("button", { name: /^界面风格：/ });
  await expect(themeControl).toHaveAccessibleName(`颜色模式：${currentTheme === "auto" ? "自动" : currentTheme === "dark" ? "暗色" : "亮色"}，点击在亮色、暗色、自动之间循环切换`);
  for (let step = 0; step < themeModes.length; step++) {
    currentTheme = themeModes[(themeModes.indexOf(currentTheme) + 1) % themeModes.length];
    await themeControl.click();
    await expect.poll(() => prefsView.prefs.theme).toBe(currentTheme);
    await expect(themeControl).toHaveAccessibleName(`颜色模式：${currentTheme === "auto" ? "自动" : currentTheme === "dark" ? "暗色" : "亮色"}，点击在亮色、暗色、自动之间循环切换`);
  }
  let currentStyle = prefsView.prefs.theme_style === "md3" ? "md3" : "miuix";
  for (const style of [currentStyle === "miuix" ? "md3" : "miuix", currentStyle] as const) {
    currentStyle = style;
    await styleControl.click();
    await expect.poll(() => prefsView.prefs.theme_style).toBe(currentStyle);
    await expect(styleControl).toHaveAccessibleName(`界面风格：${currentStyle === "miuix" ? "Miuix" : "MD3"}，点击在 Miuix 和 MD3 之间切换`);
  }
  const modelCard = overview.getByRole("button", { name: "查看渠道列表" });
  await expect(modelCard).toHaveAccessibleDescription(`渠道 ${providers.length.toLocaleString("zh-CN")} 个 · 模型 ${expectedModels.toLocaleString("zh-CN")} 个`);
  const back = page.getByRole("button", { name: "返回设置目录", exact: true });
  await modelCard.press("Enter");
  await expect(page.getByRole("textbox", { name: "搜索渠道、服务商、分组或模型" })).toBeVisible();
  await back.click();
  await expect(modelCard).toBeFocused();

  const rules = overview.getByRole("button", { name: "全局模型规则", exact: true });
  expect(ruleRequests).toHaveLength(0);
  await rules.press("Enter");
  await expect(page.getByRole("tab", { name: "全局模型规则" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("button", { name: /^模型图标.*条规则/ })).toBeVisible();
  expect(ruleRequests.length).toBeGreaterThan(0);
  await back.click();
  await expect(rules).toBeFocused();

  for (const [label, anchor] of [
    ["新会话默认模型", "default-model"], ["发送方式", "send-mode"], ["界面缩放", "scale"],
  ]) {
    const shortcut = home.getByRole("button", { name: label, exact: true });
    if (anchor === "scale") await expect(shortcut).toHaveAccessibleDescription("110%");
    await shortcut.click();
    const field = page.locator(`#setting-${anchor}`);
    await expect(field).toBeFocused();
    if (anchor === "default-model") await expect(page.locator("#setting-auto-compact")).toBeHidden();
    if (anchor === "send-mode") {
      await field.getByRole("combobox", { name: "发送方式", exact: true }).press("ArrowDown");
      await page.getByRole("option", { name: "按 Ctrl+回车发送", exact: true }).click();
    }
    await back.click();
    await expect(shortcut).toBeFocused();
    if (anchor === "send-mode") await expect(shortcut).toHaveAccessibleDescription("Ctrl + 回车");
  }

  for (const [label, anchor, value] of [
    ["输入时预览", "input-preview", "已关闭"], ["消息格式", "markdown-enabled", "原文"],
    ["聊天背景", "background", "纯色"], ["侧栏功能", "features", "已显示 1 项"],
  ]) {
    const shortcut = overview.getByRole("button", { name: label, exact: true });
    await expect(shortcut).toHaveAccessibleDescription(value);
    await shortcut.click();
    const field = page.locator(`#setting-${anchor}`);
    await expect(field).toBeFocused();
    if (anchor === "input-preview") await field.getByText("输入时预览将要发送的内容", { exact: true }).click();
    await back.click();
    await expect(shortcut).toBeFocused();
  }
  await expect(overview.getByRole("button", { name: "输入时预览", exact: true })).toHaveAccessibleDescription("已开启");

  const create = overview.getByRole("button", { name: "新建渠道", exact: true });
  await create.click();
  await expect(page.getByRole("textbox", { name: "搜索服务商" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(create).toBeFocused();

  for (const [name, panel] of [[/^智能体：/, "#panel-agent"], [/^提示词片段：/, "#panel-prompt"]] as const) {
    const entry = overview.getByRole("button", { name });
    await entry.click();
    await expect(page.locator(panel)).toBeVisible();
    await back.click();
    await expect(entry).toBeFocused();
  }
  await expect(home.getByRole("button", { name: /^(会话|用量与性能|渠道与模型)$/ })).toHaveCount(0);
  const all = home.getByRole("button", { name: "全部设置", exact: true });
  await overview.getByRole("button", { name: "侧栏功能", exact: true }).press("Tab");
  await expect(all).toBeFocused();
  const search = home.getByRole("searchbox", { name: "搜索设置" });
  await search.fill("首屏加载条数");
  await home.getByRole("button", { name: "首屏加载条数", exact: true }).click();
  const historyWindow = page.locator("#setting-history-window");
  await expect(historyWindow).toBeFocused();
  await historyWindow.getByRole("spinbutton").fill("13");
  const advancedChat = page.getByText("上下文、压缩与标题", { exact: true });
  await advancedChat.click();
  await expect(historyWindow).toBeHidden();
  await advancedChat.click();
  await expect(historyWindow.getByRole("spinbutton")).toHaveValue("13");
  await back.click();
  await expect(home.getByRole("button", { name: "首屏加载条数", exact: true })).toBeFocused();
  await search.fill("用量与性能");
  const performance = home.getByRole("button", { name: "用量与性能", exact: true });
  await expect(performance).toBeVisible();
  expect(statusRequests).toHaveLength(0);
  await performance.click();
  const server = page.locator("#panel-server-status");
  await expect(server.getByText("今日 Token", { exact: true })).toBeVisible();
  await expect(server.getByText("今日成本", { exact: true })).toBeVisible();
  await expect(server.getByText("暂未统计", { exact: true })).toHaveCount(2);
  await expect(server.getByRole("meter", { name: "CPU 占用" })).toHaveJSProperty("value", 18.4);
  const ram = server.getByRole("meter", { name: "已用 RAM" });
  await expect(ram).toHaveJSProperty("value", 7 * 1024 ** 3);
  await expect(ram).toHaveJSProperty("max", totalMemory);
  expect(statusRequests.length).toBeGreaterThan(0);
  await back.click();
  await expect(search).toHaveValue("用量与性能");
  await expect(performance).toBeFocused();

  await all.click();
  await expect(search).toHaveValue("用量与性能");
  await expect(performance).toBeVisible();
  await search.fill("");
  const channels = home.getByRole("button", { name: "渠道与模型", exact: true });
  await channels.click();
  await expect(page.getByRole("textbox", { name: "搜索渠道、服务商、分组或模型" })).toBeVisible();
  await page.getByRole("button", { name: "返回全部设置" }).click();
  await expect(channels).toBeFocused();
  await page.getByRole("button", { name: "返回设置概览" }).click();
  await expect(all).toBeFocused();
});

test("搜索新建渠道支持目录读取重试，保存后返回原搜索结果", async ({ page, request }, { project }) => {
  const id = `settings-create-${project.name}`;
  let offline = true;
  await page.route("**/api/v1/providers", async route => {
    if (offline && route.request().method() === "GET") {
      await route.fulfill({ status: 503, json: { error: "目录暂不可用" } });
    } else {
      await route.continue();
    }
  });
  try {
    await page.goto("/");
    await openSidebar(page);
    await page.getByRole("button", { name: "设置", exact: true }).click();
    const home = page.locator("#settings-home");
    await home.getByRole("button", { name: "全部设置", exact: true }).click();
    const search = home.getByRole("searchbox", { name: "搜索设置" });
    await search.fill("新建渠道");
    const create = home.getByRole("button", { name: "新建渠道", exact: true });
    await create.click();
    const retry = page.getByRole("button", { name: "重试", exact: true });
    await expect(retry).toBeVisible();
    await expect(page.getByRole("textbox", { name: "搜索服务商" })).toHaveCount(0);
    offline = false;
    await retry.click();
    await page.getByRole("button", { name: "自定义", exact: true }).click();
    await page.getByLabel("接口地址", { exact: true }).fill("http://127.0.0.1:1/v1");
    await page.getByText("启用渠道", { exact: true }).click();
    await page.getByRole("button", { name: "高级设置", exact: true }).click();
    await page.getByLabel("渠道标识", { exact: true }).fill(id);
    await page.getByRole("button", { name: "保存并停用", exact: true }).click();
    await expect(search).toHaveValue("新建渠道");
    await expect(create).toBeFocused();
    await expect(page.getByRole("heading", { name: "全部设置", exact: true })).toBeVisible();
    const providers = await (await request.get("/api/v1/providers")).json() as ProviderView[];
    expect(providers.find(provider => provider.id === id)?.disabled).toBe(true);
  } finally {
    await request.delete(`/api/v1/providers/${id}`);
  }
});

test("窄屏可在读取新渠道设置期间返回概览", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 720 });
  const { promise: gate, resolve: release } = Promise.withResolvers<void>();
  await page.route("**/api/v1/providers/presets", async route => {
    await gate;
    await route.continue();
  });
  await page.goto("/");
  await openSidebar(page);
  await page.getByRole("button", { name: "设置", exact: true }).click();
  const home = page.locator("#settings-home");
  const create = home.getByRole("button", { name: "新建渠道", exact: true });
  await expect(create).toBeVisible();
  await expect.poll(() => home.getByRole("button").evaluateAll(buttons => buttons.filter(button => {
    const bounds = button.getBoundingClientRect();
    return bounds.left < 0 || bounds.right > window.innerWidth || button.scrollWidth > button.clientWidth + 1;
  }).map(button => button.textContent?.trim()))).toEqual([]);
  try {
    const requested = page.waitForRequest("**/api/v1/providers/presets");
    await create.click();
    await requested;
    await expect(page.getByRole("status").filter({ hasText: "正在读取渠道设置" })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(create).toBeFocused();
  } finally {
    release();
  }
});
