<script setup lang="ts">
import { VBtn } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";

defineProps<{
  label: string;
  icon: keyof typeof ICONS;
  value?: string;
  ariaLabel?: string;
  busy?: boolean;
  cycle?: boolean;
}>();
const emit = defineEmits<{ activate: [event: MouseEvent] }>();
</script>

<template>
  <li class="settings-list-row overview-row">
    <VBtn class="settings-list-entry" type="button" variant="text" :aria-label="ariaLabel ?? label"
      :aria-description="ariaLabel ? undefined : value" :aria-busy="busy" @click="emit('activate', $event)">
      <span class="row-icon" aria-hidden="true" v-html="ICONS[icon]"></span>
      <span class="row-label">{{ label }}</span>
      <span v-if="value" class="row-value">{{ value }}</span>
      <span class="row-end" aria-hidden="true" v-html="cycle ? ICONS.refresh : ICONS.chevronRight"></span>
    </VBtn>
  </li>
</template>

<style scoped>
#app .overview-row .settings-list-entry {
  min-height: max(var(--md-touch-target), 3.6em);
  padding: var(--chat-space) var(--settings-inset);
  font-size: inherit;
  text-transform: none;
}
.overview-row + .overview-row::before { inset-inline-start: calc(var(--settings-inset) + 2em); border-color: var(--line); }
.overview-row :deep(.v-btn__content) { gap: .75em; }
.row-label { flex: 1; min-width: 0; font-weight: 500; }
.row-value { min-width: 0; text-align: end; font-size: var(--md-type-label-large); }
.row-icon, .row-end { display: inline-flex; flex: none; }
.row-icon, .row-end, .row-value { color: var(--md-on-surface-variant); }
.row-icon :deep(svg) { width: 1.25em; height: 1.25em; }
.row-end :deep(svg) { width: 1em; height: 1em; }
</style>
