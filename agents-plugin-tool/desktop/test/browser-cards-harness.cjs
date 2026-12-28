'use strict';
// Fake Electron objects and a fake clock for the BrowserCards suites
// (browser-cards.test.cjs, browser-cards-v2.test.cjs, browser-history.test.cjs).
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { BrowserCards } = require('../electron/browser-cards.cjs');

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
  constructor(ops, env) {
    super();
    this.ops = ops;
    this.url = '';
    this.back = false;
    this.forward = false;
    this.destroyed = false;
    this.openHandler = null;
    this.focused = false;
    this.zoomMode = 'default';
    this.zoomLevel = 0;
    this.captures = [];
    this.entries = [];
    this.activeIndex = -1;
    this.restores = [];
    this.navigationHistory = {
      getAllEntries: () => { if (this.destroyed) throw new Error('destroyed'); return this.entries; },
      getActiveIndex: () => this.activeIndex,
      /** Stays open until its test settles it through `restores`. */
      restore: (history) => {
        this.ops.push(['restore', history]);
        if (env.failRestore) throw env.failRestore;
        return new Promise((resolve, reject) => { this.restores.push({ resolve, reject }); });
      },
      canGoBack: () => this.back, canGoForward: () => this.forward,
      goBack: () => this.ops.push(['goBack']), goForward: () => this.ops.push(['goForward']),
    };
  }
  isFocused() { return this.focused; }
  focus() { this.ops.push(['focus']); this.focused = true; this.emit('focus'); }
  copy() { this.ops.push(['copy']); }
  cut() { this.ops.push(['cut']); }
  paste() { this.ops.push(['paste']); }
  setZoomMode(mode) { this.ops.push(['zoomMode', mode]); this.zoomMode = mode; }
  getZoomMode() { return this.zoomMode; }
  setZoomLevel(level) { this.ops.push(['zoomLevel', level]); this.zoomLevel = level; }
  getZoomLevel() { return this.zoomLevel; }
  stop() { this.ops.push(['stop']); }
  /** Each read stays open until its test settles it through `captures`. */
  capturePage() {
    return new Promise((resolve, reject) => { this.captures.push({ resolve, reject }); });
  }
  loadURL(url) { this.ops.push(['load', url]); this.url = url; return Promise.reject(new Error('ERR_ABORTED')); }
  getURL() { return this.url; }
  reload() { this.ops.push(['reload']); }
  reloadIgnoringCache() { this.ops.push(['reloadIgnoringCache']); }
  close() { this.ops.push(['close']); this.destroyed = true; }
  isDestroyed() { return this.destroyed; }
  setWindowOpenHandler(fn) { this.openHandler = fn; }
}

function setup(extra = {}) {
  const c = clock();
  const states = [];
  // View changes ('v0 show') and card events ('a:shown') in the one order they happened.
  const trace = [];
  const logs = [];
  const views = [];
  const env = { failBuild: false, failAdd: false, failRestore: null };
  class FakeView {
    constructor(opts) {
      if (env.failBuild) throw new Error('no view');
      this.opts = opts;
      this.ops = [];
      this.webContents = new FakeWC(this.ops, env);
      this.failVisible = false;
      this.onHide = null;
      this.name = `v${views.length}`;
      views.push(this);
    }
    setBounds(r) { this.ops.push(['bounds', r]); this.bounds = r; }
    setVisible(v) {
      if (this.failVisible) throw new Error('gone');
      this.ops.push(['visible', v]);
      trace.push(`${this.name} ${v ? 'show' : 'hide'}`);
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
    window: win, WebContentsView: FakeView, session: sessionApi, emitState: (s) => { states.push(s); trace.push(`${s.id}:${s.event}`); },
    openExternal: () => assert.fail('popups load in the card'), log: (m) => logs.push(m), timers: c, ...extra,
  });
  const run = (op, fields) => { cards.handle(op, { op, ...fields }); cards.flush(); };
  const bounds = (x = 10) => ({ x, y: 20, w: 300, h: 200 });
  const open = (id, url = 'https://example.com/', visible = true) => run('open', { id, url, bounds: bounds(), visible });
  const take = () => states.splice(0);
  return { c, cards, states, take, trace, logs, views, env, ses, sessionApi, dash, win, run, open, bounds };
}

/** Opens a keyed card and answers its view; its own events move to `t.opened`, older ones are dropped. */
function card(t, id, fields = {}) {
  t.take();
  t.run('open', { id, url: 'https://example.com/', bounds: t.bounds(), visible: true, cardKey: `key-${id}`, ...fields });
  const view = t.views.at(-1);
  t.opened = t.take();
  t.trace.length = 0;
  return view;
}

/** Lets every promise already settled reach main. */
const settle = () => new Promise((resolve) => { setImmediate(resolve); });
const mainNavigation = (wc, isSameDocument = false) => wc.emit('did-start-navigation', { isMainFrame: true, isSameDocument });

/** What the engine reports while only a frame inside the page moves. */
function subframeMoves(wc) {
  wc.emit('did-start-navigation', { isMainFrame: false, isSameDocument: false });
  wc.emit('did-start-navigation', {}, 'https://example.org/frame', false, false);
  wc.emit('did-navigate-in-page', {}, 'https://example.org/frame#part', false);
  wc.emit('did-fail-load', {}, -105, 'ERR_NAME_NOT_RESOLVED', 'https://example.org/frame', false);
}

module.exports = { setup, card, settle, mainNavigation, subframeMoves };
