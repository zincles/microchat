import assert from "node:assert/strict";
import test from "node:test";
import { JSDOM } from "jsdom";
import { renderMarkdown } from "../src/utils/markdown.ts";
import { vPatchRenderedHtml } from "../src/utils/patchRenderedHtml.ts";

test("流式 Markdown 增长时保留复制按钮焦点、正文节点和反向选区", async (t) => {
  const { window } = new JSDOM('<!doctype html><div id="app"></div>');
  const highlights = new Map<string, Set<Range>>();
  let now = 0;
  let frameId = 0;
  const frames = new Map<number, FrameRequestCallback>();
  let reduceMotion = false;
  window.matchMedia = () => ({ matches: reduceMotion });
  Object.defineProperty(window.performance, "now", { value: () => now });
  window.requestAnimationFrame = (callback) => {
    frames.set(++frameId, callback);
    return frameId;
  };
  window.cancelAnimationFrame = (id) => { frames.delete(id); };
  function paintAt(at: number): void {
    now = at;
    const pending = [...frames.values()];
    frames.clear();
    for (const paint of pending) paint(at);
  }
  const fadingText = () => [...highlights.values()].flatMap((ranges) => [...ranges].map((range) => range.toString()));
  const globals = {
    window, document: window.document, Element: window.Element, HTMLElement: window.HTMLElement,
    SVGElement: window.SVGElement, NodeFilter: window.NodeFilter, CSS: { highlights }, Highlight: Set,
  };
  for (const [name, value] of Object.entries(globals)) {
    const previous = Object.getOwnPropertyDescriptor(globalThis, name);
    Object.defineProperty(globalThis, name, { configurable: true, value });
    t.after(() => {
      if (previous) Object.defineProperty(globalThis, name, previous);
      else Reflect.deleteProperty(globalThis, name);
    });
  }
  // Vue 的 DOM 运行时在加载时读取 document，必须等测试 DOM 就绪。
  const { createApp, h, withDirectives, nextTick, ref } = await import("vue");
  const code = "```js\nconst sample = 1;\n```\n\n";
  const source = ref(code + "正在生成");
  const streaming = ref(true);
  const fade = ref(false);
  const app = createApp({
    render: () => withDirectives(h("div"), [[vPatchRenderedHtml, {
      html: renderMarkdown(source.value, { highlightCode: !streaming.value }), fade: fade.value,
    }]]),
  });
  app.mount(window.document.getElementById("app")!);
  t.after(() => { app.unmount(); window.close(); });

  const copy = window.document.querySelector("button")!;
  const paragraph = window.document.querySelector("p")!;
  const text = paragraph.firstChild!;
  copy.focus();
  const selection = window.getSelection()!;
  selection.setBaseAndExtent(text, 2, text, 0);
  source.value += "下一段";
  await nextTick();

  assert.equal(window.document.activeElement, copy);
  assert.equal(window.document.querySelector("p")?.firstChild, text);
  assert.equal(paragraph.textContent, "正在生成下一段");
  assert.equal(selection.toString(), "正在");
  assert.equal(selection.anchorOffset, 2);
  assert.equal(selection.focusOffset, 0);

  fade.value = true;
  source.value += "淡入文字";
  await nextTick();
  assert.deepEqual(fadingText(), ["淡入文字"]);
  paintAt(180);
  source.value += "接着渐亮";
  await nextTick();
  assert.deepEqual(fadingText().sort(), ["接着渐亮", "淡入文字"].sort());
  assert.equal([...highlights.values()].filter((ranges) => ranges.size).length, 2);
  assert.equal(window.document.activeElement, copy);
  assert.equal(selection.toString(), "正在");
  paintAt(660);
  assert.deepEqual(fadingText(), ["接着渐亮"]);
  source.value += "下一批";
  await nextTick();
  paintAt(840);
  assert.deepEqual(fadingText(), ["下一批"]);

  reduceMotion = true;
  source.value += "立即显示";
  await nextTick();
  assert.match(paragraph.textContent!, /接着渐亮下一批立即显示$/);
  assert.deepEqual(fadingText(), []);
  assert.equal(frames.size, 0);
  fade.value = false;

  streaming.value = false;
  await nextTick();
  assert.equal(window.document.activeElement, copy);
  assert.equal(window.document.querySelector("code .token.keyword")?.textContent, "const");

  source.value = code + "表格\n\n|列|\n|---|\n|值|";
  await nextTick();
  assert.equal(window.document.querySelector("td")?.textContent, "值");
  assert.equal(window.document.activeElement, copy);

  const diagram = (target: string) => `\`\`\`mermaid\ngraph TD\nA-->${target}\n\`\`\`\n\n`;
  source.value = diagram("B") + "正文";
  await nextTick();
  const figure = window.document.querySelector("[data-mermaid]")!;
  figure.classList.add("mermaid-rendered");
  const graph = window.document.createElementNS("http://www.w3.org/2000/svg", "svg");
  figure.querySelector(".mermaid-diagram")!.append(graph);
  source.value += "继续";
  await nextTick();
  assert.equal(window.document.querySelector(".mermaid-diagram svg"), graph);
  source.value = diagram("C") + "正文";
  await nextTick();
  assert.equal(window.document.querySelector(".mermaid-diagram svg"), null);
  assert.match(window.document.querySelector(".mermaid-source")!.textContent!, /A-->C/);
});
