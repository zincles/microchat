import assert from "node:assert/strict";
import test from "node:test";
import { shallowRef } from "vue";
import type { DefaultsConfig } from "../src/api/types.ts";
import { createAgentsLibraryResource } from "../src/composables/agentsLibrary.ts";
import { useDefaultSettings } from "../src/composables/useDefaultSettings.ts";
import type { ModelGroup } from "../src/utils/format.ts";

const initial: DefaultsConfig = { provider: "p1", model: "common", agent: "agent-a" };
const groups: ModelGroup[] = [
  { provider: "p1", items: [
    { value: "p1/common", label: "共同模型", provider_name: "p1", upstream_id: "common" },
    { value: "p1/first", label: "渠道一模型", provider_name: "p1", upstream_id: "first" },
  ] },
  { provider: "p2", items: [
    { value: "p2/common", label: "共同模型", provider_name: "p2", upstream_id: "common" },
  ] },
  { provider: "p3", items: [
    { value: "p3/third", label: "渠道三模型", provider_name: "p3", upstream_id: "third" },
  ] },
];

async function createForm(putDefaults: (body: Partial<DefaultsConfig>) => Promise<DefaultsConfig>) {
  const serverAgent = { id: initial.agent };
  const library = createAgentsLibraryResource({
    agentsSnapshot: async () => ({ data: { default_agent: serverAgent.id, agents: [] }, etag: null }),
  });
  const writes: Partial<DefaultsConfig>[] = [];
  const form = useDefaultSettings(library, shallowRef(groups), (body) => {
    writes.push(body);
    return putDefaults(body);
  });
  await library.refresh();
  form.applyModelDefaults(initial);
  return { form, library, serverAgent, writes };
}

test("defaults follow the shared agent snapshot and a model-only save omits the agent", async () => {
  const { form, library, serverAgent, writes } = await createForm(async () => ({ ...initial, model: "first" }));
  assert.equal(form.defaults.value.agent, "agent-a");
  serverAgent.id = "agent-b";
  library.invalidate();
  await library.refresh();
  form.applyModelDefaults(initial);
  assert.equal(form.defaults.value.agent, "agent-b");

  form.pickModel("first");
  await form.save();
  assert.deepEqual(writes, [{ model: "first" }]);
  assert.equal(form.defaults.value.agent, "agent-b");
});

test("explicit agent edits refresh the catalog, including a reset to the built-in agent", async () => {
  const { form, library, serverAgent, writes } = await createForm(async (body) => {
    serverAgent.id = body.agent || "default";
    return { ...initial, agent: serverAgent.id };
  });
  form.pickAgent("agent-b");
  await form.save();
  assert.equal(library.snapshot.value?.default_agent, "agent-b");
  assert.equal(form.defaults.value.agent, "agent-b");

  form.pickAgent("");
  await form.save();
  assert.deepEqual(writes, [{ agent: "agent-b" }, { agent: "" }]);
  assert.equal(library.snapshot.value?.default_agent, "default");
  assert.equal(form.defaults.value.agent, "default");
});

test("channel changes keep shared model IDs and reset incompatible selections", async () => {
  let saved = initial;
  const { form, writes } = await createForm(async (body) => {
    saved = {
      ...saved,
      provider: (body.provider ?? saved.provider) || "dummy",
      model: (body.model ?? saved.model) || "dummy",
    };
    return saved;
  });
  form.pickProvider("p2");
  assert.equal(form.defaults.value.model, "common");
  await form.save();

  form.pickProvider("p3");
  assert.equal(form.defaults.value.model, "");
  await form.save();
  assert.equal(form.defaults.value.model, "dummy");

  form.pickProvider("");
  await form.save();
  assert.deepEqual(form.defaults.value, { provider: "dummy", model: "dummy", agent: "agent-a" });
  await form.save();
  assert.deepEqual(writes, [{ provider: "p2" }, { provider: "p3", model: "" }, { provider: "", model: "" }]);
});

test("a save response preserves newer changes to all three selections", async () => {
  const first = Promise.withResolvers<DefaultsConfig>();
  const { form, serverAgent, writes } = await createForm(async (body) => {
    if (body.agent === "") return first.promise;
    serverAgent.id = body.agent ?? serverAgent.id;
    return { provider: "p3", model: "third", agent: serverAgent.id };
  });
  form.pickProvider("");
  form.pickAgent("");
  const saving = form.save();
  assert.equal(form.saving.value, true);
  form.pickProvider("p3");
  form.pickModel("third");
  form.pickAgent(initial.agent);
  await form.save();
  assert.deepEqual(writes, [{ provider: "", model: "", agent: "" }]);

  serverAgent.id = "default";
  first.resolve({ provider: "dummy", model: "dummy", agent: "default" });
  await saving;
  assert.deepEqual(form.defaults.value, { provider: "p3", model: "third", agent: "agent-a" });
  await form.save();
  assert.deepEqual(writes[1], { provider: "p3", model: "third", agent: "agent-a" });
});

test("a later selection of the same reset survives server normalization", async () => {
  const first = Promise.withResolvers<DefaultsConfig>();
  const { form, serverAgent, writes } = await createForm(() => first.promise);
  form.pickAgent("");
  const saving = form.save();
  form.pickAgent("agent-b");
  form.pickAgent("");

  serverAgent.id = "default";
  first.resolve({ ...initial, agent: "default" });
  await saving;
  assert.equal(form.currentAgent.value, "default");
  assert.equal(form.defaults.value.agent, "");
  await form.save();
  assert.deepEqual(writes, [{ agent: "" }, { agent: "" }]);
  assert.equal(form.defaults.value.agent, "default");
});
