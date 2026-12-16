import assert from "node:assert/strict";
import { resolveObjectURL } from "node:buffer";
import test from "node:test";
import { CAMERA_ACK_TIMEOUT_MS, CAPTURE_IMAGE_MAX_BYTES, openFrozenOverlay, regionContext } from "./window-camera.ts";
import type { CameraApply, CameraReply, CameraReviewHost, CaptureSpec } from "./window-camera.ts";
import type { FrozenDOM } from "./window-capture-contract.ts";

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

  constructor(tag = "div", opts?: { onDraw?: (args: unknown[]) => void; makeBlob?: () => Blob }) {
    this.tagName = tag.toUpperCase();
    this.drawHook = opts?.onDraw;
    this.blobFactory = opts?.makeBlob;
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

type NoteOpenEvent = {
  content: ElementStub;
  value: string;
  onApply: (text: string, sendAndSteer?: boolean) => void;
  onCancel: (reason?: string) => void;
};

function createHarness(opts?: {
  view?: { innerWidth: number; innerHeight: number; devicePixelRatio?: number };
  viewport?: { width: number; height: number };
  natural?: { width: number; height: number };
  snapshot?: FrozenDOM | null;
  blobSize?: () => number;
  deferAck?: boolean;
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
  const closedReasons: string[] = [];
  const noteCloses: string[] = [];
  const attachedSpecs: CaptureSpec[] = [];
  const viewListeners = new Map<string, Set<EventListenerOrEventListenerObject>>();
  const attempts: { request: CameraApply; signal: AbortSignal; sendAndSteer: boolean; reply: (ack: CameraReply) => void }[] = [];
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
  let currentNote: NoteOpenEvent | null = null;
  const noteWaiters: Array<(ev: NoteOpenEvent) => void> = [];
  const waitNote = (): Promise<NoteOpenEvent> => new Promise((resolve) => { noteWaiters.push(resolve); });
  const popup = new ElementStub();
  popup.className = "bpc-pop";
  popup.setAttribute("data-kind", "capture-note");
  const input = new ElementStub("textarea");
  input.className = "bpc-input";
  const host: CameraReviewHost = {
    openCaptureNote(dialog, target) {
      const layer = dialog as unknown as ElementStub;
      assert.equal(layer.open, true);
      assert.equal(layer.parent, body);
      input.value = target.value;
      const content = target.content as unknown as ElementStub;
      popup.append(content, input);
      layer.appendChild(popup);
      currentNote = {
        content,
        value: target.value,
        onApply(text, sendAndSteer = false) {
          input.value = text;
          currentNote = null;
          popup.remove();
          target.onApply(input.value, sendAndSteer);
        },
        onCancel: target.onCancel,
      };
      noteWaiters.shift()?.(currentNote);
      return {
        getElement: () => popup as unknown as HTMLElement,
        cancelVoice(options) {
          assert.deepEqual(options, { discardLast: true });
          popup.setAttribute("data-voice", "idle");
        },
        close(reason?: string) {
          currentNote = null;
          popup.remove();
          noteCloses.push(reason || "");
        },
      };
    },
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
    },
    recipient: "Receiver",
    host,
    t: (key) => key,
    toast: (text) => { toasts.push(text); },
    onClose: (reason) => { closedReasons.push(reason); },
  });
  const layer = overlay.layer as unknown as ElementStub;
  const img = findByClass(layer, "wcam-img")!;
  const bar = findByClass(layer, "wcam-bar")!;
  const full = findByClass(layer, "wcam-full")!;
  const closeBtn = findByClass(layer, "wcam-x")!;
  const box = findByClass(layer, "pv-rc-box")!;
  return {
    overlay, doc, view, body, layer, img, bar, full, closeBtn, box, drawCalls, toasts, closedReasons, noteCloses, attachedSpecs,
    waitNote, getNote: () => currentNote,
    input, attempts, timers,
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
  assert.equal(feedback.getAttribute("role"), "alert");
  assert.equal(feedback.textContent, message);
  for (let el: ElementStub | null = feedback; el; el = el.parent) assert.equal(el.hidden, false);
}

const flush = (): Promise<void> => new Promise((resolve) => setImmediate(resolve));

for (const scenario of ["hit", "partial-hit", "empty", "partial-empty", "missing"] as const) {
  test("camera Apply stores projection and conservative outcome: " + scenario, async () => {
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
      assert.equal(h.getNote(), null, "Step 2 keeps note closed until Next");

      const noteReady = h.waitNote();
      if (scenario === "hit") keydown(h.view, "Enter");
      else clickEl(h.actionBtn("next"));
      const note = await noteReady;
      note.onApply("A note");
      await flush();
      assert.equal(h.toasts.length, 0);
      assert.equal(h.attachedSpecs.length, 1);
      const spec = h.attachedSpecs[0]!;
      assert.equal(spec.note, "A note");
      assert.equal(spec.lineage, null);
      assert.equal(spec.context.source, "main");
      assert.equal(spec.lineageState, hit ? "ok" : scenario === "empty" ? "empty" : "unavailable");
      if (hit) assert.deepEqual(spec.projection!.items, [{ selector: "button#save", text: "Save" }]);
      else assert.equal(spec.projection, null);
    } finally { h.overlay.close("test-cleanup"); }
  });
}

test("full-window button is placed before close, disabled until load, and attaches full viewport bypassing Step 2", async () => {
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
    assert.equal(h.getNote(), null);

    h.loadImage();
    assert.equal(h.full.disabled, false, "enabled after image loads");

    const noteReady = h.waitNote();
    clickEl(h.full);
    const note = await noteReady;

    assert.equal(h.layer.getAttribute("data-annotate-mode"), null, "full-window attach bypasses Step 2");
    const reselectBtn = findByClass(note.content, "pv-rc-reselect");
    assert.equal(reselectBtn?.textContent, "js.camera.note.reselect");
    assert.equal(h.drawCalls.length, 1);
    assert.deepEqual(h.drawCalls[0]!.slice(1), [0, 0, 1280, 800, 0, 0, 1280, 800]);
    const rectChip = findByClass(note.content, "pv-rc-rect");
    assert.ok(rectChip);
    assert.equal(rectChip.textContent, "0, 0 · 640×400 css px");

    note.onApply("Full window note");
    await flush();
    assert.equal(h.toasts.length, 0);
    assert.equal(h.attachedSpecs.length, 1);
    const spec = h.attachedSpecs[0]!;
    const fullViewport = { x: 0, y: 0, width: 640, height: 400 };
    assert.deepEqual(spec.rect, fullViewport);
    assert.deepEqual(spec.context, regionContext(snapshot, fullViewport, "main"));
    assert.equal(spec.note, "Full window note");
    assert.deepEqual(h.closedReasons, ["applied"]);
  } finally { h.overlay.close("test-cleanup"); }
});

for (const mode of ["crop", "full-window"] as const) {
  test("oversized " + mode + " refuses Apply with a local size alert, reopens note, and accepts smaller resize/reselect", async () => {
    let nextSize = CAPTURE_IMAGE_MAX_BYTES + 1;
    const h = createHarness({ blobSize: () => nextSize });
    try {
      h.loadImage();
      const firstOpen = h.waitNote();
      if (mode === "crop") {
        pointer(h.layer, "pointerdown", 0, 0);
        pointer(h.layer, "pointermove", 80, 80);
        pointer(h.layer, "pointerup", 80, 80);
        assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
        clickEl(h.actionBtn("next"));
      } else {
        clickEl(h.full);
      }
      const note1 = await firstOpen;

      const reopened = h.waitNote();
      note1.onApply("Keep this note");
      const note2 = await reopened;
      assertFeedback(h.layer, "js.camera.apply.toolarge");
      assert.equal(h.attachedSpecs.length, 0, "addPreviewRegionCapture not called for oversized PNG");
      assert.equal(h.closedReasons.length, 0, "overlay remains open");
      assert.equal(note2.value, "Keep this note", "note text preserved on reopen");

      const reselectBtn = findByClass(note2.content, "pv-rc-reselect");
      assert.ok(reselectBtn);
      nextSize = 2048;

      if (mode === "crop") {
        assert.equal(reselectBtn.textContent, "js.capture.annotate.back");
        clickEl(reselectBtn);
        assert.equal(h.box.hidden, false, "Back to edit preserves selection box");
        assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
        // Toggle Adjust region, shrink via SE handle, then click Next
        clickEl(h.actionBtn("adjust"));
        assert.equal(h.layer.getAttribute("data-annotate-mode"), "adjust");
        const se = findByAttr(h.box, "data-handle", "se")!;
        pointer(se, "pointerdown", 80, 80);
        pointer(h.layer, "pointermove", 40, 40);
        pointer(h.layer, "pointerup", 40, 40);
        const smallOpen = h.waitNote();
        clickEl(h.actionBtn("next"));
        const note3 = await smallOpen;
        note3.onApply("Smaller region");
      } else {
        assert.equal(reselectBtn.textContent, "js.camera.note.reselect");
        clickEl(reselectBtn);
        assert.equal(h.box.hidden, true);
        pointer(h.layer, "pointerdown", 10, 10);
        pointer(h.layer, "pointermove", 40, 40);
        pointer(h.layer, "pointerup", 40, 40);
        const smallOpen = h.waitNote();
        clickEl(h.actionBtn("next"));
        const note3 = await smallOpen;
        note3.onApply("Smaller region");
      }
      await flush();

      assert.equal(h.attachedSpecs.length, 1);
      assert.equal(h.attachedSpecs[0]!.image.size, 2048);
      assert.equal(h.attachedSpecs[0]!.note, "Smaller region");
      assert.deepEqual(h.closedReasons, ["applied"]);
    } finally { h.overlay.close("test-cleanup"); }
  });
}

test("PNG at exact CAPTURE_IMAGE_MAX_BYTES limit is accepted", async () => {
  assert.equal(CAPTURE_IMAGE_MAX_BYTES, 10 * 1024 * 1024);
  const h = createHarness({ blobSize: () => CAPTURE_IMAGE_MAX_BYTES });
  try {
    h.loadImage();
    const noteReady = h.waitNote();
    clickEl(h.full);
    const note = await noteReady;
    note.onApply("Exact limit");
    await flush();
    assert.deepEqual(h.toasts, []);
    assert.equal(h.attachedSpecs.length, 1);
    assert.equal(h.attachedSpecs[0]!.image.size, CAPTURE_IMAGE_MAX_BYTES);
    assert.deepEqual(h.closedReasons, ["applied"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("bar pointerdown does not start a drag, Back to edit returns to Step 2, and Escape cancels", async () => {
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
    assert.equal(h.getNote(), null);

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

    const noteReady = h.waitNote();
    clickEl(h.actionBtn("next"));
    const note = await noteReady;

    // Back to edit closes the note and returns to Step 2 Draw mode preserving selection.
    const backBtn = findByClass(note.content, "pv-rc-reselect");
    assert.equal(backBtn?.textContent, "js.capture.annotate.back");
    clickEl(backBtn!);
    assert.equal(h.box.hidden, false);
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
    assert.deepEqual(h.noteCloses, ["reselect"]);

    // Escape in Step 2 Draw mode closes with cancel.
    keydown(h.view, "Escape");
    assert.deepEqual(h.closedReasons, ["cancel"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("Step 2 Draw mode draws strokes without moving selection and composites at natural/DPR scale at Next", async () => {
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

    const noteReady = h.waitNote();
    clickEl(h.actionBtn("next"));
    const note = await noteReady;

    const backBtn = findByClass(note.content, "pv-rc-reselect");
    assert.equal(backBtn?.textContent, "js.capture.annotate.back");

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
  } finally { h.overlay.close("test-cleanup"); }
});

test("Back to edit preserves selection box, drawn strokes, and note text (Decision (3935)=b)", async () => {
  const h = createHarness({
    view: { innerWidth: 100, innerHeight: 100 },
    viewport: { width: 100, height: 100 },
    natural: { width: 200, height: 200 },
  });
  try {
    h.loadImage();
    pointer(h.layer, "pointerdown", 10, 10);
    pointer(h.layer, "pointermove", 60, 60);
    pointer(h.layer, "pointerup", 60, 60);

    // Draw first stroke
    pointer(h.layer, "pointerdown", 20, 20);
    pointer(h.layer, "pointermove", 50, 50);
    pointer(h.layer, "pointerup", 50, 50);

    const open1 = h.waitNote();
    clickEl(h.actionBtn("next"));
    const note1 = await open1;
    h.input.value = "Preserved memo";

    // Click Back to edit
    clickEl(findByClass(note1.content, "pv-rc-reselect")!);
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
    assert.equal(h.box.hidden, false);
    assert.equal(h.box.style.left, "10px");
    assert.equal(h.box.style.width, "50px");

    // Next again reopens note with preserved note text AND preserved stroke composited
    const open2 = h.waitNote();
    clickEl(h.actionBtn("next"));
    const note2 = await open2;
    assert.equal(note2.value, "Preserved memo");
    const exportCanvas = h.exportCanvases().at(-1)!;
    assert.equal(exportCanvas.canvasOps.filter((o) => o.op === "stroke").length, 1);
    assert.ok(h.layer.contains(h.input));
    pointer(h.input, "pointerdown", 20, 20);
    assert.equal(h.layer.getAttribute("data-drag"), null);
    h.input.value = "";
    clickEl(findByClass(note2.content, "pv-rc-reselect")!);
    const open3 = h.waitNote();
    clickEl(h.actionBtn("next"));
    assert.equal((await open3).value, "", "a deliberate clear must survive Back and Next");
  } finally { h.overlay.close("test-cleanup"); }
});

test("Adjust region restores move/resize keeping strokes anchored and follows Decision (3948)=c Escape rules", async () => {
  const h = createHarness({
    view: { innerWidth: 100, innerHeight: 100 },
    viewport: { width: 100, height: 100 },
    natural: { width: 200, height: 200 },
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

    // Export still renders strokes anchored in source coordinates while crop shifted to (40, 40) natural
    const noteReady = h.waitNote();
    clickEl(h.actionBtn("next"));
    const note = await noteReady;
    const exportCanvas = h.exportCanvases().at(-1)!;
    assert.deepEqual(exportCanvas.canvasOps.find((o) => o.op === "translate")?.args, [-40, -40]);
    assert.deepEqual(exportCanvas.canvasOps.find((o) => o.op === "moveTo")?.args, [40, 40]);

    // Return to Step 2, enter Adjust, then Escape -> Draw -> Escape -> close("cancel")
    clickEl(findByClass(note.content, "pv-rc-reselect")!);
    clickEl(h.actionBtn("adjust"));
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "adjust");
    keydown(h.view, "Escape");
    assert.equal(h.layer.getAttribute("data-annotate-mode"), "draw");
    assert.equal(h.closedReasons.length, 0);

    keydown(h.view, "Escape");
    assert.deepEqual(h.closedReasons, ["cancel"]);
  } finally { h.overlay.close("test-cleanup"); }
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

async function startApply(h: ReturnType<typeof createHarness>, sendAndSteer = false) {
  h.loadImage();
  const ready = h.waitNote();
  clickEl(h.full);
  const note = await ready;
  assert.equal(h.layer.tagName, "DIALOG");
  assert.ok(h.layer.open && h.layer.contains(note.content));
  const urls = [h.img.src, findByClass(note.content, "pv-rc-thumb-img")!.src];
  for (const url of urls) assert.ok(resolveObjectURL(url));
  note.onApply("Typed note", sendAndSteer);
  await flush();
  assert.equal(h.attempts.length, 1);
  assert.equal(h.layer.getAttribute("aria-busy"), "true");
  assert.equal(h.full.disabled, true);
  assert.deepEqual(h.closedReasons, []);
  return { ...h.attempts[0]!, urls };
}

test("Apply waits for success and releases both object URLs and its timer on close", async () => {
  const h = createHarness({ deferAck: true });
  try {
    const first = await startApply(h);
    assert.equal(first.request.captureId, "capture");
    assert.ok(first.request.requestId);
    assert.equal(first.signal.aborted, false);
    assert.equal(h.timers.size, 1);
    clickEl(h.full);
    pointer(h.layer, "pointerdown", 10, 10);
    assert.equal(h.layer.getAttribute("data-drag"), null);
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

test("an oversized UTF-8 note stays editable without dispatch or a sticky send intent", async () => {
  const h = createHarness();
  try {
    h.loadImage();
    const ready = h.waitNote();
    clickEl(h.full);
    let note = await ready;
    const limit = "é".repeat(32768);
    for (const tooLong of ["a".repeat(65537), limit + "a"]) {
      const reopened = h.waitNote();
      note.onApply(tooLong, true);
      note = await reopened;
      assertFeedback(h.layer, "js.memo.toolong");
      assert.equal(note.value, tooLong);
      assert.equal(h.timers.size, 0);
      assert.deepEqual(h.attempts, []);
    }
    note.onApply(limit);
    await flush();
    assert.equal(h.attempts[0]?.sendAndSteer, false);
    assert.equal(h.attempts[0]?.request.spec.note, limit);
    assert.deepEqual(h.closedReasons, ["applied"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("a definitive refusal restores editable text and gives the next Apply a fresh ID", async () => {
  const h = createHarness({ deferAck: true });
  try {
    const first = await startApply(h);
    const reopened = h.waitNote();
    first.reply({ ok: false, reason: "unsupported" });
    const note = await reopened;
    assertFeedback(h.layer, "js.camera.apply.unsupported");
    assert.equal(h.timers.size, 0);
    assert.equal(h.input.value, "Typed note");
    assert.equal(h.full.disabled, false);
    assert.equal(h.layer.getAttribute("aria-busy"), null);
    assert.deepEqual(h.closedReasons, []);
    note.onApply(h.input.value);
    await flush();
    const second = h.attempts[1]!;
    assert.notEqual(second.request.requestId, first.request.requestId);
    second.reply({ ok: false, reason: "no-session" });
    await flush();
    assert.deepEqual(h.closedReasons, ["no-session"]);
    assert.deepEqual(h.toasts, ["js.camera.apply.nosession"]);
  } finally { h.overlay.close("test-cleanup"); }
});

for (const change of ["none", "text", "crop"] as const) {
  const scenario = change === "none" ? "identical retry" : "changed " + change;
  test("timeout restores Apply and ignores late completion during " + scenario, async () => {
    const h = createHarness({ deferAck: true });
    try {
      const first = await startApply(h);
      const reopened = h.waitNote();
      h.expireAck();
      let note = await reopened;
      assert.equal(first.signal.aborted, true);
      assert.equal(h.timers.size, 0);
      assert.equal(h.layer.getAttribute("aria-busy"), null);
      assert.equal(h.full.disabled, false);
      assertFeedback(h.layer, "js.companion.messenger.action_timeout");
      assert.equal(note.value, "Typed note");
      if (change === "crop") {
        const oldURL = findByClass(note.content, "pv-rc-thumb-img")!.src;
        assert.ok(resolveObjectURL(oldURL));
        clickEl(findByClass(note.content, "pv-rc-reselect")!);
        pointer(h.layer, "pointerdown", 10, 10);
        pointer(h.layer, "pointermove", 60, 60);
        pointer(h.layer, "pointerup", 60, 60);
        const ready = h.waitNote();
        clickEl(h.actionBtn("next"));
        note = await ready;
        assert.equal(resolveObjectURL(oldURL), undefined);
      }
      note.onApply(change === "text" ? "Edited" : note.value);
      await flush();
      const second = h.attempts[1]!;
      assert.equal(second.request.captureId, "capture");
      assert.notEqual(first.signal, second.signal);
      assert.equal(second.signal.aborted, false);
      if (change === "none") {
        assert.equal(second.request.requestId, first.request.requestId);
        assert.equal(second.request.spec, first.request.spec);
        assert.equal(second.request.spec.note, "Typed note");
        assert.equal(h.drawCalls.length, 1);
      } else {
        assert.notEqual(second.request.requestId, first.request.requestId);
        if (change === "text") assert.equal(second.request.spec.note, "Edited");
        else assert.deepEqual(second.request.spec.rect, { x: 10, y: 10, width: 50, height: 50 });
      }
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

test("a retry keeps the attachment identity and takes its send intent only from the latest popup", async () => {
  const h = createHarness({ deferAck: true });
  try {
    const first = await startApply(h, true);
    assert.equal(first.sendAndSteer, true);
    for (const sendAndSteer of [false, true]) {
      const reopened = h.waitNote();
      h.expireAck();
      const note = await reopened;
      note.onApply(note.value, sendAndSteer);
      await flush();
      const attempt = h.attempts.at(-1)!;
      assert.equal(attempt.request, first.request);
      assert.equal(attempt.sendAndSteer, sendAndSteer);
    }
    assert.equal(h.attempts.length, 3);
    h.attempts.at(-1)!.reply({ ok: true });
    await flush();
    assert.deepEqual(h.closedReasons, ["applied"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("native dialog cancel aborts a pending Apply and ignores its late success", async () => {
  const h = createHarness({ deferAck: true });
  try {
    const first = await startApply(h);
    const cancel = new Event("cancel", { cancelable: true });
    h.layer.dispatchEvent(cancel);
    assert.ok(cancel.defaultPrevented);
    assert.equal(first.signal.aborted, true);
    first.reply({ ok: true, reason: "" });
    await flush();
    assert.deepEqual(h.closedReasons, ["cancel"]);
    assert.equal(h.timers.size, 0);
    assert.equal(h.layer.open, false);
    assert.equal(h.view.listenerCount(), 0);
  } finally { h.overlay.close("test-cleanup"); }
});

test("Escape cancels active dictation before dismissing a capture note", async () => {
  const h = createHarness();
  try {
    h.loadImage();
    const ready = h.waitNote();
    clickEl(h.full);
    const note = await ready;
    const popup = findByClass(h.layer, "bpc-pop")!;
    h.input.value = "Keep this";
    for (const state of ["recording", "transcribing", "refining"]) {
      popup.setAttribute("data-voice", state);
      assert.equal(keydown(h.view, "Escape"), true);
      assert.equal(popup.getAttribute("data-voice"), "idle");
      assert.equal(h.getNote(), note);
      assert.equal(h.input.value, "Keep this");
      assert.deepEqual(h.closedReasons, []);
    }
    assert.equal(keydown(h.view, "Escape"), true);
    assert.deepEqual(h.closedReasons, ["cancel"]);
    assert.deepEqual(h.attempts, []);
  } finally { h.overlay.close("test-cleanup"); }
});

test("note editing keeps Ctrl+Enter and IME keys local, Escape cancels after a timeout", async () => {
  const h = createHarness({ deferAck: true });
  try {
    await startApply(h);
    const reopened = h.waitNote();
    h.expireAck();
    await reopened;
    assert.equal(keydown(h.view, "Enter", { ctrlKey: true }), false);
    keydown(h.view, "Escape", { isComposing: true });
    assert.deepEqual(h.closedReasons, []);
    assert.equal(keydown(h.view, "Escape"), true);
    assert.deepEqual(h.closedReasons, ["cancel"]);
    assert.deepEqual(h.noteCloses, ["close"]);
    assert.equal(h.view.wsCameraKey, undefined);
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
      const noteReady = h.waitNote();
      clickEl(h.full);
      const note = await noteReady;
      const thumbURL = findByClass(note.content, "pv-rc-thumb-img")!.src;
      const urls = [h.img.src, thumbURL];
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
