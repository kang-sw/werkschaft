'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const source = fs.readFileSync(__dirname + '/assets/dashboard-tracker.js', 'utf8');
const adapter = source.slice(0, source.indexOf('  // The drawer hangs from the header'));
const job = (extra = {}) => ({ job_id: 'j1', store_id: 'new', label: 'New tracker', state: 'running', stage: 'init',
  started_at: '2026-12-05T00:00:00Z', updated_at: '2026-12-05T00:00:00Z', cancellable: true, ...extra });
function harness() {
  const requests = [], notes = [];
  const c = { wsT: k => k, shHolding: () => false, shStage: fn => fn(), window: { parent: null }, setTimeout, clearTimeout };
  vm.createContext(c); vm.runInContext(adapter, c);
  c.tkApi = {}; c.tkSubs.push(() => notes.push(c.tkJobs.slice()));
  c.tkFetch = (path, body, done, keep, signal, tag) => requests.push({ path, body, done, tag });
  return { c, requests, notes, take(path) { const i = requests.findIndex(r => r.path === path); assert(i >= 0, path); return requests.splice(i, 1)[0]; } };
}
test('202 closes admission callback before any snapshot; local job is visible without loading stores', () => {
  const h = harness(), { c } = h; let result;
  c.tkAdapter.register({ id: 'new' }, r => {
    result = r;
    assert.equal(h.requests.length, 0, 'no reload request before admission callback');
    assert.equal(c.tkAdapter.jobs()[0].job_id, 'j1');
  });
  h.take('/tracker/register').done(202, job());
  assert.equal(result.ok, true);
  assert.equal(result.job.store_id, 'new');
  assert.equal(h.notes.length, 1);
  assert.deepEqual(Array.from(c.tkAdapter.stores()), []);
  assert.equal(h.requests[0].path, '/tracker/stores');
});
test('an in-flight pre-admission snapshot cannot erase an accepted job', () => {
  const h = harness(), { c } = h;
  c.tkReload();
  const stale = h.take('/tracker/stores');
  c.tkAdapter.register({ id: 'new' }, () => {});
  h.take('/tracker/register').done(202, job());
  stale.done(200, { rev: 1, stores: [], jobs: [] });
  assert.equal(c.tkJobs.length, 1);
  assert.equal(h.requests.length, 1, 'fresh snapshot queued behind the stale one');
  h.take('/tracker/stores').done(200, { rev: 2, stores: [], jobs: [job({ stage: 'verify' })] });
  assert.equal(c.tkJobs[0].stage, 'verify');
});
test('snapshot jobs change independently of stores and survive a new page cache', () => {
  for (const state of ['running', 'failed', 'cancelled']) {
    const h = harness(), { c } = h;
    c.tkReload(); h.take('/tracker/stores').done(200, { rev: 2, stores: [], jobs: [job({ state, error: state === 'failed' ? 'SSH stalled' : '' })] });
    assert.equal(c.tkAdapter.jobs()[0].state, state);
    assert.equal(c.tkOrder.length, 0);
  }
});
test('cancel/retry/dismiss reconcile local handles before slow snapshot reads', () => {
  const h = harness(), { c } = h; c.tkJobs = [job()]; c.tkReload = () => {};
  let result;
  c.tkAdapter.jobAction('j1', 'cancel', r => result = r);
  h.take('/tracker/register/jobs/j1/cancel').done(200, job({ state: 'cancelled', cancellable: false }));
  assert.equal(result.ok, true); assert.equal(c.tkJobs[0].state, 'cancelled');
  c.tkAdapter.jobAction('j1', 'retry', () => {});
  h.take('/tracker/register/jobs/j1/retry').done(202, job({ job_id: 'j2' }));
  assert.equal(c.tkJobs.length, 1); assert.equal(c.tkJobs[0].job_id, 'j2');
  c.tkAdapter.jobAction('j2', 'dismiss', () => {});
  h.take('/tracker/register/jobs/j2/dismiss').done(204, {});
  assert.equal(c.tkJobs.length, 0);
});
test('validation/refused cancel keep callback error and revalidate publication boundary', () => {
  const h = harness(), { c } = h; let result, reloads = 0;
  c.tkReload = () => reloads++;
  c.tkAdapter.register({}, r => result = r);
  h.take('/tracker/register').done(422, { error: 'invalid profile' });
  assert.equal(result.ok, false); assert.equal(result.error, 'invalid profile');
  assert.equal(c.tkJobs.length, 0); assert.equal(reloads, 0);
  c.tkJobs = [job()];
  c.tkAdapter.jobAction('j1', 'cancel', r => result = r);
  h.take('/tracker/register/jobs/j1/cancel').done(409, { error: 'already publishing' });
  assert.equal(result.error, 'already publishing'); assert.equal(reloads, 1);
  assert.equal(c.tkJobs[0].state, 'running');
});
test('registration form closes on accepted job without ready-store toast or automatic opening', () => {
  const { readAssetSource } = require('./testdata/asset-source.cjs');
  const forms = readAssetSource('wsdashboard', 'tracker-forms.js');
  const block = forms.slice(forms.indexOf('  function submitRegister('), forms.indexOf('  // The store registry'));
  const button = { disabled: false, textContent: 'Confirm' }, dialog = { open: true };
  const fields = Object.fromEntries(Object.entries({ sid: 'new', given: 'Me', nid: 'me' }).map(([k, value]) => [k, { value }]));
  const form = { elements: fields, isConnected: true, querySelector: () => button };
  let callback, closes = 0;
  const c = { AD: { register(req, done) { callback = done; } }, ID_RE: /^[a-z0-9_-]+$/, wsT: k => k,
    $: () => dialog, regMsg() {}, closeDialog() { dialog.open = false; closes++; },
    toast() { throw Error('accepted job must use the handle for status'); }, openStore() { throw Error('not ready'); } };
  vm.createContext(c); vm.runInContext(block, c); c.submitRegister(form);
  assert.equal(button.disabled, true); assert.equal(dialog.open, true);
  callback({ ok: true, job: job() }); assert.equal(closes, 1); assert.equal(dialog.open, false);
});

test('palette seed waits for both accepted jobs to become stores before dispatch', async () => {
  const text = fs.readFileSync(__dirname + '/../../../scripts/palette-headless.mjs', 'utf8');
  const seed = text.slice(text.indexOf('async function seedTracker('), text.lastIndexOf('\nmain().catch'));
  const operations = [], stores = [];
  const c = { log() {}, fetch: async (path, options) => {
    operations.push(path);
    if (path === '/tracker/register') {
      const id = JSON.parse(options.body).id;
      return { status: 202, text: async () => JSON.stringify({ job_id: 'j-' + id, store_id: id }) };
    }
    if (path === '/tracker/stores') return { ok: true, json: async () => ({ stores: stores.map(id => ({ id })), jobs: [] }) };
    assert.equal(stores.length, 2, 'seeding dispatches only when both stores are ready');
    return { ok: true, status: 200, text: async () => JSON.stringify({ ids: ['item'] }) };
  } };
  vm.createContext(c); vm.runInContext(seed, c);
  await c.seedTracker({
    evaluate: async fn => fn(),
    waitForFunction: async (predicate, descriptor, options) => {
      assert.equal(options.timeout, 120000);
      stores.push(descriptor.store_id);
      assert.equal(await predicate(descriptor), true);
    }
  });
  assert.deepEqual(operations.slice(0, 4), ['/tracker/register', '/tracker/register', '/tracker/stores', '/tracker/stores']);
});

test('local acceptance invalidates an older conditional list cache before the next GET', () => {
  const h = harness(), { c } = h;
  c.tkList = { tag: 'before-admission', v: { rev: 1, stores: [], jobs: [] } };
  c.tkAdapter.register({ id: 'new' }, () => {});
  h.take('/tracker/register').done(202, job());
  const snapshot = h.take('/tracker/stores');
  assert.equal(snapshot.tag, '', 'post-admission GET cannot reuse a pre-admission 304 envelope');
  snapshot.done(200, { rev: 2, stores: [], jobs: [job()] });
  assert.equal(c.tkJobs[0].job_id, 'j1');
});
