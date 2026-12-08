<script setup lang="ts">
// App.vue —— 三栏骨架 + 全部接线（原 main.js + 九个桥，合一）。
// 组件直接挂模板，ref 直调实例方法，不再经 *-vue.js 桥 / mount.js。
import { ref, shallowRef, reactive, computed, watch, onMounted, onUnmounted, nextTick, provide, useTemplateRef } from "vue";
import { VApp, VBtn, VTabsWindow, VTabsWindowItem } from "vuetify/components";
import { ICONS } from "./assets/icons.ts";
import { createApi, probeHealth } from "./api/client.ts";
import { parseCommand, filterCommands } from "./utils/commands.ts";
import { uuidv7 } from "./utils/ids.ts";
import { buildChatRows, olderCount, editRerollTarget, latestPromptFor } from "./utils/chatrows.ts";
import { applyBackground } from "./utils/background.ts";
import { installViewportFit } from "./utils/viewport.ts";
import { thinkingOptions, thinkingLevelsForModel } from "./utils/thinking.ts";
import { forgetWindow } from "./utils/windowcache.ts";
import { createSessionDrafts, type DraftReceipt } from "./utils/sessionDrafts.ts";
import { sharedApi, previewOn, payloadPreviewOn, wantsSend, apiBaseCandidates, saveNetPrefs, lastSessionId, saveLastSession, commandMenuOn, applyTextScale, applyFonts, chromeHideOn, syncPrefs, prefsSnapshot, userName as macroUserName } from "./utils/prefs.ts";
import { macroMap } from "./utils/macros.ts";
import { formatDebugPayload } from "./utils/flow.ts";
import { deletionPlanSummary, modelKey, modelLabel, parseModelKey, providerDisplayName } from "./utils/format.ts";
import ChatControls from "./components/ChatControls.vue";
import ContextRing from "./components/ContextRing.vue";
import AgentMenu from "./components/AgentMenu.vue";
import AccountPane from "./components/AccountPane.vue";
import ImageWorkspace from "./components/ImageWorkspace.vue";
import SessionBar from "./components/SessionBar.vue";
import RunnerConversation from "./components/RunnerConversation.vue";
import RunnerProjectDialog from "./components/RunnerProjectDialog.vue";
import SidebarToggle from "./components/SidebarToggle.vue";
import AnswerTranscript from "./components/AnswerTranscript.vue";
import MessageBubble from "./components/MessageBubble.vue";
import SummaryCard from "./components/SummaryCard.vue";
import SummaryEditor from "./components/SummaryEditor.vue";
import MessageEditor from "./components/MessageEditor.vue";
import Composer from "./components/Composer.vue";
import ContextWorkspace from "./components/ContextWorkspace.vue";
import Toast from "./components/Toast.vue";
import SettingsModal from "./components/SettingsModal.vue";
import SessionSettings from "./components/SessionSettings.vue";
import Overlays from "./components/Overlays.vue";
import UpdateBar from "./components/UpdateBar.vue";
import { useTypewriter } from "./composables/useTypewriter.ts";
import { useImageJobs } from "./composables/useImageJobs.ts";
import { useTasks } from "./composables/useTasks.ts";
import { useSidePanels } from "./composables/useSidePanels.ts";
import { useChrome } from "./composables/useChrome.ts";
import { useOverlayLayout } from "./composables/useOverlayLayout.ts";
import { useSettingsView } from "./composables/useSettingsView.ts";
import { provideChatMenus } from "./composables/useChatMenu.ts";
import { useModelsAgents } from "./composables/useModelsAgents.ts";
import { createAgentsLibraryResource } from "./composables/agentsLibrary.ts";
import { useAppUpdate } from "./composables/useAppUpdate.ts";
import { useSessionWindow } from "./composables/useSessionWindow.ts";
import { useAndroidAppBack } from "./composables/useAndroidAppBack.ts";
import { useTurnStream } from "./composables/useTurnStream.ts";
import { useReroll } from "./composables/useReroll.ts";
import { usePreview } from "./composables/usePreview.ts";
import { useCommands } from "./composables/useCommands.ts";
import { useContextWorkspace } from "./composables/useContextWorkspace.ts";
import { useLiveSync } from "./composables/useLiveSync.ts";
import { provideRunnerControl } from "./composables/useRunnerControl.ts";
import type { LiveSessionEvent } from "./api/types.ts";
import { useSessionActions } from "./composables/useSessionActions.ts";
import { useSessionIndex } from "./composables/useSessionIndex.ts";
import type {
  CreateImageRequest, CreateSessionRequest, DeletionPlan, FlowActiveNode, FlowRunTrace, Message,
  RunnerConversationTarget, RunnerConversationView, RunnerProjectAction, SessionStatus, SessionView, TurnStatus,
  Session, UpdateSessionRequest,
} from "./api/types.ts";
import type { ChatSummary } from "./utils/chatrows.ts";
import type {
  AppRow, ConfirmOptions, DraftPrefs, EditableSummary, PickerItem, QuickProvider, SessionInfo, ThinkPart,
} from "./types/app.ts";
import { errCode, errText } from "./types/app.ts";

type ConfirmText = (plan: DeletionPlan) => string;

const api = sharedApi();
const agentsLibrary = createAgentsLibraryResource(api);
applyBackground();
// 界面缩放（2026-10-28）：同样**开机第一帧就得对** —— 晚一帧就是"字先小一下再变大"的闪。
// 它写在根节点的 `style` 上（`--app-text-scale`），theme.css 的 body 字号吃这一格。
applyTextScale();
applyFonts();
// —— 组件 refs（直调实例方法，替代桥） ——
const toastRef = ref<InstanceType<typeof Toast> | null>(null);
const contextRingRef = ref<InstanceType<typeof ContextRing> | null>(null);
const payloadbarRef = ref<InstanceType<typeof ContextWorkspace> | null>(null);
const composerRef = ref<InstanceType<typeof Composer> | null>(null);
const overlaysRef = ref<InstanceType<typeof Overlays> | null>(null);
const settingsModalRef = useTemplateRef<InstanceType<typeof SettingsModal>>("settingsModal");
const activeChatMenu = provideChatMenus();
// 整列共享一个媒体查询，切换布局时同步收起旧的操作菜单。
const actionLayout = typeof window === "undefined" ? undefined : window.matchMedia?.("(max-width: 700px), (pointer: coarse)");
const compactActions = shallowRef(actionLayout?.matches ?? false);
const syncActionLayout = (event: MediaQueryListEvent) => { compactActions.value = event.matches; };
onMounted(() => actionLayout?.addEventListener?.("change", syncActionLayout));
onUnmounted(() => actionLayout?.removeEventListener?.("change", syncActionLayout));
// 命令菜单（输入框左侧 ☰ 与 "/" 浮层）：默认关（移动端碍事，2026-10-17 用户定）；
// 设置 → 外观里改了立刻生效（不刷新）—— 偏好住服务器（`prefs.json`），这里是它的活视图。
const cmdMenu = ref(commandMenuOn());
// 宏值变化后让消息列与顶栏面板重算（prefs 缓存不是 Vue 响应式）。
const macroRev = ref(0);
const toast = (t: string, k = "") => toastRef.value?.push(t, k);
// 调试打印节点要弹 Toast；给所有子组件一个统一出口（设置里的 FlowEditor 也拿得到）。
provide("toast", toast);
// 任务面板轮询：busyIds 给左栏，快照给输入栏圆环；取消时对齐两族重摇。
const {
  busyIds,
  cancelingTasks,
  refreshTasks,
  cancelTask,
  cancelQueue,
  startPolling: startTasksPolling,
  stopPolling: stopTasksPolling,
} = useTasks({
  api,
  toast,
  contextRingRef,
  onCanceled: () => { void refreshRerolls(); },
});

const {
  leftHidden,
  leftDrawerMode,
  workspace,
  selectWorkspace,
  toggleLeft,
  closeLeftDrawer,
  install: installSidePanels,
  uninstall: uninstallSidePanels,
} = useSidePanels({
  isOverlayOpen: () => !!(activeChatMenu.value || overlaysRef.value?.isPaletteOpen() || overlaysRef.value?.isPickerOpen()),
  onWorkspaceContext: () => refreshContextLazy(),
});

const { settingsOpen, settingsOnly, openSettings, openManage, closeSettings, backToChat } = useSettingsView({ closeLeftDrawer });

watch([settingsOpen, workspace], () => { activeChatMenu.value = null; });

const { resetChrome, onMessagesScroll } = useChrome();

const { liftOverlays, install: installOverlayLayout, uninstall: uninstallOverlayLayout } = useOverlayLayout();
// askConfirm：给设置/子编辑器用的全局确认框（与左栏删除同一个口 —— "不可逆的删除先摊开"）。
function askConfirm(text: string, options?: ConfirmOptions): Promise<boolean> {
  return overlaysRef.value?.confirmAsk(text, options) ?? Promise.resolve(false);
}
// onPickAction：浮层"选中某项"的回执（动作在浮层里选好，这里执行 + 统一兜错）。
// ⚠ 别把它写回模板内联（`(a, it) => Promise.resolve(a(it))…`）：模板里的 `Promise` 会被编译成
// `_ctx.Promise`（实例代理上不存在）⇒ 点击那一刻当场 TypeError、被 Vue 吞掉，动作永远不执行
// （踩过：picker 的鼠标点击从写下那天就是死的，键盘路径绕开了它所以一直没暴露）。
function onPickAction(action: (item: PickerItem) => unknown, item: PickerItem): void {
  Promise.resolve(action(item)).catch((err) => toast(`操作失败：${errText(err)}`, "error"));
}
// 更新生命周期（PWA 壳 + 后端 git）搬进 composable；App 只留模板绑定。
const {
  reloadSeconds, backendUpdate, backendUpdateMessage, backendUpdating,
  scheduleReload, startUpdatePolling, runBackendUpdate,
} = useAppUpdate({ api, toast, askConfirm });

// 服务器是**偏好的权威**：先用本地镜像铺第一帧，再问服务器；失败只 toast。
syncPrefs()
  .then(() => { applyBackground(); cmdMenu.value = commandMenuOn(); macroRev.value += 1; brandPrefs.value = prefsSnapshot(); })
  .catch((err) => toast(`界面偏好读取失败：${errText(err)}`, "error"))
  .finally(() => { startUpdatePolling(); });

// —— 会话状态 ——
// 会话列表缓存（2026-11-05，高延迟优化）：从前每点一条会话都要先 `GET /sessions`
// 才轮到消息窗口 —— 远端 1s+ 时那一整个 RTT 什么也没画，而列表本来就在屏幕上。
// 缓存只当"先用着的快照"：进会话后按需在后台补一次（见 enterSession），不拿它当真相。
const brandPrefs = ref(prefsSnapshot());
const accountOpen = ref(false);
const sidebarMode = shallowRef<"chat" | "image" | "project">("chat");
const runnerTarget = shallowRef<RunnerConversationTarget | null>(null);
const runnerInitial = shallowRef<RunnerConversationView>();
const runnerProjectTask = shallowRef<RunnerProjectAction>();
const runnerOnline = shallowRef<boolean | null>(null);
const runnerTargetKey = computed(() => {
  const target = runnerTarget.value;
  return target ? JSON.stringify([target.runner_id, target.agent_id, target.workspace_id, target.session_id]) : "";
});
const imageOpened = shallowRef(false);
const imageDraft = shallowRef(0);
const imageWorkGroup = shallowRef<string | null>();
const imageTab = shallowRef<"work" | "gallery">("work");
const mainWorkspaceVisible = computed(() => !settingsOpen.value && !accountOpen.value);
const chatVisible = computed(() => mainWorkspaceVisible.value && sidebarMode.value === "chat");
const projectVisible = computed(() => mainWorkspaceVisible.value && sidebarMode.value === "project");
const imageVisible = computed(() => mainWorkspaceVisible.value && sidebarMode.value === "image");
const imageJobs = useImageJobs(imageVisible);
const { history: imageHistory, current: imageCurrent, reading: imagesReading, nextBefore: imagesNextBefore, historyError: imagesError } = imageJobs;
const imageEntries = computed(() => imageCurrent.value ? [imageCurrent.value, ...imageHistory.value] : imageHistory.value);
const imageGroupId = computed(() => imageWorkGroup.value === undefined
  ? imageEntries.value[0]?.group_id : imageWorkGroup.value);
const imageWorkJob = computed(() => imageEntries.value.find((job) => job.group_id === imageGroupId.value));
watch([sidebarMode, accountOpen], () => { activeChatMenu.value = null; });
watch(projectVisible, (visible) => { if (!visible) runnerProjectTask.value = undefined; });

function selectSidebarMode(mode: typeof sidebarMode.value): void {
  const previousMode = sidebarMode.value;
  sidebarMode.value = mode;
  if (mode === "image") imageOpened.value = true;
  if (previousMode === "image" || mode === "image" || previousMode === "project" || mode === "project") {
    accountOpen.value = false;
    closeSettings();
  }
}

function openRunnerSession(target: RunnerConversationTarget, initial?: RunnerConversationView): void {
  runnerInitial.value = initial;
  runnerTarget.value = target;
  selectSidebarMode("project");
  accountOpen.value = false;
  closeSettings();
  closeLeftDrawer();
}

function finishRunnerProject(view: RunnerConversationView, task: RunnerProjectAction): void {
  runnerProjectTask.value = undefined;
  if (task.action !== "create" || !view.session_id || sidebarMode.value !== "project") return;
  openRunnerSession({
    runner_id: task.runner_id, agent_id: task.agent_id, workspace_id: task.workspace_id, session_id: view.session_id,
    title: view.title?.trim() || "未命名会话", runnerName: task.runnerName, agentName: task.agentName, workspaceName: task.workspaceName,
  }, view);
}

function newImageDraft(): void {
  selectSidebarMode("image");
  imageWorkGroup.value = null;
  imageTab.value = "work";
  imageDraft.value++;
}

function openImageJob(id: string): void {
  selectSidebarMode("image");
  imageWorkGroup.value = id;
  imageTab.value = "work";
}

async function submitImage(request: CreateImageRequest): Promise<void> {
  const draft = imageDraft.value;
  const selected = imageWorkGroup.value;
  const job = await imageJobs.submit({ ...request, source_image_id: request.source_image_id ?? imageWorkJob.value?.id });
  if (job && imageTab.value === "work" && draft === imageDraft.value && selected === imageWorkGroup.value) {
    imageWorkGroup.value = job.group_id;
  }
}

function toggleLeftFromButton(event: MouseEvent): void {
  toggleLeft();
  // 键盘激活会让原入口消失；焦点跟着可用的另一个入口走。
  if (event.detail === 0) void nextTick(() => {
    document.getElementById(leftHidden.value ? "sidebar-open" : "toggle-left")?.focus({ preventScroll: true });
  });
}
const pendingFavoriteIds = new Set<string>();
const sessionIndex = useSessionIndex(api);
const { sessions: sessionsCache, loading: sessionsLoading, refreshing: sessionsRefreshing } = sessionIndex;
const SESSIONS_FRESH_MS = 10_000;
// 回看缓存（2026-11-05 用户定）：每条会话上一屏的窗口快照（LRU、最多 8 条）。
// 切回去先把这屏画出来（0 RTT），再后台对账 —— 见 enterSession 与 windowcache.js。
// localRev：本地的"消息列已经变了"计数（乐观发送 / 编辑 / 删除…）。
// 后台对账在落屏前比一次：期间人动过 ⇒ 这一发作废，别拿旧快照覆盖刚画上去的字。
let localRev = 0;
// pendingSends：正在等 202 的发送数。乐观气泡已经上屏、但服务端还没落库 ——
// 这时候落到屏上的窗口快照可能**还没有**那句，必须把它判成"旧"。
let pendingSends = 0;
// 会话世代：进会话/回草稿就 +1。所有会话域的异步续写都在 await 后核对本世代，对不上就丢 ——
// 没有这道闸，快速切会话时迟到的 A 续写会覆掉已切到的 B 的抬头与消息列（实测复现过：
// 顶栏 A、高亮 B、气泡 A —— 界面被撕成三份）。
let epoch = 0;
// 草稿态（DeepSeek 网页版行为，2026-10-09 定）：＋/开机/`/new` 只开一张**客户端草稿**，库里没有行；
// 首条发送才 POST /sessions（带上草稿里选好的 provider/model/agent）。
// ⚠ HACK（刻意，全项目唯一的口子）：草稿**铸一枚 UUIDv7** 当将来那会话的 id —— 预演
// （POST /outgoing 临时会话）拿它进请求头，建会话时把同一个值交给 POST /sessions
// ⇒ 预演的那一发给真发的那一发逐字节一致。别扩散（消息/摘要的 id 仍是服务端铸）。
// 要会话的命令（compact/cut/reroll…）在草稿里明确拒绝（needsSession 标在 commands.js 的表上）。
type Selection = { kind: "draft" | "session"; id: string };
const selection = shallowRef<Selection>();
const sessionID = computed(() => selection.value?.kind === "session" ? selection.value.id : null);
const draft = computed(() => selection.value?.kind === "draft");
const draftPrefs = reactive<DraftPrefs>({ provider: "", model: "", modelSelected: false, agent: "", thinking_level: "", native_tools_disabled: [] });
let draftId: string | null = uuidv7();
const fallbackDraftAgent = shallowRef("");
const startupComposerKey = lastSessionId() || draftId;
const composerKey = computed(() => selection.value?.id ?? startupComposerKey);
const sessionInfo = computed<SessionInfo>(() => {
  if (!draft.value) return sessionsCache.value.find((item) => item.id === sessionID.value) ?? {};
  return {
    id: "", provider: draftPrefs.provider, model: draftPrefs.model,
    agent_id: draftPrefs.agent || agentsLibrary.snapshot.value?.default_agent || fallbackDraftAgent.value,
    thinking_level: draftPrefs.thinking_level, native_tools_disabled: draftPrefs.native_tools_disabled,
  };
});
watch(() => sessionInfo.value.title, (title) => { document.title = title ? `${title} - MicroChat` : "MicroChat"; });
const sessionDrafts = createSessionDrafts();
const pendingDraftSubmission = shallowRef<string | null>(null);

// 出站预演只有一处：载荷、草稿第一句、压缩载荷。App 只把结果交给右栏。
const { inputPreview, compactPreviewLoading, resetPreviews, previewPayload, refreshPreview, previewCompactPayload } = usePreview({
  api,
  toast,
  getEpoch: () => epoch,
  getSessionID: () => sessionID.value,
  isDraft: () => draft.value,
  getDraftId: () => draftId,
  draftPrefs,
  getText: () => sessionDrafts.get(composerKey.value),
  payloadbarRef,
  previewOn,
});

const { vueAgents, vueModels, modelGroups, fillModelSelect, fillAgentSelect, agentLabelOf, refreshAgents } = useModelsAgents({
  api, agentsLibrary, toast,
});
const selectedModel = computed(() => {
  const { provider, model } = sessionInfo.value;
  return provider && model ? modelKey(provider, model) : "";
});
const statusAgent = computed(() => agentLabelOf(sessionInfo.value.agent_id));
watch([statusAgent, () => agentsLibrary.snapshot.value], () => {
  paintStatusline();
  refreshPreview();
});
const persistedSession = computed(() => sessionIndex.persisted.value.find((item) => item.id === sessionID.value));
watch(persistedSession, (next, previous) => {
  if (!next || next.id !== previous?.id) return;
  if (next.provider === previous.provider && next.model === previous.model && next.agent_id === previous.agent_id &&
      next.system_prompt === previous.system_prompt && next.thinking_level === previous.thinking_level &&
      JSON.stringify(next.native_tools_disabled) === JSON.stringify(previous.native_tools_disabled) &&
      JSON.stringify(next.request_overrides) === JSON.stringify(previous.request_overrides)) return;
  void refreshContextUsage(next.id);
  refreshContextLazy(false);
  refreshPreview();
  void refreshFlowCalls();
});

async function selectSessionModel(value: string): Promise<void> {
  const selected = parseModelKey(value);
  if (!selected) return;
  if (draft.value) {
    Object.assign(draftPrefs, selected, { modelSelected: true });
    refreshPreview();
    return;
  }
  const sid = sessionID.value;
  if (!sid) return;
  try {
    await patchSession(sid, selected);
  } catch (err) {
    toast(`换模型失败：${errText(err)}`, "error");
  }
}

const defaultModel = shallowRef("");
const savingModelDefault = shallowRef("");
let modelDefaultRevision = 0;
async function readModelDefault(): Promise<void> {
  if (savingModelDefault.value) return;
  const revision = ++modelDefaultRevision;
  const defaults = await api.getDefaults().catch(() => null);
  if (defaults && revision === modelDefaultRevision) {
    defaultModel.value = defaults.provider && defaults.model ? modelKey(defaults.provider, defaults.model) : "";
  }
}
async function saveModelDefault(value: string): Promise<void> {
  const target = parseModelKey(value);
  if (!target || savingModelDefault.value || value === defaultModel.value) return;
  modelDefaultRevision++;
  savingModelDefault.value = value;
  try {
    await api.putDefaults(target);
    defaultModel.value = value;
    toast("已设为新会话默认模型", "ok");
  } catch (err) {
    toast(`保存默认模型失败：${errText(err)}`, "error");
  } finally {
    savingModelDefault.value = "";
  }
}
// 思考档位：Session 上的显式值（空 = 跟随模型默认）。能选哪些档由模型清单里的
// `thinking_levels` 决定（后端 providers.ThinkingLevels 的唯一权威）—— 前端不另抄模型表。
const thinkingLevels = computed(() => {
  if (sessionInfo.value.provider === "dummy") return [];
  return thinkingLevelsForModel(vueModels.value, sessionInfo.value.provider, sessionInfo.value.model);
});
const thinkingChoices = computed(() => {
  const levels = thinkingLevels.value;
  return levels.length ? thinkingOptions(levels) : [];
});
// 当前模型可用的 provider-native 工具数（来自 GET /models 的 model_define_rules 派生）。
// 草稿与真会话都读 sessionInfo；模型清单未到时显示「工具：无」，不猜。
const currentModelRow = computed(() => {
  const provider = String(sessionInfo.value.provider ?? "");
  const model = String(sessionInfo.value.model ?? "");
  if (!provider || !model) return null;
  return vueModels.value.find((m) => m.provider === provider && m.upstream_id === model) ?? null;
});
// 规则给的是**可用**工具；会话里的 native_tools_disabled 是用户手动关掉的。
const currentAllTools = computed<string[]>(() => [
  ...(currentModelRow.value?.server_tools ?? []),
  ...(currentModelRow.value?.local_tools ?? []),
].filter(Boolean));
type ComposerRequest = "agent" | "thinking" | "tools" | "stop";
const composerRequests = reactive(new Set<string>());
function composerRequestKey(action: ComposerRequest): string {
  return `${composerKey.value}:${action}`;
}
function composerRequestPending(action: ComposerRequest): boolean {
  return composerRequests.has(composerRequestKey(action));
}
async function runComposerRequest(action: ComposerRequest, run: () => Promise<void>): Promise<void> {
  const key = composerRequestKey(action);
  if (composerRequests.has(key)) return;
  composerRequests.add(key);
  try { await run(); }
  finally { composerRequests.delete(key); }
}
function selectSessionAgent(id: string): void {
  if (!id) return;
  if (draft.value) {
    draftPrefs.agent = id;
    return;
  }
  const sid = sessionID.value;
  if (!sid) return;
  void runComposerRequest("agent", async () => {
    try { await patchSession(sid, { agent_id: id }); }
    catch (err) { toast(`换助手失败：${errText(err)}`, "error"); }
  });
}
async function toggleNativeTool(id: string, enabled: boolean): Promise<void> {
  if (!id) return;
  const next = (sessionInfo.value.native_tools_disabled ?? []).filter((item) => item !== id);
  if (!enabled) next.push(id);
  if (draft.value) {
    draftPrefs.native_tools_disabled = next;
    refreshPreview();
    return;
  }
  const sid = sessionID.value;
  if (!sid) return;
  await runComposerRequest("tools", async () => {
    const change = { native_tools_disabled: next };
    try { await patchSession(sid, change, change); }
    catch (err) { toast(`工具选择保存失败：${errText(err)}`, "error"); }
  });
}
const currentThinking = computed(() => sessionInfo.value.thinking_level ?? "");
async function setThinking(level: string): Promise<void> {
  const next = level ?? "";
  if (draft.value) {
    draftPrefs.thinking_level = next;
    refreshPreview();
    return;
  }
  const sid = sessionID.value;
  if (!sid || next === currentThinking.value) return;
  await runComposerRequest("thinking", async () => {
    const change = { thinking_level: next };
    try { await patchSession(sid, change, change); }
    catch (err) { toast(`思考等级保存失败：${errText(err)}`, "error"); }
  });
}
const messagesPane = useTemplateRef<HTMLElement>("messages-pane");
// 消息窗口的取数/分页/摘要展开/预取都在 composable；App 只关心“当前会话”这一层。
const {
  vueMessages, vueSegments, loadingSession, loadingMore, windowLimit, windowFrom, summaryMsgs, summaryErrors, openSummaries, windowCache,
  toRow, loadWindow, reloadWindow, reloadWindowKeepingScroll, loadMore, prefetchSession,
  restoreCachedWindow, hasHistoryRevision, onSummaryToggle, resetWindowRequests, applyMessageDeletion,
  rememberReadingPosition, restoreReadingPosition, forgetReadingPosition,
  awayFromLatest, hasNewReply, onReadingScroll, jumpToLatest, resetReadingTail, noteNewReply,
} = useSessionWindow({
  api,
  toast,
  getSessionID: () => sessionID.value,
  getEpoch: () => epoch,
  getLocalRev: () => localRev,
  isDraft: () => draft.value,
  canReconcile: () => pendingSends === 0,
  pane: messagesPane,
  onWindowLoaded: () => { if (treeVisible.value) refreshTree(false); },
});
// 模型能力变化时清除不再支持的档位；会话加载期间只展示服务端快照。
watch([selectedModel, () => thinkingLevels.value.join(" "), loadingSession], ([, , loading]) => {
  const current = currentThinking.value;
  const levels = thinkingLevels.value;
  if (!loading && current && levels.length && !levels.includes(current)) void setThinking("");
});

watch(() => chatVisible.value && workspace.value === "chat", (visible) => {
  if (visible) restoreReadingPosition();
  else rememberReadingPosition();
});

function forgetConversation(id: string): void {
  sessionIndex.forget(id);
  forgetWindow(windowCache, id);
  forgetReadingPosition(id);
  sessionDrafts.forget(id);
}

function onManagedSessionsChanged(deletedId?: string): void {
  if (deletedId) {
    forgetConversation(deletedId);
    if (deletedId === sessionID.value) { void startDraft(); return; }
  }
  void refreshSessionsBar();
}

// 会话级动作（覆盖 / Copy / 导出 / 删除）统一在这里，避免三处各写一遍列表刷新顺序。
const {
  saveRequestOverrides, savingRequestOverrides, copySessionFromBar, exportSessionFromBar, askDeleteSession, pendingSessionActions,
} = useSessionActions({
  api,
  toast,
  getSessionID: () => sessionID.value,
  getEpoch: () => epoch,
  patchSession,
  contextRingRef,
  overlaysRef,
  refreshSessionsBar,
  getSessionsCache: () => sessionsCache.value,
  enterSession,
  startDraft,
  backToChat,
  forgetCachedWindow: forgetConversation,
});
const vueStream = ref<{ id: string | null; text: string; reasoning: string }>({ id: null, text: "", reasoning: "" });
watch(() => vueStream.value.text, (text) => { if (text) noteNewReply(); });
// 流的完整目标由协议层持有，显字方式只决定当前上屏的前缀。
const streamEffect = computed(() => brandPrefs.value.stream_effect ?? "typewriter");
const { streamDisplay, setStreamTarget, waitTypewriter, resetTypewriter } = useTypewriter(streamEffect);
// 设置视图的"单独入口"："" = 完整设置（四个 tab）；"session" / "provider" = 只显示那一页，
// 从左侧栏底部的「会话 / 渠道」进来。两者共用同一个视图与同一份数据加载。
// **设置 = root 专属**（用户定，2026-10-10）：`is_admin` 才给进设置；其他用户的入口按钮也不给。
const compactDefault = ref<number | null>(null); // chat.compact_blocks（压缩面板输入框的占位提示）
// windowLimit：消息列首屏/加载更多一页多少段（chat.history_window；默认 5）。
function applyChatConfig(c: { compact_blocks?: number; history_window?: number } | null): void {
  compactDefault.value = c?.compact_blocks ?? null;
  const n = Number(c?.history_window);
  windowLimit.value = Number.isFinite(n) && n >= 1 ? Math.floor(n) : 5;
}
const sessionSettingsId = ref<string | null>(null);
const agentFocus = ref("");
const quickProvider = shallowRef<QuickProvider>();
const providerRevision = shallowRef(0);
const refreshingChannels = shallowRef(false);

function openQuickProvider(id?: string): void {
  quickProvider.value = id ? { kind: "edit", id } : { kind: "new" };
  openManage("provider");
}

function onModelsChanged(): void {
  providerRevision.value++;
  fillModelSelect(true);
}

async function refreshAllChannels(): Promise<void> {
  if (refreshingChannels.value) return;
  refreshingChannels.value = true;
  try {
    const results = await api.refreshProviders();
    const failed = results.filter((item) => item.error);
    const synced = results.filter((item) => !item.error && !item.skipped).length;
    if (synced) onModelsChanged();
    if (failed.length) {
      toast([`已刷新 ${synced} 个渠道的模型列表`, ...failed.map((item) => `${item.provider} 刷新失败：${item.error}`)].join("。"), "error");
    } else {
      toast(synced ? `已刷新 ${synced} 个渠道的模型列表` : "没有可刷新的模型列表", synced ? "ok" : undefined);
    }
  } catch (err) {
    toast(`刷新模型列表失败：${errText(err)}`, "error");
  } finally {
    refreshingChannels.value = false;
  }
}

function openAgentFlow(id: string): void {
  if (!id) return;
  agentFocus.value = id;
  openManage("agent");
}

// 离开设置时清掉聚焦，避免下次从普通入口进「智能体」又自动打开同一个编辑器。
watch(settingsOpen, (open) => {
  if (open) return;
  agentFocus.value = "";
  if (!quickProvider.value) return;
  quickProvider.value = undefined;
  nextTick(() => {
    if (!settingsOpen.value && (chatVisible.value || imageVisible.value)) {
      document.getElementById(imageVisible.value ? "image-model-btn" : "model-btn")?.focus({ preventScroll: true });
    }
  });
});

// —— 消息列 ——
// tmpKey：只给"还没进库"的气泡（乐观用户消息 / 流式占位）当 v-for key —— 不能共用 'stream'（重键）。
let tmpSeq = 0;
function tmpKey() { return `tmp-${++tmpSeq}`; }
function onChatScroll(): void {
  const el = messagesPane.value;
  if (!el || loadingSession.value) return;
  onReadingScroll();
  onMessagesScroll(el, !awayFromLatest.value);
}

function returnToLatest(): void {
  const el = messagesPane.value;
  if (!el) return;
  jumpToLatest();
  resetChrome(el);
  el.focus({ preventScroll: true });
}
function addMessage(who: string, text: string, cls: string, think: ThinkPart = undefined, messageId?: string | null): AppRow {
  const row: AppRow = {
    id: tmpKey(),
    who,
    role: cls === "user" ? "user" : "assistant",
    content: text,
    reasoning: typeof think === "string" ? think : think?.text,
    reasoningMs: typeof think === "string" ? undefined : think?.ms,
    messageId: messageId ?? undefined,
  };
  vueMessages.value.push(row);
  return vueMessages.value[vueMessages.value.length - 1];
}
// 乐观上屏的那句用户消息（2026-11-05，高延迟优化）：先画，等 202 回来再换成服务端那条
// （换的是**同一条消息**：服务端回的 `user` 带真 id/idx，编号与后续编辑/删除都认它）。
// 失败就撤掉，绝不留在屏幕上假装发过 —— "看到的"和"真发出去的"分家比慢更糟。
function settleOptimisticUser(row: AppRow, user?: Message | null): void {
  if (!user) return;
  const at = vueMessages.value.indexOf(row);
  if (at >= 0) vueMessages.value.splice(at, 1, toRow(user));
}
function dropOptimistic(row: AppRow): void {
  const at = vueMessages.value.indexOf(row);
  if (at >= 0) vueMessages.value.splice(at, 1);
}

function showTurnFailure(st: TurnStatus): void {
  if (st.phase !== "error" || !st.error) return;
  const id = `error-${st.message_id ?? "turn"}`;
  if (!vueMessages.value.some(row => row.id === id)) {
    vueMessages.value.push({ id, run_id: st.run_id, who: "助手", role: "assistant", status: "failed", content: st.error, noIdx: true });
  }
}
// 一轮落地后的共同收尾：流已经结束，这里只做“界面与后端对齐”。
async function onTurnFinished(sid: string, st: TurnStatus): Promise<void> {
  if (sessionID.value !== sid) return;
  const my = epoch;
  // 终帧到达时后端已写完：存档读取与显字收尾并行，只延后落屏。
  const windowReady = reloadWindowKeepingScroll({ beforeApply: waitTypewriter() });
  void refreshSessionsBar();
  void refreshContextUsage(sid);
  void refreshStateView(sid);
  if (!await windowReady || my !== epoch) return;
  resetTypewriter();
  if (st.phase === "error") {
    showTurnFailure(st);
    toast(`失败：${st.error || "未知"}`, "error");
  }
  refreshStatusline(st.phase, st.elapsed_ms, { withContext: false });
  refreshRerolls();
  if (previewOn()) void refreshHistoryPreview(false);
}
// 一轮生成的流（发送/SSE/轮询/step）在 composable；落库后的刷新仍在本文件。
const {
  startSendingBubble, send, resend, pollTurn, hasLivePoll,
} = useTurnStream({
  api,
  getSessionID: () => sessionID.value,
  getEpoch: () => epoch,
  vueMessages,
  vueStream,
  addMessage,
  settleOptimisticUser,
  dropOptimistic,
  tmpKey,
  composerRef,
  resetTypewriter,
  setStreamTarget,
  refreshStatusline,
  refreshTasks,
  bumpLocalRev: () => { localRev++; },
  beginPending: () => { pendingSends++; },
  endPending: () => { pendingSends--; },
  onTurnFinished,
});
// FlowAgent 的「重新生成」：不是候选列表，而是用当前历史重跑图并原地换尾条。
// 用户消息可能已被上一轮 output.user 改写；这里是历史事实，不能也不用“还原”。
async function regenerateNow(expectedId?: string | null): Promise<void> {
  const sid = sessionID.value;
  const openedAt = epoch;
  if (!sid || !currentAgentIsFlow.value || loadingSession.value) return;
  const row = vueMessages.value.at(-1);
  if (row?.role !== "assistant" || !row.messageId || row.stream || (expectedId && row.messageId !== expectedId)) {
    toast("会话末尾已变化，无法重新生成原回复", "error");
    return;
  }
  row.stream = true;
  row.phase = "waiting";
  row.content = "";
  row.reasoning = "";
  row.reasoningMs = null;
  row.tool = null;
  row.sources = [];
  localRev++;
  try {
    const accepted = await api.regenerate(sid);
    refreshTasks();
    if (openedAt !== epoch) return;
    await pollTurn(sid, accepted.turn.message_id, row);
  } catch (err) {
    if (openedAt !== epoch) return;
    row.stream = false;
    row.phase = "";
    localRev++;
    toast(`重新生成失败：${errText(err)}`, "error");
    await reloadWindow();
  }
}

// 打开消息编辑器（新窗口，2026-11-02 用户定）：不再在气泡里就地换 textarea。
// message 可以是消息列里的行，也可以是 /edit 从 vueMessages 里挑的原对象。
function openMessageEditor(message: AppRow, startWithReasoning = false): void {
  const mid = message?.messageId ?? message?.id;
  const sid = sessionID.value;
  if (!mid || !sid || loadingSession.value) return;
  // 重摇只认尾条 assistant：编辑它自己、或编辑它前面那条 user，才能「保存并重摇」。
  const rerollTargetId = editRerollTarget(vueMessages.value, mid);
  messageEditTarget.value = {
    key: ++editorKey, openedAt: epoch, sessionId: sid,
    message: { ...message, id: mid },
    startWithReasoning,
    rerollable: !!rerollTargetId,
    rerollTargetId,
  };
}
const stateLoading = shallowRef(false);
const stateError = shallowRef("");
const compactStarting = shallowRef(false);
const contextUsageLoading = shallowRef(false);
const contextUsageError = shallowRef("");
let contextUsageLoaded = false;
let contextUsageSeq = 0;
const undoSummaryAction = shallowRef<{ id: string; loading: boolean } | null>(null);
const summaryCandidateAction = shallowRef<{ id: string; action: "refresh" | "previous" | "next" } | null>(null);
let stateSeq = 0;
const {
  treeVisible, onPayloadTab, onPayloadPreview, onAdvancedDone,
  historyWire, historyLoading, historyError, treeLoading, treeError, macrosLoading, macrosError,
  resetContextRequests, refreshTree, refreshHistoryPreview, refreshMacros, refreshContextLazy,
} = useContextWorkspace({
  api,
  toast,
  getSessionID: () => sessionID.value,
  getEpoch: () => epoch,
  isDraft: () => draft.value,
  workspace,
  isFlow: () => currentAgentIsFlow.value,
  payloadbarRef,
  setMacros: (report) => contextRingRef.value?.setMacros(report),
  isVisible: () => chatVisible.value && workspace.value === "context",
  refreshStateView: async (id, foreground) => {
    const sid = id ?? sessionID.value;
    const my = epoch;
    await refreshStateView(sid, foreground);
    return my === epoch && sid === sessionID.value && !stateError.value;
  },
  getStateError: () => stateError.value,
  reloadWindow: () => reloadWindow(),
  payloadPreviewOn,
});
const outgoingWire = computed(() => inputPreview.value ? inputPreview.value.wire : historyWire.value);
const outgoingLoading = computed(() => inputPreview.value ? inputPreview.value.loading : historyLoading.value);
const outgoingError = computed(() => inputPreview.value ? inputPreview.value.error : historyError.value);

function resetSessionRequests(): void {
  messageEditTarget.value = null;
  summaryEditTarget.value = null;
  sessionSettingsId.value = null;
  resetWindowRequests();
  resetContextRequests();
  resetPreviews();
  stateLoading.value = false;
  stateError.value = "";
  compactStarting.value = false;
  undoSummaryAction.value = null;
  summaryCandidateAction.value = null;
  payloadbarRef.value?.setTables({});
  payloadbarRef.value?.setTree(null);
  payloadbarRef.value?.setCompactWire(null);
  contextUsageLoading.value = false;
  contextUsageError.value = "";
  contextUsageLoaded = false;
  contextRingRef.value?.setContext(null);
}
const lastMsgId = computed(() => vueMessages.value.at(-1)?.messageId ?? null);
// 最新 AI 回复对应的用户输入（A-B-C-D-E-F ⇒ E）——“编辑最新 Prompt”的入口目标。
const latestPromptId = computed(() => latestPromptFor(vueMessages.value));
// 重摇两族（消息 / 摘要）在 composable；模板只读它给出的状态与纯函数。
const {
  rerollState, summaryReroll, rerollStarting,
  isLive, bubbleContent, bubbleReasoning, rowDuration,
  refreshRerolls, resetRerollView,
  summaryRefresh, summaryVersion, rerollNow, rerollGo, stopReroll,
} = useReroll({
  api,
  toast,
  getSessionID: () => sessionID.value,
  getEpoch: () => epoch,
  canRerollMessage: () => currentAgent.value
    ? !currentAgentIsFlow.value
    // 冷进入时助手列表和消息窗口并行；类型未明不能当作传统助手。
    : refreshAgents().then(() => vueAgents.value.length > 0 && !currentAgentIsFlow.value),
  isWindowLoading: () => loadingSession.value,
  getLastMsgId: () => lastMsgId.value,
  vueSegments,
  streamDisplay,
  setStreamTarget,
  resetTypewriter,
  waitTypewriter,
  refreshStatusline,
  refreshTasks,
  reloadWindow: reloadWindowKeepingScroll,
  onVersionWritten(id) {
    forgetWindow(windowCache, id);
    if (sessionID.value === id) localRev++;
  },
  refreshStateView,
});

async function runSummaryCandidate(id: string, delta?: number): Promise<void> {
  if (summaryCandidateAction.value) return;
  const my = epoch;
  summaryCandidateAction.value = { id, action: delta === undefined ? "refresh" : delta < 0 ? "previous" : "next" };
  try {
    if (delta === undefined) await summaryRefresh(id);
    else await summaryVersion(delta);
  } finally {
    if (my === epoch) summaryCandidateAction.value = null;
  }
}
const rerollingId = computed(() => rerollStarting.value || (rerollState.value.running ? rerollState.value.target_message_id : null));
// 渲染行：气泡（带编号）+ 被顶层摘要折起来的卡（口径见 utils/chatrows.ts）。
// 当前 agent 的"首段对话"（`first_message`，2026-10-11 用户定）—— **computed 只看响应式的两格**
// （vueAgents + sessionInfo.agent_id）。⚠ 别把它写成"先看普通变量 draft 再早退"：早退分支不碰任何
// 响应式依赖 ⇒ computed 没依赖、缓存住空串**永不重算**（踩过）。
const agentGreeting = computed(() => {
  const a = vueAgents.value.find((x) => x.id === sessionInfo.value.agent_id);
  return (a?.first_message ?? "").trim();
});
// FlowAgent 暂不共用普通 Agent 的上下文面板；新的节点面板另行设计。
const currentAgent = computed(() => vueAgents.value.find((x) => x.id === sessionInfo.value.agent_id) ?? null);
const currentAgentIsFlow = computed(() => currentAgent.value?.kind === "flow");
const flowCalls = ref(0);
const flowActiveNodes = ref<FlowActiveNode[]>([]);
let flowCallsTimer: number | null = null;
let flowCallsPollEpoch: number | null = null;
// 调试打印节点的 Toast 在 App 层轮询，不依赖用户先打开「工作流」页。
let flowDebugSession = "";
let flowDebugRun = -1;
let flowDebugOpenedAt = 0;
let flowDebugReady = false;
let seenFlowDebug = new Set<string>();
function notifyFlowDebug(trace: FlowRunTrace | null): void {
  if (!trace) return;
  const startedAt = Number(trace.started_at ?? 0);
  if (startedAt !== flowDebugRun) {
    flowDebugRun = startedAt;
    seenFlowDebug = new Set<string>();
  }
  for (const step of trace.steps ?? []) {
    if (step.type !== "debug" || step.debug === undefined) continue;
    const key = `${startedAt}:${step.id}`;
    const fresh = !seenFlowDebug.has(key);
    seenFlowDebug.add(key);
    if (!fresh) continue;
    // 会话刚打开时可能拿到上一条旧轨迹：只标记，不为它补弹旧 Toast。
    // 但刚发出的新一轮即使已经跑完，started_at 也接近打开时间，仍要弹。
    if (!flowDebugReady && trace.status !== "running" && startedAt < flowDebugOpenedAt - 1500) continue;
    toast(`调试打印：${formatDebugPayload(step.debug)}`);
  }
  flowDebugReady = true;
}
async function refreshFlowCalls(): Promise<void> {
  if (draft.value || !sessionID.value || !currentAgentIsFlow.value) {
    flowCalls.value = 0; flowActiveNodes.value = [];
    flowDebugSession = ""; flowDebugRun = -1; flowDebugReady = false; seenFlowDebug = new Set<string>();
    return;
  }
  const sid = sessionID.value;
  const my = epoch;
  if (flowCallsPollEpoch === my) return;
  flowCallsPollEpoch = my;
  if (sid !== flowDebugSession) {
    flowDebugSession = sid;
    flowDebugRun = -1;
    flowDebugOpenedAt = Date.now();
    flowDebugReady = false;
    seenFlowDebug = new Set<string>();
  }
  try {
    const trace = await api.flowRun(sid);
    if (my === epoch && currentAgentIsFlow.value) {
      flowCalls.value = Number(trace?.active_llm_calls ?? (trace?.active_node_id ? 1 : 0));
      flowActiveNodes.value = trace?.active_nodes ?? [];
      notifyFlowDebug(trace);
    }
  } catch {
    if (my === epoch && currentAgentIsFlow.value) { flowCalls.value = 0; flowActiveNodes.value = []; }
  } finally {
    if (flowCallsPollEpoch === my) flowCallsPollEpoch = null;
  }
}
const draftAgentName = computed(() => agentLabelOf(sessionInfo.value.agent_id) || "默认助手");
const macroValues = computed(() => {
  macroRev.value; // 依赖：prefs/agent 变化时重算
  return macroMap(macroUserName(), agentLabelOf(sessionInfo.value.agent_id), sessionInfo.value.model);
});
const draftModelName = computed(() => {
  const row = currentModelRow.value;
  if (!row) return !sessionInfo.value.model ? "未选模型" : vueModels.value.length ? "模型不在列表中" : "暂无模型信息";
  // 没有配置渠道名时，短字母标识按缩写显示；不拿模型品牌冒充渠道。
  const id = /^[a-z]{1,3}$/.test(row.provider) ? row.provider.toUpperCase() : row.provider;
  return `${providerDisplayName({ alias: row.alias, name: row.provider_name, id })} / ${modelLabel(row)}`;
});
const chatRows = computed(() => {
  // 草稿里把首段**合成气泡先画出来**（发送后它就是库里的 #1，编号顺延天然给它 1；
  // 换 agent 就换首段）。draft 是普通变量 ⇒ 判断放在这儿（chatRows 每次都重算）。
  const greet = draft.value ? agentGreeting.value : "";
  return buildChatRows({
    segments: vueSegments.value,
    windowFrom: windowFrom.value,
    messages: greet
      ? [{ id: "draft-first", role: "assistant", who: "助手", content: greet }, ...vueMessages.value]
      : vueMessages.value,
    summaryMsgs,
  });
});
const emptyDraft = computed(() => workspace.value === "chat" && sessionInfo.value.id === "" && !loadingSession.value && !chatRows.value.length);
const canContinue = computed(() => !!sessionInfo.value.id && !loadingSession.value && !rerollingId.value &&
  !summaryReroll.value.running && !vueMessages.value.some(row => row.stream) &&
  chatRows.value.some(row => row.kind === "summary" || row.msg.messageId));
const olderSegments = computed(() => olderCount(vueSegments.value, windowFrom.value));
function onBubbleEdit(mid: string | null | undefined): void {
  if (!mid) return;
  const m = vueMessages.value.find((x) => x.messageId === mid || x.id === mid);
  if (!m) { toast("那条消息已经不在了（多半被删了）：重进会话看看", "error"); return; }
  openMessageEditor(m);
}
// deleteMessagesFlow：消息级删除的唯一出口（气泡"删"与 /cut 共用）——预览 → 确认 → 执行；
// 执行时 409（conflict：末尾变了，别人删过/改过）⇒ **重新预览再确认**（最多三轮），
// 不是干弹一个错（AGENTS 的口径：核对字段不符 ⇒ 409 ⇒ 重新预览）。
const messageDeletionRequests = reactive(new Map<string, "request" | "confirm">());
async function deleteMessagesFlow(sid: string, mid: string, confirmTextFor: ConfirmText): Promise<void> {
  if (messageDeletionRequests.has(mid)) return;
  try {
    for (let i = 0; i < 3; i++) {
      messageDeletionRequests.set(mid, "request");
      const plan = await api.deletionPreview(sid, mid).catch((err) => {
        toast(`删除预览失败：${errText(err)}`, "error");
        return null;
      });
      if (!plan || sid !== sessionID.value) return;
      messageDeletionRequests.set(mid, "confirm");
      if (!(await askConfirm(confirmTextFor(plan), { destructive: true, action: "删除消息" })) || sid !== sessionID.value) return;
      messageDeletionRequests.set(mid, "request");
      let deleted: DeletionPlan;
      try {
        deleted = await api.deleteMessages(sid, mid, plan.last_deleted_message_id);
      } catch (err) {
        if (errCode(err) === "conflict" && i < 2) { toast("末尾变了：重新预览一眼再删", "error"); continue; }
        toast(`删除失败：${errText(err)}`, "error");
        return;
      }
      if (sid === sessionID.value) localRev++;
      applyMessageDeletion(sid, deleted);
      if (sid !== sessionID.value) return;
      const my = epoch;
      if (!vueMessages.value.some(row => row.stream)) {
        try { await reloadWindowKeepingScroll({ onlyIfUnchanged: true }); }
        catch (err) {
          if (my === epoch) toast(`消息已删除，但刷新历史失败：${errText(err)}`, "error");
        }
      }
      if (my === epoch) {
        refreshStateView(sid);
        refreshRerolls();
      }
      return;
    }
  } finally {
    messageDeletionRequests.delete(mid);
  }
}
async function onBubbleDelete(mid: string | null | undefined, isLast: boolean): Promise<void> {
  if (!mid) return;
  const sid = sessionID.value;
  if (!sid) return;
  await deleteMessagesFlow(sid, mid, (plan) => {
    const suffix = isLast
      ? "确认删除这条？"
      : `这不是最后一条：删它会连同之后 ${plan.deleted_message_ids.length - 1} 条一起删，确认？`;
    return `${deletionPlanSummary(plan)}，${suffix}`;
  });
}
// —— 重摇（尾条气泡的 ⟳ / ◀ ▶ 与 /reroll 命令共用）——
// 重摇就地换正文、UUID 不变；「续写」和 /resend 才会按现有历史追加一轮。
//
// 交互（2026-10-10 用户定）：⟳ = 摇新一版并**立刻切到最新那版**（无论当前看着哪一版），
// 结果就地换正文；模式活着期间气泡下出现 `◀ n/N ▶`：◀▶ 翻版，**最右的 ▶ = 再摇一版**。
let editorKey = 0;
const summaryEditTarget = shallowRef<{ key: number; openedAt: number; sessionId: string; summary: EditableSummary } | null>(null);
const messageEditTarget = ref<{
  key: number;
  openedAt: number;
  sessionId: string;
  message: AppRow & { id: string };
  startWithReasoning: boolean;
  rerollable: boolean;
  rerollTargetId: string | null;
} | null>(null); // 编辑中的消息（MessageEditor 模态）

function openSummaryEdit(sum: EditableSummary | ChatSummary | null): void {
  const sid = sessionID.value;
  if (sid && sum?.id && !loadingSession.value) {
    summaryEditTarget.value = { key: ++editorKey, openedAt: epoch, sessionId: sid, summary: sum as EditableSummary };
  }
}
async function onSummaryEdited(result: { sessionId: string; summaryId: string }): Promise<void> {
  const target = summaryEditTarget.value;
  if (!target || target.openedAt !== epoch || target.sessionId !== result.sessionId ||
      sessionID.value !== result.sessionId || target.summary.id !== result.summaryId) return;
  summaryEditTarget.value = null;
  localRev++;
  const loaded = await reloadWindowKeepingScroll({ onlyIfUnchanged: true }).catch(() => false);
  if (target.openedAt !== epoch) return;
  if (loaded && treeVisible.value) void refreshTree();
  toast(loaded ? "摘要已改" : "摘要已保存，但未能刷新历史", loaded ? "ok" : "error");
}
async function onMessageEdited(result: { sessionId: string; messageId: string; message?: Message; reroll: boolean }): Promise<void> {
  const target = messageEditTarget.value;
  if (!target || target.openedAt !== epoch || target.sessionId !== result.sessionId ||
      sessionID.value !== result.sessionId || target.message.id !== result.messageId) return;
  const sid = target.sessionId;
  messageEditTarget.value = null;
  // 先就地把这一行换成 PATCH 回来的正文（高延迟下别让旧字多挂一个来回），
  // 再重拉一次窗口对账（摘要的 dirty / 区间可能跟着变了）。滚动位置保住。
  localRev++; // 编辑也是本地先改：在飞的对账作废
  const updated = result?.message;
  if (updated) {
    const row = vueMessages.value.find((r) => (r.messageId ?? r.id) === updated.id);
    if (row) {
      row.content = updated.content;
      row.reasoning = updated.reasoning ?? "";
      row.reasoningMs = updated.reasoning_ms ?? null;
    }
  }
  const loaded = await reloadWindowKeepingScroll({ onlyIfUnchanged: true }).catch(() => false);
  if (target.openedAt !== epoch || sessionID.value !== sid) return;
  if (!loaded) { toast("消息已保存，但未能刷新历史", "error"); return; }
  void refreshStateView(sid);
  if (result.reroll && target.rerollTargetId) {
    if (editRerollTarget(vueMessages.value, result.messageId) !== target.rerollTargetId) {
      toast("消息已保存，会话末尾已变化，未重新生成", "error");
      return;
    }
    if (currentAgentIsFlow.value) await regenerateNow(target.rerollTargetId);
    else await rerollNow(target.rerollTargetId);
    return;
  }
  toast("消息已保存", "ok");
}
// compactNow：受理一次压缩（命令面板与右栏压缩面板共用一条路）；`blocks` 空 = 用配置默认。
async function compactNow(blocks?: number | null): Promise<void> {
  const sid = sessionID.value;
  if (!sid) { toast("先发一句话：草稿里还没有会话可压"); return; }
  if (compactStarting.value) return;
  const my = epoch;
  compactStarting.value = true;
  try {
    const accepted = await api.compact(sid, blocks ?? undefined);
    if (my !== epoch) return;
    localRev++; // 压缩会改摘要/段结构：在飞的后台对账别把旧结构盖回去
    refreshTasks();
    toast(`压缩已受理${blocks ? `（${blocks} 块）` : ""}`, "ok");
    pollCompact(sid, accepted?.at_ms).catch(() => {});
  } catch (err) {
    if (my === epoch) toast(`压缩失败：${errText(err)}`, "error");
  } finally {
    if (my === epoch) compactStarting.value = false;
  }
}

// undoSummary：**撤销一次压缩**（2026-11-01 加，2026-11-05 支持级联）。
//
// 顶层摘要都可撤；撤更早的一条会连同**同层更晚的压缩**一起删。先问后端要 preview，
// 超过一条就摊开警告（哪些区间会一起没），绝不静默删一串。
async function undoSummary(summaryID: string): Promise<void> {
  const sid = sessionID.value;
  if (!sid || !summaryID || undoSummaryAction.value) return;
  const my = epoch;
  undoSummaryAction.value = { id: summaryID, loading: true };
  try {
    const preview = await api.undoPreview(sid, summaryID);
    if (my !== epoch) return;
    const items = preview.items ?? [];
    if (preview.count > 1) {
      const ranges = items.map((item) => `第 ${item.from_idx}–${item.to_idx} 条`).join("、");
      undoSummaryAction.value = { id: summaryID, loading: false };
      const ok = await overlaysRef.value?.confirmAsk(
        `撤销这次压缩会同时撤销同层更晚的 ${preview.count - 1} 次压缩：${ranges}。` +
        `这些摘要会被删除，对应内容回到原文，不可逆。继续？`,
      );
      if (!ok || my !== epoch) return;
      undoSummaryAction.value = { id: summaryID, loading: true };
    }
    await api.undoSummary(sid, summaryID);
    if (my !== epoch) return;
    toast(preview.count > 1 ? `已撤销 ${preview.count} 次压缩` : "已撤销这次压缩", "ok");
    // 装配会变长（那些段回到原文）⇒ 消息列、状态、环上的占用都要重算一遍。
    try { await reloadWindow(); }
    catch (err) {
      if (my === epoch) toast(`已撤销，但刷新历史失败：${errText(err)}`, "error");
    }
    if (my !== epoch) return;
    refreshStateView(sid);
    refreshStatusline("idle");
    if (treeVisible.value) refreshTree(false);
  } catch (err) {
    if (my === epoch) toast(`撤销失败：${errText(err)}`, "error");
  } finally {
    if (my === epoch) undoSummaryAction.value = null;
  }
}
// pollCompact：盯一次压缩到收尾（拿受理时的 `at_ms` 对上这一发 —— 状态位是**持久**的，
// 不认准 at_ms 会被上一次的旧结局骗），完了刷新消息列（装配变短）与压缩树。
async function pollCompact(sid: string, atMS: number | undefined): Promise<void> {
  const my = epoch;
  for (let i = 0; i < 300; i++) {
    await new Promise((r) => setTimeout(r, 700));
    if (my !== epoch) return;
    const st = await api.status(sid).catch(() => null);
    if (my !== epoch) return;
    const c = st?.compact;
    if (!c || c.at_ms !== atMS || c.state === "running") continue;
    if (c.state === "error") {
      toast(`压缩失败：${c.error || "未知"}`, "error");
      return;
    }
    // 按停（2026-11-01）：**不是失败**，也不是"完成" —— 库里什么都没变，重提交一次就行。
    if (c.state === "canceled") {
      toast("压缩已取消（一条都没写，重提交还是压同一段）");
      return;
    }
    const span = c.from_idx ? `第 ${c.from_idx}–${c.to_idx} 条` : "";
    toast(`压缩完成${span ? `：${span}` : ""}${c.merged ? "（合并）" : ""}`, "ok");
    await reloadWindow();
    refreshStateView(sid);
    return;
  }
}

// ── 回到前台：把界面跟后端对齐（2026-11-01 用户定）──────────────────────
//
// 用户原话：「假设，我发送了消息，llm要一分钟才能返回结果。此时我切换到其他网页。
// 然后2min后回来。此时，我必须打开别的对话再回到当前会话才能刷新结果。这尤其常见于安卓浏览器里。」
//
// 为什么本地的轮询靠不住：**后台标签页的计时器会被节流、甚至整个冻住**（安卓更狠，内存紧时
// 直接丢页面）。所以"我发了一句话然后切走"这件事，回来时本地那个循环要么卡在很久以前那一拍、
// 要么已经因为一次网络错退出。**唯一可信的是后端**：回来就问一句"现在什么相位"。
//
// 三条分寸（都踩过或想清楚了才这么写）：
//   ① **还在跑就不许重拉消息列** —— 那会把正在流的那个气泡换成库里的，等于把活人从屏幕上抹掉。
//      这种情况只把轮询**接回来**（并且先摘掉僵住的 stream 气泡，免得接出两个）。
//   ② **已经落地就一次性对齐**：消息列、状态视图、占用、重摇、任务、预演。用户回来该看到的是
//      "答案就在那儿"，不是"还得再点一下"。
//   ③ **合并连发事件**：切回来时 `visibilitychange` / `focus` / `pageshow` 常常一串来，
//      每条都跑一遍就是三倍请求。用一个很短的时间窗吃掉（resync 本身是幂等的，重复跑不会错，
//      只是浪费）。
let lastResyncAt = 0;
let resyncing = false;
let resyncQueued = false;
let queuedSessionId: string | undefined;
let queuedResyncTimer: number | null = null;
function queueResync(sessionId?: string): void {
  resyncQueued = true;
  if (sessionId) queuedSessionId = sessionId;
  if (queuedResyncTimer !== null) return;
  queuedResyncTimer = window.setTimeout(() => {
    queuedResyncTimer = null;
    if (!resyncQueued) return;
    const expected = queuedSessionId;
    resyncQueued = false;
    queuedSessionId = undefined;
    void resyncOnForeground(expected);
  }, 320);
}

// dropStreamBubbles：摘掉本地那些"正在流"的合成气泡（循环已经不在了，它们就是僵住的假象）。
function dropStreamBubbles() {
  if (!vueMessages.value.some((m) => m.stream)) return;
  vueMessages.value = vueMessages.value.filter((m) => !m.stream);
}

async function resyncOnForeground(expectedSessionId?: string, refreshList = true) {
  if (typeof document !== "undefined" && document.visibilityState !== "visible") return;
  if (expectedSessionId && sessionID.value !== expectedSessionId) return;
  const now = Date.now();
  if (resyncing || now - lastResyncAt < 300) { queueResync(expectedSessionId); return; }
  resyncing = true;
  lastResyncAt = now;
  const my = epoch;
  const mySession = sessionID.value;
  try {
    // 左栏与任务面板与"哪条会话"无关，先刷（草稿态也有意义）。
    if (refreshList) {
      void refreshSessionsBar().then((sessions) => {
        if (!mySession || my !== epoch || !sessions || sessions.some((item) => item.id === mySession)) return;
        forgetConversation(mySession);
        void startDraft();
        toast("当前会话已在其他客户端删除，已返回新对话");
      });
    }
    refreshTasks();
    if (!mySession) return;
    const st = await api.status(mySession).catch(() => null);
    if (my !== epoch || sessionID.value !== mySession || !st) return;

    if (st.phase === "pending" || st.phase === "streaming") {
      // ① 还在跑：只把轮询接回来，**不动消息列**。
      refreshStatusline(st.phase, st.elapsed_ms);
      if (!hasLivePoll()) {
        dropStreamBubbles();
        pollTurn(mySession, st.message_id).catch(() => {});
      }
      // 重摇是另一条活（同一把闸，不可能与一轮同时在跑），但它的轮询也可能一起断了。
      return;
    }

    // 仍有归档请求或最后一批显字时，保存窗口前保留当前正文。
    if (hasLivePoll() || pendingSends) return;
    const wasStreaming = vueMessages.value.some((row) => row.stream);
    if (!hasHistoryRevision(st.history_revision) || wasStreaming) {
      if (!await reloadWindowKeepingScroll({ onlyIfUnchanged: true, beforeApply: wasStreaming ? waitTypewriter() : undefined })) return;
    }
    if (my !== epoch) return;
    showTurnFailure(st);
    refreshStatusline(st.phase, st.elapsed_ms);
    // 上下文三 tab 只在**真的在看工作区**时才刷；聊天界面不白拉 /state 与 /outgoing。
    refreshContextLazy(false);
    void refreshRerolls();
    if (st.phase === "error" && st.error) toast(`上一轮失败了：${st.error}`, "error");
  } finally {
    resyncing = false;
    if (resyncQueued && queuedResyncTimer === null) queueResync(queuedSessionId);
  }
}

async function startDraft() {
  activeChatMenu.value = null;
  rememberReadingPosition();
  const my = ++epoch;
  resetSessionRequests();
  resetRerollView();
  resetReadingTail();
  saveLastSession("");
  composerRef.value?.setRunning(false);
  if (!draftId) {
    draftId = uuidv7();
    Object.assign(draftPrefs, { provider: "", model: "", modelSelected: false, agent: "", thinking_level: "", native_tools_disabled: [] });
  }
  selection.value = { kind: "draft", id: draftId };
  vueMessages.value = [];
  loadingSession.value = false;
  vueStream.value = { id: null, text: "", reasoning: "" };
  resetTypewriter();
  // 窗口/树/懒加载缓存一起清（草稿没有会话可问）。
  vueSegments.value = [];
  windowFrom.value = 1;
  summaryMsgs.clear();
  openSummaries.clear();
  fillModelSelect();
  fillAgentSelect();
  void refreshSessionsBar();
  const d = await api.getDefaults().catch(() => null);
  if (my !== epoch || !draft.value) return; // 期间切去别的会话/又开了新草稿：这一发作废
  // 只保留显式选过的组合；继承配置的草稿在入口重新读取当前默认值。
  if (d && !draftPrefs.modelSelected) {
    draftPrefs.provider = d.provider ?? "";
    draftPrefs.model = d.model ?? "";
  }
  if (d) fallbackDraftAgent.value = d.agent ?? "";
  refreshStatusline("idle");
  void refreshFlowCalls();
  refreshRerolls();
  // 人可能正站在上下文工作区里换会话（左栏点一下就换）⇒ 当前 tab 要跟着换上新的，
  // 否则那块地方会一直显示上一条会话的账本（静默的错，看不出来）。
  refreshContextLazy();
  refreshPreview();
}
function newSession() {
  closeLeftDrawer(); // 窄屏：抽屉让位（人已经去新对话了）
  backToChat(); // 侧栏动作 = 把人带回对话区（**两个视图**都让位 —— 别再只 closeSettings）
  startDraft().catch((err) => toast(`新建失败：${errText(err)}`, "error"));
}
async function changeFavorite(id: string, favorite: boolean): Promise<void> {
  if (pendingFavoriteIds.has(id)) return;
  const session = sessionsCache.value.find((item) => item.id === id);
  if (!session || session.favorite === favorite) return;
  pendingFavoriteIds.add(id);
  try {
    await patchSession(id, { favorite }, { favorite });
  } catch (err) {
    toast(`收藏状态更新失败：${errText(err)}`, "error");
  } finally {
    pendingFavoriteIds.delete(id);
  }
}
function openAccount(): void {
  accountOpen.value = true;
  closeLeftDrawer();
  closeSettings();
}
function leaveAccount(): void {
  accountOpen.value = false;
  sidebarMode.value = "chat";
  backToChat();
}
 
async function refreshSessionsBar(): Promise<SessionView[] | null> {
  try { return await sessionIndex.refresh(); }
  catch (err) { toast(`刷会话栏失败：${errText(err)}`, "error"); return null; }
}

async function patchSession(id: string, body: UpdateSessionRequest, optimistic?: Partial<Session>): Promise<Session> {
  try { return await sessionIndex.patch(id, body, optimistic); }
  finally { void refreshSessionsBar(); }
}
async function enterSession(id: string, preloaded: SessionView[] | null = null, preloadedStatus?: Promise<SessionStatus | null>): Promise<void> {
  activeChatMenu.value = null;
  rememberReadingPosition();
  const my = ++epoch;
  resetSessionRequests();
  resetRerollView();
  resetReadingTail();
  resetChrome();
  loadingSession.value = true;
  try {
    selection.value = { kind: "session", id };
    composerRef.value?.setRunning(false);
    saveLastSession(id);
    vueMessages.value = [];
    vueSegments.value = [];
    windowFrom.value = 1;
    vueStream.value = { id: null, text: "", reasoning: "" };
    resetTypewriter();
    summaryMsgs.clear();
    openSummaries.clear();
    const entryRev = localRev;
    const status = preloadedStatus ?? api.status(id).catch(() => null);
    if (preloaded) sessionIndex.seed(preloaded);
    if (!sessionsCache.value.some((item) => item.id === id)) {
      sessionIndex.invalidate();
      await refreshSessionsBar();
      if (my !== epoch) return;
      if (!sessionsCache.value.some((item) => item.id === id)) {
        await startDraft();
        throw new Error("找不到这条会话");
      }
    }
    fillModelSelect();
    fillAgentSelect();
    if (Date.now() - sessionIndex.fetchedAt() > SESSIONS_FRESH_MS) void refreshSessionsBar();
    const cached = restoreCachedWindow(id);
    const windowReady = cached ? null : loadWindow({ resume: true, scroll: false });
    if (cached) loadingSession.value = false;
    refreshStatusline("idle");
    refreshContextLazy();
    if (windowReady && (!await windowReady || my !== epoch)) return;
    loadingSession.value = false;
    restoreReadingPosition();
    refreshRerolls();
    // 状态请求与窗口并行；接流等存档落屏后再做，迟到的窗口不会覆盖正在增长的气泡。
    void status.then(async (st) => {
      if (my !== epoch || entryRev !== localRev || !st || hasLivePoll()) return;
      if (st.phase === "pending" || st.phase === "streaming") {
        dropStreamBubbles();
        void pollTurn(id, st.message_id).catch(() => {});
        // 轮询收尾会重新读取存档，不和它并发对账。
        return;
      }
      // 空闲时才检查归档版本；不覆盖等待期间的新发送或编辑。
      if (!hasHistoryRevision(st.history_revision)) await reloadWindowKeepingScroll({ onlyIfUnchanged: true });
      if (my === epoch) showTurnFailure(st);
    }).catch(() => {});
  } finally {
    if (my === epoch) loadingSession.value = false;
  }
}
async function boot() {
  // 自检按候选顺序探（没存过地址时先同源 `/api/v1` —— 单容器与 dev 都靠 vite 代理；
  // 兜底才是同主机的 8787，给"前端被别的静态服务器端出来"的场合）。
  //
  // 2026-11-01：探的口从 `/auth/status` 换成 `/health`（鉴权砍了，那个口也没了）。
  // 判据照旧两道（都是踩过的坑）：地址先 `normalizeApiBase`（裸地址会被 fetch 当相对路径、
  // 被 vite 的 200 HTML 骗过）；回体必须是 JSON 且 `status:"ok"`。
  //
  // 2026-11-05：探活与**开屏数据并行**（探活要一个 RTT，chat/sessions 本来也要一个；
  // 串着做等于白等一秒）。warm 用**第一个候选**发 —— 不是 apiBase()：单容器里 apiBase()
  // 默认的 :8787 对外不可达，真正的基址是同源代理。候选没赢就丢掉这份 warm。
  const last = lastSessionId();
  const firstBase = apiBaseCandidates()[0];
  const warmApi = createApi({ base: firstBase });
  const warmStatus = last ? warmApi.status(last).catch(() => null) : undefined;
  const warm = Promise.all([
    warmApi.getChat().catch(() => null),
    last ? warmApi.listSessions().catch(() => []) : Promise.resolve([]),
  ]);
  let health = null;
  let lastErr: unknown = null;
  let winner = "";
  for (const cand of apiBaseCandidates()) {
    try {
      health = await probeHealth(cand);
      winner = cand;
      break;
    } catch (err) {
      lastErr = err;
    }
  }
  if (!health) {
    // 连不上后端：不开一副破界面，就明说"连不上"，并把试过的地址列出来 ——
    // 从前这里弹的是一张要填地址/口令的**门板**，账号砍了之后那种门板没有意义了
    //（没有要填的东西），于是改成一句能照着查的提示。
    toast(`连不上后端（${errText(lastErr)}）。检查它起没起、地址对不对。`, "error");
    connText = "未连接";
    loadingSession.value = false;
    sessionsLoading.value = false;
    return;
  }
  // 另一标签可能已经保存了同源地址。这里仍需核对本页创建客户端时使用的地址。
  if (winner !== api.base) {
    saveNetPrefs(winner);
    location.reload();
    return;
  }
  connText = `已连接 · v${health.version ?? "?"}`;
  // 回到"上次在看的那条会话"（2026-10-11 用户定）：刷新 / 被安卓丢弃后重载 ⇒ 不再是一张空草稿。
  // 首选候选赢 ⇒ 直接吃与探活并行拉回来的那份；它没赢（例如同源代理不存在、回落到 8787）就现拉。
  let chatCfg, sessions;
  if (winner === firstBase) {
    [chatCfg, sessions] = await warm;
  } else {
    [chatCfg, sessions] = await Promise.all([
      api.getChat().catch(() => null),
      last ? api.listSessions().catch(() => []) : Promise.resolve([]),
    ]);
  }
  // 这趟就是"刚拉过"的会话列表 ⇒ 记下时间，别让 enterSession 立刻又在后台补一次。
  if (epoch !== 0) return; // 启动请求迟到时保留用户已打开的会话。
  applyChatConfig(chatCfg);
  if (last && sessions.some((s) => s.id === last)) {
    await enterSession(last, sessions, winner === firstBase ? warmStatus : undefined);
    return;
  }
  await startDraft();
}

let connText = "未连接";
let displayedPhase = "idle";
let displayedElapsed: number | null = null;
function paintStatusline(): void {
  contextRingRef.value?.setStatus({ conn: connText, agent: statusAgent.value, phase: displayedPhase, elapsedMs: displayedElapsed });
}
// refreshStatusline：连接 / 助手 / 相位 / 上下文 —— 全都喂给右上角那枚环（2026-10-28 用户定）。
//
// 这四样从前是一行小字（"已连接 v0.1.0｜上下文 344/1.04M｜默认助手｜idle"），紧贴着对话；
// 现在共用一处落点：环里是占比，点开的浮板里是明细（含连接与相位）。
// ⚠ 别再造第二条"显示状态行"的路 —— 同一个数字住两处，只会让两处都可能过期。
// withContext：这一拍要不要**真去问** `/context`（它是 O(n) 的全量装配：列消息 + 现演状态 + 拼出站）。
// 生成 / 重摇 / 摘要刷新这些轮询每秒要问好几次，而占用在一轮落地前根本不变 ⇒ 轮询里传 false，
// 只在翻 idle 那一拍（以及进会话/换模型这些"事情真的变了"的时刻）按默认 true 问一次。
// 少掉的是请求与装配，不是显示：环在轮询期间保持上一拍的数（那正是此刻真实的占用）。
function refreshStatusline(phase: string = "idle", elapsedMs: number | null = null, { withContext = true }: { withContext?: boolean } = {}): void {
  // 连接 + 助手 + 相位：草稿态也要报（"没连上"跟有没有会话无关）。
  displayedPhase = phase;
  displayedElapsed = elapsedMs;
  paintStatusline();
  if (draft.value || !sessionID.value) {
    // 草稿：没有会话可问占用 ⇒ 环清空（没有会话就没有"占了多少"这回事）。
    contextRingRef.value?.setContext(null);
    return;
  }
  if (withContext) void refreshContextUsage(sessionID.value);
}

async function refreshContextUsage(sid: string): Promise<void> {
  const my = epoch;
  const seq = ++contextUsageSeq;
  const current = () => my === epoch && seq === contextUsageSeq;
  if (!contextUsageLoaded && !contextUsageError.value) contextUsageLoading.value = true;
  void refreshMacros();
  try {
    const ctx = await api.context(sid);
    if (!current()) return;
    contextUsageError.value = "";
    contextUsageLoaded = true;
    contextRingRef.value?.setContext(ctx);
  } catch (err: unknown) {
    if (current() && !contextUsageLoaded) contextUsageError.value = `上下文占用读取失败：${errText(err)}`;
  } finally {
    if (current()) contextUsageLoading.value = false;
  }
}
async function refreshStateView(id: string | null = null, foreground = false): Promise<void> {
  const sid = id ?? sessionID.value;
  if (draft.value || !sid || sid !== sessionID.value) return;
  const my = epoch;
  const seq = ++stateSeq;
  const current = () => my === epoch && seq === stateSeq;
  if (foreground) stateLoading.value = true;
  try {
    const result = await api.sessionState(sid);
    if (!current()) return;
    payloadbarRef.value?.setTables(result?.tables);
    stateError.value = "";
  } catch (err: unknown) {
    if (current() && (foreground || stateLoading.value)) stateError.value = `世界状态读取失败：${errText(err)}`;
  } finally {
    if (current()) stateLoading.value = false;
  }
}
// 命令执行器：键表在 utils/commands.ts，动作与前置条件收在 composable。
const { runCommand } = useCommands({
  api,
  toast,
  overlaysRef,
  getSessionID: () => sessionID.value,
  getEpoch: () => epoch,
  isDraft: () => draft.value,
  isFlow: () => currentAgentIsFlow.value,
  vueMessages,
  startDraft,
  enterSession,
  fillModelSelect,
  compactNow,
  rerollNow: () => currentAgentIsFlow.value ? regenerateNow() : rerollNow(),
  askDeleteSession,
  stopCurrent,
  resend,
  reloadWindow,
  openMessageEditor,
  openSummaryEdit,
  deleteMessagesFlow,
});

// —— 预演（右载荷栏）——
// 两条路同一支笔：会话里走 `POST /sessions/{id}/outgoing`；草稿走 `POST /outgoing`（临时会话，
// 带上草稿铸的 id —— 头上那个会话键就是将来真会话的）。previewSeq 丢弃迟到的那一版。
let previewTimer = 0;
function onComposerInput(v: string): void {
  liftOverlays();
  if (cmdMenu.value && v.startsWith("/")) {
    const cmd = parseCommand(v);
    overlaysRef.value?.showPalette(filterCommands(cmd ? cmd.name : ""));
  } else {
    overlaysRef.value?.hidePalette();
  }
  clearTimeout(previewTimer);
  const my = epoch;
  previewTimer = window.setTimeout(() => {
    if (my !== epoch || !previewOn() || sessionDrafts.get(composerKey.value) !== v) return;
    if (v.startsWith("/") || (!draft.value && !sessionID.value)) {
      refreshStatusline("idle");
      return;
    }
    if (draft.value && !v.trim()) return;
    previewPayload(v);
  }, 300);
}
function onComposerKeydown(e: KeyboardEvent, value: string): void {
  const pickerOpen = overlaysRef.value?.isPickerOpen();
  const palOpen = overlaysRef.value?.isPaletteOpen();
  if (e.key === "ArrowDown" || (e.key === "Tab" && !e.shiftKey)) {
    if (palOpen || pickerOpen) {
      e.preventDefault();
      if (pickerOpen) overlaysRef.value?.movePicker(1);
      else overlaysRef.value?.movePalette(1);
    }
  } else if (e.key === "ArrowUp" || (e.key === "Tab" && e.shiftKey)) {
    if (palOpen || pickerOpen) {
      e.preventDefault();
      if (pickerOpen) overlaysRef.value?.movePicker(-1);
      else overlaysRef.value?.movePalette(-1);
    }
  } else if (e.key === "Enter" && (palOpen || pickerOpen) && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
    // 只有裸回车归浮层（修饰回车一律换行，与发送键口径一致 —— 不查修饰键的话
    // Shift+回车会把高亮命令直接执行掉）。
    if (pickerOpen && overlaysRef.value?.pickerAction()) {
      e.preventDefault();
      const it = overlaysRef.value?.pickerSelected();
      const pa = overlaysRef.value?.pickerAction();
      overlaysRef.value?.hidePicker();
      if (it && pa) pa(it);
    } else if (palOpen && value.startsWith("/") && overlaysRef.value?.palSelected()) {
      e.preventDefault();
      const cmd = parseCommand(value);
      const entry = overlaysRef.value.palSelected();
      sessionDrafts.set(composerKey.value, "");
      liftOverlays();
      runCommand(entry?.name ?? "", cmd ? cmd.args : []).catch((err) =>
        toast(`命令失败：${errText(err)}`, "error"),
      );
    }
  } else if (e.key === "Escape") {
    overlaysRef.value?.hidePalette();
    overlaysRef.value?.hidePicker();
  } else if (e.key === "Enter") {
    // 三档判定与 Composer 的提示同源（utils/prefs.ts）。
    if (wantsSend(e)) {
      e.preventDefault();
      composerRef.value?.submit();
    }
  }
}
// sendFromDraft：一个请求创建草稿会话并受理第一句，避免等待两个跨境 RTT。
// 受理失败时服务端不保留这条临时会话；流式断开不回滚（消息已经存档）。
async function sendFromDraft(text: string, receipt: DraftReceipt): Promise<void> {
  const id = composerKey.value;
  const my = epoch;
  const body: CreateSessionRequest = { id };
  if (draftPrefs.provider) body.provider = draftPrefs.provider;
  if (draftPrefs.model) body.model = draftPrefs.model;
  if (draftPrefs.agent) body.agent_id = draftPrefs.agent;
  if (draftPrefs.thinking_level) body.thinking_level = draftPrefs.thinking_level;
  if (Array.isArray(draftPrefs.native_tools_disabled) && draftPrefs.native_tools_disabled.length) {
    body.native_tools_disabled = draftPrefs.native_tools_disabled;
  }
  const optimistic = addMessage("你", text, "user");
  const live = startSendingBubble();
  localRev++;
  pendingDraftSubmission.value = id;
  pendingSends++;
  let response: Awaited<ReturnType<typeof api.startSession>>;
  try {
    response = await api.startSession(body, text);
  } catch (err) {
    receipt.reject();
    dropOptimistic(optimistic);
    dropOptimistic(live);
    throw err;
  } finally {
    if (pendingDraftSubmission.value === id) pendingDraftSubmission.value = null;
    pendingSends--;
  }
  receipt.accept();
  const { session: s, accepted } = response;
  if (draftId === id) draftId = null;
  sessionIndex.remember({ ...s, messages: accepted.user ? 1 : 0, turn: accepted.turn });
  refreshTasks();
  refreshSessionsBar();
  if (composerKey.value !== id) return; // 受理成功，但人已经在读别的会话。
  if (my !== epoch) { await enterSession(s.id); return; }
  selection.value = { kind: "session", id: s.id };
  saveLastSession(s.id);
  settleOptimisticUser(optimistic, accepted.user);
  live.run_id = accepted.turn.run_id;
  live.phase = "waiting";
  localRev++;
  await pollTurn(s.id, accepted.turn.message_id, live);
}
async function stopCurrent(): Promise<void> {
  const sid = sessionID.value;
  if (!sid) return; // 草稿没有会话可停
  await runComposerRequest("stop", async () => {
    try {
      if (rerollingId.value && await stopReroll(sid)) return;
      await api.stop(sid);
    } catch (err) {
      toast(`停止失败：${errText(err)}`, "error");
    }
  });
}
function onComposerSubmit(text: string): void {
  if (!text) {
    if (canContinue.value && !hasLivePoll()) {
      void resend().catch((err) => toast(`续写失败：${errText(err)}`, "error"));
    }
    return;
  }
  liftOverlays();
  overlaysRef.value?.hidePalette();
  if (draft.value && pendingDraftSubmission.value === composerKey.value) { toast("首条消息正在发送"); return; }
  clearTimeout(previewTimer);
  const receipt = sessionDrafts.take(composerKey.value);
  const cmd = parseCommand(text);
  if (cmd) {
    receipt.accept();
    runCommand(cmd.name, cmd.args).catch((err) => toast(`命令失败：${errText(err)}`, "error"));
    return;
  }
  if (draft.value) {
    sendFromDraft(text, receipt).catch((err) => toast(`发送失败：${errText(err)}`, "error"));
    return;
  }
  send(text, receipt).catch((err) => toast(`发送失败：${errText(err)}`, "error"));
}

// —— 滚动隐藏上下栏（触屏；2026-10-17 用户定，默认开）——
// 味道照浏览器：**进度跟位移成正比**（不是"过阈值啪一下"）。方向是用户定的口径：
//   往下看（`scrollTop` ↑，内容前进）⇒ **顶栏**按位移逐步收起，底栏同时放回来；
//   往回看（`scrollTop` ↓）⇒ **底栏**逐步收起，顶栏放回来。
// 一次只藏一边（藏起来的那边由反向滚动放回）；到顶/见底立刻全放回（浏览器也这样）。
// 载体只有两个 CSS 变量（px），CSS 只做 translateY ⇒ 这里永远不碰布局。
// —— 设置视图（与对话同级，2026-10-10） ——
// 窄屏：进/出设置都把左抽屉归位（手机上别让它压着视图）；宽屏：不动侧栏（并排看没问题）。
async function onChatSaved() {
  const before = windowLimit.value;
  applyChatConfig(await api.getChat().catch(() => null));
  if (sessionID.value && before !== windowLimit.value) {
    await loadWindow({ reset: true, scroll: false });
  }
}
function onPrefsSaved() {
  brandPrefs.value = prefsSnapshot();
  macroRev.value += 1;
  refreshMacros();
  cmdMenu.value = commandMenuOn();
  if (!chromeHideOn()) resetChrome(document.querySelector("#messages-vue"));
  if (!cmdMenu.value) overlaysRef.value?.hidePalette();
}
// —— 拖拽调宽 ——
let uninstallViewportFit: (() => void) | null = null;
let nonCurrentRefreshTimer: number | null = null;
let nonCurrentRefreshInFlight = false;
let nonCurrentRefreshPending = false;
let liveSyncDisposed = false;
function scheduleNonCurrentSidebarRefresh(): void {
  if (liveSyncDisposed) return;
  if (nonCurrentRefreshTimer !== null) window.clearTimeout(nonCurrentRefreshTimer);
  nonCurrentRefreshTimer = window.setTimeout(() => {
    nonCurrentRefreshTimer = null;
    if (nonCurrentRefreshInFlight) {
      nonCurrentRefreshPending = true;
      return;
    }
    nonCurrentRefreshInFlight = true;
    void refreshSessionsBar().finally(() => {
      nonCurrentRefreshInFlight = false;
      if (nonCurrentRefreshPending && !liveSyncDisposed) {
        nonCurrentRefreshPending = false;
        scheduleNonCurrentSidebarRefresh();
      }
    });
  }, 250);
}

const runnersRevision = shallowRef(0);
provideRunnerControl((runnerId, request, result) => {
  const { action } = request;
  if (action === "refresh_catalog") {
    runnersRevision.value++;
    toast(result.sync_pending ? "目录刷新未能同步，请稍后重试。" : "已刷新工作机目录", result.sync_pending ? "error" : "ok");
    return;
  }
  if (action !== "add_workspace" && action !== "remove_workspace" && action !== "create" && action !== "rename" && action !== "delete") return;
  // 不改写目录缓存，只重读 Runner 发布的原生目录；SSE 也会通知其他页面/客户端。
  runnersRevision.value++;
  const target = runnerTarget.value;
  if ("workspace_id" in request && target?.runner_id === runnerId && target.agent_id === request.agent_id && target.workspace_id === request.workspace_id) {
    if (request.action === "remove_workspace" || request.action === "delete" && target.session_id === request.session_id) {
      runnerTarget.value = null;
      runnerInitial.value = undefined;
    } else if (request.action === "rename" && target.session_id === request.session_id && result.title) {
      runnerTarget.value = { ...target, title: result.title };
    }
  }
  if (result.sync_pending) toast("已在 Runner 上完成，项目列表暂未同步。Runner 将自动重试；稍后可在左栏刷新设备。", "info");
  else toast({ add_workspace: "已添加工作区", remove_workspace: "已移除工作区", create: "已新建本机会话", rename: "已重命名本机会话", delete: "已删除本机会话" }[action]);
});
const { onlineClients } = useLiveSync({
  api,
  onSessionChanged: (event: LiveSessionEvent) => {
    sessionIndex.invalidate();
    if (sessionID.value === event.session_id) void resyncOnForeground(event.session_id);
    else scheduleNonCurrentSidebarRefresh();
  },
  onSessionDeleted: (event: LiveSessionEvent) => {
    forgetConversation(event.session_id);
    if (sessionID.value !== event.session_id) { scheduleNonCurrentSidebarRefresh(); return; }
    void refreshSessionsBar();
    void startDraft();
    toast("当前会话已在其他客户端删除，已返回新对话");
  },
  onAgentsChanged: () => agentsLibrary.invalidate(),
  onRunnersChanged: () => { runnersRevision.value++; },
  onForeground: (hadHiddenChanges: boolean) => {
    runnersRevision.value++;
    void agentsLibrary.refresh().catch(() => {});
    if (hadHiddenChanges) sessionIndex.invalidate();
    void resyncOnForeground();
  },
});

function canReturnWithinApp(): boolean {
  return !!(
    document.querySelector(".v-overlay.v-overlay--active, .palette:not(.hidden), .picker:not(.hidden)")
    || activeChatMenu.value
    || overlaysRef.value?.isPaletteOpen()
    || overlaysRef.value?.isPickerOpen()
    || accountOpen.value
    || settingsOpen.value
    || sessionSettingsId.value
    || messageEditTarget.value
    || summaryEditTarget.value
    || imageVisible.value
    || projectVisible.value
    || (chatVisible.value && workspace.value !== "chat")
    || (window.matchMedia("(max-width: 700px)").matches && !leftHidden.value)
  );
}

function returnWithinApp(): void {
  // Let the topmost Vuetify dialog/menu own its Escape close and focus restoration.
  if (document.querySelector(".v-overlay.v-overlay--active")) {
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", cancelable: true }));
    return;
  }
  if (overlaysRef.value?.isPickerOpen()) { overlaysRef.value.hidePicker(); return; }
  if (overlaysRef.value?.isPaletteOpen()) { overlaysRef.value.hidePalette(); return; }
  if (sessionSettingsId.value) { sessionSettingsId.value = null; return; }
  if (settingsOpen.value) { settingsModalRef.value?.handleAppBack(); return; }
  if (accountOpen.value) { leaveAccount(); return; }
  if (activeChatMenu.value) { activeChatMenu.value = null; return; }
  if (window.matchMedia("(max-width: 700px)").matches && !leftHidden.value) { closeLeftDrawer(); return; }
  if (imageVisible.value || projectVisible.value) { selectSidebarMode("chat"); return; }
  if (chatVisible.value && workspace.value !== "chat") selectWorkspace("chat");
}

onMounted(() => {
  installSidePanels();
  startTasksPolling();
  flowCallsTimer = window.setInterval(() => { void refreshFlowCalls(); }, 700);
  void refreshFlowCalls();
  // 键盘缩小视觉视口时，消息窗口只在本来贴尾的情况下继续跟随。
  uninstallViewportFit = installViewportFit();
  installOverlayLayout();
  boot().catch((err) => {
    connText = "未连接";
    loadingSession.value = false;
    refreshStatusline("idle");
    toast(`启动失败：${errText(err)}`, "error");
  });
});
const refreshAndroidBack = useAndroidAppBack({ canGoBack: canReturnWithinApp, onBack: returnWithinApp });
watch(
  [settingsOpen, accountOpen, sidebarMode, sessionSettingsId, messageEditTarget, summaryEditTarget, workspace, activeChatMenu, leftHidden],
  refreshAndroidBack,
  { flush: "post" },
);
onUnmounted(() => {
  uninstallViewportFit?.();
  uninstallViewportFit = null;

  stopTasksPolling();
  if (flowCallsTimer !== null) { clearInterval(flowCallsTimer); flowCallsTimer = null; }
  uninstallOverlayLayout();
  uninstallSidePanels();
  liveSyncDisposed = true;
  if (nonCurrentRefreshTimer !== null) { window.clearTimeout(nonCurrentRefreshTimer); nonCurrentRefreshTimer = null; }
  if (queuedResyncTimer !== null) { window.clearTimeout(queuedResyncTimer); queuedResyncTimer = null; }
});
</script>

<template>
  <VApp>
    <UpdateBar
      v-if="reloadSeconds !== null || backendUpdate || backendUpdating"
      :reload-seconds="reloadSeconds"
      :backend-message="backendUpdateMessage"
      :busy="backendUpdating"
      @update-backend="runBackendUpdate"
    />
    <div id="columns">
      <SessionBar
        :sessions="sessionsCache"
        :current-id="sessionID"
        :collapsed="leftHidden"
        :online-clients="onlineClients"
        :busy-ids="busyIds"
        :pending-actions="pendingSessionActions"
        :loading="sessionsLoading"
        :refreshing="sessionsRefreshing"
        :brand-name="brandPrefs.brand_name"
        :brand-icon="brandPrefs.brand_icon"
        :mode="sidebarMode"
        :runners-revision="runnersRevision"
        :active-runner-session="projectVisible ? runnerTarget : null"
        :image-jobs="imageEntries"
        :active-image-id="imageTab === 'work' && imageVisible ? imageGroupId ?? undefined : undefined"
        :images-reading="imagesReading"
        :images-next-page="!!imagesNextBefore"
        :images-error="imagesError"
        @update:mode="selectSidebarMode"
        @prefetch="prefetchSession"
        @toggle-left="toggleLeftFromButton"
        @select="(id) => { closeLeftDrawer(); backToChat(); enterSession(id).catch((err) => toast(`进会话失败：${errText(err)}`, 'error')); }"
        @settings="(id) => { sessionSettingsId = id; }"
        @copy="copySessionFromBar"
        @export="exportSessionFromBar"
        @close="askDeleteSession"
        @new="newSession"
        @new-image="newImageDraft"
        @select-image="openImageJob"
        @select-runner-session="openRunnerSession"
        @manage-runner-project="runnerProjectTask = $event"
        @runner-project-created="finishRunnerProject"
        @runner-availability="runnerOnline = $event"
        @load-more-images="imageJobs.loadMore()"
        @refresh-images="imageJobs.refresh()"
        @open-settings="() => { accountOpen = false; openSettings(); }"
        @open-account="openAccount"
        @favorite-change="changeFavorite"
        @open-update="() => { accountOpen = false; openManage('update'); }"
      />
      <div id="content">
      <AccountPane v-if="accountOpen" @back="leaveAccount">
        <template #sidebar-toggle>
          <SidebarToggle v-if="leftHidden || leftDrawerMode" id="sidebar-open" @click="toggleLeftFromButton" />
        </template>
      </AccountPane>
      <ImageWorkspace v-if="imageOpened" v-show="imageVisible" v-model:tab="imageTab" :active="imageVisible"
        :new-draft="imageDraft" :jobs="imageJobs" :work-job="imageWorkJob" :work-group="imageGroupId"
        :ask="askConfirm" :provider-revision="providerRevision" :refreshing-channels="refreshingChannels"
        @submit="submitImage" @open-work="openImageJob"
        @edit-channel="openQuickProvider" @add-channel="openQuickProvider()" @refresh-channels="refreshAllChannels">
        <template #sidebar-toggle>
          <SidebarToggle v-if="imageVisible && (leftHidden || leftDrawerMode)" id="sidebar-open" @click="toggleLeftFromButton" />
        </template>
      </ImageWorkspace>
      <RunnerConversation v-if="projectVisible || runnerTarget" v-show="projectVisible" :key="runnerTargetKey" :target="runnerTarget"
        :initial="runnerInitial" :stream-effect="streamEffect" :active="projectVisible" :runner-online="runnerOnline" @manage="runnerProjectTask = $event">
        <template #sidebar-toggle>
          <SidebarToggle v-if="projectVisible && (leftHidden || leftDrawerMode)" id="sidebar-open" @click="toggleLeftFromButton" />
        </template>
      </RunnerConversation>
      <RunnerProjectDialog v-if="projectVisible && runnerProjectTask" :task="runnerProjectTask"
        @close="runnerProjectTask = undefined" @done="finishRunnerProject" />
      <section id="chat-col" v-show="chatVisible">
    <ChatControls
      :model-groups="modelGroups"
      :selected-model="selectedModel"
      :workspace="workspace"
      :loading="loadingSession"
      :default-model="defaultModel"
      :saving-model-default="savingModelDefault"
      :refreshing-channels="refreshingChannels"
      :flow="currentAgentIsFlow"
      @select-workspace="selectWorkspace"
      @select-model="selectSessionModel"
      @read-model-default="readModelDefault"
      @save-model-default="saveModelDefault"
      @refresh-channels="refreshAllChannels"
      @edit-channel="openQuickProvider"
      @add-channel="openQuickProvider()"
    >
      <template #sidebar-toggle>
        <SidebarToggle v-if="chatVisible && (leftHidden || leftDrawerMode)" id="sidebar-open" @click="toggleLeftFromButton" />
      </template>
    </ChatControls>
        <!-- 聊天 / 上下文：VTabsWindow 真正负责左右滑动；顶栏的 VTabs 只管 tab 条。 -->
        <VTabsWindow v-model="workspace" class="workspace-window">
        <VTabsWindowItem value="chat">
        <div class="workspace-pane" :class="{ 'empty-draft': emptyDraft }">
        <main id="messages-vue" ref="messages-pane" tabindex="0" aria-label="消息记录" :aria-busy="loadingSession" @scroll.passive="onChatScroll">
          <div class="messages-inner">
          <div v-if="loadingSession" class="chat-skeleton" aria-hidden="true">
            <span class="sk-question"></span>
            <span class="sk-line sk-a"></span>
            <span class="sk-line sk-b"></span>
            <span class="sk-line sk-c"></span>
          </div>
          <div v-if="emptyDraft" class="draft-welcome">
            <h2>{{ brandPrefs.welcome_text }}</h2>
            <p class="dw-sub dw-identity"><span>{{ draftAgentName }}</span> <span>{{ draftModelName }}</span></p>
          </div>
          <VBtn
            v-if="olderSegments > 0"
            id="load-more"
            variant="outlined"
            size="small"
            :loading="loadingMore"
            :disabled="loadingMore"
            @click="loadMore"
          >↑ 加载更多历史（还有 {{ olderSegments }} 段）</VBtn>
          <Transition name="session-reveal">
          <div v-if="!loadingSession" class="session-transcript">
          <AnswerTranscript :rows="chatRows" :live-text="streamDisplay.text" :window-from="windowFrom" :rerolling-id="rerollingId">
            <template #summary="{ row, readingKey }">
            <SummaryCard
              :data-reading-key="readingKey"
              :compact-actions="compactActions"
              :summary="row.summary"
              :from-idx="row.fromIdx"
              :to-idx="row.toIdx"
              :rows="row.rows"
              :loading="row.loading"
              :raw-error="summaryErrors.get(row.summary.id)"
              :reroll="summaryReroll.active && summaryReroll.target_summary_id === row.summary.id ? summaryReroll : null"
              :candidate-loading="summaryCandidateAction?.id === row.summary.id ? summaryCandidateAction.action : null"
              :undo-loading="undoSummaryAction?.id === row.summary.id && undoSummaryAction.loading"
              :macros="macroValues"
              @toggle-raw="(open) => onSummaryToggle(row.summary.id, open)"
              @refresh="runSummaryCandidate(row.summary.id)"
              @edit="openSummaryEdit(row.summary)"
              @version="(d) => runSummaryCandidate(row.summary.id, d)"
              @undo="undoSummary(row.summary.id)"
            />
            </template>
            <template #message="{ row, presentation, readingKey }">
            <MessageBubble
              v-bind="presentation"
              :compact-actions="compactActions"
              :data-reading-key="readingKey"
              :who="row.msg.who"
              :idx="row.displayIdx"
              :role="row.msg.role"
              :content="bubbleContent(row.msg)"
              :reasoning="bubbleReasoning(row.msg)"
              :reasoning-ms="row.msg.reasoningMs"
              :duration-ms="rowDuration(row.msg)"
              :message-id="row.msg.messageId"
              :deleting="!!row.msg.messageId && messageDeletionRequests.get(row.msg.messageId) === 'request'"
              :prompt-id="row.msg.messageId === lastMsgId ? latestPromptId : null"
              :is-last="!!row.msg.messageId && row.msg.messageId === lastMsgId"
              :streaming="!!row.msg.stream || isLive(row.msg)"
              :stream-effect="streamEffect"
              :phase="String(row.msg.phase || '')"
              :kind="row.msg.kind || 'chat'"
              :status="row.msg.status || 'done'"
              :tool="row.msg.tool"
              :sources="row.msg.sources"
              :tools="row.msg.tools"
              :usage="row.msg.usage"
              :macros="macroValues"
              :reroll="currentAgentIsFlow ? null : (row.msg.messageId && rerollState.active && rerollState.target_message_id === row.msg.messageId ? rerollState : null)"
              :flow="currentAgentIsFlow"
              @edit="onBubbleEdit"
              @delete="onBubbleDelete"
              @reroll="rerollNow"
              @reroll-go="rerollGo"
              @regenerate="regenerateNow"
            />
            </template>
          </AnswerTranscript>
          </div>
          </Transition>
          </div>
        </main>
        <span class="d-sr-only" role="status">{{ loadingSession ? '正在加载对话' : '' }}</span>
        <span class="d-sr-only" role="status">{{ hasNewReply ? '有新回复' : '' }}</span>
        <div v-if="awayFromLatest && !loadingSession && chatRows.length" class="latest-jump">
          <VBtn type="button" variant="flat" :color="hasNewReply ? 'secondary-container' : 'surface-container-high'"
            rounded="xl" elevation="1" aria-controls="messages-vue" @click="returnToLatest">
            <span class="latest-arrow" aria-hidden="true" v-html="ICONS.down"></span>
            <span v-if="hasNewReply">有新回复 · </span>回到最新
          </VBtn>
        </div>
    <Composer
      ref="composerRef"
      :menu-on="cmdMenu"
      :disabled="loadingSession"
      :submitting="draft && pendingDraftSubmission === composerKey"
      :model-value="sessionDrafts.get(composerKey)"
      @update:model-value="(value) => sessionDrafts.set(composerKey, value)"
      :thinking="currentThinking"
      :thinking-options="thinkingChoices"
      :native-tools="currentAllTools"
      :native-tools-disabled="sessionInfo.native_tools_disabled ?? []"
      :thinking-pending="composerRequestPending('thinking')"
      :tools-pending="composerRequestPending('tools')"
      :rerolling="!!rerollingId"
      :stopping="composerRequestPending('stop')"
      :can-continue="canContinue"
      :flow="currentAgentIsFlow"
      @select-thinking="setThinking"
      @toggle-native-tool="toggleNativeTool"
      @input-text="onComposerInput"
      @keydown="onComposerKeydown"
      @submit="onComposerSubmit"
      @stop="stopCurrent"
      @menu="() => overlaysRef?.showPalette(filterCommands(''))"
    >
      <template #toolbar>
        <AgentMenu
          :agents="vueAgents"
          :model-value="sessionInfo.agent_id || ''"
          :pending="composerRequestPending('agent')"
          @select="selectSessionAgent"
          @configure="openAgentFlow"
        />
      </template>
      <template #status>
        <ContextRing
          ref="contextRingRef"
          :flow="currentAgentIsFlow"
          :flow-calls="flowCalls"
          :flow-active-nodes="flowActiveNodes"
          :session-id="loadingSession ? '' : sessionInfo.id"
          :request-overrides="sessionInfo.request_overrides"
          :macros-loading="macrosLoading"
          :macros-error="macrosError"
          :saving-overrides="!!sessionInfo.id && savingRequestOverrides.has(sessionInfo.id)"
          :canceling-tasks="cancelingTasks"
          :context-usage-loading="contextUsageLoading"
          :context-usage-error="contextUsageError"
          @open-workflow="selectWorkspace('context')"
          @save-overrides="saveRequestOverrides"
          @cancel-queue="cancelQueue"
          @cancel-task="cancelTask"
          @refresh-macros="refreshMacros"
        />
      </template>
    </Composer>
        </div>
        </VTabsWindowItem>
    <!-- 上下文工作区（2026-10-29 用户定）：与消息列 + 输入行互斥 —— 同一块地方换个视角看。
         顶栏不在切换范围内（它自己带着那颗开关，切掉就找不回来了）。 -->
    <VTabsWindowItem value="context">
    <div class="workspace-pane">
    <ContextWorkspace
      ref="payloadbarRef"
      :active="chatVisible && workspace === 'context'"
      :has-session="!!sessionInfo.id"
      :session-id="loadingSession ? '' : sessionInfo.id"
      :session-loading="loadingSession"
      :default-blocks="compactDefault"
      :flow="currentAgentIsFlow"
      :agent="currentAgent"
      :wire="outgoingWire"
      :preview-loading="loadingSession || outgoingLoading"
      :preview-error="outgoingError"
      :state-loading="loadingSession || stateLoading"
      :state-error="stateError"
      :tree-loading="loadingSession || treeLoading"
      :tree-error="treeError"
      :compact-preview-loading="compactPreviewLoading"
      :compact-starting="compactStarting"
      :undo-loading-id="undoSummaryAction?.loading ? undoSummaryAction.id : null"
      @flow-saved="refreshAgents"
      @edit-flow-agent="openAgentFlow"
      @compact="(n) => compactNow(n ?? undefined)"
      @compact-payload="previewCompactPayload"
      @tab="onPayloadTab"
      @undo="undoSummary"
      @preview="onPayloadPreview"
      @advanced-done="onAdvancedDone"
    />
    </div>
    </VTabsWindowItem>
        </VTabsWindow>
      </section>
      <SettingsModal v-if="settingsOpen"
        ref="settingsModal"
        :only="settingsOnly"
        :focus-agent-id="agentFocus"
        :quick-provider="quickProvider"
        :ask="askConfirm"
        :esc-blocked="!!sessionSettingsId"
        :agents-library="agentsLibrary"
        @close="closeSettings"
        @sessions-changed="onManagedSessionsChanged"
        @models-changed="onModelsChanged"
        @chat-saved="onChatSaved"
        @prefs-saved="onPrefsSaved"
        @restart-ready="scheduleReload"
        @goto-session="(id) => { sidebarMode = 'chat'; closeSettings(); enterSession(id).catch((err) => toast(`进会话失败：${errText(err)}`, 'error')); }"
      >
        <template #sidebar-toggle>
          <SidebarToggle v-if="leftHidden" id="sidebar-open" @click="toggleLeftFromButton" />
        </template>
      </SettingsModal>
      </div>
    </div>
    <Toast ref="toastRef" />
    <!-- 更新条：只在检测到新版本时出现（挂根层 —— 设置视图开着也该看得见）。 -->
    <!-- Overlays 挂根层（不在聊天视图里）：设置视图开着时"确认"也要能弹（fixed 定位照旧）。 -->
    <Overlays ref="overlaysRef" @run-command="(n) => runCommand(n, []).catch((err) => toast(`命令失败：${errText(err)}`, 'error'))" @pick="onPickAction" />
    <SummaryEditor
      v-if="summaryEditTarget"
      :key="summaryEditTarget.key"
      :session-id="summaryEditTarget.sessionId"
      :summary="summaryEditTarget.summary"
      @close="summaryEditTarget = null"
      @saved="onSummaryEdited"
    />
    <MessageEditor
      v-if="messageEditTarget"
      :key="messageEditTarget.key"
      :session-id="messageEditTarget.sessionId"
      :message="messageEditTarget.message"
      :start-with-reasoning="messageEditTarget.startWithReasoning"
      :rerollable="messageEditTarget.rerollable"
      :flow="currentAgentIsFlow"
      @close="messageEditTarget = null"
      @saved="onMessageEdited"
    />
    <SessionSettings
      v-if="sessionSettingsId"
      :session-id="sessionSettingsId"
      :save-session="patchSession"
      @close="sessionSettingsId = null"
      @renamed="(saved) => { if (sessionSettingsId === saved.id) sessionSettingsId = null; }"
    />
  </VApp>
</template>
