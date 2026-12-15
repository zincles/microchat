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

/** 角色卡只读解析结果：字段已经整理成 Agent 可导入的形状，PNG 卡片还带头像。 */
export interface TavernCharacterCard {
  name: string;
  description?: string;
  system_prompt: string;
  first_message?: string;
  alternate_greetings?: string[];
  avatar_data_url?: string;
  source_format: "png" | "json";
  spec?: string;
  warnings?: string[];
}
