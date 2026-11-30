<script setup lang="ts">
import { onUnmounted, shallowRef, watch } from "vue";
import { VBtn } from "vuetify/components";
import type { SessionCallLog } from "../api/types.ts";
import { errText } from "../types/app.ts";
import { formatDuration } from "../utils/format.ts";
import { sharedApi } from "../utils/prefs.ts";
import RequestLoading from "./RequestLoading.vue";

const props = defineProps<{ sessionId: string }>();
const entries = shallowRef<SessionCallLog[]>([]);
const nextBefore = shallowRef<number>();
const loading = shallowRef(false);
const error = shallowRef("");
let scope = 0;

const operations: Partial<Record<string, string>> = {
  turn: "对话生成", reroll: "重摇", title: "起标题", compact: "历史压缩", flow: "工作流模型", judgement: "判断",
};
const outcomes = { done: "成功", failed: "失败", canceled: "已取消" };
const errors: Partial<Record<string, string>> = {
  timeout: "请求超时",
  missing_terminal: "流结束时未收到 response.completed",
  empty_response: "上游返回空响应",
  upstream_http: "上游拒绝请求",
  upstream_error: "上游返回错误",
  stream_disconnected: "响应流意外中断",
  network_error: "上游连接失败",
  call_failed: "模型调用失败",
};
const dateFormat = new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "medium" });

async function load(before?: number): Promise<void> {
  const sid = props.sessionId;
  if (!sid || loading.value) return;
  const current = ++scope;
  loading.value = true;
  error.value = "";
  try {
    const page = await sharedApi().listCallLogs(sid, before);
    if (current !== scope) return;
    entries.value = before ? [...entries.value, ...page.entries] : page.entries;
    nextBefore.value = page.next_before;
  } catch (cause) {
    if (current === scope) error.value = errText(cause);
  } finally {
    if (current === scope) loading.value = false;
  }
}

watch(() => props.sessionId, () => {
  scope++;
  loading.value = false;
  entries.value = [];
  nextBefore.value = undefined;
  error.value = "";
  void load();
}, { immediate: true });
onUnmounted(() => { scope++; });
</script>

<template>
  <section class="session-call-log" aria-label="会话调用日志" :aria-busy="loading">
    <header class="workspace-section-head">
      <h2>模型调用</h2>
      <VBtn v-if="sessionId" variant="tonal" size="small" :disabled="loading" @click="load()">刷新</VBtn>
    </header>
    <RequestLoading v-if="loading && !entries.length" label="正在读取调用日志…" />
    <p v-if="error" class="workspace-action-note" role="alert">读取日志失败：{{ error }}</p>
    <p v-else-if="!loading && !entries.length" class="workspace-empty" role="status">
      {{ sessionId ? "这条对话暂无模型调用记录。" : "建立对话后可查看模型调用记录。" }}
    </p>
    <ol v-if="entries.length" class="call-log-list">
      <li v-for="entry in entries" :key="entry.id">
        <div class="call-log-head">
          <strong>{{ operations[entry.operation] ?? entry.operation }}</strong>
          <span :class="{ 'call-log-error': entry.status === 'failed' }">{{ outcomes[entry.status] }}</span>
          <time :datetime="new Date(entry.started_at).toISOString()">{{ dateFormat.format(entry.started_at) }}</time>
        </div>
        <div class="call-log-meta">
          <span>{{ entry.provider }} / {{ entry.model }}</span>
          <span>{{ entry.protocol }}</span>
          <span>{{ formatDuration(entry.duration_ms) }}</span>
        </div>
        <p v-if="entry.error_code" class="call-log-error">{{ errors[entry.error_code] ?? errors.call_failed }}<template v-if="entry.http_status"> · HTTP {{ entry.http_status }}</template></p>
        <dl v-if="entry.last_event || entry.response_id || entry.finish_reason" class="call-log-detail">
          <div v-if="entry.last_event"><dt>最后事件</dt><dd><code>{{ entry.last_event }}</code></dd></div>
          <div v-if="entry.response_id"><dt>响应 ID</dt><dd><code>{{ entry.response_id }}</code></dd></div>
          <div v-if="entry.finish_reason"><dt>结束原因</dt><dd><code>{{ entry.finish_reason }}</code></dd></div>
        </dl>
      </li>
    </ol>
    <VBtn v-if="nextBefore" variant="text" size="small" :loading="loading" :disabled="loading" @click="load(nextBefore)">加载更早的日志</VBtn>
  </section>
</template>

<style scoped>
.session-call-log { height: 100%; box-sizing: border-box; overflow-y: auto; overscroll-behavior: contain; padding: 1em var(--chat-inset) 1.5em; }
.call-log-list { list-style: none; margin: 0 0 0.7em; padding: 0; }
.call-log-list li { padding: 0.8em 0; border-bottom: 1px solid var(--md-outline-variant); overflow-wrap: anywhere; }
.call-log-head, .call-log-meta { display: flex; flex-wrap: wrap; align-items: baseline; gap: 0.25em 0.7em; }
.call-log-head strong { font-weight: 600; }
.call-log-head time { margin-inline-start: auto; }
.call-log-head span, .call-log-head time, .call-log-meta, .call-log-detail { color: var(--md-on-surface-variant); font-size: var(--md-type-label-medium); }
.call-log-meta { margin-top: 0.35em; }
.call-log-error, .call-log-head .call-log-error { color: var(--md-error); }
p.call-log-error { margin: 0.45em 0 0; }
.call-log-detail { margin: 0.45em 0 0; }
.call-log-detail div { display: flex; flex-wrap: wrap; gap: 0 0.65em; }
.call-log-detail dt { flex: none; }
.call-log-detail dd { margin: 0; min-width: 0; }
</style>
