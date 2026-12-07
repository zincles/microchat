import { computed, shallowRef, type Ref } from "vue";
import type { DefaultsConfig } from "../api/types.ts";
import { modelChoicesFor, type ModelGroup } from "../utils/format.ts";
import type { AgentsLibraryResource } from "./agentsLibrary.ts";

type ModelDefaults = Pick<DefaultsConfig, "provider" | "model">;
const fields = ["provider", "model", "agent"] as const;
type DefaultField = (typeof fields)[number];

export function useDefaultSettings(
  agentsLibrary: AgentsLibraryResource,
  modelGroups: Readonly<Ref<ModelGroup[]>>,
  putDefaults: (body: Partial<DefaultsConfig>) => Promise<DefaultsConfig>,
) {
  const modelDefaults = shallowRef<ModelDefaults>({ provider: "", model: "" });
  const currentAgent = computed(() => agentsLibrary.snapshot.value?.default_agent ?? "");
  const saved = computed<DefaultsConfig>(() => ({ ...modelDefaults.value, agent: currentAgent.value }));
  const edits = shallowRef<Partial<Record<DefaultField, { value: string }>>>({});
  const saving = shallowRef(false);
  const status = shallowRef("");
  const defaults = computed<DefaultsConfig>(() => ({
    provider: edits.value.provider?.value ?? saved.value.provider,
    model: edits.value.model?.value ?? saved.value.model,
    agent: edits.value.agent?.value ?? saved.value.agent,
  }));

  function applyModelDefaults(data: ModelDefaults): void {
    modelDefaults.value = { provider: data.provider ?? "", model: data.model ?? "" };
  }

  function edit(field: DefaultField, value: string): void {
    const next = { ...edits.value };
    if (!saving.value && value === saved.value[field]) delete next[field];
    else next[field] = { value };
    edits.value = next;
  }

  function pickProvider(value: string | null): void {
    const provider = value ?? "";
    if (provider === defaults.value.provider) return;
    const { model } = defaults.value;
    edit("provider", provider);
    // 渠道变了，只有仍可选的模型才保留。空串交给服务端恢复内置值。
    if (!modelChoicesFor(modelGroups.value, provider).some((choice) => choice.value === model)) {
      edit("model", "");
    }
  }

  function pickModel(value: string | null): void { edit("model", value ?? ""); }
  function pickAgent(value: string | null): void { edit("agent", value ?? ""); }

  async function save(): Promise<void> {
    if (saving.value) return;
    const submitted = edits.value;
    const body: Partial<DefaultsConfig> = {};
    for (const field of fields) {
      const value = submitted[field]?.value;
      if (value !== undefined && value !== saved.value[field]) body[field] = value;
    }
    if (!Object.keys(body).length) {
      edits.value = {};
      status.value = "已保存";
      return;
    }

    saving.value = true;
    try {
      applyModelDefaults(await putDefaults(body));
      status.value = "已保存";
      if (body.agent !== undefined) {
        agentsLibrary.invalidate();
        try { await agentsLibrary.refresh(); }
        catch (e) { status.value = `已保存，但刷新智能体失败：${e instanceof Error ? e.message : String(e)}`; }
      }
      // 比较编辑记录自身，保留保存期间的新选择，包括改走又选回同一个值。
      const remaining = { ...edits.value };
      for (const field of fields) {
        if (remaining[field] === submitted[field]) delete remaining[field];
      }
      edits.value = remaining;
    } catch (e) { status.value = `保存失败：${e instanceof Error ? e.message : String(e)}`; }
    finally { saving.value = false; }
  }

  return { defaults, currentAgent, saving, status, applyModelDefaults, pickProvider, pickModel, pickAgent, save };
}
