'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const { fixture, sha } = require('../scripts/daemon-fixture.cjs');
const linux = require('../scripts/package-linux.cjs');
const { checkArchitecture } = require('../scripts/package-app.cjs');

function elf(image = false) {
  const bytes = Buffer.alloc(64);
  bytes.write('7f454c46', 0, 'hex'); bytes[4] = 2; bytes[5] = 1; bytes[6] = 1;
  bytes.writeUInt16LE(3, 16); bytes.writeUInt16LE(62, 18);
  if (image) bytes.write('414902', 8, 'hex');
  return bytes;
}

function assembled(t) {
  const f = fixture(t, 'linux');
  fs.writeFileSync(f.bundled.binary, elf());
  f.bundled.metadata.binary_sha256 = sha(elf());
  f.bundled.save(f.bundled.binary + '.metadata.json', f.bundled.metadata);
  const dist = path.join(f.base, 'dist'), work = path.join(f.base, 'work');
  fs.mkdirSync(work); fs.mkdirSync(path.join(dist, 'resources'), { recursive: true });
  for (const name of ['electron', 'chrome_crashpad_handler', 'chrome-sandbox']) fs.writeFileSync(path.join(dist, name), elf(), { mode: 0o644 });
  fs.writeFileSync(path.join(dist, 'resources', 'default_app.asar'), 'remove me');
  const tree = linux.assembleLinuxApp({ dist, work, daemon: f.bundled.root, version: '0.50.1', pubkey: '' });
  return { ...f, tree, work };
}

test('Linux AppDir embeds shell/daemon and restores executable permissions, with appimage marker', t => {
  const { tree, bundled } = assembled(t);
  linux.verifyLinuxTree(tree, bundled.root, '0.50.1');
  assert.equal(fs.existsSync(path.join(tree, 'electron')), false);
  assert.equal(fs.existsSync(path.join(tree, 'resources', 'default_app.asar')), false);
  assert.equal(fs.existsSync(path.join(tree, 'resources', 'native')), false);
  for (const name of ['LICENSE', 'THIRD_PARTY_NOTICES.md']) {
    assert.deepEqual(fs.readFileSync(path.join(tree, 'resources', name)),
      fs.readFileSync(path.join(__dirname, '..', '..', '..', name)), name);
  }
  assert.match(fs.readFileSync(path.join(tree, 'AppRun'), 'utf8'), /exec "\$appdir\/werkschaft-desktop" --disable-setuid-sandbox "\$@"/);
  const appRun = fs.readFileSync(path.join(tree, 'AppRun'), 'utf8');
  assert.equal(appRun.includes('\r'), false);
  assert.match(appRun, /unshare -Ur true/);
  assert.match(appRun, /exec "\$appdir\/werkschaft-desktop" --no-sandbox "\$@"/);
  const exe = path.join(tree, linux.EXE);
  const bytes = elf(); bytes.writeUInt16LE(183, 18); fs.writeFileSync(exe, bytes);
  assert.throws(() => checkArchitecture(exe, 'linux'), /linux-x64 ELF64/);
});

test('AppImage tool uses explicit runtime and validates extracted package before publishing', t => {
  const { tree, work } = assembled(t);
  const output = path.join(work, 'Werkschaft-linux-x64.AppImage'), runtime = path.join(work, 'runtime');
  fs.writeFileSync(runtime, elf(true));
  const calls = [];
  const run = (exe, args, options) => {
    calls.push({ exe, args, options });
    if (exe === 'tool') fs.writeFileSync(output, elf(true));
    else fs.cpSync(tree, path.join(options.cwd, 'squashfs-root'), { recursive: true });
  };
  assert.equal(linux.buildAppImage(tree, output, { run, env: { WERKSCHAFT_APPIMAGETOOL: 'tool', WERKSCHAFT_APPIMAGE_RUNTIME: runtime } }), output);
  assert.deepEqual(calls[0].args, ['--no-appstream', '--runtime-file', runtime, tree, output]);
  assert.equal(calls[0].options.env.ARCH, 'x86_64');
  assert.deepEqual(calls[1].args, ['--appimage-extract']);
  assert.throws(() => linux.buildAppImage(tree, output, { run }), /already exists/);
  fs.unlinkSync(output); fs.writeFileSync(runtime, elf());
  assert.throws(() => linux.buildAppImage(tree, output, { run, env: { WERKSCHAFT_APPIMAGE_RUNTIME: runtime } }), /type-2 AppImage/);
});

function readSysctl(file) {
  try { return fs.readFileSync(file, 'utf8').trim(); } catch { return ''; }
}

function runAppRunFixture(t, { unshareExit = null, procSys = undefined, args = [], extraEnv = {}, appDirName = 'Werkschaft.AppDir', suidSandbox = false, mockRootSuid = false } = {}) {
  const { tree, work } = assembled(t);
  const appDir = appDirName === 'Werkschaft.AppDir' ? tree : path.join(work, appDirName);
  if (appDir !== tree) fs.renameSync(tree, appDir);
  const exe = path.join(appDir, linux.EXE);
  fs.writeFileSync(exe, '#!/bin/sh\nprintf "<%s>\\n" "$@"\n', { mode: 0o755 });
  if (suidSandbox || mockRootSuid) fs.chmodSync(path.join(appDir, 'chrome-sandbox'), 0o4755);
  const bin = path.join(work, 'bin');
  fs.mkdirSync(bin);
  if (mockRootSuid) {
    fs.writeFileSync(path.join(bin, 'ls'), '#!/bin/sh\nprintf "%s\\n" "-rwsr-xr-x 1 0 0 0 Jan 1 00:00 chrome-sandbox"\n', { mode: 0o755 });
  }
  let envPath = bin;
  if (unshareExit !== null) {
    fs.writeFileSync(path.join(bin, 'unshare'), `#!/bin/sh\nexit ${unshareExit}\n`, { mode: 0o755 });
    envPath = `${bin}${path.delimiter}${process.env.PATH || ''}`;
  }
  const env = { ...process.env, PATH: envPath, ...extraEnv };
  // Isolate /proc/sys/kernel for mock-unshare or explicit sysctl fixtures so
  // Ubuntu 24.04 hosts with apparmor_restrict_unprivileged_userns=1 remain deterministic.
  const effectiveProcSys = procSys !== undefined ? procSys : (unshareExit !== null ? {} : null);
  if (effectiveProcSys !== null) {
    const procDir = path.join(work, 'proc-sys-kernel');
    fs.mkdirSync(procDir);
    for (const [k, v] of Object.entries(effectiveProcSys)) {
      fs.writeFileSync(path.join(procDir, k), `${v}\n`);
    }
    env.WS_APPRUN_PROC_SYS = procDir;
  } else if (!Object.prototype.hasOwnProperty.call(extraEnv, 'WS_APPRUN_PROC_SYS')) {
    delete env.WS_APPRUN_PROC_SYS;
  }
  if (!Object.prototype.hasOwnProperty.call(extraEnv, 'APPDIR')) delete env.APPDIR;
  if (!Object.prototype.hasOwnProperty.call(extraEnv, 'ELECTRON_RUN_AS_NODE')) delete env.ELECTRON_RUN_AS_NODE;
  const appRun = path.join(appDir, 'AppRun');
  execFileSync('sh', ['-n', appRun]);
  const out = execFileSync(appRun, args, { env, encoding: 'utf8' });
  return [...out.matchAll(/<([^>]*)>/g)].map((m) => m[1]);
}

test('AppRun probes userns availability, avoids duplicate --no-sandbox, and handles node/fallback modes', { skip: process.platform === 'win32' && 'requires POSIX /bin/sh and execute bits' }, t => {
  assert.deepEqual(
    runAppRunFixture(t, { unshareExit: 0, args: ['--foo', 'bar baz'] }),
    ['--disable-setuid-sandbox', '--foo', 'bar baz'],
  );
  assert.deepEqual(
    runAppRunFixture(t, { unshareExit: 1, args: ['--foo', 'bar baz'] }),
    ['--no-sandbox', '--foo', 'bar baz'],
  );
  // AppArmor or kernel userns sysctl restrictions must force --no-sandbox even
  // when /usr/bin/unshare exits 0 (e.g. Ubuntu 24.04 unconfined unshare profile).
  assert.deepEqual(
    runAppRunFixture(t, {
      unshareExit: 0,
      procSys: { apparmor_restrict_unprivileged_userns: '1', unprivileged_userns_clone: '1' },
      args: ['--apparmor-restricted'],
    }),
    ['--no-sandbox', '--apparmor-restricted'],
  );
  assert.deepEqual(
    runAppRunFixture(t, {
      unshareExit: 0,
      procSys: { apparmor_restrict_unprivileged_userns: '0', unprivileged_userns_clone: '0' },
      args: ['--clone-restricted'],
    }),
    ['--no-sandbox', '--clone-restricted'],
  );
  assert.deepEqual(
    runAppRunFixture(t, {
      unshareExit: 0,
      procSys: { apparmor_restrict_unprivileged_userns: '0', unprivileged_userns_clone: '1' },
      args: ['--sysctls-allow'],
    }),
    ['--disable-setuid-sandbox', '--sysctls-allow'],
  );
  for (const unshareExit of [0, 1]) {
    assert.deepEqual(
      runAppRunFixture(t, { unshareExit, args: ['--foo', '--no-sandbox', 'bar'] }),
      ['--foo', '--no-sandbox', 'bar'],
    );
  }
  assert.deepEqual(
    runAppRunFixture(t, { unshareExit: 1, args: ['/tmp/smoke.cjs', '--packaged'], extraEnv: { ELECTRON_RUN_AS_NODE: '1' } }),
    ['/tmp/smoke.cjs', '--packaged'],
  );
  const restricted = readSysctl('/proc/sys/kernel/unprivileged_userns_clone') === '0'
    || readSysctl('/proc/sys/kernel/apparmor_restrict_unprivileged_userns') === '1';
  assert.deepEqual(
    runAppRunFixture(t, { unshareExit: null, args: ['--probe'], appDirName: 'Werkschaft Space.AppDir' }),
    [restricted ? '--no-sandbox' : '--disable-setuid-sandbox', '--probe'],
  );
  assert.deepEqual(
    runAppRunFixture(t, { unshareExit: 1, args: ['--suid-ok'], mockRootSuid: true }),
    ['--suid-ok'],
  );
  if (typeof process.getuid === 'function' && process.getuid() !== 0) {
    assert.deepEqual(
      runAppRunFixture(t, { unshareExit: 1, args: ['--non-root-suid'], suidSandbox: true }),
      ['--no-sandbox', '--non-root-suid'],
    );
  }
});
