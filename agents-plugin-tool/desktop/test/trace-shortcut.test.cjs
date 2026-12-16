'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { attachTraceShortcut } = require('../electron/trace-shortcut.cjs');
const { FakeWebContents } = require('./e1-fakes.cjs');

test('one trace toggle per physical Ctrl+F9 press, with repeat, blur, gating and disposal', () => {
  for (const view of ['dashboard', 'title strip', 'browser card']) {
    const contents = new FakeWebContents();
    let calls = 0, prevented = 0, allowed = true;
    const detach = attachTraceShortcut(contents, () => { calls++; }, () => allowed);
    assert.equal(attachTraceShortcut(contents, () => assert.fail('duplicate')), detach);
    const send = extra => contents.emit('before-input-event', { preventDefault() { prevented++; } },
      { type: 'keyDown', key: 'F9', control: true, ...extra });
    for (const extra of [{ control: false }, { alt: true }, { meta: true }, { shift: true }, { key: 'F12' }]) send(extra);
    assert.equal(calls, 0, view);
    send(); send(); send({ isAutoRepeat: true });
    assert.equal(calls, 1, view);
    send({ type: 'keyUp' }); send({ isAutoRepeat: true });
    assert.equal(calls, 1, 'auto-repeat cannot start a new press');
    send(); assert.equal(calls, 2);
    contents.emit('blur'); send(); assert.equal(calls, 3);
    send({ type: 'keyUp' }); allowed = false; send();
    assert.equal(calls, 3);
    assert.ok(prevented >= 3);
    detach(); detach();
    assert.equal(contents.listenerCount('before-input-event'), 0);
    send(); assert.equal(calls, 3);
  }
});
