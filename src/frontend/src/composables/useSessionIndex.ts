import { computed, shallowReactive, shallowRef } from "vue";
import type { Session, SessionView, UpdateSessionRequest } from "../api/types.ts";

interface SessionIndexApi {
  listSessions(): Promise<SessionView[]>;
  patchSession(id: string, body: UpdateSessionRequest): Promise<Session>;
}

export function useSessionIndex(api: SessionIndexApi) {
  const snapshot = shallowRef<SessionView[]>([]);
  const loading = shallowRef(true);
  const refreshing = shallowRef(false);
  const writes = new Map<string, Promise<unknown>>();
  const optimistic = shallowReactive(new Map<string, Partial<Session>>());
  const sessions = computed(() => snapshot.value.map((item) => {
    const pending = optimistic.get(item.id);
    return pending ? { ...item, ...pending } : item;
  }));
  let fetchedAt = 0;
  let readSequence = 0;
  let writeRevision = 0;
  let currentRead: { revision: number; promise: Promise<SessionView[] | null> } | undefined;

  function seed(items: SessionView[]): void {
    if (readSequence || fetchedAt || writeRevision) return;
    snapshot.value = items;
    fetchedAt = Date.now();
    loading.value = false;
  }

  async function refresh(): Promise<SessionView[] | null> {
    // 读到写入之前的整表会回退标题、模型和收藏。等已有写入结束再发请求。
    while (writes.size) await Promise.allSettled(writes.values());
    if (currentRead?.revision === writeRevision) return currentRead.promise;
    const revision = writeRevision;
    const sequence = ++readSequence;
    refreshing.value = true;
    const promise = Promise.resolve().then(() => api.listSessions()).then((items) => {
      if (sequence !== readSequence || revision !== writeRevision) return null;
      snapshot.value = items;
      fetchedAt = Date.now();
      return items;
    }).finally(() => {
      if (currentRead?.promise !== promise) return;
      currentRead = undefined;
      refreshing.value = false;
      loading.value = false;
    });
    currentRead = { revision, promise };
    return promise;
  }

  function remember(view: SessionView): void {
    writeRevision++;
    snapshot.value = [view, ...snapshot.value.filter((item) => item.id !== view.id)];
  }

  function forget(id: string): void {
    writeRevision++;
    snapshot.value = snapshot.value.filter((item) => item.id !== id);
  }

  async function patch(id: string, body: UpdateSessionRequest, preview?: Partial<Session>): Promise<Session> {
    // 同会话的 PATCH 按操作顺序提交，整份回执不会把前一笔已保存的字段盖掉。
    writeRevision++;
    const previous = writes.get(id);
    const save = async () => {
      if (preview) optimistic.set(id, preview);
      try {
        const updated = await api.patchSession(id, body);
        snapshot.value = snapshot.value.map((item) => item.id === id ? { ...item, ...updated } : item);
        return updated;
      } finally {
        if (preview) optimistic.delete(id);
      }
    };
    const request = previous ? previous.then(save, save) : save();
    writes.set(id, request);
    try {
      return await request;
    } finally {
      if (writes.get(id) === request) writes.delete(id);
    }
  }

  return { sessions, persisted: computed(() => snapshot.value), loading, refreshing, seed, refresh, remember, forget, patch, invalidate: () => { writeRevision++; }, fetchedAt: () => fetchedAt };
}
