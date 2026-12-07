const assert = require("node:assert/strict");
const path = require("node:path");
const test = require("node:test");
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





test("deterministic six-color session palette survives explicit appearance commits", () => {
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

  const co = C.createVrmCoLead({});
  co.syncInitialSession("palette-a");
  assert.equal(co.getCoLeadState().laptopAccent, C.sessionAccentForKey("palette-a").hex);
  co.onSessionSwitch("palette-b");
  assert.equal(co.getCoLeadState().pendingLaptopSwap, true);
  assert.equal(co.commitLaptopSwap(co.getCoLeadState().pendingLaptopSwapEpoch), true);
  assert.equal(co.getCoLeadState().laptopAccent, C.sessionAccentForKey("palette-b").hex);
  co.dispose();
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
    const initState = rig.getBreakoutState();
    assert.equal(initState.active, true);
    assert.equal(initState.mode, "roam");
    assert.equal(initState.manualOverride, false, "replayed breakout must be timed, never manualOverride=true");
    assert.deepEqual(modeChanges, ["roam"]);

    const view = rig.view("stand", null, "idle", []);
    for (let i = 1; i <= 48; i++) {
      view.render(i * 0.05, { x: 0, y: 0 }, null, {});
    }
    assert.equal(rig.getRenderMode(), "docked", "timed roam breakout must automatically return to docked");
    assert.equal(container.dataset.renderMode, "docked");
    assert.equal(rig.getBreakoutState().active, false);
    assert.equal(rig.getBreakoutState().manualOverride, false);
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
    assert.equal(rig.getBreakoutState().active, false);
    assert.equal(rig.getBreakoutState().manualOverride, false);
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
    assert.equal(rig.getBreakoutState().active, false);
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
    assert.equal(m2.rig.getBreakoutState().manualOverride, true, "explicit setRenderMode must keep manualOverride=true");
    const view = m2.rig.view("stand", null, "idle", []);
    for (let i = 1; i <= 60; i++) view.render(i * 0.05, { x: 0, y: 0 }, null, {});
    assert.equal(m2.rig.getRenderMode(), "bleed");
    assert.equal(m2.rig.setRenderMode("docked"), "docked");
    m2.rig.dispose();
  }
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
    assert.equal(rig.debugState().coLead.laptopAccent, "#38bdf8");

    // Verify disposal cleanly removes laptopGroup and screenLight from scene.
    const pointLightsBefore = capturedScene.children.filter(c => c.isPointLight).length;
    assert.equal(pointLightsBefore, 1, "screen bounce PointLight should be attached");
    rig.dispose();
    assert.equal(capturedScene.children.some(c => c.name === "ws-colead-laptop"), false, "dispose must remove laptop prop from scene");
    assert.equal(capturedScene.children.filter(c => c.isPointLight).length, 0, "dispose must remove screen bounce light from scene");
  }
});
