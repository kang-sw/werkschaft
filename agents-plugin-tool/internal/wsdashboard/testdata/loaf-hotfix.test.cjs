const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const asset = name => fs.readFileSync(path.join(__dirname, '../assets', name), 'utf8');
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
  for (const file of ['dashboard.css', 'dashboard-home-rail.css', 'dashboard-rail.css', 'dashboard-composer.css']) {
    assert.doesNotMatch(asset(file), /rpop-open/);
  }
});
test('stub settle encloses hydration and reconcile in one transaction, even on failure', () => {
  const calls = [];
  const ctx = { BoardScroll: { beginUpdate: why => { calls.push(why); return 42; }, commitUpdate: token => calls.push(token) },
    virtualHydrate: (...args) => { assert.equal(args.length, 1); calls.push('hydrate'); },
    virtualReconcile: () => calls.push('reconcile'), stubSt: () => ({}) };
  vm.createContext(ctx);
  vm.runInContext(fn(asset('dashboard-board-stub.js'), 'stubSettle'), ctx);
  ctx.stubSettle([{}, {}]);
  assert.deepEqual(calls, ['stub-settle', 'hydrate', 'hydrate', 'reconcile', 42]);
  ctx.virtualHydrate = () => { throw Error('failure'); };
  assert.throws(() => ctx.stubSettle([{}]), /failure/);
  assert.equal(calls.at(-1), 42);
});
