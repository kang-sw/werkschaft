import assert from "node:assert/strict";
import { test } from "node:test";
import { createStudioSaveQueue } from "./save.ts";

test("flush joins active saves and drains newer v1/v2/calibration edits before resolving", async () => {
  let submitted = 0, edited = 1;
  const acknowledgments: (() => void)[] = [];
  const flush = createStudioSaveQueue(async () => {
    const snapshot = edited;
    await new Promise<void>(resolve => acknowledgments.push(resolve));
    submitted = snapshot;
  }, () => submitted !== edited);
  const first = flush();
  assert.equal(acknowledgments.length, 1);
  edited = 2;
  assert.equal(flush(), first);
  acknowledgments.shift()!();
  await Promise.resolve(); await Promise.resolve();
  assert.equal(acknowledgments.length, 1, "acknowledgment cannot baseline a newer edit");
  acknowledgments.shift()!();
  await first;
  assert.equal(submitted, 2);
});

test("failed flush rejects every waiter and permits an explicit repair retry", async () => {
  let fail = true, dirty = true;
  const flush = createStudioSaveQueue(async () => {
    if (fail) throw new Error("412 conflict");
    dirty = false;
  }, () => dirty);
  const first = flush();
  assert.equal(flush(), first);
  await assert.rejects(first, /412/);
  assert.equal(dirty, true);
  fail = false;
  await flush();
  assert.equal(dirty, false);
});
