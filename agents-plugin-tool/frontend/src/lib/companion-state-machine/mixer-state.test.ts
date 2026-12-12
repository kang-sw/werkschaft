import { test } from "node:test";
import assert from "node:assert/strict";
import { readdirSync } from "node:fs";
import { STD_MOTION_KEYS, validateMixerState } from "./mixer-state.ts";

const catalog = { clips: ["idle", "wave"], expressions: ["happy"], gestures: [] };
function valid(raw: unknown) {
  const result = validateMixerState(raw, catalog);
  if (!result.ok) assert.fail(JSON.stringify(result));
  return result;
}

test("hold, explicit neutral and passive delegation are distinct", () => {
  assert.equal(valid(undefined).state, null);
  assert.equal(valid(null).state, null);
  assert.deepEqual(valid({}).state, {});
  assert.deepEqual(valid({ base: null }).state, { base: null });
  assert.deepEqual(valid({ fallback: true }).state, { fallback: true });
});

test("layer defaults and every numeric clamp are validated", () => {
  const result = valid({ base: { clip: "idle", speed: 20, weight: -1, fadeInMs: 9000,
    fadeOutMs: -1, crossfadeMs: 9000, seq: 1e20, startSec: -1, endSec: 1e30 }, nextTickMs: 1 });
  assert.deepEqual(result.state, { base: { clip: "idle", speed: 4, weight: 0, ease: "linear",
    fadeInMs: 5000, fadeOutMs: 0, crossfadeMs: 5000, seq: Number.MAX_SAFE_INTEGER,
    startSec: 0, endSec: Number.MAX_SAFE_INTEGER }, nextTickMs: 50 });
  assert.deepEqual(valid({ base: { clip: "std:motion/wave" }, nextTickMs: 9000 }).state,
    { base: { clip: "std:motion/wave", speed: 1, weight: 1, ease: "linear", seq: 0 }, nextTickMs: 1000 });
});

test("types violate the whole state, while unusable identifiers only warn", () => {
  for (const raw of [false, [], 1, { fallback: false }, { base: [] }, { base: { clip: 1 } },
    { base: { clip: "idle", speed: NaN } }, { base: { clip: "idle", loop: 1 } },
    { base: { clip: "idle", section: 1 } }, { base: { clip: "idle", ease: 1 } },
    { overlays: {} }, { overlays: [{ clip: "wave" }] }, { expression: 1 },
    { spawns: [{}] }, { spawns: [{ id: "spark", seq: "1" }] }, { nextTickMs: Infinity }]) {
    assert.equal(validateMixerState(raw, catalog).ok, false, JSON.stringify(raw));
  }
  const result = valid({ base: { clip: "legacy.vrma" }, overlays: [{ id: "one", clip: "absent" }],
    expression: "missing", gaze: "../bad", speech: "not a mixer field" });
  assert.deepEqual(result.state, { overlays: [] });
  assert.ok(result.warnings.length >= 4);
});

test("four overlays are accepted; a fifth violates even if its clip is unknown", () => {
  const overlay = (id: number) => ({ id: "layer_" + id, clip: "wave" });
  assert.equal(valid({ overlays: [0, 1, 2, 3].map(overlay) }).state !== null, true);
  assert.equal(validateMixerState({ overlays: [0, 1, 2, 3, 4].map(overlay) }, catalog).ok, false);
});

test("ranges drop exclusive section and malformed ease defaults with a warning", () => {
  const result = valid({ base: { clip: "idle", section: "verse", startSec: 1, endSec: 3, ease: "bad" } });
  assert.deepEqual(result.state, { base: { clip: "idle", startSec: 1, endSec: 3, speed: 1, weight: 1, ease: "linear", seq: 0 } });
  assert.equal(result.warnings.length, 2);
});

test("spawn seam validates despawn identity and sequence", () => {
  const result = valid({ gaze: "prop:laptop", expression: "happy",
    spawns: [{ id: "spark", action: "despawn", seq: 2.8, title: "SECRET" }] });
  assert.deepEqual(result.state, { gaze: "prop:laptop", expression: "happy", spawns: [{ id: "spark", action: "despawn", seq: 2 }] });
  assert.equal(JSON.stringify(result.state).includes("SECRET"), false);
});

test("fresh desired states never inherit fields from a previous return", () => {
  valid({ base: { clip: "idle" }, gaze: "camera" });
  const raw = { overlays: [{ id: "wave", clip: "wave", seq: 7 }] };
  const result = valid(raw);
  assert.equal("base" in result.state!, false);
  assert.equal("gaze" in result.state!, false);
  assert.deepEqual(raw, { overlays: [{ id: "wave", clip: "wave", seq: 7 }] });
});

test("empty pack clip catalog still drops unknown/legacy/non-motion/unknown-std refs while allowing bundled std:motion", () => {
  const empty = { clips: [], expressions: [], gestures: [] };
  const bad = validateMixerState({
    base: { clip: "std:motion/definitely_missing_clip" },
    overlays: [
      { id: "a", clip: "std:pose/stand" },
      { id: "b", clip: "std:motion/../secret" },
      { id: "c", clip: "std:motion/wave", loop: true, section: "intro", endSec: 2 },
      { id: "d", clip: "legacy_v1" },
    ],
  }, empty);
  assert.equal(bad.ok, true);
  if (!bad.ok) return;
  assert.deepEqual(bad.state, {
    overlays: [{ id: "c", clip: "std:motion/wave", loop: true, endSec: 2, speed: 1, weight: 1, ease: "linear", seq: 0 }],
  });
  assert.equal(bad.warnings.length, 5);
});

test("duplicate overlay IDs drop later entries with a warning while keeping type checks and 4-overlay cap", () => {
  const deduped = valid({
    overlays: [
      { id: "fx", clip: "absent" },
      { id: "fx", clip: "wave", seq: 1 },
      { id: "fx", clip: "idle", seq: 2 },
      { id: "other", clip: "idle", seq: 3 },
    ],
  });
  assert.deepEqual(deduped.state, {
    overlays: [
      { id: "fx", clip: "wave", speed: 1, weight: 1, ease: "linear", seq: 1 },
      { id: "other", clip: "idle", speed: 1, weight: 1, ease: "linear", seq: 3 },
    ],
  });
  assert.equal(deduped.warnings.length, 2);
  assert.ok(deduped.warnings.some(w => /duplicates/.test(w)));
  // Type errors on a duplicate entry still fail validation as a Violation.
  assert.equal(validateMixerState({
    overlays: [{ id: "fx", clip: "wave" }, { id: "fx", clip: "idle", speed: NaN }],
  }, catalog).ok, false);
  // Five overlays still violate even when IDs duplicate.
  assert.equal(validateMixerState({
    overlays: [0, 1, 2, 3, 4].map(() => ({ id: "fx", clip: "wave" })),
  }, catalog).ok, false);
});

test("STD_MOTION_KEYS matches bundled clip-std/motion assets", () => {
  const dir = new URL("../../../../internal/wsdashboard/assets/companion/clip-std/motion/", import.meta.url);
  const disk = readdirSync(dir)
    .filter(name => name.endsWith(".clip2.json"))
    .map(name => name.slice(0, -".clip2.json".length))
    .sort();
  assert.deepEqual([...STD_MOTION_KEYS].sort(), disk);
});

test("directional gaze clamps with default strength and preserves string targets", () => {
  for (const [gaze, expected] of [
    [{ target: "dir", x: 9, y: -3 }, { target: "dir", x: 1, y: -1, weight: 1 }],
    [{ target: "dir", x: 0.2, y: 0.3, weight: -1 }, { target: "dir", x: 0.2, y: 0.3, weight: 0 }],
    [{ target: "dir", x: -1, y: 1, weight: 3 }, { target: "dir", x: -1, y: 1, weight: 1 }],
    [{ target: "dir", x: 0, y: 0, weight: 0.4 }, { target: "dir", x: 0, y: 0, weight: 0.4 }],
  ]) {
    const result = valid({ gaze });
    assert.deepEqual(result.state, { gaze: expected });
    assert.equal(result.warnings.length, 0);
  }
  for (const gaze of ["cursor", "camera", "prop:laptop", "scan", "up", "down", "composer-top"]) {
    assert.deepEqual(valid({ gaze }).state, { gaze });
  }
});

test("invalid gaze warns exactly once and keeps the rest of the state without a Violation", () => {
  for (const gaze of [null, 1, false, [], {}, { target: "future", x: 0, y: 0 },
    { target: "dir", x: 0 }, { target: "dir", x: NaN, y: 0 },
    { target: "dir", x: 0, y: Infinity }, { target: "dir", x: "0", y: 0 },
    { target: "dir", x: 0, y: 0, weight: NaN },
    { target: "dir", x: 0, y: 0, weight: null },
    { target: "dir", x: 0, y: 0, weight: Infinity }]) {
    const result = valid({ gaze, base: null, expression: "happy", nextTickMs: 100 });
    assert.deepEqual(result.state, { base: null, expression: "happy", nextTickMs: 100 });
    assert.equal(result.warnings.length, 1);
    assert.match(result.warnings[0]!, /gaze.*dropped/);
  }
});
