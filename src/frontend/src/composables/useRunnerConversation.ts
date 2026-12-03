import { computed, onMounted, onScopeDispose, shallowRef } from "vue";
import type { ApiError, RunnerApproval, RunnerConversationTarget, RunnerConversationView } from "../api/types.ts";
import { sharedApi } from "../utils/prefs.ts";

function pollDelay(signal: AbortSignal): Promise<void> {
  if (signal.aborted) return Promise.resolve();
  const { promise, resolve } = Promise.withResolvers<void>();
  const finish = () => {
    clearTimeout(timer);
    signal.removeEventListener("abort", finish);
    resolve();
  };
  const timer = setTimeout(finish, 800);
  signal.addEventListener("abort", finish, { once: true });
  return promise;
}

function requestError(status?: number): string {
  if (status === 401 || status === 403) return "设备未授权。请确认 Runner 已开启会话控制，且口令正确。";
  if (status === 409) return "设备正忙，或该请求已结束。请稍后重试。";
  if (status === 404) return "设备、会话或请求已不可用。请从项目列表确认会话仍在线。";
  if (status === 413 || status === 422) return "消息过长，或本机模型已不可用。请检查消息并刷新历史。";
  return "无法访问 Runner，请检查连接后重试。";
}

export function useRunnerConversation(
  target: RunnerConversationTarget | null,
  keys: Map<string, string>,
  jobs: Map<string, string>,
) {
  const api = sharedApi();
  const transportReady = window.isSecureContext && api.base.startsWith(`${location.origin}/`);
  const { runner_id, agent_id, workspace_id, session_id } = target ?? {};
  const deviceKey = JSON.stringify([api.base, runner_id]);
  const jobKey = JSON.stringify([api.base, runner_id, agent_id, workspace_id, session_id]);
  const lifetime = new AbortController();
  onScopeDispose(() => lifetime.abort());
  const requestSignal = () => AbortSignal.any([lifetime.signal, AbortSignal.timeout(20_000)]);
  const authorized = shallowRef(keys.has(deviceKey));
  const view = shallowRef<RunnerConversationView>();
  const approval = shallowRef<RunnerApproval>();
  const jobId = shallowRef(jobs.get(jobKey));
  const busy = shallowRef(false);
  const answering = shallowRef(false);
  const error = shallowRef("");
  const approvalError = shallowRef("");
  const model = shallowRef("");
  const canSend = computed(() => !!view.value && !busy.value && !jobId.value && authorized.value);
  let answeredApprovalId: string | undefined;

  async function load(prompt?: string): Promise<boolean> {
    const key = keys.get(deviceKey);
    if (!transportReady || !runner_id || !agent_id || !workspace_id || !session_id || !key || busy.value) return false;
    busy.value = true;
    error.value = "";
    let accepted = false;
    try {
      if (!jobId.value) {
        const modelId = view.value?.models.some(({ id }) => id === model.value) ? model.value : undefined;
        const { id } = await api.startRunnerConversation(runner_id, {
          agent_id, workspace_id, session_id,
          ...(prompt !== undefined ? { prompt, ...(modelId ? { model: modelId } : {}) } : {}),
        }, key, requestSignal());
        if (lifetime.signal.aborted) return false;
        jobs.set(jobKey, id);
        jobId.value = id;
        answeredApprovalId = undefined;
        accepted = prompt !== undefined;
      }
      while (!lifetime.signal.aborted) {
        const job = await api.getRunnerConversation(runner_id, jobId.value, key, requestSignal());
        if (lifetime.signal.aborted) break;
        if (job.state === "pending") {
          const next = job.approval?.id === answeredApprovalId ? undefined : job.approval;
          if (next?.id !== approval.value?.id) approvalError.value = "";
          approval.value = next;
          await pollDelay(lifetime.signal);
          continue;
        }
        jobs.delete(jobKey);
        jobId.value = undefined;
        approval.value = undefined;
        if (job.state === "done") {
          view.value = job.result;
          const selection = job.result.model ?? model.value;
          model.value = view.value.models.some(({ id }) => id === selection) ? selection : "";
        } else {
          error.value = job.error || "Runner 未能完成请求。请核对本机会话和 Agent 的状态。"
        }
        break;
      }
    } catch (cause) {
      if (lifetime.signal.aborted) return accepted;
      approval.value = undefined;
      const status = (cause as ApiError).status;
      if (status === 404) {
        jobs.delete(jobKey);
        jobId.value = undefined;
      }
      if (status === 401 || status === 403) forgetKey();
      error.value = requestError(status);
    } finally {
      busy.value = false;
    }
    return accepted;
  }

  function forgetKey(): void {
    keys.delete(deviceKey);
    authorized.value = false;
    view.value = undefined;
    model.value = "";
    error.value = "";
  }

  function authorize(value: string): void {
    const key = value.trim();
    if (!transportReady || !key || busy.value) return;
    keys.set(deviceKey, key);
    authorized.value = true;
    void load();
  }

  async function answer(request: RunnerApproval, optionId: string): Promise<void> {
    const key = keys.get(deviceKey);
    const id = jobId.value;
    if (!runner_id || !key || !id || answering.value || approval.value?.id !== request.id
      || !request.options.some((option) => option.id === optionId)) return;
    answering.value = true;
    approvalError.value = "";
    try {
      await api.answerRunnerApproval(runner_id, id, request.id, optionId, key, requestSignal());
      if (lifetime.signal.aborted) return;
      answeredApprovalId = request.id;
      if (approval.value?.id === request.id) approval.value = undefined;
    } catch (cause) {
      if (!lifetime.signal.aborted && approval.value?.id === request.id) {
        approvalError.value = requestError((cause as ApiError).status);
      }
    } finally {
      answering.value = false;
    }
  }

  onMounted(() => { if (authorized.value) void load(); });
  return { transportReady, authorized, view, approval, busy, answering, error, approvalError, model, canSend, load, authorize, forgetKey, answer };
}
