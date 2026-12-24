// Runs the real railBarQueue/railBarSync from dashboard-rail.js against a fake
// rail, #rlist, requestAnimationFrame and ResizeObserver. The default card rail
// reads --rail-list-scrollbar for its right gutter, so the measurement has to
// follow overflow appearing and disappearing, resizes and #rlist replacement.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = require('./testdata/asset-source.cjs').readAssetSource('wsdashboard', 'dashboard-rail.js');
function fn(name) {
  const start = source.indexOf('  function ' + name + '(');
  assert.ok(start >= 0, name);
  return source.slice(start, source.indexOf('\n  }', start) + 4);
}
const stateLine = source.match(/^ {2}var railBarRaf = 0[^\n]*$/m);
assert.ok(stateLine, 'railBar state declaration');

function world({ raf = true, observer = true } = {}) {
  const frames = new Map(), observers = [], writes = [];
  let seq = 0;
  const style = {
    values: new Map(),
    getPropertyValue(k) { return this.values.get(k) || ''; },
    setProperty(k, v) { this.values.set(k, v); writes.push([k, v]); },
  };
  const rail = { style };
  const list = (offsetWidth, clientWidth) => ({ offsetWidth, clientWidth });
  const lists = { rlist: list(280, 280) };
  const c = { region: () => rail, $: id => lists[id] || null, Math };
  if (raf) {
    c.requestAnimationFrame = f => { frames.set(++seq, f); return seq; };
  }
  if (observer) {
    c.ResizeObserver = class {
      constructor(cb) { this.cb = cb; this.targets = []; this.disconnected = false; observers.push(this); }
      observe(el) { this.targets.push(el); }
      disconnect() { this.disconnected = true; }
    };
  }
  vm.createContext(c);
  vm.runInContext(stateLine[0], c);
  ['railBarSync', 'railBarQueue'].forEach(n => vm.runInContext(fn(n), c));
  return {
    c, rail, lists, observers, writes, frames,
    frame() { const fs = [...frames.values()]; frames.clear(); fs.forEach(f => f()); },
    var: () => style.getPropertyValue('--rail-list-scrollbar'),
  };
}

test('rail scrollbar: init measures a classic scrollbar once per frame and observes #rlist', () => {
  const w = world();
  w.lists.rlist = { offsetWidth: 280, clientWidth: 265 };
  w.c.railBarQueue();
  w.c.railBarQueue();
  w.c.railBarQueue();
  assert.equal(w.frames.size, 1, 'queued triggers coalesce into one frame');
  assert.equal(w.observers.length, 1);
  assert.deepEqual(w.observers[0].targets, [w.lists.rlist]);
  assert.equal(w.var(), '', 'no write before the frame');
  w.frame();
  assert.equal(w.var(), '15px');
  assert.deepEqual(w.writes, [['--rail-list-scrollbar', '15px']]);
});

test('rail scrollbar: an overlay scrollbar writes 0px, not nothing', () => {
  const w = world();
  w.c.railBarQueue(); w.frame();
  assert.equal(w.var(), '0px');
});

test('rail scrollbar: unchanged geometry is not rewritten', () => {
  const w = world();
  w.lists.rlist.clientWidth = 265;
  w.c.railBarQueue(); w.frame();
  w.c.railBarQueue(); w.frame();
  w.c.railBarQueue(); w.frame();
  assert.equal(w.writes.length, 1);
});

test('rail scrollbar: overflow appearing and disappearing updates the variable', () => {
  const w = world();
  w.c.railBarQueue(); w.frame();
  assert.equal(w.var(), '0px');
  w.lists.rlist.clientWidth = 265; // content grew past the viewport
  w.observers[0].cb([]); // the list's content box shrank: ResizeObserver delivery
  assert.equal(w.frames.size, 1);
  w.frame();
  assert.equal(w.var(), '15px');
  w.lists.rlist.clientWidth = 280; // collapsed back under the viewport
  w.observers[0].cb([]);
  w.frame();
  assert.equal(w.var(), '0px');
  assert.deepEqual(w.writes.map(x => x[1]), ['0px', '15px', '0px']);
  assert.equal(w.observers.length, 1, 'resizes reuse the observer');
});

test('rail scrollbar: a resize that changes the rail width re-measures', () => {
  const w = world();
  w.lists.rlist = { offsetWidth: 280, clientWidth: 265 };
  w.c.railBarQueue(); w.frame();
  w.lists.rlist = Object.assign(w.lists.rlist, { offsetWidth: 220, clientWidth: 205 });
  w.observers[0].cb([]); w.frame();
  assert.equal(w.var(), '15px');
  w.lists.rlist.clientWidth = 220;
  w.observers[0].cb([]); w.frame();
  assert.equal(w.var(), '0px');
});

test('rail scrollbar: replacing #rlist rebinds the observer and disconnects the old one', () => {
  const w = world();
  const first = w.lists.rlist;
  w.c.railBarQueue(); w.frame();
  w.c.railBarQueue(); w.frame();
  assert.equal(w.observers.length, 1, 'the same list keeps its observer');
  const second = { offsetWidth: 280, clientWidth: 265 };
  w.lists.rlist = second;
  w.c.railBarQueue();
  assert.equal(w.observers.length, 2);
  assert.equal(w.observers[0].disconnected, true);
  assert.equal(w.observers[1].disconnected, false);
  assert.deepEqual(w.observers[1].targets, [second]);
  assert.notEqual(second, first);
  w.frame();
  assert.equal(w.var(), '15px', 'the replacement list is the one measured');
  w.lists.rlist.clientWidth = 280;
  w.observers[1].cb([]); w.frame();
  assert.equal(w.var(), '0px');
});

test('rail scrollbar: a missing rail, list or style neither throws nor writes', () => {
  const w = world();
  w.c.railBarQueue();
  delete w.lists.rlist;
  assert.doesNotThrow(() => w.frame());
  assert.equal(w.writes.length, 0);
  w.lists.rlist = { offsetWidth: 280, clientWidth: 265 };
  w.rail.style = null;
  w.c.railBarQueue();
  assert.doesNotThrow(() => w.frame());
  assert.equal(w.writes.length, 0);
});

test('rail scrollbar: without ResizeObserver or rAF the rail swap path stays inert', () => {
  const noRO = world({ observer: false });
  noRO.lists.rlist.clientWidth = 265;
  assert.doesNotThrow(() => noRO.c.railBarQueue());
  assert.equal(noRO.observers.length, 0);
  noRO.frame();
  assert.equal(noRO.var(), '15px');
  const noRaf = world({ raf: false });
  assert.doesNotThrow(() => noRaf.c.railBarQueue());
  assert.equal(noRaf.observers.length, 0);
  assert.equal(noRaf.writes.length, 0);
});
