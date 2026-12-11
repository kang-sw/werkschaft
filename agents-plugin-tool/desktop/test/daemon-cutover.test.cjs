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
