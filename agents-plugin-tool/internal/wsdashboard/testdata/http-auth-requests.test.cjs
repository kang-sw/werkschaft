// Run locally: cd agents-plugin-tool/internal/wsdashboard && node --test testdata/http-auth-requests.test.cjs
//
// Behavior tests for the async lead secret request cards
// (assets/dashboard-http-auth-requests.js with the classic model
// frontend/src/http-auth-requests-model.ts): restart recovery without a
// toast, arrival toasts, badge counts, untrusted reason rendering, mutation
// warnings, trusted-only Review/Reject, the reject nonce sequence with
// pending and failure states, refresh triggers, and turning off on an older
// daemon. Each test builds its own fake DOM, fetch router, and timer queue.
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const Model = require('../../../frontend/src/http-auth-requests-model.ts');
const Modal = require('../../../frontend/src/http-auth-modal.ts');
const { makeDoc, makeWin, ev, all, loadAsset, makeTr } = require('./http-auth-fake-dom.cjs');

const EN = JSON.parse(fs.readFileSync(path.join(__dirname, '../../wsi18n/tables/en.json'), 'utf8'));

function req(id, extra, recipe) {
  return Object.assign({
    id, requester: 'rid-' + id, domain: 'api.example.com', status: 'pending', created_at: '2026-12-26T00:00:00Z',
    recipe: Object.assign({ target_url: 'https://api.example.com/v1', slot: 'slot-' + id, auth_method: 'bearer', visibility: 'explicit-grant', reason: 'need ' + id }, recipe || {}),
  }, extra || {});
}

function harness(routes, extra) {
  const doc = makeDoc({ local: !extra || extra.local !== false });
  const win = makeWin();
  win.document = doc;
  const captureSb = loadAsset('dashboard-frontend-capture.js', { document: doc, addEventListener() {} });
  win.wsIsLocalViewer = captureSb.wsIsLocalViewer;
  win.WsHTTPAuthModal = Modal;
  win.WsInfoTip = require('../../../frontend/src/lib/info-tooltip.ts').infoTip;
  const top = doc.createElement('div');
  doc.body.appendChild(top);
  const hire = doc.createElement('button');
  hire.id = 'd-hire-badge';
  top.appendChild(hire);
  const calls = [];
  const gates = [];
  const fetch = async (url, init) => {
    const method = (init && init.method) || 'GET';
    const p = url.replace(/^\/api\/http-auth/, '');
    const body = init && init.body ? JSON.parse(init.body) : undefined;
    calls.push({ method, path: p, body });
    const handler = routes[method + ' ' + p];
    assert.ok(handler, 'unexpected request ' + method + ' ' + p);
    let r = typeof handler === 'function' ? handler(body) : Array.isArray(handler) ? handler.shift() : handler;
    if (r === 'gate') r = await new Promise((resolve) => gates.push(resolve));
    if (r === 'network') throw new Error('offline');
    const status = r.status || 200;
    return { ok: status < 300, status, json: async () => r.data };
  };
  const { tr } = makeTr(EN);
  const opened = [];
  const timers = new Map();
  let nextTimer = 1;
  const clock = { now: Date.parse('2026-12-26T02:00:00Z') };
  const env = {
    model: Model, win, doc, fetch, tr,
    trn: (key, n) => tr(key + (n === 1 ? '.one' : '.other'), n),
    open: () => (opts) => { opened.push(JSON.parse(JSON.stringify(opts))); return Promise.resolve(true); },
    railName: (rid) => (rid === 'rid-named' ? 'payments-lead' : ''),
    railHarness: (rid) => (rid === 'rid-named' ? 'codex' : ''),
    now: () => clock.now,
    setTimeout: (fn, ms) => { const id = nextTimer++; timers.set(id, { fn, ms, kind: 'timeout' }); return id; },
    clearTimeout: (id) => timers.delete(id),
    setInterval: (fn, ms) => { const id = nextTimer++; timers.set(id, { fn, ms, kind: 'interval' }); return id; },
    clearInterval: (id) => timers.delete(id),
  };
  Object.assign(env, extra || {});
  const sb = loadAsset('dashboard-http-auth-requests.js', { WsHTTPAuthModel: Model, document: doc, wsIsLocalViewer: win.wsIsLocalViewer });
  assert.equal(sb.wsHTTPAuthRequests, undefined, 'no auto-start without wsT');
  const ctrl = sb.WsHTTPAuthRequests.create(env);
  const q = (sel) => doc.body.querySelector(sel);
  const count = (method, p) => calls.filter((c) => c.method === method && c.path === p).length;
  const intervals = () => [...timers.values()].filter((t) => t.kind === 'interval');
  const timeouts = () => [...timers.values()].filter((t) => t.kind === 'timeout');
  return { clock, doc, win, ctrl, calls, gates, opened, timers, q, count, intervals, timeouts };
}

const click = (node, trusted = true) => {
  assert.ok(node, 'click target exists');
  assert.equal(node.disabled, false, 'click target enabled');
  node.fire('click', ev(trusted));
};
const cards = (h) => h.doc.body.querySelectorAll('.d-hq-card').map((c) => c.getAttribute('data-hq-id'));

test('first load recovers pending requests after a restart without a toast', async () => {
  const h = harness({ 'GET /requests': { data: { requests: [
    req('a', { created_at: '2026-12-25T00:00:00Z' }),
    req('b'),
    req('done', { status: 'saved' }),
  ] } } });
  await h.ctrl.start();
  const badge = h.q('#d-hq-badge');
  assert.ok(badge, 'badge inserted');
  assert.equal(h.q('#d-hire-badge').nextSibling, badge, 'badge sits beside the hire badge');
  assert.equal(badge.hidden, false);
  assert.equal(badge.textContent, '2 secret requests');
  assert.equal(h.q('.d-hq-toast'), null, 'restart recovery never toasts');
  assert.equal(h.intervals().length, 1);
  assert.equal(h.intervals()[0].ms, 20000);
  click(badge, false);
  assert.deepEqual(cards(h), ['b', 'a'], 'newest first, pending only');
});

test('a new arrival toasts; Review needs a trusted click and opens the queue', async () => {
  const lists = [[req('a')], [req('a'), req('n', { requester: 'rid-named', created_at: '2026-12-26T01:00:00Z' })]];
  const h = harness({ 'GET /requests': () => ({ data: { requests: lists.length > 1 ? lists.shift() : lists[0] } }) });
  await h.ctrl.start();
  assert.equal(h.q('.d-hq-toast'), null);
  await h.ctrl.load();
  const toast = h.q('.d-hq-toast');
  assert.ok(toast, 'arrival toast');
  assert.equal(toast.getAttribute('data-ws-dom-exclude'), '1');
  assert.equal(toast.getAttribute('data-hq-id'), 'n');
  assert.match(toast.textContent, /Secret request from payments-lead rid-named/);
  assert.equal(h.q('#d-hq-badge').textContent, '2 secret requests');
  assert.equal(h.timeouts()[0].ms, 8000);

  click(toast.querySelector('[data-hq-act="toast-review"]'), false);
  assert.ok(h.q('.d-hq-toast'), 'synthetic review ignored');
  assert.equal(h.q('.d-hq-pop'), null);
  click(toast.querySelector('[data-hq-act="toast-review"]'));
  assert.equal(h.q('.d-hq-toast'), null);
  const pop = h.q('.d-hq-pop');
  assert.ok(pop);
  assert.equal(pop.getAttribute('data-ws-dom-exclude'), '1');
  await waitUntil('queue focused on the new card', () => h.doc.activeElement === h.q('[data-hq-key="review:n"]'));

  await h.ctrl.load();
  assert.equal(h.q('.d-hq-toast'), null, 'seen requests never toast again');
});

test('equal labels stay distinguishable by ID, unnamed shows the ID, labels are safe text', async () => {
  const reply = (id) => req(id, { requester: 'rid-' + id });
  const h = harness({
    'GET /requests': { data: { requests: [reply('one'), reply('two'), reply('bare')] } },
    'POST /registrations': { data: { nonce: 'n-1' } },
    'POST /reject': { data: { request_id: 'one', status: 'cancelled' } },
  }, { railName: (rid) => (rid === 'rid-bare' ? '' : '<b>\u202Esame</b>') });
  await h.ctrl.start();
  h.ctrl.openQueue();
  await waitUntil('cards drawn', () => cards(h).length === 3 && h.count('GET', '/requests') === 2);
  const who = (id) => h.q('[data-hq-id="' + id + '"]').querySelector('.d-hq-who-name');
  for (const id of ['one', 'two']) {
    assert.equal(who(id).querySelector('.d-hq-who-label').textContent, '<b>same</b>');
    assert.equal(who(id).querySelector('.d-hq-who-label').children[0].nodeType, 3);
    assert.equal(who(id).querySelector('.d-hq-who-id').textContent, 'rid-' + id);
  }
  assert.equal(who('bare').querySelector('.d-hq-who-label'), null);
  assert.equal(who('bare').textContent, 'rid-bare');
  await h.ctrl.reject('one');
  assert.ok(!JSON.stringify(h.calls).includes('same'), 'the label is never sent');
  assert.deepEqual(h.calls.find((c) => c.path === '/registrations').body, { request_id: 'one' });
});

test('cards render untrusted reasons as text and flag mutations and interrupted saves', async () => {
  const evil = '<img src=x onerror="alert(1)">\u2028line two';
  const h = harness({ 'GET /requests': { data: { requests: [
    req('m', { save_interrupted: true }, { target_slot_id: 's-old', target_url: 'http://10.1.2.3/api', auth_method: 'header', field: 'X-Key', prefix: 'Tok ', visibility: 'default-shared', reason: evil }),
    req('e', { created_at: '2026-12-24T00:00:00Z' }, { reason: '' }),
  ] } } });
  await h.ctrl.start();
  h.ctrl.openQueue();
  await waitUntil('cards drawn', () => cards(h).length === 2);
  const m = h.q('[data-hq-id="m"]');
  assert.ok(m.className.includes('is-mut'));
  assert.equal(m.getAttribute('data-ws-dom-exclude'), '1');
  const why = m.querySelector('.d-hq-why');
  assert.equal(why.textContent, '<img src=x onerror="alert(1)"> line two');
  assert.equal(why.children.length, 1);
  assert.equal(why.children[0].nodeType, 3, 'reason is a single text node');
  assert.equal(m.querySelectorAll('img').length, 0);
  assert.match(m.querySelector('.d-hq-mut').textContent, /Target slot id: s-old/);
  assert.equal(m.querySelector('[data-hq-key="review:m"]').textContent, 'Review changes…');
  assert.ok(m.querySelector('.d-hq-interrupted'));
  assert.match(m.textContent, /X-Key: Tok ••••/);
  assert.match(m.textContent, /Internal HTTP/);
  assert.doesNotMatch(m.textContent, /default-shared|explicit-grant/);
  assert.equal(m.querySelector('.d-hq-tech'), null);
  assert.equal(m.querySelector('[role="tooltip"]').textContent, EN['js.http_auth.modal.vis.shared_sub']);
  const e = h.q('[data-hq-id="e"]');
  assert.equal(e.querySelector('.d-hq-why').textContent, 'No reason given.');
  assert.equal(e.querySelector('[data-hq-key="review:e"]').textContent, 'Review and enter secret…');
});

test('cards show the request age and the known harness, and age in place', async () => {
  const h = harness({ 'GET /requests': { data: { requests: [
    req('n', { requester: 'rid-named', created_at: '2026-12-26T01:57:00Z' }),
    req('u', { created_at: undefined }),
  ] } } });
  await h.ctrl.start();
  h.ctrl.openQueue();
  await waitUntil('cards drawn', () => cards(h).length === 2 && h.count('GET', '/requests') === 2);
  const n = h.q('[data-hq-id="n"]');
  assert.equal(n.querySelector('.d-hq-age').textContent, '3m ago');
  assert.equal(n.querySelector('.hb').getAttribute('data-h'), 'codex');
  const u = h.q('[data-hq-id="u"]');
  assert.equal(u.querySelector('.d-hq-age'), null, 'no age without a request time');
  assert.equal(u.querySelector('.hb'), null, 'no harness is guessed');
  h.clock.now += 60 * 60 * 1000;
  await h.ctrl.load();
  assert.equal(h.q('[data-hq-id="n"]'), n, 'the card is not rebuilt for the clock');
  assert.equal(n.querySelector('.d-hq-age').textContent, '1h ago');
});

test('Review opens the shared modal for the request only on trusted clicks; Later closes', async () => {
  const h = harness({ 'GET /requests': { data: { requests: [req('a')] } } });
  await h.ctrl.start();
  h.ctrl.openQueue();
  await waitUntil('card drawn', () => cards(h).length === 1);
  click(h.q('[data-hq-key="review:a"]'), false);
  assert.equal(h.opened.length, 0);
  click(h.q('[data-hq-key="review:a"]'));
  assert.deepEqual(h.opened, [{ request_id: 'a', entry: 'lead' }]);
  click(h.q('[data-hq-key="later:a"]'));
  assert.equal(h.q('.d-hq-pop'), null);
  assert.equal(h.q('#d-hq-badge').hidden, false, 'Later keeps the request pending');
});

test('Reject mints a nonce, shows a pending state, then removes the card', async () => {
  let listed = 0;
  const h = harness({
    'GET /requests': () => ({ data: { requests: listed++ < 2 ? [req('a'), req('b')] : [req('b')] } }),
    'POST /registrations': 'gate',
    'POST /reject': { data: { request_id: 'a', status: 'cancelled' } },
  });
  await h.ctrl.start();
  h.ctrl.openQueue();
  await waitUntil('cards drawn', () => cards(h).length === 2 && h.count('GET', '/requests') === 2);
  click(h.q('[data-hq-key="reject:a"]'), false);
  assert.equal(h.count('POST', '/registrations'), 0, 'synthetic reject ignored');
  click(h.q('[data-hq-key="reject:a"]'));
  await waitUntil('nonce requested', () => h.gates.length === 1);
  const rej = h.q('[data-hq-key="reject:a"]');
  assert.equal(rej.textContent, 'Rejecting…');
  assert.equal(rej.disabled, true);
  assert.equal(h.q('[data-hq-key="review:a"]').disabled, true);
  h.gates[0]({ data: { nonce: 'n-9' } });
  await waitUntil('card removed and list reloaded', () => cards(h).join() === 'b' && h.count('GET', '/requests') === 3);
  const posts = h.calls.filter((c) => c.method === 'POST');
  assert.deepEqual(posts, [
    { method: 'POST', path: '/registrations', body: { request_id: 'a' } },
    { method: 'POST', path: '/reject', body: { request_id: 'a', nonce: 'n-9' } },
  ]);
  assert.equal(h.q('#d-hq-badge').textContent, '1 secret request');
});

test('a failed reject reports inline and re-enables the card', async () => {
  const h = harness({
    'GET /requests': { data: { requests: [req('a')] } },
    'POST /registrations': { data: { nonce: 'n-1' } },
    'POST /reject': { status: 403, data: { error: 'invalid_nonce' } },
  });
  await h.ctrl.start();
  h.ctrl.openQueue();
  await waitUntil('card drawn', () => cards(h).length === 1);
  const ok = await h.ctrl.reject('a');
  assert.equal(ok, false);
  const err = h.q('[data-hq-id="a"]').querySelector('.d-hq-err');
  assert.ok(err);
  assert.equal(err.getAttribute('role'), 'alert');
  assert.match(err.textContent, /^Failed: /);
  assert.equal(h.q('[data-hq-key="reject:a"]').disabled, false);
  assert.equal(h.q('[data-hq-key="reject:a"]').textContent, 'Reject');
  h.win.emit('ws:http-auth-changed', { action: 'rejected', request_id: 'a' });
  await waitUntil('error cleared on change event', () => !h.q('.d-hq-err'));
});

test('polls only while visible and reloads on visibility and change events', async () => {
  const h = harness({ 'GET /requests': { data: { requests: [] } } });
  await h.ctrl.start();
  assert.equal(h.q('#d-hq-badge').hidden, true, 'no badge without requests');
  assert.equal(h.intervals().length, 1);
  h.doc.visibilityState = 'hidden';
  h.doc.fire('visibilitychange');
  assert.equal(h.intervals().length, 0, 'hidden page stops polling');
  h.doc.visibilityState = 'visible';
  h.doc.fire('visibilitychange');
  assert.equal(h.intervals().length, 1);
  await waitUntil('reloaded on visible', () => h.count('GET', '/requests') === 2);
  h.win.emit('ws:http-auth-changed', { action: 'saved', request_id: 'x' });
  await waitUntil('reloaded on change', () => h.count('GET', '/requests') === 3);
  h.intervals()[0].fn();
  await waitUntil('poll tick loads', () => h.count('GET', '/requests') === 4);
  h.ctrl.stop();
  assert.equal(h.intervals().length, 0);
  assert.equal(h.win.count('ws:http-auth-changed'), 0);
});

test('an older daemon without the route turns the UI off', async () => {
  const h = harness({ 'GET /requests': { status: 404, data: { error: 'not_found' } } });
  await h.ctrl.start();
  assert.equal(h.intervals().length, 0);
  assert.equal(h.q('#d-hq-badge').hidden, true);
  await h.ctrl.load();
  assert.equal(h.count('GET', '/requests'), 1, 'no further requests once off');
});

test('a transient load failure shows in the queue without leaking placeholders', async () => {
  const h = harness({ 'GET /requests': [{ data: { requests: [req('a')] } }, 'network'] });
  await h.ctrl.start();
  h.ctrl.openQueue();
  await waitUntil('failure shown', () => /Could not load requests/.test(h.q('.d-hq-note').textContent));
  assert.equal(h.q('.d-hq-note').getAttribute('role'), 'alert');
  assert.deepEqual(cards(h), ['a'], 'last good list stays');
  const text = all(h.doc.body).map((n) => n.textContent).join('\n');
  assert.ok(!/undefined|\{0\}/.test(text), 'no placeholder leaks');
});

test('non-local viewer without data-sysopen skips auto-start, start, load, listeners and polling', async () => {
  const h = harness({ 'GET /requests': { data: { requests: [req('a')] } } }, { local: false });
  await h.ctrl.start();
  await h.ctrl.load();
  assert.equal(h.count('GET', '/requests'), 0, 'non-local create().start()/load() makes zero fetches');
  assert.equal(h.intervals().length, 0, 'non-local viewer starts no poll interval');
  assert.equal(h.win.count('ws:http-auth-changed'), 0, 'non-local viewer registers no change listener');

  for (const local of [false, true]) {
    const doc = makeDoc({ local });
    const top = doc.createElement('div');
    doc.body.appendChild(top);
    const hire = doc.createElement('button');
    hire.id = 'd-hire-badge';
    top.appendChild(hire);
    const fetched = [];
    const timers = [];
    const cap = loadAsset('dashboard-frontend-capture.js', { document: doc, addEventListener() {} });
    const { tr } = makeTr(EN);
    const sb = loadAsset('dashboard-http-auth-requests.js', {
      WsHTTPAuthModel: Model,
      document: doc,
      wsT: tr,
      wsTn: (key, n) => tr(key + (n === 1 ? '.one' : '.other'), n),
      wsIsLocalViewer: cap.wsIsLocalViewer,
      fetch: async (url) => { fetched.push(url); return { ok: true, status: 200, json: async () => ({ requests: [] }) }; },
      addEventListener() {},
      removeEventListener() {},
      setTimeout: () => 1,
      clearTimeout() {},
      setInterval: (fn, ms) => { timers.push(ms); return 1; },
      clearInterval() {},
    });
    if (local) {
      assert.ok(sb.wsHTTPAuthRequests, 'local viewer auto-starts');
      assert.deepEqual(fetched, ['/api/http-auth/requests']);
      assert.deepEqual(timers, [20000]);
    } else {
      assert.equal(sb.wsHTTPAuthRequests, undefined, 'non-local viewer skips auto-start');
      assert.deepEqual(fetched, []);
      assert.deepEqual(timers, []);
    }
  }
});
