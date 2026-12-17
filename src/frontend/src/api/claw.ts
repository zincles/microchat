export interface Claw {
  id: string;
  name: string;
  description: string;
  session_id: string;
  provider: string;
  model: string;
  agent_id: string;
  schedule_enabled: boolean;
  schedule_minutes: number;
  wake_prompt: string;
  next_wake_at: number;
  last_wake_at: number;
  webhook_token: string;
  created_at: number;
  updated_at: number;
}

export interface ClawRun {
  id: string;
  claw_id: string;
  source: string;
  prompt: string;
  status: string;
  error?: string;
  message_id?: string;
  created_at: number;
}

export interface ClawWorkspaceFile {
  path: string;
  name: string;
  kind: "file" | "dir";
  size: number;
  updated_at: number;
}

export interface ClawFileContent {
  name: string;
  content: string;
}

export interface CreateClawRequest {
  name: string;
  description?: string;
}

export interface UpdateClawRequest {
  name?: string;
  description?: string;
  schedule_enabled?: boolean;
  schedule_minutes?: number;
  wake_prompt?: string;
}
