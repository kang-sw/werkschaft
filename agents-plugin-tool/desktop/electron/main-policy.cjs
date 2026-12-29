'use strict';
// main.cjs's decisions as pure functions, so node --test covers them without
// Electron: window options, web preferences, the ws:init answer, the
// capability list, who counts as the dashboard, and permissions.rs.
const navigation = require('./navigation.cjs');
const { translate, localizeDaemonReason } = require('./i18n.cjs');

const { Destination } = navigation;

const MAIN_TITLE_CONNECTING = 'Werkschaft — Connecting…';
const TITLE = 'Werkschaft';

const BASE_FEATURES = Object.freeze([
  'folder-drop.v1', 'folder-picker.v1', 'webcard-subframe.v1', 'browser.v1', 'browser.v2', 'capture.v1', 'drag.v1', 'notify.v1', 'theme.v1',
  'update.v1', 'runtime-update.v1', 'login.v1', 'daemon.v1',
  'capture.rect.v1', 'capture.window.v1', 'capture.region-context.v1',
  'capture.clipboard.v1',
]);

// Dashboard inspection is available in every build, including packaged releases.
// Evaluation metadata remains an updater/packaging concern.
function devToolsAllowed() {
  return true;
}

// Every shell window renders remote dashboard pages: isolated, sandboxed, no
// Node, same-origin policy on. The preload is the only bridge. `devTools`
// comes from devToolsAllowed and defaults off.
function webPreferences({ preload, spellcheck = true, devTools = false } = {}) {
  return {
    preload,
    contextIsolation: true,
    sandbox: true,
    nodeIntegration: false,
    nodeIntegrationInSubFrames: false,
    nodeIntegrationInWorker: false,
    webSecurity: true,
    allowRunningInsecureContent: false,
    webviewTag: false,
    navigateOnDragDrop: false,
    safeDialogs: true,
    spellcheck: spellcheck !== false,
    devTools: devTools === true,
  };
}

// main.rs build_webview: the main window shows at once with the connecting
// title; a secondary stays hidden until its page is set (open_secondary).
// On Windows and Linux the main window draws its own title strip when the
// window-chrome module is there.
function mainTitleConnecting(locale = 'en') {
  return translate(locale, 'policy.connecting');
}

function windowOptions({ main, platform = process.platform, preload, icon, ownTitleStrip = false, spellcheck, devTools = false, locale = 'en' } = {}) {
  const options = {
    width: 1280,
    height: 860,
    minWidth: 760,
    minHeight: 520,
    title: main ? mainTitleConnecting(locale) : TITLE,
    show: Boolean(main),
    autoHideMenuBar: false,
    webPreferences: webPreferences({ preload, spellcheck, devTools }),
  };
  if (icon && platform !== 'darwin') options.icon = icon;
  if (main && (platform === 'win32' || platform === 'linux') && ownTitleStrip) {
    Object.assign(options, require('./window-chrome.cjs').windowOptions({ platform }));
    options.autoHideMenuBar = false;
  }
  return options;
}

function buildCaps({ shellVersion, apiVersion, speech = false, audioDuck = false, update = true, tray = false, traceCapture = false, platform = process.platform }) {
  // No configured updater (empty pubkey / unknown bundle): omit update.v1.
  const features = BASE_FEATURES.filter((f) => update || f !== 'update.v1');
  if (platform === 'win32' || platform === 'linux') features.push('titlebar.v1');
  if (speech) features.push('speech.v1');
  if (audioDuck) features.push('audio-duck.v1');
  features.push('meeting-recording.v1');
  if (tray) features.push('tray.v1');
  if (traceCapture) features.push('trace-capture.v1');
  return Object.freeze({
    shell: 'electron',
    platform,
    apiVersion,
    shellVersion: String(shellVersion),
    features: Object.freeze(features),
  });
}

// The pinned dashboard's top frame in the main window: the one page every
// bridge serves (close::checks_draft + destination == Dashboard).
function isAudioDuckFrame({ isMainWindow, isSecondaryWindow, isMainFrame, frameUrl, pin }) {
  return isDashboardFrame({ isMainWindow: isMainWindow || isSecondaryWindow, isMainFrame, frameUrl, pin });
}

function isDashboardFrame({ isMainWindow, isMainFrame, frameUrl, pin }) {
  if (!isMainWindow || !isMainFrame || !pin) return false;
  return navigation.destination(frameUrl, pin) === Destination.Dashboard;
}

/**
 * The ws:init sendSync answer. The main window's pinned dashboard top frame
 * gets { origin, caps, update }; a secondary window's dashboard top frame
 * gets its capture and enabled audio capabilities; everything else gets null.
 */
function initAnswer({ isMainWindow, isSecondaryWindow, isMainFrame, frameUrl, pin, caps, update }) {
  if (!pin || !isMainFrame) return null;
  if (navigation.destination(frameUrl, pin) !== Destination.Dashboard) return null;
  const origin = navigation.originOf(pin);
  if (!origin) return null;
  if (isMainWindow) {
    return {
      origin,
      caps,
      update: update ? { channel: update.channel ?? null, phase: update.phase ?? { phase: 'unchecked' } } : null,
    };
  }
  if (isSecondaryWindow) {
    const audioDuck = caps?.features?.includes('audio-duck.v1') === true;
    const meetingRecording = caps?.features?.includes('meeting-recording.v1') === true;
    const features = ['capture.v1', 'capture.rect.v1'];
    if (audioDuck) features.push('audio-duck.v1');
    if (meetingRecording) features.push('meeting-recording.v1');
    return { origin, secondary: true, audioDuck, meetingRecording,
      caps: { ...caps, features } };
  }
  return null;
}

// The update bridge's initial `phase` (updates.rs State::phase): the
// ShellUpdater's phase() when it has one, else the phase its status carries.
function updatePhase(updater) {
  try {
    if (typeof updater?.phase === 'function') return updater.phase();
    const status = typeof updater?.status === 'function' ? updater.status() : null;
    if (status && typeof status.phase === 'object' && status.phase) return status.phase;
  } catch {}
  return { phase: 'unchecked' };
}

// permissions.rs: microphone capture (macOS) and clipboard-read / microphone
// (Windows) only for the pinned dashboard origin; everything else denied.
// Electron gives no user-gesture flag on a permission request, so Chromium's
// own activation requirements stand in for WebView2's `user_initiated`.
function permissionAllowed({ permission, mediaTypes, requestingUrl, pin }) {
  if (!pin || navigation.destination(requestingUrl, pin) !== Destination.Dashboard) return false;
  switch (permission) {
    case 'media': {
      const types = Array.isArray(mediaTypes) ? mediaTypes : [];
      return types.length > 0 && types.every((type) => type === 'audio');
    }
    case 'clipboard-read':
    case 'clipboard-sanitized-write':
    case 'local-fonts':
    case 'fullscreen':
      return true;
    default:
      return false;
  }
}

// Synchronous permission checks (navigator.permissions.query, clipboard
// write checks) follow the same table; a media check names one type.
function permissionCheckAllowed({ permission, mediaType, requestingOrigin, pin }) {
  if (permission === 'media') {
    return mediaType === 'audio' && permissionAllowed({ permission, mediaTypes: ['audio'], requestingUrl: requestingOrigin, pin });
  }
  return permissionAllowed({ permission, requestingUrl: requestingOrigin, pin });
}

// shell.rs Notice titles.
function fallbackTitle(version, locale = 'en') {
  return translate(locale, 'policy.fallbackTitle', { version });
}

function noticeTitle(notice, locale = 'en') {
  if (!notice) return TITLE;
  if (notice.fallback) return fallbackTitle(notice.fallback.version ?? '', locale);
  return translate(locale, 'policy.noticeTitle', { reason: localizeDaemonReason(notice.reason, locale) });
}

function fallbackText(version, locale = 'en') {
  return translate(locale, 'policy.fallbackText', { version });
}

// shell.rs local_title.
function localTitle(page, diagnostics = {}, locale = 'en') {
  if (page === navigation.PYTHON_VIEW) {
    const reason = localizeDaemonReason(diagnostics.reason || translate(locale, 'policy.pythonRequired'), locale);
    return translate(locale, 'policy.pythonTitle', { reason });
  }
  if (diagnostics.floor_blocked || diagnostics.floorBlocked) return translate(locale, 'policy.recoveryBlocked');
  return translate(locale, 'policy.recovery');
}

const notice = (reason, version, locale = 'en') => {
  const presented = localizeDaemonReason(reason, locale);
  const fallback = version == null ? null : { version: String(version) };
  return { reason: presented, fallback, title: fallback ? fallbackTitle(fallback.version, locale) : translate(locale, 'policy.noticeTitle', { reason: presented }) };
};

/**
 * The notice a connect answer carries for the dashboard (shell.rs Notice),
 * as { reason, fallback: { version } | null, title }; a fallback wins over a
 * refusal. Reads RuntimeManager's `result.notice` ({ kind, version, text })
 * or, without one, `result.fallback` ({ lkgVersion }) / `result.refusal`.
 */
function connectNotice(result, locale = 'en') {
  if (!result || typeof result !== 'object') return null;
  const given = result.notice;
  if (given && typeof given === 'object') {
    if (given.kind === 'fallback' || given.fallback) {
      const version = given.version ?? given.fallback?.version ?? '';
      return notice(given.text || given.reason || fallbackText(version, locale), version, locale);
    }
    const reason = given.text || given.reason;
    return typeof reason === 'string' && reason ? notice(reason, null, locale) : null;
  }
  if (result.fallback) {
    const version = typeof result.fallback === 'object'
      ? result.fallback.lkgVersion ?? result.fallback.version ?? ''
      : String(result.fallback);
    return notice(fallbackText(version, locale), version, locale);
  }
  if (typeof result.refusal === 'string' && result.refusal) return notice(result.refusal, null, locale);
  return null;
}

// shell.rs show_local: which local page a connect failure shows. Python is
// required (macOS) => the Python view; everything else => recovery.
function failurePage(error) {
  return error && (error.code === 'python-missing' || error.pythonRequired === true)
    ? navigation.PYTHON_VIEW
    : navigation.CONNECT_VIEW;
}

// shell.rs attach: stay on the current page when it is already at the newly
// pinned origin (a reconnect keeps the session view), else load the URL the
// runtime returned. A returned URL carrying more than the bare root (a login
// hand-off) is always loaded, so the login is never skipped.
function attachTarget(currentUrl, resultUrl) {
  const result = navigation.parse(resultUrl);
  if (!result) return String(resultUrl);
  const bare = result.pathname === '/' && result.search === '' && result.hash === '';
  if (bare && navigation.destination(currentUrl, result) === Destination.Dashboard) return String(currentUrl);
  return result.href;
}

// macos/tray_hide.rs close_step: leave full screen before hiding (hiding a
// full-screen window leaves its Space black); a repeated close while leaving
// changes nothing. With a tray, other platforms hide; without one, minimize
// to the taskbar so the app can always be restored.
function closeStep({ platform = process.platform, fullScreen = false, pending = false, tray = true } = {}) {
  if (!tray) return 'minimize';
  if (platform !== 'darwin') return 'hide';
  if (pending) return 'wait';
  if (fullScreen) return 'exit-full-screen';
  return 'hide';
}

// Where a main-frame navigation in a shell window may go (navigation.rs
// on_navigation): 'allow', 'external' (the system browser) or 'block'. The
// main window may show local pages; a secondary only the dashboard.
function navigationVerdict({ url, pin, isMainWindow }) {
  switch (navigation.destination(url, pin)) {
    case Destination.Dashboard: return 'allow';
    case Destination.Local: return isMainWindow ? 'allow' : 'block';
    case Destination.Browser: return 'external';
    default: return 'block';
  }
}

// Whether a failed main-frame load is the dashboard going away (recover)
// rather than an aborted or superseded navigation (ERR_ABORTED is -3).
function loadFailureRecovers({ errorCode, isMainFrame, url, pin }) {
  if (!isMainFrame || errorCode === -3 || errorCode === 0) return false;
  return navigation.destination(url, pin) === Destination.Dashboard;
}

// Only the last three losses matter. Each window owns its own history.
function recordRendererCrash(history, now) {
  while (history.length && now - history[0] > 60_000) history.shift();
  history.push(now);
  if (history.length > 3) history.shift();
  return history.length === 3;
}

// The cookie RuntimeManager asks to set ({ url, name, value, maxAge }) as an
// Electron cookies.set() detail: host-only, HttpOnly, SameSite=Strict.
function cookieDetails({ url, name, value, maxAge }, now = Date.now()) {
  const details = { url, name, value, httpOnly: true, secure: false, sameSite: 'strict', path: '/' };
  if (Number.isFinite(maxAge) && maxAge > 0) details.expirationDate = Math.floor(now / 1000) + Math.floor(maxAge);
  return details;
}

module.exports = {
  MAIN_TITLE_CONNECTING, TITLE, BASE_FEATURES, mainTitleConnecting,
  devToolsAllowed, webPreferences, windowOptions, buildCaps, isDashboardFrame, isAudioDuckFrame, initAnswer, updatePhase,
  permissionAllowed, permissionCheckAllowed, fallbackTitle, noticeTitle, fallbackText, localTitle,
  connectNotice, failurePage, attachTarget, closeStep, navigationVerdict, loadFailureRecovers, recordRendererCrash, cookieDetails,
};
