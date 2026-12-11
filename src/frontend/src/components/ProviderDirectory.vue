<script setup lang="ts">
import { computed, reactive, shallowRef, useId, useTemplateRef } from "vue";
import { VBtn, VCard, VCardActions, VCardText, VCardTitle, VDialog, VSelect, VTextField } from "vuetify/components";
import type { ProviderGroup, ProviderView } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import { providerDisplayName } from "../utils/format.ts";
import { sharedApi } from "../utils/prefs.ts";
import ProviderDirectoryRow from "./ProviderDirectoryRow.vue";

const { providers, groups, deleting, busy = false } = defineProps<{
  providers: ProviderView[];
  groups: ProviderGroup[];
  deleting: ReadonlySet<string>;
  busy?: boolean;
}>();
const emit = defineEmits<{
  edit: [provider: ProviderView];
  remove: [id: string];
  create: [groupId: string];
  changed: [];
}>();

const api = sharedApi();
const directoryId = useId();
const expanded = reactive(new Set<string>());
const directory = computed(() => {
  const folders = groups.map(group => ({ group, members: [] as ProviderView[] }));
  const byId = new Map(folders.map(folder => [folder.group.id, folder]));
  const root: ProviderView[] = [];
  for (const provider of providers) {
    const folder = provider.group && byId.get(provider.group.id);
    if (folder) folder.members.push(provider);
    else root.push(provider);
  }
  return { folders, root };
});

function toggle(id: string) {
  if (!expanded.delete(id)) expanded.add(id);
}

const editor = shallowRef<{ kind: "create" } | { kind: "edit" | "dissolve"; group: ProviderGroup }>();
let initialMembers: string[] = [];
const name = shallowRef("");
const selected = shallowRef<string[]>([]);
const saving = shallowRef(false);
const error = shallowRef("");
const addGroup = useTemplateRef<InstanceType<typeof VBtn>>("addGroup");
let dialogTrigger: HTMLElement | null = null;

const options = computed(() => providers.map(provider => {
  const name = providerDisplayName(provider);
  const channel = name === provider.id ? name : `${name}（${provider.id}）`;
  const protocol = provider.protocol_name || provider.protocol;
  const location = provider.group ? `文件夹：${provider.group.name}` : "未分组";
  return { value: provider.id, title: [channel, protocol, location].filter(Boolean).join(" · ") };
}));

function openEditor(event: MouseEvent, group?: ProviderGroup, dissolve = false) {
  dialogTrigger = event.currentTarget as HTMLElement;
  error.value = "";
  name.value = group?.name ?? "";
  initialMembers = group ? providers.filter(p => p.group?.id === group.id).map(p => p.id) : [];
  selected.value = initialMembers.slice();
  editor.value = group ? { kind: dissolve ? "dissolve" : "edit", group } : { kind: "create" };
}

function restoreFocus() {
  if (dialogTrigger?.isConnected) dialogTrigger.focus();
  else addGroup.value?.$el.focus();
  dialogTrigger = null;
}

async function submit() {
  const current = editor.value;
  if (!current || saving.value || busy) return;
  const trimmedName = name.value.trim();
  if (current.kind !== "dissolve" && !trimmedName) return;
  saving.value = true;
  error.value = "";
  try {
    if (current.kind === "dissolve") {
      await api.deleteProviderGroup(current.group.id);
      expanded.delete(current.group.id);
      dialogTrigger = null;
    } else if (current.kind === "edit") {
      const selection = new Set(selected.value);
      const membershipChanged = initialMembers.length !== selection.size || initialMembers.some(id => !selection.has(id));
      await api.patchProviderGroup(current.group.id, {
        name: trimmedName,
        ...(membershipChanged ? { provider_ids: selected.value } : {}),
      });
    } else {
      const group = await api.createProviderGroup({ name: trimmedName, provider_ids: selected.value });
      expanded.add(group.id);
    }
    editor.value = undefined;
    emit("changed");
  } catch (e: unknown) {
    error.value = `操作失败：${e instanceof Error ? e.message : String(e)}`;
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <div>
    <div class="panel-head directory-head">
      <h3>渠道（{{ providers.length }}）</h3>
      <div class="directory-actions">
        <VBtn ref="addGroup" variant="tonal" size="small" type="button" :disabled="busy" @click="openEditor($event)">新建文件夹</VBtn>
        <VBtn color="primary" variant="flat" size="small" type="button" :disabled="busy" @click="emit('create', '')">新建渠道</VBtn>
      </div>
    </div>
    <ul id="provider-list" class="settings-list" aria-label="渠道">
      <li v-for="{ group, members } in directory.folders" :key="`folder-${group.id}`" class="directory-folder">
        <div class="settings-list-row directory-folder-row">
          <VBtn type="button" variant="text" class="settings-list-entry" :aria-expanded="expanded.has(group.id)"
            :aria-controls="`${directoryId}-${group.id}`" @click="toggle(group.id)">
            <span class="settings-list-icon" aria-hidden="true" v-html="ICONS.folder"></span>
            <span class="settings-list-copy">
              <strong>{{ group.name }}</strong>
              <span class="settings-list-note">{{ members.length }} 个渠道</span>
            </span>
            <span class="settings-list-chevron directory-chevron" :class="{ 'is-open': expanded.has(group.id) }"
              aria-hidden="true" v-html="ICONS.chevronRight"></span>
          </VBtn>
          <div class="manage-actions directory-actions">
            <VBtn variant="text" size="small" type="button" :disabled="busy" :aria-label="`编辑文件夹 ${group.name}`"
              @click="openEditor($event, group)">编辑</VBtn>
            <VBtn variant="text" size="small" type="button" class="manage-delete" :disabled="busy" :aria-label="`解散文件夹 ${group.name}`"
              @click="openEditor($event, group, true)">解散</VBtn>
          </div>
        </div>
        <div v-show="expanded.has(group.id)" :id="`${directoryId}-${group.id}`" class="directory-members">
          <ul v-if="members.length" class="settings-list" :aria-label="`${group.name}中的渠道`">
            <ProviderDirectoryRow v-for="provider in members" :key="provider.id" :provider="provider" :busy="busy"
              :deleting="deleting.has(provider.id)" @edit="emit('edit', provider)" @remove="emit('remove', provider.id)" />
          </ul>
          <p v-else class="manage-empty">文件夹内还没有渠道</p>
          <VBtn color="primary" variant="text" size="small" type="button" :disabled="busy"
            :aria-label="`在 ${group.name} 中新建渠道`" @click="emit('create', group.id)">在此新建渠道</VBtn>
        </div>
      </li>
      <ProviderDirectoryRow v-for="provider in directory.root" :key="`provider-${provider.id}`" :provider="provider" :busy="busy"
        :deleting="deleting.has(provider.id)" @edit="emit('edit', provider)" @remove="emit('remove', provider.id)" />
    </ul>
    <p v-if="!providers.length && !groups.length" class="manage-empty">还没有渠道</p>

    <VDialog :model-value="!!editor" :persistent="saving" attach="#app" class="dialog-soft-scrim" width="480"
      :aria-labelledby="`${directoryId}-title`" @update:model-value="value => { if (!value && !saving) editor = undefined; }"
      @after-leave="restoreFocus">
      <VCard v-if="editor">
        <form @submit.prevent="submit">
          <VCardTitle :id="`${directoryId}-title`" class="directory-dialog-title">
            {{ editor.kind === "dissolve" ? "解散文件夹" : editor.kind === "edit" ? "编辑文件夹" : "新建文件夹" }}
          </VCardTitle>
          <VCardText>
            <p v-if="editor.kind === 'dissolve'">解散「{{ editor.group.name }}」后，成员会回到渠道列表顶层，所有渠道和模型都会保留。</p>
            <template v-else>
              <VTextField v-model="name" label="文件夹名称" variant="outlined" density="compact" required autofocus :disabled="saving" />
              <VSelect v-model="selected" :items="options" label="文件夹成员" multiple variant="outlined" density="compact"
                :disabled="saving" hint="可留空。取消选择会将成员移回顶层，选择其他文件夹的渠道会将其移入此处。" persistent-hint>
                <template #selection="{ index }"><span v-if="index === 0">已选择 {{ selected.length }} 个渠道</span></template>
              </VSelect>
            </template>
            <p v-if="error" class="status" role="alert">{{ error }}</p>
          </VCardText>
          <VCardActions>
            <VBtn type="button" variant="text" :disabled="saving" @click="editor = undefined">取消</VBtn>
            <VBtn type="submit" variant="flat" :color="editor.kind === 'dissolve' ? 'error' : 'primary'"
              :disabled="busy || (editor.kind !== 'dissolve' && !name.trim())" :loading="saving">
              {{ editor.kind === "dissolve" ? "确认解散" : "保存" }}
            </VBtn>
          </VCardActions>
        </form>
      </VCard>
    </VDialog>
  </div>
</template>

<style scoped>
.directory-head,
.directory-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: calc(var(--chat-space) / 2);
}

.directory-folder + :deep(.settings-list-row),
.directory-folder + .directory-folder {
  border-top: 1px solid var(--md-outline-variant);
}

.directory-chevron.is-open {
  transform: rotate(90deg);
}

.directory-members {
  margin-inline: var(--settings-inset);
  margin-block-end: var(--chat-space);
  padding-inline-start: calc(var(--chat-space) / 2);
  border-inline-start: 1px solid var(--md-outline-variant);
}

.directory-dialog-title {
  white-space: normal;
}

@media (max-width: 480px) {
  .directory-folder-row .settings-list-icon {
    display: none;
  }
}
</style>
