'use strict';
// Production-shape fixtures for the direct cutover stop: the real
// Daemon class (daemon-endpoint.cjs) over a fake fetch world and real
// endpoint.json files, driven by fake OS process seams (probe /
// listener / terminate / exit). No real process is probed, signalled,
// or listened on; every OS answer is scripted here.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const ep = require('../electron/daemon-endpoint.cjs');
const {
  normalizeSnapshot, captureCutoverOwnerProof, stopPriorDaemonDirect,
  createCutoverProcessTools, parseLsofListenerPid, parseSsListenerPid,
  parseWindowsListenerPids,
  WINDOWS_SCRIPT, windowsListenerScript,
  WINDOWS_TERMINATE_EXEC_TIMEOUT_MS, WINDOWS_TERMINATE_WAIT_MS,
} = require('../electron/cutover-process.cjs');
const { tmp, json, autoClock } = require('./runtime-harness.cjs');

const HASH_A = 'a'.repeat(64);
const HASH_B = 'b'.repeat(64);
const WINDOWS_IMAGE = 'C:\\cache\\dashboard\\bin\\ws-mcp-dashboard.exe';

// A real-Daemon world: endpoint.json on disk, /health and the two
// shutdown routes answered by fake fetch. `pidAlive` is the OS truth
// the fake process tools report; `healthDown` simulates a hung daemon
// whose health stops answering while its process and listener live.
async function world(t, overrides = {}) {
  const root = tmp(t, 'werkschaft-cutover-prod-');
  const clock = autoClock();
  fs.mkdirSync(path.join(root, 'dashboard'));
  const state = {
    pid: 4242, port: 41000, version: '0.55.12', hash: HASH_A,
    started_at: '2026-12-21T00:00:00Z',
    token: crypto.randomBytes(32).toString('hex'),
    pidAlive: true, healthDown: false, exited: false, listenerClosed: false,
    shutdownAllMode: 'graceful', upgradeDies: true, staleEndpoint: false,
    onShutdownAll: null, requests: [],
    ...overrides,
  };
  const endpointFile = path.join(root, 'dashboard', 'endpoint.json');
  const record = extra => fs.writeFileSync(endpointFile,
    JSON.stringify({ port: state.port, pid: state.pid, token: state.token, ...extra }));
  record();
  const die = () => {
    state.exited = true;
    state.pidAlive = false;
    if (!state.staleEndpoint) fs.rmSync(endpointFile, { force: true });
  };
  const fetch = async (url, options = {}) => {
    const target = new URL(url);
    const method = options.method || 'GET';
    const headers = options.headers || {};
    state.requests.push({ method, path: target.pathname, headers });
    if (target.pathname === '/health') {
      if (state.exited || state.healthDown) throw new TypeError('fetch failed');
      return json(200, { service: 'ws-dashboard', pid: state.pid, port: state.port,
        version: state.version, started_at: state.started_at, content_hash: state.hash });
    }
    const authed = headers.Authorization === `Bearer ${state.token}`;
    if (target.pathname === '/shutdown/all' && method === 'POST') {
      if (!authed) return json(401, {});
      if (state.onShutdownAll) state.onShutdownAll();
      if (state.shutdownAllMode === 'graceful') {
        die();
        return json(202, { shutting_down: true, stopped: [], remaining: [] });
      }
      if (state.shutdownAllMode === 'conflict') {
        return json(409, { shutting_down: false, stopped: [], remaining: [{
          id: 'gc-pass1', attached: false,
          session: { kind: 'exec', cancel_token: 'SECRET_TOKEN' },
          error: 'remote cleanup is not durably recorded',
        }] });
      }
      // 'stall': accepts, then health hangs and the process stays.
      state.healthDown = true;
      return json(202, { shutting_down: true, stopped: [], remaining: [] });
    }
    if (target.pathname === '/shutdown' && method === 'POST') {
      if (!authed) return json(401, {});
      if (state.upgradeDies) die();
      else state.healthDown = true;
      return json(202, {});
    }
    return json(404, {});
  };
  const io = { fetch, timers: clock.timers, now: clock.now };
  const daemon = await ep.discoverAt(root, io);
  return { root, state, daemon, io, record, die, endpointFile };
}

// Fake OS seams bound to one world state.
function fakeOs(state, overrides = {}) {
  const calls = { probes: [], terminates: [], listeners: [], exits: 0 };
  const snapshot = {
    pid: state.pid, startToken: 'boot-1',
    imagePath: overrides.imagePath || WINDOWS_IMAGE,
    imageHash: overrides.imageHash || state.hash,
  };
  return {
    ownPid: 999999, calls, snapshot,
    async probe(pid) {
      calls.probes.push(pid);
      if (overrides.probe) return overrides.probe(pid, calls.probes.length);
      return state.pidAlive && pid === state.pid ? snapshot : null;
    },
    async listenerPid(port) {
      calls.listeners.push(port);
      if (overrides.listenerPid) return overrides.listenerPid(port);
      if (state.listenerClosed || !state.pidAlive || port !== state.port) return null;
      return state.pid;
    },
    async listenerStatus(port) {
      calls.listeners.push(port);
      if (overrides.listenerStatus) return overrides.listenerStatus(port);
      if (overrides.listenerPid) {
        const pid = await overrides.listenerPid(port);
        return pid ? { state: 'owner', pid } : { state: 'unknown' };
      }
      if (port !== state.port) return { state: 'unknown' };
      if (state.listenerClosed) return state.pidAlive ? { state: 'vacant' } : { state: 'unknown' };
      return state.pidAlive ? { state: 'owner', pid: state.pid } : { state: 'vacant' };
    },
    async exitStatus() {
      calls.exits++;
      return { gone: !state.pidAlive };
    },
    async terminate(snap, opts) {
      calls.terminates.push([snap, opts]);
      if (overrides.terminate) return overrides.terminate(snap, opts);
      state.pidAlive = false;
      return { ok: true };
    },
  };
}

const reproofFor = (state, daemon, floor = { committed: false }) => async () =>
  !floor.committed && daemon.endpointUnchanged() === true;

function assertNoSecrets(text, state, label) {
  assert.equal(text.includes(state.token), false, `${label}: bearer leaked`);
  for (const secret of ['SECRET_TOKEN', 'Bearer', 'ws_session=']) {
    assert.equal(text.includes(secret), false, `${label}: leaked ${secret}`);
  }
}

test('real Daemon: prototype proof is fresh-health bound and listener-bound; no stale fallback', async t => {
  const { state, daemon, record } = await world(t);
  const tools = fakeOs(state);
  assert.deepEqual(await captureCutoverOwnerProof(daemon, tools),
    { pid: 4242, version: '0.55.12', content_hash: HASH_A });

  // Freshness: health now reports a different content hash. The
  // construction-time field still says HASH_A; the method re-reads
  // health, so the proof must carry the fresh hash.
  state.hash = HASH_B;
  tools.snapshot.imageHash = HASH_B;
  assert.deepEqual(await captureCutoverOwnerProof(daemon, tools),
    { pid: 4242, version: '0.55.12', content_hash: HASH_B });

  // Listener ownership: another pid owns the recorded port. /health
  // alone is unauthenticated, so no proof may be captured.
  const foreign = fakeOs(state, { listenerPid: () => 7777 });
  assert.equal(await captureCutoverOwnerProof(daemon, foreign), null,
    'a non-daemon listener on the port is never the owner');

  // No method, no proof: recorded fields alone are stale evidence.
  const stale = { endpoint: { pid: state.pid, port: state.port },
    version: '0.55.12', contentHash: HASH_B };
  assert.equal(await captureCutoverOwnerProof(stale, tools), null);

  // Endpoint comparison stays inside the Daemon and returns a bool.
  assert.equal(daemon.endpointUnchanged(), true);
  record({ token: 'f'.repeat(64) });
  assert.equal(daemon.endpointUnchanged(), false, 'changed bearer record fails closed');
  record();
  assert.equal(daemon.endpointUnchanged(), true);
  assertNoSecrets(JSON.stringify(daemon.endpointUnchanged()), state, 'endpointUnchanged');
});

test('daemon image names: canonical Windows, staged Windows/POSIX accepted; others rejected', async () => {
  const base = { pid: 4242, startToken: 'boot-1', imageHash: HASH_A };
  for (const imagePath of [
    'C:\\cache\\dashboard\\bin\\ws-mcp-dashboard.exe',
    'C:\\cache\\stage\\ws-mcp.exe',
    '/cache/stage/ws-mcp',
    '/cache/dashboard/bin/ws-mcp-dashboard',
    'C:\\CACHE\\WS-MCP-DASHBOARD.EXE',
  ]) {
    assert.equal(normalizeSnapshot({ ...base, imagePath })?.imagePath, imagePath, imagePath);
  }
  for (const imagePath of ['/usr/local/bin/node', 'C:\\Windows\\System32\\svchost.exe',
    '/cache/stage/ws-mcp-worker', '/cache/stage/not-ws-mcp']) {
    assert.equal(normalizeSnapshot({ ...base, imagePath }), null, imagePath);
  }
});

test('graceful real-Daemon stop: proof bound before the destructive step, nothing terminated', async t => {
  const { state, daemon } = await world(t);
  const tools = fakeOs(state);
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.kind, 'stopped');
  assert.deepEqual(outcome.cutoverOwnerProof,
    { pid: 4242, version: '0.55.12', content_hash: HASH_A });
  assert.equal(tools.calls.terminates.length, 0);
  assert.ok(tools.calls.listeners.includes(state.port), 'listener checked at capture');
  assertNoSecrets(logs.join('\n'), state, 'graceful logs');
  assertNoSecrets(JSON.stringify(outcome), state, 'graceful outcome');
});

test('hung health after a graceful stall: reproof + fresh OS identity terminates, no invented shutdown', async t => {
  const { state, daemon } = await world(t, { shutdownAllMode: 'stall', staleEndpoint: true });
  const tools = fakeOs(state, {
    terminate: () => { state.pidAlive = false; return { ok: true }; },
  });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    // Runtime-manager shape: fresh-health verify fails once health hangs.
    verifyOwner: async () => (state.healthDown ? null : daemon),
    reproveOwner: reproofFor(state, daemon),
  });
  assert.equal(outcome.kind, 'stopped');
  assert.equal(outcome.exited, true, 'stale endpoint does not resurrect the killed daemon');
  assert.deepEqual(outcome.cutoverOwnerProof,
    { pid: 4242, version: '0.55.12', content_hash: HASH_A });
  assert.equal(tools.calls.terminates.length, 1);
  assert.deepEqual(tools.calls.terminates[0][1], { force: false });
  assert.equal(state.requests.filter(r => r.path === '/shutdown').length, 0,
    'no authenticated upgrade request is invented without fresh health');
  assert.ok(logs.includes('cutover direct stop step=owner-recheck result=unproven'));
  assert.ok(logs.includes('cutover direct stop step=owner-reproof result=verified'));
  assert.ok(logs.includes('cutover direct stop step=process-exit result=gone'));
  assertNoSecrets(logs.join('\n'), state, 'stall logs');
});

test('endpoint owner changed during the stall: reproof fails closed and nothing is terminated', async t => {
  const { state, daemon, record } = await world(t, { shutdownAllMode: 'stall' });
  state.onShutdownAll = () => record({ token: 'e'.repeat(64) });
  const tools = fakeOs(state);
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => (state.healthDown ? null : daemon),
    reproveOwner: reproofFor(state, daemon),
  });
  assert.equal(outcome.exited, false);
  assert.equal(tools.calls.terminates.length, 0, 'changed endpoint owner: no kill');
  assert.ok(logs.includes('cutover direct stop step=owner-reproof result=refused'));
});

test('floor committed during the stall: reproof fails closed and nothing is terminated', async t => {
  const { state, daemon } = await world(t, { shutdownAllMode: 'stall' });
  const floor = { committed: false };
  state.onShutdownAll = () => { floor.committed = true; };
  const tools = fakeOs(state);
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    verifyOwner: async () => (state.healthDown ? null : daemon),
    reproveOwner: reproofFor(state, daemon, floor),
  });
  assert.equal(outcome.exited, false);
  assert.equal(tools.calls.terminates.length, 0, 'floor change: no kill');
});

test('escalation reproof: endpoint changes after SIGTERM, the forced retry is never issued', async t => {
  const { state, daemon, record } = await world(t, { shutdownAllMode: 'stall' });
  const tools = fakeOs(state, {
    terminate: () => { record({ token: 'd'.repeat(64) }); return { ok: true }; },
  });
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    verifyOwner: async () => (state.healthDown ? null : daemon),
    reproveOwner: reproofFor(state, daemon),
  });
  assert.equal(outcome.exited, false);
  assert.deepEqual(tools.calls.terminates.map(([, opts]) => opts), [{ force: false }],
    'only the first, pre-change termination was issued');
});

test('wrong-role listener at capture: proof unavailable and a stall terminates nothing', async t => {
  const { state, daemon } = await world(t, { shutdownAllMode: 'stall' });
  const tools = fakeOs(state, { listenerPid: () => 7777 });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.exited, false);
  assert.equal(outcome.cutoverOwnerProof, undefined);
  assert.equal(tools.calls.terminates.length, 0);
  assert.ok(logs.includes('cutover direct stop step=proof result=unavailable'));
});

test('image hash mismatch at capture discards the proof before any destructive step', async t => {
  const { state, daemon } = await world(t);
  const tools = fakeOs(state, { imageHash: HASH_B });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.kind, 'stopped', 'the authenticated graceful stop still works');
  assert.equal(outcome.cutoverOwnerProof, undefined, 'no proof is handed to the flagged launch');
  assert.ok(logs.includes('cutover direct stop step=process-snapshot result=mismatch'));
});

test('409 then upgrade death with a stale endpoint record: OS death verifies the exit', async t => {
  const { state, daemon } = await world(t, { shutdownAllMode: 'conflict', staleEndpoint: true });
  const tools = fakeOs(state);
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.kind, 'stopped');
  assert.equal(outcome.exited, true, 'waitStopped alone would report the stale record alive');
  assert.equal(tools.calls.terminates.length, 0);
  assert.equal(state.requests.filter(r => r.path === '/shutdown/all').length, 1,
    'exactly one best-effort fence request, no duplicate');
  assert.equal(state.requests.filter(r => r.path === '/shutdown').length, 1);
  assert.ok(logs.includes('cutover direct stop step=process-exit result=gone'));
  assertNoSecrets(logs.join('\n'), state, '409 logs');
});

test('listener parsers map exactly the expected port to its pid', async () => {
  const lsof = ['p9999', 'n127.0.0.1:41001', 'p4242', 'n127.0.0.1:41000 (LISTEN)'].join('\n');
  assert.equal(parseLsofListenerPid(lsof, 41000), 4242);
  assert.equal(parseLsofListenerPid(lsof, 41001), 9999);
  assert.equal(parseLsofListenerPid(lsof, 41002), null);
  const ss = [
    'LISTEN 0 4096 127.0.0.1:41001 0.0.0.0:* users:(("other",pid=9999,fd=3))',
    'LISTEN 0 4096 127.0.0.1:41000 0.0.0.0:* users:(("ws-mcp",pid=4242,fd=3))',
  ].join('\n');
  assert.equal(parseSsListenerPid(ss, 41000), 4242);
  assert.equal(parseSsListenerPid(ss, 41002), null);
  // Single-owner rule: several distinct owners on the port prove
  // nothing (never first-row-wins); the same owner twice is fine.
  const lsofTwo = ['p4242', 'n127.0.0.1:41000 (LISTEN)',
    'p9999', 'n127.0.0.1:41000 (LISTEN)'].join('\n');
  assert.equal(parseLsofListenerPid(lsofTwo, 41000), null, 'two lsof owners: ambiguous');
  const lsofSame = ['p4242', 'n127.0.0.1:41000 (LISTEN)',
    'p4242', 'n[::1]:41000 (LISTEN)'].join('\n');
  assert.equal(parseLsofListenerPid(lsofSame, 41000), 4242, 'same lsof owner twice: unambiguous');
  const ssTwo = [
    'LISTEN 0 4096 127.0.0.1:41000 0.0.0.0:* users:(("ws-mcp",pid=4242,fd=3))',
    'LISTEN 0 4096 127.0.0.1:41000 0.0.0.0:* users:(("other",pid=9999,fd=3))',
  ].join('\n');
  assert.equal(parseSsListenerPid(ssTwo, 41000), null, 'two ss owners: ambiguous');
  assert.equal(parseSsListenerPid(
    'LISTEN 0 4096 127.0.0.1:41000 0.0.0.0:*', 41000), null,
    'a matching ss line without a readable pid proves nothing');
  assert.deepEqual(parseWindowsListenerPids('4242\n4242\n'), [4242]);
  assert.deepEqual(parseWindowsListenerPids('4242\n9999\n'), [4242, 9999]);
});

test('Windows seams: canonical image probe, same-handle exit, access-denied is not gone', async () => {
  assert.ok(WINDOWS_SCRIPT.includes('Marshal.GetLastWin32Error()'),
    'the Win32 error is captured immediately in the C# OpenProcess wrapper');
  assert.ok(WINDOWS_SCRIPT.includes('OpenProcessChecked'), 'OpenProcess goes through the checked wrapper');
  assert.ok(!WINDOWS_SCRIPT.includes('[WsCutoverProcessNative]::GetLastError()'),
    'raw GetLastError from PowerShell is unreliable and unused');
  assert.ok(WINDOWS_SCRIPT.includes("if ($mode -eq 'exit-check') { $access = [uint32](0x1000 -bor 0x00100000) }"),
    'exit-check requests SYNCHRONIZE so WaitForSingleObject is valid');
  assert.ok(WINDOWS_SCRIPT.includes('$terminated = [WsCutoverProcessNative]::TerminateProcess($handle, 1)'),
    'the TerminateProcess return value is captured');
  assert.ok(WINDOWS_SCRIPT.includes('if (-not $terminated)'),
    'a failed TerminateProcess is never reported as issued');
  assert.ok(WINDOWS_SCRIPT.includes('WaitForSingleObject($handle, 0)'), 'exit-check waits on the same handle');
  assert.ok(windowsListenerScript().includes('Get-NetTCPConnection -State Listen'),
    'listener ownership comes from a full OS connection-table enumeration');
  assert.ok(!windowsListenerScript().includes('-LocalPort'),
    'the port filter happens in JS on the enumerated rows, never in the enumerator');
  assert.ok(!windowsListenerScript().includes('-First'), 'no first-row-wins listener selection');
  assert.ok(windowsListenerScript().includes('WS_LISTEN_SCAN_OK'),
    'the enumeration reports its own success before any vacant verdict');
  assert.ok(WINDOWS_TERMINATE_EXEC_TIMEOUT_MS > WINDOWS_TERMINATE_WAIT_MS,
    'the exec budget covers the in-script wait plus startup/hash');

  const scripted = new Map([
    ['probe', { found: true, pid: 4242, start_token: '133000000000000000',
      image_path: 'C:\\cache\\dashboard\\bin\\ws-mcp-dashboard.exe', image_hash: HASH_A }],
  ]);
  let exitAnswer = { found: false, error: 'access_denied' };
  let termAnswer = { found: true, terminated: true, exited: true };
  let listenerAnswer = 'WS_LISTEN_SCAN_OK\n41000 4242\n41001 9999\n';
  const execFileImpl = async (file, args, options) => {
    const joined = args.join(' ');
    if (joined.includes('Get-NetTCPConnection')) return { stdout: listenerAnswer, stderr: '' };
    const mode = options.env.WS_CUTOVER_MODE;
    const answer = mode === 'exit-check' ? exitAnswer
      : mode === 'terminate' ? termAnswer : scripted.get(mode);
    return { stdout: JSON.stringify(answer) + '\n', stderr: '' };
  };
  const tools = createCutoverProcessTools({ platform: 'win32', execFileImpl, ownPid: 999999 });
  const snapshot = await tools.probe(4242);
  assert.equal(snapshot.imagePath, 'C:\\cache\\dashboard\\bin\\ws-mcp-dashboard.exe',
    'the published canonical winner is a valid daemon image');
  assert.deepEqual(await tools.terminate(snapshot), { ok: true, exited: true });
  termAnswer = { found: true, terminated: false, exited: false };
  assert.deepEqual(await tools.terminate(snapshot), { ok: false, exited: false },
    'TerminateProcess failure is checked, never reported as issued');
  termAnswer = { found: true, terminated: false, exited: true };
  assert.deepEqual(await tools.terminate(snapshot), { ok: false, exited: false },
    'exited without a successful TerminateProcess proves nothing');
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: false },
    'access denied is unknown, never death');
  exitAnswer = { found: false, error: 'invalid_parameter' };
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: true });
  exitAnswer = { found: true, exited: true };
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: true });
  exitAnswer = { found: true, mismatch: true, start_mismatch: true, exited: false };
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: true, mismatch: true },
    'a creation-time mismatch (reused pid) proves the captured instance is gone');
  exitAnswer = { found: true, mismatch: true, start_mismatch: false, exited: false };
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: false },
    'a file-hash/path mismatch alone never proves process death');
  assert.equal(await tools.listenerPid(41000), 4242);
  listenerAnswer = 'WS_LISTEN_SCAN_OK\n41000 4242\n41000 4242\n41001 9999\n';
  assert.equal(await tools.listenerPid(41000), 4242, 'same owner on two sockets is unambiguous');
  listenerAnswer = 'WS_LISTEN_SCAN_OK\n41000 4242\n41000 9999\n';
  assert.equal(await tools.listenerPid(41000), null, 'two distinct Windows owners prove nothing');
  assert.deepEqual(await tools.listenerStatus(41000), { state: 'unknown' });
  listenerAnswer = 'WS_LISTEN_SCAN_OK\n41001 9999\n';
  assert.deepEqual(await tools.listenerStatus(41000), { state: 'vacant' },
    'a successful enumeration without the port is positive vacancy');
  listenerAnswer = '';
  assert.deepEqual(await tools.listenerStatus(41000), { state: 'unknown' },
    'empty Windows output is never vacancy proof');
  assert.equal(await tools.listenerPid(0), null);
  assert.equal(await tools.listenerPid('41000; rm'), null);
});

test('POSIX seams: ESRCH or verified start mismatch is death; failures are not', async () => {
  let token = 'Mon Dec 21 22:25:00 2026';
  let killError = null;
  const kills = [];
  const execFileImpl = async (file, args) => {
    if (file === 'ps') return { stdout: token ? `  ${token}\n` : '  \n', stderr: '' };
    if (file === 'lsof' && args.some(arg => String(arg).includes('txt'))) {
      return { stdout: 'p4242\nftxt\nn/cache/stage/ws-mcp\n', stderr: '' };
    }
    if (file === 'lsof') return { stdout: 'p4242\nn127.0.0.1:41000 (LISTEN)\n', stderr: '' };
    throw new Error('unexpected');
  };
  const tools = createCutoverProcessTools({
    platform: 'darwin', execFileImpl, hashOfFile: () => HASH_A,
    fsImpl: { realpathSync: { native: p => p } },
    killImpl: (pid, signal) => {
      kills.push([pid, signal]);
      if (killError) throw Object.assign(new Error(killError), { code: killError });
    },
    ownPid: 999999,
  });
  const snapshot = await tools.probe(4242);
  assert.equal(snapshot.imageHash, HASH_A);
  assert.equal(await tools.listenerPid(41000), 4242);

  killError = 'ESRCH';
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: true });
  killError = 'EPERM';
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: false }, 'exists but not ours to signal');
  token = 'Mon Dec 21 23:59:59 2026';
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: true, mismatch: true },
    'pid reused by a new instance: the captured instance is gone');
  token = null;
  killError = null;
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: false },
    'an empty ps answer is failure, never death');
  assert.deepEqual(await tools.terminate(snapshot), { ok: false },
    'a missing ps line without ESRCH is not a gone proof either');
});

// ---- closed-listener stall (real Daemon, fake OS) ---------------------------
// daemon_runtime.go closes the listener as soon as graceful shutdown
// begins, then spends the teardown budget in agents/index/SQLite
// before removing the endpoint record (removeEndpointIfOwned runs
// near the end). A stall there presents exactly: graceful accepted,
// health gone, endpoint record unchanged, process alive, port vacant.

test('closed-listener stall: real Daemon graceful stop, listener closed, unchanged proof terminates the captured instance', async t => {
  const { state, daemon } = await world(t, { shutdownAllMode: 'stall', staleEndpoint: true });
  // The daemon accepted /shutdown/all: it closes its listener at
  // once (healthDown is set by the stall handler) but stays alive
  // in teardown with its endpoint record still in place.
  state.onShutdownAll = () => { state.listenerClosed = true; };
  const tools = fakeOs(state);
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => (state.healthDown ? null : daemon),
    reproveOwner: reproofFor(state, daemon),
  });
  assert.equal(outcome.kind, 'stopped');
  assert.equal(outcome.exited, true);
  assert.deepEqual(outcome.cutoverOwnerProof,
    { pid: 4242, version: '0.55.12', content_hash: HASH_A },
    'capture happened while the listener was still positively owned');
  assert.deepEqual(tools.calls.terminates.map(([, opts]) => opts), [{ force: false }]);
  assert.equal(state.requests.filter(r => r.path === '/shutdown').length, 0,
    'no authenticated upgrade request is invented without fresh health');
  assert.ok(logs.includes('cutover direct stop step=listener result=vacant'));
  assert.ok(logs.includes('cutover direct stop step=owner-reproof result=verified'));
  assert.ok(logs.includes('cutover direct stop step=process-verify result=verified'));
  assertNoSecrets(logs.join('\n'), state, 'closed-listener logs');
  assertNoSecrets(JSON.stringify(outcome), state, 'closed-listener outcome');
});

test('closed-listener stall with an endpoint change: reproof fails closed and nothing is terminated', async t => {
  const { state, daemon, record } = await world(t, { shutdownAllMode: 'stall' });
  state.onShutdownAll = () => { state.listenerClosed = true; record({ token: 'e'.repeat(64) }); };
  const tools = fakeOs(state);
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    verifyOwner: async () => (state.healthDown ? null : daemon),
    reproveOwner: reproofFor(state, daemon),
  });
  assert.equal(outcome.exited, false);
  assert.equal(tools.calls.terminates.length, 0,
    'vacancy never substitutes for the unchanged private endpoint record');
});

test('closed-listener stall with a floor commit: reproof fails closed and nothing is terminated', async t => {
  const { state, daemon } = await world(t, { shutdownAllMode: 'stall' });
  const floor = { committed: false };
  state.onShutdownAll = () => { state.listenerClosed = true; floor.committed = true; };
  const tools = fakeOs(state);
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    verifyOwner: async () => (state.healthDown ? null : daemon),
    reproveOwner: reproofFor(state, daemon, floor),
  });
  assert.equal(outcome.exited, false);
  assert.equal(tools.calls.terminates.length, 0,
    'vacancy never substitutes for the pre-cutover floor');
});

test('foreign rebind during the closed-listener stall: nothing is terminated', async t => {
  const { state, daemon } = await world(t, { shutdownAllMode: 'stall' });
  state.onShutdownAll = () => { state.listenerClosed = true; };
  const tools = fakeOs(state, {
    listenerStatus: async () => state.listenerClosed
      ? { state: 'owner', pid: 7777 } : { state: 'owner', pid: state.pid },
  });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => (state.healthDown ? null : daemon),
    reproveOwner: reproofFor(state, daemon),
  });
  assert.equal(outcome.exited, false);
  assert.equal(tools.calls.terminates.length, 0, 'a foreign process now owns the port: no kill');
  assert.ok(logs.includes('cutover direct stop step=listener result=foreign'));
  assertNoSecrets(logs.join('\n'), state, 'foreign rebind logs');
});

test('listener probe error during the closed-listener stall: nothing is terminated', async t => {
  const { state, daemon } = await world(t, { shutdownAllMode: 'stall', staleEndpoint: true });
  state.onShutdownAll = () => { state.listenerClosed = true; };
  const tools = fakeOs(state, {
    listenerStatus: async () => {
      if (state.listenerClosed) throw new Error('Bearer ' + state.token);
      return { state: 'owner', pid: state.pid };
    },
  });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => (state.healthDown ? null : daemon),
    reproveOwner: reproofFor(state, daemon),
  });
  assert.equal(outcome.exited, false);
  assert.equal(tools.calls.terminates.length, 0,
    'a failed listener probe is unknown, never read as vacancy');
  assert.ok(logs.includes('cutover direct stop step=listener result=unproven'));
  assertNoSecrets(logs.join('\n'), state, 'probe-error logs');
});

test('closed-listener escalation: endpoint changes after the first signal, the forced retry is never issued', async t => {
  const { state, daemon, record } = await world(t, { shutdownAllMode: 'stall', staleEndpoint: true });
  state.onShutdownAll = () => { state.listenerClosed = true; };
  const tools = fakeOs(state, {
    terminate: () => { record({ token: 'd'.repeat(64) }); return { ok: true }; },
  });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => (state.healthDown ? null : daemon),
    reproveOwner: reproofFor(state, daemon),
  });
  assert.equal(outcome.exited, false);
  assert.deepEqual(tools.calls.terminates.map(([, opts]) => opts), [{ force: false }],
    'only the first, pre-change termination was issued under the vacant allowance');
  assert.ok(logs.includes('cutover direct stop step=listener result=vacant'));
  assert.ok(logs.includes('cutover direct stop step=owner-reproof result=refused'));
  assertNoSecrets(logs.join('\n'), state, 'vacant escalation logs');
});
