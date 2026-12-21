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

// The exact domain string as received: case is preserved and never
// folded, so a history attempt_id must match the 409 lock_domain
// byte-for-byte. Inconsistent casing is failed evidence, not a match.
function exactDomain(domain) {
  return typeof domain === 'string' && domain !== '' && UUID_SHAPE.test(domain) ? domain : null;
}

// Go wsholder.ValidID: ^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$ and not the
// reserved script directory name. Only such an id is safely routable
// to POST /holders/<id>/stop.
const VALID_HOLDER_ID = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/;
function isValidHolderId(id) {
  return typeof id === 'string' && id !== 'bin' && VALID_HOLDER_ID.test(id);
}

// Placeholder for a present field whose value is not a safe normalized
// scalar: classification sees a present-but-invalid value (never
// absent, never the original nested/secrecy-bearing data).
const INVALID_FIELD = Object.freeze({});
function normalizedField(value, predicate) {
  if (value === undefined) return undefined;
  return predicate(value) ? value : INVALID_FIELD;
}
const isStringValue = value => typeof value === 'string';
const isBooleanValue = value => typeof value === 'boolean';
const isNumberValue = value => typeof value === 'number';

// Normalize a remaining item's error to the exact remote containment
// sentence when it parses as one; anything else (free text, a tail
// past the sentence, a non-string) becomes the invalid placeholder so
// no raw tail is ever carried in the rescue source. Diagnostics use
// their own projection and are unaffected.
function normalizedError(error) {
  if (error === undefined) return undefined;
  if (typeof error !== 'string') return INVALID_FIELD;
  const remote = parseRemoteContainmentError(error);
  if (!remote) return INVALID_FIELD;
  const reason = remote.reason === 'not_durably_recorded'
    ? 'cleanup is not durably recorded' : 'cleanup has not been acknowledged';
  return `the locked job's containment domain is not proven empty: remote profile "${remote.profile}" ${reason}`;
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

// Strict validation of an already-normalized dead-owner proof (the
// shape handed to a flagged launch): exactly the three allowlisted
// fields, and the version must already be the normalized 0.55.<patch>
// core (a '-dev' suffix or a leading-zero patch is rejected, never
// silently normalized). Returns a fresh {pid, version, content_hash}
// or null; hostile getters read as absent through own().
function normalizeCutoverOwnerProof(proof) {
  try {
    if (!isRecord(proof)) return null;
    const keys = Object.keys(proof);
    if (keys.length !== 3 || !keys.includes('pid') || !keys.includes('version') ||
        !keys.includes('content_hash')) return null;
    const pid = own(proof, 'pid');
    const version = own(proof, 'version');
    const contentHash = own(proof, 'content_hash');
    const normalized = ownerProofFromHealth({ pid, version, contentHash });
    if (!normalized || normalized.pid !== pid || normalized.version !== version ||
        normalized.content_hash !== contentHash) return null;
    return normalized;
  } catch { return null; }
}

// ---- consent prompt ---------------------------------------------------------
// One shared wording for every remote-lock rescue surface (the runtime
// prompt, the cutover dialog and the Full Quit dialog): continuing
// proceeds with shutdown WITHOUT proof that cleanup happened. No
// clearance of the records is claimed or promised, the override never
// deletes or acknowledges them, and unverified remote work may still
// run. On the legacy cutover path an upgrade is attempted only after
// the 0.55.x background stops.
const REMOTE_LOCK_RESCUE_TITLE = 'Unverified remote locks';
const REMOTE_LOCK_RESCUE_FALLBACK = 'Unverified remote lock records could not be proven cleaned up. Continuing proceeds with shutdown without proof that cleanup happened; no clearance is claimed or promised. Unverified remote work may still run. For an upgrade from 0.55.x, the upgrade will be attempted after shutdown.';

function remoteLockRescueMessage(prompt) {
  try {
    if (prompt && typeof prompt === 'object' && typeof prompt.message === 'string' &&
        prompt.message.length > 0 && prompt.message.length <= 4096) return prompt.message;
  } catch {}
  return REMOTE_LOCK_RESCUE_FALLBACK;
}

// Bounded prompt text from a validated plan's count and profile tokens:
// at most five validated profile names plus a count of the rest.
function buildRescuePromptMessage({ count, legacy = false, profiles } = {}) {
  const safe = (Array.isArray(profiles) ? profiles : [])
    .filter(profile => typeof profile === 'string' && isValidProfileName(profile));
  const shown = safe.slice(0, 5);
  const more = safe.length - shown.length;
  const records = count === 1 ? '1 unverified remote lock record' : `${count} unverified remote lock records`;
  const profileLine = shown.length
    ? `Profiles: ${shown.join(', ')}${more > 0 ? ` and ${more} more` : ''}.\n` : '';
  const action = legacy
    ? 'Continuing proceeds with shutdown without proof that cleanup happened; no clearance of these records is claimed or promised. The 0.55.x background will be stopped and the upgrade will be attempted. Unverified remote work may still run.'
    : 'Continuing proceeds with shutdown without proof that cleanup happened; no clearance of these records is claimed or promised. Unverified remote work may still run.';
  return `The background has ${records} whose cleanup cannot be proven.\n${profileLine}\n${action}`;
}

// ---- original 409 evidence ----------------------------------------------------

// Extract the evidence source from raw remaining items: own allowlisted
// fields only, never the session blob, and only safe normalized scalars
// (a present non-scalar becomes the invalid placeholder, never the
// original nested value). Undefined means absent (the frozen
// lock-failure wire omits zero fields), which the classifier below
// distinguishes from a present value.
function extractRemainingSource(items) {
  if (!Array.isArray(items)) return [];
  return items.map(item => {
    if (!isRecord(item)) return {};
    const child = own(item, 'child');
    return {
      id: normalizedField(own(item, 'id'), isStringValue),
      lockDomain: normalizedField(own(item, 'lock_domain'), isStringValue),
      attached: normalizedField(own(item, 'attached'), isBooleanValue),
      cause: normalizedField(own(item, 'cause'), isStringValue),
      pid: normalizedField(own(item, 'pid'), isNumberValue),
      protocol: normalizedField(own(item, 'protocol'), isNumberValue),
      startedAt: normalizedField(own(item, 'started_at'), isNumberValue),
      restartSafe: normalizedField(own(item, 'restart_safe'), isBooleanValue),
      hasChild: child !== undefined && child !== null,
      error: normalizedError(own(item, 'error')),
      lockProfile: normalizedField(own(item, 'lock_profile'), isStringValue),
      remoteCleanupState: normalizedField(own(item, 'remote_cleanup_state'), isStringValue),
      remoteUnverifiedTerminal: normalizedField(own(item, 'remote_unverified_terminal'), isBooleanValue),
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

// Shared locks-view scan for correlateHistory and locksViewConflicts.
// A view is usable evidence only when it carries no /api/locks error
// (a present nonempty or non-string `error` fails closed), every
// scanned item is a record with a well-formed attempt_id domain, and
// no attempt_id is a case-variant of a wanted domain (inconsistent
// casing is ambiguous evidence, never a match). Malformed or missing
// attempt ids fail the whole view: no partial matching. Returns the
// scanned lists, or null.
function scanAttemptLists(view, wantedDomains, { requireHistory }) {
  if (!isRecord(view)) return null;
  const error = own(view, 'error');
  if (error !== undefined && error !== '') return null;
  const wanted = wantedDomains instanceof Set ? wantedDomains : new Set(wantedDomains || []);
  const foldedWanted = new Map();
  for (const domain of wanted) {
    const folded = exactDomain(domain);
    if (!folded) return null;
    const key = folded.toLowerCase();
    const prior = foldedWanted.get(key);
    if (prior !== undefined && prior !== folded) return null;
    foldedWanted.set(key, folded);
  }
  const lists = {};
  const names = ['active', 'queued', 'history'];
  for (const name of names) {
    const list = own(view, name);
    if (name === 'history' && !requireHistory && list === undefined) {
      lists[name] = [];
      continue;
    }
    if (!Array.isArray(list)) return null;
    for (const item of list) {
      if (!isRecord(item)) return null;
      const attempt = own(item, 'attempt_id');
      const exact = exactDomain(attempt);
      if (!exact) return null;
      const wantedExact = foldedWanted.get(exact.toLowerCase());
      if (wantedExact !== undefined && wantedExact !== exact) return null;
    }
    lists[name] = list;
  }
  return lists;
}

// Correlate basic entries against one GET /api/locks answer. Every
// domain must match exactly one history attempt with a consistent
// accepted terminal outcome, and no active/queued item may name a
// domain. Returns correlated entries sorted by domain, or null.
function correlateHistory(basicEntries, locksView) {
  if (!Array.isArray(basicEntries)) return null;
  const domains = new Set(basicEntries.map(entry => entry.domain));
  const scanned = scanAttemptLists(locksView, domains, { requireHistory: true });
  if (!scanned) return null;
  for (const list of [scanned.active, scanned.queued]) {
    for (const item of list) {
      if (domains.has(own(item, 'attempt_id'))) return null;
    }
  }
  const byAttempt = new Map();
  for (const item of scanned.history) {
    const attempt = own(item, 'attempt_id');
    if (!domains.has(attempt)) continue;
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
    // When the history row names its host, it must be the remote
    // profile exactly; an absent host_id (older projections) is the
    // only tolerated omission.
    const hostId = own(item, 'host_id');
    if (hostId !== undefined && hostId !== basic.profile) return null;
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
  const wanted = domains instanceof Set ? domains : new Set(domains);
  const scanned = scanAttemptLists(view, wanted, { requireHistory: false });
  if (!scanned) return true;
  for (const list of [scanned.active, scanned.queued]) {
    for (const item of list) {
      if (wanted.has(own(item, 'attempt_id'))) return true;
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
    const domain = exactDomain(source.lockDomain);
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

// Summarize one /holders listing from own fields only. Post-409, a
// live holder's absence of proof proves nothing: a new lock may have
// arrived after the 409, and a pipe or childless holder cannot
// positively prove it is not that lock. A non-lock residual is
// therefore verified only as a RUNNING PTY child (locks are never
// PTYs) with a known safe routable holder id (Go wsholder.ValidID),
// can_stop permission, complete non-contradictory metadata and no
// cause. Residuals are a legacy-cutover-only allowance: with
// allowResiduals false (modern), any non-lock holder entry refuses
// the census, so nothing is ever stopped via /holders on modern.
// A 409 lock-id entry may still be listed only in its exact frozen
// dead shape; attached, live-looking, or otherwise contradictory
// lock-id entries refuse the census. Anything else unknown also
// refuses: guessed stops are forbidden.
function summarizeHolderCensus(listing, lockHolderIds, { allowResiduals = false } = {}) {
  if (!isRecord(listing)) return null;
  const incomplete = own(listing, 'incomplete');
  if (incomplete === true || (incomplete !== undefined && typeof incomplete !== 'boolean')) return null;
  const holders = own(listing, 'holders');
  if (!Array.isArray(holders)) return null;
  const canStop = own(listing, 'can_stop') === true;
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
    const cause = own(holder, 'cause');
    const child = own(holder, 'child');
    if (lockIds.has(id)) {
      // Only the exact frozen dead shape corroborates the 409: not
      // attached, no pid, zero protocol/start, not restart-safe, no
      // cause, no child. Anything else contradicts it.
      if (attached !== false || pid !== undefined ||
          !(protocol === undefined || protocol === 0) ||
          !(startedAt === undefined || startedAt === 0) ||
          !(restartSafe === undefined || restartSafe === false) ||
          !(cause === undefined || cause === '') ||
          (child !== undefined && child !== null)) return null;
      continue;
    }
    if (allowResiduals !== true) return null;
    if (!isValidHolderId(id) || !canStop) return null;
    if (!Number.isSafeInteger(pid) || pid <= 0 ||
        !Number.isSafeInteger(protocol) || protocol < 1 ||
        !Number.isSafeInteger(startedAt) || startedAt <= 0 ||
        typeof attached !== 'boolean' ||
        typeof restartSafe !== 'boolean') return null;
    if (cause !== undefined && cause !== '') return null;
    if (!isRecord(child)) return null;
    // The daemon reports a child only for an attached holder and a
    // cause only for an unattached one; the mirror image contradicts
    // the listing's own construction.
    if (attached !== true) return null;
    const mode = own(child, 'mode');
    const state = own(child, 'state');
    if (mode !== 'pty' || state !== 'running') return null;
    residuals.push({
      id, pid, protocol, startedAt,
      restartSafe, attached, childMode: mode, childState: state,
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
  if (!sortedUniqueStrings(domains) || !domains.every(domain => exactDomain(domain) === domain)) return null;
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
  // Residuals are a legacy-cutover-only allowance: a modern plan
  // carries none, and resume never stops a holder via /holders on
  // modern (the daemon's own flagged full stop owns holder stops).
  if (!legacy && residuals.length !== 0) return null;
  const residualIds = residuals.map(entry => (isRecord(entry) ? own(entry, 'id') : undefined));
  if (!residualIds.every(isBoundedId) || new Set(residualIds).size !== residualIds.length) return null;
  for (const residual of residuals) {
    if (!isValidHolderId(own(residual, 'id'))) return null;
    if (!Number.isSafeInteger(own(residual, 'pid')) || own(residual, 'pid') <= 0) return null;
    if (!Number.isSafeInteger(own(residual, 'protocol')) || own(residual, 'protocol') < 1) return null;
    if (!Number.isSafeInteger(own(residual, 'startedAt')) || own(residual, 'startedAt') <= 0) return null;
    if (own(residual, 'attached') !== true) return null;
    if (typeof own(residual, 'restartSafe') !== 'boolean') return null;
    if (own(residual, 'childMode') !== 'pty' || own(residual, 'childState') !== 'running') return null;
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
  classifyDaemonVersion, ownerProofFromHealth, normalizeCutoverOwnerProof, sameOwnerProof,
  REMOTE_LOCK_RESCUE_TITLE, REMOTE_LOCK_RESCUE_FALLBACK, remoteLockRescueMessage,
  buildRescuePromptMessage,
  canonicalDomain, exactDomain, isValidHolderId, extractRemainingSource, buildEvidence, correlateHistory,
  locksViewConflicts, summarizeHolderCensus,
  validatePlan, sameEvidence, sameEntryList, sameResidualList, freezePlan,
};
