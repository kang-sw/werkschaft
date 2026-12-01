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

test("explicit/chat flush promotes an in-flight v2 autosave to drain v1 and calibration", async () => {
  const dirty = new Set(["v2", "v1", "calibration"]);
  const scopes: string[] = [];
  let acknowledge!: () => void;
  const flush = createStudioSaveQueue(async scope => {
    scopes.push(scope);
    if (scope === "v2") {
      await new Promise<void>(resolve => { acknowledge = resolve; });
      dirty.delete("v2");
    } else dirty.clear();
  }, scope => scope === "v2" ? dirty.has("v2") : dirty.size > 0);
  const auto = flush("v2");
  const all = flush("all");
  assert.equal(all, auto, "one queue, with one joined completion");
  acknowledge(); await all;
  assert.deepEqual(scopes, ["v2", "all"]);
  assert.equal(dirty.size, 0);
});

test("an empty v2 autosave cannot hide an all request in a settled queue", async () => {
  let legacyDirty = true;
  const scopes: string[] = [];
  const flush = createStudioSaveQueue(async scope => { scopes.push(scope); legacyDirty = false; }, scope => scope === "all" && legacyDirty);
  const automatic = flush("v2"), all = flush("all");
  await Promise.all([automatic, all]);
  assert.deepEqual(scopes, ["all"]); assert.equal(legacyDirty, false);
});
