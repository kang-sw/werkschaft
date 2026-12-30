// Run locally: node agents-plugin-tool/internal/wsdashboard/testdata/webcard.test.cjs
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const caps = fs.readFileSync(path.join(__dirname, '../assets/dashboard-desktop-caps.js'), 'utf8');
const source = fs.readFileSync(path.join(__dirname, '../assets/webcard.js'), 'utf8');
const HOST = 'http://localhost:4242', PROXY = 'http://localhost:5555';

// A fake element: enough of the DOM for the card's body, its header
// buttons, and the "+ Web" popover.
function el(tag) {
  const e = {
    tagName: tag.toUpperCase(), className: '', children: [], attrs: {}, listeners: {}, hidden: false, value: '', style: {},
    textContent: '', innerHTML: '', disabled: false, title: '', src: '', contentWindow: null,
    remove() { this.parentNode.children = this.parentNode.children.filter(c => c !== this); this.parentNode = null; },
    appendChild(c) { this.children.push(c); c.parentNode = this; return c; },
    setAttribute(k, v) { this.attrs[k] = String(v); }, getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
    hasAttribute(k) { return k in this.attrs; }, removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); },
    fire(t, ev = {}) {
      let result;
      for (const fn of this.listeners[t] || []) result = fn(ev);
      if (ev.bubbles && this.parentNode) this.parentNode.fire(t, ev);
      return result;
    },
    click() { return this.fire('click'); },
    focus() {}, blur() {}, contains(x) { return x === this; }, getBoundingClientRect() { return { left: 100 }; },
  };
  return e;
}

// boot runs webcard.js on a fake session page and returns the kind, the
// window's message listeners, and recorders for the page hooks.
function boot({ sysopen = true, port = '4242', composer = true, top, shell = {} } = {}) {
  const posts = [], picks = [], consoles = [], toasts = [], opened = [], timers = [], winListeners = [];
  const kinds = {}, list = [];
  const attrs = { 'data-rid': 'rid1', 'data-mode': 'live' }, slot = el('span');
  if (sysopen) attrs['data-sysopen'] = '1';
  const document = {
    documentElement: { hasAttribute: n => n in attrs, getAttribute: n => attrs[n] ?? null },
    createElement: el, body: el('body'), activeElement: null,
    getElementById: id => id === 'board-web-slot' ? slot : null, querySelector: () => null, addEventListener() {},
  };
  const WsCards = {
    icon: n => '<svg>' + n + '</svg>',
    register: (name, k) => { kinds[name] = k; },
    list: kind => list.filter(c => !kind || c.kind === kind),
    open: (kind, data) => { const c = card(kind, data); kinds[kind].open(c); return c; },
  };
  function card(kind, data) {
    const c = {
      id: 'card' + list.length, kind, data, body: el('div'), saved: 0, shown: 0,
      title(p) { this.head = p; }, save() { this.saved++; }, show() { this.shown++; }, fold() {},
      actions(acts) {
        this.acts = acts;
        return acts.map(a => { const b = el('button'); b.className = a.cls || ''; b.addEventListener('click', () => a.run(c)); return b; });
      },
    };
    list.push(c);
    return c;
  }
  const ctx = {
    document, WsCards, URL, JSON, Math, String, Array, top, crypto: require('node:crypto').webcrypto, ...shell,
    location: { origin: HOST, hostname: 'localhost', port, protocol: 'http:', href: HOST + '/s/rid1' },
    wsT: (k, ...a) => k + (a.length ? ':' + a.join(',') : ''),
    setTimeout: fn => timers.push(fn),
    clearTimeout: id => { timers[id - 1] = null; },
    removeEventListener(type, fn) {
      const i = winListeners.findIndex(l => l.type === type && l.fn === fn);
      if (i >= 0) winListeners.splice(i, 1);
    },
    addEventListener: (type, fn) => winListeners.push({ type, fn }),
    open: (...a) => opened.push(a), getComputedStyle: () => ({ right: '0' }),
  };
  ctx.window = ctx;
  ctx.top ||= ctx;
  vm.createContext(ctx);
  vm.runInContext(caps, ctx);
  vm.runInContext(source, ctx);
  const api = ctx.WsWeb;
  if (api) api.setup({
    rid: 'rid1', toast: t => toasts.push(t),
    post: (route, body, done) => posts.push({ route, body: JSON.parse(JSON.stringify(body)), done }),
    ...(composer ? { addPick: p => { picks.push(JSON.parse(JSON.stringify(p))); return true; }, addConsole: c => { consoles.push(JSON.parse(JSON.stringify(c))); return true; } } : {}),
  });
  const message = (source, origin, data) => { for (const l of winListeners) if (l.type === 'message') l.fn({ source, origin, data }); };
  const tick = () => { timers.splice(0).forEach(fn => fn?.()); };
  const fire = type => winListeners.slice().forEach(l => { if (l.type === type) l.fn({ type }); });
  return { ctx, attrs, slot, fire, api, kinds, list, posts, picks, consoles, toasts, opened, message, tick, card };
}

// openCard opens a card on target t, answers its registration with reg,
// and gives its iframe a window that records what the card posts.
function openCard(b, t, reg) {
  const c = b.api.open(t);
  const frame = c.w.frame, sent = [];
  frame.contentWindow = { postMessage(m, origin) { sent.push({ m: JSON.parse(JSON.stringify(m)), origin }); } };
  if (reg) b.posts.shift().done(true, reg);
  return { c, frame, win: frame.contentWindow, sent };
}
const DEV = { id: 'abc', kind: 'dev', base: 'http://localhost:5173', path: '/settings' };
const STATIC = { id: 'def', kind: 'static', base: 'docs/site', path: '/index.html' };
function ready(b, o, p) {
  b.message(o.win, HOST, { wsWeb: 'frame', proxy: PROXY });
  b.message(o.win, HOST, { wsWeb: 'ready', path: p });
}
function button(o, cls) { return o.c.w[cls]; }

test('the kind registers only on a page for a viewer on this machine', () => {
  assert.equal(boot({ sysopen: false }).api, undefined);
  const b = boot();
  assert.ok(b.kinds.web);
  assert.equal(b.kinds.web.base, 420);
});

test('open registers the target and points the frame at its wrapper', () => {
  const b = boot();
  const c = b.api.open({ url: 'http://localhost:5173/settings' });
  assert.match(c.w.instance, /^[A-Za-z0-9_-]{1,128}$/);
  assert.deepEqual(b.posts.map(p => [p.route, p.body]), [['web', { url: 'http://localhost:5173/settings', card_instance_id: c.w.instance }]]);
  b.posts.shift().done(true, DEV);
  assert.equal(c.w.frame.src, '/s/rid1/web/abc?p=%2Fsettings');
  assert.deepEqual(JSON.parse(JSON.stringify(c.data)), { url: 'http://localhost:5173/settings' }, 'the record is the target, never the id');
});

test('a refused registration shows its reason in the card', () => {
  const b = boot();
  const c = b.api.open({ url: 'http://localhost:4242/' });
  b.posts.shift().done(false, 'port 4242 is the dashboard\'s own');
  assert.equal(c.w.note.hidden, false);
  assert.equal(c.w.note.textContent, 'js.web.failed:port 4242 is the dashboard\'s own');
  assert.equal(c.w.frame.hidden, true);
});

test('the host drops a message from another origin, another frame, or the inner page', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/settings' }, DEV);
  const inner = {};
  b.message(o.win, 'http://localhost:6666', { wsWeb: 'frame', proxy: PROXY });
  b.message(o.win, PROXY, { wsWeb: 'ready', path: '/' });
  b.message({}, HOST, { wsWeb: 'ready', path: '/' });
  b.message(inner, PROXY, { wsWeb: 'ready', path: '/' });
  b.message(inner, HOST, { wsWeb: 'ready', path: '/' });
  b.message(null, HOST, { wsWeb: 'ready', path: '/' });
  for (const data of [null, 'ready', { wsWeb: 1 }]) b.message(o.win, HOST, data);
  assert.equal(o.c.w.ready, false);
  assert.equal(o.c.w.proxy, '');
  b.message(o.win, HOST, { wsWeb: 'ready', path: '/' });
  assert.equal(o.c.w.ready, true);
});

test('a frame message naming a proxy off this host name is ignored', () => {
  const b = boot();
  const o = openCard(b, { path: 'docs/site/index.html' }, STATIC);
  for (const proxy of ['http://evil.example', 'http://evil.example:5555', 'https://localhost:5555', 'http://localhost:5555/x',
    'http://localhost.evil.example:5555', 'http://127.0.0.1:5555', 'http://localhost:', 'http://localhost:5555 ', 7, null]) {
    b.message(o.win, HOST, { wsWeb: 'frame', proxy });
  }
  assert.equal(o.c.w.proxy, '');
  assert.equal(o.c.w.framed, false);
  b.message(o.win, HOST, { wsWeb: 'frame', proxy: PROXY });
  assert.equal(o.c.w.proxy, PROXY);
});

test('host posts name this page origin, never "*"', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/settings' }, DEV);
  ready(b, o, '/settings');
  button(o, 'pick').fire('click');
  button(o, 'att').fire('click');
  assert.deepEqual(o.sent, [
    { m: { wsWeb: 'pick', on: true }, origin: HOST },
    { m: { wsWeb: 'attach' }, origin: HOST },
  ]);
});

test('pick and attach wait for the current page to answer', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  assert.equal(button(o, 'pick').disabled, true);
  assert.equal(button(o, 'pick').title, 'js.web.unavailable');
  button(o, 'pick').fire('click');
  assert.deepEqual(o.sent, []);
  ready(b, o, '/');
  assert.equal(button(o, 'pick').disabled, false);
  assert.equal(button(o, 'pick').title, 'js.web.pick');
});

test('a pick adds one pick with the dev page URL', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/settings' }, DEV);
  ready(b, o, '/settings');
  b.message(o.win, HOST, { wsWeb: 'pick', path: '/settings?tab=2', selector: '#save', text: 'Save' });
  assert.deepEqual(b.picks, [], 'a pick the user did not ask for is dropped');
  button(o, 'pick').fire('click');
  b.message(o.win, HOST, { wsWeb: 'picking', on: true });
  assert.equal(button(o, 'pick').getAttribute('aria-pressed'), 'true');
  b.message(o.win, HOST, { wsWeb: 'pick', path: '/settings?tab=2', selector: '#save', text: 'Save' });
  b.message(o.win, HOST, { wsWeb: 'picking', on: false });
  b.message(o.win, HOST, { wsWeb: 'pick', path: '/settings', selector: '#again', text: '' });
  assert.deepEqual(b.picks, [{ url: 'http://localhost:5173/settings?tab=2', selector: '#save', text: 'Save' }]);
  assert.equal(button(o, 'pick').getAttribute('aria-pressed'), 'false');
});

test('Escape on the pick toggle ends pick mode', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  ready(b, o, '/');
  let prevented = 0;
  const esc = { key: 'Escape', preventDefault() { prevented++; } };
  button(o, 'pick').fire('keydown', esc);
  assert.equal(prevented, 0, 'Escape with pick mode off is left to the page');
  button(o, 'pick').fire('click');
  b.message(o.win, HOST, { wsWeb: 'picking', on: true });
  button(o, 'pick').fire('keydown', { key: 'Enter', preventDefault() { prevented++; } });
  button(o, 'pick').fire('keydown', esc);
  assert.equal(prevented, 1);
  assert.deepEqual(o.sent.map(s => s.m), [{ wsWeb: 'pick', on: true }, { wsWeb: 'pick', on: false }]);
  assert.ok(o.sent.every(s => s.origin === HOST));
  b.message(o.win, HOST, { wsWeb: 'picking', on: false });
  b.message(o.win, HOST, { wsWeb: 'pick', path: '/', selector: '#late', text: '' });
  assert.deepEqual(b.picks, [], 'a pick after Escape is dropped');
});

test('a static pick names the workspace path', () => {
  const b = boot();
  const o = openCard(b, { path: 'docs/site/index.html' }, STATIC);
  ready(b, o, '/index.html');
  button(o, 'pick').fire('click');
  b.message(o.win, HOST, { wsWeb: 'pick', path: '/my%20page.html#top', selector: 'html > body:nth-of-type(1)', text: '' });
  assert.deepEqual(b.picks, [{ url: 'docs/site/my page.html#top', selector: 'html > body:nth-of-type(1)', text: '' }]);
  const root = boot();
  const r = openCard(root, { path: 'a.html' }, { id: 'r', kind: 'static', base: '', path: '/a.html' });
  ready(root, r, '/a.html');
  button(r, 'pick').fire('click');
  root.message(r.win, HOST, { wsWeb: 'pick', path: '/a.html', selector: '#x', text: 'x' });
  assert.equal(root.picks[0].url, 'a.html');
});

test('attach adds one console block and resets the badge', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  ready(b, o, '/');
  b.message(o.win, HOST, { wsWeb: 'errors', count: 3 });
  assert.equal(o.c.w.badge.hidden, false);
  assert.equal(o.c.w.badge.textContent, '3');
  b.message(o.win, HOST, { wsWeb: 'console', path: '/', lines: ['a'] });
  assert.deepEqual(b.consoles, [], 'a console block nobody asked for is dropped');
  button(o, 'att').fire('click');
  b.message(o.win, HOST, { wsWeb: 'console', path: '/', lines: ['TypeError: x', 'boom', 7] });
  b.message(o.win, HOST, { wsWeb: 'errors', count: 0 });
  assert.deepEqual(b.consoles, [{ url: 'http://localhost:5173/', lines: ['TypeError: x', 'boom'] }]);
  assert.equal(o.c.w.badge.hidden, true);
  button(o, 'att').fire('click');
  b.message(o.win, HOST, { wsWeb: 'console', path: '/', lines: [] });
  assert.equal(b.consoles.length, 1, 'an empty attach adds nothing');
  assert.deepEqual(b.toasts, ['js.web.noerrors']);
});

test('gone registers again once, then shows the failure', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  ready(b, o, '/x');
  b.message(o.win, HOST, { wsWeb: 'gone' });
  assert.deepEqual(b.posts.map(p => p.body), [{ url: 'http://localhost:5173/x', card_instance_id: o.c.w.instance }]);
  b.posts.shift().done(true, { id: 'abc', kind: 'dev', base: DEV.base, path: '/x' });
  b.message(o.win, HOST, { wsWeb: 'gone' });
  assert.equal(b.posts.length, 0, 'a second gone with no frame between does not register again');
  assert.equal(o.c.w.note.textContent, 'js.web.lost');
});

test('a load with no frame message registers again once', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  o.frame.fire('load');
  b.tick();
  assert.equal(b.posts.length, 1, 'a wrapper that never posted frame (a 404) registers again');
  b.posts.shift().done(true, DEV);
  o.frame.fire('load');
  b.tick();
  assert.equal(b.posts.length, 0);
  assert.equal(o.c.w.note.textContent, 'js.web.lost');
  // A wrapper that comes up resets the retry.
  b.message(o.win, HOST, { wsWeb: 'frame', proxy: PROXY });
  o.frame.fire('load');
  b.tick();
  assert.equal(b.posts.length, 0);
  assert.equal(o.c.w.note.hidden, true);
  o.frame.fire('load');
  b.tick();
  assert.equal(b.posts.length, 1);
});

test('a load soon after the last one does not register again', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  ready(b, o, '/');
  o.frame.fire('load');
  // Within the settle time the address bar moves the wrapper, which comes up.
  o.c.w.bar.value = 'http://localhost:5173/next';
  o.c.w.bar.fire('keydown', { key: 'Enter', preventDefault() {} });
  ready(b, o, '/next');
  o.frame.fire('load');
  b.tick();
  assert.equal(b.posts.length, 0, 'the first load\'s check took the second load\'s frame message');
  assert.equal(o.frame.src, '/s/rid1/web/abc?p=%2Fnext');
});

test('the record follows the page the card shows', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  ready(b, o, '/a?b=1#c');
  assert.deepEqual(JSON.parse(JSON.stringify(o.c.data)), { url: 'http://localhost:5173/a?b=1#c' });
  const s = boot();
  const st = openCard(s, { path: 'docs/site/index.html' }, STATIC);
  ready(s, st, '/other.html?x=1');
  assert.deepEqual(JSON.parse(JSON.stringify(st.c.data)), { path: 'docs/site/other.html' });
  ready(s, st, '/sub/deeper.html');
  assert.deepEqual(JSON.parse(JSON.stringify(st.c.data)), { path: 'docs/site/other.html' }, 'a deeper page keeps the record');
  // The page posts the path: an encoded separator or a dot step never moves
  // the record out of the registered directory.
  for (const forged of ['/..%2Fother%2Fx.html', '/..%5Cx.html', '/sub%2Fx.html', '/..', '/%2E%2E', '/.', '/%E0%A4%A.html', '/a%00.html']) {
    ready(s, st, forged);
    assert.deepEqual(JSON.parse(JSON.stringify(st.c.data)), { path: 'docs/site/other.html' }, 'forged ' + forged);
  }
  ready(s, st, '/..%2Fother%2Fx.html');
  assert.equal(st.c.w.bar.value, 'docs/site/..%2Fother%2Fx.html', 'a ".." step stays encoded in the address');
  ready(s, st, '/caf%C3%A9.html');
  assert.deepEqual(JSON.parse(JSON.stringify(st.c.data)), { path: 'docs/site/café.html' });
});

test('the address bar moves the wrapper on the same dev origin and registers otherwise', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  ready(b, o, '/');
  o.c.w.bar.value = 'http://localhost:5173/next?q=1';
  o.c.w.bar.fire('keydown', { key: 'Enter', preventDefault() {} });
  assert.equal(b.posts.length, 0);
  assert.equal(o.frame.src, '/s/rid1/web/abc?p=%2Fnext%3Fq%3D1');
  o.c.w.bar.value = 'localhost:3000';
  o.c.w.bar.fire('keydown', { key: 'Enter', preventDefault() {} });
  assert.deepEqual(b.posts.map(p => p.body), [{ url: 'http://localhost:3000', card_instance_id: o.c.w.instance }]);
  o.c.w.bar.value = 'docs/a.html';
  o.c.w.bar.fire('keydown', { key: 'Enter', preventDefault() {} });
  assert.deepEqual(b.posts.map(p => p.body)[1], { path: 'docs/a.html', card_instance_id: o.c.w.instance });
});

test('open in tab opens the stored url for a dev card and the proxy URL for a static card', () => {
  const b = boot();
  const o = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  ready(b, o, '/a');
  o.c.w.tab.fire('click');
  const s = boot();
  const st = openCard(s, { path: 'docs/site/index.html' }, STATIC);
  ready(s, st, '/index.html#x');
  st.c.w.tab.fire('click');
  assert.deepEqual(b.opened, [['http://localhost:5173/a', '_blank', 'noopener']]);
  assert.deepEqual(s.opened, [[PROXY + '/index.html#x', '_blank', 'noopener']]);
});

test('reload registers again and reloads the page the card shows', () => {
  const b = boot();
  const o = openCard(b, { path: 'docs/site/index.html' }, STATIC);
  ready(b, o, '/sub/deeper.html');
  o.frame.src = '';
  o.c.acts.find(a => a.icon === 'refresh-cw').run(o.c);
  assert.deepEqual(b.posts.map(p => p.body), [{ path: 'docs/site/index.html', card_instance_id: o.c.w.instance }]);
  b.posts.shift().done(true, STATIC);
  assert.equal(o.frame.src, '/s/rid1/web/def?p=%2Fsub%2Fdeeper.html');
});

test('a page without a composer offers no pick or attach', () => {
  const b = boot({ composer: false });
  const o = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  assert.deepEqual(JSON.parse(JSON.stringify(o.c.acts.map(a => a.icon))), ['refresh-cw', 'external-link']);
});

test('the localhost link predicate', () => {
  const b = boot({ port: '4242' });
  for (const href of ['http://localhost:5173/', 'https://127.0.0.1:8443/x', 'http://[::1]:3000', 'http://LOCALHOST:1/', 'http://localhost/']) {
    assert.equal(b.api.localLink(href), true, href);
  }
  for (const href of ['http://localhost:4242/s/x', 'http://127.0.0.1:4242/', 'http://example.com:5173/', 'http://192.168.0.2:5173/',
    'http://localhost.example.com/', 'ftp://localhost:21/', 'http://user@localhost:5173/', 'not a url', '']) {
    assert.equal(b.api.localLink(href), false, href);
  }
});

test('the "+ Web" input reads a URL or a workspace path', () => {
  const b = boot();
  const plain = v => JSON.parse(JSON.stringify(v));
  assert.deepEqual(plain(b.api.target(' http://localhost:5173/a ')), { url: 'http://localhost:5173/a' });
  assert.deepEqual(plain(b.api.target('localhost:5173/a')), { url: 'http://localhost:5173/a' });
  assert.deepEqual(plain(b.api.target('127.0.0.1:8080')), { url: 'http://127.0.0.1:8080' });
  assert.deepEqual(plain(b.api.target('[::1]:3000')), { url: 'http://[::1]:3000' });
  assert.deepEqual(plain(b.api.target('docs/index.html')), { path: 'docs/index.html' });
  assert.equal(b.api.target('  '), null);
});

test('unmount drops old registrations and frame messages after rebinding the session', () => {
  const b = boot();
  const old = openCard(b, { path: 'a.html' });
  const pending = b.posts.shift();
  b.api.unmount();
  b.api.setup({ rid: 'rid2', post: (route, body, done) => b.posts.push({ route, body, done }) });
  pending.done(true, STATIC);
  b.message(old.win, HOST, { wsWeb: 'ready', path: '/late.html' });
  b.tick();
  assert.equal(old.c.w.frame.src, 'about:blank');
  assert.equal(old.c.saved, 0);
  assert.equal(old.c.w.reg, null);
  const fresh = b.api.open({ path: 'b.html' });
  b.posts.shift().done(true, STATIC);
  assert.equal(fresh.w.frame.src, '/s/rid2/web/def?p=%2Findex.html');
  b.kinds.web.close(fresh);
  assert.equal(fresh.w.dead, true);
  assert.equal(fresh.w.frame.src, 'about:blank');
  assert.equal(b.posts.length, 0, 'disposal sends no remote close request');
});

test('global web card uses host0 URL-only registry and survives WsWeb.unmount()', () => {
  const b = boot();
  const sCard = openCard(b, { url: 'http://localhost:5173/' }, DEV);
  ready(b, sCard, '/session');

  const gPosts = [], navs = [], updates = [], titles = [];
  const gBody = el('div');
  const gHandle = b.api.mountGlobal({
    id: 'gp1',
    body: gBody,
    data: { url: 'http://localhost:5173/global' },
    post: (route, body, done) => gPosts.push({ route, body: JSON.parse(JSON.stringify(body)), done }),
    setTitle: t => titles.push(t),
    onNavigate: u => navs.push(u),
    onUpdate: p => updates.push(p)
  });
  assert.ok(gHandle);
  assert.equal(gPosts.length, 1);
  assert.equal(gPosts[0].route, 'web');
  assert.deepEqual(gPosts[0].body, { url: 'http://localhost:5173/global', card_instance_id: gHandle.card.w.instance });
  const gFrame = gHandle.card.w.frame;
  gFrame.contentWindow = { postMessage() {} };
  gPosts.shift().done(true, { id: 'abc', kind: 'dev', base: 'http://localhost:5173', path: '/global' });
  assert.equal(gFrame.src, '/s/host0/web/abc?p=%2Fglobal');

  // Unmount session web cards: session card tears down, global card stays alive and keeps postMessage routing.
  b.api.unmount();
  assert.equal(sCard.c.w.dead, true);
  assert.ok(!gHandle.card.w.dead);

  b.message(gFrame.contentWindow, HOST, { wsWeb: 'frame', proxy: PROXY });
  b.message(gFrame.contentWindow, HOST, { wsWeb: 'ready', path: '/after-swap?x=1' });
  assert.deepEqual(navs, ['http://localhost:5173/after-swap?x=1']);
  assert.deepEqual(JSON.parse(JSON.stringify(updates)), [{ url: 'http://localhost:5173/after-swap?x=1' }]);

  // Global web card rejects non-URL paths without calling /s/host0/web.
  gHandle.card.w.bar.value = 'docs/local.html';
  gHandle.card.w.bar.fire('keydown', { key: 'Enter', preventDefault() {} });
  assert.equal(gPosts.length, 0);
  assert.equal(gHandle.card.w.note.textContent, 'js.web.failed:js.pins.launch.web.url_only');

  // updateGlobal re-registers when URL changes; unmountGlobal tears it down cleanly.
  b.api.updateGlobal('gp1', { url: 'http://localhost:3000/' });
  assert.equal(gPosts.length, 1);
  assert.deepEqual(gPosts[0].body, { url: 'http://localhost:3000/', card_instance_id: gHandle.card.w.instance });

  b.api.unmountGlobal('gp1');
  assert.equal(gHandle.card.w.dead, true);
  assert.equal(gFrame.src, 'about:blank');
});

const ID = '0123456789abcdef01234567';
const HOSTNAME = ID + '.localhost';
const ISOLATED = 'http://' + HOSTNAME + ':5555';
const OUTSIDE = { kind: 'static', base: '/private/project', path: '/', origin_host: HOSTNAME, origin: ISOLATED };
const electron = () => ({ __wsDesktopCaps: { shell: 'electron', apiVersion: 1, features: ['webcard-subframe.v1'] } });
function answer(request, values) {
  request.done(true, { origin: PROXY, origin_host: 'localhost', ...values, id: ID, card_instance_id: request.body.card_instance_id });
}
function deferred() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}
function enter(card, value) {
  card.w.bar.value = value;
  card.w.bar.fire('keydown', { key: 'Enter', preventDefault() {} });
}

function folderSession() {
  const host = boot({ shell: electron() });
  host.ctx.__wsDesktopCaps.features.push('folder-picker.v1', 'folder-drop.v1');
  const b = boot({ top: host.ctx }), col = { getClientRects: () => [] };
  b.api.mount(col);
  const [web, pop] = b.slot.children;
  const row = pop.children[1], [input, go] = row.children;
  const folder = () => row.children.find(n => n.className.includes('wc-folder'));
  return { host, b, col, web, pop, input, go, folder };
}

test('a late top-window picker uses click activation and opens immediately without confirmation', async () => {
  const { host, b, web, pop, folder } = folderSession(), pick = deferred();
  let calls = 0;
  web.click();
  assert.equal(folder(), undefined);
  host.ctx.werkschaftFolderPicker = { pick() { calls++; return pick.promise; } };
  host.fire('werkschaft-folder-picker-ready');
  assert.equal(folder().getAttribute('aria-label'), 'js.web.folder');
  const clicked = folder().click();
  folder().click();
  assert.equal(calls, 1);
  pick.resolve({ canceled: false, path: OUTSIDE.base });
  await clicked;
  assert.equal(pop.hidden, true);
  assert.deepEqual(b.posts.map(p => [p.route, p.body.path]), [['web', OUTSIDE.base]]);
  assert.equal(b.list[0].shown, 1);
  assert.equal(host.posts.length, 0);
});

test('cancel, unavailable preload and a rejected picker preserve typed paths', async () => {
  const { host, b, web, pop, folder, input, go } = folderSession();
  web.click();
  input.value = 'docs/site';
  for (const pick of [async () => ({ canceled: true, path: '/ignored' }), async () => { throw Error(); }]) {
    host.ctx.werkschaftFolderPicker = { pick };
    host.fire('werkschaft-folder-picker-ready');
    await folder().click();
    assert.equal(pop.hidden, false);
    assert.equal(input.value, 'docs/site');
    assert.equal(b.posts.length, 0);
  }
  host.ctx.__wsDesktopCaps.features = [];
  host.fire('werkschaft-folder-picker-ready');
  assert.equal(folder(), undefined);
  go.click();
  assert.equal(b.posts[0].body.path, 'docs/site');
});

test('pending folder selections cannot cross a session, login or popover change', async () => {
  for (const change of ['session', 'login', 'close', 'pagehide', 'capability']) {
    const { host, b, col, web, folder } = folderSession(), pick = deferred();
    host.ctx.werkschaftFolderPicker = { pick: () => pick.promise };
    web.click();
    const clicked = folder().click();
    if (change === 'session') {
      b.api.unmount();
      b.api.setup({ rid: 'rid1', post: () => b.posts.push('wrong session') });
      b.api.mount(col);
    } else if (change === 'login') host.attrs['data-login-gate'] = '1';
    else if (change === 'close') web.click();
    else if (change === 'pagehide') b.fire('pagehide');
    else host.ctx.__wsDesktopCaps.features = [];
    pick.resolve({ canceled: false, path: '/ignored' });
    await clicked;
    assert.equal(b.list.length, 0, change);
    assert.equal(b.posts.length, 0, change);
  }
});

function drag(file, directory = true) {
  const item = { kind: 'file', type: '', getAsFile: () => file, webkitGetAsEntry: () => ({ isDirectory: directory }) };
  return { bubbles: true, dataTransfer: { items: [item], types: ['Files'] }, defaultPrevented: false,
    preventDefault() { this.defaultPrevented = true; } };
}

test('a folder dropped on Web opens a session card, and dragging across its frame retargets that card', async () => {
  const { host, b, web } = folderSession(), paths = [], file = { name: 'site' };
  host.ctx.werkschaftFolderDrop = { pathFor(f) { paths.push(f); return OUTSIDE.base; } };
  const first = drag(file);
  web.fire('drop', first);
  assert.equal(first.defaultPrevented, true);
  assert.equal(paths[0], file);
  assert.equal(b.posts[0].body.path, OUTSIDE.base);
  const c = b.list[0];
  host.ctx.werkschaftWebcard = { admit: async () => true, revoke: async () => true };
  answer(b.posts.shift(), OUTSIDE);
  await waitUntil('the admitted iframe is mounted', () => c.w.frame.parentNode === c.body);
  const over = drag(file);
  c.w.bar.fire('dragenter', over);
  assert.equal(over.defaultPrevented, true);
  assert.equal(c.w.frame.style.pointerEvents, 'none');
  c.body.fire('dragleave', { relatedTarget: null });
  assert.equal(c.w.frame.style.pointerEvents, '');
  c.w.bar.fire('dragover', drag(file));
  assert.equal(c.w.frame.style.pointerEvents, 'none');
  enter(c, 'new.html');
  c.body.fire('drop', drag(file));
  assert.equal(b.posts.shift().body.path, 'new.html');
  assert.equal(b.posts.length, 0, 'a drag cannot replace a newer navigation');
  assert.equal(paths.length, 1);
  c.w.bar.fire('dragover', drag(file));
  host.ctx.werkschaftFolderDrop = { pathFor: () => 'C:\\work\\dist' };
  c.body.fire('drop', drag(file));
  assert.equal(c.w.frame.style.pointerEvents, '');
  assert.equal(b.posts[0].body.path, 'C:\\work\\dist');
  assert.equal(b.posts[0].body.card_instance_id, c.w.instance);
  assert.equal(b.list.length, 1);
});

test('folder drop ignores files, text, multiple items, other surfaces, disposed and global cards', () => {
  const { host, b, web, input } = folderSession();
  let calls = 0;
  host.ctx.werkschaftFolderDrop = { pathFor() { calls++; return '/ignored'; } };
  const text = drag({}), multi = drag({}), ordinary = drag({}, false);
  text.dataTransfer.items[0].kind = 'string';
  multi.dataTransfer.items.push(text.dataTransfer.items[0]);
  for (const event of [text, multi, ordinary]) {
    input.fire('drop', event);
    assert.equal(event.defaultPrevented, false);
  }
  b.ctx.document.body.fire('drop', drag({}));
  const c = b.api.open({ path: 'site' });
  b.kinds.web.close(c);
  c.w.bar.fire('drop', drag({}));
  const global = { id: 'gp', body: el('div'), data: { url: DEV.base }, post() {} };
  b.api.mountGlobal(global);
  global.w.bar.fire('drop', drag({}));
  assert.equal(global.data.url, DEV.base);
  assert.equal(global.data.path, undefined);
  b.api.unmount();
  web.fire('drop', drag({}));
  assert.equal(calls, 0);
  assert.equal(b.posts.length, 1);
});

test('folder controls require a live, same-origin, declared Desktop host outside both login gates', () => {
  for (const guard of ['origin', 'feature', 'shell', 'session', 'viewer', 'login', 'host-login', 'native']) {
    const { host, b, web, folder } = folderSession();
    let calls = 0;
    host.ctx.werkschaftFolderPicker = { pick() { calls++; } };
    host.ctx.werkschaftFolderDrop = { pathFor() { calls++; return '/ignored'; } };
    if (guard === 'origin') host.ctx.location.origin = 'https://elsewhere.example';
    if (guard === 'feature') host.ctx.__wsDesktopCaps.features = [];
    if (guard === 'shell') delete host.ctx.__wsDesktopCaps;
    if (guard === 'session') b.attrs['data-rid'] = 'rid2';
    if (guard === 'viewer') delete b.attrs['data-sysopen'];
    if (guard === 'login') b.attrs['data-login-gate'] = '1';
    if (guard === 'host-login') host.attrs['data-login-gate'] = '1';
    if (guard === 'native') b.ctx.WsFilesDnd = { nativePaths: () => ['/internal'] };
    host.fire('werkschaft-folder-picker-ready');
    if (guard !== 'native') assert.equal(folder(), undefined, guard);
    web.fire('drop', drag({}));
    assert.equal(calls, 0, guard);
  }
});

test('outside registration binds the wrapper origin, keeps the folder and diagnoses missing inner readiness', () => {
  const b = boot(), o = openCard(b, { path: OUTSIDE.base });
  const req = b.posts.shift();
  answer(req, OUTSIDE);
  const url = new URL(o.frame.src, HOST);
  assert.equal(url.pathname, '/s/rid1/web/' + ID);
  assert.deepEqual(Object.fromEntries(url.searchParams), { p: '/', card_instance_id: req.body.card_instance_id, origin: ISOLATED });
  for (const proxy of [PROXY, ISOLATED + '/', ISOLATED + '1', ISOLATED.replace(ID, 'f'.repeat(24))]) {
    b.message(o.win, HOST, { wsWeb: 'frame', proxy });
    b.message(o.win, HOST, { wsWeb: 'ready', path: '/spoof' });
  }
  assert.equal(o.c.w.proxy, '');
  assert.equal(o.c.w.ready, false);
  b.message(o.win, HOST, { wsWeb: 'frame', proxy: ISOLATED });
  o.frame.fire('load');
  b.tick();
  assert.equal(o.c.w.note.textContent, 'js.web.resolve');
  b.message(o.win, HOST, { wsWeb: 'ready', path: '/index.html' });
  assert.equal(o.c.w.note.hidden, true);
  assert.equal(o.c.data.path, OUTSIDE.base);
  assert.equal(o.c.saved, 0);
  o.c.w.pick.fire('click');
  b.message(o.win, HOST, { wsWeb: 'pick', selector: 'main', path: '/index.html' });
  assert.equal(b.picks[0].url, ISOLATED + '/index.html');
});

test('the session awaits the late top preload, verifies each rebind, and refreshes only its own exact beat', async () => {
  const host = boot({ shell: electron() }), b = boot({ top: host.ctx });
  const o = openCard(b, { path: OUTSIDE.base }), calls = [], first = deferred();
  const reg = b.posts.shift();
  answer(reg, OUTSIDE);
  assert.equal(o.frame.src, '');
  assert.equal(o.c.body.children.includes(o.frame), false);
  host.ctx.werkschaftWebcard = { admit(p) { calls.push({ ...p }); return first.promise; }, revoke() {} };
  host.fire('werkschaft-webcard-ready');
  assert.deepEqual(calls, [{ id: ID, origin: ISOLATED }]);
  assert.equal(o.frame.src, '');
  first.resolve(true);
  await waitUntil('the top preload admitted the outside card', () => !!o.frame.src);
  b.message(o.win, HOST, { wsWeb: 'frame', proxy: ISOLATED });
  b.message(o.win, HOST, { wsWeb: 'beat', proxy: PROXY });
  b.message(o.win, ISOLATED, { wsWeb: 'beat', proxy: ISOLATED });
  assert.equal(calls.length, 1);
  b.message(o.win, HOST, { wsWeb: 'beat', proxy: ISOLATED });
  assert.deepEqual(calls[1], { id: ID, origin: ISOLATED });
  b.message(o.win, HOST, { wsWeb: 'gone' });
  const next = b.posts.shift(), origin = ISOLATED.replace('5555', '6555');
  assert.equal(next.body.card_instance_id, reg.body.card_instance_id);
  answer(next, { ...OUTSIDE, origin });
  assert.deepEqual(calls[2], { id: ID, origin });
  await waitUntil('replacement wrapper after re-admission', () => !!o.c.w.frame.src);
  assert.equal(new URL(o.c.w.frame.src, HOST).searchParams.get('origin'), origin);
  b.message(o.win, HOST, { wsWeb: 'gone' });
  assert.equal(b.posts.length, 0);
});

test('Electron requires a complete echo and a true admission for static, dev and global URL cards', async () => {
  for (const global of [false, true]) {
    const calls = [], b = boot({ shell: { ...electron(), werkschaftWebcard: {
      async admit(p) { calls.push({ ...p }); return false; }, revoke() {}
    } } });
    const data = { url: DEV.base + DEV.path };
    const c = global ? b.api.mountGlobal({ id: 'g', body: el('div'), data,
      post: (route, body, done) => b.posts.push({ route, body, done }) }).card : b.api.open(data);
    answer(b.posts.shift(), DEV);
    await waitUntil('admission refused', () => !c.w.note.hidden);
    assert.deepEqual(calls, [{ id: ID, origin: PROXY }]);
    assert.equal(c.w.frame.src, '');
    assert.equal(c.w.note.textContent, 'js.web.shell');
    assert.equal(await b.kinds.web.closing(c, {}), true);
    b.kinds.web.removed(c);
    assert.equal(b.posts.length, 0);
  }
  for (const overrides of [null, { origin: ISOLATED + '/' }, { origin_host: 'localhost' }, { origin: PROXY, origin_host: 'localhost' },
    { base: 'relative' }, { kind: 'dev' }, { card_instance_id: 'wrong' }, { id: 'wrong' }]) {
    const calls = [], b = boot({ shell: { ...electron(), werkschaftWebcard: { admit(p) { calls.push(p); }, revoke() {} } } });
    const o = openCard(b, { path: OUTSIDE.base }), req = b.posts.shift();
    req.done(true, overrides ? { ...OUTSIDE, id: ID, card_instance_id: req.body.card_instance_id, ...overrides } : STATIC);
    assert.deepEqual(calls, []);
    assert.equal(o.frame.src, '');
    assert.equal(o.c.w.note.hidden, false);
  }
});

test('same-origin dev navigation waits for re-verification and drops superseded admissions', async () => {
  const calls = [], b = boot({ shell: { ...electron(), werkschaftWebcard: {
    admit() { const d = deferred(); calls.push(d); return d.promise; }, revoke() {}
  } } });
  const c = b.api.open({ url: DEV.base });
  answer(b.posts.shift(), DEV);
  calls[0].resolve(true);
  await waitUntil('initial dev admission', () => !!c.w.frame.src);
  enter(c, DEV.base + '/second');
  const second = c.w.frame;
  assert.equal(second.src, '');
  enter(c, DEV.base + '/third');
  calls[1].resolve(true);
  calls[2].resolve(false);
  await waitUntil('current dev navigation refused', () => !c.w.note.hidden);
  assert.equal(second.src, '');
  assert.equal(c.w.frame.src, '');
  assert.equal(b.posts.length, 0);
});

test('explicit static removal waits for registration and unregisters once before revocation, even without ready', async () => {
  const confirm = deferred(), calls = [], decisions = [];
  const b = boot({ shell: { ...electron(), werkschaftWebcard: { async admit() { return true; },
    async revoke(p) { calls.push({ ...p }); return false; } },
    wsConfirm(message, options) { decisions.push([message, options.opener]); return confirm.promise; }
  } });
  const o = openCard(b, { path: 'docs/site' }), request = b.posts.shift(), kind = b.kinds.web, opener = {};
  assert.deepEqual(decisions, []);
  const result = kind.closing(o.c, opener);
  assert.equal(kind.closing(o.c, {}), result);
  assert.deepEqual(decisions, [['js.web.close.confirm', opener]]);
  confirm.resolve(true);
  assert.equal(await result, true);
  o.c.disposed = true;
  kind.removed(o.c);
  kind.close(o.c);
  answer(request, STATIC);
  kind.removed(o.c);
  assert.equal(b.posts.length, 1);
  assert.equal(b.posts[0].route, 'web/' + ID + '/unregister');
  assert.deepEqual(b.posts[0].body, { card_instance_id: request.body.card_instance_id });
  assert.deepEqual(calls, []);
  await b.posts[0].done(true, {});
  assert.deepEqual(calls, [{ id: ID, origin: PROXY }]);
  assert.equal(o.c.w.frame.src, 'about:blank');
});

test('cancellation, non-user promotion, unmount and retarget cannot transfer close intent', async () => {
  for (const mode of ['cancel', 'promotion', 'unmount', 'pagehide', 'retarget']) {
    const confirm = deferred(), b = boot({ shell: { wsConfirm: () => confirm.promise } });
    const c = b.api.open({ path: OUTSIDE.base }), kind = b.kinds.web;
    answer(b.posts.shift(), OUTSIDE);
    const result = kind.closing(c, {});
    if (mode === 'promotion') {
      c._promoting = true;
      assert.equal(await kind.closing(c), true);
      c._promoting = false;
      assert.equal(await kind.closing(c), true);
    } else if (mode === 'retarget') {
      enter(c, 'docs/site');
      answer(b.posts.shift(), STATIC);
    } else if (mode === 'unmount') b.api.unmount();
    else if (mode === 'pagehide') b.fire('pagehide');
    confirm.resolve(mode !== 'cancel');
    assert.equal(await result, false, mode);
    kind.removed(c);
    kind.dispose(c);
    assert.deepEqual(b.posts, []);
  }
});

test('a static close during reload drains a repeated lease once and ignores stale admissions', async () => {
  const admit = deferred(), revoked = [], b = boot({ shell: { ...electron(), wsConfirm: async () => true,
    werkschaftWebcard: { admit: () => admit.promise, async revoke(p) { revoked.push({ ...p }); return true; } }
  } });
  const c = b.api.open({ path: OUTSIDE.base }), kind = b.kinds.web;
  answer(b.posts.shift(), OUTSIDE);
  b.api.reload(c);
  const again = b.posts.shift();
  assert.equal(await kind.closing(c, {}), true);
  kind.removed(c);
  kind.close(c);
  answer(again, OUTSIDE);
  admit.resolve(true);
  assert.equal(b.posts.length, 1);
  assert.deepEqual(b.posts[0].body, { card_instance_id: again.body.card_instance_id });
  await b.posts.shift().done(true, {});
  assert.deepEqual(revoked, [{ id: ID, origin: ISOLATED }]);
  assert.equal(c.w.frame.src, 'about:blank');
});

test('stale reload replies cannot replace the current admission during teardown', async () => {
  const revoked = [], b = boot({ shell: { ...electron(), wsConfirm: async () => true,
    werkschaftWebcard: { async admit() { return true; }, async revoke(p) { revoked.push({ ...p }); return true; } }
  } });
  const c = b.api.open({ path: OUTSIDE.base }), kind = b.kinds.web;
  const stale = b.posts.shift(), rebound = ISOLATED.replace('5555', '5556');
  b.api.reload(c);
  answer(b.posts.shift(), { ...OUTSIDE, origin: rebound });
  await waitUntil('newest origin admitted', () => !!c.w.frame.src);
  assert.equal(await kind.closing(c, {}), true);
  kind.removed(c);
  kind.close(c);
  answer(stale, OUTSIDE);
  assert.equal(b.posts.length, 1);
  await b.posts.shift().done(true, {});
  assert.deepEqual(revoked, [{ id: ID, origin: rebound }, { id: ID, origin: ISOLATED }]);
});

test('older Electron shells never get a proxy bypass from an unadvertised bridge', () => {
  const calls = [], b = boot({ shell: { __wsDesktopCaps: { shell: 'electron', apiVersion: 1, features: ['browser.v2'] },
    werkschaftWebcard: { admit(p) { calls.push(p); }, revoke() {} } } });
  const c = b.api.open({ path: OUTSIDE.base });
  answer(b.posts.shift(), OUTSIDE);
  b.fire('werkschaft-webcard-ready');
  assert.deepEqual(calls, []);
  assert.equal(c.w.frame.src, '');
  assert.equal(c.w.note.textContent, 'js.web.shell');
});

test('remounts and reload reuse a tab lease, but a new tab with copied storage gets its own', () => {
  const values = new Map();
  const make = type => boot({ shell: { performance: { getEntriesByType: () => [{ type }] },
    sessionStorage: { getItem: key => values.get(key), setItem: (key, value) => values.set(key, value) } } });
  const b = make('navigate'), c = b.api.open({ path: OUTSIDE.base });
  const instance = b.posts.shift().body.card_instance_id;
  b.kinds.web.dispose(c);
  b.kinds.web.open(c);
  assert.equal(b.posts.shift().body.card_instance_id, instance);
  const restored = type => {
    const t = make(type);
    t.api.open({ path: OUTSIDE.base });
    return t.posts.shift().body.card_instance_id;
  };
  assert.equal(restored('reload'), instance);
  assert.notEqual(restored('navigate'), instance);
});
