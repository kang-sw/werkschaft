'use strict';
// Startup maintenance of portable updates over real temporary trees. Attempts
// are made by the production installPortable, so their files have the real
// shape; the test then plays the Windows helper's part.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { EventEmitter } = require('node:events');
const { tmp } = require('./runtime-harness.cjs');
const { zipArchive, peExecutable } = require('./e1-fakes.cjs');
const { installPortable } = require('../electron/update-portable.cjs');
const { startPortableMaintenance } = require('../electron/portable-sweep.cjs');
const { OWNED, attemptPaths } = require('../electron/portable-contract.cjs');

const EXE = 'werkschaft-desktop.exe', MARKER = 'resources/bundle-type';
const OLD = [EXE, MARKER, OWNED, 'locales/en-US.pak'];
const NEW = [EXE, MARKER, OWNED, 'resources/app/main.cjs'];
const PARENT = 4000, HELPER = 5000, CREATED = '134115264000000001';
const at = (root, rel) => path.join(root, ...rel.split('/'));
const json = file => JSON.parse(fs.readFileSync(file, 'utf8'));
const coded = code => Object.assign(new Error(code), { code });

function put(root, rel, data) {
  fs.mkdirSync(path.dirname(at(root, rel)), { recursive: true });
  fs.writeFileSync(at(root, rel), data);
}

const body = (files, rel) => (rel === OWNED ? JSON.stringify({ version: 1, files }) : rel === MARKER ? 'portable' : rel === EXE ? peExecutable() : rel);

function move(from, to, rel) {
  fs.mkdirSync(path.dirname(at(to, rel)), { recursive: true });
  fs.renameSync(at(from, rel), at(to, rel));
}

function snapshot(root) {
  return fs.readdirSync(root, { recursive: true, withFileTypes: true }).map(entry => {
    const file = path.join(entry.parentPath, entry.name);
    return `${path.relative(root, file)}:${entry.isFile() ? fs.readFileSync(file, 'base64') : ''}`;
  }).sort();
}

function child(pid, stdout, code = 0) {
  const fake = Object.assign(new EventEmitter(), { pid, stdout: new EventEmitter(), stderr: new EventEmitter(), kill() {} });
  setImmediate(() => { if (stdout) fake.stdout.emit('data', stdout); fake.emit('exit', code); fake.emit('close'); });
  return fake;
}

function world(t, { outgoing = '1.0.0', incoming = '1.1.0' } = {}) {
  const root = fs.realpathSync.native(tmp(t, 'desktop-sweep-'));
  const target = path.join(root, 'App [1] $x'), userData = path.join(root, 'user');
  for (const rel of OLD) put(target, rel, body(OLD, rel));
  put(target, 'notes.txt', 'mine');
  put(target, 'portable-data/profile', 'keep');
  fs.mkdirSync(userData);
  // Time passes only while the code under test sleeps; onSleep runs then.
  const clock = { time: 1_000_000, onSleep: () => {}, now: () => clock.time,
    sleep: ms => { clock.time += ms; clock.onSleep(); return new Promise(resolve => setImmediate(resolve)); } };
  const w = { root, target, userData, clock, live: new Set([PARENT]), incidents: [], logs: [], probes: 0, answer: '' };
  const processKill = pid => { if (!w.live.has(pid)) throw coded('ESRCH'); };

  // A prepared update with a live helper; `commit` also quits the app.
  w.prepare = async ({ commit = true } = {}) => {
    const { plan, binding, commit: publish } = await installPortable({
      bytes: zipArchive(NEW.map(rel => ({ name: `Werkschaft/${rel}`, body: body(NEW, rel) }))),
      execPath: path.join(target, EXE), userData, pid: PARENT, env: { SYSTEMROOT: 'C:\\Windows' }, outgoing, incoming, cwd: root,
      processKill, clock, spawn: (file, args, options) => {
        const work = options.env.WERKSCHAFT_PORTABLE_WORK, made = json(path.join(work, 'plan.json'));
        const bound = { nonce: made.nonce, target, outgoing, incoming, work, pid: HELPER, created: CREATED };
        w.live.add(HELPER);
        fs.writeFileSync(path.join(work, 'helper.json'), JSON.stringify({ nonce: made.nonce, pid: HELPER, created: CREATED }));
        fs.writeFileSync(path.join(work, 'ready.json'), JSON.stringify({ ...bound, holders: [], problem: null }));
        return child(6000);
      },
    });
    const a = { ...attemptPaths(target, userData, plan.nonce), nonce: plan.nonce, bound: binding };
    a.publish = (name, extra) => fs.writeFileSync(path.join(a.records, name), JSON.stringify({ ...binding, ...extra }));
    a.swap = () => { // what the helper does up to starting the new version
      fs.writeFileSync(path.join(a.work, 'journal.jsonl'), '{}\n');
      for (const rel of OLD) move(target, a.backup, rel);
      fs.rmdirSync(at(target, 'locales'));
      for (const rel of NEW) move(a.staged, target, rel);
    };
    a.undo = () => {
      for (const rel of NEW) move(target, a.staged, rel);
      for (const rel of OLD) move(a.backup, target, rel);
      a.publish('failure.json', { reason: 'failed' });
    };
    a.fail = () => a.publish('failure.json', { reason: 'failed' }); // before the first move
    a.launch = () => a.publish('launched.json');
    if (commit) {
      publish();
      fs.writeFileSync(a.log, 'recovery steps\r\n');
    }
    return a;
  };
  // An update whose new version was started and whose helper has ended.
  w.updated = async () => {
    const a = await w.prepare();
    a.swap();
    a.launch();
    w.live.delete(HELPER);
    return a;
  };
  w.start = (version, nonce, extra = {}) => startPortableMaintenance({
    execPath: path.join(target, EXE), userData, version, nonce, platform: 'win32', env: {}, fs, clock, processKill,
    onIncident: value => w.incidents.push(value), log: message => w.logs.push(message),
    spawn: () => { w.probes++; return child(6001, w.answer, w.answer ? 0 : 1); }, ...extra,
  });
  w.run = async (version, nonce, extra) => {
    w.incidents.length = 0;
    const maintenance = w.start(version, nonce, extra);
    await maintenance.started;
    return maintenance;
  };
  w.assertUserFiles = () => {
    assert.equal(fs.readFileSync(at(target, 'notes.txt'), 'utf8'), 'mine');
    assert.equal(fs.readFileSync(at(target, 'portable-data/profile'), 'utf8'), 'keep');
  };
  w.assertClean = (label) => {
    assert.deepEqual(fs.readdirSync(root).filter(name => name.startsWith('.')), [], label);
    assert.deepEqual(fs.readdirSync(path.join(userData, 'portable-updates')), [], label);
    w.assertUserFiles();
  };
  return w;
}

test('the backup goes only after the updated version reports healthy, and nothing else does', async t => {
  const w = world(t), a = await w.updated();
  const before = snapshot(w.root), installed = snapshot(w.target);
  const maintenance = await w.run('1.1.0', a.nonce);
  assert.deepEqual(snapshot(w.root), before, 'starting is not a confirmation');
  assert.ok(w.logs.some(line => line.includes(a.backup) && line.includes(a.log)), 'the kept backup is logged');
  await maintenance.healthy();
  w.assertClean();
  assert.deepEqual(snapshot(w.target), installed);
  assert.deepEqual(w.incidents, []);
  assert.equal(w.probes, 0, 'no process is started for a helper that is gone');
});

test('a healthy start counts only for the update it was started by', async t => {
  const w = world(t), a = await w.updated(), before = snapshot(w.root);
  for (const [version, nonce] of [['1.1.0', undefined], ['1.1.0', ''], ['1.1.0', 'f'.repeat(32)], ['1.0.0', a.nonce], ['1.2.0', a.nonce]]) {
    await (await w.run(version, nonce)).healthy();
    assert.deepEqual(snapshot(w.root), before, `${version} ${nonce}`);
    assert.deepEqual(w.incidents, []);
  }
});

test('a dashboard that is ready before the helper has finished still confirms the update', async t => {
  const w = world(t), a = await w.prepare();
  a.swap();
  let sleeps = 0;
  w.clock.onSleep = () => {
    sleeps++;
    assert.ok(!fs.existsSync(path.join(a.records, 'healthy.json')), 'the helper may still roll back');
    if (sleeps === 3) { a.launch(); w.live.delete(HELPER); }
  };
  const maintenance = w.start('1.1.0', a.nonce);
  await Promise.all([maintenance.healthy(), maintenance.started]);
  assert.equal(sleeps, 3);
  w.assertClean();
  assert.deepEqual(w.incidents, []);
});

test('a new version that was ready but then rolled back does not lose the backup', async t => {
  const w = world(t), a = await w.prepare();
  a.swap();
  w.clock.onSleep = () => {
    w.clock.onSleep = () => {};
    move(a.backup, w.target, 'locales/en-US.pak'); // a rollback that could not finish
    w.live.delete(HELPER);
  };
  const maintenance = w.start('1.1.0', a.nonce);
  await maintenance.healthy();
  assert.ok(fs.existsSync(at(a.backup, EXE)));
  assert.ok(!fs.existsSync(path.join(a.records, 'healthy.json')), 'recover.cmd refuses once this exists');
  assert.deepEqual(w.incidents.map(value => value.reason), ['interrupted']);
});

test('health is recorded while the helper lingers, and a later start removes the backup', async t => {
  const w = world(t), a = await w.prepare();
  a.swap();
  a.launch();
  w.answer = `${CREATED}\r\n`;
  await (await w.run('1.1.0', a.nonce)).healthy();
  assert.deepEqual(json(path.join(a.records, 'healthy.json')), a.bound);
  assert.ok(fs.existsSync(at(a.backup, EXE)));
  assert.ok(w.clock.time < 1_000_000 + 180_000, 'waiting is bounded');
  assert.equal(w.probes, 1);
  w.live.delete(HELPER);
  await w.run('1.1.0');
  w.assertClean();
});

// The second pair is a canary that failed to return to an older stable.
const LEAVING = [['1.0.0', '1.1.0', '1.1.0'], ['1.1.0-canary.2', '1.0.0', '1.0.0'], ['1.1.0-canary.2', '1.0.0', '0.9.0']];

test('a failed update is reported on every start until its outgoing version is left for good', async t => {
  for (const [outgoing, incoming, left] of LEAVING) {
    const w = world(t, { outgoing, incoming }), a = await w.prepare();
    a.fail();
    w.live.delete(HELPER);
    const expected = [{ reason: 'failed', nonce: a.nonce, outgoing, incoming, work: null, backup: null, log: a.log }];
    for (let start = 0; start < 2; start++) {
      await w.run(outgoing);
      assert.deepEqual(w.incidents, expected);
      assert.ok(!fs.existsSync(a.work), 'staging is not needed when no file was moved');
      assert.equal(fs.readFileSync(a.log, 'utf8'), 'recovery steps\r\n');
    }
    await w.run(left);
    assert.deepEqual(w.incidents, [], left);
    w.assertClean();
    await w.run(outgoing);
    assert.deepEqual(w.incidents, [], 'a discarded failure never comes back');
  }
});

test('a rolled back update keeps its work whole, also when only folders are left in its backup', async t => {
  const shapes = {
    folders: () => {},
    empty: a => { fs.rmSync(a.backup, { recursive: true }); fs.mkdirSync(a.backup); },
  };
  for (const [label, arrange] of Object.entries(shapes)) {
    for (const [outgoing, incoming, left] of LEAVING) {
      const w = world(t, { outgoing, incoming }), a = await w.prepare();
      a.swap();
      a.undo();
      arrange(a);
      w.live.delete(HELPER);
      const before = snapshot(w.root), work = snapshot(a.work);
      for (let start = 0; start < 2; start++) {
        await w.run(outgoing);
        assert.deepEqual(w.incidents, [{ reason: 'failed', nonce: a.nonce, outgoing, incoming, work: a.work, backup: a.backup, log: a.log }], label);
        assert.deepEqual(snapshot(w.root), before, label);
      }
      // Leaving discards the notice for good, but not the work, its log or its place.
      for (const version of [left, left, outgoing]) {
        w.logs.length = 0;
        await w.run(version);
        assert.deepEqual(w.incidents, [], `${label} ${version}`);
        assert.deepEqual(snapshot(a.work), work, `${label} ${version}`);
        assert.equal(fs.readFileSync(a.log, 'utf8'), 'recovery steps\r\n');
        assert.ok(w.logs.some(line => line.includes(a.work) && line.includes(a.log)), `${label} ${version}: its place is logged`);
      }
      assert.ok(!fs.existsSync(path.join(a.records, 'attempt.json')));
    }
  }
});

test('a confirmed backup stays when a record that identifies it is missing or contradicts it', async t => {
  const lose = name => a => fs.rmSync(path.join(a.work, name));
  const cases = {
    'no helper': lose('helper.json'),
    'no commit': lose('commit.json'),
    'no plan': lose('plan.json'),
    'cancelled as well as committed': a => fs.writeFileSync(path.join(a.work, 'cancel.json'), JSON.stringify({ nonce: a.nonce })),
    'a backup that is a link': a => {
      fs.renameSync(a.backup, `${a.work}-moved`);
      fs.symlinkSync(`${a.work}-moved`, a.backup, process.platform === 'win32' ? 'junction' : 'dir');
    },
  };
  for (const [label, spoil] of Object.entries(cases)) {
    const w = world(t), a = await w.updated();
    a.publish('healthy.json');
    spoil(a);
    const before = snapshot(w.root);
    for (const version of ['1.1.0', '1.0.0']) await (await w.run(version, a.nonce)).healthy();
    assert.deepEqual(snapshot(w.root), before, label);
    assert.ok(w.logs.some(line => line.includes(a.work)), `${label}: logged`);
  }
});

test('a leftover health file is replaced only when this update wrote it', async t => {
  const text = a => JSON.stringify(a.bound);
  for (const [label, left] of Object.entries({ empty: () => '', torn: a => text(a).slice(0, 40), whole: text })) {
    const w = world(t), a = await w.updated();
    fs.writeFileSync(path.join(a.records, 'healthy.json.tmp'), left(a));
    await (await w.run('1.1.0', a.nonce)).healthy();
    w.assertClean(label);
  }

  const cases = {
    'another file': (a, temp) => fs.writeFileSync(temp, 'mine'),
    'a longer file': (a, temp) => fs.writeFileSync(temp, `${text(a)} `),
    'a folder': (a, temp) => fs.mkdirSync(temp),
    // Even one that would pass by its content.
    'a link to a file': (a, temp, outside) => { fs.writeFileSync(outside, ''); fs.symlinkSync(outside, temp); },
    'a link to nothing': (a, temp, outside) => fs.symlinkSync(outside, temp),
  };
  for (const [label, arrange] of Object.entries(cases)) {
    const w = world(t), a = await w.updated(), temp = path.join(a.records, 'healthy.json.tmp');
    const outside = path.join(w.root, 'outside');
    try { arrange(a, temp, outside); } catch (error) {
      if (process.platform === 'win32' && error.code === 'EPERM') continue; // file links need a privilege there
      throw error;
    }
    const kind = fs.lstatSync(temp), found = fs.existsSync(outside), before = snapshot(a.work);
    await (await w.run('1.1.0', a.nonce)).healthy();
    assert.deepEqual(snapshot(a.work), before, `${label}: the backup stays`);
    assert.equal(fs.lstatSync(temp).ino, kind.ino, label);
    assert.equal(fs.lstatSync(temp).size, kind.size, label);
    assert.equal(fs.existsSync(outside), found, `${label}: nothing is created through it`);
    if (found) assert.equal(fs.readFileSync(outside, 'utf8'), '', label);
    assert.ok(!fs.existsSync(path.join(a.records, 'healthy.json')), label);
    assert.ok(w.logs.some(line => line.includes(temp)), `${label}: logged`);

    // Nor is it deleted with the records of an update confirmed before.
    a.publish('healthy.json');
    await w.run('1.1.0');
    assert.ok(!fs.existsSync(a.work), label);
    assert.equal(fs.lstatSync(temp).ino, kind.ino, label);
  }
});

test('attempts are read one after another, and the one that started this process does not wait', async t => {
  const w = world(t), failed = [];
  for (let count = 0; count < 4; count++) {
    const a = await w.prepare();
    a.fail();
    failed.push(a);
  }
  const own = await w.updated();
  let active = 0, most = 0, open;
  const gate = new Promise(resolve => { open = resolve; });
  const readFile = async (file, ...args) => {
    if (String(file).includes(own.nonce)) return fs.promises.readFile(file, ...args);
    most = Math.max(most, ++active);
    try { await gate; return await fs.promises.readFile(file, ...args); } finally { active--; }
  };
  const gated = { fs: { ...fs, promises: { ...fs.promises, readFile } } };
  const updated = w.start('1.1.0', own.nonce, gated);
  await updated.healthy();
  assert.ok(!fs.existsSync(own.work) && !fs.existsSync(own.records), 'confirmed and cleaned while the others are held');
  assert.ok(failed.every(a => fs.existsSync(a.work)));
  open();
  await updated.started;
  assert.equal(most, 1);
  w.assertClean();

  const many = world(t), nonces = [];
  for (let count = 0; count < 4; count++) {
    const a = await many.prepare();
    a.fail();
    nonces.push(a.nonce);
  }
  many.live.delete(HELPER);
  await many.run('1.0.0', undefined, gated);
  assert.equal(most, 1);
  assert.deepEqual(many.incidents.map(value => value.nonce).sort(), nonces.sort(), 'each is reported once');
});

test('failure.json wins over launched.json and is told before the helper has ended', async t => {
  const w = world(t), a = await w.prepare();
  a.swap();
  a.launch();
  a.undo();
  w.clock.onSleep = () => {
    assert.deepEqual(w.incidents.map(value => value.reason), ['failed']);
    assert.ok(fs.existsSync(at(a.staged, EXE)), 'nothing is removed while the helper may run');
    w.live.delete(HELPER);
  };
  await w.run('1.0.0');
  assert.equal(w.incidents.length, 1);
  assert.ok(fs.existsSync(at(a.staged, EXE)), 'the folder holds a backup');
});

test('a failure that still has files in its backup keeps everything and names the folder', async t => {
  const w = world(t), a = await w.prepare();
  a.swap();
  a.undo();
  put(a.backup, 'locales/en-US.pak', 'left behind');
  w.live.delete(HELPER);
  const before = snapshot(w.root);
  await w.run('1.0.0');
  assert.deepEqual(w.incidents.map(value => [value.reason, value.work, value.backup]), [['failed', a.work, a.backup]]);
  assert.deepEqual(snapshot(w.root), before);
  await w.run('1.1.0');
  assert.deepEqual(w.incidents, []);
  assert.equal(fs.readFileSync(at(a.backup, 'locales/en-US.pak'), 'utf8'), 'left behind');
});

test('an interrupted swap is reported whatever version runs, and all of it is kept', async t => {
  const w = world(t), a = await w.prepare();
  a.swap();
  w.live.delete(HELPER);
  const before = snapshot(w.root);
  for (const version of ['1.0.0', '1.1.0', '2.0.0']) {
    await (await w.run(version, a.nonce)).healthy();
    assert.deepEqual(w.incidents, [{ reason: 'interrupted', nonce: a.nonce, outgoing: '1.0.0', incoming: '1.1.0',
      work: a.work, backup: a.backup, log: a.log }], version);
    assert.deepEqual(snapshot(w.root), before, version);
  }
});

test('an update is not called interrupted while its helper may still finish it', async t => {
  const finished = world(t), a = await finished.prepare();
  a.swap();
  finished.clock.onSleep = () => { if (finished.live.delete(HELPER)) a.undo(); };
  await finished.run('1.0.0');
  assert.deepEqual(finished.incidents.map(value => value.reason), ['failed']);

  for (const answer of [`${CREATED}\r\n`, '']) { // alive, then unknown
    const w = world(t), b = await w.prepare();
    b.swap();
    w.answer = answer;
    const before = snapshot(w.root);
    await w.run('1.0.0');
    assert.deepEqual(w.incidents, []);
    assert.equal(w.probes, 1);
    assert.deepEqual(snapshot(w.root), before);
  }
});

test('an update that ended before its first move has nothing to recover', async t => {
  const w = world(t), a = await w.prepare(), installed = snapshot(w.target);
  w.live.delete(HELPER);
  for (let start = 0; start < 2; start++) {
    await w.run('1.0.0');
    assert.deepEqual(w.incidents.map(value => [value.reason, value.work, value.backup]), [['interrupted', null, null]]);
    assert.ok(!fs.existsSync(a.work));
  }
  assert.deepEqual(snapshot(w.target), installed);
  await w.run('1.1.0');
  assert.deepEqual(w.incidents, []);
  w.assertClean();
});

test('an update that was never committed is removed silently once its helper is gone', async t => {
  const cases = {
    'the app ended early': () => {},
    'cancelled': a => fs.writeFileSync(path.join(a.work, 'cancel.json'), JSON.stringify({ nonce: a.nonce })),
    'records already removed': a => fs.rmSync(a.records, { recursive: true }),
    'only the helper was recorded': a => {
      for (const name of ['attempt.json', 'ready.json', 'commit.json.tmp']) fs.rmSync(path.join(a.work, name));
      fs.rmSync(path.join(a.records, 'attempt.json.tmp'));
    },
  };
  for (const [label, arrange] of Object.entries(cases)) {
    const w = world(t), a = await w.prepare({ commit: false });
    arrange(a);
    const before = snapshot(w.root);
    w.answer = `${CREATED}\r\n`;
    await w.run('1.0.0');
    assert.deepEqual(snapshot(w.root), before, `${label}: live helper`);
    w.live.delete(HELPER);
    await w.run('1.0.0');
    assert.deepEqual(w.incidents, [], label);
    w.assertClean(label);
  }
});

test('an attempt that nothing identifies, or whose record is lost, is kept', async t => {
  const cases = {
    'no helper identity': async w => {
      const a = await w.prepare({ commit: false });
      for (const name of ['attempt.json', 'helper.json', 'ready.json']) fs.rmSync(path.join(a.work, name));
      fs.rmSync(a.records, { recursive: true });
    },
    'user data was reset': async w => fs.rmSync((await w.updated()).records, { recursive: true }),
    'an unmarked folder': async w => put(w.root, `.Werkschaft.update-${'a'.repeat(32)}/unpacked/Werkschaft/${EXE}`, 'x'),
    'a name that is no attempt': async w => put(w.root, '.Werkschaft.update-old/keep.txt', 'x'),
  };
  for (const [label, arrange] of Object.entries(cases)) {
    const w = world(t);
    await arrange(w);
    w.live.delete(HELPER);
    const before = snapshot(w.root);
    await w.run('1.0.0');
    assert.deepEqual(snapshot(w.root), before, label);
    assert.deepEqual(w.incidents, [], label);
  }
});

test('foreign, malformed and contradictory records protect an otherwise removable attempt', async t => {
  const edit = (dir, name, change) => a => {
    const file = path.join(a[dir], name), value = json(file);
    fs.writeFileSync(file, JSON.stringify(change(value) ?? value));
  };
  // Both copies agree, so only the named property is wrong.
  const both = change => a => { edit('work', 'attempt.json', change)(a); edit('records', 'attempt.json', change)(a); };
  const cases = {
    'another install': both(v => { v.target += '2'; }),
    'another work folder': both(v => { v.work += '2'; }),
    'another nonce': both(v => { v.nonce = 'f'.repeat(32); }),
    'an invalid version': both(v => { v.incoming = '1.1'; }),
    'an invalid process': both(v => { v.pid = 0; }),
    'a numeric creation time': both(v => { v.created = Number(v.created); }),
    'an unknown state': both(v => { v.state = 'done'; }),
    'an unknown field': both(v => { v.extra = 1; }),
    'a path that leaves the folder': both(v => { v.oldFiles.push('../notes.txt'); }),
    'differing copies': edit('work', 'attempt.json', v => { v.oldFiles.pop(); }),
    'a missing copy': a => fs.rmSync(path.join(a.work, 'attempt.json')),
    'a torn record': a => fs.writeFileSync(path.join(a.records, 'attempt.json'), '{"nonce"'),
    'a foreign plan': edit('work', 'plan.json', v => { v.records += '2'; }),
    'another helper': edit('work', 'helper.json', v => { v.created = '1'; }),
    'a foreign ready': edit('work', 'ready.json', v => { v.pid = 1; }),
    'a foreign commit': edit('work', 'commit.json', v => { v.outgoing = '0.9.0'; }),
    'a foreign cancel': a => fs.writeFileSync(path.join(a.work, 'cancel.json'), '{"nonce":"x"}'),
    'a foreign launch': edit('records', 'launched.json', v => { v.incoming = '1.2.0'; }),
    'health for another nonce': edit('records', 'healthy.json', v => { v.nonce = 'f'.repeat(32); }),
    'health for another target': edit('records', 'healthy.json', v => { v.target += '2'; }),
    'health for another version': edit('records', 'healthy.json', v => { v.incoming = '1.2.0'; }),
    'health without a target': edit('records', 'healthy.json', v => { delete v.target; }),
    'an unknown failure': a => a.publish('failure.json', { reason: '<b>' }),
    'a record that is a folder': a => fs.mkdirSync(path.join(a.records, 'failure.json')),
  };
  for (const [label, spoil] of Object.entries(cases)) {
    const w = world(t), a = await w.updated();
    a.publish('healthy.json');
    spoil(a);
    const before = snapshot(w.root);
    for (const version of ['1.0.0', '1.1.0']) await (await w.run(version, a.nonce)).healthy();
    assert.deepEqual(snapshot(w.root), before, label);
    assert.deepEqual(w.incidents, [], label);
    assert.ok(w.logs.some(line => line.includes(a.nonce)), `${label}: logged`);
  }
});

test('files the update does not list survive a confirmed cleanup, and links are not followed', async t => {
  const w = world(t), a = await w.updated();
  const outside = path.join(w.root, 'outside');
  put(outside, 'en-US.pak', 'outside');
  put(a.backup, 'resources/mine.txt', 'mine');
  fs.rmSync(path.join(a.backup, 'locales'), { recursive: true });
  fs.symlinkSync(outside, path.join(a.backup, 'locales'), process.platform === 'win32' ? 'junction' : 'dir');
  a.publish('healthy.json');
  for (let start = 0; start < 2; start++) await w.run('1.1.0');
  assert.equal(fs.readFileSync(path.join(outside, 'en-US.pak'), 'utf8'), 'outside');
  assert.equal(fs.readFileSync(at(a.backup, 'resources/mine.txt'), 'utf8'), 'mine');
  assert.ok(!fs.existsSync(at(a.backup, EXE)));
  assert.ok(fs.existsSync(path.join(a.work, 'attempt.json')), 'what identifies the folder stays with it');

  const linked = world(t), b = await linked.updated(), real = path.join(linked.root, 'moved');
  b.publish('healthy.json');
  fs.renameSync(b.work, real);
  fs.symlinkSync(real, b.work, process.platform === 'win32' ? 'junction' : 'dir');
  const before = snapshot(real);
  await linked.run('1.1.0');
  assert.deepEqual(snapshot(real), before);
});

test('a reused process id is told apart with a bounded number of probes', async t => {
  const reused = world(t), a = await reused.updated();
  a.publish('healthy.json');
  reused.live.add(HELPER);
  reused.answer = '1\r\n';
  await reused.run('1.1.0');
  assert.equal(reused.probes, 1);
  reused.assertClean();

  const many = world(t);
  for (let count = 0; count < 6; count++) await many.prepare({ commit: false });
  many.answer = `${CREATED}\r\n`;
  await many.run('1.0.0');
  assert.equal(many.probes, 4);
});

test('a cleanup cut short anywhere is finished by the next start without a false notice', async t => {
  const scenarios = {
    confirmed: { version: '1.1.0', arrange: a => a.publish('healthy.json') },
    discarded: { version: '1.1.0', make: async w => { const a = await w.prepare(); w.live.delete(HELPER); return a; }, arrange: a => a.fail() },
    'rolled back': { version: '1.1.0', arrange: a => a.undo(), kept: true },
  };
  for (const [label, { version, make = w => w.updated(), arrange, kept }] of Object.entries(scenarios)) {
    let cuts = 0;
    for (let cut = true; cut; cuts++) {
      const w = world(t), a = await make(w);
      arrange(a);
      const work = snapshot(a.work);
      cut = false;
      let left = cuts;
      const limited = Object.fromEntries(['unlink', 'rmdir', 'rename'].map(name => [name, async (...args) => {
        if (left-- <= 0) { cut = true; throw coded('EBUSY'); }
        return fs.promises[name](...args);
      }]));
      await w.run(version, undefined, { fs: { ...fs, promises: { ...fs.promises, ...limited } } });
      assert.deepEqual(w.incidents, [], `${label} ${cuts}`);
      // The version the failure was about must not see it once discarding began.
      await w.run(version);
      assert.deepEqual(w.incidents, [], `${label} ${cuts}`);
      if (kept) assert.deepEqual(snapshot(a.work), work, `${label} ${cuts}`);
      else w.assertClean(`${label} ${cuts}`);
    }
    assert.ok(cuts > (kept ? 1 : 10), `${label}: ${cuts} steps were cut`);
  }
});

test('stop ends a wait at once and leaves the attempt for the next start', async t => {
  const w = world(t), a = await w.prepare();
  a.swap();
  const before = snapshot(w.root);
  const maintenance = w.start('1.0.0');
  w.clock.onSleep = () => maintenance.stop();
  await maintenance.started;
  await maintenance.healthy();
  assert.equal(w.probes, 0);
  assert.deepEqual(w.incidents, []);
  assert.deepEqual(snapshot(w.root), before);
});

test('other platforms, executables and unknown versions touch nothing, and callbacks may throw', async t => {
  const w = world(t), a = await w.updated();
  a.publish('healthy.json');
  const before = snapshot(w.root);
  for (const [version, extra] of [['1.1.0', { platform: 'darwin' }], ['1.1.0', { execPath: path.join(w.target, 'electron.exe') }],
    ['', {}], [undefined, {}], ['1.1.0', { execPath: path.join(w.root, 'missing', EXE) }]]) {
    await (await w.run(version, a.nonce, extra)).healthy();
    assert.deepEqual(snapshot(w.root), before);
  }
  const failed = world(t), b = await failed.prepare();
  b.fail();
  failed.live.delete(HELPER);
  const boom = () => { throw new Error('boom'); };
  await failed.run('1.0.0', undefined, { onIncident: boom, log: boom });
  assert.ok(!fs.existsSync(b.work));
});
