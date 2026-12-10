'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const assetsDir = path.join(__dirname, '..', 'assets');
const actionsSrc = fs.readFileSync(path.join(assetsDir, 'dashboard-actions.js'), 'utf8');
const { readAssetSource } = require('./asset-source.cjs');
const previewSrc = readAssetSource('wsdashboard', 'preview.js');

function extractSlice(src, startMarker, endMarker) {
  const start = src.indexOf(startMarker);
  assert.notEqual(start, -1, 'missing start marker: ' + startMarker);
  if (!endMarker) return src.slice(start);
  const end = src.indexOf(endMarker, start);
  assert.notEqual(end, -1, 'missing end marker: ' + endMarker);
  return src.slice(start, end);
}

class MiniClassList {
  constructor() { this.set = new Set(); }
  add(...c) { c.forEach((x) => this.set.add(x)); }
  remove(...c) { c.forEach((x) => this.set.delete(x)); }
  toggle(x, f) { if (f === undefined) { if (this.set.has(x)) this.set.delete(x); else this.set.add(x); } else if (f) this.set.add(x); else this.set.delete(x); }
  contains(x) { return this.set.has(x); }
}

class MiniEl {
  constructor(tag, doc) {
    this.tagName = tag.toUpperCase();
    this.doc = doc;
    this.attrs = new Map();
    this.children = [];
    this.parentNode = null;
    this.style = {};
    this.classList = new MiniClassList();
    this.listeners = new Map();
    this.textContent = '';
    this.hidden = false;
    this.focused = false;
    this.offsetWidth = 120;
    this.offsetHeight = 80;
  }
  get className() { return Array.from(this.classList.set).join(' '); }
  set className(v) { this.classList = new MiniClassList(); String(v || '').split(/\s+/).filter(Boolean).forEach((c) => this.classList.add(c)); }
  get firstChild() { return this.children[0] || null; }
  get href() { return this.getAttribute('href') || ''; }
  setAttribute(k, v) { this.attrs.set(k, String(v)); }
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { this.attrs.delete(k); }
  appendChild(ch) { if (ch.parentNode) ch.parentNode.removeChild(ch); ch.parentNode = this; this.children.push(ch); return ch; }
  insertBefore(ch, ref) {
    if (ch.parentNode) ch.parentNode.removeChild(ch);
    ch.parentNode = this;
    const i = ref ? this.children.indexOf(ref) : -1;
    if (i < 0) this.children.push(ch); else this.children.splice(i, 0, ch);
    return ch;
  }
  removeChild(ch) { const i = this.children.indexOf(ch); if (i >= 0) this.children.splice(i, 1); ch.parentNode = null; return ch; }
  addEventListener(type, fn, opts) {
    const cap = !!(opts && (opts === true || opts.capture));
    const list = this.listeners.get(type) || [];
    list.push({ fn, cap });
    this.listeners.set(type, list);
  }
  removeEventListener(type, fn) {
    const list = this.listeners.get(type) || [];
    this.listeners.set(type, list.filter((item) => item.fn !== fn));
  }
  focus() { this.focused = true; this.doc.activeElement = this; }
  contains(node) { return node === this || this.children.some((c) => c.contains(node)); }
  matches(sel) {
    if (sel.startsWith('.')) return this.classList.contains(sel.slice(1));
    if (sel === 'a[data-wl]') return this.tagName === 'A' && this.hasAttribute('data-wl');
    if (sel === 'a[data-wl]:not([href])') return this.tagName === 'A' && this.hasAttribute('data-wl') && !this.hasAttribute('href');
    if (sel === 'a') return this.tagName === 'A';
    return false;
  }
  closest(sel) { return this.matches(sel) ? this : (this.parentNode ? this.parentNode.closest(sel) : null); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  set innerHTML(value) {
    for (const child of this.children) child.parentNode = null;
    this.children = []; this.html = value;
    // Materialize the refresh control's classed descendants for its selectors.
    for (const match of value.matchAll(/<(\w+)\b[^>]*class="([^"]+)"[^>]*>/g)) {
      const child = new MiniEl(match[1], this.doc);
      child.className = match[2]; this.appendChild(child);
    }
  }
  querySelectorAll(sel) {
    const out = [];
    for (const c of this.children) {
      if (c.matches(sel)) out.push(c);
      out.push(...c.querySelectorAll(sel));
    }
    return out;
  }
  getBoundingClientRect() { return { left: 20, top: 30, right: 90, bottom: 52, width: 70, height: 22 }; }
}

const plain = (x) => JSON.parse(JSON.stringify(x));

function makeActionsHarness(opts = {}) {
  const fetches = [];
  const posts = [];
  const previewOpens = [];
  const filesOpens = [];
  const webOpens = [];
  const windowOpens = [];
  const copies = [];
  const toasts = [];
  const doc = {
    listeners: new Map(),
    activeElement: null,
    createElement(tag) { return new MiniEl(tag, doc); },
    createTextNode(t) { const el = new MiniEl('#text', doc); el.textContent = t; return el; },
    addEventListener(type, fn, capOpts) {
      const cap = !!(capOpts && (capOpts === true || capOpts.capture));
      const list = doc.listeners.get(type) || [];
      list.push({ fn, cap });
      doc.listeners.set(type, list);
    },
    dispatchEvent(ev) {
      ev.defaultPrevented = false;
      ev.stopPropagation = () => { ev.stopped = true; };
      ev.preventDefault = () => { ev.defaultPrevented = true; };
      const list = doc.listeners.get(ev.type) || [];
      for (const item of list.filter((l) => l.cap)) { item.fn(ev); if (ev.stopped) return; }
      for (const item of list.filter((l) => !l.cap)) { item.fn(ev); if (ev.stopped) return; }
    },
    querySelectorAll() { return []; }
  };
  const root = new MiniEl('html', doc);
  if (opts.sysopen !== false) root.setAttribute('data-sysopen', '1');
  const body = new MiniEl('body', doc);
  root.appendChild(body);
  doc.documentElement = root;
  doc.body = body;
  doc.activeElement = body;

  let filesReady = opts.filesReady !== false;
  const win = {
    innerWidth: 1200,
    innerHeight: 800,
    navigator: { userAgent: opts.userAgent || 'Mozilla/5.0' },
    addEventListener() {},
    open(url, target, feat) {
      const handle = { opener: win, closed: false, replaced: '', close() { handle.closed = true; }, location: { replace(u) { handle.replaced = u; } } };
      windowOpens.push({ url, target, feat, handle });
      return handle;
    },
    WsFiles: opts.hasWsFiles === false ? null : {
      ready: () => filesReady,
      open(loc) { filesOpens.push(loc); }
    },
    WsPreview: {
      takes(p) { return !/\.(zip|tar|bin|pdf|exe)$/i.test(String(p || '')); },
      open(p, o) { previewOpens.push({ path: p, options: o || null }); }
    },
    WsWeb: {
      localLink(h) { return /^http:\/\/localhost:\d+/.test(h); },
      open(o) { webOpens.push(o); }
    }
  };
  const fetchImpl = (url, init) => {
    fetches.push({ url, init });
    if (opts.fetchHandler) return opts.fetchHandler(url, init);
    return Promise.resolve({ ok: true, status: 200, json: async () => ({ is_dir: false }) });
  };
  win.fetch = fetchImpl;

  const ctx = vm.createContext({
    window: win,
    doc,
    document: doc,
    root,
    rid: opts.rid || 's1',
    worktree: opts.worktree || '',
    cardBoard: opts.cardBoard === false ? null : {},
    lmenu: null,
    lmenuFrom: null,
    linkEpoch: 1,
    linkProbeSeq: 0,
    closeLinkMenu(restore) {
      if (ctx.lmenu && ctx.lmenu.parentNode) ctx.lmenu.parentNode.removeChild(ctx.lmenu);
      const from = ctx.lmenuFrom;
      ctx.lmenu = null;
      ctx.lmenuFrom = null;
      if (restore && from) from.focus();
    },
    wsT: (k, v) => v == null ? k : `${k}:${v}`,
    post(route, payload, cb) {
      posts.push({ route, payload });
      if (opts.postHandler) { opts.postHandler(route, payload, cb); return; }
      if (cb) cb(true, {});
    },
    toast(msg) { toasts.push(msg); },
    copyText(s) { copies.push(s); },
    q: () => [],
    fetch: fetchImpl,
    encodeURIComponent,
    Promise,
    Array,
    Math,
    Object,
    String,
    RegExp,
    console
  });

  const slice = extractSlice(actionsSrc, '  function runLinkProbe(a, done) {', null);
  vm.runInContext(slice + '\nthis.__hostPath = hostPath; this.__runLinkProbe = runLinkProbe; this.__canOpenDir = canOpenDir; this.__openOutsideTab = openOutsideTab;', ctx);

  function mkLink(attrs = {}) {
    const a = new MiniEl('a', doc);
    Object.entries(attrs).forEach(([k, v]) => { if (v != null) a.setAttribute(k, v); });
    body.appendChild(a);
    return a;
  }
  const flush = () => new Promise((r) => setImmediate(r)).then(() => new Promise((r) => setImmediate(r)));
  return {
    ctx, doc, root, body, win,
    setFilesReady(v) { filesReady = v; },
    bumpEpoch() { ctx.linkEpoch += 1; },
    mkLink, flush, fetches, posts, previewOpens, filesOpens, webOpens, windowOpens, copies, toasts,
    hostPath: (s) => ctx.__hostPath(s),
    canOpenDir: () => ctx.__canOpenDir(),
    openOutsideTab: (abs) => ctx.__openOutsideTab(abs),
    menuLabels() { return ctx.lmenu ? ctx.lmenu.children.map((b) => b.textContent) : []; },
    clickMenuLabel(label) {
      const btn = ctx.lmenu.children.find((b) => b.textContent === label);
      assert.ok(btn, 'menu button missing: ' + label);
      const itemClick = btn.listeners.get('click')[0].fn;
      itemClick({ stopPropagation() {} });
    }
  };
}

function makePreviewHarness(fetchMap) {
  const doc = {
    documentElement: new MiniEl('html'),
    body: null,
    createElement(tag) { return new MiniEl(tag, doc); },
    dispatchEvent() {}
  };
  doc.documentElement.setAttribute('data-sysopen', '1');
  doc.documentElement.setAttribute('data-rid', 's1');
  const cardsList = [];
  const cards = {
    icon(name) { return '<i data-i="' + name + '"></i>'; },
    list() { return cardsList; },
    relayout() {},
    register(kind, spec) { cards.spec = spec; },
    open(kind, data) {
      const el = new MiniEl('section', doc);
      const body = new MiniEl('div', doc);
      const name = new MiniEl('span', doc);
      const hd = new MiniEl('div', doc);
      hd.appendChild(name);
      el.appendChild(hd);
      el.appendChild(body);
      const card = {
        kind, data, el, body, name,
        fold() {}, show() {}, bump() {}, save() {},
        title(v) { name.textContent = v.name; },
        actions() {}
      };
      cardsList.push(card);
      cards.spec.open(card);
      return card;
    }
  };
  const fetches = [];
  const win = { WsCards: cards, navigator: {} };
  const ctx = vm.createContext({
    window: win,
    document: doc,
    WeakMap, Promise, Event: class { constructor(t) { this.type = t; } },
    encodeURIComponent, Math, Object, String, RegExp, Array, JSON,
    wsT: (k, v) => v == null ? k : `${k}:${v}`,
    fetch(url, init) {
      fetches.push({ url, init });
      return Promise.resolve(fetchMap(url, init));
    },
    console
  });
  vm.runInContext(previewSrc, ctx);
  win.WsPreview.setup({ rid: 's1' });
  const flush = () => new Promise((r) => setImmediate(r)).then(() => new Promise((r) => setImmediate(r)));
  return { win, fetches, flush };
}

test('hostPath splits ~/ paths alongside POSIX and Windows paths', () => {
  const h = makeActionsHarness();
  assert.deepEqual(plain(h.hostPath('~/a/b')), { dir: '~/a', name: 'b' });
  assert.deepEqual(plain(h.hostPath('~/file')), { dir: '~', name: 'file' });
  assert.deepEqual(plain(h.hostPath('~')), { dir: '~', name: '' });
  assert.deepEqual(plain(h.hostPath('~/')), { dir: '~', name: '' });
  assert.deepEqual(plain(h.hostPath('/Users/u/sub/item')), { dir: '/Users/u/sub', name: 'item' });
  assert.deepEqual(plain(h.hostPath('/top')), { dir: '/', name: 'top' });
  assert.deepEqual(plain(h.hostPath('C:\\work\\dir')), { dir: 'C:\\work', name: 'dir' });
  assert.deepEqual(plain(h.hostPath('C:\\top')), { dir: 'C:\\', name: 'top' });
  assert.equal(h.hostPath('relative/only'), null);
  assert.equal(h.hostPath(''), null);
});

test('canOpenDir checks WsFiles, cardBoard, data-sysopen, and WsFiles.ready() scopes', () => {
  const ready = makeActionsHarness();
  assert.equal(ready.canOpenDir(), true);
  ready.setFilesReady(false);
  assert.equal(ready.canOpenDir(), false);
  assert.equal(makeActionsHarness({ cardBoard: false }).canOpenDir(), false);
  assert.equal(makeActionsHarness({ sysopen: false }).canOpenDir(), false);
  assert.equal(makeActionsHarness({ hasWsFiles: false }).canOpenDir(), false);
});

test('page load performs zero fs/stat fetches; only pointer/menu interactions probe on demand', async () => {
  const h = makeActionsHarness({
    fetchHandler: async (url) => {
      if (url.includes('path=docs%2Fguide')) return { ok: true, status: 200, json: async () => ({ is_dir: true }) };
      return { ok: true, status: 200, json: async () => ({ is_dir: false }) };
    }
  });
  h.mkLink({ 'data-wl': 'file', 'data-rel': 'docs/guide', 'data-abs': '/proj/docs/guide', href: '/s/s1/file?path=docs%2Fguide' });
  assert.equal(h.fetches.length, 0, 'mounting actions + links must make 0 fs/stat fetches');

  const dirLink = h.body.children[0];
  h.doc.dispatchEvent({ type: 'click', target: dirLink, button: 0, detail: 1, clientX: 10, clientY: 15 });
  await h.flush();

  assert.equal(h.fetches.length, 1);
  assert.equal(h.fetches[0].url, '/s/s1/fs/stat?path=docs%2Fguide');
  assert.deepEqual(plain(h.filesOpens), [{ root: '', dir: 'docs/guide' }]);
  assert.equal(h.previewOpens.length, 0);
  assert.equal(h.ctx.lmenu, null);
});

test('worktree session probes host0 with worktree root and ~/ links probe parsed root and path', async () => {
  const wt = '/Users/u/wt-1';
  const h = makeActionsHarness({
    worktree: wt,
    fetchHandler: async () => ({ ok: true, status: 200, json: async () => ({ is_dir: true }) })
  });
  const relDir = h.mkLink({ 'data-wl': 'file', 'data-rel': 'sub/', href: '/s/s1/file?path=sub%2F' });
  h.doc.dispatchEvent({ type: 'click', target: relDir, button: 0, detail: 1, clientX: 1, clientY: 1 });
  await h.flush();
  assert.equal(h.fetches[0].url, '/s/host0/fs/stat?path=sub&root=' + encodeURIComponent(wt));
  assert.deepEqual(plain(h.filesOpens[0]), { root: wt, dir: 'sub' });

  const tildeSub = h.mkLink({ 'data-wl': 'file', 'data-out': '', 'data-abs': '~/a/b' });
  h.doc.dispatchEvent({ type: 'click', target: tildeSub, button: 0, detail: 1, clientX: 2, clientY: 2 });
  await h.flush();
  assert.equal(h.fetches[1].url, '/s/host0/fs/stat?path=b&root=' + encodeURIComponent('~/a'));
  assert.deepEqual(plain(h.filesOpens[1]), { root: '~/a', dir: 'b' });

  const tildeRoot = h.mkLink({ 'data-wl': 'file', 'data-out': '', 'data-abs': '~/' });
  h.doc.dispatchEvent({ type: 'click', target: tildeRoot, button: 0, detail: 1, clientX: 3, clientY: 3 });
  await h.flush();
  assert.equal(h.fetches[2].url, '/s/host0/fs/stat?path=&root=~');
  assert.deepEqual(plain(h.filesOpens[2]), { root: '~', dir: '' });
});

test('directory menu shows Preview -> WsFiles.open, hides newtab, keeps sysopen and copy; unready explorer omits Preview', async () => {
  const h = makeActionsHarness({
    fetchHandler: async () => ({ ok: true, status: 200, json: async () => ({ is_dir: true }) })
  });
  const htmlFolder = h.mkLink({
    'data-wl': 'file',
    'data-out': '',
    'data-abs': '~/notes/site.html',
    href: '/s/s1/fs/outside'
  });

  h.doc.dispatchEvent({ type: 'contextmenu', target: htmlFolder, clientX: 40, clientY: 50 });
  await h.flush();
  assert.deepEqual(h.menuLabels(), ['js.menu.preview', 'js.menu.sysopen', 'js.menu.copyabs']);
  assert.ok(!h.menuLabels().includes('js.menu.newtab'));

  h.clickMenuLabel('js.menu.preview');
  assert.deepEqual(plain(h.filesOpens), [{ root: '~/notes', dir: 'site.html' }]);

  h.doc.dispatchEvent({ type: 'contextmenu', target: htmlFolder, clientX: 40, clientY: 50 });
  await h.flush();
  h.clickMenuLabel('js.menu.sysopen');
  assert.deepEqual(plain(h.posts[0]), { route: 'fs/act', payload: { path: 'site.html', action: 'open', root: '~/notes' } });

  h.setFilesReady(false);
  h.doc.dispatchEvent({ type: 'contextmenu', target: htmlFolder, clientX: 40, clientY: 50 });
  await h.flush();
  assert.deepEqual(h.menuLabels(), ['js.menu.sysopen', 'js.menu.copyabs']);
});

test('file links still open preview on is_dir=false and keep full menu; fail-safe on 403/404/network and LAN', async () => {
  const responses = [
    () => Promise.resolve({ ok: true, status: 200, json: async () => ({ is_dir: false }) }),
    () => Promise.resolve({ ok: false, status: 403, json: async () => ({}) }),
    () => Promise.resolve({ ok: false, status: 404, json: async () => ({}) }),
    () => Promise.reject(new Error('offline'))
  ];
  const h = makeActionsHarness({
    fetchHandler: () => responses.shift()()
  });
  const tildeHtml = h.mkLink({ 'data-wl': 'file', 'data-out': '', 'data-abs': '~/file.html', href: '/s/s1/file?x=1' });
  const protLink = h.mkLink({ 'data-wl': 'file', 'data-out': '', 'data-abs': '~/.ssh/id_rsa' });
  const goneLink = h.mkLink({ 'data-wl': 'file', 'data-rel': 'missing.md', href: '/s/s1/file?path=missing.md' });
  const binLink = h.mkLink({ 'data-wl': 'file', 'data-rel': 'archive.zip', href: '/s/s1/file?path=archive.zip' });

  h.doc.dispatchEvent({ type: 'contextmenu', target: tildeHtml, clientX: 10, clientY: 10 });
  await h.flush();
  assert.deepEqual(h.menuLabels(), ['js.menu.preview', 'js.menu.newtab', 'js.menu.newtab', 'js.menu.sysopen', 'js.menu.copyabs']);

  h.doc.dispatchEvent({ type: 'click', target: protLink, button: 0, detail: 1, clientX: 10, clientY: 10 });
  await h.flush();
  assert.deepEqual(plain(h.previewOpens[0]), { path: '~/.ssh/id_rsa', options: { out: true } });

  h.doc.dispatchEvent({ type: 'click', target: goneLink, button: 0, detail: 1, clientX: 10, clientY: 10 });
  await h.flush();
  assert.deepEqual(plain(h.previewOpens[1]), { path: 'missing.md', options: null });

  h.doc.dispatchEvent({ type: 'click', target: binLink, button: 0, detail: 1, clientX: 10, clientY: 10 });
  await h.flush();
  assert.equal(h.previewOpens.length, 2);
  assert.deepEqual(h.menuLabels(), ['js.menu.newtab', 'js.menu.copyrel']);

  const lan = makeActionsHarness({ sysopen: false });
  const lanFile = lan.mkLink({ 'data-wl': 'file', 'data-rel': 'README.md', href: '/s/s1/file?path=README.md' });
  lan.doc.dispatchEvent({ type: 'click', target: lanFile, button: 0, detail: 1, clientX: 5, clientY: 5 });
  await lan.flush();
  assert.equal(lan.fetches.length, 0);
  assert.deepEqual(plain(lan.previewOpens), [{ path: 'README.md', options: null }]);
});

test('openOutsideTab distinguishes 403 protected vs 404 gone', () => {
  const calls = [
    (cb) => cb(false, 'HTTP 403', false, 403),
    (cb) => cb(false, 'root_protected: protected system or credential path is blocked'),
    (cb) => cb(false, 'not found', false, 404)
  ];
  const h = makeActionsHarness({
    postHandler: (route, payload, cb) => {
      assert.equal(route, 'fs/outside');
      calls.shift()(cb);
    }
  });
  h.openOutsideTab('~/.ssh/id_rsa.html');
  h.openOutsideTab('~/.aws/page.html');
  h.openOutsideTab('/tmp/missing.html');

  assert.deepEqual(h.toasts, ['js.preview.protected', 'js.preview.protected', 'js.preview.gone']);
  assert.equal(h.windowOpens.every((w) => w.handle.closed), true);
});

test('desktop Cmd+click probes directory vs file and stale/superseded probes are dropped', async () => {
  const desk = makeActionsHarness({
    userAgent: 'Mozilla/5.0 Werkschaft/0.55.1',
    fetchHandler: async () => ({ ok: true, status: 200, json: async () => ({ is_dir: true }) })
  });
  const folder = desk.mkLink({ 'data-wl': 'file', 'data-rel': 'pkg', href: '/s/s1/file?path=pkg' });
  desk.doc.dispatchEvent({ type: 'click', target: folder, button: 0, detail: 1, metaKey: true, clientX: 8, clientY: 9 });
  await desk.flush();
  assert.deepEqual(plain(desk.filesOpens), [{ root: '', dir: 'pkg' }]);

  let resolveFirst;
  const race = makeActionsHarness({
    fetchHandler: () => new Promise((r) => { resolveFirst = r; })
  });
  const dirA = race.mkLink({ 'data-wl': 'file', 'data-rel': 'a' });
  race.doc.dispatchEvent({ type: 'click', target: dirA, button: 0, detail: 1, clientX: 1, clientY: 1 });
  race.bumpEpoch();
  resolveFirst({ ok: true, status: 200, json: async () => ({ is_dir: true }) });
  await race.flush();
  assert.equal(race.filesOpens.length, 0);
});

test('preview.js renders distinct js.preview.protected (403) vs gone/missing (404) vs failed (500)', async () => {
  const h = makePreviewHarness((url, init) => {
    if (url.endsWith('/fs/outside')) {
      const body = JSON.parse(init.body);
      if (body.path.includes('.ssh')) return { ok: false, status: 403, json: async () => ({}) };
      if (body.path.includes('gone')) return { ok: false, status: 404, json: async () => ({}) };
      return { ok: false, status: 500, json: async () => ({}) };
    }
    if (url.includes('path=secret')) return { ok: false, status: 403, json: async () => ({}) };
    if (url.includes('path=absent')) return { ok: false, status: 404, json: async () => ({}) };
    return { ok: false, status: 502, json: async () => ({}) };
  });

  const cProtOut = h.win.WsPreview.open('~/.ssh/id_rsa', { out: true, keep: true });
  const cGoneOut = h.win.WsPreview.open('/tmp/gone.txt', { out: true, keep: true });
  const cFailOut = h.win.WsPreview.open('/tmp/err.txt', { out: true, keep: true });
  const cProtIn = h.win.WsPreview.open('secret', { keep: true });
  const cMissIn = h.win.WsPreview.open('absent', { keep: true });
  const cFailIn = h.win.WsPreview.open('broken', { keep: true });
  await h.flush();

  const noteText = (card) => card.body.children[0].children[0].textContent;
  assert.equal(noteText(cProtOut), 'js.preview.protected');
  assert.equal(noteText(cGoneOut), 'js.preview.gone');
  assert.equal(noteText(cFailOut), 'js.preview.failed');
  assert.equal(noteText(cProtIn), 'js.preview.protected');
  assert.equal(noteText(cMissIn), 'js.preview.missing');
  assert.equal(noteText(cFailIn), 'js.preview.failed');
});


test('attachment menu keeps URL targets out of filesystem routes', async () => {
  const h = makeActionsHarness();
  const href = '/s/abc123/attachment/0123456789abcdef-1.png';
  const a = h.mkLink({ 'data-wl': 'attachment', href });
  const menu = () => h.doc.dispatchEvent({ type: 'contextmenu', target: a, clientX: 10, clientY: 10 });
  menu();
  assert.deepEqual(h.menuLabels(), ['js.menu.preview', 'js.menu.newtab', 'js.menu.sysopen', 'js.menu.copyurl']);
  h.clickMenuLabel('js.menu.preview');
  assert.equal(h.previewOpens[0].path, href);
  menu(); h.clickMenuLabel('js.menu.sysopen');
  assert.deepEqual(plain(h.posts[0]), { route: 'open', payload: { target: href } });
  assert.equal(h.fetches.length, 0);
});

test('attachment previews fetch the clean route with same-origin credentials', async () => {
  for (const ext of ['png', 'txt']) {
    const href = '/s/abc123/attachment/0123456789abcdef-1.' + ext;
    const h = makePreviewHarness(() => ({ ok: true, text: async () => 'attachment text' }));
    h.win.WsPreview.open(href);
    await h.flush();
    assert.equal(h.fetches[0].url, href);
    assert.equal(h.fetches[0].init.credentials, 'same-origin');
  }
});
