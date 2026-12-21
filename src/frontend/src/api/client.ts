// microchat web API 层 —— 与 TUI/TG 同一条 HTTP 契约（只调 /api/v1）。
// 零运行时依赖：fetch 直调。提一个 createApi 工厂，方便测试注入 fetch。
//
// 请求和响应按领域引入。这里负责 HTTP 调用和轮询片段合并。
import type {
  Accepted,
  AdvancedJob,
  AdvancedPreview,
  AdvancedRequest,
  CompactStatus,
  ContextUsage,
  CreateSessionRequest,
  DeletionPlan,
  DraftOutgoingRequest,
  EditMessageRequest,
  ExportDocument,
  ImportJsonResult,
  ImportStResult,
  LastPayload,
  LiveHeartbeatResponse,
  Message,
  PayloadPreview,
  RerollAccepted,
  RerollState,
  Session,
  SessionCallLogPage,
  SessionStatus,
  SessionView,
  StartSessionResponse,
  StateView,
  StopResult,
  StreamSlice,
  Summary,
  TurnPoll,
  UndoPreview,
  UpdateSessionRequest,
} from "./chat.ts";
import type {
  Agent,
  AgentsConfig,
  Background,
  ChatConfig,
  CreateAgentRequest,
  CreateSegmentRequest,
  DefaultsConfig,
  Prefs,
  PrefsView,
  SecuritySettings,
  Segment,
  UpdateAgentRequest,
  UpdateSecurityRequest,
  UpdateSegmentRequest,
} from "./config.ts";
import type { Claw, ClawFileContent, ClawPromptView, ClawRun, ClawWorkspaceFile, CreateClawRequest, UpdateClawRequest } from "./claw.ts";
import type { FlowGraph, FlowRunTrace, FlowTestResult } from "./flow.ts";
import type { CreateImageRequest, ImageJob, ImagePage } from "./image.ts";
import type {
  CreateProviderRequest,
  ModelListItem,
  ModelRulesConfig,
  ModelRulesView,
  ModelView,
  PresetInfo,
  ProviderGroup,
  ProviderRefreshOutcome,
  ProviderView,
  RefreshRoutesResult,
  SetModelRequest,
  TestProviderRequest,
  TestProviderResult,
  UpdateProviderRequest,
} from "./models.ts";
import type { RunnerConversationJob, RunnerConversationRequest, RunnerDevice } from "./runner.ts";
import type { ApiError, HealthResponse, ServerStatus, UpdatePullResult, UpdateStatus } from "./system.ts";
import type { CancelTaskResult, EnqueueQueueRequest, Queue, TaskBoard } from "./tasks.ts";
import type { MacroReport, TavernCharacterCard, TavernEffective, TavernPreview, TavernPreset } from "./tavern.ts";

export const DEFAULT_API_URL = "http://127.0.0.1:8787/api/v1";

export type FetchLike = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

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

// 每条流只接受覆盖本地游标的字节区间。旧帧不回退，重叠只补尾巴，缺口由调用方补读。
// 同一轮的步骤身份由 status 判定，不从字节长度推测是不是换了一轮。
// 正常情况：追加本段、游标推进到 slice.next/think_next。
export function mergeStreamSlice(
  acc: StreamAccumulator,
  cur: StreamCursor,
  slice: StreamSlice,
): MergedStream {
  const text = slice.text ?? "";
  const thinking = slice.thinking ?? "";
  const start = slice.from ?? (slice.next - utf8.encode(text).length);
  const thinkStart = slice.think_from ?? (slice.think_next - utf8.encode(thinking).length);
  if ((slice.next > cur.from && start > cur.from) || (slice.think_next > cur.thinkFrom && thinkStart > cur.thinkFrom)) {
    return { text: acc.text, reasoning: acc.reasoning, cur, gap: true };
  }
  return {
    text: slice.next <= cur.from ? acc.text : appendStreamRange(acc.text, text, start, cur.from),
    reasoning: slice.think_next <= cur.thinkFrom ? acc.reasoning : appendStreamRange(acc.reasoning, thinking, thinkStart, cur.thinkFrom),
    cur: { from: Math.max(cur.from, slice.next), thinkFrom: Math.max(cur.thinkFrom, slice.think_next) },
    gap: false,
  };
}

const utf8 = new TextEncoder();

function appendStreamRange(prefix: string, chunk: string, start: number, cursor: number): string {
  if (start === 0) return chunk; // 完整重放已覆盖旧前缀。
  if (start === cursor) return prefix + chunk;
  let remaining = cursor - start;
  let index = 0;
  for (const char of chunk) {
    if (remaining <= 0) break;
    const code = char.codePointAt(0)!;
    remaining -= code < 0x80 ? 1 : code < 0x800 ? 2 : code < 0x10000 ? 3 : 4;
    index += char.length;
  }
  return prefix + chunk.slice(index);
}

const GET_TIMEOUT_MS = 20000;
const GET_RETRY_DELAY_MS = 300;

interface RequestPolicy {
  timeout?: number | null;
  timeoutMessage?: string;
  retryNetwork?: boolean;
  acceptNotModified?: boolean;
  captureHistoryRevision?: (revision: string | null) => void;
}

function isCancellation(error: unknown): boolean {
  return typeof error === "object" && error !== null && "name" in error
    && (error.name === "AbortError" || error.name === "TimeoutError");
}

function retryDelay(signal?: AbortSignal | null): Promise<void> {
  return new Promise((resolve) => {
    const finish = () => {
      clearTimeout(timer);
      signal?.removeEventListener("abort", finish);
      resolve();
    };
    const timer = setTimeout(finish, GET_RETRY_DELAY_MS);
    signal?.addEventListener("abort", finish, { once: true });
  });
}

async function request<T>(
  fetchFn: FetchLike,
  url: string,
  init: RequestInit,
  read: (res: Response) => T | Promise<T>,
  policy: RequestPolicy = {},
): Promise<T> {
  const isGet = (init.method ?? "GET").toUpperCase() === "GET";
  const timeout = policy.timeout === undefined && isGet ? GET_TIMEOUT_MS : policy.timeout;
  const callerSignal = init.signal;
  callerSignal?.throwIfAborted();
  const controller = timeout == null ? undefined : new AbortController();
  const signal = controller?.signal ?? callerSignal;
  const requestInit = controller ? { ...init, signal } : init;
  const abort = () => controller?.abort(callerSignal?.reason);
  if (controller) callerSignal?.addEventListener("abort", abort, { once: true });
  const timer = timeout == null ? undefined : setTimeout(() => {
    controller?.abort(new DOMException(policy.timeoutMessage ?? "请求超时", "TimeoutError"));
  }, timeout);

  try {
    let res: Response;
    try {
      res = await fetchFn(url, requestInit);
    } catch (error) {
      signal?.throwIfAborted();
      // fetch 的网络失败以 TypeError 拒绝。收到响应后不重发，重试也共用首次请求的时限。
      if (!isGet || policy.retryNetwork === false || !(error instanceof TypeError) || isCancellation(error)) throw error;
      await retryDelay(signal);
      signal?.throwIfAborted();
      res = await fetchFn(url, requestInit);
    }
    signal?.throwIfAborted();
    policy.captureHistoryRevision?.(res.headers.get("X-Microchat-History-Revision"));
    if (!res.ok && !(res.status === 304 && policy.acceptNotModified)) throw await readHttpError(res);
    const data = await read(res);
    signal?.throwIfAborted();
    return data;
  } catch (error) {
    signal?.throwIfAborted();
    throw error;
  } finally {
    clearTimeout(timer);
    if (controller) callerSignal?.removeEventListener("abort", abort);
  }
}

// normalizeApiBase：把用户输入的地址收拾成标准 API 基址 ——
// 去空白/尾斜杠；没写协议补 http://；没写 /api/v1 后缀就补上（"只填到端口"也能用）。
export function normalizeApiBase(v?: string | null): string {
  let s = (v ?? "").trim().replace(/\/+$/, "");
  if (!s) return "";
  if (!/^https?:\/\//i.test(s)) s = `http://${s}`;
  if (!/\/api\/v1$/.test(s)) s += "/api/v1";
  return s;
}

// probeHealth：启动自检 —— "这个地址后面是不是一个活着的 microchat 后端"。
//
// 需要登录时，浏览器随同源请求携带服务端签发的 Cookie。
// 两道闸照旧（都是踩过的坑）：地址先 `normalizeApiBase`（裸地址会被 fetch 当相对路径、
// 被 vite 的 200 HTML 骗过）；回体必须是 JSON 且 `status:"ok"`（挡住"随便一个 web 服务回 200"）。
export async function probeHealth(
  base: string,
  { fetchFn = fetch, timeout = 8000 }: { fetchFn?: FetchLike; timeout?: number } = {},
): Promise<HealthResponse> {
  // 启动探活每个候选只尝试一次。
  return request(fetchFn, `${normalizeApiBase(base)}/health`, { method: "GET" }, async (res) => {
    let data: unknown;
    try {
      data = await res.json();
    } catch (error) {
      if (!(error instanceof SyntaxError)) throw error;
    }
    if (!data || typeof data !== "object" || !("status" in data) || data.status !== "ok") {
      throw new Error("目标回的不是 microchat 后端（/health 没有 status:ok）");
    }
    return data as HealthResponse;
  }, { timeout, retryNetwork: false });
}

// 错误体保留后端错误码和文案，缺少结构化错误体时回退到 HTTP 状态。
async function readHttpError(res: Response): Promise<ApiError> {
  let data: unknown;
  try {
    data = await res.json();
  } catch (error) {
    if (isCancellation(error)) throw error;
  }
  const record: Record<string, unknown> =
    data !== null && typeof data === "object" ? (data as Record<string, unknown>) : {};
  const rawError = record.error;
  const error: Record<string, unknown> =
    rawError !== null && typeof rawError === "object"
      ? (rawError as Record<string, unknown>)
      : {};
  const message = typeof error.message === "string" ? error.message : `HTTP ${res.status}`;
  const e = new Error(message) as ApiError;
  e.code = typeof error.code === "string" ? error.code : null;
  e.status = res.status;
  return e;
}

export interface CreateApiOptions {
  base: string;
  fetchFn?: FetchLike;
}

export function createApi({ base, fetchFn = fetch }: CreateApiOptions) {

  function callInit(method: string, body: unknown, opts: RequestInit): RequestInit {
    return {
      method,
      headers: { "Content-Type": "application/json" },
      ...(body !== undefined ? { body: JSON.stringify(body) } : {}),
      ...opts,
    };
  }

  function callJson<T>(path: string, init: RequestInit, policy?: RequestPolicy): Promise<T> {
    return request<T>(fetchFn, base + path, init, (res) => res.status === 204 ? null as T : res.json(), policy);
  }

  function readTurn<T>(path: string, signal?: AbortSignal): Promise<T> {
    return callJson<T>(path, callInit("GET", undefined, { signal }), { timeoutMessage: "读取生成进度超时" });
  }

  async function call<T = unknown>(
    method: string,
    path: string,
    body?: unknown,
    opts: RequestInit = {},
    captureHistoryRevision?: (revision: string | null) => void,
  ): Promise<T> {
    return callJson<T>(path, callInit(method, body, opts), { captureHistoryRevision });
  }

  function agentsSnapshot(etag?: string): Promise<{ data: AgentsConfig; etag: string | null } | null> {
    const headers = {
      "Content-Type": "application/json",
      ...(etag ? { "If-None-Match": etag } : {}),
    };
    const init = { method: "GET", cache: "no-store", headers } as const;
    return request(fetchFn, `${base}/agents`, init, async (res) => {
      if (res.status === 304) return null;
      return { data: await res.json() as AgentsConfig, etag: res.headers.get("ETag") };
    }, { acceptNotModified: true });
  }

  // 背景图和酒馆预设原样上传，保留 Blob 的字节和媒体类型。
  function callBytes<T>(method: string, path: string, blob: Blob): Promise<T> {
    return callJson<T>(path, {
      method,
      headers: { "Content-Type": blob.type || "application/octet-stream" },
      body: blob,
    });
  }

  const enc = encodeURIComponent;
  const encPath = (path: string) => path.split("/").map(enc).join("/");
  const runnerConversationPath = (runnerId: string) => `/runners/${enc(runnerId)}/conversation`;
  // Runner 列表、会话命令和服务器采样由调用方提供各自的时限。
  const callerDeadline = { timeout: null };
  function callRunner<T>(method: string, path: string, body: unknown, signal: AbortSignal): Promise<T> {
    return callJson<T>(path, callInit(method, body, {
      signal,
      cache: "no-store",
      redirect: "error",
      mode: "same-origin",
    }), callerDeadline);
  }
  return {
    get base() { return base; },
    call,
    getServerStatus: (signal: AbortSignal) =>
      callJson<ServerStatus>("/system/status", callInit("GET", undefined, { signal }), callerDeadline),
    // 版本更新：当前提交 / 拉取并请求重启（2026-11-09）。
    // 拉取走 POST；它可能跑一会儿（git 网络），后端自己 90s 超时。
    getUpdateStatus: () => call<UpdateStatus>("GET", "/update"),
    pullUpdate: () => call<UpdatePullResult>("POST", "/update/pull"),
    rebaseUpdate: () => call<UpdatePullResult>("POST", "/update/rebase"),
    listClaws: () => call<Claw[]>("GET", "/claws"),
    createClaw: (body: CreateClawRequest) => call<Claw>("POST", "/claws", body),
    updateClaw: (id: string, body: UpdateClawRequest) => call<Claw>("PATCH", `/claws/${enc(id)}`, body),
    deleteClaw: (id: string) => call<null>("DELETE", `/claws/${enc(id)}`),
    clawMessages: (id: string) => call<Message[]>("GET", `/claws/${enc(id)}/messages`),
    sendClawMessage: (id: string, content: string) => call<Accepted>("POST", `/claws/${enc(id)}/messages`, { content }),
    wakeClaw: (id: string, prompt?: string) => call<Accepted>("POST", `/claws/${enc(id)}/wake`, prompt ? { prompt } : {}),
    clawRuns: (id: string) => call<ClawRun[]>("GET", `/claws/${enc(id)}/runs`),
    clawWorkspace: (id: string) => call<ClawWorkspaceFile[]>("GET", `/claws/${enc(id)}/workspace`),
    readClawFile: (id: string, path: string) => call<ClawFileContent>("GET", `/claws/${enc(id)}/workspace/${encPath(path)}`),
    createClawFile: (id: string, path: string, content = "") =>
      call<ClawFileContent>("POST", `/claws/${enc(id)}/workspace/${encPath(path)}`, { content }),
    writeClawFile: (id: string, path: string, content: string) =>
      call<ClawFileContent>("PUT", `/claws/${enc(id)}/workspace/${encPath(path)}`, { content }),
    deleteClawPath: (id: string, path: string) =>
      call<null>("DELETE", `/claws/${enc(id)}/workspace/${encPath(path)}`),
    createClawDir: (id: string, path: string) =>
      call<ClawWorkspaceFile>("POST", `/claws/${enc(id)}/workspace-dirs/${encPath(path)}`, {}),
    renameClawPath: (id: string, path: string, newPath: string) =>
      call<{ path: string }>("POST", `/claws/${enc(id)}/workspace-rename`, { path, new_path: newPath }),
    getClawPrompt: (id: string) => call<ClawPromptView>("GET", `/claws/${enc(id)}/prompt`),
    previewClawPrompt: (id: string, template: string) =>
      call<ClawPromptView>("POST", `/claws/${enc(id)}/prompt/preview`, { template }),
    listSessions: () => call<SessionView[]>("GET", "/sessions"),
    agentsSnapshot,
    liveHeartbeat: (clientId: string) =>
      call<LiveHeartbeatResponse>("POST", "/live/heartbeat", { client_id: clientId }),
    liveEventsUrl: () => `${base}/live/events`,
    listRunners: (signal: AbortSignal) =>
      callJson<RunnerDevice[]>("/runners", callInit("GET", undefined, { signal, cache: "no-store" }), callerDeadline),
    prepareRunnerConversation: (runnerId: string, requestId: string, signal: AbortSignal) =>
      callRunner<{ ticket: string }>("POST", `/runners/${enc(runnerId)}/conversation-requests/${enc(requestId)}`, undefined, signal),
    startRunnerConversation: (runnerId: string, body: RunnerConversationRequest, signal: AbortSignal, receipt?: { requestId: string; ticket: string }) => {
      const query = receipt ? `?request_id=${enc(receipt.requestId)}&ticket=${enc(receipt.ticket)}` : "";
      return callRunner<{ id: string }>("POST", `${runnerConversationPath(runnerId)}${query}`, body, signal);
    },
    recoverRunnerConversation: (runnerId: string, requestId: string, ticket: string, signal: AbortSignal) =>
      callRunner<{ id: string }>("PUT", `/runners/${enc(runnerId)}/conversation-requests/${enc(requestId)}?ticket=${enc(ticket)}`, undefined, signal),
    getRunnerConversation: (runnerId: string, jobId: string, signal: AbortSignal, from?: number) => {
      const cursor = from === undefined ? "" : `?from=${from}`;
      return callRunner<RunnerConversationJob>("GET", `${runnerConversationPath(runnerId)}/${enc(jobId)}${cursor}`, undefined, signal);
    },
    answerRunnerApproval: (runnerId: string, jobId: string, id: string, optionId: string, signal: AbortSignal) =>
      callRunner<null>("POST", `${runnerConversationPath(runnerId)}/${enc(jobId)}/approval`, { id, option_id: optionId }, signal),
    createSession: (body: CreateSessionRequest = {}) => call<Session>("POST", "/sessions", body),
    // 草稿首句：创建会话、落用户消息并受理生成，一次网络往返完成。
    startSession: (session: CreateSessionRequest, content: string) =>
      call<StartSessionResponse>("POST", "/sessions/start", { session, content }),
    // deleteSession：删整条会话（后端不代建 —— 删完进哪条由调用方定）。
    deleteSession: (id: string) => call<null>("DELETE", `/sessions/${enc(id)}`),
    listMessages: (id: string) => call<Message[]>("GET", `/sessions/${enc(id)}/messages`),
    listCallLogs: (id: string, before?: number) =>
      call<SessionCallLogPage>("GET", `/sessions/${enc(id)}/logs${before ? `?before=${before}` : ""}`),
    // 消息窗口用（2026-10-10）：闭区间 / 只给起点（到末尾）/ 取尾 N 条 —— 都走 /messages 现成参数。
    listMessagesRange: (id: string, fromIdx: number, toIdx: number) =>
      call<Message[]>("GET", `/sessions/${enc(id)}/messages?from_idx=${fromIdx}&to_idx=${toIdx}`),
    listMessagesTail: (id: string, fromIdx: number) =>
      call<Message[]>("GET", `/sessions/${enc(id)}/messages?from_idx=${fromIdx}`),
    listMessagesLast: (id: string, n: number, captureRevision?: (revision: string | null) => void) =>
      call<Message[]>("GET", `/sessions/${enc(id)}/messages?last=${n}`, undefined, {}, captureRevision),
    // messageRanges：一次取多个闭区间（to=0 = 到末尾）；把摘要切开的几段压成一发。
    messageRanges: (id: string, ranges: Array<[number, number]>, captureRevision?: (revision: string | null) => void) =>
      call<Message[]>("POST", `/sessions/${enc(id)}/messages/batch`, { ranges }, {}, captureRevision),
    // sendMessage：发一句话（202 受理 + 后台跑；预演调的不是这条，别混）。
    sendMessage: (id: string, content: string) =>
      call<Accepted>("POST", `/sessions/${enc(id)}/messages`, { content }),
    // resend：重发历史（不落新消息，拿现有历史再跑一轮；空会话 400）。
    resend: (id: string) => call<Accepted>("POST", `/sessions/${enc(id)}/resend`),
    // regenerate：FlowAgent 用当前历史重跑图，原地换尾条 assistant（不是候选列表）。
    regenerate: (id: string) => call<Accepted>("POST", `/sessions/${enc(id)}/regenerate`),
    // editMessage：改任意一条消息的正文 / 思考（至少给一个；nil=不动、""=清掉）。
    editMessage: (sid: string, mid: string, body: EditMessageRequest) =>
      call<Message>("PATCH", `/sessions/${enc(sid)}/messages/${enc(mid)}`, body),
    // editSummary：手改任意一条摘要的正文（就地换 text；空 ⇒ 400）。
    editSummary: (sid: string, sumid: string, text: string) =>
      call<Summary>("PATCH", `/sessions/${enc(sid)}/summaries/${enc(sumid)}`, { text }),
    // listSummaries：这条会话的摘要列表（/editsum 的 picker 用；id + text + dirty 现成）。
    // 2026-11-01 起还带两格**派生**字段：`level`（层级）与 `undoable`（现在能不能撤销）。
    listSummaries: (sid: string, captureRevision?: (revision: string | null) => void) =>
      call<Summary[]>("GET", `/sessions/${enc(sid)}/summaries`, undefined, {}, captureRevision),
    // undoPreview：撤销前先问"会连带删哪些"（更早的同层压缩会级联）。
    undoPreview: (sid: string, sumid: string) =>
      call<UndoPreview>("GET", `/sessions/${enc(sid)}/summaries/${enc(sumid)}/undo-preview`),
    // undoSummary：**撤销一次压缩**。顶层都可撤；更早的会级联同层更晚的。
    undoSummary: (sid: string, sumid: string) =>
      call<null>("DELETE", `/sessions/${enc(sid)}/summaries/${enc(sumid)}`),
    patchSession: (id: string, body: UpdateSessionRequest) =>
      call<Session>("PATCH", `/sessions/${enc(id)}`, body),
    // copySession：**创建副本**（入口在左栏会话的「选项」浮板，2026-11-04 从会话设置面板挪过来）。
    // 新会话 + 消息与摘要一并复制（摘要新 id、指针重映射）；**世界状态不复制**（它本来就从正文现演）。
    copySession: (id: string) => call<Session>("POST", `/sessions/${enc(id)}/copy`),
    deleteProvider: (id: string) => call<null>("DELETE", `/providers/${enc(id)}`),
    // 酒馆：原始 JSON 只存字节，列表/删除走 JSON；上传/下载走原始 body（不 JSON 重写）。
    listTavernPresets: () => call<TavernPreset[]>("GET", "/tavern/presets"),
    tavernPreview: (id: string) => call<TavernPreview>("GET", `/tavern/presets/${enc(id)}/preview`),
    tavernEffective: (id: string, opts?: { lastUserMessage?: string; agentId?: string }) => {
      const q = new URLSearchParams();
      if (opts?.lastUserMessage !== undefined) q.set("last_user_message", opts.lastUserMessage);
      if (opts?.agentId) q.set("agent_id", opts.agentId);
      const suffix = q.toString() ? `?${q}` : "";
      return call<TavernEffective>("GET", `/tavern/presets/${enc(id)}/effective${suffix}`);
    },
    uploadTavernPreset: (file: File) => {
      const name = file.name || "preset.json";
      return callBytes<TavernPreset>("POST", `/tavern/presets?name=${enc(name)}`, file);
    },
    // 角色卡只读解析：PNG 会带回原始图片 data URL，前端裁成 256px WebP 后再建 Agent。
    parseTavernCharacter: (file: File) =>
      callBytes<TavernCharacterCard>("POST", "/tavern/character-cards/preview", file),
    // deleteTavernPreset：segments = "delete" 一并删从该预设导入的提示词片段；
    // "keep" 明确保留；省略且有导入段 ⇒ 后端 409（让界面先问人）。
    deleteTavernPreset: (id: string, segments?: "delete" | "keep") =>
      call<null>("DELETE", `/tavern/presets/${enc(id)}${segments ? `?segments=${segments}` : ""}`),
    downloadTavernPreset: (id: string, signal?: AbortSignal): Promise<Blob> =>
      request(fetchFn, `${base}/tavern/presets/${enc(id)}`, { method: "GET", signal }, (res) => res.blob()),
    status: (id: string, captureRevision?: (revision: string | null) => void) =>
      call<SessionStatus>("GET", `/sessions/${enc(id)}/status`, undefined, {}, captureRevision),
    turnText: (id: string, from: number, thinkFrom: number, signal?: AbortSignal) =>
      readTurn<StreamSlice>(`/sessions/${enc(id)}/turn/text?from=${from}&think_from=${thinkFrom}`, signal),
    // turnPoll：status + 增量一发拿（2026-11-03，远程 500–1000ms 时少一个完整 RTT）。
    turnPoll: (id: string, from: number, thinkFrom: number, signal?: AbortSignal) =>
      readTurn<TurnPoll>(`/sessions/${enc(id)}/turn/poll?from=${from}&think_from=${thinkFrom}`, signal),
    // turnEventsUrl：SSE 端点（原生 EventSource 用；不能带自定义头，所以这里是完整 URL）。
    turnEventsUrl: (id: string, from: number, thinkFrom: number) =>
      `${base}/sessions/${enc(id)}/turn/events?from=${from}&think_from=${thinkFrom}`,
    context: (id: string) => call<ContextUsage>("GET", `/sessions/${enc(id)}/context`),
    // 已注册宏 + 本会话全文的使用统计（上下文环的“已注册宏”tab）。
    sessionMacros: (id: string) => call<MacroReport>("GET", `/sessions/${enc(id)}/macros`),
    sessionState: (id: string) => call<StateView>("GET", `/sessions/${enc(id)}/state`),
    // outgoingPreview：有字预演追加后的请求，空字预演「续写」所用的现有历史。
    // 空会话空字 ⇒ 后端 400（与 resend 同错），调用方吞掉保持空话。
    outgoingPreview: (id: string, content?: string) =>
      call<LastPayload>("POST", `/sessions/${enc(id)}/outgoing`, { content: content ?? "" }),
    // draftOutgoing：使用首发建会话的模型、Agent、思考档位、工具开关和草稿 id 计算预演，不落库。
    draftOutgoing: (body: DraftOutgoingRequest) => call<LastPayload>("POST", "/outgoing", body),
    compact: (id: string, blocks?: number) =>
      call<CompactStatus>("POST", `/sessions/${enc(id)}/compact`, blocks ? { blocks } : {}),
    // compactPayload：压缩那一发**真会发出去什么**（只算不发）—— 与真压同一段拼装，
    // 所以它返回的就是 `LastPayload` 形状（和 outgoingPreview 同一个渲染器能画）。
    compactPayload: (id: string, blocks?: number) =>
      call<PayloadPreview>("POST", `/sessions/${enc(id)}/compact/payload`, blocks ? { blocks } : {}),
    // 高级压缩 / 修洞：预览与运行共用 AdvancedRequest；repair=true 时扫空洞。
    advancedCompactPreview: (id: string, body: AdvancedRequest) =>
      call<AdvancedPreview>("POST", `/sessions/${enc(id)}/compact/advanced/preview`, body),
    advancedCompact: (id: string, body: AdvancedRequest) =>
      call<AdvancedJob>("POST", `/sessions/${enc(id)}/compact/advanced`, body),
    advancedCompactStatus: (id: string, jobId: string) =>
      call<AdvancedJob>("GET", `/sessions/${enc(id)}/compact/advanced/${enc(jobId)}`),
    advancedCompactCancel: (id: string, jobId: string) =>
      call<AdvancedJob>("POST", `/sessions/${enc(id)}/compact/advanced/${enc(jobId)}/cancel`, {}),
    stop: (id: string) => call<StopResult>("POST", `/sessions/${enc(id)}/stop`, {}),
    rerollEnter: (id: string) =>
      call<RerollAccepted>("POST", `/sessions/${enc(id)}/reroll-message`, {}),
    rerollState: (id: string) => call<RerollState>("GET", `/sessions/${enc(id)}/reroll-message`),
    rerollSwitch: (id: string, idx: number) =>
      call<RerollState>("POST", `/sessions/${enc(id)}/reroll-message/switch`, { idx }),
    // 摘要重摇家族（形状一一对应）：enter 的 idx 是 **1-based 消息序号**（上溯到根摘要）。
    rerollSummaryEnter: (id: string, idx: number) =>
      call<RerollAccepted>("POST", `/sessions/${enc(id)}/reroll-summary`, { idx }),
    rerollSummaryState: (id: string) =>
      call<RerollState>("GET", `/sessions/${enc(id)}/reroll-summary`),
    rerollSummarySwitch: (id: string, idx: number) =>
      call<RerollState>("POST", `/sessions/${enc(id)}/reroll-summary/switch`, { idx }),
    deletionPreview: (sid: string, mid: string) =>
      call<DeletionPlan>("GET", `/sessions/${enc(sid)}/messages/${enc(mid)}/deletion-preview`),
    deleteMessages: (sid: string, mid: string, lastDeletedMessageID: string) =>
      call<DeletionPlan>("DELETE", `/sessions/${enc(sid)}/messages/${enc(mid)}`, {
        last_deleted_message_id: lastDeletedMessageID,
      }),
    // tasks：进程内任务面板（后台有多少在跑、都是什么）。
    tasks: (signal?: AbortSignal) => call<TaskBoard>("GET", "/tasks", undefined, { signal }),
    // enqueueQueue：把一串原子任务排成**一个队列**（2026-11-01）—— 串行跑，一步失败整个结束。
    // body 两种形状二选一：`{steps:[{session_id,blocks}…]}` 或 `{session_id,blocks,times}`。
    enqueueQueue: (body: EnqueueQueueRequest) => call<Queue>("POST", "/tasks/queues", body),
    // cancelQueue：随时取消；在飞的那一发会被一起掐断（压缩要整段才落库 ⇒ 不留半条）。
    cancelQueue: (queueId: string) =>
      call<Queue>("POST", `/tasks/queues/${enc(queueId)}/cancel`),
    // cancelTask：按停**一个**任务（2026-11-01）。回 `{canceled}` —— **false 不是错误**
    // （没这个 id / 已经收尾 / 它压根不能停，三种都是"没什么可停的"）。
    cancelTask: (id: string) => call<CancelTaskResult>("POST", `/tasks/${enc(id)}/cancel`),

    images: (before?: string) => call<ImagePage>("GET", before ? `/images?before=${enc(before)}` : "/images", undefined, { cache: "no-store" }),
    imageVariants: (groupId: string, before?: string) => call<ImagePage>("GET", `/images?group_id=${enc(groupId)}${before ? `&before=${enc(before)}` : ""}`, undefined, { cache: "no-store" }),
    createImage: (body: CreateImageRequest) => call<ImageJob>("POST", "/images", body),
    imageFileUrl: (id: string, download = false) => `${base}/images/${enc(id)}/file${download ? "?download=1" : ""}`,
    deleteImage: (id: string) => call<void>("DELETE", `/images/${enc(id)}`),

    // —— 界面偏好（2026-11-01 起住服务器，不再住浏览器 localStorage）——
    getPrefs: () => call<PrefsView>("GET", "/config/prefs"),
    // putPrefs：**整份**替换（偏好是一组独立开关，客户端手里就有全量；补丁语义只会多出歧义）。
    putPrefs: (prefs: Prefs, opts?: RequestInit) =>
      call<PrefsView>("PUT", "/config/prefs", prefs, opts),
    // 自定义背景图：原始字节进出。`backgroundUrl` 拼的是**给 CSS 用**的地址
    // （带 `v=` 破缓存 —— 图换了但路径不变，只有版本号能让浏览器重取）。
    backgroundUrl: (version?: string) =>
      `${base}/config/prefs/background${version ? `?v=${enc(version)}` : ""}`,
    uploadBackground: (blob: Blob) => callBytes<Background>("PUT", "/config/prefs/background", blob),
    deleteBackground: () => call<null>("DELETE", "/config/prefs/background"),

    getChat: () => call<ChatConfig>("GET", "/config/chat"),
    putChat: (body: ChatConfig) => call<ChatConfig>("PUT", "/config/chat", body),
    getSecurity: () => call<SecuritySettings>("GET", "/config/security"),
    putSecurity: (body: UpdateSecurityRequest) => call<SecuritySettings>("PUT", "/config/security", body),
    logout: () => request(fetchFn, `${base}/auth/logout`, {
      method: "POST",
      mode: "same-origin",
      credentials: "same-origin",
      redirect: "error",
    }, (res) => {
      if (res.status !== 204) throw new Error(`服务器返回了意外状态（HTTP ${res.status}）`);
    }),
    // models：跨 provider 拍平（`{provider, upstream_id, name}` —— 下拉选项就打它）。
    models: (includeHidden = false) => call<ModelListItem[]>("GET", includeHidden ? "/models?include_hidden=1" : "/models"),
    // 模型用户列（显示名 / 上下文覆盖 / 参数）。刷新模型时后端永不动这三格。
    setModel: (body: SetModelRequest) => call<ModelView>("PATCH", "/models", body),
    // 模型定义规则（全局）：读/整份写。规则只覆写展示与思考档位，不执行代码。
    modelRules: () => call<ModelRulesView>("GET", "/config/model-rules"),
    saveModelRules: (body: ModelRulesConfig) => call<ModelRulesView>("PUT", "/config/model-rules", body),
    agents: () => call<AgentsConfig>("GET", "/agents"),
    agentAvatarUrl: (id: string) => `${base}/agent-avatars/${enc(id)}`,
    // 对话记录导出/导入（JSON，2026-10-11）：只带 role+content+标题（不含 system prompt / agent）。
    // 导出 = 会话域（owner 自己就能导）；导入 = 设置面（admin，与 ST 导入一致）。
    exportSession: (id: string) => call<ExportDocument>("GET", `/sessions/${enc(id)}/export`),
    importJson: (doc: unknown) => call<ImportJsonResult>("POST", "/sessions/import-json", doc),
    // 提示词段：读口随 `GET /agents`；创建、克隆、改名/正文和删除。
    createSegment: (body: CreateSegmentRequest) => call<Segment>("POST", "/segments", body),
	copySegment: (sourceID: string, id: string) =>
		call<Segment>("POST", `/segments/${enc(sourceID)}/copy`, { id }),
    patchSegment: (id: string, body: UpdateSegmentRequest) =>
      call<Segment>("PATCH", `/segments/${enc(id)}`, body),
    deleteSegment: (id: string) => call<null>("DELETE", `/segments/${enc(id)}`),
    createAgent: (body: CreateAgentRequest) => call<Agent>("POST", "/agents", body),
    copyAgent: (id: string) => call<Agent>("POST", `/agents/${enc(id)}/copy`),
    setAgentVisibility: (id: string, hidden: boolean) =>
      request(fetchFn, `${base}/agents/${enc(id)}/visibility`, callInit("PUT", { hidden }, {}), () => undefined),
    // testFlow：FlowAgent 编辑器的一次性测试发送（不建会话、不落库）。
    testFlow: (id: string, message: string, flow?: FlowGraph) =>
      call<FlowTestResult>("POST", id ? `/agents/${enc(id)}/flow/test` : "/agents/flow/test", { message, flow }),
    // flowRun：FlowAgent 最近一次图执行（节点请求/输出/用量）；普通 Agent 没有这份 404。
    flowRun: (id: string, signal?: AbortSignal) =>
      call<FlowRunTrace>("GET", `/sessions/${enc(id)}/flow/run`, undefined, { signal }),
    patchAgent: (id: string, body: UpdateAgentRequest) =>
      call<Agent>("PATCH", `/agents/${enc(id)}`, body),
    deleteAgent: (id: string) => call<null>("DELETE", `/agents/${enc(id)}`),
    getDefaults: () => call<DefaultsConfig>("GET", "/config/defaults"),
    putDefaults: (body: Partial<DefaultsConfig>) =>
      call<DefaultsConfig>("PUT", "/config/defaults", body),
    providers: () => call<ProviderView[]>("GET", "/providers"),
    providerGroups: () => call<ProviderGroup[]>("GET", "/provider-groups"),
    createProviderGroup: (body: { name: string; provider_ids?: string[] }) =>
      call<ProviderGroup>("POST", "/provider-groups", body),
    patchProviderGroup: (id: string, body: { name?: string; provider_ids?: string[] }) =>
      call<ProviderGroup>("PATCH", `/provider-groups/${enc(id)}`, body),
    deleteProviderGroup: (id: string) => call<null>("DELETE", `/provider-groups/${enc(id)}`),
    getProviderAPIKey: (id: string) =>
      call<{ api_key: string }>("GET", `/providers/${enc(id)}/api-key`, undefined, { cache: "no-store" }),
    // ST JSONL 按原文导入，标题走 query。
    importSt: (text: string, title?: string) =>
      request<ImportStResult>(fetchFn, `${base}/sessions/import-st${title ? `?title=${enc(title)}` : ""}`, {
        method: "POST",
        headers: { "Content-Type": "text/plain" },
        body: text,
      }, (res) => res.json()),
    providerPresets: () => call<PresetInfo[]>("GET", "/providers/presets"),
    createProvider: (body: CreateProviderRequest) =>
      call<ProviderView>("POST", "/providers", body),
    patchProvider: (id: string, body: UpdateProviderRequest) =>
      call<ProviderView>("PATCH", `/providers/${enc(id)}`, body),
    // refreshProvider：拉该渠道的 /models 并落库（只写发现列，用户列不动）。
    refreshProvider: (id: string) =>
      call<ProviderView>("POST", `/providers/${enc(id)}/refresh`),
    refreshProviders: () =>
      call<ProviderRefreshOutcome[]>("POST", "/providers/refresh"),
    // testProvider：只拉一次 /models 测连通性（不落库、不保存）；body 可带表单覆盖值。
    testProvider: (id: string, body: TestProviderRequest = {}) =>
      call<TestProviderResult>("POST", `/providers/${enc(id)}/test`, body),
    // refreshRoutes：刷路由表（models.dev 快照 → model_route 落库），回 {provider, models, error?}。
    refreshRoutes: (id: string) =>
      call<RefreshRoutesResult>("POST", `/providers/${enc(id)}/refresh-routes`),
  };
}

