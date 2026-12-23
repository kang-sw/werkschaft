import assert from "node:assert/strict";
import test from "node:test";
import {
  ANNOTATION_COLORS,
  ANNOTATION_HISTORY_CAP,
  ANNOTATION_WIDTHS,
  DEFAULT_ANNOTATION_COLOR,
  DEFAULT_ANNOTATION_WIDTH,
  ERASER_BASE_TOLERANCE_PX,
  clampPointToRect,
  clampToolbarPosition,
  clientToSource,
  compositeStrokesOnBlob,
  compositeStrokesOnCanvas,
  createAnnotationEngine,
  hitTestStroke,
  pointInRect,
  pointToSegmentDistance,
  renderOverlayCanvas,
  renderStrokes,
  segmentToSegmentDistance,
  segmentsIntersect,
  sourceScale,
  sourceToClient,
} from "./capture-annotation.ts";
import type { ContentViewport, Point, Stroke } from "./capture-annotation.ts";
import { createAnnotationOverlay } from "./capture-annotation-ui.ts";
import type { AnnotationLayoutSnapshot } from "./capture-annotation-ui.ts";

// Lightweight DOM + Canvas2D + ResizeObserver stub for testing capture-annotation-ui.ts.
type ListenerEntry = { fn: (e: Event) => void; once: boolean; capture: boolean };
type CanvasOp = { op: string; args: unknown[]; strokeStyle?: string; lineWidth?: number; fillStyle?: string };

class DomStub {
  tagName: string;
  parent: DomStub | null = null;
  children: DomStub[] = [];
  style: Record<string, string> = {};
  className = "";
  type = "";
  title = "";
  innerHTML = "";
  hidden = false;
  disabled = false;
  isContentEditable = false;
  width = 0;
  height = 0;
  attrs = new Map<string, string>();
  capturedPointers = new Set<number>();
  widthSets = 0;
  heightSets = 0;
  canvasOps: CanvasOp[] = [];
  ctxFillStyle = "";
  ctxStrokeStyle = "";
  ctxLineWidth = 1;
  ctxLineCap = "";
  ctxLineJoin = "";
  private _text = "";
  private _width = 0;
  private _height = 0;
  private listeners = new Map<string, ListenerEntry[]>();
  private docOwner: DocStub | null = null;

  constructor(tag = "div", docOwner: DocStub | null = null) {
    this.tagName = tag.toUpperCase();
    this.docOwner = docOwner;
    if (tag.toLowerCase() === "canvas") {
      Object.defineProperty(this, "width", {
        get: () => this._width,
        set: (v: number) => { this._width = v; this.widthSets++; },
        enumerable: true,
        configurable: true,
      });
      Object.defineProperty(this, "height", {
        get: () => this._height,
        set: (v: number) => { this._height = v; this.heightSets++; },
        enumerable: true,
        configurable: true,
      });
    }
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

  hasClass(cls: string): boolean {
    return this.className.split(/\s+/).filter(Boolean).includes(cls);
  }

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
    const path: DomStub[] = [];
    for (let cur: DomStub | null = this; cur; cur = cur.parent) path.push(cur);
    const ev = Object.create(event);
    Object.defineProperty(ev, "target", { value: this, configurable: true });
    let stopped = false;
    let prevented = false;
    ev.stopPropagation = () => { stopped = true; };
    ev.preventDefault = () => { prevented = true; event.preventDefault(); };
    Object.defineProperty(ev, "defaultPrevented", { get: () => prevented || event.defaultPrevented });
    const run = (node: DomStub, capture: boolean): void => {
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

  append(...children: DomStub[]): void {
    for (const child of children) {
      child.parent = this;
      this.children.push(child);
    }
  }

  appendChild(child: DomStub): DomStub {
    this.append(child);
    return child;
  }

  insertBefore(child: DomStub, ref: DomStub | null): DomStub {
    if (!ref) return this.appendChild(child);
    const idx = this.children.indexOf(ref);
    if (idx < 0) return this.appendChild(child);
    child.parent = this;
    this.children.splice(idx, 0, child);
    return child;
  }

  setAttribute(k: string, v: string): void { this.attrs.set(k, v); }
  getAttribute(k: string): string | null { return this.attrs.get(k) ?? null; }
  removeAttribute(k: string): void { this.attrs.delete(k); }

  closest(selector: string): DomStub | null {
    for (let cur: DomStub | null = this; cur; cur = cur.parent) {
      if (selector.startsWith(".") && cur.hasClass(selector.slice(1))) return cur;
      if (selector.startsWith("[") && selector.endsWith("]") && cur.attrs.has(selector.slice(1, -1))) return cur;
    }
    return null;
  }

  contains(child: DomStub | null): boolean {
    for (let cur: DomStub | null = child; cur; cur = cur.parent) if (cur === this) return true;
    return false;
  }

  setPointerCapture(id: number): void { this.capturedPointers.add(id); }
  hasPointerCapture(id: number): boolean { return this.capturedPointers.has(id); }
  releasePointerCapture(id: number): void { this.capturedPointers.delete(id); }

  focus(): void {
    if (this.docOwner) this.docOwner.activeElement = this;
  }

  blur(): void {
    if (this.docOwner && this.docOwner.activeElement === this) this.docOwner.activeElement = null;
  }

  remove(): void {
    if (!this.parent) return;
    this.parent.children = this.parent.children.filter((c) => c !== this);
    this.parent = null;
  }

  getContext(): CanvasRenderingContext2D {
    const ops = this.canvasOps;
    const owner = this;
    const ctx: Record<string, unknown> = {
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
    };
    const rec = (op: string) => (...args: unknown[]) => {
      const entry: CanvasOp = { op, args };
      if (op === "stroke") {
        entry.strokeStyle = owner.ctxStrokeStyle;
        entry.lineWidth = owner.ctxLineWidth;
      } else if (op === "fill") {
        entry.fillStyle = owner.ctxFillStyle;
      }
      ops.push(entry);
    };
    for (const op of [
      "save", "restore", "setTransform", "clearRect", "beginPath", "rect", "clip",
      "translate", "scale", "moveTo", "lineTo", "quadraticCurveTo", "stroke", "arc", "fill", "drawImage",
    ]) {
      ctx[op] = rec(op);
    }
    return ctx as unknown as CanvasRenderingContext2D;
  }
}

class DocStub extends DomStub {
  activeElement: DomStub | null = null;
  defaultView: Record<string, unknown>;

  constructor(view?: Record<string, unknown>) {
    super("document");
    this.defaultView = view ?? { devicePixelRatio: 1 };
  }

  createElement(tag: string): DomStub {
    return new DomStub(tag, this);
  }
}

function findByAttr(root: DomStub, attr: string, val?: string): DomStub[] {
  const out: DomStub[] = [];
  const walk = (node: DomStub): void => {
    const got = node.getAttribute(attr);
    if (got !== null && (val === undefined || got === val)) out.push(node);
    for (const c of node.children) walk(c);
  };
  walk(root);
  return out;
}

function makePointerEvent(
  type: string,
  x: number,
  y: number,
  overrides?: Partial<{ pointerId: number; isPrimary: boolean; pointerType: string; button: number }>,
): PointerEvent {
  const ev = new Event(type, { cancelable: true, bubbles: true });
  Object.assign(ev, {
    pointerId: overrides?.pointerId ?? 1,
    isPrimary: overrides?.isPrimary ?? true,
    pointerType: overrides?.pointerType ?? "mouse",
    button: overrides?.button ?? 0,
    clientX: x,
    clientY: y,
  });
  return ev as unknown as PointerEvent;
}

function makeKeyEvent(
  key: string,
  opts?: Partial<{ ctrlKey: boolean; metaKey: boolean; shiftKey: boolean; altKey: boolean; isComposing: boolean; defaultPrevented: boolean }>,
): KeyboardEvent {
  const ev = new Event("keydown", { cancelable: true, bubbles: true });
  Object.assign(ev, {
    key,
    ctrlKey: !!opts?.ctrlKey,
    metaKey: !!opts?.metaKey,
    shiftKey: !!opts?.shiftKey,
    altKey: !!opts?.altKey,
    isComposing: !!opts?.isComposing,
  });
  if (opts?.defaultPrevented) ev.preventDefault();
  return ev as unknown as KeyboardEvent;
}

// 1. Defaults & tool parameters (Decision (3936))

test("annotation defaults and tool parameters match Decision (3936)", () => {
  assert.deepEqual(ANNOTATION_COLORS, [
    "#FF3B30",
    "#FFD60A",
    "#34C759",
    "#0A84FF",
    "#FFFFFF",
    "#000000",
  ]);
  assert.equal(DEFAULT_ANNOTATION_COLOR, "#FF3B30");
  assert.deepEqual(ANNOTATION_WIDTHS, [2, 4, 8]);
  assert.equal(DEFAULT_ANNOTATION_WIDTH, 4);
  assert.equal(ANNOTATION_HISTORY_CAP, 100);

  const engine = createAnnotationEngine();
  assert.equal(engine.tool(), "pen");
  assert.equal(engine.color(), "#FF3B30");
  assert.equal(engine.width(), 4);
  assert.equal(engine.strokes().length, 0);
  assert.equal(engine.activeStroke(), null);
  assert.equal(engine.hasStrokes(), false);
  assert.equal(engine.canUndo(), false);
  assert.equal(engine.canRedo(), false);
  assert.equal(engine.undoCount(), 0);
  assert.equal(engine.redoCount(), 0);

  // Unknown colors or widths are ignored.
  engine.setColor("#123456" as typeof DEFAULT_ANNOTATION_COLOR);
  assert.equal(engine.color(), "#FF3B30");
  engine.setWidth(12 as typeof DEFAULT_ANNOTATION_WIDTH);
  assert.equal(engine.width(), 4);
});

// 2. Coordinate transforms & stroke storage

test("coordinate transforms round-trip across DPR, zoom, and contain offsets", () => {
  const vp: ContentViewport = {
    displayRect: { x: 40, y: 120, width: 320, height: 180 },
    sourceSize: { width: 1280, height: 720 },
  };
  assert.equal(sourceScale(vp), 4);

  const clientPt: Point = { x: 200, y: 210 };
  const srcPt = clientToSource(clientPt, vp)!;
  assert.deepEqual(srcPt, { x: 640, y: 360 });
  assert.deepEqual(sourceToClient(srcPt, vp), clientPt);

  // Non-uniform / zoomed viewport round-trip
  const zoomed: ContentViewport = {
    displayRect: { x: 15.5, y: 27.25, width: 500, height: 250 },
    sourceSize: { width: 1500, height: 1000 },
  };
  assert.equal(sourceScale(zoomed), (3 + 4) / 2);
  const s = clientToSource({ x: 115.5, y: 77.25 }, zoomed)!;
  assert.ok(Math.abs(s.x - 300) < 1e-9);
  assert.ok(Math.abs(s.y - 200) < 1e-9);
  const c = sourceToClient(s, zoomed)!;
  assert.ok(Math.abs(c.x - 115.5) < 1e-9);
  assert.ok(Math.abs(c.y - 77.25) < 1e-9);

  // Invalid viewports fail closed cleanly
  const bad: ContentViewport = { displayRect: { x: 0, y: 0, width: 0, height: 100 }, sourceSize: { width: 100, height: 100 } };
  assert.equal(clientToSource({ x: 10, y: 10 }, bad), null);
  assert.equal(sourceToClient({ x: 10, y: 10 }, bad), null);
  assert.equal(sourceScale(bad), 1);

  assert.equal(pointInRect({ x: 40, y: 120 }, vp.displayRect), true);
  assert.equal(pointInRect({ x: 39.9, y: 120 }, vp.displayRect), false);
  assert.deepEqual(clampPointToRect({ x: -10, y: 500 }, vp.displayRect), { x: 40, y: 300 });
});

test("stroke width scales with sourcePerDisplayPx and jitter points under 0.5px are deduplicated", () => {
  const engine = createAnnotationEngine();
  engine.setWidth(8);
  const scale = 2.5;
  const active = engine.beginStroke({ x: 100, y: 100 }, scale);
  assert.equal(active.width, 8 * 2.5);
  assert.equal(engine.hasStrokes(), true);

  // minDist = 0.5 * 2.5 = 1.25 source units
  assert.equal(engine.appendStrokePoint({ x: 100.8, y: 100.5 }, scale), false);
  assert.equal(engine.activeStroke()!.points.length, 1);

  assert.equal(engine.appendStrokePoint({ x: 102, y: 100 }, scale), true);
  assert.equal(engine.activeStroke()!.points.length, 2);
  assert.equal(engine.endStroke(), true);
  assert.equal(engine.strokes()[0]!.points.length, 2);
  assert.equal(engine.strokes()[0]!.width, 20);
});

test("moving or resizing selection box preserves anchored source stroke coordinates", () => {
  const doc = new DocStub({ devicePixelRatio: 2 });
  const layer = doc.createElement("div");
  const box = doc.createElement("div");
  box.className = "pv-rc-box";
  layer.appendChild(box);

  let selectionClient = { x: 20, y: 20, width: 100, height: 100 };
  const layout = (): AnnotationLayoutSnapshot => ({
    layerSize: { width: 400, height: 300 },
    layerOrigin: { x: 0, y: 0 },
    layerScale: 1,
    selectionClient,
    contentClient: { x: 0, y: 0, width: 200, height: 150 },
    sourceSize: { width: 400, height: 300 },
    dpr: 2,
  });

  const ctrl = createAnnotationOverlay({
    doc: doc as unknown as Document,
    layer: layer as unknown as HTMLElement,
    t: (k) => k,
    readLayout: layout,
    isNoteOpen: () => false,
    isHostDragging: () => false,
    onNext: () => {},
    onCancel: () => {},
  });

  const canvas = ctrl.canvas as unknown as DomStub;
  ctrl.enter("draw");
  ctrl.sync(layout());
  ctrl.handlePointerDown(makePointerEvent("pointerdown", 30, 40));
  ctrl.handlePointerMove(makePointerEvent("pointermove", 60, 80));
  ctrl.handlePointerUp(makePointerEvent("pointerup", 60, 80));

  const before = structuredClone(ctrl.strokes());
  assert.equal(before.length, 1);
  assert.deepEqual(before[0]!.points, [{ x: 60, y: 80 }, { x: 120, y: 160 }]);

  // Move and resize selectionClient: source coordinates stay invariant while clip updates.
  canvas.canvasOps.length = 0;
  selectionClient = { x: 50, y: 50, width: 140, height: 90 };
  ctrl.sync(layout());
  assert.deepEqual(ctrl.strokes(), before);

  const clipRect = canvas.canvasOps.find((c) => c.op === "rect");
  assert.deepEqual(clipRect?.args, [50, 50, 140, 90]);
  ctrl.dispose();
});

// 3. Stroke-unit eraser hit-testing

test("geometry helpers and hitTestStroke cover dots, multi-point strokes, and crossing swipes", () => {
  assert.equal(pointToSegmentDistance({ x: 5, y: 3 }, { x: 0, y: 0 }, { x: 10, y: 0 }), 3);
  assert.equal(pointToSegmentDistance({ x: 5, y: 3 }, { x: 5, y: 5 }, { x: 5, y: 5 }), 2);
  assert.equal(segmentsIntersect({ x: 0, y: 0 }, { x: 10, y: 10 }, { x: 0, y: 10 }, { x: 10, y: 0 }), true);
  assert.equal(segmentsIntersect({ x: 0, y: 0 }, { x: 10, y: 0 }, { x: 0, y: 5 }, { x: 10, y: 5 }), false);
  assert.equal(segmentToSegmentDistance({ x: 0, y: 0 }, { x: 10, y: 10 }, { x: 0, y: 10 }, { x: 10, y: 0 }), 0);

  const dot: Stroke = { id: 1, color: "#FF3B30", width: 4, points: [{ x: 50, y: 50 }] };
  assert.equal(hitTestStroke(dot, { x: 55, y: 50 }, { x: 55, y: 50 }, 6), true);
  assert.equal(hitTestStroke(dot, { x: 60, y: 50 }, { x: 60, y: 50 }, 6), false);

  const line: Stroke = { id: 2, color: "#0A84FF", width: 4, points: [{ x: 0, y: 50 }, { x: 100, y: 50 }] };
  // Fast swipe crossing vertically where neither endpoint is near y=50
  assert.equal(hitTestStroke(line, { x: 50, y: 0 }, { x: 50, y: 100 }, 0), true);
  assert.equal(hitTestStroke(line, { x: 120, y: 0 }, { x: 120, y: 100 }, 6), false);
});

test("eraser removes dots, multi-point strokes, fast swipes, respects DPR tolerance, and groups one gesture into one undo", () => {
  const engine = createAnnotationEngine();

  // Stroke 1: single dot at (20, 20)
  engine.beginStroke({ x: 20, y: 20 }, 1);
  engine.endStroke();
  // Stroke 2: horizontal line y=60, x=0..100
  engine.beginStroke({ x: 0, y: 60 }, 1);
  engine.appendStrokePoint({ x: 100, y: 60 }, 1);
  engine.endStroke();
  // Stroke 3: vertical line x=200, y=0..100
  engine.beginStroke({ x: 200, y: 0 }, 1);
  engine.appendStrokePoint({ x: 200, y: 100 }, 1);
  engine.endStroke();
  assert.equal(engine.strokes().length, 3);
  assert.equal(engine.undoCount(), 3);

  // Erasing empty space pushes zero undo entries
  assert.equal(engine.beginErase({ x: 400, y: 400 }, 1), false);
  assert.equal(engine.moveErase({ x: 420, y: 420 }, 1), false);
  assert.equal(engine.endErase(), false);
  assert.equal(engine.undoCount(), 3);

  // Scale-aware tolerance: stroke width is 4 (radius 2). At scale 1, tolerance=6 -> reach 8.
  // Point at y=75 is 15 away from line y=60: misses at scale=1, hits at scale=3 (reach 2 + 18 = 20).
  assert.equal(engine.beginErase({ x: 50, y: 75 }, 1), false);
  assert.equal(engine.endErase(), false);
  assert.equal(engine.strokes().length, 3);

  assert.equal(engine.beginErase({ x: 50, y: 75 }, 3), true);
  assert.equal(engine.endErase(), true);
  assert.equal(engine.strokes().length, 2);
  assert.equal(engine.undoCount(), 4);
  assert.equal(engine.undo(), true);
  assert.equal(engine.strokes().length, 3);

  // One continuous erase gesture hitting dot (20,20), crossing line y=60, and crossing x=200
  const undoBefore = engine.undoCount();
  assert.equal(engine.beginErase({ x: 20, y: 20 }, 1), true);
  assert.equal(engine.moveErase({ x: 50, y: 10 }, 1), false);
  // Fast crossing swipe over y=60
  assert.equal(engine.moveErase({ x: 50, y: 110 }, 1), true);
  // Fast crossing swipe over x=200
  assert.equal(engine.moveErase({ x: 250, y: 50 }, 1), true);
  assert.equal(engine.endErase(), true);

  assert.equal(engine.strokes().length, 0);
  assert.equal(engine.undoCount(), undoBefore + 1);
  assert.equal(engine.undo(), true);
  assert.equal(engine.strokes().length, 3);
});

// 4. Undo / Redo / Clear & 100-entry cap

test("undo, redo, clear, reset, and 100-entry history cap behave consistently", () => {
  const engine = createAnnotationEngine();
  assert.equal(engine.clear(), false);
  assert.equal(engine.undo(), false);
  assert.equal(engine.redo(), false);

  for (let i = 0; i < 105; i++) {
    engine.beginStroke({ x: i * 10, y: 10 }, 1);
    engine.appendStrokePoint({ x: i * 10 + 5, y: 20 }, 1);
    engine.endStroke();
  }
  assert.equal(engine.strokes().length, 105);
  assert.equal(engine.undoCount(), 100);

  // Clear all is undoable as one single step
  assert.equal(engine.clear(), true);
  assert.equal(engine.strokes().length, 0);
  assert.equal(engine.undoCount(), 100);
  assert.equal(engine.undo(), true);
  assert.equal(engine.strokes().length, 105);
  assert.equal(engine.redo(), true);
  assert.equal(engine.strokes().length, 0);
  assert.equal(engine.undo(), true);
  assert.equal(engine.strokes().length, 105);

  // New draw after undo clears redo stack
  assert.equal(engine.redoCount(), 1);
  engine.beginStroke({ x: 999, y: 999 }, 1);
  engine.endStroke();
  assert.equal(engine.redoCount(), 0);
  assert.equal(engine.canRedo(), false);

  // Undoing remaining entries stops cleanly at cap boundary (leaving oldest unrecorded strokes)
  let undone = 0;
  while (engine.undo()) undone++;
  assert.equal(undone, 100);

  // clearSilent wipes strokes/stacks while preserving tool/color/width
  engine.setTool("eraser");
  engine.setColor("#0A84FF");
  engine.setWidth(8);
  engine.beginStroke({ x: 1, y: 1 }, 1);
  engine.endStroke();
  engine.clearSilent();
  assert.equal(engine.strokes().length, 0);
  assert.equal(engine.canUndo(), false);
  assert.equal(engine.canRedo(), false);
  assert.equal(engine.tool(), "eraser");
  assert.equal(engine.color(), "#0A84FF");
  assert.equal(engine.width(), 8);

  // reset / dispose clears everything including tool/color/width
  engine.beginStroke({ x: 2, y: 2 }, 1);
  engine.dispose();
  assert.equal(engine.strokes().length, 0);
  assert.equal(engine.activeStroke(), null);
  assert.equal(engine.tool(), "pen");
  assert.equal(engine.color(), DEFAULT_ANNOTATION_COLOR);
  assert.equal(engine.width(), DEFAULT_ANNOTATION_WIDTH);
});

// 5. Toolbar clamping (clampToolbarPosition)

test("clampToolbarPosition chooses bottom, top, or inside-bottom and clamps horizontally", () => {
  const layer = { width: 800, height: 600 };
  const bar = { width: 400, height: 36 };

  // Room below -> bottom
  const pBottom = clampToolbarPosition({ x: 200, y: 100, width: 200, height: 100 }, bar, layer);
  assert.equal(pBottom.placement, "bottom");
  assert.equal(pBottom.top, 208);
  assert.equal(pBottom.left, 100);

  // Touches bottom edge, room above -> top
  const pTop = clampToolbarPosition({ x: 200, y: 400, width: 200, height: 190 }, bar, layer);
  assert.equal(pTop.placement, "top");
  assert.equal(pTop.top, 400 - 8 - 36);

  // Full-window selection -> inside-bottom clamped inside margin
  const pFull = clampToolbarPosition({ x: 0, y: 0, width: 800, height: 600 }, bar, layer);
  assert.equal(pFull.placement, "inside-bottom");
  assert.ok(pFull.top >= 8 && pFull.top <= layer.height - bar.height - 8);
  assert.equal(pFull.top, 600 - 36 - 8);

  // Horizontal clamping on left and right edges
  const pLeft = clampToolbarPosition({ x: 0, y: 100, width: 40, height: 40 }, bar, layer);
  assert.equal(pLeft.left, 8);
  const pRight = clampToolbarPosition({ x: 760, y: 100, width: 40, height: 40 }, bar, layer);
  assert.equal(pRight.left, 800 - 400 - 8);

  // topSafe blocks "top" placement when selection is near top bar
  const pSafe = clampToolbarPosition({ x: 200, y: 60, width: 200, height: 530 }, bar, layer, { topSafe: 44 });
  assert.equal(pSafe.placement, "inside-bottom");
  assert.ok(pSafe.top >= 8 && pSafe.top <= layer.height - bar.height - 8);
});

// 6. Rendering & Export compositing

test("renderStrokes uses quadraticCurveTo for >=3 pts, lineTo for 2 pts, and filled arc for 1 pt", () => {
  const canvas = new DomStub("canvas");
  const ctx = canvas.getContext();
  const s1: Stroke = { id: 1, color: "#FF3B30", width: 4, points: [{ x: 10, y: 10 }] };
  const s2: Stroke = { id: 2, color: "#FFD60A", width: 8, points: [{ x: 20, y: 20 }, { x: 40, y: 40 }] };
  const s3: Stroke = {
    id: 3,
    color: "#34C759",
    width: 2,
    points: [{ x: 0, y: 0 }, { x: 10, y: 20 }, { x: 30, y: 10 }, { x: 40, y: 40 }],
  };
  renderStrokes(ctx, [s1, s2], s3);

  const ops = canvas.canvasOps.map((o) => o.op);
  assert.ok(ops.includes("arc"));
  assert.ok(ops.includes("fill"));
  assert.ok(ops.includes("lineTo"));
  assert.ok(ops.includes("quadraticCurveTo"));
  assert.equal(canvas.canvasOps.filter((o) => o.op === "quadraticCurveTo").length, 2);
  assert.equal(canvas.canvasOps.find((o) => o.op === "fill")?.fillStyle, "#FF3B30");
  assert.equal(canvas.canvasOps.filter((o) => o.op === "stroke").length, 2);
});

test("renderOverlayCanvas sets DPR backing size without redundant reallocation and clips/transforms", () => {
  const canvas = new DomStub("canvas");
  const stroke: Stroke = { id: 1, color: "#FF3B30", width: 4, points: [{ x: 10, y: 10 }, { x: 20, y: 20 }] };
  const mapping = {
    layerSize: { width: 400, height: 300 },
    dpr: 2,
    contentInLayer: { x: 20, y: 10, width: 200, height: 150 },
    sourceSize: { width: 800, height: 600 },
    clipInLayer: { x: 40, y: 30, width: 100, height: 80 },
  };
  renderOverlayCanvas(canvas as unknown as HTMLCanvasElement, [stroke], null, mapping);
  assert.equal(canvas.width, 800);
  assert.equal(canvas.height, 600);
  assert.equal(canvas.widthSets, 1);
  assert.equal(canvas.heightSets, 1);

  assert.deepEqual(canvas.canvasOps.find((o) => o.op === "setTransform")?.args, [2, 0, 0, 2, 0, 0]);
  assert.deepEqual(canvas.canvasOps.find((o) => o.op === "rect")?.args, [40, 30, 100, 80]);
  assert.deepEqual(canvas.canvasOps.find((o) => o.op === "translate")?.args, [20, 10]);
  assert.deepEqual(canvas.canvasOps.find((o) => o.op === "scale")?.args, [0.25, 0.25]);

  // Second call with identical size must not reassign canvas.width / canvas.height
  renderOverlayCanvas(canvas as unknown as HTMLCanvasElement, [stroke], null, mapping);
  assert.equal(canvas.widthSets, 1);
  assert.equal(canvas.heightSets, 1);
});

test("compositeStrokesOnCanvas clips, scales, and translates; compositeStrokesOnBlob short-circuits when empty", async () => {
  const canvas = new DomStub("canvas");
  const ctx = canvas.getContext();
  const strokes: Stroke[] = [
    { id: 1, color: "#0A84FF", width: 6, points: [{ x: 110, y: 60 }, { x: 150, y: 90 }] },
  ];
  compositeStrokesOnCanvas(ctx, strokes, { x: 100, y: 50, width: 200, height: 100 }, { width: 400, height: 200 });

  const ops = canvas.canvasOps;
  assert.equal(ops[0]?.op, "save");
  assert.deepEqual(ops.find((o) => o.op === "rect")?.args, [0, 0, 400, 200]);
  assert.ok(ops.some((o) => o.op === "clip"));
  assert.deepEqual(ops.find((o) => o.op === "scale")?.args, [2, 2]);
  assert.deepEqual(ops.find((o) => o.op === "translate")?.args, [-100, -50]);
  assert.ok(ops.some((o) => o.op === "stroke" && o.strokeStyle === "#0A84FF" && o.lineWidth === 6));
  assert.equal(ops.at(-1)?.op, "restore");

  const doc = new DocStub();
  const orig = new Blob(["orig"], { type: "image/png" });
  const same = await compositeStrokesOnBlob(doc as unknown as Document, orig, [], { x: 0, y: 0, width: 100, height: 100 });
  assert.equal(same, orig);

  // Non-empty strokes composite onto a fresh PNG blob using createImageBitmap + canvas.toBlob
  const prevCreateBitmap = (globalThis as Record<string, unknown>).createImageBitmap;
  let closedBitmap = false;
  let bakedCanvas: DomStub | null = null;
  const origCreateElement = doc.createElement.bind(doc);
  doc.createElement = (tag: string): DomStub => {
    const el = origCreateElement(tag);
    if (tag === "canvas") {
      bakedCanvas = el;
      (el as unknown as { toBlob: (cb: (b: Blob | null) => void) => void }).toBlob = (cb) => {
        cb(new Blob(["baked"], { type: "image/png" }));
      };
    }
    return el;
  };
  (globalThis as Record<string, unknown>).createImageBitmap = async () => ({
    width: 400,
    height: 200,
    close: () => { closedBitmap = true; },
  });
  try {
    const out = await compositeStrokesOnBlob(doc as unknown as Document, orig, strokes, { x: 100, y: 50, width: 200, height: 100 });
    assert.notEqual(out, orig);
    assert.equal(out.type, "image/png");
    assert.equal(closedBitmap, true);
    assert.ok(bakedCanvas);
    const bakedOps = (bakedCanvas as DomStub).canvasOps.map((o) => o.op);
    assert.ok(bakedOps.includes("drawImage"));
    assert.ok(bakedOps.includes("scale"));
    assert.ok(bakedOps.includes("stroke"));
  } finally {
    if (prevCreateBitmap === undefined) delete (globalThis as Record<string, unknown>).createImageBitmap;
    else (globalThis as Record<string, unknown>).createImageBitmap = prevCreateBitmap;
  }
});

// 7. Step 2 UI controller (createAnnotationOverlay)

test("createAnnotationOverlay handles toolbar clicks, pointer routing, keyboard shortcuts, and dispose", () => {
  const observedRO: DomStub[] = [];
  let roCallback: ResizeObserverCallback | null = null;
  let roDisconnected = false;
  class StubRO {
    constructor(cb: ResizeObserverCallback) { roCallback = cb; }
    observe(target: Element): void { observedRO.push(target as unknown as DomStub); }
    unobserve(): void {}
    disconnect(): void { roDisconnected = true; }
  }

  const doc = new DocStub({ devicePixelRatio: 2, ResizeObserver: StubRO });
  const layer = doc.createElement("div");
  const selBox = doc.createElement("div");
  selBox.className = "pv-rc-box";
  const wcamBar = doc.createElement("div");
  wcamBar.className = "wcam-bar";
  const wcamFull = doc.createElement("button");
  wcamBar.appendChild(wcamFull);
  layer.append(selBox, wcamBar);

  let noteOpen = false;
  let hostDragging = false;
  let nextCount = 0;
  let cancelCount = 0;
  let mutateCount = 0;
  const modes: string[] = [];

  const ctrl = createAnnotationOverlay({
    doc: doc as unknown as Document,
    layer: layer as unknown as HTMLElement,
    t: (k) => k,
    readLayout: () => ({
      layerSize: { width: 800, height: 600 },
      layerOrigin: { x: 0, y: 0 },
      layerScale: 1,
      selectionClient: { x: 100, y: 100, width: 300, height: 200 },
      contentClient: { x: 0, y: 0, width: 800, height: 600 },
      sourceSize: { width: 1600, height: 1200 },
      dpr: 2,
    }),
    isNoteOpen: () => noteOpen,
    isHostDragging: () => hostDragging,
    onNext: () => { nextCount++; },
    onCancel: () => { cancelCount++; },
    onMutate: () => { mutateCount++; },
    onModeChange: (m) => { modes.push(m); },
  });

  const canvas = ctrl.canvas as unknown as DomStub;
  const toolbar = ctrl.toolbar as unknown as DomStub;
  assert.equal(layer.children[0], canvas, "canvas mounted before .pv-rc-box");
  assert.equal(toolbar.getAttribute("data-bpc-exempt"), "");
  assert.equal(canvas.hidden, true);
  assert.equal(toolbar.hidden, true);
  assert.deepEqual(observedRO, [toolbar]);

  // Enter Draw mode and sync layout
  const initialLayout: AnnotationLayoutSnapshot = {
    layerSize: { width: 800, height: 600 },
    layerOrigin: { x: 0, y: 0 },
    layerScale: 1,
    selectionClient: { x: 100, y: 100, width: 300, height: 200 },
    contentClient: { x: 0, y: 0, width: 800, height: 600 },
    sourceSize: { width: 1600, height: 1200 },
    dpr: 2,
  };
  ctrl.enter("draw");
  ctrl.sync(initialLayout);
  assert.equal(layer.getAttribute("data-annotate-mode"), "draw");
  assert.equal(layer.getAttribute("data-annotate-tool"), "pen");
  assert.equal(canvas.hidden, false);
  assert.equal(toolbar.hidden, false);

  // Trigger ResizeObserver callback to verify passive toolbar resize handling
  assert.ok(roCallback);
  (roCallback as ResizeObserverCallback)(
    [{ borderBoxSize: [{ inlineSize: 420, blockSize: 38 }], contentRect: { width: 420, height: 38 } } as unknown as ResizeObserverEntry],
    {} as ResizeObserver,
  );
  assert.equal(toolbar.getAttribute("data-placement"), "bottom");

  const btn = (action: string, extraAttr?: [string, string]): DomStub => {
    const hits = findByAttr(toolbar, "data-annotate-action", action);
    if (!extraAttr) return hits[0]!;
    return hits.find((el) => el.getAttribute(extraAttr[0]) === extraAttr[1])!;
  };
  const click = (el: DomStub): void => {
    el.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
  };

  assert.equal(btn("undo").disabled, true);
  assert.equal(btn("redo").disabled, true);
  assert.equal(btn("clear").disabled, true);

  // Exempt selector returns true without preventDefault
  const exemptEv = makePointerEvent("pointerdown", 10, 10);
  Object.defineProperty(exemptEv, "target", { value: wcamFull });
  assert.equal(ctrl.handlePointerDown(exemptEv), true);
  assert.equal(exemptEv.defaultPrevented, false);

  // Click outside selection in Draw mode is swallowed without starting a stroke
  assert.equal(ctrl.handlePointerDown(makePointerEvent("pointerdown", 20, 20)), true);
  assert.equal(ctrl.isDrawing(), false);

  // Draw stroke inside selection
  assert.equal(ctrl.handlePointerDown(makePointerEvent("pointerdown", 150, 150)), true);
  assert.equal(ctrl.isDrawing(), true);
  assert.equal(ctrl.handlePointerMove(makePointerEvent("pointermove", 200, 180)), true);
  assert.equal(ctrl.handlePointerUp(makePointerEvent("pointerup", 200, 180)), true);
  assert.equal(ctrl.isDrawing(), false);
  assert.equal(ctrl.strokes().length, 1);
  assert.equal(mutateCount, 1);
  assert.equal(btn("undo").disabled, false);
  assert.equal(btn("clear").disabled, false);

  // Switch to Eraser, then selecting color/width auto-switches back to Draw + Pen
  click(btn("eraser"));
  assert.equal(layer.getAttribute("data-annotate-tool"), "eraser");
  click(btn("adjust"));
  assert.equal(layer.getAttribute("data-annotate-mode"), "adjust");
  click(btn("color", ["data-annotate-color", "#0A84FF"]));
  assert.equal(layer.getAttribute("data-annotate-mode"), "draw");
  assert.equal(layer.getAttribute("data-annotate-tool"), "pen");
  assert.equal(ctrl.engine.color(), "#0A84FF");

  click(btn("eraser"));
  click(btn("width", ["data-annotate-width", "8"]));
  assert.equal(layer.getAttribute("data-annotate-tool"), "pen");
  assert.equal(ctrl.engine.width(), 8);

  // Keyboard Undo / Redo (Ctrl+Z, Cmd+Z, Ctrl+Y, Cmd+Shift+Z)
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("z", { ctrlKey: true })), true);
  assert.equal(ctrl.strokes().length, 0);
  assert.equal(btn("redo").disabled, false);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("y", { ctrlKey: true })), true);
  assert.equal(ctrl.strokes().length, 1);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("z", { metaKey: true })), true);
  assert.equal(ctrl.strokes().length, 0);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Z", { metaKey: true, shiftKey: true })), true);
  assert.equal(ctrl.strokes().length, 1);

  // Toolbar Undo / Redo / Clear clicks
  click(btn("undo"));
  assert.equal(ctrl.strokes().length, 0);
  click(btn("redo"));
  assert.equal(ctrl.strokes().length, 1);

  // Eraser tool via pointer swipe removes stroke and fires onMutate
  const mutatesBeforeErase = mutateCount;
  click(btn("eraser"));
  assert.equal(ctrl.handlePointerDown(makePointerEvent("pointerdown", 145, 145)), true);
  assert.equal(ctrl.handlePointerMove(makePointerEvent("pointermove", 205, 185)), true);
  assert.equal(ctrl.handlePointerUp(makePointerEvent("pointerup", 205, 185)), true);
  assert.equal(ctrl.strokes().length, 0);
  assert.ok(mutateCount > mutatesBeforeErase);
  click(btn("undo"));
  assert.equal(ctrl.strokes().length, 1);
  click(btn("pen"));

  click(btn("clear"));
  assert.equal(ctrl.strokes().length, 0);
  click(btn("undo"));
  assert.equal(ctrl.strokes().length, 1);

  // Adjust mode: handlePointerDown returns false so host drag works
  click(btn("adjust"));
  assert.equal(layer.getAttribute("data-annotate-mode"), "adjust");
  assert.equal(ctrl.handlePointerDown(makePointerEvent("pointerdown", 150, 150)), false);

  // Escape in Adjust mode while host dragging is swallowed
  hostDragging = true;
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Escape")), true);
  assert.equal(layer.getAttribute("data-annotate-mode"), "adjust");
  assert.equal(cancelCount, 0);
  hostDragging = false;

  // Escape in Adjust mode returns to Draw mode without calling onCancel (Decision (3948)=c)
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Escape")), true);
  assert.equal(layer.getAttribute("data-annotate-mode"), "draw");
  assert.equal(cancelCount, 0);

  // Enter ignored when editable element focused, overlay button focused, producing, or note open
  const input = doc.createElement("input");
  input.focus();
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Enter")), false);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("z", { ctrlKey: true })), false);
  input.blur();

  btn("pen").focus();
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Enter")), false);
  btn("pen").blur();

  ctrl.setProducing(true);
  assert.equal(btn("next").disabled, true);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Enter")), true);
  assert.equal(nextCount, 0);
  ctrl.setProducing(false);

  noteOpen = true;
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Enter")), false);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Escape")), false);
  noteOpen = false;

  // Enter & Next button trigger onNext
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Enter")), true);
  assert.equal(nextCount, 1);
  click(btn("next"));
  assert.equal(nextCount, 2);

  // Escape while actively drawing is swallowed; pointercancel ends active stroke without appending cancel point
  assert.equal(ctrl.handlePointerDown(makePointerEvent("pointerdown", 150, 150)), true);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Escape")), true);
  assert.equal(cancelCount, 0);
  assert.equal(ctrl.handlePointerUp(makePointerEvent("pointercancel", 160, 160)), true);
  assert.equal(ctrl.isDrawing(), false);
  assert.equal(ctrl.strokes().length, 2);
  assert.equal(ctrl.strokes()[1]!.points.length, 1, "pointercancel omits final cancel point");

  // Switching mode mid-stroke cancels active draft without committing
  assert.equal(ctrl.handlePointerDown(makePointerEvent("pointerdown", 150, 150)), true);
  ctrl.setMode("adjust");
  assert.equal(ctrl.isDrawing(), false);
  assert.equal(ctrl.strokes().length, 2);
  ctrl.setMode("draw");

  // Escape in Draw mode calls onCancel
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Escape")), true);
  assert.equal(cancelCount, 1);

  // Dispose cleans up observer, DOM elements, attributes, buffers, and renders subsequent calls no-ops
  ctrl.dispose();
  assert.equal(roDisconnected, true);
  assert.equal(canvas.parent, null);
  assert.equal(toolbar.parent, null);
  assert.equal(layer.getAttribute("data-annotate-mode"), null);
  assert.equal(layer.getAttribute("data-annotate-tool"), null);
  assert.equal(ctrl.strokes().length, 0);

  ctrl.enter("draw");
  assert.equal(layer.getAttribute("data-annotate-mode"), null);
  assert.equal(ctrl.handlePointerDown(makePointerEvent("pointerdown", 150, 150)), false);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Escape")), false);
  assert.equal(modes.length > 0, true);
});

test("createAnnotationOverlay clamps toolbar position and maxWidth inside visibleBoundsClient", () => {
  const doc = new DocStub({ devicePixelRatio: 1 });
  const layer = doc.createElement("div");
  const layout: AnnotationLayoutSnapshot = {
    layerSize: { width: 800, height: 300 },
    layerOrigin: { x: 0, y: 0 },
    layerScale: 1,
    selectionClient: { x: 15, y: 12, width: 245, height: 148 },
    contentClient: { x: 0, y: 0, width: 800, height: 300 },
    sourceSize: { width: 800, height: 300 },
    visibleBoundsClient: { x: 0, y: 0, width: 260, height: 160 },
    dpr: 1,
  };
  const ctrl = createAnnotationOverlay({
    doc: doc as unknown as Document,
    layer: layer as unknown as HTMLElement,
    t: (k) => k,
    readLayout: () => layout,
    isNoteOpen: () => false,
    isHostDragging: () => false,
    onNext: () => {},
    onCancel: () => {},
  });
  ctrl.sync(layout);
  ctrl.enter("draw");

  assert.equal(ctrl.toolbar.style.maxWidth, "244px");
  const left = parseFloat(ctrl.toolbar.style.left);
  const top = parseFloat(ctrl.toolbar.style.top);
  assert.equal(left >= 8 && left <= 260 - 8, true, `toolbar left ${left} stays inside clipped width`);
  assert.equal(top >= 8 && top <= 160 - 8, true, `toolbar top ${top} stays inside clipped height`);

  // Clearing visibleBoundsClient restores full-layer CSS max-width.
  ctrl.sync({ ...layout, visibleBoundsClient: null });
  assert.equal(ctrl.toolbar.style.maxWidth, "");
  ctrl.dispose();
});

test("createAnnotationOverlay supports optional nextLabel and nextTitle overrides while preserving defaults and Enter", () => {
  const doc = new DocStub({ devicePixelRatio: 1 });
  const layer = doc.createElement("div");
  const layout: AnnotationLayoutSnapshot = {
    layerSize: { width: 800, height: 600 },
    layerOrigin: { x: 0, y: 0 },
    layerScale: 1,
    selectionClient: { x: 100, y: 100, width: 300, height: 200 },
    contentClient: { x: 0, y: 0, width: 800, height: 600 },
    sourceSize: { width: 800, height: 600 },
    dpr: 1,
  };

  // Default behavior (preview-region.js card capture) keeps Next label and title.
  const defCtrl = createAnnotationOverlay({
    doc: doc as unknown as Document,
    layer: layer as unknown as HTMLElement,
    t: (k) => k,
    readLayout: () => layout,
    isNoteOpen: () => false,
    isHostDragging: () => false,
    onNext: () => {},
    onCancel: () => {},
  });
  const defNext = findByAttr(defCtrl.toolbar as unknown as DomStub, "data-annotate-action", "next")[0]!;
  assert.equal(defNext.title, "js.capture.annotate.next.title");
  assert.equal(defNext.getAttribute("aria-label"), "js.capture.annotate.next.title");
  assert.equal(defNext.children[0]?.textContent, "js.capture.annotate.next");
  defCtrl.dispose();

  // Custom override (window-camera instant attach) uses Attach label and tooltip and keeps Enter -> onNext.
  let nextCount = 0;
  const customCtrl = createAnnotationOverlay({
    doc: doc as unknown as Document,
    layer: layer as unknown as HTMLElement,
    t: (k) => k,
    readLayout: () => layout,
    isNoteOpen: () => false,
    isHostDragging: () => false,
    nextLabel: "Attach",
    nextTitle: "Attach to message (Enter)",
    onNext: () => { nextCount++; },
    onCancel: () => {},
  });
  customCtrl.enter("draw");
  customCtrl.sync(layout);
  const customNext = findByAttr(customCtrl.toolbar as unknown as DomStub, "data-annotate-action", "next")[0]!;
  assert.equal(customNext.title, "Attach to message (Enter)");
  assert.equal(customNext.getAttribute("aria-label"), "Attach to message (Enter)");
  assert.equal(customNext.children[0]?.textContent, "Attach");

  customNext.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
  assert.equal(nextCount, 1);
  assert.equal(customCtrl.handleKeyDown(makeKeyEvent("Enter")), true);
  assert.equal(nextCount, 2);
  customCtrl.dispose();
});

test("setProducing(true) freezes toolbar buttons, pointer drawing, and undo/redo shortcuts until restored", () => {
  const doc = new DocStub({ devicePixelRatio: 1 });
  const layer = doc.createElement("div");
  const layout: AnnotationLayoutSnapshot = {
    layerSize: { width: 800, height: 600 },
    layerOrigin: { x: 0, y: 0 },
    layerScale: 1,
    selectionClient: { x: 100, y: 100, width: 300, height: 200 },
    contentClient: { x: 0, y: 0, width: 800, height: 600 },
    sourceSize: { width: 800, height: 600 },
    dpr: 1,
  };
  let mutations = 0;
  let cancels = 0;
  const ctrl = createAnnotationOverlay({
    doc: doc as unknown as Document,
    layer: layer as unknown as HTMLElement,
    t: (k) => k,
    readLayout: () => layout,
    isNoteOpen: () => false,
    isHostDragging: () => false,
    onMutate: () => { mutations++; },
    onNext: () => {},
    onCancel: () => { cancels++; },
  });
  ctrl.enter("draw");
  ctrl.sync(layout);
  // Draw one stroke so undo and clear are enabled.
  ctrl.handlePointerDown(makePointerEvent("pointerdown", 150, 150, { pointerId: 1 }));
  ctrl.handlePointerMove(makePointerEvent("pointermove", 220, 180, { pointerId: 1 }));
  ctrl.handlePointerUp(makePointerEvent("pointerup", 220, 180, { pointerId: 1 }));
  assert.equal(ctrl.strokes().length, 1);
  assert.equal(mutations, 1);

  const undoBtn = findByAttr(ctrl.toolbar as unknown as DomStub, "data-annotate-action", "undo")[0]!;
  const redoBtn = findByAttr(ctrl.toolbar as unknown as DomStub, "data-annotate-action", "redo")[0]!;
  const clearBtn = findByAttr(ctrl.toolbar as unknown as DomStub, "data-annotate-action", "clear")[0]!;
  const adjustBtn = findByAttr(ctrl.toolbar as unknown as DomStub, "data-annotate-action", "adjust")[0]!;
  const penBtn = findByAttr(ctrl.toolbar as unknown as DomStub, "data-annotate-action", "pen")[0]!;
  const eraserBtn = findByAttr(ctrl.toolbar as unknown as DomStub, "data-annotate-action", "eraser")[0]!;
  const nextBtn = findByAttr(ctrl.toolbar as unknown as DomStub, "data-annotate-action", "next")[0]!;
  assert.equal(undoBtn.disabled, false);
  assert.equal(clearBtn.disabled, false);

  ctrl.setProducing(true);
  for (const btn of [penBtn, eraserBtn, undoBtn, redoBtn, clearBtn, adjustBtn, nextBtn]) {
    assert.equal(btn.disabled, true, `${btn.getAttribute("data-annotate-action")} disabled while producing`);
  }
  // Keyboard undo/redo and synthetic button clicks are consumed without mutating strokes.
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("z", { ctrlKey: true })), true);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("z", { metaKey: true })), true);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("y", { ctrlKey: true })), true);
  undoBtn.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
  clearBtn.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
  adjustBtn.dispatchEvent(new Event("click", { cancelable: true, bubbles: true }));
  assert.equal(ctrl.strokes().length, 1);
  assert.equal(ctrl.mode(), "draw");
  assert.equal(mutations, 1);

  // Restoring producing=false re-enables editing buttons and shortcuts.
  ctrl.setProducing(false);
  assert.equal(undoBtn.disabled, false);
  assert.equal(clearBtn.disabled, false);
  assert.equal(adjustBtn.disabled, false);
  assert.equal(nextBtn.disabled, false);
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("z", { ctrlKey: true })), true);
  assert.equal(ctrl.strokes().length, 0);
  assert.equal(mutations, 2);

  // Escape still cancels.
  assert.equal(ctrl.handleKeyDown(makeKeyEvent("Escape")), true);
  assert.equal(cancels, 1);
  ctrl.dispose();
});
