'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const crypto = require('node:crypto');
const ep = require('../electron/daemon-endpoint.cjs');
const { tmp, autoClock } = require('./runtime-harness.cjs');

// A real dashboard stand-in on 127.0.0.1 with a recorded endpoint.
async function dashboard(t, overrides = {}) {
  const root = tmp(t, 'werkschaft-endpoint-');
  fs.mkdirSync(path.join(root, 'dashboard'));
  const state = { service: 'ws-dashboard', pid: 4242, version: '0.50.1', started_at: '2026-11-29T00:00:00Z',
    token: crypto.randomBytes(32).toString('hex'), seen: [], ...overrides };
  const server = http.createServer((req, res) => {
    let body = '';
    req.on('data', chunk => { body += chunk; });
    req.on('end', () => {
      state.seen.push({ method: req.method, url: req.url, headers: req.headers, body });
      const send = (status, value, raw) => { res.writeHead(status, { 'content-type': 'application/json' }); res.end(raw ?? JSON.stringify(value)); };
      const authed = req.headers.authorization === `Bearer ${state.token}`;
      if (state.route && state.route(req, send, body)) return;
      if (req.url === '/health') return send(200, { service: state.service, pid: state.pid, port: state.healthPort ?? state.port, version: state.version, started_at: state.started_at });
      if (req.url === '/auth/cookie') return authed ? send(200, { name: 'ws_session', value: 'abc123', maxAge: 600 }) : send(401, {});
      if (req.url === '/auth/link') return authed ? send(200, { url: `http://127.0.0.1:${state.port}${JSON.parse(body).path}?login=tok` }) : send(401, {});
      send(404, {});
    });
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(() => new Promise(resolve => server.close(resolve)));
  state.port = server.address().port;
  const record = (extra = {}) => fs.writeFileSync(path.join(root, 'dashboard', 'endpoint.json'),
    JSON.stringify({ port: state.port, pid: state.pid, token: state.token, ...extra }));
  record();
  return { root, state, record, io: { fetch: globalThis.fetch, timers: { setTimeout, clearTimeout }, now: Date.now } };
}

test('discoverAt: a healthy, recorded dashboard', async (t) => {
  const { root, state, io } = await dashboard(t);
  const daemon = await ep.discoverAt(root, io);
  assert.equal(daemon.url, `http://127.0.0.1:${state.port}/`);
  assert.equal(daemon.origin, `http://127.0.0.1:${state.port}`);
  assert.equal(daemon.version, '0.50.1');
  assert.equal(daemon.startedAt, '2026-11-29T00:00:00Z');
  assert.equal(await daemon.isHealthy(), true);
  assert.equal(await daemon.isCurrent(), true);
  assert.ok(daemon.equals(await ep.discoverAt(root, io)));
  assert.equal(JSON.stringify(daemon).includes(state.token), true, 'the record carries the bearer; callers must never log it');
});

test('health from another service is refused', async (t) => {
  const { root, state, io } = await dashboard(t, { service: 'something-else' });
  await assert.rejects(ep.discoverAt(root, io), /not from the recorded dashboard daemon/);
  state.service = 'ws-dashboard';
  state.pid = 999; // health pid differs from the record
  await assert.rejects(ep.checkHealth(io.fetch, ep.readEndpoint(root)), /not from the recorded dashboard daemon/);
});

test('a port mismatch in health is refused; an absent health port is allowed', async (t) => {
  const { root, state, io } = await dashboard(t);
  state.healthPort = 1;
  await assert.rejects(ep.discoverAt(root, io), /not from the recorded/);
  state.healthPort = null;
  assert.equal((await ep.discoverAt(root, io)).version, '0.50.1');
});

test('a version change makes the pinned daemon unhealthy', async (t) => {
  const { root, state, io } = await dashboard(t);
  const daemon = await ep.discoverAt(root, io);
  state.version = '0.51.0';
  assert.equal(await daemon.isHealthy(), false);
  state.version = '0.50.1';
  state.started_at = '2026-11-29T00:00:01Z';
  assert.equal(await daemon.isHealthy(), false);
});

test('isCurrent is false once the endpoint record changes', async (t) => {
  const { root, record, io } = await dashboard(t);
  const daemon = await ep.discoverAt(root, io);
  record({ token: 'f'.repeat(64) });
  assert.equal(await daemon.isHealthy(), true);
  assert.equal(await daemon.isCurrent(), false);
});

test('endpointUnchanged/endpointReplaced compare privately inside the Daemon', async (t) => {
  const { root, state, record, io } = await dashboard(t);
  const daemon = await ep.discoverAt(root, io);
  assert.equal(daemon.endpointUnchanged(), true);
  assert.equal(daemon.endpointReplaced(), false);
  record({ token: 'f'.repeat(64) });
  assert.equal(daemon.endpointUnchanged(), false);
  assert.equal(daemon.endpointReplaced(), true, 'a record naming another daemon is a replacement');
  record();
  assert.equal(daemon.endpointUnchanged(), true);
  fs.rmSync(path.join(root, 'dashboard', 'endpoint.json'));
  assert.equal(daemon.endpointUnchanged(), false, 'a missing record is not unchanged');
  assert.equal(daemon.endpointReplaced(), false, 'a missing record is not a replacement');
  assert.equal(JSON.stringify(daemon.endpointReplaced()).includes(state.token), false);
});

test('cutoverOwnerProof re-reads fresh health instead of construction-time fields', async (t) => {
  const { root, state, io } = await dashboard(t, {
    version: '0.55.12',
    route(req, send) {
      if (req.url === '/health') {
        send(200, { service: this.service, pid: this.pid, port: this.port, version: this.version,
          started_at: this.started_at, content_hash: this.hash });
        return true;
      }
    },
  });
  state.hash = 'a'.repeat(64);
  const daemon = await ep.discoverAt(root, io);
  assert.equal(daemon.contentHash, 'a'.repeat(64));
  state.hash = 'b'.repeat(64);
  assert.deepEqual(await daemon.cutoverOwnerProof(),
    { pid: state.pid, version: '0.55.12', content_hash: 'b'.repeat(64) },
    'the proof carries the fresh health hash, not the stale field');
  state.version = '0.56.0';
  assert.equal(await daemon.cutoverOwnerProof(), null, 'a non-0.55.x fresh answer proves nothing');
});

test('readEndpoint validates and bounds the record', async (t) => {
  const root = tmp(t, 'werkschaft-endpoint-');
  fs.mkdirSync(path.join(root, 'dashboard'));
  const file = path.join(root, 'dashboard', 'endpoint.json');
  assert.throws(() => ep.readEndpoint(root), /No readable dashboard endpoint/);
  fs.writeFileSync(file, '{"port":0,"pid":1}');
  assert.throws(() => ep.readEndpoint(root), /port or PID/);
  fs.writeFileSync(file, '{"port":"80","pid":1}');
  assert.throws(() => ep.readEndpoint(root), /Invalid dashboard endpoint/);
  fs.writeFileSync(file, `{"port":80,"pid":1,"pad":"${'x'.repeat(70 * 1024)}"}`);
  assert.throws(() => ep.readEndpoint(root), /too large/);
  fs.writeFileSync(file, '{"port":80,"pid":1}');
  assert.deepEqual(ep.readEndpoint(root), { port: 80, pid: 1, token: null });
});

test('browser cookie and login link use the verified bearer', async (t) => {
  const { root, state, io } = await dashboard(t);
  const daemon = await ep.discoverAt(root, io);
  assert.deepEqual(await daemon.browserCookie(), { name: 'ws_session', value: 'abc123', maxAge: 600 });
  const link = await daemon.browserLoginLink('/s/host0/');
  assert.equal(new URL(link).searchParams.get('login'), 'tok');
  const cookieCall = state.seen.find(item => item.url === '/auth/cookie');
  assert.equal(cookieCall.method, 'POST');
  assert.equal(cookieCall.headers.authorization, `Bearer ${state.token}`);
});

test('an invalid cookie or link answer is refused; a 404 means unsupported', async (t) => {
  const { root, state, io } = await dashboard(t);
  const daemon = await ep.discoverAt(root, io);
  state.route = (req, send) => {
    if (req.url === '/auth/cookie') { send(200, { name: 'bad name', value: 'x', maxAge: 1 }); return true; }
    if (req.url === '/auth/link') { send(200, { url: 'http://evil.example/?login=1' }); return true; }
    return false;
  };
  await assert.rejects(daemon.browserCookie(), /Invalid dashboard browser cookie/);
  await assert.rejects(daemon.browserLoginLink('/'), /Invalid dashboard browser login link/);
  state.route = (req, send) => { if (req.url.startsWith('/auth/')) { send(404, {}); return true; } return false; };
  assert.equal(await daemon.browserCookie(), null);
  assert.equal(await daemon.browserLoginLink('/'), null);
});

test('responses larger than the bound are refused', async (t) => {
  const { root, state, io } = await dashboard(t);
  const daemon = await ep.discoverAt(root, io);
  state.route = (req, send) => { if (req.url === '/auth/cookie') { send(200, null, `{"pad":"${'x'.repeat(80 * 1024)}"}`); return true; } return false; };
  await assert.rejects(daemon.browserCookie(), /browser login request failed/);
});

test('predecessor identity has sorted keys and hashes the bearer', async (t) => {
  const { root, state, io } = await dashboard(t);
  const daemon = await ep.discoverAt(root, io);
  const identity = daemon.predecessor();
  assert.deepEqual(Object.keys(identity), ['pid', 'port', 'started_at', 'token_sha256', 'version']);
  assert.equal(identity.token_sha256, crypto.createHash('sha256').update(state.token).digest('hex'));
  assert.equal(JSON.stringify(identity).includes(state.token), false);
});

test('full stop classification follows endpoint.rs', () => {
  const body = value => Buffer.from(JSON.stringify(value));
  assert.deepEqual(ep.classifyFullStop(202, body({ shutting_down: true, remaining: [] })), { kind: 'stopped' });
  assert.deepEqual(ep.classifyFullStop(202, body({ shutting_down: true, remaining: ['x'] })), { kind: 'unknown' });
  assert.deepEqual(ep.classifyFullStop(409, body({ remaining: ['a', 'b'] })), { kind: 'incomplete', remaining: 2, remainingItems: [] });
  // A 409 claiming shutting_down is contradictory: unknown, with
  // diagnostics preserved and no rescue evidence attached.
  const shutting409 = ep.classifyFullStop(409, body({ shutting_down: true, remaining: ['a'] }));
  assert.deepEqual(shutting409, { kind: 'unknown', remaining: 1, remainingItems: [] });
  assert.equal('rescueSource' in shutting409, false);
  assert.deepEqual(ep.classifyFullStop(409, body({ remaining: [
    { id: 'hjob', pid: 4200, attached: true, cause: 'token', lock_domain: '3f8a1c2e-1234-4a5b-8c9d-0123456789ab', error: 'the holder still runs after the stop', session: { cancel_token: 'SECRET_SESSION' } },
    'not-a-record',
    { error: 'Bearer SECRET_TOKEN' },
  ] })), { kind: 'incomplete', remaining: 3, remainingItems: [
    { id: 'hjob', pid: 4200, attached: true, cause: 'token', lockDomain: '3f8a1c2e-1234-4a5b-8c9d-0123456789ab', error: 'the holder still runs after the stop' },
    { error: 'error_redacted' },
  ] });
  assert.deepEqual(ep.classifyFullStop(404, body({})), { kind: 'unsupported' });
  assert.deepEqual(ep.classifyFullStop(401, body({ error: 'login_required' })), { kind: 'unsupported' });
  assert.deepEqual(ep.classifyFullStop(401, body({})), { kind: 'unauthorized' });
  assert.deepEqual(ep.classifyFullStop(503, body({ error: 'shutting_down' })), { kind: 'already-stopping' });
  assert.deepEqual(ep.classifyFullStop(500, Buffer.from('x')), { kind: 'unknown' });
});

test('a stopped answer carries the daemon\'s external-client count only when it is valid', () => {
  const body = value => Buffer.from(JSON.stringify(value));
  const stopped = extra => ep.classifyFullStop(202, body({ shutting_down: true, remaining: [], ...extra }));
  assert.deepEqual(stopped({ proxy_sessions: 3 }), { kind: 'stopped', proxySessions: 3 });
  assert.deepEqual(stopped({ proxy_sessions: 0 }), { kind: 'stopped', proxySessions: 0 });
  // An older daemon omits the field: unknown, never a guessed zero.
  assert.deepEqual(stopped({}), { kind: 'stopped' });
  for (const malformed of [-1, 1.5, '2', null, true, [1], { n: 1 }, 2 ** 60]) {
    assert.deepEqual(stopped({ proxy_sessions: malformed }), { kind: 'stopped' }, JSON.stringify(malformed));
  }
  // The count never turns a refusal into a stop.
  assert.deepEqual(ep.classifyFullStop(202, body({ shutting_down: false, remaining: [], proxy_sessions: 1 })), { kind: 'unknown' });
});

test('waitStopped polls with injected timers until the record is gone', async (t) => {
  const { root, state, io } = await dashboard(t);
  const daemon = await ep.discoverAt(root, io);
  const clock = autoClock();
  const fake = new ep.Daemon({ url: daemon.url, version: daemon.version, root, endpoint: daemon.endpoint, startedAt: daemon.startedAt },
    { fetch: globalThis.fetch, timers: clock.timers, now: clock.now });
  const start = clock.now();
  assert.equal(await fake.waitStopped(1000), false);
  assert.ok(clock.now() - start >= 1000);
  state.version = 'gone';
  fs.rmSync(path.join(root, 'dashboard', 'endpoint.json'));
  assert.equal(await fake.waitStopped(1000), true);
  assert.equal(await fake.successor(), null);
});

test('activeCacheRoot honours WS_CACHE_HOME, else ~/.cache/ws@kang-sw-devenv', () => {
  assert.equal(ep.activeCacheRoot({ env: { WS_CACHE_HOME: '/nonexistent/c' }, platform: 'darwin' }), '/nonexistent/c');
  assert.equal(ep.activeCacheRoot({ env: { HOME: '/nonexistent/h' }, platform: 'darwin' }), path.posix.join('/nonexistent/h', '.cache', 'ws@kang-sw-devenv'));
  assert.equal(ep.activeCacheRoot({ env: { WS_CACHE_HOME: 'rel' }, platform: 'darwin', cwd: '/nonexistent/w' }), path.posix.join('/nonexistent/w', 'rel'));
  assert.throws(() => ep.activeCacheRoot({ env: {}, platform: 'darwin' }), /Home directory/);
});

test('Windows cache roots retain Windows semantics on every test host', () => {
  const env = { USERPROFILE: 'C:\\Users\\a', HOME: '/wrong' };
  assert.equal(ep.activeCacheRoot({ platform: 'win32', env }), 'C:\\Users\\a\\.cache\\ws@kang-sw-devenv');
  assert.equal(ep.activeCacheRoot({ platform: 'win32', env: { ...env, WS_CACHE_HOME: 'E:\\Cache' }, cwd: 'C:\\App' }), 'E:\\Cache');
  assert.equal(ep.activeCacheRoot({ platform: 'win32', env: { ...env, WS_CACHE_HOME: 'relative' }, cwd: 'C:\\App' }), 'C:\\App\\relative');
  assert.equal(ep.activeCacheRoot({ platform: 'win32', env: { WS_CACHE_HOME: '\\\\server\\share\\ws' }, cwd: 'C:\\App' }), '\\\\server\\share\\ws');
});

test('health retains replacement metadata and shutdown authenticates daemon-only route', async t => {
  const { root, state, io } = await dashboard(t, {
    route(req, send) {
      if (req.url === '/health') {
        send(200, { service: this.service, pid: this.pid, port: this.port, version: this.version,
          started_at: this.started_at, build_time: 1700000000123, content_hash: 'a'.repeat(64) });
        return true;
      }
      if (req.url === '/shutdown') { send(202, {}); return true; }
    },
  });
  const daemon = await ep.discoverAt(root, io);
  assert.equal(daemon.buildTime, 1700000000123);
  assert.equal(daemon.contentHash, 'a'.repeat(64));
  await daemon.shutdown({ callerVersion: '0.55.7', intent: 'pre-update-drain' });
  const shutdown = state.seen.find(r => r.url === '/shutdown');
  assert.equal(shutdown.method, 'POST');
  assert.equal(shutdown.headers['x-ws-caller-version'], '0.55.7');
  assert.equal(shutdown.headers['x-ws-shutdown-intent'], 'pre-update-drain');
  assert.equal(shutdown.headers.authorization, `Bearer ${state.token}`);
  assert.equal(state.seen.some(r => r.url === '/shutdown/all'), false);
});


test('hung health is aborted by the two-second pre-drain budget', async t => {
  const { root, io } = await dashboard(t);
  const controller = new AbortController();
  t.mock.method(AbortSignal, 'timeout', ms => {
    assert.equal(ms, 2000);
    return controller.signal;
  });
  let entered;
  const ready = new Promise(resolve => { entered = resolve; });
  const pending = ep.discoverAt(root, { ...io, fetch: async (_url, { signal }) => {
    entered();
    return new Promise((resolve, reject) => signal.addEventListener('abort', () => reject(signal.reason), { once: true }));
  } });
  const rejected = assert.rejects(pending, /health check failed/);
  await ready;
  controller.abort(new Error('health timed out'));
  await rejected;
});

test('shutdown reports policy refusal and full stop sends no version metadata', async t => {
  const { root, state, io } = await dashboard(t, {
    route(req, send) {
      if (req.url === '/shutdown') { send(409, { error: 'newer_daemon_running' }); return true; }
      if (req.url === '/shutdown/all') { send(202, { shutting_down: true, remaining: [] }); return true; }
    },
  });
  const daemon = await ep.discoverAt(root, io);
  await assert.rejects(daemon.shutdown({ callerVersion: '0.55.7', intent: 'pre-update-drain' }), /shutdown was refused/);
  assert.deepEqual(await daemon.fullStop(), { kind: 'stopped' });
  const fullStop = state.seen.find(r => r.url === '/shutdown/all');
  assert.equal(fullStop.headers['x-ws-caller-version'], undefined);
  assert.equal(fullStop.headers['x-ws-shutdown-intent'], undefined);
});

test('full stop verification failure throws the fixed request-not-sent endpoint error', async (t) => {
  const { root, state, io } = await dashboard(t);
  const daemon = await ep.discoverAt(root, io);
  fs.rmSync(path.join(root, 'dashboard', 'endpoint.json'));
  await assert.rejects(daemon.fullStop(), error => {
    assert.equal(error.code, 'endpoint');
    assert.equal(error.failureCategory, 'request-not-sent');
    assert.equal(error.message, 'Dashboard could not be verified before the full stop; nothing was sent');
    assert.equal(error.message.includes('No readable dashboard endpoint'), false, 'the raw verification error must not leak');
    return true;
  });
  assert.equal(state.seen.some(r => r.url === '/shutdown/all'), false, 'nothing was sent');
});

test('full stop request failure stays unknown with a safe category and is not retried', async (t) => {
  let calls = 0;
  const { root, io } = await dashboard(t);
  const fetch = async (url, options) => {
    if (String(url).includes('/shutdown/all')) { calls++; throw new Error('dial SECRET_ENDPOINT failed'); }
    return globalThis.fetch(url, options);
  };
  const daemon = await ep.discoverAt(root, { ...io, fetch });
  const outcome = await daemon.fullStop();
  assert.deepEqual(outcome, { kind: 'unknown', failureCategory: 'request-failed' });
  assert.equal(calls, 1, 'no full-stop request retries');
  assert.equal(JSON.stringify(outcome).includes('SECRET'), false);
});

test('full stop response read failure is categorized distinctly from a request failure', async (t) => {
  const { root, io } = await dashboard(t);
  const fetch = async (url, options) => {
    if (String(url).includes('/shutdown/all')) {
      return { status: 409, body: { getReader: () => ({
        read: async () => { throw new Error('read SECRET_BODY'); },
        cancel: async () => {},
      }) } };
    }
    return globalThis.fetch(url, options);
  };
  const daemon = await ep.discoverAt(root, { ...io, fetch });
  const outcome = await daemon.fullStop();
  assert.deepEqual(outcome, { kind: 'unknown', failureCategory: 'response-read-failed' });
  assert.equal(JSON.stringify(outcome).includes('SECRET'), false);
});

test('full stop oversized response is categorized response-too-large without the body', async (t) => {
  const { root, io } = await dashboard(t);
  const fetch = async (url, options) => {
    if (String(url).includes('/shutdown/all')) {
      return { status: 409, arrayBuffer: async () => new ArrayBuffer(ep.MAX_JSON * 16 + 1) };
    }
    return globalThis.fetch(url, options);
  };
  const daemon = await ep.discoverAt(root, { ...io, fetch });
  const outcome = await daemon.fullStop();
  assert.deepEqual(outcome, { kind: 'unknown', failureCategory: 'response-too-large' });
});

test('runtime service uses endpoint bearer, preserves results, and only falls back on 404/405', async (t) => {
  const body = { channel: 'canary', into: '/updates', shell_api: 1, manifest_url: 'https://example.com/feed' };
  let status = 200, result = { status: 'up-to-date', version: '0.55.1' };
  const s = await dashboard(t, { route: (req, send) => {
    if (req.url !== '/api/runtime/fetch') return false;
    send(status, result); return true;
  } });
  const daemon = await ep.discoverAt(s.root, s.io);
  assert.deepEqual(await daemon.runtimeFetch(body), result);
  const sent = s.state.seen.at(-1);
  assert.equal(sent.method, 'POST');
  assert.equal(sent.headers.authorization, `Bearer ${s.state.token}`);
  assert.equal(sent.headers.origin, undefined);
  assert.deepEqual(JSON.parse(sent.body), body);
  result = { status: 'error', error: 'signature rejected' };
  assert.deepEqual(await daemon.runtimeFetch(body), result);
  for (status of [404, 405]) assert.equal(await daemon.runtimeFetch(body), null);
  for (status of [401, 403, 500]) await assert.rejects(daemon.runtimeFetch(body), /service refused/);
  status = 200; result = { status: 'unexpected' };
  await assert.rejects(daemon.runtimeFetch(body), /Invalid runtime update service/);
});

test('runtime service falls back for refused connection, missing or changed endpoint; timeout stays terminal', async (t) => {
  const s = await dashboard(t);
  let failure = new TypeError('fetch failed', { cause: Object.assign(new Error(), { code: 'ECONNREFUSED' }) });
  let signal;
  const io = { ...s.io, fetch: async (url, options) => {
    if (new URL(url).pathname !== '/api/runtime/fetch') return s.io.fetch(url, options);
    signal = options.signal;
    throw failure;
  } };
  const daemon = await ep.discoverAt(s.root, io);
  assert.equal(await daemon.runtimeFetch({}), null);
  assert.ok(signal instanceof AbortSignal);
  failure = Object.assign(new Error('timeout'), { name: 'TimeoutError' });
  await assert.rejects(daemon.runtimeFetch({}), /service request failed/);
  s.record({ pid: s.state.pid + 1 });
  assert.equal(await daemon.runtimeFetch({}), null);
  fs.unlinkSync(path.join(s.root, 'dashboard', 'endpoint.json'));
  assert.equal(await daemon.runtimeFetch({}), null);
});

// ---- remote-lock rescue --------------------------------------------------------

const RESCUE_HASH = 'b'.repeat(64);
const RESCUE_DOMAINS = {
  pass: '11111111-1111-4111-8111-111111111111',
  fail: '22222222-2222-4222-8222-222222222222',
};
const rescueError = (profile, reason) =>
  `the locked job's containment domain is not proven empty: remote profile "${profile}" ${reason}`;
function rescueRemaining({ modern = false } = {}) {
  const legacy = [
    { id: 'gc-pass1', attached: false, protocol: 0, started_at: 0, restart_safe: false,
      session: { kind: 'exec', cancel_token: 'SECRET_TOKEN' },
      lock_domain: RESCUE_DOMAINS.pass, error: rescueError('builder-1', 'cleanup is not durably recorded') },
    { id: 'gc-fail1', attached: false, protocol: 0, started_at: 0, restart_safe: false,
      session: { kind: 'exec', cancel_token: 'SECRET_TOKEN' },
      lock_domain: RESCUE_DOMAINS.fail, error: rescueError('offload2', 'cleanup has not been acknowledged') },
  ];
  return modern ? legacy.map((item, i) => ({
    ...item, lock_profile: i === 0 ? 'builder-1' : 'offload2', remote_unverified_terminal: true,
  })) : legacy;
}
function rescueLocksView() {
  // The frozen 0.55.x answer to the literal ?history=0 route: the
  // current view only - summary plus active/queued, history empty
  // (the blockers have aged out of the retained history window).
  return {
    rev: 7, can_fence: true,
    summary: { active: 0, remote_active: 0, queued: 0, has_suspect: false, has_fencing: false },
    hosts: [], active: [], queued: [], history: [],
  };
}
const rescuePtyHolder = () => ({
  id: 'term1', pid: 4300, protocol: 1, started_at: 3000, restart_safe: true, attached: true,
  child: { state: 'running', mode: 'pty', pid: 4301 }, session: { cancel_token: 'SECRET_TOKEN' },
});
const rescueDeadLockHolder = () => ({
  id: 'gc-pass1', protocol: 0, started_at: 0, restart_safe: false, attached: false,
});

// A dashboard stand-in enforcing the frozen server contracts: bearer for
// /shutdown*, localhost cookie + own Origin for /api/locks, /holders and
// holder stops. Records every request for order/auth assertions.
async function rescueDashboard(t, overrides = {}) {
  const root = tmp(t, 'werkschaft-rescue-');
  fs.mkdirSync(path.join(root, 'dashboard'));
  const state = {
    pid: 4242, version: '0.55.12', contentHash: RESCUE_HASH,
    started_at: '2026-11-29T00:00:00Z', token: crypto.randomBytes(32).toString('hex'),
    cookieOk: true, locksRaw: null, locksRedirect: false, lockReads: 0, canStop: true,
    locks: rescueLocksView(), holders: [rescuePtyHolder(), rescueDeadLockHolder()],
    modern: false, remainingCalls: 0, remainingOverride: null, seen: [], ...overrides,
  };
  const server = http.createServer((req, res) => {
    let body = '';
    req.on('data', chunk => { body += chunk; });
    req.on('end', () => {
      state.seen.push({ method: req.method, url: req.url, headers: req.headers, body });
      const send = (status, value, raw) => {
        res.writeHead(status, { 'content-type': 'application/json' });
        res.end(raw ?? JSON.stringify(value));
      };
      const url = new URL(req.url, 'http://127.0.0.1');
      const origin = `http://127.0.0.1:${state.port}`;
      const cookieOk = req.headers.cookie === 'ws_session=cookie-val' && req.headers.origin === origin;
      const bearerOk = req.headers.authorization === `Bearer ${state.token}`;
      if (url.pathname === '/health') {
        return send(200, { service: 'ws-dashboard', pid: state.pid, port: state.port,
          version: state.version, started_at: state.started_at, content_hash: state.contentHash });
      }
      if (url.pathname === '/auth/cookie') {
        return state.cookieOk && bearerOk
          ? send(200, { name: 'ws_session', value: 'cookie-val', maxAge: 600 }) : send(401, {});
      }
      if (url.pathname === '/api/locks') {
        if (!cookieOk) return send(403, {});
        state.lockReads++;
        if (state.locksRedirect) {
          res.writeHead(302, { location: '/api/locks-elsewhere' });
          return res.end();
        }
        if (state.locksRaw !== null) return send(200, null, state.locksRaw);
        if (url.searchParams.get('history') !== '0') {
          const fat = Array.from({ length: 1700 }, () => ({
            attempt_id: '99999999-9999-4999-8999-999999999999',
            pad: 'x'.repeat(700),
          }));
          return send(200, { ...state.locks, history: fat });
        }
        return send(200, state.locks);
      }
      if (url.pathname === '/holders' && req.method === 'GET') {
        if (!cookieOk) return send(403, {});
        return send(200, { holders: state.holders, failures: [], can_stop: state.canStop });
      }
      const stopMatch = url.pathname.match(/^\/holders\/([^/]+)\/stop$/);
      if (stopMatch && req.method === 'POST') {
        if (!cookieOk) return send(403, {});
        const id = decodeURIComponent(stopMatch[1]);
        state.holders = state.holders.filter(h => h.id !== id);
        res.writeHead(204); return res.end();
      }
      if (url.pathname === '/shutdown/all' && req.method === 'POST') {
        if (!bearerOk) return send(401, {});
        if (url.searchParams.get('ignore_unverified_remote') === '1') {
          return send(202, { shutting_down: true, stopped: [], remaining: [] });
        }
        state.remainingCalls++;
        const remaining = state.remainingOverride
          ? state.remainingOverride(state.remainingCalls)
          : rescueRemaining({ modern: state.modern });
        if (remaining === null) {
          return send(202, { shutting_down: true, stopped: [], remaining: [] });
        }
        return send(409, { shutting_down: false, stopped: [], remaining });
      }
      if (url.pathname === '/shutdown' && req.method === 'POST') {
        if (!bearerOk) return send(401, {});
        return send(202, { shutting_down: true });
      }
      send(404, {});
    });
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(() => new Promise(resolve => server.close(resolve)));
  state.port = server.address().port;
  fs.writeFileSync(path.join(root, 'dashboard', 'endpoint.json'),
    JSON.stringify({ port: state.port, pid: state.pid, token: state.token }));
  return { root, state, io: { fetch: globalThis.fetch, timers: { setTimeout, clearTimeout }, now: Date.now } };
}
const seenPaths = state => state.seen.map(r => `${r.method} ${r.url}`);
const countSeen = (state, prefix) => state.seen.filter(r => `${r.method} ${r.url}`.startsWith(prefix)).length;

test('rescue legacy: inspect builds the plan read-only, resume stops PTY then drains with upgrade intent', async (t) => {
  const s = await rescueDashboard(t);
  const daemon = await ep.discoverAt(s.root, s.io);
  const outcome = await daemon.fullStop();
  assert.equal(outcome.kind, 'incomplete');
  assert.equal(countSeen(s.state, 'POST /shutdown/all'), 1);
  assert.equal(JSON.stringify(outcome).includes('SECRET'), false, 'no session in the outcome');
  assert.equal(await daemon.inspectRemoteRescue(outcome), null, 'legacy needs explicit cutover');
  const plan = await daemon.inspectRemoteRescue(outcome, { legacyCutover: true });
  assert.ok(plan);
  assert.equal(plan.version, '0.55.12');
  assert.equal(plan.legacy, true);
  assert.equal(plan.count, 2);
  assert.deepEqual(plan.profiles, ['builder-1', 'offload2']);
  assert.deepEqual(plan.domains, [RESCUE_DOMAINS.pass, RESCUE_DOMAINS.fail].sort());
  assert.deepEqual(plan.residuals.map(r => r.id), ['term1']);
  assert.deepEqual(plan.ownerProof, { pid: 4242, version: '0.55.12', content_hash: RESCUE_HASH });
  assert.equal(JSON.stringify(plan).includes('SECRET'), false);
  // Inspection is read-only: nothing destructive beyond the first fullStop.
  assert.equal(countSeen(s.state, 'POST /holders/'), 0);
  assert.equal(countSeen(s.state, 'POST /shutdown/all'), 1);
  assert.equal(countSeen(s.state, 'POST /shutdown '), 0);
  assert.deepEqual(plan.entries, [
    { domain: RESCUE_DOMAINS.pass, profile: 'builder-1', reason: 'not_durably_recorded', holderId: 'gc-pass1' },
    { domain: RESCUE_DOMAINS.fail, profile: 'offload2', reason: 'not_acknowledged', holderId: 'gc-fail1' },
  ].sort((a, b) => (a.domain < b.domain ? -1 : 1)));
  // Cookie + Origin actually reached the cookie routes, and the
  // inspect read used the exact literal ?history=0 route.
  const locksRead = s.state.seen.find(r => r.url.startsWith('/api/locks'));
  assert.ok(locksRead, 'legacy locks reads use the exact literal route');
  assert.equal(locksRead.url, '/api/locks?history=0');
  assert.ok(s.state.seen.filter(r => r.url.startsWith('/api/locks')).every(r => r.url === '/api/locks?history=0'));
  assert.equal(locksRead.headers.cookie, 'ws_session=cookie-val');
  assert.equal(locksRead.headers.origin, `http://127.0.0.1:${s.state.port}`);
  // A copied outcome loses the non-enumerable evidence source fail-closed.
  assert.equal(await daemon.inspectRemoteRescue({ ...outcome }, { legacyCutover: true }), null);

  const result = await daemon.resumeRemoteRescue(plan, { legacyCutover: true, callerVersion: '0.56.0' });
  assert.deepEqual(result, { kind: 'stopped', rescuedLegacy: true,
    rescueOwnerProof: { pid: 4242, version: '0.55.12', content_hash: RESCUE_HASH } });
  const paths = seenPaths(s.state);
  const stopAt = paths.indexOf('POST /holders/term1/stop');
  assert.ok(stopAt > 0, 'PTY residual stopped explicitly');
  assert.equal(s.state.seen[stopAt].headers.cookie, 'ws_session=cookie-val');
  assert.equal(s.state.seen[stopAt].headers.origin, `http://127.0.0.1:${s.state.port}`);
  const shutdownAlls = paths.map((p, i) => [p, i]).filter(([p]) => p === 'POST /shutdown/all');
  assert.equal(shutdownAlls.length, 2, 'one recheck');
  assert.ok(stopAt < shutdownAlls[1][1], 'residual stop precedes the shutdown/all recheck');
  const shutdown = s.state.seen.find(r => r.method === 'POST' && r.url === '/shutdown');
  assert.equal(shutdown.headers['x-ws-shutdown-intent'], 'upgrade');
  assert.equal(shutdown.headers['x-ws-caller-version'], '0.56.0');
  assert.equal(shutdown.headers.authorization, `Bearer ${s.state.token}`);
  assert.equal(countSeen(s.state, 'POST /shutdown/all?'), 0, 'no modern flag on a legacy daemon');
  const allLocksReads = s.state.seen.filter(r => r.method === 'GET' && r.url.startsWith('/api/locks'));
  assert.equal(allLocksReads.length, 3,
    'inspect, post-consent revalidation, and the 409 recheck each re-read the locks view');
  assert.ok(allLocksReads.every(r => r.url === '/api/locks?history=0'),
    'every legacy locks read uses the literal ?history=0 route');
  assert.equal(paths.some(p => p.includes('/locks/wake') || p.includes('fence')), false, 'no synthetic Ack routes');
});

test('rescue legacy dev: exact version retained, owner proof carries the normalized core', async (t) => {
  const s = await rescueDashboard(t, { version: '0.55.13-dev' });
  const daemon = await ep.discoverAt(s.root, s.io);
  const outcome = await daemon.fullStop();
  const plan = await daemon.inspectRemoteRescue(outcome, { legacyCutover: true });
  assert.equal(plan.version, '0.55.13-dev');
  assert.deepEqual(plan.ownerProof, { pid: 4242, version: '0.55.13', content_hash: RESCUE_HASH });
  const result = await daemon.resumeRemoteRescue(plan, { legacyCutover: true, callerVersion: '0.56.0-canary.4' });
  assert.equal(result.kind, 'stopped');
  assert.equal(result.rescuedLegacy, true);
  assert.equal(result.rescueOwnerProof.version, '0.55.13');
});

test('rescue modern: flagged shutdown/all only after the unflagged recheck matches', async (t) => {
  const s = await rescueDashboard(t, { version: '0.56.0-canary.4', modern: true, holders: [rescueDeadLockHolder()] });
  const daemon = await ep.discoverAt(s.root, s.io);
  const outcome = await daemon.fullStop();
  const plan = await daemon.inspectRemoteRescue(outcome);
  assert.ok(plan);
  assert.equal(plan.legacy, false);
  assert.equal(plan.ownerProof, null);
  assert.deepEqual(plan.entries, [
    { domain: RESCUE_DOMAINS.pass, profile: 'builder-1', reason: 'not_durably_recorded', holderId: 'gc-pass1' },
    { domain: RESCUE_DOMAINS.fail, profile: 'offload2', reason: 'not_acknowledged', holderId: 'gc-fail1' },
  ].sort((a, b) => (a.domain < b.domain ? -1 : 1)));
  const result = await daemon.resumeRemoteRescue(plan, {});
  assert.deepEqual(result, { kind: 'stopped' });
  const marked = s.state.seen.filter(r => r.method === 'POST' && r.url.startsWith('/shutdown/all'));
  assert.deepEqual(marked.map(r => r.url), ['/shutdown/all', '/shutdown/all', '/shutdown/all?ignore_unverified_remote=1']);
  assert.equal(countSeen(s.state, 'POST /shutdown '), 0, 'no legacy drain on a modern daemon');
  assert.equal(countSeen(s.state, 'POST /holders/'), 0, 'no holder stop via /holders on modern');
  const locksReads = s.state.seen.filter(r => r.url.startsWith('/api/locks'));
  assert.ok(locksReads.length > 0);
  assert.ok(locksReads.every(r => r.url === '/api/locks?history=0'), 'modern locks reads omit cold history');
  assert.equal(seenPaths(s.state).some(p => p.includes('/locks/wake')), false);
});

test('rescue aborts on a changed daemon or changed evidence before any destructive POST', async (t) => {
  const s = await rescueDashboard(t);
  const daemon = await ep.discoverAt(s.root, s.io);
  const outcome = await daemon.fullStop();
  const plan = await daemon.inspectRemoteRescue(outcome, { legacyCutover: true });
  // Changed daemon version.
  s.state.version = '0.55.13';
  let result = await daemon.resumeRemoteRescue(plan, { legacyCutover: true, callerVersion: '0.56.0' });
  assert.deepEqual(result, { kind: 'unknown', failureCategory: 'request-not-sent' });
  s.state.version = '0.55.12';
  // Changed current locks-view evidence.
  s.state.locks.summary.remote_active = 1;
  const destructiveBefore = countSeen(s.state, 'POST /holders/') + countSeen(s.state, 'POST /shutdown');
  result = await daemon.resumeRemoteRescue(plan, { legacyCutover: true, callerVersion: '0.56.0' });
  assert.deepEqual(result, { kind: 'unknown', failureCategory: 'request-not-sent' });
  assert.equal(countSeen(s.state, 'POST /holders/') + countSeen(s.state, 'POST /shutdown'), destructiveBefore,
    'no holder stop or shutdown call after evidence changed');
  // Tampered plan.
  s.state.locks.summary.remote_active = 0;
  result = await daemon.resumeRemoteRescue({ ...plan, count: 99 }, { legacyCutover: true, callerVersion: '0.56.0' });
  assert.deepEqual(result, { kind: 'unknown', failureCategory: 'request-not-sent' });
  // A JSON round-tripped plan is still comparable and resumes.
  result = await daemon.resumeRemoteRescue(JSON.parse(JSON.stringify(plan)), { legacyCutover: true, callerVersion: '0.56.0' });
  assert.equal(result.kind, 'stopped');
});

test('rescue aborts with the recheck outcome when blockers change at recheck', async (t) => {
  const s = await rescueDashboard(t, {
    remainingOverride: calls => calls === 1
      ? rescueRemaining()
      : [{ ...rescueRemaining()[0], error: rescueError('other-host', 'cleanup has not been acknowledged'), lock_domain: '88888888-8888-4888-8888-888888888888' }],
  });
  const daemon = await ep.discoverAt(s.root, s.io);
  const outcome = await daemon.fullStop();
  const plan = await daemon.inspectRemoteRescue(outcome, { legacyCutover: true });
  assert.ok(plan);
  const result = await daemon.resumeRemoteRescue(plan, { legacyCutover: true, callerVersion: '0.56.0' });
  assert.equal(result.kind, 'incomplete');
  assert.equal(result.rescuedLegacy, undefined);
  assert.equal(countSeen(s.state, 'POST /shutdown '), 0, 'no drain after changed blockers');
  assert.equal(countSeen(s.state, 'POST /holders/term1/stop'), 1, 'consented residual stop already happened');
});

test('rescue fails closed on malformed, oversized, redirected, or unauthenticated evidence reads', async (t) => {
  for (const overrides of [
    { locksRaw: 'not-json' },
    { locksRaw: '{"summary":{"remote_active":0},' },
    { locksRaw: 'x'.repeat(ep.RESCUE_MAX_BYTES + 1) },
    { locksRedirect: true },
    { cookieOk: false },
  ]) {
    const s = await rescueDashboard(t, overrides);
    const daemon = await ep.discoverAt(s.root, s.io);
    const outcome = await daemon.fullStop();
    assert.equal(outcome.kind, 'incomplete');
    assert.equal(await daemon.inspectRemoteRescue(outcome, { legacyCutover: true }), null);
    assert.equal(countSeen(s.state, 'POST /holders/'), 0);
    assert.equal(s.state.seen.some(r => r.url === '/api/locks-elsewhere'), false, 'redirects never followed');
  }
});

test('rescue modern refuses a legacy-shaped 409 and vice versa', async (t) => {
  const modern = await rescueDashboard(t, { version: '0.56.0', modern: false });
  const modernDaemon = await ep.discoverAt(modern.root, modern.io);
  assert.equal(await modernDaemon.inspectRemoteRescue(await modernDaemon.fullStop()), null,
    'no spine fields on a modern daemon');
  const legacy = await rescueDashboard(t, { version: '0.55.12', modern: true });
  const legacyDaemon = await ep.discoverAt(legacy.root, legacy.io);
  assert.equal(await legacyDaemon.inspectRemoteRescue(await legacyDaemon.fullStop(), { legacyCutover: true }), null,
    'spine fields contradict the frozen legacy wire');
});

test('rescue eligibility: pipe residual, can_stop false, and locks error refuse inspection with no stops', async (t) => {
  const pipeHolder = { id: 'sess1', pid: 4400, protocol: 1, started_at: 3100, restart_safe: false, attached: true, child: { state: 'running', mode: 'pipe', pid: 4401 } };
  for (const overrides of [
    { holders: [pipeHolder, rescueDeadLockHolder()] },
    { holders: [{ ...rescuePtyHolder(), child: undefined }], },
    { canStop: false },
    { locks: { ...rescueLocksView(), error: 'lock state unavailable' } },
  ]) {
    const s = await rescueDashboard(t, overrides);
    const daemon = await ep.discoverAt(s.root, s.io);
    const outcome = await daemon.fullStop();
    assert.equal(outcome.kind, 'incomplete');
    assert.equal(await daemon.inspectRemoteRescue(outcome, { legacyCutover: true }), null);
    assert.equal(countSeen(s.state, 'POST /holders/'), 0, 'no guessed pool stop');
    assert.equal(countSeen(s.state, 'POST /shutdown '), 0);
  }
});

test('rescue modern: a live PTY refuses inspection, and appearing before resume aborts pre-POST', async (t) => {
  { // PTY present at inspect: no plan on modern.
    const s = await rescueDashboard(t, { version: '0.56.0', modern: true });
    const daemon = await ep.discoverAt(s.root, s.io);
    assert.equal(await daemon.inspectRemoteRescue(await daemon.fullStop()), null);
    assert.equal(countSeen(s.state, 'POST /holders/'), 0);
  }
  { // PTY appears between consent and resume: abort before any
    // destructive POST (no /holders stop, no shutdown/all recheck).
    const s = await rescueDashboard(t, { version: '0.56.0', modern: true, holders: [rescueDeadLockHolder()] });
    const daemon = await ep.discoverAt(s.root, s.io);
    const plan = await daemon.inspectRemoteRescue(await daemon.fullStop());
    assert.ok(plan);
    s.state.holders = [rescuePtyHolder(), rescueDeadLockHolder()];
    const result = await daemon.resumeRemoteRescue(plan, {});
    assert.deepEqual(result, { kind: 'unknown', failureCategory: 'request-not-sent' });
    assert.equal(countSeen(s.state, 'POST /holders/'), 0);
    assert.equal(countSeen(s.state, 'POST /shutdown/all'), 1, 'only the original fullStop');
  }
});

test('rescue legacy: every current-view violation refuses inspection, no stops', async (t) => {
  const cases = [
    ['string remote_active', v => { v.summary.remote_active = '0'; }],
    ['nonzero remote_active', v => { v.summary.remote_active = 2; }],
    ['missing summary', v => { delete v.summary; }],
    ['remote active entry', v => { v.active = [{ attempt_id: '99999999-9999-4999-8999-999999999999', profile: 'builder-1' }]; }],
    ['remote queued entry', v => { v.queued = [{ attempt_id: '99999999-9999-4999-8999-999999999999', profile: 'offload2' }]; }],
    ['blocker active', v => { v.active = [{ attempt_id: RESCUE_DOMAINS.pass, profile: '' }]; }],
    ['blocker queued', v => { v.queued = [{ attempt_id: RESCUE_DOMAINS.fail, profile: '' }]; }],
    ['malformed entry', v => { v.queued = [{ profile: '' }]; }],
    ['missing active list', v => { delete v.active; }],
    ['nonempty view error', v => { v.error = 'lock state unavailable'; }],
  ];
  for (const [label, mutate] of cases) {
    const locks = rescueLocksView();
    mutate(locks);
    const s = await rescueDashboard(t, { locks });
    const daemon = await ep.discoverAt(s.root, s.io);
    const outcome = await daemon.fullStop();
    assert.equal(outcome.kind, 'incomplete', label);
    assert.equal(await daemon.inspectRemoteRescue(outcome, { legacyCutover: true }), null, label);
    assert.equal(countSeen(s.state, 'POST /holders/'), 0, `${label}: no guessed stop`);
    assert.equal(countSeen(s.state, 'POST /shutdown '), 0, `${label}: no drain`);
    assert.ok(s.state.seen.filter(r => r.url.startsWith('/api/locks'))
      .every(r => r.url === '/api/locks?history=0'), `${label}: literal route`);
  }
});

test('rescue legacy: post-consent conflict aborts before any destructive POST', async (t) => {
  const s = await rescueDashboard(t);
  const daemon = await ep.discoverAt(s.root, s.io);
  const plan = await daemon.inspectRemoteRescue(await daemon.fullStop(), { legacyCutover: true });
  assert.ok(plan);
  // A blocker turns visibly active after consent: revalidation must
  // refuse before the PTY stop and before the shutdown/all recheck.
  s.state.locks.active = [{ attempt_id: RESCUE_DOMAINS.pass, profile: '', state: 'running' }];
  const result = await daemon.resumeRemoteRescue(plan, { legacyCutover: true, callerVersion: '0.56.0' });
  assert.deepEqual(result, { kind: 'unknown', failureCategory: 'request-not-sent' });
  assert.equal(countSeen(s.state, 'POST /holders/'), 0, 'no holder stop after post-consent conflict');
  assert.equal(countSeen(s.state, 'POST /shutdown/all'), 1, 'only the original fullStop');
  assert.equal(countSeen(s.state, 'POST /shutdown '), 0, 'no drain');
});

test('rescue legacy: conflict at the 409 recheck refuses the drain', async (t) => {
  const conflicted = rescueLocksView();
  conflicted.summary.remote_active = 1;
  const s = await rescueDashboard(t, {
    remainingOverride: calls => {
      if (calls === 2) s.state.locks = conflicted;
      return rescueRemaining();
    },
  });
  const daemon = await ep.discoverAt(s.root, s.io);
  const plan = await daemon.inspectRemoteRescue(await daemon.fullStop(), { legacyCutover: true });
  assert.ok(plan);
  const result = await daemon.resumeRemoteRescue(plan, { legacyCutover: true, callerVersion: '0.56.0' });
  assert.equal(result.kind, 'incomplete', 'the recheck outcome is returned');
  assert.equal(result.rescuedLegacy, undefined);
  assert.equal(countSeen(s.state, 'POST /shutdown '), 0, 'no drain on recheck conflict');
  assert.equal(countSeen(s.state, 'POST /shutdown/all?'), 0, 'no legacy override flag');
  const reads = s.state.seen.filter(r => r.method === 'GET' && r.url.startsWith('/api/locks'));
  assert.ok(reads.every(r => r.url === '/api/locks?history=0'), 'recheck read stays literal');
});

test('rescue legacy: changed reason at recheck refuses the drain', async (t) => {
  const s = await rescueDashboard(t, {
    remainingOverride: calls => calls === 1
      ? rescueRemaining()
      : [{ ...rescueRemaining()[0], error: rescueError('builder-1', 'cleanup has not been acknowledged') }],
  });
  const daemon = await ep.discoverAt(s.root, s.io);
  const plan = await daemon.inspectRemoteRescue(await daemon.fullStop(), { legacyCutover: true });
  assert.ok(plan);
  const result = await daemon.resumeRemoteRescue(plan, { legacyCutover: true, callerVersion: '0.56.0' });
  assert.equal(result.kind, 'incomplete');
  assert.equal(result.rescuedLegacy, undefined);
  assert.equal(countSeen(s.state, 'POST /shutdown '), 0, 'no drain after changed reason');
});

test('rescue legacy: an unflagged recheck that succeeds returns plain stopped, no drain or proof', async (t) => {
  const s = await rescueDashboard(t, {
    remainingOverride: calls => calls === 1 ? rescueRemaining() : null,
  });
  const daemon = await ep.discoverAt(s.root, s.io);
  const plan = await daemon.inspectRemoteRescue(await daemon.fullStop(), { legacyCutover: true });
  assert.ok(plan);
  const result = await daemon.resumeRemoteRescue(plan, { legacyCutover: true, callerVersion: '0.56.0' });
  assert.deepEqual(result, { kind: 'stopped' }, 'no rescuedLegacy exception on changed evidence');
  assert.equal(countSeen(s.state, 'POST /shutdown '), 0, 'no legacy drain after a successful recheck');
  assert.equal(countSeen(s.state, 'POST /shutdown/all?'), 0, 'no modern flag on a legacy daemon');
});

test('isPidAlive: a signal-0 answer or EPERM is alive; ESRCH and a bad PID are not', () => {
  const calls = [];
  const kill = code => (pid, signal) => { calls.push([pid, signal]); if (code) throw Object.assign(new Error(code), { code }); };
  assert.equal(ep.isPidAlive(4242, kill(null)), true);
  assert.equal(ep.isPidAlive(4242, kill('EPERM')), true);
  assert.equal(ep.isPidAlive(4242, kill('ESRCH')), false);
  assert.deepEqual(calls, [[4242, 0], [4242, 0], [4242, 0]], 'only signal 0 is ever sent');
  for (const pid of [0, -1, 1.5, NaN, '4242', null, undefined]) assert.equal(ep.isPidAlive(pid, kill(null)), false, String(pid));
  assert.equal(calls.length, 3, 'a bad PID is never signalled');
  assert.equal(ep.isPidAlive(process.pid), true);
});

test('readStartupHint: a complete startup.json, else null', (t) => {
  const root = tmp(t, 'werkschaft-hint-');
  assert.equal(ep.readStartupHint(root), null, 'no dashboard folder');
  fs.mkdirSync(path.join(root, 'dashboard'));
  assert.equal(ep.readStartupHint(root), null, 'no file');
  const write = text => fs.writeFileSync(path.join(root, 'dashboard', 'startup.json'), text);
  const hint = { pid: 777, port: 42000, boot_id: 'boot-b', started_at: '2026-12-27T00:00:00Z' };
  write(JSON.stringify({ ...hint, boot_id: ' boot-b ', token: 'ignored' }));
  assert.deepEqual(ep.readStartupHint(root), hint);
  write(JSON.stringify({ ...hint, started_at: undefined }));
  assert.deepEqual(ep.readStartupHint(root), { ...hint, started_at: null });
  for (const key of ['pid', 'port', 'boot_id']) {
    write(JSON.stringify({ ...hint, [key]: undefined }));
    assert.equal(ep.readStartupHint(root), null, `missing ${key}`);
  }
  for (const bad of [{ pid: 0 }, { pid: '777' }, { port: 0 }, { port: 65536 }, { boot_id: '  ' }, { boot_id: 7 }]) {
    write(JSON.stringify({ ...hint, ...bad }));
    assert.equal(ep.readStartupHint(root), null, JSON.stringify(bad));
  }
  for (const text of ['', '{"pid":777', 'null', '[]', '"x"']) {
    write(text);
    assert.equal(ep.readStartupHint(root), null, text);
  }
  const padded = size => { const text = JSON.stringify(hint); return text + ' '.repeat(size - text.length); };
  write(padded(64 * 1024));
  assert.deepEqual(ep.readStartupHint(root), hint);
  write(padded(64 * 1024 + 1));
  assert.equal(ep.readStartupHint(root), null, 'past 64 KiB');
  for (const none of [null, '', 7]) assert.equal(ep.readStartupHint(none), null);
});

test('probeStartupStatus reads the status route without a credential', async (t) => {
  const { state, io } = await dashboard(t);
  let status = { ready: false, stage: ' agents ', seq: 4, total: 7, label: 'Reattaching', pid: 777, boot_id: 'boot-b' };
  state.route = (req, send) => { if (req.url !== '/api/daemon/startup-status') return false; send(200, status); return true; };
  const probe = options => ep.probeStartupStatus(io.fetch, state.port, options);
  const expected = { ok: true, status: 200, ready: false, stage: 'agents', seq: 4, total: 7, label: 'Reattaching',
    pid: 777, boot_id: 'boot-b', remote_bridge: null };
  assert.deepEqual(await probe(), expected);
  assert.deepEqual(await probe({ expectedPid: 777, expectedBootId: 'boot-b' }), expected);
  const [seen] = state.seen;
  assert.equal(seen.method, 'GET');
  assert.equal(seen.headers.authorization, undefined);
  assert.equal(seen.headers.cookie, undefined);
  for (const mismatch of [{ expectedPid: 778 }, { expectedBootId: 'boot-c' }]) {
    assert.deepEqual(await probe(mismatch), { ok: false, kind: 'mismatch', status: 200 });
  }
  status = { ...status, ready: true, stage: 'ready', seq: 7, remote_bridge: { state: 'degraded', detail: 'dropped' } };
  assert.deepEqual(await probe(), { ...expected, ready: true, stage: 'ready', seq: 7, remote_bridge: { state: 'degraded' } });
  status = { ready: true, pid: 777, boot_id: 'boot-b', remote_bridge: 'up' };
  assert.deepEqual(await probe(), { ...expected, ready: true, stage: '', seq: null, total: null, label: '' });
  for (const bad of [null, [], {}, { ...status, ready: 'yes' }, { ...status, pid: 0 }, { ...status, boot_id: ' ' }]) {
    status = bad;
    assert.deepEqual(await probe(), { ok: false, kind: 'invalid', status: 200 }, JSON.stringify(bad));
  }
});

test('probeStartupStatus names each way an older or absent daemon answers', async (t) => {
  const { state, io } = await dashboard(t);
  let answer;
  state.route = (_req, send) => { send(...answer); return true; };
  for (const [status, kind] of [[401, 'unauthorized'], [404, 'unsupported'], [403, 'forbidden'], [500, 'http-error']]) {
    answer = [status, { error: 'x' }];
    assert.deepEqual(await ep.probeStartupStatus(io.fetch, state.port), { ok: false, kind, status });
  }
  answer = [200, null, '<!doctype html>'];
  assert.deepEqual(await ep.probeStartupStatus(io.fetch, state.port), { ok: false, kind: 'invalid', status: 200 });
  const failing = error => ep.probeStartupStatus(async () => { throw error; }, 42000);
  const named = name => Object.assign(new Error(name), { name });
  assert.deepEqual(await failing(named('TimeoutError')), { ok: false, kind: 'timeout' });
  assert.deepEqual(await failing(named('AbortError')), { ok: false, kind: 'timeout' });
  assert.deepEqual(await failing(Object.assign(new TypeError('fetch failed'), { cause: { code: 'ECONNREFUSED' } })), { ok: false, kind: 'refused' });
  assert.deepEqual(await failing(new TypeError('fetch failed')), { ok: false, kind: 'error' });
  const unused = () => assert.fail('no request for a bad port');
  for (const port of [0, 65536, null, '42000']) assert.deepEqual(await ep.probeStartupStatus(unused, port), { ok: false, kind: 'invalid-port' });
});
