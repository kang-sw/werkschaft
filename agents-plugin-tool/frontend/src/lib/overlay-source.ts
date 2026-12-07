import { descriptor, type Descriptor, type Hooks, type OverlayRouter } from "./overlay-protocol.ts";
type Handle = ReturnType<OverlayRouter["request"]>;
export function openSourceDiagram(win: Window, frame: HTMLIFrameElement, message: { snapshot?: unknown; requestId?: number; docKey?: string },
  request: (d: Descriptor, hooks: Hooks) => Handle) {
  if (!frame.matches("iframe.doc-frame") || !frame.hasAttribute("sandbox") || !Number.isInteger(message.requestId) ||
      message.docKey !== frame.getAttribute("data-doc-key")) return null;
  const make = (f: HTMLIFrameElement) => descriptor({ kind: "diagram", srcdoc: f.getAttribute("srcdoc"), docKey: f.getAttribute("data-doc-key"), baseURL: win.document.baseURI, snapshot: message.snapshot }, win.location.href);
  const initial = make(frame);
  if (!initial) return null;
  let source = frame, requestId = message.requestId;
  const panel = frame.closest("details.entry-panel"), topic = frame.closest("section.topic"), entry = frame.closest("[data-panel]");
  const key = panel?.getAttribute("data-key") || "";
  const cardBody = frame.closest('.bcard[data-kind="panel"] .doc-body.panel-card-doc');
  const identity = cardBody ? { card: cardBody.closest(".bcard")!.getAttribute("data-card"),
    index: [...cardBody.querySelectorAll("iframe.doc-frame")].indexOf(frame) } : panel && topic && entry ? { topic: topic.getAttribute("data-topic"), panel: entry.getAttribute("data-panel"),
    history: key.endsWith(":history") ? key : null, index: [...panel.querySelectorAll("iframe.doc-frame")].indexOf(frame) } : null;
  const release = (refocus: boolean) => {
    if (source.isConnected) {
      if (refocus) source.focus({ preventScroll: true });
      source.contentWindow?.postMessage({ wbDoc: "diagram-closed", docKey: source.getAttribute("data-doc-key"), requestId, refocus }, "*");
    }
  };
  let handle: Handle, active = true;
  let last = source.getAttribute("srcdoc");
  const observer = new MutationObserver(() => {
    const current = source.closest("details.entry-panel");
    if (source.isConnected && (!identity || "card" in identity || identity.history || current && !current.getAttribute("data-key")?.endsWith(":history"))) {
      if (last !== source.getAttribute("srcdoc")) {
        const next = make(source); if (next) { last = source.getAttribute("srcdoc"); handle.replace(next); }
      }
      return;
    }
    let replacement: HTMLIFrameElement | undefined;
    if (identity && "card" in identity) {
      const card = [...win.document.querySelectorAll('.bcard[data-kind="panel"]')].find(c => c.getAttribute("data-card") === identity.card);
      if (!card || card.querySelector(".panel-card-empty")) { handle.close(); return; }
      replacement = card.querySelectorAll<HTMLIFrameElement>(".doc-body.panel-card-doc iframe.doc-frame")[identity.index];
      // Body mounting may finish in a later mutation delivery.
      if (!replacement) return;
    } else if (identity) for (const sec of win.document.querySelectorAll("section.topic")) {
      if (sec.getAttribute("data-topic") !== identity.topic) continue;
      for (const p of sec.querySelectorAll("details.entry-panel")) {
        const k = p.getAttribute("data-key") || "";
        if (p.closest("[data-panel]")?.getAttribute("data-panel") !== identity.panel ||
          (identity.history ? k !== identity.history : k.endsWith(":history"))) continue;
        replacement = p.querySelectorAll<HTMLIFrameElement>("iframe.doc-frame")[identity.index];
        if (replacement) break;
      }
    }
    if (!replacement) { handle.close(); return; }
    release(false); source = replacement; requestId = undefined; last = source.getAttribute("srcdoc");
    const next = make(source); if (next) handle.replace(next); else handle.close();
  });
  // Construction is synchronous, so no observer callback can precede handle.
  handle = request(initial, { closed() { active = false; observer.disconnect(); release(true); } });
  observer.observe(win.document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ["srcdoc"] });
  return { ...handle, source: () => active ? source : null };
}
