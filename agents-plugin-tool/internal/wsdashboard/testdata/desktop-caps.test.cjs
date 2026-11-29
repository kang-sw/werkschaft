// Run locally: node --test agents-plugin-tool/internal/wsdashboard/testdata/desktop-caps.test.cjs
// window.WsDesktopCaps (dashboard-desktop-caps.js): a shell's declared
// capabilities gate features; without a well-formed declaration each feature
// falls back to the bridge-global detection the dashboard used before. And
// the native speech adapter (dashboard-voice-native.js) under a declaration
// that lacks speech.v1: the bridge is never touched and nothing throws.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ASSETS = path.join(__dirname, '..', 'assets');
const read = name => fs.readFileSync(path.join(ASSETS, name), 'utf8');
const CAPS = read('dashboard-desktop-caps.js');
const VOICE = read('dashboard-voice-native.js');

function fakeWindow(extra) {
  const listeners = new Map();
  const win = {
    location: { origin: 'http://127.0.0.1:1' },
    navigator: { language: 'en-US' },
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type) || []; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatchEvent(ev) { (listeners.get(ev.type) || []).slice().forEach(fn => fn(ev)); return true; },
    setTimeout, clearTimeout,
    ...extra,
  };
  win.window = win;
  win.top = win;
  return win;
}

// load runs the sources with win as the global window, as the page does.
function load(win, ...sources) {
  const ctx = vm.createContext(win);
  win.CustomEvent = class CustomEvent { constructor(type, init) { this.type = type; this.detail = init && init.detail; } };
  for (const src of sources) vm.runInContext(src, ctx);
  return win;
}

const ALL = ['browser.v1', 'capture.v1', 'drag.v1', 'notify.v1', 'speech.v1', 'theme.v1', 'update.v1', 'runtime-update.v1', 'login.v1', 'daemon.v1'];
// The globals the 0.54.0 shell injects (shapes as the Tauri bridges).
function legacyGlobals() {
  return {
    wsDaemonNativeBrowser: { send() {} },
    wsDaemonNativeCapture: { capture() {} },
    wsDaemonNativeDrag: { start() {} },
    werkschaftNotify: { show() {} },
    werkschaftSpeech: { status() {}, start() {}, stop() {}, cancel() {} },
    werkschaftThemeBridge: { set() {} },
    werkschaftDesktop: { update: { onStatus() {} }, runtimeUpdate: { state() {} }, login: {}, daemon: {} },
  };
}

test('without a declaration every feature follows its bridge global', () => {
  const bare = load(fakeWindow(), CAPS).WsDesktopCaps;
  assert.equal(bare.present(), false);
  assert.equal(bare.shell(), '');
  assert.equal(bare.apiVersion(), 0);
  assert.equal(bare.shellVersion(), '');
  assert.equal(bare.features(), null);
  for (const f of ALL) assert.equal(bare.has(f), false, `${f} off in a plain browser`);
  const legacy = load(fakeWindow(legacyGlobals()), CAPS).WsDesktopCaps;
  for (const f of ALL) assert.equal(legacy.has(f), true, `${f} on with its global`);
  assert.equal(legacy.has('nope.v1'), false, 'an unknown feature is off');
  assert.equal(legacy.has(undefined), false);
});

test('the fallback is each caller\'s old check, read live', () => {
  const win = load(fakeWindow(), CAPS);
  const caps = win.WsDesktopCaps;
  win.wsDaemonNativeCapture = {};
  assert.equal(caps.has('capture.v1'), false, 'capture needs a capture function, as dashboard-stream.js checks');
  win.wsDaemonNativeCapture.capture = () => {};
  assert.equal(caps.has('capture.v1'), true);
  win.werkschaftDesktop = { login: {} };
  assert.equal(caps.has('update.v1'), false);
  assert.equal(caps.has('runtime-update.v1'), false);
  assert.equal(caps.has('login.v1'), true);
  win.werkschaftSpeech = {};
  assert.equal(caps.has('speech.v1'), true, 'a bridge injected after load is seen');
  delete win.werkschaftSpeech;
  assert.equal(caps.has('speech.v1'), false);
});

test('a declaration decides alone: a missing feature is off even with its global', () => {
  const decl = Object.freeze({ shell: 'electron', apiVersion: 1, shellVersion: '0.55.0', features: Object.freeze(ALL.filter(f => f !== 'speech.v1')) });
  const caps = load(fakeWindow({ ...legacyGlobals(), __wsDesktopCaps: decl }), CAPS).WsDesktopCaps;
  assert.equal(caps.present(), true);
  assert.equal(caps.shell(), 'electron');
  assert.equal(caps.apiVersion(), 1);
  assert.equal(caps.shellVersion(), '0.55.0');
  assert.equal(caps.has('speech.v1'), false, 'declared without speech');
  assert.equal(caps.has('runtime-update.v1'), true);
  assert.equal(caps.has('nope.v1'), false);
  const copy = caps.features();
  copy.push('speech.v1');
  assert.equal(caps.has('speech.v1'), false, 'features() is a copy');
  const bare = load(fakeWindow({ __wsDesktopCaps: { shell: 'electron', apiVersion: 1, features: ['speech.v1'] } }), CAPS).WsDesktopCaps;
  assert.equal(bare.has('speech.v1'), true, 'a declared feature without its global still reads on; callers check the bridge');
  assert.equal(bare.shellVersion(), '');
});

test('a malformed declaration counts as absent', () => {
  const bad = [null, 'electron', 7, [], {}, { shell: '', apiVersion: 1, features: [] }, { shell: 'electron', apiVersion: 0, features: [] },
    { shell: 'electron', apiVersion: 1.5, features: [] }, { shell: 'electron', apiVersion: '1', features: [] },
    { shell: 'electron', apiVersion: 1, features: 'speech.v1' }, { shell: 'electron', apiVersion: 1, features: [1] },
    { shell: 'electron', apiVersion: 1, shellVersion: 55, features: [] }];
  for (const decl of bad) {
    const caps = load(fakeWindow({ ...legacyGlobals(), __wsDesktopCaps: decl }), CAPS).WsDesktopCaps;
    assert.equal(caps.present(), false, JSON.stringify(decl));
    for (const f of ALL) assert.equal(caps.has(f), true, `${JSON.stringify(decl)}: ${f} falls back to its global`);
  }
  const throwing = fakeWindow();
  Object.defineProperty(throwing, '__wsDesktopCaps', { get() { throw new Error('boom'); } });
  assert.equal(load(throwing, CAPS).WsDesktopCaps.present(), false);
});

test('a second load keeps the first instance; forWindow reads another window', () => {
  const win = load(fakeWindow(), CAPS);
  const first = win.WsDesktopCaps;
  load(win, CAPS);
  assert.equal(win.WsDesktopCaps, first);
  const other = fakeWindow({ __wsDesktopCaps: { shell: 'electron', apiVersion: 2, features: ['drag.v1'] } });
  assert.equal(first.forWindow(other).apiVersion(), 2);
  assert.equal(first.forWindow(other).has('drag.v1'), true);
  assert.equal(first.present(), false);
});

// --- native speech under the gate -------------------------------------------

function speechWindow(extra) {
  const calls = [];
  const bridge = {
    status(l) { calls.push(['status', l]); return true; },
    start(l) { calls.push(['start', l]); return true; },
    stop() { calls.push(['stop']); return true; },
    cancel() { calls.push(['cancel']); return true; },
  };
  const registered = [];
  const win = fakeWindow({ werkschaftSpeech: bridge, __wsVoiceNativeNoAuto: true, ...extra });
  win.document = { querySelectorAll: () => win.__frames || [], documentElement: { contains: () => true } };
  load(win, CAPS, VOICE);
  const voiceInput = { registerBackend(b) { registered.push(b.id); }, unregisterBackend(id) { registered.push('-' + id); } };
  return { win, calls, registered, voiceInput };
}

test('without a declaration the speech bridge works as before', () => {
  const { win, calls, registered, voiceInput } = speechWindow();
  const a = win.WsVoiceNative.create({ window: win, isTop: true, voiceInput });
  assert.deepEqual(calls, [['status', 'en-US']]);
  assert.equal(a.getStatus().desktop, true);
  win.dispatchEvent({ type: 'ws-native-speech', detail: { type: 'ready', available: true, locale: 'en-US' } });
  assert.equal(a.getStatus().available, true);
  assert.deepEqual(registered, ['native']);
  a.destroy();
  const plain = fakeWindow({ __wsVoiceNativeNoAuto: true });
  plain.document = { querySelectorAll: () => [] };
  load(plain, CAPS, VOICE);
  const b = plain.WsVoiceNative.create({ window: plain, isTop: true, voiceInput });
  assert.deepEqual({ ...b.getStatus() }, { desktop: false, available: false, on_device: false, locale: '', reason: 'desktop_only', ready: true });
});

test('a declaration without speech.v1 leaves the bridge untouched and reads unavailable', async () => {
  const decl = { shell: 'electron', apiVersion: 1, features: ['browser.v1'] };
  const { win, calls, registered, voiceInput } = speechWindow({ __wsDesktopCaps: decl });
  const a = win.WsVoiceNative.create({ window: win, isTop: true, voiceInput });
  assert.deepEqual({ ...a.getStatus() }, { desktop: true, available: false, on_device: false, locale: '', reason: '', ready: true });
  assert.equal(a.refreshStatus('ko-KR'), false);
  win.dispatchEvent({ type: 'ws-native-speech-bridge' });
  win.dispatchEvent({ type: 'ws-native-speech', detail: { type: 'ready', available: true, locale: 'en-US' } });
  assert.equal(a.getStatus().available, false, 'a stray ready event cannot turn it on');
  assert.deepEqual(registered, [], 'no native backend registers');
  await assert.rejects(a.backend.start({ language: 'en' }), err => err.code === 'unavailable');
  await assert.rejects(a.backend.stop(), err => err.code === 'not_recording');
  assert.doesNotThrow(() => a.backend.cancel());
  // A framed composer asking for status hears "desktop, unavailable".
  const posted = [];
  const frameWin = { postMessage(m) { posted.push(m); } };
  win.__frames = [{ contentWindow: frameWin }];
  win.dispatchEvent({ type: 'message', origin: win.location.origin, source: frameWin, data: { wsVoiceRelay: true, op: 'status', locale: 'en' } });
  win.dispatchEvent({ type: 'message', origin: win.location.origin, source: frameWin, data: { wsVoiceRelay: true, op: 'start', locale: 'en' } });
  assert.equal(posted[0].desktop, true);
  assert.equal(posted[0].detail.available, false);
  assert.equal(posted[1].detail.code, 'unavailable');
  assert.deepEqual(calls, [], 'the speech bridge is never called');
  a.destroy();
});

test('a framed adapter applies the gated status from the top', () => {
  const top = { postMessage() {} };
  const win = fakeWindow({ __wsVoiceNativeNoAuto: true });
  win.top = top;
  win.document = { querySelectorAll: () => [] };
  load(win, CAPS, VOICE);
  const a = win.WsVoiceNative.create({ window: win, isTop: false });
  win.dispatchEvent({ type: 'message', origin: win.location.origin, source: top, data: { wsVoiceRelay: true, type: 'status', desktop: true, detail: { type: 'ready', available: false, on_device: false, locale: '', reason: '' } } });
  assert.equal(a.getStatus().desktop, true);
  assert.equal(a.getStatus().available, false);
  assert.equal(a.getStatus().reason, '');
});

test('a declaration with speech.v1 uses the bridge', () => {
  const decl = { shell: 'electron', apiVersion: 1, features: ['speech.v1'] };
  const { win, calls, voiceInput } = speechWindow({ __wsDesktopCaps: decl });
  const a = win.WsVoiceNative.create({ window: win, isTop: true, voiceInput });
  assert.deepEqual(calls, [['status', 'en-US']]);
  assert.equal(a.getStatus().desktop, true);
  a.destroy();
});
