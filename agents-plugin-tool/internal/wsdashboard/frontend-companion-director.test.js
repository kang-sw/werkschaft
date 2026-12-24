const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const { loadCompanion, makeFakeVrmRuntime } = require("./testdata/companion-vrm-test-support.cjs");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const source = name => readAssetSource("wsdashboard", `dashboard-companion-${name}.js`);
const plain = value => JSON.parse(JSON.stringify(value));
const flush = () => new Promise(resolve => setImmediate(resolve));
const pack = { id: "director", rev: "one", renderer: "vrm", manifest: { clips_v2: { actions:
  ["body", "accent", "script"].map(key => ({ key, expose: true })) } } };

function companion(globals) {
  const f = loadCompanion(globals);
  for (const name of ["vrm-clip", "clip-v2"]) vm.runInContext(source(name), f.context);
  return f;
}

test("director validates live clips, section, overlay sequence and today's gaze vocabulary", () => {
  const { C } = companion();
  const command = fields => C.directedCommand(fields, pack, C.scenarioRunner());
  const beat = fields => plain(command(fields).beats[0]);
  assert.deepEqual(beat({ clip: "body", section: "entry", overlay: "accent", seq: 17, gaze: "cursor" }),
    { clip: "body", section: "entry", overlay: "accent", overlaySeq: 17, gaze: "cursor" });
  assert.deepEqual(beat({ clip: "missing", section: "entry", overlay: "accent", seq: 0 }),
    { overlay: "accent", overlaySeq: 0 });
  assert.deepEqual(beat({ clip: "body", section: "bad section", overlay: "missing", seq: 2 }), { clip: "body" });
  assert.deepEqual(beat({ clip: "body", section: 5, overlay: {}, seq: 2 }), { clip: "body" });
  assert.equal(command({ section: "entry", clip: {}, overlay: "missing", gaze: "bad gaze" }), null);
  for (const seq of [-1, 1.5, Number.MAX_SAFE_INTEGER + 1, "4", NaN, undefined]) {
    assert.deepEqual(beat({ overlay: "accent", seq }), { overlay: "accent" });
  }
  assert.deepEqual(beat({ clip: "body", seq: 3 }), { clip: "body" });
  assert.deepEqual(beat({ gaze: "prop:laptop" }), { gaze: "prop:laptop" });
  assert.equal(command({ gaze: "prop:bad gaze" }), null);
  assert.deepEqual(beat({ clip: "wave", overlay: "nod" }), { clip: "wave", overlay: "nod" }, "live built-in resolver remains available");
  assert.equal(C.directedCommand({ clip: "body" }, { ...pack, manifest: {} }, C.scenarioRunner()), null,
    "validation follows the live pack, not a stale catalog");
});

test("director accepts object pops, drops bad fields independently and retains cue scenarios", () => {
  const { C } = companion(), runner = C.scenarioRunner();
  const command = fields => C.directedCommand(fields, pack, runner);
  assert.deepEqual(plain(command({ pop: { id: "sweat", at: "side", scale: 4 } }).pop), { id: "sweat", at: "side" });
  for (const at of ["bad at", 3, null, undefined]) {
    assert.deepEqual(plain(command({ pop: { id: "sweat", at } }).pop), { id: "sweat" });
  }
  for (const pop of ["sweat", {}, { id: "bad id", at: "head" }, { id: 3 }, null]) {
    assert.equal(command({ pop }), null);
  }
  const cue = command({ scenario: "mail_send" });
  assert.deepEqual(plain(cue.pop), { id: "mail_sent", at: "laptop" });
  assert.deepEqual(plain(cue.beats), []);
  assert.deepEqual(plain(command({ scenario: "mail_send", pop: { id: "sweat", at: "head" } }).pop), { id: "sweat", at: "head" });
  assert.deepEqual(plain(command({ scenario: "mail_send", pop: { id: "bad id" } }).pop), plain(cue.pop));
  assert.equal(command({ scenario: "mail_send", clip: "body" }).beats[0].clip, "body");
  const popOnly = command({ clip: "missing", section: "entry", overlay: "missing", gesture: "missing", expression: "missing",
    prop: "missing", pose: "bad pose", gaze: "bad gaze", fx: "missing", pop: { id: "sweat" }, quip: "" });
  assert.ok(popOnly);
  assert.deepEqual(plain(popOnly.beats), []);
  assert.equal(popOnly.quip, "");
  assert.deepEqual(plain(popOnly.pop), { id: "sweat" });
});

test("pop-only stage commands bypass body admission and respect speech visibility gates", () => {
  for (const accepts of [true, false]) {
    const { C } = companion(), pops = [], touches = [];
    const S = { model: pack, activeRid: "s", now: 0, doc: { hidden: false }, vrmRailVisible: true,
      runner: { acceptsDirect: () => accepts, direct: () => touches.push("beat") },
      rig: { pop: spec => { pops.push(plain(spec)); return "pop:sweat"; }, triggerGesture: () => touches.push("gesture"),
        startSpeech: () => touches.push("speech"), triggerBreakout: () => touches.push("breakout") } };
    for (const key of ["pose", "expression", "gaze", "beat"]) {
      Object.defineProperty(S, key, { set() { touches.push(key); } });
    }
    let schedules = 0;
    C.reflex = { admitCommand: () => true, applyCommand: () => touches.push("reflex") };
    const signals = C.stageSignals.create(S, { markVrmActivity() {}, schedule() { schedules++; } });
    const payload = { sessionId: "s", pop: { id: "sweat", at: "side" }, quip: "" };
    assert.equal(signals.command(payload), true);
    assert.deepEqual(pops, [{ id: "sweat", at: "side" }]);
    assert.deepEqual(touches, []);
    assert.equal(schedules, 1);
    for (const gate of ["character", "rail", "document"]) {
      S.characterHidden = gate === "character";
      S.vrmRailVisible = gate !== "rail";
      S.doc.hidden = gate === "document";
      assert.equal(signals.command(payload), false, gate);
      assert.equal(pops.length, 1, gate);
    }
    assert.deepEqual(touches, []);
  }
});

async function clipHost(t, scriptState) {
  const engine = await import(pathToFileURL(path.join(__dirname, "assets/generated/companion-clip-v2.mjs")).href);
  const requests = [], states = [], diagnostics = [], rawStates = [];
  let resolutions = 0;
  let releaseAccent;
  const accentReady = new Promise(resolve => { releaseAccent = resolve; });
  const { C, context } = companion({ fetch: async url => {
    requests.push(url);
    if (url.includes("accent.clip2")) await accentReady;
    const key = /\/([^/?]+)\.clip2/.exec(url)[1];
    const doc = { schema: "ws-companion-clip/v2", key, dur: 4, loop: true, fade: [0, 0],
      ...(key === "accent" ? { mask: "upper", blend: "add" } : {}),
      steps: [["mark", "entry"], ["bone", "head", 5, 0, 0]] };
    return { ok: true, status: 200, text: async () => JSON.stringify(doc) };
  } });
  C.loadClipEngine = async () => ({ ...engine, liveBeatActionKey(beat) {
    if (beat?.clip === "wave") resolutions++;
    return engine.liveBeatActionKey(beat);
  }, createLayeredClipMixer(...args) {
    const mixer = engine.createLayeredClipMixer(...args);
    return { ...mixer, setState(state, opts) { rawStates.push(state); states.push(plain(state)); mixer.setState(state, opts); } };
  } });
  const rt = C.clipV2.createRuntime(pack, undefined, { onDiagnostic: d => diagnostics.push(d) });
  t.after(() => { releaseAccent(); rt.dispose(); });
  if (scriptState) rt.setMixerState(scriptState);
  await rt.warm();
  await flush();
  function sync(beat, action = "script", sentinel = "") {
    rt.sync(action, sentinel, undefined, 1, false, { directedBeat: beat });
    rt.frame(0.1, { anchor() {} });
  }
  return { C, context, rt, states, rawStates, requests, diagnostics, sync, releaseAccent, resolutions: () => resolutions };
}

for (const scripted of [false, true]) {
  test(`${scripted ? "script" : "classic"} host forwards directed base section, merges overlays and preloads a pending accent`, async t => {
    const scriptOverlays = ["a", "directed", "b", "c", "d"].map(id => ({ id, clip: "script" }));
    const f = await clipHost(t, scripted ? { base: { clip: "script", section: "entry" }, overlays: scriptOverlays } : null);
    const beat = { clip: "body", section: "entry", overlay: "accent", overlaySeq: 7 };
    f.sync(beat);
    await flush();
    f.sync(beat);
    const desired = f.states.at(-1);
    assert.equal(desired.base.clip, "body");
    assert.equal(desired.base.section, "entry");
    assert.deepEqual(desired.overlays, [...(scripted ? scriptOverlays.filter(o => o.id !== "directed") : []),
      { id: "directed", clip: "accent", seq: 7 }]);
    assert.ok(f.requests.some(url => url.includes("accent.clip2.json")), "overlay downloads before activation");
    f.releaseAccent();
    await flush();
    f.sync(beat);
    const layers = plain(f.rt.getState().layers);
    assert.equal(layers[0].clip, "body");
    assert.equal(layers.at(-1).id, "directed");
    assert.equal(layers.at(-1).clip, "accent");
    assert.deepEqual(f.diagnostics, []);
    f.sync(null);
    assert.ok(!f.states.at(-1).overlays?.some(o => o.id === "directed"), "ending direction omits the accent");
    assert.equal(f.states.at(-1).base.clip, "script");
  });

  test(`${scripted ? "script" : "classic"} overlay-only direction preserves base and updates overlay identity`, async t => {
    const f = await clipHost(t, scripted ? { base: { clip: "script", section: "entry" },
      overlays: [{ id: "directed", clip: "body" }, { id: "scripted", clip: "script" }] } : null);
    f.sync(null);
    await flush();
    f.sync(null);
    const originalBase = f.states.at(-1).base;
    const overlay = { overlay: "wave", overlaySeq: 1 };
    f.sync(overlay);
    assert.deepEqual(f.states.at(-1).base, originalBase);
    assert.deepEqual(f.states.at(-1).overlays.at(-1), { id: "directed", clip: "std:motion/wave", seq: 1 });
    const count = f.states.length;
    for (let n = 0; n < 10; n++) f.sync(overlay);
    if (scripted) assert.equal(f.states.length, count, "unchanged script frames push no redundant states");
    f.sync({ ...overlay, overlaySeq: 2 });
    assert.equal(f.states.at(-1).overlays.at(-1).seq, 2);
    f.sync({ overlay: "nod", overlaySeq: 2 });
    assert.equal(f.states.at(-1).overlays.at(-1).clip, "std:motion/nod");
    f.sync(null);
    assert.deepEqual(f.states.at(-1).base, originalBase);
    assert.ok(!f.states.at(-1).overlays?.some(o => o.id === "directed"));
  });
}

test("runner and avatar pass the complete directed beat to clip sync", async t => {
  const f = await clipHost(t);
  const command = f.C.directedCommand({ clip: "body", section: "entry", overlay: "accent", seq: 9 }, pack, f.C.scenarioRunner());
  const runner = f.C.scenarioRunner();
  runner.direct(command.beats, 0, command.ttl);
  const playing = runner.tick(1);
  assert.equal(playing.entry.priority, 62);
  assert.deepEqual(plain(playing.beat), { clip: "body", section: "entry", overlay: "accent", overlaySeq: 9 });
  const { runtime } = makeFakeVrmRuntime();
  const loaded = await new runtime.GLTFLoader().parseAsync();
  const seen = [];
  const S = { vrm: loaded.userData.vrm, runtime, pack, elapsed: 0, gaze: { x: 0, y: 0 }, rawPose: "stand",
    activeExpression: "idle", exprCtrl: { setClipTargets() {} }, clipRt: {
      hasDirectedClip: () => true, sync(...args) { seen.push(args[5].directedBeat); }, step() {}, suspend() {}, mixerEngine() {} } };
  S.breakout = f.C.vrmActuators.createBreakoutActuator();
  const avatar = f.C.vrmAvatar.create({ state: S, readDocRid: () => "" });
  avatar.updatePoseAndLook(0.05, { x: 0, y: 0 }, null, { playing });
  assert.equal(seen[0], playing.beat, "avatar preserves the original beat object");
});

test("overlay-only direction retains passive sentinels or an explicitly empty script base", async t => {
  for (const state of [null, {}, { base: null }]) {
    const f = await clipHost(t, state);
    f.sync({ overlay: "wave", overlaySeq: 1 }, "", "idle");
    assert.deepEqual(f.states.at(-1).overlays, [{ id: "directed", clip: "std:motion/wave", seq: 1 }]);
    assert.equal(f.states.at(-1).base?.clip ?? null, state?.base === null ? null : "std:motion/idle");
    f.sync(null, "", "idle");
    assert.ok(!f.states.at(-1).overlays?.length);
  }
});

for (const sentinel of ["", "idle"]) {
 test(`classic frames reuse overlays with sentinel ${sentinel || "none"}`, async t => {
  const f = await clipHost(t);
  f.sync(null, sentinel ? "" : "script", sentinel);
  await flush();
  for (let i = 0; i < 10; i++) f.sync(null, sentinel ? "" : "script", sentinel);
  assert.ok(f.rawStates.length);
  for (const state of f.rawStates) assert.equal(state.overlays, undefined);
  const beat = { overlay: "wave", overlaySeq: 8 };
  f.sync(beat, sentinel ? "" : "script", sentinel);
  const overlays = f.rawStates.at(-1).overlays;
  assert.ok(overlays);
  const resolutions = f.resolutions();
  assert.equal(resolutions, 1);
  for (let i = 0; i < 10; i++) {
   f.sync(beat, sentinel ? "" : "script", sentinel);
   assert.equal(f.rawStates.at(-1).overlays, overlays);
  }
  assert.equal(f.resolutions(), resolutions);
  f.sync({ ...beat, overlaySeq: 9 }, sentinel ? "" : "script", sentinel);
  assert.notEqual(f.rawStates.at(-1).overlays, overlays);
 });
}
