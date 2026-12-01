<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, shallowRef, useTemplateRef, watch } from "vue";
import {
  VAlert, VBtn, VCombobox, VDialog, VList, VListItem, VMenu, VProgressLinear, VSelect, VSheet, VTab, VTabs, VTextarea,
} from "vuetify/components";
import type { ImageFamily, ImageJob, ImageQuality, ImageResolution, ImageSize, ProviderView } from "../api/types.ts";
import { useImageJobs } from "../composables/useImageJobs.ts";
import type { ConfirmOptions } from "../types/app.ts";
import { apiBase, sharedApi } from "../utils/prefs.ts";

const props = defineProps<{
  active: boolean;
  newDraft?: number;
  ask: (text: string, options?: ConfirmOptions) => Promise<boolean>;
}>();

const familyOptions = [
  { title: "GPT Image", value: "gpt-image" },
  { title: "Grok Image", value: "grok-image" },
] as const;
const officialModels: Record<ImageFamily, string[]> = {
  "gpt-image": [
    "gpt-image-2.6-flare",
    "gpt-image-2.6-sunburst",
    "gpt-image-2.5-flare",
    "gpt-image-2.5-sunburst",
  ],
  "grok-image": ["grok-imagine-image-2.0"],
};
const imageModelPatterns: Record<ImageFamily, RegExp> = {
  "gpt-image": /(?:^|\/)gpt-image(?:[-.][a-z\d]+)*$/i,
  "grok-image": /(?:^|\/)grok-imagine-image(?:[-.][a-z\d]+)*$/i,
};
const sizes = [
  { title: "自动", value: "auto" },
  { title: "方形 · 1024 × 1024", value: "1024x1024" },
  { title: "横向 · 1536 × 1024", value: "1536x1024" },
  { title: "纵向 · 1024 × 1536", value: "1024x1536" },
] as const;
const aspectRatios = [
  { title: "自动", value: "auto" },
  ...["1:1", "4:3", "3:4", "3:2", "2:3", "16:9", "9:16", "2:1", "1:2", "19.5:9", "9:19.5", "20:9", "9:20", "21:9", "5:2"]
    .map((ratio) => ({ title: ratio, value: ratio })),
];
const resolutions = [
  { title: "1K", value: "1k" },
  { title: "2K", value: "2k" },
] as const;
const qualities = [
  { title: "自动", value: "auto" },
  { title: "低", value: "low" },
  { title: "中", value: "medium" },
  { title: "高", value: "high" },
] as const;
const grokQualities = qualities.filter((quality) => quality.value !== "high");
const defaultOptions: { size: ImageSize; aspect_ratio: string; resolution: ImageResolution; quality: ImageQuality } = {
  size: "auto",
  aspect_ratio: "auto",
  resolution: "1k",
  quality: "auto",
};
const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });
const promptField = useTemplateRef<InstanceType<typeof VTextarea>>("prompt-field");
const previewPanel = useTemplateRef<HTMLElement>("preview-panel");
const galleryPanel = useTemplateRef<HTMLElement>("gallery-panel");
const scrollPanel = useTemplateRef<HTMLElement>("scroll-panel");
const draft = reactive({ provider: "", prompt: "", model: "", family: "gpt-image" as ImageFamily, ...defaultOptions });
const providers = shallowRef<ProviderView[]>([]);
const providerError = shallowRef("");
const loadingProviders = shallowRef(false);
const tab = shallowRef<"work" | "gallery">("work");
const modelDialog = shallowRef(false);
const selectedId = shallowRef<string>();
// undefined opens the latest result. null waits for a job submitted from the new draft.
const workResultFloor = shallowRef<string | null>();
const previewError = shallowRef(false);
let providerRefresh = 0;

const providerOptions = computed(() => providers.value.map((provider) => ({
  title: provider.alias || provider.name || provider.id,
  value: provider.id,
})));
const selectedProvider = computed(() => providers.value.find((provider) => provider.id === draft.provider));
const nativeFamily = computed(() => {
  const vendor = selectedProvider.value?.vendor;
  if (vendor === "openai") return "gpt-image";
  if (vendor === "xai") return "grok-image";
});
const compatibleProvider = computed(() => selectedProvider.value && (!nativeFamily.value || nativeFamily.value === draft.family));
const familyLabel = computed(() => familyOptions.find((option) => option.value === draft.family)?.title);
const modelOptions = computed(() => {
  const pattern = imageModelPatterns[draft.family];
  const discovered = (selectedProvider.value?.models ?? [])
    .map((model) => model.upstream_id)
    .filter((id) => pattern.test(id) && !/[-.](?:chat|video)(?=[-.]|$)/i.test(id.split("/").at(-1) ?? ""));
  return [...new Set([...officialModels[draft.family], ...discovered])];
});
const qualityOptions = computed(() => draft.family === "grok-image" ? grokQualities : qualities);
const sizeLabel = computed(() => sizes.find((option) => option.value === draft.size)?.title.split(" · ")[0]);
const aspectRatioLabel = computed(() => draft.aspect_ratio === "auto" ? "自动" : draft.aspect_ratio);
const qualityLabel = computed(() => qualities.find((option) => option.value === draft.quality)?.title);
const {
  history, current, running, nextBefore, reading, busy, submitting, canceling, cancelRequested,
  historyError, actionError, refresh, loadMore, submit, cancel, remove,
} = useImageJobs(computed(() => props.active));
const workCurrent = computed(() => {
  const job = current.value;
  const floor = workResultFloor.value;
  return job && (floor === undefined || (floor && job.id >= floor)) ? job : undefined;
});
const selected = computed(() => {
  const newest = history.value[0];
  if (tab.value === "gallery") return history.value.find((job) => job.id === selectedId.value);
  const floor = workResultFloor.value;
  if (submitting.value || running.value || !newest || floor === null || (floor && newest.id < floor)) return undefined;
  if (workCurrent.value && newest.id < workCurrent.value.id) return undefined;
  return newest;
});
const previewUrl = computed(() => selected.value ? sharedApi().imageFileUrl(selected.value.id) : undefined);
const downloadUrl = computed(() => selected.value ? sharedApi().imageFileUrl(selected.value.id, true) : undefined);
const gallery = computed(() => history.value.map((job) => ({ job, url: sharedApi().imageFileUrl(job.id) })));
const resultProvider = computed(() => providerOptions.value.find((provider) => provider.value === selected.value?.provider)?.title ?? selected.value?.provider);
const resultOptions = computed(() => {
  const job = selected.value;
  if (!job) return "";
  const family = familyOptions.find((option) => option.value === job.family)?.title;
  const quality = qualities.find((option) => option.value === job.quality)?.title;
  const dimensions = job.family === "grok-image"
    ? `比例 ${!job.aspect_ratio || job.aspect_ratio === "auto" ? "自动" : job.aspect_ratio} · 分辨率 ${(job.resolution ?? defaultOptions.resolution).toUpperCase()}`
    : `尺寸 ${!job.size || job.size === "auto" ? "自动" : job.size}`;
  return `${family} · ${dimensions} · 质量 ${quality}`;
});
const canSubmit = computed(() => !busy.value && !running.value && !loadingProviders.value && !providerError.value
  && !!compatibleProvider.value && !!draft.model.trim() && !!draft.prompt.trim());

function setFamily(family: ImageFamily) {
  if (draft.family !== family) Object.assign(draft, defaultOptions, { family, model: "" });
}

function setProvider(provider: string | null) {
  draft.provider = provider ?? "";
  if (nativeFamily.value) setFamily(nativeFamily.value);
}

async function refreshProviders() {
  if (!props.active || document.visibilityState !== "visible") return;
  const request = ++providerRefresh;
  const address = apiBase();
  loadingProviders.value = true;
  providerError.value = "";
  try {
    const configured = await sharedApi().providers();
    if (request !== providerRefresh || address !== apiBase()) return;
    providers.value = configured.filter((provider) =>
      (provider.vendor === "openai" || provider.vendor === "xai" || provider.vendor === "custom") && provider.protocol !== "systemone",
    );
    if (!draft.provider) setProvider(providers.value[0]?.id ?? null);
  } catch (error) {
    if (request === providerRefresh && address === apiBase()) {
      providerError.value = error instanceof Error ? error.message : String(error);
    }
  } finally {
    if (request === providerRefresh) loadingProviders.value = false;
  }
}

async function focusPrompt() {
  await nextTick();
  if (props.active) promptField.value?.$el.querySelector("textarea")?.focus();
}

function resetDraft() {
  tab.value = "work";
  modelDialog.value = false;
  draft.prompt = "";
  selectedId.value = undefined;
  workResultFloor.value = running.value?.id ?? null;
  void focusPrompt();
}

function reuse(job: ImageJob) {
  tab.value = "work";
  Object.assign(draft, {
    provider: job.provider,
    prompt: job.prompt,
    model: job.model,
    family: job.family,
    quality: job.quality,
    size: job.size ?? defaultOptions.size,
    aspect_ratio: job.aspect_ratio ?? defaultOptions.aspect_ratio,
    resolution: job.resolution ?? defaultOptions.resolution,
  });
  void focusPrompt();
}

async function generate() {
  if (!canSubmit.value) return;
  const { provider, model, prompt, family, quality, size, aspect_ratio, resolution } = draft;
  const job = await submit({
    provider, model: model.trim(), prompt, family, quality,
    ...(family === "gpt-image" ? { size } : { aspect_ratio, resolution }),
  });
  if (job) workResultFloor.value = job.id;
}

function submitFromPrompt(event: KeyboardEvent) {
  if (event.key !== "Enter" || event.isComposing || !(event.ctrlKey || event.metaKey)) return;
  event.preventDefault();
  void generate();
}

async function selectImage(job: ImageJob) {
  selectedId.value = job.id;
  await nextTick();
  previewPanel.value?.focus({ preventScroll: true });
  previewPanel.value?.scrollIntoView({ block: "start" });
}

async function closePreview() {
  const id = selectedId.value;
  selectedId.value = undefined;
  await nextTick();
  if (id) document.getElementById(`image-entry-${id}`)?.focus();
}

async function deleteSelected(job: ImageJob) {
  await remove(job, () => props.ask("删除这张图片及其生成记录？此操作无法撤销。", {
    destructive: true,
    action: "删除图片",
  }));
  if (tab.value === "gallery" && selectedId.value === job.id && !history.value.some((entry) => entry.id === job.id)) {
    selectedId.value = undefined;
    galleryPanel.value?.focus();
  }
}

watch(() => props.newDraft, resetDraft);
watch(() => props.active, (active) => {
  if (active) void refreshProviders();
});
watch(() => props.active, (active) => { if (!active) modelDialog.value = false; });
watch(previewUrl, () => { previewError.value = false; });
watch(tab, (value) => {
  if (scrollPanel.value) scrollPanel.value.scrollTop = 0;
  if (value === "gallery") refresh();
});
onMounted(() => {
  document.addEventListener("visibilitychange", refreshProviders);
  void refreshProviders();
  if (props.newDraft) resetDraft();
});
onUnmounted(() => {
  providerRefresh++;
  document.removeEventListener("visibilitychange", refreshProviders);
});
</script>

<template>
  <section id="image-workspace" class="image-workspace" aria-label="图片生成">
    <header class="image-header">
      <slot name="sidebar-toggle" />
      <VDialog v-model="modelDialog" width="400" max-width="calc(100vw - 24px)" aria-labelledby="image-model-title">
        <template #activator="{ props: activator }">
          <VBtn v-bind="activator" variant="tonal" class="image-model-btn" :title="draft.model || '选择绘图模型'" :aria-label="draft.model ? `选择绘图模型，当前 ${draft.model}` : '选择绘图模型'">
            <span class="image-model-label">{{ draft.model || '选择模型' }}</span>
          </VBtn>
        </template>
        <div class="image-panel image-model-dialog">
          <h2 id="image-model-title" class="image-section-title">选择绘图模型</h2>
          <VSelect :model-value="draft.provider" :items="providerOptions" :loading="loadingProviders" label="渠道" variant="outlined" hide-details @update:model-value="setProvider" />
          <VSelect v-if="selectedProvider?.vendor === 'custom'" :model-value="draft.family" :items="familyOptions" label="图像模型系列" variant="outlined" hide-details @update:model-value="setFamily" />
          <p v-else-if="compatibleProvider" class="image-muted">模型系列 · {{ familyLabel }}</p>
          <VCombobox
            :model-value="draft.model"
            :items="modelOptions"
            :return-object="false"
            label="图像模型 ID"
            hint="可选用建议模型，或输入网关的完整模型 ID"
            persistent-hint
            variant="outlined"
            @update:model-value="draft.model = $event ?? ''"
          />
          <VAlert v-if="providerError" type="error" variant="tonal">
            {{ providerError }}
            <VBtn type="button" variant="text" @click="refreshProviders">重试</VBtn>
          </VAlert>
          <p v-else-if="!loadingProviders && !providerOptions.length" class="image-muted">请在设置中配置支持图像生成的 OpenAI、xAI 或自定义渠道。</p>
          <p v-else-if="!loadingProviders && draft.provider && !selectedProvider" class="image-muted">原渠道 {{ draft.provider }} 不可用，请选择其他渠道。</p>
          <p v-else-if="selectedProvider && !compatibleProvider" class="image-muted">当前渠道不支持 {{ familyLabel }}，请选择支持此系列的渠道。</p>
          <VBtn type="button" variant="text" color="primary" class="image-model-done" @click="modelDialog = false">完成模型选择</VBtn>
        </div>
      </VDialog>

      <VTabs v-model="tab" class="workspace-tabs image-tabs" density="compact" aria-label="图片工作区">
        <VTab id="image-work-tab" value="work" aria-controls="image-work-panel">工作</VTab>
        <VTab id="image-gallery-tab" value="gallery" aria-controls="image-gallery-panel">图库</VTab>
      </VTabs>
    </header>

    <div ref="scroll-panel" class="image-scroll">
      <div
        :id="tab === 'work' ? 'image-work-panel' : 'image-gallery-panel'"
        :aria-labelledby="tab === 'work' ? 'image-work-tab' : 'image-gallery-tab'"
        class="image-content"
        :class="{ 'image-gallery-detail': tab === 'gallery' && selected }"
        role="tabpanel"
      >
        <div v-if="historyError || actionError" class="image-feedback image-errors">
          <VAlert v-if="historyError" type="error" variant="tonal">
            {{ historyError }}
            <VBtn type="button" variant="text" @click="refresh">重试</VBtn>
          </VAlert>
          <VAlert v-if="actionError" type="error" variant="tonal">{{ actionError }}</VAlert>
        </div>

        <template v-if="tab === 'work'">
          <section v-if="running || submitting" class="image-panel">
            <div class="image-status" role="status">
              {{ cancelRequested ? '正在取消…' : running ? `正在生成 · ${running.model}` : '正在提交…' }}
              <VProgressLinear indeterminate color="primary" aria-label="生成进度" />
            </div>
            <p v-if="running" class="image-prompt">{{ running.prompt }}</p>
            <VBtn v-if="running?.task_id" type="button" class="image-panel-action" variant="tonal" :loading="canceling" :disabled="busy || !!cancelRequested" @click="cancel">取消生成</VBtn>
          </section>
          <section v-else-if="!selected && workCurrent" class="image-panel">
            <VAlert v-if="workCurrent.status === 'failed'" type="error" variant="tonal">{{ workCurrent.error || '生成失败' }}</VAlert>
            <p v-else class="image-muted" role="status">生成已取消</p>
            <VBtn type="button" variant="text" class="image-panel-action" @click="reuse(workCurrent)">复用本次设置</VBtn>
          </section>
          <p v-else-if="!selected && !reading && !historyError" class="image-empty">暂无生成结果</p>
        </template>

        <section v-if="selected" ref="preview-panel" class="image-panel image-preview" tabindex="-1" aria-labelledby="image-result-title">
          <h2 id="image-result-title" class="image-section-title">生成结果</h2>
          <div class="image-frame">
            <p v-if="previewError" class="image-preview-error" role="status">无法加载图片预览</p>
            <img v-else :key="previewUrl" class="image-result" :src="previewUrl" :alt="`生成图片：${selected.prompt}`" @error="previewError = true" />
          </div>
          <p class="image-prompt">{{ selected.prompt }}</p>
          <p class="image-muted">
            {{ selected.model }} · {{ resultProvider }}
            · {{ resultOptions }}
            <template v-if="selected.duration_ms !== undefined"> · {{ (selected.duration_ms / 1000).toFixed(1) }} 秒</template>
          </p>
          <div class="image-actions">
            <VBtn :href="downloadUrl" variant="tonal" color="primary">下载图片</VBtn>
            <VBtn type="button" variant="text" @click="reuse(selected)">复用设置</VBtn>
            <VBtn type="button" variant="text" color="error" :disabled="busy" @click="deleteSelected(selected)">删除图片</VBtn>
            <VBtn v-if="tab === 'gallery'" type="button" variant="text" @click="closePreview">返回图库列表</VBtn>
          </div>
        </section>

        <section v-if="tab === 'gallery'" ref="gallery-panel" class="image-history" aria-label="生成记录" tabindex="-1">
          <ul v-if="gallery.length" class="image-list">
            <li v-for="{ job, url } in gallery" :key="job.id">
              <button :id="`image-entry-${job.id}`" type="button" class="image-entry" :aria-pressed="selected?.id === job.id" @click="selectImage(job)">
                <img class="image-thumb" :src="url" alt="" loading="lazy" decoding="async" />
                <span class="image-entry-prompt">{{ job.prompt }}</span>
                <span class="image-muted image-entry-meta">{{ job.model }} · {{ dateFormat.format(job.created_at) }}</span>
              </button>
            </li>
          </ul>
          <p v-else-if="!reading && !historyError" class="image-empty">图库暂无图片</p>
          <VBtn v-if="nextBefore" type="button" class="image-panel-action" variant="tonal" :loading="reading" :disabled="busy" @click="loadMore">加载更多</VBtn>
        </section>
        <VProgressLinear v-if="reading && !history.length && !running && !submitting" indeterminate class="image-feedback" color="primary" aria-label="加载生成记录" />
      </div>
    </div>

    <VSheet v-if="tab === 'work'" tag="form" class="composer-shell image-composer" color="surface-container-low" @submit.prevent="generate">
      <VTextarea
        ref="prompt-field"
        v-model="draft.prompt"
        class="composer-input"
        variant="plain"
        density="compact"
        aria-label="提示词"
        placeholder="描述你想生成的图片…"
        :rows="1"
        :max-rows="6"
        auto-grow
        hide-details
        @keydown="submitFromPrompt"
      />
      <div class="composer-toolbar">
        <div class="composer-options image-parameters">
          <VMenu v-if="draft.family === 'gpt-image'" location="top start">
            <template #activator="{ props: activator }">
              <VBtn v-bind="activator" type="button" variant="outlined">尺寸 · {{ sizeLabel }}</VBtn>
            </template>
            <VList class="image-option-list" density="compact" aria-label="图片尺寸">
              <VListItem v-for="size in sizes" :key="size.value" :value="size.value" :title="size.title" :active="draft.size === size.value" @click="draft.size = size.value" />
            </VList>
          </VMenu>
          <template v-else>
            <VMenu location="top start" max-height="min(360px, 60dvh)">
              <template #activator="{ props: activator }">
                <VBtn v-bind="activator" type="button" variant="outlined">宽高比 · {{ aspectRatioLabel }}</VBtn>
              </template>
              <VList class="image-option-list" density="compact" aria-label="图片宽高比">
                <VListItem v-for="ratio in aspectRatios" :key="ratio.value" :value="ratio.value" :title="ratio.title" :active="draft.aspect_ratio === ratio.value" @click="draft.aspect_ratio = ratio.value" />
              </VList>
            </VMenu>
            <VMenu location="top start">
              <template #activator="{ props: activator }">
                <VBtn v-bind="activator" type="button" variant="outlined">分辨率 · {{ draft.resolution.toUpperCase() }}</VBtn>
              </template>
              <VList class="image-option-list" density="compact" aria-label="图片分辨率">
                <VListItem v-for="resolution in resolutions" :key="resolution.value" :value="resolution.value" :title="resolution.title" :active="draft.resolution === resolution.value" @click="draft.resolution = resolution.value" />
              </VList>
            </VMenu>
          </template>
          <VMenu location="top start">
            <template #activator="{ props: activator }">
              <VBtn v-bind="activator" type="button" variant="outlined">质量 · {{ qualityLabel }}</VBtn>
            </template>
            <VList class="image-option-list" density="compact" aria-label="图片质量">
              <VListItem v-for="quality in qualityOptions" :key="quality.value" :value="quality.value" :title="quality.title" :active="draft.quality === quality.value" @click="draft.quality = quality.value" />
            </VList>
          </VMenu>
        </div>
        <VBtn type="submit" class="image-send" variant="flat" color="primary" aria-keyshortcuts="Control+Enter Meta+Enter" :loading="submitting" :disabled="!canSubmit">生成图片</VBtn>
      </div>
    </VSheet>
  </section>
</template>

<style scoped src="../assets/composer-shell.css"></style>

<style scoped>
.image-workspace {
  display: grid;
  grid-template-rows: auto minmax(0, 1fr) auto;
  flex: 1 1 0;
  min-width: 0;
  min-height: 0;
  container-type: inline-size;
  color: var(--md-on-surface);
}
.image-header {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 56px;
  padding-inline: clamp(8px, 2cqi, 24px);
  background: var(--md-surface);
  border-bottom: 1px solid var(--md-outline-variant);
}
#image-workspace .image-model-btn { flex: 0 1 auto; min-width: 0; max-width: 100%; letter-spacing: normal; }
.image-model-btn :deep(.v-btn__content) { min-width: 0; }
.image-model-label { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
#image-workspace .image-tabs :deep(.v-tab) { min-width: var(--md-touch-target); padding-inline: 12px; letter-spacing: normal; }
.image-tabs :deep(.v-tab--selected) { color: var(--md-primary); }
.image-model-dialog { max-height: calc(100dvh - 24px); overflow: auto; padding: 20px; }
.image-model-dialog :deep(.v-input) { min-width: 0; }
.image-model-done { justify-self: end; min-height: var(--md-touch-target); }
.image-scroll { min-height: 0; overflow: auto; overscroll-behavior: contain; }
.image-content {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-items: start;
  gap: 16px;
  max-width: 1120px;
  margin-inline: auto;
  padding: clamp(12px, 3cqi, 32px);
}
.image-panel {
  display: grid;
  gap: 16px;
  min-width: 0;
  padding: clamp(12px, 2cqi, 24px);
  background: var(--md-surface-container-low);
  border-radius: var(--md-shape-lg);
  overflow-wrap: anywhere;
}
.image-feedback { grid-column: 1 / -1; overflow-wrap: anywhere; }
.image-errors { display: grid; gap: 8px; }
.image-section-title, .image-muted, .image-prompt, .image-preview-error { margin: 0; }
.image-section-title { font-size: var(--md-type-title-medium); font-weight: 600; }
.image-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.image-status { display: grid; gap: 8px; }
.image-panel-action { justify-self: start; }
.image-frame { background: var(--md-surface-container); border-radius: var(--md-shape-md); overflow: hidden; }
.image-result { display: block; width: 100%; max-height: 62vh; object-fit: contain; }
.image-preview-error { padding: 16px; }
.image-prompt { white-space: pre-wrap; }
.image-muted, .image-empty { color: var(--md-on-surface-variant); }
.image-muted { font-size: var(--md-type-body-small); }
.image-empty { margin: 32px 0; text-align: center; }
.image-history { display: grid; min-width: 0; gap: 16px; }
.image-list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 148px), 1fr));
  gap: 12px;
  list-style: none;
  padding: 0;
  margin: 0;
}
.image-entry {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  width: 100%;
  gap: 4px;
  padding: 8px;
  text-align: start;
  border-radius: var(--md-shape-md);
  background: var(--md-surface-container-low);
  color: inherit;
}
.image-entry:hover { background: var(--md-surface-container-high); }
.image-entry[aria-pressed="true"] { background: var(--md-secondary-container); color: var(--md-on-secondary-container); }
.image-entry[aria-pressed="true"] .image-entry-meta { color: inherit; }
.image-entry:focus-visible { outline: 2px solid var(--md-primary); outline-offset: -2px; }
.image-thumb {
  display: block;
  width: 100%;
  aspect-ratio: 4 / 3;
  object-fit: cover;
  border-radius: var(--md-shape-sm);
  background: var(--md-surface-container);
}
.image-entry-prompt, .image-entry-meta { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.image-composer.composer-shell {
  width: min(calc(100% - 2 * var(--chat-space)), var(--read-col, 840px));
  margin: 0 auto calc(var(--chat-space) / 2 + env(safe-area-inset-bottom, 0px));
}
#image-workspace .image-composer .v-btn { min-height: var(--md-touch-target); }
#image-workspace .image-parameters .v-btn {
  min-width: 0;
  max-width: 100%;
  padding-inline: var(--chat-space);
  border-color: var(--md-outline-variant);
  color: var(--md-on-surface-variant);
  letter-spacing: normal;
}
#image-workspace .image-parameters .v-btn[aria-expanded="true"] { border-color: var(--md-primary); color: var(--md-primary); }
#image-workspace .image-parameters :deep(.v-btn__content) { white-space: normal; }
.image-option-list :deep(.v-list-item) { min-height: var(--md-touch-target); }
#image-workspace .image-send { flex: none; padding-inline: calc(1.5 * var(--chat-space)); }
@container (min-width: 760px) {
  .image-gallery-detail { grid-template-columns: minmax(0, 5fr) minmax(0, 6fr); }
  .image-gallery-detail .image-history { grid-column: 1; grid-row: 1; }
  .image-gallery-detail .image-preview { grid-column: 2; grid-row: 1; }
  .image-gallery-detail:has(.image-errors) :is(.image-history, .image-preview) { grid-row: 2; }
}
@container (max-width: 400px) {
  .image-header { gap: 4px; }
  #image-workspace .image-model-btn, #image-workspace .image-tabs :deep(.v-tab) { padding-inline: 8px; }
}
</style>
