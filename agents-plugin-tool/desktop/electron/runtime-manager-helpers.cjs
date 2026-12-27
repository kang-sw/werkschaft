'use strict';
// Pure constants, closed-set validators, version/floor checks, rescue-plan
// validation, notice/full-stop message formatting, and small utilities shared
// by RuntimeManager and its extracted modules.

function createHelpers(deps = {}) {
  const daemonVersion = deps.daemonVersion || require('./daemon-version.cjs');
  const fullStopDiagnostics = deps.fullStopDiagnostics || require('./full-stop-diagnostics.cjs');
  const remoteLockRescue = deps.remoteLockRescue || require('./remote-lock-rescue.cjs');
  const i18n = deps.i18n || require('./i18n.cjs');
  const { versionCore, versionText, parseVersion } = daemonVersion;
  const { FAILURE_CATEGORIES, isFailureCategory, remainingDetails, isValidProfileName } = fullStopDiagnostics;
  const { classifyDaemonVersion, normalizeCutoverOwnerProof, buildRescuePromptMessage } = remoteLockRescue;
  const { translate, localizeDaemonReason } = i18n;

  const WATCH_MS = 8000;
  // Signals that the pinned daemon may have gone (endpoint files changed, a
  // dashboard request failed) trigger one health check after a short debounce,
  // and at most one per cooldown, instead of waiting for the next WATCH_MS tick.
  const WATCH_SIGNAL_DEBOUNCE_MS = 50;
  const WATCH_SIGNAL_COOLDOWN_MS = 500;
  const RECOVERY_WINDOW_MS = 30 * 1000;
  const RECOVERY_BURST = 2;
  const QUARANTINE_CAP = 2;
  const WAIT_STOPPED_MS = 20 * 1000;
  const SUCCESSOR_GRACE_MS = 1500;
  // Ordinary Full Quit with external launcher clients still connected at the
  // stop (proxy_sessions > 0): poll for a successor every second for up to
  // this window, counted from the confirmed exit, so a launcher recovering
  // after its 3 s retry poll or across its 20 s swap grace is still seen.
  const SUCCESSOR_POLL_WINDOW_MS = 25 * 1000;
  const SUCCESSOR_POLL_MS = 1000;
  // External/in-place reload probe loop (read-only, separate from recover() burst):
  // fast status polling while reconnecting, bounded predecessor-drain grace once
  // endpoint.json (or its PID) and startup.json are gone, 25 s recovery window
  // before the failed overlay with passive late-recovery polling, and a short 1 s
  // draft-hook check when a successor moves to a different port/origin.
  const RELOAD_PROBE_INTERVAL_MS = 600;
  const RELOAD_PROBE_TIMEOUT_MS = 2000;
  const RELOAD_RECOVERY_WINDOW_MS = 25 * 1000;
  const RELOAD_DRAIN_GRACE_MS = 4500;
  const RELOAD_PASSIVE_POLL_MS = 2000;
  // An overlay left open this long polls at WATCH_MS instead.
  const RELOAD_PASSIVE_BACKOFF_AFTER_MS = 120 * 1000;
  const RELOAD_ORIGIN_DRAFT_TIMEOUT_MS = 1000;
  // Closed-set successor-probe modes for the full-stop log line.
  const SUCCESSOR_PROBE_MODES = new Set(['polled', 'short', 'unknown']);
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

  return {
    WATCH_MS, WATCH_SIGNAL_DEBOUNCE_MS, WATCH_SIGNAL_COOLDOWN_MS,
    RECOVERY_WINDOW_MS, RECOVERY_BURST, QUARANTINE_CAP,
    WAIT_STOPPED_MS, SUCCESSOR_GRACE_MS, SUCCESSOR_POLL_WINDOW_MS, SUCCESSOR_POLL_MS,
    RELOAD_PROBE_INTERVAL_MS, RELOAD_PROBE_TIMEOUT_MS, RELOAD_RECOVERY_WINDOW_MS,
    RELOAD_DRAIN_GRACE_MS, RELOAD_PASSIVE_POLL_MS, RELOAD_PASSIVE_BACKOFF_AFTER_MS,
    RELOAD_ORIGIN_DRAFT_TIMEOUT_MS,
    SUCCESSOR_PROBE_MODES, STOPPED_BUT_RUNNING,
    CUTOVER_MINOR, POST_FLOOR_RETAIN_MESSAGE,
    CUTOVER_REFUSAL_CODES, isCutoverCode, CUTOVER_ABORT_REASONS,
    FULL_STOP_KINDS, safeFullStopKind, safeFailureCategory, ownValue,
    validRescueOwnerProof, sameOwnerProofValues, rescueVersionGate,
    validateRescuePlan, buildRemoteLockRescuePrompt,
    candidateVersionText, floorBelowCutover, floorBelowMinor,
    versionBelowMinor, floorUnreadable, atLeastCutover,
    notice, fullStopMessage, rfc3339, minorChanged,
  };
}

module.exports = { createHelpers, ...createHelpers() };
