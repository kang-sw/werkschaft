'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const Module = require('node:module');
const vm = require('node:vm');
const { ShellUpdater } = require('../electron/shell-updater.cjs');

function gate() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}

// Load the actual recovery entry point without Electron startup or disk state.
function recovery(updater, runtime, host = null) {
  const file = require.resolve('../electron/main.cjs');
  const requireFromMain = Module.createRequire(file);
  const ctx = {
    __dirname: path.dirname(file), process,
    require(name) {
      if (name === 'electron') return { app: { requestSingleInstanceLock: () => false, quit() {}, on() {} } };
      if (name === './identity.cjs') return { applyAppIdentity: () => ({}) };
      return requireFromMain(name);
    },
    testUpdater: updater, testRuntime: runtime, testHost: host,
  };
  vm.runInNewContext(fs.readFileSync(file, 'utf8') +
    '\nupdater = testUpdater; runtime = testRuntime; updater.waitForConnection = waitForConnection;' +
    "\nupdater.on('install-settled', resumeRecovery);" +
    '\nstate.main = testHost; globalThis.testRecover = recover;', ctx, { filename: file });
  return ctx.testRecover;
}

test('recovery stays suppressed throughout pre-drain and install, and resumes after failure', async () => {
  for (const fails of [false, true]) {
    const draining = gate(), drained = gate(), installing = gate(), installed = gate();
    let recoveries = 0, quits = 0;
    const updater = new ShellUpdater({ paths: {}, quit: () => quits++, discoverDaemon: async () => ({
      version: '1.0.0', shutdown: async () => {},
      waitStopped: async () => { draining.resolve(); await drained.promise; },
    }) });
    updater.stagedBytes = async () => Buffer.alloc(0);
    updater.installPackage = async () => {
      installing.resolve();
      await installed.promise;
      if (fails) throw new Error('cancelled installer');
      return () => {};
    };
    const recover = recovery(updater, { recover: async () => { recoveries++; return { url: 'http://127.0.0.1:1234/' }; } });
    const applying = updater.install({ version: '1.1.0' }, 'page');
    await draining.promise;
    assert.equal(updater.installing, true);
    await recover();
    assert.equal(recoveries, 0, 'watcher recovery cannot launch during the drain wait');
    drained.resolve();
    await installing.promise;
    await recover();
    assert.equal(recoveries, 0, 'watcher recovery cannot launch during installation');
    installed.resolve();
    const result = await applying;
    assert.equal(updater.installing, false);
    assert.equal(quits, fails ? 0 : 1);
    if (fails) {
      assert.match(result, /Could not install/);
      assert.equal(recoveries, 1, 'suppressed watcher loss is replayed automatically');
    } else {
      assert.equal(result, null);
      assert.equal(recoveries, 0, 'a successful install quits without recovery');
    }
  }
});

test('install waits for a recovery already in progress before discovering or draining', async () => {
  const recovering = gate(), recovered = gate(), waiting = gate();
  const events = [];
  const updater = new ShellUpdater({ paths: {}, discoverDaemon: async () => {
    events.push('discover');
    return { version: '1.0.0', shutdown: async () => events.push('shutdown'), waitStopped: async () => {} };
  } });
  updater.stagedBytes = async () => Buffer.alloc(0);
  updater.installPackage = async () => { events.push('install'); return () => {}; };
  const recover = recovery(updater, { recover: async () => {
    recovering.resolve();
    await recovered.promise;
    events.push('recovered');
    return { url: 'http://127.0.0.1:1234/' };
  } });
  const connected = recover();
  await recovering.promise;
  const waitForConnection = updater.waitForConnection;
  updater.waitForConnection = () => { waiting.resolve(); return waitForConnection(); };
  const applied = updater.install({ version: '1.1.0' }, 'menu');
  await waiting.promise;
  assert.equal(updater.installing, true);
  assert.deepEqual(events, [], 'install has reached its wait and cannot drain yet');
  recovered.resolve();
  await connected;
  assert.equal(await applied, null);
  assert.deepEqual(events, ['recovered', 'discover', 'shutdown', 'install']);
  assert.equal(updater.installing, false);
});

test('draft cancellation and failed staged verification leave recovery enabled', async () => {
  for (const drafted of [false, true]) {
    const updater = new ShellUpdater({ paths: {}, draftReady: async () => drafted });
    updater.stagedBytes = async () => { throw new Error('verification failed'); };
    assert.match(await updater.install({ version: '1.1.0' }, 'page'), drafted ? /Could not install/ : /draft/);
    assert.equal(updater.installing, false);
    assert.equal(updater.closing, false);
  }
});

test('failed install after pre-drain reconnects even before the watcher reports loss', async () => {
  const events = [], reconnected = gate();
  const updater = new ShellUpdater({ paths: {}, discoverDaemon: async () => ({
    version: '1.0.0', shutdown: async () => events.push('shutdown'),
    waitStopped: async () => events.push('stopped'),
  }) });
  updater.stagedBytes = async () => Buffer.alloc(0);
  updater.installPackage = async () => { events.push('install'); throw new Error('cancelled installer'); };
  const pin = { url: 'http://127.0.0.1:1234/', origin: 'http://127.0.0.1:1234' };
  recovery(updater, {
    pinned: () => pin,
    async recover() {
      assert.equal(updater.installing, false);
      events.push('recover');
      reconnected.resolve();
      return pin;
    },
  });
  assert.match(await updater.install({ version: '1.1.0' }, 'page'), /Could not install/);
  await reconnected.promise;
  assert.deepEqual(events, ['shutdown', 'stopped', 'install', 'recover']);
});

test('a loss suppressed during staged verification is replayed when verification fails', async () => {
  const verifying = gate(), fail = gate();
  let recoveries = 0;
  const updater = new ShellUpdater({ paths: {} });
  updater.stagedBytes = async () => {
    verifying.resolve();
    await fail.promise;
    throw new Error('verification failed');
  };
  updater.preDrainDaemon = async () => assert.fail('verification failed before draining');
  const recover = recovery(updater, { recover: async () => {
    assert.equal(updater.installing, false);
    recoveries++;
    return { url: 'http://127.0.0.1:1234/' };
  } });
  const applying = updater.install({ version: '1.1.0' }, 'page');
  await verifying.promise;
  await recover();
  assert.equal(recoveries, 0);
  fail.resolve();
  assert.match(await applying, /Could not install/);
  assert.equal(recoveries, 1, 'the one-shot loss needs no subsequent watcher event');
});

test('deferred renderer reload survives a failed install after draining a stale pin and is discarded on success', async () => {
  const { FakeWindow, FakeWebContents } = require('./e1-fakes.cjs');
  const pin = { origin: 'http://127.0.0.1:1234', url: 'http://127.0.0.1:1234/' };
  for (const fails of [true, false]) {
    const events = [], draining = gate(), resume = gate();
    const contents = new FakeWebContents(pin.url + 's/current');
    contents.reloadIgnoringCache = () => events.push('force');
    contents.loadURL = async url => events.push(url);
    const updater = new ShellUpdater({ paths: {}, quit: () => events.push('quit'), discoverDaemon: async () => ({
      version: '1.0.0', shutdown: async () => events.push('shutdown'),
      waitStopped: async () => { draining.resolve(); await resume.promise; },
    }) });
    updater.stagedBytes = async () => Buffer.alloc(0);
    updater.installPackage = async () => {
      events.push('install');
      if (fails) throw new Error('installer cancelled');
      return () => {};
    };
    const recover = recovery(updater, {
      pinned: () => pin,
      async recover() {
        events.push(updater.installing ? 'premature' : 'recover');
        return { ...pin, keepDocument: true };
      },
    }, { window: new FakeWindow(contents), contents, crashes: [] });
    const result = updater.install({ version: '1.1.0' }, 'page');
    await draining.promise;
    await recover({ reload: true });
    await recover();
    assert.deepEqual(events, ['shutdown']);
    resume.resolve();
    const message = await result;
    await updater.waitForConnection();
    if (fails) {
      assert.match(message, /Could not install/);
      assert.deepEqual(events, ['shutdown', 'install', 'recover', 'force']);
    } else {
      assert.equal(message, null);
      assert.deepEqual(events, ['shutdown', 'install', 'quit']);
    }
    await recover();
    assert.equal(events.filter(event => event === 'force').length, fails ? 1 : 0);
  }
});
