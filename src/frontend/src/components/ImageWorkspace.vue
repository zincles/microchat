<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, shallowRef, useTemplateRef, watch } from "vue";
import {
  VAlert, VBtn, VDialog, VList, VListItem, VMenu, VProgressLinear, VSelect, VSheet, VTab, VTabs, VTextField, VTextarea,
} from "vuetify/components";
import type { CreateImageRequest, ImageFamily, ImageJob, ImageQuality, ImageResolution, ImageSize, ProviderView } from "../api/types.ts";
import { ICONS } from "../assets/icons.ts";
import type { useImageJobs } from "../composables/useImageJobs.ts";
import ComposerAction from "./ComposerAction.vue";
import ModelPicker from "./ModelPicker.vue";
import ToolbarMenu from "./ToolbarMenu.vue";
import type { ConfirmOptions } from "../types/app.ts";
import { modelKey, modelLabel, parseModelKey, providerDisplayName, type ModelGroup } from "../utils/format.ts";
import { apiBase, sharedApi } from "../utils/prefs.ts";

const props = defineProps<{
  active: boolean;
  newDraft?: number;
  jobs: ReturnType<typeof useImageJobs>;
  workJob?: ImageJob;
  workGroup?: string | null;
  workSubmitting: boolean;
  submissionError?: string;
  providerRevision: number;
  refreshingChannels: boolean;
  ask: (text: string, options?: ConfirmOptions) => Promise<boolean>;
}>();
const emit = defineEmits<{
  submit: [request: CreateImageRequest];
  "open-work": [group: string];
  "edit-channel": [id: string];
  "add-channel": [];
  "refresh-channels": [];
}>();
const tab = defineModel<"work" | "gallery">("tab", { required: true });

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
const resultDialog = shallowRef(false);
const modelDialog = shallowRef(false);
const manualModel = reactive({ provider: "", model: "", family: "gpt-image" as ImageFamily });
const selectedId = shallowRef<string>();
const selectedVariantId = shallowRef<string>();
const variantPage = shallowRef<{ group: string; entries: ImageJob[]; next?: string }>();
const variantsLoading = shallowRef(false);
const variantsError = shallowRef(false);
let variantRequest = 0;
const previewError = shallowRef(false);
let providerRefresh = 0;

function channelFamily(vendor?: string): ImageFamily | undefined {
  if (vendor === "openai") return "gpt-image";
  if (vendor === "xai") return "grok-image";
}

function imageFamilyOf(id: string): ImageFamily | undefined {
  if (/[-.](?:chat|video)(?=[-.]|$)/i.test(id.split("/").at(-1) ?? "")) return;
  if (imageModelPatterns["gpt-image"].test(id)) return "gpt-image";
  if (imageModelPatterns["grok-image"].test(id)) return "grok-image";
}

const providerOptions = computed(() => providers.value.map((provider) => ({
  title: providerDisplayName(provider),
  value: provider.id,
})));
const selectedProvider = computed(() => providers.value.find((provider) => provider.id === draft.provider));
const nativeFamily = computed(() => channelFamily(selectedProvider.value?.vendor));
const compatibleProvider = computed(() => selectedProvider.value && (!nativeFamily.value || nativeFamily.value === draft.family));
const manualProvider = computed(() => providers.value.find((provider) => provider.id === manualModel.provider));
const selectedModel = computed(() => draft.provider && draft.model ? modelKey(draft.provider, draft.model) : "");
const modelGroups = computed<ModelGroup[]>(() => providers.value.map((provider) => {
  const family = channelFamily(provider.vendor);
  const ids = new Map<string, ImageFamily>();
  for (const option of familyOptions) {
    if (!family || family === option.value) {
      for (const id of officialModels[option.value]) ids.set(id, option.value);
    }
  }
  const discovered = new Map((provider.models ?? []).map((model) => [model.upstream_id, model]));
  for (const id of discovered.keys()) {
    const detected = imageFamilyOf(id);
    if (detected && (!family || family === detected)) ids.set(id, detected);
  }
  // 手动输入的网关别名也作为当前选项显示，保留它实际使用的请求格式。
  if (provider.id === draft.provider && draft.model && compatibleProvider.value) ids.set(draft.model, draft.family);
  return {
    provider: provider.id,
    items: Array.from(ids, ([id, imageFamily]) => {
      const model = discovered.get(id);
      const brand = model?.brand || (imageFamily === "gpt-image" ? "OpenAI" : "xAI");
      return {
        value: modelKey(provider.id, id),
        label: modelLabel(model) || id,
        upstream_id: id,
        provider_name: provider.name || provider.id,
        alias: provider.alias,
        brand,
        owner: brand,
        icon: model?.icon || (imageFamily === "gpt-image" ? "gpt" : "grok"),
      };
    }),
  };
}));
const qualityOptions = computed(() => draft.family === "grok-image" ? grokQualities : qualities);
const sizeLabel = computed(() => sizes.find((option) => option.value === draft.size)?.title.split(" · ")[0]);
const aspectRatioLabel = computed(() => draft.aspect_ratio === "auto" ? "自动" : draft.aspect_ratio);
const qualityLabel = computed(() => qualities.find((option) => option.value === draft.quality)?.title);
const {
  history, running, nextBefore, reading, busy, submitting, canceling, cancelRequested,
  historyError, actionError, refresh, loadMore, cancel, remove,
} = props.jobs;
const workRunning = computed(() => props.workJob?.status === "running" ? props.workJob : undefined);
const latestKnown = computed(() => history.value.find((job) => job.group_id === props.workGroup));
const variants = computed(() => {
  const page = variantPage.value;
  const entries = page && page.group === props.workGroup ? page.entries : [];
  const latest = latestKnown.value;
  return latest && !entries.some((job) => job.id === latest.id) ? [latest, ...entries] : entries;
});
const selected = computed(() => tab.value === "gallery"
  ? history.value.find((job) => job.id === selectedId.value)
  : variants.value.find((job) => job.id === selectedVariantId.value) ?? variants.value[0]);
const previewUrl = computed(() => selected.value ? sharedApi().imageFileUrl(selected.value.id) : undefined);
const downloadUrl = computed(() => selected.value ? sharedApi().imageFileUrl(selected.value.id, true) : undefined);
const gallery = computed(() => history.value.map((job) => ({ job, url: sharedApi().imageFileUrl(job.id) })));
const resultModel = computed(() => {
  const job = selected.value;
  const channel = providers.value.find((provider) => provider.id === job?.provider);
  return modelLabel(channel?.models?.find((row) => row.upstream_id === job?.model)) || job?.model;
});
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
const workSource = computed(() => {
  if (!props.workGroup) return;
  const job = tab.value === "work" ? selected.value ?? props.workJob : undefined;
  if (job?.group_id === props.workGroup) return job.id;
});
const visibleActionError = computed(() => {
  const error = actionError.value;
  if (error && (tab.value === "work" ? error.group === props.workGroup : error.action === "delete")) return error.message;
});
const canSubmit = computed(() => !busy.value && !running.value && !loadingProviders.value && !providerError.value
  && (!props.workGroup || !!workSource.value) && !!compatibleProvider.value && !!draft.model.trim() && !!draft.prompt.trim());
const canRegenerate = computed(() => !busy.value && !running.value && !loadingProviders.value && !providerError.value
  && !!selected.value && providers.value.some((provider) => provider.id === selected.value?.provider));

async function readVariants(before?: string) {
  const group = props.workGroup;
  if (!group || !props.active || tab.value !== "work") return;
  const request = ++variantRequest;
  const address = apiBase();
  variantsLoading.value = true;
  variantsError.value = false;
  try {
    const page = await sharedApi().imageVariants(group, before);
    if (request !== variantRequest || group !== props.workGroup || address !== apiBase()) return;
    const entries = page.entries.filter((job) => job.status === "done");
    const previous = variantPage.value;
    variantPage.value = {
      group,
      entries: before && previous?.group === group ? [...previous.entries, ...entries] : entries,
      next: page.next_before,
    };
  } catch {
    if (request === variantRequest) variantsError.value = true;
  } finally {
    if (request === variantRequest) variantsLoading.value = false;
  }
}

function selectModel(provider: string, model: string, family: ImageFamily) {
  if (draft.family !== family) Object.assign(draft, defaultOptions);
  Object.assign(draft, { provider, model, family });
}

function pickModel(key: string) {
  const choice = parseModelKey(key);
  if (!choice) return;
  const channel = providers.value.find((provider) => provider.id === choice.provider);
  const family = channelFamily(channel?.vendor) ?? imageFamilyOf(choice.model);
  if (channel && family) selectModel(choice.provider, choice.model, family);
}

function openManualModel(close: () => void) {
  const provider = selectedProvider.value ?? providers.value[0];
  if (!provider) return;
  Object.assign(manualModel, { provider: provider.id, model: draft.model, family: draft.family });
  close();
  modelDialog.value = true;
}

function saveManualModel() {
  const model = manualModel.model.trim();
  const provider = manualProvider.value;
  if (!model || !provider) return;
  selectModel(provider.id, model, channelFamily(provider.vendor) ?? manualModel.family);
  modelDialog.value = false;
}

function focusModelTrigger() {
  if (props.active) document.getElementById("image-model-btn")?.focus({ preventScroll: true });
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
      !provider.disabled && (provider.vendor === "openai" || provider.vendor === "xai" || provider.vendor === "custom") && provider.protocol !== "systemone",
    );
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
  void focusPrompt();
}

function reuse(job: ImageJob) {
  if (tab.value === "gallery") emit("open-work", job.group_id);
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

function generate() {
  if (!canSubmit.value) return;
  const sourceImageId = workSource.value;
  selectedVariantId.value = undefined;
  const { provider, model, prompt, family, quality, size, aspect_ratio, resolution } = draft;
  emit("submit", {
    provider, model: model.trim(), prompt, family, quality, source_image_id: sourceImageId,
    ...(family === "gpt-image" ? { size } : { aspect_ratio, resolution }),
  });
}

function regenerate(job: ImageJob) {
  if (!canRegenerate.value) return;
  selectedVariantId.value = undefined;
  const { provider, model, prompt, family, quality, size, aspect_ratio, resolution } = job;
  emit("submit", { provider, model, prompt, family, quality, size, aspect_ratio, resolution, source_image_id: job.id });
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

async function deleteSelected(job: ImageJob, fromTray = false) {
  const index = fromTray ? variants.value.findIndex((variant) => variant.id === job.id) : -1;
  const deleted = await remove(job, () => props.ask("删除这张图片及其生成记录？此操作无法撤销。", {
    destructive: true,
    action: "删除图片",
  }));
  if (!deleted) return;
  const page = variantPage.value;
  if (page?.group === job.group_id) {
    variantPage.value = { ...page, entries: page.entries.filter((variant) => variant.id !== job.id) };
  }
  if (selectedVariantId.value === job.id) selectedVariantId.value = undefined;
  if (tab.value === "work") void readVariants();
  if (tab.value === "gallery" && selectedId.value === job.id && !history.value.some((entry) => entry.id === job.id)) {
    selectedId.value = undefined;
    galleryPanel.value?.focus();
  }
  if (fromTray && props.active && tab.value === "work" && props.workGroup === job.group_id) {
    const remaining = variants.value;
    const next = remaining[Math.min(index, remaining.length - 1)];
    await nextTick();
    (next ? document.getElementById(`image-variant-${next.id}`) : scrollPanel.value)?.focus({ preventScroll: true });
  }
}

watch(() => props.newDraft, resetDraft);
watch([() => props.active, () => props.providerRevision], () => { void refreshProviders(); });
watch(() => props.active, (active) => {
  if (active) return;
  modelDialog.value = false;
  resultDialog.value = false;
});
watch(previewUrl, () => { previewError.value = false; });
watch(tab, (value) => {
  if (scrollPanel.value) scrollPanel.value.scrollTop = 0;
  if (value === "gallery") refresh();
});
watch([() => props.workGroup, () => props.active, tab, () => latestKnown.value?.id], ([group], previous) => {
  if (group !== previous?.[0]) {
    resultDialog.value = false;
    selectedVariantId.value = undefined;
    variantPage.value = undefined;
    variantRequest++;
    variantsLoading.value = false;
    variantsError.value = false;
    if (tab.value === "work" && scrollPanel.value) scrollPanel.value.scrollTop = 0;
  }
  if (!props.active || tab.value !== "work") {
    variantRequest++;
    variantsLoading.value = false;
    return;
  }
  void readVariants();
}, { immediate: true });
onMounted(() => {
  document.addEventListener("visibilitychange", refreshProviders);
  void refreshProviders();
  if (props.newDraft) resetDraft();
});
onUnmounted(() => {
  variantRequest++;
  providerRefresh++;
  document.removeEventListener("visibilitychange", refreshProviders);
});
</script>

<template>
  <section id="image-workspace" class="image-workspace" aria-label="图片生成">
    <header class="workspace-controls image-header">
      <slot name="sidebar-toggle" />
      <ModelPicker :groups="modelGroups" :selected="selectedModel" :loading="loadingProviders && !providers.length"
        :refreshing="refreshingChannels" placeholder="选择绘图模型" menu-name="image-model" trigger-id="image-model-btn"
        @select="pickModel" @edit-channel="emit('edit-channel', $event)"
        @add-channel="emit('add-channel')" @refresh-channels="emit('refresh-channels')">
        <template v-if="providerOptions.length" #actions="{ close }">
          <VBtn type="button" variant="tonal" size="small" @click="openManualModel(close)">输入模型 ID</VBtn>
        </template>
      </ModelPicker>
      <VDialog v-model="modelDialog" width="400" max-width="calc(100vw - 24px)" aria-labelledby="image-model-title" @after-leave="focusModelTrigger">
        <VSheet tag="form" class="image-panel image-model-dialog" @submit.prevent="saveManualModel">
          <h2 id="image-model-title" class="image-section-title">输入绘图模型 ID</h2>
          <VSelect v-model="manualModel.provider" :items="providerOptions" label="渠道" variant="outlined" hide-details />
          <VSelect v-if="manualProvider?.vendor === 'custom'" v-model="manualModel.family" :items="familyOptions"
            label="图像模型系列" variant="outlined" hide-details />
          <VTextField v-model="manualModel.model" label="图像模型 ID" maxlength="256" variant="outlined" hide-details />
          <VBtn type="submit" variant="text" color="primary" class="image-model-done"
            :disabled="!manualProvider || !manualModel.model.trim()">使用模型</VBtn>
        </VSheet>
      </VDialog>

      <VTabs v-model="tab" class="workspace-tabs" height="var(--chat-nav-size)" color="primary" aria-label="图片工作区">
        <VTab id="image-work-tab" value="work" aria-controls="image-work-panel">工作</VTab>
        <VTab id="image-gallery-tab" value="gallery" aria-controls="image-gallery-panel">图库</VTab>
      </VTabs>
    </header>

    <div ref="scroll-panel" class="image-scroll" :class="{ 'image-scroll--gallery': tab === 'gallery' }" tabindex="-1">
      <div
        :id="tab === 'work' ? 'image-work-panel' : 'image-gallery-panel'"
        :aria-labelledby="tab === 'work' ? 'image-work-tab' : 'image-gallery-tab'"
        class="image-content"
        :class="{ 'image-gallery-detail': tab === 'gallery' && selected, 'image-work-content': tab === 'work' }"
        role="tabpanel"
      >
        <div class="image-top">
          <div v-if="historyError || visibleActionError || (tab === 'work' && submissionError)" class="image-errors">
            <VAlert v-if="historyError" type="error" variant="tonal" density="compact">
              {{ historyError }}
              <VBtn type="button" variant="text" @click="refresh">重试</VBtn>
            </VAlert>
            <VAlert v-if="visibleActionError" type="error" variant="tonal" density="compact">{{ visibleActionError }}</VAlert>
            <VAlert v-if="tab === 'work' && submissionError" type="error" variant="tonal" density="compact">{{ submissionError }}</VAlert>
          </div>

          <template v-if="tab === 'work'">
            <VAlert v-if="providerError" type="error" variant="tonal" density="compact">
              {{ providerError }}
              <VBtn type="button" variant="text" @click="refreshProviders">重试</VBtn>
            </VAlert>
            <p v-else-if="!loadingProviders && !providerOptions.length" class="image-muted">请在设置中配置支持图像生成的 OpenAI、xAI 或自定义渠道。</p>
            <p v-else-if="!loadingProviders && draft.provider && !compatibleProvider" class="image-muted">原渠道 {{ draft.provider }} 不可用，请选择其他渠道。</p>
            <section v-if="workRunning || workSubmitting" class="image-panel image-generation">
              <div class="image-status" role="status" :title="workRunning?.prompt">
                {{ workRunning ? (cancelRequested ? '正在取消…' : `正在生成 · ${workRunning.model}`) : '正在提交…' }}
                <VProgressLinear indeterminate color="primary" aria-label="生成进度" />
              </div>
              <VBtn v-if="workRunning?.task_id" type="button" size="small" class="image-panel-action" variant="tonal" :loading="canceling" :disabled="busy || !!cancelRequested" @click="cancel">取消生成</VBtn>
            </section>
            <section v-else-if="workJob && workJob.status !== 'done'" class="image-panel image-generation">
              <VAlert v-if="workJob.status === 'failed'" type="error" variant="tonal" density="compact">{{ workJob.error || '生成失败' }}</VAlert>
              <p v-else class="image-muted" role="status">生成已取消</p>
              <VBtn type="button" size="small" variant="text" class="image-panel-action" @click="reuse(workJob)">复用本次设置</VBtn>
            </section>
            <div v-else-if="!selected && !reading && !variantsLoading && !historyError" class="image-work-empty">
              <h2 class="image-section-title">{{ workGroup ? '还没有生成结果' : '开始绘制' }}</h2>
              <p class="image-muted">在下方输入提示词，再选择尺寸与质量。</p>
            </div>
          </template>
        </div>

        <section v-if="selected" ref="preview-panel" class="image-preview" tabindex="-1" aria-label="生成结果">
          <div class="image-preview-tools">
            <VBtn v-if="tab === 'gallery'" type="button" icon variant="text" title="返回图库列表" aria-label="返回图库列表" @click="closePreview">
              <span aria-hidden="true" v-html="ICONS.arrowLeft" />
            </VBtn>
            <div class="image-preview-actions">
              <VBtn v-if="tab === 'work'" id="image-result-details" type="button" icon variant="text" title="提示词与生成设置" aria-label="提示词与生成设置">
                <span aria-hidden="true" v-html="ICONS.info" />
              </VBtn>
              <VBtn v-if="tab === 'work'" type="button" icon variant="text" title="重新生成" aria-label="重新生成" :disabled="!canRegenerate" @click="regenerate(selected)">
                <span aria-hidden="true" v-html="ICONS.refresh" />
              </VBtn>
              <VBtn :href="downloadUrl" icon variant="text" title="下载图片" aria-label="下载图片">
                <span aria-hidden="true" v-html="ICONS.download" />
              </VBtn>
              <VMenu location="bottom end">
                <template #activator="{ props: activator }">
                  <VBtn v-bind="activator" type="button" icon variant="text" title="图片选项" aria-label="图片选项">
                    <span aria-hidden="true" v-html="ICONS.more" />
                  </VBtn>
                </template>
                <VList density="compact" aria-label="图片选项">
                  <VListItem title="复用设置" @click="reuse(selected)" />
                  <VListItem title="删除图片" class="text-error" :disabled="busy" @click="deleteSelected(selected)" />
                </VList>
              </VMenu>
            </div>
          </div>
          <div class="image-frame">
            <p v-if="previewError" class="image-preview-error" role="status">无法加载图片预览</p>
            <img v-else :key="previewUrl" class="image-result" :src="previewUrl" :alt="`生成图片：${selected.prompt}`" @error="previewError = true" />
          </div>
          <p class="image-prompt" :title="selected.prompt">{{ selected.prompt }}</p>
          <p class="image-muted" :title="`${resultModel} · ${resultProvider} · ${resultOptions}`">
            {{ resultModel }} · {{ resultProvider }} · {{ resultOptions }}
            <template v-if="selected.duration_ms !== undefined"> · {{ (selected.duration_ms / 1000).toFixed(1) }} 秒</template>
          </p>
          <VDialog v-if="tab === 'work'" v-model="resultDialog" activator="#image-result-details" width="600" aria-labelledby="image-result-title">
            <VSheet class="image-panel image-result-dialog">
              <header>
                <h2 id="image-result-title" class="image-section-title">提示词与生成设置</h2>
                <VBtn type="button" variant="text" @click="resultDialog = false">关闭</VBtn>
              </header>
              <p class="image-muted">{{ resultModel }} · {{ resultProvider }} · {{ resultOptions }}</p>
              <p class="image-prompt">{{ selected.prompt }}</p>
              <VBtn class="image-panel-action" type="button" variant="tonal" @click="resultDialog = false; reuse(selected)">复用设置到输入框</VBtn>
            </VSheet>
          </VDialog>
        </section>

        <aside v-if="tab === 'work' && (variants.length || variantsError)" class="image-variants" aria-labelledby="image-variants-title">
          <h2 id="image-variants-title" class="image-section-title">备选图 <span class="image-muted">{{ variants.length }} 张已加载</span></h2>
          <div class="image-variant-list">
            <div v-for="job in variants" :key="job.id" class="image-variant-item">
              <button :id="`image-variant-${job.id}`" type="button" class="image-variant"
                :title="`${job.model} · ${dateFormat.format(job.created_at)}`" :aria-label="`${job.prompt} · ${job.model} · ${dateFormat.format(job.created_at)}`"
                :aria-pressed="selected?.id === job.id" @click="selectedVariantId = job.id">
                <img :src="sharedApi().imageFileUrl(job.id)" alt="" loading="lazy" decoding="async" />
              </button>
              <VMenu location="bottom end" scroll-strategy="close">
                <template #activator="{ props: activator }">
                  <VBtn v-bind="activator" type="button" icon class="image-variant-options" variant="flat" color="surface-container-high"
                    title="备选图选项" :aria-label="`备选图选项：${job.prompt}`">
                    <span aria-hidden="true" v-html="ICONS.more" />
                  </VBtn>
                </template>
                <VList role="menu" density="compact" aria-label="备选图选项">
                  <VListItem role="menuitem" title="删除图片" class="text-error" :disabled="busy" @click="deleteSelected(job, true)" />
                </VList>
              </VMenu>
            </div>
            <VBtn v-if="variantsError" type="button" variant="text" @click="readVariants()">重试</VBtn>
            <VBtn v-else-if="variantPage?.next" type="button" variant="text" :loading="variantsLoading" @click="readVariants(variantPage.next)">更多备选</VBtn>
          </div>
        </aside>

        <section v-if="tab === 'gallery'" ref="gallery-panel" class="image-history" aria-label="生成记录" tabindex="-1">
          <header class="image-gallery-heading">
            <h2 class="image-section-title">生成记录</h2>
            <p v-if="gallery.length" class="image-muted">已加载 {{ gallery.length }} 张 · 选择图片查看提示词</p>
          </header>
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
        <VProgressLinear v-if="reading && !history.length && !running && !submitting" indeterminate class="image-feedback image-reading" color="primary" aria-label="加载生成记录" />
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
        <div class="composer-options">
          <ToolbarMenu v-if="draft.family === 'gpt-image'" name="image-size" :title="`尺寸：${sizeLabel}`" :label="`尺寸 · ${sizeLabel}`" :width="208">
            <VListItem v-for="size in sizes" :key="size.value" :title="size.title" role="option"
              :active="draft.size === size.value" :aria-selected="draft.size === size.value" @click="draft.size = size.value" />
          </ToolbarMenu>
          <template v-else>
            <ToolbarMenu name="image-ratio" :title="`宽高比：${aspectRatioLabel}`" :label="`宽高比 · ${aspectRatioLabel}`">
              <VListItem v-for="ratio in aspectRatios" :key="ratio.value" :title="ratio.title" role="option"
                :active="draft.aspect_ratio === ratio.value" :aria-selected="draft.aspect_ratio === ratio.value" @click="draft.aspect_ratio = ratio.value" />
            </ToolbarMenu>
            <ToolbarMenu name="image-resolution" :title="`分辨率：${draft.resolution.toUpperCase()}`" :label="`分辨率 · ${draft.resolution.toUpperCase()}`">
              <VListItem v-for="resolution in resolutions" :key="resolution.value" :title="resolution.title" role="option"
                :active="draft.resolution === resolution.value" :aria-selected="draft.resolution === resolution.value" @click="draft.resolution = resolution.value" />
            </ToolbarMenu>
          </template>
          <ToolbarMenu name="image-quality" :title="`质量：${qualityLabel}`" :label="`质量 · ${qualityLabel}`">
            <VListItem v-for="quality in qualityOptions" :key="quality.value" :title="quality.title" role="option"
              :active="draft.quality === quality.value" :aria-selected="draft.quality === quality.value" @click="draft.quality = quality.value" />
          </ToolbarMenu>
        </div>
        <div class="composer-top-actions">
          <ComposerAction type="submit" label="生成图片" :color="canSubmit ? 'primary' : undefined"
            aria-keyshortcuts="Control+Enter Meta+Enter" :loading="workSubmitting" :disabled="!canSubmit" />
        </div>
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
  --chat-controls-h: calc(var(--chat-nav-size) + var(--chat-space) / 2);
  position: relative;
  z-index: 6;
  transform: translateY(0);
}
.image-model-dialog, .image-result-dialog { max-height: calc(100dvh - 24px); overflow: auto; padding: 20px; }
.image-result-dialog > header { display: flex; justify-content: space-between; align-items: center; gap: var(--chat-space); }
.image-result-dialog .image-prompt { padding-block: var(--chat-space); border-block: 1px solid var(--md-outline-variant); line-height: 1.65; }
.image-model-dialog :deep(.v-input) { min-width: 0; }
.image-model-done { justify-self: end; min-height: var(--md-touch-target); }
.image-scroll { min-height: 0; overflow: clip; }
.image-scroll--gallery { overflow: auto; overscroll-behavior: contain; }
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
.image-top, .image-feedback { grid-column: 1 / -1; min-width: 0; overflow-wrap: anywhere; }
.image-top, .image-errors { display: grid; gap: 8px; }
.image-top:empty { display: none; }
.image-section-title, .image-muted, .image-prompt, .image-preview-error { margin: 0; }
.image-section-title { font-size: var(--md-type-title-medium); font-weight: 600; }
.image-work-empty { display: grid; justify-items: center; gap: calc(var(--chat-space) / 2); padding-block: clamp(12px, 5dvh, 40px); text-align: center; }
.image-gallery-heading { display: grid; gap: calc(var(--chat-space) / 2); }
.image-preview { display: grid; min-width: 0; gap: 8px; overflow-wrap: anywhere; }
.image-preview-tools { display: flex; align-items: center; }
.image-preview-actions { display: flex; margin-inline-start: auto; }
#image-workspace .image-preview-tools .v-btn { width: var(--chat-control); height: var(--chat-control); }
.image-preview-tools :deep(svg) { display: block; width: 18px; height: 18px; }
.image-work-content {
  height: 100%;
  max-width: none;
  padding: clamp(8px, 1.5cqi, 20px);
  gap: var(--chat-space);
  grid-template-rows: auto minmax(0, 1fr) auto;
}
.image-work-content .image-preview {
  grid-row: 2;
  align-self: stretch;
  min-height: 0;
  grid-template-rows: auto minmax(0, 1fr) auto auto;
}
.image-work-content .image-reading { grid-row: 2; }
.image-work-content :is(.image-prompt, .image-preview > .image-muted) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.image-work-content .image-result { width: 100%; height: 100%; max-height: none; }
.image-work-content .image-generation { grid-template-columns: minmax(0, 1fr) auto; align-items: center; padding: var(--chat-space); gap: var(--chat-space); }
.image-variants {
  grid-row: 3;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: var(--chat-space);
  padding: var(--chat-space);
  background: var(--md-surface-container-low);
  border-radius: var(--md-shape-lg);
}
.image-variants .image-section-title {
  display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 0.25em 0.6em;
}
.image-variant-list { display: flex; gap: var(--chat-space); min-width: 0; min-height: 0; overflow: auto; overscroll-behavior: contain; padding: 3px; }
.image-variant-item { position: relative; flex: 0 0 clamp(44px, calc(var(--vvh, 100dvh) / 6), 84px); min-width: 0; }
.image-variant { display: block; width: 100%; padding: 0; border-radius: var(--md-shape-sm); overflow: hidden; }
.image-variant img { display: block; width: 100%; aspect-ratio: 1; object-fit: cover; }
.image-variant:is([aria-pressed="true"], :focus-visible) { outline: 2px solid var(--md-primary); outline-offset: 1px; }
#image-workspace .image-variant-options {
  position: absolute;
  inset-block-start: 3px;
  inset-inline-end: 3px;
  width: var(--chat-control);
  height: var(--chat-control);
}
.image-variant-options :deep(svg) { display: block; }
@media (hover: hover) and (pointer: fine) {
  #image-workspace .image-variant-item:not(:hover):not(:focus-within) .image-variant-options:not([aria-expanded="true"]) { opacity: 0; }
}
@container (min-width: 760px) {
  .image-work-content:has(.image-variants) { grid-template-columns: minmax(0, 1fr) clamp(108px, 14cqi, 164px); }
  .image-variants { grid-column: 2; grid-row: 2; align-self: stretch; }
  .image-variant-list { flex-direction: column; }
  .image-variant-item { flex: none; }
}
.image-status { display: grid; gap: 8px; }
.image-panel-action { justify-self: start; }
.image-frame { background: var(--md-surface-container); border-radius: var(--md-shape-md); overflow: hidden; }
.image-result { display: block; width: 100%; max-height: 66dvh; object-fit: contain; }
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
#image-workspace .image-composer :deep(textarea.v-field__input) { max-height: max(3em, calc(var(--vvh, 100dvh) / 4)); }
@container (min-width: 760px) {
  .image-gallery-detail { grid-template-columns: minmax(0, 5fr) minmax(0, 6fr); }
  .image-gallery-detail .image-history { grid-column: 1; grid-row: 1; }
  .image-gallery-detail .image-preview { grid-column: 2; grid-row: 1; }
  .image-gallery-detail:has(.image-top:not(:empty)) :is(.image-history, .image-preview) { grid-row: 2; }
}
</style>
