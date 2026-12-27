'use strict';
// recovery.rs and the Origin::Local half of updates.rs: the bundled connect
// view's native side. It shows the recorded start failure (pushed, so the URL
// stays exactly ui/index.html), answers the page's three fixed recovery
// actions and the update card's commands. Every command is admitted only
// from the main window's connect view, main frame, while no dashboard is
// pinned—except when isCrashRecovery(contents) is true, which admits only
// restricted crash recovery actions and recovery/notice pushes while keeping
// updates, status, and startup progress fenced; the preload (local-preload.cjs)
// adds the user-activation gate.
//
// installLocalPages({ ipcMain, getMainWindow, runtime, updater, clipboard,
//   shell, paths, log, onRetry?, isLocalSender?, isCrashRecovery?, fs?,
//   redact?, env?, platform?, locale? })
//   -> { showRecovery(failure), showStartupProgress(progress), notice(text),
//        failure(), startupProgress(), watch(), dispose() }

const nodeFs = require('node:fs');
const nodePath = require('node:path');
const { pathToFileURL } = require('node:url');
const { safeSend, currentUrl, logger } = require('./bridge-util.cjs');
const diagnostics = require('./diagnostics.cjs');
const { scrubText } = require('./crash-diagnostics.cjs');
const { resolveLocale, splashStrings } = require('./i18n.cjs');

const LOCAL_CHANNELS = Object.freeze({
  TITLEBAR_ANCHOR: 'ws:titlebar:anchor',
  TITLEBAR_THEME: 'ws:titlebar:theme',
  TITLEBAR_INIT: 'ws:titlebar:local-init',
  TITLEBAR_REPORT: 'ws:titlebar:report',
  TITLEBAR_POPUP: 'ws:titlebar:popup',
  TITLEBAR_COMMAND: 'ws:titlebar:command',
  TITLEBAR_STATE: 'ws:titlebar:state',

  INIT: 'ws:local:init',
  ACTION: 'ws:local:action',
  UPDATE: 'ws:local:update',
  RECOVERY: 'ws:local:recovery',
  STARTUP_PROGRESS: 'ws:local:startup-progress',
  NOTICE: 'ws:local:notice',
  UPDATE_STATUS: 'ws:local:update-status',
});
const ACTIONS = Object.freeze(['retry', 'open-logs', 'copy-diagnostics']);
const UPDATE_COMMANDS = Object.freeze(['check', 'canary', 'stable-return', 'download', 'skip', 'restart']);
const UI_DIR = nodePath.join(__dirname, '..', 'ui');
const CONNECT_PAGE = nodePath.join(UI_DIR, 'index.html');
const PYTHON_PAGE = nodePath.join(UI_DIR, 'python-missing.html');
const NOTICES = Object.freeze({
  COPIED: 'Diagnostics copied to the clipboard',
  NOT_COPIED: 'Could not copy the diagnostics',
  NO_LOGS: 'The log folder is not available.',
});

// Exactly the connect view: no query, no fragment, the bundled file.
function isConnectUrl(url, page = CONNECT_PAGE) {
  return typeof url === 'string' && url === pathToFileURL(page).href;
}

const RECOVERY_CHANNELS = new Set([LOCAL_CHANNELS.RECOVERY, LOCAL_CHANNELS.NOTICE]);

function sanitizeCrashRecovery(record, { redact = diagnostics.redact, env = process.env, platform = process.platform } = {}) {
  const clean = (value) => {
    const scrubbed = scrubText(value);
    try {
      return String(redact(scrubbed, { env, platform }));
    } catch {
      return scrubbed;
    }
  };
  const reasonRaw = typeof record.reason === 'string' && record.reason.trim() ? record.reason : 'unknown';
  const dumpsRaw = typeof record.crashDumpsPath === 'string' && record.crashDumpsPath.trim() ? record.crashDumpsPath : '';
  const latestRaw = typeof record.latestDump === 'string' && record.latestDump.trim() ? record.latestDump : null;
  return {
    kind: 'renderer-crash-loop',
    reason: clean(reasonRaw).slice(0, 256),
    exitCode: Number.isInteger(record.exitCode) ? record.exitCode : null,
    crashDumpsPath: dumpsRaw ? clean(dumpsRaw) : '',
    latestDump: latestRaw ? clean(latestRaw) : null,
  };
}

// The recovery page payload of a failure: a Diagnostics object as is, a
// tagged renderer-crash-loop record (sanitized), a RuntimeManager connect
// error's `.diagnostics` (object or JSON report), or a bare reason. null
// clears the page to its idle card.
function recoveryPayload(failure, options) {
  if (failure === null || failure === undefined) return null;
  const parse = (value) => {
    if (value && typeof value === 'object' && !Array.isArray(value)) return value;
    if (typeof value === 'string') {
      try {
        const parsed = JSON.parse(value);
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) return parsed;
      } catch {}
    }
    return null;
  };
  if (failure instanceof Error || (typeof failure === 'object' && 'diagnostics' in failure)) {
    const parsed = parse(failure.diagnostics);
    if (parsed) {
      return parsed.kind === 'renderer-crash-loop' ? sanitizeCrashRecovery(parsed, options) : parsed;
    }
    return diagnostics.createDiagnostics(failure.message || String(failure.code || 'Werkschaft could not start the bundled daemon'), { home: null });
  }
  const parsed = parse(failure);
  if (parsed) {
    return parsed.kind === 'renderer-crash-loop' ? sanitizeCrashRecovery(parsed, options) : parsed;
  }
  return diagnostics.createDiagnostics(String(failure), { home: null });
}

function normalizeStartupProgress(progress, fallbackLocale = 'en') {
  if (!progress || typeof progress !== 'object') return null;
  const stage = typeof progress.stage === 'string' ? progress.stage.trim() : '';
  if (!stage) return null;
  return {
    stage,
    seq: Number.isInteger(progress.seq) ? progress.seq : null,
    total: Number.isInteger(progress.total) ? progress.total : null,
    locale: resolveLocale(progress.locale ?? fallbackLocale),
  };
}

function installLocalPages({
  ipcMain, getMainWindow, runtime, updater, clipboard, shell, paths, log,
  onRetry, isLocalSender, isCrashRecovery, fs = nodeFs, redact = diagnostics.redact, env = process.env, platform = process.platform,
  locale = runtime?.locale ?? 'en', // a tag, or a lazy () => tag
} = {}) {
  if (!ipcMain) throw new TypeError('installLocalPages needs ipcMain');
  const say = logger(log);
  const loc = () => resolveLocale(locale);
  let failure = null;
  let startupProgress = normalizeStartupProgress(runtime && typeof runtime.startupProgress === 'function' ? runtime.startupProgress() : null, loc());

  const mainWindow = () => {
    try {
      const window = typeof getMainWindow === 'function' ? getMainWindow() : null;
      return window && !(typeof window.isDestroyed === 'function' && window.isDestroyed()) ? window : null;
    } catch {
      return null;
    }
  };
  const pinned = () => {
    try { return runtime && typeof runtime.pinned === 'function' ? runtime.pinned() : null; } catch { return null; }
  };
  const mainContents = () => {
    const window = mainWindow();
    const contents = window ? window.webContents : null;
    return contents && !(typeof contents.isDestroyed === 'function' && contents.isDestroyed()) ? contents : null;
  };
  const crashLatched = (contents) => {
    try {
      return typeof isCrashRecovery === 'function' && !!contents && isCrashRecovery(contents) === true;
    } catch {
      return false;
    }
  };
  const crashCardActive = (contents) => crashLatched(contents) || !!(failure && failure.kind === 'renderer-crash-loop');
  // updates.rs `authorized` for Origin::Local, recovery.rs `on_page`.
  const defaultLocalSender = (event) => {
    try {
      const contents = mainContents();
      if (!event || !contents || event.sender !== contents) return false;
      if (!event.senderFrame || !contents.mainFrame || event.senderFrame !== contents.mainFrame) return false;
      const frameUrl = typeof event.senderFrame.url === 'string' ? event.senderFrame.url : '';
      if (!isConnectUrl(frameUrl) || !isConnectUrl(currentUrl(contents))) return false;
      return !pinned() || crashLatched(contents);
    } catch {
      return false;
    }
  };
  const allowed = (event) => {
    try { return (typeof isLocalSender === 'function' ? isLocalSender(event) : defaultLocalSender(event)) === true; } catch { return false; }
  };
  // Pushes to the connect view only. While pinned (or while the crash card is
  // active even after subsequent pin loss), updates and startup progress stay fenced.
  const push = (channel, value) => {
    const contents = mainContents();
    if (!contents) return false;
    let frameUrl = '';
    try {
      const frame = contents.mainFrame;
      if (!frame) return false;
      frameUrl = typeof frame.url === 'string' ? frame.url : '';
    } catch {
      return false;
    }
    if (!isConnectUrl(frameUrl) || !isConnectUrl(currentUrl(contents))) return false;
    if (pinned()) {
      if (!crashLatched(contents) || !RECOVERY_CHANNELS.has(channel)) return false;
    } else if (crashCardActive(contents) && !RECOVERY_CHANNELS.has(channel)) {
      return false;
    }
    return safeSend(contents, channel, value);
  };
  const notice = (text) => push(LOCAL_CHANNELS.NOTICE, String(text || ''));

  function onInit(event) {
    if (!allowed(event)) {
      event.returnValue = null;
      return;
    }
    const copy = { locale: loc(), strings: splashStrings(loc()) };
    if (pinned() || crashCardActive(mainContents())) {
      event.returnValue = { update: null, ...copy };
      return;
    }
    let update = null;
    try {
      const status = updater && typeof updater.status === 'function' ? updater.status() : null;
      if (status !== null && status !== undefined) update = { channel: updater.channel(), status };
    } catch {
      update = null;
    }
    event.returnValue = { update, ...copy };
  }

  function copyDiagnostics() {
    const record = failure || diagnostics.createDiagnostics('No failure is recorded', { home: null });
    let copied = false;
    try {
      const text = redact(diagnostics.report(record), { env, platform });
      clipboard.writeText(text);
      copied = true;
    } catch {
      copied = false;
    }
    notice(copied ? NOTICES.COPIED : NOTICES.NOT_COPIED);
  }

  async function openLogs() {
    const directory = paths && paths.logs;
    let present = false;
    try { present = !!directory && fs.existsSync(directory); } catch { present = false; }
    if (!present || !shell || typeof shell.openPath !== 'function') {
      notice(NOTICES.NO_LOGS);
      return;
    }
    try {
      const error = await shell.openPath(directory);
      if (error) say(`Could not open the log folder: ${error}`);
    } catch (error) {
      say(`Could not open the log folder: ${error && error.message ? error.message : error}`);
    }
  }

  async function retry() {
    say('Retry from the recovery page');
    if (typeof onRetry === 'function') return onRetry('connect');
    if (failure && failure.kind === 'renderer-crash-loop') failure = null;
    if (runtime && typeof runtime.connect === 'function') return runtime.connect('connect');
    return undefined;
  }

  function onAction(event, act) {
    if (!allowed(event) || !ACTIONS.includes(act)) return;
    let done;
    try {
      if (act === 'retry') done = retry();
      else if (act === 'open-logs') done = openLogs();
      else copyDiagnostics();
    } catch (error) {
      say(`Recovery action ${act} failed: ${error && error.message ? error.message : error}`);
    }
    if (done && typeof done.catch === 'function') {
      done.catch((error) => say(`Recovery action ${act} failed: ${error && error.message ? error.message : error}`));
    }
  }

  function onUpdate(event, command) {
    if (!allowed(event) || pinned() || crashCardActive(mainContents()) || !UPDATE_COMMANDS.includes(command)) return;
    if (!updater || typeof updater.command !== 'function') return;
    Promise.resolve()
      .then(() => updater.command(command))
      .catch((error) => say(`Update command ${command} failed: ${error && error.message ? error.message : error}`));
  }

  const onStatus = (status) => {
    if (pinned() || crashCardActive(mainContents())) return false;
    return push(LOCAL_CHANNELS.UPDATE_STATUS, status);
  };
  const showStartupProgress = (next) => {
    if (crashCardActive(mainContents())) {
      startupProgress = null;
      return null;
    }
    startupProgress = normalizeStartupProgress(next, loc());
    watch();
    push(LOCAL_CHANNELS.STARTUP_PROGRESS, startupProgress);
    return startupProgress;
  };
  // A (re)loaded connect view gets the recorded failure and live startup progress again.
  const onLoad = () => {
    push(LOCAL_CHANNELS.RECOVERY, failure);
    if (startupProgress && !crashCardActive(mainContents())) {
      push(LOCAL_CHANNELS.STARTUP_PROGRESS, startupProgress);
    }
  };
  let watched = null;
  const watch = () => {
    const contents = mainContents();
    if (contents === watched || !contents || typeof contents.on !== 'function') return;
    if (watched && typeof watched.removeListener === 'function') watched.removeListener('did-finish-load', onLoad);
    watched = contents;
    contents.on('did-finish-load', onLoad);
  };

  ipcMain.on(LOCAL_CHANNELS.INIT, onInit);
  ipcMain.on(LOCAL_CHANNELS.ACTION, onAction);
  ipcMain.on(LOCAL_CHANNELS.UPDATE, onUpdate);
  if (updater && typeof updater.on === 'function') updater.on('status', onStatus);
  if (runtime && typeof runtime.on === 'function') runtime.on('startup-progress', showStartupProgress);
  watch();

  return {
    // Records the failure (Diagnostics, a connect error, or null while an
    // attempt runs) and shows it if the connect view is up.
    showRecovery(next) {
      failure = recoveryPayload(next, { redact, env, platform });
      if (failure && failure.kind === 'renderer-crash-loop') startupProgress = null;
      watch();
      push(LOCAL_CHANNELS.RECOVERY, failure);
      return failure;
    },
    showStartupProgress,
    notice,
    failure: () => failure,
    startupProgress: () => startupProgress,
    watch,
    dispose() {
      ipcMain.removeListener(LOCAL_CHANNELS.INIT, onInit);
      ipcMain.removeListener(LOCAL_CHANNELS.ACTION, onAction);
      ipcMain.removeListener(LOCAL_CHANNELS.UPDATE, onUpdate);
      if (updater) {
        if (typeof updater.off === 'function') updater.off('status', onStatus);
        else if (typeof updater.removeListener === 'function') updater.removeListener('status', onStatus);
      }
      if (runtime) {
        if (typeof runtime.off === 'function') runtime.off('startup-progress', showStartupProgress);
        else if (typeof runtime.removeListener === 'function') runtime.removeListener('startup-progress', showStartupProgress);
      }
      if (watched && typeof watched.removeListener === 'function') watched.removeListener('did-finish-load', onLoad);
      watched = null;
    },
  };
}

module.exports = {
  LOCAL_CHANNELS, ACTIONS, UPDATE_COMMANDS, NOTICES, CONNECT_PAGE, PYTHON_PAGE,
  isConnectUrl, recoveryPayload, normalizeStartupProgress, installLocalPages,
  // main.cjs takes the dashboard's daemon notice from here (daemon-notice.cjs).
  showDaemonNotice: require('./daemon-notice.cjs').showDaemonNotice,
};
