<script setup lang="ts">
import { reactive, shallowRef, useTemplateRef } from "vue";
import { VBtn } from "vuetify/components";
import RequestLoading from "./RequestLoading.vue";
import type { SessionView } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import type { useSettingsSessionList } from "../composables/useSettingsSessionList.ts";
import type { ConfirmOptions } from "../types/app.ts";
import { downloadJSON } from "../utils/download.ts";
import { sessionTitle } from "../utils/format.ts";
import { sharedApi } from "../utils/prefs.ts";

const props = defineProps<{
  sessionList: ReturnType<typeof useSettingsSessionList>;
  ask: ((text: string, options?: ConfirmOptions) => Promise<boolean>) | null;
}>();
const emit = defineEmits<{
  "goto-session": [id: string];
  "sessions-changed": [deletedId?: string];
}>();

const api = sharedApi();
const { rows, status, refresh } = props.sessionList;
const pendingExports = reactive(new Set<string>());
const pendingDeletes = reactive(new Set<string>());
const actionStatus = shallowRef("");
const jsonInput = useTemplateRef<HTMLInputElement>("jsonInput");
const jsonStatus = shallowRef("");
const importingJSON = shallowRef(false);
const errMsg = (e: unknown): string => (e instanceof Error ? e.message : String(e));

async function exportSessionRow(session: SessionView): Promise<void> {
  if (pendingExports.has(session.id)) return;
  pendingExports.add(session.id);
  try {
    const doc = await api.exportSession(session.id);
    const title = session.title || "新会话";
    downloadJSON(doc, `${title}.json`);
    const packed = doc.summaries?.length ? `，压缩块 ${doc.summaries.length} 个` : "";
    actionStatus.value = `已导出 ${doc.messages.length} 条${packed}：${title}`;
  } catch (e) { actionStatus.value = `导出失败：${errMsg(e)}`; }
  finally { pendingExports.delete(session.id); }
}

async function askDropSession(id: string, title: string): Promise<void> {
  if (props.ask && !(await props.ask(`「${sessionTitle(title)}」及其消息和摘要将永久删除，无法恢复。`, { destructive: true, action: "删除会话" }))) return;
  if (pendingDeletes.has(id)) return;
  pendingDeletes.add(id);
  try {
    await api.deleteSession(id);
    emit("sessions-changed", id);
    await refresh();
  } catch (e) { actionStatus.value = `删除失败：${errMsg(e)}`; }
  finally { pendingDeletes.delete(id); }
}

async function importJSONFile(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  if (!file || importingJSON.value) return;
  importingJSON.value = true;
  jsonStatus.value = "导入中…";
  try {
    const doc = JSON.parse(await file.text()) as Record<string, unknown>;
    const out = await api.importJson(doc);
    const bits = [`已导入 ${out.messages} 条：${out.session?.title || "新会话"}`];
    if (out.summaries) bits.push(`压缩块 ${out.summaries} 个`);
    const bound = [out.session?.provider, out.session?.model].filter(Boolean).join("/");
    if (bound) bits.push(`渠道/模型 ${bound}`);
    if (out.agent_missing) {
      bits.push(`⚠ 智能体「${doc?.agent_name || doc?.agent_id || "?"}」本机没有：已按名称绑上，人设会回落内置默认；要人设请从「智能体」导入它的文件`);
    }
    jsonStatus.value = bits.join(" · ");
    emit("sessions-changed");
    await refresh();
  } catch (e) { jsonStatus.value = `导入失败：${errMsg(e)}`; }
  finally {
    input.value = "";
    importingJSON.value = false;
  }
}
</script>

<template>
  <section id="panel-session" class="panel">
    <p class="settings-lead">
      管理已有会话：点击一行回到对话，或导出、删除；也可以从对话记录文件新建会话。
    </p>
    <RequestLoading v-if="status.waiting" label="读取会话列表…" />
    <h3 v-else-if="status.ready">已有会话（{{ rows.length }}）</h3>
    <ul v-if="rows.length" id="session-mgr-list" class="settings-list" aria-label="已有会话">
      <li v-for="s in rows" :key="s.id" class="settings-list-row">
        <VBtn class="settings-list-entry manage-entry" variant="text" type="button" @click="emit('goto-session', s.id)">
          <span class="settings-list-copy">
            <strong>{{ sessionTitle(s.title) }}</strong>
            <span class="manage-meta">
              <span>{{ s.messages }} 条消息</span>
              <span v-if="s.model" :title="`${s.provider}/${s.model}`">{{ s.model }}</span>
            </span>
          </span>
          <span class="settings-list-chevron" aria-hidden="true" v-html="ICONS.chevronRight"></span>
        </VBtn>
        <div class="manage-actions">
          <VBtn variant="text" size="small" type="button" :loading="pendingExports.has(s.id)" :disabled="pendingExports.has(s.id)" @click="exportSessionRow(s)" :aria-label="`导出 ${sessionTitle(s.title)}`">导出</VBtn>
          <VBtn variant="text" size="small" type="button" class="manage-delete" :loading="pendingDeletes.has(s.id)" :disabled="pendingDeletes.has(s.id)" @click="askDropSession(s.id, s.title)" :aria-label="`删除 ${sessionTitle(s.title)}`">删除</VBtn>
        </div>
      </li>
    </ul>
    <p v-else-if="status.ready" class="manage-empty">还没有会话</p>
    <p v-if="status.error" class="status" role="alert">{{ status.error }}</p>
    <div v-if="actionStatus" class="row"><span class="status" role="status">{{ actionStatus }}</span></div>
    <section class="settings-group">
      <h3 id="setting-import-json" tabindex="-1">导入 MicroChat 对话</h3>
      <div class="settings-group-body">
        <div class="io-head"><b>MicroChat 对话记录</b><i class="io-tag">.json</i></div>
        <p class="hint">本应用导出的对话记录：标题、每条消息的说话人和正文（消息里的状态块会保留，导回去后状态照常重算），以及这条会话当时使用的渠道、模型和智能体（本机没有那个智能体会提示，人设回落到内置默认）。</p>
        <p class="hint">导入只会<b>新建一条会话</b>，不会改动现有会话。</p>
        <div class="row">
          <VBtn color="primary" variant="flat" size="small" type="button" :loading="importingJSON" :disabled="importingJSON" @click="jsonInput?.click()">选择 .json 文件…</VBtn>
          <input ref="jsonInput" type="file" accept=".json" hidden @change="importJSONFile" />
          <span class="status" role="status">{{ jsonStatus }}</span>
        </div>
      </div>
    </section>
  </section>
</template>
