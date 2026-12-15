import type { FlowGraph } from "./flow.generated.ts";

export interface UpdateSecurityRequest {
  entrance: string;
  unauthorized: "404" | "403" | "blackhole";
}

export interface SecuritySettings extends UpdateSecurityRequest {
  enabled: boolean;
  mode: "single" | "multi";
  user_id: string;
  username: string;
  password_configured: boolean;
}

export interface AbilityToggle {
  enabled?: boolean;
  provider?: string;
  model?: string;
  model_source?: "global" | "session" | "agent" | string;
  prompt?: string;
  segments?: string[];
}

export interface AgentAvatar {
  kind: "emoji" | "image" | "";
  emoji?: string;
  image_id?: string;
}

/** 服务端只保存 image_id；image_data 仅用于创建 / 修改时的上传。 */
export interface AgentAvatarInput extends AgentAvatar {
  image_data?: string;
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

export interface AgentModel {
  provider: string;
  model: string;
}

export interface Agent {
  id: string;
  name: string;
  builtin?: boolean;
  hidden?: boolean;
  /** 列表里显示的一句人话；不参与提示词拼装。 */
  description?: string;
  /** 空 / "prompt" = 传统提示词 Agent；"flow" = FlowAgent（图驱动）。 */
  kind?: "prompt" | "flow" | "";
  /** FlowAgent 的图；传统 Agent 为空。 */
  flow?: FlowGraph | null;
  system_prompt: string;
  first_message?: string;
  alternate_greetings?: string[];
  segments?: string[];
  /** 只追加到本轮最新用户消息的出站内容，不回写历史。 */
  latest_prompt_segments?: string[];
  prompt_entries?: PromptEntry[];
  preset_id?: string;
  abilities?: Record<string, AbilityToggle>;
  /** 新建对话草稿使用的模型；空 = 保留当前模型。 */
  default_model?: AgentModel;
  /** 空 = 使用名称首字；emoji / image 二选一。 */
  avatar?: AgentAvatar;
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
  alternate_greetings?: string[];
  segments?: string[];
  latest_prompt_segments?: string[];
  prompt_entries?: PromptEntry[];
  preset_id?: string;
  default_model?: AgentModel;
  avatar?: AgentAvatarInput;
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
  alternate_greetings?: string[];
  segments?: string[];
  latest_prompt_segments?: string[];
  prompt_entries?: PromptEntry[];
  preset_id?: string;
  abilities?: Record<string, AbilityToggle>;
  default_model?: AgentModel;
  avatar?: AgentAvatarInput;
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

export interface MessageEditorPrefs {
  reasoning: boolean;
  fullscreen: boolean;
}

export interface FeaturePrefs {
  disabled?: string[];
}

export type ColorMode = "light" | "dark" | "auto";
export type ThemeStyle = "md3" | "miuix";
export type StreamEffect = "typewriter" | "fade";

export interface Prefs {
  markdown: MarkdownPrefs;
  theme?: string;
  theme_style?: ThemeStyle;
  liquid_glass?: boolean;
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
  features?: FeaturePrefs;
  stream_effect?: StreamEffect;
  update_auto_check?: boolean;
  update_auto_rebase?: boolean;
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
