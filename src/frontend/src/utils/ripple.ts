// 默认只处理原生控件。显式关闭 VRipple 的混合控件区可以统一交给这里。
// 一次事件委托；按下时从触点（键盘则从中心）扩散，结束后清理。
//
// 三条边界：
//   · 触屏、鼠标左键都算；右键/中键不算；禁用态不算；
//   · 系统设为减少动态效果时不启动自绘波纹；
//   · 波纹是 `currentColor` 的半透明圆 —— 主按钮上是 on-primary 的暗波纹，
//     普通按钮上是正文色的淡波纹，不需要每个组件各配一份颜色。
export const RIPPLE_SELECTOR =
  "button, .session-item, .model-item, .palette-item, .picker-item";

export interface RippleSpec {
  size: number;
  left: number;
  top: number;
}

// 用裁剪层的局部坐标。统一委托的控件扩散到最远角，避免宽行中心按下时过早铺满。
export function rippleSpec(rect: DOMRect, x: number, y: number, fit = false): RippleSpec {
  const localX = x - rect.left;
  const localY = y - rect.top;
  const size = fit
    ? 2 * Math.hypot(Math.max(localX, rect.width - localX), Math.max(localY, rect.height - localY))
    : Math.max(rect.width, rect.height) * 2.2 || 40;
  return { size, left: localX - size / 2, top: localY - size / 2 };
}

// ensureLayer：给宿主一层**自己的裁剪层**（absolute inset 0 + border-radius: inherit + overflow hidden）。
// 为什么不只靠宿主自己的 overflow？按钮/列表行在部分浏览器或某些样式组合下，绝对定位的
// 子元素会逃出宿主的圆角裁剪（实测用户看到波纹溢到按钮外）；多这一层是确定性的兜底。
function ensureLayer(host: Element): Element {
  let layer = host.querySelector(":scope > .md-ripple-layer");
  if (!layer) {
    layer = document.createElement("span");
    layer.className = "md-ripple-layer";
    layer.setAttribute("aria-hidden", "true");
    host.appendChild(layer);
  }
  return layer;
}

function spawn(host: Element, clientX: number, clientY: number): void {
  // Vue 更新 active / sel 时会整串替换 class，独立属性才能一直保住定位和裁剪。
  host.setAttribute("data-md-ripple-host", "");
  const layer = ensureLayer(host);
  // 坐标以**裁剪层**为准（inset: 0，等于宿主的 padding box）：宿主有边框时也不会偏。
  const rect = layer.getBoundingClientRect();
  function cleanup(): void {
    if (layer.childElementCount) return;
    layer.remove();
    host.removeAttribute("data-md-ripple-host");
  }
  if (!rect.width || !rect.height) return cleanup();
  // 同一个宿主上只留最新的一枚（快速连点不叠成一坨）。
  const old = layer.querySelector(".md-ripple");
  if (old) old.remove();
  const spec = rippleSpec(rect, clientX, clientY, !!host.closest('[data-ripple="delegated"]'));
  const dot = document.createElement("span");
  dot.className = "md-ripple";
  dot.setAttribute("aria-hidden", "true");
  dot.style.width = `${spec.size}px`;
  dot.style.height = `${spec.size}px`;
  dot.style.left = `${spec.left}px`;
  dot.style.top = `${spec.top}px`;
  const finish = () => {
    if (dot.parentElement !== layer) return;
    dot.remove();
    cleanup();
  };
  dot.addEventListener("animationend", finish, { once: true });
  dot.addEventListener("animationcancel", finish, { once: true });
  layer.appendChild(dot);
}

type RippleRoot = Document | HTMLElement;

function rippleHost(target: EventTarget | null): HTMLElement | null {
  const el = target as Element | null;
  if (el?.closest?.("input, textarea, select")) return null;
  const button = el?.closest?.(".v-btn");
  if (button && !button.closest('[data-ripple="delegated"]')) return null;
  let host = el?.closest?.<HTMLElement>(RIPPLE_SELECTOR);
  if (host?.dataset.ripple === "parent") host = host.parentElement?.closest<HTMLElement>(RIPPLE_SELECTOR);
  return host && !host.matches(':disabled, [aria-disabled="true"], .v-btn--loading') ? host : null;
}

// installRipple：挂载后安装一次。
export function installRipple(root: RippleRoot | null = typeof document !== "undefined" ? document : null): void {
  if (!root) return;
  const marker = root as RippleRoot & { __mdRippleInstalled?: boolean };
  if (marker.__mdRippleInstalled) return;
  marker.__mdRippleInstalled = true;
  const reducedMotion = typeof window !== "undefined" ? window.matchMedia?.("(prefers-reduced-motion: reduce)") : null;

  root.addEventListener("pointerdown", (e: Event) => {
    const pointer = e as PointerEvent;
    if (reducedMotion?.matches || (pointer.pointerType === "mouse" && pointer.button !== 0)) return;
    const host = rippleHost(pointer.target);
    if (host) spawn(host, pointer.clientX, pointer.clientY);
  }, { passive: true });

  // 键盘激活（Enter / Space）没有触点：从控件中心放一枚，行为与 MD3 一致。
  root.addEventListener("keydown", (e: Event) => {
    const key = e as KeyboardEvent;
    if (reducedMotion?.matches || (key.key !== "Enter" && key.key !== " ")) return;
    const host = rippleHost(key.target);
    if (!host) return;
    const rect = host.getBoundingClientRect();
    spawn(host, rect.left + rect.width / 2, rect.top + rect.height / 2);
  });
}
