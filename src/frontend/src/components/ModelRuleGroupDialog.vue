<script setup lang="ts">
import { computed, shallowRef, useId } from "vue";
import { VBtn, VCard, VCardActions, VCardText, VCardTitle, VDialog, VSelect, VTextField } from "vuetify/components";
import type { ModelDefineRule, ModelRule, ModelRuleGroup } from "../api/types.ts";
import type { modelRuleIdentity } from "../utils/modelRuleIdentity.ts";
import { editRuleGroup } from "../utils/modelRuleGroups.ts";

const props = defineProps<{
  rules: ModelRule[];
  group?: ModelRuleGroup;
  identity: ReturnType<typeof modelRuleIdentity>;
  describeRule: (rule: ModelDefineRule) => string;
  dissolve?: boolean;
}>();
const emit = defineEmits<{ apply: [rules: ModelRule[], expandedGroupId?: string]; close: [] }>();
const titleId = useId();
const name = shallowRef(props.group?.name ?? "");
const groupId = props.group?.id ?? (globalThis.crypto?.randomUUID?.() ?? `group-${Date.now()}-${Math.random().toString(36).slice(2)}`);
const selected = shallowRef(props.group?.rules.map(props.identity.id) ?? []);
const options = computed(() => {
  let number = 0;
  return props.rules.flatMap(item => {
    const location = item.kind === "group" ? item.name : "未分组";
    const members = item.kind === "group" ? item.rules : [item];
    return members.map(rule => ({
      value: props.identity.id(rule),
      title: `${++number}. ${props.describeRule(rule)}`,
      props: { subtitle: location },
    }));
  });
});
const draft = computed(() => editRuleGroup(props.rules, groupId, name.value.trim(), new Set(selected.value), props.identity.id));
function submit() {
  if (props.dissolve) {
    emit("apply", props.rules.flatMap(item => item.kind === "group" && item.id === groupId ? item.rules : [item]));
  } else if (name.value.trim()) {
    emit("apply", draft.value.rules, groupId);
  }
}
</script>

<template>
  <VDialog :model-value="true" attach="#app" class="dialog-soft-scrim" width="480" :aria-labelledby="titleId"
    @update:model-value="open => { if (!open) emit('close'); }">
    <VCard>
      <form @submit.prevent="submit">
        <VCardTitle :id="titleId">{{ dissolve ? "解散规则组" : group ? "编辑规则组" : "新建规则组" }}</VCardTitle>
        <VCardText>
          <p v-if="dissolve">解散「{{ group?.name }}」后，组内规则将按当前顺序原位展开。</p>
          <template v-else>
            <VTextField v-model="name" label="分组名称" variant="outlined" density="compact" required autofocus />
            <VSelect v-model="selected" :items="options" label="组内规则" multiple variant="outlined" density="compact"
              hint="可留空。选择其他组的规则会将其移入本组，取消选择会将本组规则移回顶层。" persistent-hint>
              <template #selection="{ index }"><span v-if="index === 0">已选择 {{ selected.length }} 条规则</span></template>
            </VSelect>
            <p v-if="draft.reordered" role="status" class="mt-3">组内规则需要连续排列，规则将按新的列表顺序匹配。</p>
          </template>
        </VCardText>
        <VCardActions>
          <VBtn type="button" variant="text" @click="emit('close')">取消</VBtn>
          <VBtn type="submit" variant="flat" :color="dissolve ? 'error' : 'primary'" :disabled="!dissolve && !name.trim()">
            {{ dissolve ? "确认解散" : "完成" }}
          </VBtn>
        </VCardActions>
      </form>
    </VCard>
  </VDialog>
</template>
