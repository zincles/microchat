// 会话消息窗口：取数、分页、摘要展开、回看缓存与悬停预取。
//
// App 只保留“会话状态机”（进哪条、发什么、流怎么走）；这里只回答一件事：
// **当前会话要显示哪一屏**。取数只按消息段拉（被摘要盖住的原文一个字节都不取），
// 摘要卡展开是另一条按需路径。口径与纯算法在 utils/chatrows.ts。
import { nextTick, reactive, ref, shallowRef, watch } from "vue";
import type { Ref } from "vue";
import type { DeletionPlan, Message, Summary } from "../api/types.ts";
import { atReadingTail, applyReadingPosition, captureReadingPosition, readingPaneVisible } from "../utils/readingPosition.ts";
import type { ReadingPosition } from "../utils/readingPosition.ts";
import {
  alignWindowFrom, computeSegments, prevWindowStart, runsToFetch, seededMissingRuns,
  toolSources, windowStart, type ChatSegment, type ChatSummary, type ChatSummaryEntry,
} from "../utils/chatrows.ts";
import { recallWindow, rememberWindow, type WindowSnapshot } from "../utils/windowcache.ts";
import type { AppRow } from "../types/app.ts";

interface WindowApi {
  listSummaries(id: string, captureRevision?: (revision: string | null) => void): Promise<Summary[]>;
  listMessagesLast(id: string, n: number, captureRevision?: (revision: string | null) => void): Promise<Message[]>;
  messageRanges(id: string, ranges: Array<[number, number]>, captureRevision?: (revision: string | null) => void): Promise<Message[]>;
  listMessagesRange(id: string, from: number, to: number): Promise<Message[]>;
}

export interface SessionWindowDeps {
  api: WindowApi;
  toast: (text: string, kind?: string) => void;
  getSessionID: () => string | null;
  getEpoch: () => number;
  isDraft: () => boolean;
  getLocalRev: () => number;
  pane: Readonly<Ref<HTMLElement | null>>;
  /** 后台对账前再问一次：等待期间人动过消息列吗？ */
  canReconcile?: () => boolean;
  onWindowLoaded?: () => void;
}

export interface SessionWindow {
  vueMessages: Ref<AppRow[]>;
  vueSegments: Ref<ChatSegment[]>;
  loadingSession: Ref<boolean>;
  loadingMore: Ref<boolean>;
  windowLimit: Ref<number>;
  windowFrom: Ref<number>;
  summaryMsgs: Map<string, ChatSummaryEntry>;
  summaryErrors: Map<string, string>;
  openSummaries: Set<string>;
  windowCache: Map<string, WindowSnapshot<AppRow, ChatSegment>>;
  toRow: (m: Message) => AppRow;
  fetchWindow: (id: string, opts?: { from?: number | null; limit?: number }) => Promise<WindowSnapshot<AppRow, ChatSegment>>;
  loadWindow: (opts?: { reset?: boolean; resume?: boolean; scroll?: boolean | "keep"; onlyIfUnchanged?: boolean; beforeApply?: Promise<void> }) => Promise<boolean>;
  restoreCachedWindow: (id: string) => boolean;
  hasHistoryRevision: (revision?: string) => boolean;
  applyMessageDeletion: (id: string, plan: DeletionPlan) => void;
  reloadWindow: (opts?: { scroll?: boolean; onlyIfUnchanged?: boolean }) => Promise<boolean>;
  reloadWindowKeepingScroll: (opts?: { onlyIfUnchanged?: boolean; beforeApply?: Promise<void> }) => Promise<boolean>;
  rememberReadingPosition: () => void;
  restoreReadingPosition: () => void;
  forgetReadingPosition: (id: string) => void;
  awayFromLatest: Readonly<Ref<boolean>>;
  hasNewReply: Readonly<Ref<boolean>>;
  onReadingScroll: () => void;
  jumpToLatest: () => void;
  resetReadingTail: () => void;
  noteNewReply: () => void;
  loadMore: () => Promise<void>;
  resetWindowRequests: () => void;
  prefetchSession: (id: string) => void;
  refreshSummaryMsgs: (id: string) => Promise<void>;
  onSummaryToggle: (id: string, open: boolean) => void;
}

const PREFETCH_MAX_ACTIVE = 3;
const PREFETCH_FRESH_MS = 30_000;

class HistoryRevisionConflict extends Error {
  constructor() { super("历史正在更新，请重试"); }
}

/** 库里的消息 → 消息列的一行（展示形状）。 */
export function toRow(m: Message): AppRow {
  return {
    who: m.role === "user" ? "你" : "助手",
    kind: m.kind || "chat",
    status: m.status || "done",
    run_id: m.run_id,
    tools_snapshot: m.tools_snapshot || [],
    tools: m.tools || [],
    sources: toolSources(m.tools),
    idx: m.idx,
    role: m.role,
    content: m.content,
    reasoning: m.reasoning,
    reasoningMs: m.reasoning_ms,
    durationMs: m.duration_ms ?? null,
    messageId: m.id,
    id: m.id,
    usage: m.usage ?? null,
  };
}

/** runsToFetch 的 Infinity 尾段 → 批量接口的 to=0。 */
function batchRanges(runs: Array<[number, number]>): Array<[number, number]> {
  return runs.map(([a, b]) => [a, b === Infinity ? 0 : b]);
}

function lastReplyID(rows: AppRow[]): string {
  return rows.findLast(row => row.role === "assistant" && row.messageId)?.messageId ?? "";
}

export function useSessionWindow({
  api, toast, getSessionID, getEpoch, getLocalRev, isDraft, pane, canReconcile, onWindowLoaded,
}: SessionWindowDeps): SessionWindow {
  const vueMessages = ref<AppRow[]>([]);
  const vueSegments = ref<ChatSegment[]>([]);
  const loadingSession = ref(true);
  const loadingMore = shallowRef(false);
  let pagingEpoch: number | null = null;
  const windowLimit = ref(5);
  const windowFrom = ref(1);
  const summaryMsgs = reactive<Map<string, ChatSummaryEntry>>(new Map());
  const summaryErrors = reactive(new Map<string, string>());
  const summaryRequests = new Map<string, symbol>();
  const openSummaries = new Set<string>();
  const windowCache = new Map<string, WindowSnapshot<AppRow, ChatSegment>>();
  const tailInflight = new Map<string, {
    promise: Promise<WindowSnapshot<AppRow, ChatSegment>>;
    epoch: number | null;
    localRev: number;
  }>();
  const prefetching = new Map<string, symbol>();
  const prefetchedAt = new Map<string, number>();
  let prefetchActive = 0;
  // 文本窗口按 LRU 淘汰；轻量书签另存，旧窗口没命中时仍能从读过的那一页取数。
  const bookmarks = new Map<string, { position: ReadingPosition; windowFrom: number; replyID: string; hasNewReply: boolean }>();
  let restoringEpoch: number | null = null;
  let forgottenEpoch: number | null = null;
  const awayFromLatest = shallowRef(false);
  const hasNewReply = shallowRef(false);
  let lastScrollTop = 0;

  let loadedHistory: {
    snapshot: WindowSnapshot<AppRow, ChatSegment>;
    sid: string;
    epoch: number;
    localRev: number;
  } | undefined;
  let loadSequence = 0;
  let lastAppliedLoad = 0;
  let lastDeletion: { localRev: number } | undefined;

  function trackHistory(sid: string, snapshot: WindowSnapshot<AppRow, ChatSegment>): void {
    loadedHistory = { snapshot, sid, epoch: getEpoch(), localRev: getLocalRev() };
  }

  function currentHistory(): WindowSnapshot<AppRow, ChatSegment> | undefined {
    if (loadedHistory?.sid === getSessionID() && loadedHistory.epoch === getEpoch() && loadedHistory.localRev === getLocalRev()) {
      return loadedHistory.snapshot;
    }
  }

  function resetWindowRequests(): void {
    loadedHistory = undefined;
    lastAppliedLoad = ++loadSequence;
    pagingEpoch = null;
    loadingMore.value = false;
    summaryErrors.clear();
    summaryRequests.clear();
  }

  function invalidatePrefetch(id: string): void {
    prefetching.delete(id);
    prefetchedAt.delete(id);
    for (const key of tailInflight.keys()) {
      if (key.startsWith(`${id}:`)) tailInflight.delete(key);
    }
  }

  function applyMessageDeletion(id: string, plan: DeletionPlan): void {
    windowCache.delete(id);
    invalidatePrefetch(id);
    if (id !== getSessionID()) return;

    lastDeletion = { localRev: getLocalRev() };
    loadedHistory = undefined;
    const cut = vueMessages.value.find(row => row.messageId === plan.deleted_message_ids[0])?.idx;
    const messages = new Set(plan.deleted_message_ids);
    const summaries = new Set(plan.deleted_summary_ids);
    vueMessages.value = vueMessages.value.filter(row => !row.messageId || !messages.has(row.messageId));
    vueSegments.value = vueSegments.value.filter(seg => seg.kind === "summary"
      ? !summaries.has(seg.id)
      : cut == null || seg.idx < cut);
    for (const summary of summaries) {
      summaryMsgs.delete(summary);
      summaryErrors.delete(summary);
      summaryRequests.delete(summary);
      openSummaries.delete(summary);
    }
  }

  function syncTail(el: HTMLElement): void {
    lastScrollTop = el.scrollTop;
    awayFromLatest.value = !atReadingTail(el);
    if (!awayFromLatest.value) hasNewReply.value = false;
  }

  function moveTo(el: HTMLElement | null, position: ReadingPosition): void {
    if (!readingPaneVisible(el)) return;
    applyReadingPosition(el, position);
    syncTail(el);
  }

  function resetReadingTail(): void {
    awayFromLatest.value = false;
    hasNewReply.value = false;
    lastScrollTop = 0;
  }

  function measurePane(): HTMLElement | null {
    const el = pane.value;
    return !loadingSession.value && restoringEpoch !== getEpoch() && readingPaneVisible(el) ? el : null;
  }

  function sampleScroll(el: HTMLElement): void {
    // 自己写的 scrollTop 也会触发 scroll；后续内容增长不能把这一拍误判成向上翻。
    if (el.scrollTop === lastScrollTop) return;
    if (awayFromLatest.value || el.scrollTop < lastScrollTop) syncTail(el);
    else lastScrollTop = el.scrollTop;
  }

  function onReadingScroll(): void {
    const el = measurePane();
    if (el) sampleScroll(el);
  }

  function jumpToLatest(): void {
    moveTo(pane.value, { kind: "bottom" });
  }

  function noteNewReply(): void {
    onReadingScroll();
    if (awayFromLatest.value) hasNewReply.value = true;
  }

  function hasHistoryRevision(revision?: string): boolean {
    return Boolean(revision && revision === currentHistory()?.historyRevision);
  }

  function restoreCachedWindow(id: string): boolean {
    if (!id || id !== getSessionID()) return false;
    const snapshot = recallWindow(windowCache, id);
    if (!snapshot) return false;
    lastAppliedLoad = ++loadSequence;
    invalidatePrefetch(id);
    vueMessages.value = snapshot.rows.map(row => ({ ...row }));
    vueSegments.value = snapshot.segments;
    windowFrom.value = snapshot.windowFrom;
    trackHistory(id, snapshot);
    return true;
  }

  watch(pane, (el, _old, onCleanup) => {
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => {
      if (measurePane() !== el) return;
      sampleScroll(el);
      // 正文换行、图片加载、输入栏长高及键盘缩窗都走同一条路，不跟每个流式字符抢布局。
      if (!awayFromLatest.value) {
        if (el.scrollHeight - el.clientHeight - el.scrollTop > 1) jumpToLatest();
      } else if (atReadingTail(el)) syncTail(el);
    });
    observer.observe(el);
    if (el.firstElementChild) observer.observe(el.firstElementChild, { box: "border-box" });
    onCleanup(() => observer.disconnect());
  }, { flush: "post" });

  function rememberReadingPosition(): void {
    const sid = getSessionID();
    if (!sid || loadingSession.value || restoringEpoch === getEpoch() || forgottenEpoch === getEpoch()) return;
    const position = captureReadingPosition(pane.value);
    if (position) bookmarks.set(sid, {
      position, windowFrom: windowFrom.value, replyID: lastReplyID(vueMessages.value), hasNewReply: hasNewReply.value,
    });
  }

  function restoreReadingPosition(): void {
    const sid = getSessionID();
    const my = getEpoch();
    if (!sid || loadingSession.value) return;
    restoringEpoch = my;
    void nextTick(() => {
      if (my !== getEpoch() || sid !== getSessionID()) return;
      const saved = bookmarks.get(sid);
      moveTo(pane.value, saved?.position ?? { kind: "bottom" });
      if (saved && (saved.hasNewReply || lastReplyID(vueMessages.value) > saved.replyID) && awayFromLatest.value) {
        hasNewReply.value = true;
      }
      restoringEpoch = null;
    });
  }

  function forgetReadingPosition(id: string): void {
    bookmarks.delete(id);
    // 删除成功后仍可能在等左栏刷新；离开前不要把刚删的书签再存回去。
    if (id === getSessionID()) forgottenEpoch = getEpoch();
  }

  function resumeFrom(id: string): number | null {
    const saved = bookmarks.get(id);
    return saved && saved.position.kind !== "bottom" ? saved.windowFrom : null;
  }

  async function readWindow(id: string, { from, limit }: { from: number | null; limit: number }): Promise<WindowSnapshot<AppRow, ChatSegment>> {
    const revisions: Array<string | null> = [null, null, null];
    const capture = (index: number) => (revision: string | null) => { revisions[index] = revision; };
    const [sums, recent] = await Promise.all([
      api.listSummaries(id, capture(0)),
      // 总数与“窗口可能正好要的那几条”一起拿：`?last=N` 的末条 idx 就是总数。
      api.listMessagesLast(id, limit, capture(1)),
    ]);
    // 同一次取数须全有且一致，或全无以兼容旧服务；部分缺头也无法证明是同一份历史。
    const historyRevision = revisions[0] || undefined;
    if ((revisions[1] || undefined) !== historyRevision) throw new HistoryRevisionConflict();
    const total = recent.length ? (recent[recent.length - 1].idx ?? 0) : 0;
    const segments = computeSegments(total, sums.map((s) => ({ ...s })) as ChatSummary[]);
    const start = from === null ? windowStart(segments, limit) : alignWindowFrom(segments, from, limit);
    const runs = runsToFetch(segments, start, Infinity);
    const missing = seededMissingRuns(runs, recent.map((m) => ({ idx: m.idx ?? 0 })));
    const rest = missing.length ? await api.messageRanges(id, batchRanges(missing), capture(2)) : [];
    if (missing.length && (revisions[2] || undefined) !== historyRevision) throw new HistoryRevisionConflict();
    return {
      rows: [...recent, ...rest].sort((x, y) => (x.idx ?? 0) - (y.idx ?? 0)).map(toRow),
      segments,
      windowFrom: start,
      ...(historyRevision ? { historyRevision } : {}),
    };
  }

  async function fetchWindowNow(id: string, options: { from: number | null; limit: number }): Promise<WindowSnapshot<AppRow, ChatSegment>> {
    try {
      return await readWindow(id, options);
    } catch (err) {
      if (!(err instanceof HistoryRevisionConflict)) throw err;
      return readWindow(id, options);
    }
  }

  function fetchWindow(id: string, { from = null, limit = windowLimit.value }: { from?: number | null; limit?: number } = {}): Promise<WindowSnapshot<AppRow, ChatSegment>> {
    if (from !== null) return fetchWindowNow(id, { from, limit });
    const key = `${id}:${limit}`;
    const hit = tailInflight.get(key);
    const epoch = id === getSessionID() ? getEpoch() : null;
    const localRev = getLocalRev();
    if (hit && (hit.epoch === null || hit.epoch === epoch) && hit.localRev === localRev) return hit.promise;
    const promise = fetchWindowNow(id, { from, limit }).finally(() => {
      if (tailInflight.get(key)?.promise === promise) tailInflight.delete(key);
    });
    tailInflight.set(key, { promise, epoch, localRev });
    return promise;
  }

  async function refreshSummaryMsgs(id: string, foreground = true): Promise<void> {
    const seg = vueSegments.value.find((x): x is Extract<ChatSegment, { kind: "summary" }> => x.kind === "summary" && x.id === id);
    const sid = getSessionID();
    if (!seg || !sid) { summaryMsgs.delete(id); return; }
    const my = getEpoch();
    const request = Symbol();
    summaryRequests.set(id, request);
    const current = () => my === getEpoch() && summaryRequests.get(id) === request;
    if (foreground) {
      summaryErrors.delete(id);
      summaryMsgs.set(id, { state: "loading", rows: null });
    }
    try {
      const msgs = await api.listMessagesRange(sid, seg.b, seg.e);
      if (!current()) return;
      summaryErrors.delete(id);
      summaryMsgs.set(id, {
        state: "ready",
        rows: msgs.sort((x, y) => (x.idx ?? 0) - (y.idx ?? 0)).map((m) => ({
          kind: "msg" as const, key: m.id, msg: toRow(m), displayIdx: m.idx ?? null,
        })),
      });
    } catch (err: unknown) {
      if (!current()) return;
      const message = `未压缩文本拉取失败：${err instanceof Error ? err.message : String(err)}`;
      if (foreground || !summaryMsgs.get(id)?.rows) {
        summaryMsgs.delete(id);
        summaryErrors.set(id, message);
      }
      if (openSummaries.has(id)) toast(message, "error");
    } finally {
      if (current()) summaryRequests.delete(id);
    }
  }

  function onSummaryToggle(id: string, open: boolean): void {
    if (!open) { openSummaries.delete(id); return; }
    openSummaries.add(id);
    void refreshSummaryMsgs(id);
  }

  function displayArchive(rows: AppRow[], keepLive: boolean): AppRow[] {
    // 已归档行和显示行分开，避免编辑、原地重新生成等操作改写缓存的快照。
    if (!keepLive) return rows.map(row => ({ ...row }));
    const live = new Map<string, AppRow>();
    const synthetic: AppRow[] = [];
    for (const row of vueMessages.value) {
      if (!row.messageId) synthetic.push(row);
      else if (row.stream) live.set(row.messageId, row);
    }
    const display = rows.map(row => {
      const id = row.messageId;
      if (!id) return { ...row };
      const active = live.get(id);
      if (!active) return { ...row };
      live.delete(id);
      return active;
    });
    return [...display, ...live.values(), ...synthetic];
  }

  function applySnapshot(sid: string, snap: WindowSnapshot<AppRow, ChatSegment>, rows: AppRow[], replaceSegments: boolean): void {
    invalidatePrefetch(sid);
    if (replaceSegments) vueSegments.value = snap.segments;
    windowFrom.value = snap.windowFrom;
    vueMessages.value = rows;
    trackHistory(sid, snap);
    rememberWindow(windowCache, sid, snap);
    if (!replaceSegments) return;
    const alive = new Set(snap.segments.filter((seg) => seg.kind === "summary").map((seg) => seg.id));
    for (const key of [...summaryMsgs.keys()]) if (!alive.has(key)) summaryMsgs.delete(key);
    for (const key of summaryErrors.keys()) if (!alive.has(key)) summaryErrors.delete(key);
    for (const key of [...summaryRequests.keys()]) if (!alive.has(key)) summaryRequests.delete(key);
    for (const id of openSummaries) if (alive.has(id)) void refreshSummaryMsgs(id, false);
    onWindowLoaded?.();
  }

  async function loadWindow({ reset = false, resume = false, scroll = true, onlyIfUnchanged = false, beforeApply }: {
    reset?: boolean; resume?: boolean; scroll?: boolean | "keep"; onlyIfUnchanged?: boolean; beforeApply?: Promise<void>;
  } = {}, retry = true): Promise<boolean> {
    const sid = getSessionID();
    const my = getEpoch();
    const rev = getLocalRev();
    const deletion = lastDeletion;
    if (!sid) return false;
    const request = ++loadSequence;
    const previousFrom = windowFrom.value;
    let snap: WindowSnapshot<AppRow, ChatSegment>;
    try {
      snap = await fetchWindow(sid, {
        from: resume ? resumeFrom(sid) : reset ? null : previousFrom,
        limit: windowLimit.value,
      });
    } catch (err) {
      if (my !== getEpoch() || sid !== getSessionID() || request <= lastAppliedLoad || rev !== getLocalRev() || deletion !== lastDeletion) return false;
      if (!(err instanceof HistoryRevisionConflict)) throw err;
      if (!onlyIfUnchanged) toast(`加载历史失败：${err.message}`, "error");
      return false;
    }
    if (beforeApply) await beforeApply;
    if (my !== getEpoch() || sid !== getSessionID()) return false;
    if (request <= lastAppliedLoad) {
      // 别的请求先更新了历史时，生成收尾仍须在显字结束后用新快照替换流式行。
      if (retry && !onlyIfUnchanged && beforeApply && rev === getLocalRev()) return loadWindow({ scroll, beforeApply }, false);
      return false;
    }
    if (deletion !== lastDeletion) {
      // 必须刷新的调用重新取数；若已发起新轮，就由新轮收尾对齐历史。
      if (!retry || onlyIfUnchanged || lastDeletion?.localRev !== getLocalRev() || !(canReconcile?.() ?? true)) return false;
      return loadWindow({ reset, resume, scroll, beforeApply }, false);
    }
    if (rev !== getLocalRev()) return false;
    if (previousFrom !== windowFrom.value) {
      // 后台刷新可以让位；生成收尾必须按已经扩大了的窗口重新取，不能留下合成消息。
      return retry && !onlyIfUnchanged && scroll === "keep" && loadWindow({ scroll, beforeApply }, false);
    }
    if (onlyIfUnchanged && !(canReconcile?.() ?? true)) return false;
    // 等网络期间可能已经翻页或滚到另一条消息；只取落屏这一刻的锚，不把人拉回请求发起处。
    const position = scroll === "keep" ? captureReadingPosition(pane.value) : null;
    const newReply = scroll === "keep" && lastReplyID(snap.rows) > lastReplyID(vueMessages.value);
    lastAppliedLoad = request;
    const keepLive = !beforeApply && vueMessages.value.some(row => row.stream);
    applySnapshot(sid, snap, displayArchive(snap.rows, keepLive), true);
    if (position || scroll === true) {
      await nextTick();
      if (my !== getEpoch() || sid !== getSessionID() || request !== lastAppliedLoad || windowFrom.value !== snap.windowFrom) return false;
      moveTo(pane.value, position ?? { kind: "bottom" });
    }
    if (newReply) noteNewReply();
    return true;
  }

  async function reloadWindow(opts: { scroll?: boolean; onlyIfUnchanged?: boolean } = {}): Promise<boolean> {
    return loadWindow({ reset: false, ...opts });
  }

  async function reloadWindowKeepingScroll({ onlyIfUnchanged = false, beforeApply }: { onlyIfUnchanged?: boolean; beforeApply?: Promise<void> } = {}): Promise<boolean> {
    return loadWindow({ scroll: "keep", onlyIfUnchanged, beforeApply });
  }

  function prefetchSession(id: string): void {
    if (!id || id === getSessionID() || isDraft()) return;
    if (windowCache.has(id) || prefetching.has(id)) return;
    if (Date.now() - (prefetchedAt.get(id) ?? 0) < PREFETCH_FRESH_MS) return;
    if (prefetchActive >= PREFETCH_MAX_ACTIVE) return;
    // 老窗口已被淘汰：尾页预取既缺锚也可能压掉翻过的页；只有真切回来才拉这一大片历史。
    if (resumeFrom(id) !== null) return;
    prefetchActive++;
    const request = Symbol();
    prefetching.set(id, request);
    fetchWindow(id).then((snap) => {
      if (prefetching.get(id) !== request || id === getSessionID()) return;
      if (!windowCache.has(id)) rememberWindow(windowCache, id, snap);
      prefetchedAt.set(id, Date.now());
    }).catch(() => {}).finally(() => {
      prefetchActive--;
      if (prefetching.get(id) === request) prefetching.delete(id);
    });
  }

  async function loadMore(): Promise<void> {
    const my = getEpoch();
    if (pagingEpoch === my) return;
    pagingEpoch = my;
    try {
      await loadOlderWindow();
    } catch (err: unknown) {
      if (my === getEpoch()) toast(`加载更多失败：${err instanceof Error ? err.message : String(err)}`, "error");
    } finally {
      if (pagingEpoch === my) {
        pagingEpoch = null;
        loadingMore.value = false;
      }
    }
  }

  async function loadOlderWindow(retry = true): Promise<void> {
    const sid = getSessionID();
    const my = getEpoch();
    const localRev = getLocalRev();
    const deletion = lastDeletion;
    const previousHistory = loadedHistory;
    const base = currentHistory();
    const from = windowFrom.value;
    const segments = vueSegments.value;
    const older = prevWindowStart(segments, from, windowLimit.value);
    if (!sid || older >= from) return;
    const runs = runsToFetch(segments, older, from - 1);
    const current = () => my === getEpoch() && sid === getSessionID() && localRev === getLocalRev() && deletion === lastDeletion;
    const sameWindow = () => from === windowFrom.value && segments === vueSegments.value && previousHistory === loadedHistory;
    let pageRevision: string | null = null;
    let replacement: WindowSnapshot<AppRow, ChatSegment> | undefined;
    let got: Message[] = [];
    if (runs.length || !base) loadingMore.value = true;
    try {
      if (base && runs.length) {
        got = await api.messageRanges(sid, batchRanges(runs), (revision) => { pageRevision = revision; });
      }
      if (!current()) return;
      if (sameWindow() && (!base || (runs.length && (pageRevision || undefined) !== base.historyRevision))) {
        // 分页与当前窗口的版本不同（含单边缺头），从更早的起点重取整窗，绝不直接拼接。
        replacement = await fetchWindow(sid, { from: older });
      }
    } catch (err) {
      if (current() && sameWindow()) throw err;
      return;
    }
    if (!current()) return;
    if (!sameWindow()) {
      if (retry && from === windowFrom.value) await loadOlderWindow(false);
      return;
    }
    const el = pane.value;
    const position = captureReadingPosition(el);
    const beforeH = el?.scrollHeight ?? 0;
    const beforeTop = el?.scrollTop ?? 0;
    let newReply = false;
    if (replacement) {
      newReply = lastReplyID(replacement.rows) > lastReplyID(vueMessages.value);
      applySnapshot(sid, replacement, displayArchive(replacement.rows, true), true);
    } else if (base) {
      const page = got.sort((x, y) => (x.idx ?? 0) - (y.idx ?? 0)).map(toRow);
      const snap = { ...base, rows: [...page, ...base.rows], windowFrom: older };
      applySnapshot(sid, snap, [...page.map(row => ({ ...row })), ...vueMessages.value], false);
    }
    const applied = loadedHistory;
    await nextTick();
    if (position && el && current() && applied === loadedHistory && el === pane.value) {
      // 翻页要把新内容加在视口上方，即使原来离底部只差几十像素也不应吸到底。
      const top = beforeTop + el.scrollHeight - beforeH;
      // 新页可能并进同一条回复，换掉组首的锚；找不到它时仍按新增高度补偿。
      moveTo(el, position.kind === "row" ? { ...position, top } : { kind: "offset", top });
    }
    if (newReply && current() && applied === loadedHistory) noteNewReply();
  }

  return {
    vueMessages, vueSegments, loadingSession, loadingMore, windowLimit, windowFrom, summaryMsgs, summaryErrors, openSummaries, windowCache,
    toRow, fetchWindow, loadWindow, reloadWindow, reloadWindowKeepingScroll, loadMore, resetWindowRequests, prefetchSession,
    restoreCachedWindow, hasHistoryRevision, applyMessageDeletion,
    rememberReadingPosition, restoreReadingPosition, forgetReadingPosition,
    awayFromLatest, hasNewReply, onReadingScroll, jumpToLatest, resetReadingTail, noteNewReply,
    refreshSummaryMsgs, onSummaryToggle,
  };
}
