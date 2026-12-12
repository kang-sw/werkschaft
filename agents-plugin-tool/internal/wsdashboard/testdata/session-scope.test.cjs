// Offline VM contract only: no server, browser, executable probe or child process.
// dashboard-session-scope.js: what a session starts is disposed of, newest
// first, exactly once, at the reset before the next session boots.
const assert = require('node:assert/strict');
const test = require('node:test');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

function scope() {
  const timers = new Map();
  let next = 0;
  const context = vm.createContext({
    setInterval(fn, ms) { const id = ++next; timers.set(id, { fn, ms, kind: 'interval' }); return id; },
    clearInterval(id) { timers.delete(id); },
    setTimeout(fn, ms) { const id = ++next; timers.set(id, { fn, ms, kind: 'timeout' }); return id; },
    clearTimeout(id) { timers.delete(id); },
    requestAnimationFrame(fn) { const id = ++next; timers.set(id, { fn, kind: 'raf' }); return id; },
    cancelAnimationFrame(id) { timers.delete(id); },
    AbortController,
  });
  context.window = context;
  vm.runInContext('(function () {' + readAssetSource('wsdashboard', 'dashboard-session-scope.js') +
    '\nthis.api = { sessionScoped, sessionInterval, sessionTimeout, sessionRaf, sessionObserve, sessionOn, sessionAbort, sessionDispose,' +
    ' onSessionReset, onSessionBoot, sessionCurrent, sessionRun, hooks: function () { return [sessionResetHooks, sessionBootHooks]; },' +
    ' bump: function () { sessionEpoch++; }, size: function () { return sessionScope.length; } };\n}).call(this);', context);
  return { api: context.api, timers };
}

test('a reset disposes of every registration newest first, once', () => {
  const { api, timers } = scope();
  const order = [];
  api.sessionScoped(() => order.push('a'));
  api.sessionInterval(() => {}, 1000);
  api.sessionTimeout(() => {}, 50);
  api.sessionRaf(() => {});
  const observer = { disconnected: 0, disconnect() { this.disconnected++; } };
  assert.equal(api.sessionObserve(observer), observer);
  const target = { added: [], removed: [], addEventListener(t, fn) { this.added.push(t); }, removeEventListener(t, fn) { this.removed.push(t); } };
  api.sessionOn(target, 'scroll', () => {});
  const ctl = api.sessionAbort();
  api.sessionScoped(() => order.push('b'));
  assert.equal(timers.size, 3);
  assert.deepEqual(target.added, ['scroll']);
  assert.equal(api.sessionDispose(), 8);
  assert.deepEqual(order, ['b', 'a']);
  assert.equal(timers.size, 0);
  assert.equal(observer.disconnected, 1);
  assert.deepEqual(target.removed, ['scroll']);
  assert.equal(ctl.signal.aborted, true);
  assert.equal(api.size(), 0);
  assert.equal(api.sessionDispose(), 0, 'a second reset has nothing left');
  assert.deepEqual(order, ['b', 'a']);
});

test('an early disposal is skipped at the reset, and a failure blocks no other', () => {
  const { api } = scope();
  let runs = 0, after = 0;
  const early = api.sessionScoped(() => runs++);
  early();
  early();
  api.sessionScoped(() => after++);
  api.sessionScoped(() => { throw new Error('boom'); });
  api.sessionDispose();
  assert.equal(runs, 1);
  assert.equal(after, 1);
  assert.equal(api.sessionScoped(null), null, 'a non-function is not registered');
  assert.equal(api.size(), 0);
});

test('registrations after a reset belong to the next session', () => {
  const { api, timers } = scope();
  api.sessionInterval(() => {}, 1000);
  api.sessionDispose();
  api.sessionInterval(() => {}, 1000);
  assert.equal(timers.size, 1);
  api.sessionDispose();
  assert.equal(timers.size, 0);
});

test('a fired timeout or frame leaves the list; one pending stays until the reset', () => {
  const { api, timers } = scope();
  const ran = [];
  const fire = id => { const t = timers.get(id); timers.delete(id); t.fn(7); };
  const a = api.sessionTimeout(() => ran.push('a'), 10);
  const b = api.sessionRaf(t => ran.push('b' + t));
  api.sessionTimeout(() => ran.push('c'), 10);
  assert.equal(api.size(), 3);
  fire(a);
  fire(b);
  assert.deepEqual(ran, ['a', 'b7']);
  assert.equal(api.size(), 1, 'only the pending timeout is left');
  for (let i = 0; i < 50; i++) fire(api.sessionTimeout(() => {}, 1));
  assert.equal(api.size(), 1, 'many fired timers never grow the list');
  assert.equal(api.sessionDispose(), 1);
  assert.equal(timers.size, 0);
});

test('hooks outlive resets, and a check holds only until the next one', () => {
  const { api } = scope();
  const ran = [];
  api.onSessionReset(() => ran.push('reset'));
  api.onSessionReset(() => { throw new Error('boom'); });
  api.onSessionReset(() => ran.push('reset2'));
  api.onSessionBoot(() => ran.push('boot'));
  api.onSessionBoot('not a function');
  const [resets, boots] = api.hooks();
  assert.equal(resets.length, 5);
  assert.equal(boots.length, 1);
  api.sessionRun(resets);
  api.sessionRun(resets);
  api.sessionRun(boots);
  assert.deepEqual(ran, ['reset', 'reset2', 'reset', 'reset2', 'boot']);
  const current = api.sessionCurrent();
  assert.equal(current(), true);
  api.bump();
  assert.equal(current(), false, 'an answer started before a reset is late');
  assert.equal(api.sessionCurrent()(), true);
});
