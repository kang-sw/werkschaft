'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { EventEmitter, once } = require('node:events');
const { PassThrough } = require('node:stream');
const cp = require('node:child_process');
const { tmp, manualClock } = require('./runtime-harness.cjs');
const { EXLOCK, hashFile, acquirePublisher, selectWindowsBinary } = require('../electron/daemon-publish.cjs');
const { launchCandidate, runStarter } = require('../electron/daemon-launch.cjs');
const { waitBudgetMs } = require('../../internal/wstestutil/js/testwait.cjs');
const timers = { setTimeout, clearTimeout };

function fixture(t) {
  const root = tmp(t, 'publish-');
  const bin = path.join(root, 'dashboard', 'bin');
  fs.mkdirSync(bin, { recursive: true });
  const binary = path.join(root, 'own.exe');
  fs.writeFileSync(binary, 'own verified build');
  return { root, bin, canonical: path.join(bin, 'ws-mcp-dashboard.exe'),
    candidate: { root, binary, binarySha256: hashFile(binary), configManifests: [] } };
}
function child() {
  const c = new EventEmitter();
  c.pid = 123; c.exitCode = null;
  c.stdin = new PassThrough(); c.stdout = new PassThrough(); c.stderr = new PassThrough();
  c.kill = () => { c.killed = true; };
  c.unref = () => { c.unrefed = true; };
  return c;
}

test('selection never publishes missing, corrupt or differing canonical bytes, regardless of stale identity', t => {
  const f = fixture(t);
  const before = fs.readdirSync(f.bin);
  assert.equal(selectWindowsBinary(f.candidate, f.bin, null), f.candidate.binary);
  assert.deepEqual(fs.readdirSync(f.bin), before, 'missing canonical stays missing');
  for (const bytes of ['', 'newer winner']) {
    fs.writeFileSync(f.canonical, bytes);
    for (const identity of [null, undefined, {}]) {
      assert.equal(selectWindowsBinary(f.candidate, f.bin, identity), f.candidate.binary);
      assert.equal(fs.readFileSync(f.canonical, 'utf8'), bytes);
    }
  }
  fs.copyFileSync(f.candidate.binary, f.canonical);
  assert.equal(selectWindowsBinary(f.candidate, f.bin, null), f.canonical);
});

test('Windows spawn uses canonical, holds publisher through identity, forwards progress, detaches at outcome', async t => {
  const f = fixture(t), c = child();
  fs.copyFileSync(f.candidate.binary, f.canonical);
  const clock = manualClock();
  let call;
  const progress = [];
  const started = launchCandidate({ candidate: f.candidate, cache: f.root, platform: 'win32',
    onProgress: p => progress.push(p),
    spawn(binary, args, options) { call = { binary, args, options }; return c; }, timers: clock.timers, now: clock.now });
  await Promise.resolve(); await Promise.resolve();
  assert.equal(call.binary, f.canonical);
  assert.equal(call.options.detached, true);
  assert.equal(call.options.env.WS_MCP_DAEMON_START_SERVE, '1');
  assert.equal(call.options.env.WS_MCP_DAEMON_START_PROGRESS, '1');
  const lock = path.join(f.bin, 'ws-mcp-dashboard.publish.lock');
  if (process.platform === 'win32') assert.throws(() => fs.openSync(lock, fs.constants.O_RDWR | EXLOCK), { code: 'EBUSY' });
  c.stdout.write('WS_EXECUTABLE_IDENTITY ' + f.candidate.binarySha256 + '\n');
  if (process.platform === 'win32') fs.closeSync(fs.openSync(lock, fs.constants.O_RDWR | EXLOCK));
  c.stdout.write('{"startup_progress":{"stage":"lock","seq":1,"total":7}}\n');
  c.stdout.write('{"startup_progress":{"stage":"agents","seq":4,"total":7}}\n');
  c.stdout.write('{"outcome":"started","pid":123,"port":1,"version":"0.55.6"}\n');
  assert.equal((await started).started, true);
  assert.deepEqual(progress, [
    { stage: 'lock', seq: 1, total: 7 },
    { stage: 'agents', seq: 4, total: 7 },
  ]);
  assert.equal(c.unrefed, true);
  assert.equal(c.killed, undefined);
  assert.equal(clock.pending().length, 0);
  assert.equal(c.stdout.destroyed, true);
});

test('Windows live differing build runs own candidate with opt-in', async t => {
  const f = fixture(t), c = child();
  fs.writeFileSync(f.canonical, 'another valid build');
  let binary;
  const promise = launchCandidate({ candidate: f.candidate, cache: f.root, identity: {}, platform: 'win32',
    spawn(b) { binary = b; setImmediate(() => c.emit('exit', 0)); return c; }, timers });
  c.stderr.end();
  assert.equal((await promise).started, true);
  assert.equal(binary, f.candidate.binary);
  assert.equal(fs.readFileSync(f.canonical, 'utf8'), 'another valid build');
});

test('timeout kills only the starter and releases publisher even without exit event', async () => {
  const c = child(), clock = manualClock();
  let released = 0;
  const p = runStarter({ spawn: () => c, binary: 'x', args: [], input: 'null', timers: clock.timers,
    timeoutMs: 100, expectedHash: 'abc', releasePublisher: () => { released++; } });
  await clock.fireNext();
  assert.equal((await p).started, false);
  assert.equal(c.killed, true);
  assert.equal(released, 1);
});

test('old starter JSON outcome without identity stays compatible', async () => {
  const c = child();
  const p = runStarter({ spawn: () => c, binary: 'old', input: 'null', timers });
  c.exitCode = 0;
  c.stdout.write('{"outcome":"running","pid":55,"port":2,"version":"old"}\n');
  assert.deepEqual({ ...(await p), stderr: '' }, { spawned: true, started: true, exitCode: 0, stderr: '' });
});

test('wrong identity kills child and releases publisher', async () => {
  const c = child(); let released = false;
  const p = runStarter({ spawn: () => c, input: 'null', timers, expectedHash: 'abc', releasePublisher: () => { released = true; } });
  c.stdout.write('WS_EXECUTABLE_IDENTITY wrong\n');
  assert.equal((await p).started, false);
  assert.equal(c.killed, true);
  assert.equal(released, true);
});

test('publisher contention uses the existing launch deadline', async () => {
  const clock = manualClock();
  let opens = 0;
  const p = acquirePublisher('unused', { timers: clock.timers, now: clock.now, deadline: clock.now() + 20,
    io: { mkdirSync() {}, openSync() { opens++; throw Object.assign(new Error('sharing'), { code: 'EBUSY' }); } } });
  await clock.fireNext(); await clock.fireNext();
  await assert.rejects(p, /deadline/);
  assert.equal(opens, 2);
});

// Same CreateFile share-mode-zero domain as Go AcquirePublisher; no Go build
// is necessary. PowerShell's FileStream(FileShare.None) calls CreateFileW.
test('native Windows UV_FS_O_EXLOCK interoperates with CreateFile share zero', { skip: process.platform !== 'win32' }, async t => {
  const f = fixture(t), lock = path.join(f.bin, 'ws-mcp-dashboard.publish.lock');
  const fd = fs.openSync(lock, fs.constants.O_CREAT | fs.constants.O_RDWR | EXLOCK);
  const script = "$ErrorActionPreference='Stop';try{$f=[IO.File]::Open($env:WS_TEST_PUBLISH_LOCK,[IO.FileMode]::OpenOrCreate,[IO.FileAccess]::ReadWrite,[IO.FileShare]::None);$f.Dispose();exit 0}catch{exit 32}";
  // Environment carries the path without PowerShell interpolation.
  const probe = () => cp.spawnSync('powershell.exe', ['-NoProfile', '-Command', script], { encoding: 'utf8', windowsHide: true, env: { ...process.env, WS_TEST_PUBLISH_LOCK: lock } });
  try { assert.equal(probe().status, 32); } finally { fs.closeSync(fd); }
  assert.equal(probe().status, 0);
});


test('real serving process returns at outcome, remains alive, and is never timed out', async t => {
  let serving;
  t.after(async () => {
    if (serving && serving.exitCode === null && serving.signalCode === null) {
      const exited = once(serving, 'exit');
      serving.kill();
      await exited;
    }
  });
  const clock = manualClock();
  const result = await runStarter({
    spawn(...args) { serving = cp.spawn(...args); return serving; },
    binary: process.execPath, args: ['-e', String.raw`process.stdin.resume();process.stdin.on('end',()=>{process.stdout.write('{"outcome":"started","pid":1,"port":2,"version":"test"}\n');setInterval(()=>{},1000)})`],
    env: process.env, input: 'null', timers: clock.timers,
  });
  assert.equal(result.started, true);
  assert.equal(result.exitCode, null);
  assert.equal(serving.killed, false);
  assert.equal(clock.pending().length, 0);
  process.kill(serving.pid, 0);
});


test('native Windows CreateFile share zero excludes Node EXLOCK until close', { skip: process.platform !== 'win32', timeout: waitBudgetMs() }, async t => {
  const f = fixture(t), lock = path.join(f.bin, 'ws-mcp-dashboard.publish.lock');
  const script = "$ErrorActionPreference='Stop';$f=[IO.File]::Open($env:WS_TEST_PUBLISH_LOCK,[IO.FileMode]::OpenOrCreate,[IO.FileAccess]::ReadWrite,[IO.FileShare]::None);[Console]::WriteLine('held');[Console]::ReadLine()|Out-Null;$f.Dispose()";
  const holder = cp.spawn('powershell.exe', ['-NoProfile', '-Command', script], {
    windowsHide: true, env: { ...process.env, WS_TEST_PUBLISH_LOCK: lock }, stdio: ['pipe', 'pipe', 'pipe'],
  });
  t.after(async () => {
    if (holder.exitCode === null && holder.signalCode === null) {
      const exited = once(holder, 'exit');
      holder.kill(); await exited;
    }
  });
  const [held] = await once(holder.stdout, 'data');
  assert.match(held.toString(), /held/);
  assert.throws(() => fs.openSync(lock, fs.constants.O_RDWR | EXLOCK), { code: 'EBUSY' });
  const exited = once(holder, 'exit');
  holder.stdin.end('\n');
  assert.equal((await exited)[0], 0);
  fs.closeSync(fs.openSync(lock, fs.constants.O_RDWR | EXLOCK));
});

test('native Windows: winner publishes while Electron waits, then loser enters Go without publisher ownership', { skip: process.platform !== 'win32' }, async t => {
  const f = fixture(t), c = child(), clock = manualClock();
  const lock = path.join(f.bin, 'ws-mcp-dashboard.publish.lock');
  let fd = fs.openSync(lock, fs.constants.O_CREAT | fs.constants.O_RDWR | EXLOCK);
  t.after(() => { if (fd !== null) fs.closeSync(fd); });
  let spawned = false;
  const result = launchCandidate({ candidate: f.candidate, cache: f.root, identity: null, platform: 'win32',
    timers: clock.timers, now: clock.now,
    spawn(binary) {
      spawned = true;
      assert.equal(binary, f.candidate.binary);
      assert.equal(fs.readFileSync(f.canonical, 'utf8'), 'newer starter B');
      fs.closeSync(fs.openSync(lock, fs.constants.O_RDWR | EXLOCK));
      return c;
    } });
  assert.equal(clock.pending().length, 1, 'A reached publisher contention');
  assert.equal(spawned, false);
  fs.writeFileSync(f.canonical, 'newer starter B');
  fs.closeSync(fd); fd = null;
  await clock.fireNext();
  assert.equal(spawned, true);
  c.stdout.write('{"outcome":"running"}\n');
  assert.equal((await result).started, true);
  assert.equal(fs.readFileSync(f.canonical, 'utf8'), 'newer starter B');
  assert.equal(clock.pending().length, 0);
});
