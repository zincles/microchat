import { computed, onMounted, onUnmounted, shallowRef, watch, type Ref } from "vue";
import type { CreateImageRequest, ImageJob } from "../api/types.ts";
import { apiBase, sharedApi } from "../utils/prefs.ts";

export function useImageJobs(active: Readonly<Ref<boolean>>) {
  const history = shallowRef<ImageJob[]>([]);
  const current = shallowRef<ImageJob>();
  const nextBefore = shallowRef<string>();
  const reading = shallowRef(false);
  const submitting = shallowRef(false);
  const canceling = shallowRef(false);
  const cancelRequested = shallowRef<string>();
  const deleting = shallowRef(false);
  const historyError = shallowRef("");
  const actionError = shallowRef<{ group: string; message: string; action: "cancel" | "delete" }>();
  const running = computed(() => current.value?.status === "running" ? current.value : undefined);
  const busy = computed(() => submitting.value || canceling.value || deleting.value);
  let mounted = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let refreshQueued = false;
  let revision = 0;
  let source: string | undefined;

  function visible() {
    return mounted && active.value && document.visibilityState === "visible";
  }

  function clearPoll() {
    clearTimeout(timer);
    timer = undefined;
  }

  function settle() {
    clearPoll();
    if (!visible() || reading.value || busy.value) return;
    if (refreshQueued) {
      void read();
    } else if (running.value) {
      timer = setTimeout(refresh, 1500);
    }
  }

  function refresh() {
    refreshQueued = true;
    settle();
  }

  function selectSource(address: string) {
    if (source === address) return;
    source = address;
    history.value = [];
    current.value = undefined;
    nextBefore.value = undefined;
    cancelRequested.value = undefined;
    historyError.value = "";
    actionError.value = undefined;
  }

  async function read(before?: string) {
    if (!visible() || reading.value || busy.value) return;
    clearPoll();
    const address = apiBase();
    if (before && source !== address) before = undefined;
    selectSource(address);
    if (!before) refreshQueued = false;
    const atRevision = revision;
    const isCurrent = () => mounted && atRevision === revision && address === apiBase();
    reading.value = true;
    historyError.value = "";
    try {
      const page = await sharedApi().images(before);
      if (!isCurrent()) return;
      const finished = page.entries.filter((job) => job.status === "done");
      if (before) {
        const existing = new Set(history.value.map((job) => job.id));
        history.value = [...history.value, ...finished.filter((job) => !existing.has(job.id))];
        nextBefore.value = page.next_before;
      } else {
        current.value = page.entries.find((job) => job.status !== "done");
        if (cancelRequested.value !== running.value?.task_id) cancelRequested.value = undefined;
        const boundary = finished.at(-1)?.id;
        const hasOverlap = finished.some((job) => history.value.some((old) => old.id === job.id));
        const older = page.next_before && boundary && hasOverlap
          ? history.value.filter((job) => job.id < boundary)
          : [];
        if (!older.length) nextBefore.value = page.next_before;
        history.value = [...finished, ...older];
      }
    } catch (error) {
      if (isCurrent()) historyError.value = String(error instanceof Error ? error.message : error);
    } finally {
      reading.value = false;
      settle();
    }
  }

  function loadMore() {
    if (nextBefore.value) return read(nextBefore.value);
  }

  async function submit(request: CreateImageRequest) {
    if (!visible() || busy.value) return;
    const address = apiBase();
    selectSource(address);
    if (running.value) return;
    revision++;
    submitting.value = true;
    actionError.value = undefined;
    try {
      const job = await sharedApi().createImage(request);
      if (!mounted || address !== apiBase()) return;
      current.value = job;
      return job;
    } catch (error) {
      if (mounted && address === apiBase()) throw error;
    } finally {
      submitting.value = false;
      refresh();
    }
  }

  async function cancel() {
    const job = running.value;
    const taskId = job?.task_id;
    if (!visible() || busy.value || !job || !taskId || cancelRequested.value === taskId) return;
    const address = apiBase();
    if (source !== address) return refresh();
    revision++;
    canceling.value = true;
    actionError.value = undefined;
    try {
      const result = await sharedApi().cancelTask(taskId);
      if (mounted && address === apiBase() && result.canceled) cancelRequested.value = taskId;
    } catch (error) {
      if (mounted && address === apiBase()) {
        actionError.value = { group: job.group_id, message: error instanceof Error ? error.message : String(error), action: "cancel" };
      }
    } finally {
      canceling.value = false;
      refresh();
    }
  }

  async function remove(job: ImageJob, confirm: () => Promise<boolean>) {
    if (!visible() || busy.value) return;
    const address = apiBase();
    if (source !== address) return refresh();
    if (!(await confirm()) || !visible() || address !== apiBase() || busy.value) return;
    revision++;
    deleting.value = true;
    actionError.value = undefined;
    try {
      await sharedApi().deleteImage(job.id);
      if (mounted && address === apiBase()) history.value = history.value.filter((entry) => entry.id !== job.id);
      return mounted && address === apiBase();
    } catch (error) {
      if (mounted && address === apiBase()) {
        actionError.value = { group: job.group_id, message: error instanceof Error ? error.message : String(error), action: "delete" };
      }
    } finally {
      deleting.value = false;
      refresh();
    }
  }

  function visibilityChanged() {
    if (visible()) refresh();
    else clearPoll();
  }

  watch(active, visibilityChanged, { flush: "sync" });
  onMounted(() => {
    mounted = true;
    document.addEventListener("visibilitychange", visibilityChanged);
    window.addEventListener("focus", visibilityChanged);
    visibilityChanged();
  });
  onUnmounted(() => {
    mounted = false;
    clearPoll();
    document.removeEventListener("visibilitychange", visibilityChanged);
    window.removeEventListener("focus", visibilityChanged);
  });

  return {
    history, current, running, nextBefore, reading, busy, submitting, canceling, cancelRequested,
    historyError, actionError, refresh, loadMore, submit, cancel, remove,
  };
}
