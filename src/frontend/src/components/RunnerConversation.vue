<script setup lang="ts">
import { computed, shallowRef, useTemplateRef, watch } from "vue";
import { VBtn } from "vuetify/components";
import type { RunnerConversationTarget } from "../api/types.ts";
import { useRunnerConversation } from "../composables/useRunnerConversation.ts";
import { renderMarkdown } from "../utils/markdown.ts";
import { markdownTypeOn } from "../utils/prefs.ts";

const props = defineProps<{ target: RunnerConversationTarget | null; keys: Map<string, string>; jobs: Map<string, string> }>();
defineSlots<{ "sidebar-toggle"?: () => unknown }>();
// App keys this view by all four opaque IDs; switching targets disposes its requests.
const { transportReady, authorized, view, approval, busy, answering, error, approvalError, model, canSend, load, authorize, forgetKey, answer } =
  useRunnerConversation(props.target, props.keys, props.jobs);
const password = shallowRef("");
const draft = shallowRef("");
const transcript = useTemplateRef<HTMLElement>("transcript");
const messages = computed(() => (view.value?.messages ?? []).map(({ role, text }) => ({
  role,
  // Only render passive Markdown. History must not initiate network requests or expose tool panels.
  html: renderMarkdown(text, {
    typeOn: (id) => !["link", "autolink", "image", "mermaid", "katex", "code_block"].includes(id) && markdownTypeOn(id),
  }),
})));
watch(view, () => {
  const node = transcript.value;
  if (node) node.scrollTop = node.scrollHeight;
}, { flush: "post" });

function authorizeDevice(): void {
  authorize(password.value);
  password.value = "";
}

async function send(): Promise<void> {
  if (!canSend.value || !draft.value.trim()) return;
  if (await load(draft.value)) draft.value = "";
}
</script>

<template>
  <section class="runner-pane" aria-label="项目会话">
    <header class="workspace-controls runner-header">
      <slot name="sidebar-toggle" />
      <div class="runner-heading">
        <h1 class="runner-title">{{ target?.title ?? '项目会话' }}</h1>
        <p v-if="target" class="runner-meta">{{ target.runnerName }} · {{ target.agentName }} · {{ target.workspaceName }}</p>
      </div>
    </header>
    <main ref="transcript" class="runner-transcript" aria-label="项目会话记录" tabindex="0">
      <div class="runner-column">
        <p v-if="!target" class="runner-meta">在左栏展开设备、Agent 和工作区，然后选择一个已保存的会话。</p>
        <template v-else>
          <article v-for="(message, index) in messages" :key="index" class="runner-message msg">
            <h2 class="runner-role">{{ message.role === 'user' ? '你' : target.agentName }}</h2>
            <div class="text" v-html="message.html" />
          </article>
          <p v-if="view && !messages.length" class="runner-meta">此会话暂无可显示的消息。</p>
        </template>
      </div>
    </main>
    <footer v-if="target" class="runner-footer runner-column">
      <p v-if="error" class="runner-error" role="alert">{{ error }}</p>
      <p v-if="!transportReady" class="runner-error" role="status">会话控制需要 HTTPS（或本机回环地址），且 API 必须与网页同源。</p>
      <form v-else-if="!authorized" class="runner-form" autocomplete="off" @submit.prevent="authorizeDevice">
        <label class="runner-label">
          设备控制口令
          <input v-model="password" class="runner-field" type="password" autocomplete="off" autocapitalize="off" spellcheck="false" required />
        </label>
        <p class="runner-meta">粘贴工作机配置的 <code>MICROCHAT_RUNNER_CONTROL_KEY</code>。仅在当前标签页内存中保留。</p>
        <VBtn type="submit" variant="tonal" :disabled="!password.trim()">授权并读取会话</VBtn>
      </form>
      <template v-else>
        <div v-if="approval" :key="approval.id" class="runner-approval" role="group" aria-labelledby="runner-approval-title">
          <h2 id="runner-approval-title" class="runner-role" aria-live="polite">Agent 请求确认：{{ approval.title }}</h2>
          <p v-if="approval.detail" class="runner-approval-detail" tabindex="0">{{ approval.detail }}</p>
          <p v-if="approvalError" class="runner-error" role="alert">{{ approvalError }}</p>
          <div class="runner-actions">
            <VBtn v-for="option in approval.options" :key="option.id" type="button" variant="outlined"
              class="runner-option" :disabled="answering" @click="answer(approval, option.id)">{{ option.label }}</VBtn>
          </div>
        </div>
        <p v-else-if="busy" class="runner-meta" role="status">{{ view ? '等待 Agent 完成…' : '正在读取会话…' }}</p>
        <div v-if="!busy" class="runner-actions">
          <VBtn type="button" size="small" variant="text" @click="load()">{{ error ? '重试读取' : '刷新历史' }}</VBtn>
          <VBtn type="button" size="small" variant="text" @click="forgetKey">清除设备口令</VBtn>
        </div>
        <form v-if="view" class="runner-form" @submit.prevent="send">
          <label v-if="view.models.length" class="runner-label">
            本机 Agent 模型
            <select v-model="model" class="runner-field" :disabled="!canSend">
              <option value="">沿用会话模型</option>
              <option v-for="item in view.models" :key="item.id" :value="item.id">{{ item.name || item.id }}</option>
            </select>
          </label>
          <label class="runner-label">
            消息
            <textarea v-model="draft" class="runner-field runner-input" rows="2" :disabled="!canSend" required></textarea>
          </label>
          <VBtn type="submit" color="primary" variant="flat" :disabled="!canSend || !draft.trim()">发送</VBtn>
        </form>
      </template>
    </footer>
  </section>
</template>

<style scoped>
.runner-pane { flex: 1 1 0; min-width: 0; min-height: 0; display: flex; flex-direction: column; overflow: hidden; }
.runner-header { align-items: flex-start; padding-block: var(--chat-space); }
.runner-heading { min-width: 0; overflow-wrap: anywhere; }
.runner-title { font-size: var(--md-type-title-large); }
.runner-role { font-size: var(--md-type-title-small); }
.runner-meta { color: var(--md-on-surface-variant); overflow-wrap: anywhere; }
.runner-transcript { flex: 1 1 0; min-height: 0; overflow: auto; overscroll-behavior: contain; }
.runner-column { width: min(100%, var(--read-col, 840px)); margin-inline: auto; padding: var(--chat-space); }
.runner-message { min-width: 0; overflow-wrap: anywhere; margin-block-end: calc(2 * var(--chat-space)); }
.runner-message :deep(table) { display: block; overflow: auto; }
.runner-footer { flex: none; max-height: 58%; overflow: auto; border-block-start: 1px solid var(--md-outline-variant); }
.runner-footer, .runner-form, .runner-label { display: grid; gap: calc(var(--chat-space) / 2); }
.runner-form > .v-btn { justify-self: start; }
.runner-field {
  width: 100%; min-width: 0; min-height: var(--chat-control);
  padding: calc(var(--chat-space) / 2) var(--chat-space);
  border: 1px solid var(--md-outline); border-radius: var(--md-shape-sm);
  background: var(--md-surface); color: var(--md-on-surface);
}
.runner-input { resize: vertical; max-height: 28dvh; }
.runner-actions { display: flex; flex-wrap: wrap; gap: calc(var(--chat-space) / 2); }
.runner-approval { padding: var(--chat-space); border: 1px solid var(--md-outline); border-radius: var(--md-shape-sm); }
.runner-approval-detail { white-space: pre-wrap; overflow-wrap: anywhere; overflow: auto; max-height: 22dvh; }
.runner-approval .runner-role, .runner-approval-detail { margin-block-end: calc(var(--chat-space) / 2); }
.runner-option { max-width: 100%; height: auto; min-height: var(--chat-control); }
.runner-option :deep(.v-btn__content) { white-space: normal; overflow-wrap: anywhere; }
.runner-error { color: var(--md-error); }
</style>
