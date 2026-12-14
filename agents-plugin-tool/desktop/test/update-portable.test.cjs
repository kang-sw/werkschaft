'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { EventEmitter, once } = require('node:events');
const { spawn } = require('node:child_process');
const { tmp } = require('./runtime-harness.cjs');
const { zipArchive, peExecutable } = require('./e1-fakes.cjs');
const portable = require('../electron/update-portable.cjs');
const { waitBudgetMs } = require('../../internal/wstestutil/js/testwait.cjs');

function archive({ marker = 'portable', exe = peExecutable() } = {}) {
  return zipArchive([{ name: 'Werkschaft/' }, { name: 'Werkschaft/werkschaft-desktop.exe', body: exe },
    { name: 'Werkschaft/resources/bundle-type', body: marker }]);
}

// Translate Windows separators to the host only at the filesystem boundary;
// production path decisions still run with path.win32 on Unix CI.
function windowsFs() {
  const calls = [];
  const native = value => typeof value === 'string' && process.platform !== 'win32' ? value.replace(/\\/g, '/') : value;
  const fsp = new Proxy(fs.promises, { get(target, key) {
    if (typeof target[key] !== 'function') return target[key];
    return (...args) => {
      calls.push(key);
      args[0] = native(args[0]);
      if (['rename', 'copyFile'].includes(key)) args[1] = native(args[1]);
      return target[key](...args);
    };
  } });
  return { fs: { ...fs, promises: fsp }, calls };
}

function spawnFake(calls, error) {
  return (file, args, options) => {
    calls.push({ file, args, options }); const child = new EventEmitter(); child.unref = () => {};
    setImmediate(() => child.emit(error ? 'error' : 'spawn', error)); return child;
  };
}

test('portable PE validation rejects wrong architecture and broken headers', () => {
  portable.validatePortableExe(peExecutable());
  for (const mutate of [b => b.writeUInt16LE(0x14c, 132), b => b.writeUInt32LE(0xffffffff, 60),
    b => b.writeUInt16LE(0x10b, 152), b => { b[128] = 0; }]) {
    const exe = peExecutable(); mutate(exe);
    assert.throws(() => portable.validatePortableExe(exe), /x64 PE/);
  }
  assert.throws(() => portable.validatePortableExe(Buffer.from('MZ')), /x64 PE/);
});

test('retention covers existing portable-data plus selected in-tree roots, leaving shared defaults outside swap', () => {
  const target = 'D:\\Apps\\Werkschaft';
  assert.deepEqual(portable.retainedRoots(target, ['C:\\Local\\dev.werkschaft.desktop', 'C:\\User\\.cache\\ws@kang-sw-devenv']), ['portable-data']);
  assert.deepEqual(portable.retainedRoots(target, [target + '\\custom\\cache', target + '\\portable-data\\userData']), ['portable-data', 'custom']);
  assert.throws(() => portable.retainedRoots(target, [target]), /install directory/);
  assert.equal(portable.windowsArguments(['a b', 'quote"x', 'slash\\']), '"a b" "quote\\"x" "slash\\\\"');
});

test('relative cache overrides are fixed to the selected location before relaunch changes cwd', () => {
  const env = { WS_CACHE_HOME: 'relative', USERPROFILE: 'C:\\User' };
  assert.equal(portable.handoffEnv(env, 'win32', 'D:\\Original').WS_CACHE_HOME, 'D:\\Original\\relative');
  assert.equal(portable.handoffEnv({ WS_CACHE_HOME: '\\Cache' }, 'win32', 'D:\\Original').WS_CACHE_HOME, 'D:\\Cache');
  assert.equal(portable.handoffEnv(env, 'linux', '/original').WS_CACHE_HOME, '/original/relative');
  assert.equal(env.WS_CACHE_HOME, 'relative', 'the current shell environment is unchanged');
  const absolute = { WS_CACHE_HOME: 'E:\\Cache' };
  assert.equal(portable.handoffEnv(absolute, 'win32', 'D:\\Original'), absolute);
});

test('handoff extracts beside install and launches detached PowerShell before any locked file is moved', async t => {
  const root = tmp(t, 'desktop-update-'), target = path.join(root, 'Apps with spaces'); fs.mkdirSync(target);
  const execPath = path.join(target, 'werkschaft-desktop.exe'); fs.writeFileSync(execPath, 'locked old executable');
  fs.mkdirSync(path.join(target, 'portable-data')); fs.writeFileSync(path.join(target, 'portable-data', 'profile'), 'keep');
  const shared = path.join(root, 'shared-cache'); fs.mkdirSync(shared); fs.writeFileSync(path.join(shared, 'session'), 'intact');
  const io = windowsFs(), calls = [], env = { SYSTEMROOT: 'C:\\Windows', WS_CACHE_HOME: path.win32.normalize(shared) };
  const result = await portable.installPortable({ bytes: archive(), execPath, env, fs: io.fs, spawn: spawnFake(calls),
    selectedData: [path.join(root, 'Local', 'dev.werkschaft.desktop'), shared], args: ['a b'] });
  assert.equal(path.dirname(result.plan.work), fs.realpathSync.native(root));
  assert.deepEqual(result.plan.retain, ['portable-data']);
  assert.equal(result.plan.pid, process.pid); assert.equal(result.plan.waitSeconds, 120);
  assert.equal(calls[0].file, 'C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe');
  assert.deepEqual(calls[0].args.slice(0, -1), ['-NoLogo', '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File']);
  assert.equal(calls[0].args.at(-1), result.helper);
  assert.equal(calls[0].options.detached, true); assert.equal(calls[0].options.windowsHide, true);
  assert.equal(calls[0].options.env.WS_CACHE_HOME, path.win32.normalize(shared));
  assert.equal(fs.readFileSync(execPath, 'utf8'), 'locked old executable');
  assert.equal(fs.readFileSync(path.join(target, 'portable-data/profile'), 'utf8'), 'keep');
  assert.equal(fs.readFileSync(path.join(shared, 'session'), 'utf8'), 'intact');
  assert.equal(io.calls.includes('rename'), false, 'no running-file swap or interactive retry loop');
  const script = fs.readFileSync(result.helper, 'utf8');
  assert.match(script, /WaitForExit\(\$p.waitSeconds \* 1000\)/);
  assert.match(script, /\[IO.File\]::Open.*'ReadWrite', 'None'/);
  assert.match(script, /\[DateTime\]::UtcNow -ge \$deadline/);
  assert.match(script, /\[IO.Directory\]::Move\(\$p.backup, \$p.target\)/);
  const encoded = /FromBase64String\('([^']+)'\)/.exec(script)[1];
  assert.deepEqual(JSON.parse(Buffer.from(encoded, 'base64')), result.plan, 'paths/arguments remain data, including spaces');
});

test('an explicit relative cache inside the install is retained at its original absolute location', async t => {
  const root = tmp(t, 'desktop-update-'), target = path.join(root, 'App'); fs.mkdirSync(target);
  const execPath = path.join(target, 'werkschaft-desktop.exe'); fs.writeFileSync(execPath, 'old');
  fs.mkdirSync(path.join(target, 'custom-cache')); fs.writeFileSync(path.join(target, 'custom-cache', 'session'), 'keep');
  const calls = [];
  const result = await portable.installPortable({ bytes: archive(), execPath, env: { WS_CACHE_HOME: 'custom-cache' },
    cwd: target, fs: windowsFs().fs, spawn: spawnFake(calls) });
  assert.deepEqual(result.plan.retain, ['portable-data', 'custom-cache']);
  assert.equal(calls[0].options.env.WS_CACHE_HOME, path.win32.resolve(target, 'custom-cache'));
  assert.equal(fs.readFileSync(path.join(target, 'custom-cache/session'), 'utf8'), 'keep');
});

test('invalid marker/exe/archive and helper-spawn failures leave old install and selected data untouched', async t => {
  for (const [bytes, spawnError, pattern] of [
    [archive({ marker: 'nsis' }), null, /portable marker/],
    [archive({ exe: Buffer.from('MZ') }), null, /x64 PE/],
    [zipArchive([{ name: 'Werkschaft/portable-data/profile', body: 'overwrite' }]), null, /portable-data/],
    [archive(), new Error('helper refused'), /helper refused/],
  ]) {
    const root = tmp(t, 'desktop-update-'), target = path.join(root, 'Installed'); fs.mkdirSync(target);
    const execPath = path.join(target, 'werkschaft-desktop.exe'); fs.writeFileSync(execPath, 'old');
    fs.mkdirSync(path.join(target, 'portable-data')); fs.writeFileSync(path.join(target, 'portable-data', 'profile'), 'keep');
    await assert.rejects(portable.installPortable({ bytes, execPath, env: {}, fs: windowsFs().fs, spawn: spawnFake([], spawnError) }), pattern);
    assert.deepEqual(fs.readdirSync(root), ['Installed']);
    assert.equal(fs.readFileSync(execPath, 'utf8'), 'old');
    assert.equal(fs.readFileSync(path.join(target, 'portable-data/profile'), 'utf8'), 'keep');
  }
});

test('native Windows helper waits for running exe, retains data, rolls back failed swap and relaunches',
  { skip: process.platform !== 'win32', timeout: waitBudgetMs() }, async t => {
    for (const failSwap of [false, true]) {
      const root = tmp(t, 'desktop-update-'), target = path.join(root, 'App with spaces'), work = path.join(root, 'update');
      fs.mkdirSync(target); fs.mkdirSync(work);
      const exe = path.join(target, 'werkschaft-desktop.exe'); fs.copyFileSync(process.execPath, exe);
      const staged = path.join(work, 'next'); fs.mkdirSync(staged);
      if (!failSwap) fs.copyFileSync(process.execPath, path.join(staged, 'werkschaft-desktop.exe'));
      fs.mkdirSync(path.join(target, 'portable-data')); fs.writeFileSync(path.join(target, 'portable-data/profile'), 'keep');
      fs.mkdirSync(path.join(target, 'custom')); fs.writeFileSync(path.join(target, 'custom', 'cache'), 'selected data');
      const cache = path.join(root, 'shared-cache'); fs.mkdirSync(cache); fs.writeFileSync(path.join(cache, 'session'), 'intact');
      const parent = spawn(exe, ['-e', "process.stdout.write('ready'); process.stdin.resume()"], { stdio: ['pipe', 'pipe', 'pipe'] });
      t.after(() => { parent.stdin.destroy(); parent.kill(); });
      await once(parent.stdout, 'data');
      const plan = { target, staged: failSwap ? path.join(work, 'missing') : staged, backup: path.join(work, 'previous'), work,
        pid: parent.pid, waitSeconds: 10, retain: ['portable-data', 'custom'],
        arguments: portable.windowsArguments(['-e', "require('node:fs').writeFileSync(process.env.WS_CACHE_HOME + '/launched', 'yes')"]) };
      const helper = path.join(work, 'swap.ps1'); fs.writeFileSync(helper, '\ufeff' + portable.portableScript(plan));
      const child = spawn('powershell.exe', ['-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', helper],
        { env: { ...process.env, WS_CACHE_HOME: cache }, stdio: 'pipe' });
      const finished = once(child, 'exit');
      // The real executable is still running when handoff is invoked. Its
      // process handle, not a filesystem polling assertion, gates the swap.
      assert.equal(parent.exitCode, null);
      parent.stdin.end(); await once(parent, 'exit');
      assert.equal((await finished)[0], failSwap ? 1 : 0);
      assert.equal(fs.readFileSync(path.join(target, 'portable-data/profile'), 'utf8'), 'keep');
      assert.equal(fs.readFileSync(path.join(target, 'custom/cache'), 'utf8'), 'selected data');
      assert.equal(fs.readFileSync(path.join(cache, 'session'), 'utf8'), 'intact');
      assert.equal(fs.readFileSync(path.join(cache, 'launched'), 'utf8'), 'yes');
      assert.equal(fs.existsSync(path.join(work, 'failure.txt')), failSwap);
    }
  });

test('rollback retries target evacuation before moving retained data out of the live install', () => {
  const script = portable.portableScript({});
  const rollback = script.slice(script.indexOf('if ($installed)'));
  const move = rollback.indexOf('[IO.Directory]::Move($p.target, $p.staged)');
  const retain = rollback.indexOf('foreach ($name in $retained)');
  assert.ok(move > 0 && retain > move);
  assert.match(rollback.slice(0, retain), /while \(\$true\)/);
  assert.match(rollback.slice(0, retain), /UtcNow -ge \$deadline/);
  assert.match(rollback.slice(retain), /Join-Path \$p.staged \$name/);
});

test('junction install and canonical selected cache retain the custom root', async t => {
  const root = tmp(t, 'desktop-junction-');
  const target = path.join(root, 'real'), alias = path.join(root, 'alias');
  fs.mkdirSync(target);
  fs.symlinkSync(target, alias, process.platform === 'win32' ? 'junction' : 'dir');
  fs.mkdirSync(path.join(target, 'custom'));
  const result = await portable.installPortable({ bytes: archive(),
    execPath: path.join(alias, 'werkschaft-desktop.exe'),
    selectedData: [fs.realpathSync.native(path.join(target, 'custom'))],
    env: { WS_CACHE_HOME: path.join(alias, 'custom') },
    fs: windowsFs().fs, spawn: spawnFake([]) });
  assert.equal(result.plan.target, fs.realpathSync.native(target));
  assert.deepEqual(result.plan.retain, ['portable-data', 'custom']);
});

test('native rollback preserves live data during a transient target lock and restores the old install',
  { skip: process.platform !== 'win32', timeout: waitBudgetMs() }, async t => {
    const root = tmp(t, 'desktop-rollback-'), target = path.join(root, 'App'), work = path.join(root, 'update');
    fs.mkdirSync(target); fs.mkdirSync(work);
    fs.copyFileSync(process.execPath, path.join(target, 'werkschaft-desktop.exe'));
    fs.mkdirSync(path.join(target, 'portable-data'));
    fs.writeFileSync(path.join(target, 'portable-data', 'profile'), 'keep');
    const staged = path.join(work, 'next'); fs.mkdirSync(staged);
    fs.copyFileSync(process.execPath, path.join(staged, 'werkschaft-desktop.exe'));
    const launched = path.join(root, 'launched');
    const plan = { target, staged, backup: path.join(work, 'previous'), work,
      pid: 2147483647, waitSeconds: 3, retain: ['portable-data'],
      arguments: portable.windowsArguments(['-e', "require('node:fs').writeFileSync(" + JSON.stringify(launched) + ", 'yes')"]) };
    const script = portable.portableScript(plan)
      .replace('  Launch-App\n} catch', "  throw 'fixture launch failure'\n} catch")
      .replace('[IO.Directory]::Move($p.target, $p.staged)',
        "if (-not $script:lockRetried) {\n" +
        "  if (-not (Test-Path -LiteralPath (Join-Path $p.target 'portable-data/profile'))) { exit 9 }\n" +
        "  $script:lockRetried = $true\n  throw 'fixture transient lock'\n}\n" +
        '[IO.Directory]::Move($p.target, $p.staged)');
    const helper = path.join(work, 'swap.ps1'); fs.writeFileSync(helper, '\ufeff' + script);
    const child = spawn('powershell.exe', ['-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', helper]);
    assert.equal((await once(child, 'exit'))[0], 1);
    assert.equal(fs.readFileSync(path.join(target, 'portable-data', 'profile'), 'utf8'), 'keep');
    assert.equal(fs.readFileSync(launched, 'utf8'), 'yes');
  });
