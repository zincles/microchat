<script setup lang="ts">
// 一张输入卡：上方写消息，下方调整选项并发送；新对话只改变卡的位置。
import { computed, ref } from "vue";
import { VBtn, VSheet, VTextarea } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import ComposerAction from "./ComposerAction.vue";
import ThinkingMenu from "./ThinkingMenu.vue";
import ToolsMenu from "./ToolsMenu.vue";
import type { ThinkingOption } from "../utils/thinking.ts";

const emit = defineEmits<{
  "input-text": [text: string];
  keydown: [event: KeyboardEvent, text: string];
  submit: [text: string];
  stop: [];
  menu: [];
  "select-thinking": [value: string];
  "toggle-native-tool": [id: string, enabled: boolean];
}>();

const props = withDefaults(defineProps<{
  id?: string;
  disabled?: boolean;
  submitting?: boolean;
  menuOn?: boolean;
  thinking?: string;
  thinkingOptions?: ThinkingOption[];
  nativeTools?: string[];
  nativeToolsDisabled?: string[];
  thinkingPending?: boolean;
  toolsPending?: boolean;
  rerolling?: boolean;
  stopping?: boolean;
  canContinue?: boolean;
  // flow：FlowAgent 暂不支持推理档位与工具选择 —— 底部小面板里直接藏起来。
  flow?: boolean;
}>(), {
  id: "composer",
  menuOn: false,
  thinking: "",
  thinkingOptions: () => [],
  nativeTools: () => [],
  nativeToolsDisabled: () => [],
  flow: false,
});

const text = defineModel<string>({ required: true });
const turnRunning = ref(false);
const running = computed(() => turnRunning.value || props.rerolling);
const hasText = computed(() => !!text.value.trim());
const continueMode = computed(() => !hasText.value && props.canContinue);
const actionLabel = computed(() => running.value ? "停止" : continueMode.value ? "续写" : "发送");

function setRunning(v: unknown): void {
  turnRunning.value = !!v;
}
function onValue(value: unknown): void {
  const input = String(value ?? "");
  text.value = input;
  emit("input-text", input);
}
function onKeydown(e: KeyboardEvent): void {
  emit("keydown", e, text.value);
}
function submit(): void {
  if (running.value || props.stopping || props.disabled || props.submitting) return;
  const content = text.value.trim();
  if (content || props.canContinue) emit("submit", content);
}
function stop(): void {
  emit("stop");
}
function selectThinking(value: string): void {
  emit("select-thinking", value);
}

defineExpose({ submit, setRunning });
</script>

<template>
  <form :id="id" class="composer-vuetify" @submit.prevent="submit">
    <VSheet class="composer-shell" color="surface-container-low">
      <VTextarea
        :id="`${id}-input`"
        aria-label="消息"
        :readonly="disabled"
        class="composer-input"
        :model-value="text"
        variant="plain"
        density="compact"
        hide-details
        auto-grow
        :rows="1"
        :max-rows="6"
        placeholder="输入消息…"
        @update:model-value="onValue"
        @keydown="onKeydown"
      />
      <div class="composer-toolbar">
        <slot name="toolbar" />
        <div class="composer-options">
          <slot name="options">
          <ThinkingMenu
            v-if="!flow && thinkingOptions.length"
            :model-value="thinking"
            :options="thinkingOptions"
            :pending="thinkingPending"
            @update:model-value="selectThinking"
          />
          <ToolsMenu
            v-if="!flow"
            :available="nativeTools"
            :disabled="nativeToolsDisabled"
            :pending="toolsPending"
            @toggle="(id, on) => $emit('toggle-native-tool', id, on)"
          />
          </slot>
        </div>
        <div class="composer-top-actions">
          <VBtn
            v-if="props.menuOn"
            type="button"
            icon
            variant="text"
            rounded="circle"
            class="composer-menu-btn"
            title="命令菜单"
            aria-label="命令菜单"
            @click="$emit('menu')"
          >
            <span v-html="ICONS.menu"></span>
          </VBtn>
          <slot name="status" />
          <ComposerAction
            :id="id === 'composer' ? 'send-btn' : `${id}-send`"
            :label="actionLabel"
            :symbol="running ? 'stop' : continueMode ? 'down' : 'send'"
            :color="running ? 'error' : hasText || canContinue ? 'primary' : undefined"
            :loading="stopping || submitting"
            :disabled="disabled || stopping || submitting || (!running && !hasText && !canContinue)"
            @click="running ? stop() : submit()"
          />
        </div>
      </div>
    </VSheet>
  </form>
</template>

<style scoped src="../assets/composer-shell.css"></style>
