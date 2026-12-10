// 按请求顺序将各协议的对话输入投影为可展开的分块。

export interface WireLike {
  method?: unknown;
  url?: unknown;
  body?: unknown;
  annotations?: unknown;
}

export interface ParsedAnnotation {
  index: number;
  type: string;
  promptId: string;
  depth?: number;
  order?: number;
}

export interface ParsedWireMessage {
  role: string;
  name: string;
  content: string;
  chars: number;
  reasoning: string;
  toolCallId: string;
  toolCalls: string;
  callId?: string;
  annotation: ParsedAnnotation | null;
}

export interface ParsedWire {
  meta: {
    method: string;
    url: string;
    model: string;
    stream: boolean;
    tools: number;
  };
  messages: ParsedWireMessage[];
}

// chars：按 **rune** 数（CJK 一个字算一个 —— 与界面别处的"N 字"同一口径）。
function runeLen(s: string): number {
  return [...s].length;
}

// previewBlock：折叠态的**单行预览**（前 n 个 rune + 省略号；换行压成空格，单行显示）。
export function previewBlock(content: unknown, n = 90): string {
  const flat = String(content ?? "").replace(/\s+/g, " ").trim();
  const runes = [...flat];
  return runes.length > n ? runes.slice(0, n).join("") + "…" : flat;
}

function wireObject(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === "object" ? value as Record<string, unknown> : {};
}

function wireText(value: unknown): string {
  return typeof value === "string" ? value : value == null ? "" : (JSON.stringify(value, null, 2) ?? "");
}

function responseText(value: unknown, types: readonly string[]): string {
  if (Array.isArray(value)) {
    const parts = value.map(wireObject);
    if (parts.every(p => typeof p.type === "string" && types.includes(p.type) && typeof p.text === "string")) {
      return parts.map(p => p.text).join("\n");
    }
  }
  return wireText(value);
}

function responseItem(raw: unknown, annotation: ParsedAnnotation | null): ParsedWireMessage {
  const item = wireObject(raw);
  const type = typeof item.type === "string" ? item.type : "";
  const role = typeof item.role === "string" ? item.role : type || "?";
  let content: string;
  if (typeof item.role === "string" && (!type || type === "message")) {
    content = responseText(item.content, ["input_text", "output_text"]);
  } else if (type === "function_call" && item.arguments != null) {
    content = wireText(item.arguments);
  } else if (type === "function_call_output" && item.output != null) {
    content = responseText(item.output, ["input_text"]);
  } else if (type === "reasoning") {
    content = responseText(item.summary, ["summary_text"]) ||
      (item.encrypted_content ? "（加密推理）" : wireText(raw));
  } else {
    content = wireText(raw);
  }
  return {
    role, content, chars: runeLen(content), annotation,
    name: typeof item.name === "string" ? item.name : "",
    callId: typeof item.call_id === "string" ? item.call_id : undefined,
    reasoning: "", toolCallId: "", toolCalls: "",
  };
}

export function parseWireMessages(wire: WireLike | null | undefined): ParsedWire | null {
  const body = wire?.body;
  if (!body || typeof body !== "object") return null;
  const b = body as Record<string, unknown>;
  const url = typeof wire?.url === "string" ? wire.url : "";
  const geminiMethod = url.match(/\/models\/([^/?#]+):(streamGenerateContent|generateContent)(?:[?#]|$)/);
  const gemini = !!geminiMethod && Array.isArray(b.contents);
  const anthropic = /\/messages\/?(?:[?#].*)?$/.test(url);
  const response = (Array.isArray(b.input) || typeof b.input === "string") &&
    (!Array.isArray(b.messages) || /\/responses\/?(?:[?#].*)?$/.test(url));
  if (!gemini && !response && !Array.isArray(b.messages)) return null;
  const annotations = new Map<number, ParsedAnnotation>();
  if (Array.isArray(wire?.annotations)) {
    for (const raw of wire.annotations) {
      const item = wireObject(raw);
      const index = Number(item.index);
      if (!Number.isInteger(index) || index < 0) continue;
      const depth = Number(item.depth);
      const order = Number(item.order);
      annotations.set(index, {
        index,
        type: typeof item.type === "string" ? item.type : "",
        promptId: typeof item.prompt_id === "string" ? item.prompt_id : "",
        depth: Number.isFinite(depth) ? depth : undefined,
        order: Number.isFinite(order) ? order : undefined,
      });
    }
  }
  const messages = gemini ? b.contents as unknown[] : response
    ? (typeof b.input === "string" ? [{ role: "user", content: b.input }] : b.input as unknown[])
    : b.messages as unknown[];
  const blocks = messages.map((raw, index) => {
    const annotation = annotations.get(index) ?? null;
    if (gemini) {
      const item = wireObject(raw);
      return chatItem({ role: item.role === "model" ? "assistant" : item.role, content: geminiParts(item.parts) }, annotation);
    }
    if (anthropic) {
      const item = wireObject(raw);
      return chatItem({ ...item, content: responseText(item.content, ["text"]) }, annotation);
    }
    return response ? responseItem(raw, annotation) : chatItem(raw, annotation);
  });
  if (response && typeof b.instructions === "string") {
    blocks.unshift(responseItem({ role: "instructions", content: b.instructions }, null));
  }
  if (anthropic && b.system != null) {
    blocks.unshift(chatItem({ role: "system", content: responseText(b.system, ["text"]) }, null));
  }
  if (gemini && b.systemInstruction != null) {
    blocks.unshift(chatItem({ role: "system", content: geminiParts(wireObject(b.systemInstruction).parts) }, null));
  }
  return {
    meta: {
      method: typeof wire?.method === "string" ? wire.method : "",
      url,
      model: typeof b.model === "string" ? b.model : geminiMethod?.[1] ?? "",
      stream: b.stream === true || geminiMethod?.[2] === "streamGenerateContent",
      tools: Array.isArray(b.tools) ? b.tools.length : 0,
    },
    messages: blocks,
  };
}

function geminiParts(value: unknown): string {
  if (Array.isArray(value)) {
    const parts = value.map(wireObject);
    if (parts.every(part => typeof part.text === "string" && !part.thought)) {
      return parts.map(part => part.text).join("\n");
    }
  }
  return wireText(value);
}

function chatItem(raw: unknown, annotation: ParsedAnnotation | null): ParsedWireMessage {
  const m = wireObject(raw);
  const content = typeof m.content === "string" ? m.content : m.content == null ? "" : (JSON.stringify(m.content) ?? "");
  const rawCalls = Array.isArray(m.tool_calls) ? m.tool_calls : [];
  return {
    role: typeof m.role === "string" ? m.role : "?",
    name: typeof m.name === "string" ? m.name : "",
    content,
    chars: runeLen(content),
    reasoning: typeof m.reasoning_content === "string" ? m.reasoning_content : "",
    toolCallId: typeof m.tool_call_id === "string" ? m.tool_call_id : "",
    annotation,
    toolCalls: rawCalls.map((t) => {
      const name = wireObject(wireObject(t).function).name;
      return typeof name === "string" ? name : "?";
    }).join("、"),
  };
}
