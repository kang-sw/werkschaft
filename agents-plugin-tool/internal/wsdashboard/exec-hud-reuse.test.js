// Exec HUD adapters and job ID reuse: a non-reset delta that lists an ID in
// both removed and upserts names a newer job under an evicted job's ID. The
// strip and peek adapters retire the old lifetime (stop in flight, dismissal,
// chip, output offsets, waiting toast, notice retry), while an ordinary reset
// that brings the same ID back keeps them. Runs the real owner model
// (assets/generated/exec-hud-model-classic.mjs) and the production functions.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const assets = path.join(__dirname, 'assets');
const hudSrc = fs.readFileSync(path.join(assets, 'dashboard-exec-hud.js'), 'utf8');
const peekSrc = fs.readFileSync(path.join(assets, 'dashboard-exec-hud-peek.js'), 'utf8');
const modelSrc = fs.readFileSync(path.join(assets, 'generated', 'exec-hud-model-classic.mjs'), 'utf8');

function fn(src, name) {
  const m = src.match(new RegExp('\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}'));
  assert.ok(m, 'production function exists: ' + name);
  return m[0];
}

const AGG = { self_running: 0, descendant_running: 0, total_running: 0, total_finished: 0, can_control: true };

function harness() {
  const calls = { render: [], peek: [], saved: 0, pollStop: 0 };
  const ctx = {
    window: {},
    xhEnabled: true, xhAbsent: false, xhSig: 'sig',
    xhStopReq: Object.create(null), xhDismissed: Object.create(null), xhSlotById: Object.create(null),
    xhStopWait: Object.create(null), xhNoticeBusy: Object.create(null),
    xhToastEl: null, xhOut: null, xhConfT: 0,
    xhPk: { open: false, id: '', confirm: '', follow: false, pending: 3, sig: 'x' },
    clearInterval() {},
    xhSaveDismissed() { calls.saved++; },
    xhPollStop() { calls.pollStop++; },
    xhRender(force) { calls.render.push(force); },
    xhPeekJobsChanged(u) { calls.peek.push(u); },
    xhStopSettle() {}
  };
  vm.createContext(ctx);
  vm.runInContext(modelSrc, ctx);
  ctx.xoModel = ctx.window.WsExecHudModel.createModel({ scope: 'owner', now: () => 1000 });
  vm.runInContext(fn(hudSrc, 'xhOnList') + fn(hudSrc, 'xhRetire') + fn(peekSrc, 'xhPeekRetire'), ctx);
  const list = (body) => {
    const m = ctx.xoModel, tok = m.issueList();
    const u = m.applyList(tok, 200, Object.assign({ removed: [], upserts: [] }, AGG, body));
    assert.equal(u.accepted, true);
    ctx.xhOnList(u);
    return u;
  };
  return { ctx, calls, list };
}

function seedHeld(ctx, id) {
  // What the page holds for the first lifetime: a stop in flight, a
  // dismissal, a drawn chip, the open peek with its output, a waiting toast,
  // a notice retry, and a toast up for it.
  ctx.xhStopReq[id] = {};
  ctx.xoModel.setStopping(id, true);
  ctx.xhDismissed[id] = true;
  ctx.xhSlotById[id] = { sig: 'old', el: {} };
  ctx.xhPk.open = true; ctx.xhPk.id = id; ctx.xhPk.confirm = id;
  ctx.xhOut = { id, next: 4096 };
  ctx.xhStopWait[id] = 1;
  ctx.xhNoticeBusy[id] = {};
  ctx.xhToastEl = { hidden: false, getAttribute: () => id };
}

test('a reused ID retires the old lifetime before its new row is drawn', () => {
  const { ctx, calls, list } = harness();
  list({ cursor: 'c1', reset: true, upserts: [{ id: 'j', state: 'running', origin: 'user', command: 'old', started_at: 10 }] });
  seedHeld(ctx, 'j');
  const oldRead = ctx.xoModel.issueRead('j', 'output');

  const u = list({ cursor: 'c2', removed: ['j'], upserts: [{ id: 'j', state: 'running', origin: 'user', command: 'new', started_at: 20 }] });
  assert.deepEqual(Array.from(u.removed), ['j']);
  assert.deepEqual(Array.from(u.changed), ['j']);

  assert.equal(ctx.xoModel.get('j').command, 'new');
  assert.equal(ctx.xoModel.isCurrent(oldRead), false, 'the old lifetime read is no longer current');
  assert.equal('j' in ctx.xhStopReq, false, 'stop in flight retired');
  assert.equal(ctx.xoModel.isStopping('j'), false, 'the new row is not stopping');
  assert.equal('j' in ctx.xhDismissed, false, 'dismissal retired');
  assert.equal(calls.saved, 1, 'dismissals saved once');
  assert.equal(ctx.xhSlotById.j.sig, '', 'the chip is rebuilt');
  assert.equal(ctx.xhSig, '', 'the strip redraws');
  assert.equal(ctx.xhOut, null, 'the old offsets are dropped');
  assert.equal(calls.pollStop, 1, 'the old output read is stopped');
  assert.equal(ctx.xhPk.confirm, '', 'the stop confirmation is dropped');
  assert.equal(ctx.xhPk.sig, '', 'the panel head redraws');
  assert.equal('j' in ctx.xhStopWait, false, 'waiting stop toast retired');
  assert.equal('j' in ctx.xhNoticeBusy, false, 'notice retry retired');
  assert.equal(ctx.xhToastEl.hidden, true, 'the old toast is hidden');
  assert.deepEqual(calls.render, [true, false], 'the reset, then the reuse delta, are drawn');
  assert.equal(calls.peek.length, 2, 'the panel is patched with the update');
});

test('an ordinary reset that brings the ID back keeps what the page holds', () => {
  const { ctx, calls, list } = harness();
  list({ cursor: 'c1', reset: true, upserts: [{ id: 'j', state: 'running', origin: 'user', command: 'cmd', started_at: 10 }] });
  seedHeld(ctx, 'j');
  const out = ctx.xhOut;

  const u = list({ cursor: 'c2', reset: true, upserts: [{ id: 'j', state: 'running', origin: 'user', command: 'cmd', started_at: 10 }] });
  assert.equal(u.reset, true);
  assert.deepEqual(Array.from(u.removed), [], 'a reset lists only the IDs it did not bring back');
  assert.equal('j' in ctx.xhStopReq, true, 'stop still in flight');
  assert.equal(ctx.xoModel.isStopping('j'), true, 'the reset entry is re-marked stopping');
  assert.equal(ctx.xhDismissed.j, true, 'dismissal kept');
  assert.equal(calls.saved, 0);
  assert.equal(ctx.xhOut, out, 'output offsets kept');
  assert.equal(ctx.xhPk.confirm, 'j', 'confirmation kept');
  assert.equal(ctx.xhStopWait.j, 1);
  assert.equal(ctx.xhToastEl.hidden, false);
});

test('a plain removal retires the lifetime and leaves nothing under its ID', () => {
  const { ctx, list } = harness();
  list({ cursor: 'c1', reset: true, upserts: [{ id: 'j', state: 'exited', exit_code: 0, origin: 'user', command: 'cmd', started_at: 10, ended_at: 20 }] });
  ctx.xhDismissed.j = true;
  ctx.xhStopWait.j = 1;
  list({ cursor: 'c2', removed: ['j'] });
  assert.equal(ctx.xoModel.get('j'), undefined);
  assert.equal('j' in ctx.xhDismissed, false);
  assert.equal('j' in ctx.xhStopWait, false);
});
