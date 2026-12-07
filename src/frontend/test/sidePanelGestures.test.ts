import assert from "node:assert/strict";
import test from "node:test";
import { useSidePanels } from "../src/composables/useSidePanels.ts";
import { installBrowser } from "./helpers/browser.ts";

function touch(type: string, x: number, y: number): Event {
  const event = new Event(type, { bubbles: true, cancelable: true });
  Object.defineProperty(event, "touches", { value: [{ clientX: x, clientY: y }] });
  return event;
}

test("流式正文换掉原触点后仍可跟手推开聊天列，纵向滚动继续交给页面", (t) => {
  let uninstall: (() => void) | undefined;
  t.after(() => uninstall?.());
  const { window } = installBrowser(t, {
    html: '<aside id="sessions-bar"></aside><main id="content"><div><p>原正文</p></div><p>新正文</p></main>',
  });
  Object.defineProperty(window, "matchMedia", { value: () => ({ matches: true }) });
  const drawer = document.getElementById("sessions-bar")!;
  const content = document.getElementById("content")!;
  const [originalParagraph, nextParagraph] = content.querySelectorAll("p");
  const detached = originalParagraph.parentElement!;
  t.mock.method(drawer, "getBoundingClientRect", () => new window.DOMRect(0, 0, 200, 400));
  // 工作区在冒泡阶段截住 touchstart，抽屉只能从捕获阶段拿到触点。
  content.addEventListener("touchstart", (event) => event.stopPropagation());

  const panels = useSidePanels({ isOverlayOpen: () => false, onWorkspaceContext: assert.fail });
  panels.install();
  uninstall = panels.uninstall;
  assert.equal(panels.leftDrawerMode.value, true);
  originalParagraph.dispatchEvent(touch("touchstart", 20, 100));
  detached.remove();
  // 渲染移除原触点后，后续触摸仍发给这个节点。
  assert.equal(originalParagraph.dispatchEvent(touch("touchmove", 170, 104)), false);
  assert.equal(drawer.style.transform, "translateX(-25.5%)");
  assert.equal(content.style.getPropertyValue("--left-drawer-progress"), "0.75");
  assert.ok(content.classList.contains("drawer-dragging"));
  let bubbled = false;
  detached.addEventListener("touchend", () => { bubbled = true; });
  originalParagraph.dispatchEvent(touch("touchend", 170, 104));
  assert.equal(bubbled, false);
  assert.equal(drawer.style.transform, "");
  assert.equal(content.style.getPropertyValue("--left-drawer-progress"), "");
  assert.equal(panels.leftHidden.value, false);

  nextParagraph.dispatchEvent(touch("touchstart", 170, 104));
  assert.equal(nextParagraph.dispatchEvent(touch("touchmove", 168, 175)), true);
  nextParagraph.dispatchEvent(touch("touchmove", 20, 175));
  assert.equal(drawer.style.transform, "");
  assert.equal(panels.leftHidden.value, false);

  nextParagraph.dispatchEvent(touch("touchstart", 170, 104));
  assert.equal(nextParagraph.dispatchEvent(touch("touchmove", 20, 104)), false);
  nextParagraph.dispatchEvent(touch("touchcancel", 20, 104));
  assert.equal(panels.leftHidden.value, true);
  assert.equal(drawer.style.transform, "");
  assert.equal(content.style.getPropertyValue("--left-drawer-progress"), "");
  assert.ok(!content.classList.contains("drawer-dragging"));
});
