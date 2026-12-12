<script setup lang="ts">
import { computed, onMounted, onUnmounted, shallowRef, useTemplateRef, watch } from "vue";
import { VBtn, VTextField } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import { markdownTypes, saveTheme, saveThemeStyle, sharedApi, themePref, themeStylePref } from "../utils/prefs.ts";
import type { ProviderView, ServerStatus } from "../api/types.ts";
import { searchSettings, SETTINGS_GROUPS, type SettingsLocation } from "../utils/settingsCatalog.ts";

const props = defineProps<{
  providers: ProviderView[];
  providersReady: boolean;
  providersPending: boolean;
  providersError: string;
  agentCount: number;
  segmentCount: number;
  libraryReady: boolean;
  libraryError: string;
  active: boolean;
  mode: "overview" | "all";
}>();
const OVERVIEW_MOVED_PAGES = new Set<SettingsLocation["page"]>(["provider", "agent", "prompt", "appearance", "server"]);

const emit = defineEmits<{ select: [target: SettingsLocation]; allSettings: [event: MouseEvent] }>();
const query = shallowRef("");
const searchForm = useTemplateRef<HTMLFormElement>("searchForm");
const searching = computed(() => !!query.value.trim());
const modelCount = computed(() => props.providers.reduce((total, provider) => total + (provider.models?.length ?? 0), 0));
const number = new Intl.NumberFormat("zh-CN");
const results = computed(() => {
  const all = searchSettings(query.value, markdownTypes());
  return props.mode === "all" ? all : all.filter((entry) => !OVERVIEW_MOVED_PAGES.has(entry.page));
});
type Entry = SettingsLocation & { label: string; desc: string; icon: keyof typeof ICONS };
const directory: { label: string; entries: Entry[] }[] = SETTINGS_GROUPS.map(({ label, pages }) => ({
  label, entries: pages.map(({ id: page, ...entry }) => ({ page, ...entry })),
}));
const overviewDirectory = computed(() => directory
  .map((group) => ({ ...group, entries: group.entries.filter((entry) => !OVERVIEW_MOVED_PAGES.has(entry.page)) }))
  .filter((group) => group.entries.length));
const visibleGroups = computed(() => searching.value
  ? [{ label: "搜索结果", entries: results.value }]
  : props.mode === "all" ? directory : overviewDirectory.value);

const lastEntry: Record<"overview" | "all", HTMLElement | null> = { overview: null, all: null };
function select(entry: SettingsLocation, event?: MouseEvent): void {
  lastEntry[props.mode] = (event?.currentTarget as HTMLElement | null) ?? null;
  emit("select", entry);
}
function openAllSettings(event: MouseEvent): void {
  lastEntry.overview = event.currentTarget as HTMLElement;
  emit("allSettings", event);
}
function selectFirst(): void {
  if (results.value[0]) select(results.value[0]);
}
function clearSearch(event: KeyboardEvent): void {
  if (!query.value) return;
  event.stopPropagation();
  query.value = "";
}
function restoreFocus(mode: "overview" | "all"): void {
  const entry = lastEntry[mode];
  (entry?.isConnected ? entry : searchForm.value?.querySelector("input"))?.focus();
}
defineExpose({ restoreFocus });

const theme = shallowRef({ mode: themePref(), style: themeStylePref() });
function syncTheme(): void {
  theme.value = { mode: themePref(), style: themeStylePref() };
}
onMounted(() => window.addEventListener("mc-theme-changed", syncTheme));
onUnmounted(() => window.removeEventListener("mc-theme-changed", syncTheme));
const themeLabel = computed(() => theme.value.mode === "auto" ? "自动" : theme.value.mode === "dark" ? "暗色" : "亮色");
const styleLabel = computed(() => theme.value.style === "miuix" ? "Miuix" : "MD3");
function cycleTheme(): void {
  const modes = ["light", "dark", "auto"] as const;
  const current = modes.indexOf(themePref());
  saveTheme(modes[(current + 1) % modes.length]);
}
function toggleThemeStyle(): void {
  saveThemeStyle(themeStylePref() === "miuix" ? "md3" : "miuix");
}

const performance = shallowRef<ServerStatus | null>(null);
const performancePending = shallowRef(false);
let performanceRequest: AbortController | undefined;
const performanceError = shallowRef("");
watch(() => [props.mode, props.active, searching.value] as const, async ([mode, active, isSearching], _previous, onCleanup) => {
  if (mode !== "overview" || !active || isSearching) return;
  const controller = new AbortController();
  performanceRequest = controller;
  performancePending.value = true;
  onCleanup(() => {
    controller.abort();
    if (performanceRequest === controller) {
      performanceRequest = undefined;
      performancePending.value = false;
    }
  });
  performanceError.value = "";
  try {
    const result = await sharedApi().getServerStatus(controller.signal);
    if (!controller.signal.aborted) performance.value = result;
  } catch (error) {
    if (!controller.signal.aborted) performanceError.value = error instanceof Error ? error.message : String(error);
  } finally {
    if (performanceRequest === controller) {
      performanceRequest = undefined;
      performancePending.value = false;
    }
  }
}, { immediate: true });
function formatBytes(value?: number): string {
  if (value == null) return "—";
  const mib = value / 1024 ** 2;
  return mib >= 1024 ? `${(mib / 1024).toFixed(1)} GiB` : `${mib.toFixed(0)} MiB`;
}
const ramLabel = computed(() => {
  const memory = performance.value?.memory;
  return memory ? `${formatBytes(memory.total_bytes - memory.available_bytes)} / ${formatBytes(memory.total_bytes)}` : "—";
});
const cpuLabel = computed(() => performance.value?.cpu_percent == null ? "—" : `${performance.value.cpu_percent.toFixed(1)}%`);
const ramUsagePercent = computed(() => {
  const memory = performance.value?.memory;
  if (!memory || memory.total_bytes <= 0) return null;
  return Math.min(100, Math.max(0, (memory.total_bytes - memory.available_bytes) / memory.total_bytes * 100));
});
const cpuUsagePercent = computed(() => {
  const value = performance.value?.cpu_percent;
  return value == null ? null : Math.min(100, Math.max(0, value));
});
const meterWidth = (value: number | null) => `${value ?? 0}%`;

</script>


<template>
  <section id="settings-home" class="panel">
    <form ref="searchForm" class="settings-search" role="search" @submit.prevent="selectFirst">
      <VTextField v-model="query" id="settings-query" type="search" variant="solo-filled" density="compact"
        flat rounded="pill" hide-details aria-label="搜索设置" placeholder="搜索设置，例如：字号、回车、自动压缩"
        @keydown.esc="clearSearch">
        <template #prepend-inner><span class="settings-search-icon" aria-hidden="true" v-html="ICONS.search"></span></template>
      </VTextField>
    </form>
    <section v-if="props.mode === 'overview' && !searching" class="settings-overview" aria-label="模型与用量概览">
      <VBtn type="button" variant="flat" class="overview-models" aria-label="查看渠道列表"
        :aria-busy="props.providersPending" aria-describedby="overview-counts"
        @click="select({ page: 'provider', anchor: 'provider-list' }, $event)">
        <span class="overview-heading" aria-hidden="true">
          <span class="overview-icon" v-html="ICONS.server"></span>
          <span class="overview-arrow" v-html="ICONS.chevronRight"></span>
        </span>
        <span id="overview-counts" class="overview-counts">
          <span class="overview-label">模型数</span>
          <span class="overview-value"><strong>{{ props.providersReady ? number.format(modelCount) : '—' }}</strong><span>个</span></span>
          <span class="overview-providers">供应商：{{ props.providersReady ? number.format(props.providers.length) : '—' }} 个</span>
        </span>
      </VBtn>
      <div class="overview-stat" role="group" aria-label="今日 Token，暂未统计">
        <span class="overview-label">今日 Token</span>
        <span class="overview-note">暂未统计</span>
      </div>
      <div class="overview-stat" role="group" aria-label="今日成本，暂未统计">
        <span class="overview-label">今日成本</span>
        <span class="overview-note">暂未统计</span>
      </div>
      <VBtn type="button" variant="flat" class="overview-link-card overview-double-card" :aria-label="`智能体：${props.libraryReady ? number.format(props.agentCount) : '未加载'} 个`"
        :aria-busy="!props.libraryReady" @click="select({ page: 'agent' }, $event)">
        <span class="overview-double-icon" aria-hidden="true" v-html="ICONS.bot"></span>
        <span class="overview-arrow" aria-hidden="true" v-html="ICONS.chevronRight"></span>
        <span class="overview-link-title">智能体</span>
        <span class="overview-double-count"><strong>{{ props.libraryReady ? number.format(props.agentCount) : '—' }}</strong><span>个</span></span>
      </VBtn>
      <VBtn type="button" variant="flat" class="overview-link-card overview-double-card" :aria-label="`提示词片段：${props.libraryReady ? number.format(props.segmentCount) : '未加载'} 个`"
        :aria-busy="!props.libraryReady" @click="select({ page: 'prompt' }, $event)">
        <span class="overview-double-icon" aria-hidden="true" v-html="ICONS.notebookPen"></span>
        <span class="overview-arrow" aria-hidden="true" v-html="ICONS.chevronRight"></span>
        <span class="overview-link-title">提示词片段</span>
        <span class="overview-double-count"><strong>{{ props.libraryReady ? number.format(props.segmentCount) : '—' }}</strong><span>个</span></span>
      </VBtn>
      <VBtn type="button" variant="flat" class="overview-link-card overview-toggle-card"
        :aria-label="`主题：${themeLabel}，点击在亮色、暗色、自动之间循环切换`" @click="cycleTheme">
        <span class="overview-link-title">主题</span>
        <strong>{{ themeLabel }}</strong>
        <span class="overview-toggle-icon" aria-hidden="true" v-html="ICONS.refresh"></span>
      </VBtn>
      <VBtn type="button" variant="flat" class="overview-link-card overview-toggle-card"
        :aria-label="`风格：${styleLabel}，点击在 Miuix 和 MD3 之间切换`" @click="toggleThemeStyle">
        <span class="overview-link-title">风格</span>
        <strong>{{ styleLabel }}</strong>
        <span class="overview-toggle-icon" aria-hidden="true" v-html="ICONS.refresh"></span>
      </VBtn>
      <VBtn type="button" variant="flat" class="overview-link-card overview-wide-card overview-performance"
        :aria-label="`性能：RAM ${ramLabel}，CPU ${cpuLabel}`" :aria-busy="performancePending"
        @click="select({ page: 'server' }, $event)">
        <span class="overview-link-title">性能</span>
        <span class="overview-metrics">
          <span class="overview-metric">
            <span>RAM</span>
            <strong>{{ ramLabel }}</strong>
            <span class="overview-meter" aria-hidden="true"><span :style="{ width: meterWidth(ramUsagePercent) }"></span></span>
          </span>
          <span class="overview-metric">
            <span>CPU</span>
            <strong>{{ cpuLabel }}</strong>
            <span class="overview-meter" aria-hidden="true"><span :style="{ width: meterWidth(cpuUsagePercent) }"></span></span>
          </span>
        </span>
        <span class="overview-arrow" aria-hidden="true" v-html="ICONS.chevronRight"></span>
        <span v-if="performanceError" class="overview-performance-error" role="status">状态暂不可用</span>
      </VBtn>
      <p v-if="props.providersError" class="overview-status" role="alert">{{ props.providersError }}。可进入渠道列表重试。</p>
      <p v-else-if="!props.providersReady" class="overview-status" role="status">正在读取模型与供应商数量…</p>
      <p v-if="props.libraryError" class="overview-status" role="status">{{ props.libraryError }}</p>
    </section>
    <p v-if="searching && !results.length" class="settings-list-note" role="status">没有找到匹配的设置。试试其他关键词。</p>
    <template v-else>
      <section v-for="group in visibleGroups" :key="group.label" class="settings-group">
        <h3>{{ group.label }}</h3>
        <ul class="settings-list" :aria-label="group.label">
          <li v-for="entry in group.entries" :key="entry.anchor ?? entry.page" class="settings-list-row">
            <VBtn type="button" variant="text" class="settings-list-entry" :aria-label="entry.label" @click="select(entry, $event)">
              <span class="settings-list-icon" aria-hidden="true" v-html="ICONS[entry.icon]"></span>
              <span class="settings-list-copy">
                <strong>{{ entry.label }}</strong>
                <span class="settings-list-note">{{ entry.desc }}</span>
              </span>
              <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
            </VBtn>
          </li>
        </ul>
      </section>
    </template>
    <VBtn v-if="props.mode === 'overview'" type="button" variant="tonal" class="settings-all-entry" @click="openAllSettings">
      <span class="settings-all-icon" aria-hidden="true" v-html="ICONS.list"></span>
      <span class="settings-all-label">全部设置</span>
      <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
    </VBtn>
  </section>
</template>

<style scoped>
 .settings-overview { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--chat-space); margin-block-end: calc(2.5 * var(--chat-space)); }
#app .overview-models { grid-row: span 2; min-width: 0; height: auto; padding: calc(2 * var(--chat-space)); border-radius: var(--md-shape-xl); background: var(--md-primary-container); color: var(--md-on-primary-container); text-align: start; letter-spacing: normal; text-transform: none; }
.overview-models :deep(.v-btn__content) { display: flex; flex-direction: column; align-items: stretch; justify-content: space-between; gap: var(--chat-space); width: 100%; min-width: 0; white-space: normal; }
 #app #settings-home .overview-models:focus-visible, #app #settings-home .overview-link-card:focus-visible, #app #settings-home .settings-all-entry:focus-visible { outline: 3px solid var(--md-primary); outline-offset: 2px; }
.overview-heading { display: flex; justify-content: space-between; align-items: center; }
.overview-icon, .overview-arrow, .settings-all-icon { display: inline-flex; flex: none; }
.overview-icon :deep(svg) { width: 1.7em; height: 1.7em; }
.overview-arrow :deep(svg), .settings-all-icon :deep(svg) { width: 1.2em; height: 1.2em; }
.overview-counts { display: flex; flex-direction: column; gap: calc(var(--chat-space) / 2); }
 .overview-stat { display: flex; min-width: 0; min-height: 4.3em; flex-direction: column; justify-content: center; gap: calc(var(--chat-space) / 3); padding: calc(1.1 * var(--chat-space)) calc(1.5 * var(--chat-space)); border-radius: var(--md-shape-xl); background: var(--md-surface-container-low); color: var(--md-on-surface); }
.overview-label, .overview-providers { font-size: var(--md-type-body-large); line-height: 1.4; overflow-wrap: anywhere; }
.overview-label, .overview-note { display: block; }
.overview-value { display: flex; flex-wrap: wrap; align-items: baseline; gap: calc(var(--chat-space) / 2); line-height: 1.2; }
.overview-value strong { min-width: 0; font-size: 2em; font-weight: 600; overflow-wrap: anywhere; }
.overview-counts .overview-value strong { font-size: 2.8em; }
.overview-providers { margin-block-start: var(--chat-space); }
.overview-note { color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); line-height: 1.5; }
 #app #settings-home .overview-link-card { position: relative; display: flex; width: 100%; min-width: 0; min-height: 5.3em; height: auto; flex-direction: column; align-items: flex-start; justify-content: center; gap: calc(var(--chat-space) / 2); padding: calc(1.5 * var(--chat-space)) calc(2 * var(--chat-space)); border-radius: var(--md-shape-xl); background: var(--md-surface-container-low); color: var(--md-on-surface); text-align: start; letter-spacing: normal; text-transform: none; }
.overview-link-card :deep(.v-btn__content) { display: flex; width: 100%; min-width: 0; flex-direction: column; align-items: flex-start; gap: calc(var(--chat-space) / 2); white-space: normal; }
.overview-link-title { color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); }
.overview-link-card strong { max-width: 100%; padding-inline-end: 1.5em; font-size: var(--md-type-title-small); font-weight: 600; line-height: 1.4; overflow-wrap: anywhere; }
 #app #settings-home .overview-link-card .overview-arrow { position: absolute; inset-inline-end: calc(2 * var(--chat-space)); top: 50%; transform: translateY(-50%); color: var(--md-on-surface-variant); }
 #app #settings-home .overview-double-card { grid-row: span 2; min-height: calc(2 * 5.3em + var(--chat-space)); padding: calc(2 * var(--chat-space)); }
 .overview-double-card :deep(.v-btn__content) { height: 100%; justify-content: space-between; gap: 0; }
 .overview-double-icon { display: inline-flex; color: var(--md-primary); }
 .overview-double-icon :deep(svg) { width: 1.5em; height: 1.5em; }
 .overview-double-card .overview-link-title { margin-block-start: auto; }
 .overview-double-count { display: inline-flex; align-items: baseline; gap: calc(var(--chat-space) / 3); color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); }
 #app #settings-home .overview-double-count strong { padding: 0; color: var(--md-on-surface); font-size: 2.25em; font-weight: 600; line-height: 1.15; }
 #app #settings-home .overview-double-card .overview-arrow { top: calc(2 * var(--chat-space) + 0.75em); transform: none; }
 #app #settings-home .overview-wide-card { grid-column: 1 / -1; min-height: 4.5em; }
.overview-performance-error { color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); }
 .overview-toggle-card .overview-link-title, .overview-toggle-card strong { padding-inline-end: 1.5em; }
 #app #settings-home .overview-toggle-card strong { font-size: var(--md-type-body-large); }
 .overview-toggle-icon { position: absolute; inset-inline-end: calc(2 * var(--chat-space)); top: 50%; display: inline-flex; transform: translateY(-50%); color: var(--md-on-surface-variant); }
 .overview-toggle-icon :deep(svg) { width: 1.15em; height: 1.15em; }
 .overview-performance :deep(.v-btn__content) { flex-direction: row; align-items: center; justify-content: space-between; gap: var(--chat-space); }
 .overview-metrics { display: grid; width: calc(100% - 1.5em); min-width: 0; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: calc(2 * var(--chat-space)); }
 .overview-metric { display: grid; min-width: 0; gap: calc(var(--chat-space) / 4); color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); line-height: 1.3; }
 .overview-metric strong { min-width: 0; overflow-wrap: anywhere; color: var(--md-on-surface); font-size: var(--md-type-body-medium); font-weight: 600; }
 .overview-meter { display: block; height: 0.25em; overflow: hidden; border-radius: 99px; background: var(--md-primary-container); }
 .overview-meter > span { display: block; height: 100%; border-radius: inherit; background: var(--md-primary); transition: width 180ms ease-out; }
 @media (prefers-reduced-motion: reduce) { .overview-meter > span { transition: none; } }
.overview-status { grid-column: 1 / -1; margin: 0; color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); }
.settings-all-icon { display: inline-flex; flex: none; }
.settings-all-icon :deep(svg) { width: 1.2em; height: 1.2em; }
#app .settings-all-entry { display: flex; width: 100%; min-width: 0; min-height: var(--md-touch-target); height: auto; justify-content: flex-start; gap: var(--chat-space); margin-block-start: var(--chat-space); padding-inline: var(--settings-inset); border-radius: var(--md-shape-xl); color: var(--md-on-surface); text-align: start; letter-spacing: normal; text-transform: none; }
.settings-all-entry :deep(.v-btn__content) { display: flex; flex: 1 1 auto; align-items: center; justify-content: flex-start; gap: var(--chat-space); white-space: normal; }
.settings-all-label { flex: 1 1 auto; min-width: 0; font-size: var(--md-type-body-large); }
</style>
