'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { createMeetingRecording, MEETING_RECORDING_TTL } = require('../electron/meeting-recording.cjs');
const { installNativeBridges } = require('../electron/native-bridges.cjs');
const { DASHBOARD } = require('../electron/ipc-channels.cjs');
const { FakeClock, FakeIpcMain } = require('./e1-fakes.cjs');

test('recording tokens stop independently, renew and expire without page timers', () => {
  const timers = new FakeClock();
  const states = [];
  const bridge = createMeetingRecording({ timers, setRecording: value => states.push(value) });
  const sender = new EventEmitter(), other = new EventEmitter();
  const a = bridge.handle(sender, { op: 'start' }).token;
  const b = bridge.handle(other, { op: 'start' }).token;
  assert.deepEqual(states, [true]);
  assert.equal(bridge.handle(other, { op: 'stop', token: a }).error, 'stale_token');
  timers.advance(MEETING_RECORDING_TTL - 1);
  bridge.handle(sender, { op: 'heartbeat', token: a });
  bridge.handle(other, { op: 'stop', token: b });
  assert.deepEqual(states, [true]);
  timers.advance(MEETING_RECORDING_TTL - 1);
  assert.deepEqual(states, [true]);
  timers.advance(1);
  assert.deepEqual(states, [true, false]);
  assert.equal(timers.pending, 0);
  const c = bridge.handle(sender, { op: 'start' }).token;
  bridge.handle(sender, { op: 'stop', token: c });
  assert.deepEqual(states, [true, false, true, false]);
  assert.equal(sender.listenerCount('destroyed'), 0);
});

test('renderer destruction, navigation, and disposal clear leases, while hiding does not', () => {
  const timers = new FakeClock(), states = [], sender = new EventEmitter();
  const bridge = createMeetingRecording({ timers, setRecording: active => states.push(active) });
  for (const event of ['destroyed', 'render-process-gone', 'did-start-navigation']) {
    bridge.handle(sender, { op: 'start' });
    sender.emit('blur'); sender.emit('minimize');
    assert.equal(states.at(-1), true);
    sender.emit(event, {}, '', false, true);
    assert.equal(states.at(-1), false);
    assert.equal(timers.pending, 0);
  }
  bridge.handle(sender, { op: 'start' });
  bridge.dispose();
  assert.equal(states.at(-1), false);
  assert.equal(timers.pending, 0);
});

test('pinned sender gate precedes recording; mac dock and Windows overlay follow transitions', async () => {
  for (const platform of ['darwin', 'win32']) {
    const ipcMain = new FakeIpcMain(), sender = new EventEmitter(), calls = [];
    const win = { setOverlayIcon: (...args) => calls.push(['overlay', ...args]) };
    const bridges = installNativeBridges({
      ipcMain, isDashboardSender: event => event.sender === sender,
      getMainWindow: () => win, platform, timers: new FakeClock(),
      dock: { setBadge: badge => calls.push(['badge', badge]) },
      setMeetingRecording: active => calls.push(['tray', active]),
    });
    const handler = ipcMain.handlers.get(DASHBOARD.MEETING_RECORDING);
    assert.equal((await handler({ sender: new EventEmitter() }, { op: 'start' })).error, 'unauthorized');
    assert.deepEqual(calls, []);
    const { token } = await handler({ sender }, { op: 'start' });
    assert.deepEqual(calls[0], ['tray', true]);
    assert.equal(calls[1][0], platform === 'darwin' ? 'badge' : 'overlay');
    await handler({ sender }, { op: 'stop', token });
    assert.deepEqual(calls[2], ['tray', false]);
    bridges.dispose();
  }
});

test('tray recording changes tooltip and image and restores the cached idle image', () => {
  const { installMenus } = require('../electron/tray-menu.cjs');
  const calls = [], idle = { isEmpty: () => false }, recording = {};
  class Tray extends EventEmitter {
    constructor(image) { super(); assert.equal(image, idle); }
    setToolTip(text) { calls.push(['tooltip', text]); }
    setImage(image) { calls.push(['image', image]); }
    setContextMenu() {}
    destroy() {}
  }
  let reads = 0;
  const menus = installMenus({
    Menu: { setApplicationMenu() {}, buildFromTemplate: value => value },
    Tray, platform: 'win32', iconPath: 'icon.png',
    nativeImage: { createFromPath() { reads++; return idle; } },
  });
  menus.setRecording(true, recording);
  assert.deepEqual(calls.at(-1), ['image', recording]);
  assert.match(calls.at(-2)[1], /recording/);
  menus.setRecording(false, recording);
  assert.deepEqual(calls.at(-1), ['image', idle]);
  assert.deepEqual(calls.at(-2), ['tooltip', 'Werkschaft']);
  assert.equal(reads, 1, 'recording transitions never read the icon file');
  menus.destroy();
});
