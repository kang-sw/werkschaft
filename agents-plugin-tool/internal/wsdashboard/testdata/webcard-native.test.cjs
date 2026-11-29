// Run locally: node --test agents-plugin-tool/internal/wsdashboard/testdata/webcard-native.test.cjs
// The web card's isolated browser: the top page's relay (translation of a
// card's box into top-window coordinates, occlusion, frame visibility,
// release), the card frame's side (bounds, covers, lazy open, eviction),
// the card's routing in webcard.js, and the shell's cleanup hooks.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const read = f => fs.readFileSync(path.join(__dirname, '..', 'assets', f), 'utf8');
const plain = v => JSON.parse(JSON.stringify(v));

function el(over = {}) {
  const e = {
    tagName: 'DIV', className: '', children: [], attrs: {}, listeners: {}, hidden: false, disabled: false, style: {},
    textContent: '', innerHTML: '', title: '', value: '', src: '', rects: [1], box: { left: 0, top: 0, right: 100, bottom: 50 },
    parentElement: null, inert: false,
    appendChild(c) { this.children.push(c); c.parentElement = this; return c; },
    insertBefore(c, ref) { const i = this.children.indexOf(ref); this.children.splice(i < 0 ? this.children.length : i, 0, c); c.parentElement = this; return c; },
    setAttribute(k, v) { this.attrs[k] = String(v); }, getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
    hasAttribute(k) { return k in this.attrs; }, removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); },
    fire(t, ev = {}) { for (const fn of this.listeners[t] || []) fn(ev); },
    focus() {}, blur() {}, contains(x) { return x === this; },
    closest() { for (let n = this; n; n = n.parentElement) if (n.inert) return n; return null; },
    getClientRects() { return this.rects; }, getBoundingClientRect() { return this.box; },
  };
  return Object.assign(e, over);
}

// ---- the top page's relay ----------------------------------------------------------------
function relay({ send = true } = {}) {
  const calls = [], attrs = new Set(), classes = new Set(), overlays = [], observers = [];
  let listener = null;
  const bridge = {
    open: (...a) => { calls.push(['open', ...plain(a)]); return send; },
    navigate: (...a) => calls.push(['navigate', ...a]), setBounds: (id, r) => calls.push(['bounds', id, { ...r }]),
    setVisible: (...a) => calls.push(['visible', ...a]), goBack: (...a) => calls.push(['back', ...a]),
    goForward: (...a) => calls.push(['forward', ...a]), reload: (...a) => calls.push(['reload', ...a]),
    close: (...a) => calls.push(['close', ...a]), onState: fn => { listener = fn; return () => {}; },
  };
  class Observer {
    constructor(fn) { this.fn = fn; this.live = false; observers.push(this); }
    observe() { this.live = true; } disconnect() { this.live = false; }
  }
  const root = { hasAttribute: n => attrs.has(n), classList: { contains: n => classes.has(n) } };
  const document = { documentElement: root, querySelectorAll: () => overlays, addEventListener() {} };
  const ctx = { document, Object, Array, Map, WeakMap, Math, MutationObserver: Observer, innerWidth: 1400, innerHeight: 900, wsDaemonNativeBrowser: bridge };
  ctx.window = ctx;
  ctx.top = ctx;
  vm.createContext(ctx);
  vm.runInContext(read('dashboard-native-browser.js'), ctx);
  // Inside a vm context `window` is the context's global, not the sandbox object.
  const global = vm.runInContext('window', ctx);
  const shell = (left = 200, top = 100) => ({
    parent: global,
    frameElement: { getBoundingClientRect: () => ({ left, top, width: 800, height: 600 }), clientLeft: 0, clientTop: 0, offsetWidth: 800, offsetHeight: 600 },
  });
  return { host: ctx.WsNativeBrowser, calls, attrs, classes, overlays, observers, shell, emit: s => listener(s), ctx };
}
const BOX = { x: 10, y: 20, w: 300, h: 200 };

test('a box moves up through the frame element into the top window and is cut to it', () => {
  const { host } = relay();
  const chain = [{ left: 200, top: 100, width: 800, height: 600, clientLeft: 1, clientTop: 1, offsetWidth: 800, offsetHeight: 600 }];
  const view = { w: 1400, h: 900 };
  assert.deepEqual(plain(host.translate(chain, BOX, view)), { x: 211, y: 121, w: 300, h: 200 });
  assert.deepEqual(plain(host.translate([], BOX, view)), BOX, 'the top page itself needs no offset');
  const half = [{ ...chain[0], width: 400, height: 300 }];
  assert.deepEqual(plain(host.translate(half, BOX, view)), { x: 206, y: 111, w: 150, h: 100 }, 'a scaled frame scales the box');
  assert.deepEqual(plain(host.translate(chain, { x: 0, y: 0, w: 5000, h: 5000 }, view)), { x: 201, y: 101, w: 1199, h: 799 }, 'cut to the window');
  assert.equal(host.translate(chain, { x: 2000, y: 0, w: 10, h: 10 }, view), null, 'outside the window');
  assert.equal(host.translate([{ ...chain[0], left: -900 }], { x: 0, y: 0, w: 100, h: 100 }, view), null, 'frame scrolled out');
});

test('open makes the child at the translated place and ids are per frame', () => {
  const r = relay(), a = r.shell(), b = r.shell(300, 100);
  assert.equal(r.host.open(a, 'c1', 'https://example.com/', BOX, () => {}), true);
  assert.equal(r.host.open(b, 'c1', 'https://example.org/', BOX, () => {}), true);
  const [first, second] = r.calls.filter(c => c[0] === 'open');
  assert.deepEqual(first.slice(2), ['https://example.com/', { x: 210, y: 120, w: 300, h: 200 }, true]);
  assert.deepEqual(second.slice(2), ['https://example.org/', { x: 310, y: 120, w: 300, h: 200 }, true]);
  assert.notEqual(first[1], second[1], 'two frames never share a child');
  assert.equal(r.host.count(), 2);
});

test('a null box opens the child hidden and a failed send leaves no entry', () => {
  const r = relay();
  r.host.open(r.shell(), 'c1', 'https://example.com/', null, () => {});
  assert.deepEqual(r.calls[0].slice(3), [{ x: 0, y: 0, w: 0, h: 0 }, false]);
  const f = relay({ send: false });
  assert.equal(f.host.open(f.shell(), 'c1', 'https://example.com/', BOX, () => {}), false);
  assert.equal(f.host.count(), 0);
});

test('a popover, a dim, the rail, a modal and a dialog each hide the child and its return shows it', () => {
  const r = relay(), win = r.shell();
  r.host.open(win, 'c1', 'https://example.com/', BOX, () => {});
  const gid = r.calls[0][1];
  const cases = [
    ['data-fpopover', () => r.attrs.add('data-fpopover'), () => r.attrs.delete('data-fpopover')],
    ['data-fdim', () => r.attrs.add('data-fdim'), () => r.attrs.delete('data-fdim')],
    ['rail-open', () => r.classes.add('rail-open'), () => r.classes.delete('rail-open')],
    ['modal', () => r.overlays.push(el()), () => r.overlays.pop()],
  ];
  for (const [name, on, off] of cases) {
    r.calls.length = 0;
    on();
    r.host.place(win, 'c1', BOX);
    assert.deepEqual(r.calls, [['visible', gid, false]], name + ' hides');
    r.host.place(win, 'c1', BOX);
    assert.equal(r.calls.length, 1, name + ' hides once');
    off();
    r.calls.length = 0;
    r.host.place(win, 'c1', BOX);
    assert.deepEqual(r.calls, [['bounds', gid, { x: 210, y: 120, w: 300, h: 200 }], ['visible', gid, true]], name + ' shows at the place, then shows');
  }
  r.calls.length = 0;
  r.overlays.push(el({ hidden: true }), el({ rects: [] }));
  r.host.place(win, 'c1', BOX);
  assert.deepEqual(r.calls, [], 'an overlay that does not render covers nothing');
});

test('the relay watches the page only while a child exists and hides at once on a change', () => {
  const r = relay(), win = r.shell();
  r.host.open(win, 'c1', 'https://example.com/', BOX, () => {});
  assert.equal(r.observers.length, 2);
  assert.ok(r.observers.every(o => o.live));
  r.calls.length = 0;
  r.attrs.add('data-fpopover');
  r.observers[0].fn();
  assert.deepEqual(r.calls.map(c => c[0] + ':' + c[2]), ['visible:false']);
  r.host.close(win, 'c1');
  assert.ok(r.observers.every(o => !o.live), 'nothing is watched once the last child is gone');
});

test('a frame the shell hides takes its children out of sight until it is shown', () => {
  const r = relay(), win = r.shell(), other = r.shell(10, 10);
  r.host.open(win, 'c1', 'https://example.com/', BOX, () => {});
  r.host.open(other, 'c1', 'https://example.org/', BOX, () => {});
  const [g1, g2] = r.calls.filter(c => c[0] === 'open').map(c => c[1]);
  r.calls.length = 0;
  r.host.frameShown(win, false);
  assert.deepEqual(r.calls, [['visible', g1, false]], 'only that frame\'s child');
  r.host.place(win, 'c1', BOX);
  assert.equal(r.calls.length, 1, 'a hidden frame\'s place keeps it hidden');
  r.calls.length = 0;
  r.host.frameShown(win, true);
  assert.deepEqual(r.calls.map(c => c[0] + ':' + c[1]), ['bounds:' + g1, 'visible:' + g1]);
  assert.ok(!r.calls.some(c => c[1] === g2));
});

test('release closes every child of a frame and only that frame\'s', () => {
  const r = relay(), win = r.shell(), other = r.shell(10, 10);
  r.host.open(win, 'c1', 'https://example.com/', BOX, () => {});
  r.host.open(win, 'c2', 'https://example.com/2', BOX, () => {});
  r.host.open(other, 'c1', 'https://example.org/', BOX, () => {});
  const opens = r.calls.filter(c => c[0] === 'open').map(c => c[1]);
  r.calls.length = 0;
  r.host.release(win);
  assert.deepEqual(r.calls.map(c => c[0] + ':' + c[1]).sort(), ['close:' + opens[0], 'close:' + opens[1]].sort());
  assert.equal(r.host.count(), 1);
  r.host.place(win, 'c1', BOX);
  assert.equal(r.calls.length, 2, 'a released child is not placed again');
});

test('the native side\'s words reach the card under its own id and a closed child leaves', () => {
  const r = relay(), win = r.shell(), got = [];
  r.host.open(win, 'c1', 'https://example.com/', BOX, ev => got.push(plain(ev)));
  const gid = r.calls[0][1];
  r.emit({ id: gid, event: 'state', url: 'https://example.com/x', canGoBack: true });
  r.emit({ id: 'f9-zzz', event: 'state' });
  r.emit({ id: gid, event: 'closed', reason: 'evicted' });
  assert.deepEqual(got.map(g => [g.id, g.event]), [['c1', 'state'], ['c1', 'closed']]);
  assert.equal(got[0].url, 'https://example.com/x');
  assert.equal(r.host.count(), 0);
  r.calls.length = 0;
  r.host.place(win, 'c1', BOX);
  r.host.reload(win, 'c1');
  assert.deepEqual(r.calls, []);
});

// ---- the card frame's side ---------------------------------------------------------------
function frame({ bridge = true, wsCards = {} } = {}) {
  const calls = [], rafs = [], attrs = new Set(), overlays = [], windowListeners = {}, docListeners = {};
  const host = {
    on: bridge, readyFns: [], cb: null,
    ready() { return this.on; }, onReady(fn) { this.readyFns.push(fn); },
    open(win, id, url, box, cb) { calls.push(['open', id, url, plain(box)]); this.cb = cb; return true; },
    place(win, id, box) { calls.push(['place', id, plain(box)]); },
    navigate(win, id, url) { calls.push(['navigate', id, url]); }, goBack(win, id) { calls.push(['back', id]); },
    goForward(win, id) { calls.push(['forward', id]); }, reload(win, id) { calls.push(['reload', id]); },
    close(win, id) { calls.push(['close', id]); }, release() { calls.push(['release']); },
  };
  const document = {
    documentElement: { hasAttribute: n => attrs.has(n), getAttribute: () => null }, body: el(), activeElement: null,
    querySelectorAll: () => overlays, createElement: tag => el({ tagName: tag.toUpperCase() }), getElementById: () => null,
    querySelector: () => null, addEventListener: (t, fn) => { (docListeners[t] ||= []).push(fn); },
  };
  const ctx = {
    document, URL, JSON, Math, Array, String, wsT: (k, ...a) => k + (a.length ? ':' + a.join(',') : ''),
    setTimeout: () => 0, clearTimeout() {},
    requestAnimationFrame: fn => { rafs.push(fn); return rafs.length; }, innerWidth: 1000, innerHeight: 800,
    getComputedStyle: e => e.style, addEventListener: (t, fn) => { (windowListeners[t] ||= []).push(fn); },
    top: { WsNativeBrowser: host }, WsCards: { icon: n => '<svg>' + n + '</svg>', ...wsCards },
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(read('webcard-native.js'), ctx);
  const frames = () => { const n = rafs.splice(0); n.forEach(f => f()); };
  return { WN: ctx.WsWebNative, host, calls, attrs, overlays, windowListeners, docListeners, ctx, frames };
}

test('external is an http(s) page off this machine', () => {
  const { WN } = frame();
  for (const u of ['https://example.com/', 'http://example.org:8080/x', 'https://192.168.1.5/']) assert.equal(WN.external(u), true, u);
  for (const u of ['http://localhost:5173/', 'https://127.0.0.1/', 'http://[::1]:3000/', 'ftp://example.com/', 'file:///etc/passwd', 'javascript:1', 'docs/index.html', '']) {
    assert.equal(WN.external(u), false, u);
  }
});

test('a child is made once the card shows, never for a card out of view', () => {
  const f = frame(), slot = el({ rects: [] }), events = [];
  const c = f.WN.attach(slot, ev => events.push(ev));
  c.start('https://example.com/');
  f.frames();
  assert.deepEqual(f.calls, [], 'a folded or off-page card holds no child');
  slot.rects = [1];
  f.frames();
  assert.equal(f.calls.length, 1);
  assert.deepEqual(f.calls[0].slice(2), ['https://example.com/', { x: 0, y: 0, w: 100, h: 50 }]);
  slot.box = { left: 5, top: 6, right: 105, bottom: 56 };
  f.frames();
  assert.deepEqual(f.calls[1].slice(2), [{ x: 5, y: 6, w: 100, h: 50 }]);
  assert.equal(c.opened(), true);
});

test('what stands over the card hides the child: gallery, popover, modal, drag', () => {
  let dragging = false;
  const f = frame({ wsCards: { dragging: () => dragging } }), slot = el(), page = el();
  slot.parentElement = page;
  const shows = () => f.WN.measure(slot) !== null;
  assert.equal(shows(), true);
  page.inert = true;
  assert.equal(shows(), false, 'an inactive gallery page is inert');
  page.inert = false;
  for (const attr of ['data-gal-away', 'data-lifted']) {
    f.attrs.add(attr);
    assert.equal(shows(), false, attr);
    f.attrs.delete(attr);
  }
  dragging = true;
  assert.equal(shows(), false, 'a card drag');
  dragging = false;
  const dialog = el();
  f.overlays.push(dialog);
  assert.equal(shows(), false, 'an open dialog, an aria-modal element, or the drop overlay');
  dialog.hidden = true;
  assert.equal(shows(), true, 'a hidden overlay covers nothing');
  dialog.hidden = false; dialog.rects = [];
  assert.equal(shows(), true);
  slot.rects = [];
  assert.equal(shows(), false, 'a folded card');
});

test('clipping parents cut the box and a card scrolled out hides the child', () => {
  const f = frame(), slot = el({ box: { left: 10, top: 100, right: 410, bottom: 400 } });
  const pane = el({ style: { overflowX: 'hidden', overflowY: 'auto' }, box: { left: 0, top: 0, right: 300, bottom: 250 } });
  const inner = el({ style: { overflowX: 'visible', overflowY: 'visible' }, box: { left: -999, top: -999, right: -1, bottom: -1 } });
  slot.parentElement = inner;
  inner.parentElement = pane;
  assert.deepEqual(plain(f.WN.measure(slot)), { x: 10, y: 100, w: 290, h: 150 }, 'cut to the clipping pane, a plain parent clips nothing');
  pane.box = { left: 0, top: 500, right: 300, bottom: 700 };
  assert.equal(f.WN.measure(slot), null, 'scrolled out of the pane');
  pane.box = { left: 0, top: 0, right: 300, bottom: 250 };
  slot.box = { left: 0, top: 900, right: 100, bottom: 1000 };
  assert.equal(f.WN.measure(slot), null, 'below the viewport');
});

test('a hidden session frame hides its children and a shown one places them again', () => {
  const f = frame(), slot = el(), c = f.WN.attach(slot, () => {});
  c.start('https://example.com/');
  f.frames();
  f.calls.length = 0;
  f.WN.frameHidden(true);
  assert.deepEqual(f.calls.map(x => [x[0], x[2]]), [['place', null]]);
  f.frames();
  f.calls.length = 0;
  f.frames();
  assert.deepEqual(f.calls, [], 'a hidden frame runs no loop');
  f.WN.frameHidden(false);
  assert.deepEqual(f.calls.map(x => [x[0], x[2]]), [['place', { x: 0, y: 0, w: 100, h: 50 }]]);
});

test('an evicted child is not made again until the card asks, and then under a new id', () => {
  const f = frame(), slot = el(), events = [], c = f.WN.attach(slot, ev => events.push(ev.event));
  c.start('https://example.com/');
  f.frames();
  const id = f.calls[0][1];
  f.host.cb({ id, event: 'state', url: 'https://example.com/' });
  f.host.cb({ id, event: 'closed', reason: 'evicted' });
  assert.equal(c.opened(), false);
  f.calls.length = 0;
  f.frames(); f.frames();
  assert.deepEqual(f.calls, [], 'no thrash between cards over the three children');
  c.start('https://example.com/');
  assert.equal(f.calls[0][0], 'open');
  assert.notEqual(f.calls[0][1], id);
  assert.deepEqual(events, ['state', 'closed']);
});

test('a child that never came up is not retried, one that did keeps its place', () => {
  const f = frame(), slot = el(), c = f.WN.attach(slot, () => {});
  c.start('https://example.com/');
  f.frames();
  f.host.cb({ event: 'error', code: 'needs_macos_14' });
  f.calls.length = 0;
  f.frames(); f.frames();
  assert.deepEqual(f.calls, []);
  c.start('https://example.com/');
  assert.equal(f.calls[0][0], 'open');
  f.host.cb({ event: 'state', url: 'https://example.com/' });
  f.host.cb({ event: 'error', code: 'private_address' });
  assert.equal(c.opened(), true, 'a refused navigation leaves the child where it was');
});

test('navigation, history and reload go to the open child and a closed card is gone', () => {
  const f = frame(), slot = el(), c = f.WN.attach(slot, () => {});
  c.start('https://example.com/');
  f.frames();
  const id = f.calls[0][1];
  f.calls.length = 0;
  c.start('https://example.com/next');
  c.back(); c.forward(); c.reload();
  assert.deepEqual(f.calls, [['navigate', id, 'https://example.com/next'], ['back', id], ['forward', id], ['reload', id]]);
  c.close();
  assert.deepEqual(f.calls.at(-1), ['close', id]);
  f.calls.length = 0;
  f.frames();
  assert.deepEqual(f.calls, []);
});

test('a frame that unloads releases its children', () => {
  const f = frame(), c = f.WN.attach(el(), () => {});
  c.start('https://example.com/');
  f.frames();
  f.calls.length = 0;
  f.windowListeners.pagehide.forEach(fn => fn());
  assert.deepEqual(f.calls, [['release']]);
  f.frames();
  assert.deepEqual(f.calls, [['release']], 'and runs no loop for them');
});

test('without the bridge the view says to use the system browser, with it the chrome shows', () => {
  const f = frame({ bridge: false }), notes = [], row = el(), bar = el(), body = el();
  const v = f.WN.view({ row, bar, body, note: t => notes.push(t), saved() {}, paint() {} });
  v.show('https://example.com/');
  assert.deepEqual(notes, ['js.web.native.plain']);
  assert.equal(row.children[0].hidden, true, 'no chrome without a native browser');
  f.frames();
  assert.deepEqual(f.calls, []);
  v.show('https://example.com/');
  assert.equal(f.host.readyFns.length, 1, 'one wait for the bridge, however often it is asked');
  f.host.on = true;
  f.host.readyFns[0]();
  assert.equal(row.children[0].hidden, false);
  f.frames();
  assert.equal(f.calls[0][0], 'open');
});

test('the view follows the child: history buttons, record, blocked notice, errors', () => {
  const f = frame(), notes = [], saved = [], row = el(), bar = el(), body = el();
  const v = f.WN.view({ row, bar, body, note: t => notes.push(t), saved: u => saved.push(u), paint() {} });
  v.show('https://example.com/');
  f.frames();
  const chrome = row.children[0], [badge, back, fwd] = chrome.children;
  assert.equal(badge.textContent, 'js.web.native.badge');
  assert.equal(back.disabled && fwd.disabled, true);
  f.host.cb({ event: 'state', url: 'https://example.com/b', title: 'B', canGoBack: true, canGoForward: false });
  assert.deepEqual(saved, ['https://example.com/b']);
  assert.equal(back.disabled, false);
  assert.equal(fwd.disabled, true);
  back.fire('click');
  assert.equal(f.calls.at(-1)[0], 'back');
  f.host.cb({ event: 'blocked', url: 'http://10.0.0.1/', code: 'private_address' });
  assert.equal(notes.at(-1), 'js.web.native.blocked');
  f.host.cb({ event: 'error', code: 'needs_macos_14' });
  assert.equal(notes.at(-1), 'js.web.native.old');
  f.host.cb({ event: 'error', code: 'create_failed' });
  assert.equal(notes.at(-1), 'js.web.native.fail');
  f.host.cb({ event: 'error', code: 'loopback' });
  assert.equal(notes.at(-1), 'js.web.native.refused');
  f.host.cb({ event: 'closed', reason: 'evicted' });
  assert.equal(notes.at(-1), 'js.web.native.evicted');
  v.stop();
  assert.equal(v.on, false);
  assert.equal(chrome.hidden, true);
});

// ---- the card in webcard.js ---------------------------------------------------------------
function card({ bridge = true } = {}) {
  const f = frame({ bridge }), posts = [], opened = [], kinds = {}, list = [];
  const WsCards = {
    icon: n => '<svg>' + n + '</svg>', register: (n, k) => { kinds[n] = k; }, list: kind => list.filter(c => !kind || c.kind === kind),
    open: (kind, data) => { const c = make(kind, data); kinds[kind].open(c); return c; },
  };
  function make(kind, data) {
    const c = {
      kind, data, body: el(), saved: 0, shown: 0, title(p) { this.head = p; }, save() { this.saved++; }, show() { this.shown++; }, fold() {},
      actions(acts) { this.acts = acts; return acts.map(a => { const b = el(); b.className = a.cls || ''; b.addEventListener('click', () => a.run(c)); return b; }); },
    };
    list.push(c);
    return c;
  }
  Object.assign(f.ctx, {
    WsCards: { ...f.ctx.WsCards, ...WsCards }, setTimeout: () => 0, open: (...a) => opened.push(a),
    location: { origin: 'http://localhost:4242', hostname: 'localhost', port: '4242', protocol: 'http:' },
  });
  f.ctx.document.documentElement.hasAttribute = n => n === 'data-sysopen' || f.attrs.has(n);
  f.ctx.document.documentElement.getAttribute = n => (n === 'data-rid' ? 'rid1' : null);
  vm.runInContext(read('webcard.js'), f.ctx);
  f.ctx.WsWeb.setup({ rid: 'rid1', toast() {}, post: (route, body, done) => posts.push({ route, body: plain(body), done }) });
  return { ...f, api: f.ctx.WsWeb, kinds, posts, opened };
}
const frameOf = c => c.w.frame;

test('an external page opens in the isolated browser, with the same {url} record and no proxy registration', () => {
  const t = card(), c = t.api.open({ url: 'https://example.com/a' });
  assert.deepEqual(t.posts, [], 'the proxy is not asked');
  assert.equal(frameOf(c).hidden, true);
  assert.deepEqual(plain(c.data), { url: 'https://example.com/a' });
  t.frames();
  assert.equal(t.calls[0][0], 'open');
  assert.equal(t.calls[0][2], 'https://example.com/a');
  assert.equal(c.w.tab.title, 'js.web.native.system');
  assert.equal(c.w.tab.disabled, false, 'open in the system browser');
  t.host.cb({ id: t.calls[0][1], event: 'state', url: 'https://example.com/b', canGoBack: true });
  assert.deepEqual(plain(c.data), { url: 'https://example.com/b' }, 'the record follows the page');
  assert.ok(c.saved >= 1);
  assert.equal(c.w.bar.value, 'https://example.com/b');
});

test('a loopback page still goes through the proxy and leaves the isolated browser', () => {
  const t = card(), c = t.api.open({ url: 'https://example.com/a' });
  t.frames();
  const id = t.calls[0][1];
  c.w.bar.value = 'http://localhost:5173/x';
  c.w.bar.fire('keydown', { key: 'Enter', preventDefault() {} });
  assert.deepEqual(t.posts.map(p => [p.route, p.body]), [['web', { url: 'http://localhost:5173/x' }]]);
  assert.deepEqual(t.calls.at(-1), ['close', id]);
  assert.equal(c.w.tab.title, 'js.web.tab');
  const p = t.card2 = card();
  const dev = p.api.open({ url: 'http://localhost:5173/' });
  assert.equal(p.posts.length, 1, 'a localhost card is the proxy\'s alone');
  assert.equal(dev.w.ext.on, false);
});

test('without the desktop bridge an external page says to open it in the system browser', () => {
  const t = card({ bridge: false }), c = t.api.open({ url: 'https://example.com/a' });
  assert.deepEqual(t.posts, []);
  assert.equal(c.w.note.hidden, false);
  assert.equal(c.w.note.textContent, 'js.web.native.plain');
  assert.equal(c.w.tab.title, 'js.web.native.system');
  c.w.tab.fire('click');
  assert.deepEqual(t.opened, [['https://example.com/a', '_blank', 'noopener']]);
});

test('closing the card, and reloading a card whose child was evicted', () => {
  const t = card(), c = t.api.open({ url: 'https://example.com/a' });
  t.frames();
  const id = t.calls[0][1];
  c.w.pick?.fire?.('click');
  t.kinds.web.close(c);
  assert.deepEqual(t.calls.at(-1), ['close', id]);
  const u = card(), d = u.api.open({ url: 'https://example.com/a' });
  u.frames();
  const first = u.calls[0][1];
  u.host.cb({ id: first, event: 'state', url: 'https://example.com/a' });
  d.acts.find(a => a.icon === 'refresh-cw').run(d);
  assert.deepEqual(u.calls.at(-1), ['reload', first], 'an open child reloads in place');
  u.host.cb({ id: first, event: 'closed', reason: 'evicted' });
  assert.equal(d.w.note.textContent, 'js.web.native.evicted');
  d.acts.find(a => a.icon === 'refresh-cw').run(d);
  assert.equal(u.calls.at(-1)[0], 'open');
  assert.notEqual(u.calls.at(-1)[1], first);
  assert.equal(d.w.note.textContent, '');
});

// ---- the shell's hooks --------------------------------------------------------------------
function funcs(src, ...names) {
  return names.map(n => {
    const m = new RegExp('\\n  function ' + n + '\\(.*?\\n  \\}\\n', 's').exec(src);
    assert.ok(m, n + ' is in the shell host');
    return m[0];
  }).join('');
}

test('a frame the shell drops from its session cache closes its native children first', () => {
  const src = funcs(read('dashboard-shell-host.js'), 'shNative', 'shDrop');
  const order = [], win = { id: 'w' };
  const ctx = {
    shHandoff: null, shFrames: [], shWant: null, window: { WsNativeBrowser: { release: w => order.push(['release', w.id]), frameShown: (w, s) => order.push(['shown', w.id, s]) } },
    clearTimeout() {},
  };
  const ent = { el: { contentWindow: win, remove: () => order.push(['remove']) }, headTimer: null };
  ctx.shFrames.push(ent);
  vm.createContext(ctx);
  vm.runInContext(src + '\nthis.drop = shDrop; this.show = shNative;', ctx);
  ctx.drop(ent);
  assert.deepEqual(order, [['release', 'w'], ['remove']]);
  ctx.show(ent, false);
  assert.deepEqual(order.at(-1), ['shown', 'w', false]);
  // A frame already unloading must not stop the drop.
  const broken = { el: { get contentWindow() { throw new Error('unloading'); }, remove: () => order.push(['removed broken']) } };
  ctx.shFrames.push(broken);
  ctx.drop(broken);
  assert.deepEqual(order.at(-1), ['removed broken']);
});

test('the shell shows and hides frames to the relay, and a frame\'s own hide reaches its cards', () => {
  const host = read('dashboard-shell-host.js');
  const show = /function shShow\(.*?\n  \}\n/s.exec(host)[0];
  assert.ok(show.indexOf('shNative(ent, true)') > 0 && show.indexOf('shNative(was, false)') > show.indexOf('shNative(ent, true)'));
  const bridge = read('dashboard-shell-bridge.js');
  assert.match(bridge, /function hideFrameNow\(\) \{\n\s+shHidden = true;\n\s+if \(window\.WsWebNative\) window\.WsWebNative\.frameHidden\(true\);/);
  assert.match(bridge, /shHidden = false;\n\s+if \(window\.WsWebNative\) window\.WsWebNative\.frameHidden\(false\);/);
});
