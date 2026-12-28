import assert from "node:assert/strict";
import { resolveObjectURL } from "node:buffer";
import test from "node:test";
import { CAMERA_ACK_TIMEOUT_MS, CAPTURE_IMAGE_MAX_BYTES, openFrozenOverlay, regionContext } from "./window-camera.ts";
import type { CameraApply, CameraReply, CameraReviewHost, CaptureSpec } from "./window-camera.ts";
import { returnedWindowCaptureSlots } from "./capture-serialization.ts";
import type { CameraCopyRequest, CameraCopyResult, FrozenDOM } from "./window-capture-contract.ts";

// A local DOM/canvas stand-in drives pointer events, Step 2 annotation, crop
// completion, the note, and Apply. No browser, shared host globals, or
// production hooks are needed.
type ListenerEntry = { fn: (e: Event) => void; once: boolean; capture: boolean };
type CanvasOp = { op: string; args: unknown[]; strokeStyle?: string; lineWidth?: number; fillStyle?: string };

class ElementStub {
  tagName: string;
  parent: ElementStub | null = null;
  children: ElementStub[] = [];
  style: Record<string, string> = {};
  className = "";
  type = "";
  title = "";
  src = "";
  value = "";
  get open(): boolean { return this.attrs.has("open"); }
  set open(v: boolean) { if (v) this.attrs.set("open", ""); else this.attrs.delete("open"); }
  showModal(): void {
    assert.equal(this.tagName, "DIALOG");
    assert.equal(this.parent?.tagName, "BODY");
    assert.equal(this.open, false);
    this.open = true;
  }
  close(): void { this.open = false; this.onCloseDialog?.(); }
  querySelector(selector: string): ElementStub | null {
    if (selector !== '.bpc-pop[data-kind="capture-note"] .bpc-input') return null;
    const popup = findByAttr(this, "data-kind", "capture-note");
    return popup?.hasClass("bpc-pop") ? findByClass(popup, "bpc-input") : null;
  }
  innerHTML = "";
  get hidden(): boolean { return this.attrs.has("hidden"); }
  set hidden(v: boolean) { if (v) this.attrs.set("hidden", ""); else this.attrs.delete("hidden"); }
  get inert(): boolean { return this.attrs.has("inert"); }
  set inert(v: boolean) { if (v) this.attrs.set("inert", ""); else this.attrs.delete("inert"); }
  get disabled(): boolean { return this.attrs.has("disabled"); }
  set disabled(v: boolean) { if (v) this.attrs.set("disabled", ""); else this.attrs.delete("disabled"); }
  isContentEditable = false;
  tabIndex = 0;
  ownerDocument: unknown = null;
  contentWindow: unknown = null;
  contentDocument: unknown = null;
  focusCalls: unknown[] = [];
  onFocus?: (opts?: unknown) => void;
  onCloseDialog?: () => void;
  width = 0;
  height = 0;
  naturalWidth = 100;
  naturalHeight = 100;
  attrs = new Map<string, string>();
  pointerCaptures = 0;
  capturedPointers = new Set<number>();
  canvasOps: CanvasOp[] = [];
  ctxFillStyle = "";
  ctxStrokeStyle = "";
  ctxLineWidth = 1;
  ctxLineCap = "";
  ctxLineJoin = "";
  private _text = "";
  private listeners = new Map<string, ListenerEntry[]>();
  private drawHook?: (args: unknown[]) => void;
  private blobFactory?: () => Blob;
  private onToBlob?: (done: (blob: Blob) => void, blob: Blob) => void;

  constructor(tag = "div", opts?: { onDraw?: (args: unknown[]) => void; makeBlob?: () => Blob; onToBlob?: (done: (blob: Blob) => void, blob: Blob) => void }) {
    this.tagName = tag.toUpperCase();
    this.drawHook = opts?.onDraw;
    this.blobFactory = opts?.makeBlob;
    this.onToBlob = opts?.onToBlob;
  }
  get textContent(): string { return this._text; }
  set textContent(v: string) {
    this._text = v;
    for (const c of this.children) c.parent = null;
    this.children = [];
  }
  classList = {
    contains: (cls: string): boolean => this.hasClass(cls),
    toggle: (cls: string, force?: boolean): void => {
      const set = new Set(this.className.split(/\s+/).filter(Boolean));
      const next = force === undefined ? !set.has(cls) : force;
      if (next) set.add(cls); else set.delete(cls);
      this.className = Array.from(set).join(" ");
    },
    remove: (cls: string): void => {
      this.className = this.className.split(/\s+/).filter((c) => c && c !== cls).join(" ");
    },
  };
  addEventListener(type: string, fn: (e: Event) => void, opts?: AddEventListenerOptions | boolean): void {
    const capture = typeof opts === "boolean" ? opts : !!opts?.capture;
    const once = typeof opts === "object" && !!opts?.once;
    const list = this.listeners.get(type) || [];
    if (!list.some((e) => e.fn === fn && e.capture === capture)) list.push({ fn, once, capture });
    this.listeners.set(type, list);
  }
  removeEventListener(type: string, fn: (e: Event) => void, opts?: EventListenerOptions | boolean): void {
    const capture = typeof opts === "boolean" ? opts : !!opts?.capture;
    const list = this.listeners.get(type);
    if (!list) return;
    const next = list.filter((e) => !(e.fn === fn && e.capture === capture));
    if (next.length) this.listeners.set(type, next);
    else this.listeners.delete(type);
  }
  listenerCount(type: string): number {
    return (this.listeners.get(type) || []).length;
  }
  totalListenerCount(): number {
    let total = 0;
    for (const list of this.listeners.values()) total += list.length;
    return total;
  }
  dispatchEvent(event: Event): boolean {
    const path: ElementStub[] = [];
    for (let cur: ElementStub | null = this; cur; cur = cur.parent) path.push(cur);
    const ev = Object.create(event);
    Object.defineProperty(ev, "target", { value: this, configurable: true });
    let stopped = false, prevented = false;
    ev.stopPropagation = () => { stopped = true; };
    ev.preventDefault = () => { prevented = true; event.preventDefault(); };
    Object.defineProperty(ev, "defaultPrevented", { get: () => prevented || event.defaultPrevented });
    const run = (node: ElementStub, capture: boolean): void => {
      const list = (node.listeners.get(event.type) || []).slice();
      for (const entry of list) {
        if (entry.capture !== capture) continue;
        if (entry.once) node.removeEventListener(event.type, entry.fn, entry.capture);
        entry.fn(ev);
      }
    };
    for (let i = path.length - 1; i >= 1 && !stopped; i--) run(path[i]!, true);
    if (!stopped) { run(this, true); run(this, false); }
    if (event.bubbles) {
      for (let i = 1; i < path.length && !stopped; i++) run(path[i]!, false);
    }
    return !prevented;
  }
  append(...children: ElementStub[]): void {
    for (const child of children) {
      child.remove();
      child.parent = this;
      this.children.push(child);
    }
  }
  appendChild(child: ElementStub): ElementStub { this.append(child); return child; }
  insertBefore(child: ElementStub, ref: ElementStub | null): ElementStub {
    if (!ref) return this.appendChild(child);
    const idx = this.children.indexOf(ref);
    if (idx < 0) return this.appendChild(child);
    child.parent = this;
    this.children.splice(idx, 0, child);
    return child;
  }
  get lastChild(): ElementStub | undefined { return this.children.at(-1); }
  setAttribute(k: string, v: string): void { this.attrs.set(k, v); }
  getAttribute(k: string): string | null { return this.attrs.get(k) ?? null; }
  hasAttribute(k: string): boolean { return this.attrs.has(k); }
  removeAttribute(k: string): void { this.attrs.delete(k); }
  hasClass(cls: string): boolean { return this.className.split(/\s+/).filter(Boolean).includes(cls); }
  matches(selector: string): boolean {
    if (selector.includes(",")) {
      return selector.split(",").some((part) => this.matches(part.trim()));
    }
    if (selector === ":disabled") return this.disabled;
    if (selector === "dialog:not([open])") return this.tagName === "DIALOG" && !this.open;
    if (selector.startsWith(".")) return this.hasClass(selector.slice(1));
    if (selector.startsWith("[") && selector.endsWith("]")) return this.attrs.has(selector.slice(1, -1));
    return this.tagName === selector.toUpperCase();
  }
  closest(selector: string): ElementStub | null {
    for (let cur: ElementStub | null = this; cur; cur = cur.parentElement) {
      if (cur.matches(selector)) return cur;
    }
    return null;
  }
  contains(child: ElementStub | null): boolean {
    for (let cur: ElementStub | null = child; cur; cur = cur.parent) if (cur === this) return true;
    return false;
  }
  setPointerCapture(id: number): void { this.pointerCaptures++; this.capturedPointers.add(id); }
  hasPointerCapture(id: number): boolean { return this.capturedPointers.has(id); }
  releasePointerCapture(id: number): void { this.capturedPointers.delete(id); }
  get parentElement(): ElementStub | null {
    return this.parent && this.parent.tagName !== "DOCUMENT" ? this.parent : null;
  }
  get isConnected(): boolean {
    for (let cur: ElementStub | null = this; cur; cur = cur.parent) {
      if (cur.tagName === "BODY" || cur.tagName === "DOCUMENT") return true;
    }
    return false;
  }
  focus(opts?: unknown): void { this.focusCalls.push(opts); this.onFocus?.(opts); }
  blur(): void {}
  remove(): void {
    if (!this.parent) return;
    this.parent.children = this.parent.children.filter((c) => c !== this);
    this.parent = null;
  }
  getContext() {
    const owner = this;
    const ops = this.canvasOps;
    const rec = (op: string) => (...args: unknown[]) => {
      if (op === "drawImage") owner.drawHook?.(args);
      const entry: CanvasOp = { op, args };
      if (op === "stroke") {
        entry.strokeStyle = owner.ctxStrokeStyle;
        entry.lineWidth = owner.ctxLineWidth;
      } else if (op === "fill") {
        entry.fillStyle = owner.ctxFillStyle;
      }
      ops.push(entry);
    };
    return {
      get fillStyle() { return owner.ctxFillStyle; },
      set fillStyle(v: string) { owner.ctxFillStyle = v; },
      get strokeStyle() { return owner.ctxStrokeStyle; },
      set strokeStyle(v: string) { owner.ctxStrokeStyle = v; },
      get lineWidth() { return owner.ctxLineWidth; },
      set lineWidth(v: number) { owner.ctxLineWidth = v; },
      get lineCap() { return owner.ctxLineCap; },
      set lineCap(v: string) { owner.ctxLineCap = v; },
      get lineJoin() { return owner.ctxLineJoin; },
      set lineJoin(v: string) { owner.ctxLineJoin = v; },
      save: rec("save"),
      restore: rec("restore"),
      setTransform: rec("setTransform"),
      clearRect: rec("clearRect"),
      beginPath: rec("beginPath"),
      rect: rec("rect"),
      clip: rec("clip"),
      translate: rec("translate"),
      scale: rec("scale"),
      moveTo: rec("moveTo"),
      lineTo: rec("lineTo"),
      quadraticCurveTo: rec("quadraticCurveTo"),
      stroke: rec("stroke"),
      arc: rec("arc"),
      fill: rec("fill"),
      drawImage: rec("drawImage"),
    };
  }
  toBlob(done: (blob: Blob) => void): void {
    const blob = this.blobFactory ? this.blobFactory() : new Blob(["png"], { type: "image/png" });
    if (this.onToBlob) { this.onToBlob(done, blob); return; }
    queueMicrotask(() => done(blob));
  }
}

function findByClass(root: ElementStub, cls: string): ElementStub | null {
  if (root.hasClass(cls)) return root;
  for (const child of root.children) {
    const hit = findByClass(child, cls);
    if (hit) return hit;
  }
  return null;
}

function findByAttr(root: ElementStub, attr: string, val?: string): ElementStub | null {
  const got = root.getAttribute(attr);
  if (got !== null && (val === undefined || got === val)) return root;
  for (const child of root.children) {
    const hit = findByAttr(child, attr, val);
    if (hit) return hit;
  }
  return null;
}

function sizedPng(bytes: number): Blob {
  const blob = new Blob(["png"], { type: "image/png" });
  Object.defineProperty(blob, "size", { value: bytes, configurable: true });
  return blob;
}

function pointer(target: ElementStub, type: string, x: number, y: number): void {
  const event = new Event(type, { cancelable: true, bubbles: true });
  Object.assign(event, { pointerId: 1, isPrimary: true, pointerType: "mouse", button: 0, clientX: x, clientY: y });
  target.dispatchEvent(event);
}

type ShellView = { wsCameraKey?: (ev: KeyboardEvent) => void };

function keydown(view: ShellView, key: string, opts?: Record<string, unknown>): boolean {
  const ev = new Event("keydown", { cancelable: true, bubbles: true });
  Object.assign(ev, { key }, opts);
  assert.ok(view.wsCameraKey, "the shell must own the early key handler while reviewing");
  view.wsCameraKey(ev as KeyboardEvent);
  return ev.defaultPrevented;
}

function clickEl(el: ElementStub): void {
  el.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
}

function createHarness(opts?: {
  view?: { innerWidth: number; innerHeight: number; devicePixelRatio?: number };
  viewport?: { width: number; height: number };
  natural?: { width: number; height: number };
  snapshot?: FrozenDOM | null;
  blobSize?: () => number;
  deferAck?: boolean;
  deferToBlob?: boolean;
  copy?: { mac?: boolean; write?: (payload: CameraCopyRequest) => Promise<CameraCopyResult> };
  setup?: (ctx: {
    doc: ElementStub & { defaultView: EventTarget; body: ElementStub; documentElement: ElementStub; activeElement: ElementStub | null };
    body: ElementStub;
  }) => void;
  onDialogClose?: (ctx: {
    doc: ElementStub & { defaultView: EventTarget; body: ElementStub; documentElement: ElementStub; activeElement: ElementStub | null };
    body: ElementStub;
    layer: ElementStub;
  }) => void;
}) {
  const body = new ElementStub("body");
  const documentElement = new ElementStub("html");
  const elements: ElementStub[] = [];
  const drawCalls: unknown[][] = [];
  const toasts: string[] = [];
  const toastKinds: (string | undefined)[] = [];
  const copyWrites: CameraCopyRequest[] = [];
  const closedReasons: string[] = [];
  const attachedSpecs: CaptureSpec[] = [];
  const viewListeners = new Map<string, Set<EventListenerOrEventListenerObject>>();
  const attempts: { request: CameraApply; signal: AbortSignal; sendAndSteer: boolean; reply: (ack: CameraReply) => void }[] = [];
  const pendingBlobs: (() => void)[] = [];
  const timers = new Map<number, { fire: () => void; delay: number }>();
  let nextTimer = 0;
  const rawView: EventTarget & ShellView = new EventTarget();
  const view = Object.assign(rawView, {
    innerWidth: opts?.view?.innerWidth ?? 100,
    innerHeight: opts?.view?.innerHeight ?? 100,
    devicePixelRatio: opts?.view?.devicePixelRatio ?? 1,
    requestAnimationFrame: () => 1,
    cancelAnimationFrame() {},
    setTimeout(fire: () => void, delay: number) {
      timers.set(++nextTimer, { fire, delay });
      return nextTimer;
    },
    clearTimeout(id: number) { timers.delete(id); },
    addEventListener(type: string, fn: EventListenerOrEventListenerObject | null, options?: boolean | AddEventListenerOptions) {
      if (fn) {
        let set = viewListeners.get(type);
        if (!set) { set = new Set(); viewListeners.set(type, set); }
        set.add(fn);
      }
      EventTarget.prototype.addEventListener.call(rawView, type, fn, options);
    },
    removeEventListener(type: string, fn: EventListenerOrEventListenerObject | null, options?: boolean | EventListenerOptions) {
      if (fn) viewListeners.get(type)?.delete(fn);
      EventTarget.prototype.removeEventListener.call(rawView, type, fn, options);
    },
    listenerCount(type?: string): number {
      if (type) return viewListeners.get(type)?.size ?? 0;
      let total = 0;
      for (const s of viewListeners.values()) total += s.size;
      return total;
    },
  });
  const doc = Object.assign(new ElementStub("document"), {
    defaultView: view,
    body,
    documentElement,
    activeElement: null as ElementStub | null,
    createElement(tag: string) {
      const el = new ElementStub(tag, {
        onDraw: (args) => drawCalls.push(args),
        makeBlob: () => (opts?.blobSize ? sizedPng(opts.blobSize()) : new Blob(["png"], { type: "image/png" })),
        onToBlob: opts?.deferToBlob ? (done, blob) => { pendingBlobs.push(() => done(blob)); } : undefined,
      });
      el.ownerDocument = doc;
      if (tag === "img" && opts?.natural) {
        el.naturalWidth = opts.natural.width;
        el.naturalHeight = opts.natural.height;
      }
      if (tag === "dialog" && opts?.onDialogClose) {
        el.onCloseDialog = () => opts.onDialogClose!({ doc, body, layer: el });
      }
      elements.push(el);
      return el;
    },
  });
  body.ownerDocument = doc;
  documentElement.ownerDocument = doc;
  opts?.setup?.({ doc, body });
  const host: CameraReviewHost = {
    attach(request, signal, sendAndSteer) {
      attachedSpecs.push(request.spec);
      return new Promise<CameraReply>((reply) => {
        attempts.push({ request, signal, sendAndSteer, reply });
        if (!opts?.deferAck) reply({ ok: true, reason: "" });
      });
    },
  };
  const viewport = opts?.viewport ?? { width: 100, height: 100 };
  const overlay = openFrozenOverlay({
    doc: doc as unknown as Document,
    frozen: {
      id: "capture",
      source: "main",
      label: "Main",
      viewport,
      png: new Blob(["png"], { type: "image/png" }),
      snapshot: opts?.snapshot ?? null,
      ...(opts?.copy ? {
        copy: {
          mac: !!opts.copy.mac,
          write: (payload: CameraCopyRequest) => {
            copyWrites.push(payload);
            return opts.copy!.write ? opts.copy!.write(payload) : Promise.resolve<CameraCopyResult>({ ok: true });
          },
        },
      } : {}),
    },
    recipient: "Receiver",
    host,
    t: (key) => key,
    toast: (text, kind) => { toasts.push(text); toastKinds.push(kind); },
    onClose: (reason) => { closedReasons.push(reason); },
  });
  const layer = overlay.layer as unknown as ElementStub;
  const img = findByClass(layer, "wcam-img")!;
  const bar = findByClass(layer, "wcam-bar")!;
  const full = findByClass(layer, "wcam-full")!;
  const closeBtn = findByClass(layer, "wcam-x")!;
  const box = findByClass(layer, "pv-rc-box")!;
  return {
    overlay, doc, view, body, layer, img, bar, full, closeBtn, box, drawCalls, toasts, toastKinds, copyWrites, closedReasons, attachedSpecs,
    attempts, timers, pendingBlobs,
    expireAck() {
      assert.equal(timers.size, 1);
      const [timer] = timers.values();
      assert.ok(timer);
      assert.equal(timer.delay, CAMERA_ACK_TIMEOUT_MS);
      assert.ok(Number.isFinite(timer.delay) && timer.delay > 0);
      timer.fire();
    },
    exportCanvases: () => elements.filter((e) => e.tagName === "CANVAS" && !e.hasClass("pv-rc-draw-canvas")),
    actionBtn: (action: string) => findByAttr(layer, "data-annotate-action", action)!,
    loadImage: () => img.dispatchEvent(new Event("load")),
  };
}

function assertFeedback(layer: ElementStub, message: string): void {
  const feedback = findByClass(layer, "wcam-feedback");
  assert.ok(layer.open && feedback);
  assert.equal(feedback.parent, layer, "feedback mounts directly inside the top-layer modal dialog");
  assert.equal(feedback.getAttribute("role"), "alert");
  assert.equal(feedback.textContent, message);
  assert.equal(findByClass(layer, "bpc-pop"), null, "no capture-note popover opens for window camera");
  for (let el: ElementStub | null = feedback; el; el = el.parent) assert.equal(el.hidden, false);
}

const flush = (): Promise<void> => new Promise((resolve) => setImmediate(resolve));

for (const scenario of ["hit", "partial-hit", "empty", "partial-empty", "missing"] as const) {
  test("camera instant attach stores projection and conservative outcome without note popover: " + scenario, async () => {
    const hit = scenario === "hit" || scenario === "partial-hit";
    const snapshot: FrozenDOM | null = scenario === "missing" ? null : {
      viewport: { width: 100, height: 100 }, partial: scenario.startsWith("partial"), truncated: false,
      nodes: hit ? [{ id: 1, parent: null, segment: "button#save", text: "Save", rank: 1,
        rect: { x: 10, y: 10, width: 20, height: 20 }, textRect: { x: 12, y: 12, width: 5, height: 5 } }] : [],
    };
    const h = createHarness({ snapshot });
    try {
      h.loadImage();
      pointer(h.layer, "pointerdown", 0, 0);
      pointer(h.layer, "pointermove", 50, 50);
      pointer(h.layer, "pointerup", 50, 50);
      assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
      assert.equal(findByClass(h.layer, "bpc-pop"), null);

      const attachBtn = h.actionBtn("next");
      assert.equal(attachBtn.title, "js.camera.annotate.attach.title");
      assert.equal(attachBtn.getAttribute("aria-label"), "js.camera.annotate.attach.title");
      assert.equal(findByClass(attachBtn, "pv-rc-abtn-lbl")?.textContent, "js.camera.note.attach");

      if (scenario === "hit") keydown(h.view, "Enter");
      else clickEl(attachBtn);
      await flush();
      assert.equal(h.toasts.length, 0);
      assert.equal(h.attachedSpecs.length, 1);
      assert.equal(h.attempts[0]?.sendAndSteer, false);
      const spec = h.attachedSpecs[0]!;
      assert.equal(spec.note, "");
      assert.equal(spec.lineage, null);
      assert.equal(spec.context.source, "main");
      assert.equal(spec.lineageState, hit ? "ok" : scenario === "empty" ? "empty" : "unavailable");
      if (hit) assert.deepEqual(spec.projection!.items, [{ selector: "button#save", text: "Save" }]);
      else assert.equal(spec.projection, null);
      assert.deepEqual(h.closedReasons, ["applied"]);
    } finally { h.overlay.close("test-cleanup"); }
  });
}

test("full-window button is placed before close, disabled until load, and attaches immediately bypassing Step 2", async () => {
  const snapshot: FrozenDOM = {
    viewport: { width: 640, height: 400 },
    partial: false,
    truncated: false,
    nodes: [
      { id: 1, parent: null, segment: "header#top", text: "Header", rank: 1,
        rect: { x: 10, y: 10, width: 200, height: 40 }, textRect: { x: 12, y: 14, width: 60, height: 20 } },
      { id: 2, parent: null, segment: "footer#bot", text: "Footer", rank: 2,
        rect: { x: 20, y: 360, width: 300, height: 30 }, textRect: { x: 24, y: 364, width: 60, height: 18 } },
    ],
  };
  const h = createHarness({
    view: { innerWidth: 800, innerHeight: 600 },
    viewport: { width: 640, height: 400 },
    natural: { width: 1280, height: 800 },
    snapshot,
  });
  try {
    const barClasses = h.bar.children.map((c) => c.className);
    assert.deepEqual(barClasses, ["wcam-src", "wcam-full", "wcam-x"]);
    assert.equal(h.full.tagName, "BUTTON");
    assert.equal(h.full.type, "button");
    assert.equal(h.full.textContent, "js.camera.overlay.full");
    assert.equal(h.full.disabled, true, "disabled before image loads");

    // Clicking before image load is a no-op.
    clickEl(h.full);
    await flush();
    assert.equal(h.drawCalls.length, 0);
    assert.equal(h.attachedSpecs.length, 0);

    h.loadImage();
    assert.equal(h.full.disabled, false, "enabled after image loads");

    clickEl(h.full);
    await flush();

    assert.equal(h.layer.getAttribute("data-annotate-mode"), null, "full-window attach bypasses Step 2");
    assert.equal(h.drawCalls.length, 1);
    assert.deepEqual(h.drawCalls[0]!.slice(1), [0, 0, 1280, 800, 0, 0, 1280, 800]);
    assert.equal(h.toasts.length, 0);
    assert.equal(h.attachedSpecs.length, 1);
    assert.equal(h.attempts[0]?.sendAndSteer, false);
    const spec = h.attachedSpecs[0]!;
    const fullViewport = { x: 0, y: 0, width: 640, height: 400 };
    assert.deepEqual(spec.rect, fullViewport);
    assert.deepEqual(spec.context, regionContext(snapshot, fullViewport, "main"));
    assert.equal(spec.note, "");
    assert.deepEqual(h.closedReasons, ["applied"]);
  } finally { h.overlay.close("test-cleanup"); }
});

for (const mode of ["crop", "full-window"] as const) {
  test("oversized " + mode + " shows modal size alert preserving overlay/annotations and accepts smaller resize/redraw", async () => {
    let nextSize = CAPTURE_IMAGE_MAX_BYTES + 1;
    const h = createHarness({ blobSize: () => nextSize });
    try {
      h.loadImage();
      if (mode === "crop") {
        pointer(h.layer, "pointerdown", 0, 0);
        pointer(h.layer, "pointermove", 80, 80);
        pointer(h.layer, "pointerup", 80, 80);
        assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
        // Draw a stroke to verify annotations survive oversize refusal.
        pointer(h.layer, "pointerdown", 20, 20);
        pointer(h.layer, "pointermove", 50, 50);
        pointer(h.layer, "pointerup", 50, 50);
        assert.equal(h.actionBtn("undo").disabled, false);
        clickEl(h.actionBtn("next"));
      } else {
        clickEl(h.full);
      }
      await flush();

      assertFeedback(h.layer, "js.camera.apply.toolarge");
      assert.equal(h.attachedSpecs.length, 0, "addPreviewRegionCapture not called for oversized PNG");
      assert.equal(h.closedReasons.length, 0, "overlay remains open");
      assert.equal(h.full.disabled, false);
      assert.equal(h.actionBtn("next").disabled, false);

      nextSize = 2048;

      if (mode === "crop") {
        assert.equal(h.box.hidden, false, "selection box preserved after oversize refusal");
        assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
        assert.equal(h.actionBtn("undo").disabled, false, "drawn annotation preserved");
        // Toggle Adjust region, shrink via SE handle (clears alert), then click Attach
        clickEl(h.actionBtn("adjust"));
        assert.equal(h.layer.getAttribute("data-annotate-mode"), "adjust");
        const se = findByAttr(h.box, "data-handle", "se")!;
        pointer(se, "pointerdown", 80, 80);
        pointer(h.layer, "pointermove", 40, 40);
        pointer(h.layer, "pointerup", 40, 40);
        assert.equal(findByClass(h.layer, "wcam-feedback")?.textContent, "", "mutation clears prior alert");
        clickEl(h.actionBtn("next"));
      } else {
        // After full-window oversize refusal, dragging directly on the overlay draws a smaller region.
        pointer(h.layer, "pointerdown", 10, 10);
        pointer(h.layer, "pointermove", 40, 40);
        pointer(h.layer, "pointerup", 40, 40);
        assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
        assert.equal(findByClass(h.layer, "wcam-feedback")?.textContent, "", "redraw clears prior alert");
        clickEl(h.actionBtn("next"));
      }
      await flush();

      assert.equal(h.attachedSpecs.length, 1);
      assert.equal(h.attachedSpecs[0]!.image.size, 2048);
      assert.equal(h.attachedSpecs[0]!.note, "");
      assert.deepEqual(h.closedReasons, ["applied"]);
    } finally { h.overlay.close("test-cleanup"); }
  });
}

test("PNG at exact CAPTURE_IMAGE_MAX_BYTES limit is accepted", async () => {
  assert.equal(CAPTURE_IMAGE_MAX_BYTES, 10 * 1024 * 1024);
  const h = createHarness({ blobSize: () => CAPTURE_IMAGE_MAX_BYTES });
  try {
    h.loadImage();
    clickEl(h.full);
    await flush();
    assert.deepEqual(h.toasts, []);
    assert.equal(h.attachedSpecs.length, 1);
    assert.equal(h.attachedSpecs[0]!.image.size, CAPTURE_IMAGE_MAX_BYTES);
    assert.deepEqual(h.closedReasons, ["applied"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("bar pointerdown does not start a drag, full-window ignored mid-drag, and Escape cancels Step 2", async () => {
  const h = createHarness();
  try {
    h.loadImage();
    // Pointerdown inside .wcam-bar must not start a drag.
    pointer(h.full, "pointerdown", 90, 10);
    assert.equal(h.layer.getAttribute("data-drag"), null);
    assert.equal(h.layer.pointerCaptures, 0);
    pointer(h.layer, "pointermove", 40, 60);
    pointer(h.layer, "pointerup", 40, 60);
    assert.equal(h.box.hidden, true);
    assert.equal(h.attachedSpecs.length, 0);

    // Drag-to-crop still works, and clicking .wcam-full mid-drag is a no-op.
    pointer(h.layer, "pointerdown", 10, 10);
    assert.equal(h.layer.getAttribute("data-drag"), "draw");
    clickEl(h.full);
    await flush();
    assert.equal(h.drawCalls.length, 0, "selectFull ignored while dragging");

    pointer(h.layer, "pointermove", 50, 50);
    pointer(h.layer, "pointerup", 50, 50);
    assert.equal(h.box.hidden, false);
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");

    // Escape in Step 2 Draw mode closes with cancel without attaching.
    keydown(h.view, "Escape");
    assert.deepEqual(h.closedReasons, ["cancel"]);
    assert.equal(h.attachedSpecs.length, 0);
  } finally { h.overlay.close("test-cleanup"); }
});

test("Step 2 Draw mode draws strokes without moving selection and composites at natural/DPR scale on Attach", async () => {
  const h = createHarness({
    view: { innerWidth: 100, innerHeight: 100, devicePixelRatio: 2 },
    viewport: { width: 100, height: 100 },
    natural: { width: 200, height: 200 },
  });
  try {
    h.loadImage();
    pointer(h.layer, "pointerdown", 10, 10);
    pointer(h.layer, "pointermove", 60, 60);
    pointer(h.layer, "pointerup", 60, 60);

    const boxPos = { left: h.box.style.left, top: h.box.style.top, width: h.box.style.width, height: h.box.style.height };
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");

    // Dragging inside selection draws a stroke instead of moving the box
    pointer(h.layer, "pointerdown", 20, 20);
    assert.equal(h.layer.getAttribute("data-drag"), null);
    pointer(h.layer, "pointermove", 40, 30);
    pointer(h.layer, "pointermove", 50, 50);
    pointer(h.layer, "pointerup", 50, 50);
    assert.deepEqual(
      { left: h.box.style.left, top: h.box.style.top, width: h.box.style.width, height: h.box.style.height },
      boxPos,
      "selection box must not move in Draw mode",
    );

    clickEl(h.actionBtn("next"));
    await flush();

    const exportCanvas = h.exportCanvases().at(-1)!;
    assert.equal(exportCanvas.width, 100);
    assert.equal(exportCanvas.height, 100);
    const ops = exportCanvas.canvasOps;
    assert.equal(ops[0]?.op, "drawImage");
    assert.ok(ops.some((o) => o.op === "save"));
    assert.deepEqual(ops.find((o) => o.op === "rect")?.args, [0, 0, 100, 100]);
    assert.deepEqual(ops.find((o) => o.op === "scale")?.args, [1, 1]);
    assert.deepEqual(ops.find((o) => o.op === "translate")?.args, [-20, -20]);
    // Natural size is 2x display size -> default width 4 CSS px scales to 8 natural px.
    assert.ok(ops.some((o) => o.op === "stroke" && o.lineWidth === 8 && o.strokeStyle === "#FF3B30"));
    assert.ok(ops.some((o) => o.op === "quadraticCurveTo"));
    assert.equal(ops.at(-1)?.op, "restore");
    assert.deepEqual(h.closedReasons, ["applied"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("Adjust region restores move/resize keeping strokes anchored and follows Decision (3948)=c Escape rules", async () => {
  const h = createHarness({
    view: { innerWidth: 100, innerHeight: 100 },
    viewport: { width: 100, height: 100 },
    natural: { width: 200, height: 200 },
    deferAck: true,
  });
  try {
    h.loadImage();
    pointer(h.layer, "pointerdown", 10, 10);
    pointer(h.layer, "pointermove", 50, 50);
    pointer(h.layer, "pointerup", 50, 50);

    // Draw stroke at (20,20)-(40,40) CSS -> (40,40)-(80,80) natural
    pointer(h.layer, "pointerdown", 20, 20);
    pointer(h.layer, "pointermove", 40, 40);
    pointer(h.layer, "pointerup", 40, 40);

    assert.equal(h.actionBtn("undo").disabled, false);
    assert.equal(keydown(h.view, "z", { ctrlKey: true }), true);
    assert.equal(h.actionBtn("undo").disabled, true);
    assert.equal(keydown(h.view, "z", { metaKey: true, shiftKey: true }), true);
    assert.equal(h.actionBtn("undo").disabled, false);

    // Escape while actively drawing a second stroke is swallowed
    pointer(h.layer, "pointerdown", 25, 25);
    keydown(h.view, "Escape");
    assert.equal(h.closedReasons.length, 0);
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
    pointer(h.layer, "pointerup", 30, 30);

    // Toggle Adjust region -> interior move drag & SE handle resize work
    clickEl(h.actionBtn("adjust"));
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "adjust");

    pointer(h.layer, "pointerdown", 30, 30);
    assert.equal(h.layer.getAttribute("data-drag"), "move");
    // Escape while host dragging is swallowed
    keydown(h.view, "Escape");
    assert.equal(h.closedReasons.length, 0);
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "adjust");
    pointer(h.layer, "pointermove", 40, 40);
    pointer(h.layer, "pointerup", 40, 40);
    assert.equal(h.box.style.left, "20px");
    assert.equal(h.box.style.top, "20px");

    const se = findByAttr(h.box, "data-handle", "se")!;
    pointer(se, "pointerdown", 60, 60);
    assert.equal(h.layer.getAttribute("data-drag"), "se");
    pointer(h.layer, "pointermove", 70, 70);
    pointer(h.layer, "pointerup", 70, 70);
    assert.equal(h.box.style.width, "50px");
    assert.equal(h.box.style.height, "50px");

    // Escape from Adjust -> Draw, then re-enter Adjust and verify Escape -> Draw -> Escape -> cancel
    keydown(h.view, "Escape");
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
    assert.equal(h.closedReasons.length, 0);

    assert.ok(h.doc.documentElement.hasAttribute("data-wcam-open"));

    // Export renders strokes anchored in source coordinates while crop shifted to (40, 40) natural
    clickEl(h.actionBtn("next"));
    await flush();
    const exportCanvas = h.exportCanvases().at(-1)!;
    assert.deepEqual(exportCanvas.canvasOps.find((o) => o.op === "translate")?.args, [-40, -40]);
    assert.deepEqual(exportCanvas.canvasOps.find((o) => o.op === "moveTo")?.args, [40, 40]);

    // Escape while attach is in-flight closes with cancel.
    keydown(h.view, "Escape");
    assert.equal(h.doc.documentElement.hasAttribute("data-wcam-open"), false);
    assert.deepEqual(h.closedReasons, ["cancel"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("titlebar drag suppression follows the camera dialog independently of memo and command overlays", () => {
  for (const exit of ["cancel", "close", "button", "decode", "reset"] as const) {
    const h = createHarness({ setup: ({ doc }) => {
      doc.documentElement.className = "rail-open";
      doc.documentElement.setAttribute("data-cq-open", "1");
    } });
    const root = h.doc.documentElement;
    assert.ok(h.layer.open && h.layer.hasAttribute("data-wcam-layer"));
    assert.ok(root.hasAttribute("data-wcam-open"));
    switch (exit) {
      case "cancel": h.layer.dispatchEvent(new Event("cancel", { cancelable: true })); break;
      case "close": h.layer.close(); h.layer.dispatchEvent(new Event("close")); break;
      case "button": clickEl(h.closeBtn); break;
      case "decode": h.img.dispatchEvent(new Event("error")); break;
      case "reset": h.overlay.close("cancel"); break;
    }
    assert.equal(h.layer.open, false, exit);
    assert.equal(root.hasAttribute("data-wcam-open"), false, exit);
    assert.ok(root.hasClass("rail-open"));
    assert.equal(root.getAttribute("data-cq-open"), "1");
  }
});

test("close() removes .pv-rc-draw-canvas, .pv-rc-atoolbar, and all listeners", () => {
  const h = createHarness();
  h.loadImage();
  pointer(h.layer, "pointerdown", 10, 10);
  pointer(h.layer, "pointermove", 50, 50);
  pointer(h.layer, "pointerup", 50, 50);

  assert.ok(findByClass(h.layer, "pv-rc-draw-canvas"));
  assert.ok(findByClass(h.layer, "pv-rc-atoolbar"));
  assert.ok(h.view.wsCameraKey);
  assert.ok(h.layer.totalListenerCount() > 0);
  assert.ok(h.view.listenerCount() > 0);
  assert.equal(h.full.listenerCount("click"), 1);

  h.overlay.close("cancel");

  assert.equal(findByClass(h.layer, "pv-rc-draw-canvas"), null);
  assert.equal(findByClass(h.layer, "pv-rc-atoolbar"), null);
  assert.equal(h.layer.parent, null);
  assert.equal(h.view.wsCameraKey, undefined);
  assert.equal(h.doc.totalListenerCount(), 0);
  assert.equal(h.layer.totalListenerCount(), 0);
  assert.equal(h.view.listenerCount(), 0);
  assert.equal(h.full.listenerCount("click"), 0);
  assert.equal(h.closeBtn.listenerCount("click"), 0);
});

async function startApply(h: ReturnType<typeof createHarness>, mode: "full" | "step2" = "full") {
  h.loadImage();
  const urls = [h.img.src];
  assert.ok(resolveObjectURL(h.img.src));
  if (mode === "step2") {
    pointer(h.layer, "pointerdown", 10, 10);
    pointer(h.layer, "pointermove", 60, 60);
    pointer(h.layer, "pointerup", 60, 60);
    pointer(h.layer, "pointerdown", 20, 20);
    pointer(h.layer, "pointermove", 45, 45);
    pointer(h.layer, "pointerup", 45, 45);
    clickEl(h.actionBtn("next"));
  } else {
    clickEl(h.full);
  }
  await flush();
  assert.equal(h.layer.tagName, "DIALOG");
  assert.ok(h.layer.open);
  assert.equal(h.attempts.length, 1);
  assert.equal(h.attempts[0]!.sendAndSteer, false);
  assert.equal(h.attempts[0]!.request.spec.note, "");
  assert.equal(h.layer.getAttribute("aria-busy"), "true");
  assert.equal(h.full.disabled, true);
  assert.deepEqual(h.closedReasons, []);
  return { ...h.attempts[0]!, urls };
}

test("Apply waits for success, guards re-entrant triggers, and releases object URL and timer on close", async () => {
  const h = createHarness({ deferAck: true });
  try {
    const first = await startApply(h, "step2");
    assert.equal(first.request.captureId, "capture");
    assert.ok(first.request.requestId);
    assert.equal(first.signal.aborted, false);
    assert.equal(h.timers.size, 1);
    assert.equal(h.actionBtn("next").disabled, true);
    // Re-entrant clicks, Enter, and drags while sending are ignored.
    clickEl(h.actionBtn("next"));
    keydown(h.view, "Enter");
    clickEl(h.full);
    pointer(h.layer, "pointerdown", 10, 10);
    assert.equal(h.layer.getAttribute("data-drag"), null);
    assert.equal(h.attempts.length, 1);

    first.reply({ ok: true, reason: "" });
    await flush();
    assert.equal(h.drawCalls.length, 1);
    assert.deepEqual(h.closedReasons, ["applied"]);
    assert.equal(h.timers.size, 0);
    assert.equal(h.layer.open, false);
    assert.equal(h.layer.parent, null);
    assert.equal(h.view.wsCameraKey, undefined);
    assert.equal(h.view.listenerCount(), 0);
    for (const url of first.urls) assert.equal(resolveObjectURL(url), undefined);
  } finally { h.overlay.close("test-cleanup"); }
});

for (const reason of ["unsupported", "invalid"] as const) {
  test("definitive refusal (" + reason + ") shows modal alert, preserves overlay/annotations, and gives next retry a fresh ID", async () => {
    const h = createHarness({ deferAck: true });
    try {
      const first = await startApply(h, "step2");
      first.reply({ ok: false, reason });
      await flush();
      assertFeedback(h.layer, "js.camera.apply.unsupported");
      assert.equal(h.timers.size, 0);
      assert.equal(h.full.disabled, false);
      assert.equal(h.actionBtn("next").disabled, false);
      assert.equal(h.actionBtn("undo").disabled, false, "drawn annotation preserved");
      assert.equal(h.layer.getAttribute("aria-busy"), null);
      assert.deepEqual(h.closedReasons, []);

      clickEl(h.actionBtn("next"));
      await flush();
      const second = h.attempts[1]!;
      assert.notEqual(second.request.requestId, first.request.requestId);
      assert.equal(h.drawCalls.length, 1, "reuses unchanged PNG crop on definitive refusal retry");

      second.reply({ ok: false, reason: "no-session" });
      await flush();
      assert.deepEqual(h.closedReasons, ["no-session"]);
      assert.deepEqual(h.toasts, ["js.camera.apply.nosession"]);
    } finally { h.overlay.close("test-cleanup"); }
  });
}

for (const mode of ["step2", "full"] as const) {
  for (const change of ["none", "mutate"] as const) {
    test("timeout in " + mode + " shows modal alert and handles " + change + " retry per Decision 6720", async () => {
      const h = createHarness({ deferAck: true });
      try {
        const first = await startApply(h, mode);
        const focusBefore = h.layer.focusCalls.length;
        h.expireAck();
        await flush();
        assert.equal(first.signal.aborted, true);
        assert.equal(h.timers.size, 0);
        assert.equal(h.layer.getAttribute("aria-busy"), null);
        assert.equal(h.full.disabled, false);
        assert.equal(h.layer.focusCalls.length, focusBefore + 1, "recoverable refusal refocuses modal layer for keyboard retry");
        assert.deepEqual(h.layer.focusCalls.at(-1), { preventScroll: true });
        assertFeedback(h.layer, "js.companion.messenger.action_timeout");

        if (change === "mutate") {
          if (mode === "step2") {
            // Drawing another stroke mutates annotations and invalidates retry identity.
            pointer(h.layer, "pointerdown", 25, 25);
            pointer(h.layer, "pointermove", 50, 35);
            pointer(h.layer, "pointerup", 50, 35);
            assert.equal(findByClass(h.layer, "wcam-feedback")?.textContent, "");
            clickEl(h.actionBtn("next"));
          } else {
            // Dragging a new crop after full-window timeout invalidates retry identity.
            pointer(h.layer, "pointerdown", 10, 10);
            pointer(h.layer, "pointermove", 60, 60);
            pointer(h.layer, "pointerup", 60, 60);
            assert.equal(findByClass(h.layer, "wcam-feedback")?.textContent, "");
            clickEl(h.actionBtn("next"));
          }
        } else {
          if (mode === "step2") keydown(h.view, "Enter");
          else clickEl(h.full);
        }
        await flush();

        const second = h.attempts[1]!;
        assert.equal(second.request.captureId, "capture");
        assert.notEqual(first.signal, second.signal);
        assert.equal(second.signal.aborted, false);
        if (change === "none") {
          assert.equal(second.request, first.request);
          assert.equal(second.request.requestId, first.request.requestId);
          assert.equal(second.request.spec, first.request.spec);
          assert.equal(h.drawCalls.length, 1, "unchanged retry does not re-run produce()/crop()");
        } else {
          assert.notEqual(second.request.requestId, first.request.requestId);
          assert.equal(h.drawCalls.length, 2, "mutated retry re-runs produce()/crop()");
          assert.deepEqual(second.request.spec.rect, { x: 10, y: 10, width: 50, height: 50 });
        }

        // Late completion of first attempt is ignored while second is pending.
        first.reply({ ok: true, reason: "" });
        await flush();
        assert.deepEqual(h.closedReasons, []);
        assert.equal(h.layer.getAttribute("aria-busy"), "true");

        second.reply({ ok: true, reason: "" });
        await flush();
        assert.deepEqual(h.closedReasons, ["applied"]);
        assert.equal(h.timers.size, 0);
      } finally { h.overlay.close("test-cleanup"); }
    });
  }
}

test("switching from Step 2 timeout to Full window invalidates retry and produces a fresh full-window request", async () => {
  const h = createHarness({ deferAck: true });
  try {
    const first = await startApply(h, "step2");
    h.expireAck();
    await flush();
    assertFeedback(h.layer, "js.companion.messenger.action_timeout");

    clickEl(h.full);
    await flush();
    const second = h.attempts[1]!;
    assert.notEqual(second.request.requestId, first.request.requestId);
    assert.deepEqual(second.request.spec.rect, { x: 0, y: 0, width: 100, height: 100 });
    assert.equal(h.drawCalls.length, 2);

    second.reply({ ok: true, reason: "" });
    await flush();
    assert.deepEqual(h.closedReasons, ["applied"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("native dialog cancel and Escape in Adjust during in-flight attach abort cleanly", async () => {
  for (const trigger of ["dialog-cancel", "escape-from-adjust"] as const) {
    const h = createHarness({ deferAck: true });
    try {
      h.loadImage();
      pointer(h.layer, "pointerdown", 10, 10);
      pointer(h.layer, "pointermove", 60, 60);
      pointer(h.layer, "pointerup", 60, 60);
      if (trigger === "escape-from-adjust") clickEl(h.actionBtn("adjust"));
      clickEl(h.actionBtn("next"));
      await flush();
      const first = h.attempts[0]!;
      assert.equal(h.layer.getAttribute("aria-busy"), "true");

      if (trigger === "dialog-cancel") {
        const cancel = new Event("cancel", { cancelable: true });
        h.layer.dispatchEvent(cancel);
        assert.ok(cancel.defaultPrevented);
      } else {
        assert.equal(keydown(h.view, "Escape"), true);
      }
      assert.equal(first.signal.aborted, true);
      first.reply({ ok: true, reason: "" });
      await flush();
      assert.deepEqual(h.closedReasons, ["cancel"]);
      assert.equal(h.timers.size, 0);
      assert.equal(h.layer.open, false);
      assert.equal(h.view.listenerCount(), 0);
    } finally { h.overlay.close("test-cleanup"); }
  }
});

test("in-flight attach freezes annotation undo/redo shortcuts and toolbar buttons until recoverable refusal", async () => {
  const h = createHarness({ deferAck: true });
  try {
    h.loadImage();
    pointer(h.layer, "pointerdown", 10, 10);
    pointer(h.layer, "pointermove", 70, 70);
    pointer(h.layer, "pointerup", 70, 70);
    // Draw a stroke in Step 2 so undo and clear are enabled before attach.
    pointer(h.layer, "pointerdown", 20, 20);
    pointer(h.layer, "pointermove", 55, 45);
    pointer(h.layer, "pointerup", 55, 45);
    assert.equal(h.actionBtn("undo").disabled, false);
    assert.equal(h.actionBtn("clear").disabled, false);

    clickEl(h.actionBtn("next"));
    await flush();
    const first = h.attempts[0]!;
    assert.equal(h.layer.getAttribute("aria-busy"), "true");
    for (const action of ["pen", "eraser", "undo", "redo", "clear", "adjust", "next"]) {
      assert.equal(h.actionBtn(action).disabled, true, `${action} must be disabled while attach is in flight`);
    }

    // Keyboard undo/redo and synthetic button activation must not mutate strokes or clear aria-busy.
    assert.equal(keydown(h.view, "z", { ctrlKey: true }), true);
    assert.equal(keydown(h.view, "z", { metaKey: true }), true);
    assert.equal(keydown(h.view, "y", { ctrlKey: true }), true);
    clickEl(h.actionBtn("undo"));
    clickEl(h.actionBtn("clear"));
    clickEl(h.actionBtn("adjust"));
    assert.equal(h.layer.getAttribute("aria-busy"), "true");
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
    assert.equal(h.attempts.length, 1);

    // Recoverable timeout re-enables editing buttons and shortcuts (and stroke still exists to undo).
    h.expireAck();
    await flush();
    assert.equal(h.layer.getAttribute("aria-busy"), null);
    assert.equal(h.actionBtn("undo").disabled, false);
    assert.equal(h.actionBtn("clear").disabled, false);
    assert.equal(h.actionBtn("next").disabled, false);

    // Undo now mutates annotations and invalidates retry identity for the next attach.
    assert.equal(keydown(h.view, "z", { ctrlKey: true }), true);
    assert.equal(h.actionBtn("undo").disabled, true);
    clickEl(h.actionBtn("next"));
    await flush();
    assert.equal(h.attempts.length, 2);
    assert.notEqual(h.attempts[1]!.request.requestId, first.request.requestId);
    h.attempts[1]!.reply({ ok: true, reason: "" });
    await flush();
    assert.deepEqual(h.closedReasons, ["applied"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("pending canvas.toBlob phase guards re-entry, drags, and undo, and Escape cancels without late attach", async () => {
  const h = createHarness({ deferToBlob: true, deferAck: true });
  try {
    h.loadImage();
    pointer(h.layer, "pointerdown", 10, 10);
    pointer(h.layer, "pointermove", 70, 70);
    pointer(h.layer, "pointerup", 70, 70);
    pointer(h.layer, "pointerdown", 20, 20);
    pointer(h.layer, "pointermove", 55, 45);
    pointer(h.layer, "pointerup", 55, 45);

    clickEl(h.actionBtn("next"));
    await flush();
    assert.equal(h.pendingBlobs.length, 1, "crop is paused inside toBlob");
    assert.equal(h.attempts.length, 0, "attach has not started yet");
    assert.equal(h.layer.getAttribute("aria-busy"), "true");
    assert.equal(h.full.disabled, true);
    assert.equal(h.actionBtn("next").disabled, true);
    assert.equal(h.actionBtn("undo").disabled, true);

    // Repeated triggers, pointer drags, and Ctrl+Z are blocked while pending.
    clickEl(h.actionBtn("next"));
    clickEl(h.full);
    keydown(h.view, "Enter");
    keydown(h.view, "z", { ctrlKey: true });
    pointer(h.layer, "pointerdown", 5, 5);
    pointer(h.layer, "pointermove", 90, 90);
    pointer(h.layer, "pointerup", 90, 90);
    assert.equal(h.pendingBlobs.length, 1);
    assert.equal(h.attempts.length, 0);

    // Escape cancels cleanly; releasing the deferred toBlob callback afterward never triggers attach.
    assert.equal(keydown(h.view, "Escape"), true);
    assert.deepEqual(h.closedReasons, ["cancel"]);
    h.pendingBlobs[0]!();
    await flush();
    assert.equal(h.attempts.length, 0);
  } finally { h.overlay.close("test-cleanup"); }
});

test("IME Escape stays ignored while normal Escape cancels after timeout", async () => {
  const h = createHarness({ deferAck: true });
  try {
    await startApply(h, "full");
    h.expireAck();
    await flush();
    keydown(h.view, "Escape", { isComposing: true });
    assert.deepEqual(h.closedReasons, []);
    assert.equal(keydown(h.view, "Escape"), true);
    assert.deepEqual(h.closedReasons, ["cancel"]);
    assert.equal(h.view.wsCameraKey, undefined);
  } finally { h.overlay.close("test-cleanup"); }
});

test("close('applied') skips opener focus restoration so shell can focus pinned composer", async () => {
  let btn!: ElementStub;
  const h = createHarness({
    setup: ({ doc, body }) => {
      btn = new ElementStub("button");
      btn.ownerDocument = doc;
      btn.onFocus = () => { doc.activeElement = btn; };
      body.appendChild(btn);
      doc.activeElement = btn;
    },
    onDialogClose: ({ doc, body }) => {
      doc.activeElement = body;
    },
  });
  try {
    h.loadImage();
    clickEl(h.full);
    await flush();
    assert.deepEqual(h.closedReasons, ["applied"]);
    assert.deepEqual(btn.focusCalls, [], "applied close must not restore focus back to shell opener");
  } finally { h.overlay.close("test-cleanup"); }
});

function createFrameFixture(doc: ElementStub & { activeElement: ElementStub | null }) {
  const iframe = new ElementStub("iframe");
  iframe.ownerDocument = doc;
  const innerWin = {};
  const innerBody = new ElementStub("body");
  const innerHtml = new ElementStub("html");
  const innerDoc = Object.assign(new ElementStub("document"), {
    defaultView: innerWin as unknown,
    body: innerBody,
    documentElement: innerHtml,
    activeElement: null as ElementStub | null,
  });
  innerBody.ownerDocument = innerDoc;
  innerHtml.ownerDocument = innerDoc;
  const innerEditor = new ElementStub("div");
  innerEditor.isContentEditable = true;
  innerEditor.ownerDocument = innerDoc;
  innerBody.appendChild(innerEditor);

  iframe.contentWindow = innerWin;
  iframe.contentDocument = innerDoc;
  iframe.onFocus = () => { doc.activeElement = iframe; };
  innerEditor.onFocus = () => {
    innerDoc.activeElement = innerEditor;
    doc.activeElement = iframe;
  };
  return { iframe, innerWin, innerDoc, innerBody, innerEditor };
}

for (const uaTarget of ["body", "opener"] as const) {
  test("Escape restores iframe innerFocus when UA leaves focus on " + uaTarget, () => {
    let fixture!: ReturnType<typeof createFrameFixture>;
    const h = createHarness({
      setup: ({ doc, body }) => {
        fixture = createFrameFixture(doc);
        const modal = new ElementStub("dialog");
        modal.open = true;
        modal.ownerDocument = doc;
        modal.appendChild(fixture.iframe);
        body.appendChild(modal);
        doc.activeElement = fixture.iframe;
        fixture.innerDoc.activeElement = fixture.innerEditor;
      },
      onDialogClose: ({ doc, body }) => {
        fixture.innerDoc.activeElement = fixture.innerBody;
        doc.activeElement = uaTarget === "body" ? body : fixture.iframe;
      },
    });
    try {
      assert.equal(keydown(h.view, "Escape"), true);
      assert.deepEqual(h.closedReasons, ["cancel"]);
      assert.deepEqual(fixture.innerEditor.focusCalls, [{ preventScroll: true }]);
      assert.equal(h.doc.activeElement, fixture.iframe);
      assert.equal(fixture.innerDoc.activeElement, fixture.innerEditor);
    } finally { h.overlay.close("test-cleanup"); }
  });
}

test("outer opener fallback restores on body and skips redundant focus when UA already restored opener", () => {
  for (const uaRestored of [false, true]) {
    let btn!: ElementStub;
    const h = createHarness({
      setup: ({ doc, body }) => {
        btn = new ElementStub("button");
        btn.ownerDocument = doc;
        btn.onFocus = () => { doc.activeElement = btn; };
        body.appendChild(btn);
        doc.activeElement = btn;
      },
      onDialogClose: ({ doc, body }) => {
        doc.activeElement = uaRestored ? btn : body;
      },
    });
    try {
      assert.equal(keydown(h.view, "Escape"), true);
      assert.deepEqual(btn.focusCalls, uaRestored ? [] : [{ preventScroll: true }]);
      assert.equal(h.doc.activeElement, btn);
    } finally { h.overlay.close("test-cleanup"); }
  }
});

test("focus move-on in outer document or inside same frame is never stolen on close", () => {
  // Outer deliberate move-on
  {
    let fixture!: ReturnType<typeof createFrameFixture>;
    let moved!: ElementStub;
    const h = createHarness({
      setup: ({ doc, body }) => {
        fixture = createFrameFixture(doc);
        moved = new ElementStub("button");
        moved.ownerDocument = doc;
        body.append(fixture.iframe, moved);
        doc.activeElement = fixture.iframe;
        fixture.innerDoc.activeElement = fixture.innerEditor;
      },
      onDialogClose: ({ doc }) => {
        fixture.innerDoc.activeElement = fixture.innerBody;
        doc.activeElement = moved;
      },
    });
    try {
      assert.equal(keydown(h.view, "Escape"), true);
      assert.equal(fixture.innerEditor.focusCalls.length, 0);
      assert.equal(fixture.iframe.focusCalls.length, 0);
      assert.equal(h.doc.activeElement, moved);
    } finally { h.overlay.close("test-cleanup"); }
  }

  // Non-iframe outer deliberate move-on
  {
    let btn!: ElementStub;
    let moved!: ElementStub;
    const h = createHarness({
      setup: ({ doc, body }) => {
        btn = new ElementStub("button");
        moved = new ElementStub("button");
        btn.ownerDocument = doc;
        moved.ownerDocument = doc;
        body.append(btn, moved);
        doc.activeElement = btn;
      },
      onDialogClose: ({ doc }) => { doc.activeElement = moved; },
    });
    try {
      assert.equal(keydown(h.view, "Escape"), true);
      assert.equal(btn.focusCalls.length, 0);
      assert.equal(h.doc.activeElement, moved);
    } finally { h.overlay.close("test-cleanup"); }
  }

  // Inner deliberate move-on within same live frame
  {
    let fixture!: ReturnType<typeof createFrameFixture>;
    let otherInner!: ElementStub;
    const h = createHarness({
      setup: ({ doc, body }) => {
        fixture = createFrameFixture(doc);
        otherInner = new ElementStub("input");
        otherInner.ownerDocument = fixture.innerDoc;
        fixture.innerBody.appendChild(otherInner);
        body.appendChild(fixture.iframe);
        doc.activeElement = fixture.iframe;
        fixture.innerDoc.activeElement = fixture.innerEditor;
      },
      onDialogClose: ({ doc }) => {
        doc.activeElement = fixture.iframe;
        fixture.innerDoc.activeElement = otherInner;
      },
    });
    try {
      assert.equal(keydown(h.view, "Escape"), true);
      assert.equal(fixture.innerEditor.focusCalls.length, 0);
      assert.equal(fixture.innerDoc.activeElement, otherInner);
    } finally { h.overlay.close("test-cleanup"); }
  }
});

test("navigated, window-swapped, or inert iframe never restores prior inner focus", () => {
  for (const mode of ["navigated-doc", "swapped-window", "inert-frame"] as const) {
    let fixture!: ReturnType<typeof createFrameFixture>;
    const h = createHarness({
      setup: ({ doc, body }) => {
        fixture = createFrameFixture(doc);
        body.appendChild(fixture.iframe);
        doc.activeElement = fixture.iframe;
        fixture.innerDoc.activeElement = fixture.innerEditor;
      },
      onDialogClose: ({ doc, body }) => {
        doc.activeElement = body;
      },
    });
    try {
      if (mode === "navigated-doc") {
        fixture.innerDoc.defaultView = null;
        fixture.iframe.contentDocument = new ElementStub("document");
      } else if (mode === "swapped-window") {
        fixture.iframe.contentWindow = {};
      } else {
        fixture.iframe.inert = true;
      }
      assert.equal(keydown(h.view, "Escape"), true);
      assert.equal(fixture.innerEditor.focusCalls.length, 0);
      assert.equal(fixture.iframe.focusCalls.length, 0);
      assert.equal(h.doc.activeElement, h.body);
    } finally { h.overlay.close("test-cleanup"); }
  }
});

test("stale opener or stale innerFocus is never restored on close", () => {
  // Entry activeElement === body is not a restorable opener
  {
    const h = createHarness({
      setup: ({ doc, body }) => { doc.activeElement = body; },
    });
    try {
      assert.equal(keydown(h.view, "Escape"), true);
      assert.equal(h.body.focusCalls.length, 0);
    } finally { h.overlay.close("test-cleanup"); }
  }

  // Disconnected, disabled, or closed-dialog outer opener
  for (const mode of ["disconnected", "disabled", "closed-dialog"] as const) {
    let btn!: ElementStub;
    let dlg!: ElementStub;
    const h = createHarness({
      setup: ({ doc, body }) => {
        dlg = new ElementStub("dialog");
        dlg.open = true;
        dlg.ownerDocument = doc;
        btn = new ElementStub("button");
        btn.ownerDocument = doc;
        dlg.appendChild(btn);
        body.appendChild(dlg);
        doc.activeElement = btn;
      },
      onDialogClose: ({ doc, body }) => { doc.activeElement = body; },
    });
    try {
      if (mode === "disconnected") btn.remove();
      else if (mode === "disabled") btn.disabled = true;
      else dlg.open = false;
      assert.equal(keydown(h.view, "Escape"), true);
      assert.equal(btn.focusCalls.length, 0);
    } finally { h.overlay.close("test-cleanup"); }
  }

  // Disconnected or disabled innerFocus inside live iframe
  for (const mode of ["disconnected-inner", "disabled-inner"] as const) {
    let fixture!: ReturnType<typeof createFrameFixture>;
    const h = createHarness({
      setup: ({ doc, body }) => {
        fixture = createFrameFixture(doc);
        body.appendChild(fixture.iframe);
        doc.activeElement = fixture.iframe;
        fixture.innerDoc.activeElement = fixture.innerEditor;
      },
      onDialogClose: ({ doc, body }) => { doc.activeElement = body; },
    });
    try {
      if (mode === "disconnected-inner") fixture.innerEditor.remove();
      else fixture.innerEditor.disabled = true;
      assert.equal(keydown(h.view, "Escape"), true);
      assert.equal(fixture.innerEditor.focusCalls.length, 0);
      assert.equal(fixture.iframe.focusCalls.length, 0);
    } finally { h.overlay.close("test-cleanup"); }
  }

  // Ancestor hidden on outer opener prevents restoration
  {
    let wrap!: ElementStub;
    let btn!: ElementStub;
    const h = createHarness({
      setup: ({ doc, body }) => {
        wrap = new ElementStub("div");
        wrap.ownerDocument = doc;
        btn = new ElementStub("button");
        btn.ownerDocument = doc;
        wrap.appendChild(btn);
        body.appendChild(wrap);
        doc.activeElement = btn;
      },
      onDialogClose: ({ doc, body }) => { doc.activeElement = body; },
    });
    try {
      wrap.hidden = true;
      assert.equal(keydown(h.view, "Escape"), true);
      assert.equal(btn.focusCalls.length, 0);
    } finally { h.overlay.close("test-cleanup"); }
  }
});

test("editable or tabindex inner body inside live iframe restores focus on close", () => {
  for (const mode of ["contenteditable", "tabindex"] as const) {
    let fixture!: ReturnType<typeof createFrameFixture>;
    const h = createHarness({
      setup: ({ doc, body }) => {
        fixture = createFrameFixture(doc);
        if (mode === "contenteditable") fixture.innerBody.isContentEditable = true;
        else fixture.innerBody.setAttribute("tabindex", "-1");
        body.appendChild(fixture.iframe);
        doc.activeElement = fixture.iframe;
        fixture.innerDoc.activeElement = fixture.innerBody;
      },
      onDialogClose: ({ doc, body }) => {
        doc.activeElement = body;
      },
    });
    try {
      assert.equal(keydown(h.view, "Escape"), true);
      assert.deepEqual(fixture.innerBody.focusCalls, [{ preventScroll: true }]);
    } finally { h.overlay.close("test-cleanup"); }
  }
});

test("focus restoration failure does not strand onClose release or Blob URL cleanup", async () => {
  for (const mode of ["focus-throws", "frame-getter-throws"] as const) {
    let btn!: ElementStub;
    let fixture!: ReturnType<typeof createFrameFixture>;
    let throwFrameAccess = false;
    const h = createHarness({
      setup: ({ doc, body }) => {
        if (mode === "focus-throws") {
          btn = new ElementStub("button");
          btn.ownerDocument = doc;
          btn.onFocus = () => { throw new Error("focus failed"); };
          body.appendChild(btn);
          doc.activeElement = btn;
        } else {
          fixture = createFrameFixture(doc);
          body.appendChild(fixture.iframe);
          doc.activeElement = fixture.iframe;
          fixture.innerDoc.activeElement = fixture.innerEditor;
          const origDoc = fixture.iframe.contentDocument;
          Object.defineProperty(fixture.iframe, "contentDocument", {
            configurable: true,
            get() {
              if (throwFrameAccess) throw new Error("cross-origin");
              return origDoc;
            },
          });
        }
      },
      onDialogClose: ({ doc, body }) => { doc.activeElement = body; },
    });
    try {
      h.loadImage();
      const urls = [h.img.src];
      for (const url of urls) assert.ok(resolveObjectURL(url));

      if (mode === "frame-getter-throws") throwFrameAccess = true;
      assert.equal(keydown(h.view, "Escape"), true);
      assert.deepEqual(h.closedReasons, ["cancel"]);
      assert.equal(h.layer.open, false);
      assert.equal(h.layer.parent, null);
      for (const url of urls) assert.equal(resolveObjectURL(url), undefined);
    } finally { h.overlay.close("test-cleanup"); }
  }
});

// --- review-stage clipboard copy ------------------------------------------------

async function until(cond: () => boolean, what: string): Promise<void> {
  for (let i = 0; i < 200 && !cond(); i++) await flush();
  assert.ok(cond(), what);
}

function dragSelect(h: ReturnType<typeof createHarness>, x0: number, y0: number, x1: number, y1: number): void {
  pointer(h.layer, "pointerdown", x0, y0);
  pointer(h.layer, "pointermove", x1, y1);
  pointer(h.layer, "pointerup", x1, y1);
}

function copyBtn(h: ReturnType<typeof createHarness>, mode: "bundle" | "image-only"): ElementStub {
  const b = findByAttr(h.bar, "data-copy", mode);
  assert.ok(b, "copy button " + mode);
  return b;
}

for (const mac of [false, true]) {
  test("copy buttons sit between source and full-window, show the " + (mac ? "mac" : "Ctrl") + " chord, and enable after load", () => {
    const h = createHarness({ copy: { mac } });
    try {
      assert.deepEqual(h.bar.children.map((c) => c.className), ["wcam-src", "wcam-copy", "wcam-copy", "wcam-full", "wcam-x"]);
      const bundle = copyBtn(h, "bundle"), image = copyBtn(h, "image-only");
      assert.equal(bundle.tagName, "BUTTON");
      assert.equal(bundle.type, "button");
      assert.equal(findByClass(bundle, "wcam-copy-lbl")?.textContent, "js.camera.copy.bundle");
      assert.equal(findByClass(image, "wcam-copy-lbl")?.textContent, "js.camera.copy.image");
      assert.equal(findByClass(bundle, "wcam-copy-kbd")?.textContent, mac ? "⌘C" : "Ctrl+C");
      assert.equal(findByClass(image, "wcam-copy-kbd")?.textContent, mac ? "⌘⇧C" : "Ctrl+Shift+C");
      assert.equal(bundle.getAttribute("aria-keyshortcuts"), mac ? "Meta+C" : "Control+C");
      assert.equal(image.getAttribute("aria-keyshortcuts"), mac ? "Meta+Shift+C" : "Control+Shift+C");
      assert.equal(bundle.title, "js.camera.copy.bundle.title");
      assert.equal(image.title, "js.camera.copy.image.title");
      assert.equal(bundle.disabled, true);
      assert.equal(image.disabled, true);
      h.loadImage();
      assert.equal(bundle.disabled, false);
      assert.equal(image.disabled, false);
      // Still offered with a settled selection (Step 2).
      dragSelect(h, 10, 10, 60, 60);
      assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
      assert.equal(bundle.disabled, false);
      assert.equal(image.disabled, false);
    } finally { h.overlay.close("test-cleanup"); }
  });
}

test("without a copy bridge the overlay shows no copy buttons and ignores copy requests and chords", async () => {
  const h = createHarness();
  try {
    h.loadImage();
    assert.equal(findByClass(h.bar, "wcam-copy"), null);
    h.overlay.copy?.("bundle");
    assert.equal(keydown(h.view, "c", { ctrlKey: true, code: "KeyC" }), false);
    await flush();
    assert.deepEqual(h.closedReasons, []);
    assert.equal(h.drawCalls.length, 0);
  } finally { h.overlay.close("test-cleanup"); }
});

test("bundle copy of the initial frozen view writes the full window PNG plus slot-1 block and closes without attaching", async () => {
  const snapshot: FrozenDOM = {
    viewport: { width: 100, height: 100 }, partial: false, truncated: false,
    nodes: [{ id: 1, parent: null, segment: "button#save", text: "Save", rank: 1,
      rect: { x: 10, y: 10, width: 20, height: 20 }, textRect: { x: 12, y: 12, width: 5, height: 5 } }],
  };
  const h = createHarness({ snapshot, natural: { width: 200, height: 200 }, copy: {} });
  try {
    h.loadImage();
    clickEl(copyBtn(h, "bundle"));
    await until(() => h.closedReasons.length > 0, "copy closes the overlay");
    assert.deepEqual(h.closedReasons, ["copied"]);
    assert.equal(h.attachedSpecs.length, 0, "copy never attaches");
    assert.deepEqual(h.drawCalls[0]!.slice(1), [0, 0, 200, 200, 0, 0, 200, 200]);
    assert.equal(h.copyWrites.length, 1);
    const payload = h.copyWrites[0]!;
    assert.ok(payload.png instanceof Uint8Array && payload.png.byteLength > 0);
    assert.equal(typeof payload.text, "string");
    const rows = returnedWindowCaptureSlots({ text: payload.text, images: ["clip.png"], nums: [1] });
    assert.equal(rows.length, 1);
    const cap = rows[0]!.capture;
    assert.equal(cap.note, "");
    assert.equal(cap.image, 1);
    assert.deepEqual(cap.rect, { x: 0, y: 0, width: 100, height: 100 });
    assert.deepEqual(cap.context, regionContext(snapshot, { x: 0, y: 0, width: 100, height: 100 }, "main"));
    assert.deepEqual(h.toasts, ["js.camera.copy.done"]);
    assert.deepEqual(h.toastKinds, ["info"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("image-only chord copies the settled annotated crop without a text key", async () => {
  const h = createHarness({ copy: {} });
  try {
    h.loadImage();
    dragSelect(h, 10, 10, 60, 60);
    dragSelect(h, 20, 20, 40, 40); // a Step 2 stroke
    assert.equal(h.actionBtn("undo").disabled, false);
    assert.equal(keydown(h.view, "C", { ctrlKey: true, shiftKey: true, code: "KeyC" }), true);
    await until(() => h.closedReasons.length > 0, "copy closes the overlay");
    assert.deepEqual(h.closedReasons, ["copied"]);
    assert.equal(h.attachedSpecs.length, 0);
    assert.equal(h.copyWrites.length, 1);
    assert.equal("text" in h.copyWrites[0]!, false, "image-only omits the text key");
    assert.deepEqual(h.drawCalls[0]!.slice(1), [10, 10, 50, 50, 0, 0, 50, 50]);
    const exported = h.exportCanvases().at(-1)!;
    assert.ok(exported.canvasOps.some((op) => op.op === "stroke"), "settled strokes are composited");
    assert.deepEqual(h.toasts, ["js.camera.copy.done.image"]);
    assert.deepEqual(h.toastKinds, ["info"]);
  } finally { h.overlay.close("test-cleanup"); }
});

for (const failure of ["write-failed", "too-large", "throw", "oversize"] as const) {
  test("copy failure (" + failure + ") keeps overlay, selection and strokes and refuses inline", async () => {
    let mode: "fail" | "ok" = "fail";
    const h = createHarness({
      blobSize: () => (failure === "oversize" && mode === "fail" ? CAPTURE_IMAGE_MAX_BYTES + 1 : 2048),
      copy: {
        write: () => {
          if (mode === "ok") return Promise.resolve({ ok: true });
          if (failure === "throw") return Promise.reject(new Error("boom"));
          return Promise.resolve({ ok: false, code: failure === "too-large" ? "too-large" : "write-failed" });
        },
      },
    });
    try {
      h.loadImage();
      dragSelect(h, 10, 10, 60, 60);
      dragSelect(h, 20, 20, 40, 40);
      clickEl(copyBtn(h, "bundle"));
      const message = failure === "too-large" || failure === "oversize" ? "js.camera.copy.toolarge" : "js.camera.copy.failed";
      await until(() => findByClass(h.layer, "wcam-feedback")?.textContent === message, "refusal shown");
      assertFeedback(h.layer, message);
      assert.equal(h.copyWrites.length, failure === "oversize" ? 0 : 1, "oversize never reaches IPC");
      assert.deepEqual(h.closedReasons, []);
      assert.deepEqual(h.toasts, []);
      assert.equal(h.box.hidden, false, "selection kept");
      assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
      assert.equal(h.actionBtn("undo").disabled, false, "strokes kept");
      assert.equal(copyBtn(h, "bundle").disabled, false);
      assert.equal(h.full.disabled, false);
      // A retry after the failure succeeds.
      mode = "ok";
      clickEl(copyBtn(h, "bundle"));
      await until(() => h.closedReasons.length > 0, "retry closes");
      assert.deepEqual(h.closedReasons, ["copied"]);
      assert.equal(h.attachedSpecs.length, 0);
    } finally { h.overlay.close("test-cleanup"); }
  });
}

test("guard-blocked copy requests are silent: before load, mid-drag, pending attach, and in flight", async () => {
  const writes: ((res: CameraCopyResult) => void)[] = [];
  const h = createHarness({
    deferAck: true,
    copy: { write: () => new Promise<CameraCopyResult>((resolve) => { writes.push(resolve); }) },
  });
  try {
    h.overlay.copy!("bundle");
    assert.equal(keydown(h.view, "c", { ctrlKey: true, code: "KeyC" }), true, "the chord is still owned by the overlay");
    await flush();
    assert.equal(h.copyWrites.length, 0, "not ready");
    h.loadImage();

    pointer(h.layer, "pointerdown", 10, 10);
    pointer(h.layer, "pointermove", 30, 30);
    h.overlay.copy!("bundle");
    await flush();
    assert.equal(h.copyWrites.length, 0, "mid-drag");
    pointer(h.layer, "pointerup", 30, 30);
    assert.equal(findByClass(h.layer, "wcam-feedback")?.textContent ?? "", "");

    // In flight: a relayed copy plus a chord run exactly one copy.
    h.overlay.copy!("bundle");
    h.overlay.copy!("image-only");
    keydown(h.view, "c", { ctrlKey: true, code: "KeyC" });
    await until(() => writes.length > 0, "first copy reaches IPC");
    await flush();
    assert.equal(h.copyWrites.length, 1);
    clickEl(h.actionBtn("next"));
    await flush();
    assert.equal(h.attachedSpecs.length, 0, "Attach waits for the copy");
    writes[0]!({ ok: false, code: "write-failed" });
    await until(() => findByClass(h.layer, "wcam-feedback")?.textContent === "js.camera.copy.failed", "refusal");

    // Pending attach: copy stays silent.
    clickEl(h.actionBtn("next"));
    await until(() => h.attachedSpecs.length === 1, "attach starts");
    h.overlay.copy!("bundle");
    await flush();
    assert.equal(h.copyWrites.length, 1, "sending");
    assert.deepEqual(h.closedReasons, []);
  } finally { h.overlay.close("test-cleanup"); }
});

test("DOM chord fallback follows the host key rules and leaves text editing alone", async () => {
  const cases: { mac: boolean; key: string; opts: Record<string, unknown>; hit: boolean; why: string }[] = [
    { mac: false, key: "c", opts: { ctrlKey: true, code: "KeyC" }, hit: true, why: "Ctrl+C" },
    { mac: false, key: "ㅊ", opts: { ctrlKey: true, code: "KeyC" }, hit: true, why: "non-Latin layout falls back to KeyC" },
    { mac: false, key: "с", opts: { ctrlKey: true, code: "KeyC" }, hit: true, why: "Cyrillic layout falls back to KeyC" },
    { mac: false, key: "j", opts: { ctrlKey: true, code: "KeyC" }, hit: false, why: "a Latin remap wins over the physical key" },
    { mac: false, key: "c", opts: { ctrlKey: true, code: "KeyC", isComposing: true }, hit: false, why: "IME composing" },
    { mac: false, key: "c", opts: { ctrlKey: true, code: "KeyC", keyCode: 229 }, hit: false, why: "IME keyCode 229" },
    { mac: false, key: "c", opts: { ctrlKey: true, code: "KeyC", repeat: true }, hit: false, why: "autorepeat" },
    { mac: false, key: "c", opts: { ctrlKey: true, altKey: true, code: "KeyC" }, hit: false, why: "Alt" },
    { mac: false, key: "c", opts: { metaKey: true, code: "KeyC" }, hit: false, why: "Meta off mac" },
    { mac: false, key: "c", opts: { ctrlKey: true, metaKey: true, code: "KeyC" }, hit: false, why: "Ctrl+Meta off mac" },
    { mac: true, key: "c", opts: { metaKey: true, code: "KeyC" }, hit: true, why: "Cmd+C on mac" },
    { mac: true, key: "c", opts: { ctrlKey: true, code: "KeyC" }, hit: false, why: "Ctrl on mac" },
    { mac: true, key: "c", opts: { metaKey: true, ctrlKey: true, code: "KeyC" }, hit: false, why: "Cmd+Ctrl on mac" },
  ];
  for (const c of cases) {
    const h = createHarness({ copy: { mac: c.mac } });
    try {
      h.loadImage();
      assert.equal(keydown(h.view, c.key, c.opts), c.hit, c.why);
      await until(() => !c.hit || h.closedReasons.length > 0, c.why);
      assert.equal(h.copyWrites.length, c.hit ? 1 : 0, c.why);
    } finally { h.overlay.close("test-cleanup"); }
  }

  const editableHost = createHarness({ copy: {} });
  try {
    editableHost.loadImage();
    const field = new ElementStub("textarea");
    editableHost.doc.activeElement = field;
    assert.equal(keydown(editableHost.view, "c", { ctrlKey: true, code: "KeyC" }), false, "editable focus");
    editableHost.doc.activeElement = null;
    const onField = new Event("keydown", { cancelable: true, bubbles: true });
    Object.assign(onField, { key: "c", ctrlKey: true, code: "KeyC" });
    Object.defineProperty(onField, "target", { value: field });
    editableHost.view.wsCameraKey!(onField as KeyboardEvent);
    assert.equal(onField.defaultPrevented, false, "editable target");
    Object.assign(editableHost.doc, { getSelection: () => ({ isCollapsed: false }) });
    assert.equal(keydown(editableHost.view, "c", { ctrlKey: true, code: "KeyC" }), false, "text selection");
    await flush();
    assert.equal(editableHost.copyWrites.length, 0);
    assert.deepEqual(editableHost.closedReasons, []);
  } finally { editableHost.overlay.close("test-cleanup"); }
});
