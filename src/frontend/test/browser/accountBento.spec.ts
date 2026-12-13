import { expect, test } from "@playwright/test";

test("账户概览以便当盒展示身份和实例状态", async ({ page }) => {
  const pageErrors: string[] = [];
  page.on("pageerror", error => pageErrors.push(error.message));
  await page.goto("/");
  if (await page.locator("#sessions-bar").evaluate(element => element.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
  }
  await page.getByRole("button", { name: /^账户，在线客户端/ }).click();
  const account = page.locator("#account-view");
  await expect(account).toBeVisible();
  await expect(account.getByText("root", { exact: true })).toBeVisible();
  await expect(account.getByText("实例所有者", { exact: true })).toBeVisible();
  await expect(account.getByText("单用户模式", { exact: true })).toBeVisible();
  await expect(account.getByText("免登录访问", { exact: true })).toBeVisible();
  await expect(account.getByText("此账户使用实例工作区", { exact: true })).toBeVisible();
  const geometry = await account.locator(".account-grid").evaluate(element => {
    const rects = Object.fromEntries([".account-identity", ".account-mode", ".account-access", ".account-workspace"]
      .map(selector => {
        const rect = element.querySelector(selector)!.getBoundingClientRect();
        return [selector, { x: rect.x, y: rect.y, right: rect.right, bottom: rect.bottom, width: rect.width, height: rect.height }];
      }));
    return { viewport: innerWidth, documentWidth: document.documentElement.scrollWidth,
      columnGap: Number.parseFloat(getComputedStyle(element).columnGap), width: element.getBoundingClientRect().width, rects };
  });
  expect(geometry.documentWidth).toBeLessThanOrEqual(geometry.viewport);
  if (geometry.viewport <= 600) {
    expect(geometry.rects[".account-mode"].y).toBeGreaterThan(geometry.rects[".account-identity"].y);
    expect(geometry.rects[".account-access"].y).toBeGreaterThan(geometry.rects[".account-mode"].y);
    expect(geometry.rects[".account-workspace"].y).toBeGreaterThan(geometry.rects[".account-access"].y);
    expect(Math.abs(geometry.rects[".account-workspace"].width - geometry.width)).toBeLessThan(1);
  } else {
    expect(geometry.rects[".account-identity"].height).toBeGreaterThan(geometry.rects[".account-mode"].height);
    expect(Math.abs(geometry.rects[".account-mode"].y - geometry.rects[".account-identity"].y)).toBeLessThan(1);
    expect(Math.abs(geometry.rects[".account-identity"].right + geometry.columnGap - geometry.rects[".account-mode"].x)).toBeLessThan(1);
    expect(geometry.rects[".account-access"].y).toBeGreaterThan(geometry.rects[".account-mode"].y);
    expect(geometry.rects[".account-access"].bottom).toBeLessThanOrEqual(geometry.rects[".account-identity"].bottom + 1);
    expect(geometry.rects[".account-workspace"].y).toBeGreaterThan(geometry.rects[".account-identity"].bottom);
    expect(Math.abs(geometry.rects[".account-workspace"].width - geometry.width)).toBeLessThan(1);
  }
  const accountBox = await account.locator(".settings-box").evaluate(element => {
    const { x, width } = element.getBoundingClientRect();
    const content = document.querySelector("#content")!.getBoundingClientRect();
    return { x: x - content.x, width: width / content.width,
      inset: getComputedStyle(document.querySelector("#account-view")!).getPropertyValue("--settings-inset").trim() };
  });
  await page.getByRole("button", { name: "返回对话" }).click();
  await expect(account).toBeHidden();
  if (await page.locator("#sessions-bar").evaluate(element => element.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
  }
  await page.locator("#settings-open").click();
  const settingsBox = page.locator("#settings-view .settings-box").first();
  await expect(settingsBox).toBeVisible();
  const settingsGeometry = await settingsBox.evaluate(element => {
    const { x, width } = element.getBoundingClientRect();
    const content = document.querySelector("#content")!.getBoundingClientRect();
    return { x: x - content.x, width: width / content.width,
      inset: getComputedStyle(document.querySelector("#settings-view")!).getPropertyValue("--settings-inset").trim() };
  });
  expect(Math.abs(accountBox.x - settingsGeometry.x)).toBeLessThan(1);
  expect(Math.abs(accountBox.width - settingsGeometry.width)).toBeLessThan(0.001);
  expect(accountBox.inset).toBe(settingsGeometry.inset);
  expect(pageErrors).toEqual([]);
});

test("多用户账户便当盒说明仍明确共享工作区", async ({ page }) => {
  await page.goto("/");
  await page.route("**/api/v1/config/security", route => route.fulfill({ json: {
    enabled: true,
    mode: "multi",
    user_id: "member-1",
    username: "member",
    password_configured: true,
    entrance: "/login",
    unauthorized: "404",
  } }));
  if (await page.locator("#sessions-bar").evaluate(element => element.hasAttribute("inert"))) {
    await page.getByRole("button", { name: "打开会话栏", exact: true }).click();
  }
  await page.getByRole("button", { name: /^账户，在线客户端/ }).click();
  const account = page.locator("#account-view");
  await expect(account.getByText("member", { exact: true })).toBeVisible();
  await expect(account.getByText("实例成员", { exact: true })).toBeVisible();
  await expect(account.getByText("多用户模式", { exact: true })).toBeVisible();
  await expect(account.getByText("口令保护", { exact: true })).toBeVisible();
  await expect(account.getByText("与此实例中的其他账号共享", { exact: true })).toBeVisible();
  await expect(account.getByText("对话与实例资源共用；账号目前不代表独立的数据空间。", { exact: true })).toBeVisible();
});
