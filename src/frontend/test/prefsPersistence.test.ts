import assert from "node:assert/strict";
import test from "node:test";
import { setImmediate } from "node:timers/promises";
import type { Prefs } from "../src/api/types.ts";
import type * as PrefsModule from "../src/utils/prefs.ts";
import { installBrowser, installGlobals } from "./helpers/browser.ts";

// 偏好模块在加载时读取镜像并安装页面事件，每个用例单独加载。
async function loadPrefs(caseName: string): Promise<typeof PrefsModule> {
  const url = new URL("../src/utils/prefs.ts", import.meta.url);
  url.searchParams.set("test", caseName);
  return await import(url.href) as typeof PrefsModule;
}

function view(prefs: Partial<Prefs>) {
  return Response.json({ prefs, defaults: {}, markdown_types: [] });
}

function putBody(init?: RequestInit): Prefs {
  assert.ok(typeof init?.body === "string");
  return JSON.parse(init.body) as Prefs;
}

test("GET 和先发的 PUT 保留期间的新改动，页面隐藏仍按顺序用 keepalive 回写", { timeout: 5000 }, async (t) => {
  const { window } = installBrowser(t);
  window.localStorage.setItem("mc_text_scale", "1.3");
  window.localStorage.setItem("mc_send", "shift-enter");
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const firstGet = Promise.withResolvers<Response>();
  const firstPut = Promise.withResolvers<Response>();
  const putStarted = [Promise.withResolvers<void>(), Promise.withResolvers<void>()];
  const puts: Array<{ body: Prefs; keepalive?: boolean }> = [];
  let gets = 0;
  let persisted: Partial<Prefs> = { user_name: "服务器名字", markdown: { enabled: true, disabled: ["table"] } };
  t.mock.method(globalThis, "fetch", async (input: string, init?: RequestInit) => {
    assert.equal(new URL(input).pathname, "/api/v1/config/prefs");
    if (init?.method === "GET") return ++gets === 1 ? firstGet.promise : view(persisted);
    assert.equal(init?.method, "PUT");
    const body = putBody(init);
    puts.push({ body, keepalive: init?.keepalive });
    putStarted[puts.length - 1].resolve();
    if (puts.length === 1) return firstPut.promise;
    persisted = body;
    return view(persisted);
  });

  const prefs = await loadPrefs("get-and-put");
  assert.equal(prefs.textScale(), 1);
  assert.equal(prefs.sendMode(), "enter");
  const hydrating = prefs.syncPrefs();
  prefs.saveMarkdown({ enabled: false });
  assert.equal(prefs.markdownPrefs().enabled, false);
  firstGet.resolve(view(persisted));
  await hydrating;
  assert.equal(prefs.textScale(), 1);
  assert.equal(prefs.sendMode(), "enter");
  assert.deepEqual(prefs.markdownPrefs(), { enabled: false, disabled: ["table"] });
  t.mock.timers.tick(249);
  assert.equal(puts.length, 0);
  t.mock.timers.tick(1);
  await putStarted[0].promise;
  assert.deepEqual(puts[0].body.markdown, { enabled: false, disabled: ["table"] });

  prefs.savePreview(false);
  window.dispatchEvent(new window.Event("pagehide"));
  assert.equal(puts.length, 1);
  assert.equal(prefs.previewOn(), false);
  firstPut.resolve(view(puts[0].body));
  await putStarted[1].promise;
  assert.equal(prefs.previewOn(), false);
  assert.equal(puts[1].body.preview, false);
  assert.equal(puts[1].body.user_name, "服务器名字");
  assert.deepEqual(puts.map((put) => put.keepalive), [true, true]);
  assert.ok(puts.every((put) => !Object.hasOwn(put.body, "background")));
  await prefs.refreshPrefs();
  assert.equal(prefs.previewOn(), false);
});

test("品牌保存失败只回退品牌，先后改动的普通偏好都写入服务器", { timeout: 5000 }, async (t) => {
  installBrowser(t);
  const ordinary = Promise.withResolvers<Response>();
  const brand = Promise.withResolvers<Response>();
  const brandStarted = Promise.withResolvers<void>();
  const puts: Prefs[] = [];
  let persisted: Partial<Prefs> = { brand_name: "原品牌" };
  t.mock.method(globalThis, "fetch", async (_input: string, init?: RequestInit) => {
    if (init?.method === "GET") return view(persisted);
    assert.equal(init?.method, "PUT");
    const body = putBody(init);
    puts.push(body);
    if (puts.length === 1) return ordinary.promise;
    if (puts.length === 2) {
      brandStarted.resolve();
      return brand.promise;
    }
    persisted = body;
    return view(persisted);
  });

  const prefs = await loadPrefs("brand-failure");
  await prefs.syncPrefs();
  prefs.saveUserName("普通改动一");
  const saving = prefs.saveBrandPrefs({ brand_name: "新品牌", brand_icon: "chat", welcome_text: "新欢迎语" });
  const failed = assert.rejects(saving, /保存被拒绝/);
  assert.equal(prefs.prefsSnapshot().brand_name, "新品牌");
  await setImmediate();
  assert.equal(puts.length, 1);
  assert.equal(puts[0].user_name, "普通改动一");
  assert.equal(puts[0].brand_name, "原品牌");
  ordinary.resolve(view(puts[0]));
  await brandStarted.promise;
  assert.equal(puts[1].brand_name, "新品牌");
  assert.equal(puts[1].user_name, "普通改动一");

  prefs.saveSendMode("button");
  prefs.flushPrefs();
  assert.equal(puts.length, 2);
  brand.resolve(Response.json({ error: { message: "保存被拒绝" } }, { status: 422 }));
  await failed;
  assert.equal(prefs.prefsSnapshot().brand_name, "原品牌");
  assert.equal(prefs.userName(), "普通改动一");
  assert.equal(prefs.sendMode(), "button");
  await prefs.refreshPrefs();
  assert.equal(puts.length, 3);
  assert.equal(persisted.brand_name, "原品牌");
  assert.equal(persisted.user_name, "普通改动一");
  assert.equal(persisted.send, "button");
});

test("背景上传和删除与全量 PUT 排队，回执保留稍后设置的 URL", { timeout: 5000 }, async (t) => {
  class TestImage {
    width = 4;
    height = 2;
    onload: (() => void) | null = null;
    set src(_source: string) { this.onload?.(); }
  }
  const { window } = installBrowser(t, { globals: { Image: TestImage } });
  installGlobals(t, { FileReader: window.FileReader });
  const ordinary = Promise.withResolvers<Response>();
  const upload = Promise.withResolvers<Response>();
  const remove = Promise.withResolvers<Response>();
  const ordinaryStarted = Promise.withResolvers<void>();
  const uploadStarted = Promise.withResolvers<void>();
  const removeStarted = Promise.withResolvers<void>();
  const writes: string[] = [];
  const bodies: Prefs[] = [];
  let persisted: Partial<Prefs> = { background: { kind: "url", value: "https://example.test/old.png" } };
  t.mock.method(globalThis, "fetch", async (input: string, init?: RequestInit) => {
    const path = new URL(input).pathname;
    if (init?.method === "GET") return view(persisted);
    writes.push(`${init?.method} ${path}`);
    if (path.endsWith("/background")) {
      if (init?.method === "PUT") {
        uploadStarted.resolve();
        return upload.promise;
      }
      assert.equal(init?.method, "DELETE");
      removeStarted.resolve();
      return remove.promise;
    }
    const body = putBody(init);
    bodies.push(body);
    if (bodies.length === 1) {
      ordinaryStarted.resolve();
      return ordinary.promise;
    }
    persisted = { ...body, background: body.background ?? persisted.background };
    return view(persisted);
  });

  // 背景模块与其偏好依赖共用同一个常规模块实例。
  const prefs = await import("../src/utils/prefs.ts");
  const background = await import("../src/utils/background.ts");
  await prefs.syncPrefs();
  prefs.savePreview(false);
  prefs.flushPrefs();
  await ordinaryStarted.promise;
  const uploading = background.uploadBackground(new window.File(["image"], "background.png", { type: "image/png" }));
  const removing = background.clearBackground();
  const url = { kind: "url", value: "https://example.test/new.png" } as const;
  prefs.saveBackground(url);
  prefs.flushPrefs();
  assert.deepEqual(background.currentBackground(), url);
  assert.equal(writes.length, 1);
  assert.ok(!Object.hasOwn(bodies[0], "background"));

  persisted = { ...bodies[0], background: persisted.background };
  ordinary.resolve(view(persisted));
  await uploadStarted.promise;
  assert.equal(writes.length, 2);
  const uploaded = { kind: "file", version: "server-version" } as const;
  persisted.background = uploaded;
  upload.resolve(Response.json(uploaded));
  assert.deepEqual(await uploading, uploaded);
  assert.deepEqual(background.currentBackground(), url);
  await removeStarted.promise;
  assert.equal(writes.length, 3);
  persisted.background = {};
  remove.resolve(new Response(null, { status: 204 }));
  await removing;
  await prefs.refreshPrefs();
  assert.deepEqual(writes, [
    "PUT /api/v1/config/prefs", "PUT /api/v1/config/prefs/background",
    "DELETE /api/v1/config/prefs/background", "PUT /api/v1/config/prefs",
  ]);
  assert.deepEqual(bodies[1].background, url);
  assert.deepEqual(background.currentBackground(), url);
  assert.equal(prefs.previewOn(), false);
});

test("首次同步迁移旧散键，迁移回执保留同期的本地编辑", { timeout: 5000 }, async (t) => {
  const { window } = installBrowser(t);
  window.localStorage.setItem("mc_text_scale", "1.15");
  window.localStorage.setItem("mc_send", "ctrl-enter");
  const migrating = Promise.withResolvers<void>();
  const receipt = Promise.withResolvers<Response>();
  const puts: Prefs[] = [];
  let persisted: Partial<Prefs> = {};
  t.mock.method(globalThis, "fetch", async (_input: string, init?: RequestInit) => {
    if (init?.method === "GET") return view(persisted);
    const body = putBody(init);
    puts.push(body);
    if (puts.length === 1) {
      migrating.resolve();
      return receipt.promise;
    }
    return view(persisted = body);
  });

  const prefs = await loadPrefs("legacy-migration");
  const sync = prefs.syncPrefs();
  // 用户在首个 GET 回来前编辑，镜像已更新，旧键仍应迁移。
  prefs.saveUserName("同步期间编辑");
  prefs.flushPrefs();
  await migrating.promise;
  assert.equal(puts.length, 1);
  assert.equal(puts[0].text_scale, "1.15");
  assert.equal(puts[0].send, "ctrl-enter");
  receipt.resolve(view(puts[0]));
  await sync;
  assert.equal(prefs.userName(), "同步期间编辑");
  await prefs.refreshPrefs();
  assert.equal(persisted.user_name, "同步期间编辑");
  assert.equal(persisted.text_scale, "1.15");
  assert.equal(persisted.send, "ctrl-enter");
});

test("自动变基偏好默认关闭并持久化", async (t) => {
  installBrowser(t);
  const saved = Promise.withResolvers<void>();
  let written: Prefs | undefined;
  t.mock.method(globalThis, "fetch", async (_input: string, init?: RequestInit) => {
    if (init?.method === "GET") return view({});
    written = putBody(init);
    saved.resolve();
    return view(written);
  });

  const prefs = await loadPrefs("auto-rebase-default");
  assert.equal(prefs.updateAutoRebaseOn(), false);
  await prefs.syncPrefs();
  prefs.saveUpdateAutoRebase(true);
  assert.equal(prefs.updateAutoRebaseOn(), true);
  prefs.flushPrefs();
  await saved.promise;
  assert.equal(written?.update_auto_rebase, true);
});

test("功能开关按固定顺序写入 features.disabled", { timeout: 5000 }, async (t) => {
  installBrowser(t);
  const saved = Promise.withResolvers<void>();
  const puts: Prefs[] = [];
  let persisted: Partial<Prefs> = {};
  t.mock.method(globalThis, "fetch", async (input: string, init?: RequestInit) => {
    assert.equal(new URL(input).pathname, "/api/v1/config/prefs");
    if (init?.method === "GET") return view(persisted);
    const body = putBody(init);
    puts.push(body);
    persisted = body;
    saved.resolve();
    return view(persisted);
  });

  const prefs = await loadPrefs("features-disabled");
  await prefs.syncPrefs();
  assert.equal(prefs.featureOn("chat"), true);
  prefs.saveDisabledFeatures(["project", "chat"]);
  assert.equal(prefs.featureOn("chat"), false);
  assert.equal(prefs.featureOn("image"), true);
  prefs.flushPrefs();
  await saved.promise;
  assert.deepEqual(puts[0].features, { disabled: ["chat", "project"] });
});
