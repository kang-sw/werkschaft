import type { WsViewGlobal } from "./types.ts";

const viewNumbers = new WeakMap<Document, number>();

/** Reserve before parsing so even a failed mount owns its position in the frame. */
export function nextViewNumber(doc: Document): number {
  const view = (viewNumbers.get(doc) ?? 0) + 1;
  viewNumbers.set(doc, view);
  return view;
}

export function errorText(reason: unknown): string {
  const message = reason instanceof Error ? reason.message : reason;
  if (typeof message !== "string") return "unknown error";
  return message.slice(0, 240).split(/[\r\n\u0085\u2028\u2029]/, 1)[0]!.trim() || "unknown error";
}

/** One terminal diagnostic per mount, even if a bridge both reports and throws. */
export function renderErrorReporter(doc: Document, global: WsViewGlobal, view: number, chart?: number) {
  let reported = false;
  return (reason: unknown) => {
    if (reported) return;
    reported = true;
    reportRenderError(doc, global, view, reason, chart);
  };
}

// Only keyed frames have a dashboard recipient. The host supplies the entry and session.
function reportRenderError(doc: Document, global: WsViewGlobal, view: number, reason: unknown, chart?: number): void {
  try {
    const parent = global.parent;
    if (!parent || parent === global || !parent.postMessage) return;
    const meta = doc.querySelector<HTMLMetaElement>('meta[name="wb-doc-key"]');
    const docKey = meta?.content || meta?.getAttribute("content");
    if (!docKey) return;
    // JSON.parse can quote the input, and Vega-Lite can embed an entire spec.
    const message = errorText(reason);
    const error = message.startsWith("invalid JSON:") ? "invalid JSON"
      : message.split(/\{|\[|<ws:view\b|<v:chart\b/i, 1)[0]!.trim() || "render failed";
    const location = chart === undefined ? { kind: "view" } : { kind: "chart", chart };
    parent.postMessage({ wbDoc: "render-error", docKey, ...location, view, error }, "*");
  } catch { /* A detached or unavailable parent cannot receive feedback. */ }
}
