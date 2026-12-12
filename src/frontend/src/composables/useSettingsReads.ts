import { reactive } from "vue";
import type { SettingsLocation } from "../utils/settingsCatalog.ts";

export const settingsReadKeys = ["chat", "defaults", "agents", "providers", "providerGroups", "models", "sessions", "tavern"] as const;
type SettingsReadKey = (typeof settingsReadKeys)[number];

export function requiredSettingsReads(
  page: SettingsLocation["page"] | "home" | "all",
  channelListVisible: boolean,
  agentNeedsPresets: boolean,
): readonly SettingsReadKey[] {
  switch (page) {
    case "chat": return ["chat", "defaults", "agents", "providers", "models"];
    case "agent": return agentNeedsPresets ? ["agents", "tavern"] : ["agents"];
    case "prompt": return ["agents"];
    case "tavern": return ["agents", "tavern"];
    case "provider": return channelListVisible ? ["providers", "providerGroups"] : [];
    case "session": return ["sessions"];
    case "all": return [];
    case "home": return ["providers", "agents"];
    default: return [];
  }
}

interface ReadState {
  pending: boolean;
  ready: boolean;
  error: string;
  request: number;
}
function readState(): ReadState {
  return { pending: false, ready: false, error: "", request: 0 };
}

export function useSettingsReads<Key extends string>(keys: readonly Key[]) {
  const reads = reactive(Object.fromEntries(keys.map((key) => [key, readState()]))) as Record<Key, ReadState>;

  async function readSetting<T>(key: Key, load: () => Promise<T>, apply: ((data: T) => void) | null, failure: string): Promise<void> {
    const state = reads[key];
    const request = ++state.request;
    state.pending = true;
    state.error = "";
    try {
      const data = await load();
      if (state.request !== request) return;
      apply?.(data);
      state.ready = true;
    } catch (e) {
      if (state.request === request) state.error = `${failure}：${e instanceof Error ? e.message : String(e)}`;
    } finally {
      if (state.request === request) state.pending = false;
    }
  }

  function ensureRead(key: Key, load: () => Promise<void>): void {
    const state = reads[key];
    if (!state.pending && !state.ready) void load();
  }

  function awaitingFirstRead(key: Key): boolean {
    const state = reads[key];
    return !state.ready && (state.pending || !state.error);
  }

  return { reads, readSetting, ensureRead, awaitingFirstRead };
}
