const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const src = readAssetSource('wsdashboard', 'dashboard-lead-permissions.js');
const start = src.indexOf('  var subagentClosing = Object.create(null)');
const end = src.indexOf('  // leadChoices reads', start);
assert(start >= 0 && end > start, 'shared close coordinator is present');
const coordinatorSrc = src.slice(start, end);
const railSrc = readAssetSource('wsdashboard', 'dashboard-rail.js');
const swapSrc = railSrc.match(/  var railCloseHash = [\s\S]*?\n  }\n/);
assert.ok(swapSrc, 'rail close reconciliation is present');

function matchesSimple(el, part) {
  if (!el || el.nodeType !== 1) return false;
  let rest = part.trim();
  const nots = [...rest.matchAll(/:not\(([^)]*)\)/g)].map(m => m[1]);
  rest = rest.replace(/:not\([^)]*\)/g, '');
  for (const bad of nots) if (matchesSimple(el, bad)) return false;
  const idm = rest.match(/#([\w-]+)/);
  if (idm) {
    if (el.getAttribute('id') !== idm[1]) return false;
    rest = rest.replace(/#[\w-]+/g, '');
  }
  const tagm = rest.match(/^[a-zA-Z][\w-]*/);
  if (tagm) {
    if (el.tagName !== tagm[0].toUpperCase()) return false;
    rest = rest.replace(/^[a-zA-Z][\w-]*/, '');
  }
  for (const m of rest.matchAll(/\.([\w-]+)/g)) if (!el.classList.contains(m[1])) return false;
  rest = rest.replace(/\.[\w-]+/g, '');
  for (const m of rest.matchAll(/\[([\w-]+)(?:="([^"]*)")?\]/g)) {
    if (!el.hasAttribute(m[1])) return false;
    if (m[2] !== undefined && el.getAttribute(m[1]) !== m[2]) return false;
  }
  return true;
}

function makeEl(tag, cls = '', text = '') {
  const classes = new Set(cls.split(/\s+/).filter(Boolean));
  const attrs = {};
  const listeners = {};
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    parentNode: null,
    children: [],
    disabled: false,
    title: '',
    isConnected: true,
    focused: false,
    _text: text,
    get id() { return attrs.id || ''; },
    set id(v) { attrs.id = String(v); },
    get className() { return [...classes].join(' '); },
    set className(v) { classes.clear(); String(v).split(/\s+/).filter(Boolean).forEach(c => classes.add(c)); },
    classList: {
      add(...xs) { xs.forEach(x => classes.add(x)); },
      remove(...xs) { xs.forEach(x => classes.delete(x)); },
      contains(x) { return classes.has(x); }
    },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return k in attrs ? attrs[k] : null; },
    removeAttribute(k) { delete attrs[k]; },
    hasAttribute(k) { return k in attrs; },
    appendChild(child) { child.parentNode = this; this.children.push(child); return child; },
    remove() {
      if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(c => c !== this);
      this.parentNode = null;
      this.isConnected = false;
    },
    contains(other) { for (let c = other; c; c = c.parentNode) if (c === this) return true; return false; },
    get textContent() { return this.children.length ? this.children.map(c => c.textContent).join('') : this._text; },
    set textContent(v) { this.children = []; this._text = String(v); },
    get firstChild() { return this.children[0] || null; },
    matches(sel) {
      return String(sel).split(',').some(part => {
        const tokens = part.trim().split(/\s+/);
        if (!matchesSimple(this, tokens[tokens.length - 1])) return false;
        let cur = this.parentNode;
        for (let i = tokens.length - 2; i >= 0; i--) {
          while (cur && !matchesSimple(cur, tokens[i])) cur = cur.parentNode;
          if (!cur) return false;
          cur = cur.parentNode;
        }
        return true;
      });
    },
    closest(sel) {
      for (let cur = this; cur; cur = cur.parentNode) if (cur.matches && cur.matches(sel)) return cur;
      return null;
    },
    querySelectorAll(sel) {
      const out = [];
      const visit = node => {
        for (const c of node.children || []) {
          if (c.matches(sel)) out.push(c);
          visit(c);
        }
      };
      visit(this);
      return out;
    },
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
    addEventListener(k, f) { (listeners[k] ||= []).push(f); },
    dispatchEvent(ev) { for (const fn of listeners[ev.type] || []) fn(ev); return true; },
    focus() { this.focused = true; }
  };
  return el;
}

function makeDoc() {
  const doc = {
    body: makeEl('body'),
    listeners: {},
    createElement: tag => makeEl(tag),
    querySelector(sel) { return doc.body.querySelector(sel); },
    querySelectorAll(sel) { return doc.body.querySelectorAll(sel); },
    getElementById(id) { return doc.body.querySelectorAll('[id]').find(el => el.getAttribute('id') === id) || null; },
    addEventListener(k, f) { (doc.listeners[k] ||= []).push(f); },
    dispatchEvent(ev) { for (const fn of doc.listeners[ev.type] || []) fn(ev); return true; }
  };
  return doc;
}

function setup(options = {}) {
  const requests = [], events = [], toasts = [], composerSyncCalls = [];
  const doc = options.document || makeDoc();
  const window = { WsToast: { show: (text, opts) => toasts.push({ text, kind: opts && opts.kind }) } };
  if (options.bridge !== false) {
    window.WsRailClose = {
      request(id, opener, hooks) {
        const call = { id, opener, hooks };
        requests.push(call);
        if (options.onRequest) return options.onRequest(call);
        return Promise.resolve();
      }
    };
  }
  const attrs = new Map(Object.entries(options.attrs || {}));
  if (!attrs.has('data-can-control')) attrs.set('data-can-control', '');
  const root = {
    hasAttribute: name => attrs.has(name),
    removeAttribute: name => attrs.delete(name),
    setAttribute: (name, value) => attrs.set(name, String(value))
  };
  const railEl = makeEl('div', 'rail');
  const head = makeEl('div', 'r-head');
  doc.body.appendChild(railEl);
  const rp = { P: null, kind: '', ws: '' };
  const state = {
    sessionAlive: true,
    leadActions: new Set(),
    lifeBusy: {},
    archBusy: '',
    stopBusy: '',
    lead: { st: null },
    rid: '',
    leadEpoch: 0,
    leadFetchCalls: 0,
    connectCalls: 0,
    drawCalls: 0,
    fetchCalls: 0,
    otherDoc: null,
    shellDoc: null,
    fallbackPopBtn: makeEl('button', 'rc-rail-more'),
    railBtn: makeEl('a', 'rl')
  };
  const ctx = vm.createContext({
    document: doc,
    window,
    Set,
    Map,
    Array,
    Number,
    String,
    Boolean,
    encodeURIComponent,
    Object,
    root,
    leadActions: state.leadActions,
    lifeBusy: state.lifeBusy,
    archBusy: state.archBusy,
    stopBusy: state.stopBusy,
    lead: state.lead,
    rid: state.rid,
    leadEpoch: state.leadEpoch,
    leadFetch: () => state.leadFetchCalls++,
    connect: () => state.connectCalls++,
    shell: false,
    framed: false,
    shOn: null,
    shParentDoc: () => state.otherDoc,
    sessionCurrent: () => () => state.sessionAlive,
    q: (sel, el) => (el || doc).querySelectorAll(sel),
    CSS: { escape: s => String(s).replace(/["\\]/g, '\\$&') },
    region: sel => sel === 'rail' ? railEl : sel === 'head' ? head : null,
    WsRail: {
      refind: (rootEl, spec) => {
        if (!rootEl) return null;
        const rows = rootEl.querySelectorAll('.' + spec.cls);
        return rows.find(r => r.getAttribute(spec.attr) === spec.val) || null;
      }
    },
    rp,
    railPopBtn: () => state.fallbackPopBtn,
    railBtn: state.railBtn,
    composerSync: st => composerSyncCalls.push(st),
    leadGone: st => !st || st.status === 'closed',
    wsT: (k, ...args) => args.length ? k + '(' + args.join(',') + ')' : k,
    CustomEvent: function (type, opts) { this.type = type; this.detail = opts && opts.detail; },
    fetch: url => { state.fetchCalls++; return Promise.reject(new Error('unexpected fetch ' + url)); }
  });
  vm.runInContext(coordinatorSrc, ctx);
  const h = {
    ctx, doc, window, root, railEl, head, rp, state, requests, events, toasts, composerSyncCalls,
    code: {
      subagentClose: (id, label, st, trigger) => vm.runInContext(`subagentClose(${JSON.stringify(id)}, ${JSON.stringify(label)}, ${JSON.stringify(st)}, __trigger)`, Object.assign(ctx, { __trigger: trigger })),
      requestRailClose: (id, opener, eligible) => vm.runInContext('requestRailClose(__id, __opener, __eligible)', Object.assign(ctx, { __id: id, __opener: opener, __eligible: eligible })),
      clearRailClosed: id => vm.runInContext('clearRailClosed(__id)', Object.assign(ctx, { __id: id })),
      markClosed: ids => { const hooks = requests[0].hooks; hooks.markClosed(ids); }
    }
  };
  ctx.__events = events;
  const origDispatch = doc.dispatchEvent.bind(doc);
  doc.dispatchEvent = ev => { events.push(ev); return origDispatch(ev); };
  h.setAttr = (name, present) => present === false ? attrs.delete(name) : attrs.set(name, present === undefined ? '' : String(present));
  return h;
}

const settled = () => new Promise(resolve => setImmediate(resolve));

test('subagentClose routes every state through the shared bridge once with no idle bypass or direct post', async () => {
  for (const st of ['idle', 'done', 'failed', 'thinking', 'tool', 'holding', 'permission', 'running']) {
    const h = setup(), trigger = makeEl('button', 'child-close');
    h.code.subagentClose('a/b', 'Child', st, trigger);
    await settled();
    assert.equal(h.requests.length, 1, st + ' must use the bridge');
    assert.equal(h.requests[0].id, 'a/b');
    assert.equal(h.requests[0].opener, trigger);
    assert.equal(typeof h.requests[0].hooks.guard, 'function');
    assert.equal(typeof h.requests[0].hooks.markClosed, 'function');
    assert.equal(typeof h.requests[0].hooks.refresh, 'function');
    assert.equal(typeof h.requests[0].hooks.refind, 'function');
    assert.equal(typeof h.requests[0].hooks.t, 'function');
    assert.equal(typeof h.requests[0].hooks.toast, 'function');
    assert.equal(h.state.fetchCalls, 0, 'no legacy direct close request is sent');
    assert.equal(Object.keys(h.ctx.subagentClosing).length, 0);
    assert.equal(h.state.leadActions.size, 0);
  }
});

test('duplicate child clicks and header delegation stay suppressed while a close is pending', async () => {
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const h = setup({ onRequest: () => gate });
  const trigger = makeEl('button', 'child-close');
  h.code.subagentClose('child', 'Child', 'idle', trigger);
  h.code.subagentClose('child', 'Child', 'idle', trigger);
  const headerBtn = makeEl('button');
  headerBtn.setAttribute('data-reply-id', 'child');
  headerBtn.setAttribute('data-label', 'Child');
  headerBtn.setAttribute('data-state', 'idle');
  for (const fn of h.doc.listeners.click || []) fn({ target: { closest: sel => sel === '[data-child-close]' ? headerBtn : null } });
  assert.equal(h.requests.length, 1);
  assert.equal(h.ctx.subagentClosing.child, true);
  assert.equal(h.state.leadActions.has('child'), true);
  release();
  await settled();
  assert.equal(Object.keys(h.ctx.subagentClosing).length, 0);
  assert.equal(h.state.leadActions.has('child'), false);
  h.code.subagentClose('child', 'Child', 'idle', trigger);
  await settled();
  assert.equal(h.requests.length, 2);
});

test('requestRailClose requires control and a bridge before announcing unavailable', async () => {
  const uncontrolled = setup({ attrs: { 'data-can-control': 'off' } });
  uncontrolled.root.removeAttribute('data-can-control');
  uncontrolled.code.subagentClose('id1', 'One', 'idle', makeEl('button'));
  assert.equal(uncontrolled.requests.length, 0);
  assert.equal(uncontrolled.toasts.length, 0);

  const noBridge = setup({ bridge: false });
  noBridge.code.subagentClose('id1', 'One', 'idle', makeEl('button'));
  assert.equal(noBridge.requests.length, 0);
  assert.deepEqual(noBridge.toasts, [{ text: 'js.rail.close.unavailable', kind: 'warn' }]);

  const busy = setup();
  busy.state.leadActions.add('id1');
  busy.code.subagentClose('id1', 'One', 'idle', makeEl('button'));
  assert.equal(busy.requests.length, 0);
  busy.state.leadActions.delete('id1');
  busy.ctx.subagentClosing.id1 = true;
  busy.code.subagentClose('id1', 'One', 'idle', makeEl('button'));
  assert.equal(busy.requests.length, 0);
  delete busy.ctx.subagentClosing.id1;
});

test('guard admits only the current live pending request and refuses busy, stale or ineligible targets', async () => {
  const h = setup({ onRequest: () => new Promise(() => {}) });
  const trigger = makeEl('button');
  h.code.subagentClose('child', 'Child', 'idle', trigger);
  const hooks = h.requests[0].hooks;
  assert.equal(hooks.guard('child'), true);
  assert.equal(hooks.guard('other'), false);
  assert.deepEqual(h.toasts.at(-1), { text: 'js.rail.close.unavailable', kind: 'warn' });
  h.toasts.length = 0;

  h.state.sessionAlive = false;
  assert.equal(hooks.guard('child'), false);
  h.state.sessionAlive = true;
  h.root.removeAttribute('data-can-control');
  assert.equal(hooks.guard('child'), false);
  h.root.setAttribute('data-can-control', '');
  for (const [key, bad] of [['lifeBusy', { child: 'stop' }], ['archBusy', 'child'], ['stopBusy', 'child']]) {
    const prev = key === 'lifeBusy' ? h.state.lifeBusy : h.ctx[key];
    if (key === 'lifeBusy') { h.ctx.lifeBusy.child = 'stop'; h.state.lifeBusy.child = 'stop'; }
    else h.ctx[key] = bad;
    assert.equal(hooks.guard('child'), false, key + ' must refuse');
    if (key === 'lifeBusy') { delete h.ctx.lifeBusy.child; delete h.state.lifeBusy.child; }
    else h.ctx[key] = prev;
  }
  h.ctx.rid = 'child';
  h.state.lead.st = { id: 'child', status: 'running', can_control: true };
  assert.equal(hooks.guard('child'), true);
  h.state.lead.st.status = 'closed';
  assert.equal(hooks.guard('child'), false);
  h.state.lead.st.status = 'running';
  h.state.lead.st.can_control = false;
  assert.equal(hooks.guard('child'), false);
  h.state.lead.st.can_control = true;
  h.ctx.rid = '';
  assert.equal(hooks.guard('child'), true);
  assert.ok(h.toasts.length >= 1);
  assert.ok(h.toasts.every(t => t.kind === 'warn' && t.text === 'js.rail.close.unavailable'));

  // Eligibility is evaluated inside the request guard, not by a separate endpoint.
  const e = setup({ onRequest: () => new Promise(() => {}) });
  e.code.requestRailClose('x', trigger, id => id === 'x');
  assert.equal(e.requests[0].hooks.guard('x'), true);
  e.code.requestRailClose('y', trigger, id => false);
  const callY = e.requests.find(r => r.id === 'y');
  assert.ok(callY);
  assert.equal(callY.hooks.guard('y'), false);
});

test('markClosed updates buttons, suppresses duplicate closes, emits events and clears on reopen', async () => {
  const h = setup();
  const closedBtn = h.doc.body.appendChild(makeEl('button', 'child-close'));
  closedBtn.setAttribute('data-reply-id', 'kid');
  closedBtn.setAttribute('data-child-close', '');
  const label = closedBtn.appendChild(makeEl('span', 'tph-close-lbl', 'Close'));
  const plainBtn = h.doc.body.appendChild(makeEl('button'));
  plainBtn.setAttribute('data-reply-id', 'kid');
  plainBtn.setAttribute('data-child-close', '');
  const other = h.doc.body.appendChild(makeEl('button'));
  other.setAttribute('data-reply-id', 'other');
  const trigger = makeEl('button');
  h.code.subagentClose('kid', 'Child', 'idle', trigger);
  await settled();
  const hooks = h.requests[0].hooks;
  hooks.markClosed(['kid']);
  assert.equal(closedBtn.getAttribute('data-subagent-closed'), '1');
  assert.equal(closedBtn.disabled, true);
  assert.equal(closedBtn.title, 'js.subagent.closed');
  assert.equal(closedBtn.getAttribute('aria-label'), 'js.subagent.closed');
  assert.equal(label.textContent, 'js.subagent.closed');
  assert.equal(plainBtn.disabled, true);
  assert.equal(plainBtn.textContent, 'js.subagent.closed');
  assert.equal(other.hasAttribute('data-subagent-closed'), false);
  assert.deepEqual(h.events.map(ev => [ev.type, ev.detail.replyId]), [['ws:subagent-closed', 'kid']]);
  assert.equal(h.ctx.subagentClosing.kid, 'closed');
  h.code.subagentClose('kid', 'Child', 'idle', trigger);
  assert.equal(h.requests.length, 1, 'closed child remains suppressed');
  h.code.clearRailClosed('kid');
  assert.equal('kid' in h.ctx.subagentClosing, false);
  h.code.subagentClose('kid', 'Child', 'idle', trigger);
  await settled();
  assert.equal(h.requests.length, 2, 'reopened child can close again');
});

test('streamed reopen clears the closing document only for a fresh live or archived row', async () => {
  const shell = setup(), frame = setup();
  shell.ctx.shell = true;
  shell.ctx.shOn = { el: { contentDocument: frame.doc } };
  frame.ctx.framed = true;
  frame.state.otherDoc = shell.doc;
  const rail = shell.railEl;
  rail.id = 'r-rail';
  rail.setAttribute('data-h', 'live');
  shell.ctx.streamBaselines = { rail: { hash: 'live' } };
  vm.runInContext(swapSrc[0], shell.ctx);
  for (const h of [shell, frame]) {
    vm.runInNewContext(readAssetSource('wsdashboard', 'rail.js'), { window: h.window });
    h.ctx.WsRail = h.window.WsRail;
  }
  function row(id, classes) {
    const el = rail.appendChild(makeEl('div', 'rs ' + classes));
    el.setAttribute('data-rid', id);
    return el;
  }
  function swap(hash, streamed = hash) {
    rail.setAttribute('data-h', hash);
    shell.ctx.streamBaselines.rail.hash = streamed;
    shell.ctx.railCloseRows(rail, rail.querySelectorAll('.rs'));
  }

  const old = row('kid', 'hosted-row');
  const button = frame.doc.body.appendChild(makeEl('button', 'child-close'));
  button.setAttribute('data-reply-id', 'kid');
  button.setAttribute('data-child-close', '');
  await frame.code.requestRailClose('kid', button);
  frame.code.markClosed(['kid', 'other']);
  frame.requests[0].hooks.refresh();
  assert.equal(shell.state.connectCalls, 1);
  swap('unrelated');
  assert.equal(frame.ctx.subagentClosing.kid, 'closed', 'unchanged pre-close row survives a keyed update');
  old.remove();
  const replacement = row('kid', 'hosted-row');
  swap('unrelated');
  swap('stale', 'newer');
  await frame.code.requestRailClose('kid', button);
  assert.equal(frame.requests.length, 1, 'redraw and stale DOM cannot release suppression');
  replacement.remove();
  const ended = row('kid', 'ended stopped');
  swap('ended');
  assert.equal(frame.ctx.subagentClosing.kid, 'closed');
  assert.equal(button.disabled, true);

  ended.remove();
  row('kid', 'stopped hosted-row');
  swap('live');
  assert.equal(frame.ctx.subagentClosing.kid, undefined, 'asleep session is open even without a process');
  assert.equal(frame.ctx.subagentClosing.other, 'closed', 'missing row is inconclusive');
  assert.equal(button.disabled, false);
  assert.equal(button.title, 'js.subagent.close');
  assert.equal(button.hasAttribute('data-subagent-closed'), false);
  await frame.code.requestRailClose('kid', button);
  assert.equal(frame.requests.length, 2);

  // Archive sources may be restored lazily after the streamed swap.
  const archived = row('other', 'ended stopped archived hosted-row');
  shell.ctx.railCloseRows(rail, [archived], true);
  assert.equal(frame.ctx.subagentClosing.other, 'closed', 'old fold hash is inconclusive');
  swap('archive');
  assert.equal(frame.ctx.subagentClosing.other, undefined);
});

test('completion cleanup syncs the viewed session, menu and row fetch after the bridge settles', async () => {
  let release;
  const h = setup({ onRequest: () => new Promise(resolve => { release = resolve; }) });
  const st = { id: 'kid', status: 'running', can_control: true };
  h.ctx.rid = 'kid';
  h.state.lead.st = st;
  h.rp.kind = 'sess';
  h.rp.P = { rid: 'kid', draw: () => h.state.drawCalls++ };
  h.code.subagentClose('kid', 'Kid', 'idle', makeEl('button'));
  assert.equal(h.composerSyncCalls.length, 0);
  release();
  await settled();
  assert.deepEqual(h.composerSyncCalls, [st]);
  assert.equal(h.state.drawCalls, 1);
  assert.equal(Object.keys(h.ctx.subagentClosing).length, 0);
  assert.equal(h.state.leadActions.size, 0);

  const row = setup();
  row.rp.kind = 'row';
  row.rp.ws = 'kid';
  row.rp.P = { sess: { fetch: () => row.state.fetchCalls++ } };
  row.code.subagentClose('kid', 'Kid', 'idle', makeEl('button'));
  await settled();
  assert.equal(row.state.fetchCalls, 1);
});

test('refresh reconciles the current session and streamed rail without a manual refresh endpoint', async () => {
  const h = setup();
  const trigger = makeEl('button');
  h.code.subagentClose('kid', 'Kid', 'idle', trigger);
  await settled();
  const hooks = h.requests[0].hooks;
  hooks.refresh();
  assert.equal(h.ctx.leadEpoch, 1);
  assert.equal(h.state.leadFetchCalls, 1);
  assert.equal(h.state.connectCalls, 1);
  const before = h.state.leadFetchCalls;
  h.doc.dispatchEvent(new h.ctx.CustomEvent('ws:rail-close-refresh'));
  assert.equal(h.ctx.leadEpoch, 2);
  assert.equal(h.state.leadFetchCalls, before + 1);
  assert.equal(h.state.connectCalls, 2);
  assert.equal(h.state.fetchCalls, 0, 'never posts to /rail/refresh');

  const otherDoc = makeDoc();
  const framed = setup();
  framed.state.otherDoc = otherDoc;
  framed.ctx.framed = true;
  framed.code.subagentClose('kid', 'Kid', 'idle', trigger);
  await settled();
  framed.requests[0].hooks.refresh();
  assert.deepEqual(otherDoc.listeners['ws:rail-close-refresh'] || [], []);
  // The other document receives the refresh notification event.
  const framedOtherEvents = [];
  otherDoc.addEventListener('ws:rail-close-refresh', ev => framedOtherEvents.push(ev.type));
  framed.requests[0].hooks.refresh();
  assert.deepEqual(framedOtherEvents, ['ws:rail-close-refresh']);
});

test('toast and t hooks format localized feedback through the shared toast surface', async () => {
  const h = setup();
  h.code.subagentClose('kid', 'Kid', 'idle', makeEl('button'));
  await settled();
  const hooks = h.requests[0].hooks;
  assert.equal(hooks.t('js.rail.close.success', 'Kid'), 'js.rail.close.success(Kid)');
  hooks.toast(['line one', 'line two'], true);
  hooks.toast(['bad'], false);
  assert.deepEqual(h.toasts, [
    { text: 'line one\nline two', kind: 'info' },
    { text: 'bad', kind: 'warn' }
  ]);
});

test('refind resolves a fresh keyed opener or safe fallback after rail swaps', async () => {
  const h = setup();
  h.code.subagentClose('kid', 'Kid', 'idle', makeEl('button'));
  await settled();
  const hooks = h.requests[0].hooks;
  const refind = h.ctx.railCloseRefind;

  const opener = makeEl('button');
  opener.setAttribute('id', 'opener-id');
  opener.isConnected = false;
  const fresh = makeEl('button');
  fresh.setAttribute('id', 'opener-id');
  h.doc.body.appendChild(fresh);
  const keyedOpener = makeEl('button');
  keyedOpener.id = 'opener-id';
  assert.equal(refind('kid', keyedOpener), fresh);

  const child = makeEl('button');
  child.setAttribute('data-child-close', '');
  child.setAttribute('data-reply-id', 'kid');
  h.doc.body.appendChild(child);
  const childOpener = makeEl('button', 'child-close');
  childOpener.setAttribute('data-child-close', '');
  assert.equal(refind('kid', childOpener), child);

  const railRow = h.railEl.appendChild(makeEl('div', 'rs'));
  railRow.setAttribute('data-rid', 'kid');
  const rowLink = railRow.appendChild(makeEl('a', 'rl'));
  const rowMore = railRow.appendChild(makeEl('button', 'rc-rail-more'));
  const rowOpener = makeEl('a', 'rl');
  assert.equal(refind('kid', rowOpener), rowLink);
  assert.equal(hooks.refind('kid'), rowLink);
  assert.equal(refind('kid', makeEl('button')), rowLink);
  const moreOpener = makeEl('button', 'rc-rail-more');
  assert.equal(refind('kid', moreOpener), rowMore);

  const pop = h.doc.body.appendChild(makeEl('div', 'rfpop'));
  const raceRow = pop.appendChild(makeEl('div', 'rs'));
  raceRow.setAttribute('data-rid', 'kid');
  const raceTrash = raceRow.appendChild(makeEl('button', 'd-rarchive-trash'));
  const trashOpener = makeEl('button', 'd-rarchive-trash');
  assert.equal(refind('kid', trashOpener), raceTrash);

  const missingOpener = makeEl('a', 'rl');
  assert.equal(refind('missing', missingOpener), h.state.railBtn);
  assert.equal(refind('missing', makeEl('button')), h.state.railBtn);
});
