'use strict';
// The Electron shell's main process: the port of desktop/src/main.rs and the
// connection flow of shell.rs. It only wires injected modules together; every
// decision lives in a module node --test covers (main-policy, navigation,
// tray-menu, zoom, speech-loader, runtime-manager, shell-updater, ...).
//
// Lifetimes (close.rs): the window's close button hides to the tray (or
// minimizes when no tray integration is available); the
// tray's Close ends the app and keeps the background; Quit… stops the
// background first. A quit from the OS or the app menu runs Close.
const nodePath = require('node:path');
const nodeFs = require('node:fs');
const os = require('node:os');
const { pathToFileURL } = require('node:url');
const electron = require('electron');

const {
  app, BrowserWindow, WebContentsView, ipcMain, Menu, Tray, Notification, nativeImage,
  nativeTheme, shell, clipboard, ClipboardItem, dialog, session, powerMonitor,
} = electron;

const identity = require('./identity.cjs');
const { DASHBOARD } = require('./ipc-channels.cjs');
const navigation = require('./navigation.cjs');
const policy = require('./main-policy.cjs');
const trayMenu = require('./tray-menu.cjs');
const zoomStore = require('./zoom.cjs');
const devToolsShortcut = require('./devtools-shortcut.cjs');
const crash = require('./crash-diagnostics.cjs');
const { createCrashBreadcrumbs, isBreadcrumbSender } = require('./crash-breadcrumbs.cjs');
const { createShellLog } = require('./shell-log.cjs');
const { loadSpeech, loadAudioDuck } = require('./speech-loader.cjs');
const { remoteLockRescueMessage } = require('./remote-lock-rescue.cjs');
const { resolveLocale, translate } = require('./i18n.cjs');
const about = require('./about.cjs');
const { Choice, createUnresponsiveWatch } = require('./renderer-recovery.cjs');
const { BOOT_NONCE } = require('./portable-contract.cjs');
const { RELOAD_ORIGIN_DRAFT_TIMEOUT_MS } = require('./runtime-manager-helpers.cjs');

// The OS locale, read lazily so a missing or throwing app.getLocale can
// never break startup; every dialog and menu resolves through this.
function locale() {
  try {
    return resolveLocale(() => (typeof app.getLocale === 'function' ? app.getLocale() : 'en'));
  } catch { return 'en'; }
}
const t = (key, values) => translate(locale(), key, values);

const UI_DIR = nodePath.join(__dirname, '..', 'ui');
const PRELOAD = nodePath.join(__dirname, 'preload.cjs');
const LOCAL_PRELOAD = nodePath.join(__dirname, 'local-preload.cjs');
const PLATFORM = process.platform;
const ICON = nodePath.join(__dirname, '..', 'icons', PLATFORM === 'win32' ? 'icon.ico' : 'icon.png');
const { Destination, Popup } = navigation;

const paths = identity.applyAppIdentity(app);
let log = (...parts) => { try { process.stderr.write(`Werkschaft: ${parts.join(' ')}\n`); } catch {} };

// Sibling modules other stages own; a missing one degrades its feature only.
function optional(name) {
  try {
    return require(`./${name}.cjs`);
  } catch (error) {
    if (error && error.code === 'MODULE_NOT_FOUND' && String(error.message).includes(`${name}.cjs`)) {
      log(`Shell module ${name}.cjs is missing; its feature is off`);
    } else {
      log(`Shell module ${name}.cjs failed to load: ${error && error.message ? error.message : error}`);
    }
    return null;
  }
}

const state = {
  pin: null, // pinned dashboard origin (navigation.rs `dashboard`)
  main: null, // current window host, including its renderer recovery state
  secondaries: new Set(),
  connecting: null,
  recoveryDeferred: false,
  pendingNotice: null,
  quitting: false,
  hidePending: false,
  finalized: false,
};
let runtime = null;
let updater = null;
let portable = null; // portable-sweep.cjs, on Windows portable installs
let exitCtl = null;
let closeModule = null;
let reloadOverlayModule = null;
let webcardSubframes = null;
let leaveGuard = null;
let bridges = null;
let menus = null;
let traceCapture = null;
let traceShortcut = null;
let traceState = null;
let shellTitle = policy.mainTitleConnecting ? policy.mainTitleConnecting(locale()) : policy.MAIN_TITLE_CONNECTING;
const traceInputs = new Set();
function attachTraceInput(contents, allowed) {
  if (!traceCapture || !traceShortcut) return;
  const detach = traceShortcut.attachTraceShortcut(contents, toggleTrace, allowed);
  traceInputs.add(detach);
  contents.once('destroyed', () => traceInputs.delete(detach));
  return detach;
}
function toggleTrace() {
  if (state.quitting || state.finalized || !traceCapture) return Promise.resolve(null);
  return traceCapture.toggle();
}
function traceChanged(snapshot) {
  traceState = snapshot;
  if (state.finalized || state.quitting) return;
  menus?.setTraceState(snapshot);
  setTitle(shellTitle);
  sendDashboard(DASHBOARD.TRACE_CHANGED, snapshot);
  let body;
  if (snapshot.outcome === 'saved') body = t('main.traceSaved', { fileName: snapshot.fileName });
  else if (snapshot.outcome === 'copy-failed') body = t('main.traceCopyFailed', { fileName: snapshot.fileName });
  else if (snapshot.outcome === 'failed') body = t('main.traceFailed');
  else if (snapshot.phase === 'recording') body = t('main.traceRecording');
  if (body) {
    try {
      const shown = bridges?.notifier.show(t('main.traceTitle'), body);
      Promise.resolve(shown).then((ok) => {
        if (ok === false && !state.quitting && !state.finalized) {
          dialog.showMessageBox(mainHandle(), { type: 'info', title: t('main.traceTitle'), message: body }).catch(() => {});
        }
      }).catch(() => {});
    } catch { log('Could not show trace capture notification'); }
  }
}

let zoom = null;
let speech = null;
let audioDuck = null;
let caps = null;
let showDaemonNotice = null;
let localPages = null;
let stopDiagnostics = null;
// Dashboard developer tools are enabled for every build (set in start()).
let devTools = false;

if (!app.requestSingleInstanceLock()) {
  app.quit();
} else {
  log = createShellLog({ directory: paths.logs });
  stopDiagnostics = crash.installDiagnostics({
    app, crashReporter: electron.crashReporter, process, paths, log,
    fatal: () => { state.quitting = true; traceCapture?.dispose(); app.exit(1); },
  });
  app.on('second-instance', () => restoreMain());
  app.whenReady().then(start).catch((error) => {
    log(`Startup failed: ${error && error.stack ? error.stack : error}`);
    traceCapture?.dispose();
    app.exit(1);
  });
}

// ---- windows ---------------------------------------------------------------

const alive = (thing) => !!thing && !(typeof thing.isDestroyed === 'function' && thing.isDestroyed());
const mainContents = () => (state.main && alive(state.main.contents) ? state.main.contents : null);
const urlOf = (contents) => { try { return alive(contents) ? contents.getURL() : ''; } catch { return ''; } };

// Every consumer receives the native BrowserWindow, including Electron dialogs.
function handleFor(host) {
  return host && alive(host.window) ? host.window : null;
}
const mainHandle = () => handleFor(state.main);
const allHandles = () => [mainHandle(), ...state.secondaries].filter(alive);
const shellContents = () => [mainContents(), ...[...state.secondaries].map((w) => (alive(w) ? w.webContents : null))].filter(alive);

function setTitle(text) {
  shellTitle = text;
  if (traceState && traceState.phase !== 'idle') text = t('main.tracePrefix', { phase: traceState.phase }) + text;
  const host = state.main;
  if (!host || !alive(host.window)) return;
  try { host.window.setTitle(text); } catch {}
  if (host.strip) { try { host.strip.setTitle(text); } catch {} }
}

function sendDashboard(channel, payload) {
  const contents = mainContents();
  if (!contents || navigation.destination(urlOf(contents), state.pin) !== Destination.Dashboard) return false;
  try { contents.send(channel, payload); return true; } catch { return false; }
}

function createMainWindow({ bounds = null, maximized = false, fullScreen = false } = {}) {
  const chrome = PLATFORM === 'win32' || PLATFORM === 'linux' ? optional('window-chrome') : null;
  const ownTitleStrip = !!(chrome && WebContentsView);
  const options = policy.windowOptions({ main: true, platform: PLATFORM, preload: PRELOAD, icon: ICON, ownTitleStrip, devTools, locale: locale() });
  const window = new BrowserWindow(bounds ? { ...options, x: bounds.x, y: bounds.y, width: bounds.width, height: bounds.height } : options);
  if (maximized) { try { window.maximize(); } catch {} }
  if (fullScreen) { try { window.setFullScreen(true); } catch {} }
  const host = {
    window, contents: window.webContents, strip: null, cards: null,
    crashes: [], crashRecovery: null, reloadPending: false, guardPending: false,
    breadcrumbs: createCrashBreadcrumbs({ paths, log, now: Date.now }),
    unresponsive: false, rendererGone: false, loadFailed: false, lastNavHttpError: false, userKill: false,
    // The in-window reload overlay (see "daemon reload overlay" below).
    overlay: null, reloading: false, reloadOrigin: null, pendingOriginTarget: null,
    navigatingFromOverlay: false, reloadSeq: 0, reloadResult: null, reloadFinishing: false,
    reloadRetry: null, reloadLeave: null, connectAfterLocal: false,
    dashboardReady: false, // this document reported ws:dashboard-ready
  };
  // (7279)/(7347): a sustained hang asks the user; it never reloads by itself.
  host.watch = createUnresponsiveWatch({
    setTimeout, clearTimeout, log,
    prompt: ({ signal }) => promptUnresponsive(host, signal),
    onChoice: (choice) => {
      if (state.main !== host || state.quitting || state.finalized) return;
      if (choice === Choice.FORCE_RELOAD) recoverMain('force-reload');
      else if (choice === Choice.REOPEN) reopenMainWindow();
    },
  });
  const forget = () => { host.watch.dispose(); host.userKill = false; };
  host.contents.once('destroyed', forget);
  state.main = host;
  setTitle(shellTitle);
  if (bridges) bridges.attachAttention(window);
  if (ownTitleStrip) {
    try {
      host.strip = chrome.attachTitleStrip({
        isTitlebarSender: (url) => navigation.destination(url, state.pin) === Destination.Dashboard,
        window, WebContentsView, ipcMain, Menu, platform: PLATFORM, nativeTheme, log,
        onTraceInput: attachTraceInput, timers: { setTimeout, clearTimeout }, now: Date.now,
        onLayout: () => host.overlay?.layout(),
      });
    } catch (error) {
      log(`Could not attach the title strip: ${error && error.message ? error.message : error}`);
    }
  }

  const cardsModule = optional('browser-cards');
  if (cardsModule) {
    try {
      host.cards = new cardsModule.BrowserCards({
        window, WebContentsView, session, log, platform: PLATFORM,
        dashboard: host.contents,
        onRendererIncident: (contents, details) => {
          if (state.main === host) onRendererIncident(contents, details);
        },
        onCameraInput: bridges?.camera.cardInput,
        onTraceInput: attachTraceInput,
        attachLeaveGuard: (contents) => leaveGuard?.attach(contents, { view: 'card' }),
        emitState: (payload) => { if (state.main === host) sendDashboard(DASHBOARD.BROWSER_STATE, payload); },
        openExternal: (url) => openExternal(url),
        onChildViewAdded: () => host.overlay?.raise(),
      });
      host.cards.setZoom(zoom.current());
    } catch (error) {
      log(`Could not start the browser cards: ${error && error.message ? error.message : error}`);
      host.cards = null;
    }
  }

  if (reloadOverlayModule && WebContentsView) {
    try {
      host.overlay = reloadOverlayModule.createReloadOverlay({
        window, WebContentsView, ipcMain, locale, log,
        getTopInset: () => host.strip?.topInset || 0,
        onVisibilityChange: (visible) => { try { host.cards?.setSuppressed('reload-overlay', visible); } catch {} },
        onAction: (action) => handleReloadOverlayAction(host, action),
      });
    } catch (error) {
      log(`Could not prepare the reload overlay: ${error && error.message ? error.message : error}`);
    }
  }

  wireContents(window, true);
  watchConnectionLoss(host);
  bridges?.attachAudioDuck(window);
  window.on('page-title-updated', (event) => event.preventDefault());
  window.on('close', (event) => {
    if (state.quitting) return;
    event.preventDefault();
    hideToTray(host);
  });
  window.on('leave-full-screen', () => {
    if (!state.hidePending) return;
    state.hidePending = false;
    try { window.hide(); } catch {}
  });
  window.on('minimize', () => {
    audioDuckRestore('minimized');
    speechTeardown('minimized');
  });
  window.on('closed', () => {
    webcardSubframes?.clear();
    forget();
    audioDuckRestore('closed');
    unwatchConnectionLoss(host);
    disposeReloadOverlay(host);
    if (host.cards) { try { host.cards.closeAll(); } catch {} }
    if (host.strip) { try { host.strip.dispose(); } catch {} }
    if (state.main === host) {
      invalidateConnection();
      clearCrashRecovery();
      state.main = null;
    }
  });

  loadLocal(navigation.CONNECT_VIEW);
  return host;
}

// main.rs hide_main / macos::tray_hide.
function hideToTray(host) {
  audioDuckRestore('tray');
  speechTeardown('tray');
  const { window } = host;
  let fullScreen = false;
  try { fullScreen = window.isFullScreen(); } catch {}
  switch (policy.closeStep({ platform: PLATFORM, fullScreen, pending: state.hidePending, tray: !!menus?.tray })) {
    case 'minimize':
      try { window.minimize(); } catch {}
      break;
    case 'exit-full-screen':
      state.hidePending = true;
      try { window.setFullScreen(false); } catch {}
      break;
    case 'hide':
      try { window.hide(); } catch {}
      break;
    default:
      break;
  }
}

function restoreMain() {
  if (!state.main || !alive(state.main.window)) {
    if (app.isReady() && !state.quitting) {
      createMainWindow();
      if (localPages) { try { localPages.watch(); } catch {} }
      connect('connect');
    }
    return;
  }
  const { window, contents } = state.main;
  try {
    if (window.isMinimized()) window.restore();
    window.show();
    window.focus();
    contents.focus();
  } catch {}
}

function openSecondary(url) {
  const window = new BrowserWindow(policy.windowOptions({ main: false, platform: PLATFORM, preload: PRELOAD, icon: ICON, devTools, locale: locale() }));
  state.secondaries.add(window);
  wireContents(window, false);
  window.on('page-title-updated', (event) => event.preventDefault());
  bridges?.attachAudioDuck(window);
  window.on('closed', () => state.secondaries.delete(window));
  window.loadURL(url).catch(() => {}).finally(() => {
    if (!alive(window)) return;
    window.show();
    window.focus();
  });
}

function openExternal(url) {
  // Only what navigation classifies as Browser (http(s), no credentials).
  if (navigation.destination(url, state.pin) !== Destination.Browser) return;
  Promise.resolve().then(() => shell.openExternal(String(url))).catch(() => log('Could not open external link'));
}

function applyZoom(contents) {
  try { contents.setZoomFactor(zoom.current()); } catch {}
  if (state.main?.contents === contents) state.main.strip?.syncTitlebar();
}

// Only the owning view snapshots the shared dashboard ring. The app-level
// process observer logs the same loss separately and never writes a snapshot.
function onRendererIncident(contents, details) {
  if (!state.main || state.quitting || state.finalized) return;
  return state.main.breadcrumbs.flush({ ...details, url: urlOf(contents) });
}

// navigation.rs on_navigation / on_new_window plus main.rs page events.
function wireContents(window, isMainWindow) {
  const contents = window.webContents;
  // A beforeunload veto is never silent: close, reload and navigation ask.
  leaveGuard?.attach(contents, { view: isMainWindow ? 'main' : 'secondary' });
  if (isMainWindow) {
    attachTraceInput(contents);
    devToolsShortcut.attach(contents, { platform: PLATFORM });
    contents.on('devtools-opened', () => {
      devToolsShortcut.attach(contents.devToolsWebContents, { platform: PLATFORM, toggleContents: contents });
    });
    require('./companion-shortcut.cjs').attachCompanionShortcut(contents, contents);
    require('./frontend-dump-shortcut.cjs').attachFrontendDumpShortcut(contents, contents);
    require('./card-reload-shortcut.cjs').attachDashboardCardReload(contents, {
      platform: PLATFORM,
      getPin: () => state.pin,
      isUnhealthy: () => contents === mainContents() && dashboardUnhealthy(),
      onUnhealthyReload: (kind) => recoverMain(kind),
    });
  }
  const guardMain = (event, url) => {
    const target = event && typeof event.url === 'string' ? event.url : url;
    const verdict = policy.navigationVerdict({ url: target, pin: state.pin, isMainWindow });
    if (verdict === 'allow') return;
    event.preventDefault();
    if (verdict === 'external') openExternal(target);
  };
  contents.on('will-navigate', (event, url) => {
    if (event && event.isMainFrame === false) return;
    guardMain(event, url);
  });
  contents.on('will-frame-navigate', (event) => {
    if (event.isMainFrame) return;
    if (!navigation.frameAllowed(event.url, state.pin) &&
        !(event.isMainFrame === false && isMainWindow && contents === mainContents() && webcardSubframes?.allows(event.url))) event.preventDefault();
  });
  contents.on('will-redirect', (event, url, _inPlace, isMainFrame) => {
    const main = typeof event.isMainFrame === 'boolean' ? event.isMainFrame : isMainFrame;
    const target = typeof event.url === 'string' ? event.url : url;
    if (main) guardMain(event, target);
    else if (!navigation.frameAllowed(target, state.pin) &&
        !(main === false && isMainWindow && contents === mainContents() && webcardSubframes?.allows(target))) event.preventDefault();
  });
  contents.setWindowOpenHandler(({ url }) => {
    switch (navigation.popup(url, state.pin)) {
      case Popup.Secondary: openSecondary(url); break;
      case Popup.Browser: openExternal(url); break;
      default: break;
    }
    return { action: 'deny' };
  });
  contents.on('will-attach-webview', (event) => event.preventDefault());
  contents.on('did-finish-load', () => applyZoom(contents));
  const crashes = isMainWindow ? state.main.crashes : [];
  const view = isMainWindow ? 'main' : 'secondary';
  const current = () => alive(window) && alive(contents) &&
    (isMainWindow ? contents === mainContents() : state.secondaries.has(window));
  const report = (event, details = {}) => {
    const fields = { view, processType: 'renderer', id: contents.id, ...details };
    crash.incident(log, event, fields);
    if (event === 'render-process-gone' || event === 'unresponsive' || event === 'preload-error') {
      return onRendererIncident(contents, { event, ...fields });
    }
  };
  for (const event of ['unresponsive', 'responsive']) {
    window.on(event, () => {
      if (!current()) return;
      report(event, { reason: event, exitCode: null });
      if (!isMainWindow) return; // (7363) secondary hangs stay log-only
      state.main.unresponsive = event === 'unresponsive';
      if (state.main.unresponsive) state.main.watch.unresponsive();
      else state.main.watch.responsive();
    });
  }
  // The shared bounded retry: 3 losses in 60 s latch the crash-recovery card.
  // countLocal (preload-error, (7364)) also counts losses on a local page.
  const lost = (details, incident, countLocal) => {
    if (isMainWindow && state.main.crashRecovery) return;
    const local = isMainWindow && navigation.destination(urlOf(contents), state.pin) === Destination.Local;
    const repeated = (countLocal || !local) && policy.recordRendererCrash(crashes, Date.now());
    if (!isMainWindow || local) {
      if (repeated) { if (local) log('Local page keeps failing; reloads stopped'); return; }
      try { contents.reload(); } catch (error) { log('Renderer reload failed', error); }
      return;
    }
    if (repeated) {
      invalidateConnection();
      latchCrashRecovery(details, incident);
      return;
    }
    // The probe owns the reconnect: the page reloads once it is ready.
    if (state.main.reloading) return;
    recover({ reload: true });
  };
  contents.on('preload-error', (_event, _script, error) => {
    if (!current()) return;
    const details = crash.loss({ reason: error?.message || 'preload-error' });
    const incident = report('preload-error', details);
    if (isMainWindow && !state.quitting && !state.finalized) lost(details, incident, true);
  });
  window.on('closed', () => { crashes.length = 0; });
  contents.on('did-fail-load', (_event, errorCode, description, validatedURL, isMainFrame) => {
    if (!current() || !isMainFrame || errorCode === -3 || !errorCode) return;
    report('did-fail-load', { errorCode, reason: crash.scrubText(description || '') });
    if (isMainWindow) state.main.loadFailed = true;
    // A page that reloads itself while the daemon is away fails here; the
    // running probe reloads it, and recover() could launch over the successor.
    if (isMainWindow && state.main.reloading) return;
    if (isMainWindow && policy.loadFailureRecovers({ errorCode, isMainFrame, url: validatedURL, pin: state.pin })) {
      recover();
    }
  });
  contents.on('render-process-gone', (_event, details) => {
    if (!current()) return;
    const host = isMainWindow ? state.main : null;
    if (host) {
      audioDuckRestore('render-process-gone');
      host.unresponsive = false;
      host.watch.cancel();
      host.rendererGone = true;
    }
    const incident = report('render-process-gone', crash.loss(details));
    // (7349) Consume a user-initiated kill before anything counts it: exactly
    // one recovery, no auto-reload duplicate, no 3-in-60s latch entry.
    const userKill = !!host?.userKill;
    if (host) host.userKill = false;
    if (state.quitting || state.finalized) return;
    if (userKill) {
      if (host.crashRecovery || navigation.destination(urlOf(contents), state.pin) === Destination.Local) retry();
      else recover({ reload: true });
      return;
    }
    lost(details, incident, false);
  });
  if (!isMainWindow) return;

  function clearOnDeparture(url) {
    if (current() && state.main.crashRecovery && url !== navigation.localView(navigation.CONNECT_VIEW)) {
      clearCrashRecovery();
    }
  }
  contents.on('did-navigate', (_event, url, httpResponseCode) => {
    if (!current()) return;
    webcardSubframes?.clear();
    // A committed replacement starts its own sequence, including reloads
    // of the same URL. In-page and cancelled navigations keep the ring.
    state.main.breadcrumbs.reset();
    state.main.rendererGone = false;
    state.main.dashboardReady = false;
    state.main.lastNavHttpError = httpResponseCode >= 500;
    // Only a non-error commit clears a load failure: Electron fires
    // did-finish-load for the committed error page right after did-fail-load,
    // but never did-navigate.
    state.main.loadFailed = false;
    clearOnDeparture(url);
  });
  contents.on('did-navigate-in-page', (_event, url, mainFrame) => {
    if (mainFrame) clearOnDeparture(url);
  });
  contents.on('did-start-navigation', (details, url, inPlace, mainFrame) => {
    const isMain = details && typeof details.isMainFrame === 'boolean' ? details.isMainFrame : mainFrame;
    const same = details && typeof details.isSameDocument === 'boolean' ? details.isSameDocument : inPlace;
    if (!isMain || !current()) return;
    clearOnDeparture(details?.url || url);
    if (same) return;
    webcardSubframes?.clear();
    // The page left the dashboard: nothing is left to overlay. A reload of the
    // same dashboard (its own boot-id reload included) keeps the probe, which
    // still has to pin the new daemon.
    const host = state.main;
    host.reloadLeave = null;
    if ((host.reloading || host.overlay?.isVisible()) && !host.navigatingFromOverlay &&
        navigation.destination(details?.url || url, state.pin) !== Destination.Dashboard) {
      dropReload(host);
    }
    audioDuckRestore('navigation');
    speechTeardown('navigation');
    if (state.main && state.main.cards) { try { state.main.cards.closeAll(); } catch {} }
  });
  contents.on('did-finish-load', () => {
    if (!current()) return;
    clearOnDeparture(urlOf(contents));
    if (state.main.connectAfterLocal) {
      state.main.connectAfterLocal = false;
      if (navigation.destination(urlOf(contents), state.pin) === Destination.Local) connect('connect');
    }
    if (!state.pendingNotice) return;
    const url = urlOf(contents);
    if (navigation.destination(url, state.pin) !== Destination.Dashboard) return;
    const notice = state.pendingNotice;
    state.pendingNotice = null;
    presentNotice(contents, notice);
  });
}

function presentNotice(contents, notice) {
  setTitle(notice.title);
  if (typeof showDaemonNotice !== 'function') return;
  try {
    showDaemonNotice(contents, state.pin, notice.reason, notice.fallback, locale());
  } catch (error) {
    log(`Could not show the daemon notice: ${error && error.message ? error.message : error}`);
  }
}

function speechTeardown(reason) {
  if (bridges && typeof bridges.speechTeardown === 'function') return bridges.speechTeardown(reason);
  if (speech) speech.teardown(reason);
  return undefined;
}

function audioDuckRestore(reason) {
  try {
    if (bridges && typeof bridges.audioDuckRestore === 'function') bridges.audioDuckRestore(reason);
    else if (audioDuck) audioDuck.restore();
  } catch {}
}

function onSuspend() {
  audioDuckRestore('suspend');
}

// ---- connection (shell.rs) -------------------------------------------------

function loadLocal(page) {
  const contents = mainContents();
  if (!contents) return;
  state.main.dashboardReady = false;
  contents.loadURL(navigation.localView(page)).catch(() => {});
}

// Keep an invalidated attempt as an updater drain barrier. A fresh Retry
// must also wait for RuntimeManager to release its single-flight promise.
function invalidateConnection() {
  if (state.connecting) state.connecting.cancelled = true;
  if (state.main) state.main.reloadPending = false;
  state.recoveryDeferred = false;
  state.pendingNotice = null;
}

function clearCrashRecovery() {
  const host = state.main;
  if (!host) return;
  host.crashes.length = 0;
  if (!host.crashRecovery) return;
  host.crashRecovery = null;
  localPages?.showRecovery(null);
}

function latchCrashRecovery(details, incident) {
  const host = state.main;
  dropReload(host);
  const recovery = { payload: crash.crashPayload(details, paths.crashDumps), shown: false, card: null };
  host.crashRecovery = recovery;
  showCrashRecovery();
  incident?.dump.then(name => {
    if (!name || state.main !== host || host.crashRecovery !== recovery) return;
    recovery.payload = { ...recovery.payload, latestDump: name };
    showCrashRecovery();
  }).catch(() => {}); // A diagnostic update must never disrupt recovery.
}

function showCrashRecovery() {
  if (state.quitting || state.finalized || updater?.installing || !mainHandle() || !mainContents()) return;
  const recovery = state.main.crashRecovery;
  if (recovery.shown) {
    // showRecovery records the payload even before the local page finishes
    // loading. Refresh only that same card, without requesting another load.
    if (recovery.card && localPages.failure() === recovery.card && recovery.card.latestDump !== recovery.payload.latestDump) {
      recovery.card = localPages.showRecovery(recovery.payload);
    }
    return;
  }
  recovery.shown = true;
  setTitle(policy.localTitle(navigation.CONNECT_VIEW, {}, locale()));
  recovery.card = localPages?.showRecovery(recovery.payload);
  loadLocal(navigation.CONNECT_VIEW);
}

function retry(intent = 'connect') {
  clearCrashRecovery();
  return connect(intent === 'replace' ? 'replace' : 'connect', { reload: true });
}

function connectionBlocked() {
  return state.quitting || state.finalized || !!state.main?.crashRecovery;
}

function connect(intent, { reload = false } = {}) {
  if (connectionBlocked() || !runtime) return Promise.resolve({ ok: false, error: 'unavailable' });
  webcardSubframes?.clear();
  const host = state.main;
  // Any other connect replaces the overlay's own reconnect.
  dropReload(host);
  if (host && reload) host.reloadPending = true;
  if (updater?.installing) {
    state.recoveryDeferred = true;
    return waitForConnection() || Promise.resolve({ ok: false, error: 'installing' });
  }
  const previous = state.connecting;
  if (previous && !previous.cancelled) return previous.promise;
  const attempt = { cancelled: false };
  state.connecting = attempt;
  const current = () => !attempt.cancelled && !connectionBlocked() && host === state.main &&
    (!host || (mainHandle() && mainContents()));
  setTitle(policy.mainTitleConnecting ? policy.mainTitleConnecting(locale()) : policy.MAIN_TITLE_CONNECTING);
  if (localPages) { try { localPages.showRecovery(null); } catch {} }
  attempt.promise = (async () => {
    try {
      if (previous) await previous.promise;
      if (!current()) return { ok: false };
      const result = intent === 'recover' ? await runtime.recover() : await runtime.connect(intent);
      if (!current()) return { ok: false };
      if (updater?.installing) {
        state.recoveryDeferred = true;
        return { ok: false };
      }
      attach(result, { reload: host?.reloadPending });
      return { ok: true };
    } catch (error) {
      if (current()) {
        if (updater?.installing) state.recoveryDeferred = true;
        else showFailure(error);
      }
      return { ok: false, error: error && error.message ? error.message : String(error) };
    } finally {
      if (state.connecting === attempt) state.connecting = null;
      confirmHealthy();
    }
  })();
  return attempt.promise;
}

function recover({ reload = false, reconnect = false } = {}) {
  if (connectionBlocked()) return waitForConnection();
  // A renderer loss alone does not spend a daemon recovery slot. After a
  // drain, however, even a non-null pin can refer to the stopped daemon.
  if (reload && !reconnect && !state.connecting && !updater?.installing && runtime && mainContents()) {
    const pin = runtime.pinned();
    if (pin) {
      attach({ ...pin, keepDocument: true }, { reload: true });
      return Promise.resolve({ ok: true });
    }
  }
  return connect('recover', { reload });
}

function resumeRecovery({ failed, drainAttempted }) {
  if (!failed) {
    invalidateConnection();
    clearCrashRecovery();
    return;
  }
  if (state.quitting || state.finalized) return;
  if (state.main?.crashRecovery) {
    showCrashRecovery();
    return;
  }
  const needed = state.recoveryDeferred || drainAttempted;
  state.recoveryDeferred = false;
  if (needed) return recover({ reload: state.main?.reloadPending, reconnect: drainAttempted });
}

function waitForConnection() {
  return state.connecting?.promise || null;
}

function attach(result, { reload = false } = {}) {
  state.pin = result.origin || navigation.originOf(result.url);
  const notice = policy.connectNotice(result, locale());
  const contents = mainContents();
  if (!contents) return;
  state.main.reloadPending = false;
  const current = urlOf(contents);
  const onDashboard = navigation.destination(current, state.pin) === Destination.Dashboard;
  const target = result.keepDocument && onDashboard ? current : policy.attachTarget(current, result.url);
  const sameDocument = target === current && onDashboard;
  if (sameDocument && !reload) {
    state.pendingNotice = null;
    if (notice) presentNotice(contents, notice);
    else setTitle(policy.TITLE);
    return;
  }
  state.main.dashboardReady = false;
  state.pendingNotice = notice;
  setTitle(notice ? notice.title : policy.TITLE);
  if (sameDocument) {
    try {
      contents.reloadIgnoringCache();
      return;
    } catch (error) {
      log('Renderer reload failed, loading the dashboard', error);
    }
  }
  contents.loadURL(target).catch((error) => {
    // A superseded load (ERR_ABORTED) is not a failure; did-fail-load
    // decides about the rest.
    if (error && error.code !== 'ERR_ABORTED') log(`Could not load the dashboard: ${error.message}`);
  });
}

// A portable update keeps the previous version until the new one has a daemon
// connection and a loaded dashboard at the same time. A connect or recovery
// page, a failed load and a lost daemon do not count.
function confirmHealthy() {
  const host = state.main;
  if (!portable || !host?.dashboardReady || state.connecting || host.reloading || host.lastNavHttpError ||
      connectionBlocked() || !runtime?.pinned() || dashboardUnhealthy()) return;
  portable.healthy();
}

// Before the daemon connects: a portable install confirms, reports and cleans
// up the updates before this start.
function startPortableMaintenance(nonce) {
  if (PLATFORM !== 'win32' || updater?.bundleType !== 'portable') return;
  try {
    portable = optional('portable-sweep')?.startPortableMaintenance({
      execPath: process.execPath, userData: paths.userData, version: app.getVersion(), nonce, log,
      onIncident: (incident) => updater.reportIncident(incident),
    }) || null;
  } catch (error) {
    log(`Portable update maintenance failed: ${error && error.message ? error.message : error}`);
  }
}

function showFailure(error) {
  const page = policy.failurePage(error);
  const payload = (error && error.payload) || {};
  setTitle(policy.localTitle(page, { ...payload, reason: error && error.reason }, locale()));
  // The connect view shows the recorded failure on load (local-pages.cjs).
  if (localPages) { try { localPages.showRecovery(error); } catch {} }
  loadLocal(page);
}

// ---- connection-loss signal --------------------------------------------------
//
// A dashboard request that fails at the socket is the earliest sign of an
// external daemon reload. It only asks the runtime to check the daemon's
// health (nudgeWatch); the check decides. net::ERR_ABORTED is left out on
// purpose: every cancelled request and navigation ends with it.

const NET_RELOAD_ERRORS = new Set([
  'net::ERR_CONNECTION_REFUSED', 'net::ERR_CONNECTION_RESET', 'net::ERR_CONNECTION_CLOSED',
  'net::ERR_CONNECTION_ABORTED', 'net::ERR_EMPTY_RESPONSE', 'net::ERR_SOCKET_NOT_CONNECTED', 'net::ERR_TIMED_OUT',
]);
const LOOPBACK_REQUESTS = { urls: ['http://127.0.0.1:*/*', 'http://localhost:*/*', 'http://[::1]:*/*'] };
let lossWatch = null; // { host, webRequest } holding the session's one listener

function onRequestError(details) {
  if (state.finalized || state.quitting || state.connecting || connectionBlocked() || !state.pin ||
      state.main?.reloading || !NET_RELOAD_ERRORS.has(details?.error) ||
      navigation.originOf(details?.url || '') !== state.pin) return;
  runtime?.nudgeWatch?.();
}

function watchConnectionLoss(host) {
  unwatchConnectionLoss();
  try {
    const webRequest = host.contents.session?.webRequest;
    if (typeof webRequest?.onErrorOccurred !== 'function') return;
    webRequest.onErrorOccurred(LOOPBACK_REQUESTS, onRequestError);
    lossWatch = { host, webRequest };
  } catch (error) {
    log(`Could not watch for failed dashboard requests: ${error && error.message ? error.message : error}`);
  }
}

// With a host, only while it still holds the listener: windows share the
// session, and a reopened one has taken it over before the old one closes.
function unwatchConnectionLoss(host = null) {
  if (!lossWatch || (host && lossWatch.host !== host)) return;
  const { webRequest } = lossWatch;
  lossWatch = null;
  try { webRequest.onErrorOccurred(null); } catch {}
}

// ---- daemon reload overlay (261227) ------------------------------------------
//
// A daemon that went away under a healthy dashboard keeps the page and covers
// it with reload-overlay.cjs while RuntimeManager's probe follows the
// successor. host.reloading is true from 'lost' until the page is attached
// again, the user leaves, or another connect takes over (dropReload).

const portOf = (origin) => Number(navigation.parse(origin)?.port) || null;

function clearReload(host) {
  host.reloading = false;
  host.reloadOrigin = null;
  host.pendingOriginTarget = null;
  host.reloadResult = null;
}

// Gives the reload up. Answers the connect it leaves running (a Retry or the
// probe's own recover), for the updater's drain barrier, or null.
function dropReload(host) {
  if (!host) return null;
  host.reloadLeave = null;
  host.connectAfterLocal = false;
  if (!host.reloading && !host.overlay?.isVisible()) return null;
  clearReload(host);
  let recovering = null;
  try { recovering = runtime?.stopReloadProbe?.() || null; } catch {}
  try { host.overlay?.hide(); } catch {}
  return host.reloadRetry || recovering;
}

function disposeReloadOverlay(host) {
  if (!host) return;
  dropReload(host);
  const overlay = host.overlay;
  host.overlay = null;
  try { overlay?.dispose(); } catch {}
}

// Whether 'lost' was taken over by the overlay; false leaves it to recover().
function startReload() {
  const host = state.main;
  if (!host?.overlay || typeof runtime.startReloadProbe !== 'function' || state.connecting || updater?.installing ||
      dashboardUnhealthy()) return false;
  if (!host.overlay.show({ mode: 'reloading', stage: null, seq: null, total: null })) return false;
  clearReload(host);
  host.reloading = true;
  host.reloadOrigin = state.pin;
  host.reloadSeq++;
  runtime.startReloadProbe({ lastPort: portOf(state.pin) });
  return true;
}

function showReloadState(host, next) {
  if (host.overlay.isVisible()) host.overlay.update(next);
  else host.overlay.show(next);
}

// An install owns the daemon now; resumeRecovery reconnects if it fails.
function deferReload(host) {
  const pending = dropReload(host);
  state.recoveryDeferred = true;
  return pending;
}

// One result at a time: a second draft check on the same page would record its
// inert state as the page's own. A newer result replaces the waiting one.
async function finishReloadOverlay(host, result) {
  if (!host || host !== state.main || !host.reloading || connectionBlocked()) return;
  host.reloadResult = result;
  if (host.reloadFinishing) return;
  host.reloadFinishing = true;
  try {
    while (host.reloadResult) {
      const next = host.reloadResult;
      host.reloadResult = null;
      await settleReload(host, next);
    }
  } finally {
    host.reloadFinishing = false;
  }
}

async function settleReload(host, result) {
  if (updater?.installing) { deferReload(host); return; }
  const prevOrigin = host.reloadOrigin || state.pin;
  const nextOrigin = result.origin || navigation.originOf(result.url);
  if (!prevOrigin || nextOrigin === prevOrigin) {
    clearReload(host);
    // The page's own boot-id reload keeps its drafts; only a page that died
    // or failed to load, or committed a 5xx response, meanwhile is reloaded here.
    attach({ ...result, keepDocument: true }, { reload: host.loadFailed || host.rendererGone || host.lastNavHttpError });
    host.overlay?.hide();
    confirmHealthy();
    return;
  }
  // state.pin stays on the old origin until the page really moves, so the
  // loaded page is still recognized as the dashboard while it is held.
  const seq = host.reloadSeq;
  let status = 'unavailable';
  if (host.guardPending) {
    status = 'veto'; // a Leave/Stay question about this page is already open
  } else {
    host.guardPending = true;
    try {
      if (typeof exitCtl?.draftReadyStatus === 'function') {
        status = await exitCtl.draftReadyStatus({ origin: prevOrigin, timeoutMs: RELOAD_ORIGIN_DRAFT_TIMEOUT_MS });
      }
    } catch (error) {
      log(`Changed-origin draft check failed: ${error && error.message ? error.message : error}`);
    } finally {
      host.guardPending = false;
    }
    const superseded = host !== state.main || !host.reloading || host.reloadSeq !== seq || connectionBlocked();
    if (superseded || updater?.installing) {
      closeModule?.releaseDocument?.(host.contents);
      if (!superseded) deferReload(host);
      return;
    }
    if (status === 'veto') closeModule?.releaseDocument?.(host.contents);
  }
  if (status === 'veto') {
    host.pendingOriginTarget = result;
    host.overlay?.show({ mode: 'draft-veto', stage: null, seq: null, total: null, canReloadNow: true, canConnectView: true });
    log('Changed-origin reload held: unsaved draft veto');
    return;
  }
  if (status !== 'ready') {
    log('Changed-origin draft check unavailable or timed out; navigating to new origin');
    exitCtl?.releaseDrafts?.({ requester: 'page' });
  }
  navigateReload(host, result);
}

// The page may still veto the move and the user answer Stay: resumeReload then
// takes it back to the origin it is on. A navigation that starts clears this.
function navigateReload(host, result) {
  const prevOrigin = host.reloadOrigin || state.pin;
  const nextOrigin = result.origin || navigation.originOf(result.url);
  clearReload(host);
  if (prevOrigin && prevOrigin !== nextOrigin) host.reloadLeave = { origin: prevOrigin, pending: result };
  host.navigatingFromOverlay = true;
  try {
    host.overlay?.hide();
    attach({ ...result, keepDocument: false }, { reload: false });
  } finally {
    host.navigatingFromOverlay = false;
  }
}

function handleReloadOverlayAction(host, action) {
  if (!host || host !== state.main || !host.overlay?.isVisible() || connectionBlocked()) return undefined;
  if (action === 'retry') return retryReload(host);
  if (action === 'connect-view') return leaveReload(host);
  if (action === 'reload-now' && host.pendingOriginTarget) {
    leaveGuard?.markLeave(host.contents); // the overlay already named the unsaved changes
    navigateReload(host, host.pendingOriginTarget);
  }
  return undefined;
}

// Retry reconnects at once, launching a daemon if none runs. It calls the
// runtime directly: connect() would replace the dashboard with the connect
// view on failure, and the overlay must keep it.
function retryReload(host) {
  if (host.reloadRetry || host.reloadFinishing || updater?.installing) return host.reloadRetry || undefined;
  if (host.pendingOriginTarget) return finishReloadOverlay(host, host.pendingOriginTarget);
  runtime?.stopReloadProbe?.();
  const seq = host.reloadSeq;
  const current = () => host === state.main && host.reloading && host.reloadSeq === seq && !connectionBlocked();
  const mirror = (progress) => {
    if (progress && current()) host.overlay.update({ mode: 'reloading', stage: progress.stage, seq: progress.seq, total: progress.total });
  };
  host.overlay.update({ mode: 'reloading', stage: null, seq: null, total: null });
  runtime.on('startup-progress', mirror);
  const attempt = (async () => {
    let result;
    try {
      result = await runtime.connect('connect');
    } catch (error) {
      if (!current()) return;
      const reason = (error && error.message) || 'retry-failed';
      log(`Reload retry failed: ${reason}`);
      showReloadState(host, { mode: 'failed', stage: null, seq: null, total: null, reason });
      runtime.startReloadProbe?.({ lastPort: portOf(host.reloadOrigin || state.pin), passiveOnly: true });
      return;
    } finally {
      runtime.removeListener('startup-progress', mirror);
      host.reloadRetry = null;
    }
    if (current()) await finishReloadOverlay(host, result);
  })();
  host.reloadRetry = attempt;
  return attempt;
}

// To the connect view. The page may still answer Stay to its unsaved-changes
// question; resumeReload then puts the overlay back over it.
function leaveReload(host) {
  const pending = host.pendingOriginTarget;
  const origin = host.reloadOrigin || state.pin;
  const failure = runtime?.failure?.() || null;
  dropReload(host);
  host.reloadLeave = { origin, pending };
  // A healthy daemon is already pinned then, which fences the connect view's
  // own actions: it only passes through on the way to that daemon.
  host.connectAfterLocal = !!pending;
  if (failure) {
    showFailure({ payload: failure, diagnostics: failure, reason: failure.reason });
    return;
  }
  setTitle(policy.localTitle(navigation.CONNECT_VIEW, {}, locale()));
  // Without a recorded failure the view would show an endless connecting state.
  if (!pending) { try { localPages?.showRecovery(t('reloadOverlay.failedTitle')); } catch {} }
  loadLocal(navigation.CONNECT_VIEW);
}

function resumeReload(contents) {
  const host = state.main;
  const leave = host?.reloadLeave;
  if (!leave || contents !== host.contents || connectionBlocked()) return;
  dropReload(host);
  // navigateReload had moved the pin; the page that stays is on the old origin.
  if (leave.origin) state.pin = leave.origin;
  setTitle(policy.TITLE);
  host.reloading = true;
  host.reloadOrigin = leave.origin;
  host.pendingOriginTarget = leave.pending;
  host.overlay?.show({ mode: leave.pending ? 'draft-veto' : 'failed', stage: null, seq: null, total: null });
  if (!leave.pending) runtime.startReloadProbe?.({ lastPort: portOf(leave.origin), passiveOnly: true });
}

// ---- renderer freeze recovery (261224) ---------------------------------------

function dashboardUnhealthy() {
  const host = state.main, contents = mainContents();
  if (!contents) return false;
  return host.unresponsive || host.rendererGone || host.loadFailed || !!host.crashRecovery ||
    navigation.destination(urlOf(contents), state.pin) !== Destination.Dashboard;
}

// The one healthy-state guard path (7348)/(8149): menu Reload / Force Reload
// on the main dashboard, tray Force Reload and healthy Reopen Window. The
// page is asked for its drafts first (close.cjs draftReady: inert while
// waiting, released again when not ready; local pages answer true); any
// answer but true asks Leave/Stay natively (8151). Leave marks the contents
// so the page's own beforeunload veto proceeds without a second dialog
// (8152). Every exit that does not proceed releases the document and logs
// one line (8153). Unhealthy recovery never comes through here.
async function healthyGuarded(action) {
  const host = state.main, contents = mainContents();
  if (!host || !contents || state.quitting || state.finalized) return;
  const proceed = () => {
    try {
      if (action === 'reopen') reopenMainWindow();
      else if (action === 'force-reload') contents.reloadIgnoringCache();
      else contents.reload();
      return true;
    } catch (error) {
      leaveGuard?.clear(contents);
      log(`Healthy ${action} failed: ${error && error.message ? error.message : error}`);
      return false;
    }
  };
  if (!exitCtl || typeof exitCtl.draftReady !== 'function') return void proceed();
  if (host.guardPending) {
    log(`Healthy ${action} ignored: a draft check is already pending`);
    return;
  }
  host.guardPending = true;
  const abandoned = () => {
    if (state.main !== host) return 'the window was replaced';
    if (state.quitting || state.finalized) return 'the app is quitting';
    if (!alive(contents) || mainContents() !== contents) return 'the page is gone';
    return null;
  };
  // reason: the one log line of a non-proceeding exit (null: already logged).
  let settled = false, reason = null;
  try {
    let ready = false;
    try {
      ready = (await exitCtl.draftReady({ requester: 'page' })) === true;
    } catch (error) {
      log(`Healthy ${action}: the draft check failed: ${error && error.message ? error.message : error}`);
    }
    reason = abandoned();
    if (reason) return;
    // A renderer that turned unhealthy meanwhile goes to the unhealthy
    // recovery, which never asks (7348).
    const handOff = () => {
      host.guardPending = false;
      settled = true;
      try { exitCtl.releaseDrafts({ requester: 'page' }); } catch {}
      log(`Healthy ${action} handed to recovery: the dashboard turned unhealthy`);
      recoverMain(action);
    };
    if (dashboardUnhealthy()) return handOff();
    if (!ready) {
      // Reveal the page first: the dialog is parented to the main window, and
      // a darwin sheet on a tray-hidden window never shows (the request would
      // pend unseen). Stay then leaves the page visible with its draft state.
      if (state.main === host) restoreMain();
      const leave = leaveGuard ? await leaveGuard.confirm(contents, { action }) : false;
      if (!leaveGuard) reason = 'drafts not saved and the leave guard is unavailable';
      if (!leave) return;
      reason = abandoned();
      if (reason) return;
      if (dashboardUnhealthy()) return handOff();
      leaveGuard.markLeave(contents);
    }
    settled = proceed();
  } catch (error) {
    reason = `failed: ${error && error.message ? error.message : error}`;
  } finally {
    host.guardPending = false;
    if (!settled) {
      try { exitCtl.releaseDrafts({ requester: 'page' }); } catch {}
      if (reason) log(`Healthy ${action} cancelled: ${reason}`);
    }
  }
}

function recoverMain(action) {
  if (action === 'reopen') {
    if (state.main?.guardPending) {
      log('Healthy reopen ignored: a draft check is already pending');
      return;
    }
    return mainContents() && !dashboardUnhealthy() ? void healthyGuarded('reopen') : reopenMainWindow();
  }
  const host = state.main, contents = mainContents();
  if (!contents || state.quitting || state.finalized) return;
  if (host.unresponsive) killAndReload(host);
  else if (host.crashRecovery || navigation.destination(urlOf(contents), state.pin) !== Destination.Dashboard) retry();
  else if (host.rendererGone || host.loadFailed) recover({ reload: true });
  else void healthyGuarded(action === 'force-reload' ? 'force-reload' : 'reload');
}

// (7349) Reload in a fresh renderer: the hung one is killed first and its
// render-process-gone consumes userKill.
function killAndReload(host) {
  host.watch.cancel();
  host.userKill = true;
  try {
    host.contents.forcefullyCrashRenderer();
  } catch (error) {
    host.userKill = false;
    log('Could not stop the renderer', error);
    recover({ reload: true });
  }
}

async function promptUnresponsive(host, signal) {
  const live = () => !state.quitting && !state.finalized && state.main === host && alive(host.window);
  if (!live()) return Choice.WAIT;
  const { response } = await dialog.showMessageBox(host.window, {
    type: 'warning', title: t('recovery.unresponsive.title'), message: t('recovery.unresponsive.message'),
    detail: t('recovery.unresponsive.detail'),
    buttons: [t('recovery.unresponsive.keepWaiting'), t('recovery.unresponsive.forceReload'), t('recovery.unresponsive.reopenWindow')],
    defaultId: 0, cancelId: 0, noLink: true, signal,
  });
  if (!live()) return Choice.WAIT;
  return response === 1 ? Choice.FORCE_RELOAD : response === 2 ? Choice.REOPEN : Choice.WAIT;
}

// (7362) A fresh main window against the live daemon; never runtime.recover().
function reopenMainWindow() {
  const old = state.main;
  if (!old || !alive(old.window)) return restoreMain();
  if (state.quitting || state.finalized) return;
  let bounds = null, maximized = false, fullScreen = false;
  try {
    bounds = typeof old.window.getNormalBounds === 'function' ? old.window.getNormalBounds() : old.window.getBounds();
  } catch {}
  try { maximized = old.window.isMaximized(); } catch {}
  try { fullScreen = old.window.isFullScreen(); } catch {}
  // The strip owns global ipcMain.handle channels: release them before the
  // new window registers its own.
  if (old.strip) { try { old.strip.dispose(); } catch {} old.strip = null; }
  if (old.cards) { try { old.cards.closeAll(); } catch {} }
  disposeReloadOverlay(old);
  clearCrashRecovery();
  invalidateConnection();
  const host = createMainWindow({ bounds, maximized, fullScreen });
  old.watch.dispose();
  try { old.window.destroy(); } catch (error) { log('Could not destroy the old window', error); }
  if (localPages) { try { localPages.watch(); } catch {} }
  try { host.window.show(); host.window.focus(); } catch {}
  const pin = runtime?.pinned();
  if (pin && !updater?.installing && !state.connecting) attach({ ...pin, keepDocument: true }, { reload: true });
  else connect('connect', { reload: true });
}

// (7361) Tray recovery never reaches exitCtl.exit / quitNow or the daemon.
function trayRecover(kind) {
  if (!mainHandle() || !mainContents()) return restoreMain();
  if (kind === 'reopen-window') return recoverMain('reopen');
  restoreMain();
  recoverMain('force-reload');
}

async function copyLoginLink() {
  let link = null;
  try { link = await runtime.loginLink(urlOf(mainContents())); } catch {}
  if (typeof link === 'string' && link) {
    clipboard.writeText(link);
    setTitle(t('main.loginCopied'));
    return true;
  }
  setTitle(t('main.loginCopyFailed'));
  return false;
}

// ---- menus (main.rs on_menu_event / menu_action) ---------------------------

function menuAction(id, focused) {
  const tray = trayMenu.action(id);
  if (tray) {
    if (tray.kind === 'show') restoreMain();
    else if (tray.kind === 'check-updates') menuCheck();
    else if (tray.kind === 'force-reload' || tray.kind === 'reopen-window') trayRecover(tray.kind);
    else if (exitCtl) exitCtl.exit(tray.exit);
    else quitNow();
    return;
  }
  const { MENU } = trayMenu;
  switch (id) {
    case MENU.TRACE_TOGGLE: void toggleTrace(); break;
    case MENU.CHECK_UPDATES: menuCheck(); break;
    case MENU.RELOAD:
    case MENU.FORCE_RELOAD: {
      const window = focused || BrowserWindow.getFocusedWindow?.();
      if (window && !alive(window)) break;
      const secondary = window && window !== state.main?.window;
      if (!secondary && dashboardUnhealthy()) {
        recoverMain(id === MENU.FORCE_RELOAD ? 'force-reload' : 'reload');
        break;
      }
      // Plain CmdOrCtrl+R is unbound from MENU.RELOAD (supersedes 597f56668):
      // native browser views handle plain CmdOrCtrl+R in browser-cards.cjs
      // before-input-event, while CmdOrCtrl+Shift+R and menu-clicked
      // MENU.RELOAD stay here with zero duplicate delivery.
      const card = !secondary && state.main?.cards?.focusedContents();
      const contents = secondary ? window.webContents : card || mainContents();
      if (!contents || contents.isDestroyed()) break;
      // Secondary windows and focused cards reload directly: their page's
      // beforeunload veto alone asks (will-prevent-unload, leave-guard.cjs).
      if (!secondary && !card) void healthyGuarded(id === MENU.FORCE_RELOAD ? 'force-reload' : 'reload');
      else if (id === MENU.FORCE_RELOAD) contents.reloadIgnoringCache();
      else contents.reload();
      break;
    }
    case MENU.ABOUT: showAbout(); break;
    case MENU.RETRY: retry(); break;
    case MENU.REPLACE_DAEMON: connect('replace'); break;
    case MENU.COPY_LOGIN: copyLoginLink(); break;
    case MENU.DEVTOOLS:
    case MENU.DEVTOOLS_F12: {
      if (!devTools) break; // the items are not even built then
      const contents = focused && alive(focused) && focused !== state.main?.window ? focused.webContents : mainContents();
      if (!contents) break;
      devToolsShortcut.toggle(contents);
      break;
    }
    default: {
      const step = zoomStore.stepFromMenuId(id);
      if (step === null || step === undefined) break;
      zoom.change(step, (level) => {
        bridges?.camera.invalidate();
        for (const contents of shellContents()) { try { contents.setZoomFactor(level); } catch {} }
        state.main?.strip?.syncTitlebar();
        if (state.main && state.main.cards) { try { state.main.cards.setZoom(level); } catch {} }
        return true;
      });
    }
  }
}

function menuCheck() {
  if (!updater) return;
  Promise.resolve(updater.menuCheck()).catch((error) => log(`Update check failed: ${error && error.message ? error.message : error}`));
}

// ---- dialogs the updater asks ----------------------------------------------

async function ask(title, message, proceed) {
  const options = { type: 'question', title, message, buttons: [t('common.cancel'), proceed || t('common.ok')], defaultId: 1, cancelId: 0, noLink: true };
  try {
    const answer = state.main && alive(state.main.window)
      ? await dialog.showMessageBox(state.main.window, options)
      : await dialog.showMessageBox(options);
    return answer.response === 1;
  } catch {
    return false;
  }
}

async function tell(type, title, message) {
  const options = { type: type === 'warning' ? 'warning' : 'info', title, message, buttons: [t('common.ok')], defaultId: 0, cancelId: 0, noLink: true };
  try {
    if (state.main && alive(state.main.window)) await dialog.showMessageBox(state.main.window, options);
    else await dialog.showMessageBox(options);
  } catch {}
}

// ---- first-crossing cutover dialogs ---------------------------------------

let cutoverDialog = null;

function revealForDialog() {
  const window = mainHandle();
  if (!window) return null;
  try {
    window.show();
    if (typeof window.isMinimized === 'function' && window.isMinimized()) window.restore();
    window.focus();
  } catch {}
  return window;
}

// Help > About: the dashboard's Settings -> About when a healthy dashboard
// is attached (this is a daemon route, so it loads under the pin, not through
// loadLocal's bundled pages); otherwise the packaged notices file.
function showAbout() {
  const contents = mainContents();
  if (state.pin && contents && !dashboardUnhealthy()) {
    revealForDialog();
    contents.loadURL(about.aboutUrl(state.pin)).catch((error) => {
      if (error && error.code !== 'ERR_ABORTED') log(`Could not open About: ${error.message}`);
    });
    return;
  }
  const file = about.noticesPath({ isPackaged: app.isPackaged, resourcesPath: process.resourcesPath, existsSync: nodeFs.existsSync });
  if (!file) { log('About: THIRD_PARTY_NOTICES.md not found'); return; }
  Promise.resolve(shell.openPath(file)).then((failure) => {
    if (failure) log(`About: could not open ${file}: ${failure}`);
  }).catch((error) => log(`About: could not open ${file}: ${error && error.message ? error.message : error}`));
}

function confirmCutoverStopHolders(context = {}) {
  const target = (context && typeof context.target === 'string' && context.target) ||
    (context && typeof context.targetVersion === 'string' && context.targetVersion) ||
    (() => { try { return app.getVersion(); } catch { return ''; } })();
  const prev = (context && typeof context.prev === 'string' && context.prev) ||
    (context && typeof context.prevVersion === 'string' && context.prevVersion) || '';
  const attempt = state.connecting || null;
  if (attempt && cutoverDialog && cutoverDialog.attempt === attempt) return cutoverDialog.promise;
  const promise = (async () => {
    const parent = revealForDialog();
    const options = { type: 'warning', title: t('cutover.consent.title'),
      message: prev ? t('cutover.consent.message', { target, prev }) : t('cutover.consent.messageNoPrev', { target }),
      buttons: [t('common.cancel'), t('common.stopSessionsAndUpgrade')], defaultId: 0, cancelId: 0, noLink: true };
    try {
      const answer = parent ? await dialog.showMessageBox(parent, options) : await dialog.showMessageBox(options);
      return !!answer && answer.response === 1;
    } catch {
      return false;
    }
  })();
  if (attempt) cutoverDialog = { attempt, promise };
  return promise;
}

async function confirmRemoteLockRescue(prompt) {
  const parent = revealForDialog();
  const options = { type: 'warning', title: t('remote.rescue.title'), message: remoteLockRescueMessage(prompt, locale()),
    buttons: [t('common.cancel'), t('common.continue')], defaultId: 0, cancelId: 0, noLink: true };
  try {
    const answer = parent ? await dialog.showMessageBox(parent, options) : await dialog.showMessageBox(options);
    return !!answer && answer.response === 1;
  } catch {
    return false;
  }
}

// The extreme-exception dialog: shown only after the consented
// automatic ladder is OS-refused. Sanitized sub-reason and survivor
// PID/image lines only (built by RuntimeManager from the closed-set
// helper diagnostics); the explicit force-stop action is never OK-only
// and Cancel keeps the current state without quitting silently.
let cutoverForceDialog = null;
function confirmCutoverForceStop(context = {}) {
  const attempt = state.connecting || null;
  if (attempt && cutoverForceDialog && cutoverForceDialog.attempt === attempt) return cutoverForceDialog.promise;
  const promise = (async () => {
    const parent = revealForDialog();
    const survivors = context && Array.isArray(context.survivors) ? context.survivors : [];
    const survivorText = survivors.length
      ? survivors.map(s => t('cutover.forceRetry.survivorLine', { image: s.image, pid: s.pid })).join('\n')
      : t('cutover.forceRetry.survivorsNone');
    const options = { type: 'warning', title: t('cutover.forceRetry.title'),
      message: t('cutover.forceRetry.message', {
        reason: (context && typeof context.subReason === 'string' && context.subReason) || 'termination_failed',
        survivors: survivorText,
      }),
      buttons: [t('common.cancel'), t('common.forceStopAllWerkschaftRetry')], defaultId: 0, cancelId: 0, noLink: true };
    try {
      const answer = parent ? await dialog.showMessageBox(parent, options) : await dialog.showMessageBox(options);
      return !!answer && answer.response === 1;
    } catch {
      return false;
    }
  })();
  if (attempt) cutoverForceDialog = { attempt, promise };
  return promise;
}

// ---- startup ---------------------------------------------------------------

// package.json `werkschaft`: the build-time updater settings (Tauri baked
// them into the binary; E2 packaging writes them here).
function packageUpdater() {
  try {
    const pkg = JSON.parse(nodeFs.readFileSync(nodePath.join(__dirname, '..', 'package.json'), 'utf8'));
    const meta = pkg.werkschaft || {};
    return { pubkey: typeof meta.updatePubkey === 'string' ? meta.updatePubkey : '', evaluation: meta.evaluation === true, shellRevision: meta.shellRevision };
  } catch {
    return { pubkey: '', evaluation: false };
  }
}

// The dashboard top frame of the main window at the pinned origin.
function isDashboardSender(event) {
  const frame = event && event.senderFrame;
  if (!frame || !mainContents() || event.sender !== mainContents()) return false;
  return policy.isDashboardFrame({ isMainWindow: true, isMainFrame: !frame.parent, frameUrl: frame.url, pin: state.pin });
}

const isAudioDuckSender = (event) => isCaptureSender(event);

function isCaptureSender(event) {
  const frame = event?.senderFrame;
  if (!frame || !alive(event.sender) || frame !== event.sender.mainFrame) return false;
  return policy.isAudioDuckFrame({
    isMainWindow: event.sender === mainContents(),
    isSecondaryWindow: [...state.secondaries].some(w => alive(w) && w.webContents === event.sender),
    isMainFrame: !frame.parent, frameUrl: frame.url, pin: state.pin,
  });
}

function registerLocalPreload(ses) {
  if (!nodeFs.existsSync(LOCAL_PRELOAD)) return;
  try {
    if (typeof ses.registerPreloadScript === 'function') {
      ses.registerPreloadScript({ type: 'frame', id: 'werkschaft-local-pages', filePath: LOCAL_PRELOAD });
    } else {
      ses.setPreloads([...ses.getPreloads(), LOCAL_PRELOAD]);
    }
  } catch (error) {
    log(`Could not register the local page preload: ${error && error.message ? error.message : error}`);
  }
}

function installPermissions(ses) {
  ses.setPermissionRequestHandler((contents, permission, callback, details = {}) => {
    const requestingUrl = details.requestingUrl || urlOf(contents);
    callback(shellContents().includes(contents)
      && policy.permissionAllowed({ permission, mediaTypes: details.mediaTypes, requestingUrl, pin: state.pin }));
  });
  ses.setPermissionCheckHandler((contents, permission, requestingOrigin, details = {}) => {
    if (contents && !shellContents().includes(contents)) return false;
    return policy.permissionCheckAllowed({
      permission, mediaType: details.mediaType, requestingOrigin: requestingOrigin || details.requestingUrl, pin: state.pin,
    });
  });
  if (typeof ses.setDevicePermissionHandler === 'function') ses.setDevicePermissionHandler(() => false);
}

async function start() {
  // Consumed before anything is launched, so no child inherits it.
  const bootNonce = process.env[BOOT_NONCE];
  delete process.env[BOOT_NONCE];
  const ses = session.defaultSession;
  const updaterSettings = packageUpdater();
  devTools = policy.devToolsAllowed();
  if (PLATFORM === 'darwin' && typeof app.setAboutPanelOptions === 'function') app.setAboutPanelOptions(about.aboutPanelOptions({ version: app.getVersion() }));
  navigation.setLocalBase(pathToFileURL(UI_DIR).href);
  zoom = zoomStore.openZoom({ file: paths.zoom, log });
  speech = loadSpeech({ resourcesDir: app.isPackaged ? process.resourcesPath : undefined, platform: PLATFORM, log });
  audioDuck = loadAudioDuck({ resourcesDir: app.isPackaged ? process.resourcesPath : undefined, platform: PLATFORM, log });
  if (powerMonitor) powerMonitor.on('suspend', onSuspend);
  const resourcesDir = app.isPackaged ? process.resourcesPath : nodePath.join(__dirname, '..');

  const runtimeModule = optional('runtime-manager');
  if (runtimeModule) {
    runtime = new runtimeModule.RuntimeManager({
      paths, resourcesDir, apiVersion: identity.SHELL_API_VERSION, shellVersion: app.getVersion(),
      homedir: os.homedir(), log, logPath: log.path,
      serviceFetch: (daemon, body) => daemon.runtimeFetch(body),
      setCookie: async (cookie) => { await ses.cookies.set(policy.cookieDetails(cookie)); return true; },
      locale,
      confirmCutoverStopHolders,
      confirmCutoverForceStop,
      confirmRemoteLockRescue,
    });
    webcardSubframes = require('./webcard-subframe.cjs').installWebcardSubframes({
      ipcMain, runtime, dialog, getMainWindow: mainHandle, getPin: () => state.pin, isDashboardSender,
      isBlocked: () => connectionBlocked() || !!state.connecting || !!state.main?.reloading || !!updater?.installing,
    });
  }
  reloadOverlayModule = optional('reload-overlay');
  closeModule = optional('close');
  if (closeModule) {
    exitCtl = closeModule.createExitController({
      app, dialog, getWindows: allHandles, getMainWindow: mainHandle, runtime, log, quit: quitNow, setTitle, locale,
    });
  }
  const leaveModule = optional('leave-guard');
  if (leaveModule) {
    leaveGuard = leaveModule.createLeaveGuard({
      dialog, t, log: (line) => log(line),
      parentFor: (contents) => {
        try { return BrowserWindow.fromWebContents?.(contents) || mainHandle(); } catch { return mainHandle(); }
      },
      // A Stay must never leave a page inert from an earlier draft handshake.
      release: (contents) => {
        if (typeof closeModule?.releaseDocument === 'function') closeModule.releaseDocument(contents);
        resumeReload(contents);
      },
    });
  }
  const updaterModule = optional('shell-updater');
  if (updaterModule) {
    // Node's fetch on purpose, not Electron's net.fetch: the feed follows
    // GitHub's asset redirects itself with redirect: 'manual' (https-only, at
    // most 5 hops), and net.fetch rejects an unfollowed 3xx ("Redirect was
    // cancelled") instead of returning it. RuntimeManager's loopback /health
    // calls stay on Node's fetch too.
    updater = new updaterModule.ShellUpdater({
      paths, shellVersion: app.getVersion(), log, ...updaterSettings, ask, tell, quit: quitNow, locale,
      runtimeUpdate: (target) => runtime ? runtime.checkForUpdate(target) : Promise.resolve(null),
      // app.relaunch queues the new copy for after quit, so it never meets
      // the old instance's single-instance lock (open -n can).
      relaunch: () => app.relaunch(),
      // Chromium's processes only: they end with the app. A Pi child runs from
      // the same executable but belongs to the daemon and is not listed.
      updaterPids: () => app.getAppMetrics().map((metric) => metric.pid),
      exiting: () => state.quitting || state.finalized,
      draftReady: (options) => (exitCtl ? exitCtl.draftReady(options) : Promise.resolve(true)),
      releaseDrafts: (options) => { if (exitCtl) exitCtl.releaseDrafts(options); },
      // Called once `installing` is set: the reload probe must not launch a
      // daemon under the install, and its running connect is drained too.
      waitForConnection: () => {
        const reload = state.main?.reloading ? deferReload(state.main) : null;
        return reload ? Promise.all([waitForConnection(), reload]) : waitForConnection();
      },
    });
    updater.on('install-settled', resumeRecovery);
  }

  const cards = { handle: (op, fields) => (state.main && state.main.cards ? state.main.cards.handle(op, fields) : false) };
  const native = optional('native-bridges');
  if (native) {
    bridges = native.installNativeBridges({
      ipcMain, isDashboardSender, isAudioDuckSender, isCaptureSender, getMainWindow: mainHandle, runtime, updater, cards, speech, audioDuck,
      Notification, clipboard, ClipboardItem, shell, dialog, nativeImage, app, dock: app.dock, platform: PLATFORM, aumid: identity.AUMID, paths, log,
      timers: { setTimeout, clearTimeout }, iconPath: ICON,
      traceCapture: { status: () => traceCapture?.status() ?? null, toggle: toggleTrace },
      getWindows: allHandles, getCards: () => state.main?.cards, screen: electron.screen,
      setMeetingRecording: (active, image) => menus?.setRecording(active, image),
      onTheme: (theme) => { if (state.main && state.main.strip) state.main.strip.setTheme(theme); },
      replaceDaemon: () => connect('replace'),
    });
  }
  const downloads = optional('downloads');
  if (downloads) {
    const installedDownloads = downloads.installDownloads({
      session: ses, getPinnedUrl: () => state.pin, app, shell, Notification, platform: PLATFORM,
      aumid: identity.AUMID, paths, log, notifier: bridges && bridges.notifier,
    });
    const trace = optional('trace-capture');
    traceShortcut = optional('trace-shortcut');
    if (trace && traceShortcut && installedDownloads?.reservations &&
        typeof electron.contentTracing?.startRecording === 'function' &&
        typeof electron.contentTracing?.stopRecording === 'function') {
      traceCapture = trace.createTraceCapture({
        contentTracing: electron.contentTracing, app, clipboard,
        reservations: installedDownloads.reservations, onStatus: traceChanged, log,
      });
      traceState = traceCapture.status();
    }
  }
  const local = optional('local-pages');
  if (local) {
    showDaemonNotice = typeof local.showDaemonNotice === 'function' ? local.showDaemonNotice : null;
    localPages = local.installLocalPages({
      ipcMain, getMainWindow: mainHandle, runtime, updater, clipboard, shell, paths, log,
      isCrashRecovery: (contents) => !!contents && !!mainHandle() && contents === mainContents() &&
        !!state.main.crashRecovery && !state.quitting && !state.finalized,
      onRetry: retry, locale,
    });
  }
  registerLocalPreload(ses);
  installPermissions(ses);

  ipcMain.on(DASHBOARD.FRONTEND_BREADCRUMBS, (event, batch) => {
    try {
      if (connectionBlocked() || !isDashboardSender(event) ||
          !isBreadcrumbSender(event, mainContents(), runtime.pinned())) return;
      if (state.main.breadcrumbs.accept(batch) && batch.fatal === true) {
        onRendererIncident(event.sender, { event: 'fatal', view: 'main', id: event.sender.id, reason: 'fatal' });
      }
    } catch {} // Detached frames and malformed IPC cannot disrupt recovery.
  });

  ipcMain.on(DASHBOARD.DASHBOARD_READY, (event, payload) => {
    try {
      if (payload !== undefined || !isDashboardSender(event)) return;
      state.main.dashboardReady = true;
      confirmHealthy();
    } catch (error) {
      log(`Could not confirm the dashboard: ${error && error.message ? error.message : error}`);
    }
  });

  // preload.cjs's synchronous handshake (the Tauri init scripts' gates).
  ipcMain.on(DASHBOARD.INIT, (event) => {
    const frame = event.senderFrame;
    const sender = event.sender;
    let answer = null;
    try {
      answer = policy.initAnswer({
        isMainWindow: sender === mainContents(),
        isSecondaryWindow: [...state.secondaries].some((w) => alive(w) && w.webContents === sender),
        isMainFrame: !!frame && !frame.parent,
        frameUrl: frame ? frame.url : '',
        pin: state.pin,
        caps,
        update: updater && updater.available() ? { channel: updater.channel(), phase: policy.updatePhase(updater) } : null,
      });
    } catch (error) {
      log(`ws:init failed: ${error && error.message ? error.message : error}`);
    }
    event.returnValue = answer;
  });

  menus = trayMenu.installMenus({
    Menu, Tray, nativeImage, platform: PLATFORM, iconPath: nodePath.join(__dirname, '..', 'icons', 'icon.png'),
    initialLabel: updater ? updater.menuLabel() : trayMenu.CHECK_LABEL, onAction: menuAction, log, devTools, locale,
  });
  menus.setTraceState(traceState);
  caps = policy.buildCaps({
    platform: PLATFORM, shellVersion: app.getVersion(), apiVersion: identity.SHELL_API_VERSION, speech: !!speech, audioDuck: Boolean(audioDuck),
    update: !!(updater && updater.available()), tray: !!menus.tray, traceCapture: !!(bridges && traceCapture),
  });

  if (runtime) {
    runtime.on('lost', (reason) => {
      if (!mainContents() || connectionBlocked()) return;
      log(`Connection lost: ${reason}`);
      if (!startReload()) recover();
    });
    runtime.on('reload-state', (next) => {
      const host = state.main;
      if (!host?.reloading || !host.overlay || connectionBlocked()) return;
      if (updater?.installing) { deferReload(host); return; }
      showReloadState(host, next);
    });
    runtime.on('reload-ready', (result) => {
      finishReloadOverlay(state.main, result).catch((error) => {
        log(`Could not finish the reload: ${error && error.message ? error.message : error}`);
      });
    });
    // A pin this window did not ask for (runtime apply, rollback): follow it
    // when the origin moved; the page reconnects on its own otherwise.
    runtime.on('connected', (pin) => {
      if (state.connecting || connectionBlocked() || !mainContents() || !pin) return;
      if (state.main.reloading) { // 'reload-ready' or Retry owns the transition
        if (state.main.pendingOriginTarget) state.main.pendingOriginTarget = pin;
        return;
      }
      if (updater?.installing) {
        state.recoveryDeferred = true;
        return;
      }
      const origin = pin.origin || navigation.originOf(pin.url);
      const moved = origin !== state.pin;
      state.pin = origin;
      const contents = mainContents();
      if (moved && contents) contents.loadURL(policy.attachTarget(urlOf(contents), pin.url)).catch(() => {});
    });
  }
  if (updater) updater.on('menu-label', (label) => menus.relabelUpdate(label));

  startPortableMaintenance(bootNonce);
  createMainWindow();
  if (localPages) { try { localPages.watch(); } catch {} }
  connect('connect').then(() => {
    if (runtime && !state.quitting && !state.finalized) {
      runtime.startWatch();
      runtime.startAutoFetch();
    }
  });
  if (updater) updater.start();
  // Layer 3 leftover sweep (Windows only): never load the module elsewhere,
  // never await it, and swallow logger throws so this stays fire-and-forget.
  if (PLATFORM === 'win32') {
    const report = (message) => { try { log(message); } catch {} };
    try {
      const startupSweep = optional('startup-sweep');
      if (startupSweep && typeof startupSweep.runStartupSweep === 'function') {
        Promise.resolve(startupSweep.runStartupSweep({
          fs: nodeFs, tmpdir: os.tmpdir(), execPath: process.execPath, platform: PLATFORM, log,
        })).then((result) => {
          if (result && (result.removed || result.skipped || result.failed)) {
            report(`Startup leftover sweep: removed=${result.removed} skipped=${result.skipped} failed=${result.failed}`);
          }
        }, (error) => { report(`Startup leftover sweep failed: ${error && error.message ? error.message : error}`); });
      }
    } catch (error) {
      report(`Startup leftover sweep failed: ${error && error.message ? error.message : error}`);
    }
  }
}

// ---- exit ------------------------------------------------------------------

function finalize() {
  if (state.finalized) return;
  state.finalized = true;
  traceCapture?.dispose();
  for (const detach of traceInputs) detach();
  traceInputs.clear();
  invalidateConnection();
  unwatchConnectionLoss();
  disposeReloadOverlay(state.main);
  clearCrashRecovery();
  stopDiagnostics?.();
  audioDuckRestore('shutdown');
  try { if (audioDuck) audioDuck.shutdown(); } catch {}
  try { if (powerMonitor) powerMonitor.removeListener('suspend', onSuspend); } catch {}
  try { if (speech) speech.shutdown(); } catch {}
  try { if (zoom) zoom.finish(); } catch {}
  try { if (portable) portable.stop(); } catch {}
  try { if (updater) updater.stop(); } catch {}
  try { if (runtime) { runtime.stopAutoFetch(); runtime.stopWatch(); } } catch {}
  try { if (bridges) bridges.dispose(); } catch {}
  try { if (menus) menus.destroy(); } catch {}
  try { if (typeof log.close === 'function') log.close(); } catch {}
}

// The exit controller's and the updater's "end the app now".
function quitNow() {
  state.quitting = true;
  if (exitCtl) exitCtl.allowQuit();
  finalize();
  app.exit(0);
}

app.on('before-quit', (event) => {
  if (state.quitting) return;
  if (!exitCtl) {
    state.quitting = true;
    return;
  }
  let prevented = false;
  exitCtl.onBeforeQuit({ preventDefault: () => { prevented = true; event.preventDefault(); } });
  if (!prevented) state.quitting = true;
});
app.on('will-quit', () => finalize());
app.on('activate', () => restoreMain());
// The app lives in the tray; closing its windows never ends it.
app.on('window-all-closed', () => {});
