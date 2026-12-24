const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { createHarness } = require('./convo-scroll-harness.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const source = file => fs.readFileSync(path.join(__dirname, '../assets', file), 'utf8');
function fn(file, name) {
  const src = file === 'dashboard-conv-navigation.js' ? readAssetSource('wsdashboard', file) : source(file);
  const match = src.match(new RegExp('^  function ' + name + '\\([^\\n]*\\{[\\s\\S]*?^  \\}', 'm'));
  assert.ok(match, name);
  return match[0];
}
const microtasks = () => new Promise(resolve => setImmediate(resolve));
function swapWorld(channel = true) {
  const events = [], tasks = [], spans = [], frames = new Map();
  let clock = 0, epoch = 1, frameId = 0;
  const c = {
    swapGen: 1, swapBoot: false, SWAP_ROOT: [], root: {}, doc: {},
    sessionCurrent: () => { const e = epoch; return () => epoch === e; },
    performance: { now: () => clock },
    streamInputSeedFragment(){}, bindSession() { events.push('fragment'); },
    bootSession() { assert.equal(c.swapBoot, true); events.push('boot'); },
    sessionBootHooks: [],
    sessionRun(hooks) { for (const hook of hooks) { try { hook(); } catch (_) {} } },
    requestAnimationFrame(f) { frames.set(++frameId, f); return frameId; },
    cancelAnimationFrame(id) { frames.delete(id); },
    connect() { events.push('connect'); },
    wbHistory: { sweep() { events.push('sweep'); } },
    setTimeout(f) { tasks.push(f); return tasks.length; },
    clearTimeout() {},
    WsJank: { crumb() {}, begin(kind, op) { return { op }; }, end(tok, meta) { spans.push({ op: tok.op, ...meta }); } },
  };
  c.window = c;
  if (channel) c.MessageChannel = class {
    constructor() {
      this.port1 = { close() {} };
      this.port2 = { close() {}, postMessage: () => tasks.push(() => this.port1.onmessage()) };
    }
  };
  vm.createContext(c);
  vm.runInContext(source('../../wswhiteboard/assets/layout-phase.js'), c);
  const flush = c.wsLayoutFlush;
  c.wsLayoutFlush = () => { events.push('layout'); flush(); };
  for (const name of ['swapStepBegin', 'swapStep', 'applySwapContent', 'applySwap']) vm.runInContext(fn('dashboard-session-swap.js', name), c);
  const hook = (name, extra) => () => {
    assert.equal(c.swapBoot, true); events.push(name); clock += 4;
    if (extra) extra();
  };
  const turn = async () => { assert.ok(tasks.length); tasks.shift()(); await microtasks(); };
  const drain = async () => { while (tasks.length) await turn(); };
  const tick = () => { const due = [...frames.values()]; frames.clear(); due.forEach(f=>f()); };
  return { c, events, tasks, spans, frames, tick, hook, turn, drain, invalidate() { epoch++; } };
}

test('swap holds actual scheduler frames between boot tasks and resumes follow-up work', async () => {
  const w=swapWorld(), {c}=w, jobs=[];
  c.bootSession=()=>c.wsReadPhase(()=>{
    jobs.push('read'); c.wsWritePhase(()=>{
      jobs.push('write'); c.wsReadPhase(()=>jobs.push('next-read'));
    });
  });
  c.sessionBootHooks=[w.hook('one'),w.hook('two'),w.hook('three')];
  const pending=c.applySwap({boot:{}});
  while (w.tasks.length) {
    assert.equal(w.frames.size,0,'no automatic layout frame during yielded boot');
    w.tick();
    assert.deepEqual(jobs,[]);
    await w.turn();
  }
  assert.equal(await pending,true);
  assert.deepEqual(jobs,['read','write'],'postBoot explicitly flushes the held work');
  assert.equal(w.frames.size,1,'work queued by writes resumes on the next frame');
  w.tick(); assert.deepEqual(jobs,['read','write','next-read']);
});

for (const failure of ['cancel','boot-error','post-error']) test('swap releases scheduler hold on '+failure, async () => {
  const w=swapWorld(),{c}=w; let ran=0;
  c.wsReadPhase(()=>ran++);
  if (failure==='boot-error') {
    c.bootSession=()=>{throw Error('boot failed');};
    assert.throws(()=>c.applySwap({boot:{}}),/boot failed/);
  } else {
    if (failure==='post-error') c.wbHistory.sweep=()=>{throw Error('post failed');};
    const pending=c.applySwap({boot:{}});
    const result=failure==='post-error' ? assert.rejects(pending,/post failed/) : pending;
    if (failure==='cancel') w.invalidate();
    await w.drain(); await result;
  }
  assert.equal(ran,0);
  assert.equal(w.frames.size,1,'released scheduler reacquires a frame');
  w.tick(); assert.equal(ran,1);
});

for (const channel of [true, false]) test('swap preserves hook registration order and connects after yielded boot and layout: channel=' + channel, async () => {
  const w = swapWorld(channel), { c, events } = w;
  c.sessionBootHooks = [w.hook('one'), w.hook('throw', () => { throw Error('hook'); }), w.hook('three'), w.hook('four'), w.hook('five')];
  const pending = c.applySwap({ boot: {} }, () => events.push('resync'));
  assert.deepEqual(events, ['fragment', 'boot'], 'fragment and identity boot are atomic');
  assert.equal(c.swapBoot, false, 'swap mode never leaks across tasks');
  await w.turn();
  assert.deepEqual(events, ['fragment', 'boot', 'one', 'throw']);
  assert.equal(c.swapBoot, false);
  await w.drain();
  assert.equal(await pending, true);
  assert.deepEqual(events, ['fragment', 'boot', 'one', 'throw', 'three', 'four', 'five', 'sweep', 'resync', 'layout', 'connect']);
  assert.deepEqual(w.spans.filter(s => s.op === 'boot-hooks').map(s => [s.count, s.slice, s.remaining, s.cancelled]), [[2, 0, 3, false], [2, 1, 1, false], [1, 2, 0, false]]);
  for (const op of ['fragmentWrites', 'bootSession', 'post-swap', 'wsLayoutFlush']) assert.ok(w.spans.some(s => s.op === op), op);
});

for (const invalidation of ['generation-between', 'live-between', 'generation-inside']) test('stale boot work is discarded: ' + invalidation, async () => {
  const w = swapWorld(), { c } = w;
  c.sessionBootHooks = [w.hook('one', invalidation === 'generation-inside' ? () => c.swapGen++ : null), w.hook('two'), w.hook('three')];
  const pending = c.applySwap({ boot: {} });
  if (invalidation === 'generation-between') c.swapGen++;
  if (invalidation === 'live-between') w.invalidate();
  await w.drain();
  assert.equal(await pending, false);
  assert.deepEqual(w.events, invalidation === 'generation-inside' ? ['fragment', 'boot', 'one'] : ['fragment', 'boot']);
  assert.equal(c.swapBoot, false);
  assert.equal(w.spans.find(s => s.op === 'boot-hooks').cancelled, true);
});

test('swapped success waits for the async boot promise and stale completion cannot unlock a newer swap', async () => {
  for (const stale of [false, true]) {
    const w = swapWorld(), { c } = w, messages = [];
    let complete;
    Object.assign(c, {
      swapGen: 0, swapping: false, swapReset: false, rid: 'old',
      root: { getAttribute: () => 'live' },
      WsShell: { src: m => m.path }, history: { replaceState() {} },
      swapCapable: () => true, resetSession() {}, saveDraft: () => null,
      fetch: async () => ({ ok: true, json: async () => ({ v: 1, kind: 'live', boot: { rid: 'next' } }) }),
      shPost: (type, msg) => messages.push({ type, ...msg }), sessionAfterPaint: f => f(), swapShown() { w.events.push('shown'); },
      applySwap: () => new Promise(resolve => { complete = resolve; }),
    });
    vm.runInContext(fn('dashboard-session-swap.js', 'swapSession'), c);
    c.swapSession({ rid: 'next', path: '/s/next' });
    await microtasks();
    assert.equal(typeof complete, 'function');
    assert.equal(c.swapping, true);
    assert.equal(messages.length, 0);
    if (stale) c.swapGen++;
    complete(true); await microtasks();
    assert.equal(c.swapping, stale);
    assert.deepEqual(messages, stale ? [] : [{ type: 'swapped', ok: true, rid: 'next' }]);
  }
});

function historyWorld() {
  const h = createHarness({ rows: 20, atBottom: false });
  h.wheel(450); h.frames(2);
  const c = h.context, tasks = [], spans = [], calls = [];
  let epoch = 0;
  Object.assign(c, {
    convo: h.convo, histBefore: null, histEnd: false, histBusy: false, histEpoch: 0, histPromise: null, rid: 'session',
    firstEntryEl: box => box.children[0], frag: html => html,
    mergeEntries() { calls.push('merge'); return [h.addRow('older', 100, 0)]; },
    sweepOutImgs() {}, emitAuditEvent() {}, wsReadPhase() {},
    fetch: async () => ({ ok: true, json: async () => ({ html: 'older', end: true }) }),
    sessionCurrent: () => { const e = epoch; return () => e === epoch; },
    setTimeout: f => { tasks.push(f); return tasks.length; },
    mermaid() { calls.push('mermaid'); h.setH('older', 180); },
    math() { calls.push('math'); h.setH('older', 250); },
    WsJank: { crumb() {}, begin(kind, op) { return { op }; }, end(tok, meta) { spans.push({ op: tok.op, ...meta }); } },
  });
  c.window.fetch = c.fetch;
  vm.runInContext(fn('dashboard-conv-navigation.js', 'fetchHistoryPage'), c);
  return { h, c, tasks, spans, calls, invalidate() { epoch++; } };
}
test('history merge runs immediately; diagram and math passes yield and retain the current reading anchor', async () => {
  const w = historyWorld(), { h, c } = w;
  const key = h.viewportKey(), offset = h.topOf(key);
  await c.fetchHistoryPage({ force: true, skipNearTop: true });
  assert.deepEqual(w.calls, ['merge']);
  assert.equal(h.topOf(key), offset, 'prepend retains anchor');
  // A user scroll between merge and enhancement becomes the new anchor.
  h.wheel(100); h.frames(2);
  const reader = h.viewportKey(), currentOffset = h.topOf(reader);
  w.tasks.shift()();
  assert.deepEqual(w.calls, ['merge', 'mermaid']);
  assert.equal(h.topOf(reader), currentOffset, 'diagram height above viewport is compensated');
  w.tasks.shift()();
  assert.equal(h.topOf(reader), currentOffset, 'math height above viewport is compensated');
  assert.deepEqual(w.spans.map(s => s.op), ['conv-history:merge', 'conv-history:mermaid', 'conv-history:math']);
  assert.ok(w.spans.slice(1).every(s => s.deferred && !s.cancelled && s.count === 1));
});
for (const owner of ['history', 'session', 'detached']) test('history enhancements discard stale yields: ' + owner, async () => {
  const w = historyWorld();
  await w.c.fetchHistoryPage({ force: true, skipNearTop: true });
  if (owner === 'history') w.c.histEpoch++;
  if (owner === 'session') w.invalidate();
  if (owner === 'detached') w.h.entries.parentNode = null;
  w.tasks.splice(0).forEach(f => f());
  assert.deepEqual(w.calls, ['merge']);
  assert.ok(w.spans.slice(1).every(s => s.cancelled));
});

for (const boundary of ['post-swap', 'layout']) test('a newer swap cancels deferred ' + boundary + ' before connection', async () => {
  const w = swapWorld();
  const pending = w.c.applySwap({ boot: {} });
  await w.turn(); // empty hook slice schedules post-boot
  if (boundary === 'layout') await w.turn();
  w.c.swapGen++;
  await w.drain();
  assert.equal(await pending, false);
  assert.equal(w.events.includes('connect'), false);
  assert.ok(w.spans.some(s => s.op === (boundary === 'layout' ? 'wsLayoutFlush' : boundary) && s.cancelled));
});
test('an async boot failure posts failure once and uses the existing cold fallback', async () => {
  const w = swapWorld(), c = w.c, messages = [], navigations = [];
  Object.assign(c, {
    swapping: false, swapReset: false, rid: 'old', root: { getAttribute: () => 'live' },
    WsShell: { src: m => m.path }, history: { replaceState() {} }, swapCapable: () => true,
    resetSession() {}, saveDraft: () => null,
    fetch: async () => ({ ok: true, json: async () => ({ v: 1, kind: 'live', boot: { rid: 'next' } }) }),
    shPost: (type, msg) => messages.push({ type, ...msg }),
    applySwap: () => Promise.reject(Error('layout')),
    prepareCancelLeave: () => Promise.resolve(),
    location: { replace: src => navigations.push(src) },
  });
  vm.runInContext(fn('dashboard-session-swap.js', 'swapSession'), c);
  c.swapSession({ rid: 'next', path: '/s/next' }); await microtasks();
  assert.deepEqual(messages, [{ type: 'swapped', ok: false, rid: 'next', reason: 'layout' }]);
  assert.deepEqual(navigations, ['/s/next']);
  assert.equal(c.swapping, false);
});

test('applySwapContent yields deferred bootSession steps in 6 ms slices and cancels on superseding swap', async () => {
  const w = swapWorld(true), { c, events } = w;
  c.bootSession = function (opt) {
    assert.equal(c.swapBoot, true);
    events.push('boot:critical');
    if (opt && Array.isArray(opt.deferred)) {
      opt.deferred.push(
        { op: 'bootBoard', fn: w.hook('boot:board') },
        { op: 'bootComposer', fn: w.hook('boot:composer') },
        { op: 'bootFormat', fn: w.hook('boot:format') },
        { op: 'bootScroll', fn: w.hook('boot:scroll') }
      );
    }
  };
  c.sessionBootHooks = [w.hook('hook:one')];
  const pending = c.applySwap({ boot: {} }, () => events.push('resync'));
  assert.deepEqual(events, ['fragment', 'boot:critical'], 'only fragment writes and critical boot run in the first task');
  assert.equal(c.swapBoot, false);
  await w.turn();
  assert.deepEqual(events, ['fragment', 'boot:critical', 'boot:board', 'boot:composer'], 'two 4 ms deferred boot steps exhaust one 6 ms slice');
  assert.equal(c.swapBoot, false);
  await w.drain();
  assert.equal(await pending, true);
  assert.deepEqual(events, ['fragment', 'boot:critical', 'boot:board', 'boot:composer', 'boot:format', 'boot:scroll', 'hook:one', 'sweep', 'resync', 'layout', 'connect']);
  assert.deepEqual(w.spans.filter(s => s.op === 'boot-steps').map(s => [s.count, s.slice, s.remaining, s.cancelled]), [[2, 0, 2, false], [2, 1, 0, false]]);

  // Superseding swap cancels remaining deferred boot steps and marks boot-hooks cancelled.
  const w2 = swapWorld(true), c2 = w2.c;
  c2.bootSession = function (opt) {
    w2.events.push('boot:critical');
    if (opt && Array.isArray(opt.deferred)) {
      opt.deferred.push(
        { op: 'bootBoard', fn: w2.hook('boot:board') },
        { op: 'bootComposer', fn: w2.hook('boot:composer') },
        { op: 'bootFormat', fn: w2.hook('boot:format') }
      );
    }
  };
  c2.sessionBootHooks = [w2.hook('hook:one')];
  const pending2 = c2.applySwap({ boot: {} });
  await w2.turn();
  c2.swapGen++;
  await w2.drain();
  assert.equal(await pending2, false);
  assert.deepEqual(w2.events, ['fragment', 'boot:critical', 'boot:board', 'boot:composer']);
  assert.ok(w2.spans.some(s => s.op === 'boot-steps' && s.cancelled));
  assert.ok(w2.spans.some(s => s.op === 'boot-hooks' && s.cancelled));
});


test('observer card hits prioritize the budgeted queue and only an explicit target opens synchronously', () => {
  const source = fs.readFileSync(path.join(__dirname, '../assets/cards-mount.js'), 'utf8');
  const frames = [], opened = [];
  let now = 0, observer;
  const c = { opt: {}, mountEpoch: 1, CARD_SLICE_MS: 6,
    cardNow: () => now, requestAnimationFrame: fn => frames.push(fn),
    viewRestoreCard() {}, unitOf: el => el.card,
    IntersectionObserver: function(cb) { observer = cb; this.observe = () => {}; this.unobserve = () => {}; }
  };
  vm.createContext(c);
  vm.runInContext(source.slice(source.indexOf('  var deferredCardQueue'), source.indexOf('  function add(')), c);
  const cards = Array.from({length: 10}, (_, id) => {
    const card = {id, _deferredOpen:true, k:{open() { opened.push(id); now += 4; }}, paint(){}};
    card.el = {card, removeAttribute(){}}; return card;
  });
  c.deferredCardQueue = cards.slice();
  cards.forEach(c.observeDeferredCard);
  observer(cards.slice(5).map(card => ({isIntersecting:true, target:card.el})));
  assert.deepEqual(opened, [], 'observer never constructs cards synchronously');
  frames.shift()();
  assert.deepEqual(opened, [5, 6], 'visible hits lead and stop after the 6 ms slice');
  c.finishInteractionTarget({closest: sel => sel === '.bcard[data-card]' ? cards[9].el : null});
  assert.deepEqual(opened, [5, 6, 9], 'explicit interaction completes its own target');
  c.mountEpoch++;
  frames.shift()();
  assert.deepEqual(opened, [5, 6, 9], 'new generation abandons queued cards');
});
