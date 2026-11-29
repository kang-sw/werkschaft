'use strict';
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const inst = require('../electron/update-install.cjs');
const { targz, appEntries } = require('./update-fixtures.cjs');

function tmp(t) {
  const dir = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'update-install-test-')));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

function installed(root, marker = 'old') {
  const bundle = path.join(root, 'Werkschaft.app');
  fs.mkdirSync(path.join(bundle, 'Contents/MacOS'), { recursive: true });
  fs.writeFileSync(path.join(bundle, 'Contents/MacOS/Werkschaft'), marker, { mode: 0o755 });
  return bundle;
}

// A spawn double: records calls, then exits (or spawns) as told.
function fakeSpawn(calls, { code = 0, onRun } = {}) {
  return (file, args, options) => {
    calls.push({ file, args, options });
    const child = new EventEmitter();
    child.unref = () => { child.unrefed = true; };
    setImmediate(() => {
      Promise.resolve(onRun?.(file, args)).then(() => {
        child.emit('spawn');
        child.emit('exit', code, null);
      });
    });
    return child;
  };
}

// fs with selected promise methods overridden.
function fsWith(overrides) {
  return { ...fs, promises: { ...fs.promises, ...overrides } };
}

const bundleFiles = (bundle) => fs.readFileSync(path.join(bundle, 'Contents/MacOS/Werkschaft'), 'utf8');
const leftovers = (root) => fs.readdirSync(root).filter(name => name !== 'Werkschaft.app');

test('bundle path and bundle type come from execPath', (t) => {
  assert.equal(inst.macBundlePath('/Applications/Werkschaft.app/Contents/MacOS/Werkschaft'), '/Applications/Werkschaft.app');
  assert.equal(inst.macBundlePath('/Applications/My Werkschaft.app/Contents/MacOS/Werkschaft'), '/Applications/My Werkschaft.app');
  assert.equal(inst.macBundlePath('/usr/local/bin/Werkschaft'), null);
  assert.equal(inst.macBundlePath('/x/Electron.app/Contents/MacOS/Electron'), null);
  const root = tmp(t);
  const bundle = installed(root);
  const exe = path.join(bundle, 'Contents/MacOS/Werkschaft');
  assert.equal(inst.detectBundleType({ platform: 'darwin', execPath: exe }), 'app');
  fs.mkdirSync(path.join(bundle, 'Contents/Resources'));
  fs.writeFileSync(path.join(bundle, 'Contents/Resources/bundle-type'), 'dmg-dev\n');
  assert.equal(inst.detectBundleType({ platform: 'darwin', execPath: exe }), null);
  const files = new Map();
  const winFs = { readFileSync: (f) => { if (files.has(f)) return files.get(f); throw new Error('ENOENT'); }, existsSync: (f) => files.has(f) };
  const winExe = 'C:\\Users\\u\\AppData\\Local\\Werkschaft\\werkschaft-desktop.exe';
  assert.equal(inst.detectBundleType({ platform: 'win32', execPath: winExe, fs: winFs }), null);
  files.set('C:\\Users\\u\\AppData\\Local\\Werkschaft\\uninstall.exe', '');
  assert.equal(inst.detectBundleType({ platform: 'win32', execPath: winExe, fs: winFs }), 'nsis');
  files.set('C:\\Users\\u\\AppData\\Local\\Werkschaft\\resources\\bundle-type', 'msi');
  assert.equal(inst.detectBundleType({ platform: 'win32', execPath: winExe, fs: winFs }), 'msi');
  assert.equal(inst.detectBundleType({ platform: 'win32', execPath: 'C:\\x\\electron.exe', fs: winFs }), null);
  assert.equal(inst.detectBundleType({ platform: 'linux', execPath: '/usr/bin/werkschaft' }), null);
});

test('installs a valid bundle by rename and removes the previous one', async (t) => {
  const root = tmp(t);
  const bundle = installed(root);
  const result = await inst.installMac({ bytes: targz(appEntries({ marker: 'fresh' })), bundle, spawn: fakeSpawn([]) });
  assert.equal(result.bundle, bundle);
  assert.match(bundleFiles(bundle), /fresh/);
  assert.equal(fs.statSync(path.join(bundle, 'Contents/MacOS/Werkschaft')).mode & 0o777, 0o755);
  assert.deepEqual(leftovers(root), []);
});

test('refuses bad layouts and leaves the installed bundle untouched', async (t) => {
  const cases = {
    'wrong CFBundleExecutable': [appEntries({ exe: 'Other' }), /another executable/],
    'extra top-level entry': [[...appEntries(), { name: 'Extra.app/x', data: 'x' }], /unexpected top-level entry: Extra.app/],
    'dot-dot entry': [[...appEntries(), { name: 'Werkschaft.app/../../escape', data: 'x' }], /leaves the bundle/],
    'symlink escape': [[...appEntries(), { name: 'Werkschaft.app/Contents/out', type: 'symlink', linkname: '../../..' }], /link escapes/],
    'missing executable': [appEntries().filter(e => !e.name.endsWith('MacOS/Werkschaft')), /no executable/],
    'no Info.plist': [appEntries().filter(e => !e.name.endsWith('Info.plist')), /no Info.plist/],
  };
  for (const [label, [entries, expected]] of Object.entries(cases)) {
    const root = tmp(t);
    const bundle = installed(root);
    await assert.rejects(inst.installMac({ bytes: targz(entries), bundle, spawn: fakeSpawn([]) }), expected, label);
    assert.equal(bundleFiles(bundle), 'old', label);
    assert.deepEqual(leftovers(root), [], label);
    assert.equal(fs.existsSync(path.join(root, 'escape')), false, label);
  }
});

test('a failed second rename puts the previous bundle back', async (t) => {
  const root = tmp(t);
  const bundle = installed(root);
  const rename = async (from, to) => {
    if (to === bundle && !path.basename(from).startsWith('Werkschaft.app.old-')) throw Object.assign(new Error('busy'), { code: 'EBUSY' });
    return fs.promises.rename(from, to);
  };
  await assert.rejects(inst.installMac({ bytes: targz(appEntries()), bundle, fs: fsWith({ rename }), spawn: fakeSpawn([]) }), /busy/);
  assert.equal(bundleFiles(bundle), 'old');
  assert.deepEqual(leftovers(root), []);
});

test('EPERM on the swap falls back to an administrator AppleScript doing the same moves', async (t) => {
  const root = tmp(t);
  const bundle = installed(root);
  const calls = [];
  const rename = async (from, to) => {
    if (from === bundle) throw Object.assign(new Error('denied'), { code: 'EPERM' });
    return fs.promises.rename(from, to);
  };
  // Run the script's shell command for real, as the admin prompt would.
  const onRun = (file, args) => {
    const match = /^do shell script "(.*)" with administrator privileges$/s.exec(args[1]);
    assert.ok(match, args[1]);
    const command = match[1].replace(/\\"/g, '"').replace(/\\\\/g, '\\');
    const { status } = require('node:child_process').spawnSync('/bin/sh', ['-c', command]);
    assert.equal(status, 0);
  };
  await inst.installMac({ bytes: targz(appEntries({ marker: 'admin' })), bundle, fs: fsWith({ rename }), spawn: fakeSpawn(calls, { onRun }) });
  assert.equal(calls.length, 1);
  assert.equal(calls[0].file, '/usr/bin/osascript');
  assert.equal(calls[0].args[0], '-e');
  assert.match(bundleFiles(bundle), /admin/);
  assert.deepEqual(leftovers(root), []);
});

test('a parent folder without write access stages in temp and uses the admin path', async (t) => {
  const root = tmp(t);
  const temp = tmp(t);
  const bundle = installed(root);
  const calls = [];
  const mkdtemp = async (prefix) => {
    if (prefix.startsWith(root)) throw Object.assign(new Error('denied'), { code: 'EACCES' });
    return fs.promises.mkdtemp(prefix);
  };
  await assert.rejects(inst.installMac({ bytes: targz(appEntries()), bundle, tmpdir: temp, fs: fsWith({ mkdtemp }),
    spawn: fakeSpawn(calls, { code: 1 }) }), /exited with 1/);
  assert.equal(calls[0].file, '/usr/bin/osascript');
  assert.ok(calls[0].args[1].includes(temp));
  assert.equal(bundleFiles(bundle), 'old');
  assert.deepEqual(fs.readdirSync(temp), []);
});

test('the privileged script quotes paths for sh inside an AppleScript string', () => {
  const script = inst.privilegedSwapScript(`/Apps/It's "W".app`, '/t/s/Werkschaft.app', `/Apps/It's "W".app.old-1`, '/t/s');
  assert.ok(script.startsWith('do shell script "mv -f '));
  assert.ok(script.endsWith('" with administrator privileges'));
  assert.ok(script.includes(`'/Apps/It'\\\\''s \\"W\\".app'`), script);
  assert.ok(!/[^\\]"[^ ]/.test(script.slice('do shell script "'.length, -'" with administrator privileges'.length)));
});

test('relaunch opens a new instance of the bundle', () => {
  const calls = [];
  inst.relaunchMac({ bundle: '/Applications/Werkschaft.app', spawn: fakeSpawn(calls) });
  assert.deepEqual(calls[0].args, ['-n', '/Applications/Werkschaft.app']);
  assert.equal(calls[0].file, '/usr/bin/open');
  assert.equal(calls[0].options.detached, true);
});

test('Windows NSIS and MSI start with the plugin passive-update arguments', async (t) => {
  const temp = tmp(t);
  const calls = [];
  const exe = Buffer.concat([Buffer.from('MZ'), Buffer.alloc(30)]);
  const nsis = await inst.installWindows({ bytes: exe, bundleType: 'nsis', version: '1.3.0', spawn: fakeSpawn(calls), tmpdir: temp });
  assert.equal(calls[0].file, nsis.file);
  assert.deepEqual(calls[0].args, ['/P /UPDATE /R /ARGS']);
  assert.equal(calls[0].options.detached, true);
  assert.equal(calls[0].options.windowsVerbatimArguments, true);
  assert.ok(path.basename(nsis.file).startsWith('Werkschaft-1.3.0-installer') && nsis.file.endsWith('.exe'));
  assert.deepEqual(fs.readFileSync(nsis.file), exe);
  const msiBytes = Buffer.concat([Buffer.from('d0cf11e0a1b11ae1', 'hex'), Buffer.alloc(30)]);
  const msi = await inst.installWindows({ bytes: msiBytes, bundleType: 'msi', version: '1.3.0', env: { SYSTEMROOT: 'C:\\Windows' },
    spawn: fakeSpawn(calls), tmpdir: temp });
  assert.equal(calls[1].file, 'C:\\Windows\\System32\\msiexec.exe');
  assert.deepEqual(calls[1].args, [`/i "${msi.file}" /passive /promptrestart AUTOLAUNCHAPP=True LAUNCHAPPARGS=""`]);
  await inst.installWindows({ bytes: msiBytes, bundleType: 'msi', version: '1.3.0', spawn: fakeSpawn(calls), tmpdir: temp });
  assert.equal(calls[2].file, 'msiexec.exe');
  await assert.rejects(inst.installWindows({ bytes: msiBytes, bundleType: 'nsis', version: '1.3.0', spawn: fakeSpawn(calls), tmpdir: temp }),
    /not a Windows installer/);
  assert.equal(inst.nsisParameters(['--flag', 'a b', 'x/y']), '/P /UPDATE /R /ARGS --flag "a b" "x/y"');
  assert.equal(inst.escapeNsisArg('say "hi"\\'), '"say \\"hi\\"\\\\"');
  assert.equal(inst.escapeMsiArg(''), '""""');
  assert.equal(inst.escapeMsiArg('plain'), 'plain');
  assert.equal(inst.escapeMsiArg('--opt=a b'), '--opt=""a b""');
  assert.equal(inst.escapeMsiArg('a b'), '""a b""');
});

test('a spawn error rejects instead of quitting', async (t) => {
  const spawn = () => {
    const child = new EventEmitter();
    setImmediate(() => child.emit('error', Object.assign(new Error('nope'), { code: 'ENOENT' })));
    return child;
  };
  await assert.rejects(inst.installWindows({ bytes: Buffer.from('MZxx'), bundleType: 'nsis', version: '1.0.0', spawn, tmpdir: tmp(t) }), /nope/);
});
