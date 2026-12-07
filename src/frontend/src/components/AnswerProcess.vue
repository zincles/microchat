<script setup lang="ts">
import { computed, shallowRef, useId } from "vue";
import { VBtn } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import { answerSteps, processLabel, type AnswerGroup, type AnswerStep } from "../utils/answerTranscript.ts";
import { assistantIdentity } from "../utils/format.ts";
import StatusWave from "./StatusWave.vue";

const props = defineProps<{ group: AnswerGroup; liveHasBody: boolean; rerollingId?: string | null }>();
defineSlots<{ default(step: AnswerStep): unknown }>();
const expanded = shallowRef(false);
const detailId = useId();
const label = computed(() => processLabel(props.group, props.rerollingId));
const action = computed(() => expanded.value ? "收起过程" : "查看过程");
const last = computed(() => props.group.rows[props.group.rows.length - 1]);
const signature = computed(() => assistantIdentity(last.value.msg.who, last.value.displayIdx));
const live = computed(() => last.value.msg.stream || (!!props.rerollingId && last.value.msg.messageId === props.rerollingId));
const hasTool = computed(() => props.group.rows.some(({ msg }) =>
  (!props.rerollingId || msg.messageId !== props.rerollingId) && (msg.tool || msg.tools?.length || msg.kind === "tool_run")));
const steps = computed(() => answerSteps(props.group, expanded.value, props.liveHasBody, props.rerollingId));
</script>

<template>
  <section class="answer-process" aria-label="一轮回答">
    <div class="answer-byline">
      <span v-if="signature" class="msg-head">{{ signature }}</span>
      <VBtn class="process-toggle" variant="text" size="small" :aria-label="`${label} · ${action}`" :aria-live="live ? 'polite' : undefined"
        :aria-expanded="expanded" :aria-controls="detailId" @click="expanded = !expanded">
        <span class="process-chevron" :class="{ expanded }" aria-hidden="true" v-html="ICONS.chevronRight"></span>
        <span v-if="hasTool" class="chat-step-icon" aria-hidden="true" v-html="ICONS.wrench"></span>
        <StatusWave :text="label" :active="!!live" /><span class="process-action"> · {{ action }}</span>
      </VBtn>
    </div>
    <div :id="detailId" class="answer-steps">
      <template v-for="step in steps" :key="step.row.key"><slot v-bind="step" /></template>
    </div>
  </section>
</template>

<style scoped>
.answer-process { min-width: 0; }
.answer-byline { display: flex; flex-wrap: wrap; align-items: center; gap: 0 0.65em; }
#app .answer-byline .process-toggle { max-width: 100%; min-width: 0; height: auto; min-height: var(--chat-action); padding-inline: 0.3em; font-size: var(--md-type-label-medium); color: var(--md-on-surface-variant); text-transform: none; letter-spacing: normal; }
.process-toggle :deep(.v-btn__content) { min-width: 0; white-space: normal; overflow-wrap: anywhere; flex-wrap: wrap; gap: 0.1em 0.35em; justify-content: flex-start; text-align: start; }
.process-chevron { display: inline-flex; align-self: center; }
.process-chevron.expanded { transform: rotate(90deg); }
.process-action { white-space: pre; }
.answer-steps { display: flex; flex-direction: column; gap: calc(var(--chat-space) / 2); }
</style>
