// PWA 的 Service Worker 注册（**唯一一处**）。
//
// Service Worker 自动安装；由应用核对服务器版本并倒计时，而不是让插件立即刷新。
//
// ⚠ 这段只在 **build/preview** 有意义（dev 不开 SW —— 见 vite.config.ts；那时
// `registerSW` 拿到的是 dev 的 stub，回调永不触发，真跑也无害）。
//
// `virtual:pwa-register` 是 vite-plugin-pwa 提供的虚拟模块：它在**构建时**把
// `registerSW` 换成真正那份实现（含 workbox-window 的自动更新/等待逻辑）。
// 插件检测到这个 import 后会自己把 `injectRegister` 转成 `false`（不再往 index.html
// 塞那段没有回调的 registerSW.js）—— 所以**别在 vite.config.ts 里手写 injectRegister**，
// 那会跟它的自动检测打架。
import { registerSW } from "virtual:pwa-register";

interface InstallPromptEvent extends Event {
	prompt(): Promise<void>;
	userChoice: Promise<{ outcome: "accepted" | "dismissed"; platform: string }>;
}

export interface PwaInstallState {
	available: boolean;
	installed: boolean;
	secure: boolean;
	ios: boolean;
}

let deferredInstallPrompt: InstallPromptEvent | null = null;
let installedInSession = false;
const installStateListeners = new Set<() => void>();

function notifyInstallState(): void {
	for (const listener of installStateListeners) listener();
}

if (typeof window !== "undefined") {
	window.addEventListener("beforeinstallprompt", (event: Event) => {
		event.preventDefault();
		deferredInstallPrompt = event as InstallPromptEvent;
		notifyInstallState();
	});
	window.addEventListener("appinstalled", () => {
		deferredInstallPrompt = null;
		installedInSession = true;
		notifyInstallState();
	});
}

export function readPwaInstallState(): PwaInstallState {
	const ua = typeof navigator === "undefined" ? "" : navigator.userAgent;
	const ios = /iPad|iPhone|iPod/.test(ua)
		|| (/Macintosh/.test(ua) && (navigator.maxTouchPoints ?? 0) > 1);
	const installed = typeof window !== "undefined"
		&& (installedInSession || !!window.matchMedia?.("(display-mode: standalone)")?.matches
			|| (navigator as Navigator & { standalone?: boolean }).standalone === true);
	return {
		available: deferredInstallPrompt !== null,
		installed,
		secure: typeof window === "undefined" || window.isSecureContext,
		ios,
	};
}

export function onPwaInstallStateChange(listener: () => void): () => void {
	installStateListeners.add(listener);
	return () => installStateListeners.delete(listener);
}

export async function promptPwaInstall(): Promise<"accepted" | "dismissed" | "unavailable"> {
	const prompt = deferredInstallPrompt;
	if (!prompt) return "unavailable";
	deferredInstallPrompt = null;
	notifyInstallState();
	try {
		await prompt.prompt();
		return (await prompt.userChoice).outcome;
	} catch {
		return "dismissed";
	}
}

let swRegistration: ServiceWorkerRegistration | null = null;
let updateCheckTimer: number | null = null;
let lastUpdateCheckAt = 0;
// 60s：既不会把上游/浏览器压出明显负担，又能在页面一直开着时发现新壳。
const UPDATE_CHECK_INTERVAL_MS = 60_000;

// checkForUpdate：主动问浏览器 sw.js 有没有变。必须在页面前台、在线时做；
// 后台标签页的计时器会被浏览器节流，不能指望它准时跑。
async function checkForUpdate(): Promise<void> {
  if (typeof document === "undefined" || document.visibilityState !== "visible") return;
  if (typeof navigator !== "undefined" && navigator.onLine === false) return;
  if (!swRegistration) return;
  const now = Date.now();
  if (now - lastUpdateCheckAt < 5_000) return;
  lastUpdateCheckAt = now;
  try {
    await swRegistration.update();
  } catch {
    // 离线 / 代理暂时不可达：下一拍再试；不要弹错误条。
  }
}

function startPeriodicUpdateChecks(): void {
  if (typeof window === "undefined" || updateCheckTimer !== null) return;
  updateCheckTimer = window.setInterval(() => { void checkForUpdate(); }, UPDATE_CHECK_INTERVAL_MS);
  // 回到前台、网络恢复时立刻补一次（后台计时器可能已被冻住）。
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") void checkForUpdate();
  });
  window.addEventListener("online", () => { void checkForUpdate(); });
}

// ── 更新面板：检查构建和 Service Worker 状态 ────────────────────

export interface PwaBuild {
  build_id: string;
  built_at?: string;
  server_started_at?: string;
}

export interface PwaSnapshot {
  supported: boolean;
  secure: boolean;
  registered: boolean;
  controlled: boolean;
  active: boolean;
  waiting: boolean;
  installing: boolean;
  scope: string;
  error: string;
}

const sleep = (ms: number): Promise<void> => new Promise((resolve) => setTimeout(resolve, ms));
const errText = (e: unknown): string => (e instanceof Error ? e.message : String(e));

// 读服务器上**当前**的前端构建身份。build.json 由 vite.config.ts 在每次构建时写出，
// 且**不进 Service Worker 预缓存**（globPatterns 不含 json）⇒ cache:"no-store" 拿到的是新壳。
export async function fetchLatestBuild(): Promise<PwaBuild> {
  const base = import.meta.env.BASE_URL || "/";
  const res = await fetch(`${base}build.json?t=${Date.now()}`, {
    cache: "no-store",
    signal: typeof AbortSignal.timeout === "function" ? AbortSignal.timeout(5000) : undefined,
    headers: { Accept: "application/json" },
  });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const data = (await res.json()) as Partial<PwaBuild>;
  if (!data || typeof data.build_id !== "string" || !data.build_id) {
    throw new Error("build.json 缺少 build_id");
  }
  return {
    build_id: data.build_id,
    built_at: typeof data.built_at === "string" ? data.built_at : "",
    server_started_at: res.headers.get("X-Microchat-Started-At") ?? undefined,
  };
}

async function snapshot(reg?: ServiceWorkerRegistration | null): Promise<PwaSnapshot> {
  const supported = typeof navigator !== "undefined" && "serviceWorker" in navigator;
  const secure = typeof window !== "undefined" ? window.isSecureContext : false;
  const empty = {
    supported,
    secure,
    registered: false,
    controlled: false,
    active: false,
    waiting: false,
    installing: false,
    scope: "",
    error: "",
  };
  if (!supported) return empty;
  try {
    const r = reg === undefined ? await navigator.serviceWorker.getRegistration() : reg;
    return {
      ...empty,
      registered: !!r,
      controlled: !!navigator.serviceWorker.controller,
      active: !!r?.active,
      waiting: !!r?.waiting,
      installing: !!r?.installing,
      scope: r?.scope ?? "",
      error: "",
    };
  } catch (e) {
    return { ...empty, error: errText(e) };
  }
}

export async function readPwaSnapshot(): Promise<PwaSnapshot> {
  return snapshot();
}

async function waitForWaiting(reg: ServiceWorkerRegistration, timeout = 12000): Promise<boolean> {
  const deadline = Date.now() + timeout;
  let quietSince = 0;
  while (Date.now() < deadline) {
    if (reg.waiting) return true;
    if (reg.installing) {
      quietSince = 0;
    } else {
      // update() 已经返回、却连 installing 都没有：给 updatefound 一小段窗口，
      // 还没有就说明服务端 SW 没变 —— 别让「检查」白等 12 秒。
      if (!quietSince) quietSince = Date.now();
      if (Date.now() - quietSince > 1200) return false;
    }
    await sleep(200);
  }
  return !!reg.waiting;
}

// checkPwaUpdate：主动问一次浏览器有没有新的 Service Worker。
// 返回检查后的快照；拿不到 registration（dev / 非安全上下文 / 第一次安装还没完成）时原样返回。
export async function checkPwaUpdate(): Promise<PwaSnapshot> {
  const before = await snapshot();
  if (!before.supported) return before;
  try {
    const reg = await navigator.serviceWorker.getRegistration();
    if (!reg) return before;
    try { await reg.update(); } catch { /* 离线时 update 会 reject，但可能已经有 waiting */ }
    await waitForWaiting(reg);
    return snapshot(reg);
  } catch (e) {
    return { ...before, error: errText(e) };
  }
}

// forceReloadPwa：最后手段 —— 注销 SW、清掉这个 origin 的 Cache Storage，再重载。
// 会丢掉离线壳缓存（下次打开会重新装）；localStorage / IndexedDB 不动。
export async function forceReloadPwa(): Promise<void> {
  if (typeof navigator !== "undefined" && "serviceWorker" in navigator) {
    const regs = await navigator.serviceWorker.getRegistrations().catch(() => []);
    await Promise.all(regs.map((r) => r.unregister().catch(() => false)));
  }
  if (typeof caches !== "undefined") {
    const keys = await caches.keys().catch(() => []);
    await Promise.all(keys.map((key) => caches.delete(key).catch(() => false)));
  }
  location.reload();
}

// Service Worker 激活只触发一次版本核对，与定期探测共用同一刷新入口。
export function registerPWA(checkDeployment: () => void): void {
  registerSW({
    onNeedRefresh: checkDeployment,
    onNeedReload: checkDeployment,
    // registration 一拿到就开始周期检查；这是"页面一直开着也能看到更新条"的关键。
    onRegisteredSW(_swUrl, registration) {
      swRegistration = registration ?? null;
      startPeriodicUpdateChecks();
    },
    onRegisterError(error) {
      // 注册失败照实记一条（控制台）—— 不弹条：SW 挂了不影响页面能用。
      console.warn("[pwa] Service Worker 注册失败：", error);
    },
  });
}
