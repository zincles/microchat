import assert from "node:assert/strict";
import test, { type TestContext } from "node:test";
import { setImmediate } from "node:timers/promises";
import { effectScope, nextTick, shallowRef, watch } from "vue";
import { useSessionWindow, type SessionWindowDeps } from "../src/composables/useSessionWindow.ts";
import type { Message, Summary } from "../src/api/types.ts";
import { buildChatRows } from "../src/utils/chatrows.ts";
import { applyReadingPosition, captureReadingPosition } from "../src/utils/readingPosition.ts";
import { recallWindow } from "../src/utils/windowcache.ts";

// Node 没有布局引擎。给出行在内容中的位置，视口坐标随 scrollTop 变化，与浏览器一致。
class Pane {
  scrollTop = 0;
  clientHeight = 180;
  get offsetHeight() { return this.clientHeight; }
  clientWidth = 400;
  scrollHeight = 1000;
  visible = true;
  rows: Array<[string, number, number]> = [];
  scale = 1;
  getBoundingClientRect() {
    const height = this.offsetHeight * this.scale;
    return { top: 30, bottom: 30 + height, height };
  }
  checkVisibility() { return this.visible; }
  querySelectorAll(selector: string) {
    assert.equal(selector, "[data-reading-key]");
    return this.rows.map(([key, start, height]) => ({
      dataset: { readingKey: key },
      getBoundingClientRect: () => ({
        top: 30 + (start - this.scrollTop) * this.scale,
        bottom: 30 + (start + height - this.scrollTop) * this.scale,
        height: height * this.scale,
      }),
    }));
  }
  get element(): HTMLElement { return this as unknown as HTMLElement; }
}

test("阅读锚保留首个可见行及行内偏移；锚消失时钳住像素位置，贴底时追到底", () => {
  const p = new Pane();
  p.scrollTop = 220;
  p.rows = [["old", 0, 200], ["sum-id", 200, 260], ["next", 460, 100]];
  p.scale = 0.8;
  const saved = captureReadingPosition(p.element)!;
  assert.deepEqual(saved, { kind: "row", key: "sum-id", offset: -20, top: 220 });
  p.rows = [["new", 0, 345], ["sum-id", 345, 260]];
  p.scale = 0.5;
  applyReadingPosition(p.element, saved);
  assert.equal(p.scrollTop, 365);
  p.rows = [];
  p.scrollHeight = 250;
  applyReadingPosition(p.element, saved);
  assert.equal(p.scrollTop, 70);
  const bottom = captureReadingPosition(p.element)!;
  p.scrollHeight = 640;
  applyReadingPosition(p.element, bottom);
  assert.equal(p.scrollTop, 460);
});

function fixture(t: TestContext, options: {
  beforeLast?: () => Promise<void>;
  beforeRanges?: () => Promise<void>;
  onWindowLoaded?: () => void;
  canReconcile?: () => boolean;
  toast?: SessionWindowDeps["toast"];
} = {}) {
  const pane = new Pane();
  const element = shallowRef<HTMLElement | null>(null);
  const scope = effectScope();
  t.after(() => scope.stop());
  const session = { id: "A", epoch: 0, localRev: 0 };
  const messages: Message[] = Array.from({ length: 12 }, (_, n) => ({
    idx: n + 1, id: `m${n + 1}`, role: "user", content: "正文", session_id: "A", created_at: 0, updated_at: 0,
  }));
  const summaries: Summary[] = [];
  const ranges: Array<[number, number]> = [];
  const reads = { summaries: 0, recent: 0 };
  const revisions: { summaries?: string | null; recent?: string | null; ranges?: string | null } = {
    summaries: "r1", recent: "r1", ranges: "r1",
  };
  const capture = (key: keyof typeof revisions, callback?: (revision: string | null) => void) => {
    if (key in revisions) callback?.(revisions[key] ?? null);
  };
  const api: SessionWindowDeps["api"] = {
    async listSummaries(_id, captureRevision) {
      reads.summaries++;
      capture("summaries", captureRevision);
      return summaries.slice();
    },
    async listMessagesLast(_id, limit, captureRevision) {
      reads.recent++;
      const snapshot = messages.slice(-limit);
      capture("recent", captureRevision);
      await options.beforeLast?.();
      return snapshot;
    },
    async messageRanges(_id, wanted, captureRevision) {
      capture("ranges", captureRevision);
      ranges.push(...wanted);
      const snapshot = messages.filter((m) => wanted.some(([lo, hi]) => m.idx! >= lo && (!hi || m.idx! <= hi)));
      await options.beforeRanges?.();
      return snapshot;
    },
    async listMessagesRange() { return []; },
  };
  const view = scope.run(() => useSessionWindow({
    api, getSessionID: () => session.id, getEpoch: () => session.epoch, getLocalRev: () => session.localRev, isDraft: () => false,
    toast: options.toast ?? assert.fail, pane: element,
    onWindowLoaded: options.onWindowLoaded,
    canReconcile: options.canReconcile,
  }))!;
  view.loadingSession.value = false;
  element.value = pane.element;
  return { view, pane, ranges, revisions, reads, session, messages, summaries };
}

test("加载更早历史后缓存保留整页，缓存失效仍从书签页拉起；隐藏或骨架不覆盖真书签", async (t) => {
  const { view, pane, ranges, session } = fixture(t);
  await view.loadWindow({ reset: true, scroll: false });
  assert.equal(view.windowFrom.value, 8);
  await view.loadMore();
  const cached = recallWindow(view.windowCache, "A")!;
  assert.equal(cached.windowFrom, 3);
  assert.deepEqual(cached.rows.map((r) => r.idx), [3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);
  pane.rows = [["m5", 200, 160]];
  pane.scrollTop = 215;
  view.rememberReadingPosition();
  pane.visible = false;
  pane.scrollTop = 0;
  view.rememberReadingPosition();
  pane.visible = true;
  pane.clientHeight = 0;
  view.rememberReadingPosition();
  pane.clientHeight = 180;
  view.loadingSession.value = true;
  view.rememberReadingPosition();
  view.windowCache.clear();
  session.id = "B"; session.epoch++;
  view.loadingSession.value = false;
  view.restoreReadingPosition();
  await nextTick();
  assert.equal(pane.scrollTop, 820);
  session.id = "A"; session.epoch++;
  view.windowFrom.value = 1;
  ranges.length = 0;
  assert.equal(await view.loadWindow({ resume: true, scroll: false }), true);
  assert.deepEqual(ranges, [[3, 7]]);
  assert.equal(view.windowFrom.value, 3);
  pane.rows = [["m5", 260, 160]];
  view.restoreReadingPosition();
  await nextTick();
  assert.equal(pane.scrollTop, 275);
  view.forgetReadingPosition("A");
  view.rememberReadingPosition();
  session.epoch++;
  view.restoreReadingPosition();
  await nextTick();
  assert.equal(pane.scrollTop, 820);
});

test("后台对账续用响应回来时的可见行，不把等网络时向上滚动的人拽回底部", async (t) => {
  const gate = Promise.withResolvers<void>();
  const { view, pane } = fixture(t, {
    beforeLast: () => gate.promise,
    onWindowLoaded: () => { pane.rows = [["m6", 300, 240]]; },
  });
  pane.scrollTop = 820;
  const loading = view.reloadWindowKeepingScroll({ onlyIfUnchanged: true });
  pane.rows = [["m6", 180, 240]];
  pane.scrollTop = 205;
  gate.resolve();
  assert.equal(await loading, true);
  assert.equal(pane.scrollTop, 325);
});

test("显字未结束时先读取已归档回复，结束后才替换流式气泡", async (t) => {
  const animation = Promise.withResolvers<void>();
  const archiveRead = Promise.withResolvers<void>();
  const { view, messages } = fixture(t, { beforeLast: async () => archiveRead.resolve() });
  messages[11] = { ...messages[11]!, role: "assistant", content: "整条归档回复" };
  view.vueMessages.value = [{ id: "live", role: "assistant", who: "助手", stream: true, content: "整条归" }];
  const refreshed = view.reloadWindowKeepingScroll({ beforeApply: animation.promise });
  await archiveRead.promise;
  await setImmediate();
  assert.equal(view.vueMessages.value[0]?.content, "整条归");
  animation.resolve();
  assert.equal(await refreshed, true);
  assert.equal(view.vueMessages.value.at(-1)?.content, "整条归档回复");
  assert.ok(view.vueMessages.value.every(row => !row.stream));
});

test("旧请求与尚未执行的回位都不能动新会话；即使又回到相同 ID 也算新世代", async (t) => {
  const gate = Promise.withResolvers<void>();
  const { view, pane, session } = fixture(t, { beforeLast: () => gate.promise });
  pane.scrollTop = 596;
  view.restoreReadingPosition();
  const loading = view.reloadWindowKeepingScroll();
  session.id = "B"; session.epoch++;
  await nextTick();
  assert.equal(pane.scrollTop, 596);
  session.id = "A"; session.epoch++;
  pane.scrollTop = 250;
  gate.resolve();
  assert.equal(await loading, false);
  assert.equal(pane.scrollTop, 250);
  assert.equal(view.vueMessages.value.length, 0);
});

test("对账途中翻页不缩回尾页；新旧工具步骤归入一组而换锚时仍补偿新增高度", async (t) => {
  const gate = Promise.withResolvers<void>();
  let waiting = false;
  const { view, pane } = fixture(t, { beforeLast: async () => { if (waiting) await gate.promise; } });
  await view.loadWindow({ reset: true, scroll: false });
  waiting = true;
  const reconciling = view.reloadWindowKeepingScroll({ onlyIfUnchanged: true });
  pane.rows = [["m8", 100, 200]];
  pane.scrollTop = 135;
  const stop = watch(view.windowFrom, () => {
    pane.rows = [["m4", 240, 440]];
    pane.scrollHeight += 270;
  });
  t.after(stop);
  await view.loadMore();
  assert.equal(pane.scrollTop, 405);
  gate.resolve();
  assert.equal(await reconciling, false);
  assert.equal(view.windowFrom.value, 3);
  assert.equal(pane.scrollTop, 405);
});

test("尾部随内容和视口变化；向上翻后保留读位，新回复只提示不跳转", async (t) => {
  let resize!: () => void;
  const original = Object.getOwnPropertyDescriptor(globalThis, "ResizeObserver");
  Object.defineProperty(globalThis, "ResizeObserver", { configurable: true, value: class {
    constructor(callback: () => void) { resize = callback; }
    observe() {}
    disconnect() {}
  } });
  t.after(() => {
    if (original) Object.defineProperty(globalThis, "ResizeObserver", original);
    else Reflect.deleteProperty(globalThis, "ResizeObserver");
  });
  const { view, pane } = fixture(t);
  view.jumpToLatest();
  await nextTick();
  pane.scrollHeight = 1170;
  view.onReadingScroll(); // 程序滚动的事件晚于下一批内容，不算主动向上翻。
  resize();
  assert.equal(pane.scrollTop, 990);
  assert.equal(view.awayFromLatest.value, false);

  pane.scrollTop = 790;
  view.onReadingScroll();
  assert.equal(view.awayFromLatest.value, true);
  assert.equal(view.hasNewReply.value, false);
  view.noteNewReply();
  pane.scrollHeight = 1360;
  pane.clientHeight = 90;
  resize();
  assert.equal(pane.scrollTop, 790);
  assert.equal(view.hasNewReply.value, true);

  view.jumpToLatest();
  assert.equal(view.hasNewReply.value, false);
  pane.scrollHeight = 1500;
  resize();
  assert.equal(pane.scrollTop, 1410);
  assert.equal(view.awayFromLatest.value, false);
});

test("切回旧读位时提示离开期间落库的回复，不把其他会话标成未读", async (t) => {
  const { view, pane, session, messages } = fixture(t);
  await view.loadWindow({ reset: true });
  pane.scrollTop = 300;
  pane.rows = [["m8", 280, 220]];
  view.onReadingScroll();
  view.rememberReadingPosition();

  session.id = "B"; session.epoch++;
  view.resetReadingTail();
  view.restoreReadingPosition();
  await nextTick();
  assert.equal(pane.scrollTop, 820);
  assert.equal(view.hasNewReply.value, false);

  session.id = "A"; session.epoch++;
  view.resetReadingTail();
  messages.push({ ...messages[11], id: "m13", idx: 13, role: "assistant" });
  await view.loadWindow({ resume: true, scroll: false });
  pane.scrollHeight = 1200;
  view.restoreReadingPosition();
  await nextTick();
  assert.equal(pane.scrollTop, 300);
  assert.equal(view.hasNewReply.value, true);
  pane.scrollTop = 1020;
  view.onReadingScroll();
  assert.equal(view.hasNewReply.value, false);
});

test("窗口修订只标记一致的已显示快照，缓存恢复可用且会话世代变化后失效", async (t) => {
  const { view, session } = fixture(t);
  await view.loadWindow({ reset: true, scroll: false });
  assert.equal(view.hasHistoryRevision("r1"), true);
  assert.equal(recallWindow(view.windowCache, "A")?.historyRevision, "r1");

  view.resetWindowRequests();
  assert.equal(view.hasHistoryRevision("r1"), false);
  assert.equal(view.restoreCachedWindow("A"), true);
  assert.equal(view.hasHistoryRevision("r1"), true);

  session.id = "B"; session.epoch++;
  session.id = "A"; session.epoch++;
  assert.equal(view.hasHistoryRevision("r1"), false);
  assert.equal(view.restoreCachedWindow("A"), true);
  assert.equal(view.hasHistoryRevision("r1"), true);
});

test("摘要与尾部消息冲突时整窗重取，只显示和缓存第二次的一致快照", async (t) => {
  const retry = Promise.withResolvers<void>();
  const { view, messages, revisions, reads } = fixture(t, {
    beforeLast: async () => {
      if (reads.recent === 1) {
        revisions.summaries = "r2";
        messages[11] = { ...messages[11]!, content: "第二次读取的正文" };
      } else await retry.promise;
    },
  });
  revisions.recent = "r2";
  const loading = view.loadWindow({ reset: true, scroll: false });
  await setImmediate();
  assert.deepEqual(reads, { summaries: 2, recent: 2 });
  assert.equal(view.vueMessages.value.length, 0);
  assert.equal(recallWindow(view.windowCache, "A"), null);
  retry.resolve();
  assert.equal(await loading, true);
  assert.equal(view.vueMessages.value.at(-1)?.content, "第二次读取的正文");
  assert.equal(recallWindow(view.windowCache, "A")?.rows.at(-1)?.content, "第二次读取的正文");
  assert.equal(view.hasHistoryRevision("r2"), true);
});

test("持续冲突保留历史、流式行与阅读锚，用户刷新提示，后台对账和预取静默", async (t) => {
  const notices: Array<[string, string | undefined]> = [];
  const { view, pane, revisions, reads } = fixture(t, { toast: (text, kind) => notices.push([text, kind]) });
  await view.loadWindow({ reset: true, scroll: false });
  view.vueMessages.value.push({ id: "live", stream: true, role: "assistant", content: "显字中" });
  const visible = view.vueMessages.value;
  const segments = view.vueSegments.value;
  const cached = recallWindow(view.windowCache, "A");
  pane.rows = [["m8", 180, 200]];
  pane.scrollTop = 205;
  revisions.recent = "r2";
  assert.equal(await view.reloadWindowKeepingScroll(), false);
  assert.equal(await view.reloadWindowKeepingScroll({ onlyIfUnchanged: true }), false);
  view.prefetchSession("B");
  await setImmediate();
  assert.deepEqual(reads, { summaries: 7, recent: 7 });
  assert.deepEqual(notices, [["加载历史失败：历史正在更新，请重试", "error"]]);
  assert.equal(view.vueMessages.value, visible);
  assert.equal(view.vueSegments.value, segments);
  assert.equal(view.windowFrom.value, 8);
  assert.equal(view.vueMessages.value.at(-1)?.stream, true);
  assert.equal(pane.scrollTop, 205);
  assert.equal(view.hasHistoryRevision("r1"), true);
  assert.deepEqual(recallWindow(view.windowCache, "A"), cached);
  assert.equal(recallWindow(view.windowCache, "B"), null);
});

test("全部缺头的旧服务仍可加载和分页，部分缺头须重取", async (t) => {
  const legacy = fixture(t);
  delete legacy.revisions.summaries;
  delete legacy.revisions.recent;
  delete legacy.revisions.ranges;
  assert.equal(await legacy.view.loadWindow({ reset: true, scroll: false }), true);
  await legacy.view.loadMore();
  assert.deepEqual(legacy.reads, { summaries: 1, recent: 1 });
  assert.equal(legacy.view.windowFrom.value, 3);
  assert.deepEqual(legacy.view.vueMessages.value.map(row => row.idx), [3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);
  assert.equal(recallWindow(legacy.view.windowCache, "A")?.historyRevision, undefined);

  const notices: string[] = [];
  const partial = fixture(t, { toast: text => notices.push(text) });
  delete partial.revisions.recent;
  assert.equal(await partial.view.loadWindow({ reset: true, scroll: false }), false);
  assert.deepEqual(partial.reads, { summaries: 2, recent: 2 });
  assert.deepEqual(notices, ["加载历史失败：历史正在更新，请重试"]);
  assert.deepEqual(partial.view.vueMessages.value, []);
  assert.equal(recallWindow(partial.view.windowCache, "A"), null);
});

test("补取范围与前两份响应版本冲突时重取三份数据", async (t) => {
  const { view, messages, revisions, ranges, reads } = fixture(t, {
    beforeRanges: async () => {
      if (ranges.length !== 1) return;
      revisions.summaries = revisions.recent = "r2";
      messages[0] = { ...messages[0]!, content: "第二次补取的正文" };
    },
  });
  revisions.ranges = "r2";
  assert.equal(await view.loadWindow({ scroll: false }), true);
  assert.deepEqual(reads, { summaries: 2, recent: 2 });
  assert.deepEqual(ranges, [[1, 7], [1, 7]]);
  assert.equal(view.vueMessages.value[0]?.content, "第二次补取的正文");
  assert.equal(recallWindow(view.windowCache, "A")?.historyRevision, "r2");
});

test("分页版本变化会用一份新快照扩大窗口，保留活的流式行和读位", async (t) => {
  const { view, pane, messages, revisions, ranges } = fixture(t);
  await view.loadWindow({ reset: true, scroll: false });
  messages[7] = { ...messages[7]!, content: "新版本的尾页" };
  messages[2] = { ...messages[2]!, content: "新版本的早页" };
  revisions.summaries = revisions.recent = revisions.ranges = "r2";
  const streaming = view.vueMessages.value.at(-1)!;
  streaming.stream = true;
  streaming.content = "原地生成中";
  view.vueMessages.value.push({ id: "optimistic", role: "user", content: "待归档" });
  pane.rows = [["m8", 180, 200]];
  pane.scrollTop = 205;
  const stop = watch(view.windowFrom, () => {
    pane.rows = [["m8", 440, 200]];
    pane.scrollHeight += 260;
  });
  t.after(stop);
  await view.loadMore();
  assert.deepEqual(ranges, [[3, 7], [3, 7]]);
  assert.equal(view.windowFrom.value, 3);
  assert.equal(view.vueMessages.value.find(row => row.messageId === "m8")?.content, "新版本的尾页");
  assert.equal(view.vueMessages.value[0]?.content, "新版本的早页");
  assert.equal(view.vueMessages.value.find(row => row.messageId === "m12"), streaming);
  assert.equal(view.vueMessages.value.at(-1)?.content, "待归档");
  assert.equal(pane.scrollTop, 465);
  const cached = recallWindow(view.windowCache, "A");
  assert.equal(cached?.historyRevision, "r2");
  assert.equal(cached?.windowFrom, 3);
  assert.equal(cached?.rows.at(-1)?.content, "正文");
  assert.equal(cached?.rows.at(-1)?.stream, undefined);
});

test("分页一侧缺头且整窗持续冲突时保留已读窗口，不缓存任何新页", async (t) => {
  const notices: string[] = [];
  const { view, pane, revisions, ranges, reads } = fixture(t, { toast: text => notices.push(text) });
  await view.loadWindow({ reset: true, scroll: false });
  const visible = view.vueMessages.value;
  const cached = recallWindow(view.windowCache, "A");
  pane.scrollTop = 250;
  delete revisions.ranges;
  await view.loadMore();
  assert.deepEqual(reads, { summaries: 3, recent: 3 });
  assert.deepEqual(ranges, [[3, 7], [3, 7], [3, 7]]);
  assert.deepEqual(notices, ["加载更多失败：历史正在更新，请重试"]);
  assert.equal(view.windowFrom.value, 8);
  assert.equal(view.vueMessages.value, visible);
  assert.equal(pane.scrollTop, 250);
  assert.deepEqual(recallWindow(view.windowCache, "A"), cached);
  assert.equal(view.loadingMore.value, false);
});

test("同一会话迟到的一致快照也不能覆盖已应用的新正文、修订或缓存", async (t) => {
  const gate = Promise.withResolvers<void>();
  let delay = false;
  const { view, pane, messages, revisions } = fixture(t, { beforeLast: async () => { if (delay) await gate.promise; } });
  await view.loadWindow({ reset: true, scroll: false });
  delay = true;
  const old = view.reloadWindow();
  delay = false;
  messages[11] = { ...messages[11]!, content: "刚更新的正文" };
  revisions.summaries = revisions.recent = revisions.ranges = "r2";
  assert.equal(await view.reloadWindow({ scroll: false }), true);
  pane.scrollTop = 250;
  gate.resolve();
  assert.equal(await old, false);
  assert.equal(view.vueMessages.value.at(-1)?.content, "刚更新的正文");
  assert.equal(view.hasHistoryRevision("r2"), true);
  assert.equal(recallWindow(view.windowCache, "A")?.rows.at(-1)?.content, "刚更新的正文");
  assert.equal(pane.scrollTop, 250);
});

test("同一会话开始新操作后，迟到的快照不会擦掉乐观消息或流式行", async (t) => {
  const gate = Promise.withResolvers<void>();
  const { view, session } = fixture(t, { beforeLast: () => gate.promise });
  const old = view.loadWindow({ reset: true, scroll: false });
  session.localRev++;
  view.vueMessages.value.push({ id: "live", stream: true, role: "assistant", content: "刚收到" });
  gate.resolve();
  assert.equal(await old, false);
  assert.equal(view.vueMessages.value.at(-1)?.content, "刚收到");
  assert.equal(recallWindow(view.windowCache, "A"), null);
});

test("另一份归档先落屏时，生成收尾仍等显字结束后替换流式行", async (t) => {
  const animation = Promise.withResolvers<void>();
  const { view, messages, revisions } = fixture(t);
  await view.loadWindow({ reset: true, scroll: false });
  const live = { id: "live", role: "assistant", stream: true, content: "显字中" };
  view.vueMessages.value.push(live);
  const finished = view.reloadWindowKeepingScroll({ beforeApply: animation.promise });
  await setImmediate();
  messages[11] = { ...messages[11]!, content: "终态正文" };
  revisions.summaries = revisions.recent = revisions.ranges = "r2";
  assert.equal(await view.reloadWindow({ scroll: false }), true);
  assert.equal(view.vueMessages.value.at(-1)?.id, "live");
  animation.resolve();
  assert.equal(await finished, true);
  assert.equal(view.vueMessages.value.at(-1)?.content, "终态正文");
  assert.ok(view.vueMessages.value.every(row => !row.stream));
});

test("切回相同会话会重读历史，不借用上次访问仍在进行的尾页请求", async (t) => {
  const gate = Promise.withResolvers<void>();
  let delay = true;
  const { view, session, messages, revisions, reads } = fixture(t, { beforeLast: async () => { if (delay) await gate.promise; } });
  const old = view.loadWindow({ reset: true, scroll: false });
  session.id = "B"; session.epoch++;
  session.id = "A"; session.epoch++;
  delay = false;
  messages[11] = { ...messages[11]!, content: "新访问的正文" };
  revisions.summaries = revisions.recent = revisions.ranges = "r2";
  const fresh = view.loadWindow({ reset: true, scroll: false });
  gate.resolve();
  assert.equal(await old, false);
  assert.equal(await fresh, true);
  assert.deepEqual(reads, { summaries: 2, recent: 2 });
  assert.equal(view.vueMessages.value.at(-1)?.content, "新访问的正文");
  assert.equal(recallWindow(view.windowCache, "A")?.historyRevision, "r2");
});

test("删除后立刻发送：迟到的历史请求不能恢复旧正文或摘要，也不能盖掉新消息", async (t) => {
  const gate = Promise.withResolvers<void>();
  let pending = false;
  let delay = false;
  const { view, messages, summaries } = fixture(t, {
    beforeLast: async () => { if (delay) await gate.promise; },
    canReconcile: () => !pending,
  });
  summaries.push({
    id: "old-summary", session_id: "A", begin_idx: 10, end_idx: 11, text: "已删除的摘要",
    type: "message", blocks: 1, tokens: 4, source_ids: [], provider: "", model: "",
    prompt_version: 0, dirty: false, created_at: 0,
  });
  view.windowLimit.value = 4;
  const visible = () => buildChatRows({
    segments: view.vueSegments.value, windowFrom: view.windowFrom.value, messages: view.vueMessages.value,
  }).map(row => row.key);
  await view.loadWindow({ reset: true, scroll: false });
  assert.deepEqual(visible(), ["m8", "m9", "sum-old-summary", "m12"]);

  delay = true;
  const stale = view.reloadWindow({ scroll: false });
  const deletedIds = messages.splice(9).map(m => m.id);
  summaries.length = 0;
  view.applyMessageDeletion("A", {
    deleted_message_ids: deletedIds, deleted_summary_ids: ["old-summary"], last_deleted_message_id: "m12",
    unlinked_message_ids: [], unlinked_summary_ids: [],
  });
  assert.deepEqual(visible(), ["m8", "m9"]);
  pending = true;
  view.vueMessages.value.push({ id: "new-user", role: "user", content: "新消息" });
  gate.resolve();
  await stale;
  assert.deepEqual(visible(), ["m8", "m9", "new-user"]);
  assert.equal(recallWindow(view.windowCache, "A"), null);

  pending = false;
  messages.push({ ...messages[8], id: "m13", idx: 10, content: "新消息" });
  assert.equal(await view.reloadWindow({ scroll: false }), true);
  assert.deepEqual(visible(), ["m8", "m9", "m13"]);
});

test("删除后切回会话：已发出的预取不能复用或恢复已删除的后缀", async (t) => {
  const gate = Promise.withResolvers<void>();
  let delay = true;
  const { view, session, messages } = fixture(t, { beforeLast: async () => { if (delay) await gate.promise; } });
  session.id = "B";
  view.prefetchSession("A");
  delay = false;
  const deletedIds = messages.splice(10).map(m => m.id);
  view.applyMessageDeletion("A", {
    deleted_message_ids: deletedIds, deleted_summary_ids: [], last_deleted_message_id: "m12",
    unlinked_message_ids: [], unlinked_summary_ids: [],
  });
  session.id = "A";
  session.epoch++;
  const fresh = view.loadWindow({ reset: true, scroll: false });
  gate.resolve();
  await fresh;
  assert.deepEqual(view.vueMessages.value.map(row => row.messageId), ["m6", "m7", "m8", "m9", "m10"]);
  assert.deepEqual(recallWindow(view.windowCache, "A")?.rows.map(row => row.messageId), ["m6", "m7", "m8", "m9", "m10"]);
});
