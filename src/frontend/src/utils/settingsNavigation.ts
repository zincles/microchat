import type { SettingsLocation } from "./settingsCatalog.ts";

interface SettingsLayers {
  page: SettingsLocation["page"] | "home" | "all";
  direct: boolean;
  inspector: boolean;
  agentEditor: boolean;
  segmentEditor: boolean;
  providerEditor: boolean;
  providerTab: "list" | "global";
}

export function settingsBackTarget(layers: SettingsLayers): "inspector" | "agent" | "segment" | "provider" | "rules" | "directory" | "close" {
  if (layers.page === "tavern" && layers.inspector) return "inspector";
  if (layers.page === "agent" && layers.agentEditor) return "agent";
  if (layers.page === "prompt" && layers.segmentEditor) return "segment";
  if (layers.page === "provider") {
    if (layers.providerTab === "global") return "rules";
    if (layers.providerEditor) return "provider";
  }
  return layers.page !== "home" && !layers.direct ? "directory" : "close";
}
