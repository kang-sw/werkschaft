'use strict';
// BrowserCards against fake Electron objects (no Electron installed): ports of
// desktop/src/browser/tests.rs plus the recent fixes (placement fences across
// Open, focus read before hide, shown recorded only on success, idle close,
// IPC backlog batching).
const test = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { BrowserCards, PARTITION, IDLE_TTL, TICK, BATCH, MAX_TITLE } = require('../electron/browser-cards.cjs');

function clock() {
  let t = 1000;
  let seq = 0;
  const timers = new Map();
  return {
    now: () => t,
    setTimeout(fn, ms) {
      seq += 1;
      timers.set(seq, { at: t + (ms || 0), fn });
      return seq;
    },
    clearTimeout(id) { timers.delete(id); },
    /** Fires only the timers already due now: one event-loop turn. */
    turn() {
      const due = [...timers].filter(([, x]) => x.at <= t);
      for (const [id] of due) timers.delete(id);
      for (const [, x] of due) x.fn();
    },
    advance(ms) {
      const end = t + ms;
      for (;;) {
        let next = null;
        for (const [id, x] of timers) if (x.at <= end && (!next || x.at < next[1].at)) next = [id, x];
        if (!next) break;
        timers.delete(next[0]);
        t = next[1].at;
        next[1].fn();
      }
      t = end;
    },
  };
}

class FakeWC extends EventEmitter {
  constructor(ops) {
    super();
    this.ops = ops;
    this.url = '';
    this.back = false;
    this.forward = false;
    this.destroyed = false;
    this.openHandler = null;
    this.navigationHistory = {
      canGoBack: () => this.back, canGoForward: () => this.forward,
      goBack: () => this.ops.push(['goBack']), goForward: () => this.ops.push(['goForward']),
    };
  }
  loadURL(url) { this.ops.push(['load', url]); this.url = url; return Promise.reject(new Error('ERR_ABORTED')); }
  getURL() { return this.url; }
  reload() { this.ops.push(['reload']); }
  close() { this.ops.push(['close']); this.destroyed = true; }
  isDestroyed() { return this.destroyed; }
  setWindowOpenHandler(fn) { this.openHandler = fn; }
}

function setup(extra = {}) {
  const c = clock();
  const states = [];
  const logs = [];
  const views = [];
  const env = { failBuild: false, failAdd: false };
  class FakeView {
    constructor(opts) {
      if (env.failBuild) throw new Error('no view');
      this.opts = opts;
      this.ops = [];
      this.webContents = new FakeWC(this.ops);
      this.failVisible = false;
      this.onHide = null;
      views.push(this);
    }
    setBounds(r) { this.ops.push(['bounds', r]); this.bounds = r; }
    setVisible(v) {
      if (this.failVisible) throw new Error('gone');
      this.ops.push(['visible', v]);
      this.visible = v;
      if (!v && this.onHide) this.onHide();
    }
  }
  const ses = Object.assign(new EventEmitter(), {
    setPermissionRequestHandler(fn) { this.permission = fn; },
    setPermissionCheckHandler(fn) { this.permissionCheck = fn; },
    setDevicePermissionHandler(fn) { this.device = fn; },
  });
  const sessionApi = { partitions: [], fromPartition(name) { this.partitions.push(name); return ses; } };
  const dash = {
    zoom: 1, focusCalls: 0,
    getZoomFactor() { return this.zoom; }, focus() { this.focusCalls += 1; },
    getURL: () => 'http://127.0.0.1:49015/s/abc', isDestroyed: () => false,
  };
  const win = {
    focused: true, shown: true, minimized: false, windowFocusCalls: 0, webContents: dash,
    isFocused() { return this.focused; }, isVisible() { return this.shown; }, isMinimized() { return this.minimized; },
    isDestroyed: () => false, focus() { this.windowFocusCalls += 1; },
    contentView: {
      children: [],
      addChildView(v) { if (env.failAdd) throw new Error('no add'); this.children.push(v); },
      removeChildView(v) { this.children = this.children.filter((x) => x !== v); },
    },
  };
  const cards = new BrowserCards({
    window: win, WebContentsView: FakeView, session: sessionApi, emitState: (s) => states.push(s),
    openExternal: () => assert.fail('popups load in the card'), log: (m) => logs.push(m), timers: c, ...extra,
  });
  const run = (op, fields) => { cards.handle(op, { op, ...fields }); cards.flush(); };
  const bounds = (x = 10) => ({ x, y: 20, w: 300, h: 200 });
  const open = (id, url = 'https://example.com/', visible = true) => run('open', { id, url, bounds: bounds(), visible });
  const take = () => states.splice(0);
  return { c, cards, states, take, logs, views, env, ses, sessionApi, dash, win, run, open, bounds };
}

const nav = (url) => ({ url, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } });

test('camera routes only focused live cards and suppression preserves placement and desired visibility', () => {
  const events = [];
  const t = setup({ onCameraInput: (...args) => events.push(args) });
  t.open('a');
  t.open('b');
  const [a, b] = t.views;
  const key = { type: 'keyDown', key: 'A', control: true, shift: true };
  const press = () => a.webContents.emit('before-input-event', {}, key);
  a.webContents.isFocused = () => false;
  press();
  assert.equal(events.length, 0);
  a.webContents.isFocused = () => true;
  press();
  assert.deepEqual(events, [[t.dash, {}, key]]);
  assert.equal(t.cards.suppressForCamera(true), true);
  press();
  t.run('setBounds', { id: 'a', bounds: t.bounds(43) });
  t.run('setVisible', { id: 'b', visible: false });
  t.open('c');
  const c = t.views[2];
  assert.deepEqual(t.views.map(v => v.visible), [false, false, false]);
  t.c.advance(IDLE_TTL + TICK);
  assert.deepEqual(t.cards.ids(), ['a', 'c']);
  assert.ok(b.webContents.destroyed);
  t.cards.suppressForCamera(false);
  assert.equal(a.visible, true);
  assert.equal(c.visible, true);
  assert.equal(a.bounds.x, 43);
  assert.equal(a.ops.filter(([op]) => op === 'load').length, 1);
  t.cards.closeAll();
  press();
  assert.equal(events.length, 1);
});

test('lifecycle: open, place, show, navigate, history, close', () => {
  const t = setup();
  t.open('a', 'HTTPS://Example.COM:443/a b');
  assert.equal(t.views.length, 1);
  const [v] = t.views;
  const wc = v.webContents;
  assert.deepEqual(t.sessionApi.partitions, [PARTITION]);
  assert.equal(PARTITION, 'persist:ws-browser');
  const wp = v.opts.webPreferences;
  assert.equal(wp.session, t.ses);
  assert.equal(wp.sandbox, true);
  assert.equal(wp.contextIsolation, true);
  assert.equal(wp.nodeIntegration, false);
  assert.equal(wp.webviewTag, false);
  assert.ok(!('preload' in wp) && !('partition' in wp));
  assert.deepEqual(t.win.contentView.children, [v]);
  assert.deepEqual(v.ops.slice(0, 4), [
    ['bounds', { x: 10, y: 20, width: 300, height: 200 }], ['visible', false], ['visible', true],
    ['load', 'https://example.com/a%20b'],
  ], 'placed hidden, shown once applied, then loaded at the normalized URL');
  const [first] = t.take();
  assert.deepEqual(Object.keys(first), ['id', 'event', 'url', 'title', 'loading', 'canGoBack', 'canGoForward']);
  assert.deepEqual(first, {
    id: 'a', event: 'state', url: 'https://example.com/a%20b', title: '', loading: true, canGoBack: false, canGoForward: false,
  });

  v.ops.length = 0;
  t.run('setBounds', { id: 'a', bounds: t.bounds(40) });
  t.run('setBounds', { id: 'a', bounds: t.bounds(40) });
  assert.deepEqual(v.ops, [['bounds', { x: 40, y: 20, width: 300, height: 200 }]], 'a shown card is only moved, once');

  v.ops.length = 0;
  t.run('setVisible', { id: 'a', visible: false });
  t.run('setVisible', { id: 'a', visible: false });
  assert.deepEqual(v.ops, [['visible', false]]);
  assert.equal(t.dash.focusCalls, 1, 'input returns to the dashboard');
  t.run('setVisible', { id: 'a', visible: true });
  assert.deepEqual(v.ops.at(-1), ['visible', true]);

  v.ops.length = 0;
  t.take();
  t.run('navigate', { id: 'a', url: 'https://example.org/x' });
  assert.deepEqual(v.ops, [['load', 'https://example.org/x']]);
  assert.equal(t.take()[0].loading, true);
  for (const op of ['goBack', 'goForward', 'reload']) t.run(op, { id: 'a' });
  assert.deepEqual(v.ops.slice(1), [['goBack'], ['goForward'], ['reload']]);

  wc.url = 'https://example.org/y';
  wc.back = true;
  wc.emit('did-navigate', {}, wc.url);
  wc.emit('page-title-updated', {}, 'é'.repeat(300));
  wc.emit('did-stop-loading');
  const last = t.take().at(-1);
  assert.equal(last.url, 'https://example.org/y');
  assert.equal(last.canGoBack, true);
  assert.equal(last.loading, false);
  assert.equal(Array.from(last.title).length, MAX_TITLE);
  wc.emit('did-navigate-in-page', {}, 'https://example.org/y#z', false);
  assert.equal(t.take().length, 0, 'a subframe in-page move is not reported');

  t.dash.focusCalls = 0;
  t.run('close', { id: 'a' });
  assert.deepEqual(t.win.contentView.children, []);
  assert.ok(wc.destroyed);
  assert.deepEqual(t.take(), [{ id: 'a', event: 'closed', reason: 'closed' }]);
  assert.equal(t.dash.focusCalls, 1);
  wc.emit('did-stop-loading');
  wc.emit('page-title-updated', {}, 'late');
  assert.equal(t.take().length, 0, "a closed card's late events find nobody");
  assert.equal(t.win.windowFocusCalls, 0, 'the window itself is never focused');
});

test('the dashboard zoom and content offset place the card in window DIP', () => {
  const t = setup({ contentOffset: () => ({ x: 0, y: 32 }) });
  t.dash.zoom = 1.25;
  t.open('a');
  assert.deepEqual(t.views[0].bounds, { x: 13, y: 57, width: 375, height: 250 });
  t.cards.setZoom(2);
  t.run('setBounds', { id: 'a', bounds: t.bounds(10) });
  assert.deepEqual(t.views[0].bounds, { x: 20, y: 72, width: 600, height: 400 });
  t.cards.setZoom(NaN);
  t.dash.zoom = NaN;
  t.run('setBounds', { id: 'a', bounds: t.bounds(11) });
  assert.equal(t.views[0].bounds.x, 11, 'a broken zoom never moves a card off its card');
});

test('at most three cards live and the fourth closes the least recently used', () => {
  const t = setup();
  for (const id of ['a', 'b', 'c']) t.open(id);
  t.run('setVisible', { id: 'a', visible: true });
  t.take();
  t.open('d', 'https://example.org/');
  assert.deepEqual(t.cards.ids(), ['c', 'a', 'd']);
  assert.deepEqual(t.take()[0], { id: 'b', event: 'closed', reason: 'evicted' });
  assert.ok(t.views[1].webContents.destroyed);
  t.open('a', 'https://example.net/');
  assert.equal(t.views.length, 4, 're-opening a live id reuses it');
  assert.deepEqual(t.views[0].ops.at(-1), ['load', 'https://example.net/']);
  t.cards.closeAll();
  assert.deepEqual(t.cards.ids(), []);
  assert.deepEqual(t.win.contentView.children, []);
});

test('a failed build costs no live page', () => {
  const t = setup();
  for (const id of ['a', 'b', 'c']) t.open(id);
  t.take();
  t.env.failBuild = true;
  t.open('d');
  assert.deepEqual(t.cards.ids(), ['a', 'b', 'c']);
  assert.deepEqual(t.take(), [{ id: 'd', event: 'error', code: 'create_failed' }]);
  t.env.failBuild = false;
  t.env.failAdd = true;
  t.open('d');
  assert.deepEqual(t.cards.ids(), ['a', 'b', 'c']);
  assert.ok(t.views[3].webContents.destroyed, 'the half-built view is closed');
  assert.equal(t.take()[0].code, 'create_failed');
});

test('a refused url or an unavailable profile opens no card', () => {
  const t = setup();
  for (const page of ['http://127.0.0.1:3000/', 'http://localhost/', 'http://127.0.0.1:49015/', 'file:///etc/passwd',
    'javascript:alert(1)', 'http://192.168.0.1/', 'https://example.com:49015/']) {
    t.open('a', page);
    assert.equal(t.views.length, 0, page);
    assert.equal(t.take()[0].event, 'error', page);
  }
  t.open('a', 'javascript:alert(1)');
  assert.deepEqual(t.take(), [{ id: 'a', event: 'error', code: 'scheme' }]);
  const u = setup({ session: { fromPartition() { throw new Error('no profile'); } } });
  u.open('a');
  assert.deepEqual(u.take(), [{ id: 'a', event: 'error', code: 'profile_unavailable' }]);
});

test('invalid messages are dropped whole and never throw', () => {
  const t = setup();
  t.open('a');
  t.take();
  const before = t.views[0].ops.length;
  for (const [op, f] of [
    ['close', { id: 'has space' }], ['close', { id: '' }], ['setBounds', { id: 'a', bounds: { x: NaN, y: 0, w: 5, h: 5 } }],
    ['setBounds', { id: 'a', bounds: { x: 0, y: 0, w: 1e9, h: 5 } }], ['setBounds', { id: 'a', bounds: { x: 1e6, y: 0, w: 5, h: 5 } }],
    ['setVisible', { id: 'a', visible: 1 }], ['evaluate', { id: 'a' }], ['close', { id: 'a', extra: 1 }],
  ]) {
    assert.equal(t.cards.handle(op, f), false, op);
  }
  for (const weird of [[undefined, undefined], [null, null], ['close', null], [{}, {}], ['open', 'x']]) {
    assert.doesNotThrow(() => t.cards.handle(...weird));
  }
  t.cards.flush();
  assert.equal(t.views[0].ops.length, before);
  assert.equal(t.take().length, 0);
  assert.deepEqual(t.cards.ids(), ['a']);
  assert.ok(t.logs.length > 0 && t.logs.length <= 21, 'logged, and capped');
  for (let i = 0; i < 50; i += 1) t.cards.handle('close', { id: '!' });
  assert.ok(t.logs.length <= 21);
  // A navigate to a refused URL is a valid message: the card hears why.
  t.run('navigate', { id: 'a', url: 'file:///etc/passwd' });
  assert.deepEqual(t.take(), [{ id: 'a', event: 'error', code: 'scheme' }]);
});

test('placements coalesce between structural requests, a hide before its bounds', () => {
  const t = setup();
  t.open('a');
  t.run('setVisible', { id: 'a', visible: false });
  const [v] = t.views;
  v.ops.length = 0;
  for (const [op, f] of [
    ['setBounds', { bounds: t.bounds(1) }], ['setVisible', { visible: false }], ['setBounds', { bounds: t.bounds(2) }],
    ['setVisible', { visible: true }], ['reload', {}], ['setBounds', { bounds: t.bounds(3) }], ['setVisible', { visible: false }],
  ]) {
    t.cards.handle(op, { id: 'a', ...f });
  }
  assert.equal(v.ops.length, 0, 'queued until the next timer turn');
  t.c.advance(0);
  assert.deepEqual(v.ops.map((o) => (o[0] === 'bounds' ? `bounds ${o[1].x}` : o.join(' '))),
    ['bounds 2', 'visible true', 'reload', 'visible false', 'bounds 3']);
});

test('an open fences every card: a placement before it decides who is evicted', () => {
  const t = setup();
  for (const id of ['a', 'b', 'c']) t.open(id);
  t.take();
  t.cards.handle('setBounds', { id: 'a', bounds: t.bounds(1) });
  t.cards.handle('open', { id: 'd', url: 'https://example.org/', bounds: t.bounds() });
  t.cards.handle('setBounds', { id: 'a', bounds: t.bounds(2) });
  t.cards.flush();
  assert.deepEqual(t.cards.ids(), ['c', 'd', 'a'], 'a was used before the open, so b is evicted');
  assert.deepEqual(t.views[0].ops.filter((o) => o[0] === 'bounds').map((o) => o[1].x), [10, 1, 2]);
});

test('closeAll drops what the replaced page queued and gives focus back once', () => {
  const t = setup();
  t.open('a');
  t.open('b');
  t.take();
  t.cards.handle('setBounds', { id: 'a', bounds: t.bounds(99) });
  t.cards.closeAll();
  t.cards.flush();
  assert.ok(!t.views[0].ops.some((o) => o[0] === 'bounds' && o[1].x === 99));
  assert.deepEqual(t.take(), [{ id: 'a', event: 'closed', reason: 'closed' }, { id: 'b', event: 'closed', reason: 'closed' }]);
  assert.equal(t.dash.focusCalls, 1);
  t.open('a');
  assert.deepEqual(t.cards.ids(), ['a'], 'the next page opens again');
  t.win.focused = false;
  t.dash.focusCalls = 0;
  t.cards.closeAll();
  assert.equal(t.dash.focusCalls, 0, 'an unfocused window is never given focus');
});

test('focus is read before the hide; shown is recorded only on success', () => {
  const t = setup();
  t.open('a');
  const [v] = t.views;
  v.onHide = () => { t.win.focused = false; };
  t.run('setVisible', { id: 'a', visible: false });
  assert.equal(t.dash.focusCalls, 1, 'the hide took the focus, but it was read before');
  v.onHide = null;
  t.run('setVisible', { id: 'a', visible: true });
  t.win.focused = true;
  t.dash.focusCalls = 0;
  v.failVisible = true;
  t.run('setVisible', { id: 'a', visible: false });
  assert.equal(t.dash.focusCalls, 0, 'a hide that failed gives nothing back');
  v.failVisible = false;
  t.run('setBounds', { id: 'a', bounds: t.bounds(5) });
  assert.deepEqual(v.ops.at(-1), ['visible', false], 'the failed hide is tried again');
  const u = setup();
  u.env.failBuild = false;
  u.open('b', 'https://example.com/', true);
  u.views[0].failVisible = true;
  u.run('setVisible', { id: 'b', visible: false });
  u.views[0].failVisible = false;
  u.run('setBounds', { id: 'b', bounds: u.bounds(6) });
  assert.deepEqual(u.views[0].ops.at(-1), ['visible', false]);
});

test('a card hidden for the idle time is closed and one shown again is kept', () => {
  const t = setup();
  t.open('a');
  t.open('b');
  t.take();
  t.c.advance(IDLE_TTL * 3);
  assert.deepEqual(t.cards.ids(), ['a', 'b'], 'a shown card never idles');
  t.run('setVisible', { id: 'a', visible: false });
  t.c.advance(IDLE_TTL - TICK);
  assert.deepEqual(t.cards.ids().sort(), ['a', 'b'], 'a brief hide is not enough');
  t.run('setVisible', { id: 'a', visible: true });
  t.c.advance(IDLE_TTL * 2);
  assert.deepEqual(t.cards.ids().sort(), ['a', 'b'], 're-shown before the end');
  t.run('setVisible', { id: 'a', visible: false });
  t.dash.focusCalls = 0;
  t.take();
  t.c.advance(IDLE_TTL + TICK);
  assert.deepEqual(t.cards.ids(), ['b']);
  assert.deepEqual(t.take(), [{ id: 'a', event: 'closed', reason: 'idle' }]);
  assert.equal(t.dash.focusCalls, 0, 'an idle close changes nothing the user sees');
});

test('a zero box or a hidden/minimized window counts as off screen', () => {
  const t = setup();
  t.open('a');
  t.run('setBounds', { id: 'a', bounds: { x: 0, y: 0, w: 0, h: 0 } });
  assert.deepEqual(t.views[0].ops.at(-1), ['visible', false], 'a zero box hides it');
  t.c.advance(IDLE_TTL + TICK);
  assert.deepEqual(t.cards.ids(), []);
  const u = setup();
  u.open('a');
  u.win.minimized = true;
  u.c.advance(IDLE_TTL + 2 * TICK);
  assert.deepEqual(u.cards.ids(), [], 'minimized');
  const w = setup();
  w.open('a');
  w.win.shown = false;
  w.c.advance(IDLE_TTL + 2 * TICK);
  assert.deepEqual(w.cards.ids(), [], 'hidden to the tray');
});

test('a backlog is applied at most a batch per timer turn', () => {
  const t = setup();
  t.open('a');
  const [v] = t.views;
  for (let i = 0; i < BATCH + 44; i += 1) t.cards.handle('reload', { id: 'a' });
  t.c.turn();
  assert.equal(v.ops.filter((o) => o[0] === 'reload').length, BATCH);
  t.c.turn();
  assert.equal(v.ops.filter((o) => o[0] === 'reload').length, BATCH + 44);
});

test('popups load in the card when allowed and are blocked otherwise', () => {
  const t = setup();
  t.open('a');
  const wc = t.views[0].webContents;
  t.take();
  assert.deepEqual(wc.openHandler({ url: 'https://example.org/pop' }), { action: 'deny' });
  assert.deepEqual(wc.ops.at(-1), ['load', 'https://example.org/pop']);
  assert.equal(t.take()[0].url, 'https://example.org/pop');
  for (const [url, code] of [['http://127.0.0.1:3000/', 'private_address'], ['javascript:alert(1)', 'scheme'],
    ['about:blank', 'scheme'], ['file:///etc/passwd', 'scheme']]) {
    assert.deepEqual(wc.openHandler({ url }), { action: 'deny' });
    assert.deepEqual(t.take(), [{ id: 'a', event: 'blocked', url, code }], url);
  }
  assert.deepEqual(wc.openHandler(undefined), { action: 'deny' });
});

test('every frame navigation and redirect passes the guard', async () => {
  const t = setup();
  t.open('a');
  const wc = t.views[0].webContents;
  t.take();
  for (const url of ['https://example.org/', 'about:blank', 'about:srcdoc']) {
    const ev = nav(url);
    wc.emit('will-frame-navigate', ev);
    assert.equal(ev.defaultPrevented, false, url);
  }
  const ev = nav('file:///etc/passwd');
  wc.emit('will-frame-navigate', ev);
  const twin = nav('file:///etc/passwd');
  wc.emit('will-navigate', twin, twin.url);
  assert.ok(ev.defaultPrevented && twin.defaultPrevented);
  assert.deepEqual(t.take(), [{ id: 'a', event: 'blocked', url: 'file:///etc/passwd', code: 'scheme' }], 'reported once');
  await Promise.resolve();
  const redirect = nav('http://example.com:49015/');
  wc.emit('will-redirect', redirect, redirect.url);
  assert.ok(redirect.defaultPrevented);
  assert.equal(t.take()[0].code, 'dashboard_port');
  const odd = { preventDefault() { this.done = true; } };
  wc.emit('will-navigate', odd, undefined);
  assert.ok(odd.done, 'an unreadable URL fails closed');
  const tag = nav('https://example.org/');
  wc.emit('will-attach-webview', tag);
  assert.ok(tag.defaultPrevented);
});

test('the isolated profile denies permissions and refuses downloads', () => {
  const t = setup();
  t.open('a');
  t.open('b');
  assert.deepEqual(t.sessionApi.partitions, [PARTITION], 'configured once');
  let granted = null;
  t.ses.permission(null, 'media', (ok) => { granted = ok; });
  assert.equal(granted, false);
  assert.equal(t.ses.permissionCheck(), false);
  assert.equal(t.ses.device(), false);
  const dl = nav('https://example.org/file.zip');
  t.ses.emit('will-download', dl, {});
  assert.ok(dl.defaultPrevented);
  let picked = null;
  const bt = nav('');
  t.views[0].webContents.emit('select-bluetooth-device', bt, [{ deviceId: 'x' }], (id) => { picked = id; });
  assert.ok(bt.defaultPrevented);
  assert.equal(picked, '');
});

test('state event shapes are exactly what browser.rs sent', () => {
  const t = setup();
  t.open('a');
  t.run('navigate', { id: 'a', url: 'http://localhost/' });
  t.views[0].webContents.openHandler({ url: 'http://10.0.0.1/' });
  t.run('close', { id: 'a' });
  const keys = t.take().map((s) => `${s.event}:${Object.keys(s).join(',')}`);
  assert.deepEqual(keys, [
    'state:id,event,url,title,loading,canGoBack,canGoForward',
    'error:id,event,code',
    'blocked:id,event,url,code',
    'closed:id,event,reason',
  ]);
});

test('focusedContents selects only a live shown focused browser view', () => {
  const t = setup();
  t.open('a');
  t.open('b');
  const [a, b] = t.views.map(v => v.webContents);
  a.isFocused = () => false;
  b.isFocused = () => true;
  assert.equal(t.cards.focusedContents(), b);
  b.destroyed = true;
  assert.equal(t.cards.focusedContents(), null);
  a.isFocused = () => true;
  assert.equal(t.cards.focusedContents(), a);
  t.run('setVisible', { id: 'a', visible: false });
  assert.equal(t.cards.focusedContents(), null);
  t.cards.closeAll();
});

test('hung cards report once, recover responsiveness, and stop publishing state on renderer loss', () => {
  const incidents = [], input = [];
  const t = setup({
    onRendererIncident: (contents, details) => incidents.push({ contents, details }),
    onCameraInput: (...args) => input.push(args),
  });
  t.open('one');
  const { webContents: wc, ops } = t.views[0];
  wc.isFocused = () => true;
  wc.id = 42;
  ops.length = 0;
  t.take();
  wc.emit('unresponsive');
  wc.emit('unresponsive');
  wc.emit('responsive');
  assert.deepEqual(t.take(), [], 'a hang is not a crash');
  assert.equal(t.cards.focusedContents(), wc);
  wc.emit('render-process-gone', {}, { reason: 'oom', exitCode: 137 });
  assert.equal(t.cards.focusedContents(), null);
  assert.deepEqual(t.take(), [{ id: 'one', event: 'error', code: 'renderer-crashed' }]);
  for (const event of ['render-process-gone', 'unresponsive', 'responsive', 'did-navigate', 'did-navigate-in-page',
    'did-start-loading', 'did-stop-loading', 'did-fail-load', 'page-title-updated', 'before-input-event']) {
    wc.emit(event, {}, 'stale');
  }
  assert.equal(wc.openHandler({ url: 'https://example.org/' }).action, 'deny');
  for (const op of ['goBack', 'goForward']) t.run(op, { id: 'one' });
  assert.deepEqual([t.take(), ops, input], [[], [], []]);
  const logged = t.logs.map(line => JSON.parse(line));
  assert.deepEqual(logged.map(row => row.event), ['unresponsive', 'responsive', 'render-process-gone']);
  assert.deepEqual(logged[2], {
    event: 'render-process-gone', view: 'webcard', processType: 'renderer', id: 42, cardId: 'one', reason: 'oom', exitCode: 137,
  });
  assert.deepEqual(incidents.map(x => x.details), [logged[0], logged[2]]);
  assert.ok(incidents.every(x => x.contents === wc));
  t.run('reload', { id: 'one' });
  assert.deepEqual(ops, [['reload']]);
  wc.emit('did-stop-loading');
  assert.equal(t.take().at(-1).loading, false);
  assert.equal(t.cards.focusedContents(), wc);
});

test('a crashed card can be navigated or reloaded explicitly and an idle predecessor cannot affect its replacement', () => {
  const incidents = [];
  const t = setup({ onRendererIncident: contents => incidents.push(contents) });
  t.open('a');
  const { webContents: old, ops } = t.views[0];
  ops.length = 0;
  old.url = 'about:blank';
  old.emit('render-process-gone', {}, { reason: 'crashed' });
  t.run('reload', { id: 'a' });
  assert.deepEqual(ops, [['load', 'https://example.com/']]);
  old.emit('render-process-gone', {}, { reason: 'crashed' });
  t.run('navigate', { id: 'a', url: 'https://example.org/' });
  assert.deepEqual(ops.slice(1), [['load', 'https://example.org/']]);
  old.emit('render-process-gone', {}, { reason: 'crashed' });
  t.take();
  t.run('setVisible', { id: 'a', visible: false });
  t.c.advance(IDLE_TTL + TICK);
  assert.deepEqual(t.take(), [{ id: 'a', event: 'closed', reason: 'idle' }]);
  t.open('a');
  t.take();
  old.emit('unresponsive');
  old.emit('render-process-gone', {}, { reason: 'late' });
  old.emit('did-stop-loading');
  assert.deepEqual(t.take(), []);
  assert.equal(incidents.length, 3);
  t.views[1].webContents.emit('render-process-gone', {}, { reason: 'crashed' });
  assert.deepEqual(t.take(), [{ id: 'a', event: 'error', code: 'renderer-crashed' }]);
  assert.equal(incidents[3], t.views[1].webContents);
});

test('plain platform CmdOrCtrl+R reloads a focused live native browser card once', () => {
  for (const platform of ['darwin', 'win32', 'linux']) {
    const t = setup({ platform });
    t.open('a');
    const { webContents: wc, ops } = t.views[0];
    wc.isFocused = () => true;
    ops.length = 0;
    const mod = platform === 'darwin'
      ? { meta: true, control: false }
      : { control: true, meta: false };
    const otherMod = platform === 'darwin'
      ? { control: true, meta: false }
      : { meta: true, control: false };
    const send = (input) => {
      let prevented = 0;
      wc.emit('before-input-event', { preventDefault() { prevented += 1; } }, input);
      return prevented;
    };

    assert.equal(send({ type: 'keyDown', key: 'r', ...mod }), 1, platform);
    assert.equal(send({ type: 'keyDown', key: 'R', ...mod }), 1, platform);
    assert.equal(ops.filter(([op]) => op === 'reload').length, 2, platform);

    for (const ignored of [
      { type: 'keyDown', key: 'r', ...mod, isAutoRepeat: true },
      { type: 'keyDown', key: 'r', ...mod, shift: true },
      { type: 'keyDown', key: 'r', ...mod, alt: true },
      { type: 'keyDown', key: 'r', ...otherMod },
      { type: 'keyDown', key: 'r', control: true, meta: true },
      { type: 'keyDown', key: 'k', ...mod },
      { type: 'keyDown', key: 'F5', ...mod },
      { type: 'keyUp', key: 'r', ...mod },
    ]) {
      assert.equal(send(ignored), 0, `${platform}: ${JSON.stringify(ignored)}`);
    }
    assert.equal(ops.filter(([op]) => op === 'reload').length, 2, platform);

    wc.isFocused = () => false;
    assert.equal(send({ type: 'keyDown', key: 'r', ...mod }), 0, `${platform}: unfocused`);
    wc.isFocused = () => true;

    t.cards.suppressForCamera(true);
    assert.equal(send({ type: 'keyDown', key: 'r', ...mod }), 0, `${platform}: suppressed`);
    t.cards.suppressForCamera(false);

    t.run('setVisible', { id: 'a', visible: false });
    assert.equal(send({ type: 'keyDown', key: 'r', ...mod }), 0, `${platform}: hidden`);
    t.run('setVisible', { id: 'a', visible: true });

    wc.emit('render-process-gone', {}, { reason: 'crashed' });
    assert.equal(send({ type: 'keyDown', key: 'r', ...mod }), 0, `${platform}: crashed`);

    wc.destroyed = true;
    assert.equal(send({ type: 'keyDown', key: 'r', ...mod }), 0, `${platform}: destroyed`);
    assert.equal(ops.filter(([op]) => op === 'reload').length, 2, platform);
  }
});

test('each card page is handed to the leave guard hook once; a throwing hook only logs', () => {
  const attached = [];
  const t = setup({ attachLeaveGuard: (wc) => attached.push(wc) });
  t.open('a');
  t.open('b');
  assert.deepEqual(attached, t.views.map((view) => view.webContents));
  t.run('navigate', { id: 'a', url: 'https://example.com/next' });
  assert.equal(attached.length, 2, 'navigating an open card does not wire it again');

  const failing = setup({ attachLeaveGuard: () => { throw new Error('boom'); } });
  failing.open('a');
  assert.deepEqual(failing.cards.ids(), ['a'], 'the card still opens');
  assert.ok(failing.logs.some((line) => /leave guard failed: boom/.test(line)), failing.logs.join('\n'));

  const plain = setup();
  plain.open('a');
  assert.deepEqual(plain.cards.ids(), ['a'], 'the hook is optional');
});

test('cards stay hidden until every suppression reason clears', () => {
  for (const [first, last] of [['camera', 'reload-overlay'], ['reload-overlay', 'camera']]) {
    const t = setup();
    t.open('a');
    const [a] = t.views;
    assert.equal(a.visible, true);
    assert.equal(t.cards.setSuppressed(first, true), true);
    assert.equal(t.cards.setSuppressed(last, true), true);
    t.open('b');
    assert.deepEqual(t.views.map((v) => v.visible), [false, false], 'a card opened meanwhile stays hidden');
    assert.equal(t.cards.setSuppressed(first, true), true, 'setting a reason twice is one reason');
    assert.equal(t.cards.setSuppressed(first, false), true);
    assert.deepEqual(t.views.map((v) => v.visible), [false, false], `${last} still holds`);
    t.cards.setSuppressed(first, false);
    t.cards.setSuppressed('unknown', false);
    assert.deepEqual(t.views.map((v) => v.visible), [false, false]);
    assert.equal(t.cards.setSuppressed(last, false), true);
    assert.deepEqual(t.views.map((v) => v.visible), [true, true]);
  }
});

test('suppressForCamera is the camera reason of setSuppressed', () => {
  const t = setup();
  t.open('a');
  const [a] = t.views;
  t.cards.suppressForCamera(true);
  t.cards.setSuppressed('camera', false);
  assert.equal(a.visible, true);
  t.cards.setSuppressed('camera', true);
  t.cards.setSuppressed('reload-overlay', true);
  t.cards.suppressForCamera(false);
  assert.equal(a.visible, false);
  t.cards.setSuppressed('reload-overlay', false);
  assert.equal(a.visible, true);
  a.failVisible = true;
  assert.equal(t.cards.suppressForCamera(true), false, 'a card that could not be hidden is reported');
});

test('onChildViewAdded follows each card that joined the window', () => {
  const added = [];
  let t;
  t = setup({ onChildViewAdded: (view) => { added.push([view, t.win.contentView.children.at(-1) === view]); throw new Error('hook bug'); } });
  t.open('a');
  t.open('b');
  assert.deepEqual(added.map(([view, onTop]) => [t.views.indexOf(view), onTop]), [[0, true], [1, true]]);
  assert.deepEqual(t.cards.ids(), ['a', 'b'], 'a throwing hook does not lose the card');
  t.run('setBounds', { id: 'a', bounds: t.bounds(43) });
  assert.equal(added.length, 2);
  t.env.failAdd = true;
  t.open('c');
  assert.equal(added.length, 2, 'a card that could not join is not announced');
});
