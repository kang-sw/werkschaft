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
const daemonEndpoint = require('./daemon-endpoint.cjs');
const { activeCacheRoot } = daemonEndpoint;
const daemonConnect = require('./daemon-connect.cjs');
const { ConnectionError } = daemonConnect;
const { NativeLifecycle } = require('./daemon-lifecycle.cjs');
const diagnostics = require('./diagnostics.cjs');
const daemonVersion = require('./daemon-version.cjs');
const fetcher = require('./runtime-fetch.cjs');
const updateFeed = require('./update-feed.cjs');
const fullStopDiagnostics = require('./full-stop-diagnostics.cjs');
const remoteLockRescue = require('./remote-lock-rescue.cjs');
const cutoverProcess = require('./cutover-process.cjs');
const daemonRecover = require('./daemon-recover.cjs');
const { createDaemonRecover, sanitizeResult } = daemonRecover;
const pruner = require('./runtime-prune.cjs');
const i18n = require('./i18n.cjs');
const { resolveLocale, translate } = i18n;
const { createHelpers } = require('./runtime-manager-helpers.cjs');
const { createCutover } = require('./runtime-manager-cutover.cjs');
const { createRecovery } = require('./runtime-manager-recovery.cjs');
const { createUpdates } = require('./runtime-manager-updates.cjs');

const helpers = createHelpers({ daemonVersion, fullStopDiagnostics, remoteLockRescue, i18n });
const cutover = createCutover({ path, fs, lkg, daemonConnect, daemonVersion, daemonRecover, helpers });
const recovery = createRecovery({ path, lkg, daemonEndpoint, daemonConnect, diagnostics, daemonVersion, fullStopDiagnostics, cutoverProcess, daemonRecover, helpers });
const updates = createUpdates({ path, fs, lkg, candidates, daemonEndpoint, daemonConnect, diagnostics, daemonVersion, fetcher, updateFeed, pruner, helpers });
const {
  WATCH_MS, QUARANTINE_CAP, POST_FLOOR_RETAIN_MESSAGE,
  floorBelowCutover, floorUnreadable, notice, fullStopMessage,
} = helpers;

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
    this._forceQuitting = 0;
    this._error = null;
    this._streak = 0;
    this._fetchDisabled = false;
    this._recovery = null;
    this._watch = null;
    // (dir, listener(event, filename)) => watcher with close() and on('error').
    this.watchDir = options.watchDir || ((dir, listener) => fs.watch(dir, { persistent: false }, listener));
    this._watchWatcher = null; // the pinned daemon's endpoint-directory watcher
    this._watchWatcherDir = null;
    this._watchSignalTimer = null;
    this._watchChecking = false;
    this._watchCheckQueued = false;
    this._lastWatchSignalCheck = 0;
    this.isPidAlive = options.isPidAlive || ((pid) => daemonEndpoint.isPidAlive(pid));
    this._lastKnownPort = null;
    this._lastKnownRoot = null;
    this._reloadProbe = null; // the running external-reload probe loop
    this._reloadState = null; // its last { mode, stage, seq, total, reason }
    this.locale = options.locale ?? 'en';
    this.confirmCutoverStopHolders = typeof options.confirmCutoverStopHolders === 'function' ? options.confirmCutoverStopHolders : null;
    this.confirmCutoverForceStop = typeof options.confirmCutoverForceStop === 'function' ? options.confirmCutoverForceStop : null;
    this._injectedRecover = options.daemonRecover || null;
    this._recoverRunner = null;
    this._recoverCache = null;
    this.confirmRemoteLockRescue = typeof options.confirmRemoteLockRescue === 'function' ? options.confirmRemoteLockRescue : null;
    this.cutoverProcessTools = options.cutoverProcessTools || null;
    this._scheduler = new fetcher.FetchScheduler({ timers: this.timers, random: this.random, log: this.log, task: () => this.checkForUpdate() });
  }

  // ---- connection --------------------------------------------------------

  resolvedLocale() { return resolveLocale(this.locale); }

  // All recovery helpers assign through this property, including watch loss,
  // reload probes and cutovers. Invalidate even a same-origin replacement.
  get _pinned() { return this._daemonPin; }
  set _pinned(pin) {
    this._daemonPin = pin;
    this._invalidateWebcards();
  }

  _invalidateWebcards() {
    this._webcardGeneration = Object.freeze({});
    this.emit('webcard-reset');
  }

  // Credential-free, opaque identity, usable only inside main. The UI's pin
  // must name the actual numeric-loopback daemon rather than a pending target.
  webcardPin(origin) {
    const pin = this._pinned;
    const daemon = pin?.daemon;
    const port = daemon?.endpoint?.port;
    if (!Number.isInteger(port) || port < 1 || port > 65535 ||
        this._connecting || this._applying || this._forceQuitting || this._reloadProbe) return null;
    const actual = `http://127.0.0.1:${port}`;
    if (origin !== actual || pin.origin !== actual || daemon.origin !== actual || daemon.url !== `${actual}/`) return null;
    return this._webcardGeneration;
  }

  async lookupWebcard(value, proof) {
    const { pairOf, lookupRegistration } = require('./webcard-subframe.cjs');
    const pair = pairOf(value);
    const pin = this._pinned;
    if (!pair || !proof || this.webcardPin(pin?.origin) !== proof) return null;
    try {
      const result = await lookupRegistration(pin.daemon, pair);
      if (this._pinned !== pin || this.webcardPin(pin.origin) !== proof || typeof result?.active !== 'boolean') return null;
      return result.active;
    } catch { return null; }
  }

  t(key, values) { return translate(this.resolvedLocale(), key, values); }

  pinned() {
    const pin = this._pinned;
    return pin ? { url: pin.url, origin: pin.origin, version: pin.version, source: pin.source } : null;
  }

  info() { return this._pinned ? { version: this._pinned.version, source: this._pinned.source } : null; }

  failure() { return this._failure; }

  startupProgress() { return this._startupProgress; }

  _setStartupProgress(progress) {
    // Go emits {stage:'cutover'|'cutover-recovered', seq:0, total:0}: a
    // named stage with no canonical step number. seq/total 0 are
    // integers and are preserved verbatim — never malformed/dropped.
    const stage = progress && typeof progress === 'object' && typeof progress.stage === 'string' ? progress.stage.trim() : '';
    const next = stage ? {
      stage,
      seq: Number.isInteger(progress.seq) ? progress.seq : null,
      total: Number.isInteger(progress.total) ? progress.total : null,
      locale: this.resolvedLocale(),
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
      daemonRecover: this._daemonRecoverRunner(cache),
      onProgress: (progress) => this._setStartupProgress(progress),
    });
  }

  // connect('connect' | 'recover' | 'replace') -> { url, origin, version, source, refusal, refusalCode,
  //   notice, fallback, keepDocument, cookie }. Throws Error { code, diagnostics (report text), payload }.
  connect(intent = 'connect', options = {}) {
    // A caller's own attempt replaces the reload probe. The probe's recover()
    // does not, nor does a runtime apply: the probe idles while that runs and
    // then picks up whatever daemon it left.
    if (this._reloadProbe && !this._reloadProbe.inRecover && !this._applying) this.stopReloadProbe();
    if (this._connecting) return this._connecting;
    this._invalidateWebcards();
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

  // The vetted-helper runner for this cache root. An injected
  // options.daemonRecover (function or runner object) is the test seam:
  // every action then goes through it and the production spawn is never
  // reached. The runner logs only closed tokens itself.
  _daemonRecoverRunner(cache = null) {
    let resolved = cache;
    if (!resolved) {
      try { resolved = activeCacheRoot({ env: this.env, platform: this.platform, cwd: this.cwd }); } catch { resolved = null; }
    }
    const injected = this._injectedRecover;
    if (injected) {
      const adapter = {
        run: (action, opts = {}) => this._runDaemonRecover(action, { ...opts, cache: opts.cache || resolved }),
        inspect: opts => this._runDaemonRecover('inspect', { ...(opts || {}), cache: (opts && opts.cache) || resolved }),
        cutover: opts => this._runDaemonRecover('cutover', { ...(opts || {}), cache: (opts && opts.cache) || resolved }),
        fullQuit: opts => this._runDaemonRecover('full-quit', { ...(opts || {}), cache: (opts && opts.cache) || resolved }),
      };
      return adapter;
    }
    if (this._recoverRunner && this._recoverCache === resolved) return this._recoverRunner;
    const runner = createDaemonRecover({
      spawn: this.spawn, env: this.env, platform: this.platform, timers: this.timers, log: this.log,
      resourcesDir: this.resourcesDir, development: this.development,
    });
    this._recoverRunner = runner;
    this._recoverCache = resolved;
    return runner;
  }

  async _runDaemonRecover(action, { candidate = null, cache = null } = {}) {
    const failure = subReason => ({ ok: false, crossing: false, sub_reason: subReason });
    try {
      const injected = this._injectedRecover;
      if (injected) {
        const opts = { candidate, cache };
        const raw = typeof injected === 'function' ? await injected(action, opts)
          : typeof injected.run === 'function' ? await injected.run(action, opts)
          : null;
        const result = sanitizeResult(raw);
        this.log(`daemon-recover action=${action} ok=${result.ok} sub_reason=${result.sub_reason || ''}${result.quarantine_path ? ' quarantine=present' : ''}`);
        return result;
      }
      let resolved = cache;
      if (!resolved) resolved = activeCacheRoot({ env: this.env, platform: this.platform, cwd: this.cwd });
      const runner = this._daemonRecoverRunner(resolved);
      return sanitizeResult(await runner.run(action, { candidate, cache: resolved }));
    } catch {
      this.log(`daemon-recover action=${action} ok=false sub_reason=helper_failed`);
      return failure('helper_failed');
    }
  }

  // Explicit user-confirmed hung-Full-Quit recovery for the close flow:
  // the same vetted helper, action full-quit, no floor gate. Returns
  // only { ok, sub_reason?, survivors? } (closed-set sanitized). On
  // success the pin naming the force-stopped daemon and its watch are
  // cleared (only when that same pin is still current, so a daemon
  // pinned by a racing connect is never clobbered); on failure the
  // pin and watch stay exactly as they were.
  async forceQuitAll(options = {}) {
    this._invalidateWebcards();
    const candidate = options && typeof options === 'object' ? (options.candidate || null) : null;
    const cache = options && typeof options === 'object' ? (options.cache || null) : null;
    const pinAtStart = this._pinned;
    this._forceQuitting++;
    let result;
    try {
      result = await this._runDaemonRecover('full-quit', { candidate, cache });
    } finally {
      this._forceQuitting--;
    }
    const out = { ok: result.ok === true };
    if (out.ok) this.stopReloadProbe();
    if (result.sub_reason) out.sub_reason = result.sub_reason;
    if (result.survivors) out.survivors = result.survivors;
    if (out.ok && pinAtStart && this._pinned === pinAtStart) {
      this._pinned = null;
      this.stopWatch();
      this.log('force-quit recovery cleared pin and watch');
    }
    return out;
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

  async _cutoverFlow(intent, options) { return cutover.cutoverFlow.call(this, intent, options); }

  async _finish(result, lc, options) { return recovery._finish.call(this, result, lc, options); }
  _sourceOf(result, lc) { return recovery._sourceOf.call(this, result, lc); }
  _fail(error) { return recovery._fail.call(this, error); }
  allowRecovery(now) { return recovery.allowRecovery.call(this, now); }
  async recover() { return recovery.recover.call(this); }
  startWatch() { return recovery.startWatch.call(this); }
  stopWatch() { return recovery.stopWatch.call(this); }
  nudgeWatch() { return recovery.nudgeWatch.call(this); }
  startReloadProbe(options) { this._invalidateWebcards(); return recovery.startReloadProbe.call(this, options); }
  stopReloadProbe() { return recovery.stopReloadProbe.call(this); }
  reloadState() { return recovery.reloadState.call(this); }
  async loginLink(currentUrl) { return recovery.loginLink.call(this, currentUrl); }
  async redeemDrag(ticket) { return recovery.redeemDrag.call(this, ticket); }
  async runningSessions() { return recovery.runningSessions.call(this); }
  async fullStop(options) { this._invalidateWebcards(); return recovery.fullStop.call(this, options); }
  _logFullStopOutcome(outcome, meta) { return recovery._logFullStopOutcome.call(this, outcome, meta); }
  async _rescueRemoteLocks(daemon, original, options) { return recovery._rescueRemoteLocks.call(this, daemon, original, options); }
  async _stopDaemon(daemon, options) { return recovery._stopDaemon.call(this, daemon, options); }
  async _probeSuccessorOnce(daemon) { return recovery._probeSuccessorOnce.call(this, daemon); }
  async _pollSuccessor(daemon) { return recovery._pollSuccessor.call(this, daemon); }
  async _cutoverFullStop(expectedDaemon, lc, callerVersion) { this._invalidateWebcards(); return recovery._cutoverFullStop.call(this, expectedDaemon, lc, callerVersion); }

  // ---- runtime update ----------------------------------------------------

  runtimeUpdateState() { return updates.runtimeUpdateState.call(this); }
  _emitState() { return updates._emitState.call(this); }
  dismissPending() { return updates.dismissPending.call(this); }
  startAutoFetch() { return updates.startAutoFetch.call(this); }
  stopAutoFetch() { return updates.stopAutoFetch.call(this); }
  channel() { return updates.channel.call(this); }
  _fetchBinaryPath() { return updates._fetchBinaryPath.call(this); }
  async checkForUpdate(target) { return updates.checkForUpdate.call(this, target); }
  _busy() { return updates._busy.call(this); }
  pruneRuntimeUpdates() { return updates.pruneRuntimeUpdates.call(this); }
  async _fetchUpdate(binary, target) { return updates._fetchUpdate.call(this, binary, target); }
  _quarantineDir(dir, version, reason) { return updates._quarantineDir.call(this, dir, version, reason); }
  async applyPending() { this._invalidateWebcards(); return updates.applyPending.call(this); }
  async _postFloorRetainMessage(candidate) { return updates._postFloorRetainMessage.call(this, candidate); }
  async _verify(expected) { return updates._verify.call(this, expected); }
  async _rollback(quarantined) { return updates._rollback.call(this, quarantined); }
}

module.exports = { RuntimeManager, notice, fullStopMessage, WATCH_MS, QUARANTINE_CAP, POST_FLOOR_RETAIN_MESSAGE };
