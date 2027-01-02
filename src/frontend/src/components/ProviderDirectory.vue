<script setup lang="ts">
import { computed, reactive, shallowRef, useId, useTemplateRef, watch } from "vue";
import { VBtn, VCard, VCardActions, VCardText, VCardTitle, VDialog, VList, VListItem, VMenu, VSelect, VTextField } from "vuetify/components";
import type { ProviderGroup, ProviderView } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import { providerDisplayName } from "../utils/format.ts";
import { filterProviderDirectory, providerScopes, type ProviderScope } from "../utils/providerDirectory.ts";
import { sharedApi } from "../utils/prefs.ts";
import ProviderDirectoryRow from "./ProviderDirectoryRow.vue";

const { providers, groups, deleting, busy = false, refreshDirectory } = defineProps<{
  providers: ProviderView[];
  groups: ProviderGroup[];
  deleting: ReadonlySet<string>;
  busy?: boolean;
  refreshDirectory: () => Promise<void>;
}>();
const emit = defineEmits<{
  edit: [provider: ProviderView, modelQuery?: string];
  remove: [id: string];
  create: [groupId: string];
}>();

const api = sharedApi();
const directoryId = useId();
const expanded = reactive(new Set<string>());
const search = shallowRef("");
const scope = shallowRef<ProviderScope>("全部渠道");
const directory = computed(() => filterProviderDirectory(providers, groups, search.value ?? "", scope.value));
const searchField = useTemplateRef<InstanceType<typeof VTextField>>("searchField");
const searchCollapsed = reactive(new Set<string>());
watch([search, scope], () => searchCollapsed.clear());

function isOpen(id: string) {
  return directory.value.filtered ? !searchCollapsed.has(id) : expanded.has(id);
}

function toggle(id: string) {
  const set = directory.value.filtered ? searchCollapsed : expanded;
  if (!set.delete(id)) set.add(id);
}

function clearFilters() {
  search.value = "";
  scope.value = "全部渠道";
  searchField.value?.focus();
}

const editor = shallowRef<{ kind: "create" } | { kind: "edit" | "dissolve"; group: ProviderGroup }>();
let initialMembers: string[] = [];
const name = shallowRef("");
const selected = shallowRef<string[]>([]);
const saving = shallowRef(false);
const error = shallowRef("");
const addGroup = useTemplateRef<InstanceType<typeof VBtn>>("addGroup");
let returnGroupId: string | undefined;

function groupMenuId(id: string) {
  return `${directoryId}-actions-${id}`;
}

const options = computed(() => providers.map(provider => {
  const name = providerDisplayName(provider);
  const channel = name === provider.id ? name : `${name}（${provider.id}）`;
  const protocol = provider.protocol_name || provider.protocol;
  const location = provider.group ? `渠道组：${provider.group.name}` : "未分组";
  return { value: provider.id, title: [channel, protocol, location].filter(Boolean).join(" · ") };
}));

function openEditor(group?: ProviderGroup, dissolve = false) {
  returnGroupId = group?.id;
  error.value = "";
  name.value = group?.name ?? "";
  initialMembers = group ? providers.filter(p => p.group?.id === group.id).map(p => p.id) : [];
  selected.value = initialMembers.slice();
  editor.value = group ? { kind: dissolve ? "dissolve" : "edit", group } : { kind: "create" };
}

function restoreFocus() {
  const trigger = returnGroupId && document.getElementById(groupMenuId(returnGroupId));
  if (trigger && trigger.getClientRects().length) trigger.focus();
  else addGroup.value?.$el.focus();
  returnGroupId = undefined;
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
      returnGroupId = undefined;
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
    await refreshDirectory();
    editor.value = undefined;
  } catch (e: unknown) {
    error.value = `操作失败：${e instanceof Error ? e.message : String(e)}`;
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <div class="provider-directory">
    <div class="panel-head directory-head">
      <h3>渠道（{{ providers.length }}）</h3>
      <div class="directory-actions">
        <VBtn color="primary" variant="flat" type="button" :disabled="busy" @click="emit('create', '')">
          <template #prepend><span class="directory-icon" aria-hidden="true" v-html="ICONS.plus"></span></template>
          新建渠道
        </VBtn>
        <VBtn ref="addGroup" variant="text" type="button" :disabled="busy" @click="openEditor()">新建渠道组</VBtn>
      </div>
    </div>
    <div class="directory-filters">
      <VTextField ref="searchField" v-model="search" aria-label="搜索渠道、服务商、分组或模型" placeholder="搜索渠道、服务商、分组或模型"
        clearable hide-details density="compact" variant="solo-filled" rounded="lg" flat>
        <template #prepend-inner><span class="settings-search-icon" aria-hidden="true" v-html="ICONS.search"></span></template>
      </VTextField>
      <div class="directory-scopes" role="group" aria-label="显示范围">
        <VBtn v-for="option in providerScopes" :key="option" type="button" size="small"
          :variant="scope === option ? 'tonal' : 'text'" :color="scope === option ? 'primary' : undefined"
          :aria-label="option" :aria-pressed="scope === option" @click="scope = option">
          {{ option === "模型选择器中隐藏" ? "选择器中隐藏" : option }}
        </VBtn>
      </div>
    </div>
    <div v-if="directory.filtered" class="directory-results">
      <span class="settings-list-note" role="status">
        {{ directory.count ? `找到 ${directory.count} 个渠道` : directory.folders.length ? `找到 ${directory.folders.length} 个空组` : "没有匹配的渠道或分组" }}
      </span>
      <VBtn variant="text" size="small" type="button" @click="clearFilters">清除筛选</VBtn>
    </div>
    <ul v-if="directory.root.length || directory.folders.length" id="provider-list" class="settings-list" aria-label="渠道">
      <li v-for="{ group, members, total } in directory.folders" :key="`folder-${group.id}`" class="directory-folder">
        <div class="settings-list-row directory-folder-row">
          <VBtn type="button" variant="text" class="settings-list-entry" :aria-expanded="isOpen(group.id)"
            :aria-controls="`${directoryId}-${group.id}`" @click="toggle(group.id)">
            <span class="settings-list-icon" aria-hidden="true" v-html="ICONS.folder"></span>
            <span class="settings-list-copy">
              <strong>{{ group.name }}</strong>
              <span class="settings-list-note">{{ members.length === total ? `${total} 个渠道` : `显示 ${members.length} / ${total} 个渠道` }}</span>
            </span>
            <span class="settings-list-chevron directory-chevron" :class="{ 'is-open': isOpen(group.id) }"
              aria-hidden="true" v-html="ICONS.chevronRight"></span>
          </VBtn>
          <VMenu location="bottom end" scroll-strategy="close">
            <template #activator="{ props: activatorProps }">
              <VBtn v-bind="activatorProps" :id="groupMenuId(group.id)" icon variant="text" type="button" class="directory-more"
                :aria-label="`${group.name} 的分组操作`" :disabled="busy">
                <span class="directory-icon" aria-hidden="true" v-html="ICONS.more"></span>
              </VBtn>
            </template>
            <VList role="menu" :aria-label="`${group.name} 的分组操作`">
              <VListItem role="menuitem" title="编辑渠道组" :disabled="busy" @click="openEditor(group)" />
              <VListItem role="menuitem" title="解散渠道组" class="text-error" :disabled="busy" @click="openEditor(group, true)" />
            </VList>
          </VMenu>
        </div>
        <div v-show="isOpen(group.id)" :id="`${directoryId}-${group.id}`" class="directory-members">
          <ul v-if="members.length" class="settings-list" :aria-label="`${group.name}中的渠道`">
            <ProviderDirectoryRow v-for="provider in members" :key="provider.id" :provider="provider" :busy="busy"
              :match="directory.matches.get(provider.id)" :deleting="deleting.has(provider.id)"
              @edit="query => emit('edit', provider, query)" @remove="emit('remove', provider.id)" />
          </ul>
          <p v-else class="manage-empty">组内还没有渠道</p>
          <VBtn color="primary" variant="text" size="small" type="button" :disabled="busy"
            :aria-label="`在 ${group.name} 中新建渠道`" @click="emit('create', group.id)">在此新建渠道</VBtn>
        </div>
      </li>
      <ProviderDirectoryRow v-for="provider in directory.root" :key="`provider-${provider.id}`" :provider="provider" :busy="busy"
        :match="directory.matches.get(provider.id)" :deleting="deleting.has(provider.id)"
        @edit="query => emit('edit', provider, query)" @remove="emit('remove', provider.id)" />
    </ul>
    <p v-else-if="!directory.filtered" class="manage-empty">还没有渠道</p>

    <VDialog :model-value="!!editor" :persistent="saving" attach="#app" class="dialog-soft-scrim" width="480"
      :aria-labelledby="`${directoryId}-title`" @update:model-value="value => { if (!value && !saving) editor = undefined; }"
      @after-leave="restoreFocus">
      <VCard v-if="editor">
        <form @submit.prevent="submit">
          <VCardTitle :id="`${directoryId}-title`" class="directory-dialog-title">
            {{ editor.kind === "dissolve" ? "解散渠道组" : editor.kind === "edit" ? "编辑渠道组" : "新建渠道组" }}
          </VCardTitle>
          <VCardText>
            <p v-if="editor.kind === 'dissolve'">解散「{{ editor.group.name }}」后，成员会回到渠道列表顶层，所有渠道和模型都会保留。</p>
            <template v-else>
              <VTextField v-model="name" label="渠道组名称" variant="outlined" density="compact" required autofocus :disabled="saving" />
              <VSelect v-model="selected" :items="options" label="渠道组成员" multiple variant="outlined" density="compact"
                :disabled="saving" hint="可留空。取消选择会将渠道移回顶层，选择其他组的渠道会将其移入当前组。" persistent-hint>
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
.directory-filters {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--chat-space);
  margin-block: var(--settings-inset) var(--chat-space);
}

#provider-list {
  background: var(--md-surface-container-low);
  border: 1px solid var(--line);
  border-radius: var(--md-shape-lg);
}

.directory-icon { display: inline-flex; }

.directory-folder-row { padding-inline-end: var(--chat-space); }

#app .provider-directory :deep(.directory-more) {
  flex: none;
  width: var(--md-touch-target);
  height: var(--md-touch-target);
  min-width: 0;
  padding: .75em;
  color: var(--md-on-surface-variant);
}
.provider-directory :deep(.directory-more .v-btn__content),
.provider-directory :deep(.directory-more .directory-icon) { display: grid; width: 100%; height: 100%; place-items: center; }
.provider-directory :deep(.directory-more svg) { width: 100%; height: 100%; }

#app :is(.directory-actions, .directory-scopes, .directory-results, .directory-members) > .v-btn {
  min-height: var(--md-touch-target);
}

.directory-head,
.directory-actions,
.directory-scopes,
.directory-results {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: calc(var(--chat-space) / 2);
}

#settings-view .directory-head { flex-direction: row; align-items: center; }
#app .directory-scopes .v-btn[aria-pressed="false"] { color: var(--md-on-surface-variant); }

.directory-results {
  justify-content: space-between;
  margin-block-end: var(--chat-space);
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

.directory-dialog-title,
.directory-dialog-title + :deep(.v-card-text) {
  overflow-wrap: anywhere;
  white-space: normal;
}
</style>
