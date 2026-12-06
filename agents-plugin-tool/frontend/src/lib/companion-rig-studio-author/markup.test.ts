import { test } from "node:test";
import assert from "node:assert/strict";
import { clampView, zoomAt, wheelZoom, gestureZoom } from "./markup-zoom.ts";
import { mapInkPoint, drawInkSegment, createInkHistory } from "./markup-ink.ts";
import { markupOwnsKey } from "./markup-shortcuts.ts";

test("cursor anchored zoom clamps 100-400%, and clampView allows 50% overscroll including zoom 1", () => {
  const bounds = { sheet: 500, width: 500, height: 500 };
  const v = { s: 1, x: 0, y: 0 };
  zoomAt(v, 2, 50, -25, bounds);
  assert.deepEqual(v, { s: 2, x: -50, y: 25 });
  assert.equal((50 - v.x) / v.s, 50);
  assert.equal((-25 - v.y) / v.s, -25);
  zoomAt(v, 100, 50, -25, bounds);
  assert.deepEqual(v, { s: 4, x: -150, y: 75 });
  clampView(Object.assign(v, { x: 9000, y: -9000 }), bounds);
  assert.deepEqual(v, { s: 4, x: 1000, y: -1000 });
  zoomAt(v, .001, 50, 50, bounds);
  assert.deepEqual(v, { s: 1, x: 250, y: -212.5 });
  assert.deepEqual(clampView({ s: 1, x: 120, y: -180 }, bounds), { s: 1, x: 120, y: -180 });
  assert.deepEqual(clampView({ s: 1, x: 300, y: -300 }, bounds), { s: 1, x: 250, y: -250 });
  assert.deepEqual(clampView({ s: 1, x: 150, y: -150 }, { sheet: 200, width: 600, height: 400 }), { s: 1, x: 100, y: -100 });
  assert.deepEqual(clampView({ s: 2, x: 100, y: -100 }, { sheet: 200, width: 600, height: 400 }), { s: 2, x: 100, y: -100 });
  assert.deepEqual(clampView({ s: 2, x: 500, y: -500 }, { sheet: 200, width: 600, height: 400 }), { s: 2, x: 200, y: -200 });
  assert.deepEqual(clampView({ s: 1.5, x: 500, y: -500 }, { sheet: 500, width: 800, height: 400 }), { s: 1.5, x: 375, y: -375 });
  assert.deepEqual(clampView({ s: 1, x: -0, y: 10 }, { sheet: 0, width: 500, height: 500 }), { s: 1, x: 0, y: 0 });
});

test("wheel, pinch and Safari gesture normalization preserves direction and caps a step", () => {
  assert.equal(wheelZoom(10, 0, true, 500), Math.exp(-.1));
  assert.equal(wheelZoom(10, 0, false, 500), Math.exp(-.02));
  assert.equal(wheelZoom(1, 1, false, 500), wheelZoom(16, 0, false, 500));
  assert.equal(wheelZoom(1, 2, false, 100), wheelZoom(100, 0, false, 100));
  assert.equal(wheelZoom(-9000, 0, true, 500), Math.exp(.3));
  assert.equal(gestureZoom(2, 1), 2); assert.equal(gestureZoom(2, 2), 1);
  assert.equal(gestureZoom(0, 2), 1); assert.equal(gestureZoom(NaN, 2), 1);
});

test("screen coordinates map through zoomed and panned canvas bounds using reusable points", () => {
  const out = { x: 0, y: 0 };
  for (const zoom of [1, 2, 4]) {
    const rect = { left: -80, top: 30, width: 512 * zoom, height: 512 * zoom };
    assert.equal(mapInkPoint(out, rect.left + rect.width / 4, rect.top + rect.height * .75, rect), out);
    assert.deepEqual(out, { x: 256, y: 768 });
  }
});

test("ink-only eraser uses destination-out, divides stroke width by zoom and restores composition", () => {
  const compositions: string[] = [], widths: number[] = [];
  const ctx = { globalCompositeOperation: "source-over", lineWidth: 0, beginPath() {}, moveTo() {}, lineTo() {},
    stroke(this: CanvasRenderingContext2D) { compositions.push(this.globalCompositeOperation); widths.push(this.lineWidth); }, arc() {}, fill() {} } as unknown as CanvasRenderingContext2D;
  for (const zoom of [1, 2, 4]) {
    drawInkSegment(ctx, { x: 4, y: 4 }, { x: 8, y: 8 }, "eraser", "#ef4444", 512 * zoom);
    assert.equal(ctx.globalCompositeOperation, "source-over");
  }
  assert.deepEqual(compositions, ["destination-out", "destination-out", "destination-out"]);
  assert.deepEqual(widths, [72, 36, 18]);
  drawInkSegment(ctx, { x: 4, y: 4 }, { x: 8, y: 8 }, "pencil", "#ef4444", 512);
  assert.equal(widths[3], 7); assert.equal(compositions[3], "source-over");
});

test("undo history caps at twenty snapshots and releases all snapshots on exit", () => {
  let next = 0; const restored: number[] = [];
  const ctx = { getImageData: () => ({ id: ++next }), putImageData: (image: { id: number }) => restored.push(image.id) } as unknown as CanvasRenderingContext2D;
  const history = createInkHistory(ctx);
  for (let i = 0; i < 25; i++) history.save();
  assert.equal(history.depth, 20);
  for (let i = 0; i < 21; i++) history.undo();
  assert.deepEqual(restored, Array.from({ length: 20 }, (_, i) => 25 - i));
  history.save(); history.dispose(); assert.equal(history.depth, 0);
});

test("markup consumes transform, history and save shortcuts but preserves browser chords and form editing", () => {
  const event = (key: string, extra = {}) => ({ key, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...extra });
  for (const key of ["E", "W", "K", "I", "R", " ", "0", "+", "=", "-", "Enter", "Escape"]) assert.equal(markupOwnsKey(event(key)), true, key);
  for (const modifier of ["ctrlKey", "metaKey"]) {
    for (const key of ["s", "y", "z"]) assert.equal(markupOwnsKey(event(key, { [modifier]: true })), true);
    assert.equal(markupOwnsKey(event("z", { [modifier]: true, shiftKey: true })), true);
    for (const key of ["c", "v", "a", "r", "f", "p", "t", "w"]) assert.equal(markupOwnsKey(event(key, { [modifier]: true })), false);
  }
  for (const tag of ["INPUT", "TEXTAREA", "SELECT"]) assert.equal(markupOwnsKey(event("s", { ctrlKey: true }), tag), false);
});
