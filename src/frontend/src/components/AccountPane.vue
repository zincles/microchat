<script setup lang="ts">
import { onMounted, shallowRef, computed } from "vue";
import { VBtn } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import type { SecuritySettings } from "../api/types.ts";
import { sharedApi } from "../utils/prefs.ts";
import RequestLoading from "./RequestLoading.vue";

const account = shallowRef<SecuritySettings>();
const emit = defineEmits<{ back: [] }>();
const rootAccount = computed(() => account.value?.username.toLowerCase() === "root");
const modeLabel = computed(() => account.value?.mode === "multi" ? "多用户模式" : "单用户模式");
const modeDescription = computed(() => account.value?.mode === "multi"
  ? "多个账号可登录此实例，当前共用同一工作区。"
  : "单用户模式下只有 root 账号；启用多用户后，对话仍共用工作区。");
const workspaceTitle = computed(() => account.value?.mode === "multi" ? "与此实例中的其他账号共享" : "此账户使用实例工作区");
const workspaceDescription = computed(() => account.value?.mode === "multi"
  ? "对话与实例资源共用；账号目前不代表独立的数据空间。"
  : "当前为单用户模式；启用多用户后，现有对话仍会共用。");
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
  <main id="account-view" class="account-pane" aria-labelledby="account-title">
    <header class="account-header">
      <slot name="sidebar-toggle" />
      <VBtn class="account-back" variant="text" @click="emit('back')">
        <span aria-hidden="true" v-html="ICONS.arrowLeft"></span>
        返回对话
      </VBtn>
      <h1 id="account-title">账户</h1>
    </header>
    <div v-if="account" class="account-grid" role="group" aria-label="账户概览">
      <section class="account-identity" aria-labelledby="account-identity-title">
        <span class="account-identity-icon" aria-hidden="true" v-html="ICONS.user"></span>
        <div class="account-identity-copy">
          <span id="account-identity-title" class="account-kicker">当前账户</span>
          <strong class="account-username">{{ account.username }}</strong>
          <span class="account-role">{{ rootAccount ? "实例所有者" : "实例成员" }}</span>
        </div>
      </section>
      <section class="account-card account-mode" aria-labelledby="account-mode-title">
        <span class="account-card-icon" aria-hidden="true" v-html="ICONS.server"></span>
        <span id="account-mode-title" class="account-kicker">账户模式</span>
        <strong>{{ modeLabel }}</strong>
        <span class="account-card-note">{{ modeDescription }}</span>
      </section>
      <section class="account-card account-access" aria-labelledby="account-access-title">
        <span class="account-card-icon" aria-hidden="true" v-html="ICONS.info"></span>
        <span id="account-access-title" class="account-kicker">访问方式</span>
        <strong>{{ account.enabled ? "口令保护" : "免登录访问" }}</strong>
        <span class="account-card-note">{{ account.enabled ? "登录状态由实例安全设置管理。" : "当前访问无需登录口令。" }}</span>
      </section>
      <section class="account-card account-workspace" aria-labelledby="account-workspace-title">
        <span class="account-workspace-icon" aria-hidden="true" v-html="ICONS.chat"></span>
        <div>
          <span id="account-workspace-title" class="account-kicker">工作区</span>
          <strong>{{ workspaceTitle }}</strong>
          <span class="account-card-note">{{ workspaceDescription }}</span>
        </div>
      </section>
    </div>
    <div v-else-if="error" class="account-state">
      <p role="alert">{{ error }}</p>
      <VBtn variant="text" @click="loadAccount">重试</VBtn>
    </div>
    <RequestLoading v-else label="读取账户…" />
  </main>
</template>
<style scoped>

.account-pane { flex: 1 1 auto; min-width: 0; width: min(100%, 52rem); margin: 0 auto; padding: clamp(1rem, 4vw, 2rem); color: var(--md-on-surface); }
.account-header { display: flex; align-items: center; gap: 1rem; }
.account-header h1 { margin: 0; font-size: var(--md-type-title-large); font-weight: 500; }
.account-back :deep(.v-btn__content) { display: inline-flex; align-items: center; gap: 0.45em; }
.account-back :deep(svg) { width: 1.1em; height: 1.1em; }
.account-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--chat-space); margin-block-start: calc(2 * var(--chat-space)); }
.account-identity, .account-card { display: flex; min-width: 0; flex-direction: column; align-items: flex-start; border-radius: var(--md-shape-xl); }
 .account-identity { grid-column: 1; grid-row: 1 / span 2; justify-content: space-between; min-height: 14em; padding: calc(2 * var(--chat-space)); background: var(--md-primary-container); color: var(--md-on-primary-container); }
 .account-mode { grid-column: 2; grid-row: 1; }
 .account-access { grid-column: 2; grid-row: 2; }
.account-identity-icon :deep(svg) { width: 2em; height: 2em; }
.account-identity-copy { display: grid; gap: calc(var(--chat-space) / 2); max-width: 100%; }
.account-kicker { color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); }
.account-identity .account-kicker { color: inherit; opacity: 0.78; }
.account-username { max-width: 100%; overflow-wrap: anywhere; font-size: var(--md-type-headline-small); font-weight: 600; line-height: 1.2; }
.account-role { font-size: var(--md-type-body-medium); opacity: 0.8; }
.account-card { gap: calc(var(--chat-space) / 2); padding: calc(1.5 * var(--chat-space)); background: var(--md-surface-container-low); }
.account-card-icon, .account-workspace-icon { display: inline-flex; color: var(--md-primary); }
.account-card-icon :deep(svg), .account-workspace-icon :deep(svg) { width: 1.3em; height: 1.3em; }
.account-card strong, .account-workspace strong { max-width: 100%; overflow-wrap: anywhere; font-size: var(--md-type-title-small); font-weight: 600; }
.account-card-note { color: var(--md-on-surface-variant); font-size: var(--md-type-body-small); line-height: 1.5; }
 .account-workspace { grid-column: 1 / -1; grid-row: 3; flex-direction: row; align-items: flex-start; gap: var(--chat-space); }
 .account-workspace > div { display: grid; min-width: 0; gap: calc(var(--chat-space) / 2); }
 .account-state { margin-block-start: calc(2 * var(--chat-space)); }
 @media (max-width: 600px) {
   .account-grid { grid-template-columns: minmax(0, 1fr); }
   .account-identity { grid-column: 1; grid-row: 1; min-height: 10em; }
   .account-mode { grid-column: 1; grid-row: 2; }
   .account-access { grid-column: 1; grid-row: 3; }
   .account-workspace { grid-column: 1; grid-row: 4; }
 }
</style>
