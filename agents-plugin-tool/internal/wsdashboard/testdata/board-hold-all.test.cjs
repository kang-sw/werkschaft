'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const enTable = JSON.parse(fs.readFileSync(path.join(__dirname, '..', '..', 'wsi18n', 'tables', 'en.json'), 'utf8'));
const gallerySource = readAssetSource('wsdashboard', 'gallery.js');
const cardsSource = readAssetSource('wsdashboard', 'cards.js');
const confirmSource = readAssetSource('wsdashboard', 'confirm.js');
const overviewSource = readAssetSource('wsdashboard', 'overview.js');
const mountSource = readAssetSource('wsdashboard', 'dashboard-board-mount.js');
const pillSource = readAssetSource('wswhiteboard', 'pill.js');

function extractGalleryMount() {
  const from = mountSource.indexOf('  var cardBoard =');
  const to = mountSource.indexOf('\n  function resetBoardCards', from);
  assert(from >= 0 && to > from, 'gallery mount registration present in dashboard-board-mount.js');
  return mountSource.slice(from, to);
}

function extractHoldAllAction() {
  const from = mountSource.indexOf('holdAll: worktree ? null :');
  const to = mountSource.indexOf('\n        },', from);
  assert(from >= 0 && to > from, 'holdAll handler present in dashboard-board-mount.js');
  return '({' + mountSource.slice(from, to) + '}).holdAll';
}

function makeHarness(opts = {}) {
  let layoutReads = 0;
  const readPhases = [], writePhases = [];
  function flushPhases() {
    while (readPhases.length || writePhases.length) {
      for (const fn of readPhases.splice(0)) fn();
      for (const fn of writePhases.splice(0)) fn();
    }
  }
  function matchSingle(el, sel) {
    sel = sel.trim();
    if (!sel) return false;
    if (sel.startsWith(':scope > ')) sel = sel.slice(9).trim();
    const m = sel.match(/^([a-z0-9]*)((?:[.#][\w-]+|\[[\w-]+(?:\^?="[^"]*")?\]|:not\(\[[\w-]+\]\))*)$/i);
    if (!m) return false;
    if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
    const tokens = m[2].match(/[.#][\w-]+|\[[\w-]+(?:\^?="[^"]*")?\]|:not\(\[[\w-]+\]\)/g) || [];
    return tokens.every((tok) => {
      if (tok[0] === '.') return el.classList.contains(tok.slice(1));
      if (tok[0] === '#') return el.getAttribute('id') === tok.slice(1);
      if (tok.startsWith(':not([')) return !el.hasAttribute(tok.slice(6, -2));
      const pfx = tok.indexOf('^=');
      if (pfx >= 0) return String(el.getAttribute(tok.slice(1, pfx)) || '').startsWith(tok.slice(pfx + 3, -2));
      const eq = tok.indexOf('=');
      if (eq < 0) return el.hasAttribute(tok.slice(1, -1));
      return el.getAttribute(tok.slice(1, eq)) === tok.slice(eq + 2, -2);
    });
  }
  class El {
    constructor(tag, attrs = {}, children = []) {
      this.nodeType = 1;
      this.tagName = String(tag).toUpperCase();
      this.attrs = {};
      this.children = [];
      this.parentNode = null;
      this.listeners = {};
      this.captureListeners = {};
      this.hidden = !!attrs._hidden;
      this.disabled = false;
      this.inert = false;
      this.open = !!attrs._open;
      this.checked = !!attrs._checked;
      this.value = attrs._value || '';
      this._text = attrs._text || '';
      this._html = '';
      this.style = {
        props: {},
        setProperty(k, v) { this.props[k] = v; },
        getPropertyValue(k) { return this.props[k] || ''; },
        removeProperty(k) { delete this.props[k]; }
      };
      for (const [k, v] of Object.entries(attrs)) {
        if (!k.startsWith('_')) this.attrs[k] = String(v);
      }
      const me = this;
      this.classList = {
        contains: (c) => (me.attrs.class || '').split(/\s+/).filter(Boolean).includes(c),
        add: (...cs) => {
          const s = new Set((me.attrs.class || '').split(/\s+/).filter(Boolean));
          cs.forEach((c) => { if (c) s.add(c); });
          me.attrs.class = Array.from(s).join(' ');
        },
        remove: (...cs) => {
          const drop = new Set(cs);
          me.attrs.class = (me.attrs.class || '').split(/\s+/).filter((x) => x && !drop.has(x)).join(' ');
        },
        toggle: (c, on) => {
          const want = on === undefined ? !me.classList.contains(c) : !!on;
          if (want) me.classList.add(c); else me.classList.remove(c);
          return want;
        }
      };
      for (const ch of children) this.appendChild(ch);
    }
    get parentElement() { return this.parentNode; }
    get firstChild() { return this.children[0] || null; }
    get firstElementChild() { return this.children.find((c) => c.nodeType === 1) || null; }
    get lastChild() { return this.children[this.children.length - 1] || null; }
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.children.indexOf(this);
      return i >= 0 ? this.parentNode.children[i + 1] || null : null;
    }
    get nextElementSibling() { return this.nextSibling; }
    get childNodes() { return this.children; }
    get attributes() {
      return Object.entries(this.attrs).map(([name, value]) => ({ name, value }));
    }
    get className() { return this.attrs.class || ''; }
    set className(v) { this.attrs.class = String(v); }
    get id() { return this.attrs.id || ''; }
    set id(v) { this.attrs.id = String(v); }
    get title() { return this.attrs.title || ''; }
    set title(v) { this.attrs.title = String(v); }
    get innerHTML() { return this._html; }
    set innerHTML(v) {
      this.textContent = '';
      this._html = String(v);
      // Production queries the nodes it writes as markup (the ask jump bar), so
      // build them. Fixture text nodes fold into their parent's own text.
      const open = [this];
      for (const [, close, tag, attrs, self, text] of this._html.matchAll(/<(\/?)([a-z][\w-]*)((?:\s+[\w:-]+="[^"]*")*)\s*(\/?)>|([^<]+)/gi)) {
        const parent = open[open.length - 1];
        if (text !== undefined) { parent._text += text; continue; }
        if (close) {
          assert.equal(parent.tagName, tag.toUpperCase(), 'balanced fixture markup: ' + this._html);
          open.pop();
          continue;
        }
        const child = parent.appendChild(new El(tag, Object.fromEntries([...attrs.matchAll(/([\w:-]+)="([^"]*)"/g)].map((m) => [m[1], m[2]]))));
        if (!self) open.push(child);
      }
      assert.equal(open.length, 1, 'closed fixture markup: ' + this._html);
    }
    get textContent() {
      if (!this.children.length) return this._text;
      return this._text + this.children.map((c) => c.textContent).join('');
    }
    set textContent(v) {
      this._text = String(v);
      this.children.forEach((c) => { c.parentNode = null; });
      this.children = [];
    }
    get isConnected() {
      for (let p = this; p; p = p.parentNode) if (p === html) return true;
      return false;
    }
    get offsetParent() { layoutReads++; return this; }
    get offsetWidth() { layoutReads++; return 200; }
    get offsetHeight() { layoutReads++; return 40; }
    get scrollWidth() { layoutReads++; return 200; }
    get clientWidth() { layoutReads++; return 200; }
    get clientHeight() { layoutReads++; return 200; }
    get clientTop() { layoutReads++; return 0; }
    getBoundingClientRect() { layoutReads++; return { top: 0, bottom: 200, left: 0, right: 400, width: 400, height: 200 }; }
    hasAttribute(k) { return k in this.attrs; }
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    removeAttribute(k) { delete this.attrs[k]; }
    toggleAttribute(k, on = !this.hasAttribute(k)) { if (on) this.setAttribute(k, ''); else this.removeAttribute(k); return on; }
    matches(sel) { return sel.split(',').some((p) => matchSingle(this, p)); }
    appendChild(n) {
      if (!n) return n;
      if (n.parentNode) n.parentNode.removeChild(n);
      n.parentNode = this;
      this.children.push(n);
      return n;
    }
    insertBefore(n, ref) {
      if (n.parentNode) n.parentNode.removeChild(n);
      n.parentNode = this;
      const i = ref ? this.children.indexOf(ref) : -1;
      if (i < 0) this.children.push(n); else this.children.splice(i, 0, n);
      return n;
    }
    removeChild(n) {
      const i = this.children.indexOf(n);
      if (i >= 0) this.children.splice(i, 1);
      n.parentNode = null;
      return n;
    }
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
    contains(n) { for (let p = n; p; p = p.parentNode) if (p === this) return true; return false; }
    focus() { doc.activeElement = this; }
    blur() { if (doc.activeElement === this) doc.activeElement = body; }
    showModal() { this.open = true; }
    close() { this.open = false; this.dispatchEvent({ type: 'close' }); }
    click() {
      const ev = { type: 'click', target: this, detail: 1, clientX: 50, clientY: 50, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {} };
      this.dispatchEvent(ev);
    }
    closest(sel) {
      const parts = sel.split(',').map((s) => s.trim());
      for (let p = this; p; p = p.parentNode) {
        if (parts.some((part) => matchSingle(p, part))) return p;
      }
      return null;
    }
    querySelectorAll(sel) {
      const parts = sel.split(',').map((s) => s.trim()).filter(Boolean);
      const out = [];
      for (const s of parts) {
        if (s.includes(' > ')) {
          const fromScope = s.startsWith(':scope > ');
          const chain = (fromScope ? s.slice(9) : s).split(' > ').map((x) => x.trim());
          let cur = fromScope ? [this] : this.querySelectorAll(chain.shift());
          for (const seg of chain) {
            const next = [];
            for (const node of cur) for (const ch of node.children) if (matchSingle(ch, seg)) next.push(ch);
            cur = next;
          }
          for (const hit of cur) if (!out.includes(hit)) out.push(hit);
        } else {
          const walk = (node) => {
            for (const ch of node.children) {
              if (matchSingle(ch, s) && !out.includes(ch)) out.push(ch);
              walk(ch);
            }
          };
          walk(this);
        }
      }
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    addEventListener(type, fn, cap) {
      const map = cap === true || (cap && cap.capture) ? this.captureListeners : this.listeners;
      (map[type] ||= []).push(fn);
    }
    removeEventListener(type, fn, cap) {
      const map = cap === true || (cap && cap.capture) ? this.captureListeners : this.listeners;
      if (map[type]) map[type] = map[type].filter((f) => f !== fn);
    }
    dispatchEvent(evt, bubbles = evt && evt.bubbles !== false) {
      const e = Object.assign({ target: this, preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this._stopped = true; }, stopImmediatePropagation() { this._imm = true; } }, evt);
      const pathNodes = [];
      for (let p = this; p; p = p.parentNode) pathNodes.push(p);
      for (let i = pathNodes.length - 1; i >= 0; i--) {
        for (const fn of (pathNodes[i].captureListeners[e.type] || []).slice()) {
          fn(e);
          if (e._imm) return e;
        }
      }
      if (!bubbles) {
        for (const fn of (this.listeners[e.type] || []).slice()) {
          fn(e);
          if (e._imm) break;
        }
        return e;
      }
      for (const p of pathNodes) {
        for (const fn of (p.listeners[e.type] || []).slice()) {
          fn(e);
          if (e._imm) return e;
        }
        if (e._stopped) break;
      }
      return e;
    }
  }

  const html = new El('html', { 'data-rid': 'sess-ui' });
  const body = new El('body');
  const grid = new El('main', { class: 'dgrid live' });
  const bcol = new El('div', { id: 'bcol' });
  const board = new El('div', { id: 'r-board', class: 'r-board' });
  bcol.appendChild(board);
  grid.appendChild(bcol);
  body.appendChild(grid);
  html.appendChild(body);
  const doc = {
    documentElement: html,
    body,
    activeElement: body,
    createElement: (tag) => new El(tag),
    createElementNS: (_ns, tag) => new El(tag),
    getElementById: (id) => html.querySelector('#' + id),
    querySelector: (sel) => html.querySelector(sel),
    querySelectorAll: (sel) => html.querySelectorAll(sel),
    addEventListener: (t, fn, c) => html.addEventListener(t, fn, c),
    removeEventListener: (t, fn, c) => html.removeEventListener(t, fn, c),
    dispatchEvent: (e) => html.dispatchEvent(e),
    fonts: null
  };

  function makeAsk(id, kind = 'policy') {
    const holdBtn = new El('button', { class: 'btn mini wb-hold-toggle', 'data-wb-hold': '', 'aria-pressed': 'false' });
    if (kind === 'check') {
      const inp = new El('input', { type: 'checkbox' });
      return new El('div', { class: 'ckrow', id: 'item-' + id, 'data-id': String(id) }, [new El('label', { class: 'ck' }, [inp]), holdBtn]);
    }
    return new El('div', { class: 'card policy', id: 'item-' + id, 'data-id': String(id) }, [holdBtn]);
  }
  function makeTopic(name, children, state = 'awaiting-confirmation') {
    const tname = new El('span', { class: 'tname', _text: name });
    const pinBtn = new El('button', { class: 'btn mini tpin', 'aria-pressed': 'false' });
    const foldBtn = new El('button', { class: 'btn mini topic-state wb-topic-fold', 'aria-expanded': 'true', 'aria-label': 'Fold' });
    const maxBtn = new El('button', { class: 'btn mini d-max' });
    const tbar = new El('div', { class: 'tbar' }, [tname, pinBtn, foldBtn, maxBtn]);
    const sec = new El('section', {
      class: 'topic', id: 'topic-' + name, 'data-topic': name, 'data-state': state, 'data-open-asks': 'true', 'data-size': 'base'
    }, [new El('div', { class: 'tophead' }, [tbar]), new El('div', { class: 'tbody wb-asks' }, children)]);
    return sec;
  }

  const fetches = [], toasts = [], store = new Map();
  const win = {
    innerWidth: 1200,
    innerHeight: 800,
    addEventListener: (t, fn, c) => html.addEventListener(t, fn, c),
    removeEventListener: (t, fn, c) => html.removeEventListener(t, fn, c),
    requestAnimationFrame: () => 1,
    cancelAnimationFrame: () => {},
    wsReadPhase(fn) { readPhases.push(fn); return fn; },
    wsWritePhase(fn) { writePhases.push(fn); return fn; },
    IntersectionObserver: function () { return { observe() {}, unobserve() {}, disconnect() {} }; },
    MutationObserver: function () { return { observe() {}, disconnect() {} }; },
    WsToast: { show(msg, toastOpts) { toasts.push({ msg, opts: toastOpts }); return { close() {} }; } },
    fetch(url, init) {
      return new Promise((resolve) => { fetches.push({ url, body: JSON.parse(init.body), resolve }); });
    }
  };
  const wsT = (k, ...args) => String(enTable[k] || k).replace(/\{(\d+)\}/g, (_, i) => args[i]);
  const wsTn = (k, n) => wsT(n === 1 ? k + '.one' : k + '.other', String(n));

  const ctx = vm.createContext({
    window: win, document: doc, Map, Set, Array, Promise, Math, String, Number, Boolean, Error, Object, JSON,
    parseInt, encodeURIComponent, IntersectionObserver: win.IntersectionObserver, MutationObserver: win.MutationObserver,
    fetch: (url, init) => url === '/api/gallery/global-panels' ? Promise.resolve({ok:true, json:() => Promise.resolve({panels:[]})}) : win.fetch(url, init),
    CustomEvent: function (t, o) { return Object.assign({ type: t }, o || {}); },
    Event: function (t, o) { return Object.assign({ type: t }, o || {}); },
    setTimeout, clearTimeout, requestAnimationFrame: win.requestAnimationFrame, cancelAnimationFrame: win.cancelAnimationFrame,
    getComputedStyle: () => ({ overflowY: 'visible', scrollPaddingTop: '0', getPropertyValue: () => '' }),
    wsT, wsTn, toast(msg, toastOpts) { win.WsToast.show(msg, toastOpts); }, worktree: !!opts.worktree
  });
  vm.runInContext(readAssetSource('wswhiteboard', 'board-popup-composer.js'), ctx);
  vm.runInContext(gallerySource, ctx);
  vm.runInContext(cardsSource, ctx);
  vm.runInContext(confirmSource, ctx);
  vm.runInContext(overviewSource, ctx);
  const holdAllFn = vm.runInContext(extractHoldAllAction(), ctx);

  return {
    El, doc, html, body, board, win, fetches, toasts, makeAsk, makeTopic, wsT, wsTn,
    resetReads() { layoutReads = 0; },
    reads() { return layoutReads; },
    mount() {
      win.WsCards.mount(board, {
        key: 'k1',
        load: (k) => store.get(k) || null,
        save: (k, v) => { if (v === null) store.delete(k); else store.set(k, v); },
        host: bcol,
        mode: () => ({ width: 1200, tabs: false }),
        layout: () => {},
        toolbar: {
          overview: () => { if (win.WsOverview) win.WsOverview.toggle(); },
          filter: (run) => run(),
          download: opts.worktree ? null : () => {},
          files: null,
          stageFill: () => {},
          holdAll: holdAllFn
        }
      });
      flushPhases();
    },
    bootPill() { vm.runInContext(pillSource, ctx); flushPhases(); return win.wbPill; }
  };
}

test('worktree mode omits .board-hold-all and live mode renders it beside #board-audit-slot with #i-pause', () => {
  const wt = makeHarness({ worktree: true });
  wt.mount();
  assert.equal(wt.board.querySelector('.board-hold-all'), null);

  const live = makeHarness({ worktree: false });
  live.board.appendChild(live.makeTopic('t1', [live.makeAsk(1)]));
  live.mount();
  live.bootPill();
  const btn = live.board.querySelector('.board-hold-all');
  const vdiv = live.board.querySelector('.board-acts-vdiv');
  const auditSlot = live.board.querySelector('#board-audit-slot');
  assert.ok(btn, 'live board renders .board-hold-all');
  assert.match(btn.innerHTML, /<use href="#i-pause"\/>/);
  assert.equal(vdiv.nextElementSibling, auditSlot, 'preserves .board-acts-vdiv + #board-audit-slot');
  assert.equal(auditSlot.nextElementSibling, btn, 'places .board-hold-all immediately beside #board-audit-slot');
  assert.equal(btn.disabled, false);
  assert.equal(btn.title, live.wsTn('js.board.toolbar.hold_all.title', 1));
});

test('toolbar button syncs with zero layout reads across fold, details toggle, max, and pill state', () => {
  const h = makeHarness();
  const det = new h.El('details', { _open: false }, [h.makeAsk(2)]);
  const t1 = h.makeTopic('t1', [h.makeAsk(1), det]);
  h.board.appendChild(t1);
  h.mount();
  h.bootPill();
  const btn = h.board.querySelector('.board-hold-all');

  // Hold all is server-backed (all_open): asks inside closed <details> count too.
  assert.equal(btn.disabled, false);
  assert.equal(btn.title, 'Hold 2 open asks for later');

  // Opening closed <details> fires non-bubbling toggle captured by #r-board with zero layout reads.
  h.resetReads();
  det.open = true;
  det.dispatchEvent({ type: 'toggle', bubbles: false }, false);
  assert.equal(h.reads(), 0);
  assert.equal(btn.title, 'Hold 2 open asks for later');

  // Folding the topic keeps its asks in scope: the server holds folded asks too.
  t1.querySelector('.topic-state').click();
  assert.equal(t1.getAttribute('data-size'), 'fold');
  assert.equal(btn.disabled, false);
  assert.equal(btn.title, 'Hold 2 open asks for later');

  // Direct syncHoldAll performs zero layout reads whether the folded topic is maximized or not.
  h.resetReads();
  t1.setAttribute('data-max', '');
  h.win.WsCards.syncHoldAll();
  assert.equal(h.reads(), 0);
  assert.equal(btn.disabled, false);
  t1.removeAttribute('data-max');
  h.win.WsCards.syncHoldAll();
  assert.equal(h.reads(), 0);
  assert.equal(btn.disabled, false);

  // Unfold; a draft does not take an ask out of scope (only explicit answers outrank holds),
  // per-item holds do, synchronously and with 0 layout reads.
  t1.querySelector('.topic-state').click();
  assert.equal(btn.disabled, false);
  h.resetReads();
  h.win.WsBoardNotes.set('item:1', {text:'reply'});
  t1.dispatchEvent({ type:'wb:note-change', bubbles:true });
  h.doc.getElementById('item-2').querySelector('.wb-hold-toggle').click();
  assert.equal(h.reads(), 0);
  assert.equal(btn.disabled, false);
  assert.equal(btn.title, 'Hold 1 open ask for later');
  // A drafted ask cannot be held per item; once the draft is cleared, holding it empties the scope.
  h.win.WsBoardNotes.delete('item:1');
  t1.dispatchEvent({ type:'wb:note-change', bubbles:true });
  h.doc.getElementById('item-1').querySelector('.wb-hold-toggle').click();
  assert.equal(h.reads(), 0);
  assert.equal(btn.disabled, true);
  assert.equal(btn.title, 'No open asks to hold');
});

test('holdAll modal confirms the all_open scope, discloses filtered-out asks, and toasts without holding on failure', async () => {
  const h = makeHarness();
  const a1 = h.makeAsk(1);
  const a2 = h.makeAsk(2);
  const a3 = h.makeAsk(3);
  const a4 = h.makeAsk(4);
  const t1 = h.makeTopic('t1', [a1, a2, a3]);
  const t2 = h.makeTopic('t2', [a4], 'waiting');
  h.board.appendChild(t1);
  h.board.appendChild(t2);
  h.mount();
  h.bootPill();
  const btn = h.board.querySelector('.board-hold-all');
  assert.equal(btn.title, 'Hold 4 open asks for later');
  // The topic-state filter hides t2.
  t2.setAttribute('data-state-filtered', '');
  h.win.WsCards.syncHoldAll();
  assert.equal(btn.title, 'Hold 3 open asks for later');
  const settle = () => new Promise((r) => setImmediate(r));

  // Filtered view: the confirm names the scope and discloses asks in topics the filter hides.
  btn.click();
  let dlg = h.body.querySelector('dialog.ws-confirm');
  assert.ok(dlg);
  assert.equal(dlg.querySelector('h2').textContent, 'Hold 3 open asks for later? 1 more open ask in topics hidden by the filter stays open.');
  let yes = dlg.querySelector('.pbtn.go');
  assert.ok(yes, 'confirm action uses primary .pbtn.go');
  yes.click();
  await settle();
  assert.equal(h.fetches.length, 1);
  assert.match(h.fetches[0].url, /\/board\/holds$/);
  assert.deepEqual(JSON.parse(JSON.stringify(h.fetches[0].body)), { all_open: true, held: true, topics: ['t1'], expect_count: 3, max_id: 3 });
  // No optimistic flip: nothing reads as held until the server answers.
  for (const a of [a1, a2, a3, a4]) assert.equal(a.classList.contains('wb-held'), false);

  // A failing response leaves every ask open and emits the warning toast.
  h.fetches[0].resolve({ ok: false, status: 500 });
  await settle();
  for (const a of [a1, a2, a3, a4]) assert.equal(a.classList.contains('wb-held'), false);
  assert.equal(h.toasts.length, 1);
  assert.equal(h.toasts[0].msg, 'Could not save holds. Your asks are still open.');
  assert.equal(h.toasts[0].opts.kind, 'warn');
  assert.equal(btn.disabled, false);

  // Unfiltered view: whole-board all_open without topics or disclosure; the response reconciles DOM holds.
  t2.removeAttribute('data-state-filtered');
  h.win.WsCards.syncHoldAll();
  assert.equal(btn.title, 'Hold 4 open asks for later');
  btn.click();
  dlg = h.body.querySelector('dialog.ws-confirm');
  assert.equal(dlg.querySelector('h2').textContent, 'Hold 4 open asks for later?');
  dlg.querySelector('.pbtn.go').click();
  await settle();
  assert.equal(h.fetches.length, 2);
  assert.deepEqual(JSON.parse(JSON.stringify(h.fetches[1].body)), { all_open: true, held: true, expect_count: 4, max_id: 4 });
  h.fetches[1].resolve({ ok: true, status: 200, json: () => Promise.resolve({ held: ['1', '2', '3', '4'], changed: ['1', '2', '3', '4'] }) });
  await settle(); await settle();
  for (const a of [a1, a2, a3, a4]) assert.equal(a.classList.contains('wb-held'), true);
  assert.equal(h.toasts.length, 1);
  assert.equal(btn.disabled, true);
});

test('holdAll holds only the confirmed scope: an ask arriving mid-modal answers 409 and re-prompts before anything is held', async () => {
  const h = makeHarness();
  const a1 = h.makeAsk(1);
  const a2 = h.makeAsk(2);
  const t1 = h.makeTopic('t1', [a1, a2]);
  h.board.appendChild(t1);
  h.mount();
  h.bootPill();
  const btn = h.board.querySelector('.board-hold-all');
  const settle = () => new Promise((r) => setImmediate(r));
  const openDialog = () => [...h.body.querySelectorAll('dialog.ws-confirm')].find((d) => d.open);

  btn.click();
  let dlg = openDialog();
  assert.equal(dlg.querySelector('h2').textContent, 'Hold 2 open asks for later?');
  // Ask 3 arrives while the confirm is open; the user confirmed 2.
  const a3 = h.makeAsk(3);
  t1.querySelector('.tbody').appendChild(a3);
  dlg.querySelector('.pbtn.go').click();
  await settle();
  assert.equal(h.fetches.length, 1);
  assert.deepEqual(JSON.parse(JSON.stringify(h.fetches[0].body)), { all_open: true, held: true, expect_count: 2, max_id: 2 });
  // The server refuses the stale bound and names the current scope.
  h.fetches[0].resolve({ ok: false, status: 409, json: () => Promise.resolve({ count: 3, max_id: 3 }) });
  await settle(); await settle();
  for (const a of [a1, a2, a3]) assert.equal(a.classList.contains('wb-held'), false);
  assert.equal(h.toasts.length, 0, 'a 409 re-prompts instead of toasting');
  dlg = openDialog();
  assert.ok(dlg, 're-prompt opened');
  assert.equal(dlg.querySelector('h2').textContent, 'Hold 3 open asks for later?');
  assert.equal(h.fetches.length, 1, 'nothing is sent until the user re-confirms');
  dlg.querySelector('.pbtn.go').click();
  await settle();
  assert.equal(h.fetches.length, 2);
  assert.deepEqual(JSON.parse(JSON.stringify(h.fetches[1].body)), { all_open: true, held: true, expect_count: 3, max_id: 3 });
  h.fetches[1].resolve({ ok: true, status: 200, json: () => Promise.resolve({ held: ['1', '2', '3'], changed: ['1', '2', '3'] }) });
  await settle(); await settle();
  for (const a of [a1, a2, a3]) assert.equal(a.classList.contains('wb-held'), true);

  // Declining the re-prompt sends nothing more.
  const a4 = h.makeAsk(4);
  t1.querySelector('.tbody').appendChild(a4);
  h.win.WsCards.syncHoldAll();
  btn.click();
  openDialog().querySelector('.pbtn.go').click();
  await settle();
  assert.deepEqual(JSON.parse(JSON.stringify(h.fetches[2].body)), { all_open: true, held: true, expect_count: 1, max_id: 4 });
  h.fetches[2].resolve({ ok: false, status: 409, json: () => Promise.resolve({ count: 2, max_id: 5 }) });
  await settle(); await settle();
  dlg = openDialog();
  assert.equal(dlg.querySelector('h2').textContent, 'Hold 2 open asks for later?');
  [...dlg.querySelectorAll('.pbtn')].find((b) => !b.classList.contains('go')).click();
  await settle(); await settle();
  assert.equal(h.fetches.length, 3);
  assert.equal(a4.classList.contains('wb-held'), false);
});

test('gallery document scroll capture ignores unrelated targets and preserves valid callers', () => {
  const h = makeHarness();
  const col = h.board.parentNode;
  const grid = col.parentNode;
  const convo = new h.El('div', { id: 'convo' });
  const convoDescendant = new h.El('div', { class: 'convo-child' });
  convo.appendChild(convoDescendant);
  grid.appendChild(convo);
  const gallery = new h.El('div', { class: 'gallery' });
  const reads = [];
  const writes = [];
  let mountOptions;
  h.win.WsCards = {
    mount(_board, options) { mountOptions = options; },
    refreshLaunch() {},
    gallery: () => gallery
  };
  h.win.wsLayoutScheduler = { cancelOwner() {} };
  const ctx = vm.createContext({
    window: h.win,
    document: h.doc,
    doc: h.doc,
    root: h.html,
    grid,
    mode: 'live',
    live: false,
    worktree: false,
    cardIdentity: 'cards',
    desktopShell: () => false,
    remountMockupFrame() {},
    forceResyncBoard() {},
    region: () => h.board,
    $: (id) => id === 'bcol' ? col : null,
    wsReadPhase(fn) { reads.push(fn); return fn; },
    wsWritePhase(fn) { writes.push(fn); return fn; },
    load() { return null; },
    save() {},
    filesSheet: null,
    toggleStageFill() {},
    wsT() { return ''; },
    wsTn() { return ''; },
    boardBoxes() { return []; },
    watchBoard() {},
    requestAnimationFrame: h.win.requestAnimationFrame,
    cancelAnimationFrame: h.win.cancelAnimationFrame,
    ResizeObserver: undefined,
    console
  });
  vm.runInContext(extractGalleryMount(), ctx);
  assert.equal(typeof mountOptions.layout, 'function');
  mountOptions.layout({ narrow: true, column: false });
  reads.shift()();
  writes.shift()();
  const scroll = h.html.captureListeners.scroll[0];
  const resize = h.html.listeners.resize.at(-1);
  assert.equal(typeof scroll, 'function', 'registered document capture scroll handler');
  assert.equal(typeof resize, 'function', 'registered resize caller');

  function flush(label) {
    assert.equal(reads.length, 1, label + ': one read scheduled');
    reads.shift()();
    assert.equal(writes.length, 1, label + ': one placement scheduled');
    writes.shift()();
    assert.equal(gallery.style.getPropertyValue('--gal-width'), '400px', label + ': placement applied');
  }
  function ignored(target, label) {
    h.resetReads(); reads.length = 0; writes.length = 0;
    scroll({ target });
    assert.equal(reads.length, 0, label + ': no read scheduled');
    assert.equal(writes.length, 0, label + ': no placement scheduled');
    assert.equal(h.reads(), 0, label + ': no layout read');
  }
  function accepted(target, label) {
    h.resetReads(); reads.length = 0; writes.length = 0;
    scroll({ target });
    flush(label);
    assert.equal(h.reads(), 1, label + ': one board layout read');
  }

  ignored(convo, '#convo sibling');
  ignored(convoDescendant, '#convo descendant');
  for (const [target, label] of [
    [h.doc, 'document'],
    [h.win, 'window'],
    [h.html, 'documentElement'],
    [h.body, 'body'],
    [col, 'board column'],
    [grid, 'column ancestor']
  ]) accepted(target, label);

  h.resetReads(); reads.length = 0; writes.length = 0;
  resize();
  flush('programmatic resize');
  assert.equal(h.reads(), 1, 'programmatic no-event call reads the board once');
});
