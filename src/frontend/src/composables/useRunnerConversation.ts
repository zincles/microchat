import { computed, onMounted, onScopeDispose, shallowRef, watch } from "vue";
import type { RunnerApproval, RunnerConversationRequest, RunnerConversationTarget, RunnerConversationView } from "../api/types.ts";
import { mergeLatestRunnerHistory, prependRunnerHistory, type RunnerHistoryPage } from "../utils/runnerHistory.ts";
import { useRunnerControl } from "./useRunnerControl.ts";

export function useRunnerConversation(target: RunnerConversationTarget | null, initial?: RunnerConversationView) {
  const control = useRunnerControl();
  const address = target && { agent_id: target.agent_id, workspace_id: target.workspace_id, session_id: target.session_id };
  const runnerId = target?.runner_id ?? "";
  const authorized = computed(() => !!target && control.authorized(runnerId));
  const deviceJob = computed(() => control.pending(runnerId));
  const sessionJob = computed(() => {
    const job = deviceJob.value;
    const request = job?.request;
    if (request && "session_id" in request && address && request.session_id === address.session_id
        && request.workspace_id === address.workspace_id && request.agent_id === address.agent_id) return job;
  });
  const approval = computed(() => sessionJob.value?.approval);
  const view = shallowRef(initial);
  const history = shallowRef<RunnerHistoryPage>({ messages: initial?.messages ?? [], before: initial?.before });
  const error = shallowRef("");
  const approvalError = shallowRef("");
  const answering = shallowRef(false);
  const loading = shallowRef<RunnerConversationRequest>();
  const canOperate = computed(() => !!view.value && authorized.value && !loading.value && !deviceJob.value);
  let active = true;
  let codexConfigured = false;
  onScopeDispose(() => { active = false; });

  async function submit(request: RunnerConversationRequest, onAccepted?: () => void): Promise<boolean> {
    if (!active || loading.value || !authorized.value) return false;
    loading.value = request;
    error.value = "";
    try {
      const result = await control.run(runnerId, request, onAccepted);
      if (!active) return false;
      if (request.action === "history") {
        if (view.value) history.value = prependRunnerHistory(history.value, { messages: result.messages ?? [], before: result.before });
      } else if (request.action === "rename") {
        if (view.value) view.value = { ...view.value, title: result.title };
      } else {
        // 只接收 Agent 返回的模型/思考强度，不把旧模型的强度带到新模型上。
        view.value = result;
        if (target?.agent_id === "codex" && request.action === undefined && !request.prompt && (request.model || request.thinking)) {
          codexConfigured = true;
        }
        if (result.messages) {
          history.value = mergeLatestRunnerHistory(history.value, { messages: result.messages, before: result.before });
        }
      }
      return true;
    } catch (cause) {
      if (active) error.value = (cause as Error).message;
      return false;
    } finally {
      loading.value = undefined;
    }
  }

  async function load(): Promise<void> {
    if (!address || loading.value) return;
    const pending = sessionJob.value?.request;
    if (pending) {
      if (!await submit(pending) || view.value) return;
    }
    if (!deviceJob.value) await submit(address);
  }

  function authorize(key: string): void {
    control.authorize(runnerId, key);
    void load();
  }

  function forgetKey(): void {
    control.forgetKey(runnerId);
    view.value = undefined;
    history.value = { messages: [] };
    error.value = "";
  }

  async function answer(request: RunnerApproval, optionId: string): Promise<void> {
    if (answering.value) return;
    answering.value = true;
    approvalError.value = "";
    try {
      await control.answer(runnerId, request, optionId);
    } catch (cause) {
      if (active && approval.value?.id === request.id) approvalError.value = (cause as Error).message;
    } finally {
      answering.value = false;
    }
  }

  async function send(prompt: string, onAccepted: () => void): Promise<void> {
    if (!address || !canOperate.value || view.value?.read_only || !prompt.trim()) return;
    // 旧版 Codex 不能单独保存设置；已显式选过的值仍随下一条消息交给本机。
    const settings = codexConfigured ? { model: view.value?.model, thinking: view.value?.thinking } : {};
    await submit({ ...address, prompt, ...settings }, onAccepted);
  }

  watch(deviceJob, (job) => {
    if (!job && authorized.value && !loading.value && !view.value && !error.value) void load();
  });
  onMounted(() => { if (authorized.value && !initial) void load(); });
  return { transportReady: control.transportReady, authorized, view, history, deviceJob, sessionJob, approval, approvalError,
    loading, answering, error, canOperate, address, submit, load, authorize, forgetKey, answer, send };
}
