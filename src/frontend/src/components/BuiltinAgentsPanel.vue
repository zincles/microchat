<script setup lang="ts">
import { computed, shallowRef } from "vue";
import { VBtn, VSwitch } from "vuetify/components";
import ModalShell from "./ModalShell.vue";
import AgentAvatar from "./AgentAvatar.vue";
import type { Agent } from "../api/types.ts";
import type { AgentsLibraryResource } from "../composables/agentsLibrary.ts";
import { sharedApi } from "../utils/prefs.ts";

const props = defineProps<{ agentsLibrary: AgentsLibraryResource }>();
const emit = defineEmits<{ close: []; copied: [agent: Agent] }>();
const api = sharedApi();
const agents = computed(() => props.agentsLibrary.snapshot.value?.agents.filter((agent) => agent.builtin) ?? []);
const pending = shallowRef<{ id: string; enabled?: boolean } | null>(null);
const error = shallowRef("");

function switchEnabled(agent: Agent): boolean {
  const change = pending.value;
  return change?.id === agent.id ? change.enabled ?? !agent.hidden : !agent.hidden;
}

async function save(
  change: NonNullable<typeof pending.value>,
  action: "复制" | "启用" | "隐藏",
  request: () => Promise<void | Agent>,
): Promise<void> {
  if (pending.value) return;
  pending.value = change;
  error.value = "";
  let saved = false;
  try {
    const copy = await request();
    saved = true;
    props.agentsLibrary.invalidate();
    await props.agentsLibrary.refresh();
    if (copy) emit("copied", copy);
  } catch (cause) {
    const detail = cause instanceof Error ? cause.message : String(cause);
    error.value = `${saved ? `已${action}，但刷新智能体失败` : `${action}失败`}：${detail}`;
  } finally {
    pending.value = null;
  }
}

function copyAgent(agent: Agent): Promise<void> {
  return save({ id: agent.id }, "复制", () => api.copyAgent(agent.id));
}

function setVisibility(agent: Agent, enabled: boolean): Promise<void> {
  return save({ id: agent.id, enabled }, enabled ? "启用" : "隐藏", () => api.setAgentVisibility(agent.id, !enabled));
}
</script>

<template>
  <ModalShell title="内置助手" aria-label="内置助手" @close="emit('close')">
    <p v-if="error" class="builtin-error" role="alert">{{ error }}</p>
    <ul v-if="agents.length" class="builtin-agents">
      <li v-for="(agent, index) in agents" :key="agent.id" class="builtin-agent-row">
        <label :for="`builtin-agent-switch-${index}`" class="builtin-agent-main">
          <AgentAvatar :id="agent.id" :label="agent.name || agent.id" :avatar="agent.avatar" size="md" />
          <div class="builtin-agent-details">
            <strong>{{ agent.name || agent.id }}</strong>
            <span class="builtin-agent-status">{{ switchEnabled(agent) ? "已启用" : "已隐藏" }}</span>
            <p v-if="agent.description" class="builtin-agent-description">{{ agent.description }}</p>
          </div>
        </label>
        <div class="builtin-agent-actions">
          <VSwitch
            :id="`builtin-agent-switch-${index}`"
            :model-value="switchEnabled(agent)"
            :disabled="pending !== null"
            :aria-label="`启用 ${agent.name || agent.id}`"
            role="switch"
            color="primary"
            density="compact"
            hide-details
            @update:model-value="setVisibility(agent, $event === true)"
          />
          <VBtn
            type="button"
            variant="text"
            size="small"
            :disabled="pending !== null"
            :loading="pending?.id === agent.id && pending.enabled === undefined"
            :aria-label="`复制 ${agent.name || agent.id}`"
            @click="copyAgent(agent)"
          >复制</VBtn>
        </div>
      </li>
    </ul>
    <p v-else>没有内置助手。</p>
  </ModalShell>
</template>

<style scoped>
.builtin-agents { margin: 0; padding: 0; list-style: none; }
.builtin-agent-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.25em 1em;
  padding-block: 0.65em;
}
.builtin-agent-row + .builtin-agent-row { border-top: 1px solid var(--md-outline-variant); }
.builtin-agent-main { display: flex; flex: 1 1 14em; flex-wrap: wrap; align-items: center; gap: 0.25em 1em; min-width: 0; cursor: pointer; }
.builtin-agent-details { flex: 1 1 12em; min-width: 0; overflow-wrap: anywhere; }
.builtin-agent-status, .builtin-agent-description { color: var(--md-on-surface-variant); }
.builtin-agent-status { margin-inline-start: 0.65em; font-size: var(--md-type-label-medium); }
.builtin-agent-description { margin: 0.25em 0 0; font-size: var(--md-type-body-small); }
.builtin-agent-actions { display: flex; align-items: center; gap: 0.5em; margin-inline-start: auto; }
.builtin-error { margin: 0 0 0.5em; color: var(--md-error); overflow-wrap: anywhere; }
</style>
