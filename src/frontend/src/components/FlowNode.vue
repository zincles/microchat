<script setup lang="ts">
// FlowAgent 编辑器的节点外壳：输入 / 历史 / 裁剪 / 调用 LLM / 拼接 / 输出。
// LLM 节点内部是一张 **messages 列表**：每个 Prompt 条目有自己的 role 和左侧输入孔。
import { computed, inject, onUnmounted, ref, type Ref } from "vue";
import { VBtn, VNumberInput, VSelect, VTextField, VTextarea } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import FlowPortRow from "./FlowPortRow.vue";
import type { FlowCanvasData, FlowGraph, FlowNodeType, ModelListItem } from "../api/types.ts";
import { DEFAULT_JOIN_SEPARATOR, TRIM_MODES, TRIM_ROLES, flowTargetType, parseJudgeQuestions, trimCountOf, trimModeOf, type FlowDataType, type FlowPortType, type TrimMode } from "../utils/flow.ts";
import { judgeAnswerType as judgeAnswerTypeOf, nodeBadgeFor, nodeHintFor, nodeLabelFor } from "../utils/flowSpecs.ts";

const props = defineProps<{
  id: string;
  type: string;
  selected?: boolean;
  data: FlowCanvasData & { questionsDraft?: string };
}>();

interface PromptEntry {
  id: string;
  kind?: "prompt" | "history";
  role: "system" | "user" | "assistant";
  content: string;
}

const hovered = ref(false);
const runState = computed(() => String(props.data.runState ?? ""));
const runStateLabel = computed(() => ({ waiting: "等待", running: "进行", done: "完成" } as Record<string, string>)[runState.value] ?? "");
const nodeClass = computed(() => [`flow-node-${props.type}`, runState.value ? `flow-node-is-${runState.value}` : ""]);
// 删除回调由 FlowEditor 提供：它会在同一个动作里删节点 + 所有相连边。
const removeNode = inject<(id: string) => void>("flowRemoveNode", () => {});
const removePort = inject<(nodeId: string, handle: string, side: "source" | "target") => void>("flowRemovePort", () => {});
const models = inject<Ref<ModelListItem[]>>("flowModels", ref([]));
const readonly = inject<Ref<boolean>>("flowReadonly", ref(false));
const graph = inject<Ref<FlowGraph>>("flowGraph", ref<FlowGraph>({ version: 1, nodes: [], edges: [] }));
const label = computed(() => nodeLabelFor(props.type));
const badge = computed(() => nodeBadgeFor(props.type));
const hint = computed(() => nodeHintFor(props.type));
const prompts = computed<PromptEntry[]>(() => Array.isArray(props.data.prompts) ? props.data.prompts as PromptEntry[] : []);
function promptList(): PromptEntry[] {
  if (!Array.isArray(props.data.prompts)) props.data.prompts = [];
  return props.data.prompts as PromptEntry[];
}
interface FlowTestInfo {
  inputs?: string[];
  reasoning?: string;
  output?: string;
  user?: string;
}
const testInfo = computed<FlowTestInfo | null>(() => {
  const value = props.data.test;
  return value && typeof value === "object" ? value as FlowTestInfo : null;
});

const modelOptions = computed(() => {
  const options = [
    { title: "跟随默认模型", value: "" },
    ...models.value.filter((model) => !model.image_family).map((m) => ({
      title: `${m.provider} / ${m.display_name || m.upstream_id}`,
      value: `${m.provider}/${m.upstream_id}`,
    })),
  ];
  const value = modelValue.value;
  if (!value || options.some((option) => option.value === value)) return options;
  const existing = models.value.find((model) => model.provider === props.data.provider && model.upstream_id === props.data.model);
  const title = existing ? `${existing.provider} / ${existing.display_name || existing.upstream_id}（生图模型）`
    : `${value}（不在列表里）`;
  return [...options, { title, value, props: { disabled: true } }];
});
const modelValue = computed({
  get: () => props.data.provider && props.data.model ? `${props.data.provider}/${props.data.model}` : "",
  set: (value: string) => {
    const cut = value.indexOf("/");
    if (cut < 0) { props.data.provider = ""; props.data.model = ""; return; }
    props.data.provider = value.slice(0, cut);
    props.data.model = value.slice(cut + 1);
  },
});
const nodeStyle = computed(() => {
  if (props.type !== "llm") return {};
  const height = Number(props.data.height);
  return Number.isFinite(height) && height > 0 ? { height: `${height}px` } : {};
});
const resizing = ref(false);
let resizeStart = { y: 0, height: 0, zoom: 1 };
function resizeMove(event: PointerEvent): void {
  if (!resizing.value || readonly.value) return;
  // LLM 卡片宽度固定；缩放柄只改高度。
  // 鼠标位移是**屏幕像素**，height 是 **CSS 像素**；画布缩放 0.55 时直接相加会让
  // 卡片底边只走鼠标的一半，越拖偏得越远。先按缩放比换算。
  const delta = (event.clientY - resizeStart.y) / resizeStart.zoom;
  props.data.height = Math.max(120, Math.round(resizeStart.height + delta));
}
function resizeEnd(): void {
  resizing.value = false;
  window.removeEventListener("pointermove", resizeMove);
  window.removeEventListener("pointerup", resizeEnd);
  window.removeEventListener("pointercancel", resizeEnd);
}
function resizeStartHandler(event: PointerEvent): void {
  if (readonly.value) return;
  const node = (event.currentTarget as HTMLElement).closest(".flow-node") as HTMLElement | null;
  if (!node) return;
  // 以**按下那一刻的真实高度**为基准，并把基准立刻写回 data.height：
  // 否则第一帧会从旧的内容高度/旧 data.height 重算，表现成“一跳就变长”。
  const rect = node.getBoundingClientRect();
  if (rect.height <= 0) return;
  // 读 **CSS 像素** 高度，不读 getBoundingClientRect：后者被 Vue Flow 的画布缩放乘过，
  // 拿它当 height 写回会把节点瞬间缩掉一截（拖一下反而变短）。
  const cssHeight = Number.parseFloat(getComputedStyle(node).height);
  const base = Number.isFinite(cssHeight) && cssHeight > 0 ? cssHeight : rect.height;
  const zoom = Math.max(0.01, rect.height / base);
  // 让底边贴着鼠标：resizer 有自身高度，按在它中心时底边本来就在指针下面一点。
  const pointerToBottom = (event.clientY - rect.bottom) / zoom;
  resizeStart = { y: event.clientY, height: Math.max(120, Math.round(base + pointerToBottom)), zoom };
  props.data.height = resizeStart.height;
  resizing.value = true;
  window.addEventListener("pointermove", resizeMove);
  window.addEventListener("pointerup", resizeEnd);
  window.addEventListener("pointercancel", resizeEnd);
  event.preventDefault();
  event.stopPropagation();
}
onUnmounted(resizeEnd);
const maxRetry = computed<number | null>({
  get: () => Number.isInteger(Number(props.data.max_retry)) ? Number(props.data.max_retry) : 3,
  set: (value) => {
    const retry = Number(value ?? 0);
    props.data.max_retry = Number.isInteger(retry) && retry >= 0 ? retry : 0;
  },
});
const textValue = computed({
  get: () => typeof props.data.text === "string" ? props.data.text : "",
  set: (value: string) => { props.data.text = value; },
});
const judgeProvider = computed({
  get: () => typeof props.data.provider === "string" ? props.data.provider : "",
  set: (value: string) => { props.data.provider = value; },
});
const judgeModel = computed({
  get: () => typeof props.data.model === "string" ? props.data.model : "",
  set: (value: string) => { props.data.model = value; },
});
const judgeQuestions = computed({
  get: () => props.data.questionsDraft ?? JSON.stringify(props.data.questions ?? {}, null, 2),
  set: (value: string) => { props.data.questionsDraft = value; },
});
const judgeQuestionsError = computed(() => readonly.value ? undefined : parseJudgeQuestions(judgeQuestions.value).error);
const judgeAnswerKey = computed({
  get: () => typeof props.data.answer_key === "string" ? props.data.answer_key : "",
  set: (value: string) => { props.data.answer_key = value; },
});
const judgeAnswerType = computed<FlowDataType>({
  get: () => judgeAnswerTypeOf({ data: props.data }),
  set: (value: FlowDataType) => {
    if (value === "string" || value === "bool" || value === "number" || value === "choice") props.data.answer_type = value;
  },
});
const judgeThreshold = computed<number | null>({
  get: () => Number.isFinite(Number(props.data.threshold)) ? Number(props.data.threshold) : 0.5,
  set: (value) => {
    const number = Number(value ?? 0.5);
    props.data.threshold = Number.isFinite(number) ? number : 0.5;
  },
});
const trimMode = computed<TrimMode>({
  get: () => trimModeOf(props.data),
  set: (value: TrimMode) => { props.data.mode = value; },
});
const trimCount = computed<number | null>({
  get: () => trimCountOf(props.data),
  set: (value) => {
    const count = Number(value ?? 1);
    props.data.count = Number.isInteger(count) && count > 0 ? count : 1;
  },
});
const trimRoleOptions: string[] = [...TRIM_ROLES];
const trimRoles = computed<string[]>({
  get: () => Array.isArray(props.data.roles) && props.data.roles.length
    ? props.data.roles.filter((role: unknown) => (TRIM_ROLES as readonly string[]).includes(String(role)))
    : [...TRIM_ROLES],
  set: (roles: string[]) => { props.data.roles = roles.length ? roles : [...TRIM_ROLES]; },
});
const trimSummary = computed(() => {
  const mode = TRIM_MODES.find((item) => item.value === trimMode.value)?.title ?? "保留最近 N 条";
  const roles = trimRoles.value.length === TRIM_ROLES.length ? "全部角色" : `只保留 ${trimRoles.value.join(" / ")}`;
  return `${mode.replace("N", String(trimCount.value ?? 1))} · ${roles}`;
});
const mergeInputs = computed<string[]>(() => Array.isArray(props.data.inputs) && props.data.inputs.length
  ? props.data.inputs
  : ["in-1", "in-2"]);
const joinInputs = computed<string[]>(() => Array.isArray(props.data.inputs) && props.data.inputs.length
  ? props.data.inputs
  : ["in-1", "in-2"]);
const joinOutputs = computed<string[]>(() => Array.isArray(props.data.outputs) && props.data.outputs.length
  ? props.data.outputs
  : ["out-1"]);
const joinSeparator = computed({
  get: () => typeof props.data.separator === "string" ? props.data.separator : DEFAULT_JOIN_SEPARATOR,
  set: (value: string) => { props.data.separator = value; },
});
const roles = [
  { title: "system", value: "system" },
  { title: "user", value: "user" },
  { title: "assistant", value: "assistant" },
];
// 只有一个固定出口的节点（input / text / history / trim / merge / judge）共用一行端口。
const singleOutput = computed<{ label: string; type: FlowDataType; meta: string }>(() => {
  if (props.type === "judge") return { label: "答案", type: judgeAnswerType.value as FlowDataType, meta: String(judgeAnswerType.value) };
  if (props.type === "history" || props.type === "trim" || props.type === "merge" || props.type === "assemble") {
    return { label: "messages[]", type: "messages", meta: "输出" };
  }
  return { label: "输出", type: "string", meta: "string" };
});
// 调试节点的出口类型 = 接进来的那条边的类型；没接就是 any。
const debugType = computed<FlowPortType>(() => {
  const node = {
    id: props.id,
    type: props.type as FlowNodeType,
    position: { x: 0, y: 0 },
    data: props.data,
  };
  return flowTargetType(node, "in", graph.value) ?? "any";
});
// 端口身份 = 前缀 + 单元 id。单元 id 只铸一次，删除后永不重用；
// 显示序号（Prompt 1 / 历史 1）只是给人看的，删掉一条后可以重排。
function newUnitID(prefix: string): string {
  const uuid = typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
    ? crypto.randomUUID()
    : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
  return `${prefix}-${uuid}`;
}
function addPrompt(): void {
  promptList().push({ id: newUnitID("p"), kind: "prompt", role: "system", content: "" });
}
function addHistory(): void {
  promptList().push({ id: newUnitID("h"), kind: "history", role: "system", content: "" });
}
function promptPort(prompt: PromptEntry): string {
  return prompt.kind === "history" ? `history-${prompt.id}` : `prompt-${prompt.id}`;
}
function promptLabel(prompt: PromptEntry, index: number): string {
  const kind = prompt.kind === "history" ? "history" : "prompt";
  const sameKind = prompts.value.slice(0, index + 1).filter((item) => (item.kind === "history" ? "history" : "prompt") === kind);
  return `${kind === "history" ? "历史" : "Prompt"} ${sameKind.length}`;
}
function removePrompt(prompt: PromptEntry): void {
  removePort(props.id, promptPort(prompt), "target");
  props.data.prompts = promptList().filter((p) => p.id !== prompt.id);
}
function removeMergeInput(index: number): void {
  if (mergeInputs.value.length <= 1) return;
  const [removed] = mergeInputs.value.slice(index, index + 1);
  props.data.inputs = mergeInputs.value.filter((_, i) => i !== index);
  if (removed) removePort(props.id, removed, "target");
}
function addMergeInput(): void {
  props.data.inputs = [...mergeInputs.value, newUnitID("in")];
}
function removeJoinInput(index: number): void {
  if (joinInputs.value.length <= 1) return;
  const [removed] = joinInputs.value.slice(index, index + 1);
  props.data.inputs = joinInputs.value.filter((_, i) => i !== index);
  if (removed) removePort(props.id, removed, "target");
}
function removeJoinOutput(index: number): void {
  if (joinOutputs.value.length <= 1) return;
  const [removed] = joinOutputs.value.slice(index, index + 1);
  props.data.outputs = joinOutputs.value.filter((_, i) => i !== index);
  if (removed) removePort(props.id, removed, "source");
}
function addJoinInput(): void {
  props.data.inputs = [...joinInputs.value, newUnitID("in")];
}
function addJoinOutput(): void {
  props.data.outputs = [...joinOutputs.value, newUnitID("out")];
}
</script>

<template>
  <div
    class="flow-node"
    :class="[nodeClass, { resizing }]"
    :style="nodeStyle"
    @mouseenter="hovered = true"
    @mouseleave="hovered = false"
  >
    <div class="flow-node-head" :title="hint">
      <span class="flow-node-badge" aria-hidden="true">{{ badge }}</span>
      <div class="flow-node-heading">
        <span class="flow-node-title">{{ label }}</span>
        <span class="flow-node-hint">{{ hint }}</span>
      </div>
      <span v-if="runStateLabel" class="flow-node-state" :data-state="runState" :title="`节点状态：${runStateLabel}`">
        <span class="flow-node-state-dot" aria-hidden="true"></span>{{ runStateLabel }}
      </span>
      <button v-if="!readonly" class="flow-node-delete nodrag nopan" type="button" title="删除节点" aria-label="删除节点"
        @click.stop="removeNode(id)" v-html="ICONS.x"></button>
    </div>
    <FlowPortRow v-if="type === 'llm'" id="enabled" type="bool" side="left"
      label="启用" meta="bool（可选）" root-class="flow-enabled-row" />
    <FlowPortRow v-if="type === 'trim'" id="in" type="messages" side="left"
      label="messages[]" meta="输入" root-class="flow-trim-row" />
    <FlowPortRow v-if="type === 'judge'" id="state" type="string" side="left"
      label="场景 / 状态" meta="string" root-class="flow-judge-state-row" />
    <label v-if="type === 'llm'" class="flow-llm-model nodrag nopan">
      <span>AI 模型</span>
      <VTextField v-if="readonly" :model-value="modelValue || '跟随默认模型'" readonly density="compact" variant="outlined" hide-details />
      <VSelect v-else v-model="modelValue" :items="modelOptions" density="compact" variant="outlined" hide-details />
    </label>
    <label v-if="type === 'llm'" class="flow-llm-retry nodrag nopan">
      <span>失败重试</span>
      <VNumberInput v-model="maxRetry" :disabled="readonly" :min="0" :step="1" control-variant="stacked"
        density="compact" variant="outlined" hide-details suffix="次" />
    </label>
    <div v-if="type === 'llm' || type === 'assemble'" class="flow-prompt-list">
      <FlowPortRow
        v-for="(prompt, index) in prompts"
        :key="prompt.id"
        :id="prompt.kind === 'history' ? `history-${prompt.id}` : `prompt-${prompt.id}`"
        :type="prompt.kind === 'history' ? 'messages' : 'string'"
        side="left"
        :label="promptLabel(prompt, index)"
        :meta="prompt.kind === 'history' ? 'messages[]' : ''"
        :root-class="prompt.kind === 'history' ? 'flow-prompt-history' : 'flow-prompt-row'"
        :removable="!readonly"
        :remove-title="prompt.kind === 'history' ? '删除这条历史' : '删除这条 Prompt'"
        @remove="removePrompt(prompt)"
      >
        <template v-if="prompt.kind !== 'history'" #meta>
          <span class="flow-prompt-role-label">Role:</span>
          <select v-model="prompt.role" :disabled="readonly" class="flow-prompt-role nodrag nopan"
            title="Prompt Role" aria-label="Prompt Role">
            <option v-for="role in roles" :key="role.value" :value="role.value">{{ role.title }}</option>
          </select>
        </template>
        <template v-if="prompt.kind !== 'history'" #default>
          <VTextarea v-model="prompt.content" :readonly="readonly" class="flow-prompt-content nodrag nopan"
            rows="2" density="compact" variant="outlined" hide-details
            placeholder="手写这段 Prompt（也可以只接上游）" />
        </template>
      </FlowPortRow>
      <div v-if="!readonly" class="flow-prompt-add-row">
        <VBtn variant="outlined" size="x-small" type="button" class="flow-add-prompt nodrag nopan" @click="addPrompt">＋ 添加 Prompt</VBtn>
        <VBtn variant="outlined" size="x-small" type="button" class="flow-add-prompt nodrag nopan" @click="addHistory">＋ 添加历史</VBtn>
      </div>
    </div>
    <FlowPortRow v-if="type === 'debug'" id="in" :type="debugType" side="left"
      label="数据" :meta="debugType === 'any' ? '任意类型' : debugType" root-class="flow-debug-row" />
    <div v-if="type === 'output'" class="flow-output-inputs">
      <FlowPortRow id="text" type="string" side="left" label="正文" meta="string" root-class="flow-output-row" />
      <FlowPortRow id="reasoning" type="string" side="left" label="思考" meta="string" root-class="flow-output-row" />
      <FlowPortRow id="user" type="string" side="left" label="用户消息" meta="string" root-class="flow-output-row" />
    </div>
    <div v-if="type === 'judge'" class="flow-judge-controls nodrag nopan">
      <label class="flow-judge-field">
        <span>渠道</span>
        <VTextField v-model="judgeProvider" :readonly="readonly" density="compact" variant="outlined" hide-details
          placeholder="systemone 渠道 id" />
      </label>
      <label class="flow-judge-field">
        <span>决策模型</span>
        <VTextField v-model="judgeModel" :readonly="readonly" density="compact" variant="outlined" hide-details
          placeholder="jev-latest" />
      </label>
      <label class="flow-judge-field">
        <span>答案类型</span>
        <VSelect v-model="judgeAnswerType" :disabled="readonly" :items="['string', 'bool', 'number', 'choice']" density="compact"
          variant="outlined" hide-details />
      </label>
      <label v-if="judgeAnswerType === 'bool'" class="flow-judge-field">
        <span>布尔阈值</span>
        <VNumberInput v-model="judgeThreshold" :disabled="readonly" :min="0" :max="1" :step="0.05" :precision="2"
          control-variant="stacked" density="compact" variant="outlined" hide-details />
      </label>
      <label class="flow-judge-field">
        <span>Questions JSON</span>
        <VTextarea v-model="judgeQuestions" :readonly="readonly" rows="5" density="compact" variant="outlined"
          :hide-details="!judgeQuestionsError" :error-messages="judgeQuestionsError"
          placeholder='{"involves": "是否涉及这个角色？"}' />
      </label>
      <label class="flow-judge-field">
        <span>Answer key（可选）</span>
        <VTextField v-model="judgeAnswerKey" :readonly="readonly" density="compact" variant="outlined" hide-details
          placeholder="只输出某个答案；留空 = 整个 answers" />
      </label>
      <span class="flow-node-body">状态接左侧输入；输出是 JSON。低置信度/失败由下游裁决。</span>
    </div>
    <label v-if="type === 'text'" class="flow-text-value nodrag nopan">
      <VTextarea v-model="textValue" :readonly="readonly" rows="3" density="compact" variant="outlined" hide-details
        placeholder="输入要输出的常量文本" />
      <span class="flow-node-body">没有输入口，只有右侧文本输出。</span>
    </label>
    <div v-if="type === 'debug'" class="flow-node-body">
      输入原样转发；有数据流经时弹 Toast 显示载荷。输出类型跟随输入。
    </div>
    <div v-if="type === 'history'" class="flow-node-body">
      <b>只读原始历史正文</b>：只输出当前用户消息之前的 user / assistant 正文（无思考），
      已剔除 <code>&lt;state&gt;</code>。<br>
      <b>不包含</b> System prompt（在各 LLM 调用块内编写），也不包含最新用户输入
      （由「输入」节点负责）。
    </div>
    <div v-if="type === 'trim'" class="flow-trim-controls nodrag nopan">
      <VSelect v-model="trimMode" :disabled="readonly" :items="TRIM_MODES" density="compact" variant="outlined" hide-details />
      <VNumberInput v-model="trimCount" :disabled="readonly" :min="1" :step="1" control-variant="stacked"
        density="compact" variant="outlined" hide-details suffix="条" />
      <VSelect v-model="trimRoles" :disabled="readonly" :items="trimRoleOptions" multiple chips density="compact"
        variant="outlined" hide-details label="角色" />
      <span class="flow-node-body">{{ trimSummary }}</span>
    </div>
    <div v-if="type === 'merge'" class="flow-merge-inputs">
      <FlowPortRow v-for="(input, i) in mergeInputs" :key="input" :id="input" type="messages" side="left"
        :label="`输入 ${i + 1}`" meta="messages[]" root-class="flow-merge-row"
        :removable="!readonly" :remove-disabled="mergeInputs.length <= 1" remove-title="移除这个输入"
        @remove="removeMergeInput(i)" />
      <VBtn v-if="!readonly" variant="outlined" size="x-small" type="button" class="flow-add-merge nodrag nopan" @click="addMergeInput">＋ 添加输入</VBtn>
    </div>
    <div v-if="type === 'join'" class="flow-join-inputs">
      <FlowPortRow v-for="(input, i) in joinInputs" :key="input" :id="input" type="string" side="left"
        :label="`输入 ${i + 1}`" meta="string" root-class="flow-join-row"
        :removable="!readonly" :remove-disabled="joinInputs.length <= 1" remove-title="移除这个输入"
        @remove="removeJoinInput(i)" />
      <VBtn v-if="!readonly" variant="outlined" size="x-small" type="button" class="flow-add-join nodrag nopan" @click="addJoinInput">＋ 添加输入</VBtn>
      <label class="flow-join-sep nodrag nopan">
        <span>分隔符</span>
        <VTextarea v-model="joinSeparator" :readonly="readonly" rows="1" density="compact" variant="outlined" hide-details
          placeholder="留空 = 直接相连" />
      </label>
    </div>
    <div v-if="(hovered || selected) && testInfo" class="flow-node-test" role="tooltip" @wheel.stop>
      <b>测试 I/O</b>
      <span class="flow-node-test-label">输入</span>
      <pre>{{ (testInfo.inputs ?? []).join("\n---\n") || "（无输入）" }}</pre>
      <span class="flow-node-test-label">思考</span>
      <pre>{{ testInfo.reasoning || "（无思考）" }}</pre>
      <span class="flow-node-test-label">正文</span>
      <pre>{{ testInfo.output || "（无输出）" }}</pre>
      <template v-if="testInfo.user">
        <span class="flow-node-test-label">写入历史</span>
        <pre>{{ testInfo.user }}</pre>
      </template>
    </div>
    <span v-if="type === 'llm' && !readonly" class="flow-node-resizer nodrag nopan"
      title="拖动调整卡片高度" aria-label="调整卡片高度" @pointerdown="resizeStartHandler"></span>
    <div v-if="type === 'llm'" class="flow-llm-outputs">
      <FlowPortRow id="reasoning" type="string" side="right" label="思考" meta="string" root-class="flow-llm-output-row" />
      <FlowPortRow id="text" type="string" side="right" label="正文" meta="string" root-class="flow-llm-output-row" />
    </div>
    <div v-if="type === 'join'" class="flow-join-outputs">
      <FlowPortRow v-for="(output, i) in joinOutputs" :key="output" :id="output" type="string" side="right"
        :label="`输出 ${i + 1}`" meta="string" root-class="flow-join-output-row"
        :removable="!readonly" :remove-disabled="joinOutputs.length <= 1" remove-title="移除这个输出"
        @remove="removeJoinOutput(i)" />
      <VBtn v-if="!readonly" variant="outlined" size="x-small" type="button" class="flow-add-join nodrag nopan" @click="addJoinOutput">＋ 添加输出</VBtn>
    </div>
    <FlowPortRow v-if="type === 'debug'" id="out" :type="debugType" side="right"
      label="原样输出" :meta="debugType === 'any' ? '任意类型' : debugType" root-class="flow-debug-row" />
    <FlowPortRow v-else-if="type !== 'output' && type !== 'llm' && type !== 'join'" id="out" :type="singleOutput.type" side="right"
      :label="singleOutput.label" :meta="singleOutput.meta" root-class="flow-single-output-row" />
  </div>
</template>
