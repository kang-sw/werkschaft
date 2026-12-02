const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function loadMotionModules() {
  const win = { WsCompanion: {} };
  const ctx = vm.createContext({
    window: win,
    Math,
    Number,
    Object,
    Array,
    Set,
    Map,
    Infinity,
    NaN,
    performance: { now: () => 1000 }
  });
  ctx.globalThis = ctx;
  for (const name of ["vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead-state", "vrm-colead-frame", "vrm-colead"]) {
    const src = fs.readFileSync(path.join(__dirname, "assets", `dashboard-companion-${name}.js`), "utf8");
    vm.runInContext(src, ctx, { filename: `dashboard-companion-${name}.js` });
  }
  return win.WsCompanion;
}

test("Phase 3: phase accumulator stays continuous across abrupt cadence shifts", () => {
  const C = loadMotionModules();
  const clock = C.vrmMotion.createPhaseClock();
  const dt = 1 / 60;
  let prevBreath = 0;
  let prevType = 0;

  // Step at calm cadence for 2 seconds, then abruptly triple cadence and verify
  // zero backward jump or discontinuous spike on the transition frame.
  for (let i = 0; i < 120; i++) {
    const p = clock.step(dt, { breath: 1.4, typing: 5.5 });
    assert.ok(p.breath > prevBreath, "breath phase must increase monotonically");
    assert.ok(p.typing > prevType, "typing phase must increase monotonically");
    prevBreath = p.breath;
    prevType = p.typing;
  }

  const shifted = clock.step(dt, { breath: 4.2, typing: 16.5 });
  const dBreath = shifted.breath - prevBreath;
  const dType = shifted.typing - prevType;
  assert.ok(Math.abs(dBreath - dt * 4.2) < 1e-9, `breath delta ${dBreath} must equal dt * newFreq`);
  assert.ok(Math.abs(dType - dt * 16.5) < 1e-9, `typing delta ${dType} must equal dt * newFreq`);
  assert.ok(Math.abs(Math.sin(shifted.breath) - Math.sin(prevBreath)) < 0.1,
    "sin(phase) must remain continuous across frequency change (unlike raw sin(t*freq))");
});

test("Phase 3: critically damped spring converges monotonically without overshoot", () => {
  const C = loadMotionModules();
  const { createSpring, stepSpring, createSpringSet } = C.vrmMotion;

  const s = createSpring(0);
  let prev = 0;
  for (let i = 0; i < 90; i++) {
    const v = stepSpring(s, 1.0, 14, 1 / 60);
    assert.ok(Number.isFinite(v), "spring output must stay finite");
    assert.ok(v >= prev - 1e-9, `critically damped spring must not oscillate backwards (${v} < ${prev})`);
    assert.ok(v <= 1.0 + 1e-6, `critically damped spring must not overshoot target (${v})`);
    prev = v;
  }
  assert.ok(Math.abs(s.x - 1.0) < 0.002, `spring should converge to 1.0 (got ${s.x})`);

  // Multi-channel spring set supports snap + smooth tracking.
  const set = createSpringSet(["yaw", "pitch", "roll"]);
  set.snap({ yaw: 0.2, pitch: -0.1, roll: 0.05 });
  assert.equal(set.values.yaw, 0.2);
  for (let i = 0; i < 80; i++) set.step({ yaw: 0, pitch: 0, roll: 0 }, 16, 1 / 60);
  assert.ok(Math.abs(set.values.yaw) < 0.002 && Math.abs(set.values.pitch) < 0.002);
});

test("Phase 3: eye micro-saccades stay bounded and blink produces single and double blinks", () => {
  const C = loadMotionModules();
  const eye = C.vrmMotion.createEyeBehavior(3);

  let maxAbsYaw = 0;
  let maxAbsPitch = 0;
  let peakBlink = 0;
  let saccadeMoves = 0;
  let prevYaw = 0;
  for (let i = 0; i < 60 * 65; i++) {
    const out = eye.step(1 / 60, { focus: 0.5, energy: 0.65, stress: 0.2, sleepy: false });
    assert.ok(Number.isFinite(out.saccadeYaw) && Number.isFinite(out.saccadePitch));
    assert.ok(out.blink >= 0 && out.blink <= 1, `blink ${out.blink} out of [0,1]`);
    maxAbsYaw = Math.max(maxAbsYaw, Math.abs(out.saccadeYaw));
    maxAbsPitch = Math.max(maxAbsPitch, Math.abs(out.saccadePitch));
    peakBlink = Math.max(peakBlink, out.blink);
    if (Math.abs(out.saccadeYaw - prevYaw) > 0.0005) saccadeMoves++;
    prevYaw = out.saccadeYaw;
  }
  assert.ok(maxAbsYaw > 0.004 && maxAbsYaw < 0.07, `saccadeYaw amplitude ${maxAbsYaw} should be subtle`);
  assert.ok(maxAbsPitch > 0.002 && maxAbsPitch < 0.05, `saccadePitch amplitude ${maxAbsPitch} should be subtle`);
  assert.ok(saccadeMoves > 20, "eye should perform periodic micro-saccades");
  assert.ok(peakBlink > 0.95, `blink should reach full closure (peak ${peakBlink})`);
  assert.ok(eye.state.blinkCount >= 10, `expected >=10 blinks in 65s (got ${eye.state.blinkCount})`);
  assert.ok(eye.state.doubleBlinkCount >= 1, `expected natural double-blink occurrence (got ${eye.state.doubleBlinkCount})`);
});

test("Phase 3: Soul 5-axis mood bridge maps energy, focus, rapport, stress, empathy cleanly", () => {
  const C = loadMotionModules();
  const { deriveMoodProfile } = C.vrmMotion;

  const sleepy = deriveMoodProfile({ energy: 0.2, focus: 0.4, rapport: 0.5, stress: 0.1, empathy: 0.4 });
  assert.equal(sleepy.mood.label, "sleepy");
  assert.equal(sleepy.drowsy, true);
  assert.ok(sleepy.drowsyWeight > 0.35, `energy<=0.35 must raise drowsyWeight (got ${sleepy.drowsyWeight})`);
  assert.ok(sleepy.cadenceScale < 0.85, `low energy slows cadence (got ${sleepy.cadenceScale})`);

  const focused = deriveMoodProfile({ energy: 0.72, focus: 0.92, rapport: 0.55, stress: 0.25, empathy: 0.45 });
  assert.equal(focused.mood.label, "deep-focus");
  assert.equal(focused.drowsyWeight, 0, "energy > 0.35 must keep drowsyWeight at 0");
  assert.ok(focused.gazeHoldScale > 1.15, "high focus extends gaze hold");
  assert.ok(focused.scanSteadiness < 0.8, "high focus steadies reading scan");

  const warm = deriveMoodProfile({ energy: 0.85, focus: 0.55, rapport: 0.95, stress: 0.1, empathy: 0.7 });
  assert.equal(warm.mood.label, "upbeat-warm");
  assert.ok(warm.glanceFreqScale > 1.2, "high rapport raises glance-up frequency");
  assert.ok(warm.smileBias > 0.15 && warm.smileBias <= 0.25, `smileBias ${warm.smileBias} must be warm and <= 0.25`);

  const tense = deriveMoodProfile({ energy: 0.65, focus: 0.75, rapport: 0.5, stress: 0.9, empathy: 0.2 });
  assert.equal(tense.mood.label, "tense-focused");
  assert.ok(tense.postureTension > 0.5, "high stress raises posture tension");

  const supportive = deriveMoodProfile({ energy: 0.6, focus: 0.6, rapport: 0.7, stress: 0.7, empathy: 0.85 });
  assert.equal(supportive.mood.label, "concerned-supportive");
  assert.ok(supportive.postureSoftening > 0.45, `high empathy raises posture softening (got ${supportive.postureSoftening})`);
  const gentle = deriveMoodProfile({ energy: 0.6, focus: 0.5, rapport: 0.7, stress: 0.1, empathy: 0.9 });
  assert.ok(gentle.postureSoftening > 0.6, "high empathy with low stress produces strong posture softening");

  // Live coLead integration: low-energy Soul mood triggers ambient drowsiness,
  // while high rapport injects <= 0.25 smile bias that active beats override cleanly.
  const co = C.createVrmCoLead({});
  co.setMood({ energy: 0.18, focus: 0.4, rapport: 0.5, stress: 0.1, empathy: 0.4 });
  let sleepyOut = null;
  for (let i = 0; i < 60; i++) {
    sleepyOut = co.step({ dt: 0.05, elapsed: i * 0.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.ok(co.getCoLeadState().sleepyWeight > 0.35, `low-energy mood should drive sleepyWeight (got ${co.getCoLeadState().sleepyWeight})`);
  assert.ok(sleepyOut.mood && sleepyOut.mood.label === "sleepy");

  co.setMood({ energy: 0.82, focus: 0.55, rapport: 0.98, stress: 0.1, empathy: 0.6 });
  let warmOut = null;
  for (let i = 0; i < 60; i++) {
    warmOut = co.step({ dt: 0.05, elapsed: 3 + i * 0.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.ok(warmOut.exprOverlay.happy > 0.08 && warmOut.exprOverlay.happy <= 0.25 || warmOut.glanceUp,
    `warm rapport ambient happy bias must stay <= 0.25 when not glancing (got ${warmOut.exprOverlay.happy})`);

  // Partial mood payloads with null/""/false must fall back to DEFAULT_MOOD rather than zero-coercing.
  const partialNorm = C.vrmMotion.normalizeMood({ energy: null, focus: "", rapport: false, stress: undefined });
  assert.equal(partialNorm.energy, C.vrmMotion.DEFAULT_MOOD.energy);
  assert.equal(partialNorm.focus, C.vrmMotion.DEFAULT_MOOD.focus);
  assert.equal(partialNorm.rapport, C.vrmMotion.DEFAULT_MOOD.rapport);
  assert.equal(partialNorm.stress, C.vrmMotion.DEFAULT_MOOD.stress);
  assert.notEqual(partialNorm.label, "sleepy");
  co.dispose();
});

test("Phase 3: near-plane corner clipping in projectRootsToViewportRect prevents inverted NDC spikes", () => {
  const C = loadMotionModules();
  const { projectRootsToViewportRect } = C.vrmOverlayMath;

  // Minimal camera at z=1 looking down -Z (near=0.1, far=10, 90deg FOV).
  const near = 0.1;
  const invMat = { elements: [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, -1, 1] };
  const projMat = { elements: [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, -1.0202, -1, 0, 0, -0.20202, 0] };
  function makeVec3(x = 0, y = 0, z = 0) {
    return {
      x, y, z,
      set(nx, ny, nz) { this.x = nx; this.y = ny; this.z = nz; return this; },
      copy(v) { this.x = v.x; this.y = v.y; this.z = v.z; return this; },
      applyMatrix4(m) {
        const e = m.elements;
        const x = this.x, y = this.y, z = this.z;
        const w = 1 / (e[3] * x + e[7] * y + e[11] * z + e[15]);
        this.x = (e[0] * x + e[4] * y + e[8] * z + e[12]) * w;
        this.y = (e[1] * x + e[5] * y + e[9] * z + e[13]) * w;
        this.z = (e[2] * x + e[6] * y + e[10] * z + e[14]) * w;
        return this;
      },
      project() { return this.applyMatrix4(invMat).applyMatrix4(projMat); }
    };
  }
  const projMeshBox = {
    min: makeVec3(0, 0, 0),
    max: makeVec3(0, 0, 0),
    isEmpty() { return false; },
    copy(other) {
      this.min.copy(other.min);
      this.max.copy(other.max);
      return this;
    },
    applyMatrix4() { return this; }
  };
  const projCornerVec = makeVec3(0, 0, 0);
  const camera = { near, matrixWorldInverse: invMat, projectionMatrix: projMat, updateMatrixWorld() {} };
  const meshRoot = {
    traverse(fn) {
      fn({
        isMesh: true,
        visible: true,
        matrixWorld: {},
        geometry: {
          boundingBox: {
            min: makeVec3(-0.2, -0.2, 0.4),
            max: makeVec3(0.2, 0.2, 1.3), // z=1.3 is behind camera at z=1.0!
            isEmpty() { return false; }
          }
        }
      });
    }
  };

  const rect = projectRootsToViewportRect([meshRoot], { vw: 1680, vh: 960 }, camera, projMeshBox, projCornerVec, () => {}, 0);
  assert.ok(rect, "partially-behind-near-plane box must still project a valid rect");
  assert.ok(rect.primary && rect.primary.left >= 0 && rect.primary.top >= 0 && rect.primary.left + rect.primary.width <= 1680 && rect.primary.top + rect.primary.height <= 960,
    `primary rect must clamp cleanly inside viewport (got ${JSON.stringify(rect)})`);
  assert.ok(rect.width > 10 && rect.height > 10, "clipped box must preserve non-zero visible area");
});

test("awake knock turns toward the knock and smiles after a delay while typing continues", () => {
  const C = loadMotionModules();
  const left = C.createVrmCoLead({});
  const right = C.createVrmCoLead({});
  const control = C.createVrmCoLead({});
  assert.equal(left.triggerKnock({ sleepy: false, dirX: -1, dirY: -1 }).kind, "knock_startle");
  assert.equal(right.triggerKnock({ sleepy: false, dirX: 1, dirY: 1 }).kind, "knock_startle");

  const dt = 0.01;
  const results = new Map();
  for (let i = 1; i <= 176; i++) {
    const elapsed = i * dt;
    const frame = { dt, elapsed, expression: "focused", disableIdleRoam: true };
    const lhs = left.step(frame);
    const rhs = right.step(frame);
    const baseline = control.step(frame);
    for (const [co, output] of [[left, lhs], [right, rhs]]) {
      assert.equal(co.getCoLeadState().knockJoltWeight, 0);
      assert.equal(output.breakoutMode, "docked");
      assert.equal(output.exprOverlay?.surprised, undefined);
      assert.equal(output.actionFxKind, "");
      assert.equal(output.typing, baseline.typing);
      for (const bone of ["spine", "chest", "leftShoulder", "rightShoulder", "leftUpperArm", "rightLowerArm"]) {
        assert.deepEqual(output.boneTargets[bone], baseline.boneTargets[bone]);
      }
    }
    results.set(i, [lhs, rhs, baseline]);
  }

  const [lookingLeft, lookingRight] = results.get(35);
  const [leftPitch, leftYaw] = lookingLeft.boneTargets.head;
  const [rightPitch, rightYaw] = lookingRight.boneTargets.head;
  assert.ok(leftYaw < -0.06 && rightYaw > 0.06);
  assert.ok(leftPitch < 0 && rightPitch > 0 && rightPitch - leftPitch < 0.2);
  assert.ok(lookingLeft.eyeYaw < 0 && lookingRight.eyeYaw > 0);
  assert.ok(lookingLeft.eyePitch > 0 && lookingRight.eyePitch < 0);

  const smile = frame => results.get(frame)[1].exprOverlay?.eyeSmile ?? 0;
  assert.equal(smile(25), 0);
  assert.equal(smile(69), 0);
  assert.ok(smile(77) > 0 && smile(77) < 1);
  assert.equal(smile(105), 1);
  assert.ok(smile(133) > 0 && smile(133) < 1);
  assert.equal(smile(141), 0);
  assert.equal(smile(176), 0);
  assert.equal(right.getCoLeadState().knockActive, false);
  const [, recovered, baseline] = results.get(176);
  assert.ok(Math.abs(recovered.boneTargets.head[1] - baseline.boneTargets.head[1]) < 0.06);

  left.setCoLeadBeat("knock-startle");
  right.setCoLeadBeat("knock-startle");
  const preview = { dt, elapsed: 1.77, gazeX: 0 };
  assert.equal(left.step(preview).eyeYaw, right.step(preview).eyeYaw, "the preview uses fresh gaze, independent of the last knock");
});

test("awake knock releases phone gaze through pickup and typing while keeping a full grip", () => {
  const C = loadMotionModules();
  const co = C.createVrmCoLead({});
  co.triggerGesture("phone_pickup");
  co.setCoLeadBeat("phone-pickup");
  co.setCoLeadBeat("auto");
  const dt = 0.01;
  const step = i => co.step({ dt, elapsed: i * dt, expression: "idle" });
  const idle = step(1);
  assert.equal(idle.activeSentinel, "phone_hold");
  assert.equal(idle.phoneGazeW, 1);

  assert.equal(co.triggerKnock({ sleepy: false, dirX: -1 }).kind, "knock_startle");
  let previous = idle.phoneGazeW;
  for (let i = 2; i <= 177; i++) {
    const state = step(i);
    assert.equal(state.phoneHoldW, 1);
    assert.equal(state.phonePose, "held");
    assert.ok(Math.abs(state.phoneGazeW - previous) < 0.15, "phone gaze blends out and back smoothly");
    if (i === 15 || i === 158) assert.ok(state.phoneGazeW > 0 && state.phoneGazeW < 1);
    if (i === 36 || i === 106) {
      assert.equal(state.phoneGazeW, 0);
      assert.ok(state.eyeYaw < 0, "eyes aim toward the knock");
    }
    if (i === 177) assert.equal(state.phoneGazeW, 1);
    previous = state.phoneGazeW;
  }
  assert.equal(co.getCoLeadState().phoneMode, "typing");
});

test("awake knock keeps a typed phone in hand and accepts missing keyboard coordinates", () => {
  const C = loadMotionModules();
  const co = C.createVrmCoLead({});
  co.triggerGesture("phone_pickup");
  const dt = 0.01;
  const step = (i, gazeX) => co.step({ dt, elapsed: i * dt, expression: "idle", gazeX });
  assert.equal(step(1, 0).phonePose, "held");
  for (let i = 2; i <= 60; i++) step(i, 0);
  assert.equal(co.getCoLeadState().phoneMode, "typing");

  for (const [start, gaze] of [[61, -0.8], [300, NaN]]) {
    assert.equal(co.triggerKnock({ nowMs: start * 10 }).kind, "knock_startle");
    let output;
    for (let i = start; i < start + 105; i++) {
      output = step(i, gaze);
      assert.equal(output.phonePose, "held");
      assert.ok(output.boneTargets.head.every(Number.isFinite));
      assert.ok(Number.isFinite(output.eyeYaw) && Number.isFinite(output.eyePitch));
    }
    if (Number.isFinite(gaze)) assert.ok(output.eyeYaw < 0);
  }
});

test("only a dozing knock jolts, clears sleepy posture and starts recoil bleed", () => {
  const C = loadMotionModules();
  const co = C.createVrmCoLead({});
  const dt = 0.05;
  const frame = { dt, elapsed: 0, expression: "idle_doze" };
  for (let i = 0; i < 30; i++) co.step(frame);
  assert.ok(co.getCoLeadState().sleepyWeight > 0.9);
  assert.equal(co.triggerKnock({ sleepy: true }).kind, "wakeup_jolt");
  assert.equal(co.getCoLeadState().sleepyWeight, 0);

  const wake = co.step(frame);
  assert.equal(wake.mode, "wakeup-jolt");
  assert.equal(wake.exprOverlay.surprised, 1.0);
  assert.equal(co.getCoLeadState().sleepyWeight, 0);
  assert.ok(co.getCoLeadState().knockJoltWeight > 0);
  assert.equal(co.getCoLeadState().breakoutReason, "knock-recoil");
  assert.equal(wake.breakoutMode, "bleed");

  // Follow-up glass taps happen after the first knock cleared the doze state.
  assert.equal(co.triggerKnock({ sleepy: false }).kind, "knock_startle");
  assert.equal(co.getCoLeadState().knockJoltWeight, 0);
  assert.equal(co.triggerKnock(null).kind, "knock_startle");
  assert.equal(co.triggerKnock({ sleepy: false }).kind, "annoyed_tap");
  const annoyed = co.step({ ...frame, expression: "idle" });
  assert.equal(annoyed.mode, "annoyed-tap");
  assert.equal(co.getCoLeadState().knockJoltWeight, 0);
});

test("Phase 3: live bleed/roam choreography, reactive triggers, idle prop-fetch, and 5 interruption guards", () => {
  const C = loadMotionModules();
  const co = C.createVrmCoLead({ idleRoamInterval: 6.0 });

  // 1. Reactive bleed when a knock wakes a dozing companion.
  co.triggerKnock({ nowMs: 1000, sleepy: true });
  let out = co.step({ dt: 0.05, elapsed: 0.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  assert.equal(out.breakoutMode, "bleed", "knock recoil must trigger bleed");
  assert.ok(out.breakout.pad.top <= 48 && out.breakout.pad.right <= 48, "bleed pad must stay <= 48px");
  co.abortBreakout("test-reset");

  // 2. Reactive bleed on merong lean.
  co.triggerGesture("phone_merong_facedown");
  out = co.step({ dt: 0.05, elapsed: 0.10, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  assert.equal(out.breakoutMode, "bleed", "merong lean must trigger bleed");
  co.abortBreakout("test-reset");

  // 3. Explicit roam choreography steps out and returns smoothly to docked.
  co.triggerBreakout("roam", { target: "prop-fetch", duration: 2.0 });
  let sawExpand = false, sawHold = false, sawReturn = false, peakDx = 0;
  for (let i = 0; i < 60; i++) {
    out = co.step({ dt: 0.05, elapsed: 1 + i * 0.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
    if (out.breakout.phase === "expand") sawExpand = true;
    if (out.breakout.phase === "hold") sawHold = true;
    if (out.breakout.phase === "return") sawReturn = true;
    peakDx = Math.max(peakDx, Math.abs(out.breakout.worldOffset.dx));
  }
  assert.ok(sawExpand && sawHold && sawReturn, "roam must progress expand -> hold -> return");
  assert.ok(peakDx > 0.15, `roam must step out of slot (peakDx=${peakDx})`);
  assert.equal(out.breakoutMode, "docked", "roam must return cleanly to docked at completion");

  // 4. Occasional idle prop-fetch micro-vignette triggers after calm idle interval.
  let sawIdleRoam = false;
  for (let i = 0; i < 180; i++) {
    out = co.step({ dt: 0.05, elapsed: 5 + i * 0.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
    if (out.breakoutMode === "roam" && out.breakout.reason === "idle-prop-fetch") {
      sawIdleRoam = true;
      break;
    }
  }
  assert.equal(sawIdleRoam, true, "calm idle should trigger occasional idle prop-fetch roam micro-vignette");

  // 5. All 5 interruption invariants immediately abort roam -> docked with zero lingering worldOffset.
  const interruptReasons = ["narrow-viewport", "document-hidden", "rail-collapsed", "modal-open"];
  for (const reason of interruptReasons) {
    co.triggerBreakout("roam", { target: "composer-top", duration: 4.5 });
    for (let i = 0; i < 12; i++) {
      out = co.step({ dt: 0.05, elapsed: 15 + i * 0.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
    }
    assert.equal(out.breakoutMode, "roam");
    assert.ok(Math.abs(out.breakout.worldOffset.dx) > 0.05);
    const aborted = co.abortBreakout(reason);
    assert.equal(aborted, true, `abortBreakout(${reason}) must report true`);
    const st = co.getCoLeadState();
    assert.equal(st.breakoutMode, "docked", `${reason} must immediately return to docked`);
    assert.equal(st.breakoutActive, false, `${reason} must clear breakoutActive`);
    assert.equal(st.breakoutLastAbortReason, reason);
    const nextOut = co.step({ dt: 0.016, elapsed: 20, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
    assert.equal(nextOut.breakout.worldOffset.dx, 0, `${reason} must leave zero lingering dx offset`);
    assert.equal(nextOut.breakout.pad.top, 0, `${reason} must clear bleed pad`);
  }

  // 5th guard: session switch inside coLead immediately aborts active roam.
  co.syncInitialSession("alpha01");
  co.triggerBreakout("roam", { target: "composer-top", duration: 4.5 });
  for (let i = 0; i < 10; i++) {
    co.step({ dt: 0.05, elapsed: 25 + i * 0.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.equal(co.getCoLeadState().breakoutMode, "roam");
  co.onSessionSwitch("alpha02", { nowMs: 30000 });
  const afterSwitch = co.getCoLeadState();
  assert.equal(afterSwitch.breakoutMode, "docked", "session switch must immediately abort roam to docked");
  assert.equal(afterSwitch.breakoutLastAbortReason, "session-switch");

  // Modal dim inside step() also aborts active roam cleanly.
  co.triggerBreakout("roam", { target: "composer-top", duration: 4.5 });
  out = co.step({ dt: 0.05, elapsed: 31, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false, modalDim: true });
  assert.equal(out.breakoutMode, "docked", "modalDim in step must abort active roam");
  assert.equal(co.getCoLeadState().breakoutLastAbortReason, "modal-open");

  co.dispose();
});
