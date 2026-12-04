const { test } = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { attachFrontendDumpShortcut } = require('../electron/frontend-dump-shortcut.cjs');
test('Ctrl+F12 invokes the shared dump action only once and leaves DevTools keys alone', () => {
  const source = new EventEmitter(), calls = [];
  attachFrontendDumpShortcut(source, { executeJavaScript: (code) => { calls.push(code); return Promise.resolve(); } });
  const key = { type: 'keyDown', key: 'F12', control: true };
  function emit(extra) { let prevented = false; source.emit('before-input-event', { preventDefault() { prevented = true; } }, { ...key, ...extra }); return prevented; }
  assert.equal(emit({}), true);
  for (const extra of [{ control: false }, { shift: true }, { alt: true }, { meta: true }, { isAutoRepeat: true }, { type: 'keyUp' }, { key: 'I', shift: true }]) assert.equal(emit(extra), false);
  assert.deepEqual(calls, ['window.frontendDumpTrigger?.()']);
});
