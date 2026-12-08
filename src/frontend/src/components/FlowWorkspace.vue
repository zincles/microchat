<script setup lang="ts">
import { computed } from "vue";
import { VBtn } from "vuetify/components";
import FlowEditor from "./FlowEditor.vue";
import { normalizeFlowGraph } from "../utils/flow.ts";
import type { Agent } from "../api/types.ts";
import type { FlowTraceState } from "../composables/useFlowTrace.ts";

const props = defineProps<{ agent?: Agent | null; execution: FlowTraceState }>();
const emit = defineEmits<{ "edit-agent": [id: string] }>();
const graph = computed(() => normalizeFlowGraph(props.agent?.flow ?? null));
const traceLabel = computed(() => {
  switch (props.execution.trace?.status) {
    case "running": return "运行中";
    case "done": return "上次运行已完成";
    case "error": return "上次运行失败";
    case "canceled": return "上次运行已取消";
    default: return props.execution.loading || props.execution.error ? "" : "还没有执行记录";
  }
});
</script>

<template>
  <section id="flow-workspace" aria-label="FlowAgent 工作流">
    <div class="flow-workspace-head">
      <p class="hint">当前对话的执行视图（只读），可查看节点状态、输入输出与真实请求体。</p>
      <span class="flow-workspace-status">{{ traceLabel }}</span>
      <VBtn v-if="props.agent?.id" variant="text" size="small" type="button"
        title="打开这个助手的流程编辑器" @click="emit('edit-agent', props.agent.id)">编辑助手流程</VBtn>
    </div>
    <FlowEditor v-if="props.agent?.id" :graph="graph" :agent-id="props.agent.id"
      :active-node-id="execution.trace?.active_node_id" :node-states="execution.trace?.node_states"
      :running="execution.trace?.status === 'running'" readonly :trace-steps="execution.trace?.steps"
      :trace-loading="execution.loading" :trace-error="execution.error" />
  </section>
</template>
