<script setup lang="ts">
import CloseButton from "./CloseButton.vue";

defineProps<{ detail: string }>();
const emit = defineEmits<{ dismiss: [] }>();
</script>

<template>
  <div class="chat-turn-error">
    <div class="chat-turn-error-copy" role="alert">
      <strong>模型调用失败</strong>
      <p>{{ detail }}</p>
    </div>
    <CloseButton label="关闭错误提示" @click="emit('dismiss')" />
  </div>
</template>

<style scoped>
.chat-turn-error {
  display: flex;
  align-items: flex-start;
  gap: var(--chat-space);
  margin-block-start: var(--chat-space);
  padding: var(--chat-space) calc(1.5 * var(--chat-space));
  border: 1px solid color-mix(in srgb, var(--md-error) 42%, var(--md-outline-variant));
  border-radius: var(--md-shape-md);
  background: color-mix(in srgb, var(--md-error-container) 42%, var(--md-surface-container-low));
  color: var(--md-on-surface);
}
.chat-turn-error-copy { flex: 1; min-width: 0; line-height: 1.5; }
.chat-turn-error-copy strong { color: var(--md-error); }
.chat-turn-error-copy p { margin: calc(var(--chat-space) / 2) 0 0; white-space: pre-wrap; overflow-wrap: anywhere; }
@media (prefers-reduced-motion: no-preference) {
  .chat-turn-error { animation: md-fade-in var(--md-dur-200) var(--md-ease-standard); }
}
</style>
