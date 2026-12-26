'use strict';
// Synthetic daemon-recover smoke tests: every spawn is an injected fake
// helper child. No real ws-mcp binary, process table, or daemon is ever
// touched — the production spawn is replaced at the seam in all cases.
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { EventEmitter } = require('node:events');
const { PassThrough } = require('node:stream');
const recover = require('../electron/daemon-recover.cjs');
const starter = require('../electron/daemon-starter.cjs');
const launch = require('../electron/daemon-launch.cjs');
const { RuntimeManager } = require('../electron/runtime-manager.cjs');

const CANDIDATE = {
  binary: path.join('/stage', 'ws-mcp'),
  binarySha256: 'a'.repeat(64),
  versionText: '0.56.1',
  version: [0, 56, 1],
};

function fakeHelper({ line, exitCode = 0, close = true } = {}) {
  const calls = [];
  const spawn = (binary, args, opts) => {
    calls.push({ binary, args, opts });
    const child = new EventEmitter();
    child.stdout = new PassThrough();
    child.stderr = new PassThrough();
    child.killedWith = null;
    child.kill = signal => {
      child.killedWith = signal || true;
      if (close) queueMicrotask(() => child.emit('close', exitCode));
    };
    if (close) {
      queueMicrotask(() => {
        if (line !== undefined) child.stdout.write(line + '\n');
        queueMicrotask(() => child.emit('close', exitCode));
      });
    }
    return child;
  };
  return { calls, spawn };
}

test('binary resolution accepts only the vetted candidate or the bundled package binary', () => {
  assert.equal(recover.resolveDaemonRecoverBinary({ candidate: CANDIDATE, platform: 'darwin' }), CANDIDATE.binary);
  // A candidate without digest/version evidence is not vetted: bundled wins.
  assert.equal(
    recover.resolveDaemonRecoverBinary({ candidate: { binary: '/stage/ws-mcp' }, resourcesDir: '/res', platform: 'darwin' }),
    path.join('/res', 'daemon', 'ws-mcp'));
  // A foreign basename is never executed, on either platform shape.
  assert.equal(recover.resolveDaemonRecoverBinary({ candidateBinary: '/tmp/evil.exe', platform: 'darwin' }), null);
  // The arbitrary candidateBinary bypass is gone: a bare path string is
  // not vetting evidence, with or without a bundled fallback root.
  assert.equal(
    recover.resolveDaemonRecoverBinary({ candidateBinary: path.join('/stage', 'ws-mcp.exe'), platform: 'win32' }),
    null);
  assert.equal(
    recover.resolveDaemonRecoverBinary({ candidateBinary: path.join('/stage', 'ws-mcp.exe'), resourcesDir: '/res', platform: 'win32' }),
    path.join('/res', 'daemon', 'ws-mcp.exe'));
  // Even beside a vetted candidate, candidateBinary cannot redirect the
  // spawn away from the digest-bound candidate binary.
  assert.equal(
    recover.resolveDaemonRecoverBinary({ candidate: CANDIDATE, candidateBinary: '/tmp/ws-mcp', platform: 'darwin' }),
    CANDIDATE.binary);
  // Windows paths basename-normalize on any host platform.
  const winCandidate = { binary: 'C:\\stage\\ws-mcp.exe', binarySha256: 'b'.repeat(64), versionText: '0.57.0' };
  assert.equal(recover.resolveDaemonRecoverBinary({ candidate: winCandidate, platform: 'win32' }), winCandidate.binary);
  assert.equal(
    recover.resolveDaemonRecoverBinary({ resourcesDir: '/res', platform: 'win32' }),
    path.join('/res', 'daemon', 'ws-mcp.exe'));
});

test('inspect preserves below_floor evidence and runs with exact argv and cache env', async () => {
  const { calls, spawn } = fakeHelper({
    line: JSON.stringify({ ok: true, crossing: false, floor: '0.56', sub_reason: 'below_floor' }),
  });
  const runner = recover.createDaemonRecover({
    spawn, platform: 'darwin', resourcesDir: '/res',
    env: { KEEP: '1', WS_DASHBOARD_EXPECTED_HASH: 'deadbeef', WS_DASHBOARD_CUTOVER_OWNER: '{}', WS_HOSTED_SESSION: 'x' },
  });
  const result = await runner.inspect({ candidate: CANDIDATE, cache: '/cache/root' });
  assert.deepEqual(result, { ok: true, crossing: false, floor: '0.56', sub_reason: 'below_floor' });
  assert.equal(calls.length, 1);
  assert.equal(calls[0].binary, CANDIDATE.binary);
  assert.deepEqual(calls[0].args, ['daemon-recover', '--action=inspect']);
  assert.equal(calls[0].opts.env.WS_CACHE_HOME, '/cache/root');
  assert.equal(calls[0].opts.env.KEEP, '1');
  assert.equal(calls[0].opts.env.WS_DASHBOARD_EXPECTED_HASH, undefined);
  assert.equal(calls[0].opts.env.WS_DASHBOARD_CUTOVER_OWNER, undefined);
  assert.equal(calls[0].opts.env.WS_HOSTED_SESSION, undefined);
});

test('the recover helper env drops a job-owned GOTMPDIR and keeps a user value', async () => {
  for (const [value, expected] of [['/tmp/ws-gotmp-0123456789ab/exec_a', undefined], ['/tmp/custom-gotmp', '/tmp/custom-gotmp']]) {
    const { calls, spawn } = fakeHelper({ line: JSON.stringify({ ok: false, crossing: false, sub_reason: 'floor_unknown' }), exitCode: 1 });
    const env = { GOTMPDIR: value, KEEP: '1' };
    await recover.runDaemonRecoverAction({ action: 'inspect', candidate: CANDIDATE, platform: 'darwin', spawnImpl: spawn, env });
    assert.equal(calls.length, 1);
    assert.equal(calls[0].opts.env.GOTMPDIR, expected);
    assert.equal(calls[0].opts.env.KEEP, '1');
    assert.equal(env.GOTMPDIR, value, 'the caller env is not mutated');
  }
});

test('inspect floor_unknown stays a failure with no floor', async () => {
  const { spawn } = fakeHelper({
    line: JSON.stringify({ ok: false, crossing: false, sub_reason: 'floor_unknown' }),
    exitCode: 1,
  });
  const result = await recover.runDaemonRecoverAction({
    action: 'inspect', candidate: CANDIDATE, platform: 'darwin', spawnImpl: spawn, env: {},
  });
  assert.deepEqual(result, { ok: false, crossing: false, sub_reason: 'floor_unknown' });
});

test('cutover success sanitizes hostile diagnostics to the closed set', async () => {
  const { calls, spawn } = fakeHelper({
    line: JSON.stringify({
      ok: true, crossing: true, floor: 'not a floor', sub_reason: 'https://SECRET/x',
      survivors: [
        { pid: 4242, image: 'ws-mcp.exe' },
        { pid: -1, image: 'ws-mcp.exe' },
        { pid: 7, image: 'has spaces.exe' },
        { pid: 8, image: '/usr/bin/ws-mcp' },
        { pid: 9, image: 'C:\\Users\\x\\ws-mcp.exe' },
        { pid: 10, image: 'C:/Users/x/ws-mcp' },
      ],
      quarantine_path: '/state/quarantine/2026-01-01T00:00:00Z',
      extra: 'SECRET',
    }),
  });
  const result = await recover.runDaemonRecoverAction({
    action: 'cutover', candidate: CANDIDATE, platform: 'darwin', spawnImpl: spawn, env: {}, cache: '/cache',
  });
  assert.deepEqual(result, {
    ok: true, crossing: true,
    survivors: [{ pid: 4242, image: 'ws-mcp.exe' }, { pid: 8, image: 'ws-mcp' },
      { pid: 9, image: 'ws-mcp.exe' }, { pid: 10, image: 'ws-mcp' }],
    quarantine_path: '/state/quarantine/2026-01-01T00:00:00Z',
  });
  assert.deepEqual(calls[0].args, ['daemon-recover', '--action=cutover']);
});

test('invalid actions and unresolvable binaries never spawn', async () => {
  let spawned = 0;
  const spawn = () => { spawned++; throw new Error('must not spawn'); };
  const bad = await recover.runDaemonRecoverAction({
    action: 'nuke', candidate: CANDIDATE, platform: 'darwin', spawnImpl: spawn, env: {},
  });
  assert.deepEqual(bad, { ok: false, crossing: false, sub_reason: 'invalid_action' });
  const missing = await recover.runDaemonRecoverAction({
    action: 'inspect', candidateBinary: '/tmp/evil.exe', platform: 'darwin', spawnImpl: spawn, env: {},
  });
  assert.deepEqual(missing, { ok: false, crossing: false, sub_reason: 'binary_unavailable' });
  assert.equal(spawned, 0);
});

test('nonzero exit, malformed stdout and spawn failure all fail closed', async () => {
  const nonzero = fakeHelper({ line: JSON.stringify({ ok: true, crossing: true }), exitCode: 1 });
  assert.deepEqual(await recover.runDaemonRecoverAction({
    action: 'cutover', candidate: CANDIDATE, platform: 'darwin', spawnImpl: nonzero.spawn, env: {},
  }), { ok: false, crossing: true });

  const garbage = fakeHelper({ line: 'not json SECRET' });
  assert.deepEqual(await recover.runDaemonRecoverAction({
    action: 'inspect', candidate: CANDIDATE, platform: 'darwin', spawnImpl: garbage.spawn, env: {},
  }), { ok: false, crossing: false, sub_reason: 'helper_failed' });

  const silent = fakeHelper({});
  assert.deepEqual(await recover.runDaemonRecoverAction({
    action: 'inspect', candidate: CANDIDATE, platform: 'darwin', spawnImpl: silent.spawn, env: {},
  }), { ok: false, crossing: false, sub_reason: 'helper_failed' });

  const enoent = await recover.runDaemonRecoverAction({
    action: 'full-quit', candidate: CANDIDATE, platform: 'darwin', env: {},
    spawnImpl: () => { const e = new Error('nope'); e.code = 'ENOENT'; throw e; },
  });
  assert.deepEqual(enoent, { ok: false, crossing: false, sub_reason: 'binary_unavailable' });
});

test('a wedged helper is bounded by the timeout and killed', async () => {
  const { calls, spawn } = fakeHelper({ close: false });
  let childRef = null;
  const trackingSpawn = (...args) => { childRef = spawn(...args); return childRef; };
  const result = await recover.runDaemonRecoverAction({
    action: 'cutover', candidate: CANDIDATE, platform: 'darwin', spawnImpl: trackingSpawn, env: {}, timeoutMs: 25,
  });
  assert.deepEqual(result, { ok: false, crossing: false, sub_reason: 'helper_timeout' });
  assert.equal(calls.length, 1);
  assert.ok(childRef.killedWith, 'the wedged helper child was killed');
});

test('forceQuitAll runs full-quit and returns only the contracted subset', async () => {
  const { calls, spawn } = fakeHelper({
    line: JSON.stringify({
      ok: false, crossing: false, sub_reason: 'termination_failed', floor: '0.56',
      survivors: [{ pid: 99, image: 'ws-mcp.exe' }], quarantine_path: '/q',
    }),
    exitCode: 1,
  });
  const runner = recover.createDaemonRecover({ spawn, platform: 'win32', resourcesDir: '/res', env: {} });
  const result = await runner.forceQuitAll({ candidateBinary: path.join('/stage', 'ws-mcp.exe') });
  assert.deepEqual(result, {
    ok: false, sub_reason: 'termination_failed', survivors: [{ pid: 99, image: 'ws-mcp.exe' }],
  });
  assert.deepEqual(calls[0].args, ['daemon-recover', '--action=full-quit']);
  // candidateBinary was ignored: the bundled binary under resources ran.
  assert.equal(calls[0].binary, path.join('/res', 'daemon', 'ws-mcp.exe'));
});

test('RuntimeManager.forceQuitAll uses the injected seam and never the production spawn', async () => {
  const seen = [];
  const manager = new RuntimeManager({
    paths: {}, env: {}, platform: 'darwin',
    spawn: () => { throw new Error('production spawn must not be reached'); },
    daemonRecover: async (action, opts) => {
      seen.push({ action, opts });
      return {
        ok: true, crossing: false, sub_reason: 'bogus SECRET',
        survivors: [{ pid: 5, image: 'ws-mcp' }], quarantine_path: '/must/not/escape',
      };
    },
  });
  const result = await manager.forceQuitAll({ candidate: CANDIDATE });
  assert.deepEqual(result, { ok: true, survivors: [{ pid: 5, image: 'ws-mcp' }] });
  assert.equal(seen.length, 1);
  assert.equal(seen[0].action, 'full-quit');
  assert.equal(seen[0].opts.candidate, CANDIDATE);
});

test('starter carries sanitized cutover diagnostics on an unavailable outcome only', async () => {
  const child = new EventEmitter();
  child.pid = 4242;
  child.stdout = new PassThrough();
  child.stderr = new PassThrough();
  child.stdin = new PassThrough();
  child.kill = () => {};
  child.unref = () => {};
  const pending = starter.runStarter({
    spawn: () => child, binary: 'ws-mcp', args: [], cwd: '.', env: {},
    timers: { setTimeout, clearTimeout }, timeoutMs: 5000,
    emptyLaunch: launch.emptyLaunch, tailCollector: launch.tailCollector,
  });
  child.stdout.write(JSON.stringify({
    outcome: 'unavailable', reason: 'cutover_records_unresolved',
    sub_reason: 'termination_failed', floor: '0.55',
    survivors: [{ pid: 12, image: 'ws-mcp.exe' }, { pid: 'x', image: 'bad image' }],
    quarantine_path: '/state/quarantine/x', evil: 'SECRET',
  }) + '\n');
  const result = await pending;
  assert.equal(result.started, false);
  assert.equal(result.reason, 'cutover_records_unresolved');
  assert.equal(result.sub_reason, 'termination_failed');
  assert.equal(result.floor, '0.55');
  assert.deepEqual(result.survivors, [{ pid: 12, image: 'ws-mcp.exe' }]);
  assert.equal(result.quarantine_path, '/state/quarantine/x');
  assert.equal(result.evil, undefined);
});

test('starter preserves a sanitized quarantine_path on a started outcome', async () => {
  const run = async line => {
    const child = new EventEmitter();
    child.pid = 4242;
    child.stdout = new PassThrough();
    child.stderr = new PassThrough();
    child.stdin = new PassThrough();
    child.kill = () => {};
    child.unref = () => {};
    const pending = starter.runStarter({
      spawn: () => child, binary: 'ws-mcp', args: [], cwd: '.', env: {},
      timers: { setTimeout, clearTimeout }, timeoutMs: 5000,
      emptyLaunch: launch.emptyLaunch, tailCollector: launch.tailCollector,
    });
    child.stdout.write(line + '\n');
    return pending;
  };
  const started = await run(JSON.stringify({
    outcome: 'started', pid: 4242, port: 4200, version: '0.56.0',
    quarantine_path: '/state/quarantine/y', sub_reason: 'bogus SECRET', evil: 'SECRET',
  }));
  assert.equal(started.started, true);
  assert.equal(started.starterEvidence.quarantine_path, '/state/quarantine/y');
  assert.equal(started.quarantine_path, '/state/quarantine/y');
  assert.equal(started.sub_reason, undefined, 'hostile success diagnostics drop');
  assert.equal(JSON.stringify(started).includes('SECRET'), false);
  // An invalid quarantine source (non-string / control-bearing) drops.
  const invalid = await run(JSON.stringify({
    outcome: 'started', pid: 4242, port: 4200, version: '0.56.0', quarantine_path: 42,
  }));
  assert.equal(invalid.starterEvidence.quarantine_path, undefined);
  assert.equal(invalid.quarantine_path, undefined);
});
