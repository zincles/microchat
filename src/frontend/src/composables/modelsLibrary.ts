import { shallowReadonly, shallowRef, type ShallowRef } from "vue";
import type { ModelListItem } from "../api/types.ts";

interface ModelsApi {
  models(): Promise<ModelListItem[]>;
}

export interface ModelsLibrary {
  snapshot: Readonly<ShallowRef<ModelListItem[] | null>>;
  refresh(force?: boolean): Promise<ModelListItem[]>;
}

const FRESH_MS = 30_000;
const libraries = new WeakMap<ModelsApi, ModelsLibrary>();

// 所有使用同一个 API 客户端的模型选择器共用快照；运行实例或测试客户端之间隔离。
export function modelsLibrary(api: ModelsApi): ModelsLibrary {
  const existing = libraries.get(api);
  if (existing) return existing;

  const snapshot = shallowRef<ModelListItem[] | null>(null);
  let fetchedAt = 0;
  let generation = 0;
  let inflight: Promise<ModelListItem[]> | null = null;

  async function load(): Promise<ModelListItem[]> {
    try {
      for (;;) {
        const requested = generation;
        try {
          const result = await api.models();
          if (requested !== generation) continue;
          fetchedAt = Date.now();
          snapshot.value = result;
          if (requested === generation) return result;
        } catch (error) {
          if (requested === generation) throw error;
        }
      }
    } finally {
      inflight = null;
    }
  }

  function refresh(force = false): Promise<ModelListItem[]> {
    if (force) {
      generation++;
      fetchedAt = 0;
    }
    if (inflight) return inflight;
    if (snapshot.value && Date.now() - fetchedAt < FRESH_MS) return Promise.resolve(snapshot.value);
    inflight = Promise.resolve().then(load);
    return inflight;
  }

  const library = { snapshot: shallowReadonly(snapshot), refresh };
  libraries.set(api, library);
  return library;
}
