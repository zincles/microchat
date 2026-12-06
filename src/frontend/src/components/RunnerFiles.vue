<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { VBtn } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import type { RunnerConversationRequest, RunnerConversationTarget, RunnerWorkspaceFile, RunnerWorkspaceFiles } from "../api/types.ts";
import { useRunnerControl } from "../composables/useRunnerControl.ts";
import RequestLoading from "./RequestLoading.vue";

const { target, active } = defineProps<{ target: RunnerConversationTarget; active: boolean }>();
const control = useRunnerControl();
const directory = shallowRef<RunnerWorkspaceFiles>();
const file = shallowRef<RunnerWorkspaceFile>();
const loading = shallowRef(false);
const error = shallowRef("");
type FileRequest = Extract<RunnerConversationRequest, { action: "workspace_files" | "workspace_file" }>;
const attempted = shallowRef<FileRequest>();
const deviceJob = computed(() => control.pending(target.runner_id));
const unavailable = computed(() => loading.value || !!deviceJob.value);
const canRetry = computed(() => !loading.value && !!attempted.value && (!deviceJob.value || deviceJob.value.request === attempted.value));
const number = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 });
const date = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });
const breadcrumbs = computed(() => {
  const segments = directory.value?.path.split("/").filter(Boolean) ?? [];
  return [{ name: target.workspaceName, path: "" }, ...segments.map((name, index) => ({ name, path: segments.slice(0, index + 1).join("/") }))];
});
const parentDirectory = computed(() => breadcrumbs.value.at(-2));
const fileName = computed(() => file.value?.path.split("/").at(-1));

function sizeText(size: number | undefined): string {
  if (size === undefined) return "—";
  if (size < 1024) return `${size} B`;
  if (size < 1024 ** 2) return `${number.format(size / 1024)} KiB`;
  if (size < 1024 ** 3) return `${number.format(size / 1024 ** 2)} MiB`;
  return `${number.format(size / 1024 ** 3)} GiB`;
}

function dateText(updatedAt: string | undefined): string {
  const time = updatedAt ? Date.parse(updatedAt) : NaN;
  return Number.isFinite(time) ? date.format(time) : "—";
}

async function fetchFiles(request: FileRequest): Promise<void> {
  if (loading.value || (deviceJob.value && deviceJob.value.request !== request)) return;
  loading.value = true;
  error.value = "";
  attempted.value = request;
  try {
    const result = await control.run(target.runner_id, request);
    if (request.action === "workspace_file") {
      if (!result.file) throw new Error("工作机没有返回文件预览");
      file.value = result.file;
    } else {
      const page = result.files;
      if (!page) throw new Error("工作机没有返回目录内容");
      if (request.before && directory.value?.path === page.path) {
        const existing = new Set(directory.value.entries.map(({ name }) => name));
        directory.value = { ...page, entries: [...directory.value.entries, ...page.entries.filter(({ name }) => !existing.has(name))] };
      } else {
        directory.value = page;
      }
      file.value = undefined;
    }
  } catch (cause) {
    error.value = (cause as Error).message;
  } finally {
    loading.value = false;
  }
}

function browse(path: string, before?: string): void {
  const { agent_id, workspace_id, session_id } = target;
  void fetchFiles({ action: "workspace_files", agent_id, workspace_id, session_id, ...(path ? { file_path: path } : {}), ...(before ? { before } : {}) });
}

function openEntry(entry: RunnerWorkspaceFiles["entries"][number]): void {
  const path = directory.value?.path ? `${directory.value.path}/${entry.name}` : entry.name;
  if (entry.kind === "directory") browse(path);
  else {
    const { agent_id, workspace_id, session_id } = target;
    void fetchFiles({ action: "workspace_file", agent_id, workspace_id, session_id, file_path: path });
  }
}

function closePreview(): void {
  const path = file.value?.path;
  file.value = undefined;
  if (!directory.value && path) browse(path.split("/").slice(0, -1).join("/"));
}

watch(() => active, (visible) => {
  const request = deviceJob.value?.request;
  if (visible && request && (request.action === "workspace_files" || request.action === "workspace_file")
    && request.agent_id === target.agent_id && request.workspace_id === target.workspace_id && request.session_id === target.session_id) {
    void fetchFiles(request);
  }
}, { immediate: true });

watch([() => active, unavailable], ([visible, waiting]) => {
  if (visible && !waiting && !directory.value && !file.value && !error.value) browse("");
}, { immediate: true });
</script>

<template>
  <section class="runner-files" aria-label="工作区文件" :aria-busy="loading">
    <header class="runner-files-toolbar">
      <VBtn v-if="parentDirectory && !file" type="button" variant="text" size="small" :disabled="unavailable" @click="browse(parentDirectory.path)">上一级</VBtn>
      <nav aria-label="工作区路径" class="runner-file-path">
        <template v-for="(crumb, index) in breadcrumbs" :key="crumb.path">
          <span v-if="index" class="runner-path-divider" aria-hidden="true" v-html="ICONS.chevronRight" />
          <span v-if="index === breadcrumbs.length - 1" aria-current="location" :title="crumb.name">{{ crumb.name }}</span>
          <button v-else type="button" :title="crumb.name" :disabled="unavailable" @click="browse(crumb.path)">{{ crumb.name }}</button>
        </template>
      </nav>
      <VBtn v-if="!file" variant="text" type="button" size="small" :disabled="unavailable" @click="browse(directory?.path ?? '')">刷新</VBtn>
    </header>

    <div v-if="loading" class="runner-file-status"><RequestLoading :label="attempted?.action === 'workspace_file' ? '正在读取文件…' : '正在读取目录…'" /></div>
    <div v-else-if="error" class="runner-file-status runner-file-error">
      <p class="text-error" role="alert">{{ error }}</p>
      <VBtn v-if="attempted" type="button" variant="text" size="small" :disabled="!canRetry" @click="fetchFiles(attempted)">重试</VBtn>
    </div>
    <p v-else-if="unavailable" class="runner-file-status" role="status">工作机忙碌，空闲后可以继续浏览。</p>

    <article v-if="file" class="runner-file-preview" aria-label="文件预览">
      <header>
        <VBtn variant="tonal" type="button" size="small" @click="closePreview">返回列表</VBtn>
        <h2>{{ fileName }}</h2>
      </header>
      <template v-if="file.kind === 'text'">
        <p v-if="file.truncated" class="runner-file-status" role="status">预览仅显示文件开头的 128 KiB。</p>
        <pre v-if="file.text" tabindex="0"><code>{{ file.text }}</code></pre>
        <p v-else class="runner-file-status">空文件</p>
      </template>
      <p v-else class="runner-file-status">此文件格式不支持文本预览。</p>
    </article>
    <div v-else-if="directory" class="runner-file-list">
      <table v-if="directory.entries.length" aria-label="目录内容">
        <thead><tr><th scope="col">名称</th><th scope="col">大小</th><th scope="col">修改时间</th></tr></thead>
        <tbody>
          <tr v-for="entry in directory.entries" :key="entry.name" :class="`runner-entry-${entry.kind}`">
            <td><button type="button" :disabled="unavailable" :title="entry.name" @click="openEntry(entry)">
              <span class="runner-entry-icon" aria-hidden="true" v-html="entry.kind === 'directory' ? ICONS.folder : ICONS.file" />
              <span>{{ entry.name }}</span>
            </button></td>
            <td>{{ sizeText(entry.size) }}</td>
            <td><time v-if="entry.updated_at" :datetime="entry.updated_at">{{ dateText(entry.updated_at) }}</time><template v-else>—</template></td>
          </tr>
        </tbody>
      </table>
      <p v-else class="runner-file-status">此目录为空。</p>
      <VBtn v-if="directory.next" variant="text" type="button" :disabled="unavailable" @click="browse(directory.path, directory.next)">加载更多</VBtn>
    </div>
  </section>
</template>

<style scoped>
.runner-files { height: 100%; overflow: auto; overscroll-behavior: contain; scrollbar-gutter: stable;
  width: var(--chat-column); margin-inline: auto; padding: var(--chat-space) var(--chat-inset) calc(2 * var(--chat-space)); }
.runner-files-toolbar { position: sticky; z-index: 1; top: 0; display: flex; flex-wrap: wrap; align-items: center;
  min-width: 0; gap: var(--chat-space); padding: var(--chat-space); background: var(--md-surface-container); border-radius: var(--md-shape-md); }
.runner-file-path { display: flex; flex: 1 1 11em; align-items: center; gap: .25em; min-width: 0; overflow-x: auto; white-space: nowrap; }
.runner-file-path button { flex: none; font: inherit; min-height: var(--chat-control); border: 0; padding: 0 .35em; background: transparent; color: var(--md-primary); }
.runner-file-path [aria-current] { color: var(--md-on-surface); padding-inline: .35em; }
.runner-path-divider { display: flex; flex: none; color: var(--md-on-surface-variant); }
.runner-file-status { padding: var(--chat-space); overflow-wrap: anywhere; color: var(--md-on-surface-variant); }
.runner-file-error { display: flex; align-items: center; gap: var(--chat-space); }
.runner-file-list { margin-block-start: var(--chat-space); }
.runner-file-list table { width: 100%; border-collapse: collapse; table-layout: fixed; font-size: var(--md-type-body-medium); }
.runner-file-list :is(th, td) { text-align: start; padding: 0 var(--chat-space); border-bottom: 1px solid var(--md-outline-variant); }
.runner-file-list th { height: var(--chat-control); color: var(--md-on-surface-variant); font-weight: 500; }
.runner-file-list th:nth-child(2) { width: 7em; }
.runner-file-list th:nth-child(3) { width: 13em; }
.runner-file-list td:not(:first-child) { color: var(--md-on-surface-variant); }
.runner-file-list td:first-child { padding: 0; }
.runner-file-list tbody tr:hover { background: var(--hover); }
.runner-file-list td button { display: flex; align-items: center; width: 100%; gap: var(--chat-space); min-height: var(--chat-control);
  padding: 0 var(--chat-space); text-align: start; font: inherit; background: transparent; color: inherit; border: 0; }
.runner-file-list td button span:last-child { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.runner-file-list td button:focus-visible, .runner-file-path button:focus-visible { outline: 2px solid var(--md-primary); outline-offset: -2px; }
.runner-entry-icon { flex: none; display: flex; color: var(--md-on-surface-variant); }
.runner-entry-directory .runner-entry-icon { color: var(--md-primary); }
.runner-file-preview { margin-block-start: var(--chat-space); }
.runner-file-preview header { display: flex; align-items: center; gap: var(--chat-space); padding-block: var(--chat-space); }
.runner-file-preview h2 { min-width: 0; font-size: var(--md-type-title-medium); overflow-wrap: anywhere; }
.runner-file-preview pre { margin: 0; padding: calc(2 * var(--chat-space)); overflow: auto; border-radius: var(--md-shape-sm); background: var(--md-surface-container-low); }
@media (max-width: 700px) {
  .runner-files { padding-inline: 0; scrollbar-gutter: auto; }
  .runner-file-list thead { position: absolute; width: 1px; height: 1px; clip-path: inset(50%); overflow: hidden; }
  .runner-file-list tbody tr { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; border-bottom: 1px solid var(--md-outline-variant); padding-block: 0.15em 0.45em; }
  .runner-file-list tbody td { min-width: 0; border: none; }
  .runner-file-list tbody td:nth-child(3) { grid-column: 1 / -1; padding-inline-start: calc(2 * var(--chat-space) + 18px); font-size: var(--md-type-body-small); }
  .runner-file-list td button span:last-child { white-space: normal; overflow-wrap: anywhere; }
  .runner-file-preview header { flex-wrap: wrap; }
}
</style>
