// Run locally: node agents-plugin-tool/internal/wsdashboard/testdata/webframe.test.cjs
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '../assets/webframe.js'), 'utf8');
const HOST = 'http://localhost:4242', PROXY = 'http://localhost:5555';

// The wrapper frame between the card (its parent) and the proxied page
// (its inner frame #f), with both windows recording what they receive.
function boot({ host = HOST, proxy = PROXY, beat = null, instance = null, fetch, loaded = false } = {}) {
  const up = [], down = [], listeners = [], loads = [], intervals = [];
  // Posts are copied out of the script's realm so deepEqual compares plain data.
  const copy = m => JSON.parse(JSON.stringify(m));
  const parent = { postMessage(m, origin) { up.push({ m: copy(m), origin }); } };
  const innerWin = { postMessage(m, origin) { down.push({ m: copy(m), origin }); } };
  const attrs = { 'data-proxy': proxy, 'data-beat': beat, 'data-instance': instance };
  const inner = { contentWindow: innerWin, contentDocument: loaded ? null : {},
    addEventListener(type, fn) { if (type === 'load') loads.push(fn); } };
  const ctx = {
    document: { documentElement: { getAttribute: n => attrs[n] ?? null }, getElementById: id => id === 'f' ? inner : null },
    location: { origin: host }, parent, fetch,
    setInterval: fn => intervals.push(fn),
    addEventListener: (type, fn) => listeners.push({ type, fn }),
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(source, ctx);
  const message = (source, origin, data) => { for (const l of listeners) if (l.type === 'message') l.fn({ source, origin, data }); };
  const load = () => { inner.contentDocument = null; for (const fn of loads) fn(); };
  return { ctx, parent, inner, innerWin, up, down, intervals, message, load };
}

test('the wrapper posts frame once to its own origin', () => {
  const w = boot();
  assert.deepEqual(w.up, [{ m: { wsWeb: 'frame', proxy: PROXY }, origin: HOST }]);
  assert.deepEqual(w.intervals, [], 'no heartbeat without a beat path');
});

const ISOLATED = 'http://0123456789abcdef01234567.localhost:5555';

test('init targets the exact proxy on every inner load and catches a document already loaded', () => {
  for (const host of [HOST, 'http://127.0.0.1:4242', 'http://[::1]:4242']) {
    const w = boot({ host, proxy: ISOLATED, loaded: true });
    w.load();
    w.load();
    assert.deepEqual(w.down, [true, false, false].map(late => ({
      m: { wsWeb: 'init', origin: host, late }, origin: ISOLATED,
    })));
    assert.deepEqual(w.up, [{ m: { wsWeb: 'frame', proxy: ISOLATED }, origin: host }]);
  }
});

test('the isolated relay checks the current inner window and exact host and port on both hops', () => {
  const host = 'http://[::1]:4242';
  const w = boot({ host, proxy: ISOLATED });
  w.load();
  const ready = { wsWeb: 'ready', path: '/next' };
  for (const origin of [host, PROXY, ISOLATED.replace('5555', '5556'), ISOLATED.replace('012', 'abc')]) {
    w.message(w.innerWin, origin, ready);
  }
  w.message({}, ISOLATED, ready);
  w.message(w.parent, HOST, { wsWeb: 'attach' });
  w.message(w.parent, host, { wsWeb: 'init', origin: HOST });
  w.message(w.innerWin, ISOLATED, ready);
  w.message(w.parent, host, { wsWeb: 'attach' });
  w.inner.contentWindow = null;
  w.message(null, ISOLATED, ready);
  w.message(w.innerWin, ISOLATED, ready);
  w.load();
  assert.deepEqual(w.up, [{ m: { wsWeb: 'frame', proxy: ISOLATED }, origin: host }, { m: ready, origin: host }]);
  assert.deepEqual(w.down, [
    { m: { wsWeb: 'init', origin: host, late: false }, origin: ISOLATED },
    { m: { wsWeb: 'attach' }, origin: ISOLATED },
  ]);
});

test('only an inner-frame message from the proxy origin is relayed up, to the wrapper origin', () => {
  const w = boot();
  w.up.length = 0;
  w.message(w.innerWin, PROXY, { wsWeb: 'pick', selector: '#a' });
  assert.deepEqual(w.up, [{ m: { wsWeb: 'pick', selector: '#a' }, origin: HOST }]);
  w.up.length = 0;
  w.message(w.innerWin, HOST, { wsWeb: 'pick' });
  w.message(w.innerWin, 'http://localhost:6666', { wsWeb: 'pick' });
  w.message({}, PROXY, { wsWeb: 'pick' });
  w.message(w.parent, PROXY, { wsWeb: 'pick' });
  assert.deepEqual(w.up, []);
  assert.deepEqual(w.down, []);
});

test('the page cannot post the wrapper\'s own types through the relay', () => {
  const w = boot();
  w.up.length = 0;
  for (const type of ['frame', 'gone', 'beat', 'init', 'hasOwnProperty', '__proto__', 'constructor', 'toString', 'other']) {
    w.message(w.innerWin, PROXY, { wsWeb: type, proxy: 'http://evil.example' });
  }
  assert.deepEqual(w.up, []);
  for (const type of ['ready', 'pick', 'picking', 'errors', 'console']) w.message(w.innerWin, PROXY, { wsWeb: type });
  assert.deepEqual(w.up.map(u => u.m.wsWeb), ['ready', 'pick', 'picking', 'errors', 'console']);
});

test('only a parent message from the wrapper origin is relayed down, to the proxy origin', () => {
  const w = boot();
  w.up.length = 0;
  w.message(w.parent, HOST, { wsWeb: 'attach' });
  assert.deepEqual(w.down, [{ m: { wsWeb: 'attach' }, origin: PROXY }]);
  w.down.length = 0;
  w.message(w.parent, 'http://localhost:6666', { wsWeb: 'attach' });
  w.message(w.parent, PROXY, { wsWeb: 'attach' });
  w.message({}, HOST, { wsWeb: 'attach' });
  w.message(w.innerWin, HOST, { wsWeb: 'attach' });
  assert.deepEqual(w.down, []);
  assert.deepEqual(w.up, []);
});

test('data that is not a wsWeb message is dropped both ways', () => {
  const w = boot();
  w.up.length = 0;
  for (const data of ['attach', null, 7, { type: 'attach' }, { wsWeb: 1 }, Object.create({ wsWeb: 'ready' }), Object.create({ wsWeb: 'pick' })]) {
    w.message(w.parent, HOST, data);
    w.message(w.innerWin, PROXY, data);
  }
  assert.deepEqual(w.up, []);
  assert.deepEqual(w.down, []);
});

test('instance beats renew only the exact proxy on 204 and signal stale leases on 404', async () => {
  const calls = [], beat = '/s/r/web/id/beat', instance = 'tab-4_N';
  const host = 'http://127.0.0.1:4242';
  const statuses = [204, 503, 200, 400, null, 404];
  const w = boot({ host, proxy: ISOLATED, beat, instance, fetch: async (url, opts) => {
    calls.push([url, JSON.parse(JSON.stringify(opts))]);
    const status = statuses[calls.length - 1];
    if (status === null) throw new Error('offline');
    return { status };
  } });
  assert.equal(w.intervals.length, 1);
  w.up.length = 0;
  for (const _ of statuses) await w.intervals[0]();
  assert.deepEqual(calls, statuses.map(() => [beat, {
    method: 'POST', credentials: 'same-origin', cache: 'no-store',
    headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ card_instance_id: instance }),
  }]));
  assert.deepEqual(w.up, [
    { m: { wsWeb: 'beat', proxy: ISOLATED }, origin: host },
    { m: { wsWeb: 'gone' }, origin: host },
  ]);
  assert.equal(w.down.length, 0);
});

test('absent and empty instance attributes keep bodyless legacy POSTs', async () => {
  for (const instance of [null, '']) {
    const calls = [], beat = '/s/r/web/id/beat';
    const w = boot({ beat, instance, fetch: async (url, opts) => {
      calls.push([url, opts.method, opts.headers, opts.body]);
      return { status: calls.length === 1 ? 204 : 404 };
    } });
    w.up.length = 0;
    await w.intervals[0]();
    await w.intervals[0]();
    assert.deepEqual(calls, Array(2).fill([beat, 'POST', undefined, undefined]));
    assert.deepEqual(w.up, [
      { m: { wsWeb: 'beat', proxy: PROXY }, origin: HOST },
      { m: { wsWeb: 'gone' }, origin: HOST },
    ]);
  }
});
