'use strict';
// RuntimeManager end to end over the real NativeLifecycle: real package
// validation, staging and LKG files, with a fake dashboard world (endpoint
// files, fetch, daemon-start and runtime-fetch children) and fake clocks.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { EventEmitter } = require('node:events');
const { fixture } = require('../scripts/daemon-fixture.cjs');
const identity = require('../electron/identity.cjs');
const { RuntimeManager, QUARANTINE_CAP, notice: runtimeManagerNotice, POST_FLOOR_RETAIN_MESSAGE } = require('../electron/runtime-manager.cjs');
const { WATCH_MS, WATCH_SIGNAL_DEBOUNCE_MS, WATCH_SIGNAL_COOLDOWN_MS, RELOAD_PASSIVE_POLL_MS,
  RELOAD_PASSIVE_BACKOFF_AFTER_MS } = require('../electron/runtime-manager-helpers.cjs');
const { LOCAL_CHANNELS, CONNECT_PAGE, installLocalPages } = require('../electron/local-pages.cjs');
const lkg = require('../electron/lkg.cjs');
const { freezePlan, validatePlan } = require('../electron/remote-lock-rescue.cjs');
const { PLATFORM, BINARY, World, autoClock, manualClock, stageRuntime, json } = require('./runtime-harness.cjs');
const ep = require('../electron/daemon-endpoint.cjs');
const { FakeIpcMain, FakeWebContents, FakeWindow } = require('./e1-fakes.cjs');

function setup(t, options = {}) {
  const fx = fixture(t, PLATFORM);
  const world = new World(t);
  const clock = options.clock || autoClock();
  const paths = identity.paths(fx.userData);
  const env = { HOME: world.home, WS_CACHE_HOME: world.cache, PATH: '/usr/bin', ...(options.env || {}) };
  const logs = [], cookies = [], states = [], events = [];
  // Synthetic process/helper seams: every OS answer comes from the fake
  // world only. The production daemon-recover spawn and the production
  // cutover-process tools (ps/lsof/PowerShell probes) are never reached.
  const recoverState = { handler: null, calls: [] };
  const syntheticCutoverTools = {
    ownPid: 999999,
    async probe(pid) {
      return world.daemon && world.daemon.pid === pid
        ? { pid, startToken: 'boot-1', imagePath: '/cache/stage/ws-mcp', imageHash: 'c'.repeat(64) } : null;
    },
    async listenerPid(port) {
      return world.daemon && world.daemon.port === port ? world.daemon.pid : null;
    },
    async exitStatus(snap) {
      return { gone: !world.daemon || (snap && world.daemon.pid !== snap.pid) };
    },
    async terminate() { world.stop(); return { ok: true }; },
  };
  const defaultRecover = async (action, opts = {}) => {
    if (recoverState.handler) return recoverState.handler(action, opts);
    if (action === 'inspect') {
      let floorText = null;
      try { floorText = fs.readFileSync(path.join(world.dashboard, 'daemon-minor-floor'), 'utf8').trim(); } catch {}
      if (floorText !== null && !/^\d+\.\d+$/.test(floorText)) {
        return { ok: false, crossing: false, sub_reason: 'floor_unknown' };
      }
      if (!floorText) return { ok: true, crossing: true };
      const candText = (opts.candidate && (opts.candidate.versionText ||
        (Array.isArray(opts.candidate.version) ? opts.candidate.version.join('.') : ''))) || '';
      const cand = candText.split('.').map(Number);
      const fl = floorText.split('.').map(Number);
      const crossing = cand.length >= 2 && (cand[0] > fl[0] || (cand[0] === fl[0] && cand[1] > fl[1]));
      return crossing ? { ok: true, crossing: true, floor: floorText }
        : { ok: true, crossing: false, floor: floorText, sub_reason: 'not_crossing' };
    }
    if (action === 'cutover') {
      // Model the Go helper contract: it re-proves the crossing under
      // the lock, so a committed floor at/above the candidate or an
      // unreadable floor refuses without stopping anything.
      let floorText = null;
      try { floorText = fs.readFileSync(path.join(world.dashboard, 'daemon-minor-floor'), 'utf8').trim(); } catch {}
      if (floorText !== null && !/^\d+\.\d+$/.test(floorText)) {
        return { ok: false, crossing: false, sub_reason: 'floor_unknown' };
      }
      if (floorText) {
        const candText = (opts.candidate && (opts.candidate.versionText ||
          (Array.isArray(opts.candidate.version) ? opts.candidate.version.join('.') : ''))) || '';
        const cand = candText.split('.').map(Number);
        const fl = floorText.split('.').map(Number);
        if (cand.length >= 2 && (fl[0] > cand[0] || (fl[0] === cand[0] && fl[1] >= cand[1]))) {
          return { ok: false, crossing: false, sub_reason: 'below_floor', floor: floorText };
        }
      }
      world.stop(); return { ok: true, crossing: true };
    }
    if (action === 'full-quit') return { ok: true, crossing: false };
    return { ok: false, crossing: false, sub_reason: 'helper_failed' };
  };
  const daemonRecover = async (action, opts) => {
    recoverState.calls.push({ action, candidate: opts && opts.candidate ? (opts.candidate.versionText || null) : null });
    return defaultRecover(action, opts || {});
  };
  // A fresh manager over the same synthetic world/paths/seams models a
  // relaunched Electron shell (first launch after a reboot): no pin, no
  // pending update and no watch carried over from the previous instance.
  // Every manager still receives only the injected synthetic seams above
  // (World spawn/fetch, daemonRecover, synthetic cutover process tools).
  const makeManager = (extra = {}) => {
    const manager = new RuntimeManager({
      paths, resourcesDir: fx.appRoot, apiVersion: 1, shellVersion: '0.55.0', platform: PLATFORM, arch: 'arm64', env,
      fetch: world.fetch, spawn: world.spawn, now: clock.now, timers: clock.timers, random: () => 0.5,
      log: message => logs.push(message),
      daemonRecover, cutoverProcessTools: syntheticCutoverTools,
      watchDir: () => ({ close() {} }), // no real file events under a fake clock
      setCookie: async cookie => { cookies.push(cookie); return true; }, ...(options.manager || {}), ...extra,
    });
    manager.on('runtime-update', state => states.push(state));
    manager.on('connected', pin => events.push(['connected', pin.version, pin.source]));
    manager.on('lost', reason => events.push(['lost', reason]));
    return manager;
  };
  const manager = makeManager();
  const stage = (version, opts) => stageRuntime(paths.runtimeUpdates, fx.bundled.root, version, opts);
  // `ws-mcp runtime fetch` answers with the staged runtime (or a status).
  const offer = (runtime, status = 'installed') => {
    world.onFetch = () => ({ code: 0, stdout: `${JSON.stringify({ status, channel: 'stable', version: runtime && runtime.version,
      dir: runtime && runtime.dir, archive_sha256: runtime && runtime.archive, min_shell_api: 1, mcp_protocol: '2025-03-26', error: null })}\n` });
  };
  return { fx, world, clock, paths, env, manager, makeManager, logs, cookies, states, events, stage, offer, recoverState, syntheticCutoverTools, daemonRecover };
}

const quarantined = paths => JSON.parse(fs.readFileSync(paths.quarantine, 'utf8'));

test('a first connect stages and starts the bundled daemon and records it as LKG', async (t) => {
  const { manager, world, cookies, events, paths } = setup(t);
  const result = await manager.connect();
  assert.equal(result.version, '0.50.1-dev');
  assert.equal(result.source, 'bundled');
  assert.equal(result.url, `http://127.0.0.1:${world.daemon.port}/`);
  assert.equal(result.origin, `http://127.0.0.1:${world.daemon.port}`);
  assert.equal(result.refusal, null);
  assert.equal(result.notice, null);
  assert.equal(result.cookieSet, true);
  assert.deepEqual(cookies, [{ url: result.url, name: 'ws_session', value: `cookie-${world.daemon.pid}`, maxAge: 3600 }]);
  assert.deepEqual(manager.pinned(), { url: result.url, origin: result.origin, version: '0.50.1-dev', source: 'bundled' });
  assert.deepEqual(events, [['connected', '0.50.1-dev', 'bundled']]);
  assert.equal(world.starts.length, 1);
  assert.equal(world.starts[0].input, 'null');
  const recorded = lkg.load(paths.daemonStages);
  assert.equal(recorded.length, 1);
  assert.equal(recorded[0].version, '0.50.1-dev');
  assert.equal(result.attempted, true);
  assert.equal(result.launched, recorded[0].stage);
  const attached = await manager.connect();
  assert.equal(attached.attempted, false, 'a later attach does not inherit the prior launch');
  assert.equal(attached.launched, null);
  assert.ok(fs.existsSync(path.join(paths.daemonStages, recorded[0].stage)));
});

test('a staged runtime newer than the bundled one is selected at startup; a tie stays bundled', async (t) => {
  const tie = setup(t);
  tie.stage('0.50.1-dev');
  assert.equal((await tie.manager.connect()).source, 'bundled');

  // SemVer: the release outranks the bundled 0.50.1-dev prerelease.
  const release = setup(t);
  release.stage('0.50.1');
  assert.equal((await release.manager.connect()).version, '0.50.1');

  const newer = setup(t);
  newer.stage('0.51.0');
  const result = await newer.manager.connect();
  assert.equal(result.version, '0.51.0');
  assert.equal(result.source, 'staged');
});

test('connect attaches to a newer running daemon; replace refuses it (newer-running)', async (t) => {
  const { manager, world } = setup(t);
  world.run({ version: '0.52.0' });
  const attached = await manager.connect('connect');
  assert.equal(attached.version, '0.52.0');
  assert.equal(attached.refusal, null);
  assert.equal(attached.attempted, false);
  assert.equal(attached.launched, null);
  assert.equal(world.starts.length, 0);
  const refused = await manager.connect('replace');
  assert.equal(refused.refusalCode, 'newer-running');
  assert.equal(refused.attempted, false);
  assert.equal(refused.launched, null);
  assert.equal(refused.keepDocument, true, 'the open document of the same daemon is kept');
  assert.equal(refused.notice.kind, 'refusal');
  assert.equal(manager.pinned().version, '0.52.0');
});

test('notice() localizes known refusals in en and ko without mutating the result', () => {
  const raw = 'Could not prepare the replacement daemon. Retry later.';
  const enPlain = 'Could not prepare the replacement background service. Retry later.';
  const koPlain = '교체할 백그라운드 서비스를 준비하지 못했습니다. 나중에 다시 시도하세요.';
  const refused = Object.freeze({ refusal: raw, refusalCode: 'staging-failed', fallback: null });
  assert.deepEqual(runtimeManagerNotice(refused, 'en'),
    { kind: 'refusal', version: null, title: `Werkschaft — ${enPlain}`, text: enPlain });
  assert.deepEqual(runtimeManagerNotice(refused, 'ko'),
    { kind: 'refusal', version: null, title: `Werkschaft — ${koPlain}`, text: koPlain });
  assert.deepEqual(runtimeManagerNotice(refused),
    { kind: 'refusal', version: null, title: `Werkschaft — ${enPlain}`, text: enPlain });
  assert.equal(refused.refusal, raw, 'structured refusal payload is never mutated');
  assert.equal(refused.refusalCode, 'staging-failed');
  // Already-localized plain copy is idempotent at this sink too.
  assert.equal(runtimeManagerNotice({ refusal: koPlain, refusalCode: 'staging-failed' }, 'ko').text, koPlain);
  assert.equal(runtimeManagerNotice({ refusal: enPlain, refusalCode: 'staging-failed' }, 'en').text, enPlain);
  // Unknown future refusal text passes through in both locales.
  assert.equal(runtimeManagerNotice({ refusal: 'Busy in 2030', refusalCode: 'refused' }, 'ko').text, 'Busy in 2030');
  assert.equal(runtimeManagerNotice({ refusal: 'Busy in 2030', refusalCode: 'refused' }, 'ko').title, 'Werkschaft — Busy in 2030');
  assert.equal(runtimeManagerNotice({ refusal: 'Busy in 2030', refusalCode: 'refused' }, 'en').text, 'Busy in 2030');
  // The post-floor forward-retry refusal reuses the plain postFloor copy.
  const forwardRaw = 'The daemon did not finish starting, and the daemon-minor floor has already advanced, so no older version can be started instead. Retry to finish starting the staged update.';
  assert.equal(runtimeManagerNotice({ refusal: forwardRaw, refusalCode: 'below-floor-forward' }, 'en').text,
    'The update did not finish starting after the data format moved forward, so rolling back to an older version is not safe. The staged update was kept. Retry the upgrade to finish it forward.');
  assert.equal(POST_FLOOR_RETAIN_MESSAGE,
    'The update did not finish starting after the data format moved forward, so rolling back to an older version is not safe. The staged update was kept. Retry the upgrade to finish it forward.');
});

test('connect replaces an older running daemon, handing over its identity', async (t) => {
  const { manager, world } = setup(t);
  const old = world.run({ version: '0.49.0' });
  const result = await manager.connect();
  assert.equal(result.version, '0.50.1-dev');
  const identityLine = JSON.parse(world.starts[0].input);
  assert.deepEqual(Object.keys(identityLine), ['pid', 'port', 'started_at', 'token_sha256', 'version']);
  assert.equal(identityLine.pid, old.pid);
});

test('a failed start throws a code and redacted diagnostics', async (t) => {
  const { manager, world } = setup(t);
  world.onStart = () => ({ code: 3, stderr: `failed under ${world.home}/x token=${'ab'.repeat(32)}\n` });
  await assert.rejects(manager.connect(), (error) => {
    assert.equal(error.code, 'launch-failed');
    assert.equal(error.payload.exitCode, 3);
    assert.equal(error.payload.lkg, 'none');
    assert.equal(error.diagnostics.includes(world.home), false);
    assert.match(error.diagnostics, /failed under ~\/x token=\[REDACTED\]/);
    assert.deepEqual(JSON.parse(error.diagnostics), error.payload);
    return true;
  });
  assert.equal(manager.pinned(), null);
  assert.equal(manager.failure().reason, 'Could not start the dashboard daemon. Retry to reconnect.');
});

for (const intent of ['connect', 'replace']) {
  test(`Go daemon ${intent} succeeds with an empty PATH and no Python override`, async t => {
    const s = setup(t, { env: { PATH: '' } });
    assert.equal(Object.hasOwn(s.env, 'WS_MCP_HOLDER_PYTHON'), false);
    const old = intent === 'replace' ? s.world.run({ version: '0.49.0' }) : null;
    const spawns = [];
    s.manager.spawn = (binary, args, options) => {
      spawns.push({ binary, args });
      assert.equal(path.basename(binary), BINARY, 'only the staged Go binary may spawn');
      assert.equal(args[0], 'daemon-start');
      assert.equal(options.env.PATH, '');
      assert.equal(Object.hasOwn(options.env, 'WS_MCP_HOLDER_PYTHON'), false);
      return s.world.spawn(binary, args, options);
    };
    const result = await s.manager.connect(intent);
    assert.equal(result.version, '0.50.1-dev');
    assert.equal(result.refusal, null);
    assert.equal(s.manager.pinned().version, result.version);
    assert.equal(spawns.length, 1, 'no interpreter probe or other helper spawn');
    assert.equal(s.world.starts[0].args.includes('--replace'), intent === 'replace');
    const predecessor = JSON.parse(s.world.starts[0].input);
    if (old) assert.equal(predecessor.pid, old.pid);
    else assert.equal(predecessor, null);
    assert.equal(s.cookies.length, 1, 'the daemon still authenticates the dashboard');
  });
}

test('an unusable package carries its code', async (t) => {
  const broken = setup(t);
  fs.writeFileSync(path.join(broken.fx.bundled.root, 'rsrc', 'hello', 'hello.md'), 'tampered');
  await assert.rejects(broken.manager.connect(), error => error.code === 'no-package' && error.payload.variant === 'HashMismatch');
});

test('a failed bundled start falls back to the LKG stage and clears stale startup progress', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  s.world.stop();

  // Simulate a cold start (unpinned CONNECT_VIEW) with the LKG stage already
  // recorded from the prior run.
  const manager = new RuntimeManager({ ...devOptions(s), env: s.env });
  const ipcMain = new FakeIpcMain();
  const contents = new FakeWebContents(pathToFileURL(CONNECT_PAGE).href);
  const window = new FakeWindow(contents);
  const localPages = installLocalPages({ ipcMain, getMainWindow: () => window, runtime: manager });
  t.after(() => localPages.dispose());

  let lkgStarted, releaseLkg;
  const lkgEntered = new Promise(resolve => { lkgStarted = resolve; });
  const lkgGate = new Promise(resolve => { releaseLkg = resolve; });
  t.after(() => releaseLkg());

  // The bundled package emits metadata progress before failing; the recorded
  // LKG stage is silent (emits no progress lines) and stays open until released.
  let first = true;
  s.world.onStart = async (ctx) => {
    if (first) {
      first = false;
      if (ctx.env.WS_DASHBOARD_EXPECTED_HASH) {
        ctx.child.stdout.write(`WS_EXECUTABLE_IDENTITY ${ctx.env.WS_DASHBOARD_EXPECTED_HASH}\n`);
      }
      ctx.child.stdout.write(JSON.stringify({ startup_progress: { stage: 'metadata', seq: 2, total: 7 } }) + '\n');
      return { code: 1, stderr: 'bundled broke' };
    }
    lkgStarted();
    await lkgGate;
    return s.world.startPackage(ctx);
  };

  const pending = manager.connect();
  await lkgEntered;

  // During the silent LKG fallback attempt, stale metadata from the failed
  // bundled candidate must already be cleared and must not replay on reload.
  assert.equal(manager.startupProgress(), null);
  assert.equal(localPages.startupProgress(), null);
  assert.deepEqual(contents.sentOn(LOCAL_CHANNELS.STARTUP_PROGRESS), [
    { stage: 'metadata', seq: 2, total: 7, locale: 'en' },
    null,
  ]);
  contents.emit('did-finish-load');
  assert.deepEqual(contents.sentOn(LOCAL_CHANNELS.STARTUP_PROGRESS), [
    { stage: 'metadata', seq: 2, total: 7, locale: 'en' },
    null,
  ], 'connect-view reload during silent LKG fallback must not replay failed candidate progress');

  releaseLkg();
  const result = await pending;
  assert.equal(result.source, 'lkg');
  assert.equal(result.fallback.lkg, 'running');
  assert.equal(result.notice.kind, 'fallback');
  assert.match(result.notice.title, /Safe Fallback v0\.50\.1-dev/);
  assert.equal(manager.startupProgress(), null);
  assert.equal(localPages.startupProgress(), null);
});

test('a started bundled candidate that fails settle clears stale progress when entering silent LKG fallback', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  s.world.stop();

  const manager = new RuntimeManager({ ...devOptions(s), env: s.env });
  const ipcMain = new FakeIpcMain();
  const contents = new FakeWebContents(pathToFileURL(CONNECT_PAGE).href);
  const window = new FakeWindow(contents);
  const localPages = installLocalPages({ ipcMain, getMainWindow: () => window, runtime: manager });
  t.after(() => localPages.dispose());

  let lkgStarted, releaseLkg;
  const lkgEntered = new Promise(resolve => { lkgStarted = resolve; });
  const lkgGate = new Promise(resolve => { releaseLkg = resolve; });
  t.after(() => releaseLkg());

  let first = true;
  s.world.onStart = async (ctx) => {
    if (first) {
      first = false;
      if (ctx.env.WS_DASHBOARD_EXPECTED_HASH) {
        ctx.child.stdout.write(`WS_EXECUTABLE_IDENTITY ${ctx.env.WS_DASHBOARD_EXPECTED_HASH}\n`);
      }
      ctx.child.stdout.write(JSON.stringify({ startup_progress: { stage: 'server', seq: 5, total: 7 } }) + '\n');
      // Report started outcome without bringing up an answering /health daemon so settle() fails into fallBack -> launchKept.
      ctx.child.stdout.write(JSON.stringify({ outcome: 'started', pid: 9999, port: 49999, version: '0.50.1-dev' }) + '\n');
      return { code: 0 };
    }
    lkgStarted();
    await lkgGate;
    return s.world.startPackage(ctx);
  };

  const pending = manager.connect();
  await lkgEntered;

  assert.equal(manager.startupProgress(), null);
  assert.equal(localPages.startupProgress(), null);
  assert.deepEqual(contents.sentOn(LOCAL_CHANNELS.STARTUP_PROGRESS), [
    { stage: 'server', seq: 5, total: 7, locale: 'en' },
    null,
  ]);
  contents.emit('did-finish-load');
  assert.deepEqual(contents.sentOn(LOCAL_CHANNELS.STARTUP_PROGRESS), [
    { stage: 'server', seq: 5, total: 7, locale: 'en' },
    null,
  ]);

  releaseLkg();
  const result = await pending;
  assert.equal(result.source, 'lkg');
  assert.equal(result.fallback.lkg, 'running');
  assert.equal(manager.startupProgress(), null);
  assert.equal(localPages.startupProgress(), null);
});

test('auto-fetch: 10 min after start, then 6 h +-10%; a newer runtime becomes pending', async (t) => {
  const timers = [];
  const clock = autoClock();
  // Only the scheduler's own timers (10 min, ~6 h) are held back for the test.
  const manual = { setTimeout: (fn, ms) => { if (ms === 10 * 60 * 1000 || ms >= 60 * 60 * 1000) { timers.push({ fn, ms }); return timers.length; } return clock.timers.setTimeout(fn, ms); },
    clearTimeout: id => { if (typeof id === 'number' && id <= timers.length && timers[id - 1]) timers[id - 1].cleared = true; clock.timers.clearTimeout(id); } };
  const s = setup(t, { clock: { now: clock.now, timers: manual } });
  await s.manager.connect();
  const runtime = s.stage('0.51.2');
  s.offer(runtime);
  assert.equal(s.manager.startAutoFetch(), true);
  assert.equal(timers[0].ms, 10 * 60 * 1000);
  timers[0].fn();
  // The tick is fire-and-forget: let the event loop run until it re-arms.
  for (let turn = 0; turn < 2000 && timers.length < 2; turn++) await new Promise(resolve => setImmediate(resolve));
  assert.equal(s.world.fetches.length, 1);
  const args = s.world.fetches[0].args;
  assert.deepEqual(args, ['runtime', 'fetch', '--json', '--channel', 'stable', '--into', s.paths.runtimeUpdates, '--shell-api', '1',
    '--current-version', '0.50.1-dev', '--mcp-protocol', '2025-03-26']);
  assert.equal(path.basename(s.world.fetches[0].binary), path.basename(s.fx.bundled.binary));
  assert.ok(s.world.fetches[0].binary.startsWith(fs.realpathSync.native(s.paths.daemonStages) + path.sep), 'the fetch runs the selected stage');
  assert.equal(timers[1].ms, 6 * 60 * 60 * 1000);
  assert.deepEqual(s.manager.runtimeUpdateState(), { pending: { version: '0.51.2', current: '0.50.1-dev', channel: 'stable', minorChange: true }, applying: false, error: null });
  assert.equal(s.states.length, 1);
  assert.equal(s.world.starts.length, 1, 'a fetch never restarts the daemon');
  s.manager.stopAutoFetch();
  assert.equal(timers[1].cleared, true);
});

test('checkForUpdate: up-to-date, older and patch-only offers', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  s.offer(null, 'up-to-date');
  assert.equal((await s.manager.checkForUpdate()).status, 'up-to-date');
  assert.equal(s.manager.runtimeUpdateState().pending, null);
  s.offer(s.stage('0.50.0'), 'present');
  await s.manager.checkForUpdate();
  assert.equal(s.manager.runtimeUpdateState().pending, null);
  s.offer(s.stage('0.50.4'), 'present');
  await s.manager.checkForUpdate();
  assert.equal(s.manager.runtimeUpdateState().pending.minorChange, false);
  s.manager.dismissPending();
  assert.equal(s.manager.runtimeUpdateState().pending, null);
  assert.equal(s.states.length, 2);
});

// A manager connected to a staged runtime of `version`.
async function runningAt(t, version) {
  const s = setup(t);
  s.stage(version);
  assert.equal((await s.manager.connect()).version, version);
  return s;
}

test('runtime update offers follow SemVer precedence within one core', async (t) => {
  const s = await runningAt(t, '0.55.1-canary.1');
  s.offer(s.stage('0.55.1-canary.2'), 'present');
  await s.manager.checkForUpdate();
  assert.deepEqual(s.manager.runtimeUpdateState().pending,
    { version: '0.55.1-canary.2', current: '0.55.1-canary.1', channel: 'stable', minorChange: false });
  // The apply verifies the exact prerelease, not just the core.
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  assert.equal(s.manager.pinned().version, '0.55.1-canary.2');
  s.offer(s.stage('0.55.1-canary.10'), 'present');
  await s.manager.checkForUpdate();
  assert.equal(s.manager.runtimeUpdateState().pending.version, '0.55.1-canary.10');

  const canary = await runningAt(t, '0.55.1-canary.3');
  canary.offer(canary.stage('0.55.1'), 'present');
  await canary.manager.checkForUpdate();
  assert.equal(canary.manager.runtimeUpdateState().pending.version, '0.55.1');

  const stable = await runningAt(t, '0.55.1');
  stable.offer(stable.stage('0.55.1-canary.4'), 'present');
  await stable.manager.checkForUpdate();
  assert.equal(stable.manager.runtimeUpdateState().pending, null);
});

test('an apply whose daemon still reports the old prerelease is quarantined', async (t) => {
  const s = await runningAt(t, '0.55.1-canary.1');
  const runtime = s.stage('0.55.1-canary.2');
  s.offer(runtime, 'present');
  await s.manager.checkForUpdate();
  // The faulty runtime reports the old version on every launch, including
  // the bounded retry whose intent is now a normal connection.
  s.world.onStart = ctx => s.world.startPackage(ctx, { healthVersion: '0.55.1-canary.1' });
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /reports version 0\.55\.1-canary\.1/);
  assert.equal(quarantined(s.paths).entries[0].dir, runtime.name);
  assert.equal(s.world.starts.at(-1).args.includes('--replace'), false);
});

test('canary channel and the development override', async (t) => {
  const canary = setup(t, { manager: { channel: 'canary' } });
  await canary.manager.connect();
  canary.offer(null, 'up-to-date');
  await canary.manager.checkForUpdate();
  assert.equal(canary.world.fetches[0].args[4], 'canary');
  const dev = setup(t);
  const devManager = new RuntimeManager({ ...devOptions(dev), env: { ...dev.env, WERKSCHAFT_DAEMON_ROOT: dev.fx.dev.root } });
  assert.equal(devManager.startAutoFetch(), false);
  const result = await devManager.connect();
  assert.equal(result.source, 'development');
  assert.equal(await devManager.checkForUpdate(), null);
});

function devOptions(s) {
  return { paths: s.paths, resourcesDir: s.fx.appRoot, apiVersion: 1, platform: PLATFORM, fetch: s.world.fetch, spawn: s.world.spawn,
    now: s.clock.now, timers: s.clock.timers,
    daemonRecover: s.daemonRecover, cutoverProcessTools: s.syntheticCutoverTools };
}

test('applyPending: replace onto the pending runtime and verify /health', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  const runtime = s.stage('0.51.0');
  s.offer(runtime);
  await s.manager.checkForUpdate();
  const answer = await s.manager.applyPending();
  assert.deepEqual(answer, { ok: true });
  assert.equal(s.manager.pinned().version, '0.51.0');
  assert.equal(s.manager.pinned().source, 'staged');
  assert.ok(s.world.starts[1].args.includes('--replace'));
  assert.deepEqual(s.manager.runtimeUpdateState(), { pending: null, applying: false, error: null });
  assert.deepEqual(s.states.map(state => state.applying), [false, true, false]);
  assert.equal(fs.existsSync(s.paths.quarantine), false);
  assert.deepEqual(lkg.load(s.paths.daemonStages).map(e => e.version), ['0.51.0', '0.50.1-dev']);
});

test('applyPending failure: quarantine, keep the incumbent, report the error', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  const runtime = s.stage('0.51.0');
  s.offer(runtime);
  await s.manager.checkForUpdate();
  s.world.onStart = () => ({ code: 1, stderr: 'the update crashed' });
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /No healthy replacement/);
  const file = quarantined(s.paths);
  assert.equal(file.schema_version, 1);
  assert.deepEqual(file.entries.map(e => [e.dir, e.version]), [[runtime.name, '0.51.0']]);
  assert.match(file.entries[0].at, /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/);
  assert.equal(s.manager.pinned().version, '0.50.1-dev');
  const state = s.manager.runtimeUpdateState();
  assert.equal(state.pending, null);
  assert.equal(state.applying, false);
  assert.match(state.error, /No healthy replacement/);
  // The quarantined runtime is never selected again.
  s.world.stop();
  s.world.onStart = ctx => s.world.startPackage(ctx);
  assert.equal((await s.manager.connect()).version, '0.50.1-dev');
});

test('applyPending post-floor failure with no eligible LKG retains the candidate for a forward retry', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  const runtime = s.stage('0.56.0');
  s.offer(runtime);
  await s.manager.checkForUpdate();
  // The attempt commits the 0.56 floor, then fails generically.
  s.world.onStart = () => {
    fs.writeFileSync(path.join(s.world.dashboard, 'daemon-minor-floor'), '0.56\n');
    return { code: 1, stderr: 'post-floor crash' };
  };
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /data format moved forward/);
  assert.match(answer.error, /Retry the upgrade to finish it forward/);
  assert.equal(fs.existsSync(s.paths.quarantine), false, 'the committed candidate is not quarantined');
  assert.equal(fs.existsSync(runtime.dir), true, 'the staged candidate dir is retained');
  assert.equal(s.manager.runtimeUpdateState().pending.version, '0.56.0', 'the update stays pending for retry');
  assert.equal(s.manager.pinned().version, '0.50.1-dev', 'the incumbent connection is untouched');
});

test('applyPending post-floor failure with an eligible same-minor LKG quarantines and rolls back', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  const runtime560 = s.stage('0.56.0');
  s.offer(runtime560);
  await s.manager.checkForUpdate();
  s.world.onStart = ctx => {
    fs.writeFileSync(path.join(s.world.dashboard, 'daemon-minor-floor'), '0.56\n');
    return s.world.startPackage(ctx);
  };
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  assert.equal(s.manager.pinned().version, '0.56.0');
  const runtime561 = s.stage('0.56.1');
  s.offer(runtime561);
  await s.manager.checkForUpdate();
  s.world.onStart = () => ({ code: 1, stderr: 'update crashed' });
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.deepEqual(quarantined(s.paths).entries.map(e => [e.dir, e.version]), [[runtime561.name, '0.56.1']], 'ordinary quarantine is preserved');
  assert.equal(s.manager.pinned().version, '0.56.0', 'rolled back to the eligible same-minor LKG');
  assert.equal(s.manager.runtimeUpdateState().pending, null);
});

test('applyPending health mismatch: an unanswering replacement rolls back to LKG', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  const runtime = s.stage('0.51.0');
  s.offer(runtime);
  await s.manager.checkForUpdate();
  // The new runtime starts something that is not the dashboard service.
  s.world.onStart = ctx => s.world.startPackage(ctx, { service: 'impostor' });
  let calls = 0;
  const original = s.world.onStart;
  s.world.onStart = (ctx) => (++calls === 1 ? original(ctx) : s.world.startPackage(ctx));
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /No healthy daemon was found after replacement/);
  assert.equal(quarantined(s.paths).entries[0].dir, runtime.name);
  assert.equal(s.manager.pinned().version, '0.50.1-dev');
  assert.equal(s.manager.pinned().source, 'lkg');
  const lastStart = s.world.starts[s.world.starts.length - 1];
  assert.ok(lastStart.env.WS_MCP_RUNTIME_DIR.startsWith(fs.realpathSync.native(s.paths.daemonStages) + path.sep));
});

test('applyPending quarantines and rolls back a launch lost during the final identity check', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  const runtime = s.stage('0.51.0');
  s.offer(runtime);
  await s.manager.checkForUpdate();
  let interrupted = false;
  s.manager.fetch = async (url, options) => {
    const response = await s.world.fetch(url, options);
    // Cookie refresh follows settle but precedes _finish's identity recheck.
    if (!interrupted && new URL(url).pathname === '/auth/cookie' && s.world.daemon.version === runtime.version) {
      interrupted = true;
      s.world.stop();
    }
    return response;
  };
  const starts = s.world.starts.length;
  const answer = await s.manager.applyPending();
  assert.equal(interrupted, true);
  assert.deepEqual(answer, { ok: false, error: 'Dashboard changed during connection' });
  assert.equal(quarantined(s.paths).entries[0].dir, runtime.name);
  assert.equal(s.manager.runtimeUpdateState().pending, null);
  assert.equal(s.manager.runtimeUpdateState().applying, false);
  assert.equal(s.manager.runtimeUpdateState().error, answer.error);
  assert.equal(s.world.starts.length, starts + 2, 'replacement and rollback both launch');
  assert.equal(s.manager.pinned().version, '0.50.1-dev');
  assert.equal(s.manager.pinned().source, 'lkg');
});

test('an attach lost during the final identity check carries no launch provenance', async (t) => {
  const s = setup(t);
  s.world.run({ version: '0.52.0' });
  s.manager.fetch = async (url, options) => {
    const response = await s.world.fetch(url, options);
    if (new URL(url).pathname === '/auth/cookie') s.world.stop();
    return response;
  };
  await assert.rejects(s.manager.connect(), error => {
    assert.equal(error.code, 'changed');
    assert.equal(error.message, 'Dashboard changed during connection');
    assert.equal(error.attempted, false);
    assert.equal(error.launched, null);
    return true;
  });
  assert.equal(s.world.starts.length, 0);
});

test('applyPending version mismatch in /health is quarantined', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  const runtime = s.stage('0.51.0');
  s.offer(runtime);
  await s.manager.checkForUpdate();
  s.world.onStart = ctx => s.world.startPackage(ctx, { version: '0.51.7' });
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /reports version 0\.51\.7/);
  assert.equal(quarantined(s.paths).entries[0].dir, runtime.name);
});

test('a refusal before staging keeps the update pending and quarantines nothing', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  s.offer(s.stage('0.51.0'));
  await s.manager.checkForUpdate();
  s.world.run({ version: '0.53.0' }); // another client moved the daemon ahead
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /newer than this app/);
  assert.equal(fs.existsSync(s.paths.quarantine), false);
  assert.equal(s.manager.runtimeUpdateState().pending.version, '0.51.0');
});

test('two consecutive quarantines stop auto-fetch until the shell restarts', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  assert.equal(QUARANTINE_CAP, 2);
  s.world.onStart = (ctx) => (ctx.args.includes('--replace') ? { code: 1 } : s.world.startPackage(ctx));
  for (const version of ['0.51.0', '0.51.1']) {
    s.offer(s.stage(version));
    await s.manager.checkForUpdate();
    assert.equal(s.manager.runtimeUpdateState().pending.version, version);
    assert.equal((await s.manager.applyPending()).ok, false);
  }
  assert.equal(quarantined(s.paths).entries.length, 2);
  assert.equal(s.manager.startAutoFetch(), false);
  s.offer(s.stage('0.51.5'));
  assert.equal(await s.manager.checkForUpdate(), null);
  assert.ok(s.logs.some(line => /paused until Werkschaft restarts/.test(line)));
  // A new shell (a new manager) reads the quarantine but starts fetching again.
  const again = new RuntimeManager({ ...devOptions(s), env: s.env });
  assert.equal(again.startAutoFetch(), true);
  again.stopAutoFetch();
  assert.equal(again.quarantine().length, 2);
});

test('a successful apply resets the quarantine streak', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  s.world.onStart = (ctx) => (ctx.env.WS_MCP_RUNTIME_DIR && /0\.51\.0/.test(fs.readFileSync(path.join(ctx.env.WS_MCP_RUNTIME_DIR, 'runtime.json'), 'utf8'))
    ? { code: 1 } : s.world.startPackage(ctx));
  s.offer(s.stage('0.51.0'));
  await s.manager.checkForUpdate();
  assert.equal((await s.manager.applyPending()).ok, false);
  s.offer(s.stage('0.51.1'));
  await s.manager.checkForUpdate();
  assert.equal((await s.manager.applyPending()).ok, true);
  s.offer(s.stage('0.51.2'));
  await s.manager.checkForUpdate();
  s.world.onStart = () => ({ code: 1 });
  assert.equal((await s.manager.applyPending()).ok, false);
  assert.equal(s.manager.startAutoFetch(), true, 'one failure after a success does not hit the cap');
  s.manager.stopAutoFetch();
});

test('runtime-updates are pruned after a connect, a fetch and an apply, never during a fetch', async (t) => {
  const s = setup(t);
  const bundledBinary = fs.readFileSync(path.join(s.fx.bundled.root, BINARY), 'utf8');
  const lkgSource = s.stage('0.48.0', { binaryText: bundledBinary }); // the bundled (LKG, running) binary
  const old = s.stage('0.49.0'), mid = s.stage('0.49.1'), top = s.stage('0.49.2');
  const partial = path.join(s.paths.runtimeUpdates, '0.47.0-0123456789abcdef.partial');
  fs.mkdirSync(partial);
  const past = (s.clock.now() - 2 * 3600 * 1000) / 1000;
  fs.utimesSync(partial, past, past);
  fs.writeFileSync(path.join(s.paths.runtimeUpdates, '.runtime-fetch.lock'), '');
  fs.writeFileSync(s.paths.quarantine, JSON.stringify({ schema_version: 1, entries: [] }));
  const left = () => fs.readdirSync(s.paths.runtimeUpdates).sort();
  await s.manager.connect();
  await s.manager._pruning;
  assert.deepEqual(left(), ['.runtime-fetch.lock', lkgSource.name, mid.name, top.name, 'quarantine.json'].sort());
  assert.ok(s.logs.includes(`Pruned runtime updates: 0.47.0-0123456789abcdef.partial, ${old.name}`), s.logs.join('\n'));
  const next = s.stage('0.51.0');
  let during;
  s.world.onFetch = () => {
    during = s.manager.pruneRuntimeUpdates();
    return { code: 0, stdout: `${JSON.stringify({ status: 'installed', channel: 'stable', version: next.version, dir: next.dir,
      archive_sha256: next.archive, min_shell_api: 1, mcp_protocol: '2025-03-26', error: null })}\n` };
  };
  await s.manager.checkForUpdate();
  assert.equal(during, null, 'no prune while the fetch child runs');
  await s.manager._pruning;
  assert.deepEqual(left(), ['.runtime-fetch.lock', lkgSource.name, next.name, top.name, 'quarantine.json'].sort());
  assert.equal((await s.manager.applyPending()).ok, true);
  await s.manager._pruning;
  assert.ok(fs.existsSync(next.dir), 'the launched origin stays');
  assert.equal(fs.existsSync(path.join(s.paths.runtimeUpdates, '.runtime-fetch.lock')), true);
});

test('loginLink drops a consumed login parameter and keeps the path', async (t) => {
  const s = setup(t);
  assert.equal(await s.manager.loginLink(), null);
  const pin = await s.manager.connect();
  const link = await s.manager.loginLink(`${pin.origin}/s/host0/?login=old&tab=2#x`);
  const url = new URL(link);
  assert.equal(url.pathname, '/s/host0/');
  assert.equal(url.searchParams.get('tab'), '2');
  assert.deepEqual(url.searchParams.getAll('login'), ['once']);
  const foreign = new URL(await s.manager.loginLink('https://example.com/a'));
  assert.equal(foreign.pathname, '/');
});

test('redeemDrag and runningSessions use the pinned daemon', async (t) => {
  const s = setup(t);
  await assert.rejects(s.manager.redeemDrag('good'), /refused the drag ticket/);
  await s.manager.connect();
  assert.deepEqual(await s.manager.redeemDrag('good'), ['/tmp/dragged.txt']);
  await assert.rejects(s.manager.redeemDrag('bad'), /refused the drag ticket/);
  assert.equal(await s.manager.runningSessions(), 2);
});

test('fullStop: stopped and exited, incomplete, not connected', async (t) => {
  const s = setup(t);
  assert.equal((await s.manager.fullStop()).kind, 'not-connected');
  await s.manager.connect();
  s.world.shutdown = () => ({ status: 409, body: { remaining: ['a'] } });
  const incomplete = await s.manager.fullStop();
  assert.equal(incomplete.kind, 'incomplete');
  assert.match(incomplete.message, /1 session could not be stopped/);
  s.world.shutdown = null;
  const stopped = await s.manager.fullStop();
  assert.deepEqual(stopped, { kind: 'stopped', exited: true, successor: null, message: null });
  assert.equal(s.manager.pinned(), null);
});

test('fullStop: 409 details reach the dialog and the log with the helper summary last, and no secrets anywhere', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  const secrets = ['SECRET_TOKEN', 'SECRET_ADDRESS', 'SECRET_ENDPOINT', 'SECRET_ERROR', 'cancel_token', 'cancel_address'];
  const withSecrets = item => ({ ...item, session: { cancel_token: 'SECRET_TOKEN', cancel_address: 'SECRET_ADDRESS' },
    endpoint: 'SECRET_ENDPOINT', token: 'SECRET_TOKEN' });
  s.world.shutdown = () => ({ status: 409, body: { shutting_down: false, stopped: 3, remaining: [
    withSecrets({ id: 'a'.repeat(64), pid: 9007199254740991, cause: 'no_answer',
      error: "the process under the holder's PID does not match its recorded start time; not killed" }),
    withSecrets({ id: 'holder-b', pid: 102, cause: 'token', error: 'Bearer SECRET_ERROR' }),
    withSecrets({ id: 'holder-c', pid: 103, cause: 'protocol', error: 'the holder still runs after the stop' }),
    withSecrets({ id: 'holder-d', pid: 104, error: 'unknown holder' }),
    withSecrets({ id: 'holder-e', pid: 105, error: 'unknown holder' }),
    withSecrets({ id: 'holder-f', pid: 106, error: 'unknown holder' }),
    withSecrets({ id: 'holder-g', pid: 107, error: 'unknown holder' }),
  ] } });
  s.logs.length = 0;
  const outcome = await s.manager.fullStop();
  assert.equal(outcome.kind, 'incomplete');
  assert.equal(outcome.remaining, 7, 'the original wire count is preserved');
  const lines = outcome.message.split('\n');
  assert.ok(lines[0].startsWith('The full quit is incomplete: 7 sessions could not be stopped'));
  const itemLines = lines.slice(1, 6);
  assert.equal(itemLines.length, 5);
  for (const line of itemLines) assert.ok(Array.from(line).length <= 160, line);
  assert.ok(itemLines[0].endsWith('…'), 'an over-long dialog line carries the truncation marker');
  assert.ok(itemLines[1].includes('error=error_redacted'));
  assert.equal(lines[6], '+2 more — see shell.log');
  for (const secret of secrets) {
    assert.equal(outcome.message.includes(secret), false, `dialog: ${secret}`);
    assert.equal(s.logs.join('\n').includes(secret), false, `log: ${secret}`);
  }
  // Lifecycle order: requested, outcome line, one projected record per
  // item, and the helper summary as the last full-stop log line.
  const requested = s.logs.indexOf('full-stop requested');
  const outcomeLine = s.logs.findIndex(line => line.startsWith('full-stop outcome (kind=incomplete'));
  const records = s.logs.map((line, i) => [line, i]).filter(([line]) => line.startsWith('full-stop remaining '));
  const summary = s.logs.indexOf('full-stop incomplete: 7 remain (total=7 logged=7 omitted=0)');
  assert.ok(requested >= 0 && outcomeLine > requested && records.length === 7 && summary > records.at(-1)[1], s.logs.join('\n'));
  assert.equal(s.logs.at(-1), 'full-stop incomplete: 7 remain (total=7 logged=7 omitted=0)');
  assert.ok(records[0][0].includes('"id":"' + 'a'.repeat(64) + '"'));
  assert.ok(records[1][0].includes('"error":"error_redacted"'));
});

test('fullStop: count-only fallback when every 409 remaining item is unusable', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  s.world.shutdown = () => ({ status: 409, body: { remaining: [
    { session: { cancel_token: 'SECRET_TOKEN', cancel_address: 'SECRET_ADDRESS' } },
    { id: 'https://user:SECRET_PW@host.internal/x' },
  ] } });
  s.logs.length = 0;
  const outcome = await s.manager.fullStop();
  assert.equal(outcome.kind, 'incomplete');
  assert.equal(outcome.remaining, 2);
  assert.equal(outcome.message,
    'The full quit is incomplete: 2 sessions could not be stopped, so the background service keeps running. Werkschaft stays open.');
  assert.ok(s.logs.includes('full-stop incomplete: 2 remain (total=2 logged=0 omitted=2)'));
  assert.equal(s.logs.some(line => line.startsWith('full-stop remaining ')), false);
  assert.equal(s.logs.join('\n').includes('SECRET'), false);
  assert.equal(outcome.message.includes('SECRET'), false);
});

test('fullStop: stopped and unsupported outcomes are logged even though the helper stays silent', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  s.world.shutdown = () => ({ status: 404, body: { error: 'not found' } });
  s.logs.length = 0;
  const unsupported = await s.manager.fullStop();
  assert.equal(unsupported.kind, 'unsupported');
  assert.ok(s.logs.includes('full-stop requested'));
  assert.ok(s.logs.includes('full-stop outcome (kind=unsupported exited=false)'));
  s.world.shutdown = null;
  s.logs.length = 0;
  const stopped = await s.manager.fullStop();
  assert.deepEqual(stopped, { kind: 'stopped', exited: true, successor: null, message: null });
  // The fake world's 202 carries no proxy_sessions (an older daemon).
  assert.ok(s.logs.includes('full-stop outcome (kind=stopped exited=true successorProbe=unknown)'));
});

test('fullStop: the daemon\'s proxy_sessions wire field drives the bounded successor poll end to end', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  s.world.shutdown = () => ({ status: 202, body: { shutting_down: true, remaining: [], proxy_sessions: 1 }, stop: true });
  s.logs.length = 0;
  const begun = s.clock.now();
  const stopped = await s.manager.fullStop();
  assert.deepEqual(stopped, { kind: 'stopped', exited: true, successor: null, message: null });
  assert.ok(s.logs.includes('full-stop outcome (kind=stopped exited=true successorProbe=polled)'));
  assert.ok(s.clock.now() - begun >= 25000, 'no successor: the whole bounded window was observed');
});

test('fullStop: a request-not-sent throw is certain, other failures stay uncertain, and raw error text never surfaces', async (t) => {
  const s = setup(t);
  const pinWith = daemon => { s.manager._pinned = { daemon, url: 'http://127.0.0.1:1/', origin: 'http://127.0.0.1:1', version: '0.55.1', source: 'bundled' }; };
  const throwing = category => ({ async fullStop() {
    const error = new Error('SECRET verification failed for https://user:SECRET_PW@SECRET_ENDPOINT/x');
    if (category) error.failureCategory = category;
    throw error;
  } });
  pinWith(throwing('request-not-sent'));
  s.logs.length = 0;
  const notSent = await s.manager.fullStop();
  assert.equal(notSent.kind, 'error');
  assert.equal(notSent.failureCategory, 'request-not-sent');
  assert.equal(notSent.error, undefined, 'no raw error rides on the outcome');
  assert.equal(notSent.message, 'Nothing was stopped: the background service could not be verified before the stop request was sent.');
  assert.ok(s.logs.includes('full-stop outcome (kind=error exited=false failureCategory=request-not-sent)'));
  assert.ok(s.logs.includes('full-stop unknown (failureCategory=request-not-sent)'));
  assert.equal(s.logs.at(-1), 'full-stop unknown (failureCategory=request-not-sent)', 'helper line remains last');
  assert.equal(JSON.stringify(notSent).includes('SECRET'), false);
  assert.equal(s.logs.join('\n').includes('SECRET'), false);

  for (const category of ['request-failed', 'response-read-failed', 'response-too-large']) {
    pinWith(throwing(category));
    s.logs.length = 0;
    const thrown = await s.manager.fullStop();
    assert.equal(thrown.kind, 'error', category);
    assert.equal(thrown.failureCategory, category);
    assert.ok(thrown.message.includes('could not confirm the full quit'), category);
    assert.ok(s.logs.includes('full-stop unknown (failureCategory=' + category + ')'), category);
    assert.equal(s.logs.join('\n').includes('SECRET'), false, category);
  }

  pinWith(throwing(null));
  s.logs.length = 0;
  const plain = await s.manager.fullStop();
  assert.equal(plain.kind, 'error');
  assert.equal('failureCategory' in plain, false);
  assert.ok(plain.message.includes('could not confirm the full quit'));
  assert.equal(s.logs.join('\n').includes('SECRET'), false);

  // A returned uncertain outcome keeps its category in the log (summary
  // last) while its raw message is replaced by the generic text.
  pinWith({ async fullStop() { return { kind: 'unknown', failureCategory: 'request-failed', message: 'SECRET raw outcome https://SECRET_ENDPOINT/x' }; } });
  s.logs.length = 0;
  const uncertain = await s.manager.fullStop();
  assert.equal(uncertain.kind, 'unknown');
  assert.equal(uncertain.failureCategory, 'request-failed');
  assert.ok(uncertain.message.includes('could not confirm the full quit'));
  assert.equal(JSON.stringify(uncertain).includes('SECRET'), false);
  assert.ok(s.logs.includes('full-stop outcome (kind=unknown exited=false failureCategory=request-failed)'));
  assert.equal(s.logs.at(-1), 'full-stop unknown (failureCategory=request-failed)');
  assert.equal(s.logs.join('\n').includes('SECRET'), false);
});

test('the watch reports a pinned daemon that stopped answering', async (t) => {
  const timers = [];
  const clock = autoClock();
  const wrapped = { setTimeout: (fn, ms) => { if (ms === 8000) { timers.push(fn); return -timers.length; } return clock.timers.setTimeout(fn, ms); },
    clearTimeout: id => clock.timers.clearTimeout(id) };
  const s = setup(t, { clock: { now: clock.now, timers: wrapped } });
  await s.manager.connect();
  s.manager.startWatch();
  await timers[0]();
  assert.equal(s.events.some(e => e[0] === 'lost'), false);
  s.world.stop();
  await timers[1]();
  assert.deepEqual(s.events[s.events.length - 1], ['lost', 'Dashboard stopped responding']);
  assert.equal(s.manager.pinned(), null);
  s.manager.stopWatch();
});

test('recover is bounded to two automatic recoveries per 30 s', async (t) => {
  const s = setup(t);
  await s.manager.connect();
  await s.manager.recover();
  await s.manager.recover();
  await assert.rejects(s.manager.recover(), error => error.code === 'lost');
  s.clock.advance(30 * 1000);
  assert.equal((await s.manager.recover()).version, '0.50.1-dev');
});

test('explicit runtime targets use the selected signed manifest and requested channel', async t => {
  const s = setup(t, { env: { WERKSCHAFT_RUNTIME_CHANNEL: 'canary' } });
  await s.manager.connect();
  const arg = (args, name) => args[args.indexOf(name) + 1];
  for (const [action, version, channel] of [['stable', '0.50.4', 'stable'], ['canary', '0.50.5-canary.1', 'canary']]) {
    const runtime = s.stage(version);
    s.offer(runtime);
    await s.manager.checkForUpdate({ action, version });
    const args = s.world.fetches.at(-1).args;
    assert.equal(arg(args, '--channel'), channel);
    assert.equal(arg(args, '--manifest-url'),
      'https://github.com/kang-sw/werkschaft/releases/download/v' + version + '/ws-mcp-runtime.json');
    assert.equal(arg(args, '--shell-api'), '1');
    assert.equal(arg(args, '--mcp-protocol'), '2025-03-26');
    assert.equal(s.manager.runtimeUpdateState().pending.version, version);
  }
  s.offer(s.stage('0.50.6'));
  const result = await s.manager.checkForUpdate({ action: 'stable', version: '0.50.7' });
  assert.equal(result.status, 'error');
  assert.match(result.error, /differs from the selected release/);
  assert.equal(s.manager.runtimeUpdateState().pending.version, '0.50.5-canary.1');
});

test('equal-shell stable-return targets the stable manifest, exposes apply, and retains newer-incumbent refusal', async t => {
  const s = await runningAt(t, '0.56.0-canary.1');
  const stable = s.stage('0.55.2');
  s.offer(stable);
  await s.manager.checkForUpdate({ action: 'stable-return', version: stable.version });
  const args = s.world.fetches.at(-1).args;
  assert.equal(args.includes('--current-version'), false);
  assert.equal(args[args.indexOf('--manifest-url') + 1],
    'https://github.com/kang-sw/werkschaft/releases/download/v0.55.2/ws-mcp-runtime.json');
  assert.equal(args[args.indexOf('--channel') + 1], 'stable');
  assert.equal(s.manager.runtimeUpdateState().pending.version, '0.55.2');
  const starts = s.world.starts.length;
  const result = await s.manager.applyPending();
  assert.equal(result.ok, false);
  assert.equal(s.world.starts.length, starts, 'the newer daemon is never replaced');
  assert.equal(s.manager.pinned().version, '0.56.0-canary.1');
  assert.equal(s.manager.runtimeUpdateState().pending.version, '0.55.2', 'refused update stays retryable');
  assert.equal(typeof s.manager.runtimeUpdateState().error, 'string');
});

test('an explicit target resurfaces dismissed runtime apply and reports shell API refusal before launch', async t => {
  const s = setup(t);
  await s.manager.connect();
  const target = { action: 'stable', version: '0.55.1' };
  s.offer(s.stage(target.version));
  await s.manager.checkForUpdate(target);
  s.manager.dismissPending();
  assert.equal(s.manager.runtimeUpdateState().pending, null);
  await s.manager.checkForUpdate(target);
  assert.equal(s.manager.runtimeUpdateState().pending.version, target.version);
  const refusing = setup(t);
  await refusing.manager.connect();
  const starts = refusing.world.starts.length;
  const incompatible = refusing.stage(target.version, { minShellApi: 2 });
  refusing.offer(incompatible);
  const result = await refusing.manager.checkForUpdate(target);
  assert.equal(result.status, 'error');
  assert.match(result.error, /min_shell_api/);
  assert.equal(refusing.manager.runtimeUpdateState().pending, null);
  assert.equal(refusing.world.starts.length, starts);
});

test('stable-return with an already stable runtime skips fetch and staging', async t => {
  const s = await runningAt(t, '0.55.1');
  const before = s.world.fetches.length;
  const result = await s.manager.checkForUpdate({ action: 'stable-return', version: '0.55.2' });
  assert.deepEqual(result, { status: 'up-to-date', version: '0.55.1' });
  assert.equal(s.world.fetches.length, before);
  assert.equal(s.manager.runtimeUpdateState().pending, null);
});

test('service results never spawn a fetch subprocess, including errors and rejected answers', async (t) => {
  for (const answer of [{ status: 'up-to-date', version: '0.50.1-dev' }, { status: 'error', error: 'signature rejected' }, new Error('refused')]) {
    const seen = [];
    const s = setup(t, { manager: { serviceFetch: async (daemon, body) => {
      seen.push({ daemon, body });
      if (answer instanceof Error) throw answer;
      return answer;
    } } });
    await s.manager.connect();
    const result = await s.manager.checkForUpdate();
    assert.equal(result.status, answer instanceof Error ? 'error' : answer.status);
    assert.equal(s.world.fetches.length, 0);
    assert.equal(seen.length, 1);
    assert.equal(seen[0].daemon, s.manager._pinned.daemon);
    assert.deepEqual(seen[0].body, { channel: 'stable', into: s.paths.runtimeUpdates, shell_api: 1,
      current_version: '0.50.1-dev', mcp_protocol: '2025-03-26', manifest_url: undefined });
  }
});

test('unavailable service falls back to exactly one CLI fetch', async (t) => {
  let calls = 0;
  const s = setup(t, { manager: { serviceFetch: async () => { calls++; return null; } } });
  await s.manager.connect();
  s.world.onFetch = () => ({ code: 0, stdout: '{"status":"up-to-date"}\n' });
  assert.equal((await s.manager.checkForUpdate()).status, 'up-to-date');
  assert.equal(calls, 1);
  assert.equal(s.world.fetches.length, 1);
});

test('injected scheduler timers execute service fetches at ten minutes and jittered six hours', async (t) => {
  const { manualClock } = require('./runtime-harness.cjs');
  const clock = manualClock();
  let calls = 0;
  const s = setup(t, { manager: { serviceFetch: async () => { calls++; return { status: 'up-to-date' }; } } });
  await s.manager.connect();
  s.manager._scheduler.timers = clock.timers;
  s.manager._scheduler.random = () => 0;
  assert.equal(s.manager.startAutoFetch(), true);
  assert.equal(clock.pending()[0].ms, 600000);
  // _tick is normally fire-and-forget; use its completion as the fixture event.
  let completed;
  const tick = s.manager._scheduler._tick.bind(s.manager._scheduler);
  s.manager._scheduler._tick = async () => { await tick(); completed(); };
  for (let tick = 0; tick < 2; tick++) {
    const done = new Promise(resolve => { completed = resolve; });
    await clock.fireNext();
    await done;
    assert.equal(calls, tick + 1);
    assert.equal(clock.pending()[0].ms, Math.round(6 * 60 * 60 * 1000 * 0.9));
  }
  s.manager.stopAutoFetch();
  assert.equal(s.world.fetches.length, 0);
});

test('service installed result exposes pending update and carries the selected manifest', async (t) => {
  let result, sent;
  const s = setup(t, { manager: { serviceFetch: async (_daemon, body) => { sent = body; return result; } } });
  await s.manager.connect();
  const runtime = s.stage('0.51.2');
  result = { status: 'installed', version: runtime.version, dir: runtime.dir, channel: 'stable', min_shell_api: 1 };
  const { ACTIONS } = require('../electron/update-feed.cjs');
  assert.deepEqual(await s.manager.checkForUpdate({ version: '0.51.2', action: ACTIONS.STABLE }), result);
  assert.equal(sent.manifest_url, 'https://github.com/kang-sw/werkschaft/releases/download/v0.51.2/ws-mcp-runtime.json');
  assert.equal(sent.channel, 'stable');
  assert.equal(s.world.fetches.length, 0);
  assert.equal(s.manager.runtimeUpdateState().pending.version, '0.51.2');
});

test('connect forwards startup-progress events, clears on connected without waiting for post-HTTP stages, and clears on failure', async (t) => {
  const s = setup(t);
  const progressEvents = [];
  s.manager.on('startup-progress', (p) => {
    progressEvents.push(p);
    s.events.push(['startup-progress', p ? p.stage : null]);
  });

  s.world.onStart = (ctx) => {
    if (ctx.env.WS_DASHBOARD_EXPECTED_HASH) {
      ctx.child.stdout.write(`WS_EXECUTABLE_IDENTITY ${ctx.env.WS_DASHBOARD_EXPECTED_HASH}\n`);
    }
    const stages = [
      { stage: 'lock', seq: 1, total: 7 },
      { stage: 'metadata', seq: 2, total: 7 },
      { stage: 'subsystems', seq: 3, total: 7 },
      { stage: 'agents', seq: 4, total: 7 },
      { stage: 'server', seq: 5, total: 7 },
    ];
    for (const st of stages) {
      ctx.child.stdout.write(JSON.stringify({ startup_progress: st }) + '\n');
    }
    s.world.startPackage(ctx);
    ctx.child.stdout.write(JSON.stringify({
      outcome: 'started',
      pid: s.world.daemon.pid,
      port: s.world.daemon.port,
      version: s.world.daemon.version,
    }) + '\n');
    // Serving child stays alive without emitting post-HTTP index/ready on stdout.
    return { hang: true };
  };

  const result = await s.manager.connect();
  assert.equal(result.version, '0.50.1-dev');
  assert.equal(s.manager.startupProgress(), null);
  assert.deepEqual(progressEvents, [
    { stage: 'lock', seq: 1, total: 7, locale: 'en' },
    { stage: 'metadata', seq: 2, total: 7, locale: 'en' },
    { stage: 'subsystems', seq: 3, total: 7, locale: 'en' },
    { stage: 'agents', seq: 4, total: 7, locale: 'en' },
    { stage: 'server', seq: 5, total: 7, locale: 'en' },
    null,
  ]);
  assert.deepEqual(s.events, [
    ['startup-progress', 'lock'],
    ['startup-progress', 'metadata'],
    ['startup-progress', 'subsystems'],
    ['startup-progress', 'agents'],
    ['startup-progress', 'server'],
    ['startup-progress', null],
    ['connected', '0.50.1-dev', 'bundled'],
  ]);

  // On failure, startupProgress is cleared back to null.
  s.world.stop();
  const failEvents = [];
  const failing = setup(t);
  failing.manager.on('startup-progress', p => failEvents.push(p));
  failing.world.onStart = (ctx) => {
    if (ctx.env.WS_DASHBOARD_EXPECTED_HASH) {
      ctx.child.stdout.write(`WS_EXECUTABLE_IDENTITY ${ctx.env.WS_DASHBOARD_EXPECTED_HASH}\n`);
    }
    ctx.child.stdout.write(JSON.stringify({ startup_progress: { stage: 'lock', seq: 1, total: 7 } }) + '\n');
    return { code: 3, stderr: 'daemon failed during lock\n' };
  };
  await assert.rejects(failing.manager.connect(), { code: 'launch-failed' });
  assert.equal(failing.manager.startupProgress(), null);
  assert.deepEqual(failEvents, [
    { stage: 'lock', seq: 1, total: 7, locale: 'en' },
    null,
  ]);
});

test('connect forwards Go cutover stages with seq 0 verbatim, never as malformed', async (t) => {
  const s = setup(t);
  const progressEvents = [];
  s.manager.on('startup-progress', p => progressEvents.push(p));
  s.world.onStart = (ctx) => {
    if (ctx.env.WS_DASHBOARD_EXPECTED_HASH) {
      ctx.child.stdout.write(`WS_EXECUTABLE_IDENTITY ${ctx.env.WS_DASHBOARD_EXPECTED_HASH}\n`);
    }
    // Exactly what Go emits for the holder-cutover boundary stages.
    ctx.child.stdout.write(JSON.stringify({ startup_progress: { stage: 'cutover', seq: 0, total: 0 } }) + '\n');
    ctx.child.stdout.write(JSON.stringify({ startup_progress: { stage: 'cutover-recovered', seq: 0, total: 0 } }) + '\n');
    s.world.startPackage(ctx);
    ctx.child.stdout.write(JSON.stringify({
      outcome: 'started', pid: s.world.daemon.pid, port: s.world.daemon.port, version: s.world.daemon.version,
    }) + '\n');
    return { hang: true };
  };
  const result = await s.manager.connect();
  assert.equal(result.version, '0.50.1-dev');
  assert.deepEqual(progressEvents, [
    { stage: 'cutover', seq: 0, total: 0, locale: 'en' },
    { stage: 'cutover-recovered', seq: 0, total: 0, locale: 'en' },
    null,
  ]);
});

// ---- first-crossing 0.56 cutover consent flow -------------------------------
// The fake starter refuses a 0.56.0 candidate with a typed stdout reason (or
// starts it), exactly as the Go starter contract promises; every other
// package (0.55.x owner/LKG, bundled) starts normally through the World.

const cutoverMeta = ctx => JSON.parse(fs.readFileSync(path.join(ctx.env.WS_MCP_RUNTIME_DIR, `${BINARY}.metadata.json`), 'utf8'));
const refused56 = reason => ({ code: 0, stdout: JSON.stringify({ outcome: 'unavailable', port: 0, pid: 0,
  version: '0.56.0', error: 'cutover refused', reason }) + '\n' });

function script56(s, actions, options = {}) {
  let index = 0;
  s.cutoverStarts = [];
  const evidenceLine = daemon => JSON.stringify({
    outcome: 'started', pid: daemon.pid, port: daemon.port, version: daemon.version,
  }) + '\n';
  // A realistic starter finishes by naming the process it started; the
  // World has already recorded that daemon as the singleton (endpoint and
  // last-running digest), so the evidence, the settled daemon and the
  // stage digest all describe the same process.
  const startWithEvidence = (ctx, overrides = {}) => {
    const result = s.world.startPackage(ctx, overrides);
    return { ...result, stdout: evidenceLine(s.world.daemon) };
  };
  s.world.onStart = ctx => {
    const meta = cutoverMeta(ctx);
    s.cutoverStarts.push([meta.version, ctx.args.includes('--cutover-stop-holders')]);
    if (meta.version !== '0.56.0') {
      // The reopened 0.55.x owner. Sabotage variants keep every other
      // signal truthful so exactly one proof link is broken per scenario.
      if (options.reopened === 'late-winner') {
        const winner = s.world.run({ version: meta.version, binarySha256: meta.binary_sha256 });
        return { code: 0, stdout: JSON.stringify({
          outcome: 'running', pid: winner.pid, port: winner.port, version: winner.version,
        }) + '\n' };
      }
      if (options.reopened === 'swapped-endpoint') {
        const result = s.world.startPackage(ctx);
        const launched = s.world.daemon;
        s.world.run({ version: meta.version, binarySha256: meta.binary_sha256 });
        return { ...result, stdout: evidenceLine(launched) };
      }
      if (options.reopened === 'missing-evidence') return s.world.startPackage(ctx);
      if (options.reopened === 'different-digest') return startWithEvidence(ctx, { binarySha256: 'b'.repeat(64) });
      return startWithEvidence(ctx);
    }
    const action = actions[Math.min(index++, actions.length - 1)];
    if (typeof action === 'function') return action(ctx);
    return action === 'success' ? startWithEvidence(ctx) : refused56(action);
  };
}

// Recorded at start time: a refused launch's stage directory is collected
// afterwards, so its metadata file may no longer exist at assertion time.
const starts56 = s => (s.cutoverStarts || [])
  .filter(([version]) => version === '0.56.0')
  .map(([, flagged]) => flagged);
const startVersions = s => s.world.starts.map(start => cutoverMeta(start).version);
const shutdownAll = s => s.world.requests.filter(request => request.path === '/shutdown/all').length;
const floorFile = s => path.join(s.world.dashboard, 'daemon-minor-floor');

function cutoverCallbacks(answer, forceAnswer = false) {
  const calls = { confirm: 0, quit: 0, notices: [], forceRetry: [] };
  const options = {
    confirmCutoverForceStop: async context => {
      calls.forceRetry.push(context);
      return typeof forceAnswer === 'function' ? forceAnswer(context) : forceAnswer;
    },
  };
  if (answer !== undefined) options.confirmCutoverStopHolders = async () => {
    calls.confirm++;
    return typeof answer === 'function' ? answer() : answer;
  };
  return { calls, options };
}

async function running055(t, managerOptions = {}) {
  const s = setup(t, { manager: managerOptions });
  s.stage('0.55.1');
  assert.equal((await s.manager.connect()).version, '0.55.1');
  return s;
}

async function offer56(s) {
  const runtime = s.stage('0.56.0');
  s.offer(runtime);
  await s.manager.checkForUpdate();
  assert.equal(s.manager.runtimeUpdateState().pending.version, '0.56.0');
  return runtime;
}

function assertPendingKept(s, runtime) {
  assert.equal(s.manager.runtimeUpdateState().pending.version, '0.56.0');
  assert.equal(fs.existsSync(runtime.dir), true, 'staged 0.56.0 directory kept intact');
  assert.equal(fs.existsSync(s.paths.quarantine), false, 'cutover refusals are never quarantined');
}

test('cutover Yes (alive): verified 0.55.x owner direct stop, then exactly one flagged launch of the staged candidate', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.deepEqual(starts56(s), [false, true], 'initial refusal + exactly one flagged launch, no unflagged retry');
  assert.deepEqual(startVersions(s), ['0.55.1', '0.56.0', '0.56.0'], 'flagged launch uses the original staged candidate');
  assert.equal(shutdownAll(s), 1);
  assert.deepEqual(calls, { confirm: 1, quit: 0, notices: [], forceRetry: [] });
  assert.equal(s.manager.runtimeUpdateState().pending, null);
  assert.equal(fs.existsSync(s.paths.quarantine), false);
  assert.equal(fs.existsSync(floorFile(s)), false, 'the fake starter never commits the floor');
});

test('cutover lifecycle: consent, owner revalidation and the full-stop outcome log in order (Yes)', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.logs.length = 0;
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  const order = [
    'cutover stop consent modal shown',
    'cutover stop consent confirmed',
    'cutover owner revalidated (same=true)',
    'full-stop requested',
    'full-stop outcome (kind=stopped exited=true)',
  ].map(line => [line, s.logs.indexOf(line)]);
  for (const [line, index] of order) assert.notEqual(index, -1, line);
  for (let i = 1; i < order.length; i++) assert.ok(order[i][1] > order[i - 1][1], `${order[i][0]} after ${order[i - 1][0]}`);
  assert.equal(calls.confirm, 1);
});

test('cutover lifecycle: a declined consent logs shown then cancelled and never requests a stop (No)', async t => {
  const { calls, options } = cutoverCallbacks(false);
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.logs.length = 0;
  assert.equal((await s.manager.applyPending()).ok, false);
  const shown = s.logs.indexOf('cutover stop consent modal shown');
  const cancelled = s.logs.indexOf('cutover stop consent cancelled');
  const revalidated = s.logs.indexOf('cutover owner revalidated (same=true)');
  assert.ok(shown >= 0 && cancelled > shown && revalidated > cancelled, s.logs.join('\n'));
  assert.equal(s.logs.includes('full-stop requested'), false);
  assert.equal(shutdownAll(s), 0);
  assert.equal(calls.confirm, 1);
});

test('cutover lifecycle: headless consent logs cancelled without a shown modal', async t => {
  const { options } = cutoverCallbacks(undefined);
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.logs.length = 0;
  assert.equal((await s.manager.applyPending()).ok, false);
  assert.ok(s.logs.includes('cutover stop consent cancelled'));
  assert.equal(s.logs.includes('cutover stop consent modal shown'), false);
  assert.equal(shutdownAll(s), 0);
});

test('cutover lifecycle: an incomplete stop logs helper summary last, then the abort reason and rediscovery', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.recoverState.handler = async action => {
    if (action === 'inspect') return { ok: true, crossing: true };
    if (action === 'cutover') return { ok: false, crossing: true, sub_reason: 'termination_failed',
      survivors: [{ pid: 777, image: '/evil/ws-mcp.exe' }, { pid: -1, image: 'x' }] };
    return { ok: false, crossing: false, sub_reason: 'helper_failed' };
  };
  const item = (id, pid) => ({ id, pid, cause: 'token', error: 'the holder still runs after the stop',
    session: { cancel_token: 'SECRET_TOKEN', cancel_address: 'SECRET_ADDRESS' }, endpoint: 'SECRET_ENDPOINT' });
  s.world.shutdown = () => ({ status: 409, body: { remaining: [
    item('holder-a', 301), item('holder-b', 302), item('holder-c', 303),
    item('holder-d', 304), item('holder-e', 305), item('holder-f', 306),
  ] } });
  s.logs.length = 0;
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /could not be stopped automatically/);
  assert.deepEqual(calls.notices, [], 'no OK-only notice is ever shown');
  assert.equal(calls.forceRetry.length, 1, 'the OS-refusal action dialog is the only extra prompt');
  assert.equal(calls.forceRetry[0].subReason, 'termination_failed');
  assert.deepEqual(calls.forceRetry[0].survivors, [{ pid: 777, image: 'ws-mcp.exe' }], 'survivors are sanitized to pid + basename image');
  const at = line => s.logs.indexOf(line);
  const summary = 'full-stop incomplete: 6 remain (total=6 logged=6 omitted=0)';
  const recordsAfter = s.logs.findIndex((line, i) => i > at(summary) && line.startsWith('full-stop remaining '));
  assert.ok(at('cutover stop consent modal shown') >= 0);
  assert.ok(at('cutover stop consent confirmed') > at('cutover stop consent modal shown'));
  assert.ok(at('cutover owner revalidated (same=true)') > at('cutover stop consent confirmed'));
  assert.ok(at('full-stop requested') > at('cutover owner revalidated (same=true)'));
  assert.ok(at('full-stop outcome (kind=incomplete exited=false)') > at('full-stop requested'));
  assert.ok(at(summary) > at('full-stop outcome (kind=incomplete exited=false)'));
  assert.equal(recordsAfter, -1, 'no item record follows the helper summary');
  assert.ok(at('cutover aborted (reason=holders-still-active sub_reason=termination_failed)') > at(summary));
  assert.ok(at('cutover abort rediscovery (current=true fallback=current)') > at('cutover aborted (reason=holders-still-active sub_reason=termination_failed)'));
  assert.equal(s.logs.join('\n').includes('SECRET'), false);
  assert.deepEqual(starts56(s), [false], 'a helper-refused stop never launches flagged');
  assert.equal(shutdownAll(s), 1);
  assert.ok(s.recoverState.calls.some(call => call.action === 'cutover'), 'the vetted helper escalation ran');
});

test('cutover lifecycle: absence after consent goes straight to the direct flagged launch (no reopen, no stop)', async t => {
  const { options } = cutoverCallbacks(true);
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.world.stop();
  s.logs.length = 0;
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  const at = line => s.logs.indexOf(line);
  assert.ok(at('cutover direct flagged launch requested (proof=none)') > at('cutover stop consent confirmed'));
  assert.equal(at('full-stop requested'), -1, 'no stop is attempted without an active daemon');
  assert.equal(s.logs.includes('cutover owner revalidated (fallback=lkg)'), false, 'no LKG reopen prerequisite');
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.deepEqual(starts56(s), [false, true]);
  assert.equal(shutdownAll(s), 0);
});

test('cutover lifecycle: a throwing force-stop callback logs only the fixed line, never its error', async t => {
  const { calls, options } = cutoverCallbacks(true);
  options.confirmCutoverForceStop = async context => {
    calls.forceRetry.push(context);
    throw new Error('SECRET_FORCE https://user:SECRET_PW@SECRET_ENDPOINT/x');
  };
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.recoverState.handler = async action => (action === 'cutover'
    ? { ok: false, crossing: true, sub_reason: 'termination_failed', survivors: [{ pid: 501, image: 'ws-mcp.exe' }] }
    : { ok: true, crossing: true });
  s.world.shutdown = () => ({ status: 409, body: { remaining: [{ id: 'holder-a', pid: 501, error: 'unknown holder' }] } });
  s.logs.length = 0;
  assert.equal((await s.manager.applyPending()).ok, false);
  assert.equal(calls.forceRetry.length, 1);
  assert.ok(s.logs.includes('cutover force-stop retry cancelled'));
  assert.equal(s.logs.join('\n').includes('SECRET'), false);
  assert.deepEqual(starts56(s), [false], 'a cancelled force-stop retry never launches flagged');
});

test('cutover lifecycle: declining with nothing to stay on throws a typed failure and never quits or leaks', async t => {
  const { calls, options } = cutoverCallbacks(null);
  const s = setup(t, { manager: options });
  await s.manager.connect();
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.world.stop();
  s.logs.length = 0;
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /Active 0\.55\.x sessions or holders must stop/);
  assert.equal(calls.quit, 0, 'the removed quitNow seam is never invoked');
  assert.ok(s.logs.includes('cutover stop consent cancelled'));
  assert.equal(s.logs.some(line => line.includes('Could not quit')), false, 'no silent-quit path remains');
  assert.equal(s.logs.join('\n').includes('SECRET'), false);
});

test('cutover No (alive): stays on the running 0.55.x, pending kept, nothing stopped', async t => {
  const { calls, options } = cutoverCallbacks(false);
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  const runtime = await offer56(s);
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /Active 0\.55\.x sessions or holders must stop/);
  assert.equal(s.manager.pinned().version, '0.55.1');
  assert.deepEqual(starts56(s), [false]);
  assert.equal(shutdownAll(s), 0);
  assert.deepEqual(calls, { confirm: 1, quit: 0, notices: [], forceRetry: [] });
  assertPendingKept(s, runtime);
});

test('cutover headless: absent, null and throwing consent callbacks all mean No (alive)', async t => {
  const variants = [
    {}, // no callback injected at all
    { confirmCutoverStopHolders: async () => null },
    { confirmCutoverStopHolders: async () => { throw new Error('no dialog'); } },
  ];
  for (const extra of variants) {
    const { calls, options } = cutoverCallbacks(undefined);
    const s = await running055(t, { ...options, ...extra });
    script56(s, ['cutover_holders_active', 'success']);
    await offer56(s);
    assert.equal((await s.manager.applyPending()).ok, false);
    assert.equal(s.manager.pinned().version, '0.55.1');
    assert.deepEqual(starts56(s), [false]);
    assert.equal(shutdownAll(s), 0);
    assert.equal(calls.quit, 0);
    assert.equal(s.manager.pinned().version, '0.55.1');
  }
});

test('cutover consent: a replacement prior daemon never receives the graceful stop; consent delegates to the locked helper', async t => {
  for (const answer of [true, false]) {
    let s;
    const { calls, options } = cutoverCallbacks(() => { s.world.run({ version: '0.55.1' }); return answer; });
    s = await running055(t, options);
    const before = s.manager.pinned();
    script56(s, ['cutover_holders_active', 'success']);
    const runtime = await offer56(s);
    const result = await s.manager.applyPending();
    assert.equal(shutdownAll(s), 0, 'the graceful stop never transfers to a replacement 0.55.x process');
    assert.deepEqual(calls.forceRetry, []);
    if (answer) {
      // Single consent already covers stopping the previous version: the
      // vetted helper re-proves the crossing under the lock, verifies
      // zero survivors (the fake helper stops the replacement), then the
      // flagged launch runs exactly once.
      assert.deepEqual(result, { ok: true });
      assert.equal(s.manager.pinned().version, '0.56.0');
      assert.deepEqual(starts56(s), [false, true]);
      assert.ok(s.recoverState.calls.some(call => call.action === 'cutover'));
    } else {
      assert.equal(result.ok, false);
      assert.equal(s.manager.pinned().version, '0.55.1');
      assert.notEqual(s.manager.pinned().origin, before.origin, 'pinned to the replacement, not the stale refusal daemon');
      assert.deepEqual(starts56(s), [false]);
      assertPendingKept(s, runtime);
    }
  }
});

test('cutover No with a late 0.56 winner during consent attaches it without a refusal', async t => {
  let s;
  const { calls, options } = cutoverCallbacks(() => { s.world.run({ version: '0.56.0' }); return false; });
  s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.deepEqual(starts56(s), [false]);
  assert.equal(shutdownAll(s), 0);
  assert.equal(calls.quit, 0);
});

test('cutover: a late 0.56 winner before the modal attaches with no consent at all', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = await running055(t, options);
  script56(s, [ctx => { s.world.run({ version: '0.56.0' }); return refused56('cutover_holders_active'); }]);
  await offer56(s);
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.equal(calls.confirm, 0);
  assert.deepEqual(calls.notices, []);
  assert.deepEqual(starts56(s), [false]);
});

test('cutover: floor committed or unreadable before consent aborts without prompting or stopping', async t => {
  for (const [floorText, pattern] of [
    ['0.56\n', /Nothing was stopped; retry the connection/],
    ['not-a-floor\n', /previous version history could not be verified/],
  ]) {
    const { calls, options } = cutoverCallbacks(true);
    const s = await running055(t, options);
    script56(s, [ctx => { fs.writeFileSync(floorFile(s), floorText); return refused56('cutover_holders_active'); }]);
    const runtime = await offer56(s);
    const answer = await s.manager.applyPending();
    assert.equal(answer.ok, false, floorText.trim());
    assert.match(answer.error, pattern, floorText.trim());
    assert.equal(calls.confirm, 0, 'no consent is requested under a held or unknowable floor');
    assert.deepEqual(calls.forceRetry, [], 'no force-stop dialog under a held or unknowable floor');
    assert.deepEqual(calls.notices, [], 'no OK-only modal');
    assert.equal(s.recoverState.calls.some(call => call.action === 'cutover'), false, 'the helper never kills under a held/unknowable floor');
    assert.equal(shutdownAll(s), 0);
    assert.deepEqual(starts56(s), [false]);
    assert.equal(s.manager.pinned().version, '0.55.1');
    assertPendingKept(s, runtime);
  }
});

test('cutover Yes: a floor change during consent aborts before any stop', async t => {
  let s;
  const { calls, options } = cutoverCallbacks(() => { fs.writeFileSync(floorFile(s), '0.56\n'); return true; });
  s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /could not be stopped automatically/);
  assert.equal(s.logs.some(line => line.includes('sub_reason=below_floor')), true, 'the helper refused on the committed floor');
  assert.equal(shutdownAll(s), 0, 'the floor recheck precedes every destructive step');
  assert.deepEqual(calls.forceRetry, [], 'below_floor never reaches the OS-refusal dialog');
  assert.deepEqual(starts56(s), [false]);
});

test('cutover records unresolved enters the single consent flow and then launches (alive and absence)', async t => {
  for (const absent of [false, true]) {
    const { calls, options } = cutoverCallbacks(true);
    const s = await running055(t, options);
    script56(s, ['cutover_records_unresolved', 'success']);
    await offer56(s);
    if (absent) s.world.stop();
    const answer = await s.manager.applyPending();
    assert.deepEqual(answer, { ok: true }, `absent=${absent}`);
    assert.equal(calls.confirm, 1, `absent=${absent}: one consent, no pre-consent OK-only trap`);
    assert.deepEqual(calls.notices, [], 'no OK-only modal');
    assert.deepEqual(calls.forceRetry, [], 'graceful/flagged path needs no OS-refusal dialog');
    assert.equal(s.manager.pinned().version, '0.56.0');
    assert.deepEqual(starts56(s), [false, true], `absent=${absent}`);
    if (!absent) assert.equal(shutdownAll(s), 1);
    else assert.equal(shutdownAll(s), 0);
  }
});

test('cutover records unresolved declined (ko): the decline failure is localized and nothing is stopped', async t => {
  const { calls, options } = cutoverCallbacks(false);
  const s = await running055(t, { ...options, locale: 'ko' });
  script56(s, ['cutover_records_unresolved', 'success']);
  await offer56(s);
  s.world.stop();
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /취소되었습니다/, 'the declined-upgrade failure surface is localized');
  assert.equal(calls.confirm, 1);
  assert.deepEqual(calls.notices, []);
  assert.equal(shutdownAll(s), 0);
  assert.equal(s.manager.pinned().version, '0.55.1');
  assert.equal(s.manager.pinned().source, 'lkg');
});

test('cutover Yes (absence): directly flagged once after consent, no LKG owner reopened or stopped', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.world.stop();
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.deepEqual(startVersions(s), ['0.55.1', '0.56.0', '0.56.0'], 'no 0.55.1 LKG relaunch between refusal and flagged launch');
  assert.deepEqual(starts56(s), [false, true]);
  assert.equal(shutdownAll(s), 0);
  assert.deepEqual(calls, { confirm: 1, quit: 0, notices: [], forceRetry: [] });
});

test('cutover stuck 0.56.0 cold reboot: 0.56.1 self-heals on one consent with proof=none flagging', async t => {
  // [first unflagged refusal, first flagged refusal (null = flagged succeeds)]
  const scenarios = [
    ['cutover_holders_active', 'cutover_records_unresolved'],
    ['cutover_records_unresolved', null],
  ];
  for (const [firstReason, flaggedReason] of scenarios) {
    const order = [], flaggedWithoutDaemon = [], flaggedEnvs = [];
    const { calls, options } = cutoverCallbacks(() => { order.push('consent'); return true; });
    const s = setup(t, { manager: options });
    // Pre-reboot: 0.55.12 ran and was recorded as LKG; floor still below 0.56.
    s.stage('0.55.12');
    assert.equal((await s.manager.connect()).version, '0.55.12', firstReason);
    assert.ok(lkg.load(s.paths.daemonStages).some(entry => entry.version === '0.55.12'),
      'LKG 0.55.12 stage recorded');
    fs.writeFileSync(floorFile(s), '0.55\n');
    // 0.56.1 is staged on disk as the current candidate a first-launch
    // connect selects; no update check or pending state is carried over
    // the reboot into the fresh manager below.
    s.stage('0.56.1');
    // Reboot: no current daemon and no endpoint record survive, and the
    // previous Electron instance (and its watch) is gone. The 0.55.12 LKG
    // stage stays retained on disk.
    s.world.stop();
    s.manager.stopWatch();
    assert.equal(s.world.daemon, null);
    assert.ok(lkg.load(s.paths.daemonStages).some(entry => entry.version === '0.55.12'),
      'LKG 0.55.12 retained on disk across the reboot');
    const refused = reason => ({ code: 0, stdout: JSON.stringify({ outcome: 'unavailable', port: 0, pid: 0,
      version: '0.56.1', error: 'cutover refused', reason }) + '\n' });
    let flaggedSeen = 0;
    s.world.onStart = ctx => {
      const meta = cutoverMeta(ctx);
      if (meta.version !== '0.56.1') { order.push(`launch:${meta.version}`); return { code: 1, stderr: 'LKG must not launch' }; }
      if (!ctx.args.includes('--cutover-stop-holders')) { order.push(`unflagged:${firstReason}`); return refused(firstReason); }
      flaggedWithoutDaemon.push(!s.world.daemon);
      flaggedEnvs.push(ctx.env || {});
      if (flaggedReason && flaggedSeen++ === 0) { order.push(`flagged:${flaggedReason}`); return refused(flaggedReason); }
      order.push('flagged:success');
      const result = s.world.startPackage(ctx);
      return { ...result, stdout: JSON.stringify({ outcome: 'started', pid: s.world.daemon.pid,
        port: s.world.daemon.port, version: s.world.daemon.version }) + '\n' };
    };
    // Synthetic helper seam only (setup injects daemonRecover, so the
    // production helper spawn and process probes are never reached):
    // a cutover call verifies zero survivors in the fake world.
    s.recoverState.handler = async action => {
      if (action === 'cutover') { order.push('helper:cutover'); s.world.stop(); return { ok: true, crossing: true }; }
      return { ok: true, crossing: true, floor: '0.55' };
    };
    s.logs.length = 0;
    // First launch after the reboot (the colleague repro): a fresh
    // manager over the same synthetic world/paths connects and selects
    // the staged 0.56.1 candidate itself. No applyPending, no pending
    // update, no pin carried over from the 0.55.12 instance.
    const fresh = s.makeManager();
    assert.equal(fresh.pinned(), null);
    assert.equal(fresh.runtimeUpdateState().pending, null);
    const result = await fresh.connect();
    assert.equal(result.version, '0.56.1', firstReason);
    assert.equal(fresh.pinned().version, '0.56.1', firstReason);
    assert.deepEqual(order, flaggedReason
      ? [`unflagged:${firstReason}`, 'consent', `flagged:${flaggedReason}`, 'helper:cutover', 'flagged:success']
      : [`unflagged:${firstReason}`, 'consent', 'flagged:success'], firstReason);
    assert.deepEqual(flaggedWithoutDaemon, flaggedReason ? [true, true] : [true],
      'every flagged launch runs daemon-free, proof=none');
    assert.equal(flaggedEnvs.length, flaggedReason ? 2 : 1, 'flagged launches only');
    for (const flaggedEnv of flaggedEnvs) {
      assert.equal('WS_DASHBOARD_CUTOVER_OWNER' in flaggedEnv, false,
        'proof=none: no cutover-owner proof env reaches a flagged launch');
    }
    assert.equal(s.logs.filter(line => line === 'cutover direct flagged launch requested (proof=none)').length,
      flaggedReason ? 2 : 1, 'proof=none flagged launches only');
    assert.equal(s.recoverState.calls.filter(call => call.action === 'cutover').length, flaggedReason ? 1 : 0,
      'helper runs only to verify zero after the flagged records refusal');
    assert.equal(calls.confirm, 1, 'exactly one consent, never repeated');
    assert.deepEqual(calls.notices, [], 'no OK-only dialog');
    assert.deepEqual(calls.forceRetry, [], 'no OS-refusal dialog or manual intervention');
    assert.equal(calls.quit, 0);
    assert.equal(shutdownAll(s), 0, 'no graceful RPC stop is sent to an absent daemon');
  }
});

test('cutover Yes (absence): a daemon appearing during consent delegates to the locked helper, LKG never launched', async t => {
  let s;
  const { calls, options } = cutoverCallbacks(() => { s.world.run({ version: '0.55.9' }); return true; });
  s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.world.stop();
  const answer = await s.manager.applyPending();
  assert.deepEqual(answer, { ok: true });
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.equal(shutdownAll(s), 0, 'the graceful stop is never sent to the appearing daemon');
  assert.deepEqual(startVersions(s), ['0.55.1', '0.56.0', '0.56.0'], 'no LKG relaunch; helper zero then one flagged launch');
  assert.ok(s.recoverState.calls.some(call => call.action === 'cutover'));
  assert.deepEqual(calls.forceRetry, []);
});

test('cutover Yes (absence, no eligible LKG): the destructive flag fires exactly once', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = setup(t, { manager: options });
  await s.manager.connect(); // bundled 0.50.1-dev: recorded LKG, but not a 0.55.x owner
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.world.stop();
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.deepEqual(starts56(s), [false, true]);
  assert.equal(shutdownAll(s), 0);
  assert.deepEqual(calls, { confirm: 1, quit: 0, notices: [], forceRetry: [] });
});

test('cutover Yes (absence): a refused direct flagged launch escalates once and aborts still-active after the verified-zero retry', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = await running055(t, options);
  s.cutoverStarts = [];
  s.world.onStart = ctx => {
    s.cutoverStarts.push([cutoverMeta(ctx).version, ctx.args.includes('--cutover-stop-holders')]);
    return cutoverMeta(ctx).version === '0.56.0'
      ? refused56('cutover_holders_active') : { code: 1, stderr: 'LKG cannot start' };
  };
  const runtime = await offer56(s);
  s.world.stop();
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /could not be stopped automatically/);
  assert.deepEqual(starts56(s), [false, true, true], 'initial refusal + flagged attempt + one post-helper flagged retry, never an unflagged retry');
  assert.deepEqual(s.cutoverStarts, [['0.56.0', false], ['0.56.0', true], ['0.56.0', true]], 'no LKG relaunch is attempted');
  assert.equal(shutdownAll(s), 0);
  assert.deepEqual(calls.notices, [], 'no OK-only modal');
  assert.deepEqual(calls.forceRetry, [], 'no OS-refusal dialog: a holders_active refusal is not a demonstrated OS-level termination failure');
  assertPendingKept(s, runtime);
});

test('cutover Yes (absence): recorded LKG state never gates the direct flagged launch', async t => {
  for (const reopened of ['late-winner', 'swapped-endpoint', 'missing-evidence', 'different-digest']) {
    const { calls, options } = cutoverCallbacks(true);
    const s = await running055(t, options);
    script56(s, ['cutover_holders_active', 'success'], { reopened });
    await offer56(s);
    s.world.stop();
    assert.deepEqual(await s.manager.applyPending(), { ok: true }, reopened);
    assert.equal(s.manager.pinned().version, '0.56.0', reopened);
    assert.equal(shutdownAll(s), 0, `${reopened}: nothing is stopped without an active daemon`);
    assert.deepEqual(starts56(s), [false, true], reopened);
    assert.deepEqual(startVersions(s), ['0.55.1', '0.56.0', '0.56.0'], `${reopened}: no LKG reopen launch`);
    assert.equal(calls.quit, 0, reopened);
    assert.deepEqual(calls.notices, [], reopened);
  }
});

test('cutover No (absence): eligible LKG relaunches and stays; without one the app quits cleanly', async t => {
  { // LKG present.
    const { calls, options } = cutoverCallbacks(false);
    const s = await running055(t, options);
    script56(s, ['cutover_holders_active', 'success']);
    const runtime = await offer56(s);
    s.world.stop();
    const answer = await s.manager.applyPending();
    assert.equal(answer.ok, false);
    assert.match(answer.error, /upgrade was declined/);
    assert.equal(s.manager.pinned().version, '0.55.1');
    assert.equal(s.manager.pinned().source, 'lkg');
    assert.deepEqual(startVersions(s), ['0.55.1', '0.56.0', '0.55.1']);
    assert.equal(calls.quit, 0);
    assert.deepEqual(calls.notices, []);
    assertPendingKept(s, runtime);
  }
  { // No eligible LKG: clean quit, 0.56 never started past the refusal.
    const { calls, options } = cutoverCallbacks(null);
    const s = setup(t, { manager: options });
    await s.manager.connect();
    script56(s, ['cutover_holders_active', 'success']);
    const runtime = await offer56(s);
    s.world.stop();
    const answer = await s.manager.applyPending();
    assert.equal(answer.ok, false);
    assert.match(answer.error, /Active 0\.55\.x sessions or holders must stop/);
    assert.equal(calls.quit, 0, 'declining never quits silently; the typed failure surfaces instead');
    assert.deepEqual(starts56(s), [false]);
    assertPendingKept(s, runtime);
  }
});

test('cutover Yes: uncertain fullStop outcomes escalate to the helper and abort on OS refusal without flagging', async t => {
  const scenarios = [
    ['unsupported', () => ({ status: 404, body: { error: 'not found' } }), 'kind=unsupported'],
    ['unauthorized', () => ({ status: 401, body: { error: 'unauthorized' } }), 'kind=unauthorized'],
    ['incomplete', () => ({ status: 409, body: { remaining: ['session-1'] } }), 'kind=incomplete'],
    ['already-stopping', () => ({ status: 503, body: { error: 'shutting_down' } }), 'kind=already-stopping'],
    ['unknown', () => ({ status: 500, body: {} }), 'kind=unknown'],
    ['error', () => { throw new Error('connection reset'); }, 'kind=error'],
    ['stopped-not-exited', () => ({ status: 202, body: { shutting_down: true, remaining: [] }, stop: false }), 'kind=stopped'],
  ];
  for (const [label, shutdown, kind] of scenarios) {
    const { calls, options } = cutoverCallbacks(true);
    const s = await running055(t, options);
    script56(s, ['cutover_holders_active', 'success']);
    await offer56(s);
    s.recoverState.handler = async action => (action === 'cutover'
      ? { ok: false, crossing: true, sub_reason: 'termination_failed', survivors: [{ pid: 4242, image: 'ws-mcp.exe' }] }
      : { ok: true, crossing: true });
    s.world.shutdown = shutdown;
    const answer = await s.manager.applyPending();
    assert.equal(answer.ok, false, label);
    assert.match(answer.error, /could not be stopped automatically/, label);
    assert.ok(s.logs.some(line => line.includes(`full-stop outcome (${kind} `) || (label === 'error' && line.includes('full-stop outcome (kind=unknown '))), `${label}: graceful outcome logged`);
    assert.deepEqual(calls.notices, [], `${label}: no OK-only notice`);
    assert.equal(calls.forceRetry.length, 1, `${label}: OS-refusal action dialog offered once`);
    assert.equal(calls.forceRetry[0].subReason, 'termination_failed', label);
    assert.deepEqual(calls.forceRetry[0].survivors, [{ pid: 4242, image: 'ws-mcp.exe' }], label);
    assert.deepEqual(starts56(s), [false], `${label}: no flagged launch after a helper refusal`);
    assert.equal(shutdownAll(s), 1, label);
    assert.equal(s.manager.pinned().version, '0.55.1', label);
  }
});

test('cutover fullStop({daemon, lifecycle}): only the verified 0.55.x owner under a below-cutover floor is stopped', async t => {
  const s = setup(t);
  const fakeDaemon = version => ({ version, calls: 0,
    async fullStop() { this.calls++; return { kind: 'stopped' }; },
    async waitStopped() { return true; }, async successor() { return null; },
    equals(other) { return other === this; } });
  const lifecycle = (floor, discover) => ({ floor: async () => (typeof floor === 'function' ? floor() : floor), discover });
  const owner = fakeDaemon('0.55.1');
  const lc = (floor, daemon = owner) => lifecycle(floor, async () => daemon);

  assert.equal((await s.manager.fullStop({ lifecycle: lc(lkg.Floor.ABSENT) })).kind, 'error', 'expected daemon is required');
  assert.equal((await s.manager.fullStop({ daemon: owner })).kind, 'error', 'lifecycle is required');
  assert.equal(owner.calls, 0);

  for (const [label, useLc, kind, pattern] of [
    ['floor at cutover', lc(lkg.Floor.at(0, 56)), 'changed', /upgrade state changed/],
    ['floor unreadable', lc(lkg.Floor.UNREADABLE), 'changed', /upgrade state changed/],
    ['no daemon', lifecycle(lkg.Floor.ABSENT, async () => null), 'not-connected', /not connected/],
    ['discovery fails', lifecycle(lkg.Floor.ABSENT, async () => { throw new Error('changed'); }), 'changed', /upgrade state changed/],
    ['different daemon', lc(lkg.Floor.ABSENT, fakeDaemon('0.55.1')), 'changed', /upgrade state changed/],
  ]) {
    const outcome = await s.manager.fullStop({ daemon: owner, lifecycle: useLc });
    assert.equal(outcome.kind, kind, label);
    assert.equal(outcome.exited, false, label);
    assert.match(outcome.message, pattern, label);
  }
  const notOwner = fakeDaemon('0.56.0');
  const refused = await s.manager.fullStop({ daemon: notOwner, lifecycle: lifecycle(lkg.Floor.ABSENT, async () => notOwner) });
  assert.equal(refused.kind, 'changed');
  assert.match(refused.message, /not the expected previous version/);
  assert.equal(owner.calls + notOwner.calls, 0, 'nothing destructive from an unverified state');

  // The floor commits between the two verification passes: still no POST.
  const floors = [lkg.Floor.ABSENT, lkg.Floor.at(0, 56)];
  const late = await s.manager.fullStop({ daemon: owner,
    lifecycle: lifecycle(() => floors.shift() || lkg.Floor.at(0, 56), async () => owner) });
  assert.equal(late.kind, 'changed');
  assert.equal(owner.calls, 0);

  let discoveries = 0;
  const stopped = await s.manager.fullStop({ daemon: owner,
    lifecycle: lifecycle(lkg.Floor.at(0, 55), async () => { discoveries++; return owner; }) });
  assert.deepEqual(stopped, { kind: 'stopped', exited: true, successor: null, message: null });
  assert.equal(owner.calls, 1);
  assert.equal(discoveries, 2, 'identity and floor are rechecked immediately before the stop');
});

test('cutover fullStop: a health stall after /shutdown/all still terminates via floor+endpoint reproof', async t => {
  const s = await running055(t);
  const HASH = 'c'.repeat(64);
  const baseFetch = s.world.fetch;
  const fetch = async (url, options = {}) => {
    if (new URL(url).pathname === '/health' && s.world.daemon) {
      const d = s.world.daemon;
      return json(200, { service: 'ws-dashboard', pid: d.pid, port: d.port, version: d.version,
        started_at: d.started_at, content_hash: HASH });
    }
    return baseFetch(url, options);
  };
  const owner = await ep.discoverAt(s.world.cache,
    { fetch, timers: s.clock.timers, now: s.clock.now });
  const staleRecord = fs.readFileSync(path.join(s.world.dashboard, 'endpoint.json'), 'utf8');
  // /shutdown/all accepts and stalls: no exit, and fresh-health
  // discovery dies with it from here on.
  s.world.shutdown = () => ({ status: 202, body: { shutting_down: true, remaining: [] }, stop: false });
  let discoveries = 0;
  const lifecycle = {
    floor: async () => lkg.Floor.ABSENT,
    discover: async () => (++discoveries <= 2 ? owner : null),
  };
  const terminates = [];
  s.manager.cutoverProcessTools = {
    ownPid: 999999,
    async probe(pid) {
      return { pid, startToken: 'boot-1', imagePath: '/cache/stage/ws-mcp', imageHash: HASH };
    },
    async listenerPid(port) {
      return s.world.daemon && s.world.daemon.port === port ? s.world.daemon.pid : null;
    },
    async exitStatus() { return { gone: !s.world.daemon }; },
    async terminate(snapshot, opts) {
      terminates.push([snapshot, opts]);
      s.world.stop();
      // The killed process leaves its endpoint record behind.
      fs.writeFileSync(path.join(s.world.dashboard, 'endpoint.json'), staleRecord);
      return { ok: true };
    },
  };
  s.logs.length = 0;
  const outcome = await s.manager.fullStop({ daemon: owner, lifecycle, callerVersion: '0.56.0' });
  assert.equal(outcome.kind, 'stopped');
  assert.equal(outcome.exited, true, 'OS death verifies exit despite the stale record');
  assert.deepEqual(outcome.cutoverOwnerProof, { pid: owner.endpoint.pid, version: '0.55.1', content_hash: HASH });
  assert.equal(terminates.length, 1);
  assert.ok(s.logs.includes('cutover direct stop step=owner-reproof result=verified'));
  assert.equal(s.logs.join('\n').includes(owner.endpoint.token), false, 'no bearer in logs');
});

test('cutover Yes: a successor after the verified stop is revalidated before acting', async t => {
  const stoppedBody = { status: 202, body: { shutting_down: true, remaining: [] }, stop: false };
  { // 0.56 successor: attach it, launch nothing more.
    const { calls, options } = cutoverCallbacks(true);
    const s = await running055(t, options);
    script56(s, ['cutover_holders_active', 'success']);
    await offer56(s);
    s.world.shutdown = () => { s.world.stop(); s.world.run({ version: '0.56.0' }); return stoppedBody; };
    assert.deepEqual(await s.manager.applyPending(), { ok: true });
    assert.equal(s.manager.pinned().version, '0.56.0');
    assert.deepEqual(starts56(s), [false]);
    assert.deepEqual(calls.notices, []);
    assert.deepEqual(calls.forceRetry, []);
    assert.equal(s.recoverState.calls.some(call => call.action === 'cutover'), false, 'a same-minor winner is never force-stopped');
  }
  { // Replacement 0.55 successor: the locked helper re-proves and verifies zero before any flagged launch.
    const { calls, options } = cutoverCallbacks(true);
    const s = await running055(t, options);
    script56(s, ['cutover_holders_active', 'success']);
    await offer56(s);
    s.world.shutdown = () => { s.world.stop(); s.world.run({ version: '0.55.9' }); return stoppedBody; };
    assert.deepEqual(await s.manager.applyPending(), { ok: true });
    assert.equal(s.manager.pinned().version, '0.56.0');
    assert.deepEqual(starts56(s), [false, true], 'one flagged launch only after helper-verified zero');
    assert.ok(s.recoverState.calls.some(call => call.action === 'cutover'));
    assert.deepEqual(calls.forceRetry, []);
  }
  { // Floor committed during the stop, no successor: the flagged launch
    // revalidates under the Go floor (candidate at the floor admits).
    const { calls, options } = cutoverCallbacks(true);
    const s = await running055(t, options);
    script56(s, ['cutover_holders_active', 'success']);
    await offer56(s);
    s.world.shutdown = () => { fs.writeFileSync(floorFile(s), '0.56\n');
      return { status: 202, body: { shutting_down: true, remaining: [] }, stop: true }; };
    assert.deepEqual(await s.manager.applyPending(), { ok: true });
    assert.equal(s.manager.pinned().version, '0.56.0');
    assert.deepEqual(starts56(s), [false, true]);
    assert.deepEqual(calls.forceRetry, []);
  }
});

test('cutover Yes: launch budget is the initial refusal, one flagged attempt, then one post-helper flagged retry', async t => {
  { // Still active after the flagged attempt: helper verifies zero, one more flagged attempt succeeds.
    const { calls, options } = cutoverCallbacks(true);
    const s = await running055(t, options);
    script56(s, ['cutover_holders_active', 'cutover_holders_active', 'success']);
    await offer56(s);
    assert.deepEqual(await s.manager.applyPending(), { ok: true });
    assert.equal(s.manager.pinned().version, '0.56.0');
    assert.deepEqual(starts56(s), [false, true, true]);
    assert.deepEqual(calls.forceRetry, []);
  }
  { // Flagged attempt surfaces records-unresolved: same single-consent ladder, no OK modal loop.
    const { calls, options } = cutoverCallbacks(true);
    const s = await running055(t, options);
    script56(s, ['cutover_holders_active', 'cutover_records_unresolved', 'success']);
    await offer56(s);
    assert.deepEqual(await s.manager.applyPending(), { ok: true });
    assert.equal(s.manager.pinned().version, '0.56.0');
    assert.deepEqual(starts56(s), [false, true, true]);
    assert.deepEqual(calls.notices, []);
  }
  { // Flagged attempt succeeds: the one permitted destructive launch, no helper needed.
    const { calls, options } = cutoverCallbacks(true);
    const s = await running055(t, options);
    script56(s, ['cutover_holders_active', 'success']);
    await offer56(s);
    assert.deepEqual(await s.manager.applyPending(), { ok: true });
    assert.equal(s.manager.pinned().version, '0.56.0');
    assert.deepEqual(starts56(s), [false, true]);
    assert.deepEqual(calls.notices, []);
  }
});

test('cutover OS refusal: the force-stop retry action carries sanitized CLI survivor diagnostics and then launches', async t => {
  const { calls, options } = cutoverCallbacks(true, true);
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  const runtime = await offer56(s);
  let cutoverAttempts = 0;
  s.recoverState.handler = async action => {
    if (action === 'inspect') return { ok: true, crossing: true };
    if (action === 'cutover') {
      cutoverAttempts++;
      if (cutoverAttempts < 3) {
        return { ok: false, crossing: true, sub_reason: 'termination_failed',
          survivors: [
            { pid: 8888, image: 'ws-mcp.exe', note: 'SECRET_NOTE' },
            { pid: 8889, image: 'has spaces.exe' },
            { pid: 'x', image: 'ws-mcp-dashboard.exe' },
          ] };
      }
      s.world.stop();
      return { ok: true, crossing: true };
    }
    return { ok: false, crossing: false, sub_reason: 'helper_failed' };
  };
  // Graceful HTTP hangs on the holders: the ladder escalates automatically.
  s.world.shutdown = () => ({ status: 409, body: { remaining: [{ id: 'cli-stdio', pid: 8888, error: 'still running' }] } });
  const answer = await s.manager.applyPending();
  assert.deepEqual(answer, { ok: true });
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.equal(calls.confirm, 1, 'one single consent for the whole ladder');
  assert.deepEqual(calls.notices, [], 'no OK-only modal dead end');
  assert.equal(calls.forceRetry.length, 1, 'exactly one OS-refusal action dialog');
  assert.equal(calls.forceRetry[0].subReason, 'termination_failed');
  assert.equal(calls.forceRetry[0].target, '0.56.0');
  assert.deepEqual(calls.forceRetry[0].survivors, [{ pid: 8888, image: 'ws-mcp.exe' }],
    'only pid + sanitized basename image survive; the CLI ws-mcp.exe survivor is named, hostile rows drop');
  assert.ok(s.logs.includes('cutover force-stop retry confirmed'));
  assert.equal(s.logs.join('\n').includes('SECRET'), false);
  assert.deepEqual(starts56(s), [false, true]);
  assert.equal(s.manager.runtimeUpdateState().pending, null, 'pending consumed by the successful apply');
});

test('cutover hung HTTP: graceful stall escalates to the helper and auto-launches with no extra dialog', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  // /shutdown/all accepts but the daemon never exits (hung predecessor).
  s.world.shutdown = () => ({ status: 202, body: { shutting_down: true, remaining: [] }, stop: false });
  const answer = await s.manager.applyPending();
  assert.deepEqual(answer, { ok: true }, 'default synthetic helper verifies zero and the flagged launch proceeds');
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.equal(calls.confirm, 1);
  assert.deepEqual(calls.forceRetry, [], 'no OS-refusal dialog when the helper succeeds');
  assert.deepEqual(calls.notices, []);
  assert.deepEqual(starts56(s), [false, true]);
  assert.ok(s.recoverState.calls.some(call => call.action === 'cutover'));
});

function script57(s, actions) {
  let index = 0;
  s.cutoverStarts = [];
  s.world.onStart = ctx => {
    const meta = cutoverMeta(ctx);
    s.cutoverStarts.push([meta.version, ctx.args.includes('--cutover-stop-holders')]);
    if (meta.version !== '0.57.0') {
      const result = s.world.startPackage(ctx);
      return { ...result, stdout: JSON.stringify({ outcome: 'started', pid: s.world.daemon.pid,
        port: s.world.daemon.port, version: s.world.daemon.version }) + '\n' };
    }
    const action = actions[Math.min(index++, actions.length - 1)];
    if (action === 'success') {
      const result = s.world.startPackage(ctx);
      return { ...result, stdout: JSON.stringify({ outcome: 'started', pid: s.world.daemon.pid,
        port: s.world.daemon.port, version: s.world.daemon.version }) + '\n' };
    }
    return { code: 0, stdout: JSON.stringify({ outcome: 'unavailable', port: 0, pid: 0,
      version: '0.57.0', error: 'cutover refused', reason: action,
      sub_reason: 'holders_active', floor: '0.56' }) + '\n' };
  };
}

test('cutover dynamic minor: 0.56 -> 0.57 stops gracefully then launches flagged through the same single consent', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = setup(t, { manager: options });
  s.stage('0.56.1');
  assert.equal((await s.manager.connect()).version, '0.56.1');
  script57(s, ['cutover_holders_active', 'success']);
  const runtime = s.stage('0.57.0');
  s.offer(runtime);
  await s.manager.checkForUpdate();
  assert.equal(s.manager.runtimeUpdateState().pending.version, '0.57.0');
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  assert.equal(s.manager.pinned().version, '0.57.0');
  assert.equal(calls.confirm, 1, 'one consent, decided by the dynamic candidate minor');
  assert.deepEqual(calls.notices, []);
  assert.deepEqual(calls.forceRetry, []);
  assert.deepEqual(s.cutoverStarts, [['0.57.0', false], ['0.57.0', true]]);
  assert.ok(s.recoverState.calls.some(call => call.action === 'inspect' && call.candidate === '0.57.0'),
    'the helper inspected for the 0.57 candidate, never a hardcoded 0.56 pair');
  assert.equal(s.recoverState.calls.some(call => call.action === 'cutover'), false,
    'the verified 0.56 predecessor stopped gracefully, so no helper force-stop was needed');
  assert.equal(shutdownAll(s), 1, 'dynamic _cutoverFullStop sends the graceful POST /shutdown/all to the 0.56 predecessor before any force');
});

test('cutover dynamic winner: a late 0.57 winner during consent attaches with no kill and no helper cutover', async t => {
  let s;
  const { calls, options } = cutoverCallbacks(() => { s.world.run({ version: '0.57.0' }); return false; });
  s = setup(t, { manager: options });
  s.stage('0.56.1');
  assert.equal((await s.manager.connect()).version, '0.56.1');
  script57(s, ['cutover_holders_active', 'success']);
  const runtime = s.stage('0.57.0');
  s.offer(runtime);
  await s.manager.checkForUpdate();
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  assert.equal(s.manager.pinned().version, '0.57.0');
  assert.equal(shutdownAll(s), 0);
  assert.equal(s.recoverState.calls.some(call => call.action === 'cutover'), false, 'a same-or-newer winner is never force-stopped');
  assert.deepEqual(calls.forceRetry, []);
});

test('cutover fullStop dynamic: callerVersion decides the prior minor and the effective floor', async t => {
  const s = setup(t);
  const fakeDaemon = version => ({ version, calls: 0,
    async fullStop() { this.calls++; return { kind: 'stopped' }; },
    async shutdown() {},
    async waitStopped() { return true; },
    async successor() { return null; },
    equals(other) { return other === this; } });
  const lifecycleFor = (floor, daemon, floorWithEvidence = null) => ({
    floor: async () => (typeof floor === 'function' ? floor() : floor),
    ...(floorWithEvidence ? { floorWithEvidence } : {}),
    discover: async () => daemon,
  });
  // 0.56 predecessor, floor at 0.56, caller 0.57: the graceful stop runs.
  const prior = fakeDaemon('0.56.1');
  const stopped = await s.manager.fullStop({
    daemon: prior, lifecycle: lifecycleFor(lkg.Floor.at(0, 56), prior), callerVersion: '0.57.0' });
  assert.equal(stopped.kind, 'stopped');
  assert.equal(stopped.exited, true);
  assert.equal(prior.calls, 1, 'graceful POST reached the 0.56 predecessor');
  // A same-minor daemon is never the expected prior.
  const same = fakeDaemon('0.57.0');
  const refusedSame = await s.manager.fullStop({
    daemon: same, lifecycle: lifecycleFor(lkg.Floor.ABSENT, same), callerVersion: '0.57.0' });
  assert.equal(refusedSame.kind, 'changed');
  assert.match(refusedSame.message, /not the expected previous version/);
  assert.equal(same.calls, 0);
  // Floor already at the caller: no fresh crossing, nothing stopped.
  const prior2 = fakeDaemon('0.56.1');
  const refusedFloor = await s.manager.fullStop({
    daemon: prior2, lifecycle: lifecycleFor(lkg.Floor.at(0, 57), prior2), callerVersion: '0.57.0' });
  assert.equal(refusedFloor.kind, 'changed');
  assert.equal(prior2.calls, 0);
  // An unreadable local floor upgrades only on trusted evidence.
  const prior3 = fakeDaemon('0.56.1');
  const upgraded = await s.manager.fullStop({ daemon: prior3, callerVersion: '0.57.0',
    lifecycle: lifecycleFor(lkg.Floor.UNREADABLE, prior3, async () => lkg.Floor.at(0, 56)) });
  assert.equal(upgraded.kind, 'stopped');
  assert.equal(prior3.calls, 1);
  const prior4 = fakeDaemon('0.56.1');
  const unknown = await s.manager.fullStop({ daemon: prior4, callerVersion: '0.57.0',
    lifecycle: lifecycleFor(lkg.Floor.UNREADABLE, prior4, async () => lkg.Floor.UNREADABLE) });
  assert.equal(unknown.kind, 'changed');
  assert.equal(prior4.calls, 0);
});

test('cutover force dialog: only termination_failed qualifies; other helper failures abort typed with no dialog', async t => {
  for (const subReason of ['helper_failed', 'stage_failed', 'lock_unavailable', 'survivors_present']) {
    const { calls, options } = cutoverCallbacks(true, true);
    const s = await running055(t, options);
    script56(s, ['cutover_holders_active', 'success']);
    await offer56(s);
    s.recoverState.handler = async action => (action === 'cutover'
      ? { ok: false, crossing: true, sub_reason: subReason, survivors: [{ pid: 4242, image: 'ws-mcp.exe' }] }
      : { ok: true, crossing: true });
    s.world.shutdown = () => ({ status: 409, body: { remaining: [{ id: 'holder-a', pid: 4242, error: 'still running' }] } });
    const answer = await s.manager.applyPending();
    assert.equal(answer.ok, false, subReason);
    assert.match(answer.error, /could not be stopped automatically/, subReason);
    assert.deepEqual(calls.forceRetry, [], `${subReason}: no OS-refusal dialog`);
    assert.deepEqual(starts56(s), [false], subReason);
    assert.equal(s.manager.pinned().version, '0.55.1', subReason);
    assert.equal(s.recoverState.calls.filter(call => call.action === 'cutover').length, 2,
      `${subReason}: exactly the two bounded automatic attempts, no post-dialog third`);
  }
});

test('cutover force dialog: a floor advanced during the prompt is never re-forced', async t => {
  let s;
  const { calls, options } = cutoverCallbacks(true, () => {
    fs.writeFileSync(floorFile(s), '0.56\n');
    return true;
  });
  s = await running055(t, options);
  script56(s, ['cutover_holders_active', 'success']);
  await offer56(s);
  s.recoverState.handler = async action => (action === 'cutover'
    ? { ok: false, crossing: true, sub_reason: 'termination_failed', survivors: [{ pid: 501, image: 'ws-mcp.exe' }] }
    : { ok: true, crossing: true });
  s.world.shutdown = () => ({ status: 409, body: { remaining: [{ id: 'holder-a', pid: 501, error: 'unknown holder' }] } });
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.equal(calls.forceRetry.length, 1, 'termination_failed qualifies for the dialog');
  assert.equal(s.recoverState.calls.filter(call => call.action === 'cutover').length, 2,
    'no post-dialog helper attempt after the floor advanced');
  assert.deepEqual(starts56(s), [false], 'never launches flagged on stale consent');
  assert.ok(s.logs.includes('cutover aborted (reason=state-changed-after-stop sub_reason=termination_failed)'));
});

test('cutover hung predecessor: confirmed crossing + unavailable start routes promptly to the helper on consent', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = await running055(t, options);
  await offer56(s);
  const events = [];
  s.cutoverStarts = [];
  s.world.onStart = ctx => {
    const meta = cutoverMeta(ctx);
    s.cutoverStarts.push([meta.version, ctx.args.includes('--cutover-stop-holders')]);
    if (meta.version === '0.56.0') {
      if (ctx.args.includes('--cutover-stop-holders')) {
        events.push('flagged-launch');
        const result = s.world.startPackage(ctx);
        return { ...result, stdout: JSON.stringify({ outcome: 'started', pid: s.world.daemon.pid, port: s.world.daemon.port, version: s.world.daemon.version }) + '\n' };
      }
      events.push('unflagged-launch');
      return { code: 0, stdout: JSON.stringify({ outcome: 'unavailable', port: 0, pid: 0, version: '0.56.0', error: 'starter lock unavailable' }) + '\n' };
    }
    events.push('lkg-launch');
    return { code: 1, stderr: 'LKG cannot start' };
  };
  s.recoverState.handler = async action => {
    if (action === 'cutover') { events.push('helper-cutover'); s.world.stop(); return { ok: true, crossing: true }; }
    return { ok: true, crossing: true };
  };
  // Hung predecessor: the endpoint record remains, health no longer answers.
  s.world.daemon = null;
  const answer = await s.manager.applyPending();
  assert.deepEqual(answer, { ok: true });
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.equal(calls.confirm, 1, 'single consent');
  assert.deepEqual(calls.forceRetry, []);
  assert.deepEqual(starts56(s), [false, true]);
  assert.ok(events.indexOf('helper-cutover') > events.indexOf('unflagged-launch'));
  assert.ok(events.indexOf('helper-cutover') < events.indexOf('flagged-launch'),
    'the helper runs before the flagged launch; no doomed flagged attempt first');
  assert.equal(events.filter(event => event === 'flagged-launch').length, 1);
});

test('cutover hung predecessor: an unrelated launch failure never triggers consent or the helper', async t => {
  const { calls, options } = cutoverCallbacks(true, true);
  const s = await running055(t, options);
  await offer56(s);
  s.world.daemon = null;
  s.recoverState.handler = async () => ({ ok: true, crossing: true });
  const lifecycle = s.manager._lifecycle.bind(s.manager);
  s.manager._lifecycle = (...args) => {
    const lc = lifecycle(...args);
    lc.stageRef = () => { throw new Error('synthetic stage reference failed'); };
    return lc;
  };
  const answer = await s.manager.applyPending();
  assert.equal(answer.ok, false);
  assert.match(answer.error, /synthetic stage reference failed/);
  assert.equal(calls.confirm, 0, 'no consent prompt for an unrelated failure');
  assert.deepEqual(calls.forceRetry, []);
  assert.equal(s.recoverState.calls.some(call => call.action === 'cutover'), false,
    'the helper never acts on an unrelated failure');
});

test('a started candidate quarantine_path reaches connect diagnostics without logging the path', async t => {
  const s = setup(t);
  s.world.onStart = ctx => {
    const result = s.world.startPackage(ctx);
    const daemon = s.world.daemon;
    return { ...result, stdout: JSON.stringify({ outcome: 'started', pid: daemon.pid, port: daemon.port,
      version: daemon.version, quarantine_path: '/state/quarantine/y', evil: 'SECRET' }) + '\n' };
  };
  const result = await s.manager.connect();
  assert.equal(result.quarantine_path, '/state/quarantine/y');
  assert.ok(s.logs.includes('daemon starter quarantine_path present'));
  assert.equal(s.logs.join('\n').includes('/state/quarantine/y'), false, 'path text is never logged');
  assert.equal(s.logs.join('\n').includes('SECRET'), false);
});

test('same-minor runtime update (0.56.0 -> 0.56.1) is ordinary replacement: no consent, no helper kill, no shutdown', async t => {
  const { calls, options } = cutoverCallbacks(true);
  const s = setup(t, { manager: options });
  s.stage('0.56.0');
  assert.equal((await s.manager.connect()).version, '0.56.0');
  const runtime = s.stage('0.56.1');
  s.offer(runtime);
  await s.manager.checkForUpdate();
  assert.deepEqual(await s.manager.applyPending(), { ok: true });
  assert.equal(s.manager.pinned().version, '0.56.1');
  assert.equal(calls.confirm, 0, 'same-minor reload never prompts cutover consent');
  assert.deepEqual(calls.forceRetry, []);
  assert.equal(s.recoverState.calls.some(call => call.action === 'cutover'), false, 'same-minor isolation: the helper never kills');
  assert.equal(shutdownAll(s), 0, 'same-minor handover never sends /shutdown/all');
  assert.deepEqual(startVersions(s), ['0.56.0', '0.56.1']);
});

// ---- guided remote-lock rescue (runtime leaf) ------------------------------

const RESCUE_HASH = 'b'.repeat(64);

function pinFakeDaemon(s, daemon) {
  s.manager._pinned = { daemon, url: 'http://127.0.0.1:41000/', origin: 'http://127.0.0.1:41000',
    version: daemon.version, source: 'bundled' };
}

function rescueDaemon(options = {}) {
  const calls = { inspect: 0, resume: 0, wait: 0, successor: 0, healthy: 0 };
  const queue = Array.isArray(options.healthy) ? [...options.healthy] : null;
  const daemon = {
    version: options.version || '0.56.0-canary.4',
    endpoint: { pid: 4242, port: 41000 },
    calls,
    async fullStop() {
      const outcome = { kind: 'incomplete', remaining: options.remaining ?? 6,
        remainingItems: options.remainingItems || [] };
      Object.defineProperty(outcome, 'rescueSource', { value: [{ lockDomain: 'SECRET_DOMAIN' }], enumerable: false });
      return outcome;
    },
    async inspectRemoteRescue(outcome, opts) {
      calls.inspect++;
      calls.inspectArgs = [outcome, opts];
      return options.inspect ? options.inspect(outcome, opts) : options.plan;
    },
    async resumeRemoteRescue(plan, opts) {
      calls.resume++;
      calls.resumeArgs = [plan, opts];
      return options.resume ? options.resume(plan, opts) : (options.resumed || { kind: 'stopped' });
    },
    async shutdown(meta) { calls.shutdown = meta; },
    async waitStopped() { calls.wait++; return true; },
    async successor() { calls.successor++; return null; },
    async isHealthy() { calls.healthy++; return queue ? (queue.shift() ?? true) : options.healthy !== false; },
    equals(other) { return other === daemon; },
  };
  return daemon;
}

function modernRescuePlan(overrides = {}) {
  return Object.freeze({ version: '0.56.0-canary.4', legacy: false, count: 6,
    profiles: ['builder-1', 'offload2', 'builder-3', 'offload4', 'builder-5', 'offload6',
      'SECRET bad/profile', 'local', 'SECRET PROFILE VALUE'],
    domains: ['SECRET_DOMAIN'], holderIds: ['SECRET_HOLDER'], entries: [], residuals: [], ownerProof: null, ...overrides });
}

// The real two-blocker legacy plan shape production builds: sorted
// domains/holderIds/profiles and identity-only entries
// {domain, profile, reason, holderId} - never history fields, which
// the current-view check does not consult. Frozen exactly as
// freezePlan freezes a fresh inspect result.
const RESCUE_DOMAINS = ['11111111-1111-4111-8111-111111111111', '22222222-2222-4222-8222-222222222222'];
function legacyRescuePlan(version = '0.55.12', overrides = {}) {
  const core = version.replace(/[-+].*$/, '');
  return freezePlan({ version, legacy: true, count: 2, profiles: ['builder-1', 'offload2'],
    domains: [...RESCUE_DOMAINS], holderIds: ['gc-fail1', 'gc-pass1'],
    entries: [
      { domain: RESCUE_DOMAINS[0], profile: 'builder-1', reason: 'not_durably_recorded', holderId: 'gc-pass1' },
      { domain: RESCUE_DOMAINS[1], profile: 'offload2', reason: 'not_acknowledged', holderId: 'gc-fail1' },
    ], residuals: [],
    ownerProof: { pid: 4242, version: core, content_hash: RESCUE_HASH }, ...overrides });
}

function cutoverLifecycle(daemon) {
  return { floor: async () => lkg.Floor.ABSENT, discover: async () => daemon };
}

test('ordinary Full Quit rescue: modern 409 shows a bounded safe prompt, resumes on Continue, and reports stopped', async t => {
  const prompts = [];
  const s = setup(t, { manager: { confirmRemoteLockRescue: async prompt => { prompts.push(prompt); return true; } } });
  const plan = modernRescuePlan();
  const daemon = rescueDaemon({ plan });
  pinFakeDaemon(s, daemon);
  s.logs.length = 0;
  const outcome = await s.manager.fullStop({ confirmRemoteLockRescue: async prompt => { prompts.push(prompt); return true; } });
  assert.deepEqual(outcome, { kind: 'stopped', exited: true, successor: null, message: null });
  assert.equal(daemon.calls.inspect, 1);
  assert.equal(daemon.calls.inspectArgs[1].legacyCutover, false);
  assert.equal(daemon.calls.inspectArgs[0].rescueSource.length, 1, 'inspect receives the ORIGINAL outcome');
  assert.equal(daemon.calls.resume, 1);
  assert.deepEqual(daemon.calls.resumeArgs[1], { legacyCutover: false, callerVersion: null });
  assert.equal(daemon.calls.resumeArgs[0], plan);
  assert.equal(daemon.calls.healthy, 2, 'pin/daemon revalidated before and after consent');
  assert.equal(daemon.calls.wait, 1);
  assert.equal(prompts.length, 1);
  const prompt = prompts[0];
  assert.equal(Object.isFrozen(prompt), true);
  assert.equal(prompt.legacy, false);
  assert.equal(prompt.count, 6);
  assert.deepEqual(prompt.profiles, ['builder-1', 'offload2', 'builder-3', 'offload4', 'builder-5']);
  assert.equal(prompt.more, 1);
  assert.match(prompt.message, /^6 remote job records could not be verified as finished\./);
  assert.match(prompt.message, /Profiles: builder-1, offload2, builder-3, offload4, builder-5 and 1 more\./);
  assert.ok(prompt.message.endsWith('Unverified remote work may still be running.'));
  assert.ok(prompt.message.endsWith('Continuing will stop the background service without confirming remote cleanup. Unverified remote work may still be running.'));
  assert.equal(prompt.message.includes('attempt the upgrade'), false, 'modern prompt promises no upgrade');
  for (const text of [prompt.message, s.logs.join('\n')]) {
    assert.equal(text.includes('SECRET_DOMAIN'), false);
    assert.equal(text.includes('SECRET_HOLDER'), false);
    assert.equal(text.includes('bad/profile'), false);
    assert.equal(text.includes('local'), false);
    assert.equal(text.includes('SECRET_PROFILE_VALUE'), false);
  }
  for (const line of ['remote-lock rescue warning shown', 'remote-lock rescue confirmed',
    'remote-lock rescue resume requested', 'full-stop outcome (kind=stopped exited=true successorProbe=unknown)']) {
    assert.ok(s.logs.includes(line), line);
  }
});

test('ordinary Full Quit rescue: Cancel, default, throw and headless refuse without resuming; pin/daemon revalidation fails closed', async t => {
  for (const [label, answer, inspect] of [
    ['cancel', () => false, true], ['null', () => null, true], ['throw', () => { throw new Error('SECRET_ERROR'); }, true],
  ]) {
    const s = setup(t);
    const daemon = rescueDaemon({ plan: modernRescuePlan() });
    pinFakeDaemon(s, daemon);
    const outcome = await s.manager.fullStop({ confirmRemoteLockRescue: async () => answer() });
    assert.equal(outcome.kind, 'incomplete', label);
    assert.equal(daemon.calls.inspect, 1, label);
    assert.equal(daemon.calls.resume, 0, label);
    assert.ok(s.logs.includes('remote-lock rescue warning shown'), label);
    assert.ok(s.logs.includes('remote-lock rescue cancelled'), label);
    assert.equal(s.logs.join('\n').includes('SECRET_ERROR'), false, label);
  }
  {
    const s = setup(t);
    const daemon = rescueDaemon({ plan: modernRescuePlan() });
    pinFakeDaemon(s, daemon);
    const outcome = await s.manager.fullStop();
    assert.equal(outcome.kind, 'incomplete');
    assert.equal(daemon.calls.inspect, 0, 'no dialog callback means no inspection');
    assert.ok(s.logs.includes('remote-lock rescue cancelled'));
    assert.equal(s.logs.includes('remote-lock rescue warning shown'), false);
  }
  {
    const s = setup(t);
    const daemon = rescueDaemon({ plan: modernRescuePlan(), healthy: false });
    pinFakeDaemon(s, daemon);
    let asked = 0;
    const outcome = await s.manager.fullStop({ confirmRemoteLockRescue: async () => { asked++; return true; } });
    assert.equal(outcome.kind, 'incomplete');
    assert.equal(asked, 0);
    assert.equal(daemon.calls.inspect, 1, 'inspection is read-only before the pre-consent revalidation');
    assert.ok(s.logs.includes('remote-lock rescue revalidation failed (phase=before)'));
  }
  {
    const s = setup(t);
    const daemon = rescueDaemon({ plan: modernRescuePlan(), healthy: [true, false] });
    pinFakeDaemon(s, daemon);
    let asked = 0;
    const outcome = await s.manager.fullStop({ confirmRemoteLockRescue: async () => { asked++; return true; } });
    assert.equal(outcome.kind, 'incomplete');
    assert.equal(asked, 1);
    assert.equal(daemon.calls.resume, 0, 'revalidation failure after consent never resumes');
    assert.ok(s.logs.includes('remote-lock rescue revalidation failed (phase=after)'));
  }
  {
    const s = setup(t);
    const daemon = rescueDaemon({ plan: modernRescuePlan() });
    pinFakeDaemon(s, daemon);
    const outcome = await s.manager.fullStop({ confirmRemoteLockRescue: async () => { s.manager._pinned = null; return true; } });
    assert.equal(outcome.kind, 'incomplete');
    assert.equal(daemon.calls.resume, 0, 'a changed pin after consent stops the rescue');
  }
});

test('legacy ordinary Full Quit is never rescued; legacy explicit cutover uses the direct stop and never the rescue dance', async t => {
  {
    const s = setup(t);
    const daemon = rescueDaemon({ version: '0.55.12',
      inspect: (outcome, opts) => opts.legacyCutover ? legacyRescuePlan() : null });
    pinFakeDaemon(s, daemon);
    let asked = 0;
    const outcome = await s.manager.fullStop({ confirmRemoteLockRescue: async () => { asked++; return true; } });
    assert.equal(outcome.kind, 'incomplete');
    assert.equal(asked, 0, 'legacy ordinary Full Quit never shows the rescue modal');
    assert.equal(daemon.calls.inspect, 1);
    assert.deepEqual(daemon.calls.inspectArgs[1], { legacyCutover: false });
    assert.equal(daemon.calls.resume, 0);
  }
  for (const [label, version, plan, callerVersion, resumed] of [
    ['dev', '0.55.13-dev', legacyRescuePlan('0.55.13-dev'), '0.56.0-canary.4',
      { kind: 'stopped', rescuedLegacy: true, rescueOwnerProof: { pid: 4242, version: '0.55.13', content_hash: RESCUE_HASH } }],
    ['invalid proof', '0.55.13-dev', legacyRescuePlan('0.55.13-dev', { ownerProof: { pid: 4242, version: '0.55.13-dev', content_hash: RESCUE_HASH } }), '0.56.0',
      { kind: 'stopped', rescuedLegacy: true, rescueOwnerProof: { pid: 4242, version: '0.55.13', content_hash: RESCUE_HASH } }],
    ['invalid callerVersion', '0.55.12', legacyRescuePlan(), 'not-a-version',
      { kind: 'stopped', rescuedLegacy: true, rescueOwnerProof: { pid: 4242, version: '0.55.12', content_hash: RESCUE_HASH } }],
    ['mismatched resume proof', '0.55.12', legacyRescuePlan(), '0.56.0',
      { kind: 'stopped', rescuedLegacy: true, rescueOwnerProof: { pid: 4243, version: '0.55.12', content_hash: RESCUE_HASH } }],
  ]) {
    const prompts = [];
    const s = setup(t, { manager: { confirmRemoteLockRescue: async prompt => { prompts.push(prompt); return true; } } });
    const daemon = rescueDaemon({ version, plan,
      inspect: (outcome, opts) => opts.legacyCutover ? plan : null,
      resumed });
    s.logs.length = 0;
    const outcome = await s.manager.fullStop({ daemon, lifecycle: cutoverLifecycle(daemon), callerVersion });
    // Cutover never consults the rescue plan/proof matrix: the direct
    // stop runs /shutdown/all, then the /shutdown upgrade fallback
    // (the fake's waitStopped already reports exited), and no rescue
    // authority fields are ever inferred from a would-be resume.
    assert.deepEqual(outcome, { kind: 'stopped', exited: true, successor: null, message: null }, label);
    assert.equal(outcome.rescuedLegacy, undefined, label);
    assert.equal(outcome.rescueOwnerProof, undefined, label);
    assert.equal(outcome.cutoverOwnerProof, undefined,
      `${label}: the fake health carries no content hash, so no proof is invented`);
    assert.equal(daemon.calls.resume, 0, label);
    assert.equal(daemon.calls.inspect, 0, label);
    assert.deepEqual(daemon.calls.shutdown, { callerVersion, intent: 'upgrade' }, label);
    assert.equal(prompts.length, 0, `${label}: no second rescue modal on cutover`);
    assert.ok(s.logs.includes('cutover direct stop step=shutdown-all result=incomplete'), label);
    assert.ok(s.logs.includes('cutover direct stop step=shutdown-upgrade result=accepted'), label);
    assert.equal(s.logs.some(line => line.includes('remote-lock rescue')), false, label);
    assert.equal(s.logs.join('\n').includes(RESCUE_HASH), false, `${label}: the plan/proof is never logged`);
  }
});

test('rescue evidence logs: a replaced 409 keeps its sanitized profile/reason records once; an unchanged refusal is not duplicated', async t => {
  const items = [
    { id: 'gc-pass1', lock_profile: 'builder-1', remote_unverified_terminal: true,
      error: 'the locked job\'s containment domain is not proven empty: remote profile "builder-1" cleanup is not durably recorded',
      session: { kind: 'exec', cancel_token: 'SECRET_SESSION_TOKEN', cancel_address: 'SECRET_SESSION_ADDRESS' } },
    { id: 'gc-fail1', lock_profile: 'offload2', remote_unverified_terminal: true,
      error: 'the locked job\'s containment domain is not proven empty: remote profile "offload2" cleanup has not been acknowledged',
      session: { kind: 'exec', cancel_token: 'SECRET_SESSION_TOKEN' } },
  ];
  const countLines = (logs, prefix) => logs.filter(line => line.startsWith(prefix)).length;
  { // Continue: resume replaces the outcome with stopped, yet the
    // original 409 records survive exactly once in the shell log.
    const s = setup(t, { manager: { confirmRemoteLockRescue: async () => true } });
    const daemon = rescueDaemon({ plan: modernRescuePlan(), remaining: 2, remainingItems: items });
    pinFakeDaemon(s, daemon);
    s.logs.length = 0;
    const outcome = await s.manager.fullStop({ confirmRemoteLockRescue: async () => true });
    assert.deepEqual(outcome, { kind: 'stopped', exited: true, successor: null, message: null });
    const logs = s.logs.join('\n');
    assert.equal(countLines(s.logs, 'full-stop remaining '), 2, 'one record per original 409 item');
    assert.equal(countLines(s.logs, 'full-stop incomplete:'), 1, 'the original summary is logged once');
    assert.ok(logs.includes('"lockProfile":"builder-1"'));
    assert.ok(logs.includes('cleanup is not durably recorded'));
    assert.ok(logs.includes('"lockProfile":"offload2"'));
    assert.ok(logs.includes('cleanup has not been acknowledged'));
    assert.equal(logs.includes('SECRET_SESSION_TOKEN'), false);
    assert.equal(logs.includes('SECRET_SESSION_ADDRESS'), false);
    assert.equal(logs.includes('cancel_token'), false);
    assert.equal(/"session"/.test(logs), false);
  }
  { // Cancel: the outcome is unchanged, so its records appear once only.
    const s = setup(t);
    const daemon = rescueDaemon({ plan: modernRescuePlan(), remaining: 2, remainingItems: items });
    pinFakeDaemon(s, daemon);
    s.logs.length = 0;
    const outcome = await s.manager.fullStop({ confirmRemoteLockRescue: async () => false });
    assert.equal(outcome.kind, 'incomplete');
    assert.equal(daemon.calls.resume, 0);
    assert.equal(countLines(s.logs, 'full-stop remaining '), 2);
    assert.equal(countLines(s.logs, 'full-stop incomplete:'), 1, 'no duplicate summary on an unchanged refusal');
    assert.equal(s.logs.join('\n').includes('SECRET_SESSION_TOKEN'), false);
  }
});

test('legacy explicit cutover direct stop: no rescue authority is ever inferred from a would-be resume', async t => {
  for (const resumed of [
    { kind: 'stopped' },
    { kind: 'stopped', rescueOwnerProof: { pid: 4242, version: '0.55.12', content_hash: RESCUE_HASH } },
    { kind: 'stopped', rescuedLegacy: true, rescueOwnerProof: { pid: 4242, version: '0.55.12', content_hash: RESCUE_HASH } },
  ]) {
    // Whatever a resume would have returned is irrelevant: cutover
    // never inspects or resumes a rescue plan. The direct stop's own
    // /shutdown upgrade fallback is the only stop after the 409.
    const prompts = [];
    const s = setup(t, { manager: { confirmRemoteLockRescue: async prompt => { prompts.push(prompt); return true; } } });
    const daemon = rescueDaemon({ version: '0.55.12', plan: legacyRescuePlan('0.55.12'), resumed });
    s.logs.length = 0;
    const outcome = await s.manager.fullStop({ daemon, lifecycle: cutoverLifecycle(daemon), callerVersion: '0.56.0' });
    assert.deepEqual(outcome, { kind: 'stopped', exited: true, successor: null, message: null });
    assert.equal(outcome.rescuedLegacy, undefined);
    assert.equal(outcome.rescueOwnerProof, undefined);
    assert.equal(outcome.rescueRecheckStopped, undefined);
    assert.equal(daemon.calls.inspect, 0);
    assert.equal(daemon.calls.resume, 0);
    assert.deepEqual(daemon.calls.shutdown, { callerVersion: '0.56.0', intent: 'upgrade' });
    assert.equal(prompts.length, 0, 'no rescue modal on the cutover path');
    assert.equal(s.logs.join('\n').includes(RESCUE_HASH), false);
    assert.equal(s.logs.some(line => line.includes('remote-lock rescue')), false);
  }
});

// ---- successor probe timing (bounded poll per the external-client count) ---

// A pinned fake daemon whose stop answer is `stopAnswer` and whose
// successor record appears `appearAfterMs` after the confirmed exit (null:
// never). Each successor read is timed relative to that exit. exitDelayMs
// advances the fake clock inside waitStopped (a slow exit); onRead(index)
// runs before each read answers and may throw or step the clock.
function successorDaemon(s, { stopAnswer = { kind: 'stopped' }, appearAfterMs = null, version = '0.57.1', exitDelayMs = 0, onRead = null } = {}) {
  const calls = { stop: 0, wait: 0, reads: [], exitAt: null };
  const daemon = {
    version: '0.57.0',
    endpoint: { pid: 4343, port: 41001 },
    calls,
    async fullStop() { calls.stop++; return typeof stopAnswer === 'function' ? stopAnswer() : { ...stopAnswer }; },
    async waitStopped() { calls.wait++; if (exitDelayMs) s.clock.advance(exitDelayMs); calls.exitAt = s.clock.now(); return true; },
    async successor() {
      const since = s.clock.now() - calls.exitAt;
      calls.reads.push(since);
      if (onRead) onRead(calls.reads.length - 1);
      return appearAfterMs !== null && since >= appearAfterMs ? { version } : null;
    },
    async isHealthy() { return true; },
    equals(other) { return other === daemon; },
  };
  return daemon;
}

function probeModes(s) {
  return s.logs.flatMap(line => {
    const match = /^full-stop outcome \(.* successorProbe=(\w+)\)$/.exec(line);
    return match ? [match[1]] : [];
  });
}

test('Full Quit with external launcher clients polls until a late successor appears', async t => {
  const s = setup(t);
  const daemon = successorDaemon(s, { stopAnswer: { kind: 'stopped', proxySessions: 2 }, appearAfterMs: 4000 });
  pinFakeDaemon(s, daemon);
  s.logs.length = 0;
  const outcome = await s.manager.fullStop();
  assert.equal(outcome.kind, 'stopped');
  assert.equal(outcome.exited, true);
  assert.deepEqual(outcome.successor, { version: '0.57.1' });
  assert.match(outcome.message, /new, empty background service \(version 0\.57\.1\)/);
  // One read per second from the confirmed exit, stopping at the first hit.
  assert.deepEqual(daemon.calls.reads, [1000, 2000, 3000, 4000]);
  assert.deepEqual(probeModes(s), ['polled']);
  assert.equal(s.logs.some(line => /proxy|sessions=2/i.test(line)), false, 'the raw count is never logged');
});

test('Full Quit with external launcher clients and no successor ends at the bounded window', async t => {
  const s = setup(t);
  const daemon = successorDaemon(s, { stopAnswer: { kind: 'stopped', proxySessions: 1 } });
  pinFakeDaemon(s, daemon);
  s.logs.length = 0;
  const outcome = await s.manager.fullStop();
  assert.deepEqual(outcome, { kind: 'stopped', exited: true, successor: null, message: null });
  assert.equal(daemon.calls.reads.length, 25);
  assert.equal(daemon.calls.reads.at(-1), 25000);
  assert.ok(s.clock.now() - daemon.calls.exitAt <= 25000, 'never past the window');
  assert.deepEqual(probeModes(s), ['polled']);
});

test('Full Quit without a trustworthy external-client count keeps the single short probe', async t => {
  const cases = [
    ['no clients', { kind: 'stopped', proxySessions: 0 }, 'short'],
    ['older daemon without the field', { kind: 'stopped' }, 'unknown'],
    ['malformed string', { kind: 'stopped', proxySessions: '3' }, 'unknown'],
    ['malformed negative', { kind: 'stopped', proxySessions: -1 }, 'unknown'],
    ['malformed fraction', { kind: 'stopped', proxySessions: 1.5 }, 'unknown'],
  ];
  for (const [label, stopAnswer, mode] of cases) {
    const s = setup(t);
    // The successor appears after +3 s: the short probe at +1.5 s misses it.
    const daemon = successorDaemon(s, { stopAnswer, appearAfterMs: 3000 });
    pinFakeDaemon(s, daemon);
    s.logs.length = 0;
    const outcome = await s.manager.fullStop();
    assert.deepEqual(outcome, { kind: 'stopped', exited: true, successor: null, message: null }, label);
    assert.deepEqual(daemon.calls.reads, [1500], label);
    assert.deepEqual(probeModes(s), [mode], label);
  }
});

test('Full Quit successor poll window starts at the confirmed exit, not at the stop request', async t => {
  const s = setup(t);
  // The exit takes 15 s to confirm; the 25 s window still runs in full after it.
  const daemon = successorDaemon(s, { stopAnswer: { kind: 'stopped', proxySessions: 1 }, exitDelayMs: 15000 });
  pinFakeDaemon(s, daemon);
  const outcome = await s.manager.fullStop();
  assert.equal(outcome.successor, null);
  assert.equal(daemon.calls.reads.length, 25);
  assert.equal(daemon.calls.reads.at(-1), 25000);
});

test('Full Quit successor probes treat a throwing successor read as no successor', async t => {
  // Polled: two failed reads, then the successor is still found and reported.
  const s = setup(t);
  const polled = successorDaemon(s, { stopAnswer: { kind: 'stopped', proxySessions: 1 }, appearAfterMs: 3000,
    onRead: index => { if (index < 2) throw new Error('endpoint read failed'); } });
  pinFakeDaemon(s, polled);
  s.logs.length = 0;
  const found = await s.manager.fullStop();
  assert.equal(found.kind, 'stopped');
  assert.deepEqual(found.successor, { version: '0.57.1' });
  assert.deepEqual(polled.calls.reads, [1000, 2000, 3000]);
  assert.deepEqual(probeModes(s), ['polled']);
  // Short: the single read throws; the stop still reports a clean exit.
  const s2 = setup(t);
  const short = successorDaemon(s2, { stopAnswer: { kind: 'stopped', proxySessions: 0 }, appearAfterMs: 0,
    onRead: () => { throw new Error('endpoint read failed'); } });
  pinFakeDaemon(s2, short);
  s2.logs.length = 0;
  const missed = await s2.manager.fullStop();
  assert.deepEqual(missed, { kind: 'stopped', exited: true, successor: null, message: null });
  assert.deepEqual(short.calls.reads, [1500]);
  assert.deepEqual(probeModes(s2), ['short']);
});

test('Full Quit successor poll stays bounded when the wall clock steps backward', async t => {
  const s = setup(t);
  // Every read steps the clock back 5 s, so the wall-clock deadline is never
  // reached; the read count alone ends the poll.
  const daemon = successorDaemon(s, { stopAnswer: { kind: 'stopped', proxySessions: 1 }, onRead: () => s.clock.advance(-5000) });
  pinFakeDaemon(s, daemon);
  const outcome = await s.manager.fullStop();
  assert.equal(outcome.successor, null);
  assert.equal(daemon.calls.reads.length, 25);
});

test('Full Quit short probe still reports a successor already present', async t => {
  const s = setup(t);
  const daemon = successorDaemon(s, { stopAnswer: { kind: 'stopped', proxySessions: 0 }, appearAfterMs: 0 });
  pinFakeDaemon(s, daemon);
  const outcome = await s.manager.fullStop();
  assert.deepEqual(outcome.successor, { version: '0.57.1' });
  assert.deepEqual(daemon.calls.reads, [1500]);
});

test('Full Quit rescue: the replacement outcome decides the successor probe', async t => {
  for (const [label, resumed, mode, reads] of [
    // A replacement without the count (it does not come from a 202 the
    // daemon answered with proxy_sessions) degrades to the short probe.
    ['resumed without a count', { kind: 'stopped' }, 'unknown', [1500]],
    // The resumed stop's own 202 count drives the poll.
    ['resumed with a count', { kind: 'stopped', proxySessions: 1 }, 'polled', [1000, 2000, 3000]],
  ]) {
    const s = setup(t);
    const daemon = rescueDaemon({ plan: modernRescuePlan(), resumed });
    const late = successorDaemon(s, { appearAfterMs: 3000 });
    daemon.waitStopped = late.waitStopped;
    daemon.successor = late.successor;
    pinFakeDaemon(s, daemon);
    s.logs.length = 0;
    const outcome = await s.manager.fullStop({ confirmRemoteLockRescue: async () => true });
    assert.equal(outcome.kind, 'stopped', label);
    assert.equal(daemon.calls.resume, 1, label);
    assert.deepEqual(late.calls.reads, reads, label);
    assert.equal(outcome.successor === null, mode !== 'polled', label);
    assert.deepEqual(probeModes(s), [mode], label);
  }
});

test('the shared stop path keeps its single probe unless ordinary Full Quit asks to poll', async t => {
  // Only ordinary Full Quit passes pollSuccessor; any other _stopDaemon
  // caller (and the cutover stop, which never reaches this probe) keeps
  // the single SUCCESSOR_GRACE_MS read even with a positive count.
  const s = setup(t);
  const daemon = successorDaemon(s, { stopAnswer: { kind: 'stopped', proxySessions: 3 }, appearAfterMs: 3000 });
  s.logs.length = 0;
  const outcome = await s.manager._stopDaemon(daemon, { stopWatch: true });
  assert.deepEqual(outcome, { kind: 'stopped', exited: true, successor: null, message: null });
  assert.deepEqual(daemon.calls.reads, [1500]);
  assert.deepEqual(probeModes(s), ['short']);
});

// ---- external-reload read-only probe ----------------------------------------
// startReloadProbe follows a daemon that went away. The clock is manual, so
// each poll is one fired timer, and firing it resolves when that poll ended.

const HINT = { pid: 777, port: 42000, boot_id: 'boot-b' };

function reloadSetup(t, { alive = [], refuseLaunch = true } = {}) {
  const live = new Set(alive), clock = manualClock(), started = clock.now();
  const probes = [], reloadStates = [], readies = [], recovers = [];
  // Answers a startup-status poll by port; the fake world answers the rest.
  let statusAnswer = () => { throw new TypeError('fetch failed'); };
  const s = setup(t, { clock, manager: {
    isPidAlive: pid => live.has(pid),
    fetch: async (url, options) => {
      const target = new URL(url);
      if (target.pathname !== '/api/daemon/startup-status') return s.world.fetch(url, options);
      probes.push({ port: Number(target.port), method: (options && options.method) || 'GET', at: clock.now() - started });
      return statusAnswer(Number(target.port));
    },
  } });
  const { manager, world } = s;
  if (refuseLaunch) world.onStart = () => assert.fail('the probe launched a daemon');
  const recover = manager.recover.bind(manager);
  manager.recover = (...args) => { recovers.push(clock.now() - started); return recover(...args); };
  manager.on('reload-state', state => reloadStates.push({ at: clock.now() - started, ...state }));
  manager.on('reload-ready', result => readies.push(result));
  t.after(() => manager.stopReloadProbe());
  // The first poll runs without a timer; it ends by scheduling the next one.
  const start = async (options = { lastPort: 41000 }) => {
    const loop = manager.startReloadProbe(options);
    for (let turn = 0; !loop.cancelled && loop.timer === null; turn++) {
      assert.ok(turn < 1000, 'the first poll never ended');
      await new Promise(resolve => setImmediate(resolve));
    }
    return loop;
  };
  // Runs every poll due by `ms` after the start.
  const until = async ms => {
    while (clock.pending().length && clock.pending()[0].at - started <= ms) await clock.fireNext();
  };
  const hint = value => {
    const file = path.join(world.dashboard, 'startup.json');
    if (value) fs.writeFileSync(file, JSON.stringify(value)); else fs.rmSync(file, { force: true });
  };
  // The daemon keeps its PID and endpoint.json but stops answering /health.
  const drain = () => { const { pid } = world.run({ version: '0.57.0' }); live.add(pid); world.daemon = null; return pid; };
  return { ...s, live, clock, probes, reloadStates, readies, recovers, start, until, hint, drain,
    answer: fn => { statusAnswer = fn; }, modes: () => reloadStates.map(({ mode, stage, reason }) => [mode, stage, reason]) };
}

test('reload probe: a live startup.json is polled at the fast cadence without spending recover()', async t => {
  const s = reloadSetup(t, { alive: [HINT.pid] });
  s.hint(HINT);
  let status = { ready: false, pid: HINT.pid, boot_id: HINT.boot_id, stage: 'lock', seq: 1, total: 7 };
  s.answer(() => json(200, status));
  const loop = await s.start();
  assert.equal(s.manager.startReloadProbe({ lastPort: 1 }), loop, 'a running loop is reused');
  assert.deepEqual(s.manager.reloadState(), { mode: 'reloading', stage: 'lock', seq: 1, total: 7, reason: null });
  assert.equal(s.clock.pending()[0].ms, 600);
  status = { ...status, stage: 'agents', seq: 4 };
  await s.until(12_000);
  assert.deepEqual(s.probes.map(p => p.at), Array.from({ length: 21 }, (_, i) => i * 600));
  assert.ok(s.probes.every(p => p.port === HINT.port && p.method === 'GET'));
  assert.deepEqual(s.modes(), [['reloading', 'lock', null], ['reloading', 'agents', null]], 'only changes are emitted');
  assert.deepEqual(s.recovers, []);
  assert.equal(s.manager._recovery, null, 'the recover() burst is untouched');
  assert.equal(s.world.starts.length, 0);
  // The daemon finished starting: endpoint.json appears and it is pinned.
  const daemon = s.world.run({ version: '0.57.1' });
  await s.until(12_600);
  assert.deepEqual(s.readies.map(r => r.version), ['0.57.1']);
  assert.equal(s.manager.pinned().origin, `http://127.0.0.1:${daemon.port}`);
  assert.equal(s.manager.reloadState(), null);
  assert.equal(s.clock.pending().length, 0, 'the loop stops at the pin');
  assert.equal(s.manager._recovery, null);
});

test('reload probe: a dead PID\'s startup.json counts as absent and does not hold back the grace', async t => {
  const s = reloadSetup(t);
  s.hint(HINT);
  s.manager.recover = async () => { s.recovers.push(1); throw new Error('no daemon'); };
  await s.start();
  assert.deepEqual(s.modes(), [['indeterminate', null, null]]);
  await s.until(4499);
  assert.deepEqual(s.recovers, []);
  assert.ok(s.probes.length > 0 && s.probes.every(p => p.port === 41000), 'the dead hint\'s port is never asked');
  await s.until(4800);
  assert.equal(s.recovers.length, 1);
});

test('reload probe: a draining daemon is never launched over; it fails at 25 s and keeps polling', async t => {
  const s = reloadSetup(t);
  const pid = s.drain();
  await s.start();
  assert.deepEqual(s.modes(), [['draining', null, null]]);
  await s.until(24_999);
  assert.deepEqual(s.modes(), [['draining', null, null]], 'well past the 4.5 s grace');
  await s.until(25_200);
  assert.deepEqual(s.modes(), [['draining', null, null], ['failed', null, 'timeout']]);
  assert.equal(s.reloadStates[1].at, 25_200, 'the first poll at or past the window');
  assert.equal(s.clock.pending()[0].ms, 2000, 'passive polling goes on');
  const polled = s.world.requests.length;
  await s.until(35_200);
  assert.ok(s.world.requests.length > polled);
  // Even once the old PID is gone, passive polling launches nothing.
  s.live.delete(pid);
  await s.until(60_000);
  assert.equal(s.manager.reloadState().mode, 'failed', 'passive polls keep the failed state');
  assert.deepEqual(s.recovers, []);
  assert.equal(s.world.starts.length, 0);
});

test('reload probe: the grace starts when the draining PID exits, then recover() runs once', async t => {
  const s = reloadSetup(t);
  const pid = s.drain();
  s.manager.recover = async () => {
    s.recovers.push(1);
    s.manager.emit('startup-progress', { stage: 'metadata', seq: 2, total: 7 });
    throw new Error('launch refused');
  };
  await s.start();
  await s.until(6000);
  s.live.delete(pid);
  await s.until(6000 + 600 + 4499);
  assert.deepEqual(s.recovers, []);
  await s.until(6000 + 600 + 4800);
  assert.equal(s.recovers.length, 1);
  assert.deepEqual(s.modes(), [
    ['draining', null, null], ['indeterminate', null, null], ['reloading', 'metadata', null], ['failed', null, 'launch refused'],
  ]);
  assert.equal(s.manager.listenerCount('startup-progress'), 0, 'the mirror goes with its recover()');
  await s.until(60_000);
  assert.equal(s.recovers.length, 1, 'one automatic launch attempt per reload');
});

test('reload probe: a live startup.json restarts the grace', async t => {
  const s = reloadSetup(t);
  s.manager.recover = async () => { s.recovers.push(1); throw new Error('no daemon'); };
  await s.start();
  await s.until(3000);
  s.live.add(HINT.pid);
  s.hint(HINT);
  await s.until(6000);
  s.hint(null);
  await s.until(6600 + 4499);
  assert.deepEqual(s.recovers, []);
  await s.until(6600 + 4800);
  assert.equal(s.recovers.length, 1);
});

test('reload probe: with nothing left running, its one recover() launches the bundled daemon', async t => {
  const alive = new Set(), states = [];
  const s = setup(t, { manager: { isPidAlive: pid => alive.has(pid) } });
  const started = s.clock.now();
  s.manager.on('reload-state', ({ mode, stage }) => states.push([mode, stage]));
  t.after(() => s.manager.stopReloadProbe());
  const ready = new Promise(resolve => s.manager.once('reload-ready', resolve));
  s.manager.startReloadProbe({ lastPort: 41000 });
  const result = await ready;
  assert.equal(result.source, 'bundled');
  assert.equal(s.world.starts.length, 1);
  assert.equal(s.manager._recovery.count, 1);
  assert.ok(s.clock.now() - started >= 4500);
  assert.deepEqual(states, [['indeterminate', null]]);
  assert.equal(s.manager._reloadProbe, null);
});

test('reload probe: an old or unbound daemon is an indeterminate wait, not an error', async t => {
  const refuse = name => () => { throw Object.assign(new Error(name), { name }); };
  for (const [label, answer] of [
    ['401', () => json(401, { error: 'unauthorized' })],
    ['404', () => json(404, { error: 'not found' })],
    ['refused', () => { throw Object.assign(new TypeError('fetch failed'), { cause: { code: 'ECONNREFUSED' } }); }],
    ['timeout', refuse('TimeoutError')],
  ]) {
    // Found through a live startup.json, and through the last known port.
    for (const hinted of [true, false]) {
      const s = reloadSetup(t, { alive: [HINT.pid] });
      if (hinted) s.hint(HINT);
      s.answer(answer);
      await s.start();
      await s.until(4200);
      assert.deepEqual(s.modes(), [['indeterminate', null, null]], `${label} hinted=${hinted}`);
      assert.ok(s.probes.every(p => p.port === (hinted ? HINT.port : 41000)), label);
      assert.equal(s.probes.length, 8, label);
      assert.deepEqual(s.recovers, [], label);
      s.manager.stopReloadProbe();
      assert.equal(s.clock.pending().length, 0, 'stop clears the timer');
    }
  }
});

test('reload probe: a daemon that comes up after the 25 s failure is pinned by passive polling', async t => {
  const s = reloadSetup(t);
  s.drain();
  await s.start();
  await s.until(26_000);
  assert.equal(s.manager.reloadState().mode, 'failed');
  await s.until(90_000);
  assert.deepEqual(s.readies, []);
  const daemon = s.world.run({ version: '0.57.1' });
  await s.until(92_000);
  assert.deepEqual(s.readies.map(r => [r.version, r.origin]), [['0.57.1', `http://127.0.0.1:${daemon.port}`]]);
  assert.equal(s.manager.pinned().version, '0.57.1');
  assert.equal(s.manager.failure(), null);
  assert.equal(s.clock.pending().length, 0);
  assert.deepEqual(s.recovers, []);
  assert.equal(s.world.starts.length, 0);
});

test('reload probe: passiveOnly polls slowly and never recovers; an ordinary connect ends the loop', async t => {
  const s = reloadSetup(t);
  await s.start();
  const passive = await s.start({ lastPort: 41000, passiveOnly: true });
  assert.equal(s.clock.pending().length, 1, 'the earlier loop is replaced');
  assert.equal(s.clock.pending()[0].ms, 2000);
  await s.until(60_000);
  assert.deepEqual(s.recovers, []);
  assert.deepEqual(s.modes(), [['indeterminate', null, null]]);
  s.world.run({ version: '0.57.1' });
  assert.equal((await s.manager.connect()).version, '0.57.1');
  assert.equal(passive.cancelled, true);
  assert.equal(s.clock.pending().length, 0);
  assert.deepEqual(s.readies, [], 'connect() reports through its own result');
});

test('reload probe: stopping it while a pin is being finished pins and announces nothing', async t => {
  const s = reloadSetup(t);
  s.world.run({ version: '0.57.1' });
  let entered, release, finishing;
  const cookieAsked = new Promise(resolve => { entered = resolve; });
  s.manager.setCookie = () => new Promise(resolve => { release = resolve; entered(); });
  const finish = s.manager._finish.bind(s.manager);
  s.manager._finish = (...args) => (finishing = finish(...args));
  s.manager.startReloadProbe({ lastPort: 41000, passiveOnly: true });
  await cookieAsked;
  s.manager.stopReloadProbe();
  release(true);
  await assert.rejects(finishing, { code: 'aborted' });
  assert.equal(s.manager.pinned(), null);
  assert.deepEqual([s.events, s.readies], [[], []]);
  assert.equal(s.clock.pending().length, 0);
});

test('reload probe: passive polling backs off to the watch cadence after two minutes', async t => {
  assert.equal(RELOAD_PASSIVE_BACKOFF_AFTER_MS, 120_000);
  const s = reloadSetup(t);
  await s.start({ lastPort: 41000, passiveOnly: true });
  await s.until(119_999);
  assert.equal(s.clock.pending()[0].ms, RELOAD_PASSIVE_POLL_MS);
  await s.until(144_000);
  assert.deepEqual(s.probes.map(p => p.at).slice(-5), [118_000, 120_000, 128_000, 136_000, 144_000]);
  assert.equal(s.clock.pending()[0].ms, WATCH_MS);
  // A late daemon is still picked up.
  s.world.run({ version: '0.57.1' });
  await s.until(152_000);
  assert.deepEqual(s.readies.map(r => r.version), ['0.57.1']);

  // After a failed recovery window the two minutes count from the failure.
  const failed = reloadSetup(t);
  failed.drain();
  await failed.start();
  await failed.until(25_200 + 119_999);
  assert.equal(failed.clock.pending()[0].ms, RELOAD_PASSIVE_POLL_MS);
  await failed.until(25_200 + 120_000);
  assert.equal(failed.clock.pending()[0].ms, WATCH_MS);
});

// ---- fast external-reload detection -------------------------------------------
// The endpoint-directory watcher and nudgeWatch() ask for a health check long
// before the WATCH_MS timer. The watcher is a fake; the clock is manual.

async function watchSetup(t, extra = {}) {
  const watchers = [], clock = manualClock();
  const watchDir = (dir, listener) => {
    const watcher = Object.assign(new EventEmitter(), {
      dir, closed: 0, close() { watcher.closed++; }, fire: name => listener('rename', name),
    });
    watchers.push(watcher);
    return watcher;
  };
  const s = setup(t, { clock, manager: { watchDir, ...(extra.manager || {}) } });
  s.world.run({ version: '0.57.0' });
  await s.manager.connect();
  t.after(() => s.manager.stopWatch());
  s.manager.startWatch();
  const base = s.world.requests.length;
  const dir = path.join(s.manager._pinned.daemon.root, 'dashboard'); // the canonical cache root
  return { ...s, watchers, dir, checks: () => s.world.requests.slice(base).filter(r => r.path === '/health').length,
    lost: () => s.events.filter(e => e[0] === 'lost').length, waits: () => clock.pending().map(timer => timer.ms) };
}

test('watch signal: a changed endpoint.json or startup.json reports a dead daemon within the debounce', async t => {
  assert.ok(WATCH_SIGNAL_DEBOUNCE_MS === 50 && WATCH_SIGNAL_DEBOUNCE_MS * 100 < WATCH_MS);
  for (const name of ['endpoint.json', 'startup.json', null, undefined]) {
    const s = await watchSetup(t);
    assert.deepEqual(s.watchers.map(w => w.dir), [s.dir]);
    const started = s.clock.now();
    s.world.stop();
    s.watchers[0].fire(name);
    assert.equal(s.checks(), 0, 'debounced');
    await s.clock.fireNext();
    assert.equal(s.clock.now() - started, WATCH_SIGNAL_DEBOUNCE_MS, String(name));
    assert.deepEqual(s.events.at(-1), ['lost', 'Dashboard stopped responding'], String(name));
    assert.equal(s.manager.pinned(), null);
    // Nothing is pinned any more: later signals wait for the probe's pin.
    s.watchers[0].fire(name);
    assert.deepEqual(s.waits(), [WATCH_MS]);
  }
});

test('watch signal: other files cost no check, and a healthy daemon ignores a spurious signal', async t => {
  const s = await watchSetup(t);
  for (const name of ['daemon.log', 'ws-meta.db', 'ws-meta.db-wal', 'ws-meta.db-shm', 'endpoint.json.tmp', 'last-running-executable.json']) {
    s.watchers[0].fire(name);
  }
  assert.deepEqual([s.waits(), s.checks()], [[WATCH_MS], 0]);
  for (const name of ['endpoint.json', 'startup.json']) {
    s.watchers[0].fire(name);
    await s.clock.fireNext();
  }
  assert.deepEqual([s.checks(), s.lost()], [2, 0]);
  assert.equal(s.manager.pinned().version, '0.57.0');
});

test('nudgeWatch coalesces signals, keeps the cooldown and does nothing without a watched pin', async t => {
  const s = await watchSetup(t);
  for (let i = 0; i < 5; i++) s.manager.nudgeWatch();
  assert.deepEqual(s.waits(), [WATCH_SIGNAL_DEBOUNCE_MS, WATCH_MS]);
  await s.clock.fireNext();
  assert.equal(s.checks(), 1);
  s.manager.nudgeWatch();
  assert.equal(s.waits()[0], WATCH_SIGNAL_COOLDOWN_MS, 'at most one signal check per cooldown');
  await s.clock.fireNext();
  assert.equal(s.checks(), 2);
  // A wall clock set back an hour does not hold signals back for an hour.
  s.manager.now = () => s.clock.now() - 3_600_000;
  s.manager.nudgeWatch();
  assert.equal(s.waits()[0], WATCH_SIGNAL_COOLDOWN_MS);
  await s.clock.fireNext();
  s.manager.now = s.clock.now;

  for (const field of ['_connecting', '_applying', '_reloadProbe']) {
    const before = s.manager[field];
    s.manager[field] = field === '_connecting' ? Promise.resolve() : field === '_applying' ? true : { cancelled: false, timer: null };
    s.manager.nudgeWatch();
    s.manager[field] = before;
    assert.deepEqual(s.waits(), [WATCH_MS], field);
  }
  s.manager.stopWatch();
  s.manager.nudgeWatch();
  assert.deepEqual(s.waits(), [], 'no watch');
});

test('watch checks are single-flight: requests during one make exactly one more', async t => {
  const s = await watchSetup(t);
  const answers = [];
  s.manager._pinned.daemon.isHealthy = () => new Promise(resolve => answers.push(resolve));
  s.manager.nudgeWatch();
  const running = s.clock.fireNext();
  assert.equal(answers.length, 1);
  for (let i = 0; i < 3; i++) {
    s.manager.nudgeWatch();
    await s.clock.fireNext();
  }
  while (s.clock.pending()[0].ms !== WATCH_MS) await s.clock.fireNext();
  await s.clock.fireNext(); // the WATCH_MS tick joins the running check too
  assert.equal(answers.length, 1);
  answers[0](true);
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(answers.length, 2, 'one follow-up');
  answers[1](false);
  await running;
  assert.equal(answers.length, 2);
  assert.equal(s.lost(), 1, 'the follow-up sees the change the first check missed');
});

test('stopWatch closes the watcher, drops a pending signal and mutes a running check', async t => {
  const s = await watchSetup(t);
  s.manager.nudgeWatch();
  s.manager.stopWatch();
  assert.deepEqual(s.waits(), []);
  assert.equal(s.watchers[0].closed, 1);
  assert.deepEqual([s.manager._watchWatcher, s.manager._watchWatcherDir, s.manager._watchSignalTimer], [null, null, null]);
  s.watchers[0].fire('endpoint.json');
  assert.deepEqual(s.waits(), []);

  // Full Quit stops the watch while the daemon goes away on request.
  s.manager.startWatch();
  assert.equal(s.watchers.length, 2);
  let answer;
  s.manager._pinned.daemon.isHealthy = () => new Promise(resolve => { answer = resolve; });
  s.manager.nudgeWatch();
  const running = s.clock.fireNext();
  s.manager.nudgeWatch();
  s.manager.stopWatch();
  answer(false);
  await running;
  assert.equal(s.lost(), 0);
  assert.deepEqual(s.waits(), []);
});

test('the endpoint watcher follows the pinned root and fails open to the timer', async t => {
  const s = await watchSetup(t);
  await s.manager.connect();
  assert.equal(s.watchers.length, 1, 'the same root keeps its watcher');
  const root = path.join(s.world.base, 'other');
  const moved = { root, url: 'http://127.0.0.1:41999/', origin: 'http://127.0.0.1:41999', version: '0.57.0', endpoint: { port: 41999 },
    browserCookie: async () => null, isCurrent: async () => true, isHealthy: async () => false };
  await s.manager._finish({ daemon: moved, refusal: null, candidate: null }, { lastLaunched: null, dashboard: path.join(root, 'dashboard') });
  assert.deepEqual(s.watchers.map(w => [w.dir, w.closed]), [[s.dir, 1], [path.join(root, 'dashboard'), 0]]);

  s.watchers[1].emit('error', Object.assign(new Error('gone'), { code: 'EPERM' }));
  assert.equal(s.watchers[1].closed, 1);
  assert.equal(s.manager._watchWatcher, null);
  assert.deepEqual(s.waits(), [WATCH_MS]);
  await s.clock.fireNext();
  assert.equal(s.lost(), 1, 'the timer still finds the loss');

  const refused = setup(t, { clock: manualClock(), manager: {
    watchDir: () => { throw Object.assign(new Error('no watches left'), { code: 'ENOSPC' }); },
  } });
  refused.world.run({ version: '0.57.0' });
  await refused.manager.connect();
  refused.manager.startWatch();
  refused.world.stop();
  await refused.clock.fireNext();
  assert.deepEqual(refused.events.at(-1), ['lost', 'Dashboard stopped responding']);
  refused.manager.stopWatch();
});

test('forceQuitAll suspends watch nudges and timer loss while the helper runs', async t => {
  let resolveHelper;
  const s = await watchSetup(t, {
    manager: { daemonRecover: () => new Promise(resolve => { resolveHelper = resolve; }) },
  });
  const quitting = s.manager.forceQuitAll();
  s.world.stop();
  s.watchers[0].fire('endpoint.json');
  s.manager.nudgeWatch();
  assert.deepEqual(s.waits(), [WATCH_MS], 'no signal timer armed while forceQuitAll runs');
  await s.clock.fireNext();
  assert.equal(s.lost(), 0, 'watch tick muted during forceQuitAll');
  assert.ok(s.manager.pinned(), 'pin preserved until helper outcome is known');
  resolveHelper({ ok: true });
  const outcome = await quitting;
  assert.equal(outcome.ok, true);
  assert.equal(s.manager.pinned(), null);
  assert.equal(s.lost(), 0);
  assert.deepEqual(s.waits(), []);

  // On failure, watch resumes and detects a dead daemon on the next signal.
  let resolveFail;
  const s2 = await watchSetup(t, {
    manager: { daemonRecover: () => new Promise(resolve => { resolveFail = resolve; }) },
  });
  const failed = s2.manager.forceQuitAll();
  s2.world.stop();
  s2.watchers[0].fire('endpoint.json');
  assert.equal(s2.lost(), 0);
  resolveFail({ ok: false, sub_reason: 'helper_failed' });
  const failOut = await failed;
  assert.equal(failOut.ok, false);
  assert.ok(s2.manager.pinned());
  s2.watchers[0].fire('endpoint.json');
  await s2.clock.fireNext();
  assert.equal(s2.lost(), 1);
  s2.manager.stopWatch();
});
