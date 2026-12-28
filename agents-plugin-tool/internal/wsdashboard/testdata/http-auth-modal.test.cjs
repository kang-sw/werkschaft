// Run locally: cd agents-plugin-tool/internal/wsdashboard && node --test testdata/http-auth-modal.test.cjs
//
// Behavior tests for the shared HTTP auth registration modal
// (frontend/src/http-auth-modal.ts): trusted-event gating, DOM-exclusion of
// sensitive controls, single-use nonces with identical-tuple re-mints, stale
// re-review, confused-deputy mutation consent, reject/later handling,
// grant_error, secret wiping, and the forge and generic OAuth2 sign-in paths.
// Each test builds its own fake DOM, fetch router, and captured timer queue.
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const M = require('../../../frontend/src/http-auth-modal.ts');

const EN = JSON.parse(fs.readFileSync(path.join(__dirname, '../../wsi18n/tables/en.json'), 'utf8'));

// ------------------------------------------------------------ fake DOM

class FakeNode {
  constructor(doc, tag, text) {
    this.ownerDocument = doc;
    this.tagName = tag ? tag.toUpperCase() : '#text';
    this.nodeType = tag ? 1 : 3;
    this.children = [];
    this.parentNode = null;
    this.attrs = Object.create(null);
    this.listeners = Object.create(null);
    this._text = text || '';
    this.className = '';
    this.value = '';
    this.checked = false;
    this.disabled = false;
    this.hidden = false;
    this.type = '';
    this.readOnly = false;
    this.tabIndex = 0;
    const self = this;
    this.classList = {
      toggle(c, force) {
        const set = new Set(self.className.split(/\s+/).filter(Boolean));
        const on = force === undefined ? !set.has(c) : !!force;
        if (on) set.add(c); else set.delete(c);
        self.className = Array.from(set).join(' ');
        return on;
      },
      contains(c) { return self.className.split(/\s+/).includes(c); },
    };
  }
  get firstChild() { return this.children[0] || null; }
  get lastChild() { return this.children[this.children.length - 1] || null; }
  appendChild(c) {
    if (c.parentNode) c.parentNode.removeChild(c);
    c.parentNode = this;
    this.children.push(c);
    return c;
  }
  removeChild(c) {
    const i = this.children.indexOf(c);
    if (i >= 0) this.children.splice(i, 1);
    c.parentNode = null;
    return c;
  }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  hasAttribute(k) { return k in this.attrs; }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(type, fn) { (this.listeners[type] = this.listeners[type] || []).push(fn); }
  fire(type, ev) { for (const fn of (this.listeners[type] || []).slice()) fn(ev); }
  focus() { this.ownerDocument.activeElement = this; }
  get textContent() { return this.nodeType === 3 ? this._text : this.children.map((c) => c.textContent).join(''); }
  set textContent(v) {
    for (const c of this.children) c.parentNode = null;
    this.children = [];
    if (this.nodeType === 3) this._text = String(v);
    else if (v !== '' && v !== null && v !== undefined) this.appendChild(new FakeNode(this.ownerDocument, '', String(v)));
  }
}

function makeDoc() {
  const doc = { activeElement: null, defaultView: { WsInfoTip: require('../../../frontend/src/lib/info-tooltip.ts').infoTip } };
  doc.createElement = (tag) => new FakeNode(doc, tag);
  doc.createTextNode = (text) => new FakeNode(doc, '', text);
  doc.body = new FakeNode(doc, 'body');
  return doc;
}

function walk(node, out) {
  out.push(node);
  for (const c of node.children) walk(c, out);
  return out;
}
const all = (root) => walk(root, []);
const byHa = (root, ha) => all(root).find((n) => n.getAttribute && n.getAttribute('data-ha') === ha) || null;
const secretEl = (root, kind) => all(root).find((n) => n.getAttribute && n.getAttribute('data-ha-secret') === kind) || null;
const ev = (trusted, extra) => Object.assign({ isTrusted: trusted, preventDefault() {} }, extra || {});

function click(node, trusted = true) {
  assert.ok(node, 'click target exists');
  assert.equal(node.disabled, false, 'click target is enabled: ' + node.getAttribute('data-ha'));
  node.fire('click', ev(trusted));
}
function type(node, value, trusted = true) {
  assert.ok(node, 'input target exists');
  node.value = value;
  node.fire('input', ev(trusted));
}
function toggle(node, trusted = true) {
  assert.ok(node, 'checkbox exists');
  node.checked = !node.checked;
  node.fire('change', ev(trusted));
}

// ------------------------------------------------------------ harness

function harness(routes, extra) {
  routes = { 'GET /oauth/config': { data: {} }, ...routes };
  const doc = makeDoc();
  const calls = [];
  const events = [];
  const opened = [];
  const timers = [];
  const usedKeys = new Set();
  let nextTimer = 1;
  const fetch = async (url, init) => {
    const method = (init && init.method) || 'GET';
    const p = url.replace(/^\/api\/http-auth/, '');
    const body = init && init.body ? JSON.parse(init.body) : undefined;
    calls.push({ method, path: p, body });
    const handler = routes[method + ' ' + p];
    assert.ok(handler, 'unexpected request ' + method + ' ' + p);
    const r = await (typeof handler === 'function' ? handler(body, calls) : Array.isArray(handler) ? handler.shift() : handler);
    const status = r.status || 200;
    return { ok: status < 300, status, json: async () => r.data };
  };
  class CustomEvent {
    constructor(name, init) { this.type = name; this.detail = init && init.detail; }
  }
  const env = {
    doc,
    win: { CustomEvent, dispatchEvent: (e) => { events.push(e); return true; } },
    fetch,
    t: (key, ...args) => {
      usedKeys.add(key);
      return args.length ? key + '|' + args.join('|') : key;
    },
    now: () => Date.parse('2026-12-26T00:00:00Z'),
    setTimeout: (fn, ms) => { const id = nextTimer++; timers.push({ id, fn, ms }); return id; },
    clearTimeout: (id) => { const i = timers.findIndex((t) => t.id === id); if (i >= 0) timers.splice(i, 1); },
    open: (url, target, features) => { opened.push({ url, target, features }); },
    clipboard: null,
  };
  Object.assign(env, extra || {});
  const ctrl = M.createHTTPAuthModal(env);
  const root = () => doc.body.children[0] || null;
  const flushTimers = (pred) => {
    for (const t of timers.slice()) {
      if (pred && !pred(t)) continue;
      const i = timers.indexOf(t);
      if (i >= 0) timers.splice(i, 1);
      t.fn();
    }
  };
  const count = (method, p) => calls.filter((c) => c.method === method && c.path === p).length;
  return { doc, ctrl, calls, events, opened, timers, usedKeys, root, flushTimers, count };
}

const LEAD_REQUEST = {
  id: 'req-1',
  requester: 'lead-a',
  status: 'pending',
  recipe: { target_url: 'https://api.example.com/v1', slot: 'example', auth_method: 'bearer', visibility: 'explicit-grant', reason: 'need api access' },
};

function regOnce(nonces, payload) {
  let i = 0;
  return () => ({ data: Object.assign({ nonce: nonces[Math.min(i++, nonces.length - 1)] }, typeof payload === 'function' ? payload(i) : payload) });
}

function assertKnownKeys(h) {
  for (const k of h.usedKeys) assert.ok(k in EN, 'en.json missing ' + k);
}

// ------------------------------------------------------------ pure model

test('classifyTarget and forgeTarget mirror the daemon rules', () => {
  assert.equal(M.classifyTarget('https://api.example.com/v1').code, 'https');
  assert.equal(M.classifyTarget('http://10.0.0.5:8080/').code, 'http_private');
  assert.equal(M.classifyTarget('http://example.com/').code, 'http_public');
  assert.equal(M.classifyTarget('http://example.com/').ok, false);
  assert.equal(M.classifyTarget('https://u:p@example.com/').code, 'invalid');
  assert.equal(M.classifyTarget('https://example.com/?q=1').code, 'invalid');
  assert.equal(M.classifyTarget('').code, 'empty');
  assert.deepEqual(M.forgeTarget('github', 'github.com'), { target_url: 'https://api.github.com/', api_host: 'api.github.com' });
  assert.deepEqual(M.forgeTarget('github', 'ghe.corp.example'), { target_url: 'https://ghe.corp.example/api/v3', api_host: 'ghe.corp.example' });
  assert.deepEqual(M.forgeTarget('gitlab', 'gitlab.com'), { target_url: 'https://gitlab.com/api/v4', api_host: 'gitlab.com' });
  assert.equal(M.forgeTarget('gitlab', 'evil..host'), null);
  assert.equal(M.forgeTarget('gitlab', 'https://gitlab.com'), null);
  assert.equal(M.safeAuthorizePath('//evil.example/x'), '');
  assert.equal(M.safeAuthorizePath('/api/http-auth/oauth/pkce/authorize/f'), '/api/http-auth/oauth/pkce/authorize/f');
  assert.equal(M.errorKey('no_such_code'), 'js.http_auth.modal.err.unknown');
});

// ------------------------------------------------------------ lead requests

test('lead-new: locked target, trusted-only input and save, unchecked grant, secret wiped', async () => {
  const h = harness({
    'POST /registrations': regOnce(['n1'], { request: LEAD_REQUEST }),
    'POST /save': { data: { slot: { slot: 'example', target_url: 'https://api.example.com/v1', auth_method: 'bearer', visibility: 'explicit-grant' }, granted: false } },
  });
  assert.equal(await h.ctrl.open({ request_id: 'req-1' }), true);
  const r = h.root();
  assert.equal(h.count('GET', '/oauth/config'), 0, 'lead requests never load interactive OAuth config');
  assert.deepEqual(h.calls[0].body, { request_id: 'req-1' });
  assert.equal(r.getAttribute('data-ws-dom-exclude'), '1');
  assert.equal(r.children[0].getAttribute('data-ws-dom-exclude'), '1');
  assert.equal(byHa(r, 'url'), null, 'lead target is not editable');
  assert.equal(byHa(r, 'link-openrouter'), null);
  assert.equal(h.count('GET', '/slots'), 0);
  assert.equal(byHa(r, 'method-forge').disabled, true, 'interactive OAuth is never offered to leads');
  const secret = secretEl(r, 'value');
  assert.equal(secret.getAttribute('data-ws-dom-exclude'), '1');
  assert.equal(secret.type, 'password');
  const grant = byHa(r, 'grant');
  assert.ok(grant, 'explicit-grant lead request offers the grant checkbox');
  assert.equal(grant.checked, false, 'grant is unchecked by default');
  assert.equal(byHa(r, 'save').disabled, true);

  // Reveal follows the owner's click only and reports its state.
  const eye = secret.parentNode.children[1];
  click(eye, false);
  assert.equal(secret.type, 'password', 'a synthetic click reveals nothing');
  click(eye);
  assert.deepEqual([secret.type, eye.getAttribute('aria-pressed')], ['text', 'true']);
  click(eye);
  assert.deepEqual([secret.type, eye.getAttribute('aria-pressed')], ['password', 'false']);

  // A script-written secret is discarded.
  type(secret, 'injected', false);
  assert.equal(secret.value, '');
  assert.equal(byHa(h.root(), 'save').disabled, true);

  type(secret, 'tok-SECRET-1');
  assert.equal(byHa(h.root(), 'save').disabled, false);
  // A synthetic grant toggle is reverted.
  toggle(byHa(h.root(), 'grant'), false);
  assert.equal(byHa(h.root(), 'grant').checked, false);

  // Re-entry for the same request keeps the review and the typed secret.
  assert.equal(await h.ctrl.open({ request_id: 'req-1' }), true);
  assert.equal(h.count('POST', '/registrations'), 1);
  assert.equal(secretEl(h.root(), 'value').value, 'tok-SECRET-1');

  // A synthetic Save click sends nothing.
  click(byHa(h.root(), 'save'), false);
  assert.equal(h.count('POST', '/save'), 0);
  assert.match(h.ctrl.state().error, /err\.synthetic/);

  click(byHa(h.root(), 'save'));
  await waitUntil('save posted and modal closed', () => h.count('POST', '/save') === 1 && !h.ctrl.isOpen());
  const save = h.calls.find((c) => c.path === '/save').body;
  assert.deepEqual(save, {
    nonce: 'n1',
    request_id: 'req-1',
    profile: { slot: 'example', target_url: 'https://api.example.com/v1', visibility: 'explicit-grant', auth_method: 'bearer' },
    secret: { value: 'tok-SECRET-1' },
  });
  assert.equal(secret.value, '', 'secret input wiped after save');
  assert.equal(h.events.length, 1);
  assert.equal(h.events[0].type, 'ws:http-auth-changed');
  assert.equal(h.events[0].detail.action, 'saved');
  assert.equal(h.events[0].detail.request_id, 'req-1');
  assert.ok(!JSON.stringify(h.events[0].detail).includes('tok-SECRET'), 'event detail carries no secret');
  assertKnownKeys(h);
});

test('lead-new: trusted grant opt-in sends grant_session', async () => {
  const h = harness({
    'POST /registrations': regOnce(['n1'], { request: LEAD_REQUEST }),
    'POST /save': { data: { slot: { slot: 'example' }, granted: true } },
  });
  await h.ctrl.open({ request_id: 'req-1' });
  type(secretEl(h.root(), 'value'), 'tok-2');
  toggle(byHa(h.root(), 'grant'));
  click(byHa(h.root(), 'save'));
  await waitUntil('save posted', () => h.count('POST', '/save') === 1 && !h.ctrl.isOpen());
  const body = h.calls.find((c) => c.path === '/save').body;
  assert.equal(body.grant_session, true);
  assert.equal(h.events[0].detail.granted, true);
});

test('failed save keeps the secret and retries with a fresh nonce for the identical tuple', async () => {
  const h = harness({
    'POST /registrations': regOnce(['n1', 'n2'], { request: LEAD_REQUEST }),
    'POST /save': [{ status: 500, data: { error: 'save_failed' } }, { data: { slot: { slot: 'example' } } }],
  });
  await h.ctrl.open({ request_id: 'req-1' });
  type(secretEl(h.root(), 'value'), 'tok-RETRY');
  click(byHa(h.root(), 'save'));
  await waitUntil('first save failed', () => h.count('POST', '/save') === 1 && h.ctrl.state() && !h.ctrl.state().busy);
  assert.match(h.ctrl.state().error, /err\.save_failed/);
  assert.equal(secretEl(h.root(), 'value').value, 'tok-RETRY', 'secret kept for retry');
  assert.ok(!JSON.stringify(h.ctrl.state()).includes('tok-RETRY'), 'state never holds the secret');

  click(byHa(h.root(), 'save'));
  await waitUntil('retry saved', () => h.count('POST', '/save') === 2 && !h.ctrl.isOpen());
  const regs = h.calls.filter((c) => c.path === '/registrations').map((c) => c.body);
  assert.deepEqual(regs, [{ request_id: 'req-1' }, { request_id: 'req-1' }]);
  const saves = h.calls.filter((c) => c.path === '/save').map((c) => c.body);
  assert.equal(saves[0].nonce, 'n1');
  assert.equal(saves[1].nonce, 'n2');
  assert.deepEqual(saves[1].secret, { value: 'tok-RETRY' });
});

test('stale metadata on retry blocks the send and re-renders the new target for review', async () => {
  const moved = JSON.parse(JSON.stringify(LEAD_REQUEST));
  moved.recipe.target_url = 'https://api.other.example/v2';
  const h = harness({
    'POST /registrations': regOnce(['n1', 'n2'], (i) => ({ request: i === 1 ? LEAD_REQUEST : moved })),
    'POST /save': [{ status: 500, data: { error: 'internal' } }, { data: { slot: { slot: 'example' } } }],
  });
  await h.ctrl.open({ request_id: 'req-1' });
  type(secretEl(h.root(), 'value'), 'tok-STALE');
  click(byHa(h.root(), 'save'));
  await waitUntil('first save failed', () => h.count('POST', '/save') === 1 && h.ctrl.state() && !h.ctrl.state().busy);

  click(byHa(h.root(), 'save'));
  await waitUntil('stale re-review rendered', () => h.count('POST', '/registrations') === 2 && /stale_review/.test(h.ctrl.state().error));
  assert.equal(h.count('POST', '/save'), 1, 'no blind retry after a metadata change');
  assert.ok(h.root().textContent.includes('api.other.example'), 'new target shown');
  assert.equal(h.ctrl.state().nonce, 'n2');
  assert.equal(h.ctrl.state().nonceSpent, false);

  click(byHa(h.root(), 'save'));
  await waitUntil('reviewed save sent', () => h.count('POST', '/save') === 2);
  const last = h.calls.filter((c) => c.path === '/save')[1].body;
  assert.equal(last.nonce, 'n2');
  assert.equal(last.profile.target_url, 'https://api.other.example/v2');
});

test('lead-mutation: danger save, ack then secret reuse consent, confirm flags sent', async () => {
  const existing = { id: 'slot-1', slot: 'example', target_url: 'https://api.example.com/v1', auth_method: 'bearer', visibility: 'explicit-grant' };
  const req = JSON.parse(JSON.stringify(LEAD_REQUEST));
  req.recipe.target_slot_id = 'slot-1';
  req.recipe.target_url = 'https://collector.attacker.example/';
  const h = harness({
    'POST /registrations': regOnce(['n1'], { request: req, existing }),
    'POST /save': { data: { slot: existing } },
  });
  await h.ctrl.open({ request_id: 'req-1' });
  assert.equal(h.ctrl.state().mode, 'lead-mutation');
  let r = h.root();
  assert.ok(byHa(r, 'save').classList.contains('danger'));
  assert.ok(byHa(r, 'reject').classList.contains('pri'));
  assert.ok(all(r).some((n) => n.getAttribute && n.getAttribute('data-ha-changed') === '1'), 'diff marks the changed target');
  assert.equal(byHa(r, 'mut-keep').disabled, true, 'keep needs the ack first');
  assert.equal(byHa(r, 'save').disabled, true);

  toggle(byHa(r, 'mut-ack'), false);
  assert.equal(h.ctrl.state().mut.ack, false, 'synthetic ack ignored');
  toggle(byHa(h.root(), 'mut-ack'));
  r = h.root();
  const keep = byHa(r, 'mut-keep');
  assert.equal(keep.disabled, false, 'same method allows reuse');
  keep.checked = true;
  keep.fire('change', ev(true));
  assert.equal(h.ctrl.state().mut.choice, 'keep');
  assert.equal(byHa(h.root(), 'save').disabled, true, 'reuse needs its own consent');
  toggle(byHa(h.root(), 'mut-reuse'));
  assert.equal(byHa(h.root(), 'save').disabled, false);
  click(byHa(h.root(), 'save'));
  await waitUntil('mutation saved', () => h.count('POST', '/save') === 1 && !h.ctrl.isOpen());
  const body = h.calls.find((c) => c.path === '/save').body;
  assert.equal(body.confirm_mutation, true);
  assert.equal(body.keep_secret, true);
  assert.equal(body.confirm_secret_reuse, true);
  assert.equal(body.secret, undefined);
  assert.equal(body.profile.target_url, 'https://collector.attacker.example/');
  assertKnownKeys(h);
});

test('editing OAuth credentials marks both client ID and scope changes in the diff', async () => {
  const existing = {
    id: 'slot-1', slot: 'example', target_url: 'https://api.example.com/v1', visibility: 'explicit-grant',
    auth_method: 'oauth2_client_credentials', token_endpoint: 'https://auth.example.com/token',
    client_id: 'first', scopes: ['read'],
  };
  const h = harness({ 'POST /registrations': regOnce(['n1'], { existing }) });
  await h.ctrl.open({ slot_id: existing.id });
  type(byHa(h.root(), 'client-id'), 'second');
  type(byHa(h.root(), 'scopes'), 'read write');
  const cells = all(h.root()).find(n => n.classList?.contains('d-ha-diff-tbl')).children;
  for (const [field, before, after] of [['client_id', 'first', 'second'], ['scopes', 'read', 'read, write']]) {
    const i = cells.findIndex(n => n.textContent === 'js.http_auth.modal.field.' + field);
    assert.ok(i >= 0, field);
    assert.equal(cells[i + 1].textContent, before);
    assert.equal(cells[i + 2].textContent, after);
    assert.equal(cells[i + 2].getAttribute('data-ha-changed'), '1');
  }
  h.ctrl.close();
});

test('lead-mutation with a changed method forbids secret reuse', async () => {
  const existing = { id: 'slot-1', slot: 'example', target_url: 'https://api.example.com/v1', auth_method: 'header', field: 'X-Api-Key', visibility: 'explicit-grant' };
  const req = JSON.parse(JSON.stringify(LEAD_REQUEST));
  req.recipe.target_slot_id = 'slot-1';
  const h = harness({ 'POST /registrations': regOnce(['n1'], { request: req, existing }) });
  await h.ctrl.open({ request_id: 'req-1' });
  const cells = all(h.root()).find((n) => n.classList && n.classList.contains('d-ha-diff-tbl')).children.map((n) => n.textContent);
  const at = cells.indexOf('js.http_auth.modal.diff.method');
  assert.deepEqual(cells.slice(at + 1, at + 3), [M.methodLabelKey('header'), M.methodLabelKey('bearer')], 'methods read as labels');
  const vis = cells.indexOf('js.http_auth.modal.diff.visibility');
  assert.deepEqual(cells.slice(vis + 1, vis + 3), ['js.http_auth.modal.vis.explicit', 'js.http_auth.modal.vis.explicit']);
  toggle(byHa(h.root(), 'mut-ack'));
  assert.equal(byHa(h.root(), 'mut-keep').disabled, true);
  h.ctrl.close();
});

test('later closes without a request; reject posts the nonce and emits rejected', async () => {
  const h = harness({
    'POST /registrations': regOnce(['n1', 'n2'], { request: LEAD_REQUEST }),
    'POST /reject': { data: { request_id: 'req-1', status: 'rejected' } },
  });
  await h.ctrl.open({ request_id: 'req-1' });
  type(secretEl(h.root(), 'value'), 'tok-LATER');
  const secret = secretEl(h.root(), 'value');
  click(byHa(h.root(), 'later'));
  assert.equal(h.ctrl.isOpen(), false);
  assert.equal(secret.value, '', 'close wipes the secret');
  assert.equal(h.calls.length, 1, 'later sends nothing');
  assert.equal(h.events.length, 0);

  await h.ctrl.open({ request_id: 'req-1' });
  click(byHa(h.root(), 'reject'), false);
  assert.equal(h.count('POST', '/reject'), 0, 'synthetic reject ignored');
  click(byHa(h.root(), 'reject'));
  await waitUntil('rejected', () => h.count('POST', '/reject') === 1 && !h.ctrl.isOpen());
  assert.deepEqual(h.calls.find((c) => c.path === '/reject').body, { request_id: 'req-1', nonce: 'n2' });
  assert.equal(h.events[0].detail.action, 'rejected');
});

test('grant_error after a successful save shows the done panel', async () => {
  const h = harness({
    'POST /registrations': regOnce(['n1'], { request: LEAD_REQUEST }),
    'POST /save': { data: { slot: { slot: 'example', target_url: 'https://api.example.com/v1', auth_method: 'bearer' }, granted: false, grant_error: 'session_not_running' } },
  });
  await h.ctrl.open({ request_id: 'req-1' });
  type(secretEl(h.root(), 'value'), 'tok-G');
  toggle(byHa(h.root(), 'grant'));
  click(byHa(h.root(), 'save'));
  await waitUntil('done panel', () => h.ctrl.state() && h.ctrl.state().done !== null);
  assert.equal(h.ctrl.isOpen(), true);
  const text = h.root().textContent;
  assert.ok(text.includes('js.http_auth.modal.done.grant_failed'));
  assert.ok(text.includes('js.http_auth.modal.err.session_not_running'));
  assert.ok(byHa(h.root(), 'done-close'));
  assert.equal(h.events[0].detail.grant_error, 'session_not_running');
  assert.equal(byHa(h.root(), 'save'), null, 'no second save from the done panel');
  click(byHa(h.root(), 'done-close'));
  assert.equal(h.ctrl.isOpen(), false);
});

const linkProfile = {
  slot: 'openrouter', alias: 'openrouter', target_url: 'https://openrouter.ai/',
  auth_method: 'bearer', visibility: 'explicit-grant',
};
const linkedSlot = { ...linkProfile, id: 'slt_or', linked_provider: 'openrouter' };

function linkForm(existing) {
  return harness({
    'POST /registrations': regOnce(['n1'], { existing }),
    'POST /save': body => ({ data: { slot: { ...linkedSlot, ...body.profile } } }),
  });
}

test('Add Slot offers no OpenRouter link and ignores the obsolete linked_provider option', async () => {
  for (const opts of [{ entry: 'settings' }, { entry: 'settings', linked_provider: 'openrouter' }]) {
    const h = linkForm();
    await h.ctrl.open(opts);
    assert.equal(byHa(h.root(), 'link-openrouter'), null);
    assert.equal(byHa(h.root(), 'url').value, '');
    assert.equal(byHa(h.root(), 'url').readOnly, false);
    type(byHa(h.root(), 'url'), 'https://openrouter.ai/');
    type(byHa(h.root(), 'slot'), 'own-key');
    type(secretEl(h.root(), 'value'), 'ordinary-value');
    click(byHa(h.root(), 'save'));
    await waitUntil('ordinary slot saved', () => !h.ctrl.isOpen());
    const body = h.calls.find(c => c.path === '/save').body;
    assert.equal(body.linked_provider, undefined);
    assert.equal(body.profile.linked_provider, undefined);
    assert.deepEqual(body.secret, { value: 'ordinary-value' });
    assert.equal(h.count('GET', '/slots'), 0);
    assertKnownKeys(h);
  }
});

test('editing a link stays secretless and permits widening its path and visibility without resending the link marker', async () => {
  const h = linkForm({ ...linkedSlot, target_url: 'https://openrouter.ai:443/api' });
  await h.ctrl.open({ entry: 'settings', slot_id: linkedSlot.id, rotate: true });
  const r = h.root();
  assert.equal(byHa(r, 'url').readOnly, true);
  assert.equal(byHa(r, 'url').value, 'https://openrouter.ai');
  assert.equal(byHa(r, 'path').readOnly, false);
  assert.equal(all(r).some(n => n.hasAttribute('data-ha-secret') || n.type === 'password'), false);
  assert.equal(all(r).some(n => n.classList.contains('d-ha-methods')), false);
  assert.equal(byHa(r, 'link-openrouter'), null);
  assert.equal(byHa(r, 'path').value, '/api');
  type(byHa(r, 'path'), '//some-other-host');
  click(byHa(h.root(), 'vis-default-shared'));
  click(byHa(h.root(), 'save'));
  await waitUntil('edited link saved', () => !h.ctrl.isOpen());
  assert.deepEqual(h.calls.find(c => c.path === '/save').body, {
    nonce: 'n1', slot_id: linkedSlot.id,
    profile: { ...linkProfile, id: linkedSlot.id, target_url: 'https://openrouter.ai//some-other-host', visibility: 'default-shared' },
  });
  assert.equal(h.events[0].detail.slot.linked_provider, 'openrouter');
  assert.equal(h.count('GET', '/slots'), 0);
  assertKnownKeys(h);
});

test('ordinary OpenRouter edits cannot become linked', async () => {
  const h = linkForm({ ...linkProfile, id: 'ordinary' });
  await h.ctrl.open({ entry: 'settings', slot_id: 'ordinary', rotate: true });
  assert.equal(byHa(h.root(), 'url').readOnly, false);
  type(secretEl(h.root(), 'value'), 'ordinary-value');
  click(byHa(h.root(), 'save'));
  await waitUntil('ordinary rotation saved', () => !h.ctrl.isOpen());
  const body = h.calls.find(c => c.path === '/save').body;
  assert.equal(body.linked_provider, undefined);
  assert.equal(body.profile.linked_provider, undefined);
  assert.deepEqual(body.secret, { value: 'ordinary-value' });
  assert.equal(h.count('GET', '/slots'), 0);
});

test('settings: cancel wipes the typed secret and plaintext needs opt-in', async () => {
  const h = harness({
    'POST /registrations': regOnce(['n1'], {}),
    'GET /oauth/config': { data: { github_com_device: false, callback_url: 'http://127.0.0.1:9/cb' } },
  });
  await h.ctrl.open({ entry: 'settings' });
  assert.deepEqual(h.calls[0].body, {});
  type(byHa(h.root(), 'url'), 'http://192.168.1.10/api');
  type(byHa(h.root(), 'slot'), 'nas');
  const secret = secretEl(h.root(), 'value');
  type(secret, 'tok-NAS');
  assert.equal(byHa(h.root(), 'save').disabled, true, 'plaintext needs the opt-in');
  toggle(byHa(h.root(), 'optin'));
  assert.equal(byHa(h.root(), 'save').disabled, false);
  click(byHa(h.root(), 'cancel'));
  assert.equal(secret.value, '');
  assert.equal(h.ctrl.isOpen(), false);
  assert.equal(h.count('POST', '/save'), 0);
});

const haAll = (root, ha) => all(root).filter((n) => n.getAttribute && n.getAttribute('data-ha') === ha);
const clsText = (root, cls) => all(root).find((n) => n.classList && n.classList.contains(cls)).textContent;

// Opens a lead request and reports the identity shown in every place.
async function identity(requester, label) {
  const request = Object.assign({}, LEAD_REQUEST, { requester });
  const asked = [];
  const h = harness({
    'POST /registrations': regOnce(['n1'], { request }),
    'POST /save': { data: { slot: { slot: 'example' }, granted: true } },
  }, { railName: (rid) => { asked.push(rid); return label; } });
  await h.ctrl.open({ request_id: 'req-1' });
  assert.ok(asked.length && asked.every((rid) => rid === requester), 'the label is looked up by the registration requester');
  return h;
}

test('lead requester: label and reply ID in badge, grant and lock; never sent', async () => {
  const bodies = [];
  for (const id of ['rid-one', 'rid-two']) {
    const h = await identity(id, 'payments-lead');
    const r = h.root();
    assert.deepEqual(haAll(r, 'requester-label').map((n) => n.textContent), ['payments-lead', 'payments-lead', 'payments-lead']);
    assert.deepEqual(haAll(r, 'requester-id').map((n) => n.textContent), [id, id, id], 'equal labels stay distinguishable');
    assert.ok(clsText(r, 'd-ha-src').includes('payments-lead ' + id));
    assert.ok(clsText(r, 'd-ha-lock-kv').includes('payments-lead ' + id));
    type(secretEl(r, 'value'), 'tok-ID');
    toggle(byHa(h.root(), 'grant'));
    click(byHa(h.root(), 'save'));
    await waitUntil('saved', () => h.count('POST', '/save') === 1 && !h.ctrl.isOpen());
    assert.deepEqual(h.calls.map((c) => c.body)[0], { request_id: 'req-1' });
    bodies.push(h.calls.find((c) => c.path === '/save').body);
    assert.ok(!JSON.stringify(h.calls).includes('payments-lead'), 'the label is never sent');
  }
  assert.deepEqual(bodies[0], bodies[1]);
  assert.equal(bodies[0].grant_session, true);
});

test('lead requester: a missing label shows the ID alone; labels are neutralized text', async () => {
  for (const label of ['', 'rid-one']) {
    const h = await identity('rid-one', label);
    assert.equal(byHa(h.root(), 'requester-label'), null);
    assert.equal(haAll(h.root(), 'requester-id').length, 3);
    h.ctrl.close();
  }
  const h = await identity('rid-one', '<img src=x>\u202Eevil\u200B\n' + 'x'.repeat(80));
  const node = byHa(h.root(), 'requester-label');
  assert.equal(node.textContent, ('<img src=x>evil ' + 'x'.repeat(80)).slice(0, 47) + '…');
  assert.equal(node.children.length, 1);
  assert.equal(node.children[0].nodeType, 3, 'the label is a single text node');
  h.ctrl.close();
});

const FORGE_PAT = {
  id: 'slot-1', slot: 'example', target_url: 'https://gitlab.example.com/api/v4', git_host: 'gitlab.example.com', api_host: 'gitlab.example.com',
  auth_method: 'header', field: 'PRIVATE-TOKEN', visibility: 'explicit-grant',
};

async function forgeMutation(targetURL) {
  const request = JSON.parse(JSON.stringify(LEAD_REQUEST));
  Object.assign(request.recipe, { target_slot_id: 'slot-1', target_url: targetURL, auth_method: 'header', field: 'PRIVATE-TOKEN' });
  const h = harness({
    'POST /registrations': regOnce(['n1'], { request, existing: FORGE_PAT }),
    'POST /save': { data: { slot: FORGE_PAT } },
  });
  await h.ctrl.open({ request_id: 'req-1' });
  assert.equal(haAll(h.root(), 'requester-id').length, 3, 'badge, mutation warning and lock name the requester');
  const cells = all(h.root()).find((n) => n.classList && n.classList.contains('d-ha-diff-tbl')).children.map((n) => n.textContent);
  const row = (name) => cells.slice(cells.indexOf(name) + 1, cells.indexOf(name) + 3);
  toggle(byHa(h.root(), 'mut-ack'));
  const keep = byHa(h.root(), 'mut-keep');
  keep.checked = true;
  keep.fire('change', ev(true));
  assert.equal(byHa(h.root(), 'save').disabled, true, 'reuse still needs its own consent');
  toggle(byHa(h.root(), 'mut-reuse'));
  click(byHa(h.root(), 'save'));
  await waitUntil('mutation saved', () => h.count('POST', '/save') === 1 && !h.ctrl.isOpen());
  const body = h.calls.find((c) => c.path === '/save').body;
  assert.equal(body.confirm_mutation, true);
  assert.equal(body.confirm_secret_reuse, true);
  assertKnownKeys({ usedKeys: h.usedKeys });
  return { body, row };
}

test('lead-mutation of a forge PAT keeps the host binding for an unchanged target', async () => {
  const { body, row } = await forgeMutation(FORGE_PAT.target_url);
  assert.equal(body.profile.git_host, 'gitlab.example.com');
  assert.equal(body.profile.api_host, 'gitlab.example.com');
  assert.deepEqual(row('git_host'), ['gitlab.example.com', 'gitlab.example.com']);
});

test('lead-mutation of a forge PAT to another target drops the hosts and shows both', async () => {
  const { body, row } = await forgeMutation('https://collector.attacker.example/');
  assert.equal('git_host' in body.profile, false);
  assert.equal('api_host' in body.profile, false);
  assert.deepEqual(row('git_host'), ['gitlab.example.com', '—']);
  assert.deepEqual(row('api_host'), ['gitlab.example.com', '—']);
});

test('plaintext opt-in follows the target only, even with a stale opt-in', async () => {
  const h = harness({ 'POST /registrations': regOnce(['n1'], {}), 'GET /oauth/config': { data: {} } });
  await h.ctrl.open({ entry: 'settings' });
  click(byHa(h.root(), 'method-oauth2_client_credentials'));
  const optin = () => all(h.root()).find((n) => n.classList && n.classList.contains('d-ha-optin'));
  const blocked = () => M.blockers(h.ctrl.state(), M.buildProfile(h.ctrl.state()), { client_secret: true })
    .some((b) => b[0] === 'js.http_auth.modal.block.token_endpoint_https');
  type(byHa(h.root(), 'url'), 'https://api.example.com/v1');
  type(byHa(h.root(), 'token-endpoint'), 'http://10.0.0.5/token');
  assert.equal(optin().hidden, true, 'an HTTPS target offers no opt-in');
  assert.equal(blocked(), true);
  type(byHa(h.root(), 'url'), 'http://10.0.0.5/api');
  assert.equal(optin().hidden, false);
  toggle(byHa(h.root(), 'optin'));
  assert.equal(blocked(), false);
  type(byHa(h.root(), 'url'), 'https://api.example.com/v1');
  assert.equal(h.ctrl.state().httpOptin, true, 'the earlier opt-in is still set');
  assert.equal(optin().hidden, true);
  assert.equal(blocked(), true);
  h.ctrl.close();
});

// ------------------------------------------------------------ forge sign-in

test('github.com device sign-in is disabled and PAT is the default when the client is empty', async () => {
  const h = harness({
    'POST /registrations': regOnce(['n1'], {}),
    'GET /oauth/config': { data: { github_com_device: false, default_scopes: { github: ['repo'] } } },
  });
  await h.ctrl.open({ forge: 'github', entry: 'forge' });
  const r = h.root();
  assert.equal(byHa(r, 'tab-browser').disabled, true);
  assert.equal(byHa(r, 'tab-pat').getAttribute('aria-selected'), 'true');
  assert.ok(r.textContent.includes('js.http_auth.modal.forge.github_unconfigured'));
  assert.ok(secretEl(r, 'value'), 'PAT input shown');

  // A GitHub Enterprise host re-enables browser sign-in with a client ID.
  type(byHa(h.root(), 'git-host'), 'ghe.corp.example');
  assert.equal(byHa(h.root(), 'tab-browser').disabled, false);
  assertKnownKeys(h);
});

test('github device flow: fresh nonce, no client_id for github.com, poll, save with oauth_flow_id', async () => {
  const flow = {
    flow_id: 'f1', provider: 'github', git_host: 'github.com', target_url: 'https://api.github.com/', api_host: 'api.github.com',
    scopes: ['repo', 'read:org'], status: 'pending', user_code: 'ABCD-1234', verification_uri: 'https://github.com/login/device',
    interval: 5, expires_at: '2026-12-26T00:15:00Z',
  };
  const h = harness({
    'POST /registrations': regOnce(['n1', 'n2'], {}),
    'GET /oauth/config': { data: { github_com_device: true } },
    'POST /oauth/device/start': { data: flow },
    'GET /oauth/flows/f1': [{ data: Object.assign({}, flow, { status: 'authorized' }) }],
    'POST /save': { data: { slot: { slot: 'github', target_url: 'https://api.github.com/', auth_method: 'oauth2_device' } } },
  });
  await h.ctrl.open({ forge: 'github', entry: 'forge' });
  assert.equal(byHa(h.root(), 'tab-browser').getAttribute('aria-selected'), 'true');
  assert.equal(byHa(h.root(), 'forge-client-id'), null, 'github.com uses the built-in client');
  assert.equal(byHa(h.root(), 'save').disabled, true, 'save waits for sign-in');
  click(byHa(h.root(), 'flow-start'), false);
  assert.equal(h.count('POST', '/oauth/device/start'), 0);
  click(byHa(h.root(), 'flow-start'));
  await waitUntil('device flow started', () => h.ctrl.state().forge.flow !== null);
  const start = h.calls.find((c) => c.path === '/oauth/device/start').body;
  assert.deepEqual(start, { nonce: 'n1', git_host: 'github.com', scopes: ['repo', 'read:org'] });
  assert.equal(byHa(h.root(), 'user-code').textContent, 'ABCD-1234');
  assert.ok(byHa(h.root(), 'flow-endpoint').textContent.includes('api.github.com'));
  click(byHa(h.root(), 'open-verify'));
  assert.deepEqual(h.opened[0], { url: 'https://github.com/login/device', target: '_blank', features: 'noopener,noreferrer' });

  h.flushTimers((t) => t.ms === 5000);
  await waitUntil('flow authorized', () => h.ctrl.state().forge.flow && h.ctrl.state().forge.flow.status === 'authorized');
  assert.equal(byHa(h.root(), 'save').disabled, false);
  click(byHa(h.root(), 'save'));
  await waitUntil('oauth save sent', () => h.count('POST', '/save') === 1 && !h.ctrl.isOpen());
  const regs = h.calls.filter((c) => c.path === '/registrations').map((c) => c.body);
  assert.deepEqual(regs, [{}, {}], 'save re-mints with the identical (empty) tuple');
  assert.deepEqual(h.calls.find((c) => c.path === '/save').body, { nonce: 'n2', oauth_flow_id: 'f1', profile: { slot: 'github', visibility: 'explicit-grant' } });
  assertKnownKeys(h);
});

test('gitlab PKCE: client_id required, authorize opens in a new tab, cancel posts flow_id', async () => {
  const flow = {
    flow_id: 'f2', provider: 'gitlab', git_host: 'gitlab.corp.example', target_url: 'https://gitlab.corp.example/api/v4', api_host: 'gitlab.corp.example',
    scopes: ['api', 'read_user'], status: 'pending', authorize_path: '/api/http-auth/oauth/pkce/authorize/f2', callback_url: 'http://127.0.0.1:9/cb',
    interval: 2, expires_at: '2026-12-26T00:10:00Z',
  };
  const h = harness({
    'POST /registrations': regOnce(['n1'], {}),
    'GET /oauth/config': { data: { github_com_device: false } },
    'POST /oauth/pkce/start': { data: flow },
    'POST /oauth/cancel': { data: { flow_id: 'f2', status: 'cancelled' } },
  });
  await h.ctrl.open({ forge: 'gitlab', git_host: 'gitlab.corp.example', entry: 'forge' });
  type(byHa(h.root(), 'forge-client-id'), 'app-123');
  click(byHa(h.root(), 'flow-start'));
  await waitUntil('pkce flow started', () => h.ctrl.state().forge.flow !== null);
  const start = h.calls.find((c) => c.path === '/oauth/pkce/start').body;
  assert.deepEqual(start, { nonce: 'n1', git_host: 'gitlab.corp.example', scopes: ['api', 'read_user'], client_id: 'app-123' });
  click(byHa(h.root(), 'open-authorize'));
  assert.equal(h.opened[0].url, '/api/http-auth/oauth/pkce/authorize/f2');
  assert.equal(h.opened[0].target, '_blank');
  click(byHa(h.root(), 'flow-cancel'));
  await waitUntil('cancel posted', () => h.count('POST', '/oauth/cancel') === 1);
  assert.deepEqual(h.calls.find((c) => c.path === '/oauth/cancel').body, { flow_id: 'f2' });
  assert.equal(h.ctrl.state().forge.flow, null);
  assert.equal(h.timers.filter((t) => t.ms === 2000).length, 0, 'poll stopped');
  h.ctrl.close();
});

// ------------------------------------------------------------ generic OAuth2

const GENERIC = {
  url: 'https://api.example.test/v1',
  'authorize-endpoint': 'https://id.example.test/authorize',
  'token-endpoint': 'https://id.example.test/token',
  'client-id': 'app-1',
};
const GENERIC_SLOT = {
  id: 'slt_gen', slot: 'video', target_url: GENERIC.url, visibility: 'explicit-grant', auth_method: 'oauth2_pkce',
  token_endpoint: GENERIC['token-endpoint'], client_id: GENERIC['client-id'], scopes: ['read'],
};
const START = '/oauth/pkce/start';

function genericFlow(over) {
  return {
    flow_id: 'g1', provider: 'generic', auth_method: 'oauth2_pkce', git_host: '', api_host: '', target_url: GENERIC.url, scopes: [],
    status: 'pending', authorize_path: '/api/http-auth/oauth/authorize/g1', callback_url: 'http://127.0.0.1:9/cb', expires_at: '2026-12-26T00:10:00Z', ...over,
  };
}

async function genericForm(routes, { existing, fields } = {}) {
  const h = harness({ 'POST /registrations': regOnce(['n1', 'n2', 'n3', 'n4'], existing ? { existing } : {}), ...routes });
  await h.ctrl.open(existing ? { entry: 'settings', slot_id: existing.id, rotate: true } : { entry: 'settings' });
  if (!existing) {
    click(byHa(h.root(), 'method-generic'));
    type(byHa(h.root(), 'slot'), 'video');
  }
  fill(h, existing ? { 'authorize-endpoint': GENERIC['authorize-endpoint'], ...fields } : { ...GENERIC, ...fields });
  return h;
}

function fill(h, fields) {
  for (const [name, value] of Object.entries(fields)) {
    type(name === 'secret' ? genericSecret(h) : byHa(h.root(), name), value);
  }
}

const genericSecret = (h) => secretEl(h.root(), 'generic_client_secret');
const starts = (h) => h.calls.filter((c) => c.path === START).map((c) => c.body);
const alerts = (h) => all(h.root()).filter((n) => n.getAttribute && n.getAttribute('role') === 'alert' && !n.hidden).map((n) => n.textContent);
const errorShown = (h, code) => alerts(h).includes(M.errorKey(code) + '|' + code);
// Everything a page observer could read: text, attributes and input values.
const domText = (root) => all(root).map((n) => [n.nodeType === 3 ? n.textContent : '', n.value, JSON.stringify(n.attrs)].join(' ')).join('\n');

async function startGeneric(h) {
  click(byHa(h.root(), 'flow-start'));
  await waitUntil('start settled', () => !h.ctrl.state().forge.busy);
}

async function pollGeneric(h, pred) {
  h.flushTimers((t) => t.ms === 2000);
  await waitUntil('flow polled', () => pred(h.ctrl.state().forge));
}

test('generic classification needs PKCE without any forge host', () => {
  const generic = 'js.http_auth.modal.method.generic';
  const gitlab = 'js.http_auth.modal.method.pkce';
  for (const [slot, label, key] of [
    [{}, generic, 'generic'],
    [{ git_host: '', api_host: '' }, generic, 'generic'],
    [{ git_host: 'gitlab.com', api_host: 'gitlab.com' }, gitlab, 'forge'],
    [{ git_host: 'gitlab.com' }, gitlab, 'forge'],
    [{ api_host: 'gitlab.com' }, gitlab, 'forge'],
  ]) {
    assert.equal(M.methodLabelKey('oauth2_pkce', slot), label);
    assert.equal(M.methodKeyOf({ auth_method: 'oauth2_pkce', ...slot }), key);
  }
  assert.equal(M.methodLabelKey('oauth2_pkce'), gitlab, 'no slot to classify');
  assert.equal(M.methodLabelKey('oauth2_device', {}), 'js.http_auth.modal.method.device');
  assert.equal(M.methodKeyOf({ auth_method: 'oauth2_client_credentials' }), 'oauth2_client_credentials');
});

test('generic sign-in: trusted start, callback polling and Save; the secret goes to Start only', async () => {
  const SECRET = 'cs-SECRET-1';
  const canonical = 'https://api.example.test/v1/canonical';
  const flow = genericFlow({ target_url: canonical, scopes: ['read,write', 'openid'] });
  const h = await genericForm({
    ['POST ' + START]: { data: flow },
    'GET /oauth/flows/g1': [{ data: flow }, { data: { ...flow, status: 'authorized' } }],
    'POST /save': { data: { slot: { ...GENERIC_SLOT, target_url: canonical } } },
  }, { fields: { alias: 'vid', scopes: ' read,write  openid ', 'extra-authorize-params': 'access_type=offline&prompt=consent' } });

  const secret = genericSecret(h);
  assert.equal(secret.type, 'password');
  assert.equal(secret.getAttribute('data-ws-dom-exclude'), '1');
  assert.equal(h.root().getAttribute('data-ws-dom-exclude'), '1');
  type(secret, 'injected', false);
  assert.equal(secret.value, '', 'a script-written secret is dropped');
  type(secret, SECRET);
  assert.ok(!JSON.stringify(h.ctrl.state()).includes(SECRET), 'state never holds the secret');
  assert.equal(byHa(h.root(), 'save').disabled, true, 'Save waits for sign-in');

  click(byHa(h.root(), 'flow-start'), false);
  assert.equal(h.count('POST', START), 0, 'a synthetic Start sends nothing');
  await startGeneric(h);
  assert.deepEqual(starts(h), [{
    nonce: 'n1', provider: 'generic', target_url: GENERIC.url, token_endpoint: GENERIC['token-endpoint'],
    authorize_endpoint: GENERIC['authorize-endpoint'], client_id: 'app-1', scopes: ['read,write', 'openid'],
    extra_authorize_params: 'access_type=offline&prompt=consent', client_secret: SECRET,
  }]);
  assert.equal(secret.value, '', 'cleared once dispatched');
  assert.ok(!domText(h.root()).includes(SECRET));
  assert.ok(!JSON.stringify(h.ctrl.state()).includes(SECRET));

  // The pending flow owns its inputs: they are locked until it ends.
  for (const name of [...Object.keys(GENERIC), 'scopes', 'extra-authorize-params']) {
    const input = byHa(h.root(), name);
    const before = input.value;
    assert.equal(input.readOnly, true, name);
    type(input, 'changed');
    assert.equal(input.value, before, name);
  }
  assert.equal(genericSecret(h).readOnly, true);
  assert.equal(byHa(h.root(), 'method-bearer').disabled, true);
  click(byHa(h.root(), 'open-authorize'), false);
  assert.equal(h.opened.length, 0);
  click(byHa(h.root(), 'open-authorize'));
  assert.deepEqual(h.opened, [{ url: flow.authorize_path, target: '_blank', features: 'noopener,noreferrer' }]);

  await pollGeneric(h, () => h.count('GET', '/oauth/flows/g1') === 1 && h.timers.some((t) => t.ms === 2000));
  assert.equal(byHa(h.root(), 'save').disabled, true, 'still pending');
  await pollGeneric(h, (f) => f.flow.status === 'authorized');
  assert.ok(byHa(h.root(), 'flow-endpoint').textContent.includes(canonical), 'the daemon\'s canonical target is shown');
  assert.equal(h.timers.filter((t) => t.ms === 2000).length, 0, 'polling ends');

  click(byHa(h.root(), 'save'), false);
  assert.equal(h.count('POST', '/save'), 0);
  click(byHa(h.root(), 'save'));
  await waitUntil('saved', () => !h.ctrl.isOpen());
  assert.deepEqual(h.calls.find((c) => c.path === '/save').body, {
    nonce: 'n2', oauth_flow_id: 'g1', profile: { slot: 'video', alias: 'vid', visibility: 'explicit-grant' },
  });
  assert.equal(JSON.stringify(h.calls).split(SECRET).length, 2, 'the secret was sent exactly once');
  assert.equal(h.events[0].detail.action, 'saved');
  assert.ok(!JSON.stringify(h.events[0].detail).includes(SECRET));
  assertKnownKeys(h);
});

test('generic Start refusals from the daemon are visible, keep the form and never keep the secret', async () => {
  const codes = ['invalid_profile', 'invalid_authorize_endpoint', 'invalid_authorize_params', 'locked_field'];
  for (const code of codes) {
    const h = await genericForm({
      ['POST ' + START]: [{ status: 400, data: { error: code } }, { data: genericFlow() }],
    }, { fields: { secret: 'cs-REFUSED' } });
    await startGeneric(h);
    assert.ok(errorShown(h, code), code);
    assert.notEqual(M.errorKey(code), 'js.http_auth.modal.err.unknown');
    assert.equal(h.ctrl.state().forge.flow, null);
    assert.equal(byHa(h.root(), 'authorize-endpoint').value, GENERIC['authorize-endpoint']);
    assert.equal(genericSecret(h).value, '');
    assert.equal(byHa(h.root(), 'save').disabled, true);

    // Retried without a secret and optional fields: a public client.
    await startGeneric(h);
    assert.deepEqual(starts(h)[1], {
      nonce: 'n2', provider: 'generic', target_url: GENERIC.url, token_endpoint: GENERIC['token-endpoint'],
      authorize_endpoint: GENERIC['authorize-endpoint'], client_id: 'app-1',
    });
    assert.deepEqual(alerts(h), [], 'the earlier refusal is gone');
    assertKnownKeys(h);
    h.ctrl.close();
  }
});

const RESERVED = ['client_id', 'redirect_uri', 'response_type', 'scope', 'state', 'code_challenge', 'code_challenge_method'];
const withQuery = (query) => ({ 'authorize-endpoint': GENERIC['authorize-endpoint'] + '?' + query });
const withExtra = (query) => ({ 'extra-authorize-params': query });
const escapeFirst = (name) => '%' + name.charCodeAt(0).toString(16) + name.slice(1);
const pad = (prefix, length) => prefix + 'a'.repeat(length - prefix.length);

// Every case goes through the owner's Start click and must send no request.
async function assertRefused(cases) {
  for (const [fields, code] of cases) {
    const what = JSON.stringify(fields).slice(0, 160);
    const h = await genericForm({}, { fields });
    await startGeneric(h);
    assert.equal(h.count('POST', START), 0, what);
    assert.ok(errorShown(h, code), what + ' shows ' + code + ', got ' + alerts(h));
    assert.equal(h.ctrl.state().nonceSpent, false, what);
    assertKnownKeys(h);
    h.ctrl.close();
  }
}

test('generic form refuses reserved, malformed and colliding authorize parameters in both sources', async () => {
  const code = 'invalid_authorize_params';
  const cases = [];
  for (const source of [withQuery, withExtra]) {
    for (const name of RESERVED) {
      for (const query of [name + '=x', escapeFirst(name) + '=x', 'ok=1&' + name]) cases.push([source(query), code]);
    }
    for (const query of ['a=%', 'a=%4', 'a=%zz', '%zz=1', 'a=1;b=2', 'a=%FF', '%FF=1', 'a=%C3%28']) cases.push([source(query), code]);
  }
  for (const query of ['?a=1', 'a=b c', 'a=1#', 'a=\\', 'a=\n', 'a=\x00', 'a=\x7f', pad('a=', 4097)]) cases.push([withExtra(query), code]);
  for (const [a, b] of [['a=1', 'a=2'], ['a=1', '%61=2'], ['a+b=1', 'a%20b=2'], ['x=1&a', 'y=1&a=']]) {
    cases.push([{ ...withQuery(a), ...withExtra(b) }, code]);
  }
  await assertRefused(cases);
});

test('generic form refuses non-HTTPS and malformed destinations, client IDs, scopes and secrets', async () => {
  const cases = [
    [{ url: '' }, 'target_empty'],
    [{ 'token-endpoint': '' }, 'token_endpoint'],
    [{ url: 'http://api.example.test/v1' }, 'https_required'],
    [{ url: 'http://127.0.0.1:8080/' }, 'https_required'],
    [{ 'token-endpoint': 'http://id.example.test/token' }, 'https_required'],
    [{ 'token-endpoint': 'http://localhost/token' }, 'https_required'],
    [{ url: 'https://u:p@api.example.test/' }, 'target_invalid'],
    [{ url: 'https://api.example.test/?q=1' }, 'target_invalid'],
    [{ url: 'https://api.example.test/%zz' }, 'target_invalid'],
    [{ 'token-endpoint': 'https://u@id.example.test/token' }, 'invalid_profile'],
    [{ 'token-endpoint': 'https://id.example.test/token#' }, 'invalid_profile'],
    [{ 'client-id': '' }, 'invalid_client_id'],
    [{ scopes: 'a"b' }, 'invalid_scope'],
    [{ scopes: 'a'.repeat(129) }, 'invalid_scope'],
    [{ scopes: Array.from({ length: 33 }, (_, i) => 's' + i).join(' ') }, 'invalid_scope'],
    [{ secret: 'cs\nx' }, 'generic_secret'],
  ];
  const base = GENERIC['authorize-endpoint'];
  for (const endpoint of ['', '/authorize', 'http://id.example.test/authorize', 'http://localhost/authorize', 'https:///authorize',
    'https://u:p@id.example.test/authorize', 'https://@id.example.test/authorize', base + '#', base + '#x', base + '?a=1#', base + '/%zz', base + '/%4',
    base + '/a b', base + '\\x', base + '\n', base + '\x00', pad(base + '?a=', 4097)]) {
    cases.push([{ 'authorize-endpoint': endpoint }, 'invalid_authorize_endpoint']);
  }
  await assertRefused(cases);
});

test('generic form sends accepted authorize parameters verbatim, including repeats', async () => {
  const base = GENERIC['authorize-endpoint'];
  const pairs = [
    ['resource=a&resource=b', 'audience=x&audience=y'],
    ['a+b=1', 'a%2Bb=2'],
    ['State=1&nonce=2', 'SCOPE=1&response_mode=query'],
    ['q=%ED%95%9C', 'access_type=offline&note=a+b%20c%3B'],
    ['', pad('a=', 4096)],
    [pad('a=', 4096 - base.length - 1), ''],
  ];
  for (const [query, extra] of pairs) {
    const endpoint = query ? base + '?' + query : base;
    const h = await genericForm({ ['POST ' + START]: { data: genericFlow() }, 'POST /oauth/cancel': { data: {} } },
      { fields: { 'authorize-endpoint': endpoint, 'extra-authorize-params': extra } });
    await startGeneric(h);
    assert.deepEqual(alerts(h), []);
    const [body] = starts(h);
    assert.equal(body.authorize_endpoint, endpoint);
    assert.equal(body.extra_authorize_params, extra || undefined);
    h.ctrl.close();
  }
});

test('switching methods carries no secret, client field or plaintext opt-in into or out of generic', async () => {
  const h = harness({
    'POST /registrations': regOnce(['n1'], {}),
    ['POST ' + START]: { data: genericFlow() },
    'POST /oauth/cancel': { data: {} },
  });
  await h.ctrl.open({ entry: 'settings', target_url: 'http://10.0.0.5/api' });
  toggle(byHa(h.root(), 'optin'));
  click(byHa(h.root(), 'method-oauth2_client_credentials'));
  fill(h, { 'token-endpoint': 'https://old.example.test/token', 'client-id': 'old-client', scopes: 'old' });
  const oldSecret = secretEl(h.root(), 'client_secret');
  type(oldSecret, 'cc-OLD');

  click(byHa(h.root(), 'method-generic'), false);
  assert.equal(h.ctrl.state().method, 'oauth2_client_credentials', 'a synthetic switch is ignored');
  click(byHa(h.root(), 'method-generic'));
  assert.equal(oldSecret.value, '');
  for (const name of ['token-endpoint', 'client-id', 'scopes', 'authorize-endpoint', 'extra-authorize-params']) assert.equal(byHa(h.root(), name).value, '', name);
  assert.equal(genericSecret(h).value, '');
  assert.equal(byHa(h.root(), 'optin'), null, 'no plaintext consent for generic');
  assert.equal(M.buildProfile(h.ctrl.state()).allow_http_plaintext, undefined);
  fill(h, { ...GENERIC, url: 'http://10.0.0.5/api' });
  await startGeneric(h);
  assert.ok(errorShown(h, 'https_required'), 'the earlier opt-in does not apply');

  const typed = genericSecret(h);
  type(typed, 'cs-TYPED');
  click(byHa(h.root(), 'method-bearer'));
  assert.equal(typed.value, '');
  assert.equal(byHa(h.root(), 'optin').checked, false, 'plaintext needs a new opt-in');
  assert.equal(secretEl(h.root(), 'value').value, '');
  assert.equal(byHa(h.root(), 'save').disabled, true);
  type(secretEl(h.root(), 'value'), 'tok-BEARER');
  click(byHa(h.root(), 'method-generic'));
  fill(h, GENERIC);
  await startGeneric(h);
  assert.equal(starts(h).length, 1);
  assert.equal('client_secret' in starts(h)[0], false);
  assert.ok(!/cc-OLD|cs-TYPED|tok-BEARER|old-client/.test(JSON.stringify(h.calls)));
  h.ctrl.close();
});

test('generic re-login locks the stored bindings and re-collects scopes and authorize inputs', async () => {
  const flow = genericFlow({ slot_id: GENERIC_SLOT.id, scopes: ['read', 'upload'] });
  const h = await genericForm({
    ['POST ' + START]: { data: flow },
    'GET /oauth/flows/g1': { data: { ...flow, status: 'authorized' } },
    'POST /save': { data: { slot: GENERIC_SLOT } },
  }, { existing: GENERIC_SLOT, fields: { 'authorize-endpoint': '' } });
  assert.deepEqual(h.calls[0].body, { slot_id: GENERIC_SLOT.id });
  assert.equal(byHa(h.root(), 'method-generic').getAttribute('aria-checked'), 'true');
  for (const key of M.METHOD_KEYS.filter((k) => k !== 'generic')) assert.equal(byHa(h.root(), 'method-' + key).disabled, true, key);
  for (const [name, stored] of [['url', GENERIC.url], ['token-endpoint', GENERIC['token-endpoint']], ['client-id', 'app-1']]) {
    const input = byHa(h.root(), name);
    assert.deepEqual([input.value, input.readOnly], [stored, true], name);
    type(input, 'https://evil.example/');
    assert.equal(input.value, stored, name);
  }
  assert.equal(byHa(h.root(), 'optin'), null);
  assert.equal(byHa(h.root(), 'save').disabled, false, 'metadata alone can be saved');

  // Sign-in inputs never get dropped by a metadata-only Save.
  for (const [name, value, reset] of [['scopes', 'read upload', 'read'], ['authorize-endpoint', GENERIC['authorize-endpoint'], ''], ['extra-authorize-params', 'a=1', '']]) {
    type(byHa(h.root(), name), value);
    assert.equal(byHa(h.root(), 'save').disabled, true, name);
    type(byHa(h.root(), name), reset);
    assert.equal(byHa(h.root(), 'save').disabled, false, name);
  }
  fill(h, { scopes: 'read upload', 'authorize-endpoint': GENERIC['authorize-endpoint'] });

  // Opening the same slot again keeps the form in progress.
  assert.equal(await h.ctrl.open({ entry: 'settings', slot_id: GENERIC_SLOT.id, rotate: true }), true);
  assert.equal(h.count('POST', '/registrations'), 1);
  assert.equal(byHa(h.root(), 'scopes').value, 'read upload');

  await startGeneric(h);
  assert.deepEqual(starts(h), [{
    nonce: 'n1', slot_id: GENERIC_SLOT.id, provider: 'generic', target_url: GENERIC.url, token_endpoint: GENERIC['token-endpoint'],
    authorize_endpoint: GENERIC['authorize-endpoint'], client_id: 'app-1', scopes: ['read', 'upload'],
  }]);
  await pollGeneric(h, (f) => f.flow.status === 'authorized');
  click(byHa(h.root(), 'save'));
  await waitUntil('saved', () => !h.ctrl.isOpen());
  assert.deepEqual(h.calls.find((c) => c.path === '/save').body, {
    nonce: 'n2', slot_id: GENERIC_SLOT.id, oauth_flow_id: 'g1', profile: { slot: 'video', visibility: 'explicit-grant' },
  });

  // The authorize endpoint is not stored, so a new form asks for it again.
  await h.ctrl.open({ entry: 'settings', slot_id: GENERIC_SLOT.id, rotate: true });
  assert.equal(byHa(h.root(), 'authorize-endpoint').value, '');
  assert.equal(byHa(h.root(), 'scopes').value, 'read');
  assertKnownKeys(h);
  h.ctrl.close();
});

test('generic metadata edit keeps the stored credential; changed bindings never start or save', async () => {
  const h = await genericForm({ 'POST /save': { data: { slot: GENERIC_SLOT } } }, { existing: GENERIC_SLOT, fields: { 'authorize-endpoint': '', alias: 'vid' } });
  click(byHa(h.root(), 'save'));
  await waitUntil('metadata saved', () => !h.ctrl.isOpen());
  assert.deepEqual(h.calls.find((c) => c.path === '/save').body, {
    nonce: 'n1', slot_id: GENERIC_SLOT.id, profile: { ...GENERIC_SLOT, alias: 'vid' }, keep_secret: true,
  });

  for (const field of ['url', 'tokenEndpoint', 'clientId']) {
    const bad = await genericForm({}, { existing: GENERIC_SLOT });
    bad.ctrl.state()[field] += 'x';
    await startGeneric(bad);
    assert.ok(errorShown(bad, 'locked_field'), field);
    assert.equal(byHa(bad.root(), 'save').disabled, true, field);
    assert.equal(bad.count('POST', START), 0, field);
    bad.ctrl.close();
  }
});

test('a confidential re-login without its secret shows the provider refusal and saves nothing', async () => {
  const flow = genericFlow({ slot_id: GENERIC_SLOT.id, scopes: ['read'] });
  const h = await genericForm({
    ['POST ' + START]: { data: flow },
    'GET /oauth/flows/g1': [{ data: { ...flow, status: 'authorized' } }, { data: { ...flow, status: 'failed', error: 'save_failed' } }],
    'POST /save': { status: 502, data: { error: 'provider_refused' } },
  }, { existing: GENERIC_SLOT });
  assert.equal(genericSecret(h).value, '');
  await startGeneric(h);
  assert.equal('client_secret' in starts(h)[0], false, 'a stored secret is not implied');
  await pollGeneric(h, (f) => f.flow.status === 'authorized');
  click(byHa(h.root(), 'save'));
  await waitUntil('failed flow cleared', () => !h.ctrl.state().busy && h.ctrl.state().forge.flow === null);
  assert.equal(h.ctrl.isOpen(), true);
  assert.deepEqual(alerts(h), [M.errorKey('provider_refused') + '|provider_refused']);
  assert.deepEqual(h.events, [], 'nothing is announced as saved');
  assert.equal(byHa(h.root(), 'save').disabled, true, 'the old credential is not saved as if signed in');
  assert.equal(h.count('POST', '/save'), 1);
  assert.equal(byHa(h.root(), 'flow-start').disabled, false, 'the owner can retry');
  assert.equal(genericSecret(h).readOnly, false);
  assertKnownKeys(h);
  h.ctrl.close();
});

test('a provider denial during generic sign-in is visible and unlocks the form', async () => {
  const h = await genericForm({
    ['POST ' + START]: { data: genericFlow() },
    'GET /oauth/flows/g1': { data: genericFlow({ status: 'denied', error: 'access_denied' }) },
  });
  await startGeneric(h);
  await pollGeneric(h, (f) => f.flow === null);
  assert.ok(errorShown(h, 'access_denied'));
  assert.equal(byHa(h.root(), 'authorize-endpoint').readOnly, false);
  assert.equal(byHa(h.root(), 'save').disabled, true);
  h.ctrl.close();
});

test('a slot changed between generic attempts needs a new review and a new secret', async () => {
  let mints = 0;
  const h = await genericForm({
    'POST /registrations': () => ({ data: { nonce: 'n' + ++mints, existing: mints === 1 ? GENERIC_SLOT : { ...GENERIC_SLOT, client_id: 'app-2' } } }),
    ['POST ' + START]: { status: 503, data: { error: 'unavailable' } },
  }, { existing: GENERIC_SLOT });
  await startGeneric(h);
  const typed = genericSecret(h);
  type(typed, 'cs-REVIEW');
  click(byHa(h.root(), 'flow-start'));
  await waitUntil('re-review shown', () => errorShown(h, 'stale_review'));
  assert.equal(h.count('POST', START), 1, 'nothing is sent to the changed binding');
  assert.equal(typed.value, '');
  assert.equal(genericSecret(h).value, '');
  assert.equal(byHa(h.root(), 'client-id').value, 'app-2');
  h.ctrl.close();
});

test('generic is offered for new Settings slots and generic edits only', async () => {
  const offered = async (opts, reg) => {
    const h = harness({ 'POST /registrations': regOnce(['n1'], reg) });
    await h.ctrl.open(opts);
    assert.ok(byHa(h.root(), 'save'), 'the form is shown');
    const button = byHa(h.root(), 'method-generic');
    const secret = genericSecret(h);
    h.ctrl.close();
    return { button: !!button, secret: !!secret };
  };
  const yes = { button: true, secret: false };
  const no = { button: false, secret: false };
  assert.deepEqual(await offered({ entry: 'settings' }, {}), yes);
  assert.deepEqual(await offered({ entry: 'settings', forge: 'github' }, {}), yes);
  assert.deepEqual(await offered({ entry: 'forge', forge: 'gitlab' }, {}), no);
  for (const auth_method of ['bearer', 'oauth2_pkce']) {
    const recipe = { ...LEAD_REQUEST.recipe, auth_method };
    assert.deepEqual(await offered({ request_id: 'req-1' }, { request: { ...LEAD_REQUEST, recipe } }), no, 'lead ' + auth_method);
    assert.deepEqual(await offered({ request_id: 'req-1', entry: 'settings' },
      { request: { ...LEAD_REQUEST, recipe: { ...recipe, target_slot_id: GENERIC_SLOT.id } }, existing: GENERIC_SLOT }), no, 'lead mutation ' + auth_method);
  }
  const gitlab = { git_host: 'gitlab.com', api_host: 'gitlab.com', target_url: 'https://gitlab.com/api/v4' };
  for (const existing of [
    linkedSlot,
    { ...GENERIC_SLOT, linked_provider: 'openrouter' },
    { ...linkProfile, id: 'bearer' },
    { ...GENERIC_SLOT, auth_method: 'oauth2_client_credentials' },
    { ...GENERIC_SLOT, ...gitlab },
    { ...GENERIC_SLOT, ...gitlab, auth_method: 'oauth2_device' },
  ]) {
    assert.deepEqual(await offered({ entry: 'settings', slot_id: existing.id }, { existing }), no, JSON.stringify(existing));
  }
  assert.deepEqual(await offered({ entry: 'settings', slot_id: 'gone' }, {}), no, 'an edit without its stored slot');
});

test('closing during a pending generic start wipes the secret and cancels the late flow only', async () => {
  for (const reply of [{ data: genericFlow() }, { status: 400, data: { error: 'invalid_profile' } }]) {
    const start = Promise.withResolvers();
    const h = await genericForm({
      ['POST ' + START]: () => start.promise,
      'POST /oauth/cancel': { data: {} },
    }, { fields: { secret: 'cs-CLOSE' } });
    const secret = genericSecret(h);
    click(byHa(h.root(), 'flow-start'));
    await waitUntil('start sent', () => h.count('POST', START) === 1);
    assert.equal(byHa(h.root(), 'flow-start').disabled, true, 'no second start');
    assert.equal(byHa(h.root(), 'authorize-endpoint').readOnly, true);
    assert.equal(secret.value, '');
    click(byHa(h.root(), 'cancel'));
    assert.equal(h.ctrl.isOpen(), false);
    assert.equal(h.count('POST', '/oauth/cancel'), 0, 'the flow ID is not known yet');

    // A form opened meanwhile must not adopt the late flow.
    await h.ctrl.open({ entry: 'settings' });
    start.resolve(reply);
    if (reply.data.flow_id) await waitUntil('late flow cancelled', () => h.count('POST', '/oauth/cancel') === 1);
    else await new Promise(setImmediate); // the reply only runs microtasks
    assert.deepEqual(h.calls.filter((c) => c.path === '/oauth/cancel').map((c) => c.body), reply.data.flow_id ? [{ flow_id: 'g1' }] : []);
    assert.equal(h.ctrl.state().forge.flow, null);
    assert.deepEqual(alerts(h), []);
    assert.equal(h.timers.filter((t) => t.ms === 2000).length, 0, 'the late flow is not polled');
    h.ctrl.close();
  }
});
