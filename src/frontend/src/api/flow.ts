import type { LastPayload } from "./chat.ts";

export type {
  FlowEdge,
  FlowGraph,
  FlowNode,
  FlowNodeData,
  FlowNodeType,
  FlowPosition,
  FlowPrompt,
} from "./flow.generated.ts";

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
