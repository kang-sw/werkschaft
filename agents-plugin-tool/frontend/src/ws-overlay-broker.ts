import { inOverlayDraft, changedElements } from "./lib/overlay-mutations.ts";
import { getDocumentMutationHub } from "./lib/document-mutation-hub.ts";
import { OverlayRouter, descriptor, routeWindow, type Descriptor, type Hooks } from "./lib/overlay-protocol.ts";
import { present, expandFrame } from "./lib/overlay-presentation.ts";
import { openSourceDiagram } from "./lib/overlay-source.ts";
import { installMaximizeAdapter } from "./lib/overlay-maximize.ts";
export type OverlayBroker = ReturnType<typeof installOverlayBroker>;
declare global { interface Window { WsOverlayBroker?: OverlayBroker } }
export function installOverlayBroker(win: Window) {
  const frames = new Map<HTMLIFrameElement, () => void>();
  let active: ReturnType<OverlayRouter["request"]> | null = null;
  const router = new OverlayRouter({
    origin: win.location.origin, base: win.location.href, parent: win.parent === win ? null : win.parent,
    send(to, packet) { (to as Window).postMessage(packet, win.location.origin); },
    delay(fn) { return win.setTimeout(fn, routeWindow); },
    clear(timer) { win.clearTimeout(timer as number); },
    present(d, _child, closed) { return present(win, d, closed); },
    expand(child, closed) {
      const frame = [...frames.keys()].find(f => f.contentWindow === child);
      return frame ? expandFrame(frame, closed) : null;
    },
  });
  win.addEventListener("message", e => {
    // Compatibility receiver for old framed pages: old callers still get their ack.
    if (e.origin === win.location.origin && e.data?.wsImageViewer === "open" && router.children.has(e.source as object)) {
      const d = descriptor({ ...e.data.image, kind: "image" }, win.location.href);
      if (d) {
        request(d);
        (e.source as Window).postMessage({ wsImageViewer: "ack", requestId: e.data.requestId }, win.location.origin);
      }
      return;
    }
    router.receive(e.source, e.origin, e.data);
  });
  function request(d: Descriptor, hooks: Hooks = {}) {
    if (d.kind !== "frame-expand") active?.close();
    const focus = win.document.activeElement as HTMLElement | null;
    const handle = router.request(d, { ...hooks, closed() { if (d.kind !== "frame-expand") { active = null; focus?.focus({ preventScroll: true }); } hooks.closed?.(); } });
    if (d.kind !== "frame-expand") active = handle;
    return handle;
  }
  function registerFrame(frame: HTMLIFrameElement) {
    if (frames.has(frame)) return;
    const refresh = () => {
      // A WindowProxy survives navigation; revoke every outstanding owner first.
      if (frame.contentWindow) { router.unregister(frame.contentWindow); router.children.add(frame.contentWindow); }
    };
    frames.set(frame, refresh);
    if (frame.contentWindow) router.children.add(frame.contentWindow);
    frame.addEventListener("load", refresh);
  }
  function unregisterFrame(frame: HTMLIFrameElement) {
    const refresh = frames.get(frame);
    if (!refresh) return;
    frame.removeEventListener("load", refresh); frames.delete(frame);
    if (frame.contentWindow) router.unregister(frame.contentWindow);
  }
  function closeTop() {
    return router.closeTop();
  }
  // Known hosts opt in by iframe identity. Opaque doc frames are handled only by
  // viewer.js, which extracts authoritative srcdoc before creating a descriptor.
  const selector = "iframe.sframe, iframe.rsa-chat-frame, iframe.ws-cm-frame, iframe[data-ws-overlay-child]";
  const scan = () => {
    win.document.querySelectorAll<HTMLIFrameElement>(selector).forEach(registerFrame);
    for (const frame of frames.keys()) if (!frame.isConnected) unregisterFrame(frame);
  };
  getDocumentMutationHub(win).subscribe({
    root: win.document.documentElement,
    options: { childList: true, subtree: true },
    callback(records) {
      // Native typing mutates text and inline nodes, never frame ownership.
      if (records.some(record => record.type === "childList" && !inOverlayDraft(record.target) &&
        changedElements(record).some(el => !inOverlayDraft(el) &&
          (el.matches(selector) || !!el.querySelector(selector))))) scan();
    },
  });
  scan();
  if (win.document.body) installMaximizeAdapter(win, request);
  else win.document.addEventListener("DOMContentLoaded", () => installMaximizeAdapter(win, request), { once: true });
  return { request, registerFrame, unregisterFrame, closeTop, openDiagram(frame: HTMLIFrameElement, message: Parameters<typeof openSourceDiagram>[2]) { return openSourceDiagram(win, frame, message, request); } };
}
if (typeof window !== "undefined" && !window.WsOverlayBroker) window.WsOverlayBroker = installOverlayBroker(window);
