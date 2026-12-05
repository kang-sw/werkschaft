import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";
import { loadClipClosure } from "./closure.ts";
import { compileClosure } from "./compile.ts";
import { createPlayback } from "./playback.ts";
import { createMixer } from "./mixer.ts";
import type { MixerHost } from "./mixer.ts";
import { IDENTITY } from "./math.ts";
import type { PropTarget } from "./track.ts";

const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const standard = new URL("companion/clip-std/", assets);
const required = [
  "idle", "phone_hold", "phone_typing", "phone_putdown", "knock_startle", "wakeup_jolt",
  "sleepy", "reaction", "dizzy", "dizzy_shake", "dizzy_recover", "annoyed_tap",
  "phone_browse", "phone_facedown_merong",
];
const loops = new Set(["idle", "phone_typing", "sleepy", "reaction", "dizzy", "phone_browse"]);
async function program(key: string) {
  return compileClosure(await loadClipClosure("std:motion/" + key, (source, ref) => {
    assert.equal(source, "std", "bundled defaults must close without pack assets");
    assert.match(ref, /^std:(motion|pose|hand|fx)[/][a-z0-9_-]+$/);
    const bytes = readFileSync(new URL(ref.slice(4) + ".clip2.json", standard));
    assert.ok(bytes.length < 40960, ref);
    assert.ok(!bytes.includes(13), ref + " must be LF");
    return bytes.toString("utf8");
  }));
}

// Fixed beats follow CoLead. The approved wakeup clip overrides its procedural
// 1.35s fallback through setSentinelDurations and includes a longer settling shake.
const context = { window: { WsCompanion: { vrmCoLeadProps: { DEFAULT_ACCENT: "#888888" } } as Record<string, any> } };
vm.createContext(context);
for (const name of ["pose-beats", "pose", "colead-state"]) {
  vm.runInContext(readFileSync(new URL("dashboard-companion-vrm-" + name + ".js", assets), "utf8"), context);
}
const K = context.window.WsCompanion.vrmCoLeadState.K;
const timed: Record<string, number> = {
  phone_putdown: K.PHONE_PUTDOWN_DURATION,
  knock_startle: K.KNOCK_STARTLE_DURATION,
  wakeup_jolt: 2.15,
  annoyed_tap: K.KNOCK_ANNOYED_DURATION,
  phone_facedown_merong: K.PHONE_MERONG_DURATION,
  dizzy_shake: K.DIZZY_RECOVER_DURATION * 0.48,
  dizzy_recover: K.DIZZY_RECOVER_DURATION * 0.52,
};

for (const key of required) test("std sentinel closes, compiles and plays: " + key, async () => {
  const p = await program(key);
  const root = p.clips.get(p.closure.root)!;
  assert.equal(root.key, key);
  assert.equal(root.loop !== null, loops.has(key));
  if (timed[key] !== undefined) assert.equal(root.duration, Math.round(timed[key]! * 1000));
  assert.ok(root.tracks.has("bone:spine") || root.tracks.has("ik:hand_l"));
  assert.ok(root.tracks.has("bone:head") || root.tracks.has("ik:head"));
  assert.ok(root.blends.some(b => b.ref.startsWith("std:fx/") && b.mode === "add"));
  const playback = createPlayback(p);
  const props: PropTarget[] = [];
  let solves = 0;
  const host: MixerHost = {
    anchor: () => ({ position: [0, 1, 0], rotation: IDENTITY, surface: [0.1, 0.2] }),
    base: () => ({ bones: new Map() }), pose() {},
    prop: target => { props.push(target); },
    arm: () => { ++solves; },
  };
  const mixer = createMixer(host);
  const duration = root.duration / 1000;
  for (const total of [0.01, duration * 0.25, duration * 0.5, duration * 0.9, duration + 0.01, duration * 3 + 0.1]) {
    const frame = playback.eval(total, host, { scrub: true });
    const pose = mixer.frame(frame.sources, { total, dt: 1 / 60, scrub: true });
    assert.ok(pose.bones.size > 0, key + " contributes a pose during its entrance");
    if (total >= 0.28) assert.ok(pose.bones.size >= 6, key + " authors body or hand rotations");
    for (const q of pose.bones.values()) {
      assert.ok(q.every(Number.isFinite), key + " produces finite rotations");
      assert.ok(Math.abs(Math.hypot(...q) - 1) < 1e-6);
    }
    assert.equal(frame.done, !loops.has(key) && total >= duration);
  }
  if (key.startsWith("phone_")) {
    assert.ok(props.length > 0);
    assert.ok(root.blends.some(b => b.ref === "std:hand/phone-grip" && b.side === "left")
      || root.tracks.has("bone:leftIndexProximal"), "phone grip is authored or blended");
  } else assert.equal(props.length, 0, "unrelated beats leave props to CoLead");
  if (key === "phone_typing") assert.ok(solves > 0, "right screen-tapping IK reaches the mixer");
});

test("all required roots resolve independently, including the existing laptop overlay", async () => {
  assert.equal(new Set(required).size, 14);
  for (const key of [...required, "laptop_work"]) {
    const p = await program(key);
    assert.ok(p.clips.has("std:motion/" + key));
    for (const asset of p.closure.clips.values()) {
      for (const ref of asset.refs) assert.ok(p.closure.clips.has(ref), ref);
    }
  }
});

test("approved phone pickup lifts from the keyboard and putdown releases ownership", async () => {
  const pickup = (await program("phone_hold")).clips.get("std:motion/phone_hold")!;
  assert.equal(pickup.loop, null);
  assert.equal(pickup.duration, 960);
  assert.equal(pickup.fade[1], "hold", "pickup holds its final pose for typing");
  const lift = pickup.tracks.get("prop:phone")!;
  assert.ok(lift[0]?.kind === "prop" && lift[1]?.kind === "prop");
  assert.equal(lift[0].placement.kind, "attach");
  if (lift[0].placement.kind === "attach") assert.equal(lift[0].placement.socket, "laptop#keyboard");
  assert.equal(lift[1].placement.kind, "world");
  assert.equal(lift[1].tick, 320);
  assert.ok(pickup.marks.some(m => m.name === "grab" && m.tick === 320));

  const putdown = (await program("phone_putdown")).clips.get("std:motion/phone_putdown")!;
  const track = putdown.tracks.get("prop:phone")!;
  assert.equal(track.length, 3);
  const [held, desk, hidden] = track;
  assert.ok(held?.kind === "prop" && desk?.kind === "prop" && hidden?.kind === "prop");
  assert.equal(held.placement.kind, "world");
  assert.equal(desk.tick, 60);
  assert.ok(desk.placement.kind === "attach" && desk.placement.socket === "laptop#keyboard");
  assert.equal(hidden.tick, 560);
  assert.equal(hidden.placement.kind, "detach");
  assert.equal(hidden.show, false);
  for (const effector of ["hand_l", "head"]) {
    assert.ok(putdown.tracks.get("ik:" + effector)!.some(c => c.kind === "ik_off" && c.tick === 420));
  }
});

test("merong stages the facedown phone at the CoLead boundary", async () => {
  const root = (await program("phone_facedown_merong")).clips.get("std:motion/phone_facedown_merong")!;
  const [held, desk] = root.tracks.get("prop:phone")!;
  assert.ok(held?.kind === "prop" && desk?.kind === "prop");
  assert.ok(held.placement.kind === "attach" && held.placement.socket === "palm_l");
  assert.ok(desk.placement.kind === "attach" && desk.placement.socket === "desk#spot");
  assert.equal(desk.tick, Math.round(K.PHONE_MERONG_DURATION * 0.48 * 1000));
  assert.ok(root.blends.some(b => b.ref === "std:hand/phone-grip" && b.stop?.tick === desk.tick));
});

test("approved typing uses a moving screen index target with avoidance disabled", async () => {
  const p = await program("phone_typing");
  const root = p.clips.get(p.closure.root)!;
  const tap = root.tracks.get("ik:hand_r")![0]!;
  assert.ok(tap.kind === "ik");
  assert.equal(tap.solver, "two_bone");
  assert.equal(tap.tip, "index");
  assert.equal(tap.avoid, false);
  assert.ok(root.blends.some(b => b.ref === "std:hand/point" && b.side === "right"));
  const playback = createPlayback(p);
  const points: number[][] = [];
  const host: MixerHost = {
    anchor: () => ({ position: [0, 1, 0], rotation: IDENTITY, surface: [0.1, 0.2] }),
    base: () => ({ bones: new Map() }), pose() {},
    arm: target => { if (target.effector === "hand_r") points.push([...target.point]); },
  };
  const mixer = createMixer(host);
  for (const total of [0.1, 0.35, 0.6]) {
    mixer.frame(playback.eval(total, host, { scrub: true }).sources, { total, dt: 0, scrub: true });
  }
  assert.equal(points.length, 3);
  assert.notDeepEqual(points[0], points[1], "screen tap target moves across the authored surface");
  assert.notDeepEqual(points[1], points[2]);
});

test("remaining sleepy and browse poses retain their procedural FK shape", async () => {
  const P = context.window.WsCompanion.vrmCoLeadPose;
  for (const key of ["sleepy", "phone_browse"]) {
    const p = await program(key);
    const root = p.clips.get(p.closure.root)!;
    const params = key === "sleepy"
      ? { sleepyWeight: 1 }
      : { phoneHoldWeight: 1, headYaw: 9 * Math.PI / 180, headPitch: 8 * Math.PI / 180, extraHeadRoll: 4 * Math.PI / 180 };
    const expected = P.computeCoLeadTargets({ ...params, elapsed: 0, tiltDir: 1, phases: { breath: 0, sway: 0, idleRoll: 0 } });
    for (const bone of ["spine", "leftUpperArm", "leftLowerArm", "rightUpperArm"]) {
      const cue = root.tracks.get("bone:" + bone)![0]!;
      assert.equal(cue.kind, "bone");
      if (cue.kind !== "bone") continue;
      const angles = cue.angles.eval({ total: 0, scrub: true, inputs: { anchor: () => undefined }, phases: new Map() }) as readonly number[];
      for (let i = 0; i < 3; i++) assert.ok(Math.abs(angles[i]! - expected[bone][i] * 180 / Math.PI) < 0.001);
    }
  }
});
