import { strict as assert } from "node:assert";
import { test } from "node:test";
import { whoText, sessionTitle } from "../src/utils/format.ts";
import { busySessionIds } from "../src/utils/tasks.ts";
import { readSource, readGlobalCss } from "./helpers/contractSource.ts";

test("whoText / sessionTitle：两处回退档各就各位", () => {
  assert.equal(whoText("p", "m"), "p/m");
  assert.equal(whoText("", ""), "未知模型");
  assert.equal(whoText("", "", "未选模型"), "未选模型");
  assert.equal(sessionTitle("", true), "新对话");
  assert.equal(sessionTitle("", false), "新会话");
  assert.equal(sessionTitle("  标题  "), "标题");
});

// 创建副本 / 导出 JSON 2026-11-04 从会话设置面板挪到左栏「选项」浮板。
// 会话设置面板只留设置本身；浮板承担四条动作：设置 / 副本 / 导出 / 删除。
test("创建会话副本：请求使用会话 ID，完成后打开新会话", () => {
  const api = readSource("api/client.ts");
  assert.match(api, /copySession:\s*\(id[^)]*\)\s*=>\s*call<[^>]+>\("POST", `\/sessions\/\$\{enc\(id\)\}\/copy`\)/,
    "API 客户端没有 copySession（或路径不对）");
  const actionsSrc = readSource("composables/useSessionActions.ts");
  assert.match(actionsSrc, /enterSession\(fresh\.id\)/, "复制完之后没进副本");
  assert.match(actionsSrc, /refreshSessionsBar\(\)/, "复制完之后没刷左栏（副本不出现）");
});

test("会话列表：收藏切换在选项菜单，星标仅作已收藏状态", () => {
  const bar = readSource("components/SessionBar.vue");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.ok(!/s\.messages|relativeTime|updated_at/.test(bar), "会话条目还在显示条数/日期元数据");
  assert.match(bar, /v-html="ICONS\.more"/, "会话选项键没有图标");
  assert.ok(!/v-html="ICONS\.x"/.test(bar), "行内还留着关闭 ×");
  assert.ok(!/class="close"/.test(bar), "行内还留着关闭键");
  assert.equal((bar.match(/class="item-btn"/g) || []).length, 1, "一行不该再有多枚操作键");
  assert.ok(!bar.includes("favorite-btn"), "收藏按钮仍占据标题宽度");
  assert.match(bar, /v-if="s\.favorite" class="favorite-indicator"/, "未收藏行仍会渲染星标");
  assert.match(bar, /menuFavorite \? '取消收藏' : '收藏对话'/, "选项菜单没有按当前状态提供收藏切换");
  assert.match(bar, /emit\(['"]favorite-change['"], menu\.id, !menuFavorite\)/, "菜单切换没有复用收藏保存事件");
  assert.match(css, /#sessions-bar \.favorite-indicator\s*\{[^}]*color:\s*var\(--md-favorite\)/, "收藏星标没有使用黄色主题色");
});

// 左栏行内环（2026-11-05 用户定）：一条会话有任务在跑，会话列表那一行就得有反应。
//
// 判定只在一处（`utils/tasks.ts`）：顶栏环心、任务面板、左栏行内环吃同一份 `/tasks` 快照。
// 这条钉两件最容易错的事：**已完成的不算**（面板还会把它列一阵子）、**队列踩着的会话也算**
// （两步之间服务端可能短暂地没有原子任务，只看 tasks 会让环一闪一闪）。
test("忙碌会话：只认还在跑的任务，队列当前那一步也算", () => {
  const board = {
    running: 3,
    tasks: [
      { id: "t1", session: "a", finished_at: null }, // 跑着 ⇒ a
      { id: "t2", session: "b", finished_at: 123 },  // 已收尾 ⇒ 不算
      { id: "t3", session: null, finished_at: null }, // refresh_models 不绑会话 ⇒ 不算
      { id: "t4", session: "a", finished_at: null }, // 同一条会话两个任务 ⇒ 去重
    ],
    queues: [
      { id: "q1", state: "进行中", current: { session_id: "c" } },
      { id: "q2", state: "成功", current: { session_id: "d" }, finished_at: 9 }, // 已结束 ⇒ 不算
      { id: "q3", state: "进行中" }, // 两步之间没有 current ⇒ 不硬加
    ],
  };
  assert.deepEqual(busySessionIds(board).sort(), ["a", "c"]);
  assert.deepEqual(busySessionIds(null), [], "读不到面板 ⇒ 空，不是崩溃");
  assert.deepEqual(busySessionIds({}), [], "空面板 ⇒ 空");
});

test("忙碌会话接到左栏：同一拍、读不到就清空、行上有环且会转", () => {
  const app = readSource("App.vue");
  const bar = readSource("components/SessionBar.vue");
  const css = readGlobalCss();

  assert.match(app, /:busy-ids="busyIds"/, "没把忙碌会话传给左栏");
  assert.match(readSource("components/SidebarBusy.vue"), /class="session-busy"/, "没有行内环元素");
  assert.match(css, /@keyframes session-busy-spin/, "环没有转起来的动画");
  assert.match(css, /prefers-reduced-motion[\s\S]{0,300}session-busy[\s\S]{0,120}animation: none/, "reduced-motion 下没关动画");
});

// 悬停/触摸预取 + 开屏并行（2026-11-05）：
//   · 桌面停 140ms 才算意图（扫过列表不乱发）；触屏/键盘立即；
//   · 同一屏单飞（悬停后马上点下去只发一遍）；并发最多 3；
//   · boot 的探活与首批 chat/sessions 并行，且 warm 用的是**第一个候选**（不是 apiBase() 的 8787 默认）。
test("悬停预取与开屏并行：意图触发、单飞、上限、warm 用首选候选", () => {
  const app = readSource("App.vue");
  const windowSrc = readSource("composables/useSessionWindow.ts");
  const bar = readSource("components/SessionBar.vue");
  const client = readSource("api/client.ts");

  assert.match(bar, /@touchstart\.passive="prefetchNow\(s\)"/, "触屏没有预取");
  assert.match(bar, /@focusin="prefetchNow\(s\)"/, "键盘 focus 没有预取");
  assert.match(app, /@prefetch="prefetchSession"/, "App 没接预取事件");
  assert.match(windowSrc, /function prefetchSession\([^)]*\)/, "没有 prefetchSession");
  assert.match(windowSrc, /PREFETCH_MAX_ACTIVE/, "预取没有并发上限");
  assert.match(windowSrc, /const tailInflight = new Map</, "同一屏没有单飞（悬停后马上点会发两遍）");
  assert.match(app, /const warmApi = createApi\(\{ base: firstBase \}\)/, "boot 没有并行预热首批数据");
  assert.match(app, /if \(winner === firstBase\) \{\s*\[chatCfg, sessions\] = await warm;/, "warm 结果没被用上（或候选没对上就吃了错误基址的数据）");
  assert.match(client, /timeout = 8000/, "探活没有超时（黑洞地址会把启动按住）");
  assert.match(client, /GET_TIMEOUT_MS = 20000/, "GET 没有超时上限");
});

test("会话列表：忙碌、加载与选中反馈", () => {
  const bar = readSource("components/SessionBar.vue");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");

  assert.match(css, /\.session-item::after \{[^}]*opacity:\s*0/, "会话行没有状态层");
  assert.match(css, /\.session-item:hover::after \{[^}]*--md-state-hover/, "没有 MD3 hover 状态层");
  assert.match(css, /\.session-item\.sel \{[^}]*background:\s*var\(--md-secondary-container\)/, "选中行不是 secondary-container");

  // 忙碌环：SVG + 旋转 + dash（MD3 indeterminate），reduced-motion 停转
  const busy = readSource("components/SidebarBusy.vue");
  assert.match(busy, /<svg[^>]*class="session-busy"/, "忙碌态不是 SVG 环");
  assert.match(busy, /session-busy-arc/, "忙碌环没有 dash 弧");
  assert.match(css, /@keyframes session-busy-dash/, "忙碌环没有 dash 动画");
  assert.match(css, /prefers-reduced-motion[\s\S]{0,400}session-busy[\s\S]{0,160}animation:\s*none/, "reduced-motion 下没关忙碌环");

  // 加载：骨架 + 顶部 linear progress，且 App 真的喂了状态
  assert.match(bar, /v-if="loading && !sessions\.length" class="session-skeleton"/, "首次加载没有骨架");
  assert.match(css, /@keyframes session-skeleton-shimmer/, "骨架没有 shimmer");
  assert.match(bar, /v-if="refreshing" class="md-linear-progress"/, "后台刷新没有 linear progress");
  assert.match(css, /@keyframes md-linear-progress/, "linear progress 没有动画");
  // 它只是状态：绝对定位在栏头里，出现/消失不许顶动下面的新建按钮与整列会话
  assert.match(css, /#sessions-bar \.bar-head \{ position:\s*relative; \}/, "刷新条没有包含块（栏头没定位）");
  assert.match(css, /#sessions-bar \.md-linear-progress \{ position:\s*absolute/, "刷新条又回到流内（进站点会顶动左栏）");
  assert.match(bar, /v-html="ICONS\.plus"/, "新建按钮没有用图标（还是文字加号）");
  const app = readSource("App.vue");
  assert.match(app, /:loading="sessionsLoading"/, "没把加载态传给左栏");
  assert.match(app, /:refreshing="sessionsRefreshing"/, "没把刷新态传给左栏");
});
