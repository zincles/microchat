<script setup lang="ts">
// 左栏功能开关：所有选择写入服务器偏好；至少保留一个功能。
import { computed, ref } from "vue";
import { VSwitch } from "vuetify/components";
import { FEATURES, FEATURE_IDS, type FeatureId } from "../utils/features.ts";
import { disabledFeatures, saveDisabledFeatures } from "../utils/prefs.ts";

const emit = defineEmits<{ "prefs-saved": [] }>();
const disabled = ref<string[]>([...disabledFeatures()]);
const revision = ref(0);
const status = ref("");
const enabledCount = computed(() => FEATURES.length - disabled.value.length);

function isEnabled(id: FeatureId): boolean {
  return !disabled.value.includes(id);
}

function setFeature(id: FeatureId, on: boolean): boolean {
  const next = new Set(disabled.value);
  if (on) next.delete(id);
  else next.add(id);
  if (next.size >= FEATURES.length) {
    status.value = "至少保留一个功能，不能全部关闭。";
    // VSwitch 会先切内部状态；拒绝时 prop 没变，重挂一次让它回到真实值。
    revision.value += 1;
    return false;
  }
  disabled.value = FEATURE_IDS.filter((feature) => next.has(feature));
  saveDisabledFeatures(disabled.value);
  const label = FEATURES.find((feature) => feature.id === id)?.label ?? id;
  status.value = on ? `已开启「${label}」。` : `已关闭「${label}」。`;
  emit("prefs-saved");
  return true;
}
</script>

<template>
  <section id="panel-features" class="panel">
    <h3 id="setting-features" tabindex="-1">功能列表</h3>
    <p class="hint">选择左侧栏显示哪些功能。关闭后对应入口不再显示；至少保留一个功能（当前 <b>{{ enabledCount }}</b> 个开启）。</p>
    <section class="settings-group">
      <div class="settings-group-body">
        <label v-for="feature in FEATURES" :key="`${feature.id}:${revision}`" class="feature-row">
          <div class="feature-copy">
            <b>{{ feature.label }}</b>
            <span>{{ feature.description }}</span>
          </div>
          <VSwitch
            :model-value="isEnabled(feature.id)"
            color="primary"
            density="compact"
            hide-details
            :aria-label="`${feature.label}功能开关`"
            @update:model-value="(value) => setFeature(feature.id, value === true)"
          />
        </label>
        <p class="status" role="status">{{ status }}</p>
      </div>
    </section>
  </section>
</template>

<style scoped>
.feature-row { display: flex; align-items: center; justify-content: space-between; gap: var(--chat-space); padding: var(--chat-space) 0; cursor: pointer; }
.feature-row + .feature-row { border-top: 1px solid var(--md-outline-variant); }
.feature-copy { display: flex; flex-direction: column; min-width: 0; gap: 0.15em; }
.feature-copy b { color: var(--md-on-surface); }
.feature-copy span { color: var(--md-on-surface-variant); font-size: var(--md-type-body-medium); }
</style>
