// Companion dogfood fixes: compact thinking overlay layout and sleep-texting.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const assets = path.join(__dirname, "..", "assets");
const read = name => fs.readFileSync(path.join(assets, name), "utf8");
const MODULES = ["builtins", "packs", "focus", "compositor", "scenarios", "menu", "reflex", "quip", "alert", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props", "vrm-pose", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport", "vrm-avatar", "vrm", "stage-signals", "stage-layout", "stage"];

function companion() {
  const context = vm.createContext({ window: {}, URLSearchParams, AbortController });
  for (const name of MODULES) vm.runInContext(read(`dashboard-companion-${name}.js`), context);
  return { C: context.window.WsCompanion, context };
}

test("compact CSS overlays the motion canvas over the flex column without :has(", () => {
  const css = read("dashboard-compact.css");
  const m = css.match(/:root\[data-compact="1"\] \.dgrid\.live > \.d-conv-motion-overlay\s*\{([^}]*)\}/);
  assert.ok(m, "compact overlay rule exists");
  assert.match(m[1], /position:\s*absolute/);
  assert.match(m[1], /inset:\s*0/);
  assert.match(m[1], /grid-area:\s*auto/);
  assert.match(m[1], /z-index:\s*2/);
  assert.match(m[1], /pointer-events:\s*none/);
  assert.match(css, /\.dgrid\.live[^{]*\{[^}]*position:\s*relative/);
  assert.ok(!css.includes(":has("));
  // the full-page rule is untouched
  assert.match(read("dashboard-conv-motion.css"), /grid-area:\s*convo/);
});

test("stage gates awayDoze and dozing on an active phone", () => {
  const src = read("dashboard-companion-stage.js");
  assert.match(src, /const phoneBusy = Boolean\(co\?\.phoneMode && co\.phoneMode !== "desk"\)/);
  assert.match(src, /const awayDoze = !phoneBusy && S\.userAway/);
  assert.match(src, /S\.dozing = !phoneBusy && \(awayDoze/);
});

test("phoneWake resets busy/idle timers and extends the wake window", () => {
  const { C } = companion();
  const S = { now: 10000, lastBusy: 0, nextIdle: 0, dozeWakeUntil: 20000, activeRid: "r1" };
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
  assert.match(src, /data\.wsShell === "press" \|\| data\.wsShell === "activity" \|\| data\.wsShell === "key"/);
  assert.match(src, /wsCompanionCompact === "user-send"\) \{\s*try \{ docRef\(\)\?\.dispatchEvent\(new CustomEvent\("ws-shell-activity"\)\)/);
});
