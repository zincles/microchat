export const STREAM_FADE_MS = 180;

const name = "mc-stream-fade";
const active = new WeakMap<HTMLElement, { animation: Animation; highlight: Highlight; range: Range }>();

export function canFadeStream(): boolean {
  return typeof CSS !== "undefined" && !!CSS.highlights && typeof Highlight === "function" &&
    typeof HTMLElement !== "undefined" && typeof HTMLElement.prototype.animate === "function" &&
    window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches !== true;
}

export function clearStreamFade(host: HTMLElement): void {
  const entry = active.get(host);
  if (!entry) return;
  active.delete(host);
  entry.highlight.delete(entry.range);
  entry.animation.cancel();
}

// 高亮范围只改变绘制颜色，节点、选区和原有行盒都保留。
export function fadeAppendedText(host: HTMLElement, previous: string): void {
  const prefix = previous.trimEnd();
  const text = host.textContent ?? "";
  if (text.trimEnd() === prefix) return;
  clearStreamFade(host);
  if (!text.startsWith(prefix) || !text.slice(prefix.length).trim()) return;

  const doc = host.ownerDocument;
  const walker = doc.createTreeWalker(host, NodeFilter.SHOW_TEXT);
  let offset = prefix.length;
  let node = walker.nextNode() as Text | null;
  while (node && offset >= node.length) {
    offset -= node.length;
    node = walker.nextNode() as Text | null;
  }
  if (!node) return;

  const range = doc.createRange();
  range.setStart(node, offset);
  range.setEnd(host, host.childNodes.length);
  let highlight = CSS.highlights.get(name);
  if (!highlight) {
    highlight = new Highlight();
    CSS.highlights.set(name, highlight);
  }
  highlight.add(range);
  const animation = host.animate([{ "--stream-ink": "25%" }, { "--stream-ink": "100%" }], {
    duration: STREAM_FADE_MS,
    easing: "ease-out",
  });
  active.set(host, { animation, highlight, range });
  animation.onfinish = () => {
    if (active.get(host)?.animation === animation) clearStreamFade(host);
  };
}
