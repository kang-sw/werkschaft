const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { loadCompanion, makeFakeElement, makeFakeVrmRuntime } = require("./testdata/companion-vrm-test-support.cjs");

test("Optional .vrma clip playback cross-fades on matching gesture/pose and negatively caches failed loads", async () => {
  const doc = { createElement: tag => makeFakeElement(tag, doc), addEventListener() {} };
  const fakeThree = makeFakeVrmRuntime("1");
  let clipLoads = 0, fadeIns = 0, fadeOuts = 0, mixerUpdates = 0;
  fakeThree.runtime.createVRMAnimationClip = () => { clipLoads++; return { name: "typing-clip" }; };
  fakeThree.runtime.THREE.AnimationMixer = class {
    update() { mixerUpdates++; }
    stopAllAction() {}
    clipAction() {
      return {
        reset() {},
        fadeIn() { fadeIns++; },
        fadeOut() { fadeOuts++; },
        play() {},
        stop() {},
        crossFadeTo() {}
      };
    }
  };
  const origParse = fakeThree.runtime.GLTFLoader.prototype.parseAsync;
  fakeThree.runtime.GLTFLoader.prototype.parseAsync = async function (buf) {
    if (buf.byteLength === 2) return { userData: { vrmAnimations: [{ mock: true }] } };
    if (buf.byteLength === 3) return { userData: { vrmAnimations: [] } };
    return origParse.call(this, buf);
  };

  const fetched = [];
  const { C } = loadCompanion({
    document: doc,
    window: { innerWidth: 1200, innerHeight: 800, devicePixelRatio: 1, addEventListener() {} },
    fetch: async url => {
      fetched.push(url);
      if (url.includes("typing.vrma")) return { ok: true, status: 200, arrayBuffer: async () => new Uint8Array([9, 9]).buffer };
      if (url.includes("broken.vrma")) return { ok: false, status: 404, arrayBuffer: async () => new Uint8Array(0).buffer };
      if (url.includes("empty.vrma")) return { ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3]).buffer };
      return { ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer };
    }
  });
  C.vrmRuntimeLoader = async () => fakeThree.runtime;

  const pack = {
    id: "vrm-vrma", rev: "r1", renderer: "vrm", modelFile: "avatar.vrm",
    manifest: {}, expressionMap: {},
    animations: { typing: "typing.vrma", wave: "broken.vrma", point: "empty.vrma" }
  };
  const rig = C.makeVrmRig(pack);
  await rig.mount(makeFakeElement("div", doc), { width: 240, height: 280, dpr: 1 });

  // Trigger typing -> fetches typing.vrma and activates mixer.
  const vTyping = rig.view("typing", null, "focused", []);
  vTyping.render(0.1, { x: 0, y: 0 }, null, {});
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
  vTyping.render(0.2, { x: 0, y: 0 }, null, {});
  assert.equal(fetched.some(u => u.includes("typing.vrma")), true, "matching animations.typing must fetch typing.vrma");
  assert.equal(clipLoads, 1);
  assert.equal(fadeIns, 1);
  assert.equal(rig.debugState().activeVrmaKey, "typing");
  assert.ok(mixerUpdates >= 1);

  // Return to stand -> fades out .vrma cleanly and resumes procedural stand pose.
  const vStand = rig.view("stand", null, "idle", []);
  vStand.render(0.3, { x: 0, y: 0 }, null, {});
  vStand.render(0.55, { x: 0, y: 0 }, null, {});
  assert.equal(fadeOuts, 1);
  assert.equal(rig.debugState().activeVrmaKey, "");

  // Failed (404) and empty .vrma loads must be negatively cached (1 fetch total across many frames).
  const vWave = rig.view("stand", "wave", "happy", []);
  for (let i = 0; i < 8; i++) {
    vWave.render(0.6 + i * 0.05, { x: 0, y: 0 }, null, {});
    await new Promise(r => setImmediate(r));
  }
  assert.equal(fetched.filter(u => u.includes("broken.vrma")).length, 1, "failed .vrma must be negatively cached");

  const vPoint = rig.view("stand", "point", "oo", []);
  for (let i = 0; i < 8; i++) {
    vPoint.render(1.1 + i * 0.05, { x: 0, y: 0 }, null, {});
    await new Promise(r => setImmediate(r));
  }
  assert.equal(fetched.filter(u => u.includes("empty.vrma")).length, 1, "empty .vrma must be negatively cached");

  rig.dispose();
});

test("Co-Lead typing state machine covers idle bursts, working cadence, sleepy pause, reaction pause, hover & periodic glance-up, accent API, and finite bones", () => {
  const { C } = loadCompanion();
  assert.equal(typeof C.createVrmCoLead, "function", "createVrmCoLead must be exported");
  assert.equal(typeof C.vrmCoLeadMath?.computeCoLeadTargets, "function");

  const co = C.createVrmCoLead({});

  // 1. Default idle starts in typing burst, transitions to reading, and periodically glances up.
  let sawTyping = false, sawReading = false, sawGlance = false;
  const glanceRolls = [];
  let t = 0;
  let prevGlance = false;
  for (let i = 0; i < 420; i++) {
    t += 0.05;
    const out = co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
    for (const [bone, rot] of Object.entries(out.boneTargets)) {
      assert.equal(rot.length, 3, `${bone} must have 3 Euler components`);
      for (const v of rot) assert.ok(Number.isFinite(v), `${bone} has non-finite rotation ${v}`);
    }
    assert.ok(Number.isFinite(out.eyeYaw) && Number.isFinite(out.eyePitch));
    assert.ok(Number.isFinite(out.screenGlow) && out.screenGlow > 0);
    if (out.beat === "typing") sawTyping = true;
    if (out.beat === "reading") sawReading = true;
    if (out.beat === "glance-up") {
      sawGlance = true;
      if (!prevGlance && Math.abs(out.boneTargets.head[2]) > 0.01) {
        glanceRolls.push(Math.sign(out.boneTargets.head[2]));
      }
      prevGlance = true;
    } else {
      prevGlance = false;
    }
  }
  assert.equal(sawTyping, true, "idle must enter typing bursts");
  assert.equal(sawReading, true, "idle must take calm reading pauses");
  assert.equal(sawGlance, true, "idle must periodically glance up at the user");

  // 2. Hover immediately triggers glance-up with warm smile (happy ~0.35-0.48) and head tilt.
  let hoveredOut = null;
  for (let i = 0; i < 40; i++) {
    t += 0.05;
    hoveredOut = co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: true });
  }
  assert.equal(hoveredOut.glanceUp, true, "hover must trigger glance-up");
  assert.equal(hoveredOut.typing, false, "hover glance-up must pause typing");
  assert.ok(hoveredOut.exprOverlay.happy >= 0.35 && hoveredOut.exprOverlay.happy <= 0.48,
    `glance-up smile happy=${hoveredOut.exprOverlay.happy} should be in [0.35, 0.48]`);
  assert.ok(Math.abs(hoveredOut.boneTargets.head[2] + hoveredOut.boneTargets.neck[2]) > 0.08,
    "glance-up must include charming anime head-tilt roll");

  // Leaving hover returns smoothly to typing.
  let postHoverOut = null;
  for (let i = 0; i < 60; i++) {
    t += 0.05;
    postHoverOut = co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.equal(postHoverOut.glanceUp, false, "leaving hover must return from glance-up");

  // 3. Working/thinking state boosts screen glow and keeps brisk typing/reading rhythm without glancing away.
  let workingOut = null;
  let workingTypingFrames = 0;
  for (let i = 0; i < 60; i++) {
    t += 0.05;
    workingOut = co.step({ dt: 0.05, elapsed: t, expression: "focused", rawPose: "typing", scenarioId: "working_tatata", gazeX: 0, gazeY: 0, hover: false });
    if (workingOut.typing) workingTypingFrames++;
  }
  assert.ok(workingTypingFrames > 25, "working state must actively type");
  assert.ok(workingOut.screenGlow > 0.19, `working screen glow (${workingOut.screenGlow}) should brighten`);

  // 4. Sleepy state stops typing cleanly and dims screen bounce glow.
  let sleepyOut = null;
  for (let i = 0; i < 50; i++) {
    t += 0.05;
    sleepyOut = co.step({ dt: 0.05, elapsed: t, expression: "idle_doze", rawPose: "stand", beat: { fx: "zzz" }, gazeX: 0, gazeY: 0, hover: false });
  }
  assert.equal(sleepyOut.typing, false, "sleepy must stop typing");
  assert.ok(sleepyOut.screenGlow < 0.06, `sleepy screen glow (${sleepyOut.screenGlow}) should dim softly`);
  assert.ok(sleepyOut.boneTargets.head[0] + sleepyOut.boneTargets.neck[0] > 0.08, "sleepy should softly nod head down");

  // 5. Reaction state (alert/error/celebrate) pauses typing immediately so reactions read crisply.
  let reactionOut = null;
  for (let i = 0; i < 20; i++) {
    t += 0.05;
    reactionOut = co.step({ dt: 0.05, elapsed: t, expression: "happy", rawPose: "stand", scenarioId: "celebrate_done", gazeX: 0.3, gazeY: -0.1, hover: false });
  }
  assert.equal(reactionOut.typing, false, "reaction scenario must pause typing");

  // 6. Step 3 seams: setLaptopAccent validates hex and setCoLeadBeat deterministically drives beats.
  assert.equal(co.setLaptopAccent("#f59e0b"), "#f59e0b");
  assert.equal(co.setLaptopAccent("#abc"), "#aabbcc");
  assert.equal(co.setLaptopAccent("not-a-color"), "#aabbcc", "invalid accent must be ignored");
  assert.equal(co.setCoLeadBeat("glance-up"), "glance-up");
  assert.equal(co.debugState().beat, "glance-up");
  assert.equal(co.setCoLeadBeat("sleepy"), "sleepy");
  const forcedSleepy = co.step({ dt: 0.05, elapsed: t + 0.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  assert.equal(forcedSleepy.exprOverlay?.mode, "sleepy");
  assert.equal(co.setCoLeadBeat("auto"), "auto");
  co.dispose();
});

test("Co-Lead 3D beveled laptop prop frames strictly in bottom <=19% below chin on BOTH VRM 0.x and VRM 1.0 and disposes cleanly on swap", async () => {
  const { pathToFileURL } = require("node:url");
  const rt = await import(pathToFileURL(path.join(__dirname, "assets", "companion-vrm-runtime.mjs")).href);
  const { THREE } = rt;

  function makeBustVrm(metaVersion) {
    const root = new THREE.Group();
    const is0 = metaVersion === "0";
    if (is0) root.rotation.y = Math.PI;
    const bones = new Map();
    const addBone = (name, parent, x, y, z) => {
      const n = new THREE.Object3D();
      n.name = name;
      n.position.set(x, y, z);
      parent.add(n);
      bones.set(name, n);
      return n;
    };
    const hips = addBone("hips", root, 0, 0.90, 0);
    const spine = addBone("spine", hips, 0, 0.10, 0);
    const chest = addBone("chest", spine, 0, 0.15, 0);
    const upperChest = addBone("upperChest", chest, 0, 0.10, 0);
    const neck = addBone("neck", upperChest, 0, 0.10, 0);
    const head = addBone("head", neck, 0, 0.08, 0);
    const lSign = is0 ? -1 : 1;
    addBone("leftShoulder", upperChest, lSign * 0.06, 0.04, 0);
    const lU = addBone("leftUpperArm", upperChest, lSign * 0.16, 0.04, 0);
    const lL = addBone("leftLowerArm", lU, lSign * 0.22, 0, 0);
    addBone("leftHand", lL, lSign * 0.20, 0, 0);
    addBone("rightShoulder", upperChest, -lSign * 0.06, 0.04, 0);
    const rU = addBone("rightUpperArm", upperChest, -lSign * 0.16, 0.04, 0);
    const rL = addBone("rightLowerArm", rU, -lSign * 0.22, 0, 0);
    addBone("rightHand", rL, -lSign * 0.20, 0, 0);

    const torsoMesh = new THREE.Mesh(new THREE.BoxGeometry(0.28, 0.34, 0.18), new THREE.MeshBasicMaterial());
    chest.add(torsoMesh);
    const headMesh = new THREE.Mesh(new THREE.BoxGeometry(0.20, 0.24, 0.20), new THREE.MeshBasicMaterial());
    headMesh.position.set(0, 0.10, 0);
    head.add(headMesh);
    root.updateMatrixWorld(true);

    const vals = new Map();
    const presets = is0
      ? { neutral: {}, blink: {}, fun: {}, angry: {}, sorrow: {}, joy: {}, o: {} }
      : { neutral: {}, blink: {}, happy: {}, sad: {}, angry: {}, relaxed: {}, surprised: {} };
    return {
      meta: { metaVersion },
      scene: root,
      bones,
      humanoid: { getNormalizedBoneNode: name => bones.get(name) || null },
      expressionManager: {
        presetExpressionMap: presets,
        customExpressionMap: {},
        expressions: Object.keys(presets).map(expressionName => ({ expressionName })),
        setValue: (k, v) => vals.set(k, v),
        getValue: k => vals.get(k) ?? 0
      },
      lookAt: { target: null },
      update() { root.updateMatrixWorld(true); }
    };
  }

  for (const metaVer of ["1", "0"]) {
    let capturedScene = null;
    class StubRenderer {
      constructor() { this.shadowMap = { enabled: true }; this.info = { render: { calls: 2, triangles: 200 } }; }
      setClearColor() {}
      setPixelRatio() {}
      setSize() {}
      render(sc) { capturedScene = sc; }
      dispose() {}
      forceContextLoss() {}
    }

    const vrmObj = makeBustVrm(metaVer);
    const stubRuntime = {
      THREE: { ...THREE, WebGLRenderer: StubRenderer },
      GLTFLoader: class {
        register() {}
        async parseAsync() { return { scene: vrmObj.scene, userData: { vrm: vrmObj } }; }
      },
      VRMLoaderPlugin: class {},
      VRMAnimationLoaderPlugin: class {},
      VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
      createVRMAnimationClip: () => ({})
    };

    const doc = { createElement: tag => makeFakeElement(tag, doc), addEventListener() {} };
    const { C } = loadCompanion({
      document: doc,
      window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1, addEventListener() {} },
      fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer })
    });
    C.vrmRuntimeLoader = async () => stubRuntime;

    const rig = C.makeVrmRig({ id: `vrm-${metaVer}`, rev: "r1", renderer: "vrm", modelFile: "avatar.vrm", manifest: {}, expressionMap: {}, animations: {} });
    await rig.mount(makeFakeElement("div", doc), { width: 340, height: 240, dpr: 1 });

    // Verify beveled ExtrudeGeometry laptop prop is mounted in scene (never raw BoxGeometry).
    const laptopGroup = capturedScene.children.find(c => c.name === "ws-colead-laptop");
    assert.ok(laptopGroup, `VRM ${metaVer}: sleek laptop group must be added to scene`);
    assert.equal(laptopGroup.children[0].geometry.type, "ExtrudeGeometry", "laptop lid must use beveled ExtrudeGeometry");

    // Verify strict framing invariant: top of laptop lid strictly in bottom <=19% and well below chin!
    const coSt = rig.debugState().coLead;
    assert.equal(coSt.hasLaptopProp, true);
    assert.ok(coSt.laptopTopViewportPct >= 10 && coSt.laptopTopViewportPct <= 19.5,
      `VRM ${metaVer}: laptop top (${coSt.laptopTopViewportPct}%) must sit cleanly in bottom 10-19.5%`);
    assert.ok(coSt.laptopTopViewportPct < coSt.chinViewportPct - 20,
      `VRM ${metaVer}: laptop top (${coSt.laptopTopViewportPct}%) must stay far below chin (${coSt.chinViewportPct}%)`);

    // Verify elbows bend forward (+Z in world space) and NEVER backward on BOTH VRM 0.x and VRM 1.0!
    vrmObj.scene.updateMatrixWorld(true);
    const lHandPos = new THREE.Vector3();
    const lElbowPos = new THREE.Vector3();
    const rHandPos = new THREE.Vector3();
    const rElbowPos = new THREE.Vector3();
    vrmObj.bones.get("leftHand").getWorldPosition(lHandPos);
    vrmObj.bones.get("leftLowerArm").getWorldPosition(lElbowPos);
    vrmObj.bones.get("rightHand").getWorldPosition(rHandPos);
    vrmObj.bones.get("rightLowerArm").getWorldPosition(rElbowPos);
    assert.ok(lHandPos.z > lElbowPos.z + 0.08, `VRM ${metaVer}: left forearm must bend forward toward keyboard (handZ=${lHandPos.z.toFixed(3)}, elbowZ=${lElbowPos.z.toFixed(3)})`);
    assert.ok(rHandPos.z > rElbowPos.z + 0.08, `VRM ${metaVer}: right forearm must bend forward toward keyboard (handZ=${rHandPos.z.toFixed(3)}, elbowZ=${rElbowPos.z.toFixed(3)})`);

    // Verify global Step 3 / QA seams forward cleanly to active rig.
    assert.equal(C.setLaptopAccent("#38bdf8"), "#38bdf8");
    assert.equal(C.setCoLeadBeat("glance-up"), "glance-up");
    assert.equal(rig.debugState().coLead.laptopAccent, "#38bdf8");
    assert.equal(rig.debugState().coLead.beat, "glance-up");

    // Verify disposal cleanly removes laptopGroup and screenLight from scene.
    const pointLightsBefore = capturedScene.children.filter(c => c.isPointLight).length;
    assert.equal(pointLightsBefore, 1, "screen bounce PointLight should be attached");
    rig.dispose();
    assert.equal(capturedScene.children.some(c => c.name === "ws-colead-laptop"), false, "dispose must remove laptop prop from scene");
    assert.equal(capturedScene.children.filter(c => c.isPointLight).length, 0, "dispose must remove screen bounce light from scene");
  }
});

test("Step 3: deterministic 6-color session palette, interruptible laptop swap, rapid-switch dizzy egg, recovery, and cooldown", () => {
  const { C } = loadCompanion();
  assert.equal(typeof C.sessionAccentForKey, "function", "sessionAccentForKey must be exported");
  const palette = C.vrmCoLeadMath.SESSION_ACCENT_PALETTE;
  assert.equal(palette.length, 6, "palette must have 6 curated colors");

  // Deterministic mapping and spread across all 6 hues.
  const seenHex = new Set();
  for (let i = 1; i <= 30; i++) {
    const rid = `session-${i}`;
    const a1 = C.sessionAccentForKey(rid);
    const a2 = C.sessionAccentForKey(rid);
    assert.equal(a1.hex, a2.hex, "sessionAccentForKey must be deterministic");
    seenHex.add(a1.hex);
  }
  assert.equal(seenHex.size, 6, "sessionAccentForKey must span all 6 palette colors");

  // Pick two distinct sessions with different accents.
  const ridA = "alpha01";
  const accentA = C.sessionAccentForKey(ridA).hex;
  let ridB = "alpha02";
  for (let i = 2; i <= 20; i++) {
    const cand = `alpha${String(i).padStart(2, "0")}`;
    if (C.sessionAccentForKey(cand).hex !== accentA) { ridB = cand; break; }
  }
  const accentB = C.sessionAccentForKey(ridB).hex;
  assert.notEqual(accentA, accentB);

  const co = C.createVrmCoLead({});
  co.syncInitialSession(ridA);
  assert.equal(co.getCoLeadState().activeSessionId, ridA);
  assert.equal(co.getCoLeadState().laptopAccent, accentA);
  assert.equal(co.getCoLeadState().swapActive, false, "initial sync must not animate swap");

  // Idempotency: re-selecting the same session ID must NOT trigger a swap.
  const sameRes = co.onSessionSwitch(ridA, { nowMs: 100 });
  assert.equal(sameRes.swapped, false, "same rid must not trigger redundant swap");
  assert.equal(co.getCoLeadState().swapActive, false);

  // Full swap lifecycle: tuck-away (old color) -> trough color switch -> slide-in (new color) -> settle -> typing.
  const swRes = co.onSessionSwitch(ridB, { nowMs: 200 });
  assert.equal(swRes.swapped, true);
  assert.equal(swRes.dizzyTriggered, false);
  assert.equal(co.getCoLeadState().laptopAccent, accentA, "outgoing laptop keeps old color before trough");
  assert.equal(co.getCoLeadState().targetLaptopAccent, accentB);

  let t = 0;
  let sawSwapOut = false, sawSwapIn = false, sawSwapSettle = false;
  let minOffsetY = 0;
  let colorSwitchedAt = -1;
  let maxDuck = 0, minDuck = 0, duckAtSwitch = 0;
  assert.notEqual(co.getCoLeadState().laptopSeed, 0, "a later session gets its own (non-hero) laptop seed");
  for (let i = 0; i < 36; i++) {
    t += 0.05;
    const out = co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
    const st = co.getCoLeadState();
    for (const [bone, rot] of Object.entries(out.boneTargets)) {
      for (const v of rot) assert.ok(Number.isFinite(v), `${bone} rotation must remain finite during swap`);
    }
    assert.ok(Number.isFinite(st.liveLaptopOffsetY) && Number.isFinite(st.liveLaptopOffsetX));
    if (st.liveLaptopOffsetY < minOffsetY) minOffsetY = st.liveLaptopOffsetY;
    if (out.mode === "swap-out") sawSwapOut = true;
    if (out.mode === "swap-in") sawSwapIn = true;
    if (out.mode === "swap-settle") sawSwapSettle = true;
    maxDuck = Math.max(maxDuck, st.duckWeight);
    minDuck = Math.min(minDuck, st.duckWeight);
    if (colorSwitchedAt < 0 && st.laptopAccent === accentB) {
      colorSwitchedAt = t;
      duckAtSwitch = st.duckWeight;
    }
  }
  assert.equal(sawSwapOut, true, "swap must visit swap-out tuck-away phase");
  assert.equal(sawSwapIn, true, "swap must visit swap-in slide-in phase");
  assert.equal(sawSwapSettle, true, "swap must visit swap-settle phase");
  assert.ok(minOffsetY < -0.1, `laptop must glide downward during tuck-away (minOffsetY=${minOffsetY})`);
  assert.ok(colorSwitchedAt >= 0.55 && colorSwitchedAt <= 0.75, `accent should swap at the deep-duck trough (~0.62s, got ${colorSwitchedAt.toFixed(2)}s)`);
  assert.ok(maxDuck > 0.9, `deep under-desk duck (max duckWeight=${maxDuck})`);
  assert.ok(duckAtSwitch > 0.85, `the swap happens while fully ducked (duckWeight=${duckAtSwitch})`);
  assert.ok(minDuck < -0.01,`anticipation rise / heave overshoot dip below 0 (min duckWeight=${minDuck})`);
  assert.equal(co.getCoLeadState().duckWeight, 0, "duck fully releases after settle");
  assert.equal(co.getCoLeadState().swapActive, false, "swap must finish cleanly within ~1.4s");
  assert.equal(co.getCoLeadState().laptopAccent, accentB);
  assert.equal(co.getCoLeadState().typing, true, "companion must resume typing after swap settles");

  // Mid-swap interruptibility: interrupting mid-swap continues from live offset without snapping back to 0.
  co.onSessionSwitch("mid-s1");
  for (let i = 0; i < 4; i++) {
    t += 0.05;
    co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  const beforeInterruptY = co.getCoLeadState().liveLaptopOffsetY;
  assert.ok(beforeInterruptY < -0.02, "mid-swap laptop should already be moving downward");
  co.onSessionSwitch("mid-s2");
  t += 0.016;
  co.step({ dt: 0.016, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  const afterInterruptY = co.getCoLeadState().liveLaptopOffsetY;
  assert.ok(Math.abs(afterInterruptY - beforeInterruptY) < 0.06,
    `mid-swap interrupt must not snap (before=${beforeInterruptY}, after=${afterInterruptY})`);

  // Let sliding window expire (> 3.0s) before testing exact rapid-switch threshold.
  for (let i = 0; i < 70; i++) {
    t += 0.05;
    co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.equal(co.getCoLeadState().recentSwitchCount, 0);

  // Rapid-switch threshold: 3 distinct switches within 2.8s -> normal swap (NOT dizzy).
  for (const rid of ["burst-1", "burst-2", "burst-3"]) {
    const r = co.onSessionSwitch(rid);
    assert.equal(r.dizzyTriggered, false, "fewer than 4 switches must not trigger dizzy");
    t += 0.25;
    co.step({ dt: 0.25, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.equal(co.getCoLeadState().dizzyActive, false);
  assert.equal(co.getCoLeadState().recentSwitchCount, 3);

  // 4th distinct switch within 2.8s -> triggers dizzy easter egg!
  const trig = co.onSessionSwitch("burst-4");
  assert.equal(trig.dizzyTriggered, true, "4th distinct switch within 2.8s must trigger dizzy easter egg");
  assert.equal(co.getCoLeadState().dizzyActive, true);
  assert.equal(co.getCoLeadState().mode, "dizzy");

  let sawDizzySway = false, sawDizzyFx = false, sawDizzyShake = false, sawDizzySmile = false;
  for (let i = 0; i < 90; i++) {
    t += 0.05;
    const out = co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
    for (const [bone, rot] of Object.entries(out.boneTargets)) {
      for (const v of rot) assert.ok(Number.isFinite(v), `${bone} rotation must remain finite during dizzy/recovery`);
    }
    if (out.mode === "dizzy") sawDizzySway = true;
    if (out.dizzyFxAlpha > 0.7) sawDizzyFx = true;
    if (out.exprOverlay?.mode === "dizzy-shake") sawDizzyShake = true;
    if (out.exprOverlay?.mode === "dizzy-recover" && out.exprOverlay.happy > 0.25) sawDizzySmile = true;
  }
  assert.equal(sawDizzySway, true, "dizzy must run sway phase");
  assert.equal(sawDizzyFx, true, "dizzy must fade in 2D anime FX alpha");
  assert.equal(sawDizzyShake, true, "dizzy recovery must include blink+head-shake beat");
  assert.equal(sawDizzySmile, true, "dizzy recovery must bloom sheepish warm smile");
  assert.equal(co.getCoLeadState().dizzyActive, false, "dizzy must recover cleanly after ~3.6s");
  assert.equal(co.getCoLeadState().dizzyFxAlpha, 0, "dizzy FX must fade completely out after recovery");
  assert.equal(co.getCoLeadState().typing, true, "companion must resume typing after recovery");

  // Cooldown prevents an immediate infinite re-trigger right after recovery.
  for (const rid of ["cool-1", "cool-2", "cool-3", "cool-4"]) {
    const r = co.onSessionSwitch(rid);
    assert.equal(r.dizzyTriggered, false, "cooldown must prevent immediate dizzy re-trigger");
    t += 0.05;
    co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.equal(co.getCoLeadState().dizzyActive, false);

  // After cooldown (> 1.5s), a fresh burst of 4 switches CAN trigger dizzy again.
  for (let i = 0; i < 65; i++) {
    t += 0.05;
    co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  let retriggered = false;
  for (const rid of ["fresh-1", "fresh-2", "fresh-3", "fresh-4"]) {
    const r = co.onSessionSwitch(rid);
    if (r.dizzyTriggered) retriggered = true;
    t += 0.2;
    co.step({ dt: 0.2, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.equal(retriggered, true, "fresh rapid burst after cooldown must re-trigger dizzy");
  co.dispose();
});

test("Step 3: 2D anime dizzy FX layout clamps safely inside rail bounds and draws crisp spirals + orbiting stars", async () => {
  const { C } = loadCompanion();
  assert.equal(typeof C.vrmDizzyFx?.computeDizzyLayout, "function");
  assert.equal(typeof C.vrmDizzyFx?.drawDizzyFx, "function");

  // Even for extreme head coordinates near viewport edges, spirals & halo stay strictly clamped inside 340x240.
  for (const probe of [
    { headX: 170, headY: 96, headRadius: 46 },
    { headX: 18, headY: 16, headRadius: 60 },
    { headX: 330, headY: 225, headRadius: 55 }
  ]) {
    const layout = C.vrmDizzyFx.computeDizzyLayout({ width: 340, height: 240, ...probe });
    for (const sp of [layout.rightSpiral, layout.leftSpiral]) {
      assert.ok(sp.x - sp.radius >= 8 && sp.x + sp.radius <= 332,
        `spiral X [${sp.x - sp.radius}, ${sp.x + sp.radius}] escaped horizontal bounds`);
      assert.ok(sp.y - sp.radius >= 8 && sp.y + sp.radius <= 232,
        `spiral Y [${sp.y - sp.radius}, ${sp.y + sp.radius}] escaped vertical bounds`);
    }
    assert.ok(layout.halo.cx - layout.halo.rx >= 8 && layout.halo.cx + layout.halo.rx <= 332,
      "star halo escaped horizontal bounds");
    assert.ok(layout.halo.cy - layout.halo.ry >= 6 && layout.halo.cy + layout.halo.ry <= 232,
      "star halo escaped vertical bounds");
  }

  // Verify drawDizzyFx issues stroke + fill calls for arcs, 2 spirals, and 3 stars, and clears when alpha=0.
  let strokes = 0, fills = 0, clears = 0;
  const fakeCtx = {
    save() {}, restore() {}, translate() {}, rotate() {}, beginPath() {}, closePath() {},
    moveTo() {}, lineTo() {}, arc() {}, ellipse() {},
    stroke() { strokes++; },
    fill() { fills++; },
    clearRect() { clears++; }
  };
  C.vrmDizzyFx.drawDizzyFx(fakeCtx, { width: 340, height: 240, headX: 170, headY: 96, headRadius: 46, alpha: 1, time: 0.8 });
  assert.ok(clears >= 1, "drawDizzyFx must clear before drawing");
  assert.ok(strokes >= 6, `expected >= 6 stroke calls (2 halo arcs + 2 dual-pass spirals), got ${strokes}`);
  assert.ok(fills >= 9, `expected >= 9 fill calls (3 orbiting stars x glow/body/core), got ${fills}`);

  const prevStrokes = strokes;
  C.vrmDizzyFx.drawDizzyFx(fakeCtx, { width: 340, height: 240, alpha: 0, time: 1.0 });
  assert.equal(strokes, prevStrokes, "alpha=0 must clear without drawing FX strokes");

  // Verify VRM rig wires .ws-companion-vrm-fx canvas, onSessionSwitch, getCoLeadState, and dizzy beats on VRM 1.0 & 0.x.
  for (const metaVer of ["1", "0"]) {
    const fakeThree = makeFakeVrmRuntime(metaVer);
    const doc = {
      documentElement: { dataset: { rid: "init-s1" }, getAttribute: () => "init-s1" },
      createElement: tag => makeFakeElement(tag, doc),
      addEventListener() {}
    };
    const { C: C2 } = loadCompanion({
      document: doc,
      window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 2, addEventListener() {} },
      fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer })
    });
    C2.vrmRuntimeLoader = async () => fakeThree.runtime;

    const container = makeFakeElement("div", doc);
    const rig = C2.makeVrmRig({ id: `vrm-s3-${metaVer}`, rev: "r1", renderer: "vrm", modelFile: "a.vrm", manifest: {}, expressionMap: {}, animations: {} });
    await rig.mount(container, { width: 340, height: 240, dpr: 2 });

    const fxCanvas = container.all().find(el => el.className === "ws-companion-vrm-fx");
    assert.ok(fxCanvas, `VRM ${metaVer}: must mount .ws-companion-vrm-fx 2D overlay canvas`);
    assert.equal(fxCanvas.hidden, true, "FX canvas starts hidden while idle");

    assert.equal(C2.getCoLeadState().activeSessionId, "init-s1");
    const sw = C2.onSessionSwitch("next-s2");
    assert.equal(sw.swapped, true);
    assert.equal(C2.getCoLeadState().activeSessionId, "next-s2");

    // Forced dizzy beat shows FX canvas; returning to typing hides it cleanly.
    assert.equal(C2.setCoLeadBeat("dizzy"), "dizzy");
    const view = rig.view("stand", null, "idle", []);
    view.render(0.05, { x: 0, y: 0 }, null, {});
    assert.equal(fxCanvas.hidden, false, `VRM ${metaVer}: dizzy beat must reveal .ws-companion-vrm-fx canvas`);
    assert.equal(C2.getCoLeadState().dizzyActive, true);

    assert.equal(C2.setCoLeadBeat("typing"), "typing");
    for (let i = 0; i < 4; i++) view.render(0.05, { x: 0, y: 0 }, null, {});
    assert.equal(fxCanvas.hidden, true, `VRM ${metaVer}: returning to typing must hide .ws-companion-vrm-fx canvas`);
    rig.dispose();
  }
});

test("VRM rig buffers early triggerBreakout before coLead init as timed breakout and clears on abortBreakout/setRenderMode", async () => {
  const makeHarness = () => {
    const fakeThree = makeFakeVrmRuntime("1");
    const doc = {
      documentElement: { dataset: { rid: "s1" }, getAttribute: () => "s1" },
      createElement: tag => makeFakeElement(tag, doc),
      addEventListener() {}
    };
    const { C } = loadCompanion({
      document: doc,
      window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 2, addEventListener() {} },
      fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer })
    });
    let resolveRuntime;
    C.vrmRuntimeLoader = () => new Promise(resolve => { resolveRuntime = () => resolve(fakeThree.runtime); });
    const container = makeFakeElement("div", doc);
    const modeChanges = [];
    const rig = C.makeVrmRig(
      { id: "vrm-early-breakout", rev: "r1", renderer: "vrm", modelFile: "a.vrm", manifest: {}, expressionMap: {}, animations: {} },
      { onRenderModeChange: m => modeChanges.push(m) }
    );
    return { rig, container, modeChanges, resolveRuntime: () => resolveRuntime() };
  };

  // 1. Early timed triggerBreakout("roam", { duration: 2 }) while coLead === null
  //    stays docked until init, replays as timed (manualOverride === false), and auto-returns to docked.
  {
    const { rig, container, modeChanges, resolveRuntime } = makeHarness();
    const mountPromise = rig.mount(container, {
      width: 280, height: 240, dpr: 2,
      viewport: { width: 1680, height: 960, dpr: 2 },
      anchorRect: { left: 0, top: 694, width: 280, height: 240 }
    });
    assert.equal(rig.getCoLeadState(), null);
    assert.equal(rig.triggerBreakout("roam", { duration: 2, reason: "early-test" }), "docked");
    assert.equal(rig.getRenderMode(), "docked", "early triggerBreakout must not pollute renderMode before coLead init");
    assert.equal(container.dataset.renderMode, "docked");
    assert.deepEqual(modeChanges, []);

    resolveRuntime();
    await mountPromise;

    assert.equal(rig.getRenderMode(), "roam", "buffered breakout must replay once coLead initializes");
    assert.equal(container.dataset.renderMode, "roam");
    const initState = rig.getCoLeadState();
    assert.equal(initState.breakoutActive, true);
    assert.equal(initState.breakoutMode, "roam");
    assert.equal(initState.breakout.manualOverride, false, "replayed breakout must be timed, never manualOverride=true");
    assert.deepEqual(modeChanges, ["roam"]);

    const view = rig.view("stand", null, "idle", []);
    for (let i = 1; i <= 48; i++) {
      view.render(i * 0.05, { x: 0, y: 0 }, null, {});
    }
    assert.equal(rig.getRenderMode(), "docked", "timed roam breakout must automatically return to docked");
    assert.equal(container.dataset.renderMode, "docked");
    assert.equal(rig.getCoLeadState().breakoutActive, false);
    assert.equal(rig.getCoLeadState().breakout.manualOverride, false);
    assert.deepEqual(modeChanges, ["roam", "docked"]);
    rig.dispose();
  }

  // 2. abortBreakout() before coLead init cancels the buffered breakout and keeps renderMode docked.
  {
    const { rig, container, modeChanges, resolveRuntime } = makeHarness();
    const mountPromise = rig.mount(container, {
      width: 280, height: 240, dpr: 2,
      viewport: { width: 1680, height: 960, dpr: 2 },
      anchorRect: { left: 0, top: 694, width: 280, height: 240 }
    });
    rig.triggerBreakout("roam", { duration: 2 });
    assert.equal(rig.abortBreakout("test-cancel"), true, "abortBreakout must report cancelling buffered breakout");
    assert.equal(rig.getRenderMode(), "docked");
    assert.equal(container.dataset.renderMode, "docked");

    resolveRuntime();
    await mountPromise;

    assert.equal(rig.getRenderMode(), "docked");
    assert.equal(container.dataset.renderMode, "docked");
    assert.equal(rig.getCoLeadState().breakoutActive, false);
    assert.equal(rig.getCoLeadState().breakout.manualOverride, false);
    assert.deepEqual(modeChanges, []);
    rig.dispose();
  }

  // 3. setRenderMode("docked") drops buffered breakout; explicit setRenderMode("bleed") remains manual.
  {
    const { rig, container, resolveRuntime } = makeHarness();
    const mountPromise = rig.mount(container, {
      width: 280, height: 240, dpr: 2,
      viewport: { width: 1680, height: 960, dpr: 2 },
      anchorRect: { left: 0, top: 694, width: 280, height: 240 }
    });
    rig.triggerBreakout("roam", { duration: 2 });
    assert.equal(rig.setRenderMode("docked"), "docked");
    resolveRuntime();
    await mountPromise;
    assert.equal(rig.getRenderMode(), "docked");
    assert.equal(rig.getCoLeadState().breakoutActive, false);
    rig.dispose();

    const m2 = makeHarness();
    const mp2 = m2.rig.mount(m2.container, {
      width: 280, height: 240, dpr: 2,
      viewport: { width: 1680, height: 960, dpr: 2 },
      anchorRect: { left: 0, top: 694, width: 280, height: 240 }
    });
    m2.rig.triggerBreakout("roam", { duration: 2 });
    assert.equal(m2.rig.setRenderMode("bleed"), "bleed");
    m2.resolveRuntime();
    await mp2;
    assert.equal(m2.rig.getRenderMode(), "bleed");
    assert.equal(m2.rig.getCoLeadState().breakout.manualOverride, true, "explicit setRenderMode must keep manualOverride=true");
    const view = m2.rig.view("stand", null, "idle", []);
    for (let i = 1; i <= 60; i++) view.render(i * 0.05, { x: 0, y: 0 }, null, {});
    assert.equal(m2.rig.getRenderMode(), "bleed");
    assert.equal(m2.rig.setRenderMode("docked"), "docked");
    m2.rig.dispose();
  }
});
