'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { attachCompanionShortcut } = require('../electron/companion-shortcut.cjs');
const { DASHBOARD } = require('../electron/ipc-channels.cjs');

for (const platform of ['win32', 'linux', 'darwin']) {
  test(`native companion shortcut on ${platform} intercepts Ctrl+1 / Cmd+1 and notifies dashboard`, () => {
    const contents = new EventEmitter();
    const sent = [];
    attachCompanionShortcut(contents, { send: (channel) => sent.push(channel) }, platform);
    const emit = (input) => {
      let prevented = false;
      contents.emit('before-input-event', { preventDefault() { prevented = true; } }, input);
      return prevented;
    };
    const one = { type: 'keyDown', control: true, key: '1', code: 'Digit1' };
    assert.equal(emit(one), true);
    assert.deepEqual(sent, [DASHBOARD.COMPANION_SHORTCUT]);
    for (const extra of [{ key: '2', code: 'Digit2' }, { alt: true }, { shift: true }, { control: false, alt: true }, { type: 'keyUp' }, { key: ' ', code: 'Space' }]) {
      assert.equal(emit({ ...one, ...extra }), false);
    }
    assert.equal(sent.length, 1);
    assert.equal(emit({ ...one, control: false, meta: true }), platform === 'darwin');
    assert.equal(sent.length, platform === 'darwin' ? 2 : 1);
  });
}

test('native companion shortcut ignores null or destroyed dashboard without throwing', () => {
  const one = { type: 'keyDown', control: true, key: '1', code: 'Digit1' };
  const press = (dashboard) => {
    const contents = new EventEmitter();
    attachCompanionShortcut(contents, dashboard, 'win32');
    let prevented = false;
    contents.emit('before-input-event', { preventDefault() { prevented = true; } }, one);
    return prevented;
  };
  assert.equal(press(null), false);
  let sends = 0;
  assert.equal(press({ isDestroyed: () => true, send: () => { sends += 1; } }), false);
  assert.equal(sends, 0);
  assert.equal(press({ isDestroyed: () => false, send: () => { throw new Error('disposed mid-send'); } }), true);
});
