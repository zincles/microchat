import { computed, onScopeDispose, shallowRef, watch } from "vue";
import type { ContextUsage, LastPayload, MacroReport, Message, StateView, Summary } from "../api/types.ts";
import { errText } from "../types/app.ts";
import { buildCompactTree } from "../utils/tree.ts";

interface ContextApi {
  messageRanges(id: string, ranges: Array<[number, number]>, captureRevision: (revision: string | null) => void): Promise<Message[]>;
  listSummaries(id: string, captureRevision: (revision: string | null) => void): Promise<Summary[]>;
  outgoingPreview(id: string, content?: string): Promise<LastPayload>;
  sessionState(id: string): Promise<StateView>;
  context(id: string): Promise<ContextUsage>;
  sessionMacros(id: string): Promise<MacroReport>;
}

export interface ContextWorkspaceDeps {
  api: ContextApi;
  toast: (text: string, kind?: string) => void;
  getSessionID: () => string | null;
  getEpoch: () => number;
  isDraft: () => boolean;
  isFlow: () => boolean;
  isVisible: () => boolean;
  reloadWindow: () => Promise<boolean>;
  payloadPreviewOn: () => boolean;
}

const CONTEXT_CACHE_TTL = 30_000;
const CONTEXT_CACHE_LIMIT = 8;
const EMPTY_TABLES: StateView["tables"] = {};

interface TimedValue<T> { value: T; at: number }
interface MetadataRequest { invalidated: boolean; done: Promise<void> }

export function useContextWorkspace({
  api, toast, getSessionID, getEpoch, isDraft, isFlow, isVisible, reloadWindow, payloadPreviewOn,
}: ContextWorkspaceDeps) {
  const payloadTab = shallowRef("payload");
  const activeSession = computed(() => {
    const sid = getSessionID();
    return sid && !isDraft() && !isFlow() ? sid : null;
  });
  const resetRevision = shallowRef(0);
  let sessionId: string | null = null;
  let sessionEpoch = getEpoch();
  let macrosActivated = false;

  function resource<T>(
    fetch: (sid: string) => Promise<T>,
    errorLabel: string,
    canLoad: () => boolean,
    options: { cache?: "session" | "sessions"; quiet?: boolean; onError?: (message: string) => void } = {},
  ) {
    const value = shallowRef<T | null>(null);
    const loading = shallowRef(false);
    const error = shallowRef("");
    const cache = options.cache ? new Map<string, TimedValue<T>>() : undefined;
    let pending: MetadataRequest | undefined;

    function load(sid: string): Promise<void> | undefined {
      if (activeSession.value !== sid || !canLoad()) return;
      if (pending) return pending.done;
      const cached = cache?.get(sid);
      if (cached && Date.now() - cached.at < CONTEXT_CACHE_TTL) {
        value.value = cached.value;
        error.value = "";
        return;
      }

      const epoch = getEpoch();
      const current = () => pending === request && activeSession.value === sid && getEpoch() === epoch;
      const request: MetadataRequest = {
        invalidated: false,
        done: Promise.resolve().then(async () => {
          try {
            if (!current() || !canLoad()) return;
            request.invalidated = false; // 请求尚未发出时的变化已包含在这次读取里。
            const result = await fetch(sid);
            if (!current() || request.invalidated) return;
            if (cache) {
              cache.delete(sid);
              cache.set(sid, { value: result, at: Date.now() });
              if (cache.size > CONTEXT_CACHE_LIMIT) cache.delete(cache.keys().next().value!);
            }
            value.value = result;
          } catch (cause: unknown) {
            if (!current() || request.invalidated || (options.quiet && value.value !== null)) return;
            cache?.delete(sid);
            error.value = `${errorLabel}：${errText(cause)}`;
            if (canLoad()) options.onError?.(error.value);
          } finally {
            if (current()) {
              pending = undefined;
              loading.value = false;
              // 写入发生在读取中时，丢掉旧结果。仍在看这一页才补读一次。
              if (request.invalidated) await load(sid);
            }
          }
        }),
      };
      pending = request;
      loading.value = !options.quiet || value.value === null;
      error.value = "";
      return request.done;
    }

    function invalidate(sid: string): void {
      cache?.delete(sid);
      if (pending && sessionId === sid) pending.invalidated = true;
    }

    function clear(): void {
      cache?.clear();
      if (pending) pending.invalidated = true;
      value.value = null;
      loading.value = false;
      error.value = "";
    }

    function reset(): void {
      pending = undefined;
      if (options.cache !== "sessions") cache?.clear();
      value.value = null;
      loading.value = false;
      error.value = "";
    }

    return { value, loading, error, load, invalidate, clear, reset };
  }

  async function readTree(sid: string) {
    const revisions: [string | null, string | null] = [null, null];
    const [messages, summaries] = await Promise.allSettled([
      api.messageRanges(sid, [[1, 0]], (revision) => { revisions[0] = revision; }),
      api.listSummaries(sid, (revision) => { revisions[1] = revision; }),
    ]);
    if (messages.status === "rejected") throw messages.reason;
    if (summaries.status === "rejected") throw summaries.reason;
    if (revisions[0] !== revisions[1]) {
      throw new Error("读取期间历史已更新，请重新打开历史压缩");
    }
    const indexed = messages.value.filter((message): message is Message & { idx: number } => message.idx != null);
    return buildCompactTree(indexed, summaries.value);
  }

  const visibleTab = (tab: string) => isVisible() && payloadTab.value === tab;
  const history = resource((sid) => api.outgoingPreview(sid, ""), "预演失败",
    () => visibleTab("payload") && payloadPreviewOn(), { cache: "sessions", onError: (message) => toast(message, "error") });
  const state = resource(async (sid) => (await api.sessionState(sid)).tables, "世界状态读取失败",
    () => visibleTab("state"), { cache: "session" });
  const tree = resource(readTree, "压缩结构读取失败", () => visibleTab("tree"), { cache: "sessions" });
  const usage = resource(api.context, "上下文占用读取失败", () => true, { quiet: true });
  const macros = resource(api.sessionMacros, "已注册宏读取失败", () => macrosActivated, { quiet: true });
  const resources = [history, state, tree, usage, macros];

  function resetResources(): void {
    macrosActivated = false;
    for (const item of resources) item.reset();
  }

  function syncSession(): string | null {
    const sid = activeSession.value;
    const epoch = getEpoch();
    if (sid !== sessionId || epoch !== sessionEpoch) {
      resetResources();
      sessionId = sid;
      sessionEpoch = epoch;
    }
    return sid;
  }

  function resetContextRequests(): void {
    resetResources();
    resetRevision.value++;
  }

  function loadVisibleTab(sid: string): void {
    if (payloadTab.value === "payload") void history.load(sid);
    else if (payloadTab.value === "state") void state.load(sid);
    else if (payloadTab.value === "tree") void tree.load(sid);
  }

  watch([activeSession, isVisible, payloadTab, payloadPreviewOn, resetRevision], ([, , , previewOn, reset], previous) => {
    const sid = syncSession();
    if (!previewOn && previous?.[3]) history.clear();
    if (!sid) return;
    if (sid !== previous?.[0] || reset !== previous?.[4]) void usage.load(sid);
    loadVisibleTab(sid);
  }, { immediate: true });
  onScopeDispose(resetResources);

  function onPayloadTab(tab: string): void { payloadTab.value = tab; }

  function onPayloadPreview(on: boolean): void {
    if (!on) { history.clear(); return; }
    const sid = syncSession();
    if (sid) void history.load(sid);
  }

  function refreshContext(sid = getSessionID()): void {
    const current = syncSession();
    if (!sid) return;
    for (const item of resources) item.invalidate(sid);
    if (sid !== current) return;
    loadVisibleTab(sid);
    void usage.load(sid);
    void macros.load(sid);
  }

  function openMacros(): void {
    const sid = syncSession();
    if (!sid) return;
    macrosActivated = true;
    void macros.load(sid);
  }

  function refreshMacros(sid = getSessionID()): void {
    if (!sid || sid !== syncSession() || !macrosActivated) return;
    macros.invalidate(sid);
    void macros.load(sid);
  }

  async function onAdvancedDone(): Promise<void> {
    const sid = getSessionID();
    if (!sid) return;
    refreshContext(sid);
    await reloadWindow();
  }

  return {
    payloadTab,
    historyWire: history.value, historyLoading: history.loading, historyError: history.error,
    stateTables: computed(() => state.value.value ?? EMPTY_TABLES), stateLoading: state.loading, stateError: state.error,
    tree: tree.value, treeLoading: tree.loading, treeError: tree.error,
    contextUsage: usage.value, contextUsageLoading: usage.loading, contextUsageError: usage.error,
    macroReport: macros.value, macrosLoading: macros.loading, macrosError: macros.error,
    resetContextRequests, onPayloadTab, onPayloadPreview, onAdvancedDone,
    refreshContext, openMacros, refreshMacros,
  };
}
