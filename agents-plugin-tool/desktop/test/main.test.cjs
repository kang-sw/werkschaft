'use strict';
// main.cjs keeps its decisions in main-policy.cjs; these cover them, plus a
// smoke load of main.cjs itself under a stubbed `electron`.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { LOCAL_CHANNELS, isConnectUrl } = require('../electron/local-pages.cjs');
const { FakeWebContents, senderEvent, tick } = require('./e1-fakes.cjs');
const { MENU, TRAY } = require('../electron/tray-menu.cjs');
const { splashStrings } = require('../electron/i18n.cjs');
const Module = require('node:module');
const path = require('node:path');
const policy = require('../electron/main-policy.cjs');
const nav = require('../electron/navigation.cjs');
const devToolsShortcut = require('../electron/devtools-shortcut.cjs');
const { BOOT_NONCE } = require('../electron/portable-contract.cjs');
const { DASHBOARD: CHANNEL } = require('../electron/ipc-channels.cjs');

const { PIN, startApp, rendererLoss, crashWindow, sendBreadcrumb, crashFiles, LEAVE_TITLE, leaveDialogs, unload } = require('./main-harness.cjs');
const FILE_BASE = 'file:///opt/werkschaft/ui';

test('web preferences isolate every shell page', () => {
  const prefs = policy.webPreferences({ preload: '/p.cjs' });
  assert.deepEqual(prefs, {
    preload: '/p.cjs', contextIsolation: true, sandbox: true, nodeIntegration: false,
    nodeIntegrationInSubFrames: false, nodeIntegrationInWorker: false, webSecurity: true,
    allowRunningInsecureContent: false, webviewTag: false, navigateOnDragDrop: false,
    safeDialogs: true, spellcheck: true, devTools: false,
  });
  assert.equal(policy.webPreferences({ spellcheck: false }).spellcheck, false);
  assert.equal(policy.webPreferences({ devTools: true }).devTools, true);
  assert.equal(policy.webPreferences({ devTools: 'yes' }).devTools, false);
});

test('developer tools: all builds, independent of evaluation metadata', () => {
  assert.equal(policy.devToolsAllowed({ isPackaged: false, evaluation: false }), true, 'unpackaged development run');
  assert.equal(policy.devToolsAllowed({ isPackaged: true, evaluation: true }), true, 'packaged evaluation build');
  assert.equal(policy.devToolsAllowed({ isPackaged: true, evaluation: false }), true, 'packaged production build');
  assert.equal(policy.devToolsAllowed({ isPackaged: true, evaluation: 'true' }), true);
  assert.equal(policy.devToolsAllowed({}), true, 'metadata is irrelevant');
  assert.equal(policy.devToolsAllowed(), true);
  for (const devTools of [true, false]) {
    for (const main of [true, false]) {
      assert.equal(policy.windowOptions({ main, platform: 'win32', devTools }).webPreferences.devTools, devTools);
    }
  }
  assert.equal(policy.windowOptions({ main: true, platform: 'darwin' }).webPreferences.devTools, false);
});

test('main.cjs passes the unconditional DevTools policy to windows and menus', () => {
  const source = require('node:fs').readFileSync(require.resolve('../electron/main.cjs'), 'utf8');
  assert.match(source, /devTools = policy\.devToolsAllowed\(\)/);
  const windows = source.match(/policy\.windowOptions\(\{[^}]*\}\)/g);
  assert.equal(windows.length, 2);
  for (const call of windows) assert.match(call, /\bdevTools\b/);
  assert.match(source, /trayMenu\.installMenus\(\{[^}]*\bdevTools\b[^}]*\}\)/);
  assert.match(source, /case MENU\.DEVTOOLS_F12: \{\s*if \(!devTools\) break;/);
  assert.match(source, /contents\.on\('devtools-opened'/);
  assert.match(source, /toggleContents: contents/);
  assert.ok(source.indexOf('devTools = policy.devToolsAllowed') < source.indexOf('trayMenu.installMenus('));
});

test('DevTools shortcuts open detached, toggle closed, and consume auto-repeat', () => {
  const { EventEmitter } = require('node:events');
  const contents = new EventEmitter();
  let opened = 0;
  let closed = 0;
  let openOptions;
  let openedState = false;
  contents.isDevToolsOpened = () => openedState;
  contents.openDevTools = (options) => { opened++; openOptions = options; openedState = true; };
  contents.closeDevTools = () => { closed++; openedState = false; };
  devToolsShortcut.attach(contents, { platform: 'win32' });

  let prevented = 0;
  let menuFallbacks = 0;
  const menuFallback = () => {
    menuFallbacks++;
    if (openedState) {
      closed++;
      openedState = false;
    } else {
      opened++;
      openedState = true;
    }
  };
  const dispatch = input => {
    let wasPrevented = false;
    contents.emit('before-input-event', {
      preventDefault: () => { prevented++; wasPrevented = true; },
    }, input);
    if (!wasPrevented) menuFallback();
    return wasPrevented;
  };

  assert.equal(dispatch({ type: 'keyDown', key: 'F12' }), true);
  assert.deepEqual(openOptions, { mode: 'detach' });
  assert.equal(dispatch({ type: 'keyDown', key: 'F12', isAutoRepeat: true }), true);
  assert.equal(dispatch({ type: 'keyDown', key: 'f12', isAutoRepeat: true }), true);
  assert.deepEqual({ opened, closed, prevented, menuFallbacks }, { opened: 1, closed: 0, prevented: 3, menuFallbacks: 0 });

  assert.equal(dispatch({ type: 'keyDown', key: 'i', control: true, shift: true }), true);
  assert.equal(dispatch({ type: 'keyDown', key: 'I', control: true, shift: true, isAutoRepeat: true }), true);
  assert.deepEqual({ opened, closed, prevented, menuFallbacks }, { opened: 1, closed: 1, prevented: 5, menuFallbacks: 0 });

  assert.equal(dispatch({ type: 'keyDown', key: 'I', control: true, shift: true }), true);
  assert.deepEqual(openOptions, { mode: 'detach' });
  assert.deepEqual({ opened, closed, prevented, menuFallbacks }, { opened: 2, closed: 1, prevented: 6, menuFallbacks: 0 });
});

test('DevTools shortcut matching supports macOS and rejects modifier collisions', () => {
  assert.equal(devToolsShortcut.isShortcut({ type: 'keyDown', key: 'I', meta: true, alt: true }, 'darwin'), true);
  assert.equal(devToolsShortcut.isShortcut({ type: 'keyDown', key: 'I', meta: true, alt: true, isAutoRepeat: true }, 'darwin'), true);
  assert.equal(devToolsShortcut.isShortcut({ type: 'keyDown', key: 'I', control: true, shift: true }, 'darwin'), false);
  assert.equal(devToolsShortcut.isShortcut({ type: 'keyDown', key: 'F12', shift: true }, 'win32'), false);
});

test('devtools-opened attaches one close handler to the DevTools WebContents', () => {
  const { EventEmitter } = require('node:events');
  const shell = new EventEmitter();
  const devtools = new EventEmitter();
  let closed = 0;
  shell.isDevToolsOpened = () => true;
  shell.closeDevTools = () => { closed++; };
  assert.equal(devToolsShortcut.attach(devtools, { platform: 'win32', toggleContents: shell }), true);
  assert.equal(devToolsShortcut.attach(devtools, { platform: 'win32', toggleContents: shell }), false);
  let prevented = 0;
  devtools.emit('before-input-event', { preventDefault: () => { prevented++; } }, { type: 'keyDown', key: 'F12' });
  assert.deepEqual({ closed, prevented }, { closed: 1, prevented: 1 });
});

test('window options: main shows with the connecting title, secondaries stay hidden', () => {
  const main = policy.windowOptions({ main: true, platform: 'darwin', preload: '/p', icon: '/i.png' });
  assert.equal(main.title, 'Werkschaft — Connecting…');
  assert.equal(main.show, true);
  assert.equal(main.icon, undefined, 'macOS takes the bundle icon');
  assert.deepEqual([main.width, main.height, main.minWidth, main.minHeight], [1280, 860, 760, 520]);
  assert.equal(main.frame, undefined);
  const secondary = policy.windowOptions({ main: false, platform: 'win32', icon: '/i.ico' });
  assert.equal(secondary.title, 'Werkschaft');
  assert.equal(secondary.show, false);
  assert.equal(secondary.icon, '/i.ico');
  assert.equal(secondary.frame, undefined);
  assert.equal(policy.windowOptions({ main: true, platform: 'win32', ownTitleStrip: true }).titleBarStyle, 'hidden');
  assert.equal(policy.windowOptions({ main: true, platform: 'linux', ownTitleStrip: true }).frame, false);
  assert.equal(policy.windowOptions({ main: false, platform: 'linux', ownTitleStrip: true }).frame, undefined);
  assert.equal(policy.windowOptions({ main: true, platform: 'darwin', ownTitleStrip: true }).frame, undefined);
});

test('caps: base features, speech only when loaded, frozen', () => {
  const caps = policy.buildCaps({ shellVersion: '0.1.0', apiVersion: 1, platform: 'darwin' });
  assert.deepEqual({ ...caps, features: [...caps.features] }, {
    shell: 'electron', platform: 'darwin', apiVersion: 1, shellVersion: '0.1.0',
    features: ['folder-drop.v1', 'folder-picker.v1', 'webcard-subframe.v1', 'browser.v1', 'browser.v2', 'capture.v1', 'drag.v1', 'notify.v1', 'theme.v1', 'update.v1', 'runtime-update.v1', 'login.v1', 'daemon.v1', 'capture.rect.v1', 'capture.window.v1', 'capture.region-context.v1', 'capture.clipboard.v1', 'meeting-recording.v1'],
  });
  assert.ok(policy.buildCaps({ shellVersion: '0.1.0', apiVersion: 1, platform: 'linux' }).features.includes('titlebar.v1'));
  assert.ok(Object.isFrozen(caps) && Object.isFrozen(caps.features));
  assert.ok(!caps.features.includes('speech.v1'));
  assert.ok(!caps.features.includes('audio-duck.v1'));
  for (const speech of [false, true]) for (const audioDuck of [false, true]) {
    const features = policy.buildCaps({ shellVersion: 1, apiVersion: 1, speech, audioDuck }).features;
    assert.equal(features.includes('speech.v1'), speech);
    assert.equal(features.includes('audio-duck.v1'), audioDuck);
  }
  assert.ok(policy.buildCaps({ shellVersion: 1, apiVersion: 1, speech: true }).features.includes('speech.v1'));
  assert.ok(!policy.buildCaps({ shellVersion: 1, apiVersion: 1, update: false }).features.includes('update.v1'));
  assert.ok(policy.buildCaps({ shellVersion: 1, apiVersion: 1, tray: true }).features.includes('tray.v1'));
  assert.ok(!policy.buildCaps({ shellVersion: 1, apiVersion: 1, tray: false }).features.includes('tray.v1'));
});

test('without a tray, close minimizes to a reachable taskbar window on every platform', () => {
  for (const platform of ['linux', 'win32', 'darwin']) {
    assert.equal(policy.closeStep({ platform, tray: false, fullScreen: true }), 'minimize');
    assert.equal(policy.closeStep({ platform, tray: false }), 'minimize');
  }
  assert.equal(policy.closeStep({ platform: 'linux', tray: true }), 'hide');
});

test('initAnswer: only the pinned dashboard top frame, secondaries get the marker', () => {
  const caps = policy.buildCaps({ shellVersion: '0.1.0', apiVersion: 1, platform: 'linux' });
  const base = { isMainWindow: true, isSecondaryWindow: false, isMainFrame: true, frameUrl: `${PIN}/s/x`, pin: PIN, caps };
  assert.deepEqual(policy.initAnswer({ ...base, update: { channel: { version: '0.1.0', canary: false }, phase: { phase: 'none' } } }),
    { origin: PIN, caps, update: { channel: { version: '0.1.0', canary: false }, phase: { phase: 'none' } } });
  assert.deepEqual(policy.initAnswer({ ...base, update: {} }).update, { channel: null, phase: { phase: 'unchecked' } });
  assert.equal(policy.initAnswer(base).update, null, 'an unconfigured updater exposes no update API');
  assert.equal(policy.initAnswer({ ...base, isMainFrame: false }), null);
  assert.equal(policy.initAnswer({ ...base, pin: null }), null);
  assert.equal(policy.initAnswer({ ...base, frameUrl: 'http://127.0.0.1:39418/' }), null);
  assert.equal(policy.initAnswer({ ...base, frameUrl: `${FILE_BASE}/index.html` }), null);
  assert.equal(policy.initAnswer({ ...base, frameUrl: 'http://user@127.0.0.1:39417/' }), null);
  assert.deepEqual(policy.initAnswer({ ...base, isMainWindow: false, isSecondaryWindow: true }), { origin: PIN, secondary: true, meetingRecording: true, audioDuck: false, caps: { ...caps, features: ['capture.v1', 'capture.rect.v1', 'meeting-recording.v1'] } });
  assert.equal(policy.initAnswer({ ...base, isMainWindow: false }), null, 'a card or unknown webContents');
});

test('isDashboardFrame', () => {
  const base = { isMainWindow: true, isMainFrame: true, frameUrl: `${PIN}/`, pin: PIN };
  assert.equal(policy.isDashboardFrame(base), true);
  assert.equal(policy.isDashboardFrame({ ...base, isMainWindow: false }), false);
  assert.equal(policy.isDashboardFrame({ ...base, isMainFrame: false }), false);
  assert.equal(policy.isDashboardFrame({ ...base, pin: null }), false);
  assert.equal(policy.isDashboardFrame({ ...base, frameUrl: 'https://example.com/' }), false);
});

test('updatePhase prefers phase(), then status().phase, else unchecked', () => {
  assert.deepEqual(policy.updatePhase({ phase: () => ({ phase: 'ready', version: '1.0.0' }) }), { phase: 'ready', version: '1.0.0' });
  assert.deepEqual(policy.updatePhase({ status: () => ({ state: 'phase', phase: { phase: 'none' } }) }), { phase: 'none' });
  assert.deepEqual(policy.updatePhase({ status: () => null }), { phase: 'unchecked' });
  assert.deepEqual(policy.updatePhase({ phase: () => { throw new Error('x'); } }), { phase: 'unchecked' });
  assert.deepEqual(policy.updatePhase(null), { phase: 'unchecked' });
});

test('permissions: audio capture, clipboard and fullscreen for the dashboard origin only', () => {
  const url = `${PIN}/s/x`;
  assert.equal(policy.permissionAllowed({ permission: 'media', mediaTypes: ['audio'], requestingUrl: url, pin: PIN }), true);
  assert.equal(policy.permissionAllowed({ permission: 'media', mediaTypes: ['audio', 'video'], requestingUrl: url, pin: PIN }), false);
  assert.equal(policy.permissionAllowed({ permission: 'media', mediaTypes: [], requestingUrl: url, pin: PIN }), false);
  assert.equal(policy.permissionAllowed({ permission: 'media', requestingUrl: url, pin: PIN }), false);
  for (const permission of ['clipboard-read', 'clipboard-sanitized-write', 'fullscreen', 'local-fonts']) {
    assert.equal(policy.permissionAllowed({ permission, requestingUrl: url, pin: PIN }), true, permission);
    assert.equal(policy.permissionAllowed({ permission, requestingUrl: 'https://example.com/', pin: PIN }), false, permission);
  }
  for (const permission of ['geolocation', 'notifications', 'midi', 'openExternal', 'display-capture']) {
    assert.equal(policy.permissionAllowed({ permission, requestingUrl: url, pin: PIN }), false, permission);
  }
  assert.equal(policy.permissionAllowed({ permission: 'clipboard-read', requestingUrl: url, pin: null }), false);
  assert.equal(policy.permissionCheckAllowed({ permission: 'media', mediaType: 'audio', requestingOrigin: PIN, pin: PIN }), true);
  assert.equal(policy.permissionCheckAllowed({ permission: 'media', mediaType: 'video', requestingOrigin: PIN, pin: PIN }), false);
  assert.equal(policy.permissionCheckAllowed({ permission: 'clipboard-read', requestingOrigin: PIN, pin: PIN }), true);
  assert.equal(policy.permissionCheckAllowed({ permission: 'clipboard-read', requestingOrigin: 'http://127.0.0.1:1', pin: PIN }), false);
});

test('titles: notices and local pages (shell.rs)', () => {
  assert.equal(policy.fallbackTitle('1.2.3'), 'Werkschaft — Safe Fallback v1.2.3');
  assert.equal(policy.noticeTitle(null), 'Werkschaft');
  assert.equal(policy.noticeTitle({ reason: 'Newer daemon running', fallback: null }), 'Werkschaft — Newer daemon running');
  assert.equal(policy.noticeTitle({ reason: 'x', fallback: { version: '1.0.0' } }), 'Werkschaft — Safe Fallback v1.0.0');
  assert.equal(policy.localTitle(nav.CONNECT_VIEW), 'Werkschaft — Recovery');
  assert.equal(policy.localTitle(nav.CONNECT_VIEW, { floor_blocked: true }), 'Werkschaft — Recovery (Fallback Blocked)');
  assert.equal(policy.localTitle(nav.PYTHON_VIEW, { reason: 'Python 3 not found' }), 'Werkschaft — Python 3 not found — Connection → Retry');
  assert.equal(policy.localTitle(nav.PYTHON_VIEW), 'Werkschaft — Python 3 is required — Connection → Retry');
});

test('connectNotice reads RuntimeManager answers', () => {
  assert.equal(policy.connectNotice(null), null);
  assert.equal(policy.connectNotice({ url: PIN, notice: null }), null);
  assert.deepEqual(policy.connectNotice({ notice: { kind: 'refusal', version: null, title: 'Werkschaft — No', text: 'No' } }),
    { reason: 'No', fallback: null, title: 'Werkschaft — No' });
  const fallback = policy.connectNotice({ notice: { kind: 'fallback', version: '1.0.0', text: 'Running on…' } });
  assert.deepEqual(fallback, { reason: 'Running on…', fallback: { version: '1.0.0' }, title: 'Werkschaft — Safe Fallback v1.0.0' });
  assert.deepEqual(policy.connectNotice({ fallback: { lkgVersion: '0.9.0' } }).fallback, { version: '0.9.0' });
  assert.equal(policy.connectNotice({ fallback: { lkgVersion: '0.9.0' } }).reason, policy.fallbackText('0.9.0'));
  assert.deepEqual(policy.connectNotice({ refusal: 'Busy' }), { reason: 'Busy', fallback: null, title: 'Werkschaft — Busy' });
});

test('connectNotice and local titles localize known daemon refusals without mutating the result', () => {
  const raw = 'Could not prepare the replacement daemon. Retry later.';
  const enPlain = 'Could not prepare the replacement background service. Retry later.';
  const koPlain = '교체할 백그라운드 서비스를 준비하지 못했습니다. 나중에 다시 시도하세요.';
  const refused = Object.freeze({ refusal: raw, refusalCode: 'staging-failed' });
  assert.deepEqual(policy.connectNotice(refused, 'en'),
    { reason: enPlain, fallback: null, title: `Werkschaft — ${enPlain}` });
  assert.deepEqual(policy.connectNotice(refused, 'ko'),
    { reason: koPlain, fallback: null, title: `Werkschaft — ${koPlain}` });
  assert.equal(refused.refusal, raw);
  assert.equal(refused.refusalCode, 'staging-failed');
  assert.equal(policy.connectNotice(refused).reason, enPlain, 'en is the default locale');

  // A RuntimeManager notice text that is already localized stays as-is
  // (idempotent), in both directions.
  const givenKo = Object.freeze({ notice: Object.freeze({ kind: 'refusal', version: null, title: 'x', text: koPlain }) });
  assert.equal(policy.connectNotice(givenKo, 'ko').reason, koPlain);
  assert.equal(policy.connectNotice(givenKo, 'ko').title, `Werkschaft — ${koPlain}`);
  const givenEn = { notice: { kind: 'refusal', version: null, title: 'x', text: enPlain } };
  assert.equal(policy.connectNotice(givenEn, 'en').reason, enPlain);
  assert.equal(policy.connectNotice(givenEn, 'ko').reason, koPlain);
  assert.equal(givenEn.notice.text, enPlain, 'given text is not mutated');
  // Raw given text also localizes.
  assert.equal(policy.connectNotice({ notice: { kind: 'refusal', text: raw } }, 'ko').reason, koPlain);
  assert.equal(policy.connectNotice({ notice: { reason: raw } }, 'en').reason, enPlain);

  // Fallback precedence is unchanged: a fallback wins over a refusal, and
  // already-localized fallback text passes through untouched.
  const both = policy.connectNotice({ fallback: { lkgVersion: '0.9.0' }, refusal: raw }, 'ko');
  assert.deepEqual(both.fallback, { version: '0.9.0' });
  assert.equal(both.reason, policy.fallbackText('0.9.0', 'ko'));
  assert.equal(both.title, 'Werkschaft — 안전 폴백 v0.9.0');
  const fallbackGiven = policy.connectNotice({ notice: { kind: 'fallback', version: '1.0.0', text: koPlain } }, 'ko');
  assert.deepEqual(fallbackGiven.fallback, { version: '1.0.0' });
  assert.equal(fallbackGiven.reason, koPlain, 'already-localized fallback text is preserved verbatim');

  // Unknown future refusals are preserved verbatim in both locales.
  assert.deepEqual(policy.connectNotice({ refusal: 'Busy in 2030' }, 'ko'),
    { reason: 'Busy in 2030', fallback: null, title: 'Werkschaft — Busy in 2030' });

  // noticeTitle and the Python local title follow the same rule.
  assert.equal(policy.noticeTitle({ reason: raw, fallback: null }, 'ko'), `Werkschaft — ${koPlain}`);
  assert.equal(policy.noticeTitle({ reason: koPlain, fallback: null }, 'ko'), `Werkschaft — ${koPlain}`);
  assert.equal(policy.noticeTitle({ reason: 'Busy in 2030', fallback: null }, 'ko'), 'Werkschaft — Busy in 2030');
  assert.equal(policy.localTitle(nav.PYTHON_VIEW, { reason: 'Python 3 is required' }, 'ko'),
    'Werkschaft — Python 3이 필요합니다 — 연결 → 다시 연결');
  assert.equal(policy.localTitle(nav.PYTHON_VIEW, { reason: 'Python 3 is required' }),
    'Werkschaft — Python 3 is required — Connection → Retry');
  assert.equal(policy.localTitle(nav.PYTHON_VIEW, { reason: 'Python 3 not found' }, 'ko'),
    'Werkschaft — Python 3 not found — 연결 → 다시 연결', 'unknown diagnostics reason is preserved');
  assert.equal(policy.localTitle(nav.PYTHON_VIEW, {}, 'ko'),
    'Werkschaft — Python 3이 필요합니다 — 연결 → 다시 연결');
});

test('failurePage: python errors show the Python view', () => {
  assert.equal(policy.failurePage({ code: 'python-missing' }), nav.PYTHON_VIEW);
  assert.equal(policy.failurePage({ code: 'launch-failed', pythonRequired: true }), nav.PYTHON_VIEW);
  assert.equal(policy.failurePage({ code: 'launch-failed' }), nav.CONNECT_VIEW);
  assert.equal(policy.failurePage(null), nav.CONNECT_VIEW);
});

test('attachTarget keeps the open dashboard page only for a bare root at its origin', () => {
  const current = `${PIN}/s/session?tab=terminal`;
  assert.equal(policy.attachTarget(current, `${PIN}/`), current);
  assert.equal(policy.attachTarget(current, `${PIN}/?login=abc`), `${PIN}/?login=abc`);
  assert.equal(policy.attachTarget(current, 'http://127.0.0.1:39418/'), 'http://127.0.0.1:39418/');
  assert.equal(policy.attachTarget(`${FILE_BASE}/index.html`, `${PIN}/`), `${PIN}/`);
  assert.equal(policy.attachTarget('', `${PIN}/`), `${PIN}/`);
});

test('closeStep: macOS leaves full screen first; others hide', () => {
  assert.equal(policy.closeStep({ platform: 'win32', fullScreen: true }), 'hide');
  assert.equal(policy.closeStep({ platform: 'darwin' }), 'hide');
  assert.equal(policy.closeStep({ platform: 'darwin', fullScreen: true }), 'exit-full-screen');
  assert.equal(policy.closeStep({ platform: 'darwin', fullScreen: true, pending: true }), 'wait');
});

test('navigationVerdict: dashboard allowed, local only in the main window, the rest external or blocked', () => {
  const previous = nav.localBase();
  nav.setLocalBase(FILE_BASE);
  try {
    assert.equal(policy.navigationVerdict({ url: `${PIN}/x`, pin: PIN, isMainWindow: false }), 'allow');
    assert.equal(policy.navigationVerdict({ url: `${FILE_BASE}/index.html`, pin: PIN, isMainWindow: true }), 'allow');
    assert.equal(policy.navigationVerdict({ url: `${FILE_BASE}/index.html`, pin: PIN, isMainWindow: false }), 'block');
    assert.equal(policy.navigationVerdict({ url: 'https://example.com/', pin: PIN, isMainWindow: true }), 'external');
    assert.equal(policy.navigationVerdict({ url: 'javascript:alert(1)', pin: PIN, isMainWindow: true }), 'block');
    assert.equal(policy.navigationVerdict({ url: `${FILE_BASE}/strip.html`, pin: PIN, isMainWindow: true }), 'block');
  } finally {
    nav.setLocalBase(previous);
  }
});

test('loadFailureRecovers: real dashboard load failures only', () => {
  const base = { errorCode: -102, isMainFrame: true, url: `${PIN}/`, pin: PIN };
  assert.equal(policy.loadFailureRecovers(base), true);
  assert.equal(policy.loadFailureRecovers({ ...base, errorCode: -3 }), false);
  assert.equal(policy.loadFailureRecovers({ ...base, isMainFrame: false }), false);
  assert.equal(policy.loadFailureRecovers({ ...base, url: 'https://example.com/' }), false);
});

test('cookieDetails: host-only, HttpOnly, strict, with an expiry from maxAge', () => {
  assert.deepEqual(policy.cookieDetails({ url: `${PIN}/`, name: 'ws', value: 'v', maxAge: 60 }, 1_000_000),
    { url: `${PIN}/`, name: 'ws', value: 'v', httpOnly: true, secure: false, sameSite: 'strict', path: '/', expirationDate: 1060 });
  assert.equal(policy.cookieDetails({ url: PIN, name: 'ws', value: 'v' }).expirationDate, undefined);
});

// The shell updater's feed walks redirects itself (redirect: 'manual'), which
// Electron's net.fetch rejects, and RuntimeManager talks to loopback; both keep
// Node's global fetch, so main.cjs passes neither a fetch option.
test('main.cjs keeps Node fetch for the shell updater and the runtime manager', () => {
  const source = require('node:fs').readFileSync(require.resolve('../electron/main.cjs'), 'utf8');
  for (const ctor of ['new updaterModule.ShellUpdater({', 'new runtimeModule.RuntimeManager({']) {
    const at = source.indexOf(ctor);
    assert.ok(at > 0, ctor);
    assert.doesNotMatch(source.slice(at, source.indexOf('});', at)), /fetch/, `${ctor} must not override fetch`);
  }
  assert.doesNotMatch(source, /net\.fetch\s*\(/);
});

// ---- main.cjs smoke load ----------------------------------------------------

function loadMainWith(electron) {
  const file = require.resolve('../electron/main.cjs');
  const original = Module._load;
  Module._load = function load(request, parent, isMain) {
    if (request === 'electron') return electron;
    return original.call(this, request, parent, isMain);
  };
  try {
    delete require.cache[file];
    require(file);
  } finally {
    Module._load = original;
    delete require.cache[file];
  }
}

test('main.cjs: a second instance quits at once and creates nothing', () => {
  const calls = [];
  const app = {
    setName: (n) => calls.push(['setName', n]),
    setPath: (k, v) => calls.push(['setPath', k, path.basename(v)]),
    setAppUserModelId: (id) => calls.push(['aumid', id]),
    requestSingleInstanceLock: () => false,
    quit: () => calls.push(['quit']),
    on: (name) => calls.push(['on', name]),
    whenReady: () => { calls.push(['whenReady']); return new Promise(() => {}); },
  };
  loadMainWith({ app });
  assert.ok(calls.some(([c, n]) => c === 'setName' && n === 'Werkschaft'));
  assert.ok(calls.some(([c]) => c === 'quit'));
  assert.ok(!calls.some(([c]) => c === 'whenReady'), 'no startup without the lock');
  const events = calls.filter(([c]) => c === 'on').map(([, n]) => n);
  assert.ok(!events.includes('second-instance'));
  for (const name of ['before-quit', 'will-quit', 'activate', 'window-all-closed']) assert.ok(events.includes(name), name);
});

test('native main window hosts pages, Retry reloads, recovery preserves drafts, and no-tray close stays reachable', async (ctx) => {
  const { DASHBOARD } = require('../electron/ipc-channels.cjs');
  for (const platform of ['linux', 'win32', 'darwin']) for (const trayPresent of [false, true]) {
    const { windows, Window, hooks, app, ipcMain, views, exitOptions, cardOptions, appMenu } = await startApp(ctx, { platform, trayPresent });
    const window = windows[0], event = { sender: window.webContents, senderFrame: { url: PIN + '/', parent: null } };
    assert.equal(exitOptions.getMainWindow(), window);
    assert.equal(exitOptions.getWindows()[0], window);
    assert.ok(exitOptions.getMainWindow() instanceof Window, 'dialogs get a native BrowserWindow');
    assert.equal(cardOptions.window, window);
    assert.equal(cardOptions.dashboard, window.webContents);
    assert.equal(cardOptions.contentOffset, undefined, 'BrowserCards use the native content origin');
    assert.ok(window.options.webPreferences.preload.endsWith('preload.cjs'));
    assert.equal(window.options.webPreferences.devTools, true, 'packaged non-evaluation main');
    const devItems = appMenu.find(m => m.label === 'View').submenu.filter(i => [MENU.DEVTOOLS, MENU.DEVTOOLS_F12].includes(i.id));
    assert.equal(devItems.length, 2);
    assert.deepEqual(devItems.map(i => i.accelerator), [platform === 'darwin' ? 'Cmd+Alt+I' : 'Ctrl+Shift+I', 'F12']);
    window.openHandler({ url: PIN + '/s/secondary' });
    const secondary = windows[1];
    assert.ok(secondary, 'dashboard popup creates secondary');
    assert.equal(secondary.options.webPreferences.devTools, true);
    for (const target of [window, secondary]) {
      let opened = 0, closed = 0, openState = false;
      const options = [];
      target.webContents.isDevToolsOpened = () => openState;
      target.webContents.openDevTools = value => {
        opened++;
        options.push(value);
        openState = true;
      };
      target.webContents.closeDevTools = () => { closed++; openState = false; };
      for (const item of devItems) {
        const before = opened + closed;
        const isF12 = item.accelerator === 'F12';
        let prevented = false;
        target.webContents.emit('before-input-event', { preventDefault() { prevented = true; } },
          isF12
            ? { type: 'keyDown', key: 'F12' }
            : { type: 'keyDown', key: 'I', control: platform !== 'darwin', shift: platform !== 'darwin', meta: platform === 'darwin', alt: platform === 'darwin' });
        if (target === window) {
          assert.equal(prevented, true);
        } else {
          assert.equal(prevented, false);
          item.click({}, target);
        }
        assert.equal(opened + closed, before + 1, 'one action per shortcut');
      }
      assert.equal(opened, 1);
      assert.equal(closed, 1);
      assert.deepEqual(options, [{ mode: 'detach' }]);
    }
    assert.equal(window.loaded.length, 2, 'both local and dashboard pages load in the native window');
    assert.ok(window.loaded[0].endsWith('index.html'));
    assert.equal(window.loaded[1], PIN + '/');
    window.webContents.emit('did-finish-load');
    assert.equal(window.zoom, 1.5);
    if (platform === 'win32') {
      assert.equal(window.options.titleBarStyle, 'hidden');
      assert.equal(window.options.titleBarOverlay.height, 34);
      assert.equal(views.length, 1, 'only the detached fallback strip is constructed');
      assert.deepEqual(window.children, []);
      let overlay;
      window.setTitleBarOverlay = value => { overlay = value; };
      const nativeEvent = { sender: window.webContents, senderFrame: window.webContents.mainFrame };
      await ipcMain.invoke('ws:titlebar:report', nativeEvent, false);
      assert.deepEqual(window.children, views);
      await ipcMain.invoke('ws:titlebar:report', nativeEvent, true);
      assert.deepEqual(window.children, []);
      window.webContents.emit('did-finish-load');
      assert.equal(overlay.height, 54, 'applyZoom syncs the native overlay');
      ipcMain.deliver('ws:titlebar:theme', nativeEvent, 'dark');
      assert.equal(overlay.color, '#111216');
    } else if (platform === 'linux') {
      assert.equal(window.options.frame, false);
      assert.equal(window.options.titleBarStyle, undefined);
      assert.equal(views.length, 1, 'Linux constructs only the detached fallback strip');
      assert.deepEqual(window.children, []);
      const nativeEvent = { sender: window.webContents, senderFrame: window.webContents.mainFrame };
      await ipcMain.invoke('ws:titlebar:report', nativeEvent, false);
      assert.deepEqual(window.children, views, 'Linux legacy document attaches fallback strip');
      const report = await ipcMain.invoke('ws:titlebar:report', nativeEvent, true);
      assert.equal(report.platform, 'linux');
      assert.equal(report.inset, 138, 'Linux caption inset stays unscaled under 1.5x zoom');
      assert.deepEqual(window.children, [], 'Linux unified document detaches fallback strip');
      assert.equal(await ipcMain.invoke('ws:titlebar:command', nativeEvent, 'toggle-maximize'), true);
      assert.equal(window.calls.at(-1)[0], 'maximize');
    } else assert.equal(views.length, 0);
    const answer = ipcMain.sendSync(DASHBOARD.INIT, event);
    assert.equal(answer.caps.features.includes('tray.v1'), trayPresent);
    assert.equal(answer.caps.features.includes('speech.v1'), false);
    let reloads = 0;
    window.webContents.reloadIgnoringCache = () => { reloads++; };
    const current = window.webContents.getURL();
    hooks.menuAction(MENU.RETRY);
    await hooks.waitForConnection();
    assert.equal(reloads, 1, 'explicit Retry reloads the attached dashboard');
    assert.equal(window.webContents.getURL(), current);
    await hooks.recover();
    assert.equal(reloads, 1, 'automatic recovery preserves the dashboard document');
    let prevented = false;
    window.emit('close', { preventDefault() { prevented = true; } });
    assert.equal(prevented, true);
    assert.equal(window.calls.at(-1)[0], trayPresent ? 'hide' : 'minimize');
    app.emit('will-quit');
  }
});

test('titlebar capability is enabled on Windows and Linux and native menu bar is hidden', () => {
  for (const platform of ['win32', 'linux', 'darwin']) {
    const caps = policy.buildCaps({ platform, shellVersion: '1', apiVersion: 1 });
    assert.equal(caps.platform, platform);
    assert.equal(caps.features.includes('titlebar.v1'), platform === 'win32' || platform === 'linux');
  }
  assert.equal(policy.windowOptions({ main: true, platform: 'win32', ownTitleStrip: true }).autoHideMenuBar, false);
  assert.equal(policy.windowOptions({ main: true, platform: 'linux', ownTitleStrip: true }).autoHideMenuBar, false);
  assert.equal(policy.windowOptions({ main: true, platform: 'linux', ownTitleStrip: true }).frame, false);
});

test('local fonts checks stay pinned to the dashboard origin', () => {
  assert.equal(policy.permissionCheckAllowed({ permission: 'local-fonts', requestingOrigin: PIN, pin: PIN }), true);
  assert.equal(policy.permissionCheckAllowed({ permission: 'local-fonts', requestingOrigin: 'https://example.com', pin: PIN }), false);
  assert.equal(policy.permissionCheckAllowed({ permission: 'unknown', requestingOrigin: PIN, pin: PIN }), false);
});

test('external browser failures log neither the URL nor quoted shell errors', async ctx => {
  const address = 'https://example.org/?q="synthetic-private"';
  const privateError = 'private shell error "quoted"';
  const s = await startApp(ctx, { openExternal: () => Promise.reject(new Error(privateError)) });

  s.cardOptions.openExternal(address);
  await s.waitForLog(message => message === 'Could not open external link');

  const failure = s.logs.at(-1);
  assert.equal(failure, 'Could not open external link');
  assert.equal(s.logs.filter(message => message === failure).length, 1);
  assert.doesNotMatch(failure, /synthetic-private|private shell error|quoted/);
});

test('audio duck teardown restores unconditionally at every main-process lifecycle boundary', async (ctx) => {
  const { DASHBOARD } = require('../electron/ipc-channels.cjs');
  const boundaries = [
    ['navigation', s => s.windows[0].webContents.emit('did-start-navigation', { isMainFrame: true, isSameDocument: false })],
    ['minimized', s => s.windows[0].emit('minimize')],
    ['tray', s => s.windows[0].emit('close', { preventDefault() {} })],
    ['closed', s => s.windows[0].emit('closed')],
    ['render-process-gone', s => s.windows[0].webContents.emit('render-process-gone', {}, { reason: 'crashed' })],
    ['suspend', s => s.powerMonitor.emit('suspend')],
    ['shutdown', s => s.app.emit('will-quit')],
  ];
  for (const platform of ['darwin', 'win32']) for (const [reason, trigger] of boundaries) {
    const calls = [];
    const audioDuck = {
      duck: () => 42, restore: (...args) => { calls.push(['restore', ...args]); return true; },
      shutdown: () => calls.push(['shutdown']),
    };
    const powerMonitor = new (require('node:events').EventEmitter)();
    const s = await startApp(ctx, { platform, audioDuck, powerMonitor, nativeBridges: true });
    try {
      const event = senderEvent(s.windows[0].webContents);
      const caps = s.ipcMain.sendSync(DASHBOARD.INIT, event).caps;
      assert.equal(caps.features.includes('audio-duck.v1'), true);
      assert.equal(caps.features.includes('speech.v1'), false);
      assert.equal(s.bridgeOptions.audioDuck, audioDuck);
      assert.deepEqual(s.loadCalls.map(([kind]) => kind), ['speech', 'audioDuck']);
      assert.equal(powerMonitor.listenerCount('suspend'), 1);
      assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.AUDIO_DUCK, event, { op: 'duck', percent: 15 }), { ok: true, token: 1 });
      assert.equal(s.clock.pending, 2);
      s.windows[0].webContents.emit('did-start-navigation', { isMainFrame: false, isSameDocument: false });
      s.windows[0].webContents.emit('did-start-navigation', { isMainFrame: true, isSameDocument: true });
      assert.deepEqual(calls, [], 'iframe and same-document navigation keep the recording lease');
      trigger(s);
      assert.deepEqual(s.restoreReasons, [reason], platform + ': ' + reason);
      assert.deepEqual(calls[0], ['restore', 42], reason + ' restores the native lease');
      assert.equal(s.clock.pending, 0, reason + ' must cancel both watchdogs');
      s.clock.advance(300000);
      if (reason !== 'shutdown') {
        assert.deepEqual(await s.ipcMain.invoke(DASHBOARD.AUDIO_DUCK, event, { op: 'heartbeat', token: 42 }),
          { ok: false, error: reason === 'closed' ? 'unauthorized' : 'stale_token' });
      } else {
        assert.deepEqual(calls, [['restore', 42], ['shutdown']], 'shutdown restores before native shutdown and bridge disposal');
      }
    } finally { s.hooks.finalize(); }
    assert.equal(powerMonitor.listenerCount('suspend'), 0);
    const count = calls.length;
    powerMonitor.emit('suspend');
    s.app.emit('will-quit');
    s.hooks.finalize();
    assert.equal(calls.length, count, 'finalize is idempotent and removes the suspend subscription');
  }
});

test('audio duck lifecycle fallback survives missing bridges and throwing native cleanup', async (ctx) => {
  const calls = [];
  const s = await startApp(ctx, { audioDuck: {
    duck: () => 1,
    restore(...args) { calls.push(['restore', ...args]); throw new Error('device gone'); },
    shutdown() { calls.push(['shutdown']); throw new Error('addon gone'); },
  } });
  assert.doesNotThrow(() => s.powerMonitor.emit('suspend'));
  assert.doesNotThrow(() => s.hooks.finalize());
  assert.deepEqual(calls, [['restore'], ['restore'], ['shutdown']]);
  assert.equal(s.powerMonitor.listenerCount('suspend'), 0);
});


test('audio duck frame policy admits tracked secondary top frames at the pin only', () => {
  const base = { isMainWindow: false, isSecondaryWindow: true, isMainFrame: true, frameUrl: `${PIN}/s/x`, pin: PIN };
  assert.equal(policy.isAudioDuckFrame(base), true);
  for (const change of [{ isSecondaryWindow: false }, { isMainFrame: false }, { pin: null }, { frameUrl: 'https://evil.test/' }, { frameUrl: `${PIN.replace('39417', '39418')}/s/x` }]) {
    assert.equal(policy.isAudioDuckFrame({ ...base, ...change }), false);
  }
  const caps = policy.buildCaps({ shellVersion: '1', apiVersion: 1, audioDuck: true });
  assert.deepEqual(policy.initAnswer({ ...base, caps }), { origin: PIN, secondary: true, meetingRecording: true, audioDuck: true, caps: { ...caps, features: ['capture.v1', 'capture.rect.v1', 'audio-duck.v1', 'meeting-recording.v1'] } });
});


test('reload menu routes once to the focused document and reconnects local main pages', async (ctx) => {
  for (const platform of ['darwin', 'win32', 'linux']) {
    const t = await startApp(ctx, { platform });
    const main = t.windows[0];
    const secondary = new t.Window({});
    const calls = [];
    const card = { isDestroyed: () => false };
    for (const [name, wc] of [['main', main.webContents], ['secondary', secondary.webContents], ['card', card]]) {
      wc.reload = () => calls.push(name + ':reload');
      wc.reloadIgnoringCache = () => calls.push(name + ':force');
    }
    t.hooks.setConnect((...args) => calls.push(JSON.stringify(args)));
    for (const [id, suffix] of [[MENU.RELOAD, 'reload'], [MENU.FORCE_RELOAD, 'force']]) {
      const click = t.appMenu.find(m => m.label === 'View').submenu.find(i => i.id === id).click;
      for (const [name, window, focusedCard] of [['main', main, null], ['secondary', secondary, card], ['card', main, card]]) {
        t.hooks.state.main.cards.focused = focusedCard;
        calls.length = 0;
        const asked = t.draftReadyCalls.length;
        click({}, window);
        // Secondary windows and focused cards reload directly; the healthy
        // main dashboard asks for its drafts first (ready here).
        assert.deepEqual(calls, name === 'main' ? [] : [name + ':' + suffix], platform);
        await tick();
        assert.deepEqual(calls, [name + ':' + suffix], platform);
        assert.equal(t.draftReadyCalls.length - asked, name === 'main' ? 1 : 0, `${platform} ${name}`);
      }
      t.hooks.state.main.cards.focused = null;
      main.webContents.navigate('file:///offline.html');
      calls.length = 0;
      const asked = t.draftReadyCalls.length;
      click({}, main);
      await tick();
      assert.deepEqual(calls, ['["connect",{"reload":true}]']);
      assert.equal(t.draftReadyCalls.length, asked, 'a local page retries without a draft query');
      main.webContents.navigate(PIN + '/s/current');
    }
    card.isDestroyed = () => true;
    t.hooks.state.main.cards.focused = card;
    calls.length = 0;
    t.hooks.menuAction(MENU.RELOAD, main);
    await tick();
    assert.deepEqual(calls, []);
    assert.equal(t.syncDialogCalls.length + t.dialogCalls.length, 0, platform);
    t.app.emit('will-quit');
  }
});

// 261216: the healthy main-dashboard guard path and will-prevent-unload.
const RELOADS = [[MENU.RELOAD, 'normal', 'reload'], [MENU.FORCE_RELOAD, 'force', 'force-reload']];

test('healthy main Reload/Force Reload with saved drafts reloads without a dialog', async (ctx) => {
  for (const [id, kind] of RELOADS) {
    const s = await startApp(ctx);
    s.hooks.menuAction(id, s.main);
    await tick();
    assert.deepEqual(s.main.reloads, [kind]);
    assert.deepEqual(s.draftReadyCalls.map((options) => options.requester), ['page']);
    assert.equal(s.dialogCalls.length, 0);
    assert.deepEqual(s.releaseDraftsCalls, []);
    // Not marked: a late veto from the page still asks.
    s.respondDialogSync(() => 1);
    assert.equal(unload(s.contents), true);
    assert.equal(s.syncDialogCalls.length, 1);
  }
});

test('healthy main Reload/Force Reload with unsaved drafts asks once; Leave reloads and the page veto proceeds silently', async (ctx) => {
  for (const platform of ['darwin', 'win32']) {
    for (const [id, kind, action] of RELOADS) {
      const s = await startApp(ctx, { platform, dialogResponder: async () => ({ response: 1 }) });
      s.answerDrafts(async () => false);
      s.hooks.menuAction(id, s.main);
      await tick();
      assert.equal(leaveDialogs(s).length, 1, `${platform} ${action}`);
      const [parent, options] = leaveDialogs(s)[0];
      assert.equal(parent, s.main, 'parented to the main window');
      assert.deepEqual([...options.buttons], ['Stay', 'Leave']);
      assert.equal(options.cancelId, 0);
      assert.deepEqual(s.main.reloads, [kind]);
      assert.deepEqual(s.releaseDraftsCalls, []);
      // The leave mark: the page's own beforeunload veto proceeds once.
      assert.equal(unload(s.contents), true);
      assert.equal(s.syncDialogCalls.length, 0, 'no second dialog');
      // Consumed: a later veto asks again (Stay by default).
      assert.equal(unload(s.contents), false);
      assert.equal(s.syncDialogCalls.length, 1);
      assert.deepEqual(s.releasedDocuments, [s.contents]);
    }
  }
});

test('the leave mark is dropped when the reload commits without a veto', async (ctx) => {
  const s = await startApp(ctx, { dialogResponder: async () => ({ response: 1 }) });
  s.answerDrafts(async () => false);
  s.hooks.menuAction(MENU.RELOAD, s.main);
  await tick();
  assert.deepEqual(s.main.reloads, ['normal']);
  s.contents.emit('did-start-navigation', { isMainFrame: true, isSameDocument: false, url: PIN + '/' });
  assert.equal(unload(s.contents), false, 'a later veto is not pre-approved');
  assert.equal(s.syncDialogCalls.length, 1);
});

test('Stay keeps the page: no reload, drafts released, one log line', async (ctx) => {
  for (const [id, , action] of RELOADS) {
    const s = await startApp(ctx);
    s.answerDrafts(async () => false);
    s.hooks.menuAction(id, s.main);
    await tick();
    assert.equal(leaveDialogs(s).length, 1);
    assert.deepEqual(s.main.reloads, []);
    assert.deepEqual(s.releaseDraftsCalls.map((options) => options.requester), ['page'], 'not left inert');
    const lines = s.logs.filter((line) => line.includes(`${action} cancelled`));
    assert.equal(lines.length, 1, s.logs.join('\n'));
    assert.match(lines[0], /stay/);
    // Not marked by the cancelled attempt.
    assert.equal(unload(s.contents), false);
    assert.equal(s.syncDialogCalls.length, 1);
  }
});

test('a failing or throwing draft check asks instead of reloading silently', async (ctx) => {
  for (const failure of [async () => { throw new Error('timeout'); }, () => { throw new Error('sync'); }]) {
    const s = await startApp(ctx);
    s.answerDrafts(failure);
    s.hooks.menuAction(MENU.FORCE_RELOAD, s.main);
    await tick();
    assert.equal(leaveDialogs(s).length, 1);
    assert.deepEqual(s.main.reloads, []);
    assert.equal(s.releaseDraftsCalls.length, 1);
    assert.ok(s.logs.some((line) => /draft check failed/.test(line)), s.logs.join('\n'));
  }
  const dialogFails = await startApp(ctx, { dialogResponder: async () => { throw new Error('no display'); } });
  dialogFails.answerDrafts(async () => false);
  dialogFails.hooks.menuAction(MENU.RELOAD, dialogFails.main);
  await tick();
  assert.deepEqual(dialogFails.main.reloads, [], 'a dialog failure is Stay');
  assert.equal(dialogFails.releaseDraftsCalls.length, 1);
});

test('a second reload while the draft check is pending is dropped with one log line', async (ctx) => {
  const s = await startApp(ctx);
  let release;
  s.answerDrafts(() => new Promise((resolve) => { release = resolve; }));
  s.hooks.menuAction(MENU.RELOAD, s.main);
  s.hooks.menuAction(MENU.FORCE_RELOAD, s.main);
  assert.equal(s.draftReadyCalls.length, 1);
  assert.equal(s.logs.filter((line) => /ignored: a draft check is already pending/.test(line)).length, 1);
  release(true);
  await tick();
  assert.deepEqual(s.main.reloads, ['normal']);
  // The flag is cleared: the next request asks again.
  s.answerDrafts(async () => true);
  s.hooks.menuAction(MENU.RELOAD, s.main);
  await tick();
  assert.equal(s.draftReadyCalls.length, 2);
  assert.deepEqual(s.main.reloads, ['normal', 'normal']);
});

test('a page that is gone or turned unhealthy meanwhile is abandoned or handed to recovery without a dialog', async (ctx) => {
  const gone = await startApp(ctx);
  let release;
  gone.answerDrafts(() => new Promise((resolve) => { release = resolve; }));
  gone.hooks.menuAction(MENU.RELOAD, gone.main);
  gone.main.destroy();
  release(false);
  await tick();
  assert.equal(gone.dialogCalls.length, 0);
  assert.deepEqual(gone.main.reloads, []);
  assert.equal(gone.releaseDraftsCalls.length, 1);
  assert.equal(gone.logs.filter((line) => /reload cancelled: the window was replaced/.test(line)).length, 1);

  // Leave answered after the window went away: nothing reloads.
  const late = await startApp(ctx);
  late.answerDrafts(async () => false);
  late.respondDialog(async () => { late.main.destroy(); return { response: 1 }; });
  late.hooks.menuAction(MENU.FORCE_RELOAD, late.main);
  await tick();
  assert.deepEqual(late.main.reloads, []);
  assert.equal(late.releaseDraftsCalls.length, 1);

  const hung = await startApp(ctx);
  hung.answerDrafts(() => new Promise((resolve) => { release = resolve; }));
  hung.hooks.menuAction(MENU.RELOAD, hung.main);
  hung.main.emit('unresponsive');
  release(false);
  await tick();
  assert.equal(hung.dialogCalls.length, 0, 'unhealthy recovery never asks');
  assert.equal(hung.main.kills, 1);
  assert.equal(hung.draftReadyCalls.length, 1);
  assert.equal(hung.releaseDraftsCalls.length, 1);
  assert.equal(hung.logs.filter((line) => /handed to recovery/.test(line)).length, 1);

  // Hung while the Leave dialog was open: Leave hands the hung page to the
  // unhealthy recovery (kill + fresh renderer), never a reload, never marked.
  const leftHung = await startApp(ctx);
  leftHung.answerDrafts(async () => false);
  leftHung.respondDialog(async () => { leftHung.main.emit('unresponsive'); return { response: 1 }; });
  leftHung.hooks.menuAction(MENU.RELOAD, leftHung.main);
  await tick();
  assert.equal(leaveDialogs(leftHung).length, 1);
  assert.equal(leftHung.main.kills, 1);
  assert.deepEqual(leftHung.main.reloads, []);
  assert.equal(leftHung.releaseDraftsCalls.length, 1);
  assert.equal(leftHung.logs.filter((line) => /handed to recovery/.test(line)).length, 1, leftHung.logs.join('\n'));
  leftHung.respondDialogSync(() => 0);
  assert.equal(unload(leftHung.contents), false, 'not marked: a later veto asks');
  assert.equal(leftHung.syncDialogCalls.length, 1);
});

test('a throwing reload after Leave clears the mark, releases the page and logs', async (ctx) => {
  const s = await startApp(ctx, { dialogResponder: async () => ({ response: 1 }) });
  s.answerDrafts(async () => false);
  s.contents.reload = () => { throw new Error('reload refused'); };
  s.hooks.menuAction(MENU.RELOAD, s.main);
  await tick();
  assert.equal(s.logs.filter((line) => /Healthy reload failed: reload refused/.test(line)).length, 1);
  assert.equal(s.releaseDraftsCalls.length, 1);
  assert.equal(unload(s.contents), false, 'the mark was cleared');
  assert.equal(s.syncDialogCalls.length, 1);
});

test('secondary windows and focused cards reload directly and rely on will-prevent-unload alone', async (ctx) => {
  const s = await startApp(ctx);
  s.main.openHandler({ url: PIN + '/s/a' });
  const secondary = s.windows[1];
  s.hooks.menuAction(MENU.RELOAD, secondary);
  s.hooks.menuAction(MENU.FORCE_RELOAD, secondary);
  assert.deepEqual(secondary.reloads, ['normal', 'force']);
  assert.deepEqual(s.draftReadyCalls, []);
  // The page vetoes: the native dialog asks, parented to its own window.
  s.respondDialogSync(() => 1);
  assert.equal(unload(secondary.webContents), true);
  assert.equal(s.syncDialogCalls.at(-1)[0], secondary);
  assert.equal(s.syncDialogCalls.at(-1)[1].title, LEAVE_TITLE);
  s.respondDialogSync(() => 0);
  assert.equal(unload(secondary.webContents), false, 'Stay keeps the window');
  assert.deepEqual(s.releasedDocuments, [secondary.webContents]);
  assert.ok(s.logs.some((line) => /Leave guard \(secondary\): the page stays/.test(line)), s.logs.join('\n'));

  // A card page gets the guard through the cards hook.
  const card = new FakeWebContents(PIN + '/');
  card.reload = () => card.sent.push(['reload']);
  card.reloadIgnoringCache = () => card.sent.push(['force']);
  s.cardOptions.attachLeaveGuard(card);
  s.hooks.state.main.cards.focused = card;
  s.hooks.menuAction(MENU.RELOAD, s.main);
  assert.deepEqual(card.sent, [['reload']]);
  assert.deepEqual(s.draftReadyCalls, []);
  const before = s.syncDialogCalls.length;
  assert.equal(unload(card), false);
  assert.equal(s.syncDialogCalls.length, before + 1);
  assert.equal(s.syncDialogCalls.at(-1)[0], s.main, 'a card dialog is parented to the main window');
  assert.ok(s.logs.some((line) => /Leave guard \(card\)/.test(line)));

  // The main dashboard's own contents carry the guard as well.
  s.respondDialogSync(() => 1);
  assert.equal(unload(s.contents), true);
  assert.equal(s.syncDialogCalls.at(-1)[0], s.main);
});

test('folder drop capability is available across platforms', () => {
  for (const platform of ['darwin', 'linux', 'win32']) {
    for (const feature of ['folder-drop.v1', 'folder-picker.v1', 'webcard-subframe.v1']) {
      assert.ok(policy.buildCaps({ platform, shellVersion: '1', apiVersion: 1 }).features.includes(feature));
    }
  }
});

test('webcard IPC trusts the actual dashboard main frame and verifies before subframe navigation', async ctx => {
  const s = await startApp(ctx);
  const { contents, runtime, ipcMain } = s;
  contents.navigate(PIN + '/');
  const pair = { id: '0123456789abcdef01234567', origin: 'http://0123456789abcdef01234567.localhost:41001' };
  const event = senderEvent(contents);
  let calls = 0;
  runtime.lookupWebcard = async (value, proof) => {
    calls++;
    assert.deepEqual(value, pair);
    assert.equal(proof, runtime.webcardProof);
    return true;
  };
  const blocked = (name, url, main = false) => {
    let prevented = false;
    contents.emit(name, { url, isMainFrame: main, preventDefault() { prevented = true; } });
    return prevented;
  };
  assert.equal(blocked('will-frame-navigate', pair.origin + '/'), true);
  const foreign = new FakeWebContents(PIN + '/');
  foreign.mainFrame.origin = PIN;
  for (const bad of [senderEvent(foreign), { ...event, senderFrame: { ...contents.mainFrame } },
    { ...event, senderFrame: { url: PIN + '/', origin: PIN, parent: contents.mainFrame } }]) {
    for (const channel of [CHANNEL.WEBCARD_ADMIT, CHANNEL.WEBCARD_REVOKE]) {
      assert.equal(await ipcMain.invoke(channel, bad, pair), false);
    }
    assert.deepEqual(await ipcMain.invoke(CHANNEL.FOLDER_PICK, bad), { canceled: true });
  }
  assert.equal(calls, 0);
  assert.equal(await ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, pair), true);
  assert.equal(blocked('will-frame-navigate', pair.origin + '/page'), false);
  assert.equal(blocked('will-redirect', pair.origin + '/page'), false);
  assert.equal(blocked('will-redirect', pair.origin + '/page', true), true);
  assert.equal(blocked('will-frame-navigate', 'http://localhost:41002/'), true);
  assert.equal(await ipcMain.invoke(CHANNEL.WEBCARD_REVOKE, event, pair), false, 'a still-active shared pair stays admitted');
  assert.equal(blocked('will-frame-navigate', pair.origin + '/page'), false);
  runtime.lookupWebcard = async () => false;
  assert.equal(await ipcMain.invoke(CHANNEL.WEBCARD_REVOKE, event, pair), true);
  assert.equal(blocked('will-frame-navigate', pair.origin + '/page'), true);
});

test('folder picker returns only the chosen directory and rechecks the sender after the dialog', async ctx => {
  const s = await startApp(ctx);
  s.contents.navigate(PIN + '/');
  const event = senderEvent(s.contents);
  s.respondDialog(async (window, options) => {
    assert.equal(window, s.main);
    assert.deepEqual(options.properties, ['openDirectory']);
    return { canceled: false, filePaths: ['/fixture/site', '/fixture/ignored'] };
  });
  assert.deepEqual(await s.ipcMain.invoke(CHANNEL.FOLDER_PICK, event), { canceled: false, path: '/fixture/site' });
  s.respondDialog(async () => {
    s.contents.navigate('http://localhost:41002/');
    return { canceled: false, filePaths: ['/fixture/site'] };
  });
  assert.deepEqual(await s.ipcMain.invoke(CHANNEL.FOLDER_PICK, event), { canceled: true });
});

test('webcard pin proof is private to the actual daemon and rejects a superseded lookup', async () => {
  const { RuntimeManager } = require('../electron/runtime-manager.cjs');
  const runtime = new RuntimeManager({ env: {}, paths: {} });
  const pair = { id: '0123456789abcdef01234567', origin: 'http://localhost:41001' };
  let finish;
  const daemon = {
    url: PIN + '/', origin: PIN, endpoint: { port: 39417, token: 'isolated-fixture-only' },
    authJson(route, body) {
      assert.equal(route, '/internal/webcard/lookup');
      assert.deepEqual(body, pair);
      return new Promise(resolve => { finish = resolve; });
    },
  };
  const pin = { daemon, url: daemon.url, origin: PIN, version: 'fixture', source: 'fixture' };
  runtime._pinned = pin;
  const proof = runtime.webcardPin(PIN);
  assert.ok(proof);
  assert.equal(runtime.webcardPin('http://localhost:39417'), null);
  assert.deepEqual(Object.keys(runtime.pinned()).sort(), ['origin', 'source', 'url', 'version']);
  const answer = runtime.lookupWebcard(pair, proof);
  runtime._pinned = { ...pin };
  finish({ active: true });
  assert.equal(await answer, null);
  assert.notEqual(runtime.webcardPin(PIN), proof, 'same-origin replacement invalidates proof');
  runtime._pinned = { ...pin, origin: 'http://localhost:39417' };
  assert.equal(runtime.webcardPin('http://localhost:39417'), null);
});

test('capture sender shares the tracked top-frame gate without widening other bridges', async (ctx) => {
  const s = await startApp(ctx, { nativeBridges: true });
  const main = s.windows[0];
  main.webContents.navigate(PIN + '/');
  main.openHandler({ url: PIN + '/s/secondary' });
  const secondary = s.windows[1];
  const gate = s.bridgeOptions;
  for (const win of [main, secondary]) {
    win.webContents.navigate(PIN + '/s/x');
    const event = senderEvent(win.webContents);
    assert.equal(gate.isCaptureSender(event), true);
    assert.equal(gate.isAudioDuckSender(event), true);
    assert.equal(gate.isDashboardSender(event), win === main);
    assert.equal(gate.isCaptureSender({ ...event, senderFrame: { url: PIN + '/', parent: null } }), false);
    assert.equal(gate.isCaptureSender({ ...event, senderFrame: { url: PIN + '/', parent: event.senderFrame } }), false);
    win.webContents.navigate('https://evil.test/');
    assert.equal(gate.isCaptureSender(senderEvent(win.webContents)), false);
    win.webContents.navigate(PIN + '/');
  }
  assert.equal(gate.isCaptureSender(senderEvent(new FakeWebContents(PIN + '/'))), false);
  secondary.destroyed = true;
  assert.equal(gate.isCaptureSender(senderEvent(secondary.webContents)), false);
  main.webContents.destroyed = true;
  assert.equal(gate.isCaptureSender(senderEvent(main.webContents)), false);
  s.hooks.finalize();
});

function incidents(logs, event) {
  return logs.filter(line => line.startsWith('{')).map(line => JSON.parse(line)).filter(row => row.event === event);
}

test('breadcrumb IPC accepts only the current pinned main frame and both matching document URLs', async ctx => {
  const s = await startApp(ctx);
  const { contents, runtime } = s;
  const frame = contents.mainFrame;
  const other = 'http://127.0.0.1:39418';
  const pin = runtime.pin;
  s.main.openHandler({ url: PIN + '/s/demo' });
  const reject = (event = senderEvent(contents)) => sendBreadcrumb(s, 1, { event, fatal: true });
  reject(senderEvent(s.windows[1].webContents));
  reject(senderEvent(contents, null));
  reject(senderEvent(contents, { ...frame }));
  reject(senderEvent(contents, { ...frame, parent: frame }));
  frame.detached = true;
  reject();
  frame.detached = false;
  frame.origin = other;
  reject();
  frame.origin = PIN;
  frame.url = other + '/';
  reject();
  frame.url = PIN + '/';
  contents.url = other + '/';
  reject();
  for (const route of ['/?login=x', '/s/demo?frame=1', '/s/demo/fs/view']) {
    contents.navigate(PIN + route);
    reject();
  }
  contents.navigate(PIN + '/');
  runtime.pin = null;
  reject();
  runtime.pin = { origin: other, url: other + '/' };
  reject();
  runtime.pin = pin;
  sendBreadcrumb(s, 1, { message: {}, fatal: true });
  assert.deepEqual(await crashFiles(s), []);
  sendBreadcrumb(s, 1, { fatal: true, message: 'Bearer privateValue' });
  const rows = await crashFiles(s);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].event, 'fatal');
  assert.equal(rows[0].entries.length, 1);
  assert.equal(rows[0].entries[0].seq, 1);
  assert.doesNotMatch(JSON.stringify(rows), /privateValue/);
});

test('only a committed replacement resets breadcrumb history and admits sequence one again', async ctx => {
  const s = await startApp(ctx);
  const url = s.contents.getURL();
  sendBreadcrumb(s, 1);
  s.contents.emit('did-start-navigation', { isMainFrame: true, url });
  s.contents.emit('did-navigate-in-page', {}, url, true);
  sendBreadcrumb(s, 1, { message: 'replay', fatal: true });
  assert.deepEqual(await crashFiles(s), []);
  s.main.emit('unresponsive');
  assert.deepEqual((await crashFiles(s))[0].entries.map(e => e.message), ['loading']);
  s.contents.emit('did-navigate', {}, url);
  sendBreadcrumb(s, 1, { message: 'replacement', fatal: true });
  const fatal = (await crashFiles(s)).find(row => row.event === 'fatal');
  assert.deepEqual(fatal.entries.map(e => e.message), ['replacement']);
});

test('only the owning view saves each incident with the shared session evidence', async ctx => {
  const s = await startApp(ctx);
  const { app, main, contents } = s;
  sendBreadcrumb(s, 1);
  main.openHandler({ url: PIN + '/s/demo' });
  const secondary = s.windows[1];
  const card = new FakeWebContents('https://user:privateValue@example.test/page?x=privateValue');
  card.id = 33;
  for (const owner of [contents, secondary.webContents, card]) app.emit('render-process-gone', {}, owner, rendererLoss);
  app.emit('child-process-gone', {}, { type: 'GPU', ...rendererLoss });
  main.emit('responsive');
  assert.deepEqual(await crashFiles(s), []);
  secondary.emit('unresponsive');
  secondary.emit('responsive');
  crashWindow(secondary);
  s.cardOptions.onRendererIncident(card, { event: 'render-process-gone', view: 'webcard', id: card.id, ...rendererLoss });
  contents.emit('preload-error', {}, '/preload', new Error('Cookie: sid=privateValue'));
  crashWindow(main);
  const rows = await crashFiles(s);
  assert.deepEqual(rows.map(r => [r.view, r.id, r.event, r.url]).sort(), [
    ['main', contents.id, 'preload-error', PIN + '/'],
    ['main', contents.id, 'render-process-gone', PIN + '/'],
    ['secondary', secondary.webContents.id, 'unresponsive', PIN + '/s/demo'],
    ['secondary', secondary.webContents.id, 'render-process-gone', PIN + '/s/demo'],
    ['webcard', card.id, 'render-process-gone', 'https://example.test/page'],
  ].sort());
  for (const row of rows) {
    assert.equal(row.entries.length, 1);
    assert.equal(row.entries[0].session, 'demo');
    assert.equal(row.entries[0].tab, 'terminal');
  }
  assert.doesNotMatch(JSON.stringify([rows, s.logs]), /privateValue/);
});

function holdRecovery(s) {
  let resolve, reject, calls = 0;
  const held = new Promise((yes, no) => { resolve = yes; reject = no; });
  s.runtime.recover = () => { calls++; return held; };
  const done = s.hooks.recover();
  assert.equal(calls, 1);
  return { resolve, reject, done, calls: () => calls };
}

test('startup configures local Crashpad before ready and logs process boundaries once', async ctx => {
  const { root, startup, logs, app, mainProcess, exits } = await startApp(ctx);
  const { scrubText } = require('../electron/crash-diagnostics.cjs');
  assert.deepEqual(startup, [{
    options: { uploadToServer: false, compress: false }, directory: path.join(root, 'Crashpad'), exists: true,
  }, 'ready']);
  assert.deepEqual(incidents(logs, 'starting'), [{
    event: 'starting', version: '1.0.0', electron: '41.0.1', chromium: '146.0.0',
    userData: scrubText(root), logs: scrubText(path.join(root, 'logs')),
  }]);
  app.emit('child-process-gone', {}, { type: 'GPU', name: 'gpu child', serviceName: 'com.gpu', ...rendererLoss });
  assert.deepEqual(incidents(logs, 'child-process-gone'), [{
    event: 'child-process-gone', processType: 'GPU', type: 'GPU', serviceName: 'com.gpu', name: 'gpu child', ...rendererLoss,
  }]);
  mainProcess.emit('unhandledRejection', new Error('network https://user:privateValue@test.invalid/?token=privateValue'));
  assert.match(incidents(logs, 'unhandledRejection')[0].message, /network/);
  assert.deepEqual(exits, []);
  mainProcess.emit('uncaughtException', new Error('Authorization: Bearer privateValue'));
  assert.equal(incidents(logs, 'uncaughtException')[0].processType, 'main');
  assert.doesNotMatch(logs.join('\n'), /privateValue/);
  assert.deepEqual(exits, [1]);
  app.emit('will-quit');
  for (const event of ['child-process-gone', 'render-process-gone']) assert.equal(app.listenerCount(event), 0);
  for (const event of ['uncaughtException', 'unhandledRejection']) assert.equal(mainProcess.listenerCount(event), 0);
});

test('a healthy pin bypasses exhausted daemon recovery and counts only window losses in a sliding minute', async ctx => {
  const { main, app, runtime, contents, clock, logs, root, pages, ipcMain, ring } = await startApp(ctx);
  let attempts = 0;
  runtime.recover = async () => { attempts++; throw new Error('recovery budget exhausted'); };
  contents.navigate(PIN + '/s/draft');
  fs.writeFileSync(path.join(root, 'Crashpad', 'last.dmp'), '');
  for (const elapsed of [0, 40_000, 20_001]) {
    clock.advance(elapsed);
    app.emit('render-process-gone', {}, contents, rendererLoss);
    crashWindow(main);
  }
  assert.deepEqual(main.reloads, ['force', 'force', 'force'], 'first crash aged out before the third');
  assert.equal(contents.getURL(), PIN + '/s/draft');
  assert.equal(attempts, 0);
  assert.equal(pages.failure(), null);
  const records = incidents(logs, 'render-process-gone');
  assert.equal(records.filter(row => !row.view && row.id === contents.id).length, 3);
  assert.equal(records.filter(row => row.view === 'main' && row.reason === 'crashed' && row.exitCode === -9).length, 3);
  clock.advance(39_999);
  crashWindow(main, { reason: 'oom', exitCode: 137 });
  assert.equal(main.loaded.length, 3);
  assert.ok(isConnectUrl(contents.getURL()));
  assert.deepEqual(ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(contents)), { update: null, locale: 'en', strings: splashStrings('en') });
  contents.emit('did-finish-load');
  await ring.whenIdle();
  assert.deepEqual(contents.sentOn(LOCAL_CHANNELS.RECOVERY).at(-1), {
    kind: 'renderer-crash-loop', reason: 'oom', exitCode: 137, latestDump: 'last.dmp',
    crashDumpsPath: require('../electron/crash-diagnostics.cjs').scrubText(path.join(root, 'Crashpad')),
  });
  assert.equal(attempts, 0);
  assert.equal(main.reloads.length, 3);
});

test('pin loss spends a recovery attempt and overlapping renderer losses force just one attach', async ctx => {
  const s = await startApp(ctx);
  const pin = s.runtime.pin;
  s.runtime.pin = null;
  let calls = 0, release;
  s.runtime.recover = () => { calls++; return new Promise(resolve => { release = resolve; }); };
  crashWindow(s.main);
  assert.equal(calls, 1);
  crashWindow(s.main);
  s.runtime.emit('lost', 'watch');
  assert.deepEqual(s.main.reloads, []);
  s.runtime.pin = pin;
  release({ ...pin, keepDocument: true });
  await s.hooks.waitForConnection();
  assert.equal(calls, 1);
  assert.deepEqual(s.main.reloads, ['force']);
  s.runtime.recover = async () => ({ ...pin, keepDocument: true });
  await s.hooks.recover();
  assert.deepEqual(s.main.reloads, ['force'], 'the next healthy reconnect keeps drafts');
  assert.equal(s.main.loaded.length, 2);
});

test('a renderer crash upgrades an existing healthy reconnect to a forced reload', async ctx => {
  const s = await startApp(ctx);
  const pending = holdRecovery(s);
  crashWindow(s.main);
  assert.deepEqual(s.main.reloads, []);
  pending.resolve({ ...s.runtime.pin, keepDocument: true });
  await pending.done;
  assert.equal(pending.calls(), 1);
  assert.deepEqual(s.main.reloads, ['force']);
});

test('escalation fences late success, failure, daemon watch and reload until Retry', async ctx => {
  for (const fail of [false, true]) {
    const s = await startApp(ctx);
    const pending = holdRecovery(s);
    for (let i = 0; i < 3; i++) crashWindow(s.main);
    const payload = s.pages.failure();
    assert.equal(payload.kind, 'renderer-crash-loop');
    const moved = { origin: 'http://127.0.0.1:39418', url: 'http://127.0.0.1:39418/' };
    if (fail) pending.reject(new Error('late failure'));
    else pending.resolve(moved);
    await pending.done;
    s.runtime.pin = null;
    s.runtime.emit('lost', 'watch');
    s.runtime.emit('connected', moved);
    s.runtime.emit('startup-progress', { stage: 'starting' });
    crashWindow(s.main);
    s.contents.emit('did-finish-load');
    assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.RECOVERY).at(-1), payload);
    assert.deepEqual(s.contents.sentOn(LOCAL_CHANNELS.STARTUP_PROGRESS), []);
    assert.equal(pending.calls(), 1);
    assert.equal(s.main.loaded.length, 3);
    assert.ok(isConnectUrl(s.contents.getURL()));
    assert.deepEqual(s.main.reloads, []);
  }
});

test('Retry and menu actions revoke the latch before one fresh load and reset the count', async ctx => {
  for (const action of ['page', MENU.RETRY, MENU.RELOAD, MENU.FORCE_RELOAD]) {
    const s = await startApp(ctx);
    const pending = holdRecovery(s);
    for (let i = 0; i < 3; i++) crashWindow(s.main);
    const event = senderEvent(s.contents);
    assert.ok(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, event));
    let connects = 0;
    s.runtime.connect = async () => { connects++; return s.runtime.pin; };
    if (action === 'page') s.ipcMain.deliver(LOCAL_CHANNELS.ACTION, event, 'retry');
    else s.hooks.menuAction(action, s.main);
    assert.equal(s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, event), null, action);
    assert.equal(s.pages.failure(), null);
    assert.equal(connects, 0, 'stale single-flight attempt still active');
    pending.resolve({ origin: 'http://127.0.0.1:1', url: 'http://127.0.0.1:1/' });
    await s.hooks.waitForConnection();
    assert.equal(connects, 1, action);
    assert.deepEqual(s.main.loaded.slice(3), [PIN + '/']);
    crashWindow(s.main);
    assert.deepEqual(s.main.reloads, ['force']);
  }
});

test('departure and disposal revoke the crash exception, including after a return to the local page', async ctx => {
  for (const boundary of ['did-start-navigation', 'did-navigate-in-page', 'closed']) {
    const s = await startApp(ctx);
    for (let i = 0; i < 3; i++) crashWindow(s.main);
    const local = s.contents.getURL();
    const init = () => s.ipcMain.sendSync(LOCAL_CHANNELS.INIT, senderEvent(s.contents));
    assert.ok(init());
    s.contents.emit('did-navigate-in-page', {}, local + '#frame', false);
    assert.ok(init());
    if (boundary === 'closed') s.main.emit('closed');
    else if (boundary === 'did-start-navigation') s.contents.emit(boundary, { isMainFrame: true, url: PIN + '/' });
    else s.contents.emit(boundary, {}, local + '#other', true);
    s.contents.navigate(local);
    assert.equal(init(), null, boundary);
    assert.equal(s.pages.failure(), null);
  }
});

test('quit and close discard pending reloads and reject late renderer events', async ctx => {
  for (const boundary of ['quit', 'close']) {
    const s = await startApp(ctx);
    const pending = holdRecovery(s);
    crashWindow(s.main);
    if (boundary === 'quit') s.app.emit('will-quit');
    else s.main.emit('closed');
    pending.resolve(s.runtime.pin);
    await pending.done;
    crashWindow(s.main);
    assert.equal(s.main.loaded.length, 2);
    assert.deepEqual(s.main.reloads, []);
  }
});

test('secondary failures are isolated, stop on the third crash and allow manual reload until close', async ctx => {
  const { main, windows, app, hooks, logs, runtime } = await startApp(ctx);
  let attempts = 0;
  runtime.recover = async () => { attempts++; return runtime.pin; };
  for (const session of ['a', 'b']) main.openHandler({ url: PIN + '/s/' + session });
  const [, a, b] = windows;
  for (const win of [main, a]) {
    win.emit('unresponsive');
    win.emit('responsive');
    assert.deepEqual(win.reloads, []);
  }
  for (const event of ['unresponsive', 'responsive']) {
    assert.deepEqual(incidents(logs, event).map(row => row.view), ['main', 'secondary']);
  }
  a.webContents.emit('did-fail-load', {}, -102, 'bad network', PIN + '/', true);
  assert.equal(incidents(logs, 'did-fail-load')[0].view, 'secondary');
  const card = { id: 88 };
  for (let i = 0; i < 3; i++) {
    app.emit('render-process-gone', {}, card, rendererLoss);
    app.emit('render-process-gone', {}, a.webContents, rendererLoss);
    crashWindow(a);
  }
  assert.equal(incidents(logs, 'render-process-gone').filter(row => row.view === 'secondary').length, 3);
  assert.deepEqual(a.reloads, ['normal', 'normal']);
  assert.equal(attempts, 0);
  assert.deepEqual(main.reloads, []);
  crashWindow(b);
  assert.deepEqual(b.reloads, ['normal']);
  hooks.menuAction(MENU.RELOAD, a);
  assert.equal(a.reloads.length, 3);
  a.emit('closed');
  assert.equal(hooks.state.secondaries.has(a), false);
  crashWindow(a);
  assert.equal(a.reloads.length, 3);
  main.openHandler({ url: PIN + '/s/a' });
  crashWindow(windows[3]);
  assert.deepEqual(windows[3].reloads, ['normal']);
  crashWindow(main);
  assert.deepEqual(main.reloads, ['force']);
});

test('a rejected cache reload falls back to the current dashboard URL once', async ctx => {
  const s = await startApp(ctx);
  const url = PIN + '/s/current';
  s.contents.navigate(url);
  s.contents.reloadIgnoringCache = () => { throw new Error('renderer is gone'); };
  crashWindow(s.main);
  await s.hooks.recover();
  assert.deepEqual(s.main.loaded.slice(2), [url]);
});

test('a replacement window starts clean while a disposed window still has work in flight', async ctx => {
  const s = await startApp(ctx);
  const pending = holdRecovery(s);
  for (let i = 0; i < 3; i++) crashWindow(s.main);
  s.main.emit('closed');
  s.app.emit('activate');
  const replacement = s.windows[1];
  pending.resolve({ origin: 'http://127.0.0.1:1', url: 'http://127.0.0.1:1/' });
  await s.hooks.waitForConnection();
  assert.deepEqual(replacement.loaded.slice(1), [PIN + '/']);
  assert.equal(s.pages.failure(), null);
  crashWindow(s.main);
  crashWindow(replacement);
  assert.deepEqual(s.main.reloads, []);
  assert.deepEqual(replacement.reloads, ['force']);
});

test('trace native wiring works with legacy dashboard and recovery document and cleans handlers on exit', async t => {
  const { DASHBOARD } = require('../electron/ipc-channels.cjs');
  const { FakeNotification } = require('./e1-fakes.cjs');
  const starts = [], stopped = [];
  const s = await startApp(t, { platform: 'win32', nativeBridges: true,
    contentTracing: {
      async startRecording(config) { starts.push(config); },
      async stopRecording(output) { stopped.push(output); fs.writeFileSync(output, 'trace'); },
    } });
  // An old dashboard need not subscribe to status for the native title to work.
  const event = senderEvent(s.contents);
  const status = () => s.ipcMain.invoke(DASHBOARD.TRACE_STATE, event);
  let resolvePhase;
  // A status event is the causal barrier for asynchronous shortcut/menu toggles.
  const originalSend = s.contents.send.bind(s.contents);
  s.contents.send = (channel, payload) => {
    originalSend(channel, payload);
    if (channel === DASHBOARD.TRACE_CHANGED && resolvePhase && payload.phase === 'recording') resolvePhase();
  };
  const recording = new Promise(r => { resolvePhase = r; });
  s.contents.emit('before-input-event', { preventDefault() {} }, { type: 'keyDown', key: 'F9', control: true });
  await recording;
  assert.equal((await status()).phase, 'recording');
  assert.match(s.main.title, /Perfetto trace recording/);
  assert.ok(FakeNotification.created.some(n => /Perfetto/.test(n.options.title)));
  s.contents.emit('before-input-event', { preventDefault() {} }, { type: 'keyDown', key: 'F9', control: true, isAutoRepeat: true });
  assert.equal(stopped.length, 0);

  let titleBarrier;
  const setTitle = s.main.setTitle.bind(s.main);
  s.main.setTitle = title => { setTitle(title); titleBarrier?.(title); };
  const titleUntil = predicate => new Promise(resolve => { titleBarrier = title => { if (predicate(title)) resolve(); }; });
  const press = contents => {
    contents.emit('before-input-event', { preventDefault() {} }, { type: 'keyDown', key: 'F9', control: true });
    contents.emit('before-input-event', { preventDefault() {} }, { type: 'keyDown', key: 'F9', control: true, isAutoRepeat: true });
    contents.emit('before-input-event', { preventDefault() {} }, { type: 'keyUp', key: 'F9', control: true });
  };
  const stripStopped = titleUntil(title => !title.includes('Perfetto'));
  press(s.views[0].webContents);
  await stripStopped;
  assert.equal(stopped.length, 1);
  assert.equal(s.clipboardTexts.length, 1);
  const card = new FakeWebContents('https://example.test/');
  s.cardOptions.onTraceInput(card);
  const cardStarted = titleUntil(title => title.includes('Perfetto trace recording'));
  press(card); await cardStarted;
  assert.equal(starts.length, 2);
  s.contents.navigate('file:///recovery.html');
  assert.match(s.main.title, /Perfetto trace recording/);
  const beforeExitListeners = s.contents.listenerCount('before-input-event');

  s.hooks.finalize();
  // Finalize synchronously invalidates publication before the discard resolves.
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(starts.length, 2);
  assert.equal(stopped.length, 2);
  assert.equal(s.clipboardTexts.length, 1, 'exit discards the second recording');
  assert.equal(s.contents.listenerCount('before-input-event'), beforeExitListeners - 1);
});

for (const platform of ['darwin', 'win32']) {
  test(`cutover dialog (${platform}): reveal+restore+focus before the modal, default Cancel, dedup per attempt`, async ctx => {
    let s;
    s = await startApp(ctx, { platform, dialogResponder: async () => { s.main.calls.push(['dialog']); return { response: 1 }; } });
    const confirm = s.runtime.options.confirmCutoverStopHolders;
    assert.equal(typeof confirm, 'function');
    assert.equal(typeof s.runtime.options.confirmCutoverForceStop, 'function');
    assert.equal(s.runtime.options.quitNow, undefined, 'the removed silent-quit seam is never wired into the runtime');
    assert.equal(s.runtime.options.cutoverNotice, undefined, 'the removed OK-only notice seam is never wired into the runtime');

    s.main.calls.length = 0;
    s.main.minimize();
    const attempt = {};
    s.hooks.state.connecting = attempt;
    const first = confirm({ target: '0.57.0', prev: '0.56.2' });
    const second = confirm({ target: '0.57.0', prev: '0.56.2' });
    assert.strictEqual(first, second, 'one dialog per connect attempt');
    assert.equal(await first, true, 'the Stop button (index 1) consents');
    assert.deepEqual(s.main.calls.map(([name]) => name), ['minimize', 'show', 'restore', 'focus', 'dialog']);
    assert.equal(s.dialogCalls.length, 1);
    const [parent, dialogOptions] = s.dialogCalls[0];
    assert.equal(parent, s.main);
    assert.deepEqual([...dialogOptions.buttons], ['Cancel', 'Stop Sessions and Upgrade']);
    assert.equal(dialogOptions.defaultId, 0, 'Cancel is the safe default');
    assert.equal(dialogOptions.cancelId, 0);
    assert.equal(dialogOptions.type, 'warning');
    assert.equal(dialogOptions.title, 'Stop running sessions and upgrade?');
    assert.match(dialogOptions.message, /Active sessions from the previous version \(0\.56\.2\) must stop before Werkschaft 0\.57\.0 can start\./);
    assert.match(dialogOptions.message, /Stops running sessions and background jobs, then starts the 0\.57\.0 upgrade\./);
    assert.match(dialogOptions.message, /force-stops its remaining background processes and retries automatically/);
    assert.match(dialogOptions.message, /Keeps your current sessions running\./);
    assert.equal(dialogOptions.message.includes('0.55.x'), false);
    assert.equal(dialogOptions.buttons.some(label => label.includes('&')), false, 'no Win32 mnemonic truncation');

    // A new connect attempt prompts again; Cancel (and any non-Yes answer) declines.
    s.hooks.state.connecting = {};
    s.respondDialog(async () => ({ response: 0 }));
    assert.equal(await confirm(), false);
    s.respondDialog(async () => undefined);
    s.hooks.state.connecting = {};
    assert.equal(await confirm(), false, 'a missing answer declines');
    s.respondDialog(async () => { throw new Error('dialog failed'); });
    s.hooks.state.connecting = {};
    assert.equal(await confirm(), false, 'a dialog error declines');
    assert.equal(s.dialogCalls.length, 4);
  });
}

test('remote-lock rescue dialog uses the shared prompt and safe Cancel default', async ctx => {
  let s;
  s = await startApp(ctx, { dialogResponder: async () => ({ response: 1 }) });
  const prompt = { message: require('../electron/remote-lock-rescue.cjs').buildRescuePromptMessage({
    count: 2, profiles: ['builder-1'],
  }) };
  const allowed = await s.runtime.options.confirmRemoteLockRescue(prompt);
  assert.equal(allowed, true);
  const [parent, options] = s.dialogCalls[0];
  assert.equal(parent, s.main);
  assert.equal(options.title, 'Unverified remote jobs detected');
  assert.equal(options.message, '2 remote job records could not be verified as finished.\nProfiles: builder-1.\n\nContinuing will stop the background service without confirming remote cleanup. Unverified remote work may still be running.');
  assert.deepEqual([...options.buttons], ['Cancel', 'Continue']);
  assert.equal(options.defaultId, 0);
  assert.equal(options.cancelId, 0);
});

test('ko locale: cutover, remote rescue and notice dialogs localize with safe defaults', async ctx => {
  let s;
  s = await startApp(ctx, { locale: 'ko-KR', dialogResponder: async () => ({ response: 1 }) });
  s.hooks.state.connecting = {};
  assert.equal(await s.runtime.options.confirmCutoverStopHolders({ target: '0.57.0', prev: '0.56.2' }), true);
  let options = s.dialogCalls.at(-1)[1];
  assert.equal(options.title, '실행 중인 세션을 종료하고 업그레이드할까요?');
  assert.deepEqual([...options.buttons], ['취소', '세션 종료 후 업그레이드']);
  assert.equal(options.defaultId, 0);
  assert.equal(options.cancelId, 0);
  assert.match(options.message, /Werkschaft 0\.57\.0 버전을 시작하려면 이전 버전\(0\.56\.2\)에서/);
  assert.equal(options.message.includes('&'), false);
  const prompt = { message: require('../electron/remote-lock-rescue.cjs').buildRescuePromptMessage({
    count: 2, profiles: ['builder-1'], locale: 'ko',
  }) };
  s.hooks.state.connecting = null;
  assert.equal(await s.runtime.options.confirmRemoteLockRescue(prompt), true);
  options = s.dialogCalls.at(-1)[1];
  assert.equal(options.title, '확인되지 않은 원격 작업이 남아 있습니다');
  assert.deepEqual([...options.buttons], ['취소', '계속 진행']);
  assert.equal(options.message, prompt.message);
  assert.match(options.message, /원격 작업 기록이 2건 남아 있습니다/);
  s.hooks.state.connecting = {};
  assert.equal(await s.runtime.options.confirmCutoverForceStop({
    subReason: 'termination_failed', survivors: [{ pid: 4242, image: 'ws-mcp.exe' }],
  }), true);
  const forceOptions = s.dialogCalls.at(-1)[1];
  assert.deepEqual([...forceOptions.buttons], ['취소', '모든 ws-mcp 강제 종료 후 재시도']);
  assert.match(forceOptions.message, /ws-mcp\.exe \(PID 4242\)/);
  assert.equal(forceOptions.buttons.includes('확인'), false, 'never an OK-only dead end');
});

test('confirmCutoverForceStop is the OS-refusal action dialog: dedup per attempt, Cancel default, never OK-only, never quits', async ctx => {
  let s;
  s = await startApp(ctx, { platform: 'darwin', dialogResponder: async () => { s.main.calls.push(['dialog']); return { response: 1 }; } });
  const force = s.runtime.options.confirmCutoverForceStop;
  assert.equal(typeof force, 'function');
  assert.equal(s.runtime.options.cutoverNotice, undefined);
  assert.equal(s.runtime.options.quitNow, undefined);
  s.main.calls.length = 0;
  s.main.minimize();
  const attempt = {};
  s.hooks.state.connecting = attempt;
  const context = { subReason: 'termination_failed', survivors: [{ pid: 4242, image: 'ws-mcp.exe' }, { pid: 4243, image: 'ws-mcp-dashboard.exe' }] };
  const first = force(context);
  const second = force(context);
  assert.strictEqual(first, second, 'one dialog per connect attempt');
  assert.equal(await first, true, 'the Force-Stop button (index 1) confirms the retry');
  assert.deepEqual(s.main.calls.map(([name]) => name), ['minimize', 'show', 'restore', 'focus', 'dialog']);
  const [parent, options] = s.dialogCalls.at(-1);
  assert.equal(parent, s.main);
  assert.deepEqual([...options.buttons], ['Cancel', 'Force-Stop All ws-mcp and Retry']);
  assert.equal(options.defaultId, 0, 'Cancel is the safe default');
  assert.equal(options.cancelId, 0);
  assert.equal(options.type, 'warning');
  assert.match(options.message, /Reason: termination_failed/);
  assert.match(options.message, /• ws-mcp\.exe \(PID 4242\)/);
  assert.match(options.message, /• ws-mcp-dashboard\.exe \(PID 4243\)/);
  assert.equal(options.buttons.includes('OK'), false, 'never an OK-only dead-end modal');

  s.hooks.state.connecting = {};
  s.respondDialog(async () => ({ response: 0 }));
  assert.equal(await force(context), false, 'Cancel keeps state and declines the retry');
  s.hooks.state.connecting = {};
  s.respondDialog(async () => undefined);
  assert.equal(await force(context), false, 'a missing answer declines');
  s.hooks.state.connecting = {};
  s.respondDialog(async () => { throw new Error('dialog failed'); });
  assert.equal(await force(context), false, 'a dialog error declines without throwing into the runtime flow');
  assert.deepEqual(s.allowQuitCalls, [], 'declining never quits silently');
  assert.deepEqual(s.exits, []);
});

test('win32 startup fires the Layer 3 sweep fire-and-forget with no updater present', async t => {
  let release;
  const gate = new Promise(r => { release = r; });
  const s = await startApp(t, { platform: 'win32', startupSweep: {
    runStartupSweep: () => gate.then(() => ({ removed: 2, skipped: 1, failed: 0 })),
  } });
  // startApp returned with its window while the sweep is still gated: the
  // sweep was invoked from start() without being awaited, and no updater
  // module exists in this strict vm for it to hide behind.
  assert.equal(s.windows.length, 1);
  assert.equal(s.startupSweepCalls.length, 1);
  const options = s.startupSweepCalls[0];
  assert.equal(options.fs, fs);
  assert.equal(options.tmpdir, require('node:os').tmpdir());
  assert.equal(options.execPath, s.mainProcess.execPath);
  assert.equal(options.platform, 'win32');
  assert.equal(typeof options.log, 'function');
  assert.equal(s.logs.some(m => String(m).includes('Startup leftover sweep:')), false);
  release();
  const line = await s.waitForLog(m => String(m).includes('Startup leftover sweep: removed=2 skipped=1 failed=0'));
  assert.ok(line);
});

test('win32 startup sweep failures are logged, never fatal', async t => {
  for (const [label, runStartupSweep] of [
    ['rejected', () => Promise.reject(new Error('sweepboom'))],
    ['threw', () => { throw new Error('sweepboom'); }],
  ]) {
    const s = await startApp(t, { platform: 'win32', startupSweep: { runStartupSweep } });
    assert.equal(s.windows.length, 1, label);
    const line = await s.waitForLog(m => String(m).includes('Startup leftover sweep failed: sweepboom'));
    assert.ok(line, label);
  }
});

test('Layer 3 sweep stays off non-Windows and degrades via optional() when missing', async t => {
  const darwin = await startApp(t, { platform: 'darwin', startupSweep: {
    runStartupSweep: () => { assert.fail('must not run on darwin'); },
  } });
  assert.equal(darwin.windows.length, 1);
  assert.deepEqual(darwin.startupSweepCalls, []);
  assert.equal(darwin.logs.some(m => String(m).includes('startup-sweep')), false);

  const win = await startApp(t, { platform: 'win32' });
  assert.equal(win.windows.length, 1);
  assert.deepEqual(win.startupSweepCalls, []);
  const line = await win.waitForLog(m => String(m).includes('Shell module startup-sweep.cjs is missing'));
  assert.ok(line);
});

test('win32 startup with a sweep module lacking runStartupSweep starts cleanly', async t => {
  const s = await startApp(t, { platform: 'win32', startupSweep: {} });
  assert.equal(s.windows.length, 1);
  assert.deepEqual(s.startupSweepCalls, []);
  assert.equal(s.logs.some(m => String(m).includes('Startup leftover sweep')), false);
});

test('dashboard before-input-event routes plain CmdOrCtrl+R only for nested and non-dashboard subframes', async (ctx) => {
  const { DASHBOARD } = require('../electron/ipc-channels.cjs');
  const cardReload = require('../electron/card-reload-shortcut.cjs');
  for (const platform of ['darwin', 'win32', 'linux']) {
    const mod = platform === 'darwin' ? { meta: true, control: false } : { control: true, meta: false };
    const otherMod = platform === 'darwin' ? { control: true, meta: false } : { meta: true, control: false };
    assert.equal(cardReload.isCardReloadShortcut({ type: 'keyDown', key: 'r', ...mod }, platform), true, platform);
    assert.equal(cardReload.isCardReloadShortcut({ type: 'keyDown', key: 'R', ...mod }, platform), true, platform);
    for (const bad of [
      { type: 'keyDown', key: 'r', ...mod, isAutoRepeat: true },
      { type: 'keyDown', key: 'r', ...mod, shift: true },
      { type: 'keyDown', key: 'r', ...mod, alt: true },
      { type: 'keyDown', key: 'r', ...otherMod },
      { type: 'keyDown', key: 'r', control: true, meta: true },
      { type: 'keyDown', key: 'k', ...mod },
      { type: 'keyUp', key: 'r', ...mod },
    ]) {
      assert.equal(cardReload.isCardReloadShortcut(bad, platform), false, `${platform}: ${JSON.stringify(bad)}`);
    }

    const s = await startApp(ctx, { platform });
    const wc = s.contents;
    const press = (input = { type: 'keyDown', key: 'r', ...mod }) => {
      const before = wc.sentOn(DASHBOARD.CARD_RELOAD).length;
      let prevented = 0;
      wc.emit('before-input-event', { preventDefault() { prevented += 1; } }, input);
      const after = wc.sentOn(DASHBOARD.CARD_RELOAD);
      return { prevented, sent: after.length - before, lastPayload: after.at(-1) };
    };

    // Shell topology: both / and /s/<rid> serve the shell.
    for (const shellUrl of [PIN + '/', PIN + '/s/demo']) {
      wc.navigate(shellUrl);
      wc.mainFrame.origin = PIN;
      wc.focusedFrame = wc.mainFrame;
      assert.deepEqual(press(), { prevented: 0, sent: 0, lastPayload: undefined }, `${platform} top ${shellUrl}`);
      wc.focusedFrame = null;
      assert.equal(press().sent, 0, `${platform} null focusedFrame`);

      // Depth-1 same-origin ?frame=1 dashboard children pass through to DOM keydown.
      for (const childUrl of [
        PIN + '/?frame=1',
        PIN + '/s/demo?frame=1',
        PIN + '/s/brain?frame=1&compact=1',
        PIN + '/s/mini?frame=1&compact=1&hide_composer=1',
        PIN + '/settings?tab=general&frame=1&modal=1',
        PIN + '/insights?frame=1',
        PIN + '/w/repo/branch?frame=1',
      ]) {
        const child = { url: childUrl, origin: PIN, parent: wc.mainFrame };
        wc.focusedFrame = child;
        const r = press();
        assert.equal(r.prevented, 0, `${platform} passthrough ${childUrl}`);
        assert.equal(r.sent, 0, `${platform} passthrough ${childUrl}`);

        // Depth >= 2 descendants under any shell child (even same-origin ?frame=1) are intercepted.
        const nested = { url: PIN + '/s/demo?frame=1', origin: PIN, parent: child };
        wc.focusedFrame = nested;
        const rn = press();
        assert.equal(rn.prevented, 1, `${platform} depth>=2 ${childUrl}`);
        assert.equal(rn.sent, 1, `${platform} depth>=2 ${childUrl}`);
        assert.equal(rn.lastPayload, undefined, `${platform} no payload`);
      }

      // Depth-1 opaque or non-dashboard subframes are intercepted.
      for (const frame of [
        { url: PIN + '/s/demo?frame=1', origin: 'null', parent: wc.mainFrame },
        { url: PIN + '/s/demo/board/mockup?entry=1', origin: PIN, parent: wc.mainFrame },
        { url: PIN + '/s/demo/fs/view?frame=1', origin: PIN, parent: wc.mainFrame },
        { url: 'about:srcdoc', origin: 'null', parent: wc.mainFrame },
        { url: 'about:blank', origin: 'null', parent: wc.mainFrame },
        { url: 'http://localhost:3000/', origin: 'http://localhost:3000', parent: wc.mainFrame },
      ]) {
        wc.focusedFrame = frame;
        const r = press();
        assert.equal(r.prevented, 1, `${platform} intercept ${frame.url} (${frame.origin})`);
        assert.equal(r.sent, 1, `${platform} intercept ${frame.url} (${frame.origin})`);
        assert.equal(r.lastPayload, undefined);
      }

      // Non-matching shortcuts pass through even inside a nested subframe.
      const nested = { url: 'about:srcdoc', origin: 'null', parent: { url: PIN + '/s/demo?frame=1', origin: PIN, parent: wc.mainFrame } };
      wc.focusedFrame = nested;
      for (const ignored of [
        { type: 'keyDown', key: 'r', ...mod, isAutoRepeat: true },
        { type: 'keyDown', key: 'r', ...mod, shift: true },
        { type: 'keyDown', key: 'r', ...otherMod },
        { type: 'keyDown', key: 'k', ...mod },
      ]) {
        const r = press(ignored);
        assert.equal(r.prevented, 0, `${platform} ignored ${JSON.stringify(ignored)}`);
        assert.equal(r.sent, 0);
      }
    }

    // Direct unframed session page (/s/demo?frame=1 as mainFrame): depth-1 embedded frames are intercepted.
    wc.navigate(PIN + '/s/demo?frame=1');
    wc.mainFrame.origin = PIN;
    wc.focusedFrame = wc.mainFrame;
    assert.equal(press().sent, 0, `${platform} direct unframed top`);
    for (const frame of [
      { url: PIN + '/s/demo/board/mockup?entry=1', origin: PIN, parent: wc.mainFrame },
      { url: 'about:srcdoc', origin: 'null', parent: wc.mainFrame },
      { url: 'http://localhost:3000/', origin: 'http://localhost:3000', parent: wc.mainFrame },
    ]) {
      wc.focusedFrame = frame;
      const r = press();
      assert.equal(r.prevented, 1, `${platform} direct depth-1 ${frame.url}`);
      assert.equal(r.sent, 1, `${platform} direct depth-1 ${frame.url}`);
    }

    // Invalid, destroyed, detached, orphan, and cyclic frames never intercept.
    const destroyedParent = { url: PIN + '/s/demo?frame=1', origin: PIN, parent: wc.mainFrame, isDestroyed: () => true };
    const cyclic = { url: 'about:srcdoc', origin: 'null' };
    cyclic.parent = cyclic;
    for (const badFrame of [
      { url: 'about:srcdoc', origin: 'null', parent: wc.mainFrame, isDestroyed: () => true },
      { url: 'about:srcdoc', origin: 'null', parent: wc.mainFrame, detached: true },
      { url: 'about:srcdoc', origin: 'null', parent: destroyedParent },
      { url: 'about:srcdoc', origin: 'null', parent: null },
      cyclic,
    ]) {
      wc.focusedFrame = badFrame;
      assert.equal(press().sent, 0, `${platform} bad frame`);
    }

    // Unpinned / recovery / wrong-origin mainFrame never intercepts, and follows dynamic pin updates.
    wc.focusedFrame = { url: 'about:srcdoc', origin: 'null', parent: wc.mainFrame };
    const savedPin = s.hooks.state.pin;
    s.hooks.state.pin = null;
    assert.equal(press().sent, 0, `${platform} null pin`);
    s.hooks.state.pin = 'http://127.0.0.1:45555';
    assert.equal(press().sent, 0, `${platform} old origin vs new dynamic pin`);
    wc.navigate('http://127.0.0.1:45555/s/moved');
    wc.mainFrame.origin = 'http://127.0.0.1:45555';
    assert.equal(press().sent, 1, `${platform} moved dynamic pin`);
    s.hooks.state.pin = savedPin;
    wc.navigate('file:///offline.html');
    assert.equal(press().sent, 0, `${platform} local recovery page`);

    // Secondary windows do not attach the dashboard subframe card-reload relay.
    wc.navigate(PIN + '/');
    wc.mainFrame.origin = PIN;
    s.main.openHandler({ url: PIN + '/s/secondary' });
    const secondary = s.windows[1];
    secondary.webContents.focusedFrame = { url: 'about:srcdoc', origin: 'null', parent: secondary.webContents.mainFrame };
    let secPrevented = 0;
    secondary.webContents.emit('before-input-event', { preventDefault() { secPrevented += 1; } }, { type: 'keyDown', key: 'r', ...mod });
    assert.equal(secPrevented, 0, `${platform} secondary`);
    assert.equal(secondary.webContents.sentOn(DASHBOARD.CARD_RELOAD).length, 0);

    s.app.emit('will-quit');
  }
});

// ---- portable update maintenance ------------------------------------------------

function portableMaintenance() {
  const p = { calls: [], healthy: 0, stopped: 0 };
  p.sweep = options => { p.calls.push(options); return { started: Promise.resolve(), healthy: () => { p.healthy++; }, stop: () => { p.stopped++; } }; };
  return p;
}

async function portableStart(ctx, options = {}) {
  const p = portableMaintenance();
  const s = await startApp(ctx, { platform: 'win32', bundleType: 'portable', portableSweep: p.sweep, startupSweep: {}, ...options });
  return Object.assign(p, { s, ready: (event = senderEvent(s.contents), payload) => s.ipcMain.deliver(CHANNEL.DASHBOARD_READY, event, payload) });
}

test('portable maintenance starts once, before the daemon connects, with the consumed boot nonce', async ctx => {
  const env = { [BOOT_NONCE]: 'a'.repeat(32), KEEP: '1' };
  const p = await portableStart(ctx, { env });
  assert.deepEqual(env, { KEEP: '1' }, 'no child inherits the nonce');
  assert.deepEqual(p.s.order.slice(0, 2), ['portable', 'connect']);
  assert.equal(p.calls.length, 1);
  const { execPath, userData, version, nonce, onIncident, log } = p.calls[0];
  assert.deepEqual([execPath, userData, version, nonce], [p.s.mainProcess.execPath, p.s.updater.options.paths.userData, '1.0.0', 'a'.repeat(32)]);
  assert.equal(p.s.updater.options.shellVersion, version, 'the version a later update records as outgoing');
  assert.equal(typeof log, 'function');
  const incident = { reason: 'failed', nonce: 'b'.repeat(32) };
  onIncident(incident);
  assert.deepEqual(p.s.updater.incidents, [incident]);
  assert.equal(p.stopped, 0);
  p.s.app.emit('will-quit');
  assert.equal(p.stopped, 1);
});

test('only a Windows portable install runs portable maintenance, and its failure is not fatal', async ctx => {
  for (const options of [{ bundleType: 'nsis' }, { platform: 'darwin' }, { platform: 'linux', bundleType: 'appimage' }]) {
    const env = { [BOOT_NONCE]: 'a'.repeat(32) };
    const p = await portableStart(ctx, { env, ...options });
    p.ready();
    assert.deepEqual([p.calls.length, p.healthy, env], [0, 0, {}], JSON.stringify(options));
  }
  const broken = await portableStart(ctx, { portableSweep: () => { throw new Error('sweepboom'); } });
  assert.equal(broken.s.windows.length, 1);
  assert.ok(broken.s.logs.some(line => String(line).includes('Portable update maintenance failed: sweepboom')));
  broken.ready();
});

test('a portable update is confirmed only by the loaded dashboard of a connected daemon', async ctx => {
  const p = await portableStart(ctx);
  const { s } = p;
  assert.equal(p.healthy, 0, 'a connection alone is not enough');
  p.ready(senderEvent(new FakeWebContents(PIN + '/')));
  p.ready(senderEvent(s.contents, { url: PIN + '/', parent: s.contents.mainFrame }));
  p.ready(senderEvent(s.contents), {});
  s.contents.navigate('http://127.0.0.1:39418/');
  p.ready();
  s.contents.navigate(nav.localView(nav.CONNECT_VIEW));
  p.ready();
  assert.equal(p.healthy, 0, 'foreign, nested and local pages do not count');
  s.contents.navigate(PIN + '/');
  p.ready();
  assert.equal(p.healthy, 1);
});

test('an error answer, a load failure or a lost daemon does not confirm a portable update', async ctx => {
  for (const [name, spoil] of [
    ['5xx', s => s.contents.emit('did-navigate', {}, PIN + '/', 503)],
    ['load failure', s => { s.hooks.state.main.loadFailed = true; }],
    ['daemon', s => { s.runtime.pin = null; }],
    ['reloading', s => { s.hooks.state.main.reloading = true; }],
    ['quitting', s => { s.hooks.state.quitting = true; }],
  ]) {
    const p = await portableStart(ctx);
    spoil(p.s);
    p.ready();
    assert.equal(p.healthy, 0, name);
    p.s.hooks.state.quitting = false;
  }
});

test('a dashboard that loads while the daemon reconnects confirms when the connection settles', async ctx => {
  const p = await portableStart(ctx);
  const { s } = p;
  let connected;
  s.runtime.recover = () => new Promise(resolve => { connected = resolve; });
  const recovery = s.hooks.recover();
  await tick();
  p.ready();
  assert.equal(p.healthy, 0);
  connected({ url: PIN + '/', origin: PIN, keepDocument: true });
  await recovery;
  assert.equal(p.healthy, 1);
  // A new document has to report again.
  s.contents.emit('did-navigate', {}, PIN + '/', 200);
  assert.equal(s.hooks.state.main.dashboardReady, false);
});

test('the updater gets Electron\'s own processes and learns that the app is quitting', async ctx => {
  const { s } = await portableStart(ctx);
  assert.deepEqual([...s.updater.options.updaterPids()], [4001, 4002]);
  assert.equal(s.updater.options.exiting(), false);
  s.hooks.state.quitting = true;
  assert.equal(s.updater.options.exiting(), true);
});

// ---- daemon reload overlay ----------------------------------------------------

const MOVED = { url: 'http://127.0.0.1:39500/', origin: 'http://127.0.0.1:39500' };

// The app with a daemon that was lost under a healthy dashboard.
async function lostDaemon(ctx, { inset = 0 } = {}) {
  const s = await startApp(ctx, { reloadProbe: true });
  const recovers = [], connects = [];
  s.runtime.recover = async () => { recovers.push(1); return s.runtime.pin; };
  let connectAnswer = async () => s.runtime.pin;
  s.runtime.connect = async intent => { connects.push(intent); return connectAnswer(); };
  s.contents.navigate(PIN + '/s/draft');
  const host = s.hooks.state.main;
  if (inset) host.strip = { topInset: inset };
  const loads = s.main.loaded.length;
  s.runtime.emit('lost', 'health');
  return {
    ...s, host, recovers, connects, answerConnect: fn => { connectAnswer = fn; },
    suppressions: s.cardInstances[0].suppressions,
    mode: () => (host.overlay.isVisible() ? host.overlay.state().mode : null),
    // Everything that replaces or reloads the dashboard document.
    documentChanges: () => [...s.main.loaded.slice(loads), ...s.main.reloads],
    act(action) {
      const wc = host.overlay.view().webContents;
      s.ipcMain.deliver('ws:reload-overlay:action', senderEvent(wc), action);
    },
    // As RuntimeManager's _finish reports a pin: 'connected' first, then the result.
    async ready(result) {
      s.runtime.pin = result;
      s.runtime.emit('connected', { url: result.url, origin: result.origin });
      s.runtime.emit('reload-ready', result);
      await tick(); await tick();
    },
  };
}

test('a daemon lost under the dashboard is covered by the overlay, not by recovery', async ctx => {
  const s = await lostDaemon(ctx, { inset: 36 });
  await tick();
  assert.equal(s.mode(), 'reloading');
  assert.deepEqual([s.recovers, s.connects, s.documentChanges()], [[], [], []]);
  assert.equal(s.contents.getURL(), PIN + '/s/draft');
  assert.equal(s.hooks.state.pin, PIN);
  assert.deepEqual(s.probeCalls, [['start', { lastPort: 39417 }]]);
  assert.deepEqual(s.suppressions, [['reload-overlay', true]]);
  const view = s.host.overlay.view();
  const { width, height } = s.main.getContentBounds();
  assert.deepEqual(view.bounds, { x: 0, y: 36, width, height: height - 36 }, 'the title row stays reachable');

  // A card opened meanwhile lands on top; the overlay goes back above it.
  const card = { card: true };
  s.main.contentView.addChildView(card);
  s.cardOptions.onChildViewAdded(card);
  assert.deepEqual(s.main.children.slice(-2), [card, view]);

  s.runtime.emit('reload-state', { mode: 'reloading', stage: 'agents', seq: 4, total: 7, reason: null });
  assert.deepEqual([s.host.overlay.state().stage, s.host.overlay.state().seq], ['agents', 4]);
  s.runtime.emit('reload-state', { mode: 'draining', stage: null, seq: null, total: null, reason: null });
  assert.equal(s.mode(), 'draining');
  assert.deepEqual(s.recovers, []);
});

test('a daemon back on the same origin keeps the document and drops the overlay', async ctx => {
  const s = await lostDaemon(ctx);
  const back = { url: PIN + '/', origin: PIN, version: '0.57.1' };
  await s.ready(back);
  assert.equal(s.mode(), null);
  assert.equal(s.host.reloading, false);
  assert.deepEqual(s.documentChanges(), []);
  assert.equal(s.contents.getURL(), PIN + '/s/draft');
  assert.equal(s.hooks.state.pin, PIN);
  assert.deepEqual(s.draftStatusCalls, [], 'nothing is asked of a page that stays');
  assert.deepEqual(s.suppressions, [['reload-overlay', true], ['reload-overlay', false]]);
  s.runtime.emit('lost', 'health');
  assert.equal(s.mode(), 'reloading', 'the next loss is covered again');
});

test('same-origin committed 5xx navigations reload after the daemon returns, while non-errors clear the flag', async ctx => {
  for (const httpResponseCode of [500, 503]) {
    const s = await lostDaemon(ctx);
    s.contents.emit('did-navigate', {}, PIN + '/', httpResponseCode);
    assert.equal(s.host.lastNavHttpError, true, `${httpResponseCode} records a navigation error`);
    assert.equal(s.host.loadFailed, false, `${httpResponseCode} leaves loadFailed clear`);
    await s.ready({ url: PIN + '/', origin: PIN });
    assert.equal(s.documentChanges().length, 1, `${httpResponseCode} reloads the committed error page`);
  }

  for (const httpResponseCode of [200, -1]) {
    const s = await lostDaemon(ctx);
    s.contents.emit('did-navigate', {}, PIN + '/', 503);
    assert.equal(s.host.lastNavHttpError, true, '503 seeds a stale navigation error');
    s.contents.emit('did-navigate', {}, PIN + '/', httpResponseCode);
    assert.equal(s.host.lastNavHttpError, false, `${httpResponseCode} clears a navigation error`);
    assert.equal(s.host.loadFailed, false, `${httpResponseCode} leaves loadFailed clear`);
    await s.ready({ url: PIN + '/', origin: PIN });
    assert.deepEqual(s.documentChanges(), [], `${httpResponseCode} keeps the committed document`);
  }
});

test('a committed 5xx does not make the dashboard unhealthy or disable normal reload', async ctx => {
  const overlay = await startApp(ctx, { reloadProbe: true });
  overlay.contents.emit('did-navigate', {}, PIN + '/', 503);
  assert.equal(overlay.hooks.state.main.lastNavHttpError, true);
  assert.equal(overlay.hooks.state.main.loadFailed, false);
  overlay.runtime.emit('lost', 'health');
  assert.equal(overlay.hooks.state.main.overlay.isVisible(), true, 'startReload still owns the reconnect');

  const shortcut = await startApp(ctx);
  shortcut.contents.emit('did-navigate', {}, PIN + '/', 503);
  shortcut.answerDrafts(async () => true);
  shortcut.hooks.menuAction(MENU.RELOAD, shortcut.main);
  await tick();
  assert.deepEqual(shortcut.main.reloads, ['normal'], 'normal reload shortcut remains available');
});

test('a renderer that died under the overlay is reloaded once the daemon is back', async ctx => {
  const s = await lostDaemon(ctx);
  crashWindow(s.main);
  await tick();
  assert.deepEqual([s.recovers, s.documentChanges()], [[], []], 'the probe owns the reconnect');
  await s.ready({ url: PIN + '/', origin: PIN });
  assert.equal(s.mode(), null);
  assert.equal(s.documentChanges().length, 1);
});

test('a daemon on a new origin is followed unless the page vetoes', async ctx => {
  for (const [status, answer] of [
    ['ready', async () => 'ready'],
    ['unavailable', async () => 'unavailable'],
    ['a failed check', async () => { throw new Error('gone'); }],
  ]) {
    const s = await lostDaemon(ctx);
    s.answerDraftStatus(answer);
    await s.ready(MOVED);
    assert.deepEqual(s.draftStatusCalls, [{ origin: PIN, timeoutMs: 1000 }], status);
    assert.deepEqual(s.documentChanges(), [MOVED.url], status);
    assert.equal(s.hooks.state.pin, MOVED.origin, status);
    assert.equal(s.mode(), null, status);
    assert.deepEqual(s.suppressions.at(-1), ['reload-overlay', false], status);
    // A page that could not answer may have been left inert by the check.
    assert.deepEqual(s.releaseDraftsCalls.map(call => call.requester), status === 'ready' ? [] : ['page'], status);
  }
});

test('the overlay stays up, and the page put, while the draft check runs', async ctx => {
  const s = await lostDaemon(ctx);
  let answer;
  s.answerDraftStatus(() => new Promise(resolve => { answer = resolve; }));
  await s.ready(MOVED);
  assert.equal(s.mode(), 'reloading');
  assert.equal(s.hooks.state.pin, PIN);
  await s.ready(MOVED);
  assert.equal(s.draftStatusCalls.length, 1, 'one check at a time');
  assert.deepEqual(s.documentChanges(), []);
  s.answerDraftStatus(async () => 'ready');
  answer('ready');
  await tick(); await tick();
  assert.equal(s.contents.getURL(), MOVED.url);
  assert.equal(s.mode(), null);
});

test('unsaved drafts hold the page on the old origin until reload-now', async ctx => {
  const s = await lostDaemon(ctx);
  s.answerDraftStatus(async () => 'veto');
  await s.ready(MOVED);
  assert.equal(s.mode(), 'draft-veto');
  assert.deepEqual(s.documentChanges(), []);
  assert.equal(s.hooks.state.pin, PIN, 'the held page is still the dashboard');
  assert.deepEqual(s.releasedDocuments, [s.contents], 'the page is usable again');
  assert.deepEqual(s.suppressions, [['reload-overlay', true]]);

  // Retry only asks the page again.
  s.act('retry');
  await tick(); await tick();
  assert.equal(s.draftStatusCalls.length, 2);
  assert.deepEqual([s.connects, s.mode()], [[], 'draft-veto']);

  // The overlay named the unsaved changes, so leaving asks no second question.
  let proceeded = null;
  const load = s.contents.loadURL;
  s.contents.loadURL = async url => { proceeded = unload(s.contents); return load(url); };
  s.act('reload-now');
  await tick();
  assert.equal(proceeded, true);
  assert.deepEqual([leaveDialogs(s), s.syncDialogCalls], [[], []]);
  assert.deepEqual(s.documentChanges(), [MOVED.url]);
  assert.equal(s.hooks.state.pin, MOVED.origin);
  assert.equal(s.mode(), null);
  assert.deepEqual(s.suppressions.at(-1), ['reload-overlay', false]);
});

test('a failed reload stays over the live dashboard, and Retry reconnects through connect()', async ctx => {
  const s = await lostDaemon(ctx);
  s.runtime.emit('reload-state', { mode: 'failed', stage: null, seq: null, total: null, reason: 'timeout' });
  assert.equal(s.mode(), 'failed');
  s.act('reload-now');
  assert.deepEqual([s.contents.getURL(), s.documentChanges()], [PIN + '/s/draft', []], 'reload-now has no target here');

  let fail;
  s.answerConnect(() => new Promise((_resolve, reject) => { fail = reject; }));
  s.act('retry');
  s.act('retry');
  assert.deepEqual(s.connects, ['connect'], 'one attempt at a time');
  assert.deepEqual(s.probeCalls.at(-1), ['stop'], 'the probe yields to the attempt');
  s.runtime.emit('startup-progress', { stage: 'metadata', seq: 2, total: 7 });
  assert.deepEqual([s.mode(), s.host.overlay.state().stage], ['reloading', 'metadata']);
  fail(new Error('launch refused'));
  await tick();
  assert.deepEqual([s.mode(), s.host.overlay.state().reason], ['failed', 'launch refused']);
  assert.deepEqual(s.probeCalls.at(-1), ['start', { lastPort: 39417, passiveOnly: true }]);
  assert.deepEqual([s.documentChanges(), s.recovers], [[], []]);
  assert.equal(s.hooks.state.pin, PIN);

  s.answerConnect(async () => s.runtime.pin);
  s.act('retry');
  await tick(); await tick();
  assert.deepEqual(s.connects, ['connect', 'connect']);
  assert.equal(s.mode(), null);
  assert.deepEqual(s.documentChanges(), []);
});

test('connect-view leaves the failed overlay for the connect view', async ctx => {
  const s = await lostDaemon(ctx);
  s.runtime.emit('reload-state', { mode: 'failed', stage: null, seq: null, total: null, reason: 'timeout' });
  s.act('connect-view');
  await tick();
  assert.equal(s.mode(), null);
  assert.equal(s.host.reloading, false);
  assert.ok(isConnectUrl(s.contents.getURL()), s.contents.getURL());
  assert.deepEqual(s.probeCalls.at(-1), ['stop']);
  assert.equal(typeof s.pages.failure().reason, 'string', 'the connect view explains the failure');
  assert.deepEqual(s.suppressions.at(-1), ['reload-overlay', false]);
});

test('closing the window disposes the overlay and its probe', async ctx => {
  const s = await lostDaemon(ctx);
  const view = s.host.overlay.view();
  s.main.destroy();
  assert.equal(s.host.overlay, null);
  assert.equal(view.webContents.isDestroyed(), true);
  assert.deepEqual(s.probeCalls.at(-1), ['stop']);
  assert.equal(s.ipcMain.listenerCount('ws:reload-overlay:action'), 0);
});

test('a failed move to a new origin that the user stays out of returns to the held page', async ctx => {
  // Chromium may ask the page's beforeunload inside loadURL or later.
  for (const later of [false, true]) {
    const s = await lostDaemon(ctx);
    s.answerDraftStatus(async () => 'unavailable');
    const load = s.contents.loadURL;
    let vetoes = true;
    s.contents.loadURL = async url => {
      if (later) await tick();
      if (vetoes && !unload(s.contents)) return undefined; // Stay: the load is dropped
      s.contents.emit('did-start-navigation', { url, isMainFrame: true, isSameDocument: false });
      return load(url);
    };
    await s.ready(MOVED);
    await tick();
    assert.equal(s.syncDialogCalls.length, 1);
    assert.deepEqual([s.contents.getURL(), s.documentChanges()], [PIN + '/s/draft', []]);
    assert.equal(s.hooks.state.pin, PIN, 'the page that stays is the dashboard again');
    assert.deepEqual([s.mode(), s.host.reloading, s.host.reloadOrigin], ['draft-veto', true, PIN]);
    assert.deepEqual(s.suppressions.at(-1), ['reload-overlay', true]);
    assert.ok(s.releasedDocuments.includes(s.contents));

    // Its Reload Dashboard still leads to the new origin, with no second question.
    s.act('reload-now');
    await tick(); await tick();
    assert.equal(s.syncDialogCalls.length, 1);
    assert.deepEqual(s.documentChanges(), [MOVED.url]);
    assert.equal(s.hooks.state.pin, MOVED.origin);
    assert.deepEqual([s.mode(), s.host.reloadLeave], [null, null], 'the move that started ends the hold');
  }
});

// ---- connection-loss signal ---------------------------------------------------

test('a refused request to the pinned dashboard asks for a health check; cancelled and foreign ones do not', async ctx => {
  const s = await startApp(ctx, { reloadProbe: true });
  s.contents.navigate(PIN + '/');
  const nudges = (error, url = PIN + '/api/sessions') => {
    const before = s.nudges.length;
    s.requestErrors.listener({ error, url });
    return s.nudges.length - before;
  };
  assert.deepEqual([...s.requestErrors.filter.urls], ['http://127.0.0.1:*/*', 'http://localhost:*/*', 'http://[::1]:*/*']);
  for (const error of ['REFUSED', 'RESET', 'CLOSED', 'ABORTED']) assert.equal(nudges(`net::ERR_CONNECTION_${error}`), 1, error);
  for (const error of ['net::ERR_EMPTY_RESPONSE', 'net::ERR_SOCKET_NOT_CONNECTED', 'net::ERR_TIMED_OUT']) assert.equal(nudges(error), 1, error);
  for (const error of ['net::ERR_ABORTED', 'net::ERR_BLOCKED_BY_CLIENT', undefined]) assert.equal(nudges(error), 0, String(error));
  const refused = 'net::ERR_CONNECTION_REFUSED';
  for (const url of ['http://127.0.0.1:39500/', 'http://localhost:39417/', 'not a url', undefined]) {
    s.requestErrors.listener({ error: refused, url });
  }
  assert.equal(s.nudges.length, 7, 'only the pinned origin counts');

  s.hooks.state.connecting = { cancelled: false };
  assert.equal(nudges(refused), 0, 'a connect is already running');
  s.hooks.state.connecting = null;
  s.runtime.emit('lost', 'health');
  assert.equal(s.hooks.state.main.reloading, true);
  assert.equal(nudges(refused), 0, 'the reload probe is already following the daemon');
});

test('the connection-loss listener follows the main window and is released on close and exit', async ctx => {
  const s = await startApp(ctx, { reloadProbe: true });
  s.contents.navigate(PIN + '/');
  const refused = { error: 'net::ERR_CONNECTION_REFUSED', url: PIN + '/' };
  // A reopened window shares the session; the old one's close must not drop it.
  s.hooks.state.main.unresponsive = true;
  s.hooks.menuAction(TRAY.REOPEN_WINDOW);
  assert.equal(s.windows.length, 2);
  assert.equal(s.main.isDestroyed(), true);
  await s.hooks.waitForConnection();
  s.requestErrors.listener(refused);
  assert.equal(s.nudges.length, 1);
  s.windows[1].destroy();
  assert.equal(s.requestErrors.listener, null, 'closed');

  const quitting = await startApp(ctx, { reloadProbe: true });
  const { listener } = quitting.requestErrors;
  assert.equal(typeof listener, 'function');
  quitting.hooks.finalize();
  assert.equal(quitting.requestErrors.listener, null, 'finalized');
  listener(refused);
  assert.deepEqual(quitting.nudges, []);
});
