<script setup lang="ts">
// 统一的轻量模态壳：VDialog + VCard，关闭/遮罩/Esc 都交给 Vuetify。
// 业务组件只提供 title / 正文 / actions，不再手写 .modal / .modal-box。
import { ref, watch } from "vue";
import { VCard, VCardActions, VCardText, VCardTitle, VDialog } from "vuetify/components";
import CloseButton from "./CloseButton.vue";

const props = withDefaults(defineProps<{
  title?: string;
  width?: string | number;
  maxHeight?: string;
}>(), {
  title: "",
  width: 560,
  maxHeight: "88vh",
});
const emit = defineEmits<{ close: [] }>();
const open = ref(true);
watch(open, (value) => { if (!value) emit("close"); });
</script>

<template>
  <!-- 遮罩只设一次透明度；MD3 保留原来 45% × 32% 的实际效果。 -->
  <VDialog v-model="open" attach="#app" :width="width" opacity="var(--v-miuix-window-dimming-opacity, 0.144)">
    <VCard class="modal-shell" elevation="3" :style="{ maxHeight }">
      <VCardTitle class="modal-shell-title">
        <slot name="title">{{ title }}</slot>
        <CloseButton @click="open = false" />
      </VCardTitle>
      <VCardText class="modal-shell-body">
        <slot />
      </VCardText>
      <VCardActions v-if="$slots.actions" class="modal-shell-actions">
        <slot name="actions" />
      </VCardActions>
    </VCard>
  </VDialog>
</template>

<style scoped>
.modal-shell { display: flex; flex-direction: column; overflow: hidden; }
.modal-shell:is(.v-theme--miuix-light, .v-theme--miuix-dark) {
  background-color: var(--md-surface-bright);
  border: 1px solid var(--md-outline-variant);
  border-radius: var(--v-miuix-dialog-radius);
}
.modal-shell-title { display: flex; align-items: center; justify-content: space-between; gap: 0.8em; font-size: var(--md-type-title-medium); }
.modal-shell-body { overflow-y: auto; overscroll-behavior: contain; }
.modal-shell-actions { gap: 0.4em; }
</style>
