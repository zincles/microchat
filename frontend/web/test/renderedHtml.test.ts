import assert from "node:assert/strict";
import test from "node:test";
import { JSDOM } from "jsdom";
import { renderMarkdown } from "../src/utils/markdown.ts";
import { vPatchRenderedHtml } from "../src/utils/patchRenderedHtml.ts";

test("流式 Markdown 增长时保留复制按钮焦点、正文节点和反向选区", async (t) => {
  const { window } = new JSDOM('<!doctype html><div id="app"></div>');
  for (const name of ["window", "document", "Element", "HTMLElement", "SVGElement"] as const) {
    const previous = Object.getOwnPropertyDescriptor(globalThis, name);
    Object.defineProperty(globalThis, name, { configurable: true, value: window[name] });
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
  const app = createApp({
    render: () => withDirectives(h("div"), [[vPatchRenderedHtml, renderMarkdown(source.value, { highlightCode: !streaming.value })]]),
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
