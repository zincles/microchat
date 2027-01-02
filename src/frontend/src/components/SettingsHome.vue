<script setup lang="ts">
import { computed, onMounted, onUnmounted, shallowRef, useTemplateRef } from "vue";
import { VBtn, VTextField } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import { currentBackground } from "../utils/background.ts";
import { FEATURE_IDS } from "../utils/features.ts";
import {
  disabledFeatures, markdownPrefs, markdownTypes, previewOn, saveTheme, saveThemeStyle,
  SEND_OPTIONS, sendMode, textScale, themePref, themeStylePref,
} from "../utils/prefs.ts";
import SettingsOverviewItem from "./SettingsOverviewItem.vue";
import type { ProviderView } from "../api/types.ts";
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
  mode: "overview" | "all";
}>();


const emit = defineEmits<{ select: [target: SettingsLocation]; allSettings: [event: MouseEvent] }>();
const query = shallowRef("");
const searchForm = useTemplateRef<HTMLFormElement>("searchForm");
const searching = computed(() => !!query.value.trim());
const modelCount = computed(() => props.providers.reduce((total, provider) => total + (provider.models?.length ?? 0), 0));
const number = new Intl.NumberFormat("zh-CN");
const results = computed(() => searchSettings(query.value, markdownTypes()));
type Entry = SettingsLocation & { label: string; desc: string; icon: keyof typeof ICONS };
const directory: { label: string; entries: Entry[] }[] = SETTINGS_GROUPS.map(({ label, pages }) => ({
  label, entries: pages.map(({ id: page, ...entry }) => ({ page, ...entry })),
}));
const visibleGroups = computed(() => searching.value
  ? [{ label: "搜索结果", entries: results.value }]
  : props.mode === "all" ? directory : []);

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
  event.preventDefault();
  event.stopPropagation();
  query.value = "";
}
function restoreFocus(mode: "overview" | "all"): void {
  syncOverviewPrefs();
  const entry = lastEntry[mode];
  const label = entry?.getAttribute("aria-label");
  const replacement = label && searchForm.value?.parentElement?.querySelector<HTMLElement>(`button[aria-label="${CSS.escape(label)}"]`);
  (entry?.isConnected ? entry : replacement || searchForm.value?.querySelector("input"))?.focus();
}
defineExpose({ restoreFocus });

function readOverviewPrefs() {
  const send = sendMode();
  return {
    mode: themePref(),
    style: themeStylePref(),
    send: SEND_OPTIONS.find(option => option.value === send)?.shortLabel ?? send,
    scale: `${Math.round(textScale() * 100)}%`,
    inputPreview: previewOn() ? "已开启" : "已关闭",
    messageFormat: markdownPrefs().enabled === false ? "原文" : "Markdown",
    background: currentBackground() ? "自定义图片" : "纯色",
    sidebarFeatures: `已显示 ${FEATURE_IDS.length - disabledFeatures().length} 项`,
  };
}
const prefs = shallowRef(readOverviewPrefs());
function syncOverviewPrefs(): void {
  prefs.value = readOverviewPrefs();
}
onMounted(() => {
  syncOverviewPrefs();
  window.addEventListener("mc-theme-changed", syncOverviewPrefs);
});
onUnmounted(() => window.removeEventListener("mc-theme-changed", syncOverviewPrefs));
const themeLabel = computed(() => prefs.value.mode === "auto" ? "自动" : prefs.value.mode === "dark" ? "暗色" : "亮色");
const themeIcon = computed(() => prefs.value.mode === "auto" ? "themeAuto" : prefs.value.mode === "dark" ? "moon" : "sun");
const styleLabel = computed(() => prefs.value.style === "miuix" ? "Miuix" : "MD3");
function cycleTheme(): void {
  const modes = ["light", "dark", "auto"] as const;
  const current = modes.indexOf(themePref());
  saveTheme(modes[(current + 1) % modes.length]);
}
function toggleThemeStyle(): void {
  saveThemeStyle(themeStylePref() === "miuix" ? "md3" : "miuix");
}

const channels = computed(() => props.providersReady ? number.format(props.providers.length) : "—");
const models = computed(() => props.providersReady ? number.format(modelCount.value) : "—");
</script>


<template>
  <section id="settings-home" class="panel">
    <form ref="searchForm" class="settings-search" role="search" @submit.prevent="selectFirst">
      <VTextField v-model="query" id="settings-query" type="search" variant="solo-filled" density="compact"
        flat rounded="lg" hide-details aria-label="搜索设置" placeholder="搜索设置"
        @keydown.esc="clearSearch">
        <template #prepend-inner><span class="settings-search-icon" aria-hidden="true" v-html="ICONS.search"></span></template>
      </VTextField>
    </form>
    <section v-if="props.mode === 'overview' && !searching" class="settings-overview" aria-label="常用设置">
      <ul class="overview-grid">
        <li class="channel-tile">
          <div class="channel-main">
            <VBtn type="button" variant="text" class="manage-channel" aria-label="查看渠道列表"
              :aria-busy="props.providersPending" :aria-description="props.providersReady ? `渠道 ${channels} 个 · 模型 ${models} 个` : props.providersError || '正在读取渠道与模型数量'"
              @click="select({ page: 'provider', anchor: 'provider-list' }, $event)">
              <span class="channel-title">
                <span class="overview-icon" aria-hidden="true" v-html="ICONS.server"></span>
                管理渠道
                <span class="channel-arrow overview-icon" aria-hidden="true" v-html="ICONS.chevronRight"></span>
              </span>
              <span class="channel-counts">
                <span><strong>{{ channels }}</strong>渠道</span>
                <span><strong>{{ models }}</strong>模型</span>
              </span>
            </VBtn>
            <VBtn type="button" color="primary" variant="flat" class="add-channel"
              @click="select({ page: 'provider', anchor: 'provider-create' }, $event)">
              <span class="overview-icon" aria-hidden="true" v-html="ICONS.plus"></span>新建渠道
            </VBtn>
          </div>
          <div class="channel-links">
            <VBtn type="button" variant="text" @click="select({ page: 'chat', anchor: 'default-model' }, $event)">
              新会话默认模型<span class="overview-icon" aria-hidden="true" v-html="ICONS.chevronRight"></span>
            </VBtn>
            <VBtn type="button" variant="text" @click="select({ page: 'provider', anchor: 'global-model-rules' }, $event)">
              全局模型规则<span class="overview-icon" aria-hidden="true" v-html="ICONS.chevronRight"></span>
            </VBtn>
          </div>
        </li>
        <SettingsOverviewItem tile="count" label="智能体" icon="bot" :value="props.libraryReady ? number.format(props.agentCount) : undefined"
          :busy="!props.libraryReady && !props.libraryError" @activate="select({ page: 'agent' }, $event)" />
        <SettingsOverviewItem tile="count" label="提示词片段" icon="notebookPen" :value="props.libraryReady ? number.format(props.segmentCount) : undefined"
          :busy="!props.libraryReady && !props.libraryError" @activate="select({ page: 'prompt' }, $event)" />
        <SettingsOverviewItem tile="cycle" label="颜色模式" :icon="themeIcon" :value="themeLabel"
          :aria-label="`颜色模式：${themeLabel}，点击在亮色、暗色、自动之间循环切换`" @activate="cycleTheme" />
        <SettingsOverviewItem tile="cycle" label="界面风格" icon="sliders" :value="styleLabel"
          :aria-label="`界面风格：${styleLabel}，点击在 Miuix 和 MD3 之间切换`" @activate="toggleThemeStyle" />
        <SettingsOverviewItem tile="wide" label="发送方式" icon="send" :value="prefs.send" @activate="select({ page: 'appearance', anchor: 'send-mode' }, $event)" />
        <SettingsOverviewItem tile="wide" label="界面缩放" icon="textSize" :value="prefs.scale" @activate="select({ page: 'appearance', anchor: 'scale' }, $event)" />
      </ul>
      <p v-if="props.providersError" class="overview-status" role="alert">{{ props.providersError }}。可进入渠道列表重试。</p>
      <p v-else-if="!props.providersReady" class="overview-status" role="status">正在读取渠道与模型数量…</p>
      <p v-if="props.libraryError" class="overview-status" role="status">{{ props.libraryError }}</p>
      <div class="overview-groups">
        <section class="settings-group">
          <h3>对话与输入</h3>
          <ul class="settings-list">
            <SettingsOverviewItem label="输入时预览" icon="panelRight" :value="prefs.inputPreview" @activate="select({ page: 'appearance', anchor: 'input-preview' }, $event)" />
            <SettingsOverviewItem label="消息格式" icon="file" :value="prefs.messageFormat" @activate="select({ page: 'appearance', anchor: 'markdown-enabled' }, $event)" />
          </ul>
        </section>
        <section class="settings-group">
          <h3>外观</h3>
          <ul class="settings-list">
            <SettingsOverviewItem label="聊天背景" icon="image" :value="prefs.background" @activate="select({ page: 'appearance', anchor: 'background' }, $event)" />
            <SettingsOverviewItem label="侧栏功能" icon="panelLeft" :value="prefs.sidebarFeatures" @activate="select({ page: 'features', anchor: 'features' }, $event)" />
          </ul>
        </section>
      </div>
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
    <footer v-show="props.mode === 'overview'" class="overview-footer">
      <VBtn type="button" variant="text" class="settings-all-entry" @click="openAllSettings">
        全部设置 <span class="overview-icon" aria-hidden="true" v-html="ICONS.chevronRight"></span>
      </VBtn>
    </footer>
  </section>
</template>

<style scoped>
#settings-home { display: flex; flex-direction: column; }
.overview-footer {
  margin-block-start: auto;
  padding-block-start: var(--settings-inset);
  text-align: center;
}
#app .settings-all-entry, #app .add-channel {
  flex: none;
  min-height: var(--md-touch-target);
  padding-inline: .9em;
  border-radius: var(--md-shape-md);
  letter-spacing: normal;
  text-transform: none;
}
#app .settings-all-entry { color: var(--md-primary); }
.overview-icon { display: inline-flex; }
.overview-icon :deep(svg) { width: 1.1em; height: 1.1em; }
.add-channel :deep(.v-btn__content), .settings-all-entry :deep(.v-btn__content) { gap: .35em; }
.settings-overview { container: overview / inline-size; }
.overview-grid, .overview-groups { display: grid; gap: calc(1.5 * var(--chat-space)); }
.overview-grid {
  grid-template-columns: repeat(2, minmax(0, 1fr));
  margin: 0;
  padding: 0;
  list-style: none;
}
.channel-tile, .overview-groups .settings-list {
  border: 1px solid var(--line);
  border-radius: var(--md-shape-lg);
  overflow: clip;
}
.channel-tile {
  grid-column: 1 / -1;
  display: flex;
  min-width: 0;
  flex-direction: column;
  background: color-mix(in srgb, var(--md-primary-container) 65%, var(--md-surface-container-low));
  color: var(--md-on-primary-container);
}
.channel-main {
  display: grid;
  flex: 1;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: start;
  gap: var(--chat-space);
  padding: var(--settings-inset);
}
#app .manage-channel {
  display: flex;
  align-self: stretch;
  min-width: 0;
  min-height: var(--md-touch-target);
  height: auto;
  padding: 0 .25em;
  color: inherit;
  font-size: inherit;
  text-align: start;
  letter-spacing: normal;
  border-radius: var(--md-shape-md);
}
.manage-channel :deep(.v-btn__content) {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-content: space-between;
  gap: var(--settings-inset);
  width: 100%;
  white-space: normal;
}
.channel-title { display: flex; align-items: center; gap: .45em; min-height: var(--md-touch-target); font-weight: 600; font-size: var(--md-type-title-medium); }
.channel-title .channel-arrow { font-size: .8em; }
.channel-counts { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--chat-space); }
.channel-counts > span { display: grid; gap: .25em; font-size: var(--md-type-label-large); font-weight: 400; }
.channel-counts strong { font-size: 2.25em; font-weight: 600; line-height: 1; overflow-wrap: anywhere; }
.channel-links {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 7.5em), 1fr));
  border-top: 1px solid var(--line);
}
#app .channel-links .v-btn {
  min-width: 0;
  min-height: var(--md-touch-target);
  height: auto;
  padding: var(--chat-space);
  border-radius: 0;
  color: inherit;
  font-size: var(--md-type-label-large);
  text-transform: none;
  letter-spacing: normal;
}
.channel-links :deep(.v-btn__content) { gap: .35em; white-space: normal; text-wrap: balance; }
.overview-groups { grid-template-columns: repeat(auto-fit, minmax(min(100%, 18.5em), 1fr)); margin-top: calc(3 * var(--chat-space)); }
.overview-groups .settings-group { min-width: 0; margin-bottom: 0; }
@container overview (min-width: 38em) {
  .overview-grid { grid-template-columns: repeat(4, minmax(0, 1fr)); }
  .channel-tile { grid-column: span 2; grid-row: span 2; }
}
@container overview (max-width: 20em) {
  .channel-main { padding: calc(1.25 * var(--chat-space)); }
  #app .add-channel { padding-inline: .55em; }
  .channel-title .overview-icon, .channel-links .overview-icon { display: none; }
  .channel-links { grid-template-columns: repeat(auto-fit, minmax(min(100%, 6.8em), 1fr)); }
}
@container overview (max-width: 14em) {
  .overview-grid, .channel-main { grid-template-columns: minmax(0, 1fr); }
  .add-channel { justify-self: start; }
}
#settings-home .overview-groups h3 { padding-inline: .25em; margin-bottom: var(--chat-space); }
.overview-status { margin: var(--chat-space) var(--settings-inset) 0; color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); }
#app #settings-home :deep(button:focus-visible) { outline: 2px solid var(--md-primary); outline-offset: -3px; }
</style>
