const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { between } = require('./between.cjs');
const source = name => fs.readFileSync(path.join(__dirname, '../assets', name + '.js'), 'utf8');
const tick = () => new Promise(setImmediate);

test('rail updates coalesce, flush on completion and have a fixed timeout', () => {
  const timers = new Map(); let id = 0;
  const c = vm.createContext({ shell: true, shOn: { swapping: 'b', el: { inert: true } },
    setTimeout(fn) { timers.set(++id, fn); return id; }, clearTimeout(id) { timers.delete(id); } });
  const s = source('dashboard-shell-host');
  vm.runInContext(between(s, '  var SH_SWAP_MS', '  async function shSwappable'), c);
  const applied = [], apply = (ev, flushed) => applied.push([ev.hash, flushed]);
  c.shRailDefer({ hash: 'a' }, apply); c.shRailDefer({ hash: 'b' }, apply);
  assert.equal(timers.size, 1); assert.equal(applied.length, 0);
  c.shRailFlush(); assert.deepEqual(applied, [['b', true]]); assert.equal(timers.size, 0);
  c.shRailDefer({ hash: 'c' }, apply); [...timers.values()][0]();
  assert.deepEqual(applied.at(-1), ['c', true]);
  c.shOn.swapping = null; c.shOn.el.inert = false;
  assert.equal(c.shRailDefer({ hash: 'd' }, apply), false);
});

test('closed cards wait for swap reveal and abandon stale sessions', async () => {
  const paint = [], timers = []; let fetches = 0, adopted = 0, current = true;
  const c = vm.createContext({ swapping: true, shStaged: true, rid: 'a',
    sessionCurrent: () => () => current, sessionTimeout: fn => timers.push(fn), sessionAfterPaint: fn => paint.push(fn),
    frag: () => ({ firstElementChild: {} }),
    fetch: async () => { fetches++; return { ok: true, json: async () => ({ html: 'cards' }) }; } });
  c.window = c;
  const s = source('dashboard-board-mount');
  vm.runInContext('var owner = {' + between(s, '        closed: function', '        adopted: function') + '};', c);
  c.owner.closed(1, () => { adopted++; }); assert.equal(fetches, 0);
  c.swapping = false; c.shStaged = false; timers.shift()(); paint.shift()(); await tick();
  assert.equal(fetches, 1); assert.equal(adopted, 0);
  paint.shift()(); assert.equal(adopted, 1);
  c.swapping = true; c.owner.closed(2, () => { adopted++; }); current = false;
  timers.shift()(); assert.equal(fetches, 1); assert.equal(adopted, 1);
});

test('between includes the start marker and excludes the end marker', () => {
  assert.equal(between('prefix <start>body<end> suffix', '<start>', '<end>'), '<start>body');
});

test('between diagnoses a missing start marker', () => {
  assert.throws(() => between('body<end>', '<start>', '<end>'), /missing start marker "<start>"/);
});

test('between diagnoses a missing end marker', () => {
  assert.throws(() => between('<start>body', '<start>', '<end>'), /missing end marker "<end>"/);
});

test('between diagnoses misordered markers', () => {
  assert.throws(() => between('<end>body<start>', '<start>', '<end>'), /end marker "<end>" precedes start marker "<start>"/);
});
