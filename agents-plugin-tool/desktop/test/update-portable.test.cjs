'use strict';
// Portable installation up to the point where the app quits, over real
// temporary trees. A fake PowerShell plays the helper's side of the handshake;
// the native Windows tests at the end run the real one.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { EventEmitter, once } = require('node:events');
const { spawn } = require('node:child_process');
const { tmp } = require('./runtime-harness.cjs');
const { zipArchive, peExecutable } = require('./e1-fakes.cjs');
const portable = require('../electron/update-portable.cjs');
const { probeProcess } = require('../electron/portable-process.cjs');
const { OWNED, BOOT_NONCE, PortableError, attemptPaths } = require('../electron/portable-contract.cjs');
const { waitBudgetMs, waitUntil } = require('../../internal/wstestutil/js/testwait.cjs');

const EXE = 'werkschaft-desktop.exe', MARKER = 'resources/bundle-type';
const OLD = [EXE, MARKER, OWNED, 'locales/en-US.pak'];
const NEW = [EXE, MARKER, OWNED, 'resources/app/main.cjs'];
const PARENT = 4000, HELPER = 5000, CREATED = '134115264000000001';
const at = (root, rel) => path.join(root, ...rel.split('/'));
const json = file => JSON.parse(fs.readFileSync(file, 'utf8'));
const content = (files, rel, bodies) => bodies[rel] ??
  (rel === OWNED ? JSON.stringify({ version: 1, files }) : rel === MARKER ? 'portable' : rel);

function put(root, rel, data) {
  fs.mkdirSync(path.dirname(at(root, rel)), { recursive: true });
  fs.writeFileSync(at(root, rel), data);
}

const archive = (files = NEW, bodies = {}) => zipArchive(files.map(rel =>
  ({ name: `Werkschaft/${rel}`, body: content(files, rel, { [EXE]: peExecutable(), ...bodies }) })));

function snapshot(root) {
  return fs.readdirSync(root, { recursive: true, withFileTypes: true }).map(entry => {
    const file = path.join(entry.parentPath, entry.name);
    return `${path.relative(root, file)}:${entry.isFile() ? fs.readFileSync(file, 'base64') : ''}`;
  }).sort();
}

// Time passes only while the code under test sleeps.
function fakeClock() {
  const clock = { time: 1_000_000, now: () => clock.time,
    sleep: ms => { clock.time += ms; return new Promise(resolve => setImmediate(resolve)); } };
  return clock;
}

// An installed app plus a fake Windows. `helper` runs when the bootstrap is
// spawned and gets { plan, publish, child }; by default it starts and is ready.
function world(t, { helper = ready(), bodies = {} } = {}) {
  const root = fs.realpathSync.native(tmp(t, 'desktop-update-'));
  const target = path.join(root, 'App [1] $x'), userData = path.join(root, 'user');
  for (const rel of OLD) put(target, rel, content(OLD, rel, bodies));
  put(target, 'notes.txt', 'mine');
  put(target, 'portable-data/profile', 'keep');
  fs.mkdirSync(userData);
  const w = { root, target, userData, clock: fakeClock(), spawns: [], live: new Set([PARENT]), killed: 0, before: snapshot(target) };
  w.spawn = (file, args, options) => {
    const child = Object.assign(new EventEmitter(), { pid: 6000, kill() { w.killed++; child.emit('exit', null); child.emit('close'); } });
    w.spawns.push({ file, args, options });
    setImmediate(() => {
      const work = options.env.WERKSCHAFT_PORTABLE_WORK;
      helper({ w, child, work, plan: json(path.join(work, 'plan.json')),
        publish: (name, value) => fs.writeFileSync(path.join(work, name), JSON.stringify(value)),
        end: (code = 0) => { child.emit('exit', code); child.emit('close'); } });
    });
    return child;
  };
  w.processKill = pid => { if (!w.live.has(pid)) throw Object.assign(new Error('gone'), { code: 'ESRCH' }); };
  w.install = (extra = {}) => portable.installPortable({ bytes: archive(), execPath: path.join(target, EXE), userData, pid: PARENT,
    env: { SYSTEMROOT: 'C:\\Windows' }, outgoing: '1.0.0', incoming: '1.1.0', cwd: root,
    spawn: w.spawn, processKill: w.processKill, clock: w.clock, ...extra });
  w.works = () => fs.readdirSync(root).filter(name => name.startsWith('.Werkschaft.'));
  w.records = () => fs.readdirSync(userData, { recursive: true, withFileTypes: true }).filter(entry => entry.isFile()).map(entry => entry.name).sort();
  w.assertUntouched = () => assert.deepEqual(snapshot(target), w.before);
  w.assertNoTrace = () => {
    w.assertUntouched();
    assert.deepEqual(w.works(), []);
    assert.deepEqual(w.records(), []);
  };
  return w;
}

const helperBinding = plan => ({ nonce: plan.nonce, target: plan.target, outgoing: plan.outgoing, incoming: plan.incoming,
  work: plan.work, pid: HELPER, created: CREATED });
const started = ({ w, plan, publish, end }) => {
  w.live.add(HELPER);
  publish('helper.json', { nonce: plan.nonce, pid: HELPER, created: CREATED });
  end();
};
const ready = (extra = {}) => context => {
  started(context);
  context.publish('ready.json', { ...helperBinding(context.plan), holders: [], problem: null, ...extra });
};

const refused = (reason, problem) => error => {
  assert.ok(error instanceof PortableError, error.stack);
  assert.equal(error.reason, reason, JSON.stringify(error.details));
  if (problem) assert.match(error.details.problem, problem);
  return true;
};

test('portable PE validation rejects wrong architecture and broken headers', () => {
  portable.validatePortableExe(peExecutable());
  for (const mutate of [b => b.writeUInt16LE(0x14c, 132), b => b.writeUInt32LE(0xffffffff, 60),
    b => b.writeUInt16LE(0x10b, 152), b => { b[128] = 0; }]) {
    const exe = peExecutable(); mutate(exe);
    assert.throws(() => portable.validatePortableExe(exe), /x64 PE/);
  }
  assert.throws(() => portable.validatePortableExe(Buffer.from('MZ')), /x64 PE/);
});

test('relaunch arguments survive Windows command line splitting', () => {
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

test('the daemon stops only after extraction and before the helper, and only commit publishes the attempt', async t => {
  const w = world(t);
  let drains = 0;
  const handoff = await w.install({ args: ['a b'], beforeHandoff: async () => {
    drains++;
    assert.equal(w.spawns.length, 0);
    assert.deepEqual(w.records(), []);
    const [work] = w.works();
    assert.equal(fs.readFileSync(path.join(w.root, work, 'unpacked', 'Werkschaft', 'resources', 'app', 'main.cjs'), 'utf8'), 'resources/app/main.cjs');
  } });
  assert.equal(drains, 1);
  const { work, records, helper } = attemptPaths(w.target, w.userData, handoff.plan.nonce);
  const bound = helperBinding(handoff.plan);
  assert.equal(handoff.helper, helper);
  assert.deepEqual(handoff.binding, bound);
  assert.deepEqual(json(path.join(work, 'plan.json')), handoff.plan);
  assert.equal(handoff.plan.arguments, '"a b"');
  assert.deepEqual(json(path.join(work, 'attempt.json')), { ...bound, state: 'pending', oldFiles: OLD, newFiles: NEW });
  assert.ok(!fs.existsSync(path.join(work, 'commit.json')));
  assert.ok(!fs.existsSync(path.join(records, 'attempt.json')));
  w.assertUntouched();

  assert.equal(handoff.commit(), undefined);
  assert.deepEqual(json(path.join(work, 'commit.json')), bound);
  assert.deepEqual(fs.readFileSync(path.join(records, 'attempt.json')), fs.readFileSync(path.join(work, 'attempt.json')));
  assert.throws(() => handoff.commit(), refused('handshake'));
  assert.equal(await handoff.cancel(), false, 'a committed update can no longer be cancelled');
  assert.ok(!fs.existsSync(path.join(work, 'cancel.json')));
  w.assertUntouched();
});

test('the bootstrap is attached and piped, and no path reaches a command line', async t => {
  const w = world(t);
  const { plan } = await w.install({ env: { SYSTEMROOT: 'C:\\Windows', [BOOT_NONCE]: 'previous', KEEP: '1' } });
  const [{ file, args, options }] = w.spawns;
  assert.equal(file, 'C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe');
  assert.ok(!options.detached);
  assert.deepEqual(options.stdio, ['ignore', 'pipe', 'pipe']);
  assert.equal(options.windowsHide, true);
  assert.equal(options.cwd, w.root, 'a working directory inside the install would lock it');
  assert.deepEqual(options.env, { SYSTEMROOT: 'C:\\Windows', KEEP: '1', WERKSCHAFT_PORTABLE_WORK: plan.work });
  for (const value of [w.root, plan.nonce]) assert.ok(!args.join(' ').includes(value));
  assert.ok(!fs.readFileSync(path.join(plan.work, 'recover.cmd'), 'utf8').includes(w.root));
});

test('an update that cannot be installed is refused before the daemon stops', async t => {
  const cases = [
    ['failed', /ZIP/, () => ({ bytes: Buffer.from('not a zip') })],
    ['failed', /x64 PE/, () => ({ bytes: archive(NEW, { [EXE]: 'MZ' }) })],
    ['failed', /portable marker/, () => ({ bytes: archive(NEW, { [MARKER]: 'nsis' }) })],
    ['failed', /portable-data/, () => ({ bytes: archive([...NEW, 'portable-data/profile']) })],
    ['ownership', null, () => ({ bytes: archive(NEW, { [OWNED]: '{}' }) })],
    ['collision', null, () => ({ bytes: archive([...NEW, 'notes.txt']) })],
    ['data', null, w => ({ selectedData: [path.join(w.target, 'resources')] })],
    ['writable', /too long/, () => ({ bytes: archive([...NEW, `${'d'.repeat(120)}/${'f'.repeat(120)}`]) })],
    ['mixed', null, w => { put(w.target, 'uninstall.exe', ''); w.before = snapshot(w.target); }],
  ];
  for (const [reason, problem, arrange] of cases) {
    const w = world(t);
    const extra = arrange(w);
    await assert.rejects(w.install({ ...extra, beforeHandoff: async () => assert.fail('must not stop the daemon') }), refused(reason, problem));
    assert.equal(w.spawns.length, 0, reason);
    w.assertNoTrace();
  }
});

test('a refused drain, or a file that appears while draining, leaves nothing behind', async t => {
  for (const [reason, beforeHandoff] of [
    ['drain', async () => { throw new PortableError('drain'); }],
    ['failed', async () => { throw new Error('unexpected'); }],
    ['collision', async w => { put(w.target, 'resources/app/main.cjs', 'mine'); w.before = snapshot(w.target); }],
  ]) {
    const w = world(t);
    await assert.rejects(w.install({ beforeHandoff: () => beforeHandoff(w) }), refused(reason));
    assert.equal(w.spawns.length, 0);
    w.assertNoTrace();
  }
});

test('a helper that never started is a handshake failure with nothing left behind', async t => {
  const missing = world(t);
  await assert.rejects(missing.install({ spawn: () => { throw new Error('spawn refused'); } }), refused('handshake', /spawn refused/));
  missing.assertNoTrace();
  const absent = world(t);
  await assert.rejects(absent.install({ spawn: () => {
    const child = new EventEmitter();
    setImmediate(() => child.emit('error', new Error('ENOENT powershell')));
    return child;
  } }), refused('handshake', /ENOENT powershell/));
  absent.assertNoTrace();
  const blocked = world(t, { helper: ({ end }) => end(3) });
  await assert.rejects(blocked.install(), refused('handshake', /exit 3/));
  blocked.assertNoTrace();
});

test('a bootstrap that hangs is stopped, and a helper it still started finds the cancellation', async t => {
  const w = world(t, { helper: () => {} });
  let kept;
  await assert.rejects(w.install(), error => { kept = error.details.kept; return refused('handshake', /Timed out/)(error); });
  assert.equal(w.killed, 1);
  assert.deepEqual(w.works(), [path.basename(kept)], 'an unidentified helper may still be starting');
  assert.ok(fs.existsSync(path.join(kept, 'cancel.json')));
  assert.ok(!fs.existsSync(path.join(kept, 'commit.json')));
  w.assertUntouched();
});

test('a helper that exits before it is ready fails fast and is cleaned up', async t => {
  const w = world(t, { helper: context => { started(context); w.live.delete(HELPER); } });
  const begun = w.clock.now();
  await assert.rejects(w.install(), refused('handshake', /exited/));
  assert.ok(w.clock.now() - begun < 5_000);
  w.assertNoTrace();
});

test('a helper that is never ready is cancelled, and its files stay while it may be running', async t => {
  const w = world(t, { helper: context => {
    // The later identity probe finds the same process still there.
    if (w.spawns.length === 1) started(context);
  } });
  const spawnHelper = w.spawn;
  const answer = created => (file, args, options) => {
    if (options.env.WERKSCHAFT_PORTABLE_WORK) return spawnHelper(file, args, options);
    const child = Object.assign(new EventEmitter(), { pid: 6001, stdout: new EventEmitter(), stderr: new EventEmitter(), kill() {} });
    setImmediate(() => { child.stdout.emit('data', `${created}\r\n`); child.emit('exit', 0); child.emit('close'); });
    return child;
  };
  let kept;
  await assert.rejects(w.install({ spawn: answer(CREATED) }), error => { kept = error.details.kept; return refused('handshake', /not get ready/)(error); });
  assert.ok(fs.existsSync(path.join(kept, 'cancel.json')));
  assert.ok(!fs.existsSync(path.join(kept, 'commit.json')));
  assert.ok(!w.records().includes('attempt.json'), 'an attempt that was never committed is not an interrupted update');
  w.assertUntouched();

  fs.rmSync(kept, { recursive: true });
  fs.rmSync(path.join(w.userData, 'portable-updates'), { recursive: true });
  w.spawns.length = 0;
  await assert.rejects(w.install({ spawn: answer('1') }), refused('handshake'));
  w.assertNoTrace();
});

test('an answer from another helper or with a reported problem is not ready', async t => {
  for (const [extra, problem] of [[{ nonce: 'f'.repeat(32) }, /another update/], [{ created: '1' }, /another update/],
    [{ holders: null }, /another update/], [{ problem: 'access denied' }, /access denied/]]) {
    const w = world(t, { helper: context => {
      ready(extra)(context);
      w.live.delete(HELPER);
    } });
    await assert.rejects(w.install(), refused('handshake', problem));
    w.assertNoTrace();
  }
});

test('a process that holds application files is named, while the app and its own processes are not', async t => {
  const holders = [{ pid: PARENT, name: 'werkschaft-desktop' }, { pid: 4001, name: 'werkschaft-desktop' }, { pid: 4002, name: 'werkschaft-desktop' }];
  const own = world(t, { helper: ready({ holders }) });
  // 4002 is an app process that started after the helper was given its plan.
  let asked = 0;
  const handoff = await own.install({ updaterPids: () => (asked++ ? [4001, 4002] : [4001]) });
  assert.deepEqual(handoff.plan.ignore, [4001]);

  const pi = { pid: 4100, name: 'pi-host' };
  const w = world(t, { helper: context => {
    ready({ holders: [...holders, pi] })(context);
    w.live.delete(HELPER);
  } });
  await assert.rejects(w.install({ updaterPids: () => [4001, 4002] }), error => {
    assert.equal(error.details.name, pi.name);
    assert.equal(error.details.pid, pi.pid);
    return refused('blocked')(error);
  });
  w.assertNoTrace();
});

test('commit refuses when the helper is gone or about to give up, and cancel then removes the attempt', async t => {
  for (const [spoil, problem] of [[w => w.live.delete(HELPER), /exited/], [w => { w.clock.time += 61_000; }, /give up/]]) {
    const w = world(t);
    const handoff = await w.install();
    spoil(w);
    assert.throws(() => handoff.commit(), refused('handshake', problem));
    assert.ok(!fs.existsSync(path.join(handoff.plan.work, 'commit.json')));
    assert.throws(() => handoff.commit(), refused('handshake'));
    w.live.delete(HELPER);
    assert.equal(await handoff.cancel(), true);
    w.assertNoTrace();
  }
});

test('a commit that cannot be written leaves no attempt that looks interrupted', async t => {
  const w = world(t);
  const io = { ...fs, renameSync(from, to) {
    if (path.basename(to) === 'commit.json') throw new Error('disk error');
    fs.renameSync(from, to);
  } };
  const handoff = await w.install({ fs: io });
  assert.throws(() => handoff.commit(), refused('failed', /disk error/));
  w.live.delete(HELPER);
  assert.equal(await handoff.cancel(), true);
  w.assertNoTrace();
});

test('cancelling before commit makes a later commit impossible', async t => {
  const w = world(t);
  const handoff = await w.install();
  const cancelled = handoff.cancel();
  assert.throws(() => handoff.commit(), refused('handshake'));
  w.live.delete(HELPER);
  assert.equal(await cancelled, true);
  w.assertNoTrace();
});

test('an install reached through a link is updated at its real location', async t => {
  const w = world(t), alias = path.join(w.root, 'alias');
  fs.symlinkSync(w.target, alias, process.platform === 'win32' ? 'junction' : 'dir');
  const { plan } = await w.install({ execPath: path.join(alias, EXE) });
  assert.equal(plan.target, w.target);
  assert.equal(path.dirname(plan.work), w.root);
});

test('probeProcess tells a process from a reused id and never guesses', async () => {
  const identity = { pid: HELPER, created: CREATED };
  const alive = () => {}, calls = [];
  const answers = (stdout, code = 0) => (file, args, options) => {
    calls.push(options.env);
    const child = Object.assign(new EventEmitter(), { pid: 1, stdout: new EventEmitter(), stderr: new EventEmitter(), kill() { child.emit('exit', null); } });
    if (stdout !== null) setImmediate(() => { child.stdout.emit('data', stdout); child.emit('exit', code); child.emit('close'); });
    return child;
  };
  const probe = (processKill, spawnFake, value = identity) => probeProcess(value, { env: {}, processKill, spawn: spawnFake, clock: fakeClock() });
  const throws = code => () => { throw Object.assign(new Error(code), { code }); };
  assert.equal(await probe(throws('ESRCH'), () => assert.fail('no process needed')), 'gone');
  assert.equal(await probe(alive, answers(`${CREATED}\r\n`)), 'alive');
  assert.equal(calls[0].WERKSCHAFT_PORTABLE_PID, String(HELPER));
  assert.equal(await probe(alive, answers('134115264000000002\r\n')), 'gone');
  assert.equal(await probe(alive, answers('gone\r\n')), 'gone');
  assert.equal(await probe(throws('EPERM'), answers('', 1)), 'unknown');
  assert.equal(await probe(alive, answers('')), 'unknown');
  assert.equal(await probe(alive, answers(null)), 'unknown', 'a probe that hangs is stopped');
  assert.equal(await probe(alive, throws('ENOENT')), 'unknown');
  for (const value of [null, {}, { pid: 0, created: CREATED }, { pid: HELPER, created: 'x' }]) {
    assert.equal(await probe(alive, () => assert.fail('invalid identity')), 'unknown', JSON.stringify(value));
  }
});

// --- native Windows: the real bootstrap, helper and recovery ---

const WINDOWS = { skip: process.platform !== 'win32', timeout: waitBudgetMs() };

// The installed "app" is node.exe. As the outgoing app it installs the update,
// commits and exits. Relaunched with `args`, it reports which version ran.
async function nativeUpdate(t, { failNew = false } = {}) {
  const node = fs.readFileSync(process.execPath);
  const w = world(t, { bodies: { [EXE]: node } });
  put(w.target, 'resources/mine.txt', 'mine');
  put(w.target, 'custom/cache', 'selected data');
  const files = { zip: path.join(w.root, 'update.zip'), out: path.join(w.root, 'out.json'), app: path.join(w.root, 'app.cjs'), driver: path.join(w.root, 'driver.cjs') };
  fs.writeFileSync(files.zip, archive(NEW, { [EXE]: node }));
  fs.writeFileSync(files.app, `const fs = require('node:fs'), path = require('node:path');
    const updated = fs.existsSync(path.join(path.dirname(process.execPath), 'resources', 'app', 'main.cjs'));
    fs.writeFileSync(path.join(__dirname, updated ? 'new.json' : 'old.json'),
      JSON.stringify({ nonce: process.env.${BOOT_NONCE} ?? null, cache: process.env.WS_CACHE_HOME, cwd: process.cwd() }));
    process.exit(updated && ${failNew} ? 3 : 0);`);
  const options = { execPath: path.join(w.target, EXE), userData: w.userData, outgoing: '1.0.0', incoming: '1.1.0', args: [files.app], waitSeconds: 60 };
  fs.writeFileSync(files.driver, `const fs = require('node:fs');
    require(${JSON.stringify(require.resolve('../electron/update-portable.cjs'))})
      .installPortable({ ...${JSON.stringify(options)}, bytes: fs.readFileSync(${JSON.stringify(files.zip)}) })
      .then(({ plan, commit }) => { fs.writeFileSync(${JSON.stringify(files.out)}, JSON.stringify(plan)); commit(); process.exit(0); })
      .catch(error => { console.error(error.reason, error.details); process.exit(1); });`);
  const app = spawn(path.join(w.target, EXE), [files.driver],
    { cwd: w.target, env: { ...process.env, WS_CACHE_HOME: 'custom' }, stdio: ['ignore', 'ignore', 'inherit'] });
  assert.equal((await once(app, 'exit'))[0], 0);
  const plan = json(files.out);
  const record = name => path.join(plan.records, name);
  const terminal = failNew ? 'failure.json' : 'launched.json';
  await waitUntil(`the helper to write ${terminal}`, () => ({ ok: fs.existsSync(record(terminal)),
    detail: fs.existsSync(record('helper.log')) ? fs.readFileSync(record('helper.log'), 'utf8') : 'no helper.log' }));
  w.assertUserFiles = () => {
    assert.equal(fs.readFileSync(at(w.target, 'notes.txt'), 'utf8'), 'mine');
    assert.equal(fs.readFileSync(at(w.target, 'resources/mine.txt'), 'utf8'), 'mine');
    assert.equal(fs.readFileSync(at(w.target, 'portable-data/profile'), 'utf8'), 'keep');
    assert.equal(fs.readFileSync(at(w.target, 'custom/cache'), 'utf8'), 'selected data');
  };
  w.assertOldVersion = () => {
    assert.ok(fs.existsSync(at(w.target, 'locales/en-US.pak')));
    assert.ok(!fs.existsSync(at(w.target, 'resources/app')));
    assert.deepEqual(json(at(w.target, OWNED)).files, OLD);
    w.assertUserFiles();
  };
  return { w, plan, record };
}

test('native Windows: the app exits, only owned files are swapped, and recovery restores them', WINDOWS, async t => {
  const { w, plan, record } = await nativeUpdate(t);
  const attempt = json(record('attempt.json'));
  const bound = Object.fromEntries(['nonce', 'target', 'outgoing', 'incoming', 'work', 'pid', 'created'].map(key => [key, attempt[key]]));
  assert.deepEqual(json(record('launched.json')), bound);
  assert.deepEqual(json(path.join(w.root, 'new.json')), { nonce: plan.nonce, cache: path.join(w.target, 'custom'), cwd: w.target });
  assert.ok(fs.existsSync(at(w.target, 'resources/app/main.cjs')));
  assert.ok(!fs.existsSync(at(w.target, 'locales')), 'an emptied owned directory is removed');
  assert.ok(fs.existsSync(path.join(plan.work, 'previous', 'locales', 'en-US.pak')), 'the backup stays until the new version is healthy');
  w.assertUserFiles();
  for (let run = 0; run < 2; run++) { // recovery may be repeated
    const recovery = spawn('cmd.exe', ['/d', '/c', 'recover.cmd'], { cwd: plan.work, stdio: ['ignore', 'pipe', 'inherit'] });
    let output = '';
    recovery.stdout.on('data', chunk => { output += chunk; });
    await once(recovery, 'close');
    assert.ok(fs.existsSync(record('failure.json')), output);
    w.assertOldVersion();
  }
  assert.deepEqual(json(record('failure.json')), { ...bound, reason: 'failed' });
  assert.ok(!fs.existsSync(record('launched.json')));
});

test('native Windows: a new version that fails at once is rolled back and the old one starts', WINDOWS, async t => {
  const { w, plan, record } = await nativeUpdate(t, { failNew: true });
  assert.equal(json(record('failure.json')).reason, 'failed');
  assert.ok(!fs.existsSync(record('launched.json')));
  assert.equal(json(path.join(w.root, 'new.json')).nonce, plan.nonce);
  await waitUntil('the old version to start again', () => fs.existsSync(path.join(w.root, 'old.json')));
  await waitUntil('its report to be complete', () => { try { return json(path.join(w.root, 'old.json')).nonce === null; } catch { return false; } });
  w.assertOldVersion();
});
