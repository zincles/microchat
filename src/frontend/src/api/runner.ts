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
