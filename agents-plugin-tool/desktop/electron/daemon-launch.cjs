'use strict';
// daemon.rs launch_candidate / run_starter: one `ws-mcp daemon-start` run.
// The starter reads the predecessor identity (JSON, `null` for a plain start)
// on stdin, starts or hands off the singleton daemon, and exits. Its stderr is
// kept (bounded tail) for the recovery diagnostics; the daemon itself never
// inherits the pipe. Timers are injected; nothing here sleeps.
const path = require('node:path');
const { STDERR_TAIL } = require('./diagnostics.cjs');

// Go may wait DefaultStartWait + 2*(SuccessorLockWait + startWait) (735s with the explicit 90s startWait below); allow diagnostics to exit.
const STARTER_TIMEOUT_MS = 740 * 1000;
const DRAIN_MS = 500;
const BREAKAWAY_SIGNAL = 'WS_DAEMON_BREAKAWAY_DENIED=5';

// Variables of a hosted session that must not leak into the daemon.
const SCRUBBED_ENV = [
  'WS_HOSTED_SESSION', 'WS_HOSTED_SESSION_KEY', 'WS_HOSTED_SESSION_ROW', 'WS_MCP_HARNESS_PID',
  'WS_MCP_PROJECT_ROOT', 'WS_MCP_DASHBOARD_DEV_SOURCE', 'WS_RSRC_DEV_CHECKOUT',
];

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

function scrubbedEnv(env, platform) {
  const out = { ...env };
  for (const key of Object.keys(out)) {
    const name = platform === 'win32' ? key.toUpperCase() : key;
    if (SCRUBBED_ENV.includes(name)) delete out[key];
  }
  return out;
}

// Runs one starter process. `onSpawned` is called once a process exists (the
// stage it runs from must then be kept, even if the start later fails).
function runStarter({ spawn, binary, args, cwd, env, input, timers, now = Date.now, onSpawned = () => {}, timeoutMs = STARTER_TIMEOUT_MS }) {
  return new Promise((resolve) => {
    let child;
    try {
      child = spawn(binary, args, { cwd, env, stdio: ['pipe', 'ignore', 'pipe'], windowsHide: true });
    } catch { resolve(emptyLaunch()); return; }
    if (!child || child.pid === undefined || child.pid === null) {
      if (child && typeof child.once === 'function') child.once('error', () => {});
      resolve(emptyLaunch());
      return;
    }
    onSpawned();
    const stderr = tailCollector();
    let stderrDone = false, onStderrDone = null;
    const finishStderr = () => { if (stderrDone) return; stderrDone = true; if (onStderrDone) onStderrDone(); };
    if (child.stderr) {
      child.stderr.on('data', chunk => stderr.push(chunk));
      child.stderr.once('end', finishStderr);
      child.stderr.once('close', finishStderr);
      child.stderr.once('error', finishStderr);
    } else finishStderr();
    child.on('error', () => {});

    let wrote = true, killed = false, exited = false, timer = null;
    const arm = (ms) => {
      if (timer !== null) timers.clearTimeout(timer);
      timer = timers.setTimeout(() => {
        timer = null;
        if (exited) return;
        killed = true;
        try { child.kill(); } catch {}
      }, Math.max(0, ms));
    };
    arm(timeoutMs);
    if (child.stdin) {
      child.stdin.on('error', () => {
        if (!wrote) return;
        wrote = false;
        // A failed identity write (an immediate crash): poll only briefly.
        if (!exited) arm(Math.min(timeoutMs, DRAIN_MS));
      });
      try { child.stdin.end(input); } catch { wrote = false; }
    } else wrote = false;

    child.once('exit', (code) => {
      exited = true;
      if (timer !== null) { timers.clearTimeout(timer); timer = null; }
      const done = () => resolve({
        spawned: true,
        started: !killed && wrote && code === 0,
        exitCode: typeof code === 'number' ? code : null,
        stderr: stderr.value(),
      });
      if (stderrDone) { done(); return; }
      const drain = timers.setTimeout(() => { onStderrDone = null; done(); }, DRAIN_MS);
      onStderrDone = () => { timers.clearTimeout(drain); done(); };
    });
  });
}

// The full daemon-start invocation for one candidate package.
async function launchCandidate({ candidate, cache, identity = null, replace = false, platform = process.platform, env = process.env,
  spawn, timers, now = Date.now, onSpawned = () => {}, timeoutMs = STARTER_TIMEOUT_MS, log = () => {} }) {
  const childEnv = scrubbedEnv(env, platform);
  Object.assign(childEnv, {
    WS_CACHE_HOME: cache,
    WS_RSRC_ROOT: path.join(candidate.root, 'rsrc'),
    WS_SKILLS_ROOT: path.join(candidate.root, 'skills'),
    WS_MCP_CONFIG_MANIFESTS: candidate.configManifests.join(';'),
    WS_MCP_RUNTIME_BINARY: candidate.binary,
    WS_MCP_RUNTIME_DIR: candidate.root,
    CLAUDE_PLUGIN_ROOT: candidate.root,
    WS_MCP_DAEMON_JOB_LIFETIME: '0',
  });
  const args = ['daemon-start', '--desktop-start', '--start-wait', '90s'];
  if (candidate.buildTime > 0) args.push('--build-time', String(candidate.buildTime));
  if (replace && identity !== null && identity !== undefined) args.push('--replace');
  if (platform === 'win32') args.push('--require-independent-lifetime');
  const input = JSON.stringify(identity === undefined ? null : identity);
  let spawnedOnce = false;
  const spawned = () => { if (!spawnedOnce) { spawnedOnce = true; onSpawned(); } };
  const run = (environment) => runStarter({ spawn, binary: candidate.binary, args, cwd: candidate.root, env: environment,
    input, timers, now, onSpawned: spawned, timeoutMs });
  const first = await run(childEnv);
  if (platform === 'win32' && !first.started && breakawayDenied(first.stderr)) {
    log(`${BREAKAWAY_SIGNAL}. Retrying within the containing job.`);
    const retry = await run({ ...childEnv, WS_MCP_DAEMON_JOB_LIFETIME: '1' });
    return { ...retry, spawned: first.spawned || retry.spawned };
  }
  return first;
}

module.exports = { STARTER_TIMEOUT_MS, SCRUBBED_ENV, breakawayDenied, tailCollector, runStarter, launchCandidate, emptyLaunch };
