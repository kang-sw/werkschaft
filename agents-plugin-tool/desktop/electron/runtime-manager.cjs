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
const { versionCore, versionText, sameCore, comparePrecedence, parseVersion } = require('./daemon-version.cjs');
const fetcher = require('./runtime-fetch.cjs');
const { ACTIONS, GITHUB, assetUrl, releaseVersion, matches, parseSemver } = require('./update-feed.cjs');
const { FAILURE_CATEGORIES, isFailureCategory, remainingDetails, logFullStopOutcome, isValidProfileName } = require('./full-stop-diagnostics.cjs');
const { classifyDaemonVersion, normalizeCutoverOwnerProof, buildRescuePromptMessage } = require('./remote-lock-rescue.cjs');
const { stopPriorDaemonDirect, createCutoverProcessTools } = require('./cutover-process.cjs');
const { createDaemonRecover, sanitizeDiagnostics, sanitizeResult, sanitizeSurvivors } = require('./daemon-recover.cjs');
const pruner = require('./runtime-prune.cjs');
const { resolveLocale, translate, localizeDaemonReason } = require('./i18n.cjs');

const WATCH_MS = 8000;
const RECOVERY_WINDOW_MS = 30 * 1000;
const RECOVERY_BURST = 2;
const QUARANTINE_CAP = 2;
const WAIT_STOPPED_MS = 20 * 1000;
const SUCCESSOR_GRACE_MS = 1500;
const STOPPED_BUT_RUNNING = 'Every session was stopped, but the background service did not exit. Werkschaft stays open.';
const CUTOVER_MINOR = 56;
const POST_FLOOR_RETAIN_MESSAGE = translate('en', 'cutover.abort.postFloor');
const CUTOVER_REFUSAL_CODES = new Set(['cutover-holders-active', 'cutover-records-unresolved']);
const isCutoverCode = code => CUTOVER_REFUSAL_CODES.has(code);
// Closed-set abort classifications for the shell log: abortCutover receives
// user-facing message text, but only these fixed tokens may be logged.
const CUTOVER_ABORT_REASONS = new Set([
  'state-unreadable-before-holder-stop', 'state-unreadable-before-stop',
  'state-unreadable-after-stop', 'state-changed-after-stop',
  'owner-changed-before-stop', 'owner-unavailable', 'holders-still-active',
  'no-handoff', 'full-stop-not-stopped', 'rescued-proof-invalid',
]);
// Closed set of full-stop outcome kinds that may appear in a log line.
// Anything else (a daemon-supplied string included) reads as 'unknown'.
const FULL_STOP_KINDS = new Set([
  'stopped', 'incomplete', 'unsupported', 'unauthorized', 'already-stopping',
  'unknown', 'error', 'not-connected', 'changed',
]);

function safeFullStopKind(outcome) {
  try {
    const kind = outcome && typeof outcome === 'object' ? outcome.kind : undefined;
    return typeof kind === 'string' && FULL_STOP_KINDS.has(kind) ? kind : 'unknown';
  } catch { return 'unknown'; }
}

// The failure category only ever survives as one of the closed-set tokens;
// a hostile or secret-bearing value collapses to null, never to raw text.
function safeFailureCategory(value) {
  try {
    const category = value && (typeof value === 'object' || typeof value === 'function')
      ? value.failureCategory : undefined;
    return isFailureCategory(category) ? category : null;
  } catch { return null; }
}

// Read one own property without a hostile getter escaping.
function ownValue(object, key) {
  try {
    return object !== null && (typeof object === 'object' || typeof object === 'function') &&
      Object.prototype.hasOwnProperty.call(object, key) ? object[key] : undefined;
  } catch { return undefined; }
}

// Strict Go ValidateDeadOwnerProof shape: exactly the three allowlisted
// fields, a pid in holder range, the normalized 0.55.<patch> core (a
// 0.55.13-dev daemon projects to 0.55.13) and a 64-lowercase-hex hash.
function validRescueOwnerProof(proof, expectedVersion = null) {
  try {
    if (!normalizeCutoverOwnerProof(proof)) return false;
    if (expectedVersion !== null && expectedVersion !== undefined) {
      const core = typeof expectedVersion === 'string' ? versionCore(expectedVersion) : null;
      if (!core || core[0] !== 0 || core[1] !== 55) return false;
      const normalized = versionText(core);
      if (!/^0\.55\.(0|[1-9][0-9]*)$/.test(normalized) || ownValue(proof, 'version') !== normalized) return false;
    }
    return true;
  } catch { return false; }
}

function sameOwnerProofValues(a, b) {
  try {
    return validRescueOwnerProof(a) && validRescueOwnerProof(b) &&
      ownValue(a, 'pid') === ownValue(b, 'pid') &&
      ownValue(a, 'version') === ownValue(b, 'version') &&
      ownValue(a, 'content_hash') === ownValue(b, 'content_hash');
  } catch { return false; }
}

function rescueVersionGate(version) {
  const gate = classifyDaemonVersion(version);
  return gate ? gate.kind : null;
}

function validateRescuePlan(plan, legacyCutover, callerVersion) {
  try {
    if (plan === null || typeof plan !== 'object' || Array.isArray(plan)) return null;
    const version = ownValue(plan, 'version');
    const legacy = ownValue(plan, 'legacy');
    const gate = rescueVersionGate(version);
    if (!gate) return null;
    if (typeof legacy !== 'boolean' || legacy !== (legacyCutover === true)) return null;
    if (legacy !== (gate === 'legacy')) return null;
    const count = ownValue(plan, 'count');
    if (!Number.isSafeInteger(count) || count <= 0) return null;
    const profiles = ownValue(plan, 'profiles');
    if (!Array.isArray(profiles) || profiles.some(profile => typeof profile !== 'string')) return null;
    if (legacy) {
      if (typeof callerVersion !== 'string' || !parseVersion(callerVersion)) return null;
      if (!validRescueOwnerProof(ownValue(plan, 'ownerProof'), version)) return null;
    } else {
      const proof = ownValue(plan, 'ownerProof');
      if (proof !== null && proof !== undefined) return null;
    }
    return plan;
  } catch { return null; }
}

// Bounded, safe modal payload: never raw plan fields, errors, ids or
// session material. Only validated profile tokens (at most five plus a
// count of the rest) and the positive lock-record count survive.
function buildRemoteLockRescuePrompt(plan, locale = 'en') {
  const count = ownValue(plan, 'count');
  const legacy = ownValue(plan, 'legacy') === true;
  const profiles = ownValue(plan, 'profiles');
  const safe = profiles.filter(profile => typeof profile === 'string' && isValidProfileName(profile));
  const shown = safe.slice(0, 5);
  const more = safe.length - shown.length;
  const message = buildRescuePromptMessage({ count, legacy, profiles: safe, locale });
  return Object.freeze({ legacy, count, profiles: Object.freeze(shown.slice()), more, message });
}

function candidateVersionText(candidate) {
  if (!candidate) return null;
  if (typeof candidate === 'string') return candidate;
  if (Array.isArray(candidate)) return versionText(candidate);
  if (candidate.versionText) return candidate.versionText;
  if (candidate.metadata?.version) return candidate.metadata.version;
  if (Array.isArray(candidate.version)) return versionText(candidate.version);
  return typeof candidate.version === 'string' ? candidate.version : null;
}

// Only an absent floor or an at-floor below the cutover admits the old
// flow. An unreadable (or missing/unknown) floor is never absence.
function floorBelowCutover(floor) {
  if (!floor || floor.kind === 'unreadable') return false;
  if (floor.kind === 'absent') return true;
  if (floor.kind !== 'at' || !Array.isArray(floor.at)) return false;
  const [major, minor] = floor.at;
  return major < 0 || (major === 0 && minor < CUTOVER_MINOR);
}

// Dynamic minor crossing helpers: the caller (candidate) core decides,
// never a hardcoded pair. `floor` is the effective minor floor (absent,
// at [major, minor], or unreadable); a crossing is fresh only when the
// floor admits the caller and the expected daemon is a prior minor.
function floorBelowMinor(floor, core) {
  if (!core || !floor || floor.kind === 'unreadable') return false;
  if (floor.kind === 'absent') return true;
  if (floor.kind !== 'at' || !Array.isArray(floor.at)) return false;
  const [major, minor] = floor.at;
  return Number.isSafeInteger(major) && Number.isSafeInteger(minor) &&
    (major < core[0] || (major === core[0] && minor < core[1]));
}

function versionBelowMinor(version, core) {
  const actual = versionCore(version);
  if (!actual || !core) return false;
  return actual[0] < core[0] || (actual[0] === core[0] && actual[1] < core[1]);
}

const floorUnreadable = floor => !floor || (floor.kind !== 'absent' && floor.kind !== 'at');

function atLeastCutover(version) {
  const core = versionCore(version);
  return !!core && (core[0] > 0 || (core[0] === 0 && core[1] >= CUTOVER_MINOR));
}

// shell.rs Notice: what the dashboard is told once it loads.
function notice(result, locale = 'en') {
  if (result.fallback) {
    const version = result.fallback.lkgVersion || '';
    return { kind: 'fallback', version,
      title: translate(locale, 'policy.fallbackTitle', { version }),
      text: translate(locale, 'policy.fallbackText', { version }) };
  }
  if (result.refusal) {
    const reason = localizeDaemonReason(result.refusal, locale);
    return { kind: 'refusal', version: null,
      title: translate(locale, 'policy.noticeTitle', { reason }), text: reason };
  }
  return null;
}

function fullStopMessage(outcome, locale = 'en') {
  switch (outcome.kind) {
    case 'incomplete': {
      const sessions = outcome.remaining === 1
        ? translate(locale, 'fullStop.sessionsOne')
        : translate(locale, 'fullStop.sessionsMany', { count: outcome.remaining });
      const base = translate(locale, 'fullStop.incomplete', { sessions });
      // Bounded, reprojected at this sink: raw or tampered remainingItems
      // never reach the dialog; no usable details keep the count-only text.
      const details = remainingDetails(outcome);
      return details ? `${base}\n${details}` : base;
    }
    case 'unsupported': return translate(locale, 'fullStop.unsupported');
    case 'unauthorized': return translate(locale, 'fullStop.unauthorized');
    case 'already-stopping': return translate(locale, 'fullStop.alreadyStopping');
    case 'stopped': return translate(locale, 'fullStop.stoppedButRunning');
    default: {
      // Only the closed-set category may refine the generic text: a
      // not-sent stop is certain nothing was sent, every other failure
      // category (and no category) leaves the stop uncertain.
      if (safeFailureCategory(outcome) === FAILURE_CATEGORIES.REQUEST_NOT_SENT) {
        return translate(locale, 'fullStop.notSent');
      }
      return translate(locale, 'fullStop.uncertain');
    }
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
    const candidate = options && typeof options === 'object' ? (options.candidate || null) : null;
    const cache = options && typeof options === 'object' ? (options.cache || null) : null;
    const pinAtStart = this._pinned;
    const result = await this._runDaemonRecover('full-quit', { candidate, cache });
    const out = { ok: result.ok === true };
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

  async _cutoverFlow(intent, options) {
    const diagnostics = { env: this.env, platform: this.platform };
    let activeCandidate = options.candidate || null;
    let lc = null;
    let consent = null;
    const raw = async (opts, cutoverStopHolders, cutoverRetry = false, cutoverOwnerProof = null) => {
      const lifecycle = this._lifecycle(opts);
      lc = lifecycle;
      try {
        // Cutover retries pass replacementRetried/cutoverRetry so connectWith
        // never performs an implicit retryConnection launch inside them:
        // retries stay exactly the launches this flow chooses.
        const retryFlags = cutoverRetry ? { replacementRetried: true, cutoverRetry: true } : {};
        const result = await connectWith(lifecycle, intent, {
          diagnostics, cutoverStopHolders: !!cutoverStopHolders,
          cutoverOwnerProof: cutoverStopHolders ? (cutoverOwnerProof ?? null) : null,
          ...retryFlags,
        });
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
    const askConsent = (context = {}) => {
      if (!consent) {
        consent = (async () => {
          if (typeof this.confirmCutoverStopHolders !== 'function') {
            this.log('cutover stop consent cancelled');
            return false;
          }
          this.log('cutover stop consent modal shown');
          try {
            const answer = (await this.confirmCutoverStopHolders(context)) === true;
            this.log(answer ? 'cutover stop consent confirmed' : 'cutover stop consent cancelled');
            return answer;
          } catch {
            // A throwing dialog is a refusal; its error text is never logged.
            this.log('cutover stop consent cancelled');
            return false;
          }
        })();
      }
      return consent;
    };
    const attachCurrent = (daemon, useLc) => {
      // Every caller attaches a rediscovered current 0.56+ winner after
      // revalidation; only that fixed classification is logged.
      this.log('cutover owner revalidated (winner=current)');
      return finish({
        daemon, refusal: null, refusalCode: null, fallback: null, attempted: true, launched: null, candidate: activeCandidate,
      }, useLc);
    };

    // Hung-predecessor preflight: a prior daemon wedged on the starter
    // lock may never produce a typed refusal. Only when discovery
    // finds no healthy daemon but a prior endpoint record exists do we
    // consult the read-only helper inspect; a proven crossing marks a
    // *candidate* hung predecessor. It qualifies for the consent flow
    // only together with an unavailable start (a typed launch failure
    // from the unflagged attempt below) — never on a generic catch, so
    // unrelated failures (python missing, staging, selection) can
    // never become force-stop triggers. No endpoint / no crossing /
    // any other failure changes nothing.
    const firstEntry = await (async () => {
      let hung = null;
      try {
        const probeLc = this._lifecycle({ ...options });
        lc = probeLc;
        const discovered = await probeLc.discover().catch(() => null);
        if (!discovered && probeLc.dashboard &&
            fs.existsSync(path.join(probeLc.dashboard, 'endpoint.json'))) {
          // The helper must run the binary whose version decides the
          // crossing: the explicitly-threaded candidate when there is
          // one, otherwise this lifecycle's own selection (staged
          // runtime or bundled) — never a hardcoded bundled fallback.
          let probeCandidate = options.candidate || null;
          if (!probeCandidate) {
            try { probeCandidate = (await probeLc.select()) || null; } catch {}
          }
          const insp = await this._runDaemonRecover('inspect', {
            candidate: probeCandidate, cache: probeLc.cache,
          });
          if (insp.crossing) hung = insp;
        }
      } catch {}
      try {
        return { entry: await raw({ ...options }, false), hung };
      } catch (error) {
        // Confirmed hung predecessor + unavailable start qualifies:
        // only a typed ConnectionError from the launch/fallback path
        // (launch-failed / unhealthy / connect-failed) counts as the
        // unavailable start. Every other throw keeps its ordinary
        // startup-failure surface and never enters this flow.
        const unavailableStart = error instanceof ConnectionError &&
          (error.code === 'launch-failed' || error.code === 'unhealthy' ||
            error.code === 'connect-failed');
        if (hung && unavailableStart && error && typeof error === 'object') {
          return { entry: { lc, error }, hung };
        }
        throw error;
      }
    })();
    const first = firstEntry.entry;
    const firstCutover = cutoverOf(first) || (firstEntry.hung && first.error ? {
      code: 'cutover-holders-active', alive: false, result: null, error: first.error,
      lc: first.lc, candidate: first.error.candidate || activeCandidate, hung: true,
    } : null);
    if (!firstCutover) return finish(first.result, first.lc);
    activeCandidate = firstCutover.candidate || activeCandidate;
    const retryOptions = activeCandidate ? { ...options, candidate: activeCandidate } : { ...options };
    lc = firstCutover.lc;

    // Both pre-consent blockers (holders active and records unresolved)
    // enter this same single-consent flow; neither is an OK-only stop.
    // Dynamic candidate check: the candidate's major.minor decides
    // prior/same-minor, never a hardcoded pair, and the Go helper
    // re-proves the crossing under launcher-start.lock before any kill.
    const candidateCore = versionCore(candidateVersionText(activeCandidate) || this.shellVersion || '');
    const daemonMinorCompare = version => {
      const core = versionCore(version);
      if (!core || !candidateCore) return null;
      if (core[0] !== candidateCore[0]) return core[0] < candidateCore[0] ? -1 : 1;
      if (core[1] !== candidateCore[1]) return core[1] < candidateCore[1] ? -1 : 1;
      return 0;
    };
    const isSameOrNewerDaemon = daemon => {
      const cmp = daemonMinorCompare(daemon && daemon.version);
      if (cmp !== null) return cmp >= 0;
      return atLeastCutover(daemon && daemon.version) && !isCutoverOwner(daemon && daemon.version);
    };
    // Prior-minor predicate for the decline paths: dynamic against the
    // candidate core when known, legacy 0.55.x owner otherwise.
    const isPriorDaemon = version =>
      candidateCore ? versionBelowMinor(version, candidateCore) : isCutoverOwner(version);
    const floorBelowCandidate = floor =>
      candidateCore ? floorBelowMinor(floor, candidateCore) : floorBelowCutover(floor);
    const withDiag = (target, source) => ({ ...target, ...sanitizeDiagnostics(source || {}) });
    const recover = action => this._runDaemonRecover(action, {
      candidate: activeCandidate, cache: (lc && lc.cache) || null,
    });

    // Preflight inspect: strictly read-only admission evidence. It also
    // covers a hung predecessor that blocks the starter lock before any
    // typed refusal could arrive. floor_unknown never kills: pin a live
    // daemon if there is one, otherwise fail forward through the normal
    // startup-failure surface.
    const preflight = await recover('inspect');
    if (preflight.sub_reason === 'floor_unknown') {
      this.log('cutover floor unknown; nothing will be stopped');
      const guidance = this.t('cutover.floorUnknown');
      if (firstCutover.result) {
        return finish(withDiag({ ...firstCutover.result, refusal: guidance }, preflight), firstCutover.lc);
      }
      throw Object.assign(new ConnectionError(guidance, { code: firstCutover.code }),
        withDiag({ candidate: activeCandidate, attempted: true }, preflight));
    }
    const floorBelowDynamic = state => {
      if (state && floorBelowCandidate(state.floor)) return true;
      const floorCore = preflight && preflight.floor ? lkg.Floor.parse(preflight.floor) : null;
      return !!(candidateCore && floorCore &&
        (floorCore[0] < candidateCore[0] || (floorCore[0] === candidateCore[0] && floorCore[1] < candidateCore[1])));
    };

    const abortCutover = async (message, { lc: context = null, aliveResult = null, lkg: lkgContext = null, reason = 'unknown', diagnostics = null } = {}) => {
      // No OK-only modal: log the closed classification (plus sanitized
      // sub_reason), pin a still-running daemon when possible, and
      // otherwise throw the normal typed failure carrying diagnostics.
      const classification = CUTOVER_ABORT_REASONS.has(reason) ? reason : 'unknown';
      const diag = sanitizeDiagnostics(diagnostics || aliveResult || {});
      this.log(`cutover aborted (reason=${classification}${diag.sub_reason ? ` sub_reason=${diag.sub_reason}` : ''})`);
      const useLc = context || lc || firstCutover.lc;
      let current = null;
      try { current = await useLc.discover(); } catch { current = null; }
      const fallback = !current ? 'none' : lkgContext ? 'lkg' : 'current';
      this.log(`cutover abort rediscovery (current=${!!current} fallback=${fallback})`);
      if (current) {
        if (lkgContext) {
          return finish(withDiag({ daemon: current, refusal: message, refusalCode: firstCutover.code, fallback: null,
            attempted: true, launched: null, lkgEntry: lkgContext.lkgEntry, lkgPackage: lkgContext.lkgPackage,
            candidate: activeCandidate }, diag), useLc);
        }
        const base = aliveResult ? { ...aliveResult } : {};
        return finish(withDiag({ ...base, daemon: current, refusal: message,
          refusalCode: (aliveResult && aliveResult.refusalCode) || firstCutover.code,
          attempted: base.attempted !== undefined ? base.attempted : true, candidate: base.candidate || activeCandidate }, diag), useLc);
      }
      throw Object.assign(new ConnectionError(message, { code: firstCutover.code || 'cutover-holders-active' }),
        withDiag({ attempted: true, candidate: activeCandidate }, diag));
    };

    const askForceRetry = async result => {
      if (typeof this.confirmCutoverForceStop !== 'function') {
        this.log('cutover force-stop retry unavailable');
        return false;
      }
      try {
        const answer = await this.confirmCutoverForceStop({
          target: candidateVersionText(activeCandidate) || this.shellVersion || '',
          subReason: (result && result.sub_reason) || 'termination_failed',
          survivors: sanitizeSurvivors(result && result.survivors) || [],
        });
        this.log(answer === true ? 'cutover force-stop retry confirmed' : 'cutover force-stop retry cancelled');
        return answer === true;
      } catch {
        this.log('cutover force-stop retry cancelled');
        return false;
      }
    };

    // One flagged launch attempt. A same-or-newer-minor daemon is
    // attached, never force-stopped; a prior-minor daemon still present
    // is reported blocked for the escalation step; with no daemon the
    // flagged launch runs and Go's locked startup handles dead-record
    // remediation itself.
    const launchFlaggedOnce = async (cutoverOwnerProof = null) => {
      const state = await this._cutoverState(lc);
      if (state.current && isSameOrNewerDaemon(state.current)) {
        return { done: true, value: await attachCurrent(state.current, lc) };
      }
      if (state.current) return { blockedCurrent: true, state };
      this.log(`cutover direct flagged launch requested (proof=${cutoverOwnerProof ? 'captured' : 'none'})`);
      const flagged = await raw(retryOptions, true, true, cutoverOwnerProof);
      const flaggedCutover = cutoverOf(flagged);
      if (!flaggedCutover) return { done: true, value: await finish(flagged.result, flagged.lc) };
      return { cutover: flaggedCutover, flagged };
    };

    // Post-consent automatic escalation: the vetted helper re-proves
    // the dynamic crossing under the launcher lock and force-stops to
    // verified zero survivors; bounded retries (two automatic helper
    // attempts, then at most one post-dialog attempt), then the single
    // OS refusal dialog (Force-Stop All ws-mcp and Retry / Cancel).
    // Only a verified-zero helper result reaches the flagged launch.
    // The OS dialog is reserved for a demonstrated OS-level failure
    // (`termination_failed`, the helper's own verified-survivors
    // refusal): arbitrary helper/stage/lock failures keep the ordinary
    // typed-failure surface (a forward retry) and never re-force.
    const escalateAndLaunch = async (cutoverOwnerProof = null) => {
      let last = null;
      for (let attempt = 0; attempt < 2; attempt++) {
        last = await recover('cutover');
        if (last.ok) {
          const launched = await launchFlaggedOnce(cutoverOwnerProof);
          if (launched.done) return launched.value;
          if (launched.cutover) {
            last = sanitizeResult({ ok: false, crossing: true,
              ...sanitizeDiagnostics(launched.cutover.result || launched.cutover.error || {}) });
            break;
          }
          continue;
        }
        if (last.sub_reason === 'floor_unknown') {
          return abortCutover(this.t('cutover.floorUnknown'),
            { lc, reason: 'state-unreadable-before-stop', diagnostics: last });
        }
        if (last.sub_reason === 'not_crossing' || last.sub_reason === 'below_floor') {
          const state = await this._cutoverState(lc);
          if (state.current && isSameOrNewerDaemon(state.current)) return attachCurrent(state.current, lc);
          return abortCutover(this.t('cutover.abort.stillActive'),
            { lc, aliveResult: firstCutover.result, reason: 'holders-still-active', diagnostics: last });
        }
      }
      if (last && last.sub_reason === 'termination_failed' && await askForceRetry(last)) {
        // The floor may have advanced (or a same/newer winner arrived)
        // while the dialog was up: never re-force on stale consent.
        // Re-read fresh state and require the crossing to still hold
        // before the one bounded post-dialog helper attempt.
        const fresh = await this._cutoverState(lc);
        if (fresh.current && isSameOrNewerDaemon(fresh.current)) {
          return attachCurrent(fresh.current, lc);
        }
        if (!floorBelowCandidate(fresh.floor)) {
          return abortCutover(this.t('cutover.abort.stateChangedBeforeStop'),
            { lc, reason: 'state-changed-after-stop', diagnostics: last });
        }
        const again = await recover('cutover');
        if (again.ok) {
          const launched = await launchFlaggedOnce(cutoverOwnerProof);
          if (launched.done) return launched.value;
          if (launched.cutover) {
            last = sanitizeResult({ ok: false, crossing: true,
              ...sanitizeDiagnostics(launched.cutover.result || launched.cutover.error || {}) });
          } else last = again;
        } else last = again;
      }
      return abortCutover(this.t('cutover.abort.stillActive'),
        { lc, aliveResult: firstCutover.result, reason: 'holders-still-active', diagnostics: last });
    };

    const launchFlagged = async (cutoverOwnerProof = null) => {
      const firstTry = await launchFlaggedOnce(cutoverOwnerProof);
      if (firstTry.done) return firstTry.value;
      return escalateAndLaunch(cutoverOwnerProof);
    };

    // Recheck before prompting: a late same-or-newer-minor winner is
    // attached as-is with no modal. With neither a below-candidate
    // floor nor a helper-proven crossing there is nothing a consent
    // could safely stop, so fail without prompting (pin/throw, no OK
    // modal). A proven crossing with a hung/inaccessible predecessor
    // still prompts: the helper decides under the lock after consent.
    const beforeModal = await this._cutoverState(lc);
    if (beforeModal.current && isSameOrNewerDaemon(beforeModal.current)) {
      return attachCurrent(beforeModal.current, lc);
    }
    if (!floorBelowDynamic(beforeModal) && !(preflight && preflight.crossing)) {
      return abortCutover(this.t('cutover.abort.stateUnreadableBeforeStop'),
        { lc, aliveResult: firstCutover.result, reason: 'state-unreadable-before-stop', diagnostics: preflight });
    }

    const yes = await askConsent({
      target: candidateVersionText(activeCandidate) || this.shellVersion || '',
      subReason: (preflight && preflight.sub_reason) || '',
      prev: (beforeModal.current && beforeModal.current.version) ||
        (firstCutover.result && firstCutover.result.daemon && firstCutover.result.daemon.version) ||
        (firstCutover.error && firstCutover.error.daemon && firstCutover.error.daemon.version) || '',
    });
    if (!yes) {
      if (firstCutover.result) {
        // The refusal's daemon may have stopped or been replaced while the
        // prompt was up: revalidate it instead of finishing on that stale
        // result, and stay on whatever eligible background is running now.
        const state = await this._cutoverState(lc);
        if (state.current && sameDaemon(state.current, firstCutover.result.daemon)) {
          this.log('cutover owner revalidated (same=true)');
          return finish({ ...firstCutover.result, daemon: state.current }, lc);
        }
        if (state.current && isSameOrNewerDaemon(state.current)) {
          return attachCurrent(state.current, lc);
        }
        if (state.current && isPriorDaemon(state.current.version)) {
          return finish({ ...firstCutover.result, daemon: state.current, cutoverDeclined: true }, lc);
        }
        // Original gone: fall through to the eligible LKG fallback below.
      }
      const opened = await reopenCutoverOwner(lc);
      if (opened.daemon) {
        this.log('cutover fallback reopened (fallback=lkg)');
        return finish({ daemon: opened.daemon, refusal: null, refusalCode: null, fallback: null,
          attempted: true, launched: null, lkgEntry: opened.lkgEntry, lkgPackage: opened.lkgPackage,
          cutoverDeclined: true }, firstCutover.lc);
      }
      // A background that appeared while the LKG launch failed is still a
      // safe place to stay when declining; it is never stopped here.
      const settledState = await this._cutoverState(lc);
      if (settledState.current && isSameOrNewerDaemon(settledState.current)) {
        return attachCurrent(settledState.current, lc);
      }
      if (settledState.current && isPriorDaemon(settledState.current.version)) {
        return finish({ daemon: settledState.current,
          refusal: firstCutover.result ? firstCutover.result.refusal : null,
          refusalCode: firstCutover.result ? firstCutover.code : null, fallback: null,
          attempted: true, launched: null, candidate: activeCandidate, cutoverDeclined: true }, lc);
      }
      // Declined with nothing safe to stay on: do not quit silently and
      // do not loop an OK modal. The normal typed failure surfaces with
      // recovery options; the staged update is kept for a later retry.
      throw Object.assign(firstCutover.error || new ConnectionError(
        firstCutover.result ? firstCutover.result.refusal : this.t('cutover.abort.declined'),
        { code: firstCutover.code }),
        withDiag({ candidate: activeCandidate, attempted: true }, preflight));
    }

    // Yes: revalidate floor/endpoint after consent. Consent binds only to
    // the daemon named by the original refusal, or to an explicitly
    // reopened 0.55.x LKG owner — never to a replacement 0.55.x process
    // that appeared in between.
    const afterConsent = await this._cutoverState(lc);
    if (afterConsent.current && isSameOrNewerDaemon(afterConsent.current)) {
      return attachCurrent(afterConsent.current, lc);
    }
    let expectedDaemon = null;
    if (firstCutover.result) {
      expectedDaemon = firstCutover.result.daemon;
      if (!afterConsent.current || !sameDaemon(afterConsent.current, expectedDaemon)) {
        this.log('cutover owner changed after consent; delegating to the locked helper check');
        if (afterConsent.current) return escalateAndLaunch(null);
        return launchFlagged(null);
      }
      this.log('cutover owner revalidated (same=true)');
    } else {
      if (afterConsent.current) return escalateAndLaunch(null);
      // Hung predecessor with no active response: it may still hold the
      // starter lock, so a direct flagged launch would be doomed like
      // the unflagged one. Route promptly to the vetted helper, which
      // serializes on a separate recovery lock and, only after bounded
      // waits prove the lock still busy and the crossing still holds,
      // discharges the stable verified daemon-start holder(s) before
      // reacquiring the starter lock, rechecking, force-stopping to
      // verified zero, and only then launching flagged — all on this
      // one consent.
      if (firstCutover.hung) return escalateAndLaunch(null);
      // No active daemon (force-crashed/stopped predecessor): the one
      // consent already given is the whole gate — launch the staged
      // candidate flagged exactly once, with no LKG-reopen prerequisite
      // and no stop attempt. Go revalidates under the floor and handles
      // dead-holder records itself.
      return launchFlagged(null);
    }

    const outcome = await this.fullStop({ daemon: expectedDaemon, lifecycle: lc, callerVersion: candidateVersionText(activeCandidate) });
    if (!outcome || outcome.kind !== 'stopped' || outcome.exited !== true) {
      // Graceful HTTP and the verified targeted stop did not finish
      // (hung, failed, or missing proof — the legacy PowerShell/hash
      // proof is never the sole gate): automatically fall back to the
      // vetted helper under the same single consent, then launch.
      this.log(`cutover graceful stop incomplete (kind=${safeFullStopKind(outcome)})`);
      return escalateAndLaunch(outcome && outcome.cutoverOwnerProof ? outcome.cutoverOwnerProof : null);
    }

    // Confirmed stopped + exited: attach only a same-or-newer winner.
    // Any other successor delegates to the locked helper check (it
    // re-proves the crossing under the lock and refuses same-minor);
    // with no successor the flagged launch runs and Go's locked
    // startup handles dead records and quarantine remediation.
    const afterStop = await this._cutoverState(lc);
    if (afterStop.current && isSameOrNewerDaemon(afterStop.current)) {
      return attachCurrent(afterStop.current, lc);
    }
    if (afterStop.current) return escalateAndLaunch(outcome.cutoverOwnerProof || null);
    return launchFlagged(outcome.cutoverOwnerProof || null);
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
    const out = { ...pin, refusal: result.refusal, refusalCode: result.refusalCode, notice: notice(result, this.resolvedLocale()),
      fallback: result.fallback, attempted: !!result.attempted, launched: result.launched || null,
      keepDocument, cookie, cookieSet };
    if (result.cutoverDeclined) out.cutoverDeclined = true;
    Object.assign(out, sanitizeDiagnostics(result));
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
    // Closed-set T0 diagnostics ride the failure object only; the
    // report/payload text stays exactly as before.
    Object.assign(out, sanitizeDiagnostics(failure));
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
  // -> { kind, remaining?, remainingItems?, failureCategory?, exited, successor: { version } | null, message }
  // Ordinary Full Quit (no argument) stops the pinned daemon. Cutover
  // passes { daemon, lifecycle } explicitly: only that verified prior-
  // minor owner (dynamic against callerVersion, legacy 0.55.x when
  // version-less) may be stopped, after rechecking floor and endpoint
  // identity. No shared mutable context routes ordinary callers into
  // cutover mode.
  async fullStop(options = null) {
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
      return this._stopDaemon(daemon, { stopWatch: true, confirmRemoteLockRescue: confirm, verifyOwner });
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
  _logFullStopOutcome(outcome) {
    const kind = safeFullStopKind(outcome);
    let exited = false;
    try { exited = !!outcome && outcome.exited === true; } catch { exited = false; }
    let rescued = false;
    try { rescued = !!outcome && outcome.rescuedLegacy === true; } catch { rescued = false; }
    const category = safeFailureCategory(outcome);
    this.log(`full-stop outcome (kind=${kind} exited=${exited}${category ? ` failureCategory=${category}` : ''}${rescued ? ' rescuedLegacy=true' : ''})`);
    logFullStopOutcome(line => this.log(line), outcome);
  }

  // Guided remote-lock rescue after an incomplete 409 outcome: strict
  // evidence was already extracted by the daemon from the ORIGINAL
  // remaining items. Only explicit consent to the bounded prompt resumes;
  // the plan itself is never logged, and both the owner revalidation and
  // the daemon's own reverification run before and after the warning.
  async _rescueRemoteLocks(daemon, original, { legacyCutover, callerVersion, verifyOwner, confirmRemoteLockRescue }) {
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
  async _stopDaemon(daemon, { stopWatch = false, legacyCutover = false, callerVersion = null, verifyOwner = null, confirmRemoteLockRescue = null } = {}) {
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
    await delay(this.timers, SUCCESSOR_GRACE_MS);
    const successor = await daemon.successor();
    if (!successor) {
      const result = { kind: 'stopped', exited: true, successor: null, message: null };
      if (rescuedLegacyProof) {
        result.rescuedLegacy = true;
        result.rescueOwnerProof = rescuedLegacyProof;
      }
      if (rescueRecheckStopped) result.rescueRecheckStopped = true;
      this._logFullStopOutcome(result);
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
    this._logFullStopOutcome(result);
    return result;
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
  async _cutoverFullStop(expectedDaemon, lc, callerVersion = null) {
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
  async _postFloorRetainMessage(candidate) {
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
  async _verify(expected) {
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
}

module.exports = { RuntimeManager, notice, fullStopMessage, WATCH_MS, QUARANTINE_CAP, POST_FLOOR_RETAIN_MESSAGE };
