import type { Size } from "../preview-region-capture.ts";
import type {
  CaptureEvent, CaptureResponder, CaptureTarget, FrozenDOM, FrozenWindow, WindowCamera, WindowSource,
} from "./window-capture-contract.ts";

import { CHROME_SELECTOR, COLLECT_DEADLINE_MS, CONTEXT_MAX_NODES, collectFrozenDOM, validSize, validSnapshot } from "./capture-context.ts";
import type { CollectGuards } from "./capture-context.ts";
export {
  CHROME_SELECTOR, COLLECT_DEADLINE_MS, CONTEXT_MAX_NODES, CONTEXT_MAX_HITS, FROZEN_MAX_EDGE, collectFrozenDOM, regionContext, validSize, validSnapshot,
} from "./capture-context.ts";
export type { CollectGuards } from "./capture-context.ts";
import type { FrozenOverlay } from "./window-camera-overlay.ts";
import type { CopyBridge } from "./window-camera-copy.ts";
export type { CopyBridge } from "./window-camera-copy.ts";
export { CAMERA_ACK_TIMEOUT_MS, openFrozenOverlay } from "./window-camera-overlay.ts";
export type {
  CameraApply, CameraReply, CameraReviewHost, CaptureSpec, FrozenOverlay, FrozenOverlayOptions,
} from "./window-camera-overlay.ts";

// Status-bar window camera: the shell owns picking, capture and review.
// Only the final Apply crosses into the pinned session frame.

export type Translate = (key: string, ...args: (string | number)[]) => string;

// A frozen PNG is a viewport capture; anything larger is not one of ours.
export const FROZEN_MAX_PNG_BYTES = 64 * 1024 * 1024;
// Mirrors IMG_BYTES in dashboard-composer-images.js (10 MiB); keep equal.
export const CAPTURE_IMAGE_MAX_BYTES = 10 * 1024 * 1024;
export const CAPTURE_WINDOW_CAP = "capture.window.v1";
export const CAPTURE_CONTEXT_CAP = "capture.region-context.v1";
export const CAPTURE_CLIPBOARD_CAP = "capture.clipboard.v1";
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

// canCopyCapture: the review offers clipboard copy only when the host
// declares capture.clipboard.v1 and exposes the optional copy(); an older
// Desktop keeps the camera "ready" without either.
export function canCopyCapture(camera: unknown, caps: CapsLike | null | undefined): boolean {
  if (!caps || typeof caps.has !== "function" || !caps.has(CAPTURE_CLIPBOARD_CAP)) return false;
  return typeof camera === "object" && camera !== null && typeof (camera as Record<string, unknown>).copy === "function";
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
  // Present only when canCopyCapture holds for this review.
  copy?: CopyBridge;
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
  // Desktop capabilities (WsDesktopCaps); without them reviews offer no copy.
  caps?: CapsLike | null;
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
    // Main relays the review-stage copy chord; only the open review's id counts.
    if (ev.type === "copy") {
      if (review && ev.id === review.id && (ev.mode === "bundle" || ev.mode === "image-only")) review.overlay?.copy?.(ev.mode);
      return;
    }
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
      const write = canCopyCapture(camera, o.caps) ? camera.copy : undefined;
      const copy: CopyBridge | undefined = write ? { write: (payload) => write.call(camera, payload), mac: o.mac } : undefined;
      try {
        const overlay = host.openReview(p, {
          id: frame.id, source: frame.source, label: a.label, viewport: frame.viewport, png, snapshot: frame.snapshot,
          ...(copy ? { copy } : {}),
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
