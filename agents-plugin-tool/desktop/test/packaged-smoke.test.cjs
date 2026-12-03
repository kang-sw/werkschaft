'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { run } = require('../scripts/smoke-electron.cjs');
const { runInElectron, check } = require('../scripts/smoke-update-verify.cjs');
const { packZip } = require('../scripts/runtime-archive.cjs');

test('DMG smoke keeps volume mounted through async launch and detaches on failure', async () => {
  const calls = [];
  let mount;
  await assert.rejects(run({ app: '/release/Werkschaft-darwin-arm64.dmg' }, {
    command: (exe, args) => { calls.push([exe, ...args]); if (args[0] === 'attach') mount = args[args.indexOf('-mountpoint') + 1]; },
    launch: async options => {
      await Promise.resolve();
      assert.equal(options.app, path.join(mount, 'Werkschaft.app'));
      assert.equal(options.bundleType, 'app');
      assert.equal(calls.some(c => c[1] === 'detach'), false);
      throw new Error('fixture launch failed');
    },
  }), /fixture launch failed/);
  assert.deepEqual(calls.at(-1), ['hdiutil', 'detach', mount]);
  assert.equal(fs.existsSync(mount), false);
});

test('DMG smoke retries transient hdiutil verify EAGAIN before attaching', async () => {
  let verifyAttempts = 0;
  const report = await run({ app: '/release/Werkschaft-darwin-arm64.dmg' }, {
    verifyDmgOptions: { delayMs: 0, sleep: () => {} },
    command: (exe, args) => {
      if (exe === 'hdiutil' && args[0] === 'verify') {
        verifyAttempts += 1;
        if (verifyAttempts < 3) {
          throw Object.assign(new Error('Command failed'), {
            stderr: 'hdiutil: verify failed - Resource temporarily unavailable',
          });
        }
      }
    },
    launch: async () => ({ ok: true }),
  });
  assert.equal(report.ok, true);
  assert.equal(verifyAttempts, 3);
});

test('portable smoke launches only the updater-extracted Werkschaft tree', async t => {
  const base = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-smoke-zip-'));
  t.after(() => fs.rmSync(base, { recursive: true, force: true }));
  const file = path.join(base, 'app.zip'), input = path.join(base, 'source');
  fs.writeFileSync(input, 'fake exe');
  fs.writeFileSync(file, packZip([{ rel: 'Werkschaft/werkschaft-desktop.exe', file: input }]));
  let extracted;
  await run({ app: file }, { launch: async options => {
    assert.equal(options.bundleType, 'portable');
    assert.equal(fs.readFileSync(options.app, 'utf8'), 'fake exe');
    extracted = options.app;
    return { ok: true };
  } });
  assert.equal(fs.existsSync(extracted), false);
});

test('AppImage verification resolves its own mounted app instead of a checkout or adjacent path', () => {
  const report = runInElectron('/release/Werkschaft-linux-x64.AppImage', null, { FIXTURE: 'yes' }, (exe, args, options) => {
    assert.equal(exe, '/release/Werkschaft-linux-x64.AppImage');
    assert.deepEqual(args.slice(1), ['--packaged']);
    assert.equal(options.env.ELECTRON_RUN_AS_NODE, '1');
    return { stdout: JSON.stringify({ ok: true, appRoot: '/tmp/mount/resources/app' }) };
  });
  assert.equal(report.ok, true);
  assert.equal(report.appRoot, '/tmp/mount/resources/app');
  assert.equal(check(path.resolve(__dirname, '..')).ok, true);
});

test('Windows endpoint cleanup requires the fresh smoke cache, not a shared cache', () => {
  const { isolatedDaemonCache } = require('../scripts/smoke-electron.cjs');
  const base = path.resolve('smoke-run');
  assert.equal(isolatedDaemonCache(base, path.join(base, 'cache')), true);
  for (const cache of [undefined, '', path.resolve('shared-cache'), base, path.join(base, 'cache-other')]) {
    assert.equal(isolatedDaemonCache(base, cache), false);
  }
});

test('removeTree retries transient Windows locks until removal succeeds', async () => {
  const { removeTree } = require('../scripts/smoke-electron.cjs');
  let attempts = 0;
  const waits = [];
  const err = await removeTree('C:\\temp\\work', {
    timeoutMs: 2000,
    intervalMs: 25,
    wait: async (ms) => { waits.push(ms); },
    remove: () => {
      attempts += 1;
      if (attempts < 4) {
        const lock = new Error('transient lock');
        lock.code = ['EPERM', 'EBUSY', 'ENOTEMPTY'][attempts - 1];
        throw lock;
      }
    },
  });
  assert.equal(err, null);
  assert.equal(attempts, 4);
  assert.deepEqual(waits, [25, 25, 25]);

  let clock = 1000;
  let expiredAttempts = 0;
  const expiredWaits = [];
  const exhausted = await removeTree('C:\\temp\\work', {
    timeoutMs: 100,
    intervalMs: 40,
    now: () => clock,
    wait: async (ms) => {
      expiredWaits.push(ms);
      clock += ms;
    },
    remove: () => {
      expiredAttempts += 1;
      const err = new Error('directory not empty');
      err.code = 'ENOTEMPTY';
      throw err;
    },
  });
  assert.equal(exhausted.code, 'ENOTEMPTY');
  assert.equal(expiredAttempts, 4);
  assert.deepEqual(expiredWaits, [40, 40, 40]);

  let fatalCalls = 0;
  const fatal = await removeTree('C:\\temp\\work', {
    timeoutMs: 2000,
    intervalMs: 25,
    wait: async () => { throw new Error('should not wait on non-transient errors'); },
    remove: () => {
      fatalCalls += 1;
      const permission = new Error('access denied');
      permission.code = 'EACCES';
      throw permission;
    },
  });
  assert.equal(fatal.code, 'EACCES');
  assert.equal(fatalCalls, 1);
});

test('run fails when outer cleanup permanently fails, without masking a launch or smoke failure', async t => {
  const base = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-smoke-cleanup-'));
  t.after(() => fs.rmSync(base, { recursive: true, force: true }));
  const input = path.join(base, 'source'), file = path.join(base, 'app.zip');
  fs.writeFileSync(input, 'fake exe');
  fs.writeFileSync(file, packZip([{ rel: 'Werkschaft/werkschaft-desktop.exe', file: input }]));
  const permanentLock = (dir, opts) => {
    fs.rmSync(dir, opts);
    const err = new Error('operation not permitted');
    err.code = 'EPERM';
    throw err;
  };
  await assert.rejects(
    run({ app: file }, { launch: async () => ({ ok: true }), remove: permanentLock, wait: async () => {}, cleanupTimeoutMs: 0 }),
    /operation not permitted/,
  );
  await assert.rejects(
    run({ app: file }, { launch: async () => { throw new Error('launch failed'); }, remove: permanentLock, wait: async () => {}, cleanupTimeoutMs: 0 }),
    /launch failed/,
  );
  const failedReport = await run(
    { app: file },
    { launch: async () => ({ ok: false, notes: [] }), remove: permanentLock, wait: async () => {}, cleanupTimeoutMs: 0 },
  );
  assert.equal(failedReport.ok, false);
  assert.deepEqual(failedReport.notes, ['temp cleanup: operation not permitted']);

  const detachFailOnLaunchError = (exe, args) => {
    if (args[0] === 'detach') throw new Error('detach failed');
  };
  await assert.rejects(
    run(
      { app: '/release/Werkschaft-darwin-arm64.dmg' },
      { command: detachFailOnLaunchError, launch: async () => { throw new Error('launch failed'); }, wait: async () => {}, cleanupTimeoutMs: 0 },
    ),
    /launch failed/,
  );
  await assert.rejects(
    run(
      { app: '/release/Werkschaft-darwin-arm64.dmg' },
      { command: detachFailOnLaunchError, launch: async () => ({ ok: true }), wait: async () => {}, cleanupTimeoutMs: 0 },
    ),
    /detach failed/,
  );
});
