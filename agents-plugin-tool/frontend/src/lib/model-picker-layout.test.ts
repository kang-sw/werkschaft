import test from "node:test";
import assert from "node:assert/strict";
import { modelPlacement } from "./model-picker-layout.ts";

function anchor(left: number, width: number, top = 100, height = 32) {
  return { left, width, top, bottom: top + height };
}

test("modelPlacement enforces the 320px default and 380px bundle-editor minimum widths", () => {
  const viewport = { width: 1000, height: 800 };
  const content = { width: 160, height: 200 };
  const placed = modelPlacement(anchor(40, 120), content, viewport);
  assert.equal(placed.width, 320);
  assert.equal(placed.left, 40);
  assert.equal(placed.top, 136);
  assert.equal(placed.maxHeight, 360);

  const bundle = modelPlacement(anchor(40, 120), content, viewport, 380);
  assert.equal(bundle.width, 380);
  assert.equal(bundle.left, 40);
});

test("modelPlacement expands to content width and keeps a wider trigger width", () => {
  const viewport = { width: 1000, height: 800 };
  const contentWide = modelPlacement(anchor(100, 120), { width: 520, height: 200 }, viewport);
  assert.equal(contentWide.width, 520);
  assert.equal(contentWide.left, 100);

  const triggerWide = modelPlacement(anchor(40, 450), { width: 200, height: 200 }, viewport);
  assert.equal(triggerWide.width, 450);
  assert.equal(triggerWide.left, 40);
});

test("modelPlacement shifts left near the right edge and clamps width to the viewport cap", () => {
  const edge = modelPlacement(anchor(700, 120), { width: 520, height: 200 }, { width: 1000, height: 800 });
  assert.equal(edge.width, 520);
  assert.equal(edge.left, 468, "viewport width minus width minus 12px right margin");

  const clamped = modelPlacement(anchor(300, 120), { width: 900, height: 200 }, { width: 500, height: 800 });
  assert.equal(clamped.width, 476, "viewport width minus both 12px margins");
  assert.equal(clamped.left, 12);

  const narrowerThanMin = modelPlacement(anchor(50, 120), { width: 400, height: 200 }, { width: 300, height: 800 }, 380);
  assert.equal(narrowerThanMin.width, 276);
  assert.equal(narrowerThanMin.left, 12);

  const negativeAnchor = modelPlacement(anchor(-20, 120), { width: 160, height: 200 }, { width: 800, height: 800 });
  assert.equal(negativeAnchor.width, 320);
  assert.equal(negativeAnchor.left, 12, "left edge stays inside the 12px viewport margin");
});

test("modelPlacement flips above when below space is shorter and clamps height to 360px", () => {
  const below = modelPlacement(anchor(20, 120, 100, 32), { width: 320, height: 500 }, { width: 800, height: 800 });
  assert.equal(below.top, 136);
  assert.equal(below.maxHeight, 360);

  const above = modelPlacement(anchor(20, 120, 700, 32), { width: 320, height: 300 }, { width: 800, height: 800 });
  assert.equal(above.top, 396);
  assert.equal(above.maxHeight, 360);
});
