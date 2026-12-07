import type { TestContext } from "node:test";
import { JSDOM } from "jsdom";
import type { App, Component } from "vue";

// 使用描述符恢复全局对象，兼容 Node 的只读 getter 和原本不存在的名字。
function setGlobals(globals: Record<string, unknown>): () => void {
  const previous = Object.keys(globals).map((name) => [name, Object.getOwnPropertyDescriptor(globalThis, name)] as const);
  for (const [name, value] of Object.entries(globals)) {
    Object.defineProperty(globalThis, name, { configurable: true, writable: true, value });
  }
  return () => {
    for (const [name, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, name, descriptor);
      else Reflect.deleteProperty(globalThis, name);
    }
  };
}

export function installGlobals(t: TestContext, globals: Record<string, unknown>): void {
  t.after(setGlobals(globals));
}

interface BrowserOptions {
  html?: string;
  url?: string;
  globals?: Record<string, unknown>;
}

export function installBrowser(t: TestContext, options: BrowserOptions = {}) {
  const { window } = new JSDOM(options.html ?? '<!doctype html><div id="app"></div>', {
    url: options.url ?? "http://localhost/",
  });
  const apps: App[] = [];
  const restore = setGlobals({
    window, document: window.document, localStorage: window.localStorage, location: window.location,
    Element: window.Element, HTMLElement: window.HTMLElement, SVGElement: window.SVGElement,
    Event: window.Event, CustomEvent: window.CustomEvent, NodeFilter: window.NodeFilter,
    AbortController: window.AbortController, AbortSignal: window.AbortSignal, MutationObserver: window.MutationObserver,
    ...options.globals,
  });
  t.after(() => {
    try {
      for (const app of apps.reverse()) app.unmount();
    } finally {
      window.close();
      restore();
    }
  });
  return {
    window,
    async mount(root: Component, target: Element = window.document.getElementById("app")!) {
      // Vue 首次加载时捕获 document，静态导入会早于测试 DOM 安装。
      const { createApp } = await import("vue");
      const app = createApp(root);
      app.mount(target);
      apps.push(app);
    },
  };
}
