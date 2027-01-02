<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, shallowRef, useId, useTemplateRef, watch } from "vue";
import { VBtn, VList, VListItem, VMenu, VSelect, VSwitch, VTextField } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import ModelRuleGroupDialog from "./ModelRuleGroupDialog.vue";
import HelpTip from "./HelpTip.vue";
import RequestLoading from "./RequestLoading.vue";
import { IMAGE_FAMILY_LABELS } from "../utils/format.ts";
import { sharedApi } from "../utils/prefs.ts";
import { THINKING_LEVELS, thinkingLabel } from "../utils/thinking.ts";
import { MODEL_ICON_OPTIONS } from "../utils/modelIcons.ts";
import type { BuiltinModelRule, ModelDefineRule, ModelRule, ModelRuleGroup, ProtocolOption } from "../api/types.ts";
import { modelRuleIdentity, type RuleLocation as Location } from "../utils/modelRuleIdentity.ts";
const identity = modelRuleIdentity();
const listId = useId();
type RuleRow = {
  rule: ModelDefineRule & { match_description?: string };
  location: Location;
  number: number;
};
const props = withDefaults(defineProps<{ scope?: "global" | "provider"; rules?: ModelRule[]; blocked?: boolean; applying?: boolean; protocols?: ProtocolOption[] }>(), { scope: "global", rules: () => [] });
const emit = defineEmits<{ save: [rules: ModelRule[]]; saved: [] }>();
const api = sharedApi();
const isProvider = computed(() => props.scope === "provider");
const heading = computed(() => isProvider.value ? "当前渠道的覆盖规则" : "全局模型定义规则");
const hint = computed(() => isProvider.value
  ? "渠道规则在全局规则之后按顺序匹配。"
  : "按原始模型 ID 匹配，先应用内置规则，再应用用户规则。");
const rules = ref<ModelRule[]>(cloneRules(props.rules));
const builtinRules = shallowRef<BuiltinModelRule[]>([]);
const disabledBuiltin = ref<string[]>([]);
const editing = ref<number | "new" | null>(null);
const editorTitle = useTemplateRef<HTMLElement>("editorTitle");
watch(editing, active => { if (active !== null) editorTitle.value?.focus(); }, { flush: "post" });
const expanded = reactive(new Set<string>());
const selectedGroup = ref("");
type ImageFamilyOverride = NonNullable<ModelDefineRule["image_family"]> | "inherit";
type Draft = { id: string; match_contains: string; match_exact: string; match_provider: string; match_protocol: string; match_all: boolean; is_final: boolean; brand: string; icon: string; image_family: ImageFamilyOverride; server_tools: string[]; local_tools_text: string; replay_mode: "" | "always" | "never" | "tools" | "tools-never" };
const draft = reactive<Draft>({ id: "", match_contains: "", match_exact: "", match_provider: "", match_protocol: "", match_all: false, is_final: false, brand: "", icon: "", image_family: "inherit", server_tools: [], local_tools_text: "", replay_mode: "" });
const groupDialog = shallowRef<{ group?: ModelRuleGroup; dissolve?: boolean }>();
const thinkingOn = ref(false);
const levels = ref<string[]>([]);
const status = ref("");
const action = shallowRef<"initial" | "reload" | "save" | null>(null);
const loaded = shallowRef(false);
const ready = computed(() => isProvider.value || loaded.value);
const busy = computed(() => props.blocked || !!action.value);
const groupOptions = computed(() => rules.value.flatMap((rule) => rule.kind === "group" ? [{ title: rule.name, value: rule.id }] : []));
// 文件夹占据一个目录位置，序号始终按真实的规则匹配顺序计算。
function ruleBlocks(source: ModelRule[], builtin: boolean) {
  let offset = 0;
  return source.map((item, topIndex) => {
    const group = item.kind === "group" ? item : undefined;
    const members = item.kind === "group" ? (item.rules ?? []) : [item];
    const open = !group || expanded.has(group.id);
    const rows: RuleRow[] = open ? members.map((rule, i) => ({
      rule,
      number: offset + i + 1,
      location: { groupId: group?.id ?? null, index: group ? i : topIndex },
    })) : [];
    offset += members.length;
    return {
      key: item.kind === "group" ? item.id : identity.id(item),
      group, open, rows, count: members.length,
      disabledCount: builtin && group ? members.filter(rule => builtinDisabled(rule.id)).length : 0,
    };
  });
}

const sections = computed(() => {
  const user = { builtin: false, title: "用户规则", blocks: ruleBlocks(rules.value, false) };
  return isProvider.value ? [user] : [
    { builtin: true, title: "系统内建全局规则", blocks: ruleBlocks(builtinRules.value, true) },
    user,
  ];
});

const levelOptions = THINKING_LEVELS.map((value) => ({ title: thinkingLabel(value), value }));
const imageFamilyOptions = [
  { title: "继承", value: "inherit" },
  { title: IMAGE_FAMILY_LABELS["gpt-image"], value: "gpt-image" },
  { title: IMAGE_FAMILY_LABELS["grok-image"], value: "grok-image" },
  { title: "明确清除", value: "" },
] as const;
const iconOptions = MODEL_ICON_OPTIONS.map((option) => ({ title: option.label, value: option.value }));
const globalProtocols = ref<ProtocolOption[]>([]);
const protocolOptions = computed(() => [
  { title: "不限制", value: "" },
  ...(props.protocols ?? globalProtocols.value)
    .filter(option => option.protocol !== "systemone")
    .map(option => ({ title: option.label, value: option.protocol })),
]);
const serverToolOptions = [{ title: "X 搜索（x_search）", value: "x_search" }, { title: "网页搜索（web_search）", value: "web_search" }, { title: "代码执行（code_execution）", value: "code_execution" }];
function cloneRule(rule: ModelDefineRule): ModelDefineRule { return { ...rule, thinking_levels: rule.thinking_levels ? [...rule.thinking_levels] : undefined, server_tools: rule.server_tools ? [...rule.server_tools] : undefined, local_tools: rule.local_tools ? [...rule.local_tools] : undefined }; }
function cloneRules(source: ModelRule[]): ModelRule[] {
  // 配置 JSON 会省略空文件夹的 rules；编辑中的文件夹始终可直接添加成员。
  return source.map(rule => rule.kind === "group"
    ? { ...rule, rules: (rule.rules ?? []).map(cloneRule) }
    : cloneRule(rule));
}
function resetDraft(): void { Object.assign(draft, { id: "", match_contains: "", match_exact: "", match_provider: "", match_protocol: "", match_all: false, is_final: false, brand: "", icon: "", image_family: "inherit", server_tools: [], local_tools_text: "", replay_mode: "" }); thinkingOn.value = false; levels.value = []; selectedGroup.value = ""; }
async function load(source: "initial" | "reload"): Promise<void> {
  if (busy.value) return; editing.value = null; groupDialog.value = undefined; status.value = "";
  if (isProvider.value) { rules.value = cloneRules(props.rules); return; }
  action.value = source;
  try {
    const result = await api.modelRules();
    rules.value = cloneRules(result.model_define_rules ?? []);
    builtinRules.value = result.builtin_model_rules ?? [];
    disabledBuiltin.value = [...(result.disabled_builtin_model_rules ?? [])];
    globalProtocols.value = result.protocol_options ?? [];
    loaded.value = true;
  }
  catch (e: unknown) { status.value = `读取规则失败：${e instanceof Error ? e.message : String(e)}`; }
  finally { action.value = null; }
}
function openNew(groupId = ""): void {
  resetDraft();
  selectedGroup.value = groupId;
  editing.value = "new";
  status.value = "";
}
function locate(location: Location): ModelDefineRule | undefined {
  if (location.groupId === null) { const item = rules.value[location.index]; return item && item.kind !== "group" ? item : undefined; }
  const group = rules.value.find((item) => item.kind === "group" && item.id === location.groupId); return group?.kind === "group" ? group.rules[location.index] : undefined;
}
function openEdit(location: Location): void {
  const rule = locate(location); if (!rule) return; resetDraft();
  draft.id = rule.id ?? ""; draft.match_contains = rule.match_contains ?? ""; draft.match_exact = rule.match_exact ?? ""; draft.match_provider = rule.match_provider ?? ""; draft.match_protocol = rule.match_protocol ?? "";
  draft.match_all = rule.match_all === true; draft.is_final = rule.is_final === true; draft.brand = rule.brand ?? ""; draft.icon = rule.icon ?? ""; draft.server_tools = [...(rule.server_tools ?? [])]; draft.local_tools_text = (rule.local_tools ?? []).join(", ");
  draft.image_family = rule.image_family ?? "inherit";
  draft.replay_mode = rule.replay_reasoning_with_tools !== undefined
    ? rule.replay_reasoning_with_tools ? "tools" : "tools-never"
    : rule.replay_reasoning === true ? "always" : rule.replay_reasoning === false ? "never" : "";
  thinkingOn.value = Array.isArray(rule.thinking_levels); levels.value = [...(rule.thinking_levels ?? [])]; selectedGroup.value = location.groupId ?? ""; editing.value = identity.id(rule); status.value = "";
}
function cancelEdit(): void { editing.value = null; status.value = ""; }
function cancelPendingEdit(): boolean {
  if (busy.value) return true;
  if (groupDialog.value) { closeGroupDialog(); return true; }
  if (editing.value !== null) { cancelEdit(); return true; }
  return false;
}
defineExpose({ cancelPendingEdit });
function buildRule(): ModelDefineRule | null {
  const matchContains = draft.match_contains.trim(), matchExact = draft.match_exact.trim(), matchProvider = draft.match_provider.trim();
  if (!draft.match_all && !matchContains && !matchExact && !matchProvider) { status.value = "至少填一个匹配条件，或选择匹配所有模型"; return null; }
  const brand = draft.brand.trim(), icon = draft.icon.trim(), localTools = draft.local_tools_text.split(",").map((x) => x.trim()).filter(Boolean);
  if (!thinkingOn.value && !brand && !icon && draft.image_family === "inherit" && draft.server_tools.length === 0 && localTools.length === 0 && !draft.replay_mode) { status.value = "至少填一个覆写字段"; return null; }
  if ((draft.server_tools.length > 0 || localTools.length > 0) && (thinkingOn.value || brand || icon)) { status.value = "追加工具不要和品牌 / 图标 / 思考写在同一规则里（拆成两条）"; return null; }
  const rule: ModelDefineRule = { is_final: draft.is_final }; const id = draft.id.trim();
  if (id) rule.id = id; if (draft.match_all) rule.match_all = true; if (matchContains) rule.match_contains = matchContains; if (matchExact) rule.match_exact = matchExact; if (matchProvider) rule.match_provider = matchProvider; if (draft.match_protocol) rule.match_protocol = draft.match_protocol;
  if (thinkingOn.value) rule.thinking_levels = [...levels.value]; if (draft.server_tools.length) rule.server_tools = [...draft.server_tools]; if (localTools.length) rule.local_tools = localTools; if (brand) rule.brand = brand; if (icon) rule.icon = icon;
  if (draft.image_family !== "inherit") rule.image_family = draft.image_family;
  if (draft.replay_mode === "always") rule.replay_reasoning = true; if (draft.replay_mode === "never") rule.replay_reasoning = false;
  if (draft.replay_mode === "tools") rule.replay_reasoning_with_tools = true; if (draft.replay_mode === "tools-never") rule.replay_reasoning_with_tools = false;
  return rule;
}
function saveDraft(): void {
  const rule = buildRule();
  if (!rule || editing.value === null) return;
  const group = rules.value.find(item => item.kind === "group" && item.id === selectedGroup.value);
  if (selectedGroup.value && group?.kind !== "group") {
    status.value = "分组已移除，请重新选择所属分组";
    return;
  }
  const destination = group?.kind === "group" ? group.rules : rules.value;
  if (editing.value === "new") {
    destination.push(rule);
  } else {
    const location = identity.locate(rules.value, editing.value);
    if (!location) { cancelEdit(); return; }
    const source = location.groupId === null ? rules.value : rules.value.find(
      (item): item is ModelRuleGroup => item.kind === "group" && item.id === location.groupId,
    )?.rules;
    const original = source?.[location.index];
    if (!source || !original || original.kind === "group") { cancelEdit(); return; }
    identity.replace(original, rule);
    if (source === destination) source.splice(location.index, 1, rule);
    else {
      source.splice(location.index, 1);
      destination.push(rule);
    }
  }
  if (selectedGroup.value) expanded.add(selectedGroup.value);
  editing.value = null; status.value = "已修改；点下面的保存按钮写回";
}
function deleteRule(location: Location): void {
  const rule = locate(location);
  if (!rule) return;
  if (identity.id(rule) === editing.value) cancelEdit();
  if (location.groupId) {
    const group = rules.value.find((item) => item.kind === "group" && item.id === location.groupId);
    if (group?.kind === "group") group.rules.splice(location.index, 1);
  } else rules.value.splice(location.index, 1);
  status.value = "已删除；点下面的保存按钮写回";
}
function canMoveRule(location: Location, delta: number): boolean {
  const target = location.index + delta;
  if (location.groupId === null) return target >= 0 && target < rules.value.length;
  const group = rules.value.find((item) => item.kind === "group" && item.id === location.groupId);
  return group?.kind === "group" && target >= 0 && target < group.rules.length;
}
function moveRule(location: Location, delta: number): void {
  if (!canMoveRule(location, delta)) return;
  const target = location.index + delta;
  if (location.groupId === null) {
    const current = rules.value[location.index], neighbor = rules.value[target];
    if (!current || !neighbor) return;
    rules.value[location.index] = neighbor;
    rules.value[target] = current;
  } else {
    const group = rules.value.find((item) => item.kind === "group" && item.id === location.groupId);
    if (group?.kind !== "group") return;
    const current = group.rules[location.index], neighbor = group.rules[target];
    if (!current || !neighbor) return;
    group.rules[location.index] = neighbor;
    group.rules[target] = current;
  }
  status.value = "已调整顺序；点下面的保存按钮写回";
}
function moveGroup(index: number, delta: number): void { const target = index + delta; if (target < 0 || target >= rules.value.length || rules.value[index]?.kind !== "group") return; const current = rules.value[index], neighbor = rules.value[target]; if (!current || !neighbor) return; rules.value[index] = neighbor; rules.value[target] = current; status.value = "已调整分组顺序；点下面的保存按钮写回"; }
function toggleGroup(id: string): void {
  if (!expanded.delete(id)) expanded.add(id);
}

function folderId(groupId: string, part: "toggle" | "members"): string {
  return `${listId}-${part}-${encodeURIComponent(groupId)}`;
}

function closeGroupDialog(focusGroup = groupDialog.value?.group?.id): void {
  groupDialog.value = undefined;
  void nextTick(() => {
    const trigger = focusGroup && document.getElementById(folderId(focusGroup, "toggle"));
    (trigger || document.getElementById(`${listId}-add-group`))?.focus();
  });
}

function applyGroup(next: ModelRule[], groupId?: string): void {
  const previous = groupDialog.value?.group;
  const active = editing.value;
  if (typeof active === "number" && selectedGroup.value === (identity.locate(rules.value, active)?.groupId ?? "")) {
    selectedGroup.value = identity.locate(next, active)?.groupId ?? "";
  } else if (previous && !groupId && selectedGroup.value === previous.id) {
    selectedGroup.value = "";
  }
  rules.value = next;
  if (!previous && groupId) expanded.add(groupId);
  if (previous && !groupId) expanded.delete(previous.id);
  closeGroupDialog(groupId);
  status.value = isProvider.value ? "分组已修改，点击「应用到渠道」生效" : "分组已修改，点击「保存全局规则」生效";
}
function builtinDisabled(id: string | undefined): boolean { return !!id && disabledBuiltin.value.includes(id); }
function setBuiltinEnabled(id: string | undefined, on: boolean): void { if (!id) return; const next = new Set(disabledBuiltin.value); if (on) next.delete(id); else next.add(id); disabledBuiltin.value = [...next]; status.value = "已修改；点下面的保存按钮写回"; }
function toggleBuiltinRule(id: string | undefined): void { if (busy.value) return; setBuiltinEnabled(id, builtinDisabled(id)); }
async function saveAll(): Promise<void> {
  if (busy.value || !ready.value) return; if (editing.value !== null) { status.value = "先完成正在编辑的规则"; return; } status.value = "";
  if (isProvider.value) { emit("save", cloneRules(rules.value)); return; }
  action.value = "save";
  try {
    const result = await api.saveModelRules({ model_define_rules: cloneRules(rules.value), disabled_builtin_model_rules: [...disabledBuiltin.value] });
    rules.value = cloneRules(result.model_define_rules ?? []);
    builtinRules.value = result.builtin_model_rules ?? [];
    disabledBuiltin.value = [...(result.disabled_builtin_model_rules ?? [])];
    status.value = "已保存";
    emit("saved");
  }
  catch (e: unknown) { status.value = `保存失败：${e instanceof Error ? e.message : String(e)}`; } finally { action.value = null; }
}
function conditionText(rule: ModelDefineRule): string { const bits: string[] = []; if (rule.match_all) bits.push("所有模型"); if (rule.match_contains) bits.push(`包含 ${rule.match_contains}`); if (rule.match_exact) bits.push(`等于 ${rule.match_exact}`); if (rule.match_provider) bits.push(`渠道 ${rule.match_provider}`); if (rule.match_protocol) bits.push(`协议 ${rule.match_protocol}`); return bits.join(" · "); }
function defineText(rule: ModelDefineRule): string {
  const bits: string[] = []; if (Array.isArray(rule.thinking_levels)) bits.push(rule.thinking_levels.length ? `思考 ${rule.thinking_levels.map(thinkingLabel).join("/")}` : "思考 清空");
  if (rule.brand) bits.push(`品牌 ${rule.brand}`); if (rule.icon) bits.push(`图标 ${rule.icon}`); if (rule.server_tools?.length) bits.push(`服务端 ${rule.server_tools.join(" / ")}`); if (rule.local_tools?.length) bits.push(`本地 ${rule.local_tools.join(" / ")}`);
  if (rule.image_family !== undefined) bits.push(`生图系列 ${rule.image_family ? IMAGE_FAMILY_LABELS[rule.image_family] : "明确清除"}`);
  if (rule.replay_reasoning_with_tools !== undefined) bits.push(rule.replay_reasoning_with_tools ? "工具启用时回传思考" : "工具启用时不回传思考"); else if (rule.replay_reasoning === true) bits.push("回传思考"); else if (rule.replay_reasoning === false) bits.push("不回传思考"); if (rule.is_final) bits.push("命中即停"); return bits.join(" · ");
}
watch(() => props.rules, (next) => { if (isProvider.value && editing.value === null) rules.value = cloneRules(next); }, { deep: true });
onMounted(() => { if (!isProvider.value) void load("initial"); });
</script>

<template>
  <section class="model-rules">
    <div class="rules-head">
      <div><h3>{{ heading }}</h3><p class="hint">{{ hint }}</p></div>
      <div class="rules-create">
        <VBtn :id="`${listId}-add-group`" variant="outlined" size="small" type="button" :disabled="busy || !ready" @click="groupDialog = {}">新增分组</VBtn>
        <VBtn color="primary" variant="flat" size="small" type="button" :disabled="busy || !ready" @click="openNew()">新增规则</VBtn>
      </div>
    </div>
    <ModelRuleGroupDialog v-if="groupDialog" :rules="rules" :identity="identity" v-bind="groupDialog"
      :describe-rule="rule => rule.id || [conditionText(rule), defineText(rule)].filter(Boolean).join(' · ')"
      @close="closeGroupDialog()" @apply="applyGroup" />
    <RequestLoading v-if="action === 'initial'" label="正在读取全局模型规则…" />
    <template v-if="ready">
      <template v-for="section in sections" :key="section.title">
        <div v-if="!isProvider" class="rules-subhead">
          <h4>{{ section.title }}</h4>
          <span v-if="section.builtin" class="rule-badge">只读 · 可停用</span>
        </div>
        <ul v-if="section.blocks.length" class="settings-list rule-list" :class="{ 'builtin-list': section.builtin }" :aria-label="section.title">
          <li v-for="(block, topIndex) in section.blocks" :key="block.key">
            <div v-if="block.group" class="settings-list-row group-heading">
              <VBtn :id="folderId(block.group.id, 'toggle')" type="button" variant="text" class="settings-list-entry group-toggle"
                :aria-expanded="block.open" :aria-controls="folderId(block.group.id, 'members')" @click="toggleGroup(block.group.id)">
                <span class="settings-list-icon" aria-hidden="true" v-html="ICONS.folder"></span>
                <span class="settings-list-copy">
                  <strong>{{ block.group.name }}</strong>
                  <span class="settings-list-note">{{ block.count }} 条规则<span v-if="block.disabledCount"> · 已停用 {{ block.disabledCount }} 条</span></span>
                </span>
                <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
              </VBtn>
              <VMenu v-if="!section.builtin" location="bottom end">
                <template #activator="{ props: menuProps }">
                  <VBtn v-bind="menuProps" type="button" icon variant="text" class="group-more"
                    :aria-label="`${block.group.name} 的分组操作`" :disabled="busy">
                    <span aria-hidden="true" v-html="ICONS.more"></span>
                  </VBtn>
                </template>
                <VList role="menu" :aria-label="`${block.group.name} 的分组操作`" density="compact">
                  <VListItem role="menuitem" title="编辑规则组" @click="groupDialog = { group: block.group }" />
                  <VListItem role="menuitem" title="上移组" :disabled="topIndex === 0" :aria-disabled="topIndex === 0" @click="moveGroup(topIndex, -1)" />
                  <VListItem role="menuitem" title="下移组" :disabled="topIndex === rules.length - 1" :aria-disabled="topIndex === rules.length - 1" @click="moveGroup(topIndex, 1)" />
                  <VListItem role="menuitem" title="解散规则组" @click="groupDialog = { group: block.group, dissolve: true }" />
                </VList>
              </VMenu>
            </div>
            <div :id="block.group ? folderId(block.group.id, 'members') : undefined" :hidden="!block.open" :class="{ 'rule-members': block.group }">
              <div v-for="entry in block.rows" :key="identity.id(entry.rule)" class="rule-row"
                :class="{ builtin: section.builtin, disabled: section.builtin && builtinDisabled(entry.rule.id) }"
                @click="section.builtin && toggleBuiltinRule(entry.rule.id)">
                <div class="rule-index">{{ entry.number }}</div>
                <div class="rule-body">
                  <div class="rule-cond">{{ entry.rule.match_description || conditionText(entry.rule) || "（没有匹配条件）" }}</div>
                  <div class="rule-def">{{ defineText(entry.rule) || "（没有覆写字段）" }}</div>
                  <div v-if="entry.rule.id" class="rule-id">id: {{ entry.rule.id }}</div>
                </div>
                <div v-if="section.builtin" class="rule-ops" @click.stop>
                  <VSwitch :model-value="!builtinDisabled(entry.rule.id)" density="compact" hide-details :disabled="busy"
                    :aria-label="`启用规则 ${entry.rule.id}`" :label="builtinDisabled(entry.rule.id) ? '已停用' : '启用'"
                    @update:model-value="value => setBuiltinEnabled(entry.rule.id, value === true)" />
                </div>
                <div v-else class="rule-ops">
                  <VBtn variant="text" size="small" type="button" aria-label="上移规则" :disabled="busy || !canMoveRule(entry.location, -1)" @click="moveRule(entry.location, -1)">↑</VBtn>
                  <VBtn variant="text" size="small" type="button" aria-label="下移规则" :disabled="busy || !canMoveRule(entry.location, 1)" @click="moveRule(entry.location, 1)">↓</VBtn>
                  <VBtn variant="text" size="small" type="button" :disabled="busy" @click="openEdit(entry.location)">编辑</VBtn>
                  <VBtn color="error" variant="text" size="small" type="button" :disabled="busy" @click="deleteRule(entry.location)">删除</VBtn>
                </div>
              </div>
              <VBtn v-if="block.open && block.group && !section.builtin" type="button" variant="text" size="small" color="primary"
                :aria-label="`在 ${block.group.name} 中新增规则`" :disabled="busy" @click="openNew(block.group.id)">在此新增规则</VBtn>
            </div>
          </li>
        </ul>
        <p v-else class="status">{{ section.builtin ? "暂无内置规则" : "还没有用户规则" }}</p>
      </template>
      <div v-if="editing !== null" class="rule-editor">
        <h4 ref="editorTitle" tabindex="-1">{{ editing === "new" ? "新增规则" : "编辑规则" }}</h4>
        <label class="field rule-id-field"><span>规则 id（可选）<HelpTip text="用于 matched_rules 里标识来源。" /></span><VTextField v-model="draft.id" density="compact" variant="outlined" hide-details placeholder="例如 xai-grok" /></label>
        <label class="field"><span>所属分组</span><VSelect v-model="selectedGroup" :items="[{ title: '未分组', value: '' }, ...groupOptions]" item-title="title" item-value="value" density="compact" variant="outlined" hide-details /></label>
        <section class="rule-section">
          <h5>匹配</h5>
          <label class="switch-row"><VSwitch v-model="draft.match_all" density="compact" hide-details /><span>匹配所有模型</span></label>
          <label class="field"><span>包含</span><VTextField v-model="draft.match_contains" density="compact" variant="outlined" hide-details placeholder="例如 grok" /></label>
          <label class="field"><span>精确</span><VTextField v-model="draft.match_exact" density="compact" variant="outlined" hide-details placeholder="例如 grok-4.7" /></label>
          <label class="field"><span>渠道（可选）</span><VTextField v-model="draft.match_provider" density="compact" variant="outlined" hide-details placeholder="留空 = 所有渠道" /></label>
          <label class="field"><span>协议（可选）</span><VSelect v-model="draft.match_protocol" :items="protocolOptions" item-title="title" item-value="value" density="compact" variant="outlined" hide-details /></label>
          <label class="switch-row"><VSwitch v-model="draft.is_final" density="compact" hide-details /><span>命中后停止继续匹配</span></label>
        </section>
        <section class="rule-section">
          <h5>修改</h5>
          <label class="field"><span>品牌</span><VTextField v-model="draft.brand" density="compact" variant="outlined" hide-details placeholder="例如 xAI" /></label>
          <label class="field"><span>图标</span><VSelect v-model="draft.icon" :items="iconOptions" item-title="title" item-value="value" clearable density="compact" variant="outlined" hide-details placeholder="不设置" /></label>
          <label class="field"><span>生图系列</span><VSelect v-model="draft.image_family" :items="imageFamilyOptions" aria-label="生图系列" density="compact" variant="outlined" hide-details /></label>
          <label class="switch-row"><VSwitch v-model="thinkingOn" density="compact" hide-details /><span>覆写思考档位</span></label>
          <label v-if="thinkingOn" class="field"><span>思考档位</span><VSelect v-model="levels" :items="levelOptions" item-title="title" item-value="value" multiple density="compact" variant="outlined" hide-details /></label>
          <label class="field"><span>服务端工具</span><VSelect v-model="draft.server_tools" :items="serverToolOptions" item-title="title" item-value="value" multiple density="compact" variant="outlined" hide-details placeholder="不追加" /></label>
          <label class="field"><span>本地工具</span><VTextField v-model="draft.local_tools_text" density="compact" variant="outlined" hide-details placeholder="例如 roll_dice, lookup" /></label>
          <label class="field"><span>回传思考</span><VSelect v-model="draft.replay_mode" :items="[{ title: '不设置', value: '' }, { title: '始终回传', value: 'always' }, { title: '不回传', value: 'never' }, { title: '按启用工具数量自动判断（有工具时回传）', value: 'tools' }, { title: '按启用工具数量自动判断（有工具时不回传）', value: 'tools-never' }]" item-title="title" item-value="value" density="compact" variant="outlined" hide-details /></label>
        </section>
        <div class="rule-actions"><VBtn variant="text" size="small" type="button" :disabled="busy" @click="cancelEdit">取消</VBtn><VBtn color="primary" variant="flat" size="small" type="button" :disabled="busy" @click="saveDraft">完成编辑</VBtn></div>
      </div>
    </template>
    <div class="row rules-save"><VBtn color="primary" variant="flat" size="small" type="button" :loading="action === 'save' || applying" :disabled="busy || !ready" @click="saveAll">{{ isProvider ? "应用到渠道" : "保存全局规则" }}</VBtn><VBtn variant="text" size="small" type="button" :loading="action === 'reload'" :disabled="busy" @click="load('reload')">重新载入</VBtn><span class="status" role="status">{{ status }}</span></div>
  </section>
</template>

<style scoped>
.model-rules { margin-top: 1.2em; }
.rules-head { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: var(--chat-space); }
.rules-head > div:first-child { flex: 1 1 22em; }
.rules-create { display: flex; flex-wrap: wrap; gap: var(--chat-space); }
.group-toggle[aria-expanded="true"] .settings-list-chevron { transform: rotate(90deg); }
.group-heading { background: var(--md-surface-container-low); }
#app .group-more { flex: none; margin-inline-end: var(--chat-space); width: var(--md-touch-target); height: var(--md-touch-target); }
.group-more span { display: inline-flex; }
.rule-members { margin: 0 var(--settings-inset) var(--chat-space); padding-inline-start: var(--chat-space); border-inline-start: 1px solid var(--md-outline-variant); }
.rules-head h3 { margin: 0; }
.rules-head .hint { margin: 0.25em 0 0; max-width: 62em; }
.rules-subhead { display: flex; align-items: baseline; gap: 0.5em; flex-wrap: wrap; margin-top: 0.9em; }
.rules-subhead h4 { margin: 0; font-size: var(--md-type-title-small); font-weight: 500; }
.rule-badge { color: var(--md-on-surface-variant); font-size: 0.8em; border: 1px solid var(--md-outline-variant); border-radius: var(--md-shape-full); padding: 0 0.5em; line-height: 1.6; }
.rule-row.disabled { opacity: 0.55; }
.rule-row.builtin { cursor: pointer; }
.rule-row.builtin .rule-ops { min-width: 7em; cursor: default; }
.rule-list { margin-top: var(--chat-space); border: 1px solid var(--line); border-radius: var(--md-shape-lg); }
.rule-list > li + li, .rule-row + .rule-row { border-top: 1px solid var(--line); }
.rule-row { display: grid; grid-template-columns: 1.5em minmax(0, 1fr) auto; gap: var(--chat-space); align-items: center; padding: var(--chat-space) var(--settings-inset); }
.rule-body { min-width: 0; overflow-wrap: anywhere; }
.rule-index { color: var(--tg-hint); font-variant-numeric: tabular-nums; text-align: right; }
.rule-cond { color: var(--md-on-surface); }
.rule-def { color: var(--tg-hint); font-size: 0.9em; margin-top: 0.15em; }
.rule-id { color: var(--tg-hint); font-size: 0.8em; margin-top: 0.15em; }
.rule-ops { display: flex; align-items: center; gap: 0.1em; flex-wrap: wrap; justify-content: flex-end; }
.rule-ops :deep(.v-btn) { min-width: 0; padding-inline: 0.35em; }
.rule-cond, .rule-def { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow: hidden; }
.rule-editor { margin-top: 0.9em; padding: 0.8em 0.9em; border: 1px solid var(--line); border-radius: var(--r-card); background: var(--md-surface-container-low); }
.rule-editor h4 { margin: 0 0 0.6em; font-size: var(--md-type-title-small); font-weight: 500; }
.rule-editor .field { grid-template-columns: 9em minmax(0, 1fr); gap: 0.5em; margin: 0.45em 0; }
.rule-id-field { margin-top: 0 !important; }
.rule-section { margin-top: 0.7em; padding-top: 0.55em; border-top: 1px solid var(--line); }
.rule-section h5 { margin: 0 0 0.25em; color: var(--tg-hint); font-size: 0.8em; font-weight: 600; letter-spacing: 0.04em; }
.switch-row { display: flex; align-items: center; gap: 0.3em; min-height: 2.2em; cursor: pointer; }
.switch-row :deep(.v-input) { flex: 0 0 auto; }
.switch-row > span { color: var(--md-on-surface); }
.rule-actions { display: flex; justify-content: flex-end; gap: 0.4em; margin-top: 0.7em; }
.rules-save { margin-top: 0.7em; }
@media (max-width: 700px) {
  .rule-row.builtin { grid-template-columns: 1.3em minmax(0, 1fr) auto; }
  .rule-row.builtin .rule-ops { grid-column: auto; min-width: 0; }
  .rule-row { grid-template-columns: 1.3em minmax(0, 1fr); }
  .rule-ops { grid-column: 1 / -1; justify-content: flex-start; }
  .rule-editor .field { grid-template-columns: 1fr; gap: 0.25em; }
}
</style>
