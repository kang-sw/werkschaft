// Run locally: cd agents-plugin-tool/internal/wsdashboard && node --test testdata/http-auth-settings.test.cjs
//
// Behavior tests for Settings -> HTTP Auth Store
// (assets/dashboard-settings-http-auth.js with the classic model
// frontend/src/http-auth-requests-model.ts): filter counts and search, the
// linked OpenRouter row, the dashed OpenRouter registration card (1s hold
// guards, save payload, failure readback, focus), trusted-only modal opens, the inline
// 1.5s hold-confirm delete strip (trusted gesture, DOM exclusion, single-use
// nonce then delete), failure reporting, refresh on ws:http-auth-changed, and
// the per-slot approval delegation switch.
// Each test builds its own fake DOM, fetch router, and window.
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
const NOW = Date.parse('2026-12-26T00:00:00Z');

function slots() {
  return [
    { id: 's-gh', slot: 'default', target_url: 'https://api.github.com', git_host: 'github.com', visibility: 'default-shared', auth_method: 'oauth2_device', scopes: ['repo'], expires_at: '2026-12-26T00:30:00Z' },
    { id: 's-int', slot: 'ci', alias: 'jenkins', target_url: 'http://10.0.0.5:8080/api', allow_http_plaintext: true, visibility: 'explicit-grant', auth_method: 'header', field: 'X-Token', prefix: '' },
    { id: 'slt_or', slot: 'openrouter', target_url: 'https://openrouter.ai/', visibility: 'explicit-grant', auth_method: 'bearer', linked_provider: 'openrouter' },
  ];
}

function harness(routes, extra) {
  const doc = makeDoc();
  const win = makeWin();
  win.CustomEvent = CustomEvent;
  win.dispatchEvent = event => win.emit(event.type, event.detail);
  win.WsHTTPAuthModal = Modal;
  win.document = doc;
  win.WsInfoTip = require('../../../frontend/src/lib/info-tooltip.ts').infoTip;
  const calls = [];
  const fetch = async (url, init) => {
    const method = (init && init.method) || 'GET';
    const p = url.replace(/^\/api\/http-auth/, '');
    const body = init && init.body ? JSON.parse(init.body) : undefined;
    calls.push({ method, path: p, body });
    const handler = routes[method + ' ' + p];
    assert.ok(handler, 'unexpected request ' + method + ' ' + p);
    const r = await (typeof handler === 'function' ? handler(body) : Array.isArray(handler) ? handler.shift() : handler);
    if (r === 'network') throw new Error('offline');
    const status = r.status || 200;
    return { ok: status < 300, status, json: async () => r.data };
  };
  const { tr } = makeTr((extra && extra.table) || EN);
  const opened = [];
  const sections = [];
  const holds = [];
  const el = (tag, cls, text) => {
    const n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  };
  const button = (cls, text, handler) => {
    const n = el('button', cls, text);
    n.type = 'button';
    if (handler) n.addEventListener('click', handler);
    return n;
  };
  const ctx = Object.assign({
    el, button, tr, win, fetch,
    now: () => NOW,
    // The asset runs in its own vm realm; JSON round-trips normalize prototypes.
    opener: (opts) => { opened.push(JSON.parse(JSON.stringify(opts))); return Promise.resolve(true); },
    selectSection: (name, provider) => sections.push([name, provider]),
    hold: { attach: (node, opts) => {
      const record = { node, opts, destroyed: false };
      holds.push(record);
      return { destroy() { record.destroyed = true; } };
    } },
  }, extra || {});
  const sb = loadAsset('dashboard-settings-http-auth.js', { WsHTTPAuthModel: Model });
  const panel = sb.WsSettingsHTTPAuth.create(ctx);
  doc.body.appendChild(panel.element);
  const root = panel.element;
  const q = (sel) => root.querySelector(sel);
  const key = (k) => q('[data-hs-key="' + k + '"]');
  const count = (method, p) => calls.filter((c) => c.method === method && c.path === p).length;
  const lastHold = () => holds[holds.length - 1];
  return { doc, win, root, panel, calls, opened, sections, holds, q, key, count, lastHold };
}

const rows = (h) => h.root.querySelectorAll('.hs-row').map((r) => r.getAttribute('data-slot-id'));
const click = (node, trusted = true) => {
  assert.ok(node, 'click target exists');
  assert.equal(node.disabled, false, 'click target enabled');
  node.fire('click', ev(trusted));
};

test('returns null without the model so the section stays hidden', () => {
  const sb = loadAsset('dashboard-settings-http-auth.js', {});
  assert.equal(sb.WsSettingsHTTPAuth.create({ el() {}, button() {}, tr() {} }), null);
});

test('lists slots with filter counts, search, and row metadata', async () => {
  const h = harness({ 'GET /slots': { data: { slots: slots() } } });
  h.panel.open();
  await waitUntil('slots rendered', () => rows(h).length === 3);
  const n = (f) => h.q('[data-hs-filter="' + f + '"]').querySelector('.hs-n').textContent;
  assert.deepEqual(['all', 'shared', 'explicit', 'oauth'].map(n), ['3', '1', '2', '1']);
  assert.equal(h.q('[data-hs-filter="all"]').getAttribute('aria-checked'), 'true');

  click(h.q('[data-hs-filter="explicit"]'), false);
  assert.deepEqual(rows(h), ['s-int', 'slt_or']);
  assert.equal(h.q('[data-hs-filter="explicit"]').getAttribute('aria-checked'), 'true');
  const row = h.q('[data-slot-id="s-int"]');
  assert.match(row.textContent, /http:\/\/10\.0\.0\.5:8080\/api/);
  assert.match(row.textContent, /alias jenkins/);
  assert.match(row.textContent, /X-Token: ••••/);
  assert.match(row.textContent, /Plaintext HTTP allowed/);
  assert.equal(row.querySelector('.hs-mono').getAttribute('data-k'), 'loc');

  click(h.q('[data-hs-filter="all"]'));
  const search = h.q('[data-hs-search]');
  search.value = 'GITHUB';
  search.fire('input', ev(true));
  assert.deepEqual(rows(h), ['s-gh']);
  const gh = h.q('[data-slot-id="s-gh"]');
  assert.match(gh.textContent, /expires in 30 min/);
  assert.match(gh.textContent, /scopes repo/);
  assert.equal(h.key('rotate:s-gh').getAttribute('aria-label'), 'Sign in again');
  search.value = 'nothing-matches';
  search.fire('input', ev(true));
  assert.deepEqual(rows(h), []);
  assert.equal(h.q('.hs-empty').textContent, EN['js.http_auth.store.no_match']);
});

test('generic PKCE slots are labeled and searched as Generic OAuth2, never as GitLab, in every locale', async () => {
  const pkce = { slot: 'x', visibility: 'explicit-grant', auth_method: 'oauth2_pkce', token_endpoint: 'https://id.example.test/token', client_id: 'app' };
  const list = [
    { ...pkce, id: 'gen', target_url: 'https://api.example.test/v1' },
    { ...pkce, id: 'gl', target_url: 'https://code.corp.example/api/v4', git_host: 'code.corp.example', api_host: 'code.corp.example' },
    // Half a binding is still a forge binding.
    { ...pkce, id: 'half', target_url: 'https://half.example/api/v4', api_host: 'half.example' },
  ];
  const dir = path.join(__dirname, '../../wsi18n/tables');
  const files = fs.readdirSync(dir).filter((f) => f.endsWith('.json')).sort();
  assert.ok(files.length > 1);
  for (const file of files) {
    const table = JSON.parse(fs.readFileSync(path.join(dir, file), 'utf8'));
    const generic = table['js.http_auth.modal.method.generic'];
    const gitlab = table['js.http_auth.modal.method.pkce'];
    assert.ok(generic && gitlab && generic !== gitlab, file);
    const h = harness({ 'GET /slots': { data: { slots: list } } }, { table });
    h.panel.open();
    await waitUntil('slots rendered', () => rows(h).length === 3);
    const label = (id) => h.q('[data-slot-id="' + id + '"]').querySelector('.hs-meth').textContent;
    assert.deepEqual(['gen', 'gl', 'half'].map(label), [generic, gitlab, gitlab], file);
    assert.equal(h.q('[data-hs-filter="oauth"]').querySelector('.hs-n').textContent, '3');
    const search = h.q('[data-hs-search]');
    for (const [query, want] of [[generic.toUpperCase(), ['gen']], [gitlab, ['gl', 'half']]]) {
      search.value = query;
      search.fire('input', ev(true));
      assert.deepEqual(rows(h), want, file + ': ' + query);
    }
    h.panel.teardown();
  }
});

test('a generic slot opens the shared modal for edit and sign-in again from trusted clicks only', async () => {
  const slot = { id: 'gen', slot: 'x', target_url: 'https://api.example.test/v1', visibility: 'explicit-grant', auth_method: 'oauth2_pkce' };
  const h = harness({ 'GET /slots': { data: { slots: [slot] } } });
  h.panel.open();
  await waitUntil('slot rendered', () => rows(h).length === 1);
  assert.equal(h.key('rotate:gen').getAttribute('aria-label'), EN['js.http_auth.store.rotate.reauth']);
  for (const key of ['edit:gen', 'rotate:gen']) click(h.key(key), false);
  assert.deepEqual(h.opened, []);
  for (const key of ['edit:gen', 'rotate:gen']) click(h.key(key));
  assert.deepEqual(h.opened, [{ slot_id: 'gen', entry: 'settings' }, { slot_id: 'gen', entry: 'settings', rotate: true }]);
});

test('rows show the full target, the API host, and slots that share a scope', async () => {
  const list = [
    { id: 'a', slot: 'default', target_url: 'https://api.github.com/', git_host: 'github.com', api_host: 'api.github.com', visibility: 'explicit-grant', auth_method: 'bearer' },
    { id: 'b', slot: 'bot', target_url: 'https://api.github.com/repos', visibility: 'explicit-grant', auth_method: 'bearer' },
    { id: 'c', slot: 'x', target_url: 'https://corp.example/one', visibility: 'explicit-grant', auth_method: 'bearer' },
    { id: 'd', slot: 'y', target_url: 'https://corp.example/one-two', visibility: 'explicit-grant', auth_method: 'bearer' },
  ];
  const h = harness({ 'GET /slots': { data: { slots: list } } });
  h.panel.open();
  await waitUntil('slots rendered', () => rows(h).length === 4);
  const row = (id) => h.q('[data-slot-id="' + id + '"]');
  assert.equal(row('a').querySelector('.hs-host').textContent, 'https://api.github.com/');
  assert.match(row('a').textContent, /git host github\.com → api\.github\.com/);
  for (const id of ['a', 'b']) {
    const badge = row(id).querySelector('[data-hs-same="2"]');
    assert.equal(badge.textContent, EN['js.http_auth.store.overlap'].replace('{0}', '2'));
    assert.ok(badge.parentNode.querySelector('[role="tooltip"]').textContent.includes(EN['js.http_auth.store.overlap_help']));
    assert.match(badge.parentNode.querySelector('[role="tooltip"]').textContent, /default, bot/);
    assert.ok(badge.parentNode.querySelector('button.lmenu-q'));
  }
  for (const id of ['c', 'd']) assert.equal(row(id).querySelector('[data-hs-same]'), null, 'sibling paths do not share a scope');
});

test('linked OpenRouter offers Edit and trusted Account jumps, refreshing only the missing-key badge', async () => {
  const h = harness({ 'GET /slots': [true, false].map(linked_key_configured => ({ data: { slots: slots(), linked_key_configured } })) });
  h.panel.open();
  const row = () => h.q('[data-slot-id="slt_or"]');
  await waitUntil('link rendered', () => !!row());
  assert.ok(row().hasAttribute('data-linked'));
  const linked = EN['js.http_auth.store.badge.linked'];
  const missing = EN['js.http_auth.store.badge.linked_key_missing'];
  assert.ok(row().textContent.includes(linked));
  assert.ok(!row().textContent.includes(missing));
  for (const target of [h.key('rotate:slt_or'), row().querySelector('[data-hs-account]')]) {
    click(target, false);
    click(target);
  }
  assert.deepEqual(h.sections, [['account', 'openrouter'], ['account', 'openrouter']]);
  click(h.key('edit:slt_or'));
  assert.deepEqual(h.opened, [{ slot_id: 'slt_or', entry: 'settings' }]);
  h.panel.refresh();
  await waitUntil('missing key shown', () => row().textContent.includes(missing));
  assert.ok(row().textContent.includes(linked));
  assert.equal(h.key('delete:slt_or').disabled, false);
});

test('deleting a link announces the removed slot and reloads the visible list once', async () => {
  const h = harness({
    'GET /slots': [slots(), slots().slice(0, 2)].map(list => ({ data: { slots: list, linked_key_configured: true } })),
    'POST /registrations': { data: { nonce: 'unlink' } },
    'POST /delete': { data: { ok: true } },
  });
  const changes = [];
  h.win.addEventListener('ws:http-auth-changed', e => changes.push(e.detail));
  h.panel.open();
  await waitUntil('link rendered', () => rows(h).includes('slt_or'));
  click(h.key('delete:slt_or'));
  const { node, opts } = h.lastHold();
  node.fire('pointerdown', ev(true));
  opts.onConfirm(node, true);
  await waitUntil('link removed', () => rows(h).length === 2);
  assert.equal(h.count('GET', '/slots'), 2);
  assert.deepEqual(h.calls.find(c => c.path === '/delete').body, { slot_id: 'slt_or', nonce: 'unlink' });
  assert.deepEqual(changes.map(d => [d.action, d.slot.id, d.slot.linked_provider]), [['deleted', 'slt_or', 'openrouter']]);
});

test('modal opens only from trusted clicks with the right options', async () => {
  const h = harness({ 'GET /slots': { data: { slots: slots() } } });
  h.panel.open();
  await waitUntil('slots rendered', () => rows(h).length === 3);
  click(h.q('[data-hs-sign-in]'), false);
  click(h.q('[data-hs-add]'), false);
  click(h.key('edit:s-int'), false);
  click(h.key('rotate:s-int'), false);
  assert.equal(h.opened.length, 0, 'synthetic clicks never open the modal');
  click(h.q('[data-hs-sign-in]'));
  click(h.q('[data-hs-add]'));
  click(h.key('edit:s-int'));
  click(h.key('rotate:s-int'));
  assert.deepEqual(h.opened, [
    { forge: 'github', entry: 'settings' },
    { entry: 'settings' },
    { slot_id: 's-int', entry: 'settings' },
    { slot_id: 's-int', entry: 'settings', rotate: true },
  ]);
});

test('delete strip holds 1.5s, requires a trusted gesture, and posts nonce then delete', async () => {
  let listed = 0;
  const h = harness({
    'GET /slots': () => ({ data: { slots: listed++ ? slots().filter((s) => s.id !== 's-int') : slots() } }),
    'POST /registrations': { data: { nonce: 'n-1' } },
    'POST /delete': { data: { ok: true } },
  });
  h.panel.open();
  await waitUntil('slots rendered', () => rows(h).length === 3);
  click(h.key('delete:s-int'), false);
  assert.equal(h.q('.hs-del'), null, 'a synthetic click cannot open the delete strip');
  click(h.key('delete:s-int'));
  const strip = h.q('.hs-del');
  assert.ok(strip, 'strip shown');
  assert.equal(strip.getAttribute('data-ws-dom-exclude'), '1');
  assert.match(strip.textContent, /Delete 10\.0\.0\.5:8080 · ci\?/);
  const { node, opts } = h.lastHold();
  assert.equal(node, h.key('hold:s-int'));
  assert.equal(opts.mode, 'bar');
  assert.equal(opts.duration, 1500);

  node.fire('pointerdown', ev(false));
  opts.onConfirm(node, true);
  node.fire('pointerdown', ev(true));
  node.fire('click', ev(false));
  opts.onConfirm(node, true);
  assert.equal(h.count('POST', '/registrations'), 0, 'synthetic or revoked gestures never delete');

  node.fire('pointerdown', ev(true));
  opts.onConfirm(node, true);
  await waitUntil('slot deleted and list reloaded', () => h.count('GET', '/slots') === 2 && rows(h).length === 2);
  const posts = h.calls.filter((c) => c.method === 'POST');
  assert.deepEqual(posts, [
    { method: 'POST', path: '/registrations', body: { slot_id: 's-int' } },
    { method: 'POST', path: '/delete', body: { slot_id: 's-int', nonce: 'n-1' } },
  ]);
  assert.equal(h.q('.hs-del'), null);
  assert.equal(h.q('.hs-status').textContent, 'Deleted ci');
  assert.equal(h.q('.hs-status').hidden, false);
});

test('cancel closes the strip and a failed delete reports inline', async () => {
  const h = harness({
    'GET /slots': { data: { slots: slots() } },
    'POST /registrations': { data: { nonce: 'n-2' } },
    'POST /delete': { status: 409, data: { error: 'stale_slot' } },
  });
  h.panel.open();
  await waitUntil('slots rendered', () => rows(h).length === 3);
  click(h.key('delete:s-gh'));
  click(h.key('cancel:s-gh'));
  assert.equal(h.q('.hs-del'), null);
  click(h.key('delete:s-gh'));
  const { node, opts } = h.lastHold();
  node.fire('keydown', ev(true, { key: 'Enter' }));
  opts.onConfirm(node, true);
  await waitUntil('failure shown', () => !!h.q('.hs-del-err'));
  const err = h.q('.hs-del-err');
  assert.equal(err.getAttribute('role'), 'alert');
  assert.match(err.textContent, /^Delete failed: /);
  assert.equal(h.key('hold:s-gh').disabled, false, 'hold re-enabled for a retry');
  assert.deepEqual(rows(h), ['s-gh', 's-int', 'slt_or']);
});

test('reloads on ws:http-auth-changed only while open and highlights the saved slot', async () => {
  let listed = 0;
  const h = harness({ 'GET /slots': () => ({ data: { slots: listed++ ? slots() : slots().slice(1) } }) });
  h.panel.open();
  await waitUntil('first list', () => rows(h).length === 2);
  assert.equal(h.win.count('ws:http-auth-changed'), 1);
  h.win.emit('ws:http-auth-changed', { action: 'saved', slot: { id: 's-gh' } });
  await waitUntil('reloaded', () => rows(h).length === 3);
  assert.ok(h.q('[data-slot-id="s-gh"]').className.includes('is-new'));
  h.panel.teardown();
  assert.equal(h.win.count('ws:http-auth-changed'), 0);
});

test('load failures surface as an alert without losing the panel', async () => {
  const h = harness({ 'GET /slots': [{ status: 500, data: { error: 'store_unreadable' } }, 'network'] });
  h.panel.open();
  await waitUntil('failure shown', () => h.q('.hs-status').getAttribute('role') === 'alert');
  assert.match(h.q('.hs-status').textContent, /^Could not load slots: /);
  h.panel.refresh();
  await waitUntil('network failure', () => h.count('GET', '/slots') === 2 && /Could not load slots/.test(h.q('.hs-status').textContent));
  const text = all(h.root).map((n) => n.textContent).join('\n');
  assert.ok(!/undefined|\{0\}/.test(text), 'no placeholder leaks');
});

// --- approval delegation ----------------------------------------------------

const delegate = (h, id) => h.key('delegable:' + id);
const switches = (h) => h.root.querySelectorAll('.hs-delegate');
const status = (h) => h.q('.hs-status');

// A daemon whose GET /slots reads back whatever `delegation` currently holds.
function delegationDaemon(delegation, routes, extra) {
  const d = { delegation };
  d.get = () => ({ data: { slots: slots(), delegation: JSON.parse(JSON.stringify(d.delegation)) } });
  d.h = harness(Object.assign({ 'GET /slots': d.get }, routes), extra);
  return d;
}

async function openPanel(h) {
  await h.panel.open();
  assert.equal(rows(h).length, 3);
}

const ALL_OFF = () => ({ 's-gh': { delegable: false }, 's-int': { delegable: false }, 'slt_or': { delegable: false } });
const posted = (h) => h.calls.filter((c) => c.method === 'POST');

test('a daemon without delegation metadata shows no switches', async () => {
  const h = harness({ 'GET /slots': { data: { slots: slots() } } });
  await openPanel(h);
  assert.equal(switches(h).length, 0);
  assert.equal(h.q('.hs-delegation'), null);
  assert.equal(h.key('edit:s-int').disabled, false);
});

test('linked and stored slots show their own switch state and fail closed without one', async () => {
  const d = delegationDaemon({ 's-gh': { delegable: true }, 'slt_or': { delegable: true, unavailable: true } });
  const h = d.h;
  await openPanel(h);
  assert.equal(switches(h).length, 3);
  const state = (id) => [delegate(h, id).getAttribute('role'), delegate(h, id).getAttribute('aria-checked'), delegate(h, id).disabled];
  assert.deepEqual(state('s-gh'), ['switch', 'true', false]);
  assert.deepEqual(state('s-int'), ['switch', 'false', true], 'a missing entry is unavailable');
  assert.deepEqual(state('slt_or'), ['switch', 'false', true]);
  for (const wrap of h.root.querySelectorAll('.hs-delegation')) assert.equal(wrap.getAttribute('data-ws-dom-exclude'), '1');
  assert.equal(h.root.querySelectorAll('.hs-delegation').length, 3);
  delegate(h, 's-int').fire('click', ev(true));
  delegate(h, 'slt_or').fire('click', ev(true));
  delegate(h, 's-gh').fire('click', ev(false));
  assert.equal(posted(h).length, 0);
});

test('a trusted toggle posts nonce then setting and shows only what the daemon reads back', async () => {
  for (const [id, from] of [['s-int', false], ['slt_or', false], ['s-gh', true]]) {
    let release;
    const initial = ALL_OFF();
    initial[id] = { delegable: from };
    const d = delegationDaemon(initial, {
      'POST /delegation-nonce': () => new Promise((resolve) => { release = resolve; }),
      'POST /delegation': (body) => { d.delegation[body.slot_id] = { delegable: body.delegable }; return { data: { ok: true } }; },
    });
    const h = d.h;
    await openPanel(h);
    const node = delegate(h, id);
    node.focus();
    click(node);
    assert.equal(node.getAttribute('aria-checked'), String(from), 'no optimistic state');
    assert.ok(switches(h).every((b) => b.disabled), 'one write at a time');
    for (const b of switches(h)) b.fire('click', ev(true));
    // A redraw while the write is in flight keeps every switch locked.
    click(h.q('[data-hs-filter="all"]'));
    assert.ok(switches(h).every((b) => b.disabled));
    delegate(h, id).focus();
    assert.equal(h.count('POST', '/delegation-nonce'), 1);
    await waitUntil('nonce requested', () => !!release);
    release({ data: { nonce: 'n-' + id } });
    await waitUntil('readback drawn', () => !!delegate(h, id) && delegate(h, id).getAttribute('aria-checked') === String(!from));
    assert.deepEqual(posted(h), [
      { method: 'POST', path: '/delegation-nonce', body: { slot_id: id } },
      { method: 'POST', path: '/delegation', body: { slot_id: id, delegable: !from, nonce: 'n-' + id } },
    ]);
    assert.equal(h.count('GET', '/slots'), 2);
    assert.equal(delegate(h, id).disabled, false);
    assert.equal(h.doc.activeElement, delegate(h, id), 'focus follows the redrawn switch');
    assert.equal(status(h).hidden, true);
    assert.equal(h.opened.length, 0, 'no secret re-entry');
  }
});

test('a failed or unconfirmed toggle alerts and reads the setting back', async () => {
  const cases = [
    { nonce: { status: 403, data: { error: 'forbidden' } } },
    { nonce: { data: {} } },
    { nonce: 'network' },
    { nonce: { data: { nonce: 'n' } }, write: { status: 409, data: { error: 'stale' } } },
    // The write landed but its response was lost.
    { nonce: { data: { nonce: 'n' } }, write: 'network', applied: true },
  ];
  for (const c of cases) {
    const d = delegationDaemon(ALL_OFF(), {
      'POST /delegation-nonce': c.nonce,
      'POST /delegation': () => { if (c.applied) d.delegation['s-int'] = { delegable: true }; return c.write; },
    });
    const h = d.h;
    await openPanel(h);
    click(delegate(h, 's-int'));
    await waitUntil('failure shown after readback', () => h.count('GET', '/slots') === 2 && status(h).getAttribute('role') === 'alert');
    assert.equal(status(h).hidden, false);
    assert.equal(status(h).textContent, EN['js.http_auth.delegation.failed']);
    assert.equal(delegate(h, 's-int').getAttribute('aria-checked'), String(!!c.applied));
    assert.equal(delegate(h, 's-int').disabled, false);
    assert.equal(h.count('POST', '/delegation'), c.write ? 1 : 0, 'no write without a nonce');
  }
});

test('a failed readback removes the switches rather than showing an old setting', async () => {
  const h = harness({
    'GET /slots': [{ data: { slots: slots(), delegation: ALL_OFF() } }, 'network'],
    'POST /delegation-nonce': { data: { nonce: 'n' } },
    'POST /delegation': { data: { ok: true } },
  });
  await openPanel(h);
  click(delegate(h, 's-int'));
  await waitUntil('readback failure', () => status(h).getAttribute('role') === 'alert');
  assert.equal(switches(h).length, 0);
  assert.equal(rows(h).length, 3);
});

test('retained switches are inert after a redraw or teardown, and reopening recovers', async () => {
  let release;
  const d = delegationDaemon(ALL_OFF(), {
    'POST /delegation-nonce': () => new Promise((resolve) => { release = resolve; }),
    'POST /delegation': { data: { ok: true } },
  });
  const h = d.h;
  await openPanel(h);
  const redrawn = delegate(h, 's-int');
  await h.panel.refresh();
  assert.notEqual(delegate(h, 's-int'), redrawn);
  redrawn.fire('click', ev(true));
  assert.equal(posted(h).length, 0);
  const closed = delegate(h, 's-int');
  h.panel.teardown();
  closed.fire('click', ev(true));
  assert.equal(posted(h).length, 0);

  await openPanel(h);
  click(delegate(h, 's-int'));
  await waitUntil('nonce requested', () => !!release);
  h.panel.teardown();
  const reads = h.count('GET', '/slots');
  release({ data: { nonce: 'n' } });
  await waitUntil('write sent', () => h.count('POST', '/delegation') === 1);
  assert.equal(h.count('GET', '/slots'), reads, 'a closed panel does not read back');
  // Opening reads again; the finished write must not leave the switches locked.
  await openPanel(h);
  await waitUntil('usable switches', () => !delegate(h, 's-int').disabled);
  assert.equal(status(h).hidden, true);
});

test('switches and failures render from every active locale table', async () => {
  const dir = path.join(__dirname, '../../wsi18n/tables');
  const files = fs.readdirSync(dir).filter((f) => f.endsWith('.json'));
  assert.equal(files.length, 11);
  for (const file of files) {
    const table = JSON.parse(fs.readFileSync(path.join(dir, file), 'utf8'));
    const d = delegationDaemon({ 's-gh': { delegable: false }, 's-int': { delegable: false, unavailable: true } },
      { 'POST /delegation-nonce': { status: 500, data: {} } }, { table });
    const h = d.h;
    await openPanel(h);
    assert.ok(delegate(h, 's-gh').textContent === table['js.http_auth.delegation.label'], file);
    click(delegate(h, 's-gh'));
    await waitUntil(file + ' failure shown', () => status(h).textContent === table['js.http_auth.delegation.failed']);
    const text = all(h.root).map((n) => n.textContent + ' ' + Object.values(n.attrs).join(' ')).join('\n');
    assert.ok(text.includes(table['js.http_auth.delegation.unavailable']), file);
    assert.doesNotMatch(text, /\{[0-9]+\}|undefined|js\.http_auth/, file);
  }
});

// --- shared OpenRouter registration card -----------------------------------

const OR = (name, table = EN) => table['js.http_auth.store.openrouter.' + name];
const errorText = (code, table = EN) => table[Modal.errorKey(code)].replace('{0}', code);
const failedText = (code) => OR('failed').replace('{0}', errorText(code));
const linkedSlot = () => slots()[2];
const unlinked = () => slots().slice(0, 2);
const listing = (list, configured = true) => ({ data: { slots: list, linked_key_configured: configured } });
const card = (h) => h.q('[data-hs-openrouter]');
const register = (h) => h.q('[data-hs-register]');
const cardError = (h) => card(h) && card(h).querySelector('[role="alert"]');
const linkedRow = (h) => h.q('.hs-row[data-linked]');
const filter = (h, name) => click(h.q('[data-hs-filter="' + name + '"]'));
const searchFor = (h, value) => {
  const search = h.q('[data-hs-search]');
  search.value = value;
  search.fire('input', ev(true));
};
const releaseListeners = (h) => [h.win.count('pointerup'), h.win.count('keyup')];
// Fetch mocks are promise-only, so one macrotask turn drains every continuation
// of an already-resolved response before a negative assertion.
const flush = () => new Promise((resolve) => setImmediate(resolve));

function gate() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

// The fake controller follows hold-confirm.js: canStart gates the press,
// onStart follows it, and on a full hold onConfirm runs first in the window
// capture phase of the very release that the card's own capture listener sees.
function press(h, type = 'pointerdown') {
  const hold = h.lastHold();
  assert.equal(hold.node, register(h), 'the live register button owns the latest controller');
  assert.equal(hold.destroyed, false);
  hold.node.fire(type, ev(true));
  assert.equal(hold.opts.canStart(hold.node), true);
  hold.opts.onStart(hold.node);
  return hold;
}

function release(h, type = 'pointerup', trusted = true) {
  h.win.listeners.filter((l) => l.type === type).forEach((l) => l.fn(ev(trusted)));
}

function holdThrough(h, down = 'pointerdown', up = 'pointerup') {
  const hold = press(h, down);
  hold.opts.onConfirm(hold.node, true);
  release(h, up);
  return hold;
}

// Routes for an unlinked, configured store; `reads` answer GET /slots in order
// and the last one repeats.
function cardHarness(reads, routes, extra) {
  const queue = reads || [listing(unlinked())];
  const h = harness(Object.assign({
    'GET /slots': () => queue.length > 1 ? queue.shift() : queue[0],
    'POST /registrations': { data: { nonce: 'link-1' } },
    'POST /save': { data: { slot: linkedSlot() } },
  }, routes), extra);
  h.changes = [];
  h.win.addEventListener('ws:http-auth-changed', (e) => h.changes.push(e.detail));
  return h;
}

const readbackDone = (h, reads) => waitUntil('readback drawn', () =>
  h.count('GET', '/slots') === reads && !!register(h) && !register(h).disabled);

test('a configured key renders one dashed card with a 1s hold, including in an empty list', async () => {
  for (const list of [[], unlinked()]) {
    const h = cardHarness([listing(list)]);
    await h.panel.open();
    assert.equal(h.root.querySelectorAll('[data-hs-openrouter]').length, 1);
    assert.equal(card(h).className.split(' ').includes('hs-row'), false);
    assert.equal(card(h).tabIndex, -1);
    assert.equal(card(h).getAttribute('data-ws-dom-exclude'), '1');
    assert.ok(card(h).textContent.includes(OR('title')));
    assert.ok(card(h).textContent.includes(OR('description')));
    assert.ok(card(h).textContent.includes(OR('hold')));
    assert.equal(rows(h).length, list.length);
    assert.equal(!!h.q('.hs-empty'), list.length === 0);
    assert.equal(register(h).textContent, OR('register'));
    assert.equal(register(h).disabled, false);
    assert.equal(register(h).getAttribute('data-ws-dom-exclude'), '1');
    assert.equal(h.lastHold().node, register(h));
    assert.equal(h.lastHold().opts.duration, 1000);
    assert.equal(h.lastHold().opts.mode, 'bar');
    assert.equal(card(h).querySelector('[data-hs-account]'), null);
    assert.equal(cardError(h), null);
    assert.deepEqual(releaseListeners(h), [0, 0]);
  }
});

test('the card waits for a successful load and never joins an already linked list', async () => {
  const pending = gate();
  const h = cardHarness([pending.promise]);
  const opened = h.panel.open();
  assert.equal(card(h), null, 'no card while loading');
  pending.resolve(listing([]));
  await opened;
  assert.ok(card(h));

  for (const status of [401, 403, 404]) {
    const denied = cardHarness([{ status, data: { error: 'forbidden' } }]);
    await denied.panel.open();
    assert.equal(card(denied), null, String(status));
  }
  for (const configured of [true, false]) {
    const done = cardHarness([listing(slots(), configured)]);
    await done.panel.open();
    assert.equal(card(done), null);
    assert.ok(linkedRow(done));
  }
});

test('search can hide the card but the segment filters never do', async () => {
  const h = cardHarness();
  await h.panel.open();
  for (const name of ['shared', 'explicit', 'oauth', 'all']) {
    filter(h, name);
    assert.ok(card(h), name);
  }
  for (const query of ['openrouter', 'OpenRouter', OR('title')]) {
    searchFor(h, query);
    assert.ok(card(h), query);
    assert.deepEqual(rows(h), []);
    assert.equal(h.q('.hs-empty'), null, 'a visible card is a match');
  }
  searchFor(h, 'nothing-matches');
  assert.equal(card(h), null);
  assert.equal(h.q('.hs-empty').textContent, EN['js.http_auth.store.no_match']);
  assert.equal(h.lastHold().destroyed, true);
});

test('an unconfigured key shows guidance and a trusted-only Account jump, with no hold', async () => {
  for (const list of [[], unlinked()]) {
    const h = cardHarness([listing(list, false)]);
    await h.panel.open();
    assert.ok(card(h).textContent.includes(OR('hint')));
    assert.equal(register(h), null);
    assert.equal(h.holds.length, 0);
    const jump = card(h).querySelector('[data-hs-account]');
    assert.equal(jump.textContent, OR('account'));
    click(jump, false);
    assert.deepEqual(h.sections, []);
    click(jump);
    assert.deepEqual(h.sections, [['account', 'openrouter']]);

    filter(h, 'all');
    jump.fire('click', ev(true));
    const retained = card(h).querySelector('[data-hs-account]');
    h.panel.teardown();
    retained.fire('click', ev(true));
    assert.equal(h.sections.length, 1, 'redrawn and closed buttons are inert');
    assert.deepEqual(posted(h), []);
  }
  const stuck = cardHarness([listing([], false)], {}, { selectSection: undefined });
  await stuck.panel.open();
  assert.equal(card(stuck).querySelector('[data-hs-account]').disabled, true);
});

test('a missing hold controller disables registration and says why', async () => {
  for (const hold of [undefined, {}]) {
    const h = cardHarness(undefined, {}, { hold });
    await h.panel.open();
    assert.equal(register(h).disabled, true);
    assert.ok(card(h).textContent.includes(EN['js.http_auth.store.unavailable']));
    register(h).fire('pointerdown', ev(true));
    register(h).fire('click', ev(true));
    assert.deepEqual(releaseListeners(h), [0, 0]);
    assert.deepEqual(posted(h), []);
  }
});

test('a completed pointer or key hold posts the exact payload once and swaps the card for the linked row', async () => {
  for (const [down, up] of [['pointerdown', 'pointerup'], ['keydown', 'keyup']]) {
    const h = cardHarness([listing(unlinked()), listing(slots())]);
    await h.panel.open();
    const hold = press(h, down);
    hold.opts.onConfirm(hold.node, true);
    assert.deepEqual(posted(h), [], 'reaching 1s does not save before the release');
    release(h, up);
    assert.equal(register(h).disabled, true);
    assert.equal(register(h).textContent, OR('busy'));
    assert.deepEqual(releaseListeners(h), [0, 0]);
    await waitUntil(down + ' linked row', () => !!linkedRow(h));
    await flush();
    assert.deepEqual(posted(h), [
      { method: 'POST', path: '/registrations', body: {} },
      { method: 'POST', path: '/save', body: {
        nonce: 'link-1', linked_provider: 'openrouter',
        profile: { slot: 'openrouter', alias: 'openrouter', visibility: 'explicit-grant', auth_method: 'bearer', target_url: 'https://openrouter.ai/' },
      } },
    ]);
    assert.equal(card(h), null);
    assert.equal(h.count('GET', '/slots'), 2);
    assert.equal(h.changes.length, 1);
    assert.equal(h.changes[0].action, 'saved');
    assert.equal(h.changes[0].slot.id, 'slt_or');
    assert.equal(h.changes[0].slot.linked_provider, 'openrouter');
    assert.ok(linkedRow(h).className.includes('is-new'));
    assert.equal(hold.destroyed, true);
  }
});

test('a registered link is not hidden by the active filter or search', async () => {
  const h = cardHarness([listing(unlinked()), listing(slots())]);
  await h.panel.open();
  filter(h, 'oauth');
  holdThrough(h);
  await waitUntil('linked row revealed', () => !!linkedRow(h));
  assert.equal(h.q('[data-hs-filter="all"]').getAttribute('aria-checked'), 'true');
  assert.equal(h.q('[data-hs-search]').value, '');
});

test('cancelled and synthetic gestures never register and leave no release listeners', async () => {
  const h = cardHarness();
  await h.panel.open();
  const idle = () => {
    release(h, 'pointerup');
    release(h, 'keyup');
    assert.deepEqual(releaseListeners(h), [0, 0]);
    assert.deepEqual(posted(h), []);
  };

  // Early release, leave, Escape, blur, and hidden all arrive as onCancel.
  for (const reason of ['early-release', 'leave', 'escape', 'blur', 'hidden']) {
    const hold = press(h);
    assert.deepEqual(releaseListeners(h), [1, 1]);
    hold.opts.onCancel(hold.node, reason);
    assert.deepEqual(releaseListeners(h), [0, 0], reason);
    hold.opts.onConfirm(hold.node, true);
    idle();
  }

  const hold = h.lastHold();
  const node = hold.node;
  for (const type of ['pointerdown', 'keydown']) {
    node.fire(type, ev(false));
    assert.equal(hold.opts.canStart(node), false, type);
    hold.opts.onStart(node);
    hold.opts.onConfirm(node, true);
    idle();
  }
  // A synthetic event on the button revokes a hold that started for real.
  for (const type of ['pointerdown', 'keydown', 'pointerup', 'keyup', 'click']) {
    press(h);
    node.fire(type, ev(false));
    assert.equal(hold.opts.canStart(node), false, type);
    hold.opts.onConfirm(node, true);
    idle();
  }
  // A synthetic release sent to window consumes the confirmation.
  for (const [down, up] of [['pointerdown', 'pointerup'], ['keydown', 'keyup']]) {
    press(h, down);
    hold.opts.onConfirm(node, true);
    release(h, up, false);
    assert.deepEqual(releaseListeners(h), [0, 0]);
    idle();
  }
  // An immediate (not held) confirm, a confirm with no start, and a bare click.
  press(h);
  hold.opts.onConfirm(node, false);
  idle();
  node.fire('pointerdown', ev(true));
  hold.opts.onConfirm(node, true);
  idle();
  node.fire('click', ev(true));
  idle();

  holdThrough(h);
  assert.equal(h.count('POST', '/registrations'), 1, 'a real hold still works afterwards');
  await waitUntil('registration saved', () => h.count('POST', '/save') === 1);
});

test('a redraw or teardown retires the old button, controller, and release listeners', async () => {
  const h = cardHarness();
  await h.panel.open();
  for (const retire of [() => filter(h, 'all'), () => h.panel.refresh(), () => h.panel.teardown()]) {
    const old = press(h);
    old.opts.onConfirm(old.node, true);
    await retire();
    assert.equal(old.destroyed, true);
    assert.deepEqual(releaseListeners(h), [0, 0]);
    assert.equal(old.opts.canStart(old.node), false);
    old.node.fire('pointerdown', ev(true));
    old.opts.onStart(old.node);
    old.opts.onConfirm(old.node, true);
    release(h);
    assert.deepEqual(releaseListeners(h), [0, 0]);
    assert.deepEqual(posted(h), []);
  }
  await h.panel.open();
  assert.equal(h.holds.filter((r) => !r.destroyed).length, 1);
  assert.equal(register(h).disabled, false);
});

test('registration stays locked through redraws until the latest readback, so it cannot duplicate', async () => {
  const nonce = gate();
  const readback = gate();
  const h = cardHarness([listing(unlinked()), listing(unlinked()), readback.promise], { 'POST /registrations': () => nonce.promise });
  await h.panel.open();
  const hold = holdThrough(h);
  const attached = h.holds.length;
  const locked = () => {
    assert.equal(register(h).disabled, true);
    assert.equal(register(h).textContent, OR('busy'));
    assert.equal(h.holds.length, attached, 'a locked button gets no controller');
    assert.equal(hold.opts.canStart(hold.node), false);
    hold.node.fire('pointerdown', ev(true));
    hold.opts.onStart(hold.node);
    hold.opts.onConfirm(hold.node, true);
    release(h);
    assert.deepEqual(releaseListeners(h), [0, 0]);
    assert.equal(h.count('POST', '/registrations'), 1);
  };
  locked();
  filter(h, 'all');
  locked();
  h.win.emit('ws:http-auth-changed', { action: 'saved', slot: { id: 's-gh' } });
  await waitUntil('unrelated reload', () => h.count('GET', '/slots') === 2);
  await flush();
  locked();
  nonce.resolve({ data: { nonce: 'link-1' } });
  await waitUntil('readback requested', () => h.count('GET', '/slots') === 3);
  filter(h, 'all');
  locked();
  readback.resolve(listing(slots()));
  await waitUntil('linked row', () => !!linkedRow(h));
  assert.equal(card(h), null);
  assert.equal(h.count('POST', '/save'), 1);
});

test('a name collision reads back once and keeps the inline error until the next hold starts', async () => {
  const h = cardHarness(undefined, { 'POST /save': { status: 409, data: { error: 'conflict' } } });
  await h.panel.open();
  holdThrough(h);
  await readbackDone(h, 2);
  await flush();
  assert.equal(h.count('GET', '/slots'), 2);
  assert.equal(cardError(h).textContent, OR('conflict'));
  assert.equal(register(h).textContent, OR('register'));
  assert.deepEqual(h.changes, []);
  filter(h, 'explicit');
  await h.panel.refresh();
  assert.equal(cardError(h).textContent, OR('conflict'), 'redraws keep the error');
  register(h).fire('pointerdown', ev(false));
  h.lastHold().opts.onStart(register(h));
  assert.ok(cardError(h), 'a synthetic press does not clear it');
  const hold = press(h);
  assert.equal(cardError(h), null);
  hold.opts.onCancel(hold.node, 'early-release');
  filter(h, 'all');
  assert.equal(cardError(h), null);
  assert.equal(h.count('POST', '/save'), 1);
});

test('each failed request reports inline, reads back once, and allows a retry', async () => {
  const cases = [
    { registrations: { status: 403, data: { error: 'forbidden' } }, code: 'forbidden' },
    { registrations: 'network', code: 'network' },
    { registrations: { data: {} }, code: 'invalid_nonce' },
    { save: { status: 500, data: { error: 'save_failed' } }, code: 'save_failed' },
    { save: 'network', code: 'network' },
    { save: { data: { slot: slots()[1] } }, code: 'unknown' },
  ];
  for (const c of cases) {
    const routes = {};
    if (c.registrations) routes['POST /registrations'] = c.registrations;
    if (c.save) routes['POST /save'] = c.save;
    const h = cardHarness(undefined, routes);
    await h.panel.open();
    holdThrough(h);
    await readbackDone(h, 2);
    assert.equal(cardError(h).textContent, failedText(c.code), c.code);
    assert.equal(h.count('POST', '/save'), c.save ? 1 : 0, 'no save without a nonce');
    assert.deepEqual(h.changes, [], 'failures announce nothing');
    holdThrough(h);
    assert.equal(h.count('POST', '/registrations'), 2);
    await readbackDone(h, 3);
  }
});

test('a vanished Account key turns the card guided and keeps the error', async () => {
  const h = cardHarness([listing(unlinked()), listing(unlinked(), false)],
    { 'POST /save': { status: 409, data: { error: 'linked_key_missing' } } });
  await h.panel.open();
  holdThrough(h);
  await waitUntil('guided card', () => !register(h) && !!card(h).querySelector('[data-hs-account]'));
  assert.ok(card(h).textContent.includes(OR('hint')));
  assert.equal(cardError(h).textContent, failedText('linked_key_missing'));
});

test('a saved link whose response was lost appears from the readback instead of a second offer', async () => {
  const h = cardHarness([listing(unlinked()), listing(slots())], { 'POST /save': 'network' });
  await h.panel.open();
  holdThrough(h);
  await waitUntil('linked row', () => !!linkedRow(h));
  await flush();
  assert.equal(card(h), null);
  assert.equal(h.root.querySelectorAll('[role="alert"]').filter((n) => !n.hidden).length, 0);
  assert.equal(h.count('GET', '/slots'), 2);
  assert.equal(h.count('POST', '/save'), 1);
});

test('a failed readback keeps a failure retryable but never re-offers a successful save', async () => {
  const failed = cardHarness([listing(unlinked()), 'network'], { 'POST /save': { status: 409, data: { error: 'conflict' } } });
  await failed.panel.open();
  holdThrough(failed);
  await readbackDone(failed, 2);
  assert.equal(cardError(failed).textContent, OR('conflict'));

  const saved = cardHarness([listing(unlinked()), 'network']);
  await saved.panel.open();
  holdThrough(saved);
  await waitUntil('load failure', () => saved.count('GET', '/slots') === 2 && saved.q('.hs-status').getAttribute('role') === 'alert');
  assert.equal(card(saved), null);
  assert.deepEqual(rows(saved), []);
  assert.equal(saved.changes.length, 1);
});

test('closing the section during registration drops its error and skips the readback', async () => {
  for (const outcome of [{ data: { slot: linkedSlot() } }, { status: 409, data: { error: 'conflict' } }]) {
    const save = gate();
    const h = cardHarness(undefined, { 'POST /save': () => save.promise });
    await h.panel.open();
    holdThrough(h);
    await waitUntil('save sent', () => h.count('POST', '/save') === 1);
    h.panel.teardown();
    save.resolve(outcome);
    await flush();
    assert.equal(h.count('GET', '/slots'), 1);
    assert.equal(h.changes.length, outcome.data.slot ? 1 : 0, 'other views still hear of a save');
    await h.panel.open();
    assert.equal(cardError(h), null);
    assert.equal(register(h).disabled, false);
  }

  // Failing after the section reopened reads back without showing a stale error.
  const save = gate();
  const h = cardHarness(undefined, { 'POST /save': () => save.promise });
  await h.panel.open();
  holdThrough(h);
  await waitUntil('save sent', () => h.count('POST', '/save') === 1);
  h.panel.teardown();
  await h.panel.open();
  assert.equal(register(h).disabled, true, 'the earlier write is still in flight');
  save.resolve({ status: 409, data: { error: 'conflict' } });
  await readbackDone(h, 3);
  assert.equal(cardError(h), null);
});

test('closing the section clears a shown registration error', async () => {
  const h = cardHarness(undefined, { 'POST /save': { status: 409, data: { error: 'conflict' } } });
  await h.panel.open();
  holdThrough(h);
  await readbackDone(h, 2);
  h.panel.teardown();
  await h.panel.open();
  assert.equal(cardError(h), null);
});

test('focus("openrouter") is queued until the load renders and applies once', async () => {
  for (const [list, find] of [[unlinked(), card], [slots(), linkedRow]]) {
    const pending = gate();
    const h = cardHarness([pending.promise, listing(list)]);
    const opened = h.panel.open();
    h.panel.focus('openrouter');
    assert.equal(h.doc.activeElement, null);
    pending.resolve(listing(list));
    await opened;
    assert.equal(h.doc.activeElement, find(h));
    assert.equal(find(h).tabIndex, -1);
    assert.equal(find(h).scrollCount, 1);
    h.doc.activeElement = null;
    await h.panel.refresh();
    assert.equal(h.doc.activeElement, null, 'a later load does not steal focus');
    assert.equal(find(h).scrollCount, undefined);
    h.panel.focus('openrouter');
    assert.equal(h.doc.activeElement, find(h), 'a loaded panel focuses at once');
  }
});

test('focus resets a search or filter only when it hides the target', async () => {
  const unlinkedPanel = cardHarness();
  await unlinkedPanel.panel.open();
  filter(unlinkedPanel, 'oauth');
  unlinkedPanel.panel.focus('openrouter');
  assert.equal(unlinkedPanel.q('[data-hs-filter="oauth"]').getAttribute('aria-checked'), 'true');
  assert.equal(unlinkedPanel.doc.activeElement, card(unlinkedPanel));
  searchFor(unlinkedPanel, 'nothing-matches');
  unlinkedPanel.panel.focus('openrouter');
  assert.equal(unlinkedPanel.q('[data-hs-search]').value, '');
  assert.equal(unlinkedPanel.q('[data-hs-filter="all"]').getAttribute('aria-checked'), 'true');
  assert.equal(unlinkedPanel.doc.activeElement, card(unlinkedPanel));

  for (const hide of [(h) => filter(h, 'oauth'), (h) => searchFor(h, 'nothing-matches')]) {
    const h = cardHarness([listing(slots())]);
    await h.panel.open();
    hide(h);
    assert.equal(linkedRow(h), null);
    h.panel.focus('openrouter');
    assert.equal(h.q('[data-hs-search]').value, '');
    assert.equal(h.q('[data-hs-filter="all"]').getAttribute('aria-checked'), 'true');
    assert.equal(h.doc.activeElement, linkedRow(h));
  }
});

test('a pending focus survives a failed load but not leaving the section', async () => {
  const h = cardHarness(['network', listing(unlinked())]);
  const opened = h.panel.open();
  h.panel.focus('openrouter');
  await opened;
  assert.equal(h.doc.activeElement, null);
  await h.panel.refresh();
  assert.equal(h.doc.activeElement, card(h));

  const left = cardHarness(['network', listing(unlinked())]);
  const first = left.panel.open();
  left.panel.focus('openrouter');
  await first;
  left.panel.teardown();
  await left.panel.open();
  assert.equal(left.doc.activeElement, null);

  const ignored = cardHarness();
  ignored.panel.focus('openrouter');
  await ignored.panel.open();
  ignored.panel.focus('github');
  assert.equal(ignored.doc.activeElement, null, 'closed panels and other targets are ignored');
});

test('the card and its errors render from every locale table', async () => {
  const dir = path.join(__dirname, '../../wsi18n/tables');
  for (const file of fs.readdirSync(dir).filter((f) => f.endsWith('.json'))) {
    const table = JSON.parse(fs.readFileSync(path.join(dir, file), 'utf8'));
    const h = cardHarness(undefined, { 'POST /save': { status: 409, data: { error: 'conflict' } } }, { table });
    await h.panel.open();
    assert.equal(register(h).textContent, OR('register', table), file);
    if (file === 'ko.json') assert.equal(register(h).textContent, '계정의 공용 OpenRouter 키 등록하기');
    holdThrough(h);
    await readbackDone(h, 2);
    assert.equal(cardError(h).textContent, OR('conflict', table), file);
    assert.doesNotMatch(card(h).textContent, /\{[0-9]+\}|undefined|js\.http_auth/, file);
  }
});
