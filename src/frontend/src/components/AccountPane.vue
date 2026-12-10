<script setup lang="ts">
import { onMounted, shallowRef } from "vue";
import { VBtn } from "vuetify/components";
import type { SecuritySettings } from "../api/types.ts";
import { sharedApi } from "../utils/prefs.ts";
import RequestLoading from "./RequestLoading.vue";

const emit = defineEmits<{ back: [] }>();
const account = shallowRef<SecuritySettings>();
const error = shallowRef("");

async function loadAccount(): Promise<void> {
  error.value = "";
  try {
    account.value = await sharedApi().getSecurity();
  } catch (cause) {
    error.value = `读取账户失败：${cause instanceof Error ? cause.message : String(cause)}`;
  }
}

onMounted(loadAccount);
</script>

<template>
  <section class="account-pane" aria-labelledby="account-title">
    <header>
      <slot name="sidebar-toggle" />
      <VBtn variant="text" @click="emit('back')">返回对话</VBtn>
      <h2 id="account-title">账户</h2>
    </header>
    <template v-if="account">
      <p>{{ account.mode === 'multi' ? '多用户模式' : '单用户模式' }}</p>
      <p>{{ account.enabled ? '当前账户' : '免登录账户' }} <strong>{{ account.username }}</strong></p>
    </template>
    <div v-else-if="error">
      <p role="alert">{{ error }}</p>
      <VBtn variant="text" @click="loadAccount">重试</VBtn>
    </div>
    <RequestLoading v-else label="读取账户…" />
  </section>
</template>

<style scoped>
.account-pane { flex: 1 1 auto; min-width: 0; width: min(100%, 52rem); margin: 0 auto; padding: clamp(1rem, 4vw, 2rem); color: var(--md-on-surface); }
.account-pane header { display: flex; align-items: center; gap: 1rem; }
.account-pane h2 { margin: 0; font-size: var(--md-type-title-large); font-weight: 500; }
.account-pane p { color: var(--md-on-surface-variant); }
</style>
