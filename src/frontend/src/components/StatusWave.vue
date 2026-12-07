<script setup lang="ts">
import { computed } from "vue";

const props = withDefaults(defineProps<{ text: string; active?: boolean }>(), { active: true });
const characters = computed(() => Array.from(props.text));
</script>

<template>
  <span>
    <template v-if="active">
      <span class="d-sr-only">{{ text }}</span>
      <span aria-hidden="true"><span v-for="(character, index) in characters" :key="index"
        class="status-wave-character" :style="{ animationDelay: `${(index % 10 - 10) * 100}ms` }">{{ character }}</span></span>
    </template>
    <template v-else>{{ text }}</template>
  </span>
</template>

<style scoped>
@property --microchat-status-wave-phase {
  syntax: "<angle>";
  inherits: false;
  initial-value: 0turn;
}

@media (prefers-reduced-motion: no-preference) and (forced-colors: none) {
  .status-wave-character {
    opacity: calc(0.75 + 0.25 * cos(var(--microchat-status-wave-phase, 0turn)));
    animation: status-wave 1s linear infinite;
  }
}

@keyframes status-wave {
  to { --microchat-status-wave-phase: 1turn; }
}
</style>
