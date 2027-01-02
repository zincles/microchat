import type { ImageFamily } from "./image.ts";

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
  image_family?: ImageFamily;
  thinking_levels?: string[];
  server_tools?: string[];
  local_tools?: string[];
  matched_rules?: string[];
  replay_reasoning: boolean;
}

export interface ModelListItem {
  provider: string;
  provider_name: string | null;
  group?: ProviderGroup;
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
  image_family?: ImageFamily;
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
  // 缺省沿用先前规则，空串清除已设置的系列。
  image_family?: ImageFamily | "";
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

type BuiltinRule = ModelDefineRule & { builtin: boolean; disabled: boolean; match_description?: string };

export type BuiltinModelRule =
  | BuiltinRule
  | (Omit<ModelRuleGroup, "rules"> & { rules: BuiltinRule[] });

export interface ModelRulesView {
  model_define_rules: ModelRule[];
  builtin_model_rules: BuiltinModelRule[];
  disabled_builtin_model_rules: string[];
  protocol_options?: ProtocolOption[];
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

export interface ProviderGroup {
  id: string;
  name: string;
}

export interface StrategyCandidate {
  provider: string;
  model: string;
}

export interface ProviderStrategy {
  model: string;
  candidates: StrategyCandidate[];
  mode?: string;
}

export interface ProviderView {
  id: string;
  group?: ProviderGroup;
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
  hidden_in_picker?: boolean;
  strategy?: ProviderStrategy;
  image_families?: ImageFamily[];
  image_models?: ModelView[];
  // 当前渠道自己的覆盖规则（应用在全局规则之后，优先）。
  model_define_rules?: ModelRule[];
}

export interface DiscoveredProviderModel {
  id: string;
  name: string;
  owned_by?: string;
}

export interface TestProviderResult {
  ok: boolean;
  models: number;
  filtered: number;
  discovered?: DiscoveredProviderModel[];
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

export interface CreateProviderRequest {
  id: string;
  group_id?: string;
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
  hidden_in_picker?: boolean;
  strategy?: ProviderStrategy;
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
  hidden_in_picker?: boolean;
  strategy?: ProviderStrategy;
}

export interface TestProviderRequest {
  vendor?: string;
  protocol?: string;
  base_url?: string;
  api_key?: string;
  model_filter?: string;
}
