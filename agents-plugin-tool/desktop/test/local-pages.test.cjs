'use strict';
// electron/local-pages.cjs (recovery.rs + updates.rs Origin::Local) and its
// preload electron/local-preload.cjs.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { EventEmitter } = require('node:events');
const { pathToFileURL } = require('node:url');
const {
  LOCAL_CHANNELS, ACTIONS, NOTICES, CONNECT_PAGE, isConnectUrl, recoveryPayload, normalizeStartupProgress, installLocalPages,
} = require('../electron/local-pages.cjs');
const { splashStrings } = require('../electron/i18n.cjs');
const { FakeIpcMain, FakeWebContents, FakeWindow, senderEvent, loadPreload, tick } = require('./e1-fakes.cjs');

const CONNECT = pathToFileURL(CONNECT_PAGE).href;
const PRELOAD = path.join(__dirname, '..', 'electron', 'local-preload.cjs');

function setup(t, overrides = {}) {
  const logs = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-logs-'));
  t.after(() => fs.rmSync(logs, { recursive: true, force: true }));
  const ipcMain = new FakeIpcMain();
  const contents = new FakeWebContents(CONNECT);
  const window = new FakeWindow(contents);
  const runtime = Object.assign(new EventEmitter(), {
    pin: null,
    progress: null,
    pinned() { return this.pin; },
    startupProgress() { return this.progress; },
    connects: [],
    async connect(intent) { this.connects.push(intent); },
  });
  const updater = Object.assign(new EventEmitter(), {
    current: { state: 'phase', phase: { phase: 'none' } },
    commands: [],
    status() { return this.current; },
    channel() { return { name: 'stable' }; },
    command(cmd) { this.commands.push(cmd); return Promise.resolve(null); },
  });
  const clipboard = { texts: [], writeText(text) { this.texts.push(text); } };
  const opened = [];
  const shell = { openPath: async (p) => { opened.push(p); return ''; } };
  const pages = installLocalPages({
    ipcMain, getMainWindow: () => window, runtime, updater, clipboard, shell, paths: { logs },
    env: { HOME: '/Users/someone' }, platform: 'darwin', ...overrides,
  });
  return { logs, ipcMain, contents, window, runtime, updater, clipboard, opened, pages, event: senderEvent(contents) };
}

test('the daemon notice is re-exported for main.cjs', () => {
  assert.equal(require('../electron/local-pages.cjs').showDaemonNotice, require('../electron/daemon-notice.cjs').showDaemonNotice);
});

test('only the exact bundled connect view counts', () => {
  assert.ok(isConnectUrl(CONNECT));
  for (const url of [CONNECT + '?x=1', CONNECT + '#f', pathToFileURL(path.join(path.dirname(CONNECT_PAGE), 'python-missing.html')).href,
    'http://127.0.0.1:39417/', 'file:///index.html', null]) {
    assert.ok(!isConnectUrl(url), String(url));
  }
});

test('recovery payloads come from diagnostics, connect errors or a bare reason', () => {
  assert.equal(recoveryPayload(null), null);
  const diag = { reason: 'x', lkg: 'none' };
  assert.equal(recoveryPayload(diag), diag);
  assert.deepEqual(recoveryPayload(JSON.stringify(diag)), diag);
  const error = Object.assign(new Error('spawn failed'), { code: 'launch', diagnostics: JSON.stringify(diag) });
  assert.deepEqual(recoveryPayload(error), diag);
  const objectError = Object.assign(new Error('x'), { diagnostics: diag });
  assert.equal(recoveryPayload(objectError), diag);
  const plain = recoveryPayload(Object.assign(new Error('no daemon'), { diagnostics: 'not json' }));
  assert.equal(plain.reason, 'no daemon');
  assert.equal(plain.lkg, 'not-tried');
  assert.equal(recoveryPayload('the port is taken').reason, 'the port is taken');
});

test('init answers the update offer to the connect view only', (t) => {
  const s = setup(t);
  assert.deepEqual(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, s.event), {
    update: { channel: { name: 'stable' }, status: s.updater.current }, locale: 'en', strings: splashStrings('en'),
  });
  s.updater.status = () => null;
  assert.deepEqual(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(s.contents)), { update: null, locale: 'en', strings: splashStrings('en') });
  s.updater.status = () => { throw new Error('x'); };
  assert.deepEqual(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(s.contents)), { update: null, locale: 'en', strings: splashStrings('en') });
  // Not the connect view: another webContents, a subframe, another URL, or pinned.
  const other = new FakeWebContents(CONNECT);
  assert.equal(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(other)), null);
  assert.equal(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(s.contents, { url: CONNECT })), null);
  s.contents.navigate(pathToFileURL(path.join(path.dirname(CONNECT_PAGE), 'python-missing.html')).href);
  assert.equal(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(s.contents)), null);
  s.contents.navigate(CONNECT);
  s.runtime.pin = { url: 'http://127.0.0.1:39417/', origin: 'http://127.0.0.1:39417' };
  assert.equal(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(s.contents)), null);
});

test('retry reconnects; an unknown action or another sender does nothing', async (t) => {
  const s = setup(t);
  s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, s.event, 'retry');
  s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, s.event, 'format-disk');
  s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, senderEvent(new FakeWebContents('https://evil.test/')), 'retry');
  await tick();
  assert.deepEqual(s.runtime.connects, ['connect']);
  const hooked = [];
  const h = setup(t, { onRetry: async (intent) => { hooked.push(intent); throw new Error('still down'); } });
  h.ipcMain.deliver(LOCAL_CHANNELS.ACTION, h.event, 'retry');
  await tick();
  assert.deepEqual([hooked, h.runtime.connects], [['connect'], []]);
  assert.deepEqual(ACTIONS.slice(), ['retry', 'open-logs', 'copy-diagnostics']);
});

test('copy diagnostics copies the redacted report and says so', (t) => {
  const s = setup(t);
  s.pages.showRecovery({ ...recoveryPayload('failed at /Users/someone/.werkschaft/run'), stderrTail: 'token at /Users/someone/x' });
  s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, s.event, 'copy-diagnostics');
  assert.equal(s.clipboard.texts.length, 1);
  assert.ok(!s.clipboard.texts[0].includes('/Users/someone'), s.clipboard.texts[0]);
  assert.ok(s.clipboard.texts[0].includes('failed at'));
  assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.NOTICE), [NOTICES.COPIED]);
  s.clipboard.writeText = () => { throw new Error('locked'); };
  s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, s.event, 'copy-diagnostics');
  assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.NOTICE).at(-1), NOTICES.NOT_COPIED);
});

test('open logs opens the folder, or says it is not there', async (t) => {
  const s = setup(t);
  s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, s.event, 'open-logs');
  await tick();
  assert.deepEqual(s.opened, [s.logs]);
  const missing = setup(t, { paths: { logs: path.join(os.tmpdir(), 'ws-no-such-dir-' + process.pid) } });
  missing.ipcMain.deliver(LOCAL_CHANNELS.ACTION, missing.event, 'open-logs');
  await tick();
  assert.deepEqual(missing.contents.sentOn(LOCAL_CHANNELS.NOTICE), [NOTICES.NO_LOGS]);
  assert.deepEqual(missing.opened, []);
});

test('update commands from the connect view reach the updater; status is pushed there', async (t) => {
  const s = setup(t);
  for (const cmd of ['check', 'canary', 'stable-return', 'download', 'skip', 'restart', 'install']) s.ipcMain.deliver(LOCAL_CHANNELS.UPDATE, s.event, cmd);
  s.ipcMain.deliver(LOCAL_CHANNELS.UPDATE, senderEvent(new FakeWebContents(CONNECT)), 'check');
  await tick();
  assert.deepEqual(s.updater.commands, ['check', 'canary', 'stable-return', 'download', 'skip', 'restart']);
  s.updater.emit('status', { state: 'checking' });
  s.contents.navigate('http://127.0.0.1:39417/');
  s.updater.emit('status', { state: 'up-to-date' });
  assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.UPDATE_STATUS), [{ state: 'checking' }]);
});

test('the recorded failure is pushed now and again on every reload', (t) => {
  const s = setup(t);
  const shown = s.pages.showRecovery({ reason: 'x', lkg: 'none' });
  assert.deepEqual(s.pages.failure(), shown);
  s.contents.emit('did-finish-load');
  s.pages.showRecovery(null);
  assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.RECOVERY), [shown, shown, null]);
  s.runtime.pin = { url: 'http://127.0.0.1:39417/', origin: 'http://127.0.0.1:39417' };
  s.pages.showRecovery({ reason: 'y' });
  assert.equal(s.contents.sentOn(LOCAL_CHANNELS.RECOVERY).length, 3, 'nothing is pushed to a pinned dashboard');
});

test('dispose removes every listener', (t) => {
  const s = setup(t);
  s.pages.dispose();
  for (const channel of [LOCAL_CHANNELS.INIT, LOCAL_CHANNELS.ACTION, LOCAL_CHANNELS.UPDATE]) assert.equal(s.ipcMain.listenerCount(channel), 0);
  assert.equal(s.updater.listenerCount('status'), 0);
  assert.equal(s.runtime.listenerCount('startup-progress'), 0);
  assert.equal(s.contents.listenerCount('did-finish-load'), 0);
});

test('startup progress forwards runtime events, replays active state on reload, and suppresses when pinned', (t) => {
  assert.equal(LOCAL_CHANNELS.STARTUP_PROGRESS, 'ws:local:startup-progress');
  const s = setup(t);
  s.contents.emit('did-finish-load');
  assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.STARTUP_PROGRESS), [], 'idle reload does not push null progress');

  const step1 = { stage: 'lock', seq: 1, total: 7 };
  s.runtime.emit('startup-progress', step1);
  const sent1 = { ...step1, locale: 'en' };
  assert.deepEqual(s.pages.startupProgress(), sent1);
  s.contents.emit('did-finish-load');
  assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.STARTUP_PROGRESS), [sent1, sent1]);

  s.runtime.pin = { url: 'http://127.0.0.1:39417/', origin: 'http://127.0.0.1:39417' };
  s.runtime.emit('startup-progress', { stage: 'metadata', seq: 2, total: 7 });
  assert.equal(s.contents.sentOn(LOCAL_CHANNELS.STARTUP_PROGRESS).length, 2, 'nothing is pushed when pinned');

  s.runtime.pin = null;
  const normalized = s.pages.showStartupProgress({ stage: '  agents ', seq: 'bad', total: 7 });
  assert.deepEqual(normalized, { stage: 'agents', seq: null, total: 7, locale: 'en' });
  s.runtime.emit('startup-progress', null);
  assert.equal(s.pages.startupProgress(), null);
  assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.STARTUP_PROGRESS).slice(-2), [
    { stage: 'agents', seq: null, total: 7, locale: 'en' },
    null,
  ]);
});

test('the connect view gets its splash strings in the shell locale, resolved when asked', (t) => {
  let tag = 'ko-KR';
  for (const locale of ['ko', () => tag]) {
    const s = setup(t, { locale });
    const init = s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(s.contents));
    assert.equal(init.locale, 'ko');
    assert.deepEqual(init.strings, splashStrings('ko'));
    s.runtime.emit('startup-progress', { stage: 'lock', seq: 1, total: 7 });
    assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.STARTUP_PROGRESS), [{ stage: 'lock', seq: 1, total: 7, locale: 'ko' }]);
  }
  const lazy = setup(t, { locale: () => tag });
  tag = 'en-US';
  const later = lazy.ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(lazy.contents));
  assert.deepEqual([later.locale, later.strings], ['en', splashStrings('en')]);
});

test('normalizeStartupProgress keeps the event locale, else the fallback, resolved to a catalog', () => {
  const event = { stage: 'lock', seq: 1, total: 7 };
  assert.equal(normalizeStartupProgress(event).locale, 'en');
  assert.equal(normalizeStartupProgress(event, 'ko').locale, 'ko');
  assert.equal(normalizeStartupProgress({ ...event, locale: 'ko-KR' }).locale, 'ko');
  assert.equal(normalizeStartupProgress({ ...event, locale: 'en' }, 'ko').locale, 'en');
  assert.equal(normalizeStartupProgress({ ...event, locale: 'fr' }, 'ko').locale, 'en');
  assert.equal(normalizeStartupProgress(null, 'ko'), null);
});

// --- preload ---------------------------------------------------------------

// The preload reads navigator.userActivation when the page calls it, so the
// fake navigator stays installed until the test ends.
function fakeNavigator(t, active) {
  const saved = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  const navigator = { userActivation: { isActive: active } };
  Object.defineProperty(globalThis, 'navigator', { value: navigator, configurable: true, writable: true });
  t.after(() => {
    if (saved) Object.defineProperty(globalThis, 'navigator', saved);
    else delete globalThis.navigator;
  });
  return navigator;
}

function preload({ init, top = true, t } = {}) {
  const events = [];
  const globals = {
    top: top ? globalThis : {},
    self: globalThis,
    dispatchEvent: (event) => events.push(event.type),
  };
  const navigator = t ? fakeNavigator(t, true) : null;
  const loaded = loadPreload(PRELOAD, { sendSync: (channel) => { assert.equal(channel, LOCAL_CHANNELS.INIT); return init; }, globals });
  return { ...loaded, events, navigator };
}

test('the preload channels equal the main side\'s', () => {
  const loaded = preload({ init: null });
  assert.deepEqual({ ...loaded.exported.CHANNELS }, { ...LOCAL_CHANNELS });
  const dashboard = require('../electron/ipc-channels.cjs').DASHBOARD;
  for (const key of ['FOLDER_PICK', 'WEBCARD_ADMIT', 'WEBCARD_REVOKE']) {
    assert.ok(!Object.values(LOCAL_CHANNELS).includes(dashboard[key]));
  }
});

test('the preload exposes nothing when main refuses or in a subframe', () => {
  assert.deepEqual(preload({ init: null }).exposed, {});
  assert.deepEqual(preload({ init: 'yes' }).exposed, {});
  assert.deepEqual(preload({ init: { update: null }, top: false }).exposed, {});
});

test('werkschaftLocal sends actions on a live activation and replays pushes', (t) => {
  const p = preload({ init: { update: null }, t });
  assert.deepEqual(Object.keys(p.exposed), ['werkschaftLocal']);
  const local = p.exposed.werkschaftLocal;
  assert.ok(Object.isFrozen(local));
  local.action('retry');
  assert.deepEqual(p.sent, [[LOCAL_CHANNELS.ACTION, 'retry']]);
  p.navigator.userActivation.isActive = false;
  local.action('retry');
  assert.equal(p.sent.length, 1, 'no activation, no action');
  p.push(LOCAL_CHANNELS.RECOVERY, { reason: 'early' });
  p.push(LOCAL_CHANNELS.STARTUP_PROGRESS, { stage: 'metadata', seq: 2, total: 7 });
  const got = [];
  local.onRecovery((value) => got.push(value));
  local.onStartupProgress((value) => got.push(['progress', value]));
  p.push(LOCAL_CHANNELS.RECOVERY, null);
  p.push(LOCAL_CHANNELS.STARTUP_PROGRESS, null);
  local.onNotice((value) => got.push(['notice', value]));
  p.push(LOCAL_CHANNELS.NOTICE, 'copied');
  assert.deepEqual(got, [
    { reason: 'early' },
    ['progress', { stage: 'metadata', seq: 2, total: 7 }],
    null,
    ['progress', null],
    ['notice', 'copied'],
  ]);
  local.onRecovery(() => { throw new Error('page bug'); });
  p.push(LOCAL_CHANNELS.RECOVERY, {});
  local.onStartupProgress(() => { throw new Error('progress bug'); });
  p.push(LOCAL_CHANNELS.STARTUP_PROGRESS, { stage: 'lock', seq: 1, total: 7 });
});

test('the preload exposes the frozen splash locale and strings', () => {
  const strings = splashStrings('ko');
  const local = preload({ init: { update: null, locale: 'ko', strings } }).exposed.werkschaftLocal;
  assert.ok(Object.isFrozen(local) && Object.isFrozen(local.strings));
  assert.equal(local.locale, 'ko');
  assert.deepEqual(local.strings, strings);
  // A shell that sent neither still exposes a usable pair.
  const bare = preload({ init: { update: null } }).exposed.werkschaftLocal;
  assert.deepEqual([bare.locale, bare.strings], ['en', null]);
});

test('the update API appears with an offer and sends the fixed commands', (t) => {
  const status = { state: 'phase', phase: { phase: 'available', version: '0.56.0' } };
  const p = preload({ init: { update: { channel: { name: 'stable', canary: false }, status } }, t });
  assert.deepEqual(p.events, ['werkschaft-update-ready']);
  const update = p.exposed.werkschaftDesktop.update;
  assert.ok(Object.isFrozen(update) && Object.isFrozen(update.channel()));
  assert.deepEqual(update.channel(), { name: 'stable', canary: false });
  const statuses = [];
  update.onStatus((s) => statuses.push(s));
  assert.deepEqual(statuses, [status], 'the initial status is replayed');
  update.check(); update.checkCanary(); update.backToStable(); update.download(); update.skip(); update.restart();
  assert.deepEqual(p.sent.map(([, cmd]) => cmd), ['check', 'canary', 'stable-return', 'download', 'skip', 'restart']);
  assert.ok(p.sent.every(([channel]) => channel === LOCAL_CHANNELS.UPDATE));
  p.push(LOCAL_CHANNELS.UPDATE_STATUS, { state: 'checking' });
  assert.deepEqual(statuses.at(-1), { state: 'checking' });
  p.navigator.userActivation.isActive = false;
  update.check();
  assert.equal(p.sent.length, 6);
});

test('local preload exposes activation-gated Linux titlebar commands after unified acknowledgement', async (t) => {
  const events = [];
  const attrs = new Map();
  const invoked = [];
  let acknowledge;
  const navigator = fakeNavigator(t, true);
  const document = {
    readyState: 'complete',
    documentElement: {
      setAttribute: (k, v) => attrs.set(k, String(v)),
      getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
    },
    querySelector: (sel) => (sel.includes('ws-unified-titlebar') ? {} : null),
    addEventListener() {},
  };
  const window = {
    dispatchEvent: (event) => events.push([event.type, event.detail]),
    addEventListener() {},
  };
  class CustomEvent { constructor(type, init = {}) { this.type = type; this.detail = init.detail; } }
  class MutationObserver { observe() {} disconnect() {} }
  const restoreGlobals = (map) => {
    const saved = {};
    for (const [k, v] of Object.entries(map)) {
      saved[k] = Object.getOwnPropertyDescriptor(globalThis, k);
      Object.defineProperty(globalThis, k, { value: v, configurable: true, writable: true });
    }
    t.after(() => {
      for (const [k, d] of Object.entries(saved)) {
        if (d) Object.defineProperty(globalThis, k, d);
        else delete globalThis[k];
      }
    });
  };
  restoreGlobals({ window, document, CustomEvent, MutationObserver });
  const savedPlatform = Object.getOwnPropertyDescriptor(process, 'platform');
  Object.defineProperty(process, 'platform', { value: 'linux', configurable: true });
  t.after(() => Object.defineProperty(process, 'platform', savedPlatform));
  const loaded = loadPreload(PRELOAD, {
    sendSync: (channel) => {
      if (channel === LOCAL_CHANNELS.TITLEBAR_INIT) return { platform: 'linux' };
      return null;
    },
    invoke: (channel, payload) => {
      invoked.push([channel, payload]);
      if (channel === LOCAL_CHANNELS.TITLEBAR_REPORT) return new Promise((resolve) => { acknowledge = resolve; });
      return Promise.resolve(true);
    },
    globals: {
      top: globalThis,
      self: globalThis,
      dispatchEvent: (event) => events.push([event.type, event.detail]),
    },
  });
  assert.ok(loaded.exposed.__wsDesktopTitlebar);
  assert.equal(attrs.has('data-desktop-titlebar'), false);
  acknowledge({ unified: true, platform: 'linux', inset: 138, height: 36, maximized: false });
  await Promise.resolve();
  assert.equal(attrs.get('data-desktop-titlebar'), 'linux');
  assert.deepEqual(events.at(-1), ['ws-titlebar-change', { inset: 138, height: 36, maximized: false }]);
  navigator.userActivation.isActive = false;
  const before = invoked.length;
  assert.equal(await loaded.exposed.__wsDesktopTitlebar.minimize(), false);
  assert.equal(await loaded.exposed.__wsDesktopTitlebar.toggleMaximize(), false);
  assert.equal(await loaded.exposed.__wsDesktopTitlebar.close(), false);
  assert.equal(invoked.length, before);
  navigator.userActivation.isActive = true;
  assert.equal(await loaded.exposed.__wsDesktopTitlebar.minimize(), true);
  assert.equal(await loaded.exposed.__wsDesktopTitlebar.toggleMaximize(), true);
  assert.equal(await loaded.exposed.__wsDesktopTitlebar.close(), true);
  assert.deepEqual(invoked.slice(before), [
    [LOCAL_CHANNELS.TITLEBAR_COMMAND, 'minimize'],
    [LOCAL_CHANNELS.TITLEBAR_COMMAND, 'toggle-maximize'],
    [LOCAL_CHANNELS.TITLEBAR_COMMAND, 'close'],
  ]);
});

const crashRecord = {
  kind: 'renderer-crash-loop', reason: 'oom', exitCode: 0, crashDumpsPath: '~/Crashpad', latestDump: 'last.dmp',
};

test('the pinned exception admits only crash actions on the exact live main frame and ends on Retry', async t => {
  let latched = true;
  const retries = [];
  const s = setup(t, {
    isCrashRecovery: contents => latched && contents === s.contents,
    onRetry(intent) { latched = false; retries.push(intent); s.pages.showRecovery(null); },
  });
  s.runtime.pin = { origin: 'http://127.0.0.1:1234' };
  const { INIT, ACTION, UPDATE, RECOVERY, NOTICE } = LOCAL_CHANNELS;
  const denied = event => {
    assert.equal(s.ipcMain.sendSync(INIT, event), null);
    for (const action of ACTIONS) s.ipcMain.deliver(ACTION, event, action);
  };
  denied(senderEvent(new FakeWebContents(CONNECT)));
  denied(senderEvent(s.contents, { url: CONNECT }));
  denied(senderEvent(s.contents, { url: CONNECT, parent: s.contents.mainFrame }));
  for (const target of [s.contents, s.contents.mainFrame]) {
    for (const suffix of ['?x', '#other', '.bak']) {
      target.url = CONNECT + suffix;
      denied(senderEvent(s.contents));
      s.pages.showRecovery(crashRecord);
      s.pages.notice('denied');
      target.url = CONNECT;
    }
  }
  assert.deepEqual([s.contents.sent, s.opened, s.clipboard.texts, retries], [[], [], [], []]);
  assert.deepEqual(s.ipcMain.sendSync(INIT, s.event), { update: null, locale: 'en', strings: splashStrings('en') });
  s.pages.showRecovery({ ...crashRecord, crashDumpsPath: '/Users/someone/Crashpad', stderrTail: 'privateValue' });
  assert.deepEqual(s.contents.sent, [[RECOVERY, crashRecord]]);
  s.ipcMain.deliver(ACTION, s.event, 'copy-diagnostics');
  s.ipcMain.deliver(ACTION, s.event, 'open-logs');
  s.ipcMain.deliver(UPDATE, s.event, 'restart');
  s.updater.emit('status', s.updater.current);
  s.runtime.emit('startup-progress', { stage: 'metadata' });
  await tick();
  assert.deepEqual(s.updater.commands, []);
  assert.deepEqual(s.opened, [s.logs]);
  assert.deepEqual(JSON.parse(s.clipboard.texts[0]), crashRecord);
  assert.deepEqual(s.contents.sent, [[RECOVERY, crashRecord], [NOTICE, NOTICES.COPIED]]);
  s.ipcMain.deliver(ACTION, s.event, 'retry');
  denied(senderEvent(s.contents));
  s.pages.showRecovery(crashRecord);
  s.pages.notice('stale');
  assert.deepEqual(retries, ['connect']);
  assert.equal(s.opened.length, 1);
  assert.equal(s.clipboard.texts.length, 1);
  assert.equal(s.contents.sent.length, 2, 'a stored payload alone cannot grant the exception');
});

test('a crash card retains only recovery pushes and actions after daemon pin loss', async t => {
  const s = setup(t, { isCrashRecovery: () => true });
  s.runtime.pin = { origin: 'http://127.0.0.1:1234' };
  s.pages.showRecovery(crashRecord);
  s.runtime.pin = null;
  assert.deepEqual(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, s.event), { update: null, locale: 'en', strings: splashStrings('en') });
  s.ipcMain.deliver(LOCAL_CHANNELS.UPDATE, s.event, 'download');
  s.updater.emit('status', s.updater.current);
  s.runtime.emit('startup-progress', { stage: 'metadata' });
  s.contents.emit('did-finish-load');
  s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, s.event, 'copy-diagnostics');
  await tick();
  assert.deepEqual(s.updater.commands, []);
  assert.deepEqual(s.contents.sent, [
    [LOCAL_CHANNELS.RECOVERY, crashRecord], [LOCAL_CHANNELS.RECOVERY, crashRecord], [LOCAL_CHANNELS.NOTICE, NOTICES.COPIED],
  ]);
});

test('crash reports redact direct and serialized input and drop unexpected fields', () => {
  const record = { ...crashRecord, reason: 'Bearer privateValue', exitCode: 'privateValue',
    crashDumpsPath: 'https://user:privateValue@example.test/?token=privateValue',
    latestDump: 'token=privateValue.dmp', stderrTail: 'privateValue' };
  for (const input of [record, JSON.stringify(record), { diagnostics: record }]) {
    const payload = recoveryPayload(input);
    assert.deepEqual(Object.keys(payload).sort(), Object.keys(crashRecord).sort());
    assert.equal(payload.exitCode, null);
    assert.doesNotMatch(JSON.stringify(payload), /privateValue/);
  }
});

test('local preload replays a crash without progress or updater and requires activation for the fixed actions', t => {
  const p = preload({ init: { update: null }, t });
  assert.equal(p.listeners.has(LOCAL_CHANNELS.UPDATE_STATUS), false);
  const local = p.exposed.werkschaftLocal;
  const progress = [], reports = [];
  p.push(LOCAL_CHANNELS.STARTUP_PROGRESS, { stage: 'early' });
  p.push(LOCAL_CHANNELS.RECOVERY, crashRecord);
  local.onStartupProgress(value => progress.push(value));
  local.onRecovery(value => reports.push(value));
  p.push(LOCAL_CHANNELS.STARTUP_PROGRESS, { stage: 'late' });
  assert.deepEqual(progress, []);
  assert.deepEqual(reports, [crashRecord]);
  local.action('restart');
  local.action({ toString: () => 'retry' });
  for (const action of ACTIONS) local.action(action);
  p.navigator.userActivation.isActive = false;
  for (const action of ACTIONS) local.action(action);
  assert.deepEqual(p.sent, ACTIONS.map(action => [LOCAL_CHANNELS.ACTION, action]));
});

test('crash pushes and commands cannot follow replaced, destroyed or stale main contents', t => {
  const replacement = new FakeWindow(new FakeWebContents(CONNECT));
  let active = null;
  const s = setup(t, { getMainWindow: () => active, isCrashRecovery: contents => contents === s.contents });
  active = s.window;
  s.runtime.pin = { origin: 'http://127.0.0.1:1234' };
  s.pages.showRecovery(crashRecord);
  assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.RECOVERY), [crashRecord]);
  s.contents.sent.length = 0;
  for (const stale of [s.contents, s.window]) {
    stale.destroyed = true;
    assert.equal(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, s.event), null);
    s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, s.event, 'copy-diagnostics');
    s.pages.notice('stale');
    stale.destroyed = false;
  }
  active = replacement;
  s.contents.emit('did-finish-load');
  s.pages.showRecovery(crashRecord);
  replacement.webContents.emit('did-finish-load');
  for (const sender of [s.contents, replacement.webContents]) {
    assert.equal(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(sender)), null);
    s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, senderEvent(sender), 'copy-diagnostics');
  }
  assert.deepEqual([s.contents.sent, replacement.webContents.sent, s.clipboard.texts], [[], [], []]);
});

test('disposed mainFrame getter fails closed, keeps failure and watcher, and replays on exact connect load', t => {
  let latched = true;
  const s = setup(t, { isCrashRecovery: contents => latched && contents === s.contents });
  s.runtime.pin = { origin: 'http://127.0.0.1:1234' };
  const disposedError = new Error('Render frame was disposed before WebFrameMain could be accessed');
  let frameState = 'disposed';
  let liveFrame = { url: CONNECT };
  Object.defineProperty(s.contents, 'mainFrame', {
    configurable: true,
    get() {
      if (frameState === 'disposed') throw disposedError;
      return liveFrame;
    },
  });

  const recorded = s.pages.showRecovery(crashRecord);
  assert.deepEqual(recorded, crashRecord);
  assert.deepEqual(s.pages.failure(), crashRecord);
  assert.equal(s.pages.notice('during-loss'), false);
  assert.deepEqual(s.contents.sent, []);
  assert.equal(s.contents.listenerCount('did-finish-load'), 1);

  // Wrong URL or query suffix after frame replacement still stays gated.
  frameState = 'restored';
  liveFrame = { url: CONNECT + '?stale=1' };
  s.contents.url = CONNECT + '?stale=1';
  s.contents.emit('did-finish-load');
  assert.deepEqual(s.contents.sent, []);

  // Pinned without crash recovery latch stays gated even on the exact connect page.
  latched = false;
  liveFrame = { url: CONNECT };
  s.contents.url = CONNECT;
  s.contents.emit('did-finish-load');
  assert.deepEqual(s.contents.sent, []);

  // Real fresh exact bundled connect frame with active crash latch replays the stored failure.
  latched = true;
  s.contents.emit('did-finish-load');
  assert.deepEqual(s.contents.sent, [[LOCAL_CHANNELS.RECOVERY, crashRecord]]);
});

test('disposed mainFrame.url getter fails closed, keeps failure and watcher, and replays on exact connect load', t => {
  let latched = true;
  const s = setup(t, { isCrashRecovery: contents => latched && contents === s.contents });
  s.runtime.pin = { origin: 'http://127.0.0.1:1234' };
  const disposedError = new Error('Render frame was disposed before WebFrameMain could be accessed');
  s.contents.mainFrame = {
    get url() { throw disposedError; },
  };

  const recorded = s.pages.showRecovery(crashRecord);
  assert.deepEqual(recorded, crashRecord);
  assert.deepEqual(s.pages.failure(), crashRecord);
  assert.equal(s.pages.notice('during-loss'), false);
  assert.deepEqual(s.contents.sent, []);
  assert.equal(s.contents.listenerCount('did-finish-load'), 1);

  // Gated when pin is active without crash recovery latch.
  latched = false;
  s.contents.mainFrame = { url: CONNECT };
  s.contents.url = CONNECT;
  s.contents.emit('did-finish-load');
  assert.deepEqual(s.contents.sent, []);

  // Real fresh exact bundled connect frame replays once crash latch is active.
  latched = true;
  s.contents.emit('did-finish-load');
  assert.deepEqual(s.contents.sent, [[LOCAL_CHANNELS.RECOVERY, crashRecord]]);
});
