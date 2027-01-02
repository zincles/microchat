import type { ModelDefineRule, ModelRule, ModelRuleGroup } from "../api/types.ts";

export function editRuleGroup(
  rules: ModelRule[], groupId: string, name: string, selected: ReadonlySet<number>,
  id: (rule: ModelDefineRule) => number,
) {
  const leaves = rules.flatMap(item => item.kind === "group" ? item.rules : [item]);
  const chosen = (rule: ModelDefineRule) => selected.has(id(rule));
  const group: ModelRuleGroup = { kind: "group", id: groupId, name, rules: leaves.filter(chosen) };
  const editing = rules.some(item => item.kind === "group" && item.id === groupId);
  const result: ModelRule[] = [];
  let placed = false;
  function place() {
    result.push(group);
    placed = true;
  }
  for (const item of rules) {
    if (item.kind !== "group") {
      if (!chosen(item)) result.push(item);
      else if (!editing && !placed) place();
      continue;
    }
    if (item.id === groupId) {
      for (const child of item.rules) {
        if (!chosen(child)) result.push(child);
        else if (!placed) place();
      }
      if (!placed) place();
      continue;
    }
    const remaining = item.rules.filter(rule => !chosen(rule));
    const anchor = !editing && !placed && remaining.length !== item.rules.length;
    if (anchor && chosen(item.rules[0]!)) place();
    result.push(remaining.length === item.rules.length ? item : { ...item, rules: remaining });
    if (anchor && !placed) place();
  }
  if (!placed) place();
  const order = result.flatMap(item => item.kind === "group" ? item.rules : [item]);
  return { rules: result, reordered: order.some((rule, index) => rule !== leaves[index]) };
}
