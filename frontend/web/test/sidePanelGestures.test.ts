import assert from "node:assert/strict";
import test from "node:test";
import { useSidePanels } from "../src/composables/useSidePanels.ts";

function touch(type: string, x: number, y: number, target?: EventTarget): Event {
  const event = new Event(type, { bubbles: true, cancelable: true });
  Object.defineProperty(event, "touches", { value: [{ clientX: x, clientY: y }] });
  if (target) Object.defineProperty(event, "target", { value: target });
  return event;
}

test("流式正文换掉原触点后仍可跟手推开聊天列，纵向滚动继续交给页面", (t) => {
  const style = () => ({ transition: "", transform: "", opacity: "", left: "" });
  const classes = new Set<string>();
  const drawer = {
    style: style(),
    classList: {
      contains: (name: string) => classes.has(name),
      toggle(name: string, on: boolean) { if (on) classes.add(name); else classes.delete(name); },
    },
    getBoundingClientRect: () => ({ width: 200 }),
  };
  const scrim = { style: style() };
  const content = { style: style() };
  const capture = new EventTarget();
  const globals = {
    window: { matchMedia: () => ({ matches: true }) },
    document: {
      querySelector: () => null,
      getElementById: (id: string) => id === "sessions-bar" ? drawer : id === "content" ? content : scrim,
      addEventListener(type: string, listener: EventListener, options?: AddEventListenerOptions) {
        // 工作区吃掉冒泡阶段的 touchstart，只有捕获监听能接到它。
        if (options?.capture) capture.addEventListener(type, listener);
      },
      removeEventListener(type: string, listener: EventListener) { capture.removeEventListener(type, listener); },
    },
    MutationObserver: class { observe() {} disconnect() {} },
  };
  let uninstall: (() => void) | undefined;
  t.after(() => uninstall?.());
  for (const [name, value] of Object.entries(globals)) {
    const original = Object.getOwnPropertyDescriptor(globalThis, name);
    Object.defineProperty(globalThis, name, { configurable: true, value });
    t.after(() => {
      if (original) Object.defineProperty(globalThis, name, original);
      else Reflect.deleteProperty(globalThis, name);
    });
  }

  const panels = useSidePanels({ isOverlayOpen: () => false, onWorkspaceContext: assert.fail });
  panels.install();
  uninstall = panels.uninstall;
  assert.equal(panels.leftDrawerMode.value, true);
  const originalParagraph = new EventTarget();
  capture.dispatchEvent(touch("touchstart", 20, 100, originalParagraph));
  // 下一帧已将这段正文从页面移除，触摸事件只有原节点可收。
  assert.equal(originalParagraph.dispatchEvent(touch("touchmove", 170, 104)), false);
  assert.equal(scrim.style.opacity, "0.75");
  assert.equal(drawer.style.transform, "translateX(-25.5%)");
  assert.equal(content.style.transform, "translateX(150px)");
  assert.equal(scrim.style.left, "150px");
  const release = touch("touchend", 170, 104);
  originalParagraph.dispatchEvent(release);
  assert.equal(release.cancelBubble, true);
  assert.equal(drawer.style.transform, "");
  assert.equal(content.style.transform, "");
  assert.equal(scrim.style.left, "");
  assert.equal(scrim.style.opacity, "");

  const nextParagraph = new EventTarget();
  capture.dispatchEvent(touch("touchstart", 170, 104, nextParagraph));
  assert.equal(nextParagraph.dispatchEvent(touch("touchmove", 168, 175)), true);
  nextParagraph.dispatchEvent(touch("touchmove", 20, 175));
  assert.equal(drawer.style.transform, "");
  assert.equal(panels.leftHidden.value, false);

  capture.dispatchEvent(touch("touchstart", 170, 104, nextParagraph));
  assert.equal(nextParagraph.dispatchEvent(touch("touchmove", 20, 104)), false);
  nextParagraph.dispatchEvent(touch("touchcancel", 20, 104));
  assert.equal(panels.leftHidden.value, true);
  assert.equal(drawer.style.transform, "");
  assert.equal(scrim.style.opacity, "");
  assert.equal(content.style.transform, "");
  assert.equal(scrim.style.left, "");
});
