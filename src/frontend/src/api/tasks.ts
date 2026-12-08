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

export interface CancelTaskResult {
  canceled: boolean;
}
