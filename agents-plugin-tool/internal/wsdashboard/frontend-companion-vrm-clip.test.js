const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { pathToFileURL } = require("node:url");
const test = require("node:test");
const vm = require("node:vm");

function loadVrmStack(globals = {}) {
  const warnings = [];
  const context = vm.createContext({
    window: {},
    URLSearchParams,
    AbortController,
    setTimeout,
    clearTimeout,
    console: { ...console, warn: (...args) => warnings.push(args.join(" ")) },
    performance: { now: () => 0 },
    ...globals
  });
  context.window = context.window || {};
  for (const name of [
    "builtins", "packs", "focus", "compositor", "scenarios", "menu",
    "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-clip",
    "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-actuators", "vrm-avatar", "vrm-spring", "vrm", "stage-signals", "stage-geometry", "stage-layout", "stage"
  ]) {
    vm.runInContext(
      fs.readFileSync(path.join(__dirname, "assets", `dashboard-companion-${name}.js`), "utf8"),
      context,
      { filename: `dashboard-companion-${name}.js` }
    );
  }
  return { C: context.window.WsCompanion, context, warnings };
}

// Forward kinematics helper for XYZ intrinsic Euler angles matching Three.js Euler(x, y, z, "XYZ").
function eulerXYZMatrix(rx, ry, rz) {
  const cx = Math.cos(rx), sx = Math.sin(rx);
  const cy = Math.cos(ry), sy = Math.sin(ry);
  const cz = Math.cos(rz), sz = Math.sin(rz);
  return [
    [cy * cz, -cy * sz, sy],
    [cx * sz + cz * sx * sy, cx * cz - sx * sy * sz, -cy * sx],
    [sx * sz - cx * cz * sy, cz * sx + cx * sy * sz, cx * cy]
  ];
}

function mulMatVec(m, v) {
  return [
    m[0][0] * v[0] + m[0][1] * v[1] + m[0][2] * v[2],
    m[1][0] * v[0] + m[1][1] * v[1] + m[1][2] * v[2],
    m[2][0] * v[0] + m[2][1] * v[1] + m[2][2] * v[2]
  ];
}

function mulMat(a, b) {
  const out = [[0, 0, 0], [0, 0, 0], [0, 0, 0]];
  for (let r = 0; r < 3; r++) {
    for (let c = 0; c < 3; c++) {
      out[r][c] = a[r][0] * b[0][c] + a[r][1] * b[1][c] + a[r][2] * b[2][c];
    }
  }
  return out;
}

function makeMathTHREE() {
  class Vector3 {
    constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
    set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; }
    copy(v) { this.x = v.x; this.y = v.y; this.z = v.z; return this; }
    clone() { return new Vector3(this.x, this.y, this.z); }
    distanceTo(v) { return Math.hypot(this.x - v.x, this.y - v.y, this.z - v.z); }
  }
  class Node {
    constructor(name, worldPos) {
      this.name = name;
      this._wp = worldPos;
    }
    getWorldPosition(out) { return out.set(this._wp[0], this._wp[1], this._wp[2]); }
  }
  return { Vector3, Node };
}

function buildRig(THREE, upperLen, lowerLen) {
  const chestPos = [0, 1.15, 0];
  const rSh = [-0.15, 1.29, 0];
  const rEl = [rSh[0] - upperLen, rSh[1], rSh[2]];
  const rHa = [rEl[0] - lowerLen, rEl[1], rEl[2]];
  const lSh = [0.15, 1.29, 0];
  const lEl = [lSh[0] + upperLen, lSh[1], lSh[2]];
  const lHa = [lEl[0] + lowerLen, lEl[1], lEl[2]];
  const bones = {
    chest: new THREE.Node("chest", chestPos),
    head: new THREE.Node("head", [0, 1.47, 0]),
    rightUpperArm: new THREE.Node("rightUpperArm", rSh),
    rightLowerArm: new THREE.Node("rightLowerArm", rEl),
    rightHand: new THREE.Node("rightHand", rHa),
    leftUpperArm: new THREE.Node("leftUpperArm", lSh),
    leftLowerArm: new THREE.Node("leftLowerArm", lEl),
    leftHand: new THREE.Node("leftHand", lHa)
  };
  return { vrm: { humanoid: { getNormalizedBoneNode: n => bones[n] || null } }, bones };
}

function fkArmWorld(chain, upperEuler, lowerEuler) {
  const sign = chain.side === "left" ? 1 : -1;
  const shWorld = [
    chain.chestPos[0] + chain.shoulderOffset[0],
    chain.chestPos[1] + chain.shoulderOffset[1],
    chain.chestPos[2] + chain.shoulderOffset[2]
  ];
  const R1 = eulerXYZMatrix(upperEuler[0], upperEuler[1], upperEuler[2]);
  const R2 = mulMat(R1, eulerXYZMatrix(lowerEuler[0], lowerEuler[1], lowerEuler[2]));
  const upperVec = mulMatVec(R1, [sign * chain.upperLen, 0, 0]);
  const lowerVec = mulMatVec(R2, [sign * chain.lowerLen, 0, 0]);
  const elbow = [shWorld[0] + upperVec[0], shWorld[1] + upperVec[1], shWorld[2] + upperVec[2]];
  const wrist = [elbow[0] + lowerVec[0], elbow[1] + lowerVec[1], elbow[2] + lowerVec[2]];
  return { elbow, wrist };
}

test("vrmClip.resolveEntry enforces D4 order: sentinels -> actions -> animations -> procedural", () => {
  const { C } = loadVrmStack();
  const pack = {
    sentinels: {
      idle: { kind: "clip", file: "clips/idle.clip.json", loop: true },
      phone_hold: { kind: "clip", file: "clips/phone_hold.clip.json" },
      phone_typing: { kind: "clip", file: "clips/phone_typing.clip.json", loop: true }
    },
    actionMap: {
      wave_hi: { key: "wave_hi", kind: "clip", file: "clips/wave_hi.clip.json", loop: false, duration_s: 1.6 },
      dance_vrma: { key: "dance_vrma", kind: "vrma", file: "clips/dance_vrma.vrma", loop: false }
    },
    animations: {
      legacy_wave: "legacy_wave.vrma",
      wave_hi: "shadowed.vrma"
    }
  };

  const s1 = C.vrmClip.resolveEntry(pack, "idle", { isSentinel: true });
  assert.equal(s1.source, "sentinels");
  assert.equal(s1.kind, "clip");
  assert.equal(s1.loop, true);

  // phone_hold default playback is one-shot into hold (loop: false).
  const sHold = C.vrmClip.resolveEntry(pack, "phone_hold", { isSentinel: true });
  assert.equal(sHold.source, "sentinels");
  assert.equal(sHold.loop, false);

  // Non-sentinel gesture targeting a sentinel key resolves to the sentinel override.
  const s2 = C.vrmClip.resolveEntry(pack, "phone_typing");
  assert.equal(s2.source, "sentinels");
  assert.equal(s2.file, "clips/phone_typing.clip.json");

  // Custom action takes precedence over legacy animations of the same name.
  const a1 = C.vrmClip.resolveEntry(pack, "wave_hi");
  assert.equal(a1.source, "actions");
  assert.equal(a1.file, "clips/wave_hi.clip.json");
  assert.equal(a1.duration_s, 1.6);

  // Legacy animation fallback when no action matches.
  const leg = C.vrmClip.resolveEntry(pack, "legacy_wave");
  assert.equal(leg.source, "animations");
  assert.equal(leg.kind, "vrma");
  assert.equal(leg.file, "legacy_wave.vrma");

  // Unknown key falls back to null (procedural).
  assert.equal(C.vrmClip.resolveEntry(pack, "unknown_beat"), null);
});

test("vrmClip.sampleClip interpolates per-keyframe easing, degrades unknown easing to linear, and supports phone_hold holdLast", () => {
  const { C } = loadVrmStack();
  const clip = {
    schema: "ws-companion-clip/v1",
    key: "test_ease",
    duration_s: 2.0,
    loop: false,
    easing: "ease_in_out",
    keyframes: [
      {
        t: 0.0,
        easing: "ease_in",
        expression: { happy: 0.0 },
        head: { yaw_deg: 0, pitch_deg: 0, roll_deg: 0, lean_deg: 0, turn_deg: 0 },
        hands: { right: { ik: [0, 0, 0], pole: [0, -1, 0], fingers: { preset: "relaxed" } } }
      },
      {
        t: 1.0,
        easing: "unknown_future_curve",
        expression: { happy: 1.0 },
        head: { yaw_deg: 20, pitch_deg: 10, roll_deg: 0, lean_deg: 0, turn_deg: 0 },
        hands: { right: { ik: [0, 0.5, 0.5], pole: [0, -1, 0], fingers: { preset: "point" } } }
      },
      {
        t: 2.0,
        expression: { happy: 0.25 },
        head: { yaw_deg: 4, pitch_deg: 0, roll_deg: 0, lean_deg: 0, turn_deg: 0 },
        hands: { right: { ik: [0, 0, 0], pole: [0, -1, 0], fingers: { preset: "relaxed" } } }
      }
    ]
  };

  // At t=0.5 with ease_in (u^3 = 0.125), yaw should be ~2.5 deg (not linear 10 deg).
  const mid1 = C.vrmClip.sampleClip(clip, 0.5);
  assert.ok(mid1.head.yaw_deg > 2.0 && mid1.head.yaw_deg < 3.5, `expected ease_in curve, got ${mid1.head.yaw_deg}`);
  assert.ok(mid1.expression.happy > 0.1 && mid1.expression.happy < 0.2);

  // Between t=1.0 and t=2.0, unknown easing must degrade to linear (u=0.5 -> yaw=12).
  const mid2 = C.vrmClip.sampleClip(clip, 1.5);
  assert.ok(Math.abs(mid2.head.yaw_deg - 12) < 0.01, `unknown easing must read as linear, got ${mid2.head.yaw_deg}`);

  // phone_hold plays one-shot into last keyframe, then holds with isOneShotActive() === false.
  const player = C.vrmClip.createClipPlayer();
  player.play("phone_hold", clip, { loop: false, duration_s: 0.4, isSentinel: true, holdLast: true, immediate: true });
  assert.equal(player.isOneShotActive(), true);
  player.step(0.15);
  assert.equal(player.isOneShotActive(), true);
  for (let i = 0; i < 4; i++) player.step(0.15);
  const held = player.step(0.1);
  assert.ok(held && held.holding, "phone_hold must remain active in holding state");
  assert.equal(held.weight, 1);
  assert.equal(player.isOneShotActive(), false, "held phone_hold must not trigger active cadence");
  assert.ok(Math.abs(held.sample.head.yaw_deg - 4) < 0.01, "held phone_hold keeps last keyframe pose");
});

test("vrmIk solves 2-bone IK with reach clamp, pole swivel, unknown prop warning, and converges within 5mm across two arm lengths", () => {
  const { C, warnings } = loadVrmStack();
  const THREE = makeMathTHREE();

  // Two distinct kits: short arm (0.20 + 0.18 = 0.38m) vs long arm (0.31 + 0.29 = 0.60m).
  const shortRig = buildRig(THREE, 0.20, 0.18);
  const longRig = buildRig(THREE, 0.31, 0.29);

  // Common world contact target (prop:smartphone#grip).
  const phoneGripWorld = [-0.22, 1.18, 0.24];
  const attachSpec = { space: "prop:smartphone#grip", offset: [0, 0.005, 0], weight: 1.0 };
  const expectedContact = [phoneGripWorld[0], phoneGripWorld[1] + 0.005, phoneGripWorld[2]];

  for (const [label, rig] of [["short-kit", shortRig], ["long-kit", longRig]]) {
    const chain = C.vrmIk.measureArmChain(rig.vrm, "right", THREE);
    assert.ok(chain && chain.chainLen > 0.3, `${label} chain measured`);

    const resolved = C.vrmIk.resolveTargetAttach(attachSpec, {
      vrm: rig.vrm,
      THREE,
      camera: { position: { x: 0, y: 1.4, z: 1.2 } },
      getPropAnchorWorld: (id, anc) => (id === "smartphone" && anc === "grip" ? phoneGripWorld.slice() : null)
    });
    assert.ok(resolved, `${label} target_attach resolved`);
    const localTarget = C.vrmIk.worldToChestLocal([resolved.x, resolved.y, resolved.z], chain);
    const solved = C.vrmIk.solveTwoBoneArmIK({
      side: "right",
      shoulder: chain.shoulderOffset,
      target: [localTarget[0] * chain.chainLen, localTarget[1] * chain.chainLen, localTarget[2] * chain.chainLen],
      pole: [-0.2, -0.4, -0.85],
      upperLen: chain.upperLen,
      lowerLen: chain.lowerLen
    });
    const { wrist } = fkArmWorld(chain, solved.upperEuler, solved.lowerEuler);
    const errMeters = Math.hypot(
      wrist[0] - expectedContact[0],
      wrist[1] - expectedContact[1],
      wrist[2] - expectedContact[2]
    );
    assert.ok(errMeters < 0.005, `${label} wrist contact error ${(errMeters * 1000).toFixed(2)}mm exceeded 5mm`);
  }

  // Pole swivel changes elbow position while preserving wrist target.
  const longChain = C.vrmIk.measureArmChain(longRig.vrm, "right", THREE);
  const localT = C.vrmIk.worldToChestLocal(expectedContact, longChain);
  const scaledT = [localT[0] * longChain.chainLen, localT[1] * longChain.chainLen, localT[2] * longChain.chainLen];
  const solvedDown = C.vrmIk.solveTwoBoneArmIK({
    side: "right", shoulder: longChain.shoulderOffset, target: scaledT,
    pole: [-0.2, -1.0, -0.3], upperLen: longChain.upperLen, lowerLen: longChain.lowerLen
  });
  const solvedUp = C.vrmIk.solveTwoBoneArmIK({
    side: "right", shoulder: longChain.shoulderOffset, target: scaledT,
    pole: [-0.2, 1.0, -0.3], upperLen: longChain.upperLen, lowerLen: longChain.lowerLen
  });
  const fkDown = fkArmWorld(longChain, solvedDown.upperEuler, solvedDown.lowerEuler);
  const fkUp = fkArmWorld(longChain, solvedUp.upperEuler, solvedUp.lowerEuler);
  assert.ok(fkUp.elbow[1] > fkDown.elbow[1] + 0.08, `pole swivel must raise elbow: up=${fkUp.elbow[1]} down=${fkDown.elbow[1]}`);

  // Reach clamp: unreachable target 5m away clamps cleanly without NaN.
  const solvedFar = C.vrmIk.solveTwoBoneArmIK({
    side: "right", shoulder: longChain.shoulderOffset, target: [-5, 0, 0],
    pole: [-0.2, -0.4, -0.8], upperLen: longChain.upperLen, lowerLen: longChain.lowerLen
  });
  assert.equal(solvedFar.clamped, true);
  assert.ok(solvedFar.upperEuler.every(Number.isFinite) && solvedFar.lowerEuler.every(Number.isFinite));

  // Unknown Stage-2 prop:* resolves as free (null) with a one-time console warning.
  const warnBefore = warnings.length;
  assert.equal(C.vrmIk.resolveTargetAttach({ space: "prop:mug#handle" }, { getPropAnchorWorld: () => null }), null);
  assert.equal(C.vrmIk.resolveTargetAttach({ space: "prop:mug#handle" }, { getPropAnchorWorld: () => null }), null);
  assert.equal(warnings.length, warnBefore + 1, "unknown prop:* should warn exactly once");
});



test("vrmClip one-shot fades out without re-triggering from t=0 and loading/failed clips stop prior clip", async () => {
  const { C } = loadVrmStack();
  const oneShotClip = {
    schema: "ws-companion-clip/v1",
    key: "wave_hi",
    duration_s: 0.3,
    loop: false,
    keyframes: [
      { t: 0, head: { yaw_deg: 0 } },
      { t: 0.3, head: { yaw_deg: 24 } }
    ]
  };
  const idleClip = {
    schema: "ws-companion-clip/v1",
    key: "idle",
    duration_s: 1.0,
    loop: true,
    keyframes: [{ t: 0, head: { yaw_deg: 5 } }]
  };

  // 1. Direct player: calling play() again while fadingOut or after completion must NOT restart from t=0.
  const player = C.vrmClip.createClipPlayer();
  assert.equal(player.play("wave_hi", oneShotClip, { loop: false, immediate: true, token: 1 }), true);
  player.step(0.15);
  player.step(0.16); // crosses 0.3s -> done=true, fadingOut=true
  let st = player.getState();
  assert.ok(st && st.fadingOut === true, "one-shot enters fadingOut after duration");
  const fadeStartWeight = st.weight;
  const fadeStartTime = st.time;

  // Repeated play() calls with same token during fadeout must not reset time or clear fadingOut.
  assert.equal(player.play("wave_hi", oneShotClip, { loop: false, token: 1 }), false);
  const midFade = player.step(0.08);
  assert.ok(midFade && midFade.weight < fadeStartWeight, "weight must decrease during fadeout");
  assert.ok(player.getState().time > fadeStartTime, "time must not reset to 0 during fadeout");
  assert.equal(player.getState().fadingOut, true, "fadingOut must stay true");

  // Step until completely faded out.
  for (let i = 0; i < 6; i++) {
    player.play("wave_hi", oneShotClip, { loop: false, token: 1 });
    player.step(0.08);
  }
  assert.equal(player.getState(), null, "one-shot finishes fading out to null");

  // Subsequent play() calls with the same token stay completed.
  assert.equal(player.play("wave_hi", oneShotClip, { loop: false, token: 1 }), false);
  assert.equal(player.getState(), null, "completed one-shot must not restart on same token");

  // A new activation token restarts cleanly from t=0.
  assert.equal(player.play("wave_hi", oneShotClip, { loop: false, token: 2, immediate: true }), true);
  assert.equal(player.getState().time, 0);
  assert.equal(player.getState().fadingOut, false);

  // 2. Pack clip runtime: sync() every frame lets one-shot fade out, and stops prior clip while a new clip loads/fails.
  let resolveSlow = null;
  C.fetchPackClip = (_pack, file) => {
    if (file === "clips/idle.clip.json") return Promise.resolve({ json: idleClip });
    if (file === "clips/wave_hi.clip.json") return Promise.resolve({ json: oneShotClip });
    if (file === "clips/slow.clip.json") return new Promise(res => { resolveSlow = res; });
    return Promise.reject(new Error("404"));
  };
  const pack = {
    sentinels: { idle: { kind: "clip", file: "clips/idle.clip.json", loop: true } },
    actionMap: {
      wave_hi: { key: "wave_hi", kind: "clip", file: "clips/wave_hi.clip.json", loop: false, duration_s: 0.3 },
      slow: { key: "slow", kind: "clip", file: "clips/slow.clip.json", loop: false },
      broken: { key: "broken", kind: "clip", file: "clips/broken.clip.json", loop: false }
    }
  };
  const rt = C.vrmClip.createPackClipRuntime(pack, new AbortController().signal);
  rt.sync("wave_hi", "idle");
  await Promise.resolve();
  rt.sync("wave_hi", "idle");
  assert.equal(rt.getState().key, "wave_hi");
  // Advance past 0.3s + 0.22s fadeout while calling sync("wave_hi", "idle") every frame.
  let sawFadeOut = false;
  let lastWeight = 0;
  for (let i = 0; i < 12; i++) {
    rt.sync("wave_hi", "idle");
    const stepped = rt.step(0.08);
    const cur = rt.getState();
    if (cur?.fadingOut) {
      if (sawFadeOut) assert.ok(cur.weight <= lastWeight, "fadeout weight must stay monotonic");
      sawFadeOut = true;
      lastWeight = cur.weight;
    }
    void stepped;
  }
  assert.equal(sawFadeOut, true, "one-shot clip entered fadeout via sync()");
  assert.equal(rt.getState(), null, "one-shot clip faded out completely without restarting");

  // Re-trigger via clearing action then requesting wave_hi again.
  rt.sync("", "idle");
  await Promise.resolve();
  rt.sync("", "idle");
  rt.step(0.05);
  assert.equal(rt.getState().key, "idle");

  // Requesting a loading clip ("slow") must immediately stop prior clip ("idle").
  rt.sync("slow", "idle");
  assert.equal(rt.getState().fadingOut, true, "prior clip must fade out while next clip is loading");
  for (let i = 0; i < 6; i++) { rt.sync("slow", "idle"); rt.step(0.08); }
  assert.equal(rt.getState(), null, "prior clip finishes fading out while slow clip is still loading");
  if (resolveSlow) resolveSlow(null);

  // Requesting a failed clip ("broken") must also stop prior clip ("idle").
  rt.sync("", "idle");
  rt.step(0.05);
  assert.equal(rt.getState().key, "idle");
  rt.sync("broken", "idle");
  await Promise.resolve();
  assert.equal(rt.getState().fadingOut, true, "prior clip must fade out when target clip fails");
  rt.dispose();
});

test("vrm runtime fixes VRMA cached action loop leakage, async fetch race, and finished LoopOnce isClipOneShotActive", async () => {
  const { C } = loadVrmStack();
  const LoopOnce = 2200;
  const LoopRepeat = 2201;

  const actionsByClip = new Map();
  let lastAction = null;
  let mixerActions = [];

  class Vector3 {
    constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
    set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; }
    copy(v) { this.x = v.x; this.y = v.y; this.z = v.z; return this; }
    clone() { return new Vector3(this.x, this.y, this.z); }
    project() { return this; }
  }
  class Quaternion {
    constructor(x = 0, y = 0, z = 0, w = 1) { this.x = x; this.y = y; this.z = z; this.w = w; }
    set(x, y, z, w) { this.x = x; this.y = y; this.z = z; this.w = w; return this; }
    slerp() { return this; }
  }
  class Object3D {
    constructor() {
      this.position = new Vector3();
      this.rotation = { x: 0, y: 0, z: 0, order: "XYZ", set(x, y, z, o) { this.x = x; this.y = y; this.z = z; if (o) this.order = o; } };
      this.quaternion = new Quaternion();
      this.scale = new Vector3(1, 1, 1);
      this.children = [];
      this.visible = true;
    }
    add(...items) { this.children.push(...items); }
    remove(item) { this.children = this.children.filter(c => c !== item); }
    traverse(fn) { fn(this); this.children.forEach(c => c.traverse?.(fn)); }
    updateMatrixWorld() {}
    getWorldPosition(t) { return t.copy(this.position); }
  }
  class Box3 {
    constructor() { this.min = new Vector3(0, 0, 0); this.max = new Vector3(0, 1.6, 0); }
    isEmpty() { return false; }
    union() { return this; }
  }
  class AnimationMixer {
    constructor() { this._actions = []; }
    clipAction(clip) {
      if (actionsByClip.has(clip)) return actionsByClip.get(clip);
      const act = {
        _clip: clip,
        time: 0,
        loop: LoopRepeat,
        repetitions: Infinity,
        clampWhenFinished: false,
        paused: false,
        _playing: false,
        getClip() { return clip; },
        setLoop(mode, reps) { this.loop = mode; this.repetitions = reps; return this; },
        reset() { this.time = 0; this.paused = false; return this; },
        fadeIn() { return this; },
        fadeOut() { return this; },
        play() { this._playing = true; this.paused = false; return this; },
        stop() { this._playing = false; return this; },
        crossFadeTo() { return this; },
        isRunning() { return this._playing && !this.paused; }
      };
      actionsByClip.set(clip, act);
      this._actions.push(act);
      mixerActions.push(act);
      return act;
    }
    update(dt) {
      for (const act of this._actions) {
        if (!act._playing || act.paused) continue;
        act.time += dt;
        const dur = act._clip?.duration || 1;
        if (act.loop === LoopOnce && act.time >= dur) {
          act.time = dur;
          if (act.clampWhenFinished) act.paused = true;
          else act._playing = false;
        }
      }
    }
    stopAllAction() { for (const a of this._actions) a.stop(); }
  }
  class WebGLRenderer {
    constructor() { this.shadowMap = { enabled: false }; this.info = { render: { calls: 1, triangles: 100 } }; }
    setClearColor() {}
    setPixelRatio() {}
    setSize() {}
    setViewport() {}
    setScissor() {}
    setScissorTest() {}
    clear() {}
    render() {}
    dispose() {}
    forceContextLoss() {}
  }

  const bones = {
    hips: new Object3D(), spine: new Object3D(), chest: new Object3D(), head: new Object3D(),
    leftUpperArm: new Object3D(), leftLowerArm: new Object3D(), leftHand: new Object3D(),
    rightUpperArm: new Object3D(), rightLowerArm: new Object3D(), rightHand: new Object3D()
  };
  bones.chest.position.set(0, 1.15, 0);
  bones.head.position.set(0, 1.48, 0);
  const parsedClips = new Map();
  class GLTFLoader {
    register() {}
    async parseAsync(buf) {
      const tag = new TextDecoder().decode(new Uint8Array(buf));
      if (tag === "VRM") {
        return {
          scene: new Object3D(),
          userData: {
            vrm: {
              meta: { metaVersion: "1" },
              scene: new Object3D(),
              humanoid: { update() {}, getNormalizedBoneNode: n => bones[n] || null },
              expressionManager: { expressions: [], setValue() {}, update() {} },
              lookAt: { update() {} },
              update() {}
            }
          }
        };
      }
      return { userData: { vrmAnimations: [{ name: tag }] } };
    }
  }
  const fakeRuntime = {
    THREE: {
      LoopOnce, LoopRepeat, Vector3, Quaternion, Object3D, Scene: Object3D, Group: Object3D,
      PerspectiveCamera: class extends Object3D { constructor() { super(); this.fov = 26; this.aspect = 1; } lookAt() {} updateProjectionMatrix() {} },
      DirectionalLight: Object3D, HemisphereLight: Object3D, PointLight: Object3D,
      Box3, AnimationMixer, WebGLRenderer, SRGBColorSpace: 0, NoToneMapping: 0
    },
    GLTFLoader,
    VRMLoaderPlugin: class {},
    VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip(anim) {
      if (!parsedClips.has(anim.name)) parsedClips.set(anim.name, { name: anim.name, duration: 0.4 });
      return parsedClips.get(anim.name);
    }
  };

  let resolveSlowVrma = null;
  const enc = s => new TextEncoder().encode(s).buffer;
  C.vrmRuntimeLoader = async () => fakeRuntime;
  C.fetchPackAsset = async () => ({ buffer: enc("VRM") });
  C.fetchPackClip = (_pack, file) => {
    if (file === "clips/shared.vrma") return Promise.resolve({ buffer: enc("SHARED") });
    if (file === "clips/slow_race.vrma") return new Promise(res => { resolveSlowVrma = () => res({ buffer: enc("SLOW") }); });
    return Promise.reject(new Error("missing"));
  };

  const makeEl = () => ({
    className: "", hidden: false, textContent: "", width: 240, height: 280, dataset: {},
    style: { setProperty() {}, removeProperty() {} },
    classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } },
    setAttribute() {}, removeAttribute() {}, getAttribute() { return ""; },
    addEventListener() {}, removeEventListener() {}, append() {}, replaceChildren() {},
    getBoundingClientRect: () => ({ left: 0, top: 0, width: 240, height: 280 }),
    getContext: () => null,
    closest: () => null
  });
  const doc = {
    createElement: () => makeEl(),
    documentElement: { dataset: {}, getAttribute: () => "" },
    addEventListener() {}, removeEventListener() {}
  };
  const container = makeEl();
  container.ownerDocument = doc;

  const pack = {
    id: "vrm-test",
    renderer: "vrm",
    model: "model.vrm",
    sentinels: {
      idle: { kind: "vrma", file: "clips/shared.vrma", loop: true }
    },
    actionMap: {
      oneshot_act: { key: "oneshot_act", kind: "vrma", file: "clips/shared.vrma", loop: false },
      loop_act: { key: "loop_act", kind: "vrma", file: "clips/shared.vrma", loop: true },
      slow_race: { key: "slow_race", kind: "vrma", file: "clips/slow_race.vrma", loop: false }
    }
  };

  const rig = C.makeVrmRig(pack, {});
  await rig.mount(container, { width: 240, height: 280 });
  let simSec = 1.0;
  const tick = (viewObj, stepSec) => {
    simSec += stepSec;
    viewObj.render(simSec, { x: 0, y: 0 }, null, null);
  };

  // (a) Play oneshot_act (LoopOnce), verify isClipOneShotActive() === true while running and false once finished.
  const vOne = rig.view("stand", "oneshot_act", "idle", []);
  tick(vOne, 0.016);
  await new Promise(r => setTimeout(r, 10));
  tick(vOne, 0.05);
  assert.equal(rig.debugState().activeVrmaKey, "oneshot_act");
  lastAction = actionsByClip.get(parsedClips.get("SHARED"));
  assert.equal(lastAction.loop, LoopOnce);
  assert.equal(lastAction.clampWhenFinished, true);
  assert.equal(rig.isClipOneShotActive(), true, "LoopOnce VRMA active before duration");

  // Advance past 0.4s duration in bounded frames so LoopOnce clamps and pauses.
  for (let i = 0; i < 10; i++) tick(vOne, 0.05);
  assert.equal(rig.isClipOneShotActive(), false, "finished LoopOnce VRMA must clear isClipOneShotActive()");

  // Switch to loop_act reusing the SAME cached clip & AnimationAction -> must reset LoopRepeat & clampWhenFinished=false.
  const vLoop = rig.view("stand", "loop_act", "idle", []);
  tick(vLoop, 0.016);
  assert.equal(rig.debugState().activeVrmaKey, "loop_act");
  assert.equal(lastAction.loop, LoopRepeat, "reused cached VRMA action must reset to LoopRepeat");
  assert.equal(lastAction.clampWhenFinished, false, "reused cached VRMA action must reset clampWhenFinished");

  // (b) Async fetch race: request slow_race, then switch to loop_act before slow_race resolves.
  const vSlow = rig.view("stand", "slow_race", "idle", []);
  tick(vSlow, 0.016);
  assert.ok(typeof resolveSlowVrma === "function", "slow_race fetch started");
  const vLoop2 = rig.view("stand", "loop_act", "idle", []);
  tick(vLoop2, 0.016);
  assert.equal(rig.debugState().activeVrmaKey, "loop_act");

  resolveSlowVrma();
  await new Promise(r => setTimeout(r, 10));
  assert.equal(rig.debugState().activeVrmaKey, "loop_act", "late-resolving superseded VRMA must not hijack playback");

  rig.dispose();
});

test("vrmCoLeadProps calibration scale upper clamp matches backend 4.0 limit", () => {
  const { C } = loadVrmStack();
  const props = C.vrmCoLeadProps.createCoLeadProps({});
  props.setCalibration({ props: { laptop: { scale: 3.8 }, smartphone: { scale: 5.5 } } });
  const cal = props.getPropCalibration();
  assert.equal(cal.laptop.scale, 3.8, "scale 3.8 must not be clamped to 3.0");
  assert.equal(cal.smartphone.scale, 4.0, "scale > 4.0 must clamp at 4.0");
});

const clipV2TsEntry = pathToFileURL(path.join(__dirname, "../../frontend/src/companion-clip-v2.ts")).href;
const clipV2Schema = "ws-companion-clip/v2";
const clipV2Doc = (key, steps = [["bone", "head", 12, 0, 0]], extra = {}) =>
  JSON.stringify({ schema: clipV2Schema, key, dur: 1, fade: [0, 0], ...extra, steps });
const clipV1Doc = (key) => JSON.stringify({
  schema: "ws-companion-clip/v1",
  key,
  duration_s: 1.0,
  loop: false,
  keyframes: [{ t: 0, head: { yaw_deg: 0 } }, { t: 1.0, head: { yaw_deg: 10 } }]
});
const httpResp = (status, body = "") => ({ status, ok: status === 200, text: async () => body });
const flushMicrotasks = () => new Promise(resolve => setImmediate(resolve));

function loadClipV2Stack(globals = {}) {
  const warnings = [];
  const C = { clamp: (x, min, max) => Math.max(min, Math.min(max, x)) };
  const context = vm.createContext({
    window: { WsCompanion: C },
    AbortController,
    URLSearchParams,
    console: { ...console, warn: (...args) => warnings.push(args.join(" ")) },
    ...globals
  });
  for (const name of ["vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-clip", "clip-v2"]) {
    const file = path.join(__dirname, "assets", `dashboard-companion-${name}.js`);
    vm.runInContext(fs.readFileSync(file, "utf8"), context, { filename: file });
  }
  return { C, warnings };
}

test("clipV2.open preserves error category and status while keeping optional 404 v2->v1 fallback", async () => {
  const engine = await import(clipV2TsEntry);
  const pack = {
    id: "p-open",
    rev: "r1",
    manifest: { clips_v2: { actions: [{ key: "declared_missing" }] } }
  };

  // 1. Optional 404 on undeclared v2 falls back to v1 and succeeds.
  {
    const seen = [];
    const { C } = loadClipV2Stack({
      fetch: async url => {
        seen.push(url);
        if (url.includes("/clips-v2/")) return httpResp(404);
        if (url.includes("/clips/fallback.clip.json")) return httpResp(200, clipV1Doc("fallback"));
        return httpResp(404);
      }
    });
    const loaded = await C.clipV2.open(pack, "fallback", undefined, engine);
    assert.equal(loaded.document.schema, "ws-companion-clip/v1");
    assert.deepEqual(seen, [
      "/api/companion/packs/p-open/clips-v2/fallback.clip2.json?rev=r1",
      "/api/companion/packs/p-open/clips/fallback.clip.json?rev=r1"
    ]);
  }

  // 2. Optional 404 on both v2 and v1 rejects with status=404, category="permanent".
  {
    const { C } = loadClipV2Stack({ fetch: async () => httpResp(404) });
    await assert.rejects(
      C.clipV2.open(pack, "absent_both", undefined, engine),
      err => {
        assert.equal(err.status, 404);
        assert.equal(err.category, "permanent");
        return /missing local clip/.test(err.message);
      }
    );
  }

  // 3. Declared v2 clip returning 404 does not probe v1 and preserves status=404, category="permanent".
  {
    const seen = [];
    const { C } = loadClipV2Stack({
      fetch: async url => { seen.push(url); return httpResp(404); }
    });
    await assert.rejects(
      C.clipV2.open(pack, "declared_missing", undefined, engine),
      err => {
        assert.equal(err.status, 404);
        assert.equal(err.category, "permanent");
        return /Clip request failed \(404\)/.test(err.message);
      }
    );
    assert.equal(seen.length, 1);
  }

  // 4. Optional v2 404 followed by invalid v1 JSON must NOT be mislabeled status=404.
  {
    const { C } = loadClipV2Stack({
      fetch: async url => url.includes("/clips-v2/") ? httpResp(404) : httpResp(200, "{bad json")
    });
    await assert.rejects(
      C.clipV2.open(pack, "bad_v1", undefined, engine),
      err => {
        assert.equal(err.status, undefined);
        assert.equal(err.category, "permanent");
        return true;
      }
    );
  }

  // 5. Transient HTTP statuses (503, 429, 408) and network TypeError preserve category="transient".
  for (const status of [503, 429, 408]) {
    const { C } = loadClipV2Stack({ fetch: async () => httpResp(status) });
    await assert.rejects(
      C.clipV2.open(pack, "declared_missing", undefined, engine),
      err => {
        assert.equal(err.status, status);
        assert.equal(err.category, "transient");
        return true;
      }
    );
  }
  {
    const { C } = loadClipV2Stack({ fetch: async () => { throw new TypeError("network down"); } });
    await assert.rejects(
      C.clipV2.open(pack, "declared_missing", undefined, engine),
      err => {
        assert.equal(err.status, undefined);
        assert.equal(err.category, "transient");
        return true;
      }
    );
  }

  // 6. Non-transient 4xx (e.g. 400, 409) preserves status and category="permanent".
  for (const status of [400, 409]) {
    const { C } = loadClipV2Stack({ fetch: async () => httpResp(status) });
    await assert.rejects(
      C.clipV2.open(pack, "declared_missing", undefined, engine),
      err => {
        assert.equal(err.status, status);
        assert.equal(err.category, "permanent");
        return true;
      }
    );
  }

  // 7. Aborted requests preserve category="aborted".
  {
    const ac = new AbortController();
    const { C } = loadClipV2Stack({
      fetch: async () => {
        ac.abort();
        const err = new Error("Aborted");
        err.name = "AbortError";
        throw err;
      }
    });
    await assert.rejects(
      C.clipV2.open(pack, "declared_missing", ac.signal, engine),
      err => err.category === "aborted"
    );
  }
});

test("clipV2.createRuntime enforces demand-only exponential backoff (1/2/4/8/16/30s), dirty on success, stale async guards, and warning rate limits", async () => {
  const engine = await import(clipV2TsEntry);
  let nowMs = 1000;
  let mode = "503";
  const fetchCalls = [];
  const { C, warnings } = loadClipV2Stack({
    performance: { now: () => nowMs },
    fetch: async url => {
      fetchCalls.push({ url, t: nowMs });
      if (url.includes("perm404")) return httpResp(404);
      if (mode === "200") return httpResp(200, clipV2Doc("wave"));
      return httpResp(503);
    }
  });
  C.loadClipEngine = async () => engine;

  const pack = {
    id: "p-backoff",
    rev: "r1",
    manifest: { clips_v2: { actions: [{ key: "perm404" }] } }
  };
  const ac = new AbortController();
  const rt = C.clipV2.createRuntime(pack, ac.signal);
  await rt.warm();

  // Permanent 404 is never retried across advancing time and warns once.
  rt.setMixerState({ base: { clip: "perm404" } });
  await flushMicrotasks();
  assert.equal(fetchCalls.length, 1);
  assert.equal(warnings.length, 1);
  nowMs += 60000;
  rt.sync("", "");
  rt.frame(0.016, { anchor() {} });
  await flushMicrotasks();
  assert.equal(fetchCalls.length, 1, "permanent 404 must not retry");
  assert.equal(warnings.length, 1);

  // Transient 503 uses demand-only exponential backoff: 1, 2, 4, 8, 16, 30s cap, and NEVER sets cached.failed=true.
  const trackedDownloads = [];
  const origMapSet = Map.prototype.set;
  const CtxMap = class extends Map {
    set(k, v) {
      if (typeof k === "string" && k.includes("std:motion/wave") && v && Object.hasOwn(v, "failures")) {
        trackedDownloads.push(v);
      }
      return origMapSet.call(this, k, v);
    }
  };
  const { C: CTransient, warnings: wTransient } = loadClipV2Stack({
    Map: CtxMap,
    performance: { now: () => nowMs },
    fetch: async () => (mode === "200" ? httpResp(200, clipV2Doc("wave")) : httpResp(503))
  });
  CTransient.loadClipEngine = async () => engine;
  const rtTransient = CTransient.clipV2.createRuntime(pack, ac.signal);
  await rtTransient.warm();

  fetchCalls.length = 0;
  nowMs = 10000;
  mode = "503";
  rtTransient.setMixerState({ base: { clip: "std:motion/wave" } });
  await flushMicrotasks();
  assert.equal(wTransient.length, 1);
  assert.equal(trackedDownloads.length, 1);
  assert.equal(trackedDownloads[0].transient, true);
  assert.equal(trackedDownloads[0].failed, false, "transient failure must NOT set cached.failed=true");
  assert.equal(trackedDownloads[0].status, 503);
  assert.equal(trackedDownloads[0].category, "transient");

  // Also test legacy/sentinel path stays non-stuck AND preserves retained playing base clip during cooldown.
  rtTransient.setMixerState(null);
  assert.equal(rtTransient.sync("wave", "", undefined, 1, false)?.clipEntry?.ref, "std:motion/wave");
  assert.equal(rtTransient.isOneShotActive(), false, "transient cooldown must not leave pending oneShot active");
  rtTransient.dispose();

  // Retained playing clip stays alive during transient cooldown, and sync()-only advances demand retry.
  let waveMode = "503";
  let waveFetches = 0;
  let idleMode = "200";
  const { C: CRetain } = loadClipV2Stack({
    performance: { now: () => nowMs },
    fetch: async url => {
      if (url.includes("/idle.clip2.json") && idleMode === "200") {
        return httpResp(200, clipV2Doc("idle", undefined, { loop: true }));
      }
      if (url.includes("/wave.clip2.json")) {
        waveFetches++;
        return waveMode === "200" ? httpResp(200, clipV2Doc("wave")) : httpResp(503);
      }
      return httpResp(404);
    }
  });
  CRetain.loadClipEngine = async () => engine;
  const rtRetain = CRetain.clipV2.createRuntime(pack, ac.signal);
  await rtRetain.warm();
  nowMs = 5000;
  rtRetain.sync("", "idle");
  await flushMicrotasks();
  rtRetain.sync("", "idle");
  assert.equal(rtRetain.frame(0.05, { anchor() {} }).length, 1);
  assert.equal(rtRetain.getState()?.key, "idle");

  // Switch to transient-failing one-shot "wave": retained "idle" must NOT be stopped during 503 cooldown.
  rtRetain.sync("wave", "idle", undefined, 2, false);
  await flushMicrotasks();
  assert.equal(waveFetches, 1);
  nowMs = 5500; // within 1000ms cooldown
  rtRetain.sync("wave", "idle", undefined, 2, false);
  assert.equal(waveFetches, 1);
  assert.equal(rtRetain.isOneShotActive(), false, "cooldown must clear pending flag");
  assert.equal(rtRetain.frame(0.05, { anchor() {} }).length, 1, "retained base clip must keep playing during cooldown");
  assert.equal(rtRetain.getState()?.key, "idle");

  // sync()-only demand retry on script mixerState + retry success dirty flag (without calling frame()).
  rtRetain.setMixerState({ base: { clip: "std:motion/wave" } });
  nowMs = 5999;
  rtRetain.sync("", "");
  await flushMicrotasks();
  assert.equal(waveFetches, 1, "sync before nextRetryAt must stay in cooldown");
  waveMode = "200";
  nowMs = 6000;
  rtRetain.sync("", "");
  await flushMicrotasks();
  assert.equal(waveFetches, 2, "sync() at nextRetryAt must trigger demand retry even without frame()");
  rtRetain.sync("", "");
  assert.ok(rtRetain.frame(0.05, { anchor() {} }).length >= 1);
  assert.equal(rtRetain.frame(0.2, { anchor() {} }).length, 1, "crossfade completes onto recovered wave clip");
  assert.equal(rtRetain.getState()?.key, "wave");
  rtRetain.dispose();

  fetchCalls.length = 0;
  warnings.length = 0;
  nowMs = 10000;
  mode = "503";
  rt.setMixerState({ base: { clip: "std:motion/wave" } });
  await flushMicrotasks();
  assert.equal(fetchCalls.length, 1); // attempt 1 at 10000 -> fails, nextRetryAt = 11000
  assert.equal(warnings.length, 1);

  // Before 1000ms elapsed: demand calls do NOT fetch (no timers, no storm).
  nowMs = 10999;
  rt.sync("", "");
  rt.frame(0.016, { anchor() {} });
  await flushMicrotasks();
  assert.equal(fetchCalls.length, 1);

  const expectedSteps = [1000, 2000, 4000, 8000, 16000, 30000];
  let expectedT = 10000;
  for (let i = 0; i < expectedSteps.length; i++) {
    expectedT += expectedSteps[i];
    nowMs = expectedT - 1;
    rt.frame(0.016, { anchor() {} });
    await flushMicrotasks();
    assert.equal(fetchCalls.length, i + 1, `must not retry before +${expectedSteps[i]}ms`);

    nowMs = expectedT;
    if (i === expectedSteps.length - 1) mode = "200";
    rt.frame(0.016, { anchor() {} });
    await flushMicrotasks();
    assert.equal(fetchCalls.length, i + 2, `must retry on demand at +${expectedSteps[i]}ms`);
  }

  // On success after backoff, scriptStateDirty triggers re-sync and playback activates cleanly.
  const syncRes = rt.sync("", "");
  assert.equal(syncRes?.clipEntry?.ref, "std:motion/wave");
  assert.equal(rt.frame(0.05, { anchor() {} }).length, 1);
  assert.equal(rt.getState()?.key, "wave");
  // Warnings over the first 1s+2s (<5s) were rate-limited, while later >=5s retries warned again.
  assert.ok(warnings.length >= 2 && warnings.length < expectedSteps.length, `expected rate-limited warnings, got ${warnings.length}`);

  // Initial load success must NOT mark scriptStateDirty (no redundant mixer.setState after preload).
  const initialEngineStates = [];
  const spyEngine = {
    ...engine,
    createLayeredClipMixer(resolveProgram, opts) {
      const inner = engine.createLayeredClipMixer(resolveProgram, opts);
      return {
        ...inner,
        setState(state, stOpts) {
          initialEngineStates.push(state);
          return inner.setState(state, stOpts);
        }
      };
    }
  };
  const { C: CInit } = loadClipV2Stack({
    performance: { now: () => nowMs },
    fetch: async () => httpResp(200, clipV2Doc("wave"))
  });
  CInit.loadClipEngine = async () => spyEngine;
  const rtInit = CInit.clipV2.createRuntime(pack, ac.signal);
  await rtInit.warm();
  rtInit.setMixerState({ base: { clip: "std:motion/wave" } });
  await flushMicrotasks();
  assert.equal(initialEngineStates.length, 1);
  rtInit.sync("", "", undefined, 1, false);
  rtInit.frame(0.05, { anchor() {} });
  assert.equal(initialEngineStates.length, 1, "initial preload settle must not trigger redundant mixer.setState");
  rtInit.dispose();

  // Stale revision guard: response/rejection from old rev after pack.rev changes is ignored.
  let settleRev1;
  const { C: C2, warnings: w2 } = loadClipV2Stack({
    performance: { now: () => nowMs },
    fetch: () => new Promise(res => { settleRev1 = res; })
  });
  C2.loadClipEngine = async () => engine;
  const mutablePack = {
    id: "p-stale",
    rev: "r1",
    sentinels: { idle: { key: "idle", kind: "clip-v2" } },
    manifest: { clips_v2: { sentinels: { idle: {} } } }
  };
  const rt2 = C2.clipV2.createRuntime(mutablePack);
  await rt2.warm();
  let durationUpdates = 0;
  rt2.sync("", "idle", () => { durationUpdates++; }, 1, false);
  mutablePack.rev = "r2";
  settleRev1(httpResp(503));
  await flushMicrotasks();
  assert.equal(w2.length, 0, "stale rev failure must not warn or poison cache");
  assert.equal(durationUpdates, 0);

  // Dispose stale guard: late rejection after dispose() does not warn or mutate state.
  let rejectLate;
  const { C: C3, warnings: w3 } = loadClipV2Stack({
    performance: { now: () => nowMs },
    fetch: () => new Promise((_res, rej) => { rejectLate = rej; })
  });
  C3.loadClipEngine = async () => engine;
  const rt3 = C3.clipV2.createRuntime({ id: "p-disp", rev: "r1" });
  await rt3.warm();
  rt3.setMixerState({ base: { clip: "std:motion/wave" } });
  rt3.dispose();
  rejectLate(new TypeError("late fail"));
  await flushMicrotasks();
  assert.equal(w3.length, 0, "disposed runtime must suppress late async errors/warnings");

  rt.dispose();
  rt2.dispose();
});

test("renderClip cleans up on throw even when onClipError throws, latches mixer fault until rev/sig/manual retry, and rate-limits warnings 5s", async () => {
  const engine = await import(clipV2TsEntry);
  let nowMs = 1000;
  const files = {
    "/api/companion/clips-v2/std/motion/wave.clip2.json": clipV2Doc("wave"),
    "/api/companion/clips-v2/std/motion/cheer.clip2.json": clipV2Doc("cheer")
  };
  const { C, context, warnings } = loadVrmStack({
    performance: { now: () => nowMs },
    fetch: async url => (Object.hasOwn(files, url) ? httpResp(200, files[url]) : httpResp(404))
  });
  for (const name of ["vrm-clip", "clip-v2"]) {
    const file = path.join(__dirname, "assets", `dashboard-companion-${name}.js`);
    vm.runInContext(fs.readFileSync(file, "utf8"), context, { filename: file });
  }
  C.loadClipEngine = async () => engine;

  class Vector3 {
    constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
    set(x, y, z) { this.x = x; this.y = y; this.z = z; return this; }
    copy(v) { this.x = v.x; this.y = v.y; this.z = v.z; return this; }
    clone() { return new Vector3(this.x, this.y, this.z); }
  }
  class Quaternion {
    constructor(x = 0, y = 0, z = 0, w = 1) { this.x = x; this.y = y; this.z = z; this.w = w; }
    set(x, y, z, w) { this.x = x; this.y = y; this.z = z; this.w = w; return this; }
    copy(q) { this.x = q.x; this.y = q.y; this.z = q.z; this.w = q.w; return this; }
    normalize() { return this; }
    lengthSq() { return 1; }
  }
  class Euler {
    constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
    setFromQuaternion() { return this; }
  }
  class Object3D {
    constructor() {
      this.position = new Vector3();
      this.rotation = { x: 0, y: 0, z: 0, order: "XYZ", set(x, y, z, o) { this.x = x; this.y = y; this.z = z; if (o) this.order = o; } };
      this.quaternion = new Quaternion();
      this.scale = new Vector3(1, 1, 1);
      this.children = [];
    }
    add(...items) { this.children.push(...items); }
    remove(item) { this.children = this.children.filter(c => c !== item); }
    traverse(fn) { fn(this); this.children.forEach(c => c.traverse?.(fn)); }
    updateMatrixWorld() {}
    getWorldPosition(t) { return t.copy(this.position); }
  }
  const bones = new Map();
  for (const [name, y] of [["hips", 0.9], ["spine", 1], ["chest", 1.15], ["upperChest", 1.24], ["neck", 1.38], ["head", 1.48],
    ["jaw", 1.42], ["leftEye", 1.49], ["rightEye", 1.49], ["leftUpperLeg", 0.8],
    ["leftUpperArm", 1.3], ["leftLowerArm", 1.1], ["leftHand", 0.9], ["rightUpperArm", 1.3], ["rightLowerArm", 1.1], ["rightHand", 0.9]]) {
    const b = new Object3D();
    b.position.set(0, y, 0);
    bones.set(name, b);
  }
  bones.get("hips").position.set(0.05, 0.9, -0.02);
  bones.get("hips").quaternion.set(0, 0.1, 0, 0.995);
  bones.get("jaw").quaternion.set(0.02, 0, 0, 0.9998);
  bones.get("leftEye").quaternion.set(0, 0.03, 0, 0.9995);
  bones.get("rightEye").quaternion.set(0, -0.03, 0, 0.9995);
  bones.get("leftUpperLeg").quaternion.set(0.04, 0, 0, 0.9992);
  const fakeLookTarget = { name: "stale-look-target" };
  let lastVrm = null;
  const fakeRuntime = {
    THREE: {
      Vector3, Quaternion, Euler, Object3D, Scene: Object3D,
      PerspectiveCamera: class extends Object3D { constructor() { super(); } lookAt() {} updateProjectionMatrix() {} },
      DirectionalLight: Object3D, HemisphereLight: Object3D,
      Box3: class { constructor() { this.min = new Vector3(); this.max = new Vector3(0, 1.5, 0); } isEmpty() { return false; } union() { return this; } },
      AnimationMixer: class { update() {} stopAllAction() {} },
      WebGLRenderer: class {
        constructor() { this.shadowMap = {}; this.info = { render: { calls: 1, triangles: 1 } }; }
        setClearColor() {} setPixelRatio() {} setSize() {} setViewport() {} setScissor() {} setScissorTest() {} clear() {} render() {} dispose() {} forceContextLoss() {}
      },
      SRGBColorSpace: 0, NoToneMapping: 0
    },
    GLTFLoader: class {
      register() {}
      async parseAsync() {
        lastVrm = {
          meta: { metaVersion: "1" },
          scene: new Object3D(),
          humanoid: {
            humanBones: Object.fromEntries(Array.from(bones.keys(), k => [k, {}])),
            update() {},
            getNormalizedBoneNode: n => bones.get(n) || null
          },
          expressionManager: {
            presetExpressionMap: { neutral: {}, blink: {}, relaxed: {}, angry: {}, sad: {}, happy: {}, surprised: {} },
            customExpressionMap: {},
            expressions: [{ expressionName: "neutral" }, { expressionName: "blink" }, { expressionName: "happy" }],
            setValue() {},
            update() {}
          },
          lookAt: { target: null, autoUpdate: true, update() {} },
          update() {}
        };
        return { scene: lastVrm.scene, userData: { vrm: lastVrm } };
      }
    },
    VRMLoaderPlugin: class {},
    VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} }
  };
  C.vrmExprInternals.loadVrmRuntime = async () => fakeRuntime;
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-vrm.js"), "utf8"), context, { filename: "dashboard-companion-vrm.js" });
  C.fetchPackAsset = async () => ({ buffer: new ArrayBuffer(8), rev: "r1" });

  let rigCreatedCount = 0;
  let rigDisposedCount = 0;
  let frameEvalCount = 0;
  let shouldThrow = true;
  let activeRigInstance = null;
  let clipReflexObserved = null;
  C.createClipRig = (_eng, rigOpts) => {
    rigCreatedCount++;
    const rigObj = {
      frame(evaluate) {
        frameEvalCount++;
        evaluate({ anchor() {} });
        rigOpts.expressions(new Map([["happy", 0.9]]), new Map([["blink", "off"], ["saccade", "off"]]));
        bones.get("hips").position.set(1.2, 0.4, 2.3);
        bones.get("hips").quaternion.set(0.5, 0.5, 0, 0.707);
        bones.get("jaw").quaternion.set(0.4, 0, 0, 0.916);
        bones.get("leftEye").quaternion.set(0.2, 0.3, 0, 0.932);
        bones.get("rightEye").quaternion.set(-0.2, 0.3, 0, 0.932);
        bones.get("leftUpperLeg").quaternion.set(0.6, 0, 0, 0.8);
        lastVrm.lookAt.target = fakeLookTarget;
        lastVrm.lookAt.autoUpdate = false;
        if (shouldThrow) throw new Error("clip rig eval boom");
      },
      dispose() {
        rigDisposedCount++;
        if (activeRigInstance === rigObj) activeRigInstance = null;
      }
    };
    activeRigInstance = rigObj;
    return rigObj;
  };

  const makeEl = () => ({
    className: "", hidden: false, textContent: "", width: 240, height: 280, dataset: {},
    style: { setProperty() {}, removeProperty() {} },
    classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } },
    setAttribute() {}, removeAttribute() {}, getAttribute() { return ""; },
    addEventListener() {}, removeEventListener() {}, append() {}, replaceChildren() {},
    getBoundingClientRect: () => ({ left: 0, top: 0, width: 240, height: 280 }),
    getContext: () => null, closest: () => null
  });
  const doc = {
    hidden: false,
    createElement: () => makeEl(),
    documentElement: { dataset: {}, getAttribute: () => "" },
    addEventListener() {}, removeEventListener() {}
  };
  const container = makeEl();
  container.ownerDocument = doc;

  const pack = { id: "p-fault", rev: "r1", modelFile: "a.vrm", manifest: {} };
  const clipErrors = [];
  const rig = C.makeVrmRig(pack, {
    onClipError: err => {
      clipErrors.push(err.message);
      throw new Error("onClipError callback exploded");
    }
  });
  // Spy on exprCtrl reflexes by wrapping update on VrmExpressionController prototype in context.
  const origSetReflex = context.window.WsCompanion.VrmExpressionController.prototype.setClipReflexes;
  context.window.WsCompanion.VrmExpressionController.prototype.setClipReflexes = function (r) {
    clipReflexObserved = r;
    return origSetReflex.call(this, r);
  };

  shouldThrow = false;
  await rig.mount(container, { width: 240, height: 280 });
  shouldThrow = true;

  rig.setMixerState({ base: { clip: "std:motion/wave" } });
  await flushMicrotasks();

  // Frame 1: clipRig.frame throws AND onClipError throws -> render() must not throw and must clean up everything.
  const view = rig.view("stand", null, "idle", []);
  view.render(1.0, { x: 0, y: 0 }, null, {});
  assert.equal(clipErrors.length, 1);
  assert.equal(rigDisposedCount, 1, "clipRig.dispose() must run even when onClipError throws");
  assert.equal(activeRigInstance, null, "clipRig reference must be nulled");
  assert.equal(rig.debugState().activeClip, null, "clipRt.stop(true) must clear active clip");
  assert.notEqual(lastVrm.lookAt.target, fakeLookTarget, "lookAt.target must be restored to rig lookTarget");
  assert.equal(lastVrm.lookAt.autoUpdate, true, "lookAt.autoUpdate must be restored");
  assert.equal(clipReflexObserved, null, "clip reflexes must be cleaned up");
  assert.deepEqual([bones.get("hips").position.x, bones.get("hips").position.y, bones.get("hips").position.z], [0.05, 0.9, -0.02], "hips.position must restore neutral baseline");
  assert.deepEqual([bones.get("hips").quaternion.x, bones.get("hips").quaternion.y, bones.get("hips").quaternion.z, bones.get("hips").quaternion.w], [0, 0.1, 0, 0.995]);
  assert.deepEqual([bones.get("jaw").quaternion.x, bones.get("jaw").quaternion.y, bones.get("jaw").quaternion.z, bones.get("jaw").quaternion.w], [0.02, 0, 0, 0.9998]);
  assert.deepEqual([bones.get("leftEye").quaternion.x, bones.get("leftEye").quaternion.y, bones.get("leftEye").quaternion.z, bones.get("leftEye").quaternion.w], [0, 0.03, 0, 0.9995]);
  assert.deepEqual([bones.get("rightEye").quaternion.x, bones.get("rightEye").quaternion.y, bones.get("rightEye").quaternion.z, bones.get("rightEye").quaternion.w], [0, -0.03, 0, 0.9995]);
  assert.deepEqual([bones.get("leftUpperLeg").quaternion.x, bones.get("leftUpperLeg").quaternion.y, bones.get("leftUpperLeg").quaternion.z, bones.get("leftUpperLeg").quaternion.w], [0.04, 0, 0, 0.9992]);
  assert.ok(rig.debugState().mixerFault, "mixerFault latch must be retained");
  const evalCountAfterFault = frameEvalCount;
  const warnCountAfterFault = warnings.filter(w => w.includes("clip rig eval boom")).length;
  assert.equal(warnCountAfterFault, 1);

  // Subsequent frames with identical mixerState stay latched and do not re-enter clipRig.frame.
  rig.setMixerState({ base: { clip: "std:motion/wave" } });
  view.render(1.02, { x: 0, y: 0 }, null, {});
  view.render(1.04, { x: 0, y: 0 }, null, {});
  assert.equal(frameEvalCount, evalCountAfterFault, "latched fault must prevent re-entering clipRig.frame");
  assert.equal(clipErrors.length, 1);
  assert.equal(warnings.filter(w => w.includes("clip rig eval boom")).length, 1);

  // Manual retry within 5s clears the latch, re-evaluates, and suppresses duplicate warning via 5s fingerprint cooldown.
  nowMs = 3000;
  assert.equal(rig.retryClipMixer(), true);
  assert.equal(rig.retryClipMixer(), false);
  view.render(1.06, { x: 0, y: 0 }, null, {});
  assert.equal(frameEvalCount, evalCountAfterFault + 1);
  assert.equal(clipErrors.length, 2);
  assert.equal(warnings.filter(w => w.includes("clip rig eval boom")).length, 1, "same fault within 5s must be rate-limited");

  // Manual retry after >= 5s warns again and includes the suppressed count.
  nowMs = 6500;
  assert.equal(rig.retryClipMixer(), true);
  view.render(1.08, { x: 0, y: 0 }, null, {});
  assert.equal(clipErrors.length, 3);
  const boomWarnings = warnings.filter(w => w.includes("clip rig eval boom"));
  assert.equal(boomWarnings.length, 2, "same fault after 5s must warn again");
  assert.match(boomWarnings[1], /1 suppressed/, "warning after cooldown must include suppressed count");

  // Changing clip signature clears the latch and allows recovery.
  shouldThrow = false;
  rig.setMixerState({ base: { clip: "std:motion/cheer" } });
  await flushMicrotasks();
  assert.equal(rig.debugState().mixerFault, null, "signature change must clear mixerFault latch");
  view.render(1.10, { x: 0, y: 0 }, null, {});
  assert.equal(frameEvalCount, evalCountAfterFault + 3);
  assert.equal(rig.debugState().mixerFault, null);

  // Latch again, then verify pack revision change clears the latch.
  shouldThrow = true;
  view.render(1.12, { x: 0, y: 0 }, null, {});
  assert.ok(rig.debugState().mixerFault);
  shouldThrow = false;
  pack.rev = "r2";
  const evalBeforeRev = frameEvalCount;
  view.render(1.14, { x: 0, y: 0 }, null, {});
  assert.equal(frameEvalCount, evalBeforeRev + 1, "revision change must clear mixerFault latch");
  assert.equal(rig.debugState().mixerFault, null);

  rig.dispose();

  // Verify latch blocks setMixerState and clipRt.sync BEFORE renderClip, and reflex/spawns/fade changes clear it.
  const origClipCreate = C.clipV2.createRuntime;
  const spiedRtCalls = { setMixerState: 0, sync: 0 };
  C.clipV2.createRuntime = (...args) => {
    const inner = origClipCreate(...args);
    return {
      ...inner,
      setMixerState(st) { spiedRtCalls.setMixerState++; return inner.setMixerState(st); },
      sync(...a) { spiedRtCalls.sync++; return inner.sync(...a); }
    };
  };
  pack.rev = "r1";
  const rigSpied = C.makeVrmRig(pack, { onClipError: () => {} });
  shouldThrow = false;
  await rigSpied.mount(container, { width: 240, height: 280 });
  shouldThrow = true;
  rigSpied.setMixerState({ base: { clip: "std:motion/wave" } });
  await flushMicrotasks();
  const spiedView = rigSpied.view("stand", null, "idle", []);
  spiedView.render(2.0, { x: 0, y: 0 }, null, {});
  assert.ok(rigSpied.debugState().mixerFault);
  const setCallsAtFault = spiedRtCalls.setMixerState;
  const syncCallsAtFault = spiedRtCalls.sync;
  rigSpied.setMixerState({ base: { clip: "std:motion/wave" } });
  spiedView.render(2.02, { x: 0, y: 0 }, null, {});
  assert.equal(spiedRtCalls.setMixerState, setCallsAtFault, "latch must block identical setMixerState before render");
  assert.equal(spiedRtCalls.sync, syncCallsAtFault, "latch must block clipRt.sync before renderClip");
  shouldThrow = false;
  let sigProbeReads = 0;
  const probedReflex = {};
  Object.defineProperty(probedReflex, "probe", { enumerable: true, get() { sigProbeReads++; return "ok"; } });
  rigSpied.setMixerState({ base: { clip: "std:motion/wave", fadeInMs: 120 }, reflex: probedReflex, spawns: [{ id: "spark", seq: 1 }] });
  assert.equal(rigSpied.debugState().mixerFault, null, "reflex/spawns/fade change must clear fault latch");
  assert.equal(spiedRtCalls.setMixerState, setCallsAtFault + 1, "cleared latch must forward new mixerState");
  const readsAtSync = sigProbeReads;
  for (let i = 0; i < 5; i++) {
    spiedView.render(2.04 + i * 0.02, { x: 0, y: 0 }, null, {});
  }
  assert.equal(sigProbeReads, readsAtSync, "healthy renderClip frames must not compute fault signature");
  shouldThrow = true;
  spiedView.render(2.20, { x: 0, y: 0 }, null, {});
  assert.ok(rigSpied.debugState().mixerFault);
  assert.equal(sigProbeReads, readsAtSync + 1, "fault signature must be computed only in catch");
  rigSpied.dispose();
  C.clipV2.createRuntime = origClipCreate;
});
