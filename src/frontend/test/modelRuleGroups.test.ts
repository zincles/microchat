import assert from "node:assert/strict";
import test from "node:test";
import type { ModelDefineRule, ModelRuleGroup } from "../src/api/types.ts";
import { editRuleGroup } from "../src/utils/modelRuleGroups.ts";
import { modelRuleIdentity } from "../src/utils/modelRuleIdentity.ts";

test("create collects anonymous rules in match order and preserves the source group", () => {
  const a: ModelDefineRule = {}, b: ModelDefineRule = {}, c: ModelDefineRule = {};
  const source: ModelRuleGroup = { kind: "group", name: "source", id: "s", rules: [a, b] };
  const { id } = modelRuleIdentity();
  const draft = editRuleGroup([source, c], "new", "new", new Set([id(c), id(a)]), id);
  const target = draft.rules[0] as ModelRuleGroup;
  assert.equal(target.rules[0], a);
  assert.equal(target.rules[1], c);
  assert.equal((draft.rules[1] as ModelRuleGroup).rules[0], b);
  assert.equal(source.rules.length, 2);
  assert.equal(draft.reordered, true);
});

test("rename preserves match order, and deselected boundary rules return to their positions", () => {
  const a: ModelDefineRule = {}, b: ModelDefineRule = {}, c: ModelDefineRule = {};
  const source: ModelRuleGroup = { kind: "group", name: "source", id: "s", rules: [a, b, c] };
  const { id } = modelRuleIdentity();
  const renamed = editRuleGroup([source], "s", "renamed", new Set([id(c), id(b), id(a)]), id);
  const group = renamed.rules[0] as ModelRuleGroup;
  assert.equal(group.name, "renamed");
  group.rules.forEach((rule, index) => assert.equal(rule, source.rules[index]));
  assert.equal(renamed.reordered, false);
  const reduced = editRuleGroup([source], "s", "source", new Set([id(b)]), id);
  assert.equal(reduced.rules[0], a);
  assert.equal((reduced.rules[1] as ModelRuleGroup).rules[0], b);
  assert.equal(reduced.rules[2], c);
  assert.equal(reduced.reordered, false);
});
