'use strict';
// Runtime update auto-fetch, check, quarantine, apply, verify, and rollback
// methods extracted verbatim from RuntimeManager.
// Bound via updates.<method>.call(this, ...) so all this.* calls and injected
// RuntimeManager seams stay identical.

function createUpdates(deps = {}) {
  const path = deps.path || require('node:path');
  const fs = deps.fs || require('node:fs');
  const lkg = deps.lkg || require('./lkg.cjs');
  const candidates = deps.candidates || require('./runtime-candidates.cjs');
  const daemonEndpoint = deps.daemonEndpoint || require('./daemon-endpoint.cjs');
  const daemonConnect = deps.daemonConnect || require('./daemon-connect.cjs');
  const diagnostics = deps.diagnostics || require('./diagnostics.cjs');
  const daemonVersion = deps.daemonVersion || require('./daemon-version.cjs');
  const fetcher = deps.fetcher || require('./runtime-fetch.cjs');
  const updateFeed = deps.updateFeed || require('./update-feed.cjs');
  const pruner = deps.pruner || require('./runtime-prune.cjs');
  const helpers = deps.helpers || require('./runtime-manager-helpers.cjs');
  const { activeCacheRoot, checkHealth, discoverAt } = daemonEndpoint;
  const { fallBack } = daemonConnect;
  const { redact } = diagnostics;
  const { versionCore, sameCore, comparePrecedence } = daemonVersion;
  const { ACTIONS, GITHUB, assetUrl, releaseVersion, matches, parseSemver } = updateFeed;
  const { QUARANTINE_CAP, isCutoverCode, candidateVersionText, rfc3339, minorChanged } = helpers;

  function runtimeUpdateState() {
    const pending = this._pending && this._pending.version !== this._dismissed
      ? { version: this._pending.version, current: this._pending.current, channel: this._pending.channel, minorChange: this._pending.minorChange }
      : null;
    return { pending, applying: this._applying, error: this._error };
  }

  function _emitState() { this.emit('runtime-update', this.runtimeUpdateState()); }

  function dismissPending() {
    if (!this._pending || this._dismissed === this._pending.version) return;
    this._dismissed = this._pending.version;
    this._emitState();
  }

  function startAutoFetch() {
    if (this._fetchDisabled || this.development) return false;
    this._scheduler.start();
    return true;
  }

  function stopAutoFetch() { this._scheduler.stop(); }

  function channel() { return fetcher.channelFrom(this.channelSetting, this.env); }

  function _fetchBinaryPath() {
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
  async function checkForUpdate(target = null) {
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

  function _busy() { return !!(this._connecting || this._applying || this._fetching); }

  // Removes superseded runtime-updates dirs (runtime-prune.cjs) unless a
  // fetch, connect or apply is in flight. -> the prune promise, or null.
  function pruneRuntimeUpdates() {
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

  async function _fetchUpdate(binary, target = null) {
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

  function _quarantineDir(dir, version, reason) {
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
  async function applyPending() {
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
    if (result && result.cutoverDeclined) return finish(false, result.refusal || this.t('cutover.abort.declined'), true);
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
    // Re-read the floor before generic quarantine/rollback: the failed
    // attempt may itself have committed the floor (first crossing or
    // post-floor restart). With no eligible LKG at/above the floor
    // (excluding the failed candidate itself, re-open validated), the
    // candidate is retained for a forward retry instead of being
    // quarantined; an eligible fallback (including a same-minor
    // 0.56.0 for a failed 0.56.1) keeps ordinary rollback.
    const retained = await this._postFloorRetainMessage(candidate);
    if (retained) return finish(false, retained, true);
    this._quarantineDir(pending.dir, pending.version, failure.message);
    await this._rollback(candidate);
    return finish(false, failure.message);
  }

  // POST_FLOOR_RETAIN_MESSAGE when a failed candidate committed (or
  // is at/above) the daemon-minor floor and no re-open-validated LKG
  // at/above that floor exists besides the candidate itself; else null
  // (ordinary quarantine/rollback applies).
  async function _postFloorRetainMessage(candidate) {
    let floor;
    let lc;
    const excludeSha = new Set();
    if (candidate && typeof candidate.binarySha256 === 'string' && candidate.binarySha256) {
      excludeSha.add(candidate.binarySha256.toLowerCase());
    }
    try {
      lc = this._lifecycle({ excludeSha });
      floor = await lc.floor();
    } catch { return null; }
    if (!floor || floor.kind !== 'at' || !Array.isArray(floor.at)) return null;
    const candidateCore = versionCore(candidateVersionText(candidate));
    if (!candidateCore) return null;
    const atOrAboveFloor = candidateCore[0] > floor.at[0] ||
      (candidateCore[0] === floor.at[0] && candidateCore[1] >= floor.at[1]);
    if (!atOrAboveFloor) return null;
    let usable;
    try { usable = lkg.eligible(this.lkg.entries(), floor, excludeSha); }
    catch { usable = []; }
    for (const entry of usable) {
      try {
        const pkg = await lc.reopen(entry);
        const actual = candidateVersionText(pkg);
        if (actual && versionCore(actual) && !sameCore(versionCore(actual), versionCore(entry.version))) continue;
        return null;
      } catch { continue; }
    }
    this.log('Post-floor update failure has no eligible last known good fallback; retaining the staged update for a forward retry');
    return this.t('cutover.abort.postFloor');
  }

  // A fresh /health: the ws-dashboard service at the expected version (equal
  // SemVer precedence: an update within one core, canary.1 -> canary.2, must
  // not verify against the daemon it was meant to replace).
  async function _verify(expected) {
    const pin = this._pinned;
    if (!pin) return this.t('runtime.verifyNoDaemon');
    try {
      const { health } = await checkHealth(this.fetch, pin.daemon.endpoint);
      if (health.service !== 'ws-dashboard') return this.t('runtime.verifyNotDashboard');
      if (comparePrecedence(health.version, expected) !== 0) return this.t('runtime.verifyVersionMismatch', { version: health.version || 'unknown' });
      return null;
    } catch (error) { return error.message; }
  }

  // Attach to whatever still runs (sessions are never stopped to roll back);
  // else start the newest LKG stage (never the quarantined binary), then the
  // bundled package.
  async function _rollback(quarantined) {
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
        const result = await fallBack(lc, d.reason, d, null, 'launch-failed', { candidate: quarantined });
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

  return {
    runtimeUpdateState, _emitState, dismissPending, startAutoFetch,
    stopAutoFetch, channel, _fetchBinaryPath, checkForUpdate, _busy,
    pruneRuntimeUpdates, _fetchUpdate, _quarantineDir, applyPending,
    _postFloorRetainMessage, _verify, _rollback,
  };
}

module.exports = { createUpdates, ...createUpdates() };
