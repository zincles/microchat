import type { ModelView, ProviderGroup, ProviderView } from "../api/types.ts";
import { modelLabel } from "./format.ts";

export const providerScopes = ["全部渠道", "已启用", "已停用", "模型选择器中隐藏"] as const;
export type ProviderScope = typeof providerScopes[number];

export interface ProviderModelMatch {
  count: number;
  label: string;
  query: string;
}

// 目录展示实际命中的名称或标识，模型页也用同一判据筛选。query 已转为小写。
export function matchingModelLabel(model: ModelView, query: string): string {
  const name = modelLabel(model);
  if (name.toLowerCase().includes(query)) return name;
  if (model.upstream_id.toLowerCase().includes(query)) return model.upstream_id;
  if (model.brand?.toLowerCase().includes(query) || model.owned_by?.toLowerCase().includes(query)) return name;
  return "";
}

export function filterProviderDirectory(providers: ProviderView[], groups: ProviderGroup[], search: string, scope: ProviderScope) {
  const query = search.trim();
  const q = query.toLowerCase();
  const filtered = !!q || scope !== "全部渠道";
  const folders = groups.map(group => ({ group, total: 0, members: [] as ProviderView[] }));
  const byId = new Map(folders.map(folder => [folder.group.id, folder]));
  const root: ProviderView[] = [];
  const matches = new Map<string, ProviderModelMatch>();
  let count = 0;

  for (const provider of providers) {
    const folder = provider.group && byId.get(provider.group.id);
    if (folder) folder.total++;
    if ((scope === "已启用" && provider.disabled) || (scope === "已停用" && !provider.disabled)
      || (scope === "模型选择器中隐藏" && !provider.hidden_in_picker)) continue;

    if (q) {
      let match: ProviderModelMatch | undefined;
      for (const model of provider.models ?? []) {
        const label = matchingModelLabel(model, q);
        if (!label) continue;
        if (match) match.count++;
        else match = { count: 1, label, query };
      }
      if (match) matches.set(provider.id, match);
      else if (![provider.id, provider.alias, provider.name, provider.vendor, provider.vendor_name, folder?.group.name ?? provider.group?.name]
        .some(value => value?.toLowerCase().includes(q))) continue;
    }
    (folder?.members ?? root).push(provider);
    count++;
  }

  return {
    root, matches, count, filtered,
    folders: filtered ? folders.filter(({ group, members }) => members.length
      || (scope === "全部渠道" && group.name.toLowerCase().includes(q))) : folders,
  };
}
