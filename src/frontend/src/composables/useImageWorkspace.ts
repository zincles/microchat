import { computed, shallowRef, watch, type Ref } from "vue";
import type { CreateImageRequest } from "../api/types.ts";
import { errText } from "../types/app.ts";
import { useImageJobs } from "./useImageJobs.ts";

// 对象身份标记发起提交时的工作区。相同组重新打开时也不会误用旧回执。
interface WorkSelection { group: string | null }

export function useImageWorkspace(active: Readonly<Ref<boolean>>) {
  const jobs = useImageJobs(active);
  const tab = shallowRef<"work" | "gallery">("work");
  const draftRevision = shallowRef(0);
  const work = shallowRef<WorkSelection>();
  const submission = shallowRef<WorkSelection>();
  const failure = shallowRef<{ work: WorkSelection; message: string }>();
  const entries = computed(() => jobs.current.value ? [jobs.current.value, ...jobs.history.value] : jobs.history.value);
  const groupId = computed(() => work.value?.group);
  const workJob = computed(() => entries.value.find(job => job.group_id === groupId.value));
  const workSubmitting = computed(() => !!submission.value && submission.value === work.value);
  const submissionError = computed(() => failure.value?.work === work.value ? failure.value?.message : undefined);

  // 尚未选择时使用首屏最新任务。显式的独立草稿保留 null 组。
  watch(entries, ([latest]) => {
    if (!work.value && latest) work.value = { group: latest.group_id };
  });

  function newDraft(): void {
    work.value = { group: null };
    tab.value = "work";
    draftRevision.value++;
  }

  function openJob(id: string): void {
    if (work.value?.group !== id) work.value = { group: id };
    tab.value = "work";
  }

  async function submit(request: CreateImageRequest): Promise<void> {
    const selected = work.value ?? (work.value = { group: null });
    if (jobs.busy.value || jobs.running.value) return;
    submission.value = selected;
    failure.value = undefined;
    try {
      const job = await jobs.submit(request);
      if (job && work.value === selected && job.group_id !== selected.group) work.value = { group: job.group_id };
    } catch (error) {
      if (work.value === selected) failure.value = { work: selected, message: errText(error) };
    } finally {
      if (submission.value === selected) submission.value = undefined;
    }
  }

  return { jobs, tab, draftRevision, entries, groupId, workJob, workSubmitting, submissionError, newDraft, openJob, submit };
}
