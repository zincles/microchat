<script setup lang="ts">
// 左上角模型选择和侧栏开关，右上角切换聊天与工作区。
import { ref } from "vue";
import { VBtn, VTab, VTabs } from "vuetify/components";
import type { Session } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import { modelKey } from "../utils/format.ts";
import type { ModelGroup } from "../utils/format.ts";
import ModelPicker from "./ModelPicker.vue";

withDefaults(defineProps<{
  // 当前工作区仍由顶栏切换，状态圆环在输入卡。
  workspace?: string;
  // loading：会话正在加载（模型列表也还没就位）⇒ 不拿旧/裸 id 闪一下，直接骨架。
  loading?: boolean;
  modelSelectionPending?: boolean;
  savingModelDefault?: boolean;
  refreshingChannels?: boolean;
  // FlowAgent 的第二个工作区是工作流。
  flow?: boolean;
}>(), {
  workspace: "chat",
  loading: false,
  flow: false,
});
const emit = defineEmits<{
  "select-model": [value: string];
  "save-model-default": [];
  "edit-channel": [id: string];
  "add-channel": [];
  "refresh-channels": [];
  "select-workspace": [workspace: string];
}>();
function setWorkspace(v: unknown): void {
  if (v === "chat" || v === "context") emit("select-workspace", v);
}
const modelGroups = ref<ModelGroup[]>([]);
const curModel = ref("");

function setSession(info: Partial<Session>): void {
  curModel.value = info.provider && info.model ? modelKey(info.provider, info.model) : "";
}
function setModels(groups: ModelGroup[], cur?: string): void {
  modelGroups.value = groups;
  if (cur !== undefined) curModel.value = cur;
}

defineExpose({ setSession, setModels });
</script>

<template>
  <div id="chat-controls" class="workspace-controls">
    <slot name="sidebar-toggle" />
    <ModelPicker
      :groups="modelGroups"
      :selected="curModel"
      :loading="loading"
      :refreshing-channels="refreshingChannels"
      trigger-id="model-btn"
      @select="emit('select-model', $event)"
      @edit-channel="emit('edit-channel', $event)"
      @add-channel="emit('add-channel')"
      @refresh-channels="emit('refresh-channels')"
    >
      <template #current-action>
        <VBtn
          class="model-action" icon variant="tonal" color="primary" type="button"
          :disabled="!curModel || loading || modelSelectionPending"
          :loading="savingModelDefault"
          title="设为新会话默认" aria-label="设为新会话默认"
          @click="emit('save-model-default')"
        >
          <span class="model-action-icon" aria-hidden="true" v-html="ICONS.star" />
        </VBtn>
      </template>
    </ModelPicker>
    <VTabs
      :model-value="workspace"
      class="workspace-tabs"
      height="var(--chat-nav-size)"
      color="primary"
      aria-label="工作区"
      @update:model-value="setWorkspace"
    >
      <VTab value="chat" title="对话本身">聊天</VTab>
      <VTab value="context" :title="flow ? '当前助手的工作流' : '上下文工作区'">{{ flow ? "工作流" : "上下文" }}</VTab>
    </VTabs>
  </div>
</template>
