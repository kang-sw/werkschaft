const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
function world() {
  const frames = [], resets = [], applied = [], hashes = {};
  const c = { hiddenRegions: {}, hidden: false, skew: false,
    pageHidden: () => c.hidden, tlHold() {}, doc: { addEventListener() {} },
    onSessionReset: f => resets.push(f), sessionRaf: f => frames.push(f),
    applyRegions: evs => evs.forEach(e => { applied.push(e.name + ':' + e.hash); hashes[e.name] = e.hash; }),
    streamConnected: true, streamBaselines: {} };
  vm.createContext(c);
  const source = readAssetSource('wsdashboard', 'dashboard-stream.js');
  vm.runInContext(source.slice(source.indexOf('  var pendingRegions ='), source.indexOf('  var lastBootId =')), c);
  c.tlCount = c.tlShown = () => {};
  const swap = fs.readFileSync(path.join(__dirname, '../assets/dashboard-session-swap.js'), 'utf8');
  vm.runInContext(swap.slice(swap.indexOf('  function showRegions('), swap.indexOf('  // holdsDraft')), c);
  return { c, frames, applied, hashes, reset: () => resets.forEach(f => f()),
    task: () => frames.shift()?.(), queue: (name, hash) => c.queueRegionApply({ name, hash, html: hash }) };
}
for (const order of [['board', 'entries'], ['entries', 'board']]) {
  test(`reveal ${order.join('/')} yields across frame turns despite repeated visibility delivery`, () => {
    const w = world();
    order.forEach(name => { w.c.hiddenRegions[name] = { hash: 'held', html: name }; });
    w.c.showRegions();
    // Visibility, companion relay and shown handlers can repeat in this same turn.
    w.c.showRegions(); w.c.showRegions(); w.c.showRegions();
    assert.deepEqual(w.applied, []);
    assert.equal(w.frames.length, 1);
    w.task();
    assert.deepEqual(w.applied, [order[0] + ':held']);
    assert.equal(w.frames.length, 1);
    w.queue(order[1], 'live');
    w.c.showRegions();
    assert.deepEqual(w.applied, [order[0] + ':held']);
    w.task();
    assert.deepEqual(w.applied, [order[0] + ':held', order[1] + ':live']);
    assert.equal(w.frames.length, 0);
  });
  test(`reveal ${order.join('/')} rehide and reset invalidate old frame callbacks`, () => {
    const w = world();
    order.forEach(name => { w.c.hiddenRegions[name] = { hash: 'old', html: name }; });
    w.c.showRegions(); w.task();
    w.c.hidden = true; w.c.pendingVisibility();
    w.task();
    assert.deepEqual(w.applied, [order[0] + ':old']);
    assert.equal(w.c.hiddenRegions[order[1]].hash, 'old');
    w.c.hidden = false; w.c.showRegions();
    assert.deepEqual(w.applied, [order[0] + ':old', order[1] + ':old']);
    w.queue('board', 'stale'); w.queue('entries', 'stale');
    w.reset(); w.queue('board', 'new');
    w.task();
    assert.equal(w.applied.length, 2);
    w.task();
    assert.deepEqual(w.applied.slice(2), ['board:new']);
  });
}
test('single reveal and explicit consumer barriers install synchronously without duplicate frames', () => {
  const w = world();
  w.c.hiddenRegions.board = { hash: 'one', html: 'one' };
  w.c.showRegions();
  assert.deepEqual(w.applied, ['board:one']);
  assert.equal(w.frames.length, 0);
  const source = readAssetSource('wsdashboard', 'dashboard-stream.js');
  const at = source.indexOf('    function onRegion(ev)');
  vm.runInContext(source.slice(at, source.indexOf('\n    }\n', at) + 6), w.c);
  const connectAt = source.indexOf('  function connect(withoutBoard)');
  vm.runInContext(source.slice(connectAt, source.indexOf('\n  }\n', connectAt) + 4), w.c);
  Object.assign(w.c, { current: () => true, assetsSkewed: false, migrationPlaceholder: false, worktree: '', mode: 'live',
    modeChanged: () => assert.equal(w.applied.at(-1), 'entries:mode'), syncBadge() {}, window: {},
    wsApplyDisabledHarnessBadgesInUpdates() {},
    connectPending: null, boardResyncManual: false, boardResyncEpoch: null });
  for (const barrier of ['mode', 'reconnect', 'DOM']) {
    w.queue('board', barrier); w.queue('entries', barrier);
    if (barrier === 'mode') w.c.onRegion({ name: 'mode', html: 'history', hash: 'mode' });
    else if (barrier === 'reconnect') w.c.connect();
    else w.c.flushRegionApplies();
    assert.deepEqual(w.applied.slice(-2), ['board:' + barrier, 'entries:' + barrier]);
    const count = w.applied.length;
    while (w.frames.length) w.task();
    assert.equal(w.applied.length, count);
  }
});
test('skipped equal-hash and lazy applies release only their own title previews', () => {
  const w = world(), counts = [];
  Object.assign(w.c, {
    TL_REGIONS: { board: 1, tree: 1, convlive: 1 },
    tlHeld: { board: { count: 2 }, tree: { count: 3 }, convlive: { count: 5 } },
    boardReturnTimer: 0, boardPending: {}, boardReturnApply() {}, boardRelease: false,
    boardSeen: {}, boardOwn: {}, boardImmediate: {}, boardUserCloses: new Map(),
    boardFailed: null, boardLatest: null, boardRendered: null,
    streamInputResolve: (name, hash, html) => html, keyedInputDropNodes() {},
    region: () => ({ getAttribute: () => 'same' }),
    treeLazyDrop: () => true,
    tlCount: () => counts.push(Object.values(w.c.tlHeld).reduce((sum, p) => sum + p.count, 0))
  });
  const source = readAssetSource('wsdashboard', 'dashboard-board.js');
  const extract = name => {
    const at = source.indexOf('  function ' + name + '(');
    assert.ok(at >= 0);
    return source.slice(at, source.indexOf('\n  }\n', at) + 4);
  };
  vm.runInContext(['prepareSwap', 'boardSwapIsolated', 'applyRegions'].map(extract).join('\n'), w.c);
  w.queue('board', 'same'); w.queue('tree', 'lazy'); w.queue('convlive', 'same');
  w.task();
  assert.deepEqual(Object.keys(w.c.tlHeld), ['tree', 'convlive']);
  assert.deepEqual(counts, [8]);
  w.task();
  assert.deepEqual(Object.keys(w.c.tlHeld), ['convlive']);
  assert.deepEqual(counts, [8, 5]);
  w.task();
  assert.deepEqual(Object.keys(w.c.tlHeld), []);
  assert.deepEqual(counts, [8, 5, 0]);
});
test('burst applies regions in arrival order, one per task, preserving pending hashes', () => {
  const w = world(); w.queue('entries', 'e1'); w.queue('tree', 't1'); w.queue('panels', 'p1');
  assert.deepEqual(w.applied, []); w.task(); assert.deepEqual(w.applied, ['entries:e1']);
  w.queue('tree', 't2');
  w.task(); assert.deepEqual(w.applied, ['entries:e1', 'panels:p1']);
  w.task(); assert.deepEqual(w.applied, ['entries:e1', 'panels:p1', 'tree:t2']);
  assert.deepEqual(w.hashes, { entries: 'e1', panels: 'p1', tree: 't2' });
});
test('swap mid-burst cancels the remainder', () => {
  const w = world(); w.queue('tree', 'old'); w.queue('entries', 'old'); w.task(); w.reset();
  w.queue('panels', 'new'); while (w.frames.length) w.task();
  assert.deepEqual(w.applied, ['tree:old', 'panels:new']);
});
test('explicit barriers drain all regions and invalidate the scheduled callback', () => {
  const w = world(); w.queue('tree', 't'); w.queue('entries', 'e'); w.c.flushRegionApplies();
  while (w.frames.length) w.task(); assert.deepEqual(w.applied, ['tree:t', 'entries:e']);
});
test('hide mid-burst holds the remaining regions without writing DOM', () => {
  const w = world(); w.queue('tree', 't'); w.queue('entries', 'e'); w.task();
  w.c.hidden = true; w.c.pendingVisibility(); while (w.frames.length) w.task();
  assert.deepEqual(w.applied, ['tree:t']); assert.equal(w.c.hiddenRegions.entries.hash, 'e');
});

test('board force follows newer hidden input and reveal coalescing without changing other regions', () => {
  const w = world(), events = [], apply = w.c.applyRegions;
  w.c.applyRegions = evs => { events.push(...evs); apply(evs); };
  w.c.queueRegionApply({ name: 'board', hash: 'snapshot', html: 'snapshot', forced: true });
  // A hidden reception can precede the visibility listener moving the queue.
  w.c.hidden = true;
  w.c.hiddenRegions.board = { hash: 'hidden-newer', html: 'hidden-newer' };
  w.c.hiddenRegions.entries = { hash: 'entries', html: 'entries' };
  w.c.holdPendingRegions();
  assert.equal(w.c.hiddenRegions.board.hash, 'hidden-newer', 'newest held input wins');
  assert.equal(w.c.hiddenRegions.board.forced, true, 'pending intent survives hidden replacement');
  assert.deepEqual(w.c.hiddenRegions.entries, { hash: 'entries', html: 'entries' });
  w.c.hidden = false;
  w.c.showRegions();
  const latest = { topics: {} };
  w.c.queueRegionApply({ name: 'board', hash: 'latest', html: latest });
  while (w.frames.length) w.task();
  assert.deepEqual(w.applied, ['entries:entries', 'board:latest']);
  assert.deepEqual(Object.keys(events[0]), ['name', 'hash', 'html'], 'unrelated event shape unchanged');
  assert.equal(events[1].forced, true);
  assert.equal(latest.forced, true, 'JSON and canonical object inputs reach staging with force');
});

test('session reset drops queued board refresh intent before the next session applies', () => {
  const w = world(), events = [], apply = w.c.applyRegions;
  w.c.applyRegions = evs => { events.push(...evs); apply(evs); };
  w.c.queueRegionApply({ name: 'board', hash: 'old', html: 'old', forced: true });
  w.reset();
  w.queue('board', 'new');
  while (w.frames.length) w.task();
  assert.deepEqual(w.applied, ['board:new']);
  assert.equal(events.length, 1);
  assert.equal(events[0].forced, undefined);
});

test('fragment resumes only complete immutable inputs and reset drops the seed', () => {
  const c = { treeInputFull: html => ({ html }), entryInputFull: html => ({ html }), panelInputFull: html => ({ html }), hiddenRegions: {} };
  vm.createContext(c);
  vm.runInContext(fs.readFileSync(path.join(__dirname, '../assets/dashboard-stream-input.js'), 'utf8'), c);
  const regions = { tree: { h: 't', html: '<div data-lazy-tree="1"></div>' }, entries: { h: 'e', html: '<div data-trimmed="40"></div>' }, panels: { h: 'p', html: '<details>canonical</details>' } };
  c.streamInputSeedFragment(regions);
  regions.panels.html = 'mutated live';
  assert.equal(c.streamBaselines.panels.html, '<details>canonical</details>');
  assert.deepEqual(Array.from(c.streamInputReconnect('tree.t,entries.e,panels.p', ['tree','entries','panels'])), ['panels']);
  c.streamConnected = false; c.streamBaselines = Object.create(null);
  c.streamInputSeedFragment({ entries: { h: 'e2', html: '<div>complete</div>' } });
  assert.deepEqual(Array.from(c.streamInputReconnect('entries.e2,panels.p', ['entries','panels'])), ['entries']);
});
