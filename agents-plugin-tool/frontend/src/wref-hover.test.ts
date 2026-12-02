import test from "node:test";
import assert from "node:assert/strict";
import { popoverPosition, previewFromDOM } from "./wref-hover.ts";

const rect = (left: number, top: number, width: number, height: number): DOMRect => ({ left, top, right: left + width, bottom: top + height, width, height } as DOMRect);

test("preview positions flip above the viewport floor and clamp both edges", () => {
  assert.deepEqual(popoverPosition(rect(280, 180, 20, 20), rect(0, 0, 150, 80), 320, 240), { left: 160, top: 92 });
  assert.deepEqual(popoverPosition(rect(-20, 2, 20, 10), rect(0, 0, 150, 80), 320, 240), { left: 10, top: 20 });
  assert.deepEqual(popoverPosition(rect(5, 20, 10, 10), rect(0, 0, 150, 800), 320, 240), { left: 10, top: 10 });
});

test("missing, stubbed and empty targets fall through to the in-memory endpoint", () => {
  const doc = (node: unknown): Document => ({ getElementById: () => node } as unknown as Document);
  assert.equal(previewFromDOM(doc(null), "e1"), null);
  assert.equal(previewFromDOM(doc({ hasAttribute: () => true }), "topic-a"), null);
  assert.equal(previewFromDOM(doc({ hasAttribute: () => false, closest: () => null, querySelector: () => null, getAttribute: () => null }), "e1"), null);
});
