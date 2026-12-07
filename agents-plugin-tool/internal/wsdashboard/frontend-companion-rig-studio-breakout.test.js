const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

test("Studio adds breakout lean after mixing, eases docked, and resets preview sequences", () => {
  const bones = Object.fromEntries(["spine", "chest"].map(name => [name, {
    quaternion: { x: 0, y: 0, z: 0, w: 1, set(x, y, z, w) { Object.assign(this, { x, y, z, w }); } }
  }]));
  // The mixer writes a non-neutral pose each frame; breakout must remain additive.
  const mixedX = 0.05, mixedW = Math.sqrt(1 - mixedX * mixedX);
  const C = {
    clamp: (x, lo, hi) => Math.max(lo, Math.min(hi, x)),
    clipV2: { schema: "ws-companion-clip/v2" },
    createClipRig: () => ({
      frame(sample) {
        sample({});
        for (const bone of Object.values(bones)) bone.quaternion.set(mixedX, 0, 0, mixedW);
      },
      dispose() {}
    })
  };
  const context = vm.createContext({ window: { WsCompanion: C } });
  for (const name of ["vrm-motion", "vrm-actuators", "rig-studio-preview"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", `dashboard-companion-${name}.js`), "utf8"), context);
  }
  const vrm = { scene: { traverse() {}, updateMatrixWorld() {} },
    humanoid: { getNormalizedBoneNode: name => bones[name] } };
  const preview = C.rigStudioPreview.createClip({ vrm });
  let breakout = { mode: "bleed", target: "rail-alert", reason: "rail-alert", seq: 1 };
  const descriptor = () => ({ kind: "layered-mixer", frame: () => [], breakout: () => breakout });
  let asset = descriptor(), total = 0;
  const frame = (count = 1) => {
    for (let i = 0; i < count; i++) preview.sample(asset, total += 1 / 60, 1 / 60);
  };
  const delta = name => {
    const q = bones[name].quaternion;
    return Math.hypot(q.x - mixedX, q.y, q.z, q.w - mixedW);
  };
  frame(30);
  assert.ok(delta("spine") > 0.001);
  assert.ok(delta("chest") > 0.001);
  const lean = delta("spine");
  breakout = { mode: "docked", seq: 2 };
  frame(120);
  assert.ok(delta("spine") < lean * 0.05, "docked returns toward the mixed pose");
  breakout = { mode: "bleed", target: "rail-alert", reason: "rail-alert", seq: 1 };
  frame(30);
  assert.ok(delta("spine") < lean * 0.05, "replayed sequence cannot restart bleed");
  asset = descriptor();
  frame(30);
  assert.ok(delta("spine") > 0.001, "replacement accepts a lower sequence");
  breakout = undefined;
  frame();
  assert.equal(delta("spine"), 0, "stop clears lean");
  breakout = { mode: "bleed", target: "rail-alert", reason: "rail-alert", seq: 1 };
  frame(30);
  assert.ok(delta("spine") > 0.001, "restart accepts the first sequence");
  preview.sample(null, total, 0);
  frame(30);
  assert.ok(delta("spine") > 0.001, "cleared preview resets dedupe");
  preview.dispose();
});
