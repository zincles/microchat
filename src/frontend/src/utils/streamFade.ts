export const STREAM_FADE_MS = 640;

const fadeSteps = 15;

interface FadeBatch {
  start: number;
  end: number;
  born: number;
  range: Range;
  highlight?: Highlight;
}

interface FadeState {
  batches: FadeBatch[];
  frame: number;
}

const active = new WeakMap<HTMLElement, FadeState>();

export function canFadeStream(): boolean {
  return typeof CSS !== "undefined" && !!CSS.highlights && typeof Highlight === "function" &&
    window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches !== true;
}

export function clearStreamFade(host: HTMLElement): void {
  const state = active.get(host);
  if (!state) return;
  active.delete(host);
  window.cancelAnimationFrame(state.frame);
  for (const batch of state.batches) batch.highlight?.delete(batch.range);
}

function paintFade(host: HTMLElement, state: FadeState, now: number): void {
  state.batches = state.batches.filter((batch) => {
    const step = Math.floor(Math.max(0, now - batch.born) / STREAM_FADE_MS * fadeSteps);
    if (step >= fadeSteps) {
      batch.highlight?.delete(batch.range);
      return false;
    }
    const name = `mc-stream-fade-${step}`;
    let highlight = CSS.highlights.get(name);
    if (!highlight) {
      highlight = new Highlight();
      CSS.highlights.set(name, highlight);
    }
    if (batch.highlight !== highlight) {
      batch.highlight?.delete(batch.range);
      highlight.add(batch.range);
      batch.highlight = highlight;
    }
    return true;
  });
  if (state.batches.length) {
    state.frame = window.requestAnimationFrame((at) => paintFade(host, state, at));
  } else {
    active.delete(host);
  }
}

// HTML 差量更新后，用文本偏移恢复仍在渐亮的范围，保留各批自己的起点时间。
export function fadeAppendedText(host: HTMLElement, previous: string): void {
  const prefix = previous.trimEnd();
  const text = (host.textContent ?? "").trimEnd();
  if (!text.startsWith(prefix)) {
    clearStreamFade(host);
    return;
  }

  const doc = host.ownerDocument;
  const now = window.performance.now();
  const state = active.get(host) ?? { batches: [], frame: 0 };
  if (text.length > prefix.length) {
    state.batches.push({ start: prefix.length, end: text.length, born: now, range: doc.createRange() });
  }
  if (!state.batches.length) return;

  const walker = doc.createTreeWalker(host, NodeFilter.SHOW_TEXT);
  let node = walker.nextNode() as Text;
  let offset = 0;
  function seek(position: number): void {
    while (position > offset + node.length) {
      offset += node.length;
      node = walker.nextNode() as Text;
    }
  }

  for (const batch of state.batches) {
    seek(batch.start);
    batch.range.setStart(node, batch.start - offset);
    seek(batch.end);
    batch.range.setEnd(node, batch.end - offset);
  }
  active.set(host, state);
  window.cancelAnimationFrame(state.frame);
  paintFade(host, state, now);
}
