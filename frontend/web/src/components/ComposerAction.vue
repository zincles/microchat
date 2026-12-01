<script setup lang="ts">
import { VBtn } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";

withDefaults(defineProps<{
  label: string;
  symbol?: "send" | "stop" | "down";
  color?: string;
  loading?: boolean;
  disabled?: boolean;
  type?: "button" | "submit";
}>(), {
  symbol: "send",
  type: "button",
});
</script>

<template>
  <VBtn
    :type="type"
    icon
    variant="flat"
    rounded="circle"
    class="composer-send-btn"
    :color="color"
    :loading="loading"
    :disabled="disabled"
    :title="label"
    :aria-label="label"
  >
    <span aria-hidden="true" v-html="ICONS[symbol]"></span>
  </VBtn>
</template>
