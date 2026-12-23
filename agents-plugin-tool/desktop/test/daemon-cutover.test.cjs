'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { fixture } = require('../scripts/daemon-fixture.cjs');
const pkg = require('../electron/daemon-package.cjs');
const { ShellUpdater } = require('../electron/shell-updater.cjs');
const identity = require('../electron/identity.cjs');

for (const platform of ['darwin', 'win32']) {
  test(`staging/keep/reopen preserves executable build time on ${platform}`, t => {
    const fx = fixture(t, platform);
    const source = pkg.select(fx.bundled.root, null, platform);
    const stamp = new Date(1700000000123);
    fs.utimesSync(source.binary, stamp, stamp);
    source.buildTime = Math.floor(fs.statSync(source.binary).mtimeMs);
    const staged = pkg.stage(source, fx.userData, fx.appRoot, platform);
    const kept = staged.keep();
    staged.discard();
    const reopened = pkg.reopen(kept.root, source.binarySha256, platform);
    assert.equal(reopened.buildTime, source.buildTime);
    assert.equal(fs.statSync(reopened.binary).mtimeMs, fs.statSync(source.binary).mtimeMs);
    assert.equal(reopened.versionText, source.versionText);
  });
}

test('pre-update drain compares live full version and preserves newer daemons', async () => {
  for (const [running, offer, drains] of [
    ['0.56.0', '0.55.0', false], ['0.55.0', '0.55.0-dev', false],
    ['0.55.0-rc.10', '0.55.0-rc.2', false], ['0.55.0-rc.2', '0.55.0', true],
    ['0.54.2', '0.55.0', true], ['0.55.0+x', '0.55.0+y', true], ['unknown', '0.55.0', true],
  ]) {
    const calls = [];
    const updater = new ShellUpdater({ paths: {}, shellVersion: '0.53.0',
      discoverDaemon: async () => { calls.push('health'); return { version: running,
        shutdown: async meta => calls.push(['shutdown', meta]), waitStopped: async ms => calls.push(ms) }; },
    });
    await updater.preDrainDaemon(offer);
    assert.deepEqual(calls, drains ? ['health', ['shutdown', { callerVersion: offer, intent: 'pre-update-drain' }], 45000] : ['health'], running);
  }
  const updater = new ShellUpdater({ paths: {}, discoverDaemon: async () => { throw new Error('unavailable'); } });
  await updater.preDrainDaemon('0.55.0');
});

test('existing Tauri and pre-cutover Electron profiles survive identity setup', t => {
  const fx = fixture(t, 'darwin');
  const home = path.join(fx.userData, 'legacy-home');
  const userData = identity.userDataDir({ platform: 'darwin', env: { HOME: home } });
  const sentinels = ['EBWebView/Default/Local Storage/leveldb/draft', 'WebKit/WebsiteData/draft',
    'Local Storage/leveldb/old-electron', 'Cache/legacy', 'runtime-updates/keep',
    'daemon-stages/keep', 'sessions/keep', 'tickets/keep'];
  for (const name of sentinels) {
    const file = path.join(userData, name);
    fs.mkdirSync(path.dirname(file), { recursive: true }); fs.writeFileSync(file, name);
  }
  const assigned = {};
  const paths = identity.applyAppIdentity({ setName() {}, setPath(k, v) { assigned[k] = v; } },
    { platform: 'darwin', env: { HOME: home } });
  assert.equal(assigned.sessionData, path.join(userData, 'electron'));
  assert.equal(paths.userData, userData);
  for (const name of sentinels) assert.equal(fs.readFileSync(path.join(userData, name), 'utf8'), name);
});

test('pre-update drain logs a refusal and leaves the daemon serving', async () => {
  const logs = [];
  let metadata;
  let waited = false;
  const updater = new ShellUpdater({ paths: {}, shellVersion: '0.53.0', log: text => logs.push(text),
    discoverDaemon: async () => ({ version: '0.55.6',
      shutdown: async meta => {
        metadata = meta;
        throw new Error('409 Conflict');
      },
      waitStopped: async () => { waited = true; },
    }),
  });
  await updater.preDrainDaemon('0.55.7');
  assert.deepEqual(metadata, { callerVersion: '0.55.7', intent: 'pre-update-drain' });
  assert.equal(waited, false, 'a refused drain must not wait for shutdown');
  assert.equal(logs.length, 1);
  assert.match(logs[0], /Could not pre-drain/);
});

test('preDrainDaemon returns structured statuses for every drain outcome', async () => {
  const { isDrainRefusal } = require('../electron/shell-updater.cjs');
  // Returned answers: only positive refusals count; legacy undefined /
  // numeric answers stay on the drained path.
  for (const [answer, expected] of [
    [undefined, false], [1, false], [{}, false], [{ kind: 'stopped' }, false],
    [{ status: 202 }, false], [false, true], ['refused', true], [{ ok: false }, true],
    [{ accepted: false }, true], [{ stopped: false }, true], [{ kind: 'incomplete' }, true],
    [{ kind: 'unknown' }, true], [{ status: 409 }, true], [{ status: 'refused' }, true],
  ]) assert.equal(isDrainRefusal(answer), expected, JSON.stringify(answer));

  const drain = async (discoverDaemon) => new ShellUpdater({
    paths: {}, shellVersion: '0.53.0', discoverDaemon,
  }).preDrainDaemon('0.56.0');
  const live = (overrides = {}) => ({
    version: '0.55.0',
    shutdown: async () => {},
    waitStopped: async () => true,
    ...overrides,
  });
  assert.deepEqual(await drain(async () => null), { status: 'none' });
  assert.deepEqual(await drain(async () => { throw new Error('unavailable SECRET'); }), { status: 'unavailable' });
  assert.deepEqual(await drain(async () => live()), { status: 'drained', version: '0.55.0' });
  // A newer daemon is preserved: no shutdown, no wait.
  let preservedCalls = 0;
  const preserved = await new ShellUpdater({ paths: {}, shellVersion: '0.53.0',
    discoverDaemon: async () => ({
      version: '0.57.0',
      shutdown: async () => { preservedCalls++; },
      waitStopped: async () => { preservedCalls++; },
    }) }).preDrainDaemon('0.56.0');
  assert.deepEqual(preserved, { status: 'newer', version: '0.57.0' });
  assert.equal(preservedCalls, 0, 'a newer daemon is never drained');
  assert.deepEqual(await drain(async () => live({
    shutdown: async () => { throw new Error('409 SECRET'); },
  })), { status: 'refused' });
  assert.deepEqual(await drain(async () => live({
    shutdown: async () => ({ kind: 'incomplete', remaining: 1 }),
    waitStopped: async () => { throw new Error('must not wait'); },
  })), { status: 'refused' });
  assert.deepEqual(await drain(async () => live({
    waitStopped: async () => false,
  })), { status: 'stalled' });
  assert.deepEqual(await drain(async () => live({
    waitStopped: async () => { throw new Error('wait SECRET'); },
  })), { status: 'refused' });
});

test('RuntimeManager.forceQuitAll clears the same pin and watch only on success', async () => {
  const { RuntimeManager } = require('../electron/runtime-manager.cjs');
  const timers = () => {
    let seq = 0;
    const cleared = [];
    return {
      cleared,
      setTimeout: () => ++seq,
      clearTimeout: (id) => cleared.push(id),
    };
  };
  const pin = { daemon: {}, url: 'http://127.0.0.1:1/', origin: 'http://127.0.0.1:1', version: '0.55.0', source: 'bundled' };
  const manager = (result, timersImpl, during = null) => {
    const m = new RuntimeManager({
      paths: {}, env: {}, platform: 'darwin', timers: timersImpl,
      spawn: () => { throw new Error('production spawn must not be reached'); },
      daemonRecover: async (action) => {
        assert.equal(action, 'full-quit');
        if (during) during(m);
        return result;
      },
    });
    m._pinned = pin;
    m._watch = 99;
    return m;
  };

  const okTimers = timers();
  const ok = manager({ ok: true }, okTimers);
  assert.deepEqual(await ok.forceQuitAll(), { ok: true });
  assert.equal(ok._pinned, null, 'success clears the pin naming the stopped daemon');
  assert.equal(ok._watch, null, 'success clears the watch');
  assert.deepEqual(okTimers.cleared, [99]);

  const failTimers = timers();
  const failed = manager({ ok: false, sub_reason: 'termination_failed' }, failTimers);
  assert.deepEqual(await failed.forceQuitAll(), { ok: false, sub_reason: 'termination_failed' });
  assert.equal(failed._pinned, pin, 'failure preserves the pin');
  assert.equal(failed._watch, 99, 'failure preserves the watch');
  assert.deepEqual(failTimers.cleared, []);

  // A pin replaced while the helper ran belongs to a newer daemon and
  // must survive both the clear and the watch stop.
  const raceTimers = timers();
  const replacement = { ...pin, version: '0.56.1' };
  const raced = manager({ ok: true }, raceTimers, (m) => { m._pinned = replacement; });
  assert.deepEqual(await raced.forceQuitAll(), { ok: true });
  assert.equal(raced._pinned, replacement, 'a racing newer pin is never clobbered');
  assert.equal(raced._watch, 99, 'the watch for the newer pin keeps running');
});
