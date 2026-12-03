<script setup lang="ts">
// 已部署的版本只展示倒计时；尚未拉取的 GitHub 更新仍由用户确认。
import { VAlert, VBtn } from "vuetify/components";

withDefaults(defineProps<{
  reloadSeconds?: number | null;
  backendMessage?: string;
  busy?: boolean;
}>(), { reloadSeconds: null, backendMessage: "", busy: false });
const emit = defineEmits<{ "update-backend": [] }>();
</script>

<template>
  <VAlert
    id="update-bar"
    color="primary"
    variant="tonal"
    density="compact"
    rounded="0"
    role="status"
    class="update-bar"
  >
    <span class="ub-text">
      <template v-if="reloadSeconds !== null">{{ reloadSeconds ? `新版本已就绪，${reloadSeconds} 秒后自动刷新` : '正在刷新页面…' }}</template>
      <template v-else>{{ backendMessage || (busy ? "正在完成更新…" : "GitHub 有新提交，可更新前后端") }}</template>
    </span>
    <template v-if="reloadSeconds === null" #append>
      <VBtn color="primary" variant="flat" size="small" :disabled="busy" @click="emit('update-backend')">
        {{ busy ? "更新中…" : "更新" }}
      </VBtn>
    </template>
  </VAlert>
</template>

<style scoped>
#update-bar { flex: none; margin: 0; width: 100%; border-radius: 0; }
.ub-text { flex: 1; min-width: 0; line-height: 1.45; word-break: break-word; }
</style>
