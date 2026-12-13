const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = name => fs.readFileSync(path.join(__dirname, '../assets', name + '.js'), 'utf8');
const tick = () => new Promise(setImmediate);

test('rail updates coalesce, flush on completion and have a fixed timeout', () => {
  const timers = new Map(); let id = 0;
  const c = vm.createContext({ shell: true, shOn: { swapping: 'b', el: { inert: true } },
    setTimeout(fn) { timers.set(++id, fn); return id; }, clearTimeout(id) { timers.delete(id); } });
  const s = source('dashboard-shell-host');
  vm.runInContext(s.slice(s.indexOf('  var SH_SWAP_MS'), s.indexOf('  async function shSwappable')), c);
  const applied = [], apply = (ev, flushed) => applied.push([ev.hash, flushed]);
  c.shRailDefer({ hash: 'a' }, apply); c.shRailDefer({ hash: 'b' }, apply);
  assert.equal(timers.size, 1); assert.equal(applied.length, 0);
  c.shRailFlush(); assert.deepEqual(applied, [['b', true]]); assert.equal(timers.size, 0);
  c.shRailDefer({ hash: 'c' }, apply); [...timers.values()][0]();
  assert.deepEqual(applied.at(-1), ['c', true]);
  c.shOn.swapping = null; c.shOn.el.inert = false;
  assert.equal(c.shRailDefer({ hash: 'd' }, apply), false);
});

test('hidden ticket map does no fetch or derivation, and keeps an in-flight response for opening', async () => {
  let open = false, finish, fetches = 0, derivations = 0;
  const c = vm.createContext({ isOpen: () => open, dockShown: () => false, busy: false, fetched: false, seq: 0,
    E: { refresh: {} }, G: null, rid: 'a', setState() {}, notice() {}, loaded() { derivations++; },
    fetch() { fetches++; return new Promise(resolve => { finish = resolve; }); } });
  const s = source('dashboard-ticketmap');
  vm.runInContext(s.slice(s.indexOf('    var pendingGraph'), s.indexOf('    function loaded(')), c);
  vm.runInContext(s.slice(s.indexOf('    function showView('), s.indexOf('    function layout(')), c);
  c.fetchGraph(false); assert.equal(fetches, 0);
  open = true; c.fetchGraph(false); assert.equal(fetches, 1);
  open = false; finish({ ok: true, json: async () => ({ nodes: [1] }) }); await tick();
  assert.equal(derivations, 0); assert.ok(c.pendingGraph);
  open = true; c.showView(); assert.equal(derivations, 1); assert.equal(c.pendingGraph, null);
});

test('closed cards wait for swap reveal and abandon stale sessions', async () => {
  const paint = [], timers = []; let fetches = 0, adopted = 0, current = true;
  const c = vm.createContext({ swapping: true, shStaged: true, rid: 'a',
    sessionCurrent: () => () => current, sessionTimeout: fn => timers.push(fn), sessionAfterPaint: fn => paint.push(fn),
    frag: () => ({ firstElementChild: {} }),
    fetch: async () => { fetches++; return { ok: true, json: async () => ({ html: 'cards' }) }; } });
  c.window = c;
  const s = source('dashboard-board-mount');
  vm.runInContext('var owner = {' + s.slice(s.indexOf('        closed: function'), s.indexOf('        adopted: function')) + '};', c);
  c.owner.closed(1, () => { adopted++; }); assert.equal(fetches, 0);
  c.swapping = false; c.shStaged = false; timers.shift()(); paint.shift()(); await tick();
  assert.equal(fetches, 1); assert.equal(adopted, 0);
  paint.shift()(); assert.equal(adopted, 1);
  c.swapping = true; c.owner.closed(2, () => { adopted++; }); current = false;
  timers.shift()(); assert.equal(fetches, 1); assert.equal(adopted, 1);
});
