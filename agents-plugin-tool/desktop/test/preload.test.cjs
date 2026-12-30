'use strict';
// Runs electron/preload.cjs in a vm context: a fake window/document/location
// and a stubbed `electron` (contextBridge, ipcRenderer) through an injected
// require, so the gates and the exposed API are checked without Electron.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { DASHBOARD } = require('../electron/ipc-channels.cjs');

const SOURCE = fs.readFileSync(path.join(__dirname, '..', 'electron', 'preload.cjs'), 'utf8');
const ORIGIN = 'http://127.0.0.1:39417';
const CAPS = { platform: '', shell: 'electron', apiVersion: 1, shellVersion: '0.1.0', features: ['browser.v1', 'update.v1', 'notify.v1'] };
const DASHBOARD_GLOBALS = [
  '__wsDesktopCaps', 'werkschaftDesktop', 'werkschaftNotify', 'wsDaemonNativeCapture',
  'wsDaemonNativeDrag', 'wsDaemonNativeBrowser', 'werkschaftThemeBridge', 'werkschaftFrontendLog',
].sort();

class FakeTarget {
  constructor() { this.listeners = new Map(); this.dispatched = []; }
  addEventListener(name, fn) {
    if (!this.listeners.has(name)) this.listeners.set(name, []);
    this.listeners.get(name).push(fn);
  }
  dispatchEvent(event) {
    this.dispatched.push(event.type);
    for (const fn of this.listeners.get(event.type) || []) fn(event);
    return true;
  }
}

function element(attributes = {}) {
  const attrs = new Map(Object.entries(attributes));
  return {
    inert: false,
    hasAttribute: (name) => attrs.has(name),
    getAttribute: (name) => (attrs.has(name) ? attrs.get(name) : null),
    setAttribute: (name, value) => attrs.set(name, String(value)),
  };
}

/**
 * load({ init, origin, top, html, activation, invoke }) -> harness
 *   html: false => no <html> yet (the parser inserts it later).
 */
function load(options = {}) {
  const {
    init = { origin: ORIGIN, caps: CAPS, update: { channel: { version: '0.1.0', canary: false }, phase: { phase: 'none' } } },
    origin = ORIGIN, top = true, html = element(), activation = { isActive: true },
    invoke = () => Promise.resolve(true),
  } = options;
  const exposed = {};
  const sent = [];
  const invoked = [];
  const on = new Map();
  const observers = [];
  const timers = [];
  let now = options.now ?? 1000;
  const clock = { now: () => now, advance: (ms) => { now += ms; } };
  const electron = {
    webUtils: { getPathForFile: options.pathFor || (() => { throw new Error("not a File"); }) },
    contextBridge: { exposeInMainWorld: (key, value) => { exposed[key] = value; } },
    ipcRenderer: {
      sendSync: (channel) => {
        sent.push([channel]);
        if (init instanceof Error) throw init;
        return init;
      },
      send: (channel, payload) => sent.push([channel, payload]),
      invoke: (channel, payload) => { invoked.push([channel, payload]); return invoke(channel, payload); },
      on: (channel, fn) => { on.set(channel, [...(on.get(channel) || []), fn]); },
    },
  };
  const document = new FakeTarget();
  document.documentElement = html || null;
  document.querySelector = (selector) => selector === '#studioApp' && options.studioApp ? {} : null;
  const window = new FakeTarget();
  window.top = top ? window : {};
  const frames = [];
  Object.assign(window, { innerWidth: 512, innerHeight: 320, devicePixelRatio: 2.5,
    requestAnimationFrame: (fn) => frames.push(fn) });
  window.matchMedia = () => ({ matches: false, addEventListener() {} });
  class Event { constructor(type) { this.type = type; } }
  class CustomEvent extends Event { constructor(type, init2 = {}) { super(type); this.detail = init2.detail; } }
  class MutationObserver {
    constructor(fn) { this.fn = fn; this.targets = []; observers.push(this); }
    observe(target, opts) { this.targets.push([target, opts]); }
    disconnect() { this.disconnected = true; }
  }
  const context = vm.createContext({
    window, document, location: new URL(options.route || '/', origin), URL, TextEncoder, navigator: { userActivation: activation },
    performance: { now: () => now },
    Event, CustomEvent, MutationObserver, Promise, Array, Object, String, Number,
    setTimeout: (fn, ms) => { timers.push({ fn, ms, cleared: false }); return timers.length - 1; },
    clearTimeout: (id) => { if (timers[id]) timers[id].cleared = true; },
  });
  const wrapper = vm.runInContext(`(function (require, module, exports) {${SOURCE}\n})`, context);
  const module = { exports: {} };
  wrapper((name) => {
    if (name === 'electron') return electron;
    throw new Error(`preload required ${name}`);
  }, module, module.exports);
  return {
    exposed, sent, invoked, on, observers, timers, clock, document, window, activation, frames, location: context.location,
    emit: (channel, payload) => { for (const fn of on.get(channel) || []) fn({}, payload); },
    fireTimers: () => { for (const t of timers) if (!t.cleared) { t.cleared = true; t.fn(); } },
  };
}

const keys = (h) => Object.keys(h.exposed).sort();
// Objects built inside the vm have another realm's prototypes.
const plain = (value) => (value === undefined ? undefined : JSON.parse(JSON.stringify(value)));

test('the preload repeats exactly the channel names of ipc-channels.cjs', () => {
  const literal = SOURCE.match(/const CHANNELS = Object\.freeze\((\{[\s\S]*?\})\);/);
  assert.ok(literal, 'CHANNELS literal found');
  const channels = vm.runInNewContext(`(${literal[1]})`);
  assert.deepEqual({ ...channels }, { ...DASHBOARD });
});

test('webcard and picker bridges require explicit capabilities and sanitize their IPC', async () => {
  const features = ['folder-picker.v1', 'webcard-subframe.v1'];
  const init = { origin: ORIGIN, caps: { ...CAPS, features } };
  const h = load({ init, invoke: async channel => channel === DASHBOARD.FOLDER_PICK
    ? { canceled: false, path: '/fixture/site', ignored: 'no' } : true });
  assert.ok(Object.isFrozen(h.exposed.werkschaftWebcard));
  assert.ok(Object.isFrozen(h.exposed.werkschaftFolderPicker));
  const pair = { id: '0123456789abcdef01234567', origin: 'http://localhost:41001' };
  assert.equal(await h.exposed.werkschaftWebcard.admit({ ...pair, url: 'http://evil.test' }), true);
  assert.equal(await h.exposed.werkschaftWebcard.revoke(pair), true);
  assert.deepEqual(plain(await h.exposed.werkschaftFolderPicker.pick()), { canceled: false, path: '/fixture/site' });
  assert.deepEqual(plain(h.invoked), [
    [DASHBOARD.WEBCARD_ADMIT, pair], [DASHBOARD.WEBCARD_REVOKE, pair], [DASHBOARD.FOLDER_PICK, null],
  ]);
  h.activation.isActive = false;
  assert.deepEqual(plain(await h.exposed.werkschaftFolderPicker.pick()), { canceled: true });
  h.location.href = 'http://localhost:41002/';
  assert.equal(await h.exposed.werkschaftWebcard.admit(pair), false);
  for (const options of [{}, { init: { ...init, secondary: true } }, { init, top: false }, { init, html: element({ 'data-login-gate': '' }) }]) {
    const rejected = load(options);
    assert.equal(rejected.exposed.werkschaftWebcard, undefined);
    assert.equal(rejected.exposed.werkschaftFolderPicker, undefined);
  }
});

test('nothing is exposed for a null init, a wrong origin, a sub-frame or a failed handshake', () => {
  for (const options of [
    { init: null },
    { init: 'http://127.0.0.1:39417' },
    { init: { caps: CAPS } },
    { origin: 'http://127.0.0.1:39418' },
    { top: false },
    { init: new Error('no main process') },
  ]) {
    const h = load(options);
    assert.deepEqual(keys(h), [], JSON.stringify(options));
    assert.deepEqual(h.observers, []);
  }
});

test('the daemon login gate gets nothing, also when <html> arrives later', () => {
  assert.deepEqual(keys(load({ html: element({ 'data-login-gate': '' }) })), []);
  const late = load({ html: null });
  assert.deepEqual(keys(late), []);
  late.document.documentElement = element({ 'data-login-gate': '' });
  late.observers[0].fn();
  assert.deepEqual(keys(late), []);
  assert.ok(late.observers[0].disconnected);
});

test('the pinned dashboard gets exactly the bridge globals and a frozen caps object', () => {
  const h = load();
  assert.deepEqual(keys(h), DASHBOARD_GLOBALS);
  const caps = h.exposed.__wsDesktopCaps;
  assert.ok(Object.isFrozen(caps) && Object.isFrozen(caps.features));
  assert.deepEqual({ ...caps, features: [...caps.features] }, CAPS);
  assert.equal(h.exposed.werkschaftThemeBridge, true);
  assert.ok(Object.isFrozen(h.exposed.werkschaftDesktop));
  assert.deepEqual(Object.keys(h.exposed.werkschaftDesktop).sort(), ['copyDumpPath', 'daemon', 'login', 'onCardReload', 'onCompanionShortcut', 'runtimeUpdate', 'update']);
  assert.ok(h.window.dispatched.includes('werkschaft-update-ready'));
  for (const name of ['ws-daemon-native-capture-ready', 'ws-daemon-native-drag-ready', 'ws-daemon-native-browser-ready']) {
    assert.ok(h.document.dispatched.includes(name), name);
  }
  // The theme bridge reports the resolved theme once: unpinned is dark, even
  // though the fake OS prefers light.
  assert.deepEqual(h.sent.filter(([c]) => c === DASHBOARD.THEME), [[DASHBOARD.THEME, 'dark']]);
});

function crumb(seq, message = 'loading') {
  return { seq, t: 1700000000000, kind: 'console.warn', message };
}

function mirrored(h) {
  return plain(h.sent.filter(([name]) => name === DASHBOARD.FRONTEND_BREADCRUMBS).map(([, batch]) => batch));
}

test('the breadcrumb bridge rechecks the top document and pin before sending a queued delta', () => {
  assert.equal(DASHBOARD.FRONTEND_BREADCRUMBS, 'ws:frontend:breadcrumbs');
  for (const route of ['/login', '/?login=x', '/s/demo?frame=1', '/s/demo/fs/view']) {
    assert.equal(load({ route }).exposed.werkschaftFrontendLog, undefined, route);
  }
  for (const revoke of [
    h => { h.window.top = {}; },
    h => { h.location.href = 'http://127.0.0.1:39418/'; },
    h => { h.document.documentElement.setAttribute('data-login-gate', ''); },
  ]) {
    const h = load();
    const bridge = h.exposed.werkschaftFrontendLog;
    assert.ok(Object.isFrozen(bridge));
    assert.deepEqual(Object.keys(bridge), ['mirror']);
    assert.equal(bridge.mirror({ entries: [crumb(1)] }), undefined);
    bridge.mirror({ entries: [crumb(2)] });
    revoke(h);
    h.fireTimers();
    bridge.mirror({ entries: [crumb(3)], fatal: true });
    assert.deepEqual(mirrored(h), [{ entries: [crumb(1)] }]);
    assert.deepEqual(h.invoked, []);
  }
});

test('breadcrumb sends lead immediately, coalesce bursts on demand and expedite the first fatal', () => {
  const h = load();
  const { mirror } = h.exposed.werkschaftFrontendLog;
  const pending = () => h.timers.filter(timer => !timer.cleared);
  assert.deepEqual(pending(), []);
  mirror({ entries: [crumb(1)] });
  assert.deepEqual(mirrored(h), [{ entries: [crumb(1)] }]);
  assert.deepEqual(pending(), []);
  for (let i = 2; i <= 48; i++) mirror({ entries: [crumb(i)] });
  assert.equal(mirrored(h).length, 1);
  assert.equal(pending().length, 1);
  assert.ok(pending()[0].ms > 0);
  mirror({ entries: [crumb(49)], fatal: true });
  assert.deepEqual(mirrored(h)[1], {
    entries: Array.from({ length: 32 }, (_, i) => crumb(i + 18)), fatal: true,
  });
  assert.deepEqual(pending(), []);
  for (let i = 50; i <= 90; i++) mirror({ entries: [crumb(i, 'é'.repeat(1024))], fatal: true });
  assert.equal(mirrored(h).length, 2);
  assert.equal(pending().length, 1);
  h.clock.advance(pending()[0].ms);
  h.fireTimers();
  assert.equal(mirrored(h).length, 3);
  const batch = mirrored(h)[2];
  assert.equal(batch.fatal, true);
  assert.ok(Buffer.byteLength(JSON.stringify(batch)) <= 65536);
  assert.ok(batch.entries.length > 1 && batch.entries.length < 32);
  assert.deepEqual(batch.entries.map(e => e.seq), Array.from(batch.entries, (_, i) => 91 - batch.entries.length + i));
  assert.deepEqual(pending(), []);
});

test('preload drops malformed batches atomically and rejects replays before IPC', () => {
  const h = load();
  const { mirror } = h.exposed.werkschaftFrontendLog;
  for (const batch of [
    null, {}, { entries: [] }, { entries: [crumb(1)], fatal: 1 }, { entries: [crumb(1)], raw: {} },
    { entries: [crumb(2), crumb(1)] }, { entries: [crumb(1), crumb(1)] },
    { entries: [crumb(1), { ...crumb(2), data: {} }] }, { entries: [crumb(1, {})] },
    { entries: [crumb(1, 'é'.repeat(1025))] }, { entries: [{ ...crumb(1), kind: 'unknown' }] },
    { entries: Array.from({ length: 33 }, (_, i) => crumb(i + 1)) },
    { entries: Array.from({ length: 32 }, (_, i) => crumb(i + 1, 'é'.repeat(1024))) },
  ]) mirror(batch);
  assert.deepEqual(mirrored(h), []);
  mirror({ entries: [crumb(1)] });
  mirror({ entries: [crumb(1), crumb(2)], fatal: true });
  h.fireTimers();
  assert.deepEqual(mirrored(h), [{ entries: [crumb(1)] }]);
});

test('direct mirror calls mask standalone non-hex credentials before IPC', () => {
  const h = load();
  const entries = ['sk-', 'ghp_', 'AIza'].map((prefix, i) => crumb(i + 1, 'failed ' + prefix + 'z'.repeat(36)));
  h.exposed.werkschaftFrontendLog.mirror({ entries });
  assert.deepEqual(mirrored(h), [{ entries: entries.map(e => crumb(e.seq, 'failed [redacted]')) }]);
});

test('preload masks embedded secrets in every text field before asynchronous IPC', () => {
  const h = load();
  const messages = [
    'request https://privateUser:privateValue@example.test/a',
    'fetch /bundle?x=privateValue#privateFragment', '/asset#privateValue',
    'Bearer privateValue', 'Authorization: Basic privateValue',
    'Cookie: one=privateValue; two=privateValue', 'Set-Cookie: a=privateValue',
    '{"nested":{"session_key":"privateValue"}}', 'api-key=privateValue',
    'code_challenge=privateValue', 'device_code=privateValue', 'verifier=privateValue',
    'state=privateValue', 'otp=privateValue', 'ws_dashboard_localhost=privateValue',
    'eyJprivateValue.abcdefgh.privateValue', '0123456789abcdef0123456789abcdef',
    '<input type="password" value="privateValue">', '<script>privateValue</script>',
    'ws_dashboard_screenshot_render=privateValue',
  ];
  const entries = messages.map((message, i) => crumb(i + 1, message));
  entries.push({ ...crumb(entries.length + 1), source: 'x?x=privateValue', session: 'token=privateValue', tab: 'key=privateValue' });
  h.exposed.werkschaftFrontendLog.mirror({ entries });
  const [sent] = mirrored(h);
  assert.equal(sent.entries.length, entries.length);
  assert.equal(sent.entries.at(-1).message, 'loading');
  assert.doesNotMatch(JSON.stringify(sent), /privateUser|privateValue|privateFragment|0123456789abcdef|ajph/);
});

test('the theme bridge reports light only for a light root; auto, system, empty and invalid are dark', () => {
  const themes = (value) => load({ html: element({ 'data-theme': value }) }).sent.filter(([c]) => c === DASHBOARD.THEME).map(([, t]) => t);
  assert.deepEqual(themes('light'), ['light']);
  for (const v of ['dark', '', 'auto', 'system', 'bogus']) assert.deepEqual(themes(v), ['dark'], JSON.stringify(v));
});

test('an unconfigured updater (update null) exposes no update API', () => {
  const h = load({ init: { origin: ORIGIN, caps: CAPS, update: null } });
  assert.deepEqual(Object.keys(h.exposed.werkschaftDesktop).sort(), ['copyDumpPath', 'daemon', 'login', 'onCardReload', 'onCompanionShortcut', 'runtimeUpdate']);
  assert.ok(!h.window.dispatched.includes('werkschaft-update-ready'));
});

test('caps features are filtered to strings', () => {
  const h = load({ init: { origin: ORIGIN, caps: { ...CAPS, features: ['notify.v1', 3, null] } } });
  assert.deepEqual([...h.exposed.__wsDesktopCaps.features], ['notify.v1']);
});

test('werkschaftSpeech only with speech.v1', () => {
  assert.equal(load().exposed.werkschaftSpeech, undefined);
  const h = load({ init: { origin: ORIGIN, caps: { ...CAPS, features: [...CAPS.features, 'speech.v1'] } } });
  assert.ok(h.exposed.werkschaftSpeech);
  assert.ok(h.window.dispatched.includes('ws-native-speech-bridge'));
  assert.equal(h.exposed.werkschaftSpeech.start(' de_DE '), true);
  assert.deepEqual(plain(h.invoked.at(-1)), [DASHBOARD.SPEECH, { op: 'start', locale: 'de_DE' }]);
  h.exposed.werkschaftSpeech.stop();
  assert.deepEqual(plain(h.invoked.at(-1)), [DASHBOARD.SPEECH, { op: 'stop' }]);
  h.emit(DASHBOARD.SPEECH_EVENT, { type: 'final', text: 'hi' });
  assert.ok(h.window.dispatched.includes('ws-native-speech'));
});

test('degraded Linux caps reach the page with no tray feature or speech bridge', () => {
  const caps = require('../electron/main-policy.cjs').buildCaps({ shellVersion: '1.0.0', apiVersion: 1, tray: false, speech: false });
  const h = load({ init: { origin: ORIGIN, caps, update: null } });
  assert.equal(h.exposed.__wsDesktopCaps.features.includes('tray.v1'), false);
  assert.equal(h.exposed.__wsDesktopCaps.features.includes('speech.v1'), false);
  assert.equal(h.exposed.werkschaftSpeech, undefined);
});

test('a secondary window receives its marker and capture bridge', () => {
  const h = load({ init: { origin: ORIGIN, secondary: true } });
  assert.deepEqual(keys(h), ['__wsDesktopCaps', 'werkschaftSecondary', 'wsDaemonNativeCapture']);
  assert.equal(h.exposed.werkschaftSecondary, true);
});

test('<html> inserted later: the MutationObserver installs, DOMContentLoaded is the fallback', () => {
  const h = load({ html: null });
  assert.deepEqual(keys(h), []);
  assert.equal(h.observers.length, 1);
  h.observers[0].fn(); // still no <html>
  assert.deepEqual(keys(h), []);
  h.document.documentElement = element();
  h.observers[0].fn();
  assert.deepEqual(keys(h), DASHBOARD_GLOBALS);
  h.document.dispatchEvent({ type: 'DOMContentLoaded' });
  assert.equal(h.sent.filter(([c]) => c === DASHBOARD.THEME).length, 1, 'installed once');

  // The parser inserted <html> but no mutation was delivered.
  const fallback = load({ html: null });
  fallback.document.documentElement = element();
  fallback.document.dispatchEvent({ type: 'DOMContentLoaded' });
  assert.deepEqual(keys(fallback), DASHBOARD_GLOBALS);
});

function cameraPage(options = {}) {
  return load({
    init: { origin: ORIGIN, caps: { ...CAPS, features: ['capture.window.v1', 'capture.region-context.v1'] } },
    html: element({ 'data-assets': 'abc', 'data-mode': 'shell' }),
    ...options,
  });
}

test('camera requires the dashboard document and arm needs transient user activation', async () => {
  for (const options of [{ route: '/s/x/fs/view' }, { route: '/login' }, { route: '/?login=abc' },
    { html: element({ 'data-mode': 'shell', 'data-assets': 'abc', 'data-login-gate': '' }) },
    { html: element() }, { top: false }, { origin: 'https://other.test' }]) {
    const h = cameraPage(options);
    assert.equal(h.exposed.wsWindowCamera, undefined);
    assert.ok(!h.sent.some(([c]) => c === DASHBOARD.CAMERA_READY));
  }
  const h = cameraPage({ activation: { isActive: false } });
  const camera = h.exposed.wsWindowCamera;
  assert.deepEqual(Object.keys(camera).sort(), ['arm', 'cancel', 'capture', 'copy', 'list', 'onCollect', 'onEvent']);
  assert.ok(Object.isFrozen(camera));
  assert.equal(await camera.arm('a', 4), false);
  assert.equal(h.invoked.length, 0);
  h.activation.isActive = true;
  await camera.list();
  assert.equal(await camera.arm('a', 4), true);
  assert.deepEqual(plain(h.invoked), [[DASHBOARD.CAMERA_LIST, null], [DASHBOARD.CAMERA_ARM, { id: 'a', target: 4 }]]);
  h.activation.isActive = false;
  camera.cancel('a');
  assert.deepEqual(h.sent.at(-1), [DASHBOARD.CAMERA_CANCEL, 'a']);
  const events = [];
  const off = camera.onEvent((...args) => events.push(args));
  h.emit(DASHBOARD.CAMERA_EVENT, { type: 'cancelled' });
  off();
  h.emit(DASHBOARD.CAMERA_EVENT, {});
  assert.deepEqual(events, [[{ type: 'cancelled' }]]);
});

test('camera capture accepts user activation or a single-use 5s shortcut grant for the granted target', async () => {
  const h = cameraPage({ activation: { isActive: false } });
  const camera = h.exposed.wsWindowCamera;
  // Refused without user activation and without a shortcut grant.
  assert.equal(await camera.capture('a', 4), false);
  assert.equal(h.invoked.length, 0);

  // User activation permits capture directly.
  h.activation.isActive = true;
  assert.equal(await camera.capture('a', 4), true);
  assert.deepEqual(plain(h.invoked), [[DASHBOARD.CAMERA_CAPTURE, { id: 'a', target: 4 }]]);
  h.activation.isActive = false;

  // Main shortcut event grants one capture for the granted target before fan-out.
  let syncInvoke;
  camera.onEvent((ev) => {
    if (ev.type === 'shortcut' && ev.target === 9) syncInvoke = camera.capture('sync', 9);
  });
  h.emit(DASHBOARD.CAMERA_EVENT, { type: 'shortcut', target: 9 });
  assert.equal(await syncInvoke, true);
  assert.deepEqual(plain(h.invoked.at(-1)), [DASHBOARD.CAMERA_CAPTURE, { id: 'sync', target: 9 }]);
  assert.equal(await camera.capture('second', 9), false);

  // Bad arguments and wrong targets do not consume a valid grant.
  const before = h.invoked.length;
  h.emit(DASHBOARD.CAMERA_EVENT, { type: 'shortcut', target: 4 });
  assert.equal(await camera.capture(123, 4), false);
  assert.equal(await camera.capture('x'.repeat(129), 4), false);
  assert.equal(await camera.capture('bad', 4.5), false);
  assert.equal(await camera.capture('wrong-target', 2), false);
  assert.equal(h.invoked.length, before);
  h.clock.advance(4999);
  assert.equal(await camera.capture('ok', 4), true);
  assert.deepEqual(plain(h.invoked.at(-1)), [DASHBOARD.CAMERA_CAPTURE, { id: 'ok', target: 4 }]);
  // Consumed once: a repeat call fails.
  assert.equal(await camera.capture('again', 4), false);
  assert.equal(h.invoked.length, before + 1);

  // Expired grant (at and past 5000 ms) is refused.
  h.emit(DASHBOARD.CAMERA_EVENT, { type: 'shortcut', target: 7 });
  h.clock.advance(5000);
  assert.equal(await camera.capture('late', 7), false);
  assert.equal(h.invoked.length, before + 1);
});

test('camera capture consumes a matching shortcut grant even when user activation is active', async () => {
  const h = cameraPage({ activation: { isActive: true } });
  const camera = h.exposed.wsWindowCamera;

  // Pending grant for target 4; capturing an unrelated target (9) with activation
  // leaves the grant for target 4 intact.
  h.emit(DASHBOARD.CAMERA_EVENT, { type: 'shortcut', target: 4 });
  assert.equal(await camera.capture('other-active', 9), true);
  assert.deepEqual(plain(h.invoked.at(-1)), [DASHBOARD.CAMERA_CAPTURE, { id: 'other-active', target: 9 }]);

  // Capturing the granted target (4) while activation is still active consumes the grant.
  assert.equal(await camera.capture('matched-active', 4), true);
  assert.deepEqual(plain(h.invoked.at(-1)), [DASHBOARD.CAMERA_CAPTURE, { id: 'matched-active', target: 4 }]);

  // Once activation expires, the consumed grant cannot be reused.
  h.activation.isActive = false;
  assert.equal(await camera.capture('after-expiry', 4), false);
  assert.equal(h.invoked.length, 2);

  // Confirm an unrelated grant preserved across an activated capture still works after expiry.
  h.activation.isActive = true;
  h.emit(DASHBOARD.CAMERA_EVENT, { type: 'shortcut', target: 5 });
  assert.equal(await camera.capture('other-active-2', 8), true);
  h.activation.isActive = false;
  assert.equal(await camera.capture('preserved-after-expiry', 5), true);
  assert.deepEqual(plain(h.invoked.at(-1)), [DASHBOARD.CAMERA_CAPTURE, { id: 'preserved-after-expiry', target: 5 }]);
  assert.equal(await camera.capture('preserved-reused', 5), false);
  assert.equal(h.invoked.length, 4);
});

test('camera copy needs no activation and forwards only png and an optional text', async () => {
  let reply = { ok: true };
  const h = cameraPage({ activation: { isActive: false },
    invoke: () => (reply instanceof Error ? Promise.reject(reply) : Promise.resolve(reply)) });
  const camera = h.exposed.wsWindowCamera;
  const unavailable = { ok: false, code: 'unavailable' };
  const png = new Uint8Array([137, 80, 78, 71]);
  for (const payload of [undefined, null, 'x', {}, { png: 'abc' }, { png: [137, 80] }, { png: new Uint16Array(2) },
    { png: new DataView(new ArrayBuffer(2)) }, { png, text: 5 }, { png, text: null }]) {
    assert.deepEqual(plain(await camera.copy(payload)), unavailable);
  }
  assert.equal(h.invoked.length, 0);

  assert.deepEqual(plain(await camera.copy({ png, text: 'ctx', extra: true })), { ok: true });
  let [channel, sent] = h.invoked.at(-1);
  assert.equal(channel, DASHBOARD.CAMERA_COPY);
  assert.deepEqual(Object.keys(sent), ['png', 'text']);
  assert.equal(sent.png, png);
  assert.equal(sent.text, 'ctx');
  const buffer = new ArrayBuffer(4);
  for (const payload of [{ png: buffer }, { png, text: undefined }]) {
    assert.deepEqual(plain(await camera.copy(payload)), { ok: true });
    [channel, sent] = h.invoked.at(-1);
    assert.deepEqual(Object.keys(sent), ['png']);
    assert.equal(sent.png, payload.png);
  }
  reply = { ok: false, code: 'too-large' };
  assert.deepEqual(plain(await camera.copy({ png })), reply);
  for (reply of [true, null, new Error('no handler')]) {
    assert.deepEqual(plain(await camera.copy({ png })), unavailable);
  }
  const count = h.invoked.length;
  h.document.documentElement.setAttribute('data-login-gate', '');
  assert.deepEqual(plain(await camera.copy({ png, text: 'ctx' })), unavailable);
  assert.equal(h.invoked.length, count);
});

test('preload sends private paint confirmation only after two frames with camera controls hidden', async () => {
  const h = cameraPage();
  const ids = [];
  const off = h.exposed.wsWindowCamera.onCollect(async (...args) => {
    ids.push(args);
    h.document.documentElement.setAttribute('data-camera-chrome', 'hidden');
    return { nodes: [] };
  });
  const request = { id: 'a', token: 'secret' };
  h.emit(DASHBOARD.CAMERA_COLLECT, request);
  h.frames.shift()();
  assert.ok(!h.sent.some(([c]) => c === DASHBOARD.CAMERA_PREPARED));
  h.frames.shift()();
  assert.deepEqual(plain(h.sent.at(-1)), [DASHBOARD.CAMERA_PREPARED, { ...request, width: 512, height: 320, density: 2.5 }]);
  await new Promise(setImmediate);
  assert.deepEqual(plain(h.sent.at(-1)), [DASHBOARD.CAMERA_RESULT, { ...request, snapshot: '{"nodes":[]}' }]);
  off();
  h.document.documentElement.setAttribute('data-camera-chrome', '');
  h.emit(DASHBOARD.CAMERA_COLLECT, request);
  h.frames.shift()();
  h.frames.shift()();
  assert.deepEqual(ids, [['a']]);
  assert.equal(h.sent.filter(([c]) => c === DASHBOARD.CAMERA_PREPARED).length, 1);
});

test('secondary exposes just a bounded responder, including the dedicated studio document', async () => {
  const init = { origin: ORIGIN, secondary: true };
  const studio = { init, route: '/companion/studio?pack=user', html: element({ 'data-mode': 'rig-studio' }) };
  for (const options of [studio, { ...studio, studioApp: true, route: '/other' }, { init, route: studio.route }]) {
    assert.ok(!cameraPage(options).sent.some(([c]) => c === DASHBOARD.CAMERA_READY));
  }
  for (const options of [{ init, route: '/s/abc' }, { ...studio, studioApp: true }]) {
    const h = cameraPage(options);
    assert.ok(h.sent.some(([c]) => c === DASHBOARD.CAMERA_READY));
    assert.deepEqual(keys(h), ['__wsDesktopCaps', 'werkschaftSecondary', 'wsDaemonNativeCapture', 'wsWindowCamera']);
    assert.deepEqual(Object.keys(h.exposed.wsWindowCamera), ['onCollect']);
    assert.ok(!h.on.has(DASHBOARD.CAMERA_EVENT));
    for (const data of [{ nodes: Array(1501).fill(null) }, { nodes: ['界'.repeat(800000)] }]) {
      h.exposed.wsWindowCamera.onCollect(async () => data);
      h.emit(DASHBOARD.CAMERA_COLLECT, { id: 'a', token: 'private' });
      await new Promise(setImmediate);
      assert.deepEqual(plain(h.sent.at(-1)), [DASHBOARD.CAMERA_RESULT, { id: 'a', token: 'private', snapshot: null }]);
    }
  }
});

test('update commands and runtime apply / daemon replace need user activation', async () => {
  const h = load({ activation: { isActive: false } });
  const desktop = h.exposed.werkschaftDesktop;
  desktop.update.check();
  desktop.update.restart();
  assert.equal(h.sent.filter(([c]) => c === DASHBOARD.UPDATE).length, 0);
  assert.deepEqual(plain(await desktop.runtimeUpdate.apply()), { ok: false, error: 'user-activation' });
  assert.deepEqual(plain(await desktop.daemon.replace()), { ok: false, error: 'user-activation' });
  assert.equal(h.invoked.length, 0);

  h.activation.isActive = true;
  desktop.update.check();
  desktop.update.checkCanary();
  desktop.update.backToStable();
  desktop.update.download();
  desktop.update.skip();
  desktop.update.restart();
  assert.deepEqual(h.sent.filter(([c]) => c === DASHBOARD.UPDATE).map(([, p]) => p),
    ['check', 'canary', 'stable-return', 'download', 'skip', 'restart']);
  await desktop.runtimeUpdate.apply();
  await desktop.daemon.replace();
  assert.deepEqual(h.invoked.map(([c]) => c), [DASHBOARD.RUNTIME_APPLY, DASHBOARD.DAEMON_REPLACE]);
});

test('update status: the initial phase, then pushed statuses', () => {
  const h = load();
  const seen = [];
  h.exposed.werkschaftDesktop.update.onStatus((s) => seen.push(s));
  assert.deepEqual(plain(seen), [{ state: 'phase', phase: { phase: 'none' } }]);
  h.emit(DASHBOARD.UPDATE_STATUS, { state: 'checking', phase: { phase: 'none' } });
  assert.equal(seen.at(-1).state, 'checking');
  assert.deepEqual({ ...h.exposed.werkschaftDesktop.update.channel() }, { version: '0.1.0', canary: false });
});

// ---- held update notices and the dashboard-ready report --------------------------

const NOTICE = { id: 'a'.repeat(32), status: { state: 'apply-error', message: 'The last update failed.' } };
const sentOn = (h, channel) => plain(h.sent.filter(([name]) => name === channel).map(([, payload]) => payload ?? null));

test('a held update notice is acknowledged only after the subscriber has run', () => {
  const h = load();
  h.emit(DASHBOARD.UPDATE_NOTICE, NOTICE);
  assert.deepEqual([sentOn(h, DASHBOARD.UPDATE_NOTICE_READY), sentOn(h, DASHBOARD.UPDATE_NOTICE_ACK)], [[], []], 'nobody listens yet');
  const seen = [];
  h.exposed.werkschaftDesktop.update.onStatus(status => {
    assert.deepEqual(sentOn(h, DASHBOARD.UPDATE_NOTICE_ACK), [], 'not before the callback returned');
    seen.push(status.state);
  });
  assert.deepEqual(sentOn(h, DASHBOARD.UPDATE_NOTICE_READY), [null]);
  assert.deepEqual(seen, ['phase']);
  h.emit(DASHBOARD.UPDATE_NOTICE, NOTICE);
  assert.deepEqual(seen, ['phase', 'apply-error']);
  assert.deepEqual(sentOn(h, DASHBOARD.UPDATE_NOTICE_ACK), [NOTICE.id]);
  h.emit(DASHBOARD.UPDATE_NOTICE, NOTICE);
  assert.deepEqual(seen, ['phase', 'apply-error'], 'a repeat is acknowledged, not shown again');
  assert.deepEqual(sentOn(h, DASHBOARD.UPDATE_NOTICE_ACK), [NOTICE.id, NOTICE.id]);
});

test('a throwing subscriber, a login gate or a malformed notice is not acknowledged', () => {
  const h = load();
  let broken = false;
  h.exposed.werkschaftDesktop.update.onStatus(() => { if (broken) throw new Error('page error'); });
  broken = true;
  h.emit(DASHBOARD.UPDATE_NOTICE, NOTICE);
  broken = false;
  for (const bad of [null, {}, { id: 7, status: {} }]) h.emit(DASHBOARD.UPDATE_NOTICE, bad);
  h.document.documentElement.setAttribute('data-login-gate', '');
  h.emit(DASHBOARD.UPDATE_NOTICE, NOTICE);
  assert.deepEqual(sentOn(h, DASHBOARD.UPDATE_NOTICE_ACK), []);
});

test('only a loaded dashboard document reports itself ready', () => {
  const html = () => element({ 'data-mode': 'shell', 'data-assets': 'abc' });
  const h = load({ html: html() });
  assert.deepEqual(sentOn(h, DASHBOARD.DASHBOARD_READY), [], 'not before the load event');
  h.window.dispatchEvent({ type: 'load' });
  assert.deepEqual(sentOn(h, DASHBOARD.DASHBOARD_READY), [null]);
  for (const options of [{ html: element() }, { html: element({ 'data-mode': 'shell' }) }, { html: html(), route: '/s/x/fs/view' },
    { html: html(), route: '/login' }, { html: html(), route: '/?login=abc' }, { html: html(), top: false }, { html: html(), origin: 'http://127.0.0.1:39418' }]) {
    const other = load(options);
    other.window.dispatchEvent({ type: 'load' });
    assert.deepEqual(sentOn(other, DASHBOARD.DASHBOARD_READY), [], options.route || options.origin);
  }
  const gated = load({ html: html() });
  gated.document.documentElement.setAttribute('data-login-gate', '');
  gated.window.dispatchEvent({ type: 'load' });
  assert.deepEqual(sentOn(gated, DASHBOARD.DASHBOARD_READY), []);
});

test('runtimeUpdate, login and daemon map onto their channels', async () => {
  const h = load({ invoke: (channel) => Promise.resolve(channel === DASHBOARD.LOGIN_COPY ? 'yes' : { channel }) });
  const desktop = h.exposed.werkschaftDesktop;
  assert.deepEqual(await desktop.runtimeUpdate.state(), { channel: DASHBOARD.RUNTIME_STATE });
  assert.deepEqual(await desktop.daemon.info(), { channel: DASHBOARD.DAEMON_INFO });
  assert.equal(await desktop.login.copyLink(), false, 'only true counts as copied');
  const states = [];
  const off = desktop.runtimeUpdate.onChange((s) => states.push(s));
  h.emit(DASHBOARD.RUNTIME_CHANGED, { pending: null, applying: false, error: null });
  off();
  h.emit(DASHBOARD.RUNTIME_CHANGED, { pending: null, applying: true, error: null });
  assert.equal(states.length, 1);
  desktop.runtimeUpdate.dismiss();
  assert.deepEqual(h.sent.at(-1), [DASHBOARD.RUNTIME_DISMISS, undefined]);
});

test('bounded requests: notify clips and times out, drag checks the ticket, capture falls back', async () => {
  const h = load({ invoke: () => new Promise(() => {}) });
  const shown = h.exposed.werkschaftNotify.notify('t'.repeat(300), 'b\uD800', 'x');
  const [channel, payload] = h.invoked.at(-1);
  assert.equal(channel, DASHBOARD.NOTIFY);
  assert.equal(payload.title.length, 200);
  assert.equal(payload.body, 'b�');
  assert.equal(h.timers.at(-1).ms, 10000);
  h.fireTimers();
  assert.equal(await shown, false);

  assert.deepEqual(plain(await h.exposed.wsDaemonNativeDrag.start('../etc')), { ok: false, error: 'bad_ticket' });
  const drag = h.exposed.wsDaemonNativeDrag.start('0123456789abcdef0123456789abcdef');
  assert.equal(h.timers.at(-1).ms, 60000);
  h.fireTimers();
  assert.deepEqual(plain(await drag), { ok: false, error: 'timeout' });

  const refusing = load({ invoke: () => Promise.reject(new Error('no handler')) });
  assert.deepEqual(plain(await refusing.exposed.wsDaemonNativeCapture.capture()), { ok: false, error: 'screenshot_unavailable' });
});

test('capture forwards a plain rect and sends an empty payload otherwise', async () => {
  const h = load({ invoke: () => Promise.resolve({ ok: true }) });
  const rect = Object.create(null);
  Object.assign(rect, { x: 1, y: 2, width: 30, height: 40, ignored: true });
  await h.exposed.wsDaemonNativeCapture.capture({ rect });
  assert.deepEqual(plain(h.invoked.at(-1)), [DASHBOARD.CAPTURE, { rect: { x: 1, y: 2, width: 30, height: 40 } }]);
  for (const opts of [undefined, null, 1, 'capture', { rect: null }, { rect: [] }, { rect: 'capture' }]) {
    await h.exposed.wsDaemonNativeCapture.capture(opts);
    assert.deepEqual(plain(h.invoked.at(-1)), [DASHBOARD.CAPTURE, {}], JSON.stringify(opts));
  }
});

test('the browser bridge sends { op, ...fields } and forwards states with an id', () => {
  const h = load();
  const browser = h.exposed.wsDaemonNativeBrowser;
  assert.equal(browser.open('c1', 'https://example.com/', { x: '1', y: 2, w: 3, h: 'x' }), true);
  assert.deepEqual(plain(h.sent.at(-1)), [DASHBOARD.BROWSER,
    { op: 'open', id: 'c1', url: 'https://example.com/', bounds: { x: 1, y: 2, w: 3, h: 0 }, visible: true }]);
  const states = [];
  browser.onState((s) => states.push(s));
  h.emit(DASHBOARD.BROWSER_STATE, { id: 'c1', title: 'x' });
  h.emit(DASHBOARD.BROWSER_STATE, { title: 'no id' });
  assert.deepEqual(plain(states), [{ id: 'c1', title: 'x' }]);
});

test('browser.v2 methods send messages the main-process parser accepts', () => {
  const { parseRequest, OPS } = require('../electron/browser-msg.cjs');
  const h = load();
  const browser = h.exposed.wsDaemonNativeBrowser;
  const bounds = { x: 1, y: 2, w: 3, h: 4 };
  const url = 'https://example.com/';
  const open = { op: 'open', id: 'c1', url, bounds, visible: true };
  const cases = [
    // Without a key the message is browser.v1's, whatever `covered` says.
    [() => browser.open('c1', url, bounds), open],
    [() => browser.open('c1', url, bounds, true, undefined, true), open],
    [() => browser.open('c1', url, bounds, true, null, true), open],
    [() => browser.open('c1', url, bounds, true, 's1:web-1'.replace(':', '_')),
      { ...open, cardKey: 's1_web-1', covered: false }],
    [() => browser.open('c1', url, bounds, false, 'k', true), { ...open, visible: false, cardKey: 'k', covered: true }],
    [() => browser.navigate('c1', url), { op: 'navigate', id: 'c1', url }],
    [() => browser.setCover('c1', 1), { op: 'setCover', id: 'c1', covered: true }],
    [() => browser.setCover('c1', false), { op: 'setCover', id: 'c1', covered: false }],
    [() => browser.snapshotReady('c1', 7), { op: 'snapshotReady', id: 'c1', gen: 7 }],
    [() => browser.setPageZoom('c1', 125), { op: 'setPageZoom', id: 'c1', zoomPercent: 125 }],
    [() => browser.resetPageZoom('c1'), { op: 'resetPageZoom', id: 'c1' }],
    [() => browser.stop('c1'), { op: 'stop', id: 'c1' }],
    [() => browser.hardReload('c1'), { op: 'hardReload', id: 'c1' }],
    [() => browser.edit('c1', 'paste'), { op: 'edit', id: 'c1', action: 'paste' }],
    [() => browser.openExternal('c1', url), { op: 'openExternal', id: 'c1', url }],
    [() => browser.discard('k'), { op: 'discard', cardKey: 'k' }],
  ];
  const seen = new Set();
  for (const [call, expected] of cases) {
    assert.equal(call(), true, expected.op);
    const [channel, payload] = h.sent.at(-1);
    assert.equal(channel, DASHBOARD.BROWSER);
    assert.deepEqual(plain(payload), expected);
    const { request, reason } = parseRequest(expected.op, plain(payload));
    assert.ok(request, `${expected.op}: ${reason}`);
    seen.add(expected.op);
  }
  for (const op of ['open', 'setCover', 'snapshotReady', 'setPageZoom', 'resetPageZoom', 'stop', 'hardReload', 'edit', 'openExternal', 'discard']) {
    assert.ok(seen.has(op) && OPS[op], op);
  }
  const states = [];
  browser.onState((s) => states.push(s));
  const events = [
    { id: 'c1', event: 'state', zoomPercent: 100 },
    { id: 'c1', event: 'snapshot', gen: 2, dataUrl: 'data:image/jpeg;base64,AA==' },
    { id: 'c1', event: 'load-failed', url, code: -105, description: 'ERR_NAME_NOT_RESOLVED' },
  ];
  for (const event of events) h.emit(DASHBOARD.BROWSER_STATE, event);
  assert.deepEqual(plain(states), events);
});

test('titlebar acknowledges layout before setting the attribute and requires activation', async () => {
  let acknowledge;
  const h = load({ init: { origin: ORIGIN, caps: { ...CAPS, platform: 'win32' } },
    invoke: (channel) => channel === DASHBOARD.TITLEBAR_REPORT ? new Promise((resolve) => { acknowledge = resolve; }) : Promise.resolve(true) });
  assert.equal(h.document.documentElement.hasAttribute('data-desktop-titlebar'), false);
  acknowledge({ unified: true, platform: 'win32', inset: 138, height: 36, maximized: false });
  await Promise.resolve();
  assert.equal(h.document.documentElement.getAttribute('data-desktop-titlebar'), 'win32');
  assert.ok(h.window.dispatched.includes('ws-titlebar-change'));
  h.activation.isActive = false;
  const count = h.invoked.length;
  assert.equal(await h.exposed.__wsDesktopTitlebar.popup({ x: 20, y: 36 }), false);
  assert.equal(h.invoked.length, count);
  h.activation.isActive = true;
  assert.equal(await h.exposed.__wsDesktopTitlebar.popup({ x: 20, y: 36 }), true);
  assert.equal(h.invoked.at(-1)[0], DASHBOARD.TITLEBAR_POPUP);
});

test('Linux titlebar sets data-desktop-titlebar=linux and activation-gates caption commands', async () => {
  let acknowledge;
  const h = load({ init: { origin: ORIGIN, caps: { ...CAPS, platform: 'linux' } },
    invoke: (channel) => channel === DASHBOARD.TITLEBAR_REPORT ? new Promise((resolve) => { acknowledge = resolve; }) : Promise.resolve(true) });
  assert.equal(h.document.documentElement.hasAttribute('data-desktop-titlebar'), false);
  assert.equal(await h.exposed.__wsDesktopTitlebar.minimize(), false, 'refused before acknowledgement');
  acknowledge({ unified: true, platform: 'linux', inset: 138, height: 36, maximized: false });
  await Promise.resolve();
  assert.equal(h.document.documentElement.getAttribute('data-desktop-titlebar'), 'linux');
  assert.ok(h.window.dispatched.includes('ws-titlebar-change'));
  h.activation.isActive = false;
  const before = h.invoked.length;
  assert.equal(await h.exposed.__wsDesktopTitlebar.minimize(), false);
  assert.equal(await h.exposed.__wsDesktopTitlebar.toggleMaximize(), false);
  assert.equal(await h.exposed.__wsDesktopTitlebar.close(), false);
  assert.equal(h.invoked.length, before);
  h.activation.isActive = true;
  assert.equal(await h.exposed.__wsDesktopTitlebar.minimize(), true);
  assert.equal(await h.exposed.__wsDesktopTitlebar.toggleMaximize(), true);
  assert.equal(await h.exposed.__wsDesktopTitlebar.close(), true);
  assert.deepEqual(h.invoked.slice(before), [
    [DASHBOARD.TITLEBAR_COMMAND, 'minimize'],
    [DASHBOARD.TITLEBAR_COMMAND, 'toggle-maximize'],
    [DASHBOARD.TITLEBAR_COMMAND, 'close'],
  ]);
});

test('notify accepts additive options and exposes removable click subscriptions and attention clear', async () => {
  const h = load();
  const api = h.exposed.werkschaftNotify;
  assert.equal(await api.notify('T', 'B', 'tag'), true);
  assert.deepEqual(plain(h.invoked.at(-1)), [DASHBOARD.NOTIFY, { title: 'T', body: 'B', tag: 'tag' }]);
  const opts = { urgency: 'alarm', sessionId: 'abc', topic: 'topic', ignored: true };
  assert.equal(await api.notify('T', 'B', 'tag', opts), true);
  assert.deepEqual(plain(h.invoked.at(-1)[1]), { title: 'T', body: 'B', tag: 'tag', urgency: 'alarm', sessionId: 'abc', topic: 'topic' });
  const clicks = [];
  const off = api.onClick((n) => clicks.push(n));
  api.onClick(null)();
  h.emit(DASHBOARD.NOTIFY_CLICK, { tag: 'tag', sessionId: 'abc', topic: 'topic' });
  off();
  h.emit(DASHBOARD.NOTIFY_CLICK, { tag: 'again' });
  assert.deepEqual(plain(clicks), [{ tag: 'tag', sessionId: 'abc', topic: 'topic' }]);
  api.clearAttention();
  assert.deepEqual(h.sent.at(-1), [DASHBOARD.NOTIFY_CLEAR_ATTENTION, undefined]);
  const secondary = load({ init: { origin: ORIGIN, caps: CAPS, secondary: true } });
  assert.equal(secondary.exposed.werkschaftSecondary, true);
  assert.equal(secondary.exposed.werkschaftNotify, undefined);
});

test('audio-duck.v1 independently exposes a frozen tokenized IPC bridge', async () => {
  for (const speech of [false, true]) {
    for (const audioDuck of [false, true]) {
      const features = [...CAPS.features, ...(speech ? ['speech.v1'] : []), ...(audioDuck ? ['audio-duck.v1'] : [])];
      const h = load({ init: { origin: ORIGIN, caps: { ...CAPS, features } },
        invoke: (_channel, payload) => Promise.resolve({ ok: true, token: payload.token ?? 42 }) });
      assert.equal(!!h.exposed.werkschaftSpeech, speech);
      const bridge = h.exposed.werkschaftAudioDuck;
      assert.equal(!!bridge, audioDuck);
      if (!audioDuck) continue;
      assert.ok(Object.isFrozen(bridge));
      assert.deepEqual(Object.keys(bridge).sort(), ['duck', 'heartbeat', 'restore']);
      assert.deepEqual(await bridge.duck(15), { ok: true, token: 42 });
      assert.deepEqual(await bridge.heartbeat(42), { ok: true, token: 42 });
      assert.deepEqual(await bridge.restore(42), { ok: true, token: 42 });
      assert.deepEqual(plain(h.invoked), [
        [DASHBOARD.AUDIO_DUCK, { op: 'duck', percent: 15 }],
        [DASHBOARD.AUDIO_DUCK, { op: 'heartbeat', token: 42 }],
        [DASHBOARD.AUDIO_DUCK, { op: 'restore', token: 42 }],
      ]);
    }
  }
});

test('secondary audio duck respects the origin, top-frame and login gates', () => {
  const init = { origin: ORIGIN, secondary: true, audioDuck: true };
  const h = load({ init });
  assert.deepEqual(Object.keys(h.exposed).sort(), ['__wsDesktopCaps', 'werkschaftAudioDuck', 'werkschaftSecondary', 'wsDaemonNativeCapture']);
  for (const options of [{ top: false }, { origin: 'https://evil.test' }, { html: element({ 'data-login-gate': '' }) }]) {
    assert.equal(load({ init, ...options }).exposed.werkschaftAudioDuck, undefined);
  }
  assert.equal(load({ init: { ...init, audioDuck: false } }).exposed.werkschaftAudioDuck, undefined);
});

test('meeting recording is frozen, capability gated, and sends only operation and token', async () => {
  assert.equal(load().exposed.werkschaftMeetingRecording, undefined);
  const h = load({ init: { origin: ORIGIN, caps: { ...CAPS, features: [...CAPS.features, 'meeting-recording.v1'] } } });
  const api = h.exposed.werkschaftMeetingRecording;
  assert.ok(Object.isFrozen(api));
  await api.start(); await api.heartbeat(7); await api.stop(7);
  assert.deepEqual(JSON.parse(JSON.stringify(h.invoked.slice(-3))), [
    ['ws:meeting-recording', { op: 'start' }],
    ['ws:meeting-recording', { op: 'heartbeat', token: 7 }],
    ['ws:meeting-recording', { op: 'stop', token: 7 }],
  ]);
});


test('folder-drop bridge is gated, frozen, and returns only paths', () => {
  assert.equal(load().exposed.werkschaftFolderDrop, undefined);
  const init = { origin: ORIGIN, caps: { ...CAPS, features: ['folder-drop.v1'] } };
  const file = {};
  const bridge = load({ init, pathFor: f => { if (f !== file) throw new Error('not File'); return '/folder'; } }).exposed.werkschaftFolderDrop;
  assert.ok(Object.isFrozen(bridge));
  assert.deepEqual(Object.keys(bridge), ['pathFor']);
  assert.equal(bridge.pathFor(file), '/folder');
  for (const f of [null, undefined, {}]) assert.equal(bridge.pathFor(f), '');
  for (const p of [null, undefined, 42]) assert.equal(load({ init, pathFor: () => p }).exposed.werkschaftFolderDrop.pathFor(file), '');
  for (const opts of [{ top: false }, { origin: 'http://evil' }, { html: element({ 'data-login-gate': '' }) }])
    assert.equal(load({ init, ...opts }).exposed.werkschaftFolderDrop, undefined);
});

test('secondary declarations match capture and enabled audio installations', () => {
  const policy = require('../electron/main-policy.cjs');
  for (const audioDuck of [false, true]) for (const meeting of [false, true]) {
    const caps = policy.buildCaps({ shellVersion: '1', apiVersion: 1, audioDuck });
    const init = policy.initAnswer({ isSecondaryWindow: true, isMainFrame: true,
      frameUrl: ORIGIN + '/', pin: ORIGIN,
      caps: { ...caps, features: caps.features.filter(f => meeting || f !== 'meeting-recording.v1') } });
    const h = load({ init });
    assert.deepEqual(plain(h.exposed.__wsDesktopCaps.features), ['capture.v1', 'capture.rect.v1',
      ...(audioDuck ? ['audio-duck.v1'] : []), ...(meeting ? ['meeting-recording.v1'] : [])]);
    assert.equal(typeof h.exposed.wsDaemonNativeCapture.capture, 'function');
    assert.equal(!!h.exposed.werkschaftAudioDuck, audioDuck);
    assert.equal(!!h.exposed.werkschaftMeetingRecording, meeting);
    for (const options of [{ top: false }, { origin: 'https://evil.test' }, { html: element({ 'data-login-gate': '' }) }]) {
      const denied = load({ init, ...options });
      assert.equal(denied.exposed.__wsDesktopCaps, undefined);
      assert.equal(denied.exposed.wsDaemonNativeCapture, undefined);
    }
  }
});

test('dashboard preload rejects a local crash handshake and relays only identified card crashes', () => {
  assert.deepEqual(keys(load({ route: 'file:///app/ui/index.html', init: { update: null } })), []);
  const h = load();
  const states = [];
  h.exposed.wsDaemonNativeBrowser.onState(state => states.push(state));
  const crash = { event: 'error', code: 'renderer-crashed' };
  h.emit(DASHBOARD.BROWSER_STATE, crash);
  h.emit(DASHBOARD.BROWSER_STATE, { ...crash, id: 'card' });
  assert.deepEqual(plain(states), [{ ...crash, id: 'card' }]);
  assert.equal(h.exposed.werkschaftLocal, undefined);
});

test('trace bridge is capability gated, activation gated and unsubscribes snapshots', async () => {
  for (const features of [[], ['trace-capture.v1']]) {
    const h = load({ init: { origin: ORIGIN, caps: { ...CAPS, features } },
      invoke: () => Promise.resolve({ phase: 'recording', revision: 2 }) });
    const api = h.exposed.werkschaftDesktop.traceCapture;
    if (!features.length) { assert.equal(api, undefined); continue; }
    assert.ok(Object.isFrozen(api));
    assert.equal((await api.state()).revision, 2);
    h.activation.isActive = false;
    assert.equal(await api.toggle(), null);
    assert.equal(h.invoked.filter(([c]) => c === DASHBOARD.TRACE_TOGGLE).length, 0);
    h.activation.isActive = true;
    assert.equal((await api.toggle()).phase, 'recording');
    const seen = [];
    api.onChange(() => { throw Error('listener'); });
    const off = api.onChange(s => seen.push(s));
    h.emit(DASHBOARD.TRACE_CHANGED, { phase: 'idle', revision: 3 });
    assert.deepEqual(plain(seen), [{ phase: 'idle', revision: 3 }]);
    off(); h.emit(DASHBOARD.TRACE_CHANGED, { phase: 'recording', revision: 4 });
    assert.equal(seen.length, 1);
  }
});

test('onCardReload is pinned top-frame only, ignores payload, unsubscribes, and rechecks gates on delivery', () => {
  for (const route of ['/', '/s/demo?frame=1']) {
    const h = load({ route });
    const calls = [];
    assert.equal(typeof h.exposed.werkschaftDesktop.onCardReload, 'function');
    assert.equal(h.exposed.werkschaftDesktop.onCardReload(null)(), false);
    const offThrow = h.exposed.werkschaftDesktop.onCardReload(() => { throw new Error('listener'); });
    const off = h.exposed.werkschaftDesktop.onCardReload((...args) => calls.push(args));
    h.emit(DASHBOARD.CARD_RELOAD, { ignored: true });
    assert.deepEqual(calls, [[]], route);
    assert.equal(off(), true);
    assert.equal(off(), false);
    offThrow();
    h.emit(DASHBOARD.CARD_RELOAD);
    assert.equal(calls.length, 1, route);
  }

  for (const revoke of [
    (h) => { h.window.top = {}; },
    (h) => { h.location.href = 'http://127.0.0.1:39418/'; },
    (h) => { h.document.documentElement.setAttribute('data-login-gate', ''); },
  ]) {
    const h = load();
    let count = 0;
    h.exposed.werkschaftDesktop.onCardReload(() => { count += 1; });
    h.emit(DASHBOARD.CARD_RELOAD);
    revoke(h);
    h.emit(DASHBOARD.CARD_RELOAD);
    assert.equal(count, 1);
  }

  for (const options of [
    { top: false },
    { origin: 'http://127.0.0.1:39418' },
    { html: element({ 'data-login-gate': '' }) },
    { init: { origin: ORIGIN, secondary: true } },
  ]) {
    assert.equal(load(options).exposed.werkschaftDesktop, undefined, JSON.stringify(options));
  }
});
