// Run locally: cd agents-plugin-tool/internal/wsdashboard && node --test testdata/http-auth-requests.test.cjs
//
// Behavior tests for the async lead secret request cards
// (assets/dashboard-http-auth-requests.js with the classic model
// frontend/src/http-auth-requests-model.ts): restart recovery without a
// toast, arrival toasts, badge counts, untrusted reason rendering, mutation
// warnings, trusted-only Review/Reject, the reject nonce sequence with
// pending and failure states, refresh triggers, turning off on an older
// daemon, and the separate single-use curl approval queue. Each test builds its own fake DOM, fetch router, and timer queue.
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
  const inits = [];
  const fetch = async (url, init) => {
    const method = (init && init.method) || 'GET';
    const p = url.replace(/^\/api\/http-auth/, '');
    const body = init && init.body ? JSON.parse(init.body) : undefined;
    calls.push({ method, path: p, body });
    inits.push(init || {});
    const handler = routes[method + ' ' + p];
    assert.ok(handler, 'unexpected request ' + method + ' ' + p);
    let r = typeof handler === 'function' ? handler(body) : Array.isArray(handler) ? handler.shift() : handler;
    if (r === 'gate') r = await new Promise((resolve) => gates.push(resolve));
    if (r === 'network') throw new Error('offline');
    const status = r.status || 200;
    return { ok: status < 300, status, json: async () => r.data };
  };
  const { tr } = makeTr((extra && extra.table) || EN);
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
  return { clock, doc, win, ctrl, calls, inits, gates, opened, timers, q, count, intervals, timeouts };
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
  const request = req('a', { domain: 'openrouter.ai' }, { target_url: 'https://openrouter.ai/', slot: 'openrouter', alias: 'openrouter' });
  const h = harness({ 'GET /requests': { data: { requests: [request] } } });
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

// --- single-use curl approvals ----------------------------------------------

function approval(id, extra, facts) {
  return Object.assign({
    approval_id: id, requester: 'sub-' + id, label: 'child ' + id, kind: 'curl', scope: 's-1', digest: 'digest-' + id,
    facts: Object.assign({
      slot_id: 's-1', slot_name: 'ci', generation: 3, method: 'GET', target: 'https://api.example.com/a',
      has_query: false, has_headers: false, body_bytes: 0, file_bytes: 0,
    }, facts || {}),
  }, extra || {});
}

// A mutable daemon queue: tests change what the next GET returns.
function queue(approvals, requests) {
  const state = { approvals, requests: requests || [] };
  state.get = () => ({ data: { requests: state.requests.slice(), approvals: state.approvals.slice() } });
  return state;
}

const approvalIDs = (h) => h.doc.body.querySelectorAll('.d-hq-approval').map((c) => c.getAttribute('data-approval-id'));
const article = (h, id) => h.q('.d-hq-approval[data-approval-id="' + id + '"]');
const action = (h, verb, id) => h.q('[data-hq-key="' + verb + ':' + id + '"]');
const posts = (h) => h.calls.filter((c) => c.method === 'POST');
// openQueue also reloads; wait for that read before changing the daemon queue.
async function openSettled(h) {
  const before = h.count('GET', '/requests');
  h.ctrl.openQueue();
  await waitUntil('queue reload settled', () => h.count('GET', '/requests') === before + 1 && !h.ctrl.state.loading);
}
// Everything a reader or a DOM scraper can see, including attribute values.
const exposed = (h) => all(h.doc.body).map((n) => n.textContent + ' ' + Object.values(n.attrs).join(' ')).join('\n');

test('approvals queue apart from proposals, survive polls, and leave when withdrawn', async () => {
  const daemon = queue([approval('same')], [req('same')]);
  const h = harness({ 'GET /requests': daemon.get });
  await h.ctrl.start();
  assert.equal(h.q('.d-hq-toast'), null, 'the first load never toasts');
  assert.equal(h.q('#d-hq-badge').textContent, EN['js.http_auth.approval.badge'].replace('{0}', '2'));
  await openSettled(h);
  assert.deepEqual(approvalIDs(h), ['same']);
  assert.deepEqual(cards(h), [null, 'same'], 'approvals come first and carry no proposal ID');
  const card = article(h, 'same');
  assert.equal(card.getAttribute('data-ws-dom-exclude'), '1');
  assert.equal(card.querySelector('[data-hq-key="review:same"]'), null);
  assert.equal(card.querySelector('[data-hq-key="reject:same"]'), null);
  assert.equal(card.querySelector('.d-hq-who-id').textContent, 'sub-same');
  assert.equal(card.querySelector('.d-hq-who-label').textContent, 'child same');
  assert.equal(card.querySelector('.d-hq-digest').textContent, 'digest-same');

  daemon.requests = [];
  await h.ctrl.load();
  assert.equal(article(h, 'same'), card, 'a proposal change keeps the approval card mounted');
  assert.equal(h.q('[data-hq-id]'), null);
  assert.equal(h.q('#d-hq-badge').textContent, EN['js.http_auth.approval.badge'].replace('{0}', '1'));

  action(h, 'approve', 'same').focus();
  daemon.approvals = [];
  await h.ctrl.load();
  assert.deepEqual(approvalIDs(h), []);
  assert.equal(h.doc.activeElement, h.q('.d-hq-pop'), 'focus stays in the queue when its card is withdrawn');
  assert.equal(h.q('#d-hq-badge').hidden, true);
  assert.equal(h.q('.d-hq-note').textContent, EN['js.http_auth.requests.empty']);
});

test('a polled approval toasts, reviews only on a trusted click, and drops its toast when gone', async () => {
  const daemon = queue([]);
  const h = harness({ 'GET /requests': daemon.get });
  await h.ctrl.start();
  daemon.approvals = [approval('p1')];
  h.intervals()[0].fn();
  await waitUntil('arrival toast', () => !!h.q('.d-hq-toast'));
  const toast = h.q('.d-hq-toast');
  assert.equal(toast.getAttribute('data-hq-approval'), 'p1');
  assert.equal(toast.getAttribute('data-hq-id'), null);
  assert.equal(toast.getAttribute('data-ws-dom-exclude'), '1');
  click(toast.querySelector('[data-hq-act="toast-review"]'), false);
  assert.equal(h.q('.d-hq-pop'), null);
  click(toast.querySelector('[data-hq-act="toast-review"]'));
  assert.equal(h.doc.activeElement, article(h, 'p1'), 'the article is focused, not a decision button');
  await waitUntil('reload settled', () => !h.ctrl.state.loading);
  assert.equal(posts(h).length, 0, 'reviewing decides nothing');

  daemon.approvals = [approval('p1'), approval('p2')];
  await h.ctrl.load();
  assert.equal(h.q('.d-hq-toast').getAttribute('data-hq-approval'), 'p2');
  daemon.approvals = [approval('p1')];
  await h.ctrl.load();
  assert.equal(h.q('.d-hq-toast'), null);
});

test('a proposal store outage keeps approvals reachable and recovery does not re-toast', async () => {
  const replies = {
    up: { data: { requests: [req('r')], approvals: [] } },
    degraded: { data: { requests: [], requests_unavailable: true, approvals: [approval('o')] } },
    down: { status: 503, data: { error: 'requests_unavailable' } },
  };
  let mode = 'up';
  const h = harness({
    'GET /requests': () => replies[mode],
    'POST /approval-nonce': { data: { nonce: 'n-o' } },
    'POST /decide': () => { mode = 'down'; return { data: { ok: true } }; },
  });
  await h.ctrl.start();
  mode = 'degraded';
  await h.ctrl.load();
  await openSettled(h);
  assert.deepEqual(approvalIDs(h), ['o']);
  assert.equal(h.q('.d-hq-note').hidden, false);
  assert.equal(h.q('.d-hq-note').getAttribute('role'), 'alert');
  click(action(h, 'approve', 'o'));
  // The daemon answers 503 once the last approval has left the queue.
  await waitUntil('outage without approvals', () => h.count('GET', '/requests') === 4 && !h.ctrl.state.loading);
  assert.deepEqual(approvalIDs(h), []);
  assert.equal(h.q('#d-hq-badge').hidden, true);
  assert.equal(h.q('.d-hq-note').getAttribute('role'), 'alert');
  assert.equal(h.intervals().length, 1, 'polling continues through the outage');

  mode = 'up';
  await h.ctrl.load();
  assert.deepEqual(cards(h), ['r']);
  assert.equal(h.q('.d-hq-toast'), null, 'an already seen proposal does not arrive again');
});

test('a 503 clears approvals the daemon no longer holds', async () => {
  const h = harness({ 'GET /requests': [
    { data: { requests: [], approvals: [approval('gone')] } },
    { status: 503, data: { error: 'requests_unavailable' } },
  ] });
  await h.ctrl.start();
  assert.equal(h.q('#d-hq-badge').hidden, false);
  await h.ctrl.load();
  assert.equal(h.ctrl.state.approvals.length, 0);
  assert.equal(h.q('#d-hq-badge').hidden, true);
});

test('hostile approval data renders redacted, as text, or not at all', async () => {
  const hostileID = 'h"]<img>';
  const h = harness({ 'GET /requests': { data: { requests: [], approvals: [
    approval(hostileID, { label: '<b>\u202Eboss\u2028</b>', justification: 'SECRET-justification' }, {
      target: 'http://api.example.com/p?token=SECRET-query#SECRET-fragment',
      headers: { Authorization: 'SECRET-header' }, has_headers: true, body_bytes: 7, file_bytes: 9, metadata_unavailable: true,
    }),
    approval('userinfo', {}, { target: 'https://u:SECRET-userinfo@api.example.com/' }),
    approval('script', {}, { target: 'javascript:alert(1)' }),
    approval('scope', { scope: 'other-slot' }),
    approval('kind', { kind: 'exec' }),
    approval('digest', { digest: '' }),
    approval('size', {}, { body_bytes: -1 }),
    approval('query', {}, { has_query: 'yes' }),
    { approval_id: 'nofacts', kind: 'curl' },
    null,
  ] } } });
  await h.ctrl.start();
  await openSettled(h);
  assert.deepEqual(approvalIDs(h), [hostileID]);
  assert.equal(h.q('#d-hq-badge').textContent, EN['js.http_auth.approval.badge'].replace('{0}', '1'));
  const card = h.q('.d-hq-approval');
  const label = card.querySelector('.d-hq-who-label');
  assert.equal(label.textContent, '<b>boss </b>');
  assert.deepEqual(label.children.map((n) => n.nodeType), [3]);
  assert.equal(card.querySelectorAll('img').length + card.querySelectorAll('b').length, 0);
  assert.equal(card.querySelector('.d-hq-url').textContent, 'http://api.example.com/p');
  assert.ok(card.textContent.includes(EN['js.http_auth.approval.query']));
  assert.ok(card.textContent.includes(EN['js.http_auth.approval.headers']));
  assert.ok(card.textContent.includes(EN['js.http_auth.requests.card.lan']));
  assert.equal(card.querySelector('.d-hq-interrupted').textContent, EN['js.http_auth.delegation.unavailable']);
  assert.doesNotMatch(exposed(h), /SECRET|javascript:/);
});

test('allow and deny each send one ID, its own nonce and nothing else', async () => {
  const daemon = queue([approval('one'), approval('two')]);
  const decided = [];
  const h = harness({
    'GET /requests': daemon.get,
    'POST /approval-nonce': 'gate',
    'POST /decide': (body) => {
      decided.push(body);
      daemon.approvals = daemon.approvals.filter((a) => a.approval_id !== body.approval_id);
      return { data: { ok: true } };
    },
  });
  await h.ctrl.start();
  await openSettled(h);
  for (const [verb, id] of [['approve', 'one'], ['deny', 'two']]) click(action(h, verb, id), false);
  assert.equal(posts(h).length, 0, 'synthetic decisions send nothing');

  const allow = action(h, 'approve', 'one');
  allow.focus();
  click(allow);
  assert.equal(h.doc.activeElement, article(h, 'one'), 'focus moves off the button before it is disabled');
  assert.equal(allow.disabled, true);
  assert.equal(action(h, 'deny', 'one').disabled, true);
  assert.equal(article(h, 'one').getAttribute('aria-busy'), 'true');
  assert.equal(action(h, 'deny', 'two').disabled, false, 'other approvals stay actionable');
  allow.fire('click', ev(true));
  action(h, 'deny', 'one').fire('click', ev(true));
  click(action(h, 'deny', 'two'));
  await waitUntil('both nonces requested', () => h.gates.length === 2);
  assert.equal(h.count('POST', '/approval-nonce'), 2);

  h.gates[1]({ data: { nonce: 'nonce-two' } });
  await waitUntil('second decided first', () => approvalIDs(h).join() === 'one');
  assert.equal(action(h, 'approve', 'one').disabled, true, 'the first is still in flight');
  h.gates[0]({ data: { nonce: 'nonce-one' } });
  await waitUntil('both removed', () => approvalIDs(h).length === 0 && !h.ctrl.state.loading);
  assert.deepEqual(decided, [
    { approval_id: 'two', approve: false, nonce: 'nonce-two' },
    { approval_id: 'one', approve: true, nonce: 'nonce-one' },
  ]);
  assert.deepEqual(posts(h).filter((c) => c.path === '/approval-nonce').map((c) => c.body),
    [{ approval_id: 'one' }, { approval_id: 'two' }]);
  h.calls.forEach((c, i) => {
    assert.equal(h.inits[i].credentials, 'same-origin');
    if (c.method === 'POST') assert.equal(h.inits[i].headers['Content-Type'], 'application/json');
  });
});

test('a failed decision reports on its card and a retry mints a new nonce', async () => {
  const failures = [
    { nonce: { status: 403, data: { error: 'forbidden' } } },
    { nonce: { data: {} } },
    { nonce: { data: { nonce: 'spent' } }, decide: { status: 409, data: { error: 'stale' } } },
    { nonce: { data: { nonce: 'lost' } }, decide: 'network' },
  ];
  for (const failure of failures) {
    const daemon = queue([approval('f')]);
    const nonces = [failure.nonce, { data: { nonce: 'fresh' } }];
    const decides = (failure.decide ? [failure.decide] : []).concat({ data: { ok: true } });
    const h = harness({ 'GET /requests': daemon.get, 'POST /approval-nonce': nonces, 'POST /decide': decides });
    await h.ctrl.start();
    await openSettled(h);
    const err = article(h, 'f').querySelector('.d-hq-err');
    assert.equal(err.hidden, true);
    click(action(h, 'approve', 'f'));
    await waitUntil('failure shown', () => !err.hidden && !h.ctrl.state.loading);
    assert.equal(err.getAttribute('role'), 'alert');
    assert.equal(err.textContent, EN['js.http_auth.approval.failed']);
    assert.equal(h.count('POST', '/decide'), failure.decide ? 1 : 0, 'no decision without a nonce');
    assert.equal(action(h, 'deny', 'f').disabled, false);
    await h.ctrl.load();
    assert.equal(err.hidden, false, 'the error survives a poll while the approval is pending');

    click(action(h, 'deny', 'f'));
    await waitUntil('retry accepted', () => h.count('POST', '/decide') === (failure.decide ? 2 : 1) && !h.ctrl.state.deciding.size);
    assert.deepEqual(posts(h).at(-1).body, { approval_id: 'f', approve: false, nonce: 'fresh' });
    h.ctrl.stop();
  }
});

test('retained decision buttons do nothing once their card or queue is gone', async () => {
  const stale = {
    withdrawn: async (h, daemon) => { daemon.approvals = []; await h.ctrl.load(); },
    closed: async (h) => h.ctrl.closeQueue(),
    reopened: async (h) => { h.ctrl.closeQueue(); await openSettled(h); },
    stopped: async (h) => h.ctrl.stop(),
    hidden: async (h) => { h.doc.visibilityState = 'hidden'; h.doc.fire('visibilitychange'); },
  };
  for (const [name, makeStale] of Object.entries(stale)) {
    const daemon = queue([approval('s')]);
    const h = harness({ 'GET /requests': daemon.get });
    await h.ctrl.start();
    await openSettled(h);
    const buttons = [action(h, 'approve', 's'), action(h, 'deny', 's')];
    await makeStale(h, daemon);
    for (const b of buttons) b.fire('click', ev(true));
    assert.equal(posts(h).length, 0, name);
    h.ctrl.stop();
  }
});

test('a poll that began before a decision cannot bring the card back', async () => {
  const daemon = queue([approval('late')]);
  let hold = false;
  const h = harness({
    'GET /requests': () => (hold ? 'gate' : daemon.get()),
    'POST /approval-nonce': { data: { nonce: 'n' } },
    'POST /decide': { data: { ok: true } },
  });
  await h.ctrl.start();
  await openSettled(h);
  const old = daemon.get();
  hold = true;
  h.intervals()[0].fn();
  await waitUntil('poll in flight', () => h.gates.length === 1);
  click(action(h, 'approve', 'late'));
  await waitUntil('decided', () => approvalIDs(h).length === 0);
  hold = false;
  daemon.approvals = [];
  const before = h.count('GET', '/requests');
  h.gates[0](old);
  await waitUntil('follow-up read', () => h.count('GET', '/requests') === before + 1 && !h.ctrl.state.loading);
  assert.deepEqual(approvalIDs(h), []);
  assert.equal(h.q('#d-hq-badge').hidden, true);
  assert.equal(h.q('.d-hq-toast'), null);
});

test('a daemon that drops the route removes approvals and the queue', async () => {
  const h = harness({ 'GET /requests': [
    { data: { requests: [], approvals: [approval('x')] } },
    { data: { requests: [], approvals: [approval('x')] } },
    { status: 403, data: { error: 'forbidden' } },
  ] });
  await h.ctrl.start();
  await openSettled(h);
  await h.ctrl.load();
  assert.equal(h.q('.d-hq-pop'), null);
  assert.equal(h.q('#d-hq-badge').hidden, true);
  assert.equal(h.intervals().length, 0);
});

test('closing the queue refocuses the badge only while it is shown and attached', async () => {
  const daemon = queue([approval('b')]);
  const h = harness({ 'GET /requests': daemon.get });
  await h.ctrl.start();
  const badge = h.q('#d-hq-badge');
  assert.equal(badge.isConnected, true);
  const openByBadge = async () => {
    const before = h.count('GET', '/requests');
    click(badge);
    await waitUntil('queue reload settled', () => h.count('GET', '/requests') === before + 1 && !h.ctrl.state.loading);
  };
  const close = () => click(h.q('.d-hq-pop-hd').querySelector('.d-hire-x'));

  await openByBadge();
  close();
  assert.equal(h.doc.activeElement, badge);

  await openByBadge();
  daemon.approvals = [];
  await h.ctrl.load();
  close();
  assert.notEqual(h.doc.activeElement, badge, 'a hidden badge is not focused');

  daemon.approvals = [approval('b')];
  await h.ctrl.load();
  await openByBadge();
  badge.parentNode.removeChild(badge);
  assert.equal(badge.isConnected, false);
  close();
  assert.notEqual(h.doc.activeElement, badge, 'a removed badge is not focused');

  await h.ctrl.load();
  const next = h.q('#d-hq-badge');
  assert.ok(next && next !== badge && next.isConnected, 'a removed badge is replaced');
});

test('the approval queue renders from every active locale table', async () => {
  const dir = path.join(__dirname, '../../wsi18n/tables');
  const files = fs.readdirSync(dir).filter((f) => f.endsWith('.json'));
  assert.equal(files.length, 11);
  for (const file of files) {
    const table = JSON.parse(fs.readFileSync(path.join(dir, file), 'utf8'));
    const h = harness({
      'GET /requests': { data: { requests: [], approvals: [approval('l', {}, { has_query: true, has_headers: true, body_bytes: 11, file_bytes: 22, metadata_unavailable: true })] } },
      'POST /approval-nonce': { status: 500, data: {} },
    }, { table });
    await h.ctrl.start();
    await openSettled(h);
    click(action(h, 'approve', 'l'));
    await waitUntil(file + ' failure shown', () => !article(h, 'l').querySelector('.d-hq-err').hidden);
    assert.equal(action(h, 'approve', 'l').textContent, table['js.http_auth.approval.allow'], file);
    assert.equal(action(h, 'deny', 'l').textContent, table['js.http_auth.approval.deny'], file);
    assert.match(article(h, 'l').textContent, /11[^]*22/, file);
    assert.doesNotMatch(exposed(h), /\{[0-9]+\}|undefined|js\.http_auth/, file);
    h.ctrl.stop();
  }
});
