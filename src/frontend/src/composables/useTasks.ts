// 后台任务面板（`GET /tasks`）的轮询与取消。
//
// 2026-11-01 用户定：「任务菜单里，我希望有办法取消任务」。这里只管三件事：
//   ① 2s 拉一次 `/tasks`（进程内事实，零成本）；
//   ② 把同一拍喂给输入栏圆环与左栏行内环（**同一个快照**，别各自 filter）；
//   ③ 取消原子任务 / 队列，并让重摇两族当场对齐。
//
// `canceled:false` 不是错误（刚好跑完 / 压根不能停）—— 补刷一次面板，那一行自己会消失。
import { computed, readonly, shallowRef, shallowReadonly, shallowReactive } from "vue";
import type { Queue, TaskBoard } from "../api/types.ts";
import { busySessionIds } from "../utils/tasks.ts";

const TASKS_POLL_MS = 2000;

interface TasksApi {
  tasks(signal?: AbortSignal): Promise<TaskBoard>;
  cancelTask(id: string): Promise<{ canceled: boolean }>;
  cancelQueue(id: string): Promise<Queue>;
}
interface UseTasksOptions {
  api: TasksApi;
  toast: (text: string, kind?: string) => void;
  onCanceled?: () => void;
}

export function useTasks({ api, toast, onCanceled }: UseTasksOptions) {
  const taskBoard = shallowRef<TaskBoard | null>(null);
  const busyIds = computed(() => taskBoard.value ? busySessionIds(taskBoard.value) : []);
  const cancelingTasks = shallowReactive(new Set<string>());
  let timer: ReturnType<typeof setInterval> | undefined;
  let pending: AbortController | undefined;
  let refreshQueued = false;

  async function refreshTasks(afterChange = true): Promise<void> {
    if (!timer) return;
    if (pending) {
      refreshQueued ||= afterChange;
      return;
    }
    const request = new AbortController();
    pending = request;
    try {
      const board = await api.tasks(request.signal);
      if (pending === request && !refreshQueued) taskBoard.value = board;
    } catch {
      if (pending === request && !refreshQueued) taskBoard.value = null;
    } finally {
      if (pending === request) {
        pending = undefined;
        if (refreshQueued) {
          refreshQueued = false;
          void refreshTasks(false);
        }
      }
    }
  }

  // 按下之后**不立刻**从面板上抹掉那一行：真正停不停由那一发自己决定（ctx 取消是**请求**）。
  async function cancelTask(id: string): Promise<void> {
    if (cancelingTasks.has(id)) return;
    cancelingTasks.add(id);
    try {
      const res = await api.cancelTask(id);
      if (!res?.canceled) toast("这一发已经结束了");
      void refreshTasks();
      // 按停的可能是一趟重摇 ⇒ 两族的界面状态也当场对齐（别等轮询或者下一次进会话）。
      onCanceled?.();
    } catch (err: unknown) {
      toast(`按停失败：${err instanceof Error ? err.message : String(err)}`, "error");
    } finally {
      cancelingTasks.delete(id);
    }
  }

  // 取消一个**队列任务**：在飞的那一发会被一起掐断；补刷一次面板，别等 2 秒节拍。
  async function cancelQueue(id: string): Promise<void> {
    if (cancelingTasks.has(id)) return;
    cancelingTasks.add(id);
    try {
      await api.cancelQueue(id);
      void refreshTasks();
    } catch (err: unknown) {
      toast(`取消失败：${err instanceof Error ? err.message : String(err)}`, "error");
    } finally {
      cancelingTasks.delete(id);
    }
  }

  function startPolling(): void {
    if (timer) return;
    timer = setInterval(() => { void refreshTasks(false); }, TASKS_POLL_MS);
    void refreshTasks(false);
  }
  function stopPolling(): void {
    clearInterval(timer);
    timer = undefined;
    pending?.abort();
    pending = undefined;
    refreshQueued = false;
  }

  return { taskBoard: shallowReadonly(taskBoard), busyIds, cancelingTasks: readonly(cancelingTasks), refreshTasks, cancelTask, cancelQueue, startPolling, stopPolling };
}
