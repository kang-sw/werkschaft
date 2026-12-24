// Companion dogfood fixes: compact thinking overlay layout and interaction presence.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./asset-source.cjs");

const assets = path.join(__dirname, "..", "assets");
const read = name => fs.readFileSync(path.join(assets, name), "utf8");
const MODULES = ["builtins", "packs", "focus", "compositor", "scenarios", "menu", "reflex", "quip", "alert", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-pose-beats", "vrm-pose", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-actuators", "vrm-avatar", "vrm", "stage-signals", "stage-geometry", "stage-layout", "stage"];

function companion() {
  const context = vm.createContext({ window: {}, URLSearchParams, AbortController });
  for (const name of MODULES) vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), context);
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

test("phoneWake resets the idle-event cadence", () => {
  const { C } = companion();
  const S = { now: 10000, lastBusy: 0, nextIdle: 0, activeRid: "r1", runner: C.scenarioRunner() };
  const sig = C.stageSignals.create(S, {});
  sig.phoneWake();
  assert.equal(S.lastBusy, 10000);
  assert.equal(S.nextIdle, 55000);
  sig.phoneWake();
  for (const g of ["phone_pickup", "phone_typing"]) {
    S.lastBusy = 0; S.nextIdle = 0;
    sig.command({ sessionId: "r1", gesture: g });
    assert.equal(S.lastBusy, 10000, g);
  }
  S.lastBusy = 0;
  sig.command({ sessionId: "r1", gesture: "phone_putdown" });
  assert.equal(S.lastBusy, 0, "putdown does not wake");
});

test("user-send reports conductor input even without a rig", () => {
  const { C } = companion(), events = [];
  C.stateMachine = { reportSignal: (...args) => events.push(args) };
  C.triggerGesture = () => assert.fail("send cannot start a host gesture");
  C.reflex.onUserSend();
  assert.deepEqual(JSON.parse(JSON.stringify(events)), [["user:message_send", {surface: "companion-messenger"}]]);
  assert.equal(C.reflex.isPhoneHoldActive(), false);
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
  const S = { now: 5000, lastBusy: 0, nextIdle: 0, activeRid: "r1", runner: C.scenarioRunner(), latestPhoneSnap: null, unreadBadge: { hidden: true, textContent: "" }, character: { dataset: {} } };
  const sig = C.stageSignals.create(S, { isVrm: () => false });
  sig.phoneState({ state: "phone_active", seq: 1 });
  assert.equal(S.lastBusy, 5000);
  S.lastBusy = 0;
  sig.command({ sessionId: "r1", gesture: " Phone_Typing " });
  assert.equal(S.lastBusy, 5000);
  const bad = { now: NaN, lastBusy: 7, nextIdle: 7 };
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
  S.runner.acceptsDirect = () => false;
  const payload = {
    sessionId: "r1", seq: 2, epoch: "a", gesture: "phone_pickup",
    breakout: "roam", mood: {}, quip: "Still here"
  };
  assert.equal(sig.command(payload), true);
  assert.deepEqual(calls, ["mood", ["Still here", true]]);
  assert.equal(C.reflex.isPhoneHoldActive(), false);
  assert.equal(S.lastBusy, 0);
  assert.equal(S.runner.tick(100), null);
  S.rig = null;
  assert.equal(sig.command({ ...payload, seq: 3, mood: null, quip: "" }), false);
  assert.equal(S.pendingPhoneGesture, "");
  S.runner.clear();
  assert.equal(sig.command({ ...payload, seq: 3, mood: null }), false);
  assert.equal(S.pendingPhoneGesture, "");
});

test("sparse direction keeps its partial fields and expires without host playback", () => {
  const { C } = companion(), runner = C.scenarioRunner();
  const overlay = C.directedCommand({ fx: "sparkle", ttl_ms: 1000 }, null, runner);
  runner.direct(overlay.beats, 30, overlay.ttl, overlay.id, overlay.partial);
  const playing = runner.tick(150);
  assert.equal(playing.entry.id, "directed");
  assert.equal(playing.partial, true);
  assert.deepEqual(Object.keys(playing.beat), ["fx"]);
  assert.equal(runner.tick(1030), null);
});
