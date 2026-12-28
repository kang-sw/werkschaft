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
    child.pid = 424242;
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

test('portable marker is distinct from legacy Windows installer detection', () => {
  const reads = [];
  assert.equal(inst.detectBundleType({ platform: 'win32', execPath: 'E:\\Apps\\werkschaft-desktop.exe',
    fs: { readFileSync: file => { reads.push(file); return 'portable\n'; } },
    installDir() { assert.fail('marker avoids registry process'); } }), 'portable');
  assert.deepEqual(reads, ['E:\\Apps\\resources\\bundle-type']);
});

test('bundle path and bundle type come from execPath', (t) => {
  assert.equal(inst.macBundlePath('/Applications/Werkschaft.app/Contents/MacOS/Werkschaft'), '/Applications/Werkschaft.app');
  assert.equal(inst.macBundlePath('/Applications/My Werkschaft.app/Contents/MacOS/Werkschaft'), '/Applications/My Werkschaft.app');
  assert.equal(inst.macBundlePath('/usr/local/bin/Werkschaft'), null);
  assert.equal(inst.macBundlePath('/x/Electron.app/Contents/MacOS/Electron'), null);
  const exe = '/Applications/Werkschaft.app/Contents/MacOS/Werkschaft';
  const marker = '/Applications/Werkschaft.app/Contents/Resources/bundle-type';
  const macFiles = new Map();
  const macFs = { readFileSync: file => { if (macFiles.has(file)) return macFiles.get(file); throw new Error('ENOENT'); } };
  assert.equal(inst.detectBundleType({ platform: 'darwin', execPath: exe, fs: macFs }), 'app');
  macFiles.set(marker, 'app\n');
  assert.equal(inst.detectBundleType({ platform: 'darwin', execPath: exe, fs: macFs }), 'app');
  macFiles.set(marker, 'dmg-dev\n');
  assert.equal(inst.detectBundleType({ platform: 'darwin', execPath: exe, fs: macFs }), null);
  const files = new Map();
  const winFs = { readFileSync: (f) => { if (files.has(f)) return files.get(f); throw new Error('ENOENT'); }, existsSync: (f) => files.has(f) };
  const winExe = 'C:\\Users\\u\\AppData\\Local\\Werkschaft\\werkschaft-desktop.exe';
  const noKey = () => null;
  assert.equal(inst.detectBundleType({ platform: 'win32', execPath: winExe, fs: winFs, installDir: noKey }), null);
  files.set('C:\\Users\\u\\AppData\\Local\\Werkschaft\\uninstall.exe', '');
  assert.equal(inst.detectBundleType({ platform: 'win32', execPath: winExe, fs: winFs, installDir: noKey }), 'nsis');
  files.set('C:\\Users\\u\\AppData\\Local\\Werkschaft\\resources\\bundle-type', 'msi');
  assert.equal(inst.detectBundleType({ platform: 'win32', execPath: winExe, fs: winFs, installDir: noKey }), 'msi');
  assert.equal(inst.detectBundleType({ platform: 'win32', execPath: 'C:\\x\\electron.exe', fs: winFs, installDir: noKey }), null);
  assert.equal(inst.detectBundleType({ platform: 'linux', execPath: '/usr/bin/werkschaft' }), null);
});

test('Windows without a marker or NSIS uninstaller is msi only when the Tauri MSI recorded this directory', () => {
  const files = new Map();
  const winFs = { readFileSync: (f) => { if (files.has(f)) return files.get(f); throw new Error('ENOENT'); }, existsSync: (f) => files.has(f) };
  const exe = 'C:\\Program Files\\Werkschaft\\werkschaft-desktop.exe';
  const asked = [];
  const probe = recorded => key => { asked.push(key); return recorded; };
  const detect = recorded => inst.detectBundleType({ platform: 'win32', execPath: exe, fs: winFs, installDir: probe(recorded) });
  assert.equal(detect('C:\\Program Files\\Werkschaft\\'), 'msi');
  assert.deepEqual(asked, ['HKCU\\Software\\werkschaft\\Werkschaft']);
  for (const same of ['C:\\Program Files\\Werkschaft', 'c:\\PROGRAM FILES\\werkschaft\\', 'C:/Program Files/Werkschaft/']) {
    assert.equal(detect(same), 'msi', same);
  }
  // A key left by another install, or one naming no directory, claims nothing.
  for (const other of [null, '', 'D:\\Program Files\\Werkschaft\\', 'C:\\Program Files', 'C:\\Program Files\\Werkschaft\\app',
    'C:\\Program Files\\Werkschaft2', '\\Program Files\\Werkschaft', 'Werkschaft']) {
    assert.equal(detect(other), null, String(other));
  }
  // A marker or the NSIS uninstaller decides first; the registry is not asked.
  asked.length = 0;
  files.set('C:\\Program Files\\Werkschaft\\Uninstall Werkschaft.exe', '');
  assert.equal(detect('C:\\Program Files\\Werkschaft'), 'nsis');
  files.set('C:\\Program Files\\Werkschaft\\resources\\bundle-type', 'dev');
  assert.equal(detect('C:\\Program Files\\Werkschaft'), null);
  assert.deepEqual(asked, []);
});

test('a portable marker outranks an NSIS uninstaller and any MSI record', () => {
  const dir = 'D:\\Tools\\Werkschaft';
  const winFs = { readFileSync: () => 'portable\n', existsSync: () => true };
  for (const recorded of [dir, 'C:\\Program Files\\Werkschaft', null]) {
    assert.equal(inst.detectBundleType({ platform: 'win32', execPath: `${dir}\\werkschaft-desktop.exe`, fs: winFs,
      installDir: () => recorded }), 'portable');
  }
});

test('registryInstallDir reads the InstallDir value on a Windows host only', () => {
  const calls = [];
  const recorded = 'D:\\프로그램\\Werkschaft\\';
  const ok = (file, args, options) => {
    calls.push({ file, args, options });
    return `${Buffer.from(recorded, 'utf8').toString('base64')}\r\n`;
  };
  const env = { SystemRoot: 'C:\\Windows' };
  const read = (execFileSync, hostPlatform = 'win32') =>
    inst.registryInstallDir(inst.LEGACY_MSI_KEY, { execFileSync, env, hostPlatform });
  assert.equal(read(ok), recorded);
  assert.equal(calls[0].file, 'C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe');
  assert.deepEqual(calls[0].args.slice(0, 3), ['-NoProfile', '-NonInteractive', '-Command']);
  assert.ok(calls[0].args[3].includes("-LiteralPath 'HKCU:\\Software\\werkschaft\\Werkschaft' -Name InstallDir"));
  assert.equal(calls[0].options.windowsHide, true);
  assert.equal(calls[0].options.timeout, 5000);
  assert.equal(read(() => { throw Object.assign(new Error('exit 1'), { status: 1 }); }), null);
  assert.equal(read(() => ''), null);
  assert.equal(read(ok, 'darwin'), null);
  assert.equal(calls.length, 1);
});

test('installs a valid bundle by rename and removes the previous one', { skip: process.platform === 'win32' && 'requires POSIX execute bits and unprivileged bundle symlinks' }, async (t) => {
  const root = tmp(t);
  const bundle = installed(root);
  const result = await inst.installMac({ bytes: targz(appEntries({ marker: 'fresh' })), bundle, spawn: fakeSpawn([]) });
  assert.equal(result.bundle, bundle);
  assert.match(bundleFiles(bundle), /fresh/);
  assert.equal(fs.statSync(path.join(bundle, 'Contents/MacOS/Werkschaft')).mode & 0o777, 0o755);
  assert.deepEqual(leftovers(root), []);
});

test('refuses bad layouts and leaves the installed bundle untouched', async (t) => {
  // These rejection paths need no valid framework links on the host filesystem.
  const entries = (options) => appEntries(options).filter(e => !e.name.includes('/Frameworks/'));
  const cases = {
    'wrong CFBundleExecutable': [entries({ exe: 'Other' }), /another executable/],
    'extra top-level entry': [[...entries(), { name: 'Extra.app/x', data: 'x' }], /unexpected top-level entry: Extra.app/],
    'dot-dot entry': [[...entries(), { name: 'Werkschaft.app/../../escape', data: 'x' }], /leaves the bundle/],
    'symlink escape': [[...entries(), { name: 'Werkschaft.app/Contents/out', type: 'symlink', linkname: '../../..' }], /link escapes/],
    'missing executable': [entries().filter(e => !e.name.endsWith('MacOS/Werkschaft')), /no executable/],
    'no Info.plist': [entries().filter(e => !e.name.endsWith('Info.plist')), /no Info.plist/],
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

test('a failed second rename puts the previous bundle back', { skip: process.platform === 'win32' && 'requires POSIX execute bits and unprivileged bundle symlinks' }, async (t) => {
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

test('EPERM on the swap falls back to an administrator AppleScript doing the same moves', { skip: process.platform === 'win32' && 'requires POSIX execute bits and unprivileged bundle symlinks' }, async (t) => {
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

test('a parent folder without write access stages in temp and uses the admin path', { skip: process.platform === 'win32' && 'requires POSIX execute bits and unprivileged bundle symlinks' }, async (t) => {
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
  assert.deepEqual(calls[0].args, ['/P /UPDATE /R /LANGUAGE=1033 /ARGS']);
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
  assert.equal(inst.nsisParameters(['--flag', 'a b', 'x/y']), '/P /UPDATE /R /LANGUAGE=1033 /ARGS --flag "a b" "x/y"');
  // /LANGUAGE= placement: ko* (string or lazy reader) -> 1042, else 1033, always before /ARGS.
  assert.equal(inst.nsisParameters(['--flag'], 'ko'), '/P /UPDATE /R /LANGUAGE=1042 /ARGS --flag');
  assert.equal(inst.nsisParameters([], 'ko-KR'), '/P /UPDATE /R /LANGUAGE=1042 /ARGS');
  assert.equal(inst.nsisParameters([], () => 'ko-KR'), '/P /UPDATE /R /LANGUAGE=1042 /ARGS');
  assert.equal(inst.nsisParameters([], 'en-US'), '/P /UPDATE /R /LANGUAGE=1033 /ARGS');
  assert.equal(inst.nsisParameters([], 'fr-FR'), '/P /UPDATE /R /LANGUAGE=1033 /ARGS');
  assert.equal(inst.nsisParameters([], () => { throw new Error('no locale'); }), '/P /UPDATE /R /LANGUAGE=1033 /ARGS');
  assert.equal(inst.escapeNsisArg('say "hi"\\'), '"say \\"hi\\"\\\\"');
  assert.equal(inst.escapeMsiArg(''), '""""');
  assert.equal(inst.escapeMsiArg('plain'), 'plain');
  assert.equal(inst.escapeMsiArg('--opt=a b'), '--opt=""a b""');
  assert.equal(inst.escapeMsiArg('a b'), '""a b""');
});

// The command line libuv builds under windowsVerbatimArguments: argv0, then
// every argument, joined by spaces, nothing quoted or escaped.
const verbatimCommandLine = call => [call.options.argv0 ?? call.file, ...call.args].join(' ');

test('installer paths with spaces are quoted on the verbatim command line', async (t) => {
  const temp = path.join(tmp(t), 'John Doe', 'Temp');
  fs.mkdirSync(temp, { recursive: true });
  const calls = [];
  const exe = Buffer.concat([Buffer.from('MZ'), Buffer.alloc(30)]);
  const nsis = await inst.installWindows({ bytes: exe, bundleType: 'nsis', version: '1.3.0', spawn: fakeSpawn(calls), tmpdir: temp });
  assert.ok(nsis.file.includes('John Doe'));
  assert.equal(calls[0].file, nsis.file, 'the image path itself stays unquoted');
  assert.equal(calls[0].options.argv0, `"${nsis.file}"`);
  assert.equal(verbatimCommandLine(calls[0]), `"${nsis.file}" /P /UPDATE /R /LANGUAGE=1033 /ARGS`);
  const msiBytes = Buffer.concat([Buffer.from('d0cf11e0a1b11ae1', 'hex'), Buffer.alloc(30)]);
  const msi = await inst.installWindows({ bytes: msiBytes, bundleType: 'msi', version: '1.3.0', env: { SYSTEMROOT: 'D:\\My Windows' },
    spawn: fakeSpawn(calls), tmpdir: temp });
  assert.equal(calls[1].file, 'D:\\My Windows\\System32\\msiexec.exe');
  assert.equal(verbatimCommandLine(calls[1]),
    `"D:\\My Windows\\System32\\msiexec.exe" /i "${msi.file}" /passive /promptrestart AUTOLAUNCHAPP=True LAUNCHAPPARGS=""`);
  assert.equal(inst.installerArgv0('C:\\Users\\John Doe\\x.exe'), '"C:\\Users\\John Doe\\x.exe"');
});

test('a spawn error rejects instead of quitting', async (t) => {
  const spawn = () => {
    const child = new EventEmitter();
    setImmediate(() => child.emit('error', Object.assign(new Error('nope'), { code: 'ENOENT' })));
    return child;
  };
  await assert.rejects(inst.installWindows({ bytes: Buffer.from('MZxx'), bundleType: 'nsis', version: '1.0.0', spawn, tmpdir: tmp(t) }), /nope/);
});

// Spawn double with a controllable pid; records unref so tests can prove the
// detached child never holds the parent, even on later handoff failures.
function pidSpawn(calls, pid) {
  const children = [];
  const spawn = (file, args, options) => {
    calls.push({ file, args, options });
    const child = new EventEmitter();
    child.pid = pid;
    child.unref = () => { child.unrefed = true; };
    children.push(child);
    setImmediate(() => { child.emit('spawn'); child.emit('exit', 0, null); });
    return child;
  };
  return { spawn, children };
}

const fixedHex = () => Buffer.from('a1b2c3d4e5f6', 'hex');
const mzBytes = () => Buffer.concat([Buffer.from('MZ'), Buffer.alloc(16)]);
const onlyDir = (temp) => path.join(temp, fs.readdirSync(temp)[0]);

test('NSIS handoff publishes updater metadata with the detached child pid before resolving', async (t) => {
  const temp = tmp(t);
  const calls = [];
  const { spawn, children } = pidSpawn(calls, 424242);
  const res = await inst.installWindows({ bytes: mzBytes(), bundleType: 'nsis', version: '0.56.0-canary.2',
    spawn, tmpdir: temp, random: fixedHex });
  const dir = path.dirname(res.file);
  assert.equal(path.basename(res.file), 'Werkschaft-0.56.0-canary.2-installera1b2c3d4e5f6.exe');
  assert.match(path.basename(dir), /^Werkschaft-0\.56\.0-canary\.2-updater-[A-Za-z0-9]{6}$/);
  assert.deepEqual(calls[0].args, ['/P /UPDATE /R /LANGUAGE=1033 /ARGS']);
  assert.equal(children[0].unrefed, true);
  // The recorded pid is the detached installer's own, never this process's:
  // the parent quits right after installWindows resolves.
  const raw = fs.readFileSync(path.join(dir, 'werkschaft-updater.json'), 'utf8');
  assert.ok(raw.endsWith('\n'));
  assert.deepEqual(JSON.parse(raw), { version: 1, pid: 424242,
    installer: path.basename(res.file), directory: path.basename(dir) });
  assert.deepEqual(fs.readdirSync(dir).sort(),
    ['Werkschaft-0.56.0-canary.2-installera1b2c3d4e5f6.exe', 'werkschaft-updater.json'].sort());
});

test('NSIS handoff never resolves without a valid child pid and publishes no metadata', async (t) => {
  for (const pid of [undefined, 0, -3, 1.5, 2147483648]) {
    const temp = tmp(t);
    const { spawn, children } = pidSpawn([], pid);
    await assert.rejects(inst.installWindows({ bytes: mzBytes(), bundleType: 'nsis', version: '1.3.0',
      spawn, tmpdir: temp, random: fixedHex }), /did not report a process id/, String(pid));
    assert.equal(children[0].unrefed, true, String(pid));
    assert.deepEqual(fs.readdirSync(onlyDir(temp)), ['Werkschaft-1.3.0-installera1b2c3d4e5f6.exe'], String(pid));
  }
});

test('spawn failures publish no updater metadata', async (t) => {
  const errorSpawn = () => {
    const child = new EventEmitter();
    child.pid = 424242;
    child.unref = () => { child.unrefed = true; };
    setImmediate(() => child.emit('error', Object.assign(new Error('nope'), { code: 'ENOENT' })));
    return child;
  };
  const temp = tmp(t);
  await assert.rejects(inst.installWindows({ bytes: mzBytes(), bundleType: 'nsis', version: '1.3.0',
    spawn: errorSpawn, tmpdir: temp, random: fixedHex }), /nope/);
  assert.deepEqual(fs.readdirSync(onlyDir(temp)), ['Werkschaft-1.3.0-installera1b2c3d4e5f6.exe']);
  const syncTemp = tmp(t);
  await assert.rejects(inst.installWindows({ bytes: mzBytes(), bundleType: 'nsis', version: '1.3.0',
    spawn: () => { throw new Error('sync boom'); }, tmpdir: syncTemp, random: fixedHex }), /sync boom/);
  assert.deepEqual(fs.readdirSync(onlyDir(syncTemp)), ['Werkschaft-1.3.0-installera1b2c3d4e5f6.exe']);
});

test('a failed metadata publish rejects, cleans its temp file, and still unrefs the child', async (t) => {
  const temp = tmp(t);
  const { spawn, children } = pidSpawn([], 424242);
  const rename = async (from, to) => {
    if (to.endsWith('werkschaft-updater.json')) throw Object.assign(new Error('meta denied'), { code: 'EPERM' });
    return fs.promises.rename(from, to);
  };
  await assert.rejects(inst.installWindows({ bytes: mzBytes(), bundleType: 'nsis', version: '1.3.0',
    spawn, tmpdir: temp, random: fixedHex, fs: fsWith({ rename }) }), /meta denied/);
  assert.equal(children[0].unrefed, true);
  assert.deepEqual(fs.readdirSync(onlyDir(temp)), ['Werkschaft-1.3.0-installera1b2c3d4e5f6.exe']);
});

test('MSI handoff publishes no updater metadata', async (t) => {
  const temp = tmp(t);
  const { spawn, children } = pidSpawn([], 424242);
  const msiBytes = Buffer.concat([Buffer.from('d0cf11e0a1b11ae1', 'hex'), Buffer.alloc(16)]);
  const res = await inst.installWindows({ bytes: msiBytes, bundleType: 'msi', version: '1.3.0',
    env: { SYSTEMROOT: 'C:\\Windows' }, spawn, tmpdir: temp, random: fixedHex });
  assert.equal(children[0].unrefed, true);
  assert.equal(path.basename(res.file), 'Werkschaft-1.3.0-installera1b2c3d4e5f6.msi');
  assert.deepEqual(fs.readdirSync(path.dirname(res.file)), [path.basename(res.file)]);
});

test('bad installer magic creates no temp directory', async (t) => {
  const temp = tmp(t);
  const ole = Buffer.concat([Buffer.from('d0cf11e0a1b11ae1', 'hex'), Buffer.alloc(16)]);
  await assert.rejects(inst.installWindows({ bytes: ole, bundleType: 'nsis', version: '1.3.0',
    spawn: fakeSpawn([]), tmpdir: temp }), /not a Windows installer/);
  assert.deepEqual(fs.readdirSync(temp), []);
});

test('installWindows forwards the locale to /LANGUAGE= before /ARGS, args quoting untouched', async (t) => {
  const temp = tmp(t);
  const calls = [];
  const exe = Buffer.concat([Buffer.from('MZ'), Buffer.alloc(30)]);
  const ko = await inst.installWindows({ bytes: exe, bundleType: 'nsis', version: '1.3.0',
    args: ['--flag', 'a b'], locale: () => 'ko-KR', spawn: fakeSpawn(calls), tmpdir: temp });
  assert.deepEqual(calls[0].args, ['/P /UPDATE /R /LANGUAGE=1042 /ARGS --flag "a b"']);
  assert.equal(ko.parameters, '/P /UPDATE /R /LANGUAGE=1042 /ARGS --flag "a b"');
  const en = await inst.installWindows({ bytes: exe, bundleType: 'nsis', version: '1.3.0',
    locale: 'en', spawn: fakeSpawn(calls), tmpdir: temp });
  assert.deepEqual(calls[1].args, ['/P /UPDATE /R /LANGUAGE=1033 /ARGS']);
  assert.equal(en.parameters, calls[1].args[0]);
});
