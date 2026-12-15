import { strict as assert } from "node:assert";
import { test } from "node:test";
import { existsSync } from "node:fs";
import { join } from "node:path";
import {
  groupModelsByProvider,
  providerChoices,
  modelChoicesFor,
  providerIdForNextVendor,
  filterModelGroups,
  groupModelChoices,
  curModelLabelOf,
  modelAvailable,
  ORPHAN_MODEL_GROUP,
  deletionPlanSummary,
  modelKey,
  parseModelKey,
  modelLabel,
  modelOption,
  providerDisplayName,
} from "../src/utils/format.ts";
import { MODEL_ICON_OPTIONS } from "../src/utils/modelIcons.ts";
import { readSource, readBackend, readGlobalCss, SOURCE_ROOT } from "./helpers/contractSource.ts";

function modelSample() {
  return [
    {
      provider: "openrouter",
      items: [
        { value: modelKey("openrouter", "openai/gpt-4o"), label: "GPT-4o", provider_name: "OpenRouter", upstream_id: "openai/gpt-4o", brand: "OpenAI", owner: "OpenAI" },
        { value: modelKey("openrouter", "anthropic/claude-3.7"), label: "Claude 3.7", provider_name: "OpenRouter", upstream_id: "anthropic/claude-3.7", brand: "Anthropic", owner: "Anthropic" },
      ],
    },
    {
      provider: "本地",
      items: [
        { value: modelKey("本地", "qwen2.5:14b"), label: "Qwen 2.5 14B", provider_name: "本地 ollama", upstream_id: "qwen2.5:14b" },
      ],
    },
  ];
}

test("模型按 provider 分组；删除预览计数", () => {
  const groups = groupModelsByProvider([
    { provider: "a", upstream_id: "m1" },
    { provider: "a", upstream_id: "m2" },
    { provider: "b", upstream_id: "m3" },
  ]);
  assert.equal(groups.length, 2);
  assert.equal(groups[0].items.length, 2);
  const s = deletionPlanSummary({
    deleted_message_ids: ["x"],
    deleted_summary_ids: [],
    unlinked_message_ids: ["y", "z"],
  });
  assert.ok(s.includes("1 条消息") && s.includes("2 条消息解链"));
});

test("模型键往返：provider 里带 / 也不歧义；无分隔符 → null", () => {
  const k = modelKey("自建/代理", "deepseek/chat");
  assert.equal(k, "自建/代理|||deepseek/chat");
  assert.deepEqual(parseModelKey(k), { provider: "自建/代理", model: "deepseek/chat" });
  assert.equal(parseModelKey("没有分隔符"), null);
});

test("模型可用性：按 provider + upstream_id 精确匹配", () => {
  const models = [{ provider: "openai", upstream_id: "gpt-6" }, { provider: "xai", upstream_id: "grok-4.7" }];
  assert.equal(modelAvailable(models, { provider: "openai", model: "gpt-6" }), true);
  assert.equal(modelAvailable(models, { provider: "openai", model: "gpt-5" }), false);
  assert.equal(modelAvailable(models, { provider: "xai", model: "gpt-6" }), false);
  assert.equal(modelAvailable(models, { provider: "", model: "gpt-6" }), false);
  assert.equal(modelAvailable(null, { provider: "openai", model: "gpt-6" }), false);
});

test("模型选项带 brand/icon：选择器能画家族图标，不把 family 当渠道", () => {
  const choice = modelOption({
    provider: "xai",
    provider_name: "xAI",
    alias: "xAI 主渠道",
    upstream_id: "grok-4.7",
    name: "Grok 4.7",
    display_name: null,
    thinking_levels: ["low", "high"],
    owned_by: "system",
    brand: "xAI",
    icon: "xai",
    matched_rules: ["xai"],
  });
  // value 仍是 provider id + upstream_id —— 别名绝不参与键。
  assert.equal(choice.value, modelKey("xai", "grok-4.7"));
  assert.equal(choice.brand, "xAI");
  assert.equal(choice.owner, "xAI");
  assert.equal(choice.icon, "xai");
  assert.equal(choice.provider_name, "xAI");
  assert.equal(choice.alias, "xAI 主渠道");
  // 组头优先别名，搜索也能按别名命中。
  const groups = groupModelChoices([{ provider: "xai", items: [choice] }], "channel");
  assert.equal(groups[0].label, "xAI 主渠道");
  assert.equal(filterModelGroups(groups, "主渠道").length, 1);
});

test("providerDisplayName：别名优先，空则沿用 name → id", () => {
  assert.equal(providerDisplayName({ id: "opencode-go-2", name: null, alias: "OpenCode GO" }), "OpenCode GO");
  assert.equal(providerDisplayName({ id: "opencode-go-2", name: null, alias: "  " }), "opencode-go-2");
  assert.equal(providerDisplayName({ id: "opencode-go-2", name: "旧显示名", alias: "" }), "旧显示名");
});

test("modelLabel 三级回退：用户覆盖 → 上游名 → 上游 id", () => {
  assert.equal(modelLabel({ display_name: "我的名字", name: "上游名", upstream_id: "id" }), "我的名字");
  assert.equal(modelLabel({ display_name: null, name: "上游名", upstream_id: "id" }), "上游名");
  assert.equal(modelLabel({ name: "", upstream_id: "id" }), "id");
});

test("模型图标：前端选项与后端封闭集合一致", () => {
  const go = readBackend("internal/config/model_rules.go");
  const match = go.match(/ModelIconIDs = \[\]string\{([^}]*)\}/);
  assert.ok(match, "找不到后端 ModelIconIDs");
  const ids = [...match[1].matchAll(/"([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(MODEL_ICON_OPTIONS.map((option) => option.value), ids,
    "前端图标选项与后端允许列表不一致");
  // 图标必须本地托管（models.dev 下载到 public/），不能运行时打外链。
  const iconComponent = readSource("components/ModelIcon.vue");
  assert.ok(!/https?:\/\/models\.dev/.test(iconComponent), "模型图标不该走外链");
  for (const option of MODEL_ICON_OPTIONS) {
    assert.ok(existsSync(join(SOURCE_ROOT, "..", "public", "model-icons", `${option.value}.svg`)),
      `缺少本地图标 ${option.value}.svg`);
    assert.match(iconComponent, new RegExp(`\\.mi-${option.value}\\b`),
      `ModelIcon.vue 缺少 .mi-${option.value} 的遮罩样式（图标会静默不显示）`);
  }
});

// 模型规则：结构化编辑器（不是让用户裸改 JSON）。规则有顺序，必须能移动。
test("模型规则编辑器：结构化控件 + 顺序调整，不是 JSON textarea", () => {
  const editor = readSource("components/ModelRulesEditor.vue");
  assert.ok(!/<textarea/i.test(editor), "模型规则编辑器不该是裸 JSON textarea");
  assert.match(editor, /新增规则/, "缺少新增规则入口");
  assert.match(editor, /moveRule/, "缺少规则顺序调整");
  assert.match(editor, /VSwitch/, "缺少 is_final / thinking 开关");
  assert.match(editor, /HelpTip/, "属性旁缺少问号注释");
  assert.match(editor, /MODEL_ICON_OPTIONS/, "图标该是固定选项，不是自由输入");
  const settings = readSource("components/SettingsModal.vue");
  assert.match(settings, /<VTab value="global">全局模型规则<\/VTab>/, "全局规则该和渠道列表同级");
  const provider = readSource("components/ProviderEditor.vue");
  assert.match(provider, /<ModelRulesEditor scope="provider"/, "渠道详情该有自己的覆盖规则编辑器");
});

test("模型面板：按渠道分组、搜索命中显示名 / 渠道名 / 上游 id", () => {
  const channelGroups = groupModelChoices(modelSample(), "channel");
  assert.deepEqual(filterModelGroups(channelGroups).map((g) => g.label), ["OpenRouter", "本地 ollama"]);

  // 按显示名搜（不分大小写）
  const gpt = filterModelGroups(channelGroups, "gpt-4o");
  assert.equal(gpt.length, 1);
  assert.deepEqual(gpt[0].items.map((i) => i.label), ["GPT-4o"]);

  // 按上游 id 搜 —— 显示名里没有 "anthropic"，这条只有上游 id 能命中
  assert.equal(filterModelGroups(channelGroups, "anthropic")[0].items[0].label, "Claude 3.7");

  // 按渠道显示名搜 ⇒ 整组都在（搜"本地 ollama"该把它的模型都捞出来）
  const local = filterModelGroups(channelGroups, "本地 ollama");
  assert.equal(local.length, 1);
  assert.equal(local[0].items.length, 1);

  // 搜不到：空数组（界面上是"没有匹配的模型"），**不是**保留一堆空组头
  assert.deepEqual(filterModelGroups(channelGroups, "没有这个模型"), []);
});

test("模型面板：渠道组可见、可搜索，同名模型仍能区分实际渠道", () => {
  const folder = { id: "folder", name: "Folder" };
  const sharedModel = {
    upstream_id: "gpt-4o", name: "GPT-4o", display_name: null,
    thinking_levels: [], replay_reasoning: false, brand: "OpenAI",
  };
  const groups = groupModelsByProvider([
    { ...sharedModel, provider: "east", provider_name: "共同渠道", alias: "共同别名", group: folder },
    { ...sharedModel, provider: "folder", provider_name: "Folder" },
    { ...sharedModel, provider: "west", provider_name: "共同渠道", alias: "共同别名", group: folder },
  ]).map(({ provider, items }) => ({ provider, items: items.map(modelOption) }));
  assert.deepEqual(groups.map((group) => group.provider), ["east", "folder", "west"]);

  const channels = groupModelChoices(groups, "channel");
  assert.deepEqual(channels.map((group) => [group.label, group.items.length]), [["Folder", 2], ["Folder", 1]]);
  assert.notEqual(channels[0].id, channels[1].id);

  const [folderMatches] = filterModelGroups(channels, "fOlDeR");
  const values = [modelKey("east", "gpt-4o"), modelKey("west", "gpt-4o")];
  const rowIdentities = ["共同别名 (east)", "共同别名 (west)"];
  assert.deepEqual(folderMatches.items.map((item) => item.value), values);
  assert.deepEqual(folderMatches.items.map((item) => item.channelLabel), rowIdentities);
  assert.deepEqual(filterModelGroups(channels, "west")[0].items.map((item) => item.value), [values[1]]);

  const owners = groupModelChoices(groups, "owner");
  assert.deepEqual(owners.map((group) => group.label), ["OpenAI"]);
  const ownerMatches = filterModelGroups(owners, "Folder")[0].items.filter((item) => item.group);
  assert.deepEqual(ownerMatches.map((item) => item.value), values);
  assert.deepEqual(ownerMatches.map((item) => item.channelLabel), rowIdentities);
});

test("模型面板：扁平序号连续（上下键要能一条条走完可见列表）", () => {
  const channelGroups = groupModelChoices(modelSample(), "channel");
  // 顺序 = 分组顺序 + 组内顺序；序号 0..n-1 连续无洞
  const all = filterModelGroups(channelGroups);
  const flats = all.flatMap((g) => g.items.map((i) => i.flat));
  assert.deepEqual(flats, [0, 1, 2]);

  // 过滤之后仍然从 0 起、连续（否则上下键会跳空）
  const one = filterModelGroups(channelGroups, "gpt");
  assert.deepEqual(one.flatMap((g) => g.items.map((i) => i.flat)), [0]);
  // 只看不是第一组的渠道时，上下键的第一项仍是 0。
  assert.deepEqual(filterModelGroups(channelGroups.slice(1)).flatMap((g) => g.items.map((i) => i.flat)), [0]);
});

test("模型面板：跨渠道按归属汇总；缺少品牌时用发现归属，未知项仍可选", () => {
  const relay = [
    modelOption({ provider: "relay", provider_name: "中转", upstream_id: "openai/gpt-4o", name: "GPT-4o", display_name: null, thinking_levels: [], owned_by: " openai " }),
    modelOption({ provider: "relay", provider_name: "中转", upstream_id: "orion-small", name: "Orion Small", display_name: null, thinking_levels: [], owned_by: "Orion Labs" }),
  ];
  const owners = groupModelChoices([{ provider: "relay", items: relay }, ...modelSample()], "owner");
  assert.deepEqual(owners.map((g) => g.label), ["Anthropic", "OpenAI", "Orion Labs", "未标注归属"]);
  const openAI = filterModelGroups([owners[1]]);
  assert.deepEqual(openAI[0].items.map((m) => [m.value, m.flat]), [
    [modelKey("openrouter", "openai/gpt-4o"), 0],
    [modelKey("relay", "openai/gpt-4o"), 1],
  ]);
  assert.deepEqual(filterModelGroups(owners, "Orion Labs")[0].items.map((m) => m.label), ["Orion Small"]);
  assert.deepEqual(owners[3].items.map((m) => m.label), ["Qwen 2.5 14B"]);
});

test("模型面板：按归属组内先按模型 id、再按渠道排序", () => {
  const choice = (provider: string, upstreamId: string) => ({
    value: modelKey(provider, upstreamId),
    label: `${provider}/${upstreamId}`,
    provider_name: provider,
    upstream_id: upstreamId,
    owner: "OpenAI",
  });
  // 输入故意乱序：z-id@a、a-id@z、a-id@m，同 owner。
  const groups = [
    { provider: "a", items: [choice("a", "z-id")] },
    { provider: "z", items: [choice("z", "a-id")] },
    { provider: "m", items: [choice("m", "a-id")] },
  ];
  const [owner] = groupModelChoices(groups, "owner");
  assert.deepEqual(owner.items.map((i) => i.value), [
    modelKey("m", "a-id"),
    modelKey("z", "a-id"),
    modelKey("a", "z-id"),
  ]);
});

test("模型面板：当前模型不在列表里 ⇒ 单独一组排最前（别让它看着像没选）", () => {
  const channelGroups = groupModelChoices(modelSample(), "channel");
  const orphan = { value: modelKey("删掉的渠道", "m1"), label: "删掉的渠道/m1（不在列表）", provider_name: "删掉的渠道", upstream_id: "m1" };
  const groups = filterModelGroups(channelGroups, "", orphan);
  assert.equal(groups.length, 3);
  assert.equal(groups[0].id, ORPHAN_MODEL_GROUP);
  assert.equal(groups[0].label, "当前（不在列表）");
  assert.equal(groups[0].items[0].flat, 0, "孤儿项该拿到第一个序号");
  assert.ok(!filterModelGroups(channelGroups, "gpt", orphan).some((g) => g.id === ORPHAN_MODEL_GROUP));
});

test("模型面板：按钮上那行字（列表里有 → 显示名；没有 → 不在列表；列表还没到 → 加载中）", () => {
  const key = modelKey("openrouter", "openai/gpt-4o");
  assert.equal(curModelLabelOf(modelSample(), key), "GPT-4o");
  assert.equal(
    curModelLabelOf(modelSample(), modelKey("x", "y"), { value: modelKey("x", "y"), label: "x/y（不在列表）" }),
    "x/y（不在列表）",
  );
  // 列表还没到（异步）时不要再闪 provider/upstream_id 裸串；用中性的加载占位。
  assert.equal(curModelLabelOf([], modelKey("openrouter", "openai/gpt-4o")), "加载模型…");
  assert.equal(curModelLabelOf([], ""), "选择模型");
});

test("窄屏模型名超长则省略，不拆成两行", () => {
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const picker = readSource("components/ModelPicker.vue");
  assert.match(css, /\.model-btn-label \{[^}]*white-space:\s*nowrap/, "模型名没有保持单行");
  assert.ok(!/\.model-btn-label[^}]*white-space:\s*normal/.test(css), "窄屏又允许模型名换行（顶栏会被撑高）");
  assert.match(picker, /:title="triggerTitle"/, "模型名被省略时按钮没有完整名字的提示");
});

// —— 渠道编辑器里的 vendor / protocol 用中文名（2026-10-28 用户：「vendor 和 protocol……
//    应该用中文化的名字吧」）——
// 这里钉的是"名字只有一个来源"：协议的中文名与"这家能给哪些协议"全在后端
// （`providers.protocolNames` / `ProtocolOptionsFor`），界面只显示。
test("渠道编辑器：协议下拉来自后端，界面不自己列协议表", () => {
  const editor = readSource("components/ProviderEditor.vue");
  // 判"界面里有没有这个协议"之前要**先剥注释**：注释里提一句"这些都是占位、别列出来"是对的，
  // 留在注释里提醒后人恰恰是好事 —— 只有出现在**选项里**才是错。（行内 // 不整体剥：URL 里也有 //。）
  const code = editor
    .replace(/<!--[\s\S]*?-->/g, "")
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/^\s*\/\/.*$/gm, "");

  // ① 不再有前端自己的协议清单
  assert.ok(!/const PROTOCOLS\s*=/.test(code), "编辑器里还留着一张自己的协议表（该从后端的 protocol_options 来）");
  // ③ 选项确实来自后端给的那一份
  assert.match(code, /curPreset\.value\?\.protocol_options/, "协议选项没接后端的 protocol_options");
  assert.match(code, /protocolChoices\.value\.map\(\(option\) => \(\{ label: option\.label, value: option\.protocol \}\)\)/, "下拉没渲染 protocolChoices");
  // ④ 接口说明通过字段旁的问号提供。
  assert.match(code, /<HelpTip[^>]*:text="protocolHint"/, "选中的协议缺少帮助提示");
  // ⑤ 显示只用中文名；内部 id 附在显示名里（VSelect 没有 option 的 title）
  assert.match(code, /label: p\.name \+ \(p\.vendor \?/, "服务商没显示中文名 / 内部 id");
  assert.match(code, /label: option\.label, value: option\.protocol/, "接口类型没显示中文名");
});

test("渠道列表和编辑器显示服务商名称", () => {
  const directory = readSource("components/ProviderDirectoryRow.vue");
  const editor = readSource("components/ProviderEditor.vue");
  assert.match(directory, /\.vendor_name/, "列表没显示服务商的中文名");
  assert.match(editor, /label: option\.label, value: option\.protocol/, "编辑器里的接口类型没显示中文名");
  // id 不能丢：手改 providers.json 的人得能对上号
  assert.match(editor, /label: p\.name \+ \(p\.vendor \?/, "vendor 的内部 id 没跟着显示名");
});

// 新建渠道时"换 vendor 要不要跟着换 id"（2026-10-28）。
// 这段判错不会报错 —— 只会**静默地把人填好的名字换掉**，所以单独测。
test("新建渠道：换 vendor 跟着换 id，但手填过的 id 不许动", () => {
  // 一路点下来（id 还是自动填的）⇒ 跟着换
  assert.equal(providerIdForNextVendor("openai", "openai", "deepseek"), "deepseek");
  // 空着 ⇒ 也当自动值（新建第一屏）
  assert.equal(providerIdForNextVendor("", "", "deepseek"), "deepseek");
  // 手填过 ⇒ 一个字符都不碰（这是"别抢方向盘"那条）
  assert.equal(providerIdForNextVendor("我的渠道", "openai", "deepseek"), "我的渠道");
  assert.equal(providerIdForNextVendor("我的渠道", "", "deepseek"), "我的渠道");
  // 手填过之后又手动清空 ⇒ 回到"自动"那一侧
  assert.equal(providerIdForNextVendor("", "openai", "deepseek"), "deepseek");
  // 首尾空白不算内容（不然"填了个空格"就永远不再自动了）
  assert.equal(providerIdForNextVendor("  ", "", "dummy"), "dummy");
  // 没 vendor（理论上的空选）⇒ 清掉自动值，别留一个假 id
  assert.equal(providerIdForNextVendor("openai", "openai", ""), "");
});

// 新建渠道的三处流程改进（2026-10-28）：vendor 分组、先问 vendor 再问 id、端点给"真会打到哪儿"。
test("渠道编辑器：vendor 分组 / 先 vendor 后 id / 端点给出实际地址", () => {
  const editor = readSource("components/ProviderEditor.vue");
  const code = editor.replace(/<!--[\s\S]*?-->/g, "");

  // ① vendor 按后端给的 primary 分组，而不是平铺 11 个
  assert.match(code, /primaryPresets/, "vendor 没按 primary 分组");
  assert.match(code, /vendorOptions = computed\(\(\) => \[\.\.\.primaryPresets\.value, \.\.\.otherPresets\.value\]/, "vendor 没按 primary/other 合并成 VSelect 选项");
  // ② 顺序：服务商在 id 前面（id 是改服务商时会跟着变的格，先填等于白填）
  const vendorAt = code.indexOf(">服务商</label>");
  const idAt = code.indexOf(">渠道标识</label>");
  assert.ok(vendorAt > 0 && idAt > 0, "找不到服务商 / id 那两格");
  assert.ok(vendorAt < idAt, "该先问服务商、再问 id（id 会跟着服务商变）");
  // ③ 端点那一格要说出"真会打到哪儿"（留空 = 用预设，光靠 placeholder 说不清）
  assert.match(code, /effectiveBase/, "端点没有算出实际地址");
  assert.match(code, /实际请求地址/, "端点没把那句人话显示出来");
  // 保留连通性测试；不恢复单独的刷模型和刷路由按钮。
  assert.match(code, />测试连通性</, "没有「测试连通性」");
  assert.ok(!/>刷新模型</.test(code) && !/>刷路由</.test(code), "旧的刷新/刷路由按钮又回来了");
});

// 模型筛选器：多条规则用半角逗号分隔、命中任意一条就导入（2026-10-28 用户定：
// 「deepseek,mimo 会吧 deepseek-v4-flash 和 mimo-v2.6-flash 都允许，因为它们分别满足了一个规则」）。
//
// 这条只钉**界面把话说清楚了**：真逻辑在后端 registry.SplitModelFilter / FilterModels
// （那边有成组的单测）。但界面不说清"逗号"与"任意一条"，用户填了 `deepseek,mimo` 会以为
// 那是**一个**子串 ⇒ 一个模型都筛不出来，而界面还显示"已筛选" —— 静默的错。
// 渠道详情里的模型清单（2026-11-02 用户定）：能看见这个渠道导入了什么，但**不能编辑**。
test("渠道详情：只读列出这个渠道导入的模型", () => {
  const editor = readSource("components/ProviderEditor.vue");
  assert.match(editor, /const models = ref(?:<[^>]+>)?\(\[\]\)/, "编辑器没有模型列表状态");
  assert.match(editor, /models\.value = p\.models \?\? \[\]/, "打开详情时没带出已有模型");
  assert.match(editor, /models\.value = view\?\.models \?\? \[\]/, "保存并刷新后没更新模型列表");
  for (const label of ["模型", "上下文"]) {
    assert.match(editor, new RegExp(`<th>${label}</th>`), `模型清单缺「${label}」列`);
  }
  assert.match(editor, /class="model-upstream"[^>]*>\{\{ m\.upstream_id \}\}/, "模型清单没显示上游 ID");
  assert.match(editor, /v-for="m in models"/, "模型清单没有遍历 models");
  assert.ok(/<h3>模型（\{\{ modelCount \}\}）<\/h3>/.test(editor), "详情里没有模型数量标题");
  assert.ok(!/v-for="m in models"[\s\S]{0,400}@click/.test(editor), "模型清单不该能点开编辑");
  assert.ok(!/v-for="m in models"[\s\S]{0,400}<button/.test(editor), "模型清单不该有操作按钮");
});

test("渠道编辑器：模型筛选说清逗号与「包含任意一个」", () => {
  const editor = readSource("components/ProviderEditor.vue");
  // **HTML 注释与 JS 注释都要剥**：设计意图写在注释里是对的（"命中任意一条就算中"），
  // 但这条测试问的是**界面上**有没有那么说。不剥 JS 注释的话，注释一句话就能让它假通过。
  const code = editor
    .replace(/<!--[\s\S]*?-->/g, "")
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/^\s*\/\/.*$/gm, "");

  // 措辞不能再是"含此子串"（单条）—— 那正是要改掉的旧口径
  assert.ok(!/只导入 id 含此子串的模型/.test(code), "筛选器的标签还是单条子串口径");
  // 必须提到：半角逗号分隔 + 任意一个 + 一个含逗号的例子
  assert.match(code, /半角逗号/, "没说是半角逗号分隔");
  assert.match(code, /任意一个/, "没说清是“包含任意一个就导入”");
  assert.match(code, /deepseek,mimo/, "没给出那个具体的例子");
});

// 当前值不在列表里时**不许静默丢掉**：那可能是一个被删掉的渠道、一份手改过的
// providers.json，或 dummy 这种永远发现不到模型的渠道（它不联网）。
// 悄悄丢掉 = 一打开设置再一保存，人就发现自己的默认值被换成了别的。
test("设置默认值：当前值不在列表里也要留住，并说明白", () => {
  const opts = providerChoices([{ id: "a", vendor_name: "甲" }, { id: "b" }], "已删的渠道");
  const tail = opts[opts.length - 1];
  assert.equal(tail.value, "已删的渠道", "当前值被丢掉了");
  assert.ok(tail.missing, "没标出来它不在列表里");
  assert.equal(providerChoices([{ id: "a" }], "a").length, 1, "在列表里就不该重复补一条");

  // 别名优先显示，但选项值仍是 id（默认值保存 / 发消息都用它）。
  const aliased = providerChoices([{ id: "opencode-go-2", alias: "OpenCode GO", vendor_name: "OpenCode Go" }]);
  assert.equal(aliased[0].label, "OpenCode GO");
  assert.equal(aliased[0].value, "opencode-go-2");
  // 空别名完全回落到旧行为（vendor_name（id））。
  assert.equal(providerChoices([{ id: "b", alias: "", vendor_name: "乙" }])[0].label, "乙（b）");

  // 模型那格的值是**裸 upstream_id**（不是 provider/model）：config.json 里存的就是裸 id，
  // 两处用两把尺会静默错位。
  const groups = [{ provider: "a", items: [{ upstream_id: "m1", label: "M1" }] }];
  assert.deepEqual(modelChoicesFor(groups, "a").map((c) => c.value), ["m1"]);
  assert.equal(modelChoicesFor(groups, "别的渠道").length, 0, "别的渠道的模型不该出现");
  const withCur = modelChoicesFor(groups, "a", "m-old");
  assert.equal(withCur[withCur.length - 1].value, "m-old");
  assert.ok(withCur[withCur.length - 1].missing);
});

// 2026-10-29 第二轮（用户：「要不我们把右侧栏那个上下文给挪过来？」）：
test("渠道最大并发：编辑器可设，0 = 不限，高级压缩会与它取 min", () => {
  const editor = readSource("components/ProviderEditor.vue");
  const api = readSource("api/client.ts");
  assert.match(editor, /maxConcurrency/, "渠道编辑器没有最大并发状态");
  assert.match(editor, /max_concurrency/, "保存体里没有 max_concurrency");
  assert.match(editor, /<VTextField[^>]*v-model="maxConcurrency"[^>]*type="number"/, "没有最大并发输入项");
  assert.match(editor, /<HelpTip[^>]*0 表示不限/, "最大并发未说明 0 的含义");
  assert.match(api, /providerPresets/, "API 客户端丢了预设入口");
});

// 模型规则编辑器对接只读目录、用户规则和启停状态。
test("模型规则：内置只读规则 + 用户规则，支持 match_protocol 与工具追加", () => {
  const editor = readSource("components/ModelRulesEditor.vue");
  const types = readSource("api/models.ts");
  const client = readSource("api/client.ts");
  assert.match(editor, /match_protocol/, "规则编辑器没有协议条件");
  assert.match(editor, /result\.protocol_options/, "规则编辑器应读取后端的协议选项");
  assert.match(editor, /server_tools/, "规则编辑器没有服务端工具");
  assert.match(editor, /local_tools/, "规则编辑器没有本地工具");
  assert.match(editor, /serverToolOptions/, "没有 native tool 选项");
  assert.match(editor, /x_search/, "native tool 选项里没有 x_search");
  assert.match(types, /match_protocol\?/, "API 类型没有 match_protocol");
  assert.match(types, /server_tools\?/, "API 类型没有 server_tools");
  assert.match(types, /local_tools\?/, "API 类型没有 local_tools");
  assert.match(types, /export interface ModelRuleGroup\s*\{\s*kind: "group";\s*id: string;\s*name: string;\s*rules: ModelDefineRule\[\];/s, "API 类型没有规定分组 JSON 形状");
  assert.match(types, /kind\?: never;/, "普通规则必须通过 kind?: never 与分组区分");
  assert.match(types, /match_all\?: boolean;/, "API 类型没有 match_all");
  assert.match(types, /replay_reasoning_with_tools\?: boolean;/, "API 类型没有工具数量思考策略字段");
  assert.match(types, /export interface ModelView \{[\s\S]*?replay_reasoning: boolean;/, "ModelView 缺少后端回传思考字段");
  assert.match(types, /export interface ModelListItem \{[\s\S]*?replay_reasoning: boolean;/, "ModelListItem 缺少后端回传思考字段");
  assert.match(editor, /function canMoveRule/, "规则移动没有统一边界判定");
  assert.match(editor, /canMoveRule\(entry\.location, 1\)/, "下移按钮未按实际边界禁用");
  assert.match(editor, /location\.groupId === null[\s\S]*?rules\.value\[target\] = current/, "顶层规则应能与相邻分组调整顶层次序");
  assert.match(editor, /所属分组/, "规则编辑器不能调整所属分组");
  assert.match(editor, /新增分组/, "规则编辑器不能新建分组");
  assert.match(editor, /移动分组|moveGroup/, "规则编辑器不能调整分组顺序");
  assert.match(editor, /按启用工具数量自动判断/, "规则编辑器没有按工具数回传思考选项");
  assert.match(editor, /replay_reasoning_with_tools !== undefined/, "编辑器必须区分工具回传策略的 false 与未设置");
  assert.match(editor, /tools-never/, "编辑器不能无损表达有工具时不回传");
  assert.ok(!/window\.prompt/.test(editor), "新增分组不能使用阻塞式浏览器 prompt");
  assert.match(editor, /groupName|分组名称/, "新增分组必须使用组件内输入交互");
  const settings = readSource("components/SettingsModal.vue");
  const chatConfig = readSource("api/config.ts").match(/export interface ChatConfig \{[\s\S]*?\n\}/)?.[0];
  assert.ok(chatConfig, "API 配置没有 ChatConfig");
  assert.doesNotMatch(chatConfig, /replay_reasoning/, "旧 ChatConfig 仍包含 replay_reasoning");
  assert.ok(!/chat\.replay_reasoning|body\.replay_reasoning|setting-replay-reasoning/.test(settings), "SettingsModal 仍序列化全局回传思考开关");
  assert.match(settings, /历史思考/, "设置中应保留历史思考说明");
  assert.match(types, /model_define_rules\?: ModelRule\[\]/, "渠道级规则类型未采用相同的分组规则类型");
  assert.equal([...types.matchAll(/model_define_rules\?: ModelRule\[\]/g)].length, 3, "渠道视图/创建/更新请求都应使用可含分组的 ModelRule");
  assert.match(editor, /系统内建全局规则/, "编辑器没有系统内建规则区");
  assert.match(editor, /用户规则/, "编辑器没有用户规则区");
  assert.match(editor, /builtin_model_rules/, "编辑器没有读内置规则");
  assert.match(editor, /disabled_builtin_model_rules/, "编辑器没有保存内置停用列表");
  assert.match(editor, /setBuiltinEnabled/, "编辑器没有内置规则启停动作");
  assert.match(types, /BuiltinModelRule/, "API 类型没有内置规则视图");
  assert.match(types, /ModelRulesView/, "API 类型没有规则视图");
  assert.match(client, /modelRules: \(\) => call<ModelRulesView>/, "客户端没读规则视图");
});

// 渠道标识可改（2026-11-05 用户定：「渠道标识为啥不能修改了？要修改啊！」）。
//
// 钉四件事，缺一件就"看着能改、其实改不动/改一半"：
// ① 编辑态那一格**不再 disabled**；② 保存时把新标识以 `new_id` 发出去；
// ③ 回执带上 id —— 父组件要拿它换对象（否则改名后再保存会打到已不存在的旧 id）；
// ④ 父组件真的会把 editProvider 换成新对象，并通知顶栏重拉模型分组。
test("渠道标识可改：编辑态输入框可用、保存发 new_id、成功后父组件换对象", () => {
  const editor = readSource("components/ProviderEditor.vue");
  const settings = readSource("components/SettingsModal.vue");

  const idField = editor.match(/<VTextField[^>]*v-model="pid"[^>]*>/);
  assert.ok(idField, "找不到渠道标识那一格");
  assert.ok(!/disabled/.test(idField[0]), "编辑态仍然禁用了渠道标识（用户明确要能改）");
  assert.match(editor, /body\.new_id = nextID/, "保存时没有把新标识发出去");
  assert.match(editor, /emit\("saved", savedID\)/, "保存回执没带 id");
  assert.match(editor, /改名会一起改掉已绑定这条渠道的会话/, "编辑态没有说清改名的后果");

  assert.match(settings, /@saved="onProviderSaved"/, "父组件没接带 id 的保存回执");
  assert.match(settings, /function onProviderSaved\(id[^)]*\)/, "没有 onProviderSaved");
  assert.match(settings, /emit\("models-changed"\)/, "改名后没通知顶栏重拉模型分组");
});

// 渠道别名（2026-11-09）：显示别名与渠道标识是**两件事** ——
// 别名只走 alias 字段（空 = 清），id 只走 new_id；别让改别名把会话 / 模型引用一起搬走。
test("渠道别名：编辑框可填、保存发 alias，不碰 new_id", () => {
  const editor = readSource("components/ProviderEditor.vue");
  assert.match(editor, /<VTextField[^>]*v-model="alias"/, "找不到别名那一格");
  assert.match(editor, /alias\.value = p\.alias \?\? ""/, "编辑态没带入已保存的别名");
  assert.match(editor, /body\.alias = alias\.value\.trim\(\)/, "保存时没有把别名发出去");
  assert.ok(!/body\.new_id = alias/.test(editor), "别名被当成渠道标识发了");
  const directory = readSource("components/ProviderDirectoryRow.vue");
  assert.match(directory, /providerDisplayName\(props\.provider\)/, "渠道列表没显示别名");
});
