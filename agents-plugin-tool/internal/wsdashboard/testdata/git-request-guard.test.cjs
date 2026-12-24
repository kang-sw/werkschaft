const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const source = readAssetSource('wsdashboard', 'dashboard-git.js');
function fixture() {
  let now = 0, shown = true, calls = [], answers = [];
  const doc = { hidden: false };
  const ctx = vm.createContext({ rid: 'one', doc, gpShown: () => shown,
    Date: { now: () => now }, Promise,
    fetch: (url, opts) => { calls.push([url, opts]); return answers.shift()(); } });
  vm.runInContext(source.slice(source.indexOf('  var gitRequests ='), source.indexOf('  function gitOpened()')), ctx);
  return { ctx, doc, calls, answers, advance: ms => { now += ms; }, show: v => { shown = v; } };
}
const response = (status = 200) => () => Promise.resolve({ ok: status < 400, status, text: () => Promise.resolve('body') });
test('all Git endpoints coalesce inflight reads including body consumption', async () => {
  for (const path of ['git', 'git/status', 'git/log?offset=4']) {
    const f = fixture(); let release, entered;
    const ready = new Promise(r => { entered = r; });
    f.answers.push(() => Promise.resolve({ ok: true, status: 200, text: () => new Promise(r => { release = r; entered(); }) }));
    const a = f.ctx.gitRequest(path), b = f.ctx.gitRequest(path);
    assert.equal(a, b);
    await ready;
    assert.equal(f.calls.length, 1);
    release('shared');
    const [ra, rb] = await Promise.all([a, b]);
    assert.equal(await ra.text(), 'shared'); assert.equal(await rb.text(), 'shared');
    assert.equal(f.calls[0][1].method, path === 'git' ? 'POST' : 'GET');
  }
});
test('background skips hidden document/page, explicit click bypasses hidden page', async () => {
  const f = fixture();
  f.doc.hidden = true;
  assert.equal(await f.ctx.gitRequest('git/status'), null);
  f.doc.hidden = false; f.show(false);
  assert.equal(await f.ctx.gitRequest('git/log'), null);
  assert.equal(f.calls.length, 0);
  assert.equal(Object.keys(f.ctx.gitRequests).length, 0);
  f.answers.push(response()); await f.ctx.gitRequest('git/status', true);
  assert.equal(f.calls.length, 1);
  assert.equal(f.calls[0][1].headers['X-Git-Refresh'], '1');
});
test('5xx and network/body failures back off exponentially with a 30s ceiling', async () => {
  const f = fixture();
  for (const [i, delay] of [1000, 2000, 4000, 8000, 16000, 30000, 30000].entries()) {
    f.answers.push(i === 1 ? () => Promise.reject(Error('network')) : i === 2 ? () => Promise.resolve({ text: () => Promise.reject(Error('body')) }) : response(502));
    await f.ctx.gitRequest('git/status').catch(() => {});
    const count = f.calls.length;
    f.advance(delay - 1);
    assert.equal(await f.ctx.gitRequest('git/status'), null);
    assert.equal(f.calls.length, count);
    f.advance(1);
  }
});
test('success and explicit clicks reset backoff; 409 does not start it', async () => {
  const f = fixture();
  f.answers.push(response(502)); await f.ctx.gitRequest('git');
  f.answers.push(response()); await f.ctx.gitRequest('git', true);
  f.answers.push(response(502)); await f.ctx.gitRequest('git');
  f.advance(1000);
  f.answers.push(response()); await f.ctx.gitRequest('git');
  f.answers.push(response(409)); await f.ctx.gitRequest('git');
  f.answers.push(response()); await f.ctx.gitRequest('git');
  assert.equal(f.calls.length, 6);
});
test('log pagination shares endpoint cooldown and never overlaps different offsets', async () => {
  const f = fixture(); let release;
  f.answers.push(() => new Promise(r => { release = r; }));
  const pending = f.ctx.gitRequest('git/log'); await Promise.resolve();
  assert.equal(await f.ctx.gitRequest('git/log?offset=10'), null);
  release({ ok: false, status: 502, text: () => Promise.resolve('bad') }); await pending;
  assert.equal(await f.ctx.gitRequest('git/log?offset=10'), null);
  // A different session is independent of this session's cooldown.
  f.ctx.rid = 'two'; f.answers.push(response()); await f.ctx.gitRequest('git/log');
  assert.equal(f.calls.length, 2);
});

test('deferred dispatch keeps the requesting session URL across a session switch', async () => {
  const f = fixture();
  f.answers.push(response());
  const pending = f.ctx.gitRequest('git/status');
  f.ctx.rid = 'two';
  await pending;
  assert.equal(f.calls[0][0], '/s/one/git/status');
});

test('explicit callers share one fresh read after held background body', async () => {
  for (const path of ['git', 'git/status', 'git/log']) {
    const f = fixture(); let release, entered;
    const ready = new Promise(r => { entered = r; });
    f.answers.push(() => Promise.resolve({ ok: true, status: 200, text: () => new Promise(r => { release = r; entered(); }) }));
    f.answers.push(() => Promise.resolve({ ok: true, status: 200, text: () => Promise.resolve('fresh') }));
    const background = f.ctx.gitRequest(path); await ready;
    const explicit = f.ctx.gitRequest(path, true);
    assert.equal(explicit, f.ctx.gitRequest(path, true));
    assert.equal(explicit, f.ctx.gitRequest(path));
    assert.equal(f.calls.length, 1);
    f.ctx.rid = 'two'; release('old');
    assert.equal(await (await background).text(), 'old');
    assert.equal(await (await explicit).text(), 'fresh');
    assert.equal(f.calls.length, 2);
    assert.equal(f.calls[1][0], '/s/one/' + path);
    assert.equal(f.calls[1][1].headers['X-Git-Refresh'], '1');
  }
});
test('idle sessions bounded while pending body remains safely joinable', async () => {
  const f = fixture(); let release, entered;
  const ready = new Promise(r => { entered = r; });
  f.answers.push(() => Promise.resolve({ ok: true, status: 200, text: () => new Promise(r => { release = r; entered(); }) }));
  const pending = f.ctx.gitRequest('git/status'); await ready;
  for (let i = 0; i < 100; i++) {
    f.ctx.rid = 'session-' + i; f.answers.push(response());
    await f.ctx.gitRequest('git/status');
    assert.ok(Object.keys(f.ctx.gitRequests).length <= 33);
  }
  f.ctx.rid = 'one'; assert.equal(f.ctx.gitRequest('git/status'), pending);
  release('settled'); await pending;
  assert.ok(Object.keys(f.ctx.gitRequests).length <= 32);
});

test('explicit refresh after dispatched explicit read queues one fresh follow-up', async () => {
  for (const path of ['git', 'git/status', 'git/log']) {
    const f = fixture(); let release, entered;
    const ready = new Promise(r => { entered = r; });
    f.answers.push(() => Promise.resolve({ ok: true, status: 200, text: () => new Promise(r => { release = r; entered(); }) }));
    f.answers.push(() => Promise.resolve({ ok: true, status: 200, text: () => Promise.resolve('post-mutation') }));
    const first = f.ctx.gitRequest(path, true);
    await ready;
    const second = f.ctx.gitRequest(path, true);
    const third = f.ctx.gitRequest(path, true);
    assert.notEqual(first, second);
    assert.equal(second, third);
    assert.equal(f.calls.length, 1);
    release('pre-mutation');
    assert.equal(await (await first).text(), 'pre-mutation');
    assert.equal(await (await second).text(), 'post-mutation');
    assert.equal(await (await third).text(), 'post-mutation');
    assert.equal(f.calls.length, 2);
    assert.equal(f.calls[1][1].headers['X-Git-Refresh'], '1');
  }
});
