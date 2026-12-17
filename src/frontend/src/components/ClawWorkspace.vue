<script setup lang="ts">
import { computed, nextTick, onUnmounted, reactive, ref, shallowRef, watch, useTemplateRef } from "vue";
import { VBtn, VBtnToggle, VSwitch, VTextarea, VTextField } from "vuetify/components";
import type { Claw, ClawRun, ClawWorkspaceFile, Message } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import { errText } from "../types/app.ts";
import { renderMarkdown, splitState } from "../utils/markdown.ts";
import { sharedApi } from "../utils/prefs.ts";
import RequestLoading from "./RequestLoading.vue";

const props = defineProps<{
  claw: Claw | null;
  active: boolean;
  loading?: boolean;
  error?: string;
  agentLabel?: string;
  modelLabel?: string;
  toggleVisible?: boolean;
}>();
const emit = defineEmits<{ retry: []; updated: [claw: Claw]; deleted: [id: string]; refresh: [] }>();
const api = sharedApi();
type Tab = "chat" | "workspace" | "settings";
const tab = ref<Tab>("chat");
const modelDisplay = computed(() => props.modelLabel || (props.claw ? `${props.claw.provider}/${props.claw.model}` : ""));
const agentDisplay = computed(() => props.agentLabel || props.claw?.agent_id || "");

const messages = shallowRef<Message[]>([]);
const messagesError = ref("");
const turnPhase = ref("idle");
const turnError = ref("");
const draft = ref("");
const sending = ref(false);
const waking = ref(false);
const stopping = ref(false);
const sendError = ref("");
const messagesEl = useTemplateRef<HTMLDivElement>("messagesEl");
const chatDrafts = new Map<string, string>();
let pollTimer: number | undefined;
let metaTimer: number | undefined;
let pollBusy = false;
let pollToken = 0;
let selectionEpoch = 0;
const busy = computed(() => turnPhase.value === "pending" || turnPhase.value === "streaming");
const rendered = computed(() => messages.value.flatMap((message) => {
  const cleaned = splitState(message.content).cleaned;
  if (message.role === "assistant" && !cleaned.trim()) return [];
  const statusLabel = message.status === "canceled" ? "已取消" : message.status === "truncated" ? "输出已截断" :
    message.status === "interrupted" ? "已中断" : message.status === "failed" ? "失败" : "";
  return [{ ...message, html: renderMarkdown(cleaned), statusLabel }];
}));

async function scrollMessages(): Promise<void> {
  await nextTick();
  const element = messagesEl.value;
  if (element) element.scrollTop = element.scrollHeight;
}

async function refreshMessages(silent = false): Promise<void> {
  const current = props.claw;
  if (!current || pollBusy) return;
  const epoch = selectionEpoch;
  const token = ++pollToken;
  pollBusy = true;
  try {
    const [list, status] = await Promise.all([
      api.clawMessages(current.id),
      api.status(current.session_id).catch(() => null),
    ]);
    if (token !== pollToken || epoch !== selectionEpoch || props.claw?.id !== current.id) return;
    const changed = list.length !== messages.value.length || list.at(-1)?.id !== messages.value.at(-1)?.id;
    messages.value = list;
    if (status) {
      turnPhase.value = status.phase;
      turnError.value = status.error || "";
    }
    messagesError.value = "";
    if (changed) {
      void scrollMessages();
      emit("refresh");
    }
  } catch (cause) {
    if (token === pollToken && epoch === selectionEpoch && props.claw?.id === current.id && !silent) {
      messagesError.value = errText(cause);
    }
  } finally {
    if (token === pollToken) pollBusy = false;
  }
}

function stopPoll(): void {
  if (pollTimer !== undefined) {
    window.clearInterval(pollTimer);
    pollTimer = undefined;
  }
  pollToken++;
  pollBusy = false;
}

function startPoll(): void {
  stopPoll();
  if (!props.active || !props.claw || tab.value !== "chat") return;
  void refreshMessages();
  pollTimer = window.setInterval(() => { void refreshMessages(true); }, 1200);
}

function syncMetaTimer(): void {
  if (metaTimer !== undefined) {
    window.clearInterval(metaTimer);
    metaTimer = undefined;
  }
  if (props.active && props.claw) {
    metaTimer = window.setInterval(() => emit("refresh"), 15000);
  }
}

async function sendMessage(): Promise<void> {
  const current = props.claw;
  const content = draft.value.trim();
  if (!current || !content || sending.value || busy.value) return;
  const epoch = selectionEpoch;
  sending.value = true;
  sendError.value = "";
  const previous = content;
  draft.value = "";
  try {
    const accepted = await api.sendClawMessage(current.id, content);
    if (epoch !== selectionEpoch || props.claw?.id !== current.id) return;
    turnPhase.value = accepted.turn.phase || "pending";
    if (accepted.turn.error) turnError.value = accepted.turn.error;
    void refreshMessages(true);
    void scrollMessages();
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === current.id) {
      sendError.value = errText(cause);
      if (!draft.value) draft.value = previous;
      void refreshMessages(true);
    }
  } finally {
    if (epoch === selectionEpoch) sending.value = false;
  }
}

async function wakeNow(): Promise<void> {
  const current = props.claw;
  if (!current || waking.value || sending.value || busy.value) return;
  const epoch = selectionEpoch;
  waking.value = true;
  sendError.value = "";
  turnError.value = "";
  try {
    const accepted = await api.wakeClaw(current.id);
    if (epoch !== selectionEpoch || props.claw?.id !== current.id) return;
    turnPhase.value = accepted.turn.phase || "pending";
    if (accepted.turn.error) turnError.value = accepted.turn.error;
    emit("refresh");
    if (tab.value === "chat") startPoll();
    else tab.value = "chat";
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === current.id) sendError.value = errText(cause);
  } finally {
    if (epoch === selectionEpoch) waking.value = false;
  }
}

async function stopTurn(): Promise<void> {
  const current = props.claw;
  if (!current || stopping.value) return;
  const epoch = selectionEpoch;
  stopping.value = true;
  sendError.value = "";
  try {
    await api.stop(current.session_id);
    if (epoch !== selectionEpoch || props.claw?.id !== current.id) return;
    void refreshMessages(true);
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === current.id) sendError.value = errText(cause);
  } finally {
    if (epoch === selectionEpoch) stopping.value = false;
  }
}

function setTab(value: unknown): void {
  if (value === "chat" || value === "workspace" || value === "settings") tab.value = value;
}

// ── 工作区文件管理器 ───────────────────────────────────────────────────
const entries = shallowRef<ClawWorkspaceFile[]>([]);
const filesLoading = ref(false);
const filesError = ref("");
const searchQuery = ref("");
const expandedDirs = reactive(new Set<string>());
let workspaceInitialized = false;
const selectedDir = ref("");
const newKind = ref<"" | "file" | "dir">("");
const newEntryPath = ref("");
const creatingEntry = ref(false);
const editingPath = ref("");
const editingName = ref("");
const renamingEntry = ref(false);
const confirmDeletePath = ref("");
const deletingPath = ref("");
const currentFile = ref("");
const fileContent = ref("");
const savedContent = ref("");
const fileLoading = ref(false);
const fileSaving = ref(false);
const fileDirty = computed(() => fileContent.value !== savedContent.value);
const fileDrafts = reactive(new Map<string, string>());
let fileRequest = 0;
let workspaceToken = 0;
const fileKey = (clawId: string, path: string) => `${clawId}\u0000${path}`;

interface TreeRow {
  entry: ClawWorkspaceFile;
  depth: number;
  label: string;
}

const visibleRows = computed<TreeRow[]>(() => {
  const query = searchQuery.value.trim().toLowerCase();
  if (query) {
    return entries.value
      .filter((entry) => entry.path.toLowerCase().includes(query))
      .slice()
      .sort((a, b) => a.kind === b.kind ? a.path.localeCompare(b.path, "zh-CN") : a.kind === "dir" ? -1 : 1)
      .map((entry) => ({ entry, depth: 0, label: entry.path }));
  }
  const children = new Map<string, ClawWorkspaceFile[]>();
  for (const entry of entries.value) {
    const parent = entry.path.includes("/") ? entry.path.slice(0, entry.path.lastIndexOf("/")) : "";
    const list = children.get(parent) ?? [];
    list.push(entry);
    children.set(parent, list);
  }
  for (const list of children.values()) {
    list.sort((a, b) => a.kind === b.kind ? a.name.localeCompare(b.name, "zh-CN") : a.kind === "dir" ? -1 : 1);
  }
  const rows: TreeRow[] = [];
  const walk = (parent: string, depth: number) => {
    for (const entry of children.get(parent) ?? []) {
      rows.push({ entry, depth, label: entry.name });
      if (entry.kind === "dir" && expandedDirs.has(entry.path)) walk(entry.path, depth + 1);
    }
  };
  walk("", 0);
  return rows;
});
const lineCount = computed(() => fileContent.value ? fileContent.value.split("\n").length : 0);
const charCount = computed(() => fileContent.value.length);
const newKindPlaceholder = computed(() => newKind.value === "dir" ? "例如 notes 或 projects/todo" : "例如 notes.md 或 notes/todo.md");

function sizeLabel(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10240 ? 1 : 0)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function dirnameOf(path: string): string {
  const index = path.lastIndexOf("/");
  return index >= 0 ? path.slice(0, index) : "";
}

function isPathInside(path: string, root: string): boolean {
  return path === root || path.startsWith(root + "/");
}

function expandAncestors(path: string): void {
  let parent = dirnameOf(path);
  while (parent) {
    expandedDirs.add(parent);
    parent = dirnameOf(parent);
  }
}

function fileHasDraft(path: string): boolean {
  const current = props.claw;
  if (!current) return false;
  return (currentFile.value === path && fileDirty.value && !fileLoading.value) || fileDrafts.has(fileKey(current.id, path));
}

function remapDraftKeys(clawId: string, oldRoot: string, newRoot: string): void {
  for (const key of [...fileDrafts.keys()]) {
    if (!key.startsWith(clawId + "\u0000")) continue;
    const path = key.slice(clawId.length + 1);
    if (!isPathInside(path, oldRoot)) continue;
    const value = fileDrafts.get(key) ?? "";
    fileDrafts.delete(key);
    fileDrafts.set(fileKey(clawId, newRoot + path.slice(oldRoot.length)), value);
  }
}

function removeDraftKeys(clawId: string, root: string): void {
  for (const key of [...fileDrafts.keys()]) {
    if (!key.startsWith(clawId + "\u0000")) continue;
    if (isPathInside(key.slice(clawId.length + 1), root)) fileDrafts.delete(key);
  }
}

function currentBusyFor(path: string): boolean {
  return (fileLoading.value || fileSaving.value) && isPathInside(currentFile.value, path);
}

async function loadWorkspace(): Promise<void> {
  const current = props.claw;
  if (!current) return;
  const epoch = selectionEpoch;
  const token = ++workspaceToken;
  filesLoading.value = true;
  filesError.value = "";
  try {
    const list = await api.clawWorkspace(current.id);
    if (epoch !== selectionEpoch || props.claw?.id !== current.id || token !== workspaceToken) return;
    entries.value = list;
    if (!workspaceInitialized) {
      for (const entry of list) if (entry.kind === "dir") expandedDirs.add(entry.path);
      workspaceInitialized = true;
    }
    if (currentFile.value && !list.some((entry) => entry.kind === "file" && entry.path === currentFile.value)) {
      if (fileDirty.value && !fileLoading.value) fileDrafts.set(fileKey(current.id, currentFile.value), fileContent.value);
      fileRequest++;
      currentFile.value = "";
      fileContent.value = "";
      savedContent.value = "";
      fileLoading.value = false;
    }
    if (selectedDir.value && !list.some((entry) => entry.kind === "dir" && entry.path === selectedDir.value)) {
      selectedDir.value = "";
    }
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === current.id && token === workspaceToken) filesError.value = errText(cause);
  } finally {
    if (token === workspaceToken) filesLoading.value = false;
  }
}

function toggleDir(entry: ClawWorkspaceFile): void {
  filesError.value = "";
  if (searchQuery.value) {
    searchQuery.value = "";
    expandAncestors(entry.path);
    expandedDirs.add(entry.path);
    selectedDir.value = entry.path;
    return;
  }
  selectedDir.value = entry.path;
  if (expandedDirs.has(entry.path)) expandedDirs.delete(entry.path);
  else expandedDirs.add(entry.path);
}

async function openFile(path: string): Promise<void> {
  const current = props.claw;
  if (!current) return;
  const epoch = selectionEpoch;
  if (currentFile.value && fileDirty.value && !fileLoading.value) {
    fileDrafts.set(fileKey(current.id, currentFile.value), fileContent.value);
  }
  const token = ++fileRequest;
  currentFile.value = path;
  selectedDir.value = "";
  expandAncestors(path);
  filesError.value = "";
  fileLoading.value = true;
  const key = fileKey(current.id, path);
  const cachedDraft = fileDrafts.get(key);
  fileContent.value = cachedDraft ?? "";
  savedContent.value = "";
  try {
    const file = await api.readClawFile(current.id, path);
    if (epoch !== selectionEpoch || props.claw?.id !== current.id || token !== fileRequest || currentFile.value !== path) return;
    savedContent.value = file.content;
    if (cachedDraft !== undefined) {
      if (cachedDraft === file.content) {
        fileDrafts.delete(key);
        fileContent.value = file.content;
      } else {
        fileContent.value = cachedDraft;
      }
    } else {
      fileContent.value = file.content;
    }
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === current.id && token === fileRequest && currentFile.value === path) {
      filesError.value = errText(cause);
    }
  } finally {
    if (token === fileRequest) fileLoading.value = false;
  }
}

async function saveFile(): Promise<void> {
  const current = props.claw;
  const path = currentFile.value;
  if (!current || !path || fileSaving.value || fileLoading.value) return;
  const epoch = selectionEpoch;
  const content = fileContent.value;
  const key = fileKey(current.id, path);
  fileSaving.value = true;
  filesError.value = "";
  try {
    await api.writeClawFile(current.id, path, content);
    if (fileDrafts.get(key) === content) fileDrafts.delete(key);
    if (epoch !== selectionEpoch || props.claw?.id !== current.id) return;
    if (currentFile.value === path) {
      savedContent.value = content;
      if (fileContent.value === content) fileDrafts.delete(key);
      else fileDrafts.set(key, fileContent.value);
    }
    await loadWorkspace();
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === current.id) filesError.value = errText(cause);
  } finally {
    if (epoch === selectionEpoch) fileSaving.value = false;
  }
}

function startCreate(kind: "file" | "dir"): void {
  newKind.value = kind;
  const prefix = selectedDir.value || dirnameOf(currentFile.value);
  newEntryPath.value = prefix ? prefix + "/" : "";
  editingPath.value = "";
  confirmDeletePath.value = "";
  filesError.value = "";
}

function cancelCreate(): void {
  newKind.value = "";
  newEntryPath.value = "";
}

async function submitCreate(): Promise<void> {
  const current = props.claw;
  const kind = newKind.value;
  const rawPath = newEntryPath.value.trim();
  if (!current || !kind || !rawPath || creatingEntry.value) return;
  const epoch = selectionEpoch;
  creatingEntry.value = true;
  filesError.value = "";
  try {
    const createdPath = kind === "file"
      ? (await api.createClawFile(current.id, rawPath)).name
      : (await api.createClawDir(current.id, rawPath)).path;
    if (epoch !== selectionEpoch || props.claw?.id !== current.id) return;
    expandAncestors(createdPath);
    if (kind === "dir") {
      expandedDirs.add(createdPath);
      selectedDir.value = createdPath;
    }
    newKind.value = "";
    newEntryPath.value = "";
    await loadWorkspace();
    if (epoch === selectionEpoch && props.claw?.id === current.id && kind === "file") await openFile(createdPath);
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === current.id) filesError.value = errText(cause);
  } finally {
    if (epoch === selectionEpoch) creatingEntry.value = false;
  }
}

function startRename(entry: ClawWorkspaceFile): void {
  if (currentBusyFor(entry.path)) {
    filesError.value = "当前文件正在保存或读取，请稍后再操作。";
    return;
  }
  editingPath.value = entry.path;
  editingName.value = entry.path;
  confirmDeletePath.value = "";
  newKind.value = "";
  filesError.value = "";
}

function cancelRename(): void {
  editingPath.value = "";
  editingName.value = "";
}

async function submitRename(): Promise<void> {
  const current = props.claw;
  const oldPath = editingPath.value;
  const newPath = editingName.value.trim();
  if (!current || !oldPath || renamingEntry.value) return;
  if (!newPath) {
    filesError.value = "新路径不能为空。";
    return;
  }
  if (newPath === oldPath) {
    cancelRename();
    return;
  }
  if (currentBusyFor(oldPath)) {
    filesError.value = "当前文件正在保存或读取，请稍后再操作。";
    return;
  }
  const epoch = selectionEpoch;
  renamingEntry.value = true;
  filesError.value = "";
  try {
    const result = await api.renameClawPath(current.id, oldPath, newPath);
    if (epoch !== selectionEpoch || props.claw?.id !== current.id) return;
    const clean = result.path || newPath;
    remapDraftKeys(current.id, oldPath, clean);
    if (isPathInside(currentFile.value, oldPath)) {
      currentFile.value = clean + currentFile.value.slice(oldPath.length);
    }
    if (isPathInside(selectedDir.value, oldPath)) {
      selectedDir.value = clean + selectedDir.value.slice(oldPath.length);
    }
    for (const dir of [...expandedDirs]) {
      if (!isPathInside(dir, oldPath)) continue;
      expandedDirs.delete(dir);
      expandedDirs.add(clean + dir.slice(oldPath.length));
    }
    expandAncestors(clean);
    editingPath.value = "";
    editingName.value = "";
    await loadWorkspace();
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === current.id) filesError.value = errText(cause);
  } finally {
    if (epoch === selectionEpoch) renamingEntry.value = false;
  }
}

function startDelete(entry: ClawWorkspaceFile): void {
  if (currentBusyFor(entry.path)) {
    filesError.value = "当前文件正在保存或读取，请稍后再操作。";
    return;
  }
  confirmDeletePath.value = entry.path;
  editingPath.value = "";
  newKind.value = "";
  filesError.value = "";
}

function cancelDelete(): void {
  confirmDeletePath.value = "";
}

async function deleteEntry(entry: ClawWorkspaceFile): Promise<void> {
  const current = props.claw;
  if (!current || deletingPath.value) return;
  const epoch = selectionEpoch;
  deletingPath.value = entry.path;
  filesError.value = "";
  try {
    await api.deleteClawPath(current.id, entry.path);
    if (epoch !== selectionEpoch || props.claw?.id !== current.id) return;
    removeDraftKeys(current.id, entry.path);
    if (isPathInside(currentFile.value, entry.path)) {
      fileRequest++;
      currentFile.value = "";
      fileContent.value = "";
      savedContent.value = "";
      fileLoading.value = false;
    }
    if (isPathInside(selectedDir.value, entry.path)) selectedDir.value = "";
    for (const dir of [...expandedDirs]) {
      if (isPathInside(dir, entry.path)) expandedDirs.delete(dir);
    }
    confirmDeletePath.value = "";
    await loadWorkspace();
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === current.id) filesError.value = errText(cause);
  } finally {
    if (epoch === selectionEpoch) deletingPath.value = "";
  }
}

function deletePrompt(entry: ClawWorkspaceFile): string {
  const current = props.claw;
  const hasDraft = !!current && ((currentFile.value && fileDirty.value && isPathInside(currentFile.value, entry.path)) ||
    [...fileDrafts.keys()].some((key) => key.startsWith(current.id + "\u0000") &&
      isPathInside(key.slice(current.id.length + 1), entry.path)));
  const draft = hasDraft ? "（包含未保存修改）" : "";
  return entry.kind === "dir"
    ? `删除文件夹 ${entry.path} 及其全部内容${draft}？`
    : `删除文件 ${entry.path}${draft}？`;
}

// ── 设置与运行记录 ──────────────────────────────────────────────────────
const settings = reactive({ name: "", description: "", schedule_enabled: false, schedule_minutes: 60, wake_prompt: "" });
const settingsSaving = ref(false);
const settingsError = ref("");
const confirmDelete = ref(false);
const deleting = ref(false);
const runs = shallowRef<ClawRun[]>([]);
const runsError = ref("");
const webhookUrl = computed(() => props.claw ? `${api.base}/claws/${encodeURIComponent(props.claw.id)}/webhook` : "");
const settingsDrafts = new Map<string, typeof settings>();
let settingsOwner = "";
let runsRequest = 0;

function setScheduleEnabled(value: unknown): void {
  settings.schedule_enabled = value === true;
}

function applySettings(current: Claw): void {
  settings.name = current.name;
  settings.description = current.description;
  settings.schedule_enabled = current.schedule_enabled;
  settings.schedule_minutes = current.schedule_minutes;
  settings.wake_prompt = current.wake_prompt;
}

const settingsDirty = computed(() => {
  const current = props.claw;
  return !!current && (settings.name !== current.name || settings.description !== current.description ||
    settings.schedule_enabled !== current.schedule_enabled || settings.schedule_minutes !== current.schedule_minutes ||
    settings.wake_prompt !== current.wake_prompt);
});

watch(() => props.claw, (current) => {
  if (!current) {
    settingsOwner = "";
    return;
  }
  if (settingsOwner !== current.id) {
    if (settingsOwner) settingsDrafts.set(settingsOwner, { ...settings });
    settingsOwner = current.id;
    const cached = settingsDrafts.get(current.id);
    if (cached) Object.assign(settings, cached);
    else applySettings(current);
  } else if (!settingsDirty.value) {
    applySettings(current);
  }
}, { immediate: true });

watch(() => props.claw?.id, (id, previousId) => {
  if (previousId && previousId !== id) chatDrafts.set(previousId, draft.value);
  selectionEpoch++;
  stopPoll();
  fileRequest++;
  workspaceToken++;
  runsRequest++;
  sending.value = false;
  waking.value = false;
  stopping.value = false;
  fileSaving.value = false;
  fileLoading.value = false;
  creatingEntry.value = false;
  renamingEntry.value = false;
  deletingPath.value = "";
  editingPath.value = "";
  editingName.value = "";
  confirmDeletePath.value = "";
  newKind.value = "";
  newEntryPath.value = "";
  settingsSaving.value = false;
  deleting.value = false;
  confirmDelete.value = false;
  messages.value = [];
  messagesError.value = "";
  turnError.value = "";
  turnPhase.value = "idle";
  sendError.value = "";
  draft.value = id ? (chatDrafts.get(id) ?? "") : "";
  entries.value = [];
  searchQuery.value = "";
  expandedDirs.clear();
  workspaceInitialized = false;
  selectedDir.value = "";
  filesError.value = "";
  currentFile.value = "";
  fileContent.value = "";
  savedContent.value = "";
  runs.value = [];
  runsError.value = "";
  syncMetaTimer();
  if (id && props.active && tab.value === "chat") startPoll();
  else if (id) void refreshMessages();
  if (id && tab.value === "workspace") void loadWorkspace();
  if (id && tab.value === "settings") void loadRuns();
}, { immediate: true });

watch(() => props.active, (active) => {
  syncMetaTimer();
  if (active) {
    startPoll();
    if (tab.value === "workspace") void loadWorkspace();
    if (tab.value === "settings") void loadRuns();
  } else stopPoll();
}, { immediate: true });

watch(tab, (current) => {
  if (current === "chat") startPoll();
  else stopPoll();
  if (current === "workspace") void loadWorkspace();
  if (current === "settings") void loadRuns();
});

async function loadRuns(): Promise<void> {
  const current = props.claw;
  if (!current) return;
  const epoch = selectionEpoch;
  const token = ++runsRequest;
  runsError.value = "";
  try {
    const list = await api.clawRuns(current.id);
    if (epoch !== selectionEpoch || props.claw?.id !== current.id || token !== runsRequest) return;
    runs.value = list;
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === current.id && token === runsRequest) runsError.value = errText(cause);
  }
}

async function saveSettings(): Promise<void> {
  const current = props.claw;
  if (!current || settingsSaving.value) return;
  const minutes = Number(settings.schedule_minutes);
  if (!Number.isInteger(minutes) || minutes < 1 || minutes > 10080) {
    settingsError.value = "唤醒间隔必须是 1–10080 之间的整数。";
    return;
  }
  const epoch = selectionEpoch;
  const ownerId = current.id;
  settingsSaving.value = true;
  settingsError.value = "";
  try {
    const updated = await api.updateClaw(ownerId, {
      name: settings.name,
      description: settings.description,
      schedule_enabled: settings.schedule_enabled,
      schedule_minutes: minutes,
      wake_prompt: settings.wake_prompt,
    });
    settingsDrafts.delete(ownerId);
    emit("updated", updated);
    if (epoch !== selectionEpoch || props.claw?.id !== ownerId) return;
    applySettings(updated);
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === ownerId) settingsError.value = errText(cause);
  } finally {
    if (epoch === selectionEpoch) settingsSaving.value = false;
  }
}

function clearDraftsFor(clawId: string): void {
  for (const key of [...fileDrafts.keys()]) {
    if (key.startsWith(clawId + "\u0000")) fileDrafts.delete(key);
  }
  chatDrafts.delete(clawId);
  settingsDrafts.delete(clawId);
}

async function deleteClaw(): Promise<void> {
  const current = props.claw;
  if (!current || deleting.value) return;
  if (!confirmDelete.value) {
    confirmDelete.value = true;
    return;
  }
  const epoch = selectionEpoch;
  const id = current.id;
  deleting.value = true;
  settingsError.value = "";
  try {
    await api.deleteClaw(id);
    clearDraftsFor(id);
    draft.value = "";
    emit("deleted", id);
  } catch (cause) {
    if (epoch === selectionEpoch && props.claw?.id === id) settingsError.value = errText(cause);
  } finally {
    if (epoch === selectionEpoch) deleting.value = false;
  }
}

function sourceLabel(source: string): string {
  return source === "schedule" ? "定时唤醒" : source === "webhook" ? "Webhook" : source === "manual" ? "立即唤醒" : source;
}

function timeLabel(ms: number): string {
  return ms ? new Date(ms).toLocaleString("zh-CN", { hour12: false }) : "—";
}

onUnmounted(() => {
  stopPoll();
  if (metaTimer !== undefined) window.clearInterval(metaTimer);
});
</script>

<template>
  <div class="claw-workspace" :class="{ 'has-toggle': toggleVisible }">
    <slot name="sidebar-toggle" />
    <div v-if="!claw" class="claw-empty-state">
      <RequestLoading v-if="loading" label="正在读取 Claw…" />
      <template v-else>
        <p>{{ error || "还没有 Claw。点击左栏「＋ 新建 Claw」开始。" }}</p>
        <VBtn v-if="error" type="button" variant="tonal" @click="emit('retry')">重试</VBtn>
      </template>
    </div>
    <template v-else>
      <header class="claw-head">
        <div class="claw-title">
          <h1>{{ claw.name }}</h1>
          <p>
            {{ claw.description || "常驻助手" }}
            <template v-if="modelDisplay"><span aria-hidden="true"> · </span>{{ modelDisplay }}</template>
            <template v-if="agentDisplay"><span aria-hidden="true"> · </span>智能体：{{ agentDisplay }}</template>
            <template v-if="claw.schedule_enabled">
              <span aria-hidden="true"> · </span>每 {{ claw.schedule_minutes }} 分钟唤醒
            </template>
          </p>
        </div>
        <div class="claw-head-actions">
          <VBtnToggle :model-value="tab" mandatory variant="text" density="compact" class="claw-tabs"
            aria-label="Claw 页签" @update:model-value="setTab">
            <VBtn value="chat">对话</VBtn>
            <VBtn value="workspace">工作区</VBtn>
            <VBtn value="settings">设置</VBtn>
          </VBtnToggle>
          <VBtn type="button" variant="tonal" size="small" :loading="waking" :disabled="busy || sending || waking"
            @click="wakeNow">立即唤醒</VBtn>
        </div>
      </header>

      <div v-if="tab === 'chat'" class="claw-chat">
        <div ref="messagesEl" class="claw-messages" aria-live="polite">
          <p v-if="messagesError" class="claw-error" role="alert">{{ messagesError }}</p>
          <p v-else-if="!rendered.length" class="claw-placeholder">
            这是 {{ claw.name }} 的常驻会话。发消息，或用「立即唤醒」、Webhook、定时唤醒触发它。
          </p>
          <div v-for="message in rendered" :key="message.id" class="claw-message" :class="message.role">
            <span class="claw-role">{{ message.role === "user" ? "你" : claw.name }}<template v-if="message.statusLabel"> · {{ message.statusLabel }}</template></span>
            <div class="claw-bubble" v-html="message.html"></div>
          </div>
          <p v-if="turnError" class="claw-error" role="alert">{{ turnError }}</p>
          <div v-if="busy" class="claw-waiting" role="status">正在等待回复…</div>
        </div>
        <form class="claw-composer" @submit.prevent="sendMessage">
          <VTextarea v-model="draft" rows="2" auto-grow variant="outlined" density="compact" hide-details
            placeholder="给 Claw 发消息…" aria-label="消息" :disabled="sending" @keydown.meta.enter.prevent="sendMessage"
            @keydown.ctrl.enter.prevent="sendMessage" />
          <VBtn v-if="busy" type="button" variant="flat" color="error" :loading="stopping" @click="stopTurn">停止</VBtn>
          <VBtn v-else type="submit" variant="flat" color="primary" :loading="sending" :disabled="!draft.trim()">发送</VBtn>
        </form>
        <p v-if="sendError" class="claw-error" role="alert">{{ sendError }}</p>
      </div>

      <div v-else-if="tab === 'workspace'" class="claw-workspace-view">
        <p class="claw-workspace-note">
          工作区目录 <code>data/claws/{{ claw.id }}/</code>，每个 Claw 独立。
          <code>AGENTS.md</code> 与 <code>MEMORY.md</code> 会在每次发消息、立即唤醒、定时唤醒或 Webhook 时附在系统提示词后；其他文件仅保存在此目录。
        </p>
        <div class="claw-workspace-body">
          <aside class="claw-file-list">
            <div class="claw-tree-head">
              <div class="claw-tree-title">
                <strong>工作区文件</strong>
                <button type="button" class="claw-icon-btn" title="刷新工作区" aria-label="刷新工作区"
                  :disabled="filesLoading" @click="loadWorkspace"><span aria-hidden="true" v-html="ICONS.refresh"></span></button>
              </div>
              <div class="claw-tree-actions">
                <button type="button" class="claw-tool-btn" aria-label="新建文件"
                  @click="startCreate('file')">＋ 文件</button>
                <button type="button" class="claw-tool-btn" aria-label="新建文件夹"
                  @click="startCreate('dir')">＋ 文件夹</button>
              </div>
            </div>
            <VTextField v-model="searchQuery" class="claw-tree-search" density="compact" variant="outlined" hide-details
              placeholder="搜索文件…" aria-label="搜索工作区文件" />
            <form v-if="newKind" class="claw-new-entry" @submit.prevent="submitCreate">
              <VTextField v-model="newEntryPath" density="compact" variant="outlined" hide-details autofocus
                :placeholder="newKindPlaceholder" :aria-label="newKind === 'dir' ? '新文件夹路径' : '新文件路径'" />
              <div class="claw-new-entry-actions">
                <VBtn type="submit" size="small" variant="flat" color="primary" :loading="creatingEntry"
                  :disabled="!newEntryPath.trim()">创建</VBtn>
                <VBtn type="button" size="small" variant="text" @click="cancelCreate">取消</VBtn>
              </div>
              <p class="claw-new-hint">支持多级路径，例如 notes/todo.md，父目录会自动创建。</p>
            </form>
            <div class="claw-tree" role="tree" aria-label="工作区文件树">
              <p v-if="filesLoading && !entries.length" class="claw-placeholder">正在读取工作区…</p>
              <p v-else-if="!visibleRows.length" class="claw-placeholder">
                {{ searchQuery.trim() ? "没有匹配的文件或文件夹。" : "工作区是空的。" }}
              </p>
              <template v-for="row in visibleRows" :key="row.entry.path">
                <div v-if="editingPath === row.entry.path" class="claw-tree-row editing"
                  :style="{ paddingLeft: `${0.4 + row.depth * 0.95}em` }">
                  <VTextField v-model="editingName" density="compact" variant="outlined" hide-details
                    :aria-label="`重命名 ${row.entry.path}`" @keydown.enter.prevent="submitRename"
                    @keydown.esc.prevent="cancelRename" />
                  <VBtn type="button" size="small" variant="flat" color="primary" :loading="renamingEntry"
                    @click="submitRename">保存</VBtn>
                  <VBtn type="button" size="small" variant="text" @click="cancelRename">取消</VBtn>
                </div>
                <div v-else-if="confirmDeletePath === row.entry.path" class="claw-tree-row deleting"
                  :style="{ paddingLeft: `${0.4 + row.depth * 0.95}em` }">
                  <span class="claw-delete-prompt">{{ deletePrompt(row.entry) }}</span>
                  <VBtn type="button" size="small" variant="flat" color="error"
                    :loading="deletingPath === row.entry.path" @click="deleteEntry(row.entry)">确认删除</VBtn>
                  <VBtn type="button" size="small" variant="text" @click="cancelDelete">取消</VBtn>
                </div>
                <div v-else class="claw-tree-row"
                  :class="{ selected: currentFile === row.entry.path || selectedDir === row.entry.path }"
                  :style="{ paddingLeft: `${0.35 + row.depth * 0.95}em` }">
                  <button type="button" class="claw-tree-main" :aria-label="row.entry.path" :title="row.entry.path"
                    @click="row.entry.kind === 'dir' ? toggleDir(row.entry) : openFile(row.entry.path)">
                    <span class="claw-tree-tw" aria-hidden="true">{{ row.entry.kind === "dir" ? (expandedDirs.has(row.entry.path) ? "▾" : "▸") : "" }}</span>
                    <span class="claw-entry-icon" :class="{ dir: row.entry.kind === 'dir' }" aria-hidden="true"
                      v-html="row.entry.kind === 'dir' ? ICONS.folder : ICONS.file"></span>
                    <span class="claw-entry-label">{{ row.label }}</span>
                    <span v-if="row.entry.kind === 'file' && fileHasDraft(row.entry.path)" class="claw-entry-dirty"
                      title="有未保存修改" aria-label="有未保存修改">●</span>
                    <small v-if="row.entry.kind === 'file'" class="claw-entry-size">{{ sizeLabel(row.entry.size) }}</small>
                  </button>
                  <div class="claw-entry-ops">
                    <button type="button" class="claw-icon-btn" :title="`重命名 ${row.entry.path}`"
                      :aria-label="`重命名 ${row.entry.path}`" @click.stop="startRename(row.entry)"
                      v-html="ICONS.pencil"></button>
                    <button type="button" class="claw-icon-btn danger" :title="`删除 ${row.entry.path}`"
                      :aria-label="`删除 ${row.entry.path}`" @click.stop="startDelete(row.entry)"
                      v-html="ICONS.trash"></button>
                  </div>
                </div>
              </template>
            </div>
            <p v-if="filesError" class="claw-error" role="alert">{{ filesError }}</p>
          </aside>
          <section class="claw-file-pane">
            <template v-if="currentFile">
              <header class="claw-file-pane-head">
                <span class="claw-entry-icon" aria-hidden="true" v-html="ICONS.file"></span>
                <strong class="claw-editor-path">{{ currentFile }}</strong>
                <span class="claw-save-state" :class="{ dirty: fileDirty }">
                  {{ fileLoading ? "读取中…" : fileDirty ? "未保存" : "已保存" }}
                </span>
                <span class="claw-editor-meta">{{ lineCount }} 行 · {{ charCount }} 字符</span>
                <VBtn type="button" size="small" variant="flat" color="primary" :loading="fileSaving"
                  :disabled="fileLoading || !fileDirty" title="保存（Ctrl+S / ⌘S）" @click="saveFile">保存</VBtn>
              </header>
              <VTextarea v-model="fileContent" class="claw-file-editor" rows="14" auto-grow variant="outlined"
                hide-details aria-label="文件内容" :disabled="fileLoading"
                @keydown.ctrl.s.prevent="saveFile" @keydown.meta.s.prevent="saveFile" />
            </template>
            <div v-else class="claw-editor-empty">
              <span class="claw-empty-icon" aria-hidden="true" v-html="entries.length ? ICONS.file : ICONS.folder"></span>
              <p class="claw-placeholder">
                {{ entries.length ? "从左侧选择文件开始编辑，或新建文件。" : "工作区还是空的，新建一个文件或文件夹。" }}
              </p>
            </div>
          </section>
        </div>
      </div>

      <div v-else class="claw-settings">
        <form class="claw-settings-form" @submit.prevent="saveSettings">
          <VTextField v-model="settings.name" label="名称" density="compact" variant="outlined" hide-details />
          <VTextarea v-model="settings.description" label="描述" rows="2" auto-grow density="compact" variant="outlined" hide-details />
          <label class="claw-field" for="claw-schedule-enabled">
            <span>定时唤醒</span>
            <VSwitch id="claw-schedule-enabled" :model-value="settings.schedule_enabled" color="primary" density="compact"
              hide-details aria-label="定时唤醒" @update:model-value="setScheduleEnabled" />
          </label>
          <VTextField v-model.number="settings.schedule_minutes" type="number" min="1" max="10080"
            label="唤醒间隔（分钟，1–10080）" density="compact" variant="outlined" hide-details
            :disabled="!settings.schedule_enabled" />
          <VTextarea v-model="settings.wake_prompt" label="唤醒指令" rows="3" auto-grow density="compact"
            variant="outlined" hide-details />
          <VBtn type="submit" variant="flat" color="primary" :loading="settingsSaving">保存设置</VBtn>
          <p v-if="settingsError" class="claw-error" role="alert">{{ settingsError }}</p>
        </form>
        <section class="claw-channel">
          <h2>外部消息入口</h2>
          <p>向 <code>{{ webhookUrl }}</code> 发送 POST JSON <code>{"message":"…"}</code>；请求头带 <code>X-Claw-Token: {{ claw.webhook_token }}</code>。消息会进入同一个会话，回复通过这里读取。</p>
          <p class="claw-meta">上次唤醒：{{ timeLabel(claw.last_wake_at) }}<template v-if="claw.schedule_enabled"> · 下次：{{ timeLabel(claw.next_wake_at) }}</template></p>
        </section>
        <section class="claw-runs">
          <header class="claw-file-head">
            <h2>唤醒记录</h2>
            <VBtn type="button" size="small" variant="text" @click="loadRuns">刷新</VBtn>
          </header>
          <p v-if="runsError" class="claw-error" role="alert">{{ runsError }}</p>
          <p v-else-if="!runs.length" class="claw-placeholder">还没有定时或外部渠道的唤醒记录。</p>
          <ul v-else>
            <li v-for="run in runs" :key="run.id">
              <span class="claw-run-source">{{ sourceLabel(run.source) }}</span>
              <span>{{ timeLabel(run.created_at) }}</span>
              <span :class="{ 'claw-run-error': run.status === 'error' }">{{ run.status === 'error' ? `失败：${run.error}` : '已受理' }}</span>
              <p>{{ run.prompt }}</p>
            </li>
          </ul>
        </section>
        <section class="claw-danger">
          <VBtn type="button" variant="text" color="error" :loading="deleting" @click="deleteClaw">
            {{ confirmDelete ? "确认删除 Claw 及其工作区" : "删除 Claw" }}
          </VBtn>
          <span v-if="confirmDelete">再次点击确认；隐藏会话与工作区文件会一并删除。</span>
        </section>
      </div>
    </template>
  </div>
</template>

<style scoped>
.claw-workspace { position: relative; display: flex; flex-direction: column; flex: 1 1 auto; min-width: 0; min-height: 0; height: 100%; overflow: hidden; color: var(--md-on-surface); }
.claw-empty-state { display: flex; flex-direction: column; align-items: center; justify-content: center; gap: var(--chat-space); flex: 1; padding: 2em; color: var(--md-on-surface-variant); text-align: center; }
.claw-head { display: flex; flex-wrap: wrap; align-items: center; gap: var(--chat-space); flex: none; padding: calc(2 * var(--chat-space)) calc(2 * var(--chat-space)) var(--chat-space); }
.claw-workspace.has-toggle .claw-head { padding-left: calc(2 * var(--chat-space) + var(--chat-nav-size) + var(--chat-space)); }
.claw-title { min-width: 0; flex: 1 1 16em; }
.claw-title h1 { margin: 0; font-size: var(--md-type-title-large); font-weight: 500; overflow-wrap: anywhere; }
.claw-title p { margin: 0.25em 0 0; color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); overflow-wrap: anywhere; }
.claw-head-actions { display: flex; flex-wrap: wrap; align-items: center; gap: var(--chat-space); }
.claw-tabs { flex: none; }
.claw-chat { display: flex; flex-direction: column; flex: 1 1 auto; min-height: 0; width: min(100%, var(--read-col, 840px)); margin: 0 auto; padding: 0 var(--chat-inset, 1em); }
.claw-messages { flex: 1 1 auto; min-height: 0; overflow-y: auto; overscroll-behavior: contain; padding: 0 0 var(--chat-space); }
.claw-message { margin-bottom: 1em; }
.claw-message.user { margin-left: auto; max-width: 80%; text-align: end; }
.claw-role { display: block; margin-bottom: 0.25em; color: var(--md-on-surface-variant); font-size: var(--md-type-label-small); }
.claw-bubble { display: inline-block; max-width: 100%; text-align: start; overflow-wrap: anywhere; line-height: 1.7; }
.claw-message.user .claw-bubble { padding: 0.5em 0.8em; border-radius: var(--md-shape-md); background: var(--md-secondary-container); color: var(--md-on-secondary-container); }
.claw-bubble :deep(pre) { overflow-x: auto; padding: 0.6em; border-radius: var(--md-shape-sm); background: var(--md-surface-container-low); }
.claw-bubble :deep(code) { font-family: var(--app-font-mono, monospace); }
.claw-placeholder { color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); }
.claw-error { color: var(--md-error); white-space: pre-wrap; }
.claw-waiting { color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); }
.claw-composer { display: flex; align-items: flex-end; gap: var(--chat-space); flex: none; padding: var(--chat-space) 0; }
.claw-composer > :first-child { flex: 1 1 auto; min-width: 0; }
.claw-workspace-view { display: flex; flex-direction: column; flex: 1 1 auto; min-height: 0; width: min(100%, 1080px); margin: 0 auto; padding: 0 var(--chat-inset, 1em) var(--chat-space); }
.claw-workspace-note { flex: none; margin: 0 0 var(--chat-space); color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); line-height: 1.6; overflow-wrap: anywhere; }
.claw-workspace-note code { font-family: var(--app-font-mono, monospace); user-select: all; }
.claw-workspace-body { display: flex; gap: var(--chat-space); flex: 1 1 auto; min-height: 0; }
.claw-file-list { display: flex; flex-direction: column; gap: 0.45em; flex: 0 0 17em; min-width: 0; min-height: 0; overflow: hidden; border-right: 1px solid var(--md-outline-variant); padding-right: var(--chat-space); }
.claw-tree-head { display: flex; flex-direction: column; align-items: stretch; gap: 0.3em; flex: none; }
.claw-tree-title { display: flex; align-items: center; justify-content: space-between; gap: 0.4em; }
.claw-tree-title strong { font-size: var(--md-type-title-small); font-weight: 500; }
.claw-tree-actions { display: flex; align-items: center; gap: 0.35em; }
.claw-tool-btn { flex: 1 1 0; min-width: 0; min-height: 2.1em; padding: 0 0.5em; border: none; border-radius: var(--md-shape-full); background: var(--md-surface-container-high); color: var(--md-primary); font: inherit; font-size: var(--md-type-label-medium); cursor: pointer; }
.claw-tool-btn:hover { background: var(--md-surface-container-highest); }
.claw-tree-search { flex: none; }
.claw-tree-search :deep(.v-field) { font-size: var(--md-type-body-small); }
.claw-new-entry { display: flex; flex-direction: column; gap: 0.35em; flex: none; padding: 0.45em; border-radius: var(--md-shape-sm); background: var(--md-surface-container-low); }
.claw-new-entry-actions { display: flex; gap: 0.3em; justify-content: flex-end; }
.claw-new-hint { margin: 0; color: var(--md-on-surface-variant); font-size: var(--md-type-label-small); }
.claw-tree { display: flex; flex-direction: column; gap: 0.1em; flex: 1 1 auto; min-height: 0; overflow-y: auto; overscroll-behavior: contain; padding-right: 0.15em; }
.claw-tree-row { display: flex; align-items: center; gap: 0.15em; min-width: 0; min-height: 2.1em; border-radius: var(--md-shape-sm); }
.claw-tree-row:hover { background: var(--hover); }
.claw-tree-row.selected { background: var(--md-secondary-container); color: var(--md-on-secondary-container); }
.claw-tree-row.editing, .claw-tree-row.deleting { flex-wrap: wrap; gap: 0.35em; padding-block: 0.35em; background: var(--md-surface-container-low); }
.claw-tree-row.editing > :first-child { flex: 1 1 8em; min-width: 0; }
.claw-delete-prompt { flex: 1 1 100%; font-size: var(--md-type-body-small); line-height: 1.5; overflow-wrap: anywhere; }
.claw-tree-main { display: flex; align-items: center; gap: 0.35em; flex: 1 1 auto; min-width: 0; min-height: 2.1em; padding: 0.25em 0.15em; border: none; background: none; color: inherit; text-align: start; cursor: pointer; font: inherit; }
.claw-tree-tw { flex: none; width: 0.8em; color: var(--md-on-surface-variant); font-size: 0.8em; text-align: center; }
.claw-entry-icon { display: inline-flex; align-items: center; justify-content: center; flex: none; width: 1.35em; height: 1.35em; color: var(--md-on-surface-variant); }
.claw-entry-icon.dir { color: var(--md-primary); }
.claw-entry-icon :deep(svg) { width: 1.05em; height: 1.05em; display: block; }
.claw-entry-label { flex: 1 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: var(--md-type-body-medium); }
.claw-entry-size { flex: none; color: var(--md-on-surface-variant); font-size: var(--md-type-label-small); }
.claw-entry-dirty { flex: none; color: var(--md-error); font-size: 0.55em; line-height: 1; }
.claw-entry-ops { display: flex; align-items: center; gap: 0.05em; flex: none; opacity: 0; transition: opacity var(--md-dur-150); }
.claw-tree-row:hover .claw-entry-ops, .claw-tree-row:focus-within .claw-entry-ops, .claw-tree-row.selected .claw-entry-ops { opacity: 1; }
.claw-icon-btn { display: inline-flex; align-items: center; justify-content: center; flex: none; width: 1.9em; height: 1.9em; padding: 0; border: none; border-radius: var(--md-shape-full); background: none; color: var(--md-on-surface-variant); cursor: pointer; }
.claw-icon-btn:hover:not(:disabled) { background: var(--hover); color: var(--md-on-surface); }
.claw-icon-btn.danger:hover:not(:disabled) { color: var(--md-error); }
.claw-icon-btn:disabled { opacity: 0.45; cursor: default; }
.claw-icon-btn :deep(svg) { width: 1em; height: 1em; display: block; }
.claw-file-head { display: flex; align-items: center; justify-content: space-between; gap: 0.5em; }
.claw-file-pane { display: flex; flex-direction: column; gap: var(--chat-space); flex: 1 1 auto; min-width: 0; min-height: 0; }
.claw-file-pane-head { display: flex; flex-wrap: wrap; align-items: center; gap: 0.55em; }
.claw-editor-path { flex: 1 1 10em; min-width: 0; overflow-wrap: anywhere; font-size: var(--md-type-title-small); font-weight: 500; }
.claw-save-state { flex: none; color: var(--md-on-surface-variant); font-size: var(--md-type-label-small); }
.claw-save-state.dirty { color: var(--md-error); }
.claw-editor-meta { flex: none; color: var(--md-on-surface-variant); font-size: var(--md-type-label-small); font-variant-numeric: tabular-nums; }
.claw-file-editor { flex: 1 1 auto; min-height: 0; overflow-y: auto; }
.claw-editor-empty { display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 0.7em; flex: 1; min-height: 0; text-align: center; color: var(--md-on-surface-variant); }
.claw-empty-icon { display: inline-flex; width: 3.2em; height: 3.2em; align-items: center; justify-content: center; border-radius: var(--md-shape-full); background: var(--md-surface-container-low); color: var(--md-on-surface-variant); }
.claw-empty-icon :deep(svg) { width: 1.7em; height: 1.7em; display: block; }
.claw-settings { display: flex; flex-direction: column; gap: 1.2em; flex: 1 1 auto; min-height: 0; overflow-y: auto; overscroll-behavior: contain; width: min(100%, var(--read-col, 840px)); margin: 0 auto; padding: var(--chat-space) var(--chat-inset, 1em) 2em; }
.claw-settings-form { display: flex; flex-direction: column; gap: 0.7em; }
.claw-field { display: flex; align-items: center; justify-content: space-between; gap: 1em; cursor: pointer; }
.claw-channel, .claw-runs { border-top: 1px solid var(--md-outline-variant); padding-top: 0.9em; }
.claw-channel h2, .claw-runs h2 { margin: 0; font-size: var(--md-type-title-small); font-weight: 500; }
.claw-channel p { margin: 0.5em 0; font-size: var(--md-type-body-small); line-height: 1.65; overflow-wrap: anywhere; }
.claw-channel code { font-family: var(--app-font-mono, monospace); user-select: all; }
.claw-meta { color: var(--md-on-surface-variant); }
.claw-runs ul { list-style: none; margin: 0.5em 0 0; padding: 0; display: flex; flex-direction: column; gap: 0.55em; }
.claw-runs li { display: flex; flex-wrap: wrap; gap: 0.45em 0.8em; padding-bottom: 0.5em; border-bottom: 1px solid var(--md-outline-variant); font-size: var(--md-type-body-small); }
.claw-runs li p { flex-basis: 100%; margin: 0; color: var(--md-on-surface-variant); overflow-wrap: anywhere; }
.claw-run-source { font-weight: 500; }
.claw-run-error { color: var(--md-error); }
.claw-danger { display: flex; flex-wrap: wrap; align-items: center; gap: 0.5em; color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); }
@media (max-width: 700px), (pointer: coarse) {
  .claw-head { padding-inline: var(--chat-inset, 1em); }
  .claw-workspace-view { padding-inline: var(--chat-inset, 1em); }
  .claw-workspace-body { flex-direction: column; }
  .claw-file-list { flex: 0 0 auto; max-height: 16em; border-right: none; border-bottom: 1px solid var(--md-outline-variant); padding: 0 0 var(--chat-space); }
  .claw-entry-ops { opacity: 1; }
  .claw-tool-btn { min-height: var(--md-touch-target, 2.6em); }
}
</style>
