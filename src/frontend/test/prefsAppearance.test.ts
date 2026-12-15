import assert from "node:assert/strict";
import test, { type TestContext } from "node:test";
import { setImmediate } from "node:timers/promises";
import { installBrowser } from "./helpers/browser.ts";

let instance = 0;

async function loadPrefs(t: TestContext, mirror?: Record<string, unknown>) {
  const { window } = installBrowser(t);
  if (mirror) window.localStorage.setItem("mc_prefs", JSON.stringify(mirror));
  const writes: Array<{ prefs: Record<string, unknown>; keepalive: boolean | undefined }> = [];
  const sent = Promise.withResolvers<void>();
  t.mock.method(globalThis, "fetch", async (_url: RequestInfo | URL, init?: RequestInit) => {
    assert.equal(init?.method, "PUT");
    const prefs: Record<string, unknown> = JSON.parse(String(init.body));
    writes.push({ prefs, keepalive: init.keepalive });
    sent.resolve();
    return Response.json({ prefs, defaults: {}, markdown_types: [] });
  });
  // 重新加载模块以分别验证首帧读取及页面隐藏监听，不共用偏好缓存。
  const url = new URL(`../src/utils/prefs.ts?appearance-test=${++instance}`, import.meta.url);
  const prefs: typeof import("../src/utils/prefs.ts") = await import(url.href);
  return { window, prefs, writes, sent: sent.promise };
}

test("界面缩放立即生效，页面隐藏时携带 keepalive 写回", async (t) => {
  const { window, prefs, writes, sent } = await loadPrefs(t);
  window.localStorage.setItem("mc_text_scale", "3");
  assert.equal(prefs.textScale(), 1);
  prefs.saveTextScale(1.15);
  const style = window.document.documentElement.style;
  assert.equal(style.getPropertyValue("--app-text-scale"), "1.15");
  assert.equal(prefs.textScale(), 1.15);
  prefs.applyTextScale(0.9);
  assert.equal(style.getPropertyValue("--app-text-scale"), "0.9");
  assert.equal(writes.length, 0);
  window.dispatchEvent(new window.Event("pagehide"));
  await sent;
  await setImmediate();
  assert.equal(writes.length, 1);
  assert.equal(writes[0].prefs.text_scale, "1.15");
  assert.equal(writes[0].keepalive, true);
});

test("自定义正文字体和等宽字体即时应用并可分别恢复", async (t) => {
  const { window, prefs, writes, sent } = await loadPrefs(t);
  const style = window.document.documentElement.style;
  assert.equal(prefs.normalizeFontFamily('  "Noto Sans SC", sans-serif '), '"Noto Sans SC", sans-serif');
  assert.equal(prefs.normalizeFontFamily("A\nB"), "A B");
  assert.equal(prefs.normalizeFontFamily("A; background: red"), "");
  prefs.saveFontBody("Fira Sans");
  prefs.saveFontMono("JetBrains Mono");
  assert.equal(style.getPropertyValue("--app-font-body"), `Fira Sans, ${prefs.DEFAULT_FONT_BODY}`);
  assert.equal(style.getPropertyValue("--app-font-mono"), `JetBrains Mono, ${prefs.DEFAULT_FONT_MONO}`);
  prefs.saveFontBody("");
  assert.equal(style.getPropertyValue("--app-font-body"), "");
  assert.equal(prefs.fontMono(), "JetBrains Mono");
  prefs.flushPrefs();
  await sent;
  await setImmediate();
  assert.equal(writes[0].prefs.font_body, "");
  assert.equal(writes[0].prefs.font_mono, "JetBrains Mono");
});

test("服务器答复前使用上一次的界面缩放", async (t) => {
  const { window, prefs } = await loadPrefs(t, { text_scale: "1.2" });
  prefs.applyTextScale();
  assert.equal(window.document.documentElement.style.getPropertyValue("--app-text-scale"), "1.2");
});

test("液态玻璃开关即时切换根节点属性并写回服务器", async (t) => {
  const { window, prefs, writes, sent } = await loadPrefs(t);
  const root = window.document.documentElement;
  assert.equal(prefs.liquidGlassOn(), false);
  assert.equal(root.getAttribute("data-liquid-glass"), null);
  prefs.saveLiquidGlass(true);
  assert.equal(prefs.liquidGlassOn(), true);
  assert.equal(root.getAttribute("data-liquid-glass"), "true");
  prefs.saveLiquidGlass(false);
  assert.equal(prefs.liquidGlassOn(), false);
  assert.equal(root.getAttribute("data-liquid-glass"), null);
  prefs.flushPrefs();
  await sent;
  await setImmediate();
  assert.equal(writes[0].prefs.liquid_glass, false);
});
