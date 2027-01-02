<script setup lang="ts">
import { computed, shallowRef, useId, watch } from "vue";
import { VBtn, VList, VListItem, VMenu } from "vuetify/components";
import type { ProviderView } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import { providerDisplayName, providerProbeMessage } from "../utils/format.ts";
import { sharedApi } from "../utils/prefs.ts";
import type { ProviderModelMatch } from "../utils/providerDirectory.ts";
import ProviderMark from "./ProviderMark.vue";

const props = defineProps<{ provider: ProviderView; match?: ProviderModelMatch; deleting: boolean; busy: boolean }>();
const emit = defineEmits<{ edit: [modelQuery?: string]; remove: [] }>();
const name = computed(() => providerDisplayName(props.provider));
const channelLabel = computed(() => name.value === props.provider.id ? name.value : `${name.value}（${props.provider.id}）`);
const modelCount = computed(() => props.provider.models?.length ?? 0);
const factsId = useId();
const moreId = `${factsId}-more`;
const canTest = computed(() => !props.provider.disabled && props.provider.vendor !== "dummy"
  && props.provider.vendor !== "strategy" && props.provider.protocol !== "systemone");

type Probe = { state: "checking" | "success" | "error"; message: string };
const probe = shallowRef<Probe>();
const testDisabled = computed(() => props.busy || props.deleting || probe.value?.state === "checking");
// 保存或重新读取渠道后，旧配置的测试结果就不再适用。
watch(() => props.provider, () => { probe.value = undefined; }, { flush: "sync" });

async function testConnection(): Promise<void> {
  if (!canTest.value || testDisabled.value) return;
  const checking: Probe = { state: "checking", message: "正在测试连接…" };
  document.getElementById(moreId)?.focus({ preventScroll: true });
  probe.value = checking;
  let result: Probe;
  try {
    const response = await sharedApi().testProvider(props.provider.id);
    result = { state: response.ok ? "success" : "error", message: providerProbeMessage(response, "test") };
  } catch (error: unknown) {
    result = { state: "error", message: `连接失败：${error instanceof Error ? error.message : String(error)}` };
  }
  if (probe.value === checking) probe.value = result;
}

function dismissResult(): void {
  probe.value = undefined;
  document.getElementById(moreId)?.focus({ preventScroll: true });
}
</script>

<template>
  <li class="settings-list-row provider-row">
    <VBtn type="button" variant="text" class="settings-list-entry provider-open" :disabled="busy || deleting"
      :aria-label="name === provider.id ? name : `${name} ${provider.id}`"
      :aria-describedby="factsId" title="编辑连接设置" @click="emit('edit')">
      <ProviderMark :vendor="provider.vendor" :name="provider.vendor_name || provider.vendor" />
      <span class="provider-identity">
        <strong :title="name">{{ name }}</strong>
        <code v-if="name !== provider.id" :title="provider.id">{{ provider.id }}</code>
      </span>
    </VBtn>
    <VBtn type="button" variant="text" class="model-link" :disabled="busy || deleting"
      :aria-label="`查看 ${channelLabel} 的全部模型（${modelCount} 个）`" @click="emit('edit', '')">
      {{ modelCount }} 个模型
      <span class="model-arrow" aria-hidden="true" v-html="ICONS.chevronRight"></span>
    </VBtn>
    <VMenu location="bottom end" scroll-strategy="close">
      <template #activator="{ props: activatorProps }">
        <VBtn v-bind="activatorProps" :id="moreId" type="button" variant="text" icon class="directory-more" :loading="deleting"
          :disabled="busy || deleting" :aria-label="`${channelLabel} 的更多操作`" title="更多操作">
          <span class="directory-icon" aria-hidden="true" v-html="ICONS.more"></span>
        </VBtn>
      </template>
      <VList role="menu" :aria-label="`${channelLabel} 的操作`" density="compact">
        <VListItem v-if="canTest" role="menuitem" title="测试连接" :disabled="testDisabled" :aria-disabled="testDisabled" @click="testConnection" />
        <VListItem role="menuitem" title="删除渠道" class="text-error" :disabled="busy || deleting" :aria-disabled="busy || deleting" @click="emit('remove')" />
      </VList>
    </VMenu>
    <div :id="factsId" class="provider-facts">
      <span class="provider-state" :class="{ enabled: !provider.disabled }">{{ provider.disabled ? "已停用" : "已启用" }}</span>
      <span>{{ provider.vendor_name || provider.vendor }}<template v-if="provider.vendor !== 'strategy'"> · {{ provider.protocol_name || provider.protocol }}</template></span>
      <span v-if="provider.strategy">{{ provider.strategy.candidates.length }} 个候选</span>
      <span v-else-if="provider.vendor !== 'dummy'">{{ provider.has_key ? "已保存密钥" : "未保存密钥" }}</span>
      <span v-if="provider.hidden_in_picker">模型选择器中隐藏</span>
      <span v-if="provider.model_filter" :title="`导入筛选：${provider.model_filter}`">已筛选</span>
    </div>
    <VBtn v-if="match" type="button" variant="text" class="provider-match" :disabled="busy || deleting"
      :aria-label="`查看 ${channelLabel} 的 ${match.count} 个匹配模型，包括 ${match.label}`" @click="emit('edit', match.query)">
      <span>查看 {{ match.count }} 个匹配模型</span>
      <span class="match-sample" :title="match.label">{{ match.label }}</span>
      <span class="model-arrow" aria-hidden="true" v-html="ICONS.chevronRight"></span>
    </VBtn>
    <div v-if="probe" class="probe-result" :class="{ 'probe-error': probe.state === 'error' }">
      <span role="status" aria-atomic="true">{{ probe.message }}</span>
      <div v-if="probe.state !== 'checking'" class="probe-actions">
        <VBtn v-if="probe.state === 'error'" variant="text" size="small" type="button" :disabled="testDisabled" aria-label="重试连接测试" @click="testConnection">重试</VBtn>
        <VBtn variant="text" size="small" type="button" aria-label="收起测试结果" @click="dismissResult">收起</VBtn>
      </div>
    </div>
  </li>
</template>

<style scoped>
.provider-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  gap: 0 calc(var(--chat-space) / 2);
  padding: calc(.75 * var(--chat-space)) var(--chat-space);
}
#app .provider-open {
  justify-content: stretch;
  min-height: var(--md-touch-target);
  font-size: inherit;
  padding: .25em .5em;
  border-radius: var(--md-shape-md);
  letter-spacing: normal;
  text-transform: none;
}
.provider-open :deep(.v-btn__content) { width: 100%; justify-content: flex-start; }
.provider-identity {
  display: flex;
  flex: 1;
  flex-wrap: wrap;
  align-items: baseline;
  min-width: 0;
  text-align: start;
  gap: .1em .7em;
}
.provider-identity strong, .provider-identity code {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.provider-identity strong { font-size: var(--md-type-body-large); font-weight: 600; }
.provider-identity code, .provider-facts { color: var(--md-on-surface-variant); font-size: var(--md-type-label-medium); }
#app .model-link, #app .provider-match {
  min-height: var(--md-touch-target);
  color: var(--md-primary);
  text-transform: none;
  letter-spacing: normal;
}
#app .model-link { min-width: 0; padding-inline: .45em; font-size: var(--md-type-label-large); }
.model-link :deep(.v-btn__content) { gap: .2em; }
.model-arrow { display: inline-flex; }
.model-arrow :deep(svg) { width: 1em; height: 1em; }
.provider-facts, .probe-result, #app .provider-match { grid-column: 1 / -1; min-width: 0; }
.provider-facts, .probe-result {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: .3em 1em;
  overflow-wrap: anywhere;
}
.provider-facts { padding: 0 .65em .25em; }
.provider-state { display: inline-flex; align-items: center; gap: .4em; }
.provider-state::before { content: ""; width: .55em; height: .55em; border-radius: 50%; border: 1px solid currentColor; }
.provider-state.enabled::before { background: var(--md-primary); border-color: var(--md-primary); }
#app .provider-match { height: auto; padding-inline: .55em; border-radius: var(--md-shape-md); }
.provider-match :deep(.v-btn__content) { display: flex; width: 100%; min-width: 0; gap: var(--chat-space); }
.match-sample { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; text-align: start; color: var(--md-on-surface-variant); }
.probe-result { justify-content: space-between; margin: var(--chat-space) .5em 0; padding-block-start: var(--chat-space); border-top: 1px solid var(--line); font-size: var(--md-type-body-medium); }
.probe-actions { display: flex; gap: calc(var(--chat-space) / 2); }
.probe-error { color: var(--md-error); }
</style>
