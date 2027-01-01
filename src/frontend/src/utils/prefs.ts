// 界面偏好 + 共享 api 客户端。
//
// 2026-11-01 用户定：「所有设置均存储在服务器上」—— 从前这些全在浏览器 localStorage
// （`mc_theme` 那一串）。现在**服务器是权威**（`data/config/prefs.json`），localStorage
// 只留一份**镜像**，用途只有一个：开机第一帧不闪（见 `MIRROR_KEY` 那段）。
//
// 两个例外**仍住 localStorage**，各有硬理由，别"顺手统一"掉：
//   - `mc_api`：它是"去哪个服务器"，在拿到地址之前没法请求 —— 放服务器是循环依赖。
//   - `mc_last_session`：**设备状态**而不是设置（手机与桌面各自回到自己上次看的那条），
//     而且每次切会话都要写，走一趟 HTTP 不值得。
//
// 为什么所有 getter 仍是**同步**的：调用点遍布 App 与各组件（`previewOn()` 在渲染路径上）。
// 若改成 async，半个应用要跟着改成 await —— 换来的只是"改成从服务器读"这一个结果。
// 所以：内存缓存（`cache`）是读取的唯一来源，`syncPrefs()` 负责把它与服务器对齐。
import type { Background, ColorMode, MarkdownPrefs, MarkdownType, MessageEditorPrefs, Prefs, PrefsView, StreamEffect, ThemeStyle } from "../api/types.ts";
import { createApi, DEFAULT_API_URL, normalizeApiBase } from "../api/client.ts";
import { FEATURE_IDS, type FeatureId } from "./features.ts";

// 存量字段 theme 只管亮暗；theme_style 独立选择界面风格。
export const THEME_IDS = ["light", "dark", "auto"] as const;
export const DEFAULT_THEME = "auto";
const DEFAULT_THEME_STYLE: ThemeStyle = "miuix";
const THEME_ALIASES: Readonly<Partial<Record<string, ColorMode>>> = {
  graphite: "dark", deepseek: "dark", midnight: "dark", wine: "dark", forest: "dark",
  paper: "light", breeze: "light", "breeze-dark": "dark",
};
export function normalizeTheme(id?: unknown): ColorMode {
  const key = String(id ?? "");
  return THEME_IDS.find((mode) => mode === key) ?? (Object.hasOwn(THEME_ALIASES, key) ? THEME_ALIASES[key] : undefined) ?? DEFAULT_THEME;
}

// —— 界面缩放（2026-10-28，照 OpenWebUI 的 UI Scale）——
// 只乘**字号**：theme.css 的 `--app-text-scale` 乘到 body 的 font-size 上，
// 全项目尺寸几乎都是 em（0 处 rem、0 处 px 字号）⇒ 改这一格就是整页等比缩放。
// 范围/步长钉在这里，滑杆与守卫测试都读它（改一处忘另一处不会报错，只会滑不动或存不住）。
export const TEXT_SCALE_MIN = 0.85;
export const TEXT_SCALE_MAX = 1.3;
export const TEXT_SCALE_STEP = 0.05;
export const DEFAULT_TEXT_SCALE = 1;

// 归一化：认不出的（没存过、手改过的、NaN）一律回落 100%，
// 再夹到 [MIN, MAX] 并对齐到 5% 的格 —— 滑杆只会给出这些值，存储里什么都能塞。
export function normalizeTextScale(value?: unknown): number {
  const n = Number(value);
  if (!Number.isFinite(n) || n <= 0) return DEFAULT_TEXT_SCALE;
  const clamped = Math.min(TEXT_SCALE_MAX, Math.max(TEXT_SCALE_MIN, n));
  // toFixed 是为了掐掉 `17 * 0.05 = 0.8500000000000001` 这类二进制尾巴。
  return Number((Math.round(clamped / TEXT_SCALE_STEP) * TEXT_SCALE_STEP).toFixed(2));
}

// 字体（2026-11-04 用户定）：标准字体管全站，等宽字体管代码块；空 = 内置系统字族。
// 自定义值按 CSS font-family 原文存（逗号分隔的后备字族都保留），应用时在末尾补内置栈。
export const DEFAULT_FONT_BODY = '"Roboto Flex", "Roboto", -apple-system, BlinkMacSystemFont, system-ui, "Segoe UI", "PingFang SC", "Noto Sans SC", sans-serif';
export const DEFAULT_FONT_MONO = 'ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace';

export function normalizeFontFamily(value?: unknown): string {
  const text = String(value ?? "").replace(/[\r\n]+/g, " ").trim();
  // 只挡会破坏声明的字符；引号、逗号、空格、括号（local() 之类）都留给 CSS。
  if (!text || /[;{}<>]/.test(text)) return "";
  return text;
}

export const DEFAULT_SEND = "enter";
export const SEND_OPTIONS = [
  { label: "按回车发送（修饰回车换行）", shortLabel: "回车", value: "enter" },
  { label: "按 Shift+回车发送", shortLabel: "Shift + 回车", value: "shift-enter" },
  { label: "按 Ctrl+回车发送", shortLabel: "Ctrl + 回车", value: "ctrl-enter" },
  { label: "按 Alt+回车发送", shortLabel: "Alt + 回车", value: "alt-enter" },
  { label: "只用发送按钮（回车换行）", shortLabel: "发送按钮", value: "button" },
] as const;

// ── 服务器偏好的本地镜像与内存缓存 ──────────────────────────────────
//
// `MIRROR_KEY` 里放服务器那份 Prefs 的原样 JSON。它**不是**权威，只是"上一帧长什么样"：
// 开机时先拿它把主题/缩放过一遍，页面第一帧就是对的；随后 `syncPrefs()` 去问服务器，
// 不一致就改过来（那次改动是可见的，但它只在"别处改过设置"时发生 —— 正常情况两处一样）。
//
// ⚠ 别把新东西只写进镜像而不写服务器：镜像随时会被服务器整份覆盖。
const MIRROR_KEY = "mc_prefs";

// FALLBACK_PREFS：**服务器还没答话时**的缺省（第一帧用）。
// 必须与后端 `config.DefaultPrefs()` 逐个对齐 —— `contract.test.js` 钉着两处一致。
// 真正权威的缺省由 `GET /config/prefs` 的 `defaults` 给（在线之后就以它为准）。
const FALLBACK_PREFS: Prefs = {
  markdown: { enabled: true, disabled: [] },
  theme: "",
  theme_style: DEFAULT_THEME_STYLE,
  liquid_glass: false,
  text_scale: "",
  font_body: "",
  font_mono: "",
  user_name: "你",
  background: {},
  send: "",
  preview: true,
  payload_preview: true,
  command_menu: false,
  chrome_hide: true,
  payload_viz: false,
  bar_left_hidden: false,
  message_editor: { reasoning: false, fullscreen: false },
  features: { disabled: [] },
  stream_effect: "typewriter",
  update_auto_check: true,
  update_auto_rebase: false,
  brand_name: "MicroChat",
  brand_icon: "spark",
  welcome_text: "有什么想聊的？",
};

// 内存缓存。读取的唯一来源（同步）。
let cache: Prefs = FALLBACK_PREFS;
// 服务器给的 markdown 类型清单（`[{id,name,kind,sample}]`）；未同步前为空。
let mdTypes: MarkdownType[] = [];
// 是否已经从服务器同步过一次。
let hydrated = false;
let hadMirror = false;

function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

// 读镜像（同步、静默失败 —— 坏镜像当没有，不是错）。
function readMirror(): unknown {
  try {
    const raw = localStorage.getItem(MIRROR_KEY);
    if (!raw) return null;
    const parsed: unknown = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? parsed : null;
  } catch {
    return null;
  }
}

function writeMirror(prefs: Prefs): void {
  try {
    localStorage.setItem(MIRROR_KEY, JSON.stringify(prefs));
  } catch {
    // 配额满之类：镜像只是"让第一帧好看"，写不进就算了（顶多开机闪一下）。
  }
}

// 把一份 Prefs 合进缺省（缺字段 = 缺省，与后端"缺字段 = 默认"同一条口径）。
function merge(base: Prefs, incoming: unknown): Prefs {
  const out = clone(base) as Prefs & Record<string, unknown>;
  if (!incoming || typeof incoming !== "object") return out;
  const src = incoming as Record<string, unknown>;
  for (const key of Object.keys(out)) {
    const value = src[key];
    if (value === undefined || value === null) continue;
    const current = out[key];
    if (value && typeof value === "object" && !Array.isArray(value)) {
      out[key] = { ...(current as object), ...(value as object) };
    } else {
      out[key] = value;
    }
  }
  // `markdown.disabled` 必须是数组（后端也会校验；这里防一手坏镜像）。
  if (!Array.isArray(out.markdown?.disabled)) {
    out.markdown = { ...out.markdown, disabled: [] };
  }
  if (!Array.isArray(out.features?.disabled)) {
    out.features = { ...out.features, disabled: [] };
  }
  if (out.theme_style !== "md3" && out.theme_style !== "miuix") out.theme_style = DEFAULT_THEME_STYLE;
  if (out.stream_effect !== "fade") out.stream_effect = "typewriter";
  return out;
}

// 开机第一帧：先用镜像把 cache 铺上（与 `syncPrefs` 的说明一致）。
// 没有这一句，`applyTextScale()` 在服务器答话前读到的一定是 FALLBACK（100%），
// 刷新时就会先闪一下默认值 —— 而用户看到的是"我的缩放又丢了"。
{
  const mirrored = readMirror();
  if (mirrored) cache = merge(FALLBACK_PREFS, mirrored);
  hadMirror = !!mirrored;
}

// —— 迁移：老浏览器里的 `mc_*` 散键 ⇒ 一份完整 Prefs ——
//
// 只在"三个条件同时成立"时做：镜像不存在、服务器上还是缺省、老键确实存过。
// 这三个一起成立 ⇒ 就是"这台浏览器从旧版本升级上来、而服务器上还没人设过"。
// 迁完立刻 PUT 上去，并写镜像；此后永远不再看老键（它们留着无害，也不再读）。
const LEGACY_KEYS = ["mc_theme", "mc_text_scale", "mc_preview",
  "mc_chrome_hide", "mc_cmd_menu", "mc_payload_viz", "mc_bar_left_hidden", "mc_send"];

function legacyPrefs(): Prefs | null {
  if (!LEGACY_KEYS.some((key) => localStorage.getItem(key) !== null)) return null;
  const theme = localStorage.getItem("mc_theme");
  const scale = localStorage.getItem("mc_text_scale");
  // 旧布尔键有两种相反约定（`!== "0"` 与 `=== "1"`）⇒ 不能一个函数通吃，
  // 由调用处按各自的原意给缺省与判定。
  const notZero = (key: string, dflt: boolean): boolean => {
    const v = localStorage.getItem(key);
    return v === null ? dflt : v !== "0";
  };
  return {
    markdown: { enabled: true, disabled: [] },
    theme: theme === null ? "" : normalizeTheme(theme),
    text_scale: scale === null ? "" : String(normalizeTextScale(scale)),
    background: {},
    send: localStorage.getItem("mc_send") || "",
    preview: notZero("mc_preview", true),
    command_menu: localStorage.getItem("mc_cmd_menu") === "1",
    chrome_hide: notZero("mc_chrome_hide", true),
    payload_viz: localStorage.getItem("mc_payload_viz") === "1",
    bar_left_hidden: localStorage.getItem("mc_bar_left_hidden") === "1",
    brand_name: "MicroChat",
    brand_icon: "spark",
    welcome_text: "有什么想聊的？",
  };
}

// —— 与服务器同步 / 回写 ——

interface PrefsApi {
  getPrefs(): Promise<PrefsView>;
  putPrefs(prefs: Prefs, opts?: RequestInit): Promise<PrefsView>;
}

type PrefsPatch = Partial<Omit<Prefs, "message_editor">> & {
  message_editor?: Partial<MessageEditorPrefs>;
};

// 只合并实际改动的字段。背景元信息随来源整份替换，不能继承旧版本号。
function mergePatches(base: PrefsPatch, patch: PrefsPatch): PrefsPatch {
  const merged = { ...base, ...patch };
  if (patch.markdown) merged.markdown = { ...base.markdown, ...patch.markdown };
  if (patch.message_editor) merged.message_editor = { ...base.message_editor, ...patch.message_editor };
  return merged;
}

function applyPatch(base: Prefs, patch: PrefsPatch): Prefs {
  const { markdown, message_editor, ...fields } = patch;
  return {
    ...base, ...fields,
    markdown: { ...base.markdown, ...markdown },
    message_editor: { reasoning: false, fullscreen: false, ...base.message_editor, ...message_editor },
  };
}

// GET、全量 PUT、背景上传和删除共用顺序。每次发送时才用最新的服务器基线组装全量。
let requests: Promise<void> | null = null;
function enqueue<T>(request: () => Promise<T>): Promise<T> {
  const result = requests ? requests.then(request) : request();
  const done = result.then(() => {}, () => {});
  requests = done;
  void done.then(() => {
    if (requests === done) requests = null;
  });
  return result;
}

let basePrefs = cache;
let unsaved: PrefsPatch = {};
const pending = new Set<PrefsPatch>();
let draft: PrefsPatch | null = null;
let putTimer: ReturnType<typeof setTimeout> | null = null;

function updateCache(): void {
  cache = applyPatch(basePrefs, unsaved);
  for (const patch of pending) cache = applyPatch(cache, patch);
  writeMirror(cache);
}

// 启动时从服务器读取，并在首次使用且服务器是缺省时迁移旧散键。
export function syncPrefs(api?: PrefsApi): Promise<void> {
  return enqueue(async () => {
    const client = api ?? sharedApi();
    const view = await client.getPrefs();
    const defaults = merge(FALLBACK_PREFS, view.defaults);
    let incoming = merge(defaults, view.prefs);
    const legacy = !hydrated && !hadMirror ? legacyPrefs() : null;
    const keys = Object.keys(defaults) as Array<keyof Prefs>;
    if (legacy && keys.every((key) => JSON.stringify(incoming[key]) === JSON.stringify(defaults[key]))) {
      incoming = merge(defaults, legacy);
      const body = { ...incoming };
      delete body.background;
      try {
        const receipt = await client.putPrefs(body, { keepalive: true });
        incoming = merge(merge(FALLBACK_PREFS, receipt.defaults), receipt.prefs);
      } catch {
        // 服务器暂时写不进去，本次也按迁移值显示。
      }
    }
    mdTypes = Array.isArray(view.markdown_types) ? view.markdown_types : [];
    basePrefs = incoming;
    hydrated = true;
    updateCache();
    applyAll();
  });
}

async function sendPrefs(patch: PrefsPatch, opts?: RequestInit): Promise<void> {
  const changes = mergePatches(unsaved, patch);
  const body = applyPatch(basePrefs, changes);
  // 缺省 background 表示保留服务器现状。只有显式改 URL 或清空才发送这一格。
  if (changes.background === undefined) delete body.background;
  const receipt = await sharedApi().putPrefs(body, opts);
  basePrefs = merge(merge(FALLBACK_PREFS, receipt.defaults), receipt.prefs);
  unsaved = {};
}

// 防抖结束或页面隐藏时，将这一批改动放入队列。前一笔完成后才发送，避免全量写倒序。
export function flushPrefs(): void {
  if (!draft) return;
  clearTimeout(putTimer ?? undefined);
  putTimer = null;
  const patch = draft;
  draft = null;
  void enqueue(async () => {
    try {
      await sendPrefs(patch, { keepalive: true });
    } catch (err) {
      unsaved = mergePatches(unsaved, patch);
      console.error("保存界面偏好失败：", err);
      if (typeof window !== "undefined") {
        window.dispatchEvent(new CustomEvent("mc-prefs-error", { detail: err }));
      }
    } finally {
      pending.delete(patch);
      updateCache();
    }
  });
}

// 刷新 / 切后台：浏览器可能马上丢掉这一页，最后一格必须带 keepalive 发出去。
if (typeof window !== "undefined") {
  const flushOnHide = (): void => flushPrefs();
  window.addEventListener("pagehide", flushOnHide);
  if (typeof document !== "undefined") {
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "hidden") flushOnHide();
    });
  }
}

// 普通偏好立即反馈，连续修改合成一批回写。
function stagePrefs(patch: PrefsPatch): void {
  if (!draft) {
    draft = {};
    pending.add(draft);
  }
  Object.assign(draft, mergePatches(draft, patch));
  cache = applyPatch(cache, patch);
  writeMirror(cache);
  clearTimeout(putTimer ?? undefined);
  putTimer = setTimeout(flushPrefs, 250);
}

function setPref<K extends Exclude<keyof Prefs, "message_editor">>(key: K, value: Prefs[K]): void {
  stagePrefs({ [key]: value });
}

// prefsSnapshot：当前偏好的只读快照（设置界面渲染用）。
export function prefsSnapshot(): Prefs { return clone(cache); }

// prefsHydrated：已经从服务器同步过了吗（设置界面据此说"保存中 / 离线"）。
export function prefsHydrated(): boolean { return hydrated; }

// markdownTypes：后端给的语法类型清单（未同步前是空数组）。
export function markdownTypes(): MarkdownType[] { return mdTypes; }

// markdownPrefs：当前的 markdown 开关（`{enabled, disabled: []}`）。
export function markdownPrefs(): MarkdownPrefs { return clone(cache.markdown ?? FALLBACK_PREFS.markdown); }

// markdownTypeOn：某一类语法此刻要不要渲染。
//
// ⚠ 这是**另一份**判定，权威在后端 `Prefs.Markdown.TypeOn`；这里只服务渲染。
// 两边口径必须一样（缺省全开），`contract.test.js` 钉着。
export function markdownTypeOn(id: string): boolean {
  const md = cache.markdown ?? FALLBACK_PREFS.markdown;
  return !(md.disabled ?? []).includes(id);
}

// 左栏功能开关：权威在服务器 `features.disabled`（关闭的功能 id 列表）。
export function disabledFeatures(): string[] {
  return [...(cache.features?.disabled ?? [])];
}
export function featureOn(id: FeatureId): boolean {
  return !disabledFeatures().includes(id);
}
export function saveDisabledFeatures(disabled: string[]): void {
  const off = new Set(disabled);
  setPref("features", { disabled: FEATURE_IDS.filter((id) => off.has(id)) });
}

// Markdown 总开关与语法类别各自保存，避免覆盖同步回来的另一格。
export function saveMarkdown({ enabled, disabled }: { enabled?: boolean; disabled?: string[] } = {}): void {
  const patch: MarkdownPrefs = {};
  if (enabled !== undefined) patch.enabled = !!enabled;
  if (disabled !== undefined) patch.disabled = [...disabled];
  stagePrefs({ markdown: patch });
}

export function saveBrandPrefs(values: Pick<Prefs, "brand_name" | "brand_icon" | "welcome_text">): Promise<void> {
  flushPrefs();
  const patch = { ...values };
  pending.add(patch);
  cache = applyPatch(cache, patch);
  writeMirror(cache);
  return enqueue(async () => {
    try {
      await sendPrefs(patch);
    } finally {
      // 失败时只移除本次品牌改动，其他待写内容仍叠在服务器基线上。
      pending.delete(patch);
      updateCache();
    }
  });
}


// saveBackground：写背景那一格。
//
// `url` 型由这里设（服务器上不涉及文件）；`file` 型**别走这儿** ——
// 它必须经过上传端点（图要先落盘），见 `utils/background.ts` 的 `uploadBackground`。
export function saveBackground(bg?: Background | null): void {
  setPref("background", bg ?? {});
}

// 上传回版本号，删除回 204。回执只更新背景，后续的本地改动仍可即时显示。
export function changeBackground<T extends Background | null>(request: () => Promise<T>): Promise<T> {
  flushPrefs();
  return enqueue(async () => {
    const background = await request();
    basePrefs = { ...basePrefs, background: background ?? {} };
    delete unsaved.background;
    updateCache();
    return background;
  });
}

// 重新读取服务器偏好，沿用与启动相同的同步顺序。
export function refreshPrefs(): Promise<void> {
  return syncPrefs();
}

// 两项都沿用同一份服务器偏好与首帧镜像；主题插件订阅变化并决定实际配色。
export function themePref(): ColorMode {
  return normalizeTheme(cache.theme);
}

export function themeStylePref(): ThemeStyle {
  return cache.theme_style ?? DEFAULT_THEME_STYLE;
}

function notifyThemeChanged(): void {
  if (typeof window !== "undefined" && typeof window.dispatchEvent === "function") {
    window.dispatchEvent(new Event("mc-theme-changed"));
  }
}

export function saveTheme(theme: string): void {
  setPref("theme", normalizeTheme(theme));
  notifyThemeChanged();
}

export function saveThemeStyle(style: ThemeStyle): void {
  setPref("theme_style", style);
  notifyThemeChanged();
}

// 液态玻璃（2026-12-15）：CSS 主题层由 html[data-liquid-glass="true"] 开关，
// 只作用于按钮和按钮组；默认关闭，改变后立即生效，刷新/换设备由服务器偏好恢复。
export function liquidGlassOn(): boolean {
  return flagPref("liquid_glass", false);
}

export function applyLiquidGlass(on = liquidGlassOn()): void {
  if (typeof document === "undefined") return;
  const root = document.documentElement;
  if (on) root.dataset.liquidGlass = "true";
  else delete root.dataset.liquidGlass;
}

export function saveLiquidGlass(on: boolean): void {
  const next = !!on;
  setPref("liquid_glass", next);
  applyLiquidGlass(next);
}

// —— 界面缩放 ——

export function textScale(): number {
  return normalizeTextScale(cache.text_scale);
}

export function applyTextScale(scale?: number | string): void {
  const s = scale === undefined ? textScale() : normalizeTextScale(scale);
  document.documentElement.style.setProperty("--app-text-scale", String(s));
}

export function saveTextScale(scale: number | string): void {
  const s = normalizeTextScale(scale);
  setPref("text_scale", String(s));
  applyTextScale(s);
}

// —— 字体（2026-11-04）——

export function fontBody(): string { return normalizeFontFamily(cache.font_body); }
export function fontMono(): string { return normalizeFontFamily(cache.font_mono); }

// 用户名称：只给 `{{user_name}}` / `{{user}}` 用；空 = “你”。
export function userName(): string {
  return String(cache.user_name ?? "").trim() || "你";
}
export function saveUserName(value?: string): void {
  setPref("user_name", String(value ?? "").trim());
}

// 自定义字族放在内置栈**前面**：中文字形或没装的字体仍能落到后面的系统字族，不会整页豆腐块。
export function applyFonts(): void {
  const root = document.documentElement;
  const body = fontBody();
  const mono = fontMono();
  if (body) root.style.setProperty("--app-font-body", `${body}, ${DEFAULT_FONT_BODY}`);
  else root.style.removeProperty("--app-font-body");
  if (mono) root.style.setProperty("--app-font-mono", `${mono}, ${DEFAULT_FONT_MONO}`);
  else root.style.removeProperty("--app-font-mono");
}

export function saveFontBody(value?: string): string {
  const body = normalizeFontFamily(value);
  setPref("font_body", body);
  applyFonts();
  return body;
}
export function saveFontMono(value?: string): string {
  const mono = normalizeFontFamily(value);
  setPref("font_mono", mono);
  applyFonts();
  return mono;
}

// —— 布尔开关（一律走同一对面）——

function flagPref(key: keyof Prefs, fallback: boolean): boolean {
  const value = cache[key];
  return typeof value === "boolean" ? value : fallback;
}

export function previewOn(): boolean { return flagPref("preview", true); }
export function savePreview(on: boolean): void { setPref("preview", !!on); }

// 载荷面板预览（2026-11-04）：与输入框预演分开。默认开；关掉后载荷 tab 不请求 /outgoing。
export function payloadPreviewOn(): boolean { return flagPref("payload_preview", true); }
export function savePayloadPreview(on: boolean): void { setPref("payload_preview", !!on); }

// 滚动隐藏上下栏（2026-10-17 用户定，**默认开**；只在触屏上生效）：跟浏览器一个味道 ——
// 往下看（内容前进）顶栏按位移**逐步**收起，往回看（内容后退）底栏逐步收起；反方向把对面那栏放回来。
export function chromeHideOn(): boolean { return flagPref("chrome_hide", true); }
export function saveChromeHide(on: boolean): void { setPref("chrome_hide", !!on); }

// 命令菜单（2026-10-17 用户定，**默认关**）：输入框左侧那颗 ☰ 与输入 "/" 自动弹出的命令面板。
// 移动端那玩意儿纯碍事 ⇒ 默认不给入口；关着也能直接打 `/name` 回车执行（命令本身没消失，
// 只是没有"菜单"这一层）。
export function commandMenuOn(): boolean { return flagPref("command_menu", false); }
export function saveCommandMenu(on: boolean): void { setPref("command_menu", !!on); }

// 载荷栏"分块视图"（2026-10-11 用户点名）：开着就把 body.messages 一块块画出来（比裸 JSON 直观）。
export function payloadVizOn(): boolean { return flagPref("payload_viz", false); }
export function savePayloadViz(on: boolean): void { setPref("payload_viz", !!on); }

// 左栏收着没有（2026-11-01 起住服务器：换设备也该是同一个工作台）。
export function barLeftHidden(): boolean { return flagPref("bar_left_hidden", false); }
export function saveBarLeftHidden(on: boolean): void { setPref("bar_left_hidden", !!on); }

// 自动检查 GitHub 更新（2026-11-09 用户定，默认开）：App 里每 5 分钟拉一次
// `/update`，发现 remote_relation=behind 时顶部出现「GitHub 有新提交」。
export function updateAutoCheckOn(): boolean { return flagPref("update_auto_check", true); }
export function saveUpdateAutoCheck(on: boolean): void { setPref("update_auto_check", !!on); }

// 自动变基只对明确确认的远端分叉生效，默认关闭。
export function updateAutoRebaseOn(): boolean { return flagPref("update_auto_rebase", false); }
export function saveUpdateAutoRebase(on: boolean): void { setPref("update_auto_rebase", !!on); }

export function messageEditorPrefs(): MessageEditorPrefs {
  return { reasoning: cache.message_editor?.reasoning === true, fullscreen: cache.message_editor?.fullscreen === true };
}

export function saveMessageEditorPrefs(patch: Partial<MessageEditorPrefs>): void {
  stagePrefs({ message_editor: patch });
}

export function streamEffectPref(): StreamEffect { return cache.stream_effect ?? "typewriter"; }
export function saveStreamEffect(effect: StreamEffect): void { setPref("stream_effect", effect); }

// —— 发送键模式（App 的 keydown 与输入设置共用）——

export function sendMode(): string {
	return cache.send || DEFAULT_SEND;
}
export function saveSendMode(mode?: string): void { setPref("send", mode || DEFAULT_SEND); }

// 所选修饰键必须单独按下；否则组合快捷键仍留给输入法或其它工具。
export function wantsSend(e: KeyboardEvent, mode = sendMode()): boolean {
	if (mode === "enter") return !(e.shiftKey || e.ctrlKey || e.metaKey || e.altKey);
	if (e.metaKey) return false;
	if (mode === "shift-enter") return e.shiftKey && !e.ctrlKey && !e.altKey;
	if (mode === "ctrl-enter") return e.ctrlKey && !e.shiftKey && !e.altKey;
	if (mode === "alt-enter") return e.altKey && !e.shiftKey && !e.ctrlKey;
	return false; // button 档：回车一律换行，只能点发送按钮
}

// —— 仍住 localStorage 的两样（理由见文件顶）——

// 上次在看的那条会话（2026-10-11 用户定）：刷新 / 被安卓丢弃后重载 ⇒ 回到它，不再是一张空草稿。
// 空串 = 没记（或人在草稿）⇒ 开机进草稿。
export function lastSessionId(): string { return localStorage.getItem("mc_last_session") || ""; }
export function saveLastSession(id?: string | null): void { localStorage.setItem("mc_last_session", id ?? ""); }

// defaultApiBase：**跟着"你从哪儿打开这个页面"走**（location.hostname）——
// 手机从 http://192.168.0.110:8788 打开，默认后端就是 http://192.168.0.110:8787/api/v1。
// 前端 8788 / 后端 8787 是我们的成对默认；IPv6 主机名要套方括号（location.hostname 不带）。
export function defaultApiBase(): string {
  const host = (typeof location !== "undefined" && location.hostname) || "";
  if (!host) return DEFAULT_API_URL; // file:// 或非浏览器环境
  const h = host.includes(":") ? `[${host}]` : host;
  return `http://${h}:8787/api/v1`;
}
export function apiBase(): string { return localStorage.getItem("mc_api") || defaultApiBase(); }

// apiBaseCandidates：启动自检按顺序试的候选 —— 有存过就只认存的（人定的最大）；
// 没存过：[**同源 /api/v1**（首选：单容器部署与 dev 都靠它 —— vite 把 /api 代理给后端），
// 跟页面同主机的 8787（兜底：前端被别的静态服务器端出来、没有代理时）]。
// 非首选候选胜出时调用方要把它存下来（sharedApi 等一切读的都是 apiBase()）。
export function apiBaseCandidates(): string[] {
  const stored = localStorage.getItem("mc_api");
  if (stored) return [stored];
  const list: string[] = [];
  if (typeof location !== "undefined" && location.origin && location.origin !== "null") {
    list.push(`${location.origin}/api/v1`);
  }
  const dflt = defaultApiBase();
  if (!list.includes(dflt)) list.push(dflt);
  return list;
}

// 连接偏好的唯一写入口：地址先过 normalizeApiBase。
export function saveNetPrefs(base: string): void {
  localStorage.setItem("mc_api", normalizeApiBase(base) || defaultApiBase());
}

// applyAll：把"住在 DOM/CSS 上的偏好"整份重新应用一遍。
// `syncPrefs` 拿到服务器的值之后调它 —— 这几样各有 apply*，但漏一样就是
// "设置里改了、这一帧没生效"（`@prefs-saved` 那条教训）。
function applyAll(): void {
  notifyThemeChanged();
  applyTextScale();
  applyFonts();
  applyLiquidGlass();
}

// 共享 api 客户端：按 base 缓存 —— 组件与 App 拿的是同一个实例。
let cached: ReturnType<typeof createApi> | null = null;
let cachedKey = "";
export function sharedApi() {
  const base = apiBase();
  if (!cached || base !== cachedKey) {
    cached = createApi({ base });
    cachedKey = base;
  }
  return cached;
}
