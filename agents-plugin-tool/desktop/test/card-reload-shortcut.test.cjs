'use strict';
// Unit coverage for card-reload-shortcut.cjs isReloadShortcut and the
// unhealthy-dashboard recovery branch of attachDashboardCardReload (261224).
// The full 261210 frame-topology matrix runs through main.cjs in main.test.cjs.
const test = require('node:test');
const assert = require('node:assert/strict');
const { FakeWebContents } = require('./e1-fakes.cjs');
const { DASHBOARD } = require('../electron/ipc-channels.cjs');
const cardReload = require('../electron/card-reload-shortcut.cjs');

const PIN = 'http://127.0.0.1:39417';
const PLATFORMS = ['darwin', 'win32', 'linux'];
const modFor = (platform) => (platform === 'darwin' ? { meta: true, control: false } : { control: true, meta: false });
const otherModFor = (platform) => (platform === 'darwin' ? { control: true, meta: false } : { meta: true, control: false });

test('isReloadShortcut: CmdOrCtrl+R is reload, CmdOrCtrl+Shift+R is force-reload per platform', () => {
  for (const platform of PLATFORMS) {
    const mod = modFor(platform);
    assert.equal(cardReload.isReloadShortcut({ type: 'keyDown', key: 'r', ...mod }, platform), 'reload', platform);
    assert.equal(cardReload.isReloadShortcut({ type: 'keyDown', key: 'R', ...mod }, platform), 'reload', platform);
    assert.equal(cardReload.isReloadShortcut({ type: 'keyDown', key: 'r', ...mod, shift: true }, platform), 'force-reload', platform);
    assert.equal(cardReload.isReloadShortcut({ type: 'keyDown', key: 'R', ...mod, shift: true }, platform), 'force-reload', platform);
    for (const bad of [
      { type: 'keyDown', key: 'r', ...mod, alt: true },
      { type: 'keyDown', key: 'r', ...mod, shift: true, alt: true },
      { type: 'keyDown', key: 'r', ...mod, isAutoRepeat: true },
      { type: 'keyDown', key: 'r', ...mod, shift: true, isAutoRepeat: true },
      { type: 'keyUp', key: 'r', ...mod },
      { type: 'keyDown', key: 'k', ...mod },
      { type: 'keyDown', key: 'F5', ...mod },
      { type: 'keyDown', key: 'r', ...otherModFor(platform) },
      { type: 'keyDown', key: 'r', control: true, meta: true },
      { type: 'keyDown', key: 'r' },
      { type: 'keyDown', key: 'r', shift: true },
    ]) {
      assert.equal(cardReload.isReloadShortcut(bad, platform), null, `${platform}: ${JSON.stringify(bad)}`);
    }
    assert.equal(cardReload.isReloadShortcut(null, platform), null);
    assert.equal(cardReload.isReloadShortcut(undefined, platform), null);
  }
});

// onUnhealthyReload: omitted records into `recoveries`; null attaches without one.
function dashboard(platform, { onUnhealthyReload, ...options } = {}) {
  const wc = new FakeWebContents(PIN + '/');
  wc.mainFrame.origin = PIN;
  wc.focusedFrame = wc.mainFrame;
  const recoveries = [];
  const handler = onUnhealthyReload === undefined ? (kind) => recoveries.push(kind) : onUnhealthyReload || undefined;
  const attached = cardReload.attachDashboardCardReload(wc, { platform, getPin: () => PIN, ...options, onUnhealthyReload: handler });
  assert.equal(attached, true);
  const press = (input) => {
    const before = wc.sentOn(DASHBOARD.CARD_RELOAD).length;
    let prevented = 0;
    wc.emit('before-input-event', { preventDefault() { prevented += 1; } }, input);
    return { prevented, sent: wc.sentOn(DASHBOARD.CARD_RELOAD).length - before };
  };
  return { wc, press, recoveries };
}

test('attachDashboardCardReload: unhealthy reload keys route to onUnhealthyReload without CARD_RELOAD', () => {
  for (const platform of PLATFORMS) {
    const mod = modFor(platform);
    const { wc, press, recoveries } = dashboard(platform, { isUnhealthy: () => true });
    // Even a nested frame that would normally receive CARD_RELOAD goes to recovery.
    wc.focusedFrame = { url: 'about:srcdoc', origin: 'null', parent: wc.mainFrame };
    assert.deepEqual(press({ type: 'keyDown', key: 'r', ...mod }), { prevented: 1, sent: 0 }, platform);
    assert.deepEqual(press({ type: 'keyDown', key: 'r', ...mod, shift: true }), { prevented: 1, sent: 0 }, platform);
    wc.focusedFrame = wc.mainFrame;
    assert.deepEqual(press({ type: 'keyDown', key: 'R', ...mod }), { prevented: 1, sent: 0 }, platform);
    assert.deepEqual(recoveries, ['reload', 'force-reload', 'reload'], platform);
    // Non-reload keys stay untouched while unhealthy.
    assert.deepEqual(press({ type: 'keyDown', key: 'r', ...mod, alt: true }), { prevented: 0, sent: 0 }, platform);
    assert.deepEqual(press({ type: 'keyDown', key: 'k', ...mod }), { prevented: 0, sent: 0 }, platform);
    assert.equal(recoveries.length, 3, platform);
  }
});

test('attachDashboardCardReload: a throwing onUnhealthyReload is swallowed after preventDefault', () => {
  const { press } = dashboard('win32', { isUnhealthy: () => true, onUnhealthyReload: () => { throw new Error('boom'); } });
  assert.deepEqual(press({ type: 'keyDown', key: 'r', control: true }), { prevented: 1, sent: 0 });
});

test('attachDashboardCardReload: healthy plain reload keeps the 261210 routing', () => {
  for (const platform of PLATFORMS) {
    const mod = modFor(platform);
    const { wc, press, recoveries } = dashboard(platform, { isUnhealthy: () => false });
    wc.focusedFrame = wc.mainFrame;
    assert.deepEqual(press({ type: 'keyDown', key: 'r', ...mod }), { prevented: 0, sent: 0 }, `${platform} depth-0`);
    const child = { url: PIN + '/s/demo?frame=1', origin: PIN, parent: wc.mainFrame };
    wc.focusedFrame = child;
    assert.deepEqual(press({ type: 'keyDown', key: 'r', ...mod }), { prevented: 0, sent: 0 }, `${platform} depth-1 shell`);
    wc.focusedFrame = { url: 'about:srcdoc', origin: 'null', parent: child };
    assert.deepEqual(press({ type: 'keyDown', key: 'r', ...mod }), { prevented: 1, sent: 1 }, `${platform} nested`);
    // Healthy force-reload is left to the native menu accelerator.
    assert.deepEqual(press({ type: 'keyDown', key: 'r', ...mod, shift: true }), { prevented: 0, sent: 0 }, `${platform} shift`);
    assert.deepEqual(recoveries, [], platform);
  }
});

test('attachDashboardCardReload: without onUnhealthyReload an unhealthy dashboard keeps old behavior', () => {
  for (const platform of PLATFORMS) {
    const mod = modFor(platform);
    let asked = 0;
    const { wc, press } = dashboard(platform, { isUnhealthy: () => { asked += 1; return true; }, onUnhealthyReload: null });
    wc.focusedFrame = wc.mainFrame;
    assert.deepEqual(press({ type: 'keyDown', key: 'r', ...mod }), { prevented: 0, sent: 0 }, `${platform} depth-0`);
    wc.focusedFrame = { url: 'about:srcdoc', origin: 'null', parent: wc.mainFrame };
    assert.deepEqual(press({ type: 'keyDown', key: 'r', ...mod }), { prevented: 1, sent: 1 }, `${platform} nested`);
    assert.deepEqual(press({ type: 'keyDown', key: 'r', ...mod, shift: true }), { prevented: 0, sent: 0 }, `${platform} shift`);
    assert.equal(asked, 0, `${platform} isUnhealthy is not consulted without a handler`);
  }
});

test('attachDashboardCardReload: a throwing isUnhealthy counts as healthy', () => {
  const { wc, press, recoveries } = dashboard('linux', { isUnhealthy: () => { throw new Error('boom'); } });
  wc.focusedFrame = { url: 'about:srcdoc', origin: 'null', parent: wc.mainFrame };
  assert.deepEqual(press({ type: 'keyDown', key: 'r', control: true }), { prevented: 1, sent: 1 });
  assert.deepEqual(recoveries, []);
});
