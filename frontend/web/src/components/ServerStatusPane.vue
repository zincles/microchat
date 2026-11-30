<script setup lang="ts">
import { onMounted, onUnmounted, shallowRef } from "vue";
import type { ServerStatus } from "../api/types.ts";
import { sharedApi } from "../utils/prefs.ts";
import RequestLoading from "./RequestLoading.vue";

const api = sharedApi();
const status = shallowRef<ServerStatus>();
const error = shallowRef("");
const updated = shallowRef<Date>();
let timer: ReturnType<typeof setTimeout> | undefined;
let request: AbortController | undefined;

const bytes = (value?: number): string => {
  if (value == null) return "—";
  const mib = value / 1024 ** 2;
  return mib >= 1024 ? `${(mib / 1024).toFixed(2)} GiB` : `${mib.toFixed(1)} MiB`;
};

async function refresh(): Promise<void> {
  const controller = new AbortController();
  request = controller;
  try {
    const result = await api.getServerStatus(AbortSignal.any([controller.signal, AbortSignal.timeout(10_000)]));
    if (controller.signal.aborted) return;
    status.value = result;
    updated.value = new Date();
    error.value = "";
  } catch (cause) {
    if (!controller.signal.aborted) error.value = `无法读取服务器状态：${cause instanceof Error ? cause.message : String(cause)}`;
  } finally {
    if (!controller.signal.aborted) timer = setTimeout(refresh, 5000);
  }
}

function stop(): void {
  clearTimeout(timer);
  request?.abort();
}

function syncVisibility(): void {
  stop();
  if (!document.hidden) void refresh();
}

onMounted(() => {
  document.addEventListener("visibilitychange", syncVisibility);
  syncVisibility();
});
onUnmounted(() => {
  document.removeEventListener("visibilitychange", syncVisibility);
  stop();
});
</script>

<template>
  <section id="panel-server-status" class="panel">
    <RequestLoading v-if="!status && !error" label="读取服务器状态…" />
    <div v-if="status" class="resource-groups">
      <section class="settings-group">
        <h3>服务器</h3>
        <dl class="settings-group-body">
          <div class="settings-item resource-row"><dt>CPU 占用</dt><dd>{{ status.cpu_percent == null ? '—' : `${status.cpu_percent.toFixed(1)}%` }}</dd></div>
          <div class="settings-item resource-row"><dt>逻辑核心</dt><dd>{{ status.cpu_cores ?? '—' }}</dd></div>
          <div class="settings-item resource-row"><dt>已用 RAM</dt><dd>{{ bytes(status.memory && status.memory.total_bytes - status.memory.available_bytes) }}</dd></div>
          <div class="settings-item resource-row"><dt>可用 RAM</dt><dd>{{ bytes(status.memory?.available_bytes) }}</dd></div>
          <div class="settings-item resource-row"><dt>总 RAM</dt><dd>{{ bytes(status.memory?.total_bytes) }}</dd></div>
        </dl>
      </section>
      <section class="settings-group">
        <h3>MicroChat</h3>
        <dl class="settings-group-body">
          <div class="settings-item resource-row"><dt>进程驻留内存</dt><dd>{{ bytes(status.process_rss_bytes) }}</dd></div>
          <template v-if="status.group">
            <div class="settings-item resource-row"><dt>运行组内存</dt><dd>{{ bytes(status.group.current_bytes) }}</dd></div>
            <div class="settings-item resource-row"><dt>其中匿名内存</dt><dd>{{ bytes(status.group.anonymous_bytes) }}</dd></div>
            <div class="settings-item resource-row"><dt>其中文件缓存</dt><dd>{{ bytes(status.group.file_bytes) }}</dd></div>
            <div class="settings-item resource-row"><dt>运行组峰值</dt><dd>{{ bytes(status.group.peak_bytes) }}</dd></div>
            <div class="settings-item resource-row"><dt>本组内存上限</dt><dd>{{ status.group.unlimited ? '未设置' : bytes(status.group.limit_bytes) }}</dd></div>
          </template>
        </dl>
        <p v-if="status.group" class="hint">运行组内存包含文件缓存。在容器部署中，运行组通常对应容器。</p>
      </section>
    </div>
    <p v-if="updated" class="hint">最近采样 {{ updated.toLocaleTimeString() }}</p>
    <p v-if="error" class="status" role="status">{{ error }}</p>
  </section>
</template>

<style scoped>
.resource-groups {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 18em), 1fr));
  gap: var(--chat-space);
}
.settings-group-body { margin: 0; }
.resource-row { display: flex; justify-content: space-between; gap: var(--chat-space); }
.resource-row dd { margin: 0; white-space: nowrap; }
</style>
