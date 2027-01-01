<script setup lang="ts">
import { computed, onMounted, onUnmounted, shallowRef, useTemplateRef } from "vue";
import { VBtn, VTextField } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import { markdownTypes, saveTheme, saveThemeStyle, themePref, themeStylePref } from "../utils/prefs.ts";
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
  const entry = lastEntry[mode];
  const label = entry?.getAttribute("aria-label");
  const replacement = label && searchForm.value?.parentElement?.querySelector<HTMLElement>(`button[aria-label="${CSS.escape(label)}"]`);
  (entry?.isConnected ? entry : replacement || searchForm.value?.querySelector("input"))?.focus();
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

const shortcuts = [
  { label: "新建渠道", page: "provider", anchor: "provider-create", icon: "plus" },
  { label: "新会话默认模型", page: "chat", anchor: "default-model", icon: "chat" },
  { label: "发送方式", page: "appearance", anchor: "send-mode", icon: "send" },
  { label: "界面缩放", page: "appearance", anchor: "scale", icon: "sliders" },
] as const satisfies ReadonlyArray<SettingsLocation & { label: string; icon: keyof typeof ICONS }>;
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
    <section v-if="props.mode === 'overview' && !searching" class="settings-overview" aria-label="常用设置">
      <VBtn type="button" variant="flat" class="overview-card overview-models" aria-label="查看渠道列表"
        :aria-busy="props.providersPending" aria-describedby="overview-counts"
        @click="select({ page: 'provider', anchor: 'provider-list' }, $event)">
        <strong>管理渠道</strong>
        <span id="overview-counts">渠道 {{ props.providersReady ? number.format(props.providers.length) : '—' }} 个 · 模型 {{ props.providersReady ? number.format(modelCount) : '—' }} 个</span>
      </VBtn>
      <VBtn v-for="entry in shortcuts" :key="entry.anchor" type="button" variant="tonal" class="overview-card"
        @click="select(entry, $event)">
        <span class="overview-icon" aria-hidden="true" v-html="ICONS[entry.icon]"></span>
        {{ entry.label }}
      </VBtn>
      <VBtn type="button" variant="flat" class="overview-card" :aria-label="`智能体：${props.libraryReady ? number.format(props.agentCount) : '未加载'} 个`"
        :aria-busy="!props.libraryReady" @click="select({ page: 'agent' }, $event)">
        <span class="overview-icon" aria-hidden="true" v-html="ICONS.bot"></span>
        智能体 <strong>{{ props.libraryReady ? number.format(props.agentCount) : '—' }} 个</strong>
      </VBtn>
      <VBtn type="button" variant="flat" class="overview-card" :aria-label="`提示词片段：${props.libraryReady ? number.format(props.segmentCount) : '未加载'} 个`"
        :aria-busy="!props.libraryReady" @click="select({ page: 'prompt' }, $event)">
        <span class="overview-icon" aria-hidden="true" v-html="ICONS.notebookPen"></span>
        提示词片段 <strong>{{ props.libraryReady ? number.format(props.segmentCount) : '—' }} 个</strong>
      </VBtn>
      <VBtn type="button" variant="flat" class="overview-card"
        :aria-label="`主题：${themeLabel}，点击在亮色、暗色、自动之间循环切换`" @click="cycleTheme">
        <span>主题</span>
        <strong>{{ themeLabel }}</strong>
        <span class="overview-icon" aria-hidden="true" v-html="ICONS.refresh"></span>
      </VBtn>
      <VBtn type="button" variant="flat" class="overview-card"
        :aria-label="`风格：${styleLabel}，点击在 Miuix 和 MD3 之间切换`" @click="toggleThemeStyle">
        <span>风格</span>
        <strong>{{ styleLabel }}</strong>
        <span class="overview-icon" aria-hidden="true" v-html="ICONS.refresh"></span>
      </VBtn>
      <p v-if="props.providersError" class="overview-status" role="alert">{{ props.providersError }}。可进入渠道列表重试。</p>
      <p v-else-if="!props.providersReady" class="overview-status" role="status">正在读取模型与供应商数量…</p>
      <p v-if="props.libraryError" class="overview-status" role="status">{{ props.libraryError }}</p>
    </section>
    <VBtn v-show="props.mode === 'overview'" type="button" variant="text" class="settings-all-entry" @click="openAllSettings">
      全部设置
      <span class="overview-icon" aria-hidden="true" v-html="ICONS.chevronRight"></span>
    </VBtn>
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
  </section>
</template>

<style scoped>
.settings-overview { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--chat-space); }
#app .overview-card, #app .settings-all-entry {
  height: auto;
  min-height: var(--md-touch-target);
  min-width: 0;
  padding: var(--chat-space) calc(1.5 * var(--chat-space));
  border-radius: var(--md-shape-xl);
  letter-spacing: normal;
  text-transform: none;
}
#app .overview-models, .overview-status { grid-column: 1 / -1; }
#app .overview-models { background: var(--md-primary-container); color: var(--md-on-primary-container); }
.overview-card :deep(.v-btn__content), .settings-all-entry :deep(.v-btn__content) {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: var(--chat-space);
  white-space: normal;
  overflow-wrap: anywhere;
}
.overview-models :deep(.v-btn__content) { width: 100%; justify-content: space-between; }
#overview-counts { font-size: var(--md-type-label-large); }
.overview-icon { display: inline-flex; color: var(--md-primary); }
.overview-icon :deep(svg) { width: 1em; height: 1em; }
.overview-status { margin: 0; color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); }
#app .settings-all-entry { width: 100%; margin-block: var(--chat-space); }
#app #settings-home button:focus-visible { outline: 3px solid var(--md-primary); outline-offset: 2px; }
</style>
