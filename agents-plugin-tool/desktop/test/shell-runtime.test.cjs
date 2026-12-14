'use strict';
// Exercise the real controller/manager and signed feed writer/verifier.
// Native daemon start/fetch are injected; Go's transport/unpack boundary has
// its own runtime-manifest-e2e and wsruntimeupdate coverage.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const identity = require('../electron/identity.cjs');
const feed = require('../electron/update-feed.cjs');
const { ShellUpdater } = require('../electron/shell-updater.cjs');
const { RuntimeManager } = require('../electron/runtime-manager.cjs');
const { fixture } = require('../scripts/daemon-fixture.cjs');
const { packArchive } = require('../scripts/runtime-archive.cjs');
const { generate, verify, MANIFEST } = require('../scripts/runtime-manifest.cjs');
const minisign = require('../scripts/minisign.cjs');
const { PLATFORM, World, autoClock, stageRuntime } = require('./runtime-harness.cjs');
const { makeKey, release, manifest, fakeFetch, fakeTimers } = require('./update-fixtures.cjs');

test('repeated tags with one shell revision fetch signed runtime payloads and expose apply with zero shell GETs', async t => {
  const fx = fixture(t, PLATFORM);
  const archivePlatform = PLATFORM === 'win32' ? 'windows-amd64' : 'darwin-arm64';
  const format = PLATFORM === 'win32' ? 'zip' : 'tar.gz';
  const runtimeAssets = [];
  const paths = identity.paths(fx.userData);
  const world = new World(t);
  const clock = autoClock();
  const key = makeKey();
  const pair = minisign.encodeSecretKey({ seed: crypto.randomBytes(32), id: crypto.randomBytes(8), encrypt: false });
  const revision = '0123456789abcdef';
  const routes = {}, calls = [];
  const transport = fakeFetch(routes, calls);
  // Archive verification performs real asynchronous I/O. Keep its watchdog
  // on real time: the auto clock would otherwise advance 15 minutes while
  // those streams are still making progress. Lifecycle waits stay simulated.
  const timers = {
    // testwait:allow archive verification real-time watchdog timer fixture
    setTimeout(fn, ms) { return ms === 15 * 60 * 1000 ? setTimeout(fn, ms) : clock.timers.setTimeout(fn, ms); },
    clearTimeout(id) { if (typeof id === 'object') clearTimeout(id); else clock.timers.clearTimeout(id); },
  };
  const manager = new RuntimeManager({ paths, resourcesDir: fx.appRoot, apiVersion: 1, platform: PLATFORM,
    env: { HOME: world.home, WS_CACHE_HOME: world.cache }, fetch: world.fetch, spawn: world.spawn,
    timers, now: clock.now, python: async () => true,
  });
  await manager.connect();
  const states = [];
  manager.on('runtime-update', state => states.push(state));
  const updater = new ShellUpdater({ paths, shellVersion: '0.55.0', shellRevision: revision,
    platform: 'darwin', arch: 'arm64', bundleType: 'app', pubkey: key.pubkey, fetch: transport,
    timers: fakeTimers(), now: () => Date.now(),
    runtimeUpdate: target => manager.checkForUpdate(target),
  });
  await updater.start();
  t.after(() => updater.stop());
  const shellBytes = Buffer.from('fresh shell archive includes the current daemon');
  for (const version of ['0.55.1', '0.55.2']) {
    // Build a valid signed independent runtime archive/feed for this tag.
    const staged = stageRuntime(paths.runtimeUpdates, fx.bundled.root, version);
    const file = path.join(fx.base, 'ws-mcp-runtime-' + archivePlatform + '-' + version + '.' + format);
    packArchive(staged.dir, file, { platform: archivePlatform });
    runtimeAssets.push(path.basename(file));
    const urlBase = feed.assetUrl(feed.GITHUB, 'v' + version, '');
    const signed = await generate({ version, channel: 'stable', mcpProtocol: '2025-03-26', minShellAPI: 1,
      urlBase, output: path.join(fx.base, 'feed-' + version),
      archives: [{ platform: archivePlatform, file, format }],
      env: { WERKSCHAFT_RUNTIME_SIGNING_KEY: pair.secret, WERKSCHAFT_RUNTIME_PUBLIC_KEY: pair.publicKey },
    });
    routes[urlBase + MANIFEST] = { bytes: fs.readFileSync(signed.manifestPath) };
    routes[urlBase + MANIFEST + '.sig'] = { bytes: fs.readFileSync(signed.sigPath) };
    routes[urlBase + path.basename(file)] = { bytes: fs.readFileSync(file) };
    routes[feed.GITHUB_API + '/repos/' + feed.REPO + '/releases/latest'] = { json: release('v' + version) };
    routes[urlBase + feed.MANIFEST] = { json: {
      ...manifest(version, shellBytes, key.sign(shellBytes, version)), shellRevision: revision,
    } };
    world.onFetch = async ({ args }) => {
      const get = name => args[args.indexOf(name) + 1];
      assert.equal(get('--manifest-url'), urlBase + MANIFEST);
      assert.equal(get('--channel'), 'stable');
      assert.equal(get('--shell-api'), '1');
      // Replace only native runtime transport/staging. The production feed
      // verifier checks real downloaded signatures and archive checksums.
      const downloaded = path.join(fx.base, 'download-' + version);
      fs.mkdirSync(downloaded);
      for (const name of [MANIFEST, MANIFEST + '.sig', path.basename(file)]) {
        const response = await transport(urlBase + name);
        fs.writeFileSync(path.join(downloaded, name), Buffer.from(await response.arrayBuffer()));
      }
      await verify({ dir: downloaded, version, channel: 'stable', pubkey: pair.publicKey,
        archives: [{ platform: archivePlatform, file: path.join(downloaded, path.basename(file)), format }] });
      return { stdout: JSON.stringify({ status: 'installed', version, channel: 'stable', dir: staged.dir }) };
    };
    // Use check directly to avoid introducing real time into throttle tests.
    const status = await updater.check('stable', true);
    assert.equal(status.state, 'runtime');
    assert.equal(manager.runtimeUpdateState().pending.version, version);
    assert.equal(updater.readyVersion(), null);
    assert.deepEqual(await manager.applyPending(), { ok: true });
    assert.equal(manager.pinned().version, version);
  }
  assert.equal(states.filter(state => state.pending).length >= 2, true);
  assert.equal(calls.filter(call => runtimeAssets.some(name => call.url.endsWith('/' + name))).length, 2);
  assert.equal(calls.some(call => call.url.endsWith(feed.PLATFORMS.app.asset)), false);
  assert.equal(calls.some(call => /Werkschaft-.*\.(?:exe|msi|zip|AppImage|app\.tar\.gz)$/.test(call.url)), false);
});
