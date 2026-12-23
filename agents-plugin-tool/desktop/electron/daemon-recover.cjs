'use strict';
// daemon-recover runner: the single Desktop seam to the vetted Go helper
// (`ws-mcp daemon-recover --action=<inspect|cutover|full-quit|uninstall|locked-install>`,
// cmd/ws-mcp/daemon_recover.go). The helper owns every process decision:
// inspect is read-only admission evidence, cutover re-proves a dynamic
// minor crossing under launcher-start.lock immediately before its bounded
// ForceStop, and full-quit/uninstall/locked-install are explicit
// user-confirmed actions. This module only launches the vetted bundled or
// candidate binary with a bounded timeout, closed-set sanitizes its one
// JSON stdout line, and logs fixed tokens (never paths, tokens or stderr).
const childProcess = require('node:child_process');
const path = require('node:path');

const ACTIONS = Object.freeze(['inspect', 'cutover', 'full-quit', 'uninstall', 'locked-install']);
const ACTION_SET = new Set(ACTIONS);

// Go CutoverSubReason values (internal/wsdashboard/cutover_diagnostics.go)
// plus this runner's own closed local failures. Anything outside the set
// is dropped, never logged or shown raw.
const SUB_REASONS = new Set([
  'floor_unknown', 'below_floor', 'termination_failed', 'not_crossing',
  'intent_corrupt', 'stage_failed', 'survivors_present', 'census_incomplete',
  'holders_active', 'records_unresolved', 'floor_recovery_required',
  'invalid_action', 'state_dir_unavailable', 'lock_unavailable',
  'binary_unavailable', 'helper_failed', 'helper_timeout',
]);

const INSPECT_TIMEOUT_MS = 15 * 1000;
// The Go helper bounds ForceStop (45s) plus its lock wait; the JS bound
// only backstops a wedged helper spawn and always kills it on expiry.
const ACTION_TIMEOUT_MS = 75 * 1000;
const MAX_TIMEOUT_MS = 120 * 1000;
const MAX_STDOUT_BYTES = 64 * 1024;
const MAX_SURVIVORS = 20;

const expectedBinaryName = platform => (platform === 'win32' ? 'ws-mcp.exe' : 'ws-mcp');

// Basename across both separator styles, on every host platform: a
// Windows survivor image (`C:\\…\\ws-mcp.exe`) must sanitize to
// `ws-mcp.exe` even when this code runs on POSIX (and vice versa).
function crossPlatformBasename(value) {
  if (typeof value !== 'string' || !value) return '';
  const parts = value.split(/[\\/]+/).filter(Boolean);
  return parts.length ? parts[parts.length - 1] : '';
}

function sanitizeSubReason(value) {
  return typeof value === 'string' && SUB_REASONS.has(value) ? value : undefined;
}

function sanitizeFloor(value) {
  return typeof value === 'string' && /^\d{1,4}\.\d{1,4}$/.test(value) ? value : undefined;
}

function sanitizeSurvivors(value) {
  if (!Array.isArray(value)) return undefined;
  const out = [];
  for (const row of value.slice(0, MAX_SURVIVORS)) {
    if (!row || typeof row !== 'object') continue;
    const pid = row.pid;
    const image = typeof row.image === 'string' ? crossPlatformBasename(row.image) : '';
    if (!Number.isSafeInteger(pid) || pid <= 0 || pid > 0xffffffff) continue;
    if (!/^[A-Za-z0-9._-]{1,64}$/.test(image)) continue;
    out.push({ pid, image });
  }
  return out.length ? out : undefined;
}

function sanitizeQuarantinePath(value) {
  if (typeof value !== 'string' || !value || value.length > 1024) return undefined;
  if (/[\0-\x1f\x7f]/.test(value) || value.trim() !== value) return undefined;
  return value;
}

// The closed diagnostic subset carried through starter results, connect
// results/errors and this runner's results. Unknown/hostile fields drop.
function sanitizeDiagnostics(source) {
  const out = {};
  if (!source || typeof source !== 'object') return out;
  const subReason = sanitizeSubReason(source.sub_reason);
  if (subReason) out.sub_reason = subReason;
  const survivors = sanitizeSurvivors(source.survivors);
  if (survivors) out.survivors = survivors;
  const quarantinePath = sanitizeQuarantinePath(source.quarantine_path);
  if (quarantinePath) out.quarantine_path = quarantinePath;
  const floor = sanitizeFloor(source.floor);
  if (floor) out.floor = floor;
  return out;
}

function sanitizeResult(value) {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return { ok: false, crossing: false, sub_reason: 'helper_failed' };
  }
  const out = {
    ok: value.ok === true,
    crossing: value.crossing === true,
  };
  Object.assign(out, sanitizeDiagnostics(value));
  return out;
}

function candidateVersionText(candidate) {
  if (!candidate) return null;
  if (typeof candidate === 'string') return candidate;
  if (candidate.versionText) return candidate.versionText;
  if (candidate.metadata?.version) return candidate.metadata.version;
  if (Array.isArray(candidate.version)) return candidate.version.join('.');
  return typeof candidate.version === 'string' ? candidate.version : null;
}

// Resolve the only binaries this runner may execute: a vetted candidate
// (basename-scoped, carrying its recorded digest and declared version) or
// the bundled package binary under resources/daemon. Anything else is
// refused before spawn; stage/publish validation happened upstream.
// `candidateBinary` is accepted for call-shape compatibility but NEVER
// honored on its own: an arbitrary path string is not vetting evidence,
// and pairing it with a vetted candidate's digest would execute bytes
// the digest never named. The vetted candidate's own binary path (for a
// staged runtime) or the bundled binary (resources/daemon) always wins.
function resolveDaemonRecoverBinary({ candidate = null, candidateBinary = null,
  resourcesDir = null, development = null, platform = process.platform } = {}) {
  void candidateBinary;
  const expected = expectedBinaryName(platform);
  const vetted = candidate && typeof candidate === 'object' && !Array.isArray(candidate);
  const bin = vetted ? candidate.binary : null;
  if (typeof bin === 'string' && bin && crossPlatformBasename(bin) === expected) {
    if (/^[0-9a-fA-F]{64}$/.test(candidate.binarySha256 || '') && candidateVersionText(candidate)) return bin;
  }
  const root = development || (resourcesDir ? path.join(resourcesDir, 'daemon') : null);
  if (root) return path.join(root, expected);
  return null;
}

// Reuse the starter env scrub (daemon-launch) lazily: daemon-launch loads
// daemon-starter, which loads this module for its sanitizers, so a
// top-level require here would capture partial exports.
function scrubForRecover(env, platform) {
  try {
    const launch = require('./daemon-launch.cjs');
    if (launch && typeof launch.scrubbedEnv === 'function') return launch.scrubbedEnv(env, platform);
  } catch {}
  return { ...env };
}

function boundedTimeout(action, timeoutMs) {
  const fallback = action === 'inspect' ? INSPECT_TIMEOUT_MS : ACTION_TIMEOUT_MS;
  if (!Number.isSafeInteger(timeoutMs) || timeoutMs <= 0) return fallback;
  return Math.min(timeoutMs, MAX_TIMEOUT_MS);
}

function runDaemonRecoverAction({ action, candidate = null, candidateBinary = null,
  resourcesDir = null, development = null, cache = null, env = process.env,
  platform = process.platform, spawnImpl = null, timers = null, log = null, timeoutMs = null } = {}) {
  const say = line => { if (typeof log === 'function') { try { log(line); } catch {} } };
  const fail = subReason => {
    say(`daemon-recover action=${String(action)} ok=false sub_reason=${subReason}`);
    return { ok: false, crossing: false, sub_reason: subReason };
  };
  if (!ACTION_SET.has(action)) return Promise.resolve(fail('invalid_action'));
  const binary = resolveDaemonRecoverBinary({ candidate, candidateBinary, resourcesDir, development, platform });
  if (!binary) return Promise.resolve(fail('binary_unavailable'));
  const clock = timers && typeof timers.setTimeout === 'function' && typeof timers.clearTimeout === 'function'
    ? timers : { setTimeout, clearTimeout };
  const spawnFn = typeof spawnImpl === 'function' ? spawnImpl : childProcess.spawn;
  const childEnv = scrubForRecover(env || {}, platform);
  if (typeof cache === 'string' && cache) childEnv.WS_CACHE_HOME = cache;
  const limit = boundedTimeout(action, timeoutMs);
  return new Promise(resolve => {
    let child;
    try {
      child = spawnFn(binary, ['daemon-recover', `--action=${action}`],
        { env: childEnv, stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true });
    } catch { resolve(fail('binary_unavailable')); return; }
    if (!child || typeof child.on !== 'function') { resolve(fail('helper_failed')); return; }
    let settled = false;
    let stdout = Buffer.alloc(0);
    let overflow = false;
    const finish = result => {
      if (settled) return;
      settled = true;
      clock.clearTimeout(timer);
      say(`daemon-recover action=${action} ok=${result.ok === true} sub_reason=${result.sub_reason || ''}` +
        (result.survivors ? ` survivors=${result.survivors.length}` : '') +
        // Sanitized logging only: presence of a quarantine path, never
        // the path text itself (it can name secret-bearing locations).
        (result.quarantine_path ? ' quarantine=present' : ''));
      resolve(result);
    };
    const timer = clock.setTimeout(() => {
      try { if (typeof child.kill === 'function') child.kill('SIGKILL'); } catch {}
      try { if (typeof child.kill === 'function') child.kill(); } catch {}
      finish({ ok: false, crossing: false, sub_reason: 'helper_timeout' });
    }, limit);
    if (child.stdout && typeof child.stdout.on === 'function') {
      child.stdout.on('data', chunk => {
        const buf = Buffer.from(chunk);
        if (stdout.length + buf.length > MAX_STDOUT_BYTES) { overflow = true; return; }
        stdout = Buffer.concat([stdout, buf]);
      });
    }
    if (child.stderr && typeof child.stderr.on === 'function') {
      // Drained so a chatty helper cannot block on a full pipe; never kept or logged.
      child.stderr.on('data', () => {});
    }
    child.on('error', error => {
      const missing = error && (error.code === 'ENOENT' || error.code === 'ENOTDIR');
      finish({ ok: false, crossing: false, sub_reason: missing ? 'binary_unavailable' : 'helper_failed' });
    });
    child.on('close', code => {
      if (settled) return;
      const lines = overflow ? [] : stdout.toString('utf8').split(/\r?\n/).filter(line => line.trim() !== '');
      if (lines.length !== 1) { finish(fail('helper_failed')); return; }
      let parsed;
      try { parsed = JSON.parse(lines[0]); } catch { finish(fail('helper_failed')); return; }
      const result = sanitizeResult(parsed);
      if (code !== 0) result.ok = false;
      // A zero exit with ok:false stays a failure (floor_unknown and the
      // not-crossing refusals already pair the two consistently).
      finish(result);
    });
  });
}

function createDaemonRecover(options = {}) {
  const run = (action, opts = {}) => runDaemonRecoverAction({
    ...options, ...opts, action,
    spawnImpl: opts.spawnImpl || options.spawn || options.spawnImpl || null,
    env: opts.env || options.env || process.env,
    platform: opts.platform || options.platform || process.platform,
    timers: opts.timers || options.timers || null,
    log: opts.log || options.log || null,
    timeoutMs: opts.timeoutMs ?? options.timeoutMs ?? null,
    resourcesDir: opts.resourcesDir ?? options.resourcesDir ?? null,
    development: opts.development ?? options.development ?? null,
  });
  return {
    run,
    inspect: opts => run('inspect', opts),
    cutover: opts => run('cutover', opts),
    fullQuit: opts => run('full-quit', opts),
    forceQuitAll: async (opts = {}) => {
      const result = await run('full-quit', opts);
      const out = { ok: result.ok === true };
      if (result.sub_reason) out.sub_reason = result.sub_reason;
      if (result.survivors) out.survivors = result.survivors;
      return out;
    },
    resolveBinary: opts => resolveDaemonRecoverBinary({ ...options, ...opts }),
  };
}

module.exports = {
  ACTIONS, SUB_REASONS, INSPECT_TIMEOUT_MS, ACTION_TIMEOUT_MS, MAX_TIMEOUT_MS,
  expectedBinaryName, crossPlatformBasename, sanitizeSubReason, sanitizeFloor, sanitizeSurvivors,
  sanitizeQuarantinePath, sanitizeDiagnostics, sanitizeResult,
  resolveDaemonRecoverBinary, runDaemonRecoverAction, createDaemonRecover,
};
