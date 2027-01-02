import { spawn } from "node:child_process";
import { once } from "node:events";
import { createServer } from "node:net";
import { fileURLToPath } from "node:url";
import { expect, test as base } from "@playwright/test";
import type { ModelRulesView } from "../../src/api/models.ts";

// Each project mutates the global rules. Give it its own serve.sh config and data directory.
const test = base.extend<{ rulesOrigin: string }>({
  rulesOrigin: async ({ request }, use) => {
    const socket = createServer().listen(0, "127.0.0.1");
    await once(socket, "listening");
    const address = socket.address();
    if (!address || typeof address === "string") throw new Error("无法分配测试端口");
    const released = once(socket, "close");
    socket.close();
    await released;
    const origin = `http://127.0.0.1:${address.port}`;
    const server = spawn("bash", ["test/browser/serve.sh"], {
      cwd: fileURLToPath(new URL("../../", import.meta.url)),
      env: { ...process.env, MICROCHAT_BROWSER_TEST_PORT: String(address.port) },
      stdio: "inherit",
    });
    const closed = once(server, "close");
    try {
      await expect.poll(async () => {
        if (server.exitCode !== null) throw new Error(`测试服务器退出：${server.exitCode}`);
        return (await request.get(origin + "/api/v1/health").catch(() => null))?.ok();
      }, { timeout: 60000 }).toBe(true);
      await use(origin);
    } finally {
      server.kill("SIGTERM");
      await closed;
    }
  },
});

test("模型规则文件夹保留停用状态、成员和匹配顺序", async ({ page, request, rulesOrigin }) => {
  test.setTimeout(120000);
  const endpoint = rulesOrigin + "/api/v1/config/model-rules";
  const readRules = async (): Promise<ModelRulesView> => {
    const response = await request.get(endpoint);
    expect(response.ok()).toBe(true);
    return response.json();
  };
  const rule = (id: string) => ({ id, match_exact: id, brand: id });
  const member = rule("folder-member");
  const tail = rule("folder-tail");
  const seeded = { kind: "group", id: "seed", name: "已有组", rules: [rule("folder-seed")] };
  const empty = { kind: "group", id: "empty", name: "空规则组", rules: [] };
  const anonymous = { match_exact: "anonymous-model", brand: "anonymous-brand" };
  expect((await request.put(endpoint, { data: { model_define_rules: [member, anonymous, seeded, tail, empty] } })).ok()).toBe(true);
  const catalog = (await readRules()).builtin_model_rules;
  const icons = catalog.find(entry => entry.id === "model-icons");
  const tool = catalog.find(entry => entry.kind !== "group" && entry.server_tools?.length);
  if (icons?.kind !== "group" || !icons.rules.length || !tool?.id) throw new Error("缺少内建图标或工具规则");
  const iconButton = page.getByRole("button", { name: new RegExp(`模型图标.*${icons.rules.length}\\s*条规则`) });
  const row = (id: string) => page.locator(".rule-row").filter({ has: page.getByText(`id: ${id}`, { exact: true }) });
  const open = async () => {
    await page.goto(rulesOrigin);
    if (await page.locator("#sessions-bar").evaluate(el => el.hasAttribute("inert"))) {
      await page.getByRole("button", { name: "打开会话栏" }).click();
    }
    await page.getByRole("button", { name: "设置", exact: true }).click();
    await page.getByRole("button", { name: "查看渠道列表", exact: true }).click();
    await page.getByRole("tab", { name: "全局模型规则" }).click();
  };
  const save = async () => {
    const response = page.waitForResponse(res => res.url() === endpoint && res.request().method() === "PUT");
    await page.getByRole("button", { name: "保存全局规则" }).click();
    expect((await response).ok()).toBe(true);
  };
  await open();
  await expect(iconButton).toHaveAttribute("aria-expanded", "false");
  for (const icon of icons.rules) await expect(row(icon.id!)).toBeHidden();
  const toolNumber = row(tool.id).locator(".rule-index");
  await expect(toolNumber).toBeVisible();
  const originalNumber = await toolNumber.innerText();
  await iconButton.press("Enter");
  await expect(iconButton).toBeFocused();
  const first = row(icons.rules[0].id!);
  await expect(first).toBeVisible();
  await expect(toolNumber).toHaveText(originalNumber);
  await first.locator("input[type=checkbox]").press("Space");
  await iconButton.click();
  await expect(iconButton).toHaveAttribute("aria-expanded", "false");
  await expect(iconButton).toContainText("已停用 1 条");
  await save();
  expect((await readRules()).disabled_builtin_model_rules).toContain(icons.rules[0].id);
  await open();
  await expect(iconButton).toHaveAttribute("aria-expanded", "false");
  await iconButton.click();
  await expect(first.locator("input[type=checkbox]")).not.toBeChecked();
  await expect(toolNumber).toHaveText(originalNumber);
  await iconButton.click();

  await page.getByRole("button", { name: "新增分组" }).click();
  const create = page.getByRole("dialog", { name: "新建规则组" });
  await create.getByRole("textbox", { name: "分组名称" }).fill("候选规则");
  const members = create.getByRole("combobox", { name: "组内规则" });
  await members.press("ArrowDown");
  await page.getByRole("option", { name: /folder-member/ }).click();
  await page.getByRole("option", { name: /anonymous-model/ }).click();
  await members.press("Escape");
  await create.getByRole("button", { name: "完成", exact: true }).click();
  await page.getByRole("button", { name: "候选规则 的分组操作" }).click();
  await page.getByRole("menuitem", { name: "编辑规则组" }).click();
  const edit = page.getByRole("dialog", { name: "编辑规则组" });
  await edit.getByRole("textbox", { name: "分组名称" }).fill("归档规则");
  await edit.getByRole("button", { name: "完成", exact: true }).click();
  await save();
  const before = (await readRules()).model_define_rules;
  const folder = before.find(entry => entry.kind === "group" && entry.name === "归档规则");
  expect(folder).toMatchObject({ rules: [member, anonymous] });
  expect(before).toContainEqual(expect.objectContaining({ kind: "group", id: "empty", name: "空规则组" }));
  await open();
  await expect(page.getByRole("button", { name: /空规则组.*0\s*条规则/ })).toBeVisible();
  const toggle = page.getByRole("button", { name: /归档规则.*2\s*条规则/ });
  if (await toggle.getAttribute("aria-expanded") === "true") await toggle.click();
  await expect(row(member.id)).toBeHidden();
  const tailNumber = row(tail.id).locator(".rule-index");
  const folded = await tailNumber.innerText();
  await toggle.click();
  await expect(row(member.id)).toBeVisible();
  await expect(tailNumber).toHaveText(folded);
  await page.getByRole("button", { name: "归档规则 的分组操作" }).click();
  await page.getByRole("menuitem", { name: "解散规则组" }).click();
  const confirm = page.getByRole("dialog", { name: "解散规则组" });
  await expect(confirm).toBeVisible();
  await confirm.getByRole("button", { name: "确认解散" }).click();
  await expect(toggle).toBeHidden();
  await expect(page.getByText("等于 anonymous-model", { exact: true })).toBeVisible();
  await expect(row(member.id)).toBeVisible();
  await save();
  expect((await readRules()).model_define_rules).toEqual(before.flatMap(entry =>
    entry === folder && entry.kind === "group" ? entry.rules : [entry]));

  // 给上游省略了 rules 字段的空组添加规则，再在编辑时解散分组。
  const emptyFolder = page.getByRole("button", { name: /空规则组.*0\s*条规则/ });
  await emptyFolder.click();
  await page.getByRole("button", { name: "在 空规则组 中新增规则" }).click();
  const form = page.locator(".rule-editor");
  await expect(form.getByRole("heading", { name: "新增规则", exact: true })).toBeFocused();
  await form.getByPlaceholder("例如 xai-grok").fill("added-in-empty-folder");
  await form.getByPlaceholder("例如 grok-4.7").fill("group-test-model");
  await form.getByPlaceholder("例如 xAI", { exact: true }).fill("first");
  await form.getByRole("button", { name: "完成编辑" }).click();
  await save();
  const savedEmpty = (await readRules()).model_define_rules.find(entry => entry.id === "empty");
  expect(savedEmpty).toMatchObject({ rules: [{ id: "added-in-empty-folder", brand: "first" }] });

  await row("added-in-empty-folder").getByRole("button", { name: "编辑" }).click();
  await form.getByPlaceholder("例如 xAI", { exact: true }).fill("updated");
  await page.getByRole("button", { name: "空规则组 的分组操作" }).click();
  await page.getByRole("menuitem", { name: "解散规则组" }).click();
  await page.getByRole("dialog", { name: "解散规则组" }).getByRole("button", { name: "确认解散" }).click();
  await form.getByRole("button", { name: "完成编辑" }).click();
  await save();
  const top = (await readRules()).model_define_rules;
  expect(top.filter(entry => entry.id === "added-in-empty-folder")).toEqual([
    expect.objectContaining({ brand: "updated", match_exact: "group-test-model" }),
  ]);
  expect(top.some(entry => entry.id === "empty")).toBe(false);
});
