<script setup lang="ts">
import { computed } from "vue";
import { VBtn } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";

const props = defineProps<{
  label: string;
  icon: keyof typeof ICONS;
  value?: string;
  tile?: "count" | "cycle" | "wide";
  ariaLabel?: string;
  busy?: boolean;
}>();
const emit = defineEmits<{ activate: [event: MouseEvent] }>();
const accessibleName = computed(() => {
  if (props.tile === "count") return `${props.label}：${props.value === undefined ? "未加载" : props.value + " 个"}`;
  return props.ariaLabel ?? props.label;
});
</script>

<template>
  <li :class="tile ? ['overview-tile', 'tile-' + tile] : 'settings-list-row overview-row'">
    <VBtn :class="tile ? 'tile-entry' : 'settings-list-entry'" type="button" variant="text" :aria-label="accessibleName"
      :aria-description="tile === 'count' || ariaLabel ? undefined : value" :aria-busy="busy" @click="emit('activate', $event)">
      <span class="item-icon" aria-hidden="true" v-html="ICONS[icon]"></span>
      <span class="item-label">{{ label }}</span>
      <span class="item-value">{{ value ?? '—' }}<small v-if="tile === 'count' && value !== undefined">个</small></span>
      <span class="item-action" aria-hidden="true" v-html="tile === 'cycle' ? ICONS.refresh : ICONS.chevronRight"></span>
    </VBtn>
  </li>
</template>

<style scoped>
.item-icon, .item-action { display: inline-flex; flex: none; }
.item-icon, .item-action, .item-value { color: var(--md-on-surface-variant); }
.item-icon :deep(svg) { width: 1.25em; height: 1.25em; }
.item-action :deep(svg) { width: 1em; height: 1em; }
.item-label { min-width: 0; font-weight: 500; }
.item-value { min-width: 0; overflow-wrap: anywhere; }

#app .overview-row .settings-list-entry {
  min-height: max(var(--md-touch-target), 3.6em);
  padding: var(--chat-space) var(--settings-inset);
  font-size: inherit;
  text-transform: none;
}
.overview-row + .overview-row::before { inset-inline-start: calc(var(--settings-inset) + 2em); border-color: var(--line); }
.overview-row :deep(.v-btn__content) { gap: .75em; }
.overview-row .item-label { flex: 1; }
.overview-row .item-value { text-align: end; font-size: var(--md-type-label-large); }

.overview-tile { display: flex; min-width: 0; }
#app .tile-entry {
  display: flex;
  align-items: stretch;
  width: 100%;
  min-width: 0;
  min-height: max(var(--md-touch-target), 5.45em);
  height: auto;
  padding: var(--settings-inset);
  border: 1px solid var(--line);
  border-radius: var(--md-shape-lg);
  background: var(--md-surface-container-low);
  color: var(--md-on-surface);
  font-size: inherit;
  letter-spacing: normal;
  text-align: start;
  text-transform: none;
}
.tile-entry :deep(.v-btn__content) {
  display: grid;
  width: 100%;
  min-width: 0;
  grid-template-areas: "icon label action" "value value value";
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-content: space-between;
  align-items: center;
  gap: .6em .5em;
  white-space: normal;
}
.overview-tile .item-icon { grid-area: icon; color: var(--md-primary); }
.overview-tile .item-label { grid-area: label; font-size: var(--md-type-label-large); }
.overview-tile .item-action { grid-area: action; }
.overview-tile .item-value { grid-area: value; color: var(--md-on-surface); font-size: 1.2em; font-weight: 550; line-height: 1.2; }
#app .tile-count .tile-entry { background: color-mix(in srgb, var(--md-secondary-container) 25%, var(--md-surface-container-low)); }
.tile-count .item-value { font-size: 2em; font-weight: 600; }
.tile-count .item-value small { margin-inline-start: .4em; font-size: .43em; font-weight: 400; color: var(--md-on-surface-variant); }
@container overview (max-width: 20em) {
  #app .tile-entry { padding: calc(1.25 * var(--chat-space)); }
  .tile-entry :deep(.v-btn__content) {
    grid-template-areas: "icon action" "label label" "value value";
    grid-template-columns: minmax(0, 1fr) auto;
    row-gap: .3em;
  }
}
@container overview (min-width: 38em) {
  .tile-wide { grid-column: span 2; }
  #app .tile-wide .tile-entry { min-height: max(var(--md-touch-target), 3.8em); }
  .tile-wide :deep(.v-btn__content) {
    grid-template-areas: "icon label value action";
    grid-template-columns: auto minmax(0, 1fr) auto auto;
    align-content: center;
  }
}
</style>
