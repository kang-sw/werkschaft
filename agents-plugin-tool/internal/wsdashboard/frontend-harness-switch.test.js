const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const leadPermSrc = fs.readFileSync(__dirname + '/assets/dashboard-lead-permissions.js', 'utf8');
const leadMenuSrc = fs.readFileSync(__dirname + '/assets/dashboard-lead-menu.js', 'utf8');
const leadsSrc = fs.readFileSync(__dirname + '/assets/dashboard-leads.js', 'utf8');
const switchSrc = fs.readFileSync(__dirname + '/assets/dashboard-harness-switch.js', 'utf8');
const popoverSrc = fs.readFileSync(__dirname + '/assets/dashboard-harness-popover.js', 'utf8');
const heroSrc = fs.readFileSync(__dirname + '/assets/dashboard-lead-hero.js', 'utf8');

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

  const ctx = {
    mode: 'session',
    root: { hasAttribute: () => true },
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
      createTextNode(t) { return new Node('#text', '', t); }
    },
    document: { addEventListener() {}, dispatchEvent() {} },
    window: { fetch() {}, WsToast: { show(msg, o) { toasts.push({ msg, kind: o && o.kind }); } } },
    Set, Array, Object, Number, String, Boolean, JSON, Date, encodeURIComponent,
    $: id => (id === 'qcbox' ? qcbox : null),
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
    leadDraw() { ctx.leadDrawCalls++; if (ctx.rp.P && ctx.rp.kind === 'sess') ctx.rp.P.draw(); ctx.quotaDraw(ctx.lead.st); },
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
    extractSlice(leadsSrc, '  var quotaState = { busy: false, sig: "" };', '  // leadKey is the conversation');

  vm.runInContext(sessAndGone + '\n' + switchSrc, ctx);

  return {
    ctx,
    qcbox,
    quotaAnchor,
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

test('dashboard-harness-switch.js and the hero card contain zero hardcoded harness names', () => {
  for (const name of ['claude', 'codex', 'agy', 'werk', 'gemini', 'pi']) {
    const re = new RegExp(`['"\`]${name}['"\`]`, 'i');
    assert.equal(re.test(switchSrc), false, `must not hardcode harness name ${name}`);
    assert.equal(re.test(popoverSrc), false, "shared host must not hardcode harness name " + name);
    assert.equal(re.test(heroSrc), false, `hero must not hardcode harness name ${name}`);
  }
});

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

test('lmenuFuzzy matches in-order subsequences and lmenuFilter ranks label matches first', () => {
  const { ctx } = makeEnv({ supChoices: SAMPLE_CHOICES });
  assert.deepEqual(Array.from(ctx.lmenuFuzzy('claude-opus-4', 'cop').indices), [0, 7, 8]);
  assert.equal(ctx.lmenuFuzzy('claude-opus-4', 'x'), null);
  assert.equal(ctx.lmenuFuzzy('abc', 'cba'), null, 'order matters');
  assert.equal(ctx.lmenuFuzzy('abc', '  ').indices.length, 0, 'blank query matches everything');
  assert.ok(ctx.lmenuFuzzy('gpt-5', 'g5').score > ctx.lmenuFuzzy('xgxxxx5', 'g5').score, 'word starts score higher');
  const items = [
    { id: 'a', label: 'gpt-5-mini' },
    { id: 'b', label: 'gpt-5' },
    { id: 'c', label: 'other', sub: 'gpt 5 alias' },
    { id: 'd', label: 'unrelated' }
  ];
  const out = ctx.lmenuFilter(items, 'gpt5');
  assert.deepEqual(Array.from(out, e => e.item.id), ['b', 'a', 'c'],'shorter label first, sub-only match last, misses dropped');
  assert.equal(out[2].indices.length, 0, 'sub-only match carries no label highlights');
  assert.deepEqual(Array.from(ctx.lmenuFilter(items, ''), e => e.item.id),['a', 'b', 'c', 'd'], 'empty query keeps order');
});

test('hero on the current harness applies model/effort picks at once and offers no CTA', () => {
  const st = { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', model: 'alpha-1', effort: 'low', status: 'idle' };
  const env = makeEnv({ state: st, supChoices: SAMPLE_CHOICES });
  env.ctx.railPopOpen('sess', env.quotaAnchor);
  const h = heroParts(env.ctx.rp.P);
  assert.equal(h.hero.classList.contains('has-target'), false);
  assert.equal(h.title.textContent.startsWith('js.lmenu.hero.model'), true, 'model · effort title');
  assert.equal(h.chip.textContent, 'alpha');
  assert.equal(h.cue.hidden, false, 'immediate-apply cue shown');
  assert.equal(h.foot.hidden, true, 'no switch CTA on the current harness');
  assert.deepEqual(pillKeys(h), ['alpha', 'beta']);
  assert.equal(h.bar.children[0].classList.contains('is-current'), true, 'current harness pill tinted');
  assert.equal(checkedPill(h), 'alpha');
  assert.deepEqual(h.stops.children.map(b => b.getAttribute('data-effort-stop')), ['', 'low', 'high']);
  assert.equal(h.stops.querySelector('[data-effort-stop="low"]').classList.contains('is-active'), true);

  pickEffort(h, 'high');
  assert.equal(env.posts.length, 1);
  assert.equal(env.posts[0].route, '/agents/lead-1/settings');
  assert.deepEqual(env.posts[0].body, { effort: 'high' });
});

test('hero picker filters fuzzily with highlights and handles Enter, Escape, and P.back', () => {
  const st = { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', status: 'idle' };
  const env = makeEnv({ state: st, supChoices: SAMPLE_CHOICES });
  env.ctx.railPopOpen('sess', env.quotaAnchor);
  const sess = env.ctx.rp.P;
  const h = heroParts(sess);
  pickTarget(h, 'beta');

  h.trig.click();
  assert.equal(h.pop.hidden, false);
  assert.equal(h.trig.getAttribute('aria-expanded'), 'true');
  assert.deepEqual(h.list.children.map(li => li.getAttribute('data-model-id')), ['', 'beta-pro', 'beta-fast']);
  assert.ok(h.list.children[0].querySelector('.lmenu-model-chk'), 'the picked (default) option carries the check');
  h.search.value = 'fast';
  h.search.fire('input');
  assert.deepEqual(h.list.children.map(li => li.getAttribute('data-model-id')), ['beta-fast']);
  const hit = h.list.children[0].find(n => n.tag === 'mark');
  assert.ok(hit && hit.cls === 'lmenu-hit', 'matched characters are marked');
  assert.equal(hit.textContent, 'fast');
  h.search.fire('keydown', { key: 'Enter' });
  assert.equal(h.pop.hidden, true, 'Enter picks and closes');
  assert.equal(env.getFocused(), h.trig, 'focus returns to the trigger');
  assert.equal(h.flow.title, 'alpha → beta · beta-fast');

  h.search.value = 'zzz';
  h.trig.click();
  assert.equal(h.search.value, '', 'reopening clears the query');
  h.search.value = 'zzz';
  h.search.fire('input');
  assert.ok(h.list.querySelector('.lmenu-model-empty'), 'no-match row');
  h.search.fire('keydown', { key: 'Escape' });
  assert.equal(h.pop.hidden, true, 'Escape closes the list');

  h.trig.click();
  assert.equal(sess.back(), true, 'P.back closes the open model list first');
  assert.equal(h.pop.hidden, true);
  assert.equal(sess.back(), false, 'nothing left to close: Escape closes the menu');
  assert.equal(env.posts.length, 0, 'target picks never post');
});

test('hero CTA row summarizes Cur → Target · model · effort and switches title', () => {
  const st = { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', status: 'idle' };
  const env = makeEnv({ state: st, supChoices: SAMPLE_CHOICES });
  env.ctx.railPopOpen('sess', env.quotaAnchor);
  const h = heroParts(env.ctx.rp.P);
  pickTarget(h, 'beta');
  assert.equal(h.hero.classList.contains('has-target'), true);
  assert.equal(h.title.textContent.startsWith('js.hswitch.title'), true, 'switch title');
  assert.equal(h.chip.textContent, 'alpha → beta');
  assert.equal(h.chip.classList.contains('is-switch'), true);
  assert.equal(h.cue.hidden, true);
  assert.equal(h.foot.hidden, false);
  assert.equal(h.flow.title, 'alpha → beta · js.sup.default');
  assert.equal(h.submit.textContent, 'js.hswitch.go');
  pickModel(h, 'beta-pro');
  pickEffort(h, 'high');
  assert.equal(h.flow.title, 'alpha → beta · beta-pro · high');
  assert.equal(h.trig.querySelector('.lmenu-model-name').textContent, 'beta-pro');
  // Clicking the current pill drops the target and its picks.
  pickTarget(h, 'alpha');
  assert.equal(h.hero.classList.contains('has-target'), false);
  assert.equal(h.foot.hidden, true);
  pickTarget(h, 'beta');
  assert.equal(h.flow.title, 'alpha → beta · js.sup.default', 'a new target starts without picks');
  assert.equal(env.posts.length, 0);
});

test('quotaDraw renders Switch harness button in exhausted, scheduled, and ready states and stays idle on unchanged polls', () => {
  const env = makeEnv({ supChoices: SAMPLE_CHOICES });
  const cases = [
    {
      name: 'ready',
      st: { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', status: 'idle', failure: { kind: 'usage_limit', resetsAt: 1700000000000 } }
    },
    {
      name: 'scheduled',
      st: { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', status: 'idle', quota_continuation: { status: 'scheduled', resume_at: 1700000000000, attempts: 1, max_attempts: 6 } }
    },
    {
      name: 'exhausted',
      st: { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', status: 'idle', quota_continuation: { status: 'exhausted', attempts: 6, max_attempts: 6 } }
    }
  ];

  for (const tc of cases) {
    env.ctx.lead.st = tc.st;
    env.ctx.quotaDraw(tc.st);
    assert.equal(env.qcbox.hidden, false, tc.name + ' card visible');
    const swBtn = env.qcbox.querySelector('[data-qc-act="switch-harness"]');
    assert.ok(swBtn, tc.name + ' renders switch-harness button');
    assert.equal(swBtn.textContent, 'js.quota.switch_harness');

    // Minimal DOM update check: identical poll triggers zero DOM mutations.
    env.resetMutations();
    env.ctx.quotaDraw(tc.st);
    assert.equal(env.getMutations(), 0, tc.name + ' unchanged redraw causes zero DOM mutations');
  }

  // Viewer without can_control sees no switch button.
  const roState = { id: 'lead-1', lead: true, can_control: false, backend: 'alpha', status: 'idle', quota_continuation: { status: 'exhausted', attempts: 6, max_attempts: 6 } };
  env.ctx.lead.st = roState;
  env.ctx.quotaDraw(roState);
  assert.equal(env.qcbox.querySelector('[data-qc-act="switch-harness"]'), null);
});

test('one-click Switch harness in #qcbox opens switcher with current harness & harness_switch:false excluded and no preselection', () => {
  const st = {
    id: 'lead-1',
    lead: true,
    can_control: true,
    backend: 'alpha',
    status: 'idle',
    quota_continuation: { status: 'exhausted', attempts: 6, max_attempts: 6 }
  };
  const env = makeEnv({ state: st, supChoices: SAMPLE_CHOICES });
  env.ctx.quotaDraw(st);

  const swBtn = env.qcbox.querySelector('[data-qc-act="switch-harness"]');
  assert.ok(swBtn);
  swBtn.click();

  assert.equal(env.popOpens.length, 1);
  assert.equal(env.popOpens[0].kind, 'sess');
  assert.equal(env.popOpens[0].anchor, swBtn);

  const sess = env.ctx.rp.P;
  const h = heroParts(sess);
  assert.ok(h.sec);
  assert.equal(h.sec.hidden, false);

  // Only the current "alpha" (tinted) + "beta" (excludes harness_switch:false "gamma-durable",
  // unavailable "delta-offline", and missing flag "epsilon-noswitch").
  assert.deepEqual(pillKeys(h), ['alpha', 'beta']);
  assert.equal(h.bar.children[0].classList.contains('is-current'), true);
  assert.equal(checkedPill(h), 'alpha', 'must never preselect a target harness');
  assert.equal(h.hero.classList.contains('has-target'), false);
  assert.equal(h.submit.disabled, true, 'submit disabled until user picks target');
  assert.equal(env.getFocused(), h.bar.children[1], 'focus moves to the first target pill');

  // Unchanged state redraw preserves pills and button/error text with zero DOM mutations inside the hero.
  const prevPills = h.bar.children.slice();
  env.resetMutations();
  sess.draw();
  assert.equal(env.mutationsUnder(h.hero), 0, 'unchanged redraw causes zero DOM mutations in hero');
  assert.equal(h.bar.children.length, prevPills.length);
  for (let i = 0; i < prevPills.length; i++) {
    assert.equal(h.bar.children[i], prevPills[i], 'pill node ' + i + ' must not be recreated');
  }

  // With a target selected, unchanged redraw also produces zero DOM mutations in the hero (models/efforts/button).
  pickTarget(h, 'beta');
  assert.equal(checkedPill(h), 'beta');
  assert.equal(h.submit.disabled, false);
  env.resetMutations();
  sess.draw();
  assert.equal(env.mutationsUnder(h.hero), 0, 'unchanged redraw with target selected causes zero DOM mutations in hero');
});

test('switch-enabled werk is eligible as a current harness and keeps generic target filtering', () => {
  const st = {
    id: 'lead-werk',
    lead: true,
    can_control: true,
    backend: 'werk',
    status: 'idle',
    quota_continuation: { status: 'exhausted', attempts: 6, max_attempts: 6 }
  };
  const env = makeEnv({ state: st, supChoices: WERK_CHOICES });

  env.ctx.quotaDraw(st);
  const qcSwitch = env.qcbox.querySelector('[data-qc-act="switch-harness"]');
  assert.ok(qcSwitch, '#qcbox shows switch button for switch-enabled werk');

  env.ctx.railPopOpen('sess', env.quotaAnchor);
  const h = heroParts(env.ctx.rp.P);
  assert.equal(h.sec.hidden, false, 'popover switcher shows for switch-enabled werk');
  assert.deepEqual(pillKeys(h), ['alpha', 'beta', 'werk']);
  assert.deepEqual(pillKeys(h).filter(k => k !== 'werk'), ['alpha', 'beta'], 'targets exclude current werk');
  assert.equal(pillKeys(h).includes('gamma-durable'), false, 'harness_switch:false is excluded');
  assert.equal(pillKeys(h).includes('epsilon-noswitch'), false, 'omitted harness_switch is excluded');
});

test('external current harness can target switch-enabled werk with defaults or chosen model and effort', () => {
  const st = { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', status: 'idle' };
  const env = makeEnv({ state: st, supChoices: WERK_CHOICES });
  env.ctx.railPopOpen('sess', env.quotaAnchor);
  const sess = env.ctx.rp.P;
  sess.openHarnessSwitch(true);

  const h = heroParts(sess);
  const submitBtn = h.submit;
  pickTarget(h, 'werk');
  assert.equal(h.hero.classList.contains('has-target'), true);
  assert.equal(h.trig.disabled, false);
  h.trig.click();
  assert.deepEqual(h.list.children.map(li => li.getAttribute('data-model-id')), ['gpt-5', 'gpt-5-mini']);
  assert.equal(h.list.querySelector('[data-model-id=""]'), null, 'werk requires a concrete model');
  h.trig.click();
  assert.deepEqual(h.stops.children.map(b => b.getAttribute('data-effort-stop')), ['', 'off', 'minimal', 'low', 'medium', 'high', 'xhigh']);

  submitBtn.click();
  assert.equal(env.posts.length, 1);
  assert.equal(env.posts[0].route, '/agents/lead-1/harness');
  assert.deepEqual(env.posts[0].body, { harness: 'werk' });

  env.posts[0].done(200, { id: 'lead-1', lead: true, can_control: true, backend: 'werk', status: 'idle' }, '');
  env.ctx.lead.st = st;
  sess.openHarnessSwitch(false);
  pickTarget(h, 'werk');
  pickModel(h, 'gpt-5');
  pickEffort(h, 'high');
  submitBtn.click();
  assert.equal(env.posts.length, 2);
  assert.deepEqual(env.posts[1].body, { harness: 'werk', model: 'gpt-5', effort: 'high' });
});

test('quota escape for switch-enabled werk opens the generic switcher without werk as a target', () => {
  for (const quota_continuation of [
    { status: 'exhausted', attempts: 6, max_attempts: 6 },
    { status: 'scheduled', resume_at: 1700000000000, attempts: 1, max_attempts: 6 }
  ]) {
    const st = {
      id: 'lead-werk',
      lead: true,
      can_control: true,
      backend: 'werk',
      status: 'idle',
      quota_continuation
    };
    const env = makeEnv({ state: st, supChoices: WERK_CHOICES });
    env.ctx.quotaDraw(st);
    const swBtn = env.qcbox.querySelector('[data-qc-act="switch-harness"]');
    assert.ok(swBtn, quota_continuation.status + ' werk card renders switch button');
    swBtn.click();

    assert.equal(env.popOpens.length, 1);
    const h = heroParts(env.ctx.rp.P);
    assert.equal(h.sec.hidden, false);
    assert.deepEqual(pillKeys(h), ['alpha', 'beta', 'werk']);
    assert.equal(checkedPill(h), 'werk', quota_continuation.status + ' keeps werk current without preselecting a target');
    assert.deepEqual(pillKeys(h).filter(k => k !== 'werk'), ['alpha', 'beta'], quota_continuation.status + ' excludes werk from target choices');
  }
});

test('submitting harness switch posts POST /agents/<id>/harness with omitted defaults or chosen model/effort/provider', () => {
  const st = { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', model: 'alpha-1', effort: 'low', status: 'idle' };
  const env = makeEnv({ state: st, supChoices: SAMPLE_CHOICES });
  env.ctx.railPopOpen('sess', env.quotaAnchor);
  const sess = env.ctx.rp.P;
  sess.openHarnessSwitch(true);

  const h = heroParts(sess);
  const submitBtn = h.submit;

  // Pick target "beta", leaving model & effort empty (target defaults).
  pickTarget(h, 'beta');
  assert.equal(submitBtn.disabled, false);
  h.trig.click();
  assert.deepEqual(h.list.children.map(li => li.getAttribute('data-model-id')), ['', 'beta-pro', 'beta-fast']);
  h.trig.click();
  assert.equal(h.pop.hidden, true);
  assert.deepEqual(h.stops.children.map(b => b.getAttribute('data-effort-stop')), ['', 'medium', 'high']);
  assert.equal(h.stops.children[0].classList.contains('is-active'), true, 'default effort stop');
  assert.equal(env.posts.length, 0, 'picks for the target never post');

  submitBtn.click();
  assert.equal(env.posts.length, 1);
  assert.equal(env.posts[0].route, '/agents/lead-1/harness');
  assert.deepEqual(env.posts[0].body, { harness: 'beta' });
  assert.equal(submitBtn.disabled, true);
  assert.equal(submitBtn.textContent, 'js.hswitch.switching');

  // Server responds 200 with updated state view.
  const nextState = { id: 'lead-1', lead: true, can_control: true, backend: 'beta', model: 'beta-fast', effort: 'medium', status: 'idle' };
  env.posts[0].done(200, nextState, '');
  assert.equal(env.ctx.lead.st.backend, 'beta');
  assert.equal(h.hero.classList.contains('has-target'), false, 'success drops the target');
  assert.equal(env.toasts[env.toasts.length - 1].msg, 'js.hswitch.done(beta)');

  // Now switch from beta back to alpha with explicit model + effort.
  // First also test provider forwarding when switching to beta-pro:
  env.ctx.lead.st = { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', status: 'idle' };
  sess.openHarnessSwitch(false);
  pickTarget(h, 'beta');
  pickModel(h, 'beta-pro');
  pickEffort(h, 'high');
  submitBtn.click();
  assert.equal(env.posts.length, 2);
  assert.deepEqual(env.posts[1].body, { harness: 'beta', model: 'beta-pro', provider: 'vendor-b', effort: 'high' });
});

test('busy (409) and unsupported (400) errors surface localized inline feedback and refresh state', () => {
  const st = { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', status: 'idle' };
  const env = makeEnv({ state: st, supChoices: SAMPLE_CHOICES });
  env.ctx.railPopOpen('sess', env.quotaAnchor);
  const sess = env.ctx.rp.P;
  sess.openHarnessSwitch(false);

  const h = heroParts(sess);
  const submitBtn = h.submit;
  const errLine = h.err;

  pickTarget(h, 'beta');
  submitBtn.click();
  assert.equal(env.posts.length, 1);

  const beforeFetch = env.ctx.leadFetchCalls;
  env.posts[0].done(409, {}, 'conversation_busy: turn running');
  assert.equal(errLine.hidden, false);
  assert.equal(errLine.textContent, 'js.hswitch.err.busy');
  assert.equal(submitBtn.disabled, false);
  assert.equal(env.ctx.leadFetchCalls, beforeFetch + 1);

  // 400 harness_unsupported
  submitBtn.click();
  assert.equal(env.posts.length, 2);
  env.posts[1].done(400, {}, 'harness_unsupported: durable target');
  assert.equal(errLine.hidden, false);
  assert.equal(errLine.textContent, 'js.hswitch.err.unsupported');

  // 400 harness_unchanged
  submitBtn.click();
  assert.equal(env.posts.length, 3);
  env.posts[2].done(400, {}, 'harness_unchanged');
  assert.equal(errLine.textContent, 'js.hswitch.err.unchanged');

  // 403 / 404 / generic fallback paths
  submitBtn.click();
  assert.equal(env.posts.length, 4);
  env.posts[3].done(403, {}, '');
  assert.equal(errLine.textContent, 'js.hswitch.err.forbidden');

  submitBtn.click();
  assert.equal(env.posts.length, 5);
  env.posts[4].done(404, {}, '');
  assert.equal(errLine.textContent, 'js.hswitch.err.notfound');

  submitBtn.click();
  assert.equal(env.posts.length, 6);
  env.posts[5].done(500, {}, 'internal failure');
  assert.equal(errLine.textContent, 'internal failure');

  // openHarnessSwitcher with already-open sess popover reuses it without reopening
  const opensBefore = env.popOpens.length;
  env.ctx.openHarnessSwitcher(env.quotaAnchor);
  assert.equal(env.popOpens.length, opensBefore, 'must not reopen already-open sess popover');
  assert.equal(h.hero.classList.contains('has-target'), false, 'switcher restarts without a target');
  assert.equal(errLine.hidden, true, 'switcher restarts without the old error');
  assert.equal(env.getFocused(), h.bar.querySelector('[data-hs-target="beta"]'), 'focus moves to the target pill');
});

test('switcher and #qcbox button are hidden for durable (harness_switch:false) current harness and child sessions', () => {
  const durableState = {
    id: 'lead-1',
    lead: true,
    can_control: true,
    backend: 'gamma-durable',
    status: 'idle',
    quota_continuation: { status: 'exhausted', attempts: 6, max_attempts: 6 }
  };
  const env = makeEnv({
    state: durableState,
    supChoices: SAMPLE_CHOICES
  });
  env.ctx.quotaDraw(durableState);
  assert.equal(env.qcbox.hidden, false, '#qcbox still shows exhausted card');
  assert.equal(env.qcbox.querySelector('[data-qc-act="switch-harness"]'), null, '#qcbox hides switch button for harness_switch:false');

  // If choices arrive later flipping switchability, memoization signature updates #qcbox.
  const envLate = makeEnv({ state: durableState, supChoices: null });
  envLate.ctx.quotaDraw(durableState);
  assert.ok(envLate.qcbox.querySelector('[data-qc-act="switch-harness"]'), 'button visible before choices load');
  envLate.ctx.supChoices = SAMPLE_CHOICES;
  envLate.ctx.quotaDraw(durableState);
  assert.equal(envLate.qcbox.querySelector('[data-qc-act="switch-harness"]'), null, 'button removed once harness_switch:false loads');

  env.ctx.railPopOpen('sess', env.quotaAnchor);
  const sec = env.ctx.rp.P.el.querySelector('[data-harness-switch="1"]');
  assert.equal(sec.hidden, true, 'durable harness hides switcher');

  env.ctx.lead.st = { id: 'lead-1', lead: true, is_child: true, can_control: true, backend: 'alpha', status: 'idle' };
  env.ctx.rp.P.draw();
  assert.equal(sec.hidden, true, 'child session hides switcher');
});

test('omitted harness_switch (omitempty wire shape) and unknown harnesses fail closed in switcher and #qcbox', () => {
  const wireChoices = {
    harnesses: [
      { harness: 'alpha', lead: true, available: true, harness_switch: true, models: [], efforts: [] },
      { harness: 'beta', lead: true, available: true, harness_switch: true, models: [], efforts: [] },
      { harness: 'werk', lead: true, available: true, models: [{ id: 'gpt-5' }], efforts: ['high'] }
    ]
  };
  const werkState = {
    id: 'lead-werk',
    lead: true,
    can_control: true,
    backend: 'werk',
    status: 'idle',
    quota_continuation: { status: 'exhausted', attempts: 6, max_attempts: 6 }
  };

  // With omitted harness_switch (undefined), both #qcbox button and popover switcher stay hidden.
  const env = makeEnv({ state: werkState, supChoices: wireChoices });
  env.ctx.quotaDraw(werkState);
  assert.equal(env.qcbox.hidden, false, '#qcbox still shows quota card');
  assert.equal(env.qcbox.querySelector('[data-qc-act="switch-harness"]'), null, '#qcbox hides switch button when harness_switch is omitted');

  env.ctx.railPopOpen('sess', env.quotaAnchor);
  const sec = env.ctx.rp.P.el.querySelector('[data-harness-switch="1"]');
  assert.equal(sec.hidden, true, 'popover switcher hides when harness_switch is omitted');
  env.ctx.openHarnessSwitcher(env.quotaAnchor);
  assert.equal(sec.hidden, true, 'openHarnessSwitcher keeps switcher hidden when harness_switch is omitted');

  // Unknown harness absent from supChoices.harnesses also fails closed.
  const unknownState = {
    id: 'lead-unknown',
    lead: true,
    can_control: true,
    backend: 'retired-harness',
    status: 'idle',
    quota_continuation: { status: 'exhausted', attempts: 6, max_attempts: 6 }
  };
  env.ctx.lead.st = unknownState;
  env.ctx.quotaDraw(unknownState);
  assert.equal(env.qcbox.querySelector('[data-qc-act="switch-harness"]'), null, '#qcbox hides switch button for unlisted harness');
  env.ctx.rp.P.draw();
  assert.equal(sec.hidden, true, 'popover switcher hides for unlisted harness');

  // Late-loaded choices with omitted harness_switch remove the #qcbox button.
  const envLate = makeEnv({ state: werkState, supChoices: null });
  envLate.ctx.quotaDraw(werkState);
  assert.ok(envLate.qcbox.querySelector('[data-qc-act="switch-harness"]'), 'button visible before choices load');
  envLate.ctx.supChoices = wireChoices;
  envLate.ctx.quotaDraw(werkState);
  assert.equal(envLate.qcbox.querySelector('[data-qc-act="switch-harness"]'), null, 'button removed once omitted harness_switch loads');

  // Switchable harness (harness_switch: true) still shows both #qcbox button and switcher.
  const switchableState = {
    id: 'lead-alpha',
    lead: true,
    can_control: true,
    backend: 'alpha',
    status: 'idle',
    quota_continuation: { status: 'exhausted', attempts: 6, max_attempts: 6 }
  };
  env.ctx.lead.st = switchableState;
  env.ctx.quotaDraw(switchableState);
  assert.ok(env.qcbox.querySelector('[data-qc-act="switch-harness"]'), '#qcbox shows switch button for harness_switch:true');
  env.ctx.rp.P.draw();
  assert.equal(sec.hidden, false, 'popover switcher visible for harness_switch:true');
});

test('shared rail row popover isolates cross-session switches without corrupting viewed lead.st or other rows', () => {
  const stB = { id: 'lead-B', lead: true, can_control: true, backend: 'alpha', status: 'idle' };
  const stA = { id: 'lead-A', lead: true, can_control: true, backend: 'alpha', status: 'idle' };
  const env = makeEnv({ rid: 'lead-B', state: stB, supChoices: SAMPLE_CHOICES });

  const rowPop = env.ctx.rpSessMake(true);
  env.ctx.rp = { P: rowPop, kind: 'row', ws: 'lead-A', btn: env.quotaAnchor };
  rowPop.open('lead-A');
  rowPop.st = stA;
  rowPop.draw();

  const h = heroParts(rowPop);
  const submitBtn = h.submit;
  const errLine = h.err;

  // Start switching row A while page views session B.
  rowPop.openHarnessSwitch(false);
  pickTarget(h, 'beta');
  submitBtn.click();
  assert.equal(env.posts.length, 1);
  assert.equal(env.posts[0].route, '/agents/lead-A/harness');
  assert.equal(submitBtn.textContent, 'js.hswitch.switching');

  // Now open row B in the same shared popover while A's request is still in flight.
  rowPop.open('lead-B');
  rowPop.st = stB;
  rowPop.draw();
  rowPop.openHarnessSwitch(false);
  assert.equal(submitBtn.textContent, 'js.hswitch.go', 'row B must not inherit row A switching state');
  assert.equal(h.hero.classList.contains('has-target'), false, 'row B must not inherit row A target');
  assert.equal(h.bar.querySelector('[data-hs-target="beta"]').disabled, false, 'row B pills must stay unlocked');
  pickTarget(h, 'beta');

  // Row A's 200 arrives: must NOT overwrite viewed lead.st (lead-B), rowPop.st (lead-B), or drop row B's target.
  const nextA = { id: 'lead-A', lead: true, can_control: true, backend: 'beta', status: 'idle' };
  env.posts[0].done(200, nextA, '');
  assert.equal(env.ctx.lead.st.id, 'lead-B', 'viewed lead.st must remain lead-B');
  assert.equal(env.ctx.lead.st.backend, 'alpha', 'viewed lead.st backend must not be corrupted');
  assert.equal(rowPop.st.id, 'lead-B', 'row popover state must remain lead-B');
  assert.equal(checkedPill(h), 'beta', 'row B target pick must stay');
  assert.equal(h.hero.classList.contains('has-target'), true, 'row B switcher must stay in switch mode');

  // Conversely, start switching viewed session B from its row menu, then open row A's menu before 200 arrives.
  submitBtn.click();
  assert.equal(env.posts.length, 2);
  assert.equal(env.posts[1].route, '/agents/lead-B/harness');

  rowPop.open('lead-A');
  rowPop.st = nextA;
  rowPop.draw();
  const nextB = { id: 'lead-B', lead: true, can_control: true, backend: 'beta', status: 'idle' };
  env.posts[1].done(200, nextB, '');
  assert.equal(env.ctx.lead.st.id, 'lead-B');
  assert.equal(env.ctx.lead.st.backend, 'beta', 'viewed lead.st updates when its own row switch completes');
  assert.equal(rowPop.st.id, 'lead-A', 'other open row popover state stays untouched');

  // Error on row A after switching popover to row B routes to toast, not row B's inline error or P.fetch().
  pickTarget(h, 'alpha');
  submitBtn.click();
  assert.equal(env.posts.length, 3);
  assert.equal(env.posts[2].route, '/agents/lead-A/harness');

  rowPop.open('lead-B');
  rowPop.st = nextB;
  rowPop.draw();
  const fetchesBefore = env.fetches.length;
  const toastsBefore = env.toasts.length;
  env.posts[2].done(409, {}, 'conversation_busy');
  assert.equal(errLine.hidden, true, 'row B inline error must not show row A error');
  assert.equal(env.fetches.length, fetchesBefore, 'must not trigger row B P.fetch for row A error');
  assert.equal(env.toasts.length, toastsBefore + 1, 'stale row error surfaces via toast');
});


test('harness consumers follow session metadata through A/B/A without a topbar pill', () => {
  const identity = { harness: 'alpha', running: '1', getAttribute(k) { return k === 'data-h' ? this.harness : this.running; } };
  const head = { querySelector(sel) { assert.equal(sel, '.tph-id[data-h]'); return identity; } };
  const ctx = {
    lead: { st: null }, region: name => name === 'head' ? head : null,
    doc: {
      documentElement: { dataset: { mode: 'live' } },
      querySelector(sel) {
        if (sel === '.tph-id[data-h]') return identity;
        assert.equal(sel, '#r-head .ended-chip, #r-head .nolive, #r-head .tph-id[data-process-running="0"]');
        return identity.running === '0' ? identity : null;
      }
    }
  };
  const fn = (src, name) => {
    const match = new RegExp('^([ ]*)function ' + name + '\\(', 'm').exec(src);
    assert.ok(match, name + ' exists');
    const end = src.indexOf('\n' + match[1] + '}', match.index);
    return src.slice(match.index, end + match[1].length + 2);
  };
  vm.createContext(ctx);
  vm.runInContext(fn(fs.readFileSync(__dirname + '/assets/dashboard-audit.js', 'utf8'), 'auSessionHarness') + fn(fs.readFileSync(__dirname + '/assets/dashboard-companion-relay.js', 'utf8'), 'sessionInactive'), ctx);
  for (const [harness, running] of [['alpha', '1'], ['beta', '0'], ['alpha', '1']]) {
    identity.harness = harness; identity.running = running;
    assert.equal(ctx.auSessionHarness(), harness);
    assert.equal(ctx.sessionInactive(), running === '0');
  }
});

test('running, compaction and viewed DOM activity gate only cross-harness confirmation', () => {
  for (const signal of ['running', 'compacting', 'dom']) {
    const st = { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', status: 'idle' };
    const env = makeEnv({ state: st, supChoices: SAMPLE_CHOICES });
    env.ctx.leadWorking = () => signal === 'dom';
    if (signal === 'running') st.status = 'running';
    if (signal === 'compacting') st.compacting = true;
    env.ctx.railPopOpen('sess', env.quotaAnchor);
    const h = heroParts(env.ctx.rp.P);
    assert.equal(h.trig.disabled, false);
    pickTarget(h, 'beta');
    assert.equal(h.submit.disabled, true, signal);
    assert.equal(h.hero.querySelector('.lmenu-hs-busy').hidden, false);
    assert.equal(h.trig.disabled, false, 'staged model stays pickable');
    h.submit.click();
    assert.equal(env.posts.length, 0);
  }
  const env = makeEnv({ rid: 'viewed', state: null, supChoices: SAMPLE_CHOICES });
  env.ctx.leadWorking = () => false;
  const row = env.ctx.rpSessMake(true);
  env.ctx.rp = { P: { sess: row } };
  row.rid = 'other';
  row.st = { id: 'other', lead: true, can_control: true, backend: 'alpha', status: 'running' };
  row.draw();
  const h = heroParts(row);
  pickTarget(h, 'beta');
  assert.equal(h.submit.disabled, true, 'non-viewed rail row uses its own running state');
});

test('unsupported efforts hide track and staged model changes drop invalid effort, while live custom effort stays', () => {
  const choices = JSON.parse(JSON.stringify(SAMPLE_CHOICES));
  choices.harnesses[1].models[1].thinking = false;
  choices.harnesses[1].models[0].efforts = ['medium'];
  const st = { id: 'lead-1', lead: true, can_control: true, backend: 'alpha', model: 'alpha-1', effort: 'custom', status: 'idle' };
  const env = makeEnv({ state: st, supChoices: choices });
  env.ctx.railPopOpen('sess', env.quotaAnchor);
  const h = heroParts(env.ctx.rp.P);
  assert.ok(h.stops.children.some(b => b.getAttribute('data-effort-stop') === 'custom'));
  pickTarget(h, 'beta');
  pickEffort(h, 'high');
  pickModel(h, 'beta-pro');
  assert.equal(h.flow.title, 'alpha → beta · beta-pro', 'invalid effort resets');
  pickModel(h, 'beta-fast');
  assert.equal(h.hero.querySelector('.lmenu-knob').hidden, true);
  assert.equal(h.hero.querySelector('.lmenu-eff-rst').hidden, true);
  h.submit.click();
  assert.deepEqual(env.posts[0].body, { harness: 'beta', model: 'beta-fast' });
});

test('empty effort catalog suppresses even a live current value and child/host gates disable model picks', () => {
  const choices = JSON.parse(JSON.stringify(SAMPLE_CHOICES));
  choices.harnesses[0].efforts = [];
  for (const gates of [{ can_control: true }, { can_control: false }, { can_control: true, is_child: true }]) {
    const st = { id: 'lead-1', lead: true, backend: 'alpha', effort: 'custom', status: 'idle', ...gates };
    const env = makeEnv({ state: st, supChoices: choices });
    env.ctx.railPopOpen('sess', env.quotaAnchor);
    const h = heroParts(env.ctx.rp.P);
    assert.equal(h.hero.querySelector('.lmenu-knob').hidden, true);
    assert.equal(h.trig.disabled, !gates.can_control || !!gates.is_child);
  }
});
