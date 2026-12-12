import assert from "node:assert/strict";
import test from "node:test";
import { reactive } from "vue";
import type { ModelDefineRule, ModelRule } from "../src/api/types.ts";
import { requiredSettingsReads, settingsReadKeys, useSettingsReads } from "../src/composables/useSettingsReads.ts";
import { useSettingsSessionList } from "../src/composables/useSettingsSessionList.ts";
import { modelRuleIdentity } from "../src/utils/modelRuleIdentity.ts";
import { settingsBackTarget } from "../src/utils/settingsNavigation.ts";


test("settings only read dependencies needed by the visible page", () => {
  assert.deepEqual(requiredSettingsReads("home", true, true), ["providers", "agents"]);
  assert.deepEqual(requiredSettingsReads("all", true, true), []);
  assert.deepEqual(requiredSettingsReads("update", true, true), []);
  assert.deepEqual(requiredSettingsReads("appearance", true, true), []);
  assert.deepEqual(requiredSettingsReads("agent", false, false), ["agents"]);
  assert.deepEqual(requiredSettingsReads("agent", false, true), ["agents", "tavern"]);
  assert.deepEqual(requiredSettingsReads("prompt", false, false), ["agents"]);
  assert.deepEqual(requiredSettingsReads("provider", true, false), ["providers", "providerGroups"]);
  assert.deepEqual(requiredSettingsReads("provider", false, false), []);
  assert.deepEqual(requiredSettingsReads("session", false, false), ["sessions"]);
  assert.deepEqual(requiredSettingsReads("tavern", false, false), ["agents", "tavern"]);
  assert.deepEqual(requiredSettingsReads("chat", false, false), ["chat", "defaults", "agents", "providers", "models"]);
});

test("settings keep loaded drafts across page revisits and deduplicate first reads", async () => {
  const settings = useSettingsReads(settingsReadKeys);
  const result = Promise.withResolvers<string>();
  let calls = 0;
  let draft = "";
  let request: Promise<void> | undefined;
  const load = () => {
    calls++;
    return request = settings.readSetting("chat", () => result.promise, (data) => { draft = data; }, "读取失败");
  };
  assert.equal(settings.reads.chat.pending, false);
  settings.ensureRead("chat", load);
  settings.ensureRead("chat", load);
  assert.equal(calls, 1);
  assert.equal(settings.awaitingFirstRead("chat"), true);
  result.resolve("saved");
  await request;
  assert.equal(settings.reads.chat.ready, true);
  assert.equal(settings.awaitingFirstRead("chat"), false);
  draft = "unsaved edit";
  settings.ensureRead("chat", load);
  assert.equal(calls, 1);
  assert.equal(draft, "unsaved edit");
});

test("SillyTavern imports refresh an already requested session list without loading an unvisited one", async () => {
  const first = Promise.withResolvers<[]>();
  let requests = 0;
  const list = useSettingsSessionList(() => ++requests === 1 ? first.promise : Promise.resolve([]));

  await list.refreshIfLoaded();
  assert.equal(requests, 0);

  list.ensureLoaded();
  list.ensureLoaded();
  assert.equal(requests, 1);
  assert.equal(list.status.value.waiting, true);

  const afterImport = list.refreshIfLoaded();
  first.resolve([]);
  await afterImport;
  list.ensureLoaded();
  assert.equal(requests, 2);
  assert.equal(list.status.value.ready, true);
  assert.equal(list.status.value.waiting, false);

  await list.refreshIfLoaded();
  assert.equal(requests, 3);
});

test("a failed settings read can be retried without erasing already available data", async () => {
  const settings = useSettingsReads(settingsReadKeys);
  let rows: string[] = [];
  const apply = (data: string[]) => { rows = data; };
  await settings.readSetting("providers", async () => { throw new Error("offline"); }, apply, "渠道列表失败");
  assert.equal(settings.awaitingFirstRead("providers"), false);
  assert.equal(settings.reads.providers.ready, false);
  assert.match(settings.reads.providers.error, /offline/);
  const result = Promise.withResolvers<string[]>();
  let request: Promise<void> | undefined;
  settings.ensureRead("providers", () => request = settings.readSetting("providers", () => result.promise, apply, "渠道列表失败"));
  result.resolve(["p"]);
  await request;
  assert.deepEqual(rows, ["p"]);
  assert.equal(settings.reads.providers.error, "");
  await settings.readSetting("providers", async () => { throw new Error("offline again"); }, apply, "渠道列表失败");
  assert.deepEqual(rows, ["p"]);
  assert.equal(settings.reads.providers.ready, true);
  assert.match(settings.reads.providers.error, /offline again/);
});

test("an older settings read cannot overwrite a newer successful refresh", async () => {
  const settings = useSettingsReads(settingsReadKeys);
  const old = Promise.withResolvers<string[]>();
  const fresh = Promise.withResolvers<string[]>();
  let providers: string[] = [];
  const apply = (data: string[]) => { providers = data; };
  const first = settings.readSetting("providers", () => old.promise, apply, "渠道列表失败");
  const second = settings.readSetting("providers", () => fresh.promise, apply, "渠道列表失败");
  old.resolve(["old"]);
  await first;
  assert.equal(settings.reads.providers.pending, true);
  assert.deepEqual(providers, []);
  fresh.resolve(["new"]);
  await second;
  assert.deepEqual(providers, ["new"]);
  assert.equal(settings.reads.providers.pending, false);
});

test("back navigation respects the visible page even with several hidden editor drafts", () => {
  const layers = { direct: false, inspector: true, agentEditor: true, segmentEditor: true, providerEditor: true, providerTab: "list" as const };
  assert.equal(settingsBackTarget({ ...layers, page: "home" }), "close");
  assert.equal(settingsBackTarget({ ...layers, page: "all" }), "directory");
  assert.equal(settingsBackTarget({ ...layers, page: "chat" }), "directory");
  assert.equal(settingsBackTarget({ ...layers, page: "agent" }), "agent");
  assert.equal(settingsBackTarget({ ...layers, page: "prompt" }), "segment");
  assert.equal(settingsBackTarget({ ...layers, page: "tavern" }), "inspector");
  assert.equal(settingsBackTarget({ ...layers, page: "provider" }), "provider");
  assert.equal(settingsBackTarget({ ...layers, page: "provider", providerTab: "global" }), "rules");
  assert.equal(settingsBackTarget({ ...layers, page: "update", direct: true }), "close");
});

test("rule drafts follow their own identity through sibling moves and deletion", () => {
  const first: ModelDefineRule = { match_all: true, brand: "first" };
  const edited: ModelDefineRule = { match_all: true, brand: "edited" };
  const duplicate: ModelDefineRule = { match_all: true, brand: "edited" };
  const rules = reactive<ModelRule[]>([first, edited, duplicate]);
  const identity = modelRuleIdentity();
  const id = identity.id(edited);
  assert.notEqual(id, identity.id(duplicate));
  assert.deepEqual(identity.locate(rules, id), { groupId: null, index: 1 });
  rules.reverse();
  rules.splice(0, 1);
  assert.deepEqual(identity.locate(rules, id), { groupId: null, index: 0 });
  const changed: ModelDefineRule = { ...edited, id: "renamed", brand: "new brand" };
  identity.replace(edited, changed);
  rules.splice(0, 1, changed);
  assert.equal(identity.id(changed), id);
  assert.deepEqual(rules.map((rule) => rule.kind === "group" ? rule.name : rule.brand), ["new brand", "first"]);
  rules.splice(0, 1);
  assert.equal(identity.locate(rules, id), undefined);
});

test("rule drafts survive group dissolution and subsequent regrouping", () => {
  const edited: ModelDefineRule = { id: "same", brand: "edited" };
  const other: ModelDefineRule = { id: "same", brand: "other" };
  const rules = reactive<ModelRule[]>([{ kind: "group", id: "group", name: "Group", rules: [other, edited] }]);
  const identity = modelRuleIdentity();
  const id = identity.id(edited);
  assert.deepEqual(identity.locate(rules, id), { groupId: "group", index: 1 });
  const group = rules[0];
  assert.ok(group?.kind === "group");
  group.rules.reverse();
  assert.deepEqual(identity.locate(rules, id), { groupId: "group", index: 0 });
  rules.splice(0, 1, ...group.rules);
  assert.deepEqual(identity.locate(rules, id), { groupId: null, index: 0 });
  rules.splice(0, 1, { kind: "group", id: "new-group", name: "New group", rules: [edited] });
  assert.deepEqual(identity.locate(rules, id), { groupId: "new-group", index: 0 });
});
