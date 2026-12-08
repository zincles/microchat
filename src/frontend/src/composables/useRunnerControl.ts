import { inject, onScopeDispose, provide, shallowReactive, type InjectionKey } from "vue";
import type { ApiError, RunnerApproval, RunnerConversationRequest, RunnerConversationView } from "../api/types.ts";
import { sharedApi } from "../utils/prefs.ts";

function pollDelay(signal: AbortSignal, ms: number): Promise<void> {
  if (signal.aborted) return Promise.resolve();
  // 前端仍以 ES2022 类型库为准，不能依赖较新的 Promise.withResolvers。
  return new Promise<void>((resolve) => {
    const finish = () => {
      clearTimeout(timer);
      signal.removeEventListener("abort", finish);
      resolve();
    };
    const timer = setTimeout(finish, ms);
    signal.addEventListener("abort", finish, { once: true });
  });
}

function requireSameOrigin(base: string): void {
  try {
    if (new URL(base, location.href).origin === location.origin) return;
  } catch {
    // A malformed API address cannot be same-origin.
  }
  throw new Error("Runner 操作要求 API 与网页同源（协议、主机和端口一致）。");
}

function requestError(status?: number): string {
  if (status === 401 || status === 403) return "当前访问被拒绝，无法操作 Runner。";
  if (status === 409) return "设备正忙，或该请求已结束。请稍后重试。";
  if (status === 404) return "设备、会话或请求已不可用。请确认 Runner 在线，并刷新项目列表。";
  if (status === 413 || status === 422) return "请求内容不受支持或过长，请检查输入或重新读取会话。";
  return "无法访问 Runner。请检查与服务器的连接。";
}

function newRunnerRequestId(): string {
  // getRandomValues 在私网 HTTP 也可用。
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, "0")).join("");
}

type PendingJob = {
  request: RunnerConversationRequest;
  requestId: string;
  ticket?: string;
  onAccepted?: () => void;
  id?: string;
  promise?: Promise<RunnerConversationView>;
  approval?: RunnerApproval;
  answeredApprovalId?: string;
  stream?: { text: string; next: number };
};

type OnRunnerJobDone = (runnerId: string, request: RunnerConversationRequest, result: RunnerConversationView) => void;

export interface RunnerControl {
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

  function pending(runnerId: string): PendingJob | undefined {
    return jobs.get(keyFor(runnerId));
  }

  async function run(runnerId: string, request: RunnerConversationRequest, onAccepted?: () => void): Promise<RunnerConversationView> {
    const api = sharedApi();
    requireSameOrigin(api.base);
    const device = deviceKey(api.base, runnerId);
    let job = jobs.get(device);
    if (job) {
      if (job.request !== request && JSON.stringify(job.request) !== JSON.stringify(request)) {
        throw new Error("该设备仍有 Runner 请求未结束；请返回原操作查看或继续等待。");
      }
      if (job.promise) return job.promise;
    } else {
      job = shallowReactive<PendingJob>({ request, requestId: newRunnerRequestId(), onAccepted });
      jobs.set(device, job);
    }
    const current = job;
    const sendsPrompt = request.action === undefined && !!request.prompt;
    current.promise = (async () => {
      let terminal = false;
      try {
        if (!current.id) {
          if (!current.ticket) {
            const { ticket } = await api.prepareRunnerConversation(runnerId, current.requestId, requestSignal());
            if (typeof ticket !== "string" || !ticket) throw new Error("缺少 Runner 受理凭证。");
            current.ticket = ticket;
            try {
              const reply = await api.startRunnerConversation(runnerId, request, requestSignal(), { requestId: current.requestId, ticket });
              if (typeof reply?.id === "string" && reply.id) current.id = reply.id;
            } catch (cause) {
              const { status, code } = cause as ApiError;
              if (status === 401 || status === 403 || code === "invalid" || code === "conflict" || code === "busy" || code === "runner_request_conflict") {
                terminal = true;
                throw new Error(requestError(status));
              }
            }
          }
          if (!current.id) {
            const reply = await api.recoverRunnerConversation(runnerId, current.requestId, current.ticket, requestSignal());
            if (typeof reply?.id !== "string" || !reply.id) throw new Error("缺少 Runner 任务 ID。");
            current.id = reply.id;
          }
          current.onAccepted?.();
          current.onAccepted = undefined;
        }
        while (!lifetime.signal.aborted) {
          const from = sendsPrompt ? current.stream?.next ?? 0 : undefined;
          const status = await api.getRunnerConversation(runnerId, current.id, requestSignal(), from);
          if (status.state === "pending") {
            current.approval = status.approval?.id === current.answeredApprovalId ? undefined : status.approval;
            const slice = status.stream;
            if (from !== undefined && slice?.from === from && slice.next > from) {
              current.stream = { text: (current.stream?.text ?? "") + slice.text, next: slice.next };
            }
            await pollDelay(lifetime.signal, sendsPrompt ? 300 : 800);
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
        const { status, code } = cause as ApiError;
        if (code === "runner_not_accepted") {
          terminal = true;
          throw new Error("Runner 未受理该请求。可以重新提交。");
        }
        if (current.ticket && (status === 404 || status === 410)) {
          terminal = true;
          throw new Error("Runner 回执或结果已失效，无法确认操作是否完成。请先检查工作机上的会话或项目状态，再决定是否重新提交。");
        }
        const message = requestError(status);
        if (current.id) throw new Error(`${message} 已提交的操作不会重复发送，恢复访问后可继续等待结果。`);
        if (current.ticket) throw new Error(`${message} 暂未确认受理，恢复访问后可查询原请求。`);
        throw new Error(message);
      } finally {
        current.promise = undefined;
        if (terminal || !current.ticket || lifetime.signal.aborted) jobs.delete(device);
      }
    })();
    return current.promise;
  }

  async function answer(runnerId: string, request: RunnerApproval, optionId: string): Promise<void> {
    const api = sharedApi();
    requireSameOrigin(api.base);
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

  return { pending, run, answer };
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
