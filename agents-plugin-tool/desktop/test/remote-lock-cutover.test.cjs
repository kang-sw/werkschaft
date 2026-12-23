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
const { RESCUE_MAX_BYTES } = require('../electron/remote-lock-rescue.cjs');
const { RuntimeManager } = require('../electron/runtime-manager.cjs');
const { createExitController, EXIT } = require('../electron/close.cjs');
const { PLATFORM, BINARY, World, autoClock, stageRuntime, json } = require('./runtime-harness.cjs');
const { FakeWebContents, FakeWindow, fakeDialog } = require('./e1-fakes.cjs');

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

// The frozen 0.55.x answer to the literal ?history=0 route
// (3eaa55f7 lock_routes.go: the decoded value "0" is the only one
// that skips the history snapshot): the current view only - summary
// plus active/queued local work. Its history is [] always and only
// because ?history=0 skips the snapshot; that emptiness says
// nothing about retention. The simulated 409 blockers are absent
// even from the default history below - they aged out of the
// retained >7-day window before route choice - so no history read
// at any size could ever join them 1:1. Eligibility comes from
// this view plus the original 409 evidence; no history row is
// needed or consulted.
const LOCAL_ACTIVE = 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa';
const LOCAL_QUEUED = 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb';
function currentLocksView() {
  return {
    rev: 9, can_fence: true, error: '',
    summary: { active: 1, remote_active: 0, queued: 1, has_suspect: false, has_fencing: false },
    hosts: [{ id: 'local', name: 'local', domain: '', status: '', slots: [] }],
    active: [{ attempt_id: LOCAL_ACTIVE, host_id: 'local', lane: 'default', state: 'running',
      profile: '', exec_id: 'exec_local-active-one', started_at: 1760000000000 }],
    queued: [{ attempt_id: LOCAL_QUEUED, host_id: 'local', lane: 'default', state: 'queued',
      profile: '', exec_id: 'exec_local-queued-one', started_at: 0 }],
    history: [],
  };
}

// Any other request (including the bare route) includes the full
// history snapshot, modelled here at the live 0.55.13-dev scale:
// over the 1 MiB rescue read bound, so a client that ignores the
// literal route fails closed instead of classifying. Its rows are
// unrelated newer history retained inside the window - neither
// 409 blocker appears anywhere in it (both aged out), so even a
// larger read could never join the blockers 1:1.
const UNRELATED_HISTORY_DOMAIN = '99999999-9999-4999-8999-999999999999';
function oversizedHistoryView() {
  const unrelatedNewer = { attempt_id: UNRELATED_HISTORY_DOMAIN, lane: 'default', pid: 0,
    state: 'pass', outcome: 'pass', profile: 'builder-1', exec_id: 'exec_unrelated-newer-row',
    finished_at: 1760000060000, padding: 'x'.repeat(1024) };
  return { rev: 9, can_fence: true, error: '',
    summary: { active: 1, remote_active: 0, queued: 1, has_suspect: false, has_fencing: false },
    active: currentLocksView().active, queued: currentLocksView().queued,
    history: Array.from({ length: 1100 }, () => unrelatedNewer) };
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
      // Frozen route: only the literal ?history=0 skips the history
      // snapshot. Any other spelling (bare route included) serves
      // the oversized default history and must fail the bounded
      // rescue read closed - no positive flow may ever take it.
      if (target.search !== '?history=0') return json(200, oversizedHistoryView());
      const view = state.lockViewFor ? state.lockViewFor(state.lockReads) : currentLocksView();
      state.servedHistories.push(Array.isArray(view.history) ? view.history.length : -1);
      return json(200, view);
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
      if (!state.drainNoStop) world.stop();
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
    mode: options.mode || 'rescueLegacy', contentHash: options.contentHash || HASH,
    refuseFirst56: options.refuseFirst56 !== false,
    stoppedHolders: new Set(), stopIds: [], drains: [], shutdownAlls: [], requests: [], lockReads: 0,
    servedHistories: [], lockViewFor: options.lockViewFor || null,
    drainNoStop: options.drainNoStop === true,
    events, onLocks: null, onDrain: null,
  };
  state.holders = () => [liveHolder('term1')].filter(holder => !state.stoppedHolders.has(holder.id));
  const s = { fx, world, clock, paths, env, logs, prompts, notices, starts, state, cutoverAsks: 0, forceRetries: [], recoverCalls: [] };
  wrapWorld(world, state, s);
  // Fake OS process seams for the direct stop: the recorded port is
  // owned by the world daemon while it runs, and the captured
  // instance is the staged ws-mcp image whose hash health reports.
  const defaultCutoverTools = {
    ownPid: 999999,
    async probe(pid) {
      return world.daemon && world.daemon.pid === pid
        ? { pid, startToken: 'boot-1', imagePath: '/cache/stage/ws-mcp', imageHash: state.contentHash } : null;
    },
    async listenerPid(port) {
      return world.daemon && world.daemon.port === port ? world.daemon.pid : null;
    },
    async exitStatus(snap) {
      return { gone: !world.daemon || (snap && world.daemon.pid !== snap.pid) };
    },
    async terminate() { world.stop(); return { ok: true }; },
  };
  s.manager = new RuntimeManager({
    paths, resourcesDir: fx.appRoot, apiVersion: 1, shellVersion: '0.56.0',
    platform: PLATFORM, arch: 'arm64', env, fetch: world.fetch, spawn: world.spawn,
    now: clock.now, timers: clock.timers, random: () => 0.5, log: message => logs.push(message),
    python: async () => true, setCookie: async () => true,
    confirmCutoverStopHolders: async () => { s.cutoverAsks++; return options.confirmCutover ? options.confirmCutover() : true; },
    cutoverProcessTools: options.cutoverProcessTools || defaultCutoverTools,
    confirmRemoteLockRescue: async prompt => {
      prompts.push(prompt);
      if (options.confirmRescue) return options.confirmRescue(prompt);
      return true;
    },
    confirmCutoverForceStop: async context => {
      s.forceRetries.push(context);
      return options.forceRetry ? options.forceRetry(context) : false;
    },
    daemonRecover: async (action, opts) => {
      s.recoverCalls.push({ action, candidate: opts && opts.candidate ? (opts.candidate.versionText || null) : null });
      if (options.daemonRecover) return options.daemonRecover(action, opts);
      let floorText = null;
      try { floorText = fs.readFileSync(path.join(world.dashboard, 'daemon-minor-floor'), 'utf8').trim(); } catch {}
      if (floorText !== null && floorText !== '' && !/^\d+\.\d+$/.test(floorText)) {
        return { ok: false, crossing: false, sub_reason: 'floor_unknown' };
      }
      if (action === 'inspect') {
        return floorText && floorText !== '0.55'
          ? { ok: true, crossing: false, floor: floorText, sub_reason: 'below_floor' }
          : { ok: true, crossing: true, floor: '0.55' };
      }
      if (action === 'cutover') {
        if (floorText && floorText !== '0.55') return { ok: false, crossing: false, sub_reason: 'below_floor', floor: floorText };
        return { ok: false, crossing: true, sub_reason: 'termination_failed', survivors: [{ pid: 4242, image: 'ws-mcp.exe' }] };
      }
      return { ok: false, crossing: false, sub_reason: 'helper_failed' };
    },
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

// The close controller shares the manager's autoClock instead of a
// separate manually fired FakeClock: the 180 s full-stop bound then
// only fires after the autoClock's own causal rule (event loop quiet
// for a full countdown and no fakeChild work pending), so the real
// in-process async RuntimeManager/mock work always reaches the rescue
// dialog (or settles) before the bound can fire. A one-tick manual
// drive fired the bound ahead of that work and raced the dialog.
function closeController(s, responses) {
  const dialog = fakeDialog(responses);
  const window = new FakeWindow(new FakeWebContents('file:///app/ui/index.html'));
  const quits = [];
  const exit = createExitController({
    app: { exit() {} }, dialog, getWindows: () => [window], getMainWindow: () => window,
    runtime: s.manager, timers: s.clock.timers, now: s.clock.now, quit: () => quits.push('quit'),
    isLocalUrl: () => true,
  });
  return { exit, dialog, quits, run: promise => promise };
}

function assertNoSecrets(text, label) {
  for (const secret of ['SECRET_TOKEN', 'SECRET_ADDRESS', HASH, 'INHERITED_SECRET']) {
    assert.equal(text.includes(secret), false, `${label}: ${secret}`);
  }
}

// Every locks GET in a flow must hit the literal ?history=0 route;
// the exact count keeps the check nonvacuous (inspect, post-consent
// revalidation and the 409 recheck are separate reads).
function assertLiteralLockReads(s, count) {
  const reads = s.state.requests.filter(request => request.path === '/api/locks');
  assert.equal(reads.length, count, 'nonvacuous locks-read count');
  assert.equal(s.state.lockReads, count);
  assert.ok(reads.every(request => request.search === '?history=0'),
    'every lock GET uses the literal ?history=0 route');
}

// One unsafe current view per classifier arm, injected at exactly
// one read of a flow (the full violation matrix lives in the unit
// tests): nonzero summary, an exact blocker in active, or a remote
// profile entry in queued on an unrelated domain.
function unsafeCurrentView(kind) {
  const view = currentLocksView();
  if (kind === 'summary') view.summary.remote_active = 1;
  if (kind === 'blocker-active') view.active.push({ attempt_id: DOMAINS[0], host_id: 'local',
    lane: 'default', state: 'running', profile: '', exec_id: 'exec_blocker', started_at: 1760000000000 });
  if (kind === 'remote-queued') view.queued.push({ attempt_id: '77777777-7777-4777-8777-777777777777',
    host_id: 'remote', lane: 'default', state: 'queued', profile: 'offload2',
    exec_id: 'exec_remote-queued', started_at: 0 });
  return view;
}

function assertNoLegacyHandoff(s, answer) {
  assert.equal(answer.ok, false);
  assert.deepEqual(s.state.drains, [], 'no legacy drain on refusal');
  assert.equal(s.state.shutdownAlls.every(entry => entry.flagged === false), true,
    'no flagged shutdown/all on refusal');
  assert.equal(s.starts.some(start => start.flagged), false, 'no flagged launch on refusal');
  assert.equal(s.logs.some(line => line.startsWith('cutover direct flagged launch requested')), false);
  assert.equal(s.manager.pinned().version, '0.55.12');
  assertNoSecrets(s.logs.join('\n'), 'logs');
}

test('explicit 0.55.12 cutover: one consent, 409 then /shutdown upgrade drain, exact proof env, direct flagged launch once (no rescue modal/dance)', async t => {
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
  assert.equal(s.cutoverAsks, 1, 'exactly one consent prompt for the whole cutover');
  assert.equal(s.prompts.length, 0, 'no second remote-lock rescue modal on cutover');
  assert.deepEqual(s.state.stopIds, [], 'desktop never stops holders via /holders on cutover; Go handles holders');
  assert.equal(s.state.lockReads, 0, 'cutover never reads the locks view (no snapshot dance)');
  assert.equal(s.state.requests.some(request => request.path === '/api/locks'), false);
  assert.equal(s.state.requests.some(request => request.path === '/holders/term1/stop'), false);
  assert.equal(s.state.drains.length, 1);
  const drain = s.state.drains[0].headers;
  assert.equal(drain['X-WS-Caller-Version'], '0.56.0');
  assert.equal(drain['X-WS-Shutdown-Intent'], 'upgrade');
  assert.equal(drain.Authorization, `Bearer ${owner.token}`);
  assert.equal(s.state.shutdownAlls.every(entry => entry.flagged === false), true, 'no modern flag on 0.55.x');
  assert.equal(s.state.shutdownAlls.length, 1, 'one best-effort /shutdown/all, no recheck, no modern flag');
  assert.ok(s.state.events.indexOf('shutdownAll:unflagged') < s.state.events.indexOf('drain'));
  assert.equal(s.manager.pinned().version, '0.56.0');
  assert.equal(s.manager.runtimeUpdateState().pending, null);
  assert.equal(fs.existsSync(s.paths.quarantine), false);
  const logs = s.logs.join('\n');
  assertNoSecrets(logs, 'logs');
  for (const line of ['cutover stop consent confirmed',
    'cutover direct stop step=proof result=captured',
    'cutover direct stop step=shutdown-all result=incomplete',
    'cutover direct stop step=shutdown-upgrade result=accepted',
    'cutover direct stop step=exit-wait result=exited',
    'full-stop outcome (kind=stopped exited=true)',
    'cutover direct flagged launch requested (proof=captured)']) assert.ok(s.logs.includes(line), line);
  assert.equal(s.logs.some(line => line.includes('remote-lock rescue')), false);
  // The initial 409 evidence survives the successful drain exactly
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
  assert.equal(s.prompts.length, 0, 'no rescue modal on cutover');
  assert.equal(s.cutoverAsks, 1);
  assert.equal(s.state.lockReads, 0, 'no locks snapshot reads on cutover');
  assert.deepEqual(s.state.stopIds, []);
  assertNoSecrets(s.logs.join('\n'), 'logs');
});

test('explicit legacy cutover decline: the one consent is cancelled, no destructive action at all, pending kept', async t => {
  const s = setupWorld(t, { mode: 'rescueLegacy', confirmCutover: async () => false });
  await connectRunning(s, '0.55.12');
  const { runtime, answer } = await offerAndApply(s, '0.56.0');
  assert.equal(answer.ok, false);
  assertNoLegacyHandoff(s, answer);
  assert.match(answer.error, /Active 0\.55\.x sessions or holders must stop before 0\.56\.0 can start/);
  assert.equal(s.cutoverAsks, 1, 'the cutover consent was asked exactly once');
  assert.equal(s.prompts.length, 0, 'no rescue modal exists to decline separately');
  assert.equal(s.state.lockReads, 0);
  assert.deepEqual(s.state.stopIds, []);
  assert.deepEqual(s.state.drains, []);
  assert.equal(s.state.shutdownAlls.length, 0, 'decline sends no stop request at all');
  assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
    [['0.55.12', false], ['0.56.0', false]]);
  assert.equal(s.manager.pinned().version, '0.55.12');
  assert.deepEqual(s.manager.runtimeUpdateState().pending, { version: '0.56.0', current: '0.55.12',
    channel: 'stable', minorChange: true });
  assert.equal(fs.existsSync(runtime.dir), true);
  assert.equal(fs.existsSync(s.paths.quarantine), false);
  assert.ok(s.logs.includes('cutover stop consent cancelled'));
  assert.equal(s.logs.includes('full-stop requested'), false, 'nothing destructive was requested');
  assert.equal(s.logs.some(line => line.startsWith('cutover direct stop')), false);
  assert.equal(s.logs.some(line => line.startsWith('cutover direct flagged launch requested')), false);
  assert.equal(s.logs.some(line => line.includes('remote-lock rescue')), false);
  assertNoSecrets(s.logs.join('\n'), 'logs');
});

test('mixed/unknown 409 blockers no longer gate cutover; a floor committed during consent aborts before any stop', async t => {
  { // Mixed local/attached blocker shape: the direct stop never
    // classifies remaining items — 409 -> /shutdown drain -> flagged.
    const s = setupWorld(t, { mode: 'mixed' });
    await connectRunning(s, '0.55.12');
    const { answer } = await offerAndApply(s, '0.56.0');
    assert.deepEqual(answer, { ok: true });
    assert.equal(s.prompts.length, 0);
    assert.equal(s.state.lockReads, 0);
    assert.deepEqual(s.state.stopIds, []);
    assert.equal(s.state.drains.length, 1);
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false], ['0.56.0', true]]);
  }
  { // Floor committed during consent: the post-consent recheck
    // aborts before anything destructive is sent.
    let s;
    s = setupWorld(t, { mode: 'rescueLegacy',
      confirmCutover: async () => { fs.writeFileSync(s.floorFile, '0.56\n'); return true; } });
    await connectRunning(s, '0.55.12');
    const { answer } = await offerAndApply(s, '0.56.0');
    assert.equal(answer.ok, false);
    assert.match(answer.error, /could not be stopped automatically/);
    assert.equal(s.forceRetries.length, 0, 'below_floor from the helper never reaches the OS-refusal dialog');
    assert.equal(s.prompts.length, 0);
    assert.equal(s.state.lockReads, 0);
    assert.deepEqual(s.state.stopIds, []);
    assert.deepEqual(s.state.drains, []);
    assert.equal(s.state.shutdownAlls.length, 0, 'the floor recheck precedes every destructive step');
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false]]);
  }
});

test('direct stop drain: a 0.55 successor delegates to the helper without flagging; a floor committed during the drain revalidates under the Go floor', async t => {
  { // Replacement 0.55.9 successor after the drain: helper refuses (synthetic OS failure), abort without touching it.
    let s;
    s = setupWorld(t, { mode: 'rescueLegacy' });
    s.state.onDrain = () => { s.world.run({ version: '0.55.9' }); };
    await connectRunning(s, '0.55.12');
    const { runtime, answer } = await offerAndApply(s, '0.56.0');
    assert.equal(answer.ok, false);
    assert.match(answer.error, /could not be stopped automatically/);
    assert.equal(s.state.lockReads, 0, 'no locks reads on the direct path');
    assert.equal(s.state.drains.length, 1);
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false]]);
    assert.equal(s.logs.some(line => line.startsWith('cutover direct flagged launch requested')), false);
    assert.equal(s.forceRetries.length, 1, 'only the OS-refusal action dialog is offered');
    assert.equal(s.forceRetries[0].subReason, 'termination_failed');
    assert.equal(fs.existsSync(runtime.dir), true);
  }
  { // Floor committed during the drain, no successor: the flagged launch
    // revalidates under the Go floor (candidate at the floor admits).
    let s;
    s = setupWorld(t, { mode: 'rescueLegacy' });
    s.state.onDrain = () => { fs.writeFileSync(s.floorFile, '0.56\n'); };
    await connectRunning(s, '0.55.12');
    const { answer } = await offerAndApply(s, '0.56.0');
    assert.deepEqual(answer, { ok: true });
    assert.equal(s.state.lockReads, 0, 'no locks reads on the direct path');
    assert.equal(s.state.drains.length, 1);
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false], ['0.56.0', true]]);
    assert.equal(s.forceRetries.length, 0);
  }
});

test('ordinary legacy Full Quit via close+RuntimeManager never offers rescue and never stops holders or drains', async t => {
  const s = setupWorld(t, { mode: 'rescueLegacy' });
  await connectRunning(s, '0.55.12');
  const c = closeController(s, [1, 0]);
  assert.equal(await c.run(c.exit.exit(EXIT.FULL_QUIT)), false);
  assert.equal(c.dialog.shown.some(options => options.title === 'Unverified remote jobs detected'), false);
  assert.ok(c.dialog.shown.at(-1).message.includes('could not be stopped'));
  assert.equal(c.quits.length, 0);
  assert.equal(c.exit.isClosing(), false);
  assert.equal(s.state.lockReads, 0, 'ordinary legacy Full Quit never reads the locks view');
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
  const cancelled = c.dialog.shown.find(options => options.title === 'Unverified remote jobs detected');
  assert.ok(cancelled);
  assert.equal(cancelled.type, 'warning');
  assert.deepEqual([...cancelled.buttons], ['Cancel', 'Continue']);
  assert.equal(cancelled.defaultId, 0);
  assert.equal(cancelled.cancelId, 0);
  assert.equal(cancelled.noLink, true);
  assert.match(cancelled.message, /^2 remote job records could not be verified as finished\./);
  assert.match(cancelled.message, /Profiles: builder-1, offload2\./);
  assert.ok(cancelled.message.endsWith('Unverified remote work may still be running.'));
  assert.ok(cancelled.message.endsWith('Continuing will stop the background service without confirming remote cleanup. Unverified remote work may still be running.'));
  assert.equal(cancelled.message.includes('attempt the upgrade'), false, 'ordinary Full Quit prompts for no upgrade');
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
  assertLiteralLockReads(s, 4);
  assert.deepEqual(s.state.servedHistories, [0, 0, 0, 0]);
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

test('legacy 409 then drain: direct flagged launch with proof, no rescue recheck or holder stop ever consulted', async t => {
  const s = setupWorld(t, { mode: 'recheckLegacy' });
  const owner = await connectRunning(s, '0.55.12');
  const { answer } = await offerAndApply(s, '0.56.0');
  // The direct stop never rechecks /shutdown/all: the 409 goes
  // straight to the /shutdown upgrade drain, which stops the
  // 0.55.x daemon, and the flagged launch carries the owner proof.
  assert.deepEqual(answer, { ok: true });
  assert.equal(s.prompts.length, 0);
  assert.equal(s.cutoverAsks, 1);
  assert.deepEqual(s.state.stopIds, [], 'no consented residual stop on the direct path');
  assert.equal(s.state.drains.length, 1, 'the /shutdown upgrade drain stopped the 0.55.x daemon');
  assert.equal(s.state.shutdownAlls.length, 1, 'one best-effort /shutdown/all only');
  assert.equal(s.state.lockReads, 0);
  assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
    [['0.55.12', false], ['0.56.0', false], ['0.56.0', true]]);
  assert.equal(s.starts[2].env.WS_DASHBOARD_CUTOVER_OWNER,
    JSON.stringify({ pid: owner.pid, version: '0.55.12', content_hash: HASH }));
  assert.equal(s.logs.some(line => line.includes('remote-lock rescue')), false);
  assert.equal(s.logs.filter(line => line.startsWith('full-stop remaining ')).length, 2);
  assert.equal(s.logs.filter(line => line.startsWith('full-stop incomplete:')).length, 1);
  assert.equal(fs.existsSync(s.paths.quarantine), false);
  assertNoSecrets(s.logs.join('\n'), 'logs');
});

test('cutover never reads the locks view; invalid health hash means the flagged launch carries no proof', async t => {
  for (const kind of ['summary', 'blocker-active', 'remote-queued']) {
    // Every unsafe view shape that used to refuse the rescue at some
    // read: the direct path reads none of them and proceeds.
    const s = setupWorld(t, { mode: 'rescueLegacy',
      lockViewFor: () => unsafeCurrentView(kind) });
    await connectRunning(s, '0.55.12');
    const { answer } = await offerAndApply(s, '0.56.0');
    assert.deepEqual(answer, { ok: true }, kind);
    assert.equal(s.state.lockReads, 0, `${kind}: the unsafe view is never even read`);
    assert.equal(s.prompts.length, 0, kind);
    assert.deepEqual(s.state.stopIds, [], kind);
    assert.equal(s.state.drains.length, 1, kind);
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false], ['0.56.0', true]], kind);
  }
  { // Invalid owner proof source: /health carries no 64-hex content
    // hash, so no proof is captured; the graceful drain still stops
    // the daemon and the flagged launch simply carries none.
    const s = setupWorld(t, { mode: 'rescueLegacy', contentHash: 'z'.repeat(64) });
    await connectRunning(s, '0.55.12');
    const { answer } = await offerAndApply(s, '0.56.0');
    assert.deepEqual(answer, { ok: true });
    assert.equal(s.prompts.length, 0);
    assert.deepEqual(s.state.stopIds, []);
    assert.equal(s.state.drains.length, 1);
    assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
      [['0.55.12', false], ['0.56.0', false], ['0.56.0', true]]);
    assert.equal('WS_DASHBOARD_CUTOVER_OWNER' in s.starts[2].env, false, 'no proof invented from invalid health');
    assert.ok(s.logs.includes('cutover direct stop step=proof result=unavailable'));
    assert.ok(s.logs.includes('cutover direct flagged launch requested (proof=none)'));
    assertNoSecrets(s.logs.join('\n'), 'logs');
  }
});

test('direct stop stall: only the verified prior daemon pid is terminated, then flagged once with proof', async t => {
  const terminates = [];
  let s;
  const tools = {
    ownPid: 999999,
    async probe(pid) {
      return { pid, startToken: 'boot-1', imagePath: '/cache/stage/ws-mcp', imageHash: HASH };
    },
    async listenerPid(port) {
      return s.world.daemon && s.world.daemon.port === port ? s.world.daemon.pid : null;
    },
    async exitStatus(snap) {
      return { gone: !s.world.daemon || (snap && s.world.daemon.pid !== snap.pid) };
    },
    async terminate(snapshot, opts) {
      terminates.push([snapshot, opts]);
      s.world.stop();
      return { ok: true };
    },
  };
  // /shutdown/all 409s and the /shutdown drain answers 202 without
  // the daemon exiting: graceful stop stalls, so the verified
  // instance snapshot captured before any destructive step is the
  // only process that may be terminated.
  s = setupWorld(t, { mode: 'rescueLegacy', drainNoStop: true, cutoverProcessTools: tools });
  const owner = await connectRunning(s, '0.55.12');
  const { answer } = await offerAndApply(s, '0.56.0');
  assert.deepEqual(answer, { ok: true });
  assert.equal(terminates.length, 1);
  assert.equal(terminates[0][0].pid, owner.pid, 'only the bound prior daemon pid');
  assert.deepEqual(terminates[0][1], { force: false });
  assert.equal(s.state.drains.length, 1, 'graceful steps ran first and stalled');
  assert.deepEqual(s.starts.map(start => [start.version, start.flagged]),
    [['0.55.12', false], ['0.56.0', false], ['0.56.0', true]]);
  assert.equal(s.starts[2].env.WS_DASHBOARD_CUTOVER_OWNER,
    JSON.stringify({ pid: owner.pid, version: '0.55.12', content_hash: HASH }));
  assert.ok(s.logs.includes('cutover direct stop step=exit-wait result=stalled'));
  assert.ok(s.logs.includes('cutover direct stop step=process-verify result=verified'));
  assert.ok(s.logs.includes('cutover direct stop step=process-terminate result=issued'));
  assert.equal(s.prompts.length, 0);
  assertNoSecrets(s.logs.join('\n'), 'logs');
});
