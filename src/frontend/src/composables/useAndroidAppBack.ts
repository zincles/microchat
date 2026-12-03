import { nextTick, onMounted, onUnmounted } from "vue";

interface NativeCloseWatcher extends EventTarget {
  destroy(): void;
}

interface WindowWithCloseWatcher extends Window {
  CloseWatcher?: new () => NativeCloseWatcher;
}

interface AppBackOptions {
  canGoBack: () => boolean;
  onBack: () => void;
}

const FALLBACK_STATE = "__microchat_app_back_guard__";
const FALLBACK_PREVIOUS = "__microchat_previous_history_state__";

function readGuardState(state: unknown): { guarded: false } | { guarded: true; previous: unknown } {
  if (!state || typeof state !== "object" || Array.isArray(state) || !(FALLBACK_STATE in state)) return { guarded: false };
  const marker = state[FALLBACK_STATE];
  if (!marker || typeof marker !== "object" || Array.isArray(marker) || !(FALLBACK_PREVIOUS in marker)) {
    return { guarded: false };
  }
  return { guarded: true, previous: marker[FALLBACK_PREVIOUS] };
}

function isGuardState(state: unknown): boolean {
  return readGuardState(state).guarded;
}

function previousHistoryState(state: unknown): unknown {
  const guard = readGuardState(state);
  return guard.guarded ? guard.previous : state;
}

/** Routes Android's platform Back request to the app's highest visible navigation layer. */
export function useAndroidAppBack({ canGoBack, onBack }: AppBackOptions): () => void {
  let active = false;
  let android = false;
  let closeWatcher: NativeCloseWatcher | null = null;
  let observer: MutationObserver | null = null;
  let rootObserver: MutationObserver | null = null;
  let observedOverlayContainer: Element | null = null;
  let observedCustomOverlays: Element | null = null;
  let fallbackGuard = false;
  let ignoreNextPopState = false;
  let historyFallbackOnly = false;

  const syncHistoryFallback = (): void => {
    if (!active || !android) return;
    if (canGoBack()) {
      if (fallbackGuard) return;
      history.pushState({ [FALLBACK_STATE]: { [FALLBACK_PREVIOUS]: history.state } }, "", location.href);
      fallbackGuard = true;
    } else if (fallbackGuard) {
      fallbackGuard = false;
      ignoreNextPopState = true;
      history.back();
    }
  };

  const onPopState = (): void => {
    if (ignoreNextPopState) {
      ignoreNextPopState = false;
      return;
    }
    if (!fallbackGuard) return;
    fallbackGuard = false;
    if (!canGoBack()) return;
    onBack();
    void nextTick(sync);
  };

  const sync = (): void => {
    if (!active || !android) return;
    // Keep the optional Android API local so older TypeScript DOM libraries compile.
    const browserWindow = window as WindowWithCloseWatcher;
    const CloseWatcher = browserWindow.CloseWatcher;
    if (CloseWatcher && !historyFallbackOnly) {
      if (!canGoBack()) {
        closeWatcher?.destroy();
        closeWatcher = null;
        return;
      }
      if (closeWatcher) return;
      try {
        const watcher = new CloseWatcher();
        closeWatcher = watcher;
        watcher.addEventListener("close", () => {
          if (closeWatcher !== watcher) return;
          // CloseWatcher deactivates itself after `close`; re-arm after the top layer closes.
          closeWatcher = null;
          if (canGoBack()) onBack();
          void nextTick(sync);
        }, { once: true });
      } catch {
        // Some embedded Android browsers expose CloseWatcher but reject its constructor.
        historyFallbackOnly = true;
        syncHistoryFallback();
      }
      return;
    }
    syncHistoryFallback();
  };

  const observeAppLayers = (): void => {
    const root = document.getElementById("app");
    if (!root || !observer || !rootObserver) return;
    const overlayContainer = root.querySelector(".v-overlay-container");
    if (overlayContainer && overlayContainer !== observedOverlayContainer) {
      observedOverlayContainer = overlayContainer;
      observer.observe(overlayContainer, {
        attributes: true,
        attributeFilter: ["class"],
        childList: true,
        subtree: true,
      });
    }
    const customOverlays = root.querySelector("#overlays-vue");
    if (customOverlays && customOverlays !== observedCustomOverlays) {
      observedCustomOverlays = customOverlays;
      observer.observe(customOverlays, {
        attributes: true,
        attributeFilter: ["class"],
        childList: true,
        subtree: true,
      });
    }
    sync();
  };

  onMounted(() => {
    android = /Android/i.test(navigator.userAgent);
    if (!android) return;
    active = true;
    // Reload discards open UI. Remove a stale fallback entry rather than requiring
    // an extra Back press in the browser's session history.
    if (isGuardState(history.state)) {
      history.replaceState(previousHistoryState(history.state), "", location.href);
    }
    window.addEventListener("popstate", onPopState);
    observer = new MutationObserver(observeAppLayers);
    rootObserver = new MutationObserver(observeAppLayers);
    const root = document.getElementById("app");
    if (root) {
      rootObserver.observe(root, { childList: true });
      observeAppLayers();
    }
  });

  onUnmounted(() => {
    active = false;
    observer?.disconnect();
    rootObserver?.disconnect();
    observer = null;
    rootObserver = null;
    closeWatcher?.destroy();
    closeWatcher = null;
    window.removeEventListener("popstate", onPopState);
  });

  return sync;
}
