// 一轮生成的流：发送受理、SSE 优先、HTTP 轮询回退、游标合并与 step 切换。
//
// 组件化边界：这里只管“流怎么走完”，落库后的界面刷新交给 App 的 onTurnFinished
//（消息列/状态/占用/任务/预演各自都在 App 的域里）。增量的合并规则仍在 api/client.ts，
// 这里只负责把 status 与 slice 喂给打字机。
import { computed, onScopeDispose, reactive, shallowRef, type Ref } from "vue";
import type { Accepted, Message, StreamCursor, StreamSlice, TurnPoll, TurnStatus } from "../api/types.ts";
import type { AppRow } from "../types/app.ts";
import { mergeStreamSlice } from "../api/client.ts";
import { toRow } from "./useSessionWindow.ts";
import type { DraftReceipt } from "../utils/sessionDrafts.ts";

interface TurnApi {
  listMessagesLast(id: string, n: number): Promise<Message[]>;
  turnPoll(id: string, from: number, thinkFrom: number, signal: AbortSignal): Promise<TurnPoll>;
  turnEventsUrl(id: string, from: number, thinkFrom: number): string;
}

type TurnIdentity = Pick<TurnStatus, "message_id" | "run_id">;

interface Submission {
  request: () => Promise<Accepted>;
  text?: string;
  receipt?: DraftReceipt;
  replace?: AppRow;
}

interface TurnObservation {
  sid: string;
  epoch: number;
  abort: AbortController;
}

export interface TurnStreamDeps {
  api: TurnApi;
  getSessionID: () => string | null;
  getComposerKey: () => string;
  canSubmit: () => boolean;
  getEpoch: () => number;
  vueMessages: Ref<AppRow[]>;
  vueStream: Ref<{ id: string | null; text: string; reasoning: string }>;
  addMessage: (who: string, text: string, cls: string) => AppRow;
  settleOptimisticUser: (row: AppRow, user?: import("../api/types.ts").Message | null) => void;
  dropOptimistic: (row: AppRow) => void;
  tmpKey: () => string;
  resetTypewriter: () => void;
  setStreamTarget: (text: string, reasoning: string) => void;
  refreshStatusline: (phase: string, elapsedMs?: number | null) => void;
  refreshTasks: () => void;
  bumpLocalRev: () => void;
  onAccepted: () => void;
  onObserve: () => void;
  onDisplaced: (sid: string) => void;
  onTurnFinished: (sid: string, st: TurnStatus) => Promise<void>;
}

export function useTurnStream({
  api, getSessionID, getComposerKey, getEpoch, canSubmit, vueMessages, vueStream, addMessage,
  settleOptimisticUser, dropOptimistic, tmpKey, resetTypewriter, setStreamTarget, refreshStatusline,
  refreshTasks, bumpLocalRev, onAccepted, onObserve, onDisplaced, onTurnFinished,
}: TurnStreamDeps) {
  // 受理归原输入框，SSE/HTTP 订阅只归当前一次进入。切会话不取消已提交的服务端任务。
  const pending = reactive(new Set<string>());
  const observation = shallowRef<TurnObservation | null>(null);
  let disposed = false;
  const submitting = computed(() => pending.has(getComposerKey()));
  const turnRunning = computed(() => observation.value !== null && observation.value.sid === getSessionID());

  function resetTurnView(): void {
    observation.value?.abort.abort();
    observation.value = null;
  }
  onScopeDispose(() => { disposed = true; resetTurnView(); }, true);

  function owns(turn: TurnObservation): boolean {
    return observation.value === turn && turn.epoch === getEpoch() && turn.sid === getSessionID();
  }

  function matchesTurn(expected: TurnIdentity, status: TurnStatus): boolean {
    return !(expected.message_id && status.message_id && expected.message_id !== status.message_id)
      && !(expected.run_id && status.run_id && expected.run_id !== status.run_id);
  }

  // NextStep 只在前一步的消息和工具结果提交之后发出。只在换步时补读这些真记录，
  // 避免短于 SSE 节拍的搜索悄悄消失，也不把一次模型调用误报成一次工具调用。
  async function readCommittedSteps(turn: TurnObservation, st: TurnStatus, live: AppRow): Promise<void> {
    const { run_id: run, step } = st;
    if (!run || !step || step < 2) return;
    let recent: Message[];
    try { recent = await api.listMessagesLast(turn.sid, step); }
    catch { return; } // 网络中断时留着已经见到的片段，最终仍会从归档对齐。
    if (!owns(turn) || live.step !== step || !live.stream || !vueMessages.value.includes(live)) return;
    const steps = recent.filter(m => m.role === "assistant" && m.run_id === run && m.id !== st.message_id);
    if (steps.length !== step - 1) return; // 查询期间上游又走了一步，下一步的快照才有完整前缀。
    const ids = new Set(steps.map(m => m.id));
    const kept = vueMessages.value.filter(m => m === live || !(m.role === "assistant" && m.run_id === run && (!m.messageId || ids.has(m.messageId))));
    kept.splice(kept.indexOf(live), 0, ...steps.map(toRow));
    vueMessages.value = kept;
  }

  function advanceLiveStep(turn: TurnObservation, st: TurnStatus, row: AppRow): boolean {
    if (st.run_id) row.run_id = st.run_id;
    const step = st.step;
    if (!step || (row.step ?? 0) >= step) return false;
    const previous = vueStream.value;
    const at = vueMessages.value.indexOf(row);
    if (at >= 0 && row.step && (previous.text || previous.reasoning || row.tool || row.tools?.length || row.sources?.length)) {
      vueMessages.value.splice(at, 0, { id: tmpKey(), who: "助手", role: "assistant", kind: "tool_run",
        run_id: row.run_id, step: row.step, content: previous.text, reasoning: previous.reasoning,
        tool: row.tool, tools: row.tools, sources: row.sources });
    }
    row.step = step;
    row.kind = "chat";
    row.reasoning = "";
    row.sources = [];
    row.tool = null;
    row.tools = undefined;
    vueStream.value = { id: previous.id, text: "", reasoning: "" };
    resetTypewriter();
    void readCommittedSteps(turn, st, row);
    return true;
  }

  function applyTurnStream(st: TurnStatus, slice: StreamSlice, cur: StreamCursor, row: AppRow): boolean {
    const merged = mergeStreamSlice(vueStream.value, cur, slice);
    if (merged.gap) return false;
    row.tool = st.tool ?? null;
    row.sources = st.sources ?? [];
    row.tools = st.tools;
    if (row.tool || row.sources.length || row.tools?.length) row.kind = "tool_run";
    cur.from = merged.cur.from;
    cur.thinkFrom = merged.cur.thinkFrom;
    vueStream.value.text = merged.text;
    vueStream.value.reasoning = merged.reasoning;
    setStreamTarget(merged.text, merged.reasoning);
    row.reasoning = merged.reasoning;
    refreshStatusline(st.phase, st.elapsed_ms);
    return true;
  }

  async function pollTurnEvents(turn: TurnObservation, expected: TurnIdentity, row: AppRow, cur: StreamCursor): Promise<TurnStatus | null | undefined> {
    const source = new EventSource(api.turnEventsUrl(turn.sid, cur.from, cur.thinkFrom));
    const { signal } = turn.abort;
    let watchdog: ReturnType<typeof setTimeout> | undefined;
    let onAbort: (() => void) | undefined;
    try {
      return await new Promise((resolve) => {
        onAbort = () => resolve(null);
        signal.addEventListener("abort", onAbort, { once: true });
        const allowReconnect = () => {
          watchdog ??= setTimeout(() => resolve(undefined), 8000);
        };
        allowReconnect();
        source.onmessage = (event) => {
          if (!owns(turn)) { resolve(null); return; }
          let poll: TurnPoll;
          try { poll = JSON.parse(event.data) as TurnPoll; } catch { return; }
          const { status: st, slice } = poll;
          if (!st || !slice) return;
          clearTimeout(watchdog);
          watchdog = undefined;
          if (!matchesTurn(expected, st)) { resolve(null); return; }
          if (st.step && row.step && st.step < row.step) return;
          if (advanceLiveStep(turn, st, row)) cur.from = cur.thinkFrom = 0;
          const applied = applyTurnStream(st, slice, cur, row);
          if (st.phase === "idle" || st.phase === "error") resolve(st);
          // 浏览器的事件 ID 可能已经越过本地游标，缺口从实际消费的位置补读。
          else if (!applied) resolve(undefined);
        };
        source.onerror = () => {
          if (source.readyState === EventSource.CLOSED) resolve(undefined);
          else allowReconnect();
        };
      });
    } finally {
      if (onAbort) signal.removeEventListener("abort", onAbort);
      clearTimeout(watchdog);
      source.close();
    }
  }

  async function pollTurnHTTP(turn: TurnObservation, expected: TurnIdentity, row: AppRow, cur: StreamCursor): Promise<TurnStatus | null> {
    let misses = 0;
    let delay = 200;
    for (;;) {
      await new Promise((r) => setTimeout(r, delay));
      if (!owns(turn)) return null;
      let poll: TurnPoll;
      const requestAt = performance.now();
      try {
        poll = await api.turnPoll(turn.sid, cur.from, cur.thinkFrom, turn.abort.signal);
        misses = 0;
      } catch (err: unknown) {
        if (!owns(turn)) return null;
        if (++misses > 10) throw err;
        delay = 200;
        continue;
      }
      delay = Math.max(80, 300 - (performance.now() - requestAt));
      if (!owns(turn) || !matchesTurn(expected, poll.status)) return null;
      const st = poll.status;
      if (st.step && row.step && st.step < row.step) continue;
      if (advanceLiveStep(turn, st, row)) {
        const fromPrevious = cur.from !== 0 || cur.thinkFrom !== 0;
        cur.from = cur.thinkFrom = 0;
        // HTTP 的这一拍是按旧游标取的；不要把新步的半截尾巴当成全文。
        if (fromPrevious && (st.phase === "pending" || st.phase === "streaming")) continue;
      }
      applyTurnStream(st, poll.slice, cur, row);
      if (st.phase === "idle" || st.phase === "error") return st;
    }
  }

  async function pollTurn(sid: string, expected: TurnIdentity, existing?: AppRow): Promise<void> {
    if (disposed || sid !== getSessionID() || submitting.value || (observation.value && owns(observation.value))) return;
    resetTurnView();
    const turn: TurnObservation = { sid, epoch: getEpoch(), abort: new AbortController() };
    observation.value = turn;
    onObserve();

    // 重连沿用同一气泡。起标题期间正文可能已经入库，此时只等待终态。
    const existingLive = vueStream.value.id === expected.message_id ? vueMessages.value.find(row => row.stream) : undefined;
    const m = existing ?? existingLive ?? reactive<AppRow>({ who: "助手", role: "assistant", content: "", id: tmpKey() });
    if (!existing && !existingLive) vueMessages.value = vueMessages.value.filter(row => !row.stream);
    if (expected.run_id) m.run_id = expected.run_id;
    m.stream = true;
    m.phase = "waiting";
    m.step = undefined;
    m.tool = null;
    m.tools = undefined;
    m.sources = [];
    if (!vueMessages.value.includes(m) && !vueMessages.value.some(row => row.messageId === expected.message_id && row.messageId)) {
      vueMessages.value.push(m);
    }
    vueStream.value = { id: expected.message_id ?? null, text: "", reasoning: "" };
    resetTypewriter();
    refreshStatusline("pending");
    const cur: StreamCursor = { from: 0, thinkFrom: 0 };
    let displaced = false;
    try {
      const events = typeof EventSource === "function" ? await pollTurnEvents(turn, expected, m, cur).catch(() => undefined) : undefined;
      if (!owns(turn)) return;
      const finalStatus = events === undefined ? await pollTurnHTTP(turn, expected, m, cur) : events;
      if (!owns(turn)) return;
      if (finalStatus) await onTurnFinished(sid, finalStatus);
      else displaced = true;
    } finally {
      if (observation.value === turn) resetTurnView();
      if (displaced) onDisplaced(sid);
    }
  }

  async function submit({ request, text, receipt, replace }: Submission): Promise<void> {
    if (submitting.value || turnRunning.value || !canSubmit()) {
      receipt?.reject();
      return;
    }
    const key = getComposerKey();
    const epoch = getEpoch();
    pending.add(key);
    const user = text ? addMessage("你", text, "user") : null;
    const live = replace
      ? reactive<AppRow>({ id: replace.id, who: replace.who, role: "assistant", messageId: replace.messageId, idx: replace.idx, content: "" })
      : addMessage("助手", "", "assistant");
    if (replace) vueMessages.value.splice(vueMessages.value.indexOf(replace), 1, live);
    live.stream = true;
    live.phase = "sending";
    bumpLocalRev();

    let accepted: Accepted;
    try {
      accepted = await request();
    } catch (err) {
      const at = vueMessages.value.indexOf(live);
      if (replace && at >= 0) vueMessages.value.splice(at, 1, replace);
      else dropOptimistic(live);
      if (user) dropOptimistic(user);
      receipt?.reject();
      throw err;
    } finally {
      pending.delete(key);
    }
    receipt?.accept();
    if (disposed) return;
    refreshTasks();
    if (key !== getComposerKey()) return;
    const sid = getSessionID();
    if (!sid) return;
    if (epoch !== getEpoch()) { onDisplaced(sid); return; }
    if (user) settleOptimisticUser(user, accepted.user);
    bumpLocalRev();
    onAccepted();
    await pollTurn(sid, accepted.turn, live);
  }

  return { submit, submitting, turnRunning, pollTurn, resetTurnView };
}
