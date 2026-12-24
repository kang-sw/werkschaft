const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

function load(names) {
  const win = { WsCompanion: {} };
  const ctx = vm.createContext({ window: win, setTimeout, clearTimeout, performance });
  for (const name of names) {
    vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), ctx);
  }
  return win.WsCompanion;
}

const KINDS = [
  ["brain_subagent_spawn", "subagent.spawn"],
  ["brain_subagent_done", "subagent.done"],
  ["brain_mail_send", "mail.send"],
  ["brain_mail_recv", "mail.recv"]
];

test("Brain keyed SSE kinds map to stage signals with the relay token shape", () => {
  const { reflex } = load(["reflex"]);
  const got = [];
  reflex.setSignalHandler(s => got.push(s));
  KINDS.forEach(([kind, stage], i) => {
    assert.equal(reflex.onBrainState({ epoch: "e1", kind, replyId: "brain-1", key: "k" + i, seq: i + 1 }), true);
    assert.equal(JSON.stringify(got[i]), JSON.stringify({ kind: stage, token: `${stage}:brain-1:k${i}`, rid: "brain-1", source: "brain" }));
  });
  assert.equal(got.length, 4);
});

test("Brain keyed SSE dedupes duplicate seq per epoch and ignores keyless or handlerless events", () => {
  const { reflex } = load(["reflex"]);
  const got = [];
  reflex.setSignalHandler(s => got.push(s));
  const ev = { epoch: "e1", kind: "brain_mail_send", replyId: "b", key: "m1", seq: 5 };
  assert.equal(reflex.onBrainState(ev), true);
  assert.equal(reflex.onBrainState(ev), false);
  assert.equal(reflex.onBrainState({ ...ev, seq: 4, key: "m0" }), false);
  assert.equal(got.length, 1);
  // New epoch restarts seq.
  assert.equal(reflex.onBrainState({ ...ev, epoch: "e2", seq: 1, key: "m2" }), true);
  assert.equal(got.length, 2);
  // Old daemons / missing key: nothing fires.
  assert.equal(reflex.onBrainState({ epoch: "e2", kind: "brain_mail_recv", replyId: "b", seq: 2 }), false);
  reflex.setSignalHandler(null);
  assert.equal(reflex.onBrainState({ epoch: "e2", kind: "brain_mail_recv", replyId: "b", key: "x", seq: 3 }), false);
  assert.equal(got.length, 2);
});

test("keyed gate collapses Brain SSE and viewed-session relay duplicates of one event", () => {
  const { signalKeyedGate } = load(["stage-signals"]);
  const gate = signalKeyedGate();
  const sig = (kind, token, source) => ({ kind, token, source, rid: "b" });
  // Mail: unique ring entry key, either arrival order, never refires.
  assert.equal(gate.duplicate(sig("mail.send", "mail.send:b:e1", "brain"), 0), false);
  assert.equal(gate.duplicate(sig("mail.send", "mail.send:b:e1", "frame"), 50), true);
  assert.equal(gate.duplicate(sig("mail.recv", "mail.recv:b:e2", "frame"), 0), false);
  assert.equal(gate.duplicate(sig("mail.recv", "mail.recv:b:e2", "brain"), 99999), true);
  // Subagent done: relay appends ":<n>".
  assert.equal(gate.duplicate(sig("subagent.done", "subagent.done:b:child-1", "brain"), 0), false);
  assert.equal(gate.duplicate(sig("subagent.done", "subagent.done:b:child-1:1", "frame"), 300), true);
  // Different agent with digit-suffixed ids is not collapsed.
  assert.equal(gate.duplicate(sig("subagent.done", "subagent.done:b:child-2", "brain"), 300), false);
  // A later resumed-turn finish outside the window fires again.
  assert.equal(gate.duplicate(sig("subagent.done", "subagent.done:b:child-1:2", "frame"), 20000), false);
  // Spawn dedupes in-window and unrelated kinds are untouched.
  assert.equal(gate.duplicate(sig("subagent.spawn", "subagent.spawn:b:c", "frame"), 0), false);
  assert.equal(gate.duplicate(sig("subagent.spawn", "subagent.spawn:b:c", "brain"), 10), true);
  assert.equal(gate.duplicate(sig("session.idle", "session.idle:b:1", "frame"), 0), false);
  assert.equal(gate.duplicate(sig("session.idle", "session.idle:b:1", "frame"), 1), false);
});

test("lifecycle wires the reflex signal handler to the stage receiveSignal", () => {
  const lifecycle = fs.readFileSync(path.join(__dirname, "assets", "dashboard-lifecycle.js"), "utf8");
  const stage = readAssetSource("wsdashboard", "dashboard-companion-stage.js");
  assert.match(lifecycle, /reflex\?\.setSignalHandler\?\.\(/);
  assert.match(lifecycle, /shCompanion\?\.receiveSignal\?\.\(signal\)/);
  assert.match(stage, /receiveSignal: signals\.receiveSignal/);
});

test("keyed gate keeps same-source rapid resumed-turn subagent.done but collapses a cross-source echo", () => {
  const { signalKeyedGate } = load(["stage-signals"]);
  const gate = signalKeyedGate();
  const sig = (token, source) => ({ kind: "subagent.done", token, source, rid: "b" });
  assert.equal(gate.duplicate(sig("subagent.done:b:c", "brain"), 0), false);
  assert.equal(gate.duplicate(sig("subagent.done:b:c", "brain"), 500), false);
  assert.equal(gate.duplicate(sig("subagent.done:b:c:1", "frame"), 600), true);
  assert.equal(gate.duplicate(sig("subagent.done:b:z:1", "frame"), 0), false);
  assert.equal(gate.duplicate(sig("subagent.done:b:z:2", "frame"), 400), false);
});

test("receiveSignal fires the runner once per keyed event and wakes the VRM loop", () => {
  const C = load(["stage-signals"]);
  const fired = [];
  let marks = 0, schedules = 0;
  const S = {
    guards: {}, state: { routeKind: "session" }, posture: { activity: "idle" }, now: 0, lastBusy: 0,
    runner: { cue() {}, fire: (kind, now, guards, signal) => fired.push(kind + "|" + signal.source),  },
    pairs: { observe: () => false }
  };
  const api = C.stageSignals.create(S, { isVrm: () => false, markVrmActivity: () => { marks++; }, schedule: () => { schedules++; } });
  api.receiveSignal({ kind: "mail.send", token: "mail.send:b:e1", rid: "b", source: "brain" });
  api.receiveSignal({ kind: "mail.send", token: "mail.send:b:e1", rid: "b", source: "frame" });
  assert.equal(fired.join(","), "mail.send|brain");
  assert.ok(marks >= 1 && schedules >= 1);
});

test("hidden character receives rail asks without pills or breakout and restores cleanly", () => {
  const C = load(["stage-signals"]);
  let shows = 0, breakouts = 0, visible = false, current = null;
  const S = {
    characterHidden: true, vrmRailVisible: true, doc: { hidden: false },
    guards: {}, state: { routeKind: "session" }, posture: { activity: "idle" }, now: 0,
    runner: { fire() {} }, pairs: { observe: () => false },
    rig: { triggerBreakout() { breakouts++; } },
    alertCtrl: {
      show(signal) { shows++; visible = true; current = signal; return true; },
      isVisible: () => visible, current: () => current, position() {}, hide() { visible = false; }
    }
  };
  const api = C.stageSignals.create(S, {
    isVrm: () => true, isModalDimActive: () => false, markVrmActivity() {}, schedule() {}
  });
  const ask = token => ({ kind: "ask.open", source: "rail", reason: "ask", rid: "other", token });
  api.receiveSignal(ask("hidden"));
  api.receiveSignal({ kind: "session.error", source: "rail", token: "error" });
  assert.equal(shows, 0, "no orphaned pill can mount on the stage node");
  assert.equal(breakouts, 0, "hidden signals cannot start a character effect");
  S.characterHidden = false;
  assert.equal(visible, false, "restore has no stale hidden-time pill");
  api.receiveSignal(ask("restored"));
  assert.equal(shows, 1);
  assert.equal(visible, true);
  assert.equal(S.alertUntil, S.now + 9000, "restored alerts retain their bounded lifetime");
  assert.equal(breakouts, 0, "restored alerts leave breakout choreography to the conductor");
});
