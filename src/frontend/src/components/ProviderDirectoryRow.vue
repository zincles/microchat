<script setup lang="ts">
import { computed } from "vue";
import { VBtn, VList, VListItem, VMenu } from "vuetify/components";
import type { ProviderView } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import { providerDisplayName } from "../utils/format.ts";
import type { ProviderModelMatch } from "../utils/providerDirectory.ts";

const props = defineProps<{ provider: ProviderView; match?: ProviderModelMatch; deleting: boolean; busy: boolean }>();
const emit = defineEmits<{ edit: [modelQuery?: string]; remove: [] }>();
const name = computed(() => providerDisplayName(props.provider));
const channelLabel = computed(() => name.value === props.provider.id ? name.value : `${name.value}（${props.provider.id}）`);
</script>

<template>
  <li class="settings-list-row provider-row">
    <VBtn type="button" variant="text" class="settings-list-entry manage-entry" :disabled="busy || deleting" @click="emit('edit')">
      <span class="settings-list-copy">
        <span class="manage-meta manage-name">
          <strong>{{ name }}</strong>
          <code v-if="name !== provider.id">{{ provider.id }}</code>
          <span class="provider-status">{{ provider.disabled ? "已停用" : "已启用" }}</span>
        </span>
        <span class="manage-meta">
          <span>{{ provider.vendor_name || provider.vendor }}</span>
          <span v-if="provider.vendor !== 'strategy'">{{ provider.protocol_name || provider.protocol }}</span>
          <span v-if="provider.hidden_in_picker">模型选择器中隐藏</span>
          <span>{{ provider.models?.length ?? 0 }} 个模型</span>
          <span v-if="provider.strategy">{{ provider.strategy.candidates.length }} 个候选</span>
          <span v-else-if="provider.vendor !== 'dummy'">{{ provider.has_key ? "已保存密钥" : "未填写密钥" }}</span>
          <span v-if="provider.model_filter" :title="`只导入匹配：${provider.model_filter}`">已筛选</span>
        </span>
      </span>
      <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
    </VBtn>
    <div class="manage-actions">
      <VMenu location="bottom end" scroll-strategy="close">
        <template #activator="{ props: activatorProps }">
          <VBtn v-bind="activatorProps" variant="text" size="small" type="button" :loading="deleting"
            :disabled="busy || deleting" :aria-label="`${channelLabel} 的更多操作`">更多</VBtn>
        </template>
        <VList role="menu" :aria-label="`${channelLabel} 的操作`" density="compact">
          <VListItem role="menuitem" title="查看全部模型" :disabled="busy || deleting" @click="emit('edit', '')" />
          <VListItem role="menuitem" title="删除渠道" class="text-error" :disabled="busy || deleting" @click="emit('remove')" />
        </VList>
      </VMenu>
    </div>
    <VBtn v-if="match" type="button" variant="text" class="provider-match" :disabled="busy || deleting"
      :aria-label="`查看 ${channelLabel} 的 ${match.count} 个匹配模型，包括 ${match.label}`" @click="emit('edit', match.query)">
      <span>查看 {{ match.count }} 个匹配模型</span>
      <span class="match-sample" :title="match.label">{{ match.label }}</span>
      <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
    </VBtn>
  </li>
</template>

<style scoped>
.provider-row { display: grid; grid-template-columns: minmax(0, 1fr) auto; row-gap: 0; }
.provider-status { font-size: var(--md-type-label-medium); }
#app .provider-match {
  grid-column: 1 / -1;
  min-width: 0;
  min-height: var(--md-touch-target);
  height: auto;
  padding-inline: var(--settings-inset);
  border-radius: 0;
  color: var(--md-primary);
  text-transform: none;
  letter-spacing: normal;
}
.provider-match :deep(.v-btn__content) { display: flex; min-width: 0; gap: var(--chat-space); }
.match-sample { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; text-align: start; color: var(--md-on-surface-variant); }
</style>
