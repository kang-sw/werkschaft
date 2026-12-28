'use strict';
// electron/native-bridges.cjs: every DASHBOARD channel but ws:init, the
// sender gate, payload validation, the pushes, and dispose. Also the main
// half of scripts/test-theme-bridge.cjs (only the two fixed theme texts).
const test = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { DASHBOARD } = require('../electron/ipc-channels.cjs');
const { installNativeBridges, parseTheme, parseUpdateCommand, parseBrowserRequest } = require('../electron/native-bridges.cjs');
const { sanitizeLocale, parseSpeechCommand } = require('../electron/speech-forward.cjs');
const { FakeIpcMain, FakeWebContents, FakeWindow, FakeNotification, FakeClock, senderEvent, drive } = require('./e1-fakes.cjs');

const ORIGIN = 'http://127.0.0.1:39417';
const INVOKE = ['CAMERA_LIST', 'CAMERA_ARM', 'CAMERA_CAPTURE', 'DUMP_COPY', 'NOTIFY', 'CAPTURE', 'DRAG', 'SPEECH', 'AUDIO_DUCK', 'RUNTIME_STATE', 'RUNTIME_APPLY', 'LOGIN_COPY', 'DAEMON_INFO', 'DAEMON_REPLACE'];
const SEND = ['CAMERA_READY', 'CAMERA_CANCEL', 'CAMERA_PREPARED', 'CAMERA_RESULT', 'BROWSER', 'THEME', 'UPDATE', 'UPDATE_NOTICE_READY', 'UPDATE_NOTICE_ACK', 'RUNTIME_DISMISS', 'NOTIFY_CLEAR_ATTENTION'];

function setup(overrides = {}) {
  const ipcMain = new FakeIpcMain();
  const contents = new FakeWebContents(ORIGIN + '/s/abc');
  const window = new FakeWindow(contents);
  const runtime = Object.assign(new EventEmitter(), {
    pin: { url: ORIGIN + '/', origin: ORIGIN, version: '0.55.0', source: 'bundled' },
    pinned() { return this.pin; },
    loginLink: async () => ORIGIN + '/?login=abc',
    runtimeUpdateState: () => ({ pending: null, applying: false, error: null }),
    applyPending: async () => ({ ok: true }),
    dismissed: 0,
    dismissPending() { this.dismissed++; },
    connects: [],
    async connect(intent) { this.connects.push(intent); return {}; },
  });
  const updater = Object.assign(new EventEmitter(), { commands: [], command(cmd) { this.commands.push(cmd); return Promise.resolve(null); } });
  const cards = { calls: [], handle(op, fields) { this.calls.push([op, fields]); } };
  const speechListeners = new Set();
  const speech = {
    calls: [],
    start(locale) { this.calls.push(['start', locale]); return true; },
    status(locale) { this.calls.push(['status', locale]); return true; },
    stop() { this.calls.push(['stop']); return true; },
    cancel() { this.calls.push(['cancel']); return true; },
    teardown(reason) { this.calls.push(['teardown', reason]); return true; },
    onEvent(cb) { speechListeners.add(cb); return () => speechListeners.delete(cb); },
    emit(event) { for (const cb of speechListeners) cb(event); },
    listeners: speechListeners,
  };
  const clipboard = { texts: [], writeText(text) { this.texts.push(text); } };
  const themes = [];
  const allowed = new Set([contents]);
  FakeNotification.reset('show');
  const options = {
    ipcMain, isDashboardSender: (event) => allowed.has(event.sender), getMainWindow: () => window,
    runtime, updater, cards, speech, Notification: FakeNotification, clipboard, platform: 'darwin',
    onTheme: (theme) => themes.push(theme), timers: new FakeClock(), ...overrides,
  };
  const bridges = installNativeBridges(options);
  bridges.attachAttention(window);
  return { ipcMain, contents, window, runtime, updater, cards, speech, clipboard, themes, bridges, allowed, event: senderEvent(contents) };
}

test('every dashboard channel but ws:init is registered once and dispose removes them all', () => {
  const s = setup();
  for (const key of INVOKE) assert.ok(s.ipcMain.handlers.has(DASHBOARD[key]), key);
  for (const key of SEND) assert.equal(s.ipcMain.listenerCount(DASHBOARD[key]), 1, key);
  assert.ok(!s.ipcMain.handlers.has(DASHBOARD.INIT));
  assert.equal(s.ipcMain.listenerCount(DASHBOARD.INIT), 0);
  assert.equal(s.updater.listenerCount('status'), 1);
  assert.equal(s.runtime.listenerCount('runtime-update'), 1);
  assert.equal(s.speech.listeners.size, 1);
  s.bridges.dispose();
  s.bridges.dispose();
  assert.equal(s.ipcMain.handlers.size, 0);
  for (const key of SEND) assert.equal(s.ipcMain.listenerCount(DASHBOARD[key]), 0, key);
  assert.equal(s.updater.listenerCount('status'), 0);
  assert.equal(s.runtime.listenerCount('runtime-update'), 0);
  assert.equal(s.speech.listeners.size, 0);
  // A second install after dispose registers cleanly.
  installNativeBridges({ ipcMain: s.ipcMain, isDashboardSender: () => true }).dispose();
});

test('a sender that is not the dashboard gets refusals and causes nothing', async () => {
  const s = setup();
  const stranger = senderEvent(new FakeWebContents('https://evil.test/'));
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.CAMERA_LIST, stranger), []);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.CAMERA_ARM, stranger, { id: 'x', target: 1 }), false);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.CAMERA_CAPTURE, stranger, { id: 'x', target: 1 }), false);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.NOTIFY, stranger, { title: 'T', tag: 'x' }), false);
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.CAPTURE, stranger), { ok: false, error: 'screenshot_unavailable' });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.DRAG, stranger, '0'.repeat(32)), { ok: false, error: 'drag_unavailable' });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.SPEECH, stranger, { op: 'start' }), { ok: false, error: 'speech_unavailable' });
  assert.equal(await s.ipcMain.invoke(DASHBOARD.RUNTIME_STATE, stranger), null);
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.RUNTIME_APPLY, stranger), { ok: false, error: 'unauthorized' });
  assert.equal(await s.ipcMain.invoke(DASHBOARD.LOGIN_COPY, stranger), false);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.DAEMON_INFO, stranger), null);
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.DAEMON_REPLACE, stranger), { ok: false, error: 'unauthorized' });
  s.ipcMain.deliver(DASHBOARD.BROWSER, stranger, { op: 'close', id: 'c1' });
  s.ipcMain.deliver(DASHBOARD.THEME, stranger, 'dark');
  s.ipcMain.deliver(DASHBOARD.UPDATE, stranger, 'check');
  s.ipcMain.deliver(DASHBOARD.RUNTIME_DISMISS, stranger);
  assert.deepEqual([s.cards.calls, s.themes, s.updater.commands, s.runtime.dismissed, s.clipboard.texts, s.speech.calls, FakeNotification.created],
    [[], [], [], 0, [], [], []]);
  // A throwing gate counts as a refusal.
  const t = setup({ isDashboardSender: () => { throw new Error('x'); } });
  assert.equal(await t.ipcMain.invoke(DASHBOARD.NOTIFY, t.event, { title: 'T', tag: 'x' }), false);
});

test('notify shows natively and a click reveals the main window', async () => {
  const s = setup();
  assert.equal(await s.ipcMain.invoke(DASHBOARD.NOTIFY, s.event, { title: 'Question', body: 'b', tag: 'ws-ask:1' }), true);
  FakeNotification.created[0].emit('click');
  assert.deepEqual(s.window.calls.map(([name]) => name), ['show', 'focus']);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.NOTIFY, s.event, { title: '', tag: 'x' }), false);
});

test('capture and drag answer for the asking dashboard', async () => {
  const s = setup();
  s.contents.capturePage = async () => ({ isEmpty: () => true });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.CAPTURE, s.event, {}), { ok: false, error: 'screenshot_unavailable' });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.CAPTURE, s.event, { bogus: 1 }), { ok: false, error: 'bad_request' });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.DRAG, s.event, 'XYZ'), { ok: false, error: 'bad_ticket' });
  s.runtime.redeemDrag = async () => { throw new Error('refused'); };
  s.contents.startDrag = () => assert.fail('no drag');
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.DRAG, s.event, { ticket: 'a'.repeat(32) }), { ok: false, error: 'ticket_refused' });
});

test('a navigation of the dashboard starts a new drag epoch', async () => {
  const s = setup();
  const releases = [];
  s.runtime.redeemDrag = () => new Promise((resolve) => { releases.push(resolve); });
  s.contents.startDrag = () => {};
  const first = s.ipcMain.invoke(DASHBOARD.DRAG, s.event, 'a'.repeat(32));
  await new Promise((r) => setImmediate(r));
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.DRAG, s.event, 'a'.repeat(32)), { ok: false, error: 'busy' });
  s.contents.emit('did-start-navigation', { isMainFrame: true, isSameDocument: true });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.DRAG, s.event, 'a'.repeat(32)), { ok: false, error: 'busy' }, 'same-document');
  s.contents.emit('did-start-navigation', {}, ORIGIN + '/', false, true);
  const second = s.ipcMain.invoke(DASHBOARD.DRAG, s.event, 'a'.repeat(32));
  await new Promise((r) => setImmediate(r));
  assert.equal(releases.length, 2, 'the new page generation took the slot over');
  for (const release of releases) release(['relative']);
  assert.deepEqual(await first, { ok: false, error: 'ticket_refused' });
  assert.deepEqual(await second, { ok: false, error: 'ticket_refused' });
});

test('speech forwards sanitized commands and pushes events to the dashboard', async () => {
  const s = setup();
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.SPEECH, s.event, { op: 'start', locale: ' ko_KR ' }), { ok: true });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.SPEECH, s.event, { op: 'status' }), { ok: true });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.SPEECH, s.event, { op: 'stop' }), { ok: true });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.SPEECH, s.event, 'cancel'), { ok: true });
  assert.deepEqual(s.speech.calls, [['start', 'ko-KR'], ['status', undefined], ['stop'], ['cancel']]);
  for (const bad of [{ op: 'start', locale: 'en US' }, { op: 'start', locale: 'x'.repeat(36) }, { op: 'record' }, { op: 'start', extra: 1 }, 5]) {
    assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.SPEECH, s.event, bad), { ok: false, error: 'bad_request' }, JSON.stringify(bad));
  }
  s.speech.emit({ type: 'partial', text: 'hi' });
  assert.deepEqual(s.contents.sentOn(DASHBOARD.SPEECH_EVENT), [{ type: 'partial', text: 'hi' }]);
  s.bridges.speechTeardown('minimized');
  assert.deepEqual(s.speech.calls.at(-1), ['teardown', 'minimized']);
  const none = setup({ speech: null });
  assert.deepEqual(await none.ipcMain.invoke(DASHBOARD.SPEECH, none.event, { op: 'start' }), { ok: false, error: 'speech_unavailable' });
});

test('locales are trimmed, bounded and normalized', () => {
  assert.equal(sanitizeLocale(undefined), '');
  assert.equal(sanitizeLocale('  '), '');
  assert.equal(sanitizeLocale(' en_US '), 'en-US');
  assert.equal(sanitizeLocale('x'.repeat(35)), 'x'.repeat(35));
  assert.equal(sanitizeLocale('x'.repeat(36)), null);
  assert.equal(sanitizeLocale('en/US'), null);
  assert.equal(sanitizeLocale(5), null);
  assert.equal(parseSpeechCommand({ op: 'start', locale: 'x'.repeat(600) }), null);
});

test('theme accepts exactly light or dark', () => {
  for (const value of ['light', 'dark', 'werkschaft:theme:light', { theme: 'dark' }]) assert.ok(parseTheme(value), JSON.stringify(value));
  for (const value of ['', 'Dark', 'dark ', 'auto', 'werkschaft:theme:', 'werkschaft:theme:Dark', { theme: 'dark', x: 1 }, null, 'x'.repeat(40)]) {
    assert.equal(parseTheme(value), null, JSON.stringify(value));
  }
  const s = setup();
  s.ipcMain.deliver(DASHBOARD.THEME, s.event, 'dark');
  s.ipcMain.deliver(DASHBOARD.THEME, s.event, 'sepia');
  s.ipcMain.deliver(DASHBOARD.THEME, s.event, { theme: 'light' });
  assert.deepEqual(s.themes, ['dark', 'light']);
});

test('update commands, status pushes only to the shown dashboard', () => {
  assert.equal(parseUpdateCommand('check'), 'check');
  assert.equal(parseUpdateCommand('rm -rf'), null);
  const s = setup();
  for (const cmd of ['check', 'canary', 'stable-return', 'download', 'skip', 'restart', 'install', 7]) s.ipcMain.deliver(DASHBOARD.UPDATE, s.event, cmd);
  assert.deepEqual(s.updater.commands, ['check', 'canary', 'stable-return', 'download', 'skip', 'restart']);
  s.updater.emit('status', { state: 'phase', phase: { phase: 'none' } });
  assert.equal(s.contents.sentOn(DASHBOARD.UPDATE_STATUS).length, 1);
  s.contents.navigate('file:///ui/index.html');
  s.updater.emit('status', { state: 'checking' });
  s.contents.navigate(ORIGIN + '/');
  s.runtime.pin = null;
  s.updater.emit('status', { state: 'checking' });
  assert.equal(s.contents.sentOn(DASHBOARD.UPDATE_STATUS).length, 1);
});

function noticeSetup() {
  const s = setup();
  const held = new Map();
  s.updater.notices = () => [...held].map(([id, status]) => ({ id, status }));
  s.updater.acknowledgeNotice = id => held.delete(id);
  return Object.assign(s, { held, report(id) { held.set(id, { state: 'apply-error', message: id }); s.updater.emit('notice'); },
    notices: (contents = s.contents) => contents.sentOn(DASHBOARD.UPDATE_NOTICE).map(notice => notice.id) });
}

test('an update notice waits for a dashboard subscriber and is dropped only on its acknowledgement', () => {
  const s = noticeSetup();
  s.report('n1');
  assert.deepEqual(s.notices(), [], 'no subscriber yet');
  s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_ACK, s.event, 'n1');
  assert.equal(s.held.size, 1, 'an unsent notice cannot be acknowledged');
  s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_READY, s.event);
  assert.deepEqual(s.notices(), ['n1']);
  assert.equal(s.held.size, 1, 'sending is not an acknowledgement');
  s.report('n2');
  assert.deepEqual(s.notices(), ['n1', 'n2'], 'n1 is not repeated to the same document');
  for (const bad of ['n3', '', null, 7, { id: 'n1' }]) s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_ACK, s.event, bad);
  assert.equal(s.held.size, 2);
  s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_ACK, s.event, 'n1');
  assert.deepEqual([...s.held.keys()], ['n2']);
  // The document went away without confirming n2: the next one gets it.
  s.contents.emit('did-navigate', {}, ORIGIN + '/', 200);
  s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_ACK, s.event, 'n2');
  assert.deepEqual([...s.held.keys()], ['n2']);
  s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_READY, s.event);
  assert.deepEqual(s.notices(), ['n1', 'n2', 'n2']);
});

test('foreign, unsubscribed and navigated pages never get or acknowledge a notice', () => {
  const s = noticeSetup();
  const other = new FakeWebContents('https://evil.test/'), stranger = senderEvent(other);
  s.report('n1');
  s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_READY, stranger);
  s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_READY, s.event, { extra: 1 });
  assert.deepEqual([s.notices(other), s.notices()], [[], []]);
  // The subscriber's window now shows a page that is not the dashboard.
  s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_READY, s.event);
  s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_ACK, stranger, 'n1');
  assert.equal(s.held.size, 1);
  s.contents.navigate('file:///ui/index.html');
  s.report('n2');
  assert.deepEqual(s.notices(), ['n1']);
  s.contents.emit('did-navigate', {}, 'file:///ui/index.html', 200);
  s.contents.navigate(ORIGIN + '/');
  s.report('n3');
  assert.deepEqual(s.notices(), ['n1'], 'the next document has to subscribe first');
  s.ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_READY, s.event);
  s.bridges.dispose();
  assert.equal(s.updater.listenerCount('notice'), 0);
  assert.equal(s.contents.listenerCount('did-navigate'), 0);
});

test('runtime update state, apply, dismiss and change pushes', async () => {
  const s = setup();
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.RUNTIME_STATE, s.event), { pending: null, applying: false, error: null });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.RUNTIME_APPLY, s.event), { ok: true });
  s.runtime.applyPending = async () => { throw new Error('quarantined'); };
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.RUNTIME_APPLY, s.event), { ok: false, error: 'quarantined' });
  s.ipcMain.deliver(DASHBOARD.RUNTIME_DISMISS, s.event);
  assert.equal(s.runtime.dismissed, 1);
  const state = { pending: { version: '0.55.1', current: '0.55.0', channel: 'stable', minorChange: false }, applying: false, error: null };
  s.runtime.emit('runtime-update', state);
  assert.deepEqual(s.contents.sentOn(DASHBOARD.RUNTIME_CHANGED), [state]);
});

test('login link copy, daemon info and replace', async () => {
  const s = setup();
  const asked = [];
  s.runtime.loginLink = async (url) => { asked.push(url); return ORIGIN + '/?login=abc'; };
  assert.equal(await s.ipcMain.invoke(DASHBOARD.LOGIN_COPY, s.event), true);
  assert.deepEqual(s.clipboard.texts, [ORIGIN + '/?login=abc']);
  assert.deepEqual(asked, [ORIGIN + '/s/abc'], 'the link keeps the asking page');
  s.runtime.loginLink = async () => { throw new Error('no cookie'); };
  assert.equal(await s.ipcMain.invoke(DASHBOARD.LOGIN_COPY, s.event), false);
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.DAEMON_INFO, s.event), { version: '0.55.0', source: 'bundled' });
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.DAEMON_REPLACE, s.event), { ok: true });
  assert.deepEqual(s.runtime.connects, ['replace']);
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.DAEMON_REPLACE, s.event, { force: true }), { ok: false, error: 'bad_request' });
  s.runtime.connect = async () => { throw new Error('newer running'); };
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.DAEMON_REPLACE, s.event), { ok: false, error: 'newer running' });
  const hooked = setup({ replaceDaemon: async () => ({ ok: false, error: 'busy' }) });
  assert.deepEqual(await hooked.ipcMain.invoke(DASHBOARD.DAEMON_REPLACE, hooked.event), { ok: false, error: 'busy' });
  assert.deepEqual(hooked.runtime.connects, []);
});

test('browser requests reach the cards bounded and with their op split off', () => {
  assert.deepEqual(parseBrowserRequest({ op: 'close', id: 'c1' }), { op: 'close', fields: { id: 'c1' } });
  assert.equal(parseBrowserRequest({ id: 'c1' }), null);
  assert.equal(parseBrowserRequest({ op: 'open', url: 'x'.repeat(5000) }), null);
  assert.equal(parseBrowserRequest('close'), null);
  const s = setup();
  s.ipcMain.deliver(DASHBOARD.BROWSER, s.event, { op: 'setVisible', id: 'c1', visible: false });
  s.ipcMain.deliver(DASHBOARD.BROWSER, s.event, { op: 'open', url: 'x'.repeat(5000) });
  assert.deepEqual(s.cards.calls, [['setVisible', { id: 'c1', visible: false }]]);
  // A throwing cards handler never escapes into Electron's event loop.
  s.cards.handle = () => { throw new Error('boom'); };
  s.ipcMain.deliver(DASHBOARD.BROWSER, s.event, { op: 'close', id: 'c1' });
});

test('a silent notification still resolves through the injected clock', async () => {
  const clock = new FakeClock();
  const s = setup({ timers: clock });
  FakeNotification.reset('silent');
  assert.equal(await drive(s.ipcMain.invoke(DASHBOARD.NOTIFY, s.event, { title: 'T', tag: 'y' }), clock), true);
});

test('Windows attention reflects focus and visibility and clears on focus, IPC and click', async () => {
  for (const state of ['unfocused', 'hidden', 'minimized', 'focused']) {
    const s = setup({ platform: 'win32' });
    const flashes = [];
    s.window.flashFrame = (value) => flashes.push(value);
    s.window.isVisible = () => state !== 'hidden';
    s.window.isFocused = () => state !== 'unfocused';
    s.window.minimized = state === 'minimized';
    const notice = { title: 'T', tag: state, urgency: 'alarm', sessionId: 'abc', topic: 'topic' };
    await s.ipcMain.invoke(DASHBOARD.NOTIFY, s.event, notice);
    assert.deepEqual(flashes, state === 'focused' ? [] : [true]);
    s.window.emit('focus');
    assert.equal(flashes.at(-1), false);
    const count = flashes.length;
    s.ipcMain.deliver(DASHBOARD.NOTIFY_CLEAR_ATTENTION, senderEvent(new FakeWebContents('https://evil.test')));
    assert.equal(flashes.length, count);
    s.ipcMain.deliver(DASHBOARD.NOTIFY_CLEAR_ATTENTION, s.event);
    assert.equal(flashes.length, count + 1);
    FakeNotification.created[0].emit('click');
    assert.equal(flashes.at(-1), false);
    assert.deepEqual(s.contents.sentOn(DASHBOARD.NOTIFY_CLICK), [{ tag: state, sessionId: 'abc', topic: 'topic' }]);
    assert.ok(s.window.calls.some(([name]) => name === 'focus'));
    s.bridges.dispose();
    assert.equal(s.window.listenerCount('focus'), 0);
  }
});

test('macOS urgency chooses dock bounce and every clear cancels the held bounce', async () => {
  const calls = [];
  const dock = { bounce: (kind) => { calls.push(kind); return calls.length; }, cancelBounce: (id) => calls.push(id) };
  const s = setup({ app: { dock } });
  s.window.isVisible = () => true;
  s.window.isFocused = () => false;
  for (const [urgency, kind] of [['alarm', 'critical'], ['normal', 'informational']]) {
    await s.ipcMain.invoke(DASHBOARD.NOTIFY, s.event, { title: 'T', tag: urgency, urgency });
    assert.equal(calls.at(-1), kind);
    const id = calls.length;
    s.window.emit('focus');
    assert.equal(calls.at(-1), id);
    s.bridges.clearAttention();
    assert.equal(calls.length, id + 1);
  }
  s.window.isFocused = () => true;
  const count = calls.length;
  await s.ipcMain.invoke(DASHBOARD.NOTIFY, s.event, { title: 'T', tag: 'focused', urgency: 'alarm' });
  assert.equal(calls.length, count);
});

test('native clipboard copies untruncated dump paths only for the dashboard', async () => {
  const s = setup(), path = '/Downloads/' + 'long/'.repeat(100) + 'dump.zip';
  assert.equal(await s.ipcMain.invoke(DASHBOARD.DUMP_COPY, s.event, path), true);
  assert.deepEqual(s.clipboard.texts, [path]);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.DUMP_COPY, senderEvent(new FakeWebContents('https://evil.test/')), path), false);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.DUMP_COPY, s.event, null), false);
  s.bridges.dispose();
});

test('audio duck IPC rejects unauthorized senders and disposes its active lease', async () => {
  const calls = [];
  const clock = new FakeClock();
  const audioDuck = {
    duck: percent => { calls.push(['duck', percent]); return 42; },
    restore: (...args) => { calls.push(['restore', ...args]); return true; },
  };
  const s = setup({ audioDuck, speech: null, timers: clock });
  const invoke = payload => s.ipcMain.invoke(DASHBOARD.AUDIO_DUCK, s.event, payload);
  const stranger = senderEvent(new FakeWebContents('https://evil.test'));
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.AUDIO_DUCK, stranger, { op: 'duck', percent: 15 }),
    { ok: false, error: 'unauthorized' });
  assert.deepEqual(calls, []);
  assert.equal(clock.pending, 0);
  assert.deepEqual(await invoke({ op: 'duck', percent: 15, extra: true }), { ok: false, error: 'bad_request' });
  assert.deepEqual(await invoke({ op: 'duck', percent: 15 }), { ok: true, token: 1 });
  assert.deepEqual(await invoke({ op: 'heartbeat', token: 1 }), { ok: true, token: 1 });
  assert.deepEqual(await invoke({ op: 'restore', token: 41 }), { ok: false, error: 'stale_token' });
  assert.deepEqual(await invoke({ op: 'restore', token: 1 }), { ok: true, restored: true });
  assert.deepEqual(calls.at(-1), ['restore', 42]);
  await invoke({ op: 'duck', percent: 15 });
  s.bridges.audioDuckRestore('suspend');
  assert.deepEqual(calls.at(-1), ['restore', 42]);
  assert.equal(clock.pending, 0);
  await invoke({ op: 'duck', percent: 15 });
  s.bridges.dispose();
  assert.deepEqual(calls.at(-1), ['restore', 42]);
  assert.equal(clock.pending, 0);
  assert.equal(s.ipcMain.handlers.has(DASHBOARD.AUDIO_DUCK), false);
  const count = calls.length;
  s.bridges.dispose();
  assert.equal(calls.length, count);
  const throwing = setup({ audioDuck, isDashboardSender: () => { throw new Error('gate'); } });
  assert.deepEqual(await throwing.ipcMain.invoke(DASHBOARD.AUDIO_DUCK, throwing.event, { op: 'duck', percent: 15 }),
    { ok: false, error: 'unauthorized' });
  assert.equal(calls.length, count);
  throwing.bridges.dispose();
});

test('secondary audio leases have isolated tokens and lifecycle cleanup preserves main ownership', async () => {
  for (const boundary of ['closed', 'blur', 'minimize', 'will-navigate', 'render-process-gone', 'did-start-navigation']) {
    const calls = [];
    let nativeToken = 0;
    const s = setup({ isAudioDuckSender: () => true, audioDuck: {
      duck(percent) { calls.push(['duck', percent]); return ++nativeToken; },
      restore(token) { calls.push(['restore', token]); },
    } });
    const contents = new FakeWebContents(ORIGIN + '/s/secondary');
    const win = new FakeWindow(contents);
    const event = senderEvent(contents);
    s.bridges.attachAudioDuck(win);
    const invoke = (e, p) => s.ipcMain.invoke(DASHBOARD.AUDIO_DUCK, e, p);
    const main = await invoke(s.event, { op: 'duck', percent: 30 });
    const secondary = await invoke(event, { op: 'duck', percent: 10 });
    assert.notEqual(main.token, secondary.token);
    for (const op of ['heartbeat', 'restore']) {
      assert.equal((await invoke(event, { op, token: main.token })).error, 'stale_token');
      assert.equal((await invoke(s.event, { op, token: secondary.token })).error, 'stale_token');
    }
    assert.equal(await s.ipcMain.invoke(DASHBOARD.NOTIFY, event, { title: 'blocked' }), false);
    contents.emit('did-start-navigation', { isMainFrame: false, isSameDocument: false });
    contents.emit('did-start-navigation', { isMainFrame: true, isSameDocument: true });
    assert.deepEqual(calls.at(-1), ['duck', 10]);
    (['will-navigate', 'render-process-gone', 'did-start-navigation'].includes(boundary) ? contents : win)
      .emit(boundary, { isMainFrame: true, isSameDocument: false });
    assert.deepEqual(calls.at(-1), ['duck', 30], boundary);
    if (boundary === 'closed') {
      assert.equal(win.listenerCount('blur'), 0);
      assert.equal(contents.listenerCount('will-navigate'), 0);
      assert.equal(contents.listenerCount('render-process-gone'), 0);
    }
    assert.equal((await invoke(s.event, { op: 'heartbeat', token: main.token })).ok, true);
    assert.equal((await invoke(event, { op: 'heartbeat', token: secondary.token })).error, 'stale_token');
    await invoke(s.event, { op: 'restore', token: main.token });
    assert.deepEqual(calls.at(-1), ['restore', nativeToken]);
    s.bridges.dispose();
  }
});

test('surviving heartbeat reconciles a failed strongest-remaining lease after Studio release', async () => {
  for (const close of [false, true]) {
    const clock = new FakeClock(), calls = [];
    let fail = false, token = 0;
    const s = setup({ timers: clock, isAudioDuckSender: () => true, audioDuck: {
      duck(percent) { calls.push(percent); return fail ? null : ++token; },
      restore() { return true; }
    } });
    const contents = new FakeWebContents(ORIGIN + '/companion/studio');
    const win = new FakeWindow(contents), event = senderEvent(contents);
    s.bridges.attachAudioDuck(win);
    const invoke = (event, payload) => s.ipcMain.invoke(DASHBOARD.AUDIO_DUCK, event, payload);
    const main = await invoke(s.event, { op: 'duck', percent: 30 });
    const studio = await invoke(event, { op: 'duck', percent: 0 });
    fail = true;
    if (close) win.emit('closed');
    else await invoke(event, { op: 'restore', token: studio.token });
    assert.deepEqual(calls, [30, 0, 30]);
    fail = false;
    assert.equal((await invoke(s.event, { op: 'heartbeat', token: main.token })).ok, true);
    assert.deepEqual(calls, [30, 0, 30, 30]);
    s.bridges.dispose();
    assert.equal(clock.pending, 0);
  }
});

test('last-lease restore retains native token for bounded retries and repeated teardown recovery', async () => {
  const clock = new FakeClock(), calls = [];
  let fail = true;
  const s = setup({ timers: clock, audioDuck: {
    duck() { return 81; },
    restore(token) { calls.push(token); return !fail; }
  } });
  const invoke = payload => s.ipcMain.invoke(DASHBOARD.AUDIO_DUCK, s.event, payload);
  const lease = await invoke({ op: 'duck', percent: 0 });
  await invoke({ op: 'restore', token: lease.token });
  assert.deepEqual(calls, [81]);
  assert.equal(clock.pending, 1);
  clock.advance(3000);
  assert.deepEqual(calls, [81, 81, 81, 81]);
  assert.equal(clock.pending, 0, 'retry budget exhausted without leaked timers');
  fail = false;
  s.bridges.dispose();
  assert.equal(calls.at(-1), 81);
  assert.equal(clock.pending, 0);
  const count = calls.length;
  clock.advance(300000);
  assert.equal(calls.length, count);
});

test('last-lease restore recovers on its scheduled retry after teardown', async () => {
  const clock = new FakeClock();
  let fail = true, restores = 0;
  const s = setup({ timers: clock, audioDuck: {
    duck() { return 82; },
    restore(token) { assert.equal(token, 82); restores++; return !fail; }
  } });
  await s.ipcMain.invoke(DASHBOARD.AUDIO_DUCK, s.event, { op: 'duck', percent: 0 });
  s.bridges.dispose();
  assert.equal(clock.pending, 1);
  fail = false;
  clock.advance(1000);
  assert.ok(restores >= 2);
  assert.equal(clock.pending, 0);
});

test('capture uses its dedicated gate and retains strict request keys', async () => {
  const contents = new FakeWebContents(ORIGIN + '/s/secondary');
  let calls = 0;
  contents.capturePage = async () => { calls++; return { isEmpty: () => true }; };
  const s = setup({ isCaptureSender: e => e.sender === contents });
  const event = senderEvent(contents);
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.CAPTURE, event, { other: true }), { ok: false, error: 'bad_request' });
  assert.equal(calls, 0);
  await s.ipcMain.invoke(DASHBOARD.CAPTURE, event, {});
  assert.equal(calls, 1);
  await s.ipcMain.invoke(DASHBOARD.CAPTURE, s.event, {});
  assert.equal(calls, 1);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.CAMERA_ARM, event, {}), false);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.CAMERA_CAPTURE, event, {}), false);
  s.bridges.dispose();
  const fallback = setup({ isAudioDuckSender: () => true });
  await fallback.ipcMain.invoke(DASHBOARD.CAPTURE, event, {});
  assert.equal(calls, 1, 'missing capture gate stays main-only');
  fallback.bridges.dispose();
});

test('trace IPC rejects foreign senders, payloads, inactive and navigated frames before toggling', async () => {
  let calls = 0;
  const snapshot = { phase: 'recording', revision: 2 };
  const s = setup({ traceCapture: { status: () => snapshot, toggle: async () => { calls++; return snapshot; } } });
  const frame = s.event.senderFrame;
  frame.executeJavaScript = async () => true;
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.TRACE_STATE, s.event), snapshot);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.TRACE_STATE, senderEvent(new FakeWebContents())), null);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.TRACE_TOGGLE, senderEvent(new FakeWebContents())), null);
  assert.equal(await s.ipcMain.invoke(DASHBOARD.TRACE_TOGGLE, s.event, {}), null);
  frame.executeJavaScript = async () => false;
  assert.equal(await s.ipcMain.invoke(DASHBOARD.TRACE_TOGGLE, s.event), null);
  s.window.minimized = true;
  frame.executeJavaScript = async () => true;
  assert.equal(await s.ipcMain.invoke(DASHBOARD.TRACE_TOGGLE, s.event), null);
  s.window.minimized = false;
  let release, entered;
  const ready = new Promise(r => { entered = r; });
  frame.executeJavaScript = () => { entered(); return new Promise(r => { release = r; }); };
  const pending = s.ipcMain.invoke(DASHBOARD.TRACE_TOGGLE, s.event);
  await ready; s.allowed.delete(s.contents); release(true);
  assert.equal(await pending, null);
  assert.equal(calls, 0);
  s.allowed.add(s.contents);
  frame.executeJavaScript = async () => true;
  assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.TRACE_TOGGLE, s.event), snapshot);
  assert.equal(calls, 1);
  s.bridges.dispose();
  assert.equal(s.ipcMain.handlers.has(DASHBOARD.TRACE_TOGGLE), false);
});
