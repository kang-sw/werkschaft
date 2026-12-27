'use strict';
// leave-guard.cjs: the synchronous will-prevent-unload Leave/Stay handler,
// the one-shot leave mark, and the async confirm() of the healthy guard path.
const test = require('node:test');
const assert = require('node:assert/strict');
const { FakeWebContents } = require('./e1-fakes.cjs');
const { createLeaveGuard, STAY, LEAVE } = require('../electron/leave-guard.cjs');
const { translate } = require('../electron/i18n.cjs');
const { unload } = require('./main-harness.cjs');

function setup({ sync = () => STAY, async: answer = async () => ({ response: STAY }), parent = { id: 'window' } } = {}) {
  const syncCalls = [], asyncCalls = [], logs = [], released = [];
  const dialog = {
    showMessageBoxSync: (...args) => { syncCalls.push(args); return sync(...args); },
    showMessageBox: (...args) => { asyncCalls.push(args); return answer(...args); },
  };
  const guard = createLeaveGuard({
    dialog, log: (line) => logs.push(line), t: (key) => translate('en', key),
    parentFor: () => parent, release: (contents) => released.push(contents),
  });
  const contents = new FakeWebContents('http://127.0.0.1:1/');
  return { guard, contents, syncCalls, asyncCalls, logs, released };
}

test('Leave proceeds synchronously; the dialog asks Leave/Stay with Stay as default and cancel', () => {
  const s = setup({ sync: () => LEAVE });
  s.guard.attach(s.contents, { view: 'main' });
  assert.equal(unload(s.contents), true);
  assert.equal(s.syncCalls.length, 1);
  const [parent, options] = s.syncCalls[0];
  assert.deepEqual(parent, { id: 'window' });
  assert.deepEqual(options, {
    type: 'warning', title: 'Leave this page?', message: 'Some changes may not be saved. Leave anyway?',
    buttons: ['Stay', 'Leave'], defaultId: 0, cancelId: 0, noLink: true,
  });
  assert.deepEqual(s.released, []);
  assert.deepEqual(s.logs, []);
});

test('Stay, Esc, an unexpected answer and a throwing dialog all stay, release the page and log once', () => {
  const answers = [
    [() => STAY, /\(stay\)/],
    [() => 7, /answer 7/],
    [() => undefined, /answer undefined/],
    [() => { throw new Error('no display'); }, /dialog failed: no display/],
  ];
  for (const [sync, reason] of answers) {
    const s = setup({ sync });
    s.guard.attach(s.contents, { view: 'secondary' });
    assert.equal(unload(s.contents), false);
    assert.deepEqual(s.released, [s.contents]);
    assert.equal(s.logs.length, 1);
    assert.match(s.logs[0], /secondary/);
    assert.match(s.logs[0], reason);
  }
});

test('without a parent window the dialog is shown unparented', () => {
  const s = setup({ sync: () => LEAVE, parent: null });
  s.guard.attach(s.contents, { view: 'card' });
  assert.equal(unload(s.contents), true);
  assert.equal(s.syncCalls[0].length, 1);
  assert.equal(s.syncCalls[0][0].title, 'Leave this page?');
});

test('a destroyed contents is ignored', () => {
  const s = setup({ sync: () => LEAVE });
  s.guard.attach(s.contents);
  s.contents.destroyed = true;
  assert.equal(unload(s.contents), false);
  assert.equal(s.syncCalls.length, 0);
  assert.deepEqual(s.released, []);
});

test('a leave mark is consumed once without a dialog', () => {
  const s = setup();
  s.guard.attach(s.contents);
  s.guard.markLeave(s.contents);
  assert.equal(s.guard.marked(s.contents), true);
  assert.equal(unload(s.contents), true);
  assert.equal(s.syncCalls.length, 0);
  assert.equal(s.guard.marked(s.contents), false);
  // Consumed: the next veto asks again.
  assert.equal(unload(s.contents), false);
  assert.equal(s.syncCalls.length, 1);
});

test('a main-frame cross-document navigation clears the mark in both did-start-navigation signatures', () => {
  const s = setup();
  s.guard.attach(s.contents);
  const keeps = [
    [{ isMainFrame: false, isSameDocument: false }],
    [{ isMainFrame: true, isSameDocument: true }],
    [{}, 'http://x/', false, false],
    [{}, 'http://x/#a', true, true],
  ];
  for (const args of keeps) {
    s.guard.markLeave(s.contents);
    s.contents.emit('did-start-navigation', ...args);
    assert.equal(s.guard.marked(s.contents), true, JSON.stringify(args));
  }
  for (const args of [[{ isMainFrame: true, isSameDocument: false }], [{}, 'http://x/', false, true]]) {
    s.guard.markLeave(s.contents);
    s.contents.emit('did-start-navigation', ...args);
    assert.equal(s.guard.marked(s.contents), false, JSON.stringify(args));
  }
});

test('destroyed, render-process-gone and clear() drop the mark; a destroyed contents is never marked', () => {
  const s = setup();
  s.guard.attach(s.contents);
  s.guard.markLeave(s.contents);
  s.guard.clear(s.contents);
  assert.equal(s.guard.marked(s.contents), false);
  // A renderer lost between Leave and its unload: the next veto asks again.
  s.guard.markLeave(s.contents);
  s.contents.emit('render-process-gone', {}, { reason: 'crashed' });
  assert.equal(s.guard.marked(s.contents), false);
  assert.equal(unload(s.contents), false);
  assert.equal(s.syncCalls.length, 1);
  s.guard.markLeave(s.contents);
  s.contents.emit('destroyed');
  assert.equal(s.guard.marked(s.contents), false);
  s.contents.destroyed = true;
  s.guard.markLeave(s.contents);
  assert.equal(s.guard.marked(s.contents), false);
});

test('attach is idempotent per contents', () => {
  const s = setup({ sync: () => STAY });
  s.guard.attach(s.contents, { view: 'main' });
  s.guard.attach(s.contents, { view: 'main' });
  for (const event of ['will-prevent-unload', 'did-start-navigation', 'destroyed', 'render-process-gone']) {
    assert.equal(s.contents.listenerCount(event), 1, event);
  }
  unload(s.contents);
  assert.equal(s.syncCalls.length, 1);
  assert.doesNotThrow(() => s.guard.attach(null));
});

test('confirm() answers true only for Leave and fails closed with one log line naming the action', async () => {
  const leave = setup({ async: async () => ({ response: LEAVE }) });
  assert.equal(await leave.guard.confirm(leave.contents, { action: 'reload' }), true);
  assert.equal(leave.asyncCalls.length, 1);
  assert.deepEqual(leave.asyncCalls[0][1].buttons, ['Stay', 'Leave']);
  assert.deepEqual(leave.logs, []);

  const cases = [
    [async () => ({ response: STAY }), /reload cancelled \(stay\)/],
    [async () => ({ response: 3 }), /answer 3/],
    [async () => null, /answer undefined/],
    [async () => { throw new Error('gone'); }, /dialog failed: gone/],
    [() => { throw new Error('sync'); }, /dialog failed: sync/],
  ];
  for (const [answer, reason] of cases) {
    const s = setup({ async: answer });
    assert.equal(await s.guard.confirm(s.contents, { action: 'reload' }), false);
    assert.equal(s.logs.length, 1);
    assert.match(s.logs[0], reason);
    assert.deepEqual(s.released, [], 'confirm leaves releasing to its caller');
  }

  const closed = setup({ async: async () => ({ response: LEAVE }) });
  closed.contents.destroyed = true;
  assert.equal(await closed.guard.confirm(closed.contents, { action: 'reopen' }), false);
  assert.equal(closed.asyncCalls.length, 0);
  assert.match(closed.logs[0], /reopen cancelled \(page closed\)/);
});

test('the leave strings exist in both locales', () => {
  for (const key of ['common.leave', 'leave.title', 'leave.message']) {
    for (const locale of ['en', 'ko']) assert.notEqual(translate(locale, key), key, `${locale} ${key}`);
  }
  assert.equal(translate('ko', 'common.leave'), '떠나기');
});
