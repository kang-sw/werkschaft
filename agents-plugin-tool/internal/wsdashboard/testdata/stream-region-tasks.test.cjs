const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
function world() {
  const frames = [], resets = [], applied = [], hashes = {};
  const c = { hiddenRegions: {}, hidden: false, skew: false,
    pageHidden: () => c.hidden, tlHold() {}, doc: { addEventListener() {} },
    onSessionReset: f => resets.push(f), sessionRaf: f => frames.push(f),
    applyRegions: evs => evs.forEach(e => { applied.push(e.name + ':' + e.hash); hashes[e.name] = e.hash; }),
    streamConnected: true, streamBaselines: {} };
  vm.createContext(c);
  const source = fs.readFileSync(path.join(__dirname, '../assets/dashboard-stream.js'), 'utf8');
  vm.runInContext(source.slice(source.indexOf('  var pendingRegions ='), source.indexOf('  var lastBootId =')), c);
  return { c, frames, applied, hashes, reset: () => resets.forEach(f => f()),
    task: () => frames.shift()?.(), queue: (name, hash) => c.queueRegionApply({ name, hash, html: hash }) };
}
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
