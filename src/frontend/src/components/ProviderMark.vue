<script setup lang="ts">
import { computed } from "vue";
import { MODEL_ICON_IDS } from "../utils/modelIcons.ts";
import ModelIcon from "./ModelIcon.vue";

const props = defineProps<{ vendor?: string | null; name?: string | null }>();
const vendorIcons: Record<string, string> = { openai: "gpt", google: "gemini", anthropic: "claude", xai: "grok" };
const vendor = computed(() => props.vendor?.trim().toLowerCase() ?? "");
const icon = computed(() => {
  const id = vendorIcons[vendor.value] ?? vendor.value;
  return MODEL_ICON_IDS.includes(id) ? id : "";
});
</script>

<template>
  <span class="provider-mark" aria-hidden="true">
    <ModelIcon v-if="icon" :icon="icon" :brand="name" />
    <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
      <g v-if="vendor === 'strategy'">
        <circle cx="6" cy="12" r="2" /><circle cx="18" cy="6" r="2" /><circle cx="18" cy="18" r="2" />
        <path d="M8 12h2c3 0 2-6 6-6m-6 6c3 0 2 6 6 6" />
      </g>
      <g v-else-if="['ollama', 'lmstudio', 'dummy'].includes(vendor)">
        <rect x="3" y="4" width="18" height="13" rx="2" /><path d="M12 17v3m-4 0h8" />
      </g>
      <path v-else d="M9 14l6-6m-4-1 2-2a4 4 0 0 1 6 6l-2 2m-4 4-2 2a4 4 0 0 1-6-6l2-2" />
    </svg>
  </span>
</template>

<style scoped>
.provider-mark {
  display: inline-grid;
  place-items: center;
  width: 2.25em;
  height: 2.25em;
  flex: none;
  border-radius: var(--md-shape-sm);
  background: var(--md-surface-container-high);
  color: var(--md-on-surface-variant);
}
.provider-mark svg { width: 1.35em; height: 1.35em; }
</style>
