import { computed } from "vue";
import type { ModelsLibrary } from "./modelsLibrary.ts";
import { groupModelsByProvider, modelOption } from "../utils/format.ts";
import type { AgentsLibraryResource } from "./agentsLibrary.ts";

interface UseModelsAgentsOptions {
  models: ModelsLibrary;
  agentsLibrary: AgentsLibraryResource;
  toast: (text: string, kind?: string) => void;
}

export function useModelsAgents({ models, agentsLibrary, toast }: UseModelsAgentsOptions) {
  const vueAgents = computed(() => agentsLibrary.snapshot.value?.agents ?? []);
  const modelsReady = computed(() => models.snapshot.value !== null);
  const vueModels = computed(() => models.snapshot.value ?? []);
  const modelGroups = computed(() => groupModelsByProvider(vueModels.value.filter((model) => !model.image_family)).map((group) => ({
    provider: group.provider,
    items: group.items.map(modelOption),
  })));
  let observing: Promise<void> | null = null;

  function fillModelSelect(force = false): void {
    if (observing && !force) return;
    const request = models.refresh(force).then(() => {}).catch((err: unknown) => {
      if (observing === request && (models.snapshot.value === null || force)) {
        toast(`模型列表失败：${err instanceof Error ? err.message : String(err)}`, "error");
      }
    }).finally(() => { if (observing === request) observing = null; });
    observing = request;
  }

  function fillAgentSelect(): void {
    void agentsLibrary.refresh().catch((err: unknown) => {
      toast(`智能体列表失败：${err instanceof Error ? err.message : String(err)}`, "error");
    });
  }

  function agentLabelOf(id?: string | null): string {
    return vueAgents.value.find((agent) => agent.id === id)?.name || id || "";
  }

  return { vueAgents, vueModels, modelsReady, modelGroups, fillModelSelect, fillAgentSelect, agentLabelOf, refreshAgents: agentsLibrary.refresh };
}
