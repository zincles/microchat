import { onMounted, onScopeDispose, shallowReadonly, shallowRef, watch } from "vue";
import type { FlowRunTrace } from "../api/types.ts";
import { errCode, errText } from "../types/app.ts";

export interface FlowTraceState {
  trace: FlowRunTrace | null;
  loading: boolean;
  error: string;
}

const EMPTY: FlowTraceState = { trace: null, loading: false, error: "" };

export function useFlowTrace(
  sessionId: () => string | null,
  read: (sid: string, signal: AbortSignal) => Promise<FlowRunTrace>,
) {
  const state = shallowRef(EMPTY);
  let pending: AbortController | undefined;
  let timer: ReturnType<typeof setInterval> | undefined;

  async function refresh(): Promise<void> {
    const sid = sessionId();
    if (!sid || pending) return;
    const request = new AbortController();
    pending = request;
    const owns = () => pending === request && sid === sessionId();
    try {
      const trace = await read(sid, request.signal);
      if (owns()) state.value = { trace, loading: false, error: "" };
    } catch (cause: unknown) {
      if (!owns()) return;
      state.value = errCode(cause) === "not_found" ? EMPTY : {
        trace: state.value.trace,
        loading: false,
        error: `工作流执行记录读取失败：${errText(cause)}`,
      };
    } finally {
      if (pending === request) pending = undefined;
    }
  }

  function reset(): void {
    pending?.abort();
    pending = undefined;
    clearInterval(timer);
  }

  onMounted(() => {
    watch(sessionId, sid => {
      reset();
      state.value = sid ? { ...EMPTY, loading: true } : EMPTY;
      if (!sid) return;
      void refresh();
      timer = setInterval(() => { if (!document.hidden) void refresh(); }, 700);
    }, { immediate: true, flush: "sync" });
  });
  onScopeDispose(reset);
  return { state: shallowReadonly(state), refresh };
}
