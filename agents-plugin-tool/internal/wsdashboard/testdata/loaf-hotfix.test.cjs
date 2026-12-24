const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const asset = name => (name === 'dashboard-rail-popovers.js' || name === 'dashboard-rail.css' || name === 'dashboard-composer.css' || name === 'dashboard-board-stub.js') ? require('./asset-source.cjs').readAssetSource('wsdashboard', name) : fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8');
function fn(src, name) {
  const start = src.indexOf('  function ' + name + '(');
  const end = src.indexOf('\n  function ', start + 1);
  return src.slice(start, end < 0 ? undefined : end);
}
test('popover settings refreshes controls without layout and measures before mutations', () => {
  const src = asset('dashboard-rail-popovers.js');
  const open = fn(src, 'railPopOpen');
  assert.doesNotMatch(open, /setLayout\(/);
  assert.ok(open.indexOf('getBoundingClientRect()') < open.indexOf('railPopClose(false)'));
  assert.match(open, /wsReadPhase/);
  assert.doesNotMatch(fn(src, 'railPopRootState'), /root\.classList/);
  for (const file of ['dashboard.css', 'dashboard-status.css', 'dashboard-user-alert.css', 'dashboard-home-rail.css', 'dashboard-rail.css', 'dashboard-composer.css']) {
    assert.doesNotMatch(asset(file), /rpop-open/);
  }
});
test('stub settle encloses hydration and reconcile in one transaction, even on failure', () => {
  const calls = [];
  const ctx = { BoardViewport: { generation: () => 1 }, stubSpan: () => null, stubEnd() {}, stubCurrent: () => true, BoardScroll: { beginUpdate: why => { calls.push(why); return 42; }, commitUpdate: token => calls.push(token) },
    virtualHydrate: (...args) => { assert.equal(args.length, 2); assert.deepEqual({ ...args[1] }, { deferPost: true }); calls.push('hydrate'); },
    virtualReconcile: () => calls.push('reconcile'), stubSt: () => ({ queue: [], settleSlice: 0 }) };
  ctx.window = ctx;
  vm.createContext(ctx);
  const src = asset('dashboard-board-stub.js');
  vm.runInContext(fn(src, 'stubHydrateMount') + '\n' + fn(src, 'stubSettle'), ctx);
  ctx.stubSettle([{}, {}]);
  assert.deepEqual(calls, ['stub-settle', 'hydrate', 'hydrate', 'reconcile', 42]);
  ctx.virtualHydrate = () => { throw Error('failure'); };
  assert.throws(() => ctx.stubSettle([{}]), /failure/);
  assert.equal(calls.at(-1), 42);
});

test('fold placement measures the constrained box on first open and after viewport growth', () => {
  let reads = [], writes = [], phase = 'read', measured = [];
  const style = { visibility: 'hidden' };
  const root = { clientWidth: 1000, clientHeight: 800 };
  const el = { style,
    get offsetWidth() { assert.equal(phase, 'read'); return parseFloat(style.width) || 400; },
    get offsetHeight() { assert.equal(phase, 'read'); return Math.min(1400, parseFloat(style.maxHeight) || root.clientHeight - 16); } };
  const btn = { getBoundingClientRect: () => ({ top: 100, bottom: 120, left: 0, right: 280 }) };
  const ctx = { root, window: {}, botBarEl: null,
    rp: { kind: 'fold', P: { el, focus() {} } }, railPopBtn: () => btn,
    railEl: { getBoundingClientRect: () => ({ left: 0, right: 280, width: 280 }) },
    wsReadPhase: f => reads.push(f), wsWritePhase: f => writes.push(f), WsRail: {} };
  vm.createContext(ctx);
  vm.runInContext(fn(asset('rail.js'), 'popPlace'), ctx);
  ctx.WsRail.popPlace = (...args) => { measured.push(args.slice(1, 3)); return ctx.popPlace(...args); };
  vm.runInContext(fn(asset('dashboard-rail-popovers.js'), 'railPopPlace'), ctx);
  const frame = () => {
    phase = 'read'; reads.splice(0).forEach(f => f());
    phase = 'write'; writes.splice(0).forEach(f => f());
    phase = 'read';
  };
  ctx.railPopPlace();
  assert.equal(measured.length, 0, 'never places with pre-constraint dimensions');
  frame(); frame();
  assert.deepEqual(measured[0], [268, 668]);
  assert.equal(style.top, '124px');
  assert.equal(style.visibility, '');
  root.clientHeight = 1100;
  ctx.railPopPlace(); frame(); frame();
  assert.deepEqual(measured[1], [268, 968], 'new cap allows the previously clamped box to grow');
  assert.equal(style.top, '124px');
});
