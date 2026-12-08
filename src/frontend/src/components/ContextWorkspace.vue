<script setup lang="ts">
// 上下文工作区（2026-10-29 用户定）：一次会话分**两块**——「聊天」与「上下文」。
// 顶栏右端那颗两段开关切换（就落在绿环左边），聊天区的消息列与输入行整个让位给它。
//
// 2026-10-29 第二轮（用户：「要不我们把右侧栏那个上下文给挪过来？」）：**右侧载荷栏整块搬进来了**。
// 那一栏从前的三 tab（载荷 / 状态 / 压缩）现在住在这儿，一个不少；栏本身连同它的 [◨] 开关、
// 窄屏抽屉、`mc_bar_right_hidden` 偏好一起删掉 —— 别再长回来（契约测试钉着）。
//
// 为什么搬：那三条 tab 讲的全是"上下文由什么构成"（真发出去的请求、世界状态的现演、
// 压缩金字塔的体积账），而右侧那根 340px 的窄栏本来就是它们的临时住处。工作区一开，
// 它们有了正经地方，也就不必再挤在栏里和对话抢宽度。
import { shallowRef } from "vue";
import { VTab, VTabs, VTabsWindow, VTabsWindowItem } from "vuetify/components";
import PayloadBar from "./PayloadBar.vue";
import RequestLoading from "./RequestLoading.vue";
import SessionCallLog from "./SessionCallLog.vue";
import type { Agent, LastPayload, PayloadPreview, StateView } from "../api/types.ts";
import type { TreeNode } from "../utils/tree.ts";
import type { FlowTraceState } from "../composables/useFlowTrace.ts";
import { loadWorkspace } from "../utils/loadWorkspace.ts";

const FlowWorkspace = loadWorkspace("工作流执行视图", () => import("./FlowWorkspace.vue"));

const props = withDefaults(defineProps<{
  // hasSession：草稿态（还没建会话）时没有上下文可谈 —— 那句话要说，别让人以为坏了。
  hasSession?: boolean;
  sessionId?: string;
  sessionLoading: boolean;
  active: boolean;
  // defaultBlocks：chat.compact_blocks（压缩面板空输入框的占位提示；原样转给面板）。
  defaultBlocks?: number | null;
  // flow：FlowAgent 暂时不套用普通 Agent 的载荷/状态/压缩面板 —— 新面板另行设计。
  flow?: boolean;
  agent?: Agent | null;
  flowExecution: FlowTraceState;
  tab: string;
  wire: LastPayload | null;
  previewLoading: boolean;
  previewError: string;
  stateTables: StateView["tables"];
  stateLoading: boolean;
  stateError: string;
  tree: TreeNode[] | null;
  treeLoading: boolean;
  treeError: string;
  compactInfo: PayloadPreview | null;
  compactPreviewLoading: boolean;
  compactStarting: boolean;
  undoLoadingId: string | null;
}>(), {
  hasSession: false,
  sessionId: "",
  defaultBlocks: null,
  flow: false,
  agent: null,
});
const emit = defineEmits<{
  tab: [tab: string];
  compact: [blocks: number | null];
  "compact-payload": [blocks: number | null];
  undo: [id: string];
  preview: [on: boolean];
  "advanced-done": [];
  "edit-flow-agent": [id: string];
}>();

const flowTab = shallowRef("flow");
</script>

<template>
  <section id="context-workspace" aria-label="上下文工作区">
    <template v-if="props.flow">
      <VTabs v-model="flowTab" class="context-tabs" density="compact" grow aria-label="工作流导航">
        <VTab value="flow">执行</VTab>
        <VTab value="logs">日志</VTab>
      </VTabs>
      <VTabsWindow v-model="flowTab" class="context-window">
        <VTabsWindowItem value="flow">
          <section class="flow-workspace-host" aria-label="FlowAgent 工作流">
            <RequestLoading v-if="props.sessionLoading" label="正在加载会话…" />
            <FlowWorkspace v-else :agent="props.agent" :execution="props.flowExecution"
              @edit-agent="(id) => emit('edit-flow-agent', id)" />
          </section>
        </VTabsWindowItem>
        <VTabsWindowItem value="logs">
          <SessionCallLog v-if="props.active && flowTab === 'logs' && !props.sessionLoading" :session-id="props.sessionId" />
        </VTabsWindowItem>
      </VTabsWindow>
    </template>
    <template v-else>
    <!-- 草稿可以预览请求，但还没有存库的历史与世界状态。 -->
    <p v-if="!props.hasSession && !props.sessionLoading" class="ws-draft-note">
      当前为新对话草稿：可以预览输入内容组成的请求；世界状态与历史压缩在建立会话后可用。
    </p>
    <PayloadBar
      :default-blocks="props.defaultBlocks ?? undefined"
      :session-id="props.sessionId"
      :active="props.active"
      :session-loading="props.sessionLoading"
      :tab="props.tab"
      :wire="props.wire"
      :preview-loading="props.previewLoading"
      :preview-error="props.previewError"
      :state-tables="props.stateTables"
      :state-loading="props.stateLoading"
      :state-error="props.stateError"
      :tree="props.tree"
      :tree-loading="props.treeLoading"
      :tree-error="props.treeError"
      :compact-info="props.compactInfo"
      :compact-preview-loading="props.compactPreviewLoading"
      :compact-starting="props.compactStarting"
      :undo-loading-id="props.undoLoadingId"
      @tab="(t) => emit('tab', t)"
      @compact="(n) => emit('compact', n)"
      @compact-payload="(n) => emit('compact-payload', n)"
      @undo="(id) => emit('undo', id)"
      @preview="(v) => emit('preview', v)"
      @advanced-done="() => emit('advanced-done')"
    />
    </template>
  </section>
</template>
