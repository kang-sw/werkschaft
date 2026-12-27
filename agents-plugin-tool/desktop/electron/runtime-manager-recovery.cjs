'use strict';
// Connection finish/fail/recovery/watch/IPC and full-stop / remote-lock rescue
// / daemon-stop methods extracted verbatim from RuntimeManager.
// Bound via recovery.<method>.call(this, ...) so all this.* calls and injected
// RuntimeManager seams stay identical.

function createRecovery(deps = {}) {
  const path = deps.path || require('node:path');
  const lkg = deps.lkg || require('./lkg.cjs');
  const daemonEndpoint = deps.daemonEndpoint || require('./daemon-endpoint.cjs');
  const daemonConnect = deps.daemonConnect || require('./daemon-connect.cjs');
  const diagnostics = deps.diagnostics || require('./diagnostics.cjs');
  const daemonVersion = deps.daemonVersion || require('./daemon-version.cjs');
  const fullStopDiagnostics = deps.fullStopDiagnostics || require('./full-stop-diagnostics.cjs');
  const cutoverProcess = deps.cutoverProcess || require('./cutover-process.cjs');
  const daemonRecover = deps.daemonRecover || require('./daemon-recover.cjs');
  const helpers = deps.helpers || require('./runtime-manager-helpers.cjs');
  const { delay } = daemonEndpoint;
  const { ConnectionError, sameDaemon, isCutoverOwner } = daemonConnect;
  const { createDiagnostics, report, redact } = diagnostics;
  const { versionCore, sameCore } = daemonVersion;
  const { logFullStopOutcome } = fullStopDiagnostics;
  const { stopPriorDaemonDirect, createCutoverProcessTools } = cutoverProcess;
  const { sanitizeDiagnostics } = daemonRecover;
  const {
    WATCH_MS, RECOVERY_WINDOW_MS, RECOVERY_BURST, WAIT_STOPPED_MS, SUCCESSOR_GRACE_MS,
    SUCCESSOR_POLL_WINDOW_MS, SUCCESSOR_POLL_MS, SUCCESSOR_PROBE_MODES,
    safeFullStopKind, safeFailureCategory, ownValue, validRescueOwnerProof,
    sameOwnerProofValues, validateRescuePlan, buildRemoteLockRescuePrompt,
    floorBelowCutover, floorBelowMinor, versionBelowMinor, notice, fullStopMessage,
    RELOAD_PROBE_INTERVAL_MS, RELOAD_PROBE_TIMEOUT_MS, RELOAD_RECOVERY_WINDOW_MS,
    RELOAD_DRAIN_GRACE_MS, RELOAD_PASSIVE_POLL_MS, RELOAD_PASSIVE_BACKOFF_AFTER_MS,
    WATCH_SIGNAL_DEBOUNCE_MS, WATCH_SIGNAL_COOLDOWN_MS,
  } = helpers;
  // What a starting, stopping or replaced daemon writes in its dashboard directory.
  const WATCH_SIGNAL_FILES = new Set(['endpoint.json', 'startup.json']);

  // shell.rs: refresh the browser cookie unless the open document is kept,
  // recheck the identity, then pin. shouldAbort is asked right before the pin:
  // true gives the finish up with nothing pinned or announced.
  async function _finish(result, lc, { shouldAbort = null } = {}) {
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
    if (shouldAbort && shouldAbort()) throw new ConnectionError('Connection aborted', { code: 'aborted' });
    this._pinned = { daemon, url: daemon.url, origin: daemon.origin, version: daemon.version, source };
    this._lastKnownPort = daemon.endpoint?.port || null;
    this._lastKnownRoot = daemon.root || null;
    const pin = this.pinned();
    this._setStartupProgress(null);
    this.emit('connected', pin);
    const out = { ...pin, refusal: result.refusal, refusalCode: result.refusalCode, notice: notice(result, this.resolvedLocale()),
      fallback: result.fallback, attempted: !!result.attempted, launched: result.launched || null,
      keepDocument, cookie, cookieSet };
    if (result.cutoverDeclined) out.cutoverDeclined = true;
    Object.assign(out, sanitizeDiagnostics(result));
    _syncWatchDir.call(this);
    return out;
  }

  function _sourceOf(result, lc) {
    if (result.fallback || result.lkgEntry) return 'lkg';
    const candidate = result.candidate;
    if (result.became && candidate) return candidate.source;
    const sha = lkg.runningSha(lc.dashboard);
    if (candidate && sha && sha === candidate.binarySha256 && sameCore(versionCore(result.daemon.version), candidate.version)) return candidate.source;
    if (sha && this.lkg.entries().some(entry => entry.binary_sha256.toLowerCase() === sha)) return 'lkg';
    return this.development ? 'development' : 'bundled';
  }

  function _fail(error) {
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
    // Closed-set T0 diagnostics ride the failure object only; the
    // report/payload text stays exactly as before.
    Object.assign(out, sanitizeDiagnostics(failure));
    return out;
  }

  // shell.rs allow_recovery: at most 2 automatic recoveries per 30 s burst.
  function allowRecovery(now = this.now()) {
    if (!this._recovery || now - this._recovery.start >= RECOVERY_WINDOW_MS) this._recovery = { start: now, count: 0 };
    if (this._recovery.count >= RECOVERY_BURST) return false;
    this._recovery.count++;
    return true;
  }

  // shell.rs recover: reconnect (attach to whatever runs) within the burst bound.
  async function recover() {
    if (this._connecting) return this._connecting;
    if (!this.allowRecovery()) throw this._fail(new ConnectionError('Lost connection to the dashboard', { code: 'lost' }));
    return this.connect('recover');
  }

  // One health check of the pinned daemon, shared by the watch timer and
  // nudgeWatch(). Single-flight: a request during a running check is kept as
  // one follow-up, because that check may have been answered before the change.
  async function checkWatch() {
    if (this._watchChecking) { this._watchCheckQueued = true; return; }
    const pin = this._pinned;
    if (!pin || this._connecting || this._applying || this._forceQuitting) return;
    this._watchChecking = true;
    try {
      // A stopWatch() or forceQuitAll() meanwhile makes the answer expected, not a loss.
      if (!(await pin.daemon.isHealthy()) && this._watch && !this._forceQuitting && this._pinned === pin) {
        this._lastKnownPort = pin.daemon.endpoint?.port || this._lastKnownPort;
        this._lastKnownRoot = pin.daemon.root || this._lastKnownRoot;
        this._pinned = null;
        this.emit('lost', 'Dashboard stopped responding');
      }
    } finally {
      this._watchChecking = false;
    }
    const queued = this._watchCheckQueued;
    this._watchCheckQueued = false;
    if (queued && this._watch && this._pinned && !this._connecting && !this._applying && !this._forceQuitting) await checkWatch.call(this);
  }

  // shell.rs watch: every 8 s, a pinned daemon that stopped answering is lost.
  // The timer is the fallback; the endpoint-directory watcher and the shell's
  // failed requests (nudgeWatch) find an external reload at once, at no idle cost.
  function startWatch() {
    if (this._watch) return;
    const tick = async () => {
      this._watch = this.timers.setTimeout(tick, WATCH_MS);
      await checkWatch.call(this);
    };
    this._watch = this.timers.setTimeout(tick, WATCH_MS);
    _syncWatchDir.call(this);
  }

  function stopWatch() {
    if (this._watch) this.timers.clearTimeout(this._watch);
    this._watch = null;
    if (this._watchSignalTimer !== null) this.timers.clearTimeout(this._watchSignalTimer);
    this._watchSignalTimer = null;
    _closeWatchDir.call(this);
    this._watchCheckQueued = false;
    this.stopReloadProbe();
  }

  function _closeWatchDir() {
    const watcher = this._watchWatcher;
    this._watchWatcher = null;
    this._watchWatcherDir = null;
    try { watcher?.close?.(); } catch {}
  }

  // Watches the pinned daemon's endpoint directory while the watch runs. A
  // directory that cannot be watched leaves only the timer.
  function _syncWatchDir() {
    const root = this._watch ? this._pinned?.daemon?.root : null;
    if (!root) return;
    const dir = path.join(root, 'dashboard');
    if (this._watchWatcher && this._watchWatcherDir === dir) return;
    _closeWatchDir.call(this);
    try {
      const watcher = this.watchDir(dir, (_event, filename) => {
        // The directory also holds the daemon's databases and logs: their
        // writes must cost no check. Some platforms name no file at all.
        const name = filename === null || filename === undefined ? null : path.basename(String(filename));
        if (name === null || WATCH_SIGNAL_FILES.has(name)) this.nudgeWatch();
      });
      this._watchWatcher = watcher;
      this._watchWatcherDir = dir;
      watcher?.on?.('error', () => {
        if (this._watchWatcher === watcher) _closeWatchDir.call(this);
        else { try { watcher.close?.(); } catch {} }
      });
    } catch (error) {
      _closeWatchDir.call(this);
      this.log(`Could not watch the daemon endpoint: ${(error && error.code) || 'watch-failed'}`);
    }
  }

  // A hint that the pinned daemon may have gone: checks its health soon. Hints
  // are coalesced and rate-limited, and a healthy daemon ignores them.
  function nudgeWatch() {
    if (!this._watch || !this._pinned || this._connecting || this._applying || this._forceQuitting || this._reloadProbe) return;
    if (this._watchSignalTimer !== null) return;
    // A backward wall-clock step must not stretch the cooldown.
    const since = Math.max(0, this.now() - this._lastWatchSignalCheck);
    const wait = Math.max(WATCH_SIGNAL_DEBOUNCE_MS, WATCH_SIGNAL_COOLDOWN_MS - since);
    this._watchSignalTimer = this.timers.setTimeout(() => {
      this._watchSignalTimer = null;
      this._lastWatchSignalCheck = this.now();
      return checkWatch.call(this);
    }, wait);
  }

  // ---- external/in-place reload probe ------------------------------------

  function reloadState() { return this._reloadState; }

  // Ends the probe loop. Answers a promise that settles (never rejects) with
  // the loop's own recover() when one is still running, else null.
  function stopReloadProbe() {
    const loop = this._reloadProbe;
    this._reloadProbe = null;
    this._reloadState = null;
    if (!loop) return null;
    loop.cancelled = true;
    if (loop.timer !== null) this.timers.clearTimeout(loop.timer);
    loop.timer = null;
    return loop.recovering;
  }

  // Follows a daemon that went away until a healthy one is pinned. Read-only
  // and outside the recover() burst: it launches nothing itself, and calls
  // recover() at most once, after the drain grace with neither a live
  // endpoint.json or startup.json PID nor a startup-status answer.
  //   'reload-state' { mode, stage, seq, total, reason }  on every change
  //   'reload-ready' <the _finish / connect result>       once, then it stops
  // Past the recovery window (or a failed recover) it stays 'failed' and
  // keeps polling slowly, so a late daemon is still picked up, and slower
  // still once that has gone on for RELOAD_PASSIVE_BACKOFF_AFTER_MS.
  function startReloadProbe({ lastPort = null, root = null, passiveOnly = false } = {}) {
    if (this._reloadProbe) {
      if (!passiveOnly) return this._reloadProbe;
      this.stopReloadProbe();
    }
    const startedAt = this.now();
    let graceStartedAt = null;
    let passiveSince = passiveOnly ? startedAt : null;
    let recoverAttempted = false;
    const loop = {
      passive: passiveOnly === true, inRecover: false, recovering: null, cancelled: false, timer: null,
      stop: () => (this._reloadProbe === loop ? this.stopReloadProbe() : null),
    };
    this._reloadProbe = loop;
    const live = () => !loop.cancelled && this._reloadProbe === loop;
    // Another connect, runtime apply, or force-quit helper owns the daemon meanwhile.
    const busy = () => !!(this._connecting || this._applying || this._forceQuitting);

    const setState = ({ mode, stage = null, seq = null, total = null, reason = null }) => {
      if (!live()) return;
      const next = { mode, stage, seq, total, reason };
      const last = this._reloadState;
      if (last && Object.keys(next).every(key => last[key] === next[key])) return;
      this._reloadState = next;
      this.emit('reload-state', next);
    };
    // Passive polling never replaces the failed state.
    const progress = next => { if (!loop.passive) setState(next); };
    const starting = status => progress({ mode: 'reloading', stage: status.stage || 'lock', seq: status.seq, total: status.total });
    const fail = reason => {
      loop.passive = true;
      if (passiveSince === null) passiveSince = this.now();
      setState({ mode: 'failed', reason });
    };
    const ready = result => {
      if (!live()) return;
      this.stopReloadProbe();
      this._failure = null;
      this.emit('reload-ready', result);
    };

    // 'none': nothing healthy is recorded; 'changed': it was healthy but
    // could not be pinned yet; 'done': pinned and reported (or stopped).
    const tryPin = async cacheRoot => {
      let daemon = null;
      try { daemon = await daemonEndpoint.discoverAt(cacheRoot, { fetch: this.fetch, timers: this.timers, now: this.now }); } catch {}
      if (!live()) return 'done';
      if (!daemon) return 'none';
      if (busy()) return 'changed';
      let result;
      try {
        result = await this._finish(
          { daemon, refusal: null, refusalCode: null, fallback: null, attempted: false, launched: null, candidate: null },
          { lastLaunched: null, dashboard: path.join(cacheRoot, 'dashboard') },
          { shouldAbort: () => !live() });
      } catch { return live() ? 'changed' : 'done'; }
      ready(result);
      return 'done';
    };

    // connect() would normally stop this loop; inRecover marks its own call.
    const recoverOnce = async () => {
      recoverAttempted = true;
      const mirror = next => { if (next) progress({ mode: 'reloading', stage: next.stage, seq: next.seq, total: next.total }); };
      loop.inRecover = true;
      this.on('startup-progress', mirror);
      const attempt = this.recover();
      loop.recovering = attempt.then(() => {}, () => {});
      try {
        ready(await attempt);
      } catch (error) {
        if (live()) fail((error && error.message) || 'reload-failed');
      } finally {
        this.removeListener('startup-progress', mirror);
        loop.inRecover = false;
        loop.recovering = null;
      }
    };

    const probeOnce = async () => {
      if (busy()) { graceStartedAt = null; return; }
      let cacheRoot = root || this._lastKnownRoot;
      if (!cacheRoot) {
        try { cacheRoot = daemonEndpoint.activeCacheRoot({ env: this.env, platform: this.platform, cwd: this.cwd }); } catch { cacheRoot = null; }
      }
      let endpoint = null, hint = null;
      if (cacheRoot) {
        try { endpoint = daemonEndpoint.readEndpoint(cacheRoot); } catch {}
        if (endpoint && (await tryPin(cacheRoot)) !== 'none') { graceStartedAt = null; return; }
        try { hint = daemonEndpoint.readStartupHint(cacheRoot); } catch {}
      }
      const status = (port, expected = {}) =>
        daemonEndpoint.probeStartupStatus(this.fetch, port, { timeoutMs: RELOAD_PROBE_TIMEOUT_MS, ...expected });
      // True when a ready answer led to a pin (or to a retry of one).
      const pinnedBy = async answer => answer.ready && !!cacheRoot && (await tryPin(cacheRoot)) !== 'none';

      // A dead PID's startup.json is a crash leftover: treated as absent.
      if (hint && this.isPidAlive(hint.pid)) {
        graceStartedAt = null;
        const answer = await status(hint.port, { expectedPid: hint.pid, expectedBootId: hint.boot_id });
        if (!live()) return;
        if (!answer.ok) progress({ mode: 'indeterminate' });
        else if (!(await pinnedBy(answer))) starting(answer);
        return;
      }
      // The recorded daemon still runs but does not answer: it is draining
      // and still holds the daemon lock, so nothing may be launched over it.
      if (endpoint && this.isPidAlive(endpoint.pid)) {
        graceStartedAt = null;
        progress({ mode: 'draining' });
        return;
      }
      const port = lastPort || this._lastKnownPort;
      if (port) {
        const answer = await status(port);
        if (!live()) return;
        if (answer.ok) {
          graceStartedAt = null;
          if (!(await pinnedBy(answer))) starting(answer);
          return;
        }
      }
      progress({ mode: 'indeterminate' });
      if (loop.passive || recoverAttempted || busy() || !live()) return;
      if (graceStartedAt === null) graceStartedAt = this.now();
      else if (this.now() - graceStartedAt >= RELOAD_DRAIN_GRACE_MS) await recoverOnce();
    };

    const pollDelay = () => {
      if (!loop.passive) return RELOAD_PROBE_INTERVAL_MS;
      return this.now() - passiveSince >= RELOAD_PASSIVE_BACKOFF_AFTER_MS ? WATCH_MS : RELOAD_PASSIVE_POLL_MS;
    };

    const run = async () => {
      loop.timer = null;
      if (!live()) return;
      try { await probeOnce(); } catch (error) {
        this.log(`Reload probe failed: ${error && error.message ? error.message : error}`);
      }
      if (!live()) return;
      if (!loop.passive && this.now() - startedAt >= RELOAD_RECOVERY_WINDOW_MS) fail('timeout');
      if (!live()) return;
      loop.timer = this.timers.setTimeout(run, pollDelay());
    };
    void run();
    return loop;
  }

  // shell.rs copy_login_link: a one-time browser login link to the current
  // dashboard path (a consumed `login` parameter dropped), or null.
  async function loginLink(currentUrl = null) {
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
  async function redeemDrag(ticket) {
    const pin = this._pinned;
    if (!pin) throw new Error('The daemon refused the drag ticket');
    return pin.daemon.dragPaths(String(ticket));
  }

  async function runningSessions() {
    if (!this._pinned) throw new Error('Could not count the running sessions');
    return this._pinned.daemon.runningSessions();
  }

  // endpoint.rs full_stop + wait_stopped + successor, with close.rs's report.
  // -> { kind, remaining?, remainingItems?, failureCategory?, exited, successor: { version } | null, message }
  // Ordinary Full Quit (no argument) stops the pinned daemon. Cutover
  // passes { daemon, lifecycle } explicitly: only that verified prior-
  // minor owner (dynamic against callerVersion, legacy 0.55.x when
  // version-less) may be stopped, after rechecking floor and endpoint
  // identity. No shared mutable context routes ordinary callers into
  // cutover mode.
  async function fullStop(options = null) {
    this.log('full-stop requested');
    const optionKeys = options && typeof options === 'object' && !Array.isArray(options) ? Object.keys(options) : [];
    const ordinary = !options || (optionKeys.every(key => key === 'confirmRemoteLockRescue') &&
      (optionKeys.length === 0 || typeof options.confirmRemoteLockRescue === 'function'));
    if (ordinary) {
      const pin = this._pinned;
      if (!pin) {
        const result = { kind: 'not-connected', exited: false, successor: null,
          message: this.t('fullStop.notConnected') };
        this._logFullStopOutcome(result);
        return result;
      }
      const daemon = pin.daemon;
      const confirm = options && typeof options.confirmRemoteLockRescue === 'function'
        ? options.confirmRemoteLockRescue : null;
      const verifyOwner = async () => {
        if (!this._pinned || !sameDaemon(this._pinned.daemon, daemon)) return false;
        if (typeof daemon.isHealthy === 'function') {
          try { return (await daemon.isHealthy()) === true; } catch { return false; }
        }
        return true;
      };
      return this._stopDaemon(daemon, { stopWatch: true, pollSuccessor: true, confirmRemoteLockRescue: confirm, verifyOwner });
    }
    const expectedDaemon = options.daemon || null;
    const lifecycle = options.lifecycle || null;
    if (!expectedDaemon || !lifecycle) {
      const result = { kind: 'error', exited: false, successor: null,
        message: this.t('cutover.abort.expectedNotIdentified') };
      this._logFullStopOutcome(result);
      return result;
    }
    return this._cutoverFullStop(expectedDaemon, lifecycle, options.callerVersion);
  }

  // Log a full-stop outcome with closed-set kind/category tokens only,
  // then the shared helper's per-item records. The outcome line comes
  // first so the helper's total/logged/omitted summary stays last;
  // kinds the helper says nothing about (stopped, unsupported, ...)
  // still get this record. No raw outcome, message or error is logged.
  // successorProbe (when the stop reached the successor probe) is one
  // closed-set mode token: polled | short | unknown.
  function _logFullStopOutcome(outcome, { successorProbe = null } = {}) {
    const kind = safeFullStopKind(outcome);
    let exited = false;
    try { exited = !!outcome && outcome.exited === true; } catch { exited = false; }
    let rescued = false;
    try { rescued = !!outcome && outcome.rescuedLegacy === true; } catch { rescued = false; }
    const category = safeFailureCategory(outcome);
    const probe = typeof successorProbe === 'string' && SUCCESSOR_PROBE_MODES.has(successorProbe) ? successorProbe : null;
    this.log(`full-stop outcome (kind=${kind} exited=${exited}${category ? ` failureCategory=${category}` : ''}${rescued ? ' rescuedLegacy=true' : ''}${probe ? ` successorProbe=${probe}` : ''})`);
    logFullStopOutcome(line => this.log(line), outcome);
  }

  // Guided remote-lock rescue after an incomplete 409 outcome: strict
  // evidence was already extracted by the daemon from the ORIGINAL
  // remaining items. Only explicit consent to the bounded prompt resumes;
  // the plan itself is never logged, and both the owner revalidation and
  // the daemon's own reverification run before and after the warning.
  async function _rescueRemoteLocks(daemon, original, { legacyCutover, callerVersion, verifyOwner, confirmRemoteLockRescue }) {
    if (typeof daemon.inspectRemoteRescue !== 'function' || typeof daemon.resumeRemoteRescue !== 'function') {
      return original;
    }
    const confirm = typeof confirmRemoteLockRescue === 'function'
      ? confirmRemoteLockRescue : this.confirmRemoteLockRescue;
    if (typeof confirm !== 'function') {
      this.log('remote-lock rescue cancelled');
      return original;
    }
    const revalidate = async () => {
      if (typeof verifyOwner !== 'function') return true;
      try { return (await verifyOwner()) === true; } catch { return false; }
    };
    let plan = null;
    try { plan = await daemon.inspectRemoteRescue(original, { legacyCutover: !!legacyCutover }); }
    catch { plan = null; }
    if (!validateRescuePlan(plan, legacyCutover, callerVersion)) {
      if (plan) this.log('remote-lock rescue refused (reason=invalid-plan)');
      return original;
    }
    if (!(await revalidate())) {
      this.log('remote-lock rescue revalidation failed (phase=before)');
      return original;
    }
    const prompt = buildRemoteLockRescuePrompt(plan, this.resolvedLocale());
    this.log('remote-lock rescue warning shown');
    let allowed = false;
    try { allowed = (await confirm(prompt)) === true; } catch { allowed = false; }
    this.log(allowed ? 'remote-lock rescue confirmed' : 'remote-lock rescue cancelled');
    if (!allowed) return original;
    if (!(await revalidate())) {
      this.log('remote-lock rescue revalidation failed (phase=after)');
      return original;
    }
    this.log('remote-lock rescue resume requested');
    let resumed = null;
    try { resumed = await daemon.resumeRemoteRescue(plan, { legacyCutover: !!legacyCutover, callerVersion }); }
    catch { resumed = { kind: 'unknown' }; }
    if (!resumed || typeof resumed !== 'object' || Array.isArray(resumed)) resumed = { kind: 'unknown' };
    if (!legacyCutover || resumed.kind !== 'stopped') return resumed;
    // A plain stopped with no rescue claim is the endpoint's unflagged
    // recheck succeeding on its own (the blockers changed after
    // consent): an ordinary stop, never a rescue. It carries no
    // rescuedLegacy flag and no dead-owner proof, and the marker keeps
    // the cutover flow from granting any rescue authority (no direct
    // flagged launch, no flagged fallback) for it.
    const claimedRescue = ownValue(resumed, 'rescuedLegacy') === true ||
      (ownValue(resumed, 'rescueOwnerProof') !== undefined && ownValue(resumed, 'rescueOwnerProof') !== null);
    if (!claimedRescue && ownValue(resumed, 'rescuedLegacy') !== true) {
      this.log('remote-lock rescue recheck stopped (ordinary=true)');
      return { kind: 'stopped', rescueRecheckStopped: true };
    }
    const proof = ownValue(resumed, 'rescueOwnerProof');
    if (ownValue(resumed, 'rescuedLegacy') !== true ||
        !validRescueOwnerProof(proof, ownValue(plan, 'version')) ||
        !sameOwnerProofValues(proof, ownValue(plan, 'ownerProof'))) {
      this.log('remote-lock rescue proof invalid');
      return { kind: 'unknown' };
    }
    this.log('remote-lock rescue completed (rescuedLegacy=true)');
    return { kind: 'stopped', rescuedLegacy: true,
      rescueOwnerProof: {
        pid: ownValue(proof, 'pid'),
        version: ownValue(proof, 'version'),
        content_hash: ownValue(proof, 'content_hash'),
      } };
  }

  // The one authenticated stop/wait path shared by Full Quit and cutover:
  // POST /shutdown/all, wait for exit, clear a pin naming this daemon, then
  // report any successor. Full Quit also stops the watch; cutover leaves it
  // running (the connect wrapper restores it on every exit regardless).
  // pollSuccessor (ordinary Full Quit only) widens the successor probe to
  // a bounded poll when the stop's answer reported external launcher
  // clients; every other caller keeps the single SUCCESSOR_GRACE_MS probe.
  async function _stopDaemon(daemon, { stopWatch = false, pollSuccessor = false, legacyCutover = false, callerVersion = null, verifyOwner = null, confirmRemoteLockRescue = null } = {}) {
    let outcome;
    try { outcome = await daemon.fullStop(); } catch (error) {
      // daemon.fullStop throws only before anything was sent, carrying a
      // safe closed-set category; the raw error text is never surfaced.
      // Any other throw is an uncertain stop with no category at all.
      const category = safeFailureCategory(error);
      const result = { kind: 'error', exited: false, successor: null,
        ...(category ? { failureCategory: category } : {}),
        message: fullStopMessage({ kind: 'error', ...(category ? { failureCategory: category } : {}) }, this.resolvedLocale()) };
      this._logFullStopOutcome(result);
      return result;
    }
    if (!outcome || typeof outcome !== 'object' || Array.isArray(outcome)) outcome = { kind: 'unknown' };
    let rescueRecheckStopped = false;
    if (outcome.kind === 'incomplete') {
      const originalOutcome = outcome;
      outcome = await this._rescueRemoteLocks(daemon, outcome, {
        legacyCutover, callerVersion, verifyOwner, confirmRemoteLockRescue,
      });
      // A rescue that replaces the original 409 must not erase its
      // sanitized evidence: log the original outcome (per-item records
      // through logFullStopOutcome) before the replacement outcome is
      // reported. An unchanged refusal returns the original object
      // itself and is logged once, below, with no duplicate.
      if (outcome !== originalOutcome) this._logFullStopOutcome(originalOutcome);
      try { rescueRecheckStopped = !!outcome && outcome.rescueRecheckStopped === true; } catch { rescueRecheckStopped = false; }
    }
    let rescuedLegacyProof = null;
    if (outcome && outcome.kind === 'stopped' && outcome.rescuedLegacy === true) {
      const expectedVersion = typeof daemon.version === 'string' ? daemon.version : null;
      if (!legacyCutover || !validRescueOwnerProof(outcome.rescueOwnerProof, expectedVersion)) {
        this.log('remote-lock rescue proof invalid');
        outcome = { kind: 'unknown' };
      } else {
        rescuedLegacyProof = {
          pid: ownValue(outcome.rescueOwnerProof, 'pid'),
          version: ownValue(outcome.rescueOwnerProof, 'version'),
          content_hash: ownValue(outcome.rescueOwnerProof, 'content_hash'),
        };
      }
    }
    if (outcome.kind !== 'stopped') {
      const result = { ...outcome, kind: safeFullStopKind(outcome), exited: false, successor: null,
        message: fullStopMessage(outcome, this.resolvedLocale()) };
      this._logFullStopOutcome(result);
      return result;
    }
    if (stopWatch) this.stopWatch();
    if (!(await daemon.waitStopped(WAIT_STOPPED_MS))) {
      const result = { kind: 'stopped', exited: false, successor: null, message: this.t('fullStop.stoppedButRunning') };
      this._logFullStopOutcome(result);
      return result;
    }
    if (this._pinned && sameDaemon(this._pinned.daemon, daemon)) this._pinned = null;
    // The count rides only on the final stopped answer; a replacement
    // outcome without it (legacy rescue, ordinary recheck marker, an older
    // daemon, a malformed value) reads as unknown and keeps the short probe.
    const proxySessions = ownValue(outcome, 'proxySessions');
    const known = Number.isSafeInteger(proxySessions) && proxySessions >= 0;
    const successorProbe = !pollSuccessor ? 'short' : !known ? 'unknown' : proxySessions > 0 ? 'polled' : 'short';
    const successor = successorProbe === 'polled'
      ? await this._pollSuccessor(daemon)
      : await this._probeSuccessorOnce(daemon);
    const logMeta = { successorProbe };
    if (!successor) {
      const result = { kind: 'stopped', exited: true, successor: null, message: null };
      if (rescuedLegacyProof) {
        result.rescuedLegacy = true;
        result.rescueOwnerProof = rescuedLegacyProof;
      }
      if (rescueRecheckStopped) result.rescueRecheckStopped = true;
      this._logFullStopOutcome(result, logMeta);
      return result;
    }
    const suffix = successor.version ? this.t('fullStop.successorSuffix', { version: successor.version }) : '';
    const result = { kind: 'stopped', exited: true, successor: { version: successor.version },
      message: this.t('fullStop.successor', { suffix }) };
    if (rescuedLegacyProof) {
      result.rescuedLegacy = true;
      result.rescueOwnerProof = rescuedLegacyProof;
    }
    if (rescueRecheckStopped) result.rescueRecheckStopped = true;
    this._logFullStopOutcome(result, logMeta);
    return result;
  }

  // The single short successor probe: one read after SUCCESSOR_GRACE_MS.
  async function _probeSuccessorOnce(daemon) {
    await delay(this.timers, SUCCESSOR_GRACE_MS);
    try { return (await daemon.successor()) || null; } catch { return null; }
  }

  // The bounded successor poll: one read every SUCCESSOR_POLL_MS through
  // the injected timers, stopping at the first successor or once
  // SUCCESSOR_POLL_WINDOW_MS has passed since the confirmed exit. The read
  // count also caps the window, so a backward wall-clock step cannot stretch it.
  async function _pollSuccessor(daemon) {
    const deadline = this.now() + SUCCESSOR_POLL_WINDOW_MS;
    const reads = Math.ceil(SUCCESSOR_POLL_WINDOW_MS / SUCCESSOR_POLL_MS);
    for (let read = 0; read < reads; read++) {
      await delay(this.timers, SUCCESSOR_POLL_MS);
      let successor = null;
      try { successor = (await daemon.successor()) || null; } catch { successor = null; }
      if (successor) return successor;
      if (this.now() >= deadline) return null;
    }
    return null;
  }

  // One-step direct stop of the verified prior-minor owner for cutover
  // (no remote-lock rescue modal or snapshot dance on this path — that
  // second consent exists only for ordinary Full Quit): floor and
  // endpoint identity are rechecked before capture and again inside
  // the sequence before every later destructive step, the owner proof
  // is captured from authenticated health first (bound to OS listener
  // ownership and the process image hash; the strict legacy 0.55.x
  // proof grammar stays optional — a newer prior minor simply carries
  // no proof and relies on the graceful steps), then /shutdown/all
  // best-effort, /shutdown upgrade fallback, bounded exit waits
  // (endpoint wait plus positive OS death verification in direct
  // cutover only — a stale endpoint record cannot resurrect a killed
  // daemon, and the flagged launch stays reachable on that stale
  // record because discovery of a dead daemon yields no current),
  // and the verified-instance PID termination fallback (with the
  // stall reproof above) run in cutover-process.cjs. Returns the
  // standard full-stop outcome shape plus cutoverOwnerProof on a
  // verified stop.
  //
  // Crossing proof is dynamic against `callerVersion` when supplied:
  // the expected daemon must be a prior minor of the caller and the
  // effective floor (local read, upgraded only by trusted helper
  // evidence via floorWithEvidence when unreadable) must still admit
  // the caller — re-read fresh at every gate, so no force ever runs
  // without a freshly confirmed crossing (e.g. graceful 0.56 -> 0.57
  // instead of skipping straight to the helper). A version-less call
  // keeps the legacy isolated contract exactly: floor below 0.56 and
  // a 0.55.x owner.
  async function _cutoverFullStop(expectedDaemon, lc, callerVersion = null) {
    const callerCore = typeof callerVersion === 'string' ? versionCore(callerVersion) : null;
    const readEffectiveFloor = async () => {
      let floor;
      try { floor = await lc.floor(); } catch { floor = lkg.Floor.UNREADABLE; }
      if ((!floor || floor.kind === 'unreadable') && lc &&
          typeof lc.floorWithEvidence === 'function') {
        try {
          const evidence = await lc.floorWithEvidence(callerVersion);
          if (evidence && evidence.kind !== 'unreadable') floor = evidence;
        } catch {}
      }
      return floor || lkg.Floor.UNREADABLE;
    };
    const floorAdmitsCaller = floor => callerCore
      ? floorBelowMinor(floor, callerCore) : floorBelowCutover(floor);
    const isExpectedPrior = version => callerCore
      ? versionBelowMinor(version, callerCore) : isCutoverOwner(version);
    const verify = async () => {
      const floor = await readEffectiveFloor();
      if (!floorAdmitsCaller(floor)) return { ok: false };
      let daemon = null;
      try { daemon = await lc.discover(); } catch { return { ok: false }; }
      if (!daemon) return { ok: false, missing: true };
      if (!sameDaemon(daemon, expectedDaemon)) return { ok: false };
      if (!isExpectedPrior(daemon.version)) return { ok: false, notOwner: true };
      return { ok: true, daemon };
    };
    const fail = verified => {
      const result = verified.missing
        ? { kind: 'not-connected', exited: false, successor: null,
            message: this.t('cutover.abort.notConnectedRetry') }
        : { kind: 'changed', exited: false, successor: null,
            message: verified.notOwner
              ? this.t('cutover.abort.notOwner')
              : this.t('cutover.abort.stateChangedBeforeStop') };
      this._logFullStopOutcome(result);
      return result;
    };
    let verified = await verify();
    if (!verified.ok) return fail(verified);
    // Recheck immediately before proof capture and the destructive
    // steps: floor and endpoint identity bound to the expected owner
    // (daemon.fullStop re-verifies its own identity again before
    // sending anything, and the direct sequence re-verifies before
    // the upgrade and termination fallbacks).
    verified = await verify();
    if (!verified.ok) return fail(verified);
    let directOutcomeLogged = false;
    const outcome = await stopPriorDaemonDirect({
      daemon: verified.daemon,
      callerVersion,
      verifyOwner: async () => {
        const check = await verify();
        return check.ok ? check.daemon : null;
      },
      // Stall reproof for the PID-termination gate: fresh health may
      // be unavailable exactly when graceful stop has stalled, which
      // must not by itself disable the verified termination — but
      // only the effective floor still below the caller (dynamic) or
      // the cutover (legacy version-less) plus the endpoint record
      // still naming the expected owner (compared privately inside
      // the Daemon; the token never leaves daemon-endpoint) may
      // substitute, and the direct sequence re-proves the OS
      // process instance and listener ownership on top of this,
      // again before any escalation retry. An endpoint owner change
      // or a committed/unreadable floor fails closed.
      reproveOwner: async () => {
        const floor = await readEffectiveFloor();
        if (!floorAdmitsCaller(floor)) return false;
        try {
          return typeof expectedDaemon.endpointUnchanged === 'function' &&
            expectedDaemon.endpointUnchanged() === true;
        } catch { return false; }
      },
      tools: this.cutoverProcessTools || createCutoverProcessTools({ platform: this.platform }),
      log: line => this.log(line),
      logOutcome: outcome => { directOutcomeLogged = true; this._logFullStopOutcome({ ...outcome, exited: false, successor: null }); },
      waitStoppedMs: WAIT_STOPPED_MS,
    });
    const result = outcome && outcome.kind === 'stopped' && outcome.exited === true
      ? outcome
      : { ...outcome, message: fullStopMessage(outcome || {}, this.resolvedLocale()) };
    if (result.exited === true && this._pinned && sameDaemon(this._pinned.daemon, expectedDaemon)) {
      this._pinned = null;
    }
    // The 409 evidence was already logged exactly once via logOutcome
    // (per-item records with the summary last); an incomplete result
    // carries that same base, so logging it again would duplicate the
    // records after the summary. Other kinds (e.g. stopped) emit no
    // per-item records and keep their final outcome line.
    if (!(directOutcomeLogged && result.kind === 'incomplete')) this._logFullStopOutcome(result);
    return result;
  }

  return {
    _finish, _sourceOf, _fail, allowRecovery, recover, startWatch, stopWatch, nudgeWatch,
    startReloadProbe, stopReloadProbe, reloadState,
    loginLink, redeemDrag, runningSessions, fullStop, _logFullStopOutcome,
    _rescueRemoteLocks, _stopDaemon, _probeSuccessorOnce, _pollSuccessor, _cutoverFullStop,
  };
}

module.exports = { createRecovery, ...createRecovery() };
