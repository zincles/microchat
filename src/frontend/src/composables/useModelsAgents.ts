import { computed, shallowRef } from "vue";
import type { ModelListItem } from "../api/types.ts";
import { groupModelsByProvider, modelOption } from "../utils/format.ts";
import type { AgentsLibraryResource } from "./agentsLibrary.ts";

interface UseModelsAgentsOptions {
  api: { models(): Promise<ModelListItem[]> };
  agentsLibrary: AgentsLibraryResource;
  toast: (text: string, kind?: string) => void;
}

export function useModelsAgents({ api, agentsLibrary, toast }: UseModelsAgentsOptions) {
  const vueAgents = computed(() => agentsLibrary.snapshot.value?.agents ?? []);
  const vueModels = shallowRef<ModelListItem[]>([]);
  const modelGroups = computed(() => groupModelsByProvider(vueModels.value).map((group) => ({
    provider: group.provider,
    items: group.items.map(modelOption),
  })));
  let modelsLoaded = false;
  let modelsInflight: Promise<ModelListItem[]> | null = null;

  function fillModelSelect(force = false): void {
    if (modelsInflight && !force) return;
    const request = api.models();
    modelsInflight = request;
    void request.then((models) => {
      if (modelsInflight !== request) return;
      vueModels.value = models;
      modelsLoaded = true;
    }).catch((err: unknown) => {
      if (modelsInflight === request && (!modelsLoaded || force)) {
        toast(`模型列表失败：${err instanceof Error ? err.message : String(err)}`, "error");
      }
    }).finally(() => { if (modelsInflight === request) modelsInflight = null; });
  }

  function fillAgentSelect(): void {
    void agentsLibrary.refresh().catch((err: unknown) => {
      toast(`智能体列表失败：${err instanceof Error ? err.message : String(err)}`, "error");
    });
  }

  function agentLabelOf(id?: string | null): string {
    return vueAgents.value.find((agent) => agent.id === id)?.name || id || "";
  }

  return { vueAgents, vueModels, modelGroups, fillModelSelect, fillAgentSelect, agentLabelOf, refreshAgents: agentsLibrary.refresh };
}
