'use strict';
// Bounded, allowlisted projection of full-stop remaining entries for the
// shell log and the native dialogs. This mirrors the daemon's own
// full-stop diagnostic projection: only values matching a known safe
// format or a known safe error template survive, before any truncation.
// Anything else is omitted (identity-like fields) or replaced with a
// redacted classification (the error); arbitrary peer text is never
// forwarded. The holder's session blob and every other field are never
// read. Each sink (log, dialog) reprojects through here independently,
// so a caller that hands a raw or tampered outcome to one sink cannot
// smuggle unsafe values into it.

// At most this many projected item records are kept or emitted.
const MAX_REMAINING_ITEMS = 1000;
// Every projected string is bounded to this many characters (after the
// safe-value check, never before it).
const MAX_DIAGNOSTIC_STRING = 512;
// Native dialogs show at most this many item lines...
const MAX_DIALOG_LINES = 5;
// ...each at most this many characters.
const MAX_DIALOG_LINE = 160;
// Stand-in for a stop failure whose text matches no known safe template.
const ERROR_REDACTED = 'error_redacted';

// Safe request-failure categories for a full stop. 'request-not-sent'
// means verification failed before anything was sent (the caller throws
// a fixed typed error carrying it); the rest ride on the returned
// { kind: 'unknown' } outcome, where the request may already have
// reached the daemon, so the stop stays uncertain.
const FAILURE_CATEGORIES = Object.freeze({
  REQUEST_NOT_SENT: 'request-not-sent',
  REQUEST_FAILED: 'request-failed',
  RESPONSE_READ_FAILED: 'response-read-failed',
  RESPONSE_TOO_LARGE: 'response-too-large',
});
const FAILURE_CATEGORY_VALUES = new Set(Object.values(FAILURE_CATEGORIES));

function isFailureCategory(value) {
  return typeof value === 'string' && FAILURE_CATEGORY_VALUES.has(value);
}

// ---- safe value grammar (mirrors the daemon projection) -------------------

const VALID_ID = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/;
const SAFE_TOKEN_MAX = 125;

function isSafeToken(s, maxLen) {
  if (typeof s !== 'string' || s === '' || s.length > maxLen) return false;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    const alnum = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9');
    if (!alnum && !(i > 0 && (c === '_' || c === '-'))) return false;
  }
  return true;
}

function isExecID(id) {
  if (id.startsWith('exec_')) {
    const words = id.slice(5).split('-');
    return words.length === 3 && words.every(w => w !== '' && /^[a-z]+$/.test(w));
  }
  if (!id.startsWith('exec-')) return false;
  const rest = id.slice(5);
  const cut = rest.indexOf('-');
  if (cut < 0) return false;
  const millis = rest.slice(0, cut);
  const hex = rest.slice(cut + 1);
  return millis.length >= 1 && millis.length <= 19 && /^[0-9]+$/.test(millis) &&
    /^[0-9a-f]{16}$/.test(hex);
}

function safeID(id) {
  if (typeof id !== 'string') return '';
  if (id !== 'bin' && VALID_ID.test(id)) return id;
  if (isExecID(id)) return id;
  for (const prefix of ['gc-', 'gp-', 'gs-']) {
    if (id.startsWith(prefix) && isSafeToken(id.slice(prefix.length), SAFE_TOKEN_MAX)) return id;
  }
  // Durable holder ids carry a session reply id after the prefix.
  if (id.startsWith('durable.') && /^[a-z0-9]{1,64}$/.test(id.slice(8))) return id;
  return '';
}

const SAFE_CAUSES = new Set(['no_answer', 'protocol', 'token']);

function safeCause(cause) {
  return typeof cause === 'string' && SAFE_CAUSES.has(cause) ? cause : '';
}

// Remote lock profile names follow wslockremote.ValidateProfileName:
// a 1..64 character token and never the reserved local name. A profile
// is an identity-like value, so anything outside that grammar is omitted
// rather than copied.
const PROFILE_NAME = /^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$/;

function isValidProfileName(name) {
  return typeof name === 'string' && PROFILE_NAME.test(name) && !/^local$/i.test(name);
}

// The exact remote containment sentences the daemon produces:
//   the locked job's containment domain is not proven empty: remote
//   profile %q cleanup is not durably recorded
//   ... cleanup has not been acknowledged
// Only the full exact sentence with a validated Go-quoted profile (for
// this token alphabet %q is plain double quotes) preserves its reason;
// any tail past the sentence falls back to the safe prefix alone.
const REMOTE_CONTAINMENT = /^the locked job's containment domain is not proven empty: remote profile "([^"]*)" cleanup (is not durably recorded|has not been acknowledged)$/;

function parseRemoteContainmentError(s) {
  if (typeof s !== 'string') return null;
  const match = REMOTE_CONTAINMENT.exec(s);
  if (!match || !isValidProfileName(match[1])) return null;
  return {
    profile: match[1],
    reason: match[2] === 'is not durably recorded' ? 'not_durably_recorded' : 'not_acknowledged',
  };
}

function safeLockDomain(domain) {
  if (typeof domain !== 'string' || domain.length !== 36) return '';
  for (let i = 0; i < 36; i++) {
    const c = domain[i];
    if (i === 8 || i === 13 || i === 18 || i === 23) {
      if (c !== '-') return '';
    } else if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'))) {
      return '';
    }
  }
  return domain;
}

// Exact sentences and codes the daemon itself produces. Keep in step
// with the daemon projection: a text that is not listed here (or does
// not match a template/prefix/code below) never survives as free text.
const KNOWN_ERRORS = new Set([
  "the process under the holder's PID does not match its recorded start time; not killed",
  'unknown holder',
  'unknown holder, and the holder census is incomplete: it may still run',
  'every session holder is being stopped; no new one starts',
  'the child exited and its exit acknowledgement is pending; wait for the automatic retry',
  'unknown durable session',
  'context deadline exceeded',
  'context canceled',
  'the holder still runs after the stop',
  'the durable session is still open',
  'the durable session record is unavailable',
  'durable sessions are stopping for Full Quit',
  'Go holder inventory is unavailable',
  'Go holder connection is unavailable',
  'Go holder shutdown is incomplete',
  'Core tenant inventory is incomplete',
]);

// Templates whose only variable part is a decimal pid. A wrapped or
// joined tail after the template is dropped with the match.
const DECIMAL_TEMPLATES = [
  ['the start time of process ', ' could not be read, so it was not killed'],
  ['holder process ', ' did not end'],
  ['invalid holder pid ', '; not killed'],
];

// Known sentences whose wrapped (": ") or joined ("\n") tail is dropped:
// the returned value is the safe prefix alone.
const SAFE_PREFIXES = [
  "the locked job's containment domain is not proven empty",
  'the durable session could not be marked closed',
  'Go child remains live',
  'Go child remains unacknowledged',
  'holder: not attached',
  'holder: the child started, but its input was not delivered',
];

// Legacy holder protocol refusal codes ("holder: <code>: <message>").
const LEGACY_HOLDER_CODES = new Set([
  'already_spawned', 'bad_request', 'input_closed', 'input_overflow',
  'no_child', 'not_pty', 'protocol', 'resize_failed', 'signal_failed',
  'spawn_failed', 'stopping', 'token', 'unknown_op',
]);

// Go holder wire protocol refusal codes ("<code>: <message>").
const CORE_CODES = new Set([
  'adapter', 'authentication', 'capacity', 'cleanup_failed',
  'cleanup_pending', 'closed', 'detached', 'disconnected',
  'drain_only', 'draining', 'executable', 'frame_too_large',
  'id_conflict', 'identity', 'identity_uncertain',
  'incarnation_changed', 'input_closed', 'internal',
  'invalid_limits', 'invalid_record', 'inventory_incomplete',
  'malformed', 'not_exited', 'not_found', 'not_running',
  'not_started', 'outcome_unknown', 'pending', 'process',
  'quarantined', 'request_id', 'result_expired', 'shard_close_expired',
  'shard_exited', 'slow_consumer', 'startup_ownership',
  'tenant_quarantined', 'unsupported_feature', 'unsupported_operation',
  'unsupported_record', 'unsupported_signal', 'validation',
]);

function hasSafePrefix(s, prefix) {
  return s === prefix || s.startsWith(prefix + ': ') || s.startsWith(prefix + '\n');
}

function decimalTemplate(s, prefix, suffix) {
  if (!s.startsWith(prefix)) return null;
  const rest = s.slice(prefix.length);
  let i = rest.startsWith('-') ? 1 : 0;
  const digitStart = i;
  while (i < rest.length && rest[i] >= '0' && rest[i] <= '9') i++;
  if (i === digitStart) return null;
  const matched = prefix + rest.slice(0, i) + suffix;
  if (!s.startsWith(matched)) return null;
  const tail = s.slice(matched.length);
  return tail === '' || tail.startsWith(': ') || tail.startsWith('\n') ? matched : null;
}

function knownError(s) {
  if (KNOWN_ERRORS.has(s)) return s;
  // The exact remote containment sentence is a fixed point, so a
  // projected record reprojects unchanged in both sinks.
  if (parseRemoteContainmentError(s)) return s;
  for (const [prefix, suffix] of DECIMAL_TEMPLATES) {
    const matched = decimalTemplate(s, prefix, suffix);
    if (matched !== null) return matched;
  }
  for (const prefix of SAFE_PREFIXES) {
    if (hasSafePrefix(s, prefix)) return prefix;
  }
  if (s.startsWith('holder: ')) {
    const rest = s.slice('holder: '.length);
    // The bare legacy classification this projection itself emits
    // ('holder: <code>') is a fixed point: accept it exactly, with no
    // suffix, so sink reprojection preserves it.
    if (LEGACY_HOLDER_CODES.has(rest)) return s;
    const cut = rest.indexOf(': ');
    if (cut > 0 && LEGACY_HOLDER_CODES.has(rest.slice(0, cut))) return 'holder: ' + rest.slice(0, cut);
  }
  // The bare Core code this projection itself emits is a fixed point:
  // accept the exact closed-set code only, never a suffixed/free-text
  // variant, so sink reprojection preserves it.
  if (CORE_CODES.has(s)) return s;
  const cut = s.indexOf(': ');
  if (cut > 0 && CORE_CODES.has(s.slice(0, cut))) return s.slice(0, cut);
  return null;
}

function boundString(s) {
  if (typeof s !== 'string') return s;
  const chars = Array.from(s);
  return chars.length <= MAX_DIAGNOSTIC_STRING ? s : chars.slice(0, MAX_DIAGNOSTIC_STRING).join('');
}

function safeError(s) {
  if (typeof s !== 'string' || s === '') return '';
  const safe = knownError(s);
  return boundString(safe === null ? ERROR_REDACTED : safe);
}

// Escape control characters so a projected value can never inject lines
// into a dialog or a log record. Projected values are already free of
// controls by construction; this is defense in depth for formatting.
function escapeControls(s) {
  return String(s).replace(/[\u0000-\u001f\u007f-\u009f]/g, c => {
    if (c === '\n') return '\\n';
    if (c === '\r') return '\\r';
    if (c === '\t') return '\\t';
    return '\\u' + c.codePointAt(0).toString(16).padStart(4, '0');
  });
}

// ---- projection ------------------------------------------------------------

// Read one own field without ever consulting the prototype chain or
// letting a hostile getter escape: a throwing accessor reads as absent.
function own(item, key) {
  try {
    return Object.prototype.hasOwnProperty.call(item, key) ? item[key] : undefined;
  } catch {
    return undefined;
  }
}

function hasOwn(item, key) {
  try {
    return Object.prototype.hasOwnProperty.call(item, key);
  } catch {
    return false;
  }
}

// Project one raw remaining entry. Returns null when the entry is not a
// usable record (not a non-null, non-array object, or no field survives
// its safe-value check). Accepts both the wire name lock_domain and the
// already-projected lockDomain, so projection is idempotent. Session,
// cancel and every other field are never read.
function projectRemainingItem(item) {
  if (!item || typeof item !== 'object' || Array.isArray(item)) return null;
  const record = {};
  const id = safeID(own(item, 'id'));
  if (id) record.id = boundString(id);
  const pid = own(item, 'pid');
  if (Number.isSafeInteger(pid) && pid > 0) record.pid = pid;
  const attached = own(item, 'attached');
  if (typeof attached === 'boolean') record.attached = attached;
  const cause = safeCause(own(item, 'cause'));
  if (cause) record.cause = cause;
  const domainRaw = hasOwn(item, 'lock_domain') ? own(item, 'lock_domain') : own(item, 'lockDomain');
  const lockDomain = safeLockDomain(domainRaw);
  if (lockDomain) record.lockDomain = boundString(lockDomain);
  const profileRaw = hasOwn(item, 'lock_profile') ? own(item, 'lock_profile') : own(item, 'lockProfile');
  const lockProfile = isValidProfileName(profileRaw) ? profileRaw : '';
  if (lockProfile) record.lockProfile = boundString(lockProfile);
  const stateRaw = hasOwn(item, 'remote_cleanup_state') ? own(item, 'remote_cleanup_state') : own(item, 'remoteCleanupState');
  const unverifiedRaw = hasOwn(item, 'remote_unverified_terminal')
    ? own(item, 'remote_unverified_terminal') : own(item, 'remoteUnverifiedTerminal');
  // Mirrors the daemon projection: acked/never_started pass through, a
  // remote-shaped entry with any other value reads as unrecorded, and
  // non-remote failures omit the field entirely.
  let remoteCleanupState = '';
  if (stateRaw === 'acked' || stateRaw === 'never_started') remoteCleanupState = stateRaw;
  else if ((typeof profileRaw === 'string' && profileRaw !== '') || unverifiedRaw === true) remoteCleanupState = 'unrecorded';
  if (remoteCleanupState) record.remoteCleanupState = boundString(remoteCleanupState);
  if (unverifiedRaw === true && lockProfile && lockDomain && remoteCleanupState === 'unrecorded') {
    record.remoteUnverifiedTerminal = true;
  }
  const error = safeError(own(item, 'error'));
  if (error) record.error = error;
  return Object.keys(record).length > 0 ? record : null;
}

// Project a wire remaining array (or an already-projected one) into at
// most MAX_REMAINING_ITEMS usable records with only allowlisted,
// safely-valued fields: id, pid, attached, cause, lockDomain,
// lockProfile, remoteCleanupState, remoteUnverifiedTerminal, error.
// Non-array input projects to [].
function projectRemainingItems(items) {
  if (!Array.isArray(items)) return [];
  const projected = [];
  for (const item of items) {
    const record = projectRemainingItem(item);
    if (record !== null) {
      projected.push(record);
      if (projected.length >= MAX_REMAINING_ITEMS) break;
    }
  }
  return projected;
}

// ---- outcome reading (shared by both sinks) --------------------------------

function outcomeField(outcome, key) {
  if (!outcome || typeof outcome !== 'object') return undefined;
  return own(outcome, key);
}

// The original wire count: the outcome's remaining when it is a
// positive safe integer, else the raw remainingItems length.
function outcomeTotal(outcome) {
  const remaining = outcomeField(outcome, 'remaining');
  if (Number.isSafeInteger(remaining) && remaining > 0) return remaining;
  const items = outcomeField(outcome, 'remainingItems');
  return Array.isArray(items) ? items.length : 0;
}

function outcomeItems(outcome) {
  const items = outcomeField(outcome, 'remainingItems');
  return projectRemainingItems(Array.isArray(items) ? items : []);
}

function outcomeFailureCategory(outcome) {
  const category = outcomeField(outcome, 'failureCategory');
  return isFailureCategory(category) ? category : null;
}

// ---- sinks -----------------------------------------------------------------

// One dialog line for a projected record: id, pid, cause and error when
// present. Returns '' when the record carries none of those (for
// example only attached or lockDomain), so it shows no line.
function dialogLine(record) {
  const parts = [];
  if (record.id) parts.push(`id=${record.id}`);
  if (record.pid !== undefined) parts.push(`pid=${record.pid}`);
  if (record.cause) parts.push(`cause=${record.cause}`);
  if (record.error) parts.push(`error=${record.error}`);
  if (parts.length === 0) return '';
  const line = escapeControls(parts.join(' '));
  const chars = Array.from(line);
  return chars.length <= MAX_DIALOG_LINE ? line : chars.slice(0, MAX_DIALOG_LINE - 1).join('') + '…';
}

// Bounded dialog detail for a full-stop outcome: at most
// MAX_DIALOG_LINES item lines of at most MAX_DIALOG_LINE characters
// each (an over-long line ends with an explicit truncation marker),
// plus a '+N more — see shell.log' line when the original wire count
// exceeds the lines shown. Returns '' when there are no usable details
// (the count-only fallback: the caller still shows the count itself).
// Items are reprojected here, so raw or tampered outcome fields never
// reach the dialog.
function remainingDetails(outcome) {
  const total = outcomeTotal(outcome);
  const lines = [];
  for (const record of outcomeItems(outcome)) {
    const line = dialogLine(record);
    if (line) {
      lines.push(line);
      if (lines.length >= MAX_DIALOG_LINES) break;
    }
  }
  if (lines.length === 0) return '';
  const shown = Math.min(lines.length, total);
  if (total > shown) lines.push(`+${total - shown} more — see shell.log`);
  return lines.join('\n');
}

// Log one projected record per remaining item (at most
// MAX_REMAINING_ITEMS), then a summary line with total/logged/omitted
// LAST, so the counts survive log rotation. With no usable items but a
// positive count this emits only the summary (count-only fallback).
// An outcome carrying only a safe failureCategory emits one line
// naming just that category. Nothing raw from the outcome — no
// outcome dump, no Error text — is ever passed to the sink, and a
// throwing sink never escapes this helper.
function logFullStopOutcome(log, outcome) {
  if (typeof log !== 'function') return;
  const emit = line => {
    try { log(line); } catch {}
  };
  const total = outcomeTotal(outcome);
  const category = outcomeFailureCategory(outcome);
  if (total === 0) {
    if (category !== null) emit(`full-stop unknown (failureCategory=${category})`);
    return;
  }
  const items = outcomeItems(outcome);
  const logged = Math.min(items.length, MAX_REMAINING_ITEMS);
  for (let i = 0; i < logged; i++) {
    emit(`full-stop remaining ${JSON.stringify(items[i])}`);
  }
  const suffix = category !== null ? ` failureCategory=${category}` : '';
  emit(`full-stop incomplete: ${total} remain (total=${total} logged=${logged} omitted=${total - logged})${suffix}`);
}

module.exports = {
  FAILURE_CATEGORIES, isFailureCategory,
  MAX_REMAINING_ITEMS, MAX_DIAGNOSTIC_STRING, MAX_DIALOG_LINES, MAX_DIALOG_LINE, ERROR_REDACTED,
  isValidProfileName, parseRemoteContainmentError,
  projectRemainingItems, remainingDetails, logFullStopOutcome,
};
