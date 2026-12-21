'use strict';
// Integrated remote-lock cutover/Full Quit flows over the real Daemon,
// NativeLifecycle, RuntimeManager and close controller with a fake
// dashboard world enforcing the frozen 0.55.x / 0.56 server contracts.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { fixture } = require('../scripts/daemon-fixture.cjs');
const identity = require('../electron/identity.cjs');
const { RuntimeManager } = require('../electron/runtime-manager.cjs');
const { createExitController, EXIT } = require('../electron/close.cjs');
const { PLATFORM, BINARY, World, autoClock, stageRuntime, json } = require('./runtime-harness.cjs');
const { FakeWebContents, FakeWindow, FakeClock, fakeDialog, drive } = require('./e1-fakes.cjs');

const HASH = 'c'.repeat(64);
const DOMAINS = ['11111111-1111-4111-8111-111111111111', '22222222-2222-4222-8222-222222222222'];
const containment = (profile, reason) =>
  `the locked job's containment domain is not proven empty: remote profile "${profile}" ${reason}`;

function rescueItems(modern, mixed = false) {
  const base = [
    { id: 'gc-pass1', attached: false, protocol: 0, started_at: 0, restart_safe: false,
      session: { kind: 'exec', cancel_token: 'SECRET_TOKEN', cancel_address: 'SECRET_ADDRESS' },
      lock_domain: DOMAINS[0], error: containment('builder-1', 'cleanup is not durably recorded') },
    { id: 'gc-fail1', attached: false, protocol: 0, started_at: 0, restart_safe: false,
      session: { kind: 'exec', cancel_token: 'SECRET_TOKEN', cancel_address: 'SECRET_ADDRESS' },
      lock_domain: DOMAINS[1], error: containment('offload2', 'cleanup has not been acknowledged') },
  ];
  if (mixed) Object.assign(base[1], { attached: true, pid: 9999 });
  return modern ? base.map((item, i) => ({ ...item, lock_profile: i === 0 ? 'builder-1' : 'offload2',
    remote_unverified_terminal: true })) : base;
}

function locksView() {
  return {
    rev: 9, can_fence: true, active: [], queued: [],
    history: [
      { attempt_id: DOMAINS[0], lane: 'default', pid: 0, state: 'pass', outcome: 'pass', profile: 'builder-1',
        exec_id: 'exec_alpha-beta-gamma', finished_at: 1760000060000 },
      { attempt_id: DOMAINS[1], lane: 'default', pid: 0, state: 'fail', outcome: 'fail', profile: 'offload2',
        exec_id: 'exec_delta-epsilon-zeta', finished_at: 1760000120000 },
    ],
  };
}

function liveHolder(id) {
  return { id, pid: 4300, protocol: 1, started_at: 3000, restart_safe: true, attached: true,
    child: { state: 'running', mode: 'pty', pid: 4301 },
    session: { kind: 'exec', cancel_token: 'SECRET_TOKEN' } };
}

function wrapWorld(world, state, s) {
  const base = world.fetch.bind(world);
  world.fetch = async (url, options = {}) => {
    const target = new URL(url);
    const method = options.method || 'GET';
    const headers = options.headers || {};
    const daemon = world.daemon;
    const record = (event) => state.events.push(event);
    state.requests.push({ method, path: target.pathname, search: target.search, headers });
    if (!daemon || Number(target.port) !== daemon.port) throw new TypeError('fetch failed');
    const cookieValue = `cookie-${daemon.pid}`;
    const cookieOnly = headers.Cookie === `ws_session=${cookieValue}`;
    const cookieAndOrigin = cookieOnly && headers.Origin === `http://127.0.0.1:${daemon.port}`;
    const bearerOk = headers.Authorization === `Bearer ${daemon.token}`;
    if (target.pathname === '/health') {
      return json(200, { service: 'ws-dashboard', pid: daemon.pid, port: daemon.port,
        version: daemon.version, started_at: daemon.started_at, content_hash: state.contentHash });
    }
    if (target.pathname === '/api/locks' && method === 'GET') {
      if (!cookieAndOrigin) return json(403, {});
      state.lockReads++;
      record('locks');
      if (state.onLocks) state.onLocks();
      return json(200, locksView());
    }
    if (target.pathname === '/holders' && method === 'GET') {
      if (!cookieOnly) return json(403, {});
      record('holders');
      return json(200, { holders: state.holders(), failures: [], can_stop: true });
    }
    const stopMatch = target.pathname.match(/^\/holders\/([^/]+)\/stop$/);
    if (stopMatch && method === 'POST') {
      if (!cookieAndOrigin) return json(403, {});
      const id = decodeURIComponent(stopMatch[1]);
      state.stopIds.push(id);
      state.stoppedHolders.add(id);
      record(`stop:${id}`);
      return new Response(null, { status: 204 });
    }
    if (target.pathname === '/shutdown/all' && method === 'POST') {
      if (!bearerOk) return json(401, {});
      const flagged = target.searchParams.get('ignore_unverified_remote') === '1';
      state.shutdownAlls.push({ flagged, search: target.search, headers });
      record(flagged ? 'shutdownAll:flagged' : 'shutdownAll:unflagged');
      if (flagged) {
        if (state.mode === 'rescueModern') {
          world.stop();
          return json(202, { shutting_down: true, stopped: [], remaining: [] });
        }
        return json(409, { shutting_down: false, stopped: [], remaining: rescueItems(false) });
      }
      if (state.mode === 'stopped') {
        world.stop();
        return json(202, { shutting_down: true, stopped: [], remaining: [] });
      }
      if (state.mode === 'recheckLegacy' &&
          state.shutdownAlls.filter(entry => !entry.flagged).length >= 2) {
        // The post-consent unflagged recheck succeeds on its own: the
        // blockers changed while the warning was up.
        world.stop();
        return json(202, { shutting_down: true, stopped: [], remaining: [] });
      }
      const modern = state.mode === 'rescueModern';
      const mixed = state.mode === 'mixed';
      // On modern the daemon's own full stop stops the PTY holder
      // itself; desktop never stops a residual via /holders there.
      // Legacy leaves it for the consented desktop stop.
      if (modern) state.stoppedHolders.add('term1');
      return json(409, { shutting_down: false, stopped: [], remaining: rescueItems(modern, mixed) });
    }
    if (target.pathname === '/shutdown' && method === 'POST') {
      if (!bearerOk) return json(401, {});
      state.drains.push({ headers });
      record('drain');
      world.stop();
      if (state.onDrain) state.onDrain();
      return json(202, { shutting_down: true });
    }
    return base(url, options);
  };
}

function setupWorld(t, options = {}) {
  const fx = fixture(t, PLATFORM);
  const world = new World(t);
  const clock = autoClock();
  const paths = identity.paths(fx.userData);
  const env = { HOME: world.home, WS_CACHE_HOME: world.cache, PATH: '/usr/bin',
    WS_DASHBOARD_CUTOVER_OWNER: 'INHERITED_SECRET', ...(options.env || {}) };
  const logs = [], prompts = [], notices = [], starts = [], events = [];
  const state = {
    mode: options.mode || 'rescueLegacy', contentHash: HASH, refuseFirst56: options.refuseFirst56 !== false,
    stoppedHolders: new Set(), stopIds: [], drains: [], shutdownAlls: [], requests: [], lockReads: 0,
    events, onLocks: null, onDrain: null,
  };
  state.holders = () => [liveHolder('term1')].filter(holder => !state.stoppedHolders.has(holder.id));
  const s = { fx, world, clock, paths, env, logs, prompts, notices, starts, state, cutoverAsks: 0 };
  wrapWorld(world, state, s);
  s.manager = new RuntimeManager({
    paths, resourcesDir: fx.appRoot, apiVersion: 1, shellVersion: '0.56.0',
    platform: PLATFORM, arch: 'arm64', env, fetch: world.fetch, spawn: world.spawn,
    now: clock.now, timers: clock.timers, random: () => 0.5, log: message => logs.push(message),
    python: async () => true, setCookie: async () => true,
    confirmCutoverStopHolders: async () => { s.cutoverAsks++; return options.confirmCutover ? options.confirmCutover() : true; },
    confirmRemoteLockRescue: async prompt => {
      prompts.push(prompt);
      if (options.confirmRescue) return options.confirmRescue(prompt);
      return true;
    },
    quitNow: async () => {},
    cutoverNotice: async (type, title, message) => { notices.push([type, title, message]); },
  });
  world.onStart = ctx => {
    const meta = JSON.parse(fs.readFileSync(path.join(ctx.env.WS_MCP_RUNTIME_DIR, `${BINARY}.metadata.json`), 'utf8'));
    const flagged = ctx.args.includes('--cutover-stop-holders');
    starts.push({ version: meta.version, flagged, env: ctx.env, args: ctx.args });
    if (state.refuseFirst56 && meta.version.startsWith('0.56') && !flagged) {
      return { code: 0, stdout: JSON.stringify({ outcome: 'unavailable', port: 0, pid: 0,
        version: meta.version, error: 'cutover refused', reason: 'cutover_holders_active' }) + '\n' };
    }
    const result = world.startPackage(ctx);
    return { ...result, stdout: JSON.stringify({ outcome: 'started', pid: world.daemon.pid,
      port: world.daemon.port, version: world.daemon.version }) + '\n' };
  };
  s.stage = version => stageRuntime(paths.runtimeUpdates, fx.bundled.root, version);
  s.offer = runtime => {
    world.onFetch = () => ({ code: 0, stdout: `${JSON.stringify({ status: 'installed', channel: 'stable',
      version: runtime.version, dir: runtime.dir, archive_sha256: runtime.archive, min_shell_api: 1,
      mcp_protocol: '2025-03-26', error: null })}\n` });
  };
  s.floorFile = path.join(world.dashboard, 'daemon-minor-floor');
  return s;
}

async function connectRunning(s, version) {
  s.stage(version);
  const result = await s.manager.connect();
  assert.equal(result.version, version);
  assert.equal(s.world.daemon.version, version);
  return s.world.daemon;
}

async function offerAndApply(s, version) {
  const runtime = s.stage(version);
  s.offer(runtime);
  await s.manager.checkForUpdate();
  assert.equal(s.manager.runtimeUpdateState().pending.version, version);
  return { runtime, answer: await s.manager.applyPending() };
}

function closeController(s, responses) {
  const dialog = fakeDialog(responses);
  const clock = new FakeClock();
  const window = new FakeWindow(new FakeWebContents('file:///app/ui/index.html'));
  const quits = [];
  const exit = createExitController({
    app: { exit() {} }, dialog, getWindows: () => [window], getMainWindow: () => window,
    runtime: s.manager, timers: clock, now: clock.now, quit: () => quits.push('quit'),
    isLocalUrl: () => true,
  });
  return { exit, dialog, quits, run: promise => drive(promise, clock) };
}

function assertNoSecrets(text, label) {
  for (const secret of ['SECRET_TOKEN', 'SECRET_ADDRESS', HASH, 'INHERITED_SECRET']) {
    assert.equal(text.includes(secret), false, `${label}: ${secret}`);
  }
}

test('explicit 0.55.12 cutover Continue: separate warning, holder stop, legacy drain, exact proof env, direct flagged launch once', async t => {
  const s = setupWorld(t, { mode: 'rescueLegacy' });
  const owner = await connectRunning(s, '0.55.12');
  const { answer } = await offerAndApply(s, '0.56.0');
  assert.deepEqual(answer, { ok: true });
  assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
    [['0.55.12', false], ['0.56.0', false], ['0.56.0', true]]);
  const initial = s.starts[1];
  const flagged = s.starts[2];
  assert.equal('WS_DASHBOARD_CUTOVER_OWNER' in initial.env, false, 'the unflagged attempt scrubs inherited proof');
  assert.equal(flagged.args.includes('--cutover-stop-holders'), true);
  const proof = { pid: owner.pid, version: '0.55.12', content_hash: HASH };
  assert.equal(flagged.env.WS_DASHBOARD_CUTOVER_OWNER, JSON.stringify(proof));
  assert.equal('WS_DASHBOARD_CUTOVER_OWNER' in s.starts[0].env, false);
  assert.equal(s.cutoverAsks, 1);
  assert.equal(s.prompts.length, 1, 'the remote-lock warning is separate from the cutover consent');
  const prompt = s.prompts[0];
  assert.equal(prompt.legacy, true);
  assert.equal(prompt.count, 2);
  assert.deepEqual(prompt.profiles, ['builder-1', 'offload2']);
  assert.ok(prompt.message.endsWith('Unverified remote work may still run.'));
  assert.match(prompt.message, /without proof that cleanup happened/);
  assert.match(prompt.message, /no clearance of these records is claimed or promised/);
  assert.match(prompt.message, /upgrade will be attempted/);
  assert.equal(prompt.message.includes('clears'), false);
  assert.equal(prompt.version, undefined, 'the plan is not in the prompt');
  assert.equal(prompt.message.includes(DOMAINS[0]), false);
  assertNoSecrets(prompt.message, 'prompt');
  assert.deepEqual(s.state.stopIds, ['term1']);
  assert.equal(s.state.lockReads >= 1, true);
  const locksRequest = s.state.requests.find(request => request.path === '/api/locks');
  assert.equal(locksRequest.headers.Cookie, `ws_session=cookie-${owner.pid}`);
  assert.ok(locksRequest.headers.Origin);
  const stopRequest = s.state.requests.find(request => request.path === '/holders/term1/stop');
  assert.equal(stopRequest.headers.Cookie, `ws_session=cookie-${owner.pid}`);
  assert.ok(stopRequest.headers.Origin);
  assert.equal(s.state.drains.length, 1);
  const drain = s.state.drains[0].headers;
  assert.equal(drain['X-WS-Caller-Version'], '0.56.0');
  assert.equal(drain['X-WS-Shutdown-Intent'], 'upgrade');
  assert.equal(drain.Authorization, `Bearer ${owner.token}`);
  assert.equal(s.state.shutdownAlls.every(entry => entry.flagged === false), true, 'no modern flag on 0.55.x');
  assert.equal(s.state.shutdownAlls.length, 2, 'initial 409 and unflagged rescue recheck');
  assert.ok(s.state.events.indexOf('stop:term1') < s.state.events.indexOf('drain'));
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.equal(s.manager.runtimeUpdateState().pending, null);
  assert.equal(fs.existsSync(s.paths.quarantine), false);
  const logs = s.logs.join('\n');
  assertNoSecrets(logs, 'logs');
  for (const line of ['cutover stop consent confirmed', 'remote-lock rescue warning shown',
    'remote-lock rescue confirmed', 'remote-lock rescue completed (rescuedLegacy=true)',
    'full-stop outcome (kind=stopped exited=true rescuedLegacy=true)',
    'cutover rescued legacy flagged launch requested']) assert.ok(s.logs.includes(line), line);
  // The initial 409 evidence survives the successful rescue exactly
  // once, with profile and reason but no session material.
  assert.equal(s.logs.filter(line => line.startsWith('full-stop remaining ')).length, 2);
  assert.equal(s.logs.filter(line => line.startsWith('full-stop incomplete:')).length, 1);
  assert.ok(logs.includes('builder-1'));
  assert.ok(logs.includes('cleanup is not durably recorded'));
  assert.ok(logs.includes('offload2'));
  assert.ok(logs.includes('cleanup has not been acknowledged'));
  assert.equal(logs.includes('cancel_token'), false);
});

test('explicit 0.55.13-dev cutover with staged 0.56.0-canary.4: exact versions retained, owner proof normalized', async t => {
  const s = setupWorld(t, { mode: 'rescueLegacy' });
  const owner = await connectRunning(s, '0.55.13-dev');
  const { answer } = await offerAndApply(s, '0.56.0-canary.4');
  assert.deepEqual(answer, { ok: true });
  assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
    [['0.55.13-dev', false], ['0.56.0-canary.4', false], ['0.56.0-canary.4', true]]);
  const flagged = s.starts[2];
  assert.equal(flagged.env.WS_DASHBOARD_CUTOVER_OWNER,
    JSON.stringify({ pid: owner.pid, version: '0.55.13', content_hash: HASH }));
  assert.equal(s.state.drains.length, 1);
  assert.equal(s.state.drains[0].headers['X-WS-Caller-Version'], '0.56.0-canary.4');
  assert.equal(s.manager.pinned().version, '0.56.0-canary.4');
  assert.equal(s.prompts.length, 1);
  assert.equal(s.prompts[0].legacy, true);
  assertNoSecrets(s.prompts[0].message, 'prompt');
  assertNoSecrets(s.logs.join('\n'), 'logs');
});

test('explicit legacy cutover Cancel: warning shown then cancelled, no destructive resume, no flag, pending kept', async t => {
  const s = setupWorld(t, { mode: 'rescueLegacy', confirmRescue: async () => false });
  await connectRunning(s, '0.55.12');
  const { runtime, answer } = await offerAndApply(s, '0.56.0');
  assert.equal(answer.ok, false);
  assert.match(answer.error, /full quit is incomplete/);
  assert.equal(s.cutoverAsks, 1);
  assert.equal(s.prompts.length, 1);
  assert.deepEqual(s.state.stopIds, []);
  assert.deepEqual(s.state.drains, []);
  assert.equal(s.state.shutdownAlls.length, 1);
  assert.equal(s.state.shutdownAlls[0].flagged, false);
  assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
    [['0.55.12', false], ['0.56.0', false]]);
  assert.equal(s.manager.pinned().version, '0.55.12');
  assert.deepEqual(s.manager.runtimeUpdateState().pending, { version: '0.56.0', current: '0.55.12',
    channel: 'stable', minorChange: true });
  assert.equal(fs.existsSync(runtime.dir), true);
  assert.equal(fs.existsSync(s.paths.quarantine), false);
  const shown = s.logs.indexOf('remote-lock rescue warning shown');
  const cancelled = s.logs.indexOf('remote-lock rescue cancelled');
  assert.ok(shown >= 0 && cancelled > shown);
  assert.ok(s.logs.includes('cutover aborted (reason=full-stop-not-stopped)'));
  assert.equal(s.logs.includes('cutover rescued legacy flagged launch requested'), false);
  assert.equal(s.notices.length >= 1 && s.notices.at(-1)[0], 'warning');
  assertNoSecrets(s.logs.join('\n'), 'logs');
  // Unchanged refusal: the 409 evidence is logged once, never duplicated.
  assert.equal(s.logs.filter(line => line.startsWith('full-stop remaining ')).length, 2);
  assert.equal(s.logs.filter(line => line.startsWith('full-stop incomplete:')).length, 1);
  assert.ok(s.logs.join('\n').includes('builder-1'));
  assert.ok(s.logs.join('\n').includes('cleanup is not durably recorded'));
  assert.match(s.prompts[0].message, /without proof that cleanup happened/);
  assert.equal(s.prompts[0].message.includes('clears'), false);
});

test('mixed/unknown blocker refuses rescue; floor changes during /api/locks or in the warning abort before destructive resume', async t => {
  { // Mixed local/attached blocker: inspect refuses, no modal, no rescue or flag.
    const s = setupWorld(t, { mode: 'mixed' });
    await connectRunning(s, '0.55.12');
    const { runtime, answer } = await offerAndApply(s, '0.56.0');
    assert.equal(answer.ok, false);
    assert.equal(s.prompts.length, 0);
    assert.deepEqual(s.state.stopIds, []);
    assert.deepEqual(s.state.drains, []);
    assert.equal(s.state.shutdownAlls.length, 1);
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false]]);
    assert.equal(fs.existsSync(runtime.dir), true);
  }
  { // Floor committed while inspection reads /api/locks: pre-consent revalidation refuses the modal.
    let s;
    s = setupWorld(t, { mode: 'rescueLegacy' });
    s.state.onLocks = () => { fs.writeFileSync(s.floorFile, '0.56\n'); };
    await connectRunning(s, '0.55.12');
    const { answer } = await offerAndApply(s, '0.56.0');
    assert.equal(answer.ok, false);
    assert.equal(s.prompts.length, 0, 'revalidation before consent prevents the modal');
    assert.deepEqual(s.state.stopIds, []);
    assert.deepEqual(s.state.drains, []);
    assert.equal(s.state.shutdownAlls.length, 1);
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false]]);
    assert.ok(s.logs.includes('remote-lock rescue revalidation failed (phase=before)'));
  }
  { // Floor committed in the warning callback: post-consent revalidation refuses resume.
    let s;
    s = setupWorld(t, { mode: 'rescueLegacy',
      confirmRescue: async () => { fs.writeFileSync(s.floorFile, '0.56\n'); return true; } });
    await connectRunning(s, '0.55.12');
    const { answer } = await offerAndApply(s, '0.56.0');
    assert.equal(answer.ok, false);
    assert.equal(s.prompts.length, 1);
    assert.deepEqual(s.state.stopIds, []);
    assert.deepEqual(s.state.drains, []);
    assert.equal(s.state.shutdownAlls.length, 1);
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false]]);
    assert.ok(s.logs.includes('remote-lock rescue revalidation failed (phase=after)'));
  }
});

test('legacy drain: a 0.55 successor or a floor committed during the drain aborts without any flagged launch', async t => {
  { // Replacement 0.55.9 successor after the drain: uncertain handoff, no flag.
    let s;
    s = setupWorld(t, { mode: 'rescueLegacy' });
    s.state.onDrain = () => { s.world.run({ version: '0.55.9' }); };
    await connectRunning(s, '0.55.12');
    const { runtime, answer } = await offerAndApply(s, '0.56.0');
    assert.equal(answer.ok, false);
    assert.match(answer.error, /Another background started while preparing the upgrade/);
    assert.equal(s.state.drains.length, 1);
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false]]);
    assert.equal(s.logs.includes('cutover rescued legacy flagged launch requested'), false);
    assert.equal(fs.existsSync(runtime.dir), true);
  }
  { // Floor committed during the drain: state changed after stop, no flag.
    let s;
    s = setupWorld(t, { mode: 'rescueLegacy' });
    s.state.onDrain = () => { fs.writeFileSync(s.floorFile, '0.56\n'); };
    await connectRunning(s, '0.55.12');
    const { runtime, answer } = await offerAndApply(s, '0.56.0');
    assert.equal(answer.ok, false);
    assert.match(answer.error, /changed after stopping the background/);
    assert.equal(s.state.drains.length, 1);
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false]]);
    assert.equal(s.logs.includes('cutover rescued legacy flagged launch requested'), false);
    assert.equal(fs.existsSync(runtime.dir), true);
  }
});

test('ordinary legacy Full Quit via close+RuntimeManager never offers rescue and never stops holders or drains', async t => {
  const s = setupWorld(t, { mode: 'rescueLegacy' });
  await connectRunning(s, '0.55.12');
  const c = closeController(s, [1, 0]);
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  assert.equal(c.dialog.shown.some(options => options.title === 'Unverified remote locks'), false);
  assert.ok(c.dialog.shown.at(-1).message.includes('could not be stopped'));
  assert.equal(c.quits.length, 0);
  assert.equal(c.exit.isClosing(), false);
  assert.deepEqual(s.state.stopIds, []);
  assert.deepEqual(s.state.drains, []);
  assert.equal(s.state.shutdownAlls.length, 1);
  assert.equal(s.state.shutdownAlls[0].flagged, false);
  assert.deepEqual(s.starts.map(start => [start.version, start.flagged]), [['0.55.12', false]]);
  assert.equal(s.manager.pinned().version, '0.55.12');
});

test('ordinary 0.56 Full Quit via close+RuntimeManager: warning defaults Cancel, then Continue flags /shutdown/all once without holder stops', async t => {
  const s = setupWorld(t, { mode: 'rescueModern', refuseFirst56: false });
  await connectRunning(s, '0.56.0-canary.4');
  assert.equal('WS_DASHBOARD_CUTOVER_OWNER' in s.starts[0].env, false, 'inherited env scrubbed on ordinary modern launch');
  const c = closeController(s, [1, 0, 0, 1, 1]);
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  const cancelled = c.dialog.shown.find(options => options.title === 'Unverified remote locks');
  assert.ok(cancelled);
  assert.equal(cancelled.type, 'warning');
  assert.deepEqual([...cancelled.buttons], ['Cancel', 'Continue']);
  assert.equal(cancelled.defaultId, 0);
  assert.equal(cancelled.cancelId, 0);
  assert.equal(cancelled.noLink, true);
  assert.match(cancelled.message, /2 unverified remote lock records/);
  assert.match(cancelled.message, /Profiles: builder-1, offload2\./);
  assert.ok(cancelled.message.endsWith('Unverified remote work may still run.'));
  assert.match(cancelled.message, /without proof that cleanup happened/);
  assert.match(cancelled.message, /no clearance of these records is claimed or promised/);
  assert.equal(cancelled.message.includes('clears'), false);
  assert.equal(cancelled.message.includes('upgrade will be attempted'), false, 'ordinary Full Quit prompts for no upgrade');
  assert.equal(cancelled.message.includes(DOMAINS[0]), false);
  assertNoSecrets(cancelled.message, 'warning');
  assert.equal(c.quits.length, 0);
  assert.equal(c.exit.isClosing(), false);
  assert.deepEqual(s.state.stopIds, []);
  assert.equal(s.state.shutdownAlls.length, 1);
  assert.equal(s.state.shutdownAlls[0].flagged, false);
  assert.ok(c.dialog.shown.some(options => options.title === 'Full quit' && options.type === 'warning'));

  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), true);
  assert.deepEqual(c.quits, ['quit']);
  assert.equal(c.exit.isClosing(), true);
  assert.deepEqual(s.state.stopIds, [], 'modern never stops a residual via /holders');
  const flagged = s.state.shutdownAlls.filter(entry => entry.flagged);
  assert.equal(flagged.length, 1, 'the modern override fires exactly once');
  assert.equal(flagged[0].search, '?ignore_unverified_remote=1');
  assert.equal(s.state.shutdownAlls.filter(entry => !entry.flagged).length, 3);
  assert.equal(s.state.drains.length, 0, 'no legacy drain on 0.56');
  assert.equal(s.state.events.includes('stop:term1'), false);
  const logs = s.logs.join('\n');
  assertNoSecrets(logs, 'logs');
  assert.ok(s.logs.includes('remote-lock rescue cancelled'));
  assert.ok(s.logs.includes('remote-lock rescue confirmed'));
  assert.equal(s.logs.some(line => line.includes('cutover rescued legacy flagged launch requested')), false);
  // Each Full Quit attempt logs its original 409 evidence once: the
  // cancelled attempt unchanged, the successful rescue replaced.
  assert.equal(s.logs.filter(line => line.startsWith('full-stop remaining ')).length, 4);
  assert.equal(s.logs.filter(line => line.startsWith('full-stop incomplete:')).length, 2);
  assert.ok(logs.includes('"lockProfile":"builder-1"'));
  assert.ok(logs.includes('cleanup is not durably recorded'));
  assert.equal(logs.includes('cancel_token'), false);
});

test('legacy recheck succeeds without proof: ordinary stop, no drain, no dead-owner proof and no flagged launch', async t => {
  const s = setupWorld(t, { mode: 'recheckLegacy' });
  await connectRunning(s, '0.55.12');
  const { runtime, answer } = await offerAndApply(s, '0.56.0');
  // The recheck stopped the 0.55.x daemon itself, so the cutover
  // continues only through the ordinary unflagged retry; that retry
  // refuses (holders active in this world) and the flow must fail
  // closed instead of granting a flagged launch.
  assert.equal(answer.ok, false);
  assert.match(answer.error, /still running after the stop request/);
  assert.equal(s.prompts.length, 1);
  assert.deepEqual(s.state.stopIds, ['term1'], 'the consented residual stop still happened');
  assert.deepEqual(s.state.drains, [], 'no legacy drain after a successful recheck');
  assert.equal(s.state.shutdownAlls.length, 2, 'initial 409 and the successful unflagged recheck');
  assert.equal(s.state.shutdownAlls.every(entry => entry.flagged === false), true);
  assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
    [['0.55.12', false], ['0.56.0', false], ['0.56.0', false]]);
  for (const start of s.starts) {
    assert.equal('WS_DASHBOARD_CUTOVER_OWNER' in start.env, false, 'no dead-owner proof on any launch');
  }
  assert.equal(s.logs.includes('remote-lock rescue recheck stopped (ordinary=true)'), true);
  assert.equal(s.logs.includes('remote-lock rescue completed (rescuedLegacy=true)'), false);
  assert.equal(s.logs.includes('cutover rescued legacy flagged launch requested'), false);
  assert.equal(s.logs.includes('cutover flagged fallback requested'), false);
  assert.equal(s.logs.filter(line => line.startsWith('full-stop remaining ')).length, 2);
  assert.equal(s.logs.filter(line => line.startsWith('full-stop incomplete:')).length, 1);
  assert.equal(fs.existsSync(runtime.dir), true);
  assert.equal(fs.existsSync(s.paths.quarantine), false);
  assertNoSecrets(s.logs.join('\n'), 'logs');
});
