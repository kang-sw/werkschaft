// Run locally: node agents-plugin-tool/internal/wsdashboard/testdata/lead-popover.test.cjs
const test = require('node:test');
const assert = require('node:assert/strict');
const { readAssetSource } = require('./asset-source.cjs');
const { installModelPicker } = require('./model-picker-fixture.cjs');
const { Node: BaseNode, installBridge } = require('./permission-controls-fixture.cjs');
const vm = require('node:vm');
class FakeInputElement { static [Symbol.hasInstance](obj) { return !!obj && obj.tagName === 'INPUT'; } }
class LeadNode extends BaseNode {
  constructor(tag, cls, text) {
    super(tag, cls, text);
    this._ev = Object.create(null);
    const self = this;
    Object.defineProperty(this, 'listeners', {
      configurable: true,
      get() {
        return new Proxy({}, {
          get(_, k) {
            const list = self._ev[String(k)];
            if (!list || !list.length) return undefined;
            return ev => self.fire(String(k), ev);
          }
        });
      },
      set() {}
    });
  }
  addEventListener(k, fn, options) {
    const signal = options && typeof options === 'object' ? options.signal : null;
    if (signal && signal.aborted) return;
    (this._ev[k] = this._ev[k] || []).push({ fn });
    if (signal) signal.addEventListener('abort', () => this.removeEventListener(k, fn));
  }
  removeEventListener(k, fn) {
    this._ev[k] = (this._ev[k] || []).filter(entry => entry.fn !== fn);
  }
  fire(k, e) {
    const ev = Object.assign({ target: this, currentTarget: this, preventDefault() {}, stopPropagation() {} }, e || {});
    (this._ev[k] || []).forEach(entry => entry.fn(ev));
  }
  dispatchEvent(ev) {
    if (!ev.target) ev.target = this;
    if (!ev.preventDefault) ev.preventDefault = () => { ev.defaultPrevented = true; };
    if (!ev.stopPropagation) ev.stopPropagation = () => { ev._stopped = true; };
    for (let n = this; n; n = n.parentNode) {
      ev.currentTarget = n;
      n.fire(ev.type, ev);
      if (ev._stopped) break;
    }
    return !ev.defaultPrevented;
  }
  append(...items) {
    for (const item of items) {
      if (typeof item === 'string') {
        const t = new LeadNode('#text');
        t.nodeType = 3; t.text = item; t.ownerDocument = this.ownerDocument;
        this.appendChild(t);
      } else this.appendChild(item);
    }
  }
}
function makeDoc() {
  const doc = { activeElement: null, hidden: false, listeners: {} };
  doc.documentElement = new LeadNode('html');
  doc.documentElement.ownerDocument = doc;
  doc.body = new LeadNode('body');
  doc.body.ownerDocument = doc;
  doc.createElement = tag => { const n = new LeadNode(tag); n.ownerDocument = doc; return n; };
  doc.addEventListener = (type, fn, opts) => {
    const signal = opts && typeof opts === 'object' ? opts.signal : null;
    if (signal && signal.aborted) return;
    (doc.listeners[type] = doc.listeners[type] || []).push(fn);
    if (signal) signal.addEventListener('abort', () => doc.removeEventListener(type, fn));
  };
  doc.removeEventListener = (type, fn) => {
    doc.listeners[type] = (doc.listeners[type] || []).filter(x => x !== fn);
  };
  doc.dispatchEvent = ev => {
    for (const fn of (doc.listeners[ev.type] || []).slice()) fn(Object.assign({ target: doc, preventDefault() {}, stopPropagation() {} }, ev));
    return true;
  };
  return doc;
}
function makeResponse(status, data) {
  const text = typeof data === 'string' ? data : JSON.stringify(data === undefined ? {} : data);
  return { ok: status >= 200 && status < 300, status, async text() { return text; }, async json() { return text ? JSON.parse(text) : null; } };
}
function makeFetch(plugins = []) {
  return (url) => {
    if (String(url) === '/api/ext/chat/plugins') return Promise.resolve(makeResponse(200, { plugins }));
    return Promise.resolve(makeResponse(404, {}));
  };
}
function makeScheduler() {
  const read = (fn) => { fn(); return { queued: false, cancel() {} }; };
  return { version: 1, readPhase: read, writePhase: read, cancelOwner() {}, phase: () => '', pending: () => ({ reads: 0, writes: 0, postReads: 0, trailingWrites: 0 }), flush() {} };
}
function installPicker(ctx, doc) {
  ctx.doc = doc;
  ctx.document = doc;
  ctx.CustomEvent = class CustomEvent {
    constructor(type, init = {}) { this.type = type; this.detail = init.detail; this.bubbles = !!init.bubbles; }
    preventDefault() {} stopPropagation() {}
  };
  installModelPicker(ctx, { classes: { Node: LeadNode, Element: LeadNode, HTMLInputElement: FakeInputElement } });
}
const source = readAssetSource('wsdashboard', 'dashboard.js');
const tierPickerSrc = readAssetSource('wsdashboard', 'dashboard-tier-picker.js');
// The lead choices and permission helpers live in dashboard-lead-permissions.js ahead of
// the session menu; the spawn modal maker is its own dashboard-new-session.js.
const leadsHead = [["dashboard-lead-permissions.js", "dashboard-lead-hero.js",
  "dashboard-harness-popover.js", "dashboard-harness-switch.js"]
  .map(name => { const src = readAssetSource("wsdashboard", name);
    return name === "dashboard-lead-permissions.js" ? src.slice(src.indexOf("  var LEAD_MODES")) : src; }).join("\n")];
const modalSource = readAssetSource('wsdashboard', 'dashboard-new-session.js');
const modalMaker = modalSource.match(/  var LEAD_DANGER_MODE = [\s\S]*?\n  function rpLeadMake\(\) \{[\s\S]*?\n  \}\n/);
const maker = leadsHead && modalMaker && [leadsHead[0] + modalMaker[0]];
assert(maker, 'production lead choices, rows and popover maker exist');
const rail = readAssetSource('wsdashboard', 'rail.js');
const legacy = [
  { harness: 'claude', available: true, models: [{ id: 'opus' }], efforts: ['high'] },
  { harness: 'pi', available: true, models: [{ id: 'pi-model' }], efforts: ['off'] }
];

function fixture(harness, choices = legacy, delayed = false, translate = k => k, initialDisabled = []) {
  const nodes = [], events = [], requests = [], storage = {}, choiceFetches = [];
  const doc = makeDoc();
  const scheduler = makeScheduler();
  const fetchImpl = makeFetch();
  const win = { addEventListener() {}, removeEventListener() {}, fetch: fetchImpl, wsLayoutScheduler: scheduler, wsReadPhase: scheduler.readPhase, wsWritePhase: scheduler.writePhase };
  function mk(tag, cls, text) {
    const n = new LeadNode(tag, cls || '', text == null ? '' : text);
    n.ownerDocument = doc;
    n.focus = function () { events.push('focus'); doc.activeElement = n; };
    nodes.push(n);
    return n;
  }
  let active, answerChoices, seq = 0;
  const ctx = vm.createContext({
    mk, wsT: translate, rpPop: () => mk('div'), rpBtn: (cls, text) => mk('button', cls, text),
    supChoices: delayed ? null : { harnesses: choices, disabled_harnesses: initialDisabled },
    rp: { get P() { return active; } },
    rpId: () => 'row-' + ++seq,
    tkFetch: (route, options, done) => { assert.equal(route, '/support/choices'); choiceFetches.push(done); answerChoices = () => done(200, { harnesses: choices }); },
    window: win, Node: LeadNode, Element: LeadNode, AbortController: globalThis.AbortController, AbortSignal: globalThis.AbortSignal,
    structuredClone: globalThis.structuredClone, fetch: fetchImpl, wsReadPhase: scheduler.readPhase, wsWritePhase: scheduler.writePhase,
    wsLayoutScheduler: scheduler,
    lmenuLayerSet() {}, lmenuLayerDrop() {},
    sessionStorage: { setItem(key, value) { storage[key] = value; events.push('rename-intent'); } },
    railOpen(open) { assert.equal(open, false); events.push('rail-close'); },
    railPopPlace() {}, notifAsk() {}, gIcon: () => mk('svg'),
    rpLive: (p, gen) => active === p && p.gen === gen,
    railPopClose(refocus) { assert.equal(refocus, false); active.close(); active.el.hidden = true; active = null; events.push('close'); },
    saveDraft: () => events.push('draft'), go: href => events.push(['navigate', href]),
    toast: text => events.push(['toast', text]), leadErr: (st, text) => text || 'HTTP ' + st,
    railPost: (route, body, done, timeout) => requests.push({ route, body, done, timeout })
  });
  installPicker(ctx, doc);
  vm.runInContext(rail, ctx);
  ctx.WsRail = ctx.window.WsRail;
  installBridge(ctx);
  vm.runInContext(source.match(/\n  function supHarness\(name\) \{[\s\S]*?\n  \}\n/)[0] + tierPickerSrc + maker[0], ctx);
  const p = active = ctx.rpLeadMake();
  p.open('/repo', 'repo', mk('button'));
  p.el.hidden = false;
  const harnessGroup = nodes.find(n => n.listeners.click && n.attrs['aria-label'] === translate('js.sup.harness'));
  function pick(key) {
    const button = harnessGroup.children.find(n => n.attrs['data-harness'] === key);
    assert(button, 'harness button exists: ' + key);
    harnessGroup.listeners.click({ target: { closest: () => button } });
  }
  if (harness) pick(harness);
  const model = nodes.find(n => n.attrs['data-model-input']);
  function modelPopupOptions() {
    let popup = doc.body.querySelector('.ws-model-pop');
    if (!popup) { model.click(); popup = doc.body.querySelector('.ws-model-pop'); }
    return popup ? popup.querySelectorAll('.ws-model-option') : [];
  }
  const effort = nodes.find(n => n.attrs['data-effort-knob']);
  const modeCaps = nodes.find(n => n.cls.includes('ns-native-cap'));
  const modeNote = nodes.find(n => n.cls === 'ns-adv-note spdesc' && n.parentNode && n.parentNode.cls === 'ns-foot');
  const footOpts = nodes.find(n => n.cls === 'ns-foot-bot' && n.parentNode && n.parentNode.cls === 'ns-foot');
  const start = nodes.find(n => n.cls.includes('ns-cta') && n.tag === 'button');
  const startLbl = nodes.find(n => n.cls === 'ns-cta-lbl');
  const isoSw = nodes.find(n => n.attrs['data-iso-switch']);
  const panelHost = nodes.find(n => n.cls === 'ns-controls');
  const panelRow = key => panelHost ? panelHost.querySelector('[data-control="' + key + '"]') : null;
  return { p, ctx, nodes, events, requests, storage, pick, harnessGroup, choiceFetches,
    terms: nodes.find(n => n.cls === 'spnote spterms'),
    choicesReady() { answerChoices(); },
    model, modelPopupOptions, effort, modeCaps, modeNote, footOpts, isoSw, panelHost, panelRow,
    wbSw: panelRow('whiteboardOnly'), convSw: panelRow('convHistory'),
    modelOptions() { return modelPopupOptions().map(o => o.dataset.value).filter(Boolean); },
    pickModel(val) {
      model.value = val;
      model.listeners.input();
    },
    pickEffort(val) {
      const dots = effort.children[0].children.filter(d => d.cls.split(/\s+/).includes('ns-jog-dot'));
      const idx = dots.findIndex(d => d.attrs['data-effort'] === val);
      assert(idx >= 0, 'effort dot exists: ' + val);
      effort.listeners.keydown({ key: 'Home', preventDefault() {} });
      for (let i = 0; i < idx; i++) effort.listeners.keydown({ key: 'ArrowRight', preventDefault() {} });
    },
    modeNames() { return modeCaps.hidden ? [] : modeCaps.children.map(b => b.attrs['data-mode']); },
    checkedMode() {
      if (modeCaps.hidden) return '';
      const b = modeCaps.children.find(c => c.attrs['aria-checked'] === 'true');
      return b ? b.attrs['data-mode'] : '';
    },
    pickMode(m) {
      const b = modeCaps.children.find(c => c.attrs['data-mode'] === m);
      assert(b, 'mode capsule exists: ' + m);
      b.listeners.click();
    },
    newRows(key, values, opts = {}) {
      const box = mk('div');
      doc.body.appendChild(box);
      const rows = ctx.leadRows(box, opts.changed || (() => {}), opts.adv, opts.keep);
      rows.set(key, values);
      return rows;
    },
    start, status: startLbl,
    error: nodes.find(n => n.cls === 'spnote err'),
    reopen() { active = p; p.open('/repo', 'repo', mk('button')); },
    dismiss() { active = null; p.el.hidden = true; } };
}

for (const harness of ['claude']) {
  const f = fixture(harness);
  f.start.listeners.click();
  assert.equal(f.p.busy, true);
  assert.equal(f.start.disabled, true);
  assert.equal(f.status.textContent, 'js.lead.starting');
  f.start.listeners.click();
  assert.equal(f.requests.length, 1, 'busy prevents duplicate creation');
  assert.equal(f.requests[0].route, '/agents/leads');
  assert.equal(f.requests[0].body.harness, harness);
  assert.equal(f.requests[0].timeout, 20000, 'a spawn that never answers ends instead of staying busy');
  // A completed HTTP response is sufficient: no SSE/attach event or timer.
  f.requests[0].done(201, { id: 'new/session' }, '');
  assert.equal(f.p.el.hidden, true);
  assert.equal(f.p.busy, false);
  assert.equal(f.status.textContent, 'js.lead.starting', 'closed popover does not redraw the CTA');
  assert.deepEqual(f.events, ['close', 'rail-close', 'draft', ['navigate', '/s/new%2Fsession']]);
  assert.deepEqual(f.storage, {}, 'successful creation does not schedule post-navigation rename');
  f.reopen();
  f.choicesReady();
  assert.equal(f.start.disabled, false, 'reopening re-enables the CTA');
  assert.equal(f.status.textContent, 'js.lead.start');
  f.events.length = 0;

  for (const status of [400, 500, 0]) {
    const e = fixture(harness);
    e.start.listeners.click();
    e.requests[0].done(status, {}, 'launch failed');
    assert.equal(e.p.el.hidden, false);
    assert.equal(e.p.busy, false);
    assert.equal(e.start.disabled, false);
    assert.equal(e.status.textContent, 'js.lead.start');
    assert.equal(e.error.textContent, 'launch failed');
    assert.deepEqual(e.events, []);
    assert.deepEqual(e.storage, {}, 'failed creation must not schedule rename');
    e.start.listeners.click();
    assert.equal(e.requests.length, 2, 'failure permits retry');
    assert.equal(e.error.textContent, '');
  }

  const dismissed = fixture(harness);
  dismissed.start.listeners.click();
  dismissed.dismiss();
  dismissed.requests[0].done(201, { id: 'created' }, '');
  assert.deepEqual(dismissed.events, ['rail-close', 'draft', ['navigate', '/s/created']], 'late success still opens the created session without closing another popover');
  assert.deepEqual(dismissed.storage, {}, 'late success does not schedule post-navigation rename');
}
for (const provider of ['openrouter', 'local/desk']) {
  const remedy = 'ChatGPT plan usage is disabled; enable it with "credential sign-in openai --enable-plan"';
  const f = fixture('werk', [{ harness: 'werk', lead: true, available: true,
    model_providers: [provider], model_notice: remedy,
    models: [{ id: 'vendor/model', provider }, { id: 'unavailable', provider: 'openai' }] }]);
  const note = f.nodes.find(n => n.id === f.model.attrs['aria-describedby']);
  assert.equal(note.hidden, false);
  assert.equal(note.textContent, remedy);
  assert.equal(f.model.disabled, false);
  assert.deepEqual(f.modelOptions(),
    [provider === 'openrouter' ? 'vendor/model' : provider + ' vendor/model']);
}
// Lead-marked descriptors replace, rather than extend, the fixed buttons.
const custom = { harness: 'custom', profile: '', lead: true, available: true,
  models: [{ id: 'custom-model' }], efforts: ['deep'], permission_modes: ['review', 'auto', 'plan'] };
const unavailable = { harness: 'missing', profile: '', lead: true, available: false,
  error: 'not installed', permission_modes: ['review'] };
const noPermission = { harness: 'plain', profile: '', lead: true, available: true };
const harnessNames = f => f.harnessGroup.children.map(n => n.attrs['data-harness']);
{
  const f = fixture(null, [...legacy, unavailable, custom, noPermission]);
  assert.deepEqual(harnessNames(f), ['missing', 'custom', 'plain']);
  assert.equal(f.p.harness, 'custom', 'first available admitted lead is selected');
  assert.equal(f.harnessGroup.children[0].disabled, true);
  f.pick('missing');
  assert.equal(f.p.harness, 'custom', 'unavailable lead cannot be selected');
  assert.deepEqual(f.modeNames(), ['review', 'auto', 'plan']);
  assert.equal(f.checkedMode(), 'review', 'custom default is its first choice, not Claude auto');
  assert.equal(f.modeCaps.children.every(b => !b.disabled), true);
  f.pickModel('custom-model');
  f.pickEffort('deep');
  f.pickMode('plan');
  assert.equal(f.modeNote.hidden, true, 'custom permission names without descriptions hide the footer note instead of echoing raw mode');
  assert.equal(f.modeNote.textContent, '');
  assert.equal(f.modeNote.classList.contains('warn'), false);
  const footChildren = f.modeNote.parentNode.children;
  assert(footChildren.indexOf(f.modeNote) < footChildren.indexOf(f.footOpts), 'pNativeNote precedes .ns-foot-bot in .ns-foot');
  f.isoSw.listeners.click();
  f.start.listeners.click();
  assert.deepEqual(JSON.parse(JSON.stringify(f.requests[0].body)), {
    root: '/repo', harness: 'custom', plugin_isolation: 'isolated',
    model: 'custom-model', effort: 'deep', permission_mode: 'plan',
    conv_history_access: false, whiteboard_first: true
  });
  const rows = f.newRows('custom', { mode: 'plan' });
  rows.disable(true);
  assert.equal(rows.mode.disabled, true, 'busy session settings disable custom permission modes too');
  rows.disable(false);
  assert.equal(rows.mode.disabled, false);
}
{
  const f = fixture(null, [custom, noPermission]);
  f.pick('plain');
  assert.equal(f.modeCaps.hidden, true);
  assert.deepEqual(f.modeNames(), []);
  assert.equal(f.model.disabled, true, 'absent model choices do not enable a control');
  assert.equal(f.effort.attrs['aria-disabled'], 'true', 'absent effort choices do not enable a control');
  // Even stale values on unsupported controls never enter the request.
  f.p.mode = 'plan'; f.p.model = ''; f.p.effort = '';
  f.convSw.listeners.click();
  f.start.listeners.click();
  f.choicesReady();
  assert.deepEqual(JSON.parse(JSON.stringify(f.requests[0].body)), {
    root: '/repo', harness: 'plain', plugin_isolation: 'default',
    conv_history_access: true, whiteboard_first: true
  });
  const rows = f.newRows('plain', {});
  rows.disable(true); rows.disable(false);
  assert.equal(rows.mode.disabled, true, 'a redraw does not enable absent permissions');
}
{
  const f = fixture(null, [{ ...noPermission, harness: 'constructor' }]);
  assert.equal(f.p.harness, 'constructor', 'backend names do not inherit object properties');
  assert.equal(f.effort.attrs['aria-disabled'], 'true');
}
{
  const f = fixture(null, [unavailable]);
  assert.equal(f.start.disabled, true);
  assert.equal(f.modeCaps.children.every(b => b.disabled), true);
  f.start.listeners.click();
  assert.equal(f.requests.length, 0, 'no launch when every admitted lead is unavailable');
  f.p.focus();
  assert.deepEqual(f.events, ['focus']);
}
{
  const f = fixture(null, [{ harness: 'claude', lead: true, available: true }]);
  assert.equal(f.modeCaps.hidden, true, 'descriptor permission absence also applies to Claude');
}
{
  const modes = ['default', 'auto', 'plan'];
  const f = fixture(null, legacy.map(h => ({ ...h, lead: true,
    ...(h.harness === 'claude' ? { permission_modes: modes } : {}) })));
  assert.deepEqual(harnessNames(f), ['claude']);
  assert.equal(f.p.harness, 'claude');
  assert.deepEqual(f.modeNames(), modes, 'Claude also renders only descriptor modes');
  assert.equal(f.checkedMode(), 'auto', 'Claude retains its existing initial mode');
  assert(!harnessNames(f).includes('pi'), 'a legacy lead descriptor does not offer Pi');
}
{
  const f = fixture(null, [...legacy, { ...custom, lead: false }]);
  assert.deepEqual(harnessNames(f), ['claude'], 'an older daemon still offers Claude');
  assert.equal(f.p.harness, 'claude');
  assert.deepEqual(f.modeNames(), ['auto', 'default', 'acceptEdits', 'plan', 'dontAsk', 'bypassPermissions']);
  assert.equal(f.checkedMode(), 'auto');
  assert.equal(f.modeNote.hidden, false);
  assert.equal(f.modeNote.textContent, 'js.lead.mode.auto');
  assert.equal(f.modeNote.classList.contains('warn'), false);
  f.pickMode('bypassPermissions');
  assert.equal(f.modeNote.hidden, false);
  assert.equal(f.modeNote.textContent, 'js.lead.mode.bypass');
  assert.equal(f.modeNote.classList.contains('warn'), true);
  f.pickMode('auto');
  f.start.listeners.click();
  assert.equal(f.requests[0].body.harness, 'claude');
  assert.equal(f.requests[0].body.plugin_isolation, 'default');
  assert.equal(f.requests[0].body.whiteboard_first, true);
  const fWb = fixture(null, [...legacy, { ...custom, lead: false }]);
  assert.equal(fWb.wbSw.attrs['aria-checked'], 'true');
  fWb.wbSw.listeners.click();
  assert.equal(fWb.wbSw.attrs['aria-checked'], 'false');
  fWb.start.listeners.click();
  assert.equal(fWb.requests[0].body.whiteboard_first, false);
}
{
  const f = fixture(null, [{ ...legacy[0], available: false }, legacy[1]]);
  assert(f.start.disabled, 'a retired Pi descriptor cannot replace unavailable Claude');
}
{
  const f = fixture(null, [custom], true);
  assert.deepEqual(harnessNames(f), ['claude']);
  f.choicesReady();
  assert.deepEqual(harnessNames(f), ['custom'], 'async choices replace fallback buttons');
  assert.equal(f.p.harness, 'custom');
  assert.deepEqual(f.modeNames(), ['review', 'auto', 'plan']);
  assert.equal(f.checkedMode(), 'review', 'a newly selected backend does not inherit the fallback mode');
}
// railPost itself: a request that never answers ends once, at the timeout,
// with the timeout text, and aborts the fetch; a late answer is ignored.
{
  const post = source.match(/\n  function railPost\(route, body, done, timeout\) \{[\s\S]*?\n  \}\n/);
  assert(post, 'production railPost exists');
  const timers = [], aborted = [], calls = [];
  let answer;
  const ctx = vm.createContext({
    wsT: k => k,
    setTimeout: (fn, ms) => { timers.push({ fn, ms }); return timers.length; },
    clearTimeout: id => { timers[id - 1].cleared = true; },
    window: {
      fetch: () => new Promise(resolve => { answer = resolve; }),
      AbortController: class { constructor() { this.signal = {}; } abort() { aborted.push(true); } }
    }
  });
  ctx.fetch = ctx.window.fetch;
  vm.runInContext(post[0], ctx);
  ctx.railPost('/agents/leads', {}, (st, v, s) => calls.push([st, s]), 20000);
  assert.equal(timers.length, 1);
  assert.equal(timers[0].ms, 20000);
  timers[0].fn();
  assert.deepEqual(calls, [[0, 'js.post.timeout']]);
  assert.equal(aborted.length, 1);
  answer({ ok: true, status: 201, text: () => Promise.resolve('{"id":"late"}') });
  setImmediate(() => {
    assert.deepEqual(calls, [[0, 'js.post.timeout']], 'a late answer after the timeout is ignored');
    // Without a timeout nothing is armed and the answer arrives as before.
    const plain = [];
    ctx.railPost('/x', {}, (st, v) => plain.push([st, v.id]));
    assert.equal(timers.length, 1);
    answer({ ok: true, status: 201, text: () => Promise.resolve('{"id":"ok"}') });
    setImmediate(() => {
      assert.deepEqual(plain, [[201, 'ok']]);
      console.log('lead popover cases passed');
    });
  });
}

// Harness warnings use translated warning toasts, once per distinct notice
// for the page lifetime, without inserting a persistent element.
{
  const table = {
    'js.lead.harness.demoted': 'Unavailable in this session: {0}.'
  };
  const wsT = (k, ...a) => (table[k] || k).replace(/\{(\d+)\}/g, (m, i) => String(a[Number(i)]));
  const calls = [];
  const noDOM = () => assert.fail('harness warnings must not access or insert DOM elements');
  const window = { WsToast: { show(text, opts) { calls.push({ text, kind: opts.kind }); } } };
  const leadsSource = readAssetSource('wsdashboard', 'dashboard-leads.js');
  const ctx = vm.createContext({ wsT, window, mk: noDOM, luIcon: noDOM, $: noDOM, document: { createElement: noDOM } });
  vm.runInContext(leadsSource.match(/  function leadGone\(st\) \{.*\}\n/)[0] +
    leadsSource.match(/  var harnessNotices = new Set\(\);\n  function harnessDraw\(st\) \{[\s\S]*?\n  \}\n/)[0], ctx);
  const caps = extra => ({ status: 'running', capabilities: Object.assign({ role: 'lead', profile_version: '2.1.326', oldest: '2.1.322', newest: '2.1.326' }, extra) });

  ctx.harnessDraw({ status: 'running' });
  ctx.harnessDraw(caps({ version: '2.1.326' }));
  ctx.harnessDraw(caps({ version: '2.1.326', demoted: [] }));
  ctx.harnessDraw({ status: 'closed', capabilities: { unverified: true, demoted: ['closed-only'] } });
  assert.equal(calls.length, 0, 'missing capabilities, clean and closed states are silent');

  const a = caps({ version: '2.1.399', unverified: true });
  const b = caps({ unverified: true, demoted: ['compaction', 'rewind'] });
  ctx.harnessDraw(a);
  assert.equal(calls.length, 0, 'unverified alone emits no toast');

  ctx.harnessDraw(b);
  assert.deepEqual(calls, [{
    text: 'Unavailable in this session: compaction, rewind.', kind: 'warn'
  }], 'demotions still warn even when unverified is set');
  ctx.harnessDraw(b);
  assert.equal(calls.length, 1, 'unchanged state emits only once');
  ctx.harnessDraw(a);
  assert.equal(calls.length, 1, 'A -> B -> A does not repeat');

  const demoted = caps({ version: '2.1.326', demoted: ['skill_list'] });
  ctx.harnessDraw(demoted);
  assert.deepEqual(calls[1], { text: 'Unavailable in this session: skill_list.', kind: 'warn' }, 'demotion alone warns');
  ctx.harnessDraw(caps({ version: '2.1.326' }));
  ctx.harnessDraw({ status: 'running' });
  ctx.harnessDraw({ status: 'closed', capabilities: { unverified: true, demoted: ['closed-only'] } });
  ctx.harnessDraw(a);
  ctx.harnessDraw(b);
  ctx.harnessDraw(demoted);
  assert.equal(calls.length, 2, 'clearing or closing does not reset page-lifetime deduplication');

  delete window.WsToast;
  const late = caps({ demoted: ['late-toast'] });
  ctx.harnessDraw(late);
  window.WsToast = { show(text, opts) { calls.push({ text, kind: opts.kind }); } };
  ctx.harnessDraw(late);
  ctx.harnessDraw(late);
  assert.deepEqual(calls[2], { text: 'Unavailable in this session: late-toast.', kind: 'warn' });
  assert.equal(calls.length, 3, 'an unavailable toast API does not consume the notice key');
}

// agy is still a hosted lead harness: picking it shows the Antigravity
// terms warning in the dashboard's locale, and Start still creates the
// lead. No other harness shows it.
{
  const fs = require('node:fs');
  const path = require('node:path');
  const tables = Object.fromEntries(['en', 'ko'].map(lang => [lang,
    JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../wsi18n/tables', lang + '.json'), 'utf8'))]));
  const withAgy = [...legacy.map(h => ({ ...h, lead: true })), { harness: 'agy', lead: true, available: true, models: [{ id: 'gemini' }], efforts: ['high'] }];
  for (const lang of ['en', 'ko']) {
    const text = tables[lang]['js.lead.agy.terms'];
    assert(text && text.includes('Antigravity'), lang + ' table carries the agy terms warning');
    const f = fixture('agy', withAgy, false, k => tables[lang][k] || k);
    assert(f.terms, 'the warning element exists');
    assert.equal(f.terms.hidden, false, lang + ': agy shows the warning');
    assert.equal(f.terms.textContent, text);
    assert.equal(f.terms.attrs.role, 'note');
    assert.equal(f.start.disabled, false, lang + ': the warning does not block creation');
    f.start.listeners.click();
    assert.equal(f.requests.length, 1, lang + ': creation still submits');
    assert.equal(f.requests[0].route, '/agents/leads');
    assert.equal(f.requests[0].body.harness, 'agy');
  }
  const f = fixture('claude', withAgy);
  assert.equal(f.terms.hidden, true, 'claude shows no agy warning');
  f.pick('agy');
  assert.equal(f.terms.hidden, false);
  f.pick('claude');
  assert.equal(f.terms.hidden, true, 'leaving agy hides the warning');
  for (const harness of ['claude']) {
    assert.equal(fixture(harness).terms.hidden, true, harness + ' shows no agy warning');
  }
}

// Provider-scoped efforts change immediately with the typed model; a saved
// override remains visible until the user picks a replacement or default.
{
  const f = fixture('werk', [{harness: 'werk', lead: true, available: true,
    model_providers: ['openrouter', 'openai'], efforts: ['low', 'high'], models: [
      {id: 'same', provider: 'openrouter', efforts: ['minimal']},
      {id: 'same', provider: 'openai', efforts: ['none', 'xhigh']}
    ]}]);
  const levels = () => f.effort.children[0].children.filter(n => n.cls.split(/\s+/).includes('ns-jog-dot')).map(n => n.attrs['data-effort']);
  f.pickModel('openai same');
  assert.deepEqual(levels(), ['', 'none', 'xhigh']);
  f.pickEffort('xhigh');
  f.pickModel('same');
  assert.deepEqual(levels(), ['', 'minimal', 'xhigh']);
  assert.equal(f.p.effort, 'xhigh');
  f.pickEffort('');
  assert.equal(f.p.effort, '');
  const rows = f.newRows('werk', {model: 'same', provider: 'openai', effort: 'max'});
  assert.deepEqual(rows.effort.children.map(n => n.value), ['', 'none', 'xhigh', 'max']);
  assert.equal(rows.effort.value, 'max');
}

// Held provider-qualified values survive an empty catalog on the leadRows
// model button and still split into provider + model for submission.
{
  const f = fixture(null, [{ harness: 'werk', lead: true, available: true,
    model_providers: ['openai', 'openrouter'], models: [] }]);
  const seen = [];
  const rows = f.newRows('werk', { model: 'openai same', provider: 'openai', effort: '' }, {
    keep: true, changed: sel => seen.push(sel.value)
  });
  assert.equal(rows.model.tag, 'button', 'leadRows model control is the shared picker button');
  assert.equal(rows.model.value, 'openai same', 'held value is preserved without catalog choices');
  assert.equal(rows.model.disabled, false, 'held value keeps the model button enabled');
  assert.equal(rows.model.textContent, 'same', 'button text is the plain primary label');
  assert.match(rows.model.title, /openai/);
  rows.model.click();
  const popup = rows.model.ownerDocument.body.querySelector('.ws-model-pop');
  assert.ok(popup, 'clicking the model button opens the shared picker popup');
  const options = popup.querySelectorAll('.ws-model-option[role="option"]');
  const held = options.find(o => o.dataset.value === 'openai same');
  assert.ok(held, 'held provider-qualified row is offered even with empty choices');
  assert.equal(held.querySelector('.ws-model-check').textContent, '✓');
  assert.match(held.querySelector('.ws-model-secondary').textContent, /openai/);
  const submitted = f.ctx.leadModelPick(rows.model.value);
  assert.deepEqual(JSON.parse(JSON.stringify(submitted)), { provider: 'openai', model: 'same' });
  assert.deepEqual(seen, [], 'held value remains selected without a spurious change');

  const legacy = f.newRows('werk', { model: 'same', provider: 'openai', effort: '' });
  assert.equal(legacy.model.tag, 'button');
  assert.equal(legacy.model.value, 'same');
  assert.equal(legacy.model.disabled, true, 'legacy rows without keep disable an empty catalog');
  assert.match(legacy.model.title, /openai/);
}

function tierFixture({ tiers = [], badgeResp = { badges: {}, tier_badges: {} }, badgeMod = require('../../../frontend/src/bundle-badge.ts'), harnesses = null, disabledHarnesses = [] } = {}) {
  const nodes = [], events = [], requests = [], fetchCalls = [], importEvents = [];
  let curBadgeResp = badgeResp;
  const defaultHarnesses = harnesses || [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high', 'low'] },
    { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }, { id: 'o3' }], efforts: ['high', 'low'] },
    { harness: 'agy', lead: true, available: true, models: [{ id: 'gemini' }], efforts: ['high'] }
  ];
  const doc = makeDoc();
  doc.dispatchEvent = ev => {
    importEvents.push(ev);
    for (const fn of (doc.listeners[ev.type] || []).slice()) fn(Object.assign({ target: doc, preventDefault() {}, stopPropagation() {} }, ev));
    return true;
  };
  const scheduler = makeScheduler();
  const win = Object.assign(badgeMod ? { WsBundleBadge: badgeMod } : {}, {
    addEventListener() {}, removeEventListener() {},
    MutationObserver: class { observe() {} disconnect() {} },
    fetch: (url) => {
      if (String(url) === '/api/ext/chat/plugins') return Promise.resolve(makeResponse(200, { plugins: [] }));
      if (String(url) === '/api/http-auth/slots') return Promise.resolve(makeResponse(404, { error: 'not_found' }));
      fetchCalls.push(url);
      return Promise.resolve({ ok: true, json: () => Promise.resolve(curBadgeResp) });
    },
    wsLayoutScheduler: scheduler, wsReadPhase: scheduler.readPhase, wsWritePhase: scheduler.writePhase
  });
  function mk(tag, cls, text) {
    const n = new LeadNode(tag, cls || '', text == null ? '' : text);
    n.ownerDocument = doc;
    n.focus = function () { events.push('focus'); doc.activeElement = n; };
    n.blur = function () {};
    nodes.push(n);
    return n;
  }
  let active, seq = 0;
  const ctx = vm.createContext({
    mk, wsT: (k, ...a) => k + (a.length ? ':' + a.join(',') : ''), rpPop: () => mk('div'), rpBtn: (cls, text) => mk('button', cls, text),
    supChoices: { harnesses: defaultHarnesses, tiers, disabled_harnesses: disabledHarnesses },
    rp: { get P() { return active; } },
    rpId: () => 'row-' + ++seq,
    tkFetch: (route, options, cb) => { assert.equal(route, '/support/choices'); cb(200, { harnesses: defaultHarnesses, tiers }); },
    fetch: (url) => {
      if (String(url) === '/api/ext/chat/plugins') return Promise.resolve(makeResponse(200, { plugins: [] }));
      if (String(url) === '/api/http-auth/slots') return Promise.resolve(makeResponse(404, { error: 'not_found' }));
      fetchCalls.push(url);
      return Promise.resolve({ ok: true, json: () => Promise.resolve(curBadgeResp) });
    },
    window: win, Node: LeadNode, Element: LeadNode, AbortController: globalThis.AbortController, AbortSignal: globalThis.AbortSignal,
    structuredClone: globalThis.structuredClone, wsReadPhase: scheduler.readPhase, wsWritePhase: scheduler.writePhase,
    wsLayoutScheduler: scheduler,
    lmenuLayerSet() {}, lmenuLayerDrop() {},
    sessionStorage: { setItem() {} },
    railOpen() {}, railPopPlace() {}, notifAsk() {}, gIcon: () => mk('svg'),
    rpLive: (p, gen) => active === p && p.gen === gen,
    railPopClose() { active.el.hidden = true; active = null; },
    saveDraft() {}, go() {}, toast() {}, leadErr: (st, text) => text || 'HTTP ' + st,
    railPost: (route, body, done, timeout) => requests.push({ route, body, done, timeout })
  });
  installPicker(ctx, doc);
  vm.runInContext(rail, ctx);
  ctx.WsRail = ctx.window.WsRail;
  installBridge(ctx);
  vm.runInContext(source.match(/\n  function supHarness\(name\) \{[\s\S]*?\n  \}\n/)[0] + tierPickerSrc + maker[0], ctx);
  const p = active = ctx.rpLeadMake();
  p.open('/repo', 'repo', mk('button'));
  p.el.hidden = false;
  const tierInput = nodes.find(n => n.attrs['data-tier-picker']);
  const tierList = tierInput.parentNode.parentNode.children[1];
  const harnessGroup = nodes.find(n => n.listeners.click && n.attrs['aria-label'] === 'js.sup.harness');
  const model = nodes.find(n => n.attrs['data-model-input']);
  const effort = nodes.find(n => n.attrs['data-effort-knob']);
  const start = nodes.find(n => n.cls.includes('ns-cta') && n.tag === 'button');
  const importBtn = nodes.find(n => n.attrs['data-claude-import-trigger']);
  return {
    p, ctx, tierInput, tierList, start, importBtn, requests, fetchCalls, importEvents,
    setBadgeResp(next) { curBadgeResp = next; },
    async flush() { await new Promise(r => setImmediate(r)); await new Promise(r => setImmediate(r)); },
    openTierList() { tierInput.listeners.focus(); },
    tierItem(val) { return tierList.children.find(li => li.attrs['data-val'] === val); },
    pickTier(val) {
      this.openTierList();
      const li = this.tierItem(val);
      assert.ok(li, 'tier item exists: ' + val);
      li.listeners.mousedown({ preventDefault() {} });
    },
    pickHarness(key) {
      const b = harnessGroup.children.find(n => n.attrs['data-harness'] === key);
      assert.ok(b, 'harness button exists: ' + key);
      harnessGroup.listeners.click({ target: { closest: () => b } });
    },
    pickModel(val) { model.value = val; model.listeners.input(); },
    pickEffort(val) {
      const dots = effort.children[0].children.filter(d => d.cls.split(/\s+/).includes('ns-jog-dot'));
      const idx = dots.findIndex(d => d.attrs['data-effort'] === val);
      assert.ok(idx >= 0, 'effort dot exists: ' + val);
      effort.listeners.keydown({ key: 'Home', preventDefault() {} });
      for (let i = 0; i < idx; i++) effort.listeners.keydown({ key: 'ArrowRight', preventDefault() {} });
    }
  };
}

test('tier picker renders 6-case partial badges (text-only, color-only), native fallback, and transitions with single GET per open', async () => {
  const f = tierFixture({
    tiers: [
      { name: 'review-small', bundle: 'review', tier_bundle_tier: 'small', harness: 'codex', model: 'gpt-5', effort: 'high' },
      { name: 'review-med', bundle: 'review', tier_bundle_tier: 'medium', harness: 'claude', model: 'opus', effort: 'high' },
      { name: 'review-large', bundle: 'review', tier_bundle_tier: 'large', harness: 'agy', model: 'gemini', effort: 'high' },
      { name: 'legacy-tier', bundle: 'legacy-b', harness: 'claude', model: 'opus', effort: 'high' },
      { name: 'tieronly-small', bundle: 'tieronly', tier_bundle_tier: 'small', harness: 'codex', model: 'gpt-5', effort: 'high' },
      { name: 'tieronly-med', bundle: 'tieronly', tier_bundle_tier: 'medium', harness: 'claude', model: 'opus', effort: 'high' },
      { name: 'tieronly-large', bundle: 'tieronly', tier_bundle_tier: 'large', harness: 'agy', model: 'gemini', effort: 'high' }
    ],
    badgeResp: {
      badges: { review: { text: 'RV', color: '#2457c5' }, 'legacy-b': { text: 'LB', color: '#1d7348' } },
      tier_badges: {
        review: { small: { mode: 'custom', text: 'RS', color: '#c0262d' }, medium: { mode: 'harness' } },
        tieronly: { small: { mode: 'custom', color: '#e0f2fe' }, medium: { mode: 'harness' } }
      }
    }
  });
  await f.flush();
  assert.deepEqual(f.fetchCalls, ['/api/config/tier-routing?scope=global']);

  f.openTierList();
  // Repeated renders/opens within the same modal open do not refetch.
  assert.equal(f.fetchCalls.length, 1);

  const smHb = f.tierItem('review-small').children.find(c => c.cls.includes('hb'));
  assert.equal(smHb.getAttribute('data-h'), 'codex');
  assert.equal(smHb.getAttribute('data-tier-bundle'), 'review');
  assert.equal(smHb.getAttribute('data-tier-bundle-tier'), 'small');
  assert.equal(smHb.getAttribute('data-hb-text'), 'RV', 'custom per-tier color keeps bundle text and ignores legacy tier text');
  assert.equal(smHb.getAttribute('data-hb-bg'), '1');
  assert.equal(smHb.style.getPropertyValue('--hb-bg'), '#c0262d');
  assert.equal(smHb.style.getPropertyValue('--hb-fg'), '#ffffff');

  const mdHb = f.tierItem('review-med').children.find(c => c.cls.includes('hb'));
  assert.equal(mdHb.getAttribute('data-h'), 'claude');
  assert.equal(mdHb.getAttribute('data-tier-bundle'), 'review', 'set bundle + harness mode keeps bundle text without custom bg');
  assert.equal(mdHb.getAttribute('data-tier-bundle-tier'), 'medium');
  assert.equal(mdHb.getAttribute('data-hb-text'), 'RV');
  assert.equal(mdHb.getAttribute('data-hb-bg'), null);
  assert.equal(mdHb.style.getPropertyValue('--hb-bg'), '');
  assert.equal(mdHb.style.getPropertyValue('--hb-fg'), '');
  assert.equal(mdHb.getAttribute('title'), 'js.hb.bundle.title:review,claude');

  const lgHb = f.tierItem('review-large').children.find(c => c.cls.includes('hb'));
  assert.equal(lgHb.getAttribute('data-h'), 'agy');
  assert.equal(lgHb.getAttribute('data-tier-bundle'), 'review');
  assert.equal(lgHb.getAttribute('data-tier-bundle-tier'), 'large');
  assert.equal(lgHb.getAttribute('data-hb-text'), 'RV');
  assert.equal(lgHb.getAttribute('data-hb-bg'), '1');
  assert.equal(lgHb.style.getPropertyValue('--hb-bg'), '#2457c5');
  assert.equal(lgHb.style.getPropertyValue('--hb-fg'), '#ffffff');

  const legHb = f.tierItem('legacy-tier').children.find(c => c.cls.includes('hb'));
  assert.equal(legHb.getAttribute('data-h'), 'claude');
  assert.equal(legHb.getAttribute('data-tier-bundle'), 'legacy-b');
  assert.equal(legHb.getAttribute('data-tier-bundle-tier'), null);
  assert.equal(legHb.getAttribute('data-hb-text'), 'LB');
  assert.equal(legHb.getAttribute('data-hb-bg'), '1');
  assert.equal(legHb.style.getPropertyValue('--hb-bg'), '#1d7348');

  const toSmHb = f.tierItem('tieronly-small').children.find(c => c.cls.includes('hb'));
  assert.equal(toSmHb.getAttribute('data-h'), 'codex');
  assert.equal(toSmHb.getAttribute('data-tier-bundle'), 'tieronly');
  assert.equal(toSmHb.getAttribute('data-tier-bundle-tier'), 'small');
  assert.equal(toSmHb.getAttribute('data-hb-text'), null, 'unset bundle + custom mode renders color-only with native glyph');
  assert.equal(toSmHb.getAttribute('data-hb-bg'), '1');
  assert.equal(toSmHb.style.getPropertyValue('--hb-bg'), '#e0f2fe');
  assert.equal(toSmHb.style.getPropertyValue('--hb-fg'), '#000000');
  assert.equal(toSmHb.getAttribute('title'), 'js.hb.bundle.title:tieronly,codex');

  const toMdHb = f.tierItem('tieronly-med').children.find(c => c.cls.includes('hb'));
  assert.equal(toMdHb.getAttribute('data-h'), 'claude');
  assert.equal(toMdHb.getAttribute('data-tier-bundle'), null, 'unset bundle + harness mode renders native span without bundle slug');
  assert.equal(toMdHb.getAttribute('data-tier-bundle-tier'), null);
  assert.equal(toMdHb.getAttribute('data-hb-text'), null);
  assert.equal(toMdHb.getAttribute('data-hb-bg'), null);
  assert.equal(toMdHb.style.getPropertyValue('--hb-bg'), '');
  assert.equal(toMdHb.style.getPropertyValue('--hb-fg'), '');
  assert.equal(toMdHb.getAttribute('title'), 'claude');

  assert.equal(f.tierItem('tieronly-large').children.find(c => c.cls.includes('hb')), undefined, 'unset bundle + inherit renders no badge span');

  // Re-opening the modal resets and fetches fresh badges once, reflecting partial transitions and native clearing.
  f.setBadgeResp({
    badges: { review: { text: 'RV', color: '#2457c5' } },
    tier_badges: { review: { small: { mode: 'harness' } } }
  });
  f.p.open('/repo', 'repo', { getAttribute: () => '' });
  await f.flush();
  assert.equal(f.fetchCalls.length, 2);
  f.openTierList();
  const smTextOnly = f.tierItem('review-small').children.find(c => c.cls.includes('hb'));
  assert.equal(smTextOnly.getAttribute('data-hb-text'), 'RV');
  assert.equal(smTextOnly.getAttribute('data-hb-bg'), null);
  assert.equal(smTextOnly.style.getPropertyValue('--hb-bg'), '');

  f.setBadgeResp({
    badges: {},
    tier_badges: { review: { small: { mode: 'custom', color: '#e0f2fe' } } }
  });
  f.p.open('/repo', 'repo', { getAttribute: () => '' });
  await f.flush();
  f.openTierList();
  const smColorOnly = f.tierItem('review-small').children.find(c => c.cls.includes('hb'));
  assert.equal(smColorOnly.getAttribute('data-hb-text'), null);
  assert.equal(smColorOnly.getAttribute('data-hb-bg'), '1');
  assert.equal(smColorOnly.style.getPropertyValue('--hb-bg'), '#e0f2fe');
  assert.equal(smColorOnly.style.getPropertyValue('--hb-fg'), '#000000');

  f.setBadgeResp({
    badges: {},
    tier_badges: { review: { small: { mode: 'harness' } } }
  });
  f.p.open('/repo', 'repo', { getAttribute: () => '' });
  await f.flush();
  f.openTierList();
  const smNative = f.tierItem('review-small').children.find(c => c.cls.includes('hb'));
  assert.equal(smNative.getAttribute('data-h'), 'codex');
  assert.equal(smNative.getAttribute('data-tier-bundle'), null);
  assert.equal(smNative.getAttribute('data-hb-text'), null);
  assert.equal(smNative.getAttribute('data-hb-bg'), null);
  assert.equal(smNative.getAttribute('title'), 'codex');

  f.setBadgeResp({ badges: {}, tier_badges: {} });
  f.p.open('/repo', 'repo', { getAttribute: () => '' });
  await f.flush();
  f.openTierList();
  assert.equal(f.tierItem('review-small').children.find(c => c.cls.includes('hb')), undefined);
});

test('exact tier submit sends tier_bundle + tier_bundle_tier; manual override and legacy omit them', async () => {
  const tiers = [
    { name: 'review-small', bundle: 'review', tier_bundle_tier: 'small', harness: 'codex', model: 'gpt-5', effort: 'high' },
    { name: 'legacy-tier', bundle: 'legacy-b', harness: 'claude', model: 'opus', effort: 'high' }
  ];

  // Exact match submits tier_bundle + tier_bundle_tier on both /agents/leads and Claude import launch.
  const f1 = tierFixture({ tiers });
  await f1.flush();
  f1.pickTier('review-small');
  f1.importBtn.listeners.click();
  assert.equal(f1.importEvents.length, 1);
  assert.equal(f1.importEvents[0].detail.launch.tier_bundle, 'review');
  assert.equal(f1.importEvents[0].detail.launch.tier_bundle_tier, 'small');
  f1.start.listeners.click();
  assert.equal(f1.requests[0].body.harness, 'codex');
  assert.equal(f1.requests[0].body.model, 'gpt-5');
  assert.equal(f1.requests[0].body.effort, 'high');
  assert.equal(f1.requests[0].body.tier_bundle, 'review');
  assert.equal(f1.requests[0].body.tier_bundle_tier, 'small');

  // Legacy tier without tier_bundle_tier submits bare tier_bundle only.
  const f2 = tierFixture({ tiers });
  await f2.flush();
  f2.pickTier('legacy-tier');
  f2.importBtn.listeners.click();
  assert.equal(f2.importEvents[0].detail.launch.tier_bundle, 'legacy-b');
  assert.equal(Object.hasOwn(f2.importEvents[0].detail.launch, 'tier_bundle_tier'), false);
  f2.start.listeners.click();
  assert.equal(f2.requests[0].body.tier_bundle, 'legacy-b');
  assert.equal(Object.hasOwn(f2.requests[0].body, 'tier_bundle_tier'), false);

  // Manual model, effort, or harness override drops both tier_bundle and tier_bundle_tier.
  for (const mutate of [
    f => f.pickModel('o3'),
    f => f.pickEffort('low'),
    f => f.pickHarness('claude')
  ]) {
    const f3 = tierFixture({ tiers });
    await f3.flush();
    f3.pickTier('review-small');
    mutate(f3);
    assert.equal(f3.tierInput.value, '');
    f3.start.listeners.click();
    assert.equal(Object.hasOwn(f3.requests[0].body, 'tier_bundle'), false);
    assert.equal(Object.hasOwn(f3.requests[0].body, 'tier_bundle_tier'), false);
  }

  // Direct leadBody guard refuses non-bare slugs and mismatched fields.
  const nonBare = f1.ctx.WsRail.leadBody('/repo', {
    harness: 'codex', model: 'gpt-5', effort: 'high',
    tier_bundle: 'review:small', tier_bundle_tier: 'small', tier_resolution: tiers[0]
  });
  assert.equal(nonBare.tier_bundle, 'review:small');
  assert.equal(Object.hasOwn(nonBare, 'tier_bundle_tier'), false);
});

test('tier picker falls back cleanly with legacy WsBundleBadge or missing module', async () => {
  const tiers = [
    { name: 'review-small', bundle: 'review', tier_bundle_tier: 'small', harness: 'codex', model: 'gpt-5', effort: 'high' }
  ];
  const fullBB = require('../../../frontend/src/bundle-badge.ts');
  const legacyBB = { read: fullBB.read, resolve: fullBB.resolve, apply: fullBB.apply, clear: fullBB.clear };
  const fLegacy = tierFixture({
    tiers,
    badgeMod: legacyBB,
    badgeResp: {
      badges: { review: { text: 'RV', color: '#2457c5' } },
      tier_badges: { review: { small: { mode: 'harness' } } }
    }
  });
  await fLegacy.flush();
  fLegacy.openTierList();
  const hb = fLegacy.tierItem('review-small').children.find(c => c.cls.includes('hb'));
  assert.equal(hb.getAttribute('data-tier-bundle'), 'review');
  assert.equal(hb.getAttribute('data-hb-text'), 'RV');
  assert.equal(hb.getAttribute('data-hb-bg'), '1');
  assert.equal(hb.style.getPropertyValue('--hb-bg'), '#2457c5');

  const fNone = tierFixture({ tiers, badgeMod: null });
  await fNone.flush();
  assert.deepEqual(fNone.fetchCalls, []);
  fNone.openTierList();
  assert.equal(fNone.tierItem('review-small').children.find(c => c.cls.includes('hb')), undefined);
});

function modelMetadataWarningFixture({ lang = 'en', isChild = false, rid = isChild ? 'worker-1' : 'lead-1' } = {}) {
  const fs = require('node:fs');
  const path = require('node:path');
  const tablePath = path.resolve(__dirname, '../../wsi18n/tables', lang + '.json');
  const table = JSON.parse(fs.readFileSync(tablePath, 'utf8'));
  const wsT = (k, ...args) => {
    let s = table[k] || k;
    args.forEach((v, i) => { s = s.replaceAll('{' + i + '}', String(v)); });
    return s;
  };
  function el(tag, cls, text) {
    const classes = new Set((cls || '').split(' ').filter(Boolean));
    const n = {
      tag,
      tagName: tag.toUpperCase(),
      cls: cls || '',
      className: cls || '',
      hidden: false,
      disabled: false,
      title: '',
      value: '',
      attrs: {},
      children: [],
      listeners: {},
      style: {},
      parentNode: null,
      appendChild(child) {
        if (child.parentNode) child.parentNode.removeChild(child);
        child.parentNode = this;
        this.children.push(child);
        return child;
      },
      insertBefore(child, before) {
        if (child.parentNode) child.parentNode.removeChild(child);
        const idx = before ? this.children.indexOf(before) : -1;
        if (idx >= 0) this.children.splice(idx, 0, child);
        else this.children.push(child);
        child.parentNode = this;
        return child;
      },
      removeChild(child) {
        const idx = this.children.indexOf(child);
        if (idx >= 0) this.children.splice(idx, 1);
        child.parentNode = null;
      },
      remove() {
        if (this.parentNode) this.parentNode.removeChild(this);
      },
      setAttribute(k, v) { this.attrs[k] = String(v); },
      getAttribute(k) { return Object.hasOwn(this.attrs, k) ? this.attrs[k] : null; },
      hasAttribute(k) { return Object.hasOwn(this.attrs, k); },
      removeAttribute(k) { delete this.attrs[k]; },
      toggleAttribute(k, on) { if (on) this.attrs[k] = ''; else delete this.attrs[k]; },
      addEventListener(k, fn) { this.listeners[k] = fn; },
      querySelector(sel) {
        const check = node => {
          if (sel.startsWith('.')) return node.classList.contains(sel.slice(1));
          return false;
        };
        for (const c of this.children) {
          if (check(c)) return c;
          const nested = c.querySelector(sel);
          if (nested) return nested;
        }
        return null;
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = node => {
          for (const c of node.children) {
            if (sel === 'button' && c.tag === 'button') out.push(c);
            walk(c);
          }
        };
        walk(this);
        return out;
      },
      classList: {
        toggle(k, on) {
          const next = on === undefined ? !classes.has(k) : !!on;
          if (next) classes.add(k); else classes.delete(k);
          n.className = n.cls = [...classes].join(' ');
        },
        add(k) { classes.add(k); n.className = n.cls = [...classes].join(' '); },
        remove(k) { classes.delete(k); n.className = n.cls = [...classes].join(' '); },
        contains(k) { return classes.has(k); }
      }
    };
    Object.defineProperty(n, 'textContent', {
      get() {
        if (this.children.length) return this.children.map(c => c.textContent).join('');
        return this._text || '';
      },
      set(v) {
        this._text = v == null ? '' : String(v);
        this.children.forEach(c => { c.parentNode = null; });
        this.children = [];
      }
    });
    Object.defineProperty(n, 'childNodes', { get() { return this.children; } });
    Object.defineProperty(n, 'firstElementChild', { get() { return this.children[0] || null; } });
    Object.defineProperty(n, 'nextSibling', {
      get() {
        if (!this.parentNode) return null;
        const i = this.parentNode.children.indexOf(this);
        return i >= 0 ? (this.parentNode.children[i + 1] || null) : null;
      }
    });
    n.textContent = text || '';
    return n;
  }

  const convo = el('div', 'convo');
  const entries = convo.appendChild(el('div', 'centries'));
  const mmwbox = convo.appendChild(el('div', 'mmwbox')); mmwbox.hidden = true;
  const qcbox = convo.appendChild(el('div', 'qcbox')); qcbox.hidden = true;
  const apbox = convo.appendChild(el('div', 'apbox')); apbox.hidden = true;
  const rootEl = el('html');
  rootEl.setAttribute('data-hosted', '1');
  if (isChild) rootEl.setAttribute('data-child', '1');

  const resets = [], fetches = [], posts = [], pinCalls = [];
  let epoch = 1, isPinned = true;
  const doc = {
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() { return true; },
    querySelector: () => null,
    querySelectorAll: () => []
  };
  const win = { fetch: true, addEventListener() {}, removeEventListener() {}, parent: null };
  win.parent = win;
  const ctx = vm.createContext({
    mode: 'live',
    framed: false,
    compact: false,
    rid,
    root: rootEl,
    doc,
    document: doc,
    window: win,
    location: { origin: 'http://127.0.0.1:8080' },
    convo,
    rp: { P: null, kind: '' },
    leadActions: new Set(),
    harnessSwitchingIds: new Set(),
    boardSwapGen: 0,
    sessionEpoch: 1,
    boardReleaseFrame: 0,
    swapDotFrame: 0,
    boardReleaseTimer: 0,
    swapDotTimer: 0,
    boardReturnTimer: 0,
    sessionResetHooks: resets,
    wsI18n: { lang },
    wsT,
    wsTn: k => k,
    $: id => ({ convo, mmwbox, qcbox, apbox }[id] || null),
    q: () => [],
    mk: (tag, cls, text) => el(tag, cls, text),
    gIcon: name => { const s = el('svg', 'i'); s.setAttribute('data-icon', name); return s; },
    luIcon: name => { const s = el('svg', 'i li'); s.setAttribute('data-icon', name); return s; },
    rpBtn: (cls, text) => el('button', cls, text),
    WsRail: { handedNotice: () => null, approvalText: () => '' },
    hostedHarnessAdapter: () => ({
      models: () => [], efforts: () => [], gates: () => ({}),
      selection: () => ({}), targets: () => [], load() {}, commit() {}, apply() {}
    }),
    harnessPopoverDraw() {},
    harnessPopoverClose() {},
    harnessPopoverPlace() {},
    railPopSync() {},
    railPopClose() {},
    fmtTimes() {},
    notifAsk() {},
    toast() {},
    leadWorking: () => false,
    pinned: () => isPinned,
    queuePinConvo: () => pinCalls.push('queue'),
    pinConvo: () => pinCalls.push('pin'),
    sessionCurrent: () => { const myEpoch = epoch; return () => myEpoch === epoch; },
    onSessionReset: fn => resets.push(fn),
    onSessionBoot() {},
    sessionDispose() {},
    sessionRun: hooks => hooks.forEach(fn => fn()),
    resetBoardCards() {},
    BoardViewport: { reset() {} },
    region: () => null,
    tkFetch(url, opts, done) { fetches.push({ url, opts, done }); },
    railPost(url, body, done) { posts.push({ url, body, done }); },
    clearTimeout() {},
    CustomEvent: class { constructor(type) { this.type = type; } }
  });
  const permSrc = readAssetSource('wsdashboard', 'dashboard-lead-permissions.js');
  const permHeadEnd = permSrc.indexOf('\n', permSrc.indexOf('  var lead = ')) + 1;
  vm.runInContext(permSrc.slice(0, permHeadEnd), ctx);
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-leads.js'), ctx);
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-session-reset.js'), ctx);
  return {
    ctx, mmwbox, qcbox, apbox, entries, fetches, posts, pinCalls,
    resetSession() { epoch++; ctx.resetSession(); },
    setPinned(v) { isPinned = v; },
    setLang(next) {
      const nextTable = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../wsi18n/tables', next + '.json'), 'utf8'));
      ctx.wsI18n.lang = next;
      ctx.wsT = (k, ...args) => {
        let s = nextTable[k] || k;
        args.forEach((v, i) => { s = s.replaceAll('{' + i + '}', String(v)); });
        return s;
      };
    }
  };
}

test('dashboard template, scroll watcher, reset, and CSS wire mmwbox cleanly', () => {
  const tmpl = readAssetSource('wsdashboard', 'dashboard.tmpl');
  assert.match(tmpl, /\{\{if \.Hosted\}\}<div class="mmwbox" id="mmwbox" hidden><\/div><div class="qcbox" id="qcbox" hidden><\/div>/);
  const scrollSrc = readAssetSource('wsdashboard', 'dashboard-convo-scroll.js');
  assert.match(scrollSrc, /new Set\(\[convo,\s*deps\.\$\("mmwbox"\),\s*deps\.\$\("qcbox"\),\s*deps\.\$\("apbox"\)\]\)/);
  const css = readAssetSource('wsdashboard', 'dashboard-rail-leads.css');
  assert.ok(Buffer.byteLength(css, 'utf8') < 40960, 'dashboard-rail-leads.css must stay under 40960 bytes');
  assert.match(css, /\.mmwrow\b[^}]*--wb-warn/);
  assert.equal(/\.mmw[a-z-]*\b[^}]*--wb-fail/.test(css), false, 'model metadata warning must not use failure tone');
});

test('model metadata warning renders, deduplicates, updates, and clears for both hosted lead and hosted worker', () => {
  for (const isChild of [false, true]) {
    const rid = isChild ? 'worker-abc' : 'lead-xyz';
    const f = modelMetadataWarningFixture({ lang: 'en', isChild, rid });
    f.ctx.leadFetch();
    assert.equal(f.fetches.length, 1);
    assert.equal(f.fetches[0].url, '/agents/' + rid);

    // 1. Provisional warning arrives over /agents/<id>.
    f.fetches[0].done(200, {
      id: rid,
      lead: !isChild,
      is_child: isChild,
      status: 'running',
      can_control: !isChild,
      model_metadata_warning: {
        model: 'openrouter/deepseek/deepseek-v4.1-flash-1214',
        source: 'provisional',
        contextWindow: 128000,
        maxTokens: 8192,
        pricingKnown: false
      }
    });
    assert.equal(f.mmwbox.hidden, false);
    assert.equal(f.mmwbox.children.length, 1);
    assert.equal(f.qcbox.hidden, true, 'warning row stays separated from quota box');
    assert.equal(f.apbox.hidden, true, 'warning row stays separated from approval box');
    assert.equal(f.entries.children.length, 0, 'warning row is never appended as a historical transcript row');
    assert.equal(f.posts.length, 0, 'warning renders with zero steer/mail/action posts');

    const firstRow = f.mmwbox.children[0];
    assert.equal(firstRow.getAttribute('role'), 'status');
    assert.equal(firstRow.getAttribute('aria-live'), 'polite');
    assert.equal(firstRow.getAttribute('data-mmw-source'), 'provisional');
    assert.equal(firstRow.querySelectorAll('button').length, 0, 'nonfatal warning row has no action buttons');
    assert.equal(firstRow.querySelector('.mmwtitle').textContent, 'Provisional model limits');
    assert.equal(firstRow.querySelector('.mmwmodel').textContent, 'openrouter/deepseek/deepseek-v4.1-flash-1214');
    assert.equal(firstRow.querySelector('.mmwprice').textContent, 'Pricing unknown');
    assert.ok(firstRow.querySelector('.mmwdesc').textContent.includes('128,000'));
    assert.ok(firstRow.querySelector('.mmwdesc').textContent.includes('8,192'));
    assert.ok(f.pinCalls.length >= 1, 'pinned conversation scrolls to keep bottom in view');
    const pinsBeforeDedup = f.pinCalls.length;

    // 2. Repeated identical leadDraw calls deduplicate without recreating the DOM row.
    f.ctx.leadDraw();
    assert.equal(f.mmwbox.children.length, 1);
    assert.equal(f.mmwbox.children[0], firstRow);
    assert.equal(f.pinCalls.length, pinsBeforeDedup + 1, 'dedup skips extra warning pin call');

    // 3. Updating from provisional to stale replaces the single row in place.
    f.ctx.lead.st = {
      id: rid,
      lead: !isChild,
      is_child: isChild,
      status: 'idle',
      can_control: !isChild,
      model_metadata_warning: {
        model: 'openrouter/deepseek/deepseek-v4.1-flash-1214',
        source: 'stale',
        contextWindow: 1000000,
        maxTokens: 65536,
        pricingKnown: true
      }
    };
    f.ctx.leadDraw();
    assert.equal(f.mmwbox.hidden, false);
    assert.equal(f.mmwbox.children.length, 1);
    const secondRow = f.mmwbox.children[0];
    assert.notEqual(secondRow, firstRow);
    assert.equal(secondRow.getAttribute('data-mmw-source'), 'stale');
    assert.equal(secondRow.querySelector('.mmwtitle').textContent, 'Cached model limits (stale)');
    assert.equal(secondRow.querySelector('.mmwprice').textContent, 'Cached pricing');
    assert.ok(secondRow.querySelector('.mmwdesc').textContent.includes('1,000,000'));
    assert.ok(secondRow.querySelector('.mmwdesc').textContent.includes('65,536'));

    // 4. Authoritative recovery (omitted model_metadata_warning) clears and hides the row.
    f.ctx.lead.st = { id: rid, lead: !isChild, is_child: isChild, status: 'idle', can_control: !isChild };
    f.ctx.leadDraw();
    assert.equal(f.mmwbox.hidden, true);
    assert.equal(f.mmwbox.children.length, 0);

    // 5. Reappearing warning after recovery renders again cleanly.
    f.ctx.lead.st.model_metadata_warning = {
      model: 'openrouter/vendor/other',
      source: 'provisional',
      contextWindow: 128000,
      maxTokens: 8192,
      pricingKnown: false
    };
    f.ctx.leadDraw();
    assert.equal(f.mmwbox.hidden, false);
    assert.equal(f.mmwbox.children.length, 1);

    // 6. Session switch / teardown clears the row and resets deduplication state.
    f.resetSession();
    assert.equal(f.mmwbox.hidden, true);
    assert.equal(f.mmwbox.children.length, 0);
    assert.equal(f.ctx.lead.st, null);

    // 7. Closed / handed_off / 404 clears any warning.
    f.ctx.lead.st = {
      id: rid,
      lead: !isChild,
      is_child: isChild,
      status: 'running',
      model_metadata_warning: {
        model: 'openrouter/vendor/other',
        source: 'provisional',
        contextWindow: 128000,
        maxTokens: 8192,
        pricingKnown: false
      }
    };
    f.ctx.leadDraw();
    assert.equal(f.mmwbox.hidden, false);
    f.ctx.lead.st.status = 'closed';
    f.ctx.leadDraw();
    assert.equal(f.mmwbox.hidden, true);
    assert.equal(f.mmwbox.children.length, 0);
  }
});

test('model metadata warning renders localized copy and escapes malicious model IDs safely', () => {
  const f = modelMetadataWarningFixture({ lang: 'ko', isChild: true, rid: 'worker-ko' });
  const maliciousModel = 'openrouter/<img src=x onerror="alert(1)">/<script>evil()</script>';
  f.ctx.lead.st = {
    id: 'worker-ko',
    lead: false,
    is_child: true,
    status: 'running',
    model_metadata_warning: {
      model: maliciousModel,
      source: 'provisional',
      contextWindow: 128000,
      maxTokens: 8192,
      pricingKnown: false
    }
  };
  f.ctx.leadDraw();
  assert.equal(f.mmwbox.hidden, false);
  const row = f.mmwbox.children[0];
  assert.equal(row.querySelector('.mmwtitle').textContent, '임시 모델 제한');
  assert.equal(row.querySelector('.mmwprice').textContent, '요금 정보 없음');
  assert.equal(row.querySelector('.mmwdesc').textContent, '이 모델의 제한을 확인하지 못해 임시로 컨텍스트 128,000토큰 및 최대 출력 8,192토큰 제한을 적용합니다.');
  const modelEl = row.querySelector('.mmwmodel');
  assert.equal(modelEl.textContent, maliciousModel);
  assert.equal(modelEl.children.length, 0, 'malicious model ID must be plain textContent, never parsed as HTML');

  // Locale change updates existing warning without duplicating rows.
  f.setLang('ja');
  f.ctx.lead.st.model_metadata_warning.source = 'stale';
  f.ctx.lead.st.model_metadata_warning.pricingKnown = true;
  f.ctx.leadDraw();
  assert.equal(f.mmwbox.children.length, 1);
  assert.equal(f.mmwbox.children[0].querySelector('.mmwtitle').textContent, 'キャッシュ済みモデル制限 (古い情報)');
  assert.equal(f.mmwbox.children[0].querySelector('.mmwprice').textContent, 'キャッシュ済み料金');
});

test('New Session live account changes hide disabled harnesses, preserve direct Pi alias, and ignore stale choices replies', () => {
  const table = { 'js.hb.disabled.title': '{0} is disabled on this machine.' };
  const translate = (k, ...a) => (table[k] || k).replace(/\{(\d+)\}/g, (m, i) => String(a[Number(i)]));
  const claude = { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'] };
  const piRpc = { harness: 'pi-rpc', lead: true, available: true, models: [{ id: 'pi-m' }], efforts: ['high'], permission_modes: [] };
  const werk = { harness: 'werk', lead: true, available: true, models: [{ id: 'gpt-5' }], efforts: ['high'], permission_modes: [] };
  const f = fixture(null, [claude, piRpc, werk], false, translate, ['werk']);
  const harnessNames = () => f.harnessGroup.children.map(n => n.attrs['data-harness']);
  assert.deepEqual(harnessNames(), ['claude', 'pi-rpc'], 'initial disabled werk is hidden while direct Pi remains');
  f.pick('pi-rpc');
  assert.equal(f.p.harness, 'pi-rpc');
  f.convSw.listeners.click();
  assert.equal(f.convSw.attrs['aria-checked'], 'true');
  const staleReply = f.choiceFetches[0];
  assert(staleReply, 'open started a choices read');
  f.ctx.doc.dispatchEvent({ type: 'ws-account-changed', detail: { disabled_harnesses: ['werk', 'pi-rpc'] } });
  assert.deepEqual(harnessNames(), ['claude'], 'live account change hides both disabled harnesses at once');
  assert.equal(f.p.harness, '', 'disabled selected harness is cleared, not silently rerouted');
  assert.equal(f.convSw.attrs['aria-checked'], 'false', 'a new target must not inherit opt-in grants');
  assert.equal(f.wbSw.attrs['aria-checked'], 'true', 'the whiteboard preference survives');
  assert.equal(f.start.disabled, true);
  assert.equal(f.error.hidden, false);
  assert.equal(f.error.textContent, 'pi-rpc is disabled on this machine.');
  assert.equal(f.choiceFetches.length, 2);
  staleReply(200, { harnesses: [claude, piRpc, werk], disabled_harnesses: [] });
  assert.deepEqual(Array.from(f.ctx.wsDisabledHarnessNames()), ['werk', 'pi-rpc'], 'stale choices reply cannot re-enable harnesses');
  assert.deepEqual(harnessNames(), ['claude']);
  assert.equal(f.p.harness, '');
  f.choiceFetches[1](200, { harnesses: [claude, piRpc, werk], disabled_harnesses: ['werk', 'pi-rpc'] });
  assert.deepEqual(harnessNames(), ['claude']);
  f.ctx.doc.dispatchEvent({ type: 'ws-account-changed', detail: { disabled_harnesses: [] } });
  assert.equal(f.choiceFetches.length, 3);
  f.choiceFetches[2](200, { harnesses: [claude, piRpc, werk], disabled_harnesses: [] });
  assert.deepEqual(harnessNames(), ['claude', 'pi-rpc', 'werk'], 're-enable restores direct Pi and werk');
  f.ctx.wsSetDisabledHarnesses(['werk']);
  assert.equal(f.ctx.wsDisabledHarness('pi'), true, 'historical bare pi follows retired werk');
  assert.equal(f.ctx.wsDisabledHarness('pi-rpc'), false, 'direct Pi alias stays distinct from retired werk');
});

test('New Session named tiers hide disabled harnesses live while direct Pi stays and retired bare pi follows werk', () => {
  const tiers = [
    { name: 'claude-high', harness: 'claude', model: 'opus', effort: 'high' },
    { name: 'pi-direct', harness: 'pi-rpc', model: 'pi-m', effort: 'high' },
    { name: 'werk-tier', harness: 'werk', model: 'gpt-5', effort: 'high' },
    { name: 'retired-pi-tier', harness: 'pi', model: 'old', effort: 'high' }
  ];
  const f = tierFixture({ tiers });
  const values = () => f.tierList.children.filter(li => li.attrs.role === 'option').map(li => li.attrs['data-val']);
  f.openTierList();
  assert.deepEqual(values(), ['', 'claude-high', 'pi-direct', 'werk-tier', 'retired-pi-tier']);
  f.ctx.doc.dispatchEvent({ type: 'ws-account-changed', detail: { disabled_harnesses: ['werk'] } });
  assert.deepEqual(values(), ['', 'claude-high', 'pi-direct'], 'disabled werk and retired bare pi tiers hide; direct Pi tier stays');
  f.ctx.doc.dispatchEvent({ type: 'ws-account-changed', detail: { disabled_harnesses: [] } });
  assert.deepEqual(values(), ['', 'claude-high', 'pi-direct', 'werk-tier', 'retired-pi-tier'], 're-enable restores tiers');
});

test('New Session curl slot grants serialize end to end only for fresh explicit slots', async () => {
  const flush = async () => { for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r)); };
  const curlLead = { harness: 'claude', lead: true, available: true, curl_slots: true, approval_capabilities: {}, models: [{ id: 'opus' }], efforts: ['high'] };
  const slots = [
    { id: 'gh:ci', slot: 'ci', target_url: 'https://api.github.com/', visibility: 'explicit-grant', auth_method: 'bearer' },
    { id: 'or', slot: 'default', target_url: 'https://openrouter.ai/api', visibility: 'default-shared', auth_method: 'bearer', linked_provider: 'openrouter' },
    { id: 'slt_or', slot: 'openrouter', target_url: 'https://openrouter.ai/', visibility: 'explicit-grant', auth_method: 'bearer', linked_provider: 'openrouter' }
  ];
  const slotReads = [];
  function launch() {
    const f = fixture('claude', [curlLead]);
    f.ctx.fetch = (url) => {
      if (String(url) === '/api/ext/chat/plugins') return Promise.resolve(makeResponse(200, { plugins: [] }));
      if (String(url) === '/api/http-auth/slots') { slotReads.push(url); return Promise.resolve(makeResponse(200, { slots })); }
      return Promise.resolve(makeResponse(404, {}));
    };
    f.reopen();
    f.choicesReady();
    return f;
  }
  const trusted = el => el.dispatchEvent({ type: 'click', isTrusted: true });

  const f = launch();
  await flush();
  assert.ok(slotReads.length >= 1, 'the draft reads the owner slot list');
  assert.equal(f.panelHost.querySelector('[data-control="curlAccess"]'), null);
  const sub = f.panelHost.querySelector('.d-sc-curl');
  assert.equal(sub.hidden, false);
  assert.equal(sub.attrs['data-ws-dom-exclude'], '1');
  assert.equal(sub.querySelector('[data-curl-slot="or"]'), null, 'default-shared slots are read-only chips');
  const row = () => f.panelHost.querySelector('[data-curl-slot="gh:ci"]');
  row().click();
  assert.equal(row().attrs['aria-checked'], 'false', 'a synthetic click never grants a slot');
  trusted(row());
  assert.equal(row().attrs['aria-checked'], 'true');
  const linked = () => f.panelHost.querySelector('[data-curl-slot="slt_or"]');
  assert.equal(linked().attrs['aria-checked'], 'false');
  trusted(linked());
  assert.equal(linked().attrs['aria-checked'], 'true');
  f.start.listeners.click();
  await flush();
  f.choicesReady();
  await flush();
  assert.equal(f.requests.length, 1);
  assert.equal(f.requests[0].route, '/agents/leads');
  assert.equal('curl_access' in f.requests[0].body, false);
  assert.equal(slotReads.length, 2, 'launch refreshes the slot list');
  assert.deepEqual(JSON.parse(JSON.stringify(f.requests[0].body.curl_slot_grants)), ['gh:ci', 'slt_or']);

  // Revoking the last grant leaves no slot field on the create request.
  const g = launch();
  await flush();
  const slot = () => g.panelHost.querySelector('[data-curl-slot="gh:ci"]');
  trusted(slot());
  trusted(slot());
  assert.equal(slot().attrs['aria-checked'], 'false');
  g.start.listeners.click();
  await flush();
  g.choicesReady();
  await flush();
  assert.equal(g.requests.length, 1);
  assert.equal('curl_access' in g.requests[0].body, false);
  assert.equal('curl_slot_grants' in g.requests[0].body, false);
});
