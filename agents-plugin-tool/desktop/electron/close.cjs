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
//        draftReadyStatus(opts), releaseDrafts(opts), isClosing() }
//
// Ordinary Full Quit stops the background gracefully first. When that
// stop fails, stalls past FULL_STOP_BOUND_MS, or the daemon never exits,
// the user is offered one explicit force-stop confirmation through
// runtime.forceQuitAll() (the vetted daemon-recover full-quit helper);
// declining or a missing force seam keeps the previous report-only
// behavior. Draft checks and the full-quit question always run before
// any stop or force-stop is offered.

const nodePath = require('node:path');
const { pathToFileURL } = require('node:url');
const { isDashboardUrl, pinOrigin, currentUrl, logger } = require('./bridge-util.cjs');
const { FAILURE_CATEGORIES, isFailureCategory, remainingDetails } = require('./full-stop-diagnostics.cjs');
const { remoteLockRescueMessage } = require('./remote-lock-rescue.cjs');
const { resolveLocale, translate } = require('./i18n.cjs');
const { sanitizeSubReason, sanitizeSurvivors } = require('./daemon-recover.cjs');

const EXIT = Object.freeze({ CLOSE: 'close', FULL_QUIT: 'full-quit' });
const TITLE = 'Werkschaft';
const STOPPING_TITLE = 'Werkschaft — Stopping the background service…';
const DRAFT_DEADLINE_MS = 2000;
const DRAFT_POLL_MS = 40;
const WAIT_STOPPED_MS = 20000;
const SUCCESSOR_DELAY_MS = 1500;
// Bound for one graceful /shutdown/all attempt at this layer. The
// transport bound inside the daemon client is 150 s; this seam bound
// only backstops a stalled stop request so the force-stop recovery can
// be offered instead of waiting forever. A stop settling after the
// bound is ignored (no late duplicate stop).
const FULL_STOP_BOUND_MS = 180000;

const CLOSE_TITLE = 'Close Werkschaft?';
const CLOSE_MESSAGE = 'Some changes may not be saved. Close Werkschaft anyway? The background service keeps running.';
const NOT_CONNECTED_TITLE = 'Background not stopped';
const NOT_CONNECTED = 'Werkschaft is not connected to the background service, so nothing was stopped. Connect with Connection → Retry, then quit again.';
const QUIT_TITLE = 'Quit Werkschaft and stop the background service?';
const STOPPED_BUT_RUNNING = 'Every session was stopped, but the background service did not exit. Werkschaft stays open.';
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
function fullQuitQuestion(sessions, draftsReady, locale = 'en') {
  const lines = [];
  if (sessions === 1) {
    lines.push(translate(locale, 'close.questionOne'));
  } else if (Number.isSafeInteger(sessions) && sessions > 1) {
    lines.push(translate(locale, 'close.questionMany', { count: sessions }));
  } else if (sessions !== 0) {
    lines.push(translate(locale, 'close.questionUnknown'));
  }
  if (!draftsReady) lines.push(translate(locale, 'close.draftsUnsaved'));
  return lines.length ? lines.join('\n\n') : null;
}

function successorMessage(version, locale = 'en') {
  const suffix = version ? translate(locale, 'fullStop.successorSuffix', { version }) : '';
  return translate(locale, 'fullStop.successor', { suffix });
}

// The report after a declined or failed force-stop: fixed localized
// text plus only the closed-set sub-reason and sanitized survivors the
// runtime returned. Raw helper output never reaches the dialog.
function forceQuitFailureMessage(result, locale = 'en') {
  const lines = [translate(locale, 'close.forceQuit.failed')];
  const source = result && typeof result === 'object' ? result : {};
  const reason = sanitizeSubReason(source.sub_reason);
  if (reason) lines.push(translate(locale, 'close.forceQuit.reason', { reason }));
  const survivors = sanitizeSurvivors(source.survivors);
  if (survivors && survivors.length) {
    for (const survivor of survivors) {
      lines.push(translate(locale, 'close.forceQuit.survivorLine', survivor));
    }
  } else {
    lines.push(translate(locale, 'close.forceQuit.survivorsNone'));
  }
  return lines.join('\n');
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

const NOT_SENT_MESSAGE = 'Nothing was stopped: the background service could not be verified before the stop request was sent.';
const UNCERTAIN_MESSAGE = 'Werkschaft could not confirm the full quit. Some sessions or the background service may still be running.';

// What the app reports for a full stop that did not complete. `error` is a
// thrown value: only its closed-set failureCategory may shape the text,
// never its message — a throw is uncertain unless it proves not-sent.
function fullStopReport(outcome, error, locale = 'en') {
  const notSent = translate(locale, 'fullStop.notSent');
  const uncertain = translate(locale, 'fullStop.uncertain');
  if (error !== undefined) {
    const message = safeFailureCategory(error) === FAILURE_CATEGORIES.REQUEST_NOT_SENT
      ? notSent : uncertain;
    return { type: 'warning', message, exits: false };
  }
  let message;
  switch (outcome.kind) {
    case 'stopped': message = translate(locale, 'fullStop.stoppedButRunning'); break;
    case 'incomplete': {
      const remaining = Number(outcome.remaining);
      const sessions = remaining === 1
        ? translate(locale, 'fullStop.sessionsOne')
        : Number.isFinite(remaining)
          ? translate(locale, 'fullStop.sessionsMany', { count: remaining })
          : translate(locale, 'fullStop.sessionsSome');
      const base = translate(locale, 'fullStop.incomplete', { sessions });
      // Bounded and reprojected at this sink; count-only when unusable.
      const details = remainingDetails(outcome);
      message = details ? `${base}\n${details}` : base;
      break;
    }
    case 'unsupported': message = translate(locale, 'fullStop.unsupported'); break;
    case 'unauthorized': message = translate(locale, 'fullStop.unauthorized'); break;
    case 'already-stopping': message = translate(locale, 'fullStop.alreadyStopping'); break;
    default: message = safeFailureCategory(outcome) === FAILURE_CATEGORIES.REQUEST_NOT_SENT
      ? notSent : uncertain;
  }
  return { type: 'warning', message, exits: false };
}

// Return codes: 1 = ready, 0 = pending, -1 = explicit unsaved-draft veto
// (wsNativeCloseReady returned falsy on the pinned top frame), -2 = unavailable
// (wrong frame/origin, missing hook, or hook threw/rejected).
const START_SCRIPT = (origin) => `(() => {
  if (window !== window.top || location.origin !== ${origin}) return -2;
  if (document.documentElement.hasAttribute('data-login-gate')) return 1;
  if (typeof window.wsNativeCloseReady !== 'function') return -2;
  const attempt = { result: 0, wasInert: document.documentElement.inert };
  window.__werkschaftClose = attempt;
  document.documentElement.inert = true;
  Promise.resolve().then(() => window.wsNativeCloseReady()).then(
    ready => { attempt.result = ready === true ? 1 : -1; },
    () => { attempt.result = -2; }
  );
  return 0;
})()`;
const POLL_SCRIPT = (origin) =>
  `window === window.top && location.origin === ${origin} && window.__werkschaftClose ? window.__werkschaftClose.result : -2`;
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

// Detailed draft readiness check distinguishing:
//   'ready'       — login gate or wsNativeCloseReady() resolved true
//   'veto'        — live matching-origin page explicitly returned false
//   'unavailable' — wrong/dead page, missing hook, rejected hook, or timeout
// Callers keeping the current document (e.g. on 'veto') should invoke
// releaseDocument(window) to clear inert state.
async function draftReadyStatus(window, origin, { timeoutMs = DRAFT_DEADLINE_MS, timers = { setTimeout, clearTimeout }, now = Date.now } = {}) {
  const contents = contentsOf(window);
  if (!contents || !origin) return 'unavailable';
  const quoted = JSON.stringify(String(origin));
  const deadline = now() + Math.max(0, timeoutMs);
  let result = await evaluate(contents, START_SCRIPT(quoted), deadline - now(), timers);
  while (result === 0 && now() < deadline) {
    await new Promise((resolve) => timers.setTimeout(resolve, DRAFT_POLL_MS));
    result = await evaluate(contents, POLL_SCRIPT(quoted), deadline - now(), timers);
  }
  if (result === 1) return 'ready';
  if (result === -1) return 'veto';
  return 'unavailable';
}

// close.rs `draft_ready`: asks the pinned dashboard in `window` to save its
// drafts and waits (polling every 40 ms, at most 2 s) for its answer. The
// document is made inert meanwhile; releaseDocument undoes it.
async function draftReady(window, origin, { timers = { setTimeout, clearTimeout }, now = Date.now } = {}) {
  return (await draftReadyStatus(window, origin, { timeoutMs: DRAFT_DEADLINE_MS, timers, now })) === 'ready';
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
  isLocalUrl = defaultIsLocalUrl, quit, setTitle, locale = 'en',
} = {}) {
  const say = logger(log);
  const loc = () => resolveLocale(locale);
  const t = (key, values) => translate(loc(), key, values);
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
      const options = { type, title: heading, message, buttons: [t('common.ok')], defaultId: 0, cancelId: 0, noLink: true };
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
      await inform('warning', t('close.notConnectedTitle'), t('fullStop.notConnected'));
      return false;
    }
    let sessions = null;
    if (runtime && typeof runtime.runningSessions === 'function') {
      try {
        const count = await runtime.runningSessions();
        sessions = Number.isSafeInteger(count) && count >= 0 ? count : null;
      } catch { sessions = null; }
    }
    const question = fullQuitQuestion(sessions, draftsReady, loc());
    if (question !== null && !(await confirm(t('close.quitTitle'), question, t('common.cancel'), t('common.stopAndQuit')))) return false;
    title(t('close.stoppingTitle'));
    // One force-stop offer per full-quit attempt, only after the draft
    // checks above and the question confirm. Without a force seam the
    // report-only inform below preserves the previous behavior.
    let forceOffered = false;
    const offerForceQuit = async (report) => {
      if (forceOffered) return false;
      forceOffered = true;
      if (!runtime || typeof runtime.forceQuitAll !== 'function') {
        await inform(report.type, t('close.fullQuitTitle'), report.message);
        return false;
      }
      const message = `${report.message}\n\n${t('close.forceQuit.message')}`;
      if (!(await confirm(t('close.fullQuitTitle'), message, t('common.cancel'), t('common.forceStopAllWerkschaft')))) {
        say('Full quit force-stop declined');
        return false;
      }
      let result = null;
      try { result = await runtime.forceQuitAll(); } catch { result = null; }
      const ok = !!result && typeof result === 'object' && result.ok === true;
      say(`Full quit force-stop ${ok ? 'succeeded' : 'failed'}`);
      if (ok) return true;
      await inform('warning', t('close.fullQuitTitle'), forceQuitFailureMessage(result, loc()));
      return false;
    };
    let outcome;
    // Bound the graceful stop through the injected timers: a stalled
    // request resolves as a timeout here, and its late settlement is
    // ignored so no second stop can race the force recovery. Time spent
    // waiting for the user to answer the remote-lock rescue modal is
    // NOT counted toward the bound: the budget pauses while that dialog
    // is open and resumes with only the pre-dialog remainder. A rescue
    // prompt arriving after the bound (or after settlement) is answered
    // Cancel without ever showing the dialog, so a late prompt cannot
    // resume the destructive flagged stop the caller's timeout already
    // abandoned for force recovery.
    const stop = await new Promise((resolve) => {
      let settled = false;
      let timer = null;
      let deadline = null;
      let remainingMs = FULL_STOP_BOUND_MS;
      let dialogDepth = 0;
      const currentTime = () => {
        try {
          const value = now();
          return Number.isFinite(value) ? value : null;
        } catch { return null; }
      };
      const clearTimer = () => {
        if (timer !== null) {
          try { timers.clearTimeout(timer); } catch {}
          timer = null;
        }
        deadline = null;
      };
      const finish = (value) => {
        if (settled) return;
        settled = true;
        clearTimer();
        resolve(value);
      };
      const armTimer = () => {
        if (settled || timer !== null || dialogDepth > 0) return;
        const at = currentTime();
        deadline = at === null ? null : at + remainingMs;
        timer = timers.setTimeout(() => finish({ timedOut: true }), Math.max(0, remainingMs));
      };
      const pauseForDialog = () => {
        dialogDepth++;
        if (dialogDepth !== 1) return;
        const at = currentTime();
        if (deadline !== null && at !== null) remainingMs = Math.max(0, deadline - at);
        clearTimer();
      };
      const resumeAfterDialog = () => {
        dialogDepth = Math.max(0, dialogDepth - 1);
        if (dialogDepth === 0) armTimer();
      };
      const confirmRemoteLockRescue = async (prompt) => {
        if (settled) return false;
        pauseForDialog();
        try {
          return await confirm(t('remote.rescue.title'), remoteLockRescueMessage(prompt, loc()), t('common.cancel'), t('common.continue'));
        } finally {
          resumeAfterDialog();
        }
      };
      armTimer();
      Promise.resolve()
        .then(() => {
          if (!runtime || typeof runtime.fullStop !== 'function') throw new Error('the background cannot be reached');
          return runtime.fullStop({ confirmRemoteLockRescue });
        })
        .then(value => finish({ value }), error => finish({ error }));
    });
    if (stop.timedOut) {
      say('Full quit stop timed out; force-stop recovery offered');
      return offerForceQuit(fullStopReport({ kind: 'unknown' }, undefined, loc()));
    }
    if ('error' in stop) {
      // Pass the thrown value itself: fullStopReport reads only its
      // closed-set category, so error text never reaches the dialog.
      return offerForceQuit(fullStopReport(null, stop.error, loc()));
    }
    outcome = normalizeOutcome(stop.value);
    if (outcome.kind !== 'stopped') {
      return offerForceQuit(fullStopReport(outcome, undefined, loc()));
    }
    let exited = outcome.exited;
    if (exited === undefined && typeof runtime.waitStopped === 'function') {
      try { exited = (await runtime.waitStopped(WAIT_STOPPED_MS)) === true; } catch { exited = false; }
    }
    if (exited === false) {
      return offerForceQuit(fullStopReport({ kind: 'stopped' }, undefined, loc()));
    }
    let successor = outcome.successor;
    if (successor === undefined && typeof runtime.successor === 'function') {
      // A client still running outside the stopped sessions may start a new,
      // empty background through its normal recovery. A runtime that did not
      // probe carries no trustworthy external-client count, so this fallback
      // stays the single short probe; the bounded poll lives in the runtime.
      await delay(SUCCESSOR_DELAY_MS);
      try { successor = await runtime.successor(); } catch { successor = null; }
    }
    if (successor) {
      const version = typeof successor === 'string' ? successor : String(successor.version || '');
      await inform('info', t('close.fullQuitTitle'), successorMessage(version, loc()));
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
        : ready || (await confirm(t('close.title'), t('close.message'), t('common.stay'), t('common.close')));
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
    // The main page's draftReadyStatus against `origin`, which may no longer be
    // the pinned one (a daemon that moved). The caller releases the document.
    async draftReadyStatus({ origin = null, timeoutMs = DRAFT_DEADLINE_MS } = {}) {
      const window = main();
      const url = currentUrl(contentsOf(window));
      if (isLocalUrl(url)) return 'ready';
      const targetOrigin = origin || pinOrigin(pinned());
      if (!targetOrigin || !isDashboardUrl(url, targetOrigin)) return 'unavailable';
      return draftReadyStatus(window, targetOrigin, { timeoutMs, timers, now });
    },
    releaseDrafts,
    isClosing: () => closing,
  };
}

module.exports = {
  EXIT, TITLE, STOPPING_TITLE, CLOSE_MESSAGE, NOT_CONNECTED, STOPPED_BUT_RUNNING,
  DRAFT_DEADLINE_MS, DRAFT_POLL_MS, WAIT_STOPPED_MS, SUCCESSOR_DELAY_MS, FULL_STOP_BOUND_MS,
  every, fullQuitQuestion, successorMessage, forceQuitFailureMessage, normalizeOutcome, fullStopReport,
  draftReady, draftReadyStatus, releaseDocument, defaultIsLocalUrl, createExitController,
};
