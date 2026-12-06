import assert from "node:assert/strict";
import test from "node:test";
import { loadClipClosure } from "./closure.ts";
import { compileClosure } from "./compile.ts";
import { createPlayback } from "./playback.ts";
import type { FrameSource } from "./playback.ts";
import { createMixer } from "./mixer.ts";

for (const pooled of [false, true]) test(`pin replay ignores slot fade (${pooled ? "pooled" : "ordinary"})`, async () => {
  const text = JSON.stringify({ schema: "ws-companion-clip/v2", key: "probe", dur: 1,
    mask: "full", fade: [0, "hold"], steps: [
      ["bone", "hips", 66, 0, 0], ["ik", "hand_l", ["pos_of", "chest"]],
      ["at", .01], ["ik", "hand_l", ["pin"]],
    ] });
  const playback = createPlayback(compileClosure(await loadClipClosure("probe", () => text)));
  const sources: FrameSource[] = [];
  const inputs = { anchor: () => ({ position: [0, 1, 1] as const, rotation: [0, 0, 0, 1] as const }) };
  const options = { weight: .0556 };
  if (pooled) playback.evalInto(.01, inputs, options, sources);
  else sources.push(...playback.eval(.01, inputs, options).sources);
  assert.equal(sources[0]!.weight, .0556);
  const replay = sources[0]!.tracks[0]!.frame.timelineReplay!;
  const before = replay(.009, inputs);
  assert.equal(before[0]!.weight, 1);
  let armWeight = 0;
  createMixer({ anchor: () => ({ position: [0, 1, 1], rotation: [0, 0, 0, 1] }), base: () => ({ bones: new Map() }), pose() {},
    arm(_target, weight) { armWeight = weight; },
  }).frame(before, { total: .009, dt: 0 });
  assert.equal(armWeight, 1, "outgoing pre-pin IK has full authored correction");
  assert.equal(replay(.01, inputs)[0]!.weight, 1, "exact pin boundary is unit weight too");
  assert.equal(sources[0]!.weight, .0556, "presentation envelope stays partial");
});
