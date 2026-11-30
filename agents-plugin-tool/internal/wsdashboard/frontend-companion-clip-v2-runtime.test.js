const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const generated = path.join(__dirname, "assets/generated/companion-clip-v2.mjs");
const engineReady = fs.existsSync(generated) ? {} : { skip: process.env.WS_REQUIRE_FRONTEND_BUILD !== "1" };
const schema = "ws-companion-clip/v2";
const raw = (key, steps) => JSON.stringify({ schema, key, dur: 1, steps });
const response = (status, body = "") => ({ status, ok: status === 200, text: async () => body });

function loadModules(fetch) {
  const C = {};
  const context = vm.createContext({ window: { WsCompanion: C }, fetch });
  for (const name of ["vrm-ik", "vrm-clip", "clip-v2", "vrm-clip-solvers", "vrm-clip-rig"]) {
    const file = path.join(__dirname, "assets", "dashboard-companion-" + name + ".js");
    vm.runInContext(fs.readFileSync(file, "utf8"), context, { filename: file });
  }
  return C;
}

test("runtime fetches a single pinned clip dependency closure and never falls back from declared v2", engineReady, async () => {
  const engine = await import(generated);
  const root = raw("root", [["blend", "other"]]);
  const child = raw("other", [["bone", "head", 10, 0, 0]]);
  const seen = [];
  const pack = {
    id: "test pack", rev: "first",
    manifest: { clips_v2: { actions: [{ key: "root" }, { key: "broken" }] } }
  };
  const C = loadModules(async url => {
    seen.push(url);
    pack.rev = "second";
    if (url.includes("root.clip2.json")) return response(200, root);
    if (url.includes("other.clip2.json")) return response(200, child);
    return response(404);
  });
  const loaded = await C.clipV2.open(pack, "root", undefined, engine);
  assert.equal(loaded.raw, root);
  assert.equal(loaded.duration, 1);
  assert.equal(loaded.program.closure.clips.size, 2);
  assert.deepEqual(seen, [
    "/api/companion/packs/test%20pack/clips-v2/root.clip2.json?rev=first",
    "/api/companion/packs/test%20pack/clips-v2/other.clip2.json?rev=first"
  ]);
  seen.length = 0;
  await assert.rejects(C.clipV2.open(pack, "broken", undefined, engine), /broken:.*Clip request failed/);
  assert.deepEqual(seen, ["/api/companion/packs/test%20pack/clips-v2/broken.clip2.json?rev=second"]);
});

test("built-in action is fully loaded before activation on the shared player", engineReady, async () => {
  const engine = await import(generated);
  let finish;
  const calls = [];
  const C = loadModules(url => {
    calls.push(url);
    return new Promise(resolve => { finish = resolve; });
  });
  C.loadClipEngine = async () => engine;
  const runtime = C.clipV2.createRuntime(null);
  await runtime.warm();
  assert.equal(runtime.sync("wave", null).clipEntry.ref, "std:motion/wave");
  assert.deepEqual(calls, ["/api/companion/clips-v2/std/motion/wave.clip2.json"]);
  assert.equal(runtime.getState(), null);
  assert.equal(runtime.isOneShotActive(), true);
  finish(response(200, raw("wave", [["bone", "rightHand", 0, 10, 5]])));
  await new Promise(resolve => setImmediate(resolve));
  runtime.sync("wave", null);
  const sources = runtime.frame(0.1, { anchor() {} });
  assert.equal(sources.length, 1);
  assert.equal(runtime.getState().schema, schema);
});

test("world rig evaluates a published IK target and follows a moving chest on both rig versions", engineReady, async () => {
  const C = loadModules();
  const engine = await import(generated);
  const { THREE } = await import(path.join(__dirname, "assets/companion-vrm-runtime.mjs"));
  const data = raw("root", [["ik", "hand_r", ["rel", "chest", -0.25, -0.15, 0.3], { avoid: false }]]);
  const asset = await engine.loadClipClosure("root", source => source === "v2" ? data : undefined);
  const playback = engine.createPlayback(engine.compileClosure(asset));
  for (const metaVersion of ["0", "1"]) {
    const scene = new THREE.Scene(), root = new THREE.Group();
    scene.add(root);
    if (metaVersion === "0") root.rotation.y = Math.PI;
    const nodes = {};
    function bone(name, parent, position) {
      const node = new THREE.Bone();
      const [x, y, z] = position;
      const flip = metaVersion === "0" ? -1 : 1;
      node.position.set(x * flip, y, z * flip);
      parent.add(node);
      nodes[name] = node;
      return node;
    }
    const hips = bone("hips", root, [0, 1, 0]);
    const chest = bone("chest", hips, [0, 0.25, 0]);
    const shoulder = bone("rightShoulder", chest, [-0.12, 0.08, 0]);
    const upper = bone("rightUpperArm", shoulder, [-0.06, 0, 0]);
    const lower = bone("rightLowerArm", upper, [-0.2, 0, 0]);
    const hand = bone("rightHand", lower, [-0.2, 0, 0]);
    bone("head", chest, [0, 0.23, 0]);
    const vrm = { scene: root, meta: { metaVersion }, humanoid: {
      humanBones: nodes, getNormalizedBoneNode: key => nodes[key]
    } };
    const rig = C.createClipRig(engine, { THREE, scene, vrm });
    const world = new THREE.Vector3();
    const sample = (x, total) => {
      root.position.x = x;
      rig.frame(inputs => playback.eval(total, inputs, { scrub: true }).sources, { total, dt: 0, scrub: true });
      hand.getWorldPosition(world);
      assert.ok(world.distanceTo(new THREE.Vector3(x - 0.25, 1.25 - 0.15, 0.3)) < 1e-5);
    };
    sample(0, 0);
    sample(0.12, 0.8);
    // The legacy world-space conversion uses the same live chest after load.
    const chain = C.vrmIk.measureArmChain(vrm, "right", THREE);
    const local = [0.12, 0.1, 0.07];
    const before = C.vrmIk.chestLocalToWorld(local, chain);
    root.position.x += 0.25;
    const after = C.vrmIk.chestLocalToWorld(local, chain);
    assert.ok(Math.abs(after[0] - before[0] - 0.25) < 1e-8);
    rig.dispose();
  }
});
