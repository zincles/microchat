<script setup lang="ts">
import { computed, shallowReactive, shallowRef, watch } from "vue";
import { VBtn, VListItem } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import { useRunnerControl } from "../composables/useRunnerControl.ts";
import ModalShell from "./ModalShell.vue";
import RequestLoading from "./RequestLoading.vue";
import RunnerProjectDialog from "./RunnerProjectDialog.vue";
import RunnerTreeMenu from "./RunnerTreeMenu.vue";
import SidebarTitle from "./SidebarTitle.vue";
import { sharedApi } from "../utils/prefs.ts";
import type { RunnerConversationTarget, RunnerConversationView, RunnerDevice, RunnerProjectAction } from "../api/types.ts";

const props = defineProps<{ active: boolean; collapsed: boolean; revision: number; selected?: RunnerConversationTarget | null; picking: boolean }>();
const emit = defineEmits<{
  select: [target: RunnerConversationTarget]; manage: [task: RunnerProjectAction];
  closePicker: []; created: [view: RunnerConversationView, task: RunnerProjectAction];
  availability: [online: boolean | null];
}>();
const devices = shallowRef<RunnerDevice[] | null>(null);
const failed = shallowRef(false);
const retry = shallowRef(0);
const refreshError = shallowRef("");
const control = useRunnerControl();
const expanded = shallowReactive(new Set<string>());
type Agent = NonNullable<RunnerDevice["agents"]>[number];
type Workspace = NonNullable<Agent["workspaces"]>[number];
type Session = NonNullable<Workspace["sessions"]>[number];
const details = shallowRef<{ device: RunnerDevice; agent?: Agent }>();
const agentStatus = { ready: "可用", not_shared: "暂无共享工作区", unavailable: "暂时无法读取工作区" };

function nodeKey(...ids: string[]): string { return JSON.stringify(ids); }
function toggle(...ids: string[]): void {
  const key = nodeKey(...ids);
  if (!expanded.delete(key)) expanded.add(key);
}
function canAdd(device: RunnerDevice, agent: Agent): boolean {
  return !!device.workspace_management && supportsConversation(agent.id) && agent.status !== "unavailable";
}
function agentAddress(device: RunnerDevice, agent: Agent) {
  return { runner_id: device.id, runnerName: device.name, agent_id: agent.id, agentName: agent.name };
}
function sessionTarget(device: RunnerDevice, agent: Agent, workspace: Workspace, session: Session): RunnerConversationTarget {
  return { ...agentAddress(device, agent), workspace_id: workspace.id, workspaceName: workspace.name,
    session_id: session.id, title: session.title?.trim() || "未命名会话" };
}
function manageWorkspace(action: "create" | "remove_workspace", device: RunnerDevice, agent: Agent, workspace: Workspace): void {
  emit("manage", { action, ...agentAddress(device, agent), workspace_id: workspace.id, workspaceName: workspace.name });
}
function manageSession(action: "rename" | "delete", device: RunnerDevice, agent: Agent, workspace: Workspace, session: Session): void {
  emit("manage", { action, ...sessionTarget(device, agent, workspace, session) });
}
function refreshJob(id: string) {
  const job = control.pending(id);
  return job?.request.action === "refresh_catalog" ? job : undefined;
}
async function refreshDevice(device: RunnerDevice): Promise<void> {
  refreshError.value = "";
  try {
    await control.run(device.id, { action: "refresh_catalog" });
  } catch (error) {
    refreshError.value = `${device.name}：${(error as Error).message}`;
  }
}
watch(() => props.active, (active) => {
  if (!active) details.value = undefined;
});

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

function isSelected(runnerId: string, agentId: string, workspaceId: string, sessionId: string): boolean {
  const target = props.selected;
  return target?.runner_id === runnerId && target.agent_id === agentId
    && target.workspace_id === workspaceId && target.session_id === sessionId;
}

watch([() => props.active, () => props.revision, retry], async ([active], previous, onCleanup) => {
  // 初次打开网页取一次；离开项目页后只在下次进入时重新取目录。
  if (!active && previous?.length) return;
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
watch([devices, failed], ([snapshot, error]) => emit("availability", !error && snapshot ? snapshot.length > 0 : null));
</script>

<template>
  <Transition name="mode-pane">
  <section v-show="active" id="project-runners" class="sidebar-history" aria-label="Runner 设备" :inert="!active">
    <p v-if="refreshError" class="catalog-note text-error" role="alert">{{ refreshError }}</p>
    <RequestLoading v-if="devices === null && !failed" label="正在读取设备" />
    <div v-if="failed" class="empty" role="status">
      设备列表读取失败
      <VBtn type="button" size="small" variant="text" @click="retry++">重试</VBtn>
    </div>
    <div v-else-if="devices?.length === 0" class="empty" role="status">暂无在线设备</div>
    <div v-for="device in devices ?? []" :key="device.id" class="runner-node">
      <div class="runner-row" :class="{ highlighted: expanded.has(nodeKey(device.id)) }">
        <button type="button" class="runner-row-title" :title="device.name" :aria-expanded="expanded.has(nodeKey(device.id))" @click="toggle(device.id)">
          <span class="runner-chevron" aria-hidden="true" v-html="ICONS.chevronRight" /><SidebarTitle :text="device.name" />
        </button>
        <button type="button" class="icon-btn runner-row-action" :title="refreshJob(device.id) && !refreshJob(device.id)?.promise ? '继续等待目录刷新' : '刷新工作机'"
          :aria-label="`刷新工作机：${device.name}`" :aria-busy="!!refreshJob(device.id)?.promise" :disabled="!!control.pending(device.id) && !refreshJob(device.id) || !!refreshJob(device.id)?.promise"
          @click="refreshDevice(device)" v-html="ICONS.refresh" />
        <button type="button" class="icon-btn runner-row-action" title="工作机详情" :aria-label="`工作机详情：${device.name}`"
          @click="details = { device }" v-html="ICONS.info" />
      </div>
      <div v-if="expanded.has(nodeKey(device.id))" class="runner-children">
        <p v-if="!device.agents?.length" class="catalog-note">{{ device.agents == null ? '暂无 Agent 列表' : '未发现受支持的 Agent' }}</p>
        <div v-for="agent in device.agents ?? []" :key="agent.id" class="runner-node">
          <div class="runner-row" :class="{ highlighted: expanded.has(nodeKey(device.id, agent.id)) }">
            <button type="button" class="runner-row-title" :title="agent.name" :aria-expanded="expanded.has(nodeKey(device.id, agent.id))" @click="toggle(device.id, agent.id)">
              <span class="runner-chevron" aria-hidden="true" v-html="ICONS.chevronRight" /><SidebarTitle :text="agent.name" />
            </button>
            <button v-if="canAdd(device, agent)" type="button" class="icon-btn runner-row-action" title="添加工作区" :aria-label="`添加工作区：${device.name} / ${agent.name}`"
              @click="emit('manage', { action: 'add_workspace', ...agentAddress(device, agent) })" v-html="ICONS.plus" />
            <RunnerTreeMenu v-if="active && !collapsed" label="Agent 选项" :name="`${device.name} / ${agent.name}`">
              <VListItem role="menuitem" title="Agent 详情" @click="details = { device, agent }" />
            </RunnerTreeMenu>
          </div>
          <div v-if="expanded.has(nodeKey(device.id, agent.id))" class="runner-children">
            <p v-if="agent.status !== 'ready' || !agent.workspaces.length" class="catalog-note">{{ agent.status === 'unavailable' ? agentStatus.unavailable : agentStatus.not_shared }}</p>
            <template v-if="agent.status === 'ready'">
              <div v-for="workspace in agent.workspaces" :key="workspace.id" class="runner-node">
                <div class="runner-row" :class="{ highlighted: expanded.has(nodeKey(device.id, agent.id, workspace.id)) }">
                  <button type="button" class="runner-row-title" :title="workspace.name" :aria-expanded="expanded.has(nodeKey(device.id, agent.id, workspace.id))"
                    @click="toggle(device.id, agent.id, workspace.id)">
                    <span class="runner-chevron" aria-hidden="true" v-html="ICONS.chevronRight" /><SidebarTitle :text="workspace.name" />
                  </button>
                  <RunnerTreeMenu v-if="active && !collapsed && supportsConversation(agent.id)" label="工作区选项" :name="workspace.name">
                    <VListItem role="menuitem" title="新建会话" @click="manageWorkspace('create', device, agent, workspace)" />
                    <VListItem v-if="device.workspace_management" role="menuitem" title="移除工作区" class="text-error"
                      @click="manageWorkspace('remove_workspace', device, agent, workspace)" />
                  </RunnerTreeMenu>
                </div>
                <div v-if="expanded.has(nodeKey(device.id, agent.id, workspace.id))" class="runner-children">
                  <p v-if="!workspace.sessions?.length" class="catalog-note">{{ workspace.sessions === null ? '无法读取会话' : '暂无会话' }}</p>
                  <ul v-else class="runner-sessions" aria-label="已保存的会话">
                    <li v-for="session in workspace.sessions" :key="session.id" class="runner-row"
                      :class="{ selected: isSelected(device.id, agent.id, workspace.id, session.id) }">
                      <button type="button" class="runner-row-title runner-session" :title="session.title?.trim() || '未命名会话'"
                        :aria-current="isSelected(device.id, agent.id, workspace.id, session.id) ? 'true' : undefined"
                        @click="emit('select', sessionTarget(device, agent, workspace, session))">
                        <SidebarTitle :text="session.title?.trim() || '未命名会话'"
                          :moving="active && !collapsed && isSelected(device.id, agent.id, workspace.id, session.id)" />
                      </button>
                      <RunnerTreeMenu v-if="active && !collapsed && supportsConversation(agent.id)" label="会话选项" :name="session.title?.trim() || '未命名会话'">
                        <VListItem role="menuitem" title="重命名" @click="manageSession('rename', device, agent, workspace, session)" />
                        <VListItem role="menuitem" title="删除会话" class="text-error" @click="manageSession('delete', device, agent, workspace, session)" />
                      </RunnerTreeMenu>
                    </li>
                  </ul>
                </div>
              </div>
            </template>
          </div>
        </div>
      </div>
    </div>
  </section>
  </Transition>
  <ModalShell v-if="details" :title="details.agent ? 'Agent 详情' : '工作机详情'" width="400" @close="details = undefined">
    <dl class="runner-details">
      <dt>工作机</dt><dd>{{ details.device.name }}</dd>
      <template v-if="details.agent">
        <dt>Agent</dt><dd>{{ details.agent.name }}</dd>
        <dt>状态</dt><dd>{{ agentStatus[details.agent.status] }}</dd>
      </template>
      <template v-else>
        <dt>操作系统</dt><dd>{{ details.device.os }}</dd>
        <dt>架构</dt><dd>{{ details.device.arch }}</dd>
      </template>
    </dl>
  </ModalShell>
  <RunnerProjectDialog v-if="props.active && props.picking" :picker="picker" @retry="retry++"
    @close="emit('closePicker')" @done="(view, task) => emit('created', view, task)" />
</template>

<style scoped>
.runner-children { padding-inline-start: 0.7em; }
.runner-row { display: flex; align-items: center; min-width: 0; min-height: 2.15em; border-radius: var(--md-shape-sm); }
.runner-row.highlighted, .runner-row:focus-within { background: var(--hover); }
.runner-row.selected { background: var(--md-secondary-container); color: var(--md-on-secondary-container); }
.runner-row-title { display: flex; align-items: center; flex: 1 1 auto; min-width: 0; min-height: max(2.15em, var(--chat-action));
  gap: 0.25em; padding: 0 0.35em; border: 0; border-radius: inherit; background: transparent; color: inherit; text-align: start; font: inherit; }
.runner-row-title:hover { background: transparent; }
.runner-chevron { display: inline-flex; flex: none; }
.runner-chevron :deep(svg) { width: 1em; height: 1em; }
.runner-row-title[aria-expanded="true"] .runner-chevron { transform: rotate(90deg); }
.runner-row > :deep(.runner-row-action) { display: inline-grid; place-items: center; flex: none; width: var(--chat-action); height: var(--chat-action);
  padding: var(--chat-action-inset); color: inherit; border-radius: var(--md-shape-full); opacity: 0; pointer-events: none; }
.runner-row > :deep(.runner-row-action > svg) { display: block; width: 100%; height: 100%; }
.runner-row:is(.highlighted, .selected, :focus-within) > :deep(.runner-row-action),
.runner-row > :deep(.runner-row-action:is([aria-busy="true"], [aria-expanded="true"])) { opacity: 1; pointer-events: auto; }
.runner-row > :deep(.runner-row-action[aria-busy="true"]) { color: var(--md-primary); }
.runner-row > :deep(.runner-row-action:disabled) { cursor: default; color: var(--md-on-surface-variant); }
.runner-row > :deep(.runner-row-action:hover) { background: var(--mix-8); }
.runner-row-title:focus-visible, .runner-row > :deep(.runner-row-action:focus-visible) { outline: 2px solid var(--md-primary); outline-offset: -2px; }
@media (hover: hover) {
  .runner-row:hover:not(.selected) { background: var(--hover); }
  .runner-row:hover > :deep(.runner-row-action) { opacity: 1; pointer-events: auto; }
}
@media (hover: none) {
  .runner-row > :deep(.runner-row-action) { opacity: 1; pointer-events: auto; }
}
.catalog-note { margin: 0; padding: 0.25em 0.4em; color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); overflow-wrap: anywhere; }
.runner-sessions { list-style: none; padding: 0; margin: 0; }
.runner-details { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: .4em 1em; }
.runner-details dt { color: var(--md-on-surface-variant); }
.runner-details dd { margin: 0; overflow-wrap: anywhere; }
</style>
