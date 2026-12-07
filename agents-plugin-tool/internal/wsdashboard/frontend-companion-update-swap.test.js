const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { loadCompanion } = require("./testdata/companion-vrm-test-support.cjs");

function fixture() {
  let wall = 100;
  const { C, context } = loadCompanion({ performance: { now: () => wall } });
  let hidden = false;
  const createProps = C.vrmCoLeadProps.createCoLeadProps;
  C.vrmCoLeadProps.createCoLeadProps = options => ({
    ...createProps(options), isLaptopHidden: () => hidden
  });
  // Re-evaluate only after installing visibility: coLead captures the factory.
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-vrm-colead.js"), "utf8"), context);
  const co = C.createVrmCoLead({});
  const switches = [];
  co.syncInitialSession("session-x", { nowMs: wall });
  co.setSessionSwitchCallback(changed => switches.push(changed));
  function advance(ms) {
    const end = wall + ms;
    while (wall < end) {
      wall = Math.min(end, wall + 50);
      co.step({ dt: 0.05, elapsed: wall / 1000, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0 });
    }
  }
  function change(id) { return co.onSessionSwitch(id, { nowMs: wall }); }
  return { co, switches, advance, change, hide() { hidden = true; } };
}

test("update session switches hold appearance, replace epochs and commit both appearance values once", () => {
  const f = fixture(), original = f.co.getCoLeadState();
  f.co.setUpdatePathActive(true);
  f.change("session-y");
  let pending = f.co.getCoLeadState();
  assert.equal(pending.pendingLaptopSwap, true);
  assert.equal(pending.laptopAccent, original.laptopAccent);
  assert.equal(pending.laptopVariant, original.laptopVariant);
  assert.equal(pending.swapActive, false);
  assert.equal(pending.swapDeferred, false);
  assert.deepEqual(f.switches, [true]);
  const oldEpoch = pending.pendingLaptopSwapEpoch;
  f.change("session-z");
  pending = f.co.getCoLeadState();
  assert.ok(pending.pendingLaptopSwapEpoch > oldEpoch);
  assert.equal(f.co.commitLaptopSwap(oldEpoch), false);
  assert.equal(f.co.getCoLeadState().pendingLaptopSwap, true);
  assert.equal(f.co.commitLaptopSwap(pending.pendingLaptopSwapEpoch), true);
  const applied = f.co.getCoLeadState();
  assert.equal(applied.pendingLaptopSwap, false);
  assert.equal(applied.laptopAccent, pending.targetLaptopAccent);
  assert.equal(f.co.commitLaptopSwap(pending.pendingLaptopSwapEpoch), false);
});

test("switch back cancels pending; same ID and initial sync produce no event", () => {
  const f = fixture();
  f.co.setUpdatePathActive(true);
  f.change("session-x");
  assert.equal(f.switches.length, 0);
  f.change("session-y");
  f.change("session-x");
  assert.equal(f.co.getCoLeadState().pendingLaptopSwap, false);
  assert.deepEqual(f.switches, [true, false]);
});

test("rapid update switches never start dizziness or park a blocked swap", () => {
  const f = fixture();
  f.co.setUpdatePathActive(true);
  assert.equal(f.co.triggerKnock, undefined);
  for (const id of ["a", "b", "c", "d", "e"]) f.change(id);
  const state = f.co.getCoLeadState();
  assert.equal(state.dizzyActive, false);
  assert.equal(state.swapActive, false);
  assert.equal(state.swapDeferred, false);
  f.advance(1000);
  assert.equal(f.co.getCoLeadState().swapActive, false);
});

test("pending appearance deadline remains anchored at first switch and stale reply cannot affect the next one", () => {
  const f = fixture();
  f.co.setUpdatePathActive(true);
  f.change("session-y");
  const stale = f.co.getCoLeadState().pendingLaptopSwapEpoch;
  f.advance(1000);
  f.change("session-z");
  f.advance(450);
  assert.equal(f.co.getCoLeadState().pendingLaptopSwap, true);
  f.advance(50);
  assert.equal(f.co.getCoLeadState().pendingLaptopSwap, false);
  f.change("session-next");
  assert.equal(f.co.commitLaptopSwap(stale), false);
  assert.equal(f.co.getCoLeadState().pendingLaptopSwap, true);
});

test("entering update cancels an active procedural swap; fallback restores later procedural swaps", () => {
  const f = fixture();
  f.change("session-y");
  assert.equal(f.co.getCoLeadState().swapActive, true);
  f.co.setUpdatePathActive(true);
  assert.equal(f.co.getCoLeadState().swapActive, false);
  assert.equal(f.co.getCoLeadState().pendingLaptopSwap, true);
  f.co.setUpdatePathActive(false);
  f.change("session-z");
  assert.equal(f.co.getCoLeadState().swapActive, true);
});

test("legacy session switch keeps the existing trough commit", () => {
  const f = fixture(), initial = f.co.getCoLeadState().laptopAccent;
  f.change("session-y");
  assert.equal(f.co.getCoLeadState().laptopAccent, initial);
  f.advance(700);
  assert.equal(f.co.getCoLeadState().laptopAccent, f.co.getCoLeadState().targetLaptopAccent);
  assert.equal(f.co.getCoLeadState().pendingLaptopSwap, false);
});

test("a hidden laptop commits the pending appearance before the deadline", () => {
  const f = fixture();
  f.co.setUpdatePathActive(true);
  f.change("session-y");
  f.hide();
  f.advance(50);
  assert.equal(f.co.getCoLeadState().pendingLaptopSwap, false);
});
