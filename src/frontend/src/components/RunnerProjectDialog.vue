<script setup lang="ts">
import { computed, onMounted, onScopeDispose, shallowRef, useTemplateRef } from "vue";
import { VBtn } from "vuetify/components";
import type { RunnerConversationRequest, RunnerConversationView, RunnerDirectory, RunnerProjectAction } from "../api/types.ts";
import { useRunnerControl } from "../composables/useRunnerControl.ts";
import ModalShell from "./ModalShell.vue";
import RunnerAuthorization from "./RunnerAuthorization.vue";

const { task } = defineProps<{ task: RunnerProjectAction }>();
const emit = defineEmits<{ close: []; done: [view: RunnerConversationView] }>();
const control = useRunnerControl();
const title = { add_workspace: "添加工作区", remove_workspace: "移除工作区", create: "新建本机会话" }[task.action];
const authorized = computed(() => control.authorized(task.runner_id));
const pending = computed(() => control.pending(task.runner_id));
const ownPending = computed(() => {
  const request = pending.value?.request;
  if (request?.action === "browse") return task.action === "add_workspace" ? request : undefined;
  if (!request || request.action !== task.action || request.agent_id !== task.agent_id) return;
  if (request.action === "add_workspace" || "workspace_id" in task && request.workspace_id === task.workspace_id) return request;
});
const requestInView = shallowRef<RunnerConversationRequest>();
const directory = shallowRef<RunnerDirectory>();
const failedBrowse = shallowRef<Extract<RunnerConversationRequest, { action: "browse" }>>();
const error = shallowRef("");
let active = true;
const directoryList = useTemplateRef<HTMLUListElement>("directoryList");
onScopeDispose(() => { active = false; });

async function run(request: RunnerConversationRequest): Promise<void> {
  if (!active || !authorized.value || requestInView.value) return;
  requestInView.value = request;
  error.value = "";
  try {
    const result = await control.run(task.runner_id, request);
    if (!active) return;
    if (request.action !== "browse") {
      emit("done", result);
      return;
    }
    const page = result.directory;
    if (!page) throw new Error("Runner 未返回目录列表。");
    failedBrowse.value = undefined;
    if (request.before && page.id === directory.value?.id) {
      const seen = new Set(directory.value.entries.map(({ id }) => id));
      directory.value = { ...page, entries: [...directory.value.entries, ...page.entries.filter(({ id }) => !seen.has(id))] };
    } else {
      directory.value = page;
      if (directoryList.value) directoryList.value.scrollTop = 0;
    }
  } catch (cause) {
    if (!active) return;
    if (request.action === "browse") failedBrowse.value = request;
    error.value = (cause as Error).message;
  } finally {
    requestInView.value = undefined;
  }
}

function browse(id?: string, before?: string): void {
  if (!pending.value) void run({ action: "browse", ...(id ? { directory: id } : {}), ...(before ? { before } : {}) });
}

function confirm(): void {
  if (ownPending.value) {
    void run(ownPending.value);
  } else if (!pending.value) {
    if (task.action === "add_workspace") {
      if (directory.value && directory.value.id !== "roots") {
        void run({ action: task.action, agent_id: task.agent_id, directory: directory.value.id });
      }
    } else {
      void run({ action: task.action, agent_id: task.agent_id, workspace_id: task.workspace_id });
    }
  }
}

function start(): void {
  if (!authorized.value) return;
  if (ownPending.value) void run(ownPending.value);
  else if (task.action === "add_workspace" && !directory.value) browse();
}

function authorize(key: string): void {
  control.authorize(task.runner_id, key);
  error.value = "";
  start();
}

onMounted(start);
</script>

<template>
  <ModalShell :title="title" @close="emit('close')">
    <div class="runner-project-body">
      <p class="runner-project-meta">{{ task.runnerName }} · {{ task.agentName }}<template v-if="'workspaceName' in task"> · {{ task.workspaceName }}</template></p>
      <p v-if="error" class="runner-project-error" role="alert">{{ error }}</p>
      <p v-if="!control.transportReady()" class="runner-project-error" role="status">会话控制需要 HTTPS（或本机回环地址），且 API 必须与网页同源。</p>
      <RunnerAuthorization v-else-if="!authorized" submit-label="授权设备" @authorize="authorize" />
      <template v-else>
        <p v-if="requestInView || pending?.promise" class="runner-project-meta" role="status">
          {{ requestInView?.action === 'browse' ? '正在读取 Runner 目录…' : '正在等待 Runner 完成请求…' }}
        </p>
        <p v-else-if="pending && !ownPending" role="status">设备还有一项请求需要继续等待，请返回原操作。</p>
        <p v-if="task.action === 'remove_workspace'">从 {{ task.agentName }} 的项目列表中移除此工作区。不会删除设备上的目录、文件或原生会话。</p>
        <p v-else-if="task.action === 'create'">在此工作区新建原生会话，不会发送消息。</p>
        <template v-else>
          <p v-if="!directory && !requestInView && !pending && !failedBrowse">请读取设备允许浏览的目录。</p>
          <VBtn v-if="!directory && !requestInView && !pending && !failedBrowse" type="button" variant="tonal" @click="browse()">读取目录</VBtn>
          <template v-if="directory">
            <h3 class="runner-directory-name">{{ directory.name }}</h3>
            <VBtn v-if="directory.parent" type="button" variant="text" :disabled="!!requestInView || !!pending" @click="browse(directory.parent)">返回上一级</VBtn>
            <p v-if="!directory.entries.length" class="runner-project-meta">没有可浏览的子目录。</p>
            <ul v-else ref="directoryList" class="runner-directories" aria-label="子目录">
              <li v-for="entry in directory.entries" :key="entry.id">
                <button type="button" class="runner-directory" :disabled="!!requestInView || !!pending" @click="browse(entry.id)">{{ entry.name }}</button>
              </li>
            </ul>
            <VBtn v-if="directory.next" type="button" variant="text" :disabled="!!requestInView || !!pending" @click="browse(directory.id, directory.next)">加载更多目录</VBtn>
          </template>
          <VBtn v-if="failedBrowse && !pending" type="button" variant="text" :disabled="!!requestInView" @click="run(failedBrowse)">重试读取目录</VBtn>
        </template>
      </template>
    </div>
    <template #actions>
      <VBtn type="button" variant="text" @click="emit('close')">{{ requestInView || pending ? '关闭' : '取消' }}</VBtn>
      <VBtn v-if="authorized && (ownPending || task.action !== 'add_workspace' || directory && directory.id !== 'roots')"
        type="button" variant="flat" :color="task.action === 'remove_workspace' ? 'error' : 'primary'"
        :loading="!!requestInView && requestInView.action !== 'browse'" :disabled="!!requestInView || !!pending && (!ownPending || !!pending.promise)" @click="confirm">
        {{ ownPending && !pending?.promise ? '继续等待结果' : task.action === 'add_workspace' ? '添加此目录' : title }}
      </VBtn>
    </template>
  </ModalShell>
</template>

<style scoped>
.runner-project-body { display: grid; gap: calc(var(--chat-space) / 2); overflow-wrap: anywhere; }
.runner-project-body > .v-btn { justify-self: start; }
.runner-project-meta { color: var(--md-on-surface-variant); }
.runner-project-error { color: var(--md-error); }
.runner-directory-name { font-size: var(--md-type-title-small); }
.runner-directories { list-style: none; margin: 0; padding: 0; max-height: 40dvh; overflow: auto; overscroll-behavior: contain; }
.runner-directory { width: 100%; min-height: var(--chat-control); padding-inline: var(--chat-space); border-radius: var(--md-shape-sm); text-align: start; overflow-wrap: anywhere; }
.runner-directory:not(:disabled):hover { background: var(--hover); }
.runner-directory:focus-visible { outline: 2px solid var(--md-primary); outline-offset: -2px; }
.runner-directory:disabled { opacity: .6; }
</style>
