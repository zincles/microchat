<script setup lang="ts">
// 左会话栏：顶部新建、历史列表独立滚动，底部固定账户与设置入口。
import { ref, shallowRef, computed, nextTick, onMounted, onUnmounted, useTemplateRef, watch } from "vue";
import { VBtn, VBtnToggle, VList, VListItem, VMenu, VNavigationDrawer, VVirtualScroll } from "vuetify/components";
import ProjectRunners from "./ProjectRunners.vue";
import SessionSearch from "./SessionSearch.vue";
import SidebarToggle from "./SidebarToggle.vue";
import SidebarBusy from "./SidebarBusy.vue";
import SidebarTitle from "./SidebarTitle.vue";
import { ICONS } from "../assets/icons.ts";
import { groupSessions } from "../utils/sessionGroups.ts";
import { FEATURE_IDS, FEATURES, type FeatureId } from "../utils/features.ts";
import { sessionTitle } from "../utils/format.ts";
import { saveTheme, themePref, THEME_IDS } from "../utils/prefs.ts";
import type { Claw, ImageJob, RunnerConversationTarget, RunnerConversationView, RunnerProjectAction, SessionView } from "../api/types.ts";

const emit = defineEmits<{
  select: [id: string];
  settings: [id: string];
  copy: [id: string];
  export: [id: string];
  close: [id: string];
  new: [];
  "new-image": [];
  "select-image": [id: string];
  "select-claw": [id: string];
  "new-claw": [];
  "retry-claws": [];
  "select-runner-session": [target: RunnerConversationTarget];
  "manage-runner-project": [task: RunnerProjectAction];
  "runner-project-created": [view: RunnerConversationView, task: RunnerProjectAction];
  "runner-availability": [online: boolean | null];
  "load-more-images": [];
  "refresh-images": [];
  "open-settings": [];
  "open-account": [];
  "toggle-left": [event: MouseEvent];
  "open-update": [];
  prefetch: [id: string];
  "favorite-change": [id: string, favorite: boolean];
}>();

// busyIds：App 从 `/tasks` 那一拍算出来的"此刻有任务在跑的会话"（判定在 `utils/tasks.ts`）。
// 行内环只吃这一处 —— 别在组件里再 filter 一遍任务表（两处判据一分岔，同一时刻会显示两个答案）。
const props = withDefaults(defineProps<{
  sessions: SessionView[];
  currentId: string | null;
  collapsed?: boolean;
  busyIds?: string[];
  onlineClients?: number | null;
  pendingActions?: ReadonlyMap<string, string>;
  loading?: boolean;
  refreshing?: boolean;
  brandName?: string;
  brandIcon?: "spark" | "chat" | "bot" | "messagePlus";
  imageJobs?: readonly ImageJob[];
  activeImageId?: string;
  claws?: Claw[];
  activeClawId?: string;
  clawsLoading?: boolean;
  clawsError?: string;
  imagesReading?: boolean;
  imagesNextPage?: boolean;
  imagesError?: string;
  runnersRevision?: number;
  activeRunnerSession?: RunnerConversationTarget | null;
  features?: FeatureId[];
}>(), {
  collapsed: false,
  busyIds: () => [],
  pendingActions: () => new Map(),
  loading: false,
  refreshing: false,
  brandName: "MicroChat",
  onlineClients: null,
  imageJobs: () => [],
  claws: () => [],
  clawsError: "",
  runnersRevision: 0,
  features: () => [...FEATURE_IDS],
});
const busySet = computed(() => new Set(props.busyIds ?? []));
// 骨架行的宽度（错落一点，别像一张表格）。
const skeletonWidths = ["72%", "54%", "64%", "46%", "58%", "50%"];

// 左栏快捷键只循环颜色模式，不改界面风格。
const theme = ref(themePref());
const themeLabels: Record<string, string> = { light: "亮色", dark: "暗色", auto: "自动" };
const themeIcon = computed(() => (theme.value === "light" ? ICONS.sun : theme.value === "dark" ? ICONS.moon : ICONS.themeAuto));
const themeLabel = computed(() => themeLabels[theme.value] ?? "自动");
const pickingWorkspace = shallowRef(false);
const enabledFeatures = computed(() => FEATURES.filter((feature) => props.features.includes(feature.id)));
const chatEnabled = computed(() => props.features.includes("chat"));
const modeTabStyle = computed<Record<string, string>>(() => {
  const index = enabledFeatures.value.findIndex((feature) => feature.id === mode.value);
  return {
    "--tab-count": String(Math.max(1, enabledFeatures.value.length)),
    "--tab-index": String(Math.max(0, index)),
  };
});
const newLabel = computed(() => (mode.value === "image" ? "新绘图任务" : mode.value === "project" ? "新建项目会话" : mode.value === "claw" ? "新建 Claw" : "开启新对话"));
const newTitle = computed(() => (mode.value === "chat" ? "开启新对话（草稿：首句才建会话）" : newLabel.value));
function onNew(): void {
  if (mode.value === "chat") emit("new");
  else if (mode.value === "image") emit("new-image");
  else if (mode.value === "project") pickingWorkspace.value = true;
  else if (mode.value === "claw") emit("new-claw");
}
function cycleTheme(): void {
  const at = THEME_IDS.indexOf(theme.value);
  theme.value = THEME_IDS[(at + 1) % THEME_IDS.length] ?? "auto";
  saveTheme(theme.value);
}

const mode = defineModel<FeatureId>("mode", { required: true });
const newButton = useTemplateRef<HTMLButtonElement>("newButton");
const sessionList = useTemplateRef<HTMLDivElement>("sessionList");
const imageList = useTemplateRef<HTMLDivElement>("imageList");
const virtualSessionList = useTemplateRef<{ scrollToIndex: (index: number, position?: "start" | "center" | "end") => void }>("virtualSessionList");
const groupedSessions = computed(() => groupSessions(props.sessions));
interface SessionListRow {
  kind: "group" | "session";
  key: string;
  label: string;
  sessions: SessionView[];
}
const EMPTY_SESSIONS: SessionView[] = [];
const sessionRows = computed<SessionListRow[]>(() => {
  const rows: SessionListRow[] = [];
  for (const group of groupedSessions.value) {
    rows.push({ kind: "group", key: `group:${group.key}`, label: group.label, sessions: EMPTY_SESSIONS });
    for (const s of group.items) {
      rows.push({ kind: "session", key: `session:${s.id}`, label: "", sessions: [s] });
    }
  }
  return rows;
});
const chatNavigation = computed(() => {
  const targets: Array<{ id: string; rowIndex: number }> = [];
  sessionRows.value.forEach((row, rowIndex) => {
    if (row.kind !== "session") return;
    const session = row.sessions[0];
    if (session) targets.push({ id: session.id, rowIndex });
  });
  return targets;
});
const imageRows = computed(() => {
  const groups = new Map<string, { id: string; title: string; status: ImageJob["status"] }>();
  for (const job of props.imageJobs) {
    const id = job.group_id;
    if (!groups.has(id)) groups.set(id, { id, title: job.prompt.replace(/\s+/g, " ").trim() || "绘图任务", status: job.status });
  }
  return [...groups.values()];
});

function selectFoundSession(id: string): void {
  mode.value = "chat";
  emit("select", id);
}

function titleButtons(): HTMLButtonElement[] {
  const list = mode.value === "chat" ? sessionList.value : imageList.value;
  return Array.from(list?.querySelectorAll<HTMLButtonElement>(".session-main") ?? []);
}
function findSessionButton(id: string): HTMLButtonElement | null {
  const list = sessionList.value;
  if (!list) return null;
  for (const button of list.querySelectorAll<HTMLButtonElement>(".session-main")) {
    if (button.dataset.sessionId === id) return button;
  }
  return null;
}
async function revealSessionButton(id: string, rowIndex: number): Promise<HTMLButtonElement | null> {
  const rendered = findSessionButton(id);
  if (rendered) return rendered;
  virtualSessionList.value?.scrollToIndex(rowIndex, "center");
  await nextTick();
  let button = findSessionButton(id);
  if (!button && typeof requestAnimationFrame === "function") {
    await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
    button = findSessionButton(id);
  }
  return button;
}
function onHistoryKey(event: KeyboardEvent): void {
  const target = event.target;
  if (event.isComposing || event.keyCode === 229) {
    if (target instanceof HTMLButtonElement) event.preventDefault();
    event.stopPropagation();
    return;
  }
  if (!(target instanceof HTMLButtonElement) || !target.matches(".session-main")) return;
  if (event.key === "Enter" && event.repeat) { event.preventDefault(); return; }
  if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
  event.preventDefault();
  const down = event.key === "ArrowDown";
  if (mode.value === "chat") {
    const currentId = target.dataset.sessionId;
    if (!currentId) return;
    const targets = chatNavigation.value;
    const current = targets.findIndex((entry) => entry.id === currentId);
    if (current < 0) return;
    const next = targets[Math.max(0, Math.min(targets.length - 1, current + (down ? 1 : -1)))];
    if (!next) return;
    const rendered = findSessionButton(next.id);
    if (rendered) { rendered.focus(); return; }
    void revealSessionButton(next.id, next.rowIndex).then((button) => button?.focus());
    return;
  }
  const rows = titleButtons(); // 生图列表未虚拟化，仍按实际 DOM 顺序移动。
  const index = Math.max(0, Math.min(rows.length - 1, rows.indexOf(target) + (down ? 1 : -1)));
  rows[index]?.focus();
}

function onSessionListScroll(): void {
  if (menuOpen.value) menuOpen.value = false;
  prefetchEnd();
}

// 刷新后会话可能换组，原按钮会被卸载。焦点跟 ID 走，不跟原来的行号。
watch(groupedSessions, async () => {
  const list = sessionList.value;
  if (!list) return;
  const active = document.activeElement;
  if (!(active instanceof HTMLButtonElement) || !active.dataset.sessionId || !list.contains(active)) return;
  const activeId = active.dataset.sessionId;
  await nextTick();
  if (mode.value !== "chat" || props.collapsed || document.activeElement !== document.body) return;
  const target = chatNavigation.value.find((entry) => entry.id === activeId);
  if (!target) { newButton.value?.focus(); return; }
  const row = await revealSessionButton(activeId, target.rowIndex);
  (row ?? newButton.value)?.focus();
});
const menu = shallowRef<{ id: string; anchor: HTMLButtonElement } | null>(null);
const menuOpen = shallowRef(false);
const menuList = useTemplateRef<InstanceType<typeof VList>>("menuList");
const menuFavorite = computed(() => props.sessions.find((session) => session.id === menu.value?.id)?.favorite === true);
watch([() => props.collapsed, mode], () => { menuOpen.value = false; });
watch(mode, () => { pickingWorkspace.value = false; });
function closeWorkspacePicker(): void {
  pickingWorkspace.value = false;
  void nextTick(() => { if (!props.collapsed && mode.value === "project") newButton.value?.focus({ preventScroll: true }); });
}


function toggleMenu(id: string, event: MouseEvent): void {
  if (menuOpen.value) { menuOpen.value = false; return; }
  menu.value = { id, anchor: event.currentTarget as HTMLButtonElement };
  menuOpen.value = true;
}
function focusMenu(): void {
  if (!menuOpen.value || document.activeElement !== menu.value?.anchor) return;
  menuList.value?.$el.querySelector('[role="menuitem"]')?.focus({ preventScroll: true });
}
function closeMenuAndFocus(): void {
  if (!menuOpen.value) return;
  menuOpen.value = false;
  menu.value?.anchor.focus({ preventScroll: true });
}
function onMenuEscape(event: KeyboardEvent): void {
  if (!menuOpen.value) return;
  event.stopPropagation();
  event.preventDefault();
  closeMenuAndFocus();
}
function clearClosedMenu(): void {
  if (!menuOpen.value) menu.value = null;
}

// 预取（2026-11-05）：鼠标在会话行上**停 140ms** 才算"想点它"（扫过列表不算），
// 触屏 touchstart / 键盘 focus 立即 —— 这三种之后紧跟着的多半就是点击。
// 真正的去重、并发上限、缓存判断都在 App 的 prefetchSession 里。
let hoverTimer: ReturnType<typeof setTimeout> | null = null;
let hoverId: string | null = null;
function prefetchHover(s: SessionView, e?: PointerEvent): void {
  if ((e?.pointerType && e.pointerType !== "mouse") || hoverId === s.id) return;
  hoverId = s.id;
  clearTimeout(hoverTimer ?? undefined);
  hoverTimer = setTimeout(() => emit("prefetch", s.id), 140);
}
function prefetchNow(s: SessionView): void {
  clearTimeout(hoverTimer ?? undefined);
  emit("prefetch", s.id);
}
function prefetchEnd(): void {
  clearTimeout(hoverTimer ?? undefined);
  hoverId = null;
}
watch(mode, prefetchEnd);

function syncTheme(): void { theme.value = themePref(); }
onMounted(() => {
  syncTheme();
  window.addEventListener("mc-theme-changed", syncTheme);
});
onUnmounted(() => {
  clearTimeout(hoverTimer ?? undefined);
  window.removeEventListener("mc-theme-changed", syncTheme);
});

</script>

<template>
  <VNavigationDrawer
    id="sessions-bar"
    :model-value="true"
    permanent
    :width="256"
    :scrim="false"
    :touchless="true"
    class="sessions-drawer"
    :class="{ collapsed: props.collapsed }"
    :inert="props.collapsed"
  >
    <div class="session-navigation">
    <div class="bar-head">
      <!-- Brand Title（2026-11-06 用户定）：原来放大 tab 的位置换作品牌；
           下面依次是新对话 → 对话/生图 → 会话列表（Gemini 式左侧栏）。 -->
      <button
        class="brand"
        type="button"
        title="关于 MicroChat 与版本更新"
        aria-label="关于 MicroChat 与版本更新"
        @click="$emit('open-update')"
      >
        <span class="brand-mark" aria-hidden="true" v-html="ICONS[props.brandIcon ?? 'spark']"></span>
        <span class="brand-name">{{ props.brandName || "MicroChat" }}</span>
      </button>
      <span class="bar-head-actions">
        <SessionSearch v-if="chatEnabled" :sessions="sessions" :current-id="currentId" @select="selectFoundSession" />
        <button
          id="theme-toggle"
          class="icon-btn theme-toggle"
          type="button"
          :title="`切换颜色模式（当前：${themeLabel}）`"
          :aria-label="`切换颜色模式（当前：${themeLabel}）`"
          @click="cycleTheme"
          v-html="themeIcon"
        ></button>
        <SidebarToggle id="toggle-left" expanded @click="emit('toggle-left', $event)" />
      </span>
      <!-- 刷新条钉在栏头底边：它只是状态，不占布局 —— 曾放在栏头与新建按钮之间，
           进入站点时出现/消失会把下面整列（新建、模式切换、列表）顶动一次。 -->
      <div v-if="refreshing" class="md-linear-progress" role="progressbar" aria-label="正在刷新会话列表"><span></span></div>
    </div>
    <div class="session-actions">
      <button id="session-new" ref="newButton" type="button" :title="newTitle"
        :aria-haspopup="mode === 'project' ? 'dialog' : undefined" @click="onNew">
        <span class="plus" aria-hidden="true" v-html="ICONS.plus"></span>{{ newLabel }}
      </button>
    </div>
    <VBtnToggle
      v-model="mode"
      class="session-mode-tabs ui-mode-switch"
      :style="modeTabStyle"
      mandatory
      variant="text"
      role="group"
      aria-label="左栏模式"
    >
      <VBtn v-for="feature in enabledFeatures" :key="feature.id" :value="feature.id" :title="feature.label" :aria-pressed="mode === feature.id">{{ feature.label }}</VBtn>
    </VBtnToggle>
    </div>
    <div class="mode-stack sidebar-mode-stack">
    <Transition name="mode-pane">
    <div v-show="mode === 'chat'" id="session-list" ref="sessionList" class="sidebar-history" :inert="mode !== 'chat'"
      :aria-busy="loading && !sessions.length ? 'true' : 'false'" @keydown="onHistoryKey" @scroll.passive="onSessionListScroll">
      <div v-if="loading && !sessions.length" class="session-skeleton">
        <div v-for="(w, i) in skeletonWidths" :key="i" class="skeleton-row" :style="{ '--w': w }"></div>
      </div>
      <div v-else-if="!sessions.length" class="empty">还没有会话<br /><span class="sub">点上面「＋ 开启新对话」开始</span></div>
      <div v-else-if="!groupedSessions.length" class="empty" role="status">没有匹配的会话</div>
      <VVirtualScroll v-else ref="virtualSessionList" :renderless="true" :items="sessionRows" item-key="key" :item-height="44">
        <template #default="{ item, index, itemRef }">
          <div v-if="item.kind === 'group'" :ref="itemRef" class="session-group-head"
            :class="{ 'session-group-first': index === 0 }">{{ item.label }}</div>
          <template v-else>
            <div
              v-for="s in item.sessions"
              :key="s.id"
              :ref="itemRef"
              class="session-item"
              :class="{ sel: s.id === currentId }"
              @pointermove="prefetchHover(s, $event)"
              @pointerleave="prefetchEnd"
              @focusin="prefetchNow(s)"
              @touchstart.passive="prefetchNow(s)"
            >
              <button class="session-main" type="button" :data-session-id="s.id" :aria-current="s.id === currentId ? 'true' : undefined"
                :title="sessionTitle(s.title)" :aria-label="s.favorite ? `${sessionTitle(s.title)}，已收藏` : undefined" @click="$emit('select', s.id)">
                <span v-if="s.favorite" class="favorite-indicator" aria-hidden="true">★</span>
                <SidebarTitle :text="sessionTitle(s.title)" :moving="mode === 'chat' && !props.collapsed && s.id === currentId" />
              </button>
              <!-- 前台会话操作借用同一枚环，不把等待误报成模型任务。 -->
              <SidebarBusy v-if="pendingActions.has(s.id) || busySet.has(s.id)" :label="pendingActions.get(s.id) ?? '正在运行任务'" />
              <button class="item-btn" type="button" title="会话选项" aria-label="会话选项" aria-haspopup="menu"
                :aria-expanded="menuOpen && menu?.id === s.id" :aria-controls="menuOpen && menu?.id === s.id ? 'session-options' : undefined"
                @click.stop="toggleMenu(s.id, $event)" @keydown.esc="onMenuEscape" v-html="ICONS.more"></button>
            </div>
          </template>
        </template>
      </VVirtualScroll>
    </div>
    </Transition>
    <Transition name="mode-pane">
    <div v-show="mode === 'image'" id="image-task-list" ref="imageList" class="sidebar-history" aria-label="生图任务" :inert="mode !== 'image'"
      :aria-busy="imagesReading && !imageRows.length ? 'true' : 'false'" @keydown="onHistoryKey">
      <div v-if="imagesReading && !imageRows.length" class="session-skeleton">
        <div v-for="width in skeletonWidths" :key="width" class="skeleton-row" :style="{ '--w': width }" />
      </div>
      <div v-else-if="!imageRows.length && !imagesError" class="empty">还没有绘图任务</div>
      <div v-for="job in imageRows" :key="job.id" class="session-item" :class="{ sel: job.id === activeImageId }">
        <button class="session-main" type="button" :data-image-id="job.id" :title="job.title"
          :aria-current="job.id === activeImageId ? 'true' : undefined" @click="emit('select-image', job.id)">
          <SidebarTitle :text="job.title" :moving="mode === 'image' && !props.collapsed && job.id === activeImageId" />
        </button>
        <SidebarBusy v-if="job.status === 'running'" label="正在生成图片" />
        <span v-else-if="job.status === 'failed'" class="image-task-state">失败</span>
        <span v-else-if="job.status === 'canceled'" class="image-task-state">已取消</span>
      </div>
      <div v-if="imagesError" class="empty" role="status">绘图任务读取失败 <VBtn type="button" size="small" variant="text" @click="emit('refresh-images')">重试</VBtn></div>
      <VBtn v-else-if="imagesNextPage" class="image-task-more" type="button" size="small" variant="text" :loading="imagesReading"
        @click="emit('load-more-images')">加载更多绘图任务</VBtn>
    </div>
    </Transition>
    <Transition name="mode-pane">
    <div v-show="mode === 'claw'" id="claw-list" class="sidebar-history" aria-label="Claw" :inert="mode !== 'claw'">
      <div v-if="clawsError" class="empty" role="status">
        Claw 列表读取失败
        <VBtn type="button" size="small" variant="text" @click="emit('retry-claws')">重试</VBtn>
      </div>
      <div v-else-if="clawsLoading && !claws.length" class="empty" role="status">正在读取 Claw…</div>
      <div v-else-if="!claws.length" class="empty">还没有 Claw<br /><span class="sub">点上面「＋ 新建 Claw」开始</span></div>
      <template v-else>
        <div v-for="claw in claws" :key="claw.id" class="session-item" :class="{ sel: claw.id === activeClawId }">
          <button class="session-main" type="button" :title="claw.name" :aria-current="claw.id === activeClawId ? 'true' : undefined"
            @click="emit('select-claw', claw.id)">
            <SidebarTitle :text="claw.name" :moving="mode === 'claw' && !props.collapsed && claw.id === activeClawId" />
          </button>
        </div>
      </template>
    </div>
    </Transition>
    <ProjectRunners :active="mode === 'project'" :collapsed="props.collapsed"
      :revision="runnersRevision" :selected="activeRunnerSession" :picking="pickingWorkspace"
      @select="emit('select-runner-session', $event)" @manage="emit('manage-runner-project', $event)"
      @availability="emit('runner-availability', $event)"
      @close-picker="closeWorkspacePicker" @created="(view, task) => { pickingWorkspace = false; emit('runner-project-created', view, task); }" />
    </div>
    <div class="sidebar-footer">
      <button type="button" class="account-button" :title="`账户；在线客户端 ${onlineClients ?? '未知'}`"
        :aria-label="`账户，在线客户端 ${onlineClients ?? '未知'}`" @click="emit('open-account')">
        <span class="account-icon" aria-hidden="true" v-html="ICONS.user"></span>
        <span>账户</span>
        <span v-if="onlineClients !== null" class="online-count" aria-label="在线客户端数量">{{ onlineClients }}</span>
      </button>
      <VBtn id="settings-open" class="settings-entry" type="button" variant="flat" title="设置"
        @click="emit('open-settings')">
        <span class="settings-entry-icon" aria-hidden="true" v-html="ICONS.settings"></span>
        <span>设置</span>
      </VBtn>
    </div>
  </VNavigationDrawer>
  <VMenu id="session-options" v-model="menuOpen" :target="menu?.anchor" location="bottom end" :offset="8"
    :width="168" scroll-strategy="close" :close-on-content-click="false"
    @after-enter="focusMenu" @after-leave="clearClosedMenu">
    <VList v-if="menu" ref="menuList" role="menu" aria-label="会话选项" density="compact"
      color="on-surface" bg-color="surface-container" rounded="md" class="py-1"
      @click="closeMenuAndFocus" @keydown.esc="onMenuEscape">
      <VListItem role="menuitem" :title="menuFavorite ? '取消收藏' : '收藏对话'"
        @click="emit('favorite-change', menu.id, !menuFavorite)" />
      <VListItem role="menuitem" title="会话设置" @click="emit('settings', menu.id)" />
      <VListItem role="menuitem" title="创建副本" :disabled="pendingActions.has(menu.id)" @click="emit('copy', menu.id)" />
      <VListItem role="menuitem" title="导出 JSON" :disabled="pendingActions.has(menu.id)" @click="emit('export', menu.id)" />
      <VListItem role="menuitem" title="删除会话" class="text-error"
        :disabled="pendingActions.has(menu.id)" @click="emit('close', menu.id)" />
    </VList>
  </VMenu>
</template>
<style scoped>
.sidebar-footer { display: flex; flex: none; align-items: center; gap: calc(var(--chat-space) / 2); padding: calc(var(--chat-space) / 2) var(--chat-space); border-top: 1px solid var(--md-outline-variant); }
.account-button { flex: 1 1 auto; min-width: 0; min-height: var(--chat-control); display: flex; align-items: center; gap: .5em; padding-inline: var(--chat-space); border: 0; border-radius: var(--md-shape-full); color: var(--md-on-primary-container); background: color-mix(in srgb, var(--md-primary-container) 55%, transparent); text-align: start; font: inherit; transition: background-color var(--md-dur-150) var(--md-ease-standard); }
.account-button:hover { background: color-mix(in srgb, var(--md-primary-container) 68%, transparent); }
.account-button:active { background: color-mix(in srgb, var(--md-primary-container) 78%, transparent); }
 .account-icon { display: inline-flex; flex: none; width: 1.1em; height: 1.1em; opacity: .8; }
 .account-icon :deep(svg) { width: 100%; height: 100%; }
 .online-count { margin-inline-start: auto; color: var(--md-on-surface-variant); font-size: var(--md-type-label-medium); }
#settings-open { flex: none; min-width: 0; height: var(--chat-control); padding-inline: var(--chat-space); border-radius: var(--md-shape-full); background: var(--md-primary-container); color: var(--md-on-primary-container); font: inherit; letter-spacing: normal; }
.settings-entry :deep(.v-btn__content) { display: inline-flex; align-items: center; gap: .4em; }
.settings-entry-icon { display: inline-flex; flex: none; width: 1.2em; height: 1.2em; }
.settings-entry-icon :deep(svg) { width: 100%; height: 100%; }
#settings-open:focus-visible { outline: 2px solid var(--md-primary); outline-offset: 2px; }
.account-button:focus-visible { outline: 2px solid var(--md-primary); outline-offset: -2px; }
/* VVirtualScroll 的 marker 以滚动父容器为 offsetParent；虚拟化后顶部 spacer 会抢走 :first-child。 */
#session-list { position: relative; }
#sessions-bar .session-group-head.session-group-first { padding-top: calc(var(--chat-space) / 2); margin-top: 0; border-top: none; }
/* margin 不进 ResizeObserver 的 border-box；把分组头的顶部间距放进 padding 才会被虚拟列表计入高度。 */
#sessions-bar .session-group-head:not(.session-group-first) { margin-top: 0; padding-top: calc(1.5 * var(--chat-space)); }
</style>

