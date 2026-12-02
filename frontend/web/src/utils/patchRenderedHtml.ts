import morphdom from "morphdom";
import type { ObjectDirective } from "vue";
import { canFadeStream, clearStreamFade, fadeAppendedText } from "./streamFade.ts";

// 只接收 Markdown 或宏渲染器已经转义好的 HTML。外层元素和委托事件仍由 Vue 管理。
export const vPatchRenderedHtml: ObjectDirective<HTMLElement, { html: string; fade: boolean }> = {
  beforeMount(host, { value }) {
    host.innerHTML = value.html;
  },
  mounted(host, { value }) {
    if (value.fade && canFadeStream()) fadeAppendedText(host, "");
  },
  updated(host, { value, oldValue }) {
    const animate = value.fade && canFadeStream();
    if (!animate) clearStreamFade(host);
    if (value.html === oldValue?.html) return;
    const previous = animate ? host.textContent ?? "" : "";
    const template = host.ownerDocument.createElement("template");
    // 在惰性文档解析，避免比较用的图片提前发起加载。
    const next = template.content.ownerDocument.createElement("div");
    next.innerHTML = value.html;

    const selection = host.ownerDocument.getSelection();
    const anchor = selection?.anchorNode;
    const focus = selection?.focusNode;
    const offsets = selection && !selection.isCollapsed && anchor && focus && host.contains(anchor) && host.contains(focus)
      ? [selection.anchorOffset, selection.focusOffset] as const
      : null;

    morphdom(host, next, {
      childrenOnly: true,
      // Mermaid 的 SVG 内部包含 ID，不能用它们与其他图或 Markdown 匹配。
      getNodeKey: () => undefined,
      onBeforeElUpdated(from, to) {
        // 保留后处理加上的状态，使未变化的图、图片与公式不必重新初始化。
        if (from.hasAttribute("data-mermaid") && to.hasAttribute("data-mermaid") &&
          from.querySelector(".mermaid-source")?.textContent === to.querySelector(".mermaid-source")?.textContent) return false;
        if (from.tagName === "IMG" && from.getAttribute("src") === to.getAttribute("src") && from.hasAttribute("aria-busy")) {
          to.setAttribute("aria-busy", "true");
        }
        if (to.classList.contains("katex-display") && from.classList.contains("scroll-x")) to.classList.add("scroll-x");
        return !from.isEqualNode(to);
      },
    });

    // 改写 Text.data 可能重置选区。端点都还在时恢复其位置与方向。
    if (selection && offsets && anchor && focus && host.contains(anchor) && host.contains(focus)) {
      const [start, end] = offsets;
      const anchorOffset = Math.min(start, anchor.nodeValue?.length ?? anchor.childNodes.length);
      const focusOffset = Math.min(end, focus.nodeValue?.length ?? focus.childNodes.length);
      if (selection.anchorNode !== anchor || selection.focusNode !== focus ||
        selection.anchorOffset !== anchorOffset || selection.focusOffset !== focusOffset) {
        selection.setBaseAndExtent(anchor, anchorOffset, focus, focusOffset);
      }
    }
    if (animate) fadeAppendedText(host, previous);
  },
  beforeUnmount: clearStreamFade,
  getSSRProps({ value }) {
    return { innerHTML: value.html };
  },
};
