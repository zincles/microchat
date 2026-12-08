<script setup lang="ts">
import { computed, onMounted, onScopeDispose, shallowRef, useTemplateRef } from "vue";
import { VBtn, VTextField } from "vuetify/components";
import type { RunnerConversationRequest, RunnerConversationView, RunnerDirectory, RunnerProjectAction } from "../api/types.ts";
import { useRunnerControl } from "../composables/useRunnerControl.ts";
import ModalShell from "./ModalShell.vue";
import RequestLoading from "./RequestLoading.vue";

type CreateTarget = RunnerProjectAction & { action: "create" };
type WorkspaceAddress = Pick<CreateTarget, "runner_id" | "agent_id" | "workspace_id">;
const props = defineProps<{
  task?: RunnerProjectAction;
  picker?: {
    groups: { key: string; title: string; targets: (CreateTarget & { recentTitle?: string })[] }[];
    initial?: WorkspaceAddress | null;
    loading: boolean;
    failed: boolean;
    empty: string;
  };
}>();
const emit = defineEmits<{ close: []; done: [view: RunnerConversationView, task: RunnerProjectAction]; retry: [] }>();
const control = useRunnerControl();
function workspaceKey(target: WorkspaceAddress): string {
  return JSON.stringify([target.runner_id, target.agent_id, target.workspace_id]);
}
const chosenKey = shallowRef(props.picker?.initial ? workspaceKey(props.picker.initial) : "");
const task = computed(() => {
  if (!props.picker) return props.task;
  if (!chosenKey.value || props.picker.failed) return;
  for (const group of props.picker.groups) {
    const target = group.targets.find((item) => workspaceKey(item) === chosenKey.value);
    if (target) return target;
  }
});
const titles = { add_workspace: "添加工作区", remove_workspace: "移除工作区", create: "新建本机会话", rename: "重命名本机会话", delete: "删除本机会话" };
const titleDraft = shallowRef(props.task?.action === "rename" ? props.task.title : "");
const destructive = computed(() => task.value?.action === "delete" || task.value?.action === "remove_workspace");
const title = computed(() => props.picker ? "新建项目会话" : task.value && titles[task.value.action]);
const pending = computed(() => task.value && control.pending(task.value.runner_id));
const ownPending = computed(() => {
  const target = task.value;
  if (!target) return;
  const request = pending.value?.request;
  if (request?.action === "browse") return target.action === "add_workspace" ? request : undefined;
  if (!request || request.action === "refresh_catalog" || request.action !== target.action || request.agent_id !== target.agent_id) return;
  if (request.action === "add_workspace") return request;
  if (!("workspace_id" in target) || request.workspace_id !== target.workspace_id) return;
  if ("session_id" in target && (!("session_id" in request) || request.session_id !== target.session_id)) return;
  return request;
});
const requestInView = shallowRef<RunnerConversationRequest>();
const requestTarget = shallowRef<RunnerProjectAction>();
const shownTarget = computed(() => requestTarget.value ?? task.value);
const directory = shallowRef<RunnerDirectory>();
const failedBrowse = shallowRef<Extract<RunnerConversationRequest, { action: "browse" }>>();
const error = shallowRef("");
let active = true;
const directoryList = useTemplateRef<HTMLUListElement>("directoryList");
onScopeDispose(() => { active = false; });

async function run(request: RunnerConversationRequest): Promise<void> {
  const target = task.value;
  if (!active || !target || requestInView.value) return;
  requestTarget.value = target;
  requestInView.value = request;
  error.value = "";
  try {
    const result = await control.run(target.runner_id, request);
    if (!active) return;
    if (request.action !== "browse") {
      emit("done", result, target);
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
    requestTarget.value = undefined;
  }
}

function browse(id?: string, before?: string): void {
  if (!pending.value) void run({ action: "browse", ...(id ? { directory: id } : {}), ...(before ? { before } : {}) });
}

function confirm(): void {
  const target = task.value;
  if (!target) return;
  if (ownPending.value) {
    void run(ownPending.value);
  } else if (!pending.value) {
    if (target.action === "add_workspace") {
      if (directory.value && directory.value.id !== "roots") {
        void run({ action: target.action, agent_id: target.agent_id, directory: directory.value.id });
      }
    } else if (target.action === "rename" || target.action === "delete") {
      const address = { agent_id: target.agent_id, workspace_id: target.workspace_id, session_id: target.session_id };
      if (target.action === "delete") void run({ ...address, action: "delete" });
      else if (titleDraft.value.trim()) void run({ ...address, action: "rename", title: titleDraft.value.trim() });
    } else if (target.action === "create" || target.action === "remove_workspace") {
      void run({ action: target.action, agent_id: target.agent_id, workspace_id: target.workspace_id });
    }
  }
}

function start(): void {
  if (props.picker) return;
  if (ownPending.value) void run(ownPending.value);
  else if (task.value?.action === "add_workspace" && !directory.value) browse();
}

onMounted(start);
</script>

<template>
  <ModalShell :title="title" @close="emit('close')">
    <div class="runner-project-body">
      <template v-if="picker">
        <div v-if="picker.failed" role="alert">
          读取工作机列表失败。<VBtn type="button" size="small" variant="text" @click="emit('retry')">重试</VBtn>
        </div>
        <RequestLoading v-else-if="picker.loading" label="正在读取工作机" />
        <p v-else-if="!picker.groups.length" class="runner-project-meta" role="status">{{ picker.empty }}</p>
        <fieldset v-else class="runner-workspace-choices" :disabled="!!requestInView || !!ownPending && !!pending?.promise">
          <legend>选择会话所在的工作区</legend>
          <section v-for="group in picker.groups" :key="group.key" class="runner-workspace-group">
            <h3>{{ group.title }}</h3>
            <label v-for="choice in group.targets" :key="choice.workspace_id" class="runner-workspace-choice">
              <input type="radio" name="runner-workspace-choice" :checked="chosenKey === workspaceKey(choice)"
                :aria-label="`${group.title} / ${choice.workspaceName}`" @change="chosenKey = workspaceKey(choice); error = ''" />
              <span>{{ choice.workspaceName }}<small v-if="choice.recentTitle" class="runner-workspace-hint">最近会话：{{ choice.recentTitle }}</small></span>
            </label>
          </section>
        </fieldset>
      </template>
      <p v-else-if="task" class="runner-project-meta">{{ task.runnerName }} · {{ task.agentName }}<template v-if="'workspaceName' in task"> · {{ task.workspaceName }}</template></p>
      <p v-if="error" class="runner-project-error" role="alert">{{ error }}</p>
      <p v-if="requestInView || pending?.promise" class="runner-project-meta" role="status">
        {{ requestInView?.action === 'browse' ? '正在读取 Runner 目录…' : '正在等待 Runner 完成请求…' }}
      </p>
      <p v-else-if="pending && !ownPending" role="status">设备还有一项请求需要继续等待，请返回原操作。</p>
      <p v-if="task?.action === 'remove_workspace'">从 {{ task.agentName }} 的项目列表中移除此工作区。不会删除设备上的目录、文件或原生会话。</p>
      <p v-else-if="task?.action === 'delete'">永久删除工作机上的会话「{{ task.title }}」及其历史记录。此操作无法撤销，不会删除工作区。</p>
      <form v-else-if="task?.action === 'rename'" id="runner-rename-form" @submit.prevent="confirm">
        <VTextField v-model="titleDraft" label="会话名称" density="compact" variant="outlined" hide-details :readonly="!!pending" />
      </form>
      <p v-else-if="task?.action === 'create' && !picker">在此工作区新建原生会话，不会发送消息。</p>
      <template v-else-if="task?.action === 'add_workspace'">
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
    </div>
    <template #actions>
      <div class="runner-project-footer">
        <p v-if="picker" class="runner-project-meta runner-picked-target" role="status">
          {{ shownTarget && 'workspaceName' in shownTarget
            ? `目标：${shownTarget.runnerName} / ${shownTarget.agentName} / ${shownTarget.workspaceName}` : '尚未选择工作区' }}
        </p>
        <div class="runner-project-buttons">
          <VBtn type="button" variant="text" @click="emit('close')">{{ requestInView || pending ? '关闭' : '取消' }}</VBtn>
          <VBtn v-if="picker || ownPending || task?.action !== 'add_workspace' || directory && directory.id !== 'roots'"
            type="button" variant="flat" :color="destructive ? 'error' : 'primary'"
            :loading="!!requestInView && requestInView.action !== 'browse'"
            :disabled="!task || !!requestInView || !!pending && (!ownPending || !!pending.promise) || task.action === 'rename' && !ownPending && !titleDraft.trim()" @click="confirm">
            <template v-if="ownPending">{{ pending?.id ? '继续等待结果' : '恢复受理回执' }}</template>
            <template v-else>{{ picker ? '创建会话' : task?.action === 'add_workspace' ? '添加此目录' : task?.action === 'rename' ? '保存名称' : title }}</template>
          </VBtn>
        </div>
      </div>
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
.runner-workspace-choices { min-inline-size: 0; border: 0; }
.runner-workspace-group { margin-block-start: var(--chat-space); }
.runner-workspace-group h3 { font-size: var(--md-type-title-small); color: var(--md-on-surface-variant); }
.runner-workspace-choice { display: flex; align-items: center; gap: var(--chat-space); min-height: max(48px, var(--chat-control)); padding: 0.35em var(--chat-space); border-radius: var(--md-shape-sm); cursor: pointer; }
.runner-workspace-choice input { flex: none; }
.runner-workspace-hint { display: block; color: var(--md-on-surface-variant); font-size: var(--md-type-label-small); }
.runner-workspace-choice:hover { background: var(--hover); }
.runner-workspace-choice:has(:checked) { background: var(--md-secondary-container); color: var(--md-on-secondary-container); }
.runner-workspace-choice:has(:focus-visible) { outline: 2px solid var(--md-primary); outline-offset: -2px; }
.runner-project-footer { display: grid; gap: calc(var(--chat-space) / 2); width: 100%; min-width: 0; }
.runner-picked-target { overflow-wrap: anywhere; }
.runner-project-buttons { display: flex; justify-content: flex-end; flex-wrap: wrap; gap: 0.4em; }
</style>
