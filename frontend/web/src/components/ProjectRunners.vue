<script setup lang="ts">
import { shallowRef, watch } from "vue";
import { VBtn } from "vuetify/components";
import RequestLoading from "./RequestLoading.vue";
import { sharedApi } from "../utils/prefs.ts";
import type { RunnerDevice } from "../api/types.ts";

const props = defineProps<{ revision: number }>();
const devices = shallowRef<RunnerDevice[] | null>(null);
const failed = shallowRef(false);
const retry = shallowRef(0);

watch([() => props.revision, retry], async (_current, _previous, onCleanup) => {
  const request = new AbortController();
  const deadline = setTimeout(() => request.abort(), 10_000);
  let current = true;
  onCleanup(() => {
    current = false;
    clearTimeout(deadline);
    request.abort();
  });
  failed.value = false;
  try {
    const snapshot = await sharedApi().listRunners(request.signal);
    if (current) devices.value = snapshot;
  } catch {
    if (current) failed.value = true;
  } finally {
    clearTimeout(deadline);
  }
}, { immediate: true });
</script>

<template>
  <section id="project-runners" class="sidebar-history" aria-label="Runner 设备">
    <RequestLoading v-if="devices === null && !failed" label="正在读取设备" />
    <div v-if="failed" class="empty" role="status">
      设备列表读取失败
      <VBtn type="button" size="small" variant="text" @click="retry++">重试</VBtn>
    </div>
    <div v-else-if="devices?.length === 0" class="empty" role="status">暂无在线设备</div>
    <details v-for="device in devices ?? []" :key="device.id" class="runner-device">
      <summary>{{ device.name }}</summary>
      <dl>
        <dt>操作系统</dt><dd>{{ device.os }}</dd>
        <dt>架构</dt><dd>{{ device.arch }}</dd>
      </dl>
    </details>
  </section>
</template>

<style scoped>
.runner-device + .runner-device { margin-top: calc(var(--chat-space) / 2); }
.runner-device summary {
  align-content: center;
  min-height: var(--chat-control);
  padding-inline: var(--chat-space);
  border-radius: var(--md-shape-sm);
  cursor: pointer;
  overflow-wrap: anywhere;
}
.runner-device summary:hover, .runner-device[open] summary { background: var(--hover); }
.runner-device summary:focus-visible { outline: 2px solid var(--md-primary); outline-offset: -2px; }
.runner-device dl {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: calc(var(--chat-space) / 4) var(--chat-space);
  padding: calc(var(--chat-space) / 2) var(--chat-space) var(--chat-space);
  color: var(--md-on-surface-variant);
  font-size: var(--md-type-body-medium);
}
.runner-device dd { margin: 0; overflow-wrap: anywhere; }
</style>
