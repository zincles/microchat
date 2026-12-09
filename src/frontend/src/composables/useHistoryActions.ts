import { computed, ref, shallowRef, reactive, type Ref } from "vue";
import type { createApi } from "../api/client.ts";
import type { DeletionPlan } from "../api/types.ts";
import { editRerollTarget, type ChatSummary } from "../utils/chatrows.ts";
import { deletionPlanSummary } from "../utils/format.ts";
import { errCode, errText, type AppRow, type ConfirmOptions, type EditableSummary, type MessageEditResult } from "../types/app.ts";

type ConfirmText = (plan: DeletionPlan) => string;

interface HistoryActionsDeps {
  api: Pick<ReturnType<typeof createApi>, "deletionPreview" | "deleteMessages" | "compact" | "status" | "undoPreview" | "undoSummary">;
  toast: (text: string, kind?: string) => void;
  askConfirm: (text: string, options?: ConfirmOptions) => Promise<boolean>;
  getSessionID: () => string | null;
  getEpoch: () => number;
  markHistoryChanged: () => void;
  isFlow: () => boolean;
  loadingSession: Ref<boolean>;
  vueMessages: Ref<AppRow[]>;
  applyMessageDeletion: (id: string, plan: DeletionPlan) => void;
  reloadWindow: () => Promise<boolean>;
  reloadWindowKeepingScroll: (opts?: { onlyIfUnchanged?: boolean }) => Promise<boolean>;
  refreshContext: (id: string) => void;
  refreshRerolls: () => void;
  refreshTasks: () => void;
  canContinue: () => boolean;
  resend: () => Promise<void>;
  rerollNow: (id: string) => Promise<void>;
  regenerateNow: (id: string) => Promise<void>;
  summaryRefresh: (id: string) => Promise<void>;
  summaryVersion: (delta: number) => Promise<void>;
}

export function useHistoryActions({
  api, toast, askConfirm, getSessionID, getEpoch, markHistoryChanged, isFlow,
  loadingSession, vueMessages, applyMessageDeletion, reloadWindow, reloadWindowKeepingScroll,
  refreshContext, refreshRerolls, refreshTasks, canContinue, resend, rerollNow, regenerateNow, summaryRefresh, summaryVersion,
}: HistoryActionsDeps) {
  const compactStarting = shallowRef(false);
  const undoSummaryAction = shallowRef<{ id: string; loading: boolean } | null>(null);
  const summaryCandidateAction = shallowRef<{ id: string; action: "refresh" | "previous" | "next" } | null>(null);

  let editorKey = 0;
  const summaryEditTarget = shallowRef<{ key: number; openedAt: number; sessionId: string; summary: EditableSummary } | null>(null);
  const messageEditTarget = ref<{
    key: number;
    openedAt: number;
    sessionId: string;
    message: AppRow & { id: string };
    startWithReasoning: boolean;
    rerollable: boolean;
    rerollTargetId: string | null;
  } | null>(null); // 编辑中的消息（MessageEditor 模态）

  function isUnansweredTail(id: string): boolean {
    // 流式占位与错误提示没有存档 ID，尾条以实际消息为准。
    const tail = vueMessages.value.findLast(row => !!row.messageId);
    return tail?.role === "user" && tail.messageId === id;
  }

  const messageEditSendable = computed(() => {
    const target = messageEditTarget.value;
    return !!target && isUnansweredTail(target.message.id);
  });

  // 打开消息编辑器（新窗口，2026-11-02 用户定）：不再在气泡里就地换 textarea。
  // message 可以是消息列里的行，也可以是 /edit 从 vueMessages 里挑的原对象。
  function openMessageEditor(message: AppRow, startWithReasoning = false): void {
    const mid = message?.messageId ?? message?.id;
    const sid = getSessionID();
    if (!mid || !sid || loadingSession.value) return;
    // 重摇只认尾条 assistant：编辑它自己、或编辑它前面那条 user，才能「保存并重摇」。
    const rerollTargetId = editRerollTarget(vueMessages.value, mid);
    messageEditTarget.value = {
      key: ++editorKey, openedAt: getEpoch(), sessionId: sid,
      message: { ...message, id: mid },
      startWithReasoning,
      rerollable: !!rerollTargetId,
      rerollTargetId,
    };
  }

  async function runSummaryCandidate(id: string, delta?: number): Promise<void> {
    if (summaryCandidateAction.value) return;
    const my = getEpoch();
    summaryCandidateAction.value = { id, action: delta === undefined ? "refresh" : delta < 0 ? "previous" : "next" };
    try {
      if (delta === undefined) await summaryRefresh(id);
      else await summaryVersion(delta);
    } finally {
      if (my === getEpoch()) summaryCandidateAction.value = null;
    }
  }

  function onBubbleEdit(mid: string | null | undefined): void {
    if (!mid) return;
    const m = vueMessages.value.find((x) => x.messageId === mid || x.id === mid);
    if (!m) { toast("那条消息已经不在了（多半被删了）：重进会话看看", "error"); return; }
    openMessageEditor(m);
  }
  // deleteMessagesFlow：消息级删除的唯一出口（气泡"删"与 /cut 共用）——预览 → 确认 → 执行；
  // 执行时 409（conflict：末尾变了，别人删过/改过）⇒ **重新预览再确认**（最多三轮），
  // 不是干弹一个错（AGENTS 的口径：核对字段不符 ⇒ 409 ⇒ 重新预览）。
  const messageDeletionRequests = reactive(new Map<string, "request" | "confirm">());
  async function deleteMessagesFlow(sid: string, mid: string, confirmTextFor: ConfirmText): Promise<void> {
    if (messageDeletionRequests.has(mid)) return;
    try {
      for (let i = 0; i < 3; i++) {
        messageDeletionRequests.set(mid, "request");
        const plan = await api.deletionPreview(sid, mid).catch((err) => {
          toast(`删除预览失败：${errText(err)}`, "error");
          return null;
        });
        if (!plan || sid !== getSessionID()) return;
        messageDeletionRequests.set(mid, "confirm");
        if (!(await askConfirm(confirmTextFor(plan), { destructive: true, action: "删除消息" })) || sid !== getSessionID()) return;
        messageDeletionRequests.set(mid, "request");
        let deleted: DeletionPlan;
        try {
          deleted = await api.deleteMessages(sid, mid, plan.last_deleted_message_id);
        } catch (err) {
          if (errCode(err) === "conflict" && i < 2) { toast("末尾变了：重新预览一眼再删", "error"); continue; }
          toast(`删除失败：${errText(err)}`, "error");
          return;
        }
        if (sid === getSessionID()) markHistoryChanged();
        applyMessageDeletion(sid, deleted);
        if (sid !== getSessionID()) return;
        const my = getEpoch();
        if (!vueMessages.value.some(row => row.stream)) {
          try { await reloadWindowKeepingScroll({ onlyIfUnchanged: true }); }
          catch (err) {
            if (my === getEpoch()) toast(`消息已删除，但刷新历史失败：${errText(err)}`, "error");
          }
        }
        if (my === getEpoch()) {
          refreshContext(sid);
          refreshRerolls();
        }
        return;
      }
    } finally {
      messageDeletionRequests.delete(mid);
    }
  }
  async function onBubbleDelete(mid: string | null | undefined, isLast: boolean): Promise<void> {
    if (!mid) return;
    const sid = getSessionID();
    if (!sid) return;
    await deleteMessagesFlow(sid, mid, (plan) => {
      const suffix = isLast
        ? "确认删除这条？"
        : `这不是最后一条：删它会连同之后 ${plan.deleted_message_ids.length - 1} 条一起删，确认？`;
      return `${deletionPlanSummary(plan)}，${suffix}`;
    });
  }

  function openSummaryEdit(sum: EditableSummary | ChatSummary | null): void {
    const sid = getSessionID();
    if (sid && sum?.id && !loadingSession.value) {
      summaryEditTarget.value = { key: ++editorKey, openedAt: getEpoch(), sessionId: sid, summary: sum as EditableSummary };
    }
  }
  async function onSummaryEdited(result: { sessionId: string; summaryId: string }): Promise<void> {
    const target = summaryEditTarget.value;
    if (!target || target.openedAt !== getEpoch() || target.sessionId !== result.sessionId ||
        getSessionID() !== result.sessionId || target.summary.id !== result.summaryId) return;
    summaryEditTarget.value = null;
    markHistoryChanged();
    const loaded = await reloadWindowKeepingScroll({ onlyIfUnchanged: true }).catch(() => false);
    if (target.openedAt !== getEpoch()) return;
    refreshContext(target.sessionId);
    toast(loaded ? "摘要已改" : "摘要已保存，但未能刷新历史", loaded ? "ok" : "error");
  }
  async function onMessageEdited(result: MessageEditResult): Promise<void> {
    const target = messageEditTarget.value;
    if (!target || target.openedAt !== getEpoch() || target.sessionId !== result.sessionId ||
        getSessionID() !== result.sessionId || target.message.id !== result.messageId) return;
    const sid = target.sessionId;
    messageEditTarget.value = null;
    // 先就地把这一行换成 PATCH 回来的正文（高延迟下别让旧字多挂一个来回），
    // 再重拉一次窗口对账（摘要的 dirty / 区间可能跟着变了）。滚动位置保住。
    markHistoryChanged(); // 编辑也是本地先改：在飞的对账作废
    const updated = result?.message;
    if (updated) {
      const row = vueMessages.value.find((r) => (r.messageId ?? r.id) === updated.id);
      if (row) {
        row.content = updated.content;
        row.reasoning = updated.reasoning ?? "";
        row.reasoningMs = updated.reasoning_ms ?? null;
      }
    }
    const loaded = await reloadWindowKeepingScroll({ onlyIfUnchanged: true }).catch(() => false);
    if (target.openedAt !== getEpoch() || getSessionID() !== sid) return;
    refreshContext(sid);
    if (!loaded) { toast("消息已保存，但未能刷新历史", "error"); return; }
    if (result.followUp === "resend") {
      if (!isUnansweredTail(result.messageId)) {
        toast("消息已保存，会话末尾已变化，未发送", "error");
        return;
      }
      if (!canContinue()) {
        toast("消息已保存，当前会话正忙，未发送", "error");
        return;
      }
      try { await resend(); }
      catch (err) {
        if (target.openedAt === getEpoch()) toast(`消息已保存，发送失败：${errText(err)}`, "error");
      }
      return;
    }
    if (result.followUp === "reroll" && target.rerollTargetId) {
      if (editRerollTarget(vueMessages.value, result.messageId) !== target.rerollTargetId) {
        toast("消息已保存，会话末尾已变化，未重新生成", "error");
        return;
      }
      if (isFlow()) await regenerateNow(target.rerollTargetId);
      else await rerollNow(target.rerollTargetId);
      return;
    }
    toast("消息已保存", "ok");
  }
  // compactNow：受理一次压缩（命令面板与右栏压缩面板共用一条路）；`blocks` 空 = 用配置默认。
  async function compactNow(blocks?: number | null): Promise<void> {
    const sid = getSessionID();
    if (!sid) { toast("先发一句话：草稿里还没有会话可压"); return; }
    if (compactStarting.value) return;
    const my = getEpoch();
    compactStarting.value = true;
    try {
      const accepted = await api.compact(sid, blocks ?? undefined);
      if (my !== getEpoch()) return;
      markHistoryChanged(); // 压缩会改摘要/段结构：在飞的后台对账别把旧结构盖回去
      refreshTasks();
      toast(`压缩已受理${blocks ? `（${blocks} 块）` : ""}`, "ok");
      pollCompact(sid, accepted?.at_ms).catch(() => {});
    } catch (err) {
      if (my === getEpoch()) toast(`压缩失败：${errText(err)}`, "error");
    } finally {
      if (my === getEpoch()) compactStarting.value = false;
    }
  }

  // undoSummary：**撤销一次压缩**（2026-11-01 加，2026-11-05 支持级联）。
  //
  // 顶层摘要都可撤；撤更早的一条会连同**同层更晚的压缩**一起删。先问后端要 preview，
  // 超过一条就摊开警告（哪些区间会一起没），绝不静默删一串。
  async function undoSummary(summaryID: string): Promise<void> {
    const sid = getSessionID();
    if (!sid || !summaryID || undoSummaryAction.value) return;
    const my = getEpoch();
    undoSummaryAction.value = { id: summaryID, loading: true };
    try {
      const preview = await api.undoPreview(sid, summaryID);
      if (my !== getEpoch()) return;
      const items = preview.items ?? [];
      if (preview.count > 1) {
        const ranges = items.map((item) => `第 ${item.from_idx}–${item.to_idx} 条`).join("、");
        undoSummaryAction.value = { id: summaryID, loading: false };
        const ok = await askConfirm(
          `撤销这次压缩会同时撤销同层更晚的 ${preview.count - 1} 次压缩：${ranges}。` +
          `这些摘要会被删除，对应内容回到原文，不可逆。继续？`,
        );
        if (!ok || my !== getEpoch()) return;
        undoSummaryAction.value = { id: summaryID, loading: true };
      }
      await api.undoSummary(sid, summaryID);
      if (my !== getEpoch()) return;
      toast(preview.count > 1 ? `已撤销 ${preview.count} 次压缩` : "已撤销这次压缩", "ok");
      // 装配会变长（那些段回到原文）⇒ 消息列、状态、环上的占用都要重算一遍。
      try { await reloadWindow(); }
      catch (err) {
        if (my === getEpoch()) toast(`已撤销，但刷新历史失败：${errText(err)}`, "error");
      }
      if (my !== getEpoch()) return;
      refreshContext(sid);
    } catch (err) {
      if (my === getEpoch()) toast(`撤销失败：${errText(err)}`, "error");
    } finally {
      if (my === getEpoch()) undoSummaryAction.value = null;
    }
  }
  // pollCompact：盯一次压缩到收尾（拿受理时的 `at_ms` 对上这一发 —— 状态位是**持久**的，
  // 不认准 at_ms 会被上一次的旧结局骗），完了刷新消息列（装配变短）与压缩树。
  async function pollCompact(sid: string, atMS: number | undefined): Promise<void> {
    const my = getEpoch();
    for (let i = 0; i < 300; i++) {
      await new Promise((r) => setTimeout(r, 700));
      if (my !== getEpoch()) return;
      const st = await api.status(sid).catch(() => null);
      if (my !== getEpoch()) return;
      const c = st?.compact;
      if (!c || c.at_ms !== atMS || c.state === "running") continue;
      if (c.state === "error") {
        toast(`压缩失败：${c.error || "未知"}`, "error");
        return;
      }
      // 按停（2026-11-01）：**不是失败**，也不是"完成" —— 库里什么都没变，重提交一次就行。
      if (c.state === "canceled") {
        toast("压缩已取消（一条都没写，重提交还是压同一段）");
        return;
      }
      const span = c.from_idx ? `第 ${c.from_idx}–${c.to_idx} 条` : "";
      toast(`压缩完成${span ? `：${span}` : ""}${c.merged ? "（合并）" : ""}`, "ok");
      await reloadWindow();
      refreshContext(sid);
      return;
    }
  }

  function resetHistoryActions(): void {
    messageEditTarget.value = null;
    summaryEditTarget.value = null;
    compactStarting.value = false;
    undoSummaryAction.value = null;
    summaryCandidateAction.value = null;
  }

  return {
    messageEditTarget, summaryEditTarget, compactStarting, undoSummaryAction, summaryCandidateAction,
    messageDeletionRequests, openMessageEditor, openSummaryEdit, onMessageEdited, onSummaryEdited, messageEditSendable,
    onBubbleEdit, onBubbleDelete, deleteMessagesFlow, compactNow, undoSummary, runSummaryCandidate, resetHistoryActions,
  };
}
