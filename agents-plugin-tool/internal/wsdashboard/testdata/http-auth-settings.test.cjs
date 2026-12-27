// Run locally: cd agents-plugin-tool/internal/wsdashboard && node --test testdata/http-auth-settings.test.cjs
//
// Behavior tests for Settings -> HTTP Auth Store
// (assets/dashboard-settings-http-auth.js with the classic model
// frontend/src/http-auth-requests-model.ts): filter counts and search, the
// read-only linked OpenRouter row, trusted-only modal opens, the inline
// 1.5s hold-confirm delete strip (trusted gesture, DOM exclusion, single-use
// nonce then delete), failure reporting, and refresh on ws:http-auth-changed.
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
    { id: 'provider:openrouter', slot: 'default', target_url: 'https://openrouter.ai/api', visibility: 'default-shared', auth_method: 'bearer', provider_ref: 'openrouter' },
  ];
}

function harness(routes, extra) {
  const doc = makeDoc();
  const win = makeWin();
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
    const r = typeof handler === 'function' ? handler(body) : Array.isArray(handler) ? handler.shift() : handler;
    if (r === 'network') throw new Error('offline');
    const status = r.status || 200;
    return { ok: status < 300, status, json: async () => r.data };
  };
  const { tr } = makeTr(EN);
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
    hold: { attach: (node, opts) => { holds.push({ node, opts }); return { detach() {} }; } },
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
  assert.deepEqual(['all', 'shared', 'explicit', 'oauth'].map(n), ['3', '2', '1', '1']);
  assert.equal(h.q('[data-hs-filter="all"]').getAttribute('aria-checked'), 'true');

  click(h.q('[data-hs-filter="explicit"]'), false);
  assert.deepEqual(rows(h), ['s-int']);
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

test('linked OpenRouter row is read-only and links to Account', async () => {
  const h = harness({ 'GET /slots': { data: { slots: slots() } } });
  h.panel.open();
  await waitUntil('slots rendered', () => rows(h).length === 3);
  const row = h.q('[data-slot-id="provider:openrouter"]');
  assert.ok(row.hasAttribute('data-linked'));
  for (const k of ['edit', 'rotate', 'delete']) assert.equal(h.key(k + ':provider:openrouter').disabled, true, k + ' disabled');
  assert.match(row.textContent, /Linked · no copy/);
  const link = row.querySelector('[data-hs-account]');
  assert.ok(link);
  link.fire('click', ev(true));
  assert.deepEqual(h.sections, [['account', 'pi']]);
  assert.equal(h.opened.length, 0);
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
  assert.deepEqual(rows(h), ['s-gh', 's-int', 'provider:openrouter']);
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
