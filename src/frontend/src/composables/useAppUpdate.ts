// 应用更新（PWA 壳 + 后端 git）：从 App.vue 抽出来的独立生命周期。
//
// 探测已部署的版本、统一安排页面刷新，和每 5 分钟检查 GitHub 是独立的两件事。
import { onMounted, onUnmounted, ref, watch } from "vue";
import type { Ref } from "vue";
import type { TaskBoard, UpdatePullResult, UpdateStatus } from "../api/types.ts";
import { fetchLatestBuild, registerPWA } from "../utils/pwa.ts";
import { waitForRestart } from "../utils/update.ts";
import { hasActiveTasks } from "../utils/tasks.ts";
import { updateAutoCheckOn, updateAutoRebaseOn } from "../utils/prefs.ts";

interface AppUpdateApi {
  getUpdateStatus(): Promise<UpdateStatus>;
  tasks(): Promise<TaskBoard>;
  pullUpdate(): Promise<UpdatePullResult>;
  rebaseUpdate(): Promise<UpdatePullResult>;
}

export interface AppUpdateDeps {
  api: AppUpdateApi;
  taskBoard: Readonly<Ref<TaskBoard | null>>;
  toast: (text: string, kind?: string) => void;
  askConfirm: (text: string) => Promise<boolean>;
}

const DEPLOYMENT_CHECK_MS = 10_000;
const RELOAD_DELAY_MS = 5000;

export function useAppUpdate({ api, taskBoard, toast, askConfirm }: AppUpdateDeps) {
  const reloadSeconds = ref<number | null>(null);
  let deploymentPoll: number | undefined;
  let reloadTimer: number | undefined;
  let reloadDeadline = 0;
  let serverStartedAt = "";
  let deploymentCheckInFlight = false;
  let disposed = false;
  const backendUpdate = ref(false);
  const backendUpdating = ref(false);
  let updatePollTimer: number | null = null;
  const backendUpdateMessage = ref("");
  let autoCheckGeneration = 0;
  let statusCheckInFlight = false;
  let refreshAfterCurrentCheck = false;
	let autoUpdateWaitingForTasks = false;

  function setBackendUpdateNotice(message: string): void {
    backendUpdate.value = true;
    backendUpdateMessage.value = message;
  }

  function clearBackendUpdateNotice(): void {
    backendUpdate.value = false;
    backendUpdateMessage.value = "";
  }

  function tickReload(): void {
    const seconds = Math.ceil((reloadDeadline - Date.now()) / 1000);
    if (seconds > 0) {
      reloadSeconds.value = seconds;
      return;
    }
    window.clearInterval(reloadTimer);
    reloadSeconds.value = 0;
    location.reload();
  }

  function scheduleReload(): void {
    if (disposed || reloadDeadline || typeof window === "undefined") return;
    reloadDeadline = Date.now() + RELOAD_DELAY_MS;
    reloadSeconds.value = RELOAD_DELAY_MS / 1000;
    reloadTimer = window.setInterval(tickReload, 1000);
  }

  async function checkDeployment(): Promise<void> {
    if (!import.meta.env.PROD || disposed || deploymentCheckInFlight || reloadDeadline) return;
    deploymentCheckInFlight = true;
    try {
      const build = await fetchLatestBuild();
      if (disposed) return;
      // 第一份启动标记只作基准，避免打开一张新页面后又重载一遍。
      const next = build.server_started_at;
      const serverChanged = !!next && !!serverStartedAt && next !== serverStartedAt;
      if (next) serverStartedAt = next;
      if (serverChanged || build.build_id !== __BUILD_ID__) scheduleReload();
    } catch {
      // 重建过程中服务可能还没回到线上；只在能读取新版本时倒计时。
    } finally {
      deploymentCheckInFlight = false;
    }
  }

  function recheckOnForeground(): void {
    if (document.visibilityState !== "visible") return;
    if (reloadSeconds.value) tickReload();
    else {
      void checkDeployment();
      void refreshBackendUpdate();
    }
  }

  onMounted(() => {
    registerPWA(() => { void checkDeployment(); });
    if (import.meta.env.PROD) {
      void checkDeployment();
      deploymentPoll = window.setInterval(() => { void checkDeployment(); }, DEPLOYMENT_CHECK_MS);
      document.addEventListener("visibilitychange", recheckOnForeground);
      window.addEventListener("online", recheckOnForeground);
    }
  });

  // 自动更新：每 5 分钟检查一次 GitHub；只处理已确认且安全的更新。
  async function refreshBackendUpdate(): Promise<void> {
    if (!updateAutoCheckOn()) { clearBackendUpdateNotice(); return; }
    // 后台标签页不自动检查或更新：避免用户没看着时应用重启。
    if (typeof document !== "undefined" && document.visibilityState !== "visible") return;
    if (backendUpdating.value || reloadDeadline) return;
    if (statusCheckInFlight) {
      refreshAfterCurrentCheck = true;
      return;
    }

    statusCheckInFlight = true;
    const generation = autoCheckGeneration;
    try {
      const status = await api.getUpdateStatus();
      if (generation !== autoCheckGeneration || !updateAutoCheckOn()) return;

      if (status.remote_relation === "same" || status.remote_relation === "ahead") {
        autoUpdateWaitingForTasks = false;
        clearBackendUpdateNotice();
        return;
      }
      if (status.remote_relation === "diverged" && !updateAutoRebaseOn()) {
        autoUpdateWaitingForTasks = false;
        setBackendUpdateNotice("本地与远端已确认分叉；自动变基已关闭，请在版本面板手动处理");
        return;
      }
      if ((status.remote_relation !== "behind" && status.remote_relation !== "diverged") ||
          !status.remote_commit?.trim() || status.remote_error?.trim()) {
        autoUpdateWaitingForTasks = false;
        setBackendUpdateNotice("无法确认远端更新状态；请在版本面板手动检查");
        return;
      }

      if (status.dirty) {
        autoUpdateWaitingForTasks = false;
        setBackendUpdateNotice("GitHub 有新提交；工作区有未提交修改，请手动处理");
        return;
      }
      if (!status.restart_supported) {
        autoUpdateWaitingForTasks = false;
        setBackendUpdateNotice("GitHub 有新提交；当前部署不支持自动重启，请手动处理");
        return;
      }

      setBackendUpdateNotice("GitHub 有新提交，可更新前后端");
      if (typeof document === "undefined" || document.visibilityState !== "visible") return;
      if (hasActiveTasks(taskBoard.value)) {
        autoUpdateWaitingForTasks = true;
        setBackendUpdateNotice(taskBoard.value
          ? "GitHub 有新提交；当前仍有运行任务，全部结束后自动更新"
          : "GitHub 有新提交；正在确认任务状态，确认空闲后自动更新");
        return;
      }
      await autoBackendUpdate(generation, status.remote_relation === "diverged");
    } catch {
      if (generation === autoCheckGeneration && updateAutoCheckOn()) {
        setBackendUpdateNotice("无法检查 GitHub 更新；请在版本面板手动处理");
      }
    } finally {
      statusCheckInFlight = false;
      if (refreshAfterCurrentCheck) {
        refreshAfterCurrentCheck = false;
        if (updateAutoCheckOn() && !backendUpdating.value) void refreshBackendUpdate();
      }
    }
  }

  async function autoBackendUpdate(generation: number, rebase: boolean): Promise<void> {
    if (backendUpdating.value || reloadDeadline || generation !== autoCheckGeneration || !updateAutoCheckOn()) return;
    let board: TaskBoard;
    try {
      board = await api.tasks();
    } catch {
      autoUpdateWaitingForTasks = true;
      setBackendUpdateNotice("无法确认当前任务状态；自动更新暂缓，请任务状态恢复后重试");
      return;
    }
    if (generation !== autoCheckGeneration || !updateAutoCheckOn()) return;
    if (hasActiveTasks(board)) {
      autoUpdateWaitingForTasks = true;
      setBackendUpdateNotice("GitHub 有新提交；当前仍有运行任务，全部结束后自动更新");
      return;
    }
    autoUpdateWaitingForTasks = false;
    backendUpdating.value = true;
    try {
      const result = rebase ? await api.rebaseUpdate() : await api.pullUpdate();
      await waitForRestart(result.before.started_at, api);
      scheduleReload();
    } catch (error: unknown) {
      backendUpdating.value = false;
      if (updateAutoCheckOn()) {
        setBackendUpdateNotice("GitHub 有新提交；自动更新未完成，请手动处理");
      }
      const message = error instanceof Error ? error.message : String(error);
      toast(`自动更新失败：${message}`, "error");
    }
  }

  function stopUpdatePolling(): void {
    autoCheckGeneration += 1;
    refreshAfterCurrentCheck = false;
    autoUpdateWaitingForTasks = false;
    if (updatePollTimer !== null) {
      window.clearInterval(updatePollTimer);
      updatePollTimer = null;
    }
  }

  function startUpdatePolling(): void {
    stopUpdatePolling();
    // SSR / 测试环境没有 window；别留一个 setInterval 把 Node 测试进程吊住。
    if (typeof window === "undefined") return;
    if (!updateAutoCheckOn()) { clearBackendUpdateNotice(); return; }
    void refreshBackendUpdate();
    updatePollTimer = window.setInterval(() => { void refreshBackendUpdate(); }, 5 * 60 * 1000);
  }

  function onAutoCheckChanged(): void {
    if (!updateAutoCheckOn()) {
      stopUpdatePolling();
      clearBackendUpdateNotice();
      return;
    }
    startUpdatePolling();
  }

  watch(taskBoard, (board) => {
    if (!autoUpdateWaitingForTasks || hasActiveTasks(board) || !updateAutoCheckOn()) return;
    autoUpdateWaitingForTasks = false;
    void refreshBackendUpdate();
  });
  async function runBackendUpdate(): Promise<void> {
    if (backendUpdating.value || reloadDeadline) return;
    if (!(await askConfirm("会拉取远程最新代码并重启前后端，期间约 10–20 秒不可用。继续吗？"))) return;
    if (backendUpdating.value || reloadDeadline) return;
    backendUpdating.value = true;
    try {
      const result = await api.pullUpdate();
      clearBackendUpdateNotice();
      await waitForRestart(result.before.started_at, api);
      scheduleReload();
    } catch (error: unknown) {
      backendUpdating.value = false;
      const message = error instanceof Error ? error.message : String(error);
      toast(`更新失败：${message}`, "error");
    }
  }

  if (typeof window !== "undefined") {
    window.addEventListener("mc-update-auto-check", onAutoCheckChanged);
  }
  onUnmounted(() => {
    disposed = true;
    if (typeof window !== "undefined") {
      window.removeEventListener("mc-update-auto-check", onAutoCheckChanged);
      window.removeEventListener("online", recheckOnForeground);
      document.removeEventListener("visibilitychange", recheckOnForeground);
      window.clearInterval(deploymentPoll);
      window.clearInterval(reloadTimer);
    }
    stopUpdatePolling();
  });

  return {
    reloadSeconds, backendUpdate, backendUpdateMessage, backendUpdating,
    scheduleReload, startUpdatePolling, runBackendUpdate,
  };
}
