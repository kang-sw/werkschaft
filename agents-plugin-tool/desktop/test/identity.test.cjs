'use strict';
const test = require('node:test');
const path = require('node:path');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const identity = require('../electron/identity.cjs');

test('identity constants match the Tauri shell', () => {
  assert.equal(identity.PRODUCT_NAME, 'Werkschaft');
  assert.equal(identity.APP_ID, 'dev.werkschaft.desktop');
  assert.equal(identity.AUMID, identity.APP_ID);
  assert.equal(identity.MAC_BUNDLE, 'Werkschaft.app');
  assert.equal(identity.WINDOWS_EXE, 'werkschaft-desktop.exe');
  assert.equal(identity.SHELL_API_VERSION, 1);
});

test('macOS user data is Application Support/<app id>', () => {
  assert.equal(identity.userDataDir({ platform: 'darwin', env: { HOME: '/Users/a' } }),
    '/Users/a/Library/Application Support/dev.werkschaft.desktop');
  assert.equal(identity.userDataDir({ platform: 'darwin', env: {}, homedir: '/Users/b' }),
    '/Users/b/Library/Application Support/dev.werkschaft.desktop');
  assert.throws(() => identity.userDataDir({ platform: 'darwin', env: {} }));
});

test('Windows user data is %LOCALAPPDATA%, never Roaming %APPDATA%', () => {
  const env = { LOCALAPPDATA: 'C:\\Users\\a\\AppData\\Local', APPDATA: 'C:\\Users\\a\\AppData\\Roaming', USERPROFILE: 'C:\\Users\\a' };
  assert.equal(identity.userDataDir({ platform: 'win32', env }), 'C:\\Users\\a\\AppData\\Local\\dev.werkschaft.desktop');
  assert.equal(identity.userDataDir({ platform: 'win32', env: { APPDATA: env.APPDATA, USERPROFILE: env.USERPROFILE } }),
    'C:\\Users\\a\\AppData\\Local\\dev.werkschaft.desktop');
  assert.throws(() => identity.userDataDir({ platform: 'win32', env: { APPDATA: env.APPDATA } }));
});

test('paths: sessionData, runtime updates, quarantine and stages', () => {
  const mac = identity.paths('/Users/a/Library/Application Support/dev.werkschaft.desktop');
  assert.equal(mac.sessionData, path.join(mac.userData, 'electron'));
  assert.equal(mac.runtimeUpdates, path.join(mac.userData, 'runtime-updates'));
  assert.equal(mac.quarantine, path.join(mac.userData, 'runtime-updates', 'quarantine.json'));
  assert.equal(mac.daemonStages, path.join(mac.userData, 'daemon-stages'));
  const win = identity.paths('C:\\Users\\a\\AppData\\Local\\dev.werkschaft.desktop');
  assert.equal(win.sessionData, 'C:\\Users\\a\\AppData\\Local\\dev.werkschaft.desktop\\electron');
  assert.equal(win.quarantine, 'C:\\Users\\a\\AppData\\Local\\dev.werkschaft.desktop\\runtime-updates\\quarantine.json');
  assert.ok(Object.isFrozen(win));
});

test('applyAppIdentity sets name, userData, sessionData and the AUMID', () => {
  const calls = [];
  const app = {
    setName: name => calls.push(['name', name]),
    setPath: (key, value) => calls.push([key, value]),
    setAppUserModelId: id => calls.push(['aumid', id]),
  };
  const resolved = identity.applyAppIdentity(app, { platform: 'win32', env: { LOCALAPPDATA: 'C:\\L' } });
  assert.deepEqual(calls, [
    ['name', 'Werkschaft'], ['userData', 'C:\\L\\dev.werkschaft.desktop'],
    ['sessionData', 'C:\\L\\dev.werkschaft.desktop\\electron'], ['aumid', 'dev.werkschaft.desktop'],
  ]);
  assert.equal(resolved.userData, 'C:\\L\\dev.werkschaft.desktop');
  calls.length = 0;
  identity.applyAppIdentity(app, { platform: 'darwin', env: { HOME: '/Users/a' } });
  assert.equal(calls.some(([key]) => key === 'aumid'), false);
});

function fakeSpawn(behaviour) {
  const calls = [];
  const spawn = (command, args, options) => {
    calls.push({ command, args, options });
    if (behaviour === 'throw') throw new Error('spawn refused');
    const child = new EventEmitter();
    child.kill = () => { child.killed = true; };
    setImmediate(() => {
      if (behaviour === 'error') child.emit('error', new Error('ENOENT'));
      else if (typeof behaviour === 'number') child.emit('exit', behaviour);
    });
    return child;
  };
  return { spawn, calls };
}

const PYTHON_PROBE_CODE = 'import sys; raise SystemExit(0 if sys.version_info[0] >= 3 else 1)';

test('pythonAvailable: python3 -c version probe exit 0 means available', async () => {
  const ok = fakeSpawn(0);
  assert.equal(await identity.pythonAvailable({ platform: 'darwin', env: {}, spawn: ok.spawn }), true);
  assert.equal(ok.calls[0].command, 'python3');
  assert.deepEqual(ok.calls[0].args, ['-c', PYTHON_PROBE_CODE]);
  const custom = fakeSpawn(0);
  await identity.pythonAvailable({ platform: 'darwin', env: { WS_MCP_HOLDER_PYTHON: '/opt/py' }, spawn: custom.spawn });
  assert.equal(custom.calls[0].command, '/opt/py');
  assert.deepEqual(custom.calls[0].args, ['-c', PYTHON_PROBE_CODE]);
});

test('pythonAvailable: a failing, missing or refused interpreter is unavailable', async () => {
  assert.equal(await identity.pythonAvailable({ platform: 'darwin', env: {}, spawn: fakeSpawn(1).spawn }), false);
  assert.equal(await identity.pythonAvailable({ platform: 'darwin', env: {}, spawn: fakeSpawn('error').spawn }), false);
  assert.equal(await identity.pythonAvailable({ platform: 'darwin', env: {}, spawn: fakeSpawn('throw').spawn }), false);
  const hung = fakeSpawn('hang');
  assert.equal(await identity.pythonAvailable({ platform: 'darwin', env: {}, spawn: hung.spawn, timeoutMs: 5 }), false);
});

test('pythonAvailable: Windows probes python3, python, then py -3 with windowsHide', async () => {
  const calls = [];
  const spawn = (command, args, options) => {
    calls.push({ command, args, options });
    const child = new EventEmitter();
    child.kill = () => { child.killed = true; };
    setImmediate(() => {
      if (command === 'py' && args[0] === '-3') child.emit('exit', 0);
      else child.emit('exit', 1);
    });
    return child;
  };
  assert.equal(await identity.pythonAvailable({ platform: 'win32', env: {}, spawn }), true);
  assert.deepEqual(
    calls.map((c) => [c.command, c.args, c.options.windowsHide]),
    [
      ['python3', ['-c', PYTHON_PROBE_CODE], true],
      ['python', ['-c', PYTHON_PROBE_CODE], true],
      ['py', ['-3', '-c', PYTHON_PROBE_CODE], true],
    ],
  );

  const failing = fakeSpawn(1);
  assert.equal(await identity.pythonAvailable({ platform: 'win32', env: {}, spawn: failing.spawn }), false);
  assert.deepEqual(failing.calls.map((c) => c.command), ['python3', 'python', 'py']);

  const override = fakeSpawn(0);
  assert.equal(
    await identity.pythonAvailable({ platform: 'win32', env: { WS_MCP_HOLDER_PYTHON: 'C:\\Python312\\python.exe' }, spawn: override.spawn }),
    true,
  );
  assert.deepEqual(override.calls.map((c) => [c.command, c.args]), [['C:\\Python312\\python.exe', ['-c', PYTHON_PROBE_CODE]]]);
});

test('Linux releases use XDG data home and its home fallback', () => {
  assert.equal(identity.userDataDir({ platform: 'linux', env: { HOME: '/h', XDG_DATA_HOME: '/data' } }), '/data/dev.werkschaft.desktop');
  assert.equal(identity.userDataDir({ platform: 'linux', env: { HOME: '/h' } }), '/h/.local/share/dev.werkschaft.desktop');
});

test('portable-data is opt-in for marked portable executables; explicit cache always wins', () => {
  const execPath = 'D:\\Apps\\Werkschaft\\werkschaft-desktop.exe';
  const data = 'D:\\Apps\\Werkschaft\\portable-data';
  const app = { setName() {}, setPath() {}, setAppUserModelId() {} };
  for (const marker of ['nsis', 'msi', null, 'portable']) {
    for (const exists of [true, false]) {
      for (const override of [undefined, 'E:\\Cache']) {
        const reads = [];
        const fs = {
          readFileSync(file) { reads.push(file); if (marker === null) throw new Error('missing'); return marker; },
          lstatSync(file) { reads.push(file); return { isDirectory: () => exists }; },
        };
        const env = { LOCALAPPDATA: 'C:\\Local', USERPROFILE: 'C:\\User', ...(override ? { WS_CACHE_HOME: override } : {}) };
        const paths = identity.applyAppIdentity(app, { platform: 'win32', execPath, env, fs });
        const portable = marker === 'portable' && exists;
        assert.equal(paths.userData, portable ? data + '\\userData' : 'C:\\Local\\dev.werkschaft.desktop');
        assert.equal(env.WS_CACHE_HOME, override || (portable ? data + '\\cache\\ws@kang-sw-devenv' : undefined));
        assert.equal(reads.length, marker === 'portable' ? 2 : 1, 'one startup marker read and at most one directory probe');
        assert.equal(reads[0], 'D:\\Apps\\Werkschaft\\resources\\bundle-type');
      }
    }
  }
  assert.equal(identity.portableDataDir({ platform: 'win32', execPath, fs: {
    readFileSync: () => 'portable', lstatSync: () => ({ isDirectory: () => false, isSymbolicLink: () => true }),
  } }), null, 'a link does not opt in');
});
