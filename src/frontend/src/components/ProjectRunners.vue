<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { VBtn } from "vuetify/components";
import RequestLoading from "./RequestLoading.vue";
import RunnerProjectDialog from "./RunnerProjectDialog.vue";
import { sharedApi } from "../utils/prefs.ts";
import type { RunnerConversationTarget, RunnerConversationView, RunnerDevice, RunnerProjectAction } from "../api/types.ts";

const props = defineProps<{ revision: number; selected?: RunnerConversationTarget | null; picking: boolean }>();
const emit = defineEmits<{
  select: [target: RunnerConversationTarget]; manage: [task: RunnerProjectAction];
  closePicker: []; created: [view: RunnerConversationView, task: RunnerProjectAction];
}>();
const devices = shallowRef<RunnerDevice[] | null>(null);
const failed = shallowRef(false);
const retry = shallowRef(0);
const dateFormat = new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "short" });

function supportsConversation(agentId: string): boolean {
  return agentId === "omp" || agentId === "codex";
}

// 目录不公开本机路径；同名项用已公开的短标识区分，前缀冲突才展示完整标识。
function displayNames(items: { id: string; name: string }[]): Map<string, string> {
  const counts = new Map<string, number>();
  const prefixes = new Map<string, number>();
  for (const { id, name } of items) {
    counts.set(name, (counts.get(name) ?? 0) + 1);
    const prefix = id.slice(0, 8);
    prefixes.set(prefix, (prefixes.get(prefix) ?? 0) + 1);
  }
  return new Map(items.map(({ id, name }) => {
    const prefix = id.slice(0, 8);
    return [id, counts.get(name) === 1 ? name : `${name} · ${prefixes.get(prefix) === 1 ? prefix : id}`];
  }));
}

const picker = computed(() => {
  const catalog = devices.value ?? [];
  const runnerNames = displayNames(catalog);
  const groups = catalog.flatMap((device) => (device.agents ?? []).flatMap((agent) => {
    if (!supportsConversation(agent.id) || agent.status !== "ready" || agent.workspaces.length === 0) return [];
    const runnerName = runnerNames.get(device.id) ?? device.name;
    const workspaceNames = displayNames(agent.workspaces);
    return [{
      key: JSON.stringify([device.id, agent.id]), title: `${runnerName} / ${agent.name}`,
      targets: agent.workspaces.map((workspace) => {
        const workspaceName = workspaceNames.get(workspace.id) ?? workspace.name;
        return {
          action: "create" as const, runner_id: device.id, runnerName, agent_id: agent.id, agentName: agent.name,
          workspace_id: workspace.id, workspaceName,
          recentTitle: workspaceName !== workspace.name ? workspace.sessions?.[0]?.title?.trim() : undefined,
        };
      }),
    }];
  }));
  return { groups, initial: props.selected, failed: failed.value, loading: devices.value === null,
    empty: devices.value?.length === 0 ? "暂无在线工作机。请先连接 Runner。" : "没有可用的工作区。请在左栏展开工作机和 Agent，添加或共享工作区。" };
});

function sessionTime(value: string): string {
  const time = Date.parse(value);
  return Number.isFinite(time) ? dateFormat.format(time) : value;
}

function isSelected(runnerId: string, agentId: string, workspaceId: string, sessionId: string): boolean {
  const target = props.selected;
  return target?.runner_id === runnerId && target.agent_id === agentId
    && target.workspace_id === workspaceId && target.session_id === sessionId;
}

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
    <VBtn v-if="devices !== null && !failed" type="button" size="small" variant="text" @click="retry++">刷新设备</VBtn>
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
      <div class="runner-catalog">
        <p v-if="device.agents == null" class="catalog-note">暂无可显示的 Agent 列表</p>
        <p v-else-if="device.agents.length === 0" class="catalog-note">设备未发现受支持的 Agent</p>
        <template v-else>
          <details v-for="agent in device.agents" :key="agent.id" class="runner-agent">
            <summary>{{ agent.name }}</summary>
            <VBtn v-if="device.workspace_management && supportsConversation(agent.id) && agent.status !== 'unavailable'"
              type="button" variant="text" size="small" @click="emit('manage', {
                action: 'add_workspace', runner_id: device.id, runnerName: device.name, agent_id: agent.id, agentName: agent.name,
              })">添加工作区</VBtn>
            <p v-if="agent.status === 'not_shared'" class="catalog-note">暂无共享的工作区</p>
            <p v-else-if="agent.status === 'unavailable'" class="catalog-note">暂时无法读取工作区列表</p>
            <template v-else-if="agent.status === 'ready'">
              <p v-if="agent.workspaces.length === 0" class="catalog-note">暂无共享的工作区</p>
              <template v-else>
                <details v-for="workspace in agent.workspaces" :key="workspace.id" class="runner-workspace">
                  <summary>{{ workspace.name }}</summary>
                  <div v-if="supportsConversation(agent.id)" class="workspace-actions">
                    <VBtn type="button" variant="text" size="small" @click="emit('manage', {
                      action: 'create', runner_id: device.id, runnerName: device.name, agent_id: agent.id, agentName: agent.name,
                      workspace_id: workspace.id, workspaceName: workspace.name,
                    })">新建会话</VBtn>
                    <VBtn v-if="device.workspace_management" type="button" variant="text" size="small" @click="emit('manage', {
                      action: 'remove_workspace', runner_id: device.id, runnerName: device.name, agent_id: agent.id, agentName: agent.name,
                      workspace_id: workspace.id, workspaceName: workspace.name,
                    })">移除</VBtn>
                  </div>
                  <p v-if="workspace.sessions === null" class="catalog-note">暂时无法读取此工作区的会话</p>
                  <p v-else-if="workspace.sessions.length === 0" class="catalog-note">暂无已保存的会话</p>
                  <ul v-else class="runner-sessions" aria-label="已保存的会话">
                    <li v-for="session in workspace.sessions" :key="session.id">
                      <button type="button" class="runner-session"
                        :aria-current="isSelected(device.id, agent.id, workspace.id, session.id) ? 'true' : undefined"
                        @click="emit('select', {
                          runner_id: device.id, agent_id: agent.id, workspace_id: workspace.id, session_id: session.id,
                          title: session.title?.trim() || '未命名会话', runnerName: device.name,
                          agentName: agent.name, workspaceName: workspace.name,
                        })">
                        {{ session.title?.trim() || '未命名会话' }}
                        <time v-if="session.updated_at" :datetime="session.updated_at" class="session-time">
                          更新于 {{ sessionTime(session.updated_at) }}
                        </time>
                      </button>
                    </li>
                  </ul>
                </details>
              </template>
            </template>
          </details>
        </template>
      </div>
    </details>
  </section>
  <RunnerProjectDialog v-if="props.picking" :picker="picker" @retry="retry++"
    @close="emit('closePicker')" @done="(view, task) => emit('created', view, task)" />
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
.runner-device summary:hover,
.runner-device[open] > summary,
.runner-agent[open] > summary,
.runner-workspace[open] > summary { background: var(--hover); }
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
.runner-catalog { padding-inline: var(--chat-space); }
.runner-agent + .runner-agent,
.runner-workspace + .runner-workspace { margin-top: calc(var(--chat-space) / 2); }
.runner-workspace { margin-inline-start: var(--chat-space); }
.workspace-actions { display: flex; flex-wrap: wrap; gap: calc(var(--chat-space) / 4); }
.catalog-note, .runner-sessions {
  margin: 0;
  padding-block: calc(var(--chat-space) / 2);
  font-size: var(--md-type-body-medium);
  overflow-wrap: anywhere;
}
.catalog-note { padding-inline: var(--chat-space); }
.runner-sessions { list-style: none; padding-inline: var(--chat-space) 0; }
.runner-sessions li + li { margin-top: calc(var(--chat-space) / 2); }
.runner-session {
  display: block;
  text-align: start;
  width: 100%;
  min-height: var(--chat-control);
  padding-inline: var(--chat-space);
  border-radius: var(--md-shape-sm);
  overflow-wrap: anywhere;
}
.runner-session:hover, .runner-session[aria-current="true"] { background: var(--hover); }
.runner-session:focus-visible { outline: 2px solid var(--md-primary); outline-offset: -2px; }
.catalog-note, .session-time { color: var(--md-on-surface-variant); }
.session-time { display: block; }
</style>
