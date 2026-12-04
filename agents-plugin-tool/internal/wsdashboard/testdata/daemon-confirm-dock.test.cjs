const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

// A tiny DOM: just what dashboard-daemon-confirm.js touches.
function matchSel(node, sel) {
  if (!node || !sel) return false;
  if (sel[0] === '.') return node.cls.split(/\s+/).includes(sel.slice(1));
  if (sel[0] === '[') {
    const m = /^\[([^=\]]+)(?:="([^"]*)")?\]$/.exec(sel);
    if (!m) return false;
    if (!(m[1] in node.attrs)) return false;
    return m[2] === undefined ? true : node.attrs[m[1]] === m[2];
  }
  return node.tag === sel;
}

class Node_ {
  constructor(tag, ownerDoc) {
    this.tag = tag;
    this.ownerDocument = ownerDoc || null;
    this.parentNode = null;
    this.kids = [];
    this.attrs = {};
    this.cls = '';
    this.rect = null;
    this.hidden = false;
    this.text = '';
    this.handlers = {};
    this.style = { props: {}, setProperty(k, v) { this.props[k] = v; }, removeProperty(k) { delete this.props[k]; } };
  }
  get firstChild() { return this.kids[0] || null; }
  get nextSibling() { const i = this.parentNode ? this.parentNode.kids.indexOf(this) : -1; return i >= 0 ? this.parentNode.kids[i + 1] || null : null; }
  get className() { return this.cls; } set className(v) { this.cls = v; }
  get classList() { const s = this; return { contains: c => s.cls.split(/\s+/).includes(c), add: c => { s.cls = (s.cls + ' ' + c).trim(); }, remove: c => { s.cls = s.cls.split(/\s+/).filter(x => x && x !== c).join(' '); } }; }
  get textContent() { return this.kids.length ? this.text + this.kids.map(k => k.textContent).join('') : this.text; }
  set textContent(v) { this.kids.forEach(k => { k.parentNode = null; }); this.kids = []; this.text = String(v); }
  setAttribute(k, v) { this.attrs[k] = String(v); } getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  hasAttribute(k) { return k in this.attrs; } removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(t, f) { this.handlers[t] = f; }
  removeEventListener(t, f) { if (!f || this.handlers[t] === f) delete this.handlers[t]; }
  getBoundingClientRect() { const r = this.rect || { left: 0, top: 0, width: 0, height: 0 }; return { ...r, right: r.left + r.width, bottom: r.top + r.height }; }
  detach(n) { if (n.parentNode) { n.parentNode.kids.splice(n.parentNode.kids.indexOf(n), 1); n.parentNode = null; } }
  insertBefore(n, ref) { ops.push({ op: 'move', node: n }); this.detach(n); const i = ref ? this.kids.indexOf(ref) : -1; if (i < 0) this.kids.push(n); else this.kids.splice(i, 0, n); n.parentNode = this; return n; }
  appendChild(n) { return this.insertBefore(n, null); }
  append(...ns) { ns.forEach(n => this.appendChild(n)); }
  removeChild(n) { ops.push({ op: 'remove', node: n }); this.detach(n); return n; }
  replaceChildren(...ns) { this.kids.forEach(k => { k.parentNode = null; }); this.kids = []; this.append(...ns); }
  contains(n) { for (let x = n; x; x = x.parentNode) if (x === this) return true; return false; }
  closest(sel) { for (let x = this; x; x = x.parentNode) if (matchSel(x, sel)) return x; return null; }
  querySelector(sel) {
    const walk = n => { for (const k of n.kids) { if (matchSel(k, sel)) return k; const d = walk(k); if (d) return d; } return null; };
    return walk(this);
  }
  querySelectorAll(sel) {
    const out = [];
    const walk = n => n.kids.forEach(k => { if (matchSel(k, sel)) out.push(k); walk(k); });
    walk(this);
    out.forEach(b => { if (b.tag === 'button') b.disabled = b.disabled || false; });
    out.forEach = Array.prototype.forEach;
    return out;
  }
}
let ops = [];

function load(opts = {}) {
  ops = [];
  let nowMs = opts.nowMs || 1700000000000;
  const FakeDate = { now: () => nowMs };
  const listeners = { doc: 0, win: 0 }, docHandlers = {}, observers = [], reg = {};
  const doc = new Node_('document');
  const body = new Node_('body', doc), dwrap = new Node_('div', doc), banner = new Node_('section', doc);
  banner.hidden = true;
  body.append(dwrap); dwrap.append(banner);
  Object.assign(doc, {
    body, activeElement: null,
    createElement: t => new Node_(t, doc),
    createComment: () => new Node_('#comment', doc),
    createTextNode: s => { const n = new Node_('#text', doc); n.text = String(s); return n; },
    getElementById: id => reg[id] || null,
    querySelector: sel => (sel === 'section[data-daemon-confirm]' ? banner : reg[sel] || null),
    addEventListener(t, f) { listeners.doc++; (docHandlers[t] = docHandlers[t] || new Set()).add(f); },
    removeEventListener(t, f) { listeners.doc--; if (docHandlers[t]) docHandlers[t].delete(f); }
  });
  const dispatchDoc = (t, ev) => { for (const f of [...(docHandlers[t] || [])]) f(ev); };
  const window = { innerWidth: 1280, innerHeight: 800, addEventListener() { listeners.win++; }, removeEventListener() { listeners.win--; } };
  class MO { constructor(f) { this.f = f; this.on = false; this.targets = []; observers.push(this); } observe(t) { this.on = true; this.targets.push(t); } disconnect() { this.on = false; this.targets = []; } }
  class RO extends MO { }
  const posts = [], gets = [], timers = new Map();
  let tid = 0;
  const defaultFetch = (url, init) => {
    if (!init || !init.method || init.method === 'GET') {
      gets.push({ url });
      const resp = opts.getResponse || { ok: true, grants: [] };
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve(resp) });
    }
    posts.push({ url, body: JSON.parse(init.body) });
    if (opts.postResponse) {
      const r = typeof opts.postResponse === 'function' ? opts.postResponse(url, JSON.parse(init.body)) : opts.postResponse;
      return Promise.resolve(r);
    }
    return Promise.resolve({ ok: true, status: 200 });
  };
  const ctx = vm.createContext({
    window, MutationObserver: MO, ResizeObserver: RO, Date: FakeDate, Math, Number, String, JSON, Error, Array, RegExp, Object, Boolean,
    setInterval: fn => { const id = ++tid; timers.set(id, fn); return id; },
    clearInterval: id => timers.delete(id),
    fetch: defaultFetch
  });
  const root = new Node_('html', doc);
  const fn = vm.runInContext(
    '(function(doc, root, wsT, daemonTabId){' +
    readAssetSource('wsdashboard', 'dashboard-daemon-confirm.js') +
    '\nreturn {show: showDaemonConfirm, clear: clearDaemonConfirm, setGrants: setDaemonGrants, refreshGrants: refreshDaemonGrants, clearGrants: clearDaemonGrants};})',
    ctx
  );
  const api = fn(doc, root, (k, n) => k + (n === undefined ? '' : ':' + n), 'tab-1');

  const popup = new Node_('section', doc);
  popup.className = 'ws-cm-popup is-closed'; popup.attrs['aria-hidden'] = 'true';
  const iframe = new Node_('iframe', doc);
  const wrap = new Node_('div', doc); wrap.className = 'ws-cm-brain-wrap'; wrap.append(iframe);
  popup.append(wrap); body.append(popup);
  reg['companion-messenger'] = popup;
  ops = [];
  const setOpen = open => {
    popup.cls = open ? 'ws-cm-popup' : 'ws-cm-popup is-closed';
    popup.attrs['aria-hidden'] = open ? 'false' : 'true';
    popup.rect = open ? { left: 800, top: 200, width: 360, height: 540 } : null;
    observers.filter(o => o.on && o.constructor === MO).forEach(o => o.f());
  };
  const convo = new Node_('div', doc);
  const setPane = (on, width = 500) => {
    delete reg.convo;
    if (on) { convo.rect = { left: 10, top: 60, width, height: 560 }; reg.convo = convo; }
    observers.filter(o => o.on && o.constructor === MO).forEach(o => o.f());
  };
  const fire = () => observers.filter(o => o.on).forEach(o => o.f());
  const mo = () => observers.find(o => o.on && o.constructor === MO);
  const ro = () => observers.find(o => o.on && o.constructor === RO);
  const mkFrame = (name, rect, withBadges = false) => {
    const f = new Node_('iframe', doc);
    const fdoc = {
      frameListeners: {},
      createElement: t => new Node_(t, fdoc),
      createTextNode: s => { const n = new Node_('#text', fdoc); n.text = String(s); return n; },
      addEventListener(t, fn) { (this.frameListeners[t] = this.frameListeners[t] || new Set()).add(fn); },
      removeEventListener(t, fn) { if (this.frameListeners[t]) this.frameListeners[t].delete(fn); }
    };
    const fconvo = new Node_('div', fdoc), grid = new Node_('main', fdoc);
    let cbadges = null, sbwrap = null;
    if (withBadges) {
      cbadges = new Node_('div', fdoc); cbadges.className = 'cbadges';
      sbwrap = new Node_('span', fdoc); sbwrap.className = 'sbwrap';
      const sbadge = new Node_('button', fdoc); sbadge.className = 'sbadge';
      sbwrap.append(sbadge);
      cbadges.append(sbwrap);
    }
    f.rect = rect; fconvo.rect = { left: 0, top: 0, width: rect.width, height: rect.height };
    fdoc.getElementById = id => (id === 'convo' ? fconvo : id === 'grid' ? grid : null);
    fdoc.querySelector = sel => ((sel === '.composer > .cbadges' || sel === '.cbadges') ? cbadges : null);
    f.contentDocument = fdoc;
    return { name, f, fdoc, convo: fconvo, grid, cbadges, sbwrap };
  };
  const useFrame = fr => { if (fr) reg['.frames .sframe.on'] = fr.f; else delete reg['.frames .sframe.on']; fire(); };
  const ev = { request_id: 'r1', nonce: 'n0nce-1234', tab_id: 'tab-1', summary: 'POST /x', expires_in_ms: 60000 };
  const where = () => banner.parentNode === popup ? 'messenger' : banner.parentNode?.className === 'dc-pane-host' ? 'pane' : banner.parentNode === dwrap ? 'shell' : 'lost';
  const active = () => observers.filter(o => o.on).length;
  const advanceTime = ms => { nowMs += ms; for (const fn of [...timers.values()]) fn(); };
  const timerIds = () => [...timers.keys()];
  return {
    api, doc, banner, dwrap, popup, iframe, wrap, root, body, reg,
    fire, mo, ro, mkFrame, useFrame, convo, setOpen, setPane, ev, where,
    active, listeners, posts, gets, timers, timerIds, advanceTime, dispatchDoc,
    getNow: () => nowMs
  };
}

test('opens inline after the Brain wrap: one card, no shell slot, iframe untouched', () => {
  const t = load();
  t.setOpen(true);
  t.api.show(t.ev);
  assert.equal(t.where(), 'messenger');
  assert.equal(t.popup.kids[t.popup.kids.indexOf(t.banner) - 1], t.wrap, 'docked directly after the Brain wrap');
  assert.equal(t.banner.getAttribute('data-dc-dock'), 'messenger');
  assert.equal(t.root.hasAttribute('data-daemon-confirm'), false, 'no top-level slot reservation');
  assert.equal(t.body.kids.filter(k => k.className === 'dc-pane-host').length, 0);
  assert.equal(t.iframe.parentNode.className, 'ws-cm-brain-wrap');
  assert.equal(ops.some(o => o.node === t.iframe), false, 'the Brain iframe is never moved');
});

test('close/reopen mid-confirmation hands the same live card shell <-> messenger <-> pane', () => {
  const t = load();
  t.setOpen(true);
  t.api.show(t.ev);
  const timerBefore = t.timerIds();
  t.setOpen(false);
  assert.equal(t.where(), 'shell', 'no pane: falls back to the top-level slot');
  assert.equal(t.root.hasAttribute('data-daemon-confirm'), true);
  assert.equal(t.banner.hasAttribute('data-dc-dock'), false);
  assert.equal(t.banner.getAttribute('data-request-id'), 'r1');
  t.setPane(true);
  assert.equal(t.where(), 'pane');
  assert.equal(t.root.hasAttribute('data-daemon-confirm'), false);
  assert.match(t.banner.parentNode.style.width, /500px/);
  t.setOpen(true);
  assert.equal(t.where(), 'messenger', 'an open messenger outranks the pane');
  assert.equal(t.body.kids.filter(k => k.className === 'dc-pane-host').length, 0, 'pane host dropped');
  t.setOpen(false);
  assert.equal(t.where(), 'pane');
  assert.deepEqual(t.timerIds(), timerBefore, 'the same countdown interval survives every move');
  assert.equal(ops.some(o => o.node === t.iframe), false);
});

test('clearing disconnects every observer and listener and restores the shell slot', () => {
  const t = load();
  t.setOpen(true); t.setPane(true);
  assert.equal(t.active(), 0, 'nothing is observed before a confirmation');
  t.api.show(t.ev);
  assert.ok(t.active() > 0 && t.listeners.doc > 0 && t.listeners.win > 0);
  t.api.clear('r1');
  assert.equal(t.active(), 0, 'all observers disconnected');
  assert.equal(t.listeners.doc, 0); assert.equal(t.listeners.win, 0);
  assert.equal(t.timers.size, 0);
  assert.equal(t.banner.hidden, true);
  assert.equal(t.where(), 'shell');
  assert.equal(t.dwrap.kids.some(k => k.tag === '#comment'), false, 'placeholder removed');
  assert.equal(t.root.hasAttribute('data-daemon-confirm'), false);
});

test('only trusted clicks POST the exact reply, 409 is idempotent, and the card clears', async () => {
  const t = load();
  t.setOpen(true);
  t.api.show(t.ev);
  const approve = t.banner.querySelectorAll('button')[0];
  approve.handlers.click({ isTrusted: false });
  assert.equal(t.posts.length, 0, 'synthetic click ignored');
  approve.handlers.click({ isTrusted: true });
  assert.deepEqual(t.posts, [{ url: '/api/daemon/bridge-reply', body: { request_id: 'r1', nonce: 'n0nce-1234', tab_id: 'tab-1', decision: 'approve' } }]);
  await new Promise(r => setImmediate(r));
  assert.equal(t.banner.hidden, true, 'cleared after the reply');
  assert.equal(t.active(), 0);
});

test('switching session frames re-targets the pane ResizeObserver by element reference', () => {
  const t = load();
  const a = t.mkFrame('A', { left: 300, top: 50, width: 700, height: 600 }), b = t.mkFrame('B', { left: 320, top: 60, width: 640, height: 560 });
  t.useFrame(a);
  t.api.show(t.ev);
  assert.equal(t.where(), 'pane');
  assert.deepEqual(t.ro().targets, [a.convo, a.f]);
  assert.equal(t.banner.parentNode.style.left, '300px');
  t.useFrame(b);
  assert.deepEqual(t.ro().targets, [b.convo, b.f], 'observer follows session B (stringified elements would compare equal)');
  assert.equal(t.banner.parentNode.style.left, '320px');
  assert.match(t.banner.parentNode.style.width, /640px/);
  t.useFrame(null);
  assert.equal(t.where(), 'shell');
  assert.equal(t.banner.parentNode.attrs['data-ws-dom-exclude'], undefined);
});

test('pane host is excluded from DOM snapshots and clamps to a standalone composer', () => {
  const t = load();
  t.setPane(true);
  const comp = new Node_('div'); comp.rect = { left: 10, top: 400, width: 500, height: 100 };
  t.reg['.composer, .ccomp'] = comp;
  t.api.show(t.ev);
  const host = t.banner.parentNode;
  assert.equal(host.className, 'dc-pane-host');
  assert.equal(host.getAttribute('data-ws-dom-exclude'), '1');
  assert.match(host.style.height, /340px/, 'bottom clamped to the composer top (400 - 60)');
});

test('a disposed messenger re-hosts the card; body, messenger and root are observed together', () => {
  const t = load();
  t.setOpen(true);
  t.api.show(t.ev);
  assert.equal(t.where(), 'messenger');
  const tg = t.mo().targets;
  assert.ok(tg.includes(t.body) && tg.includes(t.popup) && tg.includes(t.root), 'body + messenger + root observed');
  t.popup.parentNode.removeChild(t.popup); delete t.reg['companion-messenger'];
  t.fire();
  assert.equal(t.where(), 'shell', 'no pane: the shell slot, never a detached popup');
  assert.equal(t.root.hasAttribute('data-daemon-confirm'), true);
  assert.ok(!t.mo().targets.includes(t.popup), 'disposed messenger no longer observed');
  t.setPane(true);
  assert.equal(t.where(), 'pane');
  assert.equal(t.banner.getAttribute('data-request-id'), 'r1');
});

test('an in-frame popover or modal dim lifts .frames: the card falls back to the shell slot', () => {
  const t = load();
  t.setPane(true);
  t.api.show(t.ev);
  assert.equal(t.where(), 'pane');
  for (const flag of ['data-fpopover', 'data-fdim']) {
    t.root.setAttribute(flag, ''); t.fire();
    assert.equal(t.where(), 'shell', flag);
    assert.equal(t.root.hasAttribute('data-daemon-confirm'), true);
    t.root.removeAttribute(flag); t.fire();
    assert.equal(t.where(), 'pane', flag + ' cleared');
  }
  t.setOpen(true); t.root.setAttribute('data-fdim', ''); t.fire();
  assert.equal(t.where(), 'messenger', 'an open messenger keeps priority');
});

test('an in-frame tab switch (files <-> convo) re-hosts the card', () => {
  const t = load();
  const a = t.mkFrame('A', { left: 300, top: 50, width: 700, height: 600 });
  t.useFrame(a);
  t.api.show(t.ev);
  assert.equal(t.where(), 'pane');
  assert.ok(t.mo().targets.includes(a.grid), 'the frame #grid tab attributes are observed');
  a.convo.rect = null; t.fire();
  assert.equal(t.where(), 'shell', '#convo hidden by the files tab');
  a.convo.rect = { left: 0, top: 0, width: 700, height: 600 }; t.fire();
  assert.equal(t.where(), 'pane');
  t.api.clear('r1');
  assert.equal(t.active(), 0);
});

test('a conversation-gallery page switch re-hosts the card although #convo keeps its geometry', () => {
  const t = load();
  const a = t.mkFrame('A', { left: 300, top: 50, width: 700, height: 600 });
  // Page 0 (#convo-shell) is hidden by visibility, so #convo keeps its box.
  const froot = new Node_('html', a.fdoc), gal = new Node_('div', a.fdoc), shell = new Node_('div', a.fdoc);
  gal.append(shell); shell.append(a.convo);
  a.fdoc.documentElement = froot;
  const byId = a.fdoc.getElementById;
  a.fdoc.getElementById = id => (id === 'conv-gal' ? gal : byId(id));
  t.useFrame(a);
  t.api.show(t.ev);
  assert.equal(t.where(), 'pane');
  assert.ok(t.mo().targets.includes(gal), 'the frame gallery page attribute is observed');
  shell.setAttribute('data-cv-off', ''); t.fire();
  assert.equal(t.where(), 'shell', 'Page 0 behind a user tab is not a pane');
  froot.setAttribute('data-compact', '1'); t.fire();
  assert.equal(t.where(), 'pane', 'Brain compact keeps Page 0 shown');
  froot.removeAttribute('data-compact'); shell.removeAttribute('data-cv-off'); t.fire();
  assert.equal(t.where(), 'pane');
  t.api.clear('r1');
  assert.equal(t.active(), 0);
});

test('docked controls stay pinned: copy scrolls, buttons never shrink', () => {
  const css = readAssetSource('wsdashboard', 'dashboard-daemon-confirm.css');
  assert.match(css, /\.daemon-confirm-banner\[data-dc-dock\] \.daemon-confirm-copy \{[^}]*overflow: hidden auto/);
  assert.match(css, /\.daemon-confirm-banner\[data-dc-dock\] \.daemon-confirm-controls \{[^}]*flex: none/);
  assert.match(css, /html:root \.daemon-confirm-banner\[data-dc-dock\] \{[^}]*overflow: hidden;/);
});

test('cold start without a messenger or #grid still observes, then docks when the messenger mounts', () => {
  const t = load();
  t.popup.parentNode.removeChild(t.popup); delete t.reg['companion-messenger'];
  t.api.show(t.ev);
  assert.equal(t.where(), 'shell');
  const tg = t.mo().targets;
  assert.ok(tg.includes(t.body) && tg.includes(t.root), 'body + root observed even with no messenger and no grid');
  t.body.append(t.popup); t.reg['companion-messenger'] = t.popup;
  t.setOpen(true);
  assert.equal(t.where(), 'messenger', 'mounting and opening mid-confirmation docks inline');
  assert.ok(t.mo().targets.includes(t.popup));
  t.api.clear('r1');
  assert.equal(t.active(), 0);
  t.api.show({ ...t.ev, request_id: 'r2' });
  assert.ok(t.mo().targets.includes(t.body), 'a second confirmation re-binds from the reset state');
});

// --- Phase 2 Leaf 2A tests: timed presets, bundle mode, queue badge, narrow dock, grants & revoke ---

test('single mode renders 1x/5m/15m presets, caller_label, dynamic +N queue badge, and exact ttl_sec payloads', async () => {
  const t = load();
  t.setPane(true, 520);
  t.api.show({
    request_id: 'r1', nonce: 'n1', tab_id: 'tab-1',
    mode: 'single', caller_session_id: 'sess-a', caller_label: 'Lead Alpha',
    tool: 'daemon.curl', kind: 'curl', method: 'POST', path: '/api/items',
    scope: 'daemon.curl:POST:/api/items', summary: 'Create item', expires_in_ms: 45000
  });
  assert.equal(t.banner.getAttribute('data-dc-mode'), 'single');
  assert.equal(t.banner.getAttribute('data-ws-dom-exclude'), '1');
  assert.equal(t.banner.querySelector('.dc-caller-badge').textContent, 'Lead Alpha');
  assert.equal(t.banner.querySelector('.dc-kind-dot').getAttribute('data-kind'), 'curl');
  assert.equal(t.banner.querySelector('.dc-queue-badge'), null);

  // Queue two more items without rebuilding the active card's header node
  const hdRef = t.banner.querySelector('.daemon-confirm-hd');
  t.api.show({ request_id: 'r2', nonce: 'n2', tab_id: 'tab-1', summary: 'Second', expires_in_ms: 60000 });
  assert.equal(t.banner.querySelector('.daemon-confirm-hd'), hdRef, 'active card not rebuilt on queue push');
  assert.equal(t.banner.querySelector('.dc-queue-badge').textContent, 'js.dc.confirm.queued:1');
  t.api.show({ request_id: 'r3', nonce: 'n3', tab_id: 'tab-1', summary: 'Third', expires_in_ms: 60000 });
  assert.equal(t.banner.querySelector('.dc-queue-badge').textContent, 'js.dc.confirm.queued:2');
  t.api.clear('r2');
  assert.equal(t.banner.querySelector('.dc-queue-badge').textContent, 'js.dc.confirm.queued:1');

  const btn5m = t.banner.querySelector('[data-ttl-sec="300"]');
  const btn15m = t.banner.querySelector('[data-ttl-sec="900"]');
  assert.ok(btn5m && btn15m, '5m and 15m preset buttons present');
  assert.equal(btn5m.textContent, 'js.dc.confirm.ttl_preset:5');
  assert.equal(btn15m.textContent, 'js.dc.confirm.ttl_preset:15');

  // Synthetic click rejected
  btn5m.handlers.click({ isTrusted: false });
  btn15m.handlers.click({ isTrusted: false });
  assert.equal(t.posts.length, 0);

  // Trusted 5m click posts ttl_sec: 300 and advances to r3
  btn5m.handlers.click({ isTrusted: true });
  assert.deepEqual(t.posts, [{
    url: '/api/daemon/bridge-reply',
    body: { request_id: 'r1', nonce: 'n1', tab_id: 'tab-1', decision: 'approve', ttl_sec: 300 }
  }]);
  await new Promise(r => setImmediate(r));
  assert.equal(t.banner.getAttribute('data-request-id'), 'r3');
  assert.equal(t.banner.querySelector('.dc-queue-badge'), null);

  // Trusted 15m click posts ttl_sec: 900
  t.banner.querySelector('[data-ttl-sec="900"]').handlers.click({ isTrusted: true });
  assert.deepEqual(t.posts[1], {
    url: '/api/daemon/bridge-reply',
    body: { request_id: 'r3', nonce: 'n3', tab_id: 'tab-1', decision: 'approve', ttl_sec: 900 }
  });
});

test('bundle mode renders reason, scope chips, requested/shorter presets, and filters auto_approved_ids', async () => {
  const t = load({
    postResponse: () => ({
      ok: true, status: 200,
      json: () => Promise.resolve({ ok: true, granted_scopes: ['daemon.ui:click_ref'], auto_approved_ids: ['q-auto'] })
    })
  });
  t.setPane(true, 520);
  t.api.show({
    request_id: 'b1', nonce: 'nb1', tab_id: 'tab-1',
    mode: 'bundle', caller_session_id: 'brain-1', caller_label: 'Companion Brain',
    tool: 'daemon.request_permission',
    requested_ttl_sec: 900, shorter_ttl_sec: 300,
    reason: 'Apply settings and notify lead',
    scopes: [
      { scope: 'daemon.ui:click_ref', kind: 'ui', label: 'daemon.ui · click_ref' },
      { scope: 'mcp:mailbox.send', kind: 'mcp', label: 'mcp · mailbox.send' }
    ],
    expires_in_ms: 90000
  });
  t.api.show({ request_id: 'q-auto', nonce: 'nq1', tab_id: 'tab-1', summary: 'Auto covered', expires_in_ms: 60000 });
  t.api.show({ request_id: 'q-keep', nonce: 'nq2', tab_id: 'tab-1', summary: 'Still pending', expires_in_ms: 60000 });

  assert.equal(t.banner.getAttribute('data-dc-mode'), 'bundle');
  assert.equal(t.banner.querySelector('.dc-ttl-pill').textContent, 'js.dc.confirm.bundle_duration:15');
  assert.equal(t.banner.querySelector('.dc-caller-badge').textContent, 'Companion Brain');
  assert.equal(t.banner.querySelector('.dc-reason-box').textContent, 'Apply settings and notify lead');
  const chips = t.banner.querySelectorAll('.dc-scope-chip');
  assert.equal(chips.length, 2);
  assert.equal(chips[0].querySelector('.dc-kind-dot').getAttribute('data-kind'), 'ui');
  assert.equal(chips[1].querySelector('.dc-kind-dot').getAttribute('data-kind'), 'mcp');

  const fullBtn = t.banner.querySelector('[data-daemon-confirm-action="approve"]');
  const shortBtn = t.banner.querySelector('[data-ttl-sec="300"]');
  assert.equal(fullBtn.getAttribute('data-ttl-sec'), '900');
  assert.equal(fullBtn.textContent, 'js.dc.confirm.bundle_approve:15');
  assert.equal(shortBtn.textContent, 'js.dc.confirm.bundle_shorter:5');

  // Synthetic clicks do nothing
  fullBtn.handlers.click({ isTrusted: false });
  shortBtn.handlers.click({ isTrusted: false });
  assert.equal(t.posts.length, 0);

  // Trusted shorter click sends ttl_sec: 300 and drops q-auto, advancing directly to q-keep
  shortBtn.handlers.click({ isTrusted: true });
  assert.deepEqual(t.posts, [{
    url: '/api/daemon/bridge-reply',
    body: { request_id: 'b1', nonce: 'nb1', tab_id: 'tab-1', decision: 'approve', ttl_sec: 300 }
  }]);
  await new Promise(r => setImmediate(r));
  assert.equal(t.banner.getAttribute('data-request-id'), 'q-keep');

  // Bundle with shorter_ttl_sec: 0 omits the shorter button
  t.api.clear();
  t.api.show({
    request_id: 'b2', nonce: 'nb2', tab_id: 'tab-1',
    mode: 'bundle', requested_ttl_sec: 300, shorter_ttl_sec: 0,
    reason: 'Short 5m bundle',
    scopes: [{ scope: 'daemon.ui:fill_ref', kind: 'ui', label: 'fill_ref' }],
    expires_in_ms: 60000
  });
  assert.equal(t.banner.querySelectorAll('.ttl').length, 0, 'shorter button omitted when shorter_ttl_sec is 0');
  assert.equal(t.banner.querySelector('[data-daemon-confirm-action="approve"]').getAttribute('data-ttl-sec'), '300');
});

test('narrow pane (width <= 400) toggles data-dc-narrow="1" and wide pane clears it', () => {
  const t = load();
  t.setPane(true, 380);
  t.api.show(t.ev);
  assert.equal(t.where(), 'pane');
  assert.equal(t.banner.getAttribute('data-dc-narrow'), '1');
  t.setPane(true, 520);
  assert.equal(t.banner.hasAttribute('data-dc-narrow'), false);
  t.setPane(true, 400);
  assert.equal(t.banner.getAttribute('data-dc-narrow'), '1');
});

test('setDaemonGrants mounts pane pill, messenger strip after Brain wrap (banner above strip), and shell fallback when neither exists', () => {
  const t = load();
  const grant = {
    grant_id: 'g1', caller_session_id: 'sess-1', caller_label: 'Lead One',
    scope: 'daemon.ui:click_ref', kind: 'ui', label: 'daemon.ui · click_ref',
    source: 'reactive_5m', ttl_sec: 300, created_at: t.getNow(), expires_at: t.getNow() + 300000
  };

  // Neither messenger nor pane cbadges -> shell fallback dock
  t.api.setGrants([grant]);
  const fallback = t.body.querySelector('.dc-grant-fallback-dock');
  assert.ok(fallback, 'shell fallback dock mounted');
  assert.equal(fallback.getAttribute('data-ws-dom-exclude'), '1');
  assert.ok(fallback.querySelector('.dc-grant-pill'));

  // Open messenger + confirmation banner -> Brain wrap precedes banner and strip-wrap, fallback removed
  t.setOpen(true);
  t.api.show(t.ev);
  assert.equal(t.body.querySelector('.dc-grant-fallback-dock'), null, 'fallback removed when messenger opens');
  const stripWrap = t.popup.querySelector('.dc-grant-strip-wrap');
  assert.ok(stripWrap, 'messenger grant strip mounted');
  assert.equal(stripWrap.getAttribute('data-ws-dom-exclude'), '1');
  const bIdx = t.popup.kids.indexOf(t.banner);
  const sIdx = t.popup.kids.indexOf(stripWrap);
  const wIdx = t.popup.kids.indexOf(t.wrap);
  assert.ok(wIdx >= 0 && bIdx === wIdx + 1 && sIdx === bIdx + 1, 'order: Brain wrap -> banner -> strip-wrap');

  // Switch to session frame with .cbadges > .sbwrap and close messenger -> pane pill + data-has-grants="1"
  const fa = t.mkFrame('A', { left: 200, top: 40, width: 520, height: 600 }, true);
  const fb = t.mkFrame('B', { left: 200, top: 40, width: 520, height: 600 }, true);
  t.useFrame(fa);
  t.setOpen(false);
  assert.equal(t.popup.querySelector('.dc-grant-strip-wrap'), null, 'messenger strip removed on close');
  assert.ok(fa.sbwrap.querySelector('.dc-grant-slot'), 'pane grant slot mounted inside .cbadges .sbwrap');
  assert.equal(fa.sbwrap.querySelector('.dc-grant-slot').getAttribute('data-ws-dom-exclude'), '1');
  assert.equal(t.banner.parentNode.getAttribute('data-has-grants'), '1', 'dc-pane-host gets 18px bottom clearance flag');

  // Frame switch A -> B moves slot cleanly from A to B
  t.useFrame(fb);
  assert.equal(fa.sbwrap.querySelector('.dc-grant-slot'), null, 'old frame slot removed');
  assert.ok(fb.sbwrap.querySelector('.dc-grant-slot'), 'new frame slot mounted');

  // Opening grant popover inside session iframe lifts shell .frames via data-dc-grant-pop
  // so the popover stacks above shell overlays (z-index: 60), and clears on Escape.
  fb.sbwrap.querySelector('.dc-grant-trigger').handlers.click({ isTrusted: true });
  assert.equal(t.root.hasAttribute('data-dc-grant-pop'), true, 'in-frame grant popover lifts .frames');
  assert.equal(t.banner.getAttribute('data-dc-dock'), null, 'simultaneous banner docks to shell strip while popover is open');
  t.dispatchDoc('keydown', { key: 'Escape' });
  assert.equal(t.root.hasAttribute('data-dc-grant-pop'), false, 'shell lift cleared on popover close');
  assert.equal(t.banner.getAttribute('data-dc-dock'), 'pane', 'banner returns to pane dock after popover close');
});

test('local expiry drop (Decision 162): updates MM:SS in-place, sets expiring tone <=60s, and unmounts when expired', () => {
  const t = load();
  const now = t.getNow();
  t.api.setGrants([
    { grant_id: 'g-short', caller_session_id: 's1', caller_label: 'S1', scope: 'daemon.ui:click_ref', kind: 'ui', label: 'click', source: 'reactive_5m', ttl_sec: 300, created_at: now, expires_at: now + 90000 },
    { grant_id: 'g-long', caller_session_id: 's2', caller_label: 'S2', scope: 'mcp:mailbox.send', kind: 'mcp', label: 'mail', source: 'bundle_15m', ttl_sec: 900, created_at: now, expires_at: now + 150000 }
  ]);
  const dock = t.body.querySelector('.dc-grant-fallback-dock');
  const pill = dock.querySelector('.dc-grant-pill');
  const timeEl = dock.querySelector('[data-grant-max="1"]');
  assert.equal(timeEl.textContent, '02:30');
  assert.equal(pill.hasAttribute('data-expiring'), false);

  // Advance 30s -> still 2 grants, updated IN-PLACE without rebuilding pill node
  t.advanceTime(30000);
  assert.equal(dock.querySelector('.dc-grant-pill'), pill, 'pill node preserved on tick (zero DOM churn)');
  assert.equal(timeEl.textContent, '02:00');

  // Advance 70s (total 100s) -> g-short expired locally, g-long has 50s left (<= 60s -> expiring!)
  t.advanceTime(70000);
  const pillAfter = dock.querySelector('.dc-grant-pill');
  assert.equal(pillAfter.getAttribute('data-expiring'), '1');
  assert.equal(pillAfter.querySelector('[data-grant-max="1"]').textContent, '00:50');

  // Advance 55s (total 155s) -> all grants expired locally; dock removed, timers & observers zero
  t.advanceTime(55000);
  assert.equal(t.body.querySelector('.dc-grant-fallback-dock'), null, 'all grant surfaces unmounted on local expiry');
  assert.equal(t.timers.size, 0);
  assert.equal(t.active(), 0);
  assert.equal(t.listeners.doc, 0);
  assert.equal(t.listeners.win, 0);
});

test('popover, anti-self-approval, Escape/outside close, and revoke request shapes ({ all: true } & { grant_id })', async () => {
  const t = load();
  const now = t.getNow();
  const g1 = { grant_id: 'grant-1', caller_session_id: 's1', caller_label: 'Lead A', scope: 'daemon.ui:click_ref', kind: 'ui', label: 'click_ref', source: 'reactive_5m', ttl_sec: 300, created_at: now, expires_at: now + 300000 };
  const g2 = { grant_id: 'grant-2', caller_session_id: 's2', caller_label: 'Brain B', scope: 'mcp:mailbox.send', kind: 'mcp', label: 'mailbox.send', source: 'bundle_15m', ttl_sec: 900, created_at: now, expires_at: now + 900000 };
  t.api.setGrants([g1, g2]);

  const dock = t.body.querySelector('.dc-grant-fallback-dock');
  const trigger = dock.querySelector('.dc-grant-trigger');
  const inlineRevoke = dock.querySelector('.dc-grant-revoke');

  // Synthetic clicks on trigger and inline Revoke must be ignored
  trigger.handlers.click({ isTrusted: false });
  assert.equal(dock.querySelector('.dc-grant-pop'), null, 'synthetic trigger click ignored');
  inlineRevoke.handlers.click({ isTrusted: false });
  assert.equal(t.posts.length, 0, 'synthetic inline revoke ignored');

  // Trusted trigger click opens upward popover showing both sessions' grants + caller_label + source
  trigger.handlers.click({ isTrusted: true });
  const pop = dock.querySelector('.dc-grant-pop');
  assert.ok(pop, 'popover opened');
  assert.equal(pop.getAttribute('data-ws-dom-exclude'), '1');
  const subs = pop.querySelectorAll('.dc-pop-item-sub');
  assert.equal(subs.length, 2);
  assert.ok(subs[0].textContent.includes('Brain B') && subs[0].textContent.includes('js.dc.grants.source_bundle:15'));
  assert.ok(subs[1].textContent.includes('Lead A') && subs[1].textContent.includes('js.dc.grants.source_reactive:5'));

  // Synthetic clicks on Revoke all and per-grant × send zero fetches
  pop.querySelector('.dc-pop-all-revoke').handlers.click({ isTrusted: false });
  pop.querySelectorAll('.dc-pop-item-revoke')[0].handlers.click({ isTrusted: false });
  assert.equal(t.posts.length, 0);

  // Escape closes popover and detaches popover document listeners
  t.dispatchDoc('keydown', { key: 'Escape' });
  assert.equal(dock.querySelector('.dc-grant-pop'), null, 'Escape closed popover');

  // Reopen and click per-grant × -> POST { grant_id }
  dock.querySelector('.dc-grant-trigger').handlers.click({ isTrusted: true });
  const delBtns = dock.querySelectorAll('.dc-pop-item-revoke');
  delBtns[0].handlers.click({ isTrusted: true });
  assert.deepEqual(t.posts[0], { url: '/api/daemon/grants/revoke', body: { grant_id: 'grant-2' } });
  await new Promise(r => setImmediate(r));
  assert.equal(dock.querySelectorAll('.dc-pop-item').length, 1, 'revoked grant optimistically removed');

  // Click Revoke all inside popover -> POST { all: true }
  dock.querySelector('.dc-pop-all-revoke').handlers.click({ isTrusted: true });
  assert.deepEqual(t.posts[1], { url: '/api/daemon/grants/revoke', body: { all: true } });
  await new Promise(r => setImmediate(r));
  assert.equal(t.body.querySelector('.dc-grant-fallback-dock'), null, 'all grants cleared after Revoke all');

  // Inline Revoke on pill -> POST { all: true }
  t.api.setGrants([g1]);
  t.body.querySelector('.dc-grant-revoke').handlers.click({ isTrusted: true });
  assert.deepEqual(t.posts[2], { url: '/api/daemon/grants/revoke', body: { all: true } });
  await new Promise(r => setImmediate(r));
  assert.equal(t.body.querySelector('.dc-grant-fallback-dock'), null);
});

test('refreshDaemonGrants hydrates active grants from GET /api/daemon/grants and clearDaemonGrants cleans up', async () => {
  const now = 1700000000000;
  const t = load({
    nowMs: now,
    getResponse: {
      ok: true,
      grants: [{ grant_id: 'g-hydrate', caller_session_id: 's1', caller_label: 'Hydrated', scope: 'daemon.ui:click_ref', kind: 'ui', label: 'click_ref', source: 'reactive_5m', ttl_sec: 300, created_at: now, expires_at: now + 180000 }]
    }
  });
  t.api.refreshGrants();
  await new Promise(r => setImmediate(r));
  assert.deepEqual(t.gets, [{ url: '/api/daemon/grants' }]);
  assert.ok(t.body.querySelector('.dc-grant-fallback-dock'), 'hydrated grant rendered');
  t.api.clearGrants();
  assert.equal(t.body.querySelector('.dc-grant-fallback-dock'), null);
  assert.equal(t.active(), 0);
  assert.equal(t.timers.size, 0);
});
