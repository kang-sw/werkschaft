import assert from "node:assert/strict";
import test from "node:test";
import {
  BUTTON_SIZE,
  DRAG_THRESHOLD_PX,
  KEYBOARD_FAST_STEP_PX,
  KEYBOARD_STEP_PX,
  STORAGE_KEY,
  clampPoint,
  computeContentBounds,
  computeDefaultPosition,
  computeFloatingPopupRect,
  computePopupSafeArea,
  computeTooltipAlignment,
  createDragController,
  detectLayoutMode,
  readStoredPositions,
  resolveLauncherPosition,
  writeStoredPositions,
  type ContentBounds,
  type DragEventTargetLike,
  type DragTargetLike,
  type LauncherLayoutMode,
  type LauncherPoint,
  type LayoutMeasurement,
  type RectLike,
  type StorageLike,
  type TooltipAlignment,
} from "./companion-launcher.ts";

function rect(left: number, top: number, width: number, height: number): RectLike {
  return { left, top, right: left + width, bottom: top + height, width, height };
}

function overlaps(a: RectLike, b: RectLike): boolean {
  return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
}

class MemoryStorage implements StorageLike {
  map = new Map<string, string>();
  writes = 0;
  removes = 0;
  throwOnRead = false;
  throwOnWrite = false;

  getItem(key: string): string | null {
    if (this.throwOnRead) throw new Error("storage read denied");
    return this.map.get(key) ?? null;
  }

  setItem(key: string, value: string): void {
    if (this.throwOnWrite) throw new Error("storage quota exceeded");
    this.writes++;
    this.map.set(key, value);
  }

  removeItem(key: string): void {
    if (this.throwOnWrite) throw new Error("storage write denied");
    this.removes++;
    this.map.delete(key);
  }
}

class FakeTarget implements DragTargetLike, DragEventTargetLike {
  listeners = new Map<string, Set<(event: unknown) => void>>();
  captured = new Set<number>();
  captureCalls: number[] = [];
  releaseCalls: number[] = [];

  addEventListener(type: string, fn: (event: unknown) => void): void {
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(fn);
  }

  removeEventListener(type: string, fn: (event: unknown) => void): void {
    this.listeners.get(type)?.delete(fn);
  }

  dispatch(type: string, event: unknown): void {
    for (const fn of [...(this.listeners.get(type) ?? [])]) {
      fn(event);
    }
  }

  listenerCount(): number {
    let n = 0;
    for (const set of this.listeners.values()) n += set.size;
    return n;
  }

  setPointerCapture(pointerId: number): void {
    this.captured.add(pointerId);
    this.captureCalls.push(pointerId);
  }

  releasePointerCapture(pointerId: number): void {
    this.captured.delete(pointerId);
    this.releaseCalls.push(pointerId);
  }

  hasPointerCapture(pointerId: number): boolean {
    return this.captured.has(pointerId);
  }
}

function makeHarness(opts?: {
  layout?: LauncherLayoutMode;
  viewport?: { width: number; height: number };
  topFixedBottom?: number;
  bottomFixedTop?: number;
  measurement?: LayoutMeasurement;
  storage?: StorageLike | null;
  floating?: boolean;
}) {
  let layout: LauncherLayoutMode = opts?.layout ?? "split";
  let viewport = opts?.viewport ?? { width: 1280, height: 800 };
  let topFixedBottom = opts?.topFixedBottom ?? 36;
  let bottomFixedTop = opts?.bottomFixedTop ?? viewport.height - 26;
  let floating = opts?.floating ?? true;
  let measurement: LayoutMeasurement = opts?.measurement ?? {
    leftPane: rect(12, 44, 520, 720),
    rightBoard: rect(544, 44, 724, 720),
    composer: rect(24, 650, 496, 108),
    obstacles: [
      rect(34, 724, 28, 28), // mic
      rect(476, 668, 32, 32), // send
      rect(556, 52, 680, 40), // board toolbar
      rect(1238, 340, 22, 120), // board dial
    ],
  };
  const storage = opts && "storage" in opts ? opts.storage : new MemoryStorage();
  const button = new FakeTarget();
  const doc = new FakeTarget();
  const win = new FakeTarget();
  const applied: Array<{ point: LauncherPoint; tip: TooltipAlignment; bounds: ContentBounds }> = [];
  const dragStates: boolean[] = [];
  let repositions = 0;
  let nextRaf = 1;
  const rafQueue = new Map<number, () => void>();
  const microQueue = new Map<number, () => void>();
  let nextMicro = 1;

  const ctrl = createDragController({
    button,
    doc,
    win,
    storage,
    isFloating: () => floating,
    measure: () => {
      const shell = {
        viewport,
        well: rect(6, topFixedBottom, viewport.width - 12, bottomFixedTop - topFixedBottom),
        topFixedBottom,
        bottomFixedTop,
      };
      return {
        layout,
        measurement,
        bounds: computeContentBounds(shell, BUTTON_SIZE),
        popupSafeArea: computePopupSafeArea(shell),
      };
    },
    applyPosition: (point, tip, bounds) => {
      applied.push({ point: { ...point }, tip: { ...tip }, bounds: { ...bounds } });
    },
    onDragStateChange: (dragging) => dragStates.push(dragging),
    onReposition: () => {
      repositions++;
    },
    raf: (cb) => {
      const id = nextRaf++;
      rafQueue.set(id, cb);
      return id;
    },
    cancelRaf: (id) => {
      rafQueue.delete(id);
    },
    scheduleMicroClear: (cb) => {
      const id = nextMicro++;
      microQueue.set(id, cb);
      return id as unknown as ReturnType<typeof setTimeout>;
    },
    cancelMicroClear: (id) => {
      microQueue.delete(id as unknown as number);
    },
  });

  const flushRaf = () => {
    for (const [id, cb] of [...rafQueue.entries()]) {
      rafQueue.delete(id);
      cb();
    }
  };
  const flushMicro = () => {
    for (const [id, cb] of [...microQueue.entries()]) {
      microQueue.delete(id);
      cb();
    }
  };

  return {
    ctrl,
    storage,
    button,
    doc,
    win,
    applied,
    dragStates,
    get repositions() {
      return repositions;
    },
    flushRaf,
    flushMicro,
    setLayout(next: LauncherLayoutMode) {
      layout = next;
    },
    setViewport(width: number, height: number, nextTop = topFixedBottom, nextBottom = height - 26) {
      viewport = { width, height };
      topFixedBottom = nextTop;
      bottomFixedTop = nextBottom;
    },
    setMeasurement(next: LayoutMeasurement) {
      measurement = next;
    },
    setFloating(next: boolean) {
      floating = next;
    },
  };
}

test("storage key is distinct from popup size key and handles malformed or unavailable storage", () => {
  assert.notEqual(STORAGE_KEY, "ws.companion.messenger.size");

  assert.deepEqual(readStoredPositions(null), {});
  assert.deepEqual(readStoredPositions(undefined), {});

  const broken = new MemoryStorage();
  broken.map.set(STORAGE_KEY, "{not valid json");
  assert.deepEqual(readStoredPositions(broken), {});

  broken.map.set(STORAGE_KEY, "[]");
  assert.deepEqual(readStoredPositions(broken), {});

  broken.map.set(STORAGE_KEY, JSON.stringify({ single: { x: "bad", y: 10 }, split: { x: 412.6, y: 699.2 } }));
  assert.deepEqual(readStoredPositions(broken), { split: { x: 413, y: 699 } });

  broken.throwOnRead = true;
  assert.deepEqual(readStoredPositions(broken), {});

  broken.throwOnWrite = true;
  assert.equal(writeStoredPositions(broken, { single: { x: 20, y: 400 } }), false);
  assert.equal(writeStoredPositions(null, { single: { x: 20, y: 400 } }), false);

  const ok = new MemoryStorage();
  assert.equal(writeStoredPositions(ok, { single: { x: 24, y: 500 }, split: { x: 600, y: 700 } }), true);
  assert.deepEqual(readStoredPositions(ok), { single: { x: 24, y: 500 }, split: { x: 600, y: 700 } });
  assert.equal(writeStoredPositions(ok, {}), true);
  assert.equal(ok.map.has(STORAGE_KEY), false);
});

test("detectLayoutMode distinguishes side-by-side two-column from single-column tabs and stacked panes", () => {
  assert.equal(detectLayoutMode(null), "single");
  assert.equal(detectLayoutMode({ leftPane: rect(10, 40, 370, 720), rightBoard: null }), "single");
  assert.equal(detectLayoutMode({ leftPane: null, rightBoard: rect(10, 40, 370, 720) }), "single");
  // Stacked vertically (no vertical overlap > 40px)
  assert.equal(
    detectLayoutMode({ leftPane: rect(10, 40, 500, 300), rightBoard: rect(10, 350, 500, 300) }),
    "single",
  );
  // Explicit 760px split: side-by-side panes
  assert.equal(
    detectLayoutMode({ leftPane: rect(10, 44, 320, 720), rightBoard: rect(342, 44, 408, 720) }),
    "split",
  );
  // Standard 1280px auto split
  assert.equal(
    detectLayoutMode({ leftPane: rect(12, 44, 520, 720), rightBoard: rect(544, 44, 724, 720) }),
    "split",
  );
});

test("measured defaults: two-column lower-left of right board and one-column above composer or bottom bar", () => {
  const splitBounds = computeContentBounds({
    viewport: { width: 1280, height: 800 },
    well: rect(6, 36, 1268, 738),
    topFixedBottom: 36,
    bottomFixedTop: 774,
  });
  const splitMeasure: LayoutMeasurement = {
    leftPane: rect(12, 44, 520, 720),
    rightBoard: rect(544, 44, 724, 720),
    composer: rect(24, 650, 496, 108),
    obstacles: [
      rect(34, 724, 28, 28), // mic
      rect(476, 668, 32, 32), // send
      rect(556, 52, 680, 40), // toolbar
      rect(1238, 340, 22, 120), // dial
    ],
  };
  const splitPos = computeDefaultPosition("split", splitMeasure, splitBounds);
  const splitBtn = rect(splitPos.x, splitPos.y, BUTTON_SIZE, BUTTON_SIZE);
  assert.equal(splitPos.x, 556, "two-column starts 12px inside right board left edge");
  assert.ok(splitBtn.bottom <= 774 - 10, "above bottom bar");
  assert.ok(splitBtn.left >= splitMeasure.rightBoard!.left, "inside right board");
  for (const obs of [splitMeasure.composer!, ...splitMeasure.obstacles!]) {
    assert.equal(overlaps(splitBtn, obs), false, "clears composer, mic, send, toolbar and dial");
  }

  // One-column with composer + visible interrupt badge above composer seam
  const singleBounds = computeContentBounds({
    viewport: { width: 390, height: 844 },
    well: rect(6, 36, 378, 782),
    topFixedBottom: 36,
    bottomFixedTop: 818,
  });
  const composerRect = rect(16, 690, 358, 118);
  const badgeRect = rect(26, 672, 110, 24);
  const singleMeasure: LayoutMeasurement = {
    leftPane: rect(16, 44, 358, 764),
    composer: composerRect,
    obstacles: [badgeRect, rect(24, 770, 28, 28), rect(336, 706, 32, 32)],
  };
  const singlePos = computeDefaultPosition("single", singleMeasure, singleBounds);
  const singleBtn = rect(singlePos.x, singlePos.y, BUTTON_SIZE, BUTTON_SIZE);
  assert.equal(singlePos.x, 16, "one-column aligns to composer left edge");
  assert.ok(singleBtn.bottom <= badgeRect.top - 8, "clears badge sitting above composer");
  assert.equal(overlaps(singleBtn, composerRect), false, "clears composer");

  // Composer grows upward: default shifts upward with it
  const tallerComposer = rect(16, 610, 358, 198);
  const grownPos = computeDefaultPosition("single", { leftPane: rect(16, 44, 358, 764), composer: tallerComposer }, singleBounds);
  assert.ok(grownPos.y < singlePos.y, "launcher rises when composer grows");
  assert.equal(grownPos.y + BUTTON_SIZE, tallerComposer.top - 10);

  // One-column without visible composer (e.g. board tab): lower-left above bottom bar
  const noComposerPos = computeDefaultPosition("single", { rightBoard: rect(10, 44, 370, 764) }, singleBounds);
  assert.equal(noComposerPos.x, 22);
  assert.equal(noComposerPos.y, singleBounds.maxY);
});

test("click vs drag threshold, pointer capture, single write on commit, and click suppression", () => {
  const h = makeHarness();
  const initial = h.ctrl.sync();
  const storage = h.storage as MemoryStorage;

  // Small movement below threshold (< 6px): treated as click, never drags or writes storage
  h.ctrl.handlePointerDown({ pointerId: 1, button: 0, clientX: initial.point.x + 20, clientY: initial.point.y + 20 });
  h.doc.dispatch("pointermove", { pointerId: 1, clientX: initial.point.x + 23, clientY: initial.point.y + 22 });
  assert.equal(h.ctrl.isDragging(), false);
  assert.deepEqual(h.button.captureCalls, []);
  h.doc.dispatch("pointerup", { pointerId: 1, clientX: initial.point.x + 23, clientY: initial.point.y + 22 });
  assert.equal(h.ctrl.shouldSuppressClick(), false, "click under threshold must toggle popup");
  assert.equal(storage.writes, 0, "no storage write on click");
  assert.equal(h.doc.listenerCount(), 0, "all temporary listeners cleaned up");

  // Drag crossing threshold across the two-column divider into the left column
  h.ctrl.handlePointerDown({ pointerId: 2, button: 0, clientX: 570, clientY: 730 });
  h.doc.dispatch("pointermove", { pointerId: 2, clientX: 570 - DRAG_THRESHOLD_PX - 10, clientY: 700 });
  assert.equal(h.ctrl.isDragging(), true);
  assert.deepEqual(h.button.captureCalls, [2]);
  assert.deepEqual(h.dragStates, [true]);
  // Multiple moves coalesce into 1 rAF and write nothing to storage while dragging
  h.doc.dispatch("pointermove", { pointerId: 2, clientX: 200, clientY: 300 });
  h.flushRaf();
  assert.equal(storage.writes, 0, "no storage writes during in-flight drag");
  assert.ok(h.ctrl.getState().point.x < 300, "allowed to drag into left column across divider");

  // Release commits once, persists once, suppresses trailing click once, then clears
  h.doc.dispatch("pointerup", { pointerId: 2, clientX: 200, clientY: 300 });
  assert.equal(h.ctrl.isDragging(), false);
  assert.deepEqual(h.dragStates, [true, false]);
  assert.deepEqual(h.button.releaseCalls, [2]);
  assert.equal(storage.writes, 1, "persisted exactly once on commit");
  assert.equal(h.doc.listenerCount(), 0, "document listeners removed");
  assert.equal(h.win.listenerCount(), 0, "window listeners removed");
  assert.equal(h.ctrl.shouldSuppressClick(), true, "trailing click after drag is suppressed");
  assert.equal(h.ctrl.shouldSuppressClick(), false, "subsequent click is not suppressed");

  // Also clears suppression via micro-timer when browser does not emit click
  h.ctrl.handlePointerDown({ pointerId: 3, button: 0, clientX: 200, clientY: 300 });
  h.doc.dispatch("pointermove", { pointerId: 3, clientX: 260, clientY: 300 });
  h.doc.dispatch("pointerup", { pointerId: 3, clientX: 260, clientY: 300 });
  h.flushMicro();
  assert.equal(h.ctrl.shouldSuppressClick(), false, "timer clears suppression if no click arrived");
});

test("drag clamps to shell content bounds clear of fixed topbar, banners and bottom bar", () => {
  const h = makeHarness({ topFixedBottom: 84, bottomFixedTop: 774 });
  h.ctrl.sync();
  const bounds = h.ctrl.getState().bounds;

  // Attempt dragging far above topbar/banner and far left
  h.ctrl.handlePointerDown({ pointerId: 1, button: 0, clientX: 560, clientY: 720 });
  h.doc.dispatch("pointermove", { pointerId: 1, clientX: -500, clientY: -500 });
  h.doc.dispatch("pointerup", { pointerId: 1, clientX: -500, clientY: -500 });
  const topLeft = h.ctrl.getState().point;
  assert.equal(topLeft.x, bounds.minX);
  assert.equal(topLeft.y, bounds.minY);
  assert.ok(topLeft.y >= 84 + 8, "clear of topbar + banner");

  // Attempt dragging far past right edge and below #shell-bottom
  h.ctrl.handlePointerDown({ pointerId: 2, button: 0, clientX: topLeft.x + 10, clientY: topLeft.y + 10 });
  h.doc.dispatch("pointermove", { pointerId: 2, clientX: 4000, clientY: 4000 });
  h.doc.dispatch("pointerup", { pointerId: 2, clientX: 4000, clientY: 4000 });
  const botRight = h.ctrl.getState().point;
  assert.equal(botRight.x, bounds.maxX);
  assert.equal(botRight.y, bounds.maxY);
  assert.ok(botRight.y + BUTTON_SIZE <= 774 - 10, "clear of bottom bar");
});

test("cancellation via Escape, pointercancel, lostpointercapture, blur, and teardown discards move and saves nothing", () => {
  const scenarios: Array<{ name: string; trigger: (h: ReturnType<typeof makeHarness>) => void }> = [
    {
      name: "Escape",
      trigger: (h) => {
        let prevented = false;
        let stopped = false;
        h.doc.dispatch("keydown", {
          key: "Escape",
          preventDefault: () => { prevented = true; },
          stopPropagation: () => { stopped = true; },
        });
        assert.equal(prevented, true);
        assert.equal(stopped, true);
      },
    },
    {
      name: "pointercancel",
      trigger: (h) => h.doc.dispatch("pointercancel", { pointerId: 7 }),
    },
    {
      name: "lostpointercapture",
      trigger: (h) => h.button.dispatch("lostpointercapture", { pointerId: 7 }),
    },
    {
      name: "window blur",
      trigger: (h) => h.win.dispatch("blur", {}),
    },
    {
      name: "docking teardown",
      trigger: (h) => {
        h.setFloating(false);
        h.ctrl.sync();
      },
    },
    {
      name: "layout change teardown",
      trigger: (h) => {
        h.setLayout("single");
        h.ctrl.sync();
      },
    },
  ];

  for (const sc of scenarios) {
    const h = makeHarness();
    const origin = h.ctrl.sync().point;
    const storage = h.storage as MemoryStorage;

    h.ctrl.handlePointerDown({ pointerId: 7, button: 0, clientX: origin.x + 10, clientY: origin.y + 10 });
    h.doc.dispatch("pointermove", { pointerId: 7, clientX: origin.x - 180, clientY: origin.y - 180 });
    h.flushRaf();
    assert.equal(h.ctrl.isDragging(), true, sc.name + ": drag active");
    assert.notDeepEqual(h.ctrl.getState().point, origin, sc.name + ": moved during drag");

    sc.trigger(h);

    assert.equal(h.ctrl.isDragging(), false, sc.name + ": drag ended");
    assert.equal(storage.writes, 0, sc.name + ": nothing saved on cancel");
    assert.equal(h.win.listenerCount(), 0, sc.name + ": win listeners released");
    assert.equal(h.button.listenerCount(), 0, sc.name + ": button listeners released");
    if (sc.name === "pointercancel") {
      assert.equal(h.doc.listenerCount(), 0, sc.name + ": doc listeners released immediately");
    } else {
      // Mid-drag cancellation while pointer is still held keeps only the release
      // cleanup guard until the initiating pointer actually releases.
      h.flushMicro();
      assert.equal(h.ctrl.isDragging(), false);
      h.doc.dispatch("pointerup", { pointerId: 7, clientX: origin.x + 10, clientY: origin.y + 10 });
      assert.equal(h.doc.listenerCount(), 0, sc.name + ": release guard cleaned up after pointerup");
    }
    if (sc.name !== "docking teardown" && sc.name !== "layout change teardown") {
      assert.deepEqual(h.ctrl.getState().point, origin, sc.name + ": origin restored");
    }
    assert.equal(h.ctrl.getState().preferred.split, undefined, sc.name + ": preferred untouched");
    assert.equal(h.ctrl.shouldSuppressClick(), true, sc.name + ": trailing click suppressed");
    h.ctrl.dispose();
  }
});

test("short drag cancelled with Escape suppresses delayed pointerup click over restored button and clears for new activation", () => {
  const h = makeHarness();
  const origin = h.ctrl.sync().point;
  const storage = h.storage as MemoryStorage;

  // Start at button center, move 8px horizontally (crosses 6px threshold, stays over button), press Escape.
  const cx = origin.x + 22;
  const cy = origin.y + 22;
  h.ctrl.handlePointerDown({ pointerId: 11, button: 0, clientX: cx, clientY: cy });
  h.doc.dispatch("pointermove", { pointerId: 11, clientX: cx + 8, clientY: cy });
  h.flushRaf();
  assert.equal(h.ctrl.isDragging(), true);

  h.doc.dispatch("keydown", { key: "Escape", preventDefault() {}, stopPropagation() {} });
  assert.equal(h.ctrl.isDragging(), false);
  assert.deepEqual(h.ctrl.getState().point, origin, "button restored under still-held pointer");
  assert.equal(storage.writes, 0);

  // Multiple timer turns elapse while pointer is still held down -> suppression must remain armed.
  h.flushMicro();
  h.flushMicro();

  // Pointer finally releases over the restored button -> native click is still suppressed.
  h.doc.dispatch("pointerup", { pointerId: 11, clientX: cx + 8, clientY: cy });
  assert.equal(h.doc.listenerCount(), 0, "release listeners removed on pointerup");
  assert.equal(h.ctrl.shouldSuppressClick(), true, "delayed pointerup click is suppressed");
  assert.equal(h.ctrl.shouldSuppressClick(), false, "next click is allowed");

  // If pointer releases outside the document after Escape, a fresh Enter or pointerdown clears the guard immediately.
  h.ctrl.handlePointerDown({ pointerId: 12, button: 0, clientX: cx, clientY: cy });
  h.doc.dispatch("pointermove", { pointerId: 12, clientX: cx + 10, clientY: cy });
  h.flushRaf();
  h.doc.dispatch("keydown", { key: "Escape", preventDefault() {}, stopPropagation() {} });
  h.ctrl.handleKeyDown({ key: "Enter" });
  assert.equal(h.doc.listenerCount(), 0, "keyboard activation clears pending release guard");
  assert.equal(h.ctrl.shouldSuppressClick(), false, "Enter activation is not suppressed");

  h.ctrl.handlePointerDown({ pointerId: 13, button: 0, clientX: cx, clientY: cy });
  h.doc.dispatch("pointermove", { pointerId: 13, clientX: cx + 10, clientY: cy });
  h.flushRaf();
  h.doc.dispatch("keydown", { key: "Escape", preventDefault() {}, stopPropagation() {} });
  h.ctrl.handlePointerDown({ pointerId: 14, button: 0, clientX: cx, clientY: cy });
  h.doc.dispatch("pointerup", { pointerId: 14, clientX: cx, clientY: cy });
  assert.equal(h.ctrl.shouldSuppressClick(), false, "fresh short click after Escape is not suppressed");
  h.ctrl.dispose();
});

test("keyboard Arrow movement and Home reset per layout without breaking Enter/Space", () => {
  const h = makeHarness();
  const origin = h.ctrl.sync().point;
  const storage = h.storage as MemoryStorage;

  // Enter and Space are left to native button click activation
  assert.equal(h.ctrl.handleKeyDown({ key: "Enter" }), false);
  assert.equal(h.ctrl.handleKeyDown({ key: " " }), false);

  let prevented = false;
  assert.equal(h.ctrl.handleKeyDown({ key: "ArrowLeft", preventDefault: () => { prevented = true; } }), true);
  assert.equal(prevented, true);
  assert.deepEqual(h.ctrl.getState().point, { x: origin.x - KEYBOARD_STEP_PX, y: origin.y });
  assert.equal(storage.writes, 1);

  assert.equal(h.ctrl.handleKeyDown({ key: "ArrowUp", shiftKey: true }), true);
  assert.deepEqual(h.ctrl.getState().point, { x: origin.x - KEYBOARD_STEP_PX, y: origin.y - KEYBOARD_FAST_STEP_PX });

  // Switch to single-column and move independently
  h.setLayout("single");
  const singleOrigin = h.ctrl.sync().point;
  assert.equal(h.ctrl.handleKeyDown({ key: "ArrowRight" }), true);
  assert.deepEqual(h.ctrl.getState().point, { x: singleOrigin.x + KEYBOARD_STEP_PX, y: singleOrigin.y });

  // Home resets ONLY single-column; split preference stays intact
  assert.equal(h.ctrl.handleKeyDown({ key: "Home" }), true);
  assert.deepEqual(h.ctrl.getState().point, singleOrigin);
  assert.equal(h.ctrl.getState().preferred.single, undefined);
  assert.deepEqual(h.ctrl.getState().preferred.split, {
    x: origin.x - KEYBOARD_STEP_PX,
    y: origin.y - KEYBOARD_FAST_STEP_PX,
  });

  // Switch back to split and reset with Home -> removes storage key cleanly
  h.setLayout("split");
  h.ctrl.sync();
  assert.equal(h.ctrl.handleKeyDown({ key: "Home" }), true);
  assert.deepEqual(h.ctrl.getState().point, origin);
  assert.equal(storage.map.has(STORAGE_KEY), false);
});

test("independent one- and two-column preferences survive temporary viewport clamps and docking transitions", () => {
  const h = makeHarness({ viewport: { width: 1280, height: 800 }, layout: "split" });
  h.ctrl.sync();
  const storage = h.storage as MemoryStorage;

  // Save a far-right position in split mode
  h.ctrl.handlePointerDown({ pointerId: 1, button: 0, clientX: 560, clientY: 720 });
  h.doc.dispatch("pointermove", { pointerId: 1, clientX: 1120, clientY: 660 });
  h.doc.dispatch("pointerup", { pointerId: 1, clientX: 1120, clientY: 660 });
  const savedSplit = h.ctrl.getState().point;
  assert.ok(savedSplit.x > 1000);

  // Shrink viewport temporarily while remaining in split mode: rendered point clamps, saved preference stays intact
  h.setViewport(800, 600);
  const clamped = h.ctrl.sync();
  assert.ok(clamped.point.x <= clamped.bounds.maxX);
  assert.ok(clamped.point.y <= clamped.bounds.maxY);
  assert.deepEqual(clamped.preferred.split, savedSplit, "preferred split preserved in memory");
  assert.deepEqual(readStoredPositions(storage).split, savedSplit, "preferred split preserved in storage");

  // Dock into rail and undock back to floating at original 1280x800: restores exact saved position
  h.setFloating(false);
  h.ctrl.sync();
  h.setViewport(1280, 800);
  h.setFloating(true);
  const restored = h.ctrl.sync();
  assert.deepEqual(restored.point, savedSplit, "restored exact split position after clamp and docking");

  // Save a separate single-column position
  h.setLayout("single");
  const singleDefault = h.ctrl.sync().point;
  h.ctrl.handlePointerDown({ pointerId: 2, button: 0, clientX: singleDefault.x + 10, clientY: singleDefault.y + 10 });
  h.doc.dispatch("pointermove", { pointerId: 2, clientX: singleDefault.x + 120, clientY: singleDefault.y - 120 });
  h.doc.dispatch("pointerup", { pointerId: 2, clientX: singleDefault.x + 120, clientY: singleDefault.y - 120 });
  const savedSingle = h.ctrl.getState().point;

  // Reload from same storage: both layouts restore independently
  const reloaded = makeHarness({ storage, viewport: { width: 1280, height: 800 }, layout: "split" });
  assert.deepEqual(reloaded.ctrl.sync().point, savedSplit);
  reloaded.setLayout("single");
  assert.deepEqual(reloaded.ctrl.sync().point, savedSingle);
});

test("usable in memory when storage is unavailable or throws", () => {
  const throwing = new MemoryStorage();
  throwing.throwOnRead = true;
  throwing.throwOnWrite = true;
  const h = makeHarness({ storage: throwing });
  const start = h.ctrl.sync().point;
  assert.equal(h.ctrl.handleKeyDown({ key: "ArrowRight" }), true);
  assert.deepEqual(h.ctrl.getState().point, { x: start.x + KEYBOARD_STEP_PX, y: start.y });
  // Still remembered in memory across re-sync
  assert.deepEqual(h.ctrl.sync().point, { x: start.x + KEYBOARD_STEP_PX, y: start.y });
});

test("computeFloatingPopupRect opens above, below, right, left and constrains inside tight viewports", () => {
  const safe = rect(12, 44, 1256, 718); // 1280x800, topbar 36+8, bottom bar 26+12

  // 1. Lower-left anchor -> opens ABOVE
  const above = computeFloatingPopupRect(rect(556, 716, 44, 44), { width: 1280, height: 800 }, { width: 360, height: 540 }, safe)!;
  assert.equal(above.placement, "above");
  assert.equal(above.caretSide, "none");
  assert.ok(above.top + above.height <= 716 - 10);
  assert.ok(above.top >= safe.top && above.left >= safe.left && above.left + above.width <= safe.right);

  // 2. Upper-left anchor -> opens BELOW
  const below = computeFloatingPopupRect(rect(24, 48, 44, 44), { width: 1280, height: 800 }, { width: 360, height: 540 }, safe)!;
  assert.equal(below.placement, "below");
  assert.equal(below.caretSide, "none");
  assert.ok(below.top >= 48 + 44 + 10);
  assert.ok(below.top + below.height <= safe.bottom);

  // 3. Mid-left anchor on shorter viewport -> opens RIGHT with left caret
  const shortSafe = rect(12, 44, 1256, 560); // 1280x642
  const right = computeFloatingPopupRect(rect(20, 300, 44, 44), { width: 1280, height: 642 }, { width: 360, height: 540 }, shortSafe)!;
  assert.equal(right.placement, "right");
  assert.equal(right.caretSide, "left");
  assert.ok(right.left >= 20 + 44 + 10);
  assert.ok(right.top >= shortSafe.top && right.top + right.height <= shortSafe.bottom);

  // 4. Mid-right anchor on shorter viewport -> opens LEFT with right caret
  const left = computeFloatingPopupRect(rect(1210, 300, 44, 44), { width: 1280, height: 642 }, { width: 360, height: 540 }, shortSafe)!;
  assert.equal(left.placement, "left");
  assert.equal(left.caretSide, "right");
  assert.ok(left.left + left.width <= 1210 - 10);
  assert.ok(left.top >= shortSafe.top && left.top + left.height <= shortSafe.bottom);

  // 5. Constrained viewport where no single side clears full 240px around centered anchor
  const tinySafe = rect(12, 44, 416, 376); // 440x460
  const tiny = computeFloatingPopupRect(rect(198, 210, 44, 44), { width: 440, height: 460 }, { width: 360, height: 540 }, tinySafe)!;
  assert.ok(tiny.left >= tinySafe.left && tiny.left + tiny.width <= tinySafe.right);
  assert.ok(tiny.top >= tinySafe.top && tiny.top + tiny.height <= tinySafe.bottom);
  assert.equal(tiny.caretSide, "none");
  assert.ok(tiny.width >= 240 && tiny.height >= 240);
});

test("clampPoint, resolveLauncherPosition and computeTooltipAlignment stay bounded", () => {
  const bounds = computeContentBounds({
    viewport: { width: 1280, height: 800 },
    well: rect(6, 36, 1268, 738),
    topFixedBottom: 36,
    bottomFixedTop: 774,
  });
  assert.deepEqual(clampPoint({ x: -10, y: 9999 }, bounds), { x: bounds.minX, y: bounds.maxY });

  const resolved = resolveLauncherPosition({
    layout: "split",
    preferred: { split: { x: 2000, y: 10 } },
    measurement: null,
    bounds,
  });
  assert.equal(resolved.isCustom, true);
  assert.deepEqual(resolved.point, { x: bounds.maxX, y: bounds.minY });

  assert.deepEqual(computeTooltipAlignment({ x: bounds.minX, y: bounds.minY }, bounds, 1280), { x: "left", y: "below" });
  assert.deepEqual(computeTooltipAlignment({ x: bounds.maxX, y: bounds.maxY }, bounds, 1280), { x: "right", y: "above" });
});

test("re-entering floating mode after docking re-applies inline coordinates even when unchanged", () => {
  const h = makeHarness({ viewport: { width: 1280, height: 800 }, layout: "split" });
  const before = h.ctrl.sync().point;
  const countBefore = h.applied.length;
  // Simulate docking (host clears inline styles and cancels drag without restore)
  h.setFloating(false);
  h.ctrl.cancel(false);
  // Undock back to the exact same viewport and layout
  h.setFloating(true);
  const after = h.ctrl.sync().point;
  assert.deepEqual(after, before);
  assert.equal(h.applied.length, countBefore + 1, "re-entering float re-applies position to DOM");
});
