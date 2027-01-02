// Viewport-first board stubs (dashboard-board-stub.js): the framed page's far
// topics arrive as stubs whose bodies one batched fetch fills, mounting
// through the board's virtualization; production sources only.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const { makeEl, fullTopic, stubTopic, flush, world } = require('./board-stub-harness.cjs');

const names = Array.from({ length: 10 }, (_, i) => `t${i}`);
const stub = n => n.hasAttribute('data-wb-stub');
const collapsed = n => n.hasAttribute('data-wb-virtual');
const body = n => n.children.length > 1;

test('the idle fill installs every stub body in one request: near stubs mount, far ones hydrate at once on scroll-near', async () => {
  const w = world(names, 4);
  // Loading the page schedules the fill; its timer runs at idle.
  assert.equal(w.calls.timers.length, 1);
  w.markNear(1); // t0..t3 near: no stub near
  assert.equal(w.calls.fetches.length, 0, 'no stub near: nothing fetched before idle');
  w.runTimers();
  assert.equal(w.calls.fetches.length, 1);
  assert.deepEqual(new URL(w.calls.fetches[0], 'http://x').searchParams.getAll('name'), names.slice(4));
  assert.ok(w.calls.fetches[0].startsWith('/s/sess/board/topics?'));
  await flush();
  for (const n of w.nodes.slice(4)) {
    assert.equal(stub(n), false, 'filled stub loses data-wb-stub');
    assert.equal(collapsed(n), true, 'far filled stub stays a collapsed card');
    assert.equal(w.ctx.WsBoardVirtual.hasStashed(n.getAttribute('data-topic')), true, 'its body waits as the stashed body');
    const k = n.getAttribute('data-topic');
    assert.equal(stub(w.ctx.boardRendered.topics[k]), false, 'canonical input takes the full topic');
    assert.equal(w.ctx.boardRendered.topics[k].children.length, 2);
    assert.equal(stub(w.ctx.boardLatest.html.topics[k]), false);
  }
  assert.equal(w.calls.timers.length, 0, 'no stub left: no further fill');
  // Scrolling near a filled stub mounts its body synchronously: no fetch,
  // no frame between the head and the body (zero visual jump).
  w.markNear(8);
  assert.equal(collapsed(w.nodes[8]), false);
  assert.equal(body(w.nodes[8]), true);
  assert.equal(w.nodes[8].children[1].getAttribute('data-rev'), 'v1');
  assert.equal(w.calls.fetches.length, 1);
});

test('a stub wanted before the fill (scrolled near) fetches at once, shares one request, and mounts on arrival', async () => {
  const w = world(names, 3);
  w.markNear(2); // t3, t4 near and still stubs
  assert.equal(w.calls.fetches.length, 1, 'near stubs fetch at once');
  assert.equal(w.ctx.virtualHydrate(w.nodes[3]), false, 'a stub without its body stays collapsed');
  w.runTimers(); // the idle fill shares the request in flight
  assert.equal(w.calls.fetches.length, 1);
  assert.equal(stub(w.nodes[3]) && collapsed(w.nodes[3]) && !body(w.nodes[3]), true, 'stub keeps its head until the body arrives');
  await flush();
  for (const i of [3, 4]) {
    assert.equal(stub(w.nodes[i]), false);
    assert.equal(collapsed(w.nodes[i]), false, 'wanted stub mounts on arrival');
    assert.equal(body(w.nodes[i]), true);
  }
  assert.ok(w.calls.mounted.includes('t3') && w.calls.mounted.includes('t4'));
  assert.equal(collapsed(w.nodes[9]) && !stub(w.nodes[9]), true, 'far stub filled, still collapsed');
});

test('a failed fill retries with backoff and keeps the stubs intact', async () => {
  const w = world(names, 8, { failures: 1 });
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 1);
  assert.equal(stub(w.nodes[8]), true);
  assert.equal(w.calls.timers.length, 1);
  assert.equal(w.calls.timers[0].ms, 2000);
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 2);
  assert.equal(stub(w.nodes[8]) || stub(w.nodes[9]), false);
});

test('after four failures in a row the fill stops (an older daemon 404s) until the stream opens again', async () => {
  const opts = { failures: 99 };
  const w = world(names, 8, opts);
  for (let i = 0; i < 4; i++) { w.runTimers(); await flush(); }
  assert.equal(w.calls.fetches.length, 4);
  assert.equal(w.calls.timers.length, 0, 'the fourth failure schedules no retry');
  assert.equal(await w.ctx.boardStubLoadAll(), 0);
  w.ctx.virtualHydrate(w.nodes[9]); // a wanted stub asks again
  await flush();
  assert.equal(w.calls.fetches.length, 4, 'a stopped fill sends nothing, wanted or not');
  assert.equal(stub(w.nodes[9]), true);
  // A drop is no reopen; the stream's reopen resets the count and refills.
  w.ctx.connected(false);
  assert.equal(w.calls.timers.length, 0);
  opts.failures = 0;
  w.ctx.connected(true);
  assert.deepEqual(w.calls.connected, [false, true], 'the stream\'s own connected still runs');
  assert.equal(w.calls.timers.length, 1, 'the reopen schedules the fill');
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 5);
  assert.equal(stub(w.nodes[8]) || stub(w.nodes[9]), false);
  // A reopen with nothing stopped schedules nothing.
  w.ctx.connected(true);
  assert.equal(w.calls.timers.length, 0);
});

test('an answer from a newer render than the stub is left for the stream; a matching one fills', async () => {
  const w = world(names, 8, { server: { t9: 'v2' } });
  w.runTimers();
  await flush();
  assert.equal(stub(w.nodes[8]), false, 'the matching answer fills');
  assert.equal(stub(w.nodes[9]), true, 'the t9 answer (v2) does not match the stub (v1)');
  assert.equal(w.ctx.WsBoardVirtual.hasStashed('t9'), false);
  assert.equal(w.ctx.boardRendered.topics.t9.hasAttribute('data-wb-stub'), true, 'the canonical input keeps the stub');
  assert.equal(w.calls.timers.length, 0, 'a mismatch does not schedule a refill');
  assert.equal(w.calls.fetches.length, 1);
  // The stream then brings v2: it lands on the stub as any collapsed card update.
  assert.equal(w.ctx.virtualStashUpdate(w.nodes[9], fullTopic('t9', 'v2')), true);
  assert.equal(stub(w.nodes[9]), false);
  assert.equal(w.nodes[9].getAttribute('data-th'), 'v2');
});

test('a stub the board placed outside its region (docked) fills in place, its node kept', async () => {
  const w = world(names, 10, { docked: ['d0'] });
  const wrapped = [];
  w.ctx.WsCards.wrap = n => wrapped.push(n.getAttribute('data-topic'));
  const sec = w.docked[0];
  assert.equal(w.ctx.virtualFindTopic('d0'), null, 'the board region does not hold it');
  w.runTimers();
  await flush();
  assert.deepEqual(new URL(w.calls.fetches[0], 'http://x').searchParams.getAll('name'), ['d0']);
  assert.equal(w.docked[0], sec);
  assert.equal(sec.parentNode.id, 'dock', 'the gallery keeps the same node');
  assert.equal(stub(sec) || collapsed(sec), false, 'the docked stub is a whole card');
  assert.equal(body(sec), true);
  assert.equal(sec.children[1].getAttribute('data-rev'), 'v1');
  assert.deepEqual(wrapped, ['d0'], 'wrapped as morphBoard wraps a docked topic');
  assert.ok(w.calls.mounted.includes('d0'), 'its frames mount');
  assert.equal(w.ctx.WsBoardVirtual.hasStashed('d0'), false, 'the virtualization leaves a docked card alone');
  assert.equal(w.calls.timers.length, 0);
});

test('a stream update to a stub is never dropped: far stubs stash it, and the fill never overwrites it', async () => {
  const w = world(names, 4, { server: { t9: 'v1' } });
  w.markNear(0);
  // The stream brings t9 v2 before the fill: morphBoard stashes it on the far
  // collapsed card, which stops being a stub.
  assert.equal(w.ctx.virtualStashUpdate(w.nodes[9], fullTopic('t9', 'v2')), true);
  assert.equal(stub(w.nodes[9]), false, 'the stashed update strips data-wb-stub');
  assert.equal(w.nodes[9].getAttribute('data-th'), 'v2');
  // A near stub is not stashed: morphBoard replaces it with the full topic.
  w.markNear(5);
  const near = w.nodes[4];
  assert.equal(w.ctx.virtualStashUpdate(near, fullTopic('t4', 'v2')), false);
  w.runTimers();
  await flush();
  assert.ok(!new URL(w.calls.fetches[0], 'http://x').searchParams.getAll('name').includes('t9'), 'a stashed update is no stub to fill');
  w.markNear(9);
  assert.equal(w.nodes[9].children[1].getAttribute('data-rev'), 'v2', 'the stream revision mounts, not the fill');
  // An answer naming a topic that is no longer a stub is ignored.
  assert.equal(w.ctx.boardStubInstall([{ name: 't9', hash: 'v1', html: '<x>' }]), 0);
});

test('ordinary jumps still share the bounded stub fill', async () => {
  const w = world(names, 6);
  assert.equal(w.ctx.WsBoardVirtual.searchRoots('t7').length, 0, 'a stub has no body to search');
  const wait = w.ctx.boardStubWait();
  assert.ok(wait && typeof wait.then === 'function');
  const searched = w.ctx.boardStubWait();
  assert.equal(w.calls.fetches.length, 1, 'search and jump share one fill');
  assert.equal(await searched, 4);
  assert.equal(await wait, 4);
  assert.equal(w.ctx.WsBoardVirtual.searchRoots('t7').length, 1, 'filled stub body is a search root');
  assert.equal(w.ctx.boardStubWait(), null, 'no stub left: jumps do not wait');
  assert.equal(w.ctx.boardStubWait(), null);
  // An id inside a filled far stub's body hydrates it for a jump.
  assert.equal(w.ctx.virtualHydrateForTarget('item-t9'), true);
  assert.equal(collapsed(w.nodes[9]), false);
});

// boardJump (dashboard-frames.js) against stubs: production function only.
function func(source, name, indent = '  ') {
  const found = source.match(new RegExp('\\n' + indent + 'function ' + name + '\\([\\s\\S]*?\\n' + indent + '\\}\\n'));
  assert.ok(found, 'missing production function ' + name);
  return found[0];
}

test('boardJump to a target inside a stub body waits for the fill, then jumps', async () => {
  const nodes = {}, events = [];
  let resolveFill;
  const target = id => ({ id, tagName: 'DIV', classList: { contains: () => false }, hasAttribute: () => false, closest: () => null, scrollIntoView() { events.push('scroll:' + id); } });
  const context = vm.createContext({
    BoardViewport: { beginUpdate() { return {}; }, commitUpdate() {} },
    window: {}, doc: { body: { classList: { contains: () => false } } }, grid: null, tkApi: null,
    $: id => nodes[id] || null, boardBoxes: () => [], inBoard: n => !!n && Object.values(nodes).includes(n),
    virtualHydrateForTarget: id => { events.push('hydrate:' + id); return false; },
    boardStubWait: () => (Object.keys(nodes).length ? null : new Promise(r => { resolveFill = r; })),
  });
  vm.runInContext(func(readAssetSource('wsdashboard', 'dashboard.js'), 'cancelBoardJump') + func(readAssetSource('wsdashboard', 'dashboard.js'), 'boardJump'), context);
  assert.equal(context.boardJump('item-44'), true, 'the jump is handled while the stubs fill');
  assert.deepEqual(events.filter(e => e.startsWith('scroll')), []);
  nodes['item-44'] = target('item-44');
  resolveFill(3);
  await flush();
  assert.ok(events.includes('scroll:item-44'), 'jumps once the stub bodies arrive');
  assert.equal(events.filter(e => e === 'hydrate:item-44').length, 2, 'the second pass hydrates the filled stub');
  // Nothing filled: no second pass, no loop.
  delete nodes['item-44'];
  events.length = 0;
  assert.equal(context.boardJump('item-55'), true);
  resolveFill(0);
  await flush();
  assert.deepEqual(events, ['hydrate:item-55', 'hydrate:check-55']);
});

// --- paced install and anchor-first fetch order ------------------------------
const many = n => Array.from({ length: n }, (_, i) => `t${i}`);
const fetched = w => new URL(w.calls.fetches[w.calls.fetches.length - 1], 'http://x').searchParams.getAll('name');
const stubsLeft = w => w.nodes.filter(stub).length;
// revOf mounts sec's body (stashed or evicted) and reads its revision.
const revOf = (w, sec) => {
  w.ctx.virtualHydrate(sec, { immediate: true });
  return sec.children[1] && sec.children[1].getAttribute('data-rev');
};

test('stub fetches go nearest the saved anchor first, wanted and docked ahead', async () => {
  const store = { 'ws.dashboard.board-card./s/sess/': 't:t12' };
  const w = world(many(20), 0, { store, docked: ['d0'] });
  // Before the anchor restores, the saved key orders the fetch in bounded batches (<= 12).
  w.ctx.anchorKey = null;
  w.ctx.boardStubLoadAll();
  const got = fetched(w);
  assert.equal(got.length, 12, 'first batch stays within STUB_BATCH=12');
  assert.equal(got[0], 'd0', 'a docked stub goes ahead of the board');
  assert.deepEqual(got.slice(1, 6), ['t12', 't11', 't13', 't10', 't14']);
  await flush();
  w.runTimers();
  await flush();
  const got2 = fetched(w);
  assert.equal(got2.length, 9, 'remaining 9 stubs follow in the next bounded batch');
  assert.equal(new Set(got.concat(got2)).size, 21, 'both bounded batches cover every stub once');
  assert.deepEqual(got2.slice(-2), ['t2', 't1'], 'the farthest non-visible topics go last');
  // No anchor at all: board order from the first topic, as before.
  const w2 = world(many(12), 0);
  w2.ctx.anchorKey = null;
  w2.ctx.boardStubLoadAll();
  assert.deepEqual(fetched(w2), many(12));
  // A wanted stub goes first wherever it stands.
  const w3 = world(many(12), 0, { store: { 'ws.dashboard.board-card./s/sess/': 't:t2' } });
  w3.ctx.anchorKey = null;
  w3.ctx.stubSt().want.add('t9');
  w3.ctx.boardStubLoadAll();
  assert.deepEqual(fetched(w3).slice(0, 3), ['t9', 't2', 't1']);
});

test('a frame page with &anchor= keeps the anchor store key of its plain frame URL', () => {
  const w = world(many(4), 4, { search: '?frame=1&anchor=t2' });
  assert.equal(w.ctx.ANCHOR_STORE, 'ws.dashboard.board-card./s/sess/?frame=1');
  assert.equal(world(many(4), 4, { search: '?frame=1' }).ctx.ANCHOR_STORE, 'ws.dashboard.board-card./s/sess/?frame=1');
});

test('the paced install fills near stubs at once and the rest in budgeted slices, one per frame', async () => {
  const w = world(many(40), 4, { raf: true, parseMs: 2 });
  w.markNear(4); // t4..t6 near: wanted at once
  w.calls.frames.length = 0;
  const reconciles = () => w.ctx.virtualStats.fullReconciles;
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 1, 'first request fetches only a bounded viewport-first batch');
  assert.equal(fetched(w).length, 12, 'bounded batch avoids monolithic 36-topic fetch');
  assert.deepEqual(fetched(w).slice(0, 3), ['t4', 't5', 't6'], 'wanted stubs lead the request');
  const afterAnswer = stubsLeft(w);
  assert.equal(afterAnswer, 33, 'near stubs filled, rest queued or deferred to later batches');
  for (const n of w.nodes.slice(4, 7)) {
    assert.equal(stub(n), false, 'near body commits with the answer');
    assert.equal(collapsed(n), true, 'hydration waits for reconciliation');
  }
  w.runFrame();
  for (const n of w.nodes.slice(4, 7)) assert.equal(collapsed(n), false, 'near bodies hydrate in the yielded settle');
  assert.equal(stub(w.nodes[39]), true, 'the farthest stub waits for a later batch');
  assert.equal(w.calls.frames.length, 1, 'the queue drains on the next frame');
  const r0 = reconciles();
  const perSlice = [];
  while (w.calls.frames.length) {
    const before = stubsLeft(w);
    w.runFrame();
    perSlice.push(before - stubsLeft(w));
  }
  assert.ok(w.ctx.virtualStore.size <= 20, 'far bodies obey the LRU cap');
  assert.ok(perSlice.length >= 3, `the batch queue spans frames (${perSlice.join(',')})`);
  assert.ok(perSlice.every(n => n >= 0 && n <= 3), `each slice stays within the 6 ms budget at 2 ms a parse (${perSlice.join(',')})`);
  assert.ok(reconciles() - r0 <= 1, `far fills reconcile once at the end, not per slice (${reconciles() - r0})`);
  assert.equal(w.calls.parsed.length, 12, 'each body in the batch parsed once');
  // Drain the remaining 2 batches of 12.
  while (w.calls.timers.length || w.calls.frames.length) {
    w.runTimers();
    await flush();
    while (w.calls.frames.length) w.runFrame();
  }
  assert.equal(w.calls.fetches.length, 3, '36 stubs fetch across three bounded 12-topic batches');
  assert.equal(w.calls.parsed.length, 36, 'every stub parsed once across all batches');
  for (const n of w.nodes.slice(4)) assert.equal(w.ctx.WsBoardVirtual.hasStashed(n.getAttribute('data-topic')) || stub(n) || !collapsed(n), true);
});

test('a queued stub scrolled near or asked for installs at once without waiting for its slice', async () => {
  const w = world(many(40), 4, { raf: true, parseMs: 2 });
  w.markNear(1);
  w.runTimers();
  await flush();
  // t12 is in the first 12-stub batch (t4..t15) and waits in the paced queue.
  assert.equal(stub(w.nodes[12]), true, 't12 is queued');
  w.markNear(12); // the virtualization hydrates t10..t14: boardStubWant
  await flush();
  assert.equal(w.calls.fetches.length, 1, 'a queued body is never fetched again');
  assert.equal(stub(w.nodes[12]) || collapsed(w.nodes[12]), false, 'the wanted stub fills and mounts');
  assert.equal(body(w.nodes[12]), true);
  assert.ok(stubsLeft(w) > 0, 'the rest still waits for slices');
  // A jump drains the pending batch incrementally without blocking in one synchronous slice.
  const waiting = w.ctx.boardStubWait();
  assert.ok(waiting && typeof waiting.then === 'function');
  await flush();
  const filled = await waiting;
  assert.ok(filled > 0);
  assert.ok(w.ctx.virtualStore.size <= 20);
  w.runFrame(); // stale frame finds nothing left to do
});

test('selected queued stub mounts without draining unrelated queued bodies', async () => {
  const w = world(many(30), 4, { raf: true, parseMs: 2 });
  w.markNear(1); w.runTimers(); await flush();
  const before = stubsLeft(w);
  w.ctx.boardQ = s => w.board.querySelectorAll(s);
  const release = w.ctx.WsBoardVirtual.holdTarget('t9');
  const owner = await w.ctx.boardStubTarget('t9', {cancelled:false});
  assert.equal(owner, w.nodes[9]);
  assert.equal(stub(owner) || collapsed(owner), false);
  assert.ok(stubsLeft(w) >= before - 1, 'only selected queued body installs synchronously');
  release();
});

test('a stream update to a queued stub wins over its stale queued body', async () => {
  const w = world(many(40), 4, { raf: true, parseMs: 2 });
  w.markNear(1);
  w.runTimers();
  await flush();
  // t10..t12 are queued inside the first 12-stub batch (t4..t15).
  assert.equal(stub(w.nodes[10]) && stub(w.nodes[11]) && stub(w.nodes[12]), true);
  // t10: stashed by the stream (far collapsed card), t11: replaced whole,
  // t12: a newer stub head (data-th moved on).
  assert.equal(w.ctx.virtualStashUpdate(w.nodes[10], fullTopic('t10', 'v2')), true);
  const fresh = fullTopic('t11', 'v2');
  w.board.replaceChild(fresh, w.nodes[11]);
  w.nodes[12].setAttribute('data-th', 'v2');
  while (w.calls.frames.length) w.runFrame();
  assert.equal(w.ctx.WsBoardVirtual.hasStashed('t11'), false, 'no stale body stashed for the replaced topic');
  assert.equal(w.nodes[10].getAttribute('data-th'), 'v2', 'the stream revision wins even if its body is evicted');
  assert.equal(w.ctx.virtualEvictedMeta.get('t10')?.hash || revOf(w, w.nodes[10]), 'v2');
  assert.equal(revOf(w, fresh), 'v2', 'the replaced topic is left alone');
  assert.equal(stub(w.nodes[12]), true, 'a newer head waits for the stream');
  assert.ok(!w.calls.parsed.includes('t11') && !w.calls.parsed.includes('t12'), 'stale bodies are not even parsed');
  assert.equal(stub(w.nodes[13]), false, 'the others fill');
});

// --- shell frame src with the saved board anchor -----------------------------
test('the shell frame src carries the saved board anchor as &anchor=, and nothing without one', () => {
  const source = readAssetSource('wsdashboard', 'shell.js');
  const store = {};
  const memoMap = new Map();
  const context = vm.createContext({
    memos: {},
    encodeURIComponent,
    window: { sessionStorage: { getItem: k => (k in store ? store[k] : null) } },
  });
  vm.runInContext(func(source, 'src') + func(source, 'srcAnchor'), context);
  const f = { path: '/s/abc', hash: '#entry=e1', rid: 'abc' };
  const src = () => context.src(f, context.srcAnchor(f));
  assert.equal(src(), '/s/abc?frame=1#entry=e1', 'no saved anchor: no param');
  store['ws.dashboard.board-card./s/abc?frame=1'] = 't:topic one/&x';
  assert.equal(src(), '/s/abc?frame=1&anchor=topic%20one%2F%26x#entry=e1');
  store['ws.dashboard.board-card./s/abc?frame=1'] = 'c:card';
  assert.equal(src(), '/s/abc?frame=1#entry=e1', 'a non-topic card sends nothing');
  store['ws.dashboard.board-card./s/abc?frame=1'] = 't:';
  assert.equal(src(), '/s/abc?frame=1#entry=e1', 'an empty stem sends nothing');
  store['ws.dashboard.board-card./s/abc?frame=1'] = 't:bad\nline';
  assert.equal(src(), '/s/abc?frame=1#entry=e1', 'a control character sends nothing');
  delete store['ws.dashboard.board-card./s/abc?frame=1'];
  // The shell memo's key beside the offset stands in when storage has none.
  context.memos['ws.board-offset'] = { get: k => memoMap.get(k) };
  memoMap.set('/s/abc', 't:kept\n120');
  assert.equal(src(), '/s/abc?frame=1&anchor=kept#entry=e1');
  memoMap.set('/s/abc', 'garbage');
  assert.equal(src(), '/s/abc?frame=1#entry=e1');
  assert.equal(context.src({ path: '/', hash: '', rid: '' }, context.srcAnchor({ path: '/', hash: '', rid: '' })), '/?frame=1', 'the index takes no anchor');
  // shStart builds a new frame's src through it.
  const host = readAssetSource('wsdashboard', 'dashboard-shell-host.js');
  const els = [];
  const ctx2 = vm.createContext({
    window: { WsShell: { pagePath: () => '/s/abc', cacheLimit: 1, src: context.src, srcAnchor: context.srcAnchor } },
    rid: 'abc', location: { hash: '' }, shFrames: [], shOn: null, shWant: null, shIndex: 0, doc: { title: 't', createElement: () => { const el = {}; els.push(el); return el; } },
    shPush() {}, shHistoryIndex: () => 0, shCompanionTarget() {}, shDrop() {}, shAdd: (el, f) => ({ el, f }),
    $: () => ({ appendChild() {} }), shNative() {}, shRid() {}, shHead() {}, shLayout() {}, shScroll() {},
  });
  vm.runInContext(func(host, 'shStart'), ctx2);
  memoMap.set('/s/abc', 't:kept\n1');
  ctx2.shStart({ path: '/s/abc', hash: '', rid: 'abc' }, false);
  assert.equal(els[0].src, '/s/abc?frame=1&anchor=kept');
  memoMap.clear();
  ctx2.shStart({ path: '/s/abc', hash: '', rid: 'abc' }, false);
  assert.equal(els[1].src, '/s/abc?frame=1');
});

test('synchronous near install spills to the paced queue at the slice budget', async () => {
  const w = world(many(20), 4, { raf: true, parseMs: 4 });
  w.ctx.virtualIsNearNode = () => true;
  w.ctx.stubSettle = () => {}; // Isolate response admission from subsequent viewport requests.
  w.ctx.stubSt().want.add('t19');
  w.runTimers();
  await flush();
  assert.equal(w.calls.parsed.length, 2, 'two 4 ms parses exhaust the 6 ms budget');
  assert.equal(w.calls.parsed[0], 't19', 'wanted target parses first');
  assert.equal(w.ctx.stubSt().queue.length, 10);
});


test('Quick Look settles loading and aria-busy after terminal stub failure without rehydrating', async () => {
  const opts = { failures: 4 };
  const w = world(names, 8, opts), c = w.ctx, sec = w.nodes[9];
  const overview = readAssetSource('wsdashboard', 'overview.js');
  const extract = (start, end) => overview.slice(overview.indexOf('  function ' + start), overview.indexOf('  function ' + end));
  const stage = makeEl('div'), loadingEl = { hidden: true };
  sec.setAttribute('data-overview-live', '');
  w.ctx.$('bcol').scrollTop = 480;
  let hydrated = 0;
  c.preview = { node: sec, stage, loadingEl };
  c.on = true;
  c.o = { onPreview(node) { hydrated++; c.virtualHydrate(node); } };
  c.syncPlaceholder = () => {};
  vm.runInContext(extract('setPreviewLoading(', 'syncPreviewMark(') + extract('onStubFilled(', 'onPreviewRemoved('), c);
  c.WsOverview = { onStubFilled: c.onStubFilled };
  c.setPreviewLoading(true);
  c.o.onPreview(sec);
  for (let attempt = 1; attempt <= 4; attempt++) {
    w.runTimers();
    await flush();
    assert.equal(c.preview.loading, attempt < 4, 'loading tracks retry budget, attempt ' + attempt);
    assert.equal(loadingEl.hidden, attempt === 4);
    assert.equal(stage.getAttribute('aria-busy'), attempt < 4 ? 'true' : null);
  }
  assert.equal(w.calls.fetches.length, 4);
  assert.equal(c.stubSt().load, null);
  assert.equal(w.calls.timers.length, 0);
  assert.equal(hydrated, 1, 'terminal callback does not request hydration again');
  assert.equal(sec.hasAttribute('data-wb-stub'), true, 'failure retains the retryable stub');
  assert.equal(w.ctx.$('bcol').scrollTop, 480);
  // Switching away and back after exhaustion must also settle immediately.
  c.setPreviewLoading(true);
  c.o.onPreview(sec);
  assert.equal(c.preview.loading, false);
  assert.equal(stage.hasAttribute('aria-busy'), false);
  assert.equal(w.calls.fetches.length, 4);
  // A stream reopen permits successful loading and the ordinary fill callback.
  c.connected(true);
  c.setPreviewLoading(true);
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 5);
  assert.equal(sec.hasAttribute('data-wb-stub'), false);
  assert.equal(c.preview.loading, false);
  assert.equal(loadingEl.hidden, true);
  assert.equal(stage.hasAttribute('aria-busy'), false);
  assert.equal(hydrated, 3, 'successful fill still runs normal preview hydration');
  assert.equal(w.ctx.$('bcol').scrollTop, 480);
});


for (const reset of ['state', 'generation', 'both']) {
  for (const failures of [0, 3]) {
    test('stale stub rejection cannot retry or settle the next preview: ' + reset + ', failures=' + failures, async () => {
      const w = world(names, 8), c = w.ctx, pending = [];
      const overview = readAssetSource('wsdashboard', 'overview.js');
      const extract = (start, end) => overview.slice(overview.indexOf('  function ' + start), overview.indexOf('  function ' + end));
      c.fetch = () => new Promise((resolve, reject) => pending.push({ resolve, reject }));
      c.on = true;
      c.o = { onPreview() { assert.fail('terminal/stale failure must not rehydrate'); } };
      c.syncPlaceholder = () => {};
      vm.runInContext(extract('setPreviewLoading(', 'syncPreviewMark(') + extract('onStubFilled(', 'onPreviewRemoved('), c);
      c.WsOverview = { onStubFilled: c.onStubFilled };
      c.stubSt().fails = failures;
      w.runTimers();
      const old = c.stubSt(), oldLoad = old.load;
      assert.equal(pending.length, 1, 'session A request is gated');
      if (reset !== 'generation') c.stubState = undefined;
      if (reset !== 'state') {
        const gen = c.BoardViewport.generation();
        c.BoardViewport.generation = () => gen + 1;
      }
      // Session B can begin fetching while the old request still owns its promise.
      if (reset === 'generation') c.stubSession();
      const stage = makeEl('div'), loadingEl = { hidden: true };
      c.preview = { node: w.nodes[9], stage, loadingEl };
      c.setPreviewLoading(true);
      c.stubSt().fails = 3;
      const current = c.stubSt(), currentLoad = c.boardStubLoadAll();
      assert.equal(pending.length, 2, 'session B request is also gated');
      pending[0].reject(new Error('late rejection from A'));
      assert.equal(await oldLoad, 0);
      assert.equal(c.stubSt(), current);
      assert.equal(current.fails, 3, 'A cannot consume B retry budget');
      assert.equal(c.preview.loading, true, 'A cannot settle B preview');
      assert.equal(loadingEl.hidden, false);
      assert.equal(stage.getAttribute('aria-busy'), 'true');
      assert.equal(w.calls.timers.length, 0, 'A cannot schedule retries');
      // Generation-only reset reuses the state; the stale completion must not clear B's load.
      assert.equal(current.load, currentLoad);
      pending[1].reject(new Error('B terminal failure'));
      assert.equal(await currentLoad, 0);
      assert.equal(current.fails, 4);
      assert.equal(c.preview.loading, false);
      assert.equal(loadingEl.hidden, true);
      assert.equal(stage.hasAttribute('aria-busy'), false);
    });
  }
}

test('a scheduled stub retry cannot fetch after its session state was discarded', async () => {
  const w = world(names, 8, { failures: 1 });
  w.runTimers();
  await flush();
  assert.equal(w.calls.timers.length, 1, 'A has scheduled a retry');
  w.ctx.stubState = undefined;
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 1, 'A retry cannot start a fetch in B');
});

function recordStubSpans(w) {
  const spans = [];
  w.ctx.WsJank = { begin(kind, op) { return { op }; }, end(tok, meta) { spans.push({ op: tok.op, ...meta }); } };
  return spans;
}
test('fills yield before anchor reconciliation, then docked mounts yield in bounded slices', async () => {
  const w = world(many(10), 8, { raf: true, docked: ['d0', 'd1', 'd2', 'd3', 'd4'] });
  const c = w.ctx, spans = recordStubSpans(w), events = [];
  const col = c.$('bcol');
  col.scrollTop = 400;
  let mountHeight = 0;
  const anchorY = () => 1000 + (w.nodes.concat(w.docked).filter(n => !stub(n)).length - 8) * 20 + mountHeight;
  const anchorOffset = () => anchorY() - col.scrollTop;
  const before = anchorOffset(), tokens = [];
  let depth = 0, heldOffset;
  c.BoardScroll = {
    beginUpdate(reason) { if (!depth++) heldOffset = anchorOffset(); const token = { reason, offset: heldOffset }; tokens.push(token); events.push('begin:' + reason); return token; },
    commitUpdate(token) { if (!--depth) col.scrollTop = anchorY() - token.offset; events.push('commit:' + token.reason); },
  };
  c.virtualReconcile = opt => opt && opt.resumable ? (function* () { events.push('reconcile'); })() : events.push('reconcile');
  c.virtualHydrate = sec => { sec.removeAttribute('data-wb-virtual'); };
  c.mountFrames = sec => { events.push('mount:' + c.topicKey(sec)); mountHeight += 10; w.clock.t += 4; };
  c.virtualIsNearNode = () => true;
  w.runTimers(); await flush();
  assert.ok(spans.some(s => s.op === 'boardStubFill'));
  assert.equal(events.includes('reconcile'), false, 'JSON continuation does not settle geometry');
  assert.equal(events.some(e => e.startsWith('mount:')), false, 'JSON continuation does not mount docked frames');
  assert.equal(tokens[0].offset, before, 'capture precedes the DOM commits');
  w.runFrame();
  assert.equal(anchorOffset(), before, 'yielded settle restores the pre-write anchor');
  assert.ok(events.includes('reconcile'));
  assert.equal(events.some(e => e.startsWith('mount:')), false, 'docked mounting has its own yield');
  w.runFrame();
  assert.equal(events.filter(e => e.startsWith('mount:')).length, 2, 'two 4ms mounts exhaust one 6ms slice');
  assert.equal(anchorOffset(), before);
  while (w.calls.frames.length) { w.runFrame(); assert.equal(anchorOffset(), before, 'anchor survives every docked slice'); }
  const docks = spans.filter(s => s.op === 'boardStubDocked');
  assert.deepEqual(docks.map(s => [s.count, s.slice, s.remaining]), [[2, 0, 3], [2, 1, 1], [1, 2, 0]]);
  for (const op of ['boardStubInstall', 'boardStubFill', 'boardStubSettle', 'boardStubDocked']) assert.ok(spans.some(s => s.op === op), op);
  assert.ok(docks.every(s => s.generation === c.BoardViewport.generation() && !s.cancelled));
});
for (const boundary of ['settle', 'drain', 'docked']) test('stale generation discards yielded stub ' + boundary, async () => {
  const w = world(many(12), 4, { raf: true, docked: ['d0'] });
  const c = w.ctx, spans = recordStubSpans(w);
  c.virtualIsNearNode = () => boundary !== 'drain';
  w.runTimers(); await flush();
  if (boundary !== 'settle') w.runFrame();
  const parsed = w.calls.parsed.length, mounted = w.calls.mounted.length;
  const gen = c.BoardViewport.generation();
  c.BoardViewport.generation = () => gen + 1;
  while (w.calls.frames.length) w.runFrame();
  assert.equal(w.calls.parsed.length, parsed);
  assert.equal(w.calls.mounted.length, mounted);
  const op = boundary === 'settle' ? 'boardStubSettle' : boundary === 'drain' ? 'boardStubFill' : 'boardStubDocked';
  assert.ok(spans.some(s => s.op === op && s.cancelled), op + ' records cancellation');
  const old = c.stubSt();
  c.stubSession();
  assert.notEqual(c.stubSt(), old, 'a board-only generation reset discards the old queues');
});

test('yielded settle refreshes an anchor batch expired by the viewport frame boundary', async () => {
  const w = world(many(8), 4, { raf: true }), c = w.ctx;
  let epoch = 0, depth = 0, hydrations = 0;
  c.BoardScroll = {
    beginUpdate() { depth++; return { epoch }; },
    commitUpdate(token) { if (token.epoch === epoch) depth--; },
  };
  c.virtualIsNearNode = () => true;
  c.virtualHydrate = () => { assert.ok(depth > 0, 'hydration stays in one fresh synchronous batch'); hydrations++; };
  c.virtualReconcile = function* () { assert.ok(depth > 0); };
  w.runTimers(); await flush();
  assert.equal(depth, 1);
  epoch++; depth = 0; // The real viewport expires open batches before its next frame.
  w.runFrame();
  assert.equal(hydrations, 4);
  assert.equal(depth, 0, 'fresh batch closes even when the older token is inert');
});

test('evicted metadata survives the real topics fetch and install; idle loading skips evicted bodies', async () => {
  const w = world(names, 8);
  const meta = {hash:'v1', scrollTop:123, answers:{draft:'text'}, openDetails:[], frameH:{doc:'320px'}, history:[]};
  w.ctx.virtualEvictedMeta.set('t9', meta);
  await w.ctx.boardStubLoadAll();
  await flush();
  assert.equal(w.calls.fetches.some(url => new URL(url, 'http://x').searchParams.getAll('name').includes('t9')), false);
  let answers, heights;
  w.ctx.writeAnswers = (_, value) => { answers = value; };
  w.ctx.setFrameHeights = (_, value) => { heights = value; };
  w.ctx.virtualHydrate(w.nodes[9]);
  await flush();
  assert.equal(w.ctx.virtualEvictedMeta.has('t9'), false);
  assert.equal(w.nodes[9].scrollTop, 123);
  assert.deepEqual(answers, meta.answers);
  assert.deepEqual(heights, meta.frameH);
  assert.equal(stub(w.nodes[9]), false, 'far topic may collapse again after restoring');
});

for (const [destination, entryIds] of [[0,false], [64,false], [64,true], [999,false]]) test('chained jump searches distinct evicted batches: ' + destination + '/' + entryIds, async () => {
  const all = Array.from({length:65}, (_, i) => String(i));
  const w = world(all, 0, {entryIds}), c = w.ctx;
  for (const n of w.nodes) c.virtualEvictedMeta.set(c.topicKey(n), {hash:'v1'});
  let landed = null, fallback = 0;
  c.doc.body = {classList:{contains:() => false}};
  c.grid = null; c.tkApi = null;
  c.boardBoxes = () => [w.board];
  c.boardQ = () => [{disabled:false}];
  c.loadClosed = () => { fallback++; return null; };
  c.inBoard = n => !!n && w.board.contains(n);
  c.WsBoardScroll = null;
  c.WsCards.unfoldTopic = target => { landed = target.id; };
  c.wbHistory.loadTarget = (owner, id) => {
    const target = owner.querySelector('#' + id);
    if (target) target.scrollIntoView = () => { landed = id; };
    return target;
  };
  // Use the real jump, stub fetch, paced install, target hydration and LRU.
  const source = readAssetSource('wsdashboard', 'dashboard.js');
  vm.runInContext(func(source, 'cancelBoardJump') + func(source, 'boardJump'), c);
  const id = entryIds ? 'e' + (destination + 1) : 'item-' + destination;
  c.boardJump(id);
  await flush();
  assert.equal(landed, destination === 999 ? null : id);
  assert.equal(fallback, destination === 999 ? 1 : 0);
  const requested = w.calls.fetches.flatMap(url => new URL(url, 'http://x').searchParams.getAll('name'));
  assert.equal(new Set(requested).size, requested.length, 'no candidate fetched twice');
  assert.equal(requested.length, destination === 0 ? 12 : 65);
  assert.ok(c.virtualStore.size <= 20, 'reclaim after landing or exhaustion');
  assert.equal(c.boardJump.attempt.stubPending, 0);
});

function bridge(w) {
  const c = w.ctx, resets = [], hidden = [];
  c.boardQ = s => w.board.querySelectorAll(s);
  c.q = (s, root) => root ? root.querySelectorAll(s) : [];
  c.framed = false; c.root = w.board;
  c.onSessionReset = fn => resets.push(fn);
  c.addEventListener = (name, fn) => { if (name === 'pagehide') hidden.push(fn); };
  c.AbortController = AbortController;
  c.sessionCurrent = () => { const id = c.rid; return () => c.rid === id; };
  c.cancelBoardJump = () => {}; c.go = () => {};
  c.effectJumpEpoch = 0; c.live = false; c.tkApi = null;
  c.wsT = key => key; c.notices = []; c.toast = text => c.notices.push(text);
  c.chipList = () => []; c.topicNoteEntries = () => [];
  c.doc.body.classList = { contains: () => false };
  c.WsCards.unfoldTopic = () => {};
  c.loadClosedTopic = () => Promise.resolve(true);
  const palette = readAssetSource('wsdashboard', 'dashboard-tracker-palette.js');
  vm.runInContext(palette.slice(palette.indexOf('  function paletteText('), palette.indexOf('  function tkMount(')), c);
  return { api: c.WsBoardPaletteBridge, reset() { resets.forEach(fn => fn()); }, hide() { hidden.forEach(fn => fn()); } };
}
for (const origin of ['click', 'keyboard']) test('palette picks one of 170 evicted topics after close: ' + origin, async () => {
  const all = Array.from({length:170}, (_, i) => 'palette'+i);
  const w = world(all, 160, {paletteTerms:true}), c = w.ctx;
  for (const n of w.nodes.slice(0,160)) c.virtualCollapse(n);
  assert.ok(c.virtualEvictedMeta.has('palette3'));
  const {api} = bridge(w);
  const before = w.calls.fetches.length;
  const size = c.virtualStore.size;
  assert.deepEqual(Array.from(api.rows()), []);
  assert.equal(w.calls.fetches.length, before, 'opening local rows never hydrates board corpus');
  assert.equal(c.virtualStore.size, size);
  let landed, closed = false;
  c.wbHistory.seekPalette = async (owner, row, opts) => {
    assert.equal(closed, true, 'selection survives modal close');
    assert.equal(owner, w.nodes[3]);
    assert.equal(stub(owner) || collapsed(owner), false, 'owner mounts before history seek');
    assert.equal(opts.origin, origin);
    assert.equal(row.entry, 'e7657', 'exact historical identity passes unchanged');
    assert.equal(row.panel, 'p12');
    assert.equal(opts.current(), true);
    return {setAttribute() {}, focus() { landed = row.entry; }};
  };
  closed = true;
  await api.pick({kind:'board-entry',topic:'palette3',entry:'e7657',panel:'p12'}, {origin});
  assert.equal(landed, 'e7657');
  const requested = w.calls.fetches.slice(before).flatMap(url => new URL(url,'http://x').searchParams.getAll('name'));
  assert.deepEqual(requested, ['palette3'], 'only the selected owner is fetched');
  assert.ok(c.virtualStore.size <= 20);
  assert.equal(c.virtualTargets.size, 0, 'successful pick releases scoped hold');
});

for (const stop of ['reset', 'hide', 'newer', 'session']) test('pending palette owner cancels immediately: ' + stop, async () => {
  const w = world(names, 6), c = w.ctx, b = bridge(w);
  let finish, entered;
  const started = new Promise(resolve => { entered = resolve; });
  const delayed = new Promise(resolve => { finish = resolve; });
  let nav;
  c.boardStubTarget = (name, attempt) => {
    if (name !== 't9') return Promise.resolve(w.nodes[1]);
    nav = attempt; entered(); return delayed;
  };
  c.wbHistory.navigate = () => {};
  c.wbHistory.seekPalette = () => assert.fail('cancelled pick must not land');
  const pending = b.api.pick({kind:'board-entry',topic:'t9',entry:'e9'});
  await started;
  assert.ok(c.virtualTargets.has('t9'));
  if (stop === 'reset') b.reset();
  if (stop === 'hide') b.hide();
  if (stop === 'newer') await b.api.pick({kind:'board-topic',topic:'t1'}, {keep:true});
  if (stop === 'session') { c.rid = 'other'; b.reset(); }
  assert.equal(nav.controller.signal.aborted, true);
  assert.equal(c.virtualTargets.size, 0, 'hold released before async owner settles');
  finish(w.nodes[9]); await pending;
  assert.deepEqual(Array.from(c.notices), [], 'cancel has no unavailable notice');
});

test('palette unavailable target releases hold and reports missing owner', async () => {
  const w = world(names, 6), c = w.ctx, {api} = bridge(w);
  c.boardStubTarget = () => Promise.resolve(null);
  await api.pick({kind:'board-entry',topic:'t9',entry:'e9'});
  assert.deepEqual(Array.from(c.notices), ['js.whiteboard.jump.missing']);
  assert.equal(c.virtualTargets.size, 0);
});

test('stubSettleSlice budgets per-topic virtualHydrate work and coalesces full reconciliation until drained', async () => {
  const w = world(many(10), 4, { raf: true });
  const c = w.ctx, spans = recordStubSpans(w), events = [];
  c.virtualIsNearNode = () => true;
  c.virtualHydrate = sec => { events.push('hydrate:' + c.topicKey(sec)); w.clock.t += 4; };
  c.virtualReconcile = opt => (function* () { if (opt && opt.full) events.push('reconcile'); })();
  w.runTimers();
  await flush();
  assert.equal(events.length, 0, 'hydration waits for yielded settle frames');
  w.runFrame();
  assert.deepEqual(events, ['hydrate:t4', 'hydrate:t5'], 'first 6 ms settle slice hydrates 2 topics and defers reconcile');
  w.runFrame();
  assert.deepEqual(events, ['hydrate:t4', 'hydrate:t5', 'hydrate:t6', 'hydrate:t7'], 'second slice hydrates next 2 topics and still defers reconcile');
  w.runFrame();
  assert.deepEqual(events, ['hydrate:t4', 'hydrate:t5', 'hydrate:t6', 'hydrate:t7', 'hydrate:t8', 'hydrate:t9'], 'exhausted hydration slice defers the tail');
  w.runFrame();
  assert.equal(events.at(-1), 'reconcile', 'next slice completes the coalesced tail');
  const settles = spans.filter(s => s.op === 'boardStubSettle');
  assert.deepEqual(settles.map(s => [s.count, s.slice, s.remaining]), [[2, 0, 4], [2, 1, 2], [2, 2, 0], [0, 3, 0]]);
});

test('async incremental stubFlush cancels on attempt.cancelled or generation change and clears loading state', async () => {
  for (const mode of ['attempt', 'generation']) {
    const w = world(many(16), 4, { raf: true, parseMs: 4 });
    const c = w.ctx, spans = recordStubSpans(w);
    w.markNear(1);
    w.runTimers();
    await flush();
    const attempt = { cancelled: false };
    const p = c.stubFlushAsync(attempt);
    assert.equal(w.board.getAttribute('aria-busy'), 'true');
    assert.ok(w.board.hasAttribute('data-wb-stub-loading'));
    assert.ok(stubsLeft(w) > 0, 'first 6 ms slice leaves remaining stubs queued');
    const parsedBeforeCancel = w.calls.parsed.length;
    if (mode === 'attempt') attempt.cancelled = true;
    else {
      const gen = c.BoardViewport.generation();
      c.BoardViewport.generation = () => gen + 1;
    }
    await flush();
    assert.equal(await p, 0, 'cancelled incremental flush resolves 0');
    assert.equal(w.calls.parsed.length, parsedBeforeCancel, 'no further stubs parse after cancellation');
    assert.equal(w.board.hasAttribute('aria-busy'), false, 'aria-busy cleared on cancellation');
    assert.equal(w.board.hasAttribute('data-wb-stub-loading'), false, 'data-wb-stub-loading cleared on cancellation');
    assert.ok(spans.some(s => s.op === 'boardStubFlush' && s.cancelled === true), 'cancellation recorded');
  }
});


for (const bounded of [true, false]) test('resumable full reconcile matches one-shot state, bounded=' + bounded, () => {
  function prepare() {
    const w = world(many(18), 18, {raf:true});
    w.ctx.BoardViewport.bounded = () => bounded;
    w.ctx.virtualIsNearNode = sec => Number(w.ctx.topicKey(sec).slice(1)) < 3;
    if (!bounded) for (const sec of w.nodes) w.ctx.virtualCollapse(sec);
    return w;
  }
  const one = prepare(), sliced = prepare();
  one.ctx.virtualReconcile({full:true});
  const st = sliced.ctx.stubSession();
  st.reconcile = true;
  let visits = 0, slices = 0;
  const hydrate = sliced.ctx.virtualHydrate, collapse = sliced.ctx.virtualCollapse;
  sliced.ctx.virtualHydrate = (...args) => { visits++; sliced.clock.t += 4; return hydrate(...args); };
  sliced.ctx.virtualCollapse = (...args) => { visits++; sliced.clock.t += 4; return collapse(...args); };
  do {
    const before = visits;
    sliced.ctx.stubSettleSlice(st, st.gen);
    assert.ok(visits - before <= 2, 'a slice cannot run a whole-board hydrate/collapse burst');
    assert.ok(++slices < 100);
  } while (st.tail || st.reconcile);
  const state = w => w.nodes.map(n => [n.hasAttribute('data-wb-virtual'), n.children.length]);
  assert.deepEqual(state(sliced), state(one));
  assert.deepEqual(Array.from(sliced.ctx.virtualStore.keys()), Array.from(one.ctx.virtualStore.keys()));
  assert.ok(slices > 1);
});

test('generation reset abandons an in-progress reconciliation tail', () => {
  const w = world(many(15), 15, {raf:true}), c = w.ctx;
  c.virtualIsNearNode = () => false;
  const collapse = c.virtualCollapse;
  let writes = 0;
  c.virtualCollapse = (...args) => { writes++; w.clock.t += 4; return collapse(...args); };
  c.stubSettleSchedule([]);
  w.runFrame();
  assert.ok(writes > 0 && writes < 15);
  const before = writes, gen = c.BoardViewport.generation();
  c.BoardViewport.generation = () => gen + 1;
  w.runFrame();
  assert.equal(writes, before);
});


// Load the real cursor and group/held handling; only chip rendering and its
// query API are instrumented, so pass snapshots expose stale-index reuse.
function chipWorld() {
  const w = world([], 0, {raf:true}), c = w.ctx;
  const asset = fs.readFileSync(path.join(__dirname, '../assets/dashboard-wbupdate-cards.js'), 'utf8');
  const extracted = ['wbUpdateGroupHeld', 'hydrateWbUpdateGroup', 'hydrateWbUpdateItems', 'wbUpdateSyncSteps'].map(name => {
    const match = asset.match(new RegExp('^  function\\*? ' + name + '\\([^\\n]*\\{[\\s\\S]*?^  \\}', 'm'));
    assert.ok(match, 'missing production function ' + name);
    return match[0];
  }).join('\n');
  const group = ids => ({chips:ids.map(id => ({id})), classList:{toggle(k,v){this.value=v;}}});
  const live = group(['1','2','3','4']), history = group(['5','6']), held = group(['7','8']);
  const root = {groups:[live, held], templates:[{content:{groups:[history], querySelectorAll(){}}}], querySelectorAll(){}};
  const log = {begins:0, ends:0, depth:0, writes:[], reads:[]};
  const store = new Map(Array.from({length:8}, (_, i) => [String(i+1), 'old']));
  let snapshot;
  const api = {
    beginPass(board) {
      assert.equal(board, w.board);
      assert.equal(log.depth++, 0, 'no nested or retained query pass');
      log.begins++;
      snapshot = new Map(store);
    },
    endPass() { assert.equal(--log.depth, 0); log.ends++; snapshot = null; },
  };
  c.entriesBox = () => root;
  c.q = (sel, el) => sel === '.wbupdate-items' ? el.groups || [] : sel === '.wbupdate-item-id' ? el.chips || [] : el.templates || [];
  c.WsPanelFreeze = {panelOf: g => g === held ? held : null, defer: () => true};
  c.wbUpdateQueryBoard = () => api;
  c.wbUpdateItemID = chip => chip.id;
  c.readBoardQuestionState = id => {
    assert.equal(log.depth, 1);
    log.reads.push(id);
    return snapshot.get(id);
  };
  c.hydrateWbUpdateChip = (chip, id, state) => {
    log.writes.push([id, state]);
    w.clock.t += 2;
    return true;
  };
  vm.runInContext(extracted, c);
  c.virtualReconcile = function* () {};
  return Object.assign(w, {log, store, live, history, held});
}

test('wbupdate shares one pass per lookup slice across groups and detached history, skipping held groups', () => {
  function run(sliced) {
    const w = chipWorld(), c = w.ctx, st = c.stubSession();
    st.reconcile = true;
    if (!sliced) {
      const steps = c.wbUpdateSyncSteps();
      assert.equal(steps.next().done, true, 'omitted budget runs one whole slice');
      assert.equal(w.log.begins, 1);
      assert.equal(w.log.ends, 1);
      assert.equal(w.log.depth, 0);
    } else {
      let rounds = 0;
      do {
        const before = w.log.writes.length, passes = w.log.begins;
        c.stubSettleSlice(st, st.gen);
        const count = w.log.writes.length - before;
        assert.ok(count <= 3, 'all chips share the caller slice budget');
        assert.equal(w.log.begins - passes, count ? 1 : 0, 'one index per lookup slice');
        assert.equal(w.log.depth, 0, 'release before returning or yielding');
        assert.equal(w.log.begins, w.log.ends);
        assert.ok(++rounds < 10, 'cursor finishes');
      } while (st.reconcile || st.tail);
      assert.equal(w.log.begins, 2);
    }
    assert.equal(w.held.classList.value, undefined);
    assert.equal(w.live.classList.value, true);
    assert.equal(w.history.classList.value, true);
    assert.deepEqual(w.log.reads, ['1','2','3','4','5','6']);
    return w.log.writes;
  }
  assert.deepEqual(run(true), run(false));
});

test('wbupdate releases its pass on a throwing lookup and refreshes the index between slices', () => {
  const w = chipWorld(), c = w.ctx;
  let end = w.clock.t + c.STUB_SLICE_MS;
  const steps = c.wbUpdateSyncSteps(undefined, () => w.clock.t < end);
  assert.equal(steps.next().done, false);
  assert.deepEqual(w.log.writes, [['1','old'],['2','old'],['3','old']]);
  assert.equal(w.log.depth, 0);
  w.store.set('4', 'replacement');
  end = w.clock.t + c.STUB_SLICE_MS;
  assert.equal(steps.next().done, true);
  assert.deepEqual(w.log.writes[3], ['4','replacement'], 'next slice sees intervening DOM revision');
  assert.equal(w.log.begins, 2);
  assert.equal(w.log.ends, 2);

  const failed = chipWorld();
  failed.ctx.readBoardQuestionState = () => { throw new Error('lookup failed'); };
  assert.throws(() => failed.ctx.wbUpdateSyncSteps().next(), /lookup failed/);
  assert.equal(failed.log.begins, 1);
  assert.equal(failed.log.ends, 1);
  assert.equal(failed.log.depth, 0);
});

test('wbupdate consumes the reconciliation deadline instead of starting a fresh chip budget', async () => {
  for (const flushSlice of [false, true]) {
    const w = chipWorld(), c = w.ctx, st = c.stubSession();
    c.virtualReconcile = function* () { w.clock.t += c.STUB_SLICE_MS - 2; };
    st.reconcile = true;
    const pending = flushSlice ? c.stubFlushAsync() : null;
    if (!flushSlice) c.stubSettleSlice(st, st.gen);
    assert.deepEqual(w.log.writes, [['1','old']], 'only the caller remaining budget is available');
    assert.equal(w.clock.t, c.STUB_SLICE_MS);
    assert.equal(w.log.depth, 0);
    if (pending) {
      await flush();
      await pending;
    } else {
      while (st.tail) c.stubSettleSlice(st, st.gen);
    }
    assert.equal(w.log.writes.length, 6);
    assert.equal(w.log.depth, 0);
  }
});

function drainStubFrames(w) {
  let frames = 0;
  while (w.calls.frames.length) {
    assert.ok(++frames < 100, 'settlement must quiesce instead of spinning');
    w.runFrame();
  }
}

test('search coalesces rapid real fetch batches and resolves before its one owed chip sweep', async () => {
  const w = world(many(40), 4, {raf:true}), c = w.ctx;
  let sweeps = 0;
  c.virtualReconcile = function* () {};
  c.wbUpdateSyncSteps = function* () { sweeps++; };
  const p = c.boardStubSearch({});
  await flush();
  assert.ok(await p > 0, 'flush/search handshake resolves without frames');
  assert.ok(w.calls.fetches.length >= 3, 'multiple bounded fetch batches');
  const st = c.stubSt();
  assert.equal(st.searches, 0);
  assert.equal(st.reconcile, false);
  assert.equal(st.tail, null);
  assert.equal(st.chips, true);
  assert.equal(sweeps, 0, 'search promises do not wait for the owed sweep');
  drainStubFrames(w);
  assert.equal(sweeps, 1);
  assert.equal(st.chips, false);
  w.runFrame();
  assert.equal(sweeps, 1);
});

for (const ending of ['failure', 'cancellation', 'generation']) {
  test('search leaves a final chip sweep on ' + ending + ' only in the same generation', async () => {
    const w = chipWorld(), c = w.ctx, st = c.stubSession(), attempt = {};
    let release;
    // Hold at the wait boundary after a real reconcile has incurred chip debt.
    c.boardStubWait = () => new Promise(resolve => { release = resolve; });
    const p = c.boardStubSearch(attempt);
    st.reconcile = true;
    c.stubSettleSlice(st, st.gen);
    assert.equal(st.chips, true);
    assert.equal(w.log.begins, 0);
    if (ending === 'failure') {
      // Exercise the search rejection cleanup rather than just an empty batch.
      c.boardStubWait = () => Promise.reject(new Error('fetch failed'));
      release(1);
    } else {
      if (ending === 'cancellation') attempt.cancelled = true;
      else {
        c.BoardViewport.generation = () => st.gen + 1;
        const fresh = c.stubSession();
        assert.notEqual(fresh, st);
        assert.equal(fresh.chips, false);
      }
      release(0);
    }
    await p;
    assert.equal(st.searches, 0);
    assert.equal(w.log.begins, 0);
    drainStubFrames(w);
    assert.equal(w.log.writes.length, ending === 'generation' ? 0 : 6);
    assert.equal(w.log.depth, 0);
    assert.equal(c.stubSt().loading, 0);
  });
}

test('concurrent search owners defer chips until the last owner ends', async () => {
  const w = chipWorld(), c = w.ctx, st = c.stubSession(), a = {}, b = {};
  const releases = new Map();
  c.boardStubWait = attempt => new Promise(resolve => releases.set(attempt, resolve));
  const pa = c.boardStubSearch(a), pb = c.boardStubSearch(b);
  assert.equal(st.searches, 2);
  st.reconcile = true;
  c.stubSettleSlice(st, st.gen);
  assert.equal(st.chips, true);
  releases.get(a)(0);
  await pa;
  w.runFrame();
  assert.equal(st.searches, 1);
  assert.equal(w.log.begins, 0, 'first completion cannot release another owner');
  assert.equal(st.chips, true);
  releases.get(b)(0);
  await pb;
  assert.equal(st.searches, 0);
  drainStubFrames(w);
  assert.equal(w.log.writes.length, 6);
  assert.equal(st.chips, false);
  assert.equal(st.loading, 0);
});

test('an old generation search cannot release the new generation search owner or sweep', async () => {
  const w = chipWorld(), c = w.ctx, old = c.stubSession(), a = {}, b = {};
  const releases = new Map();
  c.boardStubWait = attempt => new Promise(resolve => releases.set(attempt, resolve));
  const pa = c.boardStubSearch(a);
  old.reconcile = true;
  c.stubSettleSlice(old, old.gen);
  const gen = old.gen;
  c.BoardViewport.generation = () => gen + 1;
  const fresh = c.stubSession();
  const pb = c.boardStubSearch(b);
  fresh.reconcile = true;
  c.stubSettleSlice(fresh, fresh.gen);
  releases.get(a)(0);
  await pa;
  drainStubFrames(w);
  assert.equal(fresh.searches, 1);
  assert.equal(fresh.chips, true);
  assert.equal(w.log.begins, 0, 'stale completion cannot sweep the replacement board');
  releases.get(b)(0);
  await pb;
  drainStubFrames(w);
  assert.equal(fresh.searches, 0);
  assert.equal(fresh.chips, false);
  assert.equal(w.log.writes.length, 6);
});

test('a failed fetch after a successful search batch still schedules the owed sweep', async () => {
  const w = world(many(40), 4, {raf:true}), c = w.ctx, fetch = c.fetch;
  let sweeps = 0;
  c.virtualReconcile = function* () {};
  c.wbUpdateSyncSteps = function* () { sweeps++; };
  c.fetch = url => w.calls.fetches.length ? Promise.reject(new Error('offline')) : fetch(url);
  const pending = c.boardStubSearch({});
  await flush();
  assert.ok(await pending > 0, 'successful first batch is retained after later fetch failure');
  assert.ok(stubsLeft(w) > 0, 'failed later batch remains unfilled');
  assert.equal(c.stubSt().searches, 0);
  assert.equal(c.stubSt().chips, true);
  assert.equal(sweeps, 0);
  drainStubFrames(w);
  assert.equal(sweeps, 1);
  assert.equal(c.stubSt().chips, false);
  assert.equal(c.stubSt().loading, 0);
});

for (const mode of ['ordinary', 'jump']) {
  test('nonsearch ' + mode + ' settlement keeps chip synchronization immediate', async () => {
    const w = world(many(10), 4, {raf:true}), c = w.ctx;
    let sweeps = 0;
    c.virtualReconcile = function* () {};
    c.wbUpdateSyncSteps = function* () { sweeps++; };
    if (mode === 'jump') {
      const pending = c.boardStubWait({});
      await flush();
      assert.ok(await pending > 0);
      assert.equal(sweeps, 1, 'jump waits for chips without an enclosing search');
    } else {
      w.runTimers();
      await flush();
      drainStubFrames(w);
      assert.equal(sweeps, 1);
    }
    assert.equal(c.stubSt().searches, 0);
    assert.equal(c.stubSt().chips, false);
  });
}


function bindRealForm(w) {
  const c = w.ctx;
  c.document = c.doc;
  c.doc.getElementById = () => null;
  c.doc.addEventListener = () => {};
  c.WsBoardNotes = {syncPills() {}, get() { return null; }};
  c.BoardPopupComposer = {shared() { return {isOpen() { return false; }, open(target) { w.calls.popup = target; }}; }};
  const form = fs.readFileSync(path.join(__dirname, '../../wswhiteboard/assets/form.js'), 'utf8');
  vm.runInContext('(function () {' + form + '})()', c);
}

function assertPanelBound(w, sec) {
  const pen = sec.querySelector('button.pfmention'), slot = sec.querySelector('[data-panel-note-slot]');
  assert.ok(pen && slot);
  const key = 'panel:' + w.ctx.topicKey(sec) + ':547';
  assert.equal(pen.getAttribute('data-bpc-key'), key);
  assert.equal(pen.getAttribute('data-bpc-title'), '[' + w.ctx.topicKey(sec) + '#547] Panel recap');
  assert.equal(slot.getAttribute('data-bpc-key'), key);
  w.ctx.wbBindBoard(sec);
  assert.equal(pen.listeners.click.length, 1, 'binding is idempotent');
  assert.equal(slot.listeners.click.length, 1, 'pill binding is idempotent');
  pen.listeners.click[0]();
  assert.equal(w.calls.popup.key, key, 'pencil opens the panel composer');
}

test('boot-collapsed children bind real panel pencils and pill slots on restore', () => {
  const w = world(['boot'], 1, {panelNotes:true});
  w.ctx.virtualCollapse(w.nodes[0]); // Boot virtualizes before form.js runs.
  bindRealForm(w);
  assert.equal(w.ctx.virtualHydrate(w.nodes[0]), true);
  assertPanelBound(w, w.nodes[0]);
});

test('docked stub fill binds real panel pencils and pill slots before frame mounting', async () => {
  const w = world(['near'], 1, {panelNotes:true, docked:['docked']});
  bindRealForm(w);
  await w.ctx.boardStubLoadAll();
  await flush();
  assertPanelBound(w, w.docked[0]);
});

test('more than 20 protected bodies leave room for an unprotected wanted fetch and mount', async () => {
  const w = world(many(25), 21);
  w.ctx.virtualIsNearNode = () => false;
  for (const sec of w.nodes.slice(0, 21)) {
    sec.setAttribute('data-open-asks', 'true');
    w.ctx.virtualCollapse(sec);
  }
  const wanted = w.nodes[24];
  w.ctx.virtualIsNearNode = sec => sec === wanted;
  w.ctx.anchorMark(wanted);
  w.ctx.boardStubWant(wanted);
  await flush();
  assert.equal(stub(wanted) || collapsed(wanted), false);
  assert.equal(body(wanted), true);
  for (let i = 0; i < 4; i++) {
    w.ctx.virtualHydrate(wanted);
    w.runTimers();
    await flush();
  }
  assert.equal(w.calls.fetches.length, 1, 'successful hydration does not refetch');
  assert.equal(w.ctx.virtualStore.has('t0'), true, 'open-ask bodies stay retained');
});

test('wanted omissions stop after four fetches and resume on stream reconnect or changed hash', async () => {
  const w = world(['missing'], 0);
  delete w.server.missing;
  const sec = w.nodes[0];
  w.ctx.boardStubWant(sec);
  await flush();
  w.runTimers(); // initial idle callback and first retry
  await flush();
  assert.equal(w.calls.fetches.length, 2);
  for (let i = 0; i < 6; i++) {
    w.ctx.virtualHydrate(sec);
    w.runTimers();
    await w.ctx.boardStubLoadAll();
    await flush();
  }
  assert.equal(w.calls.fetches.length, 4, 'missing topic cannot cause a refetch loop');
  assert.equal(w.calls.timers.length, 0);
  assertFailed(sec);
  assert.equal(w.ctx.WsBoardStubAvailability([sec]).unavailable, 1);
  w.ctx.boardStubStreamOpen();
  assertFailed(sec, false);
  w.runTimers(); await flush();
  assert.equal(w.calls.fetches.length, 5, 'reconnect permits one retry');
  sec.setAttribute('data-th', 'v2'); w.server.missing = 'v2';
  w.ctx.boardStubWant(sec); await flush();
  assert.equal(w.calls.fetches.length, 6, 'new revision retries immediately');
  assert.equal(stub(sec) || collapsed(sec), false);
});


function assertFailed(sec, failed = true) {
  assert.equal(sec.hasAttribute('data-wb-stub-failed'), failed);
  assert.equal(sec.querySelectorAll('.wb-residency-load').length, Number(failed));
  assert.equal(sec.hasAttribute('data-wb-residency-paused'), false);
  return sec.querySelector('.wb-residency-load');
}

test('only the last jump release can resume a still-stubbed topic', async () => {
  const w = world(['held'], 0), c = w.ctx, sec = w.nodes[0];
  c.boardQ = s => w.board.querySelectorAll(s);
  const release = c.virtualHoldTarget('held'), nested = c.virtualHoldTarget('held');
  delete w.server.held;
  w.markNear(0);
  w.runTimers();
  assert.equal(w.calls.fetches.length, 0);
  assert.equal(await c.boardStubTarget('held', {}), null);
  nested();
  assert.equal(w.calls.fetches.length, 1);
  w.server.held = 'v1';
  release();
  await flush();
  assert.equal(w.calls.fetches.length, 2);
  assert.equal(stub(sec) || collapsed(sec), false);
  assert.ok(sec.querySelector('.tdoc'));
});

test('cancelling a far jump leaves the unrequested stub loadable on scroll', async () => {
  const w = world(['far'], 0), c = w.ctx, sec = w.nodes[0];
  const info = c.BoardViewport.windowInfo;
  c.BoardViewport.windowInfo = () => ({...info(), active:true, indexOf:()=>1, visStart:0, visEnd:0});
  const release = c.virtualHoldTarget('far');
  w.runTimers();
  release();
  assert.equal(w.calls.fetches.length, 0);
  assert.equal(c.stubSt().unavailable.has('far'), false);
  assertFailed(sec, false);
  c.BoardViewport.windowInfo = info;
  w.markNear(0);
  await flush();
  assert.equal(w.calls.fetches.length, 1);
  assert.ok(sec.querySelector('.tdoc'));
});

test('a wanted stub outside the viewport still shares transport retries', async () => {
  const w = world(['away'], 0, {failures:1}), c = w.ctx, sec = w.nodes[0];
  const info = c.BoardViewport.windowInfo;
  c.BoardViewport.windowInfo = () => ({...info(), active:true, indexOf:()=>1, visStart:0, visEnd:0});
  c.boardStubWant(sec);
  w.runTimers(); await flush();
  assert.deepEqual(w.calls.timers.map(t => t.ms), [2000]);
  w.runTimers(); await flush();
  assert.equal(w.calls.fetches.length, 2);
  assert.equal(stub(sec), false);
  assertFailed(sec, false);
});

test('transport failures between omissions count toward the same four attempts', async () => {
  const opts = {}, w = world(['bad'], 0, opts), sec = w.nodes[0];
  delete w.server.bad;
  w.ctx.boardStubWant(sec);
  w.runTimers(); await flush();
  opts.failures = 1;
  for (let i = 0; i < 4; i++) { w.runTimers(); await flush(); }
  assert.equal(w.calls.fetches.length, 4);
  assert.equal(w.calls.timers.length, 0);
  assertFailed(sec);
});

test('stale wanted hash backs off independently and a manual click renews its budget', async () => {
  const w = world(['bad', 'good'], 0, {server:{bad:'other'}, ledger:true});
  const c = w.ctx, [bad, good] = w.nodes;
  c.boardStubWant(bad);
  w.runTimers();
  await flush();
  assert.equal(stub(good), false);
  for (const delay of [2000, 4000, 6000]) {
    assert.deepEqual(w.calls.timers.map(t => t.ms), [delay]);
    c.virtualHydrate(bad);
    assert.equal(await c.boardStubLoadAll(), 0);
    w.runTimers(); await flush();
  }
  assert.equal(w.calls.fetches.length, 4);
  assert.equal(c.wsResidencyLedger.canAutoExpand('board'), true);
  c.boardResidencyPaused(bad, false);
  w.runFrame();
  assertFailed(bad).listeners.click[0]();
  w.runFrame();
  assert.equal(c.stubSt().unavailable.has('bad'), false);
  await flush();
  assert.deepEqual(w.calls.timers.map(t => t.ms), [2000]);
  w.server.bad = 'v1';
  w.runTimers(); await flush();
  assert.equal(w.calls.fetches.length, 6);
  assertFailed(bad, false);
  assert.ok(bad.querySelector('.tdoc'));
});

test('offscreen retry skips the fetch and leaves a working control on return', async () => {
  const w = world(['away'], 0), c = w.ctx, sec = w.nodes[0];
  delete w.server.away;
  c.boardStubWant(sec);
  w.runTimers(); await flush();
  const info = c.BoardViewport.windowInfo;
  c.BoardViewport.windowInfo = () => ({...info(), active:true, indexOf:()=>1, visStart:0, visEnd:0});
  w.runTimers(); await flush();
  assert.equal(w.calls.fetches.length, 1);
  c.BoardViewport.windowInfo = info;
  w.markNear(0);
  w.server.away = 'v1';
  assertFailed(sec).listeners.click[0]();
  w.runFrame(); await flush();
  assert.equal(w.calls.fetches.length, 2);
  assert.ok(sec.querySelector('.tdoc'));
});

test('invalid HTML fails closed immediately and a revision change removes the control', async () => {
  for (const html of ['', fullTopic('wrong').outerHTML, fullTopic('bad').outerHTML + '<div></div>']) {
    const w = world(['bad'], 0), c = w.ctx, sec = w.nodes[0];
    c.fetch = () => Promise.resolve({ok:true,json:()=>({topics:[{name:'bad',hash:'v1',html}]})});
    c.boardStubWant(sec);
    w.runTimers(); await flush(); w.runFrame();
    assert.equal(w.calls.timers.length, 0);
    assertFailed(sec);
    c.virtualSyncAttrs(sec, stubTopic('bad', 'v2'));
    assertFailed(sec, false);
    assert.equal(c.stubSt().unavailable.size, 0);
  }
});

test('generation reset and stream replacement invalidate pending retry callbacks', async () => {
  for (const reset of [true, false]) {
    const w = world(['bad'], 0), c = w.ctx, sec = w.nodes[0];
    delete w.server.bad;
    c.boardStubWant(sec);
    w.runTimers(); await flush();
    assert.equal(w.calls.timers.length, 1);
    if (reset) {
      const gen = c.BoardViewport.generation();
      c.BoardViewport.generation = () => gen + 1;
      c.stubSession();
    } else c.virtualSyncAttrs(sec, stubTopic('bad', 'v2'));
    w.runTimers(); await flush();
    assert.equal(w.calls.fetches.length, 1);
    assertFailed(sec, false);
  }
});

test('a stopped flow only loads the clicked stub and stays stopped through settlement', async () => {
  const w = world(['one','two'], 0, {ledger:true}), c = w.ctx, [one,two] = w.nodes;
  c.anchorSized.bounded = false;
  c.stubSession().fails = 4;
  for (const s of w.nodes) {
    const k = c.topicKey(s);
    c.virtualStore.set(k, {excluded:true, revision:'v1'});
    c.virtualHydrate(s, {fromReconcile:true});
  }
  c.virtualReconcile({full:true});
  w.runTimers(); await flush();
  assert.equal(w.calls.fetches.length, 0);
  assertFailed(one).listeners.click[0]();
  w.runFrame();
  assert.equal(c.stubSt().unavailable.has('one'), false);
  await flush();
  assert.ok(one.querySelector('.tdoc'));
  assertFailed(one, false);
  assertFailed(two);
  assert.equal(c.stubSt().fails, 4);
  assert.equal(w.calls.timers.length, 0);
  assert.deepEqual(w.calls.fetches, ['/s/sess/board/topics?name=one']);
  c.boardStubStreamOpen();
  assertFailed(two, false);
  w.runTimers(); await flush();
  assert.ok(two.querySelector('.tdoc'));
});

test('insertion-evicted oversized unfiltered flow bodies remain demand-only', async () => {
  const w = world(['big'], 0, {ledger:true}), c = w.ctx, sec = w.nodes[0];
  c.anchorSized.bounded = false;
  c.wsResidencyLedger.configure({cacheBytes:1});
  c.virtualEvictedMeta.set('big', {excluded:true, revision:'v1'});
  w.runTimers(); await flush();
  assert.equal(c.virtualEvictedMeta.get('big').oversized, 'v1');
  c.virtualReconcile({full:true});
  w.runTimers(); await flush();
  assert.equal(w.calls.fetches.length, 1);
  assert.ok(stub(sec));
  c.boardStubWant(sec, {manual:true});
  await flush();
  assert.equal(w.calls.fetches.length, 2);
  assert.ok(sec.querySelector('.tdoc'));
});

test('incremental panel insertion binds eagerly even when a sibling exhausted its retry', () => {
  const w = world(['patch', 'missing'], 2);
  bindRealForm(w);
  const c = w.ctx, sec = w.nodes[0];
  c.onSessionReset = () => {};
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-board-json.js'), c);
  const topic = {entries_order:[], entries:{}};
  const input = {boardJson:true, order:['patch', 'missing'], hashes:{patch:'v2', missing:'v2'}, topics:{patch:sec, missing:w.nodes[1]}, shellHTML:''};
  c.boardJsonModule = require('../../../frontend/src/board-json.ts');
  c.boardJsonActive = true; c.boardJsonInput = input;
  c.boardJsonDirty = new Set(input.order);
  c.boardOwn = {}; c.boardApplied = c.syncChips = c.bindCapsuleNotes = () => {};
  c.boardJsonComposition = {isComposing() {return false;}};
  c.boardJsonCtrl = {
    adopt: () => false,
    topic: () => topic, applied: () => topic,
    patchTopic(section) {
      section.appendChild(makeEl('div', {class:'topic-stream'}, [
        makeEl('article', {class:'wb-entry', 'data-panel':'547'}, [
          makeEl('span', {class:'entry-recap', 'data-fixture-text':'Panel recap'}),
          makeEl('button', {class:'ibtn pfmention', 'data-bpc-trigger':'', 'data-bpc-kind':'panel'}),
          makeEl('span', {class:'bpc-pill-slot', 'data-panel-note-slot':''}),
        ]),
      ]));
      return {status:'patched', mutations:1, inserted:[section]};
    },
  };
  c.anchorNode = key => key === 't:patch' ? sec : null;
  c.boardAdmitUserCloses = () => {};
  c.boardSeen = {};
  c.swap = () => {w.calls.fallback = true;};
  const apply = c.boardJsonPrepare('new', input, false, new Set(['missing']));
  assert.equal(typeof apply, 'function');
  apply();
  assert.equal(w.calls.fallback, undefined);
  assert.equal(c.boardPending.missing, 'failed');
  assertPanelBound(w, sec);
});

test('settle slice runs each post pass once per topic and wbRail.refresh once per slice after BoardScroll commit', async () => {
  const w = world(many(8), 4, { raf: true, ledger: true });
  const c = w.ctx, events = [], writeQueue = [];
  c.virtualIsNearNode = () => true;
  const origBegin = c.BoardScroll.beginUpdate.bind(c.BoardScroll);
  const origCommit = c.BoardScroll.commitUpdate.bind(c.BoardScroll);
  c.BoardScroll.beginUpdate = (why, ...rest) => { events.push('begin:' + why); return origBegin(why, ...rest); };
  c.BoardScroll.commitUpdate = token => { events.push('commit:' + (token && token.reason)); return origCommit(token); };
  c.wsWritePhase = fn => { events.push('queueRich'); writeQueue.push(fn); };
  c.bandBoard = sec => events.push('band:' + c.topicKey(sec));
  c.mountFramesPaced = sec => events.push('frames:' + c.topicKey(sec));
  c.mountFrames = sec => events.push('framesImmediate:' + c.topicKey(sec));
  c.WsCards.decorate = sec => events.push('decorate:' + c.topicKey(sec));
  c.fmtTimes = sec => events.push('fmtTimes:' + c.topicKey(sec));
  const origCount = c.wsResidencyLedger.countDomNodes;
  c.wsResidencyLedger.countDomNodes = sec => {
    const k = c.topicKey(sec);
    if (k && Number(k.slice(1)) >= 4) events.push('count:' + k);
    return origCount(sec);
  };
  const origSetSurface = c.wsResidencyLedger.setSurfaceItemNodes;
  c.wsResidencyLedger.setSurfaceItemNodes = (surface, k, count) => {
    if (surface === 'board' && Number(String(k).slice(1)) >= 4) events.push('surface:' + k);
    return origSetSurface(surface, k, count);
  };
  c.mermaid = secs => secs.forEach(sec => events.push('mermaid:' + c.topicKey(sec)));
  c.math = secs => secs.forEach(sec => events.push('math:' + c.topicKey(sec)));
  c.wbRail = { refresh() { events.push('rail:refresh'); } };

  w.runTimers();
  await flush();
  assert.equal(events.some(e => e.startsWith('band:') || e === 'rail:refresh'), false, 'post passes wait for settle slice');
  events.length = 0;

  w.runFrame();
  const commitIdx = events.lastIndexOf('commit:stub-settle');
  assert.ok(commitIdx >= 0, 'stub-settle commit runs');
  const postEvents = events.slice(commitIdx + 1);
  assert.equal(events.slice(0, commitIdx).some(e => /^(band|frames|decorate|fmtTimes|count|surface|rail):/.test(e)), false, 'no post pass runs before BoardScroll commit');
  for (const k of ['t4', 't5', 't6', 't7']) {
    for (const pass of ['band', 'frames', 'decorate', 'fmtTimes', 'count', 'surface']) {
      assert.equal(postEvents.filter(e => e === `${pass}:${k}`).length, 1, `${pass} runs once for ${k}`);
    }
    assert.equal(events.includes(`mermaid:${k}`), false, 'mermaid waits for queued wsWritePhase');
    assert.equal(events.includes(`math:${k}`), false, 'math waits for queued wsWritePhase');
  }
  assert.equal(postEvents.filter(e => e === 'rail:refresh').length, 1, 'wbRail.refresh runs once per slice');
  assert.ok(postEvents.lastIndexOf('rail:refresh') > postEvents.lastIndexOf('surface:t7'), 'wbRail.refresh runs after topic post loop');

  while (writeQueue.length) writeQueue.shift()();
  for (const k of ['t4', 't5', 't6', 't7']) {
    assert.equal(events.filter(e => e === `mermaid:${k}`).length, 1, `mermaid runs once for ${k}`);
    assert.equal(events.filter(e => e === `math:${k}`).length, 1, `math runs once for ${k}`);
  }
});

test('manual load when residency ceiling is full hydrates without re-pausing and clears paused UI', async () => {
  const w = world(many(8), 2, { raf: true, ledger: true });
  const c = w.ctx;
  c.wsWritePhase = fn => fn();
  c.wsResidencyLedger.configure({ connectedNodes: 5 });
  c.wsResidencyLedger.setSurfaceItemNodes('board', 't0', 10);
  assert.equal(c.wsResidencyLedger.canAutoExpand('board'), false, 'ceiling starts exhausted');

  // Non-manual background load pauses stubs instead of fetching.
  await c.boardStubLoadAll();
  assert.equal(w.calls.fetches.length, 0);
  const target = w.nodes[5], other = w.nodes[6];
  assert.equal(target.getAttribute('data-wb-residency-paused'), '1');
  const btn = target.querySelector('.wb-residency-load');
  assert.ok(btn && btn.listeners.click && btn.listeners.click.length === 1, 'paused stub exposes Load topic button');

  const hydrateOpts = [];
  const origHydrate = c.virtualHydrate;
  c.virtualHydrate = (sec, opts) => {
    hydrateOpts.push({ key: c.topicKey(sec), opts: opts ? { ...opts } : null });
    return origHydrate(sec, opts);
  };
  const immediateMounted = [], pacedMounted = [];
  c.mountFrames = sec => immediateMounted.push(c.topicKey(sec));
  c.mountFramesPaced = sec => pacedMounted.push(c.topicKey(sec));

  // Clicking the Load topic button invokes virtualHydrate(sec, { immediate: true, manual: true }).
  btn.listeners.click[0]();
  assert.equal(c.stubSt().manual.has('t5'), true, 'manual key tracked in stub state');
  // A concurrent/subsequent non-manual load check must not re-pause the manual key.
  await c.boardStubLoadAll();
  assert.equal(w.calls.fetches.length, 1);
  await flush();

  assert.equal(target.hasAttribute('data-wb-residency-paused'), false, 'paused attribute cleared on fill');
  assert.equal(target.querySelector('.wb-residency-load'), null, 'Load topic button removed on fill');
  w.runFrame();

  assert.equal(stub(target) || collapsed(target), false, 'manual target is hydrated');
  assert.equal(body(target), true);
  assert.equal(target.hasAttribute('data-wb-residency-paused'), false, 'manual target is not re-paused');
  assert.equal(target.querySelector('.wb-residency-load'), null);
  assert.ok(immediateMounted.includes('t5'), 'manual load runs immediate mountFrames');
  assert.equal(pacedMounted.includes('t5'), false, 'manual load does not downgrade to mountFramesPaced');
  const settleCall = hydrateOpts.find(h => h.key === 't5' && h.opts && h.opts.deferPost);
  assert.deepEqual(settleCall && settleCall.opts, { deferPost: true, manual: true, immediate: true });
  assert.equal(other.getAttribute('data-wb-residency-paused'), '1', 'non-manual stub remains paused');
  assert.equal(stub(other) && collapsed(other), true);
});

test('residency overshoot stays bounded within one settle slice and next slice sees updated counts', async () => {
  const w = world(many(10), 2, { raf: true, ledger: true });
  const c = w.ctx;
  c.wsWritePhase = fn => fn();
  c.virtualIsNearNode = () => true;
  c.wsResidencyLedger.configure({ connectedNodes: 10 });
  c.wsResidencyLedger.setSurfaceItemNodes('board', 't0', 4);
  c.wsResidencyLedger.setSurfaceItemNodes('board', 't1', 4);
  assert.equal(c.wsResidencyLedger.canAutoExpand('board'), true, 'starts below ceiling (8 <= 10)');

  // Make each hydrated topic cost 3 ms so STUB_SLICE_MS (6 ms) caps each slice at 2 topics.
  const sliceHydrates = [];
  const origHydrate = c.virtualHydrate;
  c.virtualHydrate = (sec, opts) => {
    const ok = origHydrate(sec, opts);
    if (ok) {
      w.clock.t += 3;
      sliceHydrates.push(c.topicKey(sec));
    }
    return ok;
  };

  w.runTimers();
  await flush();
  assert.equal(sliceHydrates.length, 0, 'hydration waits for settle slices');

  // Slice 1 hydrates 2 topics (t2, t3), exhausting the 6 ms slice budget so
  // their post-hydration (and ledger refresh) defers to slice 2.
  w.runFrame();
  assert.deepEqual(sliceHydrates, ['t2', 't3'], 'first slice hydrates one 2-topic slice');
  assert.equal(c.stubSt().post.length, 2, 'post-hydration defers when mount spends STUB_SLICE_MS');
  assert.equal(c.wsResidencyLedger.canAutoExpand('board'), true, 'gate updates only after deferred post runs');

  // Slice 2 drains deferred post-hydration BEFORE mounting more topics,
  // updating the ledger to 16 (> 10) and blocking t4..t9.
  w.runFrame();
  assert.equal(c.stubSt().post.length, 0, 'slice 2 drains deferred post-hydration');
  assert.equal(c.wsResidencyLedger.canAutoExpand('board'), false, 'next slice sees updated counts and closed gate');

  // Drain remaining slices; gate must block auto-expansion of t4..t9.
  while (w.calls.frames.length) w.runFrame();
  assert.deepEqual(sliceHydrates, ['t2', 't3'], 'overshoot beyond ceiling stays <= 1 slice (2 topics)');
  for (const n of w.nodes.slice(4)) {
    assert.equal(collapsed(n), true, `${c.topicKey(n)} remains collapsed`);
    assert.equal(n.getAttribute('data-wb-residency-paused'), '1', `${c.topicKey(n)} is marked residency-paused`);
  }
});

test('wanted (non-manual) stub bypasses residency pause when ceiling is exhausted, preserves immediate when requested, and clears st.want', async () => {
  const w = world(many(8), 2, { raf: true, ledger: true });
  const c = w.ctx;
  c.wsWritePhase = fn => fn();
  c.wsResidencyLedger.configure({ connectedNodes: 5 });
  c.wsResidencyLedger.setSurfaceItemNodes('board', 't0', 10);
  assert.equal(c.wsResidencyLedger.canAutoExpand('board'), false, 'ceiling starts exhausted');

  const hydrateOpts = [];
  const origHydrate = c.virtualHydrate;
  c.virtualHydrate = (sec, opts) => {
    hydrateOpts.push({ key: c.topicKey(sec), opts: opts ? { ...opts } : null });
    return origHydrate(sec, opts);
  };
  const immediateMounted = [], pacedMounted = [];
  c.mountFrames = sec => immediateMounted.push(c.topicKey(sec));
  c.mountFramesPaced = sec => pacedMounted.push(c.topicKey(sec));

  // Mark t5 as wanted (non-manual) and t6 as wanted with immediate: true.
  const t5 = w.nodes[5], t6 = w.nodes[6], other = w.nodes[7];
  c.virtualIsNearNode = sec => sec === w.nodes[0] || sec === t5 || sec === t6;
  assert.equal(c.virtualHydrate(t5), false);
  assert.equal(c.stubSt().want.has('t5'), true);
  assert.equal(c.stubSt().manual.has('t5'), false);
  await flush();
  assert.equal(c.virtualHydrate(t6, { immediate: true }), false);
  assert.equal(c.stubSt().wantImmediate.has('t6'), true);
  assert.equal(c.stubSt().manual.has('t6'), false);
  await flush();
  while (w.calls.frames.length) w.runFrame();

  for (const [n, k] of [[t5, 't5'], [t6, 't6']]) {
    assert.equal(stub(n) || collapsed(n), false, `${k} wanted stub settles hydrated`);
    assert.equal(body(n), true);
    assert.equal(n.hasAttribute('data-wb-residency-paused'), false, `${k} is not paused`);
    assert.equal(n.querySelector('.wb-residency-load'), null);
    assert.equal(c.stubSt().want.has(k), false, `st.want cleared for ${k}`);
    assert.equal(c.stubSt().wantImmediate.has(k), false, `st.wantImmediate cleared for ${k}`);
  }
  const t5Call = hydrateOpts.find(h => h.key === 't5' && h.opts && h.opts.deferPost);
  const t6Call = hydrateOpts.find(h => h.key === 't6' && h.opts && h.opts.deferPost);
  assert.deepEqual(t5Call && t5Call.opts, { deferPost: true });
  assert.deepEqual(t6Call && t6Call.opts, { deferPost: true, immediate: true });
  assert.ok(pacedMounted.includes('t5'), 'non-immediate wanted stub uses paced mount');
  assert.ok(immediateMounted.includes('t6'), 'immediate wanted stub uses immediate mount');
  assert.equal(pacedMounted.includes('t6'), false, 'navigation never takes the paced path');
  assert.equal(other.getAttribute('data-wb-residency-paused'), '1', 'non-manual non-wanted stub stays paused');
  assert.equal(stub(other) && collapsed(other), true);
});

test('direct hydration before settle clears immediate intent for a later paced request', async () => {
  const w = world(['t6'], 0, { raf: true });
  const c = w.ctx, topic = w.nodes[0], mounts = [];
  c.mountFrames = sec => mounts.push('immediate:' + c.topicKey(sec));
  c.mountFramesPaced = sec => mounts.push('paced:' + c.topicKey(sec));

  assert.equal(c.virtualHydrate(topic, { immediate: true }), false);
  const st = c.stubSt();
  await st.load;
  assert.equal(st.wantImmediate.has('t6'), true);
  assert.equal(st.mount[0], topic, 'body installed, settle frame still queued');
  assert.equal(c.virtualHydrate(topic, { immediate: true }), true);
  assert.equal(st.want.has('t6'), false);
  assert.equal(st.wantImmediate.has('t6'), false, 'direct hydrate consumed the request');
  assert.deepEqual(mounts, ['immediate:t6']);

  // A new revision misses the cache before the pending mount can clear stale intent.
  assert.equal(c.virtualCollapse(topic), true);
  topic.setAttribute('data-th', 'v2');
  w.server.t6 = 'v2';
  assert.equal(c.virtualHydrate(topic), false);
  await st.load;
  w.runFrame();
  assert.equal(topic.querySelector('.tdoc').getAttribute('data-rev'), 'v2');
  assert.deepEqual(mounts, ['immediate:t6', 'paced:t6']);
});

test('boardStubWait batch preserves wanted bypass when ceiling is exhausted', async () => {
  const w = world(many(8), 2, { raf: true, ledger: true });
  const c = w.ctx;
  c.wsWritePhase = fn => fn();
  c.wsResidencyLedger.configure({ connectedNodes: 5 });
  c.wsResidencyLedger.setSurfaceItemNodes('board', 't0', 10);

  const wanted = w.nodes[4];
  c.virtualIsNearNode = sec => sec === w.nodes[0] || sec === wanted;
  c.stubSt().want.add('t4');
  const pending = c.boardStubWait();
  assert.ok(pending && typeof pending.then === 'function');
  await flush();
  const res = await pending;
  assert.ok(res > 0);
  assert.equal(stub(wanted) || collapsed(wanted), false, 'wanted target in boardStubWait settles hydrated');
  assert.equal(wanted.hasAttribute('data-wb-residency-paused'), false);
  assert.equal(c.stubSt().want.has('t4'), false, 'st.want cleared after boardStubWait');
});

test('palette unavailable historical entry reports itemmissing and releases hold', async () => {
  const w = world(names, 6), c = w.ctx, {api} = bridge(w);
  c.wbHistory.seekPalette = async () => null;
  await api.pick({kind:'board-entry',topic:'t1',entry:'e999'});
  assert.deepEqual(Array.from(c.notices), ['js.whiteboard.jump.itemmissing']);
  assert.equal(c.virtualTargets.size, 0);
});

test('same-hash stub canonical replacement intentionally updates both lazy inputs', () => {
  const w = world(names, 3), c = w.ctx, key = 't9';
  const stubNode = w.nodes[9].cloneNode(true), filled = fullTopic(key);
  let value = stubNode, writes = 0;
  const descriptor = {enumerable:true, configurable:true, get:()=>value, set:n=>{writes++;value=n;}};
  const topics = {}, otherTopics = {};
  Object.defineProperty(topics,key,descriptor); Object.defineProperty(otherTopics,key,descriptor);
  c.boardRendered = {topics}; c.boardLatest = {html:{topics:otherTopics}};
  c.boardStubCanon(key,'wrong',filled);
  assert.equal(writes,0); assert.equal(value,stubNode,'different revision cannot overwrite canonical stub');
  c.boardStubCanon(key,c.topicSeen(stubNode),filled);
  assert.equal(writes,1,'shared accessor is intentionally replaced once; the second input already sees full bytes');
  assert.equal(c.boardRendered.topics[key],c.boardLatest.html.topics[key]);
  assert.equal(c.boardRendered.topics[key].hasAttribute('data-wb-stub'),false);
  // Independent snapshots must each receive the same-hash full replacement.
  c.boardRendered = {topics:{[key]:stubNode}}; c.boardLatest = {html:{topics:{[key]:stubNode.cloneNode(true)}}};
  c.boardStubCanon(key,c.topicSeen(stubNode),filled);
  for (const input of [c.boardRendered,c.boardLatest.html]) {
    assert.equal(input.topics[key].hasAttribute('data-wb-stub'),false);
    assert.notEqual(input.topics[key],filled);
  }
});

test('idle-fill hash_mismatch does not poison boardStubWant and avoids refetch storms', async () => {
  const w = world(names, 8, { server: { t9: 'v2' } });
  const c = w.ctx, sec9 = w.nodes[9];
  w.runTimers();
  await flush();
  assert.equal(stub(w.nodes[8]), false, 'matching sibling fills');
  assert.equal(stub(sec9), true, 'mismatched background stub remains a stub');
  assert.equal(c.stubSt().unavailable.has('t9'), false, 'bg hash_mismatch must not poison st.unavailable');
  assert.equal(c.stubSt().bgMismatch.get('t9'), 'v1', 'bg hash_mismatch tracks skipped hash separately');
  assert.equal(w.calls.timers.length, 0, 'background mismatch schedules no retry timer');
  assert.equal(w.calls.fetches.length, 1);
  // Subsequent automatic loads must NOT refetch the mismatched hash (no storm).
  assert.equal(await c.boardStubLoadAll(), 0);
  await flush();
  assert.equal(w.calls.fetches.length, 1, 'automatic batch skips matching bgMismatch hash');
  assert.equal(w.calls.timers.length, 0);
  // Scrolling near / wanting t9 clears bgMismatch and performs a real fresh fetch instead of failing closed.
  w.server.t9 = 'v1';
  w.ctx.virtualIsNearNode = s => s === sec9;
  c.boardStubWant(sec9);
  assert.equal(c.stubSt().bgMismatch.has('t9'), false, 'boardStubWant clears bgMismatch');
  assertFailed(sec9, false);
  await flush();
  assert.equal(w.calls.fetches.length, 2, 'wanted stub fetches fresh');
  assert.equal(stub(sec9) || collapsed(sec9), false, 'fresh fetch hydrates t9');
  assert.ok(sec9.querySelector('.tdoc'));
  // Stream reopen clears bgMismatch for non-wanted stubs and reschedules.
  const w2 = world(names, 9, { server: { t9: 'v2' } });
  w2.runTimers();
  await flush();
  assert.equal(w2.ctx.stubSt().bgMismatch.get('t9'), 'v1');
  assert.equal(w2.calls.timers.length, 0);
  w2.ctx.boardStubStreamOpen();
  assert.equal(w2.ctx.stubSt().bgMismatch.size, 0, 'stream reopen clears bgMismatch');
  assert.equal(w2.calls.timers.length, 1, 'stream reopen schedules retry');
});

test('wanted stub wakes immediately over in-flight background batch, error backoff, and idle timer', async () => {
  // (1) Wanted stub arrives while background STUB_BATCH=12 fetch is in flight and succeeds.
  const w1 = world(many(20), 0, { raf: true });
  const c1 = w1.ctx, pending1 = [];
  let idleCalls1 = 0;
  c1.requestIdleCallback = fn => { idleCalls1++; return 1; };
  c1.fetch = url => {
    w1.calls.fetches.push(url);
    return new Promise(resolve => pending1.push({ url, resolve }));
  };
  c1.boardStubLoadAll();
  assert.equal(pending1.length, 1);
  assert.equal(new URL(pending1[0].url, 'http://x').searchParams.getAll('name').length, 12);
  c1.boardStubWant(w1.nodes[18]);
  assert.equal(c1.stubSt().wantDirty, true);
  assert.equal(pending1.length, 1, 'stays single-flight while batch 1 is active');
  const firstNames = new URL(pending1[0].url, 'http://x').searchParams.getAll('name');
  pending1[0].resolve({
    ok: true, status: 200,
    json: () => Promise.resolve({ topics: firstNames.map(n => ({ name: n, hash: 'v1', html: `<section data-topic="${n}" data-th="v1"></section>` })) }),
  });
  await flush();
  assert.equal(pending1.length, 2, 'wanted stub immediately starts next fetch bypassing idle callback');
  assert.equal(idleCalls1, 0, 'requestIdleCallback bypassed for wanted stub');
  assert.equal(new URL(pending1[1].url, 'http://x').searchParams.getAll('name')[0], 't18');

  // (2) Wanted stub arrives while background fetch is in flight and fails (503) -> bypasses STUB_RETRY_MS backoff.
  const w2 = world(many(20), 0, { raf: true });
  const c2 = w2.ctx, pending2 = [];
  c2.fetch = url => {
    w2.calls.fetches.push(url);
    return new Promise((resolve, reject) => pending2.push({ url, resolve, reject }));
  };
  w2.runTimers();
  assert.equal(pending2.length, 1);
  c2.boardStubWant(w2.nodes[19]);
  assert.equal(c2.stubSt().wantDirty, true);
  pending2[0].resolve({ ok: false, status: 503, json: () => Promise.resolve({}) });
  await flush();
  assert.equal(c2.stubSt().fails, 1);
  assert.equal(pending2.length, 2, 'new wanted stub bypasses 2000ms background retry backoff');
  assert.equal(new URL(pending2[1].url, 'http://x').searchParams.getAll('name')[0], 't19');
  assert.equal(w2.calls.timers.length, 0, 'no redundant backoff timer scheduled on immediate wanted wakeup');
  // A failure on the request that already included t19 backs off instead of tight-looping.
  pending2[1].resolve({ ok: false, status: 503, json: () => Promise.resolve({}) });
  await flush();
  assert.equal(c2.stubSt().fails, 2);
  assert.equal(pending2.length, 2, 'already-requested failed wanted stub does not tight-loop');
  assert.deepEqual(w2.calls.timers.map(t => t.ms), [4000]);

  // (3) Wanted stub arrives while !st.load and idle/backoff timer is pending -> cancels timer and fetches immediately.
  const w3 = world(names, 6, { failures: 1 });
  w3.runTimers();
  await flush();
  assert.equal(w3.calls.fetches.length, 1);
  assert.equal(w3.ctx.stubSt().idle, true);
  assert.deepEqual(w3.calls.timers.map(t => t.ms), [2000]);
  w3.ctx.boardStubWant(w3.nodes[9]);
  assert.equal(w3.calls.fetches.length, 2, 'boardStubWant cancels pending backoff timer and fetches immediately');
  assert.equal(w3.ctx.stubSt().idle, false);
  w3.runTimers(); // stale backoff timer must be a no-op
  await flush();
  assert.equal(w3.calls.fetches.length, 2, 'cancelled backoff timer does not double-fire');
  assert.equal(stub(w3.nodes[9]), false);

  // (4) More than 12 wanted stubs immediately fetch the second batch without requestIdleCallback.
  const w4 = world(many(15), 0, { raf: true });
  let idleCalls4 = 0;
  w4.ctx.requestIdleCallback = () => { idleCalls4++; return 1; };
  for (const n of w4.nodes) w4.ctx.stubSt().want.add(w4.ctx.topicKey(n));
  w4.ctx.boardStubLoadAll();
  await flush();
  assert.equal(w4.calls.fetches.length, 2, 'remaining wanted stubs fetch immediately across batches');
  assert.equal(idleCalls4, 0, 'no idle wait between wanted batches');
});

test('STUB_SLICE_MS pacing defers virtualHydratePost overflow to next rAF slice', async () => {
  const w = world(many(6), 2, { raf: true, ledger: true });
  const c = w.ctx, postEvents = [];
  let refreshes = 0;
  c.virtualIsNearNode = () => true;
  c.bandBoard = sec => { postEvents.push('post:' + c.topicKey(sec)); w.clock.t += 4; };
  c.wbRail = { refresh() { refreshes++; postEvents.push('refresh'); } };
  w.runTimers();
  await flush();
  // Slice 1 (start=0, budgetEnd=6): mounts t2..t5 (0 ms), then post processes t2 (4 ms) + t3 (4 ms -> 8 ms >= 6 ms).
  // Remaining t4, t5 must defer to st.post with virtualPostPending intact.
  w.runFrame();
  assert.deepEqual(postEvents, ['post:t2', 'post:t3', 'refresh'], 'first slice stops virtualHydratePost at STUB_SLICE_MS');
  assert.equal(c.stubSt().post.length, 2, 't4 and t5 deferred to st.post');
  assert.equal(refreshes, 1);
  assert.equal(w.calls.frames.length, 1, 'next rAF scheduled for st.post overflow');
  // Slice 2 (start=8, budgetEnd=14): drains t4 (4 ms) + t5 (4 ms -> 16 ms).
  w.runFrame();
  assert.deepEqual(postEvents, ['post:t2', 'post:t3', 'refresh', 'post:t4', 'post:t5', 'refresh']);
  assert.equal(c.stubSt().post.length, 0);
  assert.equal(refreshes, 2);
  assert.equal(w.calls.frames.length, 0);
  // Budget already exhausted during mount defers ALL post items and skips wbRail.refresh.
  const w2 = world(many(4), 2, { raf: true, ledger: true });
  const c2 = w2.ctx;
  let r2 = 0;
  c2.virtualIsNearNode = () => true;
  const origHyd = c2.virtualHydrate;
  c2.virtualHydrate = (sec, opts) => { w2.clock.t += 4; return origHyd(sec, opts); };
  c2.wbRail = { refresh() { r2++; } };
  w2.runTimers();
  await flush();
  w2.runFrame();
  assert.equal(c2.stubSt().post.length, 2, 'exhausted mount budget defers all post items');
  assert.equal(r2, 0, 'wbRail.refresh skipped when 0 sections processed');
  w2.runFrame();
  assert.equal(c2.stubSt().post.length, 0, 'next frame drains deferred post items');
  assert.equal(r2, 1, 'wbRail.refresh runs once overflow drains');
});

test('stubFlushAsync skips BoardScroll.beginUpdate("stub-flush") when st.post overflows budget', async () => {
  const w = world(many(4), 2, { raf: true, ledger: true });
  const c = w.ctx, spans = recordStubSpans(w), begins = [], commits = [];
  c.BoardScroll = {
    beginUpdate(reason) { begins.push(reason); return { reason }; },
    commitUpdate(token) { commits.push(token && token.reason); },
  };
  const st = c.stubSession();
  st.post.push(w.nodes[2], w.nodes[3]);
  st.postImm.add(w.nodes[2]);
  c.virtualHydratePost = (list, opts) => {
    w.clock.t += 10;
    if (opts && Array.isArray(opts.overflow) && list.length > 1) opts.overflow.push(list[1]);
    return 1;
  };
  const flushPromise = c.stubFlushAsync({ cancelled: false });
  assert.equal(begins.length, 0, 'beginUpdate("stub-flush") skipped while st.post overflows');
  assert.equal(st.post.length, 1, 'remaining post item stays queued');
  const firstSpan = spans.find(s => s.op === 'boardStubFlush');
  assert.ok(firstSpan && firstSpan.count === 1, 'span reports postProcessed count');
  assert.equal(firstSpan.remaining, 1, 'remaining post item counted in span');
  await flush();
  await flushPromise;
  assert.equal(st.post.length, 0, 'continuation drains remaining st.post item');
  assert.ok(begins.includes('stub-flush'), 'tail/commit runs beginUpdate once st.post drains');
});

test('stubMiss ring is bounded CAP=64 privacy-safe and emits at most one summary console.warn', async () => {
  // Reading availability before session start must never initialize stubState.
  const idleW = world(names, 10);
  const pre = idleW.ctx.WsBoardStubAvailability([idleW.nodes[9]]);
  assert.equal(idleW.ctx.stubState, undefined, 'probe must not start a session');
  assert.deepEqual(JSON.parse(JSON.stringify(pre)), { unavailable: 0, flags: [false], stubMiss: { cap: 64, total: 0, dropped: 0, entries: [] } });

  // Use 32-char hex slug/hash to prove #598 privacy invariant holds everywhere.
  const hexSlug = 'deadbeef0123456789abcdef01234567';
  const hexHash = 'cafebabe89abcdef0123456789abcdef';
  const warns = [];
  const w = world([hexSlug], 0, { server: { [hexSlug]: hexHash } });
  w.nodes[0].setAttribute('data-th', '11111111111111111111111111111111');
  w.ctx.console = { warn: msg => warns.push(String(msg)) };

  // Background hash_mismatch records cleanly with zero warnings.
  w.runTimers();
  await flush();
  assert.equal(warns.length, 0, 'transient/bg mismatch emits no console.warn');
  const snap1 = w.ctx.WsBoardStubAvailability([w.nodes[0]]);
  assert.equal(snap1.stubMiss.total, 1);
  assert.equal(snap1.stubMiss.entries[0].reason, 'hash_mismatch');
  assert.equal(snap1.stubMiss.entries[0].httpStatus, 200);
  assert.equal(snap1.stubMiss.entries[0].hashMatched, false);
  assert.equal(snap1.stubMiss.entries[0].failed, false);
  assert.deepEqual(Object.keys(snap1.stubMiss.entries[0]).sort(), ['failed', 'hashMatched', 'httpStatus', 'reason', 'retryCount', 't']);

  // Transport failures: retries 1..3 emit 0 warns; 4th trips breaker with exactly 1 warn.
  w.ctx.fetch = url => {
    w.calls.fetches.push(url);
    return Promise.resolve({ ok: false, status: 503, json: () => Promise.resolve({}) });
  };
  w.ctx.boardStubWant(w.nodes[0]);
  await flush();
  for (let i = 0; i < 3; i++) {
    assert.equal(warns.length, 0, `transport retry ${i + 1} emits no console.warn`);
    w.runTimers();
    await flush();
  }
  assert.equal(warns.length, 1, 'circuit-breaker trip emits exactly one summary console.warn');
  // Calling boardStubWant again on the already-failed stub emits no extra warn.
  w.ctx.boardStubWant(w.nodes[0]);
  assert.equal(warns.length, 1, 'already-failed stub does not repeat console.warn');

  // Reconnect preserves ring evidence (does not wipe diagnostics).
  w.ctx.boardStubStreamOpen();
  const afterOpen = w.ctx.WsBoardStubAvailability([w.nodes[0]]);
  assert.ok(afterOpen.stubMiss.total >= 6, 'stream reopen retains miss ring diagnostics');
  assert.ok(afterOpen.stubMiss.entries.some(e => e.reason === 'http_error' && e.httpStatus === 503));
  assert.ok(afterOpen.stubMiss.entries.some(e => e.reason === 'circuit_breaker' && e.failed === true));

  // Verify circular O(1) CAP=64 bound and #598 privacy across all entries and warnings.
  for (let i = 0; i < 70; i++) {
    w.ctx.stubMissRecord(w.ctx.stubSt(), i % 2 ? 'omitted' : 'network_error', 0, false, i, false);
  }
  const capped = w.ctx.WsBoardStubAvailability([w.nodes[0]]).stubMiss;
  assert.equal(capped.cap, 64);
  assert.equal(capped.entries.length, 64);
  assert.equal(capped.total, afterOpen.stubMiss.total + 70);
  assert.equal(capped.dropped, capped.total - 64);
  const serialized = JSON.stringify({ capped, warns });
  assert.equal(serialized.includes(hexSlug), false, 'no raw topic slug leaked');
  assert.equal(serialized.includes(hexHash), false, 'no raw server hash leaked');
  assert.equal(/[0-9a-f]{32,}/i.test(serialized), false, 'no >=32-char hex string leaked');

  // Session reset clears the ring cleanly.
  w.ctx.stubSessionReset();
  const afterReset = w.ctx.WsBoardStubAvailability([w.nodes[0]]).stubMiss;
  assert.deepEqual(JSON.parse(JSON.stringify(afterReset)), { cap: 64, total: 0, dropped: 0, entries: [] });
});

test('stubSessionReset cancels pending idle timers and boardStubSchedule rebinds on new session', async () => {
  const w = world(['t1', 't2'], 0, { raf: true });
  const c = w.ctx;
  assert.ok(w.calls.timers.length > 0, 'initial stubs armed idle timer');
  const stBefore = c.stubSt();
  assert.equal(stBefore.idle, true);
  assert.ok(stBefore.idleTimer, 'idle timer handle recorded');
  c.stubSessionReset();
  assert.equal(c.stubState, undefined, 'stubSessionReset clears stubState');
  assert.equal(stBefore.idle, false, 'stubSessionReset clears idle flag');
  assert.equal(stBefore.idleTimer, 0, 'stubSessionReset clears idleTimer handle');
  // Firing any stale timer callback after reset must not trigger a fetch.
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 0, 'cancelled idle timer does not fetch after stubSessionReset');
  // Scheduling again creates fresh state bound to current generation and fetches cleanly.
  c.boardStubSchedule(0);
  assert.notEqual(c.stubState, undefined);
  assert.equal(c.stubState.gen, c.BoardViewport.generation());
  w.runTimers();
  await flush();
  assert.equal(w.calls.fetches.length, 1, 'freshly scheduled stub fetch runs after session boot');
});

test('deferred virtualHydratePost skips topics that were re-collapsed to data-wb-virtual', () => {
  const reconcileSrc = readAssetSource('wsdashboard', 'dashboard-board-virtual-reconcile.js');
  const m = reconcileSrc.match(/^  function virtualHydratePost\([\s\S]*?^  \}/m);
  assert.ok(m, 'found virtualHydratePost');
  const decorated = [], refreshed = [];
  const pending = new Set();
  const makeSec = (k, virtual) => ({
    isConnected: true,
    hasAttribute: a => a === 'data-wb-virtual' && virtual,
    _k: k,
  });
  const liveSec = makeSec('live', false);
  const collapsedSec = makeSec('collapsed', true);
  pending.add(liveSec);
  pending.add(collapsedSec);
  const ctx = {
    virtualPostPending: pending,
    topicKey: s => s._k,
    bandBoard: s => decorated.push('band:' + s._k),
    mountFramesPaced: s => decorated.push('mount:' + s._k),
    fmtTimes() {},
    virtualRefreshTopic: s => refreshed.push(s._k),
    window: {},
  };
  vm.createContext(ctx);
  vm.runInContext(m[0], ctx);
  const processed = ctx.virtualHydratePost([collapsedSec, liveSec], { deferred: true });
  assert.equal(processed, 1, 'only still-hydrated section processed');
  assert.deepEqual(decorated, ['band:live', 'mount:live'], 're-collapsed topic skips bandBoard and mountFramesPaced');
  assert.deepEqual(refreshed, ['live']);
  assert.equal(pending.size, 0, 'both sections removed from virtualPostPending');
});

test('unmountFrames releases doc-frame placeholder watchers and re-hydration with wbNear===true re-bands and mounts', () => {
  const framesSrc = readAssetSource('wsdashboard', 'dashboard-frames.js');
  const reconcileSrc = readAssetSource('wsdashboard', 'dashboard-board-virtual-reconcile.js');
  const extract = (src, name) => {
    const m = src.match(new RegExp('^  function ' + name + '\\([\\s\\S]*?^  \\}', 'm'));
    assert.ok(m, 'found ' + name);
    return m[0];
  };
  const watches = new Map();
  const retired = [], mounted = [];
  let nextTimerId = 1;
  const timers = new Map();
  const makePlaceholder = (sec) => {
    const p = {
      tagName: 'DIV', nodeType: 1, isConnected: true, parentNode: sec,
      attrs: { 'data-srcdoc': '<p>doc</p>' },
      hasAttribute(a) { return a in this.attrs; },
      getAttribute(a) { return this.attrs[a] ?? null; },
      closest(sel) { return sel === 'section.topic[data-topic]' ? sec : null; },
    };
    return p;
  };
  const sec = {
    tagName: 'SECTION', nodeType: 1, isConnected: true, parentNode: null,
    wbBand: [{ unwatch() {} }, { unwatch() {} }],
    wbNear: true,
    _placeholders: [],
    hasAttribute: () => false,
    getAttribute: a => (a === 'data-topic' ? 'T03' : null),
    matches: sel => sel === 'section.topic[data-topic]',
    closest: sel => (sel === 'section.topic[data-topic]' ? sec : null),
  };
  const oldP = makePlaceholder(sec);
  sec._placeholders.push(oldP);

  const ctx = {
    shHidden: false, shStaged: false, mpend: null,
    mountList: [], mountTask: false, mountTimer: 0, mountGen: 1,
    topicNear: { T03: true }, NEAR: '100%',
    doc: { activeElement: null },
    performance: { now: () => 0 },
    setTimeout(fn) { const id = nextTimerId++; timers.set(id, fn); return id; },
    clearTimeout(id) { timers.delete(id); },
    q(sel, root) {
      if (sel.includes('iframe.doc-frame')) return [];
      if (sel.includes('div.doc-frame')) return (root === sec ? sec._placeholders : []).slice();
      return [];
    },
    convoFramesSync() {},
    convoFrame: () => false,
    frameInOverviewPreview: () => false,
    frameShown: p => p.isConnected,
    boardBands: () => true,
    bandTopic() {},
    cvWatch() {},
    boardLandingRetire(p) { retired.push(p); },
    mountFrame(p) {
      mounted.push(p);
      ctx.frameUnband(p);
      p.tagName = 'IFRAME';
      sec._placeholders = sec._placeholders.filter(x => x !== p);
      return p;
    },
    virtualPostPending: new Set(),
    topicKey: s => s.getAttribute('data-topic'),
    fmtTimes() {},
    virtualRefreshTopic() {},
    window: {
      wbHistory: {
        bands: true,
        watch(el, opts) {
          const h = { el, opts, unwatched: false, unwatch() { this.unwatched = true; watches.delete(el); } };
          watches.set(el, h);
          return h;
        },
      },
    },
  };
  vm.createContext(ctx);
  for (const name of ['mountFramesPaced', 'mountSlice', 'frameNear', 'frameOwnNear', 'frameUnband', 'frameBand', 'bandBoard', 'unmountFrames']) {
    vm.runInContext(extract(framesSrc, name), ctx);
  }
  vm.runInContext(extract(reconcileSrc, 'virtualHydratePost'), ctx);

  // 1. Watching placeholder then collapsing via unmountFrames drops watcher + retires landing (4633d1eecd).
  ctx.mountFramesPaced(sec);
  assert.equal(watches.has(oldP), true, 'placeholder registered frame band watcher');
  assert.equal(mounted.length, 0, 'awaits own band report before mounting');
  ctx.unmountFrames(sec);
  assert.equal(watches.has(oldP), false, 'unmountFrames unwatches div.doc-frame[data-srcdoc]');
  assert.equal(oldP.wbFrameBand, null);
  assert.equal('wbFrameNear' in oldP, false);
  assert.deepEqual(retired, [oldP], 'unmountFrames retires pending landing placeholder');

  // 2. Re-hydrating non-immediately while sec.wbBand and sec.wbNear===true remain set re-bands and mounts fresh placeholder.
  const freshP = makePlaceholder(sec);
  sec._placeholders = [freshP];
  ctx.virtualHydratePost([sec], { immediate: false });
  assert.equal(watches.has(freshP), true, 're-hydration re-registers frame band watcher despite existing sec.wbBand');
  watches.get(freshP).opts.onChange({ visible: true, rect: { width: 300, height: 240 } });
  for (const [id, fn] of Array.from(timers.entries())) { timers.delete(id); fn(); }
  assert.deepEqual(mounted, [freshP], 'fresh placeholder mounts cleanly after re-hydration');
  assert.equal(watches.has(freshP), false, 'mounted iframe drops its placeholder band watcher');
});

test('aborted virtualCollapse with no collapsible children does not unmount live topic frames', () => {
  const w = world(['t0'], 1);
  let unmounted = 0;
  w.ctx.unmountFrames = () => { unmounted++; };
  const sec = w.nodes[0];
  // Remove body so only .tophead remains (nothing collapsible).
  while (sec.children.length > 1) sec.removeChild(sec.children[sec.children.length - 1]);
  assert.equal(w.ctx.virtualCollapse(sec), false, 'head-only topic aborts collapse');
  assert.equal(unmounted, 0, 'aborted collapse does not call unmountFrames on live topic');
});
