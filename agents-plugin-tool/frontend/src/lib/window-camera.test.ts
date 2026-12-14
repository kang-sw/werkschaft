import assert from "node:assert/strict";
import test from "node:test";
import { CAPTURE_IMAGE_MAX_BYTES, openFrozenOverlay, regionContext } from "./window-camera.ts";
import type { CaptureSpec, ComposerLike } from "./window-camera.ts";
import type { FrozenDOM } from "./window-capture-contract.ts";

// A local DOM/canvas stand-in drives pointer events, crop completion, the note,
// and Apply. No browser, shared host globals, or production hooks are needed.
type ListenerEntry = { fn: (e: Event) => void; once: boolean; capture: boolean };
class ElementStub {
  tagName: string;
  parent: ElementStub | null = null;
  children: ElementStub[] = [];
  style: Record<string, string> = {};
  className = "";
  type = "";
  title = "";
  innerHTML = "";
  hidden = false;
  disabled = false;
  tabIndex = 0;
  width = 0;
  height = 0;
  naturalWidth = 100;
  naturalHeight = 100;
  attrs = new Map<string, string>();
  pointerCaptures = 0;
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
      child.parent = this;
      this.children.push(child);
    }
  }
  appendChild(child: ElementStub): ElementStub { this.append(child); return child; }
  get lastChild(): ElementStub | undefined { return this.children.at(-1); }
  setAttribute(k: string, v: string): void { this.attrs.set(k, v); }
  getAttribute(k: string): string | null { return this.attrs.get(k) ?? null; }
  removeAttribute(k: string): void { this.attrs.delete(k); }
  hasClass(cls: string): boolean { return this.className.split(/\s+/).includes(cls); }
  closest(selector: string): ElementStub | null {
    for (let cur: ElementStub | null = this; cur; cur = cur.parent) {
      if (selector.startsWith(".") && cur.hasClass(selector.slice(1))) return cur;
      if (selector.startsWith("[") && selector.endsWith("]") && cur.attrs.has(selector.slice(1, -1))) return cur;
    }
    return null;
  }
  contains(child: ElementStub): boolean {
    for (let cur: ElementStub | null = child; cur; cur = cur.parent) if (cur === this) return true;
    return false;
  }
  setPointerCapture(): void { this.pointerCaptures++; }
  hasPointerCapture(): boolean { return false; }
  focus(): void {}
  remove(): void {
    if (!this.parent) return;
    this.parent.children = this.parent.children.filter((c) => c !== this);
    this.parent = null;
  }
  getContext() { return { drawImage: (...args: unknown[]) => { this.drawHook?.(args); } }; }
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

type NoteOpenEvent = {
  content: ElementStub;
  value: string;
  onApply: (text: string) => void;
  onCancel: (reason?: string) => void;
};

function createHarness(opts?: {
  view?: { innerWidth: number; innerHeight: number };
  viewport?: { width: number; height: number };
  natural?: { width: number; height: number };
  snapshot?: FrozenDOM | null;
  blobSize?: () => number;
  addResult?: { ok: boolean; reason?: string };
}) {
  const body = new ElementStub("body");
  const elements: ElementStub[] = [];
  const drawCalls: unknown[][] = [];
  const toasts: string[] = [];
  const closedReasons: string[] = [];
  const noteCloses: string[] = [];
  const attachedSpecs: CaptureSpec[] = [];
  const view = Object.assign(new EventTarget(), {
    innerWidth: opts?.view?.innerWidth ?? 100,
    innerHeight: opts?.view?.innerHeight ?? 100,
    requestAnimationFrame: () => 1,
    cancelAnimationFrame() {},
  });
  const doc = Object.assign(new ElementStub("document"), {
    defaultView: view,
    body,
    querySelector: () => null,
    createElement(tag: string) {
      const el = new ElementStub(tag, {
        onDraw: (args) => drawCalls.push(args),
        makeBlob: () => (opts?.blobSize ? sizedPng(opts.blobSize()) : new Blob(["png"], { type: "image/png" })),
      });
      if (tag === "img" && opts?.natural) {
        el.naturalWidth = opts.natural.width;
        el.naturalHeight = opts.natural.height;
      }
      elements.push(el);
      return el;
    },
  });
  let currentNote: NoteOpenEvent | null = null;
  const noteWaiters: Array<(ev: NoteOpenEvent) => void> = [];
  const waitNote = (): Promise<NoteOpenEvent> => new Promise((resolve) => { noteWaiters.push(resolve); });
  const composer: ComposerLike = {
    openCaptureNote(target) {
      currentNote = {
        content: target.content as unknown as ElementStub,
        value: target.value,
        onApply: target.onApply,
        onCancel: target.onCancel,
      };
      const next = noteWaiters.shift();
      if (next) next(currentNote);
      return { close(reason?: string) { noteCloses.push(reason || ""); } };
    },
    addPreviewRegionCapture(spec) {
      attachedSpecs.push(spec);
      return opts?.addResult ?? { ok: true };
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
    composer,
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
    overlay, doc, layer, img, bar, full, closeBtn, box, drawCalls, toasts, closedReasons, noteCloses, attachedSpecs,
    waitNote, getNote: () => currentNote,
    loadImage: () => img.dispatchEvent(new Event("load")),
  };
}

const flush = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 0));

for (const scenario of ["hit", "partial-hit", "empty", "partial-empty", "missing"] as const) {
  test("camera Apply stores projection and conservative outcome: " + scenario, { timeout: 5000 }, async () => {
    const hit = scenario === "hit" || scenario === "partial-hit";
    const snapshot: FrozenDOM | null = scenario === "missing" ? null : {
      viewport: { width: 100, height: 100 }, partial: scenario.startsWith("partial"), truncated: false,
      nodes: hit ? [{ id: 1, parent: null, segment: "button#save", text: "Save", rank: 1,
        rect: { x: 10, y: 10, width: 20, height: 20 }, textRect: { x: 12, y: 12, width: 5, height: 5 } }] : [],
    };
    const h = createHarness({ snapshot });
    try {
      h.loadImage();
      const noteReady = h.waitNote();
      pointer(h.layer, "pointerdown", 0, 0);
      pointer(h.layer, "pointermove", 50, 50);
      pointer(h.layer, "pointerup", 50, 50);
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

test("full-window button is placed before close, disabled until load, and attaches full viewport", { timeout: 5000 }, async () => {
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
    h.full.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
    await flush();
    assert.equal(h.drawCalls.length, 0);
    assert.equal(h.getNote(), null);

    h.loadImage();
    assert.equal(h.full.disabled, false, "enabled after image loads");

    const noteReady = h.waitNote();
    h.full.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
    const note = await noteReady;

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
  test("oversized " + mode + " refuses Apply with toolarge toast, reopens note, and accepts smaller reselect", { timeout: 5000 }, async () => {
    let nextSize = CAPTURE_IMAGE_MAX_BYTES + 1;
    const h = createHarness({ blobSize: () => nextSize });
    try {
      h.loadImage();
      const firstOpen = h.waitNote();
      if (mode === "crop") {
        pointer(h.layer, "pointerdown", 0, 0);
        pointer(h.layer, "pointermove", 80, 80);
        pointer(h.layer, "pointerup", 80, 80);
      } else {
        h.full.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
      }
      const note1 = await firstOpen;

      const reopened = h.waitNote();
      note1.onApply("Keep this note");
      const note2 = await reopened;
      assert.deepEqual(h.toasts, ["js.camera.apply.toolarge"]);
      assert.equal(h.attachedSpecs.length, 0, "addPreviewRegionCapture not called for oversized PNG");
      assert.equal(h.closedReasons.length, 0, "overlay remains open");
      assert.equal(note2.value, "Keep this note", "note text preserved on reopen");

      const reselectBtn = findByClass(note2.content, "pv-rc-reselect");
      assert.ok(reselectBtn);
      reselectBtn.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
      assert.equal(h.box.hidden, true);

      nextSize = 2048;
      const smallOpen = h.waitNote();
      pointer(h.layer, "pointerdown", 10, 10);
      pointer(h.layer, "pointermove", 40, 40);
      pointer(h.layer, "pointerup", 40, 40);
      const note3 = await smallOpen;
      note3.onApply("Smaller region");
      await flush();

      assert.equal(h.attachedSpecs.length, 1);
      assert.equal(h.attachedSpecs[0]!.image.size, 2048);
      assert.equal(h.attachedSpecs[0]!.note, "Smaller region");
      assert.deepEqual(h.closedReasons, ["applied"]);
    } finally { h.overlay.close("test-cleanup"); }
  });
}

test("PNG at exact CAPTURE_IMAGE_MAX_BYTES limit is accepted", { timeout: 5000 }, async () => {
  assert.equal(CAPTURE_IMAGE_MAX_BYTES, 10 * 1024 * 1024);
  const h = createHarness({ blobSize: () => CAPTURE_IMAGE_MAX_BYTES });
  try {
    h.loadImage();
    const noteReady = h.waitNote();
    h.full.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
    const note = await noteReady;
    note.onApply("Exact limit");
    await flush();
    assert.deepEqual(h.toasts, []);
    assert.equal(h.attachedSpecs.length, 1);
    assert.equal(h.attachedSpecs[0]!.image.size, CAPTURE_IMAGE_MAX_BYTES);
    assert.deepEqual(h.closedReasons, ["applied"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("bar pointerdown does not start a drag, reselect clears selection, and Escape cancels", { timeout: 5000 }, async () => {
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
    h.full.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
    await flush();
    assert.equal(h.drawCalls.length, 0, "selectFull ignored while dragging");

    const noteReady = h.waitNote();
    pointer(h.layer, "pointermove", 50, 50);
    pointer(h.layer, "pointerup", 50, 50);
    const note = await noteReady;
    assert.equal(h.box.hidden, false);

    // Reselect clears selection and closes the note.
    const reselectBtn = findByClass(note.content, "pv-rc-reselect");
    assert.ok(reselectBtn);
    reselectBtn.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
    assert.equal(h.box.hidden, true);
    assert.deepEqual(h.noteCloses, ["reselect"]);

    // Escape with no note open closes with cancel.
    const esc = new Event("keydown", { cancelable: true });
    Object.assign(esc, { key: "Escape" });
    h.doc.dispatchEvent(esc);
    assert.deepEqual(h.closedReasons, ["cancel"]);
  } finally { h.overlay.close("test-cleanup"); }
});

test("full-window button click listener is removed on close()", { timeout: 5000 }, async () => {
  const h = createHarness();
  h.loadImage();
  assert.equal(h.full.listenerCount("click"), 1);
  h.overlay.close("cancel");
  assert.equal(h.full.listenerCount("click"), 0);
  h.full.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
  await flush();
  assert.equal(h.drawCalls.length, 0);
  assert.equal(h.getNote(), null);
});
