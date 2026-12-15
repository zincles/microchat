// Agent 卡带（2026-10-11 用户定）：**agent 自己 + 它引用到的用户段**（id + 原文）——
// 结构照旧按 id 引用（**不拼平**）：段随卡带走 ⇒ 仍是零依赖，导进去还能继续组合、编辑。
//
// - 内置段**不带**（每台装完都有；且内置 id 保留、也造不出来）——agent 里对内置的引用照旧有效。
// - 导入的合并规则：系统里已有同 id 的段（用户段或内置）⇒ **丢弃卡带那份**（用本地的）；
//   没有 ⇒ 建它，并打上「导入」来源标记（`imported: true`）。
// - v1 老卡带（agent 的提示词已拼平、无 `segments` 数组）照样能导：字段都可缺省。
import type { AbilityToggle, Agent, AgentModel, Segment } from "../api/types.ts";
import { ABILITY_IDS } from "./format.ts";

export const CARTRIDGE_VERSION = 5;

export interface CartridgeAgent {
  name: string;
  description?: string;
  system_prompt: string;
  segments: string[];
  latest_prompt_segments: string[];
  first_message: string;
  alternate_greetings?: string[];
  default_model?: AgentModel;
  abilities: Record<string, AbilityToggle>;
  prepend_state: boolean;
}

export interface Cartridge {
  version: number;
  agent: CartridgeAgent;
  segments: Array<{ id: string; text: string }>;
}

export interface CartridgeSegment extends Segment {
  builtin?: boolean;
}

// buildCartridge：agent（`GET /agents` 的形状）+ 段库 ⇒ 卡带对象。
type CartridgeSource = Pick<Agent, "name" | "description" | "system_prompt" | "segments" | "latest_prompt_segments" | "first_message" | "alternate_greetings" | "default_model" | "abilities" | "prepend_state">;

export function buildCartridge(agent: CartridgeSource, segments?: CartridgeSegment[] | null): Cartridge {
  const refs = (agent.segments ?? []).map((x) => String(x));
  const latestRefs = (agent.latest_prompt_segments ?? []).map((x) => String(x));
  // 能力和本轮用户消息都能引用段；卡带必须携带全部非内置依赖。
  const abilityRefs = ABILITY_IDS.flatMap((id) => (agent.abilities?.[id]?.segments ?? []).map((x) => String(x)));
  const bundled: Array<{ id: string; text: string }> = [];
  for (const id of [...new Set([...refs, ...latestRefs, ...abilityRefs])]) {
    const seg = (segments ?? []).find((s) => s.id === id);
    if (seg && !seg.builtin) bundled.push({ id: seg.id, text: seg.text }); // 内置不带
  }
  return {
    version: CARTRIDGE_VERSION,
    agent: {
      name: agent.name ?? "",
      description: agent.description ?? "",
      system_prompt: agent.system_prompt ?? "", // base 原文（不拼平）
      segments: refs, // 引用照旧
      latest_prompt_segments: latestRefs,
      first_message: agent.first_message ?? "",
      alternate_greetings: (agent.alternate_greetings ?? []).map((text) => String(text)),
      default_model: agent.default_model,
      abilities: agent.abilities ?? {},
      prepend_state: !!agent.prepend_state,
      // ⚠ 没有 `display_mode`（2026-10-27 删）：显示只有一种形态，卡带里不必再记。
      // 老卡带里带着它也不报错 —— 读进来时没人看，下次导出自然就没了。
    },
    segments: bundled,
  };
}

// cartridgeAgent：从卡带文件里取 {agent, segments}（形状不对 ⇒ 抛说得清的错）。
export function cartridgeAgent(doc: unknown): { agent: CartridgeAgent; segments: Array<{ id: string; text: string }> } {
  const root: Record<string, unknown> = doc !== null && typeof doc === "object" ? (doc as Record<string, unknown>) : {};
  const rawAgent = root.agent;
  if (!rawAgent || typeof rawAgent !== "object") throw new Error("这不是 agent 卡带（缺 agent 对象）");
  const agent = rawAgent as Record<string, unknown>;
  if (!String(agent.name ?? "").trim()) throw new Error("卡带里没有名字（agent.name）");
  const segments: Array<{ id: string; text: string }> = [];
  const rawSegments = Array.isArray(root.segments) ? root.segments : [];
  for (const raw of rawSegments) {
    const s: Record<string, unknown> = raw !== null && typeof raw === "object" ? raw : {};
    const id = String(s.id ?? "").trim();
    if (!id) throw new Error("卡带里有空 id 的段");
    segments.push({ id, text: String(s.text ?? "") });
  }
  const abilities: Record<string, AbilityToggle> =
    agent.abilities !== null && typeof agent.abilities === "object"
      ? (agent.abilities as Record<string, AbilityToggle>)
      : {};
  const rawDefaultModel = agent.default_model !== null && typeof agent.default_model === "object"
    ? agent.default_model as Record<string, unknown>
    : null;
  const defaultModel = rawDefaultModel && String(rawDefaultModel.provider ?? "").trim() && String(rawDefaultModel.model ?? "").trim()
    ? { provider: String(rawDefaultModel.provider), model: String(rawDefaultModel.model) }
    : undefined;
  return {
    agent: {
      name: String(agent.name).trim(),
      description: String(agent.description ?? ""),
      system_prompt: String(agent.system_prompt ?? ""),
      segments: Array.isArray(agent.segments) ? agent.segments.map((x) => String(x)) : [],
      latest_prompt_segments: Array.isArray(agent.latest_prompt_segments) ? agent.latest_prompt_segments.map((x) => String(x)) : [],
      first_message: String(agent.first_message ?? ""),
      alternate_greetings: Array.isArray(agent.alternate_greetings)
        ? agent.alternate_greetings.map((x) => String(x)).filter((x) => x.trim() !== "")
        : [],
      default_model: defaultModel,
      abilities,
      prepend_state: !!agent.prepend_state,
    },
    segments,
  };
}
