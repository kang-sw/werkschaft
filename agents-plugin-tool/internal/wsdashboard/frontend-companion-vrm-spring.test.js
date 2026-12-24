const test = require("node:test");
const assert = require("node:assert/strict");
const { loadCompanion } = require("./testdata/companion-vrm-test-support.cjs");

function fixture() {
  const { C } = loadCompanion();
  const calls = [], steps = [];
  let resets = 0;
  const vrm = {
    humanoid: { update() { calls.push("human"); } },
    lookAt: { autoUpdate: false, update(dt) { calls.push("look"); assert.equal(dt, vrm.dt); } },
    expressionManager: { update() { calls.push("expression"); } },
    nodeConstraintManager: { update() { calls.push("constraint"); } },
    springBoneManager: { reset() { resets++; }, update(dt) { calls.push("spring"); steps.push(dt); } },
    materials: [0, 1].map(i => ({ update(dt) { calls.push("material" + i); assert.equal(dt, vrm.dt); } }))
  };
  return { vrm, calls, steps, stepper: C.vrmSpring.createSpringStepper({ state: { vrm } }), resets: () => resets };
}

for (const dt of [1/60, .008, .05, .1, .25, .5, 1/6]) {
  test(`bounded spring steps and exact subsystem order at ${dt}`, () => {
    const f = fixture(); f.vrm.dt = dt; f.stepper.update(dt, 0);
    assert.ok(f.steps.length >= 1 && f.steps.length <= 4);
    assert.ok(f.steps.every(d => d <= 1/60));
    assert.ok(Math.abs(f.steps.reduce((a,b) => a+b, 0) - Math.min(dt, .05)) < 1e-12);
    if (dt <= 1/60) assert.deepEqual(f.steps, [dt]);
    assert.deepEqual(f.calls, ["human", "look", "expression", "constraint", ...f.steps.map(() => "spring"), "material0", "material1"]);
    f.steps.length = 0; f.vrm.dt = 1/60; f.stepper.update(1/60, 0);
    assert.deepEqual(f.steps, [1/60]);
  });
}

test("marks track all executed frames including physics-off frames", () => {
  const f = fixture();
  for (const now of [0, 167, 334, 584]) f.stepper.mark(now);
  assert.equal(f.resets(), 0);
  f.stepper.mark(835); assert.equal(f.resets(), 1);
  f.stepper.mark(1002); assert.equal(f.resets(), 1);
  f.stepper.mark(1502); assert.equal(f.resets(), 2);
});

const { makeFakeElement, makeFakeVrmRuntime } = require("./testdata/companion-vrm-test-support.cjs");
test("real viewport abort resets only a cleared breakout", () => {
  const doc = { createElement: tag => makeFakeElement(tag, doc) };
  const { C } = loadCompanion({ document: doc });
  let resets = 0;
  const S = { options: {}, breakout: { setManualMode() {} }, container: doc.createElement("div"),
    vrm: { springBoneManager: { reset() { resets++; } } } };
  const vp = C.vrmViewport.create({ state: S });
  vp.abortBreakoutViewport(false, false); assert.equal(resets, 0);
  vp.abortBreakoutViewport(true, false); assert.equal(resets, 1);
  vp.abortBreakoutViewport(false, true); assert.equal(resets, 1);
  for (const mode of ["bleed", "roam"]) {
    vp.setRenderMode(mode); vp.abortBreakoutViewport(false, false);
  }
  assert.equal(resets, 3);
});

test("framing sink resets on applied root translation only", async () => {
  const { C } = loadCompanion();
  const { runtime } = makeFakeVrmRuntime();
  const vrm = (await new runtime.GLTFLoader().parseAsync()).userData.vrm;
  let resets = 0;
  vrm.springBoneManager = { reset() { resets++; } };
  C.vrmStudio.measureBust = () => ({ centerX: 0, headZ: 0 });
  C.vrmStudio.solveBustFraming = () => ({ targetY: 1, dist: 2, frameHeight: 1, keyboardCrop: true });
  C.vrmStudio.measureFraming = () => ({});
  C.vrmStudio.measureAlphaTopRow = () => ({ ratio: .1 });
  C.vrmStudio.calibrateBustHeadroom = () => false;
  C.vrmCoLeadProps.solveBustSink = () => .2;
  const S = { vrm, runtime, camera: new runtime.THREE.PerspectiveCamera(), renderer: {},
    vp: { getAnchorRect: () => ({ width: 280, height: 240 }), markLaptopBoundsDirty() {},
      getRenderMode: () => "docked", getDimensions: () => ({ width: 280, height: 240 }), invalidateBounds() {} } };
  const avatar = C.vrmAvatar.create({ state: S });
  avatar.autoFrameBust(vrm); assert.equal(resets, 0);
  for (let i = 0; i < 6; i++) avatar.maybeCalibrateHeadroom({}, {});
  assert.equal(resets, 1); assert.equal(vrm.scene.position.y, -.2);
  avatar.autoFrameBust(vrm); assert.equal(resets, 2);
  avatar.autoFrameBust(vrm); assert.equal(resets, 2);
});

test("kick restores authored gravity even when a spring step throws", () => {
  const f = fixture(); f.vrm.dt = .05;
  const dir = { x: 0, y: -1, z: 0, multiplyScalar(n) { this.y *= n; }, length() { return 1; }, normalize() {}, set(x,y,z) { Object.assign(this,{x,y,z}); } };
  const settings = { gravityPower: .3, gravityDir: dir };
  f.vrm.springBoneManager.joints = new Set([{ settings }]);
  f.vrm.springBoneManager.update = () => { throw new Error("step failure"); };
  assert.throws(() => f.stepper.update(.05, .06), /step failure/);
  assert.equal(settings.gravityPower, .3); assert.equal(dir.y, -1); assert.equal(dir.z, 0);
});

test("live spring hook honors reset before updating, including off state", () => {
  const fs = require("node:fs"), path = require("node:path"), vm = require("node:vm");
  const { readAssetSource } = require("./testdata/asset-source.cjs");
  const source = readAssetSource("wsdashboard", "dashboard-companion-vrm.js");
  const hook = source.slice(source.indexOf("spring(step) {") + "spring(step) ".length, source.indexOf("          baseEyes()"));
  const calls = [];
  const S = { vrm: { springBoneManager: { reset() { calls.push("reset"); } },
    humanoid: { update() {} }, nodeConstraintManager: { update() {} }, expressionManager: { update() {} } } };
  const spring = vm.runInNewContext("(function(step) " + hook.trim().replace(/,$/, "") + ")", {
    S, clipContext: { kick: 0 }, springStepper: { update() { calls.push("update"); } }
  });
  spring({ state: "on", reset: true, dt: 1/60 }); assert.deepEqual(calls, ["reset", "update"]);
  spring({ state: "off", reset: true }); assert.deepEqual(calls, ["reset", "update", "reset"]);
});

 test("modified VRM assets remain below the byte guard", () => {
  const fs = require("node:fs"), path = require("node:path");
  for (const stem of ["vrm", "vrm-spring", "vrm-avatar", "vrm-viewport"]) {
    const raw = fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-" + stem + ".js"));
    assert.ok(raw.length < 40960, stem + ": " + raw.length);
  }
});
