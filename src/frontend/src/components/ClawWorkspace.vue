<script setup lang="ts">
import { computed, nextTick, onUnmounted, reactive, ref, shallowRef, watch, useTemplateRef } from "vue";
import { VBtn, VBtnToggle, VSwitch, VTextarea, VTextField } from "vuetify/components";
import type { Claw, ClawRun, ClawWorkspaceFile, Message } from "../api/types.ts";
import { errText } from "../types/app.ts";
import { renderMarkdown, splitState } from "../utils/markdown.ts";
import { sharedApi } from "../utils/prefs.ts";
import RequestLoading from "./RequestLoading.vue";

const props = defineProps<{ claw: Claw | null; active: boolean; loading?: boolean; error?: string }>();
const emit = defineEmits<{ retry: []; updated: [claw: Claw]; deleted: [id: string] }>();
const api = sharedApi();
type Tab = "chat" | "workspace" | "settings";
const tab = ref<Tab>("chat");

const messages = shallowRef<Message[]>([]);
const messagesError = ref("");
const turnPhase = ref("idle");
const draft = ref("");
const sending = ref(false);
const waking = ref(false);
const sendError = ref("");
const messagesEl = useTemplateRef<HTMLDivElement>("messagesEl");
let pollTimer: number | undefined;
let pollBusy = false;
const busy = computed(() => turnPhase.value === "pending" || turnPhase.value === "streaming");
const rendered = computed(() => messages.value.map((message) => ({
  ...message,
  html: renderMarkdown(splitState(message.content).cleaned),
})));

async function scrollMessages(): Promise<void> {
  await nextTick();
  const element = messagesEl.value;
  if (element) element.scrollTop = element.scrollHeight;
}

async function refreshMessages(silent = false): Promise<void> {
  const current = props.claw;
  if (!current || pollBusy) return;
  pollBusy = true;
  try {
    const [list, status] = await Promise.all([
      api.clawMessages(current.id),
      api.status(current.session_id).catch(() => null),
    ]);
    if (props.claw?.id !== current.id) return;
    const changed = list.length !== messages.value.length || list.at(-1)?.id !== messages.value.at(-1)?.id;
    messages.value = list;
    if (status) turnPhase.value = status.phase;
    messagesError.value = "";
    if (changed) void scrollMessages();
  } catch (cause) {
    if (!silent) messagesError.value = errText(cause);
  } finally {
    pollBusy = false;
  }
}

function stopPoll(): void {
  if (pollTimer !== undefined) {
    window.clearInterval(pollTimer);
    pollTimer = undefined;
  }
}

function startPoll(): void {
  stopPoll();
  if (!props.active || !props.claw || tab.value !== "chat") return;
  void refreshMessages();
  pollTimer = window.setInterval(() => { void refreshMessages(true); }, 1200);
}

async function sendMessage(): Promise<void> {
  const current = props.claw;
  const content = draft.value.trim();
  if (!current || !content || sending.value) return;
  sending.value = true;
  sendError.value = "";
  const previous = content;
  draft.value = "";
  try {
    const accepted = await api.sendClawMessage(current.id, content);
    turnPhase.value = accepted.turn.phase || "pending";
    await refreshMessages(true);
    void scrollMessages();
  } catch (cause) {
    sendError.value = errText(cause);
    if (!draft.value) draft.value = previous;
  } finally {
    sending.value = false;
  }
}

async function wakeNow(): Promise<void> {
  const current = props.claw;
  if (!current || waking.value) return;
  waking.value = true;
  sendError.value = "";
  try {
    const accepted = await api.wakeClaw(current.id);
    turnPhase.value = accepted.turn.phase || "pending";
    tab.value = "chat";
    startPoll();
  } catch (cause) {
    sendError.value = errText(cause);
  } finally {
    waking.value = false;
  }
}

function setTab(value: unknown): void {
  if (value === "chat" || value === "workspace" || value === "settings") tab.value = value;
}

// ── 工作区文件 ──────────────────────────────────────────────────────────
const files = shallowRef<ClawWorkspaceFile[]>([]);
const filesLoading = ref(false);
const filesError = ref("");
const currentFile = ref("");
const fileContent = ref("");
const savedContent = ref("");
const fileSaving = ref(false);
const newFileName = ref("");
const fileDirty = computed(() => fileContent.value !== savedContent.value);
let fileRequest = 0;

async function loadWorkspace(): Promise<void> {
  const current = props.claw;
  if (!current) return;
  filesLoading.value = true;
  filesError.value = "";
  try {
    const list = await api.clawWorkspace(current.id);
    if (props.claw?.id !== current.id) return;
    files.value = list;
    if (currentFile.value && !list.some((file) => file.name === currentFile.value)) {
      currentFile.value = "";
      fileContent.value = "";
      savedContent.value = "";
    }
  } catch (cause) {
    filesError.value = errText(cause);
  } finally {
    filesLoading.value = false;
  }
}

async function openFile(name: string): Promise<void> {
  const current = props.claw;
  if (!current) return;
  const request = ++fileRequest;
  currentFile.value = name;
  filesError.value = "";
  try {
    const file = await api.readClawFile(current.id, name);
    if (request !== fileRequest || props.claw?.id !== current.id) return;
    fileContent.value = file.content;
    savedContent.value = file.content;
  } catch (cause) {
    if (request === fileRequest) filesError.value = errText(cause);
  }
}

async function saveFile(): Promise<void> {
  const current = props.claw;
  if (!current || !currentFile.value || fileSaving.value) return;
  fileSaving.value = true;
  filesError.value = "";
  try {
    await api.writeClawFile(current.id, currentFile.value, fileContent.value);
    savedContent.value = fileContent.value;
    await loadWorkspace();
  } catch (cause) {
    filesError.value = errText(cause);
  } finally {
    fileSaving.value = false;
  }
}

async function createFile(): Promise<void> {
  const current = props.claw;
  const name = newFileName.value.trim();
  if (!current || !name) return;
  filesError.value = "";
  try {
    await api.writeClawFile(current.id, name, "");
    newFileName.value = "";
    await loadWorkspace();
    await openFile(name);
  } catch (cause) {
    filesError.value = errText(cause);
  }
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

function setScheduleEnabled(value: unknown): void {
  settings.schedule_enabled = value === true;
}

watch(() => props.claw, (current) => {
  if (!current) return;
  settings.name = current.name;
  settings.description = current.description;
  settings.schedule_enabled = current.schedule_enabled;
  settings.schedule_minutes = current.schedule_minutes;
  settings.wake_prompt = current.wake_prompt;
  confirmDelete.value = false;
}, { immediate: true });

watch(() => props.claw?.id, (id) => {
  messages.value = [];
  messagesError.value = "";
  sendError.value = "";
  files.value = [];
  filesError.value = "";
  currentFile.value = "";
  fileContent.value = "";
  savedContent.value = "";
  newFileName.value = "";
  runs.value = [];
  runsError.value = "";
  turnPhase.value = "idle";
  if (id && props.active && tab.value === "chat") startPoll();
  else if (id) void refreshMessages();
  if (id && tab.value === "workspace") void loadWorkspace();
  if (id && tab.value === "settings") void loadRuns();
}, { immediate: true });

watch(() => props.active, (active) => {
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
  runsError.value = "";
  try {
    const list = await api.clawRuns(current.id);
    if (props.claw?.id === current.id) runs.value = list;
  } catch (cause) {
    runsError.value = errText(cause);
  }
}

async function saveSettings(): Promise<void> {
  const current = props.claw;
  if (!current || settingsSaving.value) return;
  settingsSaving.value = true;
  settingsError.value = "";
  try {
    const updated = await api.updateClaw(current.id, {
      name: settings.name,
      description: settings.description,
      schedule_enabled: settings.schedule_enabled,
      schedule_minutes: Math.trunc(Number(settings.schedule_minutes)) || 60,
      wake_prompt: settings.wake_prompt,
    });
    emit("updated", updated);
  } catch (cause) {
    settingsError.value = errText(cause);
  } finally {
    settingsSaving.value = false;
  }
}

async function deleteClaw(): Promise<void> {
  const current = props.claw;
  if (!current || deleting.value) return;
  if (!confirmDelete.value) {
    confirmDelete.value = true;
    return;
  }
  deleting.value = true;
  settingsError.value = "";
  try {
    await api.deleteClaw(current.id);
    emit("deleted", current.id);
  } catch (cause) {
    settingsError.value = errText(cause);
  } finally {
    deleting.value = false;
  }
}

function sourceLabel(source: string): string {
  return source === "schedule" ? "定时唤醒" : source === "webhook" ? "Webhook" : source === "manual" ? "立即唤醒" : source;
}

function timeLabel(ms: number): string {
  return ms ? new Date(ms).toLocaleString("zh-CN", { hour12: false }) : "—";
}

onUnmounted(stopPoll);
</script>

<template>
  <div class="claw-workspace">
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
            <span aria-hidden="true"> · </span>{{ claw.provider }}/{{ claw.model }}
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
          <VBtn type="button" variant="tonal" size="small" :loading="waking" @click="wakeNow">立即唤醒</VBtn>
        </div>
      </header>

      <div v-if="tab === 'chat'" class="claw-chat">
        <div ref="messagesEl" class="claw-messages" aria-live="polite">
          <p v-if="messagesError" class="claw-error" role="alert">{{ messagesError }}</p>
          <p v-else-if="!messages.length" class="claw-placeholder">
            这是 {{ claw.name }} 的常驻会话。发消息，或用「立即唤醒」、Webhook、定时唤醒触发它。
          </p>
          <div v-for="message in rendered" :key="message.id" class="claw-message" :class="message.role">
            <span class="claw-role">{{ message.role === "user" ? "你" : claw.name }}</span>
            <div class="claw-bubble" v-html="message.html"></div>
          </div>
          <div v-if="busy" class="claw-waiting" role="status">正在等待回复…</div>
        </div>
        <form class="claw-composer" @submit.prevent="sendMessage">
          <VTextarea v-model="draft" rows="2" auto-grow variant="outlined" density="compact" hide-details
            placeholder="给 Claw 发消息…" aria-label="消息" :disabled="sending" @keydown.meta.enter.prevent="sendMessage"
            @keydown.ctrl.enter.prevent="sendMessage" />
          <VBtn type="submit" variant="flat" color="primary" :loading="sending" :disabled="!draft.trim()">发送</VBtn>
        </form>
        <p v-if="sendError" class="claw-error" role="alert">{{ sendError }}</p>
      </div>

      <div v-else-if="tab === 'workspace'" class="claw-workspace-body">
        <aside class="claw-file-list">
          <div class="claw-file-head">
            <strong>工作区文件</strong>
            <VBtn type="button" size="small" variant="text" :loading="filesLoading" @click="loadWorkspace">刷新</VBtn>
          </div>
          <form class="claw-new-file" @submit.prevent="createFile">
            <VTextField v-model="newFileName" density="compact" variant="outlined" hide-details placeholder="notes.md"
              aria-label="新文件名" />
            <VBtn type="submit" size="small" variant="tonal" :disabled="!newFileName.trim()">新建</VBtn>
          </form>
          <button v-for="file in files" :key="file.name" type="button" class="claw-file-item"
            :class="{ active: currentFile === file.name }" @click="openFile(file.name)">
            <span>{{ file.name }}</span>
            <small>{{ file.size }} B</small>
          </button>
          <p v-if="filesError" class="claw-error" role="alert">{{ filesError }}</p>
        </aside>
        <section class="claw-file-pane">
          <template v-if="currentFile">
            <header class="claw-file-pane-head">
              <strong>{{ currentFile }}</strong>
              <span v-if="fileDirty">未保存</span>
              <VBtn type="button" size="small" variant="flat" color="primary" :loading="fileSaving" @click="saveFile">保存</VBtn>
            </header>
            <VTextarea v-model="fileContent" class="claw-file-editor" rows="14" auto-grow variant="outlined"
              hide-details aria-label="文件内容" />
          </template>
          <p v-else class="claw-placeholder">选择左侧文件，或新建一个工作区文件。</p>
        </section>
      </div>

      <div v-else class="claw-settings">
        <form class="claw-settings-form" @submit.prevent="saveSettings">
          <VTextField v-model="settings.name" label="名称" density="compact" variant="outlined" hide-details />
          <VTextarea v-model="settings.description" label="描述" rows="2" auto-grow density="compact" variant="outlined" hide-details />
          <div class="claw-field">
            <span>定时唤醒</span>
            <VSwitch :model-value="settings.schedule_enabled" color="primary" density="compact" hide-details
              aria-label="定时唤醒" @update:model-value="setScheduleEnabled" />
          </div>
          <VTextField v-model.number="settings.schedule_minutes" type="number" min="1" max="10080"
            label="唤醒间隔（分钟）" density="compact" variant="outlined" hide-details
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
.claw-workspace-body { display: flex; gap: var(--chat-space); flex: 1 1 auto; min-height: 0; padding: 0 var(--chat-inset, 1em) var(--chat-space); }
.claw-file-list { display: flex; flex-direction: column; gap: 0.35em; flex: 0 0 min(14em, 35%); min-width: 0; overflow-y: auto; overscroll-behavior: contain; border-right: 1px solid var(--md-outline-variant); padding-right: var(--chat-space); }
.claw-file-head { display: flex; align-items: center; justify-content: space-between; gap: 0.5em; }
.claw-new-file { display: flex; gap: 0.35em; align-items: center; }
.claw-file-item { display: flex; justify-content: space-between; gap: 0.5em; width: 100%; padding: 0.45em 0.55em; border: none; border-radius: var(--md-shape-sm); background: transparent; color: inherit; text-align: start; cursor: pointer; }
.claw-file-item:hover, .claw-file-item.active { background: var(--hover); }
.claw-file-item small { color: var(--md-on-surface-variant); }
.claw-file-pane { display: flex; flex-direction: column; gap: var(--chat-space); flex: 1 1 auto; min-width: 0; min-height: 0; }
.claw-file-pane-head { display: flex; align-items: center; gap: 0.75em; }
.claw-file-pane-head strong { flex: 1; overflow-wrap: anywhere; }
.claw-file-editor { flex: 1 1 auto; min-height: 0; }
.claw-settings { display: flex; flex-direction: column; gap: 1.2em; flex: 1 1 auto; min-height: 0; overflow-y: auto; overscroll-behavior: contain; width: min(100%, var(--read-col, 840px)); margin: 0 auto; padding: 0 var(--chat-inset, 1em) 2em; }
.claw-settings-form { display: flex; flex-direction: column; gap: 0.7em; }
.claw-field { display: flex; align-items: center; justify-content: space-between; gap: 1em; }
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
  .claw-workspace-body { flex-direction: column; }
  .claw-file-list { flex: 0 0 auto; max-height: 12em; border-right: none; border-bottom: 1px solid var(--md-outline-variant); padding: 0 0 var(--chat-space); }
}
</style>
