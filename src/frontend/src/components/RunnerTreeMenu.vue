<script setup lang="ts">
import { VList, VMenu } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";

defineProps<{ label: string; name: string }>();
</script>

<template>
  <VMenu location="bottom end" :offset="4" scroll-strategy="reposition">
    <template #activator="{ props }">
      <button v-bind="props" type="button" class="icon-btn runner-row-action" :title="label" :aria-label="`${label}：${name}`" v-html="ICONS.more" />
    </template>
    <VList role="menu" :aria-label="label" density="compact" bg-color="surface-container" rounded="md">
      <slot />
    </VList>
  </VMenu>
</template>
