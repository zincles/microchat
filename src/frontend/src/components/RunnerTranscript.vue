<script setup lang="ts">
import { nextTick, useTemplateRef, watch } from "vue";
import { VBtn } from "vuetify/components";
import type { RunnerMessage, StreamEffect } from "../api/types.ts";
import MessageBubble from "./MessageBubble.vue";

const { messages, agentName, loaded, before, loading, disabled, initialLoading, pending, streamEffect } = defineProps<{
  messages: RunnerMessage[];
  agentName?: string;
  loaded: boolean;
  before?: string;
  loading: boolean;
  disabled: boolean;
  initialLoading: boolean;
  pending?: { prompt: string; text: string; accepted: boolean; live: boolean };
  streamEffect?: StreamEffect;
}>();
const emit = defineEmits<{ older: [] }>();
const transcript = useTemplateRef<HTMLElement>("transcript");
const list = useTemplateRef<HTMLElement>("list");

watch([() => messages, () => before, () => pending], async ([next, cursor, reply], [previous, oldCursor, priorReply]) => {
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
  else if (scroller.clientHeight && (!previous.length || (!priorReply && reply) || atBottom)) scroller.scrollTop = scroller.scrollHeight;
});
</script>

<template>
  <main ref="transcript" class="runner-transcript" aria-label="项目会话记录" :aria-busy="initialLoading" tabindex="0">
    <div class="messages-inner">
      <div v-if="initialLoading" class="chat-skeleton" aria-hidden="true">
        <span class="sk-question"></span>
        <span class="sk-line sk-a"></span>
        <span class="sk-line sk-b"></span>
        <span class="sk-line sk-c"></span>
      </div>
      <div v-else-if="!agentName || (loaded && !messages.length && !pending)" class="draft-welcome">
        <h2>{{ agentName ? '开始对话' : '打开一个项目会话' }}</h2>
        <p class="dw-sub">{{ agentName ? `消息将在工作机上交给 ${agentName}。` : '在左栏选择工作区里的会话，或新建会话。' }}</p>
      </div>
      <VBtn v-if="before" class="runner-older" type="button" variant="outlined" size="small"
        :disabled="disabled" :loading="loading" @click="emit('older')">↑ 加载更早的消息</VBtn>
      <div v-if="agentName" ref="list" class="session-transcript">
        <MessageBubble v-for="(message, index) in messages" :key="message.id || index"
          passive :role="message.role" :who="message.role === 'user' ? '你' : agentName" :content="message.text" />
        <template v-if="pending">
          <MessageBubble key="sending-user" passive role="user" who="你" :content="pending.prompt" />
          <MessageBubble v-if="pending.live || pending.text" key="live-reply" passive role="assistant" :who="agentName" :content="pending.text"
            :streaming="pending.live" :stream-effect="streamEffect"
            :phase="pending.accepted ? 'waiting' : 'sending'" />
        </template>
      </div>
    </div>
  </main>
</template>

<style scoped>
.runner-transcript { flex: 1 1 0; min-height: 0; overflow: auto; scrollbar-gutter: stable both-edges; overscroll-behavior: contain; overflow-anchor: none; }
.runner-transcript:focus-visible { outline: 2px solid var(--md-primary); outline-offset: -2px; }
.runner-transcript .messages-inner { padding-block: var(--chat-space) calc(2 * var(--chat-space)); }
.runner-older { align-self: center; margin-block: var(--chat-space); }
@media (max-width: 700px) { .runner-transcript { scrollbar-gutter: auto; } }
</style>
