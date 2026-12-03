<script setup lang="ts">
import { computed, nextTick, useTemplateRef, watch } from "vue";
import { VBtn } from "vuetify/components";
import type { RunnerMessage } from "../api/types.ts";
import { renderMarkdown } from "../utils/markdown.ts";
import { markdownTypeOn } from "../utils/prefs.ts";

const { messages, agentName, loaded, before, loading, disabled } = defineProps<{
  messages: RunnerMessage[];
  agentName?: string;
  loaded: boolean;
  before?: string;
  loading: boolean;
  disabled: boolean;
}>();
const emit = defineEmits<{ older: [] }>();
const transcript = useTemplateRef<HTMLElement>("transcript");
const list = useTemplateRef<HTMLElement>("list");
const passiveTypes = new Set(["link", "autolink", "image", "mermaid", "katex", "code_block"]);
const rendered = new WeakMap<RunnerMessage, string>();
const rows = computed(() => messages.map((message) => {
  let html = rendered.get(message);
  if (html === undefined) {
    // 原生历史只渲染静态 Markdown，不加载外部资源、不展示可执行工具面板。
    html = renderMarkdown(message.text, { typeOn: (id) => !passiveTypes.has(id) && markdownTypeOn(id) });
    rendered.set(message, html);
  }
  return { message, html };
}));

watch([() => messages, () => before], async ([next, cursor], [previous, oldCursor]) => {
  const scroller = transcript.value;
  if (!scroller) return;
  const prepended = !!previous.length && next[0] !== previous[0] && next.includes(previous[0]);
  const atBottom = scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop <= 32;
  const pagerChanged = next === previous && cursor !== oldCursor;
  let anchor: Element | undefined;
  let top = 0;
  if ((prepended || pagerChanged) && list.value) {
    const viewportTop = scroller.getBoundingClientRect().top;
    for (const node of list.value.children) {
      const rect = node.getBoundingClientRect();
      if (rect.bottom > viewportTop) {
        anchor = node;
        top = rect.top;
        break;
      }
    }
  }
  await nextTick();
  if (anchor?.isConnected) scroller.scrollTop += anchor.getBoundingClientRect().top - top;
  else if (!previous.length || atBottom) scroller.scrollTop = scroller.scrollHeight;
});
</script>

<template>
  <main ref="transcript" class="runner-transcript" aria-label="项目会话记录" tabindex="0">
    <div class="runner-column">
      <p v-if="!agentName" class="runner-meta">在左栏展开设备、Agent 和工作区，可选择已有会话或新建会话。</p>
      <template v-else>
        <VBtn v-if="before" class="runner-older" type="button" variant="tonal" :disabled="disabled" :loading="loading" @click="emit('older')">加载更早的消息</VBtn>
        <div ref="list">
          <article v-for="({ message, html }, index) in rows" :key="message.id || index" class="runner-message msg">
            <h2 class="runner-role">{{ message.role === 'user' ? '你' : agentName }}</h2>
            <div class="text" v-html="html" />
          </article>
        </div>
        <p v-if="loaded && !messages.length" class="runner-meta">此会话暂无可显示的消息。</p>
      </template>
    </div>
  </main>
</template>

<style scoped>
.runner-transcript { flex: 1 1 0; min-height: 0; overflow: auto; scrollbar-gutter: stable; overscroll-behavior: contain; overflow-anchor: none; }
.runner-column { width: min(100%, var(--read-col, 840px)); margin-inline: auto; padding: var(--chat-space); }
.runner-message { min-width: 0; overflow-wrap: anywhere; margin-block-end: calc(2 * var(--chat-space)); }
.runner-message :deep(table) { display: block; overflow: auto; }
.runner-older { margin-block-end: var(--chat-space); }
.runner-meta { color: var(--md-on-surface-variant); }
.runner-role { font-size: var(--md-type-title-small); }
</style>
