<script setup lang="ts">
// 上下文面板：载荷 / 状态 / 压缩 三 tab。
// 载荷 = 真请求直放（method/url/headers/体 JSON）；状态 = 截至末条现演（tables 按表分组）；
// 压缩 = 压缩树（buildCompactTree 的产出：文件管理器那种看体积的树）。
//
// 2026-10-29 用户定「把右侧栏那个上下文给挪过来」：它从前是**右侧的可收起栏**（`#payload-bar`，
// 带一枚 [◨] 开关、窄屏变抽屉），现在整块搬进**上下文工作区**，三条 tab 一个不少。
// 于是这个组件不再是"栏"：外壳交给 `ContextWorkspace.vue`，它只交出一块能自适应的面板
// （`.ws-panel` 只管阅读宽度与 flex，panes 管滚动）。开关与抽屉那套随之作废 —— 别再接回栏里。
import { VBtn, VBtnToggle, VSwitch, VTab, VTabs, VTabsWindow, VTabsWindowItem, VTextField } from "vuetify/components";
import { ref, shallowRef, computed, watch } from "vue";
import CompactTree from "./CompactTree.vue";
import AdvancedCompact from "./AdvancedCompact.vue";
import CloseButton from "./CloseButton.vue";
import RequestLoading from "./RequestLoading.vue";
import SessionCallLog from "./SessionCallLog.vue";
import { compactTreeOverview, treeTotals } from "../utils/tree.ts";
import type { TreeNode } from "../utils/tree.ts";
import { parseWireMessages, previewBlock } from "../utils/payload.ts";
import { depthText } from "../utils/format.ts";
import type { ParsedWireMessage } from "../utils/payload.ts";
import { payloadPreviewOn, savePayloadPreview, payloadVizOn, savePayloadViz } from "../utils/prefs.ts";
import type { PayloadPreview, LastPayload, StateView } from "../api/types.ts";

const props = withDefaults(defineProps<{
  defaultBlocks?: number | null; // chat.compact_blocks（空输入框的默认，只用于提示）
  sessionId?: string;
  active: boolean;
  sessionLoading: boolean;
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
  defaultBlocks: null,
  sessionId: "",
});
const emit = defineEmits<{
  compact: [blocks: number | null];
  tab: [tab: string];
  "compact-payload": [blocks: number | null];
  undo: [id: string];
  preview: [on: boolean];
  "advanced-done": [];
}>();

// 压缩 tab 内的三个子 tab（2026-11-09 用户定）：预览 / 分段压缩 / 补齐空档。
const compactTab = ref("preview");
function selectTab(tab: unknown): void {
  if (typeof tab === "string") emit("tab", tab);
}
const blocks = ref(""); // 压缩面板上的块数输入（空 = 用配置默认）
const blockCount = computed(() => String(blocks.value).trim() ? Number(blocks.value) : null);
const invalidBlocks = computed(() => blockCount.value !== null && (!Number.isSafeInteger(blockCount.value) || blockCount.value < 1));
const compactControlsLocked = computed(() => !props.sessionId || props.sessionLoading || props.compactPreviewLoading || props.compactStarting);
function doCompact(): void {
  if (compactControlsLocked.value || invalidBlocks.value) return;
  emit("compact", blockCount.value);
}
// 载荷预览开关（2026-11-04 用户定）：关掉后不请求 /outgoing，载荷 tab 只显示"已关闭"。
const preview = ref(payloadPreviewOn());
function setPreview(on: boolean): void {
  preview.value = !!on;
  savePayloadPreview(preview.value);
  emit("preview", preview.value);
}
// 分块视图按协议将请求输入逐项显示。
const viz = ref(payloadVizOn());
function setViz(v: boolean): void { viz.value = !!v; savePayloadViz(viz.value); }
const vizData = computed(() => (viz.value ? parseWireMessages(props.wire) : null));
// 每块开合（2026-11-04 用户定）：分块视图**默认全部折叠**（远程部署少铺开、
// 也少一次重排）；用户点过的以点过的为准。换一份载荷 ⇒ 清空回全折叠。
const openMap = ref<Map<number, boolean>>(new Map());
watch(vizData, () => { openMap.value = new Map(); });
function blockOpen(_m: ParsedWireMessage, i: number): boolean {
  return openMap.value.has(i) ? openMap.value.get(i)! : false;
}
function toggleBlock(m: ParsedWireMessage, i: number): void {
  openMap.value.set(i, !blockOpen(m, i));
}
// 一键折叠全部（2026-10-29 用户点名要），**并且明确不要"一键展开"**。
//
// 这个不对称是刻意的、不是漏做：
//   · 折叠是**收拾**——把铺开的东西收回去，看骨架。最坏结果只是"我得再点开一条"。
//   · 展开是**倾泻**——这一发请求里常有整份 system prompt（几十 KB），一键铺开等于
//     把面板灌满、还要人手动滚回去。那是不可撤销的视觉冲击，没有"反向动作"的对称必要。
// 所以这里只有单向按钮；想看全文就逐条点（那也需要人确认"我确实要看这一条"）。
const allCollapsed = computed(() => {
  const messages = vizData.value?.messages ?? [];
  return messages.length > 0 && messages.every((m, i) => !blockOpen(m, i));
});
function collapseAll(): void {
  const messages = vizData.value?.messages ?? [];
  if (!messages.length) return;
  // 整张表换新（而不是逐条 set）：逐条改也触发更新，但换新一个 Map 只走一次刷新，
  // 而且"全部收起"就是一张干净的表 —— 没有中间态。
  const next = new Map<number, boolean>();
  messages.forEach((_, i) => next.set(i, false));
  openMap.value = next;
}

const payloadText = computed(() => props.wire ? JSON.stringify(props.wire, null, 2) : "");
const tableNames = computed(() => Object.keys(props.stateTables).sort());
const stateVariableCount = computed(() => Object.values(props.stateTables).reduce((n, table) => n + Object.keys(table).length, 0));
const totals = computed(() => (props.tree ? treeTotals(props.tree) : null));

const treeStats = computed(() => (props.tree ? compactTreeOverview(props.tree) : null));

// 折叠集合：只收**有孩子的节点**（叶子折了没意义）。
function collapsibleSet(nodes?: TreeNode[] | null): Set<string> {
  const out = new Set<string>();
  const walk = (ns?: TreeNode[] | null): void => {
    for (const n of ns ?? []) {
      if (n.children?.length) out.add(n.id);
      walk(n.children);
    }
  };
  walk(nodes);
  return out;
}

// —— 压缩页的「折叠全部」（2026-10-29 用户：「在"压缩"里，也请准备一键折叠的按钮吧」）——
// 折叠状态**住在这一层**而不是 CompactTree 里：那个按钮要一次改到底，还要能算"已经全收了吗"
// 来禁用自己 —— 状态留在子组件里，这两件事都得靠 ref + 约定去摸，难看且易错。
const treeCollapsed = ref<Set<string>>(new Set());
watch(() => props.tree, (nodes) => {
  treeCollapsed.value = collapsibleSet(nodes);
}, { immediate: true });
// 可折叠的 = **有孩子的节点**（叶子折叠了没有意义，它本来就没有下文）。
const collapsibleIds = computed<string[]>(() => {
  const ids: string[] = [];
  const walk = (ns?: TreeNode[] | null): void => {
    for (const n of ns ?? []) {
      if (n.children?.length) ids.push(n.id);
      walk(n.children);
    }
  };
  walk(props.tree);
  return ids;
});
// 「全收了吗」要连**压缩载荷那几块**一起算 —— 那个按钮说"全部"，就只该有一个含义：
// 这一页里凡是能收的都收起来了。（`every` 对空数组是 true ⇒ "没有可收的" 也算已收，按钮就该灰。）
const compactAllCollapsed = computed(() => {
  const treeDone = collapsibleIds.value.every((id) => treeCollapsed.value.has(id));
  const cpDone = compactMessages.value.every((m, i) => !cpOpen(m, i));
  return treeDone && cpDone;
});
function collapseCompact(): void {
  treeCollapsed.value = collapsibleSet(props.tree);
  // 压缩载荷那几块一起收。**显式全设 false**，不是 `= new Map()` ——
  // 那个类的默认值取决于块长短（短块默认展开），清空会让短块自己弹开（载荷页踩过同一个坑）。
  const cpNext = new Map<number, boolean>();
  compactMessages.value.forEach((_, i) => cpNext.set(i, false));
  cpOpenMap.value = cpNext;
}

const closedCompactInfo = shallowRef<PayloadPreview | null>(null);
const compactInfo = computed(() => props.compactInfo === closedCompactInfo.value ? null : props.compactInfo);
const compactWire = computed<LastPayload | null>(() => compactInfo.value?.payload ?? null);
const compactViz = computed(() => (compactWire.value ? parseWireMessages(compactWire.value) : null));
const compactMeta = computed(() => compactViz.value?.meta ?? { method: "", url: "", model: "", stream: false, tools: 0 });
const compactMessages = computed(() => compactViz.value?.messages ?? []);
const compactRange = computed(() => {
  const info = compactInfo.value;
  if (!info?.from_idx) return "";
  return `${info.merged ? "并" : "压"}第 ${info.from_idx}–${info.to_idx} 条（${info.blocks} 块）`;
});
// 材料里附没附世界状态 —— 附了就不是"纯文本那么小"，值得说一声。
const compactStateHint = computed(() => {
  const info = compactInfo.value;
  if (!info) return "";
  if (info.state_before && info.state_after) return "附了段首+段末状态";
  if (info.state_after) return "附了段末状态";
  if (info.state_before) return "附了段首状态";
  return "";
});
// 开合状态独立于上面"载荷"tab 那份（两边都在看同一种形状，但不要互相打断阅读）。
// 同样**默认全折叠**（2026-11-04）。
const cpOpenMap = ref<Map<number, boolean>>(new Map());
function cpOpen(_m: ParsedWireMessage, i: number): boolean {
  return cpOpenMap.value.has(i) ? cpOpenMap.value.get(i)! : false;
}
function cpToggle(m: ParsedWireMessage, i: number): void { cpOpenMap.value.set(i, !cpOpen(m, i)); }
function closeCompactPayload(): void {
  closedCompactInfo.value = props.compactInfo;
  cpOpenMap.value = new Map();
}
watch(blockCount, closeCompactPayload);
watch(() => props.compactInfo, () => {
  closedCompactInfo.value = null;
  cpOpenMap.value = new Map();
});
// previewCompact：把面板上那个块数（空 = 用配置默认）交给 App 去问后端。
function previewCompact(): void {
  if (compactControlsLocked.value || invalidBlocks.value) return;
  emit("compact-payload", blockCount.value);
}
</script>

<template>
  <div class="ws-panel">
    <VTabs
      :model-value="tab"
      class="context-tabs"
      density="compact"
      grow
      aria-label="上下文导航"
      color="primary"
      @update:model-value="selectTab"
    >
      <VTab value="payload">请求预览</VTab>
      <VTab value="state">世界状态</VTab>
      <VTab value="tree">历史压缩</VTab>
      <VTab value="logs">日志</VTab>
    </VTabs>
    <VTabsWindow :model-value="tab" class="context-window" @update:model-value="selectTab">
    <VTabsWindowItem value="payload">
    <div id="payload-pane">
      <p v-if="preview" class="workspace-intro">预览按当前对话和输入组装的请求，不调用模型。</p>
      <div class="pv-toolbar">
        <label class="pv-switch"><VSwitch :model-value="preview" @update:model-value="(v) => setPreview(v === true)" color="primary" density="compact" hide-details /><span>启用请求预览</span></label>
        <div v-if="preview" class="pv-tools">
          <VBtnToggle class="workspace-view-toggle" :model-value="viz" @update:model-value="(v) => setViz(v === true)" mandatory density="compact" color="primary" variant="tonal" aria-label="请求显示方式">
            <VBtn :value="true" :aria-pressed="viz">分块</VBtn>
            <VBtn :value="false" :aria-pressed="!viz">JSON</VBtn>
          </VBtnToggle>
          <VBtn
            v-if="viz && vizData && vizData.messages.length"
            variant="text"
            size="small"
            class="collapse-all"
            :disabled="allCollapsed"
            :title="allCollapsed ? '已经全部折叠' : '折叠所有请求项'"
            @click="collapseAll"
          >折叠全部</VBtn>
        </div>
      </div>
      <div v-if="!preview" class="workspace-empty" role="status">
        <strong>请求预览已关闭</strong>
        <p>开启后即可查看将发给模型的内容。</p>
      </div>
      <p v-if="preview && wire && previewLoading" class="workspace-action-note" role="status">正在更新请求预览…</p>
      <p v-if="preview && wire && previewError" class="workspace-action-note" role="alert">{{ previewError }}</p>
      <RequestLoading v-if="preview && previewLoading && !wire" label="正在加载请求预览…" />
      <p v-else-if="preview && previewError && !wire" class="workspace-empty" role="alert">{{ previewError }}</p>
      <div v-else-if="preview && !wire" class="workspace-empty" role="status">
        <strong>暂无可预览的请求</strong>
        <p>在聊天页输入内容后返回这里，查看它与历史一起组成的请求。</p>
      </div>
      <div v-else-if="preview && viz && vizData" id="payload-viz">
        <div class="pv-meta">
          <span class="pv-method">{{ vizData.meta.method }}</span>
          <span class="pv-url" :title="vizData.meta.url">{{ vizData.meta.url }}</span>
          <span v-if="vizData.meta.model" class="pv-chip">{{ vizData.meta.model }}</span>
          <span class="pv-chip">{{ vizData.messages.length }} 个请求项</span>
          <span v-if="vizData.meta.tools" class="pv-chip">工具 {{ vizData.meta.tools }} 项</span>
          <span v-if="vizData.meta.stream" class="pv-chip">流式响应</span>
        </div>
        <ol class="pv-list">
          <li v-for="(m, i) in vizData.messages" :key="i" class="pv-msg" :class="[`role-${m.role}`, { injected: m.annotation?.type === 'injection', 'preset-entry': m.annotation?.type === 'prompt' }]">
            <!-- 整行可点开合（触摸友好：大目标）—— 长块默认折叠，点开才铺全文（面板整体滚，不做嵌套滚动） -->
            <button type="button" class="pv-head" :aria-expanded="blockOpen(m, i)" @click="toggleBlock(m, i)">
              <span class="pv-tw" aria-hidden="true">{{ blockOpen(m, i) ? "▾" : "▸" }}</span>
              <span class="pv-role">{{ m.role }}</span>
              <span class="pv-idx">第 {{ i + 1 }} 项</span>
              <span v-if="m.name" class="pv-chip pv-item-name" :title="m.name">{{ m.name }}</span>
              <span class="pv-chars">{{ m.chars }} 字</span>
              <span v-if="!blockOpen(m, i) && m.content" class="pv-preview">{{ previewBlock(m.content) }}</span>
            </button>
            <div v-if="m.annotation" class="pv-src-line">
              <span class="pv-src" :class="m.annotation.type || 'synthetic'">{{ m.annotation.type === "injection" ? "注入" : m.annotation.type === "prompt" ? "预设" : "合成" }}</span>
              <span v-if="m.annotation.depth != null" class="pv-depth"
                :title="`depth ${m.annotation.depth}：${depthText(m.annotation.depth)}${m.annotation.order != null ? `；order ${m.annotation.order}` : ''}`"
              >depth {{ m.annotation.depth }} · {{ depthText(m.annotation.depth) }}</span>
              <code v-if="m.annotation.promptId" class="pv-prompt-id" v-text="m.annotation.promptId"></code>
            </div>
            <div v-if="blockOpen(m, i) && m.reasoning" class="pv-extra">思考（reasoning_content）：{{ m.reasoning }}</div>
            <div v-if="blockOpen(m, i) && m.content" class="pv-content">{{ m.content }}</div>
            <div v-else-if="blockOpen(m, i) && !m.toolCalls" class="pv-content pv-empty">（空）</div>
            <div v-if="blockOpen(m, i) && m.toolCalls" class="pv-extra">tool_calls：{{ m.toolCalls }}</div>
            <div v-if="blockOpen(m, i) && m.toolCallId" class="pv-extra">tool_call_id：{{ m.toolCallId }}</div>
            <div v-if="blockOpen(m, i) && m.callId" class="pv-extra">call_id：{{ m.callId }}</div>
          </li>
        </ol>
      </div>
      <div v-else-if="preview">
        <div v-if="viz && wire" class="workspace-intro">此请求没有可分块的输入，以下显示完整 JSON。</div>
        <pre id="outgoing-raw">{{ payloadText }}</pre>
      </div>
    </div>
    </VTabsWindowItem>
    <VTabsWindowItem value="state">
    <div id="state-view">
      <div class="workspace-section-head">
        <h2>当前世界状态</h2>
        <span v-if="!stateLoading && (!stateError || tableNames.length)" class="context-count">{{ tableNames.length }} 张表 · {{ stateVariableCount }} 个变量</span>
      </div>
      <RequestLoading v-if="stateLoading && !tableNames.length" label="正在加载世界状态…" />
      <template v-else>
        <p v-if="stateLoading" class="workspace-action-note" role="status">正在更新世界状态…</p>
        <p v-if="stateError" class="workspace-action-note" role="alert">{{ stateError }}</p>
        <div v-if="!stateVariableCount && !stateError" class="workspace-empty" role="status"><strong>暂无世界状态变量</strong><p>消息正文中的 &lt;state&gt; 块会更新这里的变量。</p></div>
        <section v-for="name in tableNames" :key="name" class="state-table">
          <div class="state-table-head"><h3>{{ name }}</h3><span class="context-count">{{ Object.keys(stateTables[name] ?? {}).length }} 个变量</span></div>
          <dl v-if="Object.keys(stateTables[name] ?? {}).length" class="state-values">
            <div v-for="(v, k) in stateTables[name]" :key="k" class="state-row">
              <dt class="k">{{ k }}</dt><dd class="v">{{ v }}</dd>
            </div>
          </dl>
          <div v-else-if="stateVariableCount" class="state-table-empty">此表暂无变量</div>
        </section>
      </template>
    </div>
    </VTabsWindowItem>
    <VTabsWindowItem value="tree">
    <div id="compact-tree" class="compact-shell">
      <VTabs v-model="compactTab" class="compact-subtabs" density="compact" color="primary" grow aria-label="压缩方式">
        <VTab value="preview">压缩结构</VTab>
        <VTab value="advanced">分段压缩</VTab>
        <VTab value="repair">补齐空档</VTab>
      </VTabs>
      <VTabsWindow v-model="compactTab" class="compact-subwindow">
        <VTabsWindowItem value="preview">
          <div class="compact-preview-pane">
      <div class="workspace-section-head"><h2>压缩历史</h2></div>
      <p class="workspace-action-note">预览只查看范围和请求；开始压缩才调用模型。原始消息始终保留。</p>
      <div class="ctree-actions">
        <VTextField
          v-model="blocks"
          class="blocks-input"
          :disabled="compactControlsLocked"
          type="number"
          min="1"
          density="compact"
          variant="outlined"
          hide-details
          label="对话块数"
          :error="invalidBlocks"
          :placeholder="defaultBlocks ? `默认 ${defaultBlocks}` : '使用默认值'"
          persistent-placeholder
          @keydown.enter.prevent="doCompact"
        />
        <div class="compact-actions-buttons">
          <VBtn :loading="compactPreviewLoading" :disabled="compactControlsLocked || invalidBlocks" variant="tonal" size="small" title="预览本次压缩请求，不调用模型、不写入摘要" @click="previewCompact">预览压缩请求</VBtn>
          <VBtn :loading="compactStarting" :disabled="compactControlsLocked || invalidBlocks" color="primary" variant="flat" size="small" title="调用模型生成摘要，成功后写入本次压缩结果" @click="doCompact">开始压缩</VBtn>
        </div>
      </div>
      <p v-if="invalidBlocks" class="workspace-action-note text-error" role="alert">请输入大于 0 的整数，或留空使用默认块数。</p>
      <div v-if="compactWire" id="compact-payload">
        <div class="cp-head">
          <span class="cp-title">本次压缩请求</span>
          <CloseButton label="收起压缩请求" @click="closeCompactPayload" />
        </div>
        <div class="pv-meta">
          <span class="pv-method">{{ compactMeta.method }}</span>
          <span class="pv-url" :title="compactMeta.url">{{ compactMeta.url }}</span>
          <span v-if="compactMeta.model" class="pv-chip">{{ compactMeta.model }}</span>
          <span v-if="compactRange" class="pv-chip">{{ compactRange }}</span>
          <span v-if="compactInfo?.material_chars" class="pv-chip">材料 {{ compactInfo.material_chars }} 字</span>
          <span v-if="compactStateHint" class="pv-chip">{{ compactStateHint }}</span>
        </div>
        <ol v-if="compactViz" class="pv-list">
          <li v-for="(m, i) in compactMessages" :key="i" class="pv-msg" :class="`role-${m.role}`">
            <button type="button" class="pv-head" :aria-expanded="cpOpen(m, i)" @click="cpToggle(m, i)">
              <span class="pv-tw" aria-hidden="true">{{ cpOpen(m, i) ? "▾" : "▸" }}</span>
              <span class="pv-role">{{ m.role }}</span>
              <span v-if="m.name" class="pv-chip pv-item-name" :title="m.name">{{ m.name }}</span>
              <span class="pv-idx">第 {{ i + 1 }} 项</span>
              <span class="pv-chars">{{ m.chars }} 字</span>
              <span v-if="!cpOpen(m, i)" class="pv-preview">{{ previewBlock(m.content) }}</span>
            </button>
            <div v-if="cpOpen(m, i)" class="pv-content">{{ m.content }}</div>
            <div v-if="cpOpen(m, i) && m.callId" class="pv-extra">call_id：{{ m.callId }}</div>
          </li>
        </ol>
        <pre v-else class="pv-content">{{ JSON.stringify(compactWire, null, 2) }}</pre>
      </div>
      <p v-if="treeLoading && tree" class="workspace-action-note" role="status">正在更新压缩结构…</p>
      <RequestLoading v-else-if="treeLoading && !tree" label="正在加载压缩结构…" />
      <p v-else-if="treeError && !tree" class="workspace-empty" role="alert">{{ treeError }}</p>
      <template v-else>
        <p v-if="treeError" class="workspace-action-note" role="alert">{{ treeError }}</p>
        <div v-if="!tree" class="workspace-empty" role="status"><strong>暂无压缩结构</strong><p>建立会话并加载历史后，这里会显示消息与摘要的覆盖关系。</p></div>
        <template v-else>
        <div class="ctree-head">
          <h3>压缩概览</h3>
          <!-- 一键折叠：只折叠，不做一键展开。 -->
          <VBtn
            v-if="tree || compactWire"
            variant="text"
            size="small"
            class="collapse-all"
            :disabled="compactAllCollapsed"
            :title="compactAllCollapsed ? '已经全部折叠了' : '把树和下面的分块都收起来'"
            @click="collapseCompact"
          >折叠全部</VBtn>
        </div>
        <div v-if="tree.length && treeStats" class="ctree-overview" aria-label="压缩统计">
          <div class="ctree-stat-grid">
            <div class="ctree-stat">
              <strong class="ctree-stat-value compressed">{{ treeStats.compressedBlocks.toLocaleString() }}</strong>
              <span>已压缩块</span>
            </div>
            <div class="ctree-stat">
              <strong class="ctree-stat-value">{{ treeStats.uncompressedMessages.toLocaleString() }}</strong>
              <span>未压缩消息</span>
            </div>
          </div>
          <div class="ctree-layers" aria-label="摘要层级">
            <span class="ctree-layers-title">摘要层级</span>
            <span v-for="layer in treeStats.summaryLayers" :key="layer.level" class="ctree-layer">
              <span>{{ layer.level > 0 ? `压缩 ${layer.level} 次` : "层级未知" }}</span>
              <b>{{ layer.count }} 份</b>
            </span>
            <span v-if="!treeStats.summaryLayers.length" class="ctree-layer-empty">尚无摘要</span>
          </div>
          <span v-if="totals" class="ctree-total">原文 {{ totals.rawChars.toLocaleString() }} 字 · 历史发送量约 {{ totals.sent.toLocaleString() }} tokens</span>
        </div>
        <p v-if="!tree.length" class="workspace-action-note" role="status">当前会话还没有历史消息。</p>
        <CompactTree v-else
          v-model:collapsed="treeCollapsed"
          :nodes="tree"
          :undo-loading-id="undoLoadingId"
          @undo="(id) => emit('undo', id)"
        />
        <div v-if="tree.length" class="ctree-legend">点击摘要查看覆盖范围。<i class="ctree-tag">发</i> 表示会发送给模型；<i class="ctree-tag dirty">脏</i> 表示原文已修改，但仍沿用该摘要。</div>
        </template>
      </template>
          </div>
        </VTabsWindowItem>
        <VTabsWindowItem value="advanced">
          <div id="advanced-compact">
            <AdvancedCompact :session-id="sessionId" @done="emit('advanced-done')" />
          </div>
        </VTabsWindowItem>
        <VTabsWindowItem value="repair">
          <div id="repair-compact">
            <AdvancedCompact :session-id="sessionId" repair @done="emit('advanced-done')" />
          </div>
        </VTabsWindowItem>
          </VTabsWindow>
    </div>
    </VTabsWindowItem>
    <VTabsWindowItem value="logs">
      <SessionCallLog v-if="active && tab === 'logs' && !sessionLoading" :session-id="sessionId" />
    </VTabsWindowItem>
    </VTabsWindow>
  </div>
</template>
