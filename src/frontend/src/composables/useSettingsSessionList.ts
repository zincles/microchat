import { computed, shallowReadonly, shallowRef } from "vue";
import type { SessionView } from "../api/types.ts";
import { useSettingsReads } from "./useSettingsReads.ts";

export function useSettingsSessionList(load: () => Promise<SessionView[]>) {
  const rows = shallowRef<SessionView[]>([]);
  const { reads, readSetting, ensureRead, awaitingFirstRead } = useSettingsReads(["sessions"] as const);
  const status = computed(() => ({
    waiting: awaitingFirstRead("sessions"),
    ready: reads.sessions.ready,
    error: reads.sessions.error,
  }));

  function refresh(): Promise<void> {
    return readSetting("sessions", load, (data) => { rows.value = data; }, "拉列表失败");
  }

  function ensureLoaded(): void {
    ensureRead("sessions", refresh);
  }

  async function refreshIfLoaded(): Promise<void> {
    if (reads.sessions.ready || reads.sessions.pending) await refresh();
  }

  return { rows: shallowReadonly(rows), status, ensureLoaded, refresh, refreshIfLoaded };
}
