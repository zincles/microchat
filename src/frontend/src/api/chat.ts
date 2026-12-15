export type { SessionCallLog, SessionCallLogPage, SessionCallLogStatus } from "./callLog.generated.ts";

export type Usage = Record<string, unknown>;
export type Role = "user" | "assistant";
export type MessageKind = "chat" | "tool_run";
export type MessageStatus = "done" | "canceled" | "failed" | "interrupted" | "truncated";

export type TurnPhase = "idle" | "pending" | "streaming" | "error";
export type SummaryType = "message" | "summary";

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

export interface CreateSessionRequest {
  id?: string;
  title?: string;
  provider?: string;
  model?: string;
  agent_id?: string;
  system_prompt?: string;
  greeting_index?: number;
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
  "id" | "provider" | "model" | "agent_id" | "greeting_index" | "thinking_level" | "native_tools_disabled"
> {
  content: string;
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

export interface StopResult {
  stopped: boolean;
}
