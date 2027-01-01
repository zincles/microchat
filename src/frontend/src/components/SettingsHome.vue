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
import SettingsOverviewRow from "./SettingsOverviewRow.vue";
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

const agentCountLabel = computed(() => props.libraryReady ? `${number.format(props.agentCount)} 个` : "—");
const segmentCountLabel = computed(() => props.libraryReady ? `${number.format(props.segmentCount)} 个` : "—");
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
      <div class="channel-panel">
        <div class="channel-head">
          <VBtn type="button" variant="text" class="manage-channel" aria-label="查看渠道列表"
            :aria-busy="props.providersPending" aria-describedby="overview-counts"
            @click="select({ page: 'provider', anchor: 'provider-list' }, $event)">
            <span class="channel-symbol" aria-hidden="true" v-html="ICONS.server"></span>
            <span class="channel-copy">
              <strong>管理渠道 <span class="overview-icon" aria-hidden="true" v-html="ICONS.chevronRight"></span></strong>
              <span id="overview-counts">渠道 {{ props.providersReady ? number.format(props.providers.length) : '—' }} 个 · 模型 {{ props.providersReady ? number.format(modelCount) : '—' }} 个</span>
            </span>
          </VBtn>
          <VBtn type="button" color="primary" variant="flat" class="add-channel"
            @click="select({ page: 'provider', anchor: 'provider-create' }, $event)">
            <span class="overview-icon" aria-hidden="true" v-html="ICONS.plus"></span>新建渠道
          </VBtn>
        </div>
        <ul class="settings-list channel-default">
          <SettingsOverviewRow label="新会话默认模型" icon="chat" @activate="select({ page: 'chat', anchor: 'default-model' }, $event)" />
        </ul>
      </div>
      <p v-if="props.providersError" class="overview-status" role="alert">{{ props.providersError }}。可进入渠道列表重试。</p>
      <p v-else-if="!props.providersReady" class="overview-status" role="status">正在读取渠道与模型数量…</p>
      <div class="overview-groups">
        <section class="settings-group">
          <h3>对话与输入</h3>
          <ul class="settings-list">
            <SettingsOverviewRow label="智能体" icon="bot" :value="agentCountLabel" :busy="!props.libraryReady"
              :aria-label="`智能体：${props.libraryReady ? agentCountLabel : '未加载'}`" @activate="select({ page: 'agent' }, $event)" />
            <SettingsOverviewRow label="提示词片段" icon="notebookPen" :value="segmentCountLabel" :busy="!props.libraryReady"
              :aria-label="`提示词片段：${props.libraryReady ? segmentCountLabel : '未加载'}`" @activate="select({ page: 'prompt' }, $event)" />
            <SettingsOverviewRow label="发送方式" icon="send" :value="prefs.send" @activate="select({ page: 'appearance', anchor: 'send-mode' }, $event)" />
            <SettingsOverviewRow label="输入时预览" icon="panelRight" :value="prefs.inputPreview" @activate="select({ page: 'appearance', anchor: 'input-preview' }, $event)" />
            <SettingsOverviewRow label="消息格式" icon="file" :value="prefs.messageFormat" @activate="select({ page: 'appearance', anchor: 'markdown-enabled' }, $event)" />
          </ul>
          <p v-if="props.libraryError" class="overview-status" role="status">{{ props.libraryError }}</p>
        </section>
        <section class="settings-group">
          <h3>外观</h3>
          <ul class="settings-list">
            <SettingsOverviewRow label="颜色模式" :icon="themeIcon" :value="themeLabel" cycle
              :aria-label="`颜色模式：${themeLabel}，点击在亮色、暗色、自动之间循环切换`" @activate="cycleTheme" />
            <SettingsOverviewRow label="界面风格" icon="sliders" :value="styleLabel" cycle
              :aria-label="`界面风格：${styleLabel}，点击在 Miuix 和 MD3 之间切换`" @activate="toggleThemeStyle" />
            <SettingsOverviewRow label="界面缩放" icon="textSize" :value="prefs.scale" @activate="select({ page: 'appearance', anchor: 'scale' }, $event)" />
            <SettingsOverviewRow label="聊天背景" icon="image" :value="prefs.background" @activate="select({ page: 'appearance', anchor: 'background' }, $event)" />
            <SettingsOverviewRow label="侧栏功能" icon="panelLeft" :value="prefs.sidebarFeatures" @activate="select({ page: 'features', anchor: 'features' }, $event)" />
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
.channel-panel, .overview-groups .settings-list {
  background: var(--md-surface-container-low);
  border: 1px solid var(--line);
  border-radius: var(--md-shape-lg);
  overflow: clip;
}
.channel-head {
  display: flex;
  flex-wrap: wrap;
  gap: var(--chat-space);
  align-items: center;
  padding: var(--settings-inset);
  background: color-mix(in srgb, var(--md-primary-container) 22%, var(--md-surface-container-low));
}
#app .manage-channel {
  flex: 1 1 10em;
  min-width: 0;
  min-height: var(--md-touch-target);
  height: auto;
  padding: .25em;
  color: var(--md-on-surface);
  text-align: start;
  letter-spacing: normal;
  border-radius: var(--md-shape-md);
}
.manage-channel :deep(.v-btn__content) {
  width: 100%;
  display: flex;
  justify-content: flex-start;
  gap: .85em;
  white-space: normal;
}
.channel-symbol {
  flex: none;
  display: grid;
  place-items: center;
  width: 3.1em;
  aspect-ratio: 1;
  border-radius: var(--md-shape-md);
  background: var(--md-primary-container);
  color: var(--md-on-primary-container);
}
.channel-symbol :deep(svg) { width: 1.55em; height: 1.55em; }
.channel-copy { display: grid; min-width: 0; gap: .25em; }
.channel-copy strong { display: flex; align-items: center; gap: .25em; font-size: 1.2em; font-weight: 600; }
.channel-copy strong .overview-icon { font-size: .75em; color: var(--md-on-surface-variant); }
#overview-counts, .overview-status { color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); }
.channel-default { border-radius: 0; }
.overview-groups {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 18.5em), 1fr));
  gap: var(--settings-inset);
  margin-top: calc(3 * var(--chat-space));
}
.overview-groups .settings-group { min-width: 0; margin-bottom: 0; }
#settings-home .overview-groups h3 { padding-inline: .25em; margin-bottom: var(--chat-space); }
.overview-status { margin: var(--chat-space) var(--settings-inset) 0; }
#app #settings-home :deep(button:focus-visible) { outline: 2px solid var(--md-primary); outline-offset: -3px; }
</style>
