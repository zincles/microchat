<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { VBtn } from "vuetify/components";
import type { RunnerConversationTarget, RunnerSessionInfo } from "../api/types.ts";
import { useRunnerControl } from "../composables/useRunnerControl.ts";
import RequestLoading from "./RequestLoading.vue";

const { target, active, title, model, thinking, readOnly } = defineProps<{
  target: RunnerConversationTarget;
  active: boolean;
  title: string;
  model?: string;
  thinking?: string;
  readOnly?: boolean;
}>();
const control = useRunnerControl();
const info = shallowRef<RunnerSessionInfo>();
const loading = shallowRef(false);
const error = shallowRef("");
const busy = computed(() => {
  const pending = control.pending(target.runner_id)?.request;
  return !!pending && (pending.action !== "session_info" || pending.agent_id !== target.agent_id
    || pending.workspace_id !== target.workspace_id || pending.session_id !== target.session_id);
});
const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });
const latest = computed(() => {
  const timestamp = info.value?.updated_at;
  const ms = timestamp ? Date.parse(timestamp) : NaN;
  return Number.isFinite(ms) ? dateFormat.format(ms) : "未知";
});

async function refresh(): Promise<void> {
  if (busy.value || loading.value) return;
  loading.value = true;
  error.value = "";
  try {
    const { runner_id, agent_id, workspace_id, session_id } = target;
    const result = await control.run(runner_id, { action: "session_info", agent_id, workspace_id, session_id });
    if (!result.info) throw new Error("工作机没有返回会话信息");
    info.value = result.info;
  } catch (cause) {
    error.value = (cause as Error).message;
  } finally {
    loading.value = false;
  }
}

watch([() => active, busy], ([visible, working]) => {
  if (visible && !working) void refresh();
}, { immediate: true });
</script>

<template>
  <section class="runner-session-details" aria-label="会话信息">
    <div class="runner-details-inner">
      <header class="runner-details-header">
        <h1>{{ title }}</h1>
        <div class="runner-details-actions">
          <VBtn type="button" variant="tonal" :loading="loading" :disabled="busy" @click="refresh">{{ error ? '重试读取' : '刷新信息' }}</VBtn>
          <slot name="actions" />
        </div>
      </header>
      <dl>
        <dt>工作机</dt><dd>{{ target.runnerName }}</dd>
        <dt>Agent</dt><dd>{{ target.agentName }}</dd>
        <dt>工作区</dt><dd>{{ target.workspaceName }}</dd>
        <dt>会话 ID</dt><dd><code>{{ target.session_id }}</code></dd>
        <dt>目录</dt><dd><code v-if="info">{{ info.path }}</code><template v-else>—</template></dd>
        <dt>已保存轮次</dt><dd>{{ info ? `${info.turns} 轮` : '—' }}</dd>
        <dt>最后更新</dt><dd><time v-if="info?.updated_at" :datetime="info.updated_at">{{ latest }}</time><template v-else>—</template></dd>
        <dt v-if="model">模型</dt><dd v-if="model">{{ model }}</dd>
        <dt v-if="thinking">推理等级</dt><dd v-if="thinking">{{ thinking }}</dd>
        <dt v-if="readOnly">会话状态</dt><dd v-if="readOnly">工作机上的会话正在使用中</dd>
      </dl>
      <RequestLoading v-if="loading" label="正在读取会话信息…" />
      <p v-else-if="error" class="text-error" role="alert">{{ error }}</p>
      <p v-else-if="busy && !info" role="status">工作机忙碌，空闲后会读取会话信息。</p>
    </div>
  </section>
</template>

<style scoped>
.runner-session-details { height: 100%; overflow: auto; overscroll-behavior: contain; }
.runner-details-inner { width: var(--chat-column); margin-inline: auto; padding: calc(3 * var(--chat-space)) var(--chat-inset); }
.runner-details-header { display: flex; flex-wrap: wrap; align-items: center; gap: var(--chat-space); margin-block-end: calc(2 * var(--chat-space)); }
.runner-details-inner h1 { flex: 1 1 14em; min-width: 0; margin: 0; font-size: var(--md-type-title-large); font-weight: 500; overflow-wrap: anywhere; }
.runner-details-inner dl { display: grid; grid-template-columns: auto minmax(0, 1fr); margin: 0 0 var(--chat-space); }
.runner-details-inner :is(dt, dd) { margin: 0; padding: var(--chat-space) 0; border-bottom: 1px solid var(--md-outline-variant); }
.runner-details-inner dt { color: var(--md-on-surface-variant); padding-inline-end: calc(2 * var(--chat-space)); }
.runner-details-inner dd, .runner-details-inner p { overflow-wrap: anywhere; }
.runner-details-actions { display: flex; flex-wrap: wrap; gap: calc(var(--chat-space) / 2); }
</style>
