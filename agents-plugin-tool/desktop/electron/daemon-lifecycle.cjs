'use strict';
// daemon.rs NativeLifecycle: the real file system, HTTP and starter behind
// daemon-connect.cjs's connectWith/fallBack steps.
const fs = require('node:fs');
const path = require('node:path');
const pkg = require('./daemon-package.cjs');
const lkg = require('./lkg.cjs');
const { discoverAt, delay } = require('./daemon-endpoint.cjs');
const { launchCandidate, emptyLaunch } = require('./daemon-launch.cjs');
const { createDiagnostics } = require('./diagnostics.cjs');
const { versionCore, sameCore } = require('./daemon-version.cjs');

const SETTLE_MS = 15 * 1000;
const SETTLE_POLL_MS = 200;

function canonical(dir) {
  try { return fs.realpathSync.native(dir); } catch { return dir; }
}

class NativeLifecycle {
  // options: { cache, resourcesDir, development, userData, stages (LkgStore), selectFn: () => candidate,
  //   python: () => Promise<boolean>, platform, env, spawn, fetch, timers, now, log, logPath, excludeSha: Set,
  //   onProgress?: (progress) => void }
  constructor(options) {
    Object.assign(this, options);
    this.io = { fetch: options.fetch, timers: options.timers, now: options.now };
    this.dashboard = path.join(options.cache, 'dashboard');
    this.excludeSha = options.excludeSha || new Set();
    this.lastLaunched = null; // the candidate whose starter ran last
  }

  stagesDir() { return this.stages.stages; }

  async discover() {
    try { return await discoverAt(this.cache, this.io); } catch { return null; }
  }

  select() { return this.selectFn(); }

  bundledVersion() {
    const root = this.development || path.join(this.resourcesDir, 'daemon');
    return pkg.declaredVersion(root, this.platform);
  }

  stage(candidate) {
    if (!this.userData) throw new Error('Could not locate user data');
    if (!this.resourcesDir) throw new Error('Could not locate app resources');
    return pkg.stage(candidate, this.userData, pkg.packageBoundary(this.resourcesDir, this.platform), this.platform);
  }

  discard(staged) { if (staged && typeof staged.discard === 'function') staged.discard(); }

  pythonAvailable() { return this.python(); }

  stillHealthy(daemon) { return daemon.isHealthy(); }

  stageRef(staged) {
    const candidate = staged.candidate;
    if (!candidate.stageName || !candidate.binarySha256) return null;
    return { name: candidate.stageName, version: candidate.version, binarySha256: candidate.binarySha256, candidate };
  }

  _clearProgress() {
    if (typeof this.onProgress === 'function') this.onProgress(null);
  }

  // A started daemon that remediated quarantine reports a sanitized
  // quarantine_path on its launch result. Log presence only — never the
  // path text, which can name secret-bearing locations.
  _noteQuarantine(launch) {
    if (launch && typeof launch.quarantine_path === 'string' && launch.quarantine_path &&
        typeof this.log === 'function') {
      this.log('daemon starter quarantine_path present');
    }
  }

  // The candidate's [major, minor, patch] core from its package shapes
  // (version array, versionText, metadata version, or version string).
  _candidateCore(candidate) {
    if (!candidate) return null;
    if (Array.isArray(candidate.version) && candidate.version.length >= 2 &&
        candidate.version.every(part => Number.isSafeInteger(part) && part >= 0)) {
      return [candidate.version[0], candidate.version[1], candidate.version[2] || 0];
    }
    const text = candidate.versionText || candidate.metadata?.version ||
      (typeof candidate.version === 'string' ? candidate.version : null);
    return text ? versionCore(text) : null;
  }

  // Last-line floor gate, read at launch time (not selection time): a
  // floor that committed while this candidate was being staged must
  // never be launched under — neither a bundled/pending candidate nor
  // a reopened LKG stage. Candidates with no readable version core are
  // left to the connect layer's gate and Go's own floor check. The
  // floor may be supplied by _floorForCandidate (trusted-evidence
  // upgraded); without one the local sync read decides.
  _admitsFloor(candidate, floor = undefined) {
    const core = this._candidateCore(candidate);
    if (!core) return true;
    let local = floor;
    if (local === undefined) {
      try { local = this.floor(); } catch { local = lkg.Floor.UNREADABLE; }
    }
    return lkg.Floor.admits(local, `${core[0]}.${core[1]}.${core[2]}`);
  }

  _belowFloorLaunch(candidate, floor = undefined) {
    const core = this._candidateCore(candidate);
    const version = core ? `${core[0]}.${core[1]}.${core[2]}` : '?';
    let local = floor;
    if (local === undefined) {
      try { local = this.floor(); } catch { local = lkg.Floor.UNREADABLE; }
    }
    const message = `Daemon v${version} is below the daemon-minor floor (${lkg.Floor.label(local) || 'unreadable'}) and was not started`;
    if (typeof this.log === 'function') this.log(message);
    return { ...emptyLaunch(), stderr: Buffer.from(message + '\n') };
  }

  // Trusted floor evidence for an unreadable local floor: the read-only
  // Go helper inspect (via the injected daemon-recover runner) reconciles
  // reconstruction evidence without writing. Only a known effective
  // floor upgrades admission — floor_unknown (ok:false, no floor) keeps
  // the local unreadable verdict, so no LKG downgrade and no launch
  // under an unknown fence ever slip through. A missing runner (older
  // test fixtures) keeps the plain local read.
  async floorWithEvidence(candidateVersion = null) {
    let local;
    try { local = this.floor(); } catch { local = lkg.Floor.UNREADABLE; }
    if (!local || local.kind !== 'unreadable') return local || lkg.Floor.UNREADABLE;
    const runner = this.daemonRecover;
    if (!runner || typeof runner.inspect !== 'function') return local;
    let candidate = null;
    try { candidate = this.lastLaunched || await this.select(); } catch { candidate = null; }
    let evidence = null;
    try { evidence = await runner.inspect({ candidate, cache: this.cache }); } catch { return local; }
    const parsed = evidence && evidence.ok === true ? lkg.Floor.parse(evidence.floor || '') : null;
    if (!parsed) return local;
    if (typeof this.log === 'function') this.log(`daemon-minor floor recovered from trusted evidence (${evidence.floor})`);
    return lkg.Floor.at(parsed[0], parsed[1]);
  }

  async _floorForCandidate(candidate) {
    if (typeof this.floorWithEvidence === 'function') {
      try { return await this.floorWithEvidence(candidate ? (candidate.versionText || null) : null); } catch {}
    }
    try { return this.floor(); } catch { return lkg.Floor.UNREADABLE; }
  }

  // The stage is kept once a starter process exists, even if that start later
  // fails: the process may already run from it. A refused spawn drops it.
  async launch(staged, identity, replace, cutoverStopHolders = false, cutoverOwnerProof = null) {
    this._clearProgress();
    const floor = await this._floorForCandidate(staged.candidate);
    let launch;
    if (!this._admitsFloor(staged.candidate, floor)) launch = this._belowFloorLaunch(staged.candidate, floor);
    else try {
      launch = await launchCandidate({
        candidate: staged.candidate, cache: this.cache, identity, replace, cutoverStopHolders: !!cutoverStopHolders,
        cutoverOwnerProof: cutoverStopHolders ? cutoverOwnerProof : null,
        platform: this.platform, env: this.env,
        spawn: this.spawn, timers: this.timers, now: this.now, onSpawned: () => staged.keep(), onProgress: this.onProgress, log: this.log,
      });
    } catch { launch = emptyLaunch(); }
    this._noteQuarantine(launch);
    if (!staged.kept) staged.discard();
    else this.lastLaunched = staged.candidate;
    if (!launch.started) this._clearProgress();
    return launch;
  }

  async settle() {
    const deadline = this.now() + SETTLE_MS;
    for (;;) {
      const daemon = await this.discover();
      if (daemon || this.now() >= deadline) return daemon;
      await delay(this.timers, SETTLE_POLL_MS);
    }
  }

  // Whether `daemon` is the stage's own process: its version and the
  // singleton's last-running-executable digest both match the stage.
  became(daemon, stage) {
    if (!sameCore(versionCore(daemon.version), stage.version)) return false;
    const sha = lkg.runningSha(this.dashboard);
    return !!sha && sha === String(stage.binarySha256).toLowerCase();
  }

  record(stage, daemon) {
    try {
      if (this.stages.record({ stage: stage.name, version: daemon.version, binary_sha256: stage.binarySha256 })) {
        this.log(`Recorded stage ${stage.name} (v${daemon.version}) as last known good`);
      }
    } catch (error) { this.log(`Could not record the last known good stage: ${error.message}`); }
  }

  floor() { return lkg.Floor.read(this.dashboard); }

  recorded() { return this.stages.entries().filter(entry => !this.excludeSha.has(entry.binary_sha256.toLowerCase())); }

  reopen(entry) {
    const stages = this.stagesDir();
    if (!stages) throw new pkg.DaemonPackageError('Unavailable', 'Could not locate user data');
    return pkg.reopen(path.join(canonical(stages), entry.stage), entry.binary_sha256, this.platform);
  }

  // LKG uses the same read-only canonical selection as a normal launch. A
  // null predecessor is not permission to publish; Go arbitrates late winners.
  async launchKept(candidate) {
    this._clearProgress();
    const floor = await this._floorForCandidate(candidate);
    let launch;
    if (!this._admitsFloor(candidate, floor)) launch = this._belowFloorLaunch(candidate, floor);
    else try {
      launch = await launchCandidate({
        candidate, cache: this.cache, identity: null, replace: false, cutoverStopHolders: false,
        platform: this.platform, env: this.env,
        spawn: this.spawn, timers: this.timers, now: this.now, onProgress: this.onProgress, log: this.log,
      });
    } catch { launch = emptyLaunch(); }
    this._noteQuarantine(launch);
    if (launch.spawned) this.lastLaunched = candidate;
    if (!launch.started) this._clearProgress();
    return launch;
  }

  collect(launched, running) {
    this.stages.collect({
      runningSha: lkg.runningSha(this.dashboard),
      runningVersion: running ? running.version : null,
      launched,
    });
  }

  diagnostics(reason) {
    return createDiagnostics(reason, { logPath: this.logPath || null, env: this.env, platform: this.platform });
  }
}

module.exports = { NativeLifecycle, SETTLE_MS, SETTLE_POLL_MS, canonical };
