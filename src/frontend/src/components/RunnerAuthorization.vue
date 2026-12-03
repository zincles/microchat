<script setup lang="ts">
import { shallowRef } from "vue";
import { VBtn } from "vuetify/components";

const { submitLabel } = defineProps<{ submitLabel: string }>();
const emit = defineEmits<{ authorize: [key: string] }>();
const password = shallowRef("");

function submit(): void {
  if (!password.value.trim()) return;
  emit("authorize", password.value);
  password.value = "";
}
</script>

<template>
  <form class="runner-auth" autocomplete="off" @submit.prevent="submit">
    <label class="runner-auth-label">
      设备控制口令
      <input v-model="password" class="runner-auth-field" type="password" autocomplete="off" autocapitalize="off" spellcheck="false" required />
    </label>
    <p class="runner-auth-hint">粘贴工作机配置的 <code>MICROCHAT_RUNNER_CONTROL_KEY</code>。仅在当前标签页内存中保留。</p>
    <VBtn type="submit" variant="tonal" :disabled="!password.trim()">{{ submitLabel }}</VBtn>
  </form>
</template>

<style scoped>
.runner-auth, .runner-auth-label { display: grid; gap: calc(var(--chat-space) / 2); }
.runner-auth > .v-btn { justify-self: start; }
.runner-auth-field {
  width: 100%; min-width: 0; min-height: var(--chat-control);
  padding: calc(var(--chat-space) / 2) var(--chat-space);
  border: 1px solid var(--md-outline); border-radius: var(--md-shape-sm);
  background: var(--md-surface); color: var(--md-on-surface);
}
.runner-auth-hint { color: var(--md-on-surface-variant); overflow-wrap: anywhere; }
</style>
