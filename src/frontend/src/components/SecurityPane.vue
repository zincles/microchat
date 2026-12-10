<script setup lang="ts">
import { computed, onMounted, shallowRef } from "vue";
import { VBtn, VSelect, VTextField } from "vuetify/components";
import type { SecuritySettings } from "../api/types.ts";
import { sharedApi } from "../utils/prefs.ts";
import RequestLoading from "./RequestLoading.vue";

const api = sharedApi();
const entrance = shallowRef("");
const unauthorized = shallowRef<SecuritySettings["unauthorized"]>("blackhole");
const saved = shallowRef<SecuritySettings | null>(null);
const loading = shallowRef(true);
const saving = shallowRef(false);
const loggingOut = shallowRef(false);
const status = shallowRef("");
const busy = computed(() => saving.value || loggingOut.value);
const activeEntrance = computed(() => saved.value?.enabled ? saved.value.entrance : "");
const canEdit = computed(() => saved.value?.user_id === "root");
const responses = [
  { title: "404 · 未找到", value: "404" },
  { title: "403 · 禁止访问", value: "403" },
  { title: "黑洞 · 中止请求", value: "blackhole" },
];

function apply(settings: SecuritySettings): void {
  saved.value = settings;
  entrance.value = settings.entrance;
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
  const nextEntrance = entrance.value.trim();
  if (busy.value || !canEdit.value || !nextEntrance) return;
  saving.value = true;
  status.value = "";
  try {
    const settings = await api.putSecurity({ entrance: nextEntrance, unauthorized: unauthorized.value });
    apply(settings);
    status.value = "安全设置已保存";
  } catch (error) {
    status.value = `保存失败：${error instanceof Error ? error.message : String(error)}`;
  } finally {
    saving.value = false;
  }
}

async function logout(): Promise<void> {
  const target = activeEntrance.value;
  if (busy.value || !target) return;
  loggingOut.value = true;
  status.value = "";
  try {
    await api.logout();
    window.location.assign(target);
  } catch (error) {
    status.value = `退出登录失败：${error instanceof Error ? error.message : String(error)}`;
  } finally {
    loggingOut.value = false;
  }
}

onMounted(load);
</script>

<template>
  <section id="panel-security" class="panel">
    <RequestLoading v-if="loading" label="读取安全设置…" />
    <section v-else-if="saved" class="settings-group">
      <div class="settings-group-body">
        <div id="setting-security-mode" class="field" tabindex="-1">
          <span>登录模式</span>
          <strong>{{ saved.mode === 'multi' ? '多用户模式' : '单用户模式' }}</strong>
        </div>
        <p v-if="!saved.enabled" class="hint">
          当前可直接访问。运行 <code>microchat -debug set-owner-password</code> 为 root 设置口令后，访问需登录。
        </p>
        <label id="setting-security-entrance" class="field" tabindex="-1">
          <span>安全入口地址</span>
          <VTextField v-model="entrance" :readonly="busy || !canEdit" density="compact" variant="outlined" hide-details placeholder="/login" autocomplete="off" />
        </label>
        <label id="setting-security-response" class="field" tabindex="-1">
          <span>未授权访问响应</span>
          <VSelect v-model="unauthorized" :items="responses" :readonly="busy || !canEdit" density="compact" variant="outlined" hide-details />
        </label>
        <p v-if="activeEntrance" class="hint">
          当前安全入口 <a class="entrance-link" :href="activeEntrance">{{ activeEntrance }}</a>
        </p>
        <div class="row">
          <VBtn v-if="canEdit" color="primary" variant="flat" type="button" :loading="saving" :disabled="busy || !entrance.trim()" @click="save">保存</VBtn>
          <VBtn v-if="activeEntrance" variant="outlined" type="button" :loading="loggingOut" :disabled="busy" @click="logout">退出登录</VBtn>
        </div>
      </div>
    </section>
    <VBtn v-else variant="text" type="button" @click="load">重试</VBtn>
    <p v-if="status" class="status" role="status">{{ status }}</p>
  </section>
</template>

<style scoped>
.entrance-link { overflow-wrap: anywhere; }
</style>
