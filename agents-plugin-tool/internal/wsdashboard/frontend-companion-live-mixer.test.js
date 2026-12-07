const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const { pathToFileURL } = require("node:url");
const vm = require("node:vm");
const { loadCompanion, makeFakeElement, makeFakeVrmRuntime } = require("./testdata/companion-vrm-test-support.cjs");

const clipV2Entry = pathToFileURL(path.join(__dirname, "../../frontend/src/companion-clip-v2.ts")).href;
const v2Schema = "ws-companion-clip/v2";
const v1Schema = "ws-companion-clip/v1";
const timingIdRe = /^[a-z\d_-]{1,64}$/i;

function clipV2Json(key, steps, header = {}) {
  return JSON.stringify({ schema: v2Schema, key, dur: 2, fade: [0.1, 0.1], ...header, steps });
}

function clipV1Json(key) {
  return JSON.stringify({
    schema: v1Schema, key, duration_s: 1.5, loop: false,
    keyframes: [{ t: 0 }, { t: 0.5, head: { yaw_deg: 18 } }, { t: 1.5, head: { yaw_deg: 18 } }]
  });
}

function response(status, body = "") {
  return { status, ok: status === 200, text: async () => body };
}

function loadClipRuntimeModules(fetchFn, extraGlobals = {}) {
  const C = { clamp: (x, lo, hi) => Math.max(lo, Math.min(hi, x)) };
  const context = vm.createContext({ window: { WsCompanion: C }, fetch: fetchFn, AbortController, ...extraGlobals });
  for (const name of ["vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-clip", "clip-v2"]) {
    const file = path.join(__dirname, "assets", "dashboard-companion-" + name + ".js");
    vm.runInContext(fs.readFileSync(file, "utf8"), context, { filename: file });
  }
  return C;
}

const flush = () => new Promise(resolve => setImmediate(resolve));
const dummyInputs = { anchor() {} };

test("live clip runtime drives script base/overlays/spawns, base:null neutral, omitted base passive, and classic fallback", async () => {
  const engine = await import(clipV2Entry);
  const pack = {
    id: "pack-live", rev: "r1",
    actions: { legacy_nod: { key: "legacy_nod", kind: "clip", file: "clips/legacy_nod.clip.json" } },
    manifest: { clips_v2: { actions: [{ key: "pack_face" }] } }
  };
  const files = {
    "/api/companion/clips-v2/std/motion/wave.clip2.json": clipV2Json("wave", [["bone", "rightUpperArm", 20, 0, 0]], { loop: true }),
    "/api/companion/clips-v2/std/motion/laptop_work.clip2.json": clipV2Json("laptop_work", [["bone", "spine", 5, 0, 0]], { loop: true }),
    "/api/companion/packs/pack-live/clips-v2/pack_face.clip2.json?rev=r1": clipV2Json("pack_face", [["expr", "happy", 0.7]], { loop: true }),
    "/api/companion/packs/pack-live/clips/legacy_nod.clip.json?rev=r1": clipV1Json("legacy_nod")
  };
  const C = loadClipRuntimeModules(async url => (Object.hasOwn(files, url) ? response(200, files[url]) : response(404)));
  C.loadClipEngine = async () => engine;

  const spawns = [];
  const rt = C.clipV2.createRuntime(pack, undefined, { onSpawn: s => spawns.push(s) });
  await rt.warm();

  // 1. Script-declared base + overlay + spawn impulse dedupe.
  const desired = {
    base: { clip: "std:motion/wave", weight: 0.9 },
    overlays: [{ id: "face", clip: "pack_face", weight: 0.6 }],
    spawns: [{ id: "spark", seq: 1 }]
  };
  rt.setMixerState(desired);
  await flush();
  rt.sync("", "laptop_work", undefined, 1, false);
  const sources1 = rt.frame(0.1, dummyInputs);
  assert.equal(sources1.length, 2);
  const st1 = rt.getState();
  assert.equal(st1.key, "wave");
  assert.equal(st1.schema, v2Schema);
  assert.equal(st1.isSentinel, false);
  assert.deepEqual(st1.layers.map(l => l.id), ["base", "face"]);
  assert.equal(spawns.length, 1);
  // Repeating the same state does not re-fire spawn.
  rt.sync("", "laptop_work", undefined, 1, false);
  assert.equal(spawns.length, 1);

  // Without an onSpawn renderer, spawns[] diagnoses once per (id, seq) impulse.
  const spawnDiags = [];
  const rtNoSpawn = C.clipV2.createRuntime(pack, undefined, { onDiagnostic: msg => spawnDiags.push(msg) });
  await rtNoSpawn.warm();
  rtNoSpawn.setMixerState({ base: null, spawns: [{ id: "spark", seq: 1 }] });
  rtNoSpawn.setMixerState({ base: null, spawns: [{ id: "spark", seq: 1 }] });
  rtNoSpawn.setMixerState({ base: null, spawns: [{ id: "spark", seq: 2 }] });
  assert.equal(spawnDiags.length, 2);
  assert.match(spawnDiags[0], /spark/);
  rtNoSpawn.dispose();

  // Without an onSpawn renderer or explicit onDiagnostic callback, default console.debug sink reports diagnostics.
  const debugLogs = [];
  const CDefault = loadClipRuntimeModules(async () => response(404), {
    console: { debug: (...args) => debugLogs.push(args.join(" ")) }
  });
  CDefault.loadClipEngine = async () => engine;
  const rtDefault = CDefault.clipV2.createRuntime(pack);
  await rtDefault.warm();
  rtDefault.setMixerState({ base: null, spawns: [{ id: "spark", seq: 1 }] });
  rtDefault.setMixerState({ base: null, spawns: [{ id: "spark", seq: 1 }] });
  rtDefault.suspend(true, "dance.vrma");
  rtDefault.suspend(true, "dance.vrma");
  assert.equal(debugLogs.length, 2);
  assert.match(debugLogs[0], /\[companion-clip-v2\].*spark/);
  assert.match(debugLogs[1], /\[companion-clip-v2\].*dance\.vrma/);
  rtDefault.dispose();

  // 2. base: null yields neutral procedural (no base clip, no passive sentinel) while overlays continue.
  rt.setMixerState({ base: null, overlays: [{ id: "face", clip: "pack_face", weight: 0.6 }] });
  rt.sync("", "laptop_work", undefined, 2, false);
  // Advance past base fade-out (0.1s).
  rt.frame(0.15, dummyInputs);
  const stNeutral = rt.getState();
  assert.deepEqual(stNeutral.layers.map(l => l.id), ["face"]);
  assert.equal(stNeutral.key, "pack_face");

  // 3. Omitted base delegates to passive sentinel while overlays continue.
  rt.setMixerState({ overlays: [{ id: "face", clip: "pack_face", weight: 0.6 }] });
  const passiveSync = rt.sync("", "laptop_work", undefined, 3, false);
  assert.equal(passiveSync.clipEntry.ref, "std:motion/laptop_work");
  assert.equal(passiveSync.isSentinel, true);
  await flush();
  rt.sync("", "laptop_work", undefined, 3, false);
  const sourcesPassive = rt.frame(0.1, dummyInputs);
  assert.equal(sourcesPassive.length, 2);
  const stPassive = rt.getState();
  assert.deepEqual(stPassive.layers.map(l => l.id), ["base", "face"]);
  assert.equal(stPassive.key, "laptop_work");
  assert.equal(stPassive.isSentinel, true);

  // 4. Classic fallback (setMixerState(null)) supports v1 clips via legacy adapter and clears activeClip when finished.
  rt.setMixerState(null);
  const v1Sync = rt.sync("legacy_nod", "laptop_work", undefined, 4, false);
  assert.equal(v1Sync.clipEntry.kind, "clip");
  await flush();
  rt.sync("legacy_nod", "laptop_work", undefined, 4, false);
  rt.frame(0.2, dummyInputs);
  const stV1 = rt.getState();
  assert.equal(stV1.key, "legacy_nod");
  assert.equal(stV1.schema, v1Schema);
  assert.equal(stV1.layers.length, 1);
  // Step through full v1 clip + fade-out; classic getState returns null once finished.
  for (let i = 0; i < 15; i++) rt.frame(0.15, dummyInputs);
  assert.equal(rt.getState(), null);

  rt.dispose();
});

test("resolvable directed clips replace the script base; clip-less beats keep base and overlays", async () => {
  const engine = await import(clipV2Entry);
  const pack = {
    id: "pack-dir", rev: "r1",
    manifest: { clips_v2: { actions: [{ key: "pack_face" }] } }
  };
  const files = {
    "/api/companion/clips-v2/std/motion/wave.clip2.json": clipV2Json("wave", [["bone", "rightUpperArm", 20, 0, 0]], { loop: true }),
    "/api/companion/clips-v2/std/motion/coffee.clip2.json": clipV2Json("coffee", [["bone", "leftUpperArm", 15, 0, 0]], { loop: false }),
    "/api/companion/packs/pack-dir/clips-v2/pack_face.clip2.json?rev=r1": clipV2Json("pack_face", [["expr", "happy", 0.8]], { loop: true })
  };
  const C = loadClipRuntimeModules(async url => (Object.hasOwn(files, url) ? response(200, files[url]) : response(404)));
  C.loadClipEngine = async () => engine;

  const rt = C.clipV2.createRuntime(pack);
  await rt.warm();

  rt.setMixerState({
    base: { clip: "std:motion/wave" },
    overlays: [{ id: "face", clip: "pack_face" }]
  });
  await flush();
  rt.sync("", "", undefined, 1, false);
  rt.frame(0.1, dummyInputs);
  assert.deepEqual(rt.getState().layers.map(l => `${l.id}:${l.key}`), ["base:wave", "face:pack_face"]);

  // Directed gesture overrides base while overlay continues.
  rt.sync("coffee", "", undefined, 2, false, { directedBeat: { gesture: "coffee" } });
  await flush();
  rt.sync("coffee", "", undefined, 2, false, { directedBeat: { gesture: "coffee" } });
  rt.frame(0.2, dummyInputs);
  assert.deepEqual(rt.getState().layers.map(l => `${l.id}:${l.key}`), ["base:coffee", "face:pack_face"]);
  const overlayTime = rt.getState().layers.find(l => l.id === "face").time;
  assert.ok(overlayTime >= 0.29, `overlay clock kept running: ${overlayTime}`);

  // Ending the directed clip restores the script base.
  rt.sync("", "", undefined, 3, false);
  rt.frame(0.2, dummyInputs);
  assert.deepEqual(rt.getState().layers.map(l => `${l.id}:${l.key}`), ["base:wave", "face:pack_face"]);

  // A clip-less directed beat keeps the script base and overlays active.
  rt.sync("", "", undefined, 4, false, { directedBeat: { pose: "stand", expression: "happy" } });
  rt.frame(0.2, dummyInputs);
  assert.deepEqual(rt.getState().layers.map(l => `${l.id}:${l.key}`), ["base:wave", "face:pack_face"]);

  // Ending the clip-less beat keeps the script base active.
  rt.sync("", "", undefined, 5, false);
  rt.frame(0.1, dummyInputs);
  assert.deepEqual(rt.getState().layers.map(l => `${l.id}:${l.key}`), ["base:wave", "face:pack_face"]);

  rt.dispose();
});

test("clip:mark canonicalizes std:motion/<key> to timingId <key>, preserves pack keys, and shares monotonic frameToken per frame", async () => {
  const engine = await import(clipV2Entry);
  const pack = {
    id: "pack-marks", rev: "r1",
    manifest: { clips_v2: { actions: [{ key: "pack_greet" }] } }
  };
  const files = {
    "/api/companion/clips-v2/std/motion/wave.clip2.json": clipV2Json("wave", [
      ["mark", "std_a"], ["bone", "head", 10, 0, 0], ["at", 0.05], ["mark", "std_b"], ["at", 0.2], ["mark", "std_c"]
    ], { loop: true, fade: [0, 0] }),
    "/api/companion/packs/pack-marks/clips-v2/pack_greet.clip2.json?rev=r1": clipV2Json("pack_greet", [
      ["mark", "pack_a"], ["expr", "happy", 0.5], ["at", 0.2], ["mark", "pack_b"]
    ], { loop: true, fade: [0, 0] })
  };
  const C = loadClipRuntimeModules(async url => (Object.hasOwn(files, url) ? response(200, files[url]) : response(404)));
  C.loadClipEngine = async () => engine;

  const rt = C.clipV2.createRuntime(pack);
  await rt.warm();

  const cbMarks = [];
  const hookMarks = [];
  rt.setMarkCallback((name, clip, timeSec, frameToken) => cbMarks.push({ name, clip, timeSec, frameToken }));
  rt.setMixerState({
    base: { clip: "std:motion/wave" },
    overlays: [{ id: "greet", clip: "pack_greet" }]
  });
  await flush();
  rt.sync("", "", undefined, 1, false);

  // Frame 1 crosses std_a, std_b (from std:motion/wave) and pack_a (from pack_greet).
  rt.frame(0.1, dummyInputs, { onMark: (name, clip, timeSec, frameToken) => hookMarks.push({ name, clip, timeSec, frameToken }) });
  assert.equal(cbMarks.length, 3);
  assert.deepEqual(cbMarks.map(m => [m.name, m.clip]), [
    ["std_a", "wave"],
    ["std_b", "wave"],
    ["pack_a", "pack_greet"]
  ]);
  for (const m of cbMarks) assert.ok(timingIdRe.test(m.clip), "clip id must satisfy timingId: " + m.clip);
  const token1 = cbMarks[0].frameToken;
  assert.equal(typeof token1, "number");
  assert.ok(cbMarks.every(m => m.frameToken === token1), "all marks in frame 1 share identical frameToken");
  assert.deepEqual(hookMarks, cbMarks);

  // Frame 2 crosses std_c and pack_b with a strictly greater shared frameToken.
  rt.frame(0.15, dummyInputs);
  const frame2Marks = cbMarks.slice(3);
  assert.deepEqual(frame2Marks.map(m => [m.name, m.clip]), [
    ["std_c", "wave"],
    ["pack_b", "pack_greet"]
  ]);
  assert.ok(frame2Marks[0].frameToken > token1);
  assert.equal(frame2Marks[0].frameToken, frame2Marks[1].frameToken);

  rt.dispose();
});

test("VRMA suspension freezes layered mixer clocks, diagnoses once per entry, and resumes cleanly", async () => {
  const engine = await import(clipV2Entry);
  const files = {
    "/api/companion/clips-v2/std/motion/wave.clip2.json": clipV2Json("wave", [["bone", "head", 15, 0, 0]], { loop: true })
  };
  const C = loadClipRuntimeModules(async url => (Object.hasOwn(files, url) ? response(200, files[url]) : response(404)));
  C.loadClipEngine = async () => engine;

  const diagnostics = [];
  const rt = C.clipV2.createRuntime({}, undefined, { onDiagnostic: msg => diagnostics.push(msg) });
  await rt.warm();

  rt.setMixerState({ base: { clip: "std:motion/wave" } });
  await flush();
  rt.sync("", "", undefined, 1, false);
  rt.frame(0.15, dummyInputs);
  const beforeSuspend = rt.getState().time;

  rt.suspend(true, "dance.vrma");
  assert.equal(rt.frame(0.2, dummyInputs).length, 0);
  rt.suspend(true, "dance.vrma");
  assert.equal(rt.frame(0.2, dummyInputs).length, 0);
  assert.equal(rt.getState().suspended, true);
  assert.ok(Math.abs(rt.getState().time - beforeSuspend) < 1e-8);
  assert.equal(diagnostics.length, 1);

  rt.suspend(false);
  assert.equal(rt.frame(0.1, dummyInputs).length, 1);
  assert.equal(rt.getState().suspended, false);
  assert.ok(Math.abs(rt.getState().time - (beforeSuspend + 0.1)) < 1e-8);

  rt.dispose();
});

test("makeVrmRig bridges pre-mount setters, laptop swap commit, mark callback, debug layers, and ownership-gated procedural layers", async () => {
  const engine = await import(clipV2Entry);
  let wallMs = 1000;
  const files = {
    "/api/companion/clips-v2/std/motion/wave.clip2.json": clipV2Json("wave", [
      ["mark", "wave_peak"], ["bone", "rightUpperArm", 25, 0, 0]
    ], { loop: true, fade: [0, 0] }),
    "/api/companion/clips-v2/std/motion/phone_typing.clip2.json": clipV2Json("phone_typing", [
      ["bone", "head", 8, 0, 0]
    ], { loop: true, fade: [0, 0] })
  };
  const { C, context } = loadCompanion({
    performance: { now: () => wallMs },
    fetch: async url => (Object.hasOwn(files, url) ? response(200, files[url]) : response(404))
  });
  for (const name of ["vrm-clip", "clip-v2"]) {
    const file = path.join(__dirname, "assets", "dashboard-companion-" + name + ".js");
    vm.runInContext(fs.readFileSync(file, "utf8"), context, { filename: file });
  }
  C.loadClipEngine = async () => engine;

  const { runtime } = makeFakeVrmRuntime("1");
  C.vrmExprInternals.loadVrmRuntime = async () => runtime;
  // Re-evaluate vrm.js so makeVrmRig captures the fake loadVrmRuntime.
  const vrmFile = path.join(__dirname, "assets", "dashboard-companion-vrm.js");
  vm.runInContext(fs.readFileSync(vrmFile, "utf8"), context, { filename: vrmFile });
  C.fetchPackAsset = async () => ({ buffer: new ArrayBuffer(8), rev: "r1" });

  // Track coLead.applyArmIK, exprCtrl.setCoLeadOverlay, and poseOwnership-driven arm touches.
  let armIkCalls = 0;
  const exprOverlays = [];
  const origSetOverlay = C.VrmExpressionController.prototype.setCoLeadOverlay;
  C.VrmExpressionController.prototype.setCoLeadOverlay = function (ov) {
    exprOverlays.push(ov);
    return origSetOverlay.call(this, ov);
  };
  let touchedBones = new Set();
  const origCoLead = C.createVrmCoLead;
  C.createVrmCoLead = opts => {
    const co = origCoLead(opts);
    const origApply = co.applyArmIK;
    co.applyArmIK = (...args) => { armIkCalls++; return origApply?.(...args); };
    const origStep = co.step;
    co.step = ctx => ({
      ...origStep(ctx),
      activeSentinel: "phone_typing",
      phoneHoldW: 0.9,
      phoneGazeW: 0.9,
      keyboardW: 0.8,
      exprOverlay: { happy: 0.5 },
      boneTargets: { spine: [0.4, 0, 0], head: [0.3, 0, 0] }
    });
    return co;
  };

  // Stub createClipRig minimally so renderClip executes clipRt.frame() end-to-end.
  C.createClipRig = (_eng, rigOpts) => ({
    frame(evaluate) {
      evaluate(dummyInputs);
      rigOpts.afterPose?.({ touched: touchedBones, full: false });
    },
    dispose() {}
  });

  const doc = {
    hidden: false,
    documentElement: makeFakeElement("html", null),
    addEventListener() {},
    removeEventListener() {},
    createElement(tag) { return makeFakeElement(tag, doc); }
  };
  doc.documentElement.dataset.rid = "session-a";
  const container = doc.createElement("div");
  const pack = { id: "p-rig", rev: "r1", modelFile: "a.vrm", manifest: {} };
  const mountErrors = [];
  const rig = C.makeVrmRig(pack, { onError: e => mountErrors.push(e), onClipError: e => mountErrors.push(e) });

  // Pre-mount contract: getCoLeadState() is null; setters buffer safely.
  assert.equal(rig.getCoLeadState(), null);
  const switches = [];
  const marks = [];
  rig.setUpdatePathActive(true);
  rig.setSessionSwitchCallback(changed => switches.push(changed));
  rig.setClipMarkCallback((name, clip, timeSec, frameToken) => marks.push({ name, clip, timeSec, frameToken }));
  assert.equal(rig.commitLaptopSwap(1), false);

  await rig.mount(container);
  await flush();
  assert.deepEqual(mountErrors, []);

  // Buffered updatePathActive and sessionSwitchCallback replayed on mount.
  const pre = rig.getCoLeadState();
  assert.ok(pre);
  assert.equal(pre.activeSessionId, "session-a");
  rig.onSessionSwitch("session-b", { nowMs: wallMs });
  const pending = rig.getCoLeadState();
  assert.equal(pending.pendingLaptopSwap, true);
  assert.deepEqual(switches, [true]);
  assert.equal(rig.commitLaptopSwap(pending.pendingLaptopSwapEpoch), true);
  assert.equal(rig.getCoLeadState().pendingLaptopSwap, false);
  assert.equal(rig.commitLaptopSwap(pending.pendingLaptopSwapEpoch), false);

  // 1. Script-declared base: null yields sentinel clip choice while coLead procedural layers stay gated by poseOwnership.
  // Omitted expression keeps passive coLead exprOverlay; explicit expression yields it.
  rig.setMixerState({ base: null, overlays: [{ id: "arm", clip: "std:motion/wave" }] });
  await flush();
  armIkCalls = 0;
  exprOverlays.length = 0;
  touchedBones = new Set();
  const view = rig.view("stand", null, "idle", []);
  view.render(1.0, { x: 0, y: 0 }, null, {});
  assert.equal(armIkCalls, 1, "base:null keeps coLead applyArmIK when poseOwnership leaves right arm unowned");
  assert.deepEqual(exprOverlays.at(-1), { happy: 0.5 }, "omitted expression keeps passive coLead exprOverlay");
  const dbgNeutral = rig.debugState();
  assert.equal(dbgNeutral.activeSentinel, "", "base:null yields coLead passive sentinel clip choice");
  assert.equal(dbgNeutral.activeClip.key, "wave");
  assert.deepEqual(dbgNeutral.layers.map(l => l.id), ["arm"]);
  assert.equal(marks.length, 1);
  assert.deepEqual([marks[0].name, marks[0].clip], ["wave_peak", "wave"]);
  assert.equal(typeof marks[0].frameToken, "number");

  // Explicit script expression yields coLead exprOverlay; right-arm ownership suppresses applyArmIK.
  rig.setMixerState({ base: null, expression: "focused", gaze: "camera", overlays: [{ id: "arm", clip: "std:motion/wave" }] });
  armIkCalls = 0;
  exprOverlays.length = 0;
  touchedBones = new Set(["rightUpperArm"]);
  view.render(1.02, { x: 0, y: 0 }, null, {});
  assert.equal(armIkCalls, 0, "right-arm poseOwnership suppresses coLead applyArmIK");
  assert.equal(exprOverlays.at(-1), null, "explicit script expression yields coLead exprOverlay");

  // 2. Omitted base delegates passive sentinel & coLead applyArmIK while overlay continues.
  rig.setMixerState({ overlays: [{ id: "arm", clip: "std:motion/wave" }] });
  touchedBones = new Set();
  view.render(1.05, { x: 0, y: 0 }, null, {});
  await flush();
  armIkCalls = 0;
  exprOverlays.length = 0;
  view.render(1.1, { x: 0, y: 0 }, null, {});
  assert.ok(armIkCalls >= 1, "omitted base keeps coLead applyArmIK");
  assert.deepEqual(exprOverlays.at(-1), { happy: 0.5 }, "omitted expression keeps passive coLead exprOverlay");
  const dbgPassive = rig.debugState();
  assert.equal(dbgPassive.activeSentinel, "phone_typing");
  assert.deepEqual(dbgPassive.layers.map(l => `${l.id}:${l.key}`), ["base:phone_typing", "arm:wave"]);

  // 3. Classic fallback (setMixerState(null)) drops script overlay and keeps passive sentinel.
  rig.setMixerState(null);
  view.render(1.15, { x: 0, y: 0 }, null, {});
  view.render(1.25, { x: 0, y: 0 }, null, {});
  const dbgClassic = rig.debugState();
  assert.equal(dbgClassic.activeClip.key, "phone_typing");
  assert.deepEqual(dbgClassic.layers.map(l => l.id), ["base"]);

  rig.dispose();
});
