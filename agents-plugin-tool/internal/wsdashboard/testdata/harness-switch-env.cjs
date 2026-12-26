"use strict";
// Shared fake DOM and hero-card helpers for the harness switch suites
// (frontend-harness-switch.test.js, frontend-companion-choice.test.js).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const asset = name => fs.readFileSync(path.join(__dirname, '..', 'assets', name), 'utf8');
const leadPermSrc = readAssetSource('wsdashboard', 'dashboard-lead-permissions.js');
const leadMenuSrc = asset('dashboard-lead-menu.js');
const leadsSrc = readAssetSource('wsdashboard', 'dashboard-leads.js');
const switchSrc = asset('dashboard-harness-switch.js');
const popoverSrc = asset('dashboard-harness-popover.js');
const heroSrc = asset('dashboard-lead-hero.js');
const { installModelPicker } = require('./model-picker-fixture.cjs');

function extractSlice(src, startMarker, endMarker) {
  const s = src.indexOf(startMarker);
  assert.ok(s >= 0, 'start marker found: ' + startMarker);
  const e = endMarker ? src.indexOf(endMarker, s) : src.length;
  assert.ok(e > s, 'end marker found: ' + endMarker);
  return src.slice(s, e);
}

function makeEnv(opts = {}) {
  let domMutations = 0;
  let mutatedNodes = [];
  function recordMutation(node) {
    domMutations++;
    mutatedNodes.push(node);
  }
  function isDescendant(node, ancestor) {
    for (let cur = node; cur; cur = cur.parentNode) {
      if (cur === ancestor) return true;
    }
    return false;
  }
  let currentDoc = null;
  function camel(s) { return String(s).replace(/[A-Z]/g, m => '-' + m.toLowerCase()); }
  function matchSimple(node, sel) {
    if (!node || !node.tagName || node.tagName === '#TEXT') return false;
    let rest = String(sel || '').trim();
    if (!rest) return false;
    let negs = [];
    rest = rest.replace(/:not\(([^)]*)\)/g, (_, inner) => { negs.push(inner); return ''; });
    if (negs.some(n => matchSelector(node, n))) return false;
    if (/:disabled/.test(rest)) {
      if (!node.disabled) return false;
      rest = rest.replace(/:disabled/g, '');
    }
    const attrs = [];
    rest = rest.replace(/\[([^\]]+)\]/g, (_, inner) => { attrs.push(inner); return ''; });
    const idm = rest.match(/#([\w-]+)/);
    if (idm) { if (node.attrs.id !== idm[1]) return false; rest = rest.replace(idm[0], ''); }
    const classes = [...rest.matchAll(/\.([\w-]+)/g)].map(m => m[1]);
    if (classes.some(c => !node.classList.contains(c))) return false;
    rest = rest.replace(/\.[\w-]+/g, '').trim();
    if (rest && rest !== '*' && node.tagName !== rest.toUpperCase()) return false;
    for (const attr of attrs) {
      const m = attr.match(/^([^\s=~]+)\s*(?:=\s*(?:"([^"]*)"|'([^']*)'|([^\]]*)))?$/);
      if (!m) return false;
      const name = m[1];
      const expected = m[2] !== undefined ? m[2] : m[3] !== undefined ? m[3] : m[4];
      const got = node.getAttribute(name);
      if (expected !== undefined ? got !== expected : got === null) return false;
    }
    return true;
  }
  function matchSelector(node, sel) {
    return String(sel).split(',').some(part => {
      const tokens = part.trim().split(/\s+/).filter(Boolean);
      if (!tokens.length || !matchSimple(node, tokens[tokens.length - 1])) return false;
      let cur = node.parentNode;
      for (let i = tokens.length - 2; i >= 0; i--) {
        while (cur && !matchSimple(cur, tokens[i])) cur = cur.parentNode;
        if (!cur) return false;
        cur = cur.parentNode;
      }
      return true;
    });
  }
  class Node {
    constructor(tag, cls = '', text = '') {
      this.tag = tag;
      this.tagName = String(tag || '').toUpperCase();
      this.cls = cls || '';
      this.children = [];
      this.childNodes = this.children;
      this.attrs = {};
      this.listeners = {};
      this.style = { setProperty(k, v) { this[k] = String(v); }, removeProperty(k) { delete this[k]; }, getPropertyValue(k) { return this[k] || ''; } };
      this.hidden = false;
      this.disabled = false;
      this.open = false;
      this._value = '';
      this.parentNode = null;
      this.ownerDocument = currentDoc;
      this._text = text == null ? '' : String(text);
      this._disconnected = false;
      this.scrollTop = 0;
      this.clientHeight = 20;
      this.scrollHeight = 20;
      this.offsetWidth = 100;
      this.offsetHeight = 24;
      const classes = new Set(this.cls.split(/\s+/).filter(Boolean));
      const self = this;
      this._setClasses = function (v) {
        classes.clear();
        String(v == null ? '' : v).split(/\s+/).filter(Boolean).forEach(k => classes.add(k));
        self.cls = [...classes].join(' ');
      };
      Object.defineProperty(this, 'className', {
        get() { return self.cls; },
        set(v) { self._setClasses(v); }
      });
      this._dataset = {};
      this.dataset = new Proxy(this._dataset, {
        get(t, p) { return t[p]; },
        set(t, p, v) { t[p] = String(v); self.attrs['data-' + camel(p)] = String(v); return true; },
        deleteProperty(t, p) { delete t[p]; delete self.attrs['data-' + camel(p)]; return true; }
      });
      this.classList = {
        toggle(k, on) {
          const has = classes.has(k);
          if (on === undefined ? !has : !!on) classes.add(k);
          else classes.delete(k);
          self.cls = [...classes].join(' ');
          return classes.has(k);
        },
        add(...ks) { ks.forEach(k => { if (k) classes.add(k); }); self.cls = [...classes].join(' '); },
        remove(...ks) { ks.forEach(k => classes.delete(k)); self.cls = [...classes].join(' '); },
        contains(k) { return classes.has(k); }
      };
    }
    appendChild(c) {
      if (typeof c === 'string') c = new Node('#text', '', c);
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      c._disconnected = false;
      if (!c.ownerDocument) c.ownerDocument = this.ownerDocument;
      this.children.push(c);
      recordMutation(this);
      return c;
    }
    append(...items) { items.forEach(item => this.appendChild(item)); }
    replaceChildren(...items) { this.textContent = ''; this.append(...items); }
    insertBefore(c, ref) {
      if (typeof c === 'string') c = new Node('#text', '', c);
      if (c.parentNode) c.parentNode.removeChild(c);
      const i = ref ? this.children.indexOf(ref) : -1;
      c.parentNode = this;
      c._disconnected = false;
      if (!c.ownerDocument) c.ownerDocument = this.ownerDocument;
      if (i < 0) this.children.push(c);
      else this.children.splice(i, 0, c);
      recordMutation(this);
      return c;
    }
    removeChild(c) {
      const i = this.children.indexOf(c);
      if (i >= 0) {
        this.children.splice(i, 1);
        c.parentNode = null;
        recordMutation(this);
      }
      return c;
    }
    remove() { this._disconnected = true; if (this.parentNode) this.parentNode.removeChild(this); }
    get firstChild() { return this.children[0] || null; }
    get lastChild() { return this.children[this.children.length - 1] || null; }
    get nextSibling() { if (!this.parentNode) return null; const a = this.parentNode.children; return a[a.indexOf(this) + 1] || null; }
    get previousSibling() { if (!this.parentNode) return null; const a = this.parentNode.children; return a[a.indexOf(this) - 1] || null; }
    get parentElement() { return this.parentNode && this.parentNode.tagName !== '#TEXT' ? this.parentNode : null; }
    get isConnected() { return !this._disconnected; }
    replaceChild(c, old) { this.insertBefore(c, old); this.removeChild(old); return old; }
    get textContent() {
      return this._text + this.children.map(c => c.textContent).join('');
    }
    set textContent(v) {
      if (this.children.length) recordMutation(this);
      this.children.forEach(c => { c.parentNode = null; });
      this.children.length = 0;
      this._text = v == null ? '' : String(v);
      recordMutation(this);
    }
    get title() { return this.getAttribute('title') || ''; }
    set title(v) { this.setAttribute('title', v); }
    get value() { return this._value; }
    set value(v) { this._value = v == null ? '' : String(v); }
    setAttribute(k, v) {
      v = String(v);
      this.attrs[k] = v;
      if (k === 'class') this._setClasses(v);
      if (k.startsWith('data-')) {
        const camelKey = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        this._dataset[camelKey] = v;
      }
    }
    getAttribute(k) {
      if (k === 'class') return this.cls || null;
      return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null;
    }
    removeAttribute(k) { delete this.attrs[k]; if (k.startsWith('data-')) delete this._dataset[k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase())]; }
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
    addEventListener(k, fn, options) {
      const capture = typeof options === 'boolean' ? options : !!(options && options.capture);
      const signal = options && typeof options === 'object' ? options.signal : null;
      if (signal && signal.aborted) return;
      const entry = { fn, capture };
      (this.listeners[k] = this.listeners[k] || []).push(entry);
      if (signal) signal.addEventListener('abort', () => this.removeEventListener(k, fn, capture));
    }
    removeEventListener(k, fn, options) {
      const capture = typeof options === 'boolean' ? options : !!(options && options.capture);
      if (!this.listeners[k]) return;
      this.listeners[k] = this.listeners[k].filter(e => !(e.fn === fn && e.capture === capture));
    }
    fire(k, ev = {}) {
      const event = Object.assign({
        type: k, target: this, currentTarget: this, bubbles: false, defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() { this._stopped = true; },
        stopImmediatePropagation() { this._stopped = true; this._immediateStopped = true; }
      }, ev);
      for (const entry of (this.listeners[k] || []).slice()) {
        const fn = typeof entry === 'function' ? entry : entry.fn;
        fn.call(this, event);
        if (event._immediateStopped) break;
      }
      if (event.bubbles && !event._stopped) {
        let cur = this.parentNode;
        while (cur) {
          event.currentTarget = cur;
          for (const entry of (cur.listeners[k] || []).slice()) {
            const fn = typeof entry === 'function' ? entry : entry.fn;
            if (typeof entry !== 'function' && entry.capture) continue;
            fn.call(cur, event);
            if (event._immediateStopped) break;
          }
          if (event._stopped) break;
          cur = cur.parentNode;
        }
        if (!event._stopped && currentDoc && !currentDoc._eventStopped) {
          // document-level capture/bubble listeners are dispatched by doc.fire
        }
      }
      return !event.defaultPrevented;
    }
    dispatchEvent(ev) { return this.fire(ev.type, ev); }
    click() { if (!this.disabled) this.fire('click', { bubbles: true }); }
    focus() { focused = this; if (currentDoc) currentDoc.activeElement = this; this.fire('focus'); }
    blur() { this.fire('blur'); }
    all(pred) { return [...(pred(this) ? [this] : []), ...this.children.flatMap(c => c.all(pred))]; }
    find(pred) { return this.all(pred)[0] || null; }
    matches(sel) { return matchSimple(this, sel); }
    closest(sel) {
      let cur = this;
      while (cur && cur.tagName && cur.tagName !== '#TEXT') {
        if (matchSelector(cur, sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
    contains(other) {
      let cur = other;
      while (cur) { if (cur === this) return true; cur = cur.parentNode; }
      return false;
    }
    getBoundingClientRect() { return { left: 20, top: 20, right: 120, bottom: 44, width: 100, height: 24 }; }
    getClientRects() { return [this.getBoundingClientRect()]; }
    scrollIntoView() {}
    querySelectorAll(sel) {
      const out = [];
      const visit = node => {
        for (const ch of node.children) {
          if (ch.tagName && ch.tagName !== '#TEXT' && matchSelector(ch, sel)) out.push(ch);
          if (ch.children) visit(ch);
        }
      };
      visit(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  }

  let focused = null;
  let seq = 0;
  const posts = [];
  const toasts = [];
  const fetches = [];
  const popOpens = [];
  const qcbox = new Node('div', 'qcbox');
  qcbox.hidden = true;
  const head = new Node('div', 'head');
  const quotaAnchor = new Node('button', 'qcswitch');
  const body = new Node('body');
  // opts.composer adds the footer trigger and its adapter (dashboard-leads.js);
  // opts.compact marks a compact frame.
  const composerTrigger = new Node('button', 'composer-harness');
  composerTrigger.appendChild(new Node('span', 'hud-emblem'));
  composerTrigger.appendChild(new Node('span', 'harness-value'));
  const channels = [];
  const docListeners = {};
  const doc = {
    body,
    hidden: false,
    activeElement: body,
    addEventListener(type, fn, options) {
      const capture = typeof options === 'boolean' ? options : !!(options && options.capture);
      const signal = options && typeof options === 'object' ? options.signal : null;
      if (signal && signal.aborted) return;
      const entry = { fn, capture };
      (docListeners[type] = docListeners[type] || []).push(entry);
      if (signal) signal.addEventListener('abort', () => this.removeEventListener(type, fn, capture));
    },
    removeEventListener(type, fn, options) {
      const capture = typeof options === 'boolean' ? options : !!(options && options.capture);
      if (!docListeners[type]) return;
      docListeners[type] = docListeners[type].filter(e => !(e.fn === fn && e.capture === capture));
    },
    dispatchEvent(ev) {
      const event = Object.assign({ target: doc, currentTarget: doc, preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this._stopped = true; } }, ev);
      for (const entry of (docListeners[event.type] || []).slice()) {
        entry.fn.call(doc, event);
        if (event._stopped) break;
      }
      return !event.defaultPrevented;
    },
    querySelector(sel) { return doc.body.querySelector(sel); },
    querySelectorAll(sel) { return doc.body.querySelectorAll(sel); },
    createElement(tag) { return new Node(tag); },
    createElementNS(_ns, tag) { return new Node(tag); },
    createTextNode(text) { return new Node('#text', '', text); }
  };
  currentDoc = doc;
  body.ownerDocument = doc;
  doc.documentElement = new Node('html');
  if (opts.local !== false) doc.documentElement.setAttribute('data-sysopen', '1');
  doc.documentElement.clientWidth = 1280;
  doc.documentElement.clientHeight = 800;
  doc.documentElement.append(doc.body);
  const win = {
    document: doc,
    fetch() {},
    addEventListener() {},
    removeEventListener() {},
    WsToast: { show(msg, o) { toasts.push({ msg, kind: o && o.kind }); } },
    Node,
    Element: Node,
    HTMLInputElement: class HTMLInputElement { static [Symbol.hasInstance](obj) { return !!obj && obj.tagName === 'INPUT'; } },
    innerWidth: 1280,
    innerHeight: 800
  };
  win.document = doc;
  win.window = win;
  doc.defaultView = win;

  const ctx = {
    mode: 'session',
    // The composer trigger reads data-child: a composer page is a top-level session.
    root: { hasAttribute: a => !(opts.composer && a === 'data-child') },
    rid: opts.rid || 'lead-1',
    hostedPage: true,
    handedPage: false,
    supChoices: opts.supChoices ?? null,
    supHarness(k) {
      return ctx.supChoices && Array.isArray(ctx.supChoices.harnesses)
        ? ctx.supChoices.harnesses.find(h => h.harness === k) || null
        : null;
    },
    lead: { st: opts.state || null, busy: false, again: false, gone: false, key: '', cards: {}, answered: {}, need: null },
    rp: { P: null, kind: '', ws: '', btn: null },
    doc,
    document: doc,
    window: win,
    compact: !!opts.compact,
    BroadcastChannel: class { constructor(name) { this.name = name; this.sent = []; this.closed = false; channels.push(this); } postMessage(m) { this.sent.push(m); } close() { this.closed = true; } },
    Set, Array, Object, Number, String, Boolean, JSON, Date, encodeURIComponent,
    $: id => (id === 'qcbox' ? qcbox : id === 'composer-harness' && opts.composer ? composerTrigger : null),
    region: name => (name === 'head' ? head : null),
    mk: (tag, cls, text) => new Node(tag, cls, text),
    rpPop: title => { const el = new Node('div', 'rpop'); el.setAttribute('aria-label', title); el.hidden = true; return el; },
    rpBtn: (cls, text) => new Node('button', cls, text),
    rpId: () => 'hs-' + (++seq),
    gIcon: name => { const s = new Node('svg', 'i'); s.setAttribute('data-icon', name); return s; },
    luIcon: name => new Node('svg', 'i'),
    wsT: (k, ...args) => args.length ? k + '(' + args.join(',') + ')' : k,
    wsTn: (k, n) => k + '#' + n,
    pinned: () => false,
    pinConvo() {},
    fmtTimes() {},
    toast: msg => toasts.push({ msg, kind: 'toast' }),
    archErr: (a, st, s) => s || 'HTTP ' + st,
    tkFetch: (route, _opt, done) => fetches.push({ route, done }),
    railPost: (route, bodyObj, done) => posts.push({ route, body: JSON.parse(JSON.stringify(bodyObj)), done }),
    railPopBtn: () => quotaAnchor,
    railPopClose() { ctx.rp.P = null; ctx.rp.kind = ''; },
    railPopPlace() {},
    railMarks() {},
    rpLive: (p, gen) => ctx.rp.P === p && p.gen === gen,
    subagentClosing: {},
    railArchiveTarget: (id, st) => { const child = !!(st && st.is_child); return { dm: { rid: id, section: st && st.hidden ? 'arch' : 'active', hosted: !!(st && st.lead), child }, name: (st && (st.label || st.id)) || id, child, reason: child ? 'js.rail.archive.child' : '', busy: false }; },
    stopNeedsHold: new Set(),
    leadDrawCalls: 0,
    leadFetchCalls: 0,
    leadEpoch: 0,
    leadDraw() {
      ctx.leadDrawCalls++;
      if (ctx.rp.P && ctx.rp.kind === 'sess') ctx.rp.P.draw();
      ctx.quotaDraw(ctx.lead.st);
      if (opts.composer) ctx.composerSync(ctx.lead.st);
    },
    leadFetch() { ctx.leadFetchCalls++; },
    railPopOpen(kind, anchor) {
      popOpens.push({ kind, anchor });
      if (kind === 'sess') {
        const sess = ctx._sess || (ctx._sess = ctx.rpSessMake(false));
        ctx.rp = { P: sess, kind: 'sess', ws: ctx.rid, btn: anchor };
        sess.open(ctx.rid);
        sess.el.hidden = false;
      }
    }
  };

  vm.createContext(ctx);
  win.AbortController = ctx.AbortController || globalThis.AbortController;
  win.Event = ctx.Event || class Event { constructor(type, init = {}) { this.type = type; Object.assign(this, init); } preventDefault() { this.defaultPrevented = true; } stopPropagation() { this._stopped = true; } };
  ctx.window = win;
  ctx.document = doc;
  installModelPicker(ctx);
  const sessAndGone =
    extractSlice(leadPermSrc, '  var LEAD_MODES =', '  // lead is the viewed hosted session') +
    extractSlice(leadPermSrc, '  function leadErr(', '  // Preserve the overview') +
    leadPermSrc.slice(leadPermSrc.indexOf('  function wsChoiceFresh(')) +
    heroSrc + popoverSrc +
    leadMenuSrc.slice(leadMenuSrc.indexOf('  var leadActions = new Set();')) +
    extractSlice(leadsSrc, '  // leadGone reports', '  // leadFetch reads the viewed session') +
    extractSlice(leadsSrc, '  var quotaState = { busy: false, sig: "" };', '  // leadKey is the conversation') +
    (opts.composer ? extractSlice(leadsSrc, '  // The footer trigger stays outside swapped regions.', '  if (typeof onSessionReset === "function") onSessionReset(function () {') : '');

  const capWin = { document: doc, addEventListener() {} };
  vm.runInContext(asset('dashboard-frontend-capture.js'), vm.createContext({ window: capWin, document: { documentElement: doc.documentElement, addEventListener() {} } }));
  win.wsIsLocalViewer = capWin.wsIsLocalViewer;
  vm.runInContext(sessAndGone + '\n' + switchSrc, ctx);
  // The popover places itself with layout reads the fake DOM lacks.
  if (opts.composer) ctx.lmenuFloat = () => {};

  return {
    ctx,
    qcbox,
    quotaAnchor,
    composerTrigger,
    channels,
    posts,
    toasts,
    fetches,
    popOpens,
    getFocused: () => focused,
    getMutations: () => domMutations,
    mutationsUnder: ancestor => mutatedNodes.filter(n => isDescendant(n, ancestor)).length,
    resetMutations: () => { domMutations = 0; mutatedNodes = []; }
  };
}

const SAMPLE_CHOICES = {
  harnesses: [
    {
      harness: 'alpha',
      lead: true,
      available: true,
      harness_switch: true,
      models: [{ id: 'alpha-1', display_name: 'Alpha 1' }],
      efforts: ['low', 'high']
    },
    {
      harness: 'beta',
      lead: true,
      available: true,
      harness_switch: true,
      models: [
        { id: 'beta-pro', display_name: 'Beta Pro', provider: 'vendor-b' },
        { id: 'beta-fast', display_name: 'Beta Fast' }
      ],
      efforts: ['medium', 'high']
    },
    {
      harness: 'gamma-durable',
      lead: true,
      available: true,
      harness_switch: false,
      models: [{ id: 'gamma-1' }],
      efforts: ['medium']
    },
    {
      harness: 'delta-offline',
      lead: true,
      available: false,
      harness_switch: true,
      models: [{ id: 'delta-1' }],
      efforts: ['low']
    },
    {
      harness: 'epsilon-noswitch',
      lead: true,
      available: true,
      models: [{ id: 'eps-1' }],
      efforts: []
    }
  ]
};

const WERK_CHOICES = {
  harnesses: SAMPLE_CHOICES.harnesses.concat([{
    harness: 'werk',
    lead: true,
    available: true,
    harness_switch: true,
    models: [
      { id: 'gpt-5', display_name: 'GPT-5' },
      { id: 'gpt-5-mini', display_name: 'GPT-5 Mini' }
    ],
    efforts: ['off', 'minimal', 'low', 'medium', 'high', 'xhigh'],
    model_providers: ['openrouter']
  }])
};

// The hero card (dashboard-lead-hero.js) of a session menu: its pill bar
// ([data-harness-switch] > [data-hs-target]), model picker trigger
// ([data-hs-model]) and list ([data-model-id]), and effort stops
// ([data-effort-stop]).
function heroParts(P) {
  const hero = P.el.querySelector('.lmenu-hero');
  assert.ok(hero, 'hero card rendered');
  const doc = P.el.ownerDocument || (P.el.parentNode && P.el.parentNode.ownerDocument);
  const popup = () => {
    const body = doc && doc.body;
    const roots = body ? [hero, ...body.children].filter(Boolean) : [hero];
    for (const root of roots) {
      if (root.matches && root.matches('.ws-model-pop')) return root;
      const found = root.querySelector ? root.querySelector('.ws-model-pop') : null;
      if (found) return found;
    }
    return null;
  };
  return {
    hero,
    sec: hero.querySelector('[data-harness-switch="1"]'),
    bar: hero.querySelector('.lmenu-hs-bar'),
    trig: hero.querySelector('[data-hs-model="1"]'),
    get pop() { return popup() || { hidden: true }; },
    get list() { const p = popup(); return p ? p.querySelector('.ws-model-list') : null; },
    get search() { const p = popup(); return p ? p.querySelector('.ws-model-search') : null; },
    stops: hero.querySelector('[data-hs-effort="1"]'),
    submit: hero.querySelector('[data-hs-submit="1"]'),
    err: hero.querySelector('[data-hs-error="1"]'),
    foot: hero.querySelector('.lmenu-hs-foot'),
    flow: hero.querySelector('.lmenu-hs-flow'),
    cue: hero.querySelector('.lmenu-hero-cue'),
    chip: hero.querySelector('.lmenu-hs-cur'),
    title: hero.querySelector('.lmenu-card-title')
  };
}
const pillKeys = h => h.bar.children.map(b => b.getAttribute('data-hs-target'));
const checkedPill = h => (h.bar.children.find(b => b.getAttribute('aria-checked') === 'true') || {}).getAttribute?.('data-hs-target') ?? null;
function pickTarget(h, k) {
  const pill = h.bar.querySelector(`[data-hs-target="${k}"]`);
  assert.ok(pill, 'pill for ' + k);
  pill.click();
}
function pickModel(h, id) {
  if (h.pop.hidden) h.trig.click();
  assert.equal(h.pop.hidden, false, 'model list opens');
  const li = h.list.querySelector(`[data-model-id="${id}"]`);
  assert.ok(li, 'model option ' + id);
  li.click();
  assert.equal(h.pop.hidden, true, 'a pick closes the model list');
}
function pickEffort(h, lv) {
  const b = h.stops.querySelector(`[data-effort-stop="${lv}"]`);
  assert.ok(b, 'effort stop ' + lv);
  b.click();
}


module.exports = {
  extractSlice, makeEnv, SAMPLE_CHOICES, WERK_CHOICES,
  heroParts, pillKeys, checkedPill, pickTarget, pickModel, pickEffort
};
