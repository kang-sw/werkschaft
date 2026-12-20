'use strict';
// RuntimeManager: the Electron shell's daemon lifecycle (daemon.rs + shell.rs
// connection/pin/refusal/watch/login parity) plus the independent ws-mcp
// runtime update (auto-fetch, user-approved apply, quarantine and rollback).
// No Electron import: everything platform-facing is injected.
const { EventEmitter } = require('node:events');
const childProcess = require('node:child_process');
const path = require('node:path');
const fs = require('node:fs');
const identity = require('./identity.cjs');
const lkg = require('./lkg.cjs');
const candidates = require('./runtime-candidates.cjs');
const { activeCacheRoot, checkHealth, discoverAt, delay } = require('./daemon-endpoint.cjs');
const { connectWith, fallBack, ConnectionError, sameDaemon, reopenCutoverOwner, isCutoverOwner } = require('./daemon-connect.cjs');
const { NativeLifecycle } = require('./daemon-lifecycle.cjs');
const { createDiagnostics, report, redact } = require('./diagnostics.cjs');
const { versionCore, sameCore, comparePrecedence } = require('./daemon-version.cjs');
const fetcher = require('./runtime-fetch.cjs');
const { ACTIONS, GITHUB, assetUrl, releaseVersion, matches, parseSemver } = require('./update-feed.cjs');
const pruner = require('./runtime-prune.cjs');

const WATCH_MS = 8000;
const RECOVERY_WINDOW_MS = 30 * 1000;
const RECOVERY_BURST = 2;
const QUARANTINE_CAP = 2;
const WAIT_STOPPED_MS = 20 * 1000;
const SUCCESSOR_GRACE_MS = 1500;
const STOPPED_BUT_RUNNING = 'Every session was stopped, but the background did not exit. Werkschaft stays open.';
const CUTOVER_MINOR = 56;
const CUTOVER_STOP_TITLE = 'Upgrade to 0.56.0 stopped';
const CUTOVER_RECORDS_TITLE = 'Upgrade to 0.56.0 blocked';
const CUTOVER_STILL_ACTIVE = 'Active 0.55.x sessions are still running after the stop request, so the upgrade did not start. Close those sessions, then retry.';
const CUTOVER_NO_HANDOFF = 'Another background started while preparing the upgrade, so the upgrade stopped without touching its sessions. Retry when it is safe to upgrade.';
const CUTOVER_DECLINED = 'The upgrade was declined; the previous version stays running and the staged update was kept.';
const CUTOVER_REFUSAL_CODES = new Set(['cutover-holders-active', 'cutover-records-unresolved']);
const isCutoverCode = code => CUTOVER_REFUSAL_CODES.has(code);

// Only an absent floor or an at-floor below the cutover admits the old
// flow. An unreadable (or missing/unknown) floor is never absence.
function floorBelowCutover(floor) {
  if (!floor || floor.kind === 'unreadable') return false;
  if (floor.kind === 'absent') return true;
  if (floor.kind !== 'at' || !Array.isArray(floor.at)) return false;
  const [major, minor] = floor.at;
  return major < 0 || (major === 0 && minor < CUTOVER_MINOR);
}

const floorUnreadable = floor => !floor || (floor.kind !== 'absent' && floor.kind !== 'at');

function atLeastCutover(version) {
  const core = versionCore(version);
  return !!core && (core[0] > 0 || (core[0] === 0 && core[1] >= CUTOVER_MINOR));
}

// shell.rs Notice: what the dashboard is told once it loads.
function notice(result) {
  if (result.fallback) {
    const version = result.fallback.lkgVersion || '';
    return { kind: 'fallback', version, title: `Werkschaft — Safe Fallback v${version}`,
      text: `Running on Safe Fallback v${version}. The bundled runtime failed to start, so Werkschaft recovered with the last known good version and is checking for a hotfix in the background.` };
  }
  if (result.refusal) return { kind: 'refusal', version: null, title: `Werkschaft — ${result.refusal}`, text: result.refusal };
  return null;
}

function fullStopMessage(outcome) {
  switch (outcome.kind) {
    case 'incomplete': {
      const sessions = outcome.remaining === 1 ? '1 session or job' : `${outcome.remaining} sessions or jobs`;
      return `The full quit is incomplete: ${sessions} could not be stopped, so the background keeps running. Werkschaft stays open.`;
    }
    case 'unsupported': return 'The running background is older than this app and cannot stop its sessions. Nothing was stopped; update the plugin or restart the background, then quit again.';
    case 'unauthorized': return "The background refused this app's credential. Nothing was stopped; retry the connection, then quit again.";
    case 'already-stopping': return 'The background was already stopping, so its sessions were not stopped and may still be running.';
    case 'stopped': return STOPPED_BUT_RUNNING;
    default: return 'Werkschaft could not confirm the full quit. Some sessions or the background may still be running.';
  }
}

const rfc3339 = ms => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
const minorChanged = (a, b) => !a || !b || a[0] !== b[0] || a[1] !== b[1];

class RuntimeManager extends EventEmitter {
  constructor(options = {}) {
    super();
    this.paths = options.paths;
    this.resourcesDir = options.resourcesDir;
    this.apiVersion = options.apiVersion ?? identity.SHELL_API_VERSION;
    this.shellVersion = options.shellVersion || '';
    this.platform = options.platform || process.platform;
    this.arch = options.arch || process.arch;
    this.env = options.env || process.env;
    this.homedir = options.homedir;
    this.fetch = options.fetch || globalThis.fetch;
    this.spawn = options.spawn || childProcess.spawn;
    this.serviceFetch = options.serviceFetch || ((daemon, body) => daemon.runtimeFetch(body));
    this.now = options.now || Date.now;
    this.timers = options.timers || { setTimeout, clearTimeout };
    this.random = options.random || Math.random;
    this.log = options.log || (() => {});
    this.logPath = options.logPath || null;
    this.setCookie = options.setCookie || null; // async ({ url, name, value, maxAge }) => boolean
    this.channelSetting = options.channel; // 'stable' | 'canary' | () => string
    this.python = options.python || (() => identity.pythonAvailable({ platform: this.platform, env: this.env, spawn: this.spawn }));
    this.cwd = options.cwd || process.cwd();
    this.development = this.env.WERKSCHAFT_DAEMON_ROOT || null;
    this.lkg = new lkg.LkgStore(this.paths?.daemonStages || null, { platform: this.platform, log: this.log, now: this.now });
    this._quarantine = null;
    this._protocol = undefined;
    this._pinned = null; // { daemon, url, origin, version, source }
    this._failure = null;
    this._startupProgress = null;
    this._connecting = null;
    this._fetchBinary = null;
    this._launchedOrigin = null; // the runtime-updates (or bundled) dir the last launch staged from
    this._runningSha = null;
    this._fetching = 0;
    this._pruning = null;
    this._pending = null;
    this._dismissed = null;
    this._applying = false;
    this._error = null;
    this._streak = 0;
    this._fetchDisabled = false;
    this._recovery = null;
    this._watch = null;
    this.confirmCutoverStopHolders = typeof options.confirmCutoverStopHolders === 'function' ? options.confirmCutoverStopHolders : null;
    this.quitNow = typeof options.quitNow === 'function' ? options.quitNow : null;
    this.cutoverNotice = typeof options.cutoverNotice === 'function' ? options.cutoverNotice : null;
    this._scheduler = new fetcher.FetchScheduler({ timers: this.timers, random: this.random, log: this.log, task: () => this.checkForUpdate() });
  }

  // ---- connection --------------------------------------------------------

  pinned() {
    const pin = this._pinned;
    return pin ? { url: pin.url, origin: pin.origin, version: pin.version, source: pin.source } : null;
  }

  info() { return this._pinned ? { version: this._pinned.version, source: this._pinned.source } : null; }

  failure() { return this._failure; }

  startupProgress() { return this._startupProgress; }

  _setStartupProgress(progress) {
    const stage = progress && typeof progress === 'object' && typeof progress.stage === 'string' ? progress.stage.trim() : '';
    const next = stage ? {
      stage,
      seq: Number.isInteger(progress.seq) ? progress.seq : null,
      total: Number.isInteger(progress.total) ? progress.total : null,
    } : null;
    if (this._startupProgress === null && next === null) return;
    this._startupProgress = next;
    this.emit('startup-progress', next);
  }

  quarantine() {
    if (!this._quarantine) this._quarantine = candidates.readQuarantine(this.paths.quarantine);
    return this._quarantine;
  }

  bundledProtocol() {
    if (this._protocol === undefined) {
      this._protocol = candidates.bundledProtocol(this.development || path.join(this.resourcesDir || '', 'daemon'));
    }
    return this._protocol;
  }

  _lifecycle({ candidate = null, bundledOnly = false, excludeSha = null } = {}) {
    let cache;
    try { cache = activeCacheRoot({ env: this.env, platform: this.platform, cwd: this.cwd }); } catch (error) {
      throw new ConnectionError(error.message, { code: 'cache-root' });
    }
    const selectFn = candidate ? () => candidate : () => candidates.selectCandidate({
      resourcesDir: this.resourcesDir || '', development: this.development, runtimeUpdates: this.paths.runtimeUpdates,
      quarantine: this.quarantine(), apiVersion: this.apiVersion, platform: this.platform, bundledOnly,
    });
    return new NativeLifecycle({
      cache, resourcesDir: this.resourcesDir, development: this.development, userData: this.paths.userData, stages: this.lkg,
      selectFn, python: this.python, platform: this.platform, env: this.env, spawn: this.spawn, fetch: this.fetch,
      timers: this.timers, now: this.now, log: this.log, logPath: this.logPath, excludeSha,
      onProgress: (progress) => this._setStartupProgress(progress),
    });
  }

  // connect('connect' | 'recover' | 'replace') -> { url, origin, version, source, refusal, refusalCode,
  //   notice, fallback, keepDocument, cookie }. Throws Error { code, diagnostics (report text), payload }.
  connect(intent = 'connect', options = {}) {
    if (this._connecting) return this._connecting;
    this._failure = null;
    this._setStartupProgress(null);
    const attempt = (async () => {
      try {
        return await this._connectWithCutover(intent, options);
      } catch (error) {
        throw this._fail(error);
      }
    })();
    this._connecting = attempt;
    const clear = () => { if (this._connecting === attempt) this._connecting = null; };
    attempt.then(() => { clear(); this.pruneRuntimeUpdates(); }, clear);
    return attempt;
  }

  async _notifyCutover(type, title, message) {
    if (typeof this.cutoverNotice !== 'function') return;
    try { await this.cutoverNotice(type, title, message); } catch (error) {
      this.log(`Could not show the upgrade notice: ${error && error.message ? error.message : error}`);
    }
  }

  async _quitCutover() {
    if (typeof this.quitNow !== 'function') return;
    try { await this.quitNow(); } catch (error) {
      this.log(`Could not quit after declining the upgrade: ${error && error.message ? error.message : error}`);
    }
  }

  async _cutoverState(lc) {
    let floor;
    try { floor = await lc.floor(); } catch { floor = lkg.Floor.UNREADABLE; }
    if (!floor) floor = lkg.Floor.UNREADABLE;
    let current = null;
    let discoverFailed = false;
    try { current = await lc.discover(); } catch { discoverFailed = true; }
    return { floor, floorBelow: floorBelowCutover(floor), floorUnreadable: floorUnreadable(floor),
      current, discoverFailed };
  }

  // Single-flight first-crossing cutover flow shared by connect and applyPending.
  // One confirmation prompt per connect attempt; "No" stays/LKG/quits cleanly
  // without ever starting 0.56 past the refused preflight.
  // The watch must survive this flow: a connected daemon may be stopped
  // mid-flow, and abort paths throw instead of finishing, so restore the
  // watch on every exit (success, abort, or failure) when it was running.
  async _connectWithCutover(intent, options) {
    const watching = !!this._watch;
    try { return await this._cutoverFlow(intent, options); }
    finally { if (watching) this.startWatch(); }
  }

  async _cutoverFlow(intent, options) {
    const diagnostics = { env: this.env, platform: this.platform };
    let activeCandidate = options.candidate || null;
    let lc = null;
    let consent = null;
    const raw = async (opts, cutoverStopHolders, cutoverRetry = false) => {
      const lifecycle = this._lifecycle(opts);
      lc = lifecycle;
      try {
        // Cutover retries pass replacementRetried/cutoverRetry so connectWith
        // never performs an implicit retryConnection launch inside them:
        // retries stay exactly the launches this flow chooses.
        const retryFlags = cutoverRetry ? { replacementRetried: true, cutoverRetry: true } : {};
        const result = await connectWith(lifecycle, intent, { diagnostics, cutoverStopHolders: !!cutoverStopHolders, ...retryFlags });
        return { lc: lifecycle, result, error: null };
      } catch (error) {
        if (error instanceof ConnectionError && isCutoverCode(error.code)) return { lc: lifecycle, result: null, error };
        throw error;
      }
    };
    const finish = async (result, useLc) => this._finish(result, useLc);
    const cutoverOf = (entry) => {
      if (entry.result && isCutoverCode(entry.result.refusalCode)) {
        return { code: entry.result.refusalCode, alive: true, result: entry.result, error: null,
          lc: entry.lc, candidate: entry.result.candidate || activeCandidate };
      }
      if (entry.error && isCutoverCode(entry.error.code)) {
        return { code: entry.error.code, alive: false, result: null, error: entry.error,
          lc: entry.lc, candidate: entry.error.candidate || activeCandidate };
      }
      return null;
    };
    const askConsent = () => {
      if (!consent) {
        consent = (async () => {
          if (typeof this.confirmCutoverStopHolders !== 'function') return false;
          try { return (await this.confirmCutoverStopHolders()) === true; } catch { return false; }
        })();
      }
      return consent;
    };
    const attachCurrent = (daemon, useLc) => finish({
      daemon, refusal: null, refusalCode: null, fallback: null, attempted: true, launched: null, candidate: activeCandidate,
    }, useLc);

    const first = await raw({ ...options }, false);
    const firstCutover = cutoverOf(first);
    if (!firstCutover) return finish(first.result, first.lc);
    activeCandidate = firstCutover.candidate || activeCandidate;
    const retryOptions = activeCandidate ? { ...options, candidate: activeCandidate } : { ...options };
    lc = firstCutover.lc;

    const handleUnresolved = async (entry) => {
      const reason = entry.result ? entry.result.refusal : entry.error.reason;
      await this._notifyCutover('info', CUTOVER_RECORDS_TITLE, reason);
      if (entry.result) return finish(entry.result, entry.lc);
      throw entry.error;
    };
    if (firstCutover.code === 'cutover-records-unresolved') return handleUnresolved(firstCutover);

    const abortCutover = async (message, { lc: context = null, aliveResult = null, lkg: lkgContext = null } = {}) => {
      await this._notifyCutover('warning', CUTOVER_STOP_TITLE, message);
      const useLc = context || lc || firstCutover.lc;
      let current = null;
      try { current = await useLc.discover(); } catch { current = null; }
      if (current) {
        if (lkgContext) {
          return finish({ daemon: current, refusal: message, refusalCode: 'cutover-holders-active', fallback: null,
            attempted: true, launched: null, lkgEntry: lkgContext.lkgEntry, lkgPackage: lkgContext.lkgPackage,
            candidate: activeCandidate }, useLc);
        }
        const base = aliveResult ? { ...aliveResult } : {};
        return finish({ ...base, daemon: current, refusal: message, refusalCode: 'cutover-holders-active',
          attempted: base.attempted !== undefined ? base.attempted : true, candidate: base.candidate || activeCandidate }, useLc);
      }
      throw Object.assign(new ConnectionError(message, { code: 'cutover-holders-active' }), {
        attempted: true, candidate: activeCandidate,
      });
    };

    const flagFallback = async () => {
      const state = await this._cutoverState(lc);
      if (state.current && atLeastCutover(state.current.version) && !isCutoverOwner(state.current.version)) {
        return attachCurrent(state.current, lc);
      }
      if (state.discoverFailed || state.floorUnreadable || !state.floorBelow) {
        return abortCutover('The upgrade state changed or could not be read before the holder stop could run, so the upgrade was not started.', { lc });
      }
      if (state.current) return abortCutover(CUTOVER_NO_HANDOFF, { lc });
      const flagged = await raw(retryOptions, true, true);
      const flaggedCutover = cutoverOf(flagged);
      if (!flaggedCutover) return finish(flagged.result, flagged.lc);
      if (flaggedCutover.code === 'cutover-records-unresolved') return handleUnresolved(flaggedCutover);
      return abortCutover(CUTOVER_STILL_ACTIVE, { lc: flagged.lc, aliveResult: flagged.result || null });
    };

    // Recheck before prompting: a late 0.56+ winner is attached as-is with
    // no modal, and an unreadable or already-committed floor must not
    // trigger the old (pre-floor stop) flow at all.
    const beforeModal = await this._cutoverState(lc);
    if (beforeModal.current && atLeastCutover(beforeModal.current.version) && !isCutoverOwner(beforeModal.current.version)) {
      return attachCurrent(beforeModal.current, lc);
    }
    if (beforeModal.discoverFailed || beforeModal.floorUnreadable || !beforeModal.floorBelow) {
      return abortCutover('The upgrade state changed or could not be read before any session was stopped. Nothing was stopped; retry the connection.',
        { lc, aliveResult: firstCutover.result });
    }

    const yes = await askConsent();
    if (!yes) {
      if (firstCutover.result) {
        // The refusal's daemon may have stopped or been replaced while the
        // prompt was up: revalidate it instead of finishing on that stale
        // result, and stay on whatever eligible background is running now.
        const state = await this._cutoverState(lc);
        if (state.current && sameDaemon(state.current, firstCutover.result.daemon)) {
          return finish({ ...firstCutover.result, daemon: state.current }, lc);
        }
        if (state.current && atLeastCutover(state.current.version) && !isCutoverOwner(state.current.version)) {
          return attachCurrent(state.current, lc);
        }
        if (state.current && isCutoverOwner(state.current.version)) {
          return finish({ ...firstCutover.result, daemon: state.current, cutoverDeclined: true }, lc);
        }
        // Original gone: fall through to the eligible LKG fallback below.
      }
      const opened = await reopenCutoverOwner(lc);
      if (opened.daemon) {
        return finish({ daemon: opened.daemon, refusal: null, refusalCode: null, fallback: null,
          attempted: true, launched: null, lkgEntry: opened.lkgEntry, lkgPackage: opened.lkgPackage,
          cutoverDeclined: true }, firstCutover.lc);
      }
      // A background that appeared while the LKG launch failed is still a
      // safe place to stay when declining; it is never stopped here.
      const settledState = await this._cutoverState(lc);
      if (settledState.current && atLeastCutover(settledState.current.version) && !isCutoverOwner(settledState.current.version)) {
        return attachCurrent(settledState.current, lc);
      }
      if (settledState.current && isCutoverOwner(settledState.current.version)) {
        return finish({ daemon: settledState.current,
          refusal: firstCutover.result ? firstCutover.result.refusal : null,
          refusalCode: firstCutover.result ? firstCutover.code : null, fallback: null,
          attempted: true, launched: null, candidate: activeCandidate, cutoverDeclined: true }, lc);
      }
      await this._quitCutover();
      throw firstCutover.error || Object.assign(
        new ConnectionError(firstCutover.result ? firstCutover.result.refusal : CUTOVER_STILL_ACTIVE, { code: firstCutover.code }),
        { candidate: activeCandidate, attempted: true });
    }

    // Yes: revalidate floor/endpoint after consent. Consent binds only to
    // the daemon named by the original refusal, or to an explicitly
    // reopened 0.55.x LKG owner — never to a replacement 0.55.x process
    // that appeared in between.
    const afterConsent = await this._cutoverState(lc);
    if (afterConsent.current && atLeastCutover(afterConsent.current.version) && !isCutoverOwner(afterConsent.current.version)) {
      return attachCurrent(afterConsent.current, lc);
    }
    if (afterConsent.discoverFailed || afterConsent.floorUnreadable || !afterConsent.floorBelow) {
      return abortCutover('The upgrade state changed or could not be read before any session was stopped. Nothing was stopped; retry the connection.',
        { lc, aliveResult: firstCutover.result });
    }
    let expectedDaemon = null;
    let ownerLkg = null;
    if (firstCutover.result) {
      expectedDaemon = firstCutover.result.daemon;
      if (!afterConsent.current || !sameDaemon(afterConsent.current, expectedDaemon)) {
        return abortCutover('The previous background stopped or changed before the upgrade could continue. Nothing was stopped by the upgrade.',
          { lc, aliveResult: firstCutover.result });
      }
    } else {
      if (afterConsent.current) return abortCutover(CUTOVER_NO_HANDOFF, { lc });
      const opened = await reopenCutoverOwner(lc);
      if (!opened.eligible) return flagFallback();
      if (!opened.daemon) {
        return abortCutover('The last known good 0.55.x background could not be started, so the upgrade did not stop anything.', { lc });
      }
      ownerLkg = opened;
      expectedDaemon = opened.daemon;
    }

    const outcome = await this.fullStop({ daemon: expectedDaemon, lifecycle: lc });
    const ownerContext = { lc, aliveResult: firstCutover.result, lkg: ownerLkg };
    if (!outcome || outcome.kind !== 'stopped' || outcome.exited !== true) {
      const message = (outcome && outcome.message) || fullStopMessage(outcome || {});
      return abortCutover(message, ownerContext);
    }

    // Confirmed stopped + exited: revalidate successor floor and endpoint
    // before acting. Any other successor — a replacement 0.55.x included —
    // is an uncertain handoff: attach only a 0.56+ winner, flag nothing.
    const afterStop = await this._cutoverState(lc);
    if (afterStop.discoverFailed || afterStop.floorUnreadable) {
      return abortCutover('The upgrade state could not be read after stopping the background, so the upgrade was not started.', { lc });
    }
    if (afterStop.current && atLeastCutover(afterStop.current.version) && !isCutoverOwner(afterStop.current.version)) {
      return attachCurrent(afterStop.current, lc);
    }
    if (!afterStop.floorBelow) {
      return abortCutover('The upgrade state changed after stopping the background, so the upgrade was not started.', { lc });
    }
    if (afterStop.current) return abortCutover(CUTOVER_NO_HANDOFF, { lc });

    // Exactly one unflagged retry after the verified stop, then at most one
    // flagged attempt (flagFallback); neither retry launches implicitly.
    const normal = await raw(retryOptions, false, true);
    const normalCutover = cutoverOf(normal);
    if (!normalCutover) return finish(normal.result, normal.lc);
    if (normalCutover.code === 'cutover-records-unresolved') return handleUnresolved(normalCutover);
    if (normalCutover.result) {
      return abortCutover(CUTOVER_STILL_ACTIVE, { lc: normal.lc, aliveResult: normal.result });
    }
    return flagFallback();
  }

  // shell.rs: refresh the browser cookie unless the open document is kept,
  // recheck the identity, then pin.
  async _finish(result, lc) {
    const daemon = result.daemon;
    const retained = this._pinned ? this._pinned.daemon : null;
    const keepDocument = !!result.refusal && sameDaemon(retained, daemon);
    let cookie = null;
    if (!keepDocument) {
      try { cookie = await daemon.browserCookie(); } catch { cookie = null; }
    }
    const still = keepDocument ? await daemon.isHealthy() : await daemon.isCurrent();
    if (!still) throw Object.assign(new ConnectionError('Dashboard changed during connection', { code: 'changed' }),
      { attempted: !!result.attempted, launched: result.launched || null });
    let cookieSet = false;
    if (cookie && this.setCookie) {
      try { cookieSet = !!(await this.setCookie({ url: daemon.url, name: cookie.name, value: cookie.value, maxAge: cookie.maxAge })); } catch {}
    }
    if (!cookieSet) this.log('Browser cookie unavailable; loading the daemon login gate if needed');
    const launchedCandidate = lc.lastLaunched || null;
    if (launchedCandidate) {
      this._fetchBinary = launchedCandidate.binary;
      this._launchedOrigin = launchedCandidate.origin || null;
    }
    this._runningSha = lkg.runningSha(lc.dashboard);
    const source = this._sourceOf(result, lc);
    this._pinned = { daemon, url: daemon.url, origin: daemon.origin, version: daemon.version, source };
    const pin = this.pinned();
    this._setStartupProgress(null);
    this.emit('connected', pin);
    const out = { ...pin, refusal: result.refusal, refusalCode: result.refusalCode, notice: notice(result),
      fallback: result.fallback, attempted: !!result.attempted, launched: result.launched || null,
      keepDocument, cookie, cookieSet };
    if (result.cutoverDeclined) out.cutoverDeclined = true;
    return out;
  }

  _sourceOf(result, lc) {
    if (result.fallback || result.lkgEntry) return 'lkg';
    const candidate = result.candidate;
    if (result.became && candidate) return candidate.source;
    const sha = lkg.runningSha(lc.dashboard);
    if (candidate && sha && sha === candidate.binarySha256 && sameCore(versionCore(result.daemon.version), candidate.version)) return candidate.source;
    if (sha && this.lkg.entries().some(entry => entry.binary_sha256.toLowerCase() === sha)) return 'lkg';
    return this.development ? 'development' : 'bundled';
  }

  _fail(error) {
    const failure = error instanceof ConnectionError ? error : new ConnectionError(String(error && error.message || error), { code: error && error.code || 'connect-failed' });
    const payload = failure.diagnostics && typeof failure.diagnostics === 'object' ? { ...failure.diagnostics }
      : createDiagnostics(failure.reason, { logPath: this.logPath, env: this.env, platform: this.platform });
    // logPath and stderrTail are redacted when stored; the free-text rest here.
    for (const key of ['reason', 'detail', 'path']) {
      if (typeof payload[key] === 'string') payload[key] = redact(payload[key], { env: this.env, platform: this.platform });
    }
    this._pinned = null;
    this._failure = payload;
    this._setStartupProgress(null);
    this.log(payload.reason);
    const out = new Error(payload.reason);
    Object.assign(out, { code: failure.code, reason: payload.reason, pythonRequired: failure.pythonRequired,
      payload, diagnostics: report(payload),
      attempted: !!failure.attempted, launched: failure.launched || null });
    return out;
  }

  // shell.rs allow_recovery: at most 2 automatic recoveries per 30 s burst.
  allowRecovery(now = this.now()) {
    if (!this._recovery || now - this._recovery.start >= RECOVERY_WINDOW_MS) this._recovery = { start: now, count: 0 };
    if (this._recovery.count >= RECOVERY_BURST) return false;
    this._recovery.count++;
    return true;
  }

  // shell.rs recover: reconnect (attach to whatever runs) within the burst bound.
  async recover() {
    if (this._connecting) return this._connecting;
    if (!this.allowRecovery()) throw this._fail(new ConnectionError('Lost connection to the dashboard', { code: 'lost' }));
    return this.connect('recover');
  }

  // shell.rs watch: every 8 s, a pinned daemon that stopped answering is lost.
  startWatch() {
    if (this._watch) return;
    const tick = async () => {
      this._watch = this.timers.setTimeout(tick, WATCH_MS);
      const pin = this._pinned;
      if (!pin || this._connecting || this._applying) return;
      if (await pin.daemon.isHealthy()) return;
      if (this._pinned === pin) {
        this._pinned = null;
        this.emit('lost', 'Dashboard stopped responding');
      }
    };
    this._watch = this.timers.setTimeout(tick, WATCH_MS);
  }

  stopWatch() {
    if (this._watch) this.timers.clearTimeout(this._watch);
    this._watch = null;
  }

  // shell.rs copy_login_link: a one-time browser login link to the current
  // dashboard path (a consumed `login` parameter dropped), or null.
  async loginLink(currentUrl = null) {
    const pin = this._pinned;
    if (!pin || this._connecting) return null;
    let target = '/';
    if (currentUrl) {
      try {
        const url = new URL(currentUrl);
        if (url.origin === pin.origin) {
          url.searchParams.delete('login');
          target = url.pathname + url.search + url.hash;
        }
      } catch {}
    }
    try { return await pin.daemon.browserLoginLink(target); } catch { return null; }
  }

  // endpoint.rs drag_paths (bearer + cookie + Origin). Throws when refused.
  async redeemDrag(ticket) {
    const pin = this._pinned;
    if (!pin) throw new Error('The daemon refused the drag ticket');
    return pin.daemon.dragPaths(String(ticket));
  }

  async runningSessions() {
    if (!this._pinned) throw new Error('Could not count the running sessions');
    return this._pinned.daemon.runningSessions();
  }

  // endpoint.rs full_stop + wait_stopped + successor, with close.rs's report.
  // -> { kind, remaining?, exited, successor: { version } | null, message, error? }
  // Ordinary Full Quit (no argument) stops the pinned daemon. Cutover
  // passes { daemon, lifecycle } explicitly: only that verified 0.55.x
  // owner may be stopped, after rechecking floor and endpoint identity.
  // No shared mutable context routes ordinary callers into cutover mode.
  async fullStop(options = null) {
    if (!options) {
      const pin = this._pinned;
      if (!pin) {
        return { kind: 'not-connected', exited: false, successor: null,
          message: 'Werkschaft is not connected to the background, so nothing was stopped. Connect with Connection → Retry, then quit again.' };
      }
      return this._stopDaemon(pin.daemon, { stopWatch: true });
    }
    const expectedDaemon = options.daemon || null;
    const lifecycle = options.lifecycle || null;
    if (!expectedDaemon || !lifecycle) {
      return { kind: 'error', exited: false, successor: null,
        message: 'Nothing was stopped: the expected 0.55.x background was not identified.' };
    }
    return this._cutoverFullStop(expectedDaemon, lifecycle);
  }

  // The one authenticated stop/wait path shared by Full Quit and cutover:
  // POST /shutdown/all, wait for exit, clear a pin naming this daemon, then
  // report any successor. Full Quit also stops the watch; cutover leaves it
  // running (the connect wrapper restores it on every exit regardless).
  async _stopDaemon(daemon, { stopWatch = false } = {}) {
    let outcome;
    try { outcome = await daemon.fullStop(); } catch (error) {
      return { kind: 'error', exited: false, successor: null, error: error.message, message: `Nothing was stopped: ${error.message}.` };
    }
    if (outcome.kind !== 'stopped') return { ...outcome, exited: false, successor: null, message: fullStopMessage(outcome) };
    if (stopWatch) this.stopWatch();
    if (!(await daemon.waitStopped(WAIT_STOPPED_MS))) return { kind: 'stopped', exited: false, successor: null, message: STOPPED_BUT_RUNNING };
    if (this._pinned && sameDaemon(this._pinned.daemon, daemon)) this._pinned = null;
    await delay(this.timers, SUCCESSOR_GRACE_MS);
    const successor = await daemon.successor();
    if (!successor) return { kind: 'stopped', exited: true, successor: null, message: null };
    const version = successor.version ? ` (version ${successor.version})` : '';
    return { kind: 'stopped', exited: true, successor: { version: successor.version },
      message: `Every session and the background were stopped, but another client still running outside Werkschaft has since started a new, empty background${version}.` };
  }

  async _cutoverFullStop(expectedDaemon, lc) {
    const verify = async () => {
      let floor;
      try { floor = await lc.floor(); } catch { floor = lkg.Floor.UNREADABLE; }
      if (!floorBelowCutover(floor)) return { ok: false };
      let daemon = null;
      try { daemon = await lc.discover(); } catch { return { ok: false }; }
      if (!daemon) return { ok: false, missing: true };
      if (!sameDaemon(daemon, expectedDaemon)) return { ok: false };
      if (!isCutoverOwner(daemon.version)) return { ok: false, notOwner: true };
      return { ok: true, daemon };
    };
    const fail = verified => verified.missing
      ? { kind: 'not-connected', exited: false, successor: null,
          message: 'Werkschaft is not connected to the background, so nothing was stopped. Retry the connection, then try the upgrade again.' }
      : { kind: 'changed', exited: false, successor: null,
          message: verified.notOwner
            ? 'The running background is not the expected 0.55.x version, so nothing was stopped.'
            : 'The upgrade state changed before the background was stopped. Nothing was stopped; retry the connection.' };
    let verified = await verify();
    if (!verified.ok) return fail(verified);
    // Recheck immediately before the destructive POST: floor and endpoint
    // identity bound to the expected owner (daemon.fullStop re-verifies its
    // own identity again before sending anything).
    verified = await verify();
    if (!verified.ok) return fail(verified);
    return this._stopDaemon(verified.daemon);
  }

  // ---- runtime update ----------------------------------------------------

  runtimeUpdateState() {
    const pending = this._pending && this._pending.version !== this._dismissed
      ? { version: this._pending.version, current: this._pending.current, channel: this._pending.channel, minorChange: this._pending.minorChange }
      : null;
    return { pending, applying: this._applying, error: this._error };
  }

  _emitState() { this.emit('runtime-update', this.runtimeUpdateState()); }

  dismissPending() {
    if (!this._pending || this._dismissed === this._pending.version) return;
    this._dismissed = this._pending.version;
    this._emitState();
  }

  startAutoFetch() {
    if (this._fetchDisabled || this.development) return false;
    this._scheduler.start();
    return true;
  }

  stopAutoFetch() { this._scheduler.stop(); }

  channel() { return fetcher.channelFrom(this.channelSetting, this.env); }

  _fetchBinaryPath() {
    if (this._fetchBinary && fs.existsSync(this._fetchBinary)) return this._fetchBinary;
    const newest = this.lkg.entries()[0];
    if (newest && this.lkg.stages) {
      const binary = path.join(this.lkg.stages, newest.stage, this.platform === 'win32' ? 'ws-mcp.exe' : 'ws-mcp');
      if (fs.existsSync(binary)) return binary;
    }
    return null;
  }

  // One service fetch (CLI fallback when unavailable). Sets the pending update when a newer runtime
  // is staged. Returns the parsed answer (or null).
  // A fetch never overlaps a prune (which stops at its next removal), and the
  // fetch's own completion is a safe point to prune at.
  async checkForUpdate(target = null) {
    if (this._fetchDisabled || this.development || !this._pinned) return null;
    const binary = this._fetchBinaryPath();
    if (!binary) return null;
    this._fetching++;
    try {
      if (this._pruning) await this._pruning;
      return await this._fetchUpdate(binary, target);
    } finally {
      this._fetching--;
      this.pruneRuntimeUpdates();
    }
  }

  _busy() { return !!(this._connecting || this._applying || this._fetching); }

  // Removes superseded runtime-updates dirs (runtime-prune.cjs) unless a
  // fetch, connect or apply is in flight. -> the prune promise, or null.
  pruneRuntimeUpdates() {
    if (this.development || !this.paths?.runtimeUpdates || this._pruning || this._busy()) return null;
    let quarantine = [];
    try { quarantine = this.quarantine(); } catch {}
    const options = { runtimeUpdates: this.paths.runtimeUpdates, quarantine, platform: this.platform, now: this.now(),
      keepDirs: [this._launchedOrigin, this._pending && this._pending.dir],
      keepSha: [this._runningSha, ...this.lkg.entries().map(entry => entry.binary_sha256)] };
    const run = pruner.prune(options, { busy: () => this._busy() }).then(outcome => {
      if (outcome.removed.length) this.log(`Pruned runtime updates: ${outcome.removed.join(', ')}`);
      for (const failed of outcome.failed) this.log(`Could not prune runtime update ${failed.name}: ${failed.error}`);
      return outcome;
    }, error => { this.log(`Could not prune runtime updates: ${error.message}`); return null; })
      .finally(() => { if (this._pruning === run) this._pruning = null; });
    this._pruning = run;
    return run;
  }

  async _fetchUpdate(binary, target = null) {
    if (!this._pinned) return null;
    const current = this._pinned.version;
    if (target && (!releaseVersion(target.version) || !Object.values(ACTIONS).includes(target.action))) {
      throw new Error('The runtime update target is invalid.');
    }
    const channel = target ? target.action === ACTIONS.CANARY ? 'canary' : 'stable' : this.channel();
    const returning = target?.action === ACTIONS.STABLE_RETURN;
    if (returning && parseSemver(current)?.pre.length === 0) {
      return { status: 'up-to-date', version: current };
    }
    const options = { channel, into: this.paths.runtimeUpdates, shellApi: this.apiVersion,
      currentVersion: returning ? null : current, mcpProtocol: this.bundledProtocol() };
    const manifestUrl = target ? assetUrl(GITHUB, 'v' + target.version, 'ws-mcp-runtime.json') : undefined;
    let result;
    try {
      result = await this.serviceFetch(this._pinned.daemon, {
        channel, into: options.into, shell_api: options.shellApi,
        current_version: options.currentVersion || undefined, mcp_protocol: options.mcpProtocol,
        manifest_url: manifestUrl,
      });
    } catch {
      // A failed/invalid service answer is terminal: never launch a second fetch.
      result = { status: 'error', error: 'Runtime update service request failed.' };
    }
    let exitCode = null, stderr = '';
    if (result === null) {
      const args = fetcher.fetchArgs(options);
      if (manifestUrl) args.push('--manifest-url', manifestUrl);
      ({ result, exitCode, stderr } = await fetcher.runFetch({ spawn: this.spawn, binary, args, cwd: path.dirname(binary),
        env: this.env, platform: this.platform, timers: this.timers }));
    }
    if (!result) {
      this.log(`Runtime update check gave no answer (exit code ${exitCode}): ${redact(stderr.trim().slice(-400), { env: this.env, platform: this.platform })}`);
      return null;
    }
    if (target && result.version && result.version !== target.version) {
      this.log('The signed runtime version differs from the selected release.');
      return { status: 'error', error: 'The runtime version differs from the selected release.' };
    }
    if (result.status !== 'installed' && result.status !== 'present') {
      if (result.status !== 'up-to-date') this.log(`Runtime update check: ${result.status}${result.error ? ` (${result.error})` : ''}`);
      return result;
    }
    // SemVer 2.0 precedence, as the Go fetch decides: canary.1 -> canary.2 and
    // canary.N -> the release of the same core are updates.
    const offered = versionCore(result.version), running = versionCore(current);
    const order = comparePrecedence(result.version, current);
    if (!offered || !running || order === null ||
        (returning ? !matches(ACTIONS.STABLE_RETURN, releaseVersion(result.version), parseSemver(current)) : order <= 0) ||
        typeof result.dir !== 'string') return result;
    if (this._pending && this._pending.version === result.version && this._pending.dir === result.dir) {
      if (target && this._dismissed === result.version) {
        this._dismissed = null;
        this._emitState();
      }
      return result;
    }
    try {
      candidates.stagedCandidate({ dir: result.dir, quarantine: this.quarantine(), apiVersion: this.apiVersion,
        mcpProtocol: this.bundledProtocol(), platform: this.platform });
    } catch (error) {
      this.log(`The fetched runtime ${result.version} cannot be used: ${error.message}`);
      return target ? { status: 'error', error: 'The downloaded runtime cannot be used: ' + error.message } : result;
    }
    this._dismissed = null;
    this._pending = { version: result.version, current, channel: result.channel || channel, dir: result.dir,
      minorChange: minorChanged(offered, running) };
    this._error = null;
    this._emitState();
    return result;
  }

  _quarantineDir(dir, version, reason) {
    try {
      this._quarantine = candidates.addQuarantine(this.paths.quarantine, this.quarantine(),
        { dir: path.basename(dir), version, reason, at: rfc3339(this.now()) });
    } catch (error) { this.log(`Could not record the quarantine of ${path.basename(dir)}: ${error.message}`); }
    this._streak++;
    this.log(`Quarantined runtime update ${path.basename(dir)}: ${reason}`);
    if (this._streak >= QUARANTINE_CAP) {
      this._fetchDisabled = true;
      this.stopAutoFetch();
      this.log('Runtime auto-update paused until Werkschaft restarts');
    }
  }

  // Only after the user approved the dashboard banner: --replace onto the
  // pending runtime, verify /health, else quarantine and roll back.
  async applyPending() {
    const pending = this._pending;
    if (!pending) return { ok: false, error: 'no-pending' };
    if (this._applying) return { ok: false, error: 'busy' };
    if (this._connecting) { try { await this._connecting; } catch {} }
    this._applying = true;
    this._error = null;
    this._emitState();
    const finish = (ok, error = null, keepPending = false) => {
      this._applying = false;
      this._error = error;
      if (ok || !keepPending) { this._pending = null; this._dismissed = null; }
      this._emitState();
      return ok ? { ok: true } : { ok: false, error };
    };
    const expected = pending.version;
    let candidate;
    try {
      candidate = candidates.stagedCandidate({ dir: pending.dir, quarantine: this.quarantine(), apiVersion: this.apiVersion,
        mcpProtocol: this.bundledProtocol(), platform: this.platform });
    } catch (error) {
      this._quarantineDir(pending.dir, pending.version, error.message);
      return finish(false, error.message);
    }
    let result = null, failure = null;
    try { result = await this.connect('replace', { candidate }); } catch (error) { failure = error; }
    // A first-crossing cutover refusal (including the consent modal path) is a
    // holder/record state, not a bad package: keep the pending dir intact.
    if (failure && isCutoverCode(failure.code)) return finish(false, failure.message, true);
    if (result && result.cutoverDeclined) return finish(false, result.refusal || CUTOVER_DECLINED, true);
    if (result && !result.refusal) {
      const verdict = await this._verify(expected);
      if (verdict === null) {
        this._streak = 0;
        const done = finish(true);
        this.pruneRuntimeUpdates();
        return done;
      }
      failure = Object.assign(new Error(verdict), { attempted: true });
    } else if (result && result.refusal) {
      if (isCutoverCode(result.refusalCode)) return finish(false, result.refusal, true);
      // A handoff that attached an older winner still attempted this runtime.
      // Preserve the live version diagnostic and quarantine that failed update.
      const reason = result.attempted && result.refusalCode === 'older-attached'
        ? await this._verify(expected) || result.refusal : result.refusal;
      failure = Object.assign(new Error(reason), { attempted: result.attempted ||
        result.refusalCode === 'replacement-failed' || result.refusalCode === 'staging-failed' });
    }
    if (!failure.attempted) return finish(false, failure.message, true);
    this._quarantineDir(pending.dir, pending.version, failure.message);
    await this._rollback(candidate);
    return finish(false, failure.message);
  }

  // A fresh /health: the ws-dashboard service at the expected version (equal
  // SemVer precedence: an update within one core, canary.1 -> canary.2, must
  // not verify against the daemon it was meant to replace).
  async _verify(expected) {
    const pin = this._pinned;
    if (!pin) return 'No daemon is connected after the update';
    try {
      const { health } = await checkHealth(this.fetch, pin.daemon.endpoint);
      if (health.service !== 'ws-dashboard') return 'The updated daemon is not the dashboard service';
      if (comparePrecedence(health.version, expected) !== 0) return `The updated daemon reports version ${health.version || 'unknown'}`;
      return null;
    } catch (error) { return error.message; }
  }

  // Attach to whatever still runs (sessions are never stopped to roll back);
  // else start the newest LKG stage (never the quarantined binary), then the
  // bundled package.
  async _rollback(quarantined) {
    let cache;
    try { cache = activeCacheRoot({ env: this.env, platform: this.platform, cwd: this.cwd }); } catch { return false; }
    const running = await discoverAt(cache, { fetch: this.fetch, timers: this.timers, now: this.now }).catch(() => null);
    if (running) {
      try { await this.connect('recover'); return true; } catch {}
    }
    const excludeSha = new Set([String(quarantined.binarySha256).toLowerCase()]);
    try {
      const lc = this._lifecycle({ excludeSha, bundledOnly: true });
      if (!(await lc.discover())) {
        const d = lc.diagnostics('The runtime update failed; starting the last known good stage');
        const result = await fallBack(lc, d.reason, d, null, 'launch-failed');
        await this._finish(result, lc);
        return true;
      }
    } catch (error) {
      this._setStartupProgress(null);
      this.log(`Rollback to the last known good stage failed: ${error.message}`);
    }
    try { await this.connect('connect', { bundledOnly: true, excludeSha }); return true; } catch (error) {
      this.log(`Rollback to the bundled daemon failed: ${error.message}`);
      this.emit('lost', error.message);
      return false;
    }
  }
}

module.exports = { RuntimeManager, notice, fullStopMessage, WATCH_MS, QUARANTINE_CAP };
