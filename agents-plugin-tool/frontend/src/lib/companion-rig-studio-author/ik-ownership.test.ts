import assert from "node:assert/strict";
import { test } from "node:test";
import { compileClip } from "../companion-clip-v2/compile.ts";
import type { FrameSource } from "../companion-clip-v2/playback.ts";
import type { TrackSample } from "../companion-clip-v2/track.ts";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { ikWeights, resolveIKOwner, routeIKGesture, suspendedBones } from "./ik-ownership.ts";

function fixture(steps: unknown[][]) {
  const { document } = validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "root", steps }));
  const clip = compileClip(document, new Map());
  const tracks: TrackSample[] = [...clip.tracks.values()].flat().map(cue => ({
    cue, fraction: 1, totalAtCue: cue.tick / 1000, blendWeight: 1, maskWeight: 1,
    frame: { total: 1, scrub: true, inputs: { anchor: () => ({ position: [0, 0, 0], rotation: [0, 0, 0, 1] }) }, phases: new Map() }, memory: {},
  }));
  const source: FrameSource = { mode: "override", mask: "touched", weight: 1, mirror: false, tracks };
  return { document, clip, source };
}
const ik = (options = {}) => ["ik", "hand_l", ["add", ["pos_of", "chest"], [0, 1, 0]], options];

test("effective weights include interpolated cue weight, track blend and mask; reads leave memory intact", () => {
  const own = fixture([ik({ w: .8, dur: 1 })]);
  const track = own.source.tracks[0]!;
  track.fraction = .5; track.blendWeight = .5; track.maskWeight = .25;
  // With no captured prior IK, the initial cue uses its authored weight.
  assert.equal(ikWeights([own.source]).get("hand_l"), .1);
  assert.deepEqual(track.memory, {});
  assert.equal(resolveIKOwner([own.source], own, "hand_l").owner?.stepIndex, 0);
});

test("partial weights interpolate before layer multiplication, including a zero-weight destination", () => {
  const own = fixture([ik({ w: .8 }), ["at", .5], ik({ w: 0, dur: 1 })]);
  const [previous, current] = own.source.tracks;
  current!.previous = previous!.cue;
  current!.fraction = .5; current!.blendWeight = .3; current!.maskWeight = .5;
  own.source.tracks = [current!];
  assert.ok(Math.abs(ikWeights([own.source]).get("hand_l")! - .06) < 1e-12);
  assert.equal(resolveIKOwner([own.source], own, "hand_l").owner?.stepIndex, 2);
  current!.fraction = 1;
  assert.equal(resolveIKOwner([own.source], own, "hand_l").owner, null);
});

test("mirroring, side filters, additive exclusion and masks match mixer planning", () => {
  const own = fixture([ik()]);
  own.source.mirror = true;
  assert.equal(ikWeights([own.source]).get("hand_r"), 1);
  assert.equal(resolveIKOwner([own.source], own, "hand_r").owner?.identity.target, "hand_l");
  own.source.side = "left";
  assert.equal(ikWeights([own.source]).size, 0);
  own.source.side = "right"; own.source.mask = "face";
  assert.equal(ikWeights([own.source]).size, 0);
  own.source.mask = "hands";
  assert.equal(ikWeights([own.source]).get("hand_r"), 1);
  own.source.mask = ["hands"];
  assert.equal(ikWeights([own.source]).get("hand_r"), 1);
  own.source.mask = ["ik"];
  assert.equal(ikWeights([own.source]).size, 1);
  own.source.mode = "add";
  assert.equal(ikWeights([own.source]).size, 0);
});

test("own root membership and ordinal mapping survive pose expansion, ignored steps, off and repeated times", () => {
  const own = fixture([
    ["future", 42], ["pose", { head: [0, 0, 0], neck: [0, 0, 0] }],
    ik(), ["ik_off", "hand_l"], ["at", .5], ik({ tip: "index" }), ik(),
  ]);
  const candidates = own.source.tracks.filter(t => t.cue.kind === "ik");
  own.source.tracks = candidates;
  const result = resolveIKOwner([own.source], own, "hand_l");
  assert.equal(result.owner?.stepIndex, 6);
  // Wave 1 identity selects the earlier timestamp even when another cue applies later.
  const active = { atS: 0, opcode: "ik", target: "hand_l", slot: "pole" } as const;
  assert.equal(resolveIKOwner([own.source], own, "hand_l", active).owner?.stepIndex, 2);
  // Identical same-time identities resolve to the last applying matching cue.
  assert.equal(resolveIKOwner([own.source], own, "hand_l",
    { ...active, atS: .5 }).owner?.stepIndex, 6);
});

test("suspendedBones covers both positive arm chains only", () => {
  const bones = suspendedBones(new Map([["hand_l", .1], ["hand_r", .5], ["head", 1]]));
  assert.deepEqual([...bones].sort(), ["leftHand", "leftLowerArm", "leftUpperArm", "rightHand", "rightLowerArm", "rightUpperArm"]);
  assert.equal(suspendedBones(new Map([["hand_l", 0], ["hand_r", -1]])).size, 0);
});

test("blend reference never owns even when compiled root cue object is reused", () => {
  const own = fixture([ik({ tip: "index" })]);
  const blend = { ...own.source };
  const result = resolveIKOwner([blend], own, "hand_l");
  assert.equal(result.owner, null);
  assert.deepEqual([...result.suspendedBones], ["leftUpperArm", "leftLowerArm", "leftHand"]);
  assert.equal(result.suspendedBones.has("leftShoulder"), false);
  assert.deepEqual(routeIKGesture(result, "ik-handle"), { kind: "transient", badge: true });
});

test("routing retargets IK handles and index-tip owners, preserves FK edit and other fingertips", () => {
  const own = fixture([ik({ tip: "index" })]);
  const result = resolveIKOwner([own.source], own, "hand_l");
  assert.equal(routeIKGesture(result, "ik-handle").kind, "retarget");
  assert.equal(routeIKGesture(result, "index-fingertip").kind, "retarget");
  assert.deepEqual(routeIKGesture(result, "fk-edit"), { kind: "fk", badge: true });
  assert.deepEqual(routeIKGesture(result, "fingertip"), { kind: "transient", badge: true });
  const wrist = fixture([ik()]);
  assert.equal(routeIKGesture(resolveIKOwner([wrist.source], wrist, "hand_l"), "index-fingertip").kind, "transient");
  assert.deepEqual(routeIKGesture(resolveIKOwner([], own, "hand_l"), "ik-handle"),
    { kind: "transient", badge: false });
});

test("fading ik_off suspends FK but cannot be retargeted; fully released and zero weights do not suspend", () => {
  const own = fixture([ik(), ["at", .5], ["ik_off", "hand_l", { dur: 1 }]]);
  const [previous, off] = own.source.tracks;
  off!.previous = previous!.cue;
  off!.fraction = .5;
  own.source.tracks = [off!];
  assert.equal(ikWeights([own.source]).get("hand_l"), .5);
  assert.equal(resolveIKOwner([own.source], own, "hand_l").owner, null);
  off!.fraction = 1;
  assert.equal(resolveIKOwner([own.source], own, "hand_l").suspendedBones.size, 0);
  own.source.tracks = [previous!]; previous!.blendWeight = 0;
  assert.equal(ikWeights([own.source]).size, 0);
});
