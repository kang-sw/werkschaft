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
const { readAssetSource } = require('./testdata/asset-source.cjs');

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

const composerSrc = readAssetSource('wsdashboard', 'dashboard-composer-exec.js');

function composerHarness() {
  const timers = new Map(), requests = [], stores = new Map(), events = [], badges = [];
  let clock = 1000, nextTimer = 1;
  const ctx = {
    window: {}, cexecEnabled: true, cexecSubs: Object.create(null), cexecAdmissionStarts: new WeakMap(),
    histPending: Object.create(null), histSubTags: Object.create(null), histJobsAbsent: false,
    histOpen: false, BANG_HIST_MAX: 100, BANG_HIST_POLL_MAX: 20, BANG_HIST_POLL_MS: 30000,
    xhEnabled: false, xhAbsent: false, rid: 'owner', XHM: null,
    xoModel: null, xoBusy: false, xoWant: null, xoRetryT: 0, xoRetryMs: 0,
    Date: { now: () => clock },
    CustomEvent: class { constructor(type, opts) { this.type = type; this.detail = opts.detail; } },
    setTimeout(fn, ms) { const id = nextTimer++; timers.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    bangHistNow: () => ++clock, bangHistTag: () => '/launch', bangRootTag: cwd => cwd || '',
    histReadStore(tag) { return structuredClone(stores.get(tag) || { rows: [], clearedAt: 0, deleted: {} }); },
    histWriteStore(tag, store) { stores.set(tag, structuredClone(store)); return true; },
    histEntryFits: () => true,
    histSyncBadge() { badges.push(true); },
    xoFetch(url) { return { then(fn) { requests.push({ url, fn }); } }; }
  };
  const handlers = new Map();
  ctx.window.addEventListener = (type, fn) => handlers.set(type, fn);
  ctx.window.dispatchEvent = event => { events.push(event); handlers.get(event.type)(event); };
  vm.createContext(ctx);
  vm.runInContext(modelSrc, ctx);
  ctx.XHM = ctx.window.WsExecHudModel;
  ctx.xoModel = ctx.XHM.createModel({ scope: 'owner', now: () => clock });
  const functions = ['cexecHandleCard', 'histRecordVerified', 'histCancelPending', 'histJobExit',
    'bangHistOnModel', 'histSchedulePoll', 'histRetire', 'histHasPending', 'histDropPending',
    'histReschedule', 'histFetchJobs', 'xoGet', 'xoWanted', 'xoRefresh', 'xoRun', 'xoSettle'];
  const listener = composerSrc.slice(composerSrc.indexOf('  window.addEventListener("ws:cexec-admitted"'),
    composerSrc.indexOf('  // --- fuzzy matching'));
  vm.runInContext(functions.map(name => fn(composerSrc, name)).join('\n') + listener, ctx);
  function apply(body, status = 200) {
    const m = ctx.xoModel;
    const u = m.applyList(m.issueList(), status, status === 200 ? Object.assign({}, AGG,
      { reset: !m.cursor, cursor: m.cursor + 'x', removed: [], upserts: [] }, body) : null);
    ctx.xoSettle(m, u, { hist: true });
    return u;
  }
  function admit(id, command, start, execID = 'j') {
    const sub = { id, command, origin: 'cexec', timer: 0 };
    ctx.cexecSubs[id] = sub;
    const card = { exec_id: execID, command, started_at: start };
    ctx.cexecHandleCard(sub, card);
    return { sub, card };
  }
  function reply(body, status = 200) {
    const request = requests.shift();
    assert.ok(request, 'a pending owner request exists even with the strip inactive');
    request.fn({ status, body: status === 200 ? Object.assign({}, AGG,
      { reset: !ctx.xoModel.cursor, cursor: ctx.xoModel.cursor + 'x', removed: [], upserts: [] }, body) : null });
  }
  function fire(id) { const t = timers.get(id); assert.ok(t); timers.delete(id); t.fn(); }
  return { ctx, timers, requests, stores, events, badges, apply, admit, reply, fire,
    rows: tag => stores.get(tag)?.rows || [], advance: ms => { clock += ms; } };
}

function userJob(command = 'new', start = 20, patch = {}) {
  return { id: 'j', origin: 'user', state: 'running', command, cwd: '/verified',
    started_at: start, written: 0, ...patch };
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

for (const mode of ['reset', 'legacy']) {
  test(mode + ': a complete snapshot retires reused ID state in the deployed strip and peek', () => {
    const { ctx, list } = harness(), m = ctx.xoModel;
    const old = { id: 'j', origin: 'user', state: 'exited', command: 'old', cwd: '/old',
      started_at: 10, ended_at: 15, written: 4096, exit_code: 17 };
    if (mode === 'legacy') {
      m.applyList(m.issueList(), 404);
      ctx.xhOnList(m.applyList(m.issueList(), 200, { jobs: [old] }));
    } else list({ cursor: 'a', reset: true, upserts: [old] });
    seedHeld(ctx, 'j'); m.dismiss('j');
    const token = m.issueRead('j');
    const fresh = userJob('new', 30);
    const u = mode === 'legacy' ? m.applyList(m.issueList(), 200, { jobs: [fresh] }) :
      m.applyList(m.issueList(), 200, Object.assign({}, AGG, { cursor: 'b', reset: true, upserts: [fresh], removed: [] }));
    ctx.xhOnList(u);
    assert.deepEqual(Array.from(u.removed), ['j']);
    assert.equal(m.get('j').state, 'running');
    assert.equal(m.get('j').written, 0);
    assert.equal(m.isCurrent(token), false);
    assert.equal(m.isDismissed('j'), false);
    assert.equal(ctx.xhOut, null);
    assert.equal(ctx.xhStopWait.j, undefined);
    assert.equal(ctx.xhStopReq.j, undefined);
    assert.equal(ctx.xhPk.confirm, '');
  });
}

test('fresh admission before removal waits through 304, removal and replacement for verified cwd and exit', () => {
  const h = composerHarness();
  h.apply({ upserts: [userJob('old', 10, { state: 'exited', ended_at: 15, exit_code: 17, cwd: '/old' })] });
  h.admit('fresh', 'new', 20);
  assert.deepEqual(h.rows('/old'), []);
  assert.deepEqual(h.rows('/verified'), []);
  assert.ok(h.ctx.histPending.j);
  assert.equal(h.requests.length, 1);
  h.reply(null, 304);
  assert.ok(h.ctx.histPending.j, '304 cannot verify the cached old row');
  assert.equal(h.timers.size, 1);
  h.fire(h.ctx.histPending.j.timer);
  h.reply({ removed: ['j'] });
  assert.ok(h.ctx.histPending.j, 'a removal cannot retire an unverified admission');
  h.fire(h.ctx.histPending.j.timer);
  h.reply({ upserts: [userJob('new', 20, { state: 'exited', ended_at: 25, exit_code: 3 })] });
  assert.deepEqual(h.rows('/old'), []);
  assert.equal(h.rows('/verified')[0].cmd, 'new');
  assert.equal(h.rows('/verified')[0].exit, 3);
  assert.equal(h.ctx.histPending.j, undefined);
  assert.equal(h.timers.size, 0);
});

test('304 then same-delta remove and upsert verifies the fresh admission, never the cached terminal job', () => {
  const h = composerHarness();
  h.apply({ upserts: [userJob('old', 10, { state: 'exited', ended_at: 15, exit_code: 17, cwd: '/old' })] });
  h.admit('new', 'new', 20);
  h.reply(null, 304);
  h.fire(h.ctx.histPending.j.timer);
  h.reply({ removed: ['j'], upserts: [userJob('new', 20, { state: 'exited', ended_at: 25, exit_code: 0 })] });
  assert.deepEqual(h.rows('/old'), []);
  assert.deepEqual(h.rows('/verified').map(r => [r.cmd, r.exit]), [['new', 0]]);
  assert.equal(h.ctx.histPending.j, undefined);
  assert.equal(h.timers.size, 0);
});

test('a matching cached admission records immediately with verified cwd and no owner fetch', () => {
  const h = composerHarness();
  h.apply({ upserts: [userJob('new', 20, { state: 'exited', ended_at: 25, exit_code: 0 })] });
  h.admit('new', 'new', 20);
  assert.deepEqual(h.rows('/verified').map(r => [r.cmd, r.exit]), [['new', 0]]);
  assert.deepEqual(h.rows('/launch'), []);
  assert.equal(h.requests.length, 0);
  assert.equal(h.ctx.histPending.j, undefined);
  assert.equal(h.events.length, 1);
  assert.deepEqual(Object.keys(h.events[0].detail).sort(), ['command', 'exec_id', 'origin', 'submission_id']);
  assert.equal(h.ctx.cexecAdmissionStarts.has(h.events[0]), false, 'trusted timing expires after synchronous dispatch');
});

test('same command at a newer start does not verify against a stale cached lifetime', () => {
  const h = composerHarness();
  h.apply({ upserts: [userJob('new', 10, { state: 'exited', ended_at: 15, exit_code: 17, cwd: '/old' })] });
  h.admit('new', 'new', 20);
  assert.deepEqual(h.rows('/old'), []);
  h.reply({ removed: ['j'], upserts: [userJob('new', 20)] });
  assert.equal(h.rows('/verified')[0].exit, undefined);
  assert.equal(h.ctx.histPending.j.verifiedTag, '/verified');
});

test('newer admission supersedes an older pending entry and old timer callbacks cannot touch it', () => {
  const h = composerHarness();
  h.apply({ upserts: [] });
  h.admit('old', 'old', 10);
  h.reply(null, 304);
  const old = h.ctx.histPending.j, staleTimer = h.timers.get(old.timer).fn;
  h.ctx.histSubTags.new = '/new-launch';
  h.admit('new', 'new', 20);
  const fresh = h.ctx.histPending.j;
  assert.notEqual(fresh, old);
  assert.equal(old.cancelled, true);
  assert.equal(fresh.launchTag, '/new-launch');
  assert.equal(h.ctx.histSubTags.new, undefined);
  assert.equal(h.timers.size, 0);
  staleTimer();
  h.ctx.histSchedulePoll(old);
  assert.equal(h.ctx.histPending.j, fresh);
  assert.equal(h.requests.length, 1);
  h.reply({ removed: ['j'], upserts: [userJob()] });
  assert.equal(h.rows('/verified')[0].cmd, 'new');
});

test('a stale older card never suppresses a newer known pending admission and consumes its own tag', () => {
  const h = composerHarness();
  h.admit('new', 'new', 20);
  const fresh = h.ctx.histPending.j;
  h.ctx.histSubTags.old = '/old-launch';
  h.admit('old', 'old', 10);
  assert.equal(h.ctx.histPending.j, fresh);
  assert.equal(fresh.cancelled, false);
  assert.equal(h.ctx.histSubTags.old, undefined);
  h.reply({ upserts: [userJob()] });
  assert.deepEqual(h.rows('/verified').map(r => r.cmd), ['new']);
});

test('a stale terminal card waits without borrowing a newer cached row or dropping its later admission', () => {
  const h = composerHarness();
  h.apply({ upserts: [userJob('new', 20, { state: 'exited', ended_at: 25, exit_code: 0 })] });
  h.admit('stale', 'old', 10);
  assert.deepEqual(h.rows('/verified'), []);
  const old = h.ctx.histPending.j;
  h.admit('fresh', 'new', 20);
  assert.equal(old.cancelled, true);
  assert.deepEqual(h.rows('/verified').map(r => [r.cmd, r.exit]), [['new', 0]]);
});

test('pending duplicate admission events neither replace the entry nor reset its limits', () => {
  const h = composerHarness();
  const { sub, card } = h.admit('new', 'new', 20), entry = h.ctx.histPending.j;
  h.ctx.cexecHandleCard(sub, card);
  assert.equal(h.events.length, 1, 'the real card tracker emits once');
  h.ctx.window.dispatchEvent(new h.ctx.CustomEvent('ws:cexec-admitted', { detail: h.events[0].detail }));
  assert.equal(h.ctx.histPending.j, entry);
  assert.equal(h.requests.length, 1);
  assert.equal(h.ctx.histSubTags.new, undefined);
});

test('an old submission callback and reentrant dispatch cannot delete another tracked submission', () => {
  const h = composerHarness();
  const old = { id: 's', command: 'old', timer: 0 }, next = { id: 's', command: 'new', timer: 0 };
  h.ctx.cexecSubs.s = next; h.ctx.histSubTags.s = '/next';
  h.ctx.cexecHandleCard(old, { unknown: true });
  assert.equal(h.ctx.cexecSubs.s, next);
  assert.equal(h.ctx.histSubTags.s, '/next');
  const dispatch = h.ctx.window.dispatchEvent;
  h.ctx.window.dispatchEvent = e => {
    dispatch(e);
    h.ctx.cexecSubs.s = next; h.ctx.histSubTags.s = '/next';
  };
  h.ctx.cexecSubs.s = old;
  h.ctx.cexecHandleCard(old, { exec_id: 'j', command: 'old', started_at: 10 });
  assert.equal(h.ctx.cexecSubs.s, next);
  assert.equal(h.ctx.histSubTags.s, '/next');
});

test('cancellation invalidates captured callbacks and a delayed reply cannot record the cancelled launch', () => {
  const h = composerHarness();
  h.admit('s', 'new', 20);
  h.reply(null, 304);
  const entry = h.ctx.histPending.j, callback = h.timers.get(entry.timer).fn;
  h.ctx.histCancelPending('/launch', 'new');
  callback();
  assert.equal(h.timers.size, 0);
  assert.equal(h.requests.length, 0);
  assert.equal(h.ctx.histPending.j, undefined);
  h.apply({ upserts: [userJob()] });
  assert.deepEqual(h.rows('/verified'), []);
});

test('a delayed terminal delta updates the verified history entry and removal retires only that lifetime', () => {
  const h = composerHarness();
  h.admit('s', 'new', 20);
  h.reply({ upserts: [userJob()] });
  const entry = h.ctx.histPending.j;
  assert.equal(h.rows('/verified')[0].exit, undefined);
  h.apply({ upserts: [] });
  assert.equal(h.ctx.histPending.j, entry);
  h.apply({ upserts: [userJob('new', 20, { state: 'exited', ended_at: 30, exit_code: 9 })] });
  assert.equal(h.rows('/verified')[0].exit, 9);
  assert.equal(h.ctx.histPending.j, undefined);

  h.admit('next', 'new', 40);
  const fresh = h.ctx.histPending.j;
  h.apply({ removed: ['j'] });
  assert.equal(h.ctx.histPending.j, fresh, 'new unverified admission survives retirement of the old row');
});

for (const cardStart of [undefined, 0, 20]) {
  for (const rowStart of [undefined, 0]) {
    test('legacy admission remains compatible: card start=' + cardStart + ', row start=' + rowStart, () => {
      const h = composerHarness();
      h.apply({ upserts: [userJob('new', rowStart, { started_at: rowStart, state: 'exited', exit_code: 0 })] });
      h.admit('s', 'new', cardStart);
      assert.equal(h.rows('/verified')[0].exit, 0);
      assert.equal(h.requests.length, 0);
    });
  }
}

test('legacy no-start cards still wait for conflicting known command and then verify a later row', () => {
  const h = composerHarness();
  h.apply({ upserts: [userJob('old', 0, { started_at: undefined, state: 'exited', exit_code: 17, cwd: '/old' })] });
  h.admit('s', 'new');
  assert.deepEqual(h.rows('/old'), []);
  h.reply({ removed: ['j'], upserts: [userJob('new', 0, { started_at: undefined, state: 'exited', exit_code: 0 })] });
  assert.equal(h.rows('/verified')[0].exit, 0);
});

test('unverified mismatches exhaust their poll budget and stop scheduling', () => {
  const h = composerHarness();
  h.apply({ upserts: [userJob('old', 10)] });
  h.admit('s', 'new', 20);
  h.reply(null, 304);
  assert.equal(h.timers.size, 1);
  h.advance(30001);
  h.fire(h.ctx.histPending.j.timer);
  h.reply(null, 304);
  assert.equal(h.ctx.histPending.j, undefined);
  assert.equal(h.timers.size, 0);
});

test('a completed matching card is admitted and recorded only once', () => {
  const h = composerHarness();
  h.apply({ upserts: [userJob('new', 20, { state: 'exited', exit_code: 0 })] });
  const { sub, card } = h.admit('s', 'new', 20);
  const recorded = h.rows('/verified')[0];
  h.ctx.cexecHandleCard(sub, card);
  assert.equal(h.events.length, 1);
  assert.equal(h.rows('/verified')[0], recorded);
  assert.equal(h.requests.length, 0);
});

for (const mode of ['reset', 'legacy']) {
  test(mode + ': full replacement preserves the newer admission over an older verified pending entry', () => {
    const h = composerHarness();
    if (mode === 'legacy') h.ctx.xoModel.applyList(h.ctx.xoModel.issueList(), 404);
    const old = userJob('old', 10, { cwd: '/old' });
    h.apply(mode === 'legacy' ? { jobs: [old] } : { upserts: [old] });
    h.admit('old', 'old', 10);
    const prior = h.ctx.histPending.j;
    assert.equal(prior.verifiedTag, '/old');
    h.admit('new', 'new', 20);
    const fresh = h.ctx.histPending.j;
    assert.equal(prior.cancelled, true);
    assert.equal(fresh.verifiedTag, '');
    const next = userJob('new', 20, { state: 'exited', ended_at: 30, exit_code: 0 });
    h.reply(mode === 'legacy' ? { jobs: [next] } : { reset: true, upserts: [next] });
    assert.equal(h.ctx.histPending.j, undefined);
    assert.equal(h.rows('/old')[0].exit, undefined);
    assert.equal(h.rows('/verified')[0].cmd, 'new');
    assert.equal(h.rows('/verified')[0].exit, 0);
    assert.equal(h.timers.size, 0);
  });
}
