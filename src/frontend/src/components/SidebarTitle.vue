<script lang="ts">
// 所有侧栏标题共用一个观察器，同时观察可见宽度和文字宽度。
let titleObserver: ResizeObserver | undefined;

function measureTitles(entries: ResizeObserverEntry[]): void {
  const viewports = new Set(entries.map(({ target }) =>
    (target.classList.contains("sidebar-title") ? target : target.parentElement) as HTMLElement));
  for (const viewport of viewports) {
    const text = viewport.firstElementChild!;
    const distance = text.getBoundingClientRect().width - viewport.getBoundingClientRect().width;
    viewport.classList.toggle("overflows", distance > 0);
    if (distance <= 0) continue;
    const base = Math.max(2.8, distance / 12);
    const start = base * 0.12;
    const travel = base * 0.32;
    const end = 1;
    const duration = start * 2 + travel * 2 + end;
    const at = (seconds: number) => `${seconds / duration * 100}%`;
    viewport.style.setProperty("--sidebar-title-shift", `${-distance}px`);
    viewport.style.setProperty("--sidebar-title-duration", `${duration}s`);
    // 位移与渐隐共用进度，末尾完整显示 1 秒再折返。
    viewport.style.setProperty("--sidebar-title-timing", `linear(0 0% ${at(start)}, 1 ${at(start + travel)} ${at(start + travel + end)}, 0 ${at(duration - start)} 100%)`);
  }
}
</script>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, useTemplateRef } from "vue";

defineProps<{ text: string; moving?: boolean }>();
const titleEl = useTemplateRef<HTMLSpanElement>("titleEl");

onMounted(() => {
  const viewport = titleEl.value!;
  titleObserver ??= new ResizeObserver(measureTitles);
  titleObserver.observe(viewport);
  titleObserver.observe(viewport.firstElementChild!);
});
onBeforeUnmount(() => {
  const viewport = titleEl.value!;
  titleObserver?.unobserve(viewport);
  titleObserver?.unobserve(viewport.firstElementChild!);
});
</script>

<template>
  <span ref="titleEl" class="sidebar-title" :data-moving="moving || undefined"><span class="sidebar-title-text">{{ text }}</span></span>
</template>

<style scoped>
.sidebar-title { flex: 1; min-width: 0; overflow: clip; white-space: nowrap; }
.sidebar-title-text { display: block; width: max-content; }
.sidebar-title.overflows {
  --sidebar-title-fade-left: calc(0.9em * min(1, 4 * var(--sidebar-title-progress)));
  --sidebar-title-fade-right: calc(0.9em * min(1, 4 * (1 - var(--sidebar-title-progress))));
  mask-image: linear-gradient(to right, transparent, black var(--sidebar-title-fade-left), black calc(100% - var(--sidebar-title-fade-right)), transparent);
}
@property --sidebar-title-progress { syntax: "<number>"; inherits: true; initial-value: 0; }
@media (prefers-reduced-motion: no-preference) {
  .sidebar-title.overflows[data-moving] {
    animation: sidebar-title-pan var(--sidebar-title-duration) var(--sidebar-title-timing) infinite;
  }
  .sidebar-title.overflows[data-moving] > .sidebar-title-text {
    transform: translateX(calc(var(--sidebar-title-shift) * var(--sidebar-title-progress)));
  }
}
@keyframes sidebar-title-pan {
  from { --sidebar-title-progress: 0; }
  to { --sidebar-title-progress: 1; }
}
</style>
