// microchat Web API 的响应/请求形状（唯一权威是 src/backend/internal 的 struct 与路由表）。
//
// 这一层只描述**线上 JSON**，不掺 Vue 状态。字段名与后端 `json:` tag 逐字对齐；
// `omitempty` / 指针字段用 `?` / `| null` 表达，别自己“补默认值”。
//
// 分阶段迁移（2026-11-06）：先让 api/ 有类型，utils 与 .vue 仍是 JS（tsconfig checkJs=false）。

export type Usage = Record<string, unknown>;
export type Role = "user" | "assistant";
export type MessageKind = "chat" | "tool_run";
export type MessageStatus = "done" | "canceled" | "failed" | "interrupted" | "truncated";

export type TurnPhase = "idle" | "pending" | "streaming" | "error";
export type SummaryType = "message" | "summary";

export interface SessionCallLog {
  id: number;
  operation: string;
  provider: string;
  model: string;
  protocol: string;
  started_at: number;
  duration_ms: number;
  status: "done" | "failed" | "canceled";
  error_code?: string;
  http_status?: number;
  last_event?: string;
  response_id?: string;
  finish_reason?: string;
}

export interface SessionCallLogPage {
  entries: SessionCallLog[];
  next_before?: number;
}

export type ImageFamily = "gpt-image" | "grok-image";
export type ImageSize = "auto" | "1024x1024" | "1536x1024" | "1024x1536";
export type ImageQuality = "auto" | "low" | "medium" | "high";
export type ImageResolution = "1k" | "2k";

export interface CreateImageRequest {
  family: ImageFamily;
  provider: string;
  model: string;
  prompt: string;
  size?: ImageSize;
  aspect_ratio?: string;
  resolution?: ImageResolution;
  quality: ImageQuality;
  source_image_id?: string;
}

export interface ImageJob extends CreateImageRequest {
  id: string;
  group_id: string;
  status: "running" | "done" | "failed" | "canceled";
  created_at: number;
  duration_ms?: number;
  task_id?: string;
  error?: string;
}

export interface ImagePage {
  entries: ImageJob[];
  next_before?: string;
}

export interface MessageTool {
  id?: string;
  source?: string;
  tool_name?: string;
  item_id?: string;
  queries?: string[];
  arguments?: string;
  result?: string;
  sources?: SearchSource[];
  status?: string;
  /** server 工具发生时正文已输出的字符数（rune）；旧记录没有这个字段。 */
  text_offset?: number;
  /** 原始 content 内的 UTF-8 字节偏移；用于按上游输出顺序放置工具卡。 */
  body_offset?: number;
  created_at?: number;
}

export interface Message {
  id: string;
  session_id: string;
  role: Role;
  content: string;
  reasoning?: string;
  reasoning_ms?: number;
  duration_ms?: number;
  usage?: Usage | null;
  summary_id?: string;
  created_at: number;
  updated_at: number;
  idx?: number;
  kind?: MessageKind;
  status?: MessageStatus;
  run_id?: string;
  tools_snapshot?: string[];
  tools?: MessageTool[];
}

export interface Summary {
  id: string;
  session_id: string;
  parent_summary_id?: string;
  type: SummaryType;
  begin_message_id?: string;
  end_message_id?: string;
  begin_idx?: number;
  end_idx?: number;
  text: string;
  blocks: number;
  tokens: number;
  source_ids: string[];
  provider: string;
  model: string;
  prompt_version: number;
  usage?: Usage | null;
  dirty: boolean;
  created_at: number;
  /** 派生字段：只由 GET /summaries 填；没算过就不出现。 */
  level?: number;
  undoable?: boolean;
}

export interface Session {
  id: string;
  title: string;
  system_prompt: string;
  provider: string;
  model: string;
  agent_id: string;
  thinking_level: string;
  native_tools_disabled: string[];
  request_overrides: Record<string, unknown>;
  created_at: number;
  updated_at: number;
  favorite: boolean;
}

export interface ToolStatus {
  kind: string;
  state: string;
}

export interface LiveHeartbeatResponse {
  online_clients: number;
}

export interface LiveSessionEvent {
  session_id: string;
  revision: number;
}

export interface LivePresenceEvent {
  online_clients: number;
}

interface RunnerSession {
  id: string;
  title?: string;
  updated_at?: string;
}

interface RunnerWorkspace {
  id: string;
  name: string;
  sessions: RunnerSession[] | null;
}

type RunnerAgent = { id: string; name: string } & (
  | { status: "ready"; workspaces: RunnerWorkspace[] }
  | { status: "not_shared" | "unavailable"; workspaces?: never }
);

export interface RunnerDevice {
  id: string;
  name: string;
  os: string;
  arch: string;
  agents?: RunnerAgent[] | null;
  workspace_management?: boolean;
}

interface RunnerWorkspaceAddress {
  agent_id: string;
  workspace_id: string;
}

interface RunnerSessionAddress extends RunnerWorkspaceAddress {
  session_id: string;
}

export type RunnerConversationRequest =
  | (RunnerSessionAddress & { action?: undefined; prompt?: string; model?: string; thinking?: string })
  | (RunnerSessionAddress & { action: "history"; before: string })
  | (RunnerSessionAddress & { action: "rename"; title: string })
  | (RunnerSessionAddress & { action: "delete" })
  | (RunnerSessionAddress & { action: "session_info" })
  | (RunnerSessionAddress & { action: "workspace_files"; file_path?: string; before?: string })
  | (RunnerSessionAddress & { action: "workspace_file"; file_path: string })
  | (RunnerWorkspaceAddress & { action: "create" | "remove_workspace" })
  | { action: "browse"; directory?: string; before?: string }
  | { action: "add_workspace"; agent_id: string; directory: string }
  | { action: "refresh_catalog" };

export interface RunnerConversationTarget extends RunnerSessionAddress {
  runner_id: string;
  title: string;
  runnerName: string;
  agentName: string;
  workspaceName: string;
}

export type RunnerProjectAction = {
  runner_id: string;
  runnerName: string;
  agent_id: string;
  agentName: string;
} & (
  | { action: "add_workspace" }
  | { action: "create" | "remove_workspace"; workspace_id: string; workspaceName: string }
  | { action: "rename" | "delete"; workspace_id: string; workspaceName: string; session_id: string; title: string }
);

export interface RunnerOption {
  id: string;
  label: string;
}

export interface RunnerMessage {
  id?: string;
  role: "user" | "assistant";
  text: string;
}

export interface RunnerDirectory {
  id: string;
  name: string;
  parent?: string;
  entries: { id: string; name: string }[];
  next?: string;
}

export interface RunnerSessionInfo {
  path: string;
  turns: number;
  updated_at?: string;
}

export interface RunnerWorkspaceFiles {
  path: string;
  entries: { name: string; kind: "directory" | "file"; size?: number; updated_at?: string }[];
  next?: string;
}

export interface RunnerWorkspaceFile {
  path: string;
  kind: "text" | "binary";
  text?: string;
  truncated?: boolean;
}

export interface RunnerConversationView {
  messages?: RunnerMessage[];
  models?: { id: string; name: string; thinking_levels?: RunnerOption[] }[];
  model?: string;
  thinking?: string;
  thinking_levels?: RunnerOption[];
  session_id?: string;
  title?: string;
  before?: string;
  directory?: RunnerDirectory;
  info?: RunnerSessionInfo;
  files?: RunnerWorkspaceFiles;
  file?: RunnerWorkspaceFile;
  sync_pending?: boolean;
  read_only?: boolean;
}

export interface RunnerApproval {
  id: string;
  title: string;
  detail?: string;
  options: { id: string; label: string }[];
}

export type RunnerConversationJob =
  | { state: "pending"; approval?: RunnerApproval; stream?: { from: number; next: number; text: string } }
  | { state: "done"; result: RunnerConversationView }
  | { state: "failed"; error?: string };

export interface SearchSource {
  type?: string;
  url: string;
  title?: string;
}

export interface TurnStatus {
  phase: TurnPhase;
  step?: number;
  message_id?: string;
  run_id?: string;
  elapsed_ms: number;
  chars: number;
  thinking_chars: number;
  error?: string;
  /** 当前服务端工具（xAI web_search / x_search / code_execution），只服务生成中的提示。 */
  tool?: ToolStatus;
  /** 服务端搜索工具拿回来的来源（按 URL 去重）。 */
  sources?: SearchSource[];
  /** 当前模型步骤的有序服务端工具快照。 */
  tools?: MessageTool[];
}

export interface CompactStatus {
  state: "running" | "done" | "error" | "canceled";
  blocks: number;
  compacted: number;
  summary_id?: string;
  error?: string;
  at_ms: number;
  from_idx: number;
  to_idx: number;
  merged: boolean;
}

export interface RerollStatus {
  state: "running" | "done" | "error";
  elapsed_ms: number;
  error?: string;
}

/** GET /sessions/{id}/status 的形状（比 SessionView.turn 多两档）。 */
export interface SessionStatus extends TurnStatus {
  compact?: CompactStatus;
  reroll?: RerollStatus;
  history_revision?: string;
}

export interface SessionView extends Session {
  messages: number;
  turn: TurnStatus;
}

export interface Accepted {
  user?: Message;
  backend: string;
  turn: TurnStatus;
}

/** 草稿首发：一次请求创建会话并受理首条消息。 */
export interface StartSessionResponse {
  session: Session;
  accepted: Accepted;
}

export interface StreamSlice {
  text: string;
  /** 服务端实际读取的 UTF-8 字节起点；旧服务端没有这一项。 */
  from?: number;
  next: number;
  thinking: string;
  think_from?: number;
  think_next: number;
  done: boolean;
}

export interface StreamCursor {
  from: number;
  thinkFrom: number;
}

export interface StreamAccumulator {
  text: string;
  reasoning: string;
}

export interface MergedStream {
  text: string;
  reasoning: string;
  cur: StreamCursor;
  gap: boolean;
}

export interface TurnPoll {
  status: SessionStatus;
  slice: StreamSlice;
}

export interface FlowContextNode {
  id: string;
  label: string;
  provider: string;
  model: string;
  used_tokens: number;
  budget_tokens: number;
  ctx_len: number;
  max_output: number;
  prompt_tokens: number;
  ratio: number;
  over_budget: boolean;
}

export interface ContextUsage {
  used_tokens: number;
  budget_tokens: number;
  trigger_tokens: number;
  remaining_tokens: number;
  ctx_len: number;
  max_output: number;
  ratio: number;
  estimated: boolean;
  last_prompt_tokens: number;
  over_budget: boolean;
  flow_nodes?: FlowContextNode[];
}

export interface StateOp {
  seq: number;
  table: string;
  kind: string;
  key: string;
  value: string | null;
  message_id: string | null;
  session_id: string | null;
  created_at: number;
}

export interface StateView {
  session: StateOp[];
  effective: Record<string, string>;
  tables: Record<string, Record<string, string>>;
}

export interface PayloadAnnotation {
  index: number;
  type: "prompt" | "injection" | string;
  prompt_id?: string;
  depth?: number;
  order?: number;
}

export interface LastPayload {
  method: string;
  url: string;
  headers: Record<string, string>;
  body: unknown;
  at: number;
  annotations?: PayloadAnnotation[];
}


export interface PayloadPreview {
  payload: LastPayload;
  from_idx: number;
  to_idx: number;
  merged: boolean;
  blocks: number;
  messages: number;
  material_chars: number;
  state_before: boolean;
  state_after: boolean;
}

export interface AdvancedRequest {
  begin_idx?: number;
  end_idx?: number;
  step_blocks?: number;
  concurrency?: number;
  max_attempts?: number;
  repair?: boolean;
}

export interface CoverageHole {
  from_idx: number;
  to_idx: number;
}

export type AdvancedChunkState = "ready" | "pending" | "running" | "done" | "failed" | "canceled";

export interface AdvancedChunk {
  index: number;
  from_idx: number;
  to_idx: number;
  blocks: number;
  messages: number;
  state: AdvancedChunkState;
  attempts: number;
  error?: string;
}

export interface AdvancedPreview {
  mode: "normal" | "repair";
  begin_idx: number;
  end_idx: number;
  step_blocks: number;
  concurrency: number;
  max_attempts: number;
  chunks: AdvancedChunk[];
  holes?: CoverageHole[];
  total_requests: number;
  total_blocks: number;
  total_messages: number;
}

export interface AdvancedJob {
  id: string;
  session_id: string;
  mode: "normal" | "repair";
  state: "running" | "done" | "failed" | "canceled";
  error?: string;
  started_at: number;
  finished_at?: number;
  from_idx: number;
  to_idx: number;
  step_blocks: number;
  concurrency: number;
  max_attempts: number;
  chunks: AdvancedChunk[];
  holes?: CoverageHole[];
}

export interface RerollItem {
  idx: number;
  preview: string;
  at: number;
  pending: boolean;
  current: boolean;
}

export interface RerollState {
  active: boolean;
  target_kind?: "message" | "summary";
  target_message_id?: string;
  target_summary_id?: string;
  from_idx?: number;
  to_idx?: number;
  count: number;
  current_idx: number;
  running: boolean;
  elapsed_ms: number;
  error?: string;
  items: RerollItem[];
}

export interface RerollAccepted {
  target_message_id?: string;
  target_summary_id?: string;
  task_id?: string;
  state: RerollState;
}

export interface DeletionPlan {
  deleted_message_ids: string[];
  deleted_summary_ids: string[];
  unlinked_message_ids: string[];
  unlinked_summary_ids: string[];
  last_deleted_message_id: string;
}

export interface UndoItem {
  id: string;
  from_idx: number;
  to_idx: number;
  level: number;
}

export interface UndoPreview {
  summary_id: string;
  level: number;
  count: number;
  items: UndoItem[];
}

export type TaskKind =
  | "turn"
  | "reroll"
  | "compact"
  | "compact_job"
  | "title"
  | "judgement"
  | "refresh_models"
  | "image";

export type TaskState = "进行中" | "成功" | "失败" | "取消" | "中断";
export type TaskGroup = "llm" | "plain";

export interface TaskRecord {
  id: string;
  kind: TaskKind;
  group: TaskGroup;
  session?: string;
  title: string;
  started_at: number;
  finished_at?: number;
  outcome: TaskState;
  error?: string;
  cancelable?: boolean;
  parent_id?: string;
}

export interface QueueStep {
  session_id: string;
  blocks: number;
}

export interface Queue {
  id: string;
  kind: string;
  group: TaskGroup;
  title: string;
  index: number;
  total: number;
  state: TaskState;
  error?: string;
  started_at: number;
  finished_at?: number;
  current?: QueueStep;
}

export interface TaskBoard {
  running: number;
  tasks: TaskRecord[];
  now: number;
  queues: Queue[];
}

export interface EnqueueQueueRequest {
  kind?: string;
  title?: string;
  steps?: QueueStep[];
  session_id?: string;
  blocks?: number;
  times?: number;
}

export interface ModelView {
  upstream_id: string;
  name: string;
  upstream_name?: string | null;
  owned_by?: string | null;
  context_length?: number | null;
  max_output?: number | null;
  context_override?: number | null;
  display_name?: string | null;
  params?: unknown;
  upstream_params?: unknown;
  // model_define_rules 的派生结果（后端算，不落库）。
  brand?: string;
  icon?: string;
  thinking_levels?: string[];
  server_tools?: string[];
  local_tools?: string[];
  matched_rules?: string[];
  replay_reasoning: boolean;
}

export interface ModelListItem {
  provider: string;
  provider_name: string | null;
  // 渠道别名（空 = 没有别名）；模型选择器的组头优先显示它。
  alias?: string;
  upstream_id: string;
  name: string;
  display_name: string | null;
  owned_by?: string | null;
  brand?: string;
  thinking_levels: string[];
  replay_reasoning: boolean;
  icon?: string;
  server_tools?: string[];
  local_tools?: string[];
  matched_rules?: string[];
}

export interface SetModelRequest {
  provider: string;
  upstream_id: string;
  display_name?: string | null;
  context_override?: number | null;
  params?: unknown;
}

export interface ModelDefineRule {
  kind?: never;
  id?: string;
  match_contains?: string;
  match_exact?: string;
  match_provider?: string;
  match_protocol?: string;
  match_all?: boolean;
  is_final?: boolean;
  thinking_levels?: string[];
  brand?: string;
  icon?: string;
  server_tools?: string[];
  local_tools?: string[];
  replay_reasoning?: boolean;
  replay_reasoning_with_tools?: boolean;
}

export interface ModelRuleGroup {
  kind: "group";
  id: string;
  name: string;
  rules: ModelDefineRule[];
}

export type ModelRule = ModelDefineRule | ModelRuleGroup;

export type BuiltinModelRule =
  | (ModelDefineRule & { builtin: boolean; disabled: boolean })
  | { kind: "group"; id: string; name: string; rules: BuiltinModelRule[] };

export interface ModelRulesView {
  model_define_rules: ModelRule[];
  builtin_model_rules: BuiltinModelRule[];
  disabled_builtin_model_rules: string[];
}

export interface ModelRulesConfig {
  model_define_rules: ModelRule[];
  disabled_builtin_model_rules?: string[];
}

export interface ProtocolOption {
  protocol: string;
  label: string;
  hint: string;
}

export interface PresetInfo {
  vendor: string;
  name: string;
  base_url: string;
  needs_key: boolean;
  key_env: string;
  session_header?: string;
  protocols: string[];
  protocol_options: ProtocolOption[];
  primary: boolean;
  identities: string[];
}

export interface ProviderView {
  id: string;
  local_tool_provider?: string;
  disabled: boolean;
  // 显示别名（空 = 沿用 name / id 的旧回退）。id 才是唯一标识，别名不参与匹配。
  alias: string;
  name: string | null;
  vendor: string;
  protocol: string;
  vendor_name: string;
  protocol_name: string;
  protocol_options: ProtocolOption[];
  base_url: string;
  headers: Record<string, string>;
  has_key: boolean;
  model_filter: string;
  max_concurrency: number;
  identity: string;
  last_refresh_at: number | null;
  models: ModelView[];
  // 当前渠道自己的覆盖规则（应用在全局规则之后，优先）。
  model_define_rules?: ModelRule[];
}

export interface SecuritySettings {
  enabled: boolean;
  entrance: string;
  unauthorized: "404" | "403" | "blackhole";
}

export interface TestProviderResult {
  ok: boolean;
  models: number;
  filtered: number;
  note?: string;
  error?: string;
}

export interface RefreshRoutesResult {
  provider: string;
  models: number;
  error?: string;
}

export interface ProviderRefreshOutcome {
  provider: string;
  models: number;
  skipped?: string;
  error?: string;
}

export interface AbilityToggle {
  enabled?: boolean;
  provider?: string;
  model?: string;
  model_source?: "global" | "session" | "agent" | string;
  prompt?: string;
  segments?: string[];
}

export interface PromptEntry {
  id: string;
  name?: string;
  content: string;
  role: "system" | "user" | "assistant";
  position: "relative" | "absolute";
  depth?: number;
  order?: number;
  system_prompt?: boolean;
}

import type { FlowGraph, FlowNodeData } from "./flow.generated.ts";
export type {
  FlowEdge,
  FlowNode,
  FlowNodeData,
  FlowNodeType,
  FlowPosition,
  FlowPrompt,
} from "./flow.generated.ts";
export type { FlowGraph };

/** 画布视图专用的非持久化字段；保存前由 toGraph 删除。 */
export interface FlowCanvasData extends FlowNodeData {
  test?: { inputs?: string[]; reasoning?: string; output?: string; user?: string };
  runState?: string;
}

export interface FlowTestStep {
  id: string;
  type: string;
  label: string;
  inputs?: string[];
  output?: string;
  reasoning?: string;
  user?: string;
  status?: string;
  error?: string;
  provider?: string;
  model?: string;
  usage?: Record<string, unknown> | null;
  elapsed_ms?: number;
  payload?: LastPayload | null;
  /** debug 节点收到的原始载荷（任意 JSON 值）。 */
  debug?: unknown;
}

export interface FlowTestResult {
  output: string;
  reasoning?: string;
  user?: string;
  steps: FlowTestStep[];
}

export interface FlowActiveNode {
  id: string;
  label: string;
  provider?: string;
  model?: string;
  started_at: number;
}

export interface FlowRunTrace {
  session_id: string;
  status: "running" | "done" | "error" | "canceled";
  active_node_id?: string;
  active_llm_calls?: number;
  active_nodes?: FlowActiveNode[];
  node_states?: Record<string, string>;
  final?: string;
  started_at: number;
  duration_ms: number;
  error?: string;
  steps: FlowTestStep[];
}

export interface Agent {
  id: string;
  name: string;
  /** 列表里显示的一句人话；不参与提示词拼装。 */
  description?: string;
  /** 空 / "prompt" = 传统提示词 Agent；"flow" = FlowAgent（图驱动）。 */
  kind?: "prompt" | "flow" | "";
  /** FlowAgent 的图；传统 Agent 为空。 */
  flow?: FlowGraph | null;
  system_prompt: string;
  first_message?: string;
  segments?: string[];
  /** 只追加到本轮最新用户消息的出站内容，不回写历史。 */
  latest_prompt_segments?: string[];
  prompt_entries?: PromptEntry[];
  preset_id?: string;
  abilities?: Record<string, AbilityToggle>;
  prepend_state?: boolean;
}

export interface Segment {
  id: string;
  text: string;
  imported?: boolean;
  /** 从 SillyTavern 预设的有效内容导入时的来源预设 id（卡带导入 / 手写段为空）。 */
  preset_id?: string;
  /** 导入当时的预设文件名快照（预设后来删了也还知道从哪来）。 */
  preset_name?: string;
  builtin?: boolean;
}

export interface AgentsConfig {
  default_agent: string;
  segments?: Segment[];
  agents: Agent[];
}

export interface CreateAgentRequest {
  name: string;
  description?: string;
  kind?: "prompt" | "flow";
  flow?: FlowGraph | null;
  system_prompt?: string;
  first_message?: string;
  segments?: string[];
  latest_prompt_segments?: string[];
  prompt_entries?: PromptEntry[];
  preset_id?: string;
  abilities?: Record<string, AbilityToggle>;
  prepend_state?: boolean;
}

export interface UpdateAgentRequest {
  new_id?: string;
  make_default?: boolean;
  name?: string;
  description?: string;
  kind?: "prompt" | "flow";
  flow?: FlowGraph | null;
  system_prompt?: string;
  first_message?: string;
  segments?: string[];
  latest_prompt_segments?: string[];
  prompt_entries?: PromptEntry[];
  preset_id?: string;
  abilities?: Record<string, AbilityToggle>;
  prepend_state?: boolean;
}

export interface CreateSegmentRequest {
  id: string;
  text: string;
  imported?: boolean;
  /** 从 ST 预设导入时带上；服务端校验预设存在并快照文件名。 */
  preset_id?: string;
}

export interface UpdateSegmentRequest {
  new_id?: string;
  text?: string;
}

export interface ChatConfig {
  title_chars: number;
  title_provider?: string;
  title_model?: string;
  model_context_tokens: number;
  auto_compact?: boolean;
  compact_trigger_tokens?: number | null;
  compact_blocks: number;
  history_window: number;
}

export interface DefaultsConfig {
  provider: string;
  model: string;
  agent: string;
}

export interface Background {
  kind?: "" | "url" | "file";
  value?: string;
  width?: number;
  height?: number;
  version?: string;
}

export interface MarkdownPrefs {
  enabled?: boolean;
  disabled?: string[];
}

export interface MacroView {
  name: string;
  aliases?: string[];
  description: string;
  value: string;
}

export interface MacroUsage {
  name: string;
  count: number;
  known: boolean;
}

export interface MacroReport {
  macros: MacroView[];
  usage: MacroUsage[];
  total: number;
}

export interface MessageEditorPrefs {
  reasoning: boolean;
  fullscreen: boolean;
}

export type ColorMode = "light" | "dark" | "auto";
export type ThemeStyle = "md3" | "miuix";
export type StreamEffect = "typewriter" | "fade";

export interface Prefs {
  markdown: MarkdownPrefs;
  theme?: string;
  theme_style?: ThemeStyle;
  text_scale?: string;
  font_body?: string;
  font_mono?: string;
  user_name?: string;
  background?: Background;
  send?: string;
  preview?: boolean;
  payload_preview?: boolean;
  command_menu?: boolean;
  chrome_hide?: boolean;
  payload_viz?: boolean;
  bar_left_hidden?: boolean;
  message_editor?: MessageEditorPrefs;
  stream_effect?: StreamEffect;
  update_auto_check?: boolean;
  brand_name: string;
  brand_icon: "spark" | "chat" | "bot" | "messagePlus";
  welcome_text: string;
}

export interface MarkdownType {
  id: string;
  name: string;
  kind: "block" | "inline";
  sample: string;
}

export interface PrefsView {
  prefs: Prefs;
  markdown_types: MarkdownType[];
  defaults: Prefs;
}

export interface CreateSessionRequest {
  id?: string;
  title?: string;
  provider?: string;
  model?: string;
  agent_id?: string;
  system_prompt?: string;
  thinking_level?: string;
  native_tools_disabled?: string[];
  request_overrides?: Record<string, unknown> | null;
}

export interface UpdateSessionRequest {
  title?: string;
  provider?: string;
  model?: string;
  agent_id?: string;
  system_prompt?: string | null;
  thinking_level?: string;
  native_tools_disabled?: string[];
  request_overrides?: Record<string, unknown> | null;
  favorite?: boolean;
}

export interface EditMessageRequest {
  content?: string | null;
  reasoning?: string | null;
}

export interface DraftOutgoingRequest extends Pick<CreateSessionRequest,
  "id" | "provider" | "model" | "agent_id" | "thinking_level" | "native_tools_disabled"
> {
  content: string;
}

export interface CreateProviderRequest {
  id: string;
  local_tool_provider?: string;
  disabled?: boolean;
  name?: string;
  alias?: string;
  kind?: string;
  vendor?: string;
  protocol?: string;
  base_url?: string;
  headers?: Record<string, string>;
  api_key?: string;
  model_filter?: string;
  max_concurrency?: number;
  model_define_rules?: ModelRule[];
}

export interface UpdateProviderRequest {
  local_tool_provider?: string;
  disabled?: boolean;
  new_id?: string;
  name?: string;
  alias?: string;
  vendor?: string;
  protocol?: string;
  base_url?: string;
  headers?: Record<string, string>;
  api_key?: string;
  model_filter?: string;
  max_concurrency?: number;
  model_define_rules?: ModelRule[];
}

export interface TestProviderRequest {
  vendor?: string;
  protocol?: string;
  base_url?: string;
  api_key?: string;
  model_filter?: string;
}

export interface ExportMessage {
  role: Role;
  content: string;
  reasoning?: string;
}

export interface ExportSummary {
  key: string;
  parent_key?: string;
  type: SummaryType;
  begin_idx?: number;
  end_idx?: number;
  text: string;
  blocks: number;
  tokens: number;
  provider: string;
  model: string;
  prompt_version: number;
  usage?: Usage;
  dirty: boolean;
  created_at: number;
}

export interface ExportDocument {
  version: number;
  title: string;
  provider: string;
  model: string;
  agent_id: string;
  agent_name: string;
  messages: ExportMessage[];
  summaries: ExportSummary[];
}

export interface ImportJsonResult {
  session: Session;
  messages: number;
  summaries: number;
  agent_missing: boolean;
}

export interface ImportStResult {
  session: Session;
  messages: number;
  skipped: number;
}

export interface HealthResponse {
  status: string;
  version: string;
}

export interface ServerStatus {
  cpu_cores?: number;
  cpu_percent?: number;
  memory?: { total_bytes: number; available_bytes: number };
  group?: {
    current_bytes: number;
    anonymous_bytes?: number;
    file_bytes?: number;
    peak_bytes?: number;
    limit_bytes?: number;
    unlimited?: boolean;
  };
  process_rss_bytes?: number;
}

/** 版本更新：当前提交 / 分支 / 工作区状态。 */
export interface UpdateStatus {
  commit: string;
  short: string;
  branch: string;
  subject: string;
  dirty: boolean;
  changed_files: number;
  /** 本进程启动时间；重启后用它判断“回来的已经是新进程”。 */
  started_at: string;
  /** 当前部署是否有 entrypoint 看家循环（容器）。 */
  restart_supported: boolean;
  /** origin 目标分支最新提交；读不到时只有 remote_error。 */
  remote_commit?: string;
  remote_short?: string;
  remote_subject?: string;
  remote_error?: string;
  remote_relation?: "same" | "ahead" | "behind" | "diverged" | "unknown";
  ahead?: number;
  behind?: number;
}

/** 拉取结果：前后两颗提交 + git 原文 + 是否已请求重启。 */
export interface UpdatePullResult {
  before: UpdateStatus;
  after: UpdateStatus;
  output: string;
  changed: boolean;
  restarting: boolean;
}

export interface StopResult {
  stopped: boolean;
}

export interface CancelTaskResult {
  canceled: boolean;
}

/** 统一错误面：message 是后端文案，code 原样带上。 */
export interface ApiError extends Error {
  code: string | null;
  status: number;
}

/** 酒馆原始导入：只存原始字节的元数据；正文从下载口按字节取。 */
export interface TavernPreset {
  id: string;
  filename: string;
  size: number;
  created_at: number;
}

export interface TavernPreviewEntry {
  identifier: string;
  name: string;
  role: string;
  content: string;
  system_prompt: boolean;
  position: "relative" | "absolute";
  depth?: number;
  order?: number;
}

export interface TavernPreviewSkipped {
  identifier: string;
  name?: string;
  reason: string;
}

export interface TavernPreview {
  name: string;
  prompt_count: number;
  order_groups: number;
  order_character_id?: string;
  order_entries: number;
  enabled: number;
  with_content: number;
  relative: number;
  absolute: number;
  entries: TavernPreviewEntry[];
  skipped: TavernPreviewSkipped[];
  macros: MacroUsage[];
  warnings?: string[];
}

export interface TavernEffectiveEntry {
  identifier: string;
  name: string;
  role: string;
  content: string;
  position: "relative" | "absolute";
  depth?: number;
  order?: number;
  system_prompt?: boolean;
}

export interface TavernEffective {
  name: string;
  entries: TavernEffectiveEntry[];
  dropped: TavernPreviewSkipped[];
  variables: Record<string, string>;
  macros: MacroUsage[];
  warnings?: string[];
}
