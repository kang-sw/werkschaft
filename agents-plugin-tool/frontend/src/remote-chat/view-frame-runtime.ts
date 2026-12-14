/**
 * Classic-script runtime inside a sandboxed remote-chat <ws:view> frame
 * (see view-frame.ts for the security and bridge contract).
 *
 * build.mjs bundles this file as an IIFE and inlines it into every frame
 * srcdoc through view-frame-assets.ts; it is not a dashboard entry. It reads
 * the (already fallback-rewritten) DSL from the JSON script `#wsv-source`,
 * compiles it with the shared ws-view compiler into `#root`, and speaks the
 * existing `wbDoc` protocol with the parent: `height` out, `theme` and `size`
 * in. Mermaid and KaTeX are never loaded here; the compiler's optional hooks
 * stay inert when `window.mermaid` / `window.WsMath` are absent.
 */
import { createView } from "../ws-view/compiler.ts";

export interface ViewFrameRuntimeWindow {
  parent: { postMessage(message: unknown, targetOrigin: string): void };
  addEventListener(type: "message", listener: (event: MessageEvent) => void): void;
  ResizeObserver?: typeof ResizeObserver;
}

/** Mounts the embedded view into `#root` and starts the height/theme bridge. */
export function startViewFrame(win: ViewFrameRuntimeWindow, doc: Document): void {
  const root = doc.getElementById("root");
  const sourceEl = doc.getElementById("wsv-source");
  if (!root) return;
  let lastPosted = -1;
  let measured = -1;
  function post(height: number, force: boolean): void {
    if (!(height >= 0)) return;
    const next = Math.ceil(height);
    if (!force && next === lastPosted) return;
    lastPosted = next;
    win.parent.postMessage({ wbDoc: "height", height: next }, "*");
  }

  let dsl = "";
  try {
    const parsed: unknown = JSON.parse(sourceEl?.textContent || "\"\"");
    if (typeof parsed === "string") dsl = parsed;
  } catch { dsl = ""; }
  try {
    if (dsl) createView(dsl, root);
  } catch {
    root.textContent = "";
  }

  if (win.ResizeObserver) {
    new win.ResizeObserver(function (entries) {
      const entry = entries[entries.length - 1];
      if (!entry) return;
      const box = entry.borderBoxSize && entry.borderBoxSize[0];
      // #root's padding is part of the frame height; contentRect excludes it.
      measured = box ? box.blockSize : entry.contentRect.height + 10;
      post(measured, false);
    }).observe(root);
  }

  // <details> toggles change height; ResizeObserver reports the new size, and
  // a forced re-post covers hosts that dropped an earlier report.
  doc.addEventListener("toggle", function () { if (measured >= 0) post(measured, true); }, true);

  win.addEventListener("message", function (event) {
    if (event.source !== (win.parent as unknown)) return;
    const data = event.data as { wbDoc?: unknown; theme?: unknown } | null;
    if (!data || typeof data !== "object") return;
    if (data.wbDoc === "theme") {
      doc.documentElement.setAttribute("data-theme", data.theme === "light" ? "light" : "dark");
    } else if (data.wbDoc === "size") {
      if (measured >= 0) post(measured, true);
    }
  });
}

if (typeof window !== "undefined" && typeof document !== "undefined" && document.getElementById("wsv-source")) {
  startViewFrame(window as unknown as ViewFrameRuntimeWindow, document);
}
