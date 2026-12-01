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
    pack_id: "my-vrm-local", clip_key: "phone_check", clip_path: "clips-v2/phone_check.clip2.json",
    source_kind: "pack", playhead_s: 0.42, selected_at_s: 0.3, selected_cue_index: 2,
    selected_target: "ik:hand_r", recent_user_tweaks: input.recentUserTweaks,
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
