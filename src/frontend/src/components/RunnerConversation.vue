<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { VBtn, VList, VListItem, VMenu } from "vuetify/components";
import type { RunnerConversationTarget, RunnerConversationView, RunnerProjectAction, StreamEffect } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import { useRunnerConversation } from "../composables/useRunnerConversation.ts";
import { wantsSend } from "../utils/prefs.ts";
import Composer from "./Composer.vue";
import RunnerTranscript from "./RunnerTranscript.vue";
import ToolbarMenu from "./ToolbarMenu.vue";

const { target, initial, streamEffect } = defineProps<{
  target: RunnerConversationTarget | null;
  initial?: RunnerConversationView;
  streamEffect?: StreamEffect;
}>();
defineSlots<{ "sidebar-toggle"?: () => unknown }>();
const emit = defineEmits<{ manage: [task: RunnerProjectAction] }>();
// 按目标 ID 挂载；请求在 App 内独立于会话视图继续，切换不会重复提交。
const { view, history, deviceJob, sessionJob, approval, approvalError,
  loading, answering, error, canOperate, address, submit, load, answer, send } = useRunnerConversation(target, initial);
const draft = shallowRef("");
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
watch(() => target?.title, (name) => {
  if (name && view.value) view.value = { ...view.value, title: name };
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
  if (target) emit("manage", { ...target, action: "rename", title: title.value });
}
</script>

<template>
  <section class="runner-pane" aria-label="项目会话">
    <header class="workspace-controls runner-header">
      <slot name="sidebar-toggle" />
      <span v-if="target" class="model-anchor">
        <ToolbarMenu name="project-model" location="bottom start" :title="`本机模型：${modelLabel}`" :width="320"
          :disabled="!canWrite || !models.length">
          <template #activator="{ props }">
            <button v-bind="props" type="button" class="model-btn" :class="{ loading: loadingHistory }"
              :disabled="!canWrite || !models.length" :title="`本机模型：${modelLabel}`" :aria-label="`本机模型：${modelLabel}`">
              <span v-if="loadingHistory" class="model-loading" aria-hidden="true" />
              <span v-else class="model-btn-label">{{ modelLabel }}</span>
              <svg class="model-caret" viewBox="0 0 10 6" aria-hidden="true"><path d="M0 0h10L5 6z" /></svg>
            </button>
          </template>
          <VListItem v-for="item in models" :key="item.id" role="option" :active="item.id === model"
            :aria-selected="item.id === model" :title="item.name" @click="changeModel(item.id)" />
        </ToolbarMenu>
      </span>
      <div class="workspace-summary runner-summary">
        <div class="runner-heading">
          <h1 class="runner-title" :title="title">{{ title }}</h1>
          <p v-if="target" class="runner-meta" :title="locationLabel">{{ locationLabel }}</p>
        </div>
        <VMenu v-if="target" location="bottom end" :offset="6">
          <template #activator="{ props }">
            <button v-bind="props" type="button" class="icon-btn runner-menu" aria-label="项目会话选项"
              title="项目会话选项" v-html="ICONS.more" />
          </template>
          <VList density="compact" bg-color="surface-container" role="menu" aria-label="项目会话选项">
            <VListItem role="menuitem" :title="reloadLabel" :disabled="!canReload" @click="load" />
            <VListItem role="menuitem" title="重命名" :disabled="!canWrite" @click="openRename" />
          </VList>
        </VMenu>
      </div>
    </header>
    <RunnerTranscript :messages="history.messages" :agent-name="target?.agentName" :loaded="!!view"
      :before="history.before" :disabled="!canOperate" :loading="loading?.action === 'history'" :initial-loading="loadingHistory"
      :pending="pendingReply" :stream-effect="streamEffect" @older="loadOlder" />
    <footer v-if="target" class="runner-dock">
      <p v-if="error" class="runner-error" role="alert">{{ error }}</p>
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
  </section>
</template>

<style scoped>
.runner-header { flex: none; }
.runner-summary { display: flex; align-items: center; height: var(--chat-nav-size); max-width: 55%; min-width: 0; }
.runner-heading { min-width: 0; padding-inline: var(--chat-space); }
.runner-title, .runner-meta { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; line-height: 1.2; }
.runner-title { font-size: var(--md-type-title-small); font-weight: 500; }
.runner-role { font-size: var(--md-type-title-small); }
.runner-meta { font-size: var(--md-type-label-small); color: var(--md-on-surface-variant); }
.runner-note { font-size: var(--md-type-body-medium); color: var(--md-on-surface-variant); }
.runner-menu { flex: none; width: var(--chat-nav-size); height: var(--chat-nav-size); padding: calc(var(--chat-nav-size) / 5); border-radius: var(--md-shape-full); }
.runner-menu :deep(svg) { width: 100%; height: 100%; }
.runner-menu:focus-visible { outline: 2px solid var(--md-primary); outline-offset: -2px; }
.runner-dock { flex: none; display: grid; gap: calc(var(--chat-space) / 2); width: var(--chat-column); margin-inline: auto;
  padding-block-end: calc(var(--chat-space) / 2 + env(safe-area-inset-bottom, 0px)); }
.runner-dock > :is(.runner-note, .runner-error) { padding-inline: var(--chat-inset); overflow-wrap: anywhere; }
.runner-retry { justify-self: center; }
.runner-actions { display: flex; flex-wrap: wrap; gap: calc(var(--chat-space) / 2); }
.runner-approval { padding: var(--chat-space) var(--chat-inset); background: var(--md-surface-container-low);
  border: 1px solid var(--md-outline-variant); border-radius: var(--md-shape-md); max-block-size: 36dvh; overflow: auto; }
.runner-approval-detail { white-space: pre-wrap; overflow-wrap: anywhere; overflow: auto; max-height: 22dvh; }
.runner-approval .runner-role, .runner-approval-detail { margin-block-end: calc(var(--chat-space) / 2); }
.runner-option { max-width: 100%; height: auto; min-height: var(--chat-control); }
.runner-option :deep(.v-btn__content) { white-space: normal; overflow-wrap: anywhere; }
.runner-error { color: var(--md-error); }
</style>
