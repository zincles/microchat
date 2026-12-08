import { toRaw } from "vue";
import type { ModelDefineRule, ModelRule } from "../api/types.ts";

export interface RuleLocation {
  groupId: string | null;
  index: number;
}

// The editable id field is optional and may change. Track the draft by its local row identity.
export function modelRuleIdentity() {
  const ids = new WeakMap<ModelDefineRule, number>();
  let nextId = 0;
  function id(rule: ModelDefineRule): number {
    const raw = toRaw(rule);
    const existing = ids.get(raw);
    if (existing !== undefined) return existing;
    const assigned = ++nextId;
    ids.set(raw, assigned);
    return assigned;
  }
  function replace(previous: ModelDefineRule, next: ModelDefineRule): void {
    ids.set(toRaw(next), id(previous));
  }
  function locate(rules: ModelRule[], identity: number): RuleLocation | undefined {
    for (const [index, item] of rules.entries()) {
      if (item.kind === "group") {
        const child = item.rules.findIndex((rule) => id(rule) === identity);
        if (child >= 0) return { groupId: item.id, index: child };
      } else if (id(item) === identity) return { groupId: null, index };
    }
  }
  return { id, locate, replace };
}
