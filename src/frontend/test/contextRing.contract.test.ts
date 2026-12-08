import { strict as assert } from "node:assert";
import { test } from "node:test";
import type { ContextUsage } from "../src/api/chat.ts";
import {
  formatTokens,
  contextTitle,
  contextRatio,
  contextOverBudget,
  contextPercentText,
  contextArc,
  CONTEXT_MIN_ARC,
} from "../src/utils/format.ts";
import { componentTag, readSource, readGlobalCss } from "./helpers/contractSource.ts";

function usage(fields: Partial<ContextUsage> = {}): ContextUsage {
  return {
    used_tokens: 0, budget_tokens: 0, trigger_tokens: 0, remaining_tokens: 0,
    ctx_len: 0, max_output: 0, ratio: 0, estimated: false, last_prompt_tokens: 0,
    over_budget: false, ...fields,
  };
}

// 上下文数字的人话格式（2026-10-17 用户点名）：向下取整、K/M 两档、去掉多余的 0。
// 证伪点：四舍五入（995904 ⇒ 996K）、.0 尾巴（1000 ⇒ 1.0K）、M 档不封顶（1e9 还写 K）。
test("formatTokens：9.8K / 995K / 1.04M（向下取整，别把用量说大）", () => {
  assert.equal(formatTokens(0), "0");
  assert.equal(formatTokens(999), "999");
  assert.equal(formatTokens(1000), "1K");
  assert.equal(formatTokens(4096), "4K");
  assert.equal(formatTokens(9857), "9.8K");
  assert.equal(formatTokens(9999), "9.9K");
  assert.equal(formatTokens(10000), "10K");
  assert.equal(formatTokens(131072), "131K");
  assert.equal(formatTokens(995904), "995K"); // 不四舍五入成 996K
  assert.equal(formatTokens(1000000), "1M");
  assert.equal(formatTokens(1048576), "1.04M");
  assert.equal(formatTokens(null), "?");
  assert.equal(formatTokens(undefined), "?");
});

// 2026-10-28：这串解释跟着上下文占用一起从状态行搬到右上角那枚环（悬停 title + 浮板底部同一句话）。
test("上下文环的悬停解释：分母是输入预算 = 上下文 − 输出预留", () => {
  const t = contextTitle(usage({ ctx_len: 1000000, max_output: 4096, budget_tokens: 995904 }));
  assert.ok(t.includes("995,904"));
  assert.ok(t.includes("1,000,000"));
  assert.ok(t.includes("4,096"));
  // 没有会话时也要给出一句人话（从前回空串 ⇒ 环的 title 是空的，等于没解释）
  assert.equal(contextTitle(null), "上下文占用（还没有会话）");
});

// 环要能把"几乎没占"和"快满了"分开画：0.03% 那种小占比不能显示成 0%（看着像环坏了），
// 也不能因为它小而把弧画到画不出来（TopBar 里另有 2% 的最小可见弧）。
test("上下文占比：夹到 0..1、小占比不显示成 0%、向下取整（不把用量说大）", () => {
  assert.equal(contextRatio(usage({ used_tokens: 344, budget_tokens: 1044480 })), 344 / 1044480);
  assert.equal(contextRatio(usage({ used_tokens: 2000, budget_tokens: 1000 })), 1); // 超预算也夹到 1
  assert.equal(contextRatio(usage({ used_tokens: 100, budget_tokens: 0 })), 0);    // 分母缺失 ⇒ 0（不能 NaN）
  assert.equal(contextRatio(null), 0);
  const malformed = usage({ budget_tokens: 1000 });
  // @ts-expect-error 兼容服务端缺值的输入。
  malformed.used_tokens = null;
  assert.equal(contextRatio(malformed), 0);

  assert.equal(contextPercentText(usage({ used_tokens: 0, budget_tokens: 1000 })), "0%");
  assert.equal(contextPercentText(usage({ used_tokens: 344, budget_tokens: 1044480 })), "不到 0.1%");
  assert.equal(contextPercentText(usage({ used_tokens: 34, budget_tokens: 1000 })), "3.4%");
  assert.equal(contextPercentText(usage({ used_tokens: 99, budget_tokens: 100 })), "99%");
  // 向下取整：999/1000 = 99.9% ⇒ 报 99%（向上取整会把用量说大，与 formatTokens 同一个理由）
  assert.equal(contextPercentText(usage({ used_tokens: 999, budget_tokens: 1000 })), "99%");

  // 弧长：**用了就至少画一道**（344/1.04M 取整成 0 会让环消失，看起来像坏了），
  // 没用就不画；满/超都封顶 100。
  assert.equal(contextArc(usage({ used_tokens: 344, budget_tokens: 1044480 })), CONTEXT_MIN_ARC);
  assert.equal(contextArc(usage({ used_tokens: 0, budget_tokens: 1000 })), 0);
  assert.equal(contextArc(usage({ used_tokens: 500, budget_tokens: 1000 })), 50);
  assert.equal(contextArc(usage({ used_tokens: 2000, budget_tokens: 1000 })), 100);
  assert.equal(contextArc(null), 0);
  assert.equal(contextOverBudget(usage({ over_budget: true })), true);
  assert.equal(contextOverBudget(usage()), false);
  assert.equal(contextOverBudget(null), false);
});

// 上下文环合并后台任务（2026-11-02 用户定：「以上下文指示器的绿色圈圈为主体。中央原本空着的
// 区域，放入代表活跃后台任务数量的数字。在后台任务运行时，绿色圈圈会转动」）。
//
// 原来那枚独立的任务徽标（`#task-badge`）删掉；数字进环心，点环打开的面板里同时有上下文与任务明细。
test("上下文环：圆心是后台任务数，有任务时转动，面板里能取消", () => {
  const top = readSource("components/ContextRing.vue");
  const app = readSource("App.vue");
  const composer = readSource("components/Composer.vue");
  const fmt = readSource("utils/format.ts");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const tpl = top.slice(top.indexOf("<template>")).replace(/<!--[\s\S]*?-->/g, "");

  // ① 独立徽标没了；数字在环心，环本身还是上下文占比。
  assert.ok(!/id="task-badge"/.test(tpl), "还有独立的后台任务徽标 —— 该并进上下文环");
  assert.ok(!/toggleTasks|taskOpen/.test(top), "还留着独立任务浮板的开关/状态");
  assert.match(tpl, /id="ctx-ring"/, "上下文环没了");
  assert.match(tpl, /flow \? '正在运行的 LLM 调用' : '上下文占用与后台任务'/, "环的无障碍名没区分 FlowAgent");
  assert.match(tpl, /:title="ringTitle"/, "环的 title 没合并任务信息");

  // ①b 面板分两个 tab（2026-11-02 用户定）：上下文状态 / 运行任务，不再上下叠。
  // 面板文案要严谨、专业（2026-11-02 用户定）：用标准口径，不写口语化说明。
  assert.match(top, /phaseText\(s\.phase\)/, "相位还在面板里印 idle/streaming");
  assert.match(top, /refresh_models: "刷新模型"/, "任务种类没翻成中文");
  assert.ok(!/t\.kind \|\| "\?"/.test(tpl), "任务行还在直接印原始 kind");
  assert.match(top, /\["连接状态", s\.conn/, "状态行没有连接状态");
  assert.match(top, /\["运行状态", phase/, "状态行没有运行状态");
  assert.match(css, /\.ctx-key \{[^}]*width:\s*6\.8em/, "标签列太窄（「自动压缩阈值」「上次实际用量」会换行）");
  assert.ok(!/还能装|给回复留的地方|没有在跑的任务|上次用了/.test(top), "面板里还留着口语化文案");
  assert.match(top, /const ctxTab = ref(?:<[^>]+>)?\("context"\)/, "面板没有 tab 状态");
  assert.match(tpl, /<VTabs[\s\S]*?v-model="ctxTab"/, "面板不是 Vuetify VTabs");
  assert.match(tpl, /<VTab value="tasks">任务/, "没有任务 tab");
  assert.match(tpl, /<VWindow v-model="ctxTab"/, "面板内容没有用 Vuetify VWindow 切换");
  assert.match(tpl, /<VWindowItem value="context">/, "上下文内容没有挂在 context 窗口");
  assert.match(tpl, /<VWindowItem value="tasks">/, "任务内容没有挂在 tasks 窗口");
  assert.match(top, /const runningQueues = computed\(\(\) => queues\.value\.filter\(\(q\) => !q\.finished_at\)\)/,
    "任务 tab 的队列没滤掉已结束的");
  assert.match(tpl, /<VWindowItem value="tasks">[\s\S]*?class="[^"]*ctx-tasks"/,
    "任务内容没有挂在任务 tab 下");

  // ② 数字 = **在跑**的条数（finished_at 有值的不算）；这个口径只有一处。
  assert.match(top, /const taskRunning = computed\(\(\) => tasks\.value\?\.running \?\? 0\)/,
    "环心数字没取 board.running（自己去数 tasks 就会与后端不一致）");
  assert.match(top, /Math\.max\(taskRunning\.value, queueRunning\.value\)/,
    "环心没把队列算进去（两步之间会显示 0，但队列显然还在跑）");


  assert.ok(!/setTaskLine/.test(composer), "Composer 还留着 setTaskLine");
  assert.ok(!/taskline/.test(composer), "Composer 还留着 .taskline 那行");
  assert.ok(!/taskLineText/.test(fmt), "format.js 还留着 taskLineText（没有调用方了）");
  assert.ok(!/taskLineText/.test(app), "App 还在引用 taskLineText");

  // ⑤ 点环打开的面板里同时有任务明细与取消。
  assert.match(tpl, /v-for="g in taskGroups"/, "环的面板没有按大类分组列任务");
  assert.match(tpl, /v-for="t in g\.items"/, "环的面板没有逐条列出任务");
  assert.match(tpl, /taskElapsed\(t\)/, "面板没显示任务跑了多久");
  assert.match(tpl, /@click\.stop="emit\('cancel-task', t\.id\)"/, "面板不能取消任务");
  assert.match(tpl, /@click\.stop="emit\('cancel-queue', q\.id\)"/, "面板不能取消队列");
  assert.match(css, /\.task-row\.failed\b/, "失败的任务行没有样式");
});

// 队列任务（2026-11-01 用户定）：「队列」「一般任务」「LLM 生成任务」三个词要在面板上分得开。
//
// 队列 = 一串串行的原子任务（有进度、可取消）；原子任务按大类分组。
// **两层，不是一个列表** —— 队列跑的时候下面同时会有"当前这一步"的原子任务，那不是重复。
test("后台任务面板：队列单独一栏（带进度与取消），原子任务按大类分组", () => {
  const top = readSource("components/ContextRing.vue");
  const app = readSource("App.vue");
  const api = readSource("api/client.ts");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const tpl = top.slice(top.indexOf("<template>")).replace(/<!--[\s\S]*?-->/g, "");

  // ① 队列那一栏：只遍历**没结束**的 `runningQueues`，带 `index/total` 进度
  assert.match(tpl, /v-for="q in runningQueues"/, "浮板里没有正在跑的队列那一栏");
  assert.match(tpl, /第 \{\{ q\.index \}\} \/ \{\{ q\.total \}\} 步/, "队列行没有「第几/共几步」进度");

  // ② 取消按钮：列表本来就只含在跑的，点了把 id 报上去（App 去发请求）
  assert.match(tpl, /class="task-cancel"/, "队列行没有取消按钮");
  assert.match(tpl, /@click\.stop="emit\('cancel-queue', q\.id\)"/, "取消按钮没把队列 id 报上去");
  assert.match(top, /defineEmits(?:\(\[[^\]]*"cancel-queue"|<\{[^}]*"cancel-queue")/, "TopBar 没声明 cancel-queue");
  assert.match(app, /@cancel-queue="cancelQueue"/, "App 没接 cancel-queue");
  assert.match(readSource("composables/useTasks.ts"), /function cancelQueue\(id[^)]*\)/, "App 没有 cancelQueue");
  // 取消完要**立刻**刷一次面板（别等那 2 秒的节拍）
  assert.match(readSource("composables/useTasks.ts"), /api\.cancelQueue\(id\)[\s\S]{0,80}refreshTasks\(\)/, "取消之后没补刷面板");
  assert.match(api, /cancelQueue:\s*\(queueId[^)]*\)\s*=>\s*call<[^>]+>\("POST", `\/tasks\/queues\/\$\{enc\(queueId\)\}\/cancel`\)/,
    "API 客户端的 cancelQueue 路径不对");

  // ③ 大类：按**后端给的 `group`** 分，前端不按 kind 猜
  assert.match(tpl, /class="task-group-head"/, "分组没有小标题");

  // ④ 队列归哪一类由后端给（压缩 = llm），前端别自己判
  assert.ok(!/kind === "compact"/.test(top), "前端在按 kind 判大类 —— 该读 group");

  // 队列与原子任务共用行样式，进度和取消保留自己的样式。
  for (const cls of [".task-row", ".task-progress", ".task-cancel"]) {
    assert.ok(css.includes(cls), `缺少 ${cls} 的样式`);
  }
});

test("任务面板：分段压缩显示一个 Job 和它下面的子 Task，不是平铺一个任务", () => {
  const top = readSource("components/ContextRing.vue");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  const tpl = top.slice(top.indexOf("<template>"));
  assert.match(top, /compact_job: "分段压缩"/, "任务种类表没有 compact_job");
  assert.match(top, /t\.depth > 0/, "子 Task 没有缩进层级");
  assert.match(top, /taskRoleText\(t\)/, "没有 Job / 任务角色牌");
  assert.match(tpl, /class="task-role"/, "任务行没有角色牌");
  assert.match(css, /\.task-row\.child\s*\{[^}]*padding-left/, "子 Task 没有缩进样式");
});

// ── 按停任务（2026-11-01 用户定）────────────────────────────────────
//
// 用户口径：「任务菜单里，我希望有办法取消任务。而且要考虑原子性。如果任务被取消了，
// 那么就相当于没做过。」
//
// 后端那半（原子性）由 `src/backend/internal/server/task_cancel_test.go` 钉着 —— 它会真的
// 掐断一发上游、然后断言库里一条摘要都没多、重提交压的还是同一段。
// 这里只钉**前端这条路接上了没有**：按钮、事件、接口、以及"按不动的按钮不许画"。
test("任务面板：能停的任务有取消按钮，按不动的不画", () => {
  const bar = readSource("components/ContextRing.vue");
  const app = readSource("App.vue");
  const api = readSource("api/client.ts");

  // ① 接口：POST /tasks/{id}/cancel
  assert.match(api, /cancelTask:\s*\(id[^)]*\)\s*=>\s*call<[^>]+>\("POST", `\/tasks\/\$\{enc\(id\)\}\/cancel`\)/,
    "API 客户端没有 cancelTask（或路径不对）");

  // ② 按钮：列表只含正在跑的任务，所以只看 `cancelable`。
  //    ⚠ 不能停的任务（refresh_models）按了没反应 —— 不给它画按钮。
  assert.match(bar, /v-if="t\.cancelable"[^>]*@click\.stop="emit\('cancel-task', t\.id\)"/,
    "任务行没有那颗取消按钮（或条件写漏了）");

  // ③ 事件一路接到 App（emit → 模板 → 处理函数 → 接口）。
  assert.match(bar, /defineEmits(?:\(\[[^\]]*"cancel-task"|<\{[^}]*"cancel-task")/, "TopBar 没声明 cancel-task 事件");
  assert.match(app, /@cancel-task="cancelTask"/, "App 没接 TopBar 的 cancel-task");
  assert.match(readSource("composables/useTasks.ts"), /function cancelTask\(id[^)]*\)/, "App 没有 cancelTask");
  assert.match(readSource("composables/useTasks.ts"), /api\.cancelTask\(id\)/, "cancelTask 没调接口");

  // ④ 被取消的压缩**不是失败也不是完成** —— 界面上得说清"一条都没写，重提交还是压同一段"。
  //    不加这一支，`canceled` 会掉进"压缩完成"那条分支（因为它非 running 非 error），
  //    于是按停之后弹一句"压缩完成" —— 那是假的。
  const history = readSource("composables/useHistoryActions.ts");
  const poll = history.match(/async function pollCompact\([^)]*\)[\s\S]*?\n  \}/)?.[0] ?? "";
  assert.match(poll, /c\.state === "canceled"/, "压缩轮询没认 canceled 状态");
  assert.ok(poll.indexOf('"canceled"') < poll.indexOf("压缩完成"),
    "canceled 那一支必须排在压缩完成前面（否则被当成功）");
});

test("上下文圆环的请求体覆盖面板：无外层花括号、验证/保存、App 落库", () => {
  const top = readSource("components/ContextRing.vue");
  const app = readSource("App.vue");
  assert.match(top, /value="overrides">请求体覆盖/, "圆环面板没有请求体覆盖 tab");
  assert.match(top, /class="ctx-overrides-input"/, "没有 JSON 输入框");
  assert.match(top, /省略外层花括号/, "没有说明不用花括号");
  assert.match(top, /function parseOverrides\(/, "没有本地解析");
  assert.match(top, /props\.saveRequestOverrides\(parsed\)/, "保存没有使用请求体覆盖回调");
  const actionsSrc = readSource("composables/useSessionActions.ts");
  const ring = componentTag(app, "ContextRing");
  assert.match(ring, /:save-request-overrides="saveRequestOverrides"/, "App 没有传入保存请求体覆盖的回调");
  assert.match(ring, /:status="[^"]+"/, "App 没有将当前状态传给上下文环");
  assert.doesNotMatch(top, /\bsetStatus\b|\bsetOverridesSaved\b/, "上下文环还留着命令式状态同步入口");
  assert.match(actionsSrc, /request_overrides: overrides/, "保存没有 PATCH request_overrides");
});
