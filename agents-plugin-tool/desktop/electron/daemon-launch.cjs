'use strict';
// Starters may continue serving after the outcome line.
const path = require('node:path');
const { hashFile, acquirePublisher, selectWindowsBinary } = require('./daemon-publish.cjs');
const starter = require('./daemon-starter.cjs');
const { STDERR_TAIL } = require('./diagnostics.cjs');
const { normalizeCutoverOwnerProof } = require('./remote-lock-rescue.cjs');

// Go budgets (internal/wsdashboard/daemon.go + ensure.go, verified against
// proxy.go's observer context): SuccessorLockWait 180s bounds predecessor
// drain, CutoverPhaseWait 180s bounds the distinct cutover stop/reconcile
// phase, and DefaultStartWait (180s + 15s) bounds ordinary startup after
// handoff. The proxy observer budget is DefaultStartWait +
// 2*(SuccessorLockWait + CutoverPhaseWait + effectiveStartWait) = 1095s
// with the explicit 90s start-wait below (two spawn rounds). Desktop's
// starter timeout covers that worst case plus a 5s outcome/drain grace.
// Cutover progress additionally arms its own 180s phase inside
// daemon-starter.cjs, so stop/reconcile never consumes readiness.
const SUCCESSOR_LOCK_WAIT_MS = 180 * 1000;
const CUTOVER_PHASE_WAIT_MS = 180 * 1000;
const START_WAIT_MS = 90 * 1000;
const DEFAULT_START_WAIT_MS = SUCCESSOR_LOCK_WAIT_MS + 15 * 1000;
const GO_OBSERVER_BUDGET_MS = DEFAULT_START_WAIT_MS +
  2 * (SUCCESSOR_LOCK_WAIT_MS + CUTOVER_PHASE_WAIT_MS + START_WAIT_MS);
const STARTER_TIMEOUT_MS = GO_OBSERVER_BUDGET_MS + 5 * 1000;
const DRAIN_MS = 500;
const BREAKAWAY_SIGNAL = 'WS_DAEMON_BREAKAWAY_DENIED=5';

// Variables of a hosted session that must not leak into the daemon.
const SCRUBBED_ENV = [
  'WS_HOSTED_SESSION', 'WS_HOSTED_SESSION_KEY', 'WS_HOSTED_SESSION_ROW', 'WS_MCP_HARNESS_PID',
  'WS_MCP_PROJECT_ROOT', 'WS_MCP_DASHBOARD_DEV_SOURCE', 'WS_RSRC_DEV_CHECKOUT',
  'WS_DASHBOARD_EXPECTED_HASH', 'WS_MCP_LAUNCHER_START_LOCK_HELD', 'WS_DESKTOP_ELECTRON_BINARY',
  'WS_DASHBOARD_CUTOVER_OWNER',
];

// The consented legacy-rescue dead-owner proof handed to one flagged
// launch. Invalid non-null values fail before any spawn, with fixed text.
// A proof is meaningful only together with --cutover-stop-holders: a
// mismatched pair also fails closed before any spawn, so an unflagged
// launch can never carry the proof env.
function normalizedCutoverOwnerProof(proof) {
  const normalized = normalizeCutoverOwnerProof(proof);
  if (!normalized) throw new Error('Invalid cutover owner proof');
  return normalized;
}

const emptyLaunch = () => ({ spawned: false, started: false, exitCode: null, stderr: Buffer.alloc(0) });

// Only the exact line the starter prints for a denied job breakaway.
function breakawayDenied(stderr) {
  return Buffer.from(stderr || '').toString('latin1').split('\n')
    .some(line => (line.endsWith('\r') ? line.slice(0, -1) : line) === BREAKAWAY_SIGNAL);
}

// Accumulates a stream, keeping only the last STDERR_TAIL bytes.
function tailCollector(limit = STDERR_TAIL) {
  let tail = Buffer.alloc(0);
  return {
    push(chunk) {
      tail = Buffer.concat([tail, Buffer.from(chunk)]);
      if (tail.length > 2 * limit) tail = tail.subarray(tail.length - limit);
    },
    value() { return tail.length > limit ? Buffer.from(tail.subarray(tail.length - limit)) : Buffer.from(tail); },
  };
}

// The per-daemon root of an exec job's Go temp directories.
const JOB_GOTMP_ROOT = /^ws-gotmp-[0-9a-f]{12}$/;

// A GOTMPDIR naming a per-job root or its direct child is removed when that job
// ends: <temp>/ws-gotmp-<12 hex>[/<job>], or the older
// <dir>/exec-exits/gotmp[/<job>]. Mirrors the Go childenv rule.
function isJobGoTmp(value, windows) {
  let text = String(value ?? '');
  if (windows) text = text.toLowerCase().replaceAll('\\', '/');
  const clean = path.posix.normalize(text);
  const isRoot = dir => {
    const name = path.posix.basename(dir);
    return JOB_GOTMP_ROOT.test(name) || (name === 'gotmp' && path.posix.basename(path.posix.dirname(dir)) === 'exec-exits');
  };
  return isRoot(clean) || isRoot(path.posix.dirname(clean));
}

function scrubbedEnv(env, platform) {
  const out = { ...env };
  const windows = platform === 'win32';
  for (const key of Object.keys(out)) {
    const name = windows ? key.toUpperCase() : key;
    if (SCRUBBED_ENV.includes(name) || (name === 'GOTMPDIR' && isJobGoTmp(out[key], windows))) delete out[key];
  }
  return out;
}

// Runs one starter process. `onSpawned` is called once a process exists (the
// stage it runs from must then be kept, even if the start later fails).
function runStarter(options) {
  return starter.runStarter({ timeoutMs: STARTER_TIMEOUT_MS, ...options, emptyLaunch, tailCollector, drainMs: DRAIN_MS });
}

// The full daemon-start invocation for one candidate package.
async function launchCandidate({ candidate, cache, identity = null, replace = false, cutoverStopHolders = false,
  cutoverOwnerProof = null, platform = process.platform, env = process.env,
  spawn, timers, now = Date.now, onSpawned = () => {}, onProgress = null, timeoutMs = STARTER_TIMEOUT_MS, log = () => {} }) {
  const hasOwnerProof = cutoverOwnerProof !== null && cutoverOwnerProof !== undefined;
  if (hasOwnerProof && !cutoverStopHolders) throw new Error('Invalid cutover owner proof');
  const ownerProof = hasOwnerProof ? normalizedCutoverOwnerProof(cutoverOwnerProof) : null;
  const deadline = now() + timeoutMs;
  const childEnv = scrubbedEnv(env, platform);
  if (ownerProof) childEnv.WS_DASHBOARD_CUTOVER_OWNER = JSON.stringify(ownerProof);
  Object.assign(childEnv, {
    WS_CACHE_HOME: cache,
    WS_DESKTOP_ELECTRON_BINARY: process.execPath,
    WS_RSRC_ROOT: path.join(candidate.root, 'rsrc'),
    WS_SKILLS_ROOT: path.join(candidate.root, 'skills'),
    WS_MCP_CONFIG_MANIFESTS: candidate.configManifests.join(';'),
    WS_MCP_RUNTIME_BINARY: candidate.binary,
    WS_MCP_RUNTIME_DIR: candidate.root,
    CLAUDE_PLUGIN_ROOT: candidate.root,
    WS_MCP_DAEMON_JOB_LIFETIME: '0',
    WS_MCP_DAEMON_START_SERVE: '1',
    WS_MCP_DAEMON_START_PROGRESS: '1',
  });
  const args = ['daemon-start', '--desktop-start', '--start-wait', '90s'];
  if (candidate.buildTime > 0) args.push('--build-time', String(candidate.buildTime));
  if (replace && identity !== null && identity !== undefined) args.push('--replace');
  if (cutoverStopHolders) args.push('--cutover-stop-holders');
  if (platform === 'win32') args.push('--require-independent-lifetime');
  const input = JSON.stringify(identity === undefined ? null : identity);
  let spawnedOnce = false;
  const spawned = () => { if (!spawnedOnce) { spawnedOnce = true; onSpawned(); } };
  const run = async (environment) => {
    let releasePublisher = () => {};
    try {
      let binary = candidate.binary;
      let expectedHash;
      if (platform === 'win32') {
        const bin = path.join(cache, 'dashboard', 'bin');
        // Reuse only equal canonical bytes under identity binding. Never
        // publish based on discovery's stale absence/predecessor evidence:
        // a package starter joins launcher-start.lock and lets Go arbitrate
        // before acquiring publisher ownership and publishing a winner.
        releasePublisher = await acquirePublisher(bin, { timers, now, deadline });
        expectedHash = (candidate.binarySha256 || hashFile(candidate.binary)).toLowerCase();
        binary = selectWindowsBinary({ ...candidate, binarySha256: expectedHash }, bin);
        if (binary === candidate.binary) releasePublisher();
      }
      if (now() >= deadline) throw new Error('Daemon starter launch deadline exceeded');
      return await runStarter({ spawn, binary, args, cwd: candidate.root,
        env: { ...environment, ...(expectedHash ? { WS_DASHBOARD_EXPECTED_HASH: expectedHash } : {}) },
        expectedHash, releasePublisher, input, timers, onSpawned: spawned, onProgress, timeoutMs: Math.max(0, deadline - now()) });
    } catch (error) {
      releasePublisher();
      log('Daemon publication failed: ' + error.message);
      return { ...emptyLaunch(), stderr: Buffer.from(error.message) };
    }
  };
  const first = await run(childEnv);
  // A typed cutover refusal is a real Go decision, never a job-lifetime glitch.
  if (platform === 'win32' && !first.started && !first.reason && breakawayDenied(first.stderr)) {
    log(`${BREAKAWAY_SIGNAL}. Retrying within the containing job.`);
    const retry = await run({ ...childEnv, WS_MCP_DAEMON_JOB_LIFETIME: '1' });
    return { ...retry, spawned: first.spawned || retry.spawned };
  }
  return first;
}

module.exports = { STARTER_TIMEOUT_MS, GO_OBSERVER_BUDGET_MS, SUCCESSOR_LOCK_WAIT_MS, CUTOVER_PHASE_WAIT_MS, START_WAIT_MS, DEFAULT_START_WAIT_MS, SCRUBBED_ENV, scrubbedEnv, breakawayDenied, tailCollector, runStarter, launchCandidate, emptyLaunch };
