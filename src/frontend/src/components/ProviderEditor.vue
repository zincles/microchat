<script setup lang="ts">
// Provider 编辑器（设置视图 Provider tab 内的二级页，列表 ⇄ 详情就地切换）：新建 / 改 vendor/protocol/端点/key。
// 无渠道快照时新建。编辑时单独读取已保存的密钥，保存只发改动字段。
// 内置刷新模型列表 + 刷路由（编辑时直接点，不用退回一级）。
import { VBtn, VSwitch, VTextField, VSelect, VTable, VTab, VTabs, VTabsWindow, VTabsWindowItem } from "vuetify/components";
import { ref, shallowRef, computed, watch, onMounted, onUnmounted, useId, useTemplateRef } from "vue";
import { sharedApi } from "../utils/prefs.ts";
import { formatTokens, providerIdForNextVendor } from "../utils/format.ts";
import HelpTip from "./HelpTip.vue";
import ModelEditor from "./ModelEditor.vue";
import ModelIcon from "./ModelIcon.vue";
import ModelRulesEditor from "./ModelRulesEditor.vue";
import RequestLoading from "./RequestLoading.vue";
import SettingsBack from "./SettingsBack.vue";
import type { ConfirmOptions } from "../types/app.ts";
import type {
  CreateProviderRequest,
  ModelRule,
  ModelView,
  PresetInfo,
  ProtocolOption,
  ProviderGroup,
  ProviderView,
  TestProviderRequest,
  UpdateProviderRequest,
} from "../api/types.ts";

const props = withDefaults(defineProps<{
  provider?: ProviderView | null;
  newGroup?: ProviderGroup;
  visible?: boolean;
  ask?: ((text: string, options?: ConfirmOptions) => Promise<boolean>) | null;
}>(), { provider: null, ask: null, visible: true });
const emit = defineEmits<{ close: []; saved: [id: string]; "model-saved": [] }>();

const api = sharedApi();

const fieldId = useId();
const isNew = !props.provider;
const editorTitle = computed(() => {
  if (isNew) return props.newGroup ? `在「${props.newGroup.name}」中新建渠道` : "新建渠道";
  const channel = ready.value ? `渠道「${pid.value}」（${modelCount.value} 个模型）` : `渠道「${props.provider?.id ?? ""}」`;
  return props.provider?.group ? `${props.provider.group.name} / ${channel}` : channel;
});
const pid = ref("");
// alias：渠道在界面上的显示别名（空 = 沿用 name / id 的旧回退）。
// 它**只影响显示** —— id 仍是会话 / 模型 / 路由引用的键，改名才走 new_id 那条路。
const alias = ref("");
const enabled = shallowRef(true);
let savedProvider: ProviderView | null = null;
const savedDisabled = shallowRef(false);
const vendor = ref("");
const protocol = ref("");
const baseUrl = ref("");
const key = ref("");
const savedKey = shallowRef("");
// filter：模型筛选器（只导入 id 命中任意一条规则的模型；空 = 不筛）。
//
// 多条规则用**半角逗号**分隔，命中任意一条就算中（2026-10-28 用户定：「deepseek,mimo 会吧
// deepseek-v4-flash 和 mimo-v2.6-flash 都允许，因为它们分别满足了一个规则」）。
const filter = ref("");
// 同一渠道的 endpoint 并发上限（0 = 不限；高级压缩作业并发还会与它取 min）。
const maxConcurrency = ref(0);
// baseFilter：**已保存的**筛选器 —— 增量比较的基准。不直接比 props.provider：
// 改了筛选器会留在原地，而父组件的 editProvider 仍指着旧对象 ⇒ 拿它当基准会把"没改"误判成"改了"。
const baseFilter = ref("");
// 接口的标签与兼容选项取自后端预设。
// 模型列表：能看见"这次刷新导入了什么"，点每行可编辑该模型的用户列。
const models = ref<ModelView[]>([]);
const editingModel = ref<ModelView | null>(null);
watch(() => props.visible, (visible) => {
  if (!visible) editingModel.value = null;
});
// 当前渠道自己的规则；全局规则在「设置 → 渠道 → 全局模型规则」那一页。
const customRules = ref<ModelRule[]>([]);
const baseCustomRules = ref("[]");
// 渠道详情分两页：上游（服务商/端点/密钥）与模型配置（模型清单 + 规则）。
const tab = ref<"upstream" | "models">("upstream");
const modelCount = computed(() => models.value.length);
const presets = ref<PresetInfo[]>([]);
const status = ref("");
const statusTab = shallowRef<"upstream" | "models">("upstream");
const loading = shallowRef(false);
const ready = shallowRef(false);
const loadError = shallowRef("");
const action = shallowRef<"save" | "apply-rules" | "test" | "clear-key" | null>(null);
const blocked = computed(() => !ready.value || !!action.value || !!editingModel.value);
function onSwitchRowClick(event: MouseEvent): void {
  if (blocked.value) return;
  const target = event.target;
  if (target instanceof Element && target.closest("button, input, label, .v-input")) return;
  enabled.value = !enabled.value;
}
let active = true;

const selectablePresets = computed(() => presets.value.filter((p) => p.vendor !== "dummy" || props.provider?.vendor === "dummy"));
const primaryPresets = computed(() => selectablePresets.value.filter((p) => p.primary));
const otherPresets = computed(() => selectablePresets.value.filter((p) => !p.primary));
const vendorOptions = computed(() => [...primaryPresets.value, ...otherPresets.value].map((p) => ({
  label: p.name + (p.vendor ? `（${p.vendor}）` : ""),
  value: p.vendor,
})));

// 当前 vendor 的预设（vendor 一改，可选协议就跟着换）。
const curPreset = computed(() => presets.value.find((p) => p.vendor === vendor.value) ?? null);

// 自定义和本地渠道仍可指定地址，已有渠道也保留完整的连接设置。
const presetProtocol = computed(() => {
  const preset = curPreset.value;
  if (!isNew || !preset?.needs_key || !preset.base_url) return undefined;
  return preset.protocol_options.find((option) => option.protocol === "openai-response")
    ?? preset.protocol_options.find((option) => option.protocol === "openai-chat-completion")
    ?? preset.protocol_options.find((option) => option.protocol !== "systemone");
});
const connectionProtocol = computed(() => presetProtocol.value?.protocol ?? protocol.value);
const connectionBaseUrl = computed(() => presetProtocol.value ? "" : baseUrl.value.trim());

// protocolChoices：这条渠道能换成哪些协议（带中文名）。
//
// 两处来源合并：① 当前 vendor 的 `protocol_options`（后端按兼容矩阵给）；
// ② 这条渠道**自己正在用的**那条 —— 老配置里可能是手写的、或 vendor 换了而协议还留着。
// 不把 ② 补进来，下拉会在"暂时没选"的瞬间把用户手写的那条显示成空白，一保存就悄悄换掉协议。
const protocolChoices = computed<ProtocolOption[]>(() => {
  const list: ProtocolOption[] = [...(curPreset.value?.protocol_options ?? [])];
  if (!protocol.value) return list;
  if (list.some((option) => option.protocol === protocol.value)) return list;
  const known = (props.provider?.protocol_options ?? []).find((option) => option.protocol === protocol.value);
  return [...list, { protocol: protocol.value, label: known?.label ?? protocol.value, hint: "当前渠道正在用的接口（不在这个服务商的常见选项里）" }];
});

// protocolHint：选中那一条的一句人话 —— 下拉关起来之后，人只剩 id 可看。
const protocolSelectOptions = computed(() => [
  { label: "使用默认接口", value: "" },
  ...protocolChoices.value.map((option) => ({ label: option.label, value: option.protocol })),
]);
const protocolHint = computed(() =>
  protocolChoices.value.find((option) => option.protocol === protocol.value)?.hint ??
  "留空时使用该服务商的默认接口",
);

// effectiveBase：这一发真会打到哪儿 —— 端点留空时用预设的，所以"空"不等于"没有端点"。
// 从前这一格是空的、提示只是"空=预设端点"，人得自己去猜预设是哪条。
const effectiveBase = computed(() => {
  if (connectionBaseUrl.value) return connectionBaseUrl.value;
  const preset = curPreset.value?.base_url ?? props.provider?.base_url ?? "";
  return preset || "（这个服务商没有默认地址，需要自己填）";
});

// modelContext：模型列表里那格"上下文" —— 用户覆盖优先，没配过就显示上游报的。
function modelContext(m: ModelView): string {
  const n = m?.context_override ?? m?.context_length;
  return n == null ? "—" : formatTokens(n);
}

// vendorHint：选中的 vendor 的端点与"要不要密钥"，省得人再去别处查。
const vendorHint = computed(() => {
  const preset = curPreset.value;
  if (!preset) return "";
  const bits: string[] = [];
  if (preset.base_url) bits.push(`默认地址：${preset.base_url}`);
  if (presetProtocol.value) bits.push(`接口类型：${presetProtocol.value.label}`);
  bits.push(preset.needs_key ? "需要 API Key" : "不需要 API Key");
  return bits.join(" · ");
});

// pickVendor：新建时换 vendor 顺手跟着换 id —— **只在 id 还是"上回自动填的那个"时才动**。
//
// 这条判据是整段的关键：用户已经手打了 `我的渠道`，再改 vendor 就把它冲掉，那是抢方向盘。
// 判"是不是自动填的"用 `autoId` 记住上一次自动填进去的值（空 = 从没自动填过 ⇒ 用户填的）。
const autoId = ref("");
function pickVendor(next: string): void {
  if (isNew && vendor.value !== next) key.value = "";
  vendor.value = next;
  if (!isNew) return;
  const nextId = providerIdForNextVendor(pid.value, autoId.value, next);
  if (nextId !== pid.value.trim()) {
    pid.value = nextId;
    autoId.value = nextId;
  }
  const options = curPreset.value?.protocol_options ?? [];
  if (!presetProtocol.value && !options.some((option) => option.protocol === protocol.value)) protocol.value = "";
}
function onVendorChange(value: unknown): void {
  pickVendor(String(value ?? ""));
}
// 手打了 id 就不再当它是自动值（之后改 vendor 不该覆盖）。
function touchId(): void {
  if (pid.value === autoId.value) return;
  autoId.value = "";
}

async function load(): Promise<void> {
  if (loading.value) return;
  loading.value = true;
  loadError.value = "";
  try {
    const provider = props.provider;
    const [pres, credentials] = await Promise.all([
      api.providerPresets(),
      provider ? api.getProviderAPIKey(provider.id) : null,
    ]);
    if (!active) return;
    fillForm(pres ?? []);
    key.value = savedKey.value = credentials?.api_key ?? "";
    ready.value = true;
  } catch (e: unknown) {
    if (active) loadError.value = `载入失败：${e instanceof Error ? e.message : String(e)}`;
  } finally {
    loading.value = false;
  }
}

function fillForm(pres: PresetInfo[]): void {
  presets.value = pres;
  if (isNew) {
    const first = primaryPresets.value[0] ?? otherPresets.value[0];
    if (first) pickVendor(first.vendor);
    return;
  }
  const p = props.provider!;
  pid.value = p.id;
  alias.value = p.alias ?? "";
  savedProvider = p;
  savedDisabled.value = p.disabled === true;
  enabled.value = !savedDisabled.value;
  vendor.value = p.vendor ?? "";
  protocol.value = p.protocol ?? "";
  baseUrl.value = p.base_url ?? "";
  filter.value = p.model_filter ?? "";
  maxConcurrency.value = p.max_concurrency ?? 0;
  baseFilter.value = filter.value;
  models.value = p.models ?? [];
  customRules.value = p.model_define_rules ?? [];
  baseCustomRules.value = JSON.stringify(customRules.value);
}

async function save(source: "save" | "apply-rules" = "save"): Promise<void> {
  if (blocked.value) return;
  action.value = source;
  try {
    const disabled = !enabled.value;
    if (disabled && !savedDisabled.value && !isNew && props.ask && !(await props.ask(
      "停用此渠道？已导入的模型及其显示名、上下文等覆盖会被删除。渠道配置与历史会话会保留。",
      { destructive: true, action: "停用渠道" },
    ))) return;
    statusTab.value = source === "apply-rules" ? "models" : "upstream";
    const wanted = filter.value.trim();
    let savedID: string;
    if (isNew) {
      const id = pid.value.trim();
      if (!id) { status.value = "渠道标识不能为空"; return; }
      const body: CreateProviderRequest = {
        id,
        ...(props.newGroup ? { group_id: props.newGroup.id } : {}),
        ...(disabled ? { disabled } : {}),
        ...(alias.value.trim() ? { alias: alias.value.trim() } : {}),
        ...(vendor.value ? { vendor: vendor.value } : {}),
        ...(connectionProtocol.value ? { protocol: connectionProtocol.value } : {}),
        ...(connectionBaseUrl.value ? { base_url: connectionBaseUrl.value } : {}),
        ...(key.value ? { api_key: key.value } : {}),
        ...(wanted ? { model_filter: wanted } : {}),
        ...(Number(maxConcurrency.value) > 0 ? { max_concurrency: Number(maxConcurrency.value) } : {}),
        ...(customRules.value.length ? { model_define_rules: customRules.value } : {}),
      };
      await api.createProvider(body);
      savedID = id;
    } else {
      const p = savedProvider!;
      const nextID = pid.value.trim();
      if (!nextID) { status.value = "渠道标识不能为空"; return; }
      const body: UpdateProviderRequest = {};
      if (disabled !== savedDisabled.value) body.disabled = disabled;
      // 改名（2026-11-05 用户定）：只发改过的格 —— 没动就不带 new_id，
      // 免得每次保存都走一遍"配置 + 库"那两段写。
      if (nextID !== p.id) body.new_id = nextID;
      if (alias.value.trim() !== (p.alias ?? "")) body.alias = alias.value.trim();
      if (vendor.value !== (p.vendor ?? "")) body.vendor = vendor.value;
      if (protocol.value !== (p.protocol ?? "")) body.protocol = protocol.value;
      if (baseUrl.value.trim() !== (p.base_url ?? "")) body.base_url = baseUrl.value.trim();
      if (key.value !== savedKey.value) body.api_key = key.value;
      if (wanted !== baseFilter.value) body.model_filter = wanted;
      if (Number(maxConcurrency.value) !== Number(p.max_concurrency ?? 0)) {
        body.max_concurrency = Number(maxConcurrency.value) || 0;
      }
      if (JSON.stringify(customRules.value) !== baseCustomRules.value) {
        body.model_define_rules = customRules.value;
      }
      const updated = Object.keys(body).length ? await api.patchProvider(p.id, body) : p;
      savedProvider = updated;
      savedKey.value = key.value;
      savedID = updated.id;
    }
    baseFilter.value = wanted;
    baseCustomRules.value = JSON.stringify(customRules.value);
    savedDisabled.value = disabled;
    if (disabled) {
      models.value = [];
      status.value = "已保存：渠道已停用，不会刷新模型";
    } else {
      await reloadModels(savedID);
    }
    // 带上 id：父组件要拿它把 editProvider 换成新对象（改名之后旧 props 的 id 已经不存在，
    // 留在原地再点保存会 404）。新建那条照旧用返回的 id。
    // 停用时无需等待上游，立即通知模型选单移除该渠道的模型。
    if (active) emit("saved", savedID);
    if (active && isNew) emit("close");
  } catch (e: unknown) {
    status.value = `保存失败：${e instanceof Error ? e.message : String(e)}`;
  } finally {
    action.value = null;
  }
}

// reloadModels：按当前配置重拉该渠道的模型清单（「保存并刷新」的刷新半程）。
async function reloadModels(id: string): Promise<void> {
  // dummy 没有上游可拉：保存成功就够了，别报一条看起来像失败的刷新错误。
  if (vendor.value === "dummy") {
    status.value = "已保存（本地示例：不联网，没有模型可刷新）";
    return;
  }
  try {
    const view = await api.refreshProvider(id);
    if (!active) return;
    models.value = view?.models ?? [];
    status.value = `已保存并刷新：导入 ${modelCount.value} 个模型` +
      (baseFilter.value ? `（筛选：${baseFilter.value}）` : "");
  } catch (e: unknown) {
    status.value = `已保存，但刷新失败：${e instanceof Error ? e.message : String(e)}`;
  }
}

// testConnection：只拉一次 /models，**不保存、不落库**。测的是表单里此刻的值，
// 所以新建/改到一半也能先测；后端给 15 秒短上限。
async function testConnection(): Promise<void> {
  if (blocked.value) return;
  statusTab.value = "upstream";
  const id = pid.value.trim();
  if (!id) { status.value = "先填渠道 id 再测"; return; }
  action.value = "test";
  status.value = "测试中…（最多 15 秒）";
  try {
    const body: TestProviderRequest = {
      vendor: vendor.value,
      protocol: connectionProtocol.value,
      base_url: connectionBaseUrl.value,
      model_filter: filter.value.trim(),
    };
    if (key.value && key.value !== savedKey.value) body.api_key = key.value;
    const out = await api.testProvider(id, body);
    if (out?.ok) {
      status.value = `连接成功：${out.models} 个模型` +
        (out.filtered ? `（筛掉 ${out.filtered} 个）` : "") +
        (out.note ? ` · ${out.note}` : "");
    } else {
      status.value = `连接失败：${out?.error || "未知原因"}`;
    }
  } catch (e: unknown) {
    status.value = `测试失败：${e instanceof Error ? e.message : String(e)}`;
  } finally {
    action.value = null;
  }
}

async function clearKey(): Promise<void> {
  if (blocked.value) return;
  statusTab.value = "upstream";
  if (isNew) { key.value = ""; return; }
  action.value = "clear-key";
  try {
    savedProvider = await api.patchProvider(savedProvider!.id, { api_key: "" });
    savedKey.value = "";
    key.value = "";
    status.value = "密钥已清";
    if (active) emit("saved", savedProvider.id);
  } catch (e: unknown) { status.value = `清密钥失败：${e instanceof Error ? e.message : String(e)}`; }
  finally { action.value = null; }
}

onMounted(() => {
  void load();
});
onUnmounted(() => {
  active = false;
});
const rulesEditor = useTemplateRef<InstanceType<typeof ModelRulesEditor>>("rulesEditor");
function requestBack(): void {
  if (editingModel.value) { editingModel.value = null; return; }
  if (action.value) return;
  if (tab.value === "models" && rulesEditor.value?.cancelPendingEdit()) return;
  emit("close");
}
defineExpose({ requestBack });
function onModelSaved(updated: ModelView): void {
  models.value = models.value.map((item) => item.upstream_id === updated.upstream_id ? updated : item);
  editingModel.value = null;
  // 顶栏模型下拉读的是另一个口（/models）：显示名/图标改完要让它重拉。
  emit("model-saved");
}

function onCustomRulesSaved(rules: ModelRule[]): void {
  if (blocked.value) return;
  customRules.value = rules;
  // 渠道级规则属于 providers.json：跟着「保存渠道」一起落盘（新建时也一起创建）。
  void save("apply-rules");
}

</script>

<template>
  <!-- 二级页（2026-10-10 起不再是弹窗）：嵌在设置视图的 Provider tab 里，列表 ⇄ 详情就地切换。 -->
  <div class="detail-pane">
    <div class="panel-head">
      <SettingsBack :disabled="!!action" @back="emit('close')" />
      <span class="status">{{ editorTitle }}</span>
    </div>
    <RequestLoading v-if="loading" label="正在读取渠道设置…" />
    <div v-else-if="loadError" class="row">
      <span class="status" role="status">{{ loadError }}</span>
      <VBtn variant="text" size="small" type="button" @click="load">重新载入</VBtn>
    </div>
    <template v-else-if="ready">
    <VTabs v-model="tab" class="agent-tabs" density="compact" align-tabs="start">
      <VTab value="upstream" :disabled="!!action && tab !== 'upstream'">上游</VTab>
      <VTab value="models" :disabled="!!action && tab !== 'models'">模型配置</VTab>
    </VTabs>
    <VTabsWindow v-model="tab" class="agent-window">
    <VTabsWindowItem value="upstream">
    <h3>基本</h3>
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-vendor`">服务商</label><HelpTip v-if="vendorHint" label="服务商说明" :text="vendorHint" /></span>
      <VSelect :id="`${fieldId}-vendor`" :model-value="vendor" :items="vendorOptions" :disabled="blocked" item-title="label" item-value="value" density="compact" variant="outlined" hide-details @update:model-value="onVendorChange" />
    </div>
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-id`">渠道标识</label><HelpTip label="渠道标识说明" :text="isNew ? '标识用于配置文件和会话引用。切换服务商会更新自动生成的标识，并保留手填的标识。' : '改名会一起改掉已绑定这条渠道的会话和模型。已有同名渠道时无法改名。'" /></span>
      <VTextField :id="`${fieldId}-id`" v-model="pid" density="compact" variant="outlined" hide-details :readonly="blocked" placeholder="自动生成" @update:model-value="touchId" />
    </div>
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-alias`">显示别名</label><HelpTip label="显示别名说明" text="只影响渠道列表和模型选择器的显示，可以留空。" /></span>
      <VTextField :id="`${fieldId}-alias`" v-model="alias" density="compact" variant="outlined" hide-details :readonly="blocked" placeholder="可选" />
    </div>
    <template v-if="!presetProtocol">
      <div class="field provider-field">
        <span class="provider-field-label"><label :for="`${fieldId}-protocol`">接口类型</label><HelpTip label="接口类型说明" :text="protocolHint" /></span>
        <VSelect :id="`${fieldId}-protocol`" v-model="protocol" :items="protocolSelectOptions" :disabled="blocked" item-title="label" item-value="value" density="compact" variant="outlined" hide-details />
      </div>
      <div class="field provider-field">
        <span class="provider-field-label"><label :for="`${fieldId}-url`">接口地址</label><HelpTip label="接口地址说明" :text="`实际请求地址：${effectiveBase}`" /></span>
        <VTextField :id="`${fieldId}-url`" v-model="baseUrl" density="compact" variant="outlined" hide-details :readonly="blocked" :placeholder="effectiveBase" />
      </div>
    </template>
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-key`">API Key</label><HelpTip label="API Key 说明" :text="savedKey ? '可以直接复制。清空后保存会移除已配置的密钥。' : curPreset?.key_env ? `也可以在服务器上配置环境变量 ${curPreset.key_env}。` : '服务商无需密钥时可以留空。'" /></span>
      <VTextField :id="`${fieldId}-key`" v-model="key" density="compact" variant="outlined" hide-details :readonly="blocked" type="text" autocomplete="off" autocapitalize="none" :spellcheck="false" />
    </div>
    <div class="field provider-field provider-switch-field" :class="{ disabled: blocked }" @click="onSwitchRowClick">
      <span class="provider-field-label"><label :for="`${fieldId}-enabled`">启用渠道</label><HelpTip label="启用渠道说明" text="保存停用后会删除已导入的模型及其覆盖，并跳过后续刷新。渠道配置和密钥保留，重新启用后会重新导入模型。" /></span>
      <VSwitch :id="`${fieldId}-enabled`" v-model="enabled" color="primary" density="compact" hide-details :disabled="blocked" />
    </div>
    <h3>模型导入与并发</h3>
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-filter`">模型筛选</label><HelpTip label="模型筛选说明" text="用半角逗号分隔关键词。模型 ID 包含任意一个就会导入，不区分大小写。不支持通配符 *。留空时导入全部模型。" /></span>
      <VTextField :id="`${fieldId}-filter`" v-model="filter" density="compact" variant="outlined" hide-details :readonly="blocked" placeholder="例如 deepseek,mimo" />
    </div>
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-concurrency`">最大并发</label><HelpTip label="最大并发说明" text="同一渠道同时运行的请求数上限，0 表示不限。高级压缩还受作业自身的并发设置约束。" /></span>
      <VTextField :id="`${fieldId}-concurrency`" v-model="maxConcurrency" density="compact" variant="outlined" hide-details :readonly="blocked" type="number" min="0" />
    </div>
    <div class="row">
      <VBtn color="primary" variant="flat" size="small" type="button" :loading="action === 'save'" :disabled="blocked" @click="save()">{{ enabled ? "保存并刷新" : "保存并停用" }}</VBtn>
      <VBtn variant="text" size="small" type="button" :loading="action === 'test'" :disabled="blocked || !enabled || savedDisabled" @click="testConnection">测试连通性</VBtn>
      <HelpTip label="保存与测试说明" text="保存已启用的渠道会重新拉取模型。测试只读取一次模型列表，不会保存配置或改动已导入的模型。" />
      <VBtn color="error" variant="text" size="small" v-if="!isNew && (savedKey || key)" type="button" :loading="action === 'clear-key'" :disabled="blocked" @click="clearKey">清密钥</VBtn>
      <span v-if="statusTab === 'upstream'" class="status" role="status">{{ status }}</span>
    </div>
    </VTabsWindowItem>
    <VTabsWindowItem value="models">
    <!-- 模型列表（2026-11-02 用户定）：渠道详情里要看得见「这个渠道导入了哪些模型」。
         2026-11-07：每行可编辑模型自己的用户列（显示名 / 上下文 / 参数）。 -->
    <h3>模型（{{ modelCount }}）</h3>
    <p class="hint">这个渠道从上游导入的模型；点「编辑」改显示名、上下文覆盖或采样参数。</p>
    <div v-if="isNew || !modelCount" class="status">
      {{ savedDisabled ? "渠道已停用，启用并保存后会重新导入模型。" : isNew ? "新建渠道保存并刷新后，导入的模型会出现在这里。" : "还没有导入模型 —— 点「保存并刷新」试试。" }}
    </div>
    <div v-else class="provider-models">
      <VTable class="plist">
        <thead><tr><th>模型</th><th>上下文</th><th></th></tr></thead>
        <tbody><tr v-for="m in models" :key="m.upstream_id">
          <td :title="m.display_name || m.name || m.upstream_id">
            <span class="model-name-line"><ModelIcon :icon="m.icon" :brand="m.brand" />{{ m.name || m.upstream_id }}</span>
            <div class="model-upstream" :title="m.upstream_id">{{ m.upstream_id }}<template v-if="m.matched_rules?.length"> · {{ m.matched_rules.join(" / ") }}</template></div>
          </td>
          <td>{{ modelContext(m) }}</td>
          <td class="ops"><VBtn variant="text" size="small" type="button" :disabled="blocked" @click="editingModel = m">编辑</VBtn></td>
        </tr></tbody>
      </VTable>
    </div>
    <ModelRulesEditor scope="provider" ref="rulesEditor" :rules="customRules" :protocols="protocolChoices" :blocked="blocked" :applying="action === 'apply-rules'" @save="onCustomRulesSaved" />
    <p v-if="statusTab === 'models' && status" class="status" role="status">{{ status }}</p>
    <ModelEditor
      v-if="editingModel"
      :provider="pid"
      :model="editingModel"
      @close="editingModel = null"
      @saved="onModelSaved"
    />
    </VTabsWindowItem>
    </VTabsWindow>
    </template>
  </div>
</template>

<style scoped>
.field.provider-field {
  grid-template-columns: 7em minmax(0, 1fr);
}
.provider-field-label {
  display: flex;
  align-items: center;
  white-space: nowrap;
}
.provider-field > :deep(.v-input) {
  min-width: 0;
}
.provider-switch-field { cursor: pointer; }
.provider-switch-field.disabled { cursor: default; }
.provider-switch-field > :deep(.v-input) { justify-self: start; width: auto; }
</style>
