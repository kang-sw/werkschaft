'use strict';
// electron/window-chrome.cjs title-strip renderer recovery (261224 S5):
// bounded recreation, the unresponsive restart and the per-platform fallback.
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { STRIP_HEIGHT, STRIP_CHANNELS, windowOptions, nativeMenuBarEffective, attachTitleStrip } = require('../electron/window-chrome.cjs');
const { FakeIpcMain, FakeWebContents, FakeWindow, FakeClock, senderEvent } = require('./e1-fakes.cjs');

const PAGE = path.join(__dirname, '..', 'ui', 'strip.html');
const MINUTE = 60_000;

class StripContents extends FakeWebContents {
  constructor() {
    super('about:blank');
    this.loads = [];
    this.crashes = 0;
    this.crashError = null;
    this.closes = 0;
  }
  setWindowOpenHandler() {}
  setVisualZoomLevelLimits() {}
  setZoomLevel() {}
  loadFile(file) { this.loads.push(file); }
  forcefullyCrashRenderer() {
    this.crashes++;
    if (this.crashError) throw this.crashError;
  }
  close() { this.closes++; this.destroyed = true; }
}
class FakeView {
  constructor() { this.webContents = new StripContents(); }
  setBounds(bounds) { this.bounds = bounds; }
  setBackgroundColor() {}
}

function attach(overrides = {}) {
  const clock = new FakeClock();
  const ipcMain = new FakeIpcMain();
  const window = new FakeWindow(new FakeWebContents('http://127.0.0.1:39417/'));
  const menuVisibility = [];
  window.setMenuBarVisibility = (visible) => menuVisibility.push(visible);
  const popups = [];
  const submenu = (label) => ({ popup: (opts) => popups.push({ label, ...opts }) });
  const appMenu = { items: [{ label: '&File', submenu: submenu('File') }, { label: 'Edit', submenu: submenu('Edit') }], ...submenu('app') };
  const Menu = { getApplicationMenu: () => appMenu };
  const fallbacks = [];
  const logs = [];
  const chrome = attachTitleStrip({
    window, WebContentsView: FakeView, ipcMain, Menu, platform: 'win32',
    isTitlebarSender: (url) => url.startsWith('http://127.0.0.1:39417/'),
    timers: { setTimeout: clock.setTimeout, clearTimeout: clock.clearTimeout }, now: clock.now,
    onFallback: (reason) => fallbacks.push(reason), log: (line) => logs.push(line), page: PAGE, ...overrides,
  });
  const strip = chrome.view.webContents;
  const report = (unified) => ipcMain.invoke('ws:titlebar:report', senderEvent(window.webContents), unified);
  return { clock, ipcMain, window, chrome, strip, menuVisibility, popups, fallbacks, logs, report };
}

const crash = (a, reason = 'crashed') => a.strip.emit('render-process-gone', {}, { reason, exitCode: 1 });
const failLoad = (a, errorCode, isMainFrame = true) => a.strip.emit('did-fail-load', {}, errorCode, 'ERR', 'file:///strip.html', isMainFrame);
const press = (contents, input) => {
  const event = { prevented: false, preventDefault() { this.prevented = true; } };
  contents.emit('before-input-event', event, input);
  return event.prevented;
};

test('a gone strip renderer is reloaded and gets its state again on load', () => {
  const a = attach();
  assert.deepEqual(a.strip.loads, [PAGE]);
  crash(a);
  assert.deepEqual(a.strip.loads, [PAGE, PAGE], 'a fresh renderer loads the bundled page');
  assert.equal(a.chrome.failedOver, false);
  a.strip.emit('did-finish-load');
  assert.deepEqual(a.strip.sentOn(STRIP_CHANNELS.STATE).at(-1), a.chrome.state.json());
  assert.deepEqual(a.fallbacks, []);
  a.chrome.dispose();
});

test('only a real main-frame load failure recreates the strip', () => {
  const a = attach();
  failLoad(a, -3);
  failLoad(a, 0);
  failLoad(a, -105, false);
  assert.equal(a.strip.loads.length, 1, 'aborted, zero and subframe failures do not count');
  failLoad(a, -105);
  assert.equal(a.strip.loads.length, 2);
  a.chrome.dispose();
});

test('a hung strip is crashed once after the threshold; responsive in time cancels', () => {
  const a = attach({ unresponsiveMs: 5_000 });
  a.strip.emit('unresponsive');
  a.strip.emit('unresponsive');
  assert.equal(a.clock.pending, 1, 'one timer per hang');
  a.clock.advance(4_999);
  assert.equal(a.strip.crashes, 0);
  a.strip.emit('responsive');
  assert.equal(a.clock.pending, 0);
  a.clock.advance(MINUTE);
  assert.equal(a.strip.crashes, 0);

  a.strip.emit('unresponsive');
  a.clock.advance(5_000);
  assert.equal(a.strip.crashes, 1);
  assert.equal(a.strip.loads.length, 1, 'the render-process-gone that follows does the recreation');
  crash(a, 'killed');
  assert.equal(a.strip.loads.length, 2);
  a.clock.advance(MINUTE);
  assert.equal(a.strip.crashes, 1);
  a.chrome.dispose();
});

test('a failing forced crash counts as a strip failure directly', () => {
  const a = attach();
  a.strip.crashError = new Error('no renderer');
  a.strip.emit('unresponsive');
  a.clock.advance(10_000);
  assert.equal(a.strip.crashes, 1);
  assert.equal(a.strip.loads.length, 2);
  assert.equal(a.clock.pending, 0);
  a.chrome.dispose();
});

test('the fourth failure in a minute drops the strip for the in-window menu on hidden-titlebar Windows', async () => {
  const a = attach();
  await a.report(false);
  assert.deepEqual(a.window.children, [a.chrome.view]);
  for (let i = 0; i < 3; i++) { crash(a); a.clock.advance(1_000); }
  assert.equal(a.strip.loads.length, 4);
  assert.equal(a.chrome.failedOver, false);
  a.strip.emit('unresponsive');
  failLoad(a, -105);
  assert.equal(a.chrome.failedOver, true);
  assert.equal(a.clock.pending, 0, 'the fallback clears the hang timer');
  assert.deepEqual(a.window.children, []);
  assert.deepEqual(a.menuVisibility, [false], 'hidden-titlebar Windows has no usable native menu row');
  assert.deepEqual(a.fallbacks, ['did-fail-load']);
  assert.equal(a.strip.closes, 1, 'failover closes the dropped strip contents');
  assert.equal(a.strip.isDestroyed(), true);
  crash(a);
  failLoad(a, -105);
  a.strip.emit('unresponsive');
  a.clock.advance(MINUTE);
  assert.equal(a.strip.loads.length, 4, 'no further recreation');
  assert.equal(a.strip.crashes, 0);
  assert.deepEqual(a.fallbacks, ['did-fail-load'], 'falls back once');
  await a.report(false);
  a.chrome.layout();
  assert.deepEqual(a.window.children, [], 'a legacy report never re-attaches the dead strip');

  const dash = a.window.webContents;
  press(dash, { type: 'keyDown', key: 'Alt' });
  assert.equal(press(dash, { type: 'keyUp', key: 'Alt' }), true);
  assert.equal(press(dash, { type: 'keyDown', key: 'F10' }), true);
  assert.equal(press(dash, { type: 'keyDown', key: 'v', alt: true, code: 'KeyV' }), true);
  assert.deepEqual(a.popups, [
    { label: 'File', window: a.window, x: 0, y: STRIP_HEIGHT },
    { label: 'File', window: a.window, x: 0, y: STRIP_HEIGHT },
    { label: 'app', window: a.window, x: 0, y: STRIP_HEIGHT },
  ], 'the File submenu, else the whole application menu');
  assert.deepEqual(a.strip.sentOn(STRIP_CHANNELS.OPEN), [], 'nothing is sent to the dead strip');
  assert.ok(dash.focused >= 3);
  const states = a.strip.sentOn(STRIP_CHANNELS.STATE).length;
  a.chrome.setTitle('after failover');
  a.chrome.syncTitlebar();
  assert.equal(a.strip.sentOn(STRIP_CHANNELS.STATE).length, states, 'no state pushes to the closed strip');
  a.chrome.dispose();
  assert.equal(a.strip.closes, 1, 'dispose skips the already closed strip');
});

test('frameless Linux falls back to the in-window menu as well', () => {
  const a = attach({ platform: 'linux' });
  for (let i = 0; i < 4; i++) crash(a);
  assert.equal(a.chrome.failedOver, true);
  assert.deepEqual(a.menuVisibility, [false]);
  assert.equal(press(a.window.webContents, { type: 'keyDown', key: 'F10' }), true);
  assert.deepEqual(a.popups.map(({ label, x, y }) => [label, x, y]), [['File', 0, STRIP_HEIGHT]]);
  assert.deepEqual(a.fallbacks, ['render-process-gone']);
  a.chrome.dispose();
});

test('where the native menu row works the fallback reveals it', () => {
  const a = attach({ menuBarEffective: true });
  for (let i = 0; i < 4; i++) crash(a);
  assert.deepEqual(a.menuVisibility, [false, true]);
  assert.deepEqual(a.fallbacks, ['render-process-gone']);
  a.chrome.dispose();
});

test('failures older than a minute no longer count toward the fallback', () => {
  const a = attach();
  for (let i = 0; i < 3; i++) crash(a);
  a.clock.advance(MINUTE);
  crash(a);
  crash(a);
  assert.equal(a.chrome.failedOver, false);
  assert.equal(a.strip.loads.length, 6);
  assert.deepEqual(a.fallbacks, []);
  a.chrome.dispose();
});

test('dispose removes the recovery listeners and clears the hang timer', () => {
  const a = attach();
  a.strip.emit('unresponsive');
  assert.equal(a.clock.pending, 1);
  a.chrome.dispose();
  assert.equal(a.clock.pending, 0);
  for (const name of ['render-process-gone', 'did-fail-load', 'unresponsive', 'responsive']) assert.equal(a.strip.listenerCount(name), 0, name);
  assert.equal(a.strip.loads.length, 1);
});

test('the native menu row is effective only on framed Windows and Linux', () => {
  assert.equal(nativeMenuBarEffective({ platform: 'win32', options: windowOptions({ platform: 'win32' }) }), false);
  assert.equal(nativeMenuBarEffective({ platform: 'linux', options: windowOptions({ platform: 'linux' }) }), false);
  assert.equal(nativeMenuBarEffective({ platform: 'win32' }), false, 'defaults to the window options');
  assert.equal(nativeMenuBarEffective({ platform: 'linux' }), false);
  assert.equal(nativeMenuBarEffective({ platform: 'win32', options: { titleBarStyle: 'hiddenInset' } }), false);
  assert.equal(nativeMenuBarEffective({ platform: 'win32', options: {} }), true);
  assert.equal(nativeMenuBarEffective({ platform: 'linux', options: { frame: true } }), true);
  assert.equal(nativeMenuBarEffective({ platform: 'linux', options: null }), true);
  assert.equal(nativeMenuBarEffective({ platform: 'darwin', options: {} }), false);
  assert.equal(nativeMenuBarEffective({ platform: 'darwin' }), false);
});
