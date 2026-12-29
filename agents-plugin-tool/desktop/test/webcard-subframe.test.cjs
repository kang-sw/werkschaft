'use strict';
// No Electron process: real IPC handlers and main navigation hooks use the
// existing shell harness; isolated installer fixtures supply a manual clock.
const test = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const { installWebcardSubframes, TTL_MS, MAX_ENTRIES, MAX_IN_FLIGHT } = require('../electron/webcard-subframe.cjs');
const { RuntimeManager } = require('../electron/runtime-manager.cjs');
const { Daemon } = require('../electron/daemon-endpoint.cjs');
const { DASHBOARD: CHANNEL } = require('../electron/ipc-channels.cjs');
const { FakeIpcMain, FakeWebContents, FakeWindow, FakeClock, senderEvent } = require('./e1-fakes.cjs');
const { PIN, startApp } = require('./main-harness.cjs');

const ID = '0123456789abcdef01234567';
const PAIR = { id: ID, origin: `http://${ID}.localhost:41001` };
const OTHER = { id: 'abcdef0123456789abcdef01', origin: 'http://localhost:41002' };

function deferred() {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

function blocked(contents, origin = PAIR.origin, name = 'will-frame-navigate', isMainFrame = false) {
  let prevented = false;
  contents.emit(name, { url: origin + '/page?q=1', isMainFrame, preventDefault() { prevented = true; } });
  return prevented;
}

function fixture() {
  const clock = new FakeClock();
  const ipcMain = new FakeIpcMain();
  const contents = new FakeWebContents(PIN + '/s/fixture');
  Object.assign(contents.mainFrame, { origin: PIN, parent: null, detached: false });
  let window = new FakeWindow(contents);
  let pin = PIN, blocked = false, proof = Object.freeze({});
  const runtime = new EventEmitter();
  const calls = [];
  runtime.webcardPin = origin => origin === pin ? proof : null;
  runtime.lookupWebcard = async (pair, candidate) => {
    calls.push({ pair, proof: candidate });
    return true;
  };
  const gate = installWebcardSubframes({
    ipcMain, runtime, dialog: { showOpenDialog: async () => ({ canceled: true }) },
    getMainWindow: () => window, getPin: () => pin, now: clock.now,
    isBlocked: () => blocked,
    isDashboardSender: event => event?.sender === window?.webContents,
  });
  const event = senderEvent(contents);
  return {
    clock, ipcMain, contents, runtime, calls, gate, event,
    admit: (pair = PAIR, sender = event) => ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, sender, pair),
    revoke: (pair = PAIR, sender = event) => ipcMain.invoke(CHANNEL.WEBCARD_REVOKE, sender, pair),
    setPin: value => { pin = value; }, setBlocked: value => { blocked = value; },
    replaceProof: () => { proof = Object.freeze({}); },
    setWindow: value => { window = value; }, window,
  };
}

test('pending initial IPC stays blocked without canceling authenticated admission', async t => {
  const s = await startApp(t);
  s.contents.navigate(PIN + '/');
  const lookup = deferred();
  s.runtime.lookupWebcard = () => lookup.promise;
  const answer = s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, senderEvent(s.contents), PAIR);
  assert.equal(blocked(s.contents), true);
  assert.equal(blocked(s.contents, PAIR.origin, 'will-redirect'), true);
  lookup.resolve(true);
  assert.equal(await answer, true);
  assert.equal(blocked(s.contents), false);
  assert.equal(blocked(s.contents, PAIR.origin, 'will-redirect'), false);
  assert.equal(blocked(s.contents, PAIR.origin, 'will-redirect', true), true);
});

test('two simultaneous same-pair IPC clients both admit after fresh verification', async t => {
  const s = await startApp(t);
  s.contents.navigate(PIN + '/');
  const lookups = [];
  s.runtime.lookupWebcard = () => {
    const lookup = deferred();
    lookups.push(lookup);
    return lookup.promise;
  };
  const event = senderEvent(s.contents);
  const first = s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, PAIR);
  const second = s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, PAIR);
  for (const lookup of lookups) lookup.resolve(true);
  assert.deepEqual(await Promise.all([first, second]), [true, true]);
  assert.equal(blocked(s.contents), false);
});

test('overlapping refresh clients and post-unregister surviving card navigation', async t => {
  const s = await startApp(t);
  s.contents.navigate(PIN + '/');
  const event = senderEvent(s.contents);
  s.runtime.lookupWebcard = async () => true;
  assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, PAIR), true);
  const lookups = [];
  s.runtime.lookupWebcard = () => {
    const lookup = deferred();
    lookups.push(lookup);
    return lookup.promise;
  };
  const first = s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, PAIR);
  const second = s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, PAIR);
  assert.equal(blocked(s.contents), true);
  for (const lookup of lookups) lookup.resolve(true);
  assert.deepEqual(await Promise.all([first, second]), [true, true]);
  // The daemon still has another card's lease after one unregisters.
  s.runtime.lookupWebcard = async () => true;
  assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_REVOKE, event, PAIR), false);
  assert.equal(blocked(s.contents), false);
  assert.equal(blocked(s.contents, PAIR.origin, 'will-redirect'), false);
  s.runtime.lookupWebcard = async () => false;
  assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_REVOKE, event, PAIR), true);
  assert.equal(blocked(s.contents), true);
});

test('fake-clock admission TTL is 180 seconds from verification and refresh extends it', async () => {
  const f = fixture();
  assert.equal(TTL_MS, 180_000);
  const lookup = deferred();
  f.runtime.lookupWebcard = () => lookup.promise;
  const answer = f.admit();
  f.clock.advance(TTL_MS + 1);
  assert.equal(f.gate.allows(PAIR.origin), false);
  lookup.resolve(true);
  assert.equal(await answer, true);
  f.clock.advance(TTL_MS - 1);
  assert.equal(f.gate.allows(PAIR.origin + '/asset'), true);
  f.runtime.lookupWebcard = async () => true;
  assert.equal(await f.admit(), true);
  f.clock.advance(TTL_MS - 1);
  assert.equal(f.gate.allows(PAIR.origin), true);
  f.clock.advance(1);
  assert.equal(f.gate.allows(PAIR.origin), false);
  assert.equal(await f.revoke(), false, 'active lookup cannot admit an expired, unverified pair');
  assert.equal(f.gate.allows(PAIR.origin), false);
  assert.equal(await f.admit(), true);
  f.clock.advance(TTL_MS);
  assert.equal(f.gate.allows(PAIR.origin), false);
});

for (const [name, response] of [
  ['inactive', false], ['unavailable', null], ['missing', undefined],
  ['string truthiness', 'true'], ['object truthiness', { active: true }], ['exception', new Error('fixture')],
]) {
  test(`lookup ${name} fails closed on initial admission and refresh`, async () => {
    const f = fixture();
    const fail = () => response instanceof Error ? Promise.reject(response) : Promise.resolve(response);
    f.runtime.lookupWebcard = fail;
    assert.equal(await f.admit(), false);
    assert.equal(f.gate.allows(PAIR.origin), false);
    f.runtime.lookupWebcard = async () => true;
    assert.equal(await f.admit(), true);
    assert.equal(f.gate.allows(PAIR.origin), true);
    f.runtime.lookupWebcard = fail;
    assert.equal(await f.admit(), false);
    assert.equal(f.gate.allows(PAIR.origin), false);
  });
}

for (const [name, response] of [['closed', false], ['unavailable', null], ['exception', new Error('fixture')]]) {
  test(`superseding revoke ${name} cannot be undone by older positive admit`, async () => {
    const f = fixture();
    assert.equal(await f.admit(), true);
    const old = deferred();
    f.runtime.lookupWebcard = () => old.promise;
    const refresh = f.admit();
    f.runtime.lookupWebcard = () => response instanceof Error ? Promise.reject(response) : Promise.resolve(response);
    assert.equal(await f.revoke(), response === false);
    old.resolve(true);
    assert.equal(await refresh, false);
    assert.equal(f.gate.allows(PAIR.origin), false);
  });
}

test('a pending revoke is superseded by a fresh admit rather than joined', async () => {
  const f = fixture();
  assert.equal(await f.admit(), true);
  const old = deferred();
  f.runtime.lookupWebcard = () => old.promise;
  const revoke = f.revoke();
  f.runtime.lookupWebcard = async () => true;
  assert.equal(await f.admit(), true);
  old.resolve(false);
  assert.equal(await revoke, false);
  assert.equal(f.gate.allows(PAIR.origin), true);
});

test('revoke never authenticates an initial pair and only retains a verified shared pair', async () => {
  const f = fixture();
  assert.equal(await f.revoke(), false);
  assert.equal(f.gate.allows(PAIR.origin), false);
  assert.equal(await f.admit(), true);
  assert.equal(await f.revoke(), false);
  assert.equal(f.gate.allows(PAIR.origin), true);
  const old = deferred();
  f.runtime.lookupWebcard = () => old.promise;
  const admit = f.admit(OTHER);
  f.runtime.lookupWebcard = async () => true;
  assert.equal(await f.revoke(OTHER), false);
  old.resolve(true);
  assert.equal(await admit, false);
  assert.equal(f.gate.allows(OTHER.origin), false);
});

for (const [name, invalidate] of [
  ['explicit clear', f => f.gate.clear()],
  ['daemon restart reset', f => f.runtime.emit('webcard-reset')],
  ['same-origin replacement proof', f => f.replaceProof()],
  ['pin change', f => f.setPin('http://127.0.0.1:41003')],
  ['dashboard root document change', f => f.contents.navigate(PIN + '/s/other')],
  ['view departure', f => f.contents.navigate('file:///fixture/connect.html')],
  ['main frame origin change', f => { f.contents.mainFrame.origin = OTHER.origin; }],
  ['root frame replaced', f => { f.contents.mainFrame = { ...f.contents.mainFrame }; }],
  ['detached frame', f => { f.contents.mainFrame.detached = true; }],
  ['parented frame', f => { f.contents.mainFrame.parent = {}; }],
  ['window closed', f => { f.window.destroyed = true; }],
  ['contents destroyed', f => { f.contents.destroyed = true; }],
  ['main window removed', f => f.setWindow(null)],
  ['blocked reconnect', f => f.setBlocked(true)],
]) {
  test(`stale positive lookup cannot restore admission after ${name}`, async () => {
    const f = fixture();
    assert.equal(await f.admit(), true);
    const lookup = deferred();
    f.runtime.lookupWebcard = () => lookup.promise;
    const answer = f.admit();
    invalidate(f);
    lookup.resolve(true);
    assert.equal(await answer, false);
    assert.equal(f.gate.allows(PAIR.origin), false);
  });
}

test('clear and restart discard pending slots even when the same proof returns', async () => {
  const f = fixture();
  const lookups = [];
  f.runtime.lookupWebcard = () => {
    const lookup = deferred();
    lookups.push(lookup);
    return lookup.promise;
  };
  const old = f.admit();
  f.gate.clear();
  const afterClear = f.admit();
  f.runtime.emit('webcard-reset');
  const current = f.admit();
  assert.equal(lookups.length, 3);
  lookups[2].resolve(true);
  assert.equal(await current, true);
  lookups[0].resolve(true);
  lookups[1].reject(new Error('stale failure'));
  assert.deepEqual(await Promise.all([old, afterClear]), [false, false]);
  assert.equal(f.gate.allows(PAIR.origin), true);
});

test('public IPC rejects invalid pairs and foreign frames without a lookup or admission', async t => {
  const s = await startApp(t);
  s.contents.navigate(PIN + '/');
  let calls = 0;
  s.runtime.lookupWebcard = async () => { calls++; return true; };
  const event = senderEvent(s.contents);
  const foreign = new FakeWebContents(PIN + '/');
  foreign.mainFrame.origin = PIN;
  for (const sender of [
    senderEvent(foreign), { ...event, senderFrame: { ...event.senderFrame } },
    { ...event, senderFrame: { ...event.senderFrame, parent: event.senderFrame } },
    { ...event, senderFrame: null }, {},
  ]) {
    assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, sender, PAIR), false);
    assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_REVOKE, sender, PAIR), false);
    assert.deepEqual(await s.ipcMain.invoke(CHANNEL.FOLDER_PICK, sender), { canceled: true });
  }
  for (const value of [
    undefined, null, false, 1, 'pair', [], {},
    { ...PAIR, id: ID.toUpperCase() }, { ...PAIR, id: '0'.repeat(23) },
    { ...PAIR, id: OTHER.id }, { ...PAIR, origin: OTHER.origin + '/' },
    { ...PAIR, origin: PAIR.origin + '/?x=1' }, { ...PAIR, origin: PAIR.origin + '#x' },
    { ...PAIR, origin: 'https://' + ID + '.localhost:41001' },
    { ...PAIR, origin: 'http://u:p@localhost:41001' },
    { ...PAIR, origin: 'http://localhost.evil.test:41001' },
    { ...PAIR, origin: 'http://192.168.1.2:41001' },
    { ...PAIR, origin: 'http://127.1:41001' }, { ...PAIR, origin: 'http://localhost:65536' },
    { ...PAIR, origin: 'file:///fixture' },
    { ...PAIR, origin: 'blob:' + PAIR.origin + '/id' },
  ]) {
    assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, value), false, JSON.stringify(value));
    assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_REVOKE, event, value), false, JSON.stringify(value));
  }
  assert.deepEqual(await s.ipcMain.invoke(CHANNEL.FOLDER_PICK, event, {}), { canceled: true });
  assert.equal(calls, 0);
  assert.equal(blocked(s.contents), true);
});

test('exact authenticated ID and origin apply to isolated, in-root and dev proxy origins', async t => {
  const s = await startApp(t);
  s.contents.navigate(PIN + '/');
  const event = senderEvent(s.contents);
  const registered = [
    PAIR, { id: OTHER.id, origin: 'http://127.0.0.1:41002' },
    { id: '1'.repeat(24), origin: 'http://localhost:41003' },
    { id: '2'.repeat(24), origin: 'http://[::1]:41004' },
  ];
  s.runtime.lookupWebcard = async pair => registered.some(p => p.id === pair.id && p.origin === pair.origin);
  for (const pair of registered) {
    assert.equal(blocked(s.contents, pair.origin), true);
    assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, pair), true);
    assert.equal(blocked(s.contents, pair.origin), false);
    assert.equal(blocked(s.contents, pair.origin, 'will-redirect'), false);
    assert.equal(blocked(s.contents, pair.origin, 'will-redirect', true), true);
  }
  assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, { id: ID, origin: registered[1].origin }), false);
  assert.equal(blocked(s.contents, registered[1].origin), true);
  assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, { id: ID, origin: PAIR.origin.replace('41001', '41005') }), false);
  assert.equal(blocked(s.contents, PAIR.origin.replace('41001', '41005')), true);
  assert.equal(blocked(s.contents), false, 'a denied different port does not erase the verified port');
});

test('different-ID lookup on a shared loopback origin cannot resurrect an older answer', async () => {
  const f = fixture();
  const pair = { id: ID, origin: OTHER.origin };
  const old = deferred();
  f.runtime.lookupWebcard = () => old.promise;
  const first = f.admit(pair);
  f.runtime.lookupWebcard = async () => false;
  assert.equal(await f.admit(OTHER), false);
  old.resolve(true);
  assert.equal(await first, false);
  assert.equal(f.gate.allows(OTHER.origin), false);
});

test('in-flight work is capped, identical admits coalesce at the cap, and slots are released', async () => {
  const f = fixture();
  const lookups = [];
  f.runtime.lookupWebcard = pair => {
    const lookup = deferred();
    lookups.push({ ...lookup, pair });
    return lookup.promise;
  };
  const pairs = Array.from({ length: MAX_IN_FLIGHT }, (_, n) => ({
    id: n.toString(16).padStart(24, '0'), origin: `http://localhost:${42000 + n}`,
  }));
  const answers = pairs.map(pair => f.admit(pair));
  const duplicate = f.admit(pairs[0]);
  assert.equal(lookups.length, MAX_IN_FLIGHT);
  assert.equal(await f.admit(PAIR), false);
  assert.equal(f.gate.allows(PAIR.origin), false);
  for (const lookup of lookups) lookup.resolve(true);
  assert.deepEqual(await Promise.all([...answers, duplicate]), Array(MAX_IN_FLIGHT + 1).fill(true));
  f.runtime.lookupWebcard = async () => true;
  assert.equal(await f.admit(PAIR), true);
  assert.equal(f.gate.allows(PAIR.origin), true);
});

test('RAM entry cap evicts old origins and an evicted pending lookup cannot restore itself', async () => {
  const f = fixture();
  const old = deferred();
  f.runtime.lookupWebcard = () => old.promise;
  const answer = f.admit(PAIR);
  f.runtime.lookupWebcard = async () => true;
  const pairs = Array.from({ length: MAX_ENTRIES }, (_, n) => ({
    id: n.toString(16).padStart(24, '0'), origin: `http://localhost:${43000 + n}`,
  }));
  for (const pair of pairs) assert.equal(await f.admit(pair), true);
  old.resolve(true);
  assert.equal(await answer, false);
  assert.equal(f.gate.allows(PAIR.origin), false);
  assert.equal(f.gate.allows(pairs[0].origin), true);
  assert.equal(await f.admit(OTHER), true);
  assert.equal(f.gate.allows(pairs[0].origin), false);
  assert.equal(f.gate.allows(pairs.at(-1).origin), true);
});

test('real shell window close and runtime reset invalidate admitted and pending navigation', async t => {
  const s = await startApp(t);
  s.contents.navigate(PIN + '/');
  const event = senderEvent(s.contents);
  s.runtime.lookupWebcard = async () => true;
  assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, PAIR), true);
  s.runtime.emit('webcard-reset');
  assert.equal(blocked(s.contents), true);
  assert.equal(await s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, PAIR), true);
  const lookup = deferred();
  s.runtime.lookupWebcard = () => lookup.promise;
  const answer = s.ipcMain.invoke(CHANNEL.WEBCARD_ADMIT, event, PAIR);
  s.main.destroy();
  lookup.resolve(true);
  assert.equal(await answer, false);
  assert.equal(blocked(s.contents), true);
});

// This fixture creates its own endpoint record and server. It never discovers
// host endpoints, starts a daemon, or uses Electron/global fetch or cookies.
async function stubDaemon(t) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-webcard-stub-'));
  fs.mkdirSync(path.join(root, 'dashboard'));
  const state = {
    mode: 'active', seen: [], pid: 4242, token: '3'.repeat(64),
    version: '0.57.1', started_at: 'synthetic-webcard-test',
  };
  const server = http.createServer((req, res) => {
    let raw = '';
    req.setEncoding('utf8');
    req.on('data', chunk => { raw += chunk; });
    req.on('end', () => {
      state.seen.push({ method: req.method, path: req.url, headers: req.headers, body: raw });
      const json = (status, body) => {
        res.writeHead(status, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify(body));
      };
      if (req.url === '/health') {
        if (state.mode === 'health-redirect') {
          res.writeHead(307, { Location: state.origin + '/health-redirect-target' });
          return res.end();
        }
        return json(200, {
          service: 'ws-dashboard', pid: state.mode === 'bad-health' ? state.pid + 1 : state.pid,
          port: state.port, version: state.version, started_at: state.started_at,
        });
      }
      if (req.url !== '/internal/webcard/lookup') return json(404, {});
      if (req.method !== 'POST' || req.headers.authorization !== 'Bearer ' + state.token ||
          req.headers.origin !== undefined || state.mode === 'unauthorized') return json(401, {});
      if (state.mode === 'redirect') {
        res.writeHead(307, { Location: state.origin + '/redirect-target' });
        return res.end();
      }
      if (state.mode === 'missing') return json(404, {});
      if (state.mode === 'malformed') return res.end('{broken');
      if (state.mode === 'oversize') return res.end('x'.repeat(64 * 1024 + 1));
      if (state.mode === 'lost') return req.socket.destroy();
      if (state.mode === 'invalid-active') return json(200, { active: 'true' });
      const pair = JSON.parse(raw);
      return json(200, { active: state.mode !== 'inactive' && pair.id === PAIR.id && pair.origin === PAIR.origin });
    });
  });
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    fs.rmSync(root, { recursive: true, force: true });
  });
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  state.port = server.address().port;
  state.origin = `http://127.0.0.1:${state.port}`;
  const endpoint = { port: state.port, pid: state.pid, token: state.token };
  const record = (overrides = {}) => fs.writeFileSync(path.join(root, 'dashboard', 'endpoint.json'),
    JSON.stringify({ ...endpoint, ...overrides }));
  record();
  const daemon = new Daemon({
    root, endpoint, url: state.origin + '/', version: state.version, startedAt: state.started_at,
  }, { fetch: () => { throw new Error('must use direct numeric-loopback HTTP'); } });
  const runtime = new RuntimeManager({ env: {}, paths: {} });
  const pin = { daemon, origin: state.origin, url: daemon.url, version: state.version, source: 'fixture' };
  runtime._pinned = pin;
  const f = fixture();
  f.setPin(state.origin);
  f.contents.navigate(state.origin + '/s/fixture');
  f.contents.mainFrame.origin = state.origin;
  f.runtime.webcardPin = origin => runtime.webcardPin(origin);
  f.runtime.lookupWebcard = (pair, proof) => runtime.lookupWebcard(pair, proof);
  runtime.on('webcard-reset', () => f.runtime.emit('webcard-reset'));
  return { ...f, state, record, daemon, actualRuntime: runtime, pin };
}

test('real direct HTTP authenticates exact pair with bearer only and does not leak the private pin', async t => {
  const f = await stubDaemon(t);
  assert.equal(await f.admit(), true);
  assert.equal(f.gate.allows(PAIR.origin), true);
  assert.deepEqual(f.state.seen.map(r => [r.method, r.path]), [
    ['GET', '/health'], ['POST', '/internal/webcard/lookup'],
  ]);
  const request = f.state.seen[1];
  assert.equal(request.headers.host, new URL(f.state.origin).host);
  assert.equal(request.headers.authorization, 'Bearer ' + f.state.token);
  assert.equal(request.headers.origin, undefined);
  assert.equal(request.headers.cookie, undefined);
  assert.equal(request.headers['content-type'], 'application/json');
  assert.deepEqual(JSON.parse(request.body), PAIR);
  assert.equal(f.state.seen[0].headers.authorization, undefined);
  assert.deepEqual(Object.keys(f.actualRuntime.pinned()).sort(), ['origin', 'source', 'url', 'version']);
  assert.equal(JSON.stringify(f.actualRuntime.pinned()).includes(f.state.token), false);
  assert.equal(JSON.stringify(f.actualRuntime.pinned()).includes(f.daemon.root), false);
  assert.equal(JSON.stringify(f.actualRuntime.webcardPin(f.state.origin)), '{}');
  assert.equal(f.actualRuntime.webcardPin(f.state.origin.replace('127.0.0.1', 'localhost')), null);
  // A syntactically valid, different ID or port must still fail actual lookup.
  assert.equal(await f.admit({ ...PAIR, origin: 'http://localhost:41006', id: OTHER.id }), false);
  assert.equal(f.gate.allows('http://localhost:41006'), false);
  assert.equal(await f.admit({ ...PAIR, origin: PAIR.origin.replace('41001', '41007') }), false);
  assert.equal(f.gate.allows(PAIR.origin.replace('41001', '41007')), false);
});

for (const mode of [
  'inactive', 'unauthorized', 'missing', 'malformed', 'oversize',
  'lost', 'invalid-active', 'redirect', 'health-redirect', 'bad-health',
]) {
  test(`real direct HTTP ${mode} denies refresh and never follows redirects`, async t => {
    const f = await stubDaemon(t);
    assert.equal(await f.admit(), true);
    f.state.seen.length = 0;
    f.state.mode = mode;
    assert.equal(await f.admit(), false);
    assert.equal(f.gate.allows(PAIR.origin), false);
    assert.deepEqual(f.state.seen.map(r => r.path),
      ['health-redirect', 'bad-health'].includes(mode) ? ['/health'] : ['/health', '/internal/webcard/lookup']);
  });
}

test('real endpoint credential replacement and same-origin daemon restart invalidate admissions', async t => {
  const f = await stubDaemon(t);
  assert.equal(await f.admit(), true);
  f.state.seen.length = 0;
  f.record({ token: '4'.repeat(64) });
  assert.equal(await f.admit(), false);
  assert.equal(f.gate.allows(PAIR.origin), false);
  assert.equal(f.state.seen.length, 0, 'changed credential must fail before sending any request');
  f.record();
  assert.equal(await f.admit(), true);
  const oldProof = f.actualRuntime.webcardPin(f.state.origin);
  f.actualRuntime._pinned = { ...f.pin };
  assert.equal(f.gate.allows(PAIR.origin), false);
  assert.notEqual(f.actualRuntime.webcardPin(f.state.origin), oldProof);
  assert.equal(await f.actualRuntime.lookupWebcard(PAIR, oldProof), null);
  assert.equal(await f.admit(), true);
  for (const flag of ['_connecting', '_applying', '_forceQuitting', '_reloadProbe']) {
    f.actualRuntime[flag] = true;
    assert.equal(f.actualRuntime.webcardPin(f.state.origin), null);
    assert.equal(await f.admit(), false);
    assert.equal(f.gate.allows(PAIR.origin), false);
    f.actualRuntime[flag] = false;
    assert.equal(await f.admit(), true);
  }
});
