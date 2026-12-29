'use strict';
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const identity = require('../electron/identity.cjs');
const f = require('../electron/update-feed.cjs');
const U = require('../electron/shell-updater.cjs');
const { ShellUpdater } = U;
const { makeKey, release, manifest, fakeFetch, fakeTimers, targz, appEntries } = require('./update-fixtures.cjs');
const { zipArchive, peExecutable, appImageBytes } = require('./e1-fakes.cjs');
const { OWNED, PortableError } = require('../electron/portable-contract.cjs');
const { translate } = require('../electron/i18n.cjs');

const API = `${f.GITHUB_API}/repos/${f.REPO}/releases`;
const NSIS = f.PLATFORMS.nsis;
const PAYLOAD = Buffer.concat([Buffer.from('MZ'), Buffer.alloc(64, 1)]);

function tmp(t) {
  const dir = fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(), 'shell-updater-test-')));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

// Routes publishing `version` as the latest stable (or a canary page entry).
function publish(routes, key, version, { platform = NSIS, bytes = PAYLOAD, served = bytes, signedAs = version } = {}) {
  const tag = `v${version}`;
  if (/-canary\./.test(version)) routes[`${API}?per_page=${f.PAGE_SIZE}&page=1`] = { json: [release(tag, { platform })] };
  else routes[`${API}/latest`] = { json: release(tag, { platform }) };
  routes[f.assetUrl(f.GITHUB, tag, f.MANIFEST)] = { json: manifest(version, bytes, key.sign(bytes, signedAs), platform) };
  routes[f.assetUrl(f.GITHUB, tag, platform.asset)] = () => ({ bytes: served });
  return routes;
}

function harness(t, options = {}) {
  const root = options.root || tmp(t);
  const key = options.key || makeKey();
  const routes = options.routes || {};
  const clock = { now: 10_000 };
  const record = { statuses: [], labels: [], spawns: [], quits: 0, asks: [], tells: [], fetches: [] };
  const make = (extra = {}) => {
    const up = new ShellUpdater({
      paths: identity.paths(root), shellVersion: '1.2.0', platform: 'win32', arch: 'x64',
      execPath: 'C:\\Werkschaft\\werkschaft-desktop.exe', bundleType: 'nsis', env: { WS_CACHE_HOME: root }, tmpdir: root,
      fetch: fakeFetch(routes, record.fetches), pubkey: key.pubkey, timers: fakeTimers(), now: () => clock.now,
      spawn: (file, args, opts) => {
        record.spawns.push({ file, args, opts });
        const child = new EventEmitter();
        child.pid = 424242;
        child.unref = () => {};
        setImmediate(() => child.emit('spawn'));
        return child;
      },
      quit: () => { record.quits++; },
      ask: async (title, message, proceed) => { record.asks.push({ title, message, proceed }); return (options.answers || []).shift() ?? false; },
      tell: async (kind, title, message) => { record.tells.push({ kind, title, message }); },
      ...options.extra, ...extra,
    });
    up.on('status', s => record.statuses.push(s));
    up.on('menu-label', l => record.labels.push(l));
    return up;
  };
  return { root, key, routes, clock, record, make };
}

test('constants and labels match updates.rs', () => {
  assert.equal(U.FIRST_CHECK_MS, 8_000);
  assert.equal(U.INTERVAL_MS, 6 * 60 * 60 * 1000);
  assert.equal(U.MIN_CHECK_INTERVAL_MS, 2_000);
  assert.equal(U.CHECK_LABEL, 'Check for Updates…');
  assert.equal(U.menuLabel(null), 'Check for Updates…');
  assert.equal(U.menuLabel('0.52.1'), 'Restart to Update (v0.52.1)');
  for (const label of [U.CHECK_LABEL, U.menuLabel('1.2.3')]) assert.ok(!/holder|daemon/i.test(label));
});

test('an empty pubkey or unknown bundle means no updater (UNAVAILABLE)', async (t) => {
  const h = harness(t, { extra: { pubkey: '  ' } });
  const up = h.make();
  assert.equal(up.available(), false);
  assert.equal(up.status(), null);
  assert.equal(await up.command('check'), null);
  await up.start();
  await up.menuCheck();
  assert.deepEqual(h.record.tells, [{ kind: 'info', title: 'Updates unavailable', message: U.UNAVAILABLE }]);
  assert.equal(h.record.fetches.length, 0);
  assert.equal(h.make({ pubkey: h.key.pubkey, bundleType: null }).available(), false);
  assert.equal(h.make({ pubkey: h.key.pubkey, platform: 'darwin', arch: 'arm64', bundleType: undefined,
    execPath: '/x/Electron.app/Contents/MacOS/Electron' }).available(), false);
});

test('channel and initial status follow the running version', (t) => {
  const h = harness(t);
  assert.deepEqual(h.make().channel(), { version: '1.2.0', canary: false });
  assert.deepEqual(h.make({ shellVersion: '1.3.0-canary.2' }).channel(), { version: '1.3.0-canary.2', canary: true });
  assert.deepEqual(h.make().status(), { state: 'phase', phase: { phase: 'unchecked' } });
  assert.equal(h.make().menuLabel(), U.CHECK_LABEL);
});

test('start: first background check after 8 s, then every 6 h', async (t) => {
  const h = harness(t);
  publish(h.routes, h.key, '1.3.0');
  const up = h.make();
  await up.start();
  assert.deepEqual(h.record.statuses, [{ state: 'phase', phase: { phase: 'unchecked' } }]);
  assert.deepEqual(up.timers.delays(), [8_000]);
  await up.timers.fire(8_000);
  assert.deepEqual(h.record.statuses.at(-1), {
    state: 'available', version: '1.3.0', current: '1.2.0', skipped: false, action: null,
    phase: { phase: 'available', version: '1.3.0', action: null, skipped: false },
  });
  assert.deepEqual(up.timers.delays(), [U.INTERVAL_MS]);
  up.stop();
  assert.deepEqual(up.timers.delays(), []);
});

test('manual checks: current, error, and the 2 s minimum interval', async (t) => {
  const h = harness(t);
  const up = h.make();
  await up.start();
  const current = await up.command('check');
  assert.deepEqual(current, { state: 'current', version: '1.2.0', action: null, limited: false, phase: { phase: 'none' } });
  assert.equal(await up.command('check'), null);
  h.clock.now += 2_000;
  h.routes[`${API}/latest`] = new Response('boom', { status: 503 });
  assert.deepEqual(await up.command('check'), { state: 'error', action: null,
    message: 'The update server refused the request (HTTP 503).', phase: { phase: 'none' } });
  h.clock.now += 2_000;
  // stable-return is ignored on a stable build.
  assert.equal(await up.command('stable-return'), null);
  assert.equal(await up.command('werkschaft:update:check'), null);
});

test('skip persists across restarts and quiets background offers only', async (t) => {
  const h = harness(t);
  publish(h.routes, h.key, '1.3.0');
  const up = h.make();
  await up.start();
  await up.command('check');
  const skipped = await (async () => { await up.command('skip'); return h.record.statuses.at(-1); })();
  assert.deepEqual(skipped, { state: 'phase', phase: { phase: 'available', version: '1.3.0', action: null, skipped: true } });
  assert.equal(await up.command('skip'), null);
  assert.deepEqual(JSON.parse(fs.readFileSync(path.join(identity.paths(h.root).updates, 'preferences.json'), 'utf8')),
    { schema_version: 1, skipped: '1.3.0' });
  const next = h.make();
  await next.start();
  await next.timers.fire(8_000);
  assert.equal(h.record.statuses.at(-1).state, 'phase');
  assert.equal(h.record.statuses.at(-1).skipped, true);
  h.clock.now += 2_000;
  const manual = await next.command('check');
  assert.equal(manual.state, 'available');
  assert.equal(manual.skipped, true);
});

test('download verifies, stages and relabels; a restart restores the ready package', async (t) => {
  const h = harness(t);
  publish(h.routes, h.key, '1.3.0');
  const up = h.make();
  await up.start();
  await up.command('check');
  const ready = await up.command('download');
  assert.deepEqual(h.record.statuses.at(-2), { state: 'downloading', version: '1.3.0',
    phase: { phase: 'available', version: '1.3.0', action: null, skipped: false } });
  assert.deepEqual(ready, { state: 'ready', version: '1.3.0', action: null,
    phase: { phase: 'ready', version: '1.3.0', action: null, skipped: false } });
  assert.deepEqual(h.record.labels, ['Restart to Update (v1.3.0)']);
  assert.equal(up.menuLabel(), 'Restart to Update (v1.3.0)');
  assert.equal(await up.command('download'), null);
  assert.equal(await up.command('skip'), null);
  const reopened = h.make();
  await reopened.start();
  assert.deepEqual(reopened.status().phase, { phase: 'ready', version: '1.3.0', action: null, skipped: false });
  assert.equal(reopened.menuLabel(), 'Restart to Update (v1.3.0)');
  // A waiting update stops background checks.
  const fetches = h.record.fetches.length;
  await reopened.timers.fire(8_000);
  assert.equal(h.record.fetches.length, fetches);
  // Once the update is installed, the stale stage is cleared at startup.
  const updated = h.make({ shellVersion: '1.3.0' });
  await updated.start();
  assert.equal(updated.status().phase.phase, 'unchecked');
  assert.equal(fs.existsSync(path.join(identity.paths(h.root).updates, 'staged-package')), false);
});

test('a corrupt or mis-signed download is refused with a download-error', async (t) => {
  for (const [opts, message] of [
    [{ served: Buffer.concat([Buffer.from('MZ'), Buffer.alloc(64, 2)]) }, 'The update file did not match its release checksum.'],
    [{ signedAs: '1.3.1' }, 'The update signature could not be verified.'],
  ]) {
    const h = harness(t);
    publish(h.routes, h.key, '1.3.0', opts);
    const up = h.make();
    await up.start();
    await up.command('check');
    assert.deepEqual(await up.command('download'), {
      state: 'download-error', version: '1.3.0', message,
      downloadPage: 'https://github.com/kang-sw/werkschaft/releases/tag/v1.3.0',
      phase: { phase: 'available', version: '1.3.0', action: null, skipped: false },
    });
    assert.equal(fs.existsSync(path.join(identity.paths(h.root).updates, 'staged-package')), false);
    assert.equal(up.menuLabel(), U.CHECK_LABEL);
  }
});

test('restart waits for drafts, then starts the NSIS installer and quits', async (t) => {
  let drafts = false;
  const releases = [];
  const h = harness(t, { extra: { draftReady: async ({ requester }) => { releases.push(requester); return drafts; },
    releaseDrafts: () => releases.push('released') } });
  publish(h.routes, h.key, '1.3.0');
  const up = h.make();
  await up.start();
  await up.command('check');
  await up.command('download');
  const refused = await up.command('restart');
  assert.equal(refused, 'Could not save the dashboard draft. Send or discard it, then try again.');
  assert.deepEqual(h.record.statuses.at(-1), { state: 'apply-error', version: '1.3.0', message: refused,
    downloadPage: f.releasePage('1.3.0'), phase: { phase: 'ready', version: '1.3.0', action: null, skipped: false } });
  assert.deepEqual(releases, ['page']);
  assert.equal(h.record.spawns.length, 0);
  assert.equal(h.record.quits, 0);
  drafts = true;
  assert.equal(await up.command('restart'), null);
  assert.equal(h.record.spawns.length, 1);
  assert.deepEqual(h.record.spawns[0].args, ['/P /UPDATE /R /LANGUAGE=1033 /ARGS']);
  assert.equal(h.record.quits, 1);
});

test('an install failure reports apply-error and releases the drafts', async (t) => {
  const released = [];
  const h = harness(t, { extra: { releaseDrafts: ({ requester }) => released.push(requester),
    spawn: () => { throw Object.assign(new Error('no'), { code: 'EACCES' }); } } });
  publish(h.routes, h.key, '1.3.0');
  const up = h.make();
  await up.start();
  await up.command('check');
  await up.command('download');
  assert.equal(await up.command('restart'), 'Could not install the Werkschaft update. Retry or reinstall Werkschaft.');
  assert.deepEqual(released, ['page']);
  assert.equal(h.record.quits, 0);
  assert.equal(up.state.busy, false);
  assert.equal(up.closing, false);
});

test('canary and stable-return offers carry their action; a new offer replaces a ready one', async (t) => {
  const h = harness(t);
  publish(h.routes, h.key, '1.3.0');
  const up = h.make();
  await up.start();
  await up.command('check');
  await up.command('download');
  publish(h.routes, h.key, '1.4.0-canary.1');
  h.clock.now += 2_000;
  const canary = await up.command('canary');
  assert.equal(canary.state, 'available');
  assert.equal(canary.action, 'canary');
  assert.deepEqual(canary.phase, { phase: 'available', version: '1.4.0-canary.1', action: 'canary', skipped: false });
  assert.deepEqual(h.record.labels, ['Restart to Update (v1.3.0)', U.CHECK_LABEL]);
  assert.equal(fs.existsSync(path.join(identity.paths(h.root).updates, 'staged-package')), false);
  // A canary build may go back to the latest stable, even an older one.
  const c = harness(t, { key: h.key, routes: h.routes });
  const canaryBuild = c.make({ shellVersion: '1.4.0-canary.1' });
  await canaryBuild.start();
  const back = await canaryBuild.command('stable-return');
  assert.equal(back.state, 'available');
  assert.equal(back.action, 'stable-return');
  assert.equal(back.skipped, false);
});

test('menu: up to date, download then restart, and busy', async (t) => {
  const h = harness(t, { answers: [true, true] });
  const up = h.make();
  await up.start();
  await up.menuCheck();
  assert.deepEqual(h.record.tells.at(-1), { kind: 'info', title: 'Werkschaft is up to date', message: 'Werkschaft v1.2.0 is the newest version.' });
  publish(h.routes, h.key, '1.3.0');
  h.clock.now += 2_000;
  await up.menuCheck();
  assert.deepEqual(h.record.asks.map(a => [a.title, a.proceed]), [
    ['Werkschaft v1.3.0 is available', 'Download'], ['Restart to Update (v1.3.0)', 'Restart']]);
  assert.equal(h.record.spawns.length, 1);
  assert.equal(h.record.quits, 1);
  const busy = harness(t);
  const b = busy.make();
  await b.start();
  b.state.busy = true;
  await b.menuCheck();
  assert.deepEqual(busy.record.tells, [{ kind: 'info', title: 'Updates', message: U.BUSY }]);
  // Declining the download leaves the offer available.
  const later = harness(t, { answers: [false] });
  publish(later.routes, later.key, '1.3.0');
  const l = later.make();
  await l.start();
  await l.menuCheck();
  assert.equal(l.status().phase.phase, 'available');
  assert.equal(later.record.spawns.length, 0);
});

test('macOS restart swaps the bundle and relaunches through the injected hook', { skip: process.platform === 'win32' && 'requires POSIX execute bits and unprivileged bundle symlinks' }, async (t) => {
  const root = tmp(t);
  const bundle = path.join(root, 'Apps', 'Werkschaft.app');
  fs.mkdirSync(path.join(bundle, 'Contents/MacOS'), { recursive: true });
  fs.writeFileSync(path.join(bundle, 'Contents/MacOS/Werkschaft'), 'old', { mode: 0o755 });
  let relaunched = 0;
  const h = harness(t, { root, extra: { platform: 'darwin', arch: 'arm64', bundleType: undefined,
    execPath: path.join(bundle, 'Contents/MacOS/Werkschaft'), relaunch: () => { relaunched++; } } });
  const bytes = targz(appEntries({ marker: 'v130' }));
  publish(h.routes, h.key, '1.3.0', { platform: f.PLATFORMS.app, bytes });
  const up = h.make();
  assert.equal(up.bundleType, 'app');
  await up.start();
  await up.command('check');
  assert.equal((await up.command('download')).state, 'ready');
  assert.equal(await up.command('restart'), null);
  assert.match(fs.readFileSync(path.join(bundle, 'Contents/MacOS/Werkschaft'), 'utf8'), /v130/);
  assert.deepEqual(fs.readdirSync(path.dirname(bundle)), ['Werkschaft.app']);
  assert.equal(relaunched, 1);
  assert.equal(h.record.quits, 1);
});

// Electron's net.fetch has no opaque-redirect response: with redirect: 'manual'
// an unfollowed 3xx dies as "Redirect was cancelled". The feed walks GitHub's
// asset redirects itself, so ShellUpdater keeps Node's fetch (main.cjs passes
// none) and a net.fetch-shaped fetch would break every redirected asset.
test('the feed needs Node fetch redirect semantics; ShellUpdater defaults to Node fetch', async (t) => {
  const key = makeKey();
  const routes = publish({}, key, '1.3.0');
  const manifestUrl = f.assetUrl(f.GITHUB, 'v1.3.0', f.MANIFEST), cdn = 'https://objects.githubusercontent.com/m';
  routes[cdn] = routes[manifestUrl];
  routes[manifestUrl] = () => new Response(null, { status: 302, headers: { location: cdn } });
  const nodeLike = fakeFetch(routes);
  const netLike = async (url, init) => {
    const response = await nodeLike(url, init);
    if (init.redirect === 'manual' && response.status >= 300 && response.status < 400) throw new Error('Redirect was cancelled');
    return response;
  };
  const feed = fetch => new f.Feed({ platform: NSIS, fetch, pubkey: key.pubkey, timers: fakeTimers() });
  assert.equal((await feed(nodeLike).check('stable', '1.2.0')).offer.version, '1.3.0');
  await assert.rejects(feed(netLike).check('stable', '1.2.0'), /Could not reach the update feed/);
  const up = new ShellUpdater({ paths: identity.paths(tmp(t)), shellVersion: '1.2.0', platform: 'win32', arch: 'x64',
    bundleType: 'nsis', env: {}, pubkey: key.pubkey });
  assert.equal(up.feed.fetch, globalThis.fetch);
});

test('equal revision checks delegate exact stable/canary/return targets and never stage a shell', async t => {
  const revision = '0123456789abcdef';
  const targets = [];
  const h = harness(t, { extra: { shellRevision: revision,
    runtimeUpdate: async target => { targets.push(target); return { status: 'installed', version: target.version }; },
  } });
  const up = h.make({ shellVersion: '1.4.0-canary.1' });
  await up.start(); t.after(() => up.stop());
  for (const [command, target] of [['check', '1.5.0'], ['canary', '1.6.0-canary.2'], ['stable-return', '1.3.0']]) {
    publish(h.routes, h.key, target);
    h.routes[f.assetUrl(f.GITHUB, 'v' + target, f.MANIFEST)].json.shellRevision = revision;
    h.clock.now += U.MIN_CHECK_INTERVAL_MS;
    const event = await up.command(command);
    assert.equal(event.state, 'runtime');
    assert.equal(event.version, target);
    assert.equal(up.readyVersion(), null);
    assert.equal(up.state.selected, null);
    assert.equal(await up.command('download'), null);
    assert.equal(await up.command('restart'), null);
  }
  assert.deepEqual(targets, [{ action: 'stable', version: '1.5.0' }, { action: 'canary', version: '1.6.0-canary.2' },
    { action: 'stable-return', version: '1.3.0' }]);
  assert.equal(h.record.fetches.some(call => call.url.endsWith(NSIS.asset)), false);
  assert.equal(h.record.spawns.length, 0);
});

test('restore and fresh equal-revision checks discard a cached ready shell without restart bypass', async t => {
  const revision = '0123456789abcdef';
  const h = harness(t);
  publish(h.routes, h.key, '1.3.0');
  h.routes[f.assetUrl(f.GITHUB, 'v1.3.0', f.MANIFEST)].json.shellRevision = revision;
  const legacy = h.make();
  await legacy.start();
  await legacy.command('check');
  await legacy.command('download');
  assert.equal(legacy.readyVersion(), '1.3.0');
  legacy.stop();
  const up = h.make({ shellRevision: revision, runtimeUpdate: async () => ({ status: 'present' }) });
  await up.start(); t.after(() => up.stop());
  assert.equal(up.readyVersion(), null);
  assert.equal(await up.command('restart'), null);
  assert.equal(fs.existsSync(up.cache.stage), false);
  assert.equal(h.record.spawns.length, 0);
  // Simulate a ready stage from a previous feed response in this same process.
  up.state.selected = { offer: legacy.state.selected.offer, ready: true };
  await up.command('check');
  assert.equal(up.state.selected, null);
});

test('failed runtime-only checks stay visible and never fall back to shell download', async t => {
  const revision = '0123456789abcdef';
  const h = harness(t, { extra: { shellRevision: revision,
    runtimeUpdate: async () => ({ status: 'incompatible', error: 'runtime needs shell API 2, this shell provides 1' }),
  } });
  publish(h.routes, h.key, '1.3.0');
  h.routes[f.assetUrl(f.GITHUB, 'v1.3.0', f.MANIFEST)].json.shellRevision = revision;
  const up = h.make();
  await up.start(); t.after(() => up.stop());
  const result = await up.command('check');
  assert.equal(result.state, 'error');
  assert.equal(result.message, 'The background service needs Werkschaft API 2, but this Werkschaft provides API 1.');
  assert.equal(up.readyVersion(), null);
  assert.equal(await up.command('download'), null);
  assert.equal(h.record.fetches.length, 2);
});

test('manual check errors are normalized at the status boundary (feed and runtime)', async t => {
  const secret = 'token=SECRET-QUERY raw-response-body';
  const generic = 'Could not check for updates. Check the network connection and try again.';
  // Feed path: classified reasons preserved, raw bodies never published,
  // background failures stay silent, and the menu dialog shows the same
  // normalized message.
  const h = harness(t);
  const up = h.make();
  await up.start(); t.after(() => up.stop());
  h.routes[`${API}/latest`] = new Response(secret, { status: 429 });
  const rateLimited = await up.command('check');
  assert.deepEqual(rateLimited, { state: 'error', action: null,
    message: 'GitHub API rate limit exceeded (HTTP 429). Retry later.', phase: { phase: 'unchecked' } });
  assert.ok(!JSON.stringify(rateLimited).includes('SECRET-QUERY'));
  h.clock.now += U.MIN_CHECK_INTERVAL_MS;
  h.routes[`${API}?per_page=${f.PAGE_SIZE}&page=1`] = new Response(secret, { status: 503 });
  const canary = await up.command('canary');
  assert.equal(canary.state, 'error');
  assert.equal(canary.action, 'canary');
  assert.equal(canary.message, 'The update server refused the request (HTTP 503).');
  assert.ok(!JSON.stringify(canary).includes('SECRET-QUERY'));
  h.clock.now += U.MIN_CHECK_INTERVAL_MS;
  const background = await up.checkSoon();
  assert.equal(background.state, 'phase');
  assert.equal('message' in background, false);
  up.feed.check = async () => { throw new Error(`GET https://api.github.com/x?${secret}`); };
  h.clock.now += U.MIN_CHECK_INTERVAL_MS;
  const unclassified = await up.command('check');
  assert.equal(unclassified.state, 'error');
  assert.equal(unclassified.message, generic);
  assert.ok(!JSON.stringify(unclassified).includes('SECRET-QUERY'));
  h.clock.now += U.MIN_CHECK_INTERVAL_MS;
  await up.menuCheck();
  assert.deepEqual(h.record.tells.at(-1), { kind: 'warning', title: 'Update check failed', message: generic });
  // Runtime-delegation path: the same normalization boundary applies.
  const revision = '0123456789abcdef';
  async function runtimeCase(runtimeUpdate) {
    const rh = harness(t, { extra: { shellRevision: revision, runtimeUpdate } });
    publish(rh.routes, rh.key, '1.3.0');
    rh.routes[f.assetUrl(f.GITHUB, 'v1.3.0', f.MANIFEST)].json.shellRevision = revision;
    const rup = rh.make();
    await rup.start(); t.after(() => rup.stop());
    return rup.command('check');
  }
  assert.equal((await runtimeCase(async () => ({ status: 'error', error: 'Runtime update service request failed.' }))).message,
    'The background service update request failed.');
  assert.equal((await runtimeCase(async () => ({ status: 'incompatible', error: 'no runtime package for platform darwin-arm64' }))).message,
    'No background service package for platform darwin-arm64.');
  const rawRuntime = await runtimeCase(async () => ({ status: 'error', error: `runtime manifest: GET https://x/y?${secret}` }));
  assert.equal(rawRuntime.state, 'error');
  assert.equal(rawRuntime.message, generic);
  assert.ok(!JSON.stringify(rawRuntime).includes('SECRET-QUERY'));
  const throwing = await runtimeCase(async () => { throw new Error(`boom https://x/y?${secret}`); });
  assert.equal(throwing.state, 'error');
  assert.equal(throwing.message, generic);
  assert.ok(!JSON.stringify(throwing).includes('SECRET-QUERY'));
});

test('shell updater forwards only validated overflow diagnostic fields to the log', async t => {
  const h = harness(t);
  const up = h.make();
  const logs = [];
  up.log = (message) => logs.push(String(message));
  await up.start(); t.after(() => up.stop());
  up.feed.check = async () => {
    const error = new Error('The update response exceeded its expected size.');
    error.updateDiagnostic = { host: 'api.github.com',
      pathname: '/repos/kang-sw/werkschaft/releases',
      limitBytes: f.MAX_JSON, observedBytes: f.MAX_JSON + 1,
      secret: 'SECRET-DIAG',
      url: 'https://user:SECRET-PASS@api.github.com/x?token=SECRET-QUERY',
      body: 'SECRET-BODY' };
    throw error;
  };
  const result = await up.command('check');
  assert.equal(result.state, 'error');
  assert.equal(result.message, 'The update response exceeded its expected size.');
  const joined = logs.join('\n');
  assert.ok(joined.includes('Shell update overflow diagnostic:'), joined);
  assert.ok(joined.includes('"host":"api.github.com"'), joined);
  assert.ok(joined.includes('"pathname":"/repos/kang-sw/werkschaft/releases"'), joined);
  assert.ok(joined.includes(`"limitBytes":${f.MAX_JSON}`), joined);
  assert.ok(joined.includes(`"observedBytes":${f.MAX_JSON + 1}`), joined);
  for (const secret of ['SECRET-DIAG', 'SECRET-PASS', 'SECRET-QUERY', 'SECRET-BODY', 'user:']) {
    assert.ok(!joined.includes(secret), secret);
    assert.ok(!JSON.stringify(result).includes(secret), secret);
  }
});

test('shell updater drops invalid overflow diagnostic fields and extra data from the log', async t => {
  const h = harness(t);
  const up = h.make();
  const logs = [];
  up.log = (message) => logs.push(String(message));
  await up.start(); t.after(() => up.stop());
  up.feed.check = async () => {
    const error = new Error('The update response exceeded its expected size.');
    error.updateDiagnostic = { host: 'user:SECRET-PASS@api.github.com',
      pathname: 'https://example.com/x?token=SECRET-QUERY',
      limitBytes: f.MAX_JSON, observedBytes: f.MAX_JSON + 1,
      extra: 'SECRET-DIAG' };
    throw error;
  };
  const result = await up.command('check');
  assert.equal(result.state, 'error');
  assert.equal(result.message, 'The update response exceeded its expected size.');
  const joined = logs.join('\n');
  assert.ok(joined.includes(`"limitBytes":${f.MAX_JSON},"observedBytes":${f.MAX_JSON + 1}`), joined);
  for (const secret of ['SECRET-DIAG', 'SECRET-PASS', 'SECRET-QUERY', 'user:SECRET-PASS@api.github.com']) {
    assert.ok(!joined.includes(secret), secret);
    assert.ok(!JSON.stringify(result).includes(secret), secret);
  }
});

// An installed portable app and a fake Windows. `helper` plays the bootstrap's
// side of the handshake (see update-portable.test.cjs); time passes only while
// the installer sleeps.
const APP = [identity.WINDOWS_EXE, 'resources/bundle-type', OWNED];
const HELPER = 5000, CREATED = '134115264000000001';
const portableTree = (files, bodies = {}) => files.map(rel => [rel, bodies[rel] ??
  (rel === OWNED ? JSON.stringify({ version: 1, files }) : rel.endsWith('bundle-type') ? 'portable' : rel)]);
const portableZip = (files = APP, bodies = {}) => zipArchive(portableTree(files, { [identity.WINDOWS_EXE]: peExecutable(), ...bodies })
  .map(([rel, body]) => ({ name: `Werkschaft/${rel}`, body })));

function readyHelper(extra = {}) {
  return ({ p, plan, publish, child }) => {
    p.live.add(HELPER);
    publish('helper.json', { nonce: plan.nonce, pid: HELPER, created: CREATED });
    publish('ready.json', { nonce: plan.nonce, target: plan.target, outgoing: plan.outgoing, incoming: plan.incoming, work: plan.work,
      pid: HELPER, created: CREATED, holders: [], problem: null, ...extra });
    child.emit('exit', 0); child.emit('close');
  };
}

async function portableApp(t, { helper = readyHelper(), bytes = portableZip(), extra = {}, download = true } = {}) {
  const place = tmp(t), target = path.join(place, 'App');
  for (const [rel, body] of portableTree(APP)) {
    fs.mkdirSync(path.dirname(path.join(target, rel)), { recursive: true });
    fs.writeFileSync(path.join(target, rel), body);
  }
  const p = { place, target, live: new Set([process.pid]), events: [], logs: [], settled: [], time: 1_000_000 };
  // Bundle detection joins with Windows separators, also on a POSIX test host.
  const native = file => (process.platform !== 'win32' && typeof file === 'string' ? file.replace(/\\/g, '/') : file);
  const h = harness(t, { extra: {
    fs: { ...fs, readFileSync: (file, ...args) => fs.readFileSync(native(file), ...args) },
    bundleType: undefined, execPath: path.join(target, identity.WINDOWS_EXE), resourcesDir: path.join(target, 'resources'),
    env: { WS_CACHE_HOME: path.join(place, 'cache'), SYSTEMROOT: 'C:\\Windows' }, log: line => p.logs.push(line),
    discoverDaemon: async () => { p.events.push('drain'); return null; },
    spawn: (file, args, opts) => {
      p.events.push('helper');
      h.record.spawns.push({ file, args, opts });
      const child = Object.assign(new EventEmitter(), { pid: 6000, kill() { child.emit('exit', null); child.emit('close'); } });
      const work = opts.env.WERKSCHAFT_PORTABLE_WORK;
      setImmediate(() => helper({ p, child, work, plan: JSON.parse(fs.readFileSync(path.join(work, 'plan.json'), 'utf8')),
        publish: (name, value) => fs.writeFileSync(path.join(work, name), JSON.stringify(value)) }));
      return child;
    },
    portableIo: {
      processKill: pid => { if (!p.live.has(pid)) throw Object.assign(new Error('gone'), { code: 'ESRCH' }); },
      clock: { now: () => p.time, sleep: ms => { p.time += ms; return new Promise(resolve => setImmediate(resolve)); } },
    },
    quit: () => { p.events.push('quit'); h.record.quits++; }, ...extra,
  } });
  publish(h.routes, h.key, '1.3.0', { platform: f.PLATFORMS.portable, bytes });
  const up = h.make();
  up.on('install-settled', event => p.settled.push(event));
  await up.start(); t.after(() => up.stop());
  assert.equal((await up.command('check')).state, 'available');
  if (download) assert.equal((await up.command('download')).state, 'ready');
  p.works = () => fs.readdirSync(place).filter(name => name.startsWith('.Werkschaft.'));
  p.work = () => path.join(place, p.works()[0]);
  p.assertOpen = () => {
    assert.equal(h.record.quits, 0);
    assert.deepEqual([up.installing, up.closing, up.state.busy], [false, false, false]);
    assert.equal(fs.readFileSync(path.join(target, identity.WINDOWS_EXE), 'utf8'), identity.WINDOWS_EXE);
  };
  return Object.assign(p, { h, up });
}

test('portable/AppImage signed offers hand off to their own helper only after verified restart', async t => {
  const appImage = async () => {
    const root = tmp(t), image = path.join(root, 'installed', 'Werkschaft.AppImage'), resourcesDir = path.join(root, 'mount', 'resources');
    for (const dir of [path.dirname(image), resourcesDir]) fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(resourcesDir, 'bundle-type'), 'appimage');
    fs.writeFileSync(image, 'old');
    const h = harness(t, { root, extra: { platform: 'linux', bundleType: undefined, arch: 'x64', execPath: '/tmp/.mount_Werk/usr/bin/werkschaft-desktop',
      resourcesDir, env: { WS_CACHE_HOME: root, APPIMAGE: image } } });
    publish(h.routes, h.key, '1.3.0', { platform: f.PLATFORMS.appimage, bytes: appImageBytes() });
    const up = h.make();
    await up.start(); t.after(() => up.stop());
    assert.equal((await up.command('check')).state, 'available');
    assert.equal((await up.command('download')).state, 'ready');
    return { h, up, installed: image, before: 'old' };
  };
  const portable = async () => {
    const a = await portableApp(t);
    return { ...a, installed: path.join(a.target, identity.WINDOWS_EXE), before: identity.WINDOWS_EXE };
  };
  for (const [bundleType, install] of [['portable', portable], ['appimage', appImage]]) {
    if (bundleType === 'appimage' && process.platform === 'win32') continue; // native POSIX install path
    const { h, up, installed, before } = await install();
    assert.equal(up.bundleType, bundleType);
    assert.equal(h.record.spawns.length, 0);
    const stage = fs.readFileSync(up.cache.stage);
    fs.writeFileSync(up.cache.stage, Buffer.alloc(stage.length, 5));
    assert.match(await up.command('restart'), /Could not install/);
    assert.equal(h.record.spawns.length, 0, 'tampered persisted bytes are verified again before helper creation');
    assert.equal(h.record.quits, 0);
    fs.writeFileSync(up.cache.stage, stage);
    assert.equal(await up.command('restart'), null);
    assert.equal(h.record.quits, 1);
    const [call, ...rest] = h.record.spawns;
    assert.deepEqual(rest, []);
    assert.equal(!!call.opts.detached, bundleType === 'appimage', 'the portable helper detaches itself after its handshake');
    assert.ok(bundleType === 'portable' ? call.file.endsWith('powershell.exe') : call.file === '/bin/sh');
    assert.equal(fs.readFileSync(installed, 'utf8'), before, 'installed file stays in place until process exits');
  }
});

test('matching portable/AppImage revisions use runtime route with zero shell payload requests', async t => {
  for (const [bundleType, platform] of [['portable', 'win32'], ['appimage', 'linux']]) {
    const revision = '0123456789abcdef', targets = [];
    const h = harness(t, { extra: { bundleType, platform, shellRevision: revision,
      runtimeUpdate: async target => { targets.push(target); return { status: 'installed' }; } } });
    publish(h.routes, h.key, '1.3.0', { platform: f.PLATFORMS[bundleType] });
    h.routes[f.assetUrl(f.GITHUB, 'v1.3.0', f.MANIFEST)].json.shellRevision = revision;
    const up = h.make(); await up.start(); t.after(() => up.stop());
    assert.equal((await up.command('check')).state, 'runtime');
    assert.deepEqual(targets, [{ action: 'stable', version: '1.3.0' }]);
    assert.equal(h.record.fetches.length, 2);
    assert.equal(h.record.spawns.length, 0);
  }
});

test('a portable update quits only after its helper is ready and the update is committed', async t => {
  const a = await portableApp(t, { extra: { args: ['--hidden'], updaterPids: () => [4001] } });
  assert.equal(a.up.bundleType, 'portable');
  assert.equal(await a.up.command('restart'), null);
  assert.deepEqual(a.events, ['drain', 'helper', 'quit']);
  const plan = JSON.parse(fs.readFileSync(path.join(a.work(), 'plan.json'), 'utf8'));
  assert.deepEqual([plan.outgoing, plan.incoming, plan.arguments, plan.ignore], ['1.2.0', '1.3.0', '"--hidden"', [4001]]);
  assert.ok(fs.existsSync(path.join(a.work(), 'commit.json')));
  const [{ opts }] = a.h.record.spawns;
  assert.ok(!opts.detached, 'the bootstrap answers before the app quits');
  assert.deepEqual(a.settled, [{ failed: false, drainAttempted: true }]);
});

test('a folder that cannot be updated is refused before the download, in the user\'s language', async t => {
  for (const locale of ['en', 'ko']) {
    const a = await portableApp(t, { download: false, extra: { locale } });
    fs.writeFileSync(path.join(a.target, 'uninstall.exe'), '');
    const fetched = a.h.record.fetches.length;
    const refused = await a.up.command('download');
    const message = translate(locale, 'updater.portable.mixed');
    assert.deepEqual([refused.state, refused.message, refused.downloadPage], ['apply-error', message, f.releasePage('1.3.0')]);
    assert.equal(a.h.record.fetches.length, fetched, 'nothing was downloaded');
    assert.deepEqual(a.events, []);
    a.h.clock.now += U.MIN_CHECK_INTERVAL_MS;
    a.up.ask = async () => true;
    await a.up.menuCheck();
    assert.deepEqual(a.h.record.tells, [{ kind: 'warning', title: translate(locale, 'updater.notAppliedTitle'), message }]);
    a.assertOpen();
  }
});

test('a mixed folder stays portable and still takes a daemon-only update', async t => {
  const revision = '0123456789abcdef', targets = [];
  const a = await portableApp(t, { download: false, extra: { shellRevision: revision,
    runtimeUpdate: async target => { targets.push(target); return { status: 'installed' }; } } });
  fs.writeFileSync(path.join(a.target, 'uninstall.exe'), '');
  a.h.routes[f.assetUrl(f.GITHUB, 'v1.3.0', f.MANIFEST)].json.shellRevision = revision;
  const up = a.h.make();
  assert.equal(up.bundleType, 'portable');
  await up.start(); t.after(() => up.stop());
  assert.equal((await up.command('check')).state, 'runtime');
  assert.deepEqual(targets, [{ action: 'stable', version: '1.3.0' }]);
  assert.deepEqual([a.events, a.works()], [[], []]);
});

test('a portable package or folder that fails a check leaves the daemon running', async t => {
  const cases = [
    ['collision', { bytes: portableZip([...APP, 'notes.txt']) }, a => fs.writeFileSync(path.join(a.target, 'notes.txt'), 'mine')],
    ['mixed', {}, a => fs.writeFileSync(path.join(a.target, 'uninstall.exe'), '')],
    ['ownership', {}, a => fs.rmSync(path.join(a.target, OWNED))],
    ['ownership', { bytes: portableZip(APP, { [OWNED]: '{}' }) }, () => {}],
  ];
  for (const [reason, options, arrange] of cases) {
    const a = await portableApp(t, options);
    arrange(a);
    const message = await a.up.command('restart');
    assert.equal(message, translate('en', `updater.portable.${reason}`));
    assert.deepEqual(a.events, [], 'no drain and no helper');
    assert.deepEqual(a.settled, [{ failed: true, drainAttempted: false }]);
    assert.deepEqual(a.works(), []);
    a.assertOpen();
  }
});

test('a refused daemon drain drops the extracted portable update', async t => {
  const events = [];
  let released = 0;
  const a = await portableApp(t, { extra: { releaseDrafts: () => { released++; }, discoverDaemon: async () => ({
    version: '1.2.0', shutdown: async () => { events.push('shutdown'); assert.equal(a.works().length, 1, 'extracted first'); },
    waitStopped: async () => false }) } });
  assert.equal(await a.up.command('restart'), translate('en', 'updater.install.drainFailed'));
  assert.deepEqual(events, ['shutdown']);
  assert.deepEqual([a.events, a.works(), released], [[], [], 1]);
  assert.deepEqual(a.settled, [{ failed: true, drainAttempted: true }]);
  a.assertOpen();
});

test('a portable helper that never answers keeps the app open with a fixed reason', async t => {
  const a = await portableApp(t, { helper: () => {} });
  assert.equal(await a.up.command('restart'), translate('en', 'updater.portable.handshake'));
  assert.deepEqual(a.events, ['drain', 'helper']);
  assert.ok(fs.existsSync(path.join(a.work(), 'cancel.json')), 'a late helper finds the cancellation');
  assert.ok(!fs.existsSync(path.join(a.work(), 'commit.json')));
  const status = a.h.record.statuses.at(-1);
  assert.equal(status.state, 'apply-error');
  assert.ok(!JSON.stringify(status).includes(a.place), 'no local path reaches the page');
  assert.ok(a.logs.some(line => line.includes('Timed out') && line.includes(a.work())), 'the log has the raw problem and the kept folder');
  a.assertOpen();
});

test('a program that holds portable files is named in the user\'s language', async t => {
  for (const locale of ['en', 'ko']) {
    const a = await portableApp(t, { extra: { locale, updaterPids: () => [4001] }, helper: context => {
      readyHelper({ holders: [{ pid: 4001, name: 'werkschaft-desktop' }, { pid: 4100, name: 'pi\u202e\r\nhost' }] })(context);
      context.p.live.delete(HELPER);
    } });
    assert.equal(await a.up.command('restart'), translate(locale, 'updater.portable.blocked', { name: 'pi host', pid: 4100 }));
    assert.deepEqual(a.works(), []);
    a.assertOpen();
  }
});

test('install error messages use fixed text and bound a foreign process name', () => {
  const blocked = details => U.installErrorMessage(new PortableError('blocked', details));
  assert.ok(blocked({ name: 'x'.repeat(500), pid: 7 }).startsWith(`${'x'.repeat(64)} (PID 7) `));
  assert.ok(blocked({ name: '\u0000', pid: '7; rm' }).startsWith('? (PID ?) '));
  for (const error of [new Error('SECRET'), new PortableError('failed', { problem: 'SECRET' }), new PortableError('constructor', { problem: 'SECRET' })]) {
    assert.equal(U.installErrorMessage(error), translate('en', 'updater.install.failed'));
  }
});

test('a portable update that cannot be committed is cancelled and the app stays open', async t => {
  const a = await portableApp(t);
  const installPackage = a.up.installPackage.bind(a.up);
  a.up.installPackage = async (...args) => {
    const restart = await installPackage(...args);
    a.live.delete(HELPER); // The helper dies between its answer and the commit.
    return restart;
  };
  assert.equal(await a.up.command('restart'), translate('en', 'updater.portable.handshake'));
  assert.deepEqual(a.works(), []);
  a.assertOpen();
});

test('quitting during a portable update cancels it without an error or a restart', async t => {
  for (const during of ['drain', 'handoff']) {
    let quitting = false;
    const a = await portableApp(t, { extra: { exiting: () => quitting } });
    const installPackage = a.up.installPackage.bind(a.up);
    a.up.installPackage = async (...args) => {
      if (during === 'drain') quitting = true;
      const restart = await installPackage(...args);
      quitting = true;
      a.live.delete(HELPER);
      return restart;
    };
    a.h.record.statuses.length = 0;
    assert.equal(await a.up.command('restart'), null);
    assert.deepEqual(a.events, during === 'drain' ? [] : ['drain', 'helper']);
    assert.deepEqual(a.works(), []);
    assert.ok(!a.h.record.statuses.some(status => status.state === 'apply-error'));
    a.assertOpen();
  }
});

test('an earlier update\'s incident is held once until a dashboard acknowledges it', t => {
  const incident = { reason: 'interrupted', nonce: 'a'.repeat(32), outgoing: '1.2.0', incoming: '1.3.0',
    work: 'D:\\.Werkschaft.x', backup: 'D:\\.Werkschaft.x\\old', log: 'SECRET.log' };
  const h = harness(t);
  const up = h.make({ bundleType: 'portable' });
  let signalled = 0;
  up.on('notice', () => { signalled++; });
  up.reportIncident(incident);
  up.reportIncident({ ...incident });
  assert.equal(signalled, 1);
  const message = translate('en', 'updater.incident.interrupted', incident);
  for (const value of ['1.2.0', '1.3.0', incident.work, 'recover.cmd']) assert.ok(message.includes(value), value);
  for (let i = 0; i < 2; i++) {
    assert.deepEqual(up.notices(), [{ id: incident.nonce, status: { state: 'apply-error', version: '1.3.0', message,
      downloadPage: f.releasePage('1.3.0'), phase: { phase: 'unchecked' } } }], 'reading does not acknowledge');
  }
  assert.deepEqual(h.record.statuses, [], 'an incident is not a status that only an open page sees');
  assert.equal(up.acknowledgeNotice('other'), false);
  assert.equal(up.acknowledgeNotice(incident.nonce), true);
  assert.deepEqual(up.notices(), []);
  for (const [key, extra] of [['failed', { reason: 'failed', work: null }], ['failedKept', { reason: 'failed' }], ['notStarted', { work: null }]]) {
    assert.equal(up.incidentMessage({ ...incident, ...extra }), translate('en', `updater.incident.${key}`, incident), key);
  }
});

test('restart drains the discovered daemon before installing the verified package', async t => {
  const events = [];
  const h = harness(t, { extra: { discoverDaemon: async () => {
    events.push('discover');
    return { version: '1.2.0', shutdown: async () => events.push('shutdown'),
      waitStopped: async ms => { assert.equal(ms, 45000); events.push('stopped'); return true; } };
  } } });
  publish(h.routes, h.key, '1.3.0');
  const up = h.make();
  await up.start();
  await up.command('check');
  assert.equal((await up.command('download')).state, 'ready');
  up.installPackage = async () => { events.push('install'); return () => events.push('relaunch'); };
  await up.command('restart');
  assert.deepEqual(events, ['discover', 'shutdown', 'stopped', 'install', 'relaunch']);
  assert.equal(h.record.quits, 1);
});

test('background runtime failures publish silent phases while manual failures remain visible', async t => {
  for (const outcome of [null, { status: 'error' }, { status: 'incompatible' }, { status: 'quarantined' }]) {
    const h = harness(t);
    const up = h.make({ runtimeUpdate: async () => outcome });
    up.feed.check = async () => ({ runtime: { version: '1.3.0' } });
    assert.equal((await up.check(f.ACTIONS.STABLE, false)).state, 'phase');
    assert.equal((await up.check(f.ACTIONS.STABLE, true)).state, 'error');
  }
});

test('restart aborts the install on a refused or stalled drain, and proceeds when no daemon is proven', async t => {
  const cases = [
    ['shutdown throws', async () => ({
      version: '1.2.0',
      shutdown: async () => { throw new Error('409 Conflict SECRET'); },
      waitStopped: async () => { throw new Error('must not wait after refusal'); },
    }), false],
    ['shutdown returns a refusal', async (events) => ({
      version: '1.2.0',
      shutdown: async () => ({ kind: 'incomplete', remaining: 1 }),
      waitStopped: async () => { events.push('waited'); return true; },
    }), false],
    ['daemon never stops', async () => ({
      version: '1.2.0',
      shutdown: async () => {},
      waitStopped: async () => false,
    }), false],
    ['discovery unavailable', async () => { throw new Error('no endpoint'); }, true],
    ['newer daemon preserved', async () => ({
      version: '9.9.9',
      shutdown: async () => { throw new Error('must not drain a newer daemon'); },
      waitStopped: async () => true,
    }), true],
  ];
  for (const [name, discoverDaemon, installs] of cases) {
    const events = [];
    const h = harness(t, { extra: { discoverDaemon: (...args) => discoverDaemon(events, ...args) } });
    publish(h.routes, h.key, '1.3.0');
    const up = h.make();
    await up.start();
    await up.command('check');
    assert.equal((await up.command('download')).state, 'ready', name);
    const settled = [];
    up.on('install-settled', (event) => settled.push(event));
    up.installPackage = async () => { events.push('install'); return () => events.push('relaunch'); };
    const result = await up.command('restart');
    if (installs) {
      assert.equal(result, null, name);
      assert.deepEqual(events.filter(e => e === 'install'), ['install'], name);
      assert.equal(h.record.quits, 1, name);
    } else {
      assert.match(result, /could not be stopped for the update, so the update was not installed/, name);
      assert.ok(!result.includes('SECRET'), name);
      assert.deepEqual(events.filter(e => e === 'install' || e === 'relaunch'), [], name + ': never installs over a live daemon');
      assert.equal(h.record.quits, 0, name);
      assert.deepEqual(settled, [{ failed: true, drainAttempted: true }], name + ': recovery settles as failed');
      assert.equal(up.installing, false, name);
      assert.equal(up.closing, false, name + ': cancellation state is preserved for a retry');
      assert.equal(up.state.busy, false, name);
    }
  }
});


test('portable post-drain failures survive stale acknowledgements and reconnect until retry', async t => {
  const { installNativeBridges } = require('../electron/native-bridges.cjs');
  const { DASHBOARD } = require('../electron/ipc-channels.cjs');
  const { FakeIpcMain, FakeWebContents, FakeWindow, senderEvent } = require('./e1-fakes.cjs');
  for (const locale of ['en', 'ko']) {
    let retry = false, retryNotices;
    const a = await portableApp(t, { extra: { locale,
      draftReady: async () => {
        if (retry) retryNotices = a.up.notices();
        return !retry;
      },
    }, helper: context => {
      readyHelper({ holders: [{ pid: 828, name: 'pi' }] })(context);
      context.p.live.delete(HELPER);
    } });
    const origin = 'http://127.0.0.1:39417';
    const contents = new FakeWebContents(origin + '/');
    const ipcMain = new FakeIpcMain(), event = senderEvent(contents);
    const bridges = installNativeBridges({ ipcMain, updater: a.up,
      getMainWindow: () => new FakeWindow(contents),
      isDashboardSender: incoming => incoming.sender === contents,
      runtime: { pinned: () => ({ url: origin + '/', origin }) },
    });
    t.after(() => bridges.dispose());
    if (locale === 'en') ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_READY, event);
    const message = await a.up.command('restart');
    assert.equal(message, translate(locale, 'updater.portable.blocked', { name: 'pi', pid: 828 }));
    const held = a.up.notices();
    assert.equal(held.length, 1);
    assert.equal(held[0].status.message, message);
    assert.equal(held[0].status.downloadPage, a.h.record.statuses.at(-1).downloadPage);
    assert.ok(held[0].status.downloadPage.includes('1.3.0'));
    if (locale === 'ko') {
      assert.deepEqual(contents.sentOn(DASHBOARD.UPDATE_NOTICE), [], 'failure waits for a late subscriber');
      ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_READY, event);
    }
    assert.deepEqual(contents.sentOn(DASHBOARD.UPDATE_NOTICE), held, 'subscribed document receives the failure');
    ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_ACK, event, held[0].id);
    assert.deepEqual(a.up.notices(), held, 'old document cannot consume the session failure');
    contents.emit('did-navigate', {}, origin + '/', 200);
    ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_ACK, event, held[0].id);
    assert.equal(contents.sentOn(DASHBOARD.UPDATE_NOTICE).length, 1);
    ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_READY, event);
    assert.deepEqual(contents.sentOn(DASHBOARD.UPDATE_NOTICE), [...held, ...held], 'replacement subscription replays it');
    retry = true;
    await a.up.command('restart');
    assert.deepEqual(retryNotices, [], 'retry clears before async work');
    assert.deepEqual(a.up.notices(), [], 'pre-drain retry failure does not resurrect old post-drain failure');
    contents.emit('did-navigate', {}, origin + '/', 200);
    ipcMain.deliver(DASHBOARD.UPDATE_NOTICE_READY, event);
    assert.equal(contents.sentOn(DASHBOARD.UPDATE_NOTICE).length, 2, 'no replay after retry');
    a.assertOpen();
  }
});
