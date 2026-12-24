import assert from "node:assert/strict";
import test from "node:test";
import { createPoseOwnership } from "./companion-pose-ownership.ts";
import * as engine from "../companion-clip-v2.ts";

test("arm and finger ownership gates preserve unowned gestures and stable callbacks", () => {
  const writes: string[] = [];
  const gate = createPoseOwnership(name => { writes.push(name); });
  const allow = gate.allowArm, write = gate.setBoneEuler;
  for (const bone of ["rightUpperArm", "rightHand", "rightIndexDistal"]) {
    gate.update({ bones: new Map(), touched: new Set([bone]), full: false });
    assert.equal(gate.right, true);
    assert.equal(allow("hand_r"), false);
    assert.equal(allow("hand_l"), true);
    write(bone, 1, 2, 3); write("leftHand", 1, 2, 3);
  }
  assert.deepEqual(writes, ["leftHand", "leftHand", "leftHand"]);
  gate.update({ bones: new Map(), touched: new Set(), full: true });
  write("head", 1, 2, 3);
  assert.equal(gate.left && gate.right, true);
  gate.update();
  assert.equal(allow("hand_r"), true);
  write("rightHand", 1, 2, 3);
  assert.equal(writes.at(-1), "rightHand");
  assert.equal(gate.allowArm, allow); assert.equal(gate.setBoneEuler, write);
});

test("IK ownership is available after staging; additive bone motion leaves procedural arms active", async () => {
  for (const mode of ["override", "add"] as const) {
    const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key: "probe", dur: 2,
      fade: [0, "hold"], steps: [["ik", "hand_r", ["rel", "camera", .2, 1, .4]], ["bone", "leftHand", 10, 0, 0]] });
    const program = engine.compileClosure(await engine.loadClipClosure("probe", () => raw));
    const playback = engine.createPlayback(program);
    const sources = playback.eval(.5, { anchor: () => ({ position: [0, 0, 0] as [number, number, number], rotation: [0, 0, 0, 1] as [number, number, number, number] }) }).sources;
    for (const source of sources) source.mode = mode;
    let poses = 0, arms = 0, effects = 0;
    const gate = createPoseOwnership(() => {});
    engine.createMixer({
      anchor: () => ({ position: [0, 0, 0] as [number, number, number], rotation: [0, 0, 0, 1] as [number, number, number, number] }), base: () => ({ bones: new Map() }),
      pose(pose) {
        poses++; gate.update(pose);

        assert.equal(gate.allowArm("hand_l"), mode === "add");
        assert.ok(pose.bones.has("leftHand"), "additive rotation still mixed");
      },
      arm() { arms++; }, expressions() { effects++; }, eyeSmile() { effects++; }
    }).frame(sources, { total: .5, dt: 1 / 60 });
    assert.equal(poses, 1); assert.equal(arms, mode === "add" ? 0 : 1);
    assert.equal(effects, 2);
  }
});


test("live afterPose preserves desk lock and yields clip-owned gesture bones", async () => {
  const { createRequire } = await import("node:module");
  const { readAssetSource } = createRequire(import.meta.url)("../../../internal/wsdashboard/testdata/asset-source.cjs") as { readAssetSource(pkg: string, name: string): string };
  const source = readAssetSource("wsdashboard", "dashboard-companion-vrm-avatar.js");
  const body = source.slice(source.indexOf("        const afterPose = (pose, deskIK) => {"), source.indexOf("        if (S.clipRt?.mixerEngine", source.indexOf("        const afterPose = (pose, deskIK) => {")));
  for (const owned of [false, true]) {
    const writes: string[] = [], locks: string[] = [];
    let fx = 0, directional = 0;
    const S = { clipRt: { mixerEngine: () => engine }, activeGesture: "test", vrm: {},
      breakout: { target: "rail-alert", frame: { env: 1 }, applyPose() {},
        deskLockArms(_p: unknown, _d: unknown, o: any) { return { hand_l: !o.left, hand_r: !o.right }; },
        allowLockArm: (name: string) => name !== "hand_r" || !owned } };
    const apply = (sink: string[]) => (_: unknown, allow: (name: string) => boolean) => {
      for (const side of ["hand_l", "hand_r"]) if (allow(side)) sink.push(side);
    };
    const make = new Function("S", "C", "deskArmLock", "vrmGestures", "setBoneEuler", "applyDirectionalHead", `
      let poseOwnership; const steppedClip = null, avatarSinkY = 1, dt = .016, THREE = {}, isVrm0 = false, physics = {}, extra = {};
      ${body}
      return afterPose;
    `);
    const after = make(S, { clamp: (x: number) => x },
      { apply: apply(locks), capture() {}, reset() {} },
      new Map([["test", (ctx: any) => { ctx.setBoneEuler("rightHand", 1, 2, 3); ctx.setBoneEuler("leftHand", 1, 2, 3); fx++; }]]),
      (name: string) => writes.push(name), () => { assert.equal(fx, 1); directional++; });
    after({ touched: new Set(owned ? ["rightHand"] : []), bones: new Map(), full: false });
    assert.deepEqual(locks, owned ? ["hand_l"] : ["hand_l", "hand_r"]);
    assert.deepEqual(writes, owned ? ["leftHand"] : ["rightHand", "leftHand"]);
    assert.equal(fx, 1);
    assert.equal(directional, 1, "directional head composition follows procedural gestures");
  }
});
