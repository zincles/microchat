<script setup lang="ts">
import { computed } from "vue";
import { VBtn } from "vuetify/components";
import type { ProviderView } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import { providerDisplayName } from "../utils/format.ts";

const props = defineProps<{ provider: ProviderView; deleting: boolean; busy: boolean }>();
const emit = defineEmits<{ edit: []; remove: [] }>();
const name = computed(() => providerDisplayName(props.provider));
</script>

<template>
  <li class="settings-list-row">
    <VBtn type="button" variant="text" class="settings-list-entry manage-entry" :disabled="busy || deleting" @click="emit('edit')">
      <span class="settings-list-copy">
        <span class="manage-meta manage-name">
          <strong>{{ name }}</strong>
          <code v-if="name !== provider.id">{{ provider.id }}</code>
          <span v-if="provider.disabled">已停用</span>
        </span>
        <span class="manage-meta">
          <span>{{ provider.vendor_name || provider.vendor }}</span>
          <span v-if="provider.vendor !== 'strategy'">{{ provider.protocol_name || provider.protocol }}</span>
          <span v-if="provider.hidden_in_picker">选单中隐藏</span>
          <span>{{ provider.models?.length ?? 0 }} 个模型</span>
          <span v-if="provider.strategy">{{ provider.strategy.candidates.length }} 个候选</span>
          <span v-else>{{ provider.has_key ? "密钥已配置" : "未配置密钥" }}</span>
          <span v-if="provider.model_filter" :title="`只导入匹配：${provider.model_filter}`">已筛选</span>
        </span>
      </span>
      <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
    </VBtn>
    <div class="manage-actions">
      <VBtn variant="text" size="small" type="button" class="manage-delete" :loading="deleting" :disabled="busy || deleting" :aria-label="`删除 ${name}`" @click="emit('remove')">删除</VBtn>
    </div>
  </li>
</template>
