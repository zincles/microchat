<script setup lang="ts">
// SillyTavern 角色卡导入：PNG / JSON 由后端只读解析成 Agent 字段，
// 前端确认后用现有 POST /agents 建智能体；PNG 卡片的头像裁成 256px WebP 再提交。
import { computed, ref, shallowRef } from "vue";
import { VBtn } from "vuetify/components";
import AgentAvatar from "./AgentAvatar.vue";
import ModalShell from "./ModalShell.vue";
import { sharedApi } from "../utils/prefs.ts";
import { resizeAvatarDataUrl } from "../utils/avatar.ts";
import type { Agent, AgentAvatarInput, TavernCharacterCard } from "../api/types.ts";

const emit = defineEmits<{ imported: [agent: Agent] }>();
const api = sharedApi();

const input = ref<HTMLInputElement | null>(null);
const parsing = ref(false);
const importing = ref(false);
const status = ref("");
const parseError = ref("");
const importError = ref("");
const preview = shallowRef<TavernCharacterCard | null>(null);

const previewAvatar = computed<AgentAvatarInput | null>(() => {
  const data = preview.value?.avatar_data_url;
  return data ? { kind: "image", image_data: data } : null;
});
const promptChars = computed(() => Array.from(preview.value?.system_prompt ?? "").length);
const alternateGreetings = computed(() => preview.value?.alternate_greetings ?? []);

async function pickCharacterCard(event: Event): Promise<void> {
  const target = event.target as HTMLInputElement;
  const file = target.files?.[0];
  if (!file || parsing.value) return;
  parsing.value = true;
  parseError.value = "";
  status.value = `解析 ${file.name} 中…`;
  try {
    preview.value = await api.parseTavernCharacter(file);
    status.value = `已解析：${preview.value.name}`;
  } catch (error) {
    parseError.value = `解析失败：${error instanceof Error ? error.message : String(error)}`;
    status.value = "";
  } finally {
    target.value = "";
    parsing.value = false;
  }
}

function closePreview(): void {
  preview.value = null;
  importError.value = "";
}

async function importCharacter(): Promise<void> {
  const card = preview.value;
  if (!card || importing.value) return;
  importing.value = true;
  importError.value = "";
  try {
    let avatar: AgentAvatarInput | undefined;
    if (card.avatar_data_url) {
      avatar = { kind: "image", image_data: await resizeAvatarDataUrl(card.avatar_data_url) };
    }
    const agent = await api.createAgent({
      name: card.name,
      description: card.description,
      system_prompt: card.system_prompt,
      first_message: card.first_message,
      alternate_greetings: card.alternate_greetings ?? [],
      avatar,
    });
    status.value = `已导入智能体「${agent.name}」`;
    closePreview();
    emit("imported", agent);
  } catch (error) {
    importError.value = `导入失败：${error instanceof Error ? error.message : String(error)}`;
  } finally {
    importing.value = false;
  }
}
</script>

<template>
  <section class="settings-group">
    <h3 id="setting-import-character" tabindex="-1">角色卡</h3>
    <div class="settings-group-body">
      <div class="io-head"><b>SillyTavern 角色卡</b><i class="io-tag">.png / .json</i></div>
      <p class="hint">把角色卡转换成智能体。PNG 卡片会连同头像一起导入；备用开场白会保留；世界书等首版不导入的内容仍会在预览里列出。</p>
      <div class="row">
        <VBtn color="primary" variant="flat" size="small" type="button" :loading="parsing" :disabled="parsing" @click="input?.click()">选择角色卡…</VBtn>
        <input ref="input" type="file" accept=".png,.json,image/png,application/json" hidden @change="pickCharacterCard" />
        <span class="status" role="status">{{ status }}</span>
      </div>
      <p v-if="parseError" class="status" role="alert">{{ parseError }}</p>
    </div>

    <ModalShell v-if="preview" title="角色卡预览" :width="720" @close="closePreview">
      <div class="character-preview">
        <AgentAvatar size="lg" :id="preview.name" :label="preview.name" :avatar="previewAvatar" />
        <div class="character-copy">
          <b>{{ preview.name }}</b>
          <span>
            {{ preview.source_format === "png" ? "PNG 角色卡" : "JSON 角色卡" }}
            <template v-if="preview.spec"> · {{ preview.spec }}</template>
          </span>
          <p v-if="preview.description">{{ preview.description }}</p>
        </div>
      </div>

      <div v-if="preview.warnings?.length" class="character-warnings" role="status">
        <p v-for="warning in preview.warnings" :key="warning">{{ warning }}</p>
      </div>

      <details class="character-block">
        <summary>系统提示词（{{ promptChars }} 字）</summary>
        <pre>{{ preview.system_prompt }}</pre>
      </details>
      <details class="character-block">
        <summary>开场白{{ preview.first_message ? "" : "（空）" }}</summary>
        <pre>{{ preview.first_message || "这张角色卡没有开场白。" }}</pre>
      </details>
      <details v-if="alternateGreetings.length" class="character-block">
        <summary>备用开场白（{{ alternateGreetings.length }} 条）</summary>
        <pre v-for="(greeting, index) in alternateGreetings" :key="index">{{ greeting }}</pre>
      </details>
      <p class="hint">导入后会打开智能体编辑器，名称、提示词、开场白都可以继续修改。头像会压成 256px 的方形 WebP。</p>
      <p v-if="importError" class="status" role="alert">{{ importError }}</p>

      <template #actions>
        <VBtn variant="text" type="button" :disabled="importing" @click="closePreview">取消</VBtn>
        <VBtn color="primary" variant="flat" type="button" :loading="importing" :disabled="importing" @click="importCharacter">导入为智能体</VBtn>
      </template>
    </ModalShell>
  </section>
</template>

<style scoped>
.character-preview { display: flex; align-items: flex-start; gap: 0.8em; }
.character-copy { display: flex; flex-direction: column; min-width: 0; gap: 0.15em; }
.character-copy b { font-size: var(--md-type-title-medium); overflow-wrap: anywhere; }
.character-copy span { color: var(--md-on-surface-variant); font-size: var(--md-type-label-medium); }
.character-copy p { margin: 0.35em 0 0; color: var(--md-on-surface-variant); }
.character-warnings {
  margin: 0.9em 0;
  padding: 0.6em 0.8em;
  border-radius: var(--r-card);
  background: var(--md-error-container);
  color: var(--md-on-error-container);
}
.character-warnings p { margin: 0; }
.character-warnings p + p { margin-top: 0.35em; }
.character-block { margin: 0.8em 0; border: 1px solid var(--md-outline-variant); border-radius: var(--r-card); }
.character-block summary { padding: 0.55em 0.7em; font-weight: 600; cursor: pointer; }
.character-block pre {
  max-height: 16em;
  margin: 0;
  padding: 0 0.7em 0.7em;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font-family: var(--app-font-mono, monospace);
  font-size: 0.9em;
}
.character-block pre + pre {
  margin-top: 0.5em;
  padding-top: 0.55em;
  border-top: 1px solid var(--md-outline-variant);
}
</style>
