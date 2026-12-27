const assert = require('node:assert/strict');
const vm = require('node:vm');
const { source, leadsHead, modalMaker, region, sessMaker, gone, connected, supHarness, tierPicker, rail, Node, shown, byCls, plain, selectOf, LEVELS, MODES, choices, installBridge } = require('./permission-controls-fixture.cjs');
const { installModelPicker } = require('./model-picker-fixture.cjs');
const { readAssetSource } = require('./asset-source.cjs');
// The session menu's owner-grant rows call grantPathText/grantPaths from
// dashboard-leads.js unguarded, so the VM runs that slice too.
const leadsSrc = readAssetSource('wsdashboard', 'dashboard-leads.js');
const grantSrc = leadsSrc.slice(leadsSrc.indexOf('  function grantPathText('), leadsSrc.indexOf('  // leadDraw shows'));
assert(grantSrc.includes('function grantPaths('), 'production grant path helpers exist');
class FakeInputElement { static [Symbol.hasInstance](obj) { return !!obj && obj.tagName === 'INPUT'; } }

// world builds one page context: fetches and posts queue until answered.
function world() {
  const fetches = [], posts = [], events = [], fetchLog = [];
  const body = new Node('body');
  const doc = { body, activeElement: null, hidden: false, documentElement: new Node('html'), _listeners: {} };
  body.ownerDocument = doc;
  doc.documentElement.ownerDocument = doc;
  doc.createElement = tag => { const n = new Node(tag); n.ownerDocument = doc; return n; };
  doc.addEventListener = (type, fn, opts) => {
    const signal = opts && typeof opts === 'object' ? opts.signal : null;
    if (signal && signal.aborted) return;
    (doc._listeners[type] = doc._listeners[type] || []).push(fn);
    if (signal) signal.addEventListener('abort', () => doc.removeEventListener(type, fn));
  };
  doc.removeEventListener = (type, fn) => {
    doc._listeners[type] = (doc._listeners[type] || []).filter(x => x !== fn);
  };
  doc.dispatchEvent = ev => {
    for (const fn of (doc._listeners[ev.type] || []).slice()) fn(Object.assign({ target: doc, preventDefault() {}, stopPropagation() {} }, ev));
    return true;
  };
  const win = {
    document: doc, parent: null, innerWidth: 1024, innerHeight: 768,
    _listeners: {},
    addEventListener(type, fn, opts) {
      const signal = opts && typeof opts === 'object' ? opts.signal : null;
      if (signal && signal.aborted) return;
      (win._listeners[type] = win._listeners[type] || []).push(fn);
      if (signal) signal.addEventListener('abort', () => win.removeEventListener(type, fn));
    },
    removeEventListener(type, fn) { win._listeners[type] = (win._listeners[type] || []).filter(x => x !== fn); },
    dispatchEvent(ev) { for (const fn of (win._listeners[ev.type] || []).slice()) fn(Object.assign({ target: win, preventDefault() {}, stopPropagation() {} }, ev)); return true; },
    getComputedStyle: () => ({ display: 'block', visibility: 'visible' }),
    performance: { now: () => 1 },
    location: { origin: 'http://127.0.0.1' },
  };
  win.window = win; win.parent = win; doc.defaultView = win;
  const read = (fn) => { fn(); return { queued: false, cancel() {} }; };
  win.wsLayoutScheduler = { version: 1, readPhase: read, writePhase: read, cancelOwner() {}, phase: () => '', pending: () => ({ reads: 0, writes: 0, postReads: 0, trailingWrites: 0 }), flush() {} };
  win.wsReadPhase = read; win.wsWritePhase = read;
  const makeResponse = (status, data) => {
    const text = typeof data === 'string' ? data : JSON.stringify(data === undefined ? {} : data);
    return { ok: status >= 200 && status < 300, status, async text() { return text; }, async json() { return text ? JSON.parse(text) : null; } };
  };
  const w = { agent: null, fetchLog };
  const defaultFetch = (url, init = {}) => {
    const u = String(url), method = String(init.method || 'GET').toUpperCase();
    let body;
    if (typeof init.body === 'string' && init.body) { try { body = JSON.parse(init.body); } catch { body = init.body; } }
    const call = { url: u, init, method, body };
    fetchLog.push(call);
    if (u === '/api/ext/chat/plugins') return Promise.resolve(makeResponse(200, { plugins: [] }));
    if (u === '/support/choices') return Promise.resolve(makeResponse(200, { harnesses: [] }));
    if (method === 'GET' && u === '/s/s1/hiring') return Promise.resolve(makeResponse(200, { enabled: false }));
    if (method === 'POST' && u === '/s/s1/hiring') { if (w.agent) w.agent.hire = body; return Promise.resolve(makeResponse(200, { enabled: !!(body && body.enabled) })); }
    if (method === 'POST' && u === '/agents/s1/settings') {
      if (!w.agent) w.agent = { id: 's1' };
      for (const key of ['dashboard_control_access', 'conv_history_access', 'ext_chat_access', 'computer_use_access', 'curl_access', 'whiteboard_sidecar']) {
        if (body && key in body) {
          if (key === 'curl_access' && !body[key]) delete w.agent.curl_access;
          else w.agent[key] = body[key];
        }
      }
      return Promise.resolve(makeResponse(200, { ...w.agent }));
    }
    if (method === 'POST' && u === '/agents/s1/settings/dashboard-control') {
      if (!w.agent) w.agent = { id: 's1' };
      if (body && 'dashboard_control_access' in body) w.agent.dashboard_control_access = body.dashboard_control_access;
      return Promise.resolve(makeResponse(200, { ...w.agent }));
    }
    if (method === 'POST' && u === '/agents/s1/stop') {
      if (!w.agent) w.agent = { id: 's1' };
      w.agent.process = false;
      for (const key of ['dashboard_control_access', 'conv_history_access', 'ext_chat_access', 'computer_use_access']) {
        if (key in w.agent) w.agent[key + '_effective'] = w.agent[key];
      }
      return Promise.resolve(makeResponse(200, { ...w.agent }));
    }
    if (method === 'POST' && u === '/s/s1/whiteboard-only') {
      if (!w.agent) w.agent = { id: 's1' };
      w.agent.whiteboard_only = !!(body && body.whiteboard_only);
      w.agent.whiteboard_only_rev = (w.agent.whiteboard_only_rev || 0) + 1;
      return Promise.resolve(makeResponse(200, { whiteboard_only: w.agent.whiteboard_only, whiteboard_only_rev: w.agent.whiteboard_only_rev }));
    }
    return Promise.resolve(makeResponse(404, {}));
  };
  win.fetch = defaultFetch;
  const ctx = {
    doc, document: doc,
    mk: (tag, cls, text) => { const n = new Node(tag, cls, text); n.ownerDocument = doc; return n; },
    wsT: (k, ...a) => a.length ? k + '(' + a.join(',') + ')' : k,
    wsTn: (k, n) => k + '#' + n,
    rpPop: () => { const n = new Node('div', 'rpop'); n.ownerDocument = doc; n.hidden = true; return n; },
    rpBtn: (cls, text) => { const n = new Node('button', cls, text); n.ownerDocument = doc; return n; },
    rpId: (() => { let i = 0; return () => 'id' + ++i; })(),
    gIcon: () => { const n = new Node('svg', 'i'); n.ownerDocument = doc; return n; },
    luIcon: () => { const n = new Node('svg', 'i'); n.ownerDocument = doc; return n; },
    supChoices: null,
    tkFetch: (route, opt, done) => fetches.push({ route, done }),
    railPost: (route, b, done, timeout) => posts.push({ route, body: plain(b), done, timeout }),
    localStorage: { getItem: () => null, setItem() {} },
    window: win, Date: { now: () => 1 },
    Node, Element: Node, AbortController: globalThis.AbortController, AbortSignal: globalThis.AbortSignal,
    structuredClone: globalThis.structuredClone,
    fetch: defaultFetch,
    wsReadPhase: read, wsWritePhase: read, wsLayoutScheduler: win.wsLayoutScheduler,
    pageHidden: () => doc.hidden,
    setTimeout: globalThis.setTimeout, clearTimeout: globalThis.clearTimeout,
    railOpen() {}, railPopPlace() {}, notifAsk() {}, saveDraft() {}, go: href => events.push(['go', href]),
    toast: t => events.push(['toast', t]), railPopClose() { events.push('close'); },
    archErr: (a, st, s) => s, leadDraw() {}, leadFetch() {}, hostedPage: false, handedPage: false,
    rid: 'viewed', lead: { st: null }, rp: { P: null }, q: () => [], sseOn: false,
    railArchiveTarget: (id, st) => { const child = !!(st && st.is_child); return { dm: { rid: id, section: st && st.hidden ? 'arch' : 'active', hosted: !!(st && st.lead), child }, name: (st && (st.label || st.id)) || id, child, reason: child ? 'js.rail.archive.child' : '', busy: false }; },
    stopNeedsHold: new Set(), railMarks() {}
  };
  ctx.rpLive = (p, gen) => p.live !== false && p.gen === gen;
  vm.createContext(ctx);
  installModelPicker(ctx, { classes: { Node: Node, Element: Node, HTMLInputElement: FakeInputElement } });
  vm.runInContext(rail, ctx);
  ctx.WsRail = ctx.window.WsRail;
  installBridge(ctx);
  vm.runInContext(supHarness + tierPicker + region[0] + sessMaker[0] + gone[0] + connected[0] + grantSrc, ctx);
  return { ctx, fetches, posts, events, body, fetchLog, makeResponse, doc, win, w,
    fetchPosts(url) { return fetchLog.filter(c => c.method === 'POST' && c.url === url); },
    choices(c) { const f = fetches.shift(); assert.equal(f.route, '/support/choices'); f.done(200, plain(c)); },
    fail() { const f = fetches.shift(); assert.equal(f.route, '/support/choices'); f.done(0, {}); } };
}
function creation(w, c = choices()) {
  const p = w.ctx.rpLeadMake();
  p.open('/repo', 'repo', new Node('button'));
  p.el.hidden = false;
  w.choices(c);
  const nativeInline = byCls(p.el, 'ns-native-cap');
  const nativeAdv = byCls(p.el, 'ns-adv-cap');
  const activeCaps = () => shown(nativeInline) ? nativeInline : nativeAdv;
  const f = {
    p,
    seg: byCls(p.el, 'pmseg'),
    level(l) { const b = f.seg.find(n => n.getAttribute('data-level') === l); assert(b, 'level button ' + l); f.seg.fire('click', { target: b }); },
    levels() { return f.seg.children.map(n => n.getAttribute('data-level')); },
    checked() { return f.seg.children.filter(n => n.attrs['aria-checked'] === 'true').map(n => n.getAttribute('data-level')); },
    harness(k) { const g = p.el.find(n => n.attrs['aria-label'] === 'js.sup.harness'); g.fire('click', { target: g.find(n => n.attrs['data-harness'] === k) }); },
    model: p.el.find(n => n.attrs['data-model-input']),
    effort: p.el.find(n => n.attrs['data-effort-knob']),
    nativeInline, nativeAdv,
    modeValue() { const b = activeCaps().children.find(n => n.attrs['aria-checked'] === 'true'); return b ? b.getAttribute('data-mode') : ''; },
    modeDisabled() { const cs = activeCaps().children; return !cs.length || cs.every(n => n.disabled); },
    pickMode(m) { const b = activeCaps().children.find(n => n.getAttribute('data-mode') === m); assert(b, 'mode capsule ' + m); b.click(); },
    adv: byCls(p.el, 'pmadv'), off: byCls(p.el, 'pmoff'), err: byCls(p.el, 'pmerr'),
    map: byCls(p.el, 'pmmap'), fine: byCls(p.el, 'pmfine'),
    start: byCls(p.el, 'ns-cta'), startLbl: byCls(p.el, 'ns-cta-lbl'),
    dialog: () => w.body.find(n => n.tag === 'dialog')
  };
  return f;
}
function dialogParts(d) {
  return { box: d.find(n => n.tag === 'input'), go: d.find(n => n.cls === 'pbtn danger'), cancel: d.find(n => n.cls === 'pbtn') };
}

// 1. Absent support: no permission_levels on the current daemon's list.
// The native capsules stay inline and Start keeps the legacy request;
// no level is ever invented, and the unsupported state is said.
{
  const w = world(), f = creation(w, choices(null, null));
  assert.equal(shown(f.seg), false, 'no level segment without positive support');
  assert.equal(shown(f.off), true);
  assert.equal(f.off.textContent, 'js.perm.off.create');
  assert.equal(shown(f.nativeInline), true, 'native mode capsules stay inline');
  assert.equal(shown(f.adv), false);
  assert.equal(f.modeDisabled(), false);
  assert.equal(f.modeValue(), 'auto', 'Claude still starts in auto');
  f.start.click();
  assert.equal(w.posts.length, 1);
  assert.equal(w.posts[0].route, '/agents/leads');
  assert.deepEqual(w.posts[0].body, { root: '/repo', harness: 'claude', plugin_isolation: 'default', permission_mode: 'auto', conv_history_access: false, whiteboard_first: true });
  assert.equal(w.fetches.length, 0, 'the default start needs no preflight');
  assert(!f.seg.all(n => n.attrs['data-harness'] === 'pi').length);
}

// 2. Supported: default first and checked; the native mode moves under
// Advanced and stays usable; Start without a level is the legacy request.
{
  const w = world(), f = creation(w);
  assert.equal(shown(f.seg), true);
  assert.deepEqual(f.levels(), ['', 'read-only', 'workdir-write', 'full']);
  assert.deepEqual(f.checked(), ['']);
  assert.equal(f.seg.all(n => n.cls === 'pmtag' || n.cls.includes('derived')).length, 0, 'no level is tagged derived on creation');
  assert.equal(shown(f.nativeInline), false, 'inline native capsules hidden when levels supported');
  assert.equal(shown(f.adv), true);
  assert.equal(f.modeDisabled(), false, 'native mode still editable by default');
  assert.deepEqual(f.map.children.map(n => n.tag + ':' + n.textContent), ['span:→', 'code:auto']);
  assert.equal(shown(f.fine), true);
  f.pickMode('plan');
  f.start.click();
  assert.equal(w.fetches.length, 0);
  assert.deepEqual(w.posts[0].body, { root: '/repo', harness: 'claude', plugin_isolation: 'default', permission_mode: 'plan', conv_history_access: false, whiteboard_first: true }, 'native controls keep working under Advanced');
}

// 3. The three levels: each decides the native mode (the row fixed, the
// user's own pick kept), Start re-reads support first, and the request goes
// only to the selection route, without permission_mode or acknowledgement.
for (const [level, native] of [['read-only', 'plan'], ['workdir-write', 'acceptEdits']]) {
  const w = world(), f = creation(w);
  f.pickMode('default');
  f.level(level);
  assert.deepEqual(f.checked(), [level]);
  assert.equal(f.modeValue(), native);
  assert.equal(f.modeDisabled(), true, 'the level owns the native mode');
  assert.equal(shown(byCls(f.adv, 'pmown')), true);
  f.start.click();
  assert.equal(w.posts.length, 0, 'nothing is sent before the fresh support read');
  assert.equal(w.fetches.length, 1, 'Start re-reads the choices');
  w.choices(choices());
  assert.equal(w.posts.length, 1);
  assert.equal(w.posts[0].route, '/agents/leads/permission');
  assert.deepEqual(w.posts[0].body, { root: '/repo', harness: 'claude', plugin_isolation: 'default', permission_level: level, conv_history_access: false, whiteboard_first: true });
  w.posts[0].done(201, { id: 'made' }, '');
  assert.deepEqual(w.events.slice(-1), [['go', '/s/made']]);
  // Back to the default the user's own native pick returns.
  const g = creation(world());
  g.pickMode('default');
  g.level(level); g.level('');
  assert.equal(g.modeValue(), 'default');
  assert.equal(g.modeDisabled(), false);
}

{
  // Codex: common intent owns the app-server's per-run sandbox selection;
  // reported quality remains conservative because user MCP paths are outside it.
  const w = world(), f = creation(w);
  f.harness('codex');
  f.level('workdir-write');
  assert.equal(f.modeValue(), 'workspace-write');
  assert.equal(f.modeDisabled(), true);
  assert(f.map.textContent.includes('workspace-write'));
  f.start.click();
  w.choices(choices());
  assert.equal(w.posts[0].route, '/agents/leads/permission');
  assert.deepEqual(w.posts[0].body, { root: '/repo', harness: 'codex', plugin_isolation: 'default', permission_level: 'workdir-write', conv_history_access: false, whiteboard_first: true });
}

// 4. Full: Start opens the warning and sends nothing; cancel leaves the
// selection (still full) and sends nothing; the grant is off until the box
// is ticked; only the grant's request carries permission_full_ack.
{
  const w = world(), f = creation(w);
  f.level('full');
  assert.equal(f.startLbl.textContent, 'js.perm.start.full');
  assert.equal(f.start.classList.contains('danger'), true, 'full level puts CTA in danger state');
  assert.equal(f.modeValue(), 'bypassPermissions');
  f.start.click();
  let d = f.dialog();
  assert(d && d.open, 'the warning opens');
  assert.equal(w.posts.length + w.fetches.length, 0, 'opening the warning sends nothing');
  let parts = dialogParts(d);
  assert.equal(parts.go.disabled, true, 'grant disabled until the box is ticked');
  assert.equal(Node.focused, parts.cancel, 'focus starts on cancel');
  assert(d.textContent.includes('bypassPermissions'), 'the warning names the native mode');
  parts.go.click();
  assert.equal(d.open, true, 'an unticked grant does nothing');
  parts.cancel.click();
  assert.equal(d.open, false);
  assert.equal(w.posts.length + w.fetches.length, 0, 'cancel sends nothing');
  assert.deepEqual(f.checked(), ['full'], 'cancel leaves the prior selection unchanged');
  // Escape (the dialog's cancel event) is a cancel too.
  f.start.click();
  d.fire('cancel');
  assert.equal(d.open, false);
  assert.equal(w.posts.length + w.fetches.length, 0);
  // Confirm: tick, grant, fresh support read, then the acknowledged request.
  f.start.click();
  parts = dialogParts(d);
  assert.equal(parts.box.checked, false, 'the box starts unticked on every open');
  assert.equal(parts.go.disabled, true);
  parts.box.checked = true; parts.box.fire('change');
  assert.equal(parts.go.disabled, false);
  parts.go.click();
  assert.equal(d.open, false);
  assert.equal(w.posts.length, 0);
  w.choices(choices());
  assert.equal(w.posts[0].route, '/agents/leads/permission');
  assert.deepEqual(w.posts[0].body, { root: '/repo', harness: 'claude', plugin_isolation: 'default', permission_level: 'full', permission_full_ack: true, conv_history_access: false, whiteboard_first: true });
  // leadBody never acknowledges without the grant, nor for another level.
  assert.equal('permission_full_ack' in w.ctx.WsRail.leadBody('/r', { harness: 'claude', level: 'full' }), false);
  assert.equal('permission_full_ack' in w.ctx.WsRail.leadBody('/r', { harness: 'claude', level: 'read-only', ack: true }), false);
  assert.equal('permission_mode' in w.ctx.WsRail.leadBody('/r', { harness: 'claude', level: 'read-only', mode: 'auto' }), false);
  // Closing the popover cancels an open warning (after a failed start the
  // grant is asked for again, never remembered).
  w.posts[0].done(500, {}, 'launch failed');
  f.start.click();
  assert.equal(d.open, true);
  f.p.close();
  assert.equal(d.open, false);
  assert.equal(w.posts.length, 1);
}

// 5. Reconnect / daemon replacement: a stream drop makes the held support
// unknown; no level is offered until a fresh read, and a fresh read that
// lacks permission_levels is unsupported: the picked level is not sent,
// and the user may start on a native mode only by an explicit, relabelled
// Start (never a silent fallback).
{
  const w = world(), f = creation(w);
  f.level('read-only');
  w.ctx.rp.P = f.p;
  w.ctx.connected(false);
  assert.equal(w.ctx.permEpoch, 1, 'a drop advances the support epoch');
  assert.equal(w.ctx.permLevels('claude'), null, 'support read before the drop no longer counts');
  assert.equal(shown(f.seg), true, 'the picked level stays visible');
  assert(f.seg.children.every(n => n.disabled), 'but cannot be changed while support is unknown');
  w.ctx.connected(true);
  assert.equal(w.fetches.length, 1, 'reconnecting re-reads the choices');
  w.choices(choices(null, null));
  assert.equal(w.posts.length, 0);
  assert.equal(shown(f.seg), false);
  assert.equal(f.off.textContent, 'js.perm.off.again(js.perm.level.readonly)');
  assert.equal(f.startLbl.textContent, 'js.perm.start.native');
  assert.equal(f.modeDisabled(), false);
  assert.equal(shown(f.nativeInline), true, 'the native capsules are back inline for a manual pick');
  f.start.click();
  assert.equal(w.fetches.length, 0);
  assert.equal(w.posts[0].route, '/agents/leads', 'only the explicit, relabelled Start uses the legacy route');
  assert.equal('permission_level' in w.posts[0].body, false);
}
{
  // A preflight at Start that finds no support (a daemon swapped since the
  // popover's read) sends nothing at all.
  const w = world(), f = creation(w);
  f.level('workdir-write');
  f.start.click();
  w.choices(choices(null, null));
  assert.equal(w.posts.length, 0, 'unsupported after the fresh read: nothing sent');
  assert.equal(f.off.textContent, 'js.perm.off.again(js.perm.level.workdir)');
  // A failed read is unknown support, not support.
  const v = world(), g = creation(v);
  g.level('read-only');
  g.start.click();
  v.fail();
  assert.equal(v.posts.length, 0);
}
{
  // Positive levels are insufficient when the final preflight reports that
  // the harness is unavailable or no longer lead-capable.
  const w = world(), f = creation(w);
  f.level('read-only');
  f.start.click();
  w.choices(choices(LEVELS, LEVELS, { available: false }));
  assert.equal(w.posts.length, 0, 'unavailable harness cannot authorize /agents/leads/permission');
  assert.equal(f.off.textContent, 'js.perm.off.again(js.perm.level.readonly)');

  const v = world(), g = creation(v);
  g.level('workdir-write');
  g.start.click();
  v.choices(choices(LEVELS, LEVELS, { lead: false }));
  assert.equal(v.posts.length, 0, 'non-lead harness cannot authorize /agents/leads/permission');
  assert.equal(g.off.textContent, 'js.perm.off.again(js.perm.level.workdir)');
}
{
  // Mid-request stream drop: a /support/choices response started before
  // the drop arrives after it with positive levels; its older epoch must
  // not count as current support, neither on open nor for Start preflight
  // nor for the session menu's preflight.
  const w = world();
  const p = w.ctx.rpLeadMake();
  p.open('/repo', 'repo', new Node('button'));
  p.el.hidden = false;
  w.ctx.rp.P = p;
  assert.equal(w.fetches.length, 1);
  w.ctx.connected(false);
  assert.equal(w.ctx.permEpoch, 1);
  w.choices(choices());
  assert.equal(w.ctx.permLevels('claude'), null, 'pre-drop open response must not satisfy current epoch');
  assert.equal(shown(byCls(p.el, 'pmseg')), false);
  assert.equal(byCls(p.el, 'pmoff').textContent, 'js.perm.checking');
  w.ctx.connected(true);
  assert.equal(w.fetches.length, 1, 'reconnect triggers a fresh choices read');
  w.choices(choices());
  assert.deepEqual(plain(w.ctx.permLevels('claude')), LEVELS);
  assert.equal(shown(byCls(p.el, 'pmseg')), true);

  const v = world(), g = creation(v);
  v.ctx.rp.P = g.p;
  g.level('read-only');
  g.start.click();
  assert.equal(v.fetches.length, 1);
  assert.equal(v.posts.length, 0);
  v.ctx.connected(false);
  v.choices(choices());
  assert.equal(v.ctx.permLevels('claude'), null, 'pre-drop preflight response must not satisfy current epoch');
  assert.equal(v.posts.length, 0, 'mid-preflight stream drop blocks sending /agents/leads/permission');
  assert.equal(g.p.busy, false);
  assert.equal(shown(g.seg), true, 'selected level remains visible for fresh confirmation');
  assert.deepEqual(g.checked(), ['read-only']);
  assert.equal(byCls(g.p.el, 'err').textContent, 'js.controls.changed');
  assert.equal(g.p.dropped, '');
}

// 6. A daemon without the selection route (old router: 404/405) created
// nothing: the refusal is shown, Start becomes a re-check that sends
// nothing, and nothing is resent on /agents/leads.
for (const status of [404, 405]) {
  const w = world(), f = creation(w);
  f.level('read-only');
  f.start.click();
  w.choices(choices());
  w.posts[0].done(status, {}, 'not found');
  assert.equal(w.posts.length, 1, 'no legacy retry');
  assert.equal(shown(f.err), true);
  assert(f.err.textContent.startsWith('js.perm.refused(' + status + ')'));
  assert.equal(f.startLbl.textContent, 'js.perm.recheck');
  assert.equal(w.ctx.permLevels('claude'), null, 'a refusal makes support unknown');
  f.start.click();
  assert.equal(w.posts.length, 1, 're-check sends no selection');
  w.choices(choices());
  assert.equal(shown(f.err), false);
  assert.equal(f.startLbl.textContent, 'js.lead.start', 'support back: the user starts again explicitly');
  assert.equal(w.posts.length, 1);
}

// 7. The session menu: intent, native mode and evidence apart; a legacy
// derived level is tagged, not checked; changes go to settings/permission
// after a fresh read; full warns and its cancel sends nothing; the native
// mode under Advanced still posts the legacy settings route.
function menu(w, st, c = choices()) {
  w.w.agent = { ...st };
  const p = w.ctx.rpSessMake(true);
  w.ctx.rp.P = { sess: p };
  p.open('s1');
  const ch = w.fetches.find(x => x.route === '/support/choices');
  w.fetches.splice(w.fetches.indexOf(ch), 1);
  ch.done(200, plain(c));
  const sf = w.fetches.find(x => x.route === '/agents/s1');
  w.fetches.splice(w.fetches.indexOf(sf), 1);
  sf.done(200, st);
  const seg = byCls(p.el, 'pmseg');
  return { p, seg, state: byCls(p.el, 'pmstate'), chg: byCls(p.el, 'pmchg'), adv: byCls(p.el, 'pmadv'), mode: selectOf(p.el, 'js.lead.mode'),
    level(l) { seg.fire('click', { target: seg.find(n => n.getAttribute('data-level') === l) }); },
    checked() { return seg.children.filter(n => n.attrs['aria-checked'] === 'true').map(n => n.getAttribute('data-level')); } };
}
const base = { id: 's1', lead: true, backend: 'claude', can_control: true, status: 'idle', model: 'opus', effort: 'high' };
const rowsOf = m => m.state.children.map(n => n.textContent);
{
  // Legacy-derived Claude auto, process running and reporting auto.
  const w = world(), m = menu(w, { ...base, permission_mode: 'auto', active_mode: 'auto', process: true, permission_level: 'workdir-write', permission_source: 'legacy-derived', permission_enforcement: 'advisory' });
  assert.deepEqual(rowsOf(m), ['js.perm.k.intent', 'js.perm.level.workdirjs.perm.src.derived', 'js.perm.k.native', 'Claudeautojs.perm.native.reported', 'js.perm.k.evidence', 'js.perm.q.advisoryjs.perm.ev.advisory(Claude)']);
  assert.deepEqual(m.checked(), [], 'a derived level is not a selection');
  assert(m.seg.find(n => n.getAttribute('data-level') === 'workdir-write').cls.includes('derived'));
  assert.equal(m.mode.disabled, false, 'legacy sessions keep the native mode editable');
  assert.equal(m.mode.parentNode.parentNode, m.adv);
  m.mode.value = 'plan';
  m.mode.fire('change');
  assert.equal(w.posts[0].route, '/agents/s1/settings');
  assert.deepEqual(w.posts[0].body, { permission_mode: 'plan' }, 'the native control still posts the legacy route');
}
{
  // Explicit read-only: plan reported -> partial; asked but not reported
  // -> pending; a different reported mode -> mismatch, advisory.
  const ro = { ...base, permission_mode: 'plan', permission_level: 'read-only', permission_source: 'explicit' };
  let m = menu(world(), { ...ro, process: true, active_mode: 'plan', permission_enforcement: 'partial' });
  assert.deepEqual(rowsOf(m).slice(3), ['Claudeplanjs.perm.native.reported', 'js.perm.k.evidence', 'js.perm.q.partialjs.perm.ev.partial(Claude)']);
  assert.deepEqual(m.checked(), ['read-only']);
  assert.equal(m.mode.disabled, true, 'an explicit level owns the native mode');
  m = menu(world(), { ...ro, process: true, permission_enforcement: 'advisory' });
  assert.deepEqual(rowsOf(m).slice(3), ['Claudeplanjs.perm.native.next', 'js.perm.k.evidence', 'js.perm.q.pendingjs.perm.ev.pending(Claude)'], 'no observation is pending, never enforced');
  m = menu(world(), { ...ro, process: true, active_mode: 'acceptEdits', permission_enforcement: 'advisory' });
  assert.deepEqual(rowsOf(m).slice(3), ['ClaudeacceptEditsjs.perm.native.asked(plan)', 'js.perm.k.evidence', 'js.perm.q.advisoryjs.perm.ev.mismatch(Claude)']);
  // Retained history has no native mode.
  m = menu(world(), { ...base, backend: 'pi', permission_level: 'workdir-write', permission_source: 'explicit', permission_enforcement: 'advisory' });
  assert.deepEqual(rowsOf(m).slice(3), ['js.perm.native.none(pi)', 'js.perm.k.evidence', 'js.perm.q.advisoryjs.perm.ev.plain(pi)']);
}
{
  // Lowering: fresh read, then settings/permission without acknowledgement.
  const w = world(), st = { ...base, permission_mode: 'auto', permission_level: 'workdir-write', permission_source: 'legacy-derived', permission_enforcement: 'advisory' };
  const m = menu(w, st);
  m.level('read-only');
  assert.equal(w.posts.length, 0);
  w.choices(choices());
  assert.equal(w.posts[0].route, '/agents/s1/settings/permission');
  assert.deepEqual(w.posts[0].body, { permission_level: 'read-only' });
  // Full: cancel sends nothing and the segment shows the session as it was.
  const v = world(), n = menu(v, { ...st, permission_mode: 'plan', permission_level: 'read-only', permission_source: 'explicit' });
  n.level('full');
  const d = v.body.find(x => x.tag === 'dialog'), parts = dialogParts(d);
  assert.equal(d.open, true);
  assert(d.textContent.includes('js.perm.full.title.change'));
  parts.cancel.click();
  assert.equal(v.posts.length + v.fetches.length, 0, 'cancel sends nothing');
  assert.deepEqual(n.checked(), ['read-only'], 'cancel leaves the prior selection');
  n.level('full');
  parts.box.checked = true; parts.box.fire('change');
  parts.go.click();
  v.choices(choices());
  assert.deepEqual(v.posts[0].body, { permission_level: 'full', permission_full_ack: true });
  assert.equal(v.posts[0].route, '/agents/s1/settings/permission');
  // A refused route changes nothing and is not resent anywhere.
  v.posts[0].done(404, {}, 'no route');
  assert.equal(v.posts.length, 1);
  assert.equal(v.ctx.permLevels('claude'), null, 'support is read again after a refusal');
}
{
  // Absent support: the state shows, the change segment does not, the
  // native mode is back inline and still posts the legacy route.
  const w = world(), m = menu(w, { ...base, permission_mode: 'auto', permission_level: 'workdir-write', permission_source: 'legacy-derived', permission_enforcement: 'advisory' }, choices(null, null));
  assert.equal(shown(m.chg), false);
  assert(m.state.textContent.endsWith('js.perm.off.settings'));
  assert.equal(shown(m.adv), false);
  assert.equal(m.mode.disabled, false);
  m.mode.value = 'acceptEdits'; m.mode.fire('change');
  assert.deepEqual(w.posts[0].body, { permission_mode: 'acceptEdits' });
  // A worker shows its state but offers no selection.
  const x = menu(world(), { ...base, lead: false, is_child: true, backend: 'pi', permission_level: 'workdir-write', permission_source: 'legacy-derived', permission_enforcement: 'advisory' });
  assert.equal(shown(x.state), true);
  assert.equal(shown(x.chg), false);
  // A preflight that finds the level gone sends nothing.
  const v = world(), n = menu(v, { ...base, permission_mode: 'auto', permission_level: 'workdir-write', permission_source: 'legacy-derived', permission_enforcement: 'advisory' });
  n.level('read-only');
  v.choices(choices(null, null));
  assert.equal(v.posts.length, 0);
  // A mid-preflight stream drop before a positive response also blocks
  // posting /settings/permission and shows js.perm.unsent.
  const u = world(), q = menu(u, { ...base, permission_mode: 'auto', permission_level: 'workdir-write', permission_source: 'legacy-derived', permission_enforcement: 'advisory' });
  q.level('read-only');
  assert.equal(u.fetches.length, 1);
  u.ctx.connected(false);
  u.choices(choices());
  assert.equal(u.ctx.permLevels('claude'), null);
  assert.equal(u.posts.length, 0, 'mid-preflight stream drop blocks /settings/permission');
  assert.equal(q.p.busy, false);
  assert.equal(byCls(q.p.el, 'err').textContent, 'js.perm.unsent');

  // A final support response that still advertises the level but no longer
  // marks the harness available/lead-capable cannot authorize settings.
  const a = world(), r = menu(a, { ...base, permission_mode: 'auto', permission_level: 'workdir-write', permission_source: 'legacy-derived', permission_enforcement: 'advisory' });
  r.level('read-only');
  a.choices(choices(LEVELS, LEVELS, { available: false }));
  assert.equal(a.posts.length, 0, 'unavailable harness cannot authorize /settings/permission');
  assert.equal(byCls(r.p.el, 'err').textContent, 'js.perm.unsent');

  const b = world(), s = menu(b, { ...base, permission_mode: 'auto', permission_level: 'workdir-write', permission_source: 'legacy-derived', permission_enforcement: 'advisory' });
  s.level('read-only');
  b.choices(choices(LEVELS, LEVELS, { lead: false }));
  assert.equal(b.posts.length, 0, 'non-lead harness cannot authorize /settings/permission');
  assert.equal(byCls(s.p.el, 'err').textContent, 'js.perm.unsent');
}
(async function () {
  // 8. Existing-session conv_history_access toggle lives in the shared rail
  // panel: lead-only, posts plain /agents/<id>/settings without stopping the
  // process, shows the restart band + Stop now button only while running and
  // effective != persisted.
  const flush = async () => { await new Promise(resolve => setImmediate(resolve)); };
  const w = world();
  const m = menu(w, { ...base, process: true, safe_stop: true, conv_history_access: false, conv_history_access_effective: false });
  await flush();
  const rowOf = key => m.p.el.querySelector('[data-control="' + key + '"]');
  const bandOf = key => rowOf(key).parentNode.nextElementSibling;
  const stopOf = key => bandOf(key).querySelector('[data-stop="' + key + '"]');
  const convSw = rowOf('convHistory');
  assert.ok(convSw, 'lead session shows conv_history_access control');
  assert.equal(convSw.getAttribute('aria-checked'), 'false');
  assert.equal(bandOf('convHistory').hidden, true, 'matching effective/persisted hides restart band');
  convSw.click();
  await flush();
  const settingsCalls = w.fetchPosts('/agents/s1/settings');
  assert.equal(settingsCalls.length, 1);
  assert.deepEqual(settingsCalls[0].body, { conv_history_access: true });
  assert.equal(rowOf('convHistory').getAttribute('aria-checked'), 'true');
  assert.equal(bandOf('convHistory').hidden, false, 'running mismatch reveals restart-needed band');
  assert.equal(bandOf('convHistory').querySelector('.d-sc-badge').getAttribute('data-restart'), 'convHistory');
  const stopNow = stopOf('convHistory');
  assert.equal(stopNow.disabled, false);
  assert.equal(stopNow.getAttribute('data-safe'), '1');
  stopNow.click();
  await flush();
  const stopCalls = w.fetchPosts('/agents/s1/stop');
  assert.equal(stopCalls.length, 1);
  assert.deepEqual(stopCalls[0].body, { safe_only: true });
  assert.equal(bandOf('convHistory').hidden, true, 'stopped session hides restart-needed band');

  // With WsHoldConfirm attached, safe_stop:false requires hold-to-confirm (no plain click stop)
  // and posts {} (force stop) when held confirmation completes.
  const wh = world();
  const attached = [];
  wh.ctx.window.WsHoldConfirm = {
    attach(el, opts) {
      attached.push({ el, opts });
      return { sync() {}, cancel() {} };
    }
  };
  const mh = menu(wh, { ...base, process: true, safe_stop: false, background_tasks: 2, conv_history_access: true, conv_history_access_effective: false });
  await flush();
  const stopNowHeld = mh.p.el.querySelector('[data-control="convHistory"]').parentNode.nextElementSibling.querySelector('[data-stop="convHistory"]');
  const rec = attached.find(x => x.el === stopNowHeld);
  assert.ok(rec, 'convHistory stop attaches WsHoldConfirm');
  assert.equal(rec.opts.shouldHold(), true, 'unsafe stop requires hold');
  assert.equal(stopNowHeld.getAttribute('data-safe'), '0');
  stopNowHeld.click();
  await flush();
  assert.equal(wh.fetchPosts('/agents/s1/stop').length, 0, 'single click does not stop when safe_stop is false');
  rec.opts.onConfirm(stopNowHeld, true);
  await flush();
  assert.equal(wh.fetchPosts('/agents/s1/stop').length, 1);
  assert.deepEqual(wh.fetchPosts('/agents/s1/stop')[0].body, {}, 'held confirmation posts force stop');

  // Stopped process with mismatched effective flag still hides band.
  const w2 = world();
  const m2 = menu(w2, { ...base, process: false, conv_history_access: true, conv_history_access_effective: false });
  await flush();
  const band2 = m2.p.el.querySelector('[data-control="convHistory"]').parentNode.nextElementSibling;
  assert.equal(band2.hidden, true);

  // Child session has no panel controls.
  const w3 = world();
  const m3 = menu(w3, { ...base, lead: false, is_child: true, process: true, conv_history_access: false });
  await flush();
  assert.equal(m3.p.el.querySelector('.d-session-controls'), null, 'child session hides controls panel');
})();
// 9. Existing-session ext_chat_access plugin picker in the shared rail panel:
// lead-only, merges /api/ext/chat/plugins with desired/effective grants,
// handles omitempty (omitted ext_chat_access_effective on running lead != cur),
// shows restart band with WsHoldConfirm Stop-now parity, and avoids hammering
// /api/ext/chat/plugins on repeated SSE redraws.
const extChatPromise = (async function () {
  const flush = async () => { await new Promise(resolve => setImmediate(resolve)); };
  function clickBubble(node) { node.dispatchEvent({ type: 'click', bubbles: true }); }
  function makeFetchWorld(pluginsPayload) {
    const w = world();
    let pluginFetches = 0;
    const baseFetch = w.ctx.fetch;
    const fetchImpl = async (url, init) => {
      if (String(url) === '/api/ext/chat/plugins') {
        pluginFetches++;
        return w.makeResponse(200, { plugins: pluginsPayload });
      }
      return baseFetch(url, init);
    };
    w.ctx.fetch = fetchImpl;
    w.win.fetch = fetchImpl;
    return { w, count: () => pluginFetches };
  }

  // 9a. Lead session fetches plugins once per open, renders toggles,
  // toggling ON -> omitempty omitted effective triggers restart band, Stop now clears it.
  {
    const { w, count } = makeFetchWorld([
      { plugin_id: 'mock-chat', display_name: 'Mock Chat', status: 'ready' },
      { plugin_id: 'alpha-chat', display_name: 'Alpha Chat', status: 'stopped' }
    ]);
    const m = menu(w, { ...base, process: true, safe_stop: true });
    await flush();
    const rowOf = key => m.p.el.querySelector('[data-control="' + key + '"]');
    const bandOf = key => rowOf(key).parentNode.nextElementSibling;
    const extRow = rowOf('extChat');
    assert.ok(extRow, 'lead shows extChat control');
    assert.equal(count(), 1, 'fetches plugins once on open');
    m.p.draw();
    m.p.draw();
    await flush();
    assert.equal(count(), 1, 'repeated draw() calls do not re-fetch plugins');
    extRow.click();
    await flush();
    const list = extRow.parentNode.parentNode.querySelector('.d-sc-sub[role="group"]');
    assert.equal(list.hidden, false);
    const pluginButtons = list.querySelectorAll('[data-plugin-id]');
    assert.deepEqual(pluginButtons.map(n => n.getAttribute('data-plugin-id')), ['mock-chat', 'alpha-chat']);
    assert.equal(pluginButtons[0].getAttribute('aria-checked'), 'false');
    assert.equal(pluginButtons[1].getAttribute('aria-checked'), 'false');
    assert.equal(bandOf('extChat').hidden, true);

    clickBubble(pluginButtons[0]);
    await flush();
    const settingsCalls = w.fetchPosts('/agents/s1/settings');
    assert.equal(settingsCalls.length, 1);
    assert.deepEqual(settingsCalls[0].body, { ext_chat_access: ['mock-chat'] });
    const extRow2 = rowOf('extChat');
    const list2 = extRow2.parentNode.parentNode.querySelector('.d-sc-sub[role="group"]');
    assert.equal(list2.querySelector('[data-plugin-id="mock-chat"]').getAttribute('aria-checked'), 'true');
    assert.equal(bandOf('extChat').hidden, false, 'restart band shown when enabling from empty on running lead');
    const stopNow = bandOf('extChat').querySelector('[data-stop="extChat"]');
    assert.equal(stopNow.disabled, false);
    assert.equal(stopNow.getAttribute('data-safe'), '1');

    stopNow.click();
    await flush();
    const stopCalls = w.fetchPosts('/agents/s1/stop');
    assert.equal(stopCalls.length, 1);
    assert.deepEqual(stopCalls[0].body, { safe_only: true });
    assert.equal(bandOf('extChat').hidden, true, 'stopped session hides restart band even with omitted effective');

    clickBubble(rowOf('extChat').parentNode.parentNode.querySelector('[data-plugin-id="mock-chat"]'));
    await flush();
    assert.deepEqual(w.fetchPosts('/agents/s1/settings')[1].body, { ext_chat_access: [] });
  }

  // 9b. Running lead revoking ["mock-chat"] -> [] while effective is ["mock-chat"]
  // shows restart band; persisted differing from effective also shows it.
  {
    const { w } = makeFetchWorld([
      { plugin_id: 'mock-chat', display_name: 'Mock Chat', status: 'ready' },
      { plugin_id: 'slack', display_name: 'Slack', status: 'ready' }
    ]);
    const m = menu(w, { ...base, process: true, safe_stop: true, ext_chat_access_effective: ['mock-chat'] });
    await flush();
    const rowOf = key => m.p.el.querySelector('[data-control="' + key + '"]');
    const bandOf = key => rowOf(key).parentNode.nextElementSibling;
    assert.equal(bandOf('extChat').hidden, false, 'revoking to empty shows restart band');

    const w2 = makeFetchWorld([
      { plugin_id: 'mock-chat', display_name: 'Mock Chat', status: 'ready' },
      { plugin_id: 'slack', display_name: 'Slack', status: 'ready' }
    ]).w;
    const m2 = menu(w2, { ...base, process: true, safe_stop: true, ext_chat_access: ['mock-chat', 'slack'], ext_chat_access_effective: ['mock-chat'] });
    await flush();
    const row2 = m2.p.el.querySelector('[data-control="extChat"]');
    assert.equal(row2.parentNode.nextElementSibling.hidden, false, 'persisted differing from effective shows restart band');
  }

  // 9c. Uninstalled granted plugin stays visible for revocation; empty state when none exist.
  {
    const { w } = makeFetchWorld([]);
    const m = menu(w, { ...base, process: false, ext_chat_access: ['gone-plugin'] });
    await flush();
    const extRow = m.p.el.querySelector('[data-control="extChat"]');
    extRow.click();
    await flush();
    const btn = extRow.parentNode.parentNode.querySelector('[data-plugin-id="gone-plugin"]');
    assert.ok(btn, 'uninstalled granted plugin remains visible');
    assert.equal(btn.getAttribute('aria-checked'), 'true');
    clickBubble(btn);
    await flush();
    assert.deepEqual(w.fetchPosts('/agents/s1/settings')[0].body, { ext_chat_access: [] });

    const { w: wEmpty } = makeFetchWorld([]);
    const mEmpty = menu(wEmpty, { ...base, process: false });
    await flush();
    const emptyRow = mEmpty.p.el.querySelector('[data-control="extChat"]');
    assert.equal(emptyRow.disabled, true, 'empty state disables extChat');
    assert.equal(emptyRow.parentNode.querySelector('.d-sc-hint').textContent, 'js.lead.ext_chat.empty');
  }

  // 9d. WsHoldConfirm parity on extChat stop when safe_stop:false.
  {
    const { w } = makeFetchWorld([{ plugin_id: 'mock-chat', display_name: 'Mock Chat', status: 'ready' }]);
    const attached = [];
    w.ctx.window.WsHoldConfirm = {
      attach(el, opts) {
        attached.push({ el, opts });
        return { sync() {}, cancel() {} };
      }
    };
    const m = menu(w, { ...base, process: true, safe_stop: false, background_tasks: 2, ext_chat_access: ['mock-chat'] });
    await flush();
    const stopNowHeld = m.p.el.querySelector('[data-control="extChat"]').parentNode.nextElementSibling.querySelector('[data-stop="extChat"]');
    const rec = attached.find(x => x.el === stopNowHeld);
    assert.ok(rec, 'extChat stop attaches WsHoldConfirm');
    assert.equal(rec.opts.shouldHold(), true);
    assert.equal(stopNowHeld.getAttribute('data-safe'), '0');
    stopNowHeld.click();
    await flush();
    assert.equal(w.fetchPosts('/agents/s1/stop').length, 0, 'single click does not stop when safe_stop is false');
    rec.opts.onConfirm(stopNowHeld, true);
    await flush();
    assert.equal(w.fetchPosts('/agents/s1/stop').length, 1);
    assert.deepEqual(w.fetchPosts('/agents/s1/stop')[0].body, {});
  }

  // 9e. Child session hides panel controls and never fetches /api/ext/chat/plugins.
  {
    const { w, count } = makeFetchWorld([{ plugin_id: 'mock-chat', display_name: 'Mock Chat', status: 'ready' }]);
    const m = menu(w, { ...base, lead: false, is_child: true, process: true, ext_chat_access: ['mock-chat'] });
    await flush();
    assert.equal(m.p.el.querySelector('.d-session-controls'), null, 'child session hides panel controls');
    assert.equal(count(), 0, 'child session does not fetch /api/ext/chat/plugins');
  }
})();
console.log('permission control cases passed');

// Lead actions close the popover, then wait on their own decision. A row
// opened again while the decision is pending cannot inherit that consent.
(async function () {
  const opener = { isConnected: true };
  const state = { ...base, process: true, mcp_broken: ['server'], background_tasks: 2 };
  for (const action of ['restart']) {
    for (const outcome of ['cancel', 'stale', 'accept', 'no-background']) {
      const w = world(), prompts = [];
      const m = menu(w, { ...state, background_tasks: outcome === 'no-background' ? 0 : 2 });
      // A row menu places the session controls (p.life) in its own column.
      const button = m.p.life.find(n => n.tag === 'button' && n.textContent.startsWith('js.lead.' + action));
      w.ctx.railPopBtn = () => opener;
      w.ctx.railPopClose = () => {
        if (!w.ctx.rp.P) return;
        m.p.close();
        w.ctx.rp.P = null;
      };
      let pending = null;
      w.ctx.window.wsConfirm = (message, options) => {
        if (pending) return Promise.resolve(false);
        prompts.push(message);
        assert.equal(options.opener, opener);
        return new Promise(resolve => { pending = resolve; });
      };
      button.click();
      if (pending) {
        const suffix = outcome === 'no-background' ? '' : action === 'close' ? '.bg#2' : '#2';
        assert.deepEqual(prompts, ['js.lead.' + action + '.confirm' + suffix]);
        assert.equal(w.posts.length, 0);
        button.click();
        if (outcome === 'stale') m.p.open('different');
        pending(outcome !== 'cancel');
      } else {
        assert.equal(outcome, 'no-background');
        assert.notEqual(action, 'close');
      }
      await new Promise(resolve => setImmediate(resolve));
      const writes = (outcome === 'cancel' || outcome === 'stale') ? [] : ['/agents/s1/' + action];
      assert.deepEqual(w.posts.map(p => p.route), writes, action + ' ' + outcome);
      button.click();
      assert.deepEqual(w.posts.map(p => p.route), writes, 'pending request is sent once');
    }
  }
})();

// 10. Rail grant support and individual routes: dashboardControl uses its own
// route, computerUse uses /settings, unsupported switches refuse clicks, and
// the shared leadBody keeps strict optional fields absent when false.
(async function () {
  const flush = async () => { await new Promise(resolve => setImmediate(resolve)); };
  {
    const w = world();
    const supported = choices(LEVELS, LEVELS, {
      approval_capabilities: {},
      whiteboard_sidecar: true,
      dashboard_control: true,
      computer_use_access: true,
      curl_access: true
    });
    const m = menu(w, {
      ...base, process: true, safe_stop: true,
      dashboard_control_access: false, dashboard_control_access_effective: false,
      computer_use_access: false, computer_use_access_effective: false,
      conv_history_access: false, conv_history_access_effective: false
    }, supported);
    await flush();
    const rowOf = key => m.p.el.querySelector('[data-control="' + key + '"]');
    const bandOf = key => rowOf(key).parentNode.nextElementSibling;
    assert.equal(rowOf('dashboardControl').disabled, false, 'supported dashboard switch is enabled');
    assert.equal(rowOf('computerUse').disabled, false, 'supported computer switch is enabled');
    assert.equal(rowOf('curlAccess').disabled, false, 'supported curl switch is enabled');
    rowOf('dashboardControl').click();
    await flush();
    const dashCalls = w.fetchPosts('/agents/s1/settings/dashboard-control');
    assert.equal(dashCalls.length, 1, 'dashboard control uses its individual route');
    assert.deepEqual(dashCalls[0].body, { dashboard_control_access: true });
    assert.equal(rowOf('dashboardControl').getAttribute('aria-checked'), 'true');
    assert.equal(bandOf('dashboardControl').hidden, false, 'dashboard restart band appears on mismatch');
    assert.equal(bandOf('dashboardControl').querySelector('.d-sc-badge').getAttribute('data-restart'), 'dashboardControl');
    rowOf('computerUse').click();
    await flush();
    const computerCalls = w.fetchPosts('/agents/s1/settings');
    assert.equal(computerCalls.length, 1, 'computer use uses the generic settings route');
    assert.deepEqual(computerCalls[0].body, { computer_use_access: true });
    assert.equal(rowOf('computerUse').getAttribute('aria-checked'), 'true');
    assert.equal(bandOf('computerUse').hidden, false);
    rowOf('curlAccess').click();
    await flush();
    assert.equal(w.fetchPosts('/agents/s1/settings').length, 1, 'a synthetic click never changes the curl grant');
    rowOf('curlAccess').fire('click', { isTrusted: true });
    await flush();
    const curlCalls = w.fetchPosts('/agents/s1/settings');
    assert.equal(curlCalls.length, 2, 'curl access uses the generic settings route');
    assert.deepEqual(curlCalls[1].body, { curl_access: true });
    assert.equal(rowOf('curlAccess').getAttribute('aria-checked'), 'true');
    assert.equal(m.p.el.querySelector('[data-restart="curlAccess"]'), null, 'curl access toggles live without restart band');
    assert.equal(m.p.el.querySelectorAll('[data-stop]').length, 1);
    m.p.el.querySelector('[data-stop]').click();
    await flush();
    assert.equal(w.fetchPosts('/agents/s1/stop').length, 1);
    assert.deepEqual(w.fetchPosts('/agents/s1/stop')[0].body, { safe_only: true });
    assert.equal(bandOf('computerUse').hidden, true, 'stop clears the restart band');
  }
  {
    const w = world();
    const unsupported = choices(LEVELS, LEVELS, {
      approval_capabilities: {},
      whiteboard_sidecar: false,
      dashboard_control: false,
      computer_use_access: false,
      curl_access: false
    });
    const m = menu(w, {
      ...base, process: true, safe_stop: true,
      dashboard_control_access: false, computer_use_access: false
    }, unsupported);
    await flush();
    const rowOf = key => m.p.el.querySelector('[data-control="' + key + '"]');
    for (const key of ['dashboardControl', 'computerUse', 'curlAccess']) {
      assert.equal(rowOf(key).disabled, true, key + ' unsupported switch is disabled');
      rowOf(key).click();
      assert.equal(rowOf(key).getAttribute('aria-checked'), 'false', key + ' unsupported click does nothing');
    }
    assert.equal(w.fetchPosts('/agents/s1/settings').length, 0);
    assert.equal(w.fetchPosts('/agents/s1/settings/dashboard-control').length, 0);
  }
  {
    const w = world();
    const plain = w.ctx.WsRail.leadBody('/repo', {
      harness: 'claude', level: 'workdir-write', ack: false,
      dashboardControl: false, computerUseAccess: false, curlAccess: false, whiteboardSidecar: false,
      whiteboardFirst: false, extChatAccess: [], convHistoryAccess: false
    });
    assert.deepEqual(JSON.parse(JSON.stringify(plain)), {
      root: '/repo', harness: 'claude', plugin_isolation: 'default',
      permission_level: 'workdir-write', conv_history_access: false, whiteboard_first: false
    }, 'false optional grants stay off the strict request');
    const full = w.ctx.WsRail.leadBody('/repo', {
      harness: 'claude', level: 'full', ack: true,
      dashboardControl: true, computerUseAccess: true, curlAccess: true, whiteboardSidecar: true,
      whiteboardFirst: true, extChatAccess: ['plug-a', 'plug-b'], convHistoryAccess: true
    });
    assert.equal(full.permission_level, 'full');
    assert.equal(full.permission_full_ack, true);
    assert.equal(full.dashboard_control_access, true);
    assert.equal(full.computer_use_access, true);
    assert.equal(full.curl_access, true);
    assert.equal(full.whiteboard_sidecar, true);
    assert.equal(full.conv_history_access, true);
    assert.equal(full.whiteboard_first, true);
    assert.deepEqual(JSON.parse(JSON.stringify(full.ext_chat_access)), ['plug-a', 'plug-b']);
    const sidecarWithoutBoard = w.ctx.WsRail.leadBody('/repo', {
      harness: 'claude', whiteboardSidecar: true, whiteboardFirst: false
    });
    assert.equal('whiteboard_sidecar' in sidecarWithoutBoard, false, 'sidecar requires whiteboard_first');
    const grants = w.ctx.WsRail.leadBody('/repo', { harness: 'claude', curlAccess: true, curlSlotGrants: ['gh:ci', 'gl:deploy'] });
    assert.deepEqual(JSON.parse(JSON.stringify(grants.curl_slot_grants)), ['gh:ci', 'gl:deploy'], 'slot grants ride with curl access');
    const inert = w.ctx.WsRail.leadBody('/repo', { harness: 'claude', curlAccess: false, curlSlotGrants: ['gh:ci'] });
    assert.equal('curl_slot_grants' in inert, false, 'slot grants never ride without curl access');
    const empty = w.ctx.WsRail.leadBody('/repo', { harness: 'claude', curlAccess: true, curlSlotGrants: [] });
    assert.equal('curl_slot_grants' in empty, false, 'an empty grant list stays off the create request');
    assert.equal('curl_slot_grants' in plain, false);
  }
})();

// 11. Rail panel lifecycle: hidden/pagehide/reset close it, destroy unsubscribes,
// and a late response after close never calls back into the closed menu.
(async function () {
  const flush = async () => { await new Promise(resolve => setImmediate(resolve)); };
  {
    const w = world();
    const m = menu(w, { ...base, process: true, safe_stop: true, conv_history_access: false });
    await flush();
    w.events.length = 0;
    w.win.dispatchEvent({ type: 'pagehide' });
    assert.deepEqual(w.events, ['close'], 'pagehide closes the rail panel');
    w.doc.hidden = true;
    w.doc.dispatchEvent({ type: 'ws-page-visibility' });
    assert.deepEqual(w.events, ['close', 'close'], 'hidden visibility closes the rail panel');
    w.doc.hidden = false;
    w.doc.dispatchEvent({ type: 'ws-session-reset' });
    assert.deepEqual(w.events, ['close', 'close', 'close'], 'session reset closes the rail panel');
    const owner = w.ctx.WsSessionControls.ownerFor('s1');
    m.p.close();
    assert.equal(m.p.el.querySelector('.d-session-controls'), null, 'close removes the panel DOM');
    assert.notEqual(w.ctx.WsSessionControls.ownerFor('s1'), owner, 'close releases the owner subscription');
    w.events.length = 0;
    w.win.dispatchEvent({ type: 'pagehide' });
    w.doc.dispatchEvent({ type: 'ws-page-visibility' });
    w.doc.dispatchEvent({ type: 'ws-session-reset' });
    assert.deepEqual(w.events, [], 'destroyed rail listeners do not call back');
  }
  {
    const w = world();
    let release;
    const baseFetch = w.ctx.fetch;
    const deferredFetch = (url, init = {}) => {
      if (String(init.method || 'GET').toUpperCase() === 'POST' && String(url) === '/agents/s1/settings') {
        return new Promise(resolve => { release = () => resolve(w.makeResponse(200, { ...w.w.agent, conv_history_access: true })); });
      }
      return baseFetch(url, init);
    };
    w.ctx.fetch = deferredFetch;
    w.win.fetch = deferredFetch;
    const m = menu(w, { ...base, process: true, safe_stop: true, conv_history_access: false, conv_history_access_effective: false });
    await flush();
    const rowOf = key => m.p.el.querySelector('[data-control="' + key + '"]');
    rowOf('convHistory').click();
    assert.equal(typeof release, 'function', 'settings write is pending');
    m.p.close();
    release();
    await flush();
    assert.equal(m.p.st.conv_history_access, false, 'closed menu ignores the late settings response');
    assert.equal(m.p.el.querySelector('.d-session-controls'), null, 'closed panel is not recreated by the late response');
    assert.equal(w.fetchPosts('/agents/s1/stop').length, 0);
  }
})();

// 12. Owner directory grants in the session menu: active owner grants are
// listed in full, grouped per grant, each with its own Revoke; nothing is
// offered for workers, unrelated grants or malformed entries.
(async function () {
  const flush = async () => { await new Promise(resolve => setImmediate(resolve)); };
  const rlo = String.fromCodePoint(0x202e), nul = String.fromCodePoint(0), nl = String.fromCodePoint(10), nel = String.fromCodePoint(0x85), ls = String.fromCodePoint(0x2028), lrm = String.fromCodePoint(0x200e), isolate = String.fromCodePoint(0x2066);
  const owner = (id, ...paths) => ({ id, by: 'owner', paths: paths.map(path => ({ path })) });
  const long = '/very/long/' + 'segment/'.repeat(40) + 'leaf';
  const lead = { ...base, capability_grants: [owner('g1', '/ext/a', long), owner('g2', '/ext/b'), { id: 'g3', by: 'lead', paths: [{ path: '/not/owner' }] }, { id: 'g4', by: 'agent', paths: [{ path: '/also/not' }] }] };
  const secOf = m => byCls(m.p.el, 'lmenu-grants');
  const rowsOfGrants = m => m.p.el.querySelectorAll('.lmenu-grant');
  const revokes = m => m.p.el.querySelectorAll('.owner-grant-revoke');
  const codes = row => row.querySelectorAll('code').map(n => n.textContent);

  // Active owner grants only, one row each, every path untruncated.
  {
    const w = world(), m = menu(w, lead);
    assert.equal(shown(secOf(m)), true);
    const rows = rowsOfGrants(m);
    assert.equal(rows.length, 2, 'only the owner grants are listed');
    assert.deepEqual(codes(rows[0]), ['/ext/a', long], 'both paths of a grant stay grouped, in full');
    assert.deepEqual(codes(rows[1]), ['/ext/b']);
    assert.equal(secOf(m).textContent.includes('/not/owner') || secOf(m).textContent.includes('/also/not'), false, 'unrelated grants never show');
    const bs = revokes(m);
    assert.equal(bs.length, 2);
    assert.deepEqual(bs.map(b => b.getAttribute('data-grant')), ['g1', 'g2']);
    assert.equal(bs[0].getAttribute('aria-label'), 'js.lmenu.grants.revoke.label(/ext/a, ' + long + ')');
    assert(bs.every(b => !b.disabled));
    // Revoke posts only the grant id to the grants route, and the menu
    // is busy (nothing else can be revoked) until the answer.
    bs[0].click();
    assert.equal(w.posts.length, 1);
    assert.equal(w.posts[0].route, '/agents/s1/grants/revoke');
    assert.deepEqual(w.posts[0].body, { grant_id: 'g1' });
    assert(revokes(m).every(b => b.disabled), 'in flight: every Revoke is disabled');
    revokes(m)[1].click();
    assert.equal(w.posts.length, 1, 'a second Revoke is not sent while one is in flight');
    // The daemon's answer replaces the state; the revoked row is gone.
    w.posts[0].done(200, { ...lead, capability_grants: lead.capability_grants.filter(g => g.id !== 'g1') }, '');
    assert.deepEqual(revokes(m).map(b => b.getAttribute('data-grant')), ['g2']);
    assert.equal(rowsOfGrants(m).length, 1);
    assert(revokes(m).every(b => !b.disabled), 'controls come back after the answer');
    revokes(m)[0].click();
    assert.deepEqual(w.posts[1].body, { grant_id: 'g2' });
    w.posts[1].done(200, { ...lead, capability_grants: lead.capability_grants.filter(g => g.by !== 'owner') }, '');
    assert.equal(rowsOfGrants(m).length, 0);
    assert.equal(shown(secOf(m)), false, 'the section hides when no owner grant is left');
  }

  // No controls where the daemon would refuse: workers and children, a
  // session that is not a lead, and unrelated grant authors; a viewer
  // without control gets nothing it can press.
  {
    for (const st of [{ ...lead, lead: false }, { ...lead, is_child: true }, { ...base, capability_grants: lead.capability_grants.filter(g => g.by !== 'owner') }, { ...base }, { ...base, capability_grants: 'owner' }]) {
      const m = menu(world(), st);
      assert.equal(shown(secOf(m)), false, 'no grant section for ' + JSON.stringify(Object.keys(st).filter(k => ['lead', 'is_child'].includes(k)).map(k => k + '=' + st[k])));
      assert.equal(revokes(m).length, 0);
    }
    const w = world(), m = menu(w, { ...lead, can_control: false });
    // Without control the whole row menu stays hidden, grant section included.
    assert.equal(shown(secOf(m)), false, 'a viewer without control gets no grant section');
    assert(revokes(m).every(b => b.disabled), 'any button that exists is disabled');
    revokes(m).forEach(b => b.click());
    assert.equal(w.posts.length, 0, 'a viewer sends nothing');
    // A state for another session never lists this menu's grants.
    const x = menu(world(), { ...lead, id: 'other' });
    assert.equal(revokes(x).length, 0);
  }

  // Malformed entries never produce a control.
  {
    const bad = [null, 'owner', 7, [], {}, { by: 'owner', paths: [{ path: '/no/id' }] }, { id: '', by: 'owner', paths: [{ path: '/empty/id' }] }, { id: 5, by: 'owner', paths: [{ path: '/num/id' }] },
      { id: 'b1', by: 'owner' }, { id: 'b2', by: 'owner', paths: [] }, { id: 'b3', by: 'owner', paths: '/str' }, { id: 'b4', by: 'Owner', paths: [{ path: '/case' }] }, owner('ok', '/fine')];
    const m = menu(world(), { ...base, capability_grants: bad });
    assert.deepEqual(revokes(m).map(b => b.getAttribute('data-grant')), ['ok']);
    assert.deepEqual(rowsOfGrants(m).map(codes), [['/fine']]);
    // A path entry without a string path degrades to an empty line, not a throw.
    const odd = menu(world(), { ...base, capability_grants: [{ id: 'o1', by: 'owner', paths: [null, {}, { path: 5 }, { path: '/x' }] }] });
    assert.deepEqual(rowsOfGrants(odd).map(codes), [['', '', '5', '/x']]);
  }

  // Control and bidi characters are spelled out, so one path is one line and
  // nothing reorders what follows; rendering is by text, never markup.
  {
    const evil = ['/a' + nl + '/b', '/c' + rlo + 'gpj.exe', '/d' + nul + '/e', '/f' + nel + ls + lrm + isolate + '/g', '<img src=x onerror=alert(1)>', '/h\\u202e'];
    const w = world(), m = menu(w, { ...base, capability_grants: [owner('ev', ...evil)] });
    assert.deepEqual(codes(rowsOfGrants(m)[0]), ['/a\\u000a/b', '/c\\u202egpj.exe', '/d\\u0000/e', '/f\\u0085\\u2028\\u200e\\u2066/g', '<img src=x onerror=alert(1)>', '/h\\u202e']);
    const all = secOf(m).textContent;
    for (const ch of [rlo, nul, nl, nel, ls, lrm, isolate]) assert.equal(all.includes(ch), false, 'raw U+' + ch.codePointAt(0).toString(16) + ' never reaches the DOM');
    assert.equal(secOf(m).all(n => n.tag === 'img').length, 0, 'markup stays text');
    assert.equal(revokes(m)[0].getAttribute('aria-label').includes(rlo), false, 'the accessible name is escaped too');
    assert.equal(rowsOfGrants(m)[0].querySelectorAll('li').length, evil.length, 'a line break inside one path does not add a line');
  }

  // Failure: the error is shown, nothing is removed locally, the controls
  // come back, and the state is read again.
  {
    const w = world();
    w.ctx.leadErr = (st, s) => s || 'HTTP ' + st;
    const m = menu(w, lead);
    revokes(m)[0].click();
    w.posts[0].done(500, {}, 'revoke failed');
    assert.equal(byCls(m.p.el, 'err').textContent, 'revoke failed');
    assert.equal(rowsOfGrants(m).length, 2, 'a failed revoke removes nothing');
    assert(revokes(m).every(b => !b.disabled));
    const rf = w.fetches.find(x => x.route === '/agents/s1');
    assert(rf, 'a failure reads the state again');
  }
  // Stale: the grant is already gone (another page revoked it) when the
  // daemon answers 404/409; the re-read removes it and the other stays.
  {
    const w = world();
    w.ctx.leadErr = (st, s) => s || 'HTTP ' + st;
    const m = menu(w, lead);
    revokes(m)[0].click();
    w.posts[0].done(409, {}, 'grant not found');
    const rf = w.fetches.find(x => x.route === '/agents/s1');
    w.fetches.splice(w.fetches.indexOf(rf), 1);
    rf.done(200, { ...lead, capability_grants: lead.capability_grants.filter(g => g.id !== 'g1') });
    await flush();
    assert.deepEqual(revokes(m).map(b => b.getAttribute('data-grant')), ['g2']);
  }
  // A read that drops the grant while the menu is open removes the button,
  // and a click on a grant the current state no longer holds is ignored.
  {
    const w = world(), m = menu(w, lead);
    const stale = revokes(m)[0];
    m.p.st = { ...lead, capability_grants: lead.capability_grants.filter(g => g.id !== 'g1') };
    stale.click();
    assert.equal(w.posts.length, 0, 'a revoke for a grant no longer in the state is not sent');
    // Control lost since the draw: not sent either.
    const v = world(), n = menu(v, lead);
    n.p.st = { ...lead, can_control: false };
    revokes(n)[1].click();
    assert.equal(v.posts.length, 0);
  }
})();
