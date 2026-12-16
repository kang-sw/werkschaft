"use strict";
// Shared fake DOM and hero-card helpers for the harness switch suites
// (frontend-harness-switch.test.js, frontend-companion-choice.test.js).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const asset = name => fs.readFileSync(path.join(__dirname, '..', 'assets', name), 'utf8');
const leadPermSrc = asset('dashboard-lead-permissions.js');
const leadMenuSrc = asset('dashboard-lead-menu.js');
const leadsSrc = asset('dashboard-leads.js');
const switchSrc = asset('dashboard-harness-switch.js');
const popoverSrc = asset('dashboard-harness-popover.js');
const heroSrc = asset('dashboard-lead-hero.js');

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
  class Node {
    constructor(tag, cls = '', text = '') {
      this.tag = tag;
      this.tagName = String(tag || '').toUpperCase();
      this.cls = cls || '';
      this.children = [];
      this.childNodes = this.children;
      this.attrs = {};
      this.listeners = {};
      this.style = {};
      this.hidden = false;
      this.disabled = false;
      this.open = false;
      this._value = '';
      this.parentNode = null;
      this._text = text == null ? '' : String(text);
      const classes = new Set(this.cls.split(/\s+/).filter(Boolean));
      const self = this;
      this.classList = {
        toggle(k, on) {
          if (on === undefined ? !classes.has(k) : !!on) classes.add(k);
          else classes.delete(k);
          self.cls = [...classes].join(' ');
        },
        add(k) { this.toggle(k, true); },
        remove(k) { this.toggle(k, false); },
        contains(k) { return classes.has(k); }
      };
    }
    appendChild(c) {
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      this.children.push(c);
      recordMutation(this);
      return c;
    }
    insertBefore(c, ref) {
      if (c.parentNode) c.parentNode.removeChild(c);
      const i = ref ? this.children.indexOf(ref) : -1;
      c.parentNode = this;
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
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
    get firstChild() { return this.children[0] || null; }
    get lastChild() { return this.children[this.children.length - 1] || null; }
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
    get value() { return this._value; }
    set value(v) { this._value = v == null ? '' : String(v); }
    setAttribute(k, v) { this.attrs[k] = String(v); if (k === 'class') this.cls = String(v); }
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
    removeAttribute(k) { delete this.attrs[k]; }
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
    addEventListener(k, fn) { (this.listeners[k] = this.listeners[k] || []).push(fn); }
    fire(k, ev = {}) { (this.listeners[k] || []).forEach(fn => fn(Object.assign({ target: this, preventDefault() {}, stopPropagation() {} }, ev))); }
    click() { if (!this.disabled) this.fire('click'); }
    focus() { focused = this; }
    all(pred) { return [...(pred(this) ? [this] : []), ...this.children.flatMap(c => c.all(pred))]; }
    find(pred) { return this.all(pred)[0] || null; }
    querySelector(sel) {
      const mAttr = /^\[([^=\]]+)(?:="([^"]*)")?\]$/.exec(sel);
      if (mAttr) return this.find(n => mAttr[2] !== undefined ? n.getAttribute(mAttr[1]) === mAttr[2] : n.hasAttribute(mAttr[1]));
      const cls = sel.split('.').filter(Boolean);
      return this.find(n => cls.every(c => n.cls.split(/\s+/).includes(c)));
    }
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
    doc: {
      body,
      addEventListener() {},
      createTextNode(t) { return new Node('#text', '', t); }
    },
    document: { body, addEventListener() {}, dispatchEvent() {} },
    window: { fetch() {}, addEventListener() {}, WsToast: { show(msg, o) { toasts.push({ msg, kind: o && o.kind }); } } },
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
  const sessAndGone =
    extractSlice(leadPermSrc, '  var LEAD_MODES =', '  // lead is the viewed hosted session') +
    extractSlice(leadPermSrc, '  function leadErr(', '  // Shared by the child header') +
    leadPermSrc.slice(leadPermSrc.indexOf('  function leadChoices(')) +
    heroSrc + popoverSrc +
    leadMenuSrc.slice(leadMenuSrc.indexOf('  var leadActions = new Set();')) +
    extractSlice(leadsSrc, '  // leadGone reports', '  // leadFetch reads the viewed session') +
    extractSlice(leadsSrc, '  var quotaState = { busy: false, sig: "" };', '  // leadKey is the conversation') +
    (opts.composer ? extractSlice(leadsSrc, '  // The footer trigger stays outside swapped regions.', '  if (composerTrigger) composerTrigger.addEventListener') : '');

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
  return {
    hero,
    sec: hero.querySelector('[data-harness-switch="1"]'),
    bar: hero.querySelector('.lmenu-hs-bar'),
    trig: hero.querySelector('[data-hs-model="1"]'),
    pop: hero.querySelector('.lmenu-model-pop'),
    list: hero.querySelector('.lmenu-model-list'),
    search: hero.querySelector('.lmenu-model-search'),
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
