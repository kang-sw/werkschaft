'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { createRequire } = require('node:module');
const path = require('node:path');
const vm = require('node:vm');
const test = require.main === module ? require('node:test') : () => {};
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const base = path.resolve(__dirname, '..');
const asset = name => readAssetSource('wsdashboard', name);
const flush = () => new Promise(resolve => setImmediate(resolve));
function deferred() { let resolve, reject; const promise = new Promise((a, b) => { resolve = a; reject = b; }); return { promise, resolve, reject }; }

class Target {
  constructor() { this.listeners = new Map(); }
  addEventListener(k, f) { const a = this.listeners.get(k) || []; if (!a.includes(f)) a.push(f); this.listeners.set(k, a); }
  removeEventListener(k, f) { this.listeners.set(k, (this.listeners.get(k) || []).filter(x => x !== f)); }
  dispatchEvent(e) { for (const f of [...(this.listeners.get(e.type) || [])]) f(e); }
  count(k) { return (this.listeners.get(k) || []).length; }
}
class El extends Target {
  constructor(tag, doc) {
    super(); this.tagName = tag.toUpperCase(); this.doc = doc; this.children = []; this.parentNode = null;
    this.attrs = {}; this.style = { setProperty() {} }; this.className = ''; this.value = ''; this.hidden = false;
    this.classList = {
      contains: k => this.className.split(' ').includes(k),
      add: k => { if (!this.classList.contains(k)) this.className += ' ' + k; },
      remove: k => { this.className = this.className.split(' ').filter(x => x !== k).join(' '); },
      toggle: (k, on) => { if (on === undefined) on = !this.classList.contains(k); this.classList[on ? 'add' : 'remove'](k); }
    };
  }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
    if (k === 'class') this.className = String(v);
    if (k === 'id') this.id = String(v);
  }
  getContext() { return { measureText: t => ({ width: String(t).length * 6 }) }; }
  getAttribute(k) { return this.attrs[k] ?? null; }
  hasAttribute(k) { return k in this.attrs; }
  removeAttribute(k) { delete this.attrs[k]; }
  set src(v) { this.setAttribute('src', v); }
  get src() { return this.getAttribute('src'); }
  set href(v) { this.setAttribute('href', v); }
  get href() { return this.getAttribute('href'); }
  appendChild(e) { e.remove(); this.children.push(e); e.parentNode = this; return e; }
  removeChild(e) { this.children = this.children.filter(x => x !== e); e.parentNode = null; }
  remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  replaceChildren(...els) { for (const e of [...this.children]) e.remove(); for (const e of els) this.appendChild(e); }
  set textContent(v) { this.replaceChildren(); this.text = String(v); }
  get textContent() { return this.text || ''; }
  set innerHTML(v) { this.textContent = v; }
  get innerHTML() { return this.textContent; }
  get firstChild() { return this.children[0]; }
  get firstElementChild() { return this.firstChild; }
  get isConnected() { return this === this.doc.documentElement || !!this.parentNode?.isConnected; }
  contains(e) { return e === this || this.children.some(x => x.contains(e)); }
  matches(s) {
    const compound = s.match(/^([\w-]+)\.([\w-]+)$/);
    if (compound) return this.tagName === compound[1].toUpperCase() && this.classList.contains(compound[2]);
    if (s[0] === '.') return this.classList.contains(s.slice(1));
    if (s[0] === '#') return this.id === s.slice(1);
    const a = s.match(/^\[([^=]+)="([^"]+)"\]$/);
    return a ? this.getAttribute(a[1]) === a[2] : this.tagName === s.toUpperCase();
  }
  querySelectorAll(s) { const out = []; for (const e of this.children) { if (s.split(',').some(x => e.matches(x.trim()))) out.push(e); out.push(...e.querySelectorAll(s)); } return out; }
  querySelector(s) { return this.querySelectorAll(s)[0] || null; }
  closest(s) { return this.matches(s) ? this : this.parentNode?.closest(s) || null; }
  focus() { this.doc.activeElement = this; }
  select() { this.selected = true; }
  getClientRects() { return this.hidden ? [] : [this.getBoundingClientRect()]; }
  getBoundingClientRect() {
    if (this.id === 'tmvp') return { left: 0, top: 0, right: 1000, bottom: 700, width: 1000, height: 700 };
    return { left: 10, top: 200, right: 410, bottom: 240, width: 400, height: 40 };
  }
  get clientWidth() { return 1000; }
  get clientHeight() { return 800; }
  get offsetWidth() { return 200; }
  get offsetHeight() { return 80; }
}
// Advance a snapshot of the browser frame queue. New jobs belong to the
// next frame, and cancelled callbacks never run, even within a snapshot.
function installScheduler(c) {
  const win = c.window, frames = new Map();
  let next = 0, now = 0;
  c.AbortController = AbortController;
  c.pageHidden = () => !!c.doc.hidden;
  win.performance = c.performance = { now: () => ++now };
  win.requestAnimationFrame = c.requestAnimationFrame = f => { frames.set(++next, f); return next; };
  win.cancelAnimationFrame = c.cancelAnimationFrame = id => frames.delete(id);
  win.getComputedStyle = c.getComputedStyle;
  const source = fs.readFileSync(path.join(base, '../wswhiteboard/assets/layout-phase.js'), 'utf8');
  vm.runInContext(source, c, { filename: 'layout-phase.js' });
  async function frame() {
    const stamp = now += 16;
    for (const [id, f] of [...frames]) if (frames.delete(id)) f(stamp);
    await flush();
  }
  async function drain(done = () => !frames.size) {
    await flush();
    await waitUntil('Ticket Map frame boundary', () => {
      if (done()) return true;
      assert.ok(frames.size, 'scheduler went idle before the expected state');
      return false;
    }, { sleep: frame });
  }
  return { frames, drain };
}

function world() {
  const doc = new Target(), win = new Target();
  doc.createElementNS = (ns, tag) => doc.createElement(tag);
  doc.documentElement = new El('html', doc); doc.body = new El('body', doc); doc.documentElement.appendChild(doc.body);
  doc.activeElement = doc.body; doc.createElement = tag => new El(tag, doc); doc.createTextNode = text => { const e = new El('text', doc); e.textContent = text; return e; };
  doc.getElementById = id => doc.documentElement.querySelector('#' + id);
  doc.querySelectorAll = s => doc.documentElement.querySelectorAll(s); doc.querySelector = s => doc.documentElement.querySelector(s);
  const c = vm.createContext({ window: win, document: doc, doc, root: doc.documentElement, rid: 'old', location: { search: '' },
    onSessionReset: undefined, setTimeout, clearTimeout, Promise, console, Blob, Event: class { constructor(type) { this.type = type; } },
    getComputedStyle: () => ({ fontFamily: 'sans-serif', getPropertyValue: () => '' }),
    wsT: k => k, wsTn: k => k, load: () => null, save() {}, luIcon: () => doc.createElement('i'), q: s => doc.querySelectorAll(s), lmenu: null,
    navigator: {}, live: false, cardBoard: null, drawer: null, drOpen: false, modelHistoryOpen: false, gw: null, rp: null, rgit: null, rdel: null, rsleep: null
  });
  win.innerWidth = 1000; win.innerHeight = 800;
  vm.runInContext(asset('dashboard-session-scope.js'), c);
  return { c, doc, win, ...installScheduler(c), reset() { vm.runInContext('sessionRun(sessionResetHooks)', c); }, boot() { vm.runInContext('sessionRun(sessionBootHooks)', c); },
    run(name) { vm.runInContext(asset(name), c); }, el(tag = 'div', id) { const e = doc.createElement(tag); e.id = id; doc.body.appendChild(e); return e; } };
}
function click(el) { el.dispatchEvent({ type: 'click', stopPropagation() {}, preventDefault() {} }); }

// Shared by the graph and state suites. Count actual production calls
// without replacing either iterator or introducing a second scheduler.
function mapWorld() {
  const w = world(), { c, win, doc } = w;
  const gallery = w.el(), dock = w.el('div', 'tmdock'), requests = [];
  const counts = { derive: 0, layout: 0 };
  let galleryChanged, intersect;
  win.WsCards = {
    gallery: () => gallery, activeSys: () => 'ticketmap',
    onGalleryChange(fn) { galleryChanged = fn; },
    showSys(name) { assert.equal(name, 'ticketmap'); galleryChanged(); },
  };
  win.IntersectionObserver = class {
    constructor(fn) { intersect = fn; }
    observe(el) { assert.equal(el, dock); }
    disconnect() { intersect = null; }
  };
  doc.documentElement.setAttribute('data-test-hooks', '');
  c.load = key => key === 'ws.ticketmap.view' ? 'C' : null;
  c.fetch = (url, { signal }) => {
    const req = deferred();
    requests.push({ url, signal, reply: payload => req.resolve({ ok: true, json: async () => payload }) });
    return req.promise;
  };
  c.countDerive = () => counts.derive++;
  const source = asset('dashboard-ticketmap.js').replace(/function tmDerive\([^)]*\)\s*\{/, '$& countDerive();');
  vm.runInContext(source, c, { filename: 'dashboard-ticketmap.js' });
  for (const view of ['viewb', 'geom', 'date', 'graph']) w.run('dashboard-ticketmap-' + view + '.js');
  const tm = c.ticketMap, layout = tm.geom.layoutSteps;
  tm.geom.layoutSteps = (...args) => { counts.layout++; return layout(...args); };
  const byId = id => doc.getElementById(id);
  return { ...w, tm, dock, gallery, requests, counts, byId, click, intersect: () => intersect(),
    visibility(hidden) { doc.hidden = hidden; doc.dispatchEvent({ type: 'visibilitychange' }); },
    galleryChanged: () => galleryChanged() };
}

module.exports = { installScheduler, mapWorld };

// Reuse the voice suite's DOM fixture only, before its test registrations.
let makeVoice;
if (require.main === module) {
  const voiceFixturePath = path.join(base, 'frontend-voice-shared-inputs.test.js');
  const voiceFixture = { module: { exports: {} }, require: createRequire(voiceFixturePath), __dirname: base, Blob, TextDecoder, TextEncoder, AbortController,
    ArrayBuffer, DataView, Float32Array, Uint8Array, console, setTimeout, clearTimeout, setImmediate };
  vm.runInNewContext(fs.readFileSync(voiceFixturePath, 'utf8').split('// ---- WsInput integration')[0]
    .replace('window: win, document: doc, navigator:', 'onSessionReset: fn => { win.resetHook = fn; }, window: win, document: doc, navigator:')
    + '\nmodule.exports = { makeEnv };', voiceFixture, { filename: voiceFixturePath });
  makeVoice = voiceFixture.module.exports.makeEnv;
}

test('voice reset cancels recording, transcription and refinement without replacing backend or attachments', async () => {
  for (const phase of ['recording', 'transcribing', 'refining']) {
    const e = makeVoice(), field = e.field(true), handle = e.attach(field);
    await flush();
    let refinement;
    if (phase === 'refining') { refinement = deferred(); e.win.WsVoiceInput.setPostProcess(() => refinement.promise); }
    handle.toggle(); await flush();
    if (phase !== 'recording') { handle.toggle(); await flush(); }
    if (phase === 'refining') { e.backend.resolveStop({ text: 'old' }); await flush(); }
    assert.equal(e.hub().controller.getState(), phase);
    e.win.resetHook();
    field.value = 'new draft';
    assert.equal(field.disabled, false); assert.equal(field.getAttribute('data-voice-locked'), null);
    assert.equal(e.hub().active, null); assert.equal(e.hub().controller.getState(), 'idle');
    assert.equal(e.win.WsVoiceInput.hasActiveRecorderLock(), false);
    if (phase === 'transcribing') e.backend.resolveStop({ text: 'old' });
    if (refinement) refinement.resolve('old refined');
    await flush(); assert.equal(field.value, 'new draft');
    assert.equal(e.backend.cancels, 1); assert.equal(e.win.WsVoiceInput.getBackend('fake'), e.backend);
    handle.toggle(); await flush(); assert.equal(e.backend.starts, 2);
    e.win.WsVoiceInput.resetSession(); handle.destroy();
  }
});

test('main composer exposes reset, disarms pointer/space holds and rejects late completion', async () => {
  const e = makeVoice(), text = e.field(true), composer = e.doc.createElement('div'), btn = e.doc.createElement('button'), cap = e.doc.createElement('div');
  e.body.appendChild(composer); composer.appendChild(text); composer.appendChild(btn); composer.appendChild(cap);
  const h = e.win.WsVoiceInput.attachComposer({ document: e.doc, window: e.win, composer, ctext: text, csend: e.doc.createElement('button'), button: btn, capsule: cap, autoDiscover: false });
  h.controller.setCapabilities({ eligible: true, order: ['fake'] });
  e.fire(btn, 'pointerdown', { button: 0, pointerId: 1, isPrimary: true }); await flush();
  h.reset(); assert.equal(h.controller.getState(), 'idle'); assert.equal(text.disabled, false);
  assert.equal(e.win.count('pointerup'), 0); assert.equal(h.ptt.isArmed(), false);
  e.fire(btn, 'click', { detail: 1 }); assert.equal(h.controller.getState(), 'idle');
  await h.controller.start(); const pending = h.controller.stop(); h.reset(); text.value = 'new';
  e.backend.resolveStop({ text: 'old' }); await pending; assert.equal(text.value, 'new');
  h.destroy();
});

test('external backend rejects old microphone acquisition after a new take starts', async () => {
  const e = makeVoice(), first = deferred(), second = deferred(); let calls = 0, stopped = 0, recorders = 0;
  class Recorder { constructor() { recorders++; } start() {} stop() {} }
  const backend = e.win.WsVoiceInput.createExternalBackend({ id: 'ext', available: true }, {
    mediaDevices: { getUserMedia: () => (++calls === 1 ? first : second).promise }, MediaRecorder: Recorder
  });
  const old = backend.start().catch(x => x); backend.cancel(); const fresh = backend.start();
  first.resolve({ getTracks: () => [{ stop() { stopped++; } }] }); await old;
  assert.equal(stopped, 1); assert.equal(recorders, 0);
  second.resolve({ getTracks: () => [] }); await fresh; assert.equal(recorders, 1); backend.cancel();
});

test('ticket map reset closes full/modal views, invalidates graph fetch and rebinds the dock once', async () => {
  const w = world(), requests = []; const gallery = w.el(); gallery.hidden = false;
  let changes = 0;
  w.win.WsCards = { onGalleryChange() { changes++; }, gallery: () => gallery, activeSys: () => 'ticketmap' };
  let dock = w.el('div', 'tmdock');
  w.c.fetch = () => { const d = deferred(); requests.push(d); return d.promise; };
  w.run('dashboard-ticketmap.js');
  let mounts = 0, renders = 0;
  w.c.ticketMap.viewB = { mount() { mounts++; }, render() { renders++; }, hide() {}, show() {} };
  await w.drain();
  const tm = w.c.ticketMap; tm.expand(); await w.drain(); tm.S.sel = 3; tm.S.hist = [3]; tm.S.q = 'old'; tm.S.collapsed.add(4);
  const oldBack = w.doc.getElementById('tmback'); assert.ok(oldBack && !oldBack.hidden);
  const oldRoot = oldBack.querySelector('.d-tm-root');
  oldBack.querySelector('.d-tm-full').hidden = false;
  const keyCount = w.win.count('keydown'); w.reset();
  assert.equal(tm.isOpen(), false); assert.equal(w.doc.getElementById('tmback'), null);
  assert.equal(tm.data(), null); assert.equal(tm.S.sel, null); assert.equal(tm.S.q, ''); assert.equal(tm.S.collapsed.size, 0);
  assert.equal(w.win.count('keydown'), keyCount - 2); assert.equal(w.doc.count('focusin'), 0);
  assert.equal(dock.count('pointerdown'), 0); assert.ok(renders > 0);
  dock.remove(); dock = w.el('div', 'tmdock'); w.c.rid = 'new'; w.boot(); await w.drain();
  assert.equal(requests.length, 2); assert.equal(dock.firstChild, oldRoot); assert.equal(mounts, 1); assert.equal(changes, 1);
  w.boot(); await w.drain(); assert.equal(dock.count('pointerdown'), 1); assert.equal(w.win.count('keydown'), 1);
  requests[0].resolve({ ok: true, json: async () => ({ nodes: [{ stem: 'stale' }] }) }); await w.drain();
  assert.equal(tm.data(), null); assert.equal(w.doc.getElementById('tmstate').hidden, false);
  requests[1].resolve({ ok: true, json: async () => ({ nodes: [] }) }); await w.drain();
  assert.equal(w.doc.getElementById('tmstate').className, 'd-tm-state d-tm-state-empty');
  w.reset(); w.reset();
});

test('board export reset removes menu/fallback and silences delayed export and clipboard rejection', async () => {
  for (const phase of ['export', 'clipboard']) {
    const w = world(), req = deferred(), copy = deferred(); let copied = 0, legacy = 0, downloads = 0, toasts = 0;
    w.win.fetch = () => req.promise; w.win.isSecureContext = true;
    w.c.navigator.clipboard = { writeText() { copied++; return copy.promise; } };
    w.doc.execCommand = () => { legacy++; return false; }; w.win.WsToast = { show() { toasts++; } };
    w.run('dashboard-board-export.js'); const trigger = w.el('button');
    w.c.openBoardExportMenu(trigger, () => downloads++); const oldDownload = w.c.bexpMenu.children[1];
    w.c.showBoardExportFallback('old', trigger);
    const done = w.c.startBoardExportHandoff(trigger);
    if (phase === 'clipboard') { req.resolve({ ok: true, text: async () => '{"path":"old"}' }); await flush(); }
    w.reset(); assert.equal(w.c.bexpBusy, false); assert.equal(w.c.bexpMenu, null); assert.equal(w.c.bexpFallback, null);
    click(oldDownload); assert.equal(downloads, 0);
    if (phase === 'export') req.resolve({ ok: true, text: async () => '{"path":"old"}' });
    else copy.reject(new Error('denied'));
    await done; assert.equal(legacy, 0); assert.equal(toasts, 0); assert.equal(w.c.bexpFallback, null);
    assert.equal(copied, phase === 'clipboard' ? 1 : 0);
    const next = deferred(); w.win.fetch = () => next.promise;
    const pending = w.c.startBoardExportHandoff(trigger); assert.equal(w.c.bexpBusy, true);
    w.reset(); next.reject(new Error('old failure')); await pending; assert.equal(toasts, 0);
  }
});

test('ticket map reset empties the real View B retained matrix even when detached', async () => {
  const w = world(), req = deferred(), gallery = w.el();
  w.win.WsCards = { onGalleryChange() {}, gallery: () => gallery, activeSys: () => 'ticketmap' };
  w.el('div', 'tmdock'); w.el('textarea', 'ctext');
  w.win.WsComposer = { addTicketMention() { throw new Error('stale mention'); } };
  w.c.fetch = () => req.promise;
  w.run('dashboard-ticketmap.js'); w.run('dashboard-ticketmap-viewb.js'); await w.drain();
  req.resolve({ ok: true, json: async () => ({
    nodes: [{ stem: 'old', title: 'Old ticket', status: 'todo', cluster: 0, cat: 'feat', path: 'old.md' }],
    clusters: [{ id: 0, label: 'Old project' }], edges: [], sim: [], meta: {}, clusterKeywords: {}
  }) }); await w.drain();
  const matrix = w.doc.querySelector('.d-tm-mx'); assert.ok(matrix && matrix.children.length);
  assert.ok(matrix.querySelector('.d-tm-mention'));
  matrix.remove(); // View B detaches this same shell when entering focus.
  w.reset(); assert.equal(matrix.children.length, 0); assert.equal(matrix.parentNode, null);
  assert.equal(w.c.ticketMap.data(), null);
});

test('authorized promise clipboard writes settle silently and cannot release the next export busy state', async () => {
  for (const accepted of [true, false]) {
    const w = world(), req = deferred(), next = deferred(), clipboard = deferred(); let item, toasts = 0;
    w.win.fetch = () => req.promise; w.win.isSecureContext = true; w.win.Blob = Blob;
    w.win.ClipboardItem = class { constructor(data) { this.data = data; } };
    w.c.navigator.clipboard = { write(items) { item = items[0]; return clipboard.promise; } };
    w.win.WsToast = { show() { toasts++; } }; w.run('dashboard-board-export.js');
    const done = w.c.startBoardExportHandoff(w.el('button')); w.reset();
    w.c.navigator.clipboard = {}; w.win.fetch = () => next.promise;
    const nextDone = w.c.startBoardExportHandoff(w.el('button'));
    req.resolve({ ok: true, text: async () => '{"path":"old-authorized"}' });
    const blob = await item.data['text/plain']; assert.match(await blob.text(), /old-authorized/);
    if (accepted) clipboard.resolve(); else clipboard.reject(new Error('denied'));
    await done; assert.equal(w.c.bexpBusy, true); assert.equal(w.c.bexpFallback, null); assert.equal(toasts, 0);
    w.reset(); next.reject(new Error('retired')); await nextDone;
  }
});

test('viewer reset is standalone-safe, revokes URLs, clears focus refs and rejects pending blobs', async () => {
  for (const dashboard of [false, true]) {
    const w = world(), req = deferred(), urls = [], revoked = [];
    if (!dashboard) w.c.onSessionReset = undefined;
    w.c.fetch = () => req.promise; w.c.URL = { createObjectURL() { const u = 'blob:' + urls.length; urls.push(u); return u; }, revokeObjectURL: u => revoked.push(u) };
    const frame = w.el('iframe'); frame.className = 'doc-frame'; frame.contentWindow = {};
    const source = fs.readFileSync(path.join(base, '../wswhiteboard/assets/viewer.js'), 'utf8');
    // The only test hook exposes open to exercise data-image blob completion.
    vm.runInContext(source.replace('  var IMG =', '  window.__openViewer = open;\n  var IMG ='), w.c);
    w.win.dispatchEvent({ type: 'message', source: frame.contentWindow, data: { wbDoc: 'view', kind: 'svg', svg: '<svg></svg>' } });
    assert.equal(urls.length, 1); const overlay = w.doc.querySelector('.wbv'); assert.equal(overlay.hidden, false);
    if (dashboard) w.reset(); else w.win.WsWhiteboardViewer.reset();
    assert.deepEqual(revoked, urls); assert.equal(overlay.hidden, true); assert.equal(w.doc.documentElement.classList.contains('wbv-open'), false);
    assert.equal(w.doc.querySelector('.wbv-content').getAttribute('src'), null);
    w.win.__openViewer({ src: 'data:image/png;base64,AA==', opener: frame });
    w.win.WsWhiteboardViewer.reset(); frame.focus();
    req.resolve({ blob: async () => new Blob(['image']) }); await flush();
    assert.equal(urls.length, 1); assert.equal(w.doc.querySelector('.wbv-bar').children[4].hidden, true);
    w.win.WsWhiteboardViewer.close(); assert.equal(w.doc.activeElement, frame);
  }
});

test('link menu reset drops old actions and guards pending outside path resolution', () => {
  const w = world(); let callback, closed = 0, navigated = 0, calls = 0, viewer = 0;
  w.c.post = (route, data, cb) => { calls++; callback = cb; };
  w.win.open = () => ({ close() { closed++; }, location: { replace() { navigated++; } } });
  w.win.WsWhiteboardViewer = { reset() { viewer++; } };
  w.run('dashboard-actions.js'); const a = w.el('a');
  a.setAttribute('data-wl', 'url'); a.setAttribute('href', 'https://example.test'); a.href = 'https://example.test';
  w.c.webLink = w.c.previews = w.c.outsideOpens = w.c.webFile = w.c.linkOpens = () => false;
  w.c.root.setAttribute('data-sysopen', '');
  w.c.openLinkMenu(a, 10, 10); const oldAction = w.c.lmenu.firstChild;
  w.c.openOutsideTab('/old/page.html'); w.reset();
  assert.equal(w.c.lmenu, null); assert.equal(w.c.lmenuFrom, null); assert.equal(viewer, 1);
  click(oldAction); assert.equal(calls, 1);
  w.c.rid = 'new'; callback(true, { view: '/s/new/fs/oview/token' });
  assert.equal(closed, 1); assert.equal(navigated, 0);
});
