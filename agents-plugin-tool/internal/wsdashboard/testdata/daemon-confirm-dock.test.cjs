const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

// A tiny DOM: just what dashboard-daemon-confirm.js touches.
class Node_ {
  constructor(tag) { this.tag = tag; this.parentNode = null; this.kids = []; this.attrs = {}; this.cls = ''; this.rect = null; this.hidden = false; this.text = ''; this.handlers = {}; this.style = { props: {}, setProperty(k, v) { this.props[k] = v; }, removeProperty(k) { delete this.props[k]; } }; }
  get nextSibling() { const i = this.parentNode ? this.parentNode.kids.indexOf(this) : -1; return i >= 0 ? this.parentNode.kids[i + 1] || null : null; }
  get className() { return this.cls; } set className(v) { this.cls = v; }
  get classList() { const s = this; return { contains: c => s.cls.split(/\s+/).includes(c), add: c => { s.cls = (s.cls + ' ' + c).trim(); }, remove: c => { s.cls = s.cls.split(/\s+/).filter(x => x && x !== c).join(' '); } }; }
  get textContent() { return this.text; } set textContent(v) { this.text = String(v); }
  setAttribute(k, v) { this.attrs[k] = String(v); } getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  hasAttribute(k) { return k in this.attrs; } removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(t, f) { this.handlers[t] = f; }
  getBoundingClientRect() { const r = this.rect || { left: 0, top: 0, width: 0, height: 0 }; return { ...r, right: r.left + r.width, bottom: r.top + r.height }; }
  detach(n) { if (n.parentNode) { n.parentNode.kids.splice(n.parentNode.kids.indexOf(n), 1); n.parentNode = null; } }
  insertBefore(n, ref) { ops.push({ op: 'move', node: n }); this.detach(n); const i = ref ? this.kids.indexOf(ref) : -1; if (i < 0) this.kids.push(n); else this.kids.splice(i, 0, n); n.parentNode = this; return n; }
  appendChild(n) { return this.insertBefore(n, null); }
  append(...ns) { ns.forEach(n => this.appendChild(n)); }
  removeChild(n) { ops.push({ op: 'remove', node: n }); this.detach(n); return n; }
  replaceChildren(...ns) { this.kids.forEach(k => { k.parentNode = null; }); this.kids = []; this.append(...ns); }
  contains(n) { for (let x = n; x; x = x.parentNode) if (x === this) return true; return false; }
  querySelector(sel) { const c = sel.slice(1); const walk = n => { for (const k of n.kids) { if (k.cls.split(/\s+/).includes(c) || k.walk?.(c)) return k; const d = walk(k); if (d) return d; } return null; }; return sel[0] === '.' ? walk(this) : null; }
  querySelectorAll(sel) { const out = []; const walk = n => n.kids.forEach(k => { if (k.tag === sel) out.push(k); walk(k); }); walk(this); out.forEach(b => { b.disabled = b.disabled || false; }); out.forEach = Array.prototype.forEach; return out; }
}
let ops = [];

function load() {
  ops = [];
  const body = new Node_('body'), dwrap = new Node_('div'), banner = new Node_('section');
  banner.hidden = true;
  body.append(dwrap); dwrap.append(banner);
  const listeners = { doc: 0, win: 0 }, observers = [], reg = {};
  const doc = Object.assign(new Node_('document'), {
    body, activeElement: null,
    createElement: t => new Node_(t), createComment: () => new Node_('#comment'),
    getElementById: id => reg[id] || null,
    querySelector: sel => (sel === 'section[data-daemon-confirm]' ? banner : reg[sel] || null),
    addEventListener() { listeners.doc++; }, removeEventListener() { listeners.doc--; }
  });
  const window = { innerWidth: 1280, innerHeight: 800, addEventListener() { listeners.win++; }, removeEventListener() { listeners.win--; } };
  class MO { constructor(f) { this.f = f; this.on = false; this.targets = []; observers.push(this); } observe(t) { this.on = true; this.targets.push(t); } disconnect() { this.on = false; this.targets = []; } }
  class RO extends MO { }
  const posts = [], timers = new Set();
  let tid = 0;
  const ctx = vm.createContext({
    window, MutationObserver: MO, ResizeObserver: RO, Date, Math, Number, String, JSON, Error,
    setInterval: () => { timers.add(++tid); return tid; }, clearInterval: id => timers.delete(id),
    fetch: (url, init) => { posts.push({ url, body: JSON.parse(init.body) }); return Promise.resolve({ ok: true, status: 200 }); }
  });
  const root = new Node_('html');
  const fn = vm.runInContext('(function(doc, root, wsT, daemonTabId){' + readAssetSource('wsdashboard', 'dashboard-daemon-confirm.js') + '\nreturn {show: showDaemonConfirm, clear: clearDaemonConfirm};})', ctx);
  const api = fn(doc, root, (k, n) => k + (n === undefined ? '' : ':' + n), 'tab-1');

  const popup = new Node_('section');
  popup.className = 'ws-cm-popup is-closed'; popup.attrs['aria-hidden'] = 'true';
  const iframe = new Node_('iframe'), composer = new Node_('footer');
  composer.className = 'ws-cm-composer';
  const wrap = new Node_('div'); wrap.className = 'ws-cm-brain-wrap'; wrap.append(iframe);
  popup.append(wrap, composer); body.append(popup);
  reg['companion-messenger'] = popup;
  ops = [];
  const setOpen = open => {
    popup.cls = open ? 'ws-cm-popup' : 'ws-cm-popup is-closed';
    popup.attrs['aria-hidden'] = open ? 'false' : 'true';
    popup.rect = open ? { left: 800, top: 200, width: 360, height: 540 } : null;
    observers.filter(o => o.on && o.constructor === MO).forEach(o => o.f());
  };
  const convo = new Node_('div');
  const setPane = on => { delete reg.convo; if (on) { convo.rect = { left: 10, top: 60, width: 500, height: 560 }; reg.convo = convo; } observers.filter(o => o.on && o.constructor === MO).forEach(o => o.f()); };
  const fire = () => observers.filter(o => o.on).forEach(o => o.f());
  const mo = () => observers.find(o => o.on && o.constructor === MO);
  const ro = () => observers.find(o => o.on && o.constructor === RO);
  const mkFrame = (name, rect) => {
    const f = new Node_('iframe'), convo = new Node_('div'), grid = new Node_('main');
    f.rect = rect; convo.rect = { left: 0, top: 0, width: rect.width, height: rect.height };
    f.contentDocument = { getElementById: id => (id === 'convo' ? convo : id === 'grid' ? grid : null), querySelector: () => null };
    return { name, f, convo, grid };
  };
  const useFrame = fr => { if (fr) reg['.frames .sframe.on'] = fr.f; else delete reg['.frames .sframe.on']; fire(); };
  const ev = { request_id: 'r1', nonce: 'n0nce-1234', tab_id: 'tab-1', summary: 'POST /x', expires_in_ms: 60000 };
  const where = () => banner.parentNode === popup ? 'messenger' : banner.parentNode?.className === 'dc-pane-host' ? 'pane' : banner.parentNode === dwrap ? 'shell' : 'lost';
  const active = () => observers.filter(o => o.on).length;
  return { api, banner, dwrap, popup, iframe, composer, root, body, reg, fire, mo, ro, mkFrame, useFrame, convo, setOpen, setPane, ev, where, active, listeners, posts, timers };
}

test('opens inline above the messenger composer: one card, no shell slot, iframe untouched', () => {
  const t = load();
  t.setOpen(true);
  t.api.show(t.ev);
  assert.equal(t.where(), 'messenger');
  assert.equal(t.popup.kids[t.popup.kids.indexOf(t.banner) + 1], t.composer, 'docked right above the composer');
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
  const timerBefore = [...t.timers];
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
  assert.deepEqual([...t.timers], timerBefore, 'the same countdown interval survives every move');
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
