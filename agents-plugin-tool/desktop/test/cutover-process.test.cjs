'use strict';
// One-step direct cutover stop (cutover-process.cjs): frozen 0.55.x wire
// shapes drive the graceful/upgrade/PID-fallback sequence against fake
// daemons and injected process tools. No real process is ever probed or
// signalled here; every termination assertion goes through the fake.
const test = require('node:test');
const assert = require('node:assert/strict');
const { classifyFullStop } = require('../electron/daemon-endpoint.cjs');
const { ownerProofFromHealth } = require('../electron/remote-lock-rescue.cjs');
const {
  normalizeSnapshot, snapshotMatches, parsePsStartToken, parseLsofTxt,
  parseWindowsProbeJson, parseWindowsListenerPids, parseLsofListenerPid,
  parseSsListenerPid, createCutoverProcessTools, stopPriorDaemonDirect,
  WINDOWS_SCRIPT, windowsListenerScript,
  WINDOWS_EXEC_TIMEOUT_MS, WINDOWS_TERMINATE_EXEC_TIMEOUT_MS, WINDOWS_TERMINATE_WAIT_MS,
} = require('../electron/cutover-process.cjs');

const SECRET = 'SECRET_TOKEN';
const HASH_7 = '7'.repeat(64);
const HASH_12 = 'a'.repeat(64);
const HASH_13 = 'b'.repeat(64);
const CONTAINMENT = profile =>
  `the locked job's containment domain is not proven empty: remote profile "${profile}" cleanup is not durably recorded`;

// Frozen 0.55.12-style 409 remaining items: Info fields serialize
// protocol/started_at/restart_safe at zero, pid omitted at zero, and the
// session blob carries capability material that must never be logged.
function frozen409Body() {
  return {
    shutting_down: false, stopped: [],
    remaining: [{
      id: 'gc-pass1', attached: false, protocol: 0, started_at: 0, restart_safe: false,
      session: { kind: 'exec', cancel_token: SECRET, cancel_address: 'SECRET_ADDRESS' },
      lock_domain: '11111111-1111-4111-8111-111111111111',
      error: CONTAINMENT('builder-1'),
    }],
  };
}

function frozenDaemon({ pid = 4242, version, contentHash, allStatus, allBody, exitOnAll = false,
  exitOnUpgrade = true, upgradeError = null }) {
  const calls = { shutdownAll: 0, shutdown: [], inspect: 0, resume: 0 };
  const daemon = {
    version,
    endpoint: { pid, port: 41000 },
    contentHash,
    exited: false,
    calls,
    async fullStop() {
      calls.shutdownAll++;
      if (exitOnAll) daemon.exited = true;
      return classifyFullStop(allStatus, Buffer.from(JSON.stringify(allBody)));
    },
    async shutdown(meta) {
      calls.shutdown.push(meta);
      if (upgradeError) throw upgradeError;
      if (exitOnUpgrade) daemon.exited = true;
    },
    async waitStopped() { return daemon.exited; },
    async cutoverOwnerProof() {
      return ownerProofFromHealth({ pid, version, contentHash });
    },
    async inspectRemoteRescue() { calls.inspect++; throw new Error('cutover must not inspect rescue'); },
    async resumeRemoteRescue() { calls.resume++; throw new Error('cutover must not resume rescue'); },
  };
  return daemon;
}

function fakeTools({ snapshot = null, probeQueue = null, onTerminate = null, ownPid = 999999 } = {}) {
  const calls = { probes: [], terminates: [], listeners: [] };
  const queue = probeQueue ? [...probeQueue] : null;
  return {
    ownPid,
    calls,
    async probe(pid) {
      calls.probes.push(pid);
      return queue ? (queue.length > 1 ? queue.shift() : queue[0]) : snapshot;
    },
    async listenerPid(port) {
      calls.listeners.push(port);
      if (port !== 41000) return null;
      const bound = queue ? queue[0] : snapshot;
      return bound ? bound.pid : 4242;
    },
    async exitStatus() { return { gone: false }; },
    async terminate(snap, opts) {
      calls.terminates.push([snap, opts]);
      if (onTerminate) return onTerminate(snap, opts);
      return { ok: true };
    },
  };
}

function assertNoSecrets(text, label) {
  for (const secret of [SECRET, 'SECRET_ADDRESS', 'SECRET_COOKIE', 'Bearer']) {
    assert.equal(text.includes(secret), false, `${label}: leaked ${secret}`);
  }
}

const SNAPSHOT = pid => ({
  pid, startToken: 'Mon Dec 21 22:25:00 2026',
  imagePath: '/cache/ws@kang-sw-devenv/daemon-stages/stage/ws-mcp',
  imageHash: HASH_12,
});

// ---- pure snapshot/probe parsing -------------------------------------------

test('normalizeSnapshot binds only the daemon image with a full hash', async () => {
  assert.deepEqual(normalizeSnapshot(SNAPSHOT(4242)), SNAPSHOT(4242));
  assert.equal(normalizeSnapshot({ ...SNAPSHOT(4242), imagePath: '/usr/local/bin/node' }), null,
    'a non-daemon image is never a killable snapshot');
  assert.equal(normalizeSnapshot({ ...SNAPSHOT(4242), imageHash: 'A'.repeat(64) }), null,
    'uppercase hash rejected');
  assert.equal(normalizeSnapshot({ ...SNAPSHOT(4242), pid: 1 }), null, 'pid 1 rejected');
  assert.equal(normalizeSnapshot({ ...SNAPSHOT(4242), startToken: '' }), null);
  assert.equal(normalizeSnapshot(null), null);
  const win = SNAPSHOT(4242);
  assert.equal(snapshotMatches(win, { ...win }), true);
  assert.equal(snapshotMatches(win, { ...win, startToken: 'other' }), false, 'reused pid: new start token');
  assert.equal(snapshotMatches(win, { ...win, imageHash: HASH_13 }), false, 'different image bytes');
  assert.equal(snapshotMatches(win, { ...win, pid: 4243 }), false);
  assert.equal(snapshotMatches(win, null), false);
});

test('POSIX probe output parsers are opaque-token based', async () => {
  assert.equal(parsePsStartToken('  Mon Dec 21 22:25:00 2026 \n'), 'Mon Dec 21 22:25:00 2026');
  assert.equal(parsePsStartToken('2026-12-21T13:25:00\n'), '2026-12-21T13:25:00');
  assert.equal(parsePsStartToken('  \n'), null);
  assert.equal(parsePsStartToken(''), null);
  const lsof = ['p4242', 'ftxt', 'n/usr/lib/libSystem.dylib', 'ftxt',
    'n/cache/ws@x/daemon-stages/s/ws-mcp', 'ftxt', 'n/usr/share/locale/x'].join('\n');
  assert.equal(parseLsofTxt(lsof), '/cache/ws@x/daemon-stages/s/ws-mcp');
  assert.equal(parseLsofTxt('p1\nftxt\nn/bin/bash\n'), null, 'no daemon image mapped');
  assert.equal(parseWindowsProbeJson('noise\n{"found":false}\n').found, false);
  assert.equal(parseWindowsProbeJson('not json'), null);
  assert.equal(parseWindowsProbeJson(''), null);
});

// ---- frozen wire sequences ---------------------------------------------------

test('frozen 0.55.12: /shutdown/all 202 stops gracefully, proof captured, nothing else attempted', async () => {
  const daemon = frozenDaemon({ version: '0.55.12', contentHash: HASH_12,
    allStatus: 202, allBody: { shutting_down: true, stopped: [], remaining: [] }, exitOnAll: true });
  const tools = fakeTools({ snapshot: SNAPSHOT(4242) });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => daemon,
  });
  assert.deepEqual(outcome, { kind: 'stopped', exited: true, successor: null, message: null,
    cutoverOwnerProof: { pid: 4242, version: '0.55.12', content_hash: HASH_12 } });
  assert.equal(daemon.calls.shutdown.length, 0, 'no /shutdown fallback after a clean stop');
  assert.equal(tools.calls.terminates.length, 0);
  assert.equal(daemon.calls.inspect + daemon.calls.resume, 0, 'no rescue snapshot dance on cutover');
  assert.ok(logs.includes('cutover direct stop step=proof result=captured'));
  assertNoSecrets(logs.join('\n'), 'graceful logs');
});

test('frozen 0.55.7: no /shutdown/all route (404) falls back to /shutdown upgrade', async () => {
  const daemon = frozenDaemon({ version: '0.55.7', contentHash: HASH_7,
    allStatus: 404, allBody: { error: 'not found' } });
  const tools = fakeTools({ snapshot: { ...SNAPSHOT(4242), imageHash: HASH_7 } });
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.kind, 'stopped');
  assert.equal(outcome.exited, true);
  assert.deepEqual(outcome.cutoverOwnerProof, { pid: 4242, version: '0.55.7', content_hash: HASH_7 });
  assert.deepEqual(daemon.calls.shutdown, [{ callerVersion: '0.56.0', intent: 'upgrade' }]);
  assert.equal(tools.calls.terminates.length, 0);
});

test('frozen 0.55.12: 409 incomplete falls back to /shutdown upgrade, secrets never logged', async () => {
  const daemon = frozenDaemon({ version: '0.55.12', contentHash: HASH_12,
    allStatus: 409, allBody: frozen409Body() });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools: fakeTools({}), log: line => logs.push(line),
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.kind, 'stopped');
  assert.deepEqual(outcome.cutoverOwnerProof, { pid: 4242, version: '0.55.12', content_hash: HASH_12 });
  assert.deepEqual(daemon.calls.shutdown, [{ callerVersion: '0.56.0', intent: 'upgrade' }]);
  assert.ok(logs.includes('cutover direct stop step=shutdown-all result=incomplete'));
  assertNoSecrets(logs.join('\n'), '409 logs');
  assertNoSecrets(JSON.stringify(outcome), '409 outcome');
});

test('frozen 0.55.13-dev: 409 falls back to /shutdown upgrade and the proof normalizes to 0.55.13', async () => {
  const daemon = frozenDaemon({ version: '0.55.13-dev', contentHash: HASH_13,
    allStatus: 409, allBody: frozen409Body() });
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0-canary.4', tools: fakeTools({}), log: () => {},
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.kind, 'stopped');
  assert.deepEqual(outcome.cutoverOwnerProof, { pid: 4242, version: '0.55.13', content_hash: HASH_13 });
  assert.deepEqual(daemon.calls.shutdown, [{ callerVersion: '0.56.0-canary.4', intent: 'upgrade' }]);
});

// ---- verified PID termination fallback ----------------------------------------

test('stall after both graceful steps: verified instance is terminated once and exit is bounded-verified', async () => {
  const daemon = frozenDaemon({ version: '0.55.12', contentHash: HASH_12,
    allStatus: 202, allBody: { shutting_down: true, stopped: [], remaining: [] },
    exitOnAll: false, exitOnUpgrade: false });
  const snapshot = SNAPSHOT(4242);
  const tools = fakeTools({ snapshot, onTerminate: () => { daemon.exited = true; return { ok: true }; } });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.kind, 'stopped');
  assert.equal(outcome.exited, true);
  assert.deepEqual(outcome.cutoverOwnerProof, { pid: 4242, version: '0.55.12', content_hash: HASH_12 });
  assert.equal(tools.calls.terminates.length, 1);
  assert.deepEqual(tools.calls.terminates[0][0], snapshot);
  assert.deepEqual(tools.calls.terminates[0][1], { force: false });
  assert.ok(logs.includes('cutover direct stop step=process-verify result=verified'));
  assert.ok(logs.includes('cutover direct stop step=process-terminate result=issued'));
});

test('reused pid (start token changed): termination is refused and the outcome stays failed', async () => {
  const daemon = frozenDaemon({ version: '0.55.12', contentHash: HASH_12,
    allStatus: 202, allBody: { shutting_down: true, stopped: [], remaining: [] },
    exitOnAll: false, exitOnUpgrade: false });
  const captured = SNAPSHOT(4242);
  const reused = { ...captured, startToken: 'Mon Dec 21 23:01:02 2026' };
  const tools = fakeTools({ probeQueue: [captured, reused] });
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    verifyOwner: async () => daemon,
  });
  assert.deepEqual(outcome, { kind: 'stopped', exited: false, successor: null });
  assert.equal(tools.calls.terminates.length, 0, 'a reused pid is never signalled');
});

test('unrelated image (hash differs from the authenticated proof): termination refused', async () => {
  const daemon = frozenDaemon({ version: '0.55.12', contentHash: HASH_12,
    allStatus: 409, allBody: frozen409Body(), exitOnUpgrade: false });
  const other = { ...SNAPSHOT(4242), imageHash: HASH_13 };
  const tools = fakeTools({ probeQueue: [other] });
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.kind, 'incomplete');
  assert.equal(outcome.exited, false);
  assert.equal(tools.calls.terminates.length, 0);
});

test('endpoint identity changed before termination: termination refused', async () => {
  const daemon = frozenDaemon({ version: '0.55.12', contentHash: HASH_12,
    allStatus: 202, allBody: { shutting_down: true, stopped: [], remaining: [] },
    exitOnAll: false, exitOnUpgrade: false });
  const tools = fakeTools({ snapshot: SNAPSHOT(4242) });
  let checks = 0;
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    // First recheck (before /shutdown) still binds; the termination
    // recheck finds a different/absent endpoint.
    verifyOwner: async () => (++checks === 1 ? daemon : null),
  });
  assert.equal(outcome.exited, false);
  assert.equal(tools.calls.terminates.length, 0, 'no kill when the listener no longer binds to the proof');
});

test('the shell\'s own pid is never a termination target', async () => {
  const daemon = frozenDaemon({ pid: 777, version: '0.55.12', contentHash: HASH_12,
    allStatus: 202, allBody: { shutting_down: true, stopped: [], remaining: [] },
    exitOnAll: false, exitOnUpgrade: false });
  const tools = fakeTools({ snapshot: SNAPSHOT(777), ownPid: 777 });
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.exited, false);
  assert.equal(tools.calls.terminates.length, 0);
});

test('no provable owner proof: graceful stop still works, PID fallback stays unavailable', async () => {
  const stalled = frozenDaemon({ version: '0.55.12', contentHash: 'z'.repeat(64),
    allStatus: 202, allBody: { shutting_down: true, stopped: [], remaining: [] },
    exitOnAll: false, exitOnUpgrade: false });
  const tools = fakeTools({ snapshot: SNAPSHOT(4242) });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon: stalled, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => stalled,
  });
  assert.deepEqual(outcome, { kind: 'stopped', exited: false, successor: null },
    'no proof field is invented');
  assert.equal(tools.calls.terminates.length, 0, 'image-hash binding requires the proof');
  assert.ok(logs.includes('cutover direct stop step=proof result=unavailable'));
  assert.ok(logs.includes('cutover direct stop step=process-terminate result=unverified'));
});

test('secret-bearing thrown errors never reach logs or the outcome', async () => {
  const daemon = frozenDaemon({ version: '0.55.12', contentHash: HASH_12,
    allStatus: 500, allBody: { error: `Bearer ${SECRET}` },
    exitOnUpgrade: false,
    upgradeError: new Error(`Bearer ${SECRET} Cookie: ws_session=SECRET_COOKIE`) });
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools: fakeTools({}), log: line => logs.push(line),
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.kind, 'unknown');
  assert.equal(outcome.exited, false);
  assertNoSecrets(logs.join('\n'), 'error logs');
  assertNoSecrets(JSON.stringify(outcome), 'error outcome');
  assert.ok(logs.includes('cutover direct stop step=shutdown-upgrade result=refused'));
});

// ---- default OS tools (injected exec) ------------------------------------------

test('Windows tools: probe parses the script JSON; terminate verifies against the same handle script', async () => {
  const calls = [];
  const execFileImpl = async (file, args, options) => {
    calls.push({ file, args, env: options.env });
    if (options.env.WS_CUTOVER_MODE === 'terminate') {
      return { stdout: '{"found":true,"terminated":true,"exited":true}\n', stderr: '' };
    }
    return { stdout: JSON.stringify({ found: true, pid: 4242, start_token: '133000000000000000',
      image_path: 'C:\\cache\\ws-mcp.exe', image_hash: HASH_12 }) + '\n', stderr: '' };
  };
  const tools = createCutoverProcessTools({ platform: 'win32', execFileImpl, ownPid: 999999 });
  const snapshot = await tools.probe(4242);
  assert.deepEqual(snapshot, { pid: 4242, startToken: '133000000000000000',
    imagePath: 'C:\\cache\\ws-mcp.exe', imageHash: HASH_12 });
  assert.ok(calls[0].args.includes('-Command'));
  assert.deepEqual(await tools.terminate(snapshot), { ok: true, exited: true });
  const termEnv = calls[1].env;
  assert.equal(termEnv.WS_CUTOVER_MODE, 'terminate');
  assert.equal(termEnv.WS_CUTOVER_EXPECTED_START_TOKEN, '133000000000000000');
  assert.equal(termEnv.WS_CUTOVER_EXPECTED_IMAGE_HASH, HASH_12);
  assert.ok(calls[1].args.join(' ').includes('TerminateProcess'), 'one script holds the verified handle');
  assert.equal(await tools.probe(0), null, 'invalid pid never spawns a probe');
});

test('POSIX tools: start token is re-probed immediately before the signal', async () => {
  const kills = [];
  let token = 'Mon Dec 21 22:25:00 2026';
  const execFileImpl = async (file, args) => {
    if (file === 'ps') return { stdout: `  ${token}\n`, stderr: '' };
    if (file === 'lsof') return { stdout: 'p4242\nftxt\nn/cache/stage/ws-mcp\n', stderr: '' };
    throw new Error('unexpected');
  };
  const tools = createCutoverProcessTools({
    platform: 'darwin', execFileImpl,
    hashOfFile: () => HASH_12,
    fsImpl: { realpathSync: { native: p => p } },
    killImpl: (pid, signal) => kills.push([pid, signal]),
    ownPid: 999999,
  });
  const snapshot = await tools.probe(4242);
  assert.deepEqual(snapshot, { pid: 4242, startToken: token,
    imagePath: '/cache/stage/ws-mcp', imageHash: HASH_12 });
  assert.deepEqual(await tools.terminate(snapshot), { ok: true });
  assert.deepEqual(kills, [[4242, 'SIGTERM']]);
  token = 'Mon Dec 21 23:59:59 2026';
  assert.deepEqual(await tools.terminate(snapshot, { force: true }), { ok: false, mismatch: true });
  assert.deepEqual(kills, [[4242, 'SIGTERM']], 'a changed instance is never signalled, even forced');
});

// ---- single-owner listener rule ---------------------------------------------

test('listener parsers require one distinct owner across all listeners (no first-row-wins)', async () => {
  const lsofTwo = ['p4242', 'n127.0.0.1:41000 (LISTEN)',
    'p9999', 'n127.0.0.1:41000 (LISTEN)'].join('\n');
  assert.equal(parseLsofListenerPid(lsofTwo, 41000), null, 'two lsof owners prove nothing');
  const lsofSame = ['p4242', 'n127.0.0.1:41000 (LISTEN)',
    'p4242', 'n[::1]:41000 (LISTEN)'].join('\n');
  assert.equal(parseLsofListenerPid(lsofSame, 41000), 4242, 'the same owner twice is unambiguous');
  const ssTwo = [
    'LISTEN 0 4096 127.0.0.1:41000 0.0.0.0:* users:(("ws-mcp",pid=4242,fd=3))',
    'LISTEN 0 4096 127.0.0.1:41000 0.0.0.0:* users:(("other",pid=9999,fd=3))',
  ].join('\n');
  assert.equal(parseSsListenerPid(ssTwo, 41000), null, 'two ss owners prove nothing');
  assert.equal(parseSsListenerPid(
    'LISTEN 0 4096 127.0.0.1:41000 0.0.0.0:*', 41000), null,
    'a matching ss line without a readable pid proves nothing');
  const ssSame = [
    'LISTEN 0 4096 127.0.0.1:41000 0.0.0.0:* users:(("ws-mcp",pid=4242,fd=3))',
    'LISTEN 0 4096 [::1]:41000 [::]:* users:(("ws-mcp",pid=4242,fd=4))',
  ].join('\n');
  assert.equal(parseSsListenerPid(ssSame, 41000), 4242);
  assert.deepEqual(parseWindowsListenerPids('4242\n4242\n'), [4242]);
  assert.deepEqual(parseWindowsListenerPids('4242\n9999\n'), [4242, 9999]);
  assert.equal(parseWindowsListenerPids('not-a-pid\n'), null);
  const script = windowsListenerScript(41000);
  assert.ok(!script.includes('-First'), 'the Windows listener script selects no first row');
  assert.ok(script.includes('OwningProcess'));
});

// ---- Windows script validation (fake answers only, no real pids) ------------

test('Windows seams: exit-check SYNCHRONIZE, immediate Win32 error, checked terminate, exec budget', async () => {
  assert.ok(WINDOWS_SCRIPT.includes('Marshal.GetLastWin32Error()'),
    'the error is captured immediately inside the C# wrapper');
  assert.ok(WINDOWS_SCRIPT.includes('OpenProcessChecked'));
  assert.ok(WINDOWS_SCRIPT.includes('[DllImport("kernel32.dll", SetLastError=true)] public static extern IntPtr OpenProcess'),
    'OpenProcess is declared SetLastError=true');
  assert.ok(!WINDOWS_SCRIPT.includes('[WsCutoverProcessNative]::GetLastError()'),
    'PowerShell never calls the raw GetLastError P/Invoke');
  assert.ok(WINDOWS_SCRIPT.includes("if ($mode -eq 'exit-check') { $access = [uint32](0x1000 -bor 0x00100000) }"),
    'exit-check requests SYNCHRONIZE (0x00100000) for WaitForSingleObject');
  assert.ok(WINDOWS_SCRIPT.includes('$terminated = [WsCutoverProcessNative]::TerminateProcess($handle, 1)'));
  assert.ok(WINDOWS_SCRIPT.includes('if (-not $terminated)'),
    'a failed TerminateProcess stops before the wait/verdict');
  assert.ok(WINDOWS_SCRIPT.includes('start_mismatch = $startMismatch'),
    'creation-time mismatch is reported separately from image/hash mismatch');
  assert.equal(WINDOWS_TERMINATE_EXEC_TIMEOUT_MS,
    WINDOWS_EXEC_TIMEOUT_MS + WINDOWS_TERMINATE_WAIT_MS,
    'the terminate exec budget covers startup/hash plus the in-script wait');

  const calls = [];
  let exitAnswer = { found: true, exited: false };
  let termAnswer = { found: true, terminated: true, exited: true };
  let listenerAnswer = '4242\n';
  const execFileImpl = async (file, args, options) => {
    calls.push({ file, args, options });
    if (args.join(' ').includes('Get-NetTCPConnection')) return { stdout: listenerAnswer, stderr: '' };
    const mode = options.env.WS_CUTOVER_MODE;
    const answer = mode === 'terminate' ? termAnswer
      : mode === 'exit-check' ? exitAnswer
      : { found: true, pid: 4242, start_token: '133000000000000000',
        image_path: 'C:\\cache\\ws-mcp.exe', image_hash: HASH_12 };
    return { stdout: JSON.stringify(answer) + '\n', stderr: '' };
  };
  const tools = createCutoverProcessTools({ platform: 'win32', execFileImpl, ownPid: 999999 });
  const snapshot = await tools.probe(4242);
  const probeCall = calls.find(call => call.options.env.WS_CUTOVER_MODE === 'probe');
  assert.equal(probeCall.options.timeout, WINDOWS_EXEC_TIMEOUT_MS,
    'probe exec budget covers PowerShell startup and hashing');
  assert.deepEqual(await tools.terminate(snapshot), { ok: true, exited: true });
  const termCall = calls.find(call => call.options.env.WS_CUTOVER_MODE === 'terminate');
  assert.equal(termCall.options.timeout, WINDOWS_TERMINATE_EXEC_TIMEOUT_MS);
  assert.ok(termCall.options.timeout > WINDOWS_TERMINATE_WAIT_MS,
    'the 10s in-script wait fits inside the exec budget with startup room');
  termAnswer = { found: true, terminated: false, exited: false };
  assert.deepEqual(await tools.terminate(snapshot), { ok: false, exited: false },
    'TerminateProcess failure is not an issued termination');
  termAnswer = { found: true, terminated: false, exited: true };
  assert.deepEqual(await tools.terminate(snapshot), { ok: false, exited: false },
    'exited requires a successful TerminateProcess first');

  exitAnswer = { found: true, mismatch: true, start_mismatch: true, exited: false };
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: true, mismatch: true },
    'only a creation-time mismatch proves the captured instance is gone');
  exitAnswer = { found: true, mismatch: true, start_mismatch: false, exited: false };
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: false },
    'a file-hash/path mismatch alone is never process death');
  exitAnswer = { found: false, error: 'invalid_parameter' };
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: true },
    'an explicit invalid-parameter open proves there is no such pid');
  exitAnswer = { found: true, exited: true };
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: true },
    'a signalled handle (WAIT_OBJECT_0) proves death');
  exitAnswer = { found: true, exited: false };
  assert.deepEqual(await tools.exitStatus(snapshot), { gone: false });

  listenerAnswer = '4242\n9999\n';
  assert.equal(await tools.listenerPid(41000), null, 'two Windows owners prove nothing');
  listenerAnswer = '4242\n4242\n';
  assert.equal(await tools.listenerPid(41000), 4242, 'one Windows owner across sockets is unambiguous');
});

// ---- endpoint replacement during the wait -----------------------------------

test('endpoint replaced during the exit wait is not trusted while the captured instance lives', async () => {
  const daemon = frozenDaemon({ version: '0.55.12', contentHash: HASH_12,
    allStatus: 202, allBody: { shutting_down: true, stopped: [], remaining: [] },
    exitOnAll: true, exitOnUpgrade: true });
  let alive = true;
  let replaced = false;
  daemon.endpointReplaced = () => replaced;
  // The endpoint wait itself reports success, but the record is
  // replaced underneath it (a successor took over the endpoint).
  daemon.waitStopped = async () => { replaced = true; return true; };
  const tools = fakeTools({ snapshot: SNAPSHOT(4242),
    onTerminate: () => { alive = false; daemon.exited = true; return { ok: true }; } });
  tools.exitStatus = async () => ({ gone: !alive });
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    verifyOwner: async () => daemon,
  });
  assert.equal(outcome.kind, 'stopped');
  assert.equal(daemon.calls.shutdown.length, 1,
    'the graceful endpoint wait was refused, so the upgrade fallback ran');
  assert.equal(tools.calls.terminates.length, 1,
    'a successful endpoint wait over a living captured instance is never trusted');
});

// ---- reproof after slow OS rechecks -----------------------------------------

test('reproof flipping during the slow listener recheck refuses the first signal', async () => {
  const daemon = frozenDaemon({ version: '0.55.12', contentHash: HASH_12,
    allStatus: 202, allBody: { shutting_down: true, stopped: [], remaining: [] },
    exitOnAll: false, exitOnUpgrade: false });
  const tools = fakeTools({ snapshot: SNAPSHOT(4242) });
  let flipped = false;
  let listenerCalls = 0;
  const originalListener = tools.listenerPid;
  tools.listenerPid = async port => {
    listenerCalls++;
    const pid = await originalListener(port);
    if (listenerCalls >= 2) flipped = true;
    return pid;
  };
  const logs = [];
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: line => logs.push(line),
    verifyOwner: async () => null,
    reproveOwner: async () => !flipped,
  });
  assert.equal(outcome.exited, false);
  assert.equal(tools.calls.terminates.length, 0,
    'the floor/endpoint reproof is rechecked after the slow listener query, immediately before the signal');
  assert.ok(logs.includes('cutover direct stop step=owner-reproof result=refused'));
});

test('escalation: reproof flipping during the fresh-instance recheck blocks the forced retry', async () => {
  const daemon = frozenDaemon({ version: '0.55.12', contentHash: HASH_12,
    allStatus: 202, allBody: { shutting_down: true, stopped: [], remaining: [] },
    exitOnAll: false, exitOnUpgrade: false });
  const tools = fakeTools({ snapshot: SNAPSHOT(4242),
    onTerminate: () => ({ ok: true }) });
  let flipped = false;
  let listenerCalls = 0;
  const originalListener = tools.listenerPid;
  tools.listenerPid = async port => {
    listenerCalls++;
    const pid = await originalListener(port);
    if (listenerCalls >= 3) flipped = true;
    return pid;
  };
  const outcome = await stopPriorDaemonDirect({
    daemon, callerVersion: '0.56.0', tools, log: () => {},
    verifyOwner: async () => null,
    reproveOwner: async () => !flipped,
  });
  assert.equal(outcome.exited, false);
  assert.deepEqual(tools.calls.terminates.map(([, opts]) => opts), [{ force: false }],
    'only the first signal was issued; the forced retry needs a post-recheck reproof');
});
