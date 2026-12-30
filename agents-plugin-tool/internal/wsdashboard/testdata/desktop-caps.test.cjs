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
const { readAssetSource } = require('./asset-source.cjs');

const ASSETS = path.join(__dirname, '..', 'assets');
const read = name => fs.readFileSync(path.join(ASSETS, name), 'utf8');
const CAPS = read('dashboard-desktop-caps.js');
const VOICE = readAssetSource('wsdashboard', 'dashboard-voice-native.js');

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

const ALL = ['browser.v1', 'capture.v1', 'drag.v1', 'notify.v1', 'speech.v1', 'audio-duck.v1', 'theme.v1', 'update.v1', 'runtime-update.v1', 'login.v1', 'daemon.v1'];
// The globals the 0.54.0 shell injects (shapes as the Tauri bridges).
function legacyGlobals() {
  return {
    wsDaemonNativeBrowser: { send() {} },
    wsDaemonNativeCapture: { capture() {} },
    wsDaemonNativeDrag: { start() {} },
    werkschaftNotify: { show() {} },
    werkschaftAudioDuck: { duck() {}, heartbeat() {}, restore() {} },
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

test('audio duck capability is independent of speech, declared or legacy', () => {
  for (const features of [null, ['audio-duck.v1'], ['speech.v1']]) {
    const win = fakeWindow({ __wsVoiceNativeNoAuto: true, werkschaftAudioDuck: {} });
    if (features) win.__wsDesktopCaps = { shell: 'electron', apiVersion: 1, features };
    load(win, CAPS);
    assert.equal(win.WsDesktopCaps.has('audio-duck.v1'), !features || features.includes('audio-duck.v1'));
    assert.equal(win.WsDesktopCaps.has('speech.v1'), !!features && features.includes('speech.v1'));
  }
});

function relayEnv(top) {
  const win = fakeWindow({ __wsVoiceNativeNoAuto: true });
  win.top = top || win;
  const root = {};
  win.document = { documentElement: root };
  load(win, CAPS, VOICE);
  return { window: win, doc: win.document, root };
}
const plain = value => JSON.parse(JSON.stringify(value));
const deferredDuck = () => { let resolve; const promise = new Promise(r => { resolve = r; }); return { promise, resolve }; };
function duckClock() {
  let id = 0;
  const jobs = new Map();
  return {
    jobs, setInterval(fn, ms) { jobs.set(++id, { fn, ms }); return id; },
    clearInterval(id) { jobs.delete(id); }, tick() { [...jobs.values()].forEach(j => j.fn()); }
  };
}
test('framed audio relay validates origin/source and restores detached or closed owners including pending ducks', async () => {
  for (const mode of ['detach', 'closed', 'replace', 'pending', 'direct', 'restore']) {
    const top = relayEnv(), child = relayEnv(top.window), clock = duckClock(), calls = [], observers = [];
    const origin = 'http://127.0.0.1:1', d = deferredDuck();
    top.window.location = child.window.location = { origin };
    top.window.WsDesktopCaps = { present: () => true, has: feature => feature === 'audio-duck.v1' };
    const iframe = { contentWindow: child.window, isConnected: true, parentNode: top.root };
    top.doc.querySelectorAll = () => [iframe];
    top.window.MutationObserver = class {
      constructor(fn) { this.fn = fn; observers.push(this); }
      observe(target, options) { assert.equal(target, top.root); assert.deepEqual(plain(options), { childList: true, subtree: true }); }
      disconnect() { this.disconnected = true; }
    };
    top.window.werkschaftAudioDuck = {
      duck(p) { calls.push(['duck', p]); return mode === 'pending' ? d.promise : { ok: true, token: calls.length }; },
      heartbeat(t) { calls.push(['heartbeat', t]); return { ok: true }; },
      restore(t) { calls.push(['restore', t]); return { ok: true, restored: true }; }
    };
    top.window.postMessage = data => top.window.dispatchEvent({ type: 'message', origin, source: child.window, data });
    child.window.postMessage = data => child.window.dispatchEvent({ type: 'message', origin, source: top.window, data });
    const a = top.window.WsVoiceAudioDuck.create({ window: top.window });
    const b = child.window.WsVoiceAudioDuck.create({ window: child.window, setTimeout: clock.setInterval, clearTimeout: clock.clearInterval });
    for (const ev of [{ origin: 'https://evil', source: child.window }, { origin, source: {} }]) {
      top.window.dispatchEvent({ type: 'message', ...ev, data: { wsAudioDuckRelay: true, op: 'duck', percent: 1 } });
    }
    assert.equal(calls.length, 0);
    const p = b.duck(0);
    if (mode !== 'pending') {
      assert.equal((await p).token, 1);
      await b.heartbeat(1);
    }
    if (mode === 'restore') {
      assert.equal((await b.restore(1)).restored, true);
      assert.deepEqual(calls.at(-1), ['restore', 1]);
      assert.equal(observers[0].disconnected, true);
    } else if (mode === 'direct') {
      await a.duck(20);
      assert.equal(observers[0].disconnected, true);
      iframe.isConnected = false; observers[0].fn();
      assert.equal(calls.filter(c => c[0] === 'restore').length, 0);
    } else {
      if (mode === 'closed') child.window.closed = true;
      else if (mode === 'replace') iframe.contentWindow = {};
      else { iframe.isConnected = false; iframe.parentNode = null; }
      observers[0].fn();
      if (mode === 'pending') { d.resolve({ ok: true, token: 1 }); await p; }
      assert.deepEqual(calls.at(-1), ['restore', 1], mode);
      assert.equal(observers[0].disconnected, true);
    }
    b.destroy(); a.destroy();
    assert.equal(clock.jobs.size, 0);
  }
});

test('child relay ignores forged replies and settles pending promises on timeout and destroy', async () => {
  const env = relayEnv({ postMessage() {} }), clock = duckClock();
  const a = env.window.WsVoiceAudioDuck.create({ window: env.window,
    setTimeout: clock.setInterval, clearTimeout: clock.clearInterval, timeoutMs: 30 });
  const p = a.duck(15);
  for (const ev of [{ source: env.window.top, origin: 'https://evil' }, { source: {}, origin: env.window.location.origin }]) {
    env.window.dispatchEvent({ type: 'message', ...ev, data: { wsAudioDuckRelay: true, type: 'reply', reqId: 1, result: { ok: true, token: 99 } } });
  }
  assert.equal(clock.jobs.size, 1);
  clock.tick();
  assert.deepEqual(plain(await p), { ok: false, token: null });
  const pending = a.heartbeat(1);
  a.destroy();
  assert.deepEqual(plain(await pending), { ok: false, token: null });
  assert.equal(clock.jobs.size, 0);
});

test('guard accepts only valid tokens, cancels prior generations, and removes lifecycle listeners', async () => {
  for (const result of [null, {}, 0, -1, 1.5, { ok: false, token: 2 }, { ok: true, token: null }]) {
    const env = relayEnv(), clock = duckClock();
    const g = env.window.WsVoiceAudioDuck.createGuard({ win: env.window, getPercent: () => 15, isRecording: () => true,
      bridge: { duck: () => result }, setInterval: clock.setInterval, clearInterval: clock.clearInterval });
    g.engage(); await Promise.resolve(); await Promise.resolve();
    assert.equal(clock.jobs.size, 0);
    g.destroy();
  }
  const env = relayEnv(), clock = duckClock(), a = deferredDuck(), b = deferredDuck(), restored = [];
  let recording = true, next = a;
  const g = env.window.WsVoiceAudioDuck.createGuard({ win: env.window, getPercent: () => 0, isRecording: () => recording,
    bridge: { duck: () => next.promise, restore: t => restored.push(t) },
    setInterval: clock.setInterval, clearInterval: clock.clearInterval });
  g.engage(); g.release(); next = b; g.engage();
  b.resolve(2); await Promise.resolve(); await Promise.resolve(); await Promise.resolve();
  a.resolve(1); await Promise.resolve(); await Promise.resolve(); await Promise.resolve();
  assert.deepEqual(restored, [1]);
  assert.equal(clock.jobs.size, 1);
  recording = false; g.release(); g.destroy();
  assert.deepEqual(restored, [1, 2]);
  assert.equal(clock.jobs.size, 0);
  env.window.dispatchEvent({ type: 'pagehide' });
  assert.deepEqual(restored, [1, 2]);
});


test('folder drop legacy detection yields to declared capabilities', () => {
  const win = load(fakeWindow(), CAPS);
  for (const bridge of [undefined, {}, { pathFor: true }]) {
    win.werkschaftFolderDrop = bridge;
    assert.equal(win.WsDesktopCaps.has('folder-drop.v1'), false);
  }
  win.werkschaftFolderDrop = { pathFor() {} };
  assert.equal(win.WsDesktopCaps.has('folder-drop.v1'), true);
  win.__wsDesktopCaps = { shell: 'electron', apiVersion: 1, features: [] };
  assert.equal(win.WsDesktopCaps.has('folder-drop.v1'), false);
  win.__wsDesktopCaps.features.push('folder-drop.v1');
  win.werkschaftFolderDrop = undefined;
  assert.equal(win.WsDesktopCaps.has('folder-drop.v1'), true);
});

test('webcard and picker require a declared feature and the live bridge in the selected window', () => {
  const local = load(fakeWindow(), CAPS).WsDesktopCaps, host = fakeWindow();
  const caps = local.forWindow(host);
  const picker = { pick() {} }, webcard = { admit() {}, revoke() {} };
  host.werkschaftFolderPicker = picker;
  host.werkschaftWebcard = webcard;
  for (const shell of [null, 'electron', 'other']) {
    if (shell) host.__wsDesktopCaps = { shell, apiVersion: 1, features: shell === 'electron' ? [] : ['folder-picker.v1', 'webcard-subframe.v1'] };
    assert.equal(caps.folderPicker(), null);
    assert.equal(caps.webcard(), null);
  }
  host.__wsDesktopCaps = { shell: 'electron', apiVersion: 1, features: ['folder-picker.v1', 'webcard-subframe.v1'] };
  host.werkschaftFolderPicker = { pick: true };
  host.werkschaftWebcard = { admit() {} };
  assert.equal(caps.folderPicker(), null);
  assert.equal(caps.webcard(), null);
  host.werkschaftWebcard = webcard;
  assert.equal(caps.webcard(), webcard);
  host.werkschaftFolderPicker = picker;
  assert.equal(caps.folderPicker(), picker);
  assert.equal(local.webcard(), null);
  assert.equal(local.folderPicker(), null);
});

test('secondary declaration preserves voice routing and enabled audio bridges', () => {
  const PTT = readAssetSource('wsdashboard', 'dashboard-voice-ptt.js');
  for (const declared of [false, true]) {
    const win = fakeWindow({ werkschaftSecondary: true, __wsVoiceNativeNoAuto: true,
      werkschaftAudioDuck: { duck() {}, heartbeat() {}, restore() {} },
      werkschaftMeetingRecording: { start() {}, heartbeat() {}, stop() {} } });
    if (declared) win.__wsDesktopCaps = { shell: 'electron', apiVersion: 1, shellVersion: '1',
      features: ['capture.v1', 'capture.rect.v1', 'audio-duck.v1', 'meeting-recording.v1'] };
    win.document = { querySelectorAll: () => [] };
    load(win, CAPS, VOICE, PTT);
    const adapter = win.WsVoiceNative.create({ window: win, isTop: true });
    assert.equal(adapter.getStatus().desktop, false);
    assert.equal(win.WsVoicePTT.detectVoiceSource(null, { window: win }), 'browser');
    assert.equal(win.WsDesktopCaps.has('audio-duck.v1'), true);
    assert.equal(win.WsDesktopCaps.has('meeting-recording.v1'), true);
    const duck = win.WsVoiceAudioDuck.create({ window: win });
    assert.equal(duck.available(), true);
    duck.destroy();
    adapter.destroy();
  }
});

test('relay fallback preserves secondary input source with and without the shell user agent', () => {
  const RELAY = readAssetSource('wsdashboard', 'dashboard-companion-relay.js');
  for (const declared of [false, true]) for (const shellUA of [false, true]) {
    const win = fakeWindow({ werkschaftSecondary: true, performance: { now: () => 100 },
      navigator: { userAgent: shellUA ? 'Werkschaft/1' : 'Electron/45' } });
    if (declared) win.__wsDesktopCaps = { shell: 'electron', apiVersion: 1,
      features: ['capture.v1', 'capture.rect.v1'] };
    const handlers = {};
    win.doc = { documentElement: { getAttribute() { return null; } },
      addEventListener(name, fn) { handlers[name] = fn; } };
    load(win, CAPS, RELAY);
    const tracker = win.createRelayInputTracker(() => {});
    tracker.attachListeners({});
    handlers.input({ target: { id: 'ctext', tagName: 'TEXTAREA', matches: () => true } });
    assert.equal(tracker.read(false).typing.source, shellUA ? 'desktop' : 'browser');
    tracker.detachListeners();
  }
});

test('trace capability requires an explicit feature; bridge presence alone does not enable old shells', () => {
  const bridge = { state() {}, toggle() {}, onChange() {} };
  for (const features of [null, [], ['trace-capture.v1']]) {
    const win = fakeWindow({ werkschaftDesktop: { traceCapture: bridge } });
    if (features) win.__wsDesktopCaps = { shell: 'electron', apiVersion: 1, features };
    load(win, CAPS);
    assert.equal(win.WsDesktopCaps.has('trace-capture.v1'), !!features?.includes('trace-capture.v1'));
  }
});
