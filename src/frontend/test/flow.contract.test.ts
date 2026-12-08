import { strict as assert } from "node:assert";
import { test } from "node:test";
import type { FlowGraph, FlowNode } from "../src/api/flow.generated.ts";
import {
  emptyFlowGraph,
  flowDebugSteps,
  flowIssues,
  flowSourceType,
  flowTargetType,
  formatDebugPayload,
  formatFlowText,
  trimMessages,
} from "../src/utils/flow.ts";
import { FLOW_NODE_SPECS, flowInputPorts, flowOutputPorts } from "../src/utils/flowSpecs.ts";
import { componentTag, readSource, readGlobalCss } from "./helpers/contractSource.ts";

// 2026-11-11：新建智能体时选传统 / FlowAgent；FlowAgent 的流程页是第一版节点编辑器。
test("FlowAgent：端口有类型，且每个端点只许一条线", () => {
  const input: FlowNode = { id: "in", type: "input", position: { x: 0, y: 0 }, data: {} };
  const history: FlowNode = { id: "h", type: "history", position: { x: 0, y: 0 }, data: {} };
  const llm: FlowNode = { id: "l", type: "llm", position: { x: 0, y: 0 }, data: { prompts: [{ id: "p1", role: "system", content: "x" }, { id: "h1", kind: "history" }] } };
  const join: FlowNode = { id: "j", type: "join", position: { x: 0, y: 0 }, data: { inputs: ["in-1", "in-2"] } };
  const trim: FlowNode = { id: "t", type: "trim", position: { x: 0, y: 0 }, data: { mode: "tail", count: 2 } };
  const merge: FlowNode = { id: "m", type: "merge", position: { x: 0, y: 0 }, data: { inputs: ["in-1", "in-2"] } };
  // 节点结构必须先登记 NodeSpec：新增节点不允许只写模板/switch。
  assert.deepEqual(Object.keys(FLOW_NODE_SPECS).sort(), [
    "assemble", "debug", "history", "input", "join", "judge", "llm", "merge", "output", "text", "trim",
  ]);
  for (const spec of Object.values(FLOW_NODE_SPECS)) {
    assert.ok(spec.label && spec.badge && spec.hint, `${spec.type} 缺少显示元信息`);
    assert.ok(Array.isArray(spec.inputs({ id: "x", type: spec.type, position: { x: 0, y: 0 }, data: {} })), `${spec.type} inputs 不是数组`);
    assert.ok(Array.isArray(spec.outputs({ id: "x", type: spec.type, position: { x: 0, y: 0 }, data: {} })), `${spec.type} outputs 不是数组`);
  }
  assert.equal(flowSourceType(input, "out"), "string");
  assert.equal(flowSourceType(history, "out"), "messages");
  assert.equal(flowSourceType(trim, "out"), "messages");
  assert.equal(flowTargetType(trim, "in"), "messages");
  assert.equal(flowSourceType(merge, "out"), "messages");
  const textView = formatFlowText({ version: 1, nodes: [input, llm, { id: "out", type: "output", position: { x: 3, y: 4 }, data: {} }], edges: [{ id: "te", source: "l", sourceHandle: "text", target: "out", targetHandle: "text" }] });
  assert.match(textView, /l \[调用 LLM\]/, "文本视图缺节点");
  assert.match(textView, /text → out:text/, "文本视图缺连接");
  assert.equal(flowTargetType(merge, "in-1"), "messages");
  assert.equal(flowSourceType(llm, "reasoning"), "string");
  assert.equal(flowSourceType(llm, "text"), "string");
  assert.equal(flowSourceType(join, "out-1"), "string");
  assert.equal(flowTargetType(llm, "history-h1"), "messages");
  assert.equal(flowTargetType(llm, "prompt-p1"), "string");
  assert.equal(flowTargetType(join, "in-1"), "string");
  assert.equal(flowTargetType({ id: "out", type: "output", position: { x: 0, y: 0 }, data: {} }, "text"), "string");
  assert.equal(flowTargetType({ id: "out", type: "output", position: { x: 0, y: 0 }, data: {} }, "reasoning"), "string");
  const graph: FlowGraph = {
    version: 1,
    nodes: [input, history, trim, llm, join, { id: "out", type: "output", position: { x: 0, y: 0 }, data: {} }],
    edges: [
      { id: "e1", source: "in", sourceHandle: "out", target: "l", targetHandle: "prompt-p1" },
      { id: "e2", source: "h", sourceHandle: "out", target: "t", targetHandle: "in" },
      { id: "e2b", source: "t", sourceHandle: "out", target: "l", targetHandle: "history-h1" },
      { id: "e3", source: "l", sourceHandle: "text", target: "j", targetHandle: "in-1" },
      { id: "e4", source: "l", sourceHandle: "reasoning", target: "j", targetHandle: "in-2" },
      { id: "e5", source: "j", sourceHandle: "out-1", target: "out", targetHandle: "text" },
    ],
  };
  assert.deepEqual(flowIssues(graph), []);
  graph.edges.push({ id: "e6", source: "in", sourceHandle: "out", target: "j", targetHandle: "in-2" });
  assert.ok(flowIssues(graph).some((x) => x.includes("一个出口只能接一条线")));
  assert.ok(flowIssues(graph).some((x) => x.includes("一个入口只能接一条线")));
  const msgs = [{ role: "user", content: "1" }, { role: "assistant", content: "2" }, { role: "user", content: "3" }];
  assert.deepEqual(trimMessages(msgs, "tail", 2).map((m) => m.content), ["2", "3"]);
  assert.deepEqual(trimMessages(msgs, "head", 2).map((m) => m.content), ["1", "2"]);
  assert.deepEqual(trimMessages(msgs, "drop-head", 1).map((m) => m.content), ["2", "3"]);
  assert.deepEqual(trimMessages(msgs, "drop-tail", 1).map((m) => m.content), ["1", "2"]);
  const badTrim: FlowGraph = { version: 1, nodes: [input, { ...trim, data: { mode: "tail", count: 0 } }, { id: "out", type: "output", position: { x: 0, y: 0 }, data: {} }], edges: [] };
  assert.ok(flowIssues(badTrim).some((x) => x.includes("裁剪条数")));
  const badRole: FlowGraph = { version: 1, nodes: [input, { ...trim, data: { roles: ["narrator"] } }, { id: "out", type: "output", position: { x: 0, y: 0 }, data: {} }], edges: [] };
  assert.ok(flowIssues(badRole).some((x) => x.includes("未知的角色")));
  const mergeGraph: FlowGraph = { version: 1, nodes: [history, merge, { ...llm, data: { prompts: [{ id: "h1", kind: "history" }] } }, { id: "out", type: "output", position: { x: 0, y: 0 }, data: {} }], edges: [
    { id: "me1", source: "h", target: "m", targetHandle: "in-1" },
    { id: "me2", source: "m", target: "l", targetHandle: "history-h1" },
  ] };
  assert.ok(!flowIssues(mergeGraph).some((x) => x.includes("端口类型不匹配")), "history → merge → LLM 应类型匹配");
});

test("FlowAgent：新建菜单两种类型，流程编辑器有输入/LLM/拼接和复制节点", () => {
  const settings = readSource("components/SettingsModal.vue");
  const editor = readSource("components/AgentEditor.vue");
  const flow = readSource("components/FlowEditor.vue");
  const flowNode = readSource("components/FlowNode.vue");
  assert.match(settings, /startNewAgent\('prompt'\)/, "新建菜单没有传统智能体");
  assert.match(settings, /startNewAgent\('flow'\)/, "新建菜单没有 FlowAgent");
  assert.match(settings, /<FlowAgent|FlowAgent/, "菜单没有 FlowAgent 文案");
  assert.match(editor, /agentKind === 'flow'/, "AgentEditor 没按类型切换页签");
  assert.match(flow, /<VueFlow/, "没有 Vue Flow 画布");
  const css = readGlobalCss();
  assert.match(css, /\.flow-canvas \.vue-flow__node \{[^}]*background:\s*transparent !important/, "Vue Flow 外层白底没剥掉（输入/输出节点会套白框）");
  assert.match(css, /\.flow-canvas \.vue-flow__controls-button \{[^}]*background:\s*var\(--md-surface-container-high\)/, "画布控制键没跟 MD3 主题");
  assert.match(flow, /class="flow-fullscreen-btn/, "流程编辑器没有网页全屏按钮");
  assert.match(flow, /class="flow-canvas-add"/, "画布左上没有添加节点按钮");
  assert.match(flow, /class="flow-canvas-actions"/, "画布右上没有面板开关");
  assert.match(flow, /class="flow-node-sidebar"/, "没有右侧节点侧栏");
  assert.match(flow, /formatFlowText/, "节点侧栏没有文本视图");
  assert.match(flow, /flow-text-outline/, "文本视图没有渲染区域");
  assert.match(flow, /:class="\{ selected: row\.id === selectedNodeId, active: row\.id === activeNodeId \}"/, "节点侧栏没有活跃节点态");
  assert.match(flow, /class="flow-bottom"/, "没有底部调试栏");
  assert.match(flow, /@click="toggleBottom\('test'\)"/, "底栏按钮没有接测试面板");
  assert.match(css, /\.flow-node-sidebar, \.flow-bottom \{[^}]*position:\s*absolute/, "侧栏/底栏没有浮在画布上");
  assert.match(flow, /@wheel="onPanelWheel"/, "调试面板没有接管滚轮，画布会抢滚动");
  assert.match(flow, /function onPanelWheel/, "调试面板没有自己的滚动处理");
  assert.match(flow, /flowDebugSteps/, "调试面板没有结构预演数据");
  assert.match(flow, /发送测试/, "流程编辑器没有测试发送按钮");
  assert.match(flow, /api\.testFlow/, "测试发送没接后端");
  assert.match(flowNode, /class="flow-node-test"/, "节点悬停没有测试 I/O 浮层");
  assert.match(flowNode, /@wheel\.stop/, "节点测试面板没有接管滚轮");
  assert.match(css, /\.flow-node-test \{[^}]*pointer-events:\s*auto/, "节点测试面板不能滚动");
  assert.match(css, /\.flow-canvas \.flow-node \.vue-flow__handle \{[^}]*z-index:\s*55/, "端口会被节点边框盖住");
  assert.match(flowNode, /class="flow-output-inputs"/, "输出节点没有正文/思考两个输入");
  assert.match(flowNode, /id="reasoning"[\s\S]*id="text"|id="text"[\s\S]*id="reasoning"/, "输出节点缺少正文/思考端口");
  assert.match(flowNode, /hovered \|\| selected/, "选中节点时调试信息不会持久显示");
  assert.match(flowNode, /class="flow-node-delete/, "节点没有删除按钮");
  assert.match(flowNode, /id="reasoning"/, "LLM 节点没有思考出口");
  assert.match(flowNode, /history-\$\{prompt\.id\}/, "LLM 节点没有历史条目输入孔");
  assert.equal(FLOW_NODE_SPECS.join.label, "拼接和复制", "拼接节点没有改名为拼接和复制");
  assert.match(flowNode, /class="flow-join-inputs"/, "拼接和复制节点没有多输入端口");
  assert.match(flowNode, /addJoinInput/, "拼接节点不能增加输入端口");
  assert.match(flowNode, /addJoinOutput/, "拼接节点不能增加输出端口");
  assert.match(flowNode, /class="flow-join-outputs"/, "拼接节点没有输出端口区");
  assert.match(flowNode, /joinSeparator/, "拼接节点没有分隔符设置");
  assert.match(flowNode, /分隔符/, "拼接节点没有分隔符标签");
  assert.match(flowNode, /flow-prompt-history/, "history 条目没有独立外观");
  assert.match(flowNode, /addHistory/, "LLM 节点不能添加历史条目");
  assert.match(flowNode, /flow-llm-model/, "LLM 节点没有 AI 模型选择框");
  assert.match(flowNode, /maxRetry/, "LLM 节点没有失败重试参数");
  assert.match(flowNode, /max_retry/, "LLM 节点没有写入 max_retry");
  assert.match(css, /\.flow-llm-retry/, "失败重试行没有样式");
  assert.match(flowNode, /flow-node-resizer/, "LLM 节点没有高度调节柄");
  assert.match(css, /\.flow-node-llm \{[^}]*width:\s*21em/, "LLM 卡片宽度没有固定");
  assert.doesNotMatch(flowNode, /props\.data\.width\s*=/, "LLM 卡片仍在改宽度");
  assert.match(flowNode, /props\.data\.height\s*=/, "LLM 卡片没有高度持久化");
  assert.match(flowNode, /flow-prompt-role-label[^>]*>Role:</, "Role 前面没有标签");
  assert.match(css, /\.flow-prompt-role \{[^}]*width:\s*6\.2em/, "Role 选择器没有收窄");
  assert.match(css, /\.flow-prompt-role \{[^}]*height:\s*1\.8em/, "Role 选择器纵向没有收窄");
  assert.match(css, /\.flow-node-llm \.flow-prompt-list \{[^}]*max-height:\s*none/, "Prompt 列表没有占满卡片");
  assert.match(css, /\.flow-llm-outputs \{[^}]*margin-top:\s*auto/, "思考/正文没有贴到卡片底部");
  assert.match(flow, /:nodes-draggable="editable"/, "运行中仍允许拖节点");
  assert.match(flow, /:nodes-connectable="editable"/, "运行中仍允许连线");
  assert.match(flow, /:edges-updatable="editable"/, "运行中仍允许改边");
  assert.ok(!/flow-run-pane/.test(readSource("components/PayloadBar.vue")), "旧的 FlowAgent 载荷 tab 还在");
  assert.match(flowNode, /flow-trim-controls/, "裁剪节点没有配置控件");
  assert.match(flowNode, /id="user"/, "输出节点没有用户消息输入端口");
  assert.match(flowNode, /flow-text-value/, "纯文本节点没有常量输入框");
  assert.match(flowNode, /flow-judge-controls/, "JEV 判断节点没有配置面板");
  assert.match(flowNode, /flow-node-state/, "节点没有运行状态显示");
  assert.match(flowNode, /flow-enabled-row/, "LLM 节点没有 bool enabled 输入");
  assert.match(flowNode, /id="state"/, "JEV 判断节点没有场景状态输入");
  assert.match(flowNode, /type === 'text'/, "纯文本节点没有渲染分支");
  assert.match(flowNode, /getComputedStyle\(node\)\.height/, "拖拽缩放没有用 CSS 像素高度（会被画布缩放放大/缩小）");
  assert.match(flowNode, /rect\.height \/ base/, "拖拽位移没有按画布缩放换算");
  assert.match(flowNode, /pointerToBottom/, "缩放没有让底边贴住鼠标");
  assert.ok(!/userPrompt|flow-user-output|user_output/.test(flowNode), "用户消息还残留在独立节点里");
  assert.match(flowNode, /trimRoles/, "裁剪节点没有角色过滤");
  assert.match(flow, /function removePort/, "删除端口没有同步删除相连边");
  assert.match(flow, /provide\("flowRemovePort"/, "没有把删除端口的回调交给节点");
  assert.match(flowNode, /removeJoinInput/, "拼接节点不能移除输入");
  assert.match(flowNode, /removeJoinOutput/, "拼接节点不能移除输出");
  assert.match(flowNode, /removeMergeInput/, "拼接 messages 节点不能移除输入");
  assert.match(flowNode, /flow-merge-inputs/, "拼接 messages 节点没有多输入端口");
  assert.match(flowNode, /addMergeInput/, "拼接 messages 节点不能加输入");
  assert.match(flowNode, /TRIM_MODES/, "裁剪节点没有裁剪方式下拉");
  assert.match(flowNode, /trimSummary/, "裁剪节点没有摘要");
  assert.match(flowNode, /id="text"/, "LLM 节点没有正文出口");
  assert.match(flowNode, /每行自己的左侧输入孔|prompt-\$\{prompt\.id\}/, "Prompt 条目没有独立输入孔");
  assert.ok(flowDebugSteps(emptyFlowGraph()).length >= 2, "空图没有调试步骤");
  assert.match(css, /\.flow-editor\.expanded \{[^}]*position:\s*fixed/, "网页全屏没有铺满 #app");
  assert.match(css, /\.flow-editor\.expanded \.flow-main \{[^}]*flex:\s*1 1 auto/, "全屏时 flow-main 没有吃掉剩余高度");
  assert.match(css, /\.flow-canvas-actions \{[^}]*display:\s*flex/, "画布工具开关没有布局");
  assert.match(css, /\.flow-node-sidebar, \.flow-bottom \{[^}]*overflow-y:\s*auto/, "侧栏/底栏不能上下滚动");
  assert.match(css, /--flow-history:\s*#f2994a/, "历史类型不是橙色");
  assert.match(css, /\.flow-port-string\s*\{[^}]*background:\s*var\(--flow-string\)/, "字符串端口没有按数据类型染色");
  assert.match(css, /\.flow-port-bool\s*\{[^}]*background:\s*var\(--flow-bool\)/, "bool 端口没有独立色");
  assert.match(css, /\.flow-port-number\s*\{[^}]*background:\s*var\(--flow-number\)/, "number 端口没有独立色");
  assert.match(css, /\.flow-port-choice|--flow-choice/, "choice 端口没有独立色");
  assert.match(css, /\.flow-edge-bool/, "bool 连线没有独立色");
  assert.match(css, /\.flow-node-is-running\s*\{[^}]*border-color:\s*var\(--md-primary\)/, "激活节点外框不是蓝色");
  assert.match(css, /\.flow-node-is-done\s*\{[^}]*border-color:\s*var\(--tg-ok\)/, "完成节点外框不是绿色");
  assert.ok(!/\.flow-node[^\n]*\{[^}]*border-left:\s*3px/.test(css), "节点卡片还在用左侧色条");
  assert.match(css, /\.flow-node-head \{[^}]*background:\s*var\(--md-surface-container-highest\)/, "节点表头没有最终表面色");
  assert.match(css, /\.flow-node-text \{\s*--flow-node-accent:/, "纯文本节点没有独立强调色");
  assert.match(css, /\.flow-port-messages\s*\{[^}]*background:\s*var\(--flow-history\)/, "messages 端口没有按数据类型染色");
  assert.match(css, /\.v-btn svg\s*\{[^}]*width:\s*1\.45em/, "按钮里的 SVG 没有铺开");
  assert.match(css, /\.flow-node-row\.active/, "活跃节点没有高亮样式");
  assert.match(css, /\.flow-node\.flow-node-history \.vue-flow__handle[^{]*\{[^}]*background:\s*var\(--flow-history\)/, "历史节点端口没被染成历史色");
  assert.match(css, /\.flow-node \.flow-prompt-history \.vue-flow__handle[^{]*\{[^}]*background:\s*var\(--flow-history\)/, "历史条目端口没被染成历史色");
  assert.match(css, /\.flow-panel-test \{[^}]*display:\s*flex/, "测试面板没有独立内容区");
  assert.match(flow, /flow-node-row/, "节点面板没有节点列表");
  assert.match(flow, /flow-panel-tabs/, "底栏没有 测试/调试 tabs");
  assert.match(flow, /<VMenu[\s\S]*flow-add-menu[\s\S]*addNodeItems/, "添加节点不是下拉列表");
  const empty = emptyFlowGraph();
  assert.ok(flowIssues(empty).some((x) => x.includes("输出节点还没有输入")), "空图没有输出连线警告");
  const badPrompt: FlowGraph = {
    version: 1,
    nodes: [
      { id: "in", type: "input", position: { x: 0, y: 0 }, data: {} },
      { id: "a", type: "llm", position: { x: 1, y: 1 }, data: { prompts: [{ id: "p1", role: "tool", content: "x" }] } },
      { id: "out", type: "output", position: { x: 2, y: 2 }, data: {} },
    ],
    edges: [
      { id: "e1", source: "in", target: "a", targetHandle: "prompt-p1" },
      { id: "e2", source: "a", target: "out" },
    ],
  };
  assert.ok(flowIssues(badPrompt).some((x) => x.includes("role 只能是")), "没有拦住非法的 Prompt role");
});

test("FlowAgent：会话输入栏、圆环与工作区接入当前执行", () => {
  const composer = readSource("components/Composer.vue");
  assert.match(composer, /flow\?:\s*boolean/, "输入栏没有 FlowAgent 开关");
  assert.match(composer, /v-if="!flow && thinkingOptions.length"/, "FlowAgent 仍显示推理等级");
  assert.match(composer, /<ToolsMenu[\s\S]*v-if="!flow"/, "FlowAgent 仍显示工具选择");
  const app = readSource("App.vue");
  assert.match(componentTag(app, "Composer"), /:flow="currentAgentIsFlow"/, "App 没把 FlowAgent 状态传给输入栏");
  const topbar = readSource("components/ContextRing.vue");
  assert.match(topbar, /flow\?:\s*boolean/, "顶栏没有 FlowAgent 开关");
  assert.match(topbar, /flowCalls\?:\s*number/, "顶栏没有 FlowAgent 活跃调用数");
  const ring = componentTag(app, "ContextRing");
  assert.match(topbar, /flowCallCount/, "环心没有使用活跃 LLM 调用数");
  assert.match(ring, /:flow-calls="flowCalls"/, "App 没把活跃调用数传给圆环");
  assert.match(ring, /:flow-active-nodes="flowActiveNodes"/, "App 没把活跃节点列表传给圆环");
  assert.match(topbar, /flow-calls-menu/, "FlowAgent 环没有独立弹出面板");
  assert.match(topbar, /flowActiveNodes/, "环面板没有活跃 LLM 节点列表");
  assert.match(ring, /:flow="currentAgentIsFlow"/, "App 没把 FlowAgent 状态传给上下文环");
  const workspace = readSource("components/ContextWorkspace.vue");
  assert.match(workspace, /<FlowWorkspace/, "FlowAgent 工作流页没有接 Flow 编辑器");
  const flowWorkspace = readSource("components/FlowWorkspace.vue");
  assert.match(workspace, /:execution="props\.flowExecution"/, "工作区没有使用共享执行快照");
  assert.match(flowWorkspace, /:node-states="execution\.trace\?\.node_states"/, "工作流没有把节点状态传给编辑器");
  assert.match(flowWorkspace, /:active-node-id="execution\.trace\?\.active_node_id"/, "工作流没有把活跃节点传给编辑器");
  assert.match(workspace, /agent\?:\s*Agent \| null/, "工作流页没有接当前 Agent");
  assert.match(componentTag(app, "ContextWorkspace"), /:agent="currentAgent"/, "App 没把当前 Agent 传给工作流页");
});

// 用户 2026-10-28：「在具体某个 Agent 的设置界面里，我们最好也分 TAB，不然的话，全挤在一起很丑。」
// 分页签这件事**两个地方都要**：VTabs 在，且每个能力各占一页（加能力自动多一页，
// 别写成硬编码的两页 —— 硬编码的那种，加第三个能力时那个能力的开关会悄悄挤在最后一页里）。
test("Agent 编辑器分页签：传统 Agent 是基本/系统提示词，FlowAgent 是基本/流程", () => {
  const editor = readSource("components/AgentEditor.vue");
  assert.match(editor, /\{ id: "base", label: "基本" \}/, "没有「基本」那一页");
  assert.match(editor, /const tab = ref\(agentKind\.value === "flow" \? "flow" : "base"\)/, "FlowAgent 打开时没有默认落在流程页");
  const flowAt = editor.indexOf('{ id: "flow", label: "流程" }');
  const baseAt = editor.indexOf('{ id: "base", label: "基本" }');
  assert.ok(flowAt > 0 && baseAt > flowAt, "FlowAgent 的「流程」不在最左");
  assert.match(editor, /\.\.\.ABILITY_IDS\.map\(\(id\) => \(\{ id, label: ABILITY_LABELS\[id\] \?\? id \}\)\)/,
    "能力那几页该由 ABILITY_IDS 生成（加能力自动多一页）");
  // 三个分区都在真正的 VTabsWindowItem 里（翻页不丢已填的东西）
  assert.match(editor, /<VTabsWindowItem value="base">/, "基本那一页没有 tabpanel");
  assert.match(editor, /<VTabsWindowItem v-if="agentKind !== 'flow'" value="prompt">/, "传统 Agent 的系统提示词页没有 tabpanel");
  assert.match(editor, /<VTabsWindowItem v-if="agentKind === 'flow'" value="flow"(?: class="[^"]*")?>/, "FlowAgent 的流程页没有 tabpanel");
  assert.match(editor, /<FlowEditor v-model:graph="flowGraph"/, "流程页没有接 Vue Flow 编辑器");
  assert.match(editor, /<VTabsWindowItem v-if="agentKind !== 'flow'" v-for="id in ABILITY_IDS"/, "能力页签没有对 FlowAgent 关闭");
  assert.match(editor, /FlowAgent 暂不支持起标题\/压缩这些能力/, "FlowAgent 能力页签的说明没写");
  // 保存行在页签**外面**：哪一页都能存（藏在某一页里的那种，翻到别的页就找不到保存了）
  const saveAt = editor.indexOf(">保存<");
  const windowEnd = editor.indexOf("</VTabsWindow>");
  assert.ok(saveAt > windowEnd, "保存行该在页签分区外面（否则只在某一页能看见）");
});

// 2026-11-13：会话工作流的 Flow 面板只读；编辑必须跳到对应 Agent 的流程页。
test("工作流 tab 只读展示执行；编辑入口跳到该 Agent 的流程页", () => {
  const context = readSource("components/ContextWorkspace.vue");
  const workspace = readSource("components/FlowWorkspace.vue");
  const editor = readSource("components/FlowEditor.vue");
  const settings = readSource("components/SettingsModal.vue");
  const app = readSource("App.vue");
  const css = readGlobalCss();

  assert.match(workspace, /<FlowEditor[\s\S]*?\breadonly\s+:trace-steps=/, "会话工作流没有强制只读");
  assert.match(context, /@edit-agent="\(id\) => emit\('edit-flow-agent', id\)"/, "工作流没把编辑请求往上报");
  assert.match(workspace, /@click="emit\('edit-agent', props\.agent\.id\)"/, "没有「编辑助手流程」按钮");
  assert.match(workspace, /:trace-steps="execution\.trace\?\.steps"/, "只读视图没把真实执行步骤传给画布");
  assert.match(editor, /readonly\?: boolean/, "FlowEditor 没有只读 prop");
  assert.match(editor, /v-if="!readonly" class="flow-canvas-add"/, "只读时仍显示添加节点");
  assert.match(editor, /class="flow-trace-panel"/, "只读时没有执行记录面板");
  assert.match(settings, /focusAgentId\?: string/, "设置页没有精确定位 Agent 的入口");
  assert.match(settings, /focusRequestedAgent\(\)/, "设置页没有定位并打开目标 Agent");
  assert.match(settings, /flow-agent-open/, "设置页没有流程全屏模式");
  assert.match(app, /openAgentFlow/, "App 没有接工作流的编辑跳转");
  assert.match(css, /#settings-view\.flow-agent-open \.settings-body/, "流程全屏没有布局规则");
});

// FlowAgent 的 output.user 会改写用户消息，所以“用同一输入再摇一版”不成立。
// 它的动作必须叫「重新生成」，走普通 turn（任务环 / flow trace 都更新），不建候选列表。
test("FlowAgent 用重新生成：没有候选位次，走 regenerate 接口", () => {
  const app = readSource("App.vue");
  const bubble = readSource("components/MessageBubble.vue");
  const editor = readSource("components/MessageEditor.vue");
  const client = readSource("api/client.ts");

  assert.match(app, /async function regenerateNow/, "App 没有 FlowAgent 重新生成入口");
  assert.match(app, /api\.regenerate\(sid\)/, "重新生成没有走 /regenerate");
  assert.match(app, /@regenerate="regenerateNow"/, "气泡的重新生成事件没接");
  assert.match(app, /currentAgentIsFlow \? null : \(row\.msg\.messageId/, "FlowAgent 仍显示重摇候选位次");
  assert.match(bubble, /emit\('regenerate', messageId\)/, "FlowAgent 按钮没发 regenerate");
  assert.match(editor, /保存并重新生成/, "编辑器没有区分重新生成");
  assert.match(client, /regenerate:\s*\(id[^)]*\)\s*=>\s*call<[^>]+>\("POST", `\/sessions\/\$\{enc\(id\)\}\/regenerate`/, "API 没有 regenerate");
});

// 2026-11-13 用户报：左侧连接点被节点框盖住；hover 时连接点位移；左侧色条难看。
test("Flow 节点：左侧连接点外移、hover 不位移、标题栏不再画左边色条", () => {
  const css = readGlobalCss();
  assert.match(css, /\.flow-node \.vue-flow__handle-left \{\s*left:\s*calc\(-1 \* var\(--flow-pad-x/, "左侧 Handle 没抵消节点内边距");
  assert.match(css, /\.flow-node \.vue-flow__handle-right \{\s*right:\s*calc\(-1 \* var\(--flow-pad-x/, "右侧 Handle 没抵消节点内边距");
  assert.match(css, /\.flow-canvas \.vue-flow__handle:hover \{\s*filter:/, "Handle hover 没有改成不位移的反馈");
  assert.ok(!/\.vue-flow__handle:hover\s*\{[^}]*transform:/.test(css), "Handle hover 还在用 transform（会错位）");
  assert.ok(!/\.flow-node-head\s*\{[^}]*inset 3px|\.flow-node-head\s*\{[^}]*border-left/.test(css), "标题栏还在画左侧色条");
  assert.ok(!/\.flow-prompt-row[^}]*border-left/.test(css), "Prompt 行还在画左侧色条");
});

test("LLM 节点：内部字体/控件统一 token；按钮统一小号 outlined", () => {
  const node = readSource("components/FlowNode.vue");
  const css = readGlobalCss();
  assert.match(css, /\.flow-node \{\s*--flow-font:\s*calc\(10px[^}]*--flow-control-height:\s*calc\(26px[^}]*--flow-button-height:\s*calc\(18px/, "节点没有统一的字体/控件 token");
  assert.match(css, /\.flow-node \.flow-prompt-content \.v-field__input\s*\{[^}]*font-size:\s*var\(--flow-font\)/, "Prompt 正文没有吃统一字号");
  assert.match(css, /\.flow-node \.v-btn\s*\{[^}]*font-size:\s*var\(--flow-font\)/, "节点按钮没有吃统一字号");
  assert.match(css, /\.flow-node \.v-btn\s*\{[^}]*border:\s*1px solid/, "节点按钮没有轮廓");
  assert.match(node, /VNumberInput/, "数字输入没有用带上下增减的控件");
  assert.ok(!/variant="text"/.test(node), "FlowNode 还有平铺 text 按钮");
});

// 2026-11-14 用户定：动态入口不能只是行左侧一颗没有名字的圆点。
// 一个最小单元 = 一个端口行：Handle + 可读标签 + 可选类型/role + 删除。
test("Flow 端口行：Handle 与标签同源，删除单元同时删端口", () => {
  const node = readSource("components/FlowNode.vue");
  const row = readSource("components/FlowPortRow.vue");
  const css = readGlobalCss();

  assert.match(row, /class="flow-port-row"/, "端口行没有统一根类");
  assert.match(row, /:data-port-id="id"/, "端口行没有暴露稳定的端口 id");
  assert.match(row, /class="flow-port-label"/, "端口行没有可读标签");
  assert.match(row, /class="flow-port-meta"/, "端口行没有类型/role 元信息");
  assert.match(row, /<Handle[^>]*:id="id"/, "端口行没有把 Handle 绑到同一个 id");
  assert.match(row, /emit\(['"]remove['"]\)/, "端口行没有删除事件");

  assert.match(node, /<FlowPortRow\b/, "FlowNode 没用统一端口行");
  assert.ok(!/<Handle/.test(node), "FlowNode 还在直接摆 Handle");
  assert.match(node, /:label="promptLabel\(prompt, index\)"/, "Prompt 行没有显示序号标签");
  assert.match(node, /:root-class="prompt\.kind === 'history' \? 'flow-prompt-history' : 'flow-prompt-row'"/, "Prompt/历史行失去独立外观");
  assert.match(node, /removePort\(props\.id, promptPort\(prompt\), "target"\)/, "删除 Prompt 没有同时删相连边");
  assert.match(node, /newUnitID\("p"\)/, "新 Prompt 没有铸稳定单元 id");
  assert.match(css, /\.flow-node \.flow-port-row \{[^}]*flex:\s*none/, "端口行会被 flex 压扁");
});

// 2026-11-14 用户报：LLM 节点左侧入口看不见但能连；Prompt 文本框被压成一行。
test("Flow 节点：滚动列表不裁 Handle；Textarea 恢复自动高度", () => {
  const css = readGlobalCss();
  assert.match(css, /\.flow-node \.flow-prompt-list \{[^}]*margin-left:\s*-1\.4em[^}]*padding-left:\s*1\.4em/, "Prompt 滚动列表会把左侧 Handle 裁掉");
  assert.match(css, /\.flow-node \.v-textarea \.v-field \{[^}]*height:\s*auto/, "Textarea 仍被固定字段高度裁切");
  assert.match(css, /\.flow-node \.flow-prompt-content \.v-field__input \{[^}]*min-height:\s*calc\(var\(--flow-control-height\) \* 2\.4\)/, "Prompt 文本框没有恢复多行高度");
});

test("Flow 节点：端点图案与文本之间留出内边距", () => {
  const css = readGlobalCss();
  assert.match(css, /\.flow-node \{\s*--flow-pad-x:\s*1\.3em;\s*padding-left:\s*1\.3em;\s*padding-right:\s*1\.3em;/, "节点横向内边距没有给端点留位置");
  assert.match(css, /\.flow-node \.flow-output-row,[\s\S]*--flow-pad-x:\s*1\.3em/, "端口行仍用旧偏移，Handle 会压住文字");
});

test("Flow 历史节点：只输出原始历史正文，不含 System prompt 与最新输入", () => {
  const node = readSource("components/FlowNode.vue");
  const specs = readSource("utils/flowSpecs.ts");
  assert.match(node, /只输出当前用户消息之前的 user \/ assistant 正文（无思考）/, "历史节点没有说明只输出正文、无思考");
  assert.match(node, /不包含<\/b> System prompt/, "历史节点没有说明 System prompt 不参与");
  assert.match(node, /在各 LLM 调用块内编写/, "历史节点没有说明 System prompt 在哪里写");
  assert.match(node, /最新用户输入/, "历史节点没有说明最新输入不参与");
  assert.match(node, /由「输入」节点负责/, "历史节点没有指向 input 节点");
  assert.match(specs, /原始历史正文（无思考）；不含 System prompt 与最新用户输入/, "历史节点 hint 没有同步口径");
});

test("Flow 新节点：拼装 messages 与调试打印（动态类型 + Toast）", () => {
  const graph: FlowGraph = {
    version: 1,
    nodes: [
      { id: "in", type: "input", position: { x: 0, y: 0 }, data: {} },
      { id: "dbg", type: "debug", position: { x: 1, y: 0 }, data: {} },
      { id: "out", type: "output", position: { x: 2, y: 0 }, data: {} },
    ],
    edges: [
      { id: "e1", source: "in", sourceHandle: "out", target: "dbg", targetHandle: "in" },
      { id: "e2", source: "dbg", sourceHandle: "out", target: "out", targetHandle: "text" },
    ],
  };
  const dbg = graph.nodes[1];
  assert.equal(FLOW_NODE_SPECS.debug.label, "调试打印");
  assert.equal(flowTargetType(dbg, "in", graph), "string");
  assert.equal(flowSourceType(dbg, "out", graph), "string");
  assert.equal(flowTargetType(dbg, "in"), "any");
  assert.equal(flowSourceType(dbg, "out"), "any");
  assert.equal(flowSourceType(dbg, "wrong", graph), null);
  assert.ok(!flowIssues(graph).some((x) => x.includes("端口类型不匹配")), "debug 类型没有跟随输入");

  const assemble: FlowNode = { id: "asm", type: "assemble", position: { x: 0, y: 0 }, data: { prompts: [{ id: "p1", role: "user", content: "" }] } };
  assert.equal(FLOW_NODE_SPECS.assemble.label, "拼装 messages");
  assert.equal(flowSourceType(assemble, "out"), "messages");
  assert.equal(flowTargetType(assemble, "prompt-p1"), "string");
  assert.ok(flowInputPorts(assemble).some((p) => p.handle === "prompt-p1"));
  assert.ok(flowOutputPorts(assemble).some((p) => p.handle === "out" && p.type === "messages"));

  assert.match(formatDebugPayload({ a: 1 }), /"a":1/);
  assert.ok(formatDebugPayload("x".repeat(900)).length < 900);

  const node = readSource("components/FlowNode.vue");
  const editor = readSource("components/FlowEditor.vue");
  const app = readSource("App.vue");
  assert.match(node, /type === 'llm' \|\| type === 'assemble'/, "拼装节点没有复用 Prompt 编辑器");
  assert.match(node, /type === 'debug'/, "没有调试节点 UI");
  assert.match(node, /debugType/, "调试节点没有动态端口类型");
  assert.match(app, /notifyFlowDebug/, "App 没有在聊天轮询里识别调试节点");
  assert.match(app, /step\.type !== "debug"/, "App 没有识别调试节点");
  assert.match(app, /formatDebugPayload/, "App 没有格式化调试载荷");
  assert.match(editor, /调试打印/, "编辑器测试没有 Toast");
  assert.match(app, /provide\("toast", toast\)/, "App 没有提供全局 Toast");
});

test("旧 Flow 行类已清理", () => {
  const css = readGlobalCss();
  assert.ok(!/flow-history-label|flow-prompt-del|flow-prompt-head/.test(css), "旧 Flow 行类还在 CSS 里");
});
