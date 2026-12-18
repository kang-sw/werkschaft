import {
  MIN_SELECTION, adjustRect, captureScale, imageContentRect, intersectRect, intrinsicCrop, outwardInt, rectFromPoints,
} from "../preview-region-capture.ts";
import type { Handle, Rect, Size } from "../preview-region-capture.ts";
import { compositeStrokesOnCanvas } from "./capture-annotation.ts";
import { createAnnotationOverlay } from "./capture-annotation-ui.ts";
import type { AnnotationLayoutSnapshot } from "./capture-annotation-ui.ts";
import type {
  CaptureContext, CaptureEvent, CaptureResponder, CaptureTarget, FrozenDOM, FrozenWindow, WindowCamera, WindowSource,
} from "./window-capture-contract.ts";

import { projectCaptureContext, captureLineageState } from "./capture-projection.ts";
import type { CaptureProjection } from "./capture-projection.ts";
import type { CaptureLineageState } from "./window-capture-contract.ts";

import { CHROME_SELECTOR, COLLECT_DEADLINE_MS, CONTEXT_MAX_NODES, collectFrozenDOM, regionContext, validSize, validSnapshot } from "./capture-context.ts";
import type { CollectGuards } from "./capture-context.ts";
export {
  CHROME_SELECTOR, COLLECT_DEADLINE_MS, CONTEXT_MAX_NODES, CONTEXT_MAX_HITS, FROZEN_MAX_EDGE, collectFrozenDOM, regionContext, validSize, validSnapshot,
} from "./capture-context.ts";
export type { CollectGuards } from "./capture-context.ts";

// Status-bar window camera: the shell owns picking, capture and review.
// Only the final Apply crosses into the pinned session frame.

export type Translate = (key: string, ...args: (string | number)[]) => string;

// A frozen PNG is a viewport capture; anything larger is not one of ours.
export const FROZEN_MAX_PNG_BYTES = 64 * 1024 * 1024;
// Mirrors IMG_BYTES in dashboard-composer-images.js (10 MiB); keep equal.
export const CAPTURE_IMAGE_MAX_BYTES = 10 * 1024 * 1024;
const CAPTURE_NOTE_MAX_BYTES = 64 * 1024; // boundedWindowCapture in capture-serialization.ts
export const CAPTURE_WINDOW_CAP = "capture.window.v1";
export const CAPTURE_CONTEXT_CAP = "capture.region-context.v1";
export const CHROME_RESTORE_MS = 4000;
// --- capability -------------------------------------------------------------

export type CameraAvailability = "ready" | "unavailable" | "absent";
type CapsLike = { present(): boolean; has(feature: string): boolean };

export function isWindowCamera(raw: unknown): raw is WindowCamera {
  if (typeof raw !== "object" || raw === null) return false;
  const o = raw as Record<string, unknown>;
  return ["list", "arm", "cancel", "onEvent", "onCollect"].every((k) => typeof o[k] === "function");
}

// isCaptureResponder: a secondary window's half of the bridge (onCollect
// without list): it answers collection requests and never shows a camera.
export function isCaptureResponder(raw: unknown): boolean {
  if (typeof raw !== "object" || raw === null) return false;
  const o = raw as Record<string, unknown>;
  return typeof o.onCollect === "function" && typeof o.list !== "function";
}

// Secondary pages share one bounded responder without the shell controller or
// daemon-control bridge. The default collector already excludes form values,
// sensitive text, hidden content and camera chrome. No session frame is active
// in a standalone page; dashboard callers supply their existing guarded collector.
export function registerCaptureResponder(
  doc: Document, camera: unknown,
  collect: (doc: Document, guards: CollectGuards) => Promise<FrozenDOM | null> = (target, guards) =>
    collectFrozenDOM(target, { ...guards, exclude: (el) => el.matches("iframe.sframe") }),
): () => void {
  if (!isCaptureResponder(camera)) return () => {};
  return (camera as CaptureResponder).onCollect(async () => {
    try {
      return await collect(doc, { deadline: performance.now() + COLLECT_DEADLINE_MS, maxNodes: CONTEXT_MAX_NODES });
    } catch {
      return null;
    }
  });
}

// cameraAvailability: "ready" when the host declares capture.window.v1 and
// exposes the full main-window bridge; "unavailable" in a Desktop host that
// lacks either (an older app: an honest disabled control); "absent" in a
// plain browser or a secondary window (no control at all).
export function cameraAvailability(caps: CapsLike | null | undefined, camera: unknown, desktop: boolean): CameraAvailability {
  const present = !!caps && caps.present();
  if (isCaptureResponder(camera)) return "absent";
  if (present && caps.has(CAPTURE_WINDOW_CAP) && isWindowCamera(camera)) return "ready";
  return present || desktop ? "unavailable" : "absent";
}

export function freezeShortcut(mac: boolean): string {
  return mac ? "⌘⇧A" : "Ctrl+Shift+A";
}

export function newCaptureId(): string {
  const c = (globalThis as { crypto?: { randomUUID?: () => string } }).crypto;
  if (c && typeof c.randomUUID === "function") return c.randomUUID();
  return "wcam-" + Date.now().toString(36) + "-" + Math.random().toString(36).slice(2, 10);
}

// --- validation -------------------------------------------------------------

function record(raw: unknown): raw is Record<string, unknown> {
  return typeof raw === "object" && raw !== null && !Array.isArray(raw);
}
// validFrozen checks a host frozen event against the armed request: same id
// and target, a known source, a bounded viewport and a non-empty PNG.
export function validFrozen(raw: unknown, armed: { id: string; target: number; source: WindowSource }): FrozenWindow | null {
  if (!record(raw) || raw.id !== armed.id || raw.target !== armed.target || raw.source !== armed.source) return null;
  if (raw.source !== "main" && raw.source !== "secondary") return null;
  if (!validSize(raw.viewport) || typeof raw.png_base64 !== "string" || !raw.png_base64 ||
      raw.png_base64.length > Math.ceil(FROZEN_MAX_PNG_BYTES / 3) * 4) return null;
  return { id: raw.id, target: raw.target, source: raw.source, viewport: { width: raw.viewport.width, height: raw.viewport.height },
    png_base64: raw.png_base64, snapshot: raw.snapshot == null ? null : validSnapshot(raw.snapshot, raw.viewport) };
}
const PNG_MAGIC = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
export function decodePng(b64: string): Blob | null {
  let bin: string;
  try { bin = atob(b64); } catch { return null; }
  if (bin.length < PNG_MAGIC.length || bin.length > FROZEN_MAX_PNG_BYTES) return null;
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  if (!PNG_MAGIC.every((b, i) => bytes[i] === b)) return null;
  return new Blob([bytes], { type: "image/png" });
}
function validTargets(raw: unknown): CaptureTarget[] {
  if (!Array.isArray(raw)) return [];
  return raw.filter((t): t is CaptureTarget => record(t) && Number.isSafeInteger(t.id) &&
    (t.source === "main" || t.source === "secondary") && typeof t.label === "string").slice(0, 32);
}

// --- shell controller -------------------------------------------------------

export type CameraPin = { rid: string; label: string };
export type FrozenDelivery = {
  id: string; source: WindowSource; label: string; viewport: Size; png: Blob; snapshot: FrozenDOM | null;
};
export type ShellCameraHost = {
  // The pinned receiver at entry: the shown session, or null without one.
  pin(): CameraPin | null;
  // The pinned receiver still shows the same frame generation.
  alive(pin: CameraPin): boolean;
  openReview(pin: CameraPin, frozen: FrozenDelivery, onClose: (reason: string) => void): FrozenOverlay;
  toast(text: string): void;
};
export type ShellCameraOptions = {
  doc: Document;
  button: HTMLElement;
  camera: WindowCamera;
  host: ShellCameraHost;
  t: Translate;
  mac: boolean;
  collect?: (doc: Document, guards: CollectGuards) => Promise<FrozenDOM | null>;
  // Told after every state change (the shell re-derives availability).
  onState?: (state: CameraState) => void;
};
export type CameraState = "idle" | "picking" | "arming" | "armed" | "collecting" | "review";
export type ShellCamera = {
  // toggle opens the picker for the receiver pinned at the click (entry); a
  // pin that is no longer alive cancels instead of following a new receiver.
  toggle(entry?: CameraPin | null): void;
  // capture starts an instant capture for the target window named by the
  // host's always-on shortcut, resolving target metadata through list() first.
  capture(target: number, entry?: CameraPin | null): void;
  check(): void;
  state(): CameraState;
  dispose(): void;
};

export function mountShellCamera(o: ShellCameraOptions): ShellCamera {
  const { doc, button, camera, host, t } = o;
  const root = doc.documentElement;
  const keys = freezeShortcut(o.mac);
  const collect = o.collect || collectFrozenDOM;
  let state: CameraState = "idle";
  let pin: CameraPin | null = null;
  let armed: { id: string; target: number; label: string; source: WindowSource } | null = null;
  let review: { id: string; overlay?: FrozenOverlay } | null = null;
  let pop: HTMLElement | null = null;
  let popCleanup: (() => void) | null = null;
  let chromeTimer = 0;
  let armSeq = 0;

  function set(next: CameraState): void {
    state = next;
    button.setAttribute("data-camera-state", next);
    const on = next === "armed" || next === "collecting" || next === "arming";
    button.setAttribute("aria-pressed", on ? "true" : "false");
    button.setAttribute("aria-expanded", next === "picking" ? "true" : "false");
    const label = next === "armed" || next === "collecting" ? t("js.camera.armed", keys) :
      next === "review" ? t("js.camera.busy") : t("js.camera.title");
    button.title = label;
    button.setAttribute("aria-label", label);
    const kbd = button.querySelector(".wcam-kbd");
    if (kbd) kbd.textContent = next === "armed" || next === "collecting" ? keys : "";
    if (o.onState) o.onState(next);
  }
  function chromeHide(): Promise<void> {
    root.setAttribute("data-camera-chrome", "hidden");
    clearTimeout(chromeTimer);
    chromeTimer = window.setTimeout(chromeShow, CHROME_RESTORE_MS);
    const view = doc.defaultView || window;
    return new Promise((resolve) => view.requestAnimationFrame(() => view.requestAnimationFrame(() => resolve())));
  }
  function chromeShow(): void {
    clearTimeout(chromeTimer);
    chromeTimer = 0;
    root.removeAttribute("data-camera-chrome");
  }
  function reset(): void {
    armSeq++;
    const overlay = review?.overlay;
    armed = null;
    review = null;
    pin = null;
    // Detach the owner first. Closing a dialog can synchronously restore
    // focus and invoke the review's own onClose callback.
    overlay?.close("cancel");
    chromeShow();
    set("idle");
  }
  // The host keeps its frozen state (card views suppressed) until cancel(id),
  // so every end of a capture, Apply included, releases it exactly once.
  function release(id: string): void {
    try { camera.cancel(id); } catch { /* host gone */ }
  }
  function abort(toastKey: string | null): void {
    const id = armed?.id ?? review?.id;
    closePicker(false);
    reset();
    if (id) release(id);
    if (toastKey) host.toast(t(toastKey));
  }

  // Picker ----------------------------------------------------------------
  function closePicker(focus: boolean, keepPin = false): void {
    if (popCleanup) { popCleanup(); popCleanup = null; }
    if (pop) { pop.remove(); pop = null; }
    if (state === "picking") {
      if (!keepPin) pin = null;
      set("idle");
    }
    if (focus) button.focus({ preventScroll: true });
  }
  function mk<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text?: string): HTMLElementTagNameMap[K] {
    const el = doc.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined) el.textContent = text;
    return el;
  }
  function place(): void {
    if (!pop) return;
    const b = button.getBoundingClientRect(), view = doc.defaultView || window;
    const w = pop.offsetWidth;
    pop.style.left = Math.max(8, Math.min(b.left, view.innerWidth - w - 8)) + "px";
    pop.style.bottom = Math.max(8, view.innerHeight - b.top + 6) + "px";
  }
  function options(): HTMLButtonElement[] {
    return pop ? Array.from(pop.querySelectorAll<HTMLButtonElement>(".wcam-opt")) : [];
  }
  function openPicker(entry?: CameraPin | null): void {
    if (entry && !host.alive(entry)) { host.toast(t("js.camera.cancelled")); return; }
    const p = entry || host.pin();
    if (!p) { host.toast(t("js.camera.nosession")); return; }
    pin = p;
    set("picking");
    const box = pop = mk("div", "rpop wcam-pop");
    box.id = "wcam-pop";
    box.setAttribute("role", "dialog");
    box.setAttribute("aria-label", t("js.camera.picker.title"));
    box.setAttribute("data-camera-chrome", "");
    const head = mk("div", "wcam-hd");
    head.appendChild(mk("span", "wcam-title", t("js.camera.picker.title")));
    const to = mk("span", "wcam-to", t("js.camera.picker.to", p.label || p.rid));
    to.title = p.label || p.rid;
    head.appendChild(to);
    box.appendChild(head);
    const list = mk("div", "wcam-list");
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", t("js.camera.picker.title"));
    list.appendChild(mk("div", "wcam-empty", t("js.camera.picker.loading")));
    box.appendChild(list);
    const hint = mk("div", "wcam-hint");
    hint.appendChild(doc.createTextNode(t(typeof camera.capture === "function" ? "js.camera.shortcut.instant" : "js.camera.shortcut", keys)));
    box.appendChild(hint);
    doc.body.appendChild(box);
    place();
    const onDown = (e: Event): void => {
      const tgt = e.target as Node | null;
      if (pop && tgt && !pop.contains(tgt) && !button.contains(tgt)) closePicker(false);
    };
    const onKey = (e: KeyboardEvent): void => {
      if (!pop) return;
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closePicker(true); return; }
      const opts = options();
      if (!opts.length) return;
      const i = opts.indexOf(doc.activeElement as HTMLButtonElement);
      let next = -1;
      if (e.key === "ArrowDown") next = i < 0 ? 0 : (i + 1) % opts.length;
      else if (e.key === "ArrowUp") next = i < 0 ? opts.length - 1 : (i - 1 + opts.length) % opts.length;
      else if (e.key === "Home") next = 0;
      else if (e.key === "End") next = opts.length - 1;
      if (next >= 0) { e.preventDefault(); opts[next]?.focus(); }
    };
    const onResize = (): void => place();
    // A press inside a session frame never reaches this document; focus
    // moving into a frame closes the picker. The app losing focus does not
    // (the user may be switching to the window they want to capture).
    const onBlur = (): void => {
      if (pop && doc.activeElement && doc.activeElement.tagName === "IFRAME") closePicker(false);
    };
    const win = doc.defaultView || window;
    doc.addEventListener("pointerdown", onDown, true);
    doc.addEventListener("keydown", onKey, true);
    win.addEventListener("resize", onResize);
    win.addEventListener("blur", onBlur);
    popCleanup = () => {
      doc.removeEventListener("pointerdown", onDown, true);
      doc.removeEventListener("keydown", onKey, true);
      win.removeEventListener("resize", onResize);
      win.removeEventListener("blur", onBlur);
    };
    const mine = box;
    Promise.resolve().then(() => camera.list()).then((raw) => {
      if (pop !== mine) return;
      const targets = validTargets(raw);
      list.textContent = "";
      if (!targets.length) { list.appendChild(mk("div", "wcam-empty", t("js.camera.picker.empty"))); return; }
      targets.forEach((target) => {
        const b = mk("button", "wcam-opt");
        b.type = "button";
        b.setAttribute("role", "option");
        b.setAttribute("data-target", String(target.id));
        b.setAttribute("data-source", target.source);
        b.appendChild(mk("span", "wcam-opt-lbl", target.label || t(target.source === "main" ? "js.camera.source.main" : "js.camera.source.secondary")));
        b.appendChild(mk("span", "wcam-opt-src", t(target.source === "main" ? "js.camera.source.main" : "js.camera.source.secondary")));
        b.addEventListener("click", (e) => { e.preventDefault(); select(target); });
        list.appendChild(b);
      });
      place();
      options()[0]?.focus({ preventScroll: true });
    }, () => {
      if (pop !== mine) return;
      list.textContent = "";
      list.appendChild(mk("div", "wcam-empty is-warn", t("js.camera.picker.failed")));
    });
  }

  // Capture / Arm ----------------------------------------------------------
  function select(target: CaptureTarget): void {
    if (typeof camera.capture === "function") instant(target);
    else arm(target);
  }
  function instant(target: CaptureTarget): void {
    const captureFn = camera.capture;
    if (typeof captureFn !== "function") { arm(target); return; }
    if (!pin || !host.alive(pin)) { abort("js.camera.cancelled"); return; }
    closePicker(false, true);
    const id = newCaptureId(), seq = ++armSeq;
    armed = { id, target: target.id, label: target.label, source: target.source };
    set("arming");
    Promise.resolve().then(() => captureFn.call(camera, id, target.id)).then((ok) => {
      // The frozen event can arrive before the invoke reply, moving this
      // request from armed into review. Never release the live request.
      if (ok) {
        if (armed?.id !== id && review?.id !== id) release(id);
        return;
      }
      if (seq !== armSeq || !armed || armed.id !== id) return;
      reset();
      host.toast(t("js.camera.failed"));
    }, () => {
      if (seq !== armSeq || !armed || armed.id !== id) return;
      reset();
      host.toast(t("js.camera.failed"));
    });
  }
  function arm(target: CaptureTarget): void {
    if (!pin || !host.alive(pin)) { abort("js.camera.cancelled"); return; }
    closePicker(false, true);
    const id = newCaptureId(), seq = ++armSeq;
    armed = { id, target: target.id, label: target.label, source: target.source };
    set("arming");
    button.focus({ preventScroll: true });
    Promise.resolve().then(() => camera.arm(id, target.id)).then((ok) => {
      if (seq !== armSeq || !armed || armed.id !== id) { if (ok && review?.id !== id) release(id); return; }
      if (!ok) { reset(); host.toast(t("js.camera.arm.failed")); return; }
      if (state === "arming") set("armed");
    }, () => {
      if (seq !== armSeq || !armed || armed.id !== id) return;
      reset();
      host.toast(t("js.camera.arm.failed"));
    });
  }

  // Host events --------------------------------------------------------------
  const offEvent = camera.onEvent((ev: CaptureEvent) => {
    if (!record(ev) || ev.type === "shortcut") return;
    if (ev.type === "frozen") {
      if (!armed || !record(ev.frame) || ev.frame.id !== armed.id) return; // stale or foreign
      const a = armed, p = pin;
      const frame = validFrozen(ev.frame, a);
      chromeShow();
      if (!frame || !p) { abort("js.camera.failed"); return; }
      if (!host.alive(p)) { abort("js.camera.cancelled"); return; }
      const png = decodePng(frame.png_base64);
      if (!png) { abort("js.camera.failed"); return; }
      armed = null;
      const current: NonNullable<typeof review> = { id: frame.id };
      review = current;
      set("review");
      try {
        const overlay = host.openReview(p, {
          id: frame.id, source: frame.source, label: a.label, viewport: frame.viewport, png, snapshot: frame.snapshot,
        }, () => {
          if (review !== current) return;
          review = null;
          reset();
          release(current.id);
        });
        if (review === current) current.overlay = overlay;
        else overlay.close("cancel");
      } catch {
        if (review === current) abort("js.camera.failed");
      }
      return;
    }
    // Host invalidation already released native suppression.
    if ((ev.type === "cancelled" || ev.type === "failed") && ev.id && ev.id === (armed?.id ?? review?.id)) {
      reset();
      if (ev.type === "failed") host.toast(t("js.camera.failed"));
    }
  });
  // The main window answers its own collection request: hide the camera's
  // chrome first so the frozen PNG never shows the armed state or picker.
  const offCollect = camera.onCollect(async (id: string) => {
    if (!armed || armed.id !== id) return null;
    set("collecting");
    // Native readback starts at prepared paint. The host waits for DOM or
    // the 750 ms deadline alongside that readback before sending the result.
    const deadline = performance.now() + COLLECT_DEADLINE_MS;
    await chromeHide();
    if (!armed || armed.id !== id) return null;
    try {
      return await collect(doc, { deadline, maxNodes: CONTEXT_MAX_NODES, exclude: (el) => el.closest(CHROME_SELECTOR) !== null });
    } catch {
      return null;
    }
  });

  const view = doc.defaultView || window;
  const pageHide = () => abort(null);
  view.addEventListener("pagehide", pageHide);
  set("idle");
  return {
    toggle(entry?: CameraPin | null) {
      if (state === "picking") { closePicker(true); return; }
      if (state === "armed" || state === "arming" || state === "collecting") { abort(null); return; }
      if (state === "review") { host.toast(t("js.camera.busy")); return; }
      openPicker(entry);
    },
    capture(targetId: number, entry?: CameraPin | null) {
      if (state !== "idle" && state !== "picking") return;
      if (typeof camera.capture !== "function" || !Number.isSafeInteger(targetId)) return;
      if (state === "picking") closePicker(false);
      if (entry && !host.alive(entry)) { pin = null; host.toast(t("js.camera.cancelled")); return; }
      const p = entry || host.pin();
      if (!p) { pin = null; host.toast(t("js.camera.nosession")); return; }
      pin = p;
      const seq = ++armSeq;
      set("arming");
      Promise.resolve().then(() => camera.list()).then((raw) => {
        if (seq !== armSeq || state !== "arming") return;
        const found = validTargets(raw).find((target) => target.id === targetId);
        if (!found) { reset(); host.toast(t("js.camera.failed")); return; }
        instant(found);
      }, () => {
        if (seq !== armSeq || state !== "arming") return;
        reset();
        host.toast(t("js.camera.failed"));
      });
    },
    check() {
      if (state === "idle") return;
      if (!pin || !host.alive(pin)) abort(state === "picking" ? null : "js.camera.cancelled");
    },
    state() { return state; },
    dispose() {
      view.removeEventListener("pagehide", pageHide);
      abort(null);
      offEvent();
      offCollect();
    },
  };
}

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
  openCaptureNote(layer: HTMLDialogElement, target: {
    key: string; title: string; content: HTMLElement; value: string; anchorRect: DOMRectReadOnly | Record<string, number>;
    applyLabel: string; onApply(text: string, sendAndSteer: boolean): void; onCancel(reason?: string): void;
  }): {
    close(reason?: string): void; reposition?(): void;
    getElement(): HTMLElement; cancelVoice(options: { discardLast: boolean }): void;
  };
  attach(request: CameraApply, signal: AbortSignal, sendAndSteer: boolean): Promise<CameraReply>;
};
export const CAMERA_ACK_TIMEOUT_MS = 4000;
export type FrozenOverlayOptions = {
  doc: Document;
  frozen: FrozenDelivery;
  recipient: string;
  host: CameraReviewHost;
  t: Translate;
  toast(text: string): void;
  onClose(reason: string): void;
};
export type FrozenOverlay = { close(reason: string): void; layer: HTMLDialogElement };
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
// whole shell viewport and runs the card camera's interaction model on it:
// draw, move, resize, reselect, a shared capture note, latest-result apply.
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
  bar.appendChild(full);
  const x = mk("button", "wcam-x");
  x.type = "button";
  x.title = t("js.camera.overlay.close");
  x.setAttribute("aria-label", t("js.camera.overlay.close"));
  x.innerHTML = '<svg viewBox="0 0 10 10" aria-hidden="true"><path d="M1.5 1.5l7 7M8.5 1.5l-7 7"/></svg>';
  bar.appendChild(x);
  layer.append(img, box, hint, bar);
  let fromStep2 = false;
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
    isNoteOpen: () => !!note,
    isHostDragging: () => !!drag,
    onNext: () => {
      annotate.setProducing(true);
      void produce();
    },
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
  // redraw or reselect bumps resultSeq, so Apply never sends a stale crop.
  let result: Result | null = null, resultAt = -1, resultSeq = 0, pending: Promise<void> | null = null, invalid = false;
  // An Apply that arrives mid-drag waits for the drag's own crop.
  let applyAfterDrag: (() => void) | null = null;
  let note: ReturnType<CameraReviewHost["openCaptureNote"]> | null = null, noteGen = 0, noteText = "";
  let retry: CameraApply | null = null, sending: AbortController | null = null;
  const feedback = mk("div", "wcam-feedback");
  feedback.setAttribute("role", "alert");
  let noteContent: HTMLElement | null = null, thumbURL = "";
  const pngURL = URL.createObjectURL(frozen.png);
  const cleanups: (() => void)[] = [];
  const listen = (target: EventTarget, type: string, fn: (e: Event) => void, opts?: AddEventListenerOptions | boolean): void => {
    target.addEventListener(type, fn as EventListener, opts);
    cleanups.push(() => target.removeEventListener(type, fn as EventListener, opts));
  };
  const anchorRect = {
    get left() { return selClient()?.x ?? 0; },
    get top() { return selClient()?.y ?? 0; },
    get right() { const r = selClient(); return r ? r.x + r.width : 0; },
    get bottom() { const r = selClient(); return r ? r.y + r.height : 0; },
    get width() { return selClient()?.width ?? 0; },
    get height() { return selClient()?.height ?? 0; },
    get x() { return selClient()?.x ?? 0; },
    get y() { return selClient()?.y ?? 0; },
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
    note?.reposition?.();
  }
  function clampPoint(x: number, y: number): { x: number; y: number } {
    return { x: Math.max(content.x, Math.min(content.x + content.width, x)), y: Math.max(content.y, Math.min(content.y + content.height, y)) };
  }
  function onDown(e: PointerEvent): void {
    if (!ready || drag || sending || (e.target as Element | null)?.closest(".bpc-pop, .desktop-caps")) return;
    if (annotate.handlePointerDown(e)) return;
    if (!e.isPrimary || (e.pointerType === "mouse" && e.button !== 0)) return;
    const tgt = e.target as Element | null;
    if (tgt && tgt.closest(".wcam-bar")) return;
    e.preventDefault();
    e.stopPropagation();
    const hit = tgt && tgt.closest ? tgt.closest("[data-handle]") : null;
    let handle = hit && box.contains(hit) ? hit.getAttribute("data-handle") as Handle : null;
    const cur = selClient();
    if (!handle && cur && e.clientX >= cur.x && e.clientX <= cur.x + cur.width && e.clientY >= cur.y && e.clientY <= cur.y + cur.height) handle = "move";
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
      if (!d.moved) noteClose();
    }
    if (!d.moved) invalidate();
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
  function selectFull(): void {
    if (closed || !ready || drag || sending) return;
    noteClose();
    fromStep2 = false;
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
      fromStep2 = false;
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
    noteClose();
    fromStep2 = true;
    invalid = false;
    annotate.enter("draw");
    render();
  }
  function invalidate(keepProducing = false): void {
    retry = null;
    feedback.textContent = "";
    resultSeq++;
    pending = null;
    if (!keepProducing) annotate.setProducing(false);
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
  async function crop(): Promise<Result | null> {
    const client = selClient();
    if (!client || !sel) return null;
    const selection = cssRect(sel);
    const c = intrinsicCrop(client, content, natural);
    if (!c || c.width < 1 || c.height < 1) return null;
    const cv = doc.createElement("canvas");
    cv.width = c.width;
    cv.height = c.height;
    const ctx = cv.getContext("2d");
    if (!ctx) return null;
    ctx.drawImage(img, c.x, c.y, c.width, c.height, 0, 0, c.width, c.height);
    if (annotate.strokes().length > 0) {
      compositeStrokesOnCanvas(ctx, annotate.strokes(), c, { width: c.width, height: c.height });
    }
    const image = await new Promise<Blob | null>((resolve) => cv.toBlob(resolve, "image/png"));
    if (!image || image.type !== "image/png" || !image.size) return null;
    return { rect: outwardInt(cssRect(c)), crop: c, image, context: regionContext(frozen.snapshot, selection, frozen.source), density: captureScale(frozen.viewport, natural) };
  }
  function setResult(res: Result | null): void {
    annotate.setProducing(false);
    if (thumbURL) URL.revokeObjectURL(thumbURL);
    thumbURL = res ? URL.createObjectURL(res.image) : "";
    result = res;
    resultAt = resultSeq;
    invalid = !res;
    render();
    if (!res) { noteClose(); return; }
    if (fromStep2) annotate.enterNote();
    buildContent(res);
    noteOpen();
  }
  function buildContent(res: Result): HTMLElement {
    let c = noteContent;
    if (!c) { c = noteContent = mk("div", "pv-rc-note wcam-note"); c.setAttribute("data-wcam-note", ""); }
    c.textContent = "";
    const chips = mk("div", "pv-rc-chips");
    const src = mk("span", "pv-rc-path wcam-chip-src", frozen.label || t(frozen.source === "main" ? "js.camera.source.main" : "js.camera.source.secondary"));
    src.title = src.textContent || "";
    chips.appendChild(src);
    const r = res.rect, rc = mk("span", "pv-rc-rect", r.x + ", " + r.y + " · " + r.width + "×" + r.height + " css px");
    rc.title = rc.textContent || "";
    chips.appendChild(rc);
    const again = mk("button", "pv-rc-reselect", t(fromStep2 ? "js.capture.annotate.back" : "js.camera.note.reselect"));
    again.type = "button";
    if (fromStep2) again.title = t("js.capture.annotate.back.title");
    again.addEventListener("click", (e) => { e.preventDefault(); reselect(); });
    chips.appendChild(again);
    c.appendChild(chips);
    const to = mk("div", "wcam-recipient");
    to.setAttribute("data-wcam-recipient", "");
    to.textContent = t("js.camera.note.to", o.recipient);
    to.title = o.recipient;
    c.appendChild(to);
    const row = mk("div", "pv-rc-row");
    const wrap = mk("div", "pv-rc-thumb"), th = mk("img", "pv-rc-thumb-img");
    th.onload = () => {
      th.style.width = th.naturalWidth / res.density.sx + "px";
      th.style.height = th.naturalHeight / res.density.sy + "px";
    };
    th.src = thumbURL;
    th.alt = t("js.camera.note.thumb");
    wrap.appendChild(th);
    wrap.appendChild(mk("span", "pv-rc-thumb-badge", "PNG"));
    row.appendChild(wrap);
    c.appendChild(row);
    c.appendChild(feedback);
    return c;
  }
  function noteValue(): string | null {
    const ta = layer.querySelector<HTMLTextAreaElement>('.bpc-pop[data-kind="capture-note"] .bpc-input');
    return ta ? ta.value : null;
  }
  function noteOpen(): void {
    if (closed || !result || !noteContent) return;
    if (note) { render(); return; }
    const gen = ++noteGen;
    note = host.openCaptureNote(layer, {
      key: "window-capture:" + frozen.id, title: t("js.camera.note.title"), content: noteContent, value: noteText,
      anchorRect, applyLabel: t("js.camera.note.attach"),
      onApply: (text, sendAndSteer) => {
        if (gen !== noteGen) return;
        noteGen++;
        note = null;
        noteText = typeof text === "string" ? text : "";
        apply(noteText, sendAndSteer);
      },
      onCancel: (reason?: string) => {
        if (gen !== noteGen) return;
        note = null;
        close(reason || "cancel");
      },
    });
  }
  // noteClose closes the note on the overlay's own behalf (a new draw,
  // reselect, an empty crop), keeping the typed text, a deliberate clear
  // included, for the next open.
  function noteClose(): void {
    if (!note) return;
    const value = noteValue();
    if (value !== null) noteText = value;
    noteGen++;
    const n = note;
    note = null;
    n.close("reselect");
  }
  function reselect(): void {
    noteClose();
    layer.focus({ preventScroll: true });
    invalidate();
    invalid = false;
    result = null;
    if (fromStep2) {
      annotate.enter("draw");
      render();
      return;
    }
    sel = null;
    annotate.exit(true);
    render();
  }
  function refuse(key: string, ...args: number[]): void {
    feedback.textContent = t(key, ...args);
    noteOpen();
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
    full.disabled = true;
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
    full.disabled = false;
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
      if (!res) { invalid = true; render(); return; }
      if (res.image.size > CAPTURE_IMAGE_MAX_BYTES) { refuse("js.camera.apply.toolarge"); return; }
      const bytes = new TextEncoder().encode(text).byteLength;
      if (bytes > CAPTURE_NOTE_MAX_BYTES) { refuse("js.memo.toolong", bytes, CAPTURE_NOTE_MAX_BYTES); return; }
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
    if (note) { noteGen++; const n = note; note = null; n.close("close"); }
    if (drag) { try { if (layer.hasPointerCapture(drag.id)) layer.releasePointerCapture(drag.id); } catch { /* detached */ } drag = null; }
    if (frame) { view.cancelAnimationFrame(frame); frame = 0; }
    cleanups.splice(0).forEach((fn) => { try { fn(); } catch { /* ignore */ } });
    annotate.dispose();
    try { if (layer.open) layer.close(); } catch { /* ignore */ }
    try { layer.remove(); } catch { /* ignore */ }
    try { restoreFocus(); } catch { /* ignore */ }
    URL.revokeObjectURL(pngURL);
    if (thumbURL) { URL.revokeObjectURL(thumbURL); thumbURL = ""; }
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
  listen(layer, "selectstart", (e) => {
    if (!(e.target as Element | null)?.closest?.(".bpc-pop")) e.preventDefault();
  });
  listen(layer, "dragstart", (e) => e.preventDefault());
  listen(full, "click", (e) => { e.preventDefault(); selectFull(); });
  listen(x, "click", (e) => { e.preventDefault(); close("cancel"); });
  listen(view, "resize", () => { if (!ready) return; fit(); schedule(); });
  listen(layer, "cancel", (e) => { e.preventDefault(); close("cancel"); });
  listen(layer, "close", () => close("cancel"));
  // The shell installs its window capture listener ahead of global shortcuts.
  // Leave text editing and Ctrl+Enter to the local popup.
  const shell = view as Window & { wsCameraKey?: (event: KeyboardEvent) => void };
  const key = (event: KeyboardEvent): void => {
    if (event.isComposing || event.keyCode === 229) {
      if (event.key === "Escape") event.stopImmediatePropagation();
      return;
    }
    if (event.defaultPrevented) return;
    if (note && event.key === "Escape") {
      event.preventDefault();
      event.stopImmediatePropagation();
      // This window listener precedes both the voice hub and the popup.
      const state = note.getElement().getAttribute("data-voice");
      if (state === "recording" || state === "transcribing" || state === "refining") {
        note.cancelVoice({ discardLast: true });
        return;
      }
      close("cancel");
    } else if (annotate.handleKeyDown(event)) event.stopImmediatePropagation();
  };
  shell.wsCameraKey = key;
  cleanups.push(() => { if (shell.wsCameraKey === key) delete shell.wsCameraKey; });
  listen(layer, "keydown", (e) => e.stopPropagation());
  img.addEventListener("load", () => {
    if (closed) return;
    natural = { width: img.naturalWidth, height: img.naturalHeight };
    if (!natural.width || !natural.height) { o.toast(t("js.camera.failed")); close("decode"); return; }
    ready = true;
    full.disabled = false;
    fit();
    layer.setAttribute("data-ready", "");
    render();
  }, { once: true });
  img.addEventListener("error", () => { if (!closed) { o.toast(t("js.camera.failed")); close("decode"); } }, { once: true });
  try {
    doc.body.appendChild(layer);
    layer.showModal();
    layer.focus({ preventScroll: true });
    img.src = pngURL;
    render();
  } catch {
    close("failed");
    o.toast(t("js.camera.failed"));
  }
  return { close, layer };
}
