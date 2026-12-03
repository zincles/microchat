<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { VBtn, VList, VListItem, VMenu, VTextField } from "vuetify/components";
import type { RunnerConversationTarget, RunnerConversationView, StreamEffect } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import { useRunnerConversation } from "../composables/useRunnerConversation.ts";
import { wantsSend } from "../utils/prefs.ts";
import Composer from "./Composer.vue";
import ModalShell from "./ModalShell.vue";
import RunnerTranscript from "./RunnerTranscript.vue";
import ToolbarMenu from "./ToolbarMenu.vue";

const { target, initial, active, streamEffect } = defineProps<{
  target: RunnerConversationTarget | null;
  initial?: RunnerConversationView;
  active: boolean;
  streamEffect?: StreamEffect;
}>();
defineSlots<{ "sidebar-toggle"?: () => unknown }>();
// 按目标 ID 挂载；请求在 App 内独立于会话视图继续，切换不会重复提交。
const { view, history, deviceJob, sessionJob, approval, approvalError,
  loading, answering, error, canOperate, address, submit, load, answer, send } = useRunnerConversation(target, initial);
const draft = shallowRef("");
const renaming = shallowRef(false);
const titleDraft = shallowRef("");
const title = computed(() => view.value?.title?.trim() || target?.title || "项目会话");
const model = computed(() => view.value?.model ?? null);
const thinking = computed(() => view.value?.thinking ?? null);
const models = computed(() => view.value?.models ?? []);
const thinkingLevels = computed(() =>
  models.value.find(({ id }) => id === model.value)?.thinking_levels ?? view.value?.thinking_levels ?? []);
const canWrite = computed(() => canOperate.value && !view.value?.read_only);
const modelLabel = computed(() => models.value.find(({ id }) => id === model.value)?.name ?? (model.value || "本机模型"));
const thinkingLabel = computed(() => thinkingLevels.value.find(({ id }) => id === thinking.value)?.label ?? "默认");
const pendingReply = computed(() => {
  const job = sessionJob.value;
  const request = job?.request;
  if (!job || !request || request.action !== undefined || !request.prompt) return undefined;
  return { prompt: request.prompt, text: job.stream?.text ?? "", accepted: !!job.id, live: !!job.promise };
});
const loadingHistory = computed(() => !!loading.value && !view.value && !pendingReply.value);
const canReload = computed(() => !loading.value && !deviceJob.value?.promise && (!deviceJob.value || !!sessionJob.value));
const reloadLabel = computed(() => sessionJob.value ? "继续等待结果" : view.value ? "刷新历史" : "读取会话");
const locationLabel = computed(() => target ? `${target.workspaceName} · ${target.agentName} · ${target.runnerName}` : "");
const status = computed(() => {
  if (loading.value?.action === "history") return "正在读取更早的消息…";
  if (loading.value?.action === "rename") return "正在保存会话名称…";
  if (loading.value && loading.value.action === undefined) {
    if (!loading.value.prompt && (loading.value.model || loading.value.thinking)) return "正在更新本机会话设置…";
    if (loading.value.prompt) return "";
    return "正在读取会话…";
  }
  if (deviceJob.value?.promise) return "该设备正在处理另一项请求…";
  if (deviceJob.value && !sessionJob.value) return "设备还有一项请求需要继续等待，请返回原操作。";
  if (view.value?.read_only) return "会话正在工作机上打开，当前只能查看历史。关闭本机会话后可刷新解锁。";
  return "";
});
watch(() => approval.value?.id, () => { approvalError.value = ""; });
watch(() => active, (visible) => {
  if (!visible) renaming.value = false;
});

async function sendDraft(text: string): Promise<void> {
  await send(text, () => { if (draft.value.trim() === text) draft.value = ""; });
}

function onComposerKey(event: KeyboardEvent, text: string): void {
  if (event.key !== "Enter" || event.isComposing || event.keyCode === 229 || event.defaultPrevented || !wantsSend(event)) return;
  event.preventDefault();
  if (canWrite.value && text.trim()) void sendDraft(text.trim());
}

function loadOlder(): void {
  const before = history.value.before;
  if (address && before && canOperate.value) void submit({ ...address, action: "history", before });
}

function changeModel(value: string | null): void {
  if (address && value && value !== model.value && canWrite.value && models.value.some(({ id }) => id === value)) {
    void submit({ ...address, model: value });
  }
}

function changeThinking(value: string | null): void {
  if (address && value && value !== thinking.value && canWrite.value && thinkingLevels.value.some(({ id }) => id === value)) {
    void submit({ ...address, thinking: value });
  }
}

function openRename(): void {
  titleDraft.value = title.value;
  error.value = "";
  renaming.value = true;
}

async function rename(): Promise<void> {
  if (!address || !titleDraft.value.trim()) return;
  const pending = sessionJob.value?.request;
  if (pending?.action !== "rename" && !canWrite.value) return;
  if (await submit(pending?.action === "rename" ? pending : { ...address, action: "rename", title: titleDraft.value.trim() })) {
    renaming.value = false;
  }
}
</script>

<template>
  <section class="runner-pane" aria-label="项目会话">
    <header class="workspace-controls runner-header">
      <slot name="sidebar-toggle" />
      <ToolbarMenu v-if="view && models.length" name="project-model" location="bottom start"
        :title="`本机模型：${modelLabel}`" :width="320" :disabled="!canWrite">
        <template #activator="{ props }">
          <button v-bind="props" type="button" class="model-btn runner-model" :disabled="!canWrite"
            :title="`本机模型：${modelLabel}`" :aria-label="`本机模型：${modelLabel}`">
            <span class="model-btn-label">{{ modelLabel }}</span>
            <span class="model-caret" aria-hidden="true">▾</span>
          </button>
        </template>
        <VListItem v-for="item in models" :key="item.id" role="option" :active="item.id === model"
          :aria-selected="item.id === model" :title="item.name" @click="changeModel(item.id)" />
      </ToolbarMenu>
      <div class="runner-heading">
        <h1 class="runner-title" :title="title">{{ title }}</h1>
        <p v-if="target" class="runner-meta" :title="locationLabel">{{ locationLabel }}</p>
      </div>
      <VMenu v-if="target" location="bottom end" :offset="6">
        <template #activator="{ props }">
          <VBtn v-bind="props" type="button" icon rounded="circle" class="runner-menu"
            variant="tonal" aria-label="项目会话选项" title="项目会话选项">
            <span aria-hidden="true" v-html="ICONS.more" />
          </VBtn>
        </template>
        <VList density="compact" bg-color="surface-container" role="menu" aria-label="项目会话选项">
          <VListItem role="menuitem" :title="reloadLabel" :disabled="!canReload" @click="load" />
          <VListItem role="menuitem" title="重命名" :disabled="!canWrite" @click="openRename" />
        </VList>
      </VMenu>
    </header>
    <RunnerTranscript :messages="history.messages" :agent-name="target?.agentName" :loaded="!!view"
      :before="history.before" :disabled="!canOperate" :loading="loading?.action === 'history'" :initial-loading="loadingHistory"
      :pending="pendingReply" :stream-effect="streamEffect" @older="loadOlder" />
    <footer v-if="target" class="runner-dock">
      <p v-if="error && !renaming" class="runner-error" role="alert">{{ error }}</p>
      <div v-if="approval" :key="approval.id" class="runner-approval" role="group" aria-labelledby="runner-approval-title">
        <h2 id="runner-approval-title" class="runner-role" aria-live="polite">{{ approval.title }}</h2>
        <p v-if="approval.detail" class="runner-approval-detail" tabindex="0">{{ approval.detail }}</p>
        <p v-if="approvalError" class="runner-error" role="alert">{{ approvalError }}</p>
        <div class="runner-actions">
          <VBtn v-for="option in approval.options" :key="option.id" type="button" variant="outlined"
            class="runner-option" :disabled="answering" @click="answer(approval, option.id)">{{ option.label }}</VBtn>
        </div>
      </div>
      <p v-else-if="status" class="runner-note" role="status">{{ status }}</p>
      <VBtn v-if="error && canReload && (!view || sessionJob)" class="runner-retry" type="button" size="small"
        variant="tonal" @click="load">{{ reloadLabel }}</VBtn>
      <Composer v-if="view && !view.read_only" id="runner-composer" v-model="draft" :disabled="!canWrite"
        :submitting="!!pendingReply?.live" @submit="sendDraft" @keydown="onComposerKey">
        <template #options>
          <ToolbarMenu v-if="thinkingLevels.length" name="project-thinking" :title="`推理等级：${thinkingLabel}`"
            :label="thinkingLabel" :disabled="!canWrite" button-class="thinking-btn">
            <VListItem v-for="option in thinkingLevels" :key="option.id" role="option" :title="option.label"
              :active="option.id === thinking" :aria-selected="option.id === thinking" @click="changeThinking(option.id)" />
          </ToolbarMenu>
        </template>
      </Composer>
    </footer>
    <ModalShell v-if="renaming && active" title="重命名本机会话" @close="renaming = false">
      <form id="runner-rename-form" class="runner-form" @submit.prevent="rename">
        <VTextField v-model="titleDraft" label="会话名称" density="compact" variant="outlined" hide-details :readonly="!!sessionJob" />
        <p v-if="error" class="runner-error" role="alert">{{ error }}</p>
      </form>
      <template #actions>
        <VBtn type="button" variant="text" @click="renaming = false">{{ sessionJob ? '关闭' : '取消' }}</VBtn>
        <VBtn type="submit" form="runner-rename-form" color="primary" variant="flat" :loading="loading?.action === 'rename'"
          :disabled="!titleDraft.trim() || (!canOperate && sessionJob?.request.action !== 'rename')">
          {{ sessionJob?.request.action === 'rename' && !sessionJob.promise ? '继续等待结果' : '保存名称' }}
        </VBtn>
      </template>
    </ModalShell>
  </section>
</template>

<style scoped>
.runner-header { flex: none; padding-block: var(--chat-space); }
.runner-heading { flex: 1 1 auto; min-width: 0; text-align: end; }
.runner-title, .runner-meta { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.runner-title { font-size: var(--md-type-title-medium); font-weight: 500; line-height: 1.35; }
.runner-role { font-size: var(--md-type-title-small); }
.runner-meta, .runner-note { font-size: var(--md-type-body-medium); color: var(--md-on-surface-variant); }
.runner-model { max-width: 44%; }
.runner-model:disabled { opacity: 0.65; cursor: default; }
#app .runner-menu { flex: none; width: var(--chat-nav-size); height: var(--chat-nav-size); }
.runner-dock { flex: none; display: grid; gap: calc(var(--chat-space) / 2); width: var(--chat-column); margin-inline: auto;
  padding-block-end: calc(var(--chat-space) / 2 + env(safe-area-inset-bottom, 0px)); }
.runner-dock > :is(.runner-note, .runner-error) { padding-inline: var(--chat-inset); overflow-wrap: anywhere; }
.runner-retry { justify-self: center; }
.runner-form { display: grid; gap: var(--chat-space); }
@media (max-width: 700px) {
  .runner-title { font-size: var(--md-type-title-small); }
  .runner-meta { font-size: var(--md-type-label-small); }
}
.runner-actions { display: flex; flex-wrap: wrap; gap: calc(var(--chat-space) / 2); }
.runner-approval { padding: var(--chat-space) var(--chat-inset); background: var(--md-surface-container-low);
  border: 1px solid var(--md-outline-variant); border-radius: var(--md-shape-md); max-block-size: 36dvh; overflow: auto; }
.runner-approval-detail { white-space: pre-wrap; overflow-wrap: anywhere; overflow: auto; max-height: 22dvh; }
.runner-approval .runner-role, .runner-approval-detail { margin-block-end: calc(var(--chat-space) / 2); }
.runner-option { max-width: 100%; height: auto; min-height: var(--chat-control); }
.runner-option :deep(.v-btn__content) { white-space: normal; overflow-wrap: anywhere; }
.runner-error { color: var(--md-error); }
</style>
