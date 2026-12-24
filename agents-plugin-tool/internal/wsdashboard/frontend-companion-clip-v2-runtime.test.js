const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { pathToFileURL } = require("node:url");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const generated = path.join(__dirname, "assets/generated/companion-clip-v2.mjs");
const engineReady = fs.existsSync(generated) ? {} : { skip: process.env.WS_REQUIRE_FRONTEND_BUILD !== "1" };
const schema = "ws-companion-clip/v2";
const raw = (key, steps) => JSON.stringify({ schema, key, dur: 1, steps });
const response = (status, body = "") => ({ status, ok: status === 200, text: async () => body });

function loadModules(fetch) {
  const C = { clamp: (x, min, max) => Math.max(min, Math.min(max, x)) };
  const context = vm.createContext({ window: { WsCompanion: C }, fetch });
  for (const name of ["vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-clip", "clip-v2", "vrm-clip-solvers", "vrm-clip-rig", "vrm-expr", "vrm-motion", "vrm-actuators", "vrm-avatar", "rig-studio-preview"]) {
    const file = path.join(__dirname, "assets", "dashboard-companion-" + name + ".js");
    vm.runInContext(fs.readFileSync(file, "utf8"), context, { filename: file });
  }
  return C;
}

test("runtime fetches a single pinned clip dependency closure and never falls back from declared v2", engineReady, async () => {
  const engine = await import(pathToFileURL(generated).href);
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
  const engine = await import(pathToFileURL(generated).href);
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

test("stock arm clips are selectable by default; pack actions retain precedence", () => {
  const C = loadModules(async () => response(404));
  const V2 = C.clipV2;
  const arms = ["coffee", "headrub", "point", "wave", "cheer"];
  assert.deepEqual([...V2.liveMotionKeys()], [...V2.motionKeys]);
  const entries = V2.catalog({});
  const gestures = C.vrmVocabulary({}).gestures;
  for (const key of arms) {
    assert.equal(V2.selection({}, entries, key, "").ref, "std:motion/" + key);
    assert.equal(Object.hasOwn(gestures, key), true, key);
    assert.ok(V2.motionKeys.includes(key), key); // asset list stays intact
  }
  for (const key of ["nod", "shake", "dangle", "laptop_work", "phone_check"]) {
    assert.equal(V2.selection({}, entries, key, "").ref, "std:motion/" + key);
    assert.equal(Object.hasOwn(gestures, key), true, key);
  }
  const pack = { manifest: { clips_v2: { actions: [{ key: "wave" }] } } };
  assert.equal(V2.selection(pack, V2.catalog(pack.manifest), "wave", "").source, "actions");
  assert.equal(V2.selection({}, entries, "wave", "").ref, "std:motion/wave");
  assert.equal(Object.hasOwn(C.vrmVocabulary({}).gestures, "wave"), true);
});

test("world rig evaluates a published IK target and follows a moving chest on both rig versions", engineReady, async () => {
  const C = loadModules();
  const engine = await import(pathToFileURL(generated).href);
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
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

test("desk#surface shares desk#spot position and uses the identity rotation", engineReady, async () => {
  const C = loadModules();
  const engine = await import(pathToFileURL(generated).href);
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
  const scene = new THREE.Scene(), root = new THREE.Group(), chest = new THREE.Bone();
  chest.position.set(.2, 1.1, -.3); root.add(chest); scene.add(root); scene.updateMatrixWorld(true);
  const vrm = { scene: root, meta: { metaVersion: "1" }, humanoid: {
    humanBones: { chest }, getNormalizedBoneNode: key => key === "chest" ? chest : undefined
  } };
  const rig = C.createClipRig(engine, { THREE, scene, vrm, framing: () => ({ bustSpan: .4, centerX: .3, chestY: 1.2, headZ: -.1 }) });
  const spot = rig.authorFrame().host.anchor("desk#spot");
  const surface = rig.authorFrame().host.anchor("desk#surface");
  assert.deepEqual(surface.position, spot.position);
  assert.deepEqual(Array.from(surface.rotation), [0, 0, 0, 1]);
  assert.notDeepEqual(spot.rotation, surface.rotation);
  rig.dispose();
});

test("pose-selected VRMA takes precedence over the built-in laptop_work overlay", engineReady, async () => {
  const engine = await import(pathToFileURL(generated).href);
  const requests = [];
  const C = loadModules(async url => {
    requests.push(url);
    return response(200, raw("laptop_work", [["bone", "chest", 1, 0, 0]]));
  });
  C.loadClipEngine = async () => engine;
  const runtime = C.clipV2.createRuntime({ animations: { seated: "seated.vrma" } });
  await runtime.warm();
  assert.equal(runtime.sync("", "laptop_work", undefined, 1, true), null);
  assert.deepEqual(requests, []);
  assert.equal(runtime.sync("", "laptop_work", undefined, 2, false).clipEntry.ref, "std:motion/laptop_work");
  assert.equal(requests.length, 1);
  runtime.dispose();
});

async function makeThreeRig() {
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
  const scene = new THREE.Scene(), root = new THREE.Group(), nodes = {};
  scene.add(root);
  function bone(name, parent, position) {
    const b = new THREE.Bone();
    b.position.set(...position);
    parent.add(b);
    nodes[name] = b;
    return b;
  }
  const hips = bone("hips", root, [0, 1, 0]);
  const chest = bone("chest", hips, [0, 0.25, 0]);
  bone("head", chest, [0, 0.25, 0]);
  const upper = bone("rightUpperArm", chest, [-0.18, 0, 0]);
  const lower = bone("rightLowerArm", upper, [0, -0.17, 0.1]);
  bone("rightHand", lower, [0, -0.02, 0.2]);
  const vrm = { scene: root, update() {}, meta: { metaVersion: "1" }, humanoid: {
    humanBones: nodes, getNormalizedBoneNode: key => nodes[key]
  } };
  return { THREE, scene, root, nodes, vrm };
}

test("clip host uses live phase carriers and distinct deterministic scrub clocks", engineReady, async () => {
  const C = loadModules();
  const engine = await import(pathToFileURL(generated).href);
  const { THREE, scene, vrm } = await makeThreeRig();
  const rig = C.createClipRig(engine, { THREE, scene, vrm });
  const wanted = ["typing", "breath", "idle"];
  const phases = { typing: 9, breath: 4, idleRoll: 2 };
  const targets = C.vrmCoLeadPose.computeCoLeadTargets({ elapsed: 1, phases });
  const sample = config => {
    let values;
    rig.frame(host => { values = wanted.map(key => host.clock(key)); return []; }, config);
    return values;
  };
  assert.deepEqual(sample({ total: 1, dt: 0.01, targets }), [9, 4, 2]);
  phases.breath = 5;
  assert.deepEqual(sample({ total: 1.01, dt: 0.01, targets }), [9, 5, 2]);
  assert.deepEqual(sample({ total: 0.5, dt: 0, scrub: true }), [3.1, 0.71, 0.24]);
  rig.dispose();
});

test("Studio look scrubbing restores neutral gaze and applies a partial look once per sample", engineReady, async () => {
  const C = loadModules();
  const engine = await import(pathToFileURL(generated).href);
  const { THREE, scene, vrm } = await makeThreeRig();
  const lookTarget = new THREE.Object3D();
  scene.add(lookTarget);
  const steps = [["at", 0.4], ["look", ["dir", 35, 5], { w: 0.5 }]];
  const closure = await engine.loadClipClosure("gaze", source => source === "v2" ? raw("gaze", steps) : undefined);
  const asset = { engine, program: engine.compileClosure(closure), document: closure.clips.get("gaze").document };
  const preview = C.rigStudioPreview.createClip({ THREE, scene, vrm, lookTarget });
  preview.sample(asset, 0.1, 0);
  const neutral = lookTarget.position.clone();
  preview.sample(asset, 0.6, 0);
  const authored = lookTarget.position.clone();
  assert.ok(authored.distanceTo(neutral) > 0.1);
  preview.sample(asset, 0.6, 0);
  assert.ok(lookTarget.position.distanceTo(authored) < 1e-9);
  preview.sample(asset, 0.1, 0);
  assert.ok(lookTarget.position.distanceTo(neutral) < 1e-9);
  preview.dispose();
});

test("native desk modes follow fingertip clearance and lock an authored world wrist as the pose moves", engineReady, async () => {
  const C = loadModules();
  const { THREE, root, nodes, vrm } = await makeThreeRig();
  const solvers = C.createClipWorldSolvers(THREE, vrm, new THREE.Quaternion());
  const effector = "hand_r";
  const wrist = new THREE.Vector3();
  for (const y of [0, 0.05]) {
    root.position.y = y;
    nodes.rightUpperArm.quaternion.identity();
    nodes.rightLowerArm.quaternion.identity();
    nodes.rightHand.quaternion.identity();
    const target = [-0.1, 1.13, 0.18];
    solvers.arm({ effector, solver: "desk_reach", point: target }, 1);
    nodes.rightHand.getWorldPosition(wrist);
    assert.ok(wrist.y >= target[1] && wrist.y - target[1] < 0.04);
    assert.ok(Math.abs(wrist.x + 0.18) < 1e-8, "reach preserves FK strafe");
    solvers.arm({ effector, solver: "desk_lock", point: target }, 1);
    assert.ok(nodes.rightHand.getWorldPosition(wrist).distanceTo(new THREE.Vector3(...target)) < 1e-5);
  }
});

test("a mixer's saccade-off freezes the actuator while preserving its gaze", engineReady, async () => {
  const C = loadModules();
  const engine = await import(pathToFileURL(generated).href);
  const { THREE, scene, vrm } = await makeThreeRig();
  const eyes = C.vrmActuators.createEyeActuator();
  let result, frozen;
  for (let i = 0; i < 80; i++) eyes.step(0.016, "on", "on");
  frozen = eyes.state.saccadeYaw;
  const rig = C.createClipRig(engine, { THREE, scene, vrm, baseEyes(_look, saccade, time) {
    eyes.step(time.dt, "on", saccade);
    result = eyes.follow(0.3, 0.15, time.dt);
  } });
  const closure = await engine.loadClipClosure("still", source => source === "v2"
    ? raw("still", [["reflex", "saccade", "off"]]) : undefined);
  const playback = engine.createPlayback(engine.compileClosure(closure));
  const frame = { total: 0.2, dt: 0.1 };
  for (let i = 0; i < 30; i++) rig.frame(host => playback.eval(frame.total, host).sources, frame);
  assert.equal(eyes.state.saccadeYaw, frozen);
  assert.ok(Math.abs(result.yaw - (0.3 + frozen)) < 1e-8);
  assert.ok(Math.abs(result.pitch - (0.15 + eyes.state.saccadePitch)) < 1e-8);
  rig.dispose();
});

test("default publishers keep unpolished arm gestures out and reference scenarios match", () => {
  const context = vm.createContext({ window: {} });
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-builtins.js"), "utf8"), context);
  const reference = fs.readFileSync(path.join(__dirname, "assets/companion/state-machine/reference.js"), "utf8");
  vm.runInContext(reference.replace(/export /g, "") + "\nwindow.reference = SCENARIOS;", context);
  const table = context.window.WsCompanionBuiltins.scenarios;
  assert.deepEqual(JSON.parse(JSON.stringify(context.window.reference)), JSON.parse(JSON.stringify(table)));
  for (const entry of Object.values(table)) {
    for (const beat of [entry, ...(entry.steps || [])]) {
      assert.ok(!["wave", "point", "headrub", "coffee", "cheer"].includes(beat.gesture));
    }
  }
});

test("every bundled sentinel yields to pack VRMA and explicit overrides retain precedence", engineReady, async () => {
  const engine = await import(pathToFileURL(generated).href);
  const C = loadModules(async url => {
    if (url.startsWith("/api/companion/clips-v2/std/")) {
      const relative = decodeURIComponent(url.split("/std/")[1]);
      return response(200, fs.readFileSync(path.join(__dirname, "assets/companion/clip-std", relative), "utf8"));
    }
    return response(200, raw("sleepy", [["bone", "leftUpperArm", 3, 2, 1]]));
  });
  C.loadClipEngine = async () => engine;
  for (const key of C.vrmClip.SENTINEL_KEYS) {
    const runtime = C.clipV2.createRuntime({ animations: { seated: "seated.vrma" } });
    assert.equal(runtime.sync("", key, undefined, 1, false), null, "cold runtime is procedural");
    await runtime.warm();
    assert.equal(runtime.sync("", key, undefined, 1, true), null, key + " yields to VRMA");
    assert.equal(runtime.sync("", key, undefined, 2, false).clipEntry.ref, "std:motion/" + key);
    await new Promise(resolve => setImmediate(resolve));
    runtime.sync("", key, undefined, 2, false);
    assert.equal(runtime.getState().schema, schema, key);
    runtime.dispose();
    const pack = { sentinels: { [key]: { kind: "vrma", file: "authored.vrma" } },
      manifest: { clips_v2: { sentinels: { [key]: {} } } } };
    const override = C.clipV2.createRuntime(pack);
    await override.warm();
    assert.equal(override.sync("", key, undefined, 1, true).clipEntry.ref, key, "v2 beats VRMA and std");
    override.dispose();
    delete pack.manifest.clips_v2;
    const chosen = C.clipV2.selection(pack, C.clipV2.catalog(pack.manifest), "", key);
    assert.equal(chosen.kind, "vrma", "legacy override beats std");
  }
});

test("failed and pending sentinel loads release the previous clip to procedural motion", engineReady, async () => {
  const engine = await import(pathToFileURL(generated).href);
  const C = loadModules(async url => url.includes("/idle.clip2.json")
    ? response(200, raw("idle", [["bone", "head", 2, 0, 0]])) : response(404));
  C.loadClipEngine = async () => engine;
  const runtime = C.clipV2.createRuntime({});
  await runtime.warm();
  runtime.sync("", "idle");
  await new Promise(resolve => setImmediate(resolve));
  runtime.sync("", "idle");
  assert.equal(runtime.frame(.1, { anchor() {} }).length, 1);
  runtime.sync("", "sleepy");
  assert.equal(runtime.frame(.1, { anchor() {} }).length, 0, "pending state uses procedural");
  await new Promise(resolve => setImmediate(resolve));
  runtime.sync("", "sleepy");
  assert.equal(runtime.frame(.1, { anchor() {} }).length, 0, "failed state uses procedural");
  runtime.dispose();
});

test("canonical laptop rest anchor and detach stay deterministic through replay", engineReady, async () => {
  const C = loadModules();
  const engine = await import(pathToFileURL(generated).href);
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
  for (const canonical of [true, false]) {
    const scene = new THREE.Scene(), root = new THREE.Group(), laptop = new THREE.Group();
    scene.add(root, laptop); laptop.name = "ws-colead-laptop"; laptop.position.set(.3, .7, -.2);
    scene.updateMatrixWorld(true);
    const rest = { pos: [.3, .7, -.2], quat: [0, 0, 0, 1] };
    const vrm = { scene: root, meta: { metaVersion: "1" }, humanoid: { humanBones: {}, getNormalizedBoneNode() {} } };
    const rig = C.createClipRig(engine, { THREE, scene, vrm, getProps: () => [laptop],
      getPropRestWorld: canonical ? () => rest : undefined });
    const text = JSON.stringify({ schema, key: "rest", dur: 2, steps: [
      ["prop", "laptop", ["detach"], { show: true, offset: [0, ["sig", "rail.vel"], 0] }]
    ] });
    const program = engine.compileClosure(await engine.loadClipClosure("rest", () => text));
    const playback = engine.createPlayback(program);
    for (const scrub of [true, false]) for (const t of [0, .06, .62, 1.10, 0, .62, .06, 0]) {
      const dip = t === 0 || t === .62 ? 0 : -.34;
      const at = (total, host) => playback.eval(total, host, { scrub: true }).sources;
      rig.frame(host => playback.eval(t, host, { scrub }).sources, {
        total: t, dt: .016, scrub, signals: { "rail.vel": dip },
        continuity: { key: program, inputs: program, time: t, duration: 2, periodic: false, at }
      });
      assert.deepEqual(laptop.position.toArray(), [.3, .7 + dip, -.2]);
      const anchor = rig.authorFrame().host.anchor("desk#laptop");
      assert.deepEqual(Array.from(anchor.position), rest.pos);
      assert.deepEqual(Array.from(anchor.rotation), rest.quat);
    }
    rig.dispose();
  }
  for (const file of ["dashboard-companion-vrm.js", "dashboard-companion-rig-studio-stage.js"])
    assert.match(readAssetSource("wsdashboard", file), /getPropRestWorld: (?:name|\(\w+, \w+, \w+\)) =>/);
});

test("lazy coffee creation releases its original rest before a fresh detach", engineReady, async () => {
  const C = loadModules();
  const engine = await import(pathToFileURL(generated).href);
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
  for (const placement of [["world", ["add", ["pos_of", "desk#surface"], [1, 2, 3]]], ["attach", "desk#surface"]]) {
    for (const replay of [false, true]) {
      const scene = new THREE.Scene(), root = new THREE.Group(); scene.add(root);
      const vrm = { scene: root, meta: { metaVersion: "1" }, humanoid: { humanBones: {}, getNormalizedBoneNode() {} } };
      const rig = C.createClipRig(engine, { THREE, scene, vrm });
      async function make(placement) {
        const text = JSON.stringify({ schema, key: "coffee", dur: 2, steps: [["prop", "coffee", placement, { show: true }]] });
        return engine.createPlayback(engine.compileClosure(await engine.loadClipClosure("coffee", () => text)));
      }
      const moved = await make(placement);
      function frame(playback, t) {
        const at = (total, host) => playback.eval(total, host, { scrub: true }).sources;
        rig.frame(host => playback.eval(t, host, { scrub: true }).sources, { total: t, dt: 0, scrub: true,
          continuity: replay ? { key: playback, inputs: playback, time: t, duration: 2, periodic: false, at } : undefined });
      }
      frame(moved, 0); frame(moved, .4);
      const cup = scene.getObjectByName("ws-clip-coffee");
      assert.ok(cup); assert.notDeepEqual(cup.position.toArray(), [0, 0, 0]);
      rig.frame(() => [], { total: .5, dt: 0, scrub: true });
      assert.deepEqual(cup.position.toArray(), [0, 0, 0]);
      const detached = await make(["detach"]);
      for (const t of [0, .06, .62, 1.10, 0]) {
        frame(detached, t);
        assert.deepEqual(cup.position.toArray(), [0, 0, 0]);
        assert.deepEqual(cup.quaternion.toArray(), [0, 0, 0, 1]);
      }
      rig.dispose();
    }
  }
});

test("clip-rig prop inventory exposes only the scene-mounted coffee cup, lazily", engineReady, async () => {
  const C = loadModules();
  const engine = await import(pathToFileURL(generated).href);
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
  const text = JSON.stringify({ schema, key: "coffee", dur: 2, steps: [["prop", "coffee", ["world", ["add", ["pos_of", "desk#surface"], [1, 2, 3]]], { show: true }]] });
  const program = engine.compileClosure(await engine.loadClipClosure("coffee", () => text));
  const vrmFor = root => ({ scene: root, meta: { metaVersion: "1" }, update() {}, lookAt: {}, expressionManager: { expressions: [], setValue() {}, update() {} }, humanoid: { humanBones: {}, getNormalizedBoneNode() {} } });
  {
    const scene = new THREE.Scene(), root = new THREE.Group(); scene.add(root);
    const rig = C.createClipRig(engine, { THREE, scene, vrm: vrmFor(root) });
    assert.equal(rig.getPropObjects().length, 0, "no inventory before lazy creation");
    assert.equal(scene.getObjectByName("ws-clip-coffee"), undefined, "inventory must not force cup creation or expose replayCup");
    rig.frame(host => engine.createPlayback(program).eval(0, host, { scrub: true }).sources, { total: 0, dt: 0, scrub: true });
    const cup = scene.getObjectByName("ws-clip-coffee");
    assert.ok(cup);
    assert.equal(rig.getPropObjects().length, 1);
    assert.equal(rig.getPropObjects()[0], cup);
    assert.ok(rig.getPropObjects().every(object => object.name === "ws-clip-coffee" && object.parent === scene));
    scene.remove(cup);
    assert.equal(rig.getPropObjects().length, 0, "detached cup is not a renderable capture prop");
    rig.dispose();
  }
  {
    const scene = new THREE.Scene(), root = new THREE.Group(); scene.add(root);
    const preview = C.rigStudioPreview.createClip({ THREE, scene, vrm: vrmFor(root) });
    assert.equal(preview.getPropObjects().length, 0, "preview forwards an empty inventory before sampling");
    preview.sample({ document: { schema }, engine, program }, 0, 0);
    const cup = scene.getObjectByName("ws-clip-coffee");
    assert.ok(cup);
    assert.equal(preview.getPropObjects().length, 1, "preview forwards only the real cup (never replayCup)");
    assert.equal(preview.getPropObjects()[0], cup);
    preview.dispose();
    assert.equal(preview.getPropObjects().length, 0);
  }
});

test("frames without prop tracks never capture prop rest snapshots", engineReady, async () => {
  const C = loadModules();
  const engine = await import(pathToFileURL(generated).href);
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
  const scene = new THREE.Scene(), root = new THREE.Group(), laptop = new THREE.Group();
  scene.add(root, laptop); laptop.name = "ws-colead-laptop";
  let captures = 0;
  laptop.getWorldPosition = () => { captures++; throw new Error("unexpected rest snapshot"); };
  const vrm = { scene: root, meta: { metaVersion: "1" }, humanoid: { humanBones: {}, getNormalizedBoneNode() {} } };
  const rig = C.createClipRig(engine, { THREE, scene, vrm, getProps: () => [laptop] });
  for (let i = 0; i < 20; i++) rig.frame(() => [], { total: i / 60, dt: 1 / 60 });
  assert.equal(captures, 0);
  assert.equal(scene.getObjectByName("ws-clip-coffee"), undefined);
  rig.dispose();
});
