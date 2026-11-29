import assert from "node:assert/strict";
import { test } from "node:test";

import { formatBytes } from "./format-bytes.ts";

test("formatBytes scales through binary units", () => {
  assert.equal(formatBytes(0), "0 B");
  assert.equal(formatBytes(1023), "1023 B");
  assert.equal(formatBytes(1536), "1.5 KiB");
  assert.equal(formatBytes(10 * 1024), "10 KiB");
  assert.equal(formatBytes(5 * 1024 ** 3), "5.0 GiB");
  assert.equal(formatBytes(2 * 1024 ** 5), "2048 TiB");
});

test("formatBytes rejects non-sizes", () => {
  assert.equal(formatBytes(-1), "-");
  assert.equal(formatBytes(Number.NaN), "-");
  assert.equal(formatBytes(Number.POSITIVE_INFINITY), "-");
});
