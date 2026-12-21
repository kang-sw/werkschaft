'use strict';
// Pure helpers for the guided remote-lock rescue: strict evidence built
// from the ORIGINAL 409 remaining items (before any lossy diagnostic
// projection), the legacy history correlation, the holder census, and
// plan validation/comparison. Everything here reads own allowlisted
// fields only, through a getter-proof accessor: a holder's session blob
// and every other field are never read, spread, or stringified. Nothing
// here synthesizes a cleanup Ack; terminal history is correlation
// evidence only, and the rescue bypass remains explicit user consent.
const { versionCore, versionText, compareCore, parseVersion } = require('./daemon-version.cjs');
const { isValidProfileName, parseRemoteContainmentError } = require('./full-stop-diagnostics.cjs');

// Every rescue read is bounded to this many response bytes, matching the
// existing full-stop read bound (MAX_JSON * 16 in daemon-endpoint.cjs).
const RESCUE_MAX_BYTES = 1024 * 1024;

const UUID_SHAPE = /^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/;
const CONTENT_HASH = /^[0-9a-f]{64}$/;
const ACCEPTED_HISTORY_OUTCOMES = new Set(['pass', 'fail', 'timeout', 'fenced', 'stopped', 'cancelled']);

// Read one own field without consulting the prototype chain or letting a
// hostile getter escape: a throwing accessor reads as absent.
function own(item, key) {
  try {
    return (item !== null && (typeof item === 'object' || typeof item === 'function') &&
      Object.prototype.hasOwnProperty.call(item, key)) ? item[key] : undefined;
  } catch {
    return undefined;
  }
}

function isRecord(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function canonicalDomain(domain) {
  return typeof domain === 'string' && UUID_SHAPE.test(domain) ? domain.toLowerCase() : null;
}

// A short printable identifier (holder id, exec id): never free text.
function isBoundedId(value) {
  return typeof value === 'string' && value.length >= 1 && value.length <= 128 &&
    !/[\s\u0000-\u001f\u007f-\u009f]/.test(value);
}

// ---- daemon version gating --------------------------------------------------

// The exact health version string is retained by callers; this only
// classifies it. Strict semver parsing admits -dev/-canary prereleases,
// and gating follows the numeric core: >= 0.56.0 is the modern daemon
// (flagged override), 0.55.x is the legacy daemon (explicit cutover
// only), anything else is not rescuable here.
function classifyDaemonVersion(version) {
  if (typeof version !== 'string' || !parseVersion(version)) return null;
  const core = versionCore(version);
  if (!core) return null;
  if (compareCore(core, [0, 56, 0]) >= 0) return { core, kind: 'modern' };
  if (core[0] === 0 && core[1] === 55) return { core, kind: 'legacy' };
  return null;
}

// The dead-owner proof a consented legacy rescue hands to the staged
// daemon, validated exactly as the Go side requires: a pid in holder
// range, the normalized release core 0.55.<patch> (a 0.55.13-dev daemon
// projects to 0.55.13), and a 64-lowercase-hex content hash. Returns
// null when any part is not provable from the verified health answer.
function ownerProofFromHealth({ pid, version, contentHash } = {}) {
  if (!Number.isSafeInteger(pid) || pid <= 0 || pid > 0xffffffff) return null;
  const core = typeof version === 'string' ? versionCore(version) : null;
  if (!core || core[0] !== 0 || core[1] !== 55) return null;
  const normalized = versionText(core);
  if (!/^0\.55\.(0|[1-9][0-9]*)$/.test(normalized)) return null;
  if (typeof contentHash !== 'string' || !CONTENT_HASH.test(contentHash)) return null;
  return { pid, version: normalized, content_hash: contentHash };
}

function sameOwnerProof(a, b) {
  return isRecord(a) && isRecord(b) && a.pid === b.pid && a.version === b.version &&
    a.content_hash === b.content_hash;
}

// ---- original 409 evidence ----------------------------------------------------

// Extract the evidence source from raw remaining items: own allowlisted
// fields only, never the session blob. Undefined means absent (the
// frozen lock-failure wire omits zero fields), which the classifier
// below distinguishes from a present value.
function extractRemainingSource(items) {
  if (!Array.isArray(items)) return [];
  return items.map(item => {
    if (!isRecord(item)) return {};
    const child = own(item, 'child');
    const error = own(item, 'error');
    return {
      id: own(item, 'id'),
      lockDomain: own(item, 'lock_domain'),
      attached: own(item, 'attached'),
      cause: own(item, 'cause'),
      pid: own(item, 'pid'),
      protocol: own(item, 'protocol'),
      startedAt: own(item, 'started_at'),
      restartSafe: own(item, 'restart_safe'),
      hasChild: child !== undefined && child !== null,
      // Bounded: an exact remote sentence is well under this length, and
      // an over-long error can never classify, so its tail is not kept.
      error: typeof error === 'string' && error.length > 512 ? error.slice(0, 512) : error,
      lockProfile: own(item, 'lock_profile'),
      remoteCleanupState: own(item, 'remote_cleanup_state'),
      remoteUnverifiedTerminal: own(item, 'remote_unverified_terminal'),
    };
  });
}

// The frozen lock-failure Info shape: attached=false, pid omitted,
// protocol/started_at zero, child absent, restart_safe false. A live or
// unknown holder (any of those contradicted) can never be rescued here.
function hasFrozenLockShape(source) {
  return source.attached === false &&
    source.pid === undefined &&
    (source.protocol === undefined || source.protocol === 0) &&
    (source.startedAt === undefined || source.startedAt === 0) &&
    (source.restartSafe === undefined || source.restartSafe === false) &&
    !source.hasChild &&
    (source.cause === undefined || source.cause === '');
}

// Correlate basic entries against one GET /api/locks answer. Every
// domain must match exactly one history attempt with a consistent
// accepted terminal outcome, and no active/queued item may name a
// domain. Returns correlated entries sorted by domain, or null.
function correlateHistory(basicEntries, locksView) {
  if (!isRecord(locksView)) return null;
  const active = own(locksView, 'active');
  const queued = own(locksView, 'queued');
  const history = own(locksView, 'history');
  if (!Array.isArray(active) || !Array.isArray(queued) || !Array.isArray(history)) return null;
  const domains = new Set(basicEntries.map(entry => entry.domain));
  for (const list of [active, queued]) {
    for (const item of list) {
      if (!isRecord(item)) return null;
      const attempt = own(item, 'attempt_id');
      if (typeof attempt === 'string' && domains.has(attempt)) return null;
    }
  }
  const byAttempt = new Map();
  for (const item of history) {
    if (!isRecord(item)) return null;
    const attempt = own(item, 'attempt_id');
    if (typeof attempt !== 'string' || !domains.has(attempt)) continue;
    const matches = byAttempt.get(attempt) || [];
    matches.push(item);
    byAttempt.set(attempt, matches);
  }
  const entries = [];
  for (const basic of basicEntries) {
    const matches = byAttempt.get(basic.domain) || [];
    if (matches.length !== 1) return null;
    const item = matches[0];
    const outcome = own(item, 'outcome');
    const state = own(item, 'state');
    const execId = own(item, 'exec_id');
    const finishedAt = own(item, 'finished_at');
    if (typeof outcome !== 'string' || !ACCEPTED_HISTORY_OUTCOMES.has(outcome)) return null;
    if (state !== outcome) return null;
    if (!isBoundedId(execId)) return null;
    if (!Number.isSafeInteger(finishedAt) || finishedAt <= 0) return null;
    if (own(item, 'profile') !== basic.profile) return null;
    entries.push({
      domain: basic.domain, profile: basic.profile, reason: basic.reason,
      holderId: basic.holderId, execId, outcome, finishedAt,
    });
  }
  entries.sort((a, b) => (a.domain < b.domain ? -1 : a.domain > b.domain ? 1 : 0));
  return entries;
}

// True when a locks view names any of the domains as active/queued (or
// the view is too malformed to prove it does not): fail closed.
function locksViewConflicts(view, domains) {
  if (!isRecord(view)) return true;
  const wanted = domains instanceof Set ? domains : new Set(domains);
  for (const key of ['active', 'queued']) {
    const list = own(view, key);
    if (!Array.isArray(list)) return true;
    for (const item of list) {
      if (!isRecord(item)) return true;
      const attempt = own(item, 'attempt_id');
      if (typeof attempt === 'string' && wanted.has(attempt)) return true;
    }
  }
  return false;
}

// Build strict evidence from every original 409 source item. The raw
// count must equal the classified count: one unclassifiable item
// refuses the whole rescue. Classification never infers from holder id
// syntax. Returns null or {legacy, count, profiles, domains,
// holderIds, entries} with profiles/domains/holderIds sorted distinct
// and entries sorted by domain. locksView is required for legacy and
// consulted (active/queued exclusion) for modern when provided.
function buildEvidence(sourceItems, { version, legacyCutover = false, locksView = null } = {}) {
  const gate = classifyDaemonVersion(version);
  if (!gate || !Array.isArray(sourceItems) || sourceItems.length === 0) return null;
  const legacy = gate.kind === 'legacy';
  if (legacy && legacyCutover !== true) return null;
  const domains = new Set();
  const basic = [];
  for (const source of sourceItems) {
    if (!isRecord(source)) return null;
    const domain = canonicalDomain(source.lockDomain);
    if (!domain || domains.has(domain)) return null;
    domains.add(domain);
    if (!hasFrozenLockShape(source)) return null;
    if (!isBoundedId(source.id)) return null;
    const remote = parseRemoteContainmentError(source.error);
    if (!remote) return null;
    if (legacy) {
      // The frozen 0.55.x wire carries no spine fields.
      if (!(source.lockProfile === undefined || source.lockProfile === '') ||
          !(source.remoteUnverifiedTerminal === undefined || source.remoteUnverifiedTerminal === false) ||
          !(source.remoteCleanupState === undefined || source.remoteCleanupState === '')) return null;
    } else {
      if (source.remoteUnverifiedTerminal !== true) return null;
      if (source.lockProfile !== remote.profile) return null;
      if (!(source.remoteCleanupState === undefined || source.remoteCleanupState === '')) return null;
    }
    basic.push({
      domain, profile: remote.profile, reason: remote.reason, holderId: source.id,
    });
  }
  let entries;
  if (legacy) {
    entries = correlateHistory(basic, locksView);
    if (!entries) return null;
  } else {
    if (locksView !== null && locksViewConflicts(locksView, domains)) return null;
    entries = basic
      .map(entry => ({ ...entry, execId: null, outcome: null, finishedAt: null }))
      .sort((a, b) => (a.domain < b.domain ? -1 : a.domain > b.domain ? 1 : 0));
  }
  const profiles = [...new Set(entries.map(entry => entry.profile))].sort();
  const holderIds = entries.map(entry => entry.holderId).sort();
  if (new Set(holderIds).size !== holderIds.length) return null;
  return {
    legacy, count: entries.length, profiles,
    domains: entries.map(entry => entry.domain), holderIds, entries,
  };
}

// ---- holder census ------------------------------------------------------------

// Summarize one /holders entry from own fields only. A holder is a
// verified live non-lock residual only when it is provably live (pid,
// protocol and start all recorded) and provably not one of the 409 lock
// failures: its id is absent from the lock holder set (an eligible 409
// census contains no live holder, so a live process holder cannot be a
// lock row), and any child it reports runs in a known mode. Anything
// else is unknown evidence and refuses the census.
function summarizeHolderCensus(listing, lockHolderIds) {
  if (!isRecord(listing)) return null;
  const incomplete = own(listing, 'incomplete');
  if (incomplete === true || (incomplete !== undefined && typeof incomplete !== 'boolean')) return null;
  const holders = own(listing, 'holders');
  if (!Array.isArray(holders)) return null;
  const lockIds = lockHolderIds instanceof Set ? lockHolderIds : new Set(lockHolderIds || []);
  const seen = new Set();
  const residuals = [];
  for (const holder of holders) {
    if (!isRecord(holder)) return null;
    const id = own(holder, 'id');
    if (!isBoundedId(id) || seen.has(id)) return null;
    seen.add(id);
    const pid = own(holder, 'pid');
    const protocol = own(holder, 'protocol');
    const startedAt = own(holder, 'started_at');
    const attached = own(holder, 'attached');
    const restartSafe = own(holder, 'restart_safe');
    if (lockIds.has(id)) {
      // A 409 lock holder may still be listed, but only in its frozen
      // dead shape; a live-looking entry contradicts the 409 census.
      const live = (Number.isSafeInteger(pid) && pid > 0) ||
        (Number.isSafeInteger(protocol) && protocol > 0) ||
        (Number.isSafeInteger(startedAt) && startedAt > 0);
      if (live) return null;
      continue;
    }
    if (!Number.isSafeInteger(pid) || pid <= 0 ||
        !Number.isSafeInteger(protocol) || protocol < 1 ||
        !Number.isSafeInteger(startedAt) || startedAt <= 0 ||
        typeof attached !== 'boolean' ||
        (restartSafe !== undefined && typeof restartSafe !== 'boolean')) return null;
    let childMode = null;
    let childState = null;
    const child = own(holder, 'child');
    if (child !== undefined && child !== null) {
      if (!isRecord(child)) return null;
      const mode = own(child, 'mode');
      const state = own(child, 'state');
      if (mode !== undefined && mode !== 'pty' && mode !== 'pipe') return null;
      if (state !== undefined && typeof state !== 'string') return null;
      childMode = typeof mode === 'string' ? mode : null;
      childState = typeof state === 'string' ? state : null;
    }
    residuals.push({
      id, pid, protocol, startedAt,
      restartSafe: restartSafe === true, attached, childMode, childState,
    });
  }
  residuals.sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  return { residuals };
}

// ---- plan validation / comparison ---------------------------------------------

function sortedUniqueStrings(values) {
  return Array.isArray(values) && values.every(value => typeof value === 'string') &&
    values.every((value, i) => i === 0 || values[i - 1] < value) &&
    new Set(values).size === values.length;
}

function sameEntryList(a, b) {
  if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false;
  return a.every((entry, i) => {
    const other = b[i];
    return isRecord(entry) && isRecord(other) &&
      entry.domain === other.domain && entry.profile === other.profile &&
      entry.reason === other.reason && entry.holderId === other.holderId &&
      entry.execId === other.execId && entry.outcome === other.outcome &&
      entry.finishedAt === other.finishedAt;
  });
}

function sameResidualList(a, b) {
  if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false;
  const byId = list => [...list].sort((x, y) => (x.id < y.id ? -1 : x.id > y.id ? 1 : 0));
  const left = byId(a), right = byId(b);
  return left.every((entry, i) => {
    const other = right[i];
    return isRecord(entry) && isRecord(other) &&
      entry.id === other.id && entry.pid === other.pid &&
      entry.protocol === other.protocol && entry.startedAt === other.startedAt &&
      entry.restartSafe === other.restartSafe && entry.attached === other.attached &&
      entry.childMode === other.childMode && entry.childState === other.childState;
  });
}

// Validate a (possibly caller-tampered) plan before resume trusts it.
// Returns a normalized copy or null. The exact version string is
// retained; only the legacy owner proof carries the normalized core.
function validatePlan(plan) {
  if (!isRecord(plan)) return null;
  const version = own(plan, 'version');
  const legacy = own(plan, 'legacy');
  const gate = classifyDaemonVersion(version);
  if (!gate || typeof legacy !== 'boolean' || legacy !== (gate.kind === 'legacy')) return null;
  const count = own(plan, 'count');
  const profiles = own(plan, 'profiles');
  const domains = own(plan, 'domains');
  const holderIds = own(plan, 'holderIds');
  const entries = own(plan, 'entries');
  const residuals = own(plan, 'residuals');
  const ownerProof = own(plan, 'ownerProof');
  if (!Number.isSafeInteger(count) || count <= 0) return null;
  if (!Array.isArray(entries) || entries.length !== count) return null;
  if (!sortedUniqueStrings(profiles) || !profiles.every(profile => isValidProfileName(profile))) return null;
  if (!sortedUniqueStrings(domains) || !domains.every(domain => canonicalDomain(domain) === domain)) return null;
  if (!sortedUniqueStrings(holderIds) || holderIds.length !== count || !holderIds.every(isBoundedId)) return null;
  const entryDomains = entries.map(entry => (isRecord(entry) ? own(entry, 'domain') : undefined));
  if (!entryDomains.every((domain, i) => domain === domains[i])) return null;
  const entryProfiles = [...new Set(entries.map(entry => own(entry, 'profile')))].sort();
  if (JSON.stringify(entryProfiles) !== JSON.stringify(profiles)) return null;
  const entryHolders = entries.map(entry => own(entry, 'holderId')).sort();
  if (JSON.stringify(entryHolders) !== JSON.stringify(holderIds)) return null;
  for (const entry of entries) {
    if (!isValidProfileName(own(entry, 'profile'))) return null;
    const reason = own(entry, 'reason');
    if (reason !== 'not_durably_recorded' && reason !== 'not_acknowledged') return null;
    if (!isBoundedId(own(entry, 'holderId'))) return null;
    if (legacy) {
      if (!isBoundedId(own(entry, 'execId'))) return null;
      if (!ACCEPTED_HISTORY_OUTCOMES.has(own(entry, 'outcome'))) return null;
      const finishedAt = own(entry, 'finishedAt');
      if (!Number.isSafeInteger(finishedAt) || finishedAt <= 0) return null;
    } else if (own(entry, 'execId') !== null || own(entry, 'outcome') !== null || own(entry, 'finishedAt') !== null) {
      return null;
    }
  }
  if (!Array.isArray(residuals)) return null;
  const residualIds = residuals.map(entry => (isRecord(entry) ? own(entry, 'id') : undefined));
  if (!residualIds.every(isBoundedId) || new Set(residualIds).size !== residualIds.length) return null;
  for (const residual of residuals) {
    if (!Number.isSafeInteger(own(residual, 'pid')) || own(residual, 'pid') <= 0) return null;
    if (!Number.isSafeInteger(own(residual, 'protocol')) || own(residual, 'protocol') < 1) return null;
    if (!Number.isSafeInteger(own(residual, 'startedAt')) || own(residual, 'startedAt') <= 0) return null;
    if (typeof own(residual, 'attached') !== 'boolean') return null;
    if (typeof own(residual, 'restartSafe') !== 'boolean') return null;
    const mode = own(residual, 'childMode');
    if (mode !== null && mode !== 'pty' && mode !== 'pipe') return null;
    const state = own(residual, 'childState');
    if (state !== null && typeof state !== 'string') return null;
  }
  let proof = null;
  if (legacy) {
    if (!isRecord(ownerProof)) return null;
    proof = ownerProofFromHealth({
      pid: own(ownerProof, 'pid'), version, contentHash: own(ownerProof, 'content_hash'),
    });
    if (!proof || proof.version !== own(ownerProof, 'version') || proof.pid !== own(ownerProof, 'pid') ||
        proof.content_hash !== own(ownerProof, 'content_hash')) return null;
  } else if (ownerProof !== null && ownerProof !== undefined) {
    return null;
  }
  return {
    version, legacy, count, profiles: [...profiles], domains: [...domains],
    holderIds: [...holderIds],
    entries: entries.map(entry => ({
      domain: own(entry, 'domain'), profile: own(entry, 'profile'), reason: own(entry, 'reason'),
      holderId: own(entry, 'holderId'), execId: own(entry, 'execId'),
      outcome: own(entry, 'outcome'), finishedAt: own(entry, 'finishedAt'),
    })),
    residuals: residuals.map(residual => ({
      id: own(residual, 'id'), pid: own(residual, 'pid'), protocol: own(residual, 'protocol'),
      startedAt: own(residual, 'startedAt'), restartSafe: own(residual, 'restartSafe'),
      attached: own(residual, 'attached'), childMode: own(residual, 'childMode'),
      childState: own(residual, 'childState'),
    })),
    ownerProof: proof,
  };
}

// Exact evidence equality between a fresh classification and a plan.
function sameEvidence(evidence, plan) {
  return isRecord(evidence) && isRecord(plan) &&
    evidence.count === plan.count && evidence.legacy === plan.legacy &&
    JSON.stringify(evidence.profiles) === JSON.stringify(plan.profiles) &&
    JSON.stringify(evidence.domains) === JSON.stringify(plan.domains) &&
    JSON.stringify(evidence.holderIds) === JSON.stringify(plan.holderIds) &&
    sameEntryList(evidence.entries, plan.entries);
}

function freezePlan(plan) {
  for (const entry of plan.entries) Object.freeze(entry);
  for (const residual of plan.residuals) Object.freeze(residual);
  if (plan.ownerProof) Object.freeze(plan.ownerProof);
  Object.freeze(plan.entries);
  Object.freeze(plan.residuals);
  Object.freeze(plan.profiles);
  Object.freeze(plan.domains);
  Object.freeze(plan.holderIds);
  return Object.freeze(plan);
}

module.exports = {
  RESCUE_MAX_BYTES, ACCEPTED_HISTORY_OUTCOMES,
  classifyDaemonVersion, ownerProofFromHealth, sameOwnerProof,
  canonicalDomain, extractRemainingSource, buildEvidence, correlateHistory,
  locksViewConflicts, summarizeHolderCensus,
  validatePlan, sameEvidence, sameEntryList, sameResidualList, freezePlan,
};
