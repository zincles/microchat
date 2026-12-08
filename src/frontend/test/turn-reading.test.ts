import { strict as assert } from 'node:assert';
import { test, type TestContext } from 'node:test';
import { reactive, ref } from 'vue';
import { useTurnStream, type TurnStreamDeps } from '../src/composables/useTurnStream.ts';
import { createSessionDrafts } from '../src/utils/sessionDrafts.ts';
import type { Accepted, Message, TurnPoll } from '../src/api/types.ts';
import type { AppRow } from '../src/types/app.ts';
import { buildChatRows } from '../src/utils/chatrows.ts';

function harness(t: TestContext, http?: TurnStreamDeps['api']['turnPoll']) {
  const feeds: Feed[] = [];
  class Feed {
    static CLOSED = 2;
    readyState = 0;
    closed = false;
    onerror?: () => void;
    onmessage?: (event: { data: string }) => void;
    constructor() { feeds.push(this); }
    close() { this.closed = true; }
    frame(phase: 'streaming' | 'idle', step: number, text: string, run = 'run') {
      const payload: TurnPoll = { status: { phase, step, message_id: 'reply', run_id: run, elapsed_ms: 0, chars: text.length, thinking_chars: 0 },
        slice: { text, next: Buffer.byteLength(text), thinking: '', think_next: 0, done: phase === 'idle' } };
      this.onmessage!({ data: JSON.stringify(payload) });
    }
  }
  const original = Object.getOwnPropertyDescriptor(globalThis, 'EventSource');
  Object.defineProperty(globalThis, 'EventSource', { configurable: true, value: Feed });
  t.after(() => { if (original) Object.defineProperty(globalThis, 'EventSource', original); else Reflect.deleteProperty(globalThis, 'EventSource'); });
  const ui = reactive({ sid: 'a', epoch: 1, text: '', finished: 0, displaced: '' });
  const rows = ref<AppRow[]>([]);
  const history = Promise.withResolvers<Message[]>();
  const receipt = Promise.withResolvers<Accepted>();
  let seq = 0;
  const deps: TurnStreamDeps = {
    api: { listMessagesLast: () => history.promise,
      turnPoll: http ?? (() => { throw Error('意外轮询'); }), turnEventsUrl: () => 'fixture' },
    getSessionID: () => ui.sid, getComposerKey: () => ui.sid, canSubmit: () => true, getEpoch: () => ui.epoch,
    vueMessages: rows, vueStream: ref({ id: null, text: '', reasoning: '' }),
    addMessage(who, content, role) { rows.value.push({ id: `tmp${++seq}`, who, content, role }); return rows.value.at(-1)!; },
    dropOptimistic(row) { rows.value = rows.value.filter(x => x !== row); }, settleOptimisticUser() {}, tmpKey: () => `tmp${++seq}`,
    resetTypewriter() { ui.text = ''; },
    setStreamTarget(text) { ui.text = text; }, refreshStatusline() {}, refreshTasks() {}, bumpLocalRev() {},
    onAccepted() {}, onObserve() {}, onDisplaced(sid) { ui.displaced = sid; },
    async onTurnFinished() { ui.finished++; },
  };
  return { ui, rows, history, receipt, feeds, stream: useTurnStream(deps) };
}

test('受理回执还没有 idx 时，已归档的工具步骤不能被排序到提问之前', () => {
  const rows = buildChatRows({ windowFrom: 1, messages: [
    { id: 'user', messageId: 'user', role: 'user', run_id: 'user', content: '查资料' },
    { id: 'tool', messageId: 'tool', role: 'assistant', run_id: 'user', idx: 2, kind: 'tool_run' },
    { id: 'live', role: 'assistant', run_id: 'user', stream: true },
  ] });
  assert.deepEqual(rows.map(r => [r.key, r.kind === 'msg' && r.displayIdx]), [['user', 1], ['tool', 2], ['live', 3]]);
});

test('大摘要只覆盖区间内的原文，段间缺口及乐观尾部保留原顺序和编号', () => {
  const rows = buildChatRows({
    windowFrom: 500_000,
    segments: [
      { kind: 'msg', idx: 1 },
      { kind: 'summary', id: 'big', b: 2, e: 1_000_000, summary: { id: 'big' } },
      { kind: 'msg', idx: 1_000_001 },
      { kind: 'summary', id: 'later', b: 1_000_003, e: 1_000_005, summary: { id: 'later' } },
    ],
    messages: [
      { id: 'outside', idx: 1 },
      { id: 'covered', idx: 500_000 },
      { id: 'boundary', idx: 1_000_000 },
      { id: 'stored', idx: 1_000_001 },
      { id: 'gap', idx: 1_000_002 },
      { id: 'covered2', idx: 1_000_003 },
      { id: 'user' },
      { id: 'tool', idx: 1_000_007 },
      { id: 'live', stream: true },
      { id: 'err', noIdx: true },
    ],
  });
  assert.deepEqual(rows.map(row => [row.key, row.kind === 'msg' ? row.displayIdx : [row.fromIdx, row.toIdx]]), [
    ['sum-big', [2, 1_000_000]], ['stored', 1_000_001], ['sum-later', [1_000_003, 1_000_005]],
    ['gap', 1_000_002], ['user', 1_000_006], ['tool', 1_000_007], ['live', 1_000_008], ['err', null],
  ]);
});

// 首帧可以直接落在第二个模型轮：第一步不能凭空造，也不能把两次调用算成一步。
test('晚加入的回复以已存工具记录补齐过程，保留正在读的答案', async t => {
  const { stream, feeds, history, rows, ui } = harness(t);
  const done = stream.pollTurn('a', { message_id: 'reply', run_id: 'run' });
  feeds[0].frame('streaming', 2, '答案');
  history.resolve([{ id: 'step', idx: 2, session_id: 'a', created_at: 0, updated_at: 0, role: 'assistant', run_id: 'run', content: '先查一下',
    kind: 'tool_run', tools: [{ tool_name: 'web_search', result: '资料一' }, { tool_name: 'web_search', result: '资料二' }] }]);
  await history.promise;
  assert.deepEqual(rows.value.map(r => [r.run_id, r.content, r.tools?.length, !!r.stream]),
    [['run', '先查一下', 2, false], ['run', '', undefined, true]]);
  assert.equal(ui.text, '答案');
  feeds[0].frame('idle', 2, '');
  await done;
  assert.equal(ui.finished, 1);
});

test('快速切出再回到同一会话，旧流收尾不能关掉新流', async t => {
  const { stream, feeds, history, rows, ui } = harness(t);
  const old = stream.pollTurn('a', { message_id: 'reply', run_id: 'run' });
  feeds[0].frame('streaming', 2, '旧');
  ui.epoch += 2;
  rows.value = [];
  const current = stream.pollTurn('a', { message_id: 'reply', run_id: 'run' });
  feeds[1].frame('streaming', 1, '新');
  feeds[0].frame('idle', 2, '');
  history.resolve([]);
  await old;
  assert.equal(feeds[0].closed, true);
  assert.equal(stream.turnRunning.value, true);
  assert.equal(ui.text, '新');
  assert.equal(ui.finished, 0);
  feeds[1].frame('idle', 1, '');
  await current;
});

test('消息受理失败只退回原会话的输入，别处仍是自己的草稿', async t => {
  const { stream, receipt, rows, ui } = harness(t);
  const drafts = createSessionDrafts();
  drafts.set('a', ' 原话 ');
  const sending = stream.submit({ text: '原话', receipt: drafts.take('a'), request: () => receipt.promise });
  assert.equal(rows.value[0].content, '原话');
  assert.equal(rows.value[1].phase, 'sending');
  ui.epoch++; ui.sid = 'b'; rows.value = [];
  drafts.set('b', '另一个问题');
  receipt.reject(new Error('拒绝受理'));
  await assert.rejects(sending, /拒绝受理/);
  assert.equal(drafts.get('a'), ' 原话 ');
  assert.equal(drafts.get('b'), '另一个问题');
  assert.equal(rows.value.length, 0);
});

test('等待受理时，同一输入框不会重复提交，另一条会话可独立发送', async t => {
  const { stream, receipt, rows, ui, feeds } = harness(t);
  const sending = stream.submit({ text: '第一次', request: () => receipt.promise });
  assert.equal(stream.submitting.value, true);
  await stream.submit({ request: () => assert.fail('重复提交了同一会话') });
  assert.equal(rows.value.length, 2);
  ui.sid = 'b'; ui.epoch++; rows.value = [];
  assert.equal(stream.submitting.value, false);
  await assert.rejects(stream.submit({ text: '另一条', request: async () => { throw Error('会话 B 拒绝'); } }), /会话 B 拒绝/);
  receipt.resolve({ turn: { phase: 'pending', message_id: 'reply', elapsed_ms: 0, chars: 0, thinking_chars: 0 }, backend: 'dummy' });
  await sending;
  assert.equal(feeds.length, 0);
  assert.deepEqual(rows.value, []);
});

test('Flow 重跑未受理时恢复原回复，保留原编号与思考', async t => {
  const { stream, rows } = harness(t);
  rows.value.push({ id: 'flow', messageId: 'flow', who: '助手', role: 'assistant', idx: 2, content: '已存答案', reasoning: '已存思考' });
  const original = rows.value[0];
  const pending = stream.submit({ replace: original, request: async () => { throw Error('拒绝重新生成'); } });
  assert.equal(rows.value[0].phase, 'sending');
  assert.equal(rows.value[0].messageId, 'flow');
  await assert.rejects(pending, /拒绝重新生成/);
  assert.equal(rows.value[0], original);
});

test('SSE 首帧之后断线，HTTP 从已消费的字节位置继续，单拍失败后仍然收尾', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const offsets: number[] = [];
  const { stream, feeds, ui } = harness(t, async (_id, from) => {
    offsets.push(from);
    if (offsets.length === 1) throw Error('临时断线');
    return {
      status: { phase: 'idle', step: 1, message_id: 'reply', run_id: 'run', elapsed_ms: 0, chars: 6, thinking_chars: 0 },
      slice: { text: '乙', from, next: 6, thinking: '', think_next: 0, done: true },
    };
  });
  const done = stream.pollTurn('a', { message_id: 'reply', run_id: 'run' });
  feeds[0].frame('streaming', 1, '甲');
  feeds[0].onerror?.();
  t.mock.timers.tick(8000);
  await new Promise(setImmediate);
  assert.equal(feeds[0].closed, true);
  t.mock.timers.tick(200);
  await new Promise(setImmediate);
  t.mock.timers.tick(200);
  await done;
  assert.deepEqual(offsets, [3, 3]);
  assert.equal(ui.text, '甲乙');
  assert.equal(ui.finished, 1);
});

test('同一回复 ID 被下一次 Flow 重跑复用时，旧订阅不应用新轮次的文本', async t => {
  const { stream, feeds, ui } = harness(t);
  const done = stream.pollTurn('a', { message_id: 'reply', run_id: 'old-run' });
  feeds[0].frame('streaming', 1, '其他轮次', 'new-run');
  await done;
  assert.equal(ui.text, '');
  assert.equal(ui.finished, 0);
  assert.equal(ui.displaced, 'a');
});

test('离开会话会取消正在等响应的 HTTP 游标读取', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const asked = Promise.withResolvers<AbortSignal>();
  const { stream, feeds, ui } = harness(t, async (_id, _from, _think, signal) => {
    asked.resolve(signal);
    return new Promise((_resolve, reject) => signal.addEventListener('abort', () => reject(signal.reason), { once: true }));
  });
  const done = stream.pollTurn('a', { message_id: 'reply' });
  feeds[0].readyState = 2;
  feeds[0].onerror?.();
  await new Promise(setImmediate);
  t.mock.timers.tick(200);
  const signal = await asked.promise;
  stream.resetTurnView();
  await done;
  assert.equal(signal.aborted, true);
  assert.equal(ui.finished, 0);
  assert.equal(stream.turnRunning.value, false);
});
