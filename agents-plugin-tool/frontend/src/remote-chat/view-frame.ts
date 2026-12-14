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
 * - far slots hold a placeholder sized to the last reported height and keep
 *   only scalar state (key, source, height), never a detached iframe;
 * - at most `maxLive` (default VIEW_FRAME_MAX_LIVE) frames are live at once.
 *   Eviction invariant: a frame parks the moment its slot is reported far, so
 *   every live frame is near and the cap never evicts a near (possibly
 *   visible) frame. Near slots past the cap wait in a FIFO pending queue as
 *   placeholders; whenever a live frame parks or its slot is released, the
 *   oldest pending near slot mounts. Within one IntersectionObserver batch,
 *   entering slots queue nearest-to-the-root first, so the visible ones win
 *   the free capacity on a jump or first paint;
 * - when the document carries the shared residency ledger
 *   (window.wsResidencyLedger, desktop drawer), every live frame is reported
 *   through `setFrameMounted` so it counts toward the composite frame budget;
 * - `slot(key, source)` returns the same element for the same key and source,
 *   so re-rendering a row never reloads its frame; a changed source replaces
 *   the slot;
 * - `release(key)`/`sweep()`/`destroy()` disconnect observers, drop listeners
 *   and forget remembered heights, keeping memory bounded.
 */
import { residencyLedgerFor } from "../lib/residency-ledger.ts";
import { VIEW_FRAME_CSS, VIEW_FRAME_RUNTIME } from "./view-frame-assets.ts";
import { applyViewFallbacks } from "./view-fallbacks.ts";

export type ViewTheme = "dark" | "light";

export const VIEW_FRAME_MIN_HEIGHT = 24;
export const VIEW_FRAME_MAX_HEIGHT = 6000;
/**
 * Live frame ceiling per timeline. Each frame is a separate JS realm that
 * parses and compiles the ~164 KB inlined ws-view runtime and stylesheet, so
 * the phone PWA keeps it at 4; the desktop drawer's frames also count toward
 * the shared ledger's composite frame limit.
 */
export const VIEW_FRAME_MAX_LIVE = 4;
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
  const theme: ViewTheme = options.theme === "light" ? "light" : "dark";
  const lang = options.lang && /^[A-Za-z-]{1,16}$/.test(options.lang) ? options.lang : "en";
  const inlined = inlinedAssets(options.assets || defaultViewFrameAssets);
  const json = JSON.stringify(applyViewFallbacks(source, lang))
    .replace(/</g, "\\u003c").replace(/\u2028/g, "\\u2028").replace(/\u2029/g, "\\u2029");
  return "<!doctype html><html lang=\"" + lang + "\" data-theme=\"" + theme + "\"><head><meta charset=\"utf-8\">" +
    "<meta http-equiv=\"Content-Security-Policy\" content=\"" + VIEW_FRAME_CSP + "\">" +
    "<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">" +
    "<style>" + inlined.css + "</style></head>" +
    "<body><div id=\"root\"></div><script type=\"application/json\" id=\"wsv-source\">" + json + "</script>" +
    "<script>" + inlined.runtime + "</script></body></html>";
}

/**
 * Neutralized asset text per (immutable) assets object, so the constant
 * ~164 KB bundle is regex-scanned once rather than on every mount.
 */
const inlinedCache = new WeakMap<ViewFrameAssets, ViewFrameAssets>();

function inlinedAssets(assets: ViewFrameAssets): ViewFrameAssets {
  let inlined = inlinedCache.get(assets);
  if (!inlined) {
    inlined = { css: neutralizeInline(assets.css + "\n" + VIEW_FRAME_BASE_CSS), runtime: neutralizeInline(assets.runtime) };
    inlinedCache.set(assets, inlined);
  }
  return inlined;
}

/** Content-Security-Policy of every frame document: no network, inline code only. */
export const VIEW_FRAME_CSP = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'";

/**
 * Frame-local tokens and compact layout. Appended after the ws-view stylesheet
 * so it wins on equal specificity; token blocks use `html:root[...]` so they
 * also beat ws-view.css's own palette defaults. Values follow the remote-chat
 * surface (site/remote/index.html, ui-styles.ts `.rc-root`).
 */
export const VIEW_FRAME_BASE_CSS = [
  "html:root[data-theme=dark]{color-scheme:dark;--wb-bg:#141518;--wb-card:#1e2024;--wb-muted:#2b2d32;--wb-fg:#e7e7e4;--wb-muted-fg:#a2a6ad;" +
    "--wb-primary:#7aa2ff;--wb-primary-fg:#0c1424;--wb-ok:#6cc39a;--wb-warn:#e0a36c;--wb-warn-ink:#e0a36c;--wb-fail:#f0797e;--wb-hot:#fb923c;" +
    "--wb-ph-think:#3d2f6b;--wb-ck-ok:#6cc39a;--wb-ck-no:#f0797e;" +
    "--wb-shadow:0 1px 2px rgb(0 0 0 / .5),0 2px 8px rgb(0 0 0 / .3);--wb-shadow-hi:0 2px 4px rgb(0 0 0 / .55),0 8px 22px rgb(0 0 0 / .4)}",
  "html:root[data-theme=light]{color-scheme:light;--wb-bg:#f3f3f0;--wb-card:#fff;--wb-muted:#e9e8e3;--wb-fg:#1b1d21;--wb-muted-fg:#5f646b;" +
    "--wb-primary:#2b62d9;--wb-primary-fg:#fff;--wb-ok:#1d7348;--wb-warn:#c27a00;--wb-warn-ink:#a35f00;--wb-fail:#c0262d;--wb-hot:#d95d16;" +
    "--wb-ph-think:#6a4fc4;--wb-ck-ok:#1d7348;--wb-ck-no:#c0262d;" +
    "--wb-shadow:0 1px 2px rgb(0 0 0 / .14),0 2px 6px rgb(0 0 0 / .06);--wb-shadow-hi:0 2px 4px rgb(0 0 0 / .14),0 8px 20px rgb(0 0 0 / .09)}",
  "html:root{--wb-line:color-mix(in srgb,var(--wb-fg) 14%,transparent);--wb-wash:color-mix(in srgb,var(--wb-fg) 6%,transparent);--wb-radius:12px;" +
    "--wb-sans:system-ui,-apple-system,\"Segoe UI\",Roboto,\"Noto Sans KR\",sans-serif;--wb-mono:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}",
  "html,body{margin:0;background:transparent;overflow:hidden}",
  "body{color:var(--wb-fg);font:12.5px/1.55 var(--wb-sans);-webkit-text-size-adjust:100%}",
  "#root{padding:2px 4px 8px}",
  ".wsv-view{font-size:12.5px;gap:10px}",
  ".wsv-view details{margin:0;border-radius:var(--wb-radius);background:var(--wb-card);box-shadow:var(--wb-shadow);overflow:hidden}",
  ".wsv-view summary{padding:10px 12px;cursor:pointer;font-weight:600;overflow-wrap:anywhere}",
  ".wsv-view summary .wsv-badge{margin-left:4px;vertical-align:1px}",
  ".wsv-view details>p{padding:0 12px 10px;font-size:11.5px}",
  ".wsv-view details>pre{margin:0 12px 12px;padding:8px 10px;border-radius:8px;background:var(--wb-muted);font:10.5px/1.5 var(--wb-mono);overflow-x:auto;white-space:pre}",
  ".wsv-view code{padding:1px 5px}",
  ".wsv-view pre>code{padding:0;background:none;font-size:inherit;border-radius:0}",
  ".wsv-kv:not(.wsv-kv-block) .wsv-kv-k{flex:0 1 auto;max-width:min(48%,16rem)}",
  ".wsv-kv:not(.wsv-kv-block) .wsv-kv-v{flex:0 1 auto;min-width:0;margin-left:auto}",
  // ws-view.css lays card bodies and step prose out as flex columns, which
  // splits mixed inline prose (text, term pills, badges) into stacked rows.
  // Bodies holding only inline content flow as ordinary text in chat frames.
  ".wsv-view :is(.wsv-card-body,.wsv-beat-prose-box):not(:has(>:is(div,section,article,header,p,ul,ol,pre,table,details,figure,blockquote,h1,h2,h3,h4))){display:block}",
  ".wsv-view :is(.wsv-card-body,.wsv-beat-prose-box)>.wsv-badge{display:inline-flex;align-self:flex-start;vertical-align:1px}",
  ".wsv-view :is(.wsv-card-body,.wsv-beat-prose-box)>code{overflow-wrap:anywhere}",
  // Metric tiles stay side by side on a phone-width frame instead of the
  // whiteboard's one-per-row collapse; their value rows already wrap.
  "@container wsv (min-width:280px){.wsv-view .wsv-grid-3:not(:has(>:not(.wsv-metric))){grid-template-columns:repeat(3,minmax(0,1fr));gap:8px}" +
    ".wsv-view .wsv-grid:not(:has(>:not(.wsv-metric)))>.wsv-metric{padding:10px 10px 9px}}",
  "@container wsv (min-width:280px) and (max-width:440px){.wsv-view .wsv-grid-4:not(:has(>:not(.wsv-metric))){grid-template-columns:repeat(2,minmax(0,1fr));gap:8px}}",
].join("\n");

/**
 * Inlined code must not end its element or open an HTML comment early.
 * `<\x21--` is only a valid rewrite inside JS strings and regex literals; CSS
 * has no such escape, so stylesheet safety relies on build.mjs rejecting `<!--`
 * in the inlined assets, and this pass is a backstop for the runtime script.
 */
function neutralizeInline(text: string): string {
  return text.replace(/<\/(script|style)/gi, "<\\/$1").replace(/<!--/g, "<\\x21--");
}

export interface ViewFrameHostOptions {
  /** Scroll container used as the IntersectionObserver root (the timeline). */
  root?: HTMLElement | null;
  maxLive?: number;
  rootMargin?: string;
  assets?: ViewFrameAssets;
  /** Frame document language (the chat UI locale); defaults to the host document's lang, else "en". */
  lang?: string;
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

interface SlotRecord {
  key: string;
  source: string;
  el: HTMLElement;
  frame: HTMLIFrameElement | null;
  /** Last height the frame reported (clamped), or the default before any report. */
  height: number;
  /** Whether the slot is currently within the near zone (IntersectionObserver, or always without it). */
  near: boolean;
}

/** Height of a frame that has not reported yet. */
const VIEW_FRAME_DEFAULT_HEIGHT = 120;

type HostWindow = Window & {
  IntersectionObserver?: typeof IntersectionObserver;
  MutationObserver?: typeof MutationObserver;
};

let hostSeq = 0;

/** Distance in px between an entry's target and its root bounds (0 when overlapping or unknown). */
function rootDistance(entry: IntersectionObserverEntry): number {
  const rect = entry.boundingClientRect;
  const root = entry.rootBounds;
  if (!rect || !root) return 0;
  return Math.max(0, root.top - rect.bottom, rect.top - root.bottom);
}

export function createViewFrameHost(doc: Document, options: ViewFrameHostOptions = {}): ViewFrameHost {
  const win = doc.defaultView as HostWindow | null;
  const maxLive = Math.max(1, options.maxLive ?? VIEW_FRAME_MAX_LIVE);
  const assets = options.assets || defaultViewFrameAssets;
  const ledger = residencyLedgerFor(win);
  const ledgerPrefix = "rc-view#" + (++hostSeq) + ":";
  const slots = new Map<string, SlotRecord>();
  const byElement = new Map<Element, SlotRecord>();
  const live = new Set<SlotRecord>();
  /** Near slots without a frame because the cap is full, oldest first. */
  const pending = new Set<SlotRecord>();
  let destroyed = false;

  function currentTheme(): ViewTheme { return doc.documentElement.dataset.theme === "light" ? "light" : "dark"; }
  function frameLang(): string { return options.lang || doc.documentElement.lang || "en"; }
  let theme = currentTheme();

  function post(rec: SlotRecord, message: unknown): void {
    const target = rec.frame && rec.frame.contentWindow;
    // The frame's origin is opaque, so "*" is the only target that reaches it; payloads carry no secrets.
    if (target) target.postMessage(message, "*");
  }

  /** Replaces a live frame with its sized placeholder; returns whether capacity was freed. */
  function park(rec: SlotRecord): boolean {
    rec.el.style.height = rec.height + "px";
    if (!rec.frame) return false;
    const frame = rec.frame;
    rec.frame = null;
    live.delete(rec);
    frame.remove();
    if (ledger) ledger.setFrameMounted(ledgerPrefix + rec.key, false);
    return true;
  }

  /** Mounts waiting near slots, oldest first, while capacity remains. */
  function fill(): void {
    for (const next of pending) {
      if (destroyed || live.size >= maxLive) return;
      pending.delete(next);
      mount(next);
    }
  }

  /** A near slot mounts if the cap allows, else waits; live frames are never evicted for it. */
  function place(rec: SlotRecord): void {
    if (destroyed || !rec.near || rec.frame || pending.has(rec)) return;
    if (live.size < maxLive) mount(rec);
    else pending.add(rec);
  }

  function mount(rec: SlotRecord): void {
    if (destroyed || rec.frame) return;
    const frame = doc.createElement("iframe");
    frame.className = "rc-view-frame";
    frame.setAttribute("sandbox", "allow-scripts");
    frame.setAttribute("referrerpolicy", "no-referrer");
    frame.setAttribute("title", "ws:view");
    frame.style.height = rec.height + "px";
    frame.addEventListener("load", function () {
      if (rec.frame !== frame) return;
      post(rec, { wbDoc: "theme", theme });
      post(rec, { wbDoc: "size" });
    });
    frame.srcdoc = buildViewSrcdoc(rec.source, { theme, lang: frameLang(), assets });
    rec.frame = frame;
    live.add(rec);
    if (ledger) ledger.setFrameMounted(ledgerPrefix + rec.key, true);
    rec.el.style.removeProperty("height");
    rec.el.appendChild(frame);
  }

  const IO = win && win.IntersectionObserver;
  const intersection = IO ? new IO(function (entries) {
    // Park every leaving slot first (none of them may be remounted by this batch),
    // hand freed capacity to the oldest waiting slots, then queue entering slots
    // nearest-to-the-root first.
    const entering: Array<{ rec: SlotRecord; distance: number }> = [];
    const leaving: SlotRecord[] = [];
    for (const entry of entries) {
      const rec = byElement.get(entry.target);
      if (!rec) continue;
      if (entry.isIntersecting) {
        entering.push({ rec, distance: rootDistance(entry) });
      } else {
        rec.near = false;
        pending.delete(rec);
        leaving.push(rec);
      }
    }
    let freed = false;
    for (const rec of leaving) if (park(rec)) freed = true;
    if (freed) fill();
    if (entering.length > 1) entering.sort((a, b) => a.distance - b.distance);
    for (const { rec } of entering) {
      rec.near = true;
      place(rec);
    }
  }, { root: options.root || null, rootMargin: options.rootMargin || VIEW_FRAME_ROOT_MARGIN }) : null;

  const MO = win && win.MutationObserver;
  const themeWatch = MO ? new MO(function () {
    const next = currentTheme();
    if (next === theme) return;
    theme = next;
    for (const rec of live) post(rec, { wbDoc: "theme", theme });
  }) : null;
  if (themeWatch) themeWatch.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-theme"] });

  function onMessage(event: MessageEvent): void {
    if (event.origin !== "null" || !event.source) return;
    const data = event.data as { wbDoc?: unknown; height?: unknown } | null;
    if (!data || typeof data !== "object" || data.wbDoc !== "height") return;
    const raw = data.height;
    if (typeof raw !== "number" || !Number.isFinite(raw)) return;
    for (const rec of live) {
      if (!rec.frame || rec.frame.contentWindow !== event.source) continue;
      const height = Math.min(VIEW_FRAME_MAX_HEIGHT, Math.max(VIEW_FRAME_MIN_HEIGHT, Math.ceil(raw)));
      if (height !== rec.height) {
        rec.height = height;
        rec.frame.style.height = height + "px";
      }
      return;
    }
  }
  if (win) win.addEventListener("message", onMessage);

  function forget(rec: SlotRecord): void {
    if (intersection) intersection.unobserve(rec.el);
    pending.delete(rec);
    const freed = park(rec);
    rec.el.style.removeProperty("height");
    slots.delete(rec.key);
    byElement.delete(rec.el);
    if (freed) fill();
  }

  return {
    slot(key, source) {
      const existing = slots.get(key);
      if (existing && existing.source === source && !destroyed) return existing.el;
      if (existing) forget(existing);
      const el = doc.createElement("div");
      el.className = "rc-view-slot";
      const rec: SlotRecord = { key, source, el, frame: null, height: VIEW_FRAME_DEFAULT_HEIGHT, near: false };
      el.style.height = rec.height + "px";
      if (destroyed) return el;
      slots.set(key, rec);
      byElement.set(el, rec);
      if (intersection) intersection.observe(el);
      else {
        rec.near = true;
        place(rec);
      }
      return el;
    },
    release(key) {
      const rec = slots.get(key);
      if (rec) forget(rec);
    },
    sweep() {
      for (const rec of [...slots.values()]) if (!rec.el.isConnected) forget(rec);
    },
    liveCount() { return live.size; },
    destroy() {
      if (destroyed) return;
      destroyed = true;
      pending.clear();
      for (const rec of [...slots.values()]) forget(rec);
      if (intersection) intersection.disconnect();
      if (themeWatch) themeWatch.disconnect();
      if (win) win.removeEventListener("message", onMessage);
    },
  };
}
