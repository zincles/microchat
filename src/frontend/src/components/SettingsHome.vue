<script setup lang="ts">
import { computed, shallowRef, useTemplateRef } from "vue";
import { VBtn, VTextField } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import { markdownTypes } from "../utils/prefs.ts";
import type { ProviderView } from "../api/types.ts";
import { searchSettings, SETTINGS_GROUPS, type SettingsLocation } from "../utils/settingsCatalog.ts";

const props = defineProps<{ providers: ProviderView[]; providersReady: boolean; providersPending: boolean; providersError: string; mode: "overview" | "all" }>();

const emit = defineEmits<{ select: [target: SettingsLocation]; allSettings: [event: MouseEvent] }>();
const query = shallowRef("");
const searchForm = useTemplateRef<HTMLFormElement>("searchForm");
const searching = computed(() => !!query.value.trim());
const modelCount = computed(() => props.providers.reduce((total, provider) => total + (provider.models?.length ?? 0), 0));
const number = new Intl.NumberFormat("zh-CN");
const results = computed(() => {
  const all = searchSettings(query.value, markdownTypes());
  return props.mode === "all" ? all : all.filter((entry) => entry.page !== "provider");
});
type Entry = SettingsLocation & { label: string; desc: string; icon: keyof typeof ICONS };
const directory: { label: string; entries: Entry[] }[] = SETTINGS_GROUPS.map(({ label, pages }) => ({
  label, entries: pages.map(({ id: page, ...entry }) => ({ page, ...entry })),
}));
const overviewDirectory = computed(() => directory
  .map((group) => ({ ...group, entries: group.entries.filter((entry) => entry.page !== "provider") }))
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
        <span class="overview-value" aria-hidden="true"><strong>—</strong><span>M</span></span>
        <span class="overview-note" aria-hidden="true">暂未统计</span>
      </div>
      <div class="overview-stat" role="group" aria-label="今日成本，暂未统计">
        <span class="overview-label">今日成本</span>
        <span class="overview-value" aria-hidden="true"><strong>—</strong><span>$</span></span>
        <span class="overview-note" aria-hidden="true">暂未统计</span>
      </div>
      <p v-if="props.providersError" class="overview-status" role="alert">{{ props.providersError }}。可进入渠道列表重试。</p>
      <p v-else-if="!props.providersReady" class="overview-status" role="status">正在读取模型与供应商数量…</p>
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
.settings-overview { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); grid-template-rows: repeat(2, auto); gap: var(--chat-space); margin-block-end: calc(2.5 * var(--chat-space)); }
#app .overview-models { grid-row: span 2; min-width: 0; height: auto; padding: calc(2 * var(--chat-space)); border-radius: var(--md-shape-xl); background: var(--md-primary-container); color: var(--md-on-primary-container); text-align: start; letter-spacing: normal; text-transform: none; }
.overview-models :deep(.v-btn__content) { display: flex; flex-direction: column; align-items: stretch; justify-content: space-between; gap: var(--chat-space); width: 100%; min-width: 0; white-space: normal; }
.overview-models:focus-visible { outline: 3px solid var(--md-primary); outline-offset: 2px; }
.overview-heading { display: flex; justify-content: space-between; align-items: center; }
.overview-icon, .overview-arrow { display: inline-flex; flex: none; }
.overview-icon :deep(svg) { width: 1.7em; height: 1.7em; }
.overview-arrow :deep(svg) { width: 1.2em; height: 1.2em; }
.overview-counts { display: flex; flex-direction: column; gap: calc(var(--chat-space) / 2); }
.overview-stat { min-width: 0; padding: calc(1.5 * var(--chat-space)) calc(2 * var(--chat-space)); border-radius: var(--md-shape-xl); background: var(--md-surface-container-low); color: var(--md-on-surface); }
.overview-label, .overview-providers { font-size: var(--md-type-body-large); line-height: 1.4; overflow-wrap: anywhere; }
.overview-label, .overview-note { display: block; }
.overview-value { display: flex; flex-wrap: wrap; align-items: baseline; gap: calc(var(--chat-space) / 2); line-height: 1.2; }
.overview-value strong { min-width: 0; font-size: 2em; font-weight: 600; overflow-wrap: anywhere; }
.overview-counts .overview-value strong { font-size: 2.8em; }
.overview-providers { margin-block-start: var(--chat-space); }
.overview-note { color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); line-height: 1.5; }
.overview-status { grid-column: 1 / -1; margin: 0; color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); }
.overview-models:focus-visible, .settings-all-entry:focus-visible { outline: 3px solid var(--md-primary); outline-offset: 2px; }
.settings-all-icon { display: inline-flex; flex: none; }
.settings-all-icon :deep(svg) { width: 1.2em; height: 1.2em; }
#app .settings-all-entry { display: flex; width: 100%; min-width: 0; min-height: var(--md-touch-target); height: auto; justify-content: flex-start; gap: var(--chat-space); margin-block-start: var(--chat-space); padding-inline: var(--settings-inset); border-radius: var(--md-shape-xl); color: var(--md-on-surface); text-align: start; letter-spacing: normal; text-transform: none; }
.settings-all-entry :deep(.v-btn__content) { display: flex; flex: 1 1 auto; align-items: center; justify-content: flex-start; gap: var(--chat-space); white-space: normal; }
.settings-all-label { flex: 1 1 auto; min-width: 0; font-size: var(--md-type-body-large); }
</style>
