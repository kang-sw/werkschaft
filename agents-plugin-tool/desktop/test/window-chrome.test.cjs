'use strict';
// electron/window-chrome.cjs (strip.rs / strip_msg.rs / accelerator.rs) and
// its preload electron/strip-preload.cjs.
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const {
  STRIP_HEIGHT, MENUS, BACKGROUND, STRIP_CHANNELS, windowOptions, mnemonicMenu, AltTap, StripState, parsePopup,
  menuForInput, applicationSubmenu, attachTitleStrip,
} = require('../electron/window-chrome.cjs');
const { FakeIpcMain, FakeWebContents, FakeWindow, senderEvent, loadPreload } = require('./e1-fakes.cjs');

const PRELOAD = path.join(__dirname, '..', 'electron', 'strip-preload.cjs');
const PAGE = path.join(__dirname, '..', 'ui', 'strip.html');

class StripContents extends FakeWebContents {
  constructor() {
    super('about:blank');
    this.zoom = [];
    this.loaded = null;
  }
  setWindowOpenHandler(fn) { this.openHandler = fn; }
  setVisualZoomLevelLimits(...limits) { this.limits = limits; }
  setZoomLevel(level) { this.zoom.push(level); }
  loadFile(file) { this.loaded = file; }
  close() { this.destroyed = true; }
}
class FakeView {
  constructor(options) {
    this.options = options;
    this.webContents = new StripContents();
    this.bounds = null;
    this.colors = [];
    FakeView.made.push(this);
  }
  setBounds(bounds) { this.bounds = bounds; }
  setBackgroundColor(color) { this.colors.push(color); }
}
FakeView.made = [];

function attach(overrides = {}) {
  const ipcMain = new FakeIpcMain();
  const window = new FakeWindow(new FakeWebContents('http://127.0.0.1:39417/'));
  const popups = [];
  const menu = { popup(opts) { popups.push(opts); opts.callback(); } };
  const minimized = [];
  const menuVisibility = [];
  window.setMenuBarVisibility = (visible) => menuVisibility.push(visible);
  const chrome = attachTitleStrip({
    window, WebContentsView: FakeView, ipcMain, platform: 'win32',
    nativeTheme: { shouldUseDarkColors: false } /* ignored: unpinned is dark, never the OS */, onMenu: () => menu, onMinimize: (r) => minimized.push(r), ...overrides,
  });
  const strip = chrome && chrome.view.webContents;
  return { ipcMain, window, chrome, strip, popups, minimized, menuVisibility, event: strip && senderEvent(strip) };
}

test('Windows uses titleBarOverlay, Linux is frameless, and macOS stays native', () => {
  assert.deepEqual(windowOptions({ platform: 'win32' }), { titleBarStyle: 'hidden', titleBarOverlay: { height: 34 } });
  assert.deepEqual(windowOptions({ platform: 'linux' }), { frame: false });
  assert.deepEqual(windowOptions({ platform: 'darwin' }), {});
  assert.equal(attachTitleStrip({ platform: 'darwin' }), null);
});

test('each menu has a distinct mnemonic: its first letter', () => {
  const letters = MENUS.map((menu) => menu[0]);
  assert.equal(new Set(letters).size, MENUS.length);
  for (const menu of MENUS) {
    assert.equal(mnemonicMenu(menu[0]), menu);
    assert.equal(mnemonicMenu(menu[0].toLowerCase()), menu);
  }
  for (const bad of ['Q', '', 'FE', 5, null]) assert.equal(mnemonicMenu(bad), null);
});

test('a lone Alt tap opens File; any key in between cancels it', () => {
  const tap = new AltTap();
  tap.altDown(false);
  assert.equal(tap.altUp(), true);
  assert.equal(tap.altUp(), false, 'one tap opens once');
  tap.altDown(false);
  tap.otherKey();
  assert.equal(tap.altUp(), false);
  tap.altDown(true);
  assert.equal(tap.altUp(), false, 'an auto-repeat alone is not a press');
});

test('the key handling opens menus from Alt, F10 and Alt+letter', () => {
  const tap = new AltTap();
  const key = (type, k, extra = {}) => menuForInput(tap, { type, key: k, ...extra });
  assert.equal(key('keyDown', 'Alt'), null);
  assert.equal(key('keyUp', 'Alt'), 'File');
  assert.equal(key('keyDown', 'Alt'), null);
  assert.equal(key('keyDown', 'e', { alt: true, code: 'KeyE' }), 'Edit');
  assert.equal(key('keyUp', 'Alt'), null, 'Alt+E consumed the tap');
  assert.equal(key('keyDown', 'ㅊ', { alt: true, code: 'KeyC' }), 'Connection', 'the physical key decides under an IME');
  assert.equal(key('keyDown', 'F10'), 'File');
  assert.equal(key('keyDown', 'F10', { shift: true }), null);
  assert.equal(key('keyDown', 'w', { alt: true, control: true, code: 'KeyW' }), null);
  assert.equal(key('keyDown', 'q', { alt: true, code: 'KeyQ' }), null);
  assert.equal(key('keyDown', 'v'), null);
  assert.equal(menuForInput(tap, null), null);
});

test('the strip state answers only the changed keys', () => {
  const state = new StripState('Werkschaft');
  assert.deepEqual(state.json(), { maximized: false, focused: true, title: 'Werkschaft', theme: null, customCaps: false });
  assert.deepEqual(state.update((s) => { s.maximized = true; }), { maximized: true });
  assert.equal(state.update((s) => { s.maximized = true; }), null);
  assert.deepEqual(state.update((s) => { s.title = 'Doc'; s.theme = 'dark'; }), { title: 'Doc', theme: 'dark' });
  assert.equal(new StripState('Werkschaft', { customCaps: true }).json().customCaps, true);
});

test('a popup request names a known menu at finite in-window coordinates', () => {
  assert.deepEqual(parsePopup({ menu: 'File', x: 10.4, y: 34 }), { menu: 'File', x: 10, y: 34 });
  for (const bad of [null, 'File', { menu: 'Tools', x: 0, y: 0 }, { menu: 'File', x: -1, y: 0 }, { menu: 'File', x: NaN, y: 0 },
    { menu: 'File', x: 0, y: 1e9 }, { menu: 'File', x: '1', y: 0 }]) {
    assert.equal(parsePopup(bad), null, JSON.stringify(bad));
  }
});

test('the application menu supplies a submenu by its label', () => {
  const file = { popup() {} };
  const Menu = { getApplicationMenu: () => ({ items: [{ label: '&File', submenu: file }, { label: 'Edit' }] }) };
  assert.equal(applicationSubmenu(Menu, 'File'), file);
  assert.equal(applicationSubmenu(Menu, 'Edit'), null);
  assert.equal(applicationSubmenu({ getApplicationMenu: () => null }, 'File'), null);
  assert.equal(applicationSubmenu(null, 'File'), null);
});

test('the preload exposes the strip API on the same channels', () => {
  const loaded = loadPreload(PRELOAD);
  assert.deepEqual({ ...loaded.exported.CHANNELS }, { ...STRIP_CHANNELS });
  const api = loaded.exposed.werkschaftStripNative;
  assert.ok(Object.isFrozen(api));
  api.minimize();
  api.toggleMaximize();
  api.close();
  api.popup('File', '10', 34);
  assert.deepEqual(loaded.sent, [[STRIP_CHANNELS.MINIMIZE], [STRIP_CHANNELS.TOGGLE_MAXIMIZE], [STRIP_CHANNELS.CLOSE],
    [STRIP_CHANNELS.POPUP, { menu: 'File', x: 10, y: 34 }]]);
  const states = [];
  const opens = [];
  api.onState((s) => states.push(s));
  api.onOpenMenu((m) => opens.push(m));
  api.onState('not a function');
  loaded.push(STRIP_CHANNELS.STATE, { maximized: true });
  loaded.push(STRIP_CHANNELS.OPEN, 'Edit');
  assert.deepEqual([states, opens], [[{ maximized: true }], ['Edit']]);
  api.onState(() => { throw new Error('page bug'); });
  loaded.push(STRIP_CHANNELS.STATE, {});
});

test('fallback attaches only for a legacy document and resizes without a dashboard child', () => {
  FakeView.made = [];
  const a = attach();
  const opts = a.chrome.view.options.webPreferences;
  assert.deepEqual([opts.preload, opts.contextIsolation, opts.sandbox, opts.nodeIntegration, opts.devTools],
    [PRELOAD, true, true, false, false]);
  assert.equal(a.strip.loaded, PAGE);
  assert.deepEqual(a.window.children, [], 'no draggable child at startup');
  assert.equal(FakeView.made.length, 1, 'only the fallback view is constructed');
  a.window.webContents.emit('dom-ready');
  assert.deepEqual(a.window.children, [a.chrome.view]);
  assert.deepEqual(a.chrome.view.bounds, { x: 0, y: 0, width: 1200, height: STRIP_HEIGHT });
  assert.deepEqual(a.chrome.view.colors, [BACKGROUND.dark]);
  assert.deepEqual(a.strip.openHandler(), { action: 'deny' });
  assert.deepEqual(a.strip.limits, [1, 1]);
  const nav = (url) => { const e = { prevented: false, preventDefault() { this.prevented = true; } }; a.strip.emit('will-navigate', e, url); return e.prevented; };
  assert.equal(nav('https://example.com/'), true);
  assert.equal(nav(pathToFileURL(PAGE).href), false);
  a.strip.emit('zoom-changed');
  assert.deepEqual(a.strip.zoom, [0]);
  a.window.bounds = { x: 0, y: 0, width: 900, height: 20 };
  a.window.emit('resize');
  assert.deepEqual(a.chrome.view.bounds, { x: 0, y: 0, width: 900, height: STRIP_HEIGHT });
});

test('window state reaches the page as patches; a reload gets the whole state', () => {
  const a = attach();
  a.window.emit('maximize');
  a.window.emit('maximize');
  a.window.emit('blur');
  a.chrome.setTitle('Doc');
  a.chrome.setTitle(5);
  a.chrome.setTheme('light');
  a.chrome.setTheme('sepia');
  assert.deepEqual(a.strip.sentOn(STRIP_CHANNELS.STATE), [{ maximized: true }, { focused: false }, { title: 'Doc' }, { theme: 'light' }, { theme: null }]);
  assert.deepEqual(a.chrome.view.colors, [BACKGROUND.dark, BACKGROUND.light, BACKGROUND.dark]);
  a.strip.emit('did-finish-load');
  assert.deepEqual(a.strip.sentOn(STRIP_CHANNELS.STATE).at(-1), { maximized: true, focused: false, title: 'Doc', theme: null, customCaps: false });
});

test('commands are accepted from the strip only', async () => {
  const a = attach();
  const stranger = senderEvent(new FakeWebContents('http://127.0.0.1:39417/'));
  const subframe = senderEvent(a.strip, { url: 'about:blank' });
  for (const event of [stranger, subframe]) {
    a.ipcMain.deliver(STRIP_CHANNELS.MINIMIZE, event);
    a.ipcMain.deliver(STRIP_CHANNELS.CLOSE, event);
    assert.equal(await a.ipcMain.invoke(STRIP_CHANNELS.POPUP, event, { menu: 'File', x: 1, y: 1 }), false);
  }
  assert.deepEqual([a.window.calls, a.popups, a.minimized], [[], [], []]);
  a.ipcMain.deliver(STRIP_CHANNELS.MINIMIZE, a.event);
  a.ipcMain.deliver(STRIP_CHANNELS.TOGGLE_MAXIMIZE, a.event);
  a.ipcMain.deliver(STRIP_CHANNELS.TOGGLE_MAXIMIZE, a.event);
  a.ipcMain.deliver(STRIP_CHANNELS.CLOSE, a.event);
  assert.deepEqual(a.window.calls.map(([n]) => n), ['minimize', 'maximize', 'unmaximize', 'close']);
  assert.deepEqual(a.minimized, ['minimized'], 'speech is torn down on minimize');
  assert.ok(a.window.webContents.focused >= 3);
});

test('a popup opens the named menu under the window and resolves when it closes', async () => {
  const a = attach();
  assert.equal(await a.ipcMain.invoke(STRIP_CHANNELS.POPUP, a.event, { menu: 'Edit', x: 50.2, y: 34 }), true);
  assert.equal(a.popups.length, 1);
  assert.deepEqual([a.popups[0].window, a.popups[0].x, a.popups[0].y], [a.window, 50, 34]);
  assert.equal(await a.ipcMain.invoke(STRIP_CHANNELS.POPUP, a.event, { menu: 'Tools', x: 1, y: 1 }), false);
  const none = attach({ onMenu: () => null, Menu: { getApplicationMenu: () => null } });
  assert.equal(await none.ipcMain.invoke(STRIP_CHANNELS.POPUP, none.event, { menu: 'File', x: 1, y: 1 }), false);
  const broken = attach({ onMenu: () => ({ popup() { throw new Error('x'); } }) });
  assert.equal(await broken.ipcMain.invoke(STRIP_CHANNELS.POPUP, broken.event, { menu: 'File', x: 1, y: 1 }), false);
});

test('Alt, F10 and Alt+letter in either view ask the page to open a menu', () => {
  const a = attach();
  const press = (contents, input) => { const e = { prevented: false, preventDefault() { this.prevented = true; } }; contents.emit('before-input-event', e, input); return e.prevented; };
  press(a.window.webContents, { type: 'keyDown', key: 'Alt' });
  assert.equal(press(a.window.webContents, { type: 'keyUp', key: 'Alt' }), true);
  assert.equal(press(a.strip, { type: 'keyDown', key: 'F10' }), true);
  assert.equal(press(a.strip, { type: 'keyDown', key: 'h', alt: true, code: 'KeyH' }), false);
  assert.equal(press(a.strip, { type: 'keyDown', key: 'x' }), false);
  for (const contents of [a.strip, a.window.webContents]) {
    assert.equal(press(contents, { type: 'keyDown', key: 'F12' }), false);
    assert.equal(press(contents, { type: 'keyDown', key: 'I', control: true, shift: true }), false);
  }
  assert.deepEqual(a.strip.sentOn(STRIP_CHANNELS.OPEN), ['File', 'File']);
  assert.equal(a.chrome.openMenu('Tools'), false);
});

test('dispose removes the strip, its channels and its listeners', () => {
  const a = attach();
  a.chrome.dispose();
  a.chrome.dispose();
  assert.equal(a.ipcMain.handlers.size, 0);
  for (const channel of [STRIP_CHANNELS.MINIMIZE, STRIP_CHANNELS.TOGGLE_MAXIMIZE, STRIP_CHANNELS.CLOSE]) assert.equal(a.ipcMain.listenerCount(channel), 0);
  assert.equal(a.window.listenerCount('resize'), 0);
  assert.equal(a.window.webContents.listenerCount('before-input-event'), 0);
  assert.deepEqual(a.window.children, []);
  assert.equal(a.strip.destroyed, true);
  // A new strip registers cleanly on the same ipcMain.
  attachTitleStrip({ window: a.window, WebContentsView: FakeView, ipcMain: a.ipcMain, platform: 'win32' }).dispose();
});

test('document negotiation resets, scales geometry and rejects foreign frames', async () => {
  const popups = [];
  const a = attach({ isTitlebarSender: (url) => url.startsWith('http://127.0.0.1:39417/'),
    Menu: { getApplicationMenu: () => ({ popup: (opts) => popups.push(opts) }) } });
  assert.deepEqual(a.menuVisibility, [false]);
  const wc = a.window.webContents;
  let zoom = 1.5;
  wc.getZoomFactor = () => zoom;
  a.window.setTitleBarOverlay = (value) => { a.overlay = value; };
  const event = senderEvent(wc);
  assert.equal(await a.ipcMain.invoke('ws:titlebar:report', senderEvent(wc, {}), true), null);
  assert.equal(await a.ipcMain.invoke('ws:titlebar:report', senderEvent(a.strip), true), null);
  const answer = await a.ipcMain.invoke('ws:titlebar:report', event, true);
  assert.equal(answer.inset, 92);
  assert.equal(a.overlay.height, 54);
  assert.deepEqual(a.window.children, [], 'unified report keeps fallback detached');
  assert.equal(a.chrome.openMenu('File'), true);
  assert.equal(popups.shift().y, 54);
  a.ipcMain.deliver('ws:titlebar:anchor', event, { x: 42, y: 36 });
  assert.equal(a.chrome.openMenu('File'), true);
  assert.equal(popups[0].x, 63);
  assert.equal(popups[0].y, 54);
  assert.equal(await a.ipcMain.invoke('ws:titlebar:popup', senderEvent(wc, {}), { x: 42, y: 36 }), false);
  assert.equal(await a.ipcMain.invoke('ws:titlebar:popup', event, { x: NaN, y: 36 }), false);
  assert.equal(await a.ipcMain.invoke('ws:titlebar:popup', event, { x: 42, y: 36 }), true);
  assert.equal(popups.at(-1).x, 63);
  assert.equal(popups.at(-1).y, 54);
  a.chrome.setTheme('light');
  assert.equal(a.overlay.color, '#e7e7e2');
  zoom = 1;
  a.chrome.syncTitlebar();
  assert.equal(a.overlay.height, 36);
  assert.equal(wc.sentOn('ws:titlebar:state').at(-1).inset, 138);
  wc.emit('did-navigate', {}, 'http://127.0.0.1:39417/', 200, 'OK');
  wc.emit('dom-ready');
  assert.deepEqual(a.window.children, [a.chrome.view]);
  assert.equal(a.overlay.height, 34);
  await a.ipcMain.invoke('ws:titlebar:report', event, false);
  await a.ipcMain.invoke('ws:titlebar:report', event, false);
  assert.deepEqual(a.window.children, [a.chrome.view]);
  assert.deepEqual(a.chrome.view.bounds, { x: 0, y: 0, width: 1200, height: 34 });
  await a.ipcMain.invoke('ws:titlebar:report', event, true);
  await a.ipcMain.invoke('ws:titlebar:report', event, true);
  a.window.emit('resize');
  assert.deepEqual(a.window.children, [], 'unified removes the child rather than hiding it');
  a.chrome.dispose();
  assert.equal(a.ipcMain.handlers.has('ws:titlebar:report'), false);
  assert.equal(a.ipcMain.handlers.has('ws:titlebar:command'), false);
});

test('Linux frameless mode keeps legacy strip caps visible, skips titleBarOverlay, uses unscaled inset, and gates caption commands', async () => {
  const a = attach({ platform: 'linux', isTitlebarSender: (url) => url.startsWith('http://127.0.0.1:39417/') });
  const wc = a.window.webContents;
  let overlayCalls = 0;
  a.window.setTitleBarOverlay = () => { overlayCalls++; };
  wc.getZoomFactor = () => 1.5;
  a.strip.emit('did-finish-load');
  assert.equal(a.strip.sentOn(STRIP_CHANNELS.STATE).at(-1).customCaps, true, 'Linux legacy strip exposes its own caption buttons');
  wc.emit('dom-ready');
  assert.deepEqual(a.window.children, [a.chrome.view], 'Linux attaches legacy strip when document has no marker');
  assert.equal(overlayCalls, 0);

  const event = senderEvent(wc);
  assert.equal(await a.ipcMain.invoke('ws:titlebar:command', event, 'minimize'), false, 'commands refused in legacy mode');

  const answer = await a.ipcMain.invoke('ws:titlebar:report', event, true);
  assert.deepEqual(answer, { platform: 'linux', unified: true, inset: 138, height: 36, maximized: false });
  assert.deepEqual(a.window.children, [], 'unified detaches legacy strip on Linux');
  assert.equal(overlayCalls, 0, 'Linux never calls setTitleBarOverlay');

  // Foreign frames, subframes, unknown commands are rejected.
  assert.equal(await a.ipcMain.invoke('ws:titlebar:command', senderEvent(wc, {}), 'minimize'), false);
  assert.equal(await a.ipcMain.invoke('ws:titlebar:command', senderEvent(a.strip), 'minimize'), false);
  assert.equal(await a.ipcMain.invoke('ws:titlebar:command', event, 'format-disk'), false);
  assert.equal(await a.ipcMain.invoke('ws:titlebar:command', event, 'toString'), false);
  assert.deepEqual(a.window.calls, []);

  // Valid unified commands from the dashboard top frame act on the window and push maximized state.
  assert.equal(await a.ipcMain.invoke('ws:titlebar:command', event, 'minimize'), true);
  assert.equal(await a.ipcMain.invoke('ws:titlebar:command', event, 'toggle-maximize'), true);
  a.window.emit('maximize');
  assert.deepEqual(wc.sentOn('ws:titlebar:state').at(-1), { inset: 138, height: 36, maximized: true });
  assert.equal(await a.ipcMain.invoke('ws:titlebar:command', event, 'toggle-maximize'), true);
  a.window.emit('unmaximize');
  assert.deepEqual(wc.sentOn('ws:titlebar:state').at(-1), { inset: 138, height: 36, maximized: false });
  assert.equal(await a.ipcMain.invoke('ws:titlebar:command', event, 'close'), true);
  assert.deepEqual(a.window.calls.map(([n]) => n), ['minimize', 'maximize', 'unmaximize', 'close']);
  assert.deepEqual(a.minimized, ['minimized']);
  assert.equal(overlayCalls, 0);

  // Local pages get { platform: 'linux' } on ws:titlebar:local-init.
  for (const name of ['index.html', 'python-missing.html']) {
    wc.navigate(pathToFileURL(path.join(__dirname, '..', 'ui', name)).href);
    assert.deepEqual(a.ipcMain.sendSync('ws:titlebar:local-init', senderEvent(wc)), { platform: 'linux' });
  }
  a.chrome.dispose();

  // Windows rejects unified caption commands even when unified.
  const win = attach({ platform: 'win32', isTitlebarSender: () => true });
  await win.ipcMain.invoke('ws:titlebar:report', senderEvent(win.window.webContents), true);
  assert.equal(await win.ipcMain.invoke('ws:titlebar:command', senderEvent(win.window.webContents), 'minimize'), false);
  assert.deepEqual(win.window.calls, []);
  win.chrome.dispose();
});

test('local titlebar init admits both bundled pages but never foreign or child frames', () => {
  const a = attach();
  const wc = a.window.webContents;
  for (const name of ['index.html', 'python-missing.html']) {
    wc.navigate(pathToFileURL(path.join(__dirname, '..', 'ui', name)).href);
    assert.deepEqual(a.ipcMain.sendSync('ws:titlebar:local-init', senderEvent(wc)), { platform: 'win32' });
    assert.equal(a.ipcMain.sendSync('ws:titlebar:local-init', senderEvent(wc, { url: wc.url })), null);
  }
  wc.navigate('https://example.com/');
  assert.equal(a.ipcMain.sendSync('ws:titlebar:local-init', senderEvent(wc)), null);
  a.chrome.dispose();
});

test('provisional, in-page and subframe navigation preserve the live unified document', async () => {
  const a = attach({ isTitlebarSender: () => true });
  const wc = a.window.webContents;
  const oldFrame = wc.mainFrame;
  await a.ipcMain.invoke('ws:titlebar:report', senderEvent(wc), true);
  for (const status of ['cancelled redirect', 'download', '204']) {
    wc.emit('did-start-navigation', {}, 'http://127.0.0.1:39417/next', false, true);
    wc.emit('did-stop-loading');
    assert.deepEqual(a.window.children, [], status);
  }
  wc.emit('did-start-navigation', {}, wc.url + '#hash', true, true);
  wc.emit('did-navigate-in-page', {}, wc.url + '#hash', true);
  wc.emit('did-frame-navigate', {}, wc.url, 200, 'OK', false, 1, 2);
  assert.deepEqual(a.window.children, []);
  wc.mainFrame = { url: wc.url };
  wc.emit('did-navigate', {}, wc.url, 200, 'OK');
  assert.deepEqual(a.window.children, [], 'wait for the new document report');
  assert.equal(await a.ipcMain.invoke('ws:titlebar:report', senderEvent(wc, oldFrame), true), null);
  wc.emit('dom-ready');
  assert.deepEqual(a.window.children, [a.chrome.view], 'no new report keeps legacy');
  await a.ipcMain.invoke('ws:titlebar:report', senderEvent(wc), true);
  assert.deepEqual(a.window.children, []);
  wc.isDestroyed = () => { throw new Error('disposed'); };
  assert.equal(await a.ipcMain.invoke('ws:titlebar:report', senderEvent(wc), true), null);
  a.chrome.dispose();
});

test('unified Alt tap, F10 and menu initials open the whole menu at measured CSS anchor', async () => {
  const popups = [];
  const a = attach({ isTitlebarSender: () => true,
    Menu: { getApplicationMenu: () => ({ popup: (opts) => popups.push(opts) }) } });
  const wc = a.window.webContents;
  wc.getZoomFactor = () => 1.5;
  await a.ipcMain.invoke('ws:titlebar:report', senderEvent(wc), true);
  a.ipcMain.deliver('ws:titlebar:anchor', senderEvent(wc), { x: 42, y: 36 });
  const press = (type, key, extra = {}) => {
    let prevented = false;
    wc.emit('before-input-event', { preventDefault() { prevented = true; } }, { type, key, ...extra });
    return prevented;
  };
  press('keyDown', 'Alt');
  assert.equal(press('keyUp', 'Alt'), true);
  assert.equal(press('keyDown', 'F10'), true);
  assert.equal(press('keyDown', 'e', { alt: true, code: 'KeyE' }), true);
  assert.equal(press('keyDown', 'q', { alt: true, code: 'KeyQ' }), false);
  assert.equal(press('keyDown', 'h', { alt: true, code: 'KeyH' }), false);
  assert.equal(popups.length, 3);
  for (const popup of popups) {
    assert.equal(popup.x, 63);
    assert.equal(popup.y, 54);
  }
  assert.equal(a.strip.sentOn(STRIP_CHANNELS.OPEN).length, 0);
  a.chrome.dispose();
});

test('transient initial zoom rejection recovers on did-finish-load and loadFile rejection is logged', async () => {
  const rejected = [];
  const onUnhandled = (reason) => rejected.push(reason);
  process.on('unhandledRejection', onUnhandled);
  try {
    const zoomOutcomes = [];
    let attempt = 0;
    class RecoveringView extends FakeView {
      constructor(options) {
        super(options);
        this.webContents.setVisualZoomLevelLimits = (...limits) => {
          attempt += 1;
          if (attempt === 1) {
            const pending = Promise.reject(new Error('Render frame was disposed before WebFrameMain could be accessed'));
            zoomOutcomes.push({ limits, outcome: 'rejected' });
            return pending;
          }
          zoomOutcomes.push({ limits, outcome: 'resolved' });
          return Promise.resolve();
        };
        this.webContents.loadFile = (file) => {
          this.webContents.loaded = file;
          return Promise.reject(new Error('ERR_ABORTED'));
        };
      }
    }
    const logs = [];
    const a = attach({ WebContentsView: RecoveringView, log: (line) => logs.push(line) });
    assert.deepEqual(zoomOutcomes, [{ limits: [1, 1], outcome: 'rejected' }]);
    a.strip.emit('did-finish-load');
    assert.deepEqual(zoomOutcomes, [
      { limits: [1, 1], outcome: 'rejected' },
      { limits: [1, 1], outcome: 'resolved' },
    ]);
    await new Promise((resolve) => setImmediate(resolve));
    assert.deepEqual(rejected, []);
    assert.equal(logs.filter((line) => line.includes('zoom')).length, 0);
    assert.ok(logs.some((line) => line.includes('ERR_ABORTED')));
    a.chrome.dispose();
  } finally {
    process.removeListener('unhandledRejection', onUnhandled);
  }
});

test('unexpected post-load setVisualZoomLevelLimits rejection is reported via chrome log', async () => {
  const rejected = [];
  const onUnhandled = (reason) => rejected.push(reason);
  process.on('unhandledRejection', onUnhandled);
  try {
    let attempt = 0;
    class PostLoadFailView extends FakeView {
      constructor(options) {
        super(options);
        this.webContents.setVisualZoomLevelLimits = () => {
          attempt += 1;
          if (attempt === 1) return Promise.resolve();
          return Promise.reject(new Error('unexpected zoom failure'));
        };
      }
    }
    const logs = [];
    const a = attach({ WebContentsView: PostLoadFailView, log: (line) => logs.push(line) });
    a.strip.emit('did-finish-load');
    await new Promise((resolve) => setImmediate(resolve));
    assert.deepEqual(rejected, []);
    assert.ok(logs.some((line) => line.includes('Could not lock the title strip zoom: unexpected zoom failure')));
    a.chrome.dispose();
  } finally {
    process.removeListener('unhandledRejection', onUnhandled);
  }
});

test('topInset is the height of the title row in every mode', async () => {
  const a = attach({ isTitlebarSender: (url) => url.startsWith('http://127.0.0.1:39417/') });
  const wc = a.window.webContents, event = senderEvent(wc);
  let zoom = 1;
  wc.getZoomFactor = () => zoom;
  assert.equal(a.chrome.topInset, 0, 'no title row before the document reports');
  await a.ipcMain.invoke('ws:titlebar:report', event, true);
  assert.equal(a.chrome.topInset, 36, 'unified: the page draws the row');
  zoom = 1.5;
  assert.equal(a.chrome.topInset, 54, 'and it scales with the page');
  zoom = 1.1;
  assert.equal(a.chrome.topInset, 40, 'rounded to whole pixels');
  wc.getZoomFactor = () => { throw new Error('gone'); };
  assert.equal(a.chrome.topInset, 36);
  wc.getZoomFactor = () => 1.5;
  await a.ipcMain.invoke('ws:titlebar:report', event, false);
  assert.deepEqual(a.window.children, [a.chrome.view]);
  assert.equal(a.chrome.topInset, STRIP_HEIGHT, 'the fallback strip does not scale');
  a.chrome.dispose();
  assert.equal(a.chrome.topInset, 0);
});

test('onLayout reports each title row change, and a throwing listener is contained', async () => {
  const seen = [];
  let a = null;
  a = attach({ isTitlebarSender: (url) => url.startsWith('http://127.0.0.1:39417/'),
    onLayout: () => { seen.push(a ? a.chrome.topInset : null); throw new Error('listener bug'); } });
  const event = senderEvent(a.window.webContents);
  const during = async (act) => { seen.length = 0; await act(); return seen.slice(); };
  assert.equal((await during(() => a.ipcMain.invoke('ws:titlebar:report', event, true))).at(-1), 36);
  assert.equal((await during(() => a.ipcMain.invoke('ws:titlebar:report', event, false))).at(-1), STRIP_HEIGHT);
  for (const name of ['resize', 'maximize', 'unmaximize']) {
    assert.ok((await during(() => a.window.emit(name))).length > 0, name);
  }
  assert.ok((await during(() => a.chrome.syncTitlebar())).length > 0, 'syncTitlebar');
});
