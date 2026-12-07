// Companion dogfood fixes: compact thinking overlay layout and sleep-texting.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const assets = path.join(__dirname, "..", "assets");
const read = name => fs.readFileSync(path.join(assets, name), "utf8");
const MODULES = ["builtins", "packs", "focus", "compositor", "scenarios", "menu", "reflex", "quip", "alert", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-pose-beats", "vrm-pose", "vrm-colead-state", "vrm-colead-frame", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-actuators", "vrm-avatar", "vrm", "stage-signals", "stage-geometry", "stage-layout", "stage"];

function companion() {
  const context = vm.createContext({ window: {}, URLSearchParams, AbortController });
  for (const name of MODULES) vm.runInContext(read(`dashboard-companion-${name}.js`), context);
  return { C: context.window.WsCompanion, context };
}

test("compact CSS overlays the motion canvas over the flex column without :has(", () => {
  const css = read("dashboard-compact.css");
  const m = css.match(/:root\[data-compact="1"\] \.dgrid \.convo-shell > \.d-conv-motion-overlay\s*\{([^}]*)\}/);
  assert.ok(m, "compact overlay rule exists");
  assert.match(m[1], /position:\s*absolute/);
  assert.match(m[1], /inset:\s*0/);
  assert.match(m[1], /grid-area:\s*auto/);
  assert.match(m[1], /z-index:\s*2/);
  assert.match(m[1], /pointer-events:\s*none/);
  assert.match(css, /\.dgrid\.live[^{]*\{[^}]*position:\s*relative/);
  // View-frame sizing uses :has(); the motion overlay must stay independent.
  for (const rule of css.matchAll(/([^{}]+)\{[^{}]*\}/g)) {
    if (rule[1].includes(".d-conv-motion-overlay")) {
      assert.ok(!rule[1].includes(":has("), "motion overlay selector avoids :has()");
    }
  }
  // the full-page rule is untouched
  assert.match(read("dashboard-conv-motion.css"), /grid-area:\s*convo/);
});

test("stage gates awayDoze and dozing on an active phone (real source lines)", () => {
  const src = read("dashboard-companion-stage.js");
  const a = src.match(/const phoneBusy = [^\n]*\n\s*const awayDoze = [^\n]*/);
  const d = src.match(/S\.dozing = [^\n]*/);
  assert.ok(a && d, "the doze lines are found");
  const run = (co, S) => JSON.parse(vm.runInNewContext(`${a[0]}\n${d[0]}\nJSON.stringify({ phoneBusy, awayDoze, dozing: S.dozing })`, { co, S, idleMs: 0 }));
  const base = () => ({ userAway: true, now: 10000, dozeWakeUntil: 0, dozing: true, posture: { activity: "idle" } });
  assert.deepEqual(run({ phoneMode: "typing" }, base()), { phoneBusy: true, awayDoze: false, dozing: false });
  assert.deepEqual(run({ phoneMode: "pickup" }, base()), { phoneBusy: true, awayDoze: false, dozing: false });
  assert.deepEqual(run({ phoneMode: "desk" }, base()), { phoneBusy: false, awayDoze: true, dozing: true });
  assert.deepEqual(run(null, base()), { phoneBusy: false, awayDoze: true, dozing: true }, "no co-lead state stays safe");
  assert.deepEqual(run(undefined, base()), { phoneBusy: false, awayDoze: true, dozing: true });
});

test("phoneWake resets busy/idle timers and extends the wake window", () => {
  const { C } = companion();
  const S = { now: 10000, lastBusy: 0, nextIdle: 0, dozeWakeUntil: 20000, activeRid: "r1", runner: C.scenarioRunner() };
  const sig = C.stageSignals.create(S, {});
  sig.phoneWake();
  assert.equal(S.lastBusy, 10000);
  assert.equal(S.nextIdle, 55000);
  assert.equal(S.dozeWakeUntil, 20000, "never shortens an existing wake");
  S.dozeWakeUntil = 0;
  sig.phoneWake();
  assert.equal(S.dozeWakeUntil, 13000);
  for (const g of ["phone_pickup", "phone_typing"]) {
    S.lastBusy = 0; S.nextIdle = 0; S.dozeWakeUntil = 0;
    sig.command({ sessionId: "r1", gesture: g });
    assert.equal(S.lastBusy, 10000, g);
    assert.equal(S.dozeWakeUntil, 13000, g);
  }
  S.lastBusy = 0;
  sig.command({ sessionId: "r1", gesture: "phone_putdown" });
  assert.equal(S.lastBusy, 0, "putdown does not wake");
});

test("reflex user-send wakes the stage even without a rig", () => {
  const { C } = companion();
  let wakes = 0;
  C.phoneWake = () => { wakes++; };
  C.triggerGesture = () => false;
  C.reflex.onUserSend();
  assert.equal(wakes, 1);
  C.triggerGesture = () => true;
  C.reflex.onUserSend();
  assert.equal(wakes, 3);
});

test("messenger relays frame presence and sends as ws-shell-activity", () => {
  const src = read("dashboard-companion-messenger-control.js");
  const m = src.match(/global\.addEventListener\?\.\("message", event => \{[\s\S]*?\n      \}, sig\);/);
  assert.ok(m, "the messenger message listener is found");
  const frameWin = {};
  const events = [], sends = [];
  let handler = null;
  const global = {
    addEventListener(type, fn) { if (type === "message") handler = fn; },
    WsCompanion: { reflex: { onUserSend: d => sends.push(["reflex", d.rid]) } }
  };
  const S = { brainFrame: { contentWindow: frameWin }, opts: { onUserSend: d => sends.push(["opts", d.rid]) } };
  vm.runInNewContext(`(function (global, S, currentOrigin, docRef, sig, CustomEvent, settingsShortcut, keyboardToggle, isSettingsDocked, close, settingsUserSend) { ${m[0]} })`, {})(
    global, S, () => "http://localhost", () => ({ dispatchEvent: ev => events.push(ev.type) }), {}, class { constructor(t) { this.type = t; } }, () => false, () => {}, () => false, () => {}, () => {});
  const send = (data, source = frameWin, origin = "http://localhost") => handler({ origin, source, data });
  send({ wsShell: "press" });
  send({ wsShell: "activity" });
  send({ wsShell: "key", key: "esc" });
  assert.deepEqual(events, ["ws-shell-activity", "ws-shell-activity", "ws-shell-activity"]);
  assert.deepEqual(sends, []);
  send({ wsCompanionCompact: "user-send", rid: "r9" });
  assert.equal(events.length, 4, "a send counts as presence");
  assert.deepEqual(sends, [["reflex", "r9"], ["opts", "r9"]]);
  send({ wsShell: "nav", href: "/x" });
  send({ wsShell: "press" }, frameWin, "http://elsewhere");
  send({ wsShell: "press" }, {});
  send({ wsCompanionCompact: "user-send", rid: "bad" }, {});
  send(null);
  send("press");
  assert.equal(events.length, 4, "other kinds, foreign origin, wrong source and junk relay nothing");
  assert.equal(sends.length, 2);
});

test("phone_active snapshots and gesture case wake the stage", () => {
  const { C } = companion();
  const S = { now: 5000, lastBusy: 0, nextIdle: 0, dozeWakeUntil: 0, activeRid: "r1", runner: C.scenarioRunner(), latestPhoneSnap: null, unreadBadge: { hidden: true, textContent: "" }, character: { dataset: {} } };
  const sig = C.stageSignals.create(S, { isVrm: () => false });
  sig.phoneState({ state: "phone_active", seq: 1 });
  assert.equal(S.lastBusy, 5000);
  S.lastBusy = 0;
  sig.command({ sessionId: "r1", gesture: " Phone_Typing " });
  assert.equal(S.lastBusy, 5000);
  const bad = { now: NaN, lastBusy: 7, nextIdle: 7, dozeWakeUntil: 7 };
  C.stageSignals.create(bad, {}).phoneWake();
  assert.equal(bad.lastBusy, 7, "a non-finite clock is a no-op");
});

test("rejected visuals still admit fresh dialogue and mood", () => {
  const { C, context } = companion();
  context.performance = { now: () => 100 };
  const calls = [];
  const S = {
    now: 100, activeRid: "r1", runner: C.scenarioRunner(),
    doc: { hidden: false }, vrmRailVisible: true,
    pendingPhoneGesture: "", lastBusy: 0,
    rig: {
      triggerGesture: () => calls.push("gesture"),
      triggerBreakout: () => calls.push("breakout"),
      startSpeech: (text, opts) => calls.push([text, opts.mouthOnly]),
      setMood: () => calls.push("mood")
    }
  };
  const sig = C.stageSignals.create(S, { markVrmActivity() {}, schedule() {} });
  S.runner.fire("ask.open", 0, {});
  const payload = {
    sessionId: "r1", seq: 2, epoch: "a", gesture: "phone_pickup",
    breakout: "roam", mood: {}, quip: "Still here"
  };
  assert.equal(sig.command(payload), true);
  assert.deepEqual(calls, ["mood", ["Still here", true]]);
  assert.equal(C.reflex.isPhoneHoldActive(), false);
  assert.equal(S.lastBusy, 0);
  assert.equal(S.runner.tick(100).entry.id, "attention_point");
  S.rig = null;
  assert.equal(sig.command({ ...payload, seq: 3, mood: null, quip: "" }), false);
  assert.equal(S.pendingPhoneGesture, "");
  S.runner.clear();
  assert.equal(sig.command({ ...payload, seq: 3, mood: null }), false);
  assert.equal(S.pendingPhoneGesture, "");
});

test("sparse direction keeps the running rule choreography and its clock", () => {
  const { C } = companion();
  const runner = C.scenarioRunner({
    choreography: {
      on: "test.start", priority: 40,
      steps: [{ pose: "typing", gaze: "scan", ms: 100 }, { pose: "perched", gaze: "up", ms: 1800 }]
    }
  });
  runner.fire("test.start", 0, {});
  const base = runner.tick(30);
  const overlay = C.directedCommand({ fx: "sparkle", ttl_ms: 1000 }, null, runner);
  runner.direct(overlay.beats, 30, overlay.ttl, overlay.id, overlay.partial);
  runner.fire("session.celebrate", 40, {});
  const playing = runner.tick(150);
  assert.equal(playing.entry.id, "directed");
  assert.equal(playing.partial, true);
  assert.deepEqual(Object.keys(playing.beat), ["fx"]);
  assert.equal(runner.ruleBeat(), base);
  assert.equal(base.beat.pose, "perched");
  assert.equal(base.start, 100);
  assert.equal(runner.tick(1030), base);
});
