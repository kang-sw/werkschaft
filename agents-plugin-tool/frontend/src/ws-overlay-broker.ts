import { inOverlayDraft } from "./lib/overlay-mutations.ts";
import { getDocumentMutationHub } from "./lib/document-mutation-hub.ts";
import { OverlayRouter, descriptor, routeWindow, type Descriptor, type Hooks } from "./lib/overlay-protocol.ts";
import { present, expandFrame } from "./lib/overlay-presentation.ts";
import { openSourceDiagram } from "./lib/overlay-source.ts";
import { installMaximizeAdapter } from "./lib/overlay-maximize.ts";
export type OverlayBroker = ReturnType<typeof installOverlayBroker>;
declare global { interface Window { WsOverlayBroker?: OverlayBroker } }
export function installOverlayBroker(win: Window) {
  const frames = new Map<HTMLIFrameElement, { proxy: object | null; refresh: () => void }>();
  let active: ReturnType<OverlayRouter["request"]> | null = null;
  const router = new OverlayRouter({
    origin: win.location.origin, base: win.location.href, parent: win.parent === win ? null : win.parent,
    send(to, packet) { (to as Window).postMessage(packet, win.location.origin); },
    delay(fn) { return win.setTimeout(fn, routeWindow); },
    clear(timer) { win.clearTimeout(timer as number); },
    present(d, _child, closed) { return present(win, d, closed); },
    expand(child, closed) {
      const frame = [...frames.keys()].find(f => f.contentWindow === child || frames.get(f)?.proxy === child);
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
    const tracked = { proxy: frame.contentWindow ?? null, refresh: () => {} };
    tracked.refresh = () => {
      // A WindowProxy survives navigation; revoke every outstanding owner first.
      if (tracked.proxy) router.unregister(tracked.proxy);
      tracked.proxy = frame.contentWindow ?? null;
      if (tracked.proxy) router.children.add(tracked.proxy);
    };
    frames.set(frame, tracked);
    if (tracked.proxy) router.children.add(tracked.proxy);
    frame.addEventListener("load", tracked.refresh);
  }
  function unregisterFrame(frame: HTMLIFrameElement) {
    const tracked = frames.get(frame);
    if (!tracked) return;
    frame.removeEventListener("load", tracked.refresh); frames.delete(frame);
    if (tracked.proxy) router.unregister(tracked.proxy);
    const current = frame.contentWindow ?? null;
    if (current && current !== tracked.proxy) router.unregister(current);
  }
  function closeTop() {
    return router.closeTop();
  }
  // Known hosts opt in by iframe identity. Opaque doc frames are handled only by
  // viewer.js, which extracts authoritative srcdoc before creating a descriptor.
  const selector = "iframe.sframe, iframe.rsa-chat-frame, iframe.ws-cm-frame, iframe[data-ws-overlay-child]";
  const childless = /^(BR|BUTTON|INPUT|TEXTAREA)$/;
  const registerMatched = (frame: Element) => {
    if (!inOverlayDraft(frame)) registerFrame(frame as HTMLIFrameElement);
  };
  const discoverFrames = (root: Element) => {
    if (root.matches(selector)) registerMatched(root);
    if (childless.test(root.tagName)) return;
    root.querySelectorAll<HTMLIFrameElement>(selector).forEach(frame => registerMatched(frame));
  };
  const discoverInitialFrames = () => {
    for (const frame of Array.from(win.document.getElementsByTagName("iframe"))) {
      if (frame.matches(selector)) registerMatched(frame);
    }
  };
  getDocumentMutationHub(win).subscribe({
    root: win.document.documentElement,
    options: { childList: true, subtree: true },
    callback(records) {
      const doc = win.document;
      let removed = false;
      for (const record of records) {
        if (record.type !== "childList") continue;
        if (record.removedNodes.length) removed = true;
        for (const node of Array.from(record.addedNodes)) {
          if (node.nodeType !== 1) continue;
          const el = node as Element;
          if (record.target === doc.body) {
            // Direct-body wrappers are the cheap fallback for unregistered hosts.
            // SPAN wrappers may contain frames, matching the maximize prefilter's
            // childless exclusions without scanning board-region subtrees.
            discoverFrames(el);
          } else if (el.tagName === "IFRAME" && el.matches(selector)) {
            registerMatched(el);
          }
        }
      }
      // One pass per batch keeps registrations across same-task connected moves
      // and revokes cached proxies of frames that actually left the document.
      if (removed) for (const frame of Array.from(frames.keys())) if (!frame.isConnected) unregisterFrame(frame);
    },
  });
  discoverInitialFrames();
  const body = win.document.body;
  if (body) installMaximizeAdapter(win, request);
  else win.document.addEventListener("DOMContentLoaded", () => installMaximizeAdapter(win, request), { once: true });
  return { request, registerFrame, unregisterFrame, closeTop, openDiagram(frame: HTMLIFrameElement, message: Parameters<typeof openSourceDiagram>[2]) { return openSourceDiagram(win, frame, message, request); } };
}
if (typeof window !== "undefined" && !window.WsOverlayBroker) window.WsOverlayBroker = installOverlayBroker(window);
