<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { VBtn, VSelect, VTextField } from "vuetify/components";
import type { RunnerConversationTarget, RunnerConversationView } from "../api/types.ts";
import { useRunnerConversation } from "../composables/useRunnerConversation.ts";
import ModalShell from "./ModalShell.vue";
import RunnerAuthorization from "./RunnerAuthorization.vue";
import RunnerTranscript from "./RunnerTranscript.vue";

const { target, initial, active } = defineProps<{ target: RunnerConversationTarget | null; initial?: RunnerConversationView; active: boolean }>();
defineSlots<{ "sidebar-toggle"?: () => unknown }>();
// 按目标 ID 挂载；请求在 App 内独立于会话视图继续，切换不会重复提交。
const { transportReady, authorized, view, history, deviceJob, sessionJob, approval, approvalError,
  loading, answering, error, canOperate, address, submit, load, authorize, forgetKey, answer, send } = useRunnerConversation(target, initial);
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
const status = computed(() => {
  if (loading.value?.action === "history") return "正在读取更早的消息…";
  if (loading.value?.action === "rename") return "正在保存会话名称…";
  if (loading.value && loading.value.action === undefined) {
    if (!loading.value.prompt && (loading.value.model || loading.value.thinking)) return "正在更新本机会话设置…";
    if (loading.value.prompt) return "正在等待 Agent 完成…";
    return "正在读取会话…";
  }
  if (deviceJob.value?.promise) return "该设备正在处理另一项请求…";
  if (deviceJob.value && !sessionJob.value) return "设备还有一项请求需要继续等待，请返回原操作。";
  if (view.value?.read_only) return "会话正在工作机上打开，当前只能查看历史。关闭本机会话后可刷新解锁。";
  return "";
});
watch(() => approval.value?.id, () => { approvalError.value = ""; });
watch([() => active, authorized], ([visible, unlocked]) => {
  if (!visible || !unlocked) renaming.value = false;
});

async function sendDraft(): Promise<void> {
  await send(draft.value, () => { draft.value = ""; });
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
      <div class="runner-heading">
        <h1 class="runner-title">{{ title }}</h1>
        <p v-if="target" class="runner-meta">{{ target.runnerName }} · {{ target.agentName }} · {{ target.workspaceName }}</p>
      </div>
      <VBtn v-if="view && authorized" class="runner-rename" type="button" size="small" variant="text" :disabled="!canWrite" @click="openRename">重命名</VBtn>
    </header>
    <RunnerTranscript :messages="history.messages" :agent-name="target?.agentName" :loaded="!!view"
      :before="authorized ? history.before : undefined" :disabled="!canOperate" :loading="loading?.action === 'history'" @older="loadOlder" />
    <footer v-if="target" class="runner-footer runner-column">
      <p v-if="error && !renaming" class="runner-error" role="alert">{{ error }}</p>
      <p v-if="!transportReady()" class="runner-error" role="status">会话控制需要 HTTPS（或本机回环地址），且 API 必须与网页同源。</p>
      <RunnerAuthorization v-else-if="!authorized" submit-label="授权并读取会话" @authorize="authorize" />
      <template v-else>
        <div v-if="approval" :key="approval.id" class="runner-approval" role="group" aria-labelledby="runner-approval-title">
          <h2 id="runner-approval-title" class="runner-role" aria-live="polite">Agent 请求确认：{{ approval.title }}</h2>
          <p v-if="approval.detail" class="runner-approval-detail" tabindex="0">{{ approval.detail }}</p>
          <p v-if="approvalError" class="runner-error" role="alert">{{ approvalError }}</p>
          <div class="runner-actions">
            <VBtn v-for="option in approval.options" :key="option.id" type="button" variant="outlined"
              class="runner-option" :disabled="answering" @click="answer(approval, option.id)">{{ option.label }}</VBtn>
          </div>
        </div>
        <p v-else-if="status" class="runner-meta" role="status">{{ status }}</p>
        <div v-if="!loading && !deviceJob?.promise" class="runner-actions">
          <VBtn v-if="!deviceJob || sessionJob" type="button" size="small" variant="text" @click="load()">
            {{ sessionJob ? '继续等待结果' : view ? '刷新历史' : '读取会话' }}
          </VBtn>
          <VBtn type="button" size="small" variant="text" @click="forgetKey">清除设备口令</VBtn>
        </div>
        <form v-if="view" class="runner-form" @submit.prevent="sendDraft">
          <div v-if="models.length || thinkingLevels.length" class="runner-settings">
            <VSelect v-if="models.length" :model-value="model" :items="models" item-title="name" item-value="id"
              label="本机 Agent 模型" placeholder="沿用会话模型" variant="outlined" density="compact" hide-details
              :disabled="!canWrite" @update:model-value="changeModel" />
            <VSelect v-if="thinkingLevels.length" :model-value="thinking" :items="thinkingLevels" item-title="label" item-value="id"
              label="思考强度" placeholder="沿用模型默认值" variant="outlined" density="compact" hide-details
              :disabled="!canWrite" @update:model-value="changeThinking" />
          </div>
          <label class="runner-label">
            消息
            <textarea v-model="draft" class="runner-field runner-input" rows="2" :disabled="!canWrite" required></textarea>
          </label>
          <VBtn type="submit" color="primary" variant="flat" :disabled="!canWrite || !draft.trim()">发送</VBtn>
        </form>
      </template>
    </footer>
    <ModalShell v-if="renaming && authorized && active" title="重命名本机会话" @close="renaming = false">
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
.runner-pane { flex: 1 1 0; min-width: 0; min-height: 0; display: flex; flex-direction: column; overflow: hidden; }
.runner-header { align-items: flex-start; padding-block: var(--chat-space); }
.runner-heading { flex: 1 1 auto; min-width: 0; overflow-wrap: anywhere; }
.runner-title { font-size: var(--md-type-title-large); }
.runner-role { font-size: var(--md-type-title-small); }
.runner-meta { color: var(--md-on-surface-variant); overflow-wrap: anywhere; }
.runner-footer { flex: none; max-height: 58%; overflow: auto; border-block-start: 1px solid var(--md-outline-variant); }
.runner-column { width: min(100%, var(--read-col, 840px)); margin-inline: auto; padding: var(--chat-space); }
.runner-footer, .runner-form, .runner-label { display: grid; gap: calc(var(--chat-space) / 2); }
.runner-form > .v-btn { justify-self: start; }
.runner-settings { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 12rem), 1fr)); gap: calc(var(--chat-space) / 2); }
.runner-field {
  width: 100%; min-width: 0; min-height: var(--chat-control);
  padding: calc(var(--chat-space) / 2) var(--chat-space);
  border: 1px solid var(--md-outline); border-radius: var(--md-shape-sm);
  background: var(--md-surface); color: var(--md-on-surface);
}
.runner-input { resize: vertical; max-height: 28dvh; }
.runner-actions { display: flex; flex-wrap: wrap; gap: calc(var(--chat-space) / 2); }
.runner-approval { padding: var(--chat-space); border: 1px solid var(--md-outline); border-radius: var(--md-shape-sm); }
.runner-approval-detail { white-space: pre-wrap; overflow-wrap: anywhere; overflow: auto; max-height: 22dvh; }
.runner-approval .runner-role, .runner-approval-detail { margin-block-end: calc(var(--chat-space) / 2); }
.runner-option { max-width: 100%; height: auto; min-height: var(--chat-control); }
.runner-option :deep(.v-btn__content) { white-space: normal; overflow-wrap: anywhere; }
.runner-error { color: var(--md-error); }
</style>
