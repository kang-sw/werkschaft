import { test } from "node:test";
import assert from "node:assert/strict";
import { readSrgbForeground } from "./srgb-composite.ts";

test("preserve encoded dark clothing and midtones without a second gamma transfer", () => {
  const pixels = new Uint8Array([25, 50, 118, 255, 40, 50, 68, 255]);
  const out = new Uint8ClampedArray(8); readSrgbForeground(pixels, out, 2, 1);
  assert.deepEqual([...out], [...pixels]);
});

test("unpremultiply sRGB once, flip rows, and zero transparent hidden RGB", () => {
  const pixels = new Uint8Array([50, 20, 5, 128, 100, 40, 10, 255, 20, 10, 1, 0, 25, 10, 2, 64]);
  const out = new Uint8ClampedArray(16); readSrgbForeground(pixels, out, 2, 2);
  assert.deepEqual([...out.slice(0, 4)], [0, 0, 0, 0]);
  assert.deepEqual([...out.slice(8, 12)], [100, 40, 10, 128]);
  assert.deepEqual([...out.slice(12, 16)], [100, 40, 10, 255]);
  assert.deepEqual([...out.slice(4, 8)], [100, 40, 8, 64]);
});
