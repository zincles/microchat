<script setup lang="ts">
import { onMounted, shallowRef } from "vue";
import { VBtn, VSelect, VSwitch, VTextField } from "vuetify/components";
import type { SecuritySettings } from "../api/types.ts";
import { sharedApi } from "../utils/prefs.ts";
import RequestLoading from "./RequestLoading.vue";

const api = sharedApi();
const enabled = shallowRef(true);
const savedEnabled = shallowRef(true);
const entrance = shallowRef("");
const unauthorized = shallowRef<SecuritySettings["unauthorized"]>("blackhole");
const savedEntrance = shallowRef("");
const loading = shallowRef(true);
const saving = shallowRef(false);
const status = shallowRef("");
const responses = [
  { title: "404 · 未找到", value: "404" },
  { title: "403 · 禁止访问", value: "403" },
  { title: "黑洞 · 中止请求", value: "blackhole" },
];

function apply(settings: SecuritySettings): void {
  enabled.value = settings.enabled;
  savedEnabled.value = settings.enabled;
  entrance.value = settings.entrance;
  savedEntrance.value = settings.entrance;
  unauthorized.value = settings.unauthorized;
}

async function load(): Promise<void> {
  loading.value = true;
  status.value = "";
  try {
    apply(await api.getSecurity());
  } catch (error) {
    status.value = `读取安全设置失败：${error instanceof Error ? error.message : String(error)}`;
  } finally {
    loading.value = false;
  }
}

async function save(): Promise<void> {
  if (saving.value) return;
  saving.value = true;
  status.value = "";
  try {
    apply(await api.putSecurity({ enabled: enabled.value, entrance: entrance.value.trim(), unauthorized: unauthorized.value }));
    status.value = "安全设置已保存";
  } catch (error) {
    status.value = `保存失败：${error instanceof Error ? error.message : String(error)}`;
  } finally {
    saving.value = false;
  }
}

onMounted(load);
</script>

<template>
  <section id="panel-security" class="panel">
    <RequestLoading v-if="loading" label="读取安全设置…" />
    <section v-else-if="savedEntrance" class="settings-group">
      <div class="settings-group-body">
        <label id="setting-security-enabled" class="field" tabindex="-1">
          <span>启用安全入口</span>
          <VSwitch v-model="enabled" :disabled="saving" hide-details />
        </label>
        <label id="setting-security-entrance" class="field" tabindex="-1">
          <span>安全入口地址</span>
          <VTextField v-model="entrance" :readonly="saving" density="compact" variant="outlined" hide-details placeholder="/login" autocomplete="off" />
        </label>
        <label id="setting-security-response" class="field" tabindex="-1">
          <span>未授权访问响应</span>
          <VSelect v-model="unauthorized" :items="responses" :disabled="saving" density="compact" variant="outlined" hide-details />
        </label>
        <p v-if="enabled" class="hint">调试模式下，访问安全入口即可领取 Cookie。请记下入口地址。</p>
        <p v-else class="hint">关闭后可直接访问首页和 API，无需 Cookie。</p>
        <div class="row">
          <VBtn color="primary" variant="flat" type="button" :loading="saving" :disabled="!entrance.trim()" @click="save">保存</VBtn>
        </div>
      </div>
    </section>
    <VBtn v-else variant="text" type="button" @click="load">重试</VBtn>
    <p v-if="status" class="status" role="status">{{ status }} <a v-if="savedEnabled && savedEntrance" :href="savedEntrance">打开当前安全入口</a></p>
  </section>
</template>
