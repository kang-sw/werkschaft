'use strict';
// Constants, pure OS probe/listener parsers, and closed-set outcome builders
// for cutover-process.cjs (acyclic leaf: no dependency on process tools or the
// direct-stop orchestration facade).
const { isFailureCategory } = require('./full-stop-diagnostics.cjs');

// Real daemon image names. Desktop stages the Go binary as `ws-mcp`
// (`ws-mcp.exe` on Windows; `go build ./cmd/ws-mcp` produces the same
// names on POSIX/Windows), and the published Windows winner runs from
// the canonical `ws-mcp-dashboard.exe` (daemon-publish.cjs
// selectWindowsBinary). The hash equality against the authenticated
// owner proof remains the binding that makes an instance killable;
// this set only names the daemon's own images so a canonical Windows
// winner is not excluded by its basename.
const DAEMON_IMAGE_BASENAMES = new Set([
  'ws-mcp', 'ws-mcp.exe', 'ws-mcp-dashboard', 'ws-mcp-dashboard.exe',
]);
const DEFAULT_EXIT_WAIT_MS = 20 * 1000;
const PROBE_TIMEOUT_MS = 10 * 1000;
// The terminate-mode PowerShell script waits up to this long inside
// WaitForSingleObject on the verified handle. The exec budget for a
// Windows invocation must cover that wait PLUS PowerShell startup,
// Add-Type compilation and the image hash — a flat 10s exec timeout
// would kill the script mid-wait and lose its verdict on a cold host.
const WINDOWS_TERMINATE_WAIT_MS = 10 * 1000;
const WINDOWS_EXEC_TIMEOUT_MS = 20 * 1000;
const WINDOWS_TERMINATE_EXEC_TIMEOUT_MS =
  WINDOWS_EXEC_TIMEOUT_MS + WINDOWS_TERMINATE_WAIT_MS;
const CONTENT_HASH = /^[0-9a-f]{64}$/;
const FAILURE_KINDS = new Set([
  'incomplete', 'unsupported', 'unauthorized', 'already-stopping',
  'unknown', 'error', 'stopped', 'changed', 'not-connected',
]);

const isPid = value => Number.isSafeInteger(value) && value > 1 && value <= 0xffffffff;

function ownValue(object, key) {
  try {
    return object !== null && (typeof object === 'object' || typeof object === 'function') &&
      Object.prototype.hasOwnProperty.call(object, key) ? object[key] : undefined;
  } catch { return undefined; }
}

function imageBasename(imagePath) {
  if (typeof imagePath !== 'string' || !imagePath) return '';
  const parts = imagePath.split(/[\\/]+/).filter(Boolean);
  return (parts[parts.length - 1] || '').toLowerCase();
}

// One verified process-instance snapshot: { pid, startToken, imagePath,
// imageHash }. The image must be the daemon binary itself (role binding
// by image name; the hash bind to the authenticated owner proof happens
// in snapshotMatches/the caller). Anything unprovable normalizes to null.
function normalizeSnapshot(raw) {
  try {
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
    const pid = ownValue(raw, 'pid');
    const startToken = ownValue(raw, 'startToken');
    const imagePath = ownValue(raw, 'imagePath');
    const imageHash = ownValue(raw, 'imageHash');
    if (!isPid(pid)) return null;
    if (typeof startToken !== 'string' || !startToken || startToken.length > 256) return null;
    if (typeof imagePath !== 'string' || !imagePath || imagePath.length > 4096) return null;
    if (!DAEMON_IMAGE_BASENAMES.has(imageBasename(imagePath))) return null;
    if (typeof imageHash !== 'string' || !CONTENT_HASH.test(imageHash)) return null;
    return Object.freeze({ pid, startToken, imagePath, imageHash });
  } catch { return null; }
}

// The exact-instance check a termination requires: same pid, same OS
// start token (a reused pid for a new process fails here), same image
// path, and the same image hash.
function snapshotMatches(captured, current) {
  const a = normalizeSnapshot(captured);
  const b = normalizeSnapshot(current);
  return !!a && !!b && a.pid === b.pid && a.startToken === b.startToken &&
    a.imagePath === b.imagePath && a.imageHash === b.imageHash;
}

// `ps -o lstart=` for one pid prints exactly one line (the opaque start
// token; its locale rendering is never parsed, only compared).
function parsePsStartToken(stdout) {
  if (typeof stdout !== 'string') return null;
  const line = stdout.split(/\r?\n/).map(text => text.trim()).find(Boolean);
  return line || null;
}

// `lsof -p <pid> -a -d txt -Fn` prints one n<path> line per mapped file;
// the daemon's executable is the mapped file named like the daemon binary.
function parseLsofTxt(stdout) {
  if (typeof stdout !== 'string') return null;
  for (const line of stdout.split(/\r?\n/)) {
    if (!line.startsWith('n')) continue;
    const candidate = line.slice(1);
    if (DAEMON_IMAGE_BASENAMES.has(imageBasename(candidate))) return candidate;
  }
  return null;
}

// The Windows probe/terminate script prints one JSON line (see
// WINDOWS_SCRIPT): shape-checked here, never executed as code.
function parseWindowsProbeJson(stdout) {
  if (typeof stdout !== 'string') return null;
  const lines = stdout.split(/\r?\n/).map(text => text.trim()).filter(Boolean);
  if (!lines.length) return null;
  let value;
  try { value = JSON.parse(lines[lines.length - 1]); } catch { return null; }
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  return value;
}

// Trimmed non-empty lines of numbers (a pid per line) -> distinct
// values in first-seen order; null when any line is not a safe pid
// (unprovable output is ambiguous, never first-row-wins).
function parseWindowsListenerPids(stdout) {
  if (typeof stdout !== 'string') return null;
  const pids = [];
  for (const line of stdout.split(/\r?\n/)) {
    const text = line.trim();
    if (!text) continue;
    const value = Number(text);
    if (!Number.isSafeInteger(value) || value <= 0) return null;
    if (!pids.includes(value)) pids.push(value);
  }
  return pids;
}

// Single-owner projection: exactly one distinct owning pid across ALL
// listeners on the port (the same pid on several sockets is still
// unambiguous); zero or several distinct owners prove nothing.
function soleListenerPid(pids) {
  return Array.isArray(pids) && pids.length === 1 ? pids[0] : null;
}

// Scan helper for lsof: collects every distinct pid owning a listener
// on exactly the expected port. `ambiguous` marks a matching listener
// whose owning pid could not be read (fail closed, no fallback).
function scanLsofListenerPids(stdout, expectedPort) {
  const pids = [];
  let matched = false;
  let ambiguous = false;
  let pid = null;
  // Positive-enumeration evidence for the vacant-port verdict: a
  // listener name carrying any port was actually seen, and no
  // listener name was malformed. An empty or malformed scan proves
  // nothing (it is indistinguishable from a failed enumeration).
  let sawPortListener = false;
  let malformedName = false;
  for (const line of stdout.split(/\r?\n/)) {
    if (line.startsWith('p')) {
      const value = Number(line.slice(1));
      pid = Number.isSafeInteger(value) && value > 0 ? value : null;
    } else if (line.startsWith('n')) {
      const name = line.slice(1).trim();
      const match = /:(\d+)(?:\s|\(|$)/.exec(name) || /:(\d+)$/.exec(name);
      if (!match) { if (name) malformedName = true; continue; }
      sawPortListener = true;
      if (Number(match[1]) === expectedPort) {
        matched = true;
        if (pid === null) ambiguous = true;
        else if (!pids.includes(pid)) pids.push(pid);
      }
    }
  }
  return { matched, ambiguous, pids, sawPortListener, malformedName };
}

// `lsof -nP -iTCP -sTCP:LISTEN -F pn` prints p<pid> / n<addr:port>
// pairs. The listener pid for exactly the expected port is the OS
// ownership proof /health alone cannot give (health is
// unauthenticated): a health answer naming a pid that does not own
// the recorded listening socket is never a killable proof. Only a
// single distinct owning pid across all matching listeners counts —
// never the first matching row.
function parseLsofListenerPid(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !Number.isInteger(expectedPort)) return null;
  const scan = scanLsofListenerPids(stdout, expectedPort);
  return !scan.ambiguous ? soleListenerPid(scan.pids) : null;
}

function parseLsofListenerPids(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !Number.isInteger(expectedPort)) return null;
  const scan = scanLsofListenerPids(stdout, expectedPort);
  return scan.ambiguous ? null : scan.pids;
}

// Scan helper for `ss -tlnp`: collects every distinct pid= on lines
// listening on exactly the expected port. A matching line without a
// readable pid is ambiguous (unprovable), never skipped.
function scanSsListenerPids(stdout, expectedPort) {
  const pids = [];
  let matched = false;
  let ambiguous = false;
  const portPattern = new RegExp(`:${expectedPort}(?:\\s|$)`);
  for (const line of stdout.split(/\r?\n/)) {
    if (!portPattern.test(line)) continue;
    matched = true;
    const matches = [...line.matchAll(/pid=(\d+)/g)];
    if (!matches.length) { ambiguous = true; continue; }
    for (const match of matches) {
      const pid = Number(match[1]);
      if (!Number.isSafeInteger(pid) || pid <= 0) ambiguous = true;
      else if (!pids.includes(pid)) pids.push(pid);
    }
  }
  return { matched, ambiguous, pids };
}

// Linux fallback: `ss -tlnp` prints the owning pid as pid=<n> on the
// listening line for the port. Same single-owner rule as lsof:
// several distinct owners (or an unreadable one) prove nothing.
function parseSsListenerPid(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !Number.isInteger(expectedPort)) return null;
  const scan = scanSsListenerPids(stdout, expectedPort);
  return !scan.ambiguous ? soleListenerPid(scan.pids) : null;
}

function parseSsListenerPids(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !Number.isInteger(expectedPort)) return null;
  const scan = scanSsListenerPids(stdout, expectedPort);
  return scan.ambiguous ? null : scan.pids;
}

const isPort = value => Number.isInteger(value) && value >= 1 && value <= 65535;

// Closed-set listener verdicts. 'owner' (exactly one distinct owning
// pid across every listener on the port) and 'vacant' (a successful
// full enumeration saw listeners but none on the port) are the only
// positive answers; everything else — probe failure, malformed or
// empty output, an unreadable owning pid, or several distinct
// owners — is 'unknown' and proves nothing. In particular 'vacant'
// is never derived from a null/error result: the enumerating command
// must have succeeded and produced a well-formed scan (see the
// per-format parsers below, including the Windows scan sentinel).
const LISTENER_UNKNOWN = Object.freeze({ state: 'unknown' });
const LISTENER_VACANT = Object.freeze({ state: 'vacant' });

function listenerOwner(pid) {
  return Number.isSafeInteger(pid) && pid > 0
    ? Object.freeze({ state: 'owner', pid }) : LISTENER_UNKNOWN;
}

// Shape-check a listenerStatus answer from any tools seam; anything
// outside the closed set normalizes to unknown (fail closed).
function normalizeListenerStatus(raw) {
  try {
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return LISTENER_UNKNOWN;
    if (ownValue(raw, 'state') === 'vacant') return LISTENER_VACANT;
    if (ownValue(raw, 'state') === 'owner') return listenerOwner(ownValue(raw, 'pid'));
    return LISTENER_UNKNOWN;
  } catch { return LISTENER_UNKNOWN; }
}

function lsofListenerStatusFromScan(scan) {
  if (scan.ambiguous || scan.pids.length > 1) return LISTENER_UNKNOWN;
  if (scan.pids.length === 1) return listenerOwner(scan.pids[0]);
  if (scan.matched || scan.malformedName || !scan.sawPortListener) return LISTENER_UNKNOWN;
  return LISTENER_VACANT;
}

function parseLsofListenerStatus(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !isPort(expectedPort)) return LISTENER_UNKNOWN;
  return lsofListenerStatusFromScan(scanLsofListenerPids(stdout, expectedPort));
}

function parseSsListenerStatus(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !isPort(expectedPort)) return LISTENER_UNKNOWN;
  const lines = stdout.split(/\r?\n/).map(text => text.trim()).filter(Boolean);
  // ss prints a header row on success; without it the output is
  // empty/malformed evidence, never an enumeration proof.
  if (!lines.length || !(lines[0].startsWith('State') || lines[0].includes('Address:Port'))) {
    return LISTENER_UNKNOWN;
  }
  const scan = scanSsListenerPids(stdout, expectedPort);
  if (scan.ambiguous || scan.pids.length > 1) return LISTENER_UNKNOWN;
  if (scan.pids.length === 1) return listenerOwner(scan.pids[0]);
  return scan.matched ? LISTENER_UNKNOWN : LISTENER_VACANT;
}

// Windows full-enumeration rows: one '<LocalPort> <OwningProcess>'
// line per listening socket, preceded by the WS_LISTEN_SCAN_OK
// sentinel the script emits only after Get-NetTCPConnection itself
// succeeded. No sentinel, a duplicate sentinel, or any malformed
// row is unprovable (null) — never an empty-scan vacant verdict.
const WINDOWS_LISTENER_SCAN_OK = 'WS_LISTEN_SCAN_OK';
const LISTENER_SCAN_MAX_BUFFER_BYTES = 1024 * 1024;

function parseWindowsListenerRows(stdout) {
  if (typeof stdout !== 'string') return null;
  const rows = [];
  let scanOk = false;
  for (const line of stdout.split(/\r?\n/)) {
    const text = line.trim();
    if (!text) continue;
    if (text === WINDOWS_LISTENER_SCAN_OK) {
      if (scanOk) return null;
      scanOk = true;
      continue;
    }
    const parts = text.split(/\s+/);
    if (parts.length !== 2) return null;
    const port = Number(parts[0]);
    const pid = Number(parts[1]);
    if (!isPort(port) || !Number.isSafeInteger(pid) || pid <= 0) return null;
    rows.push({ port, pid });
  }
  return scanOk ? rows : null;
}

function parseWindowsListenerStatus(stdout, expectedPort) {
  if (typeof stdout !== 'string' || !isPort(expectedPort)) return LISTENER_UNKNOWN;
  // Per-row verdict: a malformed row for ANOTHER port cannot poison
  // a sole well-formed owner for this port, but it does poison a
  // vacant verdict (the scan as a whole must be well-formed to
  // prove absence). A malformed row FOR this port always refuses.
  let scanOk = false;
  let malformed = false;
  const pids = [];
  for (const line of stdout.split(/\r?\n/)) {
    const text = line.trim();
    if (!text) continue;
    if (text === WINDOWS_LISTENER_SCAN_OK) {
      if (scanOk) return LISTENER_UNKNOWN;
      scanOk = true;
      continue;
    }
    const parts = text.split(/\s+/);
    const port = parts.length === 2 ? Number(parts[0]) : NaN;
    const pid = parts.length === 2 ? Number(parts[1]) : NaN;
    if (!Number.isSafeInteger(pid) || pid <= 0) {
      if (port === expectedPort) return LISTENER_UNKNOWN;
      malformed = true;
      continue;
    }
    if (!isPort(port)) { malformed = true; continue; }
    if (port === expectedPort && !pids.includes(pid)) pids.push(pid);
  }
  if (!scanOk || pids.length > 1) return LISTENER_UNKNOWN;
  if (pids.length === 1) return listenerOwner(pids[0]);
  return malformed ? LISTENER_UNKNOWN : LISTENER_VACANT;
}

function safeKind(value) {
  return typeof value === 'string' && FAILURE_KINDS.has(value) ? value : 'unknown';
}

function safeCategoryOf(error) {
  try {
    const category = error && (typeof error === 'object' || typeof error === 'function')
      ? error.failureCategory : undefined;
    return isFailureCategory(category) ? category : null;
  } catch { return null; }
}

function failureOutcome(kind, base = {}) {
  const outcome = { kind: safeKind(kind), exited: false, successor: null };
  const category = safeCategoryOf(base);
  if (category) outcome.failureCategory = category;
  if (outcome.kind === 'incomplete') {
    const remaining = ownValue(base, 'remaining');
    if (Number.isSafeInteger(remaining) && remaining >= 0) outcome.remaining = remaining;
    const items = ownValue(base, 'remainingItems');
    if (Array.isArray(items)) outcome.remainingItems = items;
  }
  return outcome;
}

function stoppedOutcome(proof) {
  const outcome = { kind: 'stopped', exited: true, successor: null, message: null };
  if (proof) outcome.cutoverOwnerProof = { ...proof };
  return outcome;
}

module.exports = {
  DAEMON_IMAGE_BASENAMES, DEFAULT_EXIT_WAIT_MS, PROBE_TIMEOUT_MS,
  WINDOWS_TERMINATE_WAIT_MS, WINDOWS_EXEC_TIMEOUT_MS, WINDOWS_TERMINATE_EXEC_TIMEOUT_MS,
  WINDOWS_LISTENER_SCAN_OK, LISTENER_SCAN_MAX_BUFFER_BYTES,
  LISTENER_UNKNOWN, LISTENER_VACANT,
  isPid, isPort, ownValue, listenerOwner,
  normalizeSnapshot, snapshotMatches,
  parsePsStartToken, parseLsofTxt, parseWindowsProbeJson, parseWindowsListenerPids,
  scanLsofListenerPids, parseLsofListenerPid, parseLsofListenerPids,
  parseSsListenerPid, parseSsListenerPids,
  lsofListenerStatusFromScan, parseLsofListenerStatus, parseSsListenerStatus,
  parseWindowsListenerRows, parseWindowsListenerStatus, normalizeListenerStatus,
  safeKind, safeCategoryOf, failureOutcome, stoppedOutcome,
};
