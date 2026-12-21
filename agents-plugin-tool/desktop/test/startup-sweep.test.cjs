'use strict';
// Layer 3 startup sweep against the real production module, on host-style
// temp trees (portable to Windows CI: no symlinks except where a test is
// explicitly skipped there, no sleeps — interleavings are causal gates in
// injected fs methods). Positive inactivity is always the injected
// processKill(pid, 0) throwing ESRCH.
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { runStartupSweep } = require('../electron/startup-sweep.cjs');
const inst = require('../electron/update-install.cjs');

const BACKUP = '.old-123-456-7';
const META_FILE = 'werkschaft-updater.json';
const coded = (code) => Object.assign(new Error(code), { code });
const absentKill = (calls = []) => (pid, signal) => {
  calls.push([pid, signal]);
  throw coded('ESRCH');
};
const deferred = () => {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
};
const wrapFs = (overrides) => ({ ...fs, promises: { ...fs.promises, ...overrides } });

const MANIFEST = [
  { name: 'werkschaft-desktop.exe', kind: 'file', source: 'current' },
  { name: 'shared.dll', kind: 'file', source: 'current' },
  { name: 'resources', kind: 'dir', source: 'current' },
  { name: 'daemon', kind: 'dir', source: 'legacy' },
  { name: 'locales', kind: 'dir', source: 'legacy' },
  { name: 'uninstall.exe', kind: 'file', source: 'generated' },
];

function fixture(t, { marker = 'nsis\n', exe = 'werkschaft-desktop.exe' } = {}) {
  const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'startup-sweep-')));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const installDir = path.join(root, 'install');
  const resourcesDir = path.join(installDir, 'resources');
  const tmpdir = path.join(root, 'tmp');
  fs.mkdirSync(resourcesDir, { recursive: true });
  fs.mkdirSync(tmpdir, { recursive: true });
  if (marker !== null) fs.writeFileSync(path.join(resourcesDir, 'bundle-type'), marker);
  fs.writeFileSync(path.join(installDir, exe), 'exe');
  return { root, installDir, resourcesDir, tmpdir, execPath: path.join(installDir, exe),
    lockPath: path.join(installDir, '.werkschaft-install.lock') };
}

function sweep(fx, { logs = [], ...options } = {}) {
  return runStartupSweep({
    fs, tmpdir: fx.tmpdir, execPath: fx.execPath, platform: 'win32',
    processKill: absentKill(), log: message => logs.push(String(message)), ...options,
  });
}

function writeManifest(fx, entries = MANIFEST) {
  fs.writeFileSync(path.join(fx.resourcesDir, 'installer-owned.json'), JSON.stringify(entries));
}

// An owned-entry backup dir; marker: true writes the exact basename,
// a string writes that content, false writes none.
function makeBackup(fx, name = BACKUP, { marker = true, stage = false } = {}) {
  const dir = path.join(fx.installDir, name);
  fs.mkdirSync(path.join(dir, 'resources'), { recursive: true });
  fs.writeFileSync(path.join(dir, 'resources/bundle-type'), 'nsis\n');
  fs.writeFileSync(path.join(dir, 'werkschaft-desktop.exe'), 'old exe');
  fs.writeFileSync(path.join(dir, 'shared.dll'), 'old dll');
  fs.writeFileSync(path.join(dir, 'uninstall.exe'), 'old uninstaller');
  fs.mkdirSync(path.join(dir, 'daemon'), { recursive: true });
  fs.writeFileSync(path.join(dir, 'daemon/engine.txt'), 'old engine');
  fs.mkdirSync(path.join(dir, 'locales'), { recursive: true });
  fs.writeFileSync(path.join(dir, 'locales/en.json'), '{}');
  if (stage) fs.mkdirSync(path.join(dir, '.stage'));
  if (marker !== false) {
    fs.writeFileSync(path.join(dir, '.werkschaft-committed'), marker === true ? name : marker);
  }
  return dir;
}

const readText = (file) => fs.readFileSync(file, 'utf8');
const assertBackupIntact = (backup) => {
  assert.equal(readText(path.join(backup, 'werkschaft-desktop.exe')), 'old exe');
  assert.equal(readText(path.join(backup, 'resources/bundle-type')), 'nsis\n');
  assert.equal(readText(path.join(backup, 'daemon/engine.txt')), 'old engine');
};

const UPDATER_DIR = 'Werkschaft-0.56.0-updater-abc123';
const UPDATER_EXE = 'Werkschaft-0.56.0-installer0123456789ab.exe';
const updaterMeta = (overrides = {}) => ({
  version: 1, pid: 777, installer: UPDATER_EXE, directory: UPDATER_DIR, ...overrides,
});

// A hand-made updater temp dir: meta object|string|null (null = unmarked),
// exe file name|false, plus extra files.
function makeUpdaterDir(fx, dirName, { meta, exe = UPDATER_EXE, extra = [] } = {}) {
  const dir = path.join(fx.tmpdir, dirName);
  fs.mkdirSync(dir, { recursive: true });
  if (exe) fs.writeFileSync(path.join(dir, exe), 'MZ');
  if (meta !== null) {
    fs.writeFileSync(path.join(dir, META_FILE), typeof meta === 'string' ? meta : JSON.stringify(meta));
  }
  for (const name of extra) fs.writeFileSync(path.join(dir, name), 'extra');
  return dir;
}

test('non-Windows, dev-exe, and non-NSIS layouts are untouched no-ops', async (t) => {
  const cases = [
    ['darwin', {}, { platform: 'darwin' }],
    ['linux', {}, { platform: 'linux' }],
    ['dev electron.exe', { exe: 'electron.exe' }, {}],
    ['missing marker', { marker: null }, {}],
    ['msi marker', { marker: 'msi\n' }, {}],
    ['portable marker', { marker: 'portable\n' }, {}],
    ['empty marker', { marker: '' }, {}],
    ['suffixed marker', { marker: 'nsis-extra\n' }, {}],
  ];
  for (const [label, fixtureOptions, runOptions] of cases) {
    const fx = fixture(t, fixtureOptions);
    writeManifest(fx);
    const backup = makeBackup(fx);
    const logs = [], killCalls = [];
    const counts = await sweep(fx, { logs, processKill: absentKill(killCalls), ...runOptions });
    assert.deepEqual(counts, { removed: 0, skipped: 0, failed: 0 }, label);
    assertBackupIntact(backup);
    assert.equal(fs.existsSync(fx.lockPath), false, label);
    assert.deepEqual(logs, [], label);
    assert.deepEqual(killCalls, [], label);
  }
});

test('empty roots and a case-variant exe name sweep cleanly', async (t) => {
  const fx = fixture(t, { exe: 'WERKSCHAFT-DESKTOP.EXE' });
  const logs = [];
  assert.deepEqual(await sweep(fx, { logs }), { removed: 0, skipped: 0, failed: 0 });
  assert.equal(fs.existsSync(fx.lockPath), false);
  writeManifest(fx);
  const backup = makeBackup(fx);
  assert.deepEqual(await sweep(fx, { logs }), { removed: 1, skipped: 0, failed: 0 });
  assert.equal(fs.existsSync(backup), false);
  assert.equal(fs.existsSync(fx.lockPath), false);
  assert.deepEqual(logs, []);
});

test('mixed content: only manifest-typed owned children of committed backups go', async (t) => {
  const fx = fixture(t);
  writeManifest(fx);
  // Install root: unknown user content and non-candidate names stay.
  fs.writeFileSync(path.join(fx.installDir, 'keep.txt'), 'mine');
  fs.mkdirSync(path.join(fx.installDir, 'user-data'), { recursive: true });
  fs.writeFileSync(path.join(fx.installDir, 'user-data/notes.txt'), 'notes');
  fs.mkdirSync(path.join(fx.installDir, '.old-1-2'), { recursive: true });
  fs.writeFileSync(path.join(fx.installDir, '.old-1-2/x.txt'), 'x');
  fs.writeFileSync(path.join(fx.installDir, '.old-9-9-9'), 'matching name, a file');

  const mixed = makeBackup(fx);
  fs.writeFileSync(path.join(mixed, 'keep.txt'), 'mine');
  fs.mkdirSync(path.join(mixed, 'Photos'), { recursive: true });
  fs.writeFileSync(path.join(mixed, 'Photos/cat.txt'), 'mew');
  // Kind mismatch: the manifest owns locales as a dir; a file there is kept.
  fs.rmSync(path.join(mixed, 'locales'), { recursive: true });
  fs.writeFileSync(path.join(mixed, 'locales'), 'not a dir');

  const clean = makeBackup(fx, '.old-22-33-4');
  const updater = makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta() });

  const logs = [], killCalls = [];
  const counts = await sweep(fx, { logs, processKill: absentKill(killCalls) });
  assert.deepEqual(counts, { removed: 2, skipped: 2, failed: 0 });
  assert.deepEqual(killCalls, [[777, 0]]);
  assert.deepEqual(logs, []);

  // Owned children of the kept backup are gone; everything else is intact.
  assert.equal(fs.existsSync(path.join(mixed, 'werkschaft-desktop.exe')), false);
  assert.equal(fs.existsSync(path.join(mixed, 'shared.dll')), false);
  assert.equal(fs.existsSync(path.join(mixed, 'resources')), false);
  assert.equal(fs.existsSync(path.join(mixed, 'daemon')), false);
  assert.equal(fs.existsSync(path.join(mixed, 'uninstall.exe')), false);
  assert.equal(readText(path.join(mixed, '.werkschaft-committed')), BACKUP);
  assert.equal(readText(path.join(mixed, 'keep.txt')), 'mine');
  assert.equal(readText(path.join(mixed, 'Photos/cat.txt')), 'mew');
  assert.equal(readText(path.join(mixed, 'locales')), 'not a dir');

  assert.equal(fs.existsSync(clean), false);
  assert.equal(fs.existsSync(updater), false);
  assert.equal(readText(path.join(fx.installDir, 'keep.txt')), 'mine');
  assert.equal(readText(path.join(fx.installDir, 'user-data/notes.txt')), 'notes');
  assert.equal(readText(path.join(fx.installDir, '.old-1-2/x.txt')), 'x');
  assert.equal(readText(path.join(fx.installDir, '.old-9-9-9')), 'matching name, a file');
  assert.equal(fs.existsSync(fx.lockPath), false);
});

test('only marker-proven committed backups without staging are eligible', async (t) => {
  const cases = [
    ['no marker', (fx) => makeBackup(fx, BACKUP, { marker: false })],
    ['marker with newline', (fx) => makeBackup(fx, BACKUP, { marker: `${BACKUP}\n` })],
    ['marker for another backup', (fx) => makeBackup(fx, BACKUP, { marker: '.old-999-888-7' })],
    ['staged transaction', (fx) => makeBackup(fx, BACKUP, { stage: true })],
    ['marker is a directory', (fx) => {
      const backup = makeBackup(fx, BACKUP, { marker: false });
      fs.mkdirSync(path.join(backup, '.werkschaft-committed'));
      return backup;
    }],
  ];
  for (const [label, setup] of cases) {
    const fx = fixture(t);
    writeManifest(fx);
    const backup = setup(fx);
    const counts = await sweep(fx);
    assert.deepEqual(counts, { removed: 0, skipped: 1, failed: 0 }, label);
    assertBackupIntact(backup);
    assert.equal(fs.existsSync(fx.lockPath), false, label);
  }
});

test('invalid owned manifests skip the install sweep only, never the temp sweep', async (t) => {
  const J = (v) => JSON.stringify(v);
  const cases = [
    ['missing', null],
    ['not JSON', '{nope'],
    ['not an array', J({ name: 'x' })],
    ['empty', '[]'],
    ['extra key', J([{ name: 'shared.dll', kind: 'file', source: 'current', extra: 1 }])],
    ['missing source', J([{ name: 'shared.dll', kind: 'file' }])],
    ['escape name', J([{ name: '../escape', kind: 'file', source: 'current' }])],
    ['trailing dot', J([{ name: 'escape.', kind: 'file', source: 'current' }])],
    ['device name', J([{ name: 'CON', kind: 'file', source: 'current' }])],
    ['duplicate ignoring case', J([
      { name: 'shared.dll', kind: 'file', source: 'current' },
      { name: 'SHARED.DLL', kind: 'file', source: 'current' },
    ])],
    ['generated must be the uninstaller', J([{ name: 'resources', kind: 'dir', source: 'generated' }])],
    ['uninstaller as dir', J([{ name: 'uninstall.exe', kind: 'dir', source: 'generated' }])],
    ['legacy as file', J([{ name: 'daemon', kind: 'file', source: 'legacy' }])],
    ['legacy unknown dir', J([{ name: 'other', kind: 'dir', source: 'legacy' }])],
    ['current claiming uninstaller', J([{ name: 'uninstall.exe', kind: 'file', source: 'current' }])],
    ['unknown kind', J([{ name: 'shared.dll', kind: 'symlink', source: 'current' }])],
    ['unknown source', J([{ name: 'shared.dll', kind: 'file', source: 'user' }])],
  ];
  for (const [label, manifest] of cases) {
    const fx = fixture(t);
    if (manifest !== null) {
      fs.writeFileSync(path.join(fx.resourcesDir, 'installer-owned.json'), manifest);
    }
    const backup = makeBackup(fx);
    const updater = makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta() });
    const logs = [];
    const counts = await sweep(fx, { logs });
    assert.deepEqual(counts, { removed: 1, skipped: 1, failed: 0 }, label);
    assertBackupIntact(backup);
    assert.equal(fs.existsSync(updater), false, label);
    assert.ok(logs.some(m => m.includes('installer-owned manifest missing or invalid')), label);
    assert.equal(fs.existsSync(fx.lockPath), false, label);
  }
});

test('a locked owned entry fails, keeps the marker, and the released lock allows a retry', async (t) => {
  for (const [label, child, method, code] of [
    ['file unlink EBUSY', 'uninstall.exe', 'unlink', 'EBUSY'],
    ['dir rm EPERM', 'daemon', 'rm', 'EPERM'],
  ]) {
    const fx = fixture(t);
    writeManifest(fx);
    const backup = makeBackup(fx);
    const target = path.join(backup, child);
    const blocked = method === 'unlink'
      ? async (p) => { if (p === target) throw coded(code); return fs.promises.unlink(p); }
      : async (p, o) => { if (p === target) throw coded(code); return fs.promises.rm(p, o); };
    const counts = await sweep(fx, { fs: wrapFs({ [method]: blocked }) });
    assert.deepEqual(counts, { removed: 0, skipped: 0, failed: 1 }, label);
    assert.equal(readText(path.join(backup, '.werkschaft-committed')), BACKUP, label);
    assert.ok(fs.existsSync(target), label);
    assert.equal(fs.existsSync(fx.lockPath), false, `${label}: lock released`);
    // Retry unblocked: the same backup now goes.
    assert.deepEqual(await sweep(fx), { removed: 1, skipped: 0, failed: 0 }, label);
    assert.equal(fs.existsSync(backup), false, label);
  }
});

test('a peer-held install lock deletes nothing and is left in place', async (t) => {
  const fx = fixture(t);
  writeManifest(fx);
  fs.writeFileSync(fx.lockPath, 'peer');
  const backup = makeBackup(fx);
  const updater = makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta() });
  const logs = [], killCalls = [];
  const counts = await sweep(fx, { logs, processKill: absentKill(killCalls) });
  assert.deepEqual(counts, { removed: 0, skipped: 1, failed: 0 });
  assert.ok(logs.some(m => m.includes('install lock unavailable')), logs.join('\n'));
  assert.equal(readText(fx.lockPath), 'peer');
  assertBackupIntact(backup);
  assert.ok(fs.existsSync(path.join(updater, UPDATER_EXE)));
  assert.deepEqual(killCalls, []);
});

test('install lock open errors are counted, logged, and delete nothing', async (t) => {
  for (const [code, expected] of [['EPERM', 'skipped'], ['EIO', 'failed']]) {
    const fx = fixture(t);
    writeManifest(fx);
    const backup = makeBackup(fx);
    const open = async (p, flags) => {
      if (p === fx.lockPath) throw coded(code);
      return fs.promises.open(p, flags);
    };
    const logs = [];
    const counts = await sweep(fx, { fs: wrapFs({ open }), logs });
    assert.deepEqual(counts,
      expected === 'skipped' ? { removed: 0, skipped: 1, failed: 0 } : { removed: 0, skipped: 0, failed: 1 }, code);
    assert.ok(logs.some(m => m.includes('install lock unavailable')), code);
    assertBackupIntact(backup);
    assert.equal(fs.existsSync(fx.lockPath), false, code);
  }
});

test('lock release failures are counted and logged, never thrown', async (t) => {
  const fx = fixture(t);
  writeManifest(fx);
  const backup = makeBackup(fx);
  const unlink = async (p) => {
    if (p === fx.lockPath) throw coded('EPERM');
    return fs.promises.unlink(p);
  };
  const logs = [];
  const counts = await sweep(fx, { fs: wrapFs({ unlink }), logs });
  assert.deepEqual(counts, { removed: 1, skipped: 0, failed: 1 });
  assert.ok(logs.some(m => m.includes('install lock release unlink failed')), logs.join('\n'));
  assert.equal(fs.existsSync(backup), false);
});

test('a throwing logger cannot make the sweep reject', async (t) => {
  const fx = fixture(t);
  writeManifest(fx);
  fs.writeFileSync(fx.lockPath, 'peer');
  const backup = makeBackup(fx);
  const counts = await sweep(fx, { log: () => { throw new Error('log boom'); } });
  assert.deepEqual(counts, { removed: 0, skipped: 1, failed: 0 });
  assertBackupIntact(backup);
});

test('directory listing failures are isolated per section and counted', async (t) => {
  for (const [label, brokenDir, expectedLog, backupGone, updaterGone] of [
    ['install listing', 'installDir', 'cannot list install directory', false, true],
    ['tmp listing', 'tmpdir', 'cannot list temp directory', true, false],
  ]) {
    const fx = fixture(t);
    writeManifest(fx);
    const backup = makeBackup(fx);
    const updater = makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta() });
    const readdir = async (p) => {
      if (p === fx[brokenDir]) throw coded('EIO');
      return fs.promises.readdir(p);
    };
    const logs = [];
    const counts = await sweep(fx, { fs: wrapFs({ readdir }), logs });
    assert.deepEqual(counts, { removed: 1, skipped: 0, failed: 1 }, label);
    assert.ok(logs.some(m => m.includes(expectedLog)), label);
    assert.equal(fs.existsSync(backup), !backupGone, label);
    if (!backupGone) assertBackupIntact(backup);
    assert.equal(fs.existsSync(updater), !updaterGone, label);
    assert.equal(fs.existsSync(fx.lockPath), false, label);
  }
});

test('a backup staged after listing is rechecked under the lock and preserved', async (t) => {
  const fx = fixture(t);
  writeManifest(fx);
  const staged = makeBackup(fx, '.old-1-1-1');
  const clean = makeBackup(fx, '.old-2-2-2');
  const entered = deferred(), gate = deferred();
  let gated = false;
  const readdir = async (p) => {
    if (p === fx.installDir && !gated) {
      gated = true;
      entered.resolve();
      await gate.promise;
    }
    return fs.promises.readdir(p);
  };
  const run = sweep(fx, { fs: wrapFs({ readdir }) });
  await entered.promise;
  fs.mkdirSync(path.join(staged, '.stage'));
  gate.resolve();
  assert.deepEqual(await run, { removed: 1, skipped: 1, failed: 0 });
  assertBackupIntact(staged);
  assert.ok(fs.existsSync(path.join(staged, '.stage')));
  assert.equal(fs.existsSync(clean), false);
  assert.equal(fs.existsSync(fx.lockPath), false);
});

test('a concurrent sweep while one is active deletes nothing', async (t) => {
  const fx = fixture(t);
  writeManifest(fx);
  const backup = makeBackup(fx);
  const entered = deferred(), gate = deferred();
  let gated = false;
  const readdir = async (p) => {
    if (p === fx.installDir && !gated) {
      gated = true;
      entered.resolve();
      await gate.promise;
    }
    return fs.promises.readdir(p);
  };
  const run = sweep(fx, { fs: wrapFs({ readdir }) });
  await entered.promise;
  const peerLogs = [];
  const peer = await sweep(fx, { logs: peerLogs });
  assert.deepEqual(peer, { removed: 0, skipped: 1, failed: 0 });
  assert.ok(peerLogs.some(m => m.includes('install lock unavailable')));
  assertBackupIntact(backup);
  gate.resolve();
  assert.deepEqual(await run, { removed: 1, skipped: 0, failed: 0 });
  assert.equal(fs.existsSync(backup), false);
});

test('an unknown child appearing during deletion keeps marker and unknown content', async (t) => {
  const fx = fixture(t);
  writeManifest(fx);
  const backup = makeBackup(fx);
  const target = path.join(backup, 'werkschaft-desktop.exe');
  const entered = deferred(), gate = deferred();
  let gated = false;
  const unlink = async (p) => {
    if (p === target && !gated) {
      gated = true;
      entered.resolve();
      await gate.promise;
    }
    return fs.promises.unlink(p);
  };
  const run = sweep(fx, { fs: wrapFs({ unlink }) });
  await entered.promise;
  fs.writeFileSync(path.join(backup, 'dropped-by-user.txt'), 'mine');
  gate.resolve();
  assert.deepEqual(await run, { removed: 0, skipped: 1, failed: 0 });
  assert.equal(fs.existsSync(target), false);
  assert.equal(fs.existsSync(path.join(backup, 'uninstall.exe')), false);
  assert.equal(readText(path.join(backup, 'dropped-by-user.txt')), 'mine');
  assert.equal(readText(path.join(backup, '.werkschaft-committed')), BACKUP);
});

test('bundle-type flipping under the lock skips both sweeps', async (t) => {
  const fx = fixture(t);
  writeManifest(fx);
  const backup = makeBackup(fx);
  const updater = makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta() });
  const markerPath = path.join(fx.resourcesDir, 'bundle-type');
  const entered = deferred(), gate = deferred();
  let reads = 0;
  const readFile = async (p, ...args) => {
    if (p === markerPath) {
      reads += 1;
      if (reads === 2) {
        entered.resolve();
        await gate.promise;
      }
    }
    return fs.promises.readFile(p, ...args);
  };
  const logs = [], killCalls = [];
  const run = sweep(fx, { fs: wrapFs({ readFile }), logs, processKill: absentKill(killCalls) });
  await entered.promise;
  fs.writeFileSync(markerPath, 'msi\n');
  gate.resolve();
  assert.deepEqual(await run, { removed: 0, skipped: 1, failed: 0 });
  assert.ok(logs.some(m => m.includes('no longer nsis under lock')), logs.join('\n'));
  assertBackupIntact(backup);
  assert.ok(fs.existsSync(path.join(updater, UPDATER_EXE)));
  assert.deepEqual(killCalls, []);
  assert.equal(fs.existsSync(fx.lockPath), false);
});

test('symlinks are never followed in marker, backup children, or candidates', { skip: process.platform === 'win32' && 'symlink creation needs privilege on Windows' }, async (t) => {
  // Symlinked bundle-type marker: not an NSIS install.
  {
    const fx = fixture(t, { marker: null });
    writeManifest(fx);
    const backup = makeBackup(fx);
    const realMarker = path.join(fx.root, 'real-marker');
    fs.writeFileSync(realMarker, 'nsis\n');
    fs.symlinkSync(realMarker, path.join(fx.resourcesDir, 'bundle-type'));
    assert.deepEqual(await sweep(fx), { removed: 0, skipped: 0, failed: 0 });
    assertBackupIntact(backup);
  }
  // Symlinked owned children keep their outside targets byte-for-byte.
  {
    const fx = fixture(t);
    writeManifest(fx);
    const backup = makeBackup(fx);
    const outsideFile = path.join(fx.root, 'outside.txt');
    fs.writeFileSync(outsideFile, 'outside');
    fs.rmSync(path.join(backup, 'shared.dll'));
    fs.symlinkSync(outsideFile, path.join(backup, 'shared.dll'));
    const outsideDir = path.join(fx.root, 'outside-dir');
    fs.mkdirSync(outsideDir);
    fs.writeFileSync(path.join(outsideDir, 'keep.txt'), 'keep');
    fs.rmSync(path.join(backup, 'daemon'), { recursive: true });
    fs.symlinkSync(outsideDir, path.join(backup, 'daemon'), 'dir');
    assert.deepEqual(await sweep(fx), { removed: 0, skipped: 1, failed: 0 });
    assert.equal(readText(outsideFile), 'outside');
    assert.equal(readText(path.join(outsideDir, 'keep.txt')), 'keep');
    assert.ok(fs.lstatSync(path.join(backup, 'shared.dll')).isSymbolicLink());
    assert.equal(readText(path.join(backup, '.werkschaft-committed')), BACKUP);
    assert.equal(fs.existsSync(path.join(backup, 'werkschaft-desktop.exe')), false);
  }
  // Symlinked backup and updater candidates are preserved with their targets.
  {
    const fx = fixture(t);
    writeManifest(fx);
    const realBackup = path.join(fx.root, 'elsewhere-backup');
    fs.mkdirSync(realBackup);
    fs.writeFileSync(path.join(realBackup, '.werkschaft-committed'), '.old-5-5-5');
    fs.symlinkSync(realBackup, path.join(fx.installDir, '.old-5-5-5'), 'dir');
    const realUpdater = makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta() });
    fs.renameSync(realUpdater, path.join(fx.root, 'elsewhere-updater'));
    fs.symlinkSync(path.join(fx.root, 'elsewhere-updater'), realUpdater, 'dir');
    assert.deepEqual(await sweep(fx), { removed: 0, skipped: 2, failed: 0 });
    assert.equal(readText(path.join(realBackup, '.werkschaft-committed')), '.old-5-5-5');
    assert.ok(fs.existsSync(path.join(fx.root, 'elsewhere-updater', UPDATER_EXE)));
  }
});

test('non-matching temp names are not updater candidates', async (t) => {
  const fx = fixture(t);
  const names = [
    'Werkschaft-0.56.0-updater-abcde',
    'Werkschaft-0.56.0-updater-abcdefg',
    'Werkschaft-0.56-updater-abcdef',
    'Werkschaft-0.56.0-updater-abc!ef',
    'werkschaft-0.56.0-updater-abcdef',
    'Werkschaft-0.56.0-updater-',
    'Other-0.56.0-updater-abcdef',
  ];
  for (const name of names) makeUpdaterDir(fx, name, { meta: null, exe: 'payload.bin' });
  const killCalls = [];
  assert.deepEqual(await sweep(fx, { processKill: absentKill(killCalls) }),
    { removed: 0, skipped: 0, failed: 0 });
  assert.deepEqual(killCalls, []);
  for (const name of names) assert.ok(fs.existsSync(path.join(fx.tmpdir, name, 'payload.bin')), name);
});

test('a regular file with an updater-matching name is preserved', async (t) => {
  const fx = fixture(t);
  writeManifest(fx);
  const backup = makeBackup(fx);
  const file = path.join(fx.tmpdir, UPDATER_DIR);
  fs.writeFileSync(file, 'not a dir');
  assert.deepEqual(await sweep(fx), { removed: 1, skipped: 1, failed: 0 });
  assert.equal(fs.existsSync(backup), false);
  assert.equal(readText(file), 'not a dir');
});

test('updater dirs need strict metadata and positive ESRCH absence', async (t) => {
  const positives = [
    ['valid with exe', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta() })],
    ['valid without exe', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta(), exe: false })],
    ['canary version', (fx) => makeUpdaterDir(fx, 'Werkschaft-0.56.0-canary.2-updater-abc123', {
      meta: updaterMeta({
        directory: 'Werkschaft-0.56.0-canary.2-updater-abc123',
        installer: 'Werkschaft-0.56.0-canary.2-installer0123456789ab.exe',
      }),
      exe: 'Werkschaft-0.56.0-canary.2-installer0123456789ab.exe',
    })],
  ];
  for (const [label, setup] of positives) {
    const fx = fixture(t);
    const dir = setup(fx);
    const killCalls = [];
    assert.deepEqual(await sweep(fx, { processKill: absentKill(killCalls) }),
      { removed: 1, skipped: 0, failed: 0 }, label);
    assert.deepEqual(killCalls, [[777, 0]], label);
    assert.equal(fs.existsSync(dir), false, label);
  }

  const negatives = [
    ['unmarked legacy', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: null, exe: 'anything.bin' })],
    ['malformed JSON', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: '{nope', exe: 'x.exe' })],
    ['meta version 2', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta({ version: 2 }) })],
    ['extra key', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta({ note: 'x' }) })],
    ['missing installer key', (fx) => {
      const meta = updaterMeta();
      delete meta.installer;
      return makeUpdaterDir(fx, UPDATER_DIR, { meta });
    }],
    ['pid string', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta({ pid: '777' }) })],
    ['pid zero', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta({ pid: 0 }) })],
    ['pid negative', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta({ pid: -1 }) })],
    ['pid fractional', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta({ pid: 1.5 }) })],
    ['pid too large', (fx) => makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta({ pid: 2147483648 }) })],
    ['directory mismatch', (fx) => makeUpdaterDir(fx, UPDATER_DIR,
      { meta: updaterMeta({ directory: 'Werkschaft-0.1.0-updater-zz9999' }) })],
    ['installer uppercase hex', (fx) => makeUpdaterDir(fx, UPDATER_DIR, {
      meta: updaterMeta({ installer: 'Werkschaft-0.56.0-installerABCDEF012345.exe' }),
      exe: 'Werkschaft-0.56.0-installerABCDEF012345.exe',
    })],
    ['installer short hex', (fx) => makeUpdaterDir(fx, UPDATER_DIR, {
      meta: updaterMeta({ installer: 'Werkschaft-0.56.0-installer0123456789a.exe' }),
      exe: 'Werkschaft-0.56.0-installer0123456789a.exe',
    })],
    ['installer msi name', (fx) => makeUpdaterDir(fx, UPDATER_DIR, {
      meta: updaterMeta({ installer: 'Werkschaft-0.56.0-installer0123456789ab.msi' }),
      exe: 'Werkschaft-0.56.0-installer0123456789ab.msi',
    })],
    ['unknown extra entry', (fx) => makeUpdaterDir(fx, UPDATER_DIR,
      { meta: updaterMeta(), extra: ['keep.dat'] })],
    ['installer entry is a directory', (fx) => {
      const dir = makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta(), exe: false });
      fs.mkdirSync(path.join(dir, UPDATER_EXE));
      return dir;
    }],
    ['metadata is a directory', (fx) => {
      const dir = makeUpdaterDir(fx, UPDATER_DIR, { meta: null });
      fs.mkdirSync(path.join(dir, META_FILE));
      return dir;
    }],
  ];
  for (const [label, setup] of negatives) {
    const fx = fixture(t);
    const dir = setup(fx);
    const killCalls = [];
    assert.deepEqual(await sweep(fx, { processKill: absentKill(killCalls) }),
      { removed: 0, skipped: 1, failed: 0 }, label);
    assert.deepEqual(killCalls, [], `${label}: liveness never probed`);
    assert.ok(fs.existsSync(dir), label);
  }
});

test('updater liveness: only ESRCH-positive absence deletes', async (t) => {
  const cases = [
    ['live pid', () => {}, false],
    ['EPERM (ambiguous or reused)', () => { throw coded('EPERM'); }, false],
    ['uncoded error', () => { throw new Error('boom'); }, false],
    ['ESRCH on a plain object', () => { throw { code: 'ESRCH' }; }, true],
    ['kill not a function', null, false],
  ];
  for (const [label, behavior, deletes] of cases) {
    const fx = fixture(t);
    const dir = makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta() });
    const killCalls = [];
    const processKill = behavior === null ? null : (pid, signal) => {
      killCalls.push([pid, signal]);
      return behavior(pid, signal);
    };
    const counts = await sweep(fx, { processKill });
    if (deletes) {
      assert.deepEqual(counts, { removed: 1, skipped: 0, failed: 0 }, label);
      assert.equal(fs.existsSync(dir), false, label);
    } else {
      assert.deepEqual(counts, { removed: 0, skipped: 1, failed: 0 }, label);
      assert.ok(fs.existsSync(path.join(dir, META_FILE)), label);
      assert.ok(fs.existsSync(path.join(dir, UPDATER_EXE)), label);
    }
    assert.deepEqual(killCalls, behavior === null ? [] : [[777, 0]], label);
  }
});

test('a locked updater exe fails and keeps the metadata evidence', async (t) => {
  const fx = fixture(t);
  const dir = makeUpdaterDir(fx, UPDATER_DIR, { meta: updaterMeta() });
  const target = path.join(dir, UPDATER_EXE);
  const unlink = async (p) => {
    if (p === target) throw coded('EBUSY');
    return fs.promises.unlink(p);
  };
  assert.deepEqual(await sweep(fx, { fs: wrapFs({ unlink }) }),
    { removed: 0, skipped: 0, failed: 1 });
  assert.ok(fs.existsSync(target));
  assert.ok(fs.existsSync(path.join(dir, META_FILE)));
  assert.deepEqual(await sweep(fx), { removed: 1, skipped: 0, failed: 0 });
  assert.equal(fs.existsSync(dir), false);
});

// --- real installWindows handoff, driven into the sweep ---------------------

const MZ_BYTES = Buffer.concat([Buffer.from('MZ'), Buffer.alloc(16)]);
const fixedRandom = () => Buffer.from('a1b2c3d4e5f6', 'hex');

function fakeInstallerSpawn(pid) {
  const calls = [], children = [];
  const spawn = (file, args, options) => {
    calls.push({ file, args, options });
    const child = new EventEmitter();
    child.pid = pid;
    child.unref = () => { child.unrefed = true; };
    children.push(child);
    setImmediate(() => {
      child.emit('spawn');
      child.emit('exit', 0, null);
    });
    return child;
  };
  return { spawn, calls, children };
}

test('real installWindows handoff is swept only on positive installer absence', async (t) => {
  for (const [label, behavior, deletes] of [
    ['absent (ESRCH)', () => { throw coded('ESRCH'); }, true],
    ['live', () => {}, false],
    ['ambiguous (EPERM)', () => { throw coded('EPERM'); }, false],
  ]) {
    const fx = fixture(t);
    const { spawn, children } = fakeInstallerSpawn(424242);
    const res = await inst.installWindows({
      bytes: MZ_BYTES, bundleType: 'nsis', version: '0.56.0-canary.2',
      spawn, tmpdir: fx.tmpdir, random: fixedRandom,
    });
    const dir = path.dirname(res.file);
    assert.equal(path.basename(res.file), 'Werkschaft-0.56.0-canary.2-installera1b2c3d4e5f6.exe', label);
    assert.match(path.basename(dir), /^Werkschaft-0\.56\.0-canary\.2-updater-[A-Za-z0-9]{6}$/, label);
    // The recorded pid is the detached child's own, never this process's.
    assert.equal(children[0].pid, 424242, label);
    assert.equal(children[0].unrefed, true, label);
    const meta = JSON.parse(readText(path.join(dir, META_FILE)));
    assert.deepEqual(meta, {
      version: 1, pid: 424242,
      installer: 'Werkschaft-0.56.0-canary.2-installera1b2c3d4e5f6.exe',
      directory: path.basename(dir),
    }, label);

    const killCalls = [];
    const counts = await sweep(fx, {
      processKill: (pid, signal) => { killCalls.push([pid, signal]); return behavior(pid, signal); },
    });
    assert.deepEqual(killCalls, [[424242, 0]], label);
    if (deletes) {
      assert.deepEqual(counts, { removed: 1, skipped: 0, failed: 0 }, label);
      assert.equal(fs.existsSync(dir), false, label);
    } else {
      assert.deepEqual(counts, { removed: 0, skipped: 1, failed: 0 }, label);
      assert.equal(readText(path.join(dir, META_FILE)), `${JSON.stringify(meta)}\n`, label);
      assert.ok(fs.existsSync(res.file), label);
    }
  }
});

test('installWindows without a valid detached pid leaves an unmarked dir the sweep preserves', async (t) => {
  for (const pid of [undefined, 0, -3, 1.5, 2147483648]) {
    const fx = fixture(t);
    const { spawn, children } = fakeInstallerSpawn(pid);
    await assert.rejects(inst.installWindows({
      bytes: MZ_BYTES, bundleType: 'nsis', version: '1.3.0',
      spawn, tmpdir: fx.tmpdir, random: fixedRandom,
    }), /did not report a process id/, String(pid));
    assert.equal(children[0].unrefed, true, String(pid));
    const [dirName] = fs.readdirSync(fx.tmpdir);
    const dir = path.join(fx.tmpdir, dirName);
    assert.deepEqual(fs.readdirSync(dir), ['Werkschaft-1.3.0-installera1b2c3d4e5f6.exe'], String(pid));
    const killCalls = [];
    assert.deepEqual(await sweep(fx, { processKill: absentKill(killCalls) }),
      { removed: 0, skipped: 1, failed: 0 }, String(pid));
    assert.deepEqual(killCalls, [], String(pid));
    assert.ok(fs.existsSync(path.join(dir, 'Werkschaft-1.3.0-installera1b2c3d4e5f6.exe')), String(pid));
  }
});

test('spawn failure and MSI handoffs publish no metadata for the sweep to trust', async (t) => {
  // Spawn error: the child never started, so no pid is ever recorded.
  {
    const fx = fixture(t);
    const spawn = () => {
      const child = new EventEmitter();
      child.pid = 424242;
      child.unref = () => { child.unrefed = true; };
      setImmediate(() => child.emit('error', Object.assign(new Error('nope'), { code: 'ENOENT' })));
      return child;
    };
    await assert.rejects(inst.installWindows({
      bytes: MZ_BYTES, bundleType: 'nsis', version: '1.3.0',
      spawn, tmpdir: fx.tmpdir, random: fixedRandom,
    }), /nope/);
    const killCalls = [];
    assert.deepEqual(await sweep(fx, { processKill: absentKill(killCalls) }),
      { removed: 0, skipped: 1, failed: 0 });
    assert.deepEqual(killCalls, []);
  }
  // MSI: detached spawn only, deliberately no updater metadata.
  {
    const fx = fixture(t);
    const { spawn, children } = fakeInstallerSpawn(424242);
    const msiBytes = Buffer.concat([Buffer.from('d0cf11e0a1b11ae1', 'hex'), Buffer.alloc(16)]);
    const res = await inst.installWindows({
      bytes: msiBytes, bundleType: 'msi', version: '1.3.0', env: { SYSTEMROOT: 'C:\\Windows' },
      spawn, tmpdir: fx.tmpdir, random: fixedRandom,
    });
    assert.equal(children[0].unrefed, true);
    assert.equal(path.basename(res.file), 'Werkschaft-1.3.0-installera1b2c3d4e5f6.msi');
    assert.equal(fs.existsSync(path.join(path.dirname(res.file), META_FILE)), false);
    const killCalls = [];
    assert.deepEqual(await sweep(fx, { processKill: absentKill(killCalls) }),
      { removed: 0, skipped: 1, failed: 0 });
    assert.deepEqual(killCalls, []);
    assert.ok(fs.existsSync(res.file));
  }
});
