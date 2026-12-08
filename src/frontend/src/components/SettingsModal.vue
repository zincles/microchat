<script setup lang="ts">
// 设置与聊天同级。目录负责查找，子页负责编辑；品牌与工作流可直达对应子页。
import { ref, shallowRef, reactive, computed, nextTick, useTemplateRef, watch, onMounted, onUnmounted } from "vue";
import { VTab, VTabs, VTabsWindow, VTabsWindowItem, VSwitch, VBtn, VTextField, VSelect, VTable, VMenu, VList, VListItem } from "vuetify/components";
import AgentEditor from "./AgentEditor.vue";
import AppearancePane from "./AppearancePane.vue";
import SegmentEditor from "./SegmentEditor.vue";
import assistantPreset from "../../presets/assistant.json";
import rpPreset from "../../presets/rp-agent.json";
import ProviderEditor from "./ProviderEditor.vue";
import ModelRulesEditor from "./ModelRulesEditor.vue";
import type { AgentTemplate } from "./AgentEditor.vue";
import UpdatePane from "./UpdatePane.vue";
import SecurityPane from "./SecurityPane.vue";
import ServerStatusPane from "./ServerStatusPane.vue";
import TavernInspector from "./TavernInspector.vue";
import SettingsHome from "./SettingsHome.vue";
import SettingsBack from "./SettingsBack.vue";
import CloseButton from "./CloseButton.vue";
import RequestLoading from "./RequestLoading.vue";
import { ICONS } from "../assets/icons.ts";
import { sharedApi } from "../utils/prefs.ts";
import { groupModelsByProvider, modelOption, providerChoices, modelChoicesFor, modelKey, parseModelKey, providerDisplayName, sessionTitle } from "../utils/format.ts";
import type { ModelGroup } from "../utils/format.ts";
import { SETTINGS_SECTIONS, type SettingsLocation } from "../utils/settingsCatalog.ts";
import { settingsBackTarget } from "../utils/settingsNavigation.ts";
import { downloadJSON, downloadBlob } from "../utils/download.ts";
import { cartridgeAgent } from "../utils/cartridge.ts";
import { previewBlock } from "../utils/payload.ts";
import type { AgentsLibraryResource } from "../composables/agentsLibrary.ts";
import { useDefaultSettings } from "../composables/useDefaultSettings.ts";
import { useSettingsReads, settingsReadKeys, requiredSettingsReads } from "../composables/useSettingsReads.ts";
import { modelsLibrary } from "../composables/modelsLibrary.ts";
import type { ConfirmOptions, QuickProvider } from "../types/app.ts";
import type { Agent, AgentsConfig, ChatConfig, CreateAgentRequest, ProviderView, Segment, SessionView, TavernPreset } from "../api/types.ts";

interface ChatForm {
  title_chars: string | number;
  title_model: string;
  model_context_tokens: string | number;
  history_window: string | number;
  compact_blocks: string | number;
  compact_trigger_tokens: string | number | null;
  auto_compact: boolean;
}

// models-changed：渠道/模型那摊变了（删除渠道会连模型一起没）⇒ 让 App 重拉顶栏的模型下拉。
// 与会话左栏那个 sessions-changed 是**两件事**，别合并（各自的读口不同）。
const emit = defineEmits<{
  close: [];
  "sessions-changed": [deletedId?: string];
  "models-changed": [];
  "goto-session": [id: string];
  "prefs-saved": [];
  "restart-ready": [];
  "chat-saved": [];
}>();
// ask：全局确认框（App 的 Overlays.confirmAsk）—— 设置里的删除（会话/渠道/Agent）也必须先摊开再点头。
// escBlocked：外面临时弹窗（会话设置）开着时，Esc 归它 —— 一次按键不许关两层。
const props = withDefaults(defineProps<{
  ask?: ((text: string, options?: ConfirmOptions) => Promise<boolean>) | null;
  escBlocked?: boolean;
  // 品牌进入更新，工作流进入特定智能体；空串进入完整设置目录。
	only?: "" | "agent" | "update" | "provider";
	quickProvider?: QuickProvider;
	agentsLibrary: AgentsLibraryResource;
	loadSessions: () => Promise<SessionView[]>;
	focusAgentId?: string;
 }>(), {
  ask: null,
  escBlocked: false,
  only: "",
  focusAgentId: "",
});

const api = sharedApi();
const modelLibrary = modelsLibrary(api);
const errMsg = (e: unknown): string => (e instanceof Error ? e.message : String(e));

const { reads, readSetting, ensureRead, awaitingFirstRead } = useSettingsReads(settingsReadKeys);
const formReads = {
  defaults: ["defaults", "providers", "models", "agents"],
  context: ["chat"],
  generation: ["chat", "models"],
} as const;
const formWaiting = computed(() => ({
  defaults: formReads.defaults.some(awaitingFirstRead),
  context: formReads.context.some(awaitingFirstRead),
  generation: formReads.generation.some(awaitingFirstRead),
}));
function formError(page: keyof typeof formReads, stale = false): string {
  return formReads[page].map((key) => reads[key])
    .filter((read) => read.ready === stale && read.error).map((read) => read.error).join("；");
}

const settingsHome = useTemplateRef<InstanceType<typeof SettingsHome>>("settingsHome");
const settingsTitle = useTemplateRef<HTMLHeadingElement>("settingsTitle");
const settingsBody = useTemplateRef<HTMLDivElement>("settingsBody");
const tab = ref<SettingsLocation["page"] | "home">(props.only || "home");
// 目录切换不是页签。按需挂载，切页隐藏而不丢失搜索或编辑草稿。
const visited = reactive(new Set([tab.value]));
const activeTitle = computed(() => {
  if (tab.value === "home") return "设置";
  return SETTINGS_SECTIONS.find((s) => s.id === tab.value)?.label ?? "设置";
});
watch([() => props.only, () => props.quickProvider], ([mode, request], [oldMode, oldRequest]) => {
  if (mode !== oldMode) {
    tab.value = mode || "home";
    visited.add(tab.value);
  }
  if (mode === "provider" && (mode !== oldMode || request !== oldRequest)) void openRequestedProvider();
  if (mode === "agent") focusRequestedAgent();
});
const chat = ref<ChatForm>({ title_chars: "", title_model: "", model_context_tokens: "", history_window: "", compact_blocks: "", compact_trigger_tokens: "", auto_compact: true });
const chatStatus = ref({ context: "", generation: "" });
const savingChat = shallowRef<"context" | "generation" | null>(null);
const optimisticAgentRemaps = shallowRef<{ snapshot: AgentsConfig; renames: { oldId: string; newId: string }[] } | null>(null);
const agents = computed(() => {
  const snapshot = props.agentsLibrary.snapshot.value;
  const source = snapshot?.agents ?? [];
  const pending = optimisticAgentRemaps.value;
  if (!pending || pending.snapshot !== snapshot) return source;
  return source.map((agent) => pending.renames.reduce((current, rename) => remapSegmentReferences(current, rename.oldId, rename.newId), agent));
});
const segmentsLib = computed(() => props.agentsLibrary.snapshot.value?.segments ?? []);
const editAgent = ref<Agent | "new" | null>(null);
const agentTemplate = ref<AgentTemplate | null>(null);
const editorReloadKey = ref(0);
function sameRecord(left: unknown, right: unknown): boolean {
	if (left === right) return true;
	if (Array.isArray(left) || Array.isArray(right)) {
		return Array.isArray(left) && Array.isArray(right) && left.length === right.length
			&& left.every((item, index) => sameRecord(item, right[index]));
	}
	if (!left || !right || typeof left !== "object" || typeof right !== "object") return false;
	const leftRecord = left as Record<string, unknown>;
	const rightRecord = right as Record<string, unknown>;
	const keys = Object.keys(leftRecord);
	return keys.length === Object.keys(rightRecord).length
		&& keys.every((key) => Object.hasOwn(rightRecord, key) && sameRecord(leftRecord[key], rightRecord[key]));
}
const remoteEditedAgent = computed(() => {
	const edited = editAgent.value;
	if (!edited || edited === "new") return null;
	return agents.value.find((agent) => agent.id === edited.id) ?? null;
});
const agentConflict = computed(() => {
	const edited = editAgent.value;
	return !!edited && edited !== "new"
		&& (!remoteEditedAgent.value || !sameRecord(remoteEditedAgent.value, edited));
});
watch(props.agentsLibrary.snapshot, (data) => {
	if (!data) return;
	if (!reads.agents.ready && !reads.agents.pending) return;
	optimisticAgentRemaps.value = null;
	reads.agents.ready = true;
	reads.agents.pending = false;
	reads.agents.error = "";
	focusRequestedAgent();
});
const agentNeedsPresets = computed(() => editAgent.value === "new"
  ? newAgentKind.value !== "flow"
  : !!editAgent.value && editAgent.value.kind !== "flow");
let pendingAgentFocus = props.focusAgentId;
const agentFlowOpen = computed(() => {
  const editingFlow = editAgent.value === "new"
    ? newAgentKind.value === "flow"
    : editAgent.value?.kind === "flow";
  return !!editingFlow && tab.value === "agent";
});
function focusRequestedAgent(): void {
  if (!pendingAgentFocus || tab.value !== "agent") return;
  const target = agents.value.find((agent) => agent.id === pendingAgentFocus);
  if (!target) return;
  pendingAgentFocus = "";
  editExistingAgent(target);
}
watch(() => props.focusAgentId, (id) => {
  pendingAgentFocus = id;
  focusRequestedAgent();
});
const newAgentKind = ref<"prompt" | "flow">("prompt");
function startNewAgent(kind: "prompt" | "flow"): void {
  newAgentKind.value = kind;
  agentTemplate.value = null;
  editAgent.value = "new";
}
function editExistingAgent(agent: Agent): void {
  agentTemplate.value = null;
  editAgent.value = agent;
}
function closeAgentEditor(): void {
  editAgent.value = null;
  agentTemplate.value = null;
}
function reloadAgentEditor(): void {
	if (!remoteEditedAgent.value) {
		closeAgentEditor();
		return;
	}
	editAgent.value = remoteEditedAgent.value;
	editorReloadKey.value++;
}

function copiedAgentName(agent: Agent): string {
	const base = `${agent.name || agent.id}（副本）`;
	const names = new Set(agents.value.map((item) => item.name));
	if (!names.has(base)) return base;
	for (let suffix = 2; ; suffix++) {
		const candidate = `${agent.name || agent.id}（副本 ${suffix}）`;
		if (!names.has(candidate)) return candidate;
	}
}

function copiedSegmentID(sourceID: string): string {
	const used = new Set(segmentsLib.value.map((segment) => segment.id));
	for (let suffixIndex = 1; ; suffixIndex++) {
		const suffix = suffixIndex === 1 ? "（副本）" : `（副本 ${suffixIndex}）`;
		const base = Array.from(sourceID).slice(0, 64 - Array.from(suffix).length).join("");
		const id = `${base}${suffix}`;
		if (!used.has(id)) return id;
	}
}

async function copyPromptSegment(segment: Segment): Promise<void> {
	if (!reads.agents.ready || pendingSegmentCopies.has(segment.id)) return;
	pendingSegmentCopies.add(segment.id);
	segmentCopyStatus.value = "";
	try {
		const copy = await api.copySegment(segment.id, copiedSegmentID(segment.id));
		segmentCopyStatus.value = `已创建副本「${copy.id}」`;
		await onLibrarySaved("prompt");
		returnToAgentAfterSegment.value = false;
		tab.value = "prompt";
		editSeg.value = copy;
	} catch (e) { segmentCopyStatus.value = `复制失败：${errMsg(e)}`; }
	finally { pendingSegmentCopies.delete(segment.id); }
}

async function copyAgent(agent: Agent): Promise<void> {
  if (!reads.agents.ready || pendingAgentCopies.has(agent.id)) return;
  pendingAgentCopies.add(agent.id);
  agentCopyStatus.value = "";
  try {
    const copy: CreateAgentRequest = {
      name: copiedAgentName(agent),
      description: agent.description,
      kind: agent.kind || undefined,
      flow: agent.flow,
      system_prompt: agent.system_prompt,
      first_message: agent.first_message,
      segments: agent.segments,
      latest_prompt_segments: agent.latest_prompt_segments,
      preset_id: agent.preset_id,
      prompt_entries: agent.prompt_entries,
      abilities: agent.abilities,
      prepend_state: agent.prepend_state,
    };
    const created = await api.createAgent(copy);
    agentCopyStatus.value = `已创建副本「${created.name}」`;
    await onLibrarySaved("agent");
    editExistingAgent(created);
  } catch (e) { agentCopyStatus.value = `复制失败：${errMsg(e)}`; }
  finally { pendingAgentCopies.delete(agent.id); }
}
	const editSeg = ref<Segment | "new" | null>(null); // null | 'new' | segment（「提示词」tab 内的二级页）
	const remoteEditedSegment = computed(() => {
		const edited = editSeg.value;
		if (!edited || edited === "new") return null;
		return segmentsLib.value.find((segment) => segment.id === edited.id) ?? null;
	});
	const segmentConflict = computed(() => {
		const edited = editSeg.value;
		return !!edited && edited !== "new" && !edited.builtin
			&& (!remoteEditedSegment.value || !sameRecord(remoteEditedSegment.value, edited));
	});
	const segmentEditorKey = computed(() => {
		const edited = editSeg.value;
		return !edited ? "closed" : edited === "new" ? `new-${editorReloadKey.value}` : `${edited.id}-${editorReloadKey.value}`;
	});
	const pendingSegmentCopies = reactive(new Set<string>());
	const segmentCopyStatus = ref("");
	const segmentRename = shallowRef<{ oldId: string; newId: string; revision: number } | null>(null);
	const returnToAgentAfterSegment = shallowRef(false);
	let segmentRenameRevision = 0;
const segmentRows = computed(() => {
  const users = new Map<string, string[]>();
  for (const agent of agents.value) {
    const ids = new Set(agent.segments);
    for (const id of agent.latest_prompt_segments ?? []) ids.add(id);
    for (const ability of Object.values(agent.abilities ?? {})) {
      for (const id of ability.segments ?? []) ids.add(id);
    }
    const name = agent.name || agent.id;
    for (const id of ids) {
      const names = users.get(id);
      if (names) names.push(name);
      else users.set(id, [name]);
    }
  }
  return segmentsLib.value.map((segment) => {
    const names = users.get(segment.id);
    return {
      segment,
      excerpt: previewBlock(segment.text, 160) || "无正文",
      usage: names ? `引用：${names.join("、")}` : "未被引用",
      source: segmentSource(segment),
    };
  });
});
	function editAgentSegment(id: string): void {
		const segment = segmentsLib.value.find((item) => item.id === id);
		if (!segment) return;
		returnToAgentAfterSegment.value = !!editAgent.value;
		editSeg.value = segment;
		tab.value = "prompt";
	}
	function editLibrarySegment(segment: Segment): void {
		returnToAgentAfterSegment.value = false;
		editSeg.value = segment;
	}
	function startNewSegment(): void {
		returnToAgentAfterSegment.value = false;
		editSeg.value = "new";
	}
	function closeSegmentEditor(): void {
		const returnToAgent = returnToAgentAfterSegment.value && !!editAgent.value;
		returnToAgentAfterSegment.value = false;
		editSeg.value = null;
		if (returnToAgent && tab.value === "prompt") tab.value = "agent";
	}
function reloadSegmentEditor(): void {
	if (remoteEditedSegment.value) {
		editSeg.value = remoteEditedSegment.value;
		editorReloadKey.value++;
		return;
	}
	closeSegmentEditor();
}
type AgentSegmentRefs = Pick<Agent, "segments" | "latest_prompt_segments" | "abilities">;
function remapSegmentReferences<T extends AgentSegmentRefs>(source: T, oldID: string, newID: string): T {
	const remap = (ids?: string[]): string[] | undefined => ids?.map((id) => id === oldID ? newID : id);
	const abilities = source.abilities && Object.fromEntries(Object.entries(source.abilities).map(([id, ability]) => [id, {
		...ability,
		segments: remap(ability.segments),
	}]));
	return {
		...source,
		segments: remap(source.segments),
		latest_prompt_segments: remap(source.latest_prompt_segments),
		abilities,
	} as T;
}
function onPromptSegmentSaved(rename?: { oldId: string; newId: string }): void {
	if (rename) {
		segmentRename.value = { ...rename, revision: ++segmentRenameRevision };
		const snapshot = props.agentsLibrary.snapshot.value;
		if (snapshot) {
			const pending = optimisticAgentRemaps.value;
			const renames = pending?.snapshot === snapshot ? [...pending.renames, rename] : [rename];
			optimisticAgentRemaps.value = { snapshot, renames };
		}
		if (editAgent.value === "new") {
			if (agentTemplate.value) agentTemplate.value = remapSegmentReferences(agentTemplate.value, rename.oldId, rename.newId);
		} else if (editAgent.value) {
			editAgent.value = remapSegmentReferences(editAgent.value, rename.oldId, rename.newId);
		}
	}
	void onLibrarySaved("prompt");
}
// 列表里的“类型”是**当前配置的形态**，不是又一个手填字段：
// 绑了酒馆预设 ⇒ 整套预设接管；有手工提示词计划 ⇒ 计划；否则就是基础提示词。
// 将来 FlowAgent 落地时，这里再优先看 kind=flow —— 现在不先造一个只有一种值的字段。
function agentType(a: Agent): string {
  if (a.kind === "flow") return "FlowAgent";
  if (a.preset_id) return "酒馆预设";
  if ((a.prompt_entries ?? []).length) return "提示词计划";
  return "基础提示词";
}
function agentTypeTitle(a: Agent): string {
  if (a.kind === "flow") return "由 FlowGraph 驱动；不能调用另一个 FlowAgent";
  if (a.preset_id) return "已绑定酒馆预设：Agent 自己的提示词不参与";
  if ((a.prompt_entries ?? []).length) return "使用手工提示词计划";
  return "基础提示词 + 片段";
}
const providers = ref<ProviderView[]>([]);
// 顶栏/会话设置用的是同一份 `GET /models`（跨渠道拍平那一条）：默认值那两格的下拉也从它取。
const modelGroups = computed<ModelGroup[]>(() => groupModelsByProvider(modelLibrary.snapshot.value ?? []).map((g) => ({
  provider: g.provider,
  items: g.items.map(modelOption),
})));
const {
  defaults, currentAgent: curDefault, status: defStatus, saving: savingDefaults,
  applyModelDefaults, pickProvider: pickDefaultProvider, pickModel: pickDefaultModel,
  pickAgent: pickDefaultAgent, save: saveDefaultSettings,
} = useDefaultSettings(props.agentsLibrary, modelGroups, api.putDefaults);
// 全局标题模型的下拉：跨渠道拍平（显示名带渠道前缀，两个渠道有同名模型时才分得清）。
const titleModelOptions = computed<Array<{ value: string; label: string }>>(() => modelGroups.value.flatMap((g) =>
  (g.items ?? []).map((item) => ({ value: item.value, label: `${g.provider} / ${item.label}` }))));
const editProvider = ref<ProviderView | "new" | null>(null); // null | 'new' | provider（二级编辑器）
const providerEditorKey = shallowRef(0);
function startProviderEdit(provider: ProviderView | "new"): void {
  providerEditorKey.value++;
  editProvider.value = provider;
}
// 渠道页本身也分两页：列表 / 全局模型规则（后者与列表同级，不塞进单个渠道的详情）。
const globalRulesVisited = shallowRef(false);
const providerTab = ref<"list" | "global">("list");
const quickProviderMissing = shallowRef(false);

async function openRequestedProvider(): Promise<void> {
  const request = props.quickProvider;
  if (!request) return;
  quickProviderMissing.value = false;
  providerTab.value = "list";
  if (request.kind === "new") {
    startProviderEdit("new");
    return;
  }
  editProvider.value = null;
  await readProviderList();
  if (props.only !== "provider" || props.quickProvider !== request) return;
  const target = providers.value.find((p) => p.id === request.id);
  if (target) startProviderEdit(target);
  else quickProviderMissing.value = reads.providers.ready && !reads.providers.error;
}

function closeProviderEditor(): void {
  if (props.only === "provider") emit("close");
  else editProvider.value = null;
}

// 合并后的对话页各分节分别到达；搜索目标出现就定位，不等待其它分节。
const waitingForChatFields = computed(() => Object.values(formWaiting.value).some(Boolean));
const pendingAnchor = shallowRef<string>();
watch(tab, (page) => {
  visited.add(page);
  pendingAnchor.value = undefined;
  if (page !== "tavern") inspectingPreset.value = null;
});
watch(formWaiting, () => {
  const anchor = pendingAnchor.value;
  if (!anchor) return;
  if (document.activeElement !== settingsTitle.value || focusSettingAnchor(anchor) || !waitingForChatFields.value) {
    pendingAnchor.value = undefined;
  }
}, { flush: "post" });
function focusSettingAnchor(anchor?: string): boolean {
  const target = anchor && settingsBody.value?.querySelector<HTMLElement>(`#setting-${CSS.escape(anchor)}`);
  if (!target) return false;
  target.scrollIntoView({ block: "center", inline: "nearest" });
  target.focus({ preventScroll: true });
  return true;
}
async function openSetting({ page, anchor }: SettingsLocation): Promise<void> {
  pendingAnchor.value = undefined;
  if (anchor === "global-model-rules") {
    providerTab.value = "global";
  }
  tab.value = page;
  await nextTick();
  if (tab.value !== page) return;
  if (settingsBody.value) settingsBody.value.scrollTop = 0;
  if (!focusSettingAnchor(anchor)) {
    if (anchor && page === "chat" && waitingForChatFields.value) pendingAnchor.value = anchor;
    settingsTitle.value?.focus({ preventScroll: true });
  }
}
async function backToDirectory(): Promise<void> {
  tab.value = "home";
  await nextTick();
  if (tab.value !== "home") return;
  if (settingsBody.value) settingsBody.value.scrollTop = 0;
  settingsHome.value?.restoreFocus();
}
const routesStatus = ref("");
const pendingSessionExports = reactive(new Set<string>());
const pendingSessionDeletes = reactive(new Set<string>());
const pendingProviderDeletes = reactive(new Set<string>());
const pendingTavernDownloads = reactive(new Set<string>());
const pendingTavernDeletes = reactive(new Set<string>());
const providerRefreshes = shallowRef(0);
const libraryRefreshes = reactive({ agent: 0, prompt: 0 });
const pendingAgentCopies = reactive(new Set<string>());
const agentCopyStatus = ref("");

function loadChat(): Promise<void> {
  return readSetting("chat", () => api.getChat(), (c) => {
    chat.value = {
      title_chars: c.title_chars ?? "",
      title_model: c.title_provider && c.title_model ? modelKey(c.title_provider, c.title_model) : "",
      model_context_tokens: c.model_context_tokens ?? "",
      history_window: c.history_window ?? "",
      compact_blocks: c.compact_blocks ?? "",
      compact_trigger_tokens: c.compact_trigger_tokens ?? "",
      auto_compact: !!c.auto_compact, // 缺字段 = 关（与后端同一口径；这套未经验证，默认不开）
    };
  }, "读取对话设置失败");
}
async function saveChat(section: "context" | "generation"): Promise<void> {
  if (formWaiting.value[section] || formError(section) || savingChat.value) return;
  const num = (v: unknown): number | undefined => (String(v ?? "").trim() === "" ? undefined : Number(v));
  const form = { ...chat.value };
  savingChat.value = section;
  try {
    const body: ChatConfig = await api.getChat();
    if (section === "context") {
      body.model_context_tokens = num(form.model_context_tokens) ?? body.model_context_tokens;
      body.history_window = num(form.history_window) ?? body.history_window;
      body.compact_blocks = num(form.compact_blocks) ?? body.compact_blocks;
      body.auto_compact = form.auto_compact;
      const trigger = num(form.compact_trigger_tokens);
      if (trigger === undefined) delete body.compact_trigger_tokens;
      else body.compact_trigger_tokens = trigger;
    } else {
      const model = parseModelKey(form.title_model);
      body.title_chars = num(form.title_chars) ?? body.title_chars;
      body.title_provider = model?.provider ?? "";
      body.title_model = model?.model ?? "";
    }
    await api.putChat(body);
    chatStatus.value[section] = "已保存";
    emit("chat-saved");
  } catch (e) { chatStatus.value[section] = `保存失败：${errMsg(e)}`; }
  finally { savingChat.value = null; }
}

function loadDefaults(): Promise<void> {
  return readSetting("defaults", api.getDefaults, applyModelDefaults, "读取默认值失败");
}
function saveDefaults(): void {
  if (formWaiting.value.defaults || formError("defaults")) return;
  void saveDefaultSettings();
}

// 会话行导出（2026-10-11）：与 ☰ 里那颗同一支笔（GET /sessions/{id}/export → 下载）。
async function exportSessionRow(s: SessionView): Promise<void> {
  if (pendingSessionExports.has(s.id)) return;
  pendingSessionExports.add(s.id);
  try {
    const doc = await api.exportSession(s.id);
    downloadJSON(doc, `${s.title || "新会话"}.json`);
    // v3 起文件里还有整张摘要金字塔 ⇒ 说一声"压缩状态一起走了"，不然用户不知道它带没带。
    const packed = doc.summaries?.length ? `，压缩块 ${doc.summaries.length} 个` : "";
    sessionMgrStatus.value = `已导出 ${doc.messages.length} 条${packed}：${s.title || "新会话"}`;
  } catch (e) { sessionMgrStatus.value = `导出失败：${errMsg(e)}`; }
  finally { pendingSessionExports.delete(s.id); }
}

// Agent 卡带导入（2026-10-11）：卡带 = agent + 它引用到的用户段（id+原文）。
// 合并规则（用户定）：系统里已有同 id 的段（用户段或内置）⇒ **丢弃卡带那份**；没有 ⇒ 建（打「导入」标记）。
const cartridgeInput = ref<HTMLInputElement | null>(null);
const cartridgeStatus = ref("");
const importingCartridge = shallowRef(false);
async function importCartridge(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  if (!file || importingCartridge.value || !reads.agents.ready) return;
  importingCartridge.value = true;
  cartridgeStatus.value = "导入中…";
  try {
    const card = cartridgeAgent(JSON.parse(await file.text()));
    const known = new Set(segmentsLib.value.map((s) => s.id));
    let created = 0;
    let skipped = 0;
    for (const seg of card.segments) {
      if (known.has(seg.id)) { skipped++; continue; }
      await api.createSegment({ id: seg.id, text: seg.text, imported: true });
      known.add(seg.id);
      created++;
    }
    const made = await api.createAgent(card.agent);
    cartridgeStatus.value = `已导入「${made.name}」（段：新建 ${created} / 复用 ${skipped}）`;
	props.agentsLibrary.invalidate();
	await loadAgents();
  } catch (e) { cartridgeStatus.value = `导入失败：${errMsg(e)}`; }
  finally {
    input.value = "";
    importingCartridge.value = false;
  }
}

// JSON 对话导入（2026-10-11）：与 ST 导入同口径 —— 文件框 → POST /sessions/import-json → 刷列表。
const jsonStatus = ref("");
const importingJSON = shallowRef(false);
async function importJSONFile(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  if (!file || importingJSON.value) return;
  importingJSON.value = true;
  jsonStatus.value = "导入中…";
  try {
    const doc = JSON.parse(await file.text()) as Record<string, unknown>;
    const out = await api.importJson(doc);
    const bits = [`已导入 ${out.messages} 条：${out.session?.title || "新会话"}`];
    // v3 起文件可能带着整张摘要金字塔（含被压缩消息的摘要，任意层级）。
    if (out.summaries) bits.push(`压缩块 ${out.summaries} 个`);
    // v2 起文件带着会话的三格绑定 ⇒ 回执里能看出"搬过来之后绑的是谁"。
    const bound = [out.session?.provider, out.session?.model].filter(Boolean).join("/");
    if (bound) bits.push(`渠道/模型 ${bound}`);
    // agent 本机没有 ⇒ 照绑了 id（不静默换人），但人设会回落内置默认 —— 必须说出来 + 给出下一步。
    if (out.agent_missing) {
      bits.push(`⚠ 智能体「${doc?.agent_name || doc?.agent_id || "?"}」本机没有：已按名称绑上，人设会回落内置默认；要人设请从「智能体」导入它的文件`);
    }
    jsonStatus.value = bits.join(" · ");
    emit("sessions-changed");
    await loadSessions();
  } catch (e) { jsonStatus.value = `导入失败：${errMsg(e)}`; }
  finally {
    input.value = "";
    importingJSON.value = false;
  }
}

// 已有对话管理器：ST 导入（文件框 → POST /sessions/import-st，导完刷会话 tab + 左栏）。
const importTitle = ref("");
const importStatus = ref("");
const importingST = shallowRef(false);
const stInput = ref<HTMLInputElement | null>(null);   // ST 的隐藏文件框（按钮负责长相，见下）
const jsonInput = ref<HTMLInputElement | null>(null); // 对话 JSON 的隐藏文件框
async function importSTFile(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  if (!file || importingST.value) return;
  importingST.value = true;
  importStatus.value = "导入中…";
  try {
    const text = await file.text();
    const out = await api.importSt(text, importTitle.value.trim() || undefined);
    importStatus.value = `已导入 ${out.messages} 条（跳过 ${out.skipped} 行）`;
    emit("sessions-changed");
    if (reads.sessions.ready || reads.sessions.pending) await loadSessions();
  } catch (e) { importStatus.value = `导入失败：${errMsg(e)}`; }
  finally {
    input.value = "";
    importingST.value = false;
  }
}
// 酒馆原始导入（2026-11-06）：只存原始字节；列表/删除/下载，不解析。
const tavernPresets = ref<TavernPreset[]>([]);
const tavernStatus = ref("");
const importingTavern = shallowRef(false);
const tavernInput = ref<HTMLInputElement | null>(null);
// 「内容」只把元数据交给查看器；原始字节由查看器按需下载，列表不背 1.5MB 的正文。
const inspectingPreset = ref<TavernPreset | null>(null);
function sizeText(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(2)} MB`;
}
function timeText(ms: number): string { return new Date(ms).toLocaleString(); }
function loadTavernPresets(): Promise<void> {
  return readSetting("tavern", () => api.listTavernPresets(), (data) => { tavernPresets.value = data; }, "读取酒馆导入失败");
}
async function importTavernPresetFile(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  if (!file || importingTavern.value) return;
  importingTavern.value = true;
  tavernStatus.value = `保存 ${file.name} 中…`;
  try {
    const p = await api.uploadTavernPreset(file);
    tavernStatus.value = `已原样保存：${p.filename}（${sizeText(p.size)}）`;
    await loadTavernPresets();
  } catch (e) { tavernStatus.value = `保存失败：${errMsg(e)}`; }
  finally {
    input.value = "";
    importingTavern.value = false;
  }
}
function inspectTavernPreset(p: TavernPreset): void {
  inspectingPreset.value = p;
}
// 导入片段后刷新段库；Agent 编辑器的段下拉也读这一份。
function onPresetSegmentImported(): void {
	props.agentsLibrary.invalidate();
	void loadAgents();
}
function presetLabel(id?: string): string {
  if (!id) return "";
  return tavernPresets.value.find((p) => p.id === id)?.filename || id;
}
function segmentSource(segment: Segment): string {
  if (!segment.preset_id) return "";
  return `酒馆来源：${segment.preset_name || presetLabel(segment.preset_id)}`;
}
async function downloadTavernPreset(p: TavernPreset): Promise<void> {
  if (pendingTavernDownloads.has(p.id)) return;
  pendingTavernDownloads.add(p.id);
  try { downloadBlob(await api.downloadTavernPreset(p.id), p.filename); }
  catch (e) { tavernStatus.value = `导出失败：${errMsg(e)}`; }
  finally { pendingTavernDownloads.delete(p.id); }
}
async function removeTavernPreset(p: TavernPreset): Promise<void> {
  if (!reads.agents.ready || pendingTavernDeletes.has(p.id)) return;
  if (props.ask && !(await props.ask(`删除原始预设「${p.filename}」？不可逆。`))) return;
  const linked = segmentsLib.value.filter((s) => s.imported && s.preset_id === p.id);
  // 有导入片段时再问一次：删预设不等于删片段，两者都可以是用户想要的。
  let mode: "delete" | "keep" | undefined;
  if (linked.length) {
    const also = props.ask ? await props.ask(
      `这个预设导入了 ${linked.length} 个提示词片段。要一并删除它们吗？

选「取消」会保留片段、只删预设。`,
    ) : false;
    mode = also ? "delete" : "keep";
  }
  if (pendingTavernDeletes.has(p.id)) return;
  pendingTavernDeletes.add(p.id);
  try {
    await api.deleteTavernPreset(p.id, mode);
    tavernStatus.value = mode === "delete"
      ? `已删除预设与 ${linked.length} 个导入片段：${p.filename}`
      : `已删除：${p.filename}`;
    await loadTavernPresets();
		props.agentsLibrary.invalidate();
		if (mode === "delete") await loadAgents();
  } catch (e) { tavernStatus.value = `删除失败：${errMsg(e)}`; }
  finally { pendingTavernDeletes.delete(p.id); }
}

// 会话 tab：列表 + 新建/进入/删除（编辑走左栏 ☰ 二级）。
const sessions = ref<SessionView[]>([]);
const sessionMgrStatus = ref("");

function loadAgents(): Promise<void> {
	return readSetting("agents", async () => {
		await props.agentsLibrary.refresh();
		const data = props.agentsLibrary.snapshot.value;
		if (!data) throw new Error("尚无可用的智能体快照");
		return data;
	}, () => {
		focusRequestedAgent();
	}, "读取智能体和提示词片段失败");
}
async function onLibrarySaved(page: "agent" | "prompt"): Promise<void> {
	libraryRefreshes[page]++;
	props.agentsLibrary.invalidate();
	try { await loadAgents(); }
	finally { libraryRefreshes[page]--; }
}

// 预设模板（随 git 走：presets/*.json）：长提示词不硬编码，前端不存第二份真相。
const presetPick = ref("");
function presetNew(value?: unknown): void {
  const kind = value === undefined ? presetPick.value : String(value ?? "");
  presetPick.value = "";
  if (!kind) return;
  // 名字清空等你起；其余（提示词/prepend/能力）照模板带。
  const src = kind === "rp" ? rpPreset : assistantPreset;
  newAgentKind.value = "prompt";
  agentTemplate.value = { ...src, name: "" };
  editAgent.value = "new";
}

// 默认值那两格的下拉选项（纯函数在 format.js，测试直引）。
// 模型跟着渠道走：换了渠道却留着上一家的模型 id，等于存了一对配不上的值。
const providerOpts = computed(() => providerChoices(providers.value, defaults.value.provider));
const modelOpts = computed(() => modelChoicesFor(modelGroups.value, defaults.value.provider, defaults.value.model));
const titleSelectOptions = computed(() => [{ label: "使用当前模型", value: "" }, ...titleModelOptions.value]);
const providerSelectOptions = computed(() => [{ label: "内置默认（本地示例）", value: "" }, ...providerOpts.value]);
const modelSelectOptions = computed(() => [{ label: "内置默认（本地示例）", value: "" }, ...modelOpts.value]);
const agentSelectOptions = computed(() => [
  { label: "内置默认", value: "" },
  ...agents.value.map((a) => ({ label: a.name || a.id, value: a.id })),
]);
const presetOptions = [
  { label: "从模板创建…", value: "" },
  { label: "通用助手", value: "assistant" },
  { label: "角色扮演助手", value: "rp" },
];

function readProviderList(): Promise<void> {
  return readSetting("providers", () => api.providers(), (data) => { providers.value = data ?? []; }, "渠道列表失败");
}

function loadModels(): Promise<void> {
  return readSetting("models", () => modelLibrary.refresh(), null, "读取模型列表失败");
}

function onModelRulesSaved(): void {
  emit("models-changed");
  if (reads.models.ready || reads.models.pending) void loadModels();
  if (reads.providers.ready || reads.providers.pending) void readProviderList();
}
// onProviderSaved：保存回执带 id —— **改名之后必须换成新对象**。
// 旧 props 的 id 已经不存在了，编辑器留在原地的话下一次保存（哪怕是清密钥）必 404。
// 顶栏的模型下拉也吃 `/models`（按渠道分组），改名后分组名要跟着换 ⇒ 通知 App 重拉。
async function onProviderSaved(id: string): Promise<void> {
  const editor = editProvider.value;
  emit("models-changed");
  providerRefreshes.value++;
  try {
    if (props.only === "provider" && editor === "new") return;
    await readProviderList();
    if (reads.models.ready || reads.models.pending) void loadModels();
    const current = editProvider.value;
    if (id && editor && editor !== "new" && current && current !== "new"
      && (current.id === editor.id || current.id === id)) {
      const updated = providers.value.find((p) => p.id === id);
      if (updated) editProvider.value = updated;
    }
  } finally { providerRefreshes.value--; }
}

async function askDeleteProvider(id: string): Promise<void> {
  // 文案要说清"模型也一起没"（2026-10-22）：从前删渠道只删配置、模型留在列表里仍可选中，
  // 用户以为删干净了；现在真的连模型一起删 —— 那就得在确认框里说出来，别让人删完才发现。
  if (props.ask && !(await props.ask(`删除渠道「${id}」？密钥与它发现到的模型会一起删掉，不可逆。`))) return;
  if (pendingProviderDeletes.has(id)) return;
  pendingProviderDeletes.add(id);
  try {
    await api.deleteProvider(id);
    if (editProvider.value && editProvider.value !== "new" && editProvider.value.id === id) editProvider.value = null;
    const refreshing = readProviderList();
    // 顶栏"渠道 / 模型"下拉吃的是 `/models`（另一个读口），得让它也重拉一次。
    // ⚠ `sessions-changed` 是**会话左栏**的刷新（App 里只挂到 refreshSessionsBar）——
    // 别拿它冒充"模型列表已刷新"，那是两件事（我一开始就这么写错了，核过 App 才发现）。
    emit("models-changed");
    if (reads.models.ready || reads.models.pending) void loadModels();
    await refreshing;
  } catch (e) { routesStatus.value = `删除失败：${errMsg(e)}`; }
  finally { pendingProviderDeletes.delete(id); }
}

// 会话 tab 动作：进会话关设置面板（App 切；删除也要先确认 —— 与左栏同一个口）。
function loadSessions(): Promise<void> {
  return readSetting("sessions", props.loadSessions, (data) => { sessions.value = data; }, "拉列表失败");
}
function gotoSession(id: string): void {
  emit("goto-session", id);
}
async function askDropSession(id: string, title: string): Promise<void> {
  if (props.ask && !(await props.ask(`「${sessionTitle(title)}」及其消息和摘要将永久删除，无法恢复。`, { destructive: true, action: "删除会话" }))) return;
  if (pendingSessionDeletes.has(id)) return;
  pendingSessionDeletes.add(id);
  try {
    await api.deleteSession(id);
    emit("sessions-changed", id);
    await loadSessions();
  } catch (e) { sessionMgrStatus.value = `删除失败：${errMsg(e)}`; }
  finally { pendingSessionDeletes.delete(id); }
}

// 只在进入对应页面或编辑器时读取其依赖；离开后保留结果及草稿。
watch([tab, providerTab, agentNeedsPresets, () => props.only, editProvider], ([page, channelTab, needsPresets, only, editor]) => {
  const listVisible = channelTab === "list" && !editor && (only !== "provider" || !props.quickProvider);
  const loads = { chat: loadChat, defaults: loadDefaults, agents: loadAgents, providers: readProviderList,
    models: loadModels, sessions: loadSessions, tavern: loadTavernPresets };
  for (const key of requiredSettingsReads(page, listVisible, needsPresets)) ensureRead(key, loads[key]);
  if (page === "provider" && channelTab === "global") globalRulesVisited.value = true;
}, { immediate: true });
onMounted(() => {
  document.addEventListener("keydown", onKey);
  if (props.only === "provider") void openRequestedProvider();
});
onUnmounted(() => document.removeEventListener("keydown", onKey));
function onKey(e: KeyboardEvent): void {
  if (e.key !== "Escape" || e.repeat || e.defaultPrevented || props.escBlocked || document.querySelector(".v-overlay.v-overlay--active")) return;
  handleAppBack();
}

const agentEditor = useTemplateRef<InstanceType<typeof AgentEditor>>("agentEditor");
const segmentEditor = useTemplateRef<InstanceType<typeof SegmentEditor>>("segmentEditor");
const providerEditor = useTemplateRef<InstanceType<typeof ProviderEditor>>("providerEditor");
const globalRules = useTemplateRef<InstanceType<typeof ModelRulesEditor>>("globalRules");
function handleAppBack(): void {
  const target = settingsBackTarget({
    page: tab.value, direct: !!props.only, inspector: !!inspectingPreset.value,
    agentEditor: !!editAgent.value, segmentEditor: !!editSeg.value,
    providerEditor: !!editProvider.value, providerTab: providerTab.value,
  });
  switch (target) {
    case "inspector": inspectingPreset.value = null; return;
    case "provider": providerEditor.value?.requestBack(); return;
    case "segment": segmentEditor.value?.requestBack(); return;
    case "agent":
      if (agentEditor.value) agentEditor.value.requestBack();
      else closeAgentEditor();
      return;
    case "rules":
      if (globalRules.value?.cancelPendingEdit()) return;
      if (props.only) emit("close");
      else void backToDirectory();
      return;
    case "directory": void backToDirectory(); return;
    case "close": emit("close");
  }
}
defineExpose({ handleAppBack });
</script>

<template>
  <section id="settings-view" :class="{ 'flow-agent-open': agentFlowOpen }">
    <div class="settings-bar">
      <slot name="sidebar-toggle" />
      <SettingsBack v-if="!only && tab !== 'home'" label="返回设置目录" @back="backToDirectory" />
      <h2 ref="settingsTitle" class="settings-title" tabindex="-1">{{ activeTitle }}</h2>
      <CloseButton id="settings-close" label="退出设置" title="退出设置（Esc）" @click="$emit('close')" />
    </div>

    <div ref="settingsBody" class="settings-body">
      <div class="settings-box">
        <div class="settings-cols">
        <SettingsHome v-if="visited.has('home')" v-show="!only && tab === 'home'" ref="settingsHome" @select="openSetting" />
        <section v-if="visited.has('chat')" v-show="tab === 'chat'" id="panel-chat" class="panel">
          <RequestLoading v-if="formWaiting.defaults" label="读取新会话默认设置…" />
          <p v-else-if="formError('defaults')" class="status" role="alert">{{ formError('defaults') }}</p>
          <section v-else class="settings-group">
            <p v-if="formError('defaults', true)" class="status" role="alert">{{ formError('defaults', true) }}</p>
            <h3>新会话默认</h3>
            <p class="hint">新建会话时自动带入；改动<b>不影响已有会话</b>。</p>
            <div class="settings-group-body">
              <label id="setting-default-provider" tabindex="-1" class="field"><span>默认渠道</span><VSelect :model-value="defaults.provider" :items="providerSelectOptions" item-title="label" item-value="value" density="compact" variant="outlined" hide-details @update:model-value="pickDefaultProvider" /></label>
              <label id="setting-default-model" tabindex="-1" class="field"><span>默认模型</span><VSelect :model-value="defaults.model" :items="modelSelectOptions" item-title="label" item-value="value" density="compact" variant="outlined" hide-details @update:model-value="pickDefaultModel" /></label>
              <label id="setting-default-agent" tabindex="-1" class="field"><span>默认智能体</span><VSelect :model-value="defaults.agent" :items="agentSelectOptions" item-title="label" item-value="value" density="compact" variant="outlined" hide-details @update:model-value="pickDefaultAgent" /></label>
              <div class="settings-item">
                <p class="hint" v-if="!modelOpts.length">这个渠道还没有拉到任何模型 —— 可以先留空用内置默认，或去「渠道」里点「保存并刷新」。</p>
                <p class="hint">留空 = 内置默认（本地示例模型，不联网，开箱就能回话）。</p>
                <div class="row action-row">
                  <VBtn color="primary" variant="flat" size="small" type="button" :loading="savingDefaults" :disabled="savingDefaults" @click="saveDefaults">保存默认值</VBtn>
                  <span class="status" role="status">{{ defStatus }}</span>
                </div>
              </div>
            </div>
          </section>

          <RequestLoading v-if="formWaiting.context" label="读取上下文设置…" />
          <p v-else-if="formError('context')" class="status" role="alert">{{ formError('context') }}</p>
          <template v-else>
            <section class="settings-group">
              <h3>上下文与加载</h3>
              <p class="hint">决定模型一次能带多少历史，以及消息列一次拉多少；不改变模型自己的上限。</p>
              <div class="settings-group-body">
                <div class="settings-item">
                  <label id="setting-context-length" tabindex="-1" class="field"><span>上下文长度（token）</span><VTextField density="compact" variant="outlined" hide-details v-model="chat.model_context_tokens" type="number" min="1" /></label>
                  <p class="hint">右上角那枚环显示的是<b>还能输入多少</b>：这里填的上下文长度减去给回复预留的空间。填 1000000 时通常显示 995904。</p>
                </div>
                <div class="settings-item">
                  <label id="setting-history-window" tabindex="-1" class="field"><span>首屏加载条数</span><VTextField density="compact" variant="outlined" hide-details v-model="chat.history_window" type="number" min="1" placeholder="留空 = 5" /></label>
                  <p class="hint">按消息段计数（一条消息或一张顶层摘要卡）；「加载更多」每页同样数量。远程部署时调小可减少首屏等待。</p>
                </div>
              </div>
            </section>

            <section class="settings-group">
              <h3>自动压缩</h3>
              <p class="hint">上下文快满时把较早的对话压成摘要；原文仍保留在会话里，撤销压缩可恢复。</p>
              <div class="settings-group-body">
                <div class="settings-item">
                  <label id="setting-auto-compact" tabindex="-1" class="field"><span>启用自动压缩</span><VSwitch v-model="chat.auto_compact" color="primary" density="compact" hide-details /></label>
                  <p class="hint">达到触发线就后台压缩，压到输入预算的 50% 以下停；关闭后只能手动压缩。</p>
                </div>
                <div class="settings-item">
                  <label id="setting-compact-blocks" tabindex="-1" class="field"><span>每次压缩块数</span><VTextField density="compact" variant="outlined" hide-details v-model="chat.compact_blocks" type="number" min="1" placeholder="留空 = 3" /></label>
                  <p class="hint">块 = 一段完整对话；一次压几个块。默认 3，小步快跑更容易保持细节。</p>
                </div>
                <div class="settings-item">
                  <label id="setting-compact-trigger" tabindex="-1" class="field"><span>压缩触发阈值（token）</span><VTextField density="compact" variant="outlined" hide-details v-model="chat.compact_trigger_tokens" type="number" min="1" placeholder="留空 = 输入预算的 80%" /></label>
                  <p class="hint">填绝对值；留空按输入预算的 80% 计算。</p>
                </div>
                <div class="row action-row">
                  <VBtn color="primary" variant="flat" size="small" type="button" :loading="savingChat === 'context'" :disabled="!!savingChat" @click="saveChat('context')">保存上下文设置</VBtn>
                  <span class="status" role="status">{{ chatStatus.context }}</span>
                </div>
              </div>
            </section>
          </template>

          <RequestLoading v-if="formWaiting.generation" label="读取生成设置…" />
          <p v-else-if="formError('generation')" class="status" role="alert">{{ formError('generation') }}</p>
          <template v-else>
            <p v-if="formError('generation', true)" class="status" role="alert">{{ formError('generation', true) }}</p>
            <section class="settings-group">
              <h3>自动标题</h3>
              <div class="settings-group-body">
                <div class="settings-item">
                  <label id="setting-title-chars" tabindex="-1" class="field"><span>自动标题最多字数</span><VTextField density="compact" variant="outlined" hide-details v-model="chat.title_chars" type="number" min="1" placeholder="留空 = 32" /></label>
                  <p class="hint">标题只在会话标题为空时自动生成；用户手动改名后不再覆盖。</p>
                </div>
                <div class="settings-item">
                  <label id="setting-title-model" tabindex="-1" class="field"><span>全局标题模型</span><VSelect v-model="chat.title_model" :items="titleSelectOptions" item-title="label" item-value="value" density="compact" variant="outlined" hide-details /></label>
                  <p class="hint">默认「使用当前模型」；智能体里的起标题能力选「跟随全局设置」时读这里。</p>
                  <p class="hint">历史思考回传由「渠道与模型规则」决定；已存档的思考仍可查看。</p>
                </div>
                <div class="row action-row">
                  <VBtn color="primary" variant="flat" size="small" type="button" :loading="savingChat === 'generation'" :disabled="!!savingChat" @click="saveChat('generation')">保存生成设置</VBtn>
                  <span class="status" role="status">{{ chatStatus.generation }}</span>
                </div>
              </div>
            </section>
          </template>
        </section>
        <section v-if="visited.has('provider')" v-show="tab === 'provider'" id="panel-provider" class="panel">
          <RequestLoading v-if="providerRefreshes && providerTab === 'list' && !awaitingFirstRead('providers')" label="刷新渠道列表…" />
          <div v-show="!editProvider || providerTab === 'global'">
            <VTabs v-model="providerTab" class="agent-tabs" density="compact" align-tabs="start">
              <VTab value="list">渠道列表</VTab>
              <VTab value="global">全局模型规则</VTab>
            </VTabs>
            <VTabsWindow v-model="providerTab" class="agent-window">
            <VTabsWindowItem value="list">
            <RequestLoading v-if="awaitingFirstRead('providers')" label="读取渠道列表…" />
            <div v-else class="panel-head">
              <h3>渠道<template v-if="reads.providers.ready">（{{ providers.length }}）</template></h3>
              <VBtn color="primary" variant="flat" size="small" type="button" @click="startProviderEdit('new')">新建渠道</VBtn>
            </div>
            <ul v-if="providers.length" id="provider-list" class="settings-list" aria-label="渠道">
              <li v-for="p in providers" :key="p.id" class="settings-list-row">
                <VBtn type="button" variant="text" class="settings-list-entry manage-entry" @click="startProviderEdit(p)">
                  <span class="settings-list-copy">
                    <span class="manage-meta manage-name">
                      <strong>{{ providerDisplayName(p) }}</strong>
                      <code v-if="providerDisplayName(p) !== p.id">{{ p.id }}</code>
                      <span v-if="p.disabled">已停用</span>
                    </span>
                    <span class="manage-meta">
                      <span>{{ p.vendor_name || p.vendor }}</span>
                      <span>{{ p.models?.length ?? 0 }} 个模型</span>
                      <span>{{ p.has_key ? "密钥已配置" : "未配置密钥" }}</span>
                      <span v-if="p.model_filter" :title="`只导入匹配：${p.model_filter}`">已筛选</span>
                    </span>
                  </span>
                  <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
                </VBtn>
                <div class="manage-actions">
                  <VBtn variant="text" size="small" type="button" class="manage-delete" :loading="pendingProviderDeletes.has(p.id)" :disabled="pendingProviderDeletes.has(p.id)" @click="askDeleteProvider(p.id)" :aria-label="`删除 ${providerDisplayName(p)}`">删除</VBtn>
                </div>
              </li>
            </ul>
            <p v-else-if="reads.providers.ready" class="manage-empty">还没有渠道</p>
            <div v-if="reads.providers.error" class="row">
              <p class="status" role="alert">{{ reads.providers.error }}</p>
              <VBtn v-if="only === 'provider'" variant="text" size="small" @click="openRequestedProvider">重试</VBtn>
            </div>
            <p v-else-if="quickProviderMissing" class="status" role="alert">所选渠道已不存在，可以从列表选择其他渠道。</p>
            <p v-if="routesStatus" class="status" role="status">{{ routesStatus }}</p>
            </VTabsWindowItem>
            <VTabsWindowItem value="global" eager>
              <div v-if="globalRulesVisited" id="setting-global-model-rules" tabindex="-1"><ModelRulesEditor ref="globalRules" @saved="onModelRulesSaved" /></div>
            </VTabsWindowItem>
            </VTabsWindow>
          </div>
          <ProviderEditor
            ref="providerEditor"
            v-if="editProvider"
            v-show="providerTab === 'list'"
            :key="providerEditorKey"
            :visible="tab === 'provider' && providerTab === 'list'"
            :provider="editProvider === 'new' ? null : editProvider"
            :ask="ask"
            @close="closeProviderEditor"
            @saved="onProviderSaved"
            @model-saved="onModelRulesSaved"
          />
          <p v-if="editProvider && providerTab === 'list' && reads.providers.error" class="status" role="alert">{{ reads.providers.error }}</p>
        </section>
        <section v-if="visited.has('agent')" v-show="tab === 'agent'" id="panel-agent" class="panel">
          <p v-if="reads.agents.error" class="status" role="alert">{{ reads.agents.error }}</p>
          <RequestLoading v-if="awaitingFirstRead('agents')" label="读取智能体…" />
          <template v-else-if="reads.agents.ready && !editAgent">
            <div class="panel-head">
              <h3>智能体</h3>
              <span class="head-btns">
                <VBtn variant="text" size="small" type="button" :loading="importingCartridge" :disabled="importingCartridge" @click="cartridgeInput?.click()" title="导入智能体文件（JSON；提示词片段会一起带进来）">导入智能体…</VBtn>
                <input ref="cartridgeInput" type="file" accept=".json" hidden @change="importCartridge" />
                <VMenu location="bottom end" origin="top end">
                  <template #activator="{ props: activatorProps }">
                    <VBtn v-bind="activatorProps" color="primary" variant="flat" size="small" type="button">新建</VBtn>
                  </template>
                  <VList density="compact">
                    <VListItem title="传统智能体" subtitle="人设 + 提示词片段 + 能力" @click="startNewAgent('prompt')" />
                    <VListItem title="FlowAgent" subtitle="用节点图编排多个智能体" @click="startNewAgent('flow')" />
                  </VList>
                </VMenu>
                <VSelect v-model="presetPick" :items="presetOptions" item-title="label" item-value="value" title="从模板创建" density="compact" variant="outlined" hide-details @update:model-value="presetNew" />
              </span>
            </div>
            <p class="hint">每个智能体 = 一份人设 + 一组能力开关；会话在顶栏切换使用哪一个。</p>
            <p class="action-note">「从模板创建」只写入初始内容；导入智能体文件会把它引用的提示词片段一起带进来。</p>
            <p v-if="cartridgeStatus" class="status" role="status">{{ cartridgeStatus }}</p>
            <p v-if="agentCopyStatus" class="status" role="status">{{ agentCopyStatus }}</p>
            <RequestLoading v-if="libraryRefreshes.agent && !importingCartridge" label="刷新智能体列表…" />
            <ul v-if="agents.length" id="agent-list" class="settings-list" aria-label="智能体">
              <li v-for="a in agents" :key="a.id" class="settings-list-row">
                <VBtn type="button" variant="text" class="settings-list-entry manage-entry" @click="editExistingAgent(a)">
                  <span class="settings-list-copy">
                    <span class="manage-meta manage-name">
                      <strong>{{ a.name || a.id }}</strong>
                      <span v-if="a.id === curDefault" class="manage-default">默认</span>
                    </span>
                    <span class="manage-meta">
                      <code>{{ a.id }}</code>
                      <span :title="agentTypeTitle(a)">{{ agentType(a) }}</span>
                    </span>
                    <span v-if="a.description" class="manage-description" :title="a.description">{{ a.description }}</span>
                  </span>
                  <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
                </VBtn>
                <div class="manage-actions">
                  <VBtn variant="text" size="small" type="button" :loading="pendingAgentCopies.has(a.id)" :disabled="pendingAgentCopies.has(a.id)" :aria-label="`复制 ${a.name || a.id}`" @click.stop="copyAgent(a)">复制</VBtn>
                </div>
              </li>
            </ul>
            <p v-else class="manage-empty">没有可显示的智能体</p>
          </template>
          <template v-else-if="agentNeedsPresets && !reads.tavern.ready">
            <SettingsBack @back="closeAgentEditor" />
            <RequestLoading v-if="awaitingFirstRead('tavern')" label="读取可用的酒馆预设…" />
            <p v-else class="status" role="alert">{{ reads.tavern.error }}</p>
          </template>
          <AgentEditor
            v-else-if="editAgent"
            ref="agentEditor"
			:key="editAgent === 'new' ? `new-${editorReloadKey}` : `${editAgent.id}-${editorReloadKey}`"
            :agent="editAgent === 'new' ? null : editAgent"
			:conflict="agentConflict"
            :template="agentTemplate"
            :kind="editAgent === 'new' ? newAgentKind : (editAgent?.kind === 'flow' ? 'flow' : 'prompt')"
            :segments="segmentsLib"
            :presets="tavernPresets"
            :is-default="editAgent !== 'new' && editAgent?.id === curDefault"
            :ask="ask"
			:segment-rename="segmentRename"
			@edit-segment="editAgentSegment"
			@close="closeAgentEditor"
			@reload="reloadAgentEditor"
			@saved="onLibrarySaved('agent')"
          />

        </section>
        <section v-if="visited.has('prompt')" v-show="tab === 'prompt'" id="panel-prompt" class="panel">
          <p v-if="reads.agents.error" class="status" role="alert">{{ reads.agents.error }}</p>
          <RequestLoading v-if="awaitingFirstRead('agents')" label="读取提示词片段…" />
          <template v-else-if="reads.agents.ready && !editSeg">
            <div class="panel-head segment-library-head">
              <h3>片段库（{{ segmentsLib.length }}）</h3>
              <VBtn color="primary" variant="flat" size="small" type="button" @click="startNewSegment">新建片段</VBtn>
            </div>
            <p class="hint segment-library-hint">在智能体的提示词或能力里引用片段，即可复用同一段文字。</p>
            <p v-if="segmentCopyStatus" class="status" role="status">{{ segmentCopyStatus }}</p>
            <RequestLoading v-if="libraryRefreshes.prompt" label="刷新提示词片段…" />
            <ul v-if="segmentRows.length" class="settings-list" aria-label="提示词片段库">
              <li v-for="{ segment, excerpt, usage, source } in segmentRows" :key="segment.id" class="settings-list-row">
                <VBtn type="button" variant="text" class="settings-list-entry"
                  :aria-label="`${segment.builtin ? '查看内置片段' : '编辑片段'} ${segment.id}`" @click="editLibrarySegment(segment)">
                  <span class="settings-list-copy">
                    <span class="manage-meta manage-name">
                      <strong>{{ segment.id }}</strong>
                      <span v-if="segment.builtin || segment.imported" class="segment-origin">{{ segment.builtin ? "内置" : "导入" }}</span>
                    </span>
                    <span class="manage-description">{{ excerpt }}</span>
                    <span class="segment-meta">
                      <span v-if="source" :title="source">{{ source }}</span>
                      <span :title="usage">{{ usage }}</span>
                    </span>
                  </span>
                  <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
                </VBtn>
                <div class="manage-actions segment-actions">
                  <VBtn variant="text" size="small" type="button" :aria-label="`复制片段 ${segment.id}`" :title="`创建副本：${segment.id}`"
                    :loading="pendingSegmentCopies.has(segment.id)" :disabled="pendingSegmentCopies.has(segment.id)"
                    @click="copyPromptSegment(segment)">复制</VBtn>
                </div>
              </li>
            </ul>
            <p v-else class="manage-empty">还没有片段，点击「新建片段」创建。</p>
          </template>
          <SegmentEditor
            ref="segmentEditor"
            v-else-if="editSeg"
			:key="segmentEditorKey"
			:segment="editSeg === 'new' ? null : editSeg"
			:agents="agents"
            :ask="ask"
			:conflict="segmentConflict"
			@close="closeSegmentEditor"
			@saved="onPromptSegmentSaved"
			@reload="reloadSegmentEditor"
          />
        </section>
        <AppearancePane v-if="visited.has('appearance')" v-show="tab === 'appearance'" @prefs-saved="emit('prefs-saved')" />
        <section v-if="visited.has('session')" v-show="tab === 'session'" id="panel-session" class="panel">
          <p class="settings-lead">
            管理已有会话：点击一行回到对话，或导出、删除；也可以从对话记录文件新建会话。
          </p>
          <RequestLoading v-if="awaitingFirstRead('sessions')" label="读取会话列表…" />
          <h3 v-else-if="reads.sessions.ready">已有会话（{{ sessions.length }}）</h3>
          <ul v-if="sessions.length" id="session-mgr-list" class="settings-list" aria-label="已有会话">
            <li v-for="s in sessions" :key="s.id" class="settings-list-row">
              <VBtn class="settings-list-entry manage-entry" variant="text" type="button" @click="gotoSession(s.id)">
                <span class="settings-list-copy">
                  <strong>{{ sessionTitle(s.title) }}</strong>
                  <span class="manage-meta">
                    <span>{{ s.messages }} 条消息</span>
                    <span v-if="s.model" :title="`${s.provider}/${s.model}`">{{ s.model }}</span>
                  </span>
                </span>
                <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
              </VBtn>
              <div class="manage-actions">
                <VBtn variant="text" size="small" type="button" :loading="pendingSessionExports.has(s.id)" :disabled="pendingSessionExports.has(s.id)" @click="exportSessionRow(s)" :aria-label="`导出 ${sessionTitle(s.title)}`">导出</VBtn>
                <VBtn variant="text" size="small" type="button" class="manage-delete" :loading="pendingSessionDeletes.has(s.id)" :disabled="pendingSessionDeletes.has(s.id)" @click="askDropSession(s.id, s.title)" :aria-label="`删除 ${sessionTitle(s.title)}`">删除</VBtn>
              </div>
            </li>
          </ul>
          <p v-else-if="reads.sessions.ready" class="manage-empty">还没有会话</p>
          <p v-if="reads.sessions.error" class="status" role="alert">{{ reads.sessions.error }}</p>
          <div class="row" v-if="sessionMgrStatus"><span class="status" role="status">{{ sessionMgrStatus }}</span></div>
          <section class="settings-group">
            <h3 id="setting-import-json" tabindex="-1">导入 MicroChat 对话</h3>
            <div class="settings-group-body">
              <div class="io-head"><b>MicroChat 对话记录</b><i class="io-tag">.json</i></div>
              <p class="hint">本应用导出的对话记录：标题、每条消息的说话人和正文（消息里的状态块会保留，导回去后状态照常重算），以及这条会话当时使用的渠道、模型和智能体（本机没有那个智能体会提示，人设回落到内置默认）。</p>
              <p class="hint">导入只会<b>新建一条会话</b>，不会改动现有会话。</p>
              <div class="row">
                <VBtn color="primary" variant="flat" size="small" type="button" :loading="importingJSON" :disabled="importingJSON" @click="jsonInput?.click()">选择 .json 文件…</VBtn>
                <input ref="jsonInput" type="file" accept=".json" hidden @change="importJSONFile" />
                <span class="status" role="status">{{ jsonStatus }}</span>
              </div>
            </div>
          </section>
        </section>
        <SecurityPane v-if="visited.has('security')" v-show="tab === 'security'" />
        <ServerStatusPane v-if="tab === 'server'" />
        <UpdatePane v-if="visited.has('update')" v-show="tab === 'update'" :ask="ask"
          @prefs-saved="emit('prefs-saved')" @restart-ready="emit('restart-ready')" />
        <section v-if="visited.has('tavern')" v-show="tab === 'tavern'" id="panel-tavern" class="panel">
          <h3>酒馆</h3>
          <p class="hint">专门处理 SillyTavern 的预设、角色卡与聊天记录：预设可以解析并导入提示词片段，聊天记录可以导入成会话；角色卡转换还没接。</p>
          <section class="settings-group">
            <h3 id="setting-import-preset" tabindex="-1">原始 JSON 存档</h3>
            <div class="settings-group-body">
              <p class="hint">只保存文件的原始字节，不解析、不改写；导出时逐字节原样返回。解析与导入片段走每行的「解析与导入」。</p>
              <div class="row">
                <VBtn color="primary" variant="flat" size="small" type="button" :loading="importingTavern" :disabled="importingTavern" @click="tavernInput?.click()">导入原始 JSON…</VBtn>
                <input ref="tavernInput" type="file" accept=".json,application/json" hidden @change="importTavernPresetFile" />
                <span class="status" role="status">{{ tavernStatus }}</span>
              </div>
            </div>
            <RequestLoading v-if="awaitingFirstRead('tavern') || (tavernPresets.length && awaitingFirstRead('agents'))" label="读取酒馆预设与导入片段…" />
            <div v-else-if="tavernPresets.length" id="tavern-file-list">
              <VTable class="plist">
                <thead><tr><th>文件</th><th>大小</th><th>导入时间</th><th></th></tr></thead>
                <tbody><tr v-for="p in tavernPresets" :key="p.id">
                  <td data-label="文件" :title="p.filename">{{ p.filename }}</td>
                  <td data-label="大小">{{ sizeText(p.size) }}</td>
                  <td data-label="导入时间">{{ timeText(p.created_at) }}</td>
                  <td data-label="操作" class="ops">
                    <VBtn variant="text" size="small" type="button" title="解析预览 / 有效内容与导入 / 原始 JSON" @click="inspectTavernPreset(p)">解析与导入</VBtn>
                    <VBtn variant="text" size="small" type="button" :loading="pendingTavernDownloads.has(p.id)" :disabled="pendingTavernDownloads.has(p.id)" @click="downloadTavernPreset(p)">导出</VBtn>
                    <VBtn color="error" variant="text" size="small" type="button" :loading="pendingTavernDeletes.has(p.id)" :disabled="!reads.agents.ready || pendingTavernDeletes.has(p.id)" @click="removeTavernPreset(p)">删除</VBtn>
                  </td>
                </tr></tbody>
              </VTable>
            </div>
            <p v-else-if="reads.tavern.ready" class="hint">还没有导入原始文件。</p>
            <p v-if="reads.tavern.error" class="status" role="alert">{{ reads.tavern.error }}</p>
            <p v-if="tavernPresets.length && reads.agents.error" class="status" role="alert">{{ reads.agents.error }}</p>
          </section>
          <section class="settings-group">
            <h3 id="setting-import-st" tabindex="-1">导入 SillyTavern 聊天记录</h3>
            <div class="settings-group-body">
              <div class="io-head"><b>SillyTavern 聊天记录</b><i class="io-tag">.jsonl</i></div>
              <p class="hint">SillyTavern 导出的聊天记录（一行一条）。只读取说话人、正文、思考过程和时间，其余内容会丢掉。</p>
              <div class="row">
                <VBtn color="primary" variant="flat" size="small" type="button" :loading="importingST" :disabled="importingST" @click="stInput?.click()">选择 .jsonl 文件…</VBtn>
                <input ref="stInput" type="file" accept=".jsonl,.json,.txt" hidden @change="importSTFile" />
                <span class="status" role="status">{{ importStatus }}</span>
              </div>
              <label class="field"><span>标题</span><VTextField density="compact" variant="outlined" hide-details v-model="importTitle" placeholder="留空 = 用第一句话自动起名" /></label>
            </div>
          </section>
        </section>
          <section v-if="tab === 'runner'" id="setting-runner" tabindex="-1" class="panel">
            <h3>Runner 接入</h3>
            <p class="hint">在工作机上启动 <code>agent-runner</code>，并传入 MicroChat 的部署地址。连接后可在左栏「项目」展开设备信息。</p>
          </section>
      </div>
      </div>
    </div>
    <TavernInspector
      v-if="tab === 'tavern' && inspectingPreset"
      :key="inspectingPreset.id"
      :preset="inspectingPreset"
      :segments="segmentsLib"
      :segments-ready="reads.agents.ready"
      @close="inspectingPreset = null"
      @imported="onPresetSegmentImported"
    />
  </section>
</template>

<style scoped>
.manage-meta { display: flex; align-items: baseline; flex-wrap: wrap; min-width: 0; gap: 0.2em 0.75em; color: var(--md-on-surface-variant); font-size: var(--md-type-label-medium); }
.manage-name { font-size: inherit; }
.manage-name code { font-size: var(--md-type-label-medium); }
.manage-description { color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow: hidden; }
.manage-default { color: var(--md-primary); font-size: var(--md-type-label-medium); }
.manage-actions { display: flex; flex: none; gap: calc(var(--chat-space) / 4); padding-inline-end: calc(var(--chat-space) / 2); }
#app .manage-actions .v-btn { min-width: 0; min-height: var(--chat-control); padding-inline: calc(0.75 * var(--chat-space)); color: var(--md-on-surface-variant); font-size: var(--md-type-label-large); letter-spacing: normal; }
#app .manage-actions .manage-delete:is(:hover, :focus-visible) { color: var(--md-error); }
.manage-empty { color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); }
#settings-view .segment-library-head { flex-direction: row; align-items: center; }
.segment-library-hint { margin-block: 0 var(--chat-space); }
.segment-origin { padding-inline: 0.45em; border-radius: var(--md-shape-xs); color: var(--md-on-secondary-container); background: var(--md-secondary-container); font-size: var(--md-type-label-small); white-space: nowrap; }
.segment-meta { display: flex; flex-wrap: wrap; gap: 0 calc(1.5 * var(--chat-space)); color: var(--md-on-surface-variant); font-size: var(--md-type-label-medium); }
.segment-meta > span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#app .segment-actions .v-btn { min-width: var(--md-touch-target); min-height: var(--md-touch-target); }
</style>
