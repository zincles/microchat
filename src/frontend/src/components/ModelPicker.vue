<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, useId, useTemplateRef, watch } from "vue";
import { ClickOutside as vClickOutside } from "vuetify/directives";
import { VBtn, VBtnToggle, VCard, VDefaultsProvider } from "vuetify/components";
import { ICONS } from "../assets/icons.ts";
import { useChatMenu } from "../composables/useChatMenu.ts";
import { curModelLabelOf, filterModelGroups, groupModelChoices, parseModelKey } from "../utils/format.ts";
import type { ModelBrowseMode, ModelChoice, ModelGroup } from "../utils/format.ts";
import CloseButton from "./CloseButton.vue";
import ModelIcon from "./ModelIcon.vue";

const { groups, selected, currentChoice, listReady, loading, placeholder = "选择模型", menuName = "model", triggerId, defaultModel, savingDefault, refreshing } = defineProps<{
  groups: ModelGroup[];
  selected: string;
  currentChoice?: ModelChoice;
  listReady?: boolean;
  loading?: boolean;
  placeholder?: string;
  menuName?: "model" | "image-model";
  triggerId?: string;
  defaultModel?: string;
  savingDefault?: string;
  refreshing?: boolean;
}>();
const emit = defineEmits<{
  select: [value: string];
  "edit-channel": [id: string];
  "add-channel": [];
  "refresh-channels": [];
  "save-model-default": [value: string];
  open: [];
}>();
defineSlots<{
  actions?(props: { close: () => void }): unknown;
}>();

const pickerId = useId();
// 面板里的原生按钮和 VBtn 共用按下反馈，避免叠加两种波纹。
const pickerDefaults = { VBtn: { ripple: false } };
const panelId = `${pickerId}-model-picker`;
const groupPanelId = `${pickerId}-model-group-panel`;
const listId = `${pickerId}-model-options`;
function optionId(index: number): string {
  return `${pickerId}-model-option-${index}`;
}

// 搜索在两种分组方式间保留；分组页签和结果位次则分别从头开始。
const modelOpen = useChatMenu(menuName);
const modelQuery = ref("");
const modelBrowse = ref<ModelBrowseMode>("owner");
const modelGroupId = ref("");
const modelTabsEl = useTemplateRef<HTMLElement>("modelTabsEl");
const modelSearchEl = useTemplateRef<HTMLInputElement>("modelSearchEl");
const modelMenuEl = useTemplateRef<HTMLElement>("modelMenuEl");
const modelButtonEl = useTemplateRef<HTMLButtonElement>("modelButtonEl");
const modelActive = ref(-1);

const knownChoice = computed(() => {
  for (const group of groups) {
    const hit = (group.items ?? []).find((item) => item.value === selected);
    if (hit) return hit;
  }
  return null;
});
const orphanModel = computed<ModelChoice | null>(() => {
  // 模型列表还没到时不要把 provider/upstream_id 裸串闪到顶栏。
  if ((!listReady && !groups.length) || !selected || knownChoice.value || currentChoice) return null;
  const parsed = parseModelKey(selected);
  return {
    value: selected,
    label: `${parsed ? `${parsed.provider}/${parsed.model}` : selected}（不在列表）`,
    provider_name: parsed?.provider ?? "",
    upstream_id: parsed?.model ?? "",
  };
});
const curModelChoice = computed(() => knownChoice.value ?? currentChoice ?? orphanModel.value);
const curModelLabel = computed(() => curModelChoice.value?.label ?? (selected ? curModelLabelOf(groups, selected) : placeholder));
const triggerTitle = computed(() => {
  const action = menuName === "model" ? "改当前会话的模型" : placeholder;
  return !loading && curModelLabel.value ? `${curModelLabel.value}｜${action}` : action;
});

let widthAnimation: Animation | undefined;
let departingWidth = "";

// 离场标签脱离布局前量一次，入场标签挂载后再量自然宽度。
function captureTriggerWidth(): void {
  const button = modelButtonEl.value;
  departingWidth = button?.offsetWidth ? getComputedStyle(button).width : "";
  widthAnimation?.cancel();
  if (button) button.style.width = departingWidth;
}

function animateTriggerWidth(): void {
  const button = modelButtonEl.value;
  if (!button || loading) return;
  button.style.width = "";
  if (!departingWidth || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  const style = getComputedStyle(button);
  const target = style.width;
  if (departingWidth === target) return;
  // 生产构建会把 250ms 压缩成 .25s，Web Animations 始终以毫秒计时。
  const duration = style.getPropertyValue("--md-dur-250").trim();
  widthAnimation = button.animate({ width: [departingWidth, target] }, {
    duration: Number.parseFloat(duration) * (duration.endsWith("ms") ? 1 : 1000),
    easing: style.getPropertyValue("--md-ease-emphasized").trim(),
  });
}
onScopeDispose(() => { widthAnimation?.cancel(); });

const browseGroups = computed(() => groupModelChoices(groups, modelBrowse.value));
const modelTabs = computed(() => [
  { id: "", label: "全部", count: browseGroups.value.reduce((n, g) => n + g.items.length, 0), icon: undefined },
  ...browseGroups.value.map(({ id, label, items }) => ({
    id, label, count: items.length,
    icon: modelBrowse.value === "owner" ? items.find((item) => item.owner && item.icon)?.icon : undefined,
  })),
]);
const selectedModelGroup = computed(() => browseGroups.value.find((g) => g.id === modelGroupId.value));
const selectedModelTab = computed(() => selectedModelGroup.value?.id ?? "");
function openChannelEditor(value: string): void {
  const channel = parseModelKey(value)?.provider;
  if (!channel) return;
  close();
  emit("edit-channel", channel);
}

function openNewChannel(): void {
  close();
  emit("add-channel");
}
const visibleGroups = computed(() => {
  const group = selectedModelGroup.value;
  return group
    ? filterModelGroups([group], modelQuery.value)
    : filterModelGroups(browseGroups.value, modelQuery.value, orphanModel.value);
});
const modelFlatCount = computed(() => visibleGroups.value.reduce((n, g) => n + g.items.length, 0));

// 归属和渠道共用同一条可横向拖动的页签栏。
// 触屏交给浏览器的原生横向滚动；鼠标拖动才自己接管（按下期间挂 window 监听，
// 不 setPointerCapture —— 捕获会把 click 的 target 换成容器，tab 就点不动了）。
let tabDrag: { pointerId: number; startX: number; startLeft: number; moved: boolean } | null = null;
let suppressTabClick = false;
let stopTabDrag: (() => void) | undefined;
onScopeDispose(() => stopTabDrag?.());
function onTabsPointerDown(e: PointerEvent): void {
  if (tabDrag || e.pointerType === "touch" || e.button !== 0) return;
  const el = modelTabsEl.value;
  if (!el || el.scrollWidth <= el.clientWidth) return;
  tabDrag = { pointerId: e.pointerId, startX: e.clientX, startLeft: el.scrollLeft, moved: false };
  el.classList.add("dragging");
  const move = (ev: PointerEvent): void => {
    if (!tabDrag || ev.pointerId !== tabDrag.pointerId) return;
    const dx = ev.clientX - tabDrag.startX;
    if (!tabDrag.moved && Math.abs(dx) > 4) tabDrag.moved = true;
    if (!tabDrag.moved) return;
    el.scrollLeft = tabDrag.startLeft - dx;
    ev.preventDefault();
  };
  const end = (ev?: PointerEvent): void => {
    if (ev && ev.pointerId !== tabDrag?.pointerId) return;
    const moved = tabDrag?.moved ?? false;
    tabDrag = null;
    stopTabDrag = undefined;
    el.classList.remove("dragging");
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", end);
    window.removeEventListener("pointercancel", end);
    if (moved) {
      // 拖动结束后的 click 只是拖拽的尾巴，不是选页签。
      // click 在 pointerup 之后同步触发；超时兜底（松在空白处时没有 click）。
      suppressTabClick = true;
      setTimeout(() => { suppressTabClick = false; }, 0);
    }
  };
  stopTabDrag = end;
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", end);
  window.addEventListener("pointercancel", end);
}
function onTabsWheel(e: WheelEvent): void {
  const el = modelTabsEl.value;
  if (!el || el.scrollWidth <= el.clientWidth) return;
  // 普通滚轮给 deltaY，触控板横滑给 deltaX；哪个大用哪个。
  const delta = Math.abs(e.deltaX) > Math.abs(e.deltaY) ? e.deltaX : e.deltaY;
  if (!delta) return;
  el.scrollLeft += delta;
  e.preventDefault();
}
function setModelBrowse(mode: unknown): void {
  if ((mode !== "owner" && mode !== "channel") || mode === modelBrowse.value) return;
  modelBrowse.value = mode;
  modelGroupId.value = "";
  if (modelTabsEl.value) modelTabsEl.value.scrollLeft = 0;
}
function selectModelTab(id: string): void {
  if (!suppressTabClick) modelGroupId.value = id;
}
function moveModelTab(delta: number): void {
  const tabs = modelTabs.value;
  const index = tabs.findIndex((tab) => tab.id === selectedModelTab.value);
  selectModelTab(tabs[(index + delta + tabs.length) % tabs.length].id);
  nextTick(() => {
    const active = modelTabsEl.value?.querySelector<HTMLButtonElement>('[aria-selected="true"]');
    active?.focus({ preventScroll: true });
    active?.scrollIntoView({ block: "nearest", inline: "nearest" });
  });
}
// 模型面板非模态。显式关闭回入口；点到别的控件则让焦点跟过去。
function close(): void {
  if (!modelOpen.value) return;
  modelOpen.value = false;
  modelButtonEl.value?.focus({ preventScroll: true });
}
const outside = {
  include: () => modelButtonEl.value ? [modelButtonEl.value] : [],
  handler: () => { if (document.activeElement === document.body) close(); else modelOpen.value = false; },
};
function onFocusOut(e: FocusEvent): void {
  const next = e.relatedTarget;
  if (next instanceof Node && !modelButtonEl.value?.contains(next) && !(e.currentTarget as HTMLElement).contains(next)) modelOpen.value = false;
}

function toggleModel(): void {
  if (modelOpen.value) { close(); return; }
  modelOpen.value = true;
  modelQuery.value = "";
  modelGroupId.value = "";
  modelActive.value = -1;
  emit("open");
  // 打开就聚焦搜索框：几百个模型，第一次动作必然是打字。
  nextTick(() => { if (modelOpen.value) modelSearchEl.value?.focus({ preventScroll: true }); });
}
function pickModel(value: string): void {
  close();
  // 点当前那一项 = 什么都不做（别为了一次误点发一个 PATCH）。
  if (value && value !== selected) emit("select", value);
}

watch(() => defaultModel, () => {
  const active = document.activeElement;
  if (!active?.closest(".model-default-cell") || !modelMenuEl.value?.contains(active)) return;
  nextTick(() => {
    if (!active.isConnected && document.activeElement === document.body) modelSearchEl.value?.focus({ preventScroll: true });
  });
});
function flatItemAt(index: number): ModelChoice | null {
  for (const g of visibleGroups.value) {
    for (const m of g.items) if (m.flat === index) return m;
  }
  return null;
}
function moveActive(delta: number): void {
  const n = modelFlatCount.value;
  if (!n) return;
  const next = modelActive.value < 0 ? (delta > 0 ? 0 : n - 1) : modelActive.value + delta;
  modelActive.value = Math.max(0, Math.min(n - 1, next));
}
function onModelKey(e: KeyboardEvent): void {
  if (e.isComposing || e.keyCode === 229) return;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    const delta = e.key === "ArrowDown" ? 1 : -1;
    if (modelOpen.value) moveActive(delta);
    else {
      toggleModel();
      // 重开时要先等原搜索/渠道的高亮重置，再定位第一项或最后一项。
      nextTick(() => { if (modelOpen.value) moveActive(delta); });
    }
  } else if (e.key === "Enter" && e.currentTarget === modelSearchEl.value) {
    e.preventDefault();
    const hit = flatItemAt(modelActive.value);
    if (hit) pickModel(hit.value);
  }
}
// 筛选或清单变化后从头看结果，不能让键盘指向上一份列表的下标。
watch(modelOpen, (open) => { if (!open) stopTabDrag?.(); });
watch(visibleGroups, () => {
  modelActive.value = -1;
  nextTick(() => { if (modelMenuEl.value) modelMenuEl.value.scrollTop = 0; });
});
watch(modelActive, () => {
  if (modelActive.value < 0) return;
  nextTick(() => modelMenuEl.value?.querySelector<HTMLElement>(`#${optionId(modelActive.value)}`)
    ?.scrollIntoView({ block: "nearest" }));
});

function onMenuEscape(event: KeyboardEvent): void {
  if (event.isComposing || event.keyCode === 229 || !modelOpen.value) return;
  event.preventDefault();
  event.stopPropagation();
  close();
}

</script>

<template>
  <!-- 浮板随模型按钮向下展开。 -->
  <span class="model-anchor" data-ripple="delegated" @keydown.esc="onMenuEscape">
    <button
      :id="triggerId"
      ref="modelButtonEl"
      class="model-btn"
      :class="{ loading }"
      type="button"
      :disabled="loading"
      :title="triggerTitle"
      :aria-label="placeholder"
      aria-haspopup="dialog"
      :aria-controls="modelOpen ? panelId : undefined"
      :aria-expanded="modelOpen ? 'true' : 'false'"
      @click="toggleModel"
      @keydown="onModelKey"
    >
      <span class="model-trigger-label" aria-hidden="true">
        <Transition name="model-name" @before-leave="captureTriggerWidth" @enter="animateTriggerWidth">
          <span :key="loading ? 'loading' : JSON.stringify([selected, curModelLabel, !!curModelChoice])" class="model-trigger-value">
            <span v-if="loading" class="model-loading"></span>
            <template v-else>
              <ModelIcon v-if="curModelChoice" :icon="curModelChoice.icon" :brand="curModelChoice.brand" size="lg" />
              <span class="model-btn-label">{{ curModelLabel }}</span>
            </template>
          </span>
        </Transition>
      </span>
      <svg class="model-caret" viewBox="0 0 10 6" aria-hidden="true"><path d="M0 0h10L5 6z" /></svg>
    </button>
    <VDefaultsProvider :defaults="pickerDefaults">
    <Transition name="model-picker">
      <VCard v-if="modelOpen" :id="panelId" v-click-outside="outside" class="agent-menu model-menu" role="dialog" :aria-label="placeholder" @focusout="onFocusOut">
        <div class="model-menu-head">
          <VBtnToggle class="ui-mode-switch model-browse" :model-value="modelBrowse" mandatory variant="text"
            role="group" aria-label="模型分组方式" @update:model-value="setModelBrowse">
            <VBtn value="owner" :aria-pressed="modelBrowse === 'owner'">按归属</VBtn>
            <VBtn value="channel" :aria-pressed="modelBrowse === 'channel'">按渠道</VBtn>
          </VBtnToggle>
          <VBtn class="model-action" icon variant="text" type="button" title="新增渠道" aria-label="新增渠道" @click="openNewChannel">
            <span class="model-action-icon" aria-hidden="true" v-html="ICONS.plus" />
          </VBtn>
          <VBtn class="model-action" icon variant="text" type="button" :loading="refreshing"
            title="刷新所有渠道的模型列表" aria-label="刷新所有渠道的模型列表" @click="emit('refresh-channels')">
            <span class="model-action-icon" aria-hidden="true" v-html="ICONS.refresh" />
          </VBtn>
          <CloseButton label="关闭模型选择器" @click="close" />
        </div>
        <input
          ref="modelSearchEl"
          v-model="modelQuery"
          class="model-search"
          type="search"
          placeholder="搜索模型、归属、渠道或渠道组…"
          aria-label="搜索模型"
          role="combobox"
          aria-expanded="true"
          aria-haspopup="grid"
          :aria-controls="listId"
          aria-autocomplete="list"
          :aria-activedescendant="modelActive >= 0 ? optionId(modelActive) : undefined"
          @keydown="onModelKey"
        />
        <div
          ref="modelTabsEl"
          class="model-group-tabs"
          role="tablist"
          :aria-label="modelBrowse === 'owner' ? '按归属筛选模型' : '按渠道筛选模型'"
          @pointerdown="onTabsPointerDown"
          @wheel="onTabsWheel"
          @dragstart.prevent
        >
          <button
            v-for="tab in modelTabs"
            :key="tab.id"
            type="button"
            role="tab"
            class="model-group-tab"
            :class="{ active: selectedModelTab === tab.id }"
            :aria-selected="selectedModelTab === tab.id"
            :aria-controls="groupPanelId"
            :title="`${tab.label}（${tab.count} 个模型）`"
            :tabindex="selectedModelTab === tab.id ? 0 : -1"
            @keydown.right.prevent="moveModelTab(1)"
            @keydown.left.prevent="moveModelTab(-1)"
            @click="selectModelTab(tab.id)"
          >
            <ModelIcon v-if="tab.icon" :icon="tab.icon" size="sm" />
            {{ tab.label }}
          </button>
        </div>
        <div :id="groupPanelId" class="model-results" role="tabpanel" :aria-label="selectedModelGroup?.label ?? '全部模型'">
          <div :id="listId" ref="modelMenuEl" class="model-list" role="grid" aria-label="可用模型">
            <template v-for="g in visibleGroups" :key="g.id">
              <div v-if="!selectedModelTab || modelBrowse === 'channel'" class="model-group-head" role="row">
                <div class="model-group-name" role="gridcell">
                  <VBtn v-if="g.id.startsWith('channel:')" class="model-channel-heading" variant="text" size="small" type="button"
                    :title="`编辑渠道：${g.label}`" :aria-label="`编辑渠道：${g.label}`" @click="openChannelEditor(g.items[0].value)">{{ g.label }}</VBtn>
                  <span v-else>{{ g.label }}</span>
                </div>
              </div>
              <div v-for="m in g.items" :key="m.value" :id="optionId(m.flat)" role="row" class="model-item"
                :aria-selected="m.value === selected" :class="{ sel: m.value === selected, active: m.flat === modelActive }"
                @click="pickModel(m.value)">
                <div class="model-item-main" role="gridcell">
                  <ModelIcon :icon="m.icon" :brand="m.brand" />
                  <div class="model-item-copy">
                    <button class="model-select" data-ripple="parent" type="button" tabindex="-1" :title="`${m.channelLabel} / ${m.upstream_id || m.label}`">{{ m.label }}</button>
                    <span v-if="modelBrowse === 'owner' || m.group || (m.upstream_id && m.upstream_id !== m.label)" class="model-item-id">
                      <template v-if="(modelBrowse === 'owner' || m.group) && m.channelLabel">
                        <button class="model-channel-inline" type="button" :aria-label="`编辑渠道：${m.channelLabel}`"
                          @click.stop="openChannelEditor(m.value)">{{ m.channelLabel }}</button>
                        <span v-if="m.upstream_id && m.upstream_id !== m.label"> · </span>
                      </template>
                      <template v-if="m.upstream_id !== m.label">{{ m.upstream_id }}</template>
                    </span>
                  </div>
                  <span v-if="defaultModel === undefined && m.value === selected" class="model-check">✓ 当前</span>
                </div>
                <div v-if="defaultModel !== undefined && m.value === selected" class="model-default-cell" role="gridcell">
                  <span v-if="defaultModel === m.value" class="model-default-label">默认模型</span>
                  <VBtn v-else class="model-set-default" variant="text" size="small" type="button"
                    :loading="savingDefault === m.value" :aria-disabled="!!savingDefault"
                    @click.stop="emit('save-model-default', m.value)">设为默认</VBtn>
                </div>
              </div>
            </template>
            <div v-if="!visibleGroups.length" role="row">
              <div class="model-empty" role="gridcell">
                <strong>没有匹配的模型</strong>
                <span>试试其他名称、上游 ID，或选择其他分组。</span>
              </div>
            </div>
          </div>
        </div>
        <div v-if="$slots.actions" class="model-menu-foot">
          <slot name="actions" :close="close" />
        </div>
      </VCard>
    </Transition>
    </VDefaultsProvider>
  </span>
</template>
