<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { sharedApi } from "../utils/prefs.ts";
import { avatarColor, avatarImageSrc, avatarText } from "../utils/avatar.ts";
import type { AgentAvatarInput } from "../api/types.ts";

const props = withDefaults(defineProps<{
  id?: string | null;
  label?: string | null;
  avatar?: AgentAvatarInput | null;
  size?: "fill" | "sm" | "md" | "lg";
}>(), {
  id: "",
  label: "",
  avatar: null,
  size: "md",
});

const api = sharedApi();
const imageFailed = shallowRef(false);
watch(
  () => `${props.avatar?.image_id ?? ""}|${props.avatar?.image_data ?? ""}`,
  () => { imageFailed.value = false; },
);
const src = computed(() => avatarImageSrc(props.avatar, api.agentAvatarUrl));
const showImage = computed(() => !!src.value && !imageFailed.value);
const text = computed(() => avatarText(props.avatar, props.label));
const background = computed(() => showImage.value ? undefined : { background: avatarColor(props.id) });
function onImageError(): void { imageFailed.value = true; }
</script>

<template>
  <span class="agent-avatar" :class="[`agent-avatar-${size}`, { 'agent-avatar-emoji': avatar?.kind === 'emoji' }]" :style="background" aria-hidden="true">
    <img v-if="showImage" :src="src" alt="" decoding="async" @error="onImageError" />
    <span v-else class="agent-avatar-text">{{ text }}</span>
  </span>
</template>

<style scoped>
.agent-avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  overflow: hidden;
  border-radius: var(--md-shape-full);
  color: #fff;
  font-weight: 600;
  line-height: 1;
  user-select: none;
}
.agent-avatar img { display: block; width: 100%; height: 100%; object-fit: cover; }
.agent-avatar-text { display: block; line-height: 1; }
.agent-avatar-emoji .agent-avatar-text { transform: translate(0.04em, 0.04em); }
.agent-avatar-fill { width: 100%; height: 100%; }
.agent-avatar-fill .agent-avatar-text { font-size: calc(var(--chat-control, 32px) * 0.68); }
.agent-avatar-sm { width: 24px; height: 24px; }
.agent-avatar-sm .agent-avatar-text { font-size: 16px; }
.agent-avatar-md { width: 40px; height: 40px; }
.agent-avatar-md .agent-avatar-text { font-size: 27px; }
.agent-avatar-lg { width: 64px; height: 64px; }
.agent-avatar-lg .agent-avatar-text { font-size: 44px; }
</style>
