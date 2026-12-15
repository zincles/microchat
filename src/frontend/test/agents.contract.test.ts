import { strict as assert } from "node:assert";
import { test } from "node:test";
import { assemblePrompt, abilityPrompt, missingSegments } from "../src/utils/prompt.ts";
import { buildCartridge, cartridgeAgent } from "../src/utils/cartridge.ts";
import { ABILITY_IDS, ABILITY_LABELS, ABILITY_TEMPLATE_SEGMENTS, buildAbilitiesPatch } from "../src/utils/format.ts";
import { readSource, readBackend } from "./helpers/contractSource.ts";

test("系统提示词拼装：base + 追加段（顺序、空行、缺段跳过）—— 与后端同规则", () => {
  const lib = [
    { id: "katex", text: "数学用 $…$ 写。" },
    { id: "empty", text: "  " },
    { id: "mcp", text: "需要联网时调用搜索工具。" },
  ];
  assert.equal(
    assemblePrompt("你是助手。", ["katex", "empty", "mcp"], lib),
    "你是助手。\n\n数学用 $…$ 写。\n\n需要联网时调用搜索工具。",
  );
  assert.equal(assemblePrompt("", ["mcp"], lib), "需要联网时调用搜索工具。");
  assert.equal(assemblePrompt("base", ["nope"], lib), "base");
  assert.equal(assemblePrompt("  ", [], lib), "");
  assert.deepEqual(missingSegments(["a", "katex"], lib), ["a"]);
});

test("智能体文件 v5：携带备用开场白、默认模型、最新用户消息段及所有引用段；导入兼容旧版本", () => {
  const lib = [
    { id: "katex", text: "数学用 $…$ 写。" },
    { id: "mcp", text: "需要联网时调用搜索。" },
    { id: "合理的RolePlay", text: "内置的", builtin: true },
  ];
  const agent = {
    id: "rp-agent-simple", name: "RP Agent", description: "负责主持与旁白", system_prompt: "你是主持人。",
    segments: ["katex", "合理的RolePlay", "mcp"], latest_prompt_segments: ["katex"], first_message: "开场", alternate_greetings: ["备用一", "备用二"],
    default_model: { provider: "openai", model: "gpt-6" },
    // 能力也引用段（2026-10-28）：`mcp` 与 agent 自己那份重叠；`katex` 也被最新用户消息复用。
    abilities: { title: { enabled: false }, compact: { segments: ["mcp", "katex"] } }, prepend_state: true,
  };
  const card = buildCartridge(agent, lib);
  assert.equal(card.version, 5);
  assert.equal(card.agent.description, "负责主持与旁白");
  assert.deepEqual(card.agent.default_model, { provider: "openai", model: "gpt-6" });
  assert.equal(card.agent.system_prompt, "你是主持人。"); // base 原文，**不拼平**
  assert.deepEqual(card.agent.segments, ["katex", "合理的RolePlay", "mcp"]); // 引用照旧
  assert.deepEqual(card.agent.latest_prompt_segments, ["katex"]);
  assert.deepEqual(card.agent.alternate_greetings, ["备用一", "备用二"]);
  assert.deepEqual(card.segments, [ // 只带引用到的**用户段**；内置不带
    { id: "katex", text: "数学用 $…$ 写。" },
    { id: "mcp", text: "需要联网时调用搜索。" },
  ]);
  assert.ok(!Object.hasOwn(card.agent, "id")); // 导入方现铸
  // ⚠ `display_mode` 2026-10-27 已删（显示只有一种形态）⇒ 卡带里不该再有这一格。
  assert.ok(!Object.hasOwn(card.agent, "display_mode"));
  // 能力原样带（含 2026-10-28 的 `segments`）—— 卡带不解释能力，只搬运
  assert.deepEqual(card.agent.abilities, { title: { enabled: false }, compact: { segments: ["mcp", "katex"] } });
  // 导入侧：形状不对 ⇒ 说清；对了 ⇒ {agent, segments} 归一化
  assert.throws(() => cartridgeAgent({}), /不是 agent 卡带/);
  assert.throws(() => cartridgeAgent({ agent: { name: "  " } }), /没有名字/);
  assert.throws(() => cartridgeAgent({ agent: { name: "x" }, segments: [{ id: "  " }] }), /空 id/);
  const back = cartridgeAgent(card);
  assert.equal(back.agent.name, "RP Agent");
  assert.equal(back.agent.description, "负责主持与旁白");
  assert.deepEqual(back.agent.default_model, { provider: "openai", model: "gpt-6" });
  assert.deepEqual(back.agent.segments, ["katex", "合理的RolePlay", "mcp"]);
  assert.deepEqual(back.agent.latest_prompt_segments, ["katex"]);
  assert.deepEqual(back.agent.alternate_greetings, ["备用一", "备用二"]);
  assert.equal(back.segments.length, 2);
  assert.equal(back.agent.prepend_state, true);
  // 老卡带（还带着 display_mode）照样能导：那个键没人看，归一化后自然不在结果里。
  const legacy = cartridgeAgent({ agent: { name: "x", display_mode: "roleplay" } });
  assert.ok(!Object.hasOwn(legacy.agent, "display_mode"));
  assert.equal(legacy.agent.name, "x");
  // v1 老卡带（提示词已拼平、无 segments 数组）照样能导
  const v1 = cartridgeAgent({ version: 1, agent: { name: "老卡", system_prompt: "拼平过的" } });
  assert.deepEqual(v1.segments, []);
  assert.equal(v1.agent.system_prompt, "拼平过的");
});

test("标题模型三档：Agent 里可切全局 / 当前 / Agent，全局默认当前模型", () => {
  const editor = readSource("components/AgentEditor.vue");
  const settings = readSource("components/SettingsModal.vue");
  const config = readBackend("internal/config/config.go");
  for (const label of ["跟随全局设置", "使用当前模型", "跟随 Agent 设置"]) {
    assert.ok(editor.includes(label), `Agent 编辑器缺 ${label}`);
  }
  assert.match(editor, /rows\[id\]\.modelSource === 'agent'/, "Agent 模型下拉没跟着来源出现");
  assert.match(settings, /titleSelectOptions = computed\(\(\) => \[\{ label: "使用当前模型", value: "" \}/, "全局标题模型缺「使用当前模型」");
  assert.match(config, /TitleProvider\s+string `json:"title_provider,omitempty"`/);
  assert.match(config, /ModelSource\s+string `json:"model_source,omitempty"`/);
});

// 提示词段编辑：system、最新 user message 与能力级共用一个 SegmentList。
test("提示词片段在三种 Agent 装配位置复用同一个组件", () => {
  const editor = readSource("components/AgentEditor.vue");
  const list = readSource("components/SegmentList.vue");
  assert.equal(editor.match(/<SegmentList/g)?.length, 3,
    "system、最新用户消息与 ability 应共用 SegmentList");
  assert.match(editor, /v-model:ids="segs"/, "system prompt 没绑定自己的段清单");
  assert.match(editor, /v-model:ids="latestPromptSegs"/, "最新用户消息没绑定独立段清单");
  assert.match(editor, /latest_prompt_segments:/, "保存时没有提交最新用户消息的段引用");
  assert.match(editor, /v-model:ids="rows\[id\]\.segments"/, "ability 没绑定自己的段清单");
  assert.match(editor, /@edit-segment="emit\('edit-segment', \$event\)"/, "片段编辑动作没有向父级发出");
  assert.match(list, /function add\(/, "没有「从段库挑一个加进来」");
  assert.match(list, /function move\(/, "没有上下移（顺序就是语义）");
  assert.match(list, /function drop\(/, "没有移除");
  assert.match(list, /引用了不存在的片段/, "缺段的汇总警告没了");
  assert.match(list, /拼好的提示词预览（\{\{ assembled\.length \}\} 字）/, "拼装预览没了");
  assert.match(editor, /segments: \[\.\.\.\(one\.segments \?\? \[\]\)\]/, "fillRows 没把能力的段读回来");
  assert.match(editor, /segments: \[\.\.\.\(r\.segments \?\? \[\]\)\]/, "toPatch 没把段发出去");
  assert.match(editor, /abilityPrompt\(r\.prompt, r\.segments/, "预览没走能力的完整拼装");
  assert.match(editor, /ABILITY_TEMPLATE_SEGMENTS\[id\]/, "预览不知道能力模板住在哪些内置段");
});

// 能力的模板 2026-10-28 起都住在段库（用户：「把默认压缩载荷挑出来，制作成单独的内置 segment」
// + 起标题那条同一个道理；后来又加了「适用于 RP Agent 的压缩用提示词」）。
// 前端要 preview 它，就得知道那几条内置段的 id —— 而**真正的模板仍由后端拼**。
// 这些 id 在两处各写一遍（Go 常量 / JS 常量），写错**不会报错**，只会让预览少一段。
//
// 两条都要钉住：① 数组第一条 = 后端那个 `*TemplateSegmentID`（默认）；
// ② 每一条候选都**真的在内置段清单里** —— 列表里挂着一条库里没有的 id，
// 挑它的时候后端会静默跳过（`JoinPrompt` 只是跳过 + 打日志），界面照挑不误。
test("能力的模板段 id：前端常量与后端 const / 内置段清单都对得上", () => {
  const go = readBackend("internal/config/builtin_segments.go");
  const constValue = (name: string) => {
    const found = go.match(new RegExp(`${name}\\s*=\\s*"([^"]+)"`));
    assert.ok(found, `src/backend/internal/config/builtin_segments.go 里找不到 ${name}`);
    return found[1];
  };
  // ① 第一条是默认
  const defaults = [
    ["compact", "CompactTemplateSegmentID"],
    ["title", "TitleTemplateSegmentID"],
  ];
  for (const [ability, constName] of defaults) {
    assert.equal(ABILITY_TEMPLATE_SEGMENTS[ability][0], constValue(constName),
      `前后端的 ${ability} 默认模板段 id 对不上`);
  }
  // ② 每条候选都在内置段清单里（清单里那一行写的是 Go 常量名或字面量 id）
  const listed = [...go.matchAll(/\{ID: ([^,]+), File: "segments\/[^"]+\.md"\}/g)].map((m) => m[1].trim());
  assert.ok(listed.length >= 7, `内置段清单只解析出 ${listed.length} 条`);
  const listedIDs = listed.map((name) => (go.match(new RegExp(`${name}\\s*=\\s*"([^"]+)"`))?.[1] ?? name.replace(/^"|"$/g, "")));
  for (const [ability, ids] of Object.entries(ABILITY_TEMPLATE_SEGMENTS)) {
    for (const id of ids) {
      assert.ok(listedIDs.includes(id), `${ability} 的模板段「${id}」不在内置段清单里 —— 挑它等于什么都没挑`);
    }
  }
  // 退役的 judge 不该在这张表里：它连流程都没有，登记进来等于预览里凭空多一段。
  assert.equal(ABILITY_TEMPLATE_SEGMENTS.judge, undefined, "judge 已退役，不该登记模板段");
});

// 能力 id 也是"两处各写一遍"的那种：前端 `ABILITY_IDS` 决定编辑器画出几块，
// 后端 `abilities.definitions` 决定校验认几个 —— 少同步一处**不会报错**，
// 只是界面多出一块点了没反应的开关（`judge` 那块正是这么来的）。
test("能力 id：前端 ABILITY_IDS 与后端 abilities.definitions 一致", () => {
  const go = readBackend("internal/abilities/abilities.go");
  const block = go.match(/var definitions = \[\]Definition\{([\s\S]*?)\n\}/);
  assert.ok(block, "src/backend/internal/abilities/abilities.go 里找不到 definitions 表");
  // definitions 里写的是 Go 常量名（Title / Compact）⇒ 转成 id 再比
  const goIDs = [...block[1].matchAll(/\{ID: (\w+),/g)].map((m) => m[1].toLowerCase());
  assert.deepEqual(ABILITY_IDS, goIDs, "前端 ABILITY_IDS 与后端 definitions 对不上");

  // 退役的**不在** definitions 里 —— 否则老配置会读不进来
  assert.ok(!goIDs.includes("judge"), "judge 已退役（2026-10-28 用户：「暂时砍掉 agent 的 judge 功能」），别加回 definitions");
});

test("能力提示词拼装：覆盖打头 / 空则垫默认模板段 / 挑了它就替换", () => {
  const comp = ["压缩提示词", "RP压缩提示词"];
  const segs = [
    { id: "压缩提示词", text: "【模板】照我说的压。", builtin: true },
    { id: "RP压缩提示词", text: "【RP模板】讲处境与停点。", builtin: true },
    { id: "风格", text: "【风格】用第二人称。" },
  ];
  // 什么都没填 ⇒ 就是默认模板段正文
  assert.equal(abilityPrompt("", [], segs, comp), "【模板】照我说的压。");
  // 加了普通段 ⇒ 模板在前
  assert.equal(abilityPrompt("", ["风格"], segs, comp), "【模板】照我说的压。\n\n【风格】用第二人称。");
  // 把默认模板段自己挑进来 ⇒ 按列表位置出现，**不重复**
  assert.equal(abilityPrompt("", ["风格", "压缩提示词"], segs, comp), "【风格】用第二人称。\n\n【模板】照我说的压。");
  // 挑**候选**（RP 版）⇒ 整份替换默认，不夹通用版（两份模板会互相打架）
  assert.equal(abilityPrompt("", ["RP压缩提示词"], segs, comp), "【RP模板】讲处境与停点。");
  assert.equal(abilityPrompt("", ["风格", "RP压缩提示词"], segs, comp), "【风格】用第二人称。\n\n【RP模板】讲处境与停点。");
  // 填了覆盖 ⇒ 覆盖打头，不再垫默认
  assert.equal(abilityPrompt("【我的】短一点。", ["风格"], segs, comp), "【我的】短一点。\n\n【风格】用第二人称。");
  // 没有模板段的能力（退役的 judge 那种）⇒ 行为就是普通的 base + 段
  assert.equal(abilityPrompt("base", ["风格"], segs, undefined), "base\n\n【风格】用第二人称。");
});

// 2026-11-11 用户：酒馆预设会接管整套提示词，必须把“忽略了什么”写在选项旁边。
test("Agent 酒馆预设：选中时警告说明会接管哪些提示词", () => {
  const editor = readSource("components/AgentEditor.vue");
  assert.match(editor, /<label class="field"><span>提示词方案<\/span>/, "预设选择器没有说明项");
  const warning = editor.match(/<p v-if="presetId" class="field-warning">([\s\S]*?)<\/p>/)?.[1] ?? "";
  assert.ok(warning, "选中预设后没有警告");
  assert.match(warning, /酒馆预设会接管该 Agent 的对话提示词/, "没有说明预设接管对话系统提示词");
  assert.match(warning, /系统提示词、追加片段和手工提示词方案不参与装配/, "没有说明 Agent 自有提示词不会参与");
  assert.match(warning, /会话自己的「自定义提示词」仍然优先/, "没有说明会话自定义提示词的优先级");
  assert.match(warning, /选「不使用」并保存即可恢复/, "没有说明如何恢复 Agent 提示词方案");
});

// 能力的**中文名**同样是"两处各写一遍"：前端 `ABILITY_LABELS`（页签名）与后端
// `abilities.definitions` 的 `Label`。叫法不一致不会报错，只会让人以为是两个东西。
test("能力中文名：前端 ABILITY_LABELS 与后端 definitions 的 Label 一致", () => {
  const go = readBackend("internal/abilities/abilities.go");
  const block = go.match(/var definitions = \[\]Definition\{([\s\S]*?)\n\}/);
  assert.ok(block, "找不到 definitions 表");
  const pairs = [...block[1].matchAll(/\{ID: (\w+), Label: "([^"]+)"/g)];
  const goLabels = Object.fromEntries(pairs.map((m) => [m[1].toLowerCase(), m[2]]));
  assert.deepEqual(ABILITY_LABELS, goLabels, "前端能力名与后端 Label 对不上");
});

test("能力补丁省略空值、保留模型来源和段的顺序", () => {
  assert.deepEqual(
    buildAbilitiesPatch({ title: { enabled: true, provider: "", model: "m", prompt: "" } }),
    { title: { enabled: true, model: "m" } },
  );
  assert.deepEqual(
    buildAbilitiesPatch({ title: { enabled: true, model_source: "session" } }),
    { title: { enabled: true, model_source: "session" } },
  );
  assert.deepEqual(
    buildAbilitiesPatch({ compact: { enabled: true, segments: ["b", "", "a", "b"] } }),
    { compact: { enabled: true, segments: ["b", "a", "b"] } },
  );
});
