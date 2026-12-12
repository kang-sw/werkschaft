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

test('publication selects equal, missing, differing offline and differing live builds', t => {
  const f = fixture(t);
  assert.equal(selectWindowsBinary(f.candidate, f.bin, null), f.canonical);
  const io = { ...fs, copyFileSync() { assert.fail('equal build copied'); } };
  assert.equal(selectWindowsBinary(f.candidate, f.bin, {}, undefined, io), f.canonical);
  fs.writeFileSync(f.canonical, 'other build');
  assert.equal(selectWindowsBinary(f.candidate, f.bin, {}), f.candidate.binary);
  assert.equal(fs.readFileSync(f.canonical, 'utf8'), 'other build');
  assert.equal(selectWindowsBinary(f.candidate, f.bin, null), f.canonical);
  assert.equal(hashFile(f.canonical), f.candidate.binarySha256);
  assert.deepEqual(fs.readdirSync(f.bin), ['ws-mcp-dashboard.exe']);
});

test('rename-aside follows Go naming, rollback preserves previous bytes', t => {
  const f = fixture(t);
  fs.writeFileSync(f.canonical, 'previous');
  let aside;
  const io = { ...fs, renameSync(from, to) {
    if (from === f.canonical) { aside = to; return fs.renameSync(from, to); }
    if (to === f.canonical && from !== aside) throw new Error('publish refused');
    return fs.renameSync(from, to);
  } };
  assert.throws(() => selectWindowsBinary(f.candidate, f.bin, null, undefined, io), /publish refused/);
  assert.match(path.basename(aside), /^ws-mcp-dashboard\.exe\.ws-mcp-dashboard\..+\.tmp\.old$/);
  assert.equal(fs.readFileSync(f.canonical, 'utf8'), 'previous');
});

test('source corruption fails before modifying canonical', t => {
  const f = fixture(t);
  fs.writeFileSync(f.canonical, 'previous');
  fs.writeFileSync(f.candidate.binary, 'tampered');
  assert.throws(() => selectWindowsBinary(f.candidate, f.bin, null), /hash mismatch/);
  assert.equal(fs.readFileSync(f.canonical, 'utf8'), 'previous');
});

test('Windows spawn uses canonical, holds publisher through identity, detaches at outcome', async t => {
  const f = fixture(t), c = child();
  const clock = manualClock();
  let call;
  const started = launchCandidate({ candidate: f.candidate, cache: f.root, platform: 'win32',
    spawn(binary, args, options) { call = { binary, args, options }; return c; }, timers: clock.timers, now: clock.now });
  await Promise.resolve(); await Promise.resolve();
  assert.equal(call.binary, f.canonical);
  assert.equal(call.options.detached, true);
  assert.equal(call.options.env.WS_MCP_DAEMON_START_SERVE, '1');
  const lock = path.join(f.bin, 'ws-mcp-dashboard.publish.lock');
  if (process.platform === 'win32') assert.throws(() => fs.openSync(lock, fs.constants.O_RDWR | EXLOCK), { code: 'EBUSY' });
  c.stdout.write('WS_EXECUTABLE_IDENTITY ' + f.candidate.binarySha256 + '\n');
  if (process.platform === 'win32') fs.closeSync(fs.openSync(lock, fs.constants.O_RDWR | EXLOCK));
  c.stdout.write('{"outcome":"started","pid":123,"port":1,"version":"0.55.6"}\n');
  assert.equal((await started).started, true);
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


test('publication reports undeletable asides and leaves them for Go cleanup', t => {
  const f = fixture(t), logs = [];
  fs.writeFileSync(f.canonical, 'old running image');
  const io = { ...fs, unlinkSync(file) {
    if (file.endsWith('.tmp.old')) throw Object.assign(new Error('mapped image'), { code: 'EACCES' });
    fs.unlinkSync(file);
  } };
  selectWindowsBinary(f.candidate, f.bin, null, line => logs.push(line), io);
  const asides = fs.readdirSync(f.bin).filter(name => name.endsWith('.tmp.old'));
  assert.equal(asides.length, 1);
  assert.equal(logs.length, 1);
  assert.match(logs[0], /retained executable aside .*mapped image/);
  assert.equal(hashFile(f.canonical), f.candidate.binarySha256);
});

test('native Windows CreateFile share zero excludes Node EXLOCK until close', { skip: process.platform !== 'win32', timeout: 15000 }, async t => {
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
