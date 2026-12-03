import { inject, onScopeDispose, provide, shallowReactive, type InjectionKey } from "vue";
import type { ApiError, RunnerApproval, RunnerConversationRequest, RunnerConversationView } from "../api/types.ts";
import { sharedApi } from "../utils/prefs.ts";

function pollDelay(signal: AbortSignal): Promise<void> {
  if (signal.aborted) return Promise.resolve();
  // 前端仍以 ES2022 类型库为准，不能依赖较新的 Promise.withResolvers。
  return new Promise<void>((resolve) => {
    const finish = () => {
      clearTimeout(timer);
      signal.removeEventListener("abort", finish);
      resolve();
    };
    const timer = setTimeout(finish, 800);
    signal.addEventListener("abort", finish, { once: true });
  });
}

const transportError = "Runner 控制要求 API 与网页同源，并使用本机回环地址或通过可信的 HTTPS 反向代理登录。";

function requestError(status?: number): string {
  if (status === 401 || status === 403) return "当前无法控制此设备。请确认 Runner 已启用远程控制，并通过本机回环地址访问，或登录可信的 HTTPS 反向代理。";
  if (status === 409) return "设备正忙，或该请求已结束。请稍后重试。";
  if (status === 404) return "设备、会话或请求已不可用。请确认 Runner 在线，并刷新项目列表。";
  if (status === 413 || status === 422) return "请求内容不受支持或过长，请检查输入或重新读取会话。";
  return "无法访问 Runner。请检查连接；如通过可信的 HTTPS 反向代理访问，请确认已登录。";
}

type PendingJob = {
  request: RunnerConversationRequest;
  id?: string;
  promise?: Promise<RunnerConversationView>;
  approval?: RunnerApproval;
  answeredApprovalId?: string;
};

type OnRunnerJobDone = (runnerId: string, request: RunnerConversationRequest, result: RunnerConversationView) => void;

export interface RunnerControl {
  transportReady(): boolean;
  pending(runnerId: string): Readonly<PendingJob> | undefined;
  run(runnerId: string, request: RunnerConversationRequest, onAccepted?: () => void): Promise<RunnerConversationView>;
  answer(runnerId: string, request: RunnerApproval, optionId: string): Promise<void>;
}

function createRunnerControl(onDone: OnRunnerJobDone): RunnerControl {
  const lifetime = new AbortController();
  onScopeDispose(() => lifetime.abort());
  const requestSignal = () => AbortSignal.any([lifetime.signal, AbortSignal.timeout(20_000)]);
  // 切换界面不取消已提交的操作；按 API 和设备隔离请求。
  const jobs = shallowReactive(new Map<string, PendingJob>());
  const deviceKey = (base: string, id: string) => JSON.stringify([base, id]);
  const keyFor = (id: string) => deviceKey(sharedApi().base, id);
  const transportReady = () => window.isSecureContext && sharedApi().base.startsWith(`${location.origin}/`);

  function pending(runnerId: string): PendingJob | undefined {
    return jobs.get(keyFor(runnerId));
  }

  async function run(runnerId: string, request: RunnerConversationRequest, onAccepted?: () => void): Promise<RunnerConversationView> {
    const api = sharedApi();
    const device = deviceKey(api.base, runnerId);
    if (!transportReady()) throw new Error(transportError);
    let job = jobs.get(device);
    if (job) {
      if (job.request !== request && JSON.stringify(job.request) !== JSON.stringify(request)) {
        throw new Error("该设备仍有 Runner 请求未结束；请返回原操作查看或继续等待。");
      }
      if (job.promise) return job.promise;
    } else {
      job = shallowReactive<PendingJob>({ request });
      jobs.set(device, job);
    }
    const current = job;
    current.promise = (async () => {
      let terminal = false;
      try {
        if (!current.id) {
          const { id } = await api.startRunnerConversation(runnerId, request, requestSignal());
          current.id = id;
          onAccepted?.();
        }
        while (!lifetime.signal.aborted) {
          const status = await api.getRunnerConversation(runnerId, current.id, requestSignal());
          if (status.state === "pending") {
            current.approval = status.approval?.id === current.answeredApprovalId ? undefined : status.approval;
            await pollDelay(lifetime.signal);
            continue;
          }
          terminal = true;
          if (status.state === "failed") throw new Error(status.error || "Runner 未能完成请求。请核对本机会话和 Agent 的状态。");
          if (sharedApi().base === api.base) onDone(runnerId, request, status.result);
          return status.result;
        }
        throw new Error("已停止等待 Runner 请求。");
      } catch (cause) {
        if (terminal) throw cause;
        const status = (cause as ApiError).status;
        if (status === 404) terminal = true;
        const message = requestError(status);
        throw new Error(current.id && status !== 404 ? `${message} 已提交的操作不会重复发送，恢复访问后可继续等待结果。` : message);
      } finally {
        current.promise = undefined;
        if (terminal || !current.id || lifetime.signal.aborted) jobs.delete(device);
      }
    })();
    return current.promise;
  }

  async function answer(runnerId: string, request: RunnerApproval, optionId: string): Promise<void> {
    const api = sharedApi();
    if (!transportReady()) throw new Error(transportError);
    const job = pending(runnerId);
    if (!job?.id || job.approval?.id !== request.id
      || !request.options.some((option) => option.id === optionId)) return;
    try {
      await api.answerRunnerApproval(runnerId, job.id, request.id, optionId, requestSignal());
      job.answeredApprovalId = request.id;
      if (job.approval?.id === request.id) job.approval = undefined;
    } catch (cause) {
      throw new Error(requestError((cause as ApiError).status));
    }
  }

  return { transportReady, pending, run, answer };
}

const runnerControlKey: InjectionKey<RunnerControl> = Symbol("runner-control");

export function provideRunnerControl(onDone: OnRunnerJobDone): void {
  provide(runnerControlKey, createRunnerControl(onDone));
}

export function useRunnerControl() {
  const control = inject(runnerControlKey);
  if (!control) throw new Error("缺少 Runner 控制上下文");
  return control;
}
