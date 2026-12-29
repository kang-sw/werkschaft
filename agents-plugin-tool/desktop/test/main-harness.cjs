'use strict';
// Exercise the real main process and IPC handlers without launching Electron.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const Module = require('node:module');
const os = require('node:os');
const path = require('node:path');
const { FakeWindow, FakeWebContents, FakeIpcMain, FakeClock, senderEvent } = require('./e1-fakes.cjs');

const PIN = 'http://127.0.0.1:39417';

async function startApp(ctx, { platform = 'darwin', trayPresent = true, speech = null, audioDuck = null, powerMonitor,
  nativeBridges = false, contentTracing = null, startupSweep = null, clock = new FakeClock(), dialogResponder: initialDialogResponder = null, locale = 'en',
  reloadProbe = false, openExternal = async () => {}, env = {}, bundleType = null, portableSweep = null } = {}) {
  const { EventEmitter } = require('node:events');
  const { installNativeBridges } = require('../electron/native-bridges.cjs');
  const file = require.resolve('../electron/main.cjs'), requireFromMain = Module.createRequire(file);
  const source = fs.readFileSync(file, 'utf8');
  const windows = [], exits = [], logs = [], startup = [], order = [];
  const logWaiters = [];
  const pushLog = (message) => {
    logs.push(message);
    for (let i = logWaiters.length - 1; i >= 0; i--) {
      if (logWaiters[i].predicate(message)) {
        const [waiter] = logWaiters.splice(i, 1);
        waiter.resolve(message);
      }
    }
  };
  // Causal barrier for log lines the app emits after an awaited boundary.
  const waitForLog = (predicate) => {
    const found = logs.find(predicate);
    return found === undefined
      ? new Promise(resolve => logWaiters.push({ predicate, resolve }))
      : Promise.resolve(found);
  };
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-main-'));
  // Keep the first ring even after close. Its idle barrier covers replacement
  // hosts writing to the same log directory.
  let ring;
  ctx.after(async () => {
    hooks.finalize?.();
    await ring?.whenIdle();
    fs.rmSync(root, { recursive: true, force: true });
  });
  const mainProcess = Object.assign(new EventEmitter(), {
    platform, resourcesPath: path.join(root, 'resources'), stderr: { write() {} },
    execPath: path.join(root, 'werkschaft-desktop.exe'), env,
    versions: { electron: '41.0.1', chrome: '146.0.0' },
  });
  const appPaths = new Map([['downloads', root]]);
  let started, exitOptions, cardOptions, appMenu, bridgeOptions;
  const loadCalls = [], restoreReasons = [], startupSweepCalls = [];
  powerMonitor = powerMonitor || new EventEmitter();
  const hooks = {};
  const app = new EventEmitter();
  Object.assign(app, { setName() {}, requestSingleInstanceLock: () => true,
    setPath(key, value) { appPaths.set(key, value); }, getPath: key => appPaths.get(key),
    whenReady() {
      startup.push('ready');
      return { then(fn) { started = Promise.resolve().then(fn); return started; } };
    },
    isPackaged: true, getVersion: () => '1.0.0', getLocale: () => (typeof locale === 'function' ? locale() : locale),
    exit: code => exits.push(code), isReady: () => true, getAppMetrics: () => [{ pid: 4001, type: 'Browser' }, { pid: 4002, type: 'GPU' }],
    setAboutPanelOptions: options => aboutPanelCalls.push(options) });
  class Window extends FakeWindow {
    constructor(options) {
      const contents = new FakeWebContents(); super(contents); windows.push(this);
      this.options = options;
      this.loaded = [];
      this.reloads = [];
      this.kills = 0;
      this.killError = null;
      this.fullScreen = false;
      if (options && Number.isFinite(options.width)) {
        this.bounds = { x: options.x, y: options.y, width: options.width, height: options.height };
      }
      contents.id = windows.length;
      // Tests emit the resulting render-process-gone themselves.
      contents.forcefullyCrashRenderer = () => {
        this.kills++;
        if (this.killError) throw this.killError;
      };
      contents.mainFrame.origin = PIN;
      contents.session = electron.session.defaultSession;
      contents.reloadIgnoringCache = () => this.reloads.push('force');
      contents.reload = () => this.reloads.push('normal');
      contents.setZoomFactor = value => { this.zoom = value; };
      contents.getZoomFactor = () => this.zoom || 1;
      contents.loadURL = async url => { this.loaded.push(url); contents.navigate(url); };
      contents.setWindowOpenHandler = handler => { this.openHandler = handler; };
    }
    loadURL(url) { return this.webContents.loadURL(url); }
    isFullScreen() { return this.fullScreen; }
    setFullScreen(value) { this.fullScreen = !!value; this.calls.push(['setFullScreen', !!value]); }
    getNormalBounds() { return { ...(this.normalBounds || this.bounds) }; }
    hide() { this.calls.push(['hide']); }
    getBounds() { return { ...this.bounds }; }
    setBounds(bounds) { this.bounds = { ...bounds }; }
    destroy() {
      if (this.destroyed) return;
      this.calls.push(['destroy']);
      this.destroyed = true;
      this.webContents.destroyed = true;
      this.webContents.emit('destroyed');
      this.emit('closed');
    }
  }
  class Runtime extends EventEmitter {
    constructor(options) { super(); this.options = options || {}; }
    pin = { url: PIN + '/', origin: PIN };
    pinned() { return this.pin; }
    webcardProof = Object.freeze({});
    webcardPin(origin) { return this.pin?.origin === origin ? this.webcardProof : null; }
    async lookupWebcard() { return false; }
    async connect() { order.push('connect'); return this.pin; }
    async recover() { return { url: PIN + '/', origin: PIN, keepDocument: true }; }
    nudgeWatch() { nudges.push(clock.now()); }
    startWatch() {} startAutoFetch() {} stopWatch() {} stopAutoFetch() {}
    failure() { return null; }
  }
  const nudges = [];
  // Opt-in: without the probe a lost daemon goes straight to recover().
  const probeCalls = [];
  if (reloadProbe) Object.assign(Runtime.prototype, {
    startReloadProbe(options) { probeCalls.push(['start', { ...options }]); },
    stopReloadProbe() { probeCalls.push(['stop']); return null; },
  });
  class Tray {
    constructor() { if (!trayPresent) throw new Error('no tray host'); }
    setToolTip() {} setContextMenu() {} on() {} destroy() {}
  }
  const ipcMain = new FakeIpcMain();
  const views = [];
  class View {
    constructor(options) {
      this.options = options;
      this.webContents = new FakeWebContents();
      this.webContents.loadFile = () => {};
      this.webContents.close = () => { this.webContents.destroyed = true; };
      views.push(this);
    }
    setBounds(bounds) { this.bounds = bounds; }
  }
  const clipboardTexts = [], aboutPanelCalls = [], openPathCalls = [];
  let openPathResult = '';
  let dialogResponder = initialDialogResponder || (async () => ({ response: 0 }));
  // The synchronous will-prevent-unload dialog; Stay (0) unless a test answers.
  let syncDialogResponder = () => 0;
  const dialogCalls = [], syncDialogCalls = [];
  const allowQuitCalls = [], exitCalls = [], draftReadyCalls = [], cardInstances = [];
  const releaseDraftsCalls = [], releasedDocuments = [];
  let draftAnswer = async () => true;
  // The changed-origin check: 'ready' | 'veto' | 'unavailable'.
  const draftStatusCalls = [];
  let draftStatusAnswer = async () => 'ready';
  // Electron's BrowserWindow.fromWebContents: the window owning a dashboard
  // view; a card view (not a window's own contents) answers null.
  Window.fromWebContents = (contents) => windows.find((window) => window.webContents === contents) || null;
  const electron = { Notification: require('./e1-fakes.cjs').FakeNotification, app, powerMonitor, contentTracing,
    dialog: {
      showOpenDialog: (...args) => { dialogCalls.push(args); return dialogResponder(...args); },
      showMessageBox: (...args) => { dialogCalls.push(args); return dialogResponder(...args); },
      showMessageBoxSync: (...args) => { syncDialogCalls.push(args); return syncDialogResponder(...args); },
    },
    clipboard: { writeText: p => clipboardTexts.push(p) },
    shell: { openPath: async p => { openPathCalls.push(p); return openPathResult; }, openExternal }, BrowserWindow: Window, WebContentsView: View, ipcMain, Tray,
    crashReporter: { start(options) {
      startup.push({ options, directory: app.getPath('crashDumps'), exists: fs.existsSync(app.getPath('crashDumps')) });
    } },
    Menu: { buildFromTemplate: template => template, setApplicationMenu(menu) { appMenu = menu; } },
    nativeImage: { createEmpty: () => ({}) },
    session: { defaultSession: { registerPreloadScript() {}, setPermissionRequestHandler() {}, setPermissionCheckHandler() {} } } };
  // One onErrorOccurred listener per session, as in Electron: (filter, listener)
  // replaces it and (null) removes it.
  const requestErrors = { filter: null, listener: null };
  electron.session.defaultSession.webRequest = {
    onErrorOccurred(...args) {
      requestErrors.filter = args.length > 1 ? args[0] : null;
      requestErrors.listener = args.at(-1);
    },
  };
  const identity = requireFromMain('./identity.cjs');
  const stubs = {
    electron,
    './speech-loader.cjs': {
      loadSpeech(options) { loadCalls.push(['speech', options]); return speech; },
      loadAudioDuck(options) { loadCalls.push(['audioDuck', options]); return audioDuck; },
    },
    './identity.cjs': { ...identity, applyAppIdentity: () => identity.paths(root) },
    './runtime-manager.cjs': { RuntimeManager: Runtime },
    './zoom.cjs': { openZoom: () => ({ current: () => 1.5, finish() {} }) },
    './close.cjs': {
      createExitController: options => { exitOptions = options; return { allowQuit: () => allowQuitCalls.push(1), onBeforeQuit() {}, exit: (...args) => { exitCalls.push(args); }, draftReady: (options) => { draftReadyCalls.push(options); return draftAnswer(options); },
        draftReadyStatus: (options) => { draftStatusCalls.push({ ...options }); return draftStatusAnswer(options); }, releaseDrafts: (options) => { releaseDraftsCalls.push(options); } }; },
      draftReadyStatus: (_window, origin, options) => { draftStatusCalls.push({ origin, ...options }); return draftStatusAnswer({ origin, ...options }); },
      releaseDocument: (contents) => { releasedDocuments.push(contents); },
    },
    './browser-cards.cjs': { BrowserCards: class {
      constructor(options) { cardOptions = options; cardInstances.push(this); this.suppressions = []; }
      setSuppressed(reason, suppress) { this.suppressions.push([reason, suppress]); return true; }
      setZoom(value) { this.zoom = value; }
      focusedContents() { return this.focused || null; }
      closeAll() {}
    } },
    ...(contentTracing ? { './downloads.cjs': { installDownloads: () => ({ reservations: new (requireFromMain('./downloads.cjs').Reservations)() }) } } : {}),
    './shell-log.cjs': { createShellLog: () => message => pushLog(message) },
  };
  // Pass a module without runStartupSweep through untouched so tests can
  // prove main.cjs's own typeof guard, not the harness's.
  if (startupSweep) stubs['./startup-sweep.cjs'] = typeof startupSweep.runStartupSweep === 'function'
    ? { runStartupSweep(options) {
        startupSweepCalls.push(options);
        return startupSweep.runStartupSweep(options);
      } }
    : startupSweep;
  // Opt-in: without a bundle type main.cjs has no updater at all.
  class Updater extends EventEmitter {
    constructor(options) { super(); this.options = options; this.bundleType = bundleType; this.incidents = []; }
    available() { return true; }
    menuLabel() { return 'Check for Updates…'; }
    status() { return null; }
    channel() { return { version: '1.0.0', canary: false }; }
    reportIncident(incident) { this.incidents.push(incident); }
    notices() { return []; }
    start() {} stop() {}
  }
  if (bundleType) stubs['./shell-updater.cjs'] = { ShellUpdater: Updater };
  if (portableSweep) stubs['./portable-sweep.cjs'] = {
    startPortableMaintenance(options) { order.push('portable'); return portableSweep(options); },
  };
  if (nativeBridges) stubs['./native-bridges.cjs'] = {
    installNativeBridges(options) {
      bridgeOptions = options;
      const api = installNativeBridges(options);
      const restore = api.audioDuckRestore;
      api.audioDuckRestore = reason => { restoreReasons.push(reason); return restore(reason); };
      return api;
    },
  };
  const core = new Set([
    './crash-breadcrumbs.cjs', './crash-diagnostics.cjs', './local-pages.cjs', './frontend-dump-shortcut.cjs', './companion-shortcut.cjs',
    './devtools-shortcut.cjs', './card-reload-shortcut.cjs', './ipc-channels.cjs', './navigation.cjs', './main-policy.cjs', './tray-menu.cjs',
    './speech-loader.cjs', './window-chrome.cjs', './trace-capture.cjs', './trace-shortcut.cjs',
    './remote-lock-rescue.cjs', './i18n.cjs', './renderer-recovery.cjs', './about.cjs', './leave-guard.cjs',
    './reload-overlay.cjs', './runtime-manager-helpers.cjs', './portable-contract.cjs',
    './webcard-subframe.cjs',
  ]);
  require('node:vm').runInNewContext(source + `
Object.assign(hooks, {
  state, menuAction, recover, waitForConnection, finalize,
  runtime: () => runtime, updater: () => updater, pages: () => localPages, setConnect: fn => { connect = fn; },
});`, {
    hooks,
    require(name) {
      if (Object.hasOwn(stubs, name)) return stubs[name];
      if (name.startsWith('node:') || core.has(name)) return requireFromMain(name);
      throw Object.assign(new Error(`Missing ${name}`), { code: 'MODULE_NOT_FOUND' });
    },
    __dirname: path.dirname(file), process: mainProcess, Date: class extends Date { static now() { return clock.now(); } },
    setTimeout: clock.setTimeout, clearTimeout: clock.clearTimeout,
  }, { filename: file });
  await started;
  await hooks.waitForConnection();
  assert.deepEqual(exits, [], logs.join('\n'));
  assert.equal(windows.length, 1);
  ring = hooks.state.main.breadcrumbs;
  return { ring, windows, Window, exits, logs, waitForLog, hooks, app, ipcMain, views, exitOptions, cardOptions, appMenu,
    startupSweepCalls, dialogCalls, allowQuitCalls, exitCalls, respondDialog: fn => { dialogResponder = fn; },
    syncDialogCalls, respondDialogSync: fn => { syncDialogResponder = fn; }, releaseDraftsCalls, releasedDocuments,
    draftReadyCalls, answerDrafts: fn => { draftAnswer = fn; }, cardInstances,
    draftStatusCalls, answerDraftStatus: fn => { draftStatusAnswer = fn; }, probeCalls, nudges, requestErrors,
    bridgeOptions, clipboardTexts, aboutPanelCalls, openPathCalls, setOpenPathResult: value => { openPathResult = value; }, loadCalls, powerMonitor, restoreReasons, clock, startup, order, mainProcess, root,
    runtime: hooks.runtime(), updater: hooks.updater(), pages: hooks.pages(), main: windows[0], contents: windows[0].webContents };
}

const rendererLoss = { reason: 'crashed', exitCode: -9 };
function crashWindow(window, details = rendererLoss) {
  window.webContents.emit('render-process-gone', {}, details);
}

function sendBreadcrumb(s, seq, { event = senderEvent(s.contents), message = 'loading', fatal = false } = {}) {
  const { DASHBOARD } = require('../electron/ipc-channels.cjs');
  s.ipcMain.deliver(DASHBOARD.FRONTEND_BREADCRUMBS, event, {
    entries: [{ seq, t: s.clock.now(), kind: 'error', message, session: 'demo', tab: 'terminal' }], fatal,
  });
}

async function crashFiles(s) {
  await s.ring.whenIdle();
  const logs = path.join(s.root, 'logs');
  if (!fs.existsSync(logs)) return [];
  return fs.readdirSync(logs).filter(file => /^crash-breadcrumbs-\d+\.json$/.test(file))
    .map(file => JSON.parse(fs.readFileSync(path.join(logs, file), 'utf8')));
}

// 261216 leave guard: the async Leave/Stay dialogs the app asked for, and
// will-prevent-unload on `contents` (true when the handler let it proceed).
const LEAVE_TITLE = require('../electron/i18n.cjs').translate('en', 'leave.title');
const leaveDialogs = (s) => s.dialogCalls.filter(([, options]) => options && options.title === LEAVE_TITLE);
function unload(contents) {
  let proceeded = 0;
  contents.emit('will-prevent-unload', { preventDefault() { proceeded++; } });
  return proceeded === 1;
}

module.exports = { PIN, startApp, rendererLoss, crashWindow, sendBreadcrumb, crashFiles, LEAVE_TITLE, leaveDialogs, unload };
