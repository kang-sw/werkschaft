import assert from "node:assert/strict";
import { test } from "node:test";
import { createStudioContext, serializeStudioContext } from "./context.ts";
import type { StudioContextInput } from "./context.ts";

const input: StudioContextInput = {
  packId: "my-vrm-local", clipKey: "phone_check", sourceKind: "pack", playheadS: 0.42,
  selectedAtS: 0.3, selectedCueIndex: 2, selectedTarget: "ik:hand_r",
  recentUserTweaks: [{ path: "steps[4][3].offset[2]", before: 0.14, after: 0.17, at: "2026-12-01T13:10:00Z" }],
};

test("serialize existing server fields only, deriving pack paths and omitting server authority", () => {
  const withExtra = { ...input, pack_dir: "/outside", last_validation_error: "browser error", clipPath: "/outside" };
  const payload = createStudioContext(withExtra);
  assert.deepEqual(JSON.parse(serializeStudioContext(withExtra)), {
    pack_id: "my-vrm-local", selection_state: "pack", clip_key: "phone_check", clip_path: "clips-v2/phone_check.clip2.json",
    source_kind: "pack", playhead_s: 0.42, playing: false, duration_s: 0, selected_at_s: 0.3, selected_cue_index: 2,
    selected_target: "ik:hand_r", recent_user_tweaks: input.recentUserTweaks, validation_errors: [],
  });
  assert.notEqual(payload.recent_user_tweaks[0], input.recentUserTweaks![0]);
  assert.equal(createStudioContext({ ...input, sourceKind: "std", clipPath: "std:motion/phone_check" }).clip_path, "std:motion/phone_check");
  assert.equal(createStudioContext({ ...input, clipKey: "", selectedCueIndex: -1 }).clip_path, "");
});

test("keep newest sixteen tweaks, enforce finite server bounds and UTF-8 text limits", () => {
  const tweaks = Array.from({ length: 20 }, (_, index) => ({ path: String(index), before: 0, after: index, at: "" }));
  const payload = createStudioContext({ ...input, recentUserTweaks: tweaks });
  assert.equal(payload.recent_user_tweaks.length, 16);
  assert.equal(payload.recent_user_tweaks[0]!.after, 4);
  for (const patch of [
    { playheadS: NaN }, { selectedAtS: Infinity }, { playheadS: -1 }, { selectedAtS: 600.001 },
    { selectedCueIndex: -2 }, { selectedCueIndex: 0.2 }, { selectedCueIndex: (256 << 10) + 1 },
    { selectedTarget: "x".repeat(129) }, { packId: "bad\n" }, { clipKey: "con" },
    { clipKey: "bad\n" }, { sourceKind: "std" as const, clipPath: "std:pose/x\n" },
    { recentUserTweaks: [{ path: "x", before: NaN, after: 0, at: "" }] },
    { recentUserTweaks: [{ path: "🦴".repeat(65), before: 0, after: 0, at: "" }] },
    { recentUserTweaks: [{ path: "x", before: 0, after: 0, at: "x".repeat(65) }] },
  ]) assert.throws(() => serializeStudioContext({ ...input, ...patch }));
  assert.throws(() => serializeStudioContext({ ...input, selectedTarget: "\0".repeat(128),
    recentUserTweaks: Array.from({ length: 16 }, () => ({ path: "\0".repeat(256), before: -Number.MAX_VALUE, after: Number.MAX_VALUE, at: "\0".repeat(64) })),
  }), /byte limit/);
  assert.doesNotThrow(() => createStudioContext({ ...input, playheadS: 600, selectedCueIndex: 256 << 10 }));
});

test("an explicit none selection clears clip fields but keeps pack-level live state", () => {
  const payload = createStudioContext({ ...input, sourceKind: "std", clipPath: "std:bad\n", selectionState: "none", playing: true, durationS: 3,
    validationErrors: ["wave: bad step"], vrm: { name: "Avatar", specVersion: "1", bones: ["hips"], expressions: ["happy"] } });
  assert.equal(payload.selection_state, "none");
  assert.equal(payload.clip_key, "");
  assert.equal(payload.clip_path, "");
  assert.equal(payload.source_kind, "pack");
  assert.equal(payload.playing, false);
  assert.equal(payload.duration_s, 0);
  assert.equal(payload.selected_cue_index, -1);
  assert.deepEqual(payload.validation_errors, ["wave: bad step"]);
  assert.deepEqual(payload.vrm, { name: "Avatar", spec_version: "1", bones: ["hips"], expressions: ["happy"] });
  assert.equal(createStudioContext({ ...input, clipKey: "" }).selection_state, "none");
  assert.throws(() => createStudioContext({ ...input, selectionState: "other" as "none" }));
});

test("live playback, std selection, preview ack and capped VRM lists", () => {
  const payload = createStudioContext({ ...input, sourceKind: "std", clipPath: "std:motion/nod", playing: true, durationS: 2.5, previewAck: "abc",
    validationErrors: Array.from({ length: 12 }, (_, index) => "e" + index + "x".repeat(600)),
    vrm: { bones: Array.from({ length: 120 }, (_, index) => "b" + index), expressions: ["x".repeat(80), ""] } });
  assert.equal(payload.selection_state, "std");
  assert.equal(payload.playing, true);
  assert.equal(payload.duration_s, 2.5);
  assert.equal(payload.preview_ack, "abc");
  assert.equal(payload.validation_errors.length, 8);
  assert.ok(payload.validation_errors[0]!.startsWith("e4") && payload.validation_errors[0]!.length === 500);
  assert.equal(payload.vrm!.bones.length, 96);
  assert.deepEqual(payload.vrm!.expressions, ["x".repeat(64)]);
  assert.equal(createStudioContext({ ...input, durationS: 900 }).duration_s, 600);
  assert.throws(() => createStudioContext({ ...input, previewAck: "x".repeat(65) }));
});
