const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");

// Companion motion/pose feedback:
// 1. An inactive viewed session (history page, ended/stopped head chip, or an
//    ended/stopped/archived rail row) reaches the co-lead as sessionInactive;
//    she browses the phone (scroll flicks, an occasional yawn) and every
//    higher beat (live session, urgent alert, Messenger, swap) takes over.
// 2. Thinking keeps the eyes open: they roll up and dart side to side.
// 3. The rail-alert peek is a seated torso/head lean: no root move, and the
//    desk arm lock keeps both hands on the keys.

const ASSETS = path.join(__dirname, "..", "assets");
const STACK = ["builtins", "packs", "focus", "compositor", "scenarios", "menu", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-ik", "vrm-clip", "vrm-clip-solvers", "vrm-phone-tap", "vrm-colead-state", "vrm-colead-frame", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-avatar", "vrm", "stage-signals", "stage-geometry", "stage-layout", "stage"];
const MOTION = ["vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead-state", "vrm-colead-frame", "vrm-colead"];
const DEG = Math.PI / 180;

let runtimePromise = null;
function loadThree() {
  runtimePromise ||= import(pathToFileURL(path.join(ASSETS, "companion-vrm-runtime.mjs")).href);
  return runtimePromise.then(rt => rt.THREE);
}

function loadModules(names, globals = {}) {
  const win = { WsCompanion: {} };
  const ctx = vm.createContext({ window: win, URLSearchParams, AbortController, performance: { now: () => 1000 }, ...globals });
  for (const name of names) {
    const file = `dashboard-companion-${name}.js`;
    vm.runInContext(fs.readFileSync(path.join(ASSETS, file), "utf8"), ctx, { filename: file });
  }
  return win.WsCompanion;
}

// ---------------------------------------------------------------- signals

function relayFixture({ mode = "", chip = "" } = {}) {
  let timer = 0;
  const timers = new Map(), listeners = {}, posts = [];
  const state = { mode, chip };
  const doc = {
    body: { classList: { contains: () => false } },
    documentElement: { dataset: {}, addEventListener() {} },
    querySelector(selector) {
      if (selector.includes(".clive")) return { dataset: { phase: "idle", subdeep: 0 } };
      if (selector === "#r-head .ended-chip, #r-head .nolive, #r-head .tph-id[data-process-running=\"0\"]") return state.chip ? {} : null;
      return null;
    },
    addEventListener(name, fn) { (listeners[name] ||= []).push(fn); }
  };
  Object.defineProperty(doc.documentElement.dataset, "mode", { get: () => state.mode, enumerable: true });
  const context = vm.createContext({
    doc, window: { WsShell: { companionContext: () => ({ landmarks: {}, sessionInactive: false }) }, addEventListener() {} },
    AbortController, MutationObserver: class { observe() {} disconnect() {} }, ResizeObserver: class { observe() {} disconnect() {} },
    performance: { now: () => 10000 }, Date,
    setTimeout(fn) { timers.set(++timer, fn); return timer; }, clearTimeout(id) { timers.delete(id); },
    rid: "lead", lead: {}, boardLatest: null, TL_ASK: "ask", companionStreamReady: true,
    q: () => [], boardQ: () => [], region: () => ({}), hudReadData: () => ({ roots: [], completed: 0 }),
    entriesBox: () => ({ children: [] }), $: () => null, pageHidden: () => false,
    showRegions: () => {}, shPost: (_, payload) => posts.push(payload),
    innerHeight: 1000, innerWidth: 1000
  });
  vm.runInContext(fs.readFileSync(path.join(ASSETS, "dashboard-companion-relay.js"), "utf8") + "\nthis.relay = startCompanionRelay();", context);
  function flush() { const work = [...timers.values()]; timers.clear(); work.forEach(fn => fn()); }
  function update() { (listeners.change || []).forEach(fn => fn()); flush(); }
  flush(); // reveal: baseline pass, then queues the first publish
  flush();
  return { state, posts, update, dispose: () => context.relay.dispose() };
}

test("relay: payload.sessionInactive follows the history page and the head chips", () => {
  const f = relayFixture();
  const last = () => f.posts[f.posts.length - 1];
  assert.ok(f.posts.length > 0, "the relay posts a context payload");
  assert.equal(last().sessionInactive, false, "a live session page is active");
  f.state.chip = "ended"; f.update();
  assert.equal(last().sessionInactive, true, "an ended/stopped/nolive head chip marks the session inactive");
  f.state.chip = ""; f.update();
  assert.equal(last().sessionInactive, false);
  f.state.mode = "history"; f.update();
  assert.equal(last().sessionInactive, true, "a history page is inactive");
  f.dispose();
});

test("shell: companionContext defaults sessionInactive to false", () => {
  const src = fs.readFileSync(path.join(ASSETS, "shell.js"), "utf8");
  assert.match(src, /sessionInactive: false/);
});

function railSnapshot(...entries) {
  const nodes = entries.map(([rid, x = {}]) => {
    const classes = new Set(x.classes || []);
    return {
      dataset: { rid, asks: "", busy: x.busy ? "1" : "", active: x.active ? "1" : "" },
      matches: sel => sel.split(",").some(s => classes.has(s.trim().replace(/^\./, ""))),
      hasAttribute: key => key === "data-ap" && !!x.approval,
      querySelector: () => null,
      closest: () => null
    };
  });
  return { querySelectorAll: () => nodes };
}

test("rail signals: inactive(id) tracks ended/stopped/archived rows; posture keeps an inactive session calm", () => {
  const C = loadModules(STACK);
  const rail = C.railSignals();
  const busy = { busy: true, active: true };
  rail.read(railSnapshot(["viewed", { classes: ["ended"] }], ["bg", busy], ["old", { classes: ["archived"] }], ["halt", { classes: ["stopped"] }]), "viewed", true);
  assert.equal(rail.inactive("viewed"), true);
  assert.equal(rail.inactive("old"), true);
  assert.equal(rail.inactive("halt"), true);
  assert.equal(rail.inactive("bg"), false);
  assert.equal(rail.inactive(""), false);
  assert.equal(rail.posture("viewed", "idle", false).activity, "tool", "a live viewed session still types along with background work");
  assert.equal(rail.posture("viewed", "idle", true).activity, "idle", "an inactive viewed session ignores background work");
  rail.read(railSnapshot(["viewed", { classes: ["ended"] }], ["bg", { ...busy, approval: true }]), "viewed", false);
  assert.equal(rail.posture("viewed", "idle", true).activity, "permission", "approvals still take over");
  rail.read(railSnapshot(["viewed"], ["bg", busy]), "viewed", false);
  assert.equal(rail.inactive("viewed"), false, "a revived row is active again");
});

test("stage: browsing is not a busy phone and an inactive session skips the 45 s idle doze (real source lines)", () => {
  const src = fs.readFileSync(path.join(ASSETS, "dashboard-companion-stage.js"), "utf8");
  const a = src.match(/const phoneBusy = [^\n]*\n\s*const awayDoze = [^\n]*/);
  const d = src.match(/S\.dozing = [^\n]*/);
  assert.ok(a && d, "the doze lines are found");
  const run = (co, S, idleMs) => JSON.parse(vm.runInNewContext(`${a[0]}\n${d[0]}\nJSON.stringify({ phoneBusy, awayDoze, dozing: S.dozing })`, { co, S, idleMs }));
  const base = (x = {}) => ({ userAway: false, now: 10000, dozeWakeUntil: 0, dozing: false, sessionInactive: false, posture: { activity: "idle" }, ...x });
  assert.deepEqual(run({ phoneMode: "desk" }, base(), 60000), { phoneBusy: false, awayDoze: false, dozing: true }, "a live idle session still dozes");
  assert.deepEqual(run({ phoneMode: "desk" }, base({ sessionInactive: true }), 60000), { phoneBusy: false, awayDoze: false, dozing: false });
  assert.deepEqual(run({ phoneMode: "browse" }, base({ sessionInactive: true }), 60000), { phoneBusy: false, awayDoze: false, dozing: false });
  assert.deepEqual(run({ phoneMode: "browse" }, base({ sessionInactive: true, userAway: true }), 0), { phoneBusy: false, awayDoze: true, dozing: true }, "an away user still dozes her");
  assert.deepEqual(run({ phoneMode: "typing" }, base({ userAway: true }), 60000), { phoneBusy: true, awayDoze: false, dozing: false });
});

test("scenarios: thinking keeps the eyes open (no half_lid) and cues ponder/up", () => {
  const C = loadModules(STACK);
  const thinking = C.timing().passive.thinking;
  assert.notEqual(thinking.expression, "half_lid");
  assert.equal(thinking.fx, "ponder");
  assert.equal(thinking.gaze, "up");
});

// ---------------------------------------------------------------- co-lead

function runner(co, base = {}) {
  let t = 0;
  const dt = 0.05;
  const run = (sec, extra = {}, each) => {
    let out = null;
    const n = Math.max(1, Math.round(sec / dt));
    for (let i = 0; i < n; i++) {
      t += dt;
      out = co.step({ dt, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false, ...base, ...extra });
      if (each) each(out, t);
    }
    return out;
  };
  return run;
}

test("co-lead browse: an inactive session holds the phone without typing, scrolls and yawns", () => {
  const C = loadModules(MOTION);
  const co = C.createVrmCoLead({});
  const run = runner(co);
  let out = run(2, { sessionInactive: false });
  assert.equal(co.getCoLeadState().phoneMode, "desk");
  assert.ok(out.keyboardW > 0.9, "live session keeps the hands on the laptop");

  out = run(3, { sessionInactive: true });
  assert.equal(co.getCoLeadState().phoneMode, "browse");
  assert.equal(out.mode, "phone-browse");
  assert.ok(out.phoneHoldW > 0.9, `phone held (${out.phoneHoldW})`);
  assert.ok(out.keyboardW < 0.1, `hands off the keyboard (${out.keyboardW})`);
  assert.equal(out.activeSentinel, "", "browse plays no pack sentinel (no phone_typing clip)");
  assert.equal(out.typing, false);

  // A laptop_ambient snapshot does not revert the browse hold.
  co.setPhoneState({ state: "laptop_ambient" });
  assert.equal(co.triggerGesture("phone_putdown"), true);
  let scrollMax = 0, motionOn = 0, motionOff = 0, yawnStart = -1, yawnEnd = -1, yawnPeak = null, autoBlinkDuringYawn = false;
  run(40, { sessionInactive: true }, (o, t) => {
    assert.equal(co.getCoLeadState().phoneMode, "browse", "browse holds without the 4 s phone revert");
    scrollMax = Math.max(scrollMax, o.phoneScroll);
    if (o.browseMotionActive) motionOn++; else motionOff++;
    if (o.yawnActive && yawnStart < 0) yawnStart = t;
    if (yawnStart >= 0 && yawnEnd < 0 && !o.yawnActive) yawnEnd = t;
    if (o.yawnActive && (!yawnPeak || o.yawnWeight > yawnPeak.yawn)) yawnPeak = { ...o.exprOverlay };
    if (o.yawnActive && o.exprOverlay && "autoBlink" in o.exprOverlay) autoBlinkDuringYawn = true;
  });
  assert.ok(scrollMax > 0.3, `scroll flicks happen (${scrollMax})`);
  assert.ok(motionOn > 0 && motionOff > 0, `browse motion arms around flicks/yawns and idles between (${motionOn}/${motionOff})`);
  assert.ok(yawnStart > 0, "a yawn happens within 40 s");
  assert.ok(yawnEnd > yawnStart, "the yawn ends");
  const yawnSpan = yawnEnd - yawnStart;
  assert.ok(yawnSpan > 1.8 && yawnSpan < 3.6, `yawn lasts ~2.6-3 s (${yawnSpan.toFixed(2)})`);
  assert.equal(yawnPeak.mode, "yawn");
  assert.ok(yawnPeak.yawn > 0.95, `yawn reaches full weight (${yawnPeak.yawn})`);
  assert.ok(Math.abs(yawnPeak.blink - 0.8 * yawnPeak.yawn) < 1e-9);
  assert.ok(Math.abs(yawnPeak.aa - 0.65 * yawnPeak.yawn) < 1e-9);
  assert.ok(Math.abs(yawnPeak.oh - 0.35 * yawnPeak.yawn) < 1e-9);
  assert.equal(autoBlinkDuringYawn, false, "the yawn owns the lids (no auto blink on top)");
});

function settleOverlay(C, overlay, presets) {
  const vals = new Map();
  const vrm = {
    meta: { metaVersion: "1" },
    expressionManager: {
      presetExpressionMap: Object.fromEntries(presets.map(p => [p, {}])),
      customExpressionMap: {},
      expressions: presets.map(expressionName => ({ expressionName })),
      setValue: (k, v) => vals.set(k, v)
    }
  };
  const ctrl = new C.VrmExpressionController();
  ctrl.attach(vrm);
  ctrl.setCoLeadOverlay(overlay);
  for (let i = 0; i < 40; i++) ctrl.update(0.05);
  return vals;
}

test("expr: the yawn overlay drives lids and an open mouth (surprised fallback without aa/oh)", () => {
  const C = loadModules(STACK);
  const overlay = { mode: "yawn", happy: 0, relaxed: 0.25, blink: 0.8, aa: 0.65, oh: 0.35, yawn: 1 };
  const full = settleOverlay(C, overlay, ["neutral", "blink", "relaxed", "happy", "surprised", "aa", "oh"]);
  assert.ok(Math.abs(full.get("blink") - 0.8) < 0.02, `blink ${full.get("blink")}`);
  assert.ok(Math.abs(full.get("aa") - 0.65) < 0.02, `aa ${full.get("aa")}`);
  assert.ok(Math.abs(full.get("oh") - 0.35) < 0.02, `oh ${full.get("oh")}`);
  assert.ok(full.get("relaxed") > 0.2);
  assert.ok((full.get("surprised") ?? 0) < 0.02, "surprised stays off when aa/oh exist");
  const fallback = settleOverlay(C, overlay, ["neutral", "blink", "relaxed", "surprised"]);
  assert.ok(fallback.get("surprised") > 0.3, `surprised fallback ${fallback.get("surprised")}`);
});

test("co-lead browse: speech and urgent alerts hold off the yawn", () => {
  const C = loadModules(MOTION);
  const co = C.createVrmCoLead({});
  const run = runner(co, { sessionInactive: true });
  let yawned = false;
  run(45, { speaking: true }, o => { if (o.yawnActive) yawned = true; });
  assert.equal(yawned, false, "no yawn while she speaks");
  assert.equal(co.getCoLeadState().phoneMode, "browse", "speech does not end browsing");
  let after = -1, t0 = -1;
  run(6, { speaking: false }, (o, t) => { if (t0 < 0) t0 = t; if (o.yawnActive && after < 0) after = t - t0; });
  assert.ok(after >= 0 && after < 4, `the held-off yawn plays once speech ends (${after})`);

  // A yawn already playing aborts when speech starts.
  const co3 = C.createVrmCoLead({});
  const run3 = runner(co3, { sessionInactive: true });
  let cut = false;
  run3(40, {}, () => {
    if (cut) return;
    if (co3.getCoLeadState().yawnWeight > 0.5) {
      cut = true;
      const o = run3(0.6, { speaking: true });
      assert.ok(o.yawnWeight < 0.05, `speech cuts the yawn (${o.yawnWeight})`);
    }
  });
  assert.ok(cut, "a yawn started before speech");
});

test("co-lead browse: live session, urgent alert and Messenger end browsing; putdown gesture is a no-op", () => {
  const C = loadModules(MOTION);
  const co = C.createVrmCoLead({});
  const run = runner(co, { sessionInactive: true });
  run(3);
  assert.equal(co.getCoLeadState().phoneMode, "browse");

  // Session goes live: phone back down, hands back on the laptop.
  run(0.1, { sessionInactive: false });
  assert.equal(co.getCoLeadState().phoneMode, "putdown");
  let out = run(3, { sessionInactive: false });
  assert.equal(co.getCoLeadState().phoneMode, "desk");
  assert.ok(out.keyboardW > 0.9, `hands back on the keys (${out.keyboardW})`);

  // Urgent alert outranks browsing until it clears.
  run(2);
  assert.equal(co.getCoLeadState().phoneMode, "browse");
  out = run(3, { urgent: true });
  assert.equal(co.getCoLeadState().phoneMode, "desk");
  assert.ok(out.phoneHoldW < 0.1);
  run(1, { urgent: false });
  assert.equal(co.getCoLeadState().phoneMode, "browse", "browse resumes once the alert clears");

  // Messenger takes the phone into typing, then hands it back to browse.
  co.setPhoneState({ state: "phone_active", posture: "phone" });
  out = run(1);
  assert.equal(co.getCoLeadState().phoneMode, "typing");
  assert.equal(out.activeSentinel, "phone_typing");
  co.setPhoneState({ state: "laptop_ambient" });
  run(3);
  assert.equal(co.getCoLeadState().phoneMode, "browse", "Messenger closed: back to browsing");

  // The pack putdown gesture does not interrupt browsing.
  co.triggerGesture("phone_putdown");
  run(0.5);
  assert.equal(co.getCoLeadState().phoneMode, "browse");
});

test("co-lead browse: a session switch puts the phone down, swaps the laptop, then browses again", () => {
  const C = loadModules(MOTION);
  const co = C.createVrmCoLead({});
  const run = runner(co, { sessionInactive: true });
  co.syncInitialSession("alpha-session");
  run(3);
  assert.equal(co.getCoLeadState().phoneMode, "browse");
  const res = co.onSessionSwitch("beta-session", {});
  assert.equal(res.dizzyTriggered, false);
  const seen = new Set();
  let swapWithPhoneHeld = false;
  run(10, {}, () => {
    const st = co.getCoLeadState();
    seen.add(st.phoneMode);
    if (st.swapActive) { seen.add("swap"); if (st.phoneMode !== "desk") swapWithPhoneHeld = true; }
  });
  assert.ok(seen.has("putdown"), "the phone goes down first");
  assert.ok(seen.has("swap"), "the laptop swap plays");
  assert.equal(swapWithPhoneHeld, false, "the swap waits for the phone to be down");
  assert.equal(co.getCoLeadState().phoneMode, "browse", "browse resumes after the swap");
  assert.equal(co.getCoLeadState().swapActive, false);
});

test("co-lead thinking: open eyes roll up and dart side to side, blinking continues", () => {
  const C = loadModules(MOTION);
  const co = C.createVrmCoLead({});
  const run = runner(co, { beat: { fx: "ponder", gaze: "up" } });
  run(2.5);
  const blinks0 = co.getCoLeadState().eyeBehavior.blinkCount;
  let minPitch = Infinity, maxPitch = -Infinity, pos = 0, neg = 0, maxYaw = 0, allowBlink = true;
  run(14, {}, o => {
    minPitch = Math.min(minPitch, o.eyePitch);
    maxPitch = Math.max(maxPitch, o.eyePitch);
    if (o.eyeYaw > 3 * DEG) pos++;
    if (o.eyeYaw < -3 * DEG) neg++;
    maxYaw = Math.max(maxYaw, Math.abs(o.eyeYaw));
    if (!o.exprOverlay?.allowBlink || o.exprOverlay.lidDroop > 0.5) allowBlink = false;
  });
  assert.ok(minPitch > 10 * DEG && maxPitch < 20 * DEG, `eyes roll up 10..20 deg (${(minPitch / DEG).toFixed(1)}..${(maxPitch / DEG).toFixed(1)})`);
  assert.ok(pos > 5 && neg > 5, `eyes dart to both sides (${pos}/${neg})`);
  assert.ok(maxYaw < 16 * DEG, `side glances stay within 16 deg (${(maxYaw / DEG).toFixed(1)})`);
  assert.equal(allowBlink, true, "thinking keeps the normal blink overlay");
  assert.ok(co.getCoLeadState().eyeBehavior.blinkCount > blinks0, "blinking continues while thinking");
  assert.ok(co.getCoLeadState().thinkingWeight > 0.9);

  // The cue clears: thinking blends out.
  run(3, { beat: null });
  assert.ok(co.getCoLeadState().thinkingWeight < 0.05);
});

// ---------------------------------------------------------------- rail-alert

test("motion: rail-alert is a seated lean (no root move) with an envelope; directed bleed still moves the root", () => {
  const C = loadModules(MOTION);
  const ctl = C.vrmMotion.createBreakoutController({});
  ctl.triggerBleed({ reason: "rail-alert", target: "rail-alert", duration: 2.6 });
  let maxOff = 0, maxEnv = 0, holdPose = null, sawPad = false;
  for (let i = 0; i < 180; i++) {
    const out = ctl.step(1 / 60, {});
    const o = out.worldOffset;
    maxOff = Math.max(maxOff, Math.abs(o.dx), Math.abs(o.dy), Math.abs(o.dz), Math.abs(o.yaw), Math.abs(o.pitch), Math.abs(o.roll));
    maxEnv = Math.max(maxEnv, out.env);
    if (out.pad.right > 0) sawPad = true;
    if (out.phase === "hold" && !holdPose) holdPose = JSON.parse(JSON.stringify(out.poseDelta));
    assert.ok(out.env >= 0 && out.env <= 1);
  }
  assert.ok(maxOff < 1e-9, `rail-alert keeps the hips behind the laptop (max offset ${maxOff})`);
  assert.ok(maxEnv > 0.99, "the envelope reaches hold");
  assert.ok(sawPad, "the slot still bleeds toward the rail");
  for (const bone of ["spine", "chest", "upperChest", "neck", "head"]) {
    assert.ok(Math.abs(holdPose[bone][1]) > 0.02, `${bone} turns toward the rail`);
  }
  assert.equal(ctl.step(1 / 60, {}).env, 0, "docked reports a zero envelope");

  const directed = C.vrmMotion.createBreakoutController({});
  directed.triggerBleed({ target: "right", duration: 2.6 });
  let dx = 0;
  for (let i = 0; i < 90; i++) dx = Math.max(dx, directed.step(1 / 60, {}).worldOffset.dx);
  assert.ok(dx > 0.03, `directed bleed still leans the root (${dx})`);
});

test("co-lead: the rail-alert peek keeps the hands on the keyboard", () => {
  const C = loadModules(MOTION);
  const co = C.createVrmCoLead({});
  const run = runner(co, { disableIdleRoam: true });
  run(2);
  co.triggerBreakout("bleed", { reason: "rail-alert", target: "rail-alert", duration: 2.6 });
  let minKb = 1, maxEnv = 0;
  run(2.4, {}, o => { minKb = Math.min(minKb, o.keyboardW); maxEnv = Math.max(maxEnv, o.breakout.env); });
  assert.ok(minKb > 0.9, `keyboardW stays on the laptop (${minKb})`);
  assert.ok(maxEnv > 0.99, "the breakout state carries its envelope to the avatar");

  const co2 = C.createVrmCoLead({});
  const run2 = runner(co2, { disableIdleRoam: true });
  run2(2);
  co2.triggerBreakout("bleed", { target: "right", duration: 2.6 });
  let minKb2 = 1;
  run2(1.2, {}, o => { minKb2 = Math.min(minKb2, o.keyboardW); });
  assert.ok(minKb2 < 0.2, "a directed bleed still lifts the hands");
});

// ---------------------------------------------------------------- desk arm lock

// Bust skeleton (VRM 1.0 layout, or VRM 0.x rotated by PI with local X/Z
// negated so world positions match VRM 1.0 exactly).
function makeBustVrm(THREE, metaVersion) {
  const root = new THREE.Group();
  const is0 = metaVersion === "0";
  if (is0) root.rotation.y = Math.PI;
  const xs = is0 ? -1 : 1, zs = is0 ? -1 : 1, bones = new Map();
  const addBone = (name, parent, x, y, z) => {
    const n = new THREE.Object3D();
    n.name = name;
    n.position.set(x * xs, y, z * zs);
    parent.add(n);
    bones.set(name, n);
    return n;
  };
  const hips = addBone("hips", root, 0, 0.90, 0);
  const spine = addBone("spine", hips, 0, 0.10, 0);
  const chest = addBone("chest", spine, 0, 0.15, 0);
  const upperChest = addBone("upperChest", chest, 0, 0.10, 0);
  const neck = addBone("neck", upperChest, 0, 0.10, 0);
  addBone("head", neck, 0, 0.08, 0);
  for (const side of ["left", "right"]) {
    const s = side === "left" ? 1 : -1;
    const sh = addBone(side + "Shoulder", upperChest, s * 0.06, 0.04, 0);
    const u = addBone(side + "UpperArm", sh, s * 0.10, 0, 0);
    const l = addBone(side + "LowerArm", u, s * 0.22, 0, 0);
    const hand = addBone(side + "Hand", l, s * 0.20, 0, 0);
    const chain = (digit, segs, base, step) => {
      let parent = hand;
      segs.forEach((seg, i) => { const p = i === 0 ? base : step; parent = addBone(side + digit + seg, parent, s * p[0], p[1], p[2]); });
    };
    chain("Thumb", ["Metacarpal", "Proximal", "Distal"], [0.02, -0.005, 0.025], [0.025, 0, 0.012]);
    chain("Index", ["Proximal", "Intermediate", "Distal"], [0.08, 0, 0.022], [0.032, 0, 0]);
    chain("Middle", ["Proximal", "Intermediate", "Distal"], [0.085, 0, 0.004], [0.034, 0, 0]);
    chain("Ring", ["Proximal", "Intermediate", "Distal"], [0.08, 0, -0.014], [0.031, 0, 0]);
    chain("Little", ["Proximal", "Intermediate", "Distal"], [0.072, 0, -0.03], [0.025, 0, 0]);
  }
  chest.add(new THREE.Mesh(new THREE.BoxGeometry(0.28, 0.34, 0.18), new THREE.MeshBasicMaterial()));
  root.updateMatrixWorld(true);
  const vals = new Map();
  const presets = is0 ? { neutral: {}, blink: {}, joy: {} } : { neutral: {}, blink: {}, happy: {} };
  return {
    meta: { metaVersion }, scene: root, bones,
    humanoid: { getNormalizedBoneNode: name => bones.get(name) || null },
    expressionManager: {
      presetExpressionMap: presets, customExpressionMap: {},
      expressions: Object.keys(presets).map(expressionName => ({ expressionName })),
      setValue: (k, v) => vals.set(k, v), getValue: k => vals.get(k) ?? 0
    },
    lookAt: { target: null },
    update() { root.updateMatrixWorld(true); }
  };
}

// Seated typing FK (VRM 1.0 normalized Euler; VRM 0.x conjugated [-x, y, -z]
// as the avatar's FK pass does), plus the rail-alert spine-chain lean.
function poseDesk(vrm, lean, wiggle) {
  const c = vrm.meta.metaVersion === "0" ? -1 : 1;
  const set = (name, x, y, z) => vrm.bones.get(name).rotation.set(c * x, y, c * z, "XYZ");
  set("leftUpperArm", 0.05, -0.6 + wiggle, -1.0);
  set("leftLowerArm", 0, -1.2 + wiggle, 0);
  set("leftHand", 0, 0, -0.1);
  set("rightUpperArm", 0.05, 0.6 - wiggle, 1.0);
  set("rightLowerArm", 0, 1.2 - wiggle, 0);
  set("rightHand", 0, 0, 0.1);
  set("spine", 0.02 * lean, 0.07 * lean, -0.03 * lean);
  set("chest", 0, 0.06 * lean, -0.035 * lean);
  set("upperChest", 0, 0.04 * lean, -0.025 * lean);
  set("neck", 0, 0.07 * lean, -0.02 * lean);
  vrm.scene.updateMatrixWorld(true);
}

const unitFinite = q => [q.x, q.y, q.z, q.w].every(Number.isFinite) && Math.abs(Math.hypot(q.x, q.y, q.z, q.w) - 1) < 1e-6;

test("createDeskArmLock: zero-jump arm-in, hands pinned while the torso leans, finite unit quats, no per-frame allocations, VRM 0.x/1.0 parity", async () => {
  const THREE = await loadThree();
  const C = loadModules(STACK);
  assert.equal(typeof C.vrmAvatar.createDeskArmLock, "function");
  const results = {};
  for (const ver of ["1", "0"]) {
    const counts = { n: 0 };
    class V3 extends THREE.Vector3 { constructor(...a) { super(...a); counts.n++; } }
    class Q4 extends THREE.Quaternion { constructor(...a) { super(...a); counts.n++; } }
    class M4 extends THREE.Matrix4 { constructor(...a) { super(...a); counts.n++; } }
    const T = { ...THREE, Vector3: V3, Quaternion: Q4, Matrix4: M4 };
    const vrm = makeBustVrm(THREE, ver);
    const lock = C.vrmAvatar.createDeskArmLock(T, vrm.humanoid);
    assert.equal(lock.arms.length, 2);
    const hand = side => vrm.bones.get(side + "Hand");
    const wp = node => node.getWorldPosition(new THREE.Vector3());
    const wq = node => node.getWorldQuaternion(new THREE.Quaternion());

    // Arm-in frame: the anchor is the current hand, so the lock starts with no jump.
    poseDesk(vrm, 0, 0);
    const anchors = { left: wp(hand("left")), right: wp(hand("right")) };
    const anchorQ = { left: wq(hand("left")), right: wq(hand("right")) };
    assert.equal(lock.apply(0.003), true);
    vrm.scene.updateMatrixWorld(true);
    for (const side of ["left", "right"]) {
      const jump = wp(hand(side)).distanceTo(anchors[side]);
      assert.ok(jump < 1e-3, `VRM ${ver} ${side}: arm-in jump ${jump}`);
    }

    let baseline = 0, maxDrift = 0, maxTurn = 0;
    const shoulderShift = { left: 0, right: 0 };
    const shoulder0 = { left: wp(vrm.bones.get("leftUpperArm")), right: wp(vrm.bones.get("rightUpperArm")) };
    for (let f = 0; f < 60; f++) {
      const lean = Math.min(1, f / 20);
      poseDesk(vrm, lean, 0.08 * Math.sin(f * 0.7)); // avatar FK pass rewrites the pose each frame
      assert.equal(lock.apply(1), true);
      if (f === 2) baseline = counts.n;
      if (f > 2) assert.equal(counts.n, baseline, `VRM ${ver}: apply() allocates nothing per frame`);
      vrm.scene.updateMatrixWorld(true);
      for (const side of ["left", "right"]) {
        maxDrift = Math.max(maxDrift, wp(hand(side)).distanceTo(anchors[side]));
        maxTurn = Math.max(maxTurn, wq(hand(side)).angleTo(anchorQ[side]));
        shoulderShift[side] = Math.max(shoulderShift[side], wp(vrm.bones.get(side + "UpperArm")).distanceTo(shoulder0[side]));
        for (const b of ["UpperArm", "LowerArm", "Hand"]) assert.ok(unitFinite(vrm.bones.get(side + b).quaternion), `VRM ${ver} ${side}${b} finite unit`);
        const sh = wp(vrm.bones.get(side + "UpperArm")), el = wp(vrm.bones.get(side + "LowerArm"));
        assert.ok(el.y < sh.y, `VRM ${ver} ${side}: elbow stays below the shoulder`);
      }
    }
    assert.ok(shoulderShift.left > 0.01 && shoulderShift.right > 0.01, `the lean moves the shoulders (${shoulderShift.left}, ${shoulderShift.right})`);
    assert.ok(maxDrift < 1e-4, `VRM ${ver}: hands stay pinned (${maxDrift})`);
    assert.ok(maxTurn < 1e-3, `VRM ${ver}: hands keep their anchored orientation (${maxTurn})`);
    assert.ok(lock.stats.active && lock.stats.armed && lock.stats.maxResidual < 1e-4, JSON.stringify(lock.stats));
    results[ver] = ["left", "right"].flatMap(side => [wp(vrm.bones.get(side + "LowerArm")), wp(hand(side))]);

    lock.reset();
    assert.equal(lock.stats.active, false);
    assert.equal(lock.apply(0), false, "zero weight leaves the FK pose alone");
  }
  for (let i = 0; i < results["1"].length; i++) {
    const d = results["1"][i].distanceTo(results["0"][i]);
    assert.ok(d < 1e-4, `VRM 0.x / 1.0 elbow+hand parity (${d})`);
  }
});

// ---------------------------------------------------------------- integration

async function mountRig(THREE, vrmObj, setup) {
  class StubRenderer {
    constructor() { this.shadowMap = { enabled: true }; this.info = { render: { calls: 2, triangles: 200 } }; }
    setClearColor() {} setPixelRatio() {} setSize() {}
    render() {}
    dispose() {} forceContextLoss() {}
  }
  const stubRuntime = {
    THREE: { ...THREE, WebGLRenderer: StubRenderer },
    GLTFLoader: class { register() {} async parseAsync() { return { scene: vrmObj.scene, userData: { vrm: vrmObj } }; } },
    VRMLoaderPlugin: class {}, VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip: () => ({})
  };
  let now = 0;
  const makeEl = tag => ({
    tagName: tag.toUpperCase(), className: "", children: [], dataset: {}, attrs: {}, listeners: {},
    width: 0, height: 0, offsetWidth: 160, offsetHeight: 32,
    classList: { add() {}, remove() {}, contains() { return false; }, toggle() {} },
    style: { setProperty(k, v) { this[k] = v; }, getPropertyValue(k) { return this[k] || ""; }, removeProperty(k) { delete this[k]; } },
    setAttribute(k, v) { this.attrs[k] = String(v); }, getAttribute(k) { return this.attrs[k] ?? null; },
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); }, removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }, removeEventListener() {}, dispatchEvent() {},
    append(...items) { this.children.push(...items); }, prepend(...items) { this.children.unshift(...items); },
    insertBefore(item) { this.children.push(item); }, replaceChildren(...items) { this.children = [...items]; },
    remove() { this.removed = true; },
    getContext(kind) {
      if (kind !== "2d") return null;
      return { canvas: this, clearRect() {}, drawImage() {}, setTransform() {}, save() {}, restore() {}, translate() {}, rotate() {}, beginPath() {}, closePath() {}, moveTo() {}, lineTo() {}, arc() {}, ellipse() {}, stroke() {}, fill() {}, getImageData: () => ({ data: [] }) };
    },
    getBoundingClientRect() { return { left: 0, top: 0, right: this.offsetWidth, bottom: this.offsetHeight, width: this.offsetWidth, height: this.offsetHeight }; },
    contains(other) { return other === this; }, querySelector() { return null; }, querySelectorAll() { return []; }, focus() {}
  });
  const doc = { createElement: makeEl, addEventListener() {} };
  const context = vm.createContext({
    window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1, addEventListener() {} },
    URLSearchParams, AbortController, setTimeout, clearTimeout, document: doc,
    console: { ...console, warn() {} },
    performance: { now: () => now },
    fetch: async url => {
      const clip = url.match(/^\/api\/companion\/clips-v2\/std\/(.+\.clip2\.json)$/);
      if (clip) return { ok: true, status: 200, text: async () => fs.readFileSync(path.join(ASSETS, "companion/clip-std", clip[1]), "utf8") };
      return { ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer };
    }
  });
  for (const name of STACK) {
    const file = `dashboard-companion-${name}.js`;
    vm.runInContext(fs.readFileSync(path.join(ASSETS, file), "utf8"), context, { filename: file });
  }
  const C = context.window.WsCompanion;
  setup?.(C, context);
  C.vrmRuntimeLoader = async () => stubRuntime;
  const rig = C.makeVrmRig({ id: `vrm-${vrmObj.meta.metaVersion}`, rev: "r1", renderer: "vrm", modelFile: "avatar.vrm", manifest: {}, expressionMap: {}, animations: {} });
  await rig.mount(makeEl("div"), { width: 300, height: 245, dpr: 1 });
  const view = rig.view("stand", "", "idle", []);
  const frame = (extra = {}) => { now += 1000 / 30; view.render(now / 1000, { x: 0, y: 0 }, null, { progress: 0.5, ...extra }); };
  const step = (seconds, extra) => { for (let i = 0; i < Math.round(seconds * 30); i++) frame(extra); };
  return { rig, step, frame };
}

test("integration: the mounted rig pins both hands through a rail-alert peek and releases after", async () => {
  const THREE = await loadThree();
  for (const ver of ["1", "0"]) {
    const vrm = makeBustVrm(THREE, ver);
    const { rig, step } = await mountRig(THREE, vrm);
    step(2.5);
    const wp = name => vrm.bones.get(name).getWorldPosition(new THREE.Vector3());
    const head0 = vrm.bones.get("head").getWorldQuaternion(new THREE.Quaternion());
    const hands0 = { left: wp("leftHand"), right: wp("rightHand") };
    const hips0 = wp("hips");
    rig.triggerBreakout("bleed", { reason: "rail-alert", target: "rail-alert", duration: 2.6 });
    let maxDrift = 0;
    for (let i = 0; i < 36; i++) {
      step(1 / 30);
      for (const side of ["left", "right"]) maxDrift = Math.max(maxDrift, wp(side + "Hand").distanceTo(hands0[side]));
    }
    const dbg = rig.debugState();
    assert.ok(dbg.deskArmLock?.active, `VRM ${ver}: desk arm lock engages (${JSON.stringify(dbg.deskArmLock)})`);
    assert.ok(dbg.deskArmLock.weight > 0.9, `VRM ${ver}: full lock at hold (${dbg.deskArmLock.weight})`);
    assert.ok(dbg.deskArmLock.maxResidual < 1e-3, `VRM ${ver}: solver residual ${dbg.deskArmLock.maxResidual}`);
    assert.ok(maxDrift < 0.02, `VRM ${ver}: hands stay on the keys through the peek (${maxDrift})`);
    assert.ok(wp("hips").distanceTo(hips0) < 2e-3, `VRM ${ver}: hips stay seated`);
    const turn = vrm.bones.get("head").getWorldQuaternion(new THREE.Quaternion()).angleTo(head0);
    assert.ok(turn > 0.1, `VRM ${ver}: the head turns toward the rail (${turn})`);
    step(2.5);
    assert.equal(rig.debugState().deskArmLock.active, false, `VRM ${ver}: the lock releases after the peek`);
    rig.dispose();
  }
});

const clipEngine = path.join(ASSETS, "generated/companion-clip-v2.mjs");
test("an FK wave owns its right arm during keyboard reach and the rail-alert desk lock", {
  skip: !fs.existsSync(clipEngine) && process.env.WS_REQUIRE_FRONTEND_BUILD !== "1",
}, async () => {
  const THREE = await loadThree();
  const engine = await import(pathToFileURL(clipEngine).href);
  const vrm = makeBustVrm(THREE, "1");
  vrm.bones.get("hips").add(new THREE.Mesh(new THREE.BoxGeometry(0.2, 1, 0.15)));
  const head = new THREE.Mesh(new THREE.BoxGeometry(0.2, 0.24, 0.2));
  head.position.y = 0.1;
  vrm.bones.get("head").add(head);
  const solverArms = { reach: new Set(), lock: new Set() };
  const { rig, step } = await mountRig(THREE, vrm, (C, context) => {
    for (const name of ["clip-v2", "vrm-clip-rig"]) {
      const file = path.join(ASSETS, "dashboard-companion-" + name + ".js");
      vm.runInContext(fs.readFileSync(file, "utf8"), context, { filename: file });
    }
    C.loadClipEngine = async () => engine;
    C.clipV2.allowStockArmClips = true; // explicit opt-in: stock arm clips are gated in live default
    for (const [factory, out] of [["createKeyboardReach", "reach"], ["createDeskArmLock", "lock"]]) {
      const create = C.vrmDeskMotion[factory];
      C.vrmDeskMotion[factory] = (...args) => {
        const solver = create(...args), apply = solver.apply;
        solver.apply = (...input) => {
          const allow = input[out === "reach" ? 3 : 1];
          for (const name of ["hand_l", "hand_r"]) {
            if (!allow || allow(name)) solverArms[out].add(name);
          }
          return apply(...input);
        };
        return solver;
      };
    }
  });
  try {
    step(2.5);
    rig.triggerBreakout("bleed", { reason: "rail-alert", target: "rail-alert", duration: 2.6 });
    step(0.4);
    assert.ok(rig.debugState().framing.avatarSinkY > 0, "the full-body fixture is seated");
    for (const [solver, seen] of Object.entries(solverArms)) assert.deepEqual([...seen], ["hand_l", "hand_r"], solver);
    rig.view("stand", "wave", "idle", []);
    step(1 / 30);
    await new Promise(resolve => setImmediate(resolve));
    for (const seen of Object.values(solverArms)) seen.clear();
    step(0.35);
    assert.equal(rig.debugState().activeClip?.key, "wave");
    for (const [solver, seen] of Object.entries(solverArms)) assert.deepEqual([...seen], ["hand_l"], solver);
  } finally {
    rig.dispose();
  }
});
