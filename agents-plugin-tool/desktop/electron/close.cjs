'use strict';
// close.rs port. The app has two lifetimes a user sees: the app itself, which
// the window's close button only hides to the tray, and the background (the
// daemon and every session it runs). Close ends the app and keeps the
// background; a full quit stops the background first and ends the app only
// once it has fully stopped. Hiding never asks about drafts.
//
// createExitController({ app, dialog, getWindows, getMainWindow?, runtime,
//   log, timers?, now?, isLocalUrl?, quit?, setTitle? })
//   -> { exit(kind), onBeforeQuit(event), allowQuit(), draftReady(opts),
//        releaseDrafts(opts), isClosing() }

const nodePath = require('node:path');
const { pathToFileURL } = require('node:url');
const { isDashboardUrl, pinOrigin, currentUrl, logger } = require('./bridge-util.cjs');
const { FAILURE_CATEGORIES, isFailureCategory, remainingDetails } = require('./full-stop-diagnostics.cjs');

const EXIT = Object.freeze({ CLOSE: 'close', FULL_QUIT: 'full-quit' });
const TITLE = 'Werkschaft';
const STOPPING_TITLE = 'Werkschaft — Stopping the background…';
const DRAFT_DEADLINE_MS = 2000;
const DRAFT_POLL_MS = 40;
const WAIT_STOPPED_MS = 20000;
const SUCCESSOR_DELAY_MS = 1500;

const CLOSE_TITLE = 'Close Werkschaft?';
const CLOSE_MESSAGE = 'Some changes may not be saved. Close Werkschaft anyway? The background keeps running.';
const NOT_CONNECTED_TITLE = 'Background not stopped';
const NOT_CONNECTED = 'Werkschaft is not connected to the background, so nothing was stopped. Connect with Connection → Retry, then quit again.';
const QUIT_TITLE = 'Quit Werkschaft and stop the background?';
const STOPPED_BUT_RUNNING = 'Every session was stopped, but the background did not exit. Werkschaft stays open.';
const REMOTE_LOCK_RESCUE_TITLE = 'Unverified remote locks';
const REMOTE_LOCK_RESCUE_FALLBACK = 'Unverified remote lock records could not be proven cleaned up. Continuing stops the background and clears these records. Unverified remote work may still run.';
const UI_DIR = nodePath.join(__dirname, '..', 'ui');

// Whether every item passes, checking each one even after a failure: each
// window's check is also what asks its page to save its pending draft.
async function every(items, check) {
  let passed = true;
  for (const item of items) {
    let ok = false;
    try { ok = (await check(item)) === true; } catch { ok = false; }
    passed = ok && passed;
  }
  return passed;
}

// The confirmation a full quit asks, null when nothing would be lost.
// `sessions` null means the count could not be read (never taken as zero).
function fullQuitQuestion(sessions, draftsReady) {
  const lines = [];
  if (sessions === 1) {
    lines.push('1 running session or job (an agent session, subagent, terminal, or exec job) will be stopped with the background.');
  } else if (Number.isSafeInteger(sessions) && sessions > 1) {
    lines.push(`${sessions} running sessions and jobs (agent sessions, subagents, terminals, and exec jobs) will be stopped with the background.`);
  } else if (sessions !== 0) {
    lines.push('The running sessions and jobs could not be counted. Everything still running will be stopped with the background.');
  }
  if (!draftsReady) lines.push('Some changes may not be saved.');
  return lines.length ? lines.join('\n\n') : null;
}

function successorMessage(version) {
  const suffix = version ? ` (version ${version})` : '';
  return `Every session and the background were stopped, but another client still running outside Werkschaft has since started a new, empty background${suffix}.`;
}

function remoteLockRescueMessage(prompt) {
  try {
    if (prompt && typeof prompt === 'object' && typeof prompt.message === 'string' &&
        prompt.message.length > 0 && prompt.message.length <= 4096) return prompt.message;
  } catch {}
  return REMOTE_LOCK_RESCUE_FALLBACK;
}

// Normalizes whatever runtime.fullStop() answered into
// { kind, remaining?, exited?, successor? }. A string or `true` is accepted.
function normalizeOutcome(raw) {
  if (raw === true) return { kind: 'stopped' };
  if (typeof raw === 'string') return { kind: raw };
  if (!raw || typeof raw !== 'object') return { kind: 'unknown' };
  const kind = String(raw.kind || raw.outcome || raw.status || 'unknown');
  return { ...raw, kind };
}

// The failure category only ever survives as a closed-set token; anything
// else (hostile getters, secret-bearing strings) collapses to null.
function safeFailureCategory(value) {
  try {
    const category = value && (typeof value === 'object' || typeof value === 'function')
      ? value.failureCategory : undefined;
    return isFailureCategory(category) ? category : null;
  } catch { return null; }
}

const NOT_SENT_MESSAGE = 'Nothing was stopped: the background could not be verified before the stop request was sent.';
const UNCERTAIN_MESSAGE = 'Werkschaft could not confirm the full quit. Some sessions or the background may still be running.';

// What the app reports for a full stop that did not complete. `error` is a
// thrown value: only its closed-set failureCategory may shape the text,
// never its message — a throw is uncertain unless it proves not-sent.
function fullStopReport(outcome, error) {
  if (error !== undefined) {
    const message = safeFailureCategory(error) === FAILURE_CATEGORIES.REQUEST_NOT_SENT
      ? NOT_SENT_MESSAGE : UNCERTAIN_MESSAGE;
    return { type: 'warning', message, exits: false };
  }
  let message;
  switch (outcome.kind) {
    case 'stopped': message = STOPPED_BUT_RUNNING; break;
    case 'incomplete': {
      const remaining = Number(outcome.remaining);
      const sessions = remaining === 1 ? '1 session or job' : `${Number.isFinite(remaining) ? remaining : 'Some'} sessions or jobs`;
      const base = `The full quit is incomplete: ${sessions} could not be stopped, so the background keeps running. Werkschaft stays open.`;
      // Bounded and reprojected at this sink; count-only when unusable.
      const details = remainingDetails(outcome);
      message = details ? `${base}\n${details}` : base;
      break;
    }
    case 'unsupported': message = 'The running background is older than this app and cannot stop its sessions. Nothing was stopped; update the plugin or restart the background, then quit again.'; break;
    case 'unauthorized': message = "The background refused this app's credential. Nothing was stopped; retry the connection, then quit again."; break;
    case 'already-stopping': message = 'The background was already stopping, so its sessions were not stopped and may still be running.'; break;
    default: message = safeFailureCategory(outcome) === FAILURE_CATEGORIES.REQUEST_NOT_SENT
      ? NOT_SENT_MESSAGE : UNCERTAIN_MESSAGE;
  }
  return { type: 'warning', message, exits: false };
}

const START_SCRIPT = (origin) => `(() => {
  if (window !== window.top || location.origin !== ${origin}) return -1;
  if (document.documentElement.hasAttribute('data-login-gate')) return 1;
  if (typeof window.wsNativeCloseReady !== 'function') return -1;
  const attempt = { result: 0, wasInert: document.documentElement.inert };
  window.__werkschaftClose = attempt;
  document.documentElement.inert = true;
  Promise.resolve().then(() => window.wsNativeCloseReady()).then(
    ready => { attempt.result = ready === true ? 1 : -1; },
    () => { attempt.result = -1; }
  );
  return 0;
})()`;
const POLL_SCRIPT = (origin) =>
  `window === window.top && location.origin === ${origin} && window.__werkschaftClose ? window.__werkschaftClose.result : -1`;
const RELEASE_SCRIPT = `if (window.__werkschaftClose) {
  document.documentElement.inert = window.__werkschaftClose.wasInert;
  delete window.__werkschaftClose;
}`;

const contentsOf = (window) => {
  try {
    if (!window || (typeof window.isDestroyed === 'function' && window.isDestroyed())) return null;
    const contents = window.webContents || window;
    return typeof contents.executeJavaScript === 'function' ? contents : null;
  } catch {
    return null;
  }
};

// Evaluates `script` in the main frame, answering null past the deadline.
function evaluate(contents, script, remaining, timers) {
  return new Promise((resolve) => {
    let done = false;
    const finish = (value) => {
      if (done) return;
      done = true;
      timers.clearTimeout(timer);
      resolve(value);
    };
    const timer = timers.setTimeout(() => finish(null), Math.max(0, remaining));
    Promise.resolve()
      .then(() => contents.executeJavaScript(script))
      .then((value) => finish(value), () => finish(null));
  });
}

// close.rs `draft_ready`: asks the pinned dashboard in `window` to save its
// drafts and waits (polling every 40 ms, at most 2 s) for its answer. The
// document is made inert meanwhile; releaseDocument undoes it.
async function draftReady(window, origin, { timers = { setTimeout, clearTimeout }, now = Date.now } = {}) {
  const contents = contentsOf(window);
  if (!contents || !origin) return false;
  const quoted = JSON.stringify(String(origin));
  const deadline = now() + DRAFT_DEADLINE_MS;
  let result = await evaluate(contents, START_SCRIPT(quoted), deadline - now(), timers);
  while (result === 0 && now() < deadline) {
    await new Promise((resolve) => timers.setTimeout(resolve, DRAFT_POLL_MS));
    result = await evaluate(contents, POLL_SCRIPT(quoted), deadline - now(), timers);
  }
  return result === 1;
}

function releaseDocument(window) {
  const contents = contentsOf(window);
  if (!contents) return;
  try {
    const done = contents.executeJavaScript(RELEASE_SCRIPT);
    if (done && typeof done.catch === 'function') done.catch(() => {});
  } catch {}
}

// A bundled local page (recovery, python-missing): file: under desktop/ui.
function defaultIsLocalUrl(url) {
  try {
    const parsed = new URL(String(url));
    return parsed.protocol === 'file:' && parsed.href.startsWith(pathToFileURL(UI_DIR + nodePath.sep).href);
  } catch {
    return false;
  }
}

function createExitController({
  app, dialog, getWindows, getMainWindow, runtime, log,
  timers = { setTimeout, clearTimeout }, now = Date.now,
  isLocalUrl = defaultIsLocalUrl, quit, setTitle,
} = {}) {
  const say = logger(log);
  let closing = false;
  let proceeding = false;
  const exitApp = typeof quit === 'function' ? quit : () => app.exit(0);

  const windows = () => {
    try { return (typeof getWindows === 'function' ? getWindows() : []).filter((w) => contentsOf(w)); } catch { return []; }
  };
  const main = () => {
    try {
      const window = typeof getMainWindow === 'function' ? getMainWindow() : windows()[0];
      return window && !(typeof window.isDestroyed === 'function' && window.isDestroyed()) ? window : null;
    } catch {
      return null;
    }
  };
  const pinned = () => {
    try { return runtime && typeof runtime.pinned === 'function' ? runtime.pinned() : null; } catch { return null; }
  };
  const title = (text) => {
    const window = main();
    if (!window) return;
    try {
      if (typeof setTitle === 'function') setTitle(text);
      else window.setTitle(text);
    } catch {}
  };
  // getMainWindow supplies a native BrowserWindow for Electron's dialog overload.
  // A dialog needs a visible parent: the hidden main window is shown first.
  const reveal = () => {
    const window = main();
    if (!window) return null;
    try {
      window.show();
      if (typeof window.isMinimized === 'function' && window.isMinimized()) window.restore();
      window.focus();
    } catch {}
    return window;
  };
  // Only the proceed button's own click proceeds; Esc, the close box and a
  // failed dialog answer the safe default.
  async function confirm(heading, message, stay, proceed) {
    const parent = reveal();
    try {
      const options = { type: 'warning', title: heading, message, buttons: [stay, proceed], defaultId: 0, cancelId: 0, noLink: true };
      const answer = parent ? await dialog.showMessageBox(parent, options) : await dialog.showMessageBox(options);
      return !!answer && answer.response === 1;
    } catch {
      return false;
    }
  }
  async function inform(type, heading, message) {
    const parent = reveal();
    try {
      const options = { type, title: heading, message, buttons: ['OK'], defaultId: 0, noLink: true };
      if (parent) await dialog.showMessageBox(parent, options);
      else await dialog.showMessageBox(options);
    } catch {}
  }

  // close.rs `drafts_saved`: true for a bundled local page, and for the
  // pinned dashboard whose renderer reports its store ready.
  async function draftsSaved(window) {
    const url = currentUrl(contentsOf(window));
    if (isLocalUrl(url)) return true;
    const pin = pinned();
    if (!isDashboardUrl(url, pin)) return false;
    return draftReady(window, pinOrigin(pin), { timers, now });
  }

  const delay = (ms) => new Promise((resolve) => timers.setTimeout(resolve, ms));

  async function fullQuit(draftsReady) {
    if (!pinned()) {
      await inform('warning', NOT_CONNECTED_TITLE, NOT_CONNECTED);
      return false;
    }
    let sessions = null;
    if (runtime && typeof runtime.runningSessions === 'function') {
      try {
        const count = await runtime.runningSessions();
        sessions = Number.isSafeInteger(count) && count >= 0 ? count : null;
      } catch { sessions = null; }
    }
    const question = fullQuitQuestion(sessions, draftsReady);
    if (question !== null && !(await confirm(QUIT_TITLE, question, 'Cancel', 'Stop and Quit'))) return false;
    title(STOPPING_TITLE);
    let outcome;
    try {
      if (!runtime || typeof runtime.fullStop !== 'function') throw new Error('the background cannot be reached');
      outcome = normalizeOutcome(await runtime.fullStop({
        confirmRemoteLockRescue: async prompt => confirm(REMOTE_LOCK_RESCUE_TITLE, remoteLockRescueMessage(prompt), 'Cancel', 'Continue'),
      }));
    } catch (error) {
      // Pass the thrown value itself: fullStopReport reads only its
      // closed-set category, so error text never reaches the dialog.
      const report = fullStopReport(null, error);
      await inform(report.type, 'Full quit', report.message);
      return false;
    }
    if (outcome.kind !== 'stopped') {
      const report = fullStopReport(outcome);
      await inform(report.type, 'Full quit', report.message);
      return false;
    }
    let exited = outcome.exited;
    if (exited === undefined && typeof runtime.waitStopped === 'function') {
      try { exited = (await runtime.waitStopped(WAIT_STOPPED_MS)) === true; } catch { exited = false; }
    }
    if (exited === false) {
      await inform('warning', 'Full quit', STOPPED_BUT_RUNNING);
      return false;
    }
    let successor = outcome.successor;
    if (successor === undefined && typeof runtime.successor === 'function') {
      // A client still running outside the stopped sessions may start a new,
      // empty background through its normal recovery.
      await delay(SUCCESSOR_DELAY_MS);
      try { successor = await runtime.successor(); } catch { successor = null; }
    }
    if (successor) {
      const version = typeof successor === 'string' ? successor : String(successor.version || '');
      await inform('info', 'Full quit', successorMessage(version));
    }
    return true;
  }

  // Starts an exit unless one is already running; resolves whether the app
  // exits. Every other outcome restores the window and releases documents.
  async function exit(kind = EXIT.CLOSE) {
    if (closing) return false;
    closing = true;
    let done = false;
    const all = windows();
    try {
      // The exit ends every window, so a secondary's drafts count too.
      const ready = await every(all, draftsSaved);
      done = kind === EXIT.FULL_QUIT
        ? await fullQuit(ready)
        : ready || (await confirm(CLOSE_TITLE, CLOSE_MESSAGE, 'Stay', 'Close'));
    } catch (error) {
      say(`Exit failed: ${error && error.message ? error.message : String(error)}`);
      done = false;
    }
    if (done) {
      proceeding = true;
      exitApp();
      return true;
    }
    for (const window of all) releaseDocument(window);
    title(TITLE);
    closing = false;
    return false;
  }

  // app 'before-quit': a quit from the user (the app menu, the Dock, the
  // system) becomes the tray's Close; an exit this app asked for proceeds.
  function onBeforeQuit(event) {
    if (proceeding) return;
    if (event && typeof event.preventDefault === 'function') event.preventDefault();
    exit(EXIT.CLOSE);
  }

  // The ShellUpdater's draftReady hook ({ requester: 'page' | 'menu' }).
  async function updaterDraftReady({ requester } = {}) {
    let ready;
    if (requester === 'page') {
      const window = main();
      const url = currentUrl(contentsOf(window));
      ready = isLocalUrl(url) ? true : isDashboardUrl(url, pinned()) && (await draftReady(window, pinOrigin(pinned()), { timers, now }));
      if (!ready && window) releaseDocument(window);
    } else {
      const all = windows();
      ready = !pinned() || (await every(all, draftsSaved));
      if (!ready) for (const window of all) releaseDocument(window);
    }
    return ready;
  }
  function releaseDrafts({ requester } = {}) {
    if (requester === 'page') releaseDocument(main());
    else for (const window of windows()) releaseDocument(window);
  }

  return {
    exit,
    onBeforeQuit,
    allowQuit: () => { proceeding = true; },
    draftReady: updaterDraftReady,
    releaseDrafts,
    isClosing: () => closing,
  };
}

module.exports = {
  EXIT, TITLE, STOPPING_TITLE, CLOSE_MESSAGE, NOT_CONNECTED, STOPPED_BUT_RUNNING,
  DRAFT_DEADLINE_MS, DRAFT_POLL_MS, WAIT_STOPPED_MS, SUCCESSOR_DELAY_MS,
  every, fullQuitQuestion, successorMessage, normalizeOutcome, fullStopReport,
  draftReady, releaseDocument, defaultIsLocalUrl, createExitController,
};
