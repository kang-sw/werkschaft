/**
 * Sandboxed <ws:view> frames for the remote-chat timeline (PWA and desktop
 * drawer share this module).
 *
 * Security contract (ticket 261214-feat-remote-chat-pwa-readability-and-ws-view):
 * - Every frame is `<iframe sandbox="allow-scripts" srcdoc=...>`; never
 *   `allow-same-origin`, so the frame runs in an opaque origin.
 * - The srcdoc carries `<meta http-equiv="Content-Security-Policy">` with
 *   `default-src 'none'`, inline script/style only and `img-src data:`, so no
 *   external fetch is possible even if sanitization misses something.
 * - Agent markup is compiled and sanitized inside the frame by the shared
 *   ws-view compiler (frontend/src/ws-view/compiler.ts, sanitize.ts); the host
 *   embeds it as JSON text with `<` escaped, never as live markup.
 * - Inlined script/style text must not contain `</script`, `</style` or `<!--`.
 *
 * Bridge contract: the existing `wbDoc` postMessage protocol
 * (internal/wswhiteboard/assets/doc-frame.js), no new message shapes:
 * - frame -> host `{wbDoc: "height", height}` whenever #root's height changes;
 * - host -> frame `{wbDoc: "theme", theme: "dark" | "light"}` on load and on
 *   every host theme change (documentElement data-theme);
 * - host -> frame `{wbDoc: "size"}` on load (startup handshake); the frame
 *   re-reports its height.
 * The host accepts a height only when `event.source` is the live frame's
 * contentWindow, `event.origin === "null"`, and the value is a finite number;
 * it clamps to [VIEW_FRAME_MIN_HEIGHT, VIEW_FRAME_MAX_HEIGHT].
 *
 * Layout contract: the frame's #root has `padding: 2px 4px 8px` and
 * `.rc-view-frame` compensates with `width: calc(100% + 8px);
 * margin: -2px -4px -8px`, so 8px card shadows are never clipped.
 *
 * Residency contract (frontend-authoring.md §4):
 * - a slot mounts its live iframe only near the viewport (IntersectionObserver
 *   with VIEW_FRAME_ROOT_MARGIN; without IntersectionObserver every slot is
 *   considered near);
 * - far slots hold a placeholder sized to the last reported height;
 * - at most `maxLive` (default VIEW_FRAME_MAX_LIVE) frames are live at once;
 *   past the cap the least recently near frame is parked first;
 * - `slot(key, source)` returns the same element for the same key and source,
 *   so re-rendering a row never reloads its frame; a changed source replaces
 *   the slot;
 * - `release(key)`/`sweep()`/`destroy()` disconnect observers, drop listeners
 *   and forget remembered heights, keeping memory bounded.
 */
import { VIEW_FRAME_CSS, VIEW_FRAME_RUNTIME } from "./view-frame-assets.ts";

export type ViewTheme = "dark" | "light";

export const VIEW_FRAME_MIN_HEIGHT = 24;
export const VIEW_FRAME_MAX_HEIGHT = 6000;
export const VIEW_FRAME_MAX_LIVE = 6;
export const VIEW_FRAME_ROOT_MARGIN = "800px 0px";

/** Script and stylesheet text inlined into every frame document. */
export interface ViewFrameAssets { runtime: string; css: string }

export const defaultViewFrameAssets: ViewFrameAssets = { runtime: VIEW_FRAME_RUNTIME, css: VIEW_FRAME_CSS };

export interface ViewSrcdocOptions {
  theme: ViewTheme;
  /** Document language for ws-view's built-in strings; defaults to "en". */
  lang?: string;
  assets?: ViewFrameAssets;
}

/**
 * Returns the complete srcdoc HTML for one <ws:view> source (the exact text
 * from `<ws:view` through `</ws:view>`). Mermaid and KaTeX constructs are
 * rewritten to their Phase 1 code/text fallbacks before embedding.
 */
export function buildViewSrcdoc(source: string, options: ViewSrcdocOptions): string {
  // Spine placeholder: the implementation leaf replaces this body.
  void source; void options;
  return "";
}

export interface ViewFrameHostOptions {
  /** Scroll container used as the IntersectionObserver root (the timeline). */
  root?: HTMLElement | null;
  maxLive?: number;
  rootMargin?: string;
  assets?: ViewFrameAssets;
}

export interface ViewFrameHost {
  /**
   * Returns the stable `.rc-view-slot` element for this key (callers use
   * `${event_id}:${partIndex}`) and source. The caller places it in the row;
   * the host owns its children (live iframe or placeholder).
   */
  slot(key: string, source: string): HTMLElement;
  /** Forgets one slot (row removed). */
  release(key: string): void;
  /** Releases every slot no longer connected to the document. */
  sweep(): void;
  /** Number of currently live iframes (tests and diagnostics). */
  liveCount(): number;
  destroy(): void;
}

export function createViewFrameHost(doc: Document, options: ViewFrameHostOptions = {}): ViewFrameHost {
  // Spine placeholder: the implementation leaf replaces this body.
  void options;
  const slots = new Map<string, HTMLElement>();
  return {
    slot(key) {
      let node = slots.get(key);
      if (!node) { node = doc.createElement("div"); node.className = "rc-view-slot"; slots.set(key, node); }
      return node;
    },
    release(key) { slots.delete(key); },
    sweep() { for (const [key, node] of slots) if (!node.isConnected) slots.delete(key); },
    liveCount() { return 0; },
    destroy() { slots.clear(); },
  };
}
