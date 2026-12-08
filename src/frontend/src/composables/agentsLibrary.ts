import { readonly, shallowRef, type ShallowRef } from "vue";
import type { AgentsConfig } from "../api/types.ts";

export interface AgentsSnapshotApi {
  agentsSnapshot(etag?: string): Promise<{ data: AgentsConfig; etag: string | null } | null>;
}

export interface AgentsLibraryResource {
  snapshot: Readonly<ShallowRef<AgentsConfig | null>>;
  refresh(): Promise<void>;
  invalidate(): void;
}

export function createAgentsLibraryResource(api: AgentsSnapshotApi): AgentsLibraryResource {
  const value = shallowRef<AgentsConfig | null>(null);
  let etag: string | undefined;
  let generation = 0;
  let inflight: Promise<void> | null = null;

  function refresh(): Promise<void> {
    if (inflight) return inflight;
    async function load(): Promise<void> {
      try {
        for (;;) {
          const requested = generation;
          try {
            const result = await api.agentsSnapshot(etag);
            if (requested !== generation) continue;
            if (result !== null) {
              etag = result.etag ?? undefined;
              value.value = result.data;
            }
            if (requested === generation) return;
          } catch (error) {
            if (requested === generation) throw error;
          }
        }
      } finally {
        inflight = null;
      }
    }
    inflight = Promise.resolve().then(load);
    return inflight;
  }

  function invalidate(): void {
    generation++;
    if (!inflight) void refresh().catch(() => {});
  }

  return { snapshot: readonly(value) as Readonly<ShallowRef<AgentsConfig | null>>, refresh, invalidate };
}
