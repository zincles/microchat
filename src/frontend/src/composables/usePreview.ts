// 出站预演（右栏载荷）：会话里问 /sessions/{id}/outgoing，草稿问 /outgoing；
// 压缩载荷问 /compact/payload；会话世代与请求序号丢弃迟到的响应。
import { shallowRef, watch } from "vue";
import type { CreateSessionRequest, DraftOutgoingRequest, LastPayload, PayloadPreview } from "../api/types.ts";

interface PreviewApi {
  draftOutgoing(body: DraftOutgoingRequest): Promise<LastPayload>;
  outgoingPreview(id: string, content?: string): Promise<LastPayload>;
  compactPayload(id: string, blocks?: number): Promise<PayloadPreview>;
}

export interface PreviewDeps {
  api: PreviewApi;
  toast: (text: string, kind?: string) => void;
  getEpoch: () => number;
  getSessionID: () => string | null;
  isDraft: () => boolean;
  getDraftId: () => string | null;
  getDraftSessionRequest: (id: string) => CreateSessionRequest;
  getText: () => string;
  previewOn: () => boolean;
}

export function usePreview({
  api, toast, getEpoch, getSessionID, isDraft, getDraftId, getDraftSessionRequest, getText, previewOn,
}: PreviewDeps) {
  let previewSeq = 0;
  let compactGeneration = 0;
  const inputPreview = shallowRef<{ text: string; wire: LastPayload | null; loading: boolean; error: string } | null>(null);
  const compactPreviewLoading = shallowRef(false);
  const compactInfo = shallowRef<PayloadPreview | null>(null);

  function clearInputPreview(): void {
    previewSeq++;
    inputPreview.value = null;
  }

  function resetPreviews(): void {
    clearInputPreview();
    compactGeneration++;
    compactInfo.value = null;
    compactPreviewLoading.value = false;
  }

  watch([getEpoch, isDraft, getSessionID, getDraftId], resetPreviews, { flush: "sync" });
  watch([getText, previewOn], clearInputPreview, { flush: "sync" });

  async function previewPayload(value: string): Promise<void> {
    if (!previewOn() || !value.trim() || value.startsWith("/") || value !== getText()) return;
    const epoch = getEpoch();
    const draft = isDraft();
    const id = draft ? getDraftId() : getSessionID();
    if (!id) return;
    const seq = ++previewSeq;
    const current = () => seq === previewSeq && epoch === getEpoch() && draft === isDraft() &&
      id === (draft ? getDraftId() : getSessionID()) && previewOn() && value === getText();
    inputPreview.value = { text: value, wire: null, loading: true, error: "" };
    try {
      const out = draft
        ? await api.draftOutgoing({ ...getDraftSessionRequest(id), id, content: value })
        : await api.outgoingPreview(id, value);
      if (current()) inputPreview.value = { text: value, wire: out, loading: false, error: "" };
    } catch (err: unknown) {
      if (!current()) return;
      const code = typeof err === "object" && err !== null && "code" in err
        ? (err as { code?: unknown }).code : null;
      if (!draft && code === "invalid") return;
      const message = err instanceof Error ? err.message : String(err);
      inputPreview.value = { text: value, wire: null, loading: false, error: `预演失败：${message}` };
      toast(`预演失败：${message}`, "error");
    } finally {
      if (current() && inputPreview.value?.loading) inputPreview.value = null;
    }
  }

  function refreshPreview(): void {
    void previewPayload(getText());
  }

  async function previewCompactPayload(blocks?: number | null): Promise<void> {
    const sid = getSessionID();
    if (isDraft() || !sid) {
      toast("这是新对话：先发一句话再预览压缩", "error");
      return;
    }
    if (compactPreviewLoading.value) return;
    const epoch = getEpoch();
    const generation = compactGeneration;
    const current = () => generation === compactGeneration && epoch === getEpoch() && !isDraft() && sid === getSessionID();
    compactPreviewLoading.value = true;
    try {
      const result = await api.compactPayload(sid, blocks ?? undefined);
      if (current()) compactInfo.value = result;
    } catch (err: unknown) {
      if (current()) toast(`压缩载荷预演失败：${err instanceof Error ? err.message : String(err)}`, "error");
    } finally {
      if (current()) compactPreviewLoading.value = false;
    }
  }

  return { inputPreview, compactInfo, compactPreviewLoading, resetPreviews, previewPayload, refreshPreview, previewCompactPayload };
}
