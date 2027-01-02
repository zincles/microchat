<script setup lang="ts">
// Provider 编辑器（设置视图 Provider tab 内的二级页，列表 ⇄ 详情就地切换）：新建 / 改 vendor/protocol/端点/key。
// 无渠道快照时新建。编辑时单独读取已保存的密钥，保存只发改动字段。
// 内置刷新模型列表 + 刷路由（编辑时直接点，不用退回一级）。
import { VBtn, VCombobox, VSwitch, VTextField, VSelect, VTable, VTab, VTabs, VTabsWindow, VTabsWindowItem } from "vuetify/components";
import { ref, shallowRef, computed, watch, onMounted, onUnmounted, useId, useTemplateRef } from "vue";
import { sharedApi } from "../utils/prefs.ts";
import { formatTokens, providerDisplayName, providerIdForNextVendor, providerProbeMessage } from "../utils/format.ts";
import { matchingModelLabel } from "../utils/providerDirectory.ts";
import HelpTip from "./HelpTip.vue";
import ModelEditor from "./ModelEditor.vue";
import ModelIcon from "./ModelIcon.vue";
import ProviderMark from "./ProviderMark.vue";
import ModelRulesEditor from "./ModelRulesEditor.vue";
import RequestLoading from "./RequestLoading.vue";
import SettingsBack from "./SettingsBack.vue";
import type { ConfirmOptions } from "../types/app.ts";
import type {
  CreateProviderRequest,
  DiscoveredProviderModel,
  ModelListItem,
  ModelRule,
  ModelView,
  PresetInfo,
  ProtocolOption,
  ProviderGroup,
  ProviderView,
  ProviderStrategy,
  StrategyCandidate,
  TestProviderRequest,
  UpdateProviderRequest,
} from "../api/types.ts";

const props = withDefaults(defineProps<{
  provider?: ProviderView | null;
  providers: ProviderView[];
  newGroup?: ProviderGroup;
  initialModelQuery?: string;
  visible?: boolean;
  ask?: ((text: string, options?: ConfirmOptions) => Promise<boolean>) | null;
}>(), { provider: null, ask: null, visible: true });
const emit = defineEmits<{ close: []; saved: [id: string]; "model-saved": [] }>();

const api = sharedApi();

const fieldId = useId();
const isNew = !props.provider;
const choosing = shallowRef(isNew);
const advanced = shallowRef(false);
const presetSearch = shallowRef("");
const savedProvider = shallowRef(props.provider);
const editorTitle = computed(() => {
  if (isNew) return props.newGroup ? `在「${props.newGroup.name}」中新建渠道` : "新建渠道";
  return providerDisplayName(savedProvider.value);
});
const pid = ref("");
// alias：渠道在界面上的显示别名（空 = 沿用 name / id 的旧回退）。
// 它**只影响显示** —— id 仍是会话 / 模型 / 路由引用的键，改名才走 new_id 那条路。
const alias = ref("");
const enabled = shallowRef(true);
const savedDisabled = shallowRef(false);
const vendor = ref("");
const protocol = ref("");
const baseUrl = ref("");
const hiddenInPicker = ref(false);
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
const discoveredModels = shallowRef<DiscoveredProviderModel[] | null>(null);
const previewGroups = computed(() => {
  if (!discoveredModels.value) return [];
  const incoming = new Map<string, DiscoveredProviderModel>();
  for (const model of discoveredModels.value) incoming.set(model.id, model);
  const kept: DiscoveredProviderModel[] = [];
  const removed: DiscoveredProviderModel[] = [];
  for (const model of models.value) {
    const match = incoming.get(model.upstream_id);
    if (match) {
      kept.push(model.display_name ? { ...match, name: model.display_name } : match);
      incoming.delete(model.upstream_id);
    } else {
      removed.push({ id: model.upstream_id, name: model.name, owned_by: model.owned_by ?? undefined });
    }
  }
  return [
    { title: "预计移除", rows: removed, open: true, note: "这些模型已设置的显示名、上下文和参数也会随刷新移除。" },
    { title: "预计新增", rows: [...incoming.values()], open: true },
    { title: "保留", rows: kept, open: !removed.length && !incoming.size },
  ].filter(group => group.rows.length);
});
// 策略组：一个虚拟模型 + 按优先级排列的真实候选。
const isStrategy = computed(() => vendor.value === "strategy");
const strategyModel = ref("");
const strategyCandidates = ref<StrategyCandidate[]>([]);
const strategyProviders = shallowRef<ProviderView[]>([]);
const strategyModels = shallowRef<ModelListItem[]>([]);
const baseStrategy = ref("");

const strategyProviderOptions = computed(() => strategyProviders.value
  .filter((p) => p.id !== pid.value.trim() && p.vendor !== "strategy" && p.vendor !== "dummy")
  .map((p) => ({
    value: p.id,
    title: (p.alias || p.name || p.vendor_name || p.id) + (p.disabled ? "（已停用）" : "") + ` (${p.id})`,
  })));

function strategyModelOptions(provider: string): Array<{ title: string; value: string }> {
  return strategyModels.value
    .filter((m) => m.provider === provider && !m.image_family)
    .map((m) => ({ title: m.name || m.upstream_id, value: m.upstream_id }));
}

async function loadStrategyChoices(): Promise<void> {
  try {
    const [providers, allModels] = await Promise.all([api.providers(), api.models(true)]);
    if (!active) return;
    strategyProviders.value = providers ?? [];
    strategyModels.value = allModels ?? [];
  } catch (e: unknown) {
    if (active) status.value = `读取候选渠道失败：${e instanceof Error ? e.message : String(e)}`;
  }
}

// VCombobox 在选到对象项时可能把整个项交给 v-model（而不是 item-value）。
// 策略组只认字符串，统一在这里收口，避免保存时报 model.trim is not a function。
function choiceText(value: unknown): string {
  if (typeof value === "string") return value;
  if (typeof value === "number") return String(value);
  if (value && typeof value === "object") {
    const item = value as Record<string, unknown>;
    const raw = item.value ?? item.title;
    if (typeof raw === "string") return raw;
  }
  return "";
}

function addStrategyCandidate(): void {
  const provider = choiceText(strategyProviderOptions.value[0]?.value);
  const model = choiceText(strategyModelOptions(provider)[0]?.value);
  strategyCandidates.value.push({ provider, model });
}

function removeStrategyCandidate(index: number): void {
  strategyCandidates.value.splice(index, 1);
}

function moveStrategyCandidate(index: number, delta: number): void {
  const target = index + delta;
  if (target < 0 || target >= strategyCandidates.value.length) return;
  const [item] = strategyCandidates.value.splice(index, 1);
  strategyCandidates.value.splice(target, 0, item);
}

function setStrategyCandidateProvider(index: number, value: unknown): void {
  const candidate = strategyCandidates.value[index];
  if (!candidate) return;
  candidate.provider = choiceText(value);
  const options = strategyModelOptions(candidate.provider);
  if (!options.some((item) => item.value === candidate.model)) candidate.model = options[0]?.value ?? "";
}

function setStrategyCandidateModel(index: number, value: unknown): void {
  const candidate = strategyCandidates.value[index];
  if (candidate) candidate.model = choiceText(value);
}

function strategyPayload(): ProviderStrategy | null {
  if (!isStrategy.value) return null;
  return {
    model: strategyModel.value.trim(),
    candidates: strategyCandidates.value.map((candidate) => ({
      provider: choiceText(candidate.provider).trim(),
      model: choiceText(candidate.model).trim(),
    })),
  };
}
const editingModel = ref<ModelView | null>(null);
watch(() => props.visible, (visible) => {
  if (!visible) editingModel.value = null;
});
// 当前渠道自己的规则；全局规则在「设置 → 渠道 → 全局模型规则」那一页。
const customRules = ref<ModelRule[]>([]);
const baseCustomRules = ref("[]");
// 渠道详情分两页：上游（服务商/端点/密钥）与模型配置（模型清单 + 规则）。
const tab = ref<"upstream" | "models">(props.initialModelQuery === undefined ? "upstream" : "models");
const modelCount = computed(() => models.value.length);
const modelSearch = shallowRef(props.initialModelQuery ?? "");
const modelKind = shallowRef("全部");
const visibleModels = computed(() => {
  const q = (modelSearch.value ?? "").trim().toLowerCase();
  if (!q && modelKind.value === "全部") return models.value;
  return models.value.filter(m => {
    if (modelKind.value === "生图" && !m.image_family) return false;
    if (modelKind.value === "对话" && m.image_family) return false;
    if (modelKind.value === "可调推理" && !m.thinking_levels?.length) return false;
    if (modelKind.value === "工具" && !m.server_tools?.length && !m.local_tools?.length) return false;
    return !q || !!matchingModelLabel(m, q);
  });
});
const presets = ref<PresetInfo[]>([]);
const status = ref("");
const statusTab = shallowRef<"upstream" | "models">("upstream");
const loading = shallowRef(false);
const ready = shallowRef(false);
const loadError = shallowRef("");
const action = shallowRef<"save" | "apply-rules" | "test" | "discover" | "clear-key" | null>(null);
const blocked = computed(() => !ready.value || !!action.value || !!editingModel.value);
function onSwitchRowClick(event: MouseEvent): void {
  if (blocked.value) return;
  const target = event.target;
  if (target instanceof Element && target.closest("button, input, label, .v-input")) return;
  enabled.value = !enabled.value;
}

function onHiddenRowClick(event: MouseEvent): void {
  if (blocked.value) return;
  const target = event.target;
  if (target instanceof Element && target.closest("button, input, label, .v-input")) return;
  hiddenInPicker.value = !hiddenInPicker.value;
}
let active = true;

const selectablePresets = computed(() => presets.value.filter((p) => p.vendor !== "dummy" || props.provider?.vendor === "dummy"));
const primaryPresets = computed(() => selectablePresets.value.filter((p) => p.primary));
const otherPresets = computed(() => selectablePresets.value.filter((p) => !p.primary));
const vendorOptions = computed(() => [...primaryPresets.value, ...otherPresets.value].map((p) => ({
  label: p.name + (p.vendor ? `（${p.vendor}）` : ""),
  value: p.vendor,
})));

const presetGroups = computed(() => {
  const q = (presetSearch.value ?? "").trim().toLowerCase();
  const matches = selectablePresets.value.filter(p => `${p.name} ${p.vendor}`.toLowerCase().includes(q));
  return [
    { title: "服务商", items: matches.filter(p => p.needs_key && p.base_url && p.vendor !== "strategy") },
    { title: "自定义与本地服务", items: matches.filter(p => (!p.needs_key || !p.base_url) && p.vendor !== "strategy") },
    { title: "组合已有渠道", items: matches.filter(p => p.vendor === "strategy") },
  ].filter(group => group.items.length);
});

function choosePreset(next: string) {
  if (vendor.value !== next) {
    baseUrl.value = protocol.value = status.value = "";
    pickVendor(next);
  }
  choosing.value = false;
}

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

watch([pid, vendor, connectionProtocol, connectionBaseUrl, key, filter, enabled], () => {
  discoveredModels.value = null;
  status.value = "";
}, { flush: "sync" });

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
  if (preset.vendor === "strategy") return "策略组把多个渠道 + 模型映射成一个虚拟模型；按候选顺序尝试，失败自动回退。";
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
  if (next === "strategy") void loadStrategyChoices();
  if (!isNew) return;
  let nextId = providerIdForNextVendor(pid.value, autoId.value, next);
  if (!pid.value.trim() || pid.value === autoId.value) {
    const taken = new Set(props.providers.map(p => p.id));
    for (let n = 2; taken.has(nextId); n++) nextId = `${next}-${n}`;
  }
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
  if (isNew) return;
  const p = props.provider!;
  pid.value = p.id;
  alias.value = p.alias ?? "";
  savedProvider.value = p;
  savedDisabled.value = p.disabled === true;
  enabled.value = !savedDisabled.value;
  vendor.value = p.vendor ?? "";
  protocol.value = p.protocol ?? "";
  baseUrl.value = p.base_url ?? "";
  hiddenInPicker.value = !!p.hidden_in_picker;
  filter.value = p.model_filter ?? "";
  maxConcurrency.value = p.max_concurrency ?? 0;
  baseFilter.value = filter.value;
  models.value = p.models ?? [];
  customRules.value = p.model_define_rules ?? [];
  baseCustomRules.value = JSON.stringify(customRules.value);
  strategyModel.value = p.strategy?.model ?? "";
  strategyCandidates.value = (p.strategy?.candidates ?? []).map((candidate) => ({
    provider: choiceText(candidate.provider),
    model: choiceText(candidate.model),
  }));
  baseStrategy.value = JSON.stringify(p.strategy ?? null);
  if (p.vendor === "strategy") void loadStrategyChoices();
}

function formProviderID(): string {
  const id = pid.value.trim();
  if (id && (id === savedProvider.value?.id || !props.providers.some(provider => provider.id === id))) return id;
  advanced.value = true;
  status.value = id ? "渠道标识已存在，请更换标识" : "渠道标识不能为空";
  return "";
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
    const nextID = formProviderID();
    if (!nextID) return;
    if (isStrategy.value) {
      if (!strategyModel.value.trim()) { status.value = "策略组需要虚拟模型 ID"; return; }
      if (!strategyCandidates.value.length) { status.value = "策略组至少需要一个候选渠道"; return; }
      if (strategyCandidates.value.some((candidate) => !choiceText(candidate.provider).trim() || !choiceText(candidate.model).trim())) {
        status.value = "候选渠道和模型都不能为空";
        return;
      }
    }
    const strategy = strategyPayload();
    let savedID: string;
    if (isNew) {
      const body: CreateProviderRequest = {
        id: nextID,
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
        hidden_in_picker: hiddenInPicker.value,
        ...(strategy ? { strategy } : {}),
      };
      await api.createProvider(body);
      savedID = nextID;
    } else {
      const p = savedProvider.value!;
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
      if (strategy && JSON.stringify(strategy) !== baseStrategy.value) {
        body.strategy = strategy;
      }
      if (hiddenInPicker.value !== !!p.hidden_in_picker) {
        body.hidden_in_picker = hiddenInPicker.value;
      }
      const updated = Object.keys(body).length ? await api.patchProvider(p.id, body) : p;
      savedProvider.value = updated;
      savedKey.value = key.value;
      savedID = updated.id;
    }
    discoveredModels.value = null;
    baseFilter.value = wanted;
    baseCustomRules.value = JSON.stringify(customRules.value);
    baseStrategy.value = JSON.stringify(strategy ?? null);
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

async function probeProvider(mode: "discover" | "test"): Promise<void> {
  if (blocked.value) return;
  statusTab.value = "upstream";
  discoveredModels.value = null;
  const id = formProviderID();
  if (!id) return;
  action.value = mode;
  const discovering = mode === "discover";
  const failure = discovering ? "获取模型失败" : "连接失败";
  status.value = discovering ? "正在获取上游模型…" : "测试中…（最多 15 秒）";
  try {
    const body: TestProviderRequest = {
      vendor: vendor.value,
      protocol: connectionProtocol.value,
      base_url: connectionBaseUrl.value,
      model_filter: filter.value.trim(),
    };
    if (key.value && key.value !== savedKey.value) body.api_key = key.value;
    // 改名尚未保存时，用原标识读取该渠道的凭据和连接配置。
    const result = await api.testProvider(savedProvider.value?.id ?? id, body);
    if (!active) return;
    status.value = providerProbeMessage(result, mode);
    if (discovering && result.ok && !result.note && (result.discovered || result.models === 0)) {
      discoveredModels.value = result.discovered ?? [];
    }
  } catch (e: unknown) {
    if (active) status.value = `${failure}：${e instanceof Error ? e.message : String(e)}`;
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
    savedProvider.value = await api.patchProvider(savedProvider.value!.id, { api_key: "" });
    savedKey.value = "";
    key.value = "";
    status.value = "密钥已清";
    if (active) emit("saved", savedProvider.value.id);
  } catch (e: unknown) { status.value = `清密钥失败：${e instanceof Error ? e.message : String(e)}`; }
  finally { action.value = null; }
}

const backButton = useTemplateRef<InstanceType<typeof SettingsBack>>("backButton");
onMounted(() => {
  if (props.visible) backButton.value?.$el.focus({ preventScroll: true });
  void load();
});
onUnmounted(() => {
  active = false;
});
const rulesEditor = useTemplateRef<InstanceType<typeof ModelRulesEditor>>("rulesEditor");
function requestBack(): void {
  if (editingModel.value) { editingModel.value = null; return; }
  if (action.value) return;
  if (isNew && !choosing.value) { choosing.value = true; return; }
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
    <div class="panel-head" :class="{ 'preset-heading': ready && choosing }">
      <SettingsBack ref="backButton" :disabled="!!action"
        :label="isNew ? (choosing ? '取消新建' : '返回服务商选择') : undefined" @back="requestBack" />
      <template v-if="ready && choosing">
        <h2>{{ editorTitle }}</h2>
        <VTextField v-model="presetSearch" label="搜索服务商" clearable hide-details density="compact" variant="outlined" />
      </template>
      <div v-else class="provider-heading">
        <ProviderMark v-if="savedProvider" :vendor="savedProvider.vendor" :name="savedProvider.vendor_name" />
        <div>
          <h2>{{ editorTitle }}</h2>
          <div v-if="savedProvider" class="provider-meta">
            <code v-if="savedProvider.id !== editorTitle">{{ savedProvider.id }}</code>
            <span v-if="savedProvider.group?.name">{{ savedProvider.group.name }}</span>
            <span>{{ ready ? modelCount : savedProvider.models?.length ?? 0 }} 个模型</span>
          </div>
        </div>
      </div>
    </div>
    <RequestLoading v-if="loading" label="正在读取渠道设置…" />
    <div v-else-if="loadError" class="row">
      <span class="status" role="status">{{ loadError }}</span>
      <VBtn variant="text" size="small" type="button" @click="load">重新载入</VBtn>
    </div>
    <div v-else-if="ready && choosing" class="preset-picker">
      <section v-for="group in presetGroups" :key="group.title">
        <h3>{{ group.title }}</h3>
        <div class="preset-grid">
          <VBtn v-for="preset in group.items" :key="preset.vendor" variant="outlined" class="preset-choice" @click="choosePreset(preset.vendor)">
            <ProviderMark :vendor="preset.vendor" :name="preset.name" />
            <span>{{ preset.name }}</span>
            <span class="preset-arrow" aria-hidden="true">›</span>
          </VBtn>
        </div>
      </section>
      <p v-if="!presetGroups.length" class="manage-empty">没有匹配的服务商，请清除搜索或改用自定义接口。</p>
    </div>
    <template v-else-if="ready">
    <div v-if="isNew" class="preset-summary">
      <ProviderMark :vendor="vendor" :name="curPreset?.name" />
      <div><strong>{{ curPreset?.name }}</strong><div class="hint">{{ vendorHint }}</div></div>
      <VBtn variant="text" :disabled="blocked" @click="choosing = true">更换</VBtn>
    </div>
    <VTabs v-else v-model="tab" class="agent-tabs" density="compact" align-tabs="start">
      <VTab value="upstream" :disabled="!!action && tab !== 'upstream'">连接设置</VTab>
      <VTab value="models" :disabled="!!action && tab !== 'models'">模型配置</VTab>
    </VTabs>
    <VTabsWindow v-model="tab" class="agent-window">
    <VTabsWindowItem value="upstream">
    <template v-if="!isNew">
    <h3>基本</h3>
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-vendor`">服务商</label><HelpTip v-if="vendorHint" label="服务商说明" :text="vendorHint" /></span>
      <VSelect :id="`${fieldId}-vendor`" :model-value="vendor" :items="vendorOptions" :disabled="blocked" item-title="label" item-value="value" density="compact" variant="outlined" hide-details @update:model-value="onVendorChange" />
    </div>
    </template>
    <template v-if="isStrategy">
      <h3>策略组</h3>
      <div class="field provider-field">
        <span class="provider-field-label"><label :for="`${fieldId}-strategy-model`">虚拟模型 ID</label><HelpTip label="虚拟模型说明" text="用户在模型选择器里看到的模型 ID。调用它时，后端按候选顺序选择真实渠道；不会把这个 ID 直接发给上游。" /></span>
        <VTextField :id="`${fieldId}-strategy-model`" v-model="strategyModel" density="compact" variant="outlined" hide-details :readonly="blocked" placeholder="例如 gpt-6.3" />
      </div>
      <div class="strategy-candidates">
        <div class="strategy-candidate-label">
          <span>候选渠道（从上到下尝试）</span>
          <HelpTip label="策略组候选说明" text="前一个候选失败（鉴权、限流、网络、服务端错误或空回复）时自动尝试下一个；全部失败才向用户报错。候选必须使用同一种接口协议。" />
        </div>
        <div v-for="(candidate, index) in strategyCandidates" :key="index" class="strategy-candidate">
          <VSelect :model-value="candidate.provider" :items="strategyProviderOptions" item-title="title" item-value="value"
            :disabled="blocked" density="compact" variant="outlined" hide-details label="渠道"
            @update:model-value="setStrategyCandidateProvider(index, $event)" />
          <VCombobox :model-value="candidate.model" :items="strategyModelOptions(candidate.provider)" item-title="title" item-value="value"
            :disabled="blocked" density="compact" variant="outlined" hide-details label="模型" placeholder="可输入模型 ID"
            @update:model-value="setStrategyCandidateModel(index, $event)" />
          <div class="strategy-candidate-ops">
            <VBtn variant="text" size="small" :disabled="blocked || index === 0" @click="moveStrategyCandidate(index, -1)">上移</VBtn>
            <VBtn variant="text" size="small" :disabled="blocked || index === strategyCandidates.length - 1" @click="moveStrategyCandidate(index, 1)">下移</VBtn>
            <VBtn variant="text" size="small" color="error" :disabled="blocked" @click="removeStrategyCandidate(index)">移除</VBtn>
          </div>
        </div>
        <VBtn variant="tonal" size="small" :disabled="blocked" @click="addStrategyCandidate">添加候选渠道</VBtn>
      </div>
    </template>
    <template v-else>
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
    </template>
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-alias`">显示别名</label><HelpTip label="显示别名说明" text="只影响渠道列表和模型选择器的显示，可以留空。" /></span>
      <VTextField :id="`${fieldId}-alias`" v-model="alias" density="compact" variant="outlined" hide-details :readonly="blocked" placeholder="可选" />
    </div>
    <div class="field provider-field provider-switch-field" :class="{ disabled: blocked }" @click="onSwitchRowClick">
      <span class="provider-field-label"><label :for="`${fieldId}-enabled`">启用渠道</label><HelpTip label="启用渠道说明" text="保存停用后会删除已导入的模型及其覆盖，并跳过后续刷新。渠道配置和密钥保留，重新启用后会重新导入模型。" /></span>
      <VSwitch :id="`${fieldId}-enabled`" v-model="enabled" color="primary" density="compact" hide-details :disabled="blocked" />
    </div>
    <div class="connection-actions">
      <VBtn color="primary" variant="flat" size="small" type="button" :loading="action === 'save'" :disabled="blocked" @click="save()">{{ isStrategy ? "保存策略组" : !enabled ? "保存并停用" : isNew ? "添加并获取模型" : "保存并刷新" }}</VBtn>
      <VBtn v-if="!isStrategy" variant="tonal" size="small" type="button" :loading="action === 'discover'" :disabled="blocked || !enabled || savedDisabled" @click="probeProvider('discover')">预览模型列表</VBtn>
      <VBtn v-if="!isStrategy" variant="text" size="small" type="button" :loading="action === 'test'" :disabled="blocked || !enabled || savedDisabled" @click="probeProvider('test')">测试连通性</VBtn>
      <HelpTip v-if="!isStrategy" label="保存与测试说明" text="保存已启用的渠道会重新拉取模型。测试只读取一次模型列表，不会保存配置或改动已导入的模型。" />
      <HelpTip v-else label="策略组保存说明" text="保存后会生成一个虚拟模型；模型选择器里选它，调用时按候选顺序回退。" />
      <span v-if="statusTab === 'upstream'" class="status" role="status">{{ status }}</span>
    </div>
    <VBtn variant="text" :aria-expanded="advanced" :aria-controls="`${fieldId}-advanced`" @click="advanced = !advanced">{{ advanced ? '收起高级设置' : '高级设置' }}</VBtn>
    <div v-show="advanced" :id="`${fieldId}-advanced`">
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-id`">渠道标识</label><HelpTip label="渠道标识说明" :text="isNew ? '用于配置文件和会话引用。' : '改名会一起改掉已绑定这条渠道的会话和模型。已有同名渠道时无法改名。'" /></span>
      <VTextField :id="`${fieldId}-id`" v-model="pid" density="compact" variant="outlined" hide-details :readonly="blocked" placeholder="自动生成" @update:model-value="touchId" />
    </div>
    <div class="field provider-field provider-switch-field" :class="{ disabled: blocked }" @click="onHiddenRowClick">
      <span class="provider-field-label"><label :for="`${fieldId}-hidden-picker`">在模型选择器中隐藏</label><HelpTip label="隐藏说明" text="只影响模型选择器（GET /models）；设置里的渠道与模型仍然可见，策略组也仍可引用这些模型。适合把已经收进策略组的重复渠道藏起来。" /></span>
      <VSwitch :id="`${fieldId}-hidden-picker`" v-model="hiddenInPicker" color="primary" density="compact" hide-details :disabled="blocked" />
    </div>
    <template v-if="!isStrategy">
    <h3>模型导入与并发</h3>
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-filter`">模型筛选</label><HelpTip label="模型筛选说明" text="用半角逗号分隔关键词。模型 ID 包含任意一个就会导入，不区分大小写。不支持通配符 *。留空时导入全部模型。" /></span>
      <VTextField :id="`${fieldId}-filter`" v-model="filter" density="compact" variant="outlined" hide-details :readonly="blocked" placeholder="例如 deepseek,mimo" />
    </div>
    <div class="field provider-field">
      <span class="provider-field-label"><label :for="`${fieldId}-concurrency`">最大并发</label><HelpTip label="最大并发说明" text="同一渠道同时运行的请求数上限，0 表示不限。高级压缩还受作业自身的并发设置约束。" /></span>
      <VTextField :id="`${fieldId}-concurrency`" v-model="maxConcurrency" density="compact" variant="outlined" hide-details :readonly="blocked" type="number" min="0" />
    </div>
    </template>
      <VBtn color="error" variant="text" size="small" v-if="!isStrategy && !isNew && (savedKey || key)" type="button" :loading="action === 'clear-key'" :disabled="blocked" @click="clearKey">清密钥</VBtn>
    </div>
    <section v-if="discoveredModels" class="discovered-preview" aria-label="上游发现的模型">
      <h3>模型导入预览</h3>
      <p class="hint">只读预览，尚未写入。保存时会重新获取模型列表。</p>
      <details v-for="group in previewGroups" :key="group.title" :open="group.open">
        <summary>{{ group.title }}（{{ group.rows.length }}）</summary>
        <p v-if="group.note" class="hint">{{ group.note }}</p>
        <div class="discovered-rows">
          <div v-for="model in group.rows" :key="model.id" class="discovered-row">
            <span><strong>{{ model.name || model.id }}</strong><code>{{ model.id }}</code></span>
            <span v-if="model.owned_by" class="hint">{{ model.owned_by }}</span>
          </div>
        </div>
      </details>
      <p v-if="!previewGroups.length" class="manage-empty">当前没有待导入或移除的模型</p>
    </section>
    </VTabsWindowItem>
    <VTabsWindowItem v-if="!isNew" value="models">
    <!-- 模型列表（2026-11-02 用户定）：渠道详情里要看得见「这个渠道导入了哪些模型」。
         2026-11-07：每行可编辑模型自己的用户列（显示名 / 上下文 / 参数）。 -->
    <h3>模型（{{ modelCount }}）</h3>
    <div v-if="!modelCount" class="status">
      {{ savedDisabled ? "渠道已停用，启用并保存后会重新导入模型。" : "还没有导入模型，请在连接设置中保存并刷新。" }}
    </div>
    <template v-else>
    <div class="model-filters">
      <VTextField v-model="modelSearch" label="搜索名称、模型 ID 或品牌" density="compact" variant="outlined" clearable hide-details />
      <VSelect v-model="modelKind" label="类型与能力" :items="['全部', '对话', '生图', '可调推理', '工具']" density="compact" variant="outlined" hide-details />
    </div>
    <p class="hint" role="status">{{ visibleModels.length ? `显示 ${visibleModels.length} 个模型` : '没有匹配的模型' }} · 仅筛选当前列表，不修改导入设置</p>
    <div v-if="visibleModels.length" class="provider-models">
      <VTable class="plist">
        <thead><tr><th>模型</th><th>上下文</th><th></th></tr></thead>
        <tbody><tr v-for="m in visibleModels" :key="m.upstream_id">
          <td :title="m.display_name || m.name || m.upstream_id">
            <span class="model-name-line"><ModelIcon :icon="m.icon" :brand="m.brand" />{{ m.name || m.upstream_id }}</span>
            <div class="model-upstream" :title="m.upstream_id">{{ m.upstream_id }}</div>
            <div class="manage-meta">
              <span v-if="m.image_family">生图</span>
              <span v-if="m.thinking_levels?.length">可调推理</span>
              <span v-if="m.server_tools?.length || m.local_tools?.length">工具</span>
              <span v-if="m.matched_rules?.length">{{ m.matched_rules.join(" / ") }}</span>
            </div>
          </td>
          <td>{{ modelContext(m) }}</td>
          <td class="ops"><VBtn variant="text" size="small" type="button" :disabled="blocked" @click="editingModel = m">编辑</VBtn></td>
        </tr></tbody>
      </VTable>
    </div>
    </template>
    <details class="settings-disclosure">
      <summary>渠道模型规则</summary>
      <ModelRulesEditor scope="provider" ref="rulesEditor" :rules="customRules" :protocols="protocolChoices" :blocked="blocked" :applying="action === 'apply-rules'" @save="onCustomRulesSaved" />
    </details>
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
    <section v-if="tab === 'upstream' && !isNew && modelCount" class="imported-model-preview" aria-label="已导入模型">
      <h3>已添加模型（{{ modelCount }}）</h3>
      <div class="discovered-rows">
        <div v-for="model in models" :key="model.upstream_id" class="discovered-row">
          <span><strong>{{ model.name || model.upstream_id }}</strong><code>{{ model.upstream_id }}</code></span>
          <span class="hint">{{ modelContext(model) }}</span>
        </div>
      </div>
    </section>
    </template>
  </div>
</template>

<style scoped>
.discovered-preview, .imported-model-preview { margin-block-start: calc(2 * var(--chat-space)); }
.discovered-rows { max-height: 24em; overflow-y: auto; overscroll-behavior: contain; }
.discovered-row { display: flex; align-items: baseline; justify-content: space-between; gap: var(--chat-space); padding: 0.55em 0.25em; border-top: 1px solid var(--md-outline-variant); overflow-wrap: anywhere; }
.discovered-row > span:first-child { display: grid; min-width: 0; gap: 0.15em; }
.discovered-row code { color: var(--md-on-surface-variant); }
.discovered-preview summary { cursor: pointer; padding-block: var(--chat-space); font-weight: 500; }
.model-filters { display: grid; grid-template-columns: minmax(0, 1fr) 10em; gap: var(--chat-space); margin-block: var(--chat-space); }
@media (max-width: 480px) { .model-filters { grid-template-columns: minmax(0, 1fr); } }
.panel-head.preset-heading { display: grid; grid-template-columns: minmax(0, 1fr) minmax(12em, 40%); gap: .75em 1em; align-items: center; padding-block: .75em 1.25em; }
.preset-heading > :first-child { grid-column: 1 / -1; justify-self: start; }
.preset-heading h2 { margin: 0; font-size: 1.5em; line-height: 1.25; }
.preset-picker { container-type: inline-size; }
.preset-picker section { display: grid; grid-template-columns: 9em minmax(0, 1fr); gap: 1em; padding-block: 1em; border-top: 1px solid var(--md-outline-variant); }
.preset-picker section h3 { margin: .85em 0 0; align-self: start; font-size: .95em; color: var(--md-on-surface-variant); }
.preset-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); column-gap: 1em; }
#settings-view .preset-grid .preset-choice.v-btn {
  justify-content: stretch;
  min-height: 3.4em;
  height: auto;
  padding: .6em;
  text-align: start;
  text-transform: none;
  letter-spacing: normal;
  border: 0;
  border-radius: var(--r-btn);
  background: transparent;
  color: var(--md-on-surface);
}
.preset-choice :deep(.v-btn__content) { display: grid; grid-template-columns: auto minmax(0, 1fr) auto; align-items: center; gap: .65em; white-space: normal; overflow-wrap: anywhere; }
.provider-heading { display: flex; align-items: center; gap: .75em; min-width: 0; max-width: 100%; }
.provider-heading > div { min-width: 0; overflow-wrap: anywhere; }
.provider-heading h2 { margin: 0; font-size: 1.45em; line-height: 1.3; }
.provider-meta { display: flex; flex-wrap: wrap; gap: .2em .9em; color: var(--md-on-surface-variant); font-size: .88em; }
.connection-actions { display: flex; flex-wrap: wrap; align-items: center; gap: .5em; margin-block: 1em; }
.connection-actions .status { flex-basis: 100%; overflow-wrap: anywhere; }
.connection-actions .status:empty { display: none; }
.preset-arrow { color: var(--md-on-surface-variant); font-size: 1.25em; }
.preset-summary { display: flex; align-items: center; gap: var(--chat-space); overflow-wrap: anywhere; padding-block: var(--chat-space); }
@container (max-width: 40em) { .preset-picker section { grid-template-columns: 1fr; gap: .5em; } }
@container (max-width: 30em) { .preset-grid { grid-template-columns: 1fr; } }
@media (max-width: 600px) { .panel-head.preset-heading { grid-template-columns: 1fr; } }
.preset-summary > div { flex: 1; min-width: 0; }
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
.strategy-candidates { display: flex; flex-direction: column; gap: 0.7em; }
.strategy-candidate-label { display: flex; align-items: center; gap: 0.4em; font-weight: 500; }
.strategy-candidate { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 0.6em; align-items: center; }
.strategy-candidate-ops { grid-column: 1 / -1; display: flex; gap: 0.2em; justify-content: flex-end; }
.field.provider-switch-field {
  grid-template-columns: minmax(0, 1fr) max-content;
  align-items: center;
  column-gap: var(--chat-space);
  cursor: pointer;
}
.provider-switch-field .provider-field-label { min-width: 0; white-space: normal; }
.provider-switch-field.disabled { cursor: default; }
.provider-switch-field > :deep(.v-input) { justify-self: end; width: auto; }
</style>
