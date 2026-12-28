import {
  MIN_SELECTION, adjustRect, captureScale, imageContentRect, intersectRect, intrinsicCrop, outwardInt, rectFromPoints,
} from "../preview-region-capture.ts";
import type { Handle, Rect, Size } from "../preview-region-capture.ts";
import { createAnnotationOverlay } from "./capture-annotation-ui.ts";
import type { AnnotationLayoutSnapshot } from "./capture-annotation-ui.ts";
import { regionContext } from "./capture-context.ts";
import { projectCaptureContext, captureLineageState } from "./capture-projection.ts";
import type { CaptureProjection } from "./capture-projection.ts";
import type { CaptureContext, CaptureLineageState, CopyMode } from "./window-capture-contract.ts";
import { copyButton, copyCapture, copyDoneKey, copyKeyBlocked, copyKeyMode, encodeCrop } from "./window-camera-copy.ts";
import { CAPTURE_IMAGE_MAX_BYTES, newCaptureId } from "./window-camera.ts";
import type { FrozenDelivery, Translate } from "./window-camera.ts";

// --- shell overlay ----------------------------------------------------------

export type CaptureSpec = {
  card: "window"; rect: Rect; image: Blob; raster: "ok"; lineage: null; lineageState: CaptureLineageState; note: string;
  context: CaptureContext; projection: CaptureProjection | null;
};
// A timeout leaves delivery uncertain. Retry the same immutable request until
// a definitive reply, a changed Apply, or teardown of the pinned review.
export type CameraApply = { captureId: string; requestId: string; spec: CaptureSpec };
export type CameraReply = { ok: boolean; reason?: string };
export type CameraReviewHost = {
  attach(request: CameraApply, signal: AbortSignal, sendAndSteer: boolean): Promise<CameraReply>;
};
export const CAMERA_ACK_TIMEOUT_MS = 4000;
export type FrozenOverlayOptions = {
  doc: Document;
  frozen: FrozenDelivery;
  recipient: string;
  host: CameraReviewHost;
  t: Translate;
  toast(text: string, kind?: "info" | "warn"): void;
  onClose(reason: string): void;
};
// copy is the review's clipboard entry point (host relay and buttons); it is
// a silent no-op without a copy bridge or while the overlay is busy.
export type FrozenOverlay = { close(reason: string): void; layer: HTMLDialogElement; copy?(mode: CopyMode): void };
type Result = { rect: Rect; crop: Rect; image: Blob; context: CaptureContext; density: { sx: number; sy: number } };

const HANDLES: Handle[] = ["nw", "n", "ne", "e", "se", "s", "sw", "w"];

function isFallbackFocus(doc: Document, el: Element | null): boolean {
  return !el || el === doc.body || el === doc.documentElement;
}

function isLiveFocusTarget(doc: Document, el: Element | null, allowBody = false): el is HTMLElement {
  if (!el || (!allowBody && isFallbackFocus(doc, el))) return false;
  if (!el.isConnected || el.ownerDocument !== doc) return false;
  if (el.matches(":disabled") || el.closest("[hidden], [inert], dialog:not([open])")) return false;
  return typeof (el as Partial<HTMLElement>).focus === "function";
}

// openFrozenOverlay draws the frozen generation fitted (contain) over the
// whole shell viewport and runs the region/annotation interaction model on it:
// draw, annotate, adjust (move/resize), full-window capture, and instant attach.
export function openFrozenOverlay(o: FrozenOverlayOptions): FrozenOverlay {
  const { doc, frozen, t, host } = o;
  const view = doc.defaultView || window;
  const mk = <K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text?: string): HTMLElementTagNameMap[K] => {
    const el = doc.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined) el.textContent = text;
    return el;
  };
  const opener = !isFallbackFocus(doc, doc.activeElement) ? doc.activeElement : null;
  const openerFrame = opener?.tagName === "IFRAME" ? opener as HTMLIFrameElement : null;
  let innerWin: Window | null = null;
  let innerDoc: Document | null = null;
  let innerFocus: HTMLElement | null = null;
  // Native dialog focus restoration stops at an iframe boundary, and Chromium
  // can leave doc.activeElement on body after closing over an editable child.
  if (openerFrame) {
    try {
      innerWin = openerFrame.contentWindow;
      innerDoc = openerFrame.contentDocument;
      const rawInner = innerDoc?.activeElement ?? null;
      if (innerDoc && rawInner && (
        !isFallbackFocus(innerDoc, rawInner) ||
        (rawInner as Partial<HTMLElement>).isContentEditable ||
        rawInner.hasAttribute("tabindex")
      )) {
        innerFocus = rawInner as HTMLElement;
      }
    } catch {
      innerWin = null;
      innerDoc = null;
      innerFocus = null;
    }
  }
  const layer = mk("dialog", "pv-rc-layer wcam-layer");
  layer.setAttribute("data-wcam-layer", "");
  layer.setAttribute("data-bpc-exempt", "");
  layer.autofocus = true;
  layer.setAttribute("aria-label", t("js.camera.overlay.label"));
  const img = mk("img", "wcam-img");
  img.alt = "";
  img.draggable = false;
  const box = mk("div", "pv-rc-box"), dims = mk("div", "pv-rc-dims");
  box.hidden = true;
  box.appendChild(dims);
  HANDLES.forEach((h) => {
    const el = mk("span", "pv-rc-handle h-" + h);
    el.setAttribute("data-handle", h);
    el.setAttribute("aria-hidden", "true");
    box.appendChild(el);
  });
  const grip = mk("span", "pv-rc-grip");
  grip.setAttribute("data-handle", "move");
  grip.title = t("js.camera.overlay.move");
  grip.appendChild(mk("span", "pv-rc-grip-dots"));
  box.appendChild(grip);
  const hint = mk("div", "pv-rc-hint");
  const dot = mk("span", "pv-rc-hint-dot");
  dot.setAttribute("aria-hidden", "true");
  hint.appendChild(dot);
  hint.appendChild(mk("span", "pv-rc-hint-txt", t("js.camera.overlay.hint")));
  hint.setAttribute("role", "status");
  const bar = mk("div", "wcam-bar");
  bar.appendChild(mk("span", "wcam-src", frozen.label || t(frozen.source === "main" ? "js.camera.source.main" : "js.camera.source.secondary")));
  const full = mk("button", "wcam-full", t("js.camera.overlay.full"));
  full.type = "button";
  full.disabled = true;
  const copier = frozen.copy;
  const copyBtns = copier ? (["bundle", "image-only"] as const).map((m) => bar.appendChild(copyButton(doc, t, m, copier.mac))) : [];
  bar.appendChild(full);
  const lock = (on: boolean): void => { full.disabled = on; copyBtns.forEach((b) => { b.disabled = on; }); };
  const x = mk("button", "wcam-x");
  x.type = "button";
  x.title = t("js.camera.overlay.close");
  x.setAttribute("aria-label", t("js.camera.overlay.close"));
  x.innerHTML = '<svg viewBox="0 0 10 10" aria-hidden="true"><path d="M1.5 1.5l7 7M8.5 1.5l-7 7"/></svg>';
  bar.appendChild(x);
  const feedback = mk("div", "wcam-feedback");
  feedback.setAttribute("role", "alert");
  feedback.setAttribute("aria-live", "assertive");
  layer.append(img, box, hint, bar, feedback);
  let fullSelected = false;
  const readLayout = (): AnnotationLayoutSnapshot => ({
    layerSize: { width: view.innerWidth, height: view.innerHeight },
    layerOrigin: { x: 0, y: 0 },
    layerScale: 1,
    selectionClient: selClient(),
    contentClient: ready ? content : null,
    sourceSize: ready ? natural : null,
    dpr: view.devicePixelRatio || 1,
    topSafe: 44,
  });
  const annotate = createAnnotationOverlay({
    doc,
    layer,
    t,
    readLayout,
    isNoteOpen: () => false,
    isHostDragging: () => !!drag,
    nextLabel: t("js.camera.note.attach"),
    nextTitle: t("js.camera.annotate.attach.title"),
    onNext: () => completeCapture(),
    onCancel: () => close("cancel"),
    onMutate: () => invalidate(),
  });

  let closed = false, ready = false, frame = 0;
  let natural: Size = { width: 0, height: 0 };
  let content: Rect = { x: 0, y: 0, width: 0, height: 0 };
  // The selection lives in PNG pixels, so a frame resize only re-fits it.
  let sel: Rect | null = null;
  let drag: { id: number; handle: Handle | null; x0: number; y0: number; orig: Rect | null; moved: boolean } | null = null;
  let pointer: { id: number; x: number; y: number } | null = null;
  // result is current only while resultAt === resultSeq: any move, resize,
  // redraw or annotation mutation bumps resultSeq, so Apply never sends a stale crop.
  let result: Result | null = null, resultAt = -1, resultSeq = 0, pending: Promise<void> | null = null, invalid = false;
  // An Apply that arrives mid-drag waits for the drag's own crop.
  let applyAfterDrag: (() => void) | null = null;
  let retry: CameraApply | null = null, sending: AbortController | null = null, copying = false;
  const pngURL = URL.createObjectURL(frozen.png);
  const cleanups: (() => void)[] = [];
  const listen = (target: EventTarget, type: string, fn: (e: Event) => void, opts?: AddEventListenerOptions | boolean): void => {
    target.addEventListener(type, fn as EventListener, opts);
    cleanups.push(() => target.removeEventListener(type, fn as EventListener, opts));
  };

  function fit(): void {
    content = imageContentRect({ x: 0, y: 0, width: view.innerWidth, height: view.innerHeight }, natural, "contain");
  }
  function toClient(r: Rect): Rect {
    const kx = content.width / natural.width, ky = content.height / natural.height;
    return { x: content.x + r.x * kx, y: content.y + r.y * ky, width: r.width * kx, height: r.height * ky };
  }
  function toNatural(r: Rect): Rect {
    const kx = natural.width / content.width, ky = natural.height / content.height;
    return { x: (r.x - content.x) * kx, y: (r.y - content.y) * ky, width: r.width * kx, height: r.height * ky };
  }
  function selClient(): Rect | null { return sel && ready ? toClient(sel) : null; }
  // cssRect maps a PNG-pixel crop to the frozen window's CSS px (the
  // viewport the host reported), the rect a capture records.
  function cssRect(crop: Rect): Rect {
    const k = captureScale(frozen.viewport, natural);
    return { x: crop.x / k.sx, y: crop.y / k.sy, width: crop.width / k.sx, height: crop.height / k.sy };
  }
  function schedule(): void {
    if (frame || closed) return;
    frame = view.requestAnimationFrame(() => { frame = 0; if (!closed) render(); });
  }
  function render(): void {
    if (pointer && drag) { const p = pointer; pointer = null; moveSelection(p); }
    const layout = readLayout();
    const r = selClient();
    layer.classList.toggle("has-selection", !!r);
    if (!r) box.hidden = true;
    else {
      box.hidden = false;
      box.style.left = r.x + "px";
      box.style.top = r.y + "px";
      box.style.width = r.width + "px";
      box.style.height = r.height + "px";
      box.classList.toggle("is-near-top", r.y < 24);
      const c = sel ? outwardInt(cssRect(outwardInt(sel))) : null;
      dims.textContent = c ? c.width + " × " + c.height + " css px" : "—";
    }
    const warn = invalid && !drag;
    hint.hidden = !!r && !warn;
    hint.classList.toggle("is-warn", warn);
    (hint.lastChild as HTMLElement).textContent = warn ? t("js.camera.overlay.invalid") : t("js.camera.overlay.hint");
    annotate.sync(layout);
  }
  function clampPoint(x: number, y: number): { x: number; y: number } {
    return { x: Math.max(content.x, Math.min(content.x + content.width, x)), y: Math.max(content.y, Math.min(content.y + content.height, y)) };
  }
  function onDown(e: PointerEvent): void {
    if (!ready || drag || sending || pending || copying || (e.target as Element | null)?.closest(".desktop-caps")) return;
    if (annotate.handlePointerDown(e)) return;
    if (!e.isPrimary || (e.pointerType === "mouse" && e.button !== 0)) return;
    const tgt = e.target as Element | null;
    if (tgt && tgt.closest(".wcam-bar")) return;
    e.preventDefault();
    e.stopPropagation();
    const hit = tgt && tgt.closest ? tgt.closest("[data-handle]") : null;
    let handle = hit && box.contains(hit) ? hit.getAttribute("data-handle") as Handle : null;
    const cur = selClient();
    if (!handle && !fullSelected && cur && e.clientX >= cur.x && e.clientX <= cur.x + cur.width && e.clientY >= cur.y && e.clientY <= cur.y + cur.height) handle = "move";
    const orig = cur && intersectRect(cur, content);
    if (handle && orig) drag = { id: e.pointerId, handle, x0: e.clientX, y0: e.clientY, orig, moved: false };
    else { const p = clampPoint(e.clientX, e.clientY); drag = { id: e.pointerId, handle: null, x0: p.x, y0: p.y, orig: null, moved: false }; }
    try { layer.setPointerCapture(e.pointerId); } catch { /* detached */ }
    layer.setAttribute("data-drag", drag.handle || "draw");
    box.classList.toggle("is-moving", drag.handle === "move");
  }
  function onMove(e: PointerEvent): void {
    if (annotate.handlePointerMove(e)) return;
    if (!drag || e.pointerId !== drag.id) return;
    e.preventDefault();
    pointer = { id: e.pointerId, x: e.clientX, y: e.clientY };
    schedule();
  }
  function moveSelection(p: { id: number; x: number; y: number }): void {
    const d = drag;
    if (!d || p.id !== d.id) return;
    let r: Rect;
    if (d.handle && d.orig) r = adjustRect(d.orig, d.handle, p.x - d.x0, p.y - d.y0, content);
    else {
      const q = clampPoint(p.x, p.y);
      r = rectFromPoints(d.x0, d.y0, q.x, q.y);
      // A press without a real drag leaves the current selection alone.
      if (!d.moved && (r.width < MIN_SELECTION || r.height < MIN_SELECTION)) return;
    }
    if (!d.moved) {
      fullSelected = false;
      invalidate();
    }
    d.moved = true;
    sel = toNatural(r);
  }
  function onUp(e: PointerEvent): void {
    if (annotate.handlePointerUp(e)) return;
    const d = drag;
    if (!d || e.pointerId !== d.id) return;
    if (e.type === "pointerup" && (pointer || d.moved)) pointer = { id: e.pointerId, x: e.clientX, y: e.clientY };
    if (frame) { view.cancelAnimationFrame(frame); frame = 0; }
    if (pointer) { const p = pointer; pointer = null; moveSelection(p); }
    drag = null;
    layer.removeAttribute("data-drag");
    box.classList.remove("is-moving");
    try { if (layer.hasPointerCapture(d.id)) layer.releasePointerCapture(d.id); } catch { /* detached */ }
    settle(d);
    const waiting = applyAfterDrag;
    applyAfterDrag = null;
    if (waiting) waiting();
  }
  function completeCapture(): void {
    if (closed || !ready || drag || sending || pending || copying) return;
    feedback.textContent = "";
    annotate.setProducing(true);
    lock(true);
    layer.setAttribute("aria-busy", "true");
    if (result && resultAt === resultSeq) {
      // Reuse the existing cropped result and timeout retry request when
      // selection and annotations are unchanged (Decision 6720).
      apply("", false);
      return;
    }
    void produce();
  }
  function selectFull(): void {
    if (closed || !ready || drag || sending || pending || copying) return;
    feedback.textContent = "";
    annotate.setProducing(true);
    lock(true);
    layer.setAttribute("aria-busy", "true");
    if (fullSelected && result && resultAt === resultSeq && !annotate.isActive() && !annotate.hasStrokes()) {
      // Reuse the unchanged full-window result and retry identity (Decision 6720).
      apply("", false);
      return;
    }
    fullSelected = true;
    annotate.exit(true);
    sel = { x: 0, y: 0, width: natural.width, height: natural.height };
    invalid = false;
    render();
    void produce();
  }
  function settle(d: { handle: Handle | null; moved: boolean }): void {
    if (!d.moved) { render(); return; }
    const r = selClient();
    if (!d.handle && (!r || r.width < MIN_SELECTION || r.height < MIN_SELECTION)) {
      sel = null;
      fullSelected = false;
      annotate.exit(true);
      render();
      return;
    }
    if (!sel) { render(); return; }
    if (annotate.isActive()) {
      invalid = false;
      render();
      return;
    }
    invalid = false;
    annotate.enter("draw");
    render();
  }
  function invalidate(keepProducing = false): void {
    retry = null;
    feedback.textContent = "";
    resultSeq++;
    pending = null;
    if (!keepProducing && !sending) {
      layer.removeAttribute("aria-busy");
      annotate.setProducing(false);
      lock(!ready);
    }
  }
  // produce crops the frozen PNG for the settled selection; only the latest
  // request may publish (resultSeq), as the card camera does.
  function produce(): Promise<void> {
    invalidate(true);
    const seq = resultSeq;
    const p = Promise.resolve().then(() => crop()).then((res) => {
      if (closed || seq !== resultSeq) return;
      pending = null;
      setResult(res);
    }, () => {
      if (closed || seq !== resultSeq) return;
      pending = null;
      setResult(null);
    });
    pending = p;
    return p;
  }
  // crop renders a region (PNG px; default the selection) with its strokes
  // and context, without publishing it as the Apply result.
  async function crop(region: Rect | null = sel): Promise<Result | null> {
    if (!region || !ready) return null;
    const selection = cssRect(region);
    const c = intrinsicCrop(toClient(region), content, natural);
    if (!c || c.width < 1 || c.height < 1) return null;
    const image = await encodeCrop(doc, img, c, annotate.strokes());
    if (!image) return null;
    return { rect: outwardInt(cssRect(c)), crop: c, image, context: regionContext(frozen.snapshot, selection, frozen.source), density: captureScale(frozen.viewport, natural) };
  }
  function setResult(res: Result | null): void {
    result = res;
    resultAt = resultSeq;
    invalid = !res;
    if (!res) {
      layer.removeAttribute("aria-busy");
      annotate.setProducing(false);
      lock(!ready);
      render();
      return;
    }
    render();
    apply("", false);
  }
  // copy writes the settled annotated selection, or the whole frozen window
  // before any selection, to the clipboard; Apply state stays untouched.
  function copy(mode: CopyMode): void {
    if (!copier || closed || !ready || drag || sending || pending || copying) return;
    copying = true;
    feedback.textContent = "";
    annotate.setProducing(true);
    lock(true);
    layer.setAttribute("aria-busy", "true");
    void crop(sel ?? { x: 0, y: 0, width: natural.width, height: natural.height })
      .then((res) => res ? copyCapture(copier, mode, res) : "js.camera.copy.failed", () => "js.camera.copy.failed")
      .then((failure) => {
        copying = false;
        if (closed) return;
        if (failure) { refuse(failure); return; }
        close("copied");
        o.toast(t(copyDoneKey(mode)), "info");
      });
  }
  function refuse(key: string, ...args: number[]): void {
    layer.removeAttribute("aria-busy");
    annotate.setProducing(false);
    lock(!ready);
    feedback.textContent = t(key, ...args);
    try { layer.focus({ preventScroll: true }); } catch { /* detached */ }
  }
  function requestFor(res: Result, text: string): CameraApply {
    if (retry && retry.spec.image === res.image && retry.spec.note === text) return retry;
    const projection = projectCaptureContext(res.context);
    // Partial also covers unavailable frames and bounded work, so it cannot
    // prove a deadline elapsed. Only complete zero-hit replies mean empty.
    const lineageState = captureLineageState(projection, {
      answered: !res.context.partial, hits: res.context.hits.length,
    });
    return { captureId: frozen.id, requestId: newCaptureId(), spec: {
      card: "window", rect: res.rect, image: res.image, raster: "ok", lineage: null, lineageState, note: text,
      context: res.context, projection,
    } };
  }
  async function attach(request: CameraApply, sendAndSteer: boolean): Promise<void> {
    const attempt = sending = new AbortController();
    annotate.setProducing(true);
    lock(true);
    layer.setAttribute("aria-busy", "true");
    layer.focus({ preventScroll: true });
    // Aborting also withdraws permission to consume a queued postMessage.
    // Bound even a host which never settles its promise.
    const expired = new Promise<CameraReply>((resolve) => {
      attempt.signal.addEventListener("abort", () => resolve({ ok: false, reason: "timeout" }), { once: true });
    });
    const timer = view.setTimeout(() => attempt.abort(), CAMERA_ACK_TIMEOUT_MS);
    let reply: CameraReply;
    try {
      reply = await Promise.race([host.attach(request, attempt.signal, sendAndSteer), expired]);
    } catch {
      attempt.abort();
      reply = { ok: false, reason: "timeout" };
    } finally {
      view.clearTimeout(timer);
    }
    if (closed || sending !== attempt) return;
    sending = null;
    layer.removeAttribute("aria-busy");
    if (reply.ok) { close("applied"); return; }
    if (reply.reason === "no-session") { close("no-session"); o.toast(t("js.camera.apply.nosession")); return; }
    retry = reply.reason === "timeout" ? request : null;
    refuse(retry ? "js.companion.messenger.action_timeout" : "js.camera.apply.unsupported");
  }
  function apply(text: string, sendAndSteer: boolean): void {
    const go = (): void => {
      if (closed || sending) return;
      const res = result && resultAt === resultSeq ? result : null;
      if (!res) {
        layer.removeAttribute("aria-busy");
        annotate.setProducing(false);
        lock(!ready);
        invalid = true;
        render();
        return;
      }
      if (res.image.size > CAPTURE_IMAGE_MAX_BYTES) { refuse("js.camera.apply.toolarge"); return; }
      void attach(requestFor(res, text), sendAndSteer);
    };
    // Wait for an active drag and then the latest produce; re-check after a
    // replacement while waiting.
    const latest = (): Promise<void> => {
      if (drag) { applyAfterDrag = () => { void latest(); }; return Promise.resolve(); }
      const p = pending;
      return Promise.resolve(p).then(() => {
        if (!closed && pending && pending !== p) return latest();
        go();
      });
    };
    void latest();
  }
  function sameLiveFrame(): boolean {
    if (!openerFrame) return false;
    try {
      if (openerFrame.contentDocument !== innerDoc || openerFrame.contentWindow !== innerWin) return false;
      return !innerDoc || (innerDoc.defaultView !== null && innerDoc.defaultView === innerWin);
    } catch {
      return false;
    }
  }
  function restoreFocus(): void {
    if (!opener || !isLiveFocusTarget(doc, opener)) return;
    const active = doc.activeElement;
    const leftAtFallback = isFallbackFocus(doc, active) || layer.contains(active);
    if (!leftAtFallback && active !== opener) return;
    if (openerFrame) {
      if (!sameLiveFrame()) return;
      if (innerDoc && innerFocus) {
        let innerActive: Element | null = null;
        try { innerActive = innerDoc.activeElement; } catch { return; }
        if (!isFallbackFocus(innerDoc, innerActive) && innerActive !== innerFocus) return;
        if (isLiveFocusTarget(innerDoc, innerFocus, true)) {
          innerFocus.focus({ preventScroll: true });
        }
        return;
      }
      if (leftAtFallback) openerFrame.focus({ preventScroll: true });
      return;
    }
    if (leftAtFallback) opener.focus({ preventScroll: true });
  }
  function close(reason: string): void {
    if (closed) return;
    closed = true;
    sending?.abort();
    sending = null;
    applyAfterDrag = null;
    invalidate();
    if (drag) { try { if (layer.hasPointerCapture(drag.id)) layer.releasePointerCapture(drag.id); } catch { /* detached */ } drag = null; }
    if (frame) { view.cancelAnimationFrame(frame); frame = 0; }
    cleanups.splice(0).forEach((fn) => { try { fn(); } catch { /* ignore */ } });
    annotate.dispose();
    try { if (layer.open) layer.close(); } catch { /* ignore */ }
    try { layer.remove(); } catch { /* ignore */ }
    doc.documentElement.removeAttribute("data-wcam-open");
    // On successful attach, let the shell focus the pinned session composer
    // instead of restoring focus back to the shell opener.
    if (reason !== "applied") {
      try { restoreFocus(); } catch { /* ignore */ }
    }
    URL.revokeObjectURL(pngURL);
    o.onClose(reason);
  }

  listen(layer, "pointerdown", (e) => {
    e.stopPropagation();
    onDown(e as PointerEvent);
  });
  listen(layer, "click", (e) => e.stopPropagation());
  listen(layer, "pointermove", (e) => onMove(e as PointerEvent));
  listen(layer, "pointerup", (e) => onUp(e as PointerEvent));
  listen(layer, "pointercancel", (e) => onUp(e as PointerEvent));
  listen(layer, "lostpointercapture", (e) => onUp(e as PointerEvent));
  listen(layer, "selectstart", (e) => e.preventDefault());
  listen(layer, "dragstart", (e) => e.preventDefault());
  listen(full, "click", (e) => { e.preventDefault(); selectFull(); });
  copyBtns.forEach((b) => listen(b, "click", (e) => { e.preventDefault(); copy(b.getAttribute("data-copy") as CopyMode); }));
  listen(x, "click", (e) => { e.preventDefault(); close("cancel"); });
  listen(view, "resize", () => { if (!ready) return; fit(); schedule(); });
  listen(layer, "cancel", (e) => { e.preventDefault(); close("cancel"); });
  listen(layer, "close", () => close("cancel"));
  // The shell installs its window capture listener ahead of global shortcuts.
  const shell = view as Window & { wsCameraKey?: (event: KeyboardEvent) => void };
  const key = (event: KeyboardEvent): void => {
    if (event.isComposing || event.keyCode === 229) {
      if (event.key === "Escape") event.stopImmediatePropagation();
      return;
    }
    if (event.defaultPrevented) return;
    if ((sending || pending) && event.key === "Escape") {
      event.preventDefault();
      event.stopImmediatePropagation();
      close("cancel");
      return;
    }
    if (annotate.handleKeyDown(event)) {
      event.stopImmediatePropagation();
      return;
    }
    // Fallback where the host's input interception does not run; a relayed
    // copy and this key share the in-flight guard.
    const mode = copier ? copyKeyMode(event, copier.mac) : null;
    if (mode && !copyKeyBlocked(doc, event)) {
      event.preventDefault();
      event.stopImmediatePropagation();
      copy(mode);
      return;
    }
    if (
      event.key === "Enter" && !event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey &&
      fullSelected && !drag && !sending && !pending
    ) {
      const active = doc.activeElement;
      const onButton = !!active && layer.contains(active) && (active.tagName || "").toUpperCase() === "BUTTON";
      if (!onButton) {
        event.preventDefault();
        event.stopImmediatePropagation();
        selectFull();
      }
    }
  };
  shell.wsCameraKey = key;
  cleanups.push(() => { if (shell.wsCameraKey === key) delete shell.wsCameraKey; });
  listen(layer, "keydown", (e) => e.stopPropagation());
  img.addEventListener("load", () => {
    if (closed) return;
    natural = { width: img.naturalWidth, height: img.naturalHeight };
    if (!natural.width || !natural.height) { o.toast(t("js.camera.failed")); close("decode"); return; }
    ready = true;
    lock(false);
    fit();
    layer.setAttribute("data-ready", "");
    render();
  }, { once: true });
  img.addEventListener("error", () => { if (!closed) { o.toast(t("js.camera.failed")); close("decode"); } }, { once: true });
  try {
    doc.body.appendChild(layer);
    layer.showModal();
    doc.documentElement.setAttribute("data-wcam-open", "");
    layer.focus({ preventScroll: true });
    img.src = pngURL;
    render();
  } catch {
    close("failed");
    o.toast(t("js.camera.failed"));
  }
  return { close, layer, copy };
}
