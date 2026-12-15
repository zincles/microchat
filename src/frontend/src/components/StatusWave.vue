<script setup lang="ts">
withDefaults(defineProps<{ text: string; active?: boolean }>(), { active: true });
</script>

<template>
  <span>
    <template v-if="active">
      <span class="d-sr-only">{{ text }}</span>
      <span class="status-wave-text" aria-hidden="true">{{ text }}</span>
    </template>
    <template v-else>{{ text }}</template>
  </span>
</template>

<style scoped>
@media (prefers-reduced-motion: no-preference) and (forced-colors: none) {
  /* 单条高亮带从左扫到右；背景是 2 倍宽的一条渐变，
     可见窗口里始终只有中央一个亮区，不会像逐字余弦那样重复出多个波峰。 */
  .status-wave-text {
    background-image: linear-gradient(
      90deg,
      color-mix(in srgb, currentColor 50%, transparent) 0%,
      color-mix(in srgb, currentColor 50%, transparent) 37%,
      currentColor 50%,
      color-mix(in srgb, currentColor 50%, transparent) 63%,
      color-mix(in srgb, currentColor 50%, transparent) 100%
    );
    background-size: 200% 100%;
    background-repeat: no-repeat;
    background-clip: text;
    -webkit-background-clip: text;
    -webkit-text-fill-color: transparent;
    animation: status-wave 1.6s linear infinite;
  }
}

@keyframes status-wave {
  from { background-position: 100% 0; }
  to { background-position: 0% 0; }
}
</style>
