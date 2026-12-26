'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const childProcess = require('node:child_process');
const path = require('node:path');
const launch = require('../electron/daemon-launch.cjs');
const { autoClock, fakeChild, manualClock } = require('./runtime-harness.cjs');

const realTimers = { setTimeout, clearTimeout };

// Real child processes (the node binary) and real timers: stdin, stderr and
// exit handling as the native starter would see them.
test('runStarter writes the identity to stdin and keeps the stderr tail', async () => {
  let spawned = 0;
  const result = await launch.runStarter({
    spawn: childProcess.spawn, binary: process.execPath, cwd: process.cwd(), env: process.env, timers: realTimers,
    args: ['-e', 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{process.stderr.write("got:"+s);process.exit(0)})'],
    input: JSON.stringify({ pid: 1 }), onSpawned: () => { spawned++; },
  });
  assert.equal(spawned, 1);
  assert.deepEqual({ ...result, stderr: result.stderr.toString() }, { spawned: true, started: true, exitCode: 0, stderr: 'got:{"pid":1}' });
});

test('runStarter reports a failing starter as spawned but not started', async () => {
  const result = await launch.runStarter({
    spawn: childProcess.spawn, binary: process.execPath, cwd: process.cwd(), env: process.env, timers: realTimers,
    args: ['-e', 'process.stderr.write("x".repeat(40000)+"END");process.exit(3)'], input: 'null',
  });
  assert.equal(result.spawned, true);
  assert.equal(result.started, false);
  assert.equal(result.exitCode, 3);
  assert.equal(result.stderr.length, 16 * 1024);
  assert.ok(result.stderr.toString().endsWith('END'));
});

test('runStarter kills a starter that outlives its timeout', async () => {
  const result = await launch.runStarter({
    spawn: childProcess.spawn, binary: process.execPath, cwd: process.cwd(), env: process.env, timers: realTimers,
    args: ['-e', 'setInterval(()=>{},1000)'], input: 'null', timeoutMs: 150,
  });
  assert.equal(result.spawned, true);
  assert.equal(result.started, false);
  assert.equal(result.exitCode, null);
});

test('runStarter: a refused spawn is an empty launch', async () => {
  const clock = autoClock();
  let spawned = false;
  const thrown = await launch.runStarter({ spawn: () => { throw new Error('EACCES'); }, binary: 'x', args: [], timers: clock.timers, onSpawned: () => { spawned = true; } });
  assert.deepEqual(thrown, launch.emptyLaunch());
  const missing = await launch.runStarter({ spawn: childProcess.spawn, binary: '/nonexistent/ws-mcp', args: [], cwd: process.cwd(), env: {}, timers: clock.timers, onSpawned: () => { spawned = true; } });
  assert.equal(missing.spawned, false);
  assert.equal(spawned, false);
});

function recorder(behaviours) {
  const calls = [];
  const spawn = (binary, args, options) => {
    const behave = behaviours[Math.min(calls.length, behaviours.length - 1)];
    calls.push({ binary, args, options });
    return fakeChild(binary, args, options, ctx => { calls[calls.length - 1].input = ctx.input; return behave(ctx); }, 100 + calls.length);
  };
  return { spawn, calls };
}

const candidate = {
  root: '/stage/daemon-AbC123', binary: '/stage/daemon-AbC123/ws-mcp',
  configManifests: ['/stage/daemon-AbC123/config-manifest.json', '/stage/daemon-AbC123/dashboard-config-manifest.json'],
};

test('launchCandidate: the daemon-start command line and environment', async () => {
  const clock = autoClock();
  const { spawn, calls } = recorder([() => ({ code: 0 })]);
  const env = { PATH: '/bin', WS_HOSTED_SESSION: '1', WS_HOSTED_SESSION_KEY: 'k', WS_HOSTED_SESSION_ROW: 'r', WS_MCP_HARNESS_PID: '9',
    WS_MCP_PROJECT_ROOT: '/p', WS_MCP_DASHBOARD_DEV_SOURCE: 'x', WS_RSRC_DEV_CHECKOUT: 'y', WS_DESKTOP_ELECTRON_BINARY: '/stale' };
  let spawnedCount = 0;
  const identity = { pid: 1, port: 2, started_at: 's', token_sha256: 't', version: '0.50.0' };
  const result = await launch.launchCandidate({ candidate, cache: '/cache', identity, replace: true, platform: 'darwin', env, spawn,
    timers: clock.timers, now: clock.now, onSpawned: () => spawnedCount++ });
  assert.equal(result.started, true);
  assert.equal(spawnedCount, 1);
  const call = calls[0];
  assert.equal(call.binary, candidate.binary);
  assert.deepEqual(call.args, ['daemon-start', '--desktop-start', '--start-wait', '90s', '--replace']);
  assert.equal(call.options.cwd, candidate.root);
  assert.equal(call.options.windowsHide, true);
  assert.deepEqual(call.options.stdio, ['pipe', 'pipe', 'pipe']);
  assert.deepEqual(call.options.env, {
    WS_DESKTOP_ELECTRON_BINARY: process.execPath,
    PATH: '/bin', WS_CACHE_HOME: '/cache', WS_RSRC_ROOT: path.join(candidate.root, 'rsrc'), WS_SKILLS_ROOT: path.join(candidate.root, 'skills'),
    WS_MCP_CONFIG_MANIFESTS: candidate.configManifests.join(';'), WS_MCP_RUNTIME_BINARY: candidate.binary,
    WS_MCP_RUNTIME_DIR: candidate.root, CLAUDE_PLUGIN_ROOT: candidate.root, WS_MCP_DAEMON_JOB_LIFETIME: '0', WS_MCP_DAEMON_START_SERVE: '1',
    WS_MCP_DAEMON_START_PROGRESS: '1',
  });
  assert.equal(call.input, JSON.stringify(identity));
});

test('launchCandidate: a plain start sends null and no --replace', async () => {
  const clock = autoClock();
  const { spawn, calls } = recorder([() => ({ code: 0 })]);
  await launch.launchCandidate({ candidate, cache: '/c', identity: null, replace: true, platform: 'darwin', env: {}, spawn, timers: clock.timers });
  assert.deepEqual(calls[0].args, ['daemon-start', '--desktop-start', '--start-wait', '90s']);
  assert.equal(calls[0].input, 'null');
});

test('launchCandidate on Windows: independent lifetime, then the breakaway retry', async t => {
  const fs = require('node:fs');
  const root = require('./runtime-harness.cjs').tmp(t, 'launch-retry-');
  const own = path.join(root, 'own.exe');
  fs.writeFileSync(own, 'test executable');
  const local = { ...candidate, binary: own, root };
  const clock = autoClock();
  const logs = [];
  const { spawn, calls } = recorder([
    () => ({ code: 5, stderr: 'starting\r\nWS_DAEMON_BREAKAWAY_DENIED=5\r\n' }),
    () => ({ code: 0 }),
  ]);
  const env = { Path: 'C:\\bin', ws_hosted_session_key: 'scrubbed case-insensitively', ws_desktop_electron_binary: 'stale.exe' };
  const result = await launch.launchCandidate({ candidate: local, cache: root, platform: 'win32', env, spawn, timers: clock.timers, now: clock.now, log: m => logs.push(m) });
  assert.equal(calls.length, 2);
  assert.equal(calls[0].binary, own, 'a missing canonical uses the package starter');
  assert.equal(calls[1].binary, own);
  assert.equal(fs.existsSync(path.join(root, 'dashboard', 'bin', 'ws-mcp-dashboard.exe')), false);
  assert.deepEqual(calls[0].args.slice(-1), ['--require-independent-lifetime']);
  assert.equal(calls[0].options.env.WS_MCP_DAEMON_JOB_LIFETIME, '0');
  assert.equal(calls[1].options.env.WS_MCP_DAEMON_JOB_LIFETIME, '1');
  assert.equal('ws_hosted_session_key' in calls[0].options.env, false);
  for (const { options } of calls) {
    assert.equal('ws_desktop_electron_binary' in options.env, false);
    assert.equal(options.env.WS_DESKTOP_ELECTRON_BINARY, process.execPath);
  }
  assert.equal(result.started, true);
  assert.equal(result.spawned, true);
  assert.match(logs[0], /WS_DAEMON_BREAKAWAY_DENIED=5/);
});

const HASH = '0123456789ab';

test('scrubbedEnv drops only a job-owned GOTMPDIR', () => {
  const dropped = [
    `/tmp/ws-gotmp-${HASH}`, `/tmp/ws-gotmp-${HASH}/`, `/var/folders/x/T/ws-gotmp-${HASH}/exec_a`,
    '/x/exec-exits/gotmp', '/x/exec-exits/gotmp/exec_a',
    `/tmp//ws-gotmp-${HASH}/./exec_a`, `/tmp/ws-gotmp-${HASH}/a/../exec_a`, '/x/exec-exits/other/../gotmp/exec_a',
  ];
  const kept = [
    '', '/tmp/custom-gotmp', `/tmp/ws-gotmp-${HASH}/exec_a/deeper`, `/tmp/ws-gotmp-${HASH}/..`,
    '/tmp/ws-gotmp-0123456789a', '/tmp/ws-gotmp-0123456789abc', '/tmp/ws-gotmp-0123456789AB',
    `/tmp/my-ws-gotmp-${HASH}`, '/x/exec-exits/gotmp/exec_a/deeper', '/x/my-exec-exits/gotmp',
    '/x/exec-exits-old/gotmp/exec_a', '/x/Exec-Exits/GoTmp/exec_a',
    // A backslash is an ordinary filename character outside Windows.
    `C:\\Temp\\ws-gotmp-${HASH}\\exec_a`,
  ];
  for (const value of dropped) {
    assert.deepEqual(launch.scrubbedEnv({ GOTMPDIR: value, KEEP: '1' }, 'darwin'), { KEEP: '1' }, value);
  }
  for (const value of kept) {
    assert.deepEqual(launch.scrubbedEnv({ GOTMPDIR: value }, 'linux'), { GOTMPDIR: value }, value);
  }
  const lower = { gotmpdir: `/tmp/ws-gotmp-${HASH}` };
  assert.deepEqual(launch.scrubbedEnv(lower, 'linux'), lower, 'keys fold only on Windows');
});

test('scrubbedEnv folds GOTMPDIR keys, case and separators on Windows', () => {
  for (const value of [`C:\\Temp\\WS-GOTMP-0123456789AB\\exec_a`, `C:/Temp/ws-gotmp-${HASH}`, 'C:\\ws\\Exec-Exits\\GoTmp\\exec_b', `C:\\Temp\\.\\ws-gotmp-${HASH}\\`]) {
    assert.deepEqual(launch.scrubbedEnv({ GoTmpDir: value }, 'win32'), {}, value);
  }
  const user = { GOTMPDIR: 'C:\\Users\\u\\gotmp' };
  assert.deepEqual(launch.scrubbedEnv(user, 'win32'), user);
});

test('breakawayDenied matches only the exact line', () => {
  assert.equal(launch.breakawayDenied(Buffer.from('a\nWS_DAEMON_BREAKAWAY_DENIED=5\n')), true);
  assert.equal(launch.breakawayDenied(Buffer.from('WS_DAEMON_BREAKAWAY_DENIED=5\r\n')), true);
  assert.equal(launch.breakawayDenied(Buffer.from('x WS_DAEMON_BREAKAWAY_DENIED=5')), false);
  assert.equal(launch.breakawayDenied(Buffer.from('WS_DAEMON_BREAKAWAY_DENIED=50')), false);
  assert.equal(launch.breakawayDenied(null), false);
});

test('a non-Windows breakaway line is not retried', async () => {
  const clock = autoClock();
  const { spawn, calls } = recorder([() => ({ code: 5, stderr: 'WS_DAEMON_BREAKAWAY_DENIED=5\n' })]);
  const result = await launch.launchCandidate({ candidate, cache: '/c', platform: 'darwin', env: {}, spawn, timers: clock.timers });
  assert.equal(calls.length, 1);
  assert.equal(result.started, false);
  assert.equal(result.exitCode, 5);
});

test('tailCollector keeps the last bytes only', () => {
  const tail = launch.tailCollector(4);
  for (const chunk of ['ab', 'cdef', 'gh', 'ijklmnop']) tail.push(chunk);
  assert.equal(tail.value().toString(), 'mnop');
});

test('starter timeout covers Go handoff, cutover and child start budgets', () => {
  const launchModule = require('../electron/daemon-launch.cjs');
  // Go (proxy.go observer): DefaultStartWait (180s+15s) +
  // 2*(SuccessorLockWait 180s + CutoverPhaseWait 180s + start-wait 90s)
  // = 1095s; Desktop adds a 5s outcome/drain grace.
  assert.equal(launchModule.GO_OBSERVER_BUDGET_MS, 1095000);
  assert.equal(launchModule.CUTOVER_PHASE_WAIT_MS, 180000);
  assert.equal(launchModule.STARTER_TIMEOUT_MS, 1100000);
});

test('runStarter forwards startup_progress lines while preserving identity, outcome, and fail-open behavior', async () => {
  const clock = autoClock();
  const seen = [];
  const { PassThrough } = require('node:stream');
  const { EventEmitter } = require('node:events');
  const child = new EventEmitter();
  child.pid = 456;
  child.exitCode = null;
  child.stdin = new PassThrough();
  child.stdout = new PassThrough();
  child.stderr = new PassThrough();
  child.kill = () => { child.killed = true; };
  child.unref = () => { child.unrefed = true; };

  let released = 0;
  const pending = launch.runStarter({
    spawn: () => child,
    binary: 'ws-mcp',
    args: [],
    input: 'null',
    timers: clock.timers,
    expectedHash: 'deadbeef',
    releasePublisher: () => { released++; },
    onProgress: (progress) => {
      seen.push(progress);
      if (progress.stage === 'metadata') throw new Error('listener bug');
    },
  });

  child.stdout.write('WS_EXECUTABLE_IDENTITY deadbeef\n');
  assert.equal(released, 1);
  child.stdout.write('{"startup_progress":{"stage":"lock","seq":1,"total":7}}\n');
  child.stdout.write('{"startup_progress":{"stage":"metadata","seq":2,"total":7}}\n');
  child.stdout.write('{"startup_progress":{"stage":"ignored"},"outcome":"running"}\n');
  const result = await pending;
  assert.equal(result.started, true);
  assert.equal(child.killed, undefined);
  assert.equal(child.unrefed, true);
  assert.deepEqual(seen, [
    { stage: 'lock', seq: 1, total: 7 },
    { stage: 'metadata', seq: 2, total: 7 },
  ]);
});

test('launchCandidate forwards startup_progress to onProgress and falls back cleanly for older daemons', async () => {
  const clock = autoClock();
  const seen = [];
  const { spawn, calls } = recorder([
    () => ({
      code: 0,
      stdout: [
        '{"startup_progress":{"stage":"lock","seq":1,"total":7}}',
        '{"startup_progress":{"stage":"subsystems","seq":3,"total":7}}',
        '{"outcome":"started","pid":10,"port":4200,"version":"0.55.7"}',
      ].join('\n') + '\n',
    }),
    () => ({
      code: 0,
      stdout: '{"outcome":"running","pid":11,"port":4201,"version":"0.54.0"}\n',
    }),
  ]);

  const newer = await launch.launchCandidate({
    candidate, cache: '/c', platform: 'darwin', env: {}, spawn, timers: clock.timers,
    onProgress: (progress) => seen.push(progress),
  });
  assert.equal(newer.started, true);
  assert.deepEqual(newer.starterEvidence, { outcome: 'started', pid: 10, port: 4200, version: '0.55.7' });
  assert.equal(calls[0].options.env.WS_MCP_DAEMON_START_PROGRESS, '1');
  assert.deepEqual(seen, [
    { stage: 'lock', seq: 1, total: 7 },
    { stage: 'subsystems', seq: 3, total: 7 },
  ]);

  const olderSeen = [];
  const older = await launch.launchCandidate({
    candidate, cache: '/c', platform: 'darwin', env: {}, spawn, timers: clock.timers,
    onProgress: (progress) => olderSeen.push(progress),
  });
  assert.equal(older.started, true);
  assert.equal(older.starterEvidence, undefined, "a 'running' winner carries no started evidence");
  assert.deepEqual(olderSeen, []);
});

test('launchCandidate: an exit-only starter carries no starter evidence but still starts', async () => {
  const clock = autoClock();
  const { spawn } = recorder([() => ({ code: 0 })]);
  const result = await launch.launchCandidate({
    candidate, cache: '/c', platform: 'darwin', env: {}, spawn, timers: clock.timers,
  });
  assert.equal(result.started, true);
  assert.equal(result.starterEvidence, undefined);
});

const unavailable = extra => JSON.stringify({ outcome: 'unavailable', port: 0, pid: 0, version: '0.56.0', ...extra }) + '\n';

function winCandidate(t) {
  const fs = require('node:fs');
  const root = require('./runtime-harness.cjs').tmp(t, 'launch-win-');
  const binary = path.join(root, 'ws-mcp.exe');
  fs.writeFileSync(binary, 'test executable');
  return { root, binary, configManifests: [] };
}

for (const platform of ['darwin', 'win32']) {
  test(`launchCandidate: typed cutover reason passes through on ${platform}, never as a breakaway retry`, async t => {
    for (const reason of ['cutover_holders_active', 'cutover_records_unresolved', 'future_reason']) {
      const clock = autoClock();
      const cand = platform === 'win32' ? winCandidate(t) : candidate;
      const { spawn, calls } = recorder([() => ({ code: platform === 'win32' ? 5 : 0,
        stdout: unavailable({ reason }), stderr: 'WS_DAEMON_BREAKAWAY_DENIED=5\n' })]);
      const result = await launch.launchCandidate({ candidate: cand, cache: cand.root, platform, env: {}, spawn,
        timers: clock.timers, now: clock.now, cutoverStopHolders: platform === 'win32' });
      assert.equal(result.reason, reason, platform);
      assert.equal(result.started, false);
      assert.equal(result.spawned, true);
      assert.equal(calls.length, 1, 'a typed refusal is a real Go decision, not a job glitch');
    }
  });

  test(`launchCandidate: --cutover-stop-holders argv on ${platform}, absent by default`, async t => {
    for (const [cutoverStopHolders, expectFlag] of [[true, true], [false, false]]) {
      const clock = autoClock();
      const cand = platform === 'win32' ? winCandidate(t) : candidate;
      const { spawn, calls } = recorder([() => ({ code: 0 })]);
      await launch.launchCandidate({ candidate: cand, cache: cand.root, platform, env: {}, spawn,
        timers: clock.timers, now: clock.now, cutoverStopHolders });
      assert.equal(calls[0].args.includes('--cutover-stop-holders'), expectFlag, `${platform} flag=${cutoverStopHolders}`);
      if (platform === 'win32') assert.equal(calls[0].args.at(-1), '--require-independent-lifetime');
      else if (expectFlag) assert.equal(calls[0].args.at(-1), '--cutover-stop-holders');
    }
  });
}

test('launchCandidate: reason is captured only from an unavailable outcome', async () => {
  for (const [stdout, expectReason, started] of [
    ['{"outcome":"running","reason":"cutover_holders_active"}\n', undefined, true],
    [unavailable({}), undefined, false],
    [unavailable({ reason: '' }), undefined, false],
    [unavailable({ reason: 123 }), undefined, false],
    [unavailable({ reason: 'cutover_holders_active' }), 'cutover_holders_active', false],
  ]) {
    const clock = autoClock();
    const { spawn } = recorder([() => ({ code: 1, stdout })]);
    const result = await launch.launchCandidate({ candidate, cache: '/c', platform: 'darwin', env: {}, spawn, timers: clock.timers });
    assert.equal(result.reason, expectReason, stdout.trim());
    assert.equal(result.started, started);
  }
});

function manualChild() {
  const { PassThrough } = require('node:stream');
  const child = new (require('node:events').EventEmitter)();
  child.pid = 456;
  child.exitCode = null;
  child.stdin = new PassThrough();
  child.stdout = new PassThrough();
  child.stderr = new PassThrough();
  child.kill = () => true;
  child.unref = () => {};
  return child;
}

test('runStarter: stdout delivered after exit but inside the drain keeps its cutover reason', async () => {
  const clock = autoClock();
  const child = manualChild();
  const pending = launch.runStarter({ spawn: () => child, binary: 'x', args: [], input: 'null', timers: clock.timers });
  child.emit('exit', 0, null);
  child.stdout.write(unavailable({ reason: 'cutover_holders_active' }));
  child.stdout.end();
  child.stderr.end();
  const result = await pending;
  assert.equal(result.reason, 'cutover_holders_active');
  assert.equal(result.started, false);
});

test('runStarter: absence after exit carries no reason, and the drain deadline bounds the wait', async () => {
  { // Streams settle with no stdout line at all: plain absence, exit code kept.
    const clock = autoClock();
    const child = manualChild();
    const pending = launch.runStarter({ spawn: () => child, binary: 'x', args: [], input: 'null', timers: clock.timers });
    child.emit('exit', 3, null);
    child.stdout.end();
    child.stderr.end();
    const result = await pending;
    assert.deepEqual({ started: result.started, exitCode: result.exitCode, reason: result.reason },
      { started: false, exitCode: 3, reason: undefined });
  }
  { // Exit first, streams never settle: the bounded drain finishes the launch.
    const clock = manualClock();
    const child = manualChild();
    const pending = launch.runStarter({ spawn: () => child, binary: 'x', args: [], input: 'null', timers: clock.timers, timeoutMs: 60000 });
    child.emit('exit', 0, null);
    const drain = await clock.fireNext();
    assert.equal(drain.ms, 500);
    const result = await pending;
    assert.equal(result.started, true);
    assert.equal(result.reason, undefined);
  }
});

test('launchCandidate: inherited cutover owner env is scrubbed; a valid proof is set as exact JSON only for that launch', async () => {
  const hash = 'a'.repeat(64);
  const proof = { pid: 123, version: '0.55.12', content_hash: hash };
  const clock = autoClock();
  {
    const { spawn, calls } = recorder([() => ({ code: 0 })]);
    await launch.launchCandidate({ candidate, cache: '/c', platform: 'darwin',
      env: { WS_DASHBOARD_CUTOVER_OWNER: 'inherited', PATH: '/bin' }, spawn, timers: clock.timers });
    assert.equal('WS_DASHBOARD_CUTOVER_OWNER' in calls[0].options.env, false, 'inherited proof is always scrubbed');
  }
  {
    const { spawn, calls } = recorder([() => ({ code: 0 })]);
    await launch.launchCandidate({ candidate, cache: '/c', platform: 'darwin', cutoverStopHolders: true, cutoverOwnerProof: proof,
      env: { WS_DASHBOARD_CUTOVER_OWNER: 'inherited' }, spawn, timers: clock.timers });
    assert.equal(calls[0].options.env.WS_DASHBOARD_CUTOVER_OWNER,
      `{"pid":123,"version":"0.55.12","content_hash":"${hash}"}`);
    assert.equal(calls[0].args.includes('--cutover-stop-holders'), true);
  }
});

test('launchCandidate: an invalid cutover owner proof throws before any spawn', async () => {
  const hash = 'a'.repeat(64);
  for (const bad of [
    [], {}, { pid: 1, version: '0.55.12' }, { pid: 1, version: '0.55.12', content_hash: hash, extra: true },
    { pid: 0, version: '0.55.12', content_hash: hash }, { pid: 1.5, version: '0.55.12', content_hash: hash },
    { pid: 1, version: '0.56.0', content_hash: hash }, { pid: 1, version: '0.55.12-dev', content_hash: hash },
    { pid: 1, version: '0.55.012', content_hash: hash },
    { pid: 1, version: '0.55.12', content_hash: hash.toUpperCase() },
    { pid: 1, version: '0.55.12', content_hash: 'a'.repeat(63) },
    { get pid() { throw new Error('SECRET'); }, version: '0.55.12', content_hash: hash },
  ]) {
    const clock = autoClock();
    let spawned = 0;
    await assert.rejects(launch.launchCandidate({ candidate, cache: '/c', platform: 'darwin', cutoverStopHolders: true,
      cutoverOwnerProof: bad, env: {}, spawn: () => { spawned++; throw new Error('must not spawn'); }, timers: clock.timers }),
      error => error.message === 'Invalid cutover owner proof');
    assert.equal(spawned, 0);
  }
});

test('launchCandidate: a cutover owner proof without cutoverStopHolders fails closed before any spawn', async () => {
  const hash = 'a'.repeat(64);
  const proof = { pid: 123, version: '0.55.12', content_hash: hash };
  for (const options of [
    { cutoverOwnerProof: proof },
    { cutoverStopHolders: false, cutoverOwnerProof: proof },
    { cutoverStopHolders: false, cutoverOwnerProof: { pid: 1, version: '0.55.12', content_hash: hash } },
  ]) {
    const clock = autoClock();
    let spawned = 0;
    await assert.rejects(launch.launchCandidate({ candidate, cache: '/c', platform: 'darwin',
      env: {}, spawn: () => { spawned++; throw new Error('must not spawn'); }, timers: clock.timers, ...options }),
      error => error.message === 'Invalid cutover owner proof');
    assert.equal(spawned, 0);
  }
  { // The matched pair still launches and carries the proof env.
    const clock = autoClock();
    const { spawn, calls } = recorder([() => ({ code: 0 })]);
    await launch.launchCandidate({ candidate, cache: '/c', platform: 'darwin', cutoverStopHolders: true,
      cutoverOwnerProof: proof, env: {}, spawn, timers: clock.timers });
    assert.equal(calls.length, 1);
    assert.equal(calls[0].options.env.WS_DASHBOARD_CUTOVER_OWNER,
      `{"pid":123,"version":"0.55.12","content_hash":"${hash}"}`);
  }
});

test('launchCandidate on Windows: breakaway retry keeps the validated proof and scrubs the inherited variable', async t => {
  const fs = require('node:fs');
  const root = require('./runtime-harness.cjs').tmp(t, 'launch-proof-win-');
  const own = path.join(root, 'own.exe');
  fs.writeFileSync(own, 'test executable');
  const local = { ...candidate, binary: own, root };
  const hash = 'c'.repeat(64);
  const clock = autoClock();
  const { spawn, calls } = recorder([
    () => ({ code: 5, stderr: 'starting\r\nWS_DAEMON_BREAKAWAY_DENIED=5\r\n' }),
    () => ({ code: 0 }),
  ]);
  await launch.launchCandidate({ candidate: local, cache: root, platform: 'win32', cutoverStopHolders: true,
    cutoverOwnerProof: { content_hash: hash, version: '0.55.13', pid: 77 },
    env: { Path: 'C:\\bin', ws_dashboard_cutover_owner: 'inherited-lower', WS_DASHBOARD_CUTOVER_OWNER: 'inherited-upper' },
    spawn, timers: clock.timers, now: clock.now });
  assert.equal(calls.length, 2);
  for (const { args, options } of calls) {
    assert.equal(args.includes('--cutover-stop-holders'), true);
    assert.equal(options.env.WS_DASHBOARD_CUTOVER_OWNER, JSON.stringify({ pid: 77, version: '0.55.13', content_hash: hash }));
    assert.equal('ws_dashboard_cutover_owner' in options.env, false);
  }
});
