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

/** 统一错误面：message 是后端文案，code 原样带上。 */
export interface ApiError extends Error {
  code: string | null;
  status: number;
}
